package parallel_support

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/onsi/ginkgo/v2/reporters"
	"github.com/onsi/ginkgo/v2/types"
)

type BeforeSuiteState struct {
	Data  []byte
	State types.SpecState
}

var ErrorGone = fmt.Errorf("gone")
var ErrorEarly = fmt.Errorf("early")
var ErrorTreeMismatch = fmt.Errorf("parallel processes built different spec trees")

var POLLING_INTERVAL = 50 * time.Millisecond

// SuiteWillBeginMessage is what a process sends when it begins its suite.  SpecIdentities holds one string for every spec in the
// process's tree, sorted, so the server can verify that every process built the same specs.
type SuiteWillBeginMessage struct {
	Report         types.Report
	SpecIdentities []string
}

// SpecWillRun tells the server that a process is about to run a spec or suite node, and carries enough of its identity to report it should the process vanish.
// Seq is the process's own 1-based count of the SpecWillRuns it has sent, which is also the number of DidRuns it will have sent once this spec is done.
type SpecWillRun struct {
	Proc int
	Seq  int

	ContainerHierarchyTexts []string
	LeafNodeType            types.NodeType
	LeafNodeText            string
	LeafNodeLocation        types.CodeLocation
	LeafNodeLabels          []string
}

// Description names what is running, as in "[It] a container a spec"
func (msg SpecWillRun) Description() string {
	return strings.TrimSpace(fmt.Sprintf("[%s] %s", msg.LeafNodeType, types.SpecReport{ContainerHierarchyTexts: msg.ContainerHierarchyTexts, LeafNodeText: msg.LeafNodeText}.FullText()))
}

type Server interface {
	Start()
	Close()
	Address() string
	// ProcExited tells the server that a process exited: exit describes how, and output, which may be nil, returns everything the process printed.  The server calls output only if it must report the process as vanished.
	ProcExited(proc int, exit string, output func() string)
	GetSuiteDone() chan any
	FinishWithMissingProcs() []MissingProc
	TreeMismatch() string
	GetOutputDestination() io.Writer
	SetOutputDestination(io.Writer)
}

type Client interface {
	Connect() bool
	Close() error

	PostSuiteWillBegin(report types.Report, specIdentities []string) error
	PostSpecWillRun(msg SpecWillRun)
	PostDidRun(report types.SpecReport) error
	PostSuiteDidEnd(report types.Report) error
	PostReportBeforeSuiteCompleted(state types.SpecState) error
	BlockUntilReportBeforeSuiteCompleted() (types.SpecState, error)
	PostSynchronizedBeforeSuiteCompleted(state types.SpecState, data []byte) error
	BlockUntilSynchronizedBeforeSuiteData() (types.SpecState, []byte, error)
	BlockUntilNonprimaryProcsHaveFinished() error
	BlockUntilAggregatedNonprimaryProcsReport() (types.Report, error)
	FetchNextCounter() (int, error)
	PostAbort() error
	ShouldAbort() bool
	PostEmitProgressReport(report types.ProgressReport) error
	Write(p []byte) (int, error)
}

func NewServer(parallelTotal int, reporter reporters.Reporter) (Server, error) {
	if os.Getenv("GINKGO_PARALLEL_PROTOCOL") == "HTTP" {
		return newHttpServer(parallelTotal, reporter)
	} else {
		return newRPCServer(parallelTotal, reporter)
	}
}

func NewClient(serverHost string) Client {
	if os.Getenv("GINKGO_PARALLEL_PROTOCOL") == "HTTP" {
		return newHttpClient(serverHost)
	} else {
		return newRPCClient(serverHost)
	}
}
