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

Related (minor, same area): the /proc/stat parser uses `bufio.Scanner` with the default 64 KB line limit and does not check `scan.Err()`. A very long `intr` line could stop the scan early and zero the later fields (ctxt, processes) without any error.
