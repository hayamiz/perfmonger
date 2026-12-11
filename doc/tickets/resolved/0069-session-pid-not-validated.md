---
title: Session PID file content is not validated, so record --kill can signal every user process
type: bug
priority: high
status: resolved
created: 2026-12-11
updated: 2026-12-11
---

## Description

Found during the Fable review of branch `fix/low-mechanical-tickets` (2026-12-11, while reviewing #0016). This bug predates that branch; the branch did not introduce it.

`getRunningSessionPID` (core/cmd/perfmonger/record.go:261) reads the session file `$TMPDIR/perfmonger-<user>-session.pid`. It parses the file with `strconv.Atoi` and treats the PID as alive when `syscall.Kill(pid, 0)` succeeds (record.go:278). Nothing checks that the value is a positive PID:

- With `-1`, `kill(-1, 0)` succeeds because it targets every process the user may signal, so the session looks alive.
  - `killSession` (record.go:153) then calls `syscall.Kill(-1, SIGINT)` (record.go:163), which sends SIGINT to **every process of the user** (all but init and the caller).
- With another negative value `-N`, the signal goes to process group N.
- With `0`, `getRunningSessionPID` returns 0, which callers read as "no session", so nothing is signalled. The file is silently accepted and never removed. (Corrected at triage: an earlier version of this ticket said the signal would go to the caller's own process group.)
- `record --background` is not affected: `run()` checks `sessionPID > 0`. (Corrected at triage: an earlier version said it would report "already running" forever.)

The session file lives in the shared, predictable `/tmp` by default. If another local user creates it first, its content is under that user's control. A corrupted file has the same effect.

Why it is a bug: corrupt or planted input turns `perfmonger record --kill` into a mass-signal of the user's processes.

Suggested direction:
- Reject any parsed PID `<= 0` in `getRunningSessionPID` and treat such a file as stale or invalid. Do the same anywhere else a PID is read from the session file.
- Consider whether the file should also be checked for ownership (owned by the current uid, not a symlink) before trusting it. The same question applies to how `recorder.WriteSessionFile` creates it in a shared directory.
- Add regression tests for `-1`, `0` and `-N` contents. They must never call `Kill` with a non-positive PID, and must use `t.Setenv("TMPDIR", t.TempDir())`.

## Triage

- Complexity: low
- Mechanical fix: yes
- Requires user decision: no
- Affected files: 2 (core/cmd/perfmonger/record.go, core/cmd/perfmonger/record_test.go)
- Fix strategy: in-place
- Notes: Triaged 2026-12-11: The bug is real and still present at HEAD. getRunningSessionPID (record.go:261) returns any Atoi result for which kill(pid,0) succeeds, so a file containing -1 or -N makes killSession (record.go:153) call syscall.Kill(pid, SIGINT) with a negative pid (mass or process-group signal). The core fix is mechanical: reject pid <= 0 in getRunningSessionPID (and defensively in removeStaleSessionFile), plus regression tests. The ownership / O_NOFOLLOW hardening is a separate, optional change with a policy choice, so it should be split out. One claim in the ticket is slightly off: run() checks sessionPID > 0, so negative values do NOT make --background report already running; only killSession is dangerous.

## Implementation Notes

Verified against HEAD (branch fix/low-mechanical-tickets).

**Readers of the session file (only these parse a PID):**
- `getRunningSessionPID` (core/cmd/perfmonger/record.go:261): `strconv.Atoi`, then `syscall.Kill(pid, 0)`; no range check. This is the single source for `run()` (record.go:129, `sessionPID > 0`), `killSession` (record.go:154) and `showStatus` (record.go:220).
- `removeStaleSessionFile` (record.go:188): parses the PID and only compares it with `deadPID`, then calls `Kill(deadPID, 0)`. It cannot signal anything with SIGINT, but with `deadPID <= 0` it could not be reached today because the caller never passes one (Kill(-1,0) succeeds, Kill(0,0) succeeds).
- `recorder.WriteSessionFile` (core/cmd/perfmonger-core/recorder/recorder.go:428) only writes `os.Getpid()`; nothing in recorder.go reads the file. No other Go code reads it (`grep sessionFilePath|SessionFilePath` confirms). Python tests only mirror the path.

**Actual impact per value (code reading only, nothing was executed):**
- `-1`: `kill(-1,0)` succeeds, function returns -1, `killSession` skips its `pid == 0` guard and calls `Kill(-1, SIGINT)` in a loop (up to 5 times). This is the dangerous case. `showStatus` fails at /proc/-1/cmdline (harmless). `run()` ignores it because `-1 > 0` is false (the ticket's 'already running forever' claim does not hold for negatives).
- `-N`: SIGINT to process group N.
- `0`: `kill(0,0)` succeeds, the function returns 0, which callers read as 'no session', so nothing is signalled. But the file is never removed and the value is silently accepted; reject it for clarity.

**Part A, mechanical (do this):**
1. In `getRunningSessionPID`, after `Atoi`, `if err != nil || pid <= 0 { return 0 }`. Treat such a file as invalid. Do not call `Kill` and do not call `removeStaleSessionFile` for it (do not delete it automatically, consistent with `TestRemoveStaleSessionFileKeepsUnparsableContent`, which keeps unparsable content). Add a short English comment.
2. In `removeStaleSessionFile`, add an early `if deadPID <= 0 { return }` as defense in depth.
3. Optionally make `killSession` check `pid <= 0` instead of `pid == 0` (cheap belt and braces).
4. Tests in record_test.go (each with `t.Setenv("TMPDIR", t.TempDir())`, matching the existing tests, so the real `/tmp/perfmonger-<user>-session.pid` is never touched): table test over contents `-1`, `0`, `-12345`, `-2147483648` (and maybe a value above int range) writing the file then asserting `getRunningSessionPID() == 0` and the file still exists. For `killSession`, assert it returns the 'no session running' error for those contents. Tests must never place a non-positive PID anywhere that reaches `Kill` with SIGINT; with the fix, the only `Kill` reached is none (guard returns before). If wanted, inject the signal function to prove it is not called, but that is not required because the guard precedes every Kill.

**Part B, optional hardening (split into a follow-up ticket):** check that the session file is a regular file (`Lstat`, not a symlink; open with `O_NOFOLLOW`) and owned by the current uid before trusting it, and create it in `WriteSessionFile` with `O_EXCL|O_NOFOLLOW` and mode 0600 (it currently uses `ioutil.WriteFile` mode 0644, which follows symlinks, and the lock file is also in shared /tmp). Another hardening is to verify `/proc/<pid>/cmdline` looks like perfmonger before sending SIGINT, since a planted positive PID of any process of the same user is still killed. These involve policy choices (what to do on a foreign-owned file: error, ignore, or remove; whether to move the files to `$XDG_RUNTIME_DIR`; compatibility with the Python tests that read the `/tmp` path), so they need a user decision. They are not needed to close the PID <= 0 bug, so Part A can ship alone.

## Resolution

Fixed on branch `fix/low-mechanical-tickets` (Part A; Part B, the ownership/O_NOFOLLOW hardening, is not done).

- 68033b2 fix(record): reject non-positive PIDs read from the session file
- ac4d92c fix(record): reject session PIDs that kill(2) would truncate

Changes (core/cmd/perfmonger/record.go):
- Every kill(2) call goes through a new package variable `signalProcess` (default `syscall.Kill`), so tests can use a fake.
- Session PIDs are parsed by `parseSessionPID` and accepted only if `validSessionPID` holds: `0 < pid <= math.MaxInt32`.
  - The upper bound was added after review. kill(2) takes a 32-bit pid_t, so the kernel turned 4294967295 into -1, and that value passed the first `pid <= 0` guard.
- `getRunningSessionPID` reports an invalid file as "no session". It sends no signal and leaves the file in place.
- `killSession` and `removeStaleSessionFile` refuse invalid PIDs as defense in depth.
- `record --kill` with such a file prints "No perfmonger record session is running." and signals nothing.

Tests (record_test.go):
- `TestGetRunningSessionPIDRejectsInvalidPID`, `TestKillSessionRejectsInvalidPID` and `TestRemoveStaleSessionFileIgnoresInvalidPID`.
- They are table tests over -1, 0, -12345, -2147483648, 2147483648, 4294967295, 4294967296, 8589922247 and 9223372036854775807.
- Each installs a fake `signalProcess` before writing the file. The fake never calls the real syscall, so a reverted guard cannot signal anything.
- Mutation-checked: removing the check in `parseSessionPID`, the `pid > 0` condition, or only the upper bound fails the tests. The guards at the top of `killSession` and `removeStaleSessionFile` are defense in depth: with `parseSessionPID` in place, removing either alone changes nothing observable, so no test pins them.

Follow-up: Part B. Before trusting the session file in the shared /tmp, check that it is a regular file owned by the current user (O_NOFOLLOW, 0600). Also consider checking that the PID is a perfmonger process. This needs a user decision and can be split into its own ticket.

Verification on branch `fix/low-mechanical-tickets`: `make build` (it now always rebuilds, #0073); `go test -race -count=1 ./...` and `go vet ./...` in core/; `go test -cover` and `go vet` in core/internal/perfmonger; `uv run pytest -q` (87 passed, 1 skipped).

Review: no human review (waived by the user on 2026-12-11). Independent review by a Fable subagent: REJECT for the #0069/#0072/#0073 group, because session PIDs above math.MaxInt32 were truncated by kill(2) to -1/0/-N (fixed in ac4d92c); #0072 and #0073 had no findings beyond nits; the follow-up commits were then re-reviewed: PASS, with nits only (the two defense-in-depth PID guards are not pinned by tests on their own, the unused `makeMemDatTmpFile` does not use the new `createTmpFile` seam, and `plot --disk-only '('` printing usage is checked by hand but has no pytest).
