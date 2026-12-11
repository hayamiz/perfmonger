---
title: stat command discards the child command's exit code and always exits 0
type: bug
priority: high
status: open
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 3/3 skeptics.

In `core/cmd/perfmonger/stat.go` around lines 167-175, when the user's tracked
command fails (`cmdErr != nil` at line 167), the error is printed to stderr but
`run()` returns `nil` at line 175. Cobra propagates `nil` back to `main`, so the
`perfmonger stat -- <command>` process always exits with code 0 regardless of the
child's exit status.

Any script or CI job that runs `perfmonger stat -- ./my-test` and checks `$?` to
detect a failing child command will never see the failure, making `perfmonger stat`
unusable as a wrapper in automated pipelines.

Why it is a bug: a process wrapper must propagate the wrapped command's exit code;
swallowing it silently breaks the primary scripted use case.

Suggested direction: capture the child's exit code (e.g. from
`*exec.ExitError`) and return `cmdErr` (or an error carrying the child's exit
status) from `run()` after displaying the summary, so cobra/`main` exit with the
child's status. Print the summary first, then propagate the failure.

## Triage

- Complexity: low
- Mechanical fix: no
- Requires user decision: yes
- Affected files: 2-3 (core/cmd/perfmonger/stat.go; possibly core/cmd/perfmonger/main.go; tests/test_stat.py, optionally a Go test)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11: still valid. stat.go:193 runs the child, :211-213 only print "Command failed", and run() returns nil at :219. main.go:88-89 maps any error to os.Exit(1), so the child's exact code cannot pass through cobra; record.go already calls os.Exit(1/2) directly as a precedent. The exit-code convention (exact child code vs 1, signal deaths, command-not-found) and the precedence over recorder errors (#0030) are user decisions; settle both tickets together.

## Implementation Notes

Current state (verified 2026-12-11):
- core/cmd/perfmonger/stat.go: `cmdErr := userCmd.Run()` at L193. "Command failed" is printed at L211-213, the summary at L215-217, and `run()` returns nil at L219. The recorder error (#0030) is only a stderr warning at L203-205 and is also not propagated.
- core/cmd/perfmonger/main.go:88-89: any error from `rootCmd.Execute()` leads to `os.Exit(1)`. There is no custom exit-code type.
- Precedent: record.go (~L320-330) calls `os.Exit(1)` or `os.Exit(2)` directly from RunE for typed recorder errors, because cobra would collapse them to 1.
- Nothing in stat.go's `run()` needs deferred cleanup, so `os.Exit` after the summary is safe.

Plan:
1. After the summary, translate cmdErr. If `errors.As(cmdErr, &exitErr)` (`*exec.ExitError`), take `exitErr.ExitCode()`. A signal death gives -1; map it to 128+signal via `exitErr.Sys().(syscall.WaitStatus)`. A start failure (not an ExitError, e.g. command not found) maps to 127/126 or 1.
2. Keep the current order: print the summary first, then propagate.
3. Mechanism:
   - (A) `os.Exit(code)` directly in `run()`, like record.go. Simple, with precedent, but hard to unit test.
   - (B) `type ExitCodeError struct{ Code int }` returned from `run()`; main.go unwraps it with `errors.As` and calls `os.Exit(code)`, with SilenceErrors/SilenceUsage so cobra prints no usage. More testable and reusable by #0030; touches main.go.
   - (C) Return a plain error, always exit 1. Minimal but loses the code.
4. Tests in tests/test_stat.py: `stat -- sh -c 'exit 3'` gives returncode 3 and still prints the summary; `stat -- true` gives 0; a nonexistent command gives non-zero. Optionally a Go unit test for the code-mapping helper.

Decision points for the user:
a) Exact child code (A or B) or always 1 (C). Recommended: exact code via B, since the use case is CI wrappers.
b) Precedence when both the child and the recorder fail (#0030). Recommended: the child's non-zero code wins; otherwise the recorder error maps to the record.go contract (1 for setup errors, 2 for collection errors). Settle together with #0030 so both use the same mechanism.
c) Exit code for a signal-killed child (128+sig) and for a command that fails to start (127/126 or 1).
d) Confirm that the summary is always printed even on failure (the ticket says yes).
