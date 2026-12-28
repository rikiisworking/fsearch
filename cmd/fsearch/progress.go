package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// progressWriter prints a single updating status line on stderr.
// Safe for concurrent OnFileDone callbacks.
type progressWriter struct {
	w io.Writer

	files   atomic.Int64
	matches atomic.Int64

	mu        sync.Mutex
	lastShow  time.Time
	minGap    time.Duration
	lineWidth int  // max message width seen; used to pad shorter updates
	visible   bool // a status line is on screen, without a newline after it
}

func newProgressWriter(w io.Writer) *progressWriter {
	return &progressWriter{
		w:      w,
		minGap: 50 * time.Millisecond,
	}
}

// fileDone records one finished file and maybe refreshes the line.
func (p *progressWriter) fileDone(_ string, matchCount int) {
	p.files.Add(1)
	if matchCount > 0 {
		p.matches.Add(int64(matchCount))
	}
	p.render(false)
}

// finish writes a final status line ending with newline.
func (p *progressWriter) finish() {
	p.render(true)
}

func (p *progressWriter) render(force bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if !force && !p.lastShow.IsZero() && now.Sub(p.lastShow) < p.minGap {
		return
	}
	p.lastShow = now
	files := p.files.Load()
	matches := p.matches.Load()
	// \r + pad so shorter lines clear leftover chars; final force uses \n.
	msg := fmt.Sprintf("fsearch: %d files, %d matches", files, matches)
	if len(msg) > p.lineWidth {
		p.lineWidth = len(msg)
	} else if len(msg) < p.lineWidth {
		msg += strings.Repeat(" ", p.lineWidth-len(msg))
	}
	if force {
		fmt.Fprintf(p.w, "\r%s\n", msg)
		p.visible = false
		return
	}
	fmt.Fprintf(p.w, "\r%s", msg)
	p.visible = true
}

// above returns a writer for text that shares the terminal with the status
// line. Each write erases the line first; the next update draws it again below.
// Writes must end with a newline.
func (p *progressWriter) above(w io.Writer) io.Writer {
	return writerFunc(func(b []byte) (int, error) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.erase()
		return w.Write(b)
	})
}

// clear removes the status line for good, for a search that did not finish.
func (p *progressWriter) clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.erase()
}

// erase blanks the status line, if there is one. The caller holds p.mu.
func (p *progressWriter) erase() {
	if p.visible {
		fmt.Fprintf(p.w, "\r%s\r", strings.Repeat(" ", p.lineWidth))
		p.visible = false
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

// writerIsTTY reports whether w is an interactive terminal file.
func writerIsTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// shouldShowProgress is true when progress is allowed for this run.
func shouldShowProgress(stderr io.Writer, jsonOut, noProgress bool) bool {
	if noProgress || jsonOut {
		return false
	}
	return writerIsTTY(stderr)
}
