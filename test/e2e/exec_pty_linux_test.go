//go:build linux

package integration

import (
	"fmt"
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "go.podman.io/podman/v6/test/utils"
	"golang.org/x/sys/unix"
)

// openPTY returns a new pseudo-terminal's master and slave.
func openPTY() (*os.File, *os.File) {
	GinkgoHelper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	Expect(err).ToNot(HaveOccurred())
	Expect(unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0)).To(Succeed())
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	Expect(err).ToNot(HaveOccurred())
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	Expect(err).ToNot(HaveOccurred())
	return master, slave
}

var _ = Describe("Podman exec with a terminal on STDIN", func() {
	It("podman exec -i --no-session does not hand the terminal to the container", func() {
		SkipIfRemote("The --no-session flag is not supported for remote clients")

		ctrName := "no_session_pty_test"
		podmanTest.PodmanExitCleanly("run", "-d", "--name", ctrName, ALPINE, "top")

		master, slave := openPTY()
		defer master.Close()
		defer slave.Close()
		withPTY := PodmanExecOptions{Stdin: slave}

		// Without -t, the command must not see a TTY on STDIN, matching
		// a regular (conmon) exec.
		for _, noSession := range []string{"--no-session=false", "--no-session=true"} {
			execResult := podmanTest.PodmanExitCleanlyWithOptions(withPTY, "exec", "-i", noSession, ctrName, "sh", "-c", "[ -t 0 ] && echo tty || echo notty")
			Expect(execResult.OutputToString()).To(Equal("notty"), noSession)
		}

		// The terminal never reaches EOF; a command that ignores STDIN must
		// still complete promptly.
		execResult := podmanTest.PodmanWithOptions(withPTY, "exec", "-i", "--no-session", ctrName, "true")
		execResult.WaitWithTimeout(30)
		Expect(execResult).Should(ExitCleanly())

		// Input typed on the terminal still reaches the command.
		execResult = podmanTest.PodmanWithOptions(withPTY, "exec", "-i", "--no-session", ctrName, "sh", "-c", "read x; echo got:$x")
		_, err := master.WriteString("hello\n")
		Expect(err).ToNot(HaveOccurred())
		execResult.WaitWithTimeout(30)
		Expect(execResult).Should(ExitCleanly())
		Expect(execResult.OutputToString()).To(Equal("got:hello"))
	})
})
