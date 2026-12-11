---
title: Record CPU and memory energy from RAPL behind a --rapl option
type: feature
priority: medium
status: open
created: 2026-12-11
updated: 2026-12-11
---

## Description

perfmonger does not record power or energy today. Nothing in the code reads RAPL, powercap or `energy_uj`. Users who benchmark want the energy that the CPU packages and the memory used during a run, next to the CPU, disk and network stats that perfmonger already records.

Add an opt-in option, e.g. `--rapl`. When it is given, the recorder first checks whether RAPL energy counters are readable on the host. If they are, it records them with every sample, and `play`, `summary` (and `live`) report energy and average power per domain. If they are not readable, the run says why and goes on without RAPL (see Decisions, item 3).

### Facts the design must account for

- **Interfaces.** Linux exposes RAPL in three ways:
  - powercap sysfs: `/sys/class/powercap/intel-rapl:<pkg>` for each package and `intel-rapl:<pkg>:<n>` for its subzones. Each zone has `name` (`package-N`, `core`, `uncore`, `dram`, `psys`), `energy_uj` (a cumulative counter in microjoules) and `max_energy_range_uj` (the value at which it wraps).
  - the perf_event `power` PMU (`/sys/bus/event_source/devices/power/events/energy-{pkg,cores,ram,gpu,psys}`, with `.scale` and `.unit` files).
  - the raw MSRs through `/dev/cpu/N/msr`, which need root and the `msr` module and use vendor-specific units.
- **Permissions.** Since the PLATYPUS fix (CVE-2020-8694, kernel 5.10 and backports), `energy_uj` is mode 0400, owned by root. The perf `power` PMU needs `perf_event_paranoid <= 0` or `CAP_PERFMON`. So on a default host an unprivileged user can read neither, and the check before recording is essential. The admin can grant access (a udev rule or `chmod` on `energy_uj`, or `CAP_PERFMON`). The docs should mention the side-channel trade-off rather than recommend it casually.
- **This development host** (2-socket Xeon E5-2680, kernel 6.8.0, Ubuntu):
  - powercap zones `intel-rapl:{0,1}` (package-0/1), each with `core` and `dram` subzones;
  - every `energy_uj` is `0400 root`, and `perf_event_paranoid` is 4;
  - the `power` PMU offers `energy-pkg`, `energy-cores` and `energy-ram`;
  - `max_energy_range_uj` is 65532610987 (about 65.5 kJ). At 130 W a package counter therefore wraps in about 8 minutes.
- **Wraparound.** The recorder must keep the raw counter and the range. The consumer must compute deltas modulo `max_energy_range_uj`. A sampling interval longer than the wrap period makes the delta ambiguous: warn when `-i` (or a backoff step, #0077) can exceed a safe fraction of it.
- **AMD.** Recent kernels expose at least the package domain of AMD Zen CPUs through the same powercap tree and the `power` PMU, usually without `dram`. This is to be verified on hardware before the docs promise it.
- **VMs and containers** usually have no RAPL at all. The check must report "unavailable" cleanly, as the cpufreq probe does (#0067).
- **Read cost.** A read of `energy_uj` makes the kernel read an MSR on a CPU of that package, which can mean an IPI to that CPU. That is one read per zone per sample, which is cheap for an opt-in feature. #0067 rejected per-core IPIs for cpufreq, but RAPL needs only a few reads per package.
- **Precedent.** #0067 (per-core cpufreq) already set the pattern to follow:
  - a reader in `core/internal/perfmonger` that opens its files once and re-reads them with `pread`;
  - a probe that returns a typed "unavailable" error;
  - a new `StatRecord` field that keeps gob compatibility in both directions;
  - a JSON key in `play` and a block in `summary`;
  - the background parent printing the probe notice, because the detached child's stderr is `/dev/null`.

## Suggested direction

- **Reader** (`core/internal/perfmonger/rapl_linux.go`):
  - Discover the powercap zones.
  - Record the domain list once, with package index, name and `max_energy_range_uj`, in the log header or the first record.
  - Store the raw `energy_uj` values in a new `StatRecord` field each sample.
  - The probe opens every zone and does one read. On EACCES it returns an error that names the file and the permission problem.
- **Options:** `--rapl` on `record`, `stat` and `live`, forwarded by `record --background`, and added to zsh completion. Report the probe result on stderr in the foreground, or from the parent before it detaches.
- **Output:**
  - `play` adds a `"rapl"` key with, for each domain, the energy since the previous sample (J) and the average power over the interval (W). The first record is the baseline, as for the other rate stats.
  - `summary` reports the total energy and the average power per domain.
  - `stat` reports them for the measured command.
  - `plot` can follow later.
- **Wraparound:** compute deltas modulo the range, and warn at start when the interval is too long for the range at the package's TDP.
- **Tests:**
  - a fake powercap tree covering zones, subzones, a missing `dram`, EACCES and garbage values;
  - wraparound math;
  - gob compatibility with a pre-change `StatRecord` in both directions;
  - `play` and `summary` JSON on a log recorded with a fake tree;
  - CLI flag presence and background forwarding;
  - a real-sysfs smoke test, skipped when `energy_uj` is not readable.
- **Docs:** a README section (what is recorded, how to grant access, the security trade-off, VMs) and `doc/architecture.md`.

## Decisions for the user

1. **Interface.** Default: powercap sysfs only. Alternative: also fall back to the perf `power` PMU, which works for a non-root user with `CAP_PERFMON` or a relaxed `perf_event_paranoid`, even where `energy_uj` stays 0400. Raw MSR access is not planned.
2. **Option name and scope.** Default: `--rapl` on `record`, `stat` and `live`. Alternatives: `--energy` or `--power`.
3. **When `--rapl` is given but RAPL is not readable.** Default: print the reason on stderr (no zones, or permission denied with a hint) and record without RAPL, as the request describes. Alternative: fail with a setup error (exit 1), so that a benchmark script cannot silently lose the energy data. A middle ground is a separate strict form such as `--rapl=require`.
4. **Domains.** Default: every zone found (`package`, `core`, `uncore`, `dram`, `psys`), each reported with its kernel name. Alternative: only `package` and `dram`, which are the CPU and memory figures the request asks for.
5. **Relation to GPU power.** #0057 plans GPU usage through `nvidia-smi`, including `power.draw`. Default: keep the two separate, and align the JSON naming (W, J) so that a later "total power" view can combine them.
