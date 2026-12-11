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
- Affected files: 2-3 (core/cmd/perfmonger/stat.go; main.go if a shared exit-code type is added; tests/test_stat.py)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11 on branch fix/low-mechanical-tickets: still valid but only the exit status and summary annotation remain. The error-return API exists (RunWithOption returns *SetupError / *CollectionError) and stat.go:168-173 captures recErr and :203-205 prints a warning. However stat.go:215-219 still prints an unannotated summary and returns nil (exit 0). #0028 on this branch only changed recorder start-up errors and did not touch stat.go. The presentation (skip, banner or as-is), the precedence against the child's exit code (#0029) and the exit status are user decisions, and #0029 and #0030 should be fixed together.

## Implementation Notes

Status re-verified against HEAD (e4b4d0a) on 2026-12-11. Correction of earlier notes: line numbers below are current; the API dependency is fully resolved.

Already done:
- `recorder.RunWithOption` returns `error`: `*SetupError` before recording starts (recorder.go:285, returns at ~593-733) and `*CollectionError` for failures after it starts (recorder.go:297, returns at ~766-926, including Encode/Flush/Close/Sync). #0028 on this branch only changed start-up (SetupError) handling and did not change stat.go.
- stat.go:168-173 captures `recErr` in the recorder goroutine; it is read only after `recorderDone` fires (no race). stat.go:203-205 prints `Warning: recorder error: ...`.

Remaining gap (all in core/cmd/perfmonger/stat.go `run()`):
1. After the warning, stat.go:215-217 prints `== Performance Summary ==` from a possibly partial or empty file with no marking, and :219 returns nil, so the exit status is 0.
2. The 5 s timeout path (:206-207) never examines `recErr`; the recorder is still running there and `recErr` must NOT be read (data race). Treat it as a separate failure signal, or leave it as a warning only.
3. A `*SetupError` makes the recorder close the ready fd (EOF), and stat then still runs the child command and tries to summarize a file that was never written. For a setup failure the summary is meaningless, so skipping it is reasonable under any option.

Should #0029 and #0030 be fixed together? Yes. Both change only what `run()` prints and returns after the child exits (stat.go:211-219), both need the same exit-code mechanism, and the precedence rule between them must be single. Plan: land one change that adds the mechanism, with #0029 (child code) and #0030 (recorder error) as two branches of it, tested together.

Options for presenting a failed recording (decision needed):
- A. Skip the summary when `recErr != nil`, print the error, exit non-zero. Safest against misleading output, but discards the valid part of the data.
- B. Print the summary preceded by a stderr banner (e.g. `WARNING: recording incomplete, figures below may be partial`), then exit non-zero. Keeps data, marks it unreliable. Recommended, except for `*SetupError` where the summary is skipped (gap 3).
- C. Print as-is and only change the exit code. Weakest; the output stays misleading.

Exit-status proposal (shared with #0029): introduce `type ExitCodeError struct{ Code int }` in the perfmonger cmd package; `run()` returns it after the summary; main.go unwraps it with `errors.As` and calls `os.Exit(Code)`. Precedence: the child's non-zero exit code wins; otherwise a recorder error maps to the record.go contract (record.go:303/350/353: 1 for `*SetupError`, 2 for `*CollectionError`); otherwise 0. Alternative: `os.Exit` directly in `run()` as record.go does (nothing in `run()` needs deferred cleanup), simpler but hard to unit test.

Steps once decided:
1. In stat.go after the select, classify `recErr` with `errors.As` (`*recorder.SetupError`, `*recorder.CollectionError`).
2. Apply the chosen presentation before `summarizer.RunWithOption`.
3. Return the error type chosen above from `run()` so the process exits non-zero.
4. Tests: a Go unit test of the precedence/mapping helper (child code vs recorder error), plus a pytest case in tests/test_stat.py if the output path can be made unwritable (e.g. `/dev/full` as the output file, if `stat` exposes one; check the skip conditions). Add the child-exit-code cases from #0029 in the same file.

Open questions: should the 5 s timeout path count as a failure (exit non-zero)? Is exit 2 for a collection error acceptable for `stat`, or should it always be 1?
