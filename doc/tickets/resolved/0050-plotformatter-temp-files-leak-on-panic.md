---
title: plotformatter temporary files are never deleted when a panic occurs mid-processing
type: bug
priority: high
status: resolved
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 3/3 skeptics.

In `core/cmd/perfmonger-core/plotformatter/plotformatter.go`, per-device disk and
CPU temporary files are created via `ioutil.TempFile` in `makeDiskDatTmpFile`
(around line 201) and `makeCpuDatTmpFile` (around line 230). Their deletion
(`os.Remove`) only happens in the normal code path at lines 467 and 481. The
defers registered at lines 385 and 420 only close the file descriptors — they do
not delete the files.

If any panic fires before reaching lines 467/481 — e.g. a gob decode error at line
347, an I/O error at line 355, or an `os.Create` failure at line 449 — all
in-progress temp files are left on disk with no subsequent cleanup, leaking disk
space across repeated failures.

Why it is a bug: failure paths leak temp files; repeated failures can accumulate
significant disk usage.

Suggested direction: register the `os.Remove` cleanup in the same `defer` that
closes each temp file (so it runs on panic as well as normal return), or convert
panics to errors (see related ticket) and ensure deferred removal runs on every
exit path.

## Triage

- Complexity: low
- Mechanical fix: yes
- Requires user decision: no
- Affected files: 2 (core/cmd/perfmonger-core/plotformatter/plotformatter.go, plotformatter_test.go)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11: still valid. #0051 (3221dbd) only made each close happen exactly once and added no Remove; the flush-error returns added by #0052 are new leaking paths. Temp files are created at plotformatter.go:215/:244 and removed only on the success path (:488/:507); the defers at :402/:437 only close. A deferred close+Remove at creation covers panics and error returns alike, so this no longer depends on #0049 and can land first or together.

## Implementation Notes

Current state (2026-12-11):
- Temp files are created at plotformatter.go:215 (disk) and :244 (cpu). The `makeMemDatTmpFile` helper at :229 is unused.
- Removal happens only at :488 and :507, on the success path.
- The defers at :402 and :437 call `closeTmpFile` and remove nothing. 3221dbd (#0051) made each file close exactly once; keep that property.
- Leaking exits: every `panic` in `runPlotFormat` after the first temp file is created, and the `flushWriter` error returns at ~:463, :490 and :500.

Plan (independent of #0049):
1. Where each temp file is registered, replace `defer closeTmpFile(x.File)` with a defer that closes it once (through the `closeTmpFile` seam) and then calls `os.Remove(x.Path)`.
2. Keep or drop the success-path `os.Remove` calls; a second Remove of an already-removed file is harmless when its error is ignored.
3. Do not add a second Close; preserve the close-exactly-once test in plotformatter_test.go.
4. Tests: inject a failure through the `flushWriter` seam (or feed a corrupted gob input) and assert that no `perfmonger-*` files remain in a temp dir set via TMPDIR; the close-exactly-once test must still pass.

Interaction with #0049: either order works. Once #0049 removes the panics, the same defers still cover every return path, so no rework is needed. Landing both in one change is simplest.

## Resolution

Fixed on branch `fix/low-mechanical-tickets`.

- ade4c28 fix(plotformatter): remove temp files on every exit path
- 03e154f test(plotformatter): assert the failing run actually fails

Changes: a new `closeAndRemoveTmpFile` is deferred right after each temp file is created. It closes the file once, through the `closeTmpFile` seam that keeps the #0051 close-exactly-once property, and then removes it. This runs on panic, on error returns and on success alike.

Tests:
- `TestRunPlotFormatRemovesTmpFilesOnFlushError`, using the `flushWriter` seam.
- `TestRunPlotFormatRemovesTmpFilesOnPanic`, using a truncated log. It now asserts that the run actually failed.
- Both fail without the fix, leaving six `perfmonger-*` files.
- `TestRunPlotFormatClosesTmpFilesOnce` still passes.

Verification on branch `fix/low-mechanical-tickets`: `make -B build`; `go test -race -count=1 ./...` and `go vet ./...` in core/; `go test -cover` and `go vet` in core/internal/perfmonger; `uv run pytest -q` (70 passed, 1 skipped).

Review: no human review (waived by the user on 2026-12-11). Independent review by a Fable subagent: PASS on the fix commits, then PASS on the follow-up commits that addressed its findings.
