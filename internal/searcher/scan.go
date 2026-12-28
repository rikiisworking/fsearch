package searcher

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
)

const (
	// binaryCheckSize is how many leading bytes are checked for a NUL.
	binaryCheckSize = 8 << 10
	// initialBufSize is the starting size of a scanner's read buffer.
	initialBufSize = 128 << 10
	// maxKeptBufSize caps the buffer kept between files, so that one huge file
	// does not hold on to its memory for the rest of the search.
	maxKeptBufSize = 4 << 20
	// cancelCheckInterval is how many candidate lines are tested between checks
	// for cancellation.
	cancelCheckInterval = 512
)

// fileOpError is a failure that affects one file only. Search skips that file
// and reports the error through Options.OnError.
type fileOpError struct {
	op   string
	path string
	err  error
}

func (e *fileOpError) Error() string { return fmt.Sprintf("%s %s: %v", e.op, e.path, e.err) }
func (e *fileOpError) Unwrap() error { return e.err }

func fileErr(op, path string, err error) error {
	return &fileOpError{op: op, path: path, err: err}
}

// fileScanner finds matching lines in files. It keeps its buffers between
// files, so each worker owns one; it is not safe for concurrent use.
type fileScanner struct {
	m       *matcher
	context int // lines of context around each hit

	buf     []byte
	scratch []byte // lowercase copy of buf, see matcher.haystack
}

func newFileScanner(m *matcher, contextLines int) *fileScanner {
	return &fileScanner{m: m, context: max(contextLines, 0)}
}

// scan returns every hit in the file at path, in line order.
// Binary files (a NUL in the first 8 KiB) have no hits.
func (s *fileScanner) scan(ctx context.Context, path string) ([]Match, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fileErr("open", path, err)
	}
	defer f.Close()
	return s.scanReader(ctx, path, f)
}

// scanReader reads r in chunks that end at a line break. The buffer grows when
// a line does not fit, so line length is unlimited. With context lines the
// whole file is one chunk, because a hit may need lines on either side of it.
func (s *fileScanner) scanReader(ctx context.Context, path string, r io.Reader) ([]Match, error) {
	if s.buf == nil {
		s.buf = make([]byte, initialBufSize)
	}
	defer s.releaseLargeBuffers()

	var (
		matches []Match
		filled  int // bytes of s.buf in use
		checked int // leading bytes already checked for a NUL
		lineNum = 1 // line number at the start of s.buf
	)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if filled == len(s.buf) {
			s.buf = append(s.buf, make([]byte, len(s.buf))...)
		}
		n, err := r.Read(s.buf[filled:])
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, fileErr("read", path, err)
		}
		atEOF := errors.Is(err, io.EOF)
		fresh := s.buf[filled : filled+n]
		filled += n

		if checked < binaryCheckSize {
			head := fresh[:min(len(fresh), binaryCheckSize-checked)]
			if bytes.IndexByte(head, 0) >= 0 {
				return nil, nil
			}
			checked += len(head)
		}

		end := filled
		if !atEOF {
			lastBreak := bytes.LastIndexByte(fresh, '\n')
			if lastBreak < 0 || s.context > 0 {
				continue // no complete line yet, or context needs the whole file
			}
			end = filled - n + lastBreak + 1
		}

		matches, lineNum, err = s.scanChunk(ctx, path, s.buf[:end], lineNum, matches)
		if err != nil {
			return nil, err
		}
		if atEOF {
			return matches, nil
		}
		filled = copy(s.buf, s.buf[end:filled])
	}
}

// scanChunk appends the hits in chunk to matches. chunk starts at line number
// lineNum; the line number after the chunk is returned.
func (s *fileScanner) scanChunk(ctx context.Context, path string, chunk []byte, lineNum int, matches []Match) ([]Match, int, error) {
	hay, useNeedle := s.m.haystack(chunk, &s.scratch)

	pos := 0 // always the start of line lineNum
	for tested := 0; pos < len(chunk); tested++ {
		if tested%cancelCheckInterval == 0 {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
		}
		if useNeedle {
			i := bytes.Index(hay[pos:], s.m.needle)
			if i < 0 {
				break
			}
			lineStart := pos + bytes.LastIndexByte(chunk[pos:pos+i], '\n') + 1
			lineNum += bytes.Count(chunk[pos:lineStart], newline)
			pos = lineStart
		}

		line, next := lineAt(chunk, pos)
		if s.m.match(line) {
			content := string(line)
			matches = append(matches, Match{
				Path:    path,
				Line:    lineNum,
				Content: content,
				Spans:   s.m.spans(content),
				Before:  linesBefore(chunk, pos, s.context),
				After:   linesAfter(chunk, next, s.context),
			})
		}
		pos = next
		lineNum++
	}
	return matches, lineNum + bytes.Count(chunk[min(pos, len(chunk)):], newline), nil
}

func (s *fileScanner) releaseLargeBuffers() {
	if len(s.buf) > maxKeptBufSize {
		s.buf = nil
	}
	if cap(s.scratch) > maxKeptBufSize {
		s.scratch = nil
	}
}

var newline = []byte{'\n'}

// lineAt returns the line starting at pos, without its "\n" or "\r\n", and the
// position of the line after it.
func lineAt(chunk []byte, pos int) (line []byte, next int) {
	next = len(chunk)
	line = chunk[pos:]
	if i := bytes.IndexByte(line, '\n'); i >= 0 {
		line, next = line[:i], pos+i+1
	}
	return bytes.TrimSuffix(line, []byte{'\r'}), next
}

// linesBefore returns up to n lines that end just before pos.
func linesBefore(chunk []byte, pos, n int) []string {
	start, count := pos, 0
	for count < n && start > 0 {
		start = bytes.LastIndexByte(chunk[:start-1], '\n') + 1
		count++
	}
	return linesAfter(chunk, start, count)
}

// linesAfter returns up to n lines starting at pos.
func linesAfter(chunk []byte, pos, n int) []string {
	var lines []string
	for len(lines) < n && pos < len(chunk) {
		var line []byte
		line, pos = lineAt(chunk, pos)
		lines = append(lines, string(line))
	}
	return lines
}
