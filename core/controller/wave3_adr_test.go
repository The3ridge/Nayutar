package controller_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func TestNodeUnitStatusScopeAndPatchStatusTestPaths(t *testing.T) {
	ctx := context.Background()
	unitGK := controller.GroupKind{Group: work.GroupWork, Kind: work.KindUnit}
	wlScope := controller.WorkloadControllerScope("acme")
	plScope := controller.UnitPlacementControllerScope("acme")
	nodeScope := controller.NodeUnitStatusScope("node-a", "acme")

	if nodeScope.Name != "node:node-a" {
		t.Fatalf("NodeUnitStatusScope.Name = %q, want %q", nodeScope.Name, "node:node-a")
	}
	if len(nodeScope.ReadOnlySys) != 0 || len(nodeScope.RefSourceKinds) != 0 || len(nodeScope.OwnershipScopes) != 0 {
		t.Fatalf("NodeUnitStatusScope unexpected sys/ref/ownership fields: %+v", nodeScope)
	}
	if !slices.Equal(nodeScope.PrimaryKinds, []controller.GroupKind{unitGK}) {
		t.Fatalf("NodeUnitStatusScope.PrimaryKinds = %+v, want [%+v]", nodeScope.PrimaryKinds, unitGK)
	}
	wantWrites := []controller.WritePerm{
		{Group: work.GroupWork, Kind: work.KindUnit, Entrance: controller.EntranceStatus, Verb: controller.VerbPatchStatus},
	}
	if !slices.Equal(nodeScope.Writes, wantWrites) {
		t.Fatalf("NodeUnitStatusScope.Writes = %+v, want %+v", nodeScope.Writes, wantWrites)
	}
	wantPrefixes := []ownership.Path{
		{"status", "observedGeneration"},
		{"status", "phase"},
		{"status", "assignedNode"},
		{"status", "restartCount"},
		{"status", "lastExitCode"},
		{"status", "containers"},
		{"status", "condition", work.ConditionReady},
	}
	gotPrefixes := nodeScope.StatusPrefixes[unitGK]
	if len(gotPrefixes) != len(wantPrefixes) {
		t.Fatalf("NodeUnitStatusScope prefix count = %d, want %d (%v)", len(gotPrefixes), len(wantPrefixes), gotPrefixes)
	}
	for i := range wantPrefixes {
		if !gotPrefixes[i].Equal(wantPrefixes[i]) {
			t.Fatalf("prefix[%d] = %v, want %v", i, gotPrefixes[i], wantPrefixes[i])
		}
	}

	if !controller.ScopesDisjoint(wlScope, plScope) {
		t.Fatal("ScopesDisjoint(workload, unit-placement) = false, want true")
	}
	if !controller.ScopesDisjoint(nodeScope, plScope) {
		t.Fatal("ScopesDisjoint(node, unit-placement) = false, want true")
	}
	if !controller.ScopesDisjoint(nodeScope, wlScope) {
		t.Fatal("ScopesDisjoint(node, workload) = false, want true")
	}

	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
	for _, verb := range []controller.Verb{controller.VerbGet, controller.VerbList, controller.VerbWatch} {
		obj := uObj
		if verb != controller.VerbGet {
			obj.Name = ""
		}
		if err := controller.InScope(nodeScope, controller.Request{
			Tenant:   "acme",
			Object:   obj,
			Entrance: controller.EntranceNone,
			Verb:     verb,
		}); err != nil {
			t.Fatalf("nodeScope read %s = %v, want nil", verb, err)
		}
	}
	for _, denied := range []controller.Request{
		{SysResource: controller.SysNodes, Verb: controller.VerbList},
		{SysResource: controller.SysNodeHealth, Verb: controller.VerbList},
		{Tenant: "acme", Object: uObj, Entrance: controller.EntranceStatus, Verb: controller.VerbUpdateStatus, StatusPaths: []ownership.Path{{"status", "phase"}}},
		{Tenant: "acme", Object: uObj, Entrance: controller.EntranceSpec, Verb: controller.VerbApply, LeafPaths: []ownership.Path{{"spec", "owner"}}},
		{Tenant: "acme", Object: uObj, Entrance: controller.EntranceSpec, Verb: controller.VerbPrune},
		{Tenant: "acme", Object: uObj, Entrance: controller.EntranceSpec, Verb: controller.VerbApplyExact, LeafPaths: []ownership.Path{{"spec", "owner"}}},
		{Tenant: "acme", Object: uObj, Entrance: controller.EntranceSpec, Verb: controller.VerbDelete},
	} {
		if err := controller.InScope(nodeScope, denied); !errors.Is(err, controller.ErrOutOfScope) {
			t.Fatalf("nodeScope denied req %+v = %v, want ErrOutOfScope", denied, err)
		}
	}

	// Positive: OpTest fence paths + valid node-owned mutations pass InScope and Action.ToRequest.
	fenceOps := []patch.Op{
		{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(1)},
		{Kind: patch.OpTest, Path: "meta/uid", Value: lkal.String("uid-1")},
		{Kind: patch.OpTest, Path: "spec/placement/node", Value: lkal.String("node-a")},
		{Kind: patch.OpTest, Path: "spec/placement/epoch", Value: lkal.Int(1)},
		{Kind: patch.OpSet, Path: "status/observedGeneration", Value: lkal.Int(1)},
		{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum("running")},
		{Kind: patch.OpSet, Path: "status/assignedNode", Value: lkal.String("node-a")},
		{Kind: patch.OpSet, Path: "status/restartCount", Value: lkal.Int(0)},
		{Kind: patch.OpDel, Path: "status/lastExitCode"},
		{Kind: patch.OpSet, Path: "status/containers/main", Value: lkal.Record{}},
		{Kind: patch.OpSet, Path: "status/condition/Ready", Value: lkal.Record{}},
	}
	actReq := (controller.Action{
		Kind:      controller.ActionPatchStatus,
		Tenant:    "acme",
		Object:    uObj,
		StatusOps: fenceOps,
	}).ToRequest()
	if len(actReq.TestPaths) != 4 || len(actReq.StatusPaths) != 7 {
		t.Fatalf("ToRequest paths = (test=%d, status=%d), want (4, 7)", len(actReq.TestPaths), len(actReq.StatusPaths))
	}
	if err := controller.InScope(nodeScope, actReq); err != nil {
		t.Fatalf("InScope(nodeScope, valid fenceOps) = %v, want nil", err)
	}

	// Negative: OpTest-only patch (zero mutations) must be rejected on both restricted and unrestricted scopes.
	onlyTestOps := []patch.Op{
		{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(1)},
		{Kind: patch.OpTest, Path: "meta/uid", Value: lkal.String("uid-1")},
		{Kind: patch.OpTest, Path: "spec/placement/node", Value: lkal.String("node-a")},
	}
	onlyTestReq := (controller.Action{
		Kind:      controller.ActionPatchStatus,
		Tenant:    "acme",
		Object:    uObj,
		StatusOps: onlyTestOps,
	}).ToRequest()
	if err := controller.InScope(nodeScope, onlyTestReq); !errors.Is(err, controller.ErrOutOfScope) {
		t.Fatalf("InScope(nodeScope, OpTest-only) = %v, want ErrOutOfScope", err)
	}
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
	if err := controller.InScope(wlScope, controller.Request{
		Tenant:    "acme",
		Object:    wlObj,
		Entrance:  controller.EntranceStatus,
		Verb:      controller.VerbPatchStatus,
		TestPaths: []ownership.Path{{"meta", "revision"}},
	}); !errors.Is(err, controller.ErrOutOfScope) {
		t.Fatalf("InScope(wlScope, OpTest-only) = %v, want ErrOutOfScope", err)
	}

	// Negative: OpSet on spec/placement/node or peer status prefixes rejected.
	for _, badMut := range []patch.Op{
		{Kind: patch.OpSet, Path: "spec/placement/node", Value: lkal.String("node-b")},
		{Kind: patch.OpSet, Path: "status/condition/Scheduled", Value: lkal.Record{}},
		{Kind: patch.OpSet, Path: "status/condition/Evicted", Value: lkal.Record{}},
		{Kind: patch.OpSet, Path: "status/containers/..", Value: lkal.Record{}},
		{Kind: patch.OpSet, Path: "status/containers/$bad", Value: lkal.Record{}},
		{Kind: patch.OpKind(99), Path: "status/phase", Value: lkal.Enum("running")},
	} {
		req := (controller.Action{
			Kind:      controller.ActionPatchStatus,
			Tenant:    "acme",
			Object:    uObj,
			StatusOps: []patch.Op{badMut},
		}).ToRequest()
		if err := controller.InScope(nodeScope, req); !errors.Is(err, controller.ErrOutOfScope) {
			t.Fatalf("InScope(nodeScope, bad mutation %+v) = %v, want ErrOutOfScope", badMut, err)
		}
	}
	if err := controller.InScope(wlScope, controller.Request{
		Tenant:      "acme",
		Object:      wlObj,
		Entrance:    controller.EntranceStatus,
		Verb:        controller.VerbPatchStatus,
		StatusPaths: []ownership.Path{{"spec", "replicas"}},
	}); !errors.Is(err, controller.ErrOutOfScope) {
		t.Fatalf("InScope(wlScope, spec mutation via patchStatus) = %v, want ErrOutOfScope", err)
	}

	// Negative: malformed, traversal, single-segment, and foreign-prefix OpTest paths rejected.
	badTestStrings := []string{
		"",
		"/",
		"/spec/placement/node",
		"spec/placement/node/",
		"spec//placement/node",
		"meta",
		"spec",
		"status",
		"spec/..",
		"spec/.",
		"spec/../meta/uid",
		"spec/placement/..",
		"spec/$hidden",
		"spec/a\x00b",
		"spec/a\x7fb",
		"other/field",
		"sys/nodes/node-a",
		"own/spec",
		"t/beta/o/work.nayutar/unit/web-0",
	}
	for _, rawPath := range badTestStrings {
		req := (controller.Action{
			Kind:   controller.ActionPatchStatus,
			Tenant: "acme",
			Object: uObj,
			StatusOps: []patch.Op{
				{Kind: patch.OpTest, Path: rawPath, Value: lkal.String("x")},
				{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum("running")},
			},
		}).ToRequest()
		if err := controller.InScope(nodeScope, req); !errors.Is(err, controller.ErrOutOfScope) {
			t.Fatalf("InScope(nodeScope, bad OpTest %q) = %v, want ErrOutOfScope", rawPath, err)
		}
	}
	// Segment containing '/' or invalid UTF-8 passed directly via Request.TestPaths.
	for _, tp := range []ownership.Path{
		nil,
		{},
		{"spec", "a/b"},
		{"spec", string([]byte{0xff, 0xfe})},
	} {
		req := controller.Request{
			Tenant:      "acme",
			Object:      uObj,
			Entrance:    controller.EntranceStatus,
			Verb:        controller.VerbPatchStatus,
			StatusPaths: []ownership.Path{{"status", "phase"}},
			TestPaths:   []ownership.Path{tp},
		}
		if err := controller.InScope(nodeScope, req); !errors.Is(err, controller.ErrOutOfScope) {
			t.Fatalf("InScope(nodeScope, direct bad TestPath %v) = %v, want ErrOutOfScope", tp, err)
		}
	}
	// TestPaths forbidden on non-PatchStatus verbs.
	if err := controller.InScope(wlScope, controller.Request{
		Tenant:      "acme",
		Object:      wlObj,
		Entrance:    controller.EntranceStatus,
		Verb:        controller.VerbUpdateStatus,
		StatusPaths: []ownership.Path{{"status", "desiredUnits"}},
		TestPaths:   []ownership.Path{{"meta", "revision"}},
	}); !errors.Is(err, controller.ErrOutOfScope) {
		t.Fatalf("InScope(updateStatus with TestPaths) = %v, want ErrOutOfScope", err)
	}
	// TestPaths forbidden when target kind is not in PrimaryKinds.
	nonPrimaryScope := nodeScope.Clone()
	nonPrimaryScope.PrimaryKinds = nil
	if err := controller.InScope(nonPrimaryScope, controller.Request{
		Tenant:      "acme",
		Object:      uObj,
		Entrance:    controller.EntranceStatus,
		Verb:        controller.VerbPatchStatus,
		StatusPaths: []ownership.Path{{"status", "phase"}},
		TestPaths:   []ownership.Path{{"spec", "placement", "node"}},
	}); !errors.Is(err, controller.ErrOutOfScope) {
		t.Fatalf("InScope(non-primary TestPaths) = %v, want ErrOutOfScope", err)
	}

	// End-to-end ScopedClient.CheckThenPatchStatus with 4-OpTest fence against real Objects.
	tc := newTestCluster(t, "acme", 9801)
	if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil)); err != nil {
		t.Fatalf("create workload: %v", err)
	}
	wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
		Scope: wlScope, Principal: pWorkload, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
	})
	if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
		t.Fatalf("ExecuteWorkloadReconcile: %v", err)
	}
	tc.addReadyNode(t, "node-a")
	plClient, _ := controller.NewScopedClient(controller.ClientConfig{
		Scope: plScope, Principal: pPlacement, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
	})
	if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "web-0"); err != nil {
		t.Fatalf("ExecutePlacementReconcile: %v", err)
	}
	uDoc, err := tc.objects.Get(ctx, uObj)
	if err != nil {
		t.Fatalf("get web-0: %v", err)
	}
	var uid string
	for _, f := range uDoc.Fields {
		if f.Key == "meta" {
			if m, ok := f.Value.(lkal.Record); ok {
				for _, mf := range m.Fields {
					if mf.Key == "uid" {
						uid = string(mf.Value.(lkal.String))
					}
				}
			}
		}
	}
	if uid == "" {
		t.Fatal("expected non-empty meta/uid on stored unit")
	}

	var sentOps []patch.Op
	spy := &faultBackend{
		Backend: tc.backend,
		onPatch: func(_ int, callCtx context.Context, tn string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
			sentOps = slices.Clone(ops)
			return tc.backend.PatchStatus(callCtx, tn, obj, ops)
		},
	}
	nodeClient, err := controller.NewScopedClient(controller.ClientConfig{
		Scope: nodeScope, Principal: pAdmin, Backend: spy, Clock: tc.clock, Rand: tc.rand,
	})
	if err != nil {
		t.Fatalf("NewScopedClient(node): %v", err)
	}
	// OpTest-only call through ScopedClient.CheckThenPatchStatus fails closed with ErrOutOfScope and 0 backend calls.
	if _, err := nodeClient.CheckThenPatchStatus(ctx, "acme", uObj, &uDoc, func(lkal.Record) ([]patch.Op, bool, error) {
		return onlyTestOps, true, nil
	}); !errors.Is(err, controller.ErrOutOfScope) || spy.patchCalls != 0 {
		t.Fatalf("OpTest-only CheckThenPatchStatus = (err=%v, calls=%d), want (ErrOutOfScope, 0)", err, spy.patchCalls)
	}
	// Full 4-OpTest fence + node status patch succeeds and preserves fence order.
	out, err := nodeClient.CheckThenPatchStatus(ctx, "acme", uObj, &uDoc, func(latest lkal.Record) ([]patch.Op, bool, error) {
		return []patch.Op{
			{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(controller.EnvelopeRevision(latest))},
			{Kind: patch.OpTest, Path: "meta/uid", Value: lkal.String(uid)},
			{Kind: patch.OpTest, Path: "spec/placement/node", Value: lkal.String("node-a")},
			{Kind: patch.OpTest, Path: "spec/placement/epoch", Value: lkal.Int(1)},
			{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum(work.PhaseRunning)},
			{Kind: patch.OpSet, Path: "status/assignedNode", Value: lkal.String("node-a")},
		}, true, nil
	})
	if err != nil || !out.Updated || out.Attempts != 1 {
		t.Fatalf("fenced CheckThenPatchStatus = (%+v, %v), want Updated=true Attempts=1", out, err)
	}
	wantOrder := []string{"meta/revision", "meta/uid", "spec/placement/node", "spec/placement/epoch", "status/phase", "status/assignedNode"}
	if len(sentOps) != len(wantOrder) {
		t.Fatalf("sentOps len = %d (%+v), want %d", len(sentOps), sentOps, len(wantOrder))
	}
	for i, wp := range wantOrder {
		if sentOps[i].Path != wp {
			t.Fatalf("sentOps[%d].Path = %q, want %q", i, sentOps[i].Path, wp)
		}
	}
	// Wrong placement epoch triggers 0-retry fail-closed patch.Conflict.
	spy.patchCalls = 0
	if _, err := nodeClient.CheckThenPatchStatus(ctx, "acme", uObj, nil, func(lkal.Record) ([]patch.Op, bool, error) {
		return []patch.Op{
			{Kind: patch.OpTest, Path: "spec/placement/epoch", Value: lkal.Int(99)},
			{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum(work.PhaseStopped)},
		}, true, nil
	}); !errors.Is(err, patch.ErrConflict) || spy.patchCalls != 1 {
		t.Fatalf("stale epoch CheckThenPatchStatus = (err=%v, calls=%d), want (patch.ErrConflict, 1)", err, spy.patchCalls)
	}
}

func TestApplyExactInScopeAndFullContainerReplacement(t *testing.T) {
	ctx := context.Background()
	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
	wlScope := controller.WorkloadControllerScope("acme")

	// Empty declaration/leafPaths rejected on VerbApplyExact.
	emptyDecl := controller.BuildSpecEnvelope(uObj, 1, lkal.Record{})
	if err := controller.InScope(wlScope, controller.Request{
		Tenant:      "acme",
		Object:      uObj,
		Entrance:    controller.EntranceSpec,
		Verb:        controller.VerbApplyExact,
		Declaration: &emptyDecl,
	}); !errors.Is(err, controller.ErrOutOfScope) {
		t.Fatalf("empty ApplyExact = %v, want ErrOutOfScope", err)
	}
	// Missing PermDelete rule rejected on VerbApplyExact.
	noDelScope := wlScope.Clone()
	rSetOnly, err := ownership.NewSubtreeRule(ownership.Path{"spec", "containers"}, ownership.PermSet|ownership.PermOwn)
	if err != nil {
		t.Fatalf("NewSubtreeRule: %v", err)
	}
	noDelScope.OwnershipScopes[controller.GroupKind{Group: work.GroupWork, Kind: work.KindUnit}] = ownership.MustNewScope(rSetOnly)
	if err := controller.InScope(noDelScope, controller.Request{
		Tenant:    "acme",
		Object:    uObj,
		Entrance:  controller.EntranceSpec,
		Verb:      controller.VerbApplyExact,
		LeafPaths: []ownership.Path{{"spec", "containers", "main", "image"}},
	}); !errors.Is(err, controller.ErrOutOfScope) {
		t.Fatalf("ApplyExact without PermDelete rule = %v, want ErrOutOfScope", err)
	}
	// Wrong entrance rejected on VerbApplyExact.
	if err := controller.InScope(wlScope, controller.Request{
		Tenant:    "acme",
		Object:    uObj,
		Entrance:  controller.EntranceStatus,
		Verb:      controller.VerbApplyExact,
		LeafPaths: []ownership.Path{{"spec", "containers", "main", "image"}},
	}); !errors.Is(err, controller.ErrOutOfScope) {
		t.Fatalf("ApplyExact with EntranceStatus = %v, want ErrOutOfScope", err)
	}

	// All 3 full-container replacement scenarios converge in 1 ApplyExact while preserving spec/placement/**.
	replacements := []struct {
		name string
		next map[string]work.ContainerSpec
	}{
		{
			name: "SameOrderReuse",
			next: map[string]work.ContainerSpec{"c": {Order: 10, Image: "c:v2"}},
		},
		{
			name: "DifferentOrder",
			next: map[string]work.ContainerSpec{"c": {Order: 20, Image: "c:v2"}},
		},
		{
			name: "OneToTwoSameOrderReuse",
			next: map[string]work.ContainerSpec{
				"c": {Order: 10, Image: "c:v2"},
				"d": {Order: 20, Image: "d:v2"},
			},
		},
	}
	for i, rc := range replacements {
		t.Run(rc.name, func(t *testing.T) {
			tc := newTestCluster(t, "acme", uint64(9400+i))
			tc.addReadyNode(t, "node-a")
			fb := &faultBackend{Backend: tc.backend}
			wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope: wlScope, Principal: pWorkload, Backend: fb, Clock: tc.clock, Rand: tc.rand,
			})
			plClient, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
			})
			wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
			initSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{
					Containers: map[string]work.ContainerSpec{"a": {Order: 10, Image: "a:v1"}},
				},
			})
			if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, initSpec)); err != nil {
				t.Fatalf("create wl: %v", err)
			}
			if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
				t.Fatalf("initial wl reconcile: %v", err)
			}
			if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "web-0"); err != nil {
				t.Fatalf("initial pl reconcile: %v", err)
			}

			wlDoc, _ := tc.objects.Get(ctx, wlObj)
			nextSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
				Replicas: 1,
				Template: work.UnitTemplate{Containers: rc.next},
			})
			if _, err := tc.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(wlDoc), nextSpec)); err != nil {
				t.Fatalf("update wl: %v", err)
			}
			fb.applyCalls, fb.pruneCalls, fb.applyExactCalls = 0, 0, 0
			if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
				t.Fatalf("replacement ExecuteWorkloadReconcile: %v", err)
			}
			if fb.applyExactCalls != 1 || fb.applyCalls != 0 || fb.pruneCalls != 0 {
				t.Fatalf("calls = (apply=%d prune=%d applyExact=%d), want (0, 0, 1)", fb.applyCalls, fb.pruneCalls, fb.applyExactCalls)
			}
			gotDoc, _ := tc.objects.Get(ctx, uObj)
			gotU, _ := controller.DecodeUnitItem(gotDoc)
			if len(gotU.Spec.Containers) != len(rc.next) {
				t.Fatalf("containers = %+v, want %+v", gotU.Spec.Containers, rc.next)
			}
			if gotU.Spec.Placement == nil || gotU.Spec.Placement.Node != "node-a" || gotU.Spec.Placement.Epoch != 1 {
				t.Fatalf("placement altered during container replacement: %+v", gotU.Spec.Placement)
			}
		})
	}

	// Foreign leaf under surviving container: ApplyExact updates image (rank 4 -> 2), next pass is no-op.
	t.Run("SurvivingContainerForeignLeafRank4To2ThenNoOp", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 9410)
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		initSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 1,
			Template: work.UnitTemplate{Containers: map[string]work.ContainerSpec{"a": {Order: 10, Image: "a:v1"}}},
		})
		if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, initSpec)); err != nil {
			t.Fatalf("create wl: %v", err)
		}
		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: wlScope, Principal: pWorkload, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
		})
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
			t.Fatalf("initial reconcile: %v", err)
		}
		// Admin adds spec/containers/a/env/X.
		uDoc, _ := tc.objects.Get(ctx, uObj)
		foreignSpec := lkal.Record{Fields: []lkal.Field{
			{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
				{Key: "a", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "env", Value: lkal.Record{Fields: []lkal.Field{
						{Key: "X", Value: lkal.String("1")},
					}}},
				}}},
			}}},
		}}
		if _, err := tc.objects.Apply(ctx, pAdmin, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(uDoc), foreignSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("admin apply env/X: %v", err)
		}
		// Workload bumps image a:v1 -> a:v2.
		wlDoc, _ := tc.objects.Get(ctx, wlObj)
		v2Spec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 1,
			Template: work.UnitTemplate{Containers: map[string]work.ContainerSpec{"a": {Order: 10, Image: "a:v2"}}},
		})
		wlDoc, err := tc.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(wlDoc), v2Spec))
		if err != nil {
			t.Fatalf("update wl: %v", err)
		}
		wlItem, _ := controller.DecodeWorkloadItem(wlDoc)
		desired := controller.DesiredWorkload{Name: wlItem.Name, UID: wlItem.UID, Generation: wlItem.Generation, Spec: wlItem.Spec}

		uBeforeDoc, _ := tc.objects.Get(ctx, uObj)
		uBefore, _ := controller.DecodeUnitItem(uBeforeDoc)
		if r := controller.WorkloadSpecRank(desired, []controller.UnitItem{uBefore}); r != 4 {
			t.Fatalf("rank before ApplyExact = %d, want 4", r)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
			t.Fatalf("ExecuteWorkloadReconcile: %v", err)
		}
		uAfterDoc, _ := tc.objects.Get(ctx, uObj)
		uAfter, _ := controller.DecodeUnitItem(uAfterDoc)
		if r := controller.WorkloadSpecRank(desired, []controller.UnitItem{uAfter}); r != 2 {
			t.Fatalf("rank after ApplyExact = %d, want 2", r)
		}
		if uAfter.Spec.Containers["a"].Image != "a:v2" || uAfter.Spec.Containers["a"].Env["X"] != "1" {
			t.Fatalf("unexpected container after ApplyExact: %+v", uAfter.Spec.Containers["a"])
		}
		revAfter := controller.EnvelopeRevision(uAfterDoc)
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
			t.Fatalf("second ExecuteWorkloadReconcile: %v", err)
		}
		uSecondDoc, _ := tc.objects.Get(ctx, uObj)
		if gotRev := controller.EnvelopeRevision(uSecondDoc); gotRev != revAfter {
			t.Fatalf("second ApplyExact changed unit rev %d -> %d, want no-op", revAfter, gotRev)
		}
	})

	// Foreign leaf under retired container fails closed with L502, store unchanged, recorded in ConditionUnitsReconciled.
	t.Run("RetiredContainerForeignLeafFailsClosedL502", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 9411)
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		initSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 1,
			Template: work.UnitTemplate{Containers: map[string]work.ContainerSpec{"a": {Order: 10, Image: "a:v1"}}},
		})
		if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, initSpec)); err != nil {
			t.Fatalf("create wl: %v", err)
		}
		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: wlScope, Principal: pWorkload, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
		})
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
			t.Fatalf("initial reconcile: %v", err)
		}
		uDoc, _ := tc.objects.Get(ctx, uObj)
		foreignSpec := lkal.Record{Fields: []lkal.Field{
			{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
				{Key: "a", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "env", Value: lkal.Record{Fields: []lkal.Field{
						{Key: "X", Value: lkal.String("1")},
					}}},
				}}},
			}}},
		}}
		uRes, err := tc.objects.Apply(ctx, pAdmin, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(uDoc), foreignSpec), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("admin apply env/X: %v", err)
		}
		revBefore := controller.EnvelopeRevision(uRes.Object)

		wlDoc, _ := tc.objects.Get(ctx, wlObj)
		v2Spec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 1,
			Template: work.UnitTemplate{Containers: map[string]work.ContainerSpec{"c": {Order: 10, Image: "c:v2"}}},
		})
		if _, err := tc.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(wlDoc), v2Spec)); err != nil {
			t.Fatalf("update wl: %v", err)
		}
		err = controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web")
		if !errors.Is(err, envelope.ErrMalformed) || !strings.Contains(err.Error(), "L502") {
			t.Fatalf("ExecuteWorkloadReconcile err = %v, want envelope.ErrMalformed containing L502", err)
		}
		uAfter, _ := tc.objects.Get(ctx, uObj)
		if controller.EnvelopeRevision(uAfter) != revBefore {
			t.Fatalf("unit mutated despite L502 fail-closed: rev %d -> %d", revBefore, controller.EnvelopeRevision(uAfter))
		}
		wlAfterDoc, _ := tc.objects.Get(ctx, wlObj)
		wlAfter, _ := controller.DecodeWorkloadItem(wlAfterDoc)
		cond, ok := wlAfter.Status.Conditions[controller.ConditionUnitsReconciled]
		if !ok || cond.State != "false" || cond.Reason != "InvalidInput" {
			t.Fatalf("ConditionUnitsReconciled = (%+v, %v), want {State:false Reason:InvalidInput}", cond, ok)
		}
	})
}

func TestCheckUnitTemplateCompletedAndSchemaSync(t *testing.T) {
	// Parse embedded schemas via lkal.Parse (never regex/hand-parsing) and collect all default paths.
	collectDefaults := func(t *testing.T, schemaName string, raw []byte, rootFromSpec bool) []string {
		t.Helper()
		f, err := lkal.Parse(schemaName, raw)
		if err != nil {
			t.Fatalf("lkal.Parse(%s): %v", schemaName, err)
		}
		data := f.Data()
		recField := func(r lkal.Record, k string) (lkal.Record, bool) {
			for _, fld := range r.Fields {
				if fld.Key == k {
					sub, ok := fld.Value.(lkal.Record)
					return sub, ok
				}
			}
			return lkal.Record{}, false
		}
		hasKey := func(r lkal.Record, k string) bool {
			for _, fld := range r.Fields {
				if fld.Key == k {
					return true
				}
			}
			return false
		}
		getRef := func(r lkal.Record, k string) (lkal.Ref, bool) {
			for _, fld := range r.Fields {
				if fld.Key == k {
					ref, ok := fld.Value.(lkal.Ref)
					return ref, ok
				}
			}
			return nil, false
		}
		defs, ok := recField(data, "def")
		if !ok {
			t.Fatalf("%s missing def block", schemaName)
		}

		var found []string
		var walkNode func(prefix string, node lkal.Record, visiting map[string]bool)
		walkNode = func(prefix string, node lkal.Record, visiting map[string]bool) {
			if hasKey(node, "default") {
				found = append(found, prefix)
			}
			if ref, ok := getRef(node, "use"); ok && len(ref) == 2 && ref[0] == "def" {
				if !visiting[ref[1]] {
					defNode, dok := recField(defs, ref[1])
					if !dok {
						t.Fatalf("%s unresolved def ref %v", schemaName, ref)
					}
					visiting[ref[1]] = true
					walkNode(prefix, defNode, visiting)
					delete(visiting, ref[1])
				}
			}
			if fieldsRec, ok := recField(node, "field"); ok {
				for _, fld := range fieldsRec.Fields {
					sub, sok := fld.Value.(lkal.Record)
					if !sok {
						continue
					}
					next := fld.Key
					if prefix != "" {
						next = prefix + "/" + fld.Key
					}
					walkNode(next, sub, visiting)
				}
			}
			if valRec, ok := recField(node, "value"); ok {
				walkNode(prefix+"/*", valRec, visiting)
			}
			if itemsRec, ok := recField(node, "items"); ok {
				walkNode(prefix+"[]", itemsRec, visiting)
			}
			if varRec, ok := recField(node, "variant"); ok {
				for _, vf := range varRec.Fields {
					if sub, sok := vf.Value.(lkal.Record); sok {
						walkNode(prefix, sub, visiting)
					}
				}
			}
		}

		if !rootFromSpec {
			tmplDef, ok := recField(defs, "unit-template")
			if !ok {
				t.Fatalf("%s missing def/unit-template", schemaName)
			}
			walkNode("", tmplDef, map[string]bool{"unit-template": true})
			// Also confirm workload root/spec has no default outside template.
			rootRec, _ := recField(data, "root")
			rootFields, _ := recField(rootRec, "field")
			specRec, _ := recField(rootFields, "spec")
			specFields, _ := recField(specRec, "field")
			for _, sf := range specFields.Fields {
				if sf.Key == "template" {
					continue
				}
				if sub, sok := sf.Value.(lkal.Record); sok {
					prevLen := len(found)
					walkNode("spec/"+sf.Key, sub, map[string]bool{})
					if len(found) != prevLen {
						t.Fatalf("%s unexpected default outside template: %v", schemaName, found[prevLen:])
					}
				}
			}
		} else {
			ownedTop := make(map[string]bool)
			for _, r := range work.WorkloadUnitScope().Rules() {
				if len(r.Prefix) >= 2 && r.Prefix[0] == "spec" {
					ownedTop[r.Prefix[1]] = true
				}
			}
			rootRec, _ := recField(data, "root")
			rootFields, _ := recField(rootRec, "field")
			specRec, _ := recField(rootFields, "spec")
			specFields, _ := recField(specRec, "field")
			for _, sf := range specFields.Fields {
				if !ownedTop[sf.Key] {
					continue
				}
				if sub, sok := sf.Value.(lkal.Record); sok {
					walkNode(sf.Key, sub, map[string]bool{})
				}
			}
		}
		slices.Sort(found)
		return found
	}

	wlDefaults := collectDefaults(t, "workload.schema.lkal", work.WorkloadSchemaBytes(), false)
	unitDefaults := collectDefaults(t, "unit.schema.lkal", work.UnitSchemaBytes(), true)

	makeComplete := func() work.UnitTemplate {
		optFalse := false
		return work.UnitTemplate{
			Containers: map[string]work.ContainerSpec{
				"main": {
					Order: 10,
					Image: "app:v1",
					EnvRefs: map[string]work.EnvRef{
						"TOKEN": {Ref: "auth", Key: "token", Optional: &optFalse},
					},
					Mounts: map[string]work.Mount{
						"cfg": {Source: "/src", Destination: "/dst", Type: "bind"},
					},
					ProjectedMounts: map[string]work.ProjectedMount{
						"sec": {
							Destination: "/run/secrets",
							DefaultMode: "0400",
							Items: map[string]work.ProjectedItem{
								"tok": {Ref: "auth", Key: "token", Path: "token"},
							},
						},
					},
					Ports: map[string]work.ContainerPort{
						"http": {ContainerPort: 8080, Protocol: "tcp"},
					},
				},
			},
			RuntimeClass:   "runc",
			Restart:        "onFailure",
			StopGraceMs:    int64Ptr(10000),
			BackoffBaseMs:  int64Ptr(1000),
			BackoffMaxMs:   int64Ptr(300000),
			BackoffResetMs: int64Ptr(60000),
			Devices:        mustParseRecord(t, `gpu0 { class = "gpu", count = 1, container = "main" }`),
		}
	}

	omissions := map[string]func(*work.UnitTemplate){
		"runtimeClass":   func(u *work.UnitTemplate) { u.RuntimeClass = "" },
		"restart":        func(u *work.UnitTemplate) { u.Restart = "" },
		"stopGraceMs":    func(u *work.UnitTemplate) { u.StopGraceMs = nil },
		"backoffBaseMs":  func(u *work.UnitTemplate) { u.BackoffBaseMs = nil },
		"backoffMaxMs":   func(u *work.UnitTemplate) { u.BackoffMaxMs = nil },
		"backoffResetMs": func(u *work.UnitTemplate) { u.BackoffResetMs = nil },
		"containers/*/envRefs/*/optional": func(u *work.UnitTemplate) {
			er := u.Containers["main"].EnvRefs["TOKEN"]
			er.Optional = nil
			u.Containers["main"].EnvRefs["TOKEN"] = er
		},
		"containers/*/mounts/*/type": func(u *work.UnitTemplate) {
			m := u.Containers["main"].Mounts["cfg"]
			m.Type = ""
			u.Containers["main"].Mounts["cfg"] = m
		},
		"containers/*/ports/*/protocol": func(u *work.UnitTemplate) {
			p := u.Containers["main"].Ports["http"]
			p.Protocol = ""
			u.Containers["main"].Ports["http"] = p
		},
		"containers/*/projectedMounts/*/defaultMode": func(u *work.UnitTemplate) {
			pm := u.Containers["main"].ProjectedMounts["sec"]
			pm.DefaultMode = ""
			u.Containers["main"].ProjectedMounts["sec"] = pm
		},
		"devices/*/count": func(u *work.UnitTemplate) {
			u.Devices = mustParseRecord(t, `gpu0 { class = "gpu", container = "main" }`)
		},
	}
	expectedPaths := make([]string, 0, len(omissions))
	for k := range omissions {
		expectedPaths = append(expectedPaths, k)
	}
	slices.Sort(expectedPaths)

	if !slices.Equal(wlDefaults, expectedPaths) {
		t.Fatalf("workload.schema.lkal defaults = %v, want %v", wlDefaults, expectedPaths)
	}
	if !slices.Equal(unitDefaults, expectedPaths) {
		t.Fatalf("unit.schema.lkal parent-owned defaults = %v, want %v", unitDefaults, expectedPaths)
	}

	complete := makeComplete()
	if err := controller.CheckUnitTemplateCompleted(complete); err != nil {
		t.Fatalf("CheckUnitTemplateCompleted(complete) = %v, want nil", err)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		if err := controller.CheckUnitTemplateCompleted(complete); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Fatalf("CheckUnitTemplateCompleted allocs = %v, want 0", allocs)
	}
	for _, path := range expectedPaths {
		t.Run("Omit/"+path, func(t *testing.T) {
			u := makeComplete()
			omissions[path](&u)
			err := controller.CheckUnitTemplateCompleted(u)
			if !errors.Is(err, controller.ErrUncompletedDocument) {
				t.Fatalf("CheckUnitTemplateCompleted(omit %s) = %v, want ErrUncompletedDocument", path, err)
			}
		})
	}

	// Non-requeue classification of ErrUncompletedDocument.
	if controller.IsReadFailure(controller.ErrUncompletedDocument) {
		t.Fatal("IsReadFailure(ErrUncompletedDocument) = true, want false")
	}
	if controller.ShouldRequeueError(controller.ErrUncompletedDocument) {
		t.Fatal("ShouldRequeueError(ErrUncompletedDocument) = true, want false")
	}
	if controller.ClassifyWriteError(controller.ErrUncompletedDocument) != controller.DispositionFailClosed {
		t.Fatal("ClassifyWriteError(ErrUncompletedDocument) != DispositionFailClosed")
	}
	rc, err := controller.NewRunnerCore(controller.RunnerCoreConfig{
		Reconcile: func(context.Context, string) error { return controller.ErrUncompletedDocument },
		Rand:      sim.NewDetRand(102),
	})
	if err != nil {
		t.Fatalf("NewRunnerCore: %v", err)
	}
	if req, delay := rc.DecideRequeue("web", controller.ErrUncompletedDocument); req || delay != 0 {
		t.Fatalf("DecideRequeue(ErrUncompletedDocument) = (%v, %v), want (false, 0)", req, delay)
	}
}

func TestExecuteWorkloadReconcileUncompletedGuardAllThreeSites(t *testing.T) {
	ctx := context.Background()
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
	u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
	otherObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "other-0"}

	uncompletedWlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
		Replicas: 1,
		Template: singleContainerTemplate("app:v1"),
	})
	uncompletedWlDoc := controller.BuildSpecEnvelope(wlObj, 1, uncompletedWlSpec)

	uncompletedOwnedUnitDocFor := func(ownerUID string) lkal.Record {
		spec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "web"},
			OwnerUID:   ownerUID,
			Containers: singleContainer("app:v1"),
		})
		return controller.BuildSpecEnvelope(u0Obj, 1, spec)
	}

	uncompletedOtherUnitSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
		Owner:      lkal.Ref{work.QualifiedWorkload, "other"},
		OwnerUID:   uidWlV2,
		Containers: singleContainer("other:v1"),
	})
	uncompletedOtherUnitDoc := controller.BuildSpecEnvelope(otherObj, 1, uncompletedOtherUnitSpec)

	// Site 1a: initial read uncompleted workload -> fail-closed, 0 writes.
	t.Run("InitialReadUncompletedWorkload", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 1021)
		fb := &faultBackend{
			Backend: tc.backend,
			onGet: func(_ int, _ context.Context, _ string, obj keyspace.Object) (lkal.Record, bool, error) {
				if obj == wlObj {
					return uncompletedWlDoc, true, nil
				}
				return lkal.Record{}, false, nil
			},
		}
		cl, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: tc.clock, Rand: tc.rand,
		})
		err := controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web")
		if !errors.Is(err, controller.ErrUncompletedDocument) {
			t.Fatalf("err = %v, want ErrUncompletedDocument", err)
		}
		if fb.applyCalls != 0 || fb.applyExactCalls != 0 || fb.statusCalls != 0 {
			t.Fatalf("unexpected writes on uncompleted workload: apply=%d applyExact=%d status=%d", fb.applyCalls, fb.applyExactCalls, fb.statusCalls)
		}
	})

	// Site 1b: initial read uncompleted owned unit -> fail-closed; uncompleted UNRELATED unit must NOT poison.
	t.Run("InitialReadOwnedVsUnrelatedUnit", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 1022)
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil))
		if err != nil {
			t.Fatalf("create wl: %v", err)
		}
		uncompletedOwnedUnitDoc := uncompletedOwnedUnitDocFor(controller.EnvelopeUID(wlDoc))
		// Inject uncompleted unrelated unit into List: reconcile MUST succeed!
		lb := &listOverrideBackend{
			Backend: tc.backend,
			onList: func(_ context.Context, _ string, _, _ string, _ resource.ListOptions) (resource.ListResult, error) {
				return resource.ListResult{Items: []lkal.Record{uncompletedOtherUnitDoc}}, nil
			},
		}
		cl, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: lb, Clock: tc.clock, Rand: tc.rand,
		})
		if err := controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web"); err != nil {
			t.Fatalf("unrelated uncompleted unit poisoned reconcile: %v", err)
		}

		// Now inject uncompleted owned unit into List: reconcile MUST fail closed!
		lb.onList = func(_ context.Context, _ string, _, _ string, _ resource.ListOptions) (resource.ListResult, error) {
			return resource.ListResult{Items: []lkal.Record{uncompletedOtherUnitDoc, uncompletedOwnedUnitDoc}}, nil
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web"); !errors.Is(err, controller.ErrUncompletedDocument) {
			t.Fatalf("owned uncompleted unit err = %v, want ErrUncompletedDocument", err)
		}
	})

	// Site 2: CAS conflict recomputeForUnit sees uncompleted workload -> fail-closed, no retry write, no status write.
	t.Run("ConflictRecomputeUncompletedWorkload", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 1023)
		if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil)); err != nil {
			t.Fatalf("create wl: %v", err)
		}
		wlGets := 0
		fb := &faultBackend{
			Backend: tc.backend,
			onGet: func(_ int, callCtx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
				if obj == wlObj {
					wlGets++
					if wlGets >= 2 {
						return uncompletedWlDoc, true, nil
					}
				}
				return tc.backend.Get(callCtx, tn, obj)
			},
			onApply: func(call int, callCtx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
				if call == 1 {
					return resource.ApplyResult{}, &envelope.Error{Kind: envelope.ErrConflict, Path: resource.RevisionPath, Detail: "forced CAS"}
				}
				return tc.backend.Apply(callCtx, tn, p, decl, opts)
			},
		}
		cl, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb,
			Clock: &instantSimClock{now: tc.clock.Now()}, Rand: tc.rand,
		})
		err := controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web")
		if !errors.Is(err, controller.ErrUncompletedDocument) {
			t.Fatalf("recompute err = %v, want ErrUncompletedDocument", err)
		}
		if controller.ShouldRequeueError(err) {
			t.Fatalf("ShouldRequeueError(%v) = true, want false", err)
		}
		if fb.applyCalls != 1 || fb.statusCalls != 0 {
			t.Fatalf("calls = (apply=%d status=%d), want (1, 0)", fb.applyCalls, fb.statusCalls)
		}
	})

	// Site 3: status retry checkThenUpdateStatus sees uncompleted owned unit -> fail-closed, no second status write.
	t.Run("StatusRetryUncompletedUnit", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 1024)
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil))
		if err != nil {
			t.Fatalf("create wl: %v", err)
		}
		uncompletedOwnedUnitDoc := uncompletedOwnedUnitDocFor(controller.EnvelopeUID(wlDoc))
		listCalls := 0
		lb := &listOverrideBackend{Backend: tc.backend}
		lb.onList = func(callCtx context.Context, tn, g, k string, opts resource.ListOptions) (resource.ListResult, error) {
			listCalls++
			if listCalls >= 2 {
				return resource.ListResult{Items: []lkal.Record{uncompletedOwnedUnitDoc}}, nil
			}
			return tc.backend.List(callCtx, tn, g, k, opts)
		}
		fb := &faultBackend{
			Backend: lb,
			onStatusCall: func(call int, callCtx context.Context, tn string, cand lkal.Record) (lkal.Record, error) {
				if call == 1 {
					return lkal.Record{}, &envelope.Error{Kind: envelope.ErrConflict, Path: resource.RevisionPath, Detail: "forced status CAS"}
				}
				return lb.UpdateStatus(callCtx, tn, cand)
			},
		}
		cl, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb,
			Clock: &instantSimClock{now: tc.clock.Now()}, Rand: tc.rand,
		})
		err = controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web")
		if !errors.Is(err, controller.ErrUncompletedDocument) {
			t.Fatalf("status retry err = %v, want ErrUncompletedDocument", err)
		}
		if controller.ShouldRequeueError(err) {
			t.Fatalf("ShouldRequeueError(%v) = true, want false", err)
		}
		if fb.statusCalls != 1 {
			t.Fatalf("statusCalls = %d, want 1", fb.statusCalls)
		}
	})
}

type listOverrideBackend struct {
	controller.Backend
	onList func(ctx context.Context, tenantName, group, kind string, opts resource.ListOptions) (resource.ListResult, error)
}

func (b *listOverrideBackend) List(ctx context.Context, tenantName, group, kind string, opts resource.ListOptions) (resource.ListResult, error) {
	if b.onList != nil {
		return b.onList(ctx, tenantName, group, kind, opts)
	}
	return b.Backend.List(ctx, tenantName, group, kind, opts)
}

func TestPlacementSpecMeasureTwoStepEvictionOnRealObjects(t *testing.T) {
	ctx := context.Background()
	tc := newTestCluster(t, "acme", 1031)
	tc.addReadyNode(t, "node-a")
	tc.addReadyNode(t, "node-b")
	tc.markNodeEvictable(t, "node-a", 2)
	if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("app", 1, "app:v1", nil)); err != nil {
		t.Fatalf("create wl: %v", err)
	}
	wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
		Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
	})
	if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "app"); err != nil {
		t.Fatalf("wl reconcile: %v", err)
	}
	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "app-0"}
	uDoc, _ := tc.objects.Get(ctx, uObj)
	pRec, err := work.EncodePlacement(work.Placement{
		Node:  "node-a",
		Epoch: 1,
		Devices: map[string]work.DeviceAllocation{
			"gpu0": {
				ForNode:    "node-a",
				ForRequest: mustParseRecord(t, `class = "gpu", count = 1, container = "main"`),
				IDs:        []string{"gpu-0"},
			},
		},
	})
	if err != nil {
		t.Fatalf("EncodePlacement: %v", err)
	}
	plSpec := lkal.Record{Fields: []lkal.Field{{Key: "placement", Value: pRec}}}
	if _, err := tc.objects.Apply(ctx, pPlacement, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(uDoc), plSpec), resource.ApplyOptions{}); err != nil {
		t.Fatalf("seed placement: %v", err)
	}

	nodeRecs, _, err := tc.nodes.List(ctx)
	if err != nil {
		t.Fatalf("list nodes: %v", err)
	}
	nodes := make([]work.NodeCandidate, len(nodeRecs))
	for i, r := range nodeRecs {
		nodes[i] = work.NodeCandidateFromRecords(r, nil)
	}
	readUnits := func() []controller.UnitItem {
		d, gerr := tc.objects.Get(ctx, uObj)
		if gerr != nil {
			t.Fatalf("get app-0: %v", gerr)
		}
		u, derr := controller.DecodeUnitItem(d)
		if derr != nil {
			t.Fatalf("decode app-0: %v", derr)
		}
		return []controller.UnitItem{u}
	}

	if got := controller.PlacementSpecMeasure(nodes, readUnits()); got != 3 {
		t.Fatalf("initial PlacementSpecMeasure = %d, want 3", got)
	}
	plClient, _ := controller.NewScopedClient(controller.ClientConfig{
		Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
	})
	if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "app-0"); err != nil {
		t.Fatalf("step 1 ExecutePlacementReconcile: %v", err)
	}
	if got := controller.PlacementSpecMeasure(nodes, readUnits()); got != 2 {
		t.Fatalf("after step 1 PlacementSpecMeasure = %d, want 2", got)
	}
	if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "app-0"); err != nil {
		t.Fatalf("step 2 ExecutePlacementReconcile: %v", err)
	}
	uFinal := readUnits()
	if got := controller.PlacementSpecMeasure(nodes, uFinal); got != 0 {
		t.Fatalf("after step 2 PlacementSpecMeasure = %d, want 0", got)
	}
	if got := controller.PlacementSpecRank(nodes, uFinal); got != 0 {
		t.Fatalf("after step 2 PlacementSpecRank = %d, want 0", got)
	}
	if uFinal[0].Spec.Placement == nil || uFinal[0].Spec.Placement.Node != "node-b" {
		t.Fatalf("final placement = %+v, want node-b", uFinal[0].Spec.Placement)
	}
}

func TestPlanNodeStatusPatchPassesNodeUnitStatusScope(t *testing.T) {
	const (
		tenantName = "acme"
		nodeName   = "node-a"
		unitUID    = "11111111-2222-4333-8444-555555555555"
	)
	unitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
	nodeScope := controller.NodeUnitStatusScope(nodeName, tenantName)
	fence := work.NodePlacementFence{
		UnitUID:           unitUID,
		Node:              nodeName,
		PlacementEpoch:    3,
		RunSpecGeneration: 2,
	}
	baseLatest := func(statusFields ...lkal.Field) lkal.Record {
		fields := []lkal.Field{
			{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
				{Key: "group", Value: lkal.String(work.GroupWork)},
				{Key: "kind", Value: lkal.String(work.KindUnit)},
				{Key: "name", Value: lkal.String(unitObj.Name)},
				{Key: "uid", Value: lkal.String(unitUID)},
				{Key: "generation", Value: lkal.Int(2)},
				{Key: "revision", Value: lkal.Int(11)},
			}}},
			{Key: "spec", Value: lkal.Record{Fields: []lkal.Field{
				{Key: "placement", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "node", Value: lkal.String(nodeName)},
					{Key: "epoch", Value: lkal.Int(3)},
				}}},
			}}},
		}
		if len(statusFields) > 0 {
			fields = append(fields, lkal.Field{Key: "status", Value: lkal.Record{Fields: statusFields}})
		}
		return lkal.Record{Fields: fields}
	}
	toAction := func(ops []patch.Op) controller.Action {
		return controller.Action{
			Kind:      controller.ActionPatchStatus,
			Tenant:    tenantName,
			Object:    unitObj,
			StatusOps: ops,
		}
	}

	// All 7 node-owned status paths + 4 OpTest preconditions on initial write with exit code.
	stAll := lifecycle.InitState(1)
	stAll.Phase = lifecycle.PhaseBackoff
	stAll.RestartCount = 2
	stAll.HasExited = true
	stAll.LastExitCode = 137
	planAll, err := work.PlanNodeStatusPatch(fence, stAll, []string{"main"}, baseLatest())
	if err != nil {
		t.Fatalf("PlanNodeStatusPatch(all): %v", err)
	}
	if planAll.Outcome != work.NodeStatusPlanPatch {
		t.Fatalf("outcome = %v, want NodeStatusPlanPatch", planAll.Outcome)
	}
	if len(planAll.Ops) != 11 {
		t.Fatalf("len(ops) = %d, want 11 (4 OpTest + 7 OpSet): %+v", len(planAll.Ops), planAll.Ops)
	}
	reqAll := toAction(planAll.Ops).ToRequest()
	if len(reqAll.TestPaths) != 4 || len(reqAll.StatusPaths) != 7 {
		t.Fatalf("got TestPaths=%d StatusPaths=%d, want 4 and 7", len(reqAll.TestPaths), len(reqAll.StatusPaths))
	}
	if err := controller.InScope(nodeScope, reqAll); err != nil {
		t.Fatalf("InScope rejected full PlanNodeStatusPatch: %v", err)
	}

	// Clearing lastExitCode emits OpDel on status/lastExitCode and still passes InScope.
	stClear := lifecycle.InitState(1)
	stClear.Phase = lifecycle.PhaseRunning
	planClear, err := work.PlanNodeStatusPatch(fence, stClear, []string{"main"}, baseLatest(
		lkal.Field{Key: "lastExitCode", Value: lkal.Int(137)},
	))
	if err != nil {
		t.Fatalf("PlanNodeStatusPatch(clear): %v", err)
	}
	hasDel := false
	for _, op := range planClear.Ops {
		if op.Kind == patch.OpDel && op.Path == work.NodeStatusPathLastExitCode {
			hasDel = true
		}
	}
	if !hasDel {
		t.Fatalf("expected OpDel on %s in %+v", work.NodeStatusPathLastExitCode, planClear.Ops)
	}
	if err := controller.InScope(nodeScope, toAction(planClear.Ops).ToRequest()); err != nil {
		t.Fatalf("InScope rejected OpDel PlanNodeStatusPatch: %v", err)
	}

	// Negative checks: injecting forbidden OpSet or dropping all mutation ops fails InScope.
	negCases := []struct {
		name string
		ops  []patch.Op
	}{
		{
			name: "inject_spec_placement_node_set",
			ops:  append(slices.Clone(planAll.Ops), patch.Op{Kind: patch.OpSet, Path: work.NodeStatusPathPlacementNode, Value: lkal.String("node-b")}),
		},
		{
			name: "inject_condition_scheduled_set",
			ops:  append(slices.Clone(planAll.Ops), patch.Op{Kind: patch.OpSet, Path: "status/condition/" + work.ConditionScheduled, Value: lkal.Record{}}),
		},
		{
			name: "drop_all_mutation_ops_optest_only",
			ops:  slices.Clone(planAll.Ops[:4]),
		},
	}
	for _, tc := range negCases {
		t.Run(tc.name, func(t *testing.T) {
			err := controller.InScope(nodeScope, toAction(tc.ops).ToRequest())
			if !errors.Is(err, controller.ErrOutOfScope) {
				t.Fatalf("InScope(%s) = %v, want ErrOutOfScope", tc.name, err)
			}
		})
	}
}
