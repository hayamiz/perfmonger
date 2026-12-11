---
title: play ignores --disk-only (the regex is never compiled on the cobra path)
type: bug
priority: medium
status: resolved
created: 2026-12-11
updated: 2026-12-11
---

## Description

Found during the Fable review of branch `fix/low-mechanical-tickets` (2026-12-11, while reviewing #0020). This bug predates that branch; the branch did not introduce it.

`core/cmd/perfmonger/play.go:78` binds `--disk-only` to `PlayerOpt.DiskOnly`, but nothing compiles it into `PlayerOpt.DiskOnlyRegex`, which is what the player actually filters on (`player.go:63`). Only the legacy `player.parseArgs` path compiles it (player.go:174-178), and the cobra command never calls it. So the flag has no effect:

```
$ perfmonger play --disk-only '(' spec/data/busy100.pgr            # invalid regex
exit 0, all devices printed
$ perfmonger play --disk-only 'nomatch_zzz' spec/data/busy100.pgr  # filter that matches nothing
exit 0, disk devices still sda, sda1, sda2
```

By contrast, `plot` compiles the regex in its cobra command (plot.go:90-94), and `summary --disk-only '('` exits 1.

Why it is a bug: a documented filter silently does nothing, and invalid input is accepted.

Suggested direction: compile `DiskOnly` into `DiskOnlyRegex` in `play.go`, for example in PreRunE, the same way plot.go does, and return an error for an invalid regex. Add pytest cases to tests/test_play.py: an invalid regex exits non-zero, and a filter that matches nothing yields no per-device disk entries.

## Triage

- Complexity: low
- Mechanical fix: yes
- Requires user decision: no
- Affected files: 3 (core/cmd/perfmonger-core/player/player.go, tests/test_play.py, optionally core/cmd/perfmonger-core/player/player_test.go)
- Fix strategy: in-place
- Notes: Triaged 2026-12-11: Bug confirmed against HEAD. The lib/exec binary prints all devices (sda, sda1, sda2) for `play --disk-only nomatch` and accepts `(` with exit 0, while `summary --disk-only '('` and `plot --disk-only '('` both exit 1 with an 'Error: ...' line. The cobra path never fills PlayerOption.DiskOnlyRegex (play.go:78 binds only the string). The fix is a ~6-line regex compile that mirrors the existing legacy parseArgs code; live and stat do not expose --disk-only, so no sibling instances exist.

## Implementation Notes

Conventions found at HEAD:
- `plot` compiles the regex in the cobra layer (`plot.go` validateOptions, lines 91-97), error `invalid disk-only regex: %v`.
- `summary` compiles it in the core package's `RunDirect` (`summarizer.go:89-96`) when `DiskOnlyRegex == nil`, returning the raw regexp error; cobra prints `Error: ...` and exits 1.
- Legacy `player.parseArgs` (`player.go:174-179`) compiles with `invalid --disk-only regex %q: %w`.
- `live` and `stat` have no `--disk-only` flag (grep of core/cmd shows only play, plot, summary). The `plotformatter` core also compiles its own regex. So only `play` is broken.

Recommended fix (follows summary's convention, so every caller of the core API is covered, and reuses the existing player wording):
1. In `core/cmd/perfmonger-core/player/player.go`, at the top of `runDirect` (line ~242, before opening the log file), add: if `option.DiskOnlyRegex == nil && option.DiskOnly != ""`, `regexp.Compile(option.DiskOnly)`; on error return `fmt.Errorf("invalid --disk-only regex %q: %w", option.DiskOnly, err)`; otherwise set `option.DiskOnlyRegex`. Optionally factor this into a small helper shared with `parseArgs` (lines 174-179) to avoid duplicating the message. Keep nil for the empty string (the player passes the regex straight to `GetDiskUsage1`, nil means no filter; do not compile an empty pattern).
2. `play.go` needs no change (alternatively compile in `validateAndSetLogfile`/PreRunE like plot, but that leaves other `RunDirect` callers unfixed; the core-side compile is preferred). Exit code is 1 via cobra's `Error:` path, same as summary/plot.
3. Tests. Add to `tests/test_play.py` (currently no `--disk-only` test; it has `_assert_clean_failure`): (a) `play --disk-only '(' busy100.pgr` exits non-zero without panic and prints nothing to stdout; (b) `play --disk-only '^sda1$' busy100.pgr` yields `disk.devices == ["sda1"]` in every record; (c) `play --disk-only nomatch_zzz` yields no sda* entries in `disk.devices` (verify the exact empty-device shape, e.g. `[]` vs missing key, by running the fixed binary before asserting). Add a Go unit test in `player` package calling `runDirect` with an invalid `DiskOnly` and a bytes.Buffer, asserting the error, and one with a matching regex asserting filtered output (player tests already inject the writer via `runDirect`).
4. Verify with the commands in doc/tickets/CLAUDE.md.

No open design questions: the exit code and message wording follow existing conventions.

## Resolution

Fixed on branch `fix/low-mechanical-tickets`.

- 6f95f5b fix(player): compile --disk-only in runDirect
- f00f0a7 fix(play,summary): validate --disk-only in PreRunE so usage is printed

Changes:
- `player.runDirect` compiles `DiskOnly` into `DiskOnlyRegex` when the regex is nil and the string is not empty. The error reads `invalid --disk-only regex %q: %w`. This covers API callers, following summary's convention.
- `play` and `summary` also validate the regex in PreRunE, as `plot` does, so a bad value is treated as a flag error and prints usage. This is needed because #0018 silences usage for runtime errors.
- `play --disk-only '^sda1$'` now shows only sda1, and a filter that matches nothing gives `"devices": []`. An invalid regex exits 1 with `Error:` and usage. Output with an empty filter or without the flag is unchanged.

Tests:
- Go: `TestRunDirectInvalidDiskOnlyReturnsError` and `TestRunDirectDiskOnlyFiltersDevices`.
- pytest: `test_play_invalid_disk_only_regex_fails_cleanly` (asserts usage), `test_play_disk_only_keeps_matching_device`, `test_play_disk_only_without_match_shows_no_devices` and `test_summary_invalid_disk_only_regex_fails_with_usage`.
- Mutation-checked: removing the compile, or the PreRunE validation, fails these tests.

Note: `plot` words its error `invalid disk-only regex` (without the dashes); it was left unchanged.

Verification on branch `fix/low-mechanical-tickets`: `make build` (it now always rebuilds, #0073); `go test -race -count=1 ./...` and `go vet ./...` in core/; `go test -cover` and `go vet` in core/internal/perfmonger; `uv run pytest -q` (87 passed, 1 skipped).

Review: no human review (waived by the user on 2026-12-11). Independent review by a Fable subagent: PASS for the #0018/#0049/#0070 group, with should-fix items (untested plotformatter error paths, bad --disk-only values no longer printing usage, plot pytests passing vacuously without gnuplot), all addressed; the follow-up commits were then re-reviewed: PASS, with nits only (the two defense-in-depth PID guards are not pinned by tests on their own, the unused `makeMemDatTmpFile` does not use the new `createTmpFile` seam, and `plot --disk-only '('` printing usage is checked by hand but has no pytest).
