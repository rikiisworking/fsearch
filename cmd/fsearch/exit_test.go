package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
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
		{"unreadable file", errSkipped, 2, ""},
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
		"words.txt":       "help completion\n",
		"a,b.txt":         "comma  gap\n",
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
		{"command names are keywords", []string{"completion", root}, 0, []string{"words.txt"}, nil, ""},
		{"help is a keyword", []string{"help", root}, 0, []string{"words.txt"}, nil, ""},
		{"spaces are a keyword", []string{"  ", root}, 0, []string{"comma  gap"}, []string{"words.txt"}, ""},
		{"ignore with trailing slash", []string{"TODO", root, "--ignore", "sub/"}, 0, []string{"TODO a"}, []string{"TODO md"}, ""},
		{"ignore with a path", []string{"TODO", root, "--ignore", "./sub"}, 2, nil, []string{"\n"}, "slash"},
		{"ignore with a bad glob", []string{"TODO", root, "--ignore", "["}, 2, nil, []string{"\n"}, "syntax error"},
		{"too many workers", []string{"TODO", root, "--workers", "9223372036854775807"}, 2, nil, []string{"\n"}, "workers"},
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

func TestCLIUnreadableFile(t *testing.T) {
	root := t.TempDir()
	good, bad := filepath.Join(root, "good"), filepath.Join(root, "bad")
	for _, path := range []string{good, bad} {
		if err := os.WriteFile(path, []byte("TODO\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(bad, 0); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Open(bad); err == nil {
		f.Close()
		t.Skip("running as root: permissions do not apply")
	}
	// Like grep: 2 with or without a match, and matches are still printed.
	if code, stdout, _ := runCLI(t, "TODO", root); code != 2 || !strings.Contains(stdout, "TODO") {
		t.Errorf("directory: code %d, stdout %q; want 2 and the match", code, stdout)
	}
	if code, _, stderr := runCLI(t, "TODO", bad); code != 2 || strings.Count(stderr, "\n") != 1 {
		t.Errorf("file: code %d, stderr %q; want 2 and one warning", code, stderr)
	}
}

// TestMain lets a test run this binary as fsearch itself.
func TestMain(m *testing.M) {
	if os.Getenv("FSEARCH_RUN_MAIN") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestInterruptWhileBlocked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs SIGINT and /dev/stdin")
	}
	cmd := exec.Command(os.Args[0], "TODO", "/dev/stdin")
	cmd.Env = append(os.Environ(), "FSEARCH_RUN_MAIN=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdin, err := cmd.StdinPipe() // stays open and silent
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	time.Sleep(500 * time.Millisecond) // let it reach the blocked read
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		if code := cmd.ProcessState.ExitCode(); code != exitInterrupted || stderr.Len() > 0 {
			t.Errorf("exit code = %d, stderr %q; want %d and nothing", code, stderr.String(), exitInterrupted)
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("still running 10s after Ctrl+C")
	}
}

func TestCLIVersion(t *testing.T) {
	code, stdout, _ := runCLI(t, "--version")
	if code != 0 || !strings.HasPrefix(stdout, "fsearch version ") {
		t.Errorf("--version: code %d, output %q", code, stdout)
	}
}

func TestProgressClear(t *testing.T) {
	var screen bytes.Buffer
	p := newProgressWriter(&screen)
	p.clear() // nothing on screen yet
	if screen.Len() != 0 {
		t.Errorf("clear without a status line wrote %q", screen.String())
	}
	p.fileDone("a", 0)
	p.clear()
	if !strings.HasSuffix(screen.String(), " \r") {
		t.Errorf("status line not erased: %q", screen.String())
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
