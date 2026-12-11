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
