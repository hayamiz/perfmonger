---
title: Estimate the log file size of a record run
type: feature
priority: medium
status: open
created: 2026-12-11
updated: 2026-12-11
---

## Description

Before a long recording, a user cannot tell how large the `.pgr` file will grow. The size per sample depends on the host and the options: the number of CPUs (per-core CPU and cpufreq stats), the IRQ count times the CPU count (interrupt stats), the disks selected with `-d`, the network interfaces, and the `--no-*` switches. It also depends on whether the output is gzipped. The user wants `record` to report an estimate. The spec was decided on 2026-12-11 (see Decisions).

Rough figures from one 16-CPU development host, recording 100 samples at `-i 0.1` with default options:

| Output | Size for 100 samples | Per sample | Per day at `-i 1` |
|---|---|---|---|
| raw (`--no-gzip`) | 122,077 B | ~1.2 KB | ~105 MB |
| gzip (default) | 14,572 B | ~146 B | ~12.6 MB |

So the answer varies by about 8x with gzip alone, and grows linearly with the sampling rate. A guess from the documentation is not a useful substitute.

### Facts the design must account for

- **Gob header.** The first record carries gob type definitions, so the file is `header + per_sample * N`, not `first_record * N`. Measure the steady-state size from the second sample on.
- **The on-disk size of a gzip file lags.** `encodeAndFlush` (core/cmd/perfmonger-core/recorder/recorder.go:478) flushes the bufio buffer into the gzip writer, but never flushes the gzip writer itself. Deflate keeps its own buffer, so watching the output file grow during a few seconds understates the size. Count bytes at a writer placed after the compressor instead.
- **The gzip ratio depends on the run.** A sample of a few seconds compresses differently from a long run. Counters change by more between samples at long intervals than at short ones, and the 32 KB deflate window fills only after a few hundred samples. An estimate from a short gzip sample should say that it is approximate, or calibrate on a few hundred samples compressed in memory.
- **Interval backoff.** While backoff is on, the interval doubles every 1000 samples, so the sample count over a duration is a geometric sum, not `duration / interval`. #0077 makes backoff opt-in. The estimate must follow whichever mode the run uses.
- **Output channels already in use.** On a TTY, `record` prints `[recording to data.pgr]` to stderr (recorder.go:134-136). `--ready-fd` emits one JSON line for embedding callers (#0063). `--background` detaches stdout and stderr to /dev/null (record.go:466-468), so anything a background run prints is lost.

## Candidate designs

A. **Dry run that exits** (adopted). `record --estimate-size` runs the real sampling loop with the user's options. It writes to a counting sink instead of a file, prints the estimate, and exits without creating the log.

B. **Report while recording** (not adopted). After the first N samples, the normal `record` prints an estimate to stderr and keeps running. It adds output to every run, can break scripts that read stderr, and does nothing in `--background` mode.

C. **`record --status` shows growth** (split out to #0079). For a running background session, `--status` prints the current size, the growth rate, and the projected size at `--timeout`.

D. **Static estimate without sampling** (not adopted). Computing the size from the host topology duplicates the gob layout and cannot predict the gzip ratio.

## Decisions (2026-12-11)

1. **Interface:** A. C becomes a separate ticket, #0079.
2. **Flag:** `--estimate-size`, without an argument.
3. **Sampling:** sample at the real `-i` interval for at most 30 s of wall time. The user can stop it early with Ctrl-C. The estimate is then printed from the samples taken so far, with a warning on stderr that its accuracy is lower.
4. **Projection:** the total for `--timeout` when it is given. The per-hour and per-day rates are always printed.
5. **Scope:** `record` only, not `stat`.

## Suggested direction

### Behavior

- On start, print to stderr that sampling runs for up to 30 s and that Ctrl-C stops it early. A silent 30 s wait looks like a hang.
- Sampling window: 30 s, or `--timeout` if that is shorter.
- SIGINT ends sampling; it does not abort the command. Print the estimate, put the accuracy warning on stderr, and exit 0.
  - Also print the warning when the window ends with few samples, as happens with a long `-i` (e.g. `-i 10` gives about 3 samples in 30 s). The implementer picks the threshold, e.g. fewer than 10 samples.
  - The warning names the sample count and the time covered.
- One sample is enough for the raw size.
  - Encode the same record a second time in memory: the second encoding has no gob type definitions, which gives the header size and the per-sample size separately.
  - The gzip ratio from one or two samples is rough. The warning covers it.
  - If SIGINT arrives before the first sample, exit non-zero without an estimate.
- Output on stdout:
  - the measured header and per-sample sizes;
  - the projected total for `--timeout`, when given;
  - per-hour and per-day rates.
  - Show the projection for the output mode the run would use (gzip or raw). Consider also showing the other mode for comparison.
  - Consider `--json`, as `stat` already has one.
- Option handling:
  - The user should be able to append `--estimate-size` to the exact command line they plan to run.
  - Honor every option that affects the record content (`-d`, `-i`, `--no-*`, `--no-gzip`, backoff per #0077).
  - Do not create the `-l` file.
  - Ignore `--start-delay` and `--background`, saying so on stderr. The estimate always runs in the foreground.
  - Reject `--ready-fd` and `--stop-fd`, which belong to the embedding contract (#0063).
- Backoff: when backoff is enabled (#0077), compute the projected sample count as a geometric sum over the doubling steps, capped at the 1 h interval.

### Implementation sketch

- Add a sample-window limit and a pluggable output writer to `RecorderOption`/`RunDirect`.
- Put a byte-counting writer after gzip (or directly after gob when `--no-gzip`), backed by `io.Discard`.
- At the end of sampling, flush and close the gzip writer before reading the count. Deflate holds a buffer, so the count is incomplete before then.
- Keep the projection math in a pure function: header, per-sample size, interval, duration and backoff in; bytes out.

### Tests

- Unit tests of the projection math (fixed interval, backoff, the 1 h cap).
- A test that the counting sink matches the size of a real file written with the same samples, for gzip and raw.
- A test that header and per-sample sizes from the double-encode trick add up to the real size of an N-sample file.
- CLI tests:
  - the estimate mode creates no output file and exits 0;
  - SIGINT during sampling still prints an estimate and the warning;
  - `--ready-fd`/`--stop-fd` are rejected.
