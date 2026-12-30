#!/usr/bin/env bats   -*- bats -*-
#
# Tests generated configurations for systemd.
#

load helpers
load helpers.network
load helpers.registry
load helpers.systemd

function setup() {
    skip_if_remote "podman quadlet is not implemented for remote setup yet"
    skip_if_journald_unavailable "Needed for RHEL. FIXME: we might be able to re-enable a subset of tests."

    test -x "$QUADLET" || die "Cannot run quadlet tests without executable \$QUADLET ($QUADLET)"

    basic_setup
}

function teardown() {
    # remove any remaining quadlets from tests
    run_podman quadlet rm --all --recursive -f
    systemctl daemon-reload
    basic_teardown
}

# Helper function to get the systemd install directory based on rootless/root mode
function get_quadlet_install_dir() {
    if is_rootless; then
        # For rootless: $XDG_CONFIG_HOME/containers/systemd or ~/.config/containers/systemd
        local config_home=${XDG_CONFIG_HOME:-$HOME/.config}
        echo "$config_home/containers/systemd"
    else
        # For root: /etc/containers/systemd
        echo "/etc/containers/systemd"
    fi
}

@test "quadlet verb - install, list, rm" {
    # Determine the install directory path based on rootless/root
    local install_dir=$(get_quadlet_install_dir)
    # Create a test quadlet file
    local quadlet_file=$PODMAN_TMPDIR/alpine-quadlet.container
    cat > $quadlet_file <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED CONTAINER; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF
    # Test quadlet install
    run_podman quadlet install $quadlet_file
    # Verify install output contains the quadlet name on a single line
    assert "$output" =~ "alpine-quadlet.container" "install output should contain quadlet name"

    # Count lines in output (should be 1 line with the quadlet name)
    assert "${#lines[@]}" -eq 1 "install output should contain exactly one line"

    # Test quadlet list
    run_podman quadlet list
    assert "$output" =~ "alpine-quadlet.container" "list should contain alpine-quadlet.container"
    assert "$output" =~ "alpine-quadlet.service" "UNIT NAME should be alpine-quadlet.service"

    # Loaded status should be inactive/dead
    assert "$output" =~ "inactive/dead" "loaded status should be 'inactive/dead'"

    assert "$output" =~ "$install_dir/alpine-quadlet.container" "PATH ON DISK must be set and must belong to"

    # Test quadlet ls (alias for list)
    run_podman quadlet ls
    assert "$output" =~ "alpine-quadlet.container" "ls should contain alpine-quadlet.container"
    assert "$output" =~ "alpine-quadlet.service" "ls should show alpine-quadlet.service"

    # Test quadlet list with filter
    run_podman quadlet list --filter name=something*
    assert "$output" !~ "alpine-quadlet.container" "filtered list should not contain alpine-quadlet.container"

    # Test quadlet list with matching filter
    run_podman quadlet list --filter name=alpine*
    assert "$output" =~ "alpine-quadlet.container" "matching filter should contain alpine-quadlet.container"

    # Test quadlet list with status filter
    run_podman quadlet list --filter status=inactive/dead
    assert "$output" =~ "alpine-quadlet.container" "status filter should contain alpine-quadlet.container"

    # Test quadlet list with non-matching status filter
    run_podman quadlet list --filter status=running
    assert "$output" !~ "alpine-quadlet.container" "non-matching status filter should not contain alpine-quadlet.container"

    # Test quadlet print
    run_podman quadlet print alpine-quadlet.container
    assert "$output" == "$(<$quadlet_file)" "print output matches quadlet file"

    # Test quadlet cat
    run_podman quadlet cat alpine-quadlet.container
    assert "$output" == "$(<$quadlet_file)" "cat output matches quadlet file"

    # Test quadlet rm
    run_podman quadlet rm alpine-quadlet.container
    # Verify remove output contains the quadlet name on a single line
    assert "$output" =~ "alpine-quadlet.container" "remove output should contain quadlet name"

    # Count lines in output (should be 1 line with the quadlet name)
    assert "${#lines[@]}" -eq 1 "remove output should contain exactly one line"

    # Verify removal
    run_podman quadlet list
    assert "$output" !~ "alpine-quadlet.container" "list should not contain removed container"
}

@test "quadlet verb - exists" {
    local quadlet_name=qexists-$(safename).container
    local quadlet_file=$PODMAN_TMPDIR/$quadlet_name
    cat > $quadlet_file <<EOF
[Container]
Image=$IMAGE
EOF

    run_podman 1 quadlet exists $quadlet_name

    run_podman quadlet install $quadlet_file
    run_podman quadlet exists $quadlet_name

    run_podman 125 quadlet exists $quadlet_name.badext
    assert "$output" =~ "not a supported quadlet file type" "unsupported extension is an error"

    run_podman 125 quadlet exists ${quadlet_name%.container}
    assert "$output" =~ "not a supported quadlet file type" "name without extension is an error"

    run_podman quadlet rm $quadlet_name
    run_podman 1 quadlet exists $quadlet_name
}

@test "quadlet verb - list shows Pod column for container with Pod=" {
    local base=qpodlist-$(safename)
    local pod_unit=${base}.pod
    local ctr_unit=${base}-ctr.container
    local pod_file=$PODMAN_TMPDIR/$pod_unit
    local ctr_file=$PODMAN_TMPDIR/$ctr_unit

    cat > $pod_file <<EOF
[Pod]
PodName=$base
EOF
    cat > $ctr_file <<EOF
[Container]
Image=$IMAGE
Pod=$pod_unit
EOF

    run_podman quadlet install $pod_file
    run_podman quadlet install $ctr_file

    run_podman quadlet list --noheading --filter name=$ctr_unit --format '{{.Name}} {{.Pod}}'
    assert "$output" == "$ctr_unit $pod_unit" "Pod column should match Pod= quadlet filename"

    run_podman quadlet list --noheading --filter pod=$pod_unit
    assert "$output" =~ "$ctr_unit" "pod filter should match container quadlet"

    run_podman quadlet list --noheading --filter "pod=nomatch-${base}*"
    assert "$output" !~ "$ctr_unit" "pod filter should exclude non-matching Pod="

    run_podman quadlet rm $ctr_unit $pod_unit
}

@test "quadlet verb - list shows empty Pod when Pod= is absent" {
    local base=qnopod-$(safename)
    local ctr_unit=${base}.container
    local ctr_file=$PODMAN_TMPDIR/$ctr_unit

    cat > $ctr_file <<EOF
[Container]
Image=$IMAGE
EOF

    run_podman quadlet install $ctr_file

    run_podman quadlet list --noheading --filter name=$ctr_unit --format '{{.Pod}}'
    assert "$output" == "" "Pod field should be empty when Pod= is not in the quadlet"

    run_podman quadlet rm $ctr_unit
}

@test "quadlet verb - install, list, print, rm - template" {
    # Determine the install directory path based on rootless/root
    local install_dir
    install_dir=$(get_quadlet_install_dir)
    # Create a test quadlet file
    local quadlet_name_without_extension="templated-quadlet@"
    local quadlet_name=${quadlet_name_without_extension}.container
    local quadlet_unit_name=${quadlet_name_without_extension}.service
    local quadlet_instance_name=${quadlet_name_without_extension}instance.service
    local quadlet_file=$PODMAN_TMPDIR/$quadlet_name
    cat > "$quadlet_file" <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED CONTAINER; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF
    # Test quadlet install
    run_podman quadlet install "$quadlet_file"
    assert "$output" =~ "$quadlet_name" "install output should contain quadlet name"

    # Test quadlet list
    run_podman quadlet list --filter status='loaded template'
    assert "$output" =~ "$quadlet_name" "list should contain $quadlet_name"
    assert "$output" =~ "$quadlet_unit_name" "UNIT NAME should be $quadlet_unit_name"
    assert "$output" =~ "loaded template" "STATUS should be 'loaded template'"
    assert "$output" =~ "$install_dir/$quadlet_name" "PATH ON DISK should show the quadlet file path"

    # Test quadlet print
    run_podman quadlet print "$quadlet_name"
    assert "$output" == "$(<"$quadlet_file")" "print output matches quadlet file"

    # Regenerate the service manually, otherwise PODMAN path is not set correctly in CI
    QUADLET_UNIT_DIRS="$install_dir" run \
        timeout --foreground -v --kill=10 $PODMAN_TIMEOUT \
        $QUADLET $_DASHUSER $UNIT_DIR
    assert $status -eq 0 "Failed to regenerate the service manually"
    systemctl daemon-reload

    # Instantiate the template
    systemctl_start "$quadlet_instance_name"

    # Test quadlet rm without --force (should fail)
    run_podman 125 quadlet rm "$quadlet_name"
    assert "$output" =~ "$quadlet_instance_name" "error message should contain running instance name"
    assert "$output" =~ "quadlet is running" "error message should contain the explanation"
    # Verify template was not removed
    run_podman quadlet list
    assert "$output" =~ "$quadlet_name" "list should contain template"

    # Test quadlet rm with --force (should succeed)
    run_podman quadlet rm --force "$quadlet_name"
    assert "$output" =~ "$quadlet_name" "remove output should contain quadlet name"
    # Verify template was removed
    run_podman quadlet list
    assert "$output" !~ "$quadlet_name" "list should not contain removed template"

    # Check that removing template also works without --force when there are no running instances
    run_podman quadlet install "$quadlet_file"
    assert "$output" =~ "$quadlet_name" "install output should contain quadlet name"
    run_podman quadlet rm "$quadlet_name"
    assert "$output" =~ "$quadlet_name" "remove output should contain quadlet name"
    # Verify template was removed
    run_podman quadlet list
    assert "$output" !~ "$quadlet_name" "list should not contain removed template"
}

@test "quadlet verb - rm units that are active but not running" {
    # A container quadlet whose unit is Type=oneshot with
    # RemainAfterExit=yes stays in the "active/exited" state after the
    # container exits. Such a unit is still active: `quadlet rm` without
    # --force must refuse to remove it, and `quadlet rm --force` must stop
    # it before removing the file.
    local quadlet_name="exited-quadlet-$(safename).container"
    local quadlet_unit_name
    quadlet_unit_name=$(quadlet_to_service_name "$quadlet_name")
    local quadlet_file=$PODMAN_TMPDIR/$quadlet_name
    cat > "$quadlet_file" <<EOF
[Container]
Image=$IMAGE

[Service]
Type=oneshot
RemainAfterExit=yes
EOF

    run_podman quadlet install "$quadlet_file"
    assert "$output" =~ "$quadlet_name" "install output should contain quadlet name"

    # Regenerate the service manually, otherwise PODMAN path is not set correctly in CI
    local install_dir
    install_dir=$(get_quadlet_install_dir)
    QUADLET_UNIT_DIRS="$install_dir" run \
        timeout --foreground -v --kill=10 $PODMAN_TIMEOUT \
        $QUADLET $_DASHUSER $UNIT_DIR
    assert $status -eq 0 "Failed to regenerate the service manually"
    systemctl daemon-reload

    systemctl_start "$quadlet_unit_name"

    # Wait for the unit to reach the active/exited state.
    for _ in $(seq 1 30); do
        run_podman quadlet list --filter "status=active/exited"
        if [[ "$output" == *"$quadlet_name"* ]]; then
            break
        fi
        sleep 1
    done
    assert "$output" =~ "$quadlet_name" "unit should be in active/exited state"

    # Removing without --force must be refused, even though the unit is
    # not in the active/running state.
    run_podman 125 quadlet rm "$quadlet_name"
    assert "$output" =~ "$quadlet_name" "error message should contain quadlet name"
    assert "$output" =~ "refusing to remove" "error message should explain the refusal"
    # Verify the quadlet was not removed
    run_podman quadlet list
    assert "$output" =~ "$quadlet_name" "list should contain quadlet after refused removal"

    # Removing with --force must stop the unit and remove the quadlet.
    run_podman quadlet rm --force "$quadlet_name"
    assert "$output" =~ "$quadlet_name" "remove output should contain quadlet name"
    # Verify the quadlet was removed
    run_podman quadlet list
    assert "$output" !~ "$quadlet_name" "list should not contain removed quadlet"

    # Verify --force stopped the unit before removing it.
    run systemctl is-active "$quadlet_unit_name"
    assert "$output" != "active" "unit should no longer be active after forced removal"
}

@test "quadlet verb - install multiple files from directory and remove by app name" {
    # Create a directory for multiple quadlet files
    local app_name="test-app-$(safename)"
    local quadlet_dir="$PODMAN_TMPDIR/$app_name"
    mkdir -p $quadlet_dir

    # Create multiple quadlet files with different configurations
    cat > $quadlet_dir/alpine1.container <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED CONTAINER 1; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    cat > $quadlet_dir/alpine2.container <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED CONTAINER 2; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    cat > $quadlet_dir/nginx.container <<EOF
[Container]
Image=$IMAGE
Environment=FOO1=foo1
Exec=sh -c "echo STARTED NGINX; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    # Without --application should fail
    run_podman 125 quadlet install $quadlet_dir
    assert "$output" =~ "application name cannot be empty when installing from directory" "install from directory without --application must fail with application cannot be empty error message"

    # Test quadlet install with directory
    run_podman quadlet install --application=foo $quadlet_dir

    # Test quadlet list to verify all containers were installed
    run_podman quadlet list
    assert "$output" =~ "alpine1.container" "list should contain alpine1.container"
    assert "$output" =~ "alpine2.container" "list should contain alpine2.container"
    assert "$output" =~ "nginx.container" "list should contain nginx.container"

    # Test quadlet list with filter for alpine containers
    run_podman quadlet list --filter name=alpine*
    assert "$output" =~ "alpine1.container" "filtered list should contain alpine1.container"
    assert "$output" =~ "alpine2.container" "filtered list should contain alpine2.container"
    assert "$output" !~ "nginx.container" "filtered list should not contain nginx.container"

    # Test quadlet print for each container
    run_podman quadlet print alpine1.container
    assert "$output" =~ "Image=$IMAGE" "print should show correct image for alpine1"

    run_podman quadlet print alpine2.container
    assert "$output" =~ "Image=$IMAGE" "print should show correct image for alpine2"

    run_podman quadlet print nginx.container
    assert "$output" =~ "Environment=FOO1=foo1" "print should contain environment for nginx container"

    # Test quadlet rm using one quadlet file name without recursive (should fail)
    run_podman 125 quadlet rm "foo"
    assert "$output" =~ "recursive option is not set" "rm application without --recursive must fail"

    # Test quadlet rm for all containers
    run_podman quadlet rm "foo" --recursive

    # Determine the install directory path based on rootless/root
    local install_dir=$(get_quadlet_install_dir)

    # Verify the application folder should not exists in $install_dir
    if [[ -d "$install_dir/foo" ]]; then
            die "application folder should not exist in install directory $install_dir after removal"
    fi


    # Verify all containers were removed
    run_podman quadlet list
    assert "${#lines[@]}" -ge 1 "list should have at least a header line"
    assert "${lines[0]}" =~ "NAME" "header should include NAME"
    assert "${lines[0]}" =~ "POD" "header should include POD column"
    assert "$output" !~ "alpine1.container" "list should not contain removed quadlets"
}

@test "quadlet verb - install multiple files from directory and remove by file" {
    # Create a directory for multiple quadlet files
    local app_name="test-app-$(safename)"
    local quadlet_dir="$PODMAN_TMPDIR/$app_name"
    mkdir -p $quadlet_dir

    # Create multiple quadlet files with different configurations
    cat > $quadlet_dir/alpine1.container <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED CONTAINER 1; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    cat > $quadlet_dir/alpine2.container <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED CONTAINER 2; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    cat > $quadlet_dir/nginx.container <<EOF
[Container]
Image=$IMAGE
Environment=FOO1=foo1
Exec=sh -c "echo STARTED NGINX; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    mkdir $quadlet_dir/sub
    cat > $quadlet_dir/sub/nginxsub.container <<EOF
[Container]
Image=$IMAGE
Environment=FOO2=foo2
Exec=sh -c "echo STARTED NGINX SUB; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    # Without --application should fail
    run_podman 125 quadlet install $quadlet_dir
    assert "$output" =~ "application name cannot be empty when installing from directory" "install from directory without --application must fail with application cannot be empty error message"

    # Test quadlet install with directory
    run_podman quadlet install --application=foo $quadlet_dir
    assert "$output" =~ "nginxsub.container" "install should list nginxsub that is in a subfolder"

    # Test quadlet list to verify all containers were installed
    run_podman quadlet list
    assert "$output" =~ "alpine1.container" "list should contain alpine1.container"
    assert "$output" =~ "alpine2.container" "list should contain alpine2.container"
    assert "$output" =~ "nginx.container" "list should contain nginx.container"
    assert "$output" =~ "nginxsub.container" "list should contain nginxsub.container"

    # Test quadlet list with filter for alpine containers
    run_podman quadlet list --filter name=alpine*
    assert "$output" =~ "alpine1.container" "filtered list should contain alpine1.container"
    assert "$output" =~ "alpine2.container" "filtered list should contain alpine2.container"
    assert "$output" !~ "nginx.container" "filtered list should not contain nginx.container"
    assert "$output" !~ "nginxsub.container" "filtered list should not contain nginxsub.container"

    # Test quadlet print for each container
    run_podman quadlet print alpine1.container
    assert "$output" =~ "Image=$IMAGE" "print should show correct image for alpine1"

    run_podman quadlet print alpine2.container
    assert "$output" =~ "Image=$IMAGE" "print should show correct image for alpine2"

    run_podman quadlet print nginx.container
    assert "$output" =~ "Environment=FOO1=foo1" "print should contain environment for nginx container"

    run_podman quadlet print nginxsub.container
    assert "$output" =~ "Environment=FOO2=foo2" "print should contain environment for nginxsub container"

    # Test quadlet rm using one quadlet file name without recursive (should fail)
    run_podman 125 quadlet rm "alpine1.container"
    assert "$output" =~ "recursive option is not set" "rm application without --recursive must fail"

    # Test quadlet rm using one quadlet file name with recursive
    run_podman quadlet rm "alpine1.container" --recursive

    # Determine the install directory path based on rootless/root
    local install_dir=$(get_quadlet_install_dir)

    # Verify the application folder should not exists in $install_dir
    if [[ -d "$install_dir/foo" ]]; then
            die "application folder should not exist in install directory $install_dir after removal"
    fi

    # Verify all containers were removed
    run_podman quadlet list
    assert "${#lines[@]}" -ge 1 "list should have at least a header line"
    assert "${lines[0]}" =~ "NAME" "header should include NAME"
    assert "${lines[0]}" =~ "POD" "header should include POD column"
    assert "$output" !~ "alpine1.container" "list should not contain removed quadlets"
}

@test "quadlet verb - install from URL" {
    # Create a directory for multiple quadlet files
    echo READY > $PODMAN_TMPDIR/ready
    local quadlet_dir="$PODMAN_TMPDIR/quadlet_diri_$(safename)"
    mkdir -p $quadlet_dir

    cat > $quadlet_dir/basic.container <<EOF
[Container]
Image=$IMAGE
EOF

    HOST_PORT=$(random_free_port)
    SERVER=http://127.0.0.1:$HOST_PORT

    serverctr="quadletserver-$(safename)"
    run_podman run -d --name $serverctr -p "$HOST_PORT:80" \
               -v $quadlet_dir/basic.container:/var/www/basic.container:Z \
               -v $PODMAN_TMPDIR/ready:/var/www/ready:Z \
               -w /var/www \
               $IMAGE /bin/busybox-extras httpd -f -p 80

    wait_for_port 127.0.0.1 $HOST_PORT
    wait_for_command_output "curl -s -S $SERVER/ready" "READY"
    # Test quadlet install from URL and capture the output
    run_podman quadlet install $SERVER/basic.container
    # Extract just the basename from the full path
    quadlet_name=$(basename "$output")

    # Test quadlet list to verify the container was installed
    run_podman quadlet list
    assert "$output" =~ "$quadlet_name" "list should contain $quadlet_name"

    # Test quadlet print to verify the configuration
    run_podman quadlet print "$quadlet_name"
    assert "$output" == "$(<$quadlet_dir/basic.container)" "print output matches quadlet file"

    # Test quadlet rm
    run_podman quadlet rm "$quadlet_name"

    # Verify removal
    run_podman quadlet list
    assert "$output" !~ "$quadlet_name" "list should not contain removed container"

    run_podman rm -f -t0 $serverctr
}

@test "quadlet verb - install with external file mount" {
    # Create a test.txt file with content
    local test_file=$PODMAN_TMPDIR/test.txt
    mount_content="This is a test file for quadlet mount testing $(random_string)"
    echo $mount_content > $test_file

    # Create a quadlet directory for installation
    local quadlet_dir=$PODMAN_TMPDIR/quadlet-mount-test
    mkdir -p $quadlet_dir

    # Create quadlet file that mounts the external test.txt file
    local quadlet_file=$quadlet_dir/mount-test.container
    cat > $quadlet_file <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED CONTAINER WITH MOUNT; cat /mounted/test.txt; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
Mount=type=bind,source=./test.txt,destination=/test.txt:z
EOF

    # Determine the install directory path based on rootless/root
    local install_dir=$(get_quadlet_install_dir)

    # Test quadlet install with the directory containing the quadlet and test file
    run_podman quadlet install --application=bar $quadlet_dir $test_file

    # Verify the content of the installed test.txt file
    run -0 cat "$install_dir/bar/test.txt"
    assert "$output" == "$mount_content" "installed test.txt should have correct content"

    # Test quadlet list to verify the container was installed
    run_podman quadlet list
    assert "$output" =~ "mount-test.container" "list should contain mount-test.container"

    # Test quadlet print to verify the configuration includes the volume mount
    run_podman quadlet print mount-test.container
    assert "$output" == "$(<$quadlet_file)" "print output matches quadlet file"

    # Test quadlet rm
    run_podman quadlet rm --recursive mount-test.container

    # Verify the test.txt file should not exists in $install_dir
    if [[ -f "$install_dir/bar/test.txt" ]]; then
            die "test.txt file should not exist in install directory $install_dir after removal"
    fi

    # Verify removal
    run_podman quadlet list
    assert "$output" !~ "mount-test.container" "list should not contain removed container"
}

@test "quadlet verb - install with --reload-systemd option" {
    # Create a test quadlet file
    local quadlet_file=$PODMAN_TMPDIR/reload-test-install.container
    cat > $quadlet_file <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED CONTAINER FOR RELOAD TEST; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    # Get the expected service name for the quadlet
    local service_name=$(quadlet_to_service_name "reload-test-install.container")

    # Test quadlet install with --reload-systemd=true (should succeed)
    run_podman quadlet install --reload-systemd=true $quadlet_file
    assert $status -eq 0 "install with --reload-systemd=true should succeed"

    # Verify the quadlet was installed in podman
    run_podman quadlet list
    assert "$output" =~ "reload-test-install.container" "list should contain reload-test-install.container"

    # Verify the systemd unit exists and is loaded after reload
    run systemctl status "$service_name"
    assert $status -eq 3 "systemd unit should exist (inactive/loaded state)"
    assert "$output" =~ "Loaded: loaded" "systemd unit should be loaded"

    # Verify unit can be listed by systemctl
    run systemctl list-unit-files "$service_name"
    assert $status -eq 0 "systemctl should be able to list the unit file"
    assert "$output" =~ "$service_name" "unit file should be listed by systemctl"

    # Remove the quadlet for next test
    run_podman quadlet rm reload-test-install.container

    # Verify systemd unit is removed after quadlet removal
    run systemctl status "$service_name"
    assert $status -eq 4 "systemd unit should not exist after removal"

    # Test quadlet install with --reload-systemd=false (should succeed but systemd may not see it immediately)
    run_podman quadlet install --reload-systemd=false $quadlet_file
    assert $status -eq 0 "install with --reload-systemd=false should succeed"

    # Verify the quadlet was installed in podman
    run_podman quadlet list
    assert "$output" =~ "reload-test-install.container" "list should contain reload-test-install.container after install with --reload-systemd=false"

    # When --reload-systemd=false, systemd might not see the unit immediately
    # But after manual reload, it should be visible
    run systemctl daemon-reload
    run systemctl status "$service_name"
    assert $status -eq 3 "systemd unit should exist after manual daemon-reload"
    assert "$output" =~ "Loaded: loaded" "systemd unit should be loaded after manual reload"

    # Clean up
    run_podman quadlet rm reload-test-install.container
}

# https://github.com/podman-container-tools/podman/issues/30441
@test "quadlet verb - install with --reload-systemd=false does not need systemd" {
    # Rootless podman finds systemd via $XDG_RUNTIME_DIR/systemd/private,
    # which this test hides by changing its value.
    skip_if_not_rootless "test hides systemd via XDG_RUNTIME_DIR, rootless only"

    local install_dir=$(get_quadlet_install_dir)
    local quadlet_name=qnosystemd-$(safename).container
    local quadlet_file=$PODMAN_TMPDIR/$quadlet_name
    cat > $quadlet_file <<EOF
[Container]
Image=$IMAGE
EOF

    # Same runtime dir as usual (symlinks, so podman state is shared)
    # but without systemd's socket, as in a container image build.
    local tmp_run=$PODMAN_TMPDIR/run-nosystemd
    mkdir $tmp_run
    for f in $XDG_RUNTIME_DIR/*; do
        if [[ $(basename $f) != "systemd" ]]; then
            ln -s $f $tmp_run/
        fi
    done

    # A reload needs systemd, so this must fail before installing anything
    XDG_RUNTIME_DIR=$tmp_run run_podman 125 quadlet install --reload-systemd=true $quadlet_file
    assert "$output" =~ "connecting to systemd dbus" "install with --reload-systemd=true needs systemd"
    if [[ -e "$install_dir/$quadlet_name" ]]; then
        die "$quadlet_name should not be installed when systemd is unreachable"
    fi

    # Without a reload, systemd is not needed
    XDG_RUNTIME_DIR=$tmp_run run_podman quadlet install --reload-systemd=false $quadlet_file
    assert "$output" =~ "$quadlet_name" "install output should contain quadlet name"
    run_podman quadlet print $quadlet_name
    assert "$output" == "$(<$quadlet_file)" "installed quadlet matches quadlet file"

    run_podman quadlet rm $quadlet_name
}


@test "quadlet verb - remove with --reload-systemd option" {
    # Create a test quadlet file
    local quadlet_file=$PODMAN_TMPDIR/reload-test-remove.container
    cat > $quadlet_file <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED CONTAINER FOR RELOAD TEST; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    # Get the expected service name for the quadlet
    local service_name=$(quadlet_to_service_name "reload-test-remove.container")

    # Install the quadlet
    run_podman quadlet install $quadlet_file

    # Verify the quadlet was installed in podman
    run_podman quadlet list
    assert "$output" =~ "reload-test-remove.container" "list should contain reload-test-remove.container"

    # Verify the systemd unit exists after installation
    run systemctl status "$service_name"
    assert $status -eq 3 "systemd unit should exist (inactive/loaded state)"
    assert "$output" =~ "Loaded: loaded" "systemd unit should be loaded"

    # Test quadlet remove with --reload-systemd (should succeed and reload systemd)
    run_podman quadlet rm --reload-systemd reload-test-remove.container
    assert $status -eq 0 "remove with --reload-systemd should succeed"

    # Verify the quadlet was removed from podman
    run_podman quadlet list
    assert "$output" !~ "reload-test-remove.container" "list should not contain reload-test-remove.container after removal"

    # Verify the systemd unit is removed after removal with --reload-systemd
    run systemctl status "$service_name"
    assert $status -eq 4 "systemd unit should not exist after removal with --reload-systemd"
}

@test "quadlet verb - list with --format option" {
    # Create a test quadlet file
    local quadlet_file=$PODMAN_TMPDIR/format-test.container
    cat > $quadlet_file <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED CONTAINER FOR FORMAT TEST; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    # Install the quadlet
    run_podman quadlet install $quadlet_file

    # Test default format (should show tabular output)
    run_podman quadlet list
    assert $status -eq 0 "quadlet list should succeed"
    assert "$output" =~ "format-test.container" "default format should contain quadlet name"

    # Test JSON format
    run_podman quadlet list --format json
    assert $status -eq 0 "quadlet list --format json should succeed"
    assert "$output" =~ '"Name".*"format-test.container"' "JSON format should contain name field"
    assert "$output" =~ '"Path"' "JSON format should contain path field"
    assert "$output" =~ '"Status"' "JSON format should contain status field"

    # Test custom Go template format - extract only names
    run_podman quadlet list --format '{{range .}}{{.Name}}{{"\n"}}{{end}}'
    assert $status -eq 0 "quadlet list with custom format should succeed"
    assert "$output" = $'format-test.container' "custom format should show only the name"

    # Test custom Go template format - extract multiple fields
    run_podman quadlet list --format '{{range .}}Name:{{.Name}} Status:{{.Status}}{{"\n"}}{{end}}'
    assert $status -eq 0 "quadlet list with multi-field format should succeed"
    assert "$output" =~ "Name:format-test.container" "multi-field format should show name"
    assert "$output" =~ "Status:" "multi-field format should show status"

    # Test format with specific field extraction
    run_podman quadlet list --format '{{.Name}}'
    assert $status -eq 0 "quadlet list with field format should succeed"
    assert "$output" = $'format-test.container' "field format should extract just the name"

    # Clean up
    run_podman quadlet rm format-test.container
}

@test "quadlet verb - list with --noheading option" {
    run_podman quadlet list
    assert $status -eq 0 "baseline: quadlet list should succeed"
    assert "$output" =~ "^NAME" "baseline: default format should start with a heading"
    assert "${#lines[@]}" -eq 1 "baseline: list with no quadlets should contain exactly one line"

    run_podman quadlet list --noheading
    assert $status -eq 0 "baseline: quadlet list --noheading should succeed"
    assert "$output" == "" "baseline: empty results from quadlet list --noheading"

    # Create a test quadlet file
    local quadlet_file=$PODMAN_TMPDIR/noheading-test.container
    cat > $quadlet_file <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED CONTAINER FOR FORMAT TEST; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    # Install the quadlet
    run_podman quadlet install "$quadlet_file"

    # Test default format (should show tabular output)
    run_podman quadlet list
    assert $status -eq 0 "quadlet list should succeed"
    assert "$output" =~ "^NAME" "default format should start with a heading"
    assert "$output" =~ "noheading-test.container" "default format should contain quadlet name"
    assert "${#lines[@]}" -eq 2 "list output should contain exactly two lines"

    # Test output without heading
    run_podman quadlet list --noheading
    assert $status -eq 0 "quadlet list --noheading should succeed"
    assert "$output" =~ "^noheading-test.container" "noheading should should contain only the quadlet name"
    assert "${#lines[@]}" -eq 1 "list output should contain exactly one line"

    # Clean up
    run_podman quadlet rm noheading-test.container
}

@test "quadlet verb - rm --all and --ignore options" {
    # Create multiple test quadlet files
    local quadlet_file1=$PODMAN_TMPDIR/rm-all-test1.container
    cat > $quadlet_file1 <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED CONTAINER 1; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    local quadlet_file2=$PODMAN_TMPDIR/rm-all-test2.container
    cat > $quadlet_file2 <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED CONTAINER 2; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    local quadlet_file3=$PODMAN_TMPDIR/rm-all-test3.container
    cat > $quadlet_file3 <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED CONTAINER 3; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    # Install all three quadlets
    run_podman quadlet install $quadlet_file1 $quadlet_file2 $quadlet_file3
    assert $status -eq 0 "quadlet install should succeed for all files"

    # Verify all quadlets were installed
    run_podman quadlet list
    assert "$output" =~ "rm-all-test1.container" "list should contain rm-all-test1.container"
    assert "$output" =~ "rm-all-test2.container" "list should contain rm-all-test2.container"
    assert "$output" =~ "rm-all-test3.container" "list should contain rm-all-test3.container"

    # Get the expected service names for systemd verification
    local service_name1=$(quadlet_to_service_name "rm-all-test1.container")
    local service_name2=$(quadlet_to_service_name "rm-all-test2.container")
    local service_name3=$(quadlet_to_service_name "rm-all-test3.container")

    # Verify systemd units exist for all quadlets
    run systemctl status "$service_name1"
    assert $status -eq 3 "systemd unit 1 should exist (inactive/loaded state)"
    assert "$output" =~ "Loaded: loaded" "systemd unit 1 should be loaded"

    run systemctl status "$service_name2"
    assert $status -eq 3 "systemd unit 2 should exist (inactive/loaded state)"
    assert "$output" =~ "Loaded: loaded" "systemd unit 2 should be loaded"

    run systemctl status "$service_name3"
    assert $status -eq 3 "systemd unit 3 should exist (inactive/loaded state)"
    assert "$output" =~ "Loaded: loaded" "systemd unit 3 should be loaded"

    # Test quadlet rm --all (should remove all quadlets)
    run_podman quadlet rm --all
    assert $status -eq 0 "quadlet rm --all should succeed"

    # Verify all quadlets were removed from podman
    run_podman quadlet list
    assert "$output" !~ "rm-all-test1.container" "list should not contain rm-all-test1.container after --all removal"
    assert "$output" !~ "rm-all-test2.container" "list should not contain rm-all-test2.container after --all removal"
    assert "$output" !~ "rm-all-test3.container" "list should not contain rm-all-test3.container after --all removal"

    # Verify all systemd units are removed
    run systemctl status "$service_name1"
    assert $status -eq 4 "systemd unit 1 should not exist after --all removal"

    run systemctl status "$service_name2"
    assert $status -eq 4 "systemd unit 2 should not exist after --all removal"

    run systemctl status "$service_name3"
    assert $status -eq 4 "systemd unit 3 should not exist after --all removal"

    # Test quadlet rm --ignore behavior
    # Try to remove non-existent quadlets without --ignore (should fail with exit code 1)
    run_podman 1 quadlet rm non-existent.container
    assert "$output" =~ "some quadlets could not be removed" "should fail to remove non-existent quadlet without --ignore"

    # Try to remove a non-existent application without --ignore (should fail with exit code 1)
    run_podman 1 quadlet rm non-existent-application
    assert "$output" =~ "some quadlets could not be removed" "should fail to remove non-existent application without --ignore"

    # Try to remove non-existent quadlets with --ignore (should succeed)
    # and print nothing for them
    run_podman quadlet rm --ignore non-existent1.container non-existent2.container
    assert $status -eq 0 "quadlet rm --ignore should succeed even for non-existent quadlets"
    assert "$output" == "" "quadlet rm --ignore should not print non-existent quadlets as removed"

    # --ignore should also apply to non-existent applications
    run_podman quadlet rm --ignore non-existent-application
    assert $status -eq 0 "quadlet rm --ignore should succeed even for non-existent applications"
    assert "$output" == "" "quadlet rm --ignore should not print non-existent applications as removed"

    # --force implies --ignore, so non-existent quadlets should be silently skipped
    run_podman quadlet rm --force non-existent3.container
    assert $status -eq 0 "quadlet rm --force should ignore non-existent quadlets"
    assert "$output" == "" "quadlet rm --force should not print non-existent quadlets as removed"

    # --all must not be combined with quadlet names
    run_podman 125 quadlet rm --all non-existent.container
    assert "$output" =~ "no arguments are needed with --all" "quadlet rm --all should fail when quadlet names are passed"
}

@test "podman quadlet install --replace" {
    # 1. Create a valid "Long" quadlet file with many environment variables
    cat > "$PODMAN_TMPDIR/long.container" <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF
    for i in {1..10}; do echo "Environment=VAR$i=VAL$i" >> "$PODMAN_TMPDIR/long.container"; done

    # 2. Install the LONG file first
    run_podman quadlet install "$PODMAN_TMPDIR/long.container"
    is "$output" ".*long.container"

    # 3. Without replace should fail
    run_podman 125 quadlet install "$PODMAN_TMPDIR/long.container"
    assert "$output" =~ "refusing to overwrite" "reinstall without --replace must fail with the overwrite error message"

    # 4. Overwrite the source file with valid "Short" content
    cat > "$PODMAN_TMPDIR/long.container" <<EOF
[Container]
Image=alpine
EOF

    # 5. Install the SAME file again with --replace
    run_podman quadlet install --replace "$PODMAN_TMPDIR/long.container"

    # --- VERIFICATION 1: CHECK FOR TRUNCATION ---
    local install_dir=$(get_quadlet_install_dir)
    run cat "$install_dir/long.container"
    assert "$output" == "$(<$PODMAN_TMPDIR/long.container)" "File was correctly truncated/replaced atomically"

    # Cleanup: Remove the installed quadlet
    run_podman quadlet rm long.container
}

@test "quadlet verb - rm --all reports errors for applications without --recursive" {
    # A standalone quadlet (not part of any application)
    local standalone_file=$PODMAN_TMPDIR/rm-all-app-standalone.container
    cat > $standalone_file <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED STANDALONE; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    # An application made of two quadlets
    local app_name="rm-all-app-$(safename)"
    local app_dir="$PODMAN_TMPDIR/$app_name"
    mkdir -p $app_dir
    cat > $app_dir/one.container <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED ONE; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF
    cat > $app_dir/two.container <<EOF
[Container]
Image=$IMAGE
Exec=sh -c "echo STARTED TWO; trap 'exit' SIGTERM; while :; do sleep 0.1; done"
EOF

    # Install the standalone quadlet and the application
    run_podman quadlet install $standalone_file
    assert $status -eq 0 "quadlet install of standalone should succeed"

    run_podman quadlet install --application=$app_name $app_dir
    assert $status -eq 0 "quadlet install of application should succeed"

    # Verify everything is installed
    run_podman quadlet list
    assert "$output" =~ "rm-all-app-standalone.container" "list should contain the standalone quadlet"
    assert "$output" =~ "one.container" "list should contain the application's one.container"
    assert "$output" =~ "two.container" "list should contain the application's two.container"

    # rm --all without --recursive must remove the standalone quadlet, but must
    # fail (and report the error) for the application instead of silently
    # skipping it.
    run_podman 125 quadlet rm --all
    assert "$output" =~ "$app_name" "rm --all should mention the application it could not remove"
    assert "$output" =~ "recursive option is not set" "rm --all should explain the application requires --recursive"
    assert "$output" =~ "some quadlets could not be removed" "rm --all should indicate not everything was removed"

    # The standalone quadlet should be gone, the application's quadlets should remain
    run_podman quadlet list
    assert "$output" !~ "rm-all-app-standalone.container" "standalone quadlet should have been removed by --all"
    assert "$output" =~ "one.container" "application quadlet one.container should still exist"
    assert "$output" =~ "two.container" "application quadlet two.container should still exist"

    # The application directory should still be on disk
    local install_dir=$(get_quadlet_install_dir)
    if ! test -d "$install_dir/$app_name"; then
        die "application directory should still exist after failed --all removal"
    fi

    # Now remove everything, including applications
    run_podman quadlet rm --all --recursive
    assert $status -eq 0 "quadlet rm --all --recursive should succeed"

    run_podman quadlet list
    assert "$output" !~ "one.container" "application quadlet one.container should be removed"
    assert "$output" !~ "two.container" "application quadlet two.container should be removed"

    if test -d "$install_dir/$app_name"; then
        die "application directory should not exist after --all --recursive removal"
    fi
}

# `podman quadlet list` must scan the same directories as the Quadlet
# generator does when generating unit files: directories that are
# intentionally ignored during generation - drop-in directories and,
# when running as root, the "users" subdirectories handled by the user
# generator - must not be listed.
@test "quadlet verb - list only includes quadlets from generator directories" {
    local base="qlist-gen-$(safename)"
    local install_dir=$(get_quadlet_install_dir)
    mkdir -p "$install_dir"

    # A top-level quadlet: listed without an application.
    cat > "$install_dir/$base-top.container" <<EOF
[Container]
Image=$IMAGE
EOF

    # An application with a nested quadlet: both are listed with the
    # application name.
    mkdir -p "$install_dir/$base-app/sub"
    cat > "$install_dir/$base-app/$base-one.container" <<EOF
[Container]
Image=$IMAGE
EOF
    cat > "$install_dir/$base-app/sub/$base-nested.container" <<EOF
[Container]
Image=$IMAGE
EOF

    # Quadlets inside drop-in directories are not used for unit
    # generation and must not be listed.
    mkdir -p "$install_dir/$base-top.container.d"
    cat > "$install_dir/$base-top.container.d/$base-dropin.container" <<EOF
[Container]
Image=$IMAGE
EOF

    run_podman quadlet list --noheading --filter "name=$base*" --format '{{.Name}}:{{.App}}'

    # The top-level quadlet is listed without an application; check for
    # the exact line so that a non-empty application cannot slip by.
    local found=0
    for line in "${lines[@]}"; do
        if [ "$line" = "$base-top.container:" ]; then
            found=1
        fi
    done
    assert "$found" -eq 1 "top-level quadlet should be listed without an application"

    assert "$output" =~ "$base-one.container:$base-app" "application quadlet should be listed with its application name"
    assert "$output" =~ "$base-nested.container:$base-app" "nested quadlet should be listed with its application name"
    assert "$output" !~ "$base-dropin.container" "quadlet in a drop-in directory must not be listed"

    # As root, the "users" subdirectories belong to the user generator
    # and must not be listed.
    if ! is_rootless; then
        mkdir -p "$install_dir/users/$base"
        cat > "$install_dir/users/$base/$base-user.container" <<EOF
[Container]
Image=$IMAGE
EOF
        run_podman quadlet list --noheading --filter "name=$base-user.container"
        assert "$output" !~ "$base-user.container" "quadlets below users/ must not be listed as root"
    fi

    # Clean up everything this test created.
    rm -rf "$install_dir/$base-top.container" \
        "$install_dir/$base-top.container.d" \
        "$install_dir/$base-app" \
        "$install_dir/users/$base"
}

@test "quadlet verb - duplicate quadlet names in different search directories" {
    local base="dupq-$(safename)"
    local name="${base}.container"
    local service_name=$(quadlet_to_service_name "$name")
    local install_dir=$(get_quadlet_install_dir)

    # A search directory that takes precedence over the install directory:
    # /run/containers/systemd for root, $XDG_RUNTIME_DIR/containers/systemd
    # for rootless.
    local higher_dir
    if is_rootless; then
        higher_dir="$XDG_RUNTIME_DIR/containers/systemd"
    else
        higher_dir="/run/containers/systemd"
    fi
    mkdir -p "$higher_dir"

    cat > "$PODMAN_TMPDIR/$name" <<EOF
[Container]
Image=$IMAGE
ContainerName=${base}-installed
EOF

    # Same-named Quadlet in the higher-precedence directory. The Quadlet
    # generator uses the first file with a given name in search path order
    # and ignores the rest.
    cat > "$higher_dir/$name" <<EOF
[Container]
Image=$IMAGE
ContainerName=${base}-higher
EOF

    # Installing the quadlet also reloads systemd, so the generator sees
    # both files.
    run_podman quadlet install "$PODMAN_TMPDIR/$name"
    assert "$output" =~ "$install_dir/$name" "install output should contain the installed path"

    # Both Quadlets are listed, in search path order: the higher-precedence
    # one first, and the shadowed one marked as such. Regression test:
    # duplicates used to collapse into a single entry pointing at the
    # shadowed file plus a bogus empty entry, and a spurious "Unexpected
    # unit returned by systemd" error was logged.
    run_podman quadlet list --noheading --filter "name=$name" --format '{{.Path}} shadowed={{.Shadowed}}'
    assert "${#lines[@]}" -eq 2 "list should show both duplicate quadlets, got: $output"
    assert "${lines[0]}" =~ "$higher_dir/$name shadowed=$" "first entry should be the higher-precedence quadlet and must not be shadowed"
    assert "${lines[1]}" =~ "$install_dir/$name shadowed=shadowed" "second entry should be the installed quadlet and must be marked as shadowed"

    # The default output marks shadowed Quadlets in the SHADOWED column.
    run_podman quadlet list --filter "name=$name"
    assert "${#lines[@]}" -eq 3 "list should show a heading and both duplicate quadlets, got: $output"
    assert "${lines[0]}" =~ "SHADOWED" "list heading should include a SHADOWED column"
    assert "${lines[1]}" !~ "shadowed" "first entry should not be marked as shadowed, got: ${lines[0]}"
    assert "${lines[2]}" =~ "shadowed" "second entry should be marked as shadowed, got: ${lines[2]}"

    # The generated unit was created from the higher-precedence quadlet.
    run systemctl cat "$service_name"
    assert "$output" =~ "SourcePath=$higher_dir/$name" "generator should use the higher-precedence quadlet"

    # Neither quadlet belongs to an application, so removing the quadlet
    # by name is ambiguous and must fail, listing all matching files.
    run_podman 125 quadlet rm "$name"
    assert "$output" =~ "ambiguous" "rm should refuse to remove an ambiguous quadlet name"
    assert "$output" =~ "$higher_dir/$name" "ambiguity error should list the higher-precedence quadlet"
    assert "$output" =~ "$install_dir/$name" "ambiguity error should list the installed quadlet"

    # Both files must still be in place.
    test -f "$higher_dir/$name" || die "higher-precedence quadlet should not have been removed"
    test -f "$install_dir/$name" || die "installed quadlet should not have been removed"

    # --application cannot disambiguate these files because neither
    # belongs to an application; remove them directly.
    rm -f "$higher_dir/$name" "$install_dir/$name"
    systemctl daemon-reload

    run_podman quadlet list --filter "name=$name"
    assert "$output" !~ "$name" "list should not contain the quadlet after removal"

    run systemctl status "$service_name"
    assert $status -eq 4 "systemd unit should not exist after removing all duplicates"
}

@test "quadlet verb - duplicate quadlet names in applications can be disambiguated with --application" {
    local base="dupapp-$(safename)"
    local name="${base}.container"

    # Two quadlet files with the same name but different contents, installed
    # into two different applications.
    mkdir -p "$PODMAN_TMPDIR/one-src" "$PODMAN_TMPDIR/two-src"
    cat > "$PODMAN_TMPDIR/one-src/$name" <<EOF
[Container]
Image=$IMAGE
Environment=APP=ONE
EOF
    cat > "$PODMAN_TMPDIR/two-src/$name" <<EOF
[Container]
Image=$IMAGE
Environment=APP=TWO
EOF

    run_podman quadlet install --application "${base}-one" "$PODMAN_TMPDIR/one-src/$name"
    run_podman quadlet install --application "${base}-two" "$PODMAN_TMPDIR/two-src/$name"

    # Both files exist on disk. The Quadlet generator uses the file in the
    # lexicographically first application directory; the other file is
    # marked as shadowed.
    run_podman quadlet list --noheading --filter "name=$name" --format '{{.Path}} shadowed={{.Shadowed}}'
    assert "${#lines[@]}" -eq 2 "list should show both installed quadlets, got: $output"
    assert "${lines[0]}" =~ "${base}-one/$name shadowed=$" "quadlet in the first application must not be shadowed"
    assert "${lines[1]}" =~ "${base}-two/$name shadowed=shadowed" "quadlet in the second application must be marked as shadowed"

    # Printing the ambiguous name fails and lists all matching files.
    run_podman 125 quadlet print "$name"
    assert "$output" =~ "ambiguous" "print should refuse an ambiguous quadlet name"
    assert "$output" =~ "${base}-one/$name" "ambiguity error should list the first application's quadlet"
    assert "$output" =~ "${base}-two/$name" "ambiguity error should list the second application's quadlet"

    # --application disambiguates print.
    run_podman quadlet print --application "${base}-one" "$name"
    assert "$output" =~ "APP=ONE" "print --application should print the quadlet of the given application"

    run_podman quadlet print --application "${base}-two" "$name"
    assert "$output" =~ "APP=TWO" "print --application should print the quadlet of the given application"

    # An application that does not contain the quadlet is an error.
    run_podman 125 quadlet print --application "nonexistent-${base}" "$name"
    assert "$output" =~ "not found in application" "print with a wrong application should fail"

    # Removing the ambiguous name fails.
    run_podman 125 quadlet rm "$name"
    assert "$output" =~ "ambiguous" "rm should refuse an ambiguous quadlet name"

    # The quadlets are part of applications, so removing them requires
    # --recursive, just like without --application.
    run_podman 125 quadlet rm --application "${base}-one" "$name"
    assert "$output" =~ "recursive option is not set" "rm of an application quadlet requires --recursive"

    # --application cannot be combined with --all.
    run_podman 125 quadlet rm --all --application "${base}-one"
    assert "$output" =~ "cannot be used with --all" "rm --all should fail when --application is passed"

    # --application cannot be used when removing an application itself.
    run_podman 125 quadlet rm --application "${base}-one" "${base}-two"
    assert "$output" =~ "cannot be used when removing an application" "rm --application should fail for an application name"

    # Removing with --application and --recursive removes only the one
    # application; the other application and its quadlet survive.
    run_podman quadlet rm --recursive --application "${base}-one" "$name"
    assert "$output" =~ "$name" "rm --application should remove the quadlet"

    local install_dir=$(get_quadlet_install_dir)
    if [[ -d "$install_dir/${base}-one" ]]; then
        die "application folder should not exist after removal"
    fi
    test -f "$install_dir/${base}-two/$name" || die "the other application's quadlet should still exist"

    # With only one quadlet left, the name is no longer ambiguous.
    run_podman quadlet print "$name"
    assert "$output" =~ "APP=TWO" "print should now print the only remaining quadlet"

    # Clean up the remaining application.
    run_podman quadlet rm --recursive --application "${base}-two" "$name"
}

@test "quadlet verb - install warns when installed quadlet is shadowed" {
    local base="dupwarn-$(safename)"
    local name="${base}.container"

    cat > "$PODMAN_TMPDIR/$name" <<EOF
[Container]
Image=$IMAGE
EOF

    # Install the same quadlet name into two applications. The generator
    # uses the lexicographically first application directory; the second
    # install is shadowed and must warn about it.
    run_podman quadlet install --application "${base}-one" "$PODMAN_TMPDIR/$name"
    assert "$output" !~ "Warning" "first install should not warn"

    run_podman quadlet install --application "${base}-two" "$PODMAN_TMPDIR/$name"
    assert "$output" =~ "Warning" "second install should warn about the shadowed quadlet"
    assert "$output" =~ "${base}-one/$name" "warning should name the shadowing quadlet"

    # Both files exist on disk; both are listed. The shadowed Quadlet is
    # marked as such.
    run_podman quadlet list --noheading --filter "name=$name" --format '{{.Path}} shadowed={{.Shadowed}}'
    assert "${#lines[@]}" -eq 2 "list should show both installed quadlets, got: $output"
    assert "${lines[0]}" =~ "${base}-one/$name shadowed=$" "first install must not be shadowed"
    assert "${lines[1]}" =~ "${base}-two/$name shadowed=shadowed" "second install must be marked as shadowed"

    # Clean up the applications created by this test.
    local install_dir=$(get_quadlet_install_dir)
    rm -rf "$install_dir/${base}-one" "$install_dir/${base}-two"
}

@test "quadlet verb - install rejects .quadlets files with duplicate FileNames" {
    local quadlets_file=$PODMAN_TMPDIR/dupnames.quadlets
    cat > $quadlets_file <<EOF
# FileName=samename
[Container]
Image=$IMAGE
---
# FileName=samename
[Container]
Image=$IMAGE
EOF

    run_podman 125 quadlet install $quadlets_file
    assert "$output" =~ "duplicate FileName" "install should reject duplicate FileNames"
}
