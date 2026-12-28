# Architecture

fsearch is one pipeline: a single goroutine walks the tree, a pool of workers scans
files, and a single goroutine prints.

```mermaid
flowchart LR
  W["walker<br/>1 goroutine"] -->|paths| S1["scanner"] & S2["scanner"] & S3["scanner"]
  I["ignore<br/>skip rules"] -.- W
  S1 & S2 & S3 -->|matches| P["output<br/>1 goroutine"]
  P --> O[stdout]
```

| Package | Job |
|---------|-----|
| [`cmd/fsearch`](../cmd/fsearch) | Flags, exit codes, progress line, writing to the terminal |
| [`internal/searcher`](../internal/searcher) | The pipeline (`searcher.go`), reading files (`scan.go`), finding hits (`matcher.go`) |
| [`internal/walker`](../internal/walker) | Walks the tree and asks a `Filter` what to skip |
| [`internal/ignore`](../internal/ignore) | The `Filter`: built-in skips, `--ignore`, `.gitignore`, `--ext` |
| [`internal/output`](../internal/output) | Grep-style and JSON formatting |

## Which files are searched

Checks run in this order, and the first one that says "skip" wins:

1. Symlinks and special files (sockets, devices). A symlink given as the search path is followed.
2. Version control directories such as `.git`.
3. The built-in skip list: `node_modules`, `vendor`, `build`, and [others](../internal/ignore/ignore.go).
4. `--ignore` globs, matched against the file or directory name.
5. `.gitignore`: the deepest file with a matching rule decides, as in git.
6. `--ext`, for files only.
7. Binary content: a NUL byte in the first 8 KiB.

A directory that you name as the search path is never skipped itself, so
`fsearch TODO node_modules` works.

## Design decisions

**Search the buffer, not the lines.** Splitting a file into lines and testing each one
spends most of its time on lines that do not match. The scanner instead looks for the
keyword in a whole 128 KiB buffer with `bytes.Index`, which uses SIMD instructions, and
only works out line boundaries and line numbers around a hit. A regex gets the same
treatment when every match has to start with fixed text: `func \w+Error` first looks for
`func `. Each worker reuses its buffer from file to file.

**Buffers end at a line break and grow when they must.** So a line can have any length,
and searching a huge log file for something rare takes only a few megabytes of memory.
There are two exceptions. The matches of a file are held until the file is done, so memory
grows with the number of matches. And with `-C`, a hit may need lines from either side of
a buffer edge, so the whole file is loaded.

**Ignoring case has a fast path.** Lowercasing only ASCII letters keeps byte positions the
same and is fast. It gives the right answer for an ASCII keyword unless the text contains
one of the two other characters that Unicode treats as ASCII letters when case is ignored:
`K` (the kelvin sign) and `ſ` (long s). Those buffers, and keywords that are not ASCII, are
matched with a case-insensitive regex. So `-i` always agrees with `-i -e`. A test checks
every Unicode character to prove that there are only two.

**A match carries its highlight positions.** The code that decides whether a line matches
also says where, so the printer cannot highlight something different from what was found.

**One file's matches stay together.** Workers finish in any order, so the order of files
varies between runs. Within one file, matches are sent as one block, and the printer
relies on that to merge overlapping context.

**One bad file does not stop a search.** An unreadable file produces a warning on
stderr and, as with grep, exit code 2, because the result may be incomplete.

**One Ctrl+C is always enough.** Canceling stops the walk and the workers, but it cannot
interrupt a read from an idle pipe or a write to a paused pager. After 200 ms the program
exits anyway.

## How it is checked

| Check | Against |
|-------|---------|
| `FuzzScan` | One plain regex per line, with buffers small enough to split every line |
| `TestGitignoreAgainstGit`, `…Random` | The files that `git ls-files` reports for the same tree |
| CI | Race detector on Linux and macOS, lint, 30 seconds of fuzzing, Windows build |
