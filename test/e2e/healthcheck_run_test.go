//go:build linux || freebsd

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.podman.io/podman/v6/libpod/define"
	. "go.podman.io/podman/v6/test/utils"
)

var _ = Describe("Podman healthcheck run", func() {
	It("podman healthcheck run bogus container", func() {
		session := podmanTest.Podman([]string{"healthcheck", "run", "foobar"})
		session.WaitWithDefaultTimeout()
		Expect(session).To(ExitWithError(125, `unable to look up foobar to perform a health check: no container with name or ID "foobar" found: no such container`))
	})

	It("podman disable healthcheck with --no-healthcheck on valid container", func() {
		SkipIfNotAMD64() // https://github.com/containers/podman/issues/28269
		session := podmanTest.Podman([]string{"run", "-dt", "--no-healthcheck", "--name", "hc", HEALTHCHECK_IMAGE})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())
		hc := podmanTest.Podman([]string{"healthcheck", "run", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(125, "has no defined healthcheck"))
	})

	It("podman run/create override image healthcheck configuration", func() {
		SkipIfNotAMD64() // https://github.com/containers/podman/issues/28269
		podmanTest.PodmanExitCleanly("run", "-dt", "--name", "hc", "--health-start-period", "10s", "--health-interval", "10s", "--health-timeout", "10s", "--health-retries", "2", HEALTHCHECK_IMAGE)
		hc := podmanTest.PodmanExitCleanly("container", "inspect", "--format", "{{.Config.Healthcheck.StartPeriod}}--{{.Config.Healthcheck.Interval}}--{{.Config.Healthcheck.Timeout}}--{{.Config.Healthcheck.Retries}}", "hc")
		Expect(hc.OutputToString()).To(Equal("10s--10s--10s--2"))

		podmanTest.PodmanExitCleanly("create", "-q", "--name", "hc1", "--health-start-period", "10s", "--health-interval", "10s", "--health-timeout", "10s", "--health-retries", "2", "quay.io/libpod/healthcheck:config-only", "ls")
		hc1 := podmanTest.PodmanExitCleanly("container", "inspect", "--format", "{{.Config.Healthcheck.StartPeriod}}--{{.Config.Healthcheck.Interval}}--{{.Config.Healthcheck.Timeout}}--{{.Config.Healthcheck.Retries}}", "hc1")
		Expect(hc1.OutputToString()).To(Equal("10s--10s--10s--2"))

		podmanTest.PodmanExitCleanly("run", "-dt", "--name", "hc2", "--health-start-period", "10s", "--health-interval", "disable", "--health-timeout", "10s", "--health-retries", "2", HEALTHCHECK_IMAGE)
		hc2 := podmanTest.PodmanExitCleanly("container", "inspect", "--format", "{{.Config.Healthcheck.StartPeriod}}--{{.Config.Healthcheck.Interval}}--{{.Config.Healthcheck.Timeout}}--{{.Config.Healthcheck.Retries}}", "hc2")
		Expect(hc2.OutputToString()).To(Equal("10s--0s--10s--2"))
	})

	It("podman disable healthcheck with --no-healthcheck must not show starting on status", func() {
		SkipIfNotAMD64() // https://github.com/containers/podman/issues/28269
		session := podmanTest.Podman([]string{"run", "-dt", "--no-healthcheck", "--name", "hc", HEALTHCHECK_IMAGE})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())
		hc := podmanTest.Podman([]string{"container", "inspect", "--format", "{{.State.Health}}", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitCleanly())
		Expect(hc.OutputToString()).To(Equal("<nil>"))
	})

	It("podman run healthcheck and logs should contain healthcheck output", func() {
		session := podmanTest.Podman([]string{
			"run", "--name", "test-logs", "-dt", "--health-interval", "1s",
			// echo -n is important for https://github.com/containers/podman/issues/23332
			"--health-cmd", "echo -n working", ALPINE, "sleep", "3600",
		})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		hc := podmanTest.Podman([]string{"healthcheck", "run", "test-logs"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitCleanly())

		// using json formatter here to make sure the newline is not part of the output string an just added by podman inspect
		hc = podmanTest.Podman([]string{"container", "inspect", "--format", "{{json (index .State.Healthcheck.Log 0).Output}}", "test-logs"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitCleanly())
		// exact output match for https://github.com/containers/podman/issues/23332
		Expect(string(hc.Out.Contents())).To(Equal("\"working\"\n"))
	})

	It("podman healthcheck from image's config (not container config)", func() {
		SkipIfNotAMD64() // https://github.com/containers/podman/issues/28269
		// Regression test for #12226: a health check may be defined in
		// the container or the container-config of an image.
		session := podmanTest.Podman([]string{"create", "-q", "--name", "hc", "quay.io/libpod/healthcheck:config-only", "ls"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())
		hc := podmanTest.Podman([]string{"container", "inspect", "--format", "{{.Config.Healthcheck}}", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitCleanly())
		Expect(hc.OutputToString()).To(Equal("{[CMD-SHELL curl -f http://localhost/ || exit 1] 0s 0s 5m0s 3s 3}"))
	})

	It("podman disable healthcheck with --health-cmd=none on valid container", func() {
		SkipIfNotAMD64() // https://github.com/containers/podman/issues/28269
		session := podmanTest.Podman([]string{"run", "-dt", "--health-cmd", "none", "--name", "hc", HEALTHCHECK_IMAGE})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())
		hc := podmanTest.Podman([]string{"healthcheck", "run", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(125, "has no defined healthcheck"))
	})

	It("podman healthcheck on valid container", func() {
		SkipIfNotAMD64() // https://github.com/containers/podman/issues/28269
		session := podmanTest.Podman([]string{"run", "-dt", "--name", "hc", HEALTHCHECK_IMAGE})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		// Buy a little time to get container running
		Eventually(func() int {
			hc := podmanTest.Podman([]string{"healthcheck", "run", "hc"})
			hc.WaitWithDefaultTimeout()
			return hc.ExitCode()
		}, 30*time.Second, 1*time.Second).Should(Equal(0))

		ps := podmanTest.Podman([]string{"ps"})
		ps.WaitWithDefaultTimeout()
		Expect(ps).Should(ExitCleanly())
		Expect(ps.OutputToString()).To(ContainSubstring("(healthy)"))
	})

	It("podman healthcheck that should fail", func() {
		SkipIfNotAMD64() // https://github.com/containers/podman/issues/28269
		session := podmanTest.Podman([]string{"run", "-q", "-dt", "--name", "hc", "quay.io/libpod/badhealthcheck:latest"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		hc := podmanTest.Podman([]string{"healthcheck", "run", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(1, ""))
	})

	It("podman healthcheck on stopped container", func() {
		SkipIfNotAMD64() // https://github.com/containers/podman/issues/28269
		session := podmanTest.Podman([]string{"run", "--name", "hc", HEALTHCHECK_IMAGE, "ls"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		hc := podmanTest.Podman([]string{"healthcheck", "run", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(125, "is not running: can only create exec sessions on running containers: container state improper"))
	})

	It("podman healthcheck on container without healthcheck", func() {
		session := podmanTest.Podman([]string{"run", "-dt", "--name", "hc", ALPINE, "top"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		hc := podmanTest.Podman([]string{"healthcheck", "run", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(125, "has no defined healthcheck"))
	})

	It("podman healthcheck should be starting", func() {
		session := podmanTest.Podman([]string{"run", "-dt", "--name", "hc", "--health-retries", "2", "--health-cmd", "ls /foo || exit 1", ALPINE, "top"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())
		inspect := podmanTest.InspectContainer("hc")
		Expect(inspect[0].State.Health).To(HaveField("Status", "starting"))
	})

	It("podman healthcheck --ignore-result exits 0 on failing healthcheck", func() {
		SkipIfNotAMD64() // https://github.com/containers/podman/issues/28269
		session := podmanTest.Podman([]string{"run", "-q", "-dt", "--name", "hc", "quay.io/libpod/badhealthcheck:latest"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		hc := podmanTest.Podman([]string{"healthcheck", "run", "--ignore-result", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(0, ""))
	})

	It("podman healthcheck failed checks in start-period should not change status", func() {
		session := podmanTest.Podman([]string{"run", "-dt", "--name", "hc", "--health-start-period", "2m", "--health-retries", "2", "--health-cmd", "ls /foo || exit 1", ALPINE, "top"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		hc := podmanTest.Podman([]string{"healthcheck", "run", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(1, ""))

		hc = podmanTest.Podman([]string{"healthcheck", "run", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(1, ""))

		hc = podmanTest.Podman([]string{"healthcheck", "run", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(1, ""))

		inspect := podmanTest.InspectContainer("hc")
		Expect(inspect[0].State.Health).To(HaveField("Status", "starting"))
		// test old podman compat (see #11645)
		Expect(inspect[0].State.Healthcheck()).To(HaveField("Status", "starting"))
	})

	It("podman healthcheck failed checks must reach retries before unhealthy ", func() {
		session := podmanTest.Podman([]string{"run", "-dt", "--name", "hc", "--health-retries", "2", "--health-cmd", "ls /foo || exit 1", ALPINE, "top"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		hc := podmanTest.Podman([]string{"healthcheck", "run", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(1, ""))

		inspect := podmanTest.InspectContainer("hc")
		Expect(inspect[0].State.Health).To(HaveField("Status", "starting"))

		hc = podmanTest.Podman([]string{"healthcheck", "run", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(1, ""))

		inspect = podmanTest.InspectContainer("hc")
		Expect(inspect[0].State.Health).To(HaveField("Status", define.HealthCheckUnhealthy))
		// test old podman compat (see #11645)
		Expect(inspect[0].State.Healthcheck()).To(HaveField("Status", define.HealthCheckUnhealthy))
	})

	It("podman healthcheck good check results in healthy even in start-period", func() {
		session := podmanTest.Podman([]string{"run", "-dt", "--name", "hc", "--health-start-period", "2m", "--health-retries", "2", "--health-cmd", "ls || exit 1", ALPINE, "top"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		hc := podmanTest.Podman([]string{"healthcheck", "run", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitCleanly())

		inspect := podmanTest.InspectContainer("hc")
		Expect(inspect[0].State.Health).To(HaveField("Status", define.HealthCheckHealthy))
	})

	It("podman healthcheck unhealthy but valid arguments check", func() {
		session := podmanTest.Podman([]string{"run", "-dt", "--name", "hc", "--health-retries", "2", "--health-cmd", "[\"ls\", \"/foo\"]", ALPINE, "top"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		hc := podmanTest.Podman([]string{"healthcheck", "run", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(1, ""))
	})

	// Run this test with and without healthcheck events, even without events
	// podman inspect and ps should still show accurate healthcheck results.
	for _, hcEvent := range []bool{true, false} {
		testName := "hc_events=" + strconv.FormatBool(hcEvent)
		It("podman healthcheck single healthy result changes failed to healthy "+testName, func() {
			if !hcEvent {
				path := filepath.Join(podmanTest.TempDir, "containers.conf")
				err := os.WriteFile(path, []byte("[engine]\nhealthcheck_events=false\n"), 0o644)
				Expect(err).ToNot(HaveOccurred())
				GinkgoT().Setenv("CONTAINERS_CONF_OVERRIDE", path)
				if IsRemote() {
					podmanTest.RestartRemoteService()
				}
			}

			session := podmanTest.Podman([]string{"run", "-dt", "--name", "hc", "--health-retries", "2", "--health-cmd", "ls /foo || exit 1", ALPINE, "top"})
			session.WaitWithDefaultTimeout()
			Expect(session).Should(ExitCleanly())

			hc := podmanTest.Podman([]string{"healthcheck", "run", "hc"})
			hc.WaitWithDefaultTimeout()
			Expect(hc).Should(ExitWithError(1, ""))

			inspect := podmanTest.InspectContainer("hc")
			Expect(inspect[0].State.Health).To(HaveField("Status", "starting"))

			hc = podmanTest.Podman([]string{"healthcheck", "run", "hc"})
			hc.WaitWithDefaultTimeout()
			Expect(hc).Should(ExitWithError(1, ""))

			inspect = podmanTest.InspectContainer("hc")
			Expect(inspect[0].State.Health).To(HaveField("Status", define.HealthCheckUnhealthy))

			// A repeated failed check keeps the unhealthy status.
			hc = podmanTest.Podman([]string{"healthcheck", "run", "hc"})
			hc.WaitWithDefaultTimeout()
			Expect(hc).Should(ExitWithError(1, ""))

			foo := podmanTest.Podman([]string{"exec", "hc", "touch", "/foo"})
			foo.WaitWithDefaultTimeout()
			Expect(foo).Should(ExitCleanly())

			hc = podmanTest.Podman([]string{"healthcheck", "run", "hc"})
			hc.WaitWithDefaultTimeout()
			Expect(hc).Should(ExitCleanly())
			podmanTest.PodmanExitCleanly("healthcheck", "run", "hc")
			podmanTest.PodmanExitCleanly("healthcheck", "run", "hc")

			inspect = podmanTest.InspectContainer("hc")
			Expect(inspect[0].State.Health).To(HaveField("Status", define.HealthCheckHealthy))

			// Test that events generated have correct status (#19237)
			events := podmanTest.PodmanExitCleanly("events", "--stream=false", "--filter", "container=hc", "--filter", "event=health_status", "--since", "1m")
			if hcEvent {
				eventsOut := events.OutputToStringArray()
				Expect(eventsOut).To(HaveLen(6))
				Expect(eventsOut[0]).To(ContainSubstring("health_status=starting"))
				Expect(eventsOut[1]).To(ContainSubstring("health_status=unhealthy"))
				Expect(eventsOut[2]).To(ContainSubstring("health_status=unhealthy"))
				Expect(eventsOut[3]).To(ContainSubstring("health_status=healthy"))
				Expect(eventsOut[4]).To(ContainSubstring("health_status=healthy"))
				Expect(eventsOut[5]).To(ContainSubstring("health_status=healthy"))
			} else {
				Expect(events.OutputToString()).To(BeEmpty())
			}

			// Test podman ps --filter health is working (#11687)
			ps := podmanTest.Podman([]string{"ps", "--filter", "health=healthy"})
			ps.WaitWithDefaultTimeout()
			Expect(ps).Should(ExitCleanly())
			Expect(ps.OutputToStringArray()).To(HaveLen(2))
			Expect(ps.OutputToString()).To(ContainSubstring("hc"))
		})
	}

	It("healthcheck_events_on_change emits only initial and changed statuses", func() {
		path := filepath.Join(podmanTest.TempDir, "containers.conf")
		err := os.WriteFile(path, []byte("[engine]\nhealthcheck_events_on_change=true\n"), 0o644)
		Expect(err).ToNot(HaveOccurred())
		GinkgoT().Setenv("CONTAINERS_CONF_OVERRIDE", path)
		if IsRemote() {
			podmanTest.RestartRemoteService()
		}

		podmanTest.PodmanExitCleanly("run", "-dt", "--name", "hc-on-change", "--health-retries", "2", "--health-cmd", "ls /foo || exit 1", ALPINE, "top")

		hc := podmanTest.Podman([]string{"healthcheck", "run", "hc-on-change"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(1, ""))

		hc = podmanTest.Podman([]string{"healthcheck", "run", "hc-on-change"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(1, ""))

		hc = podmanTest.Podman([]string{"healthcheck", "run", "hc-on-change"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(1, ""))

		podmanTest.PodmanExitCleanly("exec", "hc-on-change", "touch", "/foo")

		podmanTest.PodmanExitCleanly("healthcheck", "run", "hc-on-change")
		podmanTest.PodmanExitCleanly("healthcheck", "run", "hc-on-change")
		podmanTest.PodmanExitCleanly("healthcheck", "run", "hc-on-change")

		inspect := podmanTest.InspectContainer("hc-on-change")
		Expect(inspect[0].State.Health).To(HaveField("Status", define.HealthCheckHealthy))

		events := podmanTest.PodmanExitCleanly("events", "--stream=false", "--filter", "container=hc-on-change", "--filter", "event=health_status", "--since", "1m")
		eventLines := events.OutputToStringArray()
		Expect(eventLines).To(HaveLen(3))
		Expect(eventLines[0]).To(ContainSubstring("health_status=starting"))
		Expect(eventLines[1]).To(ContainSubstring("health_status=unhealthy"))
		Expect(eventLines[2]).To(ContainSubstring("health_status=healthy"))
	})

	It("healthcheck_events_on_change with pause and unpause", func() {
		// pausing needs the cgroup freezer, use the same guard as the pause tests
		b, err := os.ReadFile("/proc/self/cgroup")
		if err != nil {
			Skip("cannot read self cgroup")
		}
		freezePath := filepath.Join("/sys/fs/cgroup", strings.TrimSuffix(strings.Replace(string(b), "0::", "", 1), "\n"), "cgroup.freeze")
		if _, err := os.Stat(freezePath); err != nil {
			Skip("freezer controller not available on the current kernel")
		}

		path := filepath.Join(podmanTest.TempDir, "containers.conf")
		err = os.WriteFile(path, []byte("[engine]\nhealthcheck_events_on_change=true\n"), 0o644)
		Expect(err).ToNot(HaveOccurred())
		GinkgoT().Setenv("CONTAINERS_CONF_OVERRIDE", path)
		if IsRemote() {
			podmanTest.RestartRemoteService()
		}

		healthStatus := func() string {
			inspect := podmanTest.PodmanExitCleanly("inspect", "--format", "{{.State.Health.Status}}", "hc-pause")
			return inspect.OutputToString()
		}
		healthLogLen := func() string {
			inspect := podmanTest.PodmanExitCleanly("inspect", "--format", "{{len .State.Health.Log}}", "hc-pause")
			return inspect.OutputToString()
		}
		healthEvents := func() []string {
			events := podmanTest.PodmanExitCleanly("events", "--stream=false", "--filter", "container=hc-pause", "--filter", "event=health_status", "--since", "1m")
			return events.OutputToStringArray()
		}

		// "disable" keeps the timers out of the test, every check is run manually.
		podmanTest.PodmanExitCleanly("run", "-dt", "--name", "hc-pause", "--health-interval", "disable", "--health-cmd", "ls /foo", ALPINE, "top")
		podmanTest.PodmanExitCleanly("exec", "hc-pause", "touch", "/foo")

		// The first passing check is a change, the repeated one is not.
		podmanTest.PodmanExitCleanly("healthcheck", "run", "hc-pause")
		podmanTest.PodmanExitCleanly("healthcheck", "run", "hc-pause")
		Expect(healthStatus()).To(Equal(define.HealthCheckHealthy))
		Expect(healthLogLen()).To(Equal("2"))
		Expect(healthEvents()).To(HaveLen(1))

		// Pausing neither touches the health status/log nor emits an event.
		podmanTest.PodmanExitCleanly("pause", "hc-pause")
		Expect(healthStatus()).To(Equal(define.HealthCheckHealthy))
		Expect(healthLogLen()).To(Equal("2"))
		Expect(healthEvents()).To(HaveLen(1))

		// Unpausing keeps the log but marks the persisted status as reset, it
		// does not emit an event on its own.
		podmanTest.PodmanExitCleanly("unpause", "hc-pause")
		Expect(healthStatus()).To(Equal(define.HealthCheckReset))
		Expect(healthLogLen()).To(Equal("2"))
		Expect(healthEvents()).To(HaveLen(1))

		// The first check after unpause reports the status change, a repeated
		// one is not a change anymore.
		podmanTest.PodmanExitCleanly("healthcheck", "run", "hc-pause")
		Expect(healthStatus()).To(Equal(define.HealthCheckHealthy))
		Expect(healthLogLen()).To(Equal("3"))
		Expect(healthEvents()).To(HaveLen(2))

		podmanTest.PodmanExitCleanly("healthcheck", "run", "hc-pause")
		Expect(healthEvents()).To(HaveLen(2))

		for _, event := range healthEvents() {
			Expect(event).To(ContainSubstring("health_status=healthy"))
		}
	})

	It("hc logs do not include exec events", func() {
		session := podmanTest.Podman([]string{"run", "-dt", "--name", "hc", "--health-cmd", "true", "--health-interval", "5s", "alpine", "sleep", "60"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())
		hc := podmanTest.Podman([]string{"healthcheck", "run", "hc"})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitCleanly())
		hcLogs := podmanTest.Podman([]string{"events", "--stream=false", "--filter", "container=hc", "--filter", "event=exec_died", "--filter", "event=exec", "--since", "1m"})
		hcLogs.WaitWithDefaultTimeout()
		Expect(hcLogs).Should(ExitCleanly())
		hcLogsArray := hcLogs.OutputToStringArray()
		Expect(hcLogsArray).To(BeEmpty())
	})

	It("stopping and then starting a container with healthcheck cmd", func() {
		session := podmanTest.Podman([]string{"run", "-dt", "--name", "hc", "--health-cmd", "[\"ls\", \"/foo\"]", ALPINE, "top"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		podmanTest.StopContainer("hc")

		startAgain := podmanTest.Podman([]string{"start", "hc"})
		startAgain.WaitWithDefaultTimeout()
		Expect(startAgain).Should(ExitCleanly())
		Expect(startAgain.OutputToString()).To(Equal("hc"))
		Expect(startAgain.ErrorToString()).To(Equal(""))
	})

	It("Verify default time is used and no utf-8 escapes", func() {
		cwd, err := os.Getwd()
		Expect(err).ToNot(HaveOccurred())

		podmanTest.AddImageToRWStore(ALPINE)
		// Write target and fake files
		containerfile := fmt.Sprintf(`FROM %s
HEALTHCHECK CMD ls -l / 2>&1`, ALPINE)
		containerfilePath := filepath.Join(podmanTest.TempDir, "Containerfile")
		err = os.WriteFile(containerfilePath, []byte(containerfile), 0o644)
		Expect(err).ToNot(HaveOccurred())
		defer func() {
			Expect(os.Chdir(cwd)).To(Succeed())
		}()

		// make cwd as context root path
		Expect(os.Chdir(podmanTest.TempDir)).To(Succeed())

		session := podmanTest.Podman([]string{"build", "--format", "docker", "-t", "test", "."})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())

		// Check if image inspect contains CMD-SHELL generated by healthcheck.
		session = podmanTest.Podman([]string{"image", "inspect", "--format", "{{.Config.Healthcheck}}", "test"})
		session.WaitWithDefaultTimeout()
		Expect(session).Should(ExitCleanly())
		Expect(session.OutputToString()).To(ContainSubstring("CMD-SHELL"))

		run := podmanTest.Podman([]string{"run", "-dt", "--name", "hctest", "test", "ls"})
		run.WaitWithDefaultTimeout()
		Expect(run).Should(ExitCleanly())

		inspect := podmanTest.InspectContainer("hctest")
		// Check to make sure a default time value was added
		Expect(inspect[0].Config.Healthcheck.Timeout).To(BeNumerically("==", 30000000000))
		// Check to make sure a default time interval value was added
		Expect(inspect[0].Config.Healthcheck.Interval).To(BeNumerically("==", 30000000000))
		// Check to make sure characters were not coerced to utf8
		Expect(inspect[0].Config.Healthcheck).To(HaveField("Test", []string{"CMD-SHELL", "ls -l / 2>&1"}))
	})

	It("Startup healthcheck success transitions to regular healthcheck", func() {
		ctrName := "hcCtr"
		ctrRun := podmanTest.Podman([]string{"run", "-dt", "--name", ctrName, "--health-cmd", "echo regular", "--health-startup-cmd", "cat /test", ALPINE, "top"})
		ctrRun.WaitWithDefaultTimeout()
		Expect(ctrRun).Should(ExitCleanly())

		inspect := podmanTest.InspectContainer(ctrName)
		Expect(inspect[0].State.Health).To(HaveField("Status", "starting"))

		hc := podmanTest.Podman([]string{"healthcheck", "run", ctrName})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitWithError(1, ""))

		exec := podmanTest.Podman([]string{"exec", ctrName, "sh", "-c", "touch /test && echo startup > /test"})
		exec.WaitWithDefaultTimeout()
		Expect(exec).Should(ExitCleanly())

		hc = podmanTest.Podman([]string{"healthcheck", "run", ctrName})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitCleanly())

		inspect = podmanTest.InspectContainer(ctrName)
		Expect(inspect[0].State.Health).To(HaveField("Status", define.HealthCheckHealthy))

		hc = podmanTest.Podman([]string{"healthcheck", "run", ctrName})
		hc.WaitWithDefaultTimeout()
		Expect(hc).Should(ExitCleanly())

		inspect = podmanTest.InspectContainer(ctrName)
		Expect(inspect[0].State.Health).To(HaveField("Status", define.HealthCheckHealthy))

		// Test podman ps --filter health is working (#11687)
		ps := podmanTest.Podman([]string{"ps", "--filter", "health=healthy"})
		ps.WaitWithDefaultTimeout()
		Expect(ps).Should(ExitCleanly())
		Expect(ps.OutputToStringArray()).To(HaveLen(2))
		Expect(ps.OutputToString()).To(ContainSubstring("hc"))
	})

	It("podman healthcheck - health timeout", func() {
		ctrName := "c-h-" + RandomString(6)
		podmanTest.PodmanExitCleanly("run", "-d", "--name", ctrName, "--health-cmd", "top", "--health-timeout=3s", ALPINE, "top")

		hc := podmanTest.Podman([]string{"healthcheck", "run", ctrName})
		hc.WaitWithTimeout(10)
		Expect(hc).Should(ExitWithError(125, "Error: healthcheck command exceeded timeout of 3s"))
	})

	It("podman healthcheck - startup health timeout shorter than regular timeout", func() {
		ctrName := "c-h-" + RandomString(6)
		podmanTest.PodmanExitCleanly(
			"run", "-d", "--name", ctrName,
			"--health-cmd", "true",
			"--health-interval=disable",
			"--health-timeout=10s",
			"--health-startup-cmd", "top",
			"--health-startup-interval=disable",
			"--health-startup-timeout=2s",
			ALPINE, "top",
		)

		hc := podmanTest.Podman([]string{"healthcheck", "run", ctrName})
		hc.WaitWithTimeout(15)
		Expect(hc).Should(ExitWithError(125, "Error: healthcheck command exceeded timeout of 2s"))
	})

	It("podman healthcheck - startup health timeout longer than regular timeout", func() {
		ctrName := "c-h-" + RandomString(6)
		podmanTest.PodmanExitCleanly(
			"run", "-d", "--name", ctrName,
			"--health-cmd", "top",
			"--health-interval=disable",
			"--health-timeout=1s",
			"--health-startup-cmd", "sleep 3",
			"--health-startup-interval=disable",
			"--health-startup-timeout=10s",
			ALPINE, "top",
		)

		hc := podmanTest.Podman([]string{"healthcheck", "run", ctrName})
		hc.WaitWithTimeout(15)
		Expect(hc).Should(ExitCleanly())

		hc = podmanTest.Podman([]string{"healthcheck", "run", ctrName})
		hc.WaitWithTimeout(10)
		Expect(hc).Should(ExitWithError(125, "Error: healthcheck command exceeded timeout of 1s"))
	})

	It("podman healthcheck startup command is not set with startup period", func() {
		ctrName := "hc-" + RandomString(6)
		session := podmanTest.PodmanExitCleanly("run", "-d", "--name", ctrName, "--health-cmd", "stat /tmp/health", "--health-start-period=15s", "--health-startup-interval=5s", ALPINE, "top")
		session.WaitWithTimeout(10)

		hc := podmanTest.Podman([]string{"healthcheck", "run", ctrName})
		hc.WaitWithTimeout(10)
		Expect(hc.OutputToString()).Should(BeEquivalentTo("starting"))
	})

	It("podman healthcheck startup command is set with startup period", func() {
		ctrName := "test-regression"
		session := podmanTest.Podman([]string{
			"run", "-d",
			"--name", ctrName,
			"--health-cmd", "stat /tmp/ready",
			"--health-startup-cmd", "stat /tmp/ready",
			"--health-start-period=2s",
			"--health-startup-interval=500ms",
			"--health-retries=3",
			TESTIMAGE,
			"sh", "-c",
			"sleep 3 && touch /tmp/ready && sleep infinity",
		})
		session.WaitWithTimeout(2)

		// Check the status of container, it is starting within the start period
		hc := podmanTest.Podman([]string{"healthcheck", "run", ctrName})
		hc.WaitWithTimeout(1)
		Expect(hc.OutputToString()).Should(BeEquivalentTo("starting"))

		// Check the status of container, it has to be unhealthy after start period
		Eventually(func() string {
			hc := podmanTest.Podman([]string{"healthcheck", "run", ctrName})
			hc.WaitWithTimeout(1)
			return hc.OutputToString()
		}, 3*time.Second, 200*time.Millisecond).Should(BeEquivalentTo("unhealthy"))

		Eventually(func() int {
			hc := podmanTest.Podman([]string{"healthcheck", "run", ctrName})
			hc.WaitWithTimeout(1)
			return hc.ExitCode()
		}, 5*time.Second, 200*time.Millisecond).Should(Equal(0))
	})
})
