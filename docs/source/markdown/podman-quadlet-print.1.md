% podman-quadlet-print 1

## NAME
podman\-quadlet\-print - Display the contents of a quadlet

## SYNOPSIS
**podman quadlet print** [*options*] *quadlet*

**podman quadlet cat** [*options*] *quadlet*

## DESCRIPTION

Print the contents of a Quadlet, displaying the file including all comments.

Note: Multiple Quadlet files can share the same name, for example when they exist in different search directories or in different application subdirectories. Printing a Quadlet by name is then ambiguous and fails with an error listing all matching files; use **--application** to specify the application the Quadlet belongs to in order to select exactly one Quadlet file.

## OPTIONS

#### **--application**=*string*

Only print the Quadlet that belongs to the specified application.
Use it to disambiguate a Quadlet name that matches multiple Quadlet files; see the note above.

## EXAMPLES

Using `podman quadlet print` to display the contents of a quadlet named `myquadlet.container`:
```
$ podman quadlet print myquadlet.container
[Container]
Image=alpine
Exec=sh -c "echo LIFECYCLE TEST STARTED; trap 'exit' SIGTERM; while :; do echo running; sleep 1; done"
LogDriver=passthrough
```

Disambiguating a Quadlet name that matches multiple Quadlet files:
```
$ podman quadlet print myquadlet.container
Error: ambiguous quadlet "myquadlet.container": multiple Quadlet files match: /etc/containers/systemd/myapp/myquadlet.container, /usr/share/containers/systemd/myquadlet.container; use --application to specify which application the Quadlet belongs to
$ podman quadlet print --application myapp myquadlet.container
[Container]
Image=alpine
Exec=sh -c "echo LIFECYCLE TEST STARTED; trap 'exit' SIGTERM; while :; do echo running; sleep 1; done"
LogDriver=passthrough
```

## SEE ALSO
**[podman(1)](podman.1.md)**, **[podman-quadlet(1)](podman-quadlet.1.md)**, **[podman-systemd.unit(5)](podman-systemd.unit.5.md)**
