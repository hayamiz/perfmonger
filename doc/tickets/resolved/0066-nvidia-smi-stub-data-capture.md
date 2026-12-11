---
title: Capture real nvidia-smi output to generate pytest stub fixtures
type: test
priority: medium
status: resolved
created: 2026-08-05
updated: 2026-12-11
---

## Description

Split out from [#0057](0057-gpu-usage-external-tool-integration.md) (nvidia-smi
GPU integration). That ticket's testing decision is **pytest + a mock
`nvidia-smi` stub**: a stub executable on `PATH` emits canned CSV so the parsing,
latest-value pairing, stale-flag, and enablement/failure behavior can be verified
on the GPU-less CI host.

For that stub to be faithful, its canned CSV must come from **real hardware**,
not hand-authored guesses. This ticket owns the **procedure for capturing that
data** on an ephemeral cloud GPU instance (the Tier 2 environment chosen in
#0057) and turning it into committed test fixtures.

This is deliberately separate from #0057 because it requires GPU hardware access
and a repeatable capture runbook, whereas #0057's implementation and Tier 1
tests run GPU-less.

## Scope

Capture, on a real NVIDIA GPU box, the outputs that the #0057 parser must handle,
and commit them as fixtures plus a documented capture procedure.

### What to capture

- **The exact `--query-gpu` invocation #0057 will use**, in
  `--format=csv,noheader,nounits` form, covering the Tier 1 fields:
  `index,name,uuid,utilization.gpu,utilization.memory,memory.used,memory.total,power.draw,power.limit,temperature.gpu`.
- **A short streaming capture** (`-l <interval>`) under a synthetic GPU load so
  utilization/power move across samples (not a single idle snapshot).
- **Edge-case rows** where available: `[N/A]` values (fields the driver/GPU does
  not report), and — if the instance type allows — **multi-GPU** and **MIG**
  output so column/row handling is exercised.
- **Ideally two driver versions** so the parser's tolerance to column/format
  drift is anchored to real variance.
- **nvidia-smi's minimum supported `-l` interval** and its behavior when asked
  for a finer interval — this value feeds #0057's interval-alignment / startup
  failure logic.

### Deliverables

1. Fixture CSV files committed under the test-data location (e.g. `spec/data/`
   or `tests/stubs/`), named so #0057's pytest can load them.
2. A documented, repeatable **capture procedure / runbook** (a short script under
   `tools/` and/or notes) so fixtures can be refreshed on a driver bump. This can
   share the ephemeral-cloud-GPU setup with #0057's `tools/gpu-smoke.sh`.
3. A recorded note of nvidia-smi's minimum `-l` interval, handed back to #0057.

## Procedure

Concrete, repeatable runbook. Steps 1–2 provision, 3–6 capture, 7 measures the
interval floor for #0057, 8 lays out fixtures, 9 tears down. A committed script
(step 10) automates 3–7.

### 1. Provision an ephemeral GPU instance

- Default: **AWS `g4dn.xlarge`** (1x NVIDIA T4) with the **Deep Learning AMI
  (Ubuntu)** — driver, CUDA toolkit (`nvcc`), Docker, and PyTorch come
  preinstalled, so no driver install is needed. GCP `n1` + T4 or Lambda Labs are
  equivalent alternatives.
- Confirm the tooling is live before capturing:
  ```bash
  nvidia-smi                       # driver + GPU visible
  nvidia-smi --version             # record NVIDIA-SMI + driver version for filenames
  ```
- For **multi-GPU / MIG** fixtures (optional but valuable): use a 2+ GPU instance
  (e.g. `g4dn.12xlarge`) and/or enable MIG on an A100/A30 instance
  (`nvidia-smi -mig 1` + create instances). If unavailable, skip and note it —
  single-GPU fixtures are the must-have.

### 2. Prepare a GPU load

Fixtures must show *moving* utilization/power, not an idle snapshot. Pick one:

- **Simple (DLAMI has PyTorch):**
  ```bash
  python3 -c "import torch,itertools; a=torch.rand(8192,8192,device='cuda'); \
    [a.mm(a) for _ in itertools.repeat(None, 200000)]" &   # Ctrl-C / kill when done
  ```
- **Dedicated (gpu-burn):**
  ```bash
  git clone https://github.com/wilicc/gpu-burn && (cd gpu-burn && make && ./gpu_burn 120) &
  ```

### 3. The canonical query (must match #0057's invocation)

```bash
QUERY='index,name,uuid,utilization.gpu,utilization.memory,\
memory.used,memory.total,power.draw,power.limit,temperature.gpu'
FMT='--format=csv,noheader,nounits'
```

### 4. Capture scenarios

```bash
# a) idle single snapshot (baseline, some fields may read [N/A])
nvidia-smi --query-gpu="$QUERY" $FMT            > idle.csv

# b) streaming under load (~30s) — the primary parsing fixture
nvidia-smi --query-gpu="$QUERY" $FMT -lms 250   > load-stream.csv   # Ctrl-C after ~30s

# c) with header, to lock the header-time index/name/uuid handling
nvidia-smi --query-gpu="$QUERY" --format=csv,nounits > with-header.csv
```

### 5. Edge-case rows

- Capture at least one row exhibiting `[N/A]` (fields the T4/driver does not
  report — e.g. some power/clock fields on certain SKUs). If none appear
  naturally, query an extra field known to be unsupported to produce a genuine
  `[N/A]` sample the parser must tolerate.
- If multi-GPU/MIG is available, capture the multi-row / MIG-partition output as
  `multi-gpu.csv` / `mig.csv`.

### 6. Record versions

Save `nvidia-smi --version` output alongside the CSVs; **ideally repeat the whole
capture on a second driver version** so the parser is anchored to real
column/format drift.

### 7. Interval-floor probe (feeds #0057's alignment / startup-failure logic)

This is the key hardware-only finding. `perfmonger record` supports sub-second
intervals (`-i 0.1` = 100 ms), but `nvidia-smi`'s own sampling cadence has a
floor set by driver query latency. Measure the *actual* achievable interval:

```bash
# request several intervals; the `timestamp` column reveals the real delta
for MS in 50 100 250 500; do
  echo "== requested ${MS}ms =="
  timeout 5 nvidia-smi --query-gpu=timestamp,utilization.gpu \
    --format=csv,noheader,nounits -lms "$MS" > "probe_${MS}ms.csv"
done
timeout 5 nvidia-smi --query-gpu=timestamp,utilization.gpu \
  --format=csv,noheader,nounits -l 1 > probe_1s.csv
```

For each file compute the median delta between successive `timestamp` values.
Report to #0057: the smallest requested interval where actual ≈ requested (the
practical floor), and confirm whether `-lms` sub-second is honored or clamps to
~1 s on this driver. **This value is what #0057's "fail record startup if `-i`
is finer than nvidia-smi can honor" check compares against.**

### 8. Fixture layout & naming

- Captured CSVs → **`spec/data/gpu/`** (resolvable by the existing `data_file`
  fixture, e.g. `data_file("gpu/nvidia-smi_550.90_load-stream.csv")`).
- The mock stub executable (built in #0057) → **`tests/stubs/nvidia-smi`**; #0057's
  pytest prepends `tests/stubs/` to `PATH` (note: `run_perfmonger` in
  `tests/conftest.py` does not set `env` today — #0057 adds an env/PATH override).
- Naming: `nvidia-smi_<driver>_<scenario>.csv`, e.g.
  `nvidia-smi_550.90_load-stream.csv`, `..._idle.csv`, `..._multi-gpu.csv`.

### 9. Teardown

Terminate/stop the cloud instance immediately after capture. Total live time is
minutes; do not leave GPU instances running.

### 10. Deliverable script

Commit `tools/capture-nvidia-smi-fixtures.sh` implementing steps 3–7 (query,
scenarios, edge cases, version stamp, interval probe → files named per step 8)
plus a short runbook covering steps 1–2 and 9. Reuse the ephemeral-cloud-GPU
setup shared with #0057's `tools/gpu-smoke.sh`.

## Notes

- Blocks the mock-stub pytest work in #0057 from being fully faithful, but not
  #0057's implementation itself — #0057 can start against a provisional
  hand-authored stub and swap in the captured fixtures once this lands.
- Reuse the same ephemeral cloud GPU instance as the #0057 Tier 2 smoke test to
  avoid provisioning twice.

## Triage

- Complexity: low
- Mechanical fix: no
- Requires user decision: yes
- Affected files: ~6-10 (spec/data/gpu/*.csv, *_version.txt, *_interval-probe.txt; optionally tools/capture-nvidia-smi-fixtures.sh; a note in #0057)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11 on branch fix/low-mechanical-tickets: Nothing on this branch affects the ticket. The capture script exists, but the fixtures, the measured minimum `-l` interval and any multi-GPU/MIG captures still need a run on a real NVIDIA GPU. This host has no GPU (`nvidia-smi` absent, no `/dev/nvidia*`). The user must provision a cloud GPU and run the script, and must also decide whether to mark the ticket `blocked` meanwhile.

## Implementation Notes

**Already done (commit 48d4d9b):** `tools/capture-nvidia-smi-fixtures.sh` automates Procedure steps 3-7 (`bash -n` passes on HEAD).
- It uses the canonical Tier 1 `--query-gpu` string in both format variants.
- It captures four scenarios: idle, with-header, na-sample (it appends an extra field, default `fan.speed`, to force `[N/A]`) and streaming (`-lms 250`, 30 s).
- It writes a version stamp and an interval probe at 50, 100, 250 and 500 ms and 1 s, with median deltas.
- Outputs are named `spec/data/gpu/nvidia-smi_<driver>_<scenario>.csv`. An optional `--load` starts a torch load generator.
- The script header holds the runbook for steps 1, 2 and 9.
- Correction to the earlier notes: the script already has a `--na-field FIELD` option, so the suggested "add a `--na-field` fallback" is done.

**Not done (verified on HEAD):**
- `spec/data/gpu/` does not exist and no fixtures are committed. (`tests/stubs/` belongs to #0057 and does not exist either.)
- The minimum `-l` interval has not been measured, recorded or handed back to #0057.
- No multi-GPU or MIG capture exists, and the script has no code for them. Procedure step 5 expects `multi-gpu.csv` / `mig.csv`, so they need a manual copy or a `--scenario-suffix` option.

**This host has no GPU:** `nvidia-smi` is not on `PATH` and there is no `/dev/nvidia*`. The capture cannot run here. The branch changes (#0016, #0019, #0020, #0028, ...) do not touch this ticket.

**Only the user can do:**
1. Provision a GPU instance (default: AWS g4dn.xlarge with a Deep Learning AMI).
2. Run `tools/capture-nvidia-smi-fixtures.sh --load` on it.
3. Optionally repeat on a second driver version and on a multi-GPU or MIG instance.
4. Copy `spec/data/gpu/` back, commit it, and tear the instance down (step 9).

**Decision points:**
- Should the ticket move to `blocked` until a real-GPU run exists? Recommended: yes, since nothing more can be done without hardware. The alternative is to leave it `open` as a reminder.
- Instance and driver set. A single T4 is the minimum. A second driver and multi-GPU/MIG cost extra and could become a follow-up ticket.
- Whether `fan.speed` really reads `[N/A]` on the chosen GPU. If it does not, rerun with `--na-field`.
- Whether the `[N/A]` sample should use the canonical query or the extended one. The script currently adds a column, so #0057's parser would also need a test against that extra-column shape.

**Offline work an agent can still do (optional, small):** run `shellcheck` on the script, add a how-to-run note, and keep the script's `QUERY` in sync with #0057 once #0057 fixes its invocation.

**After the user's capture** the rest is mechanical: commit the CSVs, write the interval-floor result into #0057's Implementation Notes, and resolve this ticket.

## Resolution

Captured on real hardware on 2026-12-11 and committed on branch `fix/low-mechanical-tickets`.

- 5c0ceaf test(gpu): add nvidia-smi fixtures captured on a Tesla T4
- 037e53b docs(tickets): record the measured nvidia-smi behaviour in #0057

Environment:
- An ephemeral AWS `g4dn.xlarge` (1x Tesla T4) in ap-northeast-1, from the AMI "Deep Learning OSS Nvidia Driver AMI GPU PyTorch 2.12 (Ubuntu 24.04) 20261205". The driver was 595.112.13 with CUDA 13.2.
- It was operated only through SSM Run Command: no inbound ports, no SSH key, and a temporary instance profile with `AmazonSSMManagedInstanceCore` only. A shutdown guard (`shutdown -h +120`) was set as a cost backstop.
- It ran for about 11 minutes (09:52 to 10:03 UTC) at 0.71 USD per hour on demand, and was then stopped.
- The user terminated it and deleted the security group, instance profile and role through a herdr runbook. The last check found no instance, volume, security group, role or instance profile left.

Delivered (Scope deliverables 1 and 3; deliverable 2, the capture script, was already in 48d4d9b):
- Fixtures in `spec/data/gpu/`: `nvidia-smi_595.112.13_{version.txt,idle.csv,with-header.csv,na-sample.csv,load-stream.csv,ramp-stream.csv,interval-probe.txt}`, plus a `README.md` that says how each file was made.
- The script ran twice. `idle.csv` comes from the run without `--load`, because `--load` starts the load before the idle snapshot. The other files come from the `--load` run.
- `ramp-stream.csv` was added by hand: idle, about 10 s of load, then idle again, with utilization 0 -> 100 -> 74 -> 0. In the `--load` stream, utilization stays at 100 throughout.
- Interval floor, handed back to #0057: `-lms` is honored down to at least 10 ms (measured 11 ms), and each interval runs about 1 ms long.
- Other findings recorded in #0057:
  - `fan.speed` reads `[N/A]` on a T4.
  - `power.draw` can exceed `power.limit`.
  - An unknown field exits 2 with `Field "<name>" is not a valid field to query.`

Follow-up the same day (optional Scope items):
- Second driver and multi-GPU, captured.
  - Host: a `g4dn.12xlarge` (4x Tesla T4) from the 2025-06 AMI "Deep Learning OSS Nvidia Driver AMI GPU PyTorch 2.4.1 (Ubuntu 22.04) 20250623", with driver 570.133.20 and CUDA 12.8. It ran for about 7 minutes (10:23 to 10:30 UTC) at 5.28 USD per hour, and the user terminated it afterwards.
  - Files: `spec/data/gpu/nvidia-smi_570.133.20_{version.txt,interval-probe.txt,4gpu-idle.csv,4gpu-with-header.csv,4gpu-na-sample.csv,4gpu-load-stream.csv}`.
  - Results: the CSV format is identical to driver 595, and the interval floor is the same.
- `tools/capture-nvidia-smi-fixtures.sh` was fixed for this run.
  - The interval probe, the driver query and the idle check read GPU 0 only (`-i 0`). Before, a multi-GPU host printed one row per GPU on each tick, which made the probe's median delta about 0 ms.
  - The idle snapshot is now taken before `--load` starts the load.
- MIG, not captured. `p5.4xlarge` (1x H100) is the cheapest MIG-capable type, and no capacity for it was found. The user had set a limit of about one hour per attempt.
  - Tokyo: InsufficientInstanceCapacity in ap-northeast-1c (the only Tokyo AZ that offers it) on all 31 attempts over 62 minutes (10:23-11:25 UTC).
  - US: 29 rounds over 60 minutes (12:09-13:09 UTC), each round trying all 13 AZs that offer it in us-east-1 (6), us-east-2 (3) and us-west-2 (4). CloudTrail shows that every RunInstances call failed with `Server.InsufficientInstanceCapacity`, so no instance was created.
  - #0057 notes the MIG behavior as unverified.
- Not attempted: `[Not Supported]` values, which do not occur with the Tier 1 fields on a T4.

Review: no code changed, so no evaluator was run. The checksums of the bundle on the instance and of the local copy were compared and matched (sha256 prefix 02e9fc5dde975b3a).

