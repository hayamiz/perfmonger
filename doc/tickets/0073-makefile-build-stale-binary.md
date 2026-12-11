---
title: make build does not rebuild after Go source changes, so tests can run a stale binary
type: chore
priority: low
status: open
created: 2026-12-11
updated: 2026-12-11
---

## Description

Found while fixing tickets on branch `fix/low-mechanical-tickets` (2026-12-11).

In the root `Makefile`, `build: $(PERFMONGER_BIN)` builds `lib/exec/perfmonger_<os>_<arch>` (Makefile:27-31). The file target has no prerequisites, so once the binary exists, `make build` prints "Nothing to be done" even after Go sources change. The pytest suite runs that binary (`tests/conftest.py` `_find_perfmonger_bin`), so `make build && uv run pytest` can silently test an outdated binary. This happened during the #0016–#0054 fixes; `make -B build` was needed.

Suggested direction: mark the build as always run, for example `.PHONY` on a target that invokes `go build` unconditionally. `go build` does its own caching, so this costs little. Alternatively, list the Go sources (`$(shell find core -name '*.go')`, plus go.mod and go.sum) as prerequisites. Also check whether `make test` and the CLAUDE.md verification commands should build first.
