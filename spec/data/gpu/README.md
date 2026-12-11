# nvidia-smi fixtures

Real `nvidia-smi` output for the GPU integration (#0057), captured for #0066.
The mock `nvidia-smi` stub used by the pytest suite replays these files.

## Capture environment

- AWS `g4dn.xlarge` (1x Tesla T4), ap-northeast-1, captured 2026-12-11.
- AMI: Deep Learning OSS Nvidia Driver AMI GPU PyTorch 2.12 (Ubuntu 24.04) 20261205.
- NVIDIA driver 595.112.13, CUDA 13.2 (see `*_version.txt`).
- Query fields (Tier 1, must match #0057's invocation):
  `index,name,uuid,utilization.gpu,utilization.memory,memory.used,memory.total,power.draw,power.limit,temperature.gpu`.

## Files

All CSV files except `*_with-header.csv` use `--format=csv,noheader,nounits`.

| File | How it was captured |
|---|---|
| `*_version.txt` | `nvidia-smi --version` and the GPU list. |
| `*_idle.csv` | One snapshot with no GPU load (utilization 0). |
| `*_with-header.csv` | One snapshot with `--format=csv,nounits` (header row with units), under load. |
| `*_na-sample.csv` | One snapshot of the query plus `fan.speed`, which reads `[N/A]` on a T4 (11 columns). |
| `*_load-stream.csv` | `-lms 250` for 30 s under a constant torch matmul load (utilization stays 100; power and temperature move). |
| `*_ramp-stream.csv` | `-lms 250` for 30 s: idle, then about 10 s of load, then idle again (utilization 0 -> 100 -> 74 -> 0). One row reports `power.draw` 93.32 W above `power.limit` 70 W, so the parser must not reject such values. |
| `*_interval-probe.txt` | Median delta of the `timestamp` column for each requested interval. |

`tools/capture-nvidia-smi-fixtures.sh` produced every file except `*_ramp-stream.csv` and the 10/20/30 ms lines of the interval probe. Two runs were made: `*_idle.csv` comes from a run without `--load`, and the other files from a run with `--load`, because `--load` starts the load before the idle snapshot. The ramp stream was captured by hand with the same query and format.

## Findings for #0057

- `-lms` is honored down to at least 10 ms on this driver. Each interval comes out about 1 ms longer than requested (for example 51 ms for 50 ms, 1002 ms for `-l 1`), so the stream slowly drifts against a fixed sampling clock.
- An unknown query field prints `Field "<name>" is not a valid field to query.` and exits with status 2.
