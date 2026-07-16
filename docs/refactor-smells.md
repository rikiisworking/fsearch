# Known refactor smells (do not drive-by)

Status as of 2026-07-16 (post Sprint 5; branch `chore/refactor-smells` off `main`).

## Decision

A grilling pass asked: *is there space for refactoring?*

| Axis | Choice |
|------|--------|
| Motive | Clean for clean’s sake (purity), not a named next feature or today’s pain |
| Main risk to avoid | Time sink — churn with no user-visible gain |
| Budget considered | ≤ half day |
| Action | **Notes only** — document seams; **no** production/test refactor for purity |

Packages already match the intended layout (`cmd` → `searcher` / `walker` / `ignore` / `output`). That is not “no seams”; it means purity refactors need a stronger reason than aesthetics.

**Policy:** Do not start a refactor from this list unless something new is true — e.g. a feature fights a seam, a bug is hard to fix because of structure, or tests/maintenance pain is concrete. Prefer the smallest change that serves that reason.

---

## Smells (observed)

### 1. Double regex compile path

- **Where:** `cmd/fsearch/main.go` (`run` compiles for highlight) and `internal/searcher/matcher.go` (`newMatcher` for matching).
- **Smell:** `(?i)` + `regexp.Compile` rules exist in two places. CLI fail-fast and searcher fail-fast can drift.
- **Why leave it:** Highlight lives in `output`; matching lives in `searcher`. Bridging them “cleanly” is a design choice, not a free rename.
- **Revisit when:** Invalid-regex UX or ignore-case/regex interaction bugs appear twice, or you want one public compile API.

### 2. Case-fold logic split (match vs highlight)

- **Where:** `searcher.lineMatch` / literal matcher vs `output.indexKeyword` / `lowerWithOrigMap`.
- **Smell:** “Does this line hit?” and “where do we paint the hit?” use different case-fold strategies (searcher: full-line `ToLower` + contains; output: span-safe mapping for length-changing folds).
- **Why leave it:** Not pure duplication — highlight needs original byte spans; match only needs yes/no. Unifying without care risks highlight bugs (especially unicode).
- **Revisit when:** You need guaranteed parity between “matched” and “highlighted span” for exotic unicode, or a single span-producing matcher shared by both.

### 3. `output` depends on `searcher.Match`

- **Where:** `internal/output` imports `internal/searcher` for `Match`.
- **Smell:** Format layer knows the search domain type. Dependency arrow is convenient, not layered-pure.
- **Why leave it:** Lifting `Match` into a third package is import churn for a diagram win. One shared DTO across two internals is normal for a small CLI.
- **Revisit when:** A second consumer needs `Match` without pulling searcher, or you split libraries.

### 4. Fat orchestrator: `searcher.Search`

- **Where:** `internal/searcher/searcher.go` — ignore filter, gitignore load, walk, worker pool, emit mutex, `OnError` / `OnFileDone`.
- **Smell:** One function owns the pipeline. Harder to unit-test “just workers” in isolation without the walk path.
- **Why leave it:** Facade is the product API; tests already cover end-to-end and file-level paths. Splitting without a second caller is premature.
- **Revisit when:** You add alternate producers (e.g. stdin file list, watch mode) or need to mock walk heavily.

### 5. Fat formatter: `output.Printer`

- **Where:** `internal/output/output.go` — color, keyword/regex highlight, context-group coalesce, `--` separators.
- **Smell:** Several concerns in one type (~370 lines + large tests).
- **Why leave it:** Coalesce + highlight are exercised together in real output; splitting files/types without a second format style is mostly layout.
- **Revisit when:** You add another human layout (e.g. compact / IDE) or coalesce bugs dominate maintenance.

### 6. CLI `matchWriter` interface lives in `main`

- **Where:** `cmd/fsearch/main.go` — small interface over `output.Printer` / `JSONPrinter`.
- **Smell:** Interface sits at the edge, not in `output`.
- **Why leave it:** Idiomatic Go (accept interfaces at use site). Moving it “up” helps nobody today.
- **Revisit when:** Multiple commands or packages need the same writer abstraction.

### 7. Context path buffers whole file

- **Where:** `scanFile` → `readAllLines` when `ContextLines > 0`.
- **Smell:** Memory vs streaming trade-off; large files with `-C` pay full buffer cost.
- **Why leave it:** Correct Before/After is simpler with a line slice; MVP size is fine. This is performance design, not pure structure.
- **Revisit when:** Benchmarks or user reports show large-file + context pain.

---

## Explicit non-goals (from this pass)

- No new package solely to “look layered”
- No rewrite of walker/ignore boundaries (already small and interface-shaped)
- No ADR for “we didn’t refactor” — this file is enough
- No code changes tied to purity alone

---

## If you later pick one cleanup

Half-day purity ranking (only if policy above is satisfied):

1. **Regex compile seam** — highest leverage, localized, reduces dual fail-fast
2. Printer split (files/types) — medium effort, low user value alone
3. Lift `Match` — most churn per clarity gain

Default remains: **leave it**.

---

## Iteration program

Code changes from this list proceed only via **gated iterations** (one smell at a time, tests green, ship-or-stop):

| Iter | Scope | Default |
|------|--------|---------|
| 0 | This document (notes baseline) | **Done when committed** |
| 1 | Smell #1 — shared regex compile path | Optional; stop after 0 is OK |
| 2 | Smell #5 — printer file split (moves only) | Optional; weak purity case |
| 3+ | #2 / #3 / #4 / #6 / #7 | Only if a **Revisit when** trigger fires |

Do not drive-by refactor outside this program. Prefer the smallest change that serves a real trigger.
