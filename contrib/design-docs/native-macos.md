# Native Podman on macOS

***2026-12-18 update: we have started a [GitHub discussion](https://github.com/podman-container-tools/podman/discussions/30554) about how this could replace Podman machines in v7***

***Note:** Claude Opus 5.5 largely assisted with redacting this document and coding the MVP. I cut this doc down from the original 30+ pages to make it easier to review, but I couldn’t make it any shorter than this ¯\\\_(ツ)\_/¯.*

The first part of this document is the design. The second, [MVP](#mvp), holds the status of a working prototype, its benchmarks and a demo.

## Summary

Today `podman` on macOS is a client of `podman machine`, one long-lived Linux VM that runs every container. This design drops that VM. `podman` runs natively and daemonless on macOS and does everything that needs no Linux kernel itself: images, state, volumes and networks. Each container runs in its own libkrun microVM, which lives exactly as long as the container, as in Apple's [Containerization](https://github.com/apple/containerization).

**Goals:** the same CLI and flags. No VM while no container runs. Images pulled and stored on macOS without root. `podman run --rm alpine true` in under 1 s.

**Non-goals:** Intel Macs, amd64 images are not and won't be supported. Native `podman build`, `podman system service`, Windows and Linux support deserve their own, dedicated spikes.

## Architecture

![Each container gets its own microVM; everything else runs on macOS](https://github.com/user-attachments/assets/55e59f00-aa4d-40ef-8f4b-23ed6aab03c4)

Nothing runs as root on macOS, and nothing keeps running once no container does.

- **libpod on darwin.** libpod is ported to darwin as it was to FreeBSD, so the CLI, state and image code are the ones Linux uses. The VM sits behind libpod's `OCIRuntime` interface: `KrunmonOCIRuntime` drives krunmon as `ConmonOCIRuntime` drives conmon.
- **krunmon**, the conmon of macOS, is written in Rust. Its monitor serves Podman's control socket and writes the log and exit file. Its VMM child runs libkrun 2.0, which ends its process when the guest stops. It is the only binary with the hypervisor entitlement. `krunmon exec` serves `podman exec`. libkrun stalls the VM on a full host socket, so the guest sends output only within krunmon's credit.
- **krun-init**, the guest's PID 1, is a static Go binary next to a static `crun` in the initramfs, booted with Kata's arm64 kernel and no firmware. It runs `crun` with Podman's OCI spec and reports the exit code over vsock, which libkrun's own init cannot do with a disk as root.
- **Security.** The VM is the boundary. Inside it, `crun` sets the container up as rootful Podman does on Linux (capabilities, seccomp, masked paths). SELinux does not apply.

## Images and storage

- **Layers are ext4 disks.** The `ext4img` c/storage graph driver converts each layer tar to a read-only `layer.ext4` at pull time, on macOS and without root, with hcsshim's [`tar2ext4`](https://github.com/microsoft/hcsshim/tree/main/ext4/tar2ext4). [ext4kit](https://github.com/redhat-developer/ext4kit) is the candidate replacement. VMs attach them as read-only virtio-blk disks, which any number of VMs can share, and `krun-init` stacks them with overlayfs. Linux file properties survive, and no layer is extracted onto APFS.
- **The writable layer** is an APFS `clonefile()` of an empty, sparse ext4 template: instant, free until written, and kept across `stop` and `start`. The guest mounts it with `discard`, so freed blocks go back to APFS.
- **Disk budget.** libkrun's 128 interrupts on arm64 leave room for about 120 disks. Images above a cap (for example, 64 layers) get one flattened ext4, cached per image.
- **Defaults.** On darwin, the graph driver is `ext4img` and the image OS is `linux`.

## Mounts and volumes

Bind mounts and named volumes are host directories shared over virtio-fs, so running containers can share them. virtio-fs keeps the guest's owners and modes in the `user.containers.override_stat` xattr, so containers can `chown` their volumes without root on macOS, and it is case-insensitive like APFS. A volume created with `--opt type=disk` is instead an ext4 clone of the template on virtio-blk: case-sensitive and faster for sequential I/O, for one running container at a time. tmpfs stays in guest RAM, and the files libpod writes, such as `/etc/hosts` and secrets, reach the guest through a read-only share.

## Networking

Each Podman network gets its own gvproxy. It starts with the first container on the network and exits 30 s after the last. Each VM gets a virtio-net device connected to gvproxy, so a network's containers share a subnet and resolve each other by name. IPs come from c/common's IPAM and are set statically, `-p` uses gvisor-tap-vsock's forwarder, and a VM's DNS records and ports go away with its connection. No root and no vmnet entitlement are needed.

gvproxy cannot do this yet: it has to serve many VMs, exit when idle and clean up after each VM ([gvisor-tap-vsock#383](https://github.com/containers/gvisor-tap-vsock/issues/383)). Until it can, the MVP runs krun-net, a stand-in switch built on gvisor-tap-vsock, which gvproxy will replace. libkrun's TSI is left out: it needs libkrunfw's kernel, gives containers no IP, and would double the test matrix.

## Resources and limits

The VM is sized from `--cpus`, in whole vCPUs up to the host's cores, and from `--memory` plus 64 MiB for the guest. Without them it gets 1 vCPU and 512 MiB. In the guest, `crun` enforces the limits with cgroup v2, so running out of memory kills the container, not the guest. A balloon with free-page reporting returns freed memory to macOS.

## Open questions

- [ ] Should krunmon live in its own repository or in Podman's? And krun-init?
- [ ] Is Kata's kernel the right choice, rather than libkrunfw's or one built for this engine?
- [ ] Is 1 vCPU and 512 MiB the right VM size for containers without `--cpus` or `--memory`?
- [ ] Is running rootful inside the microVM ok?
- [ ] Should we port conmon to macOS to replace krunmon, or at least reuse its monitoring code in krunmon?

## MVP

### Status

The MVP runs Linux containers on an Apple silicon Mac from the standard `podman` CLI, as the design above describes.

**Works:** `pull`, `push`, `images`, `tag`, `rmi`, `save`, `load`, `create`, `run -d --rm`, `start`, `stop`, `kill`, `wait`, `rm`, `ps`, `logs`, `inspect`, `exec`, healthchecks and restart policies, terminals (`-t`) and their resizing, bind mounts, named, anonymous and disk volumes. Networks with DNS by name and alias, and TCP and UDP ports. **Not yet:** `pause`, `update`, `cp`, `commit`, `diff`, `export`, `build`, pods, user namespaces, host networking, IPv6, the REST API, and seccomp.

### Benchmarks

Measured on an M3 MacBook Pro with 36 GiB (macOS 27.2.1), with default VMs: Apple `container` 1.7.1 boots 4 CPUs and 1 GiB per container, `podman machine` (Podman 6.1.4, krunkit 1.3.2, libkrun 1.19) runs all containers in 6 CPUs and 2 GiB, podman native, at `0244cf4215` with libkrun 2.0, boots 1 CPU and 512 MiB per container, and Docker Desktop 4.102 with Docker VMM runs all containers in 12 CPUs and 8 GiB; exec, nginx and the 10 containers ran at `56baedab45`.

|  | Apple container | podman machine | podman native | Docker VMM |
| --- | --- | --- | --- | --- |
| Start, warm / first (ms) | 849 / 850 | 208 / 226 | 243 / 289 | **151** / **134** |
| Exec / nginx first response (ms) | 132 / 806 | 151 / 184 | 91 / 267 | **46** / **127** |
| Pull / load (s) | 31.0 / **16.3** | 27.1 / 33.9 | **19.7** / 23.8 | ~27.5 / 29.9 |
| npm ci, bind mount / container (s) | 22.3 / 9.4 | 47.9 / 11.5 | 22.2 / 9.4 | **15.9** / **8.1** |
| Reads, fs / volume / bind (k/s) | 290 / 304 / 34 | 167 / 186 / 15 | 354 / 499 / **527** | **600** / **609** / 496 |
| 10 containers (s / MiB) | 7.83 / 2,893 | 0.52 / 1,778 | 0.80 / **1,050** | **0.23** / 1,638 |

![The main measures of the table above, lower is better](https://github.com/user-attachments/assets/ea9cd381-cc1d-4fa6-b84c-e904193e7142)

A start is `run --rm alpine true`: warm, the mean of 20 runs. First, right after the pull, the median of 3. `podman machine` boots no VM there, as its VM already runs. Booting it takes 9.4 s. Pull and load bring in `quay.io/jupyter/scipy-notebook` (39 layers, 1.32 GB gzipped) from quay.io and from an OCI archive. Podman native converts layers as they download, but one at a time on `load`. Loads are medians of 3.

Docker VMM ran on another day, with Resource Saver's VM already running, as `podman machine`'s did; a cold boot adds about 1 s. Its pull is an estimate: in each round it took 11.7 s (median) longer than a download-only `skopeo copy` run just before it, and the skopeo copies of the other engines' rounds took 15.8 s. Docker's classic image store loads no OCI archive, so its load took the same gzip layers with a `manifest.json` added. Its memory is the RSS of `com.docker.sailor`, the VM, and `com.docker.backend`.

Exec runs `true` in a running alpine, and nginx counts from `run -d -p` to the first HTTP 200: means of 20 runs. Apple's port proxy answers a request sent right after `run -d` returns a second late, so Apple's polls time out after 20 ms (1,796 ms with 1 s timeouts). The 10 containers are idle alpines started at once: the time to start them all and the host RSS of the engine's processes, medians of 3. Reads are fio 3.43's 4 KiB random reads on the container's file system, a named volume and a bind mount, at queue depth 32 in a container with 2 CPUs and 1 GiB: medians of 3. npm ci installs VS Code's 1,700 packages offline.

Apple `container` writes random 4 KiB blocks to disk images about 30% faster than podman native, and a podman native `--opt type=disk` volume writes sequentially at 11.4 GB/s, against 7.6 GB/s for a directory. An idle podman native container holds 103 MiB on the host, while its guest uses 31 MiB.

### Demo

To test native podman on macOS, follow [krunmon's Getting started](https://github.com/l0rd/krunmon#getting-started). The recording below, made at `56baedab45`, pulls images, runs containers with a terminal, a published port and a network, and execs into one.

https://github.com/user-attachments/assets/dad3a413-bb1d-4e49-a213-9139f2eaf82c

In the recording, pulls and `network create` start no VM. `run -d` takes 0.3 s, starting the network's krun-net included.

### Implementation notes

**Interfaces.** Podman, krunmon and krun-init talk through the sockets and shared files that [krunmon's README](https://github.com/l0rd/krunmon/blob/main/README.md) documents.

**Tests.** Scripts of 59 checks of the container lifecycle (restart policies, OOM, 8 containers at once, killing the VMM or the monitor), 40 of mounts, volumes, networks and ports, and 50 of terminals, exec and healthchecks passed on the development Mac at `56baedab45` and krunmon `adba146`. No e2e or system tests run yet.

### Commits

Line counts leave out vendored code and tests.

**[l0rd/podman](https://github.com/l0rd/podman/commits/macos-krun)**, branch `macos-krun`, after [`ba9d75e0ca`](https://github.com/l0rd/podman/commit/ba9d75e0ca), which vendors the container-libs branch and is not to be merged:

- libpod on darwin ([`275fce5b96`](https://github.com/l0rd/podman/commit/275fce5b96), +1,569, of which 309 are build tags)
- the ext4img driver in libpod ([`ba341eb5b7`](https://github.com/l0rd/podman/commit/ba341eb5b7), +22)
- krun-init ([`e0d691b7df`](https://github.com/l0rd/podman/commit/e0d691b7df), +1,054)
- the krunmon OCI runtime ([`ec333f755d`](https://github.com/l0rd/podman/commit/ec333f755d), +1,066)
- gvisor-tap-vsock's virtual network, vendored ([`82eab32171`](https://github.com/l0rd/podman/commit/82eab32171))
- volumes, bind mounts and networks ([`0244cf4215`](https://github.com/l0rd/podman/commit/0244cf4215), +1,261)
- krun-net keeping a VM's socket open ([`56999a4720`](https://github.com/l0rd/podman/commit/56999a4720), +5)
- terminals and exec sessions ([`56baedab45`](https://github.com/l0rd/podman/commit/56baedab45), +1,216)

**[l0rd/container-libs](https://github.com/l0rd/container-libs/commits/macos-krun)**, branch `macos-krun`:

- libpod on darwin ([`f9a118e57b`](https://github.com/l0rd/container-libs/commit/f9a118e57b), +60)
- the ext4img graph driver ([`ef95f808d3`](https://github.com/l0rd/container-libs/commit/ef95f808d3), +874, and hcsshim vendored)
- ext4img writable layers ([`649a8d7903`](https://github.com/l0rd/container-libs/commit/649a8d7903), +111)
- containers in a Linux VM on darwin ([`d01c811bef`](https://github.com/l0rd/container-libs/commit/d01c811bef), +65)
- network backend for darwin ([`e55f546ed9`](https://github.com/l0rd/container-libs/commit/e55f546ed9), +327)

**[l0rd/krunmon](https://github.com/l0rd/krunmon/commits/main)**, branch `main`, about 3,300 lines of Rust:

- the monitor ([`14fd458`](https://github.com/l0rd/krunmon/commit/14fd458))
- networks and disk volume locks ([`b0c76d2`](https://github.com/l0rd/krunmon/commit/b0c76d2))
- terminals and exec sessions ([`adba146`](https://github.com/l0rd/krunmon/commit/adba146))

### Next steps

Things to update in the design document and MVP:

- [ ] Use libkrunfw's kernel and run libkrun's init (see [libkrunfw's kernel and libkrun's init](#switching-to-libkrunfws-kernel-and-libkruns-init))
- [ ] Replace krunmon with conmon v3 + krunkit
- [ ] Replace krun-net with libkrun TSI
- [ ] Add a table with the full list of Podman commands and their status (mvp/v7/maybe later/never)
- [ ] Update benchmarks:
    - with libkrunfw's kernel (and in particular with [this](https://github.com/libkrun/libkrun/pull/933))
    - with [virtiofs-guest-cache](https://github.com/slp/linux/tree/virtiofs-guest-cache) (should land in libkrun v2.1)
    - measure and add OrbStack numbers
    - include a networking performances test


Minor MVP fixes:

- [ ] c/image and c/storage default to `linux` and `ext4img` on darwin.
- [ ] Remove the krunmon vsock output credit once [this is merged](https://github.com/libkrun/libkrun/pull/1055)
- [ ] Secrets have the `uid` and `gid` that `--secret` sets (today every file libpod copies into the guest is root's).
- [ ] krunmon enables libkrun's free page reporting for idle VMs.
- [ ] The Makefile should run e2e and system tests natively on macOS.

New Spike to remove risks:

- [ ] Port the MVP to Windows
- [ ] Support a machine-less `podman build`
- [ ] Support running Pods with the new design

Things to improve when merging the MVP upstream:

- [ ] Consider replacing hcsshim's [`tar2ext4`](https://github.com/microsoft/hcsshim/tree/main/ext4/tar2ext4) with [ext4kit](https://github.com/redhat-developer/ext4kit) or reduce its vendor size
- [ ] Flattens images above a cap of layers: a container with more than 119 layers currently fails.
- [ ] krun-init hides only the `/lost+found` that `tar2ext4` creates, not an image's own.
- [ ] Consider gvproxy but it should serve many VMs ([gvisor-tap-vsock#383](https://github.com/containers/gvisor-tap-vsock/issues/383)).

## Appendix: notes

Details behind some of the choices and measures above.

### Output credit between krun-init and krunmon

libkrun writes what the guest sends to krunmon's host sockets from the VM's own thread, and that thread waits while a socket is full. If krunmon stopped reading one output stream for a slow `podman attach` client, every stream of the VM would stop, the control stream included.

So krunmon always reads every stream, and krun-init sends at most 1 MiB of each output stream that krunmon has not read yet. krunmon grants that credit back as it reads, except while an attached client is more than 256 KiB behind. Without new credit, krun-init stops sending, so only the processes writing that output block, as on a full pipe, and the VM keeps running.

Once [this PR](https://github.com/libkrun/libkrun/pull/1055) is merged and the dependency is updated, the output credit can go.

### File ownership on virtio-fs shares

krunmon runs as the macOS user, so libkrun's virtio-fs server cannot change a host file's owner. Instead it keeps the owner and mode the guest sees in the file's `user.containers.override_stat` xattr, as `uid:gid:mode` text with an octal mode.

- **stat** reports the xattr's owner and mode. A file without the xattr shows its host owner and mode.
- **chown and chmod** rewrite the xattr; the host file keeps its real owner and mode.
- **New files and directories** are created on the host as 0600 and 0700 for the macOS user, and the xattr holds the owner and mode the guest asked for.
- **FIFOs and sockets** made with mknod are empty regular files on the host; the xattr carries their file type.
- **The xattr itself** is hidden from the guest, which cannot read, set or remove it, so a container cannot forge an owner.

Podman uses the same xattr on macOS: c/storage's `SafeChown` writes it instead of calling chown, so the owners Podman gives a volume reach the guest. Read-only shares, such as libpod's files and `:ro` bind mounts, use no xattr and show every file as root's.

### When krun-net exits

krun-net exits 30 s after its last VM leaves, not at once, mainly to avoid a race. libpod pings the switch, or starts it, while it prepares a container, and krunmon attaches the VM only later. A switch that exited the moment its last VM left could vanish in that gap, and the new container would fail to attach.

The same wait gives a switch that libpod just started time for its first VM. It also lets back-to-back containers, such as restarts or `podman run --rm` in a loop, reuse the running switch.

Nothing else needs the switch once its VMs are gone: a VM's DNS names and published ports go away with its connection. The wait is krun-net's `--idle` flag, 30 s by default; nothing in the code ties it to that value, and a few seconds would cover the race.

### Where Apple container's start goes

Apple `container` takes 815 ms from `container start -a` to its return, for an alpine running `true` (median of 7 runs). Podman native's whole start, 243 ms, fits in the time Apple spends before its kernel boots.

| Phase | ms |
| --- | --- |
| The CLI calls the apiserver, which has launchd start a runtime helper for the container | 165 |
| The helper writes the bundle, gets a vmnet attachment, and Virtualization.framework configures and starts the VM (4 CPUs, 1 GiB) | 190 |
| The Linux kernel boots (Kata's 6.18, a debug build) | 140 |
| vminitd starts and serves its gRPC API on vsock | 50 |
| The host sets up the container over gRPC: mounts, cgroup, I/O relays | 105 |
| vmexec starts the process | 75 |
| The exit reaches the helper, and the CLI returns | 80 |

About 355 ms go by on the host before the guest runs: two XPC hops, a launchd spawn, vmnet and the VM's setup. Podman native has none of these: `podman` forks krunmon, which runs libkrun in its own process. The rest is the guest booting with an agent that the host drives over gRPC, while krun-init starts the process as soon as it has booted.

The runs were on the benchmark Mac with `container` 1.7.1. Host times come from `container system logs`, guest times from `container logs --boot`. The guest clock is not the host's, so guest phases are durations, placed by lining the process exit up with the helper's log of it. In `run --rm`, `create` (about 120 ms) and `rm` (about 110 ms) come on top.

### Why podman machine's nginx row beats its start row

The two rows time different spans. A start is `run --rm alpine true`: it also waits for the exit and removes the container. nginx stops at the first HTTP 200, and in podman machine's already running VM, nginx answers 18 ms after `run -d` returns.

| podman machine, means of 20 runs | ms |
| --- | --- |
| `run --rm alpine true` | 222 |
| `run -d -p nginx`, until it returns | 180 |
| then until the first HTTP 200 | 19 |
| `podman version`, one API call over SSH | 132 |
| `create` / `start -a` / `rm`, each run on its own | 110 / 168 / 110 |

Each `podman` command pays about 130 ms to reach the VM's API over SSH. On top of that, `--rm` costs about 40 ms more than `-d` for the wait and the removal, more than nginx needs to answer. The runs were on the benchmark Mac, with the `krun-bench` machine started for them and stopped afterwards.

### Why Apple container pulls slower

Apple `container` pulls in two steps, one after the other. It fetches every layer first, 3 at a time by default (`--max-concurrent-downloads`), and only then unpacks all of them into the image's ext4 disk. Podman native converts each layer to ext4 while later layers are still downloading, so most of the conversion is hidden behind the download.

A re-pull of `quay.io/jupyter/scipy-notebook` with `--progress plain` spent 47 s fetching, then 33 s unpacking. The network was slower than during the benchmark, so the total doesn't compare with the table's 31.0 s. The unpack step alone, though, takes longer than podman native's whole 19.7 s pull.

### Switching to libkrunfw's kernel and libkrun's init

Currently when using Podman with `--runtime krun` on Linux, crun sets the container up on the host around the VMM and shares its root with the guest over virtio-fs. The guest boots [libkrunfw](https://github.com/libkrun/libkrunfw)'s kernel, and libkrun's own init starts the workload. Both belong to the libkrun project, and could replace Kata's kernel and part of krun-init. That would give macOS/Windows Podman microVMs the same guest kernel and init as `--runtime krun` on Linux.

**Kernel.** libkrunfw is a library that holds a kernel built for libkrun, and libkrun loads it. At [`0197bbc`](https://github.com/libkrun/libkrunfw/commit/0197bbc) (kernel 7.3.6), its arm64 config has what crun and the layer disks need: overlayfs, ext4, virtio-blk, cgroup v2, namespaces and seccomp. It can't boot an initramfs on arm64, though (`CONFIG_BLK_DEV_INITRD` is off). So either libkrunfw enables initramfs and libkrun lets the caller pass one, or `krun-init` and `crun` move to a read-only virtio-fs root, which is how libkrun's own init boots.

**Init.** [libkrun#912](https://github.com/libkrun/libkrun/pull/912) added an opt-in control server to libkrun's init. It starts processes with an argv, environment, working directory, user and optional terminal, and relays their stdin, stdout, stderr, window size and signals until they exit. It also signals the workload. On the host, krunmon could switch to libkrun's `Controller` API. Note that crun doesn't use the server yet and `podman exec` with `--runtime krun` is still an open issue ([crun#2090](https://github.com/containers/crun/issues/2090)). At `eb0c8728` libkrun's init still can't set up a Podman container:

- It reports the exit code with an ioctl on a virtio-fs root, so not when the root is a disk.
- It pivots into one disk, while the layer disks have to stack under a writable one.
- Of the spec's mounts, it applies one tmpfs: no volumes, bind mounts or libpod's files.
- It configures eth0 with DHCP, or uses TSI: no static addresses, and only one interface.
- It starts the process itself, while krun-init hands Podman's OCI spec to crun.

For that reason krun-init may not go away completely but shrink to a setup step that libkrun's init starts: it stacks the layers, mounts the volumes, configures the network and runs crun. With a virtio-fs root, libkrun's init can report the exit code.
