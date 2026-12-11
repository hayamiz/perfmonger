---
title: Summarizer discards all errors from Get*Usage helpers
type: bug
priority: medium
status: open
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 3/3 skeptics.

In `core/cmd/perfmonger-core/summarizer/summarizer.go` around lines 153-176, the
code calls `GetCpuUsage`, `GetInterruptUsage`, `GetDiskUsage1`, and `GetNetUsage`,
assigning each one's error return into the same `err` variable without checking it
between calls. Line 176 (`_ = err`) then explicitly discards the last value, with a
comment about "preserving existing behavior".

As a result, a failure in any of the first three calls is immediately overwritten
by the next call's result and never surfaced. Callers receive partial output with
no indication of what went wrong.

Why it is a bug: error returns that exist specifically to report computation
failures are systematically dropped, hiding partial/invalid summaries.

Suggested direction: check each helper's error immediately after its call and
either return it (failing the summary) or accumulate and report it, rather than
chaining all four into one discarded `err`. Coordinate with the related interrupt
panics/Inf tickets, which are the failures most likely to be masked here.

## Triage

- Complexity: medium
- Mechanical fix: no
- Requires user decision: yes
- Affected files: 2-3 (core/cmd/perfmonger-core/summarizer/summarizer.go, summarizer_test.go; possibly core/internal/perfmonger/usage.go and tests/test_summary.py)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11: still valid; summarizer.go:176-199 still chains the four Get*Usage errors into one `err` and discards it. The earlier fail-hard recommendation would regress ordinary inputs: a one-record log (interval 0) makes GetInterruptUsage, GetDiskUsage1 and GetNetUsage return "negative/non-positive interval", and present-but-empty sections (containers, a --disk-only filter matching nothing) return "no entries". Separating genuine failures from benign no-data cases is a behavior decision.

## Implementation Notes

Status as of 2026-12-11: still valid. In `RunDirect` (core/cmd/perfmonger-core/summarizer/summarizer.go:176-199), the calls to `GetCpuUsage`, `GetInterruptUsage`, `GetDiskUsage1` and `GetNetUsage` assign to one `err`, then `_ = err`. #0045-#0047 added guards inside `GetInterruptUsage` but did not touch this flow. #0022 (writeJSON returns its error) is a precedent for returning errors from this file.

Errors each helper can still return (core/internal/perfmonger/usage.go):
- `GetCpuUsage` (L185): only "uptime difference is negative" (L159). A zero uptime diff yields zeros (L144-157). Genuine anomaly only; does not occur in normal input, including one-record logs.
- `GetInterruptUsage` (L218): "No interrupt stat entries" (L220), "negative interval" (L225, includes interval == 0), "Intr stat format changed" (L246, L252).
- `GetDiskUsage1` (L372): "negative interval" (L378, includes 0) and "no DiskEntry" (L382). `ReadDiskStats` creates `record.Disk` even when the filter leaves no entries.
- `GetNetUsage` (L474): "no entries" (L476, only when both sides are empty) and "Non-positive interval" (L483, includes 0).

Normal inputs that hit these errors:
- A one-record log (covered by `TestRunDirectOneRecordInterval`) has first == last record, so the interval is 0; with Interrupt, Disk or Net data present, three helpers return errors.
- A present but empty section (container without interrupts or disks) returns the "no entries" errors. Net recording is off by default, so this mostly affects Disk and Interrupt.
- Strict fail-hard (the old Option 1) would turn these working summaries into failures, and `perfmonger summary` would exit non-zero. The old "recommended" label on Option 1 no longer holds.

Options:
1. Fail-hard on every error. Simple and consistent with #0022, but regresses the cases above.
2. Fail-hard on genuine errors only (negative CPU uptime, "format changed", negative interval between distinct records); treat empty sections and an interval of 0 in a one-record log as "no data" and omit that section as today. Needs a guard in the summarizer or sentinel errors from usage.go (for example `ErrNoData`, checked with `errors.Is`). Most behavior-preserving.
3. Warn per helper on stderr and continue with a nil usage pointer. No regressions, but noisy for benign cases unless filtered as in Option 2; the pager may hide the warnings.
4. Accumulate errors into an "errors" JSON key. Changes the output schema; not recommended without an explicit request.

If Option 2 is chosen: check `err` right after each call; return `fmt.Errorf("cpu usage: %w", err)` (and similar) for genuine errors and drop `_ = err`; skip benign cases (`fst_record.Time.Equal(lst_record.Time)` or empty sections). Tests in summarizer_test.go: a one-record log with Disk/Interrupt/Net data still succeeds (extend `writeOneRecordLog`); a two-record log with reversed times returns an error; an empty-Disk log succeeds with no "disk" key. Run `go test ./...` and tests/test_summary.py.

Decision points for the user:
- Fail-hard on all errors, only on genuine ones, or warn and continue?
- Is a non-zero exit for a damaged log acceptable, given that summaries are best-effort today?
- Signal benign "no data" with sentinel errors in usage.go, or filter in the summarizer?
