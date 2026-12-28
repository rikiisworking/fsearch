// Package searcher matches keywords inside file contents and reports line hits.
package searcher

import (
	"context"
	"errors"
	"runtime"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/rikiisworking/fsearch/internal/ignore"
	"github.com/rikiisworking/fsearch/internal/walker"
)

// Match is a single line hit inside a file.
type Match struct {
	Path    string   // file path as walked (usually absolute or as given)
	Line    int      // 1-based line number of the hit
	Content string   // full hit line text, without its line ending
	Spans   []Span   // where the keyword or pattern occurs in Content
	Before  []string // context lines above the hit (empty when ContextLines == 0)
	After   []string // context lines below the hit (empty when ContextLines == 0)
}

// Options configures a multi-file concurrent search.
type Options struct {
	Root         string
	Keyword      string
	AllowedExts  []string // empty = all extensions
	SkipPatterns []string // basename ignore patterns
	Workers      int      // 0 = runtime.NumCPU()
	IgnoreCase   bool     // false = case-sensitive (default)
	ContextLines int      // lines of context before/after each hit; 0 = none
	// Regex treats Keyword as a Go RE2 regular expression (literal match otherwise).
	Regex bool
	// NoGitignore ignores .gitignore files (built-in skips and SkipPatterns still apply).
	NoGitignore bool
	// NoIgnore also turns off the built-in directory skips. Only SkipPatterns
	// and version control directories such as .git are still skipped.
	NoIgnore bool

	// OnError is called when a path cannot be walked or a file cannot be
	// searched (open/read/scan). Cancel errors are not reported here; Search
	// returns ctx.Err() instead. Optional: nil = silent skip.
	// May be called concurrently from the walker and from workers.
	OnError func(path string, err error)

	// OnFileDone is called after each file is processed (hits, misses, binary
	// skip, or per-file I/O skip). matchCount is the number of line hits for
	// that file (0 on miss/binary/I/O skip). Cancel is not reported here.
	// Optional. May be called concurrently from workers.
	OnFileDone func(path string, matchCount int)
}

// FileOptions configures a single-file search.
type FileOptions struct {
	Keyword      string
	IgnoreCase   bool
	ContextLines int  // lines of context before/after each hit; 0 = none
	Regex        bool // treat Keyword as a Go RE2 regular expression
}

// Search walks Root and searches files concurrently for Keyword.
// Matches are sent to results. The caller owns results (Search does not close it).
// The caller must consume results concurrently or risk deadlock when the buffer fills.
// Matches from a single file are delivered contiguously (line order within the file).
// Global order across files is not sorted.
func Search(ctx context.Context, opts Options, results chan<- Match) error {
	// Compile once: fail before any I/O, then share across workers.
	m, err := newMatcher(opts.Keyword, opts.IgnoreCase, opts.Regex)
	if err != nil {
		return err
	}
	if opts.Root == "" {
		opts.Root = "."
	}
	if results == nil {
		return errors.New("results channel is nil")
	}

	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
	}

	filter := ignore.New(opts.AllowedExts, opts.SkipPatterns)
	if opts.NoIgnore {
		filter.KeepDefaultDirs()
	} else if !opts.NoGitignore {
		if err := filter.UseGitignore(opts.Root); err != nil && opts.OnError != nil {
			opts.OnError(opts.Root, err)
		}
	}
	files := make(chan string, workers*2)

	g, ctx := errgroup.WithContext(ctx)

	// Producer: walk tree, send paths, then close channel.
	g.Go(func() error {
		defer close(files)
		// Reuse OnError for walk entry failures (e.g. permission denied on a dir).
		return walker.Walk(ctx, opts.Root, filter, files, opts.OnError)
	})

	// emitMu ensures all matches for one file are sent contiguously on results
	// so consumers can coalesce overlapping context blocks.
	var emitMu sync.Mutex

	for range workers {
		g.Go(func() error {
			scanner := newFileScanner(m, opts.ContextLines)
			for path := range files {
				matches, err := scanner.scan(ctx, path)
				if err == nil {
					err = sendMatches(ctx, results, matches, &emitMu)
				}
				if err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					// Per-file I/O: skip + optional OnError / OnFileDone.
					var fe *fileOpError
					if errors.As(err, &fe) {
						if opts.OnError != nil {
							opts.OnError(path, err)
						}
						if opts.OnFileDone != nil {
							opts.OnFileDone(path, 0)
						}
						continue
					}
					return err
				}
				if opts.OnFileDone != nil {
					opts.OnFileDone(path, len(matches))
				}
			}
			return nil
		})
	}

	return g.Wait()
}

// SearchFile scans path for keyword (or regex) matches.
// Returns one Match per matching line. Line numbers are 1-based.
// Binary files (NUL in the first 8KiB) return nil, nil.
// When opts.ContextLines > 0, each Match includes Before/After context.
// When opts.Regex is true, Keyword is compiled as a Go RE2 pattern;
// invalid patterns return an error.
// Negative ContextLines is treated as 0.
func SearchFile(ctx context.Context, path string, opts FileOptions) ([]Match, error) {
	m, err := newMatcher(opts.Keyword, opts.IgnoreCase, opts.Regex)
	if err != nil {
		return nil, err
	}
	return newFileScanner(m, opts.ContextLines).scan(ctx, path)
}

// sendMatches writes the matches of one file to results, holding emitMu so that
// they arrive contiguously.
func sendMatches(ctx context.Context, results chan<- Match, matches []Match, emitMu *sync.Mutex) error {
	if len(matches) == 0 {
		return nil
	}
	emitMu.Lock()
	defer emitMu.Unlock()
	for _, m := range matches {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case results <- m:
		}
	}
	return nil
}
