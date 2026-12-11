---
title: recorder.RunWithOption has no return value, so stat ignores recording errors
type: bug
priority: low
status: open
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 3/3 skeptics.

In `core/cmd/perfmonger/stat.go` around line 141, `recorder.RunWithOption` (and the
underlying `RunDirect`) returns nothing. If `enc.Encode` fails mid-recording (e.g.
the disk fills), the recorder breaks out of its loop and returns normally. The
`recorderDone` channel then receives `true` (around line 139), and `stat.run()`
proceeds to display a summary computed from a partially written or empty file.

There is no way for `stat.run()` to detect that recording was incomplete, so the
summary output will silently contain wrong or zero statistics without any error
being reported to the user.

Why it is a bug: an incomplete recording yields a misleading summary presented as
if it were correct.

Suggested direction: change `RunWithOption`/`RunDirect` to return an `error`, have
the recorder report `enc.Encode`/`Flush` failures, and surface that error in
`stat.run()` (e.g. skip/annotate the summary and exit non-zero). This depends on
the same API change tracked for the other subcommands that call into the recorder.

## Triage

- Complexity: low
- Mechanical fix: no
- Requires user decision: yes
- Affected files: 1-2 (core/cmd/perfmonger/stat.go; a pytest case under tests/ or a Go test)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11: partly fixed. #0062 (d4375b4) gave RunWithOption/RunDirect an error return and #0015 propagates Encode/Flush failures as *CollectionError; stat.go:168-172 captures recErr and :203-205 prints a warning. But stat.go:213-219 still prints the summary unannotated and returns nil (exit 0). How to present a partial recording, and the exit-code precedence shared with #0029, are user decisions.

## Implementation Notes

Status as of 2026-12-11: the API change this ticket depended on has landed. #0062 (d4375b4) made `recorder.RunWithOption`/`RunDirect` return `error`. #0015 propagates Flush errors through `encodeAndFlush` (recorder.go:478). Failures after recording starts come back as `*CollectionError` (recorder.go:293, returned at :853 and :910-936), and setup failures as `*SetupError`. The dependency on #0028 is gone.

Already done in core/cmd/perfmonger/stat.go:
- `recErr = recorder.RunWithOption(...)` is captured in the recorder goroutine (:168-172) and read only after `recorderDone` fires, so there is no data race.
- It is printed as `Warning: recorder error: ...` (:203-205).

Remaining gap:
- After the warning, stat.go:213-219 still prints "== Performance Summary ==" from a possibly partial or empty file, and `run()` returns nil, so the exit code is 0. The summary is not marked as unreliable.
- On the 5 s "recorder may still be running" timeout path (:206-207), `recErr` is not examined at all.

Options (decision needed):
- A. Skip the summary when `recErr != nil`, print the error, return non-nil. Safest against misleading output, but loses the recorded part.
- B. (Recommended earlier.) Print the summary preceded by a stderr banner "WARNING: recording incomplete, figures below may be partial", then return the recorder error.
- C. Print as-is and only change the exit code. Weakest; the output stays misleading.

Coordination with #0029 (child exit code): both tickets change what `run()` returns after the summary. Decide one precedence rule (for example: the child's failure wins, otherwise the recorder error; or `errors.Join`) and whether the exit status is 1 or the child's exact code. Implement the two together, or land #0029 first and add the recorder error as a second branch.

Steps once decided:
1. In stat.go, after the select, note whether recording failed (for example `errors.As(recErr, &collErr)`).
2. Apply the chosen option before `summarizer.RunWithOption`.
3. Return the error from `run()` so the process exits non-zero, through the same mechanism as #0029.
4. Test: a pytest case that makes the output unwritable (for example `/dev/full` as the output path, if `stat` exposes one), or a Go test with an injected failing recorder.

Open question: should the 5 s timeout path also count as a failure?
