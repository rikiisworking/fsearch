package searcher

import (
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestNewMatcherEmptyKeyword(t *testing.T) {
	_, err := newMatcher("", false, false)
	if err == nil {
		t.Fatal("expected error for empty keyword")
	}
	if !strings.Contains(err.Error(), "keyword is required") {
		t.Errorf("error = %q, want keyword is required", err)
	}
}

func TestNewMatcherInvalidRegex(t *testing.T) {
	_, err := newMatcher("(", false, true)
	if err == nil {
		t.Fatal("expected invalid regex error")
	}
	if !strings.Contains(err.Error(), "invalid regex") {
		t.Errorf("error = %q, want invalid regex", err)
	}
}

func TestMatcherMatch(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		keyword    string
		ignoreCase bool
		regex      bool
		line       string
		wantMatch  bool
	}{
		{
			name:      "literal hit",
			keyword:   "TODO",
			line:      "// TODO here",
			wantMatch: true,
		},
		{
			name:      "literal miss",
			keyword:   "TODO",
			line:      "// done",
			wantMatch: false,
		},
		{
			name:      "literal case sensitive miss",
			keyword:   "Todo",
			line:      "// TODO",
			wantMatch: false,
		},
		{
			name:       "literal ignore case hit",
			keyword:    "todo",
			ignoreCase: true,
			line:       "// TODO here",
			wantMatch:  true,
		},
		{
			name:       "literal ignore case miss",
			keyword:    "todo",
			ignoreCase: true,
			line:       "// done",
			wantMatch:  false,
		},
		{
			name:      "regex alternation hit",
			keyword:   `TODO|FIXME`,
			regex:     true,
			line:      "// FIXME x",
			wantMatch: true,
		},
		{
			name:      "regex anchored miss",
			keyword:   `^TODO`,
			regex:     true,
			line:      "  TODO",
			wantMatch: false,
		},
		{
			name:       "regex ignore case hit",
			keyword:    `todo`,
			ignoreCase: true,
			regex:      true,
			line:       "// TODO",
			wantMatch:  true,
		},
		{
			name:      "regex quantifier",
			keyword:   `a+`,
			regex:     true,
			line:      "xaaay",
			wantMatch: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m, err := newMatcher(tt.keyword, tt.ignoreCase, tt.regex)
			if err != nil {
				t.Fatalf("newMatcher: %v", err)
			}
			if got := m.match([]byte(tt.line)); got != tt.wantMatch {
				t.Errorf("match(%q) = %v, want %v", tt.line, got, tt.wantMatch)
			}
		})
	}
}

func TestMatcherSpans(t *testing.T) {
	tests := []struct {
		name       string
		keyword    string
		ignoreCase bool
		regex      bool
		line       string
		want       []string // text of each span
	}{
		{"single", "TODO", false, false, "xx TODOyy", []string{"TODO"}},
		{"multiple", "TODO", false, false, "TODO and TODO", []string{"TODO", "TODO"}},
		{"non-overlapping", "aa", false, false, "aaaaa", []string{"aa", "aa"}},
		{"wrong case skipped", "TODO", false, false, "todo TODO", []string{"TODO"}},
		{"ignore case keeps original text", "TODO", true, false, "todo ToDo TODO", []string{"todo", "ToDo", "TODO"}},
		{"rune that grows when lowercased", "x", true, false, "İx", []string{"x"}},
		{"after a multi-byte rune", "todo", true, false, "İTODO", []string{"TODO"}},
		{"non-ASCII keyword", "ÉTÉ", true, false, "un été chaud", []string{"été"}},
		{"kelvin sign", "k", true, false, "5 \u212a", []string{"\u212a"}},
		{"regex", "TODO|FIXME", false, true, "xx TODO yy FIXME", []string{"TODO", "FIXME"}},
		{"regex ignore case", "todo", true, true, "ToDo", []string{"ToDo"}},
		{"regex empty matches dropped", "x*", false, true, "axb", []string{"x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := newMatcher(tt.keyword, tt.ignoreCase, tt.regex)
			if err != nil {
				t.Fatalf("newMatcher: %v", err)
			}
			var got []string
			for _, sp := range m.spans(tt.line) {
				got = append(got, tt.line[sp.Start:sp.End])
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("spans(%q) = %q, want %q", tt.line, got, tt.want)
			}
		})
	}
}

func TestIgnoreCaseAgreesWithRegex(t *testing.T) {
	// "-i word" and "-i -e word" must find the same lines.
	tests := []struct {
		keyword, line string
		want          bool
	}{
		{"\u039f\u0394\u039f\u03a3", "\u03bf\u03b4\u03bf\u03c2", true}, // final sigma
		{"stop", "\u017ftop", true},                                    // long s
		{"\u03bcm", "\u00b5m", true},                                   // Greek mu, micro sign
		{"\u017f", "S", true},                                          // non-ASCII keyword, ASCII line
		{"a.c", "ABC", false},                                          // the keyword is not a pattern
		{"istanbul", "\u0130stanbul", false},
	}
	for _, tt := range tests {
		for _, regex := range []bool{false, true} {
			if regex && tt.keyword == "a.c" {
				continue
			}
			m := mustMatcher(t, tt.keyword, true, regex)
			if got := len(scanString(t, m, 0, strings.NewReader(tt.line))) == 1; got != tt.want {
				t.Errorf("%q in %q (regex %v) = %v, want %v", tt.keyword, tt.line, regex, got, tt.want)
			}
		}
	}
}

func TestIgnoreCaseRejectsInvalidUTF8(t *testing.T) {
	if _, err := newMatcher("caf\xe9", true, false); err == nil {
		t.Error("expected an error")
	}
	if _, err := newMatcher("caf\xe9", false, false); err != nil {
		t.Errorf("a case-sensitive search works on bytes: %v", err)
	}
}

// matcher.haystack relies on exactly these two runes being equal to an ASCII
// letter when case is ignored. This fails if Unicode ever adds another one.
func TestOnlyTwoRunesFoldToASCII(t *testing.T) {
	var got []rune
	for r := rune(utf8.RuneSelf); r <= unicode.MaxRune; r++ {
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < utf8.RuneSelf {
				got = append(got, r)
				break
			}
		}
	}
	if want := []rune{'\u017f', '\u212a'}; !slices.Equal(got, want) {
		t.Errorf("runes that fold to ASCII = %U, want %U", got, want)
	}
}
