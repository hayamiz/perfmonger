---
title: ReadCpuStat indexes CoreStats with unvalidated CPU number from /proc/stat (out-of-bounds panic)
type: bug
priority: high
status: resolved
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 3/3 skeptics.

In `core/internal/perfmonger/perfmonger_linux.go` around lines 168-173,
`ReadCpuStat` sizes `record.Cpu.CoreStats` from the core count obtained at startup
(`nproc --all`, or `runtime.NumCPU()` as a fallback). It then parses the CPU number
from each `cpu<N>` line of `/proc/stat` into `n_core` (line 168) and directly
indexes the slice at line 173 (`&record.Cpu.CoreStats[n_core]`) with no bounds
check.

If `/proc/stat` reports a CPU number `>= len(CoreStats)`, the access panics with
"index out of range". This can happen when:

- a CPU is hot-plugged online between when `nproc` ran and when `/proc/stat` is
  read, or
- in containerized environments where `nproc` sees only the cgroup quota while
  `/proc/stat` exposes all host CPUs.

A panic in the sampling loop bypasses `out.Flush()` and `gzwriter.Close()`, leaving
a corrupted gzip output file.

Why it is a bug: untrusted-length kernel input is used as a slice index, crashing
the recorder and corrupting output on realistic configurations.

Suggested direction: bounds-check `n_core` against `len(record.Cpu.CoreStats)` and
either grow the slice to accommodate new cores or skip/ignore out-of-range CPU
lines, rather than indexing unconditionally.

## Triage

- Complexity: low
- Mechanical fix: yes
- Requires user decision: no
- Affected files: 2 (core/internal/perfmonger/perfmonger_linux.go, perfmonger_linux_test.go)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11: the unchecked index remains at perfmonger_linux.go:188, but the ticket overstates it. NumCpuCores() uses `nproc --all`, which is not cgroup-limited, so only a CPU number at or above the configured count (rare hot-plug, or the runtime.NumCPU() fallback undercounting) triggers it; the gzip-corruption part is mitigated by newGzipBufWriter's flush-and-close on panic. Skipping out-of-range cores is the only consumer-safe option: GetCpuUsage (usage.go:185-194) indexes c1 and c2 CoreStats with c1.NumCore, so growing the slice breaks deltas, and erroring out trades the panic for a failed recording.

## Implementation Notes

Re-verified 2026-12-11; line numbers have drifted.

Current state:
- perfmonger_linux.go:129 sizes `record.Cpu` once with `NewCpuStat(NumCpuCores())`. `NumCpuCores()` (lines 101-118) uses `nproc --all`, falling back to `runtime.NumCPU()`. `nproc --all` is not cgroup-limited, so the "nproc sees only the cgroup quota" scenario in the Description is incorrect. Only a CPU number at or above the configured count can overflow: a pathological hot-plug, or the `runtime.NumCPU()` fallback (affinity-limited) undercounting when `nproc` is missing.
- Line 183 parses the CPU number with `Sscanf(line[3:7], ...)`, and line 188 indexes `CoreStats[n_core]` unguarded. A negative `n_core` is not rejected either.
- The gzip-corruption part is mitigated: `newGzipBufWriter` in recorder.go (~line 500) flushes and closes on panic and re-panics. The crash itself remains.

Decision (made at triage, with rationale): skip out-of-range cores (Option B). Option A (grow) is rejected because `GetCpuUsage` (usage.go:185-194) indexes both `c1.CoreStats[idx]` and `c2.CoreStats[idx]` using `c1.NumCore`, and the player, summarizer and plotformatter all assume a constant core count. Option C (error out) only trades the panic for a failed recording.

Plan:
1. Extract the /proc/stat parsing from `ReadCpuStat` into `parseCpuStat(record *StatRecord, r io.Reader) error`, following the `parseNetStat` precedent from #0041. `ReadCpuStat` keeps opening the file and initialising `record.Cpu` and `record.Proc`.
2. In the per-core branch, after parsing `n_core`, add `if n_core < 0 || n_core >= len(record.Cpu.CoreStats) { continue }`. Guard `len(line) < 4` before slicing the prefix. Keep `NumCore` unchanged.
3. Tests in perfmonger_linux_test.go: input with `cpu0`, `cpu1` and `cpu99` against a `NewCpuStat(2)` record; assert no panic, cores 0 and 1 filled, `len(CoreStats)` still 2.

Optional follow-up, out of scope: the same guard for the per-core count in /proc/interrupts parsing (perfmonger_linux.go:302-305).

## Resolution

Fixed on branch `fix/low-mechanical-tickets`.

- 74aef0f fix(core): skip out-of-range CPU numbers in /proc/stat parsing

Changes (core/internal/perfmonger/perfmonger_linux.go):
- The /proc/stat parsing is extracted into `parseCpuStat(record, io.Reader)`.
- CPU numbers with `n < 0 || n >= len(CoreStats)` are skipped, and `NumCore` is unchanged.
- Prefix checks use `strings.HasPrefix` instead of slicing, so short or empty lines no longer panic.
- The CPU number is parsed with `strconv.Atoi` on the first field, so `cpu12345` is no longer truncated to 1234.
- Malformed lines now return an error instead of panicking. The recorder ignores `ReadCpuStat`'s error, as it does for the other Read*Stat calls, so a malformed line now yields a partially filled record instead of a crash.

Tests:
- `TestParseCpuStatWellFormed`.
- `TestParseCpuStatOutOfRangeCore` (cpu0, cpu1 and cpu99 against `NewCpuStat(2)`).
- `TestParseCpuStatMalformedLines`.
- The reviewer also parsed this host's real /proc/stat with the base and the new code against a reference parser: 16 cores, all fields, ctxt and processes were identical.

Follow-ups (out of scope):
- Decide whether the recorder should drop or log a sample when a Read*Stat call fails, instead of ignoring the error.
- The `bufio.Scanner` 64 KB line limit and the unchecked `scan.Err()` could zero later fields after a very long `intr` line. This predates the change.

Verification on branch `fix/low-mechanical-tickets`: `make -B build`; `go test -race -count=1 ./...` and `go vet ./...` in core/; `go test -cover` and `go vet` in core/internal/perfmonger; `uv run pytest -q` (70 passed, 1 skipped).

Review: no human review (waived by the user on 2026-12-11). Independent review by a Fable subagent: PASS on the fix commits, then PASS on the follow-up commits that addressed its findings.
