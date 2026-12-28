package searcher

import (
	"bufio"
	"context"
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

func scanString(t testing.TB, m *matcher, contextLines int, r io.Reader) []Match {
	t.Helper()
	got, err := newFileScanner(m, contextLines).scanReader(context.Background(), "f", r)
	if err != nil {
		t.Fatalf("scanReader: %v", err)
	}
	return got
}

func mustMatcher(t testing.TB, keyword string, ignoreCase, regex bool) *matcher {
	t.Helper()
	m, err := newMatcher(keyword, ignoreCase, regex)
	if err != nil {
		t.Fatalf("newMatcher(%q): %v", keyword, err)
	}
	return m
}

func TestScanLongLines(t *testing.T) {
	// Lines far over the read buffer used to make the whole file fail.
	long := strings.Repeat("x", 3<<20)
	content := "TODO first\n" + long + "TODO\n" + "short\nTODO last"

	for _, contextLines := range []int{0, 1} {
		got := scanString(t, mustMatcher(t, "TODO", false, false), contextLines, strings.NewReader(content))
		var lines []int
		for _, m := range got {
			lines = append(lines, m.Line)
		}
		if want := []int{1, 2, 4}; !slices.Equal(lines, want) {
			t.Errorf("context %d: lines = %v, want %v", contextLines, lines, want)
		}
	}
}

func TestScanLineNumbersAcrossChunks(t *testing.T) {
	// Several buffers of input with a hit on every 1000th line.
	var b strings.Builder
	var want []int
	for i := 1; i <= 50_000; i++ {
		if i%1000 == 0 {
			b.WriteString("TODO\r\n")
			want = append(want, i)
		} else {
			b.WriteString("filler text\r\n")
		}
	}
	for _, tt := range []struct {
		keyword           string
		ignoreCase, regex bool
	}{{"TODO", false, false}, {"todo", true, false}, {"TOD.$", false, true}, {"^todo", true, true}} {
		var got []int
		for _, m := range scanString(t, mustMatcher(t, tt.keyword, tt.ignoreCase, tt.regex), 0, strings.NewReader(b.String())) {
			got = append(got, m.Line)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%+v: %d hits, want %d; got %v", tt, len(got), len(want), got[:min(len(got), 5)])
		}
	}
}

func TestScannerReuse(t *testing.T) {
	// State from one file must not leak into the next.
	s := newFileScanner(mustMatcher(t, "todo", true, false), 0)
	for _, tt := range []struct {
		content string
		want    int
	}{{strings.Repeat("TODO\n", 100), 100}, {"none", 0}, {"\x00TODO", 0}, {"todo", 1}} {
		got, err := s.scanReader(context.Background(), "f", strings.NewReader(tt.content))
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != tt.want {
			t.Errorf("%.10q: %d hits, want %d", tt.content, len(got), tt.want)
		}
	}
}

func TestScanCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := newFileScanner(mustMatcher(t, "x", false, false), 0).scanReader(ctx, "f", strings.NewReader("x\n"))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

// referenceScan is the obvious implementation: split into lines, test each one.
func referenceScan(m *matcher, contextLines int, content string) []Match {
	var lines []string
	sc := bufio.NewScanner(strings.NewReader(content))
	sc.Buffer(nil, len(content)+1)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	var want []Match
	for i, line := range lines {
		hit := false
		switch {
		case m.re != nil:
			hit = m.re.MatchString(line)
		case m.fold:
			hit = strings.Contains(strings.ToLower(line), string(m.needle))
		default:
			hit = strings.Contains(line, string(m.needle))
		}
		if hit {
			want = append(want, Match{
				Path: "f", Line: i + 1, Content: line, Spans: m.spans(line),
				Before: slices.Clone(emptyToNil(lines[max(0, i-contextLines):i])),
				After:  slices.Clone(emptyToNil(lines[i+1 : min(len(lines), i+1+contextLines)])),
			})
		}
	}
	return want
}

func emptyToNil(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}

// FuzzScan checks the chunked scanner against referenceScan.
func FuzzScan(f *testing.F) {
	f.Add("TODO", "a\nTODO b\r\n\nc TODO", false, false, uint8(1))
	f.Add("todo", "İTODO\n\u212a\nToDo", true, false, uint8(0))
	f.Add("k", "\u212a\nK\nk\n", true, false, uint8(2))
	f.Add("^$", "\n\nx\n", false, true, uint8(0))
	f.Add("ab+", "ab\nxabb\n\xff\xfeab", true, true, uint8(3))
	f.Add("a\nb", "a\nb\n", false, false, uint8(0))
	f.Fuzz(func(t *testing.T, keyword, content string, ignoreCase, regex bool, contextLines uint8) {
		m, err := newMatcher(keyword, ignoreCase, regex)
		if err != nil || strings.Contains(content, "\x00") {
			t.Skip()
		}
		n := int(contextLines % 4)
		want := referenceScan(m, n, content)

		// A tiny buffer and one-byte reads hit every chunk boundary.
		s := newFileScanner(m, n)
		s.buf = make([]byte, 1)
		got, err := s.scanReader(context.Background(), "f", iotest.OneByteReader(strings.NewReader(content)))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("small buffer:\n got %+v\nwant %+v", got, want)
		}
		if got := scanString(t, m, n, strings.NewReader(content)); !reflect.DeepEqual(got, want) {
			t.Errorf("default buffer:\n got %+v\nwant %+v", got, want)
		}
	})
}
