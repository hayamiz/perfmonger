---
title: live run() always returns nil, swallowing recorder.RunWithOption failures
type: bug
priority: medium
status: open
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 3/3 skeptics.

In `core/cmd/perfmonger/live.go` around lines 85-86, `run()` calls
`recorder.RunWithOption(cmd.RecorderOpt)` and unconditionally returns `nil`.

`RunWithOption`/`RunDirect` panics on hard errors (file creation failure, gob
encode failure, player process start failure) but silently swallows softer
failures, such as a broken player pipe (the `enc.Encode` error path around
`core/cmd/perfmonger-core/recorder/recorder.go` lines 429-431 merely breaks the
loop). When the player fails to start (the three player variables are set to nil at
recorder.go lines 319-323), the recorder writes raw gob to stdout instead of
reporting an error, and `run()` still returns `nil` to cobra, which exits 0.

Why it is a bug: live monitoring can fail or emit unusable raw gob to a terminal
while reporting success.

Suggested direction: give `RunWithOption`/`RunDirect` an `error` return (and stop
panicking for recoverable failures), then propagate it from `run()` so cobra
yields a non-zero exit code. Also treat "player failed to start" as a hard error
rather than silently falling back to raw gob on stdout. Related to the
exit-code-propagation pattern tracked for `play`, `stat`, and `fingerprint`.

## Triage

- Complexity: low
- Mechanical fix: yes
- Requires user decision: no
- Affected files: 2 (core/cmd/perfmonger-core/recorder/recorder.go, recorder_test.go)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11: partly fixed. #0062 (d4375b4) made RunWithOption/RunDirect return error, live.go:86 now returns it, and #0015 propagates encode/flush failures. What remains is recorder.go:705-721: a player pipe-setup or Start() failure only prints to stderr and falls back to raw gob on stdout. The ticket's own direction (make it a hard error) is the only useful behavior, and the existing *SetupError type fits, so this is now mechanical.

## Implementation Notes

Status on 2026-12-11. Parts (1) and (2) of the earlier plan are done:
- `RunWithOption` and `RunDirect` return `error` (d4375b4, #0062).
- `live.run()` (live.go:86), `stat.go:172` and `record.go:319` propagate that error.
- An encode or flush failure stops the recording loop via `encodeAndFlush` (recorder.go:843, #0015) and is returned. fsync and close errors come back as `CollectionError`.

Remaining work is part (3), the player startup failure fallback. At recorder.go:705-721, if `setupPlayerPipes` or `player_cmd.Start()` fails, the code prints to stderr, sets `player_cmd`, `player_stdin` and `player_stdout` to nil, and keeps recording, writing raw gob to `os.Stdout` with exit code 0.

Fix (mechanical; the ticket states the direction, and raw gob on a terminal is never useful):
1. At both failure sites, return `&SetupError{Err: fmt.Errorf("failed to start player %s: %w", option.PlayerBin, err)}` instead of nilling the variables.
2. Close any pipe `setupPlayerPipes` (recorder.go:551) already opened, unless it cleans up on its own error path.
3. Return before the signal handler, output file or ready-fd side effects start, and check that earlier deferred cleanups (stop-fd etc.) still run.
4. Test in recorder_test.go: `PlayerBin` set to a nonexistent path with `Output="-"`; assert a `*SetupError` and nothing written to stdout. Model it on `TestRunDirectSetupErrorOnUncreatableOutput` (recorder_test.go:348).
5. Check that `stat` (which also sets `PlayerBin`) behaves sensibly when the player is unavailable: it now fails with a setup error instead of emitting raw gob.

Optional, out of scope: `_ = player_cmd.Wait()` ignores the player's exit status. A mid-run broken pipe already surfaces through the Encode/Flush error.
