#!/usr/bin/env sh
# Benchmark starting many `podman exec -t` sessions, normal vs `--no-session`,
# sequentially and concurrently. See README.md for the environment variables.
#
# The OCI runtime allocates the TTY regardless of the client's stdin, so this
# runs fine under hyperfine without a real terminal.
source ./helpers.bash

NUM_EXEC=${NUM_EXEC:-$NUM_CONTAINERS}
BENCH_RUNS=${BENCH_RUNS:-10}

ctr="exec-bench"

echo_bold "---------------------------------------------------"
echo_bold "... comparing '$ENGINE_A exec -t' with '$ENGINE_A exec -t --no-session' (TTY)"
echo_bold "... cleaning up previous containers and pulling $IMAGE"
$ENGINE_A system prune -f > /dev/null
$ENGINE_A pull $IMAGE -q > /dev/null

echo_bold "... starting benchmark container '$ctr'"
$ENGINE_A rm -f $ctr > /dev/null 2>&1 || true
$ENGINE_A create --name=$ctr $IMAGE top > /dev/null
$ENGINE_A start $ctr > /dev/null

# Each session runs `true` so it starts and exits immediately, isolating
# session-startup cost. stdout is discarded; stderr is left visible to surface
# any failures.
seq_a="for i in \$(seq 1 $NUM_EXEC); do $ENGINE_A exec -t $ctr true > /dev/null; done"
seq_b="for i in \$(seq 1 $NUM_EXEC); do $ENGINE_A exec -t --no-session $ctr true > /dev/null; done"
conc_a="for i in \$(seq 1 $NUM_EXEC); do $ENGINE_A exec -t $ctr true > /dev/null & done; wait"
conc_b="for i in \$(seq 1 $NUM_EXEC); do $ENGINE_A exec -t --no-session $ctr true > /dev/null & done; wait"

echo_bold ""
echo_bold "Start $NUM_EXEC exec -t sessions sequentially (normal vs --no-session)"
hyperfine --warmup 3 --runs $BENCH_RUNS \
    "$seq_a" \
    "$seq_b"

echo_bold ""
echo_bold "Start $NUM_EXEC exec -t sessions concurrently (normal vs --no-session)"
hyperfine --warmup 3 --runs $BENCH_RUNS \
    "$conc_a" \
    "$conc_b"

# Clean up
$ENGINE_A rm -f $ctr > /dev/null 2>&1 || true
$ENGINE_A system prune -f > /dev/null
