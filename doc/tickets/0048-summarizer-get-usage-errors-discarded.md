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
- Affected files: 2-3 (core/cmd/perfmonger-core/summarizer/summarizer.go, summarizer_test.go; possibly core/internal/perfmonger/usage.go)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11 on branch fix/low-mechanical-tickets: still valid; summarizer.go:178-200 still chains four Get*Usage errors into one err and discards it (the branch only added defer Close). #0020's convention (return wrapped error, CLI exits 1) covers genuine failures but not this case, because the helpers also return errors on benign valid input (one-record log with interval 0, present-but-empty sections), so fail-hard everywhere would regress working summaries. Which errors are fatal versus 'no data' is still a behavior decision, though Option 2 (fail only on genuine errors) is a clear recommended default.

## Implementation Notes

Status as of 2026-12-11 (re-verified on branch `fix/low-mechanical-tickets`): still valid. The branch only added `defer Close()` in summarizer.go (#0019); the flow is unchanged. Line numbers have moved: in `RunDirect` (core/cmd/perfmonger-core/summarizer/summarizer.go) the four calls are at L178 (`GetCpuUsage`), L182 (`GetInterruptUsage`), L189 (`GetDiskUsage1`), L196 (`GetNetUsage`) and `_ = err` is at L200 (the earlier notes cited L176-199, which is stale by about 2-4 lines).

Project convention after #0020 (checked): `player.RunDirect` now returns a wrapped error for every failure and `perfmonger play` exits 1; record/summary already follow this, and #0022 made writeJSON return its error. So "return `fmt.Errorf("...: %w", err)` for genuine failures, CLI exits 1" is the established convention and is not in question. It does not settle this ticket, because the player's failures were all genuine (bad file, bad gob, truncation). Here several of the helper errors fire on ordinary valid input, so the convention cannot simply be applied to all four calls.

Errors each helper can return (core/internal/perfmonger/usage.go, re-verified):
- `GetCpuUsage`: "uptime difference is negative" (L159). Genuine anomaly only.
- `GetInterruptUsage`: "No interrupt stat entries" (L220), "negative interval" (L225, also interval == 0), "Intr stat format changed" (L246, L252).
- `GetDiskUsage1`: "negative interval" (L378, also 0), "no DiskEntry" (L382).
- `GetNetUsage`: "no entries" (L476), "Non-positive interval" (L483, also 0).

Benign inputs that hit these: a one-record log (`TestRunDirectOneRecordInterval`) has interval 0, so Interrupt/Disk/Net helpers return errors; a present-but-empty section (container without interrupts or disks, or a --disk-only filter matching nothing) returns "no entries". Strict fail-hard would make `perfmonger summary` exit non-zero for these working summaries.

Options:
1. Fail-hard on every error. Matches the #0020/#0022 convention literally but regresses the benign cases above.
2. (Recommended default) Fail-hard on genuine errors only (negative CPU uptime, "Intr stat format changed", negative interval between distinct records); treat empty sections and interval 0 in a one-record log as "no data" and omit the section as today. Either guard in the summarizer (skip when `fst_record.Time.Equal(lst_record.Time)`, skip empty sections) or add sentinel errors in usage.go (for example `ErrNoData`, checked with `errors.Is`). Most behavior-preserving and follows the convention for real failures.
3. Warn on stderr per helper and continue with a nil usage pointer. No exit-code change, but noisy unless filtered as in Option 2.
4. Accumulate errors into an "errors" JSON key. Changes the output schema; not recommended.

If Option 2 is chosen: check `err` right after each call, return wrapped errors (`cpu usage: %w` etc.), drop `_ = err`. Tests in summarizer_test.go: a one-record log with Disk/Interrupt/Net data still succeeds (extend `writeOneRecordLog`); a two-record log with reversed times returns an error; an empty-Disk log succeeds with no "disk" key. Run `go test ./...` in core/ and tests/test_summary.py.

Decision points for the user:
- Option 1, 2, 3 or 4 (recommended: 2)?
- Is a non-zero exit for a damaged log acceptable, given that summaries are best-effort today?
- Signal benign "no data" via sentinel errors in usage.go (touches the internal package) or filter in the summarizer?
