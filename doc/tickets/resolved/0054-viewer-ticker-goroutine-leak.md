---
title: viewer background ticker goroutine leaks after MainLoop exits
type: bug
priority: medium
status: resolved
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 3/3 skeptics.

In `core/cmd/perfmonger-core/viewer/viewer.go` around lines 25-30, a goroutine
started at line 25 loops forever with no exit condition. When the user quits
(presses `q` or Ctrl-C), `MainLoop()` returns and `defer g.Close()` runs, but this
goroutine keeps running.

Every second the goroutine calls `g.Update(layout)`, which itself spawns another
goroutine that tries to send to `g.userEvents` (capacity 20). Since `MainLoop` is
no longer reading from that channel, after roughly 20 seconds those inner
goroutines accumulate and block indefinitely on the channel send. The outer ticker
goroutine never terminates either, and it keeps the (already-closed) termbox `g`
alive via references.

For a CLI that calls `Run()` once and then exits, process exit masks the leak, but
if `Run()` is ever invoked more than once (tests, a restart loop), goroutines
accumulate without bound.

Why it is a bug: an unbounded goroutine/channel leak that becomes observable under
repeated invocation and keeps closed resources alive.

Suggested direction: give the ticker goroutine a stop channel (or context) that
`MainLoop` closes on exit, so the goroutine returns and stops calling `g.Update`
once the UI is torn down.

## Triage

- Complexity: low
- Mechanical fix: yes
- Requires user decision: no
- Affected files: 1 (core/cmd/perfmonger-core/viewer/viewer.go)
- Fix strategy: in-place
- Notes: Re-triaged 2026-12-11: still valid, and viewer.go has not changed since the single-binary migration. The goroutine at viewer.go:25-30 never exits. gocui v0.4.0 `Gui.Update` spawns a sender on the 20-slot `userEvents` channel, which nobody drains after MainLoop returns. A stop channel, a context and an atomic flag all behave the same from outside, and the repo already uses stop channels (#0014, #0027), so the signalling choice needs no user decision. About 6 lines.

## Implementation Notes

Status (2026-12-11): the ticket still applies. The goroutine is at viewer.go:25-30 and `defer g.Close()` is at viewer.go:19. gocui v0.4.0 `Gui.Update` spawns a goroutine that sends on the 20-slot `userEvents` channel, and nothing reads that channel after MainLoop exits.

Decision: use a stop channel (the previous Option A). This follows the repo precedent (#0014, #0027), and external behavior is identical for a channel, a context or an atomic flag.

Plan (only viewer.go changes):
- Create `done := make(chan struct{})` before starting the goroutine.
- Rewrite the goroutine with `t := time.NewTicker(time.Second); defer t.Stop()` and loop on `select { case <-done: return; case <-t.C: g.Update(layout) }`.
- Register `defer close(done)` after `defer g.Close()`, so it runs first (LIFO) and stops the goroutine before the UI closes. This also covers the `log.Panicln` path.
- Joining the goroutine with a WaitGroup is optional. At most one already-spawned `Update` sender may stay blocked; that is bounded and harmless.

Verification: `go build ./...` and `go vet`. gocui needs a TTY, so a goroutine-count test is optional and manual verification is acceptable.

## Resolution

Fixed on branch `fix/low-mechanical-tickets`.

- ec12ee5 fix(core): stop viewer refresh goroutine when MainLoop returns

Changes (core/cmd/perfmonger-core/viewer/viewer.go):
- The refresh loop is extracted into `runPeriodic(done, interval, tick)` and now uses `time.Ticker`.
- `Run()` registers `defer close(done)` after `defer g.Close()`, so the goroutine is signalled to stop before the UI closes, also on the `log.Panicln` path.
- At most one already in-flight `g.Update` can still happen after close. It only queues an event, so it is harmless.

Tests: `TestRunPeriodicCallsTickAndStops` and `TestRunPeriodicStopsBeforeFirstTick`, which pass under `-race -count=20`. `Run()` itself needs a TTY and was checked by reading the code.

Verification on branch `fix/low-mechanical-tickets`: `make -B build`; `go test -race -count=1 ./...` and `go vet ./...` in core/; `go test -cover` and `go vet` in core/internal/perfmonger; `uv run pytest -q` (70 passed, 1 skipped).

Review: no human review (waived by the user on 2026-12-11). Independent review by a Fable subagent: PASS on the fix commits, then PASS on the follow-up commits that addressed its findings.
