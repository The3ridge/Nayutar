package work

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
)

const (
	// NodeStatusPathRevision is the first OpTest precondition path (concurrent CAS).
	NodeStatusPathRevision = resource.RevisionPath
	// NodeStatusPathUID is the second OpTest precondition path (delete/recreate fence).
	NodeStatusPathUID = "meta/uid"
	// NodeStatusPathPlacementNode is the third OpTest precondition path (node assignment fence).
	NodeStatusPathPlacementNode = "spec/placement/node"
	// NodeStatusPathPlacementEpoch is the fourth OpTest precondition path (placement epoch fence).
	NodeStatusPathPlacementEpoch = "spec/placement/epoch"

	NodeStatusPathObservedGeneration = "status/observedGeneration"
	NodeStatusPathPhase              = "status/phase"
	NodeStatusPathAssignedNode       = "status/assignedNode"
	NodeStatusPathRestartCount       = "status/restartCount"
	NodeStatusPathLastExitCode       = "status/lastExitCode"
	NodeStatusPathContainers         = "status/containers"
	NodeStatusPathConditionReady     = "status/condition/" + ConditionReady
)

const (
	ReadyReasonInitializing   = "Initializing"
	ReadyReasonStarting       = "Starting"
	ReadyReasonRunning        = "Running"
	ReadyReasonBackoff        = "Backoff"
	ReadyReasonRollingBack    = "RollingBack"
	ReadyReasonStopping       = "Stopping"
	ReadyReasonSucceeded      = "Succeeded"
	ReadyReasonFailed         = "Failed"
	ReadyReasonTeardownFailed = "TeardownFailed"
	ReadyReasonStopped        = "Stopped"
	ReadyReasonPending        = "Pending"
)

var (
	ErrInvalidNodeStatusFence = errors.New("work: invalid node status placement fence")
	ErrInvalidUnitDocument    = errors.New("work: invalid unit envelope document")
	ErrNodePlacementLost      = errors.New("work: unit placement fence lost")
)

var nodeStatusOwnedPaths = []string{
	NodeStatusPathObservedGeneration,
	NodeStatusPathPhase,
	NodeStatusPathAssignedNode,
	NodeStatusPathRestartCount,
	NodeStatusPathLastExitCode,
	NodeStatusPathContainers,
	NodeStatusPathConditionReady,
}

// NodeStatusOwnedPaths returns a copy of the seven canonical status paths owned by lk-node.
func NodeStatusOwnedPaths() []string {
	return slices.Clone(nodeStatusOwnedPaths)
}

// NodePlacementFence identifies the immutable placement assignment of one local Runner execution.
type NodePlacementFence struct {
	UnitUID           string
	Node              string
	PlacementEpoch    int64
	RunSpecGeneration int64
}

// Validate checks that all placement fence fields match envelope and unit schema grammars.
func (f NodePlacementFence) Validate() error {
	if !isValidUID(f.UnitUID) {
		return fmt.Errorf("%w: invalid meta/uid %q", ErrInvalidNodeStatusFence, f.UnitUID)
	}
	if !isValidRFC1123Label(f.Node) {
		return fmt.Errorf("%w: invalid node name %q", ErrInvalidNodeStatusFence, f.Node)
	}
	if f.PlacementEpoch < 1 {
		return fmt.Errorf("%w: placement epoch %d must be >= 1", ErrInvalidNodeStatusFence, f.PlacementEpoch)
	}
	if f.RunSpecGeneration < 1 {
		return fmt.Errorf("%w: run spec generation %d must be >= 1", ErrInvalidNodeStatusFence, f.RunSpecGeneration)
	}
	return nil
}

// NodeStatusProjection holds the deterministic projection of a lifecycle.State onto the
// seven node-owned work.nayutar/unit status fields. Ready.Since is always omitted so the
// server stamps condition transition timestamps.
type NodeStatusProjection struct {
	ObservedGeneration int64
	Phase              Phase
	AssignedNode       string
	RestartCount       int64
	LastExitCode       *int64
	Containers         map[string]ContainerStatus
	Ready              Condition
}

// Equal reports whether p and other have identical node-owned status values (ignoring Ready.Since).
func (p NodeStatusProjection) Equal(other NodeStatusProjection) bool {
	if p.ObservedGeneration != other.ObservedGeneration ||
		p.Phase != other.Phase ||
		p.AssignedNode != other.AssignedNode ||
		p.RestartCount != other.RestartCount ||
		p.Ready.State != other.Ready.State ||
		p.Ready.Reason != other.Ready.Reason ||
		!optInt64Equal(p.LastExitCode, other.LastExitCode) ||
		len(p.Containers) != len(other.Containers) {
		return false
	}
	for name, cs := range p.Containers {
		ocs, ok := other.Containers[name]
		if !ok || cs.State != ocs.State || !optInt64Equal(cs.LastExitCode, ocs.LastExitCode) {
			return false
		}
	}
	return true
}

func cloneNodeStatusProjection(p NodeStatusProjection) NodeStatusProjection {
	out := NodeStatusProjection{
		ObservedGeneration: p.ObservedGeneration,
		Phase:              p.Phase,
		AssignedNode:       p.AssignedNode,
		RestartCount:       p.RestartCount,
		Ready: Condition{
			State:  p.Ready.State,
			Reason: p.Ready.Reason,
		},
	}
	if p.LastExitCode != nil {
		v := *p.LastExitCode
		out.LastExitCode = &v
	}
	if len(p.Containers) > 0 {
		out.Containers = make(map[string]ContainerStatus, len(p.Containers))
		for k, cs := range p.Containers {
			cp := ContainerStatus{State: cs.State}
			if cs.LastExitCode != nil {
				v := *cs.LastExitCode
				cp.LastExitCode = &v
			}
			out.Containers[k] = cp
		}
	}
	return out
}

// ProjectNodeStatus deterministically projects st and orderedNames onto NodeStatusProjection,
// reusing ProjectLifecyclePhase and ProjectContainerStatuses.
func ProjectNodeStatus(fence NodePlacementFence, st lifecycle.State, orderedNames []string) (NodeStatusProjection, error) {
	if err := fence.Validate(); err != nil {
		return NodeStatusProjection{}, err
	}
	if len(orderedNames) < 1 || len(orderedNames) > MaxContainers {
		return NodeStatusProjection{}, fmt.Errorf("%w: container count %d must be in 1..%d", ErrInvalidNodeStatusFence, len(orderedNames), MaxContainers)
	}
	if len(orderedNames) != len(st.Containers) {
		return NodeStatusProjection{}, fmt.Errorf("%w: container name count %d != lifecycle slot count %d", ErrInvalidNodeStatusFence, len(orderedNames), len(st.Containers))
	}
	seen := make(map[string]struct{}, len(orderedNames))
	for _, name := range orderedNames {
		if !isValidRFC1123Label(name) {
			return NodeStatusProjection{}, fmt.Errorf("%w: invalid container name %q", ErrInvalidNodeStatusFence, name)
		}
		if _, dup := seen[name]; dup {
			return NodeStatusProjection{}, fmt.Errorf("%w: duplicate container name %q", ErrInvalidNodeStatusFence, name)
		}
		seen[name] = struct{}{}
	}
	if st.RestartCount < 0 {
		return NodeStatusProjection{}, fmt.Errorf("%w: negative restartCount %d", ErrInvalidNodeStatusFence, st.RestartCount)
	}

	phase := ProjectLifecyclePhase(st)
	var lastExit *int64
	if st.HasExited {
		code := int64(st.LastExitCode)
		lastExit = &code
	}
	return NodeStatusProjection{
		ObservedGeneration: fence.RunSpecGeneration,
		Phase:              phase,
		AssignedNode:       fence.Node,
		RestartCount:       int64(st.RestartCount),
		LastExitCode:       lastExit,
		Containers:         ProjectContainerStatuses(st, orderedNames),
		Ready:              projectReadyCondition(st, phase),
	}, nil
}

func projectReadyCondition(st lifecycle.State, phase Phase) Condition {
	switch st.Phase {
	case lifecycle.PhaseInit:
		return Condition{State: "false", Reason: ReadyReasonInitializing}
	case lifecycle.PhaseStarting:
		return Condition{State: "false", Reason: ReadyReasonStarting}
	case lifecycle.PhaseRunning:
		return Condition{State: "true", Reason: ReadyReasonRunning}
	case lifecycle.PhaseBackoff:
		return Condition{State: "false", Reason: ReadyReasonBackoff}
	case lifecycle.PhaseRollingBack:
		return Condition{State: "false", Reason: ReadyReasonRollingBack}
	case lifecycle.PhaseStopping:
		return Condition{State: "false", Reason: ReadyReasonStopping}
	case lifecycle.PhaseTeardownFailed:
		return Condition{State: "false", Reason: ReadyReasonTeardownFailed}
	case lifecycle.PhaseStopped:
		switch phase {
		case PhaseSucceeded:
			return Condition{State: "false", Reason: ReadyReasonSucceeded}
		case PhaseFailed:
			return Condition{State: "false", Reason: ReadyReasonFailed}
		default:
			return Condition{State: "false", Reason: ReadyReasonStopped}
		}
	default:
		return Condition{State: "false", Reason: ReadyReasonPending}
	}
}

// IsUrgentNodeStatusTransition reports whether next must bypass the coalescing window:
// terminal lifecycle states, unit phase changes into running/succeeded/failed/stopped,
// or entering restart backoff after a non-zero exit.
func IsUrgentNodeStatusTransition(prev *NodeStatusProjection, next NodeStatusProjection, st lifecycle.State) bool {
	if st.Phase == lifecycle.PhaseStopped || st.Phase == lifecycle.PhaseTeardownFailed {
		return true
	}
	switch next.Phase {
	case PhaseRunning, PhaseSucceeded, PhaseFailed, PhaseStopped:
		if prev == nil || prev.Phase != next.Phase {
			return true
		}
	}
	if st.Phase == lifecycle.PhaseBackoff && st.HasExited && st.LastExitCode != 0 {
		if prev == nil || prev.Ready.Reason != ReadyReasonBackoff || prev.RestartCount != next.RestartCount {
			return true
		}
	}
	return false
}

// CheckNodePlacementFence verifies that doc carries valid meta/revision, meta/uid,
// meta/generation, and a spec/placement matching fence's (UnitUID, Node, PlacementEpoch).
func CheckNodePlacementFence(fence NodePlacementFence, doc lkal.Record) (rev int64, gen int64, err error) {
	if err := fence.Validate(); err != nil {
		return 0, 0, err
	}
	metaRec, ok := recordField(doc, "meta")
	if !ok {
		return 0, 0, fmt.Errorf("%w: missing meta record", ErrInvalidUnitDocument)
	}
	revVal, hasRev := lookupField(metaRec, "revision")
	revInt, ok := revVal.(lkal.Int)
	if !hasRev || !ok || int64(revInt) < 1 {
		return 0, 0, fmt.Errorf("%w: meta/revision must be an int >= 1", ErrInvalidUnitDocument)
	}
	rev = int64(revInt)

	uidVal, hasUID := lookupField(metaRec, "uid")
	uidStr, ok := uidVal.(lkal.String)
	if !hasUID || !ok || !isValidUID(string(uidStr)) {
		return 0, 0, fmt.Errorf("%w: meta/uid must be a valid UUID string", ErrInvalidUnitDocument)
	}
	if string(uidStr) != fence.UnitUID {
		return 0, 0, fmt.Errorf("%w: meta/uid %q != expected %q", ErrNodePlacementLost, string(uidStr), fence.UnitUID)
	}

	genVal, hasGen := lookupField(metaRec, "generation")
	genInt, ok := genVal.(lkal.Int)
	if !hasGen || !ok || int64(genInt) < 1 {
		return 0, 0, fmt.Errorf("%w: meta/generation must be an int >= 1", ErrInvalidUnitDocument)
	}
	gen = int64(genInt)

	specRec, ok := recordField(doc, "spec")
	if !ok {
		return 0, 0, fmt.Errorf("%w: missing spec record", ErrInvalidUnitDocument)
	}
	placementVal, hasPlacement := lookupField(specRec, "placement")
	if !hasPlacement {
		return 0, 0, fmt.Errorf("%w: spec/placement absent", ErrNodePlacementLost)
	}
	placementRec, ok := placementVal.(lkal.Record)
	if !ok {
		return 0, 0, fmt.Errorf("%w: spec/placement must be a record", ErrInvalidUnitDocument)
	}
	nodeVal, hasNode := lookupField(placementRec, "node")
	nodeStr, ok := nodeVal.(lkal.String)
	if !hasNode || !ok || !isValidRFC1123Label(string(nodeStr)) {
		return 0, 0, fmt.Errorf("%w: spec/placement/node must be a valid RFC 1123 label", ErrInvalidUnitDocument)
	}
	if string(nodeStr) != fence.Node {
		return 0, 0, fmt.Errorf("%w: spec/placement/node %q != expected %q", ErrNodePlacementLost, string(nodeStr), fence.Node)
	}
	epochVal, hasEpoch := lookupField(placementRec, "epoch")
	epochInt, ok := epochVal.(lkal.Int)
	if !hasEpoch || !ok || int64(epochInt) < 1 {
		return 0, 0, fmt.Errorf("%w: spec/placement/epoch must be an int >= 1", ErrInvalidUnitDocument)
	}
	if int64(epochInt) != fence.PlacementEpoch {
		return 0, 0, fmt.Errorf("%w: spec/placement/epoch %d != expected %d", ErrNodePlacementLost, int64(epochInt), fence.PlacementEpoch)
	}
	return rev, gen, nil
}

// NodeStatusPlanOutcome describes the result of planning a node PatchStatus request.
type NodeStatusPlanOutcome uint8

const (
	// NodeStatusPlanNoOp indicates all seven node-owned status fields already match latest.
	NodeStatusPlanNoOp NodeStatusPlanOutcome = iota
	// NodeStatusPlanPatch indicates Ops holds the 4-OpTest prefix followed by >= 1 mutation op.
	NodeStatusPlanPatch
	// NodeStatusPlanStaleGeneration indicates latest status/observedGeneration > RunSpecGeneration.
	NodeStatusPlanStaleGeneration
)

// NodeStatusPlan is the pure output of PlanNodeStatusPatch / PlanNodeStatusPatchFromProjection.
type NodeStatusPlan struct {
	Outcome    NodeStatusPlanOutcome
	Projection NodeStatusProjection
	Revision   int64
	Ops        []patch.Op
}

// PlanNodeStatusPatch projects st and computes a minimal PatchStatus operation sequence
// guarded by the 4-OpTest atomic placement fence against latest.
func PlanNodeStatusPatch(fence NodePlacementFence, st lifecycle.State, orderedNames []string, latest lkal.Record) (NodeStatusPlan, error) {
	proj, err := ProjectNodeStatus(fence, st, orderedNames)
	if err != nil {
		return NodeStatusPlan{}, err
	}
	return PlanNodeStatusPatchFromProjection(fence, proj, latest)
}

// PlanNodeStatusPatchFromProjection computes a minimal diff against latest for proj,
// prepending the 4-OpTest precondition sequence when at least one node-owned field differs.
func PlanNodeStatusPatchFromProjection(fence NodePlacementFence, proj NodeStatusProjection, latest lkal.Record) (NodeStatusPlan, error) {
	if err := validateNodeStatusProjection(fence, proj); err != nil {
		return NodeStatusPlan{}, err
	}
	rev, gen, err := CheckNodePlacementFence(fence, latest)
	if err != nil {
		return NodeStatusPlan{}, err
	}
	if gen < fence.RunSpecGeneration {
		return NodeStatusPlan{}, fmt.Errorf("%w: meta/generation %d < runSpecGeneration %d", ErrInvalidUnitDocument, gen, fence.RunSpecGeneration)
	}

	var latestStatus lkal.Record
	if statusVal, hasStatus := lookupField(latest, "status"); hasStatus {
		sRec, ok := statusVal.(lkal.Record)
		if !ok {
			return NodeStatusPlan{}, fmt.Errorf("%w: status must be a record", ErrInvalidUnitDocument)
		}
		latestStatus = sRec
	}

	if obsVal, hasObs := lookupField(latestStatus, "observedGeneration"); hasObs {
		obsInt, ok := obsVal.(lkal.Int)
		if !ok || int64(obsInt) < 1 {
			return NodeStatusPlan{}, fmt.Errorf("%w: status/observedGeneration must be an int >= 1", ErrInvalidUnitDocument)
		}
		if int64(obsInt) > proj.ObservedGeneration {
			return NodeStatusPlan{
				Outcome:    NodeStatusPlanStaleGeneration,
				Projection: cloneNodeStatusProjection(proj),
				Revision:   rev,
			}, nil
		}
	}

	wantContainers, err := encodeContainerStatuses(proj.Containers)
	if err != nil {
		return NodeStatusPlan{}, err
	}

	mutations := make([]patch.Op, 0, len(nodeStatusOwnedPaths))

	appendSetIfChanged := func(fieldKey, path string, want lkal.Value) {
		cur, exists := lookupField(latestStatus, fieldKey)
		if !exists || !lkal.Equal(cur, want) {
			mutations = append(mutations, patch.Op{
				Kind:  patch.OpSet,
				Path:  path,
				Value: want,
			})
		}
	}

	appendSetIfChanged("observedGeneration", NodeStatusPathObservedGeneration, lkal.Int(proj.ObservedGeneration))
	appendSetIfChanged("phase", NodeStatusPathPhase, lkal.Enum(proj.Phase))
	appendSetIfChanged("assignedNode", NodeStatusPathAssignedNode, lkal.String(proj.AssignedNode))
	appendSetIfChanged("restartCount", NodeStatusPathRestartCount, lkal.Int(proj.RestartCount))

	if proj.LastExitCode != nil {
		appendSetIfChanged("lastExitCode", NodeStatusPathLastExitCode, lkal.Int(*proj.LastExitCode))
	} else if _, hasExit := lookupField(latestStatus, "lastExitCode"); hasExit {
		mutations = append(mutations, patch.Op{
			Kind: patch.OpDel,
			Path: NodeStatusPathLastExitCode,
		})
	}

	appendSetIfChanged("containers", NodeStatusPathContainers, wantContainers)

	readyMatches, err := readyConditionMatches(latestStatus, proj.Ready)
	if err != nil {
		return NodeStatusPlan{}, err
	}
	if !readyMatches {
		mutations = append(mutations, patch.Op{
			Kind: patch.OpSet,
			Path: NodeStatusPathConditionReady,
			Value: lkal.Record{Fields: []lkal.Field{
				{Key: "state", Value: lkal.Enum(proj.Ready.State)},
				{Key: "reason", Value: lkal.String(proj.Ready.Reason)},
			}},
		})
	}

	if len(mutations) == 0 {
		return NodeStatusPlan{
			Outcome:    NodeStatusPlanNoOp,
			Projection: cloneNodeStatusProjection(proj),
			Revision:   rev,
		}, nil
	}

	ops := make([]patch.Op, 0, 4+len(mutations))
	ops = append(ops,
		patch.Op{Kind: patch.OpTest, Path: NodeStatusPathRevision, Value: lkal.Int(rev)},
		patch.Op{Kind: patch.OpTest, Path: NodeStatusPathUID, Value: lkal.String(fence.UnitUID)},
		patch.Op{Kind: patch.OpTest, Path: NodeStatusPathPlacementNode, Value: lkal.String(fence.Node)},
		patch.Op{Kind: patch.OpTest, Path: NodeStatusPathPlacementEpoch, Value: lkal.Int(fence.PlacementEpoch)},
	)
	ops = append(ops, mutations...)
	return NodeStatusPlan{
		Outcome:    NodeStatusPlanPatch,
		Projection: cloneNodeStatusProjection(proj),
		Revision:   rev,
		Ops:        ops,
	}, nil
}

func validateNodeStatusProjection(fence NodePlacementFence, proj NodeStatusProjection) error {
	if err := fence.Validate(); err != nil {
		return err
	}
	if proj.ObservedGeneration != fence.RunSpecGeneration {
		return fmt.Errorf("%w: observedGeneration %d != runSpecGeneration %d", ErrInvalidNodeStatusFence, proj.ObservedGeneration, fence.RunSpecGeneration)
	}
	if !proj.Phase.Valid() {
		return fmt.Errorf("%w: invalid unit status phase %q", ErrInvalidNodeStatusFence, proj.Phase)
	}
	if proj.AssignedNode != fence.Node {
		return fmt.Errorf("%w: assignedNode %q != fence node %q", ErrInvalidNodeStatusFence, proj.AssignedNode, fence.Node)
	}
	if proj.RestartCount < 0 {
		return fmt.Errorf("%w: restartCount %d must be >= 0", ErrInvalidNodeStatusFence, proj.RestartCount)
	}
	if len(proj.Containers) < 1 || len(proj.Containers) > MaxContainers {
		return fmt.Errorf("%w: container status count %d must be in 1..%d", ErrInvalidNodeStatusFence, len(proj.Containers), MaxContainers)
	}
	switch proj.Ready.State {
	case "true", "false", "unknown":
	default:
		return fmt.Errorf("%w: invalid Ready condition state %q", ErrInvalidNodeStatusFence, proj.Ready.State)
	}
	if proj.Ready.Reason == "" {
		return fmt.Errorf("%w: Ready condition reason must be non-empty", ErrInvalidNodeStatusFence)
	}
	if proj.Ready.Since != "" {
		return fmt.Errorf("%w: Ready condition since must be omitted", ErrInvalidNodeStatusFence)
	}
	return nil
}

func readyConditionMatches(latestStatus lkal.Record, want Condition) (bool, error) {
	condVal, hasCond := lookupField(latestStatus, "condition")
	if !hasCond {
		return false, nil
	}
	condRec, ok := condVal.(lkal.Record)
	if !ok {
		return false, fmt.Errorf("%w: status/condition must be a record", ErrInvalidUnitDocument)
	}
	readyVal, hasReady := lookupField(condRec, ConditionReady)
	if !hasReady {
		return false, nil
	}
	readyRec, ok := readyVal.(lkal.Record)
	if !ok {
		return false, nil
	}
	var (
		gotState  string
		gotReason string
		hasState  bool
		hasReason bool
	)
	for _, f := range readyRec.Fields {
		switch f.Key {
		case "state":
			e, ok := f.Value.(lkal.Enum)
			if !ok {
				return false, nil
			}
			gotState = string(e)
			hasState = true
		case "reason":
			s, ok := f.Value.(lkal.String)
			if !ok {
				return false, nil
			}
			gotReason = string(s)
			hasReason = true
		case "since":
			// Server-stamped timestamp is intentionally ignored during diffing.
		default:
			return false, nil
		}
	}
	return hasState && hasReason && gotState == want.State && gotReason == want.Reason, nil
}

// NodeStatusSeq is the 5-tuple monotonic ordering key for node lifecycle transitions:
// (UnitUID, PlacementEpoch, RunSpecGeneration, RunnerSeq, TransitionSeq).
type NodeStatusSeq struct {
	UnitUID           string
	PlacementEpoch    int64
	RunSpecGeneration int64
	RunnerSeq         uint64
	TransitionSeq     uint64
}

// Compare orders s and other lexicographically across all five tuple fields.
func (s NodeStatusSeq) Compare(other NodeStatusSeq) int {
	if c := cmp.Compare(s.UnitUID, other.UnitUID); c != 0 {
		return c
	}
	if c := cmp.Compare(s.PlacementEpoch, other.PlacementEpoch); c != 0 {
		return c
	}
	if c := cmp.Compare(s.RunSpecGeneration, other.RunSpecGeneration); c != 0 {
		return c
	}
	if c := cmp.Compare(s.RunnerSeq, other.RunnerSeq); c != 0 {
		return c
	}
	return cmp.Compare(s.TransitionSeq, other.TransitionSeq)
}

// NodeStatusEntry pairs a monotonic transition sequence key with its projected status.
type NodeStatusEntry struct {
	Seq        NodeStatusSeq
	Projection NodeStatusProjection
	Urgent     bool
}

// NodeStatusEnqueueResult describes how NodeStatusMailbox.Enqueue handled a transition.
type NodeStatusEnqueueResult uint8

const (
	NodeStatusEnqueueStale NodeStatusEnqueueResult = iota
	NodeStatusEnqueueUnchanged
	NodeStatusEnqueueQueued
	NodeStatusEnqueueUrgent
)

// NodeStatusMailbox is a pure single-unit overwrite-latest mailbox maintaining at most one
// pending slot and at most one in-flight entry under strict 5-tuple monotonic ordering.
type NodeStatusMailbox struct {
	hasHighWater bool
	highWater    NodeStatusSeq

	hasPending bool
	pending    NodeStatusEntry

	hasInFlight bool
	inFlight    NodeStatusEntry

	hasCommitted bool
	committed    NodeStatusEntry
}

// Enqueue filters stale tuples and unchanged projections, otherwise overwriting the single
// pending slot with (seq, proj). Urgent coalescing is sticky across overwrites until taken.
func (m *NodeStatusMailbox) Enqueue(seq NodeStatusSeq, proj NodeStatusProjection, urgent bool) NodeStatusEnqueueResult {
	if m.isStale(seq) {
		return NodeStatusEnqueueStale
	}
	m.highWater = seq
	m.hasHighWater = true

	if baseline, ok := m.baselinePtr(); ok && proj.Equal(*baseline) {
		return NodeStatusEnqueueUnchanged
	}
	if !m.hasInFlight && m.hasCommitted && proj.Equal(m.committed.Projection) {
		m.hasPending = false
		m.pending = NodeStatusEntry{}
		return NodeStatusEnqueueUnchanged
	}

	effectiveUrgent := urgent
	if m.hasPending && m.pending.Urgent {
		effectiveUrgent = true
	}
	m.pending = NodeStatusEntry{
		Seq:        seq,
		Projection: cloneNodeStatusProjection(proj),
		Urgent:     effectiveUrgent,
	}
	m.hasPending = true
	if effectiveUrgent {
		return NodeStatusEnqueueUrgent
	}
	return NodeStatusEnqueueQueued
}

func (m *NodeStatusMailbox) isStale(seq NodeStatusSeq) bool {
	if m.hasHighWater && seq.Compare(m.highWater) <= 0 {
		return true
	}
	if m.hasPending && seq.Compare(m.pending.Seq) <= 0 {
		return true
	}
	if m.hasInFlight && seq.Compare(m.inFlight.Seq) <= 0 {
		return true
	}
	if m.hasCommitted && seq.Compare(m.committed.Seq) <= 0 {
		return true
	}
	return false
}

func (m *NodeStatusMailbox) baselinePtr() (*NodeStatusProjection, bool) {
	if m.hasPending {
		return &m.pending.Projection, true
	}
	if m.hasInFlight {
		return &m.inFlight.Projection, true
	}
	if m.hasCommitted {
		return &m.committed.Projection, true
	}
	return nil, false
}

// BaselineProjection returns a copy of the latest active projection (pending, else in-flight, else committed).
func (m *NodeStatusMailbox) BaselineProjection() (NodeStatusProjection, bool) {
	p, ok := m.baselinePtr()
	if !ok {
		return NodeStatusProjection{}, false
	}
	return cloneNodeStatusProjection(*p), true
}

// TakePending moves the pending slot to in-flight when no RPC is currently in flight.
func (m *NodeStatusMailbox) TakePending() (NodeStatusEntry, bool) {
	if m.hasInFlight || !m.hasPending {
		return NodeStatusEntry{}, false
	}
	m.inFlight = m.pending
	m.hasInFlight = true
	m.pending = NodeStatusEntry{}
	m.hasPending = false
	return NodeStatusEntry{
		Seq:        m.inFlight.Seq,
		Projection: cloneNodeStatusProjection(m.inFlight.Projection),
		Urgent:     m.inFlight.Urgent,
	}, true
}

// CompleteInFlight clears the in-flight entry and records it as committed when committed is true.
func (m *NodeStatusMailbox) CompleteInFlight(committed bool) {
	if !m.hasInFlight {
		return
	}
	if committed {
		m.committed = m.inFlight
		m.hasCommitted = true
	}
	m.inFlight = NodeStatusEntry{}
	m.hasInFlight = false
}

// RequeueInFlight clears the in-flight entry and restores it to pending only if no newer
// entry has already arrived in pending (preserving urgency across the merge).
func (m *NodeStatusMailbox) RequeueInFlight() {
	if !m.hasInFlight {
		return
	}
	if m.hasPending {
		if m.inFlight.Urgent {
			m.pending.Urgent = true
		}
	} else {
		m.pending = m.inFlight
		m.hasPending = true
	}
	m.inFlight = NodeStatusEntry{}
	m.hasInFlight = false
}

// ClearPending drops any unsent pending entry without altering committed or high-water sequence state.
func (m *NodeStatusMailbox) ClearPending() {
	m.pending = NodeStatusEntry{}
	m.hasPending = false
}

// HasPending reports whether an unsent transition is queued in the pending slot.
func (m *NodeStatusMailbox) HasPending() bool {
	return m.hasPending
}

// PendingUrgent reports whether the pending slot is marked for immediate flush.
func (m *NodeStatusMailbox) PendingUrgent() bool {
	return m.hasPending && m.pending.Urgent
}

// HasInFlight reports whether an entry is currently marked in-flight.
func (m *NodeStatusMailbox) HasInFlight() bool {
	return m.hasInFlight
}

// LastCommitted returns a copy of the last committed entry, if any.
func (m *NodeStatusMailbox) LastCommitted() (NodeStatusEntry, bool) {
	if !m.hasCommitted {
		return NodeStatusEntry{}, false
	}
	return NodeStatusEntry{
		Seq:        m.committed.Seq,
		Projection: cloneNodeStatusProjection(m.committed.Projection),
		Urgent:     m.committed.Urgent,
	}, true
}

// NodeStatusErrorAction classifies the retry and teardown disposition for a PatchStatus failure.
type NodeStatusErrorAction uint8

const (
	// NodeStatusActionFailClosed stops retrying (0 retries) without tearing down the Runner.
	NodeStatusActionFailClosed NodeStatusErrorAction = iota
	// NodeStatusActionTeardown stops retrying (0 retries) and triggers immediate Runner teardown.
	NodeStatusActionTeardown
	// NodeStatusActionRetryCAS re-reads latest, re-checks the placement fence, and retries with backoff.
	NodeStatusActionRetryCAS
	// NodeStatusActionReReadIndeterminate avoids blind resend, re-reads latest, and sends only unapplied diffs.
	NodeStatusActionReReadIndeterminate
	// NodeStatusActionRequeueBackoff skips immediate retry and retries after exponential backoff.
	NodeStatusActionRequeueBackoff
)

// NodeStatusFailure is the pure, transport-independent summary of a failed PatchStatus RPC.
type NodeStatusFailure struct {
	HasResponse bool
	Status      int
	Kind        string
	Code        ownership.Code
	Transport   bool
}

// ClassifyNodeStatusFailure maps a PatchStatus failure onto its exact retry/teardown disposition.
func ClassifyNodeStatusFailure(f NodeStatusFailure) NodeStatusErrorAction {
	if !f.HasResponse {
		if f.Transport {
			return NodeStatusActionReReadIndeterminate
		}
		return NodeStatusActionFailClosed
	}
	if f.Code == ownership.CodeIndeterminateOutcome {
		return NodeStatusActionReReadIndeterminate
	}
	if f.Status == 409 && f.Kind == "casConflict" && f.Code == "" {
		return NodeStatusActionRetryCAS
	}
	if f.Status == 409 && f.Kind == "conflict" && f.Code == "" {
		return NodeStatusActionTeardown
	}
	if f.Status == 404 || f.Kind == "notFound" {
		return NodeStatusActionTeardown
	}
	if f.Status == 503 && f.Code == "" {
		return NodeStatusActionRequeueBackoff
	}
	return NodeStatusActionFailClosed
}

// ClassifyNodeStatusReadFailure maps a failed re-read GET onto its retry/teardown disposition.
func ClassifyNodeStatusReadFailure(f NodeStatusFailure) NodeStatusErrorAction {
	if !f.HasResponse {
		if f.Transport {
			return NodeStatusActionRequeueBackoff
		}
		return NodeStatusActionFailClosed
	}
	if f.Status == 404 || f.Kind == "notFound" {
		return NodeStatusActionTeardown
	}
	if f.Status == 503 && f.Code == "" {
		return NodeStatusActionRequeueBackoff
	}
	return NodeStatusActionFailClosed
}

func optInt64Equal(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func isValidUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := range len(s) {
		b := s[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if b != '-' {
				return false
			}
			continue
		}
		if (b < '0' || b > '9') && (b < 'a' || b > 'f') {
			return false
		}
	}
	return true
}
