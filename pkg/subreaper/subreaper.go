//go:build linux || freebsd

// Package subreaper makes the calling process a child subreaper: orphaned
// descendants are reparented to it, rather than to init, so it can reap them
// and collect their exit codes. This is what lets a process that started an
// OCI runtime with --detach wait for the process the runtime started.
//
// Being a subreaper is process-wide state, and it has a cost: every orphaned
// descendant becomes a child that must be reaped, or it stays a zombie until
// this process exits. The package therefore enables it only while at least
// one caller holds it, and coordinates concurrent callers itself.
package subreaper

import (
	"sync"

	"github.com/sirupsen/logrus"
)

var state struct {
	sync.Mutex
	users int
	// disable reverts enable; nil if the process was already a subreaper
	// before the first Acquire, in which case it is left as it was.
	disable func() error
}

// Acquire makes the calling process a child subreaper until the returned
// release function is called. Acquire may be called concurrently: the process
// remains a subreaper until every caller has released it. If the process was
// already a subreaper before the first call, it stays one.
//
// A process becomes a child only once the parent it had exits, so a caller
// must acquire before starting the process whose descendants it wants to reap,
// and release only once it has reaped them.
func Acquire() (release func(), err error) {
	state.Lock()
	defer state.Unlock()
	if state.users == 0 {
		disable, err := enable()
		if err != nil {
			return nil, err
		}
		state.disable = disable
	}
	state.users++
	return sync.OnceFunc(releaseOne), nil
}

func releaseOne() {
	state.Lock()
	defer state.Unlock()
	state.users--
	if state.users > 0 || state.disable == nil {
		return
	}
	if err := state.disable(); err != nil {
		logrus.Debugf("Releasing child subreaper status: %v", err)
	}
	state.disable = nil
}
