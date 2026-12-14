/*

The remote package provides the pieces to allow Ginkgo test suites to report to remote listeners.
This is used, primarily, to enable streaming parallel test output but has, in principal, broader applications (e.g. streaming test output to a browser).

*/

package parallel_support

import (
	"io"
	"net"
	"net/http"
	"net/rpc"

	"github.com/onsi/ginkgo/v2/reporters"
	"github.com/onsi/ginkgo/v2/types"
)

/*
RPCServer spins up on an automatically selected port and listens for communication from the forwarding reporter.
It then forwards that communication to attached reporters.
*/
type RPCServer struct {
	listener net.Listener
	handler  *ServerHandler
	conns    *connTracker
}

// Create a new server, automatically selecting a port
func newRPCServer(parallelTotal int, reporter reporters.Reporter) (*RPCServer, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	conns := &connTracker{}
	handler := newServerHandler(parallelTotal, reporter)
	handler.conns = conns
	return &RPCServer{
		listener: conns.track(listener),
		handler:  handler,
		conns:    conns,
	}, nil
}

// Start the server.  You don't need to `go s.Start()`, just `s.Start()`
func (server *RPCServer) Start() {
	httpServer := &http.Server{}
	httpServer.Handler = http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		// each connection gets its own rpc server so the handler it registers knows which connection a message arrived on
		rpcServer := rpc.NewServer()
		rpcServer.RegisterName("Server", &connHandler{ServerHandler: server.handler, conns: server.conns, remoteAddr: request.RemoteAddr})
		rpcServer.ServeHTTP(writer, request)
	})

	go httpServer.Serve(server.listener)
}

// connHandler is the ServerHandler for one connection.  It records which process spoke on the connection before handing each message to the handler.
type connHandler struct {
	*ServerHandler
	conns      *connTracker
	remoteAddr string
}

func (handler *connHandler) SpecSuiteWillBegin(msg SuiteWillBeginMessage, void *Void) error {
	handler.conns.attribute(handler.remoteAddr, msg.Report.SuiteConfig.ParallelProcess)
	return handler.ServerHandler.SpecSuiteWillBegin(msg, void)
}

func (handler *connHandler) SpecWillRun(msg SpecWillRun, void *Void) error {
	handler.conns.attribute(handler.remoteAddr, msg.Proc)
	return handler.ServerHandler.SpecWillRun(msg, void)
}

func (handler *connHandler) DidRun(report types.SpecReport, void *Void) error {
	handler.conns.attribute(handler.remoteAddr, report.ParallelProcess)
	return handler.ServerHandler.DidRun(report, void)
}

func (handler *connHandler) SpecSuiteDidEnd(report types.Report, void *Void) error {
	handler.conns.attribute(handler.remoteAddr, report.SuiteConfig.ParallelProcess)
	return handler.ServerHandler.SpecSuiteDidEnd(report, void)
}

// Stop the server
func (server *RPCServer) Close() {
	server.listener.Close()
}

// The address the server can be reached it.  Pass this into the `ForwardingReporter`.
func (server *RPCServer) Address() string {
	return server.listener.Addr().String()
}

func (server *RPCServer) GetSuiteDone() chan any {
	return server.handler.done
}

func (server *RPCServer) GetOutputDestination() io.Writer {
	return server.handler.outputDestination
}

func (server *RPCServer) SetOutputDestination(w io.Writer) {
	server.handler.outputDestination = w
}

func (server *RPCServer) FinishWithMissingProcs() []MissingProc {
	server.conns.waitUntilIdle()
	return server.handler.FinishWithMissingProcs()
}

func (server *RPCServer) TreeMismatch() string {
	return server.handler.treeMismatch()
}

func (server *RPCServer) ProcExited(proc int, exit string, output func() string) {
	server.handler.ProcExited(proc, exit, output)
}
