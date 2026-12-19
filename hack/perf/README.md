# A set of scripts to compare the performance of two container engines

Run the scripts via `sudo sh $script.sh`.

WARNING: Running any script will run `systemd prune`.

Use the following environment variables to change the default behavior:
* `ENGINE_A` to set container engine A (default `podman`)
* `ENGINE_B` to set container engine B (default `docker`)
* `RUNS` to change the runs/repetitions of each benchmark (default `100`)
* `NUM_CONTAINERS` to change the number of created containers for some benchmarks (e.g., `ps`) (default `100`)
* `IMAGE` to change the default container image (default `docker.io/library/alpine:latest`)

`exec.sh` is different from the other scripts: instead of comparing two engines, it compares two exec modes of the same engine — normal `podman exec` against the Conmon-free `podman exec --no-session`. `--no-session` is Podman-only, so Docker (`ENGINE_B`) is not used. For each TTY mode (without, then with `-t`), it runs two benchmarks, starting `NUM_EXEC` exec sessions as a batch (sequentially, then concurrently). It uses these extra environment variables:
* `NUM_EXEC` to change the number of exec sessions started per batch (default `NUM_CONTAINERS`, i.e. `100`)
* `BENCH_RUNS` to change the hyperfine repetitions of each batch (default `10`)
* `EXEC_TTY` to only benchmark execs without a TTY (`false`) or with one (`true`) (default `both`)
