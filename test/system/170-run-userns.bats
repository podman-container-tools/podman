#!/usr/bin/env bats   -*- bats -*-
# shellcheck disable=SC2096
#
# Tests for podman build
#

load helpers

function _require_crun() {
    runtime=$(podman_runtime)
    if [[ $runtime != "crun" ]]; then
        skip "runtime is $runtime; keep-groups requires crun"
    fi
}

# bats test_tags=ci:parallel
@test "podman --group-add keep-groups while in a userns" {
    skip_if_rootless "chroot is not allowed in rootless mode"
    skip_if_remote "--group-add keep-groups not supported in remote mode"
    _require_crun
    run chroot --groups 1234 / ${PODMAN} run --rm --uidmap 0:200000:5000 --group-add keep-groups $IMAGE id
    is "$output" ".*65534(nobody)" "Check group leaked into user namespace"
}

# bats test_tags=ci:parallel
@test "podman --group-add keep-groups while not in a userns" {
    skip_if_rootless "chroot is not allowed in rootless mode"
    skip_if_remote "--group-add keep-groups not supported in remote mode"
    _require_crun
    run chroot --groups 1234,5678 / ${PODMAN} run --rm --group-add keep-groups $IMAGE id
    is "$output" ".*1234" "Check group leaked into container"
}

# bats test_tags=ci:parallel
@test "podman --group-add without keep-groups while in a userns" {
    skip_if_rootless "chroot is not allowed in rootless mode"
    skip_if_remote "--group-add keep-groups not supported in remote mode"
    run chroot --groups 1234,5678 / ${PODMAN} run --rm --uidmap 0:200000:5000 --group-add 457 $IMAGE id
    is "$output" ".*457" "Check group leaked into container"
}

# bats test_tags=ci:parallel
@test "rootful pod with custom ID mapping" {
    skip_if_rootless "does not work rootless - rootful feature"
    random_pod_name=p_$(safename)
    run_podman pod create --uidmap 0:200000:5000 --name=$random_pod_name
    run_podman pod start $random_pod_name
    run_podman pod inspect --format '{{.InfraContainerID}}' $random_pod_name
    run_podman inspect --format '{{.HostConfig.IDMappings.UIDMap}}' $output
    is "$output" ".*0:200000:5000" "UID Map Successful"

    # Clean up
    run_podman pod rm $random_pod_name
}

# bats test_tags=ci:parallel
@test "podman --remote --group-add keep-groups " {
    if ! is_remote; then
        skip "this test only meaningful under podman-remote"
    fi

    run_podman 125 run --rm --group-add keep-groups $IMAGE id
    is "$output" ".*not supported in remote mode" "Remote check --group-add keep-groups"
}

# bats test_tags=ci:parallel
@test "podman --group-add without keep-groups " {
    run_podman run --rm --group-add 457 $IMAGE id
    is "$output" ".*457" "Check group leaked into container"
}

# bats test_tags=ci:parallel
@test "podman --group-add keep-groups plus added groups " {
    run_podman 125 run --rm --group-add keep-groups --group-add 457 $IMAGE id
    is "$output" ".*the '--group-add keep-groups' option is not allowed with any other --group-add options" "Check group leaked into container"
}

# CANNOT BE PARALLELIZED: userns=auto, rootless, => not enough unused IDs in user namespace
@test "podman userns=auto in config file" {
    skip_if_remote "userns=auto is set on the server"

    if is_rootless; then
        grep -E -q "^$(id -un):" /etc/subuid || skip "no IDs allocated for current user"
    else
        grep -E -q "^containers:" /etc/subuid || skip "no IDs allocated for user 'containers'"
    fi

    cat > $PODMAN_TMPDIR/userns_auto.conf <<EOF
[containers]
userns="auto"
EOF
    # First make sure a user namespace is created
    CONTAINERS_CONF_OVERRIDE=$PODMAN_TMPDIR/userns_auto.conf run_podman run -d $IMAGE sleep infinity
    cid=$output

    run_podman inspect --format '{{.HostConfig.UsernsMode}}' $cid
    is "$output" "private" "Check that a user namespace was created for the container"

    run_podman rm -t 0 -f $cid

    # Then check that the main user is not mapped into the user namespace
    CONTAINERS_CONF_OVERRIDE=$PODMAN_TMPDIR/userns_auto.conf run_podman 0 run --rm $IMAGE awk '{if($2 == "0"){exit 1}}' /proc/self/uid_map /proc/self/gid_map
}

# CANNOT BE PARALLELIZED: userns=auto, rootless, => not enough unused IDs in user namespace
@test "podman userns=auto and secrets" {
    ns_user="containers"
    if is_rootless; then
        ns_user=$(id -un)
    fi
    grep -E -q "${ns_user}:" /etc/subuid || skip "no IDs allocated for user ${ns_user}"
    test_name="test_$(random_string 12)"
    secret_file=$PODMAN_TMPDIR/secret$(random_string 12)
    secret_content=$(random_string)
    echo ${secret_content} > ${secret_file}
    run_podman secret create ${test_name} ${secret_file}
    run_podman run --rm --secret=${test_name} --userns=auto:size=1000 $IMAGE cat /run/secrets/${test_name}
    is "$output" "$secret_content" "Secrets should work with user namespace"
    run_podman secret rm ${test_name}
}

# bats test_tags=ci:parallel
@test "podman userns=nomap" {
    if is_rootless; then
        ns_user=$(id -un)
        baseuid=$(grep -E "${ns_user}:" /etc/subuid | cut -f2 -d:)
        test ! -z ${baseuid} ||  skip "no IDs allocated for user ${ns_user}"

        test_name="test_$(random_string 12)"
        run_podman run -d --userns=nomap $IMAGE sleep 100
        cid=${output}
        run_podman top ${cid} huser
        is "${output}" "HUSER.*${baseuid}" "Container should start with baseuid from /etc/subuid not user UID"
        run_podman rm -t 0 --force ${cid}

        # Verify that running with a non-root user under --userns=nomap does not leak supplementary gid 0
        run_podman run --rm --userns=nomap --user 1000:1000 $IMAGE id -G
        is "${output}" "1000" "Container should only have user's primary group 1000, not gid 0"
    else
        run_podman 125 run -d --userns=nomap $IMAGE sleep 100
        is "${output}" "Error: nomap is only supported in rootless mode" "Container should fail to start since nomap is not supported in rootful mode"
    fi
}

# bats test_tags=ci:parallel
@test "podman userns=keep-id" {
    user=$(id -u)
    run_podman run --rm --userns=keep-id $IMAGE id -u
    is "${output}" "$user" "Container should run as the current user"
}

# bats test_tags=ci:parallel
@test "podman userns=keep-id in a pod" {
    user=$(id -u)
    run_podman pod create --name p_$(safename) --userns keep-id
    pid=$output
    run_podman run --rm --pod $pid $IMAGE id -u
    is "${output}" "$user" "Container should run as the current user"
    run_podman pod rm $pid
}

# CANNOT BE PARALLELIZED: userns=auto, rootless, => not enough unused IDs in user namespace
@test "podman userns=auto with id mapping" {
    skip_if_not_rootless
    skip_if_remote
    run_podman unshare awk '{if(NR == 2){print $2}}' /proc/self/uid_map
    first_id=$output
    mapping=1:@$first_id:1
    run_podman run --rm --userns=auto:uidmapping=$mapping $IMAGE awk '{if($1 == 1){print $2}}' /proc/self/uid_map
    assert "$output" == 1
}

# bats test_tags=ci:parallel
@test "podman current user not mapped in the userns" {
    # both uid and gid not mapped
    run_podman run --rm --uidmap 0:1:1000 $IMAGE true

    # uid not mapped
    run_podman run --rm --uidmap 0:1:1000 --gidmap 0:0:1000 $IMAGE true

    # gid not mapped
    run_podman run --rm --uidmap 0:0:1000 --gidmap 0:1:1000 $IMAGE true
}

# bats test_tags=ci:parallel
@test "podman --userns=ns:<path> join existing user namespace" {
    # Test for issue #27148: --userns=ns:<path> should not add dummy mappings
    local cname="userns_source_$(safename)"

    run_podman run -d --name $cname \
        --userns=keep-id \
        $IMAGE top

    run_podman inspect --format '{{.State.Pid}}' $cname
    local pid=$output
    local userns_path="/proc/$pid/ns/user"

    run_podman exec $cname sh -c "readlink /proc/self/ns/user; echo '---'; cat /proc/self/uid_map"
    local expected="$output"

    run_podman run --rm \
        --userns=ns:$userns_path \
        $IMAGE \
        sh -c "readlink /proc/self/ns/user; echo '---'; cat /proc/self/uid_map"
    local output="$output"

    assert "$expected" == "$output" "User namespace identifiers and UID mappings should match"

    run_podman rm -f $cname
}

# CANNOT BE PARALLELIZED: userns=auto, rootless, => not enough unused IDs in user namespace
@test "podman :O overlay volume in a userns that does not map the storage owner" {
    # An overlay volume (:O) must be read-write inside a userns that does not
    # map the storage owner.  See containers/crun#2212.
    skip_if_rootless "storage is not owned by an unmapped user when rootless"
    grep -E -q "^containers:" /etc/subuid || skip "no IDs allocated for user 'containers'"

    local volname="myvol_$(random_string)"
    run_podman volume create $volname

    run_podman run --rm -v $volname:/vol $IMAGE sh -c "echo lower > /vol/lower.txt"

    # The lower content must be readable and writes (to the upper dir) must work.
    run_podman run --rm --userns=auto -v $volname:/mnt:O $IMAGE sh -c \
        "cat /mnt/lower.txt; echo upper > /mnt/new.txt && cat /mnt/new.txt"
    assert "$output" =~ "lower" "overlay lower is readable under userns"
    assert "$output" =~ "upper" "overlay upper is writable under userns"

    # Writes are ephemeral: the named volume itself is untouched.
    run_podman run --rm -v $volname:/vol $IMAGE ls /vol
    assert "$output" = "lower.txt" "writes to a :O overlay do not leak into the volume"

    run_podman volume rm $volname
}

function _rootless_netns_refcount() {
    cat "$1" 2>/dev/null || echo "gone"
}

# Wait until the ref-count file contains the expected value.
function _wait_rootless_netns_refcount() {
    local file=$1
    local want=$2
    local tries=20
    while [[ $tries -gt 0 ]]; do
        if [[ "$(_rootless_netns_refcount "$file")" == "$want" ]]; then
            return 0
        fi
        sleep 0.5
        tries=$((tries - 1))
    done
    die "rootless netns ref-count: expected $want, got $(_rootless_netns_refcount "$file")"
}

# CANNOT BE PARALLELIZED: checks the ref-count of the shared rootless netns
@test "podman rootless netns survives SIGKILL of the userns container that created it" {
    # https://github.com/containers/podman/issues/30454
    skip_if_not_rootless
    skip_if_remote "rootless netns is local to the podman process"

    local netname="net-$(safename)"
    local creator="creator-$(safename)"
    local sibling="sibling-$(safename)"

    run_podman info --format '{{.Store.RunRoot}}'
    local refcount_file="$output/networks/rootless-netns/ref-count"

    local base=0
    if [[ -e $refcount_file ]]; then
        base=$(< "$refcount_file")
    fi

    run_podman network create $netname

    # The current user is not mapped in the userns of these containers,
    # conmon is started in an intermediate mount namespace.
    run_podman run -d --name $creator --network $netname \
        --uidmap 0:1000:10000 --gidmap 0:1000:10000 $IMAGE top
    run_podman run -d --name $sibling --network $netname \
        --uidmap 0:1000:10000 --gidmap 0:1000:10000 $IMAGE top
    _wait_rootless_netns_refcount "$refcount_file" $((base + 2))

    run_podman inspect --format '{{.State.Pid}}' $creator
    kill -9 $output

    # The cleanup process started by conmon must only drop its own reference.
    _wait_rootless_netns_refcount "$refcount_file" $((base + 1))

    run_podman container inspect --format '{{.State.Running}}' $sibling
    assert "$output" == "true" "sibling container is still running"

    run_podman stop -t 0 $sibling
    assert "$output" == "$sibling" "stopping the sibling works without network errors"

    run_podman rm -f -t 0 $creator $sibling
    run_podman network rm -f $netname
}
