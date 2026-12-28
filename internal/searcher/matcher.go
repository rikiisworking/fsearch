package searcher

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Span is a half-open byte range [Start, End) inside Match.Content.
type Span struct {
	Start, End int
}

// matcher decides whether a line is a hit and where the hit is.
//
// Testing every line is slow, so a matcher can also offer a needle: literal
// bytes that every matching line must contain. The scanner jumps from needle to
// needle with bytes.Index and only looks closely at the lines it lands on.
//
// A matcher is immutable and safe for concurrent use.
type matcher struct {
	re     *regexp.Regexp // nil in literal mode
	needle []byte         // nil when no literal can be required
	fold   bool           // literal mode, ignoring case; needle is lowercase
}

// newMatcher builds a literal or regex matcher. When regex is true, keyword is
// a Go RE2 pattern; an invalid pattern returns an error.
func newMatcher(keyword string, ignoreCase, regex bool) (*matcher, error) {
	if strings.TrimSpace(keyword) == "" {
		return nil, fmt.Errorf("keyword is required")
	}
	if !regex {
		if ignoreCase {
			keyword = strings.ToLower(keyword)
		}
		return &matcher{needle: []byte(keyword), fold: ignoreCase}, nil
	}

	if ignoreCase {
		keyword = "(?i)" + keyword
	}
	re, err := regexp.Compile(keyword)
	if err != nil {
		return nil, fmt.Errorf("invalid regex: %w", err)
	}
	m := &matcher{re: re}
	if prefix, _ := re.LiteralPrefix(); prefix != "" {
		m.needle = []byte(prefix)
	}
	return m, nil
}

// match reports whether line (without its line ending) is a hit.
func (m *matcher) match(line []byte) bool {
	switch {
	case m.re != nil:
		return m.re.Match(line)
	case m.fold:
		return bytes.Contains(bytes.ToLower(line), m.needle)
	default:
		return bytes.Contains(line, m.needle)
	}
}

// haystack returns the bytes in which to look for m.needle, with the same
// length and line breaks as chunk. ok is false when the needle cannot be used
// for this chunk and every line has to be tested. scratch is reused for the
// lowercase copy that case-insensitive search needs.
func (m *matcher) haystack(chunk []byte, scratch *[]byte) (hay []byte, ok bool) {
	if m.needle == nil {
		return nil, false
	}
	if !m.fold {
		return chunk, true
	}
	// Lowercasing only ASCII keeps byte offsets intact. That finds every hit
	// unless the needle itself is not ASCII, or the chunk holds one of the two
	// non-ASCII runes whose lowercase form is an ASCII letter.
	if !isASCII(m.needle) || bytes.Contains(chunk, kelvinSign) || bytes.Contains(chunk, dottedCapitalI) {
		return nil, false
	}
	if cap(*scratch) < len(chunk) {
		*scratch = make([]byte, len(chunk))
	}
	hay = (*scratch)[:len(chunk)]
	for i, c := range chunk {
		hay[i] = asciiLower[c]
	}
	return hay, true
}

var (
	kelvinSign     = []byte("\u212a") // lowercases to "k"
	dottedCapitalI = []byte("\u0130") // lowercases to "i" (plus a combining dot)

	asciiLower = func() (table [256]byte) {
		for i := range table {
			c := byte(i)
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			table[i] = c
		}
		return table
	}()
)

// spans returns the non-empty, non-overlapping hit ranges in a matching line.
func (m *matcher) spans(line string) []Span {
	if m.re != nil {
		var spans []Span
		for _, loc := range m.re.FindAllStringIndex(line, -1) {
			if loc[0] < loc[1] {
				spans = append(spans, Span{loc[0], loc[1]})
			}
		}
		return spans
	}

	needle := string(m.needle)
	if !m.fold {
		return literalSpans(line, needle)
	}
	if isASCII(line) {
		return literalSpans(strings.ToLower(line), needle)
	}
	// Lowercasing can change a rune's length ("İ"), so map hits in the
	// lowercase text back to the runes that produced them.
	lower, starts, ends := lowerWithOffsets(line)
	spans := literalSpans(lower, needle)
	for i, s := range spans {
		spans[i] = Span{starts[s.Start], ends[s.End-1]}
	}
	return spans
}

func literalSpans(s, needle string) []Span {
	var spans []Span
	for offset := 0; ; {
		i := strings.Index(s[offset:], needle)
		if i < 0 {
			return spans
		}
		start := offset + i
		offset = start + len(needle)
		spans = append(spans, Span{start, offset})
	}
}

// lowerWithOffsets lowercases s. For each byte of the result, starts and ends
// hold the byte range of the original rune it came from.
func lowerWithOffsets(s string) (lower string, starts, ends []int) {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		_, size := utf8.DecodeRuneInString(s[i:])
		low := strings.ToLower(s[i : i+size])
		for range len(low) {
			starts = append(starts, i)
			ends = append(ends, i+size)
		}
		b.WriteString(low)
		i += size
	}
	return b.String(), starts, ends
}

func isASCII[T string | []byte](s T) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
