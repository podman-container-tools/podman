//go:build !remote

package libpod

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// hasTimeWait reports whether /proc/net/tcp lists a socket in TIME_WAIT
// with the given local port.
func hasTimeWait(t *testing.T, port int) bool {
	f, err := os.Open("/proc/net/tcp")
	require.NoError(t, err)
	defer f.Close()
	suffix := fmt.Sprintf(":%04X", port)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		// fields[1] is local_address, fields[3] is st; 06 is TCP_TIME_WAIT
		if len(fields) > 3 && strings.HasSuffix(fields[1], suffix) && fields[3] == "06" {
			return true
		}
	}
	require.NoError(t, scanner.Err())
	return false
}

// leaveTimeWait runs a connection to a server on 127.0.0.1 where the server
// closes first, like a service in a --network host container that exits, so
// the server port is left with a connection in TIME_WAIT. It returns the port.
func leaveTimeWait(t *testing.T) uint16 {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	port := l.Addr().(*net.TCPAddr).Port
	client, err := net.Dial("tcp4", l.Addr().String())
	require.NoError(t, err)
	server, err := l.Accept()
	require.NoError(t, err)
	require.NoError(t, l.Close())
	require.NoError(t, server.Close())
	_, err = client.Read(make([]byte, 1))
	require.ErrorIs(t, err, io.EOF)
	require.NoError(t, client.Close())
	require.Eventually(t, func() bool { return hasTimeWait(t, port) }, 5*time.Second, 10*time.Millisecond)
	return uint16(port)
}

func freePort(t *testing.T) uint16 {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()
	return uint16(l.Addr().(*net.TCPAddr).Port)
}

// TestBindPortTimeWait checks that connections in TIME_WAIT on a port do not
// prevent publishing it, see https://github.com/podman-container-tools/podman/issues/30545
func TestBindPortTimeWait(t *testing.T) {
	for _, hostIP := range []string{"", "127.0.0.1"} {
		for _, forceListen := range []bool{false, true} {
			t.Run(fmt.Sprintf("hostIP=%s/forceListen=%t", hostIP, forceListen), func(t *testing.T) {
				port := leaveTimeWait(t)
				sctpWarning := true
				f, err := bindPort("tcp", hostIP, port, false, &sctpWarning, forceListen)
				require.NoError(t, err)
				defer f.Close()

				// The reservation must still conflict with another one.
				_, err = bindPort("tcp", hostIP, port, false, &sctpWarning, false)
				require.ErrorIs(t, err, unix.EADDRINUSE)
				_, err = bindPort("tcp", hostIP, port, false, &sctpWarning, true)
				require.ErrorIs(t, err, unix.EADDRINUSE)
			})
		}
	}
}

// TestBindPortConflict checks that a port that is in use is not reserved.
func TestBindPortConflict(t *testing.T) {
	sctpWarning := true

	t.Run("reserved", func(t *testing.T) {
		port := freePort(t)
		f, err := bindPort("tcp", "", port, false, &sctpWarning, false)
		require.NoError(t, err)
		defer f.Close()

		_, err = bindPort("tcp", "", port, false, &sctpWarning, false)
		require.ErrorIs(t, err, unix.EADDRINUSE)
		_, err = bindPort("tcp", "127.0.0.1", port, false, &sctpWarning, false)
		require.ErrorIs(t, err, unix.EADDRINUSE)
	})

	t.Run("listening", func(t *testing.T) {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		require.NoError(t, err)
		defer l.Close()
		port := uint16(l.Addr().(*net.TCPAddr).Port)

		_, err = bindPort("tcp", "", port, false, &sctpWarning, false)
		require.ErrorIs(t, err, unix.EADDRINUSE)
		_, err = bindPort("tcp", "127.0.0.1", port, false, &sctpWarning, false)
		require.ErrorIs(t, err, unix.EADDRINUSE)
	})
}
