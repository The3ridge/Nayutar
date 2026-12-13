package clustersim

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/nodehealth"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

const (
	// ConvergenceBudgetMultiplier sets the recovery event budget to 20 * R (ADR 0064 D8).
	ConvergenceBudgetMultiplier = 20
	// BudgetReplayMultiplier replays a BUDGET run once at 10 * Budget for triage without passing it (ADR 0064 D7).
	BudgetReplayMultiplier = 10
	// ScopeLimitStatementEN is the exact scope limit statement required by ADR 0064 D7.
	ScopeLimitStatementEN = "No write cycle, STALL, or budget exhaustion was observed across N seeded runs of the closed recovery phase."
)

// FormatScopeLimitStatement returns the ADR 0064 D7 scope-limit sentence for n seeded runs.
func FormatScopeLimitStatement(n int) string {
	return fmt.Sprintf("No write cycle, STALL, or budget exhaustion was observed across %d seeded runs of the closed recovery phase.", n)
}

// ConvergenceOutcome classifies a closed recovery-phase evaluation (ADR 0064 D6-D7).
type ConvergenceOutcome uint8

const (
	OutcomeConverged ConvergenceOutcome = iota + 1
	OutcomeStall
	OutcomeBudget
)

// String returns the canonical uppercase outcome token.
func (o ConvergenceOutcome) String() string {
	switch o {
	case OutcomeConverged:
		return "CONVERGED"
	case OutcomeStall:
		return "STALL"
	case OutcomeBudget:
		return "BUDGET"
	default:
		return "UNKNOWN"
	}
}

// CoverageCounterID names one active ADR 0065 sometimes-coverage counter.
type CoverageCounterID string

const (
	CounterRealCAS             CoverageCounterID = "a"
	CounterSelfConflict        CoverageCounterID = "b"
	CounterStaleFirstRead      CoverageCounterID = "c"
	CounterDepth2StaleCAS      CoverageCounterID = "c2"
	CounterRetrySuccess        CoverageCounterID = "d"
	CounterRequeue             CoverageCounterID = "r1"
	CounterRequeueRecovered    CoverageCounterID = "r2"
	CounterPerturbIntermediate CoverageCounterID = "e:intermediate"
	CounterPerturbUnobserved   CoverageCounterID = "e:unobserved"
)

// CoverageCounterSpec declares one active counter and its initial ADR 0065 D5 threshold.
type CoverageCounterSpec struct {
	ID                 CoverageCounterID
	Label              string
	MinDistinctRuns    int
	RequireNonEmptyFam PerturbationFamily
}

// ActiveCoverageCounters is the visible constant list of enabled ADR 0065 counters and initial thresholds.
var ActiveCoverageCounters = []CoverageCounterSpec{
	{ID: CounterRealCAS, Label: "real CAS conflict (other controller)", MinDistinctRuns: 20},
	{ID: CounterSelfConflict, Label: "self CAS conflict (same controller lagging snapshot)", MinDistinctRuns: 1},
	{ID: CounterStaleFirstRead, Label: "stale first-read write (core-read fields, external diff)", MinDistinctRuns: 5},
	{ID: CounterDepth2StaleCAS, Label: "depth-2 stale write failing with real CAS conflict", MinDistinctRuns: 5},
	{ID: CounterRetrySuccess, Label: "successful immediate RoC retry after real CAS conflict", MinDistinctRuns: 20},
	{ID: CounterRequeue, Label: "RunnerCore requeue decision returned", MinDistinctRuns: 1},
	{ID: CounterRequeueRecovered, Label: "requeued key later reconciled with err==nil", MinDistinctRuns: 1},
	{ID: CounterPerturbIntermediate, Label: "intermediate perturbation plan fired", MinDistinctRuns: 1, RequireNonEmptyFam: PerturbationIntermediate},
	{ID: CounterPerturbUnobserved, Label: "unobserved perturbation plan fired", MinDistinctRuns: 1, RequireNonEmptyFam: PerturbationUnobserved},
}

// NonGatedConflictClasses enumerates rejected-write classes recorded outside (a)-(d) (ADR 0065 D1/D3).
var NonGatedConflictClasses = []ConflictClass{
	ConflictEnv,
	ConflictInjected,
	ConflictNonBodyTxn,
}

// DesiredClusterState captures the frozen desired workloads and node candidates at quiescence.
type DesiredClusterState struct {
	Tenant    string
	Workloads []controller.DesiredWorkload
	Nodes     []work.NodeCandidate
}

// ExtractDesiredClusterState extracts sorted DesiredWorkloads and NodeCandidates from snap.
func ExtractDesiredClusterState(tenantName string, snap *ClusterStoreSnapshot) (DesiredClusterState, error) {
	if snap == nil {
		return DesiredClusterState{}, errors.New("clustersim: nil store snapshot at quiescence")
	}
	wls := make([]controller.DesiredWorkload, 0, len(snap.Workloads))
	for _, doc := range snap.Workloads {
		item, err := controller.DecodeWorkloadItem(doc)
		if err != nil {
			return DesiredClusterState{}, fmt.Errorf("decode frozen workload: %w", err)
		}
		wls = append(wls, controller.DesiredWorkload{
			Name:       item.Name,
			UID:        item.UID,
			Generation: item.Generation,
			Spec:       item.Spec,
		})
	}
	slices.SortFunc(wls, func(a, b controller.DesiredWorkload) int {
		return strings.Compare(a.Name, b.Name)
	})
	return DesiredClusterState{
		Tenant:    tenantName,
		Workloads: wls,
		Nodes:     nodeCandidatesFromRecords(snap.Nodes, snap.NodeHealth),
	}, nil
}

// EvaluateConvergencePredicate evaluates the projected workloadMatched and placementMatched
// predicates against snap (ADR 0064 D5; owned-unit projection excludes unowned probes such as rogue-k201).
func EvaluateConvergencePredicate(desired DesiredClusterState, snap *ClusterStoreSnapshot) (bool, string, error) {
	if snap == nil {
		return false, "final snapshot is nil", nil
	}
	wlByName := make(map[string]controller.WorkloadItem, len(snap.Workloads))
	for _, doc := range snap.Workloads {
		item, err := controller.DecodeWorkloadItem(doc)
		if err != nil {
			return false, "", fmt.Errorf("decode workload: %w", err)
		}
		wlByName[item.Name] = item
	}
	units, err := decodeUnitRecords(snap.Units)
	if err != nil {
		return false, "", err
	}
	storeNodes := nodeCandidatesFromRecords(snap.Nodes, snap.NodeHealth)
	if !controller.NodeCandidatesEqual(storeNodes, desired.Nodes) {
		return false, fmt.Sprintf("node candidates diverged: got %+v, want %+v", storeNodes, desired.Nodes), nil
	}
	if len(wlByName) != len(desired.Workloads) {
		return false, fmt.Sprintf("workload count = %d, want %d", len(wlByName), len(desired.Workloads)), nil
	}
	desiredByName := make(map[string]controller.DesiredWorkload, len(desired.Workloads))
	for _, dw := range desired.Workloads {
		desiredByName[dw.Name] = dw
		wl, ok := wlByName[dw.Name]
		if !ok {
			return false, fmt.Sprintf("missing desired workload %q", dw.Name), nil
		}
		if !controller.ProjectedWorkloadMatched(desired.Tenant, int64(snap.Rev), desired.Tenant, dw, wl, units) {
			specRank := controller.WorkloadSpecRank(dw, units)
			statusBad := controller.WorkloadStatusBad(desired.Tenant, wl, units)
			wf := controller.ProjectedWorkloadStoreWellFormed(desired.Tenant, dw.Name, int64(snap.Rev), desired.Tenant, wl, units)
			return false, fmt.Sprintf("workload %q not matched (wellFormed=%v specRank=%d statusBad=%d gen=%d/%d specEq=%v rev=%d)",
				dw.Name, wf, specRank, statusBad, wl.Generation, dw.Generation, controller.WorkloadSpecsEqual(wl.Spec, dw.Spec), snap.Rev), nil
		}
		if !controller.ProjectedPlacementMatched(dw.Name, desired.Nodes, storeNodes, units) {
			owned := controller.CollectOwnedUnits(dw.Name, units)
			pSpec := controller.PlacementSpecRank(desired.Nodes, owned)
			pStat := controller.PlacementStatusRank(desired.Nodes, owned)
			return false, fmt.Sprintf("placement for workload %q not matched (specRank=%d statusRank=%d ownedUnits=%d)",
				dw.Name, pSpec, pStat, len(owned)), nil
		}
	}
	for _, u := range units {
		if len(u.Spec.Owner) == 0 {
			continue
		}
		ownerName, ok := controller.ParseWorkloadFromUnitName(u)
		if !ok {
			continue
		}
		dw, exists := desiredByName[ownerName]
		if !exists {
			return false, fmt.Sprintf("orphan unit %q references absent workload %q (absentSpecRank=%d)",
				u.Name, ownerName, controller.AbsentWorkloadSpecRank(ownerName, units)), nil
		}
		if u.Spec.OwnerUID != dw.UID {
			return false, fmt.Sprintf("stale orphan unit %q for workload %q has ownerUid=%q, want %q",
				u.Name, ownerName, u.Spec.OwnerUID, dw.UID), nil
		}
	}
	return true, "", nil
}

// BudgetMeasurement reports the measured fault-free [1, D] controller event distribution and 20*R budget.
type BudgetMeasurement struct {
	Seeds  int
	R      uint64
	Budget int
	Min    uint64
	P50    uint64
	P95    uint64
	P99    uint64
	Max    uint64
}

// MeasureFaultFreeBudgetR computes R as max TotalCtrlEvents (t=0 to CONVERGED, excluding node periodic
// ticks and pre-fire resync timers) over fault-free [1, D] runs on seeds (ADR 0064 D8).
func MeasureFaultFreeBudgetR(buildCfg func(seed uint64) ControllerSimConfig, seeds []uint64) (BudgetMeasurement, error) {
	if len(seeds) == 0 {
		return BudgetMeasurement{}, errors.New("clustersim: MeasureFaultFreeBudgetR requires at least one seed")
	}
	totals := make([]int, 0, len(seeds))
	var maxEvents uint64
	for _, seed := range seeds {
		cfg := buildCfg(seed)
		cfg.Seed = seed
		cfg.JitterFree = false
		cfg.Faults = FaultConfig{}
		cfg.Plan = nil
		cfg.MaxRecoveryEvents = DefaultMaxRecoveryEvents
		ev, err := RunEvaluatedControllerSim(cfg, EvalOptions{
			Scenario:       "budget-measure",
			ReplayOnBudget: false,
		})
		if err != nil {
			return BudgetMeasurement{}, fmt.Errorf("fault-free budget seed %d failed: %w", seed, err)
		}
		if ev.Outcome != OutcomeConverged {
			return BudgetMeasurement{}, fmt.Errorf("fault-free budget seed %d outcome=%s (%s)", seed, ev.Outcome, ev.PredicateReason)
		}
		n := ev.Sim.TotalCtrlEvents
		if n > maxEvents {
			maxEvents = n
		}
		totals = append(totals, int(n))
	}
	slices.Sort(totals)
	budget := max(int(maxEvents)*ConvergenceBudgetMultiplier, 1)
	return BudgetMeasurement{
		Seeds:  len(seeds),
		R:      maxEvents,
		Budget: budget,
		Min:    uint64(totals[0]),
		P50:    uint64(percentileSorted(totals, 50)),
		P95:    uint64(percentileSorted(totals, 95)),
		P99:    uint64(percentileSorted(totals, 99)),
		Max:    maxEvents,
	}, nil
}

// RankViolation describes a single ADR 0066 recovery-phase specRank contract violation.
// VisitedSnapshots carries the compact sequence of distinct recovery-phase store snapshots
// up to this write for offline Lean batch triage (ADR 0066 D7(ii)).
type RankViolation struct {
	Controller       string
	Role             ControllerRole
	Op               string
	Object           keyspace.Object
	NowMs            int64
	RevBefore        store.Rev
	RevAfter         store.Rev
	RankBefore       int
	RankAfter        int
	Kind             string
	Reason           string
	VisitedSnapshots []ClusterStoreSnapshot
}

// Error formats v concisely for failure diagnostics.
func (v RankViolation) Error() string {
	return fmt.Sprintf("specRank violation (%s) controller=%s op=%s obj=%s at=%dms rev=%d->%d rank=%d->%d snapshots=%d: %s",
		v.Kind, v.Controller, v.Op, formatObject(v.Object), v.NowMs, v.RevBefore, v.RevAfter, v.RankBefore, v.RankAfter, len(v.VisitedSnapshots), v.Reason)
}

// ControllerRankStats aggregates ADR 0066 runtime rank monitor counters for one controller.
type ControllerRankStats struct {
	SpecWritesChecked               int
	SpecWritesReadCurrentWriteStale int
	SpecWritesStaleExternalInput    int
	StatusWrites                    int
	StatusChangedSpecRank           int
	StatusRaisedWorkloadRank        int
	StatusRaisedPlacementRank       int
}

// Add merges o into s.
func (s *ControllerRankStats) Add(o ControllerRankStats) {
	s.SpecWritesChecked += o.SpecWritesChecked
	s.SpecWritesReadCurrentWriteStale += o.SpecWritesReadCurrentWriteStale
	s.SpecWritesStaleExternalInput += o.SpecWritesStaleExternalInput
	s.StatusWrites += o.StatusWrites
	s.StatusChangedSpecRank += o.StatusChangedSpecRank
	s.StatusRaisedWorkloadRank += o.StatusRaisedWorkloadRank
	s.StatusRaisedPlacementRank += o.StatusRaisedPlacementRank
}

// RankMonitorReport holds collected ADR 0066 monitor counters and any violations for one or more runs.
type RankMonitorReport struct {
	PreRecoveryRecorded int
	ByController        map[string]ControllerRankStats
	Violations          []RankViolation
}

// Merge accumulates o into r.
func (r *RankMonitorReport) Merge(o RankMonitorReport) {
	if r.ByController == nil {
		r.ByController = make(map[string]ControllerRankStats)
	}
	r.PreRecoveryRecorded += o.PreRecoveryRecorded
	for ctrl, st := range o.ByController {
		cur := r.ByController[ctrl]
		cur.Add(st)
		r.ByController[ctrl] = cur
	}
	r.Violations = append(r.Violations, o.Violations...)
}

// Format returns a deterministic multi-line summary of ADR 0066 rank monitoring statistics.
func (r RankMonitorReport) Format() string {
	var b strings.Builder
	fmt.Fprintf(&b, "ADR 0066 specRank monitor: preRecoveryRecorded=%d violations=%d\n", r.PreRecoveryRecorded, len(r.Violations))
	names := make([]string, 0, len(r.ByController))
	for name := range r.ByController {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		st := r.ByController[name]
		fmt.Fprintf(&b, "  %-16s specChecked=%d readCurWriteStale=%d staleExt=%d statusWrites=%d statusChangedSpecRank=%d statusRaisedWorkloadRank=%d statusRaisedPlacementRank=%d\n",
			name,
			st.SpecWritesChecked,
			st.SpecWritesReadCurrentWriteStale,
			st.SpecWritesStaleExternalInput,
			st.StatusWrites,
			st.StatusChangedSpecRank,
			st.StatusRaisedWorkloadRank,
			st.StatusRaisedPlacementRank,
		)
	}
	return b.String()
}

// RankMonitor observes controller writes and enforces ADR 0066 strictly after quiescence.
type RankMonitor struct {
	tenant      string
	report      RankMonitorReport
	visited     []ClusterStoreSnapshot
	lastVisited store.Rev
	hasVisited  bool
}

// NewRankMonitor creates a RankMonitor for tenantName.
func NewRankMonitor(tenantName string) *RankMonitor {
	return &RankMonitor{
		tenant: tenantName,
		report: RankMonitorReport{
			ByController: make(map[string]ControllerRankStats),
		},
	}
}

func (m *RankMonitor) recordVisited(snap *ClusterStoreSnapshot) {
	if snap == nil {
		return
	}
	if m.hasVisited && snap.Rev == m.lastVisited {
		return
	}
	m.hasVisited = true
	m.lastVisited = snap.Rev
	m.visited = append(m.visited, cloneClusterStoreSnapshot(*snap))
}

// OnQuiescence records the store snapshot at the start of the recovery phase.
func (m *RankMonitor) OnQuiescence(snap *ClusterStoreSnapshot) {
	m.recordVisited(snap)
}

// ObserveWrite processes one WriteObservation according to ADR 0066 D1-D4.
func (m *RankMonitor) ObserveWrite(hist *StoreHistory, obs WriteObservation) {
	if obs.Err != nil {
		return
	}
	if !obs.InRecovery {
		// Record rank before quiescence without asserting (ADR 0066 D2).
		m.report.PreRecoveryRecorded++
		return
	}
	if obs.BeforeStore == nil || obs.AfterStore == nil {
		return
	}
	m.recordVisited(obs.BeforeStore)
	m.recordVisited(obs.AfterStore)

	beforeUnits, err := decodeUnitRecords(obs.BeforeStore.Units)
	if err != nil {
		m.appendViolation(obs, 0, 0, "decode_error", err.Error())
		return
	}
	afterUnits, err := decodeUnitRecords(obs.AfterStore.Units)
	if err != nil {
		m.appendViolation(obs, 0, 0, "decode_error", err.Error())
		return
	}

	st := m.report.ByController[obs.Controller]
	defer func() {
		m.report.ByController[obs.Controller] = st
	}()

	if obs.IsStatusWrite {
		st.StatusWrites++
		switch obs.Role {
		case RoleWorkload:
			wlBefore, okB := findWorkloadItem(obs.BeforeStore.Workloads, obs.ReconcileKey)
			wlAfter, okA := findWorkloadItem(obs.AfterStore.Workloads, obs.ReconcileKey)
			if okB && okA {
				dw := controller.DesiredWorkload{Name: wlBefore.Name, UID: wlBefore.UID, Generation: wlBefore.Generation, Spec: wlBefore.Spec}
				sb := controller.WorkloadSpecRank(dw, beforeUnits)
				sa := controller.WorkloadSpecRank(dw, afterUnits)
				if sb != sa {
					st.StatusChangedSpecRank++
				}
				fb := controller.WorkloadRank(m.tenant, dw, wlBefore, beforeUnits)
				fa := controller.WorkloadRank(m.tenant, dw, wlAfter, afterUnits)
				if fa > fb {
					st.StatusRaisedWorkloadRank++
				}
			}
		case RolePlacement:
			nodesB := nodeCandidatesFromRecords(obs.BeforeStore.Nodes, obs.BeforeStore.NodeHealth)
			nodesA := nodeCandidatesFromRecords(obs.AfterStore.Nodes, obs.AfterStore.NodeHealth)
			if controller.PlacementSpecMeasure(nodesB, beforeUnits) != controller.PlacementSpecMeasure(nodesA, afterUnits) {
				st.StatusChangedSpecRank++
			}
			if controller.PlacementRank(nodesA, afterUnits) > controller.PlacementRank(nodesB, beforeUnits) {
				st.StatusRaisedPlacementRank++
			}
			for _, wlDoc := range obs.BeforeStore.Workloads {
				wlB, derr := controller.DecodeWorkloadItem(wlDoc)
				if derr != nil {
					m.appendViolation(obs, 0, 0, "decode_error", derr.Error())
					return
				}
				wlA, okA := findWorkloadItem(obs.AfterStore.Workloads, wlB.Name)
				if !okA {
					continue
				}
				dw := controller.DesiredWorkload{Name: wlB.Name, UID: wlB.UID, Generation: wlB.Generation, Spec: wlB.Spec}
				if controller.WorkloadRank(m.tenant, dw, wlA, afterUnits) > controller.WorkloadRank(m.tenant, dw, wlB, beforeUnits) {
					st.StatusRaisedWorkloadRank++
				}
			}
		}
		return
	}

	if !obs.IsSpecWrite {
		return
	}

	switch obs.Role {
	case RoleWorkload:
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: obs.ReconcileKey}
		liveDoc, liveExists := findRecordByObjectName(obs.BeforeStore.Workloads, obs.ReconcileKey)
		recIn, hasObs := obs.Inputs.Objects[wlObj]
		extAtWrite := hasObs && workloadExternalInputsEqual(recIn.Exists, recIn.Doc, liveExists, liveDoc)
		if !extAtWrite {
			extAtRead := false
			if hasObs && hist != nil {
				wlKind := KindKey{Tenant: m.tenant, Group: work.GroupWork, Kind: work.KindWorkload}
				atReadSnap := hist.SnapshotAt(wlKind, recIn.StoreRevAtRead)
				rDoc, rExists, gerr := atReadSnap.Get(wlObj)
				if gerr == nil {
					extAtRead = workloadExternalInputsEqual(recIn.Exists, recIn.Doc, rExists, rDoc)
				}
			}
			if extAtRead {
				st.SpecWritesReadCurrentWriteStale++
			} else {
				st.SpecWritesStaleExternalInput++
			}
			return
		}
		st.SpecWritesChecked++
		if !liveExists {
			rankBefore := controller.AbsentWorkloadSpecRank(obs.ReconcileKey, beforeUnits)
			rankAfter := controller.AbsentWorkloadSpecRank(obs.ReconcileKey, afterUnits)
			if rankAfter > rankBefore {
				m.appendViolation(obs, rankBefore, rankAfter, "rank_increased", "absent workload specRank increased")
			} else if obs.RevAfter > obs.RevBefore && rankAfter >= rankBefore {
				m.appendViolation(obs, rankBefore, rankAfter, "non_strict_decrease", "absent workload specRank did not strictly decrease on store-changing spec write")
			}
			return
		}
		liveWl, derr := controller.DecodeWorkloadItem(liveDoc)
		if derr != nil {
			m.appendViolation(obs, 0, 0, "decode_error", derr.Error())
			return
		}
		desired := controller.DesiredWorkload{Name: liveWl.Name, UID: liveWl.UID, Generation: liveWl.Generation, Spec: liveWl.Spec}
		rankBefore := controller.WorkloadSpecRank(desired, beforeUnits)
		rankAfter := controller.WorkloadSpecRank(desired, afterUnits)
		if rankAfter > rankBefore {
			m.appendViolation(obs, rankBefore, rankAfter, "rank_increased", "projected workload specRank increased")
		} else if obs.RevAfter > obs.RevBefore && rankAfter >= rankBefore {
			m.appendViolation(obs, rankBefore, rankAfter, "non_strict_decrease", "projected workload specRank did not strictly decrease on store-changing spec write")
		}

	case RolePlacement:
		liveNodes := nodeCandidatesFromRecords(obs.BeforeStore.Nodes, obs.BeforeStore.NodeHealth)
		obsNodes := nodeCandidatesFromRecords(obs.Inputs.Nodes.Nodes, obs.Inputs.Nodes.NodeHealth)
		extAtWrite := obs.Inputs.Nodes.HasRead && controller.NodeCandidatesEqual(obsNodes, liveNodes)
		if !extAtWrite {
			if obs.Inputs.Nodes.HasRead && obs.Inputs.Nodes.MatchedLiveAtRead {
				st.SpecWritesReadCurrentWriteStale++
			} else {
				st.SpecWritesStaleExternalInput++
			}
			return
		}
		st.SpecWritesChecked++
		// Evaluate PlacementSpecMeasure on ALL tenant units including unowned probes.
		rankBefore := controller.PlacementSpecMeasure(liveNodes, beforeUnits)
		rankAfter := controller.PlacementSpecMeasure(liveNodes, afterUnits)
		if rankAfter > rankBefore {
			m.appendViolation(obs, rankBefore, rankAfter, "rank_increased", "all-units placement specMeasure increased")
		} else if obs.RevAfter > obs.RevBefore && rankAfter >= rankBefore {
			m.appendViolation(obs, rankBefore, rankAfter, "non_strict_decrease", "all-units placement specMeasure did not strictly decrease on store-changing spec write")
		}
	}
}

func (m *RankMonitor) appendViolation(obs WriteObservation, rankBefore, rankAfter int, kind, reason string) {
	snaps := make([]ClusterStoreSnapshot, len(m.visited))
	for i := range m.visited {
		snaps[i] = cloneClusterStoreSnapshot(m.visited[i])
	}
	m.report.Violations = append(m.report.Violations, RankViolation{
		Controller:       obs.Controller,
		Role:             obs.Role,
		Op:               obs.Op,
		Object:           obs.Object,
		NowMs:            obs.NowMs,
		RevBefore:        obs.RevBefore,
		RevAfter:         obs.RevAfter,
		RankBefore:       rankBefore,
		RankAfter:        rankAfter,
		Kind:             kind,
		Reason:           reason,
		VisitedSnapshots: snaps,
	})
}

// Report returns the accumulated RankMonitorReport and releases temporary snapshot memory.
func (m *RankMonitor) Report() RankMonitorReport {
	m.visited = nil
	out := RankMonitorReport{
		PreRecoveryRecorded: m.report.PreRecoveryRecorded,
		ByController:        make(map[string]ControllerRankStats, len(m.report.ByController)),
		Violations:          slices.Clone(m.report.Violations),
	}
	for k, v := range m.report.ByController {
		out.ByController[k] = v
	}
	return out
}

// ControllerWriteCounts holds per-controller per-run write and conflict counts for ADR 0065 D7 tail reporting.
type ControllerWriteCounts struct {
	SuccessWrites int
	RealCAS       int
	Self          int
	Env           int
	Injected      int
	NonBodyTxn    int
}

// TotalConflicts returns all classified conflicts across every class for this controller in one run.
func (c ControllerWriteCounts) TotalConflicts() int {
	return c.RealCAS + c.Self + c.Env + c.Injected + c.NonBodyTxn
}

// RequeueBreakdown classifies RunnerCore requeue decisions by cause (ADR 0065 D4(r1)).
type RequeueBreakdown struct {
	BudgetExhaustedRealOrInjected int
	BudgetExhaustedWithRealCAS    int
	BudgetExhaustedWithInjected   int
	OtherK502                     int
	OtherRead                     int
	Other                         int
}

// Add merges o into b.
func (b *RequeueBreakdown) Add(o RequeueBreakdown) {
	b.BudgetExhaustedRealOrInjected += o.BudgetExhaustedRealOrInjected
	b.BudgetExhaustedWithRealCAS += o.BudgetExhaustedWithRealCAS
	b.BudgetExhaustedWithInjected += o.BudgetExhaustedWithInjected
	b.OtherK502 += o.OtherK502
	b.OtherRead += o.OtherRead
	b.Other += o.Other
}

// TotalOther returns all non-budget-exhaustion requeues.
func (b RequeueBreakdown) TotalOther() int {
	return b.OtherK502 + b.OtherRead + b.Other
}

// RunCoverageRecord holds ADR 0065 per-run event flags and counts before untimed-signature deduplication.
type RunCoverageRecord struct {
	Signature               string
	HasRealCAS              bool
	HasSelfConflict         bool
	HasStaleFirstRead       bool
	HasStaleAtReadAndWrite  bool
	HasDepth2StaleCAS       bool
	HasRetrySuccess         bool
	HasRawRetrySuccess      bool
	HasRequeue              bool
	HasRequeueRecovered     bool
	Requeues                RequeueBreakdown
	NonGatedEnv             int
	NonGatedInjected        int
	NonGatedNonBodyTxn      int
	LiveListReReads         int
	LiveNodeListReReads     int
	Perturbation            PerturbationOutcome
	PerController           map[string]ControllerWriteCounts
	tenant                  string
	sawRealCASThisRun       bool
	sawInjectedThisRun      bool
	requeuedKeys            map[string]bool
	stepSawRealCAS          map[string]bool
	stepSawInjectedConflict map[string]bool
}

func newRunCoverageRecord(tenantName string) RunCoverageRecord {
	return RunCoverageRecord{
		tenant:                  tenantName,
		PerController:           make(map[string]ControllerWriteCounts),
		requeuedKeys:            make(map[string]bool),
		stepSawRealCAS:          make(map[string]bool),
		stepSawInjectedConflict: make(map[string]bool),
	}
}

func stepKeyID(ctrlName, key string) string { return ctrlName + "\x00" + key }

// ObserveWrite updates per-run ADR 0065 flags and per-controller counters from one fired write.
func (r *RunCoverageRecord) ObserveWrite(hist *StoreHistory, obs WriteObservation) {
	if r.PerController == nil {
		r.PerController = make(map[string]ControllerWriteCounts)
	}
	if r.stepSawRealCAS == nil {
		r.stepSawRealCAS = make(map[string]bool)
	}
	if r.stepSawInjectedConflict == nil {
		r.stepSawInjectedConflict = make(map[string]bool)
	}
	cc := r.PerController[obs.Controller]
	sk := stepKeyID(obs.Controller, obs.ReconcileKey)
	if obs.Err == nil {
		cc.SuccessWrites++
		if obs.IsRetry && obs.RetryAfterConflict == ConflictRealCAS {
			r.HasRawRetrySuccess = true
			if obs.RetryUsedFreshNonTarget {
				r.HasRetrySuccess = true
			}
		}
	} else {
		switch obs.Conflict {
		case ConflictRealCAS:
			cc.RealCAS++
			r.HasRealCAS = true
			r.sawRealCASThisRun = true
			r.stepSawRealCAS[sk] = true
		case ConflictSelf:
			cc.Self++
			r.HasSelfConflict = true
		case ConflictEnv:
			cc.Env++
			r.NonGatedEnv++
		case ConflictInjected:
			cc.Injected++
			r.NonGatedInjected++
			r.sawInjectedThisRun = true
			r.stepSawInjectedConflict[sk] = true
		case ConflictNonBodyTxn:
			cc.NonBodyTxn++
			r.NonGatedNonBodyTxn++
		}
	}
	r.PerController[obs.Controller] = cc

	// (c) Stale first-read write: compare snapshot-backed core-read fields against live store at write firing,
	// strictly excluding diffs caused solely by the writer controller's own writes (ADR 0065 D4).
	if !obs.IsRetry && !obs.Injected && obs.BeforeStore != nil {
		staleAtWrite, staleAtRead := IsStaleFirstReadWrite(r.tenant, hist, obs)
		if staleAtWrite {
			r.HasStaleFirstRead = true
			if staleAtRead {
				r.HasStaleAtReadAndWrite = true
			}
			if obs.Conflict == ConflictRealCAS {
				r.HasDepth2StaleCAS = true
			}
		}
	}
}

// ObserveStep updates (r1) and (r2) from one RunnerCore.ProcessKey completion.
func (r *RunCoverageRecord) ObserveStep(obs StepObservation) {
	if r.requeuedKeys == nil {
		r.requeuedKeys = make(map[string]bool)
	}
	sk := stepKeyID(obs.Controller, obs.Key)
	if obs.Requeue {
		r.HasRequeue = true
		r.requeuedKeys[sk] = true
		switch {
		case errors.Is(obs.Err, controller.ErrConflictBudgetExhausted):
			if r.stepSawRealCAS[sk] || r.stepSawInjectedConflict[sk] {
				r.Requeues.BudgetExhaustedRealOrInjected++
				if r.stepSawRealCAS[sk] {
					r.Requeues.BudgetExhaustedWithRealCAS++
				}
				if r.stepSawInjectedConflict[sk] {
					r.Requeues.BudgetExhaustedWithInjected++
				}
			} else {
				r.Requeues.Other++
			}
		case controller.ClassifyWriteError(obs.Err) == controller.DispositionReReadOnIndeterminate:
			r.Requeues.OtherK502++
		case controller.IsReadFailure(obs.Err):
			r.Requeues.OtherRead++
		default:
			r.Requeues.Other++
		}
	} else if obs.Err == nil && r.requeuedKeys[sk] {
		r.HasRequeueRecovered = true
	}
	delete(r.stepSawRealCAS, sk)
	delete(r.stepSawInjectedConflict, sk)
}

// IsStaleFirstReadWrite reports whether obs (a non-retry write) used at least one snapshot-backed
// input whose core-read fields differ from obs.BeforeStore due to a writer other than obs.Controller.
// The second bool reports whether that external core-field change was already committed when the read ran.
func IsStaleFirstReadWrite(tenantName string, hist *StoreHistory, obs WriteObservation) (staleAtWrite bool, staleAtReadAndWrite bool) {
	if obs.IsRetry || obs.BeforeStore == nil {
		return false, false
	}
	if tenantName == "" {
		tenantName = "alpha"
	}
	switch obs.Role {
	case RoleWorkload:
		for obj, in := range obs.InitialInputs.Objects {
			if !in.FromSnapshot {
				continue
			}
			if obj.Group == work.GroupWork && obj.Kind == work.KindWorkload {
				liveDoc, liveExists := findRecordByObjectName(obs.BeforeStore.Workloads, obj.Name)
				if workloadCoreFieldsEqual(in.Exists, in.Doc, liveExists, liveDoc) {
					continue
				}
				kk := KindKey{Tenant: tenantName, Group: obj.Group, Kind: obj.Kind}
				if hasExternalCoreChange(hist, kk, obj, in.ReadRev, obs.RevBefore, obs.Controller, workloadCoreFieldsEqual) {
					staleAtWrite = true
					if in.StoreRevAtRead > in.ReadRev &&
						hasExternalCoreChange(hist, kk, obj, in.ReadRev, in.StoreRevAtRead, obs.Controller, workloadCoreFieldsEqual) {
						staleAtReadAndWrite = true
					}
				}
			} else if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
				liveDoc, liveExists := findRecordByObjectName(obs.BeforeStore.Units, obj.Name)
				if unitWorkloadCoreFieldsEqual(in.Exists, in.Doc, liveExists, liveDoc) {
					continue
				}
				kk := KindKey{Tenant: tenantName, Group: obj.Group, Kind: obj.Kind}
				if hasExternalCoreChange(hist, kk, obj, in.ReadRev, obs.RevBefore, obs.Controller, unitWorkloadCoreFieldsEqual) {
					staleAtWrite = true
					if in.StoreRevAtRead > in.ReadRev &&
						hasExternalCoreChange(hist, kk, obj, in.ReadRev, in.StoreRevAtRead, obs.Controller, unitWorkloadCoreFieldsEqual) {
						staleAtReadAndWrite = true
					}
				}
			}
		}
		for kk, listIn := range obs.InitialInputs.Lists {
			if !listIn.FromSnapshot || kk.Group != work.GroupWork || kk.Kind != work.KindUnit {
				continue
			}
			obsMap := indexRecordsByName(listIn.Items)
			liveMap := indexRecordsByName(obs.BeforeStore.Units)
			for _, name := range unionSortedKeys(obsMap, liveMap) {
				oDoc, oOK := obsMap[name]
				lDoc, lOK := liveMap[name]
				if unitWorkloadCoreFieldsEqual(oOK, oDoc, lOK, lDoc) {
					continue
				}
				uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: name}
				if hasExternalCoreChange(hist, kk, uObj, listIn.ReadRev, obs.RevBefore, obs.Controller, unitWorkloadCoreFieldsEqual) {
					staleAtWrite = true
					if listIn.StoreRevAtRead > listIn.ReadRev &&
						hasExternalCoreChange(hist, kk, uObj, listIn.ReadRev, listIn.StoreRevAtRead, obs.Controller, unitWorkloadCoreFieldsEqual) {
						staleAtReadAndWrite = true
					}
				}
			}
		}

	case RolePlacement:
		for obj, in := range obs.InitialInputs.Objects {
			if !in.FromSnapshot || obj.Group != work.GroupWork || obj.Kind != work.KindUnit {
				continue
			}
			liveDoc, liveExists := findRecordByObjectName(obs.BeforeStore.Units, obj.Name)
			if unitPlacementCoreFieldsEqual(in.Exists, in.Doc, liveExists, liveDoc) {
				continue
			}
			kk := KindKey{Tenant: tenantName, Group: obj.Group, Kind: obj.Kind}
			if hasExternalCoreChange(hist, kk, obj, in.ReadRev, obs.RevBefore, obs.Controller, unitPlacementCoreFieldsEqual) {
				staleAtWrite = true
				if in.StoreRevAtRead > in.ReadRev &&
					hasExternalCoreChange(hist, kk, obj, in.ReadRev, in.StoreRevAtRead, obs.Controller, unitPlacementCoreFieldsEqual) {
					staleAtReadAndWrite = true
				}
			}
		}

	default:
		for obj, in := range obs.InitialInputs.Objects {
			if !in.FromSnapshot {
				continue
			}
			var liveRecords []lkal.Record
			if obj.Group == work.GroupWork && obj.Kind == work.KindWorkload {
				liveRecords = obs.BeforeStore.Workloads
			} else if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
				liveRecords = obs.BeforeStore.Units
			}
			liveDoc, liveExists := findRecordByObjectName(liveRecords, obj.Name)
			if objectContentsEqual(in.Exists, in.Doc, liveExists, liveDoc) {
				continue
			}
			kk := KindKey{Tenant: tenantName, Group: obj.Group, Kind: obj.Kind}
			if hasExternalCoreChange(hist, kk, obj, in.ReadRev, obs.RevBefore, obs.Controller, objectContentsEqual) {
				staleAtWrite = true
				if in.StoreRevAtRead > in.ReadRev &&
					hasExternalCoreChange(hist, kk, obj, in.ReadRev, in.StoreRevAtRead, obs.Controller, objectContentsEqual) {
					staleAtReadAndWrite = true
				}
			}
		}
	}
	return staleAtWrite, staleAtReadAndWrite
}

type recordEqFunc func(aExists bool, aDoc lkal.Record, bExists bool, bDoc lkal.Record) bool

func hasExternalCoreChange(
	hist *StoreHistory,
	kk KindKey,
	obj keyspace.Object,
	afterRev, upToRev store.Rev,
	selfController string,
	eq recordEqFunc,
) bool {
	if hist == nil || upToRev <= afterRev {
		return false
	}
	for _, ev := range hist.Events(kk) {
		if ev.ModRev <= afterRev || ev.ModRev > upToRev {
			continue
		}
		if ev.Object != obj || ev.Writer == selfController {
			continue
		}
		var bDoc, aDoc lkal.Record
		if ev.BeforeDoc != nil {
			bDoc = *ev.BeforeDoc
		}
		if ev.AfterDoc != nil {
			aDoc = *ev.AfterDoc
		}
		if !eq(ev.BeforeDoc != nil, bDoc, ev.AfterDoc != nil, aDoc) {
			return true
		}
	}
	return false
}

type sigCoverageFlags struct {
	realCAS             bool
	selfConflict        bool
	staleFirstRead      bool
	staleAtReadAndWrite bool
	depth2StaleCAS      bool
	retrySuccess        bool
	rawRetrySuccess     bool
	requeue             bool
	requeueRecovered    bool
}

// CoverageCounterResult captures the evaluated result of one ActiveCoverageCounters entry.
type CoverageCounterResult struct {
	Spec     CoverageCounterSpec
	Observed int
	Active   bool
	Passed   bool
}

// ControllerTailStats summarizes per-run max, p95, and p99 counts for one controller (ADR 0065 D7).
type ControllerTailStats struct {
	Runs             int
	SuccessWritesMax int
	SuccessWritesP95 int
	SuccessWritesP99 int
	SuccessWritesSum int
	ConflictsMax     int
	ConflictsP95     int
	ConflictsP99     int
	RealCASSum       int
	SelfSum          int
	EnvSum           int
	InjectedSum      int
	NonBodyTxnSum    int
}

// CoverageReport is the immutable evaluated snapshot of a CoverageAggregator.
type CoverageReport struct {
	RawRuns                 int
	DistinctRuns            int
	RawRealCASRuns          int
	DistinctRealCASRuns     int
	DistinctStaleAtReadRuns int
	DistinctRawRetryRuns    int
	GeneratedPlansByFamily  map[PerturbationFamily]int
	FiredPlansByFamily      map[PerturbationFamily]int
	FiredRunsByFamily       map[PerturbationFamily]int
	Requeues                RequeueBreakdown
	NonGatedEnv             int
	NonGatedInjected        int
	NonGatedNonBodyTxn      int
	LiveListReReads         int
	LiveNodeListReReads     int
	Counters                []CoverageCounterResult
	FailedCounters          []CoverageCounterID
	PerController           map[string]ControllerTailStats
	ScopeLimitSeedCount     int
}

// Passed reports whether every active counter met its threshold.
func (r CoverageReport) Passed() bool { return len(r.FailedCounters) == 0 }

// Counter returns the CoverageCounterResult for id.
func (r CoverageReport) Counter(id CoverageCounterID) (CoverageCounterResult, bool) {
	for _, c := range r.Counters {
		if c.Spec.ID == id {
			return c, true
		}
	}
	return CoverageCounterResult{}, false
}

// Format renders the full ADR 0065 D7 report unconditionally (pass or fail).
func (r CoverageReport) Format() string {
	var b strings.Builder
	distinctFrac := 0.0
	if r.DistinctRuns > 0 {
		distinctFrac = float64(r.DistinctRealCASRuns) / float64(r.DistinctRuns)
	}
	rawFrac := 0.0
	if r.RawRuns > 0 {
		rawFrac = float64(r.RawRealCASRuns) / float64(r.RawRuns)
	}
	status := "PASS"
	if !r.Passed() {
		status = fmt.Sprintf("FAIL (%v)", r.FailedCounters)
	}
	fmt.Fprintf(&b, "ADR 0065 sometimes-coverage gate: %s\n", status)
	fmt.Fprintf(&b, "  runs: raw=%d distinct_untimed_5tuple=%d\n", r.RawRuns, r.DistinctRuns)
	fmt.Fprintf(&b, "  real_cas_fraction (informational, no pass/fail band): distinct=%d/%d (%.3f) raw=%d/%d (%.3f)\n",
		r.DistinctRealCASRuns, r.DistinctRuns, distinctFrac,
		r.RawRealCASRuns, r.RawRuns, rawFrac)
	fmt.Fprintf(&b, "  diagnostics: stale_at_read_and_write_distinct=%d raw_retry_success_distinct=%d live_rereads(list=%d nodes=%d) non_gated(env=%d injected=%d non_body_txn=%d)\n",
		r.DistinctStaleAtReadRuns, r.DistinctRawRetryRuns,
		r.LiveListReReads, r.LiveNodeListReReads,
		r.NonGatedEnv, r.NonGatedInjected, r.NonGatedNonBodyTxn)
	fmt.Fprintf(&b, "  (r1) requeue breakdown: budget_exhausted=%d (with_real_cas=%d with_injected=%d) other=%d (k502=%d read=%d other=%d)\n",
		r.Requeues.BudgetExhaustedRealOrInjected,
		r.Requeues.BudgetExhaustedWithRealCAS,
		r.Requeues.BudgetExhaustedWithInjected,
		r.Requeues.TotalOther(),
		r.Requeues.OtherK502,
		r.Requeues.OtherRead,
		r.Requeues.Other)
	fmt.Fprintf(&b, "  counters:\n")
	for _, c := range r.Counters {
		tag := "PASS"
		if !c.Active {
			tag = "EXCLUDED(empty-family)"
		} else if !c.Passed {
			tag = "FAIL"
		}
		fmt.Fprintf(&b, "    (%-14s) %4d / %-4d  [%s]  %s\n", c.Spec.ID, c.Observed, c.Spec.MinDistinctRuns, tag, c.Spec.Label)
	}
	fmt.Fprintf(&b, "  perturbation families:\n")
	for _, fam := range []PerturbationFamily{PerturbationIntermediate, PerturbationUnobserved} {
		fmt.Fprintf(&b, "    %-14s generated=%d fired_plans=%d fired_runs=%d\n",
			fam.String(), r.GeneratedPlansByFamily[fam], r.FiredPlansByFamily[fam], r.FiredRunsByFamily[fam])
	}
	if len(r.PerController) > 0 {
		fmt.Fprintf(&b, "  per-controller writes & conflicts per run:\n")
		names := make([]string, 0, len(r.PerController))
		for n := range r.PerController {
			names = append(names, n)
		}
		slices.Sort(names)
		for _, n := range names {
			t := r.PerController[n]
			fmt.Fprintf(&b, "    %-16s runs=%d writes(sum=%d p95=%d p99=%d max=%d) conflicts(p95=%d p99=%d max=%d real_cas=%d self=%d env=%d injected=%d non_body=%d)\n",
				n, t.Runs,
				t.SuccessWritesSum, t.SuccessWritesP95, t.SuccessWritesP99, t.SuccessWritesMax,
				t.ConflictsP95, t.ConflictsP99, t.ConflictsMax,
				t.RealCASSum, t.SelfSum, t.EnvSum, t.InjectedSum, t.NonBodyTxnSum)
		}
	}
	seedN := r.ScopeLimitSeedCount
	if seedN <= 0 {
		seedN = r.RawRuns
	}
	fmt.Fprintf(&b, "  scope_limit: %s\n", FormatScopeLimitStatement(seedN))
	return b.String()
}

// CoverageAggregator deduplicates evaluated runs by untimed 5-tuple signature (ADR 0065 D2).
type CoverageAggregator struct {
	rawRuns             int
	rawRealCASRuns      int
	bySig               map[string]*sigCoverageFlags
	genPlans            map[PerturbationFamily]map[string]struct{}
	firedPlans          map[PerturbationFamily]map[string]int
	firedRuns           map[PerturbationFamily]int
	requeues            RequeueBreakdown
	nonGatedEnv         int
	nonGatedInj         int
	nonGatedNonBod      int
	liveListReReads     int
	liveNodeListReReads int
	ctrlWrites          map[string][]int
	ctrlConflicts       map[string][]int
	ctrlSums            map[string]ControllerWriteCounts
	scopeLimitN         int
}

// NewCoverageAggregator constructs an empty CoverageAggregator.
func NewCoverageAggregator() *CoverageAggregator {
	return &CoverageAggregator{
		bySig:         make(map[string]*sigCoverageFlags),
		genPlans:      make(map[PerturbationFamily]map[string]struct{}),
		firedPlans:    make(map[PerturbationFamily]map[string]int),
		firedRuns:     make(map[PerturbationFamily]int),
		ctrlWrites:    make(map[string][]int),
		ctrlConflicts: make(map[string][]int),
		ctrlSums:      make(map[string]ControllerWriteCounts),
	}
}

// SetScopeLimitSeedCount records the N printed in the ADR 0064 D7 scope-limit sentence.
func (a *CoverageAggregator) SetScopeLimitSeedCount(n int) { a.scopeLimitN = n }

// RegisterPlans registers generated ADR 0063 plans so (e) knows which families are non-empty.
func (a *CoverageAggregator) RegisterPlans(plans []PerturbationPlan) {
	for _, p := range plans {
		if p.Family == PerturbationNone {
			continue
		}
		if a.genPlans[p.Family] == nil {
			a.genPlans[p.Family] = make(map[string]struct{})
		}
		a.genPlans[p.Family][p.Name] = struct{}{}
	}
}

// AddRun records one finished run's RunCoverageRecord into the signature-deduplicated aggregator.
func (a *CoverageAggregator) AddRun(rec RunCoverageRecord) {
	a.rawRuns++
	if rec.HasRealCAS {
		a.rawRealCASRuns++
	}
	f, ok := a.bySig[rec.Signature]
	if !ok {
		f = &sigCoverageFlags{}
		a.bySig[rec.Signature] = f
	}
	f.realCAS = f.realCAS || rec.HasRealCAS
	f.selfConflict = f.selfConflict || rec.HasSelfConflict
	f.staleFirstRead = f.staleFirstRead || rec.HasStaleFirstRead
	f.staleAtReadAndWrite = f.staleAtReadAndWrite || rec.HasStaleAtReadAndWrite
	f.depth2StaleCAS = f.depth2StaleCAS || rec.HasDepth2StaleCAS
	f.retrySuccess = f.retrySuccess || rec.HasRetrySuccess
	f.rawRetrySuccess = f.rawRetrySuccess || rec.HasRawRetrySuccess
	f.requeue = f.requeue || rec.HasRequeue
	f.requeueRecovered = f.requeueRecovered || rec.HasRequeueRecovered

	a.requeues.Add(rec.Requeues)
	a.nonGatedEnv += rec.NonGatedEnv
	a.nonGatedInj += rec.NonGatedInjected
	a.nonGatedNonBod += rec.NonGatedNonBodyTxn
	a.liveListReReads += rec.LiveListReReads
	a.liveNodeListReReads += rec.LiveNodeListReReads

	if rec.Perturbation.Family != PerturbationNone && rec.Perturbation.Triggered {
		if a.firedPlans[rec.Perturbation.Family] == nil {
			a.firedPlans[rec.Perturbation.Family] = make(map[string]int)
		}
		a.firedPlans[rec.Perturbation.Family][rec.Perturbation.PlanName]++
		a.firedRuns[rec.Perturbation.Family]++
	}
	for ctrl, cc := range rec.PerController {
		a.ctrlWrites[ctrl] = append(a.ctrlWrites[ctrl], cc.SuccessWrites)
		a.ctrlConflicts[ctrl] = append(a.ctrlConflicts[ctrl], cc.TotalConflicts())
		s := a.ctrlSums[ctrl]
		s.SuccessWrites += cc.SuccessWrites
		s.RealCAS += cc.RealCAS
		s.Self += cc.Self
		s.Env += cc.Env
		s.Injected += cc.Injected
		s.NonBodyTxn += cc.NonBodyTxn
		a.ctrlSums[ctrl] = s
	}
}

// Report evaluates every entry in ActiveCoverageCounters and returns the complete CoverageReport.
func (a *CoverageAggregator) Report() CoverageReport {
	var (
		nRealCAS, nSelf, nStale, nStaleAtRead, nDepth2, nRetry, nRawRetry, nReq, nReqRec int
	)
	for _, f := range a.bySig {
		if f.realCAS {
			nRealCAS++
		}
		if f.selfConflict {
			nSelf++
		}
		if f.staleFirstRead {
			nStale++
		}
		if f.staleAtReadAndWrite {
			nStaleAtRead++
		}
		if f.depth2StaleCAS {
			nDepth2++
		}
		if f.retrySuccess {
			nRetry++
		}
		if f.rawRetrySuccess {
			nRawRetry++
		}
		if f.requeue {
			nReq++
		}
		if f.requeueRecovered {
			nReqRec++
		}
	}

	genCounts := map[PerturbationFamily]int{
		PerturbationIntermediate: len(a.genPlans[PerturbationIntermediate]),
		PerturbationUnobserved:   len(a.genPlans[PerturbationUnobserved]),
	}
	firedPlanCounts := map[PerturbationFamily]int{
		PerturbationIntermediate: len(a.firedPlans[PerturbationIntermediate]),
		PerturbationUnobserved:   len(a.firedPlans[PerturbationUnobserved]),
	}
	firedRunCounts := map[PerturbationFamily]int{
		PerturbationIntermediate: a.firedRuns[PerturbationIntermediate],
		PerturbationUnobserved:   a.firedRuns[PerturbationUnobserved],
	}

	counters := make([]CoverageCounterResult, 0, len(ActiveCoverageCounters))
	var failed []CoverageCounterID
	for _, spec := range ActiveCoverageCounters {
		active := true
		var obs int
		switch spec.ID {
		case CounterRealCAS:
			obs = nRealCAS
		case CounterSelfConflict:
			obs = nSelf
		case CounterStaleFirstRead:
			obs = nStale
		case CounterDepth2StaleCAS:
			obs = nDepth2
		case CounterRetrySuccess:
			obs = nRetry
		case CounterRequeue:
			obs = nReq
		case CounterRequeueRecovered:
			obs = nReqRec
		case CounterPerturbIntermediate:
			active = genCounts[PerturbationIntermediate] > 0
			obs = firedPlanCounts[PerturbationIntermediate]
		case CounterPerturbUnobserved:
			active = genCounts[PerturbationUnobserved] > 0
			obs = firedPlanCounts[PerturbationUnobserved]
		}
		passed := !active || obs >= spec.MinDistinctRuns
		if !passed {
			failed = append(failed, spec.ID)
		}
		counters = append(counters, CoverageCounterResult{
			Spec:     spec,
			Observed: obs,
			Active:   active,
			Passed:   passed,
		})
	}

	tails := make(map[string]ControllerTailStats, len(a.ctrlWrites))
	for ctrl, ws := range a.ctrlWrites {
		wSorted := slices.Clone(ws)
		slices.Sort(wSorted)
		cSorted := slices.Clone(a.ctrlConflicts[ctrl])
		slices.Sort(cSorted)
		sum := a.ctrlSums[ctrl]
		tails[ctrl] = ControllerTailStats{
			Runs:             len(wSorted),
			SuccessWritesMax: wSorted[len(wSorted)-1],
			SuccessWritesP95: percentileSorted(wSorted, 95),
			SuccessWritesP99: percentileSorted(wSorted, 99),
			SuccessWritesSum: sum.SuccessWrites,
			ConflictsMax:     cSorted[len(cSorted)-1],
			ConflictsP95:     percentileSorted(cSorted, 95),
			ConflictsP99:     percentileSorted(cSorted, 99),
			RealCASSum:       sum.RealCAS,
			SelfSum:          sum.Self,
			EnvSum:           sum.Env,
			InjectedSum:      sum.Injected,
			NonBodyTxnSum:    sum.NonBodyTxn,
		}
	}

	return CoverageReport{
		RawRuns:                 a.rawRuns,
		DistinctRuns:            len(a.bySig),
		RawRealCASRuns:          a.rawRealCASRuns,
		DistinctRealCASRuns:     nRealCAS,
		DistinctStaleAtReadRuns: nStaleAtRead,
		DistinctRawRetryRuns:    nRawRetry,
		GeneratedPlansByFamily:  genCounts,
		FiredPlansByFamily:      firedPlanCounts,
		FiredRunsByFamily:       firedRunCounts,
		Requeues:                a.requeues,
		NonGatedEnv:             a.nonGatedEnv,
		NonGatedInjected:        a.nonGatedInj,
		NonGatedNonBodyTxn:      a.nonGatedNonBod,
		LiveListReReads:         a.liveListReReads,
		LiveNodeListReReads:     a.liveNodeListReReads,
		Counters:                counters,
		FailedCounters:          failed,
		PerController:           tails,
		ScopeLimitSeedCount:     a.scopeLimitN,
	}
}

// BudgetReplayInfo records the single 10x diagnostic replay run performed on OutcomeBudget (ADR 0064 D7).
type BudgetReplayInfo struct {
	Replayed            bool
	ReplayBudget        int
	ReplayOutcome       ConvergenceOutcome
	ReplayEvents        uint64
	WriteCycleCandidate bool
}

// EvalOptions controls ADR 0064 / 0065 / 0066 / 0074 evaluation inside RunEvaluatedControllerSim.
type EvalOptions struct {
	Scenario              string
	Budget                int
	ReplayOnBudget        bool
	CheckJitterFreeBounds bool
	ScriptBounds          map[keyspace.Object]ObjectOpBound
	ValidateFrozenDesired func(desired DesiredClusterState) error
	AllowScopeViolations  bool
}

// EvaluatedRun bundles the simulation output and ADR 0064/0065/0066/0074 evaluations for one run.
type EvaluatedRun struct {
	Scenario        string
	PlanName        string
	Seed            uint64
	Outcome         ConvergenceOutcome
	PredicateReason string
	Budget          int
	Replay          BudgetReplayInfo
	Desired         DesiredClusterState
	Sim             *ControllerSimResult
	RankReport      RankMonitorReport
	RunCoverage     RunCoverageRecord
	ScopeViolations int64
	BoundViolations []BoundViolation
	Err             error
}

// RunEvaluatedControllerSim runs cfg with live ADR 0066 rank monitoring, ADR 0065 per-run
// coverage tracking, ADR 0064 convergence evaluation (including 10x replay on BUDGET without
// ever turning BUDGET into a pass), and optional ADR 0074 jitter-free bound checking.
func RunEvaluatedControllerSim(cfg ControllerSimConfig, opts EvalOptions) (*EvaluatedRun, error) {
	if cfg.Tenant == "" {
		cfg.Tenant = "alpha"
	}
	baseCfg := cfg
	if opts.Budget > 0 {
		cfg.MaxRecoveryEvents = opts.Budget
	}
	budget := cfg.MaxRecoveryEvents
	if budget <= 0 {
		budget = DefaultMaxRecoveryEvents
	}

	planName := "none"
	if cfg.Plan != nil && cfg.Plan.Name != "" {
		planName = cfg.Plan.Name
	}

	rankMon := NewRankMonitor(cfg.Tenant)
	covRec := newRunCoverageRecord(cfg.Tenant)
	var (
		desired       DesiredClusterState
		hasDesired    bool
		desiredErr    error
		origOnWrite   = cfg.OnWrite
		origOnStep    = cfg.OnStep
		origOnQuiesce = cfg.OnQuiescence
	)
	cfg.evalOnWriteOnly = origOnWrite == nil && !cfg.CaptureStoreSnapshots && !cfg.RetainWriteObservations

	cfg.OnQuiescence = func(h *ControllerHarness) {
		snap, serr := h.LiveClusterSnapshot()
		if serr != nil {
			desiredErr = serr
		} else {
			rankMon.OnQuiescence(snap)
			desired, desiredErr = ExtractDesiredClusterState(cfg.Tenant, snap)
			hasDesired = desiredErr == nil
		}
		if origOnQuiesce != nil {
			origOnQuiesce(h)
		}
	}
	cfg.OnWrite = func(h *ControllerHarness, obs WriteObservation) {
		rankMon.ObserveWrite(h.History(), obs)
		covRec.ObserveWrite(h.History(), obs)
		if origOnWrite != nil {
			origOnWrite(h, obs)
		}
	}
	cfg.OnStep = func(h *ControllerHarness, obs StepObservation) {
		covRec.ObserveStep(obs)
		if origOnStep != nil {
			origOnStep(h, obs)
		}
	}

	simRes, err := RunControllerSim(cfg)
	if err != nil {
		return nil, err
	}
	if desiredErr != nil {
		return nil, desiredErr
	}
	if !hasDesired {
		desired, desiredErr = ExtractDesiredClusterState(cfg.Tenant, simRes.FinalStore)
		if desiredErr != nil {
			return nil, desiredErr
		}
	}

	covRec.Signature = simRes.UntimedSignature
	covRec.Perturbation = simRes.Perturbation
	covRec.LiveListReReads = simRes.LiveListReReads
	covRec.LiveNodeListReReads = simRes.LiveNodeListReReads
	rankReport := rankMon.Report()

	ev := &EvaluatedRun{
		Scenario:        opts.Scenario,
		PlanName:        planName,
		Seed:            cfg.Seed,
		Budget:          budget,
		Desired:         desired,
		Sim:             simRes,
		RankReport:      rankReport,
		RunCoverage:     covRec,
		ScopeViolations: simRes.ScopeViolations,
	}

	var errs []error
	if opts.ValidateFrozenDesired != nil {
		if verr := opts.ValidateFrozenDesired(desired); verr != nil {
			errs = append(errs, fmt.Errorf("frozen desired state mismatch: %w", verr))
		}
	}
	if !opts.AllowScopeViolations && simRes.ScopeViolations != 0 {
		errs = append(errs, fmt.Errorf("scopeViolations = %d, want 0", simRes.ScopeViolations))
	}
	for _, rv := range rankReport.Violations {
		errs = append(errs, rv)
	}
	if opts.CheckJitterFreeBounds && cfg.JitterFree {
		bounds := opts.ScriptBounds
		if bounds == nil {
			bounds = ComputeScriptBounds(cfg.AdminWrites)
		}
		var activePlan *PerturbationPlan
		if simRes.Perturbation.Triggered {
			activePlan = cfg.Plan
		}
		effective := EffectiveJitterFreeBounds(bounds, cfg.AdminWrites, cfg.Controllers, cfg.Tenant, activePlan)
		viols := CheckJitterFreeBounds(effective, simRes.ObservedBounds)
		ev.BoundViolations = viols
		for _, bv := range viols {
			errs = append(errs, bv)
		}
	}

	switch {
	case simRes.HitRecoveryBudget || simRes.HitTotalStepCap:
		ev.Outcome = OutcomeBudget
		ev.PredicateReason = fmt.Sprintf("exhausted recovery budget (%d/%d events, stepCap=%v)",
			simRes.RecoveryCtrlEvents, budget, simRes.HitTotalStepCap)
		if opts.ReplayOnBudget && opts.Budget > 0 {
			replayBudget := opts.Budget * BudgetReplayMultiplier
			replayCfg := baseCfg
			replayCfg.MaxRecoveryEvents = replayBudget
			if replayCfg.MaxTotalSteps <= 0 || replayCfg.MaxTotalSteps < replayBudget*4 {
				replayCfg.MaxTotalSteps = max(DefaultMaxTotalSteps, replayBudget*4)
			}
			replayEv, rerr := RunEvaluatedControllerSim(replayCfg, EvalOptions{
				Scenario:             opts.Scenario + ":replay10x",
				Budget:               replayBudget,
				ReplayOnBudget:       false,
				AllowScopeViolations: opts.AllowScopeViolations,
			})
			ev.Replay = BudgetReplayInfo{
				Replayed:     true,
				ReplayBudget: replayBudget,
			}
			if rerr == nil && replayEv != nil {
				ev.Replay.ReplayOutcome = replayEv.Outcome
				ev.Replay.ReplayEvents = replayEv.Sim.RecoveryCtrlEvents
				ev.Replay.WriteCycleCandidate = replayEv.Outcome != OutcomeConverged
			} else {
				ev.Replay.ReplayOutcome = OutcomeBudget
				ev.Replay.WriteCycleCandidate = true
			}
			if ev.Replay.WriteCycleCandidate {
				errs = append(errs, fmt.Errorf("BUDGET (%s): 10x replay (%d events) did not converge (%s, used=%d) — write-cycle candidate",
					ev.PredicateReason, replayBudget, ev.Replay.ReplayOutcome, ev.Replay.ReplayEvents))
			} else {
				errs = append(errs, fmt.Errorf("BUDGET (%s): 10x replay (%d events) converged at %d events — budget/R finding (failing run)",
					ev.PredicateReason, replayBudget, ev.Replay.ReplayEvents))
			}
		} else {
			errs = append(errs, fmt.Errorf("BUDGET: %s", ev.PredicateReason))
		}

	default:
		matched, reason, perr := EvaluateConvergencePredicate(desired, simRes.FinalStore)
		if perr != nil {
			return nil, perr
		}
		if matched && simRes.Quiescent {
			ev.Outcome = OutcomeConverged
		} else {
			ev.Outcome = OutcomeStall
			if !simRes.Quiescent {
				reason = fmt.Sprintf("controllers not idle (reason=%s)", reason)
			}
			ev.PredicateReason = reason
			errs = append(errs, fmt.Errorf("STALL: %s", reason))
		}
	}

	if len(errs) > 0 {
		ev.Err = errors.Join(errs...)
	}
	return ev, nil
}

func percentileSorted(sorted []int, p int) int {
	if len(sorted) == 0 {
		return 0
	}
	idx := (p*len(sorted)+99)/100 - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func nodeCandidatesFromRecords(recs []liveness.Record, health []nodehealth.Record) []work.NodeCandidate {
	var byNode map[string]*nodehealth.Record
	if len(health) > 0 {
		byNode = make(map[string]*nodehealth.Record, len(health))
		for i := range health {
			byNode[health[i].Node] = &health[i]
		}
	}
	out := make([]work.NodeCandidate, len(recs))
	for i, r := range recs {
		out[i] = work.NodeCandidateFromRecords(r, byNode[r.Node])
	}
	return out
}

func decodeUnitRecords(docs []lkal.Record) ([]controller.UnitItem, error) {
	out := make([]controller.UnitItem, 0, len(docs))
	for _, doc := range docs {
		u, err := controller.DecodeUnitItem(doc)
		if err != nil {
			return nil, fmt.Errorf("decode unit: %w", err)
		}
		out = append(out, u)
	}
	return out, nil
}

func recordMetaName(rec lkal.Record) string {
	for _, f := range rec.Fields {
		if f.Key != "meta" {
			continue
		}
		meta, ok := f.Value.(lkal.Record)
		if !ok {
			return ""
		}
		for _, mf := range meta.Fields {
			if mf.Key == "name" {
				if s, ok := mf.Value.(lkal.String); ok {
					return string(s)
				}
			}
		}
	}
	return ""
}

func findRecordByObjectName(docs []lkal.Record, name string) (lkal.Record, bool) {
	for _, doc := range docs {
		if recordMetaName(doc) == name {
			return doc, true
		}
	}
	return lkal.Record{}, false
}

func findWorkloadItem(docs []lkal.Record, name string) (controller.WorkloadItem, bool) {
	doc, ok := findRecordByObjectName(docs, name)
	if !ok {
		return controller.WorkloadItem{}, false
	}
	item, err := controller.DecodeWorkloadItem(doc)
	if err != nil {
		return controller.WorkloadItem{}, false
	}
	return item, true
}

func indexRecordsByName(docs []lkal.Record) map[string]lkal.Record {
	m := make(map[string]lkal.Record, len(docs))
	for _, doc := range docs {
		if n := recordMetaName(doc); n != "" {
			m[n] = doc
		}
	}
	return m
}

func unionSortedKeys(a, b map[string]lkal.Record) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	for k := range a {
		seen[k] = struct{}{}
	}
	for k := range b {
		seen[k] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func workloadExternalInputsEqual(aExists bool, aDoc lkal.Record, bExists bool, bDoc lkal.Record) bool {
	if aExists != bExists {
		return false
	}
	if !aExists {
		return true
	}
	a, errA := controller.DecodeWorkloadItem(aDoc)
	b, errB := controller.DecodeWorkloadItem(bDoc)
	if errA != nil || errB != nil {
		return false
	}
	return a.Name == b.Name && a.UID == b.UID && a.Generation == b.Generation && controller.WorkloadSpecsEqual(a.Spec, b.Spec)
}

func workloadCoreFieldsEqual(aExists bool, aDoc lkal.Record, bExists bool, bDoc lkal.Record) bool {
	if aExists != bExists {
		return false
	}
	if !aExists {
		return true
	}
	a, errA := controller.DecodeWorkloadItem(aDoc)
	b, errB := controller.DecodeWorkloadItem(bDoc)
	if errA != nil || errB != nil {
		return objectContentsEqual(aExists, aDoc, bExists, bDoc)
	}
	if a.Name != b.Name || a.UID != b.UID || a.Generation != b.Generation || !controller.WorkloadSpecsEqual(a.Spec, b.Spec) {
		return false
	}
	if a.HasStatus != b.HasStatus {
		return false
	}
	if !a.HasStatus {
		return true
	}
	if a.Status.ObservedGeneration != b.Status.ObservedGeneration ||
		a.Status.DesiredUnits != b.Status.DesiredUnits ||
		a.Status.CurrentUnits != b.Status.CurrentUnits ||
		a.Status.ReadyUnits != b.Status.ReadyUnits {
		return false
	}
	for _, cname := range []string{work.ConditionReady, work.ConditionProgressing, controller.ConditionUnitsReconciled} {
		ac, aok := a.Status.Conditions[cname]
		bc, bok := b.Status.Conditions[cname]
		if aok != bok || ac.State != bc.State || ac.Reason != bc.Reason {
			return false
		}
	}
	return true
}

func unitWorkloadCoreFieldsEqual(aExists bool, aDoc lkal.Record, bExists bool, bDoc lkal.Record) bool {
	if aExists != bExists {
		return false
	}
	if !aExists {
		return true
	}
	a, errA := controller.DecodeUnitItem(aDoc)
	b, errB := controller.DecodeUnitItem(bDoc)
	if errA != nil || errB != nil {
		return objectContentsEqual(aExists, aDoc, bExists, bDoc)
	}
	if a.Name != b.Name || !slices.Equal(a.Spec.Owner, b.Spec.Owner) || a.Spec.OwnerUID != b.Spec.OwnerUID || a.Status.Phase != b.Status.Phase {
		return false
	}
	return controller.WorkloadSpecsEqual(
		work.WorkloadSpec{Template: a.Spec.UnitTemplate(), Refs: a.Spec.Refs},
		work.WorkloadSpec{Template: b.Spec.UnitTemplate(), Refs: b.Spec.Refs},
	)
}

func unitPlacementCoreFieldsEqual(aExists bool, aDoc lkal.Record, bExists bool, bDoc lkal.Record) bool {
	if aExists != bExists {
		return false
	}
	if !aExists {
		return true
	}
	a, errA := controller.DecodeUnitItem(aDoc)
	b, errB := controller.DecodeUnitItem(bDoc)
	if errA != nil || errB != nil {
		return objectContentsEqual(aExists, aDoc, bExists, bDoc)
	}
	if a.Name != b.Name || !placementPtrEqual(a.Spec.Placement, b.Spec.Placement) {
		return false
	}
	for _, cname := range []string{work.ConditionScheduled, work.ConditionEvicted} {
		ac, aok := a.Status.Conditions[cname]
		bc, bok := b.Status.Conditions[cname]
		if aok != bok || ac.State != bc.State || ac.Reason != bc.Reason {
			return false
		}
	}
	return true
}

func placementPtrEqual(a, b *work.Placement) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Node == b.Node && a.Epoch == b.Epoch
}

func cloneClusterStoreSnapshot(s ClusterStoreSnapshot) ClusterStoreSnapshot {
	return ClusterStoreSnapshot{
		Rev:        s.Rev,
		Workloads:  cloneRecordSlice(s.Workloads),
		Units:      cloneRecordSlice(s.Units),
		Nodes:      slices.Clone(s.Nodes),
		NodeHealth: cloneNodeHealthRecords(s.NodeHealth),
		NodeRev:    s.NodeRev,
	}
}
