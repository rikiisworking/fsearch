package ignore

import (
	"bytes"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// writeTree creates files (path -> content) under a new temporary directory.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// included walks root like internal/walker does and returns the files that m
// includes, relative to root and sorted.
func included(t *testing.T, root string, m *Matcher) []string {
	t.Helper()
	var got []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && m.SkipDir(path, d.Name()) {
				return fs.SkipDir
			}
			return m.EnterDir(path)
		}
		if m.IncludeFile(path) && d.Name() != ".gitignore" {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			got = append(got, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	slices.Sort(got)
	return got
}

func TestGitignoreTree(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		root  string // search root inside the tree; "" = top
		want  []string
	}{
		{
			name: "root file",
			files: map[string]string{
				".gitignore": "*.log\nsecret/\n",
				"a.go":       "", "debug.log": "", "secret/key.go": "",
			},
			want: []string{"a.go"},
		},
		{
			name: "nested file applies to its own directory only",
			files: map[string]string{
				"sub/.gitignore": "/gen\n",
				"sub/gen/x.go":   "", "gen/y.go": "", "sub/deep/gen/z.go": "",
			},
			want: []string{"gen/y.go", "sub/deep/gen/z.go"},
		},
		{
			name: "deeper file overrides its parent",
			files: map[string]string{
				".gitignore":     "*.log\n",
				"sub/.gitignore": "!keep.log\n",
				"keep.log":       "", "sub/keep.log": "", "sub/other.log": "",
			},
			want: []string{"sub/keep.log"},
		},
		{
			name: "parent files up to the repository apply",
			files: map[string]string{
				".gitignore": "*.log\n/sub/gen/\n",
				".git/HEAD":  "",
				"sub/a.go":   "", "sub/a.log": "", "sub/gen/x.go": "",
			},
			root: "sub",
			want: []string{"a.go"},
		},
		{
			name: "parent files outside a repository do not apply",
			files: map[string]string{
				".gitignore": "*.log\n",
				"sub/a.log":  "",
			},
			root: "sub",
			want: []string{"a.log"},
		},
		{
			name: "an ignored directory can be searched by name",
			files: map[string]string{
				".gitignore": "sub/\n",
				".git/HEAD":  "",
				"sub/a.go":   "",
			},
			root: "sub",
			want: []string{"a.go"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := filepath.Join(writeTree(t, tt.files), tt.root)
			m := New(nil, nil)
			if err := m.UseGitignore(root); err != nil {
				t.Fatalf("UseGitignore: %v", err)
			}
			if got := included(t, root, m); !slices.Equal(got, tt.want) {
				t.Errorf("included = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGitignoreTreeRelativeRoot(t *testing.T) {
	top := writeTree(t, map[string]string{
		".gitignore":  "*.log\n",
		".git/HEAD":   "",
		"a/.hidden/x": "", "a/x.log": "", "b/y": "", "b/y.log": "",
	})
	t.Chdir(filepath.Join(top, "a"))

	for root, want := range map[string][]string{
		".":    {".hidden/x"},
		"../b": {"y"},
		"..":   {"a/.hidden/x", "b/y"},
	} {
		m := New(nil, nil)
		if err := m.UseGitignore(root); err != nil {
			t.Fatalf("UseGitignore(%q): %v", root, err)
		}
		if got := included(t, root, m); !slices.Equal(got, want) {
			t.Errorf("root %q: included = %q, want %q", root, got, want)
		}
	}
}

func TestExplicitFileIsNeverGitignored(t *testing.T) {
	top := writeTree(t, map[string]string{".gitignore": "*.log\n", ".git/HEAD": "", "a.log": ""})
	file := filepath.Join(top, "a.log")
	m := New(nil, nil)
	if err := m.UseGitignore(file); err != nil {
		t.Fatalf("UseGitignore: %v", err)
	}
	if !m.IncludeFile(file) {
		t.Error("a file passed as the search root should be searched")
	}
}

// TestGitignoreAgainstGit compares our decisions with git itself.
func TestGitignoreAgainstGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}

	files := map[string]string{
		".gitignore": strings.Join([]string{
			"# comment", "", "*.log", "!keep.log", "/top", "dir-only/", "a/b", "x/*",
			"**/deep.txt", "trail/**", "mid/**/leaf", `\#hash`, `\!bang`, `space\ `, "trim   ",
			"[!a]class", "[b-d]range", "q?", "two**stars", "node/", "!node/keep", "/*.root", "crlf\r",
		}, "\n"),
		"sub/.gitignore":     "!*.log\n/only-here\nnested/x\n",
		"sub/sub/.gitignore": "*.log\n!/special.log\n",
	}
	names := []string{
		"a.log", "keep.log", "top", "dir-only", "dir-only/f", "a/b", "b", "x/1", "x/y/2", "deep.txt",
		"trail/f", "trail/g/h", "mid/leaf", "mid/n/leaf", "mid/n/o/leaf", "mid/other", "#hash", "!bang",
		"space ", "trim", "aclass", "bclass", "crange", "erange", "q1", "q12", "twoXstars", "node/keep",
		"f.root", "crlf", "nested/x", "only-here", "special.log", "plain.go",
	}
	for i, name := range names {
		files["l1/"+name] = ""
		files["sub/"+name] = ""
		files["sub/sub/"+name] = ""
		// A name cannot be both a file and a directory at one level.
		if !slices.ContainsFunc(names[:i], func(n string) bool { return strings.HasPrefix(name, n+"/") }) {
			files[name] = ""
		}
	}
	for _, dir := range []string{"", "l1/", "sub/", "sub/sub/"} {
		delete(files, dir+"dir-only") // keep the directory form
	}

	root := writeTree(t, files)
	kept := compareWithGit(t, root, "")
	compareWithGit(t, root, "sub")
	if kept < 20 || kept == len(files) {
		t.Errorf("weak fixture: git keeps %d of %d files", kept, len(files))
	}
}

// TestGitignoreAgainstGitRandom does the same for generated trees.
func TestGitignoreAgainstGitRandom(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	parts := []string{"a", "b", "ab", "abc", "*", "**", "a*", "*b", "?", "[ab]", "[!a]*", "a.go", "*.go"}
	dirs := []string{"", "a/", "b/", "a/b/", "a/ab/", "b/a/", "a/b/ab/"}
	for seed := range uint64(25) {
		rng := rand.New(rand.NewPCG(seed, 0))
		pattern := func() string {
			p := parts[rng.IntN(len(parts))]
			for rng.IntN(5) < 2 {
				p += "/" + parts[rng.IntN(len(parts))]
			}
			if rng.IntN(4) == 0 {
				p = "/" + p
			}
			if rng.IntN(4) == 0 {
				p += "/"
			}
			if rng.IntN(3) == 0 {
				p = "!" + p
			}
			return p
		}
		files := map[string]string{}
		for _, dir := range dirs {
			for _, name := range []string{"x", "abc", "a.go", "b.go", "zb"} {
				files[dir+name] = ""
			}
			if dir == "" || rng.IntN(3) == 0 {
				files[dir+".gitignore"] = strings.Join([]string{pattern(), pattern(), pattern()}, "\n")
			}
		}
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			compareWithGit(t, writeTree(t, files), "")
			if t.Failed() {
				for name, content := range files {
					if content != "" {
						t.Logf("%s: %q", name, content)
					}
				}
			}
		})
	}
}

// compareWithGit checks a search of dir inside the tree at root against the
// files that git does not ignore. It returns how many files those are.
func compareWithGit(t *testing.T, root, dir string) int {
	t.Helper()
	searchRoot := filepath.Join(root, dir)
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", searchRoot}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "XDG_CONFIG_HOME="+root)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, stderr.String())
		}
		return string(out)
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		git("init", "-q", root)
	}
	out := git("ls-files", "-z", "--others", "--exclude-standard")

	var want []string
	for _, name := range strings.Split(strings.TrimSuffix(out, "\x00"), "\x00") {
		if name != "" && filepath.Base(name) != ".gitignore" {
			want = append(want, name)
		}
	}
	slices.Sort(want)

	m := New(nil, nil)
	if err := m.UseGitignore(searchRoot); err != nil {
		t.Fatalf("UseGitignore: %v", err)
	}
	got := included(t, searchRoot, m)
	for _, name := range got {
		if !slices.Contains(want, name) {
			t.Errorf("git ignores %q, we do not", name)
		}
	}
	for _, name := range want {
		if !slices.Contains(got, name) {
			t.Errorf("we ignore %q, git does not", name)
		}
	}
	return len(want)
}
