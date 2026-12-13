package controller_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func mustParseRecord(t *testing.T, src string) lkal.Record {
	t.Helper()
	f, err := lkal.Parse("device_test.lkal", []byte("@lkal \"0.1\"\n"+src))
	if err != nil {
		t.Fatalf("lkal.Parse failed: %v\nsource:\n%s", err, src)
	}
	return f.Data()
}

func mustFieldRecord(t *testing.T, rec lkal.Record, key string) lkal.Record {
	t.Helper()
	for _, f := range rec.Fields {
		if f.Key == key {
			sub, ok := f.Value.(lkal.Record)
			if !ok {
				t.Fatalf("field %q is %T, want lkal.Record", key, f.Value)
			}
			return sub
		}
	}
	t.Fatalf("field %q not found in record", key)
	return lkal.Record{}
}

func TestWorkloadUnitScopeElevenRulesAndDisjointness(t *testing.T) {
	wlUnitScope := work.WorkloadUnitScope()
	rules := wlUnitScope.Rules()
	if len(rules) != 12 {
		t.Fatalf("WorkloadUnitScope rule count = %d, want 12: %+v", len(rules), rules)
	}
	want := []struct {
		prefix ownership.Path
		match  ownership.MatchMode
	}{
		{ownership.Path{"spec", "owner"}, ownership.MatchExact},
		{ownership.Path{"spec", "containers"}, ownership.MatchSubtree},
		{ownership.Path{"spec", "runtimeClass"}, ownership.MatchExact},
		{ownership.Path{"spec", "restart"}, ownership.MatchExact},
		{ownership.Path{"spec", "stopGraceMs"}, ownership.MatchExact},
		{ownership.Path{"spec", "backoffBaseMs"}, ownership.MatchExact},
		{ownership.Path{"spec", "backoffMaxMs"}, ownership.MatchExact},
		{ownership.Path{"spec", "backoffResetMs"}, ownership.MatchExact},
		{ownership.Path{"spec", "devices"}, ownership.MatchSubtree},
		{ownership.Path{"spec", "deviceTopology"}, ownership.MatchSubtree},
		{ownership.Path{"spec", "refs"}, ownership.MatchSubtree},
		{ownership.Path{"spec", "ownerUid"}, ownership.MatchExact},
	}
	for i, w := range want {
		got := rules[i]
		if !got.Prefix.Equal(w.prefix) || got.Match != w.match || got.Perms != ownership.PermRegular {
			t.Fatalf("rule[%d] = %+v, want {Prefix:%v Match:%v Perms:PermRegular}", i, got, w.prefix, w.match)
		}
	}

	wlScope := controller.WorkloadControllerScope("acme")
	plScope := controller.UnitPlacementControllerScope("acme")
	if !controller.ScopesDisjoint(wlScope, plScope) {
		t.Fatalf("ScopesDisjoint(workload, unit-placement) = false, want true")
	}

	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "app-0"}
	for _, verb := range []controller.Verb{controller.VerbApply, controller.VerbApplyExact} {
		for _, p := range []ownership.Path{
			{"spec", "devices", "gpu0", "class"},
			{"spec", "devices", "gpu0", "attributes", "memory", "min"},
			{"spec", "devices", "gpu0", "timeSliced", "containers"},
			{"spec", "deviceTopology", "nvlink", "requests"},
			{"spec", "deviceTopology", "nvlink", "level"},
		} {
			req := controller.Request{
				Tenant:    "acme",
				Object:    uObj,
				Entrance:  controller.EntranceSpec,
				Verb:      verb,
				LeafPaths: []ownership.Path{p},
			}
			if err := controller.InScope(wlScope, req); err != nil {
				t.Fatalf("InScope(workload, %s %s) = %v, want nil", verb, p, err)
			}
			if err := controller.InScope(plScope, req); !errors.Is(err, controller.ErrOutOfScope) {
				t.Fatalf("InScope(placement, %s %s) = %v, want ErrOutOfScope", verb, p, err)
			}
		}
	}
	if err := controller.InScope(wlScope, controller.Request{
		Tenant:    "acme",
		Object:    uObj,
		Entrance:  controller.EntranceSpec,
		Verb:      controller.VerbPrune,
		LeafPaths: []ownership.Path{{"spec", "devices", "gpu0", "class"}},
	}); !errors.Is(err, controller.ErrOutOfScope) {
		t.Fatalf("InScope(workload, VerbPrune) = %v, want ErrOutOfScope", err)
	}

	for _, verb := range []controller.Verb{controller.VerbApply, controller.VerbPrune, controller.VerbApplyExact} {
		plDevReq := controller.Request{
			Tenant:    "acme",
			Object:    uObj,
			Entrance:  controller.EntranceSpec,
			Verb:      verb,
			LeafPaths: []ownership.Path{{"spec", "placement", "devices", "gpu0", "forNode"}},
		}
		if err := controller.InScope(plScope, plDevReq); err != nil {
			t.Fatalf("InScope(placement, %s spec/placement/devices/...) = %v, want nil", verb, err)
		}
		if err := controller.InScope(wlScope, plDevReq); !errors.Is(err, controller.ErrOutOfScope) {
			t.Fatalf("InScope(workload, %s spec/placement/devices/...) = %v, want ErrOutOfScope", verb, err)
		}
	}
}

func TestWorkloadReconcileDeviceCarryAndTemplateEquivalent(t *testing.T) {
	devsA := mustParseRecord(t, `
gpu0 {
  class = "gpu"
  count = 1
  container = "main"
}
gpu1 {
  class = "gpu"
  count = 1
  container = "sidecar"
}
`)
	topoA := mustParseRecord(t, `
nvlink {
  requests = ["gpu0", "gpu1"]
  relation = .same
  level = .interconnect
}
`)
	devsB := mustParseRecord(t, `
gpu0 {
  class = "gpu"
  count = 2
  container = "main"
}
gpu1 {
  class = "gpu"
  count = 1
  container = "sidecar"
}
`)
	topoB := mustParseRecord(t, `
nvlink {
  requests = ["gpu0", "gpu1"]
  relation = .same
  level = .numa
}
`)

	containers := map[string]work.ContainerSpec{
		"main":    {Order: 10, Image: "registry.local/app:v1"},
		"sidecar": {Order: 20, Image: "registry.local/sidecar:v1"},
	}
	tmplA := work.UnitTemplate{
		Containers:     containers,
		Devices:        devsA,
		DeviceTopology: topoA,
	}
	if !controller.TemplateEquivalent(tmplA, tmplA) {
		t.Fatalf("TemplateEquivalent(tmplA, tmplA) = false, want true")
	}
	tmplDiffDev := tmplA
	tmplDiffDev.Devices = devsB
	if controller.TemplateEquivalent(tmplA, tmplDiffDev) {
		t.Fatalf("TemplateEquivalent failed to detect Devices change")
	}
	tmplDiffTopo := tmplA
	tmplDiffTopo.DeviceTopology = topoB
	if controller.TemplateEquivalent(tmplA, tmplDiffTopo) {
		t.Fatalf("TemplateEquivalent failed to detect DeviceTopology change")
	}
	tmplNoDev := tmplA
	tmplNoDev.Devices = lkal.Record{}
	tmplNoDev.DeviceTopology = lkal.Record{}
	if controller.TemplateEquivalent(tmplA, tmplNoDev) {
		t.Fatalf("TemplateEquivalent failed to detect removal of Devices/DeviceTopology")
	}

	acts, err := controller.ReconcileWorkload(controller.WorkloadSnapshot{
		Tenant:       "acme",
		WorkloadName: "trainer",
		Workload: &controller.WorkloadItem{
			Name:       "trainer",
			UID:        "11111111-1111-4111-8111-111111111111",
			Generation: 1,
			Revision:   1,
			Spec: work.WorkloadSpec{
				Replicas: 1,
				Template: tmplA,
			},
		},
	})
	if err != nil {
		t.Fatalf("ReconcileWorkload: %v", err)
	}
	if len(acts) < 1 || acts[0].Kind != controller.ActionApply || acts[0].Spec == nil {
		t.Fatalf("expected initial ActionApply with Spec, got %+v", acts)
	}
	decoded, err := work.DecodeUnitSpec(*acts[0].Spec)
	if err != nil {
		t.Fatalf("DecodeUnitSpec: %v", err)
	}
	if !lkal.Equal(decoded.Devices, devsA) {
		t.Fatalf("carried Devices mismatch: got %v, want %v", decoded.Devices, devsA)
	}
	if !lkal.Equal(decoded.DeviceTopology, topoA) {
		t.Fatalf("carried DeviceTopology mismatch: got %v, want %v", decoded.DeviceTopology, topoA)
	}
}

func TestWorkloadReconcileDeviceRetirementDetection(t *testing.T) {
	containers := map[string]work.ContainerSpec{
		"main":    {Order: 10, Image: "registry.local/app:v1"},
		"sidecar": {Order: 20, Image: "registry.local/sidecar:v1"},
	}

	cases := []struct {
		name     string
		curDev   string
		curTopo  string
		desDev   string
		desTopo  string
		wantKind controller.ActionKind
	}{
		{
			name: "remove-one-request",
			curDev: `
gpu0 { class = "gpu", container = "main" }
gpu1 { class = "gpu", container = "sidecar" }
`,
			desDev:   `gpu0 { class = "gpu", container = "main" }`,
			wantKind: controller.ActionApplyExact,
		},
		{
			name:     "remove-all-devices",
			curDev:   `gpu0 { class = "gpu", container = "main" }`,
			desDev:   ``,
			wantKind: controller.ActionApplyExact,
		},
		{
			name: "remove-topology-constraint",
			curDev: `
gpu0 { class = "gpu", container = "main" }
gpu1 { class = "gpu", container = "sidecar" }
`,
			curTopo: `nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .numa }`,
			desDev: `
gpu0 { class = "gpu", container = "main" }
gpu1 { class = "gpu", container = "sidecar" }
`,
			desTopo:  ``,
			wantKind: controller.ActionApplyExact,
		},
		{
			name: "remove-entire-attributes",
			curDev: `
gpu0 {
  class = "gpu"
  container = "main"
  attributes {
    model { type = .string, equals = "a100" }
  }
}
`,
			desDev:   `gpu0 { class = "gpu", container = "main" }`,
			wantKind: controller.ActionApplyExact,
		},
		{
			name: "remove-single-attribute-entry",
			curDev: `
gpu0 {
  class = "gpu"
  container = "main"
  attributes {
    model { type = .string, equals = "a100" }
    mem { type = .bytes, min = 40Gi }
  }
}
`,
			desDev: `
gpu0 {
  class = "gpu"
  container = "main"
  attributes {
    model { type = .string, equals = "a100" }
  }
}
`,
			wantKind: controller.ActionApplyExact,
		},
		{
			name:     "remove-profile",
			curDev:   `gpu0 { class = "gpu", profile = "1g.10gb", container = "main" }`,
			desDev:   `gpu0 { class = "gpu", container = "main" }`,
			wantKind: controller.ActionApplyExact,
		},
		{
			name: "switch-profile-to-slice",
			curDev: `
gpu0 { class = "gpu", profile = "1g.10gb", container = "main" }
`,
			desDev: `
gpu0 { class = "gpu", slice { memory = 10Gi }, container = "main" }
`,
			wantKind: controller.ActionApplyExact,
		},
		{
			name:     "remove-slice",
			curDev:   `gpu0 { class = "gpu", slice { memory = 10Gi, compute = 0.5 }, container = "main" }`,
			desDev:   `gpu0 { class = "gpu", container = "main" }`,
			wantKind: controller.ActionApplyExact,
		},
		{
			name:     "remove-slice-memory",
			curDev:   `gpu0 { class = "gpu", slice { memory = 10Gi, compute = 0.5 }, container = "main" }`,
			desDev:   `gpu0 { class = "gpu", slice { compute = 0.5 }, container = "main" }`,
			wantKind: controller.ActionApplyExact,
		},
		{
			name:     "remove-slice-compute",
			curDev:   `gpu0 { class = "gpu", slice { memory = 10Gi, compute = 0.5 }, container = "main" }`,
			desDev:   `gpu0 { class = "gpu", slice { memory = 10Gi }, container = "main" }`,
			wantKind: controller.ActionApplyExact,
		},
		{
			name: "switch-container-to-timeSliced",
			curDev: `
gpu0 { class = "gpu", container = "main" }
`,
			desDev: `
gpu0 { class = "gpu", timeSliced { maxClients = 4, containers = ["main", "sidecar"] } }
`,
			wantKind: controller.ActionApplyExact,
		},
		{
			name: "switch-timeSliced-to-fractional",
			curDev: `
gpu0 { class = "gpu", timeSliced { maxClients = 4, containers = ["main", "sidecar"] } }
`,
			desDev: `
gpu0 { class = "gpu", fractional { share = 0.5, containers = ["main", "sidecar"] } }
`,
			wantKind: controller.ActionApplyExact,
		},
		{
			name: "switch-fractional-to-container",
			curDev: `
gpu0 { class = "gpu", fractional { share = 0.5, containers = ["main", "sidecar"] } }
`,
			desDev: `
gpu0 { class = "gpu", container = "main" }
`,
			wantKind: controller.ActionApplyExact,
		},
		{
			name: "additive-update-uses-apply-exact",
			curDev: `
gpu0 { class = "gpu", count = 1, container = "main" }
`,
			desDev: `
gpu0 {
  class = "gpu"
  count = 2
  container = "main"
  attributes {
    model { type = .string, equals = "h100" }
  }
}
gpu1 { class = "gpu", container = "sidecar" }
`,
			desTopo:  `nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .numa }`,
			wantKind: controller.ActionApplyExact,
		},
	}

	ownerRef := lkal.Ref{work.QualifiedWorkload, "app"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var curDevRec, curTopoRec, desDevRec, desTopoRec lkal.Record
			if tc.curDev != "" {
				curDevRec = mustParseRecord(t, tc.curDev)
			}
			if tc.curTopo != "" {
				curTopoRec = mustParseRecord(t, tc.curTopo)
			}
			if tc.desDev != "" {
				desDevRec = mustParseRecord(t, tc.desDev)
			}
			if tc.desTopo != "" {
				desTopoRec = mustParseRecord(t, tc.desTopo)
			}

			curUnit := controller.UnitItem{
				Name:       "app-0",
				UID:        "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
				Generation: 1,
				Revision:   5,
				Spec: work.UnitSpec{
					Owner:          ownerRef,
					OwnerUID:       "11111111-1111-4111-8111-111111111111",
					Containers:     containers,
					Devices:        curDevRec,
					DeviceTopology: curTopoRec,
				},
			}
			acts, err := controller.ReconcileWorkload(controller.WorkloadSnapshot{
				Tenant:       "acme",
				WorkloadName: "app",
				Workload: &controller.WorkloadItem{
					Name:       "app",
					UID:        "11111111-1111-4111-8111-111111111111",
					Generation: 2,
					Revision:   6,
					Spec: work.WorkloadSpec{
						Replicas: 1,
						Template: work.UnitTemplate{
							Containers:     containers,
							Devices:        desDevRec,
							DeviceTopology: desTopoRec,
						},
					},
				},
				Units: []controller.UnitItem{curUnit},
			})
			if err != nil {
				t.Fatalf("ReconcileWorkload: %v", err)
			}
			if len(acts) == 0 {
				t.Fatalf("expected unit action %s, got 0 actions", tc.wantKind)
			}
			if acts[0].Kind != tc.wantKind {
				t.Fatalf("unit action kind = %s, want %s", acts[0].Kind, tc.wantKind)
			}
		})
	}
}

func TestPlacementReconcileDeviceUnsupportedAndEvictionPrune(t *testing.T) {
	devRec := mustParseRecord(t, `gpu0 { class = "gpu", container = "main" }`)
	gpuReq := mustParseRecord(t, `class = "gpu", container = "main"`)
	readyNodes := []work.NodeCandidate{
		{Name: "node-a", State: detector.StateReady},
		{Name: "node-b", State: detector.StateReady},
	}

	t.Run("UnplacedWithDevicesNeverPlaces", func(t *testing.T) {
		acts, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
			Tenant: "acme",
			Unit: controller.UnitItem{
				Name:       "gpu-app-0",
				Generation: 1,
				Revision:   3,
				Spec: work.UnitSpec{
					Owner:      lkal.Ref{work.QualifiedWorkload, "gpu-app"},
					Containers: singleContainer("registry.local/app:v1"),
					Devices:    devRec,
				},
			},
			Nodes: readyNodes,
		})
		if err != nil {
			t.Fatalf("ReconcilePlacement: %v", err)
		}
		if len(acts) != 1 {
			t.Fatalf("actions len = %d, want 1 (PatchStatus only): %+v", len(acts), acts)
		}
		if acts[0].Kind != controller.ActionPatchStatus {
			t.Fatalf("action[0].Kind = %s, want PatchStatus (no Apply/Prune)", acts[0].Kind)
		}
		if len(acts[0].StatusOps) != 1 || acts[0].StatusOps[0].Path != "status/condition/Scheduled" {
			t.Fatalf("unexpected StatusOps: %+v", acts[0].StatusOps)
		}
		condRec, ok := acts[0].StatusOps[0].Value.(lkal.Record)
		if !ok {
			t.Fatalf("Scheduled op value is %T, want lkal.Record", acts[0].StatusOps[0].Value)
		}
		wantCond := lkal.Record{Fields: []lkal.Field{
			{Key: "state", Value: lkal.Enum("false")},
			{Key: "reason", Value: lkal.String("DeviceSchedulingUnsupported")},
		}}
		if !lkal.Equal(condRec, wantCond) {
			t.Fatalf("Scheduled condition = %v, want %v", condRec, wantCond)
		}

		// Settled state produces 0 actions and PlacementRank == 0.
		settledUnit := controller.UnitItem{
			Name:       "gpu-app-0",
			Generation: 1,
			Revision:   4,
			Spec: work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "gpu-app"},
				Containers: singleContainer("registry.local/app:v1"),
				Devices:    devRec,
			},
			Status: work.UnitStatus{
				Conditions: map[string]work.Condition{
					work.ConditionScheduled: {State: "false", Reason: "DeviceSchedulingUnsupported"},
				},
			},
			HasStatus: true,
		}
		settledActs, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
			Tenant: "acme",
			Unit:   settledUnit,
			Nodes:  readyNodes,
		})
		if err != nil {
			t.Fatalf("settled ReconcilePlacement: %v", err)
		}
		if len(settledActs) != 0 {
			t.Fatalf("settled actions = %+v, want 0", settledActs)
		}
		if r := controller.PlacementRank(readyNodes, []controller.UnitItem{settledUnit}); r != 0 {
			t.Fatalf("PlacementRank(settled device unit) = %d, want 0", r)
		}
	})

	t.Run("EvictionOfPlacedDeviceUnitPrunesWholePlacement", func(t *testing.T) {
		evictNodes := []work.NodeCandidate{
			{Name: "node-a", State: detector.StateNotReady, Evictable: true},
			{Name: "node-b", State: detector.StateReady},
		}
		acts, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
			Tenant: "acme",
			Unit: controller.UnitItem{
				Name:       "gpu-app-0",
				Generation: 1,
				Revision:   7,
				Spec: work.UnitSpec{
					Owner:      lkal.Ref{work.QualifiedWorkload, "gpu-app"},
					Containers: singleContainer("registry.local/app:v1"),
					Devices:    devRec,
					Placement: &work.Placement{
						Node:  "node-a",
						Epoch: 1,
						Devices: map[string]work.DeviceAllocation{
							"gpu0": {ForNode: "node-a", ForRequest: gpuReq, IDs: []string{"gpu-0"}},
						},
					},
				},
			},
			Nodes: evictNodes,
		})
		if err != nil {
			t.Fatalf("ReconcilePlacement eviction: %v", err)
		}
		if len(acts) != 2 {
			t.Fatalf("actions len = %d, want 2 (Prune + PatchStatus): %+v", len(acts), acts)
		}
		if acts[0].Kind != controller.ActionPrune || acts[0].Spec == nil || len(acts[0].Spec.Fields) != 0 {
			t.Fatalf("action[0] = %+v, want ActionPrune with empty spec", acts[0])
		}
		if acts[1].Kind != controller.ActionPatchStatus || len(acts[1].StatusOps) != 2 {
			t.Fatalf("action[1] = %+v, want ActionPatchStatus with Scheduled and Evicted", acts[1])
		}
		wantSched := lkal.Record{Fields: []lkal.Field{
			{Key: "state", Value: lkal.Enum("false")},
			{Key: "reason", Value: lkal.String("DeviceSchedulingUnsupported")},
		}}
		wantEvict := lkal.Record{Fields: []lkal.Field{
			{Key: "state", Value: lkal.Enum("true")},
			{Key: "reason", Value: lkal.String("NodeEvicted")},
		}}
		if !lkal.Equal(acts[1].StatusOps[0].Value, wantSched) {
			t.Fatalf("Scheduled op = %v, want %v", acts[1].StatusOps[0].Value, wantSched)
		}
		if !lkal.Equal(acts[1].StatusOps[1].Value, wantEvict) {
			t.Fatalf("Evicted op = %v, want %v", acts[1].StatusOps[1].Value, wantEvict)
		}
	})

	t.Run("EvictionOfUnitWithStalePlacementDevicesPrunesViaObjects", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 9601)
		tc.addReadyNode(t, "node-a")
		tc.addReadyNode(t, "node-b")

		// Admin creates a unit already carrying spec/devices and spec/placement/devices on node-a.
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "gpu-evict-0"}
		uSpec, err := work.EncodeUnitSpec(work.UnitSpec{
			Containers: map[string]work.ContainerSpec{
				"main": {Order: 10, Image: "registry.local/app:v1"},
			},
			Devices: devRec,
			Placement: &work.Placement{
				Node:  "node-a",
				Epoch: 1,
				Devices: map[string]work.DeviceAllocation{
					"gpu0": {ForNode: "node-a", ForRequest: gpuReq, IDs: []string{"gpu-0"}},
				},
			},
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		// Placement controller writes placement so placement owns spec/placement/** leaves.
		uSpecNoPlacement, err := work.EncodeUnitSpec(work.UnitSpec{
			Containers: map[string]work.ContainerSpec{
				"main": {Order: 10, Image: "registry.local/app:v1"},
			},
			Devices: devRec,
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec(no placement): %v", err)
		}
		created, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpecNoPlacement), resource.ApplyOptions{CreateOnly: true})
		if err != nil {
			t.Fatalf("Apply(create unit): %v", err)
		}
		pOnly := lkal.Record{Fields: []lkal.Field{{Key: "placement", Value: mustFieldRecord(t, uSpec, "placement")}}}
		if _, err := tc.objects.Apply(ctx, pPlacement, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(created.Object), pOnly), resource.ApplyOptions{}); err != nil {
			t.Fatalf("Apply(placement with devices): %v", err)
		}

		// Mark node-a evictable while node-b stays Ready.
		tc.markNodeEvictable(t, "node-a", 2)

		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.UnitPlacementControllerScope("acme"),
			Principal: pPlacement,
			Backend:   tc.backend,
			Clock:     tc.clock,
			Rand:      tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient(placement): %v", err)
		}
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "gpu-evict-0"); err != nil {
			t.Fatalf("ExecutePlacementReconcile: %v", err)
		}

		got, err := tc.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("Get unit after eviction: %v", err)
		}
		gotSpec, err := work.DecodeUnitSpec(mustFieldRecord(t, got, "spec"))
		if err != nil {
			t.Fatalf("DecodeUnitSpec after eviction: %v", err)
		}
		if gotSpec.Placement != nil {
			t.Fatalf("expected whole spec/placement pruned, got %+v", gotSpec.Placement)
		}
		gotStatus, err := work.DecodeUnitStatus(mustFieldRecord(t, got, "status"))
		if err != nil {
			t.Fatalf("DecodeUnitStatus after eviction: %v", err)
		}
		sched := gotStatus.Conditions[work.ConditionScheduled]
		if sched.State != "false" || sched.Reason != "DeviceSchedulingUnsupported" {
			t.Fatalf("Scheduled condition = %+v, want {false DeviceSchedulingUnsupported}", sched)
		}
		evict := gotStatus.Conditions[work.ConditionEvicted]
		if evict.State != "true" || evict.Reason != "NodeEvicted" {
			t.Fatalf("Evicted condition = %+v, want {true NodeEvicted}", evict)
		}
	})
}

func TestWorkloadPreApplyExactRenameFailClosedL512(t *testing.T) {
	ctx := context.Background()

	t.Run("RenameReferencedRequestConvergesInOneApplyExact", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 9602)
		fb := &faultBackend{Backend: tc.backend}
		wlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.WorkloadControllerScope("acme"),
			Principal: pWorkload,
			Backend:   fb,
			Clock:     tc.clock,
			Rand:      tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}

		containers := map[string]work.ContainerSpec{
			"main":    {Order: 10, Image: "registry.local/app:v1"},
			"sidecar": {Order: 20, Image: "registry.local/sidecar:v1"},
		}
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "topo-app"}
		initSpec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 1,
			Template: work.UnitTemplate{
				Containers: containers,
				Devices: mustParseRecord(t, `
gpu0 { class = "gpu", container = "main" }
gpu1 { class = "gpu", container = "sidecar" }
`),
				DeviceTopology: mustParseRecord(t, `
nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .numa }
`),
			},
		})
		if err != nil {
			t.Fatalf("EncodeWorkloadSpec(init): %v", err)
		}
		if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, initSpec)); err != nil {
			t.Fatalf("Create workload: %v", err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "topo-app"); err != nil {
			t.Fatalf("initial ExecuteWorkloadReconcile: %v", err)
		}

		// Rename referenced device request gpu0 -> gpu2 and update topology to match in one atomic step.
		updatedSpec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 1,
			Template: work.UnitTemplate{
				Containers: containers,
				Devices: mustParseRecord(t, `
gpu2 { class = "gpu", container = "main" }
gpu1 { class = "gpu", container = "sidecar" }
`),
				DeviceTopology: mustParseRecord(t, `
nvlink { requests = ["gpu2", "gpu1"], relation = .same, level = .numa }
`),
			},
		})
		if err != nil {
			t.Fatalf("EncodeWorkloadSpec(updated): %v", err)
		}
		curWl, err := tc.objects.Get(ctx, wlObj)
		if err != nil {
			t.Fatalf("Get workload before update: %v", err)
		}
		if _, err := tc.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(curWl), updatedSpec)); err != nil {
			t.Fatalf("Update workload: %v", err)
		}

		fb.applyCalls = 0
		fb.pruneCalls = 0
		fb.applyExactCalls = 0
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "topo-app"); err != nil {
			t.Fatalf("ExecuteWorkloadReconcile failed on ApplyExact request rename: %v", err)
		}
		if fb.applyExactCalls != 1 || fb.applyCalls != 0 || fb.pruneCalls != 0 {
			t.Fatalf("write calls = (apply=%d prune=%d applyExact=%d), want (0, 0, 1)", fb.applyCalls, fb.pruneCalls, fb.applyExactCalls)
		}
		uDoc, err := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "topo-app-0"})
		if err != nil {
			t.Fatalf("Get unit: %v", err)
		}
		uItem, err := controller.DecodeUnitItem(uDoc)
		if err != nil {
			t.Fatalf("DecodeUnitItem: %v", err)
		}
		wlAfter, _ := tc.objects.Get(ctx, wlObj)
		wlItem, _ := controller.DecodeWorkloadItem(wlAfter)
		if !controller.TemplateEquivalent(wlItem.Spec.Template, uItem.Spec.UnitTemplate()) {
			t.Fatalf("unit template did not converge: got %+v, want %+v", uItem.Spec.UnitTemplate(), wlItem.Spec.Template)
		}
		if r := controller.WorkloadSpecRank(controller.DesiredWorkload{Name: wlItem.Name, UID: wlItem.UID, Generation: wlItem.Generation, Spec: wlItem.Spec}, []controller.UnitItem{uItem}); r != 0 {
			t.Fatalf("WorkloadSpecRank after 1-step rename = %d, want 0", r)
		}
	})

	t.Run("RenameReferencedContainerConvergesInOneApplyExact", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 9603)
		fb := &faultBackend{Backend: tc.backend}
		wlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.WorkloadControllerScope("acme"),
			Principal: pWorkload,
			Backend:   fb,
			Clock:     tc.clock,
			Rand:      tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}

		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "ctr-app"}
		initSpec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 1,
			Template: work.UnitTemplate{
				Containers: map[string]work.ContainerSpec{
					"main":    {Order: 10, Image: "registry.local/app:v1"},
					"sidecar": {Order: 20, Image: "registry.local/sidecar:v1"},
				},
				Devices: mustParseRecord(t, `gpu0 { class = "gpu", container = "main" }`),
			},
		})
		if err != nil {
			t.Fatalf("EncodeWorkloadSpec(init): %v", err)
		}
		if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, initSpec)); err != nil {
			t.Fatalf("Create workload: %v", err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "ctr-app"); err != nil {
			t.Fatalf("initial ExecuteWorkloadReconcile: %v", err)
		}

		// Rename referenced container main -> worker (reusing order=10) and update device request ref.
		updatedSpec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 1,
			Template: work.UnitTemplate{
				Containers: map[string]work.ContainerSpec{
					"worker":  {Order: 10, Image: "registry.local/app:v1"},
					"sidecar": {Order: 20, Image: "registry.local/sidecar:v1"},
				},
				Devices: mustParseRecord(t, `gpu0 { class = "gpu", container = "worker" }`),
			},
		})
		if err != nil {
			t.Fatalf("EncodeWorkloadSpec(updated): %v", err)
		}
		curWl, err := tc.objects.Get(ctx, wlObj)
		if err != nil {
			t.Fatalf("Get workload before update: %v", err)
		}
		if _, err := tc.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(curWl), updatedSpec)); err != nil {
			t.Fatalf("Update workload: %v", err)
		}

		fb.applyCalls = 0
		fb.pruneCalls = 0
		fb.applyExactCalls = 0
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "ctr-app"); err != nil {
			t.Fatalf("ExecuteWorkloadReconcile failed on ApplyExact container rename: %v", err)
		}
		if fb.applyExactCalls != 1 || fb.applyCalls != 0 || fb.pruneCalls != 0 {
			t.Fatalf("write calls = (apply=%d prune=%d applyExact=%d), want (0, 0, 1)", fb.applyCalls, fb.pruneCalls, fb.applyExactCalls)
		}
		uDoc, err := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "ctr-app-0"})
		if err != nil {
			t.Fatalf("Get unit: %v", err)
		}
		uItem, err := controller.DecodeUnitItem(uDoc)
		if err != nil {
			t.Fatalf("DecodeUnitItem: %v", err)
		}
		if _, hasMain := uItem.Spec.Containers["main"]; hasMain {
			t.Fatalf("retired container main still present: %+v", uItem.Spec.Containers)
		}
		if _, hasWorker := uItem.Spec.Containers["worker"]; !hasWorker {
			t.Fatalf("new container worker missing: %+v", uItem.Spec.Containers)
		}
		wlAfter, _ := tc.objects.Get(ctx, wlObj)
		wlItem, _ := controller.DecodeWorkloadItem(wlAfter)
		if r := controller.WorkloadSpecRank(controller.DesiredWorkload{Name: wlItem.Name, UID: wlItem.UID, Generation: wlItem.Generation, Spec: wlItem.Spec}, []controller.UnitItem{uItem}); r != 0 {
			t.Fatalf("WorkloadSpecRank after 1-step container rename = %d, want 0", r)
		}
	})
}

func TestPlacementReconcileOrphanAllocationsOnEvictedNode(t *testing.T) {
	evictNodes := []work.NodeCandidate{
		{Name: "node-a", State: detector.StateNotReady, Evictable: true},
		{Name: "node-b", State: detector.StateReady},
	}
	baseUnit := controller.UnitItem{
		Name:       "orphan-app-0",
		Generation: 2,
		Revision:   9,
		Spec: work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "orphan-app"},
			Containers: singleContainer("registry.local/app:v1"),
			Placement: &work.Placement{
				Node:  "node-a",
				Epoch: 1,
				Devices: map[string]work.DeviceAllocation{
					"gpu0": {ForNode: "node-a", ForRequest: mustParseRecord(t, `class = "gpu", container = "main"`), IDs: []string{"gpu-0"}},
				},
			},
		},
	}

	t.Run("ReconcilePrunesWholePlacement", func(t *testing.T) {
		acts, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
			Tenant: "acme",
			Unit:   baseUnit,
			Nodes:  evictNodes,
		})
		if err != nil {
			t.Fatalf("ReconcilePlacement: %v", err)
		}
		if len(acts) != 2 {
			t.Fatalf("actions len = %d, want 2 (Prune + PatchStatus): %+v", len(acts), acts)
		}
		if acts[0].Kind != controller.ActionPrune || acts[0].Spec == nil || len(acts[0].Spec.Fields) != 0 {
			t.Fatalf("action[0] = %+v, want ActionPrune with empty spec", acts[0])
		}
		if acts[1].Kind != controller.ActionPatchStatus || len(acts[1].StatusOps) != 2 {
			t.Fatalf("action[1] = %+v, want ActionPatchStatus with Scheduled and Evicted", acts[1])
		}
		wantSched := lkal.Record{Fields: []lkal.Field{
			{Key: "state", Value: lkal.Enum("false")},
			{Key: "reason", Value: lkal.String("Unschedulable")},
		}}
		wantEvict := lkal.Record{Fields: []lkal.Field{
			{Key: "state", Value: lkal.Enum("true")},
			{Key: "reason", Value: lkal.String("NodeEvicted")},
		}}
		if acts[1].StatusOps[0].Path != "status/condition/Scheduled" || !lkal.Equal(acts[1].StatusOps[0].Value, wantSched) {
			t.Fatalf("Scheduled op = %+v, want %v", acts[1].StatusOps[0], wantSched)
		}
		if acts[1].StatusOps[1].Path != "status/condition/Evicted" || !lkal.Equal(acts[1].StatusOps[1].Value, wantEvict) {
			t.Fatalf("Evicted op = %+v, want %v", acts[1].StatusOps[1], wantEvict)
		}
	})

	t.Run("RankMatchesPruneConditions", func(t *testing.T) {
		uPruneConds := baseUnit
		uPruneConds.HasStatus = true
		uPruneConds.Status = work.UnitStatus{
			Conditions: map[string]work.Condition{
				work.ConditionScheduled: {State: "false", Reason: "Unschedulable"},
				work.ConditionEvicted:   {State: "true", Reason: "NodeEvicted"},
			},
		}
		if got := controller.PlacementSpecRank(evictNodes, []controller.UnitItem{uPruneConds}); got != 2 {
			t.Fatalf("PlacementSpecRank(prune conds) = %d, want 2", got)
		}
		if got := controller.PlacementStatusRank(evictNodes, []controller.UnitItem{uPruneConds}); got != 0 {
			t.Fatalf("PlacementStatusRank(prune conds) = %d, want 0", got)
		}
		if got := controller.PlacementRank(evictNodes, []controller.UnitItem{uPruneConds}); got != 2 {
			t.Fatalf("PlacementRank(prune conds) = %d, want 2", got)
		}

		uReassignConds := baseUnit
		uReassignConds.HasStatus = true
		uReassignConds.Status = work.UnitStatus{
			Conditions: map[string]work.Condition{
				work.ConditionScheduled: {State: "true", Reason: "Placed"},
				work.ConditionEvicted:   {State: "true", Reason: "ReassignedAfterEviction"},
			},
		}
		if got := controller.PlacementStatusRank(evictNodes, []controller.UnitItem{uReassignConds}); got != 1 {
			t.Fatalf("PlacementStatusRank(reassign conds) = %d, want 1", got)
		}
		if got := controller.PlacementRank(evictNodes, []controller.UnitItem{uReassignConds}); got != 3 {
			t.Fatalf("PlacementRank(reassign conds) = %d, want 3", got)
		}
	})
}

func TestPlacementReconcileDeviceAllocations(t *testing.T) {
	readyNodes := []work.NodeCandidate{
		{Name: "node-a", State: detector.StateReady},
		{Name: "node-b", State: detector.StateReady},
	}
	ownerRef := lkal.Ref{work.QualifiedWorkload, "gpu-app"}
	containers := map[string]work.ContainerSpec{
		"main":    {Order: 10, Image: "registry.local/app:v1"},
		"sidecar": {Order: 20, Image: "registry.local/sidecar:v1"},
	}

	reqGPU0 := mustParseRecord(t, `class = "gpu", count = 1, container = "main"`)
	reqGPU1 := mustParseRecord(t, `class = "gpu", count = 1, container = "sidecar"`)

	devsGPU0 := mustParseRecord(t, `gpu0 { class = "gpu", count = 1, container = "main" }`)
	devsGPU0Count2 := mustParseRecord(t, `gpu0 { class = "gpu", count = 2, container = "main" }`)
	devsBoth := mustParseRecord(t, `
gpu0 { class = "gpu", count = 1, container = "main" }
gpu1 { class = "gpu", count = 1, container = "sidecar" }
`)
	topoInterconnect := mustParseRecord(t, `nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .interconnect }`)
	topoNUMA := mustParseRecord(t, `nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .numa }`)

	wantUnsupported := lkal.Record{Fields: []lkal.Field{
		{Key: "state", Value: lkal.Enum("false")},
		{Key: "reason", Value: lkal.String("DeviceSchedulingUnsupported")},
	}}
	wantPlaced := lkal.Record{Fields: []lkal.Field{
		{Key: "state", Value: lkal.Enum("true")},
		{Key: "reason", Value: lkal.String("Placed")},
	}}
	wantHealthy := lkal.Record{Fields: []lkal.Field{
		{Key: "state", Value: lkal.Enum("false")},
		{Key: "reason", Value: lkal.String("Healthy")},
	}}

	placedStatus := work.UnitStatus{
		Conditions: map[string]work.Condition{
			work.ConditionScheduled: {State: "true", Reason: "Placed"},
			work.ConditionEvicted:   {State: "false", Reason: "Healthy"},
		},
	}

	assertWholePruneD2 := func(t *testing.T, u controller.UnitItem) {
		t.Helper()
		acts, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
			Tenant: "acme",
			Unit:   u,
			Nodes:  readyNodes,
		})
		if err != nil {
			t.Fatalf("ReconcilePlacement: %v", err)
		}
		if len(acts) != 2 {
			t.Fatalf("actions len = %d, want 2 (Prune + PatchStatus): %+v", len(acts), acts)
		}
		plScope := controller.UnitPlacementControllerScope("acme")
		for i, a := range acts {
			if err := controller.InScope(plScope, a.ToRequest()); err != nil {
				t.Fatalf("action[%d] out of scope: %v", i, err)
			}
		}
		if acts[0].Kind != controller.ActionPrune || acts[0].Spec == nil || len(acts[0].Spec.Fields) != 0 {
			t.Fatalf("action[0] = %+v, want whole ActionPrune with empty spec", acts[0])
		}
		if acts[1].Kind != controller.ActionPatchStatus || len(acts[1].StatusOps) != 1 {
			t.Fatalf("action[1] = %+v, want ActionPatchStatus with Scheduled only", acts[1])
		}
		if acts[1].StatusOps[0].Path != "status/condition/Scheduled" || !lkal.Equal(acts[1].StatusOps[0].Value, wantUnsupported) {
			t.Fatalf("Scheduled op = %+v, want %v", acts[1].StatusOps[0], wantUnsupported)
		}
	}

	t.Run("A_PlacedWithoutDevicesThenRequestAddedWholePrune", func(t *testing.T) {
		u := controller.UnitItem{
			Name:       "gpu-app-0",
			Generation: 2,
			Revision:   10,
			Spec: work.UnitSpec{
				Owner:      ownerRef,
				Containers: containers,
				Devices:    devsGPU0,
				Placement:  &work.Placement{Node: "node-a", Epoch: 1},
			},
			Status:    placedStatus,
			HasStatus: true,
		}
		assertWholePruneD2(t, u)
	})

	t.Run("B_CompleteCurrentAllocationsNoSpecAction", func(t *testing.T) {
		u := controller.UnitItem{
			Name:       "gpu-app-0",
			Generation: 2,
			Revision:   10,
			Spec: work.UnitSpec{
				Owner:          ownerRef,
				Containers:     containers,
				Devices:        devsBoth,
				DeviceTopology: topoInterconnect,
				Placement: &work.Placement{
					Node:        "node-a",
					Epoch:       1,
					ForTopology: topoInterconnect,
					Devices: map[string]work.DeviceAllocation{
						"gpu0": {ForNode: "node-a", ForRequest: reqGPU0, IDs: []string{"gpu-0"}},
						"gpu1": {ForNode: "node-a", ForRequest: reqGPU1, IDs: []string{"gpu-1"}},
					},
				},
			},
		}
		acts, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
			Tenant: "acme",
			Unit:   u,
			Nodes:  readyNodes,
		})
		if err != nil {
			t.Fatalf("ReconcilePlacement: %v", err)
		}
		if len(acts) != 1 || acts[0].Kind != controller.ActionPatchStatus {
			t.Fatalf("actions = %+v, want single ActionPatchStatus", acts)
		}
		if len(acts[0].StatusOps) != 2 || !lkal.Equal(acts[0].StatusOps[0].Value, wantPlaced) || !lkal.Equal(acts[0].StatusOps[1].Value, wantHealthy) {
			t.Fatalf("StatusOps = %+v, want Placed + Healthy", acts[0].StatusOps)
		}

		u.Status = placedStatus
		u.HasStatus = true
		settledActs, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
			Tenant: "acme",
			Unit:   u,
			Nodes:  readyNodes,
		})
		if err != nil {
			t.Fatalf("settled ReconcilePlacement: %v", err)
		}
		if len(settledActs) != 0 {
			t.Fatalf("settled actions = %+v, want 0", settledActs)
		}
		if r := controller.PlacementRank(readyNodes, []controller.UnitItem{u}); r != 0 {
			t.Fatalf("PlacementRank(complete current) = %d, want 0", r)
		}
	})

	t.Run("C_StaleForRequestWholePrune", func(t *testing.T) {
		u := controller.UnitItem{
			Name:       "gpu-app-0",
			Generation: 3,
			Revision:   11,
			Spec: work.UnitSpec{
				Owner:      ownerRef,
				Containers: containers,
				Devices:    devsGPU0Count2,
				Placement: &work.Placement{
					Node:  "node-a",
					Epoch: 1,
					Devices: map[string]work.DeviceAllocation{
						"gpu0": {ForNode: "node-a", ForRequest: reqGPU0, IDs: []string{"gpu-0"}},
					},
				},
			},
			Status:    placedStatus,
			HasStatus: true,
		}
		assertWholePruneD2(t, u)
	})

	t.Run("D_ForNodeMismatchWholePrune", func(t *testing.T) {
		u := controller.UnitItem{
			Name:       "gpu-app-0",
			Generation: 2,
			Revision:   12,
			Spec: work.UnitSpec{
				Owner:      ownerRef,
				Containers: containers,
				Devices:    devsGPU0,
				Placement: &work.Placement{
					Node:  "node-a",
					Epoch: 1,
					Devices: map[string]work.DeviceAllocation{
						"gpu0": {ForNode: "node-b", ForRequest: reqGPU0, IDs: []string{"gpu-0"}},
					},
				},
			},
			Status:    placedStatus,
			HasStatus: true,
		}
		assertWholePruneD2(t, u)
	})

	t.Run("E_ForTopologyDifferentOrMissingWholePrune", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			forTopo lkal.Record
		}{
			{name: "different", forTopo: topoNUMA},
			{name: "missing", forTopo: lkal.Record{}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				u := controller.UnitItem{
					Name:       "gpu-app-0",
					Generation: 2,
					Revision:   13,
					Spec: work.UnitSpec{
						Owner:          ownerRef,
						Containers:     containers,
						Devices:        devsBoth,
						DeviceTopology: topoInterconnect,
						Placement: &work.Placement{
							Node:        "node-a",
							Epoch:       1,
							ForTopology: tc.forTopo,
							Devices: map[string]work.DeviceAllocation{
								"gpu0": {ForNode: "node-a", ForRequest: reqGPU0, IDs: []string{"gpu-0"}},
								"gpu1": {ForNode: "node-a", ForRequest: reqGPU1, IDs: []string{"gpu-1"}},
							},
						},
					},
					Status:    placedStatus,
					HasStatus: true,
				}
				assertWholePruneD2(t, u)
			})
		}
	})

	t.Run("F_OrphanKeyPlusCurrentRequestPartialPrune", func(t *testing.T) {
		u := controller.UnitItem{
			Name:       "gpu-app-0",
			Generation: 3,
			Revision:   14,
			Spec: work.UnitSpec{
				Owner:      ownerRef,
				Containers: containers,
				Devices:    devsGPU0,
				Placement: &work.Placement{
					Node:  "node-a",
					Epoch: 2,
					Devices: map[string]work.DeviceAllocation{
						"gpu0": {ForNode: "node-a", ForRequest: reqGPU0, IDs: []string{"gpu-0"}},
						"gpu1": {ForNode: "node-a", ForRequest: reqGPU1, IDs: []string{"gpu-1"}},
					},
				},
			},
		}
		acts, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
			Tenant: "acme",
			Unit:   u,
			Nodes:  readyNodes,
		})
		if err != nil {
			t.Fatalf("ReconcilePlacement: %v", err)
		}
		if len(acts) != 2 {
			t.Fatalf("actions len = %d, want 2 (Prune + PatchStatus): %+v", len(acts), acts)
		}
		if acts[0].Kind != controller.ActionPrune || acts[0].Spec == nil {
			t.Fatalf("action[0] = %+v, want partial ActionPrune", acts[0])
		}
		plRec := mustFieldRecord(t, *acts[0].Spec, "placement")
		gotPl, err := work.DecodePlacement(plRec)
		if err != nil {
			t.Fatalf("DecodePlacement: %v", err)
		}
		wantPl := work.Placement{
			Node:  "node-a",
			Epoch: 2,
			Devices: map[string]work.DeviceAllocation{
				"gpu0": {ForNode: "node-a", ForRequest: reqGPU0, IDs: []string{"gpu-0"}},
			},
		}
		if !gotPl.Equal(wantPl) {
			t.Fatalf("partial prune placement = %+v, want %+v", gotPl, wantPl)
		}
		if acts[1].Kind != controller.ActionPatchStatus || len(acts[1].StatusOps) != 2 ||
			!lkal.Equal(acts[1].StatusOps[0].Value, wantPlaced) || !lkal.Equal(acts[1].StatusOps[1].Value, wantHealthy) {
			t.Fatalf("action[1] = %+v, want Placed + Healthy", acts[1])
		}

		ctx := context.Background()
		tc := newTestCluster(t, "acme", 9611)
		tc.addReadyNode(t, "node-a")
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "gpu-orphan-0"}
		uSpecNoPl, err := work.EncodeUnitSpec(work.UnitSpec{
			Containers: containers,
			Devices:    devsGPU0,
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		created, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpecNoPl), resource.ApplyOptions{CreateOnly: true})
		if err != nil {
			t.Fatalf("Apply unit: %v", err)
		}
		initPl, err := work.EncodePlacement(*u.Spec.Placement)
		if err != nil {
			t.Fatalf("EncodePlacement: %v", err)
		}
		plOnly := lkal.Record{Fields: []lkal.Field{{Key: "placement", Value: initPl}}}
		if _, err := tc.objects.Apply(ctx, pPlacement, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(created.Object), plOnly), resource.ApplyOptions{}); err != nil {
			t.Fatalf("Apply placement: %v", err)
		}
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.UnitPlacementControllerScope("acme"),
			Principal: pPlacement,
			Backend:   tc.backend,
			Clock:     tc.clock,
			Rand:      tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "gpu-orphan-0"); err != nil {
			t.Fatalf("ExecutePlacementReconcile: %v", err)
		}
		gotDoc, err := tc.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("Get unit: %v", err)
		}
		gotSpec, err := work.DecodeUnitSpec(mustFieldRecord(t, gotDoc, "spec"))
		if err != nil {
			t.Fatalf("DecodeUnitSpec: %v", err)
		}
		if gotSpec.Placement == nil || !gotSpec.Placement.Equal(wantPl) {
			t.Fatalf("stored placement after partial prune = %+v, want %+v", gotSpec.Placement, wantPl)
		}
	})

	t.Run("G_NonDeviceUnitWithOrphanAllocationsPartialPruneOmitsDevices", func(t *testing.T) {
		u := controller.UnitItem{
			Name:       "gpu-app-0",
			Generation: 4,
			Revision:   15,
			Spec: work.UnitSpec{
				Owner:      ownerRef,
				Containers: containers,
				Placement: &work.Placement{
					Node:  "node-a",
					Epoch: 2,
					Devices: map[string]work.DeviceAllocation{
						"gpu0": {ForNode: "node-a", ForRequest: reqGPU0, IDs: []string{"gpu-0"}},
					},
				},
			},
			Status:    placedStatus,
			HasStatus: true,
		}
		acts, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
			Tenant: "acme",
			Unit:   u,
			Nodes:  readyNodes,
		})
		if err != nil {
			t.Fatalf("ReconcilePlacement: %v", err)
		}
		if len(acts) != 1 {
			t.Fatalf("actions len = %d, want 1 (partial Prune only): %+v", len(acts), acts)
		}
		if acts[0].Kind != controller.ActionPrune || acts[0].Spec == nil {
			t.Fatalf("action[0] = %+v, want partial ActionPrune", acts[0])
		}
		plRec := mustFieldRecord(t, *acts[0].Spec, "placement")
		for _, f := range plRec.Fields {
			if f.Key == "devices" {
				t.Fatalf("partial prune placement unexpectedly kept devices field: %v", plRec)
			}
		}
		gotPl, err := work.DecodePlacement(plRec)
		if err != nil {
			t.Fatalf("DecodePlacement: %v", err)
		}
		wantPl := work.Placement{Node: "node-a", Epoch: 2}
		if !gotPl.Equal(wantPl) {
			t.Fatalf("partial prune placement = %+v, want %+v", gotPl, wantPl)
		}

		ctx := context.Background()
		tc := newTestCluster(t, "acme", 9612)
		tc.addReadyNode(t, "node-a")
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "nondev-orphan-0"}
		uSpecNoPl, err := work.EncodeUnitSpec(work.UnitSpec{Containers: containers})
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		created, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpecNoPl), resource.ApplyOptions{CreateOnly: true})
		if err != nil {
			t.Fatalf("Apply unit: %v", err)
		}
		initPl, err := work.EncodePlacement(*u.Spec.Placement)
		if err != nil {
			t.Fatalf("EncodePlacement: %v", err)
		}
		plOnly := lkal.Record{Fields: []lkal.Field{{Key: "placement", Value: initPl}}}
		if _, err := tc.objects.Apply(ctx, pPlacement, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(created.Object), plOnly), resource.ApplyOptions{}); err != nil {
			t.Fatalf("Apply placement: %v", err)
		}
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.UnitPlacementControllerScope("acme"),
			Principal: pPlacement,
			Backend:   tc.backend,
			Clock:     tc.clock,
			Rand:      tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "nondev-orphan-0"); err != nil {
			t.Fatalf("ExecutePlacementReconcile: %v", err)
		}
		gotDoc, err := tc.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("Get unit: %v", err)
		}
		gotSpec, err := work.DecodeUnitSpec(mustFieldRecord(t, gotDoc, "spec"))
		if err != nil {
			t.Fatalf("DecodeUnitSpec: %v", err)
		}
		if gotSpec.Placement == nil || !gotSpec.Placement.Equal(wantPl) {
			t.Fatalf("stored placement after non-device orphan prune = %+v, want %+v", gotSpec.Placement, wantPl)
		}
	})

	t.Run("H_NonDeviceUnitWithForTopologyPartialPruneOmitsForTopology", func(t *testing.T) {
		u := controller.UnitItem{
			Name:       "gpu-app-0",
			Generation: 5,
			Revision:   16,
			Spec: work.UnitSpec{
				Owner:      ownerRef,
				Containers: containers,
				Placement: &work.Placement{
					Node:        "node-a",
					Epoch:       3,
					ForTopology: topoInterconnect,
				},
			},
			Status:    placedStatus,
			HasStatus: true,
		}
		acts, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
			Tenant: "acme",
			Unit:   u,
			Nodes:  readyNodes,
		})
		if err != nil {
			t.Fatalf("ReconcilePlacement: %v", err)
		}
		if len(acts) != 1 {
			t.Fatalf("actions len = %d, want 1 (partial Prune only): %+v", len(acts), acts)
		}
		if acts[0].Kind != controller.ActionPrune || acts[0].Spec == nil {
			t.Fatalf("action[0] = %+v, want partial ActionPrune", acts[0])
		}
		plRec := mustFieldRecord(t, *acts[0].Spec, "placement")
		for _, f := range plRec.Fields {
			if f.Key == "forTopology" {
				t.Fatalf("partial prune placement unexpectedly kept forTopology field: %v", plRec)
			}
		}
		gotPl, err := work.DecodePlacement(plRec)
		if err != nil {
			t.Fatalf("DecodePlacement: %v", err)
		}
		wantPl := work.Placement{Node: "node-a", Epoch: 3}
		if !gotPl.Equal(wantPl) {
			t.Fatalf("partial prune placement = %+v, want %+v", gotPl, wantPl)
		}

		ctx := context.Background()
		tc := newTestCluster(t, "acme", 9613)
		tc.addReadyNode(t, "node-a")
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "nondev-topo-0"}
		uSpecNoPl, err := work.EncodeUnitSpec(work.UnitSpec{Containers: containers})
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		created, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpecNoPl), resource.ApplyOptions{CreateOnly: true})
		if err != nil {
			t.Fatalf("Apply unit: %v", err)
		}
		initPl, err := work.EncodePlacement(*u.Spec.Placement)
		if err != nil {
			t.Fatalf("EncodePlacement: %v", err)
		}
		plOnly := lkal.Record{Fields: []lkal.Field{{Key: "placement", Value: initPl}}}
		if _, err := tc.objects.Apply(ctx, pPlacement, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(created.Object), plOnly), resource.ApplyOptions{}); err != nil {
			t.Fatalf("Apply placement: %v", err)
		}
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.UnitPlacementControllerScope("acme"),
			Principal: pPlacement,
			Backend:   tc.backend,
			Clock:     tc.clock,
			Rand:      tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "nondev-topo-0"); err != nil {
			t.Fatalf("ExecutePlacementReconcile: %v", err)
		}
		gotDoc, err := tc.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("Get unit: %v", err)
		}
		gotSpec, err := work.DecodeUnitSpec(mustFieldRecord(t, gotDoc, "spec"))
		if err != nil {
			t.Fatalf("DecodeUnitSpec: %v", err)
		}
		if gotSpec.Placement == nil || !gotSpec.Placement.Equal(wantPl) {
			t.Fatalf("stored placement after non-device forTopology prune = %+v, want %+v", gotSpec.Placement, wantPl)
		}
	})

	t.Run("I_RankStrictlyDecreasesAcrossEachAction", func(t *testing.T) {
		applyActionToUnit := func(t *testing.T, u controller.UnitItem, act controller.Action) controller.UnitItem {
			t.Helper()
			next := u
			switch act.Kind {
			case controller.ActionPrune:
				if act.Spec == nil || len(act.Spec.Fields) == 0 {
					next.Spec.Placement = nil
				} else {
					pRec := mustFieldRecord(t, *act.Spec, "placement")
					pl, err := work.DecodePlacement(pRec)
					if err != nil {
						t.Fatalf("DecodePlacement: %v", err)
					}
					next.Spec.Placement = &pl
				}
			case controller.ActionPatchStatus:
				conds := make(map[string]work.Condition, len(u.Status.Conditions))
				for k, v := range u.Status.Conditions {
					conds[k] = v
				}
				for _, op := range act.StatusOps {
					condName := strings.TrimPrefix(op.Path, "status/condition/")
					rec := op.Value.(lkal.Record)
					var c work.Condition
					for _, f := range rec.Fields {
						switch f.Key {
						case "state":
							c.State = string(f.Value.(lkal.Enum))
						case "reason":
							c.Reason = string(f.Value.(lkal.String))
						}
					}
					conds[condName] = c
				}
				next.Status.Conditions = conds
				next.HasStatus = true
			default:
				t.Fatalf("unexpected action kind %s", act.Kind)
			}
			next.Revision++
			return next
		}

		cases := []struct {
			name string
			unit controller.UnitItem
		}{
			{
				name: "D2_request_added",
				unit: controller.UnitItem{
					Name: "gpu-app-0", Revision: 1,
					Spec: work.UnitSpec{
						Owner: ownerRef, Containers: containers, Devices: devsGPU0,
						Placement: &work.Placement{Node: "node-a", Epoch: 1},
					},
					Status: placedStatus, HasStatus: true,
				},
			},
			{
				name: "D2_stale_forRequest",
				unit: controller.UnitItem{
					Name: "gpu-app-0", Revision: 1,
					Spec: work.UnitSpec{
						Owner: ownerRef, Containers: containers, Devices: devsGPU0Count2,
						Placement: &work.Placement{
							Node: "node-a", Epoch: 1,
							Devices: map[string]work.DeviceAllocation{
								"gpu0": {ForNode: "node-a", ForRequest: reqGPU0, IDs: []string{"gpu-0"}},
							},
						},
					},
					Status: placedStatus, HasStatus: true,
				},
			},
			{
				name: "D2_forNode_mismatch",
				unit: controller.UnitItem{
					Name: "gpu-app-0", Revision: 1,
					Spec: work.UnitSpec{
						Owner: ownerRef, Containers: containers, Devices: devsGPU0,
						Placement: &work.Placement{
							Node: "node-a", Epoch: 1,
							Devices: map[string]work.DeviceAllocation{
								"gpu0": {ForNode: "node-b", ForRequest: reqGPU0, IDs: []string{"gpu-0"}},
							},
						},
					},
					Status: placedStatus, HasStatus: true,
				},
			},
			{
				name: "D2_forTopology_mismatch",
				unit: controller.UnitItem{
					Name: "gpu-app-0", Revision: 1,
					Spec: work.UnitSpec{
						Owner: ownerRef, Containers: containers, Devices: devsBoth, DeviceTopology: topoInterconnect,
						Placement: &work.Placement{
							Node: "node-a", Epoch: 1, ForTopology: topoNUMA,
							Devices: map[string]work.DeviceAllocation{
								"gpu0": {ForNode: "node-a", ForRequest: reqGPU0, IDs: []string{"gpu-0"}},
								"gpu1": {ForNode: "node-a", ForRequest: reqGPU1, IDs: []string{"gpu-1"}},
							},
						},
					},
					Status: placedStatus, HasStatus: true,
				},
			},
			{
				name: "D3_orphan_with_current",
				unit: controller.UnitItem{
					Name: "gpu-app-0", Revision: 1,
					Spec: work.UnitSpec{
						Owner: ownerRef, Containers: containers, Devices: devsGPU0,
						Placement: &work.Placement{
							Node: "node-a", Epoch: 1,
							Devices: map[string]work.DeviceAllocation{
								"gpu0": {ForNode: "node-a", ForRequest: reqGPU0, IDs: []string{"gpu-0"}},
								"gpu1": {ForNode: "node-a", ForRequest: reqGPU1, IDs: []string{"gpu-1"}},
							},
						},
					},
				},
			},
			{
				name: "D3_nondev_orphan",
				unit: controller.UnitItem{
					Name: "gpu-app-0", Revision: 1,
					Spec: work.UnitSpec{
						Owner: ownerRef, Containers: containers,
						Placement: &work.Placement{
							Node: "node-a", Epoch: 1,
							Devices: map[string]work.DeviceAllocation{
								"gpu0": {ForNode: "node-a", ForRequest: reqGPU0, IDs: []string{"gpu-0"}},
							},
						},
					},
				},
			},
			{
				name: "D3_nondev_forTopology",
				unit: controller.UnitItem{
					Name: "gpu-app-0", Revision: 1,
					Spec: work.UnitSpec{
						Owner: ownerRef, Containers: containers,
						Placement: &work.Placement{
							Node: "node-a", Epoch: 1, ForTopology: topoInterconnect,
						},
					},
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				u := tc.unit
				if r := controller.PlacementSpecRank(readyNodes, []controller.UnitItem{u}); r != 2 {
					t.Fatalf("initial PlacementSpecRank = %d, want 2", r)
				}
				acts, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
					Tenant: "acme",
					Unit:   u,
					Nodes:  readyNodes,
				})
				if err != nil {
					t.Fatalf("ReconcilePlacement: %v", err)
				}
				if len(acts) == 0 {
					t.Fatalf("expected non-empty actions")
				}
				for idx, act := range acts {
					beforeTotal := controller.PlacementRank(readyNodes, []controller.UnitItem{u})
					beforeSpec := controller.PlacementSpecMeasure(readyNodes, []controller.UnitItem{u})
					u = applyActionToUnit(t, u, act)
					afterTotal := controller.PlacementRank(readyNodes, []controller.UnitItem{u})
					afterSpec := controller.PlacementSpecMeasure(readyNodes, []controller.UnitItem{u})
					if act.Kind == controller.ActionPrune && afterSpec >= beforeSpec {
						t.Fatalf("action[%d] (%s) did not strictly decrease PlacementSpecMeasure: %d -> %d", idx, act.Kind, beforeSpec, afterSpec)
					}
					if afterTotal >= beforeTotal {
						t.Fatalf("action[%d] (%s) did not strictly decrease PlacementRank: %d -> %d", idx, act.Kind, beforeTotal, afterTotal)
					}
				}
				if r := controller.PlacementRank(readyNodes, []controller.UnitItem{u}); r != 0 {
					t.Fatalf("final PlacementRank = %d, want 0", r)
				}
				fixedActs, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
					Tenant: "acme",
					Unit:   u,
					Nodes:  readyNodes,
				})
				if err != nil {
					t.Fatalf("fixed-point ReconcilePlacement: %v", err)
				}
				if len(fixedActs) != 0 {
					t.Fatalf("fixed-point actions = %+v, want 0", fixedActs)
				}
			})
		}
	})
}
