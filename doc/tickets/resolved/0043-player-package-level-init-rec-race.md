---
title: Package-level init_rec causes a data race and wrong elapsed_time across player calls
type: bug
priority: medium
status: resolved
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 2/3 skeptics.

In `core/cmd/perfmonger-core/player/player.go`, `init_rec` is declared as a
package-level variable (line 26) and written by each call to `RunDirect`
(line 256). It is read in `showStat` (line 114) to compute `elapsed_time`.

Because `RunDirect` (and `RunWithOption`/`Run`, which delegate to it) is intended
as a reusable library API, this shared mutable state is unsafe:

- If `RunDirect` is called concurrently from multiple goroutines, the writes to
  `init_rec` race and `elapsed_time` is computed against an arbitrary call's first
  record.
- Even sequentially, a second call on a different log file overwrites `init_rec`,
  so any interleaving or reuse produces `elapsed_time` values relative to the
  wrong baseline.

Why it is a bug: a library entry point holds per-invocation state in a package
global, producing incorrect output and a data race when used as designed.

Suggested direction: move `init_rec` into per-invocation local state (e.g. a struct
or a value threaded through the decode loop / passed to `showStat`) so each
`RunDirect` call has its own baseline record.

## Triage

- Complexity: low
- Mechanical fix: yes
- Requires user decision: no
- Affected files: 1 (core/cmd/perfmonger-core/player/player.go)
- Fix strategy: in-place
- Notes: Re-triaged 2026-12-11: still valid. `var init_rec` remains at player.go:26, written at player.go:280 and read by showStat at player.go:119. Both identifiers are unexported and used only in player.go, so passing the baseline record into showStat and holding a per-struct field behave the same from outside; the choice is the implementer's. It is the only package-level mutable state left (printer is local, the regex lives in option). The diff overlaps the decode loop edited by #0042/#0044, so merge conflicts are possible but small.

## Implementation Notes

Mechanical as of the 2026-12-11 re-triage. Plan: drop the package-level `init_rec` (player.go:26). Keep the baseline record as a local in RunDirect (set where player.go:280 now assigns it) and pass it to `showStat` as a parameter (read at player.go:119). Add a Go test that calls RunDirect twice on different logs (and/or concurrently under `go test -race`) and checks that `elapsed_time` starts from 0 for each call.

## Resolution

Fixed on branch `fix/low-mechanical-tickets`.

- 0960b87 fix(player): keep the elapsed_time baseline per call
- b0503db test(player): close the log reader in writeShiftedLog

Changes: the package-level `init_rec` is removed. The baseline record is now a local in `runDirect` and is passed to `showStat`.

Tests: `TestRunDirectConcurrentCallsKeepOwnBaseline` runs three time-shifted copies of a log concurrently for 20 rounds. It fails without the fix even without `-race`, on a wrong first `elapsed_time`, and `-race` also reports the data race.

Note: a purely sequential reuse did not misbehave in the old code, because each call overwrote `init_rec` first. The real defect was concurrent calls.

Verification on branch `fix/low-mechanical-tickets`: `make -B build`; `go test -race -count=1 ./...` and `go vet ./...` in core/; `go test -cover` and `go vet` in core/internal/perfmonger; `uv run pytest -q` (70 passed, 1 skipped).

Review: no human review (waived by the user on 2026-12-11). Independent review by a Fable subagent: PASS on the fix commits, then PASS on the follow-up commits that addressed its findings.
