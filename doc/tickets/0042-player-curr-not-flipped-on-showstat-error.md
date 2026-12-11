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

- Complexity: medium
- Mechanical fix: no
- Requires user decision: yes
- Affected files: 2 (core/cmd/perfmonger-core/player/player.go, player_test.go)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11: the code site remains (error branch player.go:295-299 `continue`s before the flip at :315), but the ticket's premise is wrong. Without the flip the next decode overwrites the failed slot, so prev_rec is still the last successfully emitted record, not one from two intervals back; deltas use real timestamps, so they are correct over a longer interval. Flipping would make the failed record the next baseline, which helps after a permanent format change but hurts after a single bad record. Which errors should re-baseline is a behavior choice; consider retitling the ticket.

## Implementation Notes

Re-verified 2026-12-11. Decode loop at player.go:284-316; the error branch is at :295-299; the flip is at :315. The earlier claim that "prev_rec points two intervals back" is incorrect.

**Actual behavior today.** With `curr = c`, `prev_rec = &records[c^1]` (the last good record) and `cur_rec = &records[c]`. On a showStat error the loop `continue`s without flipping, the next iteration decodes into slot `c` again (overwriting the failed record), and `prev_rec` is still the last good one. So:
- The failed record is dropped from output (current behavior, not in question).
- The next record's deltas are computed against the last good record. Rates divide by real timestamp differences, so they are correct over a longer interval. One output line is missing.
- Nothing is corrupted.

**Which conditions make showStat return an error** (from core/internal/perfmonger/usage.go; they are per-pair, and some are persistent):
- CPU: "uptime difference is negative" (usage.go:159). Recurs only if the counter went backwards.
- Interrupt: "Intr stat format changed" (usage.go:246/252) and "No interrupt stat entries" (:220). Persistent: if the IRQ set changes mid-recording, every later record fails against the old baseline.
- Disk: "negative interval" (:378) and "no DiskEntry" (:382).
- Net: "no entries" (:476) and "Non-positive interval" (:483).
- Mem: nil check only (:583); showMemStat is already guarded.
- Consequence: under the flip semantics a single bad record (for example a clock step) fails twice, once as cur and once as prev. Under the current no-flip semantics a permanent change (IRQ set, disk list) fails for the rest of the log, because the baseline never advances.

**Options**
- A. Flip before `continue`: re-baseline on the failed record. Recovers from permanent format changes after one dropped record, but a single bad-timestamp record becomes the next baseline and can produce a bogus or failing delta.
- B. Keep the current behavior, add a test and a comment. Robust against one bad record, but a permanent mismatch makes the rest of the log unplayable, with only "skip by err" per record.
- C. Hybrid: flip only for format-change errors, or retry with the failed record as baseline once the old baseline also fails. Needs typed or sentinel errors from usage.go.
- D. Circular buffer: unnecessary.

**Coupling.** #0020 (does the run report failure?) and #0044 (unexpected-EOF panic) touch the same loop. Decide #0020 first or together. #0043 (package-level init_rec) is orthogonal but lives in the same function.

**Test plan.** player_test.go has no loop-level test. Build a synthetic .pgr with records r1, r2 (bad: backwards timestamp or IRQ format change), r3, r4 and assert which record each emitted delta is computed against. This needs a seam (extract the loop body, or drive RunWithOption on a temp file and capture stdout).

**Decision points for the user**
1. Should a failed record become the baseline for the next one (flip), or should the last good record stay the baseline (current)?
2. Should persistent errors ("format changed") re-baseline?
3. Should the tool exit non-zero or report a count of skipped records (#0020), or keep skipping with a stderr note?
Recommendation: keep the last-good baseline for timestamp and counter errors, re-baseline on "format changed" (Option C), and retitle the ticket to describe the real behavior.
