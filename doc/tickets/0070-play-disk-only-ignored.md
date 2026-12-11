---
title: play ignores --disk-only (the regex is never compiled on the cobra path)
type: bug
priority: medium
status: open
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
