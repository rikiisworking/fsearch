package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"runtime/debug"
	"strings"
	"sync/atomic"

	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"

	"github.com/rikiisworking/fsearch/internal/output"
	"github.com/rikiisworking/fsearch/internal/searcher"
)

// errNoMatch means the search finished without finding anything.
var errNoMatch = errors.New("no match")

// errSkipped means the search finished, but some paths could not be read. As
// with grep, that outweighs matches: the result may be incomplete.
var errSkipped = errors.New("some paths could not be read")

// maxWorkers is far above any useful value and keeps typos from using up memory.
const maxWorkers = 1024

// outputBufSize is how much formatted output is collected before it is written.
const outputBufSize = 32 << 10

// version is set by release builds: -ldflags "-X main.version=v1.2.3".
var version string

// buildVersion falls back to the version that "go install" records.
func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}

// cliConfig holds the parsed arguments and flags of one run.
type cliConfig struct {
	keyword string
	root    string

	exts         string
	ignores      []string
	noGitignore  bool
	noIgnore     bool
	ignoreCase   bool
	regex        bool
	contextLines int
	workers      int // 0 = one per CPU

	jsonOut    bool
	noColor    bool
	noProgress bool
}

func newRootCmd() *cobra.Command {
	var cfg cliConfig

	cmd := &cobra.Command{
		Use:   "fsearch <keyword> [path]",
		Short: "Fast recursive file content search",
		Long: `fsearch searches file contents for a keyword, recursively, under a path
(default: the current directory).

It skips binary files, everything your .gitignore files exclude, and common
dependency and build directories such as node_modules. Use --no-ignore to
search those too.`,
		Example: `  fsearch TODO                        search the current directory
  fsearch todo ./internal -i          ignore case, search one directory
  fsearch TODO . --ext go,md -C 2     only .go and .md, 2 lines of context
  fsearch 'TODO|FIXME' . -e           regular expression
  fsearch TODO . --json | jq .path    machine-readable output

Exit codes: 0 match found, 1 no match, 2 error or unreadable file,
130 interrupted.`,
		Version:       buildVersion(),
		Args:          cobra.RangeArgs(1, 2),
		SilenceUsage:  true,
		SilenceErrors: true, // main prints errors
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg.keyword = args[0]
			cfg.root = "."
			if len(args) > 1 {
				cfg.root = args[1]
			}
			if err := cfg.validate(); err != nil {
				return err
			}
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			return run(ctx, cfg, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}

	// Otherwise "fsearch completion" would print a script instead of searching.
	cmd.CompletionOptions.DisableDefaultCmd = true

	f := cmd.Flags()
	f.SortFlags = false
	f.BoolVarP(&cfg.ignoreCase, "ignore-case", "i", false, "match without regard to case")
	f.BoolVarP(&cfg.regex, "regex", "e", false, "treat the keyword as a regular expression (Go RE2 syntax)")
	f.IntVarP(&cfg.contextLines, "context", "C", 0, "show `N` lines before and after each match")
	f.StringVar(&cfg.exts, "ext", "", "search only files with these extensions, e.g. `go,md`")
	f.StringArrayVar(&cfg.ignores, "ignore", nil, "skip files and directories whose name matches `glob` (repeatable or comma-separated)")
	f.BoolVar(&cfg.noGitignore, "no-gitignore", false, "do not use .gitignore files")
	f.BoolVar(&cfg.noIgnore, "no-ignore", false, "do not use .gitignore files or the built-in skip list")
	f.BoolVar(&cfg.jsonOut, "json", false, "print one JSON object per match")
	f.BoolVar(&cfg.noColor, "no-color", false, "disable colors")
	f.BoolVar(&cfg.noProgress, "no-progress", false, "disable the progress line on stderr")
	f.IntVar(&cfg.workers, "workers", 0, "search `N` files at a time (0 = number of CPUs)")

	return cmd
}

func (c cliConfig) validate() error {
	if c.keyword == "" {
		return errors.New("keyword is required")
	}
	if c.contextLines < 0 {
		return fmt.Errorf("context must be >= 0, got %d", c.contextLines)
	}
	if c.workers < 0 || c.workers > maxWorkers {
		return fmt.Errorf("workers must be >= 0 and <= %d, got %d", maxWorkers, c.workers)
	}
	for _, glob := range c.ignoreGlobs() {
		if strings.Contains(glob, "/") {
			return fmt.Errorf("--ignore %q: matches names, not paths, so it cannot contain a slash", glob)
		}
		if _, err := path.Match(glob, ""); err != nil {
			return fmt.Errorf("--ignore %q: %w", glob, err)
		}
	}
	return nil
}

// ignoreGlobs returns the --ignore values one by one. "docs/" means "docs".
func (c cliConfig) ignoreGlobs() []string {
	var globs []string
	for _, value := range c.ignores {
		for _, glob := range parseList(value) {
			globs = append(globs, strings.TrimSuffix(glob, "/"))
		}
	}
	return globs
}

// toSearcherOptions maps CLI config into searcher.Options.
func (c cliConfig) toSearcherOptions() searcher.Options {
	return searcher.Options{
		Root:         c.root,
		Keyword:      c.keyword,
		AllowedExts:  parseList(c.exts),
		SkipPatterns: c.ignoreGlobs(),
		IgnoreCase:   c.ignoreCase,
		ContextLines: c.contextLines,
		Regex:        c.regex,
		Workers:      c.workers,
		NoGitignore:  c.noGitignore,
		NoIgnore:     c.noIgnore,
	}
}

// matchWriter formats matches for stdout.
type matchWriter interface {
	WriteMatch(w io.Writer, m searcher.Match) error
	Flush(w io.Writer) error
}

func (c cliConfig) newMatchWriter() matchWriter {
	if c.jsonOut {
		return &output.JSONPrinter{}
	}
	return &output.Printer{NoColor: c.noColor, Context: c.contextLines > 0}
}

// run searches and prints: matches to stdout, warnings and progress to stderr.
// It returns errNoMatch when nothing matched and errSkipped when a path could
// not be read.
func run(ctx context.Context, cfg cliConfig, stdout, stderr io.Writer) (err error) {
	opts := cfg.toSearcherOptions()

	if shouldShowProgress(stderr, cfg.jsonOut, cfg.noProgress) {
		prog := newProgressWriter(stderr)
		defer func() {
			if err == nil || errors.Is(err, errNoMatch) || errors.Is(err, errSkipped) {
				prog.finish()
			} else {
				prog.clear()
			}
		}()
		opts.OnFileDone = prog.fileDone
		// Text sharing the terminal with the progress line must erase it first.
		stderr = prog.above(stderr)
		if writerIsTTY(stdout) {
			stdout = prog.above(stdout)
		}
	}
	var skipped atomic.Bool
	opts.OnError = func(path string, err error) {
		skipped.Store(true)
		fmt.Fprintf(stderr, "fsearch: skip %s\n", describeSkip(path, err))
	}

	results := make(chan searcher.Match, 256)
	g, ctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		defer close(results)
		return searcher.Search(ctx, opts, results)
	})

	found := false
	g.Go(func() (err error) {
		found, err = printMatches(results, cfg.newMatchWriter(), stdout)
		return err
	})

	if err := g.Wait(); err != nil {
		return err
	}
	switch {
	case skipped.Load():
		return errSkipped
	case !found:
		return errNoMatch
	default:
		return nil
	}
}

// printMatches formats matches until results is closed. Output is written in
// whole lines, either when enough has collected or when no match is waiting, so
// that the hits in a file appear as soon as that file has been searched.
func printMatches(results <-chan searcher.Match, printer matchWriter, stdout io.Writer) (found bool, err error) {
	var buf bytes.Buffer
	flush := func() error {
		if buf.Len() == 0 {
			return nil
		}
		_, err := stdout.Write(buf.Bytes())
		buf.Reset()
		return err
	}

	for m := range results {
		found = true
		if err := printer.WriteMatch(&buf, m); err != nil {
			return found, err
		}
		if buf.Len() >= outputBufSize || len(results) == 0 {
			if err := flush(); err != nil {
				return found, err
			}
		}
	}
	if err := printer.Flush(&buf); err != nil {
		return found, err
	}
	return found, flush()
}

// describeSkip formats a skipped path. The system error already names the path,
// so only its reason is kept.
func describeSkip(path string, err error) string {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return fmt.Sprintf("%s: %v", pathErr.Path, pathErr.Err)
	}
	return fmt.Sprintf("%s: %v", path, err)
}

// parseList splits a comma-separated flag value into trimmed non-empty parts.
// "" and "  " yield nil. "go, md" yields ["go", "md"].
func parseList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
