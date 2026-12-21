package sysinfo

import (
	"errors"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/moby/sys/userns"
	"github.com/sirupsen/logrus"
	cgroupv2 "go.podman.io/common/pkg/cgroups"
	"go.podman.io/storage/pkg/fileutils"
	"golang.org/x/sys/unix"
)

// New returns a new SysInfo, using the filesystem to detect which features
// the kernel supports. If `quiet` is `false` warnings are printed in logs
// whenever an error occurs or misconfigurations are present.
func New(quiet bool) *SysInfo {
	sysInfo := &SysInfo{}
	controllersCgroup, err := cgroupv2.AvailableControllersPath()
	if err != nil {
		logrus.Warnf("Failed to find cgroup controllers path: %v", err)
	} else if controllers, err := cgroupv2.AvailableControllersAt(controllersCgroup); err != nil {
		logrus.Warnf("Failed to read cgroup controllers: %v", err)
	} else {
		ownCgroup := "/sys/fs/cgroup"
		if own, err := cgroupv2.GetOwnCgroup(); err == nil {
			ownCgroup = path.Join(ownCgroup, own)
		}
		applyCgroupControllers(sysInfo, controllers, controllersCgroup, ownCgroup, quiet)
	}
	sysInfo.CgroupDevicesEnabled = !userns.RunningInUserNS()

	sysInfo.IPv4ForwardingDisabled = !readProcBool("/proc/sys/net/ipv4/ip_forward")
	sysInfo.BridgeNFCallIPTablesDisabled = !readProcBool("/proc/sys/net/bridge/bridge-nf-call-iptables")
	sysInfo.BridgeNFCallIP6TablesDisabled = !readProcBool("/proc/sys/net/bridge/bridge-nf-call-ip6tables")

	// Check if AppArmor is supported.
	if err := fileutils.Exists("/sys/kernel/security/apparmor"); !errors.Is(err, os.ErrNotExist) {
		sysInfo.AppArmor = true
	}

	// Check if Seccomp is supported, via CONFIG_SECCOMP.
	if err := unix.Prctl(unix.PR_GET_SECCOMP, 0, 0, 0, 0); err != unix.EINVAL {
		// Make sure the kernel has CONFIG_SECCOMP_FILTER.
		if err := unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, 0, 0, 0); err != unix.EINVAL {
			sysInfo.Seccomp = true
		}
	}

	return sysInfo
}

// applyCgroupControllers sets the supported cgroup features from the cgroup v2
// controllers available to us. The cpuset lists are read from controllersCgroup,
// the cgroup the controllers were read from, and memory.swap.max from ownCgroup.
func applyCgroupControllers(sysInfo *SysInfo, controllers []string, controllersCgroup, ownCgroup string, quiet bool) {
	has := func(name string) bool {
		if slices.Contains(controllers, name) {
			return true
		}
		if !quiet {
			logrus.Warnf("Unable to find %s cgroup controller", name)
		}
		return false
	}

	if has("memory") {
		sysInfo.cgroupMemInfo = cgroupMemInfo{
			MemoryLimit:       true,
			SwapLimit:         fileutils.Exists(path.Join(ownCgroup, "memory.swap.max")) == nil,
			MemoryReservation: true,
		}
	}
	if has("cpu") {
		sysInfo.cgroupCPUInfo = cgroupCPUInfo{
			CPUShares:    true,
			CPUCfsPeriod: true,
			CPUCfsQuota:  true,
		}
	}
	if has("io") {
		sysInfo.cgroupBlkioInfo = cgroupBlkioInfo{
			BlkioWeight:          true,
			BlkioWeightDevice:    true,
			BlkioReadBpsDevice:   true,
			BlkioWriteBpsDevice:  true,
			BlkioReadIOpsDevice:  true,
			BlkioWriteIOpsDevice: true,
		}
	}
	if has("cpuset") {
		info := cgroupCpusetInfo{Cpuset: true}
		if cpus, err := os.ReadFile(path.Join(controllersCgroup, "cpuset.cpus.effective")); err == nil {
			info.Cpus = strings.TrimSpace(string(cpus))
		}
		if mems, err := os.ReadFile(path.Join(controllersCgroup, "cpuset.mems.effective")); err == nil {
			info.Mems = strings.TrimSpace(string(mems))
		}
		sysInfo.cgroupCpusetInfo = info
	}
	sysInfo.PidsLimit = has("pids")
}

func readProcBool(file string) bool {
	val, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(val)) == "1"
}
