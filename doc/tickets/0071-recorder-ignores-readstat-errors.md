---
title: Recorder ignores errors from every Read*Stat call in the sampling loop
type: bug
priority: medium
status: open
created: 2026-12-11
updated: 2026-12-11
---

## Description

Found during the Fable review of branch `fix/low-mechanical-tickets` (2026-12-11, while reviewing #0038). This bug predates that branch; the branch did not introduce it.

In the recorder sampling loop, `core/cmd/perfmonger-core/recorder/recorder.go:815-827` calls `ss.ReadCpuStat`, `ss.ReadInterruptStat`, `ss.ReadDiskStats`, `ss.ReadNetStat` and `ss.ReadMemStat` and discards every returned error. The sample is then encoded and written as if it were complete.

Since #0038, `parseCpuStat` returns an error on a malformed /proc/stat line instead of panicking. #0041 and #0056 did the same for net and disk parsing. A parse failure part-way through therefore leaves the remaining fields of that record at zero, for example cpu1, ctxt and processes after a bad cpu0 line. The reviewer showed that such a record produces negative or huge spikes when the player computes deltas against its neighbours.

Why it is a bug: partial samples are recorded silently, and downstream tools report them as real values.

Decision needed: what the recorder should do when a Read*Stat call fails.
- (a) Drop the whole sample and warn on stderr, possibly rate-limited.
- (b) Record the sample but mark the failed section as missing, for example a nil section, which consumers already treat as absent.
- (c) Abort the recording with a `CollectionError`.
- Whichever option is chosen, add a test that injects a failing reader and checks the chosen behavior.

Related (minor, same area; split out as #0076 on 2026-12-11): the /proc/stat parser uses `bufio.Scanner` with the default 64 KB line limit and does not check `scan.Err()`. A very long `intr` line could stop the scan early and zero the later fields (ctxt, processes) without any error.

## Triage

- Complexity: medium
- Mechanical fix: no
- Requires user decision: yes
- Affected files: 3-4 (core/cmd/perfmonger-core/recorder/recorder.go, core/internal/perfmonger/perfmonger_linux.go, recorder_test.go; plus player.go/plotformatter.go/summarizer.go if option (b) is chosen)
- Fix strategy: worktree
- Notes: Triaged 2026-12-11: The bug is valid on current HEAD (recorder.go:815-827 still discards all five errors, and the branch did not touch it). The three options give meaningfully different behavior (data loss vs. a format/consumer contract change vs. aborting long recordings), so the choice is a user decision. Recommendation is (a), drop the sample and warn, with a rate-limited warning and an abort only for a persistent failure. Option (b) looks cheap but is not safe with today's consumers (see Implementation Notes). The bufio.Scanner sub-issue is a separate, mechanical change and should be split out.

## Implementation Notes

### Facts established (verified against HEAD)

**Which Read*Stat calls can fail** (`core/internal/perfmonger/perfmonger_linux.go`)
- `ReadCpuStat` (l.121): open error, or any `parseCpuStat` error (malformed cpu / cpuN / ctxt / processes line). Sections `Cpu` and `Proc` are reused and `Clear()`ed, so a mid-parse failure leaves them partially filled (cpu0 filled, cpu1.., ctxt, processes zero).
- `ReadInterruptStat` (l.296): `/proc/interrupts` open failure **panics** (not an error return), empty file or bad entry returns an error. `record.Interrupt` is assigned only on success.
- `ReadDiskStats` (l.333): `/proc/diskstats` open failure **panics**; `parseDiskStats` can return a Sscanf error after `Disk.Clear()` and some entries were appended, so `Disk` is partial.
- `ReadNetStat` (l.409) and `ReadMemStat` (l.473): open error or Sscanf error. `record.Net` / `record.Mem` are only assigned on success.
- Important consequence not mentioned in the ticket: the recorder creates **one** `record := ss.NewStatRecord()` before the loop and reuses it for every sample. When `ReadNetStat`/`ReadMemStat`/`ReadInterruptStat` fail, the section keeps the **previous sample's pointer**, so the current code writes a stale duplicate (zero delta), not a zero section. For Cpu/Proc/Disk the section is partially overwritten. Either way the record is silently wrong.
- The recorder never aborts mid-loop today. `CollectionError` (recorder.go:297) is used for encode/flush/fsync/close failures and the ready-event write (l.766, 771, 846, 903-929); `cmd/perfmonger/record.go:346` maps it to exit code 2. There is no existing path that wraps a sampling error.

**How consumers treat a missing section**
- `StatRecord` sections are all pointers (`stat.go:147-160`), so nil is representable and gob omits nil pointers. `CpuFreq` already uses this convention.
- player (`player.go:124-155`) skips a section only when `cur_rec.X == nil`. It does **not** check `prev_rec.X`: if the previous record lacks Interrupt/Disk/Net, `GetInterruptUsage/GetDiskUsage1/GetNetUsage` is called with a nil prev and would dereference nil (Disk/Net/Interrupt usage code reads `d1.Entries`). `GetCpuUsage` also dereferences `c1`. `showMemStat` is safe (`GetMemUsage(nil)` returns an error, but that error aborts the whole play).
- summarizer (`summarizer.go:177-198`) compares only first and last record, with nil guards on both. Mem is not summarized. A nil in a middle record is invisible to it, but a partial/stale one is not.
- plotformatter (`plotformatter.go:335`) rejects a log whose **first** record has no Cpu; in the loop it calls `GetDiskUsage1(prev.Disk, cur.Disk)` and the CPU usage function with no nil checks, so a nil Cpu/Disk in any record panics. `printMemUsage` handles nil Mem only for the header row.
- viewer/live: no code in `viewer/` reads `StatRecord` sections directly, so no direct impact found.
- **gob trap for option (b):** player and summarizer decode into a reused two-slot array of records. gob does not reset fields that are absent from the stream, so a nil section written by the recorder decodes as the **stale pointer from two records earlier** (verified with a scratch program: after a record with `Y` omitted, `Y` was still non-nil with the old value). Consumers would need to zero the slot before each `Decode`, otherwise (b) still yields wrong numbers.

**Fixed interval vs dropped samples**
- The schedule is `next_time += Interval` after the sample (recorder.go:868, 887), independent of whether the sample succeeded, so dropping a sample just means `continue` to the wait step without encoding; the next sample still lands on the grid. All consumers compute rates from `Time` deltas (`t2.Sub(t1)`), so a gap yields a correct, wider-interval rate, not a spike.
- Edge cases: the first sample is the baseline and the ready event is emitted after it is flushed (l.838-849). If it is dropped, the ready event must wait for the first good sample (it already fires 'once, after the first flush' if the check is placed after the drop `continue`). The final sample at shutdown (`!running`) should be retried or skipped without hanging. `backoff_counter` should probably not advance on a dropped sample.
- A dropped sample after which one section recovers is fine for summarizer/player, but plotformatter/player show a longer step, which is the correct behavior.

### Options

**(a) Drop the whole sample, warn on stderr (recommended)**
- Change: in recorder.go collect the five errors (and `cpuFreqReader.Read` is already best-effort; leave it), `continue` to the wait step on any error, log `perfmonger: skipping sample: <err>` to stderr rate-limited (e.g. first occurrence plus every N-th or once per minute with a suppressed count). Add a consecutive-failure limit (e.g. abort with `CollectionError` after N consecutive failed samples, or after a failure on the very first sample) so a permanently broken source does not produce an empty file with exit 0. Optionally convert the `panic(err)` in `ReadInterruptStat`/`ReadDiskStats` into returned errors (small, mechanical, same file).
- Pros: no format change, no consumer change, every record on disk is internally consistent, rates stay correct because they use `Time`. Smallest blast radius.
- Cons: one failing optional section (e.g. a malformed `/proc/net/dev` line from a container quirk) drops all other metrics for that tick; a permanent failure of one section silently degrades the whole recording unless the consecutive-failure abort is added.

**(b) Record the sample with the failed section nil**
- Representable (pointer sections, gob omits nil), and best preserves the other metrics. But it requires: recorder to explicitly set the section to nil on error (otherwise the stale pointer is encoded, see above); player to guard `prev_rec.X` and to zero decode slots; plotformatter to guard Cpu/Disk nil in the loop; summarizer to zero its slots; docs of the new 'sections may be missing mid-file' contract; and tests for each consumer. Also plotformatter/player would see gaps per section with different timestamps.
- Pros: maximal data retention. Cons: touches 4+ files and every consumer, changes the implicit file-format contract (records are currently all-or-section-disabled-by-flag), and has the gob stale-field hazard. Larger risk of regressions for a rare error path.

**(c) Abort with `CollectionError`**
- Change: return `&CollectionError{Err: err}` from the loop (after flushing what was written, as the existing write-failure path does). Exit code 2 via record.go:346 already works.
- Pros: simplest, never writes bad data, consistent with the existing 'failure after start' contract. Cons: a transient or cosmetic parse error kills hours of recording (and in `--background`/`live` use kills the session); this is probably too harsh for a monitoring tool. Reasonable only as the escape hatch of (a).

### Recommendation
(a) with a rate-limited warning and an abort (`CollectionError`) after a bounded number of consecutive failed samples (suggest 10, or fewer for a first-sample failure). Keep (b) as a possible follow-up if per-section degradation proves valuable, since it needs a consumer-wide change.

### Plan for (a)
1. recorder.go: gather errors from the five Read calls into one `firstErr` for the tick; on error, increment a consecutive-failure counter, warn (rate-limited) to `os.Stderr` (or an injected writer), and skip encode/ready/backoff for this tick but still run the wait/`next_time` logic; reset the counter on success; abort with `CollectionError` when the counter hits the limit.
2. Testability: the loop calls `ss.Read*` package functions directly, so a failing reader cannot be injected. Introduce a small seam, e.g. a `sampleFn func(*ss.StatRecord) error` field/variable in the recorder (default wraps the five calls) so a test can return an error on chosen ticks. This seam is the one design addition; keep it unexported.
3. Tests (recorder_test.go): (i) a failing tick is not encoded (decode the .pgr, count records, all sections consistent); (ii) a transient failure produces a warning and recording continues; (iii) N consecutive failures return `*CollectionError`; (iv) first-sample failure delays the ready event rather than emitting it for a bad baseline.
3b. Optional: change `panic` to `return err` in `ReadInterruptStat` (l.303) and `ReadDiskStats` (l.341) and add parser/Read tests in `perfmonger_linux_test.go`.
4. Verification per `doc/tickets/CLAUDE.md`.

### Decision points for the user
1. Choose (a), (b) or (c) (recommended: (a)).
2. If (a): the consecutive-failure limit before aborting (or never abort), and warning rate (every failure vs. rate-limited).
3. Whether to also remove the `panic` on open failure in ReadInterruptStat/ReadDiskStats in this ticket (recommended yes, same area).

### bufio.Scanner sub-issue
- Valid: `parseCpuStat` (l.148), and also the interrupts, diskstats, net and meminfo readers, use `bufio.NewScanner` with the default 64 KB token limit and none checks `scan.Err()` (`grep Scanner` shows l.34, 148, 308, 354, 426, 485). On `bufio.ErrTooLong` `Scan()` returns false and the loop silently ends, leaving later fields zero. `/proc/stat` `intr` lines can approach this on large many-IRQ machines, though 64 KB is rarely reached in practice.
- It is mechanical on its own: add `scan.Buffer(make([]byte, 0, 64*1024), 1<<20)` (or similar) and `return scan.Err()` after each loop; unit test with a >64 KB `intr` line fed to `parseCpuStat` asserting the later `ctxt`/`processes` values are parsed. It needs no user decision, is independent of options (a)/(b)/(c) (it just turns a silent truncation into an error, which (a) then handles), and touches one file plus its test. Recommend splitting it into its own ticket (low complexity, mechanical, in-place or small worktree) and removing it from this ticket's scope.
