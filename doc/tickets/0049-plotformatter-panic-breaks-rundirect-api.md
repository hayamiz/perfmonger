---
title: panic() used throughout runPlotFormat breaks the RunDirect library API
type: bug
priority: high
status: open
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
- Notes: Re-triaged 2026-12-11: still valid; none of the panics were converted (#0051-#0053 touched close, flush and nil-Cpu only). runPlotFormat has 10 panics (plotformatter.go:341-503) and its three make*DatTmpFile helpers 3 more (:217, :231, :246). RunDirect (:257) and plot.go:276 already use the (*PlotMeta, error) contract, and #0062 converted the recorder the same way, so the conversion is mechanical. Best landed together with #0050.

## Implementation Notes

Re-verified 2026-12-11. No panic has been converted yet; line numbers have shifted.

Remaining panics:
- `runPlotFormat` (10): :341 `os.Create(opt.CpuFile)`, :351 `os.Create(opt.MemFile)`, :364 `dec.Decode`, :372 `ss.GetDiskUsage1`, :389 "device not found", :430 `ss.GetCpuUsage`, :470 `os.Create(opt.DiskFile)`, :478 `panic(dev.Name)` (missing disk_dat), :483 `ioutil.ReadFile` of the disk tmp file, :503 `ioutil.ReadFile` of the cpu tmp file.
- Helpers called by `runPlotFormat` (3): `makeDiskDatTmpFile` :217, `makeMemDatTmpFile` :231, `makeCpuDatTmpFile` :246.
- `parseArgs` :101 is CLI-only and out of scope (optional).

Plan:
1. Change the three `make*DatTmpFile` helpers to return `(*T, error)`, wrapping with `%w` and context (for example `fmt.Errorf("failed to create temp file for disk %q: %w", dname, err)`). Update call sites and tests.
2. In `runPlotFormat`, replace each panic with `return nil, fmt.Errorf("<context>: %w", err)`. For "device not found" and missing `disk_dat` there is no underlying error; use a plain `fmt.Errorf` message. Follow the #0062 recorder wording.
3. Fold in #0050: register a deferred `os.Remove(path)` next to the existing `defer closeTmpFile(...)` at creation time. Keep close-exactly-once (#0051) intact.
4. Tests in plotformatter_test.go: a truncated or garbage log makes `RunDirect` return an error, not panic; an unwritable output path (CpuFile in a nonexistent directory) returns an error; optionally no `perfmonger-*` temp files remain after an error. Optionally a pytest case in tests/test_plot.py that `perfmonger plot` on corrupt input exits non-zero and prints `[ERROR]`.

Do not recover() the panics inside `RunDirect` instead of converting them; that only masks the problem.
