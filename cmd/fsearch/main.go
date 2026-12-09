// Command fsearch is a fast recursive file content searcher.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"

	"github.com/rikiisworking/fsearch/internal/output"
	"github.com/rikiisworking/fsearch/internal/searcher"
)

func main() {
	if err := newRootCmd().Execute(); err != nil {
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	var (
		exts         string
		ignores      []string
		ignoreCase   bool
		contextLines int
		workers      int
		noGitignore  bool
		noColor      bool
		regex        bool
		jsonOut      bool
		noProgress   bool
	)

	cmd := &cobra.Command{
		Use:   "fsearch [keyword] [path]",
		Short: "Fast recursive file content search",
		Long: `fsearch searches for a keyword inside file contents under a path
(recursively, including child directories).

Matching is case-sensitive by default; use -i/--ignore-case to ignore case.
With -e/--regex, the keyword is a Go RE2 regular expression.
Output is grep-style (path:line:content). On a TTY, path/line/keyword are
colored; use --no-color or pipe to disable. -C N adds N lines of context
before and after each hit. --json emits one NDJSON object per match.
Progress (files/matches) is shown on stderr when it is a TTY (not with --json);
use --no-progress to disable.

Examples:

  Basics:
    fsearch "TODO" .
    fsearch "TODO" . --ext go,md -C 1 -i

  Filter files:
    fsearch "TODO" . --ext go,md
    fsearch "FIXME" ./internal --ignore vendor
    fsearch "TODO" . --no-gitignore

  Match options:
    fsearch "todo" . -i
    fsearch "TODO" . -C 2
    fsearch 'TODO|FIXME' . -e
    fsearch 'todo' . -e -i

  Output & speed:
    fsearch "TODO" . --no-color
    fsearch "TODO" . --json
    fsearch "TODO" . --no-progress
    fsearch "TODO" . --workers 4`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if contextLines < 0 {
				return fmt.Errorf("context must be >= 0, got %d", contextLines)
			}
			if workers < 0 {
				return fmt.Errorf("workers must be >= 0, got %d", workers)
			}
			keyword := args[0]
			if strings.TrimSpace(keyword) == "" {
				return fmt.Errorf("keyword is required")
			}
			root := "."
			if len(args) > 1 {
				root = args[1]
			}
			cfg := cliConfig{
				keyword:      keyword,
				root:         root,
				exts:         exts,
				ignores:      ignores,
				ignoreCase:   ignoreCase,
				contextLines: contextLines,
				workers:      workers,
				regex:        regex,
				noGitignore:  noGitignore,
			}

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
			defer stop()

			return run(ctx, cfg.toSearcherOptions(), cmd.OutOrStdout(), cmd.ErrOrStderr(), noColor, jsonOut, noProgress)
		},
	}

	cmd.Flags().StringVar(&exts, "ext", "", "comma-separated file extensions to include (e.g. go,md)")
	cmd.Flags().StringArrayVar(&ignores, "ignore", nil, "basename or pattern to ignore (repeatable)")
	cmd.Flags().BoolVarP(&ignoreCase, "ignore-case", "i", false, "case-insensitive search")
	cmd.Flags().IntVarP(&contextLines, "context", "C", 0, "lines of context before and after each match")
	cmd.Flags().IntVar(&workers, "workers", 0, "number of concurrent file-search workers (0 = NumCPU)")
	cmd.Flags().BoolVar(&noGitignore, "no-gitignore", false, "do not load root .gitignore")
	cmd.Flags().BoolVar(&noColor, "no-color", false, "disable colored output")
	cmd.Flags().BoolVarP(&regex, "regex", "e", false, "treat keyword as a Go RE2 regular expression")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit one NDJSON object per match on stdout")
	cmd.Flags().BoolVar(&noProgress, "no-progress", false, "disable progress indicator on stderr")
	cmd.SilenceUsage = true

	return cmd
}

// cliConfig holds parsed CLI search inputs (args + search-related flags).
// Output-only flags (noColor, jsonOut, noProgress) stay outside and are passed to run.
type cliConfig struct {
	keyword      string
	root         string
	exts         string
	ignores      []string
	ignoreCase   bool
	contextLines int
	workers      int // 0 → searcher uses NumCPU
	regex        bool
	noGitignore  bool
}

// toSearcherOptions maps CLI config into searcher.Options.
func (c cliConfig) toSearcherOptions() searcher.Options {
	var skip []string
	for _, ig := range c.ignores {
		skip = append(skip, parseList(ig)...)
	}
	return searcher.Options{
		Root:         c.root,
		Keyword:      c.keyword,
		AllowedExts:  parseList(c.exts),
		SkipPatterns: skip,
		IgnoreCase:   c.ignoreCase,
		ContextLines: c.contextLines,
		Regex:        c.regex,
		Workers:      c.workers,
		NoGitignore:  c.noGitignore,
	}
}

// matchWriter formats matches for stdout (human Printer or JSONPrinter).
type matchWriter interface {
	WriteMatch(w io.Writer, m searcher.Match) error
	Flush(w io.Writer) error
}

// run executes search: hits go to stdout, skip warnings to stderr.
// If stderr is nil, warnings are discarded.
// noColor forces plain human output (also auto-disabled for non-TTY via fatih/color).
// jsonOut selects NDJSON (one object per match); colors are never applied in JSON mode.
// Progress is written to stderr when it is a TTY and not jsonOut / noProgress.
func run(ctx context.Context, opts searcher.Options, stdout, stderr io.Writer, noColor, jsonOut, noProgress bool) error {
	if stderr == nil {
		stderr = io.Discard
	}
	opts.OnError = func(path string, err error) {
		fmt.Fprintf(stderr, "fsearch: skip %s: %v\n", path, err)
	}

	var prog *progressWriter
	if shouldShowProgress(stderr, jsonOut, noProgress) {
		prog = newProgressWriter(stderr)
		opts.OnFileDone = prog.fileDone
	}

	// Compile/validate regex once (same (?i) rules as searcher) before workers start.
	// Highlight RE is only attached to the human printer; JSON has no highlight.
	var re *regexp.Regexp
	if opts.Regex {
		pattern := opts.Keyword
		if opts.IgnoreCase {
			pattern = "(?i)" + opts.Keyword
		}
		compiled, err := regexp.Compile(pattern)
		if err != nil {
			return fmt.Errorf("invalid regex: %w", err)
		}
		if !jsonOut {
			re = compiled
		}
	}

	var printer matchWriter
	if jsonOut {
		printer = &output.JSONPrinter{}
	} else {
		printer = &output.Printer{
			Keyword:    opts.Keyword,
			IgnoreCase: opts.IgnoreCase,
			NoColor:    noColor,
			Regex:      re,
		}
	}

	results := make(chan searcher.Match, 64)
	g, ctx := errgroup.WithContext(ctx)

	// Producer: search sends matches, then we close the channel.
	g.Go(func() error {
		defer close(results)
		return searcher.Search(ctx, opts, results)
	})

	// Consumer: single writer to stdout (no mutex needed).
	g.Go(func() error {
		for m := range results {
			if err := printer.WriteMatch(stdout, m); err != nil {
				return err
			}
		}
		// Flush coalesced context groups buffered by the human printer.
		return printer.Flush(stdout)
	})

	err := g.Wait()
	if prog != nil {
		prog.finish()
	}
	return err
}

// parseList splits a comma-separated flag value into trimmed non-empty parts.
// "" and "  " yield nil. "go, md" yields ["go", "md"].
func parseList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
