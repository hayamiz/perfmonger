---
title: fingerprint runCommand reports absent optional commands as step failures
type: bug
priority: low
status: open
created: 2026-12-11
updated: 2026-12-11
---

## Description

Found during triage and review of #0033 (2026-12-11). This bug predates branch `fix/low-mechanical-tickets`; it is the counterpart of #0033 for external commands.

`runCommand` (core/cmd/perfmonger/fingerprint.go:144-152) appends every command failure to `f.errors`, as introduced by #0031. `doWithMessage` then reports the enclosing step as "failed". Many of the probed commands are optional and are often simply not installed: `lsb_release` (saveDistroInfo), `numactl`, `lspci`, `lsblk`, and `fdisk`, which also fails as non-root. On minimal systems and containers, steps such as "Saving distro info" are therefore still shown as failed after #0033, even though `fingerprint` copes with the missing output.

Why it is a bug: normal, expected conditions are reported as failures, which hides real ones.

Suggested direction: in `runCommand`, do not record `exec.ErrNotFound` (`errors.Is(err, exec.ErrNotFound)`). Decide whether a non-zero exit of an installed command should still count; for `fdisk` as non-root it is expected. Add Go unit tests for an absent command, which must not be recorded, and for a failing installed command.

## Triage

- Complexity: low
- Mechanical fix: yes
- Requires user decision: no
- Affected files: 2 (core/cmd/perfmonger/fingerprint.go, core/cmd/perfmonger/fingerprint_test.go)
- Fix strategy: in-place
- Notes: Triaged 2026-12-11: valid on HEAD (runCommand at fingerprint.go:144-154 still records every error). Skipping only `errors.Is(err, exec.ErrNotFound)` is unambiguous and mirrors the #0033 readFile fix. Handling of non-zero exits of installed commands is a separate behavior question; keeping the current behavior (record them) is the safe default, so no decision blocks the fix. Note the existing test TestRunCommandRecordsErrorOnFailure uses a nonexistent command and must be rewritten.

## Implementation Notes

Verified against HEAD (core/cmd/perfmonger/fingerprint.go): `runCommand` is at :144-154 and appends every error from `exec.Command(...).CombinedOutput()` to `f.errors`; `doWithMessage` (:104) turns any new entry into "failed". The sibling fix #0033 (resolved, `readFile` at :122-135) set the precedent: expected-absence conditions are returned to the caller but not recorded.

External commands run by fingerprint (callers all use `if output, _ := f.runCommand(...); len(output) > 0`, so none is required):
- lscpu (:189), free -h (:220), df -h (:242), mount (:247), lsmod (:290), uname -a (:299), sysctl -a (:329), ip addr / ip route (:338, :345): present on essentially every system. Not-installed is unexpected, though `ip` and `lscpu` can be missing in tiny containers.
- numactl --hardware (:225), lspci -vvv (:283), lsb_release -a (:306), netstat -i (:352), lsblk -t (:237): optional, often not installed (minimal images, containers, no net-tools or pciutils).
- fdisk -l (:232): usually installed (util-linux) but often under /sbin, not on a non-root PATH, so it can also show up as not found; as non-root it may print permission errors and/or exit non-zero depending on the util-linux version.

Not-installed is an expected condition for the optional group, and `errors.Is(err, exec.ErrNotFound)` identifies it unambiguously (exec.Command sets `cmd.Err` from LookPath, and CombinedOutput returns it; a non-zero exit is an `*exec.ExitError`, never ErrNotFound). So the ErrNotFound part is mechanical.

Plan (part 1, mechanical):
- In `runCommand`, if `errors.Is(err, exec.ErrNotFound)`, return `(output, cmdErr)` without appending to `f.errors` (same shape as readFile: caller still gets the error). `errors` is already imported by #0033.
- Tests in core/cmd/perfmonger/fingerprint_test.go (convention: `&fingerprintCommand{errors: []error{}}`, check `len(f.errors)`): change the existing `TestRunCommandRecordsErrorOnFailure`, which uses a nonexistent command and asserts 1 recorded error; that assertion now contradicts the fix. Rewrite it as `TestRunCommandAbsentIsNotRecorded` (returns non-nil error, `len(f.errors) == 0`), and add a test that an installed failing command (`false`, or `sh -c 'exit 3'`) is still recorded and returns an error. Keep `TestRunCommandSucceeds`.
- Verify with `cd core && go test ./cmd/...` and tests/test_fingerprint.py.

Part 2 (non-zero exit of an installed command) is a separate behavior decision. Options: (a) keep recording all non-zero exits (simplest, matches the ticket's literal minimum, leaves `fdisk -l` as non-root potentially "failed"); (b) never record non-zero exits (hides real failures such as a crashing lscpu, and partially reverts #0031's intent); (c) per-call "best-effort" flag or a list of commands whose non-zero exit is tolerated (e.g. fdisk, sysctl). Recommended default: (a), i.e. do part 1 only and file a follow-up if non-root fdisk noise is a problem, since part 1 alone resolves the "absent command" bug the ticket title describes.
