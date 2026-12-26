package e2e_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/moby/moby/client"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gexec"
	"go.podman.io/podman/v6/pkg/machine/define"
)

var _ = Describe("WSL API forwarding recovery", func() {
	// Regression test for https://github.com/podman-container-tools/podman/issues/30318
	It("restarts win-sshproxy via podman system ensure-api-forwarding after it exits", func() {
		skipIfNotVmtype(define.WSLVirt, "API forwarding recovery requires the WSL provider")

		name := randomString()

		// withNow starts the machine as part of init; initMachine also
		// registers machine rm --force cleanup.
		i := new(initMachine)
		initSession, err := mb.setName(name).setCmd(i.withImage(mb.imagePath).withNow()).run()
		Expect(err).ToNot(HaveOccurred())
		Expect(initSession).To(Exit(0))

		inspectJSON := new(inspectMachine)
		inspectSession, err := mb.setName(name).setCmd(inspectJSON).run()
		Expect(err).ToNot(HaveOccurred())
		Expect(inspectSession).To(Exit(0))

		inspectInfo, code, err := mb.toInspectInfo()
		Expect(err).ToNot(HaveOccurred())
		Expect(code).To(Equal(0))
		Expect(inspectInfo).To(HaveLen(1))
		Expect(inspectInfo[0].ConnectionInfo.PodmanPipe).ToNot(BeNil())
		pipePath := inspectInfo[0].ConnectionInfo.PodmanPipe.GetPath()
		runtimeDir := filepath.Dir(inspectInfo[0].ConnectionInfo.PodmanSocket.Path)
		lastUp := inspectInfo[0].LastUp

		pipeExists := func() bool {
			_, err := os.Stat(pipePath)
			return err == nil
		}
		proxyPID := func() int {
			return apiProxyPID(name, runtimeDir)
		}
		pingPipe := func() error {
			cli, err := client.New(client.WithHost(NamedPipeProto + filepath.ToSlash(pipePath)))
			if err != nil {
				return err
			}
			_, err = cli.Ping(context.Background(), client.PingOptions{})
			return err
		}
		helperRestart := func() {
			session, err := runWrapper(mb.podmanBinary, []string{"system", "ensure-api-forwarding"}, nil, defaultTimeout, true)
			Expect(err).ToNot(HaveOccurred())
			Expect(session).To(Exit(0))
		}

		Eventually(pipeExists, 30*time.Second).Should(BeTrue())
		Eventually(pingPipe, 30*time.Second).Should(Succeed())
		initialPID := proxyPID()
		Expect(processExists(initialPID)).To(BeTrue())

		killProxyAndVerifyDown := func() int {
			pid := proxyPID()
			proxy, err := os.FindProcess(pid)
			Expect(err).ToNot(HaveOccurred())
			Expect(proxy.Kill()).To(Succeed())
			Eventually(func() bool { return processExists(pid) }, 30*time.Second).Should(BeFalse())
			Eventually(pipeExists, 30*time.Second).Should(BeFalse())
			return pid
		}

		// Simulate the MSI Restart Manager terminating win-sshproxy during
		// an upgrade: the WSL VM keeps running but the API pipe disappears.
		// The installer invokes `podman system ensure-api-forwarding` to recover.
		killedPID := killProxyAndVerifyDown()

		helperRestart()

		Eventually(pipeExists, 30*time.Second).Should(BeTrue())
		Eventually(pingPipe, 30*time.Second).Should(Succeed())
		Expect(processExists(proxyPID())).To(BeTrue())
		Expect(proxyPID()).ToNot(Equal(killedPID))

		// Recovery must not restart the VM.
		inspectInfo, code, err = mb.toInspectInfo()
		Expect(err).ToNot(HaveOccurred())
		Expect(code).To(Equal(0))
		Expect(inspectInfo).To(HaveLen(1))
		Expect(inspectInfo[0].LastUp).To(Equal(lastUp))

		// A second kill must be recovered by another helper invocation.
		killProxyAndVerifyDown()
		helperRestart()

		Eventually(pipeExists, 30*time.Second).Should(BeTrue())
		Eventually(pingPipe, 30*time.Second).Should(Succeed())

		// With forwarding healthy, the helper must not restart the proxy:
		// the recorded PID stays the same and only one win-sshproxy process
		// exists.
		stablePID := proxyPID()
		helperRestart()
		Eventually(func() int { return proxyPID() }, 30*time.Second).Should(Equal(stablePID))

		proxyCount := func() int {
			out, err := pgrep("win-sshproxy.exe")
			if err != nil {
				return 0
			}
			return strings.Count(out, ".exe")
		}
		Eventually(proxyCount, 30*time.Second).Should(Equal(1))
	})
})
