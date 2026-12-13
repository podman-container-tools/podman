package parallel_support

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/onsi/ginkgo/v2/reporters"
	"github.com/onsi/ginkgo/v2/types"
)

type Void struct{}

var voidReceiver *Void = &Void{}
var voidSender Void

// MissingProc describes a parallel process that never reported the end of its suite
type MissingProc struct {
	Proc  int
	Began bool

	// SpecsDone is the number of specs and suite nodes the process had finished
	SpecsDone int
	// Running is what the process was in the middle of, or nil if it was between nodes
	Running *SpecWillRun
}

type procState struct {
	began  bool
	ended  bool
	exited bool

	// how the process exited, what it printed (read only when needed), and when; recorded only for a process that exited without ending its suite
	exitResult string
	output     func() string
	exitedAt   time.Time

	doneCount     int
	inFlight      *SpecWillRun
	inFlightSince time.Time

	specIdentities []string

	// each spec the process finished, without its output, so a process that vanishes can still be reported; dropped once the process reports its end
	finishedSpecs []finishedSpec
}

// finishedSpec keeps what identifies a finished spec and how it went, and drops what makes a report bulky:
// captured output, report entries, progress reports, spec events, and the stack traces of a failure.
// It is a struct of its own, rather than a SpecReport with fields cleared, because a SpecReport is over a kilobyte even when empty.
type finishedSpec struct {
	containerTexts                      []string
	containerLocations                  []types.CodeLocation
	containerLabels                     [][]string
	containerSemVerConstraints          [][]string
	containerComponentSemVerConstraints []map[string][]string

	leafType                       types.NodeType
	leafText                       string
	leafLocation                   types.CodeLocation
	leafLabels                     []string
	leafSemVerConstraints          []string
	leafComponentSemVerConstraints map[string][]string

	specPriority         int
	state                types.SpecState
	isSerial             bool
	isInOrderedContainer bool
	startTime, endTime   time.Time
	runTime              time.Duration
	parallelProcess      int
	runningInParallel    bool

	numAttempts           int
	maxFlakeAttempts      int
	maxMustPassRepeatedly int

	// where it failed, for a spec that failed
	failure *finishedSpecFailure
}

type finishedSpecFailure struct {
	message                   string
	forwardedPanic            string
	location                  types.CodeLocation
	failureNodeContext        types.FailureNodeContext
	failureNodeType           types.NodeType
	failureNodeLocation       types.CodeLocation
	failureNodeContainerIndex int
	additionalFailure         *finishedAdditionalFailure
}

type finishedAdditionalFailure struct {
	state   types.SpecState
	failure *finishedSpecFailure
}

func summarizeFailure(failure types.Failure) *finishedSpecFailure {
	summary := &finishedSpecFailure{
		message:                   failure.Message,
		forwardedPanic:            failure.ForwardedPanic,
		location:                  withoutStackTrace(failure.Location),
		failureNodeContext:        failure.FailureNodeContext,
		failureNodeType:           failure.FailureNodeType,
		failureNodeLocation:       withoutStackTrace(failure.FailureNodeLocation),
		failureNodeContainerIndex: failure.FailureNodeContainerIndex,
	}
	if failure.AdditionalFailure != nil {
		summary.additionalFailure = &finishedAdditionalFailure{state: failure.AdditionalFailure.State, failure: summarizeFailure(failure.AdditionalFailure.Failure)}
	}
	return summary
}

func (summary *finishedSpecFailure) failure() types.Failure {
	failure := types.Failure{
		Message:                   summary.message,
		ForwardedPanic:            summary.forwardedPanic,
		Location:                  summary.location,
		FailureNodeContext:        summary.failureNodeContext,
		FailureNodeType:           summary.failureNodeType,
		FailureNodeLocation:       summary.failureNodeLocation,
		FailureNodeContainerIndex: summary.failureNodeContainerIndex,
	}
	if summary.additionalFailure != nil {
		failure.AdditionalFailure = &types.AdditionalFailure{State: summary.additionalFailure.state, Failure: summary.additionalFailure.failure.failure()}
	}
	return failure
}

func summarizeFinishedSpec(report types.SpecReport) finishedSpec {
	spec := finishedSpec{
		containerTexts:                      report.ContainerHierarchyTexts,
		containerLocations:                  report.ContainerHierarchyLocations,
		containerLabels:                     report.ContainerHierarchyLabels,
		containerSemVerConstraints:          report.ContainerHierarchySemVerConstraints,
		containerComponentSemVerConstraints: report.ContainerHierarchyComponentSemVerConstraints,
		leafType:                            report.LeafNodeType,
		leafText:                            report.LeafNodeText,
		leafLocation:                        withoutStackTrace(report.LeafNodeLocation),
		leafLabels:                          report.LeafNodeLabels,
		leafSemVerConstraints:               report.LeafNodeSemVerConstraints,
		leafComponentSemVerConstraints:      report.LeafNodeComponentSemVerConstraints,
		specPriority:                        report.SpecPriority,
		state:                               report.State,
		isSerial:                            report.IsSerial,
		isInOrderedContainer:                report.IsInOrderedContainer,
		startTime:                           report.StartTime,
		endTime:                             report.EndTime,
		runTime:                             report.RunTime,
		parallelProcess:                     report.ParallelProcess,
		runningInParallel:                   report.RunningInParallel,
		numAttempts:                         report.NumAttempts,
		maxFlakeAttempts:                    report.MaxFlakeAttempts,
		maxMustPassRepeatedly:               report.MaxMustPassRepeatedly,
	}
	if report.Failed() {
		spec.failure = summarizeFailure(report.Failure)
	}
	return spec
}

func (spec finishedSpec) specReport() types.SpecReport {
	report := types.SpecReport{
		ContainerHierarchyTexts:                      spec.containerTexts,
		ContainerHierarchyLocations:                  spec.containerLocations,
		ContainerHierarchyLabels:                     spec.containerLabels,
		ContainerHierarchySemVerConstraints:          spec.containerSemVerConstraints,
		ContainerHierarchyComponentSemVerConstraints: spec.containerComponentSemVerConstraints,
		LeafNodeType:                                 spec.leafType,
		LeafNodeText:                                 spec.leafText,
		LeafNodeLocation:                             spec.leafLocation,
		LeafNodeLabels:                               spec.leafLabels,
		LeafNodeSemVerConstraints:                    spec.leafSemVerConstraints,
		LeafNodeComponentSemVerConstraints:           spec.leafComponentSemVerConstraints,
		SpecPriority:                                 spec.specPriority,
		State:                                        spec.state,
		IsSerial:                                     spec.isSerial,
		IsInOrderedContainer:                         spec.isInOrderedContainer,
		StartTime:                                    spec.startTime,
		EndTime:                                      spec.endTime,
		RunTime:                                      spec.runTime,
		ParallelProcess:                              spec.parallelProcess,
		RunningInParallel:                            spec.runningInParallel,
		NumAttempts:                                  spec.numAttempts,
		MaxFlakeAttempts:                             spec.maxFlakeAttempts,
		MaxMustPassRepeatedly:                        spec.maxMustPassRepeatedly,
	}
	if spec.failure != nil {
		report.Failure = spec.failure.failure()
	}
	return report
}

func withoutStackTrace(location types.CodeLocation) types.CodeLocation {
	location.FullStackTrace = ""
	return location
}

// ServerHandler is an RPC-compatible handler that is shared between the http server and the rpc server.
// It handles all the business logic to avoid duplication between the two servers

type ServerHandler struct {
	lock                   sync.Mutex
	cond                   *sync.Cond
	done                   chan any
	outputDestination      io.Writer
	reporter               reporters.Reporter
	beforeSuiteState       BeforeSuiteState
	reportBeforeSuiteState types.SpecState
	shouldAbort            bool
	counter                atomic.Int64

	procs []procState

	treeChecked       atomic.Bool
	treeDiagnostic    string
	finished          bool
	forwardedBegin    bool
	beginReport       types.Report
	aggregatedReport  types.Report
	reportHoldingArea []types.SpecReport

	// conns, when set, lets the handler tell whether a process that exited may still have unread messages
	conns         *connTracker
	drainDeadline time.Time
}

func newServerHandler(parallelTotal int, reporter reporters.Reporter) *ServerHandler {
	handler := &ServerHandler{
		reporter:         reporter,
		procs:            make([]procState, parallelTotal),
		beforeSuiteState: BeforeSuiteState{Data: nil, State: types.SpecStateInvalid},

		outputDestination: os.Stdout,
		done:              make(chan any),
	}
	handler.cond = sync.NewCond(&handler.lock)
	return handler
}

func (handler *ServerHandler) count(predicate func(procState) bool) int {
	n := 0
	for _, proc := range handler.procs {
		if predicate(proc) {
			n += 1
		}
	}
	return n
}

func (handler *ServerHandler) numBegan() int {
	return handler.count(func(p procState) bool { return p.began })
}

func (handler *ServerHandler) numEnded() int {
	return handler.count(func(p procState) bool { return p.ended })
}

func (handler *ServerHandler) validProc(proc int) bool {
	return proc >= 1 && proc <= len(handler.procs)
}

func (handler *ServerHandler) SpecSuiteWillBegin(msg SuiteWillBeginMessage, _ *Void) error {
	handler.lock.Lock()
	defer handler.lock.Unlock()

	report := msg.Report
	proc := report.SuiteConfig.ParallelProcess
	if !handler.validProc(proc) {
		return fmt.Errorf("received SpecSuiteWillBegin from unknown parallel process %d", proc)
	}
	handler.procs[proc-1].began = true
	handler.procs[proc-1].specIdentities = msg.SpecIdentities
	handler.beginReport = report
	handler.cond.Broadcast()

	// all summaries are identical, so it's fine to simply emit the last one of these
	if handler.numBegan() == len(handler.procs) {
		handler.forwardBeginAndHeldReports()
	}

	return nil
}

func (handler *ServerHandler) forwardBeginAndHeldReports() {
	if !handler.forwardedBegin {
		handler.forwardedBegin = true
		handler.reporter.SuiteWillBegin(handler.beginReport)
	}

	for _, summary := range handler.reportHoldingArea {
		handler.reporter.WillRun(summary)
		handler.reporter.DidRun(summary)
	}

	handler.reportHoldingArea = nil
}

func (handler *ServerHandler) SpecWillRun(msg SpecWillRun, _ *Void) error {
	handler.lock.Lock()
	defer handler.lock.Unlock()

	if !handler.validProc(msg.Proc) {
		return fmt.Errorf("received SpecWillRun from unknown parallel process %d", msg.Proc)
	}
	// net/rpc handles every request on its own goroutine, so a SpecWillRun can be handled after the DidRun that finishes it, or after the next one
	proc := &handler.procs[msg.Proc-1]
	if msg.Seq > proc.doneCount && (proc.inFlight == nil || msg.Seq > proc.inFlight.Seq) {
		proc.inFlight = &msg
		proc.inFlightSince = time.Now()
	}
	return nil
}

func (handler *ServerHandler) DidRun(report types.SpecReport, _ *Void) error {
	handler.lock.Lock()
	defer handler.lock.Unlock()

	if handler.validProc(report.ParallelProcess) {
		proc := &handler.procs[report.ParallelProcess-1]
		proc.doneCount += 1
		proc.finishedSpecs = append(proc.finishedSpecs, summarizeFinishedSpec(report))
		if proc.inFlight != nil && proc.inFlight.Seq <= proc.doneCount {
			proc.inFlight = nil
		}
	}

	if handler.forwardedBegin {
		handler.reporter.WillRun(report)
		handler.reporter.DidRun(report)
	} else {
		handler.reportHoldingArea = append(handler.reportHoldingArea, report)
	}

	return nil
}

func (handler *ServerHandler) SpecSuiteDidEnd(report types.Report, _ *Void) error {
	handler.lock.Lock()
	defer handler.lock.Unlock()

	proc := report.SuiteConfig.ParallelProcess
	if !handler.validProc(proc) {
		return fmt.Errorf("received SpecSuiteDidEnd from unknown parallel process %d", proc)
	}
	if handler.procs[proc-1].ended {
		return nil
	}
	handler.procs[proc-1].ended = true
	handler.procs[proc-1].finishedSpecs = nil
	if handler.numEnded() == 1 {
		handler.aggregatedReport = report
	} else {
		handler.aggregatedReport = handler.aggregatedReport.Add(report)
	}

	if handler.numEnded() == len(handler.procs) && !handler.finished {
		handler.finished = true
		handler.reporter.SuiteDidEnd(handler.aggregatedReport)
		close(handler.done)
	}

	return nil
}

// ProcExited records that a process exited.  output, which may be nil, is called only if the process turns out to have vanished.
func (handler *ServerHandler) ProcExited(proc int, exit string, output func() string) {
	handler.lock.Lock()
	defer handler.lock.Unlock()
	if handler.validProc(proc) {
		state := &handler.procs[proc-1]
		state.exited = true
		if !state.ended {
			state.exitResult, state.output, state.exitedAt = exit, output, time.Now()
		}
		handler.cond.Broadcast()
	}
}

// FinishWithMissingProcs ends a suite in which some processes never reported the end of their suite: it flushes held reports,
// reports the suite as failed with a reason per missing process, and signals done.  It returns those processes, or nil when there is nothing to finish.
func (handler *ServerHandler) FinishWithMissingProcs() []MissingProc {
	handler.lock.Lock()
	defer handler.lock.Unlock()
	if handler.finished {
		return nil
	}

	missing := []MissingProc{}
	missingProcs := []int{}
	for i, proc := range handler.procs {
		if !proc.ended {
			missing = append(missing, MissingProc{Proc: i + 1, Began: proc.began, SpecsDone: proc.doneCount, Running: proc.inFlight})
			missingProcs = append(missingProcs, i+1)
		}
	}
	if len(missing) == 0 || handler.numBegan() == 0 {
		return nil
	}

	handler.forwardBeginAndHeldReports()

	handler.finished = true
	handler.reporter.SuiteDidEnd(handler.reportWithMissingProcs(missingProcs))
	close(handler.done)
	return missing
}

// reportWithMissingProcs is the aggregated report of the processes that ended, as failed, together with what is known of each of the missing processes:
// the specs it finished, a failed spec for the one it was running, and the reason it is missing
func (handler *ServerHandler) reportWithMissingProcs(missingProcs []int) types.Report {
	report := handler.aggregatedReport
	if handler.numEnded() == 0 {
		report = handler.beginReport
		report.EndTime = time.Time{}
	}
	report.SuiteSucceeded = false
	report.SpecReports = slices.Clone(report.SpecReports)
	report.SpecialSuiteFailureReasons = slices.Clone(report.SpecialSuiteFailureReasons)

	for _, proc := range missingProcs {
		state := handler.procs[proc-1]
		for _, spec := range state.finishedSpecs {
			report.SpecReports = append(report.SpecReports, spec.specReport())
		}
		if state.inFlight != nil {
			report.SpecReports = append(report.SpecReports, handler.runningSpecReport(proc))
		}
		report.SpecialSuiteFailureReasons = append(report.SpecialSuiteFailureReasons, handler.failureReason(proc))
		if state.exitedAt.After(report.EndTime) {
			report.EndTime = state.exitedAt
		}
	}
	if report.EndTime.IsZero() {
		report.EndTime = time.Now()
	}
	report.RunTime = report.EndTime.Sub(report.StartTime)
	return report
}

func (handler *ServerHandler) describeExit(proc int) string {
	if exit := handler.procs[proc-1].exitResult; exit != "" {
		return " (" + exit + ")"
	}
	return ""
}

func (handler *ServerHandler) failureReason(proc int) string {
	state := handler.procs[proc-1]
	if !state.began {
		return fmt.Sprintf("Parallel process %d exited before it began the suite%s", proc, handler.describeExit(proc))
	}
	reason := fmt.Sprintf("Parallel process %d exited before reporting its results%s", proc, handler.describeExit(proc))
	if state.inFlight != nil {
		reason += fmt.Sprintf(", while running %s (%s)", state.inFlight.Description(), state.inFlight.LeafNodeLocation)
	}
	return reason
}

// runningSpecReport reports, as failed, the spec that proc was running when it vanished
func (handler *ServerHandler) runningSpecReport(proc int) types.SpecReport {
	state := handler.procs[proc-1]
	running := state.inFlight
	output := ""
	if state.output != nil {
		output = state.output()
	}
	// reporters index the container hierarchy's other fields in step with its texts, so they are present, though empty, for every container
	containers := len(running.ContainerHierarchyTexts)
	return types.SpecReport{
		ContainerHierarchyTexts:                      running.ContainerHierarchyTexts,
		ContainerHierarchyLocations:                  make([]types.CodeLocation, containers),
		ContainerHierarchyLabels:                     make([][]string, containers),
		ContainerHierarchySemVerConstraints:          make([][]string, containers),
		ContainerHierarchyComponentSemVerConstraints: make([]map[string][]string, containers),
		LeafNodeType:                                 running.LeafNodeType,
		LeafNodeText:                                 running.LeafNodeText,
		LeafNodeLocation:                             running.LeafNodeLocation,
		LeafNodeLabels:                               running.LeafNodeLabels,
		State:                                        types.SpecStateFailed,
		StartTime:                                    state.inFlightSince,
		EndTime:                                      state.exitedAt,
		RunTime:                                      state.exitedAt.Sub(state.inFlightSince),
		ParallelProcess:                              proc,
		RunningInParallel:                            true,
		NumAttempts:                                  1,
		Failure: types.Failure{
			Message:            fmt.Sprintf("Parallel process %d exited before this spec finished%s", proc, handler.describeExit(proc)),
			Location:           running.LeafNodeLocation,
			FailureNodeContext: types.FailureNodeIsLeafNode,
			FailureNodeType:    running.LeafNodeType,
		},
		CapturedStdOutErr: strings.TrimSpace(output),
	}
}

func (handler *ServerHandler) EmitOutput(output []byte, n *int) error {
	var err error
	*n, err = handler.outputDestination.Write(output)
	return err
}

func (handler *ServerHandler) EmitProgressReport(report types.ProgressReport, _ *Void) error {
	handler.lock.Lock()
	defer handler.lock.Unlock()
	handler.reporter.EmitProgressReport(report)
	return nil
}

func (handler *ServerHandler) procHasFinished(proc int) bool {
	state := handler.procs[proc-1]
	return state.ended || state.exited
}

func (handler *ServerHandler) haveNonprimaryProcsFinished() bool {
	for proc := 2; proc <= len(handler.procs); proc++ {
		if !handler.procHasFinished(proc) {
			return false
		}
	}
	return true
}

func (handler *ServerHandler) ReportBeforeSuiteCompleted(reportBeforeSuiteState types.SpecState, _ *Void) error {
	handler.lock.Lock()
	defer handler.lock.Unlock()
	handler.reportBeforeSuiteState = reportBeforeSuiteState

	return nil
}

func (handler *ServerHandler) ReportBeforeSuiteState(_ Void, reportBeforeSuiteState *types.SpecState) error {
	handler.lock.Lock()
	defer handler.lock.Unlock()
	if handler.reportBeforeSuiteState == types.SpecStateInvalid {
		if handler.procs[0].exited {
			return ErrorGone
		} else {
			return ErrorEarly
		}
	}
	*reportBeforeSuiteState = handler.reportBeforeSuiteState
	return nil
}

func (handler *ServerHandler) BeforeSuiteCompleted(beforeSuiteState BeforeSuiteState, _ *Void) error {
	handler.lock.Lock()
	defer handler.lock.Unlock()
	handler.beforeSuiteState = beforeSuiteState

	return nil
}

func (handler *ServerHandler) BeforeSuiteState(_ Void, beforeSuiteState *BeforeSuiteState) error {
	handler.lock.Lock()
	defer handler.lock.Unlock()
	if handler.beforeSuiteState.State == types.SpecStateInvalid {
		if handler.procs[0].exited {
			return ErrorGone
		} else {
			return ErrorEarly
		}
	}
	*beforeSuiteState = handler.beforeSuiteState
	return nil
}

func (handler *ServerHandler) HaveNonprimaryProcsFinished(_ Void, _ *Void) error {
	handler.lock.Lock()
	defer handler.lock.Unlock()
	if handler.haveNonprimaryProcsFinished() {
		return nil
	} else {
		return ErrorEarly
	}
}

// AggregatedNonprimaryProcsReport is what process 1 reads once the other processes have finished.  A process that exited without ending its suite
// is part of it: the report says the suite failed and why, and includes the specs the process finished and the one it was running.
func (handler *ServerHandler) AggregatedNonprimaryProcsReport(_ Void, report *types.Report) error {
	handler.lock.Lock()
	defer handler.lock.Unlock()
	if !handler.haveNonprimaryProcsFinished() {
		return ErrorEarly
	}
	vanished := []int{}
	for proc := 2; proc <= len(handler.procs); proc++ {
		if !handler.procs[proc-1].ended {
			vanished = append(vanished, proc)
		}
	}
	if len(vanished) == 0 {
		*report = handler.aggregatedReport
		return nil
	}

	// a process's last SpecWillRun can still be unread on its connection, and it is the only record of the spec the process was running
	if handler.conns != nil {
		if handler.drainDeadline.IsZero() {
			handler.drainDeadline = time.Now().Add(CONNECTION_DRAIN_TIMEOUT)
		}
		if handler.conns.mayHoldUnreadMessagesFrom(vanished) && time.Now().Before(handler.drainDeadline) {
			return ErrorEarly
		}
	}
	*report = handler.reportWithMissingProcs(vanished)
	return nil
}

func (handler *ServerHandler) Counter(_ Void, counter *int) error {
	// once the tree check has run the counter no longer needs the shared lock, which is held while the reporter renders
	if !handler.treeChecked.Load() {
		handler.checkSpecTrees()
	}
	if handler.treeDiagnostic != "" {
		return ErrorTreeMismatch
	}

	*counter = int(handler.counter.Add(1) - 1)
	return nil
}

// checkSpecTrees waits until all procs have shown their tree, so a tree that differs between procs is caught before any spec runs, then compares them once
func (handler *ServerHandler) checkSpecTrees() {
	handler.lock.Lock()
	defer handler.lock.Unlock()

	for !handler.everyProcBeganOrExited() {
		handler.cond.Wait()
	}
	if !handler.treeChecked.Load() {
		handler.treeDiagnostic = handler.compareSpecTrees()
		handler.treeChecked.Store(true)
	}
}

func (handler *ServerHandler) everyProcBeganOrExited() bool {
	for _, proc := range handler.procs {
		if !proc.began && !proc.exited {
			return false
		}
	}
	return true
}

// compareSpecTrees compares every process's spec identities with those of the lowest-numbered process that began, and describes the first difference
func (handler *ServerHandler) compareSpecTrees() string {
	reference := -1
	diagnostic := ""
	for i := range handler.procs {
		if !handler.procs[i].began {
			continue
		}
		if reference == -1 {
			reference = i
			continue
		}
		if diagnostic == "" {
			diagnostic = describeTreeDifference(reference+1, handler.procs[reference].specIdentities, i+1, handler.procs[i].specIdentities)
		}
	}
	for i := range handler.procs {
		handler.procs[i].specIdentities = nil
	}
	return diagnostic
}

func describeTreeDifference(procA int, treeA []string, procB int, treeB []string) string {
	n := min(len(treeA), len(treeB))
	index := n
	for i := 0; i < n; i++ {
		if treeA[i] != treeB[i] {
			index = i
			break
		}
	}
	if index == len(treeA) && index == len(treeB) {
		return ""
	}
	specAt := func(tree []string) string {
		if index < len(tree) {
			return tree[index]
		}
		return "(no spec: this process's tree ends after " + fmt.Sprintf("%d", len(tree)) + " specs)"
	}

	out := &strings.Builder{}
	fmt.Fprintf(out, "Ginkgo's parallel processes built different spec trees, so specs cannot be shared between them.\n\n")
	fmt.Fprintf(out, "  The first difference, comparing specs sorted by text and location, is at spec %d of %d:\n", index+1, max(len(treeA), len(treeB)))
	fmt.Fprintf(out, "    proc %d:  %s\n", procA, specAt(treeA))
	fmt.Fprintf(out, "    proc %d:  %s\n\n", procB, specAt(treeB))
	fmt.Fprintf(out, "Every parallel process must construct an identical tree: the same specs, with the same text, in the same places.\n")
	fmt.Fprintf(out, "Common causes:\n")
	fmt.Fprintf(out, "  - random values, timestamps or environment in spec or container text\n")
	fmt.Fprintf(out, "  - specs generated from data that differs between processes, such as a map with random keys\n")
	fmt.Fprintf(out, "  - a tree whose shape depends on GinkgoParallelProcess()\n")
	fmt.Fprintf(out, "To attach per-process data to a spec, use AddReportEntry or a Label instead of the spec's text.\n")
	fmt.Fprintf(out, "If your tree is deterministic and you still see this, please open an issue.\n")
	return out.String()
}

func (handler *ServerHandler) treeMismatch() string {
	handler.lock.Lock()
	defer handler.lock.Unlock()
	return handler.treeDiagnostic
}

func (handler *ServerHandler) Abort(_ Void, _ *Void) error {
	handler.lock.Lock()
	defer handler.lock.Unlock()
	handler.shouldAbort = true
	return nil
}

func (handler *ServerHandler) ShouldAbort(_ Void, shouldAbort *bool) error {
	handler.lock.Lock()
	defer handler.lock.Unlock()
	*shouldAbort = handler.shouldAbort
	return nil
}
