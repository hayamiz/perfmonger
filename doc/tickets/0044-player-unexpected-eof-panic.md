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
- Affected files: 3-4 (core/cmd/perfmonger-core/{player/player.go,summarizer/summarizer.go,plotformatter/plotformatter.go}; tests/test_play.py and Go tests)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11: still valid; only line numbers drifted. The player's header, first-record and main-loop decodes (player.go:253-292) compare against io.EOF only and panic otherwise, so a truncated .pgr/.pgr.gz panics with io.ErrUnexpectedEOF. The summarizer and plotformatter have the same io.EOF-only checks (summarizer returns the error; plotformatter panics at :361-363). The repo has no ErrUnexpectedEOF precedent, so whether truncation is a clean end, a warning or a distinct non-zero exit, and whether the same policy applies to all three tools, is a user decision.

## Implementation Notes

Re-verified 2026-12-11; the bug is unchanged by the ~65 commits since the last triage.

Current locations:
- player.go RunDirect: header decodes at :253-258 (cheader) and :265-270 (pheader), first record at :274-278, main loop at :288-292. All compare against `io.EOF` only and otherwise `panic(err)`.
- summarizer.go: `io.EOF` checks at :108, :115, :125 and :152. A non-EOF error is returned (no panic), so a truncated log discards the whole summary even though all complete records could be summarized.
- plotformatter.go: `io.EOF` checks at :304, :311, :320 and :361; the loop at :361-363 panics. See #0049/#0050.
- No `ErrUnexpectedEOF` handling exists anywhere in the repo.
- `NewPerfmongerLogReader` panics on input shorter than 2 bytes or a bad gzip header (#0018). A truncated gzip stream surfaces as `io.ErrUnexpectedEOF` during Decode.
- The player streams output, so records before the truncation point are already written when the error occurs. For the player the fix is only about not panicking, warning, and the exit status.

Options:
- A: treat `io.ErrUnexpectedEOF` like `io.EOF` in all three tools and stop. Silent; scripts cannot detect a partial log.
- A+: as A, plus `warning: truncated log, N records decoded` on stderr. Recommended default; stdout stays pure JSON, consistent with the `# meta:` stderr convention.
- C: as A+, plus a distinct non-zero exit code. Needs #0020 (player RunDirect returns error) and a code value.
- B: distinguish record-boundary from mid-record truncation. gob does not expose this; not worth it.

Suggested plan (pending the decision):
1. Add a helper such as `IsTruncated(err) bool` in core/internal/perfmonger, true for `io.ErrUnexpectedEOF`.
2. Player: in the main loop, if truncated, warn on stderr, break and flush. For header and first-record decodes, return an error (a header-truncated log has no usable data).
3. Summarizer: when truncated in the loop, summarize what was decoded and warn. Keep returning the error for headers or the first record.
4. Plotformatter: replace the panic with the same break and warning, making sure temp files are still finalized (coordinate with #0049/#0050).
5. Tests: truncate a golden .pgr and .pgr.gz from spec/data at an arbitrary offset; assert no panic, the expected record count and the stderr warning (tests/test_play.py and Go unit tests).

Decision points for the user:
1. Clean end, warned partial, or warned partial with a distinct exit code (A, A+ or C)?
2. If C, the exit code value and sequencing with #0020.
3. Apply the same policy to the summarizer and plotformatter (recommended) or the player only?
