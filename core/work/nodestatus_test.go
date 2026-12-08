package work_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

const (
	testNodeStatusUID    = "11111111-2222-4333-8444-555555555555"
	testNodeStatusUIDAlt = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	testNodeStatusNow    = "2026-06-01T12:00:00Z"
	testNodeStatusPrior  = "2026-06-01T11:55:00Z"
)

func buildStoredUnitDoc(t *testing.T, uid string, gen int64, placement *work.Placement, containers map[string]work.ContainerSpec, status *lkal.Record) lkal.Record {
	t.Helper()
	if containers == nil {
		containers = map[string]work.ContainerSpec{
			"app": {Order: 10, Image: "oci.local/app:v1"},
		}
	}
	specRec, err := work.EncodeUnitSpec(work.UnitSpec{
		Containers: containers,
		Placement:  placement,
	})
	if err != nil {
		t.Fatalf("EncodeUnitSpec: %v", err)
	}
	fields := []lkal.Field{
		{
			Key: "meta",
			Value: lkal.Record{Fields: []lkal.Field{
				{Key: "group", Value: lkal.String(work.GroupWork)},
				{Key: "kind", Value: lkal.String(work.KindUnit)},
				{Key: "name", Value: lkal.String("web-0")},
				{Key: "uid", Value: lkal.String(uid)},
				{Key: "generation", Value: lkal.Int(gen)},
			}},
		},
		{Key: "spec", Value: specRec},
	}
	if status != nil {
		fields = append(fields, lkal.Field{Key: "status", Value: *status})
	}
	doc := lkal.Record{Fields: fields}
	if err := envelope.CheckStored(doc); err != nil {
		t.Fatalf("envelope.CheckStored: %v", err)
	}
	return doc
}

func findRecField(rec lkal.Record, key string) (lkal.Value, bool) {
	for _, f := range rec.Fields {
		if f.Key == key {
			return f.Value, true
		}
	}
	return nil, false
}

func validateAppliedUnitPatch(t *testing.T, stored lkal.Record, rev int64, ops []patch.Op, now string) lkal.Record {
	t.Helper()
	raw, err := patch.Encode(ops)
	if err != nil {
		t.Fatalf("patch.Encode: %v", err)
	}
	decoded, err := patch.Decode(raw)
	if err != nil {
		t.Fatalf("patch.Decode: %v", err)
	}
	if len(decoded) != len(ops) {
		t.Fatalf("decoded ops len = %d, want %d", len(decoded), len(ops))
	}
	if _, err := patch.ApplyEntrance(patch.EntranceStatus, stored, rev, ops); err != nil {
		t.Fatalf("patch.ApplyEntrance(EntranceStatus): %v", err)
	}
	next, err := patch.PatchStatus(stored, rev, ops, now)
	if err != nil {
		t.Fatalf("patch.PatchStatus: %v", err)
	}
	if err := envelope.CheckStored(next); err != nil {
		t.Fatalf("envelope.CheckStored(next): %v", err)
	}

	specVal, ok := findRecField(next, "spec")
	if !ok {
		t.Fatal("patched unit missing spec")
	}
	statusVal, ok := findRecField(next, "status")
	if !ok {
		t.Fatal("patched unit missing status")
	}
	statusRec := statusVal.(lkal.Record)
	if _, err := work.DecodeUnitStatus(statusRec); err != nil {
		t.Fatalf("DecodeUnitStatus: %v", err)
	}

	// Validate kind-specific status fields against embedded work.UnitSchema() alongside completed spec.
	kindStatusFields := make([]lkal.Field, 0, len(statusRec.Fields))
	for _, f := range statusRec.Fields {
		if f.Key == "observedGeneration" || f.Key == "condition" {
			continue
		}
		kindStatusFields = append(kindStatusFields, f)
	}
	wrapper := lkal.Record{Fields: []lkal.Field{
		{Key: "spec", Value: specVal},
		{Key: "status", Value: lkal.Record{Fields: kindStatusFields}},
	}}
	completed, err := work.UnitSchema().Schema().Complete(wrapper)
	if err != nil {
		t.Fatalf("UnitSchema.Complete: %v", err)
	}
	if err := work.UnitSchema().Schema().ValidateValue(completed); err != nil {
		t.Fatalf("UnitSchema.ValidateValue: %v", err)
	}
	return next
}

func assertFourOpTestPrefix(t *testing.T, ops []patch.Op, rev int64, fence work.NodePlacementFence) {
	t.Helper()
	if len(ops) < 5 {
		t.Fatalf("expected >= 5 ops (4 OpTest + >= 1 mutation), got %d: %+v", len(ops), ops)
	}
	want := []patch.Op{
		{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(rev)},
		{Kind: patch.OpTest, Path: "meta/uid", Value: lkal.String(fence.UnitUID)},
		{Kind: patch.OpTest, Path: "spec/placement/node", Value: lkal.String(fence.Node)},
		{Kind: patch.OpTest, Path: "spec/placement/epoch", Value: lkal.Int(fence.PlacementEpoch)},
	}
	for i, w := range want {
		got := ops[i]
		if got.Kind != w.Kind || got.Path != w.Path || !lkal.Equal(got.Value, w.Value) {
			t.Fatalf("ops[%d] = %+v, want %+v", i, got, w)
		}
	}
	owned := work.NodeStatusOwnedPaths()
	for i := 4; i < len(ops); i++ {
		if ops[i].Kind == patch.OpTest {
			t.Fatalf("unexpected OpTest after prefix at ops[%d]: %+v", i, ops[i])
		}
		if !slices.Contains(owned, ops[i].Path) {
			t.Fatalf("mutation ops[%d] path %q outside node-owned paths %v", i, ops[i].Path, owned)
		}
	}
}

func TestNodeStatusOwnedPathsAndDisjointFromPlacement(t *testing.T) {
	got := work.NodeStatusOwnedPaths()
	want := []string{
		"status/observedGeneration",
		"status/phase",
		"status/assignedNode",
		"status/restartCount",
		"status/lastExitCode",
		"status/containers",
		"status/condition/Ready",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("NodeStatusOwnedPaths() = %v, want %v", got, want)
	}
	// Mutating returned slice must not mutate canonical paths.
	got[0] = "status/condition/Scheduled"
	if again := work.NodeStatusOwnedPaths(); !slices.Equal(again, want) {
		t.Fatalf("NodeStatusOwnedPaths() mutated: %v", again)
	}
	for _, p := range want {
		if p == "status/condition/Scheduled" || p == "status/condition/Evicted" {
			t.Fatalf("node-owned path collides with unit-placement condition: %q", p)
		}
	}
}

func TestNodeStatusPlanAllSevenPathsAndPreservesPlacementConditions(t *testing.T) {
	fence := work.NodePlacementFence{
		UnitUID:           testNodeStatusUID,
		Node:              "node-a",
		PlacementEpoch:    2,
		RunSpecGeneration: 3,
	}
	placementStatus := lkal.Record{Fields: []lkal.Field{
		{
			Key: "condition",
			Value: lkal.Record{Fields: []lkal.Field{
				{
					Key: work.ConditionScheduled,
					Value: lkal.Record{Fields: []lkal.Field{
						{Key: "state", Value: lkal.Enum("true")},
						{Key: "reason", Value: lkal.String("Placed")},
						{Key: "since", Value: lkal.String(testNodeStatusPrior)},
					}},
				},
				{
					Key: work.ConditionEvicted,
					Value: lkal.Record{Fields: []lkal.Field{
						{Key: "state", Value: lkal.Enum("false")},
						{Key: "reason", Value: lkal.String("Healthy")},
						{Key: "since", Value: lkal.String(testNodeStatusPrior)},
					}},
				},
			}},
		},
	}}
	stored := buildStoredUnitDoc(t, testNodeStatusUID, 3, &work.Placement{Node: "node-a", Epoch: 2}, map[string]work.ContainerSpec{
		"init": {Order: 10, Image: "oci.local/init:v1"},
		"app":  {Order: 20, Image: "oci.local/app:v1"},
	}, &placementStatus)
	latest := envelope.WithRevision(stored, 11)

	st := lifecycle.State{
		Phase:        lifecycle.PhaseBackoff,
		RestartCount: 2,
		HasExited:    true,
		LastExitCode: 137,
		Containers: []lifecycle.ContainerSlot{
			{HasExited: true, LastExitCode: 0},
			{HasExited: true, LastExitCode: 137},
		},
	}
	plan, err := work.PlanNodeStatusPatch(fence, st, []string{"init", "app"}, latest)
	if err != nil {
		t.Fatalf("PlanNodeStatusPatch: %v", err)
	}
	if plan.Outcome != work.NodeStatusPlanPatch {
		t.Fatalf("Outcome = %v, want NodeStatusPlanPatch", plan.Outcome)
	}
	if plan.Revision != 11 {
		t.Fatalf("Revision = %d, want 11", plan.Revision)
	}
	assertFourOpTestPrefix(t, plan.Ops, 11, fence)

	// All 7 node-owned paths must be set when starting from placement-only status with HasExited=true.
	mutPaths := make([]string, 0, len(plan.Ops)-4)
	for _, op := range plan.Ops[4:] {
		if op.Kind != patch.OpSet {
			t.Fatalf("expected OpSet for %s, got %s", op.Path, op.Kind)
		}
		mutPaths = append(mutPaths, op.Path)
		if op.Path == work.NodeStatusPathConditionReady {
			readyRec := op.Value.(lkal.Record)
			if _, hasSince := findRecField(readyRec, "since"); hasSince {
				t.Fatalf("status/condition/Ready OpSet must omit since: %+v", readyRec)
			}
		}
	}
	if !slices.Equal(mutPaths, work.NodeStatusOwnedPaths()) {
		t.Fatalf("mutation paths = %v, want %v", mutPaths, work.NodeStatusOwnedPaths())
	}

	next := validateAppliedUnitPatch(t, stored, 11, plan.Ops, testNodeStatusNow)
	statusVal, _ := findRecField(next, "status")
	decoded, err := work.DecodeUnitStatus(statusVal.(lkal.Record))
	if err != nil {
		t.Fatalf("DecodeUnitStatus: %v", err)
	}
	if decoded.ObservedGeneration != 3 || decoded.Phase != work.PhasePending || decoded.AssignedNode != "node-a" {
		t.Fatalf("unexpected decoded top fields: %+v", decoded)
	}
	if decoded.RestartCount == nil || *decoded.RestartCount != 2 {
		t.Fatalf("restartCount = %v, want 2", decoded.RestartCount)
	}
	if decoded.LastExitCode == nil || *decoded.LastExitCode != 137 {
		t.Fatalf("lastExitCode = %v, want 137", decoded.LastExitCode)
	}
	if got := decoded.Conditions[work.ConditionScheduled]; got != (work.Condition{State: "true", Reason: "Placed", Since: testNodeStatusPrior}) {
		t.Fatalf("Scheduled condition altered: %+v", got)
	}
	if got := decoded.Conditions[work.ConditionEvicted]; got != (work.Condition{State: "false", Reason: "Healthy", Since: testNodeStatusPrior}) {
		t.Fatalf("Evicted condition altered: %+v", got)
	}
	if got := decoded.Conditions[work.ConditionReady]; got != (work.Condition{State: "false", Reason: work.ReadyReasonBackoff, Since: testNodeStatusNow}) {
		t.Fatalf("Ready condition = %+v", got)
	}
	if decoded.Containers["init"].State != work.ContainerStateExited || *decoded.Containers["init"].LastExitCode != 0 {
		t.Fatalf("init container status = %+v", decoded.Containers["init"])
	}
	if decoded.Containers["app"].State != work.ContainerStateExited || *decoded.Containers["app"].LastExitCode != 137 {
		t.Fatalf("app container status = %+v", decoded.Containers["app"])
	}

	// Re-planning against the patched envelope (which now carries server-stamped Ready.since) must be a NoOp.
	noopPlan, err := work.PlanNodeStatusPatch(fence, st, []string{"init", "app"}, envelope.WithRevision(next, 12))
	if err != nil {
		t.Fatalf("re-plan: %v", err)
	}
	if noopPlan.Outcome != work.NodeStatusPlanNoOp || len(noopPlan.Ops) != 0 {
		t.Fatalf("expected NoOp with empty ops (never OpTest-only), got outcome=%v ops=%+v", noopPlan.Outcome, noopPlan.Ops)
	}
}

func TestNodeStatusPlanMinimalDiffConditionalLastExitCodeDelAndAtomicContainers(t *testing.T) {
	fence := work.NodePlacementFence{
		UnitUID:           testNodeStatusUID,
		Node:              "node-a",
		PlacementEpoch:    1,
		RunSpecGeneration: 2,
	}
	oldExit := int64(9)
	oldRC := int64(1)
	oldStatus, err := work.EncodeUnitStatus(work.UnitStatus{
		ObservedGeneration: 2,
		Phase:              work.PhasePending,
		AssignedNode:       "node-a",
		RestartCount:       &oldRC,
		LastExitCode:       &oldExit,
		Containers: map[string]work.ContainerStatus{
			"orphan": {State: work.ContainerStateRunning},
			"app":    {State: work.ContainerStateExited, LastExitCode: &oldExit},
		},
		Conditions: map[string]work.Condition{
			work.ConditionReady: {State: "false", Reason: work.ReadyReasonBackoff, Since: testNodeStatusPrior},
		},
	})
	if err != nil {
		t.Fatalf("EncodeUnitStatus: %v", err)
	}
	stored := buildStoredUnitDoc(t, testNodeStatusUID, 2, &work.Placement{Node: "node-a", Epoch: 1}, nil, &oldStatus)
	latest := envelope.WithRevision(stored, 5)

	// Restart cycle begins: HasExited clears to false, containers become {app: .pending} without orphan or lastExitCode.
	stRestart := lifecycle.State{
		Phase:        lifecycle.PhaseStarting,
		RestartCount: 1,
		HasExited:    false,
		Containers:   []lifecycle.ContainerSlot{{ContainerCreated: true}},
	}
	plan, err := work.PlanNodeStatusPatch(fence, stRestart, []string{"app"}, latest)
	if err != nil {
		t.Fatalf("PlanNodeStatusPatch: %v", err)
	}
	assertFourOpTestPrefix(t, plan.Ops, 5, fence)

	// Only lastExitCode (OpDel), containers (atomic OpSet), and Ready (OpSet) should change;
	// observedGeneration, phase, assignedNode, restartCount are unchanged and must be omitted.
	muts := plan.Ops[4:]
	if len(muts) != 3 {
		t.Fatalf("mutations = %+v, want exactly 3 (del lastExitCode, set containers, set Ready)", muts)
	}
	if muts[0].Kind != patch.OpDel || muts[0].Path != work.NodeStatusPathLastExitCode || muts[0].Value != nil {
		t.Fatalf("muts[0] = %+v, want OpDel status/lastExitCode", muts[0])
	}
	if muts[1].Kind != patch.OpSet || muts[1].Path != work.NodeStatusPathContainers {
		t.Fatalf("muts[1] = %+v, want atomic OpSet status/containers", muts[1])
	}
	if muts[2].Kind != patch.OpSet || muts[2].Path != work.NodeStatusPathConditionReady {
		t.Fatalf("muts[2] = %+v, want OpSet status/condition/Ready", muts[2])
	}

	next := validateAppliedUnitPatch(t, stored, 5, plan.Ops, testNodeStatusNow)
	statusVal, _ := findRecField(next, "status")
	decoded, err := work.DecodeUnitStatus(statusVal.(lkal.Record))
	if err != nil {
		t.Fatalf("DecodeUnitStatus: %v", err)
	}
	if decoded.LastExitCode != nil {
		t.Fatalf("expected lastExitCode deleted, got %v", *decoded.LastExitCode)
	}
	if _, hasOrphan := decoded.Containers["orphan"]; hasOrphan {
		t.Fatalf("atomic status/containers replacement left orphan key: %+v", decoded.Containers)
	}
	if decoded.Containers["app"].State != work.ContainerStatePending || decoded.Containers["app"].LastExitCode != nil {
		t.Fatalf("app container status = %+v, want pending with nil LastExitCode", decoded.Containers["app"])
	}
	// Ready state stayed "false", so server preserves prior since timestamp.
	if decoded.Conditions[work.ConditionReady].Since != testNodeStatusPrior {
		t.Fatalf("Ready.Since = %q, want preserved %q", decoded.Conditions[work.ConditionReady].Since, testNodeStatusPrior)
	}

	// Transition to Running when lastExitCode is already absent must NOT emit OpDel for lastExitCode.
	stRun := lifecycle.State{
		Phase:        lifecycle.PhaseRunning,
		RestartCount: 1,
		HasExited:    false,
		Containers:   []lifecycle.ContainerSlot{{TaskCreated: true, TaskRunning: true}},
	}
	runPlan, err := work.PlanNodeStatusPatch(fence, stRun, []string{"app"}, envelope.WithRevision(next, 6))
	if err != nil {
		t.Fatalf("PlanNodeStatusPatch(running): %v", err)
	}
	for _, op := range runPlan.Ops {
		if op.Path == work.NodeStatusPathLastExitCode {
			t.Fatalf("must not emit op for already-absent lastExitCode: %+v", op)
		}
	}
	_ = validateAppliedUnitPatch(t, next, 6, runPlan.Ops, testNodeStatusNow)
}

func TestNodeStatusPlanObservedGenerationNonRegression(t *testing.T) {
	fence := work.NodePlacementFence{
		UnitUID:           testNodeStatusUID,
		Node:              "node-a",
		PlacementEpoch:    1,
		RunSpecGeneration: 2,
	}
	st := lifecycle.State{
		Phase:      lifecycle.PhaseRunning,
		Containers: []lifecycle.ContainerSlot{{TaskCreated: true, TaskRunning: true}},
	}

	// latest.status.observedGeneration (3) > runSpecGeneration (2) -> drop send cleanly.
	newerStatus := lkal.Record{Fields: []lkal.Field{
		{Key: "observedGeneration", Value: lkal.Int(3)},
	}}
	storedNewer := buildStoredUnitDoc(t, testNodeStatusUID, 3, &work.Placement{Node: "node-a", Epoch: 1}, nil, &newerStatus)
	plan, err := work.PlanNodeStatusPatch(fence, st, []string{"app"}, envelope.WithRevision(storedNewer, 7))
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if plan.Outcome != work.NodeStatusPlanStaleGeneration || len(plan.Ops) != 0 {
		t.Fatalf("got outcome=%v ops=%+v, want StaleGeneration with empty ops", plan.Outcome, plan.Ops)
	}

	// latest.meta.generation (3) > runSpecGeneration (2), but observedGeneration (1) <= 2 -> still allowed.
	olderObs := lkal.Record{Fields: []lkal.Field{
		{Key: "observedGeneration", Value: lkal.Int(1)},
	}}
	storedMid := buildStoredUnitDoc(t, testNodeStatusUID, 3, &work.Placement{Node: "node-a", Epoch: 1}, nil, &olderObs)
	planMid, err := work.PlanNodeStatusPatch(fence, st, []string{"app"}, envelope.WithRevision(storedMid, 8))
	if err != nil {
		t.Fatalf("unexpected err for mid observedGeneration: %v", err)
	}
	if planMid.Outcome != work.NodeStatusPlanPatch {
		t.Fatalf("Outcome = %v, want NodeStatusPlanPatch", planMid.Outcome)
	}
	_ = validateAppliedUnitPatch(t, storedMid, 8, planMid.Ops, testNodeStatusNow)

	// latest.meta.generation (1) < runSpecGeneration (2) -> ErrInvalidUnitDocument.
	storedBehind := buildStoredUnitDoc(t, testNodeStatusUID, 1, &work.Placement{Node: "node-a", Epoch: 1}, nil, nil)
	if _, err := work.PlanNodeStatusPatch(fence, st, []string{"app"}, envelope.WithRevision(storedBehind, 4)); !errors.Is(err, work.ErrInvalidUnitDocument) {
		t.Fatalf("err = %v, want ErrInvalidUnitDocument", err)
	}
}

func TestNodeStatusPlanPhaseAndReadyReasonMappingIncludingTeardownFailed(t *testing.T) {
	fence := work.NodePlacementFence{
		UnitUID:           testNodeStatusUID,
		Node:              "node-a",
		PlacementEpoch:    1,
		RunSpecGeneration: 1,
	}
	stored := buildStoredUnitDoc(t, testNodeStatusUID, 1, &work.Placement{Node: "node-a", Epoch: 1}, nil, nil)
	latest := envelope.WithRevision(stored, 1)

	cases := []struct {
		name       string
		st         lifecycle.State
		wantPhase  work.Phase
		wantState  string
		wantReason string
	}{
		{
			name:       "init",
			st:         lifecycle.InitState(1),
			wantPhase:  work.PhasePending,
			wantState:  "false",
			wantReason: work.ReadyReasonInitializing,
		},
		{
			name:       "starting",
			st:         lifecycle.State{Phase: lifecycle.PhaseStarting, Containers: make([]lifecycle.ContainerSlot, 1)},
			wantPhase:  work.PhasePending,
			wantState:  "false",
			wantReason: work.ReadyReasonStarting,
		},
		{
			name:       "running",
			st:         lifecycle.State{Phase: lifecycle.PhaseRunning, Containers: []lifecycle.ContainerSlot{{TaskRunning: true}}},
			wantPhase:  work.PhaseRunning,
			wantState:  "true",
			wantReason: work.ReadyReasonRunning,
		},
		{
			name:       "backoff",
			st:         lifecycle.State{Phase: lifecycle.PhaseBackoff, RestartCount: 1, HasExited: true, LastExitCode: 2, Containers: []lifecycle.ContainerSlot{{HasExited: true, LastExitCode: 2}}},
			wantPhase:  work.PhasePending,
			wantState:  "false",
			wantReason: work.ReadyReasonBackoff,
		},
		{
			name:       "rolling_back",
			st:         lifecycle.State{Phase: lifecycle.PhaseRollingBack, Failed: true, Containers: make([]lifecycle.ContainerSlot, 1)},
			wantPhase:  work.PhaseFailed,
			wantState:  "false",
			wantReason: work.ReadyReasonRollingBack,
		},
		{
			name:       "stopping",
			st:         lifecycle.State{Phase: lifecycle.PhaseStopping, Containers: make([]lifecycle.ContainerSlot, 1)},
			wantPhase:  work.PhaseStopped,
			wantState:  "false",
			wantReason: work.ReadyReasonStopping,
		},
		{
			name:       "stopped_clean_succeeded",
			st:         lifecycle.State{Phase: lifecycle.PhaseStopped, HasExited: true, LastExitCode: 0, Containers: []lifecycle.ContainerSlot{{HasExited: true, LastExitCode: 0}}},
			wantPhase:  work.PhaseSucceeded,
			wantState:  "false",
			wantReason: work.ReadyReasonSucceeded,
		},
		{
			name:       "stopped_nonzero_failed",
			st:         lifecycle.State{Phase: lifecycle.PhaseStopped, HasExited: true, LastExitCode: 7, Containers: []lifecycle.ContainerSlot{{HasExited: true, LastExitCode: 7}}},
			wantPhase:  work.PhaseFailed,
			wantState:  "false",
			wantReason: work.ReadyReasonFailed,
		},
		{
			name:       "stopped_unexited",
			st:         lifecycle.State{Phase: lifecycle.PhaseStopped, Containers: make([]lifecycle.ContainerSlot, 1)},
			wantPhase:  work.PhaseStopped,
			wantState:  "false",
			wantReason: work.ReadyReasonStopped,
		},
		{
			name:       "teardown_failed_maps_to_failed",
			st:         lifecycle.State{Phase: lifecycle.PhaseTeardownFailed, Failed: true, CleanupErrors: 5, Containers: []lifecycle.ContainerSlot{{TaskCreated: true, HasExited: true, LastExitCode: 0}}},
			wantPhase:  work.PhaseFailed,
			wantState:  "false",
			wantReason: work.ReadyReasonTeardownFailed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := work.PlanNodeStatusPatch(fence, tc.st, []string{"app"}, latest)
			if err != nil {
				t.Fatalf("PlanNodeStatusPatch: %v", err)
			}
			if plan.Projection.Phase != tc.wantPhase {
				t.Fatalf("phase = %q, want %q", plan.Projection.Phase, tc.wantPhase)
			}
			if plan.Projection.Ready.State != tc.wantState || plan.Projection.Ready.Reason != tc.wantReason || plan.Projection.Ready.Since != "" {
				t.Fatalf("ready = %+v, want state=%q reason=%q since=\"\"", plan.Projection.Ready, tc.wantState, tc.wantReason)
			}
			_ = validateAppliedUnitPatch(t, stored, 1, plan.Ops, testNodeStatusNow)
		})
	}
}

func TestNodeStatusFenceValidationAndPlacementLoss(t *testing.T) {
	validFence := work.NodePlacementFence{
		UnitUID:           testNodeStatusUID,
		Node:              "node-a",
		PlacementEpoch:    2,
		RunSpecGeneration: 1,
	}
	st := lifecycle.InitState(1)

	badFences := []work.NodePlacementFence{
		{UnitUID: "not-a-uuid", Node: "node-a", PlacementEpoch: 1, RunSpecGeneration: 1},
		{UnitUID: testNodeStatusUID, Node: "Bad_Node", PlacementEpoch: 1, RunSpecGeneration: 1},
		{UnitUID: testNodeStatusUID, Node: "node-a", PlacementEpoch: 0, RunSpecGeneration: 1},
		{UnitUID: testNodeStatusUID, Node: "node-a", PlacementEpoch: 1, RunSpecGeneration: 0},
	}
	for i, f := range badFences {
		if _, err := work.ProjectNodeStatus(f, st, []string{"app"}); !errors.Is(err, work.ErrInvalidNodeStatusFence) {
			t.Fatalf("badFences[%d]: err = %v, want ErrInvalidNodeStatusFence", i, err)
		}
	}
	if _, err := work.ProjectNodeStatus(validFence, st, nil); !errors.Is(err, work.ErrInvalidNodeStatusFence) {
		t.Fatalf("empty names err = %v, want ErrInvalidNodeStatusFence", err)
	}
	if _, err := work.ProjectNodeStatus(validFence, st, []string{"a", "b"}); !errors.Is(err, work.ErrInvalidNodeStatusFence) {
		t.Fatalf("mismatched names len err = %v, want ErrInvalidNodeStatusFence", err)
	}
	if _, err := work.ProjectNodeStatus(validFence, lifecycle.InitState(2), []string{"a", "a"}); !errors.Is(err, work.ErrInvalidNodeStatusFence) {
		t.Fatalf("duplicate names err = %v, want ErrInvalidNodeStatusFence", err)
	}

	lostCases := []struct {
		name string
		doc  lkal.Record
	}{
		{"uid_mismatch", buildStoredUnitDoc(t, testNodeStatusUIDAlt, 1, &work.Placement{Node: "node-a", Epoch: 2}, nil, nil)},
		{"placement_absent_pruned", buildStoredUnitDoc(t, testNodeStatusUID, 1, nil, nil, nil)},
		{"node_reassigned", buildStoredUnitDoc(t, testNodeStatusUID, 1, &work.Placement{Node: "node-b", Epoch: 2}, nil, nil)},
		{"epoch_advanced", buildStoredUnitDoc(t, testNodeStatusUID, 1, &work.Placement{Node: "node-a", Epoch: 3}, nil, nil)},
	}
	for _, tc := range lostCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := work.PlanNodeStatusPatch(validFence, st, []string{"app"}, envelope.WithRevision(tc.doc, 3)); !errors.Is(err, work.ErrNodePlacementLost) {
				t.Fatalf("err = %v, want ErrNodePlacementLost", err)
			}
		})
	}
}

func TestNodeStatusFiveTupleOrderingAndMailboxCoalescing(t *testing.T) {
	base := work.NodeStatusSeq{
		UnitUID:           testNodeStatusUID,
		PlacementEpoch:    2,
		RunSpecGeneration: 3,
		RunnerSeq:         4,
		TransitionSeq:     5,
	}
	ordered := []work.NodeStatusSeq{
		{UnitUID: "00000000-0000-4000-8000-000000000001", PlacementEpoch: 99, RunSpecGeneration: 99, RunnerSeq: 99, TransitionSeq: 99},
		{UnitUID: testNodeStatusUID, PlacementEpoch: 1, RunSpecGeneration: 99, RunnerSeq: 99, TransitionSeq: 99},
		{UnitUID: testNodeStatusUID, PlacementEpoch: 2, RunSpecGeneration: 2, RunnerSeq: 99, TransitionSeq: 99},
		{UnitUID: testNodeStatusUID, PlacementEpoch: 2, RunSpecGeneration: 3, RunnerSeq: 3, TransitionSeq: 99},
		{UnitUID: testNodeStatusUID, PlacementEpoch: 2, RunSpecGeneration: 3, RunnerSeq: 4, TransitionSeq: 4},
		base,
		{UnitUID: testNodeStatusUID, PlacementEpoch: 2, RunSpecGeneration: 3, RunnerSeq: 4, TransitionSeq: 6},
		{UnitUID: testNodeStatusUID, PlacementEpoch: 2, RunSpecGeneration: 3, RunnerSeq: 5, TransitionSeq: 1},
		{UnitUID: testNodeStatusUID, PlacementEpoch: 2, RunSpecGeneration: 4, RunnerSeq: 1, TransitionSeq: 1},
		{UnitUID: testNodeStatusUID, PlacementEpoch: 3, RunSpecGeneration: 1, RunnerSeq: 1, TransitionSeq: 1},
		{UnitUID: testNodeStatusUIDAlt, PlacementEpoch: 1, RunSpecGeneration: 1, RunnerSeq: 1, TransitionSeq: 1},
	}
	for i := range ordered {
		if ordered[i].Compare(ordered[i]) != 0 {
			t.Fatalf("seq[%d].Compare(self) != 0", i)
		}
		for j := i + 1; j < len(ordered); j++ {
			if ordered[i].Compare(ordered[j]) >= 0 {
				t.Fatalf("expected seq[%d] < seq[%d]", i, j)
			}
			if ordered[j].Compare(ordered[i]) <= 0 {
				t.Fatalf("expected seq[%d] > seq[%d]", j, i)
			}
		}
	}

	mkProj := func(phase work.Phase, cState work.ContainerState, reason string) work.NodeStatusProjection {
		readyState := "false"
		if phase == work.PhaseRunning {
			readyState = "true"
		}
		return work.NodeStatusProjection{
			ObservedGeneration: 1,
			Phase:              phase,
			AssignedNode:       "node-a",
			Containers:         map[string]work.ContainerStatus{"app": {State: cState}},
			Ready:              work.Condition{State: readyState, Reason: reason},
		}
	}

	var mb work.NodeStatusMailbox
	s := func(n uint64) work.NodeStatusSeq {
		return work.NodeStatusSeq{UnitUID: testNodeStatusUID, PlacementEpoch: 1, RunSpecGeneration: 1, RunnerSeq: 1, TransitionSeq: n}
	}
	pStart := mkProj(work.PhasePending, work.ContainerStatePending, work.ReadyReasonStarting)
	pMid := mkProj(work.PhasePending, work.ContainerStateRunning, work.ReadyReasonStarting)
	pRun := mkProj(work.PhaseRunning, work.ContainerStateRunning, work.ReadyReasonRunning)
	pStop := mkProj(work.PhaseStopped, work.ContainerStateExited, work.ReadyReasonStopped)

	if got := mb.Enqueue(s(2), pStart, false); got != work.NodeStatusEnqueueQueued {
		t.Fatalf("Enqueue(2) = %v, want Queued", got)
	}
	// Caller mutation after Enqueue must not corrupt stored entry.
	pStart.Containers["app"] = work.ContainerStatus{State: work.ContainerStateExited}
	pStart = mkProj(work.PhasePending, work.ContainerStatePending, work.ReadyReasonStarting)

	// Older and duplicate tuples must be rejected.
	if got := mb.Enqueue(s(1), pRun, true); got != work.NodeStatusEnqueueStale {
		t.Fatalf("Enqueue(1) = %v, want Stale", got)
	}
	if got := mb.Enqueue(s(2), pRun, true); got != work.NodeStatusEnqueueStale {
		t.Fatalf("Enqueue(2 dup) = %v, want Stale", got)
	}
	// Identical projection is dropped as unchanged while advancing high-water seq.
	if got := mb.Enqueue(s(3), pStart, false); got != work.NodeStatusEnqueueUnchanged {
		t.Fatalf("Enqueue(3 unchanged) = %v, want Unchanged", got)
	}
	// Sticky urgency: urgent overwrite followed by non-urgent overwrite stays urgent.
	if got := mb.Enqueue(s(4), pRun, true); got != work.NodeStatusEnqueueUrgent {
		t.Fatalf("Enqueue(4 urgent) = %v, want Urgent", got)
	}
	if got := mb.Enqueue(s(5), pMid, false); got != work.NodeStatusEnqueueUrgent {
		t.Fatalf("Enqueue(5 after urgent) = %v, want Urgent (sticky)", got)
	}

	// TakePending moves single pending slot into single in-flight slot.
	inFlight, ok := mb.TakePending()
	if !ok || inFlight.Seq.TransitionSeq != 5 || !inFlight.Projection.Equal(pMid) {
		t.Fatalf("TakePending = (%+v, %v), want seq=5 pMid", inFlight, ok)
	}
	if _, ok := mb.TakePending(); ok {
		t.Fatal("second TakePending while in-flight must return false")
	}

	// Enqueue while in-flight overwrites pending slot; RequeueInFlight must NOT clobber newer pending.
	if got := mb.Enqueue(s(6), pRun, false); got != work.NodeStatusEnqueueQueued {
		t.Fatalf("Enqueue(6) = %v, want Queued", got)
	}
	mb.RequeueInFlight()
	if !mb.PendingUrgent() {
		t.Fatal("RequeueInFlight must preserve urgent flag from in-flight onto newer pending")
	}
	next, ok := mb.TakePending()
	if !ok || next.Seq.TransitionSeq != 6 || !next.Projection.Equal(pRun) {
		t.Fatalf("TakePending after RequeueInFlight = (%+v, %v), want seq=6 pRun", next, ok)
	}
	mb.CompleteInFlight(true)
	committed, ok := mb.LastCommitted()
	if !ok || committed.Seq.TransitionSeq != 6 {
		t.Fatalf("LastCommitted = (%+v, %v), want seq=6", committed, ok)
	}

	// Flap from committed -> pStop -> back to committed before send clears pending cleanly.
	if got := mb.Enqueue(s(7), pStop, false); got != work.NodeStatusEnqueueQueued {
		t.Fatalf("Enqueue(7) = %v, want Queued", got)
	}
	if got := mb.Enqueue(s(8), pRun, false); got != work.NodeStatusEnqueueUnchanged {
		t.Fatalf("Enqueue(8 revert to committed) = %v, want Unchanged", got)
	}
	if mb.HasPending() {
		t.Fatal("pending slot should be cleared after reverting to committed with no in-flight RPC")
	}
	// Even after clearing pending, seq 7 remains stale (below high-water 8).
	if got := mb.Enqueue(s(7), pStop, true); got != work.NodeStatusEnqueueStale {
		t.Fatalf("Enqueue(7 after 8) = %v, want Stale", got)
	}
}

func TestNodeStatus32ContainerInternalTransitionsFilteredAndUrgency(t *testing.T) {
	const count = 32
	names := make([]string, count)
	for i := range count {
		names[i] = fmt.Sprintf("c-%d", i)
	}
	spec := lifecycle.Spec{
		RestartPolicy:  lifecycle.RestartOnFailure,
		StopGraceMs:    1000,
		BackoffBaseMs:  100,
		BackoffMaxMs:   1000,
		BackoffResetMs: 5000,
		CNICount:       2,
		ContainerCount: count,
	}
	fence := work.NodePlacementFence{
		UnitUID:           testNodeStatusUID,
		Node:              "node-a",
		PlacementEpoch:    1,
		RunSpecGeneration: 1,
	}

	st := lifecycle.InitState(count)
	var mb work.NodeStatusMailbox
	var seq uint64
	feed := func(ev lifecycle.Event) work.NodeStatusEnqueueResult {
		st = lifecycle.ApplyEvent(spec, st, ev)
		proj, err := work.ProjectNodeStatus(fence, st, names)
		if err != nil {
			t.Fatalf("ProjectNodeStatus(%s): %v", ev.Kind, err)
		}
		var prevPtr *work.NodeStatusProjection
		if prev, ok := mb.BaselineProjection(); ok {
			prevPtr = &prev
		}
		urgent := work.IsUrgentNodeStatusTransition(prevPtr, proj, st)
		seq++
		return mb.Enqueue(work.NodeStatusSeq{
			UnitUID:           fence.UnitUID,
			PlacementEpoch:    fence.PlacementEpoch,
			RunSpecGeneration: fence.RunSpecGeneration,
			RunnerSeq:         1,
			TransitionSeq:     seq,
		}, proj, urgent)
	}

	if got := feed(lifecycle.Event{Kind: lifecycle.EvStartRequested}); got != work.NodeStatusEnqueueQueued {
		t.Fatalf("EvStartRequested = %v, want Queued (non-urgent pending)", got)
	}
	for _, ev := range []lifecycle.Event{
		{Kind: lifecycle.EvNetnsCreated},
		{Kind: lifecycle.EvCNIAdded, CNIIndex: 0},
		{Kind: lifecycle.EvCNIAdded, CNIIndex: 1},
	} {
		if got := feed(ev); got != work.NodeStatusEnqueueUnchanged {
			t.Fatalf("%s = %v, want Unchanged", ev.Kind, got)
		}
	}
	for i := range count {
		if got := feed(lifecycle.Event{Kind: lifecycle.EvImageReady, ContainerIndex: i}); got != work.NodeStatusEnqueueUnchanged {
			t.Fatalf("EvImageReady(%d) = %v, want Unchanged", i, got)
		}
	}
	for i := range count {
		if got := feed(lifecycle.Event{Kind: lifecycle.EvContainerCreated, ContainerIndex: i}); got != work.NodeStatusEnqueueUnchanged {
			t.Fatalf("EvContainerCreated(%d) = %v, want Unchanged", i, got)
		}
	}
	for i := range count - 1 {
		if got := feed(lifecycle.Event{Kind: lifecycle.EvTaskStarted, ContainerIndex: i}); got != work.NodeStatusEnqueueQueued {
			t.Fatalf("EvTaskStarted(%d) = %v, want Queued (coalesced intermediate)", i, got)
		}
	}
	// Starting the 32nd container flips unit phase to .running -> urgent immediate flush.
	if got := feed(lifecycle.Event{Kind: lifecycle.EvTaskStarted, ContainerIndex: count - 1}); got != work.NodeStatusEnqueueUrgent {
		t.Fatalf("last EvTaskStarted = %v, want Urgent", got)
	}
	entry, ok := mb.TakePending()
	if !ok || entry.Projection.Phase != work.PhaseRunning {
		t.Fatalf("expected coalesced running entry, got (%+v, %v)", entry, ok)
	}
	mb.CompleteInFlight(true)

	// Non-zero exit entering restart backoff is urgent; internal SIGTERM/delete steps during backoff are unchanged.
	if got := feed(lifecycle.Event{Kind: lifecycle.EvTaskExited, ContainerIndex: 0, ExitCode: 3, NowMs: 100}); got != work.NodeStatusEnqueueUrgent {
		t.Fatalf("non-zero EvTaskExited entering backoff = %v, want Urgent", got)
	}
	if got := feed(lifecycle.Event{Kind: lifecycle.EvTermSent, ContainerIndex: count - 1, NowMs: 100}); got != work.NodeStatusEnqueueUnchanged {
		t.Fatalf("EvTermSent = %v, want Unchanged", got)
	}
}

func TestNodeStatusErrorClassificationTable(t *testing.T) {
	writeCases := []struct {
		name string
		in   work.NodeStatusFailure
		want work.NodeStatusErrorAction
	}{
		{
			name: "409_casConflict_retry_cas",
			in:   work.NodeStatusFailure{HasResponse: true, Status: 409, Kind: string(wire.KindCasConflict)},
			want: work.NodeStatusActionRetryCAS,
		},
		{
			name: "409_casConflict_with_ownership_code_fail_closed",
			in:   work.NodeStatusFailure{HasResponse: true, Status: 409, Kind: string(wire.KindCasConflict), Code: ownership.CodeOwnershipConflict},
			want: work.NodeStatusActionFailClosed,
		},
		{
			name: "409_conflict_fence_mismatch_teardown",
			in:   work.NodeStatusFailure{HasResponse: true, Status: 409, Kind: string(wire.KindConflict)},
			want: work.NodeStatusActionTeardown,
		},
		{
			name: "409_conflict_with_ownership_code_fail_closed",
			in:   work.NodeStatusFailure{HasResponse: true, Status: 409, Kind: string(wire.KindConflict), Code: ownership.CodeOwnershipConflict},
			want: work.NodeStatusActionFailClosed,
		},
		{
			name: "404_notFound_teardown",
			in:   work.NodeStatusFailure{HasResponse: true, Status: 404, Kind: string(wire.KindNotFound)},
			want: work.NodeStatusActionTeardown,
		},
		{
			name: "503_K502_indeterminate_reread",
			in:   work.NodeStatusFailure{HasResponse: true, Status: 503, Kind: string(wire.KindUnavailable), Code: ownership.CodeIndeterminateOutcome},
			want: work.NodeStatusActionReReadIndeterminate,
		},
		{
			name: "transport_disconnect_indeterminate_reread",
			in:   work.NodeStatusFailure{HasResponse: false, Transport: true},
			want: work.NodeStatusActionReReadIndeterminate,
		},
		{
			name: "local_non_transport_fail_closed",
			in:   work.NodeStatusFailure{HasResponse: false, Transport: false},
			want: work.NodeStatusActionFailClosed,
		},
		{
			name: "503_without_code_requeue_backoff",
			in:   work.NodeStatusFailure{HasResponse: true, Status: 503, Kind: string(wire.KindUnavailable)},
			want: work.NodeStatusActionRequeueBackoff,
		},
		{
			name: "503_with_non_K502_code_fail_closed",
			in:   work.NodeStatusFailure{HasResponse: true, Status: 503, Kind: string(wire.KindUnavailable), Code: ownership.CodeInvalidInput},
			want: work.NodeStatusActionFailClosed,
		},
		{
			name: "403_forbidden_fail_closed",
			in:   work.NodeStatusFailure{HasResponse: true, Status: 403, Kind: string(wire.KindForbidden)},
			want: work.NodeStatusActionFailClosed,
		},
		{
			name: "422_unprocessable_fail_closed",
			in:   work.NodeStatusFailure{HasResponse: true, Status: 422, Kind: string(wire.KindUnprocessable)},
			want: work.NodeStatusActionFailClosed,
		},
		{
			name: "422_observed_fail_closed",
			in:   work.NodeStatusFailure{HasResponse: true, Status: 422, Kind: string(wire.KindObserved)},
			want: work.NodeStatusActionFailClosed,
		},
		{
			name: "422_pathNotFound_fail_closed",
			in:   work.NodeStatusFailure{HasResponse: true, Status: 422, Kind: string(wire.KindPathNotFound)},
			want: work.NodeStatusActionFailClosed,
		},
		{
			name: "400_badRequest_fail_closed",
			in:   work.NodeStatusFailure{HasResponse: true, Status: 400, Kind: string(wire.KindBadRequest)},
			want: work.NodeStatusActionFailClosed,
		},
		{
			name: "500_internal_fail_closed",
			in:   work.NodeStatusFailure{HasResponse: true, Status: 500, Kind: string(wire.KindInternal)},
			want: work.NodeStatusActionFailClosed,
		},
	}
	for _, tc := range writeCases {
		t.Run("write/"+tc.name, func(t *testing.T) {
			if got := work.ClassifyNodeStatusFailure(tc.in); got != tc.want {
				t.Fatalf("ClassifyNodeStatusFailure(%+v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}

	readCases := []struct {
		name string
		in   work.NodeStatusFailure
		want work.NodeStatusErrorAction
	}{
		{"404_teardown", work.NodeStatusFailure{HasResponse: true, Status: 404, Kind: string(wire.KindNotFound)}, work.NodeStatusActionTeardown},
		{"503_requeue", work.NodeStatusFailure{HasResponse: true, Status: 503, Kind: string(wire.KindUnavailable)}, work.NodeStatusActionRequeueBackoff},
		{"transport_requeue", work.NodeStatusFailure{HasResponse: false, Transport: true}, work.NodeStatusActionRequeueBackoff},
		{"403_fail_closed", work.NodeStatusFailure{HasResponse: true, Status: 403, Kind: string(wire.KindForbidden)}, work.NodeStatusActionFailClosed},
		{"500_fail_closed", work.NodeStatusFailure{HasResponse: true, Status: 500, Kind: string(wire.KindInternal)}, work.NodeStatusActionFailClosed},
		{"local_fail_closed", work.NodeStatusFailure{HasResponse: false, Transport: false}, work.NodeStatusActionFailClosed},
	}
	for _, tc := range readCases {
		t.Run("read/"+tc.name, func(t *testing.T) {
			if got := work.ClassifyNodeStatusReadFailure(tc.in); got != tc.want {
				t.Fatalf("ClassifyNodeStatusReadFailure(%+v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}
