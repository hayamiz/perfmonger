---
title: Show log size, growth rate and projected size in record --status
type: feature
priority: low
status: open
created: 2026-12-11
updated: 2026-12-11
---

## Description

Split out from #0078 (candidate C). #0078 adds `record --estimate-size`, a dry run that estimates the log size before a recording starts. A background session started with `record --background` also needs a size report, and its stdout and stderr go to /dev/null (core/cmd/perfmonger/record.go:466-468). The place to report its size is `record --status`.

Today `showStatus` (record.go:246) reads the PID from the session file. It then prints the executable and arguments from `/proc/<pid>/cmdline`, and a start time taken from the mtime of `/proc/<pid>`. It says nothing about the log file.

Add to the `--status` output:

- the output path and its current size;
- the growth rate observed so far (bytes per hour, bytes per day);
- the projected final size at `--timeout`, when the session has one, and the time left.

### Problems to solve

- **The on-disk size of a gzip log lags.** The recorder flushes its bufio buffer into the gzip writer after each sample (`encodeAndFlush`, core/cmd/perfmonger-core/recorder/recorder.go:478). It never flushes the gzip writer itself, so deflate holds up to a block of data that the file size does not show yet. For a young session this understates both the size and the rate.
  - The same buffer is lost on SIGKILL or a crash, so recent samples vanish even though each sample is "flushed".
- **`--status` does not know the session's settings.** The output path, interval and timeout exist only in the child's command line. `launchDaemonChild` (record.go:418) builds that line in a known format, with `-l` already made absolute.
- **The start time is approximate.** The mtime of `/proc/<pid>` is not the process start time. `/proc/<pid>/stat` field 22 (starttime, in clock ticks since boot) is. The rate needs a correct elapsed time.
- **Interval backoff.** With backoff on (#0077), the rate falls over time, so a linear projection from the average rate overestimates. Use the projection function from #0078 with the session's interval and backoff setting.

## Suggested direction

- Make the on-disk size track the data. Have the recorder call `gzip.Writer.Flush()` periodically, e.g. every 10 s of wall time or every N samples, whichever comes first.
  - A sync flush keeps the deflate dictionary, so the cost is a few bytes per flush plus a block boundary.
  - It also bounds how much data a SIGKILL can lose.
  - Do not flush on every sample: per-block Huffman tables would cost a large share of the ~150 B per gzip sample.
- Get the session's output path, interval, timeout and backoff setting. Where they come from is pending #0074 (see Decisions, item 3).
- Compute elapsed time from `/proc/<pid>/stat` starttime and `/proc/uptime`.
- Reuse the #0078 projection function: header + per-sample size, interval, duration, backoff.
- Tests:
  - a recorder test that a gzip log's on-disk size grows at least once per flush period;
  - a test that a gzip file truncated at a sync-flush point still decodes the samples before it;
  - a `--status` test against a fake `/proc` entry or a real short background session;
  - a unit test of the elapsed-time computation from the stat fields.

## Decisions (2026-12-11)

1. **Mechanism for an up-to-date size:** a periodic gzip sync flush in the recorder, as above. A sidecar progress file was not adopted.
2. **Flush period:** 10 s of wall time.
3. **Where the session settings come from:** pending. Decide this together with #0074, which is about to change where the session file lives and how it is trusted. The options are:
   - parse the child's `/proc/<pid>/cmdline` with the `record` flag set;
   - extend the session file to a record (e.g. JSON) that holds the PID, output path, interval, timeout and backoff setting.
   #0074 also considers reading `/proc/<pid>/cmdline` in `killSession` to check that the PID is a perfmonger recorder. Whichever source #0074 adopts there should serve `--status` too.

The gzip flush (items 1 and 2) does not depend on item 3 and can land first. The `--status` output waits for item 3.

## Dependencies

- #0074 must settle the session file's location and format before item 3 is decided.
- #0078 provides the projection function and the measured header and per-sample model. Implement it first, or move the function to a shared place when this ticket lands.
- #0077 decides the backoff flag that the projection must read.
