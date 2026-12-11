---
title: play run() always returns nil, masking RunDirect failures from cobra exit-code handling
type: bug
priority: medium
status: resolved
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 3/3 skeptics.

In `core/cmd/perfmonger/play.go` around lines 51-52, `playCommand.run()` calls
`player.RunDirect(cmd.PlayerOpt)` and unconditionally returns `nil`.

`RunDirect` uses `panic` for hard error conditions (file open failure, gob decode
error, etc.) rather than returning errors, and logs-and-skips for softer failures
(e.g. `showStat` errors written to stderr). Because `run()` always returns `nil`,
cobra's `RunE` mechanism never sees a non-nil error, so the process exits with
code 0 even when playback failed in a non-panicking way. Users piping the JSON
output programmatically cannot detect partial or failed playback from the exit
code.

Why it is a bug: the exit code does not reflect failure, defeating scripted/CI use.

Suggested direction: change `RunDirect` to return an `error` instead of panicking
(or have `run()` recover panics and translate them to errors), and return that
error from `run()` so cobra produces a non-zero exit code on failure. This is part
of a broader pattern across subcommands (see related tickets for `stat`, `live`,
`fingerprint`).

## Triage

- Complexity: low
- Mechanical fix: yes
- Requires user decision: no
- Affected files: 2-3 (core/cmd/perfmonger-core/player/player.go; core/cmd/perfmonger/play.go; a new player_test.go)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11: still valid. play.go:51-52 calls player.RunDirect and returns nil; RunDirect (player.go:227) returns nothing and panics at five decode/open sites. The error-strategy question is now settled by precedent: the recorder (#0062) and summarizer RunDirect return error and cobra callers return it, so Option A is the established pattern. Skipped showStat records stay a stderr note, matching the recorder, which turns only hard failures into errors.

## Implementation Notes

Re-verified 2026-12-11. The earlier open question about the error strategy is resolved by precedent: #0062 (recorder) and the summarizer already return `error` from `RunDirect`, and cobra callers do `return pkg.RunDirect(...)`. Option A is the plan; Options B (recover in `run()`) and C are rejected.

Current state:
- `core/cmd/perfmonger/play.go:51-52` calls `player.RunDirect(cmd.PlayerOpt)` and then `return nil`.
- `core/cmd/perfmonger-core/player/player.go:227` `RunDirect(option)` returns nothing and panics on open failure (236), cheader decode (258), pheader decode (270), first-record decode (278) and main-loop decode (292).
- `RunWithOption` (200) and `Run` (205) are void wrappers.
- The `showStat` error path (~296-300) prints "skip by err" and `continue`s. A `writeRecord` failure `break`s silently (~307-312). The `printer.String()` error prints to stdout (`fmt.Println("error", perr)`).

Plan:
1. Change the signatures to `RunDirect(option *PlayerOption) error`, `RunWithOption(...) error` and `Run(args []string) error`.
2. Replace each `panic(err)` with `return fmt.Errorf("<context>: %w", err)` ("open log file", "decode header", ...). Keep `io.EOF` as a clean `return nil`.
3. Return the `writeRecord` error instead of `break`, but treat `syscall.EPIPE` as a clean exit so `| head` is not an error.
4. In play.go, `return player.RunDirect(cmd.PlayerOpt)`. Follow the record/summary convention for how main.go maps errors to exit codes.
5. Optionally convert `parseArgs` (player.go:176, `panic(err)`), which is only reached via `Run(args)`.
6. Tests: a Go unit test in `player/` (missing file gives an error; a garbage file gives a decode error, not a panic) and optionally a pytest case that `perfmonger play` on a missing or corrupt file exits non-zero without a panic trace.

Scope boundaries:
- #0042: leave the skip-and-continue behavior alone; it touches the same loop, so resolve merges there.
- #0044: this ticket returns `io.ErrUnexpectedEOF` as an error (non-zero exit, no panic); #0044 later decides whether truncation should end gracefully.
- #0018 depends on this ticket for the player call site.
- Skipped `showStat` records stay logged and skipped and do not fail the run. A non-zero exit for skipped records would be a separate behavior change.

## Resolution

Fixed on branch `fix/low-mechanical-tickets`.

- adb2823 fix(player): return errors from RunDirect instead of panicking
- 082e003 test(play): cover failing log inputs through the CLI
- 8c4e2e3 docs(player): correct the EPIPE comment and test --disk-only errors

Changes:
- `player.RunDirect`, `RunWithOption` and `Run` now return `error`. Every former panic returns a wrapped error: open, both header decodes, first record, main loop, and the `parseArgs` regex.
- An unexported `runDirect(option, io.Writer)` seam was added for tests.
- EPIPE from a non-stdout writer counts as a clean exit. On the real CLI, SIGPIPE ends the process first, as before.
- `play.go` returns the error, so `perfmonger play` exits 1 on failure, following the record/summary convention.
- The showStat skip behavior (#0042) and the truncation semantics (#0044) are unchanged. A truncated log now returns an error instead of panicking.

Tests:
- Go: `TestRunDirectMissingFileReturnsError`, `...GarbageFileReturnsError`, `...TruncatedFileReturnsError`, `...ValidLogSucceeds`, `...BrokenPipeIsCleanExit`, `...WriteFailureReturnsError`, `TestRunWithOptionReturnsError` and `TestRunInvalidDiskOnlyRegexReturnsError`.
- pytest: `test_play_nonexistent_file_fails_cleanly`, `test_play_garbage_file_fails_cleanly` and `test_play_truncated_file_fails_cleanly`. Each checks a non-zero exit with no panic trace; the garbage and truncated cases fail if play.go reverts to `return nil`.

Follow-ups found during review (pre-existing, not changed here):
- `play --disk-only '('` exits 0 and prints every device, because play.go never compiles the cobra flag into `DiskOnlyRegex`.
- When `printer.String()` fails, the player still prints `error ...` to stdout and continues.

Verification on branch `fix/low-mechanical-tickets`: `make -B build`; `go test -race -count=1 ./...` and `go vet ./...` in core/; `go test -cover` and `go vet` in core/internal/perfmonger; `uv run pytest -q` (70 passed, 1 skipped).

Review: no human review (waived by the user on 2026-12-11). Independent review by a Fable subagent: PASS on the fix commits (it noted the `play` exit-code change as user-visible), then PASS on the follow-up commits that addressed its findings.
