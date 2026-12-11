---
title: gzip.Reader opened in NewPerfmongerLogReader is never closed, skipping checksum validation
type: bug
priority: medium
status: resolved
created: 2026-05-29
updated: 2026-12-11
---

## Description

Found by an automated code audit and verified by 3/3 skeptics.

In `core/internal/perfmonger/utils.go` around lines 21-22, when the input is
gzip-compressed, `NewPerfmongerLogReader` creates a `*gzip.Reader` (which
implements `io.Closer`) and returns it as a plain `io.Reader`. Neither
`NewPerfmongerLogReader` nor any caller — `RunDirect` in
`core/cmd/perfmonger-core/player/player.go` (around line 222), nor the summarizer
path — ever calls `Close()` on this reader.

`gzip.Reader.Close()` is required to read and validate the gzip trailer (CRC32
checksum plus uncompressed size). Without it, a silently truncated or corrupted
gzip stream whose data happens to decode without an intermediate error is
processed as if it were valid, producing wrong data with no error. The internal
`bufio.Reader` state held by the gzip reader is also never released.

Why it is a bug: corruption that gzip is specifically designed to detect goes
undetected, and a closer is leaked.

Suggested direction: return the underlying `io.Closer` (or an
`io.ReadCloser`) from `NewPerfmongerLogReader` so callers can `defer Close()` it,
and ensure the player/summarizer fully consume then close the gzip reader so the
trailer checksum is verified.

## Triage

- Complexity: low
- Mechanical fix: yes
- Requires user decision: no
- Affected files: 4 (core/internal/perfmonger/utils.go; core/cmd/perfmonger-core/{player/player.go,summarizer/summarizer.go,plotformatter/plotformatter.go}; optionally a regression test)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11: the code is unchanged, but the ticket's main premise is wrong. In Go's compress/gzip, Reader.Read verifies the CRC32/size trailer when it reaches EOF and returns ErrChecksum; Close() only releases the decompressor. All three callers decode until io.EOF, so a corrupted trailer already surfaces as an error. Only Close hygiene and a regression test remain, best folded into #0018's signature change. Alternatively close as not-a-bug and keep only the Close() call inside #0018.

## Implementation Notes

**Re-triage 2026-12-11: the ticket's premise is inaccurate.**

Verified against the Go stdlib (`$(go env GOROOT)/src/compress/gzip/gunzip.go`):
- `Reader.Read` checks the trailer at EOF and returns `ErrChecksum` if the digest or size mismatches.
- `Reader.Close()` only calls `z.decompressor.Close()`. It validates nothing and does not close the underlying reader. Its doc says the stream must be read to EOF for the checksum to be verified.
- player.go (~241-290), summarizer.go (~104-135) and plotformatter.go (~295-325) wrap the reader in `gob.NewDecoder` and decode until `io.EOF`. Reaching the gzip EOF triggers the trailer check, so corruption already comes back as a non-EOF error, which every call site treats as fatal.

Residual gaps:
1. `Close()` is never called, so the `flate` decompressor state is not released. The impact is negligible for short-lived CLI processes.
2. No test pins the behavior that a gzip file with a bad trailer produces an error.

Recommended plan (fold into #0018):
- `NewPerfmongerLogReader` returns `(io.ReadCloser, error)`: `io.NopCloser` around the `bufio.Reader` for plain input, the `*gzip.Reader` for gzip input.
- `defer r.Close()` at the three call sites.
- Add a test that writes a gzip gob stream, corrupts the trailer (CRC or ISIZE), and asserts that decoding yields an error, not `io.EOF`.
- Alternative: close this ticket as "premise incorrect" and keep only the Close() call inside #0018. Either way the code design is the same.

Do not describe the fix as "enabling checksum validation"; it is already enabled via Read.

## Resolution

Fixed on branch `fix/low-mechanical-tickets`.

- 85dc345 fix(perfmonger): close the gzip log reader at every call site
- 63f0820 test(player): surface a corrupted gzip trailer from runDirect

Changes:
- `NewPerfmongerLogReader` (core/internal/perfmonger/utils.go) now returns `io.ReadCloser`: the `*gzip.Reader` for gzip input, or `io.NopCloser` around the `bufio.Reader` for plain input.
- The player, summarizer and plotformatter call sites `defer Close()` it.
- Its panics are kept on purpose; adding an error return is #0018.
- As noted at triage, the gzip trailer is verified by Read at EOF, not by Close. The doc comment and the commit message say so.

Tests:
- `TestLogReaderIsCloseable`.
- `TestLogReaderValidGzipEndsWithEOF`.
- `TestLogReaderCorruptGzipTrailerIsNotEOF` (crc and isize subtests).
- `TestRunDirectCorruptGzipTrailerReturnsError`, which checks that `gzip.ErrChecksum` surfaces through the player decode path.

Verification on branch `fix/low-mechanical-tickets`: `make -B build`; `go test -race -count=1 ./...` and `go vet ./...` in core/; `go test -cover` and `go vet` in core/internal/perfmonger; `uv run pytest -q` (70 passed, 1 skipped).

Review: no human review (waived by the user on 2026-12-11). Independent review by a Fable subagent: PASS on the fix commits, then PASS on the follow-up commits that addressed its findings.
