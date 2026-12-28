package searcher

import (
	"bytes"
	"errors"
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
	re     *regexp.Regexp // nil for a case-sensitive literal
	needle []byte         // nil when no literal can be required
	// fold marks an ASCII keyword matched without regard to case. needle is
	// then lowercase, and re is needed only for lines that are not ASCII.
	fold bool
}

// newMatcher builds a literal or regex matcher. When regex is true, keyword is
// a Go RE2 pattern; an invalid pattern returns an error.
func newMatcher(keyword string, ignoreCase, regex bool) (*matcher, error) {
	if keyword == "" {
		return nil, errors.New("keyword is required")
	}
	if !regex && !ignoreCase {
		return &matcher{needle: []byte(keyword)}, nil
	}

	pattern := keyword
	if !regex {
		if !utf8.ValidString(keyword) {
			return nil, errors.New("ignoring case needs a keyword in UTF-8")
		}
		pattern = regexp.QuoteMeta(keyword)
	}
	if ignoreCase {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid regex: %w", err)
	}
	m := &matcher{re: re}
	if !regex {
		if isASCII(keyword) {
			m.needle, m.fold = []byte(strings.ToLower(keyword)), true
		}
		return m, nil
	}
	if prefix, _ := re.LiteralPrefix(); prefix != "" {
		m.needle = []byte(prefix)
	}
	return m, nil
}

// match reports whether line (without its line ending) is a hit.
func (m *matcher) match(line []byte) bool {
	switch {
	case m.fold && isASCII(line):
		return bytes.Contains(bytes.ToLower(line), m.needle)
	case m.re != nil:
		return m.re.Match(line)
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
	// unless the chunk holds one of the two other runes that are equal to an
	// ASCII letter when case is ignored.
	if bytes.Contains(chunk, kelvinSign) || bytes.Contains(chunk, longS) {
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
	kelvinSign = []byte("\u212a") // the same letter as "k"
	longS      = []byte("\u017f") // the same letter as "s"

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
	if m.fold && isASCII(line) {
		return literalSpans(strings.ToLower(line), string(m.needle))
	}
	if m.re == nil {
		return literalSpans(line, string(m.needle))
	}
	var spans []Span
	for _, loc := range m.re.FindAllStringIndex(line, -1) {
		if loc[0] < loc[1] {
			spans = append(spans, Span{loc[0], loc[1]})
		}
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

func isASCII[T string | []byte](s T) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
