---
title: fingerprint readFile inflates f.errors for expected-missing files, marking steps failed
type: bug
priority: low
status: resolved
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 3/3 skeptics.

In `core/cmd/perfmonger/fingerprint.go` around lines 120-127, `readFile`
unconditionally appends any error to `f.errors` before returning it. Several
callers intentionally probe for files that may legitimately not exist —
`saveProcInfo` (lines 153, 165) and `saveDistroInfo` (line 304), e.g.
`/etc/redhat-release` on a Debian system, or unreadable `/proc/sys/fs` entries.

Each such expected-absent file increments `f.errors`, and because the error count
is used as the pass/fail indicator, `doWithMessage` reports the enclosing step as
"failed" even though the function handled the absence gracefully. Concretely,
"Saving distro info" is marked failed on every non-RHEL system simply because
`/etc/redhat-release` is absent.

Why it is a bug: normal, expected "file not found" conditions are recorded as
failures, producing misleading status on the majority of systems.

Suggested direction: do not record expected-absent files as errors — either have
`readFile` return the error without appending to `f.errors` and let callers decide,
or add an "optional file" variant that treats `os.IsNotExist` (and expected
permission errors) as a non-error. Reserve `f.errors` for genuinely unexpected
failures.

## Triage

- Complexity: low
- Mechanical fix: yes
- Requires user decision: no
- Affected files: 1-2 (core/cmd/perfmonger/fingerprint.go; optionally a Go unit test in core/cmd/perfmonger/)
- Fix strategy: in-place
- Notes: Re-triaged 2026-12-11: still valid; #0031/#0032 did not touch readFile (fingerprint.go:120-127). All 7 call sites read best-effort files and already ignore a failed read (`if content, err := f.readFile(..); err == nil`), so no file is required. One rule inside readFile settles every site: do not append NotExist or Permission errors to f.errors, keep appending anything else. Note that runCommand (since #0031) causes the same spurious "failed" for absent commands such as lsb_release; that is a separate follow-up.

## Implementation Notes

Re-verified 2026-12-11. Line numbers drifted: the ticket's 153/165/304 are now call sites at 156, 168 and 307. #0031 and #0032 did not change `readFile`; they only set the precedent that `f.errors` holds failures worth surfacing.

Call-site classification. All 7 `readFile` call sites are optional, and none is required:
- :156, `/proc/{cpuinfo,meminfo,mdstat,mounts,interrupts,diskstats,partitions,ioports,version,cmdline,filesystems,swaps}`. `mdstat` is absent without the md module; `ioports` is absent or restricted in containers and VMs.
- :168, `/proc/sys/fs/*`. Some entries are EACCES for non-root, and the caller already writes a "permission denied" placeholder.
- :197, cpufreq `scaling_*`. Often absent in VMs and containers; `scaling_cur_freq` is often unreadable for non-root.
- :261, `/sys/block/<dev>/{size,queue/scheduler,queue/rotational,queue/hw_sector_size}`. Absent for some dm, md, zram, nvme and virtio devices.
- :307, `/etc/{debian_version,redhat-release,os-release}`. Each distro lacks the others' file.

Chosen approach (no caller changes): keep the single `readFile` signature. Do not append errors matching `errors.Is(err, fs.ErrNotExist)` or `errors.Is(err, fs.ErrPermission)` to `f.errors`; still append anything else (EIO, EISDIR, ...). Callers still receive the error and keep their `err == nil` handling. A per-call expected list or a separate optional variant would add API for no benefit, since there are no required files.

Tests: a Go unit test where a missing path and an unreadable temp file leave `len(f.errors)` at 0, while reading a directory (EISDIR) is still recorded. Run tests/test_fingerprint.py.

Related, out of scope: since #0031, `runCommand` appends to `f.errors` for commands that are merely absent on common systems (`lsb_release` in saveDistroInfo :298, `numactl`, `lspci`, `fdisk` as non-root, `lsblk`). So "Saving distro info" can still be marked failed after this fix. Consider a follow-up ticket to treat `exec.ErrNotFound` as non-fatal.

## Resolution

Fixed on branch `fix/low-mechanical-tickets`.

- 4d3ae9b fix(core): do not record absent or unreadable files as fingerprint errors

Changes:
- `readFile` (core/cmd/perfmonger/fingerprint.go) no longer appends `fs.ErrNotExist` or `fs.ErrPermission` errors to `f.errors`. It still returns them to callers.
- Other errors, such as EISDIR or EIO, are still recorded.
- Callers are unchanged.
- On a Debian-like host, "Saving block device info" and "Saving distro info" now show done instead of failed.

Tests:
- `TestReadFileMissingIsNotRecorded`.
- `TestReadFilePermissionDeniedIsNotRecorded`, which is skipped when run as root.
- `TestReadFileOtherErrorsAreRecorded`.
- `TestReadFileSuccess`.

Follow-up (out of scope): `runCommand` still records absent commands such as `lsb_release`, `numactl` or `lspci` as failures, so some steps can still show failed on minimal systems.

Verification on branch `fix/low-mechanical-tickets`: `make -B build`; `go test -race -count=1 ./...` and `go vet ./...` in core/; `go test -cover` and `go vet` in core/internal/perfmonger; `uv run pytest -q` (70 passed, 1 skipped).

Review: no human review (waived by the user on 2026-12-11). Independent review by a Fable subagent: PASS on the fix commits, then PASS on the follow-up commits that addressed its findings.
