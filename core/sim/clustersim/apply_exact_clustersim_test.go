package clustersim_test

import (
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/sim/clustersim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func mustParseSimRecord(t *testing.T, body string) lkal.Record {
	t.Helper()
	f, err := lkal.Parse("test.lkal", []byte("@lkal \"0.1\"\n"+body+"\n"))
	if err != nil {
		t.Fatalf("lkal.Parse: %v", err)
	}
	return f.Data()
}

func TestControllerClusterSimApplyExactContainerReplacement(t *testing.T) {
	const tenantName = "alpha"
	cases := []struct {
		name     string
		seed     uint64
		finalTpl work.UnitTemplate
		wantKeys []string
	}{
		{
			name: "SameOrderFullReplacement",
			seed: 94001,
			finalTpl: work.UnitTemplate{
				Containers: map[string]work.ContainerSpec{
					"c": {Order: 10, Image: "ghcr.io/example/c:v2"},
				},
			},
			wantKeys: []string{"c"},
		},
		{
			name: "OneToTwoSameOrderReplacement",
			seed: 94002,
			finalTpl: work.UnitTemplate{
				Containers: map[string]work.ContainerSpec{
					"c": {Order: 10, Image: "ghcr.io/example/c:v2"},
					"d": {Order: 20, Image: "ghcr.io/example/d:v2"},
				},
			},
			wantKeys: []string{"c", "d"},
		},
	}

	initTpl := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"a": {Order: 10, Image: "ghcr.io/example/a:v1"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := clustersim.ControllerSimConfig{
				Seed:                    tc.seed,
				Tenant:                  tenantName,
				Nodes:                   []string{"node-0", "node-1"},
				Controllers:             clustersim.DefaultControllerSpecs(tenantName),
				MaxDelayMs:              clustersim.DelayMsMonotoneEvictK201,
				NodeTickMs:              clustersim.DefaultNodeTickMs,
				ResyncInterval:          controller.DefaultResyncInterval,
				QuiescenceMs:            160,
				RetainWriteObservations: true,
				Faults: clustersim.FaultConfig{
					CASPermille:        120,
					K502CommitPermille: 80,
					K502AbortPermille:  80,
				},
				AdminWrites: []clustersim.AdminWrite{
					{
						AtMs:     10,
						Kind:     clustersim.AdminCreateWorkload,
						Name:     "web",
						Workload: work.WorkloadSpec{Replicas: 2, Template: initTpl},
					},
					{
						AtMs:     150,
						Kind:     clustersim.AdminUpdateWorkload,
						Name:     "web",
						Workload: work.WorkloadSpec{Replicas: 2, Template: tc.finalTpl},
					},
				},
			}
			ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
				Scenario: "apply-exact-" + tc.name,
			})
			if err != nil {
				t.Fatalf("RunEvaluatedControllerSim: %v", err)
			}
			if ev.Outcome != clustersim.OutcomeConverged || ev.Err != nil {
				t.Fatalf("evaluation failed: outcome=%s err=%v rankViolations=%v", ev.Outcome, ev.Err, ev.RankReport.Violations)
			}
			if len(ev.RankReport.Violations) != 0 {
				t.Fatalf("unexpected rank violations: %v", ev.RankReport.Violations)
			}
			if ev.Sim.ScopeViolations != 0 {
				t.Fatalf("scope violations = %d, want 0", ev.Sim.ScopeViolations)
			}
			sawApplyExact := make(map[string]bool)
			for _, w := range ev.Sim.Writes {
				if w.Role == clustersim.RoleWorkload && w.Op == "applyExact" && w.Err == nil && w.Object.Kind == work.KindUnit {
					sawApplyExact[w.Object.Name] = true
				}
			}
			units := decodeUnitsByName(t, ev.Sim.FinalStore)
			for _, name := range []string{"web-0", "web-1"} {
				if !sawApplyExact[name] {
					t.Fatalf("expected successful workload applyExact on %s", name)
				}
				u := units[name]
				if len(u.Spec.Containers) != len(tc.wantKeys) {
					t.Fatalf("%s containers = %+v, want keys %v", name, u.Spec.Containers, tc.wantKeys)
				}
				for _, k := range tc.wantKeys {
					if _, ok := u.Spec.Containers[k]; !ok {
						t.Fatalf("%s missing replaced container %q", name, k)
					}
				}
				if u.Spec.Placement == nil || u.Status.Phase != work.PhaseRunning {
					t.Fatalf("%s placement/phase not preserved: placement=%+v phase=%q", name, u.Spec.Placement, u.Status.Phase)
				}
			}
		})
	}
}

func TestControllerClusterSimApplyExactDeviceAndContainerRename(t *testing.T) {
	const tenantName = "alpha"
	initTpl := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"main":    {Order: 10, Image: "ghcr.io/example/app:v1"},
			"sidecar": {Order: 20, Image: "ghcr.io/example/side:v1"},
		},
		Devices: mustParseSimRecord(t, `
gpu0 { class = "gpu", container = "main" }
gpu1 { class = "gpu", container = "sidecar" }
`),
		DeviceTopology: mustParseSimRecord(t, `
nvlink { requests = ["gpu0", "gpu1"], relation = .same, level = .numa }
`),
	}
	finalTpl := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"worker":  {Order: 10, Image: "ghcr.io/example/app:v2"},
			"sidecar": {Order: 20, Image: "ghcr.io/example/side:v1"},
		},
		Devices: mustParseSimRecord(t, `
gpu2 { class = "gpu", container = "worker" }
gpu1 { class = "gpu", container = "sidecar" }
`),
		DeviceTopology: mustParseSimRecord(t, `
nvlink { requests = ["gpu2", "gpu1"], relation = .same, level = .numa }
`),
	}

	cfg := clustersim.ControllerSimConfig{
		Seed:                    94003,
		Tenant:                  tenantName,
		Nodes:                   []string{"node-0"},
		Controllers:             clustersim.DefaultControllerSpecs(tenantName),
		MaxDelayMs:              clustersim.DelayMsMonotoneEvictK201,
		NodeTickMs:              clustersim.DefaultNodeTickMs,
		ResyncInterval:          controller.DefaultResyncInterval,
		QuiescenceMs:            160,
		RetainWriteObservations: true,
		AdminWrites: []clustersim.AdminWrite{
			{
				AtMs:     10,
				Kind:     clustersim.AdminCreateWorkload,
				Name:     "gpu-wl",
				Workload: work.WorkloadSpec{Replicas: 1, Template: initTpl},
			},
			{
				AtMs:     150,
				Kind:     clustersim.AdminUpdateWorkload,
				Name:     "gpu-wl",
				Workload: work.WorkloadSpec{Replicas: 1, Template: finalTpl},
			},
		},
	}
	ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
		Scenario: "apply-exact-device-container-rename",
	})
	if err != nil {
		t.Fatalf("RunEvaluatedControllerSim: %v", err)
	}
	if ev.Outcome != clustersim.OutcomeConverged || ev.Err != nil {
		t.Fatalf("evaluation failed: outcome=%s err=%v rankViolations=%v", ev.Outcome, ev.Err, ev.RankReport.Violations)
	}
	if len(ev.RankReport.Violations) != 0 {
		t.Fatalf("unexpected rank violations: %v", ev.RankReport.Violations)
	}
	units := decodeUnitsByName(t, ev.Sim.FinalStore)
	u, ok := units["gpu-wl-0"]
	if !ok {
		t.Fatal("missing gpu-wl-0 in final store")
	}
	if _, hasMain := u.Spec.Containers["main"]; hasMain {
		t.Fatalf("gpu-wl-0 still has retired container main: %+v", u.Spec.Containers)
	}
	if _, hasWorker := u.Spec.Containers["worker"]; !hasWorker {
		t.Fatalf("gpu-wl-0 missing renamed container worker: %+v", u.Spec.Containers)
	}
	var devKeys []string
	for _, f := range u.Spec.Devices.Fields {
		devKeys = append(devKeys, f.Key)
	}
	if len(devKeys) != 2 {
		t.Fatalf("gpu-wl-0 devices = %v, want gpu1 and gpu2", devKeys)
	}
}

func TestRankMonitorPlacementSpecMeasureTwoStepEviction(t *testing.T) {
	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "app-0"}
	nodes := []liveness.Record{
		{Node: "node-a", State: detector.StateNotReady, Evictable: true},
		{Node: "node-b", State: detector.StateReady, Evictable: false},
	}
	makeUnitDoc := func(rev int64, pl *work.Placement) lkal.Record {
		sp, err := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "app"},
			Containers: map[string]work.ContainerSpec{"main": {Order: 10, Image: "app:v1"}},
			Placement:  pl,
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		return controller.BuildSpecEnvelope(uObj, rev, sp)
	}
	uEvictWithDev := makeUnitDoc(10, &work.Placement{
		Node:  "node-a",
		Epoch: 1,
		Devices: map[string]work.DeviceAllocation{
			"gpu0": {
				ForNode:    "node-a",
				ForRequest: mustParseSimRecord(t, `class = "gpu", count = 1, container = "main"`),
				IDs:        []string{"gpu-0"},
			},
		},
	})
	uUnplaced := makeUnitDoc(11, nil)
	uPlacedB := makeUnitDoc(12, &work.Placement{Node: "node-b", Epoch: 1})

	snapBefore := &clustersim.ClusterStoreSnapshot{Rev: 10, Units: []lkal.Record{uEvictWithDev}, Nodes: nodes}
	snapMid := &clustersim.ClusterStoreSnapshot{Rev: 11, Units: []lkal.Record{uUnplaced}, Nodes: nodes}
	snapAfter := &clustersim.ClusterStoreSnapshot{Rev: 12, Units: []lkal.Record{uPlacedB}, Nodes: nodes}

	mon := clustersim.NewRankMonitor("alpha")
	mon.OnQuiescence(snapBefore)
	in := clustersim.InputSnapshot{Nodes: clustersim.RecordedNodesInput{HasRead: true, Nodes: nodes}}

	// Step 1: Prune clears placement on evictable node (PlacementSpecMeasure 3 -> 2; PlacementSpecRank stays 2 -> 2).
	mon.ObserveWrite(nil, clustersim.WriteObservation{
		Controller:   clustersim.ControllerPlacement,
		Role:         clustersim.RolePlacement,
		ReconcileKey: "app-0",
		Op:           "prune",
		Object:       uObj,
		IsSpecWrite:  true,
		InRecovery:   true,
		RevBefore:    10,
		RevAfter:     11,
		BeforeStore:  snapBefore,
		AfterStore:   snapMid,
		Inputs:       in,
	})
	// Step 2: Apply places unit on node-b (PlacementSpecMeasure 2 -> 0).
	mon.ObserveWrite(nil, clustersim.WriteObservation{
		Controller:   clustersim.ControllerPlacement,
		Role:         clustersim.RolePlacement,
		ReconcileKey: "app-0",
		Op:           "apply",
		Object:       uObj,
		IsSpecWrite:  true,
		InRecovery:   true,
		RevBefore:    11,
		RevAfter:     12,
		BeforeStore:  snapMid,
		AfterStore:   snapAfter,
		Inputs:       in,
	})
	rep := mon.Report()
	if len(rep.Violations) != 0 {
		t.Fatalf("unexpected RankMonitor violations on 3->2->0 eviction: %v", rep.Violations)
	}
	if got := rep.ByController[clustersim.ControllerPlacement].SpecWritesChecked; got != 2 {
		t.Fatalf("SpecWritesChecked = %d, want 2", got)
	}
}
