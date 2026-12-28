// Package ignore decides which paths to skip during a walk (patterns, defaults).
package ignore

import (
	"path/filepath"
	"strings"
)

// Matcher decides which directories to prune and which files to search.
//
// It implements walker.Filter. It collects .gitignore files as the walk enters
// directories, so it must be used from one goroutine and with a top-down walk.
type Matcher struct {
	includeExts     map[string]struct{} // allow-list; empty = all extensions
	skipPatterns    []string            // basename patterns to skip
	keepDefaultDirs bool
	git             *gitignoreTree // nil = .gitignore files are not used
}

// New builds a Matcher from an extension allow-list and skip patterns.
// Extensions may include or omit a leading dot (e.g. "go", ".go" or "*.go").
// Empty allowedExts means all extensions are allowed.
// Skip patterns are trimmed; empty entries are dropped once at construction.
func New(allowedExts []string, skipPatterns []string) *Matcher {
	m := &Matcher{
		includeExts: make(map[string]struct{}),
	}
	for _, e := range allowedExts {
		e = strings.TrimSpace(e)
		e = strings.TrimPrefix(strings.TrimPrefix(e, "*"), ".")
		if e == "" {
			continue
		}
		m.includeExts[strings.ToLower(e)] = struct{}{}
	}
	for _, p := range skipPatterns {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		m.skipPatterns = append(m.skipPatterns, p)
	}
	return m
}

// KeepDefaultDirs turns off the built-in skip list (node_modules, build, ...).
// Version control directories are still skipped.
func (m *Matcher) KeepDefaultDirs() { m.keepDefaultDirs = true }

// UseGitignore turns on .gitignore support for a walk that starts at root.
// Files in parent directories, up to the enclosing git repository, are read
// now; root and the directories below it are read by EnterDir.
func (m *Matcher) UseGitignore(root string) error {
	tree, err := newGitignoreTree(root)
	m.git = tree
	return err
}

// EnterDir reads dir's .gitignore, if there is one. The walk calls it for root
// and for every directory it enters, before anything inside that directory.
func (m *Matcher) EnterDir(dir string) error {
	if m.git == nil {
		return nil
	}
	return m.git.enter(dir)
}

// vcsDirs are names that hold version control data. They are always skipped.
var vcsDirs = map[string]struct{}{
	".git": {},
	".hg":  {},
	".svn": {},
	".bzr": {},
}

// defaultSkipDirs are skipped unless KeepDefaultDirs is called.
var defaultSkipDirs = map[string]struct{}{
	// Dependencies
	"node_modules":     {},
	"vendor":           {},
	"bower_components": {},
	".bundle":          {},

	// Build / output
	"bin":      {},
	"dist":     {},
	"build":    {},
	"target":   {},
	"out":      {},
	"_build":   {},
	"coverage": {},

	// Language / tool caches
	"__pycache__":   {},
	".mypy_cache":   {},
	".pytest_cache": {},
	".ruff_cache":   {},
	".tox":          {},
	".nox":          {},
	".cache":        {},

	// Virtual envs (avoid bare "env" — too common as source name)
	".venv": {},
	"venv":  {},

	// JS / framework
	".next":         {},
	".nuxt":         {},
	".turbo":        {},
	".parcel-cache": {},

	// Other tool state
	".gradle":    {},
	".terraform": {},
	".eggs":      {},
	".devenv":    {},
	".direnv":    {},

	// IDE / editor
	".idea":   {},
	".vscode": {},
	".vs":     {},
}

// SkipDir reports whether a directory should be pruned.
// path is the full directory path; name is its basename.
// Order: built-in skips and --ignore patterns (basename), then .gitignore.
func (m *Matcher) SkipDir(path, name string) bool {
	if name == "" {
		return false
	}
	if _, ok := vcsDirs[name]; ok {
		return true
	}
	if _, ok := defaultSkipDirs[name]; ok && !m.keepDefaultDirs {
		return true
	}
	if m.matchesSkipPattern(name) {
		return true
	}
	return m.git != nil && m.git.ignored(path, true)
}

// IncludeFile reports whether the file at path should be searched.
// Order: --ignore basename patterns, .gitignore, then extension allow-list.
func (m *Matcher) IncludeFile(path string) bool {
	base := filepath.Base(path)
	if _, ok := vcsDirs[base]; ok {
		return false // in a git worktree or submodule, .git is a file
	}
	if m.matchesSkipPattern(base) {
		return false
	}
	if m.git != nil && m.git.ignored(path, false) {
		return false
	}
	ext := strings.TrimPrefix(filepath.Ext(base), ".")
	if len(m.includeExts) == 0 {
		return true
	}
	if ext == "" {
		return false // e.g. Makefile — no extension, filtered mode
	}
	_, ok := m.includeExts[strings.ToLower(ext)]
	return ok
}

// matchesSkipPattern reports whether name matches any user skip pattern.
// Supports exact basename match and path.Match globs (e.g. "tmp*", "*.cache").
// Patterns were trimmed in New.
func (m *Matcher) matchesSkipPattern(name string) bool {
	for _, p := range m.skipPatterns {
		if p == name {
			return true
		}
		if ok, err := filepath.Match(p, name); err == nil && ok {
			return true
		}
	}
	return false
}
