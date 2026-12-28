// Package output formats and prints search results for the terminal.
package output

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"

	"github.com/fatih/color"

	"github.com/rikiisworking/fsearch/internal/searcher"
)

// Shared color instances (hot path: many lines). EnableColor so Sprint paints
// even when the process-wide color.NoColor is true; callers still gate with useColor.
var (
	colorPathNormal = sync.OnceValue(func() *color.Color {
		c := color.New(color.FgMagenta)
		c.EnableColor()
		return c
	})
	colorPathFaint = sync.OnceValue(func() *color.Color {
		c := color.New(color.FgMagenta, color.Faint)
		c.EnableColor()
		return c
	})
	colorLineNormal = sync.OnceValue(func() *color.Color {
		c := color.New(color.FgGreen)
		c.EnableColor()
		return c
	})
	colorLineFaint = sync.OnceValue(func() *color.Color {
		c := color.New(color.FgGreen, color.Faint)
		c.EnableColor()
		return c
	})
	colorHit = sync.OnceValue(func() *color.Color {
		c := color.New(color.FgRed, color.Bold)
		c.EnableColor()
		return c
	})
)

// Printer formats Match values for the terminal.
// NoColor forces plain text; otherwise colors follow TTY / NO_COLOR via fatih/color.
//
// When matches include context, overlapping or adjacent blocks on the same path
// are buffered and flushed as one grep-style group: each line printed once,
// with ":" for hit lines and "-" for context. Call Flush after the last match.
// Requires same-file matches to arrive contiguously.
type Printer struct {
	NoColor bool
	// Context says that context lines were requested. It makes "--" separate
	// groups even when a hit has no neighboring lines to show.
	Context bool

	// groupsWritten counts flushed context groups / plain hits (for "--").
	groupsWritten int
	// pending holds an open coalescing group of context matches (same path).
	pending []searcher.Match
}

// WriteMatch prints one hit in grep-style format.
//
// Without context:
//
//	path:line:content
//
// With Before/After context (after Flush of the coalesced group):
//
//	path-line-before
//	path:line:content
//	path-line-after
//
// A "--" separator is printed between non-overlapping context groups. Overlapping
// or adjacent groups on the same path are merged without a separator.
//
// Context matches may be deferred until a non-coalescing match arrives or Flush
// is called so hit lines inside another match's context print with ":" not "-".
//
// When color is enabled: path is magenta, line number is green, and m.Spans on
// the hit line are bold red. Context lines are not keyword-highlighted.
func (p *Printer) WriteMatch(w io.Writer, m searcher.Match) error {
	hasContext := p.Context || len(m.Before) > 0 || len(m.After) > 0
	if !hasContext {
		if err := p.flushPending(w); err != nil {
			return err
		}
		if err := p.writeLine(w, m.Path, m.Line, m.Content, m.Spans, ':'); err != nil {
			return err
		}
		p.groupsWritten++
		return nil
	}

	if len(p.pending) > 0 {
		if m.Path != p.pending[0].Path || blockStart(m) > pendingEnd(p.pending)+1 {
			if err := p.flushPending(w); err != nil {
				return err
			}
		}
	}
	p.pending = append(p.pending, m)
	return nil
}

// Flush writes any buffered context group. Call after the last WriteMatch.
func (p *Printer) Flush(w io.Writer) error {
	return p.flushPending(w)
}

func blockStart(m searcher.Match) int {
	return m.Line - len(m.Before)
}

func blockEnd(m searcher.Match) int {
	return m.Line + len(m.After)
}

// pendingEnd returns the last line covered by any block in pending (0 if empty).
func pendingEnd(pending []searcher.Match) int {
	if len(pending) == 0 {
		return 0
	}
	end := blockEnd(pending[0])
	for _, m := range pending[1:] {
		if e := blockEnd(m); e > end {
			end = e
		}
	}
	return end
}

// flushPending renders one coalesced context group (grep-style).
func (p *Printer) flushPending(w io.Writer) error {
	if len(p.pending) == 0 {
		return nil
	}

	if p.groupsWritten > 0 {
		if _, err := fmt.Fprint(w, "--\n"); err != nil {
			return fmt.Errorf("write output: %w", err)
		}
	}

	path := p.pending[0].Path
	start := blockStart(p.pending[0])
	end := pendingEnd(p.pending)

	// line text and which line numbers are hits
	text := make(map[int]string, end-start+1)
	hits := make(map[int][]searcher.Span, len(p.pending))
	for _, m := range p.pending {
		hits[m.Line] = m.Spans
		s := blockStart(m)
		for i, line := range m.Before {
			text[s+i] = line
		}
		text[m.Line] = m.Content
		for i, line := range m.After {
			text[m.Line+1+i] = line
		}
	}

	for lineNo := start; lineNo <= end; lineNo++ {
		line, ok := text[lineNo]
		if !ok {
			continue
		}
		sep := byte('-')
		spans, isHit := hits[lineNo]
		if isHit {
			sep = ':'
		}
		if err := p.writeLine(w, path, lineNo, line, spans, sep); err != nil {
			return err
		}
	}

	p.pending = p.pending[:0]
	p.groupsWritten++
	return nil
}

// writeLine writes path{sep}line{sep}content\n. sep is ':' for hits and '-' for
// context lines, which are colored more faintly.
func (p *Printer) writeLine(w io.Writer, path string, lineNo int, content string, spans []searcher.Span, sep byte) error {
	number := strconv.Itoa(lineNo)
	if p.useColor() {
		isContext := sep == '-'
		path = p.colorPath(path, isContext)
		number = p.colorLine(number, isContext)
		content = highlight(content, spans)
	}
	if _, err := fmt.Fprintf(w, "%s%c%s%c%s\n", path, sep, number, sep, content); err != nil {
		return fmt.Errorf("write output: %w", err)
	}
	return nil
}

func (p *Printer) useColor() bool {
	if p.NoColor {
		return false
	}
	// Respect fatih/color's TTY + NO_COLOR detection.
	return !color.NoColor
}

func (p *Printer) colorPath(path string, isContext bool) string {
	if isContext {
		return colorPathFaint().Sprint(path)
	}
	return colorPathNormal().Sprint(path)
}

func (p *Printer) colorLine(number string, isContext bool) string {
	if isContext {
		return colorLineFaint().Sprint(number)
	}
	return colorLineNormal().Sprint(number)
}

// highlight wraps each span of content in bold red ANSI codes. Spans must be
// sorted and must not overlap; invalid spans are skipped.
func highlight(content string, spans []searcher.Span) string {
	if len(spans) == 0 {
		return content
	}
	var b strings.Builder
	pos := 0
	for _, sp := range spans {
		if sp.Start < pos || sp.End > len(content) || sp.Start >= sp.End {
			continue
		}
		b.WriteString(content[pos:sp.Start])
		b.WriteString(colorHit().Sprint(content[sp.Start:sp.End]))
		pos = sp.End
	}
	b.WriteString(content[pos:])
	return b.String()
}
