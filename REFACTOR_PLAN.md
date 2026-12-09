# fsearch — Refactor Plan

Findings from 4-axis code review (bug/risk, architecture, dead code, standards).
Steps ordered: safety first, then architecture, then polish.
Each step is a standalone commit. No step breaks the build or tests.

**Status (2026-12-09):** Steps 1–5 done (1 verified as no-op; 2–5 applied).
Steps 6–15 remain open. Per `docs/refactor-smells.md`, purity-only steps (7–15)
stay deferred until one of that doc's "Revisit when" triggers fires.

---

## Step 1 — `workers` validation (no-op, verified)

**File:** `cmd/fsearch/main.go`
**Status:** Already correct. The guard is `workers < 0`, and `main_test.go` covers `--workers -1`.
**Do not** change it to `< 1`: the flag default is `0` (= NumCPU), so `< 1` would reject plain `fsearch TODO .`.

---

## Step 2 — Remove nil-receiver self-heal in `Printer.WriteMatch` (risk)

**File:** `internal/output/output.go`
**Finding:** Nil receiver silently allocates a new `Printer`, mutations don't persist.
**Change:** Remove the nil-receiver guard. Callers always pass a valid `*Printer`; the guard is dead safety theater.

```go
// remove this block entirely:
if p == nil {
    p = &Printer{...}
}
```

---

## Step 3 — Remove dead `output.WriteMatch` standalone function (dead code)

**File:** `internal/output/output.go`
**Finding:** Exported `WriteMatch(w, m)` function only called from `output_test.go:21`. Never used in production.
**Change:** Delete the function. Update `output_test.go` to construct a `Printer` and call `p.WriteMatch(m)` instead.

---

## Step 4 — Remove dead nil-check on `p` in `highlightContent` (nit/dead code)

**File:** `internal/output/output.go:245`
**Finding:** `p` is always assigned before `highlightContent` is called. Nil check is unreachable.
**Change:** Delete the nil guard inside `highlightContent`.

---

## Step 5 — Add guard in `blockEnd` / `pendingEnd` before index (risk)

**File:** `internal/output/output.go:137`
**Finding:** `blockEnd` indexes `pending[0]` without checking length.
**Change:** Add early return if `len(p.pending) == 0` at the top of `pendingEnd`.

```go
func (p *Printer) pendingEnd() {
    if len(p.pending) == 0 {
        return
    }
    // ... existing logic
}
```

---

## Step 6 — Document `OnError` goroutine-safety contract (risk)

**File:** `internal/searcher/searcher.go`
**Finding:** `Options.OnError` and `Options.OnFileDone` are called from worker goroutines; no warning for callers.
**Change:** Add godoc to both fields stating the callback must be goroutine-safe.

```go
// OnError is called from multiple goroutines concurrently.
// The callback must be goroutine-safe (e.g. use a mutex or atomic).
OnError func(path string, err error)

// OnFileDone is called from worker goroutines concurrently.
// The callback must be goroutine-safe.
OnFileDone func()
```

---

## Step 7 — Move `matchWriter` interface to `internal/output` (architecture)

**File:** `cmd/fsearch/main.go` → `internal/output/output.go`
**Finding:** `matchWriter` interface defined in `cmd/` couples the command to implementation details. Belongs in `output`.
**Change:**
1. Add `type MatchWriter interface { WriteMatch(Match); Flush() }` to `internal/output/output.go`.
2. Verify `Printer` and `JSONPrinter` already satisfy it (they do).
3. Replace `matchWriter` usage in `main.go` with `output.MatchWriter`.
4. Delete the local `matchWriter` definition in `main.go`.

---

## Step 8 — Extract `newPrinter` helper from `run()` (standards)

**File:** `cmd/fsearch/main.go`
**Finding:** `run()` mixes printer selection, goroutine setup, result consumption. Printer creation is 10+ lines inline.
**Change:** Extract:

```go
func newPrinter(opts runOptions) output.MatchWriter {
    if opts.json {
        return &output.JSONPrinter{}
    }
    return &output.Printer{
        Keyword:     opts.keyword,
        IgnoreCase:  opts.ignoreCase,
        NoColor:     opts.noColor,
        Regex:       opts.compiledRegex,
    }
}
```

---

## Step 9 — Extract `RunE` body into validated `config` + `run` (standards)

**File:** `cmd/fsearch/main.go`
**Finding:** `RunE` closure is 31 lines: arg extraction, validation, config mapping, context setup, run call.
**Change:** Extract validation into `validateArgs(args []string, workers int) error` and config mapping into `cliConfig.toRunOptions()`. `RunE` becomes 5–8 lines.

---

## Step 10 — Extract `clampBounds` from `collectContextMatches` (standards)

**File:** `internal/searcher/searcher.go:L294-L337`
**Finding:** Boundary arithmetic for before/after context windows is inline and hard to follow.
**Change:** Extract:

```go
func clampBounds(idx, window, total int) (start, end int) {
    start = idx - window
    if start < 0 {
        start = 0
    }
    end = idx + window + 1
    if end > total {
        end = total
    }
    return
}
```

---

## Step 11 — Extract `scanFile` binary-check + scanner setup (standards)

**File:** `internal/searcher/searcher.go:L268-L291`
**Finding:** `scanFile` fast-path mixes binary detection, scanner creation, and match loop.
**Change:** Extract `isBinaryContent(buf []byte) bool` (already close to this) and `newLineScanner` is already extracted — ensure `scanFile` only calls them, no inline scanner init.

---

## Step 12 — Extract context-line rendering from `flushPending` (standards)

**File:** `internal/output/output.go:L147-L196`
**Finding:** `flushPending` is 50 lines with deep nesting. Inner loop at L177–190 renders context lines.
**Change:** Extract `writeContextLines(lines []string, lineNums []int, matchLine int)` method. `flushPending` orchestrates; helper renders.

---

## Step 13 — Move global color instances into struct / init (standards)

**File:** `internal/output/output.go:L20-L46`
**Finding:** Package-level `sync.OnceValue` color singletons = global mutable state. Violates AGENTS.md rule.
**Change:** Move color construction into `Printer` struct fields (set at construction time). `JSONPrinter` needs no colors. Removes the global state.

```go
type Printer struct {
    // ... existing fields
    colorPath  *color.Color  // initialized in NewPrinter
    colorLine  *color.Color
    colorMatch *color.Color
}
```

Add `NewPrinter(opts PrinterOptions) *Printer` constructor that sets them.

---

## Step 14 — Add missing godoc to exported/key unexported symbols (standards)

**Files:** `internal/output/output.go`, `internal/searcher/searcher.go`
**Finding:** Several public and key unexported functions lack godoc (`flushPending`, `collectContextMatches`, `highlightSpans`, `WriteMatch` method).
**Change:** Add one-line godoc to each. No behavior change.

---

## Step 15 — (Optional) Inject `io.Reader` into `searchFile` for testability (architecture)

**File:** `internal/searcher/searcher.go`
**Finding:** `searchFile` opens files directly via `os.Open` — untestable without real FS.
**Change:** Extract `scanReader(r io.Reader, opts FileOptions) ([]Match, error)`. `searchFile` opens file, calls `scanReader`. Tests can pass `strings.NewReader(...)` directly.

This is the largest seam improvement but also the most invasive. Do last.

---

## Summary

| Step | Area | Risk | Size |
|------|------|------|------|
| 1 | Bug fix: workers validation | Low | 1 line |
| 2 | Risk: nil-receiver Printer | Low | 5 lines deleted |
| 3 | Dead code: standalone WriteMatch | Low | 10 lines deleted |
| 4 | Dead code: nil check in highlightContent | Low | 3 lines deleted |
| 5 | Risk: pendingEnd index guard | Low | 3 lines added |
| 6 | Risk: OnError godoc contract | Low | 4 lines added |
| 7 | Arch: move matchWriter to output | Medium | move + rename |
| 8 | Standards: extract newPrinter | Low | ~15 lines |
| 9 | Standards: shrink RunE | Low | ~20 lines |
| 10 | Standards: extract clampBounds | Low | ~10 lines |
| 11 | Standards: split scanFile | Low | ~10 lines |
| 12 | Standards: split flushPending | Medium | ~20 lines |
| 13 | Standards: remove global colors | Medium | ~30 lines, adds constructor |
| 14 | Standards: add godoc | Low | comments only |
| 15 | Arch: inject io.Reader | High | ~40 lines, test updates |
