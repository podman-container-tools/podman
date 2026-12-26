//go:build linux || freebsd

package integration

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gexec"
	. "go.podman.io/podman/v6/test/utils"
	"go.podman.io/storage/pkg/fileutils"
)

var _ = Describe("Podman update", func() {
	It("podman update preserves healthcheck arguments", func() {
		ctr := podmanTest.PodmanExitCleanly("run", "-d", "--network=none",
			"--health-cmd", `["/bin/sh","-c","test -f /etc/passwd && printf regular"]`, "--health-interval=disable",
			"--health-startup-cmd", `["/bin/sh","-c","test $# = 1 && printf startup","startup",""]`, "--health-startup-interval=disable",
			ALPINE, "top").OutputToString()

		podmanTest.PodmanExitCleanly("update", "--health-timeout=5s", "--health-startup-timeout=6s", ctr)
		config := podmanTest.InspectContainer(ctr)[0].Config
		Expect(config.Healthcheck.Test).To(Equal([]string{"CMD", "/bin/sh", "-c", "test -f /etc/passwd && printf regular"}))
		Expect(config.Healthcheck.Timeout).To(Equal(5 * time.Second))
		Expect(config.StartupHealthCheck.Test).To(Equal([]string{"CMD", "/bin/sh", "-c", "test $# = 1 && printf startup", "startup", ""}))
		Expect(config.StartupHealthCheck.Timeout).To(Equal(6 * time.Second))
		podmanTest.PodmanExitCleanly("healthcheck", "run", ctr)
		podmanTest.PodmanExitCleanly("healthcheck", "run", ctr)
		health := podmanTest.InspectContainer(ctr)[0].State.Health
		Expect(health.Status).To(Equal("healthy"))
		Expect(health.Log).To(HaveLen(2))
		Expect(health.Log[0].Output).To(Equal("startup"))
		Expect(health.Log[1].Output).To(Equal("regular"))

		podmanTest.PodmanExitCleanly("update", "--health-cmd", `["echo","new command"]`, "--health-startup-timeout=7s", ctr)
		config = podmanTest.InspectContainer(ctr)[0].Config
		Expect(config.Healthcheck.Test).To(Equal([]string{"CMD", "echo", "new command"}))
		Expect(config.StartupHealthCheck.Test).To(Equal([]string{"CMD", "/bin/sh", "-c", "test $# = 1 && printf startup", "startup", ""}))
		Expect(config.StartupHealthCheck.Timeout).To(Equal(7 * time.Second))

		podmanTest.PodmanExitCleanly("update", "--health-startup-cmd", "true", "--health-timeout=8s", ctr)
		config = podmanTest.InspectContainer(ctr)[0].Config
		Expect(config.Healthcheck.Test).To(Equal([]string{"CMD", "echo", "new command"}))
		Expect(config.Healthcheck.Timeout).To(Equal(8 * time.Second))
		Expect(config.StartupHealthCheck.Test).To(Equal([]string{"CMD-SHELL", "true"}))

		podmanTest.PodmanExitCleanly("update", "--health-cmd=none", ctr)
		config = podmanTest.InspectContainer(ctr)[0].Config
		Expect(config.Healthcheck.Test).To(Equal([]string{"NONE"}))
		Expect(config.StartupHealthCheck).To(BeNil())
	})

	It("podman update rejects invalid healthcheck settings before changing either check", func() {
		ctr := podmanTest.PodmanExitCleanly("create", "--network=none",
			"--health-cmd=true", "--health-timeout=3s", "--health-startup-cmd=true", "--health-startup-retries=1", ALPINE, "top").OutputToString()

		for _, tc := range []struct{ flag, message string }{
			{"--health-startup-timeout=invalid", "invalid healthcheck-timeout"},
			{"--health-on-failure=invalid", "invalid on-failure action"},
			{"--health-log-destination=/dev/null", "must be directory"},
		} {
			update := podmanTest.Podman([]string{"update", "--health-timeout=8s", "--health-startup-retries=2", tc.flag, ctr})
			update.WaitWithDefaultTimeout()
			Expect(update).To(ExitWithError(125, tc.message))
			config := podmanTest.InspectContainer(ctr)[0].Config
			Expect(config.Healthcheck.Timeout).To(Equal(3 * time.Second))
			Expect(config.StartupHealthCheck.Retries).To(Equal(1))
		}
	})

	It("podman update does not create a startup check when disabling an absent one", func() {
		ctr := podmanTest.PodmanExitCleanly("create", ALPINE, "top").OutputToString()
		podmanTest.PodmanExitCleanly("update", "--health-startup-cmd=none", ctr)
		Expect(podmanTest.InspectContainer(ctr)[0].Config.StartupHealthCheck).To(BeNil())
		podmanTest.PodmanExitCleanly("container", "clone", ctr)
		podmanTest.PodmanExitCleanly("update", "--health-cmd=true", "--health-interval=disable", ctr)
		podmanTest.PodmanExitCleanly("start", ctr)
		podmanTest.PodmanExitCleanly("healthcheck", "run", ctr)
	})

	It("podman update rejects a startup check when the regular command is disabled", func() {
		ctr := podmanTest.PodmanExitCleanly("create", "--network=none", "--no-healthcheck", ALPINE, "top").OutputToString()
		update := podmanTest.Podman([]string{"update", "--health-startup-cmd=true", ctr})
		update.WaitWithDefaultTimeout()
		Expect(update).To(ExitWithError(125, "cannot set a startup healthcheck"))
		Expect(podmanTest.InspectContainer(ctr)[0].Config.StartupHealthCheck).To(BeNil())

		podmanTest.PodmanExitCleanly("update", "--health-cmd=true", "--health-startup-cmd=true", ctr)
		update = podmanTest.Podman([]string{"update", "--health-cmd=none", "--health-startup-cmd=false", ctr})
		update.WaitWithDefaultTimeout()
		Expect(update).To(ExitWithError(125, "cannot set a startup healthcheck"))
		config := podmanTest.InspectContainer(ctr)[0].Config
		Expect(config.Healthcheck.Test).To(Equal([]string{"CMD-SHELL", "true"}))
		Expect(config.StartupHealthCheck.Test).To(Equal([]string{"CMD-SHELL", "true"}))

		podmanTest.PodmanExitCleanly("update", "--health-cmd=none", "--health-startup-cmd=none", ctr)
		config = podmanTest.InspectContainer(ctr)[0].Config
		Expect(config.Healthcheck.Test).To(Equal([]string{"NONE"}))
		Expect(config.StartupHealthCheck.Test).To(Equal([]string{"NONE"}))

		podmanTest.PodmanExitCleanly("update", "--health-cmd=true", "--health-interval=disable", ctr)
		podmanTest.PodmanExitCleanly("start", ctr)
		podmanTest.PodmanExitCleanly("healthcheck", "run", ctr)
		Expect(podmanTest.InspectContainer(ctr)[0].State.Health.Status).To(Equal("healthy"))
	})

	It("podman update keeps the startup check when the regular check was already disabled", func() {
		ctr := podmanTest.PodmanExitCleanly("create", "--network=none",
			"--health-cmd=none", "--health-startup-cmd=true", ALPINE, "top").OutputToString()
		podmanTest.PodmanExitCleanly("update", "--health-interval=10s", ctr)
		config := podmanTest.InspectContainer(ctr)[0].Config
		Expect(config.Healthcheck.Interval).To(Equal(10 * time.Second))
		Expect(config.StartupHealthCheck.Test).To(Equal([]string{"CMD-SHELL", "true"}))
	})

	It("podman update leaves a disabled healthcheck alone when changing the restart policy", func() {
		ctr := podmanTest.PodmanExitCleanly("create", "--network=none", "--health-cmd=true", ALPINE, "top").OutputToString()
		podmanTest.PodmanExitCleanly("update", "--no-healthcheck", ctr)
		podmanTest.PodmanExitCleanly("update", "--restart=on-failure:2", ctr)
		podmanTest.CheckContainerSingleField(ctr, ".HostConfig.RestartPolicy.MaximumRetryCount", "2")
		Expect(podmanTest.InspectContainer(ctr)[0].Config.Healthcheck.Test).To(Equal([]string{"NONE"}))
	})

	It("podman update container unspecified pid limit", func() {
		SkipIfRootless("many of these handlers are not enabled while rootless in CI")
		session := podmanTest.Podman([]string{"run", "-dt", "--pids-limit", "-1", ALPINE})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		ctrID := session.OutputToString()

		commonArgs := []string{
			"update",
			"--cpus", "5",
			ctrID,
		}

		session = podmanTest.Podman(commonArgs)
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		ctrID = session.OutputToString()

		// checking pids-limit was not changed after update when not specified as an option
		podmanTest.CheckFileInContainerSubstring(ctrID, "/sys/fs/cgroup/pids.max", "max")
	})

	It("podman update rootless cgroupfs unlimited pids-limit sets no limit", func() {
		SkipIfRemote("--cgroup-manager is a server option")
		SkipIfNotRootless("the pids limit is only omitted rootless")
		podmanTest.CgroupManager = "cgroupfs"
		testCtr := "test-ctr-name"
		podmanTest.PodmanExitCleanly("run", "-d", "--name", testCtr, ALPINE, "top")
		for _, limit := range []string{"-1", "0"} {
			podmanTest.PodmanExitCleanly("update", "--pids-limit", limit, testCtr)
			podmanTest.CheckContainerSingleField(testCtr, ".HostConfig.PidsLimit", "0")
		}
	})

	It("podman update container all options v2", func() {
		SkipIfRootless("many of these handlers are not enabled while rootless in CI")
		skipWithoutDevNullb0()
		session := podmanTest.Podman([]string{"run", "-dt", ALPINE})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		ctrID := session.OutputToString()

		commonArgs := []string{
			"update",
			"--cpus", "5",
			"--cpuset-cpus", "0",
			"--cpu-shares", "123",
			"--cpuset-mems", "0",
			"--memory", "1G",
			"--memory-swap", "2G",
			"--memory-reservation", "2G",
			"--blkio-weight", "123",
			"--device-read-bps", "/dev/nullb0:10mb",
			"--device-write-bps", "/dev/nullb0:10mb",
			"--device-read-iops", "/dev/nullb0:1000",
			"--device-write-iops", "/dev/nullb0:1000",
			"--pids-limit", "123",
			ctrID,
		}

		session = podmanTest.Podman(commonArgs)
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		ctrID = session.OutputToString()

		// checking cpu quota and period
		podmanTest.CheckFileInContainerSubstring(ctrID, "/sys/fs/cgroup/cpu.max", "500000")

		// checking blkio weight (as of 2024-05 this file does not exist on Debian 13)
		if err := fileutils.Exists("/sys/fs/cgroup/system.slice/io.bfq.weight"); err == nil {
			podmanTest.CheckFileInContainerSubstring(ctrID, "/sys/fs/cgroup/io.bfq.weight", "123")
		}

		// checking device-read/write-bps/iops
		podmanTest.CheckFileInContainerSubstring(ctrID, "/sys/fs/cgroup/io.max", "rbps=10485760 wbps=10485760 riops=1000 wiops=1000")

		// checking cpuset-cpus
		podmanTest.CheckFileInContainer(ctrID, "/sys/fs/cgroup/cpuset.cpus", "0")

		// checking cpuset-mems
		podmanTest.CheckFileInContainer(ctrID, "/sys/fs/cgroup/cpuset.mems", "0")

		// checking memory limit
		podmanTest.CheckFileInContainerSubstring(ctrID, "/sys/fs/cgroup/memory.max", "1073741824")

		// checking memory-swap
		podmanTest.CheckFileInContainerSubstring(ctrID, "/sys/fs/cgroup/memory.swap.max", "1073741824")

		// checking cpu-shares
		exec := podmanTest.PodmanExitCleanly("exec", ctrID, "cat", "/sys/fs/cgroup/cpu.weight")
		Expect(exec.OutputToString()).To(Or(ContainSubstring("5"), ContainSubstring("20")))

		// checking pids-limit
		podmanTest.CheckFileInContainerSubstring(ctrID, "/sys/fs/cgroup/pids.max", "123")
	})

	It("podman update keep original resources if not overridden", func() {
		SkipIfRootless("many of these handlers are not enabled while rootless in CI")
		session := podmanTest.Podman([]string{"run", "-dt", "--cpus", "5", ALPINE})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		session = podmanTest.Podman([]string{
			"update",
			"--memory", "1G",
			session.OutputToString(),
		})

		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		ctrID := session.OutputToString()

		podmanTest.CheckFileInContainerSubstring(ctrID, "/sys/fs/cgroup/cpu.max", "500000")
	})

	It("podman update persists changes", func() {
		SkipIfRootless("many of these handlers are not enabled while rootless in CI")

		memoryInspect := ".HostConfig.Memory"
		memoryCgroup := "/sys/fs/cgroup/memory.max"
		mem512m := "536870912"
		mem256m := "268435456"

		testCtr := "test-ctr-name"
		ctr1 := podmanTest.Podman([]string{"run", "-d", "--name", testCtr, "-m", "512m", ALPINE, "top"})
		ctr1.WaitWithDefaultTimeout()
		Expect(ctr1).Should(ExitCleanly())

		podmanTest.CheckContainerSingleField(testCtr, memoryInspect, mem512m)
		podmanTest.CheckFileInContainer(testCtr, memoryCgroup, mem512m)

		update := podmanTest.Podman([]string{"update", "-m", "256m", testCtr})
		update.WaitWithDefaultTimeout()
		Expect(update).Should(ExitCleanly())

		podmanTest.CheckContainerSingleField(testCtr, memoryInspect, mem256m)
		podmanTest.CheckFileInContainer(testCtr, memoryCgroup, mem256m)

		restart := podmanTest.Podman([]string{"restart", testCtr})
		restart.WaitWithDefaultTimeout()
		Expect(restart).Should(ExitCleanly())

		podmanTest.CheckContainerSingleField(testCtr, memoryInspect, mem256m)
		podmanTest.CheckFileInContainer(testCtr, memoryCgroup, mem256m)

		pause := podmanTest.Podman([]string{"pause", testCtr})
		pause.WaitWithDefaultTimeout()
		Expect(pause).Should(ExitCleanly())

		update2 := podmanTest.Podman([]string{"update", "-m", "512m", testCtr})
		update2.WaitWithDefaultTimeout()
		Expect(update2).Should(ExitCleanly())

		unpause := podmanTest.Podman([]string{"unpause", testCtr})
		unpause.WaitWithDefaultTimeout()
		Expect(unpause).Should(ExitCleanly())

		podmanTest.CheckContainerSingleField(testCtr, memoryInspect, mem512m)
		podmanTest.CheckFileInContainer(testCtr, memoryCgroup, mem512m)
	})

	It("podman update reverts changes the runtime rejects", func() {
		testCtr := "test-ctr-name"
		cid := podmanTest.PodmanExitCleanly("run", "-d", "--name", testCtr, ALPINE, "top").OutputToString()

		// No host has CPU 9999, so the runtime cannot apply this.
		update := podmanTest.Podman([]string{"update", "--cpuset-cpus", "9999", testCtr})
		update.WaitWithDefaultTimeout()
		Expect(update).Should(ExitWithError(125, "update"))

		// Running, inspect reads the on-disk spec; stopped, the stored config.
		podmanTest.CheckContainerSingleField(testCtr, ".HostConfig.CpusetCpus", "")
		podmanTest.PodmanExitCleanly("stop", "-t0", testCtr)
		podmanTest.CheckContainerSingleField(testCtr, ".HostConfig.CpusetCpus", "")
		podmanTest.PodmanExitCleanly("start", testCtr)

		events := podmanTest.PodmanExitCleanly("events", "--stream=false", "--filter", "event=update", "--filter", "container="+cid)
		Expect(events.OutputToStringArray()).To(BeEmpty())

		podmanTest.PodmanExitCleanly("update", "--restart", "always", testCtr)
		Eventually(func() []string {
			ev := podmanTest.PodmanExitCleanly("events", "--stream=false", "--filter", "event=update", "--filter", "container="+cid)
			return ev.OutputToStringArray()
		}, defaultWaitTimeout, 1).Should(HaveLen(1))
	})

	It("podman update sets restart policy", func() {
		restartPolicyName := ".HostConfig.RestartPolicy.Name"
		restartPolicyRetries := ".HostConfig.RestartPolicy.MaximumRetryCount"

		testCtr := "test-ctr-name"
		ctr1 := podmanTest.Podman([]string{"run", "-dt", "--name", testCtr, ALPINE, "top"})
		ctr1.WaitWithDefaultTimeout()
		Expect(ctr1).Should(ExitCleanly())

		podmanTest.CheckContainerSingleField(testCtr, restartPolicyName, "no")
		podmanTest.CheckContainerSingleField(testCtr, restartPolicyRetries, "0")

		update1 := podmanTest.Podman([]string{"update", "--restart", "on-failure:5", testCtr})
		update1.WaitWithDefaultTimeout()
		Expect(update1).Should(ExitCleanly())

		podmanTest.CheckContainerSingleField(testCtr, restartPolicyName, "on-failure")
		podmanTest.CheckContainerSingleField(testCtr, restartPolicyRetries, "5")

		update2 := podmanTest.Podman([]string{"update", "--restart", "always", testCtr})
		update2.WaitWithDefaultTimeout()
		Expect(update2).Should(ExitCleanly())

		podmanTest.CheckContainerSingleField(testCtr, restartPolicyName, "always")
		podmanTest.CheckContainerSingleField(testCtr, restartPolicyRetries, "0")
	})

	It("podman update sets/unsets environment variables", func() {
		testCtr := "test-ctr-name"

		// Test that the variable is not set.
		ctr1 := podmanTest.Podman([]string{"run", "--name", testCtr, ALPINE, "printenv", "FOO"})
		ctr1.WaitWithDefaultTimeout()
		Expect(ctr1).Should(Exit(1))

		// Test that variable can be set and existing variables are not overridden.
		update := podmanTest.Podman([]string{"update", "--env", "FOO=BAR", testCtr})
		update.WaitWithDefaultTimeout()
		Expect(update).Should(ExitCleanly())

		session := podmanTest.Podman([]string{"start", "--attach", testCtr})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())
		env := session.OutputToString()
		Expect(env).To(Equal("BAR"))

		session = podmanTest.Podman([]string{"inspect", testCtr, "--format", "{{.Config.Env}}"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())
		env = session.OutputToString()
		Expect(env).To(ContainSubstring("FOO=BAR"))
		Expect(env).To(ContainSubstring("PATH="))

		// Test that variable can be updated.
		update = podmanTest.Podman([]string{"update", "--env", "FOO=RAB", testCtr})
		update.WaitWithDefaultTimeout()
		Expect(update).Should(ExitCleanly())

		session = podmanTest.Podman([]string{"start", "--attach", testCtr})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())
		env = session.OutputToString()
		Expect(env).To(Equal("RAB"))

		session = podmanTest.Podman([]string{"inspect", testCtr, "--format", "{{.Config.Env}}"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())
		env = session.OutputToString()
		Expect(env).To(ContainSubstring("FOO=RAB"))
		Expect(env).To(ContainSubstring("PATH="))

		// Test that variable can be unset.
		update = podmanTest.Podman([]string{"update", "--unsetenv", "FOO", testCtr})
		update.WaitWithDefaultTimeout()
		Expect(update).Should(ExitCleanly())

		session = podmanTest.Podman([]string{"start", "--attach", testCtr})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(Exit(1))

		session = podmanTest.Podman([]string{"inspect", testCtr, "--format", "{{.Config.Env}}"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())
		env = session.OutputToString()
		Expect(env).ToNot(ContainSubstring("FOO"))
		Expect(env).To(ContainSubstring("PATH="))
	})

	It("podman update the latest container", func() {
		SkipIfRemote("--latest is local-only")

		restartPolicyName := ".HostConfig.RestartPolicy.Name"
		restartPolicyRetries := ".HostConfig.RestartPolicy.MaximumRetryCount"

		// Arrange an old container
		oldContainerName := "old-container"
		oldContainer := podmanTest.Podman([]string{"run", "-d", "--name", oldContainerName, ALPINE, "top"})
		oldContainer.WaitWithDefaultTimeout()
		Expect(oldContainer).Should(ExitCleanly())

		podmanTest.CheckContainerSingleField(oldContainerName, restartPolicyName, "no")
		podmanTest.CheckContainerSingleField(oldContainerName, restartPolicyRetries, "0")

		// Arrange a new container
		newContainerName := "new-container"
		newContainer := podmanTest.Podman([]string{"run", "-d", "--name", newContainerName, ALPINE, "top"})
		newContainer.WaitWithDefaultTimeout()
		Expect(newContainer).Should(ExitCleanly())

		podmanTest.CheckContainerSingleField(newContainerName, restartPolicyName, "no")
		podmanTest.CheckContainerSingleField(newContainerName, restartPolicyRetries, "0")

		// Test the latest is updated
		updatedContainer := podmanTest.Podman([]string{"update", "--restart", "on-failure:5", "--latest"})
		updatedContainer.WaitWithDefaultTimeout()
		Expect(updatedContainer).Should(ExitCleanly())

		podmanTest.CheckContainerSingleField(oldContainerName, restartPolicyName, "no")
		podmanTest.CheckContainerSingleField(oldContainerName, restartPolicyRetries, "0")
		podmanTest.CheckContainerSingleField(newContainerName, restartPolicyName, "on-failure")
		podmanTest.CheckContainerSingleField(newContainerName, restartPolicyRetries, "5")
	})
})
