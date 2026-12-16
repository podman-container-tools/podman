package internal

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/onsi/ginkgo/v2/types"
)

type runOncePair struct {
	//nodeId should only run once...
	nodeID   uint
	nodeType types.NodeType
	//...for specs in a hierarchy that includes this context
	containerID uint
}

func (pair runOncePair) isZero() bool {
	return pair.nodeID == 0
}

func runOncePairForNode(node Node, containerID uint) runOncePair {
	return runOncePair{
		nodeID:      node.ID,
		nodeType:    node.NodeType,
		containerID: containerID,
	}
}

type runOncePairs []runOncePair

func runOncePairsForSpec(spec Spec) runOncePairs {
	pairs := runOncePairs{}

	containers := spec.Nodes.WithType(types.NodeTypeContainer)
	for _, node := range spec.Nodes {
		if node.NodeType.Is(types.NodeTypeBeforeAll | types.NodeTypeAfterAll) {
			pairs = append(pairs, runOncePairForNode(node, containers.FirstWithNestingLevel(node.NestingLevel-1).ID))
		} else if node.NodeType.Is(types.NodeTypeBeforeEach|types.NodeTypeJustBeforeEach|types.NodeTypeAfterEach|types.NodeTypeJustAfterEach) && node.MarkedOncePerOrdered {
			passedIntoAnOrderedContainer := false
			firstOrderedContainerDeeperThanNode := containers.FirstSatisfying(func(container Node) bool {
				passedIntoAnOrderedContainer = passedIntoAnOrderedContainer || container.MarkedOrdered
				return container.NestingLevel >= node.NestingLevel && passedIntoAnOrderedContainer
			})
			if firstOrderedContainerDeeperThanNode.IsZero() {
				continue
			}
			pairs = append(pairs, runOncePairForNode(node, firstOrderedContainerDeeperThanNode.ID))
		}
	}

	return pairs
}

func (pairs runOncePairs) runOncePairFor(nodeID uint) runOncePair {
	for i := range pairs {
		if pairs[i].nodeID == nodeID {
			return pairs[i]
		}
	}
	return runOncePair{}
}

func (pairs runOncePairs) hasRunOncePair(pair runOncePair) bool {
	for i := range pairs {
		if pairs[i] == pair {
			return true
		}
	}
	return false
}

func (pairs runOncePairs) hasBeforeAllFor(containerID uint) bool {
	for _, pair := range pairs.withType(types.NodeTypeBeforeAll) {
		if pair.containerID == containerID {
			return true
		}
	}
	return false
}

func (pairs runOncePairs) withType(nodeTypes types.NodeType) runOncePairs {
	count := 0
	for i := range pairs {
		if pairs[i].nodeType.Is(nodeTypes) {
			count++
		}
	}

	out, j := make(runOncePairs, count), 0
	for i := range pairs {
		if pairs[i].nodeType.Is(nodeTypes) {
			out[j] = pairs[i]
			j++
		}
	}
	return out
}

type group struct {
	suite          *Suite
	specs          Specs
	runOncePairs   map[uint]runOncePairs
	runOnceTracker map[runOncePair]types.SpecState
	// run-once after nodes whose paired setup has run and that have not run since
	openRunOnceAfterPairs map[runOncePair]bool
	// the run-once pair of each run-once node, by node ID
	runOncePairByNodeID map[uint]runOncePair
	// each run-once node with the scope it belongs to, by node ID and in spec order: built the first time a skipped spec tears a scope down
	runOnceNodes     map[uint]runOnceNode
	runOnceNodeOrder []uint
	// by pair, the index of a later spec found to run with the pair, or len(specs) when none will.  It holds until a spec runs.
	nextSpecToTearDown map[runOncePair]int
	// each spec's index in specs, by subject ID
	specIndex map[uint]int
	// by pair, the index of the last spec that runs with it and won't be skipped without running, or -1.  It holds until runOnceTracker changes.
	lastRunnableSpecIdx map[runOncePair]int
	// by pair, the index of the spec on which its run-once setup node last ran
	runOnceSetupSpecIdx map[runOncePair]int
	// by container ID, the index of the first spec in it that isn't filtered out or pending
	firstRunnableSpecIdx map[uint]int

	succeeded              bool
	failedInARunOnceBefore bool
	continueOnFailure      bool
}

func newGroup(suite *Suite) *group {
	return &group{
		suite:                  suite,
		runOncePairs:           map[uint]runOncePairs{},
		runOnceTracker:         map[runOncePair]types.SpecState{},
		openRunOnceAfterPairs:  map[runOncePair]bool{},
		runOncePairByNodeID:    map[uint]runOncePair{},
		nextSpecToTearDown:     map[runOncePair]int{},
		specIndex:              map[uint]int{},
		lastRunnableSpecIdx:    map[runOncePair]int{},
		runOnceSetupSpecIdx:    map[runOncePair]int{},
		firstRunnableSpecIdx:   map[uint]int{},
		succeeded:              true,
		failedInARunOnceBefore: false,
		continueOnFailure:      false,
	}
}

// initialReportForSpec constructs a new SpecReport right before running the spec.
func (g *group) initialReportForSpec(spec Spec) types.SpecReport {
	return types.SpecReport{
		ContainerHierarchyTexts:                      spec.Nodes.WithType(types.NodeTypeContainer).Texts(),
		ContainerHierarchyLocations:                  spec.Nodes.WithType(types.NodeTypeContainer).CodeLocations(),
		ContainerHierarchyLabels:                     spec.Nodes.WithType(types.NodeTypeContainer).Labels(),
		ContainerHierarchySemVerConstraints:          spec.Nodes.WithType(types.NodeTypeContainer).SemVerConstraints(),
		ContainerHierarchyComponentSemVerConstraints: spec.Nodes.WithType(types.NodeTypeContainer).ComponentSemVerConstraints(),
		LeafNodeLocation:                             spec.FirstNodeWithType(types.NodeTypeIt).CodeLocation,
		LeafNodeType:                                 types.NodeTypeIt,
		LeafNodeText:                                 spec.FirstNodeWithType(types.NodeTypeIt).Text,
		LeafNodeLabels:                               []string(spec.FirstNodeWithType(types.NodeTypeIt).Labels),
		LeafNodeSemVerConstraints:                    []string(spec.FirstNodeWithType(types.NodeTypeIt).SemVerConstraints),
		LeafNodeComponentSemVerConstraints:           map[string][]string(spec.FirstNodeWithType(types.NodeTypeIt).ComponentSemVerConstraints),
		ParallelProcess:                              g.suite.config.ParallelProcess,
		RunningInParallel:                            g.suite.isRunningInParallel(),
		IsSerial:                                     spec.Nodes.HasNodeMarkedSerial(),
		IsInOrderedContainer:                         !spec.Nodes.FirstNodeMarkedOrdered().IsZero(),
		MaxFlakeAttempts:                             spec.Nodes.GetMaxFlakeAttempts(),
		MaxMustPassRepeatedly:                        spec.Nodes.GetMaxMustPassRepeatedly(),
		SpecPriority:                                 spec.Nodes.GetSpecPriority(),
	}
}

// constructionNodeReportForTreeNode constructs a new SpecReport right before invoking the body
// of a container node during construction of the full tree.
func constructionNodeReportForTreeNode(node *TreeNode) *types.ConstructionNodeReport {
	var report types.ConstructionNodeReport
	// Walk up the tree and set attributes accordingly.
	addNodeToReportForNode(&report, node)
	return &report
}

// addNodeToReportForNode is conceptually similar to initialReportForSpec and therefore placed here
// although it doesn't do anything with a group.
func addNodeToReportForNode(report *types.ConstructionNodeReport, node *TreeNode) {
	if node.Parent != nil {
		// First add the parent node, then the current one.
		addNodeToReportForNode(report, node.Parent)
	}
	report.ContainerHierarchyTexts = append(report.ContainerHierarchyTexts, node.Node.Text)
	report.ContainerHierarchyLocations = append(report.ContainerHierarchyLocations, node.Node.CodeLocation)
	report.ContainerHierarchyLabels = append(report.ContainerHierarchyLabels, node.Node.Labels)
	report.ContainerHierarchySemVerConstraints = append(report.ContainerHierarchySemVerConstraints, node.Node.SemVerConstraints)
	report.ContainerHierarchyComponentSemVerConstraints = append(report.ContainerHierarchyComponentSemVerConstraints, node.Node.ComponentSemVerConstraints)
	if node.Node.MarkedSerial {
		report.IsSerial = true
	}
	if node.Node.MarkedOrdered {
		report.IsInOrderedContainer = true
	}
}

func (g *group) evaluateSkipStatus(spec Spec) (types.SpecState, types.Failure) {
	if spec.Nodes.HasNodeMarkedPending() {
		return types.SpecStatePending, types.Failure{}
	}
	if spec.Skip {
		return types.SpecStateSkipped, types.Failure{}
	}
	if g.suiteWillSkipRemainingSpecs() {
		return types.SpecStateSkipped, types.Failure{}
	}
	if !g.succeeded && !g.continueOnFailure {
		return types.SpecStateSkipped, g.suite.failureForLeafNodeWithMessage(spec.FirstNodeWithType(types.NodeTypeIt),
			"Spec skipped because an earlier spec in an ordered container failed")
	}
	if g.failedInARunOnceBefore && g.continueOnFailure {
		return types.SpecStateSkipped, g.suite.failureForLeafNodeWithMessage(spec.FirstNodeWithType(types.NodeTypeIt),
			"Spec skipped because a BeforeAll node failed")
	}
	if pair := g.skippedRunOnceBeforePair(spec.SubjectID()); !pair.isZero() {
		return types.SpecStateSkipped, g.suite.failureForLeafNodeWithMessage(spec.FirstNodeWithType(types.NodeTypeIt),
			fmt.Sprintf("Spec skipped because Skip() was called in %s", pair.nodeType))
	}
	if g.suite.config.DryRun {
		return types.SpecStatePassed, types.Failure{}
	}
	return g.suite.currentSpecReport.State, g.suite.currentSpecReport.Failure
}

// suiteWillSkipRemainingSpecs is true once an interrupt, an abort, an earlier spec's failure under fail-fast or the suite timeout means no further spec will run
func (g *group) suiteWillSkipRemainingSpecs() bool {
	return g.suite.interruptHandler.Status().Interrupted() || g.suite.skipAll || (!g.suite.deadline.IsZero() && g.suite.deadline.Before(time.Now()))
}

// remainingSpecsSkippedReason says why suiteWillSkipRemainingSpecs is true, for a skipped spec whose report carries no message
func (g *group) remainingSpecsSkippedReason() string {
	if status := g.suite.interruptHandler.Status(); status.Interrupted() {
		return fmt.Sprintf("Spec skipped because the suite was interrupted (%s)", status.Message())
	}
	if !g.suite.deadline.IsZero() && g.suite.deadline.Before(time.Now()) {
		return "Spec skipped because the suite timeout elapsed"
	}
	if g.suite.report.SpecReports.CountWithState(types.SpecStateAborted) > 0 || !g.suite.config.FailFast {
		return "Spec skipped because the suite was aborted"
	}
	return "Spec skipped because an earlier spec failed and --fail-fast is set"
}

// keepSkipReason records why the current spec was skipped as a report entry, when a failure in the teardown of an
// Ordered container's scope replaces the skip as the spec's outcome
func (g *group) keepSkipReason(skip types.Failure) {
	entry, err := NewReportEntry("Skipped", skip.Location, types.ReportEntryVisibilityFailureOrVerbose, skip.Message)
	if err != nil {
		return
	}
	// placed in the timeline where the skip happened, before the failure that replaced it
	entry.TimelineLocation, entry.Time = skip.TimelineLocation, skip.TimelineLocation.Time
	g.suite.selectiveLock.Lock()
	g.suite.currentSpecReport.ReportEntries = append(g.suite.currentSpecReport.ReportEntries, entry)
	g.suite.selectiveLock.Unlock()
	g.suite.reporter.EmitReportEntry(entry)
}

// skippedRunOnceBeforePair returns the spec's first run-once setup pair (BeforeAll, or OncePerOrdered BeforeEach/JustBeforeEach)
// in which Skip() was called.  A spec with such a pair is skipped without running.
func (g *group) skippedRunOnceBeforePair(specID uint) runOncePair {
	for _, pair := range g.runOncePairs[specID] {
		if pair.nodeType.Is(types.NodeTypeBeforeAll|types.NodeTypeBeforeEach|types.NodeTypeJustBeforeEach) && g.runOnceTracker[pair].Is(types.SpecStateSkipped) {
			return pair
		}
	}
	return runOncePair{}
}

// isLastSpecWithPair is true when no spec after specID will run with pair.  A spec that will be skipped without running
// (a run-once setup node it shares was skipped) can't run the pair's after nodes, so it doesn't count; the current spec
// is exempt from that rule: it may be the one whose setup node was just skipped.
func (g *group) isLastSpecWithPair(specID uint, pair runOncePair) bool {
	idx, ok := g.specIndex[specID]
	if !ok || g.specs[idx].Skip || !g.runOncePairs[specID].hasRunOncePair(pair) {
		return false
	}
	return idx >= g.lastRunnableSpecWithPair(pair)
}

// lastRunnableSpecWithPair returns the index of the last spec that runs with pair and won't be skipped without running,
// or -1.  It is cached until runOnceTracker next changes.
func (g *group) lastRunnableSpecWithPair(pair runOncePair) int {
	if last, ok := g.lastRunnableSpecIdx[pair]; ok {
		return last
	}
	last := -1
	for idx := len(g.specs) - 1; idx >= 0; idx-- {
		sID := g.specs[idx].SubjectID()
		if !g.specs[idx].Skip && g.runOncePairs[sID].hasRunOncePair(pair) && g.skippedRunOnceBeforePair(sID).isZero() {
			last = idx
			break
		}
	}
	g.lastRunnableSpecIdx[pair] = last
	return last
}

// openRunOnceAfterPairsFor marks the run-once after nodes paired with a run-once setup node that has just run:
// AfterAll with BeforeAll, and OncePerOrdered AfterEach and JustAfterEach with OncePerOrdered BeforeEach and JustBeforeEach, for the same container
func (g *group) openRunOnceAfterPairsFor(pairs runOncePairs, beforePair runOncePair) {
	afterType := map[types.NodeType]types.NodeType{
		types.NodeTypeBeforeAll:      types.NodeTypeAfterAll,
		types.NodeTypeBeforeEach:     types.NodeTypeAfterEach,
		types.NodeTypeJustBeforeEach: types.NodeTypeJustAfterEach,
	}[beforePair.nodeType]
	for _, pair := range pairs.withType(afterType) {
		if pair.containerID == beforePair.containerID {
			g.openRunOnceAfterPairs[pair] = true
		}
	}
}

func (g *group) willRunAnotherAttempt(isFinalAttempt bool, state types.SpecState) bool {
	if isFinalAttempt {
		return false
	}

	if g.suite.currentSpecReport.MaxMustPassRepeatedly > 0 {
		return state.Is(types.SpecStatePassed)
	}
	if g.suite.currentSpecReport.MaxFlakeAttempts > 0 {
		return state.Is(types.SpecStateFailureStates)
	}

	return false
}

// setupRank places a node in a spec's setup chain: its section (0 for BeforeAll and BeforeEach, 1 for JustBeforeEach,
// 2 for the It), its nesting level, and its place among that level's nodes in the section.  A greater rank is set up later,
// so it is torn down sooner.  The last three entries place a scope set up earlier than the chain says (see
// hoistedScopes) right before the node it was set up before: -1, then the scope's own level and place.
type setupRank [6]int

func (r setupRank) deeperThan(o setupRank) bool {
	for i := range r {
		if r[i] != o[i] {
			return r[i] > o[i]
		}
	}
	return false
}

// setupLayers says where each of a spec's nodes sits in its setup chain, so that teardown can unwind that chain.
//
// A run-once node (BeforeAll, AfterAll, and BeforeEach, JustBeforeEach, AfterEach or JustAfterEach marked OncePerOrdered)
// is ranked where its scope is set up: a container's BeforeAll and AfterAll nodes before the container's BeforeEach nodes,
// and a OncePerOrdered BeforeEach or JustBeforeEach where it is declared.  An AfterEach or JustAfterEach unwinds with the
// last BeforeEach or JustBeforeEach of its own kind declared at its level: a OncePerOrdered one with the last OncePerOrdered
// one that runs around the same container, any other with the last that isn't run-once.  With none of its kind at its
// level, a OncePerOrdered one is ranked before, and any other after, every BeforeEach or JustBeforeEach at its level.  A
// DeferCleanup or DeferOnFailure registration is ranked with the node that registered it.
type setupLayers struct {
	rank    map[uint]setupRank
	runOnce map[uint]bool
}

func newSetupLayers(spec Spec, pairs runOncePairs) setupLayers {
	l := setupLayers{rank: map[uint]setupRank{}, runOnce: map[uint]bool{}}
	type levelAndContainer struct{ level, containerID int }
	sections := []Nodes{
		append(spec.Nodes.WithType(types.NodeTypeBeforeAll), spec.Nodes.WithType(types.NodeTypeBeforeEach)...).SortedByAscendingNestingLevel(),
		spec.Nodes.WithType(types.NodeTypeJustBeforeEach).SortedByAscendingNestingLevel(),
	}
	afterTypes := []types.NodeType{types.NodeTypeAfterEach | types.NodeTypeAfterAll, types.NodeTypeJustAfterEach}
	for section, chain := range sections {
		placesAtLevel := map[int]int{}
		lastOncePerOrdered := map[levelAndContainer]setupRank{}
		lastPerSpec := map[int]setupRank{}
		for _, node := range chain {
			pair := pairs.runOncePairFor(node.ID)
			l.runOnce[node.ID] = !pair.isZero()
			if node.NodeType.Is(types.NodeTypeBeforeAll) {
				l.rank[node.ID] = setupRank{section, node.NestingLevel, 0}
				continue
			}
			placesAtLevel[node.NestingLevel]++
			rank := setupRank{section, node.NestingLevel, 2 * placesAtLevel[node.NestingLevel]}
			l.rank[node.ID] = rank
			if pair.isZero() {
				lastPerSpec[node.NestingLevel] = rank
			} else {
				lastOncePerOrdered[levelAndContainer{node.NestingLevel, int(pair.containerID)}] = rank
			}
		}
		for _, node := range spec.Nodes.WithType(afterTypes[section]) {
			pair := pairs.runOncePairFor(node.ID)
			l.runOnce[node.ID] = !pair.isZero()
			switch {
			case node.NodeType.Is(types.NodeTypeAfterAll):
				l.rank[node.ID] = setupRank{section, node.NestingLevel, 0}
			case !pair.isZero():
				rank, ok := lastOncePerOrdered[levelAndContainer{node.NestingLevel, int(pair.containerID)}]
				if !ok {
					rank = setupRank{section, node.NestingLevel, 1}
				}
				l.rank[node.ID] = rank
			default:
				rank, ok := lastPerSpec[node.NestingLevel]
				if !ok {
					rank = setupRank{section, node.NestingLevel, math.MaxInt}
				}
				l.rank[node.ID] = rank
			}
		}
	}
	return l
}

// runOnceSetup is a run-once setup node (a BeforeAll, or a BeforeEach or JustBeforeEach marked OncePerOrdered) with
// where its scope sits in the setup chain of a spec that holds it
type runOnceSetup struct {
	rank setupRank
	pair runOncePair
}

// hoistedScopes finds the OncePerOrdered JustBeforeEach scopes that were set up before nodes the setup chain places
// outside them.  The chain runs every JustBeforeEach after every BeforeAll and BeforeEach, as they run on a single spec,
// but a OncePerOrdered JustBeforeEach runs once, on the first spec of the container it runs once for.  The nodes of a
// container nested inside that one whose specs all run later (its BeforeAll and BeforeEach nodes, their cleanups and
// the AfterEach nodes that unwind with them) only ever run after it, so they sit inside it.  Such a scope is moved right
// outside the outermost of those containers' nodes, in any of chains, so teardown mirrors the order they ran in.  It
// returns the new rank of each moved scope, by its old rank.
func (g *group) hoistedScopes(setups []runOnceSetup, chains []Nodes) map[setupRank]setupRank {
	hoisted := map[setupRank]setupRank{}
	for _, x := range setups {
		xIdx, ran := g.runOnceSetupSpecIdx[x.pair]
		if x.rank[0] != 1 || !ran {
			continue
		}
		found, target := false, setupRank{}
		for _, chain := range chains {
			insideX := false
			for _, container := range chain {
				if container.ID == x.pair.containerID {
					insideX = true
					continue
				}
				if first, ok := g.firstRunnableSpecIdx[container.ID]; insideX && ok && first > xIdx {
					// the container's own nodes sit one level down; this ranks before all of them
					rank := setupRank{0, container.NestingLevel + 1, 0, -1, x.rank[1], x.rank[2]}
					if !found || target.deeperThan(rank) {
						found, target = true, rank
					}
					break
				}
			}
		}
		if found {
			hoisted[x.rank] = target
		}
	}
	return hoisted
}

// hoist applies hoistedScopes to every node ranked with a moved scope
func (l setupLayers) hoist(hoisted map[setupRank]setupRank) {
	if len(hoisted) == 0 {
		return
	}
	for id, rank := range l.rank {
		if moved, ok := hoisted[rank]; ok && l.runOnce[id] {
			l.rank[id] = moved
		}
	}
}

// of returns where node sits in the setup chain, and whether it belongs to a run-once scope.  The It, and anything
// registered by a node the spec does not hold, sits innermost.
func (l setupLayers) of(node Node) (setupRank, bool) {
	id := node.ID
	if node.NodeType.Is(types.NodeTypeCleanupAfterEach | types.NodeTypeCleanupAfterAll | types.NodeTypeOnFailureEach | types.NodeTypeOnFailureAll) {
		id = node.NodeIDWhereCleanupWasGenerated
	}
	rank, ok := l.rank[id]
	if !ok {
		return setupRank{2, 0, 0}, false
	}
	return rank, l.runOnce[id]
}

// layer numbers the teardown layers of a spec whose ending run-once scopes sit at boundaries (sorted outermost first):
// 2i+1 for the scope at boundaries[i], and 2i for the nodes between boundaries[i-1] and boundaries[i].  Teardown runs the
// highest layer first.
func (l setupLayers) layer(node Node, boundaries []setupRank) int {
	rank, runOnce := l.of(node)
	layer := 0
	for _, boundary := range boundaries {
		if runOnce && boundary == rank {
			return layer + 1
		}
		if !rank.deeperThan(boundary) {
			break
		}
		layer += 2
	}
	return layer
}

// attemptSpec runs one attempt at spec.  It reports whether a run-once setup node failed, and whether the spec skipped:
// a spec that skipped is not attempted again, even when its Ordered container's teardown then fails it.
func (g *group) attemptSpec(isFinalAttempt bool, spec Spec) (failedInARunOnceBefore bool, skipped bool) {
	pairs := g.runOncePairs[spec.SubjectID()]

	nodes := spec.Nodes.WithType(types.NodeTypeBeforeAll)
	nodes = append(nodes, spec.Nodes.WithType(types.NodeTypeBeforeEach)...).SortedByAscendingNestingLevel()
	nodes = append(nodes, spec.Nodes.WithType(types.NodeTypeJustBeforeEach).SortedByAscendingNestingLevel()...)
	nodes = append(nodes, spec.Nodes.FirstNodeWithType(types.NodeTypeIt))
	terminatingNode, terminatingPair := Node{}, runOncePair{}

	deadline := time.Time{}
	if spec.SpecTimeout() > 0 {
		deadline = time.Now().Add(spec.SpecTimeout())
	}

	// DeferOnFailure callbacks run at most once per attempt, as soon as the first failure is recorded -
	// before any (remaining) teardown runs
	firedOnFailure := false
	fireOnFailureIfNeeded := func() {
		if firedOnFailure || !g.suite.shouldFireOnFailure(g.suite.currentSpecReport.State) {
			return
		}
		firedOnFailure = true
		g.suite.runOnFailureNodes(spec.Nodes.BestTextFor)
	}

	for _, node := range nodes {
		oncePair := pairs.runOncePairFor(node.ID)
		if !oncePair.isZero() && g.runOnceTracker[oncePair].Is(types.SpecStatePassed) {
			continue
		}
		g.suite.currentSpecReport.State, g.suite.currentSpecReport.Failure = g.suite.runNode(node, deadline, spec.Nodes.BestTextFor(node))
		g.suite.currentSpecReport.RunTime = time.Since(g.suite.currentSpecReport.StartTime)
		if !oncePair.isZero() {
			g.runOnceTracker[oncePair] = g.suite.currentSpecReport.State
			clear(g.lastRunnableSpecIdx)
			g.runOnceSetupSpecIdx[oncePair] = g.specIndex[spec.SubjectID()]
			g.openRunOnceAfterPairsFor(pairs, oncePair)
		}
		if g.suite.currentSpecReport.State != types.SpecStatePassed {
			terminatingNode, terminatingPair = node, oncePair
			// a run-once setup node that skipped did not fail, even if a failing teardown fails the spec
			failedInARunOnceBefore = !terminatingPair.isZero() && g.suite.currentSpecReport.State.Is(types.SpecStateFailureStates)
			fireOnFailureIfNeeded()
			break
		}
	}

	if skipped = g.suite.currentSpecReport.State == types.SpecStateSkipped; skipped {
		isFinalAttempt = true
	}

	afterNodeWasRun := map[uint]bool{}
	onFailureScopeEnded := map[uint]bool{}

	// scopeEndsIn decides whether an after node (AfterEach, AfterAll, JustAfterEach), a DeferCleanup node, or
	// a DeferOnFailure registration has reached the end of its scope on this attempt, were the spec in state.
	// After and cleanup nodes run when it does; DeferOnFailure registrations are dropped.
	scopeEndsIn := func(node Node, state types.SpecState) bool {
		var pair runOncePair
		switch node.NodeType {
		case types.NodeTypeCleanupAfterEach, types.NodeTypeCleanupAfterAll, types.NodeTypeOnFailureEach, types.NodeTypeOnFailureAll:
			// check if we were generated in an AfterNode that has already run
			if afterNodeWasRun[node.NodeIDWhereCleanupWasGenerated] {
				return true // we were, so we should definitely run this cleanup now
			}
			// looks like this cleanup nodes was generated by a before node or it.
			// the run-once status of a cleanup node is governed by the run-once status of its generator
			pair = pairs.runOncePairFor(node.NodeIDWhereCleanupWasGenerated)
		default:
			pair = pairs.runOncePairFor(node.ID)
		}
		if pair.isZero() {
			// this node is not governed by any run-once policy, we should run it
			return true
		}
		// it's our last chance to run if we're the last spec for our oncePair
		isLastSpecWithPair := g.isLastSpecWithPair(spec.SubjectID(), pair)
		willRunAnotherAttempt := g.willRunAnotherAttempt(isFinalAttempt, state)

		failFastWillSkipRemainingSpecs := g.suite.config.FailFast && state.Is(types.SpecStateFailureStates)
		if !willRunAnotherAttempt && (failFastWillSkipRemainingSpecs || g.suiteWillSkipRemainingSpecs()) {
			// the remaining specs will be skipped without running any teardown, so this is the scope's last chance
			return true
		}

		switch state {
		case types.SpecStatePassed: //this attempt is passing...
			return isLastSpecWithPair && !willRunAnotherAttempt //...we should run-once if this is our last chance
		case types.SpecStateSkipped: //the spec was skipped by the user...
			if isLastSpecWithPair {
				return true //...we're the last spec, so we should run the AfterNode
			}
			if !terminatingPair.isZero() && terminatingNode.NestingLevel == node.NestingLevel {
				return true //...or, a run-once node at our nesting level was skipped which means this is our last chance to run
			}
		case types.SpecStateFailed, types.SpecStatePanicked, types.SpecStateTimedout: // the spec has failed...
			if !willRunAnotherAttempt {
				if g.continueOnFailure {
					return isLastSpecWithPair || failedInARunOnceBefore //...we're configured to continue on failures - so we should only run if we're the last spec for this pair or if we failed in a runOnceBefore (which means we _are_ the last spec to run)
				} else {
					return true //...this was the last attempt and continueOnFailure is false therefore we are the last spec to run and so the AfterNode should run
				}
			}
			if !terminatingPair.isZero() { // ...and it failed in a run-once.  which will be running again
				if node.NodeType.Is(types.NodeTypeCleanupAfterEach | types.NodeTypeCleanupAfterAll | types.NodeTypeOnFailureEach | types.NodeTypeOnFailureAll) {
					return terminatingNode.ID == node.NodeIDWhereCleanupWasGenerated // we should run this node if we're a clean-up generated by it
				} else {
					return terminatingNode.NestingLevel == node.NestingLevel // ...or if we're at the same nesting level
				}
			}
		case types.SpecStateInterrupted, types.SpecStateAborted: // ...we've been interrupted and/or aborted
			return true //...that means the test run is over and we should clean up the stack.  Run the AfterNode
		}
		return false
	}

	// an AfterAll with no BeforeAll to pair with opens when setup enters its container: setup was not ended by a shallower BeforeAll or BeforeEach
	setupStoppedShallower := terminatingNode.NodeType.Is(types.NodeTypeBeforeAll | types.NodeTypeBeforeEach)
	for _, node := range spec.Nodes.WithType(types.NodeTypeAfterAll) {
		if pair := pairs.runOncePairFor(node.ID); !pairs.hasBeforeAllFor(pair.containerID) && !(setupStoppedShallower && node.NestingLevel > terminatingNode.NestingLevel) {
			g.openRunOnceAfterPairs[pair] = true
		}
	}

	afterNodes := func() Nodes {
		nodes := spec.Nodes.WithType(types.NodeTypeAfterEach)
		nodes = append(nodes, spec.Nodes.WithType(types.NodeTypeAfterAll)...).SortedByDescendingNestingLevel()
		nodes = append(spec.Nodes.WithType(types.NodeTypeJustAfterEach).SortedByDescendingNestingLevel(), nodes...)
		if !terminatingNode.IsZero() {
			nodes = nodes.Filter(func(node Node) bool {
				// a run-once after node deeper than the node that ended setup still runs if its scope ends now: its paired setup ran, in this or an earlier spec
				return node.NestingLevel <= terminatingNode.NestingLevel || g.openRunOnceAfterPairs[pairs.runOncePairFor(node.ID)]
			})
		}
		return nodes.Filter(func(node Node) bool { return !afterNodeWasRun[node.ID] })
	}

	// Teardown unwinds the setup chain from the inside out.  When no run-once scope ends on this attempt, that is Ginkgo's
	// usual order: every JustAfterEach and AfterEach, innermost first, then every DeferCleanup, newest first.  Each run-once
	// scope that ends now (an Ordered container's BeforeAll/AfterAll scope, a OncePerOrdered BeforeEach/JustBeforeEach and its
	// after nodes) is a boundary in that chain.  The nodes set up inside the innermost boundary are torn down first (their
	// after nodes, then their DeferCleanups, newest first), then that scope (its after nodes, then the DeferCleanups registered
	// by its nodes, newest first), then the nodes between it and the next boundary out, and so on.
	layers := newSetupLayers(spec, pairs)
	containers := spec.Nodes.WithType(types.NodeTypeContainer)
	setups := []runOnceSetup{}
	for _, node := range spec.Nodes.WithType(types.NodeTypeBeforeAll | types.NodeTypeBeforeEach | types.NodeTypeJustBeforeEach) {
		if layers.runOnce[node.ID] {
			setups = append(setups, runOnceSetup{rank: layers.rank[node.ID], pair: pairs.runOncePairFor(node.ID)})
		}
	}
	layers.hoist(g.hoistedScopes(setups, []Nodes{containers}))
	ranRunOnceScopes := map[setupRank]bool{}

	// A run-once scope that ends as teardown starts runs its after nodes on this attempt whatever teardown does next, and its
	// DeferCleanups and DeferOnFailure registrations end with it.  Only a failing after node can still defer those to the
	// next attempt: a failing DeferCleanup never moves a scope's cleanups to another attempt.
	afterNodeState := g.suite.currentSpecReport.State
	scopeEndsNow := func(node Node) bool {
		return scopeEndsIn(node, afterNodeState) || scopeEndsIn(node, g.suite.currentSpecReport.State)
	}

	overridesState := func(current types.SpecState, state types.SpecState) bool {
		return current == types.SpecStatePassed || (state == types.SpecStateAborted && current != types.SpecStateAborted)
	}
	runTeardownNodes := func(nodes Nodes) {
		for _, node := range nodes {
			afterNodeWasRun[node.ID] = true
			delete(g.openRunOnceAfterPairs, pairs.runOncePairFor(node.ID))
			state, failure := g.suite.runNode(node, deadline, spec.Nodes.BestTextFor(node))
			g.suite.currentSpecReport.RunTime = time.Since(g.suite.currentSpecReport.StartTime)
			current := g.suite.currentSpecReport.State
			// a failure in the teardown of an Ordered container's scope fails a spec that skipped, as it would a passing one,
			// and keeps why it skipped.  Any other teardown node leaves a skipped spec as it was, unless it aborts the suite.
			_, inOrderedScope := layers.of(node)
			failsSkippedSpec := current == types.SpecStateSkipped && state.Is(types.SpecStateFailureStates) && inOrderedScope
			if overridesState(current, state) || failsSkippedSpec {
				if current == types.SpecStateSkipped && inOrderedScope {
					g.keepSkipReason(g.suite.currentSpecReport.Failure)
				}
				if current.Is(types.SpecStateFailureStates) {
					g.suite.currentSpecReport.AdditionalFailures = append(g.suite.currentSpecReport.AdditionalFailures, types.AdditionalFailure{State: current, Failure: g.suite.currentSpecReport.Failure})
				}
				g.suite.currentSpecReport.State = state
				g.suite.currentSpecReport.Failure = failure
			} else if state.Is(types.SpecStateFailureStates) {
				g.suite.currentSpecReport.AdditionalFailures = append(g.suite.currentSpecReport.AdditionalFailures, types.AdditionalFailure{State: state, Failure: failure})
			}
			if !node.NodeType.Is(types.NodeTypeCleanupAfterEach|types.NodeTypeCleanupAfterAll) && overridesState(afterNodeState, state) {
				afterNodeState = state
			}
			if rank, runOnce := layers.of(node); runOnce {
				ranRunOnceScopes[rank] = true
			}
			// if this teardown node recorded the attempt's first failure, run the DeferOnFailure callbacks before the rest of teardown
			fireOnFailureIfNeeded()
		}
	}

	endedAtTeardownStart := map[uint]bool{}
	for _, node := range afterNodes() {
		if scopeEndsNow(node) {
			endedAtTeardownStart[node.ID] = true
		}
	}

	// the run-once setup nodes that have run, in this spec or an earlier one: their scope is a boundary when it ends now,
	// even if it has nothing left to tear down
	runOnceSetupNodes := spec.Nodes.WithType(types.NodeTypeBeforeAll | types.NodeTypeBeforeEach | types.NodeTypeJustBeforeEach).Filter(func(node Node) bool {
		_, ran := g.runOnceTracker[pairs.runOncePairFor(node.ID)]
		return layers.runOnce[node.ID] && ran
	})

	// runLayer runs a layer's nodes in order.  It stops early when a node changes what decides which scopes end now (the
	// spec's state, or whether the remaining specs will be skipped), so that the layers are decided again first.
	type teardownState struct {
		state, afterNodeState types.SpecState
		skipsRemaining        bool
	}
	currentTeardownState := func() teardownState {
		return teardownState{g.suite.currentSpecReport.State, afterNodeState, g.suiteWillSkipRemainingSpecs()}
	}
	runLayer := func(nodes Nodes) {
		for _, node := range nodes {
			before := currentTeardownState()
			runTeardownNodes(Nodes{node})
			if currentTeardownState() != before {
				return
			}
		}
	}

	// the layers are decided again after each layer's after nodes and after its cleanups, and whenever a node changes
	// which scopes end now
	for {
		nodes := afterNodes().Filter(func(node Node) bool {
			return endedAtTeardownStart[node.ID] || scopeEndsNow(node)
		})
		cleanupNodes := g.suite.cleanupNodes.WithType(types.NodeTypeCleanupAfterEach | types.NodeTypeCleanupAfterAll).Reverse().Filter(func(node Node) bool {
			return !afterNodeWasRun[node.ID] && scopeEndsNow(node)
		})
		g.suite.selectiveLock.Lock()
		onFailureNodes := g.suite.onFailureNodes.Filter(func(node Node) bool {
			return node.NodeType.Is(types.NodeTypeOnFailureEach|types.NodeTypeOnFailureAll) && !onFailureScopeEnded[node.ID] && scopeEndsNow(node)
		})
		g.suite.selectiveLock.Unlock()

		if len(nodes) == 0 && len(cleanupNodes) == 0 && len(onFailureNodes) == 0 {
			break
		}

		boundarySet := map[setupRank]bool{}
		for rank := range ranRunOnceScopes {
			boundarySet[rank] = true
		}
		for _, node := range append(append(nodes.Clone(), cleanupNodes...), onFailureNodes...) {
			if rank, runOnce := layers.of(node); runOnce {
				boundarySet[rank] = true
			}
		}
		for _, node := range runOnceSetupNodes {
			if rank, _ := layers.of(node); !boundarySet[rank] && scopeEndsNow(node) {
				boundarySet[rank] = true
			}
		}
		boundaries := make([]setupRank, 0, len(boundarySet))
		for rank := range boundarySet {
			boundaries = append(boundaries, rank)
		}
		sort.Slice(boundaries, func(i, j int) bool { return boundaries[j].deeperThan(boundaries[i]) })

		innermost := -1
		for _, node := range append(append(nodes.Clone(), cleanupNodes...), onFailureNodes...) {
			innermost = max(innermost, layers.layer(node, boundaries))
		}
		inInnermostLayer := func(node Node) bool { return layers.layer(node, boundaries) == innermost }
		if layerNodes := nodes.Filter(inInnermostLayer); len(layerNodes) > 0 {
			runLayer(layerNodes)
		} else {
			for _, node := range onFailureNodes.Filter(inInnermostLayer) {
				onFailureScopeEnded[node.ID] = true
			}
			runLayer(cleanupNodes.Filter(inInnermostLayer))
		}
	}

	g.suite.selectiveLock.Lock()
	g.suite.onFailureNodes = g.suite.onFailureNodes.Filter(func(node Node) bool {
		if !node.NodeType.Is(types.NodeTypeOnFailureEach | types.NodeTypeOnFailureAll) {
			return true // suite-scoped registrations live for the whole suite
		}
		return !onFailureScopeEnded[node.ID]
	})
	g.suite.selectiveLock.Unlock()

	return failedInARunOnceBefore, skipped
}

type runOnceNode struct {
	node Node
	pair runOncePair
	spec Spec
	// where its scope sits in its spec's setup chain
	rank setupRank
}

// noLaterSpecWillTearDown is true when no spec after the one at idx will run, and so tear down pair's scope
func (g *group) noLaterSpecWillTearDown(idx int, pair runOncePair) bool {
	if g.suiteWillSkipRemainingSpecs() || (!g.succeeded && !g.continueOnFailure) || (g.failedInARunOnceBefore && g.continueOnFailure) {
		return true
	}
	if next, ok := g.nextSpecToTearDown[pair]; ok && next > idx {
		return next == len(g.specs)
	}
	for next := idx + 1; next < len(g.specs); next++ {
		spec := g.specs[next]
		if !spec.Skip && g.runOncePairs[spec.SubjectID()].hasRunOncePair(pair) && g.skippedRunOnceBeforePair(spec.SubjectID()).isZero() {
			g.nextSpecToTearDown[pair] = next
			return false
		}
	}
	g.nextSpecToTearDown[pair] = len(g.specs)
	return true
}

// tearDownScopesEndingAt runs while the spec at idx is skipped without running.  An interrupt, an abort, the suite timeout
// or a reporter's failure can skip the remaining specs after the last spec to run had its teardown decided, so the
// run-once scopes still open that no later spec will tear down are torn down here, as attemptSpec would, and a failure
// in their teardown is reported on this spec.
func (g *group) tearDownScopesEndingAt(idx int) {
	spec := g.specs[idx]
	if spec.Skip && idx < len(g.specs)-1 {
		// a later spec can tear down instead of one filtered out of the run
		return
	}
	pendingCleanupNodes := g.suite.cleanupNodes.WithType(types.NodeTypeCleanupAfterEach | types.NodeTypeCleanupAfterAll)
	if len(g.openRunOnceAfterPairs) == 0 && len(pendingCleanupNodes) == 0 {
		return
	}

	endsHere := map[runOncePair]bool{}
	ends := func(pair runOncePair) bool {
		if _, ok := endsHere[pair]; !ok {
			endsHere[pair] = g.noLaterSpecWillTearDown(idx, pair)
		}
		return endsHere[pair]
	}
	anyScopeEnds := false
	for pair := range g.openRunOnceAfterPairs {
		anyScopeEnds = ends(pair) || anyScopeEnds
	}
	for _, node := range pendingCleanupNodes {
		if pair, ok := g.runOncePairByNodeID[node.NodeIDWhereCleanupWasGenerated]; ok {
			anyScopeEnds = ends(pair) || anyScopeEnds
		}
	}
	if !anyScopeEnds {
		return
	}

	if g.runOnceNodes == nil {
		g.runOnceNodes = map[uint]runOnceNode{}
		for _, s := range g.specs {
			pairs := g.runOncePairs[s.SubjectID()]
			var layers setupLayers
			for _, node := range s.Nodes {
				pair := pairs.runOncePairFor(node.ID)
				if _, seen := g.runOnceNodes[node.ID]; seen || pair.isZero() {
					continue
				}
				if layers.rank == nil {
					layers = newSetupLayers(s, pairs)
				}
				rank, _ := layers.of(node)
				g.runOnceNodes[node.ID] = runOnceNode{node: node, pair: pair, spec: s, rank: rank}
				g.runOnceNodeOrder = append(g.runOnceNodeOrder, node.ID)
			}
		}
	}
	runOnceNodes := g.runOnceNodes
	setups := []runOnceSetup{}
	for _, id := range g.runOnceNodeOrder {
		if owner := runOnceNodes[id]; owner.node.NodeType.Is(types.NodeTypeBeforeAll | types.NodeTypeBeforeEach | types.NodeTypeJustBeforeEach) {
			setups = append(setups, runOnceSetup{rank: owner.rank, pair: owner.pair})
		}
	}
	chains, seenSpec := []Nodes{}, map[uint]bool{}
	for _, id := range g.runOnceNodeOrder {
		if owner := runOnceNodes[id]; !seenSpec[owner.spec.SubjectID()] {
			seenSpec[owner.spec.SubjectID()] = true
			chains = append(chains, owner.spec.Nodes.WithType(types.NodeTypeContainer))
		}
	}
	hoisted := g.hoistedScopes(setups, chains)
	scopeRank := func(owner runOnceNode) setupRank {
		if moved, ok := hoisted[owner.rank]; ok {
			return moved
		}
		return owner.rank
	}
	afterNodes := Nodes{}
	for _, id := range g.runOnceNodeOrder {
		// every scope's fate is settled before any teardown runs: an interrupt during it must not end more scopes
		if owner := runOnceNodes[id]; ends(owner.pair) && g.openRunOnceAfterPairs[owner.pair] {
			afterNodes = append(afterNodes, owner.node)
		}
	}
	afterNodes = append(afterNodes.WithType(types.NodeTypeJustAfterEach).SortedByDescendingNestingLevel(), afterNodes.WithType(types.NodeTypeAfterEach|types.NodeTypeAfterAll).SortedByDescendingNestingLevel()...)

	// a DeferCleanup or DeferOnFailure belongs to the scope of the node that registered it
	ownerOf := func(node Node) (runOnceNode, bool) {
		if node.NodeType.Is(types.NodeTypeCleanupAfterEach | types.NodeTypeCleanupAfterAll | types.NodeTypeOnFailureEach | types.NodeTypeOnFailureAll) {
			owner, ok := runOnceNodes[node.NodeIDWhereCleanupWasGenerated]
			return owner, ok && ends(owner.pair)
		}
		owner, ok := runOnceNodes[node.ID]
		return owner, ok
	}
	cleanupNodes := func() Nodes {
		return g.suite.cleanupNodes.WithType(types.NodeTypeCleanupAfterEach | types.NodeTypeCleanupAfterAll).Reverse().Filter(func(node Node) bool {
			_, ok := ownerOf(node)
			return ok
		})
	}
	// as in attemptSpec, a scope's DeferOnFailure registrations stay registered while its DeferCleanups run, so a failing one fires them
	onFailureScopeEnded := map[uint]bool{}
	onFailureNodes := func() Nodes {
		g.suite.selectiveLock.Lock()
		defer g.suite.selectiveLock.Unlock()
		return g.suite.onFailureNodes.Filter(func(node Node) bool {
			_, ok := ownerOf(node)
			return ok && !onFailureScopeEnded[node.ID]
		})
	}
	if len(afterNodes) == 0 && len(cleanupNodes()) == 0 {
		return
	}

	g.suite.writer.Truncate()
	g.suite.outputInterceptor.StartInterceptingOutput()

	// why the spec was skipped, kept if a failure here replaces the skip as its outcome
	skip := g.suite.currentSpecReport.Failure
	if g.suite.currentSpecReport.State == types.SpecStateSkipped && skip.Message == "" && !spec.Skip && g.suiteWillSkipRemainingSpecs() {
		skip = g.suite.failureForLeafNodeWithMessage(spec.FirstNodeWithType(types.NodeTypeIt), g.remainingSpecsSkippedReason())
	}

	firedOnFailure := false
	runTeardownNodes := func(nodes Nodes) {
		for _, node := range nodes {
			owner, _ := ownerOf(node)
			if !node.NodeType.Is(types.NodeTypeCleanupAfterEach | types.NodeTypeCleanupAfterAll) {
				delete(g.openRunOnceAfterPairs, owner.pair)
			}
			state, failure := g.suite.runNode(node, time.Time{}, owner.spec.Nodes.BestTextFor(node))
			g.suite.currentSpecReport.RunTime = time.Since(g.suite.currentSpecReport.StartTime)
			if !state.Is(types.SpecStateFailureStates) {
				continue
			}
			if current := g.suite.currentSpecReport.State; !current.Is(types.SpecStateFailureStates) || (state == types.SpecStateAborted && current != types.SpecStateAborted) {
				if current == types.SpecStateSkipped && skip.Message != "" {
					g.keepSkipReason(skip)
				}
				if current.Is(types.SpecStateFailureStates) {
					g.suite.currentSpecReport.AdditionalFailures = append(g.suite.currentSpecReport.AdditionalFailures, types.AdditionalFailure{State: current, Failure: g.suite.currentSpecReport.Failure})
				}
				g.suite.currentSpecReport.State, g.suite.currentSpecReport.Failure = state, failure
			} else {
				g.suite.currentSpecReport.AdditionalFailures = append(g.suite.currentSpecReport.AdditionalFailures, types.AdditionalFailure{State: state, Failure: failure})
			}
			if !firedOnFailure && g.suite.shouldFireOnFailure(state) {
				firedOnFailure = true
				g.suite.runOnFailureNodes(spec.Nodes.BestTextFor)
			}
		}
	}

	for {
		cleanupNodes, onFailureNodes := cleanupNodes(), onFailureNodes()
		if len(afterNodes) == 0 && len(cleanupNodes) == 0 && len(onFailureNodes) == 0 {
			break
		}
		// the scopes are torn down from the inside out, as attemptSpec unwinds them
		deepestScope := setupRank{-1}
		for _, node := range append(append(afterNodes.Clone(), cleanupNodes...), onFailureNodes...) {
			if owner, _ := ownerOf(node); scopeRank(owner).deeperThan(deepestScope) {
				deepestScope = scopeRank(owner)
			}
		}
		inDeepestScope := func(node Node) bool {
			owner, _ := ownerOf(node)
			return scopeRank(owner) == deepestScope
		}
		if scopeNodes := afterNodes.Filter(inDeepestScope); len(scopeNodes) > 0 {
			afterNodes = afterNodes.Filter(func(node Node) bool { return !inDeepestScope(node) })
			runTeardownNodes(scopeNodes)
		} else {
			for _, node := range onFailureNodes.Filter(inDeepestScope) {
				onFailureScopeEnded[node.ID] = true
			}
			runTeardownNodes(cleanupNodes.Filter(inDeepestScope))
		}
	}
	g.suite.selectiveLock.Lock()
	g.suite.onFailureNodes = g.suite.onFailureNodes.Filter(func(node Node) bool { return !onFailureScopeEnded[node.ID] })
	g.suite.selectiveLock.Unlock()

	g.suite.currentSpecReport.EndTime = time.Now()
	g.suite.currentSpecReport.RunTime = g.suite.currentSpecReport.EndTime.Sub(g.suite.currentSpecReport.StartTime)
	g.suite.currentSpecReport.CapturedGinkgoWriterOutput += string(g.suite.writer.Bytes())
	g.suite.currentSpecReport.CapturedStdOutErr += g.suite.outputInterceptor.StopInterceptingAndReturnOutput()
}

func (g *group) run(specs Specs) {
	g.specs = specs
	g.continueOnFailure = specs[0].Nodes.FirstNodeMarkedOrdered().MarkedContinueOnFailure
	for idx, spec := range g.specs {
		g.specIndex[spec.SubjectID()] = idx
		if !spec.Skip && !spec.Nodes.HasNodeMarkedPending() {
			for _, container := range spec.Nodes.WithType(types.NodeTypeContainer) {
				if _, ok := g.firstRunnableSpecIdx[container.ID]; !ok {
					g.firstRunnableSpecIdx[container.ID] = idx
				}
			}
		}
		g.runOncePairs[spec.SubjectID()] = runOncePairsForSpec(spec)
		for _, pair := range g.runOncePairs[spec.SubjectID()] {
			if _, seen := g.runOncePairByNodeID[pair.nodeID]; !seen {
				g.runOncePairByNodeID[pair.nodeID] = pair
			}
		}
	}

	for idx, spec := range g.specs {
		g.suite.selectiveLock.Lock()
		g.suite.currentSpecReport = g.initialReportForSpec(spec)
		g.suite.selectiveLock.Unlock()

		g.suite.currentSpecReport.State, g.suite.currentSpecReport.Failure = g.evaluateSkipStatus(spec)
		g.suite.willRun()
		g.suite.reportEach(spec, types.NodeTypeReportBeforeEach)

		skip := g.suite.config.DryRun || g.suite.currentSpecReport.State.Is(types.SpecStateFailureStates|types.SpecStateSkipped|types.SpecStatePending)

		g.suite.currentSpecReport.StartTime = time.Now()
		failedInARunOnceBefore := false
		if !skip {
			clear(g.nextSpecToTearDown)
			var maxAttempts = 1

			if g.suite.config.MustPassRepeatedly > 0 {
				maxAttempts = g.suite.config.MustPassRepeatedly
				g.suite.currentSpecReport.MaxMustPassRepeatedly = maxAttempts
			} else if g.suite.currentSpecReport.MaxMustPassRepeatedly > 0 {
				maxAttempts = max(1, spec.MustPassRepeatedly())
			} else if g.suite.config.FlakeAttempts > 0 {
				maxAttempts = g.suite.config.FlakeAttempts
				g.suite.currentSpecReport.MaxFlakeAttempts = maxAttempts
			} else if g.suite.currentSpecReport.MaxFlakeAttempts > 0 {
				maxAttempts = max(1, spec.FlakeAttempts())
			}

			for attempt := 0; attempt < maxAttempts; attempt++ {
				g.suite.currentSpecReport.NumAttempts = attempt + 1
				g.suite.writer.Truncate()
				g.suite.outputInterceptor.StartInterceptingOutput()
				if attempt > 0 {
					if g.suite.currentSpecReport.MaxMustPassRepeatedly > 0 {
						g.suite.handleSpecEvent(types.SpecEvent{SpecEventType: types.SpecEventSpecRepeat, Attempt: attempt})
					}
					if g.suite.currentSpecReport.MaxFlakeAttempts > 0 {
						g.suite.handleSpecEvent(types.SpecEvent{SpecEventType: types.SpecEventSpecRetry, Attempt: attempt})
					}
				}

				var skipped bool
				failedInARunOnceBefore, skipped = g.attemptSpec(attempt == maxAttempts-1, spec)

				g.suite.currentSpecReport.EndTime = time.Now()
				g.suite.currentSpecReport.RunTime = g.suite.currentSpecReport.EndTime.Sub(g.suite.currentSpecReport.StartTime)
				g.suite.currentSpecReport.CapturedGinkgoWriterOutput += string(g.suite.writer.Bytes())
				g.suite.currentSpecReport.CapturedStdOutErr += g.suite.outputInterceptor.StopInterceptingAndReturnOutput()

				if skipped {
					break
				}
				if g.suite.currentSpecReport.MaxMustPassRepeatedly > 0 {
					if g.suite.currentSpecReport.State.Is(types.SpecStateFailureStates | types.SpecStateSkipped) {
						break
					}
				}
				if g.suite.currentSpecReport.MaxFlakeAttempts > 0 {
					if g.suite.currentSpecReport.State.Is(types.SpecStatePassed | types.SpecStateSkipped | types.SpecStateAborted | types.SpecStateInterrupted) {
						break
					} else if attempt < maxAttempts-1 {
						af := types.AdditionalFailure{State: g.suite.currentSpecReport.State, Failure: g.suite.currentSpecReport.Failure}
						af.Failure.Message = fmt.Sprintf("Failure recorded during attempt %d:\n%s", attempt+1, af.Failure.Message)
						g.suite.currentSpecReport.AdditionalFailures = append(g.suite.currentSpecReport.AdditionalFailures, af)
					}
				}
			}
		} else {
			g.tearDownScopesEndingAt(idx)
		}

		g.suite.reportEach(spec, types.NodeTypeReportAfterEach)
		g.suite.processCurrentSpecReport()
		if g.suite.currentSpecReport.State.Is(types.SpecStateFailureStates) {
			g.succeeded = false
			g.failedInARunOnceBefore = g.failedInARunOnceBefore || failedInARunOnceBefore
		}
		g.suite.selectiveLock.Lock()
		g.suite.currentSpecReport = types.SpecReport{}
		g.suite.selectiveLock.Unlock()
	}

	// no Each- or All-scoped DeferOnFailure registration outlives its group
	g.suite.selectiveLock.Lock()
	g.suite.onFailureNodes = g.suite.onFailureNodes.Filter(func(node Node) bool {
		return !node.NodeType.Is(types.NodeTypeOnFailureEach | types.NodeTypeOnFailureAll)
	})
	g.suite.selectiveLock.Unlock()
}
