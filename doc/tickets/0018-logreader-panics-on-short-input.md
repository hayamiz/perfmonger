---
title: NewPerfmongerLogReader panics on empty or short input instead of returning an error
type: bug
priority: high
status: open
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 3/3 skeptics.

In `core/internal/perfmonger/utils.go` around lines 13-15, `NewPerfmongerLogReader`
calls `reader.Peek(2)` to sniff a gzip magic header. `bufio.Reader.Peek(2)` returns
an error (`io.EOF` or `io.ErrUnexpectedEOF`) when the underlying stream has fewer
than 2 bytes — for example an empty stdin, a zero-byte file, or a truncated log
file. The code responds with `panic(e)`.

Because `NewPerfmongerLogReader` returns only an `io.Reader` (not an `error`), there
is no clean way for callers to handle this condition. The panic propagates
uncaught all the way up — bypassing the `defer f.Close()` and the normal error
return paths in the `play` and `summary` code — crashing the process with a stack
trace instead of a user-friendly message, and exiting in a way cobra does not
capture as a proper command error.

Why it is a bug: running `perfmonger play`/`summary` on an empty or 1-byte file is
ordinary user input that should produce a clean error, not a process crash.

Suggested direction: change `NewPerfmongerLogReader` to return `(io.Reader, error)`
and propagate the `Peek` error (treating too-short input as an empty/invalid log),
or detect the short-read case and return a sentinel error that callers map to a
clean exit. Update all call sites accordingly.

## Triage

- Complexity: medium
- Mechanical fix: yes
- Requires user decision: no
- Affected files: 4-5 (core/internal/perfmonger/utils.go; core/cmd/perfmonger-core/{player/player.go,summarizer/summarizer.go,plotformatter/plotformatter.go}; a new test next to utils.go)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11: still valid. utils.go:9-24 panics on the Peek(2) error and on the gzip.NewReader error. The summarizer and plotformatter RunDirect already return error and already map an empty log (io.EOF on first decode) to their own convention, so they only need to propagate the new error; that existing convention removes the design choice. The player's RunDirect (player.go:227) has no error return, so its call site depends on #0020. Fix together with #0019 (same signature change) and after or with #0020.

## Implementation Notes

Re-verified 2026-12-11; now mechanical.

- `NewPerfmongerLogReader` (core/internal/perfmonger/utils.go:9-24) panics in two places: the `Peek(2)` error (empty or 1-byte input) and the `gzip.NewReader` error (bad gzip header).
- Call sites: player/player.go:241, summarizer/summarizer.go:104, plotformatter/plotformatter.go:295.

Plan:
1. Change the signature to `func NewPerfmongerLogReader(io.Reader) (io.ReadCloser, error)`. The closer part comes from #0019: return the `*gzip.Reader` for gzip input and `io.NopCloser(bufio.Reader)` otherwise. Do both tickets in one change.
2. On `Peek(2)`, treat `io.EOF` / `io.ErrUnexpectedEOF` as an empty or invalid log and return a wrapped error (or a sentinel such as `ErrEmptyLog`); return other I/O errors wrapped. Return the `gzip.NewReader` error wrapped.
3. Summarizer and plotformatter: return the error. They already handle an empty log (summarizer returns nil; plotformatter returns "empty log file"), so map the empty-input case onto the same behavior.
4. Player: its `RunDirect` returns nothing today. Land #0020 (RunDirect returns error) first or in the same change, then return the error there.
5. `defer r.Close()` at all three call sites after the error check.
6. Tests: a Go unit test for utils.go (empty, 1-byte, bad gzip header, valid plain, valid gzip) and pytest cases checking that `perfmonger play` / `summary` on an empty file exit with a clean error and no Go panic trace.
