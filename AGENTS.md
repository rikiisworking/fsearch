# AGENTS.md

Instructions for AI coding agents working on fsearch. People: see [CONTRIBUTING.md](CONTRIBUTING.md).

## Project

fsearch is a concurrent Go CLI for recursive keyword and regex search in file contents.
Linux is the main platform. macOS is tested in CI, and Windows is only built there.

## Commands

| Task | Command |
|------|---------|
| Build | `make build` |
| Test (race detector on) | `make test` |
| Lint | `make lint` |
| Fuzz the scanner | `make fuzz` |
| Benchmark | `make bench` |

## Architecture

Read [docs/architecture.md](docs/architecture.md) first. In short: `cmd/fsearch` →
`searcher` → `walker` + `ignore`, and `cmd/fsearch` → `output`. Nothing in `internal/`
imports `cmd/`.

- Small, focused packages. No global mutable state.
- Pass `context.Context` wherever there is I/O or a loop that may need to stop.
- Wrap errors with `%w`. Users see them as `fsearch: <message>`, so no package-name prefixes.
- A problem with one file is a warning and exit code 2, never a reason to stop the search.
- No new dependency without a strong reason.

## Working rules

- Plan first for a change that touches several files or is not trivial.
- New logic needs tests, preferably table-driven.
- A change to `scan.go` or `matcher.go` needs `make fuzz` and `make bench`.
- A change to ignore rules must keep the `TestGitignoreAgainstGit` tests passing.
- A change to flags or behavior must also update `--help`, `README.md` and `docs/fsearch.1`.
- Refactor to fix a concrete problem, not for its own sake.
- Style: gofmt, short functions, early returns, clear names over clever code.
