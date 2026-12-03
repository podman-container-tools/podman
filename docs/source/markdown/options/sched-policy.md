####> This option file is used in:
####>   podman create, run
####> If file is edited, make sure the changes
####> are applicable to all of those.
#### **--sched-policy**=*policy*

Set the scheduling policy of the container's process. If the option is not
given, the process keeps the policy it inherits, which is normally **other**.

Valid _policy_ values are:

- **other**: The default Linux time-sharing policy (`SCHED_OTHER`).
- **batch**: For CPU-intensive, non-interactive workloads (`SCHED_BATCH`).
- **idle**: For very low priority background workloads (`SCHED_IDLE`).
- **ext**: The process is scheduled by a sched_ext BPF scheduler (`SCHED_EXT`).

The **ext** policy is needed when the host's sched_ext scheduler only handles
processes that ask for it. It does not load a scheduler and does not choose
one: the container runs on the sched_ext scheduler that covers its cgroup,
which can be selected with **--cgroup-parent**. When no sched_ext scheduler
is loaded, the process is scheduled as with **other**.

The OCI runtime sets the policy, so the runtime must support the value given.
With an OCI runtime that does not know the policy, the container fails to start.
See **sched(7)** for a description of the policies.
