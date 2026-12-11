---
title: Truncated gob/gzip stream causes player to panic instead of exiting gracefully
type: bug
priority: medium
status: open
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 3/3 skeptics.

In `core/cmd/perfmonger-core/player/player.go` around lines 235-253 (header decode)
and lines 267-268 (main decode loop), decoding via `gob.Decode` of a `.pgr` /
`.pgr.gz` file that was truncated mid-record returns `io.ErrUnexpectedEOF`, not
`io.EOF`. The code checks only `if err == io.EOF` for clean termination and falls
through to `panic(err)` for any other error, including `io.ErrUnexpectedEOF`.

Truncated-but-partially-valid logs are a common real-world condition (the recorder
was killed mid-write, or the disk filled). Such a file crashes the player with an
unhandled panic instead of emitting the valid records that were fully written
before the truncation and then exiting cleanly.

Why it is a bug: ordinary partially-written input crashes the tool rather than
degrading gracefully.

Suggested direction: treat `io.ErrUnexpectedEOF` (and ideally any decode error at a
record boundary) as end-of-stream — emit the records decoded so far, optionally
warn on stderr, and return a clean (possibly non-zero) status rather than
panicking.

## Triage

- Complexity: medium
- Mechanical fix: no
- Requires user decision: yes
- Affected files: 4-6 (core/cmd/perfmonger-core/{player/player.go,summarizer/summarizer.go,plotformatter/plotformatter.go}, their *_test.go, tests/test_play.py, tests/test_summary.py/test_plot.py)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11 on branch fix/low-mechanical-tickets: the player panic is already gone (#0020 made RunDirect return errors); the plotformatter panic remains. What is left is the policy decision: a truncated final record currently makes play exit 1 (after streaming the complete records) and summary exit 1 with no output, while plot still panics. Clean end vs warned partial vs distinct error is a user decision, and the same policy should cover all three tools.

## Implementation Notes

Re-verified 2026-12-11 on branch fix/low-mechanical-tickets. Corrected: the earlier note that the player panics is stale, #0020 fixed it. The ticket title and Description (panic in the player) are now only accurate for plotformatter.

Observed with lib/exec/perfmonger_linux_amd64 on truncated copies of spec/data/busy100.pgr (2839 bytes, 3 JSON records when played in full):
- play, cut at 2829 and 2838 bytes (mid last record): stdout has 2 records (all complete ones before the cut), stderr `Error: decode record: unexpected EOF` plus the cobra usage text, exit 1. No panic.
- play, cut at 1419 bytes (inside the first record): stdout empty, `Error: decode first record: unexpected EOF`, exit 1.
- play on a truncated .pgr.gz: `decode record: unexpected EOF`, exit 1 (gzip buffering means few or no records were emitted for a small cut).
- summary, same cuts: exit 1, `Error: unexpected EOF`, no summary output, so the complete records are discarded.
- plot, cut at 2829: still `panic: unexpected EOF` with a Go stack trace (plotformatter.go:374), exit 2.
- Existing tests pin the current error behavior: player_test.go `TestRunDirectTruncatedFileReturnsError` (expects errors.Is(err, io.ErrUnexpectedEOF), file cut at half) and the pytest `test_play_truncated_file_fails_cleanly` (non-zero exit, no panic). A policy change must update these.
- The ErrUnexpectedEOF-vs-EOF checks are at player.go:270,282,291,305 (decodes at :269-308), summarizer.go:109,116,126,153, plotformatter.go:314,321,330,371 (panic at :374). Line numbers verified against HEAD.
- Side note: runtime errors still print the cobra usage text (play, summary); #0028 only fixed this for live.

Options (policy):
- Keep (E): the current behavior is a defensible answer for play (records streamed, error reported, exit 1). Then the remaining work is only summary (optionally summarize the decoded records) and the plotformatter panic -> returned error. Smallest change.
- A: treat io.ErrUnexpectedEOF in the record loop as end of log (exit 0, silent). Scripts cannot detect a partial log.
- A+ (previously recommended): as A, plus `warning: truncated log` on stderr, exit 0. stdout stays pure JSON, consistent with the `# meta:` stderr convention.
- C: records are emitted, a warning is printed, and a distinct non-zero exit code is used. Distinct exit codes have no precedent in the CLI (cobra returns 1), so the value must be chosen. #0020 is already done, so there is no sequencing dependency any more.
- B (record-boundary vs mid-record distinction) is not feasible with gob, skip.

Whatever is chosen, header and first-record truncation stays an error (no usable data).

Suggested plan once the policy is set:
1. Helper in core/internal/perfmonger, e.g. `IsTruncated(err) bool` = errors.Is(err, io.ErrUnexpectedEOF).
2. Player: handle it in the main loop only (break, warn/exit per policy); keep header/first-record errors.
3. Summarizer: in the loop, on truncation summarize the decoded records and warn.
4. Plotformatter: replace the panic at :374 with the same handling, or at least return an error; make sure the temp files are still flushed (see #0049/#0050).
5. Tests: update TestRunDirectTruncatedFileReturnsError and test_play_truncated_file_fails_cleanly; add tests for truncated .pgr and .pgr.gz for play, summary and plot (record count, stderr text, exit code).

Decision points for the user:
1. Keep exit 1 with an error (E), clean exit 0 silent (A), exit 0 with a stderr warning (A+), or a warning with a distinct exit code (C)?
2. If C, which exit code?
3. Apply the same policy to summary and plot (recommended)? At minimum plot's panic should become an error.
