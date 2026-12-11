# nvidia-smi fixtures

Real `nvidia-smi` output for the GPU integration (#0057), captured for #0066.
The mock `nvidia-smi` stub used by the pytest suite replays these files.

## Capture environments

Two hosts were used, both on AWS in ap-northeast-1 on 2026-12-11. The
driver version in each file name tells them apart.

| Files | Host | Driver | AMI |
|---|---|---|---|
| `nvidia-smi_595.112.13_*` | `g4dn.xlarge`, 1x Tesla T4 | 595.112.13, CUDA 13.2 | Deep Learning OSS Nvidia Driver AMI GPU PyTorch 2.12 (Ubuntu 24.04) 20261205 |
| `nvidia-smi_570.133.20_*` | `g4dn.12xlarge`, 4x Tesla T4 | 570.133.20, CUDA 12.8 | Deep Learning OSS Nvidia Driver AMI GPU PyTorch 2.4.1 (Ubuntu 22.04) 20250623 |

Query fields (Tier 1, must match #0057's invocation):
`index,name,uuid,utilization.gpu,utilization.memory,memory.used,memory.total,power.draw,power.limit,temperature.gpu`.

## Files

All CSV files except `*with-header.csv` use `--format=csv,noheader,nounits`.

| File | How it was captured |
|---|---|
| `*_version.txt` | `nvidia-smi --version` and the GPU list. |
| `*_idle.csv`, `*_4gpu-idle.csv` | One snapshot with no GPU load (utilization 0). |
| `*_with-header.csv`, `*_4gpu-with-header.csv` | One snapshot with `--format=csv,nounits` (header row with units). The 595 file was taken under load, the 570 file at idle. |
| `*_na-sample.csv`, `*_4gpu-na-sample.csv` | One snapshot of the query plus `fan.speed`, which reads `[N/A]` on a T4 (11 columns). |
| `nvidia-smi_595.112.13_load-stream.csv` | `-lms 250` for 30 s under a constant torch matmul load (utilization stays 100; power and temperature move). |
| `nvidia-smi_595.112.13_ramp-stream.csv` | `-lms 250` for 30 s: idle, then about 10 s of load, then idle again (utilization 0 -> 100 -> 74 -> 0). One row reports `power.draw` 93.32 W above `power.limit` 70 W, so the parser must not reject such values. |
| `nvidia-smi_570.133.20_4gpu-load-stream.csv` | `-lms 250` for 30 s with the torch load on GPU 0 only. Each tick prints four rows in index order 0, 1, 2, 3. GPU 0 goes 0 -> 9 -> 100 while the load starts; GPUs 1-3 stay at 0. |
| `*_interval-probe.txt` | Median delta of the `timestamp` column for each requested interval, measured on GPU 0. |

`tools/capture-nvidia-smi-fixtures.sh` produced every file except `nvidia-smi_595.112.13_ramp-stream.csv` and the 10/20/30 ms lines of the interval probes.

- For driver 595 the script ran twice. `*_idle.csv` comes from the run without `--load`, because that version of the script started the load before the idle snapshot. The other files come from the `--load` run. The ramp stream was captured by hand with the same query and format.
- For driver 570 the script already took the idle snapshot before starting the load. The 4gpu idle, with-header and na-sample files come from the run without `--load`, and the load stream and interval probe from the `--load` run.

## Findings for #0057

- `-lms` is honored down to at least 10 ms on both drivers. Each interval comes out 1 to 2 ms longer than requested (for example 51 ms for 50 ms, 1002 ms for `-l 1`), so the stream slowly drifts against a fixed sampling clock.
- Drivers 570 and 595 print the same header row and the same 10 columns for the Tier 1 query, with the same number formats.
- On a multi-GPU host each tick prints one row per GPU, in index order.
- An unknown query field prints `Field "<name>" is not a valid field to query.` and exits with status 2 (both drivers).
