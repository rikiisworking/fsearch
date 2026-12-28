# fsearch

[![CI](https://github.com/rikiisworking/fsearch/actions/workflows/ci.yml/badge.svg)](https://github.com/rikiisworking/fsearch/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/rikiisworking/fsearch)](https://goreportcard.com/report/github.com/rikiisworking/fsearch)
[![Go](https://img.shields.io/github/go-mod/go-version/rikiisworking/fsearch?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

Search file contents from the terminal. Like `grep -r`, but it uses all your CPU cores,
respects `.gitignore`, and leaves out `node_modules` without being asked.

![fsearch in a terminal: a literal search, a case-insensitive search with context, and JSON output](docs/demo.svg)

- **Fast.** Up to 2.8× faster than GNU grep on the Go source tree ([benchmark](#benchmark)).
- **Skips the noise.** Nested `.gitignore` files, binaries, and dependency and build directories.
- **Readable.** Colors, merged context blocks, and a progress line that stays out of your results.
- **Works in scripts.** JSON output, plain text in pipes, and the same exit codes as grep.

## Install

```bash
go install github.com/rikiisworking/fsearch/cmd/fsearch@latest
```

Or from a clone: `make install` builds it into `~/.local/bin` and, if that directory is
not on your `PATH`, adds it in `~/.bashrc` (`~/.zshrc` for zsh). You need Go 1.25 or newer.

Linux is the main platform. The tests also run on macOS, and Windows is built but not tested.

## Usage

```bash
fsearch TODO                        # search the current directory
fsearch todo ./internal -i          # ignore case, search one directory
fsearch TODO . --ext go,md -C 2     # only .go and .md, 2 lines of context
fsearch 'TODO|FIXME' . -e           # regular expression
fsearch TODO . --ignore '*_test.go' # leave out more files
fsearch TODO . --json | jq .path    # machine-readable output
```

| Flag | Meaning |
|------|---------|
| `-i`, `--ignore-case` | Match without regard to case |
| `-e`, `--regex` | Treat the keyword as a regular expression ([RE2 syntax](https://github.com/google/re2/wiki/Syntax)) |
| `-C`, `--context N` | Show N lines before and after each match |
| `--ext go,md` | Search only files with these extensions |
| `--ignore GLOB` | Skip files and directories whose name matches (repeatable or comma-separated) |
| `--no-gitignore` | Do not use `.gitignore` files |
| `--no-ignore` | Do not use `.gitignore` files or the built-in skip list |
| `--json` | Print one JSON object per match |
| `--no-color`, `--no-progress` | Turn off colors or the progress line |
| `--workers N` | Search N files at a time (default: number of CPUs) |

| Exit code | Meaning |
|-----------|---------|
| 0 | Match found |
| 1 | No match |
| 2 | Error, or a file could not be read (even if others matched) |
| 130 | Interrupted with Ctrl+C |

`make man` opens the full manual.

### JSON

One object per line. `before` and `after` appear with `-C`.

```json
{"path":"a.txt","line":2,"content":"TODO: fix","before":["line above"],"after":["line below"]}
```

## Benchmark

Searching the Go 1.26 source tree (128 MB, 11,474 files) for the same matches:

| Search | fsearch | GNU grep 3.12 | |
|--------|--------:|--------------:|-|
| `TODO` | 52 ms | 94 ms | 1.8× faster |
| `todo`, ignoring case | 65 ms | 184 ms | 2.8× faster |
| `func [A-Za-z]+Error`, regex | 58 ms | 165 ms | 2.8× faster |
| `TODO`, 2 lines of context | 54 ms | 97 ms | 1.8× faster |
| `return`, 156,000 matches | 159 ms | 188 ms | 1.2× faster |

Median of 10 runs with files already in the disk cache, on an Intel i5-1335U (12 threads)
under WSL2. `grep -rnI` against `fsearch --no-ignore`, so that both search every file.
grep uses one core and fsearch uses all of them, so expect less of a gain on fewer cores.

## Limitations

- The order of files can change between runs, because they are searched in parallel.
  Matches within one file are always in order.
- Directories named `build`, `bin`, `dist`, `vendor` and
  [a few others](internal/ignore/ignore.go) are skipped even when they hold source code.
  Name the directory or use `--no-ignore` to search them.
- `.git/info/exclude` and your global gitignore file are not read.
- Some rare `.gitignore` bracket patterns, such as `[[:alpha:]]`, are not supported.
- The matches in one file are kept in memory until that file is done, so a huge file in
  which most lines match needs a lot of memory.
- `--json` replaces bytes that are not valid UTF-8 with `U+FFFD`.
- A match cannot span lines, and files must be UTF-8 or another ASCII-compatible encoding.

If you need more than this, use [ripgrep](https://github.com/BurntSushi/ripgrep). fsearch
is deliberately small and easy to read.

## How it works

One goroutine walks the tree, a pool of workers searches files, and one goroutine prints.
Most of the speed comes from searching whole buffers for the keyword and working out
lines only around a hit. [docs/architecture.md](docs/architecture.md) has the diagram and
the design decisions, and [CONTRIBUTING.md](CONTRIBUTING.md) explains how to build and test.

I built fsearch with AI coding agents, as practice in directing and reviewing their work.
The rules they follow are in [AGENTS.md](AGENTS.md).

## License

[MIT](LICENSE)
