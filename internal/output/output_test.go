package output

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/fatih/color"

	"github.com/rikiisworking/fsearch/internal/searcher"
)

func TestWriteMatchNoContext(t *testing.T) {
	var buf bytes.Buffer
	m := searcher.Match{
		Path:    "main.go",
		Line:    3,
		Content: "TODO fix me",
	}
	p := &Printer{NoColor: true}
	if err := p.WriteMatch(&buf, m); err != nil {
		t.Fatalf("WriteMatch: %v", err)
	}
	want := "main.go:3:TODO fix me\n"
	if got := buf.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPrinterContext(t *testing.T) {
	p := &Printer{NoColor: true}
	var buf bytes.Buffer

	m := searcher.Match{
		Path:    "a.txt",
		Line:    3,
		Content: "HIT one",
		Before:  []string{"beta"},
		After:   []string{"gamma"},
	}
	if err := p.WriteMatch(&buf, m); err != nil {
		t.Fatalf("WriteMatch: %v", err)
	}
	if err := p.Flush(&buf); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	want := "" +
		"a.txt-2-beta\n" +
		"a.txt:3:HIT one\n" +
		"a.txt-4-gamma\n"
	if got := buf.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPrinterContextSeparator(t *testing.T) {
	// Overlapping -C 1 hits coalesce: no mid "--", no duplicate shared context.
	p := &Printer{NoColor: true}
	var buf bytes.Buffer

	m1 := searcher.Match{
		Path:    "a.txt",
		Line:    3,
		Content: "HIT one",
		Before:  []string{"beta"},
		After:   []string{"gamma"},
	}
	m2 := searcher.Match{
		Path:    "a.txt",
		Line:    5,
		Content: "HIT two",
		Before:  []string{"gamma"},
		After:   []string{"delta"},
	}

	if err := p.WriteMatch(&buf, m1); err != nil {
		t.Fatalf("WriteMatch m1: %v", err)
	}
	if err := p.WriteMatch(&buf, m2); err != nil {
		t.Fatalf("WriteMatch m2: %v", err)
	}
	if err := p.Flush(&buf); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	want := "" +
		"a.txt-2-beta\n" +
		"a.txt:3:HIT one\n" +
		"a.txt-4-gamma\n" +
		"a.txt:5:HIT two\n" +
		"a.txt-6-delta\n"
	if got := buf.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPrinterContextConsecutiveHits(t *testing.T) {
	// HIT on consecutive lines: each must print with ":" (not as context of the other).
	// File: a / HIT1 / HIT2 / b  with -C 1.
	p := &Printer{NoColor: true}
	var buf bytes.Buffer

	m1 := searcher.Match{
		Path: "a.txt", Line: 2, Content: "HIT1",
		Before: []string{"a"}, After: []string{"HIT2"},
	}
	m2 := searcher.Match{
		Path: "a.txt", Line: 3, Content: "HIT2",
		Before: []string{"HIT1"}, After: []string{"b"},
	}

	if err := p.WriteMatch(&buf, m1); err != nil {
		t.Fatalf("WriteMatch m1: %v", err)
	}
	if err := p.WriteMatch(&buf, m2); err != nil {
		t.Fatalf("WriteMatch m2: %v", err)
	}
	if err := p.Flush(&buf); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	want := "" +
		"a.txt-1-a\n" +
		"a.txt:2:HIT1\n" +
		"a.txt:3:HIT2\n" +
		"a.txt-4-b\n"
	if got := buf.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPrinterContextSeparatorFarApart(t *testing.T) {
	// Non-overlapping groups still get "--".
	p := &Printer{NoColor: true}
	var buf bytes.Buffer

	m1 := searcher.Match{
		Path:    "a.txt",
		Line:    2,
		Content: "HIT one",
		Before:  []string{"a"},
		After:   []string{"b"},
	}
	m2 := searcher.Match{
		Path:    "a.txt",
		Line:    10,
		Content: "HIT two",
		Before:  []string{"i"},
		After:   []string{"j"},
	}

	if err := p.WriteMatch(&buf, m1); err != nil {
		t.Fatalf("WriteMatch m1: %v", err)
	}
	if err := p.WriteMatch(&buf, m2); err != nil {
		t.Fatalf("WriteMatch m2: %v", err)
	}
	if err := p.Flush(&buf); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	want := "" +
		"a.txt-1-a\n" +
		"a.txt:2:HIT one\n" +
		"a.txt-3-b\n" +
		"--\n" +
		"a.txt-9-i\n" +
		"a.txt:10:HIT two\n" +
		"a.txt-11-j\n"
	if got := buf.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPrinterContextSeparatorDifferentPaths(t *testing.T) {
	p := &Printer{NoColor: true}
	var buf bytes.Buffer

	m1 := searcher.Match{
		Path: "a.txt", Line: 2, Content: "HIT a",
		Before: []string{"x"}, After: []string{"y"},
	}
	m2 := searcher.Match{
		Path: "b.txt", Line: 2, Content: "HIT b",
		Before: []string{"x"}, After: []string{"y"},
	}

	if err := p.WriteMatch(&buf, m1); err != nil {
		t.Fatalf("WriteMatch m1: %v", err)
	}
	if err := p.WriteMatch(&buf, m2); err != nil {
		t.Fatalf("WriteMatch m2: %v", err)
	}
	if err := p.Flush(&buf); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	want := "" +
		"a.txt-1-x\n" +
		"a.txt:2:HIT a\n" +
		"a.txt-3-y\n" +
		"--\n" +
		"b.txt-1-x\n" +
		"b.txt:2:HIT b\n" +
		"b.txt-3-y\n"
	if got := buf.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPrinterNoContextNoSeparator(t *testing.T) {
	p := &Printer{NoColor: true}
	var buf bytes.Buffer

	m1 := searcher.Match{Path: "a.txt", Line: 1, Content: "HIT one"}
	m2 := searcher.Match{Path: "a.txt", Line: 2, Content: "HIT two"}

	if err := p.WriteMatch(&buf, m1); err != nil {
		t.Fatalf("WriteMatch m1: %v", err)
	}
	if err := p.WriteMatch(&buf, m2); err != nil {
		t.Fatalf("WriteMatch m2: %v", err)
	}

	want := "a.txt:1:HIT one\na.txt:2:HIT two\n"
	if got := buf.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPrinterContextEdges(t *testing.T) {
	// First-line hit: empty Before; last-line hit: empty After.
	p := &Printer{NoColor: true}
	var buf bytes.Buffer

	first := searcher.Match{
		Path:    "e.txt",
		Line:    1,
		Content: "HIT first",
		After:   []string{"middle"},
	}
	last := searcher.Match{
		Path:    "e.txt",
		Line:    3,
		Content: "HIT last",
		Before:  []string{"middle"},
	}

	if err := p.WriteMatch(&buf, first); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := p.WriteMatch(&buf, last); err != nil {
		t.Fatalf("last: %v", err)
	}
	if err := p.Flush(&buf); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	// Lines 1 and 3 with After/Before of "middle" abut → coalesced (no "--", no dup).
	want := "" +
		"e.txt:1:HIT first\n" +
		"e.txt-2-middle\n" +
		"e.txt:3:HIT last\n"
	if got := buf.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPrinterNoColorFlag(t *testing.T) {
	// Even if the global color package would emit ANSI, NoColor must force plain text.
	p := &Printer{NoColor: true}
	var buf bytes.Buffer
	m := searcher.Match{Path: "main.go", Line: 3, Content: "TODO fix me"}
	if err := p.WriteMatch(&buf, m); err != nil {
		t.Fatalf("WriteMatch: %v", err)
	}
	got := buf.String()
	want := "main.go:3:TODO fix me\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if bytes.Contains(buf.Bytes(), []byte{0x1b}) {
		t.Errorf("unexpected ANSI codes in no-color output: %q", got)
	}
}

func TestPrinterHighlightOnlyOnHitLine(t *testing.T) {
	// Force color on for this test regardless of TTY.
	p := &Printer{}
	old := color.NoColor
	color.NoColor = false
	t.Cleanup(func() { color.NoColor = old })

	var buf bytes.Buffer
	m := searcher.Match{
		Path:    "a.txt",
		Line:    2,
		Content: "HIT mid",
		Spans:   []searcher.Span{{Start: 0, End: 3}},
		Before:  []string{"before HIT"},
		After:   []string{"after HIT"},
	}
	if err := p.WriteMatch(&buf, m); err != nil {
		t.Fatalf("WriteMatch: %v", err)
	}
	if err := p.Flush(&buf); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	got := buf.String()

	painted := func(s string) string {
		c := color.New(color.FgRed, color.Bold)
		c.EnableColor()
		return c.Sprint(s)
	}("HIT")

	// Hit content should wrap HIT; context lines should not.
	if !strings.Contains(got, painted+" mid") {
		t.Errorf("hit line missing keyword highlight: %q", got)
	}
	if strings.Contains(got, "before "+painted) || strings.Contains(got, "after "+painted) {
		t.Errorf("context lines should not highlight keyword: %q", got)
	}
	// Plain text still present in context.
	if !strings.Contains(got, "before HIT") || !strings.Contains(got, "after HIT") {
		t.Errorf("context plain keyword missing: %q", got)
	}
}

func TestPrinterNoColorSkipsHighlight(t *testing.T) {
	old := color.NoColor
	color.NoColor = false
	t.Cleanup(func() { color.NoColor = old })

	p := &Printer{NoColor: true}
	var buf bytes.Buffer
	m := searcher.Match{Path: "a", Line: 1, Content: "HIT", Spans: []searcher.Span{{Start: 0, End: 3}}}
	if err := p.WriteMatch(&buf, m); err != nil {
		t.Fatalf("WriteMatch: %v", err)
	}
	if got, want := buf.String(), "a:1:HIT\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPrinterContextSeparatorWithoutNeighbors(t *testing.T) {
	// One-line files have no context lines, but grep -C still separates them.
	p := &Printer{NoColor: true, Context: true}
	var buf bytes.Buffer
	for _, path := range []string{"a", "b"} {
		if err := p.WriteMatch(&buf, searcher.Match{Path: path, Line: 1, Content: "HIT"}); err != nil {
			t.Fatalf("WriteMatch: %v", err)
		}
	}
	if err := p.Flush(&buf); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got, want := buf.String(), "a:1:HIT\n--\nb:1:HIT\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestHighlight(t *testing.T) {
	paint := func(s string) string {
		c := color.New(color.FgRed, color.Bold)
		c.EnableColor()
		return c.Sprint(s)
	}
	tests := []struct {
		name  string
		spans []searcher.Span
		want  string
	}{
		{"none", nil, "abcdef"},
		{"two", []searcher.Span{{Start: 1, End: 3}, {Start: 4, End: 5}}, "a" + paint("bc") + "d" + paint("e") + "f"},
		{"whole line", []searcher.Span{{Start: 0, End: 6}}, paint("abcdef")},
		{"invalid skipped", []searcher.Span{{Start: 2, End: 2}, {Start: 4, End: 9}}, "abcdef"},
		{"overlap skipped", []searcher.Span{{Start: 0, End: 3}, {Start: 2, End: 4}}, paint("abc") + "def"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := highlight("abcdef", tt.spans); got != tt.want {
				t.Errorf("highlight() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPrinterDenseContext(t *testing.T) {
	// Every line is a hit, so all of them merge into one group. This took
	// about a minute when each new match rescanned the whole group.
	const lines = 100_000
	p := &Printer{NoColor: true, Context: true}
	var buf bytes.Buffer
	start := time.Now()
	for i := 1; i <= lines; i++ {
		m := searcher.Match{Path: "f", Line: i, Content: "HIT"}
		if i > 1 {
			m.Before = []string{"HIT"}
		}
		if i < lines {
			m.After = []string{"HIT"}
		}
		if err := p.WriteMatch(&buf, m); err != nil {
			t.Fatalf("WriteMatch: %v", err)
		}
	}
	if err := p.Flush(&buf); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got := strings.Count(buf.String(), ":HIT\n"); got != lines {
		t.Errorf("printed %d hits, want %d", got, lines)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %v; merging context is no longer linear", took)
	}
}
