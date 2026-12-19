####> This option file is used in:
####>   podman exec
####> If file is edited, make sure the changes
####> are applicable to all of those.
#### **--no-session**

Create a lightweight exec session with no session tracking.
This lowers latency and resource consumption, but causes the launched process to be invisible to other Podman commands (e.g. `podman inspect`) and the REST API.
The `--no-session` flag is mainly intended for high-throughput applications where numerous exec sessions are executed concurrently (e.g. HPC environments).

Without session tracking, it is not possible to detach from the exec session.
Thus, `--no-session` conflicts with `--detach` and `--detach-keys`.

This option is only supported for local (non-remote) clients.
