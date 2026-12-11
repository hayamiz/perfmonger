---
title: Integrate external GPU-usage tools (e.g. nvidia-smi) for GPU metric collection
type: feature
priority: medium
status: open
created: 2026-06-27
updated: 2026-12-11
---

## Description

PerfMonger currently collects CPU, disk I/O, and network metrics directly
from Linux virtual filesystems (`/proc`, `/sys`) inside
[perfmonger_linux.go](core/internal/perfmonger/perfmonger_linux.go). It has
no notion of GPU utilization. With GPUs now central to ML/HPC workloads,
users increasingly want sub-second GPU usage alongside the existing CPU/IO
metrics in the same recording, so that GPU stalls can be correlated with CPU
and I/O behavior on one timeline.

Unlike CPU/disk/net, there is no stable, vendor-neutral kernel interface for
GPU utilization. The de-facto source on NVIDIA systems is the `nvidia-smi`
tool (or the underlying NVML library); AMD has `rocm-smi`, Intel has
`intel_gpu_top`. This ticket is about **integrating with such external GPU
tools** as a metric source, rather than reimplementing vendor drivers.

The goal of this ticket is a **design recommendation**, not an
implementation. The hard parts to decide:

1. **Integration mechanism:** shell out to `nvidia-smi` per sample vs. run
   `nvidia-smi --loop`/`dmon` as a long-lived child and stream its output
   vs. bind to NVML directly via cgo. Each has different latency, overhead,
   and dependency trade-offs.
2. **Sampling-loop impact:** the recorder samples at intervals as low as
   `-i 0.1` (100 ms). Forking `nvidia-smi` per sample is far too slow and
   would dominate the interval. GPU collection must not block or jitter the
   existing CPU/IO sampling loop.
3. **Data model + output:** how a new `Gpu` section fits into the recorded
   `.pgr` stream and the JSON emitted by `play`/`summary`/`stat`, and how to
   stay backward-compatible with existing readers.

### Existing collection surfaces (for reference)

- The per-sample collection happens in the recorder's sampling loop; metric
  structs are gob-encoded into the `.pgr` stream — see
  [recorder.go](core/cmd/perfmonger-core/recorder/recorder.go).
- Platform metric readers (`ReadCpuStat`, `ReadDiskStats`, `ReadNetStat`,
  `GetInterruptUsage`, etc.) live in
  [perfmonger_linux.go](core/internal/perfmonger/perfmonger_linux.go) and
  are pure `/proc`+`/sys` file reads — no subprocess forks today.
- `StatRecord` / the header structs in
  [perfmonger.go](core/internal/perfmonger/perfmonger.go) define what each
  sample carries; `play`/`summary`/`plot`/`viewer` all decode these.

### Design axes to evaluate

#### A. Integration mechanism

1. **Fork `nvidia-smi` per sample.** Simplest to implement, but a fork+exec
   plus driver query costs tens to hundreds of ms — incompatible with
   `-i 0.1`. Reject for the hot path.
2. **Long-lived streaming child.** Spawn `nvidia-smi dmon` or
   `nvidia-smi --query-gpu=... --format=csv,noheader,nounits -l <interval>`
   once at recording start, read its stdout line-by-line in a dedicated
   goroutine, and pair the most-recent GPU reading with each PerfMonger
   sample. One fork for the whole run; low per-sample cost. Recommended
   starting point.
3. **NVML via cgo.** Lowest latency and richest data, but adds a cgo build
   dependency on the NVIDIA driver/headers, complicates cross-compilation
   and the single-static-binary story, and is vendor-locked. Defer unless
   (2) proves insufficient.

Recommendation: design around (2), with the GPU tool path/args configurable
so AMD (`rocm-smi`) and others can be slotted in later behind the same
abstraction.

#### B. Metrics to collect (NVIDIA first)

Per GPU, the high-value fields from
`nvidia-smi --query-gpu=...`:

- GPU index, name/UUID (header-time, not per-sample).
- Utilization: `utilization.gpu`, `utilization.memory` (%).
- Memory: `memory.used`, `memory.total` (MiB).
- Power: `power.draw`, `power.limit` (W).
- Temperature: `temperature.gpu` (°C).
- Clocks: `clocks.sm`, `clocks.mem` (optional).

Per-process GPU usage (`nvidia-smi pmon`) is richer but heavier and
higher-cardinality — defer to a follow-up / opt-in.

#### C. Decoupling GPU sampling from the main loop

- The streaming child emits readings on its own cadence; the recorder
  should keep the latest reading in a goroutine-safe holder and snapshot it
  when it writes each PerfMonger sample. Stale-reading handling (mark a
  reading as stale if older than N intervals) needs a policy.
- All GPU collection must be **non-fatal and optional**: if `nvidia-smi` is
  absent, not on `PATH`, or exits, recording continues with no GPU section
  rather than aborting. This mirrors how missing `/proc` sources should
  degrade gracefully.
- The child process must be reaped and its pipe fds closed on shutdown,
  including on SIGINT/SIGTERM — coordinate with the existing recorder
  signal/cleanup work (see related robustness tickets).

#### D. Output / format compatibility

- Add an optional `Gpu` section to the per-sample record (or a new optional
  record), analogous to the metadata-embedding discussion in
  [#0010](0010-record-embed-system-metadata.md). Older `play`/`summary`
  binaries must tolerate its presence/absence.
- `play` JSON gains a `gpu` key; `summary` reports averages/peaks per GPU;
  `live`/`viewer` and `plot` GPU support can be follow-up tickets.

### Questions to answer during triage

- Which mechanism (A.2 vs A.3) — confirm streaming-child as the v1 approach?
- Exact `nvidia-smi` invocation and field list; how to parse CSV robustly
  across driver versions (column order, `[N/A]` values, units).
- Enablement UX: auto-detect `nvidia-smi` and enable if present, vs. an
  explicit `--gpu` flag, vs. `--gpu-tool <path>`? Default behavior matters
  for users with no GPU.
- Stream-format/versioning impact and the backward-compat plan for readers.
- Multi-GPU and MIG handling — list all GPUs, fixed order by index?
- Testing strategy: the test host has no GPU, so integration tests need a
  mock `nvidia-smi` (a stub script on `PATH` emitting canned CSV) to
  validate parsing, pairing, and graceful-absence behavior.

### Deliverable

A written recommendation (added as `## Implementation Notes` during triage)
covering:

1. Chosen integration mechanism + dependency/build implications.
2. Final per-GPU field list and the Go struct sketch.
3. How GPU readings are decoupled from and paired with the main sampling
   loop, plus child-process lifecycle/cleanup.
4. `.pgr` format change + backward-compat plan and output changes for
   `play`/`summary`.
5. A pytest using a mock `nvidia-smi` stub that validates end-to-end
   collection, JSON output, and graceful behavior when the tool is absent.

No code changes in this ticket — design only. Implementation follows in a
separate ticket once the shape is agreed.

## Triage

- Complexity: high
- Mechanical fix: no
- Requires user decision: no
- Affected files: ~14-18 (new core/cmd/perfmonger-core/recorder/gpu.go; recorder.go; core/internal/perfmonger/{stat.go,perfmonger.go}; core/cmd/perfmonger/record.go; core/cmd/perfmonger-core/player/player.go; plotformatter; viewer; tests/stubs/nvidia-smi; tests/test_gpu.py; tests/conftest.py; Go unit tests; tools/gpu-smoke.sh; README)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11 on branch fix/low-mechanical-tickets: still valid and unimplemented; the branch changes do not invalidate the design but refine the plan. Startup failures must use the new *SetupError (#0028) before the output file is created, and the player hook is now an error-returning showStat with a per-call baseline (#0020/#0043), where a gauge-style showGpuStat fits like showMemStat. New finding: the recorder's interval backoff makes a fixed nvidia-smi -l cadence drift, so staleness must use the live interval. Design decisions remain settled with documented defaults, so no user decision is needed; #0066 still does not block.

## Implementation Notes

Mechanism (Axis A): A.1 per-sample fork — rejected (too slow for -i 0.1). A.2 long-lived streaming child (recommended) — spawn `nvidia-smi --query-gpu=... --format=csv,noheader,nounits -l <interval>` once; a reader goroutine buffers the latest reading under an RWMutex; the main loop snapshots it per StatRecord. One fork, negligible per-sample cost. A.3 NVML via cgo — deferred (build/cross-compile burden, vendor lock).

Metrics: header-time static per GPU (index, name, uuid); per-sample (utilization.gpu, utilization.memory, memory.used, memory.total, power.draw, power.limit, temperature.gpu); Tier 2 later (clocks, per-process via pmon).

Architecture: new recorder/gpu.go with a GpuCollector (Start/readLoop/GetLatest/Stop); main loop sets record.Gpu = collector.GetLatest() before encode; stale-reading policy (mark is_stale if older than 2× interval); clean child shutdown on SIGINT/SIGTERM. Continue recording if GPU data is missing (non-fatal).

Format: add Gpu []*GpuReading to StatRecord (gob zero-value both directions for back-compat); optional RecordingHasGPU header flag so old play can warn. play emits a gpu JSON array; summary GPU section deferred to a follow-up.

Enablement: auto-detect nvidia-smi on PATH + --no-gpu opt-out (recommended); optional --gpu-tool for AMD/Intel deferred to v2.

Questions for the user: confirm A.2; confirm metric list; auto-detect vs explicit --gpu; hardcode nvidia-smi vs --gpu-tool now; stale handling (is_stale flag vs interpolate vs exclude); GPU support for live/plot in scope; pytest mock-subprocess vs C integration test.

### Final Decisions (2026-08-05)

Captured from the completed decision form. These **supersede** the tentative
recommendations earlier in this section where they differ (changes flagged
inline).

1. **Integration mechanism — A.2 (long-lived streaming child). CONFIRMED.**
   Single `nvidia-smi --query-gpu=... --format=csv,noheader,nounits -l <interval>`
   child at recording start, reader goroutine, per-sample snapshot. A.1/A.3 out
   of scope for v1.
   - **Interval alignment:** determine nvidia-smi's minimum supported `-l`
     interval. If the requested `perfmonger record -i <interval>` cannot be
     honored by nvidia-smi (e.g. finer than its minimum), **fail record startup
     with a clear error** rather than silently degrading.

2. **Metrics — Tier 1 as proposed. CONFIRMED.** Per sample: utilization.gpu,
   utilization.memory, memory.used, memory.total, power.draw, power.limit,
   temperature.gpu; header-time: index/name/uuid. clocks + per-process (pmon)
   deferred to Tier 2.

3. **Enablement — explicit opt-in flag, NOT auto-detect. (CHANGES earlier
   Axis-C note.)** GPU collection is off by default and enabled only by an
   explicit flag. When the flag is set but nvidia-smi cannot be detected or
   launched, `perfmonger record` **fails to start (non-zero exit)** — it does
   NOT silently degrade. Without the flag, no GPU child is spawned and no GPU
   section is emitted. (The earlier "non-fatal, continue without GPU" language
   applies only to the no-flag default path.)

4. **Tool path — hardcode nvidia-smi behind a vendor-specific flag
   `--nvidia-gpu`.** Reconciliation: the "explicit --gpu" of #3 and the
   "--nvidia-gpu" here are the **same v1 flag** — settle on **`--nvidia-gpu`**.
   Other vendors (AMD `rocm-smi`, Intel) get their own flags later; not
   supported in this version. (Confirm the exact flag name during coding.)

5. **Stale readings — is_stale flag. CONFIRMED.** Mark a reading stale (older
   than ~2x interval) and emit it flagged; the reader decides. No interpolation,
   no exclusion.

6. **live / plot — IN SCOPE for v1. (CHANGES earlier "defer live/plot" note
   under Axis D.)** `plot` must chart utilization.gpu, utilization.memory,
   memory.used, memory.total, power.draw, power.limit, temperature.gpu with time
   on the x-axis. plotformatter/viewer GPU support is therefore part of this
   work, not a follow-up.

7. **Testing — pytest + mock nvidia-smi stub. CONFIRMED.** The stub's canned CSV
   is derived from data captured on real hardware; the capture procedure is
   tracked in its own ticket — see
   [#0066](0066-nvidia-smi-stub-data-capture.md). pytest cases: (a) no flag →
   no GPU section, exit 0; (b) `--nvidia-gpu` + stub on PATH → populated `gpu`
   array; (c) `--nvidia-gpu` + nvidia-smi absent → non-zero exit with error.

8. **Tier 2 GPU provisioning — ephemeral cloud GPU instance. CONFIRMED** (matches
   the Environment-section recommendation (a)): spin up on demand, smoke, tear
   down.

9. **Smoke helper — commit `tools/gpu-smoke.sh` + runbook. CONFIRMED.**
   One-command manual smoke test lands in-repo.

**Remaining details to settle during coding:** exact `--nvidia-gpu` flag name;
nvidia-smi's minimum `-l` interval value (feeds the #1 alignment check —
investigate on real HW via [#0066](0066-nvidia-smi-stub-data-capture.md));
behavior if the nvidia-smi child dies mid-run (readings go stale via #5 — decide
whether that suffices or record should also abort).

**Triage 2026-12-11:**
- Scope: the 2026-08-05 final decisions make this the implementation ticket; the "design only / follow-up ticket" wording in the Description is superseded.
- #0066 does not block implementation. Start with a hand-authored stub at tests/stubs/nvidia-smi that honors `-l`/`-lms` and emits canned CSV in the `index,name,uuid,utilization.gpu,utilization.memory,memory.used,memory.total,power.draw,power.limit,temperature.gpu` order, including `[N/A]` rows. Swap in the real fixtures from spec/data/gpu/ once #0066 lands. The real-hardware smoke test (tools/gpu-smoke.sh) is a pre-merge manual step, not a start blocker.
- Defaults the implementer may settle and record in the Resolution:
  1. Flag name `--nvidia-gpu` (already fixed by decision #4), added to cobra in core/cmd/perfmonger/record.go and passed through to the recorder.
  2. nvidia-smi minimum interval: a provisional named constant (1 s via `-l`, or 100 ms via `-lms` if honored), with the startup check "interval finer than the floor => error exit". Replace it with #0066's measured value when available.
  3. Child dies mid-run: keep recording, let readings go stale per decision #5, and print one stderr warning; do not abort.
  4. Test-only tool path: PATH ordering, with an env parameter added to `run_perfmonger` in tests/conftest.py.
  5. Back-compat: an additive `Gpu` field on StatRecord (zero value when absent) and an optional header flag, following #0067's pattern.
- Verification: the commands in doc/tickets/CLAUDE.md. Required pytest cases: (a) no flag => no gpu key, exit 0; (b) `--nvidia-gpu` with the stub on PATH => populated gpu array; (c) `--nvidia-gpu` without nvidia-smi => non-zero exit. Add stale-flag and child-exit cases.

**Branch re-check 2026-12-11 (fix/low-mechanical-tickets).** The Final Decisions and the 2026-12-11 defaults above remain valid. Nothing GPU-related exists yet (no tests/stubs/, no spec/data/gpu/; only tools/capture-nvidia-smi-fixtures.sh). Refreshed hook points and conventions against HEAD:

- **Corrected: #0067 pattern.** #0067 (per-core CPU frequency) is resolved (doc/tickets/resolved/0067-record-per-core-cpu-frequency.md). Follow it directly: `StatRecord.CpuFreq` (core/internal/perfmonger/stat.go:159) is an optional gob pointer field, with a comment saying no format version bump is needed. Add `Gpu` the same way, next to it. `NewStatRecord()` is stat.go:306.
- **Recorder error convention (#0028).** recorder.go now has `*SetupError` (line ~285, pre-sample failures, exit 1 via record.go:345-350 "failed to start recording") and `*CollectionError` (exit 2). The decision-#3 failure ("`--nvidia-gpu` set but nvidia-smi missing/not launchable, or interval below the floor") must be returned as `&SetupError{Err: ...}`, and it must happen **before** `os.Create(option.Output)` (recorder.go ~727) so a failed start leaves no output file. Best place: right after the `--meta` parse / `--ready-fd` validation (~lines 624-670), before player spawn (~690). Start the child there, but `defer collector.Stop()` immediately so every later early return reaps it.
- **Where the sampler hooks in.** Next to `setupCpuFreqReader` (recorder.go:777-778, which already uses `defer ...Close()` and a nil-safe reader): add the GPU collector construction/start there or just before the output file is created. In the sampling loop (recorder.go:811-831) add `if gpuCollector != nil { record.Gpu = gpuCollector.Snapshot(record.Time) }` after the `cpuFreqReader.Read(record)` call. Note the single `record` object is reused across iterations, so the field must be assigned (or reset to nil) every iteration; a stale slice from the previous loop must not be re-encoded as fresh.
- **Interval backoff conflict (new, was not in the notes).** Unless `--no-interval-backoff` is given, the loop multiplies `option.Interval` by BACKOFF_RATIO periodically (recorder.go:856-866, up to 1 h). A fixed `nvidia-smi -l N` therefore drifts away from the sample cadence, and the 2x-interval stale threshold must be computed from the **current** `option.Interval` at each snapshot, not the start value. Defaults to take: the child cadence stays at the initial interval, staleness uses the live interval, and the interval-floor startup check uses the initial interval only. Record this in the Resolution.
- **Shutdown.** The loop exits via `signalNotify(SIGINT, SIGTERM)` (recorder.go:806), timeout, or StopCh; all paths return through the single function end, so `defer collector.Stop()` (kill child, close pipe, Wait, join reader goroutine) covers them. Since the child shares the process group, a Ctrl-C also reaches nvidia-smi directly; the reader must treat EOF/exit during shutdown as normal and not print the "child died" warning (use a stopping flag). Set `SysProcAttr{Pdeathsig: SIGKILL}` or `Setpgid` as a defensive choice for SIGKILL of perfmonger.
- **CLI plumbing.** Add `NvidiaGpu bool` to `RecorderOption` (recorder.go:33-63), the cobra flag in core/cmd/perfmonger/record.go next to the other `cmd.Flags()` (lines ~494-516), and the legacy `parseArgs` flag set in recorder.go:84. The background re-exec (`launchDaemonChild`, record.go:388) must forward `--nvidia-gpu`; check that it builds the child args from options so the flag is not lost (add a regression test). Also `--background` + a missing nvidia-smi should fail in the parent, ideally, rather than only in the detached child.
- **Header flag.** Add `HasGpu bool` (and the static per-GPU index/name/uuid list) to `CommonHeader` (perfmonger.go:38-48) following the `Meta` field comment style. The static list needs the first reading, so run one synchronous `nvidia-smi --query-gpu=index,name,uuid --format=csv,noheader` at setup (also serves as the launch check), before encoding the header at recorder.go:764.
- **Player (#0020, #0043).** player.go now returns errors (`fmt.Errorf("decode record: %w", ...)`, no panics) and keeps the double-buffer baseline per call in `runDirect` (player.go:242-335, `records[curr]`/`prev_rec`). Add `showGpuStat(printer, cur_rec)` (gpu is an instantaneous gauge, so no prev_rec needed, like `showMemStat`/`showCpuFreqStat`) and a `if cur_rec.Gpu != nil` branch in `showStat` (player.go:106-160) after the Mem block. Return an error from it only for real failures; `runDirect` currently turns a showStat error into "skip by err" and continues. Because the per-call baseline fix removed package-level state, no new global should be introduced for GPU either.
- **Plot/live (decision #6).** plotformatter/plotformatter.go and viewer/viewer.go have no GPU handling and no CpuFreq pattern to copy, so the GPU chart is new work in both (largest uncertainty in the estimate). Recent fixes #0050/#0053 (temp-file cleanup, nil-Cpu guards) mean new plot code must nil-guard `Gpu` and follow the temp-file cleanup helper rather than adding new raw temp files; #0054 fixed the viewer ticker goroutine leak, so a GPU panel must reuse that lifecycle.
- **Test conventions.** Add `run_perfmonger(..., env=None)` in tests/conftest.py:39 (currently no env parameter) and put tests/stubs/nvidia-smi first on PATH. The stub must handle `-l`, `-lms`, `--query-gpu`, `--format`, and also the `--query-gpu=index,name,uuid` one-shot call. Go unit tests: CSV parser (with `[N/A]`, `[Not Supported]`), staleness, collector Stop idempotence, SetupError returned for a missing tool (recorder_test.go already has patterns for SetupError). tests/test_play.py gained cases on this branch; mirror them for the gpu key.
- **Other open tickets that interact.** #0071 (recorder ignores ReadStat errors) touches the same loop lines; coordinate or land after it. #0066 still needs a real GPU and gives the nvidia-smi minimum `-l` value; the provisional constant stays until then.
- **Still no user decision.** All design points have documented defaults; the remaining risk is size (14-18 files, new subsystem), so the work should be split into at least two worktree passes: (1) collector + record + play + stub tests, (2) plotformatter/viewer + README + tools/gpu-smoke.sh.

**Real-hardware results from #0066 (2026-12-11, g4dn.xlarge / Tesla T4, driver 595.112.13).** Fixtures and a README are in `spec/data/gpu/`.
- Interval floor: `-lms` is honored down to at least 10 ms (measured 11 ms). So the provisional floor can be replaced by a 10 ms constant when the child uses `-lms <interval in ms>`. Every perfmonger interval of 10 ms or more is then accepted, and only `-i` below 0.01 s needs the startup error. Use `-lms` rather than `-l` (whole seconds only).
- Each nvidia-smi interval comes out about 1 ms longer than requested (51 ms for 50, 1002 ms for 1 s). The stream drifts slowly against the recorder's clock, which the latest-value design already tolerates. Staleness checks should allow for it.
- `fan.speed` reads `[N/A]` on a T4 (`*_na-sample.csv`, 11 columns). No `[Not Supported]` value was observed, so unit tests for it stay synthetic.
- `power.draw` can exceed `power.limit` (93.32 W against 70 W in `*_ramp-stream.csv`). Do not validate or clamp it.
- An unknown query field prints `Field "<name>" is not a valid field to query.` and exits 2. The stub can mimic this for the failure-path tests.
- Use `*_ramp-stream.csv` (0 -> 100 -> 74 -> 0 % utilization) as the primary replay fixture. `*_load-stream.csv` stays at 100 % utilization.
- Second driver and multi-GPU (g4dn.12xlarge / 4x Tesla T4, driver 570.133.20, `nvidia-smi_570.133.20_*`):
  - The header row, the 10 columns and the number formats match driver 595, so one parser covers both.
  - The interval floor is the same (10 ms requested -> 12 ms measured).
  - Each tick prints one row per GPU in index order. The parser must group rows by `index` and must not treat each row as a new sample. `*_4gpu-load-stream.csv` has GPU 0 under load and GPUs 1-3 idle.
- MIG was not captured: no `p5.4xlarge` (H100) capacity was available, neither in ap-northeast-1c for 62 minutes nor in any of the 13 AZs of us-east-1, us-east-2 and us-west-2 for the following 60 minutes (2026-12-11). How `--query-gpu` reports a MIG-enabled GPU (for example `[N/A]` utilization) is still unverified, and so is the per-MIG-device output.

## Environment for Implementation & Verification

The CI/dev host (and the devcontainer, a plain `ubuntu:24.04` image — see
`.devcontainer/Dockerfile`) has **no NVIDIA GPU and no `nvidia-smi`**. This is
a core constraint: the bulk of the logic must be verifiable without a GPU, and
real-hardware checks must be an explicit, separate step. Proposed tiered
strategy:

### Tier 1 — GPU-less automated verification (mandatory gate, runs everywhere)

Covers the parsing/pairing/lifecycle logic that does not need a real driver.
This is where ~90% of the code is exercised, and it runs in the existing
pytest + Go CI on the GPU-less host.

1. **Mock `nvidia-smi` stub on `PATH`.** A small executable script (committed
   under e.g. `tests/stubs/nvidia-smi`) that emits canned CSV matching the
   real `--query-gpu` output, honoring `-l <interval>` by looping with a sleep.
   The recorder is pointed at it via `PATH` ordering or an internal
   test-only tool-path override. Validates: CSV field parsing, latest-value
   pairing with each `StatRecord`, and the stale-flag policy (advance the mock's
   emit cadence slower than the sample interval to force staleness).
2. **Golden CSV fixtures from real hardware.** Capture real
   `nvidia-smi --query-gpu=... --format=csv` output once on an actual GPU box
   (ideally across two driver versions), commit under `spec/data/` /
   `tests/stubs/`, and replay them through the mock. This buys real-world CSV
   variance (`[N/A]` values, column widths, units, multi-GPU / MIG rows)
   without needing a GPU in CI. These fixtures are the contract the parser
   must satisfy.
3. **Graceful-absence tests (no GPU required — that is the point).** With no
   stub on `PATH`, or a stub that exits mid-run / prints garbage, recording
   must continue and simply omit the GPU section. This is directly testable on
   the current host and guards the non-fatal requirement in Axis C.

### Tier 2 — Real-GPU smoke test (manual / occasional, gates the impl ticket)

A short documented smoke script (`record -i 0.1` with GPU enabled → `play` →
assert the `gpu` JSON array is populated and `power.draw` / `utilization.gpu`
are plausible non-zero values under a synthetic GPU load). Options for
obtaining the GPU, in recommended order:

- **(a) Ephemeral cloud GPU instance — RECOMMENDED.** e.g. AWS `g4dn.xlarge`
  (T4), GCP, or Lambda Labs. Spin up on demand, run the smoke script, tear
  down. No standing hardware, low cost, reproducible. Run before merging the
  implementation ticket and when bumping the supported driver/CSV baseline.
- **(b) Maintainer's local NVIDIA machine.** Zero cost if a maintainer has one;
  not universally available, so it cannot be the sole gate.
- **(c) Self-hosted GPU CI runner.** A GitHub Actions self-hosted runner on a
  GPU box, gated to the release/tag workflow. Highest automation but requires
  maintaining GPU hardware and a runner — **deferred** unless GPU support
  becomes a first-class, frequently-changed feature.

### Devcontainer note

The default devcontainer stays GPU-less and relies on Tier 1. Optionally
document how a developer *with* a host GPU can enable passthrough
(`--gpus all` + `nvidia-container-toolkit`) so the same container can run the
Tier 2 smoke test locally — as an opt-in, not a default (avoids adding a hard
NVIDIA dependency to the standard dev image).

### Recommendation

Make **Tier 1 (mock + golden fixtures + graceful-absence)** the mandatory
automated gate that every change must pass on the GPU-less host. Use **Tier 2
(a) ephemeral cloud GPU** for a documented manual smoke test at
implementation-ticket merge time and on driver-baseline bumps. Defer the
self-hosted GPU runner (2c).

**Open point for the user:** who provisions/pays for the Tier 2 cloud GPU runs,
and do we want a committed helper script (e.g. `tools/gpu-smoke.sh` +
brief runbook) to make the manual smoke test one command?
