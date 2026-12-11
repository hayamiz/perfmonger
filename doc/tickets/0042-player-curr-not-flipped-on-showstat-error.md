---
title: player does not flip curr on showStat error, using wrong prev_rec for all later records
type: bug
priority: high
status: open
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 3/3 skeptics.

In `core/cmd/perfmonger-core/player/player.go` around lines 271-292, the decode
loop uses a two-element ping-pong buffer indexed by `curr`, with
`cur_rec = &records[curr]` and `prev_rec = &records[curr^1]`, flipping `curr ^= 1`
at the end of each iteration (line 292).

When `showStat` returns an error (lines 271-276), the code calls `printer.Reset()`
and `continue`, which **skips** the `curr ^= 1` flip. On the next decode iteration,
`cur_rec` points to the same slot that just failed (overwriting it), and `prev_rec`
points to the record from two steps back instead of the immediately preceding one.

Every subsequent delta calculation (CPU%, disk IOPS, net throughput) is then
computed against stale data from two intervals ago, silently producing wrong output
for all records after any `showStat` error.

Why it is a bug: a single transient `showStat` error corrupts every subsequent
record's deltas without any indication.

Suggested direction: flip `curr` before the `continue` (so the buffer stays
consistent), or restructure the loop so the index advances regardless of whether
`showStat` succeeded. Add a test that injects a `showStat` error mid-stream and
verifies later deltas reference the correct previous record.

## Triage

- Complexity: low
- Mechanical fix: no
- Requires user decision: yes
- Affected files: 0 to 2 (core/cmd/perfmonger-core/player/player.go comment, player_test.go regression test)
- Fix strategy: in-place
- Notes: Re-triaged 2026-12-11 on branch fix/low-mechanical-tickets: the premise is wrong again with the current code. The error branch (player.go:312-316) skips the flip at :337, but prev_rec = records[curr^1] remains the last successfully emitted record, so later deltas are correct (over a longer interval) and nothing is corrupted. #0020 and #0043 did not alter this logic. Recommend closing as not-a-bug (optionally adding a pinning test and comment); changing the re-baseline behavior for persistent format-change errors would be a separate enhancement needing a user decision.

## Implementation Notes

Re-verified 2026-12-11 against HEAD on branch fix/low-mechanical-tickets (after #0020 and #0043). **The ticket's premise is refuted again.** The earlier notes stand, with the line numbers updated.

**Current loop** (core/cmd/perfmonger-core/player/player.go): the first record is decoded into `records[0]` and copied to `init_rec` (:296), then `curr ^= 1` (:297). Each iteration sets `prev_rec = &records[curr^1]` and `cur_rec = &records[curr]` (:301-302), decodes into `cur_rec` (:304), and calls `showStat` (:311). The error branch (:312-316) resets the printer, prints "skip by err" to stderr and `continue`s without the flip; the flip is at :337.

**Why nothing is corrupted.** On a showStat error the next iteration decodes into the same slot, overwriting the failed record, and `prev_rec` is still `records[curr^1]`, which is the last successfully emitted record (the failed one never became a baseline). The claim "prev_rec points two steps back" is wrong: that slot is exactly one record before the failed one, i.e. the last good one. Rates divide by real timestamp differences, so the next delta is correct over a longer interval; one output line is missing. #0020 and #0043 changed error returns and the elapsed_time baseline (`init_rec` is now a per-call local) but did not change the ping-pong logic, so this conclusion is unchanged. No scratch experiment was run; the loop is short and the reasoning follows directly from the code.

**Recommendation: close as not-a-bug** (or resolve with a small test/comment). If the user wants a behavior change, that is a separate enhancement, below.

**Optional follow-up (new ticket, not this one).** The no-flip behavior has one real weakness: errors from a persistent format change ("Intr stat format changed", usage.go) never re-baseline, so every later record fails against the old baseline and the rest of the log is skipped. Options:
- A. Flip before `continue` (re-baseline on the failed record): recovers from permanent changes, but one bad-timestamp record becomes the next baseline and fails again as prev.
- B. Keep current behavior; add a comment and a test that pins the last-good-baseline semantics.
- C. Flip only for format-change errors (needs typed or sentinel errors from core/internal/perfmonger/usage.go).

**Test, if kept as regression guard.** Build a synthetic .pgr with records r1, r2 (bad: backwards timestamp), r3, r4 using `RunDirect` on a temp file, capture stdout, and assert that r3's delta is computed against r1 (interval t3-t1). Add a one-line comment at the `continue` explaining that skipping the flip intentionally keeps the last good record as baseline.
