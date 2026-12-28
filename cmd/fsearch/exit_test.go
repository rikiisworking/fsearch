package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExitCode(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		want   int
		stderr string
	}{
		{"match", nil, 0, ""},
		{"no match", errNoMatch, 1, ""},
		{"interrupted", fmt.Errorf("walk: %w", context.Canceled), 130, ""},
		{"error", errors.New("boom"), 2, "fsearch: boom\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			if got := exitCode(tt.err, &stderr); got != tt.want {
				t.Errorf("exit code = %d, want %d", got, tt.want)
			}
			if stderr.String() != tt.stderr {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.stderr)
			}
		})
	}
}

// runCLI runs fsearch as a user would and returns its exit code and output.
func runCLI(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := newRootCmd()
	cmd.SetArgs(args)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	code = exitCode(cmd.Execute(), &errOut)
	return code, out.String(), errOut.String()
}

func TestCLIEndToEnd(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{
		"a.go":            "// TODO a\n",
		"-dash.txt":       "--flag\n",
		"build/gen.go":    "// TODO built\n",
		"sub/.gitignore":  "*.gen\n",
		"sub/x.gen":       "TODO ignored\n",
		"sub/one-line.md": "TODO md\n",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name    string
		args    []string
		code    int
		present []string
		absent  []string
		stderr  string
	}{
		{"default skips", []string{"TODO", root}, 0, []string{"TODO a", "TODO md"}, []string{"built", "ignored"}, ""},
		{"no-gitignore", []string{"TODO", root, "--no-gitignore"}, 0, []string{"ignored"}, []string{"built"}, ""},
		{"no-ignore", []string{"TODO", root, "--no-ignore"}, 0, []string{"ignored", "built"}, nil, ""},
		{"context separator", []string{"TODO", root, "-C", "1"}, 0, []string{"\n--\n"}, nil, ""},
		{"keyword starting with a dash", []string{"--", "--flag", root}, 0, []string{"-dash.txt"}, nil, ""},
		{"no match is silent", []string{"absent", root}, 1, nil, []string{"\n"}, ""},
		{"missing path", []string{"TODO", filepath.Join(root, "nope")}, 2, nil, []string{"\n"}, "nope"},
		{"bad regex", []string{"(", root, "-e"}, 2, nil, []string{"\n"}, "invalid regex"},
		{"bad flag", []string{"x", root, "--bogus"}, 2, nil, []string{"\n"}, "unknown flag"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runCLI(t, tt.args...)
			if code != tt.code {
				t.Errorf("exit code = %d, want %d (stderr %q)", code, tt.code, stderr)
			}
			for _, s := range tt.present {
				if !strings.Contains(stdout, s) {
					t.Errorf("stdout misses %q: %q", s, stdout)
				}
			}
			for _, s := range tt.absent {
				if strings.Contains(stdout, s) {
					t.Errorf("stdout should not contain %q: %q", s, stdout)
				}
			}
			if (tt.stderr == "") != (stderr == "") || !strings.Contains(stderr, tt.stderr) {
				t.Errorf("stderr = %q, want %q", stderr, tt.stderr)
			}
		})
	}
}

func TestCLIVersion(t *testing.T) {
	code, stdout, _ := runCLI(t, "--version")
	if code != 0 || !strings.HasPrefix(stdout, "fsearch version ") {
		t.Errorf("--version: code %d, output %q", code, stdout)
	}
}

func TestProgressAboveErasesStatusLine(t *testing.T) {
	var screen bytes.Buffer
	p := newProgressWriter(&screen)
	p.minGap = 0

	p.fileDone("a", 1)
	fmt.Fprintln(p.above(&screen), "a:1:hit")
	fmt.Fprintln(p.above(&screen), "a:2:hit") // nothing left to erase

	status := "fsearch: 1 files, 1 matches"
	want := "\r" + status + "\r" + strings.Repeat(" ", len(status)) + "\ra:1:hit\na:2:hit\n"
	if got := screen.String(); got != want {
		t.Errorf("screen = %q, want %q", got, want)
	}
}
