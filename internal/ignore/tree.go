package ignore

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// gitignoreTree holds the .gitignore files that apply during one walk.
//
// All paths are kept relative to one top directory: the git repository that
// contains the search root, or the search root itself outside a repository.
type gitignoreTree struct {
	root   string // search root as the walk spells it
	prefix string // root relative to top, slash-separated; "" when they are equal
	// scopes maps an entered directory (relative to top) to the nearest scope
	// that applies to its entries.
	scopes map[string]*scope
}

// scope is one .gitignore file. A deeper file takes precedence over its parent.
type scope struct {
	dir    string // directory of the file, relative to top
	rules  *Gitignore
	parent *scope
}

// newGitignoreTree reads the .gitignore files above root. The tree is usable
// even when an error is returned.
func newGitignoreTree(root string) (*gitignoreTree, error) {
	t := &gitignoreTree{root: filepath.Clean(root), scopes: map[string]*scope{}}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return t, err
	}
	top := findRepoRoot(absRoot)
	rel, err := filepath.Rel(top, absRoot)
	if err != nil {
		return t, err
	}
	if rel == "." {
		return t, nil
	}
	t.prefix = filepath.ToSlash(rel)

	// Read every directory from top down to, but not including, root.
	var errs []error
	dir := ""
	for _, elem := range strings.Split(t.prefix, "/") {
		errs = append(errs, t.load(dir, filepath.Join(top, filepath.FromSlash(dir))))
		dir = join(dir, elem)
	}
	return t, errors.Join(errs...)
}

// findRepoRoot returns the nearest directory at or above dir that contains
// .git, or dir itself when there is none.
func findRepoRoot(dir string) string {
	for d := dir; ; {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return dir
		}
		d = parent
	}
}

func (t *gitignoreTree) enter(path string) error {
	return t.load(t.rel(path), path)
}

// load records which scope applies inside dir, reading its .gitignore from path.
func (t *gitignoreTree) load(dir, path string) error {
	parent := t.scopes[parentDir(dir)]
	if dir == "" {
		parent = nil
	}
	t.scopes[dir] = parent

	file := filepath.Join(path, ".gitignore")
	rules, err := LoadGitignoreFile(file)
	if errors.Is(err, fs.ErrPermission) {
		// When the directory itself is locked, the walk reports it.
		if _, statErr := os.Lstat(file); statErr != nil {
			return nil
		}
	}
	if err != nil {
		return err
	}
	if rules != nil && len(rules.rules) > 0 {
		t.scopes[dir] = &scope{dir: dir, rules: rules, parent: parent}
	}
	return nil
}

// ignored reports whether path is ignored. The deepest .gitignore file with a
// matching rule decides.
func (t *gitignoreTree) ignored(path string, isDir bool) bool {
	name := t.rel(path)
	if name == t.prefix {
		return false // the user asked for the search root by name
	}
	for s := t.scopes[parentDir(name)]; s != nil; s = s.parent {
		inScope := name
		if s.dir != "" {
			inScope = name[len(s.dir)+1:]
		}
		if ignored, decided := s.rules.decide(inScope, isDir); decided {
			return ignored
		}
	}
	return false
}

// rel converts a path from the walk to a slash-separated path relative to top.
func (t *gitignoreTree) rel(path string) string {
	path = filepath.Clean(path)
	switch {
	case path == t.root:
		return t.prefix
	case t.root != ".":
		path = strings.TrimPrefix(path[len(t.root):], string(filepath.Separator))
	}
	return join(t.prefix, filepath.ToSlash(path))
}

func join(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

// parentDir returns the directory part of a slash-separated relative path.
func parentDir(name string) string {
	i := strings.LastIndexByte(name, '/')
	if i < 0 {
		return ""
	}
	return name[:i]
}
