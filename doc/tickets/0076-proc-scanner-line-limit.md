---
title: /proc readers stop silently at lines longer than 64 KB
type: bug
priority: low
status: open
created: 2026-12-11
updated: 2026-12-11
---

## Description

Split out from #0071, which noted it as a related sub-issue. Its triage recommended its own ticket because it is mechanical on its own.

Every reader in core/internal/perfmonger/perfmonger_linux.go uses `bufio.NewScanner` with the default 64 KB maximum token size and never calls `scan.Err()`:

- `ReadCpuStat` / `parseCpuStat` (~:148)
- `ReadInterruptStat` (~:308)
- `ReadDiskStats` (~:354)
- `ReadNetStat` (~:426)
- `ReadMemStat` (~:485)
- the scanner at ~:34

When a line exceeds 64 KB, `Scan()` returns false with `bufio.ErrTooLong`. The loop ends as if the file were complete, and every field after that line stays at zero, with no error.

Realistic triggers are hosts with many CPUs or interrupts:
- the `intr` line of /proc/stat has one count per IRQ;
- /proc/interrupts has one column per CPU on every line.

For example, the `ctxt` and `processes` fields after a very long `intr` line are lost.

## Suggested direction

- Give each scanner a larger maximum with `scan.Buffer(make([]byte, 0, 64*1024), <max>)`. 1 MB is likely enough, or the bound could follow the expected line length for the number of CPUs.
- Check `scan.Err()` after each loop and return it, wrapped, from the Read* function.
  - Today the recorder ignores those errors (#0071), so returning them is safe now. It becomes visible once #0071 decides how failures are handled.
- Tests: feed `parseCpuStat` (it takes an `io.Reader`) a /proc/stat with an `intr` line above 64 KB followed by `ctxt` and `processes`, and assert that they are parsed. Add a test that an over-limit line returns an error instead of silently truncating.
