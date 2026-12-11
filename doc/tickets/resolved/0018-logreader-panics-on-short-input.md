---
title: NewPerfmongerLogReader panics on empty or short input instead of returning an error
type: bug
priority: high
status: resolved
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

- Complexity: low
- Mechanical fix: yes
- Requires user decision: no
- Affected files: ~8 (core/internal/perfmonger/utils.go and utils_test.go; core/cmd/perfmonger-core/{player/player.go,player/player_test.go,summarizer/summarizer.go,plotformatter/plotformatter.go}; tests/test_play.py, test_summary.py, test_plot.py)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11 on branch fix/low-mechanical-tickets: still valid, reproduced as `panic: EOF` on a 0-byte and 1-byte file for play, summary and plot. The dependency is gone: #0019 made the reader an io.ReadCloser and #0020 made player runDirect return error, so all three callers already return error and only need to propagate the new one. The change is a signature change with three one-line call-site edits plus tests; complexity drops from medium to low since the cross-ticket coupling is resolved. The only judgment call is that 0/1-byte input becomes an error (exit 1) in all three commands, as the ticket asks, rather than the silent exit 0 that play/summary use for a post-reader EOF; this follows the ticket text and does not need a user decision.

## Implementation Notes

Re-verified 2026-12-11 against branch fix/low-mechanical-tickets HEAD. Dependencies #0019 and #0020 are done, so the earlier "land #0020 first" step is gone. Corrected from the earlier notes: the player call site is now player.go:256 (inside `runDirect`, which already returns error), not :241.

Current state (verified by running lib/exec/perfmonger_linux_amd64 on a 0-byte and a 1-byte file): `play`, `summary` and `plot` all die with `panic: EOF` and a goroutine trace from utils.go:19, so the bug is fully live. `play -` is rejected by the CLI earlier ("no such file: -"), so only the file path reaches the reader from the CLI.

Remaining panics in `NewPerfmongerLogReader` (core/internal/perfmonger/utils.go:13-31): `Peek(2)` error at line 19 (empty or 1-byte input), and `gzip.NewReader` error at the gzip branch (e.g. magic bytes 1f 8b with nothing after them).

Call sites (all of them; grep of non-test Go code):
- core/cmd/perfmonger-core/player/player.go:256 (`runDirect`, returns error; `RunDirect` -> play.go:51 returns it to cobra)
- core/cmd/perfmonger-core/summarizer/summarizer.go:104 (`RunDirect`, returns error; CLI summary.go returns it; stat.go:217 uses `RunWithOption`, which panics on any error, but only after the recorder wrote a log, so no change needed here)
- core/cmd/perfmonger-core/plotformatter/plotformatter.go:304 (`runPlotFormat`, returns error; `Run` prints `[ERROR]` and exits 1; plot.go:276 propagates)
- Test-only: core/internal/perfmonger/utils_test.go:47,55,77 and core/cmd/perfmonger-core/player/player_test.go:188 need the two-value form.
- viewer, live, recorder, and stat do not read logs through this function (no other gzip or gob.NewDecoder use in non-test code).

How callers treat an empty log today (after the reader, i.e. a valid gzip of nothing, or a header-less stream): player and summarizer return nil on first-decode io.EOF (silent, exit 0); plotformatter returns "empty log file" (exit 1). The earlier note suggested mapping the new error onto those conventions. That would make a 0-byte file silently succeed in play/summary, which contradicts the ticket's goal of a clean error. Default chosen here: treat 0/1-byte input as an error in all three commands, and leave the existing post-reader EOF conventions alone (out of scope).

Plan (single change, worktree):
1. Signature: `func NewPerfmongerLogReader(source io.Reader) (io.ReadCloser, error)`. On `Peek(2)` returning io.EOF or io.ErrUnexpectedEOF, return a sentinel-wrapped error, e.g. `fmt.Errorf("%w: need at least 2 bytes", ErrEmptyLog)` with `var ErrEmptyLog = errors.New("empty or truncated log file")`; other Peek errors are wrapped with `%w`. Wrap the `gzip.NewReader` error as "open gzip stream: %w".
2. Call sites: `r, err := ss.NewPerfmongerLogReader(f); if err != nil { return ... fmt.Errorf("read %s: %w", path, err) }`, then `defer r.Close()`. Player returns the error from `runDirect`, summarizer from `RunDirect`, plotformatter returns `nil, err`.
3. CLI output and exit code for 0/1-byte input: cobra prints `Error: ...` to stderr and main exits 1 (main.go:88-89); plot prints `[ERROR] ...` and exits 1 via its own path. No usage dump should be printed for a runtime error (see the SilenceUsage handling done in #0028 for live; check that play/summary/plot set it, otherwise the usage text will follow the error, which is cosmetic).
4. Update the four test call sites to the two-value form.
5. Tests: Go unit tests in utils_test.go for empty, 1-byte, magic-only `1f 8b` (gzip header error), valid plain, valid gzip, asserting `errors.Is(err, ErrEmptyLog)` for the first two and no panic; a player_test case that `runDirect` on a 0-byte file returns an error; pytest cases in tests/test_play.py, tests/test_summary.py and tests/test_plot.py for an empty and a 1-byte file using the existing `_assert_clean_failure` helper pattern (non-zero exit, no "panic:" or "goroutine" in stderr).

## Resolution

Fixed on branch `fix/low-mechanical-tickets`.

- fc11fb4 fix(logreader): return errors for short or bad-gzip input and silence usage on runtime errors
- a3fcf24 test(plot,summary): require gnuplot for formatter failures, keep usage on flag errors, drop template leftovers
- e5388fa test(logreader): assert the ErrEmptyLog and gzip error chains survive wrapping

Changes:
- `NewPerfmongerLogReader` (core/internal/perfmonger/utils.go) now returns `(io.ReadCloser, error)`.
  - 0- and 1-byte input returns an error wrapping the new exported `ErrEmptyLog`.
  - A bad gzip header returns `open gzip stream: %w`.
  - Other Peek errors are wrapped.
- All callers (player, summarizer, plotformatter) and test call sites propagate the error.
- `play`, `summary` and `plot` on a 0- or 1-byte file now exit 1 with `Error: ...` instead of `panic: EOF` (exit 2).
- Scope addition (decided during triage): `play`, `summary` and `plot` set `cmd.SilenceUsage = true` at the start of RunE, as `live` does. Runtime errors no longer print cobra's usage text. Flag errors, argument errors (missing or nonexistent file) and bad flag values (validated in PreRunE, see #0070) still print usage.

Tests:
- Go: `TestNewPerfmongerLogReaderShortInput`, `TestNewPerfmongerLogReaderBadGzipHeader` (asserts `errors.Is(err, io.ErrUnexpectedEOF)`), `TestNewPerfmongerLogReaderValidPlain`, `TestRunDirectShortLogReturnsError` (player), `TestRunDirectEmptyLogWrapsErrEmptyLog` (summarizer) and `TestRunPlotFormatEmptyLogWrapsErrEmptyLog`.
- pytest: `test_{play,summary,plot}_short_file_fails_cleanly[empty|one-byte]` (the plot cases are `@requires_gnuplot` and assert the error text), `test_play_runtime_error_omits_usage`, `test_play_flag_error_prints_usage`, and `test_{summary,plot}_{unknown_flag,nonexistent_file}_prints_usage`.
- Mutation-checked: reverting the Peek error to a panic, turning any `%w` into `%v`, and dropping any SilenceUsage line each fail a test.

Unchanged on purpose:
- An empty gzip stream still plays and summarizes to nothing (exit 0); plot says "empty log file" (exit 1).
- The player's message says `read log:` without the path, while the others say `read <path>:`.

Verification on branch `fix/low-mechanical-tickets`: `make build` (it now always rebuilds, #0073); `go test -race -count=1 ./...` and `go vet ./...` in core/; `go test -cover` and `go vet` in core/internal/perfmonger; `uv run pytest -q` (87 passed, 1 skipped).

Review: no human review (waived by the user on 2026-12-11). Independent review by a Fable subagent: PASS for the #0018/#0049/#0070 group, with should-fix items (untested plotformatter error paths, bad --disk-only values no longer printing usage, plot pytests passing vacuously without gnuplot), all addressed; the follow-up commits were then re-reviewed: PASS, with nits only (the two defense-in-depth PID guards are not pinned by tests on their own, the unused `makeMemDatTmpFile` does not use the new `createTmpFile` seam, and `plot --disk-only '('` printing usage is checked by hand but has no pytest).
