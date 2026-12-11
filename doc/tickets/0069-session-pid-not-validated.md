---
title: Session PID file content is not validated, so record --kill can signal every user process
type: bug
priority: high
status: open
created: 2026-12-11
updated: 2026-12-11
---

## Description

Found during the Fable review of branch `fix/low-mechanical-tickets` (2026-12-11, while reviewing #0016). This bug predates that branch; the branch did not introduce it.

`getRunningSessionPID` (core/cmd/perfmonger/record.go:261) reads the session file `$TMPDIR/perfmonger-<user>-session.pid`. It parses the file with `strconv.Atoi` and treats the PID as alive when `syscall.Kill(pid, 0)` succeeds (record.go:278). Nothing checks that the value is a positive PID:

- With `-1`, `kill(-1, 0)` succeeds because it targets every process the user may signal, so the session looks alive.
  - `killSession` (record.go:153) then calls `syscall.Kill(-1, SIGINT)` (record.go:163), which sends SIGINT to **every process of the user** (all but init and the caller).
- With `0`, the signal goes to the caller's own process group.
- With another negative value `-N`, the signal goes to process group N.
- `record --background` would also report "already running" forever.

The session file lives in the shared, predictable `/tmp` by default. If another local user creates it first, its content is under that user's control. A corrupted file has the same effect.

Why it is a bug: corrupt or planted input turns `perfmonger record --kill` into a mass-signal of the user's processes.

Suggested direction:
- Reject any parsed PID `<= 0` in `getRunningSessionPID` and treat such a file as stale or invalid. Do the same anywhere else a PID is read from the session file.
- Consider whether the file should also be checked for ownership (owned by the current uid, not a symlink) before trusting it. The same question applies to how `recorder.WriteSessionFile` creates it in a shared directory.
- Add regression tests for `-1`, `0` and `-N` contents. They must never call `Kill` with a non-positive PID, and must use `t.Setenv("TMPDIR", t.TempDir())`.
