# ORCA-bench environment

ORCA-bench runs on Harbor 0.20.0 and o11y-bench on Harbor 0.24.0, so ORCA-bench has its own `uv` project here.
The adapter code is in `../observebase_bench/orca.py` and `../observebase_bench/orca_agent.py`, and `run-orca.sh` puts it on `PYTHONPATH`.
`run-orca.sh` is modified from `run_harbor_cached.sh` of [ORCA-bench](https://github.com/ORCA-bench/ORCA-bench), which is licensed under Apache-2.0, as [`NOTICE`](../../NOTICE) records.

`run-orca.sh` calls `patch-harbor.sh`, which changes one line of the installed Harbor.
At the end of a trial, Harbor 0.20.0 hashes the whole task folder, and the patch leaves out `.trials/`, where ORCA-bench keeps the data of running trials.
ORCA-bench's own setup steps ask for the same patch.
Remove the script when ORCA-bench moves to a Harbor version that skips that folder.

The snapshot image is about 50 GB, and `run-orca.sh` extracts it to `~/.cache/sre-snapshot-cache`.
To change the image or the folder, set `SNAPSHOT_IMAGE` or `SNAPSHOT_CACHE_ROOT`.
Each trial runs the whole demo shop, so run one trial at a time.
