---
title: killSession removes the session file outside the lock, racing with concurrent recorder start
type: bug
priority: low
status: resolved
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 2/3 skeptics.

In `core/cmd/perfmonger/record.go`, `killSession` verifies the target process is
dead at line 171 (`syscall.Kill(pid, 0) != nil`) and then removes the session file
at line 179 **without holding the flock**.

This opens a race with a concurrent `perfmonger record --background` invocation.
Between lines 171 and 179, the concurrent start can call `getRunningSessionPID`,
read the still-existing PID file, find the process dead, remove the session file
itself, conclude no session is running, and proceed to start a new recorder —
which then calls `WriteSessionFile` and writes a fresh PID file. `killSession`
then executes its `Remove` at line 179 and deletes that brand-new session file,
leaving a running recorder with no session file and corrupting session-tracking
state (`--status`/`--kill` can no longer find the live process).

Why it is a bug: the check-then-remove sequence is not atomic with respect to
other processes, so cleanup of a dead session can clobber a freshly started one.

Suggested direction: perform the dead-process check and the session-file removal
while holding the same exclusive flock used by `WriteSessionFile`, and re-validate
that the PID in the file still matches the dead PID immediately before removing it.

## Triage

- Complexity: low
- Mechanical fix: yes
- Requires user decision: no
- Affected files: 1-2 (core/cmd/perfmonger/record.go; a Go test in core/cmd/perfmonger/)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11: still valid. killSession (record.go:153-186) removes the session file without the flock after its liveness check. getRunningSessionPID (record.go:229-263) takes the flock but does not re-read the PID inside it, so the same race exists there. The two old options collapse into one helper that locks, re-reads and removes only a still-dead matching PID, using the same lockFilePath() as WriteSessionFile, so no design choice is left. Worktree rather than in-place because it is lock-handling code with a new test.

## Implementation Notes

Re-verified 2026-12-11. The race is still present in `core/cmd/perfmonger/record.go`:
- `killSession` (~lines 153-186): after the final `syscall.Kill(pid, 0)` liveness check it calls `os.Remove(sf)` with no lock held.
- `getRunningSessionPID` (~lines 229-263): it takes the flock but removes the file without re-reading the PID inside the lock. A recorder that started in between via `recorder.WriteSessionFile` (recorder.go:428) would have its fresh file deleted.

Resolved approach (mechanical; the earlier Options A and B collapse into one change):
1. Add a helper in record.go, for example `removeStaleSessionFile(deadPID int)`:
   - Open `lockFilePath()` with `O_RDONLY|O_CREAT` and take `LOCK_EX`, as `getRunningSessionPID` does today.
   - Re-read the session file inside the lock. If it is missing or its trimmed content does not parse to `deadPID`, do nothing.
   - If it still holds `deadPID` and `syscall.Kill(deadPID, 0) != nil`, call `os.Remove`.
   - Release the lock and close the fd with defer.
   - If the lock cannot be opened, skip the removal rather than removing without the lock; the next call handles a stale file.
2. Replace the unlocked `os.Remove(sf)` in `killSession` with the helper.
3. Replace the inline lock-and-remove block in `getRunningSessionPID` with the same helper.
4. Go unit test using a temp dir (not the real `/tmp` session file): a file with a dead PID is removed; a file with a different live PID survives a call with the dead PID.

Out of scope: `recorder.RemoveSessionFile` (recorder.go:458) also removes unconditionally, but only at recorder exit.

## Resolution

Fixed on branch `fix/low-mechanical-tickets`.

- a0ef425 fix(record): re-validate session PID under the lock before removing it
- c42cbf2 test(record): cover locking and call sites of removeStaleSessionFile
- 3e3a85c test(record): guard the locked cleanup at both session call sites

Changes (core/cmd/perfmonger/record.go):
- Added a new helper `removeStaleSessionFile(deadPID)`. It takes the same flock as `recorder.WriteSessionFile` (`lockFilePath()`) and re-reads the session file inside the lock. It removes the file only if the file still holds `deadPID` and that process is still gone. If the lock cannot be taken, it skips the removal; a stale file is handled on the next call.
- `killSession` and `getRunningSessionPID` both use the helper.

Tests (core/cmd/perfmonger/record_test.go, all isolated with `t.Setenv("TMPDIR", ...)`):
- `TestRemoveStaleSessionFileRemovesDeadPID`, `...KeepsDifferentPID`, `...MissingFile` and `...KeepsAliveProcess`.
- `...WaitsForLock`: the helper blocks while the lock is held and keeps a file rewritten with a live PID meanwhile. It fails if the flock is removed.
- `TestGetRunningSessionPIDRemovesDeadSession`.
- `TestRemoveStaleSessionFileKeepsUnparsableContent` (garbage and empty files).
- `TestGetRunningSessionPIDWaitsForLockBeforeRemoving` and `TestKillSessionWaitsForLockBeforeRemoving`. While the test holds the lock, each caller must block, and a session file rewritten with a live PID must survive. Reverting either call site to an unlocked `os.Remove` fails its test; this was checked by mutation. These two tests were added after the Fable re-review, which found the call sites still unguarded.

The reviewer compared `--status`/`--kill` between the old and new binaries in four states (no file, dead PID, garbage, empty). Messages, exit codes and remaining files were identical.

Follow-ups found during review (pre-existing, not changed here):
- A session file holding `-1` or `0` makes `getRunningSessionPID` treat `Kill(-1, 0)` as "alive". `killSession` would then send SIGINT to `-1`, which means every process of the user (record.go ~163, ~278). Worth its own ticket.
- When the lock file is owned by another user, `fs.protected_regular` makes the `O_CREAT` open fail, so the stale-file cleanup is skipped. Minor.

Verification on branch `fix/low-mechanical-tickets`: `make -B build`; `go test -race -count=1 ./...` and `go vet ./...` in core/; `go test -cover` and `go vet` in core/internal/perfmonger; `uv run pytest -q` (70 passed, 1 skipped).

Review: no human review (waived by the user on 2026-12-11). Independent review by a Fable subagent: PASS on the fix commits, then PASS on the follow-up commits that addressed its findings.
