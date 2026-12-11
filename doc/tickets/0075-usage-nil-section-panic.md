---
title: Usage helpers panic on records without a CPU or disk section
type: bug
priority: low
status: open
created: 2026-12-11
updated: 2026-12-11
---

## Description

Found during the Fable review of #0049 (2026-12-11). This bug predates that work.

`GetCpuUsage(c1, c2 *CpuStat)` (core/internal/perfmonger/usage.go:185) and `GetDiskUsage1(t1, d1 *DiskStat, t2, d2 *DiskStat, ...)` (usage.go:372) dereference their arguments without nil checks (`c1.NumCore`, `d1.Entries`). The callers do not guard all of them:

- **plotformatter** (core/cmd/perfmonger-core/plotformatter/plotformatter.go):
  - It checks `Cpu != nil` only for the first record (:350).
  - It calls `ss.GetDiskUsage1(prev_rec.Time, prev_rec.Disk, ...)` (:393) and `ss.GetCpuUsage(prev_rec.Cpu, cur_rec.Cpu)` (:456) for every later record without checks. It never checks `Disk` at all.
- **player** (core/cmd/perfmonger-core/player/player.go:124, :139):
  - It checks only `cur_rec.Cpu` / `cur_rec.Disk` before calling `showCpuStat` / `showDiskStat`, which pass `prev_rec`'s section too.
  - A log whose section appears after the first record (prev nil, cur non-nil) therefore panics.
- **summarizer** (summarizer.go:180, :191) checks both records and is safe.

How such logs arise:
- A recorder run with `RecorderOption.NoDisk` (the legacy `--no-disk` flag or an API caller; the cobra `record` command has no `--no-disk`) writes records without a disk section. `plot` on such a log panics in `GetDiskUsage1`.
- Crafted or corrupted logs can have sections that come and go. #0071 option (b) would also produce them on purpose.

Since #0049, `plot` returns errors for every other failure, so this nil-dereference panic is the remaining way plot's RunDirect can panic on bad input.

## Suggested direction

- Return an error from `GetCpuUsage` / `GetDiskUsage1` when an argument is nil. This is cheap and protects every caller.
- Make plotformatter skip the CPU or disk output when the section is absent in either record, instead of failing the whole plot. Decide whether an absent section is an error or "no data"; for a `--no-disk` log, skipping disk output is probably expected.
- Make the player check `prev_rec`'s section as well.
- Add Go tests with crafted logs: a log without disk sections, and a log whose section appears after the first record. Each must neither panic in play nor in plot. Also add unit tests for nil arguments of both helpers.
