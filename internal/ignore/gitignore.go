package ignore

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

// Rule is one parsed .gitignore pattern.
type Rule struct {
	// Pattern is the path pattern with leading ! and / and trailing / removed.
	Pattern string
	Negate  bool // "!pattern": un-ignore
	DirOnly bool // "pattern/": directories only
	// Anchored means the pattern started with a slash, so it matches relative
	// to the directory of the .gitignore file only.
	Anchored bool
}

// Match reports whether the rule's pattern matches name itself (ignoring Negate).
// name is a slash-separated path relative to the directory of the .gitignore file.
//
// As in git, a pattern with a slash at the start or in the middle is matched
// against the whole path, and any other pattern against the last element only.
// Files inside an ignored directory do not match: the walk never enters it.
func (r Rule) Match(name string, isDir bool) bool {
	if name == "" || r.Pattern == "" || (r.DirOnly && !isDir) {
		return false
	}
	if r.Anchored || strings.Contains(r.Pattern, "/") {
		return matchPath(r.Pattern, name)
	}
	return matchElement(r.Pattern, path.Base(name))
}

// matchPath matches a pattern against a path, element by element.
// A "**" element matches any number of path elements: zero or more in front of
// or between other elements, one or more at the end ("dir/**").
func matchPath(pattern, name string) bool {
	for {
		first, restPattern, morePattern := strings.Cut(pattern, "/")
		if first == "**" {
			if !morePattern {
				return true
			}
			for {
				if matchPath(restPattern, name) {
					return true
				}
				var ok bool
				if _, name, ok = strings.Cut(name, "/"); !ok {
					return false
				}
			}
		}
		elem, restName, moreName := strings.Cut(name, "/")
		if morePattern != moreName || !matchElement(first, elem) {
			return false
		}
		if !morePattern {
			return true
		}
		pattern, name = restPattern, restName
	}
}

// matchElement matches one path element. A malformed pattern matches nothing.
func matchElement(pattern, elem string) bool {
	ok, err := path.Match(pattern, elem)
	return err == nil && ok
}

// Gitignore is an ordered list of rules (as in a .gitignore file).
type Gitignore struct {
	rules []Rule
}

// NewGitignore wraps rules for matching (typically from ParseGitignore).
func NewGitignore(rules []Rule) *Gitignore {
	// Copy so callers cannot mutate our slice unexpectedly.
	cp := append([]Rule(nil), rules...)
	return &Gitignore{rules: cp}
}

// Match reports whether name should be ignored. nil or empty rules ignore nothing.
func (g *Gitignore) Match(name string, isDir bool) bool {
	ignored, _ := g.decide(name, isDir)
	return ignored
}

// decide applies git's "last matching rule wins". decided is false when no rule
// matches, so that a .gitignore file further up can decide instead.
func (g *Gitignore) decide(name string, isDir bool) (ignored, decided bool) {
	if g == nil {
		return false, false
	}
	for _, r := range slices.Backward(g.rules) {
		if r.Match(name, isDir) {
			return !r.Negate, true
		}
	}
	return false, false
}

// LoadGitignoreFile reads file, parses it as a .gitignore, and returns a
// Gitignore matcher. If the file does not exist, returns (nil, nil) so callers
// can treat a missing file as "no gitignore rules".
// Other I/O errors are wrapped and returned.
func LoadGitignoreFile(file string) (*Gitignore, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read gitignore: %w", err)
	}
	return NewGitignore(ParseGitignore(string(data))), nil
}

// ParseGitignore parses .gitignore file content into rules (in file order).
// Empty patterns after cleaning are skipped.
func ParseGitignore(content string) []Rule {
	content = strings.TrimPrefix(content, "\ufeff") // byte order mark
	var rules []Rule
	for _, line := range strings.Split(content, "\n") {
		if r, ok := parseGitignoreLine(line); ok {
			rules = append(rules, r)
		}
	}
	return rules
}

// parseGitignoreLine parses a single line. ok is false for blanks/comments/empty.
func parseGitignoreLine(line string) (Rule, bool) {
	line = trimTrailingSpaces(strings.TrimSuffix(line, "\r"))
	if line == "" || strings.HasPrefix(line, "#") {
		return Rule{}, false
	}

	var r Rule
	if strings.HasPrefix(line, "!") {
		r.Negate = true
		line = strings.TrimPrefix(line, "!")
	}
	if line == "" {
		return Rule{}, false
	}

	if strings.HasPrefix(line, "/") {
		r.Anchored = true
		line = strings.TrimPrefix(line, "/")
	}
	if strings.HasSuffix(line, "/") {
		r.DirOnly = true
		line = strings.TrimSuffix(line, "/")
	}
	if line == "" {
		return Rule{}, false
	}

	// git negates a character class with "!" or "^"; path.Match only knows "^".
	r.Pattern = strings.ReplaceAll(line, "[!", "[^")
	return r, true
}

// trimTrailingSpaces removes trailing spaces, but keeps one escaped as "\ ".
func trimTrailingSpaces(line string) string {
	trimmed := strings.TrimRight(line, " ")
	backslashes := len(trimmed) - len(strings.TrimRight(trimmed, `\`))
	if len(trimmed) < len(line) && backslashes%2 == 1 {
		trimmed += " "
	}
	return trimmed
}
