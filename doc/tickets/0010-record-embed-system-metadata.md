---
title: Embed basic system component metadata in `record` log files
type: feature
priority: medium
status: open
created: 2026-04-20
updated: 2026-12-11
---

## Description

Today, detailed system-component information (CPU model, memory layout,
block-device topology, kernel/distro info, `lscpu`/`cpuinfo`/`lsblk`
dumps, etc.) is only captured by the separate `perfmonger fingerprint`
subcommand, which writes a directory of files *out-of-band* from any
recording. The recorded `.pgr` stream itself carries only a minimal
header — see
[perfmonger.go:37-55](core/internal/perfmonger/perfmonger.go#L37-L55):

```go
type CommonHeader struct {
    Platform  PlatformType
    Hostname  string
    StartTime time.Time
}

type LinuxHeader struct {
    Devices   map[string]LinuxDevice // name + partition list only
    DevsParts []string
}
```

This means a `.pgr` in isolation cannot answer questions like "what CPU
produced these numbers?" or "what model of SSD is `sda`?". Users who
share `.pgr` files, or who come back to old recordings months later,
have no way to recover that context unless they remembered to run
`fingerprint` alongside the recording and keep the two together.

We want **basic, high-value system identification info embedded directly
in the `.pgr` header**, so that `play`/`summary`/`stat` can display it,
and so that archived recordings are self-describing.

The goal of this ticket is a **design recommendation**, not an
implementation. Two things need to be decided:

1. **Storage:** extend the existing header structs vs. add a new
   dedicated metadata record vs. something else. Backward-compat with
   existing `.pgr` files matters.
2. **Content + collection cost:** exactly which pieces of
   system-component info are useful enough to include, *and* cheap
   enough to collect synchronously at recording start without
   perceptibly delaying the first sample.

### Existing metadata surfaces (for reference)

- Header written at recording start — see the `enc.Encode(cheader)` /
  `enc.Encode(platform_header)` calls in
  [recorder.go:267-381](core/cmd/perfmonger-core/recorder/recorder.go#L267-L381).
  Two gob-encoded structs before the first sample record.
- `fingerprint` subcommand — see
  [fingerprint.go](core/cmd/perfmonger/fingerprint.go). Runs
  `lscpu`, dumps `/proc/cpuinfo`, `/proc/meminfo`, `/proc/mdstat`,
  `/proc/mounts`, `/proc/interrupts`, plus block-device details.
  Writes to a directory on disk, **not** into the `.pgr`.
- Player / summary / stat already decode `CommonHeader` +
  `PlatformHeader`; any new fields must either be additive (gob is
  tolerant of missing fields in older readers only in specific ways)
  or carried as a new optional third record.

### Design axes to evaluate

#### A. Storage shape

1. **Extend `CommonHeader` / `LinuxHeader` in place.** Simplest, but
   gob encoding compatibility needs verification: new fields should
   decode as zero values in older players, but removed/renamed fields
   break things. Also mixes "structural" header info with rich
   metadata, which may bloat the hot path.
2. **Add a new optional `SystemMetadata` record** encoded right after
   the existing two headers (or gated behind a version bump).
   Decoders that don't know about it can skip it if framed with a
   length prefix or a type tag. Keeps the two concerns separate.
3. **Sidecar-in-stream as a keyed blob.** Opaque `map[string]string`
   (or JSON blob) inside the header; future-proof but loses typing.
4. **External sidecar file (`<name>.pgr.meta.json`).** Avoids touching
   the binary format, but breaks the "self-describing single file"
   goal and is easy to lose.

Recommend (1) or (2) with a stream-format version bump, and document
the bump policy.

#### B. Content: what to embed

Candidate fields, ranked by value-per-byte and collection cost. The
hard constraint is **zero user-visible startup delay** — collection
must be deterministic, non-blocking, and ideally sub-millisecond.

**Tier 1 — cheap, always include (file reads only, a few ms worst case):**

- Kernel version + build (`uname -r`, `/proc/version`).
- OS release (`/etc/os-release` → `PRETTY_NAME`, `ID`, `VERSION_ID`).
- CPU model string (first `model name` from `/proc/cpuinfo`).
- CPU logical/physical core count (derived from `/proc/cpuinfo`
  without shelling out to `lscpu`).
- Total memory (`MemTotal` from `/proc/meminfo`).
- Architecture (`runtime.GOARCH` or `uname -m`).
- perfmonger version (already known at compile time).
- Timezone / clocksource (`/sys/devices/system/clocksource/...`).
- Boot time (`/proc/stat` `btime`) — useful to compute uptime at
  recording start.

**Tier 2 — cheap if we already walk `/sys/block` for the recorder:**

- Per-recorded-block-device model + vendor + size + rotational flag
  (`/sys/block/<dev>/device/model`, `.../vendor`, `.../size`,
  `.../queue/rotational`). We already enumerate block devices to
  populate `LinuxHeader.Devices`; reading one extra sysfs file per
  device is negligible.
- Per-recorded-block-device scheduler (`/sys/block/<dev>/queue/scheduler`).
- NIC model / driver for recorded interfaces
  (`/sys/class/net/<iface>/device/{vendor,device}` +
  `/sys/class/net/<iface>/device/driver`). Cheap sysfs reads.

**Tier 3 — defer or make opt-in (requires subprocess / non-trivial parsing):**

- `lscpu` / `dmidecode` output — forks a subprocess, can be slow,
  `dmidecode` needs root. **Exclude from default path.**
- Full `/proc/cpuinfo` contents — verbose; superseded by Tier 1.
- Container / virtualization detection (`systemd-detect-virt`,
  `/proc/1/cgroup` parsing) — forks or heuristic; opt-in.
- NUMA topology — parse `/sys/devices/system/node/`; useful but
  non-trivial. Defer unless a concrete use case shows up.

**Tier 4 — explicitly out of scope for the inline header:**

- Anything `fingerprint` currently dumps as raw files (full
  `/proc/interrupts`, `/proc/mdstat`, `/proc/mounts`, etc.). Too
  verbose for the hot path; keep in `fingerprint` for deep dives.

Recommendation: embed **Tier 1 + Tier 2** by default. Add a
`--no-sysinfo` flag for users who want the old minimal header (e.g.
to keep `.pgr` files anonymized). Tier 3 stays behind
`fingerprint` / explicit flags.

#### C. Collection-time cost budget

Target: **< 5 ms total** on a typical Linux host for Tier 1 + Tier 2,
because `record -i 0.1` users expect the first sample ~100 ms after
invocation.

- All Tier 1/2 sources are file reads under `/proc` and `/sys`, which
  are backed by kernel virtual filesystems — no disk I/O, no network,
  no subprocess fork. Expected cost: tens of microseconds per file.
- Do **not** run any external command in the default path (no
  `lscpu`, `uname` subprocess, etc. — use syscalls / file reads).
- Collection runs **before** the sampling loop starts, so any delay
  is visible only as "startup latency," not as sampling jitter.
- Failures must be non-fatal: if `/sys/block/sda/device/model` is
  missing, emit an empty string and continue. Never abort recording
  for a metadata read error.

### Questions to answer during triage

- Stream format: add a version field to `CommonHeader`, or rely on
  adding a third header record? What breaks for old `play`/`summary`
  binaries reading a new `.pgr`, and vice versa?
- Where should the new Go type live — `core/internal/perfmonger/` next
  to `CommonHeader`, or a new `sysinfo` package?
- Should `play --show-header` (or a new flag) surface this metadata
  to human users, and how should `summary` / `stat` display it?
- Is there demand to make Tier 2 opt-out per-device (privacy — e.g.
  don't leak a disk serial if we ever include serials)? Current
  recommendation includes *model only*, not serials.
- How do we test this? Suggest a pytest case that records briefly on
  the test host, re-reads the `.pgr`, and asserts the embedded
  metadata is present and non-empty for known-good fields (CPU model,
  kernel version, hostname) while being tolerant of host-specific
  values.

### Deliverable

A written recommendation (added as `## Implementation Notes` during
triage) covering:

1. Chosen storage shape (A.1 vs. A.2) + migration / compat plan.
2. Final field list (confirm Tier 1 + Tier 2, or adjust).
3. Go struct definition sketch.
4. Collection code location and error-handling policy.
5. A minimal pytest that validates end-to-end embedding + readback.

No code changes in this ticket — design only. Implementation follows
in a separate ticket once the shape is agreed.

## Triage

- Complexity: medium
- Mechanical fix: no
- Requires user decision: yes
- Affected files: ~8-10 (new core/internal/perfmonger/sysinfo_linux.go + test; perfmonger.go; recorder/recorder.go; cmd/perfmonger/record.go; player/player.go; summarizer/summarizer.go; tests/test_sysinfo.py; README)
- Fix strategy: worktree
- Notes: Re-triaged 2026-12-11 on branch fix/low-mechanical-tickets: still a design ticket; the branch changes (#0033 fingerprint readFile, #0016/#0028 record.go/recorder.go) do not affect the plan because it does not reuse fingerprint collectors (the existing plan uses new file-read helpers in core/internal/perfmonger). Only line references moved (header setup now recorder.go:628, Encode calls at 764/769). Storage shape, opt-out, display and Tier 2 scope still need the user.

## Implementation Notes

**Status update (2026-12-11).** Decisions already recorded stay in force: Tier 1 is always embedded (kernel version, os-release ID/VERSION_ID/PRETTY_NAME, CPU model, logical/physical core counts, MemTotal, GOARCH, perfmonger version, clocksource, btime, hostname, timezone); Tier 2 only when /sys/block is already walked; Tier 3 opt-in or deferred; Tier 4 out of scope. Collection uses file reads only, with a budget under 5 ms. Every read is non-fatal and returns "" on error. A.1 (extend the headers) remains the recommendation; A.2 (separate record) is deferred to v2.

**What #0064 (9548f8c) changed**
- `CommonHeader.Meta map[string]string` was added as a plain gob field with no version bump. `play` prints `# meta:` lines to stderr; `summary` prints a `Metadata:` block or a `meta` JSON object. Two-way gob compatibility with a pre-change binary was verified.
- So additive gob fields are empirically safe, and the proposed SchemaVersion is no longer required for compatibility. It would only distinguish "recorded without sysinfo" from "recorded by an old binary".
- `Meta` is a user-supplied namespace. Do not mix auto-collected data into it, or a user `--meta kernel=...` would collide.
- Hostname is already recorded in CommonHeader. Nothing else from Tier 1 or Tier 2 exists. #0067 (cpufreq) reads sysfs but embeds no identification metadata. The perfmonger version (#0059) is not in the header.

**Plan**
1. Add `SystemInfo` (Tier 1) plus `BlockDeviceInfo` and `NICInfo` (Tier 2) in core/internal/perfmonger/. Put the collector in `sysinfo_linux.go` (following `perfmonger_linux.go` / `cpufreq_linux.go`) and pure parsers such as `parseCPUInfo(io.Reader)` in a build-tag-free file for unit tests.
2. Attach it with a new optional field `CommonHeader.SysInfo *SystemInfo`, and `LinuxHeader.DeviceInfo map[string]BlockDeviceInfo` for Tier 2, following the additive-gob pattern of #0064.
3. In recorder.go, call `CollectSystemInfo()` before `enc.Encode(cheader)`, next to the Meta setup, unless `--no-sysinfo` is set. Pass the flag through `RecorderOption` and the `--background` re-exec, as #0064 did for `--meta`.
4. `play` prints `# sysinfo: key = value` lines to stderr so stdout JSON stays clean. `summary` adds a `system` object (JSON) and a `System:` block (text), omitted when nil.
5. Tests: Go parser tables, a gob round-trip and nil compatibility; pytest `tests/test_sysinfo.py` (record briefly, then check that kernel, CPU model and hostname are non-empty and that `--no-sysinfo` omits the block, tolerant of host-specific values); a Go benchmark of collection time. Defer or make a field opt-in if the total exceeds 5 ms.

**Remaining decision points**
1. Storage shape: (a) a typed `SysInfo *SystemInfo` field on CommonHeader; (b) auto keys in `Meta` under a reserved prefix such as `sys.`; (c) a separate record (A.2). Recommended: (a), typed and collision-free.
2. SchemaVersion: add `CommonHeader.SchemaVersion int` now, or rely on `SysInfo == nil`. Recommended: skip it until a non-additive change is needed.
3. Opt-out: collect by default with `--no-sysinfo`, or opt in with `--sysinfo`. Recommended: collect by default, with `--no-sysinfo` and a privacy note in the README (hostname is already recorded).
4. Display: always in summary, only behind a flag (`play --show-metadata`, `summary --system`), or a compact one-liner by default. Recommended: always in summary (text and JSON) and in the play stderr header, like `# meta:`.
5. Tier 2 scope: all devices, or only the `-d`-selected devices and recorded NICs. Recommended: selected devices only, model/vendor/size/rotational/scheduler, no serials; NICs in a follow-up unless cheap.
6. Tier 1 trimming: keep timezone, clocksource and btime, or drop them. Recommended: keep them; drop any field that pushes the total over 5 ms.
7. Version string: record the build-time perfmonger version (#0059), or skip it. Recommended: record it.

Once decisions 1-5 are settled, the implementation is mechanical and can go into one follow-up implementation ticket.

**Branch refresh (2026-12-11, fix/low-mechanical-tickets).** The plan above is still valid. Checked against HEAD:
- #0033 changed `readFile` in core/cmd/perfmonger/fingerprint.go (no longer records ErrNotExist/ErrPermission). The plan does not reuse the fingerprint collectors, and they live in package main of cmd/perfmonger, so the new sysinfo collector in core/internal/perfmonger stays independent. Keep the plan's own policy: every read non-fatal, return "" on error. If someone later wants to share code with fingerprint, note that fingerprint now treats a missing file as not-an-error.
- #0016/#0028 touched record.go and recorder.go only in session-file cleanup and comments; no effect on header construction.
- Corrected line references: `cheader := &ss.CommonHeader{...Meta: meta}` is at recorder.go:628 (meta parsed at :622); `enc.Encode(cheader)` / `enc.Encode(platform_header)` at recorder.go:764 and :769; `MetaArgs` option at recorder.go:58 and its passthrough in record.go:423 and flag at record.go:516 (model for a `--no-sysinfo` flag). CommonHeader is at core/internal/perfmonger/perfmonger.go:38.
- Detail for decision 7 (version string): `VERSION` is a `var` in package main (core/cmd/perfmonger/main.go), set by -ldflags, so the recorder package cannot import it. It must be passed through a new `RecorderOption` field (like MetaArgs) and through the `--background` re-exec.

Decisions 1-7 are unchanged and still need the user; recommendations stay as listed.
