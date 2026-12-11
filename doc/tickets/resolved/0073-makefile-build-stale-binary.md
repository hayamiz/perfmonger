---
title: make build does not rebuild after Go source changes, so tests can run a stale binary
type: chore
priority: low
status: resolved
created: 2026-12-11
updated: 2026-12-11
---

## Description

Found while fixing tickets on branch `fix/low-mechanical-tickets` (2026-12-11).

In the root `Makefile`, `build: $(PERFMONGER_BIN)` builds `lib/exec/perfmonger_<os>_<arch>` (Makefile:27-31). The file target has no prerequisites, so once the binary exists, `make build` prints "Nothing to be done" even after Go sources change. The pytest suite runs that binary (`tests/conftest.py` `_find_perfmonger_bin`), so `make build && uv run pytest` can silently test an outdated binary. This happened during the #0016–#0054 fixes; `make -B build` was needed.

Suggested direction: mark the build as always run, for example `.PHONY` on a target that invokes `go build` unconditionally. `go build` does its own caching, so this costs little. Alternatively, list the Go sources (`$(shell find core -name '*.go')`, plus go.mod and go.sum) as prerequisites. Also check whether `make test` and the CLAUDE.md verification commands should build first.

## Triage

- Complexity: low
- Mechanical fix: yes
- Requires user decision: no
- Affected files: 1 (Makefile); optionally CLAUDE.md
- Fix strategy: in-place
- Notes: Triaged 2026-12-11: Premise confirmed. Makefile:27-31 has the file target $(PERFMONGER_BIN) with no prerequisites, so make build is a no-op once the binary exists, and tests/conftest.py (_find_perfmonger_bin, lines 15-20) only checks existence and never builds. CI (.github/workflows/ci.yml:30, release.yml:32) runs make build on a fresh checkout, so it is unaffected; only local reruns are stale. Making the build unconditional (go build caches) is the simple, behavior-preserving fix; cross-build (recursive $(MAKE) build GOOS=.. GOARCH=..) keeps working since the output path depends on GOOS/GOARCH.

## Implementation Notes

Plan (Makefile only):
- Add `FORCE` to the `.PHONY` list and declare an empty `FORCE:` rule; change `$(PERFMONGER_BIN):` to `$(PERFMONGER_BIN): FORCE`. The file target then always runs `go build`, which uses Go's own build cache, so an unchanged tree costs about a second. `.PHONY: build` stays; do NOT mark $(PERFMONGER_BIN) itself .PHONY (it is a real file path and that would be misleading, though it works too).
- Why not the source-list prerequisite alternative: `$(shell find core -name '*.go')` plus go.mod/go.sum misses embedded files and build-tag/GOOS effects and duplicates what the Go toolchain already tracks. Always-run is simpler and more correct.
- Cross-build is unaffected: each GOOS/GOARCH has its own output path and both are rebuilt each time.
- Keep `make test` as is (it does not build). CI and release.yml already run `make build && make vet && make test`. Optionally make `test` depend on `build` so `make test` cannot run a stale binary; this is a small, safe extra but not required by the ticket. Pytest itself should not build (conftest only locates the binary), so leave conftest alone.
- Optional doc touch: note in CLAUDE.md that `make build` always rebuilds.
- Verification: in a scratch copy, run `make build`, record mtime, edit a Go file (e.g. add a no-op change), run `make build` again and confirm the binary mtime changes (previously it printed 'Nothing to be done'); also run `make cross-build`. No pytest regression test applies (build-system change). Note: I could not run this in a scratch copy during triage (command denied), so the above is reasoned from reading the Makefile and should be confirmed at fix time.

## Resolution

Fixed on branch `fix/low-mechanical-tickets`.

- d2c9c00 build(make): always run go build in make build

Changes:
- In the Makefile, `FORCE` was added to `.PHONY` with an empty `FORCE:` rule, and the target is now `$(PERFMONGER_BIN): FORCE`.
- `make build` therefore always runs `go build`. Go's build cache keeps a run without changes cheap.
- Cross-build is unchanged, and `make test` and `make vet` are untouched.

Checks (manual; a build-system change has no automated test):
- Two runs of `make build` both ran `go build`.
- After a change to a Go source, `make build` produced a new binary. The reviewer confirmed it with a marker string, and confirmed that the base Makefile printed "Nothing to be done".
- `make cross-build` produced the amd64 and arm64 binaries.
- The verification of the later batch commits used plain `make build`.

Side effect (nit): `make -q build` always reports out of date.

Verification on branch `fix/low-mechanical-tickets`: `make build` (it now always rebuilds, #0073); `go test -race -count=1 ./...` and `go vet ./...` in core/; `go test -cover` and `go vet` in core/internal/perfmonger; `uv run pytest -q` (87 passed, 1 skipped).

Review: no human review (waived by the user on 2026-12-11). Independent review by a Fable subagent: REJECT for the #0069/#0072/#0073 group, because session PIDs above math.MaxInt32 were truncated by kill(2) to -1/0/-N (fixed in ac4d92c); #0072 and #0073 had no findings beyond nits; the follow-up commits were then re-reviewed: PASS, with nits only (the two defense-in-depth PID guards are not pinned by tests on their own, the unused `makeMemDatTmpFile` does not use the new `createTmpFile` seam, and `plot --disk-only '('` printing usage is checked by hand but has no pytest).
