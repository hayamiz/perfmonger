---
title: panic() used throughout runPlotFormat breaks the RunDirect library API
type: bug
priority: high
status: resolved
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 3/3 skeptics.

In `core/cmd/perfmonger-core/plotformatter/plotformatter.go`, `RunDirect` (around
line 243) is a public Go API that promises to return `(*PlotMeta, error)`. It
delegates to `runPlotFormat`, which uses `panic()` in at least ten locations — for
example line 324 (cpu file creation failure), line 347 (gob decode error), line
449 (disk file creation failure), and lines 334, 355, 362, 372, 413, 457, 462.

When `RunDirect` is called from other Go code, any of these panics propagates as an
unrecoverable panic to the caller instead of being returned as an error value. The
caller cannot distinguish a recoverable I/O error from a genuine programming bug,
and the panic bypasses all normal error handling and logging.

Why it is a bug: a public API documented to return `error` instead crashes its
caller on ordinary I/O and decode failures.

Suggested direction: replace the `panic()` calls in `runPlotFormat` with `return
nil, err` (wrapping with context), so all recoverable failures are returned through
the `(*PlotMeta, error)` contract. Reserve panics, if any, for true invariant
violations.

## Triage

- Complexity: medium
- Mechanical fix: yes
- Requires user decision: no
- Affected files: 2 (core/cmd/perfmonger-core/plotformatter/plotformatter.go, plotformatter_test.go; optionally tests/test_plot.py)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11 on branch fix/low-mechanical-tickets: still valid and still mechanical. #0050 is done (deferred closeAndRemoveTmpFile), so cleanup is no longer part of this ticket, but all 13 panics remain (10 in runPlotFormat, 3 in make*DatTmpFile helpers). The player's #0020 convention (return fmt.Errorf with %w) applies directly, and Run/RunDirect already handle returned errors. #0018 (reader panic in utils.go) is independent and only touches the NewPerfmongerLogReader call at plotformatter.go:304; TestRunPlotFormatRemovesTmpFilesOnPanic (plotformatter_test.go:193) must be rewritten to assert an error instead of using recover().

## Implementation Notes

Re-verified 2026-12-11 on branch `fix/low-mechanical-tickets` (HEAD e4b4d0a). The 2026-12-11 morning notes were against master; #0050 has since landed and shifted lines. All 13 panics are still present.

Corrected / what #0050 changed: the "fold in #0050" step is DONE. `closeAndRemoveTmpFile` (plotformatter.go:214) is already deferred at creation time for disk (:412) and cpu (:447) temp files, so cleanup on every exit path is in place. Do not re-add `os.Remove` defers. The `closeTmpFile` seam (#0051) must stay close-exactly-once. Note the helper files are created inside the helper, and the defer is registered by the caller after the helper returns; once the helpers return `(*T, error)` the caller must register the defer only on success (the helper must itself close/remove its file if anything after TempFile fails, but currently nothing can fail after TempFile, so no extra handling).

Remaining panics (current lines):
- `runPlotFormat` (10): :351 `os.Create(opt.CpuFile)`, :361 `os.Create(opt.MemFile)`, :374 `dec.Decode` in the record loop, :382 `ss.GetDiskUsage1`, :399 "device not found", :440 `ss.GetCpuUsage`, :480 `os.Create(opt.DiskFile)`, :488 `panic(dev.Name)` (missing disk_dat), :493 `ioutil.ReadFile` of the disk tmp file, :513 `ioutil.ReadFile` of the cpu tmp file.
- Helpers (3): `makeDiskDatTmpFile` :226, `makeMemDatTmpFile` :240 (check whether it is still called; if unused, leave or delete), `makeCpuDatTmpFile` :255.
- `parseArgs` :101 is CLI-only; out of scope.
- Related but outside this file: `ss.NewPerfmongerLogReader` (core/internal/perfmonger/utils.go:19 and :27) still panics; this is #0018, called from plotformatter.go:304. Also `perfmonger_linux.go` panics are not in the plot path.

Convention check (#0020): the player returns wrapped errors with `fmt.Errorf("<context>: %w", err)` (player.go:251, 274, 294, 308 ...), and the plotformatter already returns errors at its early reads (:297-340) and at flush (`%v`). So `return nil, fmt.Errorf("...: %w", err)` is the established convention; the fix stays mechanical. Use `%w` (the existing flush messages use `%v`; leave them or switch for consistency, optional). `Run` (:286) already prints `[ERROR] %v` and exits 1, and RunDirect returns runPlotFormat's result, so no caller change is needed.

Interaction with #0018: independent and can land in either order. #0049 does not need #0018 for the Decode panic at :374 (that is the gob decoder, not the log reader). #0018 would only change the `NewPerfmongerLogReader` call at :304 to handle `(io.ReadCloser, error)`; a trivial textual conflict at that line if both are done in parallel. Because #0018 is not done, an empty or 1-byte input still panics in the reader before any of this fix's error paths are reached, so a test for that case belongs to #0018, not here. Recommend landing #0018 first or in the same worktree; not a blocker.

Plan:
1. Change the three `make*DatTmpFile` helpers to return `(*T, error)` with context, e.g. `fmt.Errorf("create temp file for disk %q: %w", dname, err)`. Update callers (:~407, :~445, mem) to return the error. Keep the `defer closeAndRemoveTmpFile(...)` immediately after a successful create.
2. Replace each of the 10 panics in `runPlotFormat` with `return nil, fmt.Errorf("<context>: %w", err)`. For "device not found" (:399) and the missing disk_dat (:488) there is no underlying error; use a plain `fmt.Errorf` (e.g. `"device %q not found"`, `"internal error: no data file for device %q"`). Keep `defer f.Close()` for the output files as is.
3. Tests in plotformatter_test.go:
   - `TestRunPlotFormatRemovesTmpFilesOnPanic` (:193) must change: rename (e.g. `...RemovesTmpFilesOnDecodeError`), and replace the `recover()` wrapper (:213-223) with a direct call that asserts `err != nil` (and optionally that the message contains "decode"). The existing assertion "panic or fail" would still pass after the fix, but the test name and comment (:190-192, :222) would be misleading; also assert `recovered == nil` if the wrapper is kept, so a regression back to panic fails the test. The temp-file leak assertion stays as is.
   - Add a test that an unwritable CpuFile/MemFile/DiskFile (nonexistent directory) returns an error and does not panic.
   - Optional: pytest in tests/test_plot.py that `perfmonger plot` on a truncated (not empty) log exits non-zero with `[ERROR]` and no stack trace.
4. Run the verification commands from doc/tickets/CLAUDE.md (`cd core && go test ./cmd/...`, pytest).

Do not wrap the body in `recover()` inside `RunDirect`; that masks programming bugs.

## Resolution

Fixed on branch `fix/low-mechanical-tickets`.

- dc97228 fix(plotformatter): return errors instead of panicking
- b8395bf test(plotformatter): cover the remaining error paths

Changes (core/cmd/perfmonger-core/plotformatter/plotformatter.go):
- All 13 panics on the RunDirect path now return wrapped errors: 10 in `runPlotFormat` and 3 in the `make*DatTmpFile` helpers, which now return `(*T, error)`. Only the CLI-legacy `parseArgs` still panics.
- The #0050 cleanup (deferred `closeAndRemoveTmpFile`) is unchanged and still runs on every error path.
- Two small seams were added for tests, `createTmpFile` and `readTmpFile`, next to the existing `closeTmpFile` and `flushWriter`.
- `plot` on a truncated log now exits 1 with `Error: ... decode record: unexpected EOF` instead of a panic. The truncation policy itself is #0044 and is unchanged.

Tests:
- Go:
  - `TestRunPlotFormatRemovesTmpFilesOnDecodeError` (rewritten from the panic test).
  - `TestRunPlotFormatUncreatableOutputReturnsError` (cpu, mem and disk) and `TestRunPlotFormatTmpFileCreateFailureReturnsError`.
  - `TestRunPlotFormatDiskUsageErrorReturnsError` and `TestRunPlotFormatCpuUsageErrorReturnsError` (crafted logs).
  - `TestRunPlotFormatPerFileTmpErrorsReturnError` (temp-file create and read, for cpu and for disk).
- pytest: `test_plot_truncated_file_fails_cleanly` (`@requires_gnuplot`, because plot checks for gnuplot before formatting).
- Mutation-checked: each error return, reverted to `panic(err)`, fails a test.

Follow-up (pre-existing, out of scope): `GetCpuUsage` and `GetDiskUsage1` in core/internal/perfmonger/usage.go dereference a nil Cpu or Disk section, so a log with such a record can still panic inside them.

Verification on branch `fix/low-mechanical-tickets`: `make build` (it now always rebuilds, #0073); `go test -race -count=1 ./...` and `go vet ./...` in core/; `go test -cover` and `go vet` in core/internal/perfmonger; `uv run pytest -q` (87 passed, 1 skipped).

Review: no human review (waived by the user on 2026-12-11). Independent review by a Fable subagent: PASS for the #0018/#0049/#0070 group, with should-fix items (untested plotformatter error paths, bad --disk-only values no longer printing usage, plot pytests passing vacuously without gnuplot), all addressed; the follow-up commits were then re-reviewed: PASS, with nits only (the two defense-in-depth PID guards are not pinned by tests on their own, the unused `makeMemDatTmpFile` does not use the new `createTmpFile` seam, and `plot --disk-only '('` printing usage is checked by hand but has no pytest).
