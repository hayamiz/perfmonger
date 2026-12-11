---
title: Harden the session and lock files kept in the shared temp directory
type: enhancement
priority: medium
status: open
created: 2026-12-11
updated: 2026-12-11
---

## Description

Split out from #0069 (Part B), which only rejected PIDs that kill(2) would treat as a process group, every process, or a truncated value.

`perfmonger record --background` keeps its state in `os.TempDir()`, which is the shared, sticky `/tmp` by default:

- The session file is `perfmonger-<user>-session.pid`, from `sessionFilePath` (core/cmd/perfmonger/record.go:140) and `recorder.SessionFilePath` (core/cmd/perfmonger-core/recorder/recorder.go:415).
- The lock file `.perfmonger.lock` is one file for all users (record.go:149, recorder.go:430 and 460).

Problems:

1. **The session file is trusted without any ownership check.**
   - `getRunningSessionPID` reads whatever file has that name.
   - Another local user can create `/tmp/perfmonger-<victim>-session.pid` first, holding the PID of one of the victim's processes. The victim's `record --kill` then sends SIGINT to that process, and `record --status` reports it.
   - The victim cannot remove or overwrite a file another user owns in a sticky directory, so the victim's own `record --background` keeps failing.
2. **`recorder.WriteSessionFile` (recorder.go:428-454) writes with `ioutil.WriteFile(..., 0644)` and ignores the error**, both for the lock file and for the session file.
   - The write follows symlinks. `fs.protected_symlinks` usually blocks this in /tmp, but the code does not rely on it explicitly.
   - When the write fails (for example the file belongs to another user), the recorder still reports success and the session file keeps the foreign content.
3. **The lock file is shared by all users.**
   - Any user can hold `LOCK_EX` on it indefinitely, which blocks every other user's `WriteSessionFile`.
   - With `fs.protected_regular=2`, opening another user's lock file with `O_CREAT` (record.go `removeStaleSessionFile`) fails with EACCES, so stale-session cleanup is skipped.
4. **`killSession` signals any positive PID that is alive.** It does not check that the process is a perfmonger recorder.

Why it matters: on a multi-user host, another local user can make `record --kill` interrupt an unrelated process of the victim, or deny the victim background recording.

## Decision needed

- Where the files should live. Options: keep `os.TempDir()`, use `$XDG_RUNTIME_DIR` when it is set (per-user, mode 0700), or use a per-user subdirectory such as `/tmp/perfmonger-<uid>/` created with mode 0700 and verified.
- What to do with a session file that is not a regular file or is not owned by the current user: refuse with an error, ignore it as "no session", or remove it when possible.
- Whether `killSession` should check `/proc/<pid>/cmdline` (or `/proc/<pid>/exe`) before signalling.
- Compatibility: the pytest background tests (tests/test_background.py) compute the /tmp path, and both the Go CLI and the recorder build it. All of them must change together.
- The session file's content, coordinated with #0079 (added 2026-12-11). `record --status` in #0079 needs the session's output path, interval, timeout and backoff setting. Two sources are possible:
  - the session file stays a bare PID, and `--status` parses `/proc/<pid>/cmdline`, the same file a `killSession` cmdline check would read;
  - the session file becomes a record (e.g. JSON) that holds the PID and those settings.
  The record would be written with the same `O_EXCL|O_NOFOLLOW`, 0600 and ownership checks as above. Decide this here, since this ticket already rewrites how the file is created and read.

## Suggested direction (once decided)

- Create the files with `O_CREAT|O_EXCL|O_NOFOLLOW` and mode 0600. Check `Lstat` ownership and file type before trusting them.
- Return write errors from `WriteSessionFile` instead of ignoring them.
- Use a per-user lock file.
- Add tests with `t.Setenv("TMPDIR", t.TempDir())` for a symlinked session file, a file owned by another user (skip when root cannot simulate it), and a PID whose cmdline is not perfmonger.
