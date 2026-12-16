#!/usr/bin/env bats

load helpers
load helpers.sig-proxy

function teardown() {
    if [[ -n "${SIGPROXY_CANCEL_FILE:-}" ]]; then
        : >"$SIGPROXY_CANCEL_FILE"
    fi
    if [[ -n "${SIGPROXY_RELEASE_FILE:-}" ]]; then
        : >"$SIGPROXY_RELEASE_FILE"
    fi
    if [[ -n "${SIGPROXY_PODMAN_PID:-}" ]]; then
        kill -KILL -- "-$SIGPROXY_PODMAN_PID" 2>/dev/null || true
        wait "$SIGPROXY_PODMAN_PID" 2>/dev/null || true
    fi
    if [[ -n "${SIGPROXY_CONTAINER_NAME:-}" ]]; then
        run_podman '?' rm -f -t0 --ignore "$SIGPROXY_CONTAINER_NAME" >/dev/null
    fi

    unset SIGPROXY_CANCEL_FILE SIGPROXY_RELEASE_FILE \
        SIGPROXY_PODMAN_PID SIGPROXY_CONTAINER_NAME

    basic_teardown
}

# Each of the tests below does some setup, then invokes the helper from helpers.sig-proxy.bash.
@test "podman sigproxy test: run" {
    # We're forced to use $PODMAN because run_podman cannot be backgrounded
    "${PODMAN_CMD[@]}" run -i --name c_run $IMAGE sh -c "$SLEEPLOOP" &
    local kidpid=$!

    _test_sigproxy c_run $kidpid
}

@test "podman sigproxy test: start" {
    run_podman create --name c_start $IMAGE sh -c "$SLEEPLOOP"

    # See above comments regarding $PODMAN and backgrounding
    "${PODMAN_CMD[@]}" start --attach c_start &
    local kidpid=$!

    _test_sigproxy c_start $kidpid
}

@test "podman sigproxy test: attach" {
    run_podman run -d --name c_attach $IMAGE sh -c "$SLEEPLOOP"

    # See above comments regarding $PODMAN and backgrounding
    "${PODMAN_CMD[@]}" attach c_attach &
    local kidpid=$!

    _test_sigproxy c_attach $kidpid
}

@test "podman sigproxy isolates runtime kill from process-group SIGHUP" {
    skip_if_remote "the runtime is run on the server for remote clients"

    run_podman info --format '{{ .Host.OCIRuntime.Path }}'
    local runtime_path="$output"
    local runtime_wrapper="$PODMAN_TMPDIR/runtime-wrapper"
    local signal_dir="$PODMAN_TMPDIR/signals"
    SIGPROXY_RELEASE_FILE="$PODMAN_TMPDIR/release-first-kill"
    SIGPROXY_CANCEL_FILE="$PODMAN_TMPDIR/cancel-runtime-wrapper"
    local first_kill_started="$PODMAN_TMPDIR/first-kill-started"
    SIGPROXY_CONTAINER_NAME="c-sigproxy-hup-$(safename)"
    local podman_stdout="$PODMAN_TMPDIR/podman.stdout"
    local podman_stderr="$PODMAN_TMPDIR/podman.stderr"

    ln -s "$runtime_path" "$PODMAN_TMPDIR/real-runtime"
    cat >"$runtime_wrapper" <<'EOF'
#!/bin/sh
runtime_dir=${0%/*}
first_kill_started="$runtime_dir/first-kill-started"
release_first_kill="$runtime_dir/release-first-kill"
cancel_runtime_wrapper="$runtime_dir/cancel-runtime-wrapper"
first_signal="$runtime_dir/signals/first-signal"

for arg; do
	if [ "$arg" = kill ]; then
		if [ ! -e "$first_kill_started" ]; then
			: >"$first_kill_started"
			while [ ! -e "$release_first_kill" ]; do sleep 0.1; done
		else
			while [ ! -e "$first_signal" ] && [ ! -e "$cancel_runtime_wrapper" ]; do sleep 0.1; done
		fi
	fi
done

exec "$runtime_dir/real-runtime" "$@"
EOF
    chmod +x "$runtime_wrapper"

    mkdir "$signal_dir"
    local container_command="trap 'printf x >> /signals/received; if [ -e /signals/first-signal ]; then exit 0; fi; : > /signals/first-signal' HUP; printf ready > /signals/ready; while :; do sleep 0.1; done"

    # Job control puts this background Podman process in its own process group,
    # so the synthetic terminal hangup cannot signal BATS or its test runner.
    set -m
    "${PODMAN_CMD[@]}" $_PODMAN_TEST_OPTS run \
        --runtime "$runtime_wrapper" --rm -i --name "$SIGPROXY_CONTAINER_NAME" \
        -v "$signal_dir:/signals:Z" "$IMAGE" sh -c "$container_command" \
        </dev/null >"$podman_stdout" 2>"$podman_stderr" &
    SIGPROXY_PODMAN_PID=$!
    set +m

    wait_for_file "$signal_dir/ready" 30
    kill -HUP "$SIGPROXY_PODMAN_PID"
    wait_for_file "$first_kill_started" 30
    kill -HUP -- "-$SIGPROXY_PODMAN_PID"
    : >"$SIGPROXY_RELEASE_FILE"

    local retries=300
    local process_state
    while :; do
        process_state=$(ps -o stat= -p "$SIGPROXY_PODMAN_PID" 2>/dev/null || true)
        if [[ -z "$process_state" || "$process_state" =~ ^[[:space:]]*Z ]]; then
            break
        fi
        retries=$((retries - 1))
        if [[ $retries -eq 0 ]]; then
            die "Podman did not exit after forwarding SIGHUP"
        fi
        sleep 0.1
    done

    local podman_status=0
    wait "$SIGPROXY_PODMAN_PID" || podman_status=$?
    SIGPROXY_PODMAN_PID=
    if [[ $podman_status -ne 0 ]]; then
        cat "$podman_stdout" "$podman_stderr" >&2
    fi
    is "$podman_status" "0" "podman run exits after forwarding SIGHUP"
    is "$(cat "$signal_dir/received" 2>/dev/null)" "xx" "container received both SIGHUPs"

    run_podman ps -a --filter "name=$SIGPROXY_CONTAINER_NAME" --format '{{.Names}}'
    is "$output" "" "--rm removes the container after SIGHUP"
}

@test "podman sigproxy test: exec" {
    local cname=c-exec-$(safename)
    run_podman run -d --name $cname $IMAGE top

    # sleep 97 is spawned by the exec'd shell, so both share a process group
    # and signalling it must take down both.
    # See above comments regarding $PODMAN and backgrounding.
    # SIGTERM, not SIGINT: shells ignore SIGINT in background jobs.
    "${PODMAN_CMD[@]}" exec $cname sh -c 'sleep 97 & sleep 98' &
    local kidpid=$!

    # Wait for both to come up
    local timeout=10
    while :;do
          sleep 0.5
          run_podman top $cname args
          if [[ "$output" =~ "sleep 97" ]] && [[ "$output" =~ "sleep 98" ]]; then
              break
          fi
          timeout=$((timeout - 1))
          if [[ $timeout -eq 0 ]]; then
              die "Timed out waiting for exec'd processes to start"
          fi
    done

    kill -TERM $kidpid
    local exec_status=0
    wait $kidpid || exec_status=$?
    # 128 + SIGTERM(15): the exec'd shell died from the forwarded signal,
    # not from some other error.
    is "$exec_status" "143" "podman exec exit status reflects SIGTERM"

    # Neither may outlive the exec. A dead child lingers as "[sleep]", so
    # match full command lines.
    timeout=20
    while :;do
          sleep 0.5
          run_podman top $cname args
          if [[ ! "$output" =~ "sleep 9" ]]; then
              break
          fi
          timeout=$((timeout - 1))
          if [[ $timeout -eq 0 ]]; then
              die "Timed out waiting for exec'd processes to be signalled"
          fi
    done

    run_podman rm -f -t0 $cname
}

# vim: filetype=sh
