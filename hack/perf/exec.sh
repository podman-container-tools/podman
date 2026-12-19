#!/usr/bin/env sh
# Benchmark starting many `podman exec` sessions, normal vs `--no-session`,
# sequentially and concurrently, without and with a TTY (`-t`). See README.md
# for the environment variables.
#
# `podman exec -t` does not need a real terminal on the client side, so the
# TTY benchmarks run fine under hyperfine.
source ./helpers.bash

NUM_EXEC=${NUM_EXEC:-$NUM_CONTAINERS}
BENCH_RUNS=${BENCH_RUNS:-10}
EXEC_TTY=${EXEC_TTY:-both}

case "$EXEC_TTY" in
false) tty_flags="--tty=false" ;;
true) tty_flags="--tty=true" ;;
both) tty_flags="--tty=false --tty=true" ;;
*)
    echo "EXEC_TTY must be false, true, or both (got '$EXEC_TTY')" >&2
    exit 1
    ;;
esac

ctr="exec-bench"

echo_bold "---------------------------------------------------"
echo_bold "... comparing '$ENGINE_A exec' with '$ENGINE_A exec --no-session'"
echo_bold "... cleaning up previous containers and pulling $IMAGE"
$ENGINE_A system prune -f > /dev/null
$ENGINE_A pull $IMAGE -q > /dev/null

echo_bold "... starting benchmark container '$ctr'"
$ENGINE_A rm -f $ctr > /dev/null 2>&1 || true
$ENGINE_A create --name=$ctr $IMAGE top > /dev/null
$ENGINE_A start $ctr > /dev/null

for tty in $tty_flags; do
    # Each session runs `true` so it starts and exits immediately, isolating
    # session-startup cost. stdout is discarded; stderr is left visible to
    # surface any failures.
    exec_a="$ENGINE_A exec $tty $ctr true > /dev/null"
    exec_b="$ENGINE_A exec $tty --no-session $ctr true > /dev/null"
    seq_a="for i in \$(seq 1 $NUM_EXEC); do $exec_a; done"
    seq_b="for i in \$(seq 1 $NUM_EXEC); do $exec_b; done"
    conc_a="for i in \$(seq 1 $NUM_EXEC); do $exec_a & done; wait"
    conc_b="for i in \$(seq 1 $NUM_EXEC); do $exec_b & done; wait"

    echo_bold ""
    echo_bold "Start $NUM_EXEC exec $tty sessions sequentially (normal vs --no-session)"
    hyperfine --warmup 3 --runs $BENCH_RUNS \
        "$seq_a" \
        "$seq_b"

    echo_bold ""
    echo_bold "Start $NUM_EXEC exec $tty sessions concurrently (normal vs --no-session)"
    hyperfine --warmup 3 --runs $BENCH_RUNS \
        "$conc_a" \
        "$conc_b"
done

# Clean up
$ENGINE_A rm -f $ctr > /dev/null 2>&1 || true
$ENGINE_A system prune -f > /dev/null
