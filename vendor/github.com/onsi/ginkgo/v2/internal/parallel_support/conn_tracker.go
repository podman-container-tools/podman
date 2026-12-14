package parallel_support

import (
	"net"
	"slices"
	"sync"
	"time"
)

var CONNECTION_DRAIN_TIMEOUT = 2 * time.Second

// connTracker lets a server wait until every client connection has been fully handled.
// A process that dies right after posting a message that it did not wait on (SpecWillRun) leaves that message in the socket; the server only
// has everything the process said once the connection has been read to its end and closed.
//
// It also remembers which parallel processes have spoken on each open connection, so a caller can ask whether a particular process may still have unread messages.
type connTracker struct {
	lock    sync.Mutex
	open    int
	waiters []chan struct{}
	conns   map[string]*trackedConn
}

func (t *connTracker) track(listener net.Listener) net.Listener {
	return &trackedListener{Listener: listener, tracker: t}
}

func (t *connTracker) opened(conn *trackedConn) {
	t.lock.Lock()
	defer t.lock.Unlock()
	t.open += 1
	if t.conns == nil {
		t.conns = map[string]*trackedConn{}
	}
	t.conns[conn.RemoteAddr().String()] = conn
}

func (t *connTracker) closed(conn *trackedConn) {
	t.lock.Lock()
	defer t.lock.Unlock()
	t.open -= 1
	delete(t.conns, conn.RemoteAddr().String())
	if t.open == 0 {
		for _, waiter := range t.waiters {
			close(waiter)
		}
		t.waiters = nil
	}
}

// attribute records that the process proc has spoken on the open connection from remoteAddr
func (t *connTracker) attribute(remoteAddr string, proc int) {
	t.lock.Lock()
	defer t.lock.Unlock()
	if conn, ok := t.conns[remoteAddr]; ok && !slices.Contains(conn.procs, proc) {
		conn.procs = append(conn.procs, proc)
	}
}

// mayHoldUnreadMessagesFrom is true while a connection is open that has spoken for one of procs, or has not spoken for anyone yet
func (t *connTracker) mayHoldUnreadMessagesFrom(procs []int) bool {
	t.lock.Lock()
	defer t.lock.Unlock()
	for _, conn := range t.conns {
		if len(conn.procs) == 0 || slices.ContainsFunc(conn.procs, func(proc int) bool { return slices.Contains(procs, proc) }) {
			return true
		}
	}
	return false
}

func (t *connTracker) waitUntilIdle() {
	t.lock.Lock()
	if t.open == 0 {
		t.lock.Unlock()
		return
	}
	waiter := make(chan struct{})
	t.waiters = append(t.waiters, waiter)
	t.lock.Unlock()

	select {
	case <-waiter:
	case <-time.After(CONNECTION_DRAIN_TIMEOUT):
	}
}

type trackedListener struct {
	net.Listener
	tracker *connTracker
}

func (l *trackedListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	tracked := &trackedConn{Conn: conn, tracker: l.tracker}
	l.tracker.opened(tracked)
	return tracked, nil
}

type trackedConn struct {
	net.Conn
	tracker *connTracker
	once    sync.Once
	procs   []int
}

func (c *trackedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() { c.tracker.closed(c) })
	return err
}
