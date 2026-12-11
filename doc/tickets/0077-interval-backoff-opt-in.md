---
title: Make recorder interval backoff opt-in under a new flag name
type: enhancement
priority: medium
status: open
created: 2026-12-11
updated: 2026-12-11
---

## Description

The recorder lengthens its sampling interval by default to keep log files small. Every `BACKOFF_THRESH = 1000` samples it multiplies `option.Interval` by `BACKOFF_RATIO = 2.0`, up to one hour (core/cmd/perfmonger-core/recorder/recorder.go:77-82, :799, :856-866). Only `--no-interval-backoff` turns it off. This dates back to the Ruby version (NEWS.md, 0.6.0: "Enable by default (disabled by --no-interval-backoff option)").

The feature saves disk space, but as a default it is surprising. A user who asks for `-i 0.1` silently gets 0.2 s after 100 s, 0.4 s after 300 s, and so on. Nothing in the `.pgr` stream marks when the interval changed (doc/architecture.md:736-739 already lists this as a known limitation). The interval is part of what the user asked for, so it should stay fixed unless they ask otherwise.

Change the behavior so that the interval stays fixed by default. Backoff runs only when the user enables it explicitly, under a new positive flag name (e.g. `--interval-backoff`), not by leaving out `--no-interval-backoff`.

Places that use the current default:

- `record` (core/cmd/perfmonger/record.go:534) and `stat` (core/cmd/perfmonger/stat.go:270) register `--no-interval-backoff`. Both help texts say "every after 100 records", but the code uses 1000.
- `record --background` forwards the flag to the re-executed child (record.go:443-445).
- `live` builds its options with `recorder.NewRecorderOption()` (live.go:29) and has no flag at all. Backoff is therefore always on there, and an open `live` view at `-i 1` slows to 2 s after about 17 minutes with no way to stop it. The new default fixes this as a side effect.
- The legacy `recorder.Run(args)` FlagSet also defines `-no-interval-backoff` (recorder.go:91-92).
- `RecorderOption.NoIntervalBackoff` defaults to false in `NewRecorderOption()` (recorder.go:222). The recorder unit tests set `option.NoIntervalBackoff = true` to get a stable interval (recorder_test.go, cpufreq_test.go).
- Flag lists in record_test.go:130 and stat_test.go:170.
- Docs: doc/architecture.md (:224, :253-254, :425, :446, :462, :736-739), misc/perfmonger.zsh:14 (completion still offers `-B`, which the Go binary does not accept), and a NEWS.md entry for the behavior change.
- #0057 (GPU usage) plans around the backoff being on by default. Its note about the drifting `nvidia-smi -l` cadence then applies only when backoff is enabled.

## Suggested direction

- Rename the option field to a positive form (e.g. `RecorderOption.IntervalBackoff bool`, default false) so the zero value means "fixed interval". Gate the backoff block in `RunDirect` on it.
- Add `--interval-backoff` to `record` and `stat`, forward it in `launchDaemonChild`, and give it accurate help text (doubles every 1000 samples, capped at 1 h).
- Do not add the flag to `live`: a live view has no log file to shrink.
- Tests:
  - a recorder unit test that the interval stays fixed past `BACKOFF_THRESH` samples by default and doubles when the option is set (make the threshold injectable or test the step function directly, so the test does not need 1000 real samples);
  - a CLI test that `--interval-backoff` reaches `RecorderOption`, including through the background child's args;
  - drop the `NoIntervalBackoff = true` lines from existing tests once the default is off.

## Decisions for the user

1. **New flag name.** Default: `--interval-backoff`. Alternatives: `--backoff-interval`, `--adaptive-interval`.
2. **What happens to `--no-interval-backoff`.** Default: keep it accepted but hidden and deprecated (cobra `MarkDeprecated`, which prints a notice), with no effect, so existing scripts do not fail with "unknown flag". Alternative: remove it. If it is kept, passing it together with `--interval-backoff` is an error.
3. **Configurable parameters** (threshold, ratio, cap). Default: out of scope; keep the constants.
