package clustersim_test

import (
	"context"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/sim/clustersim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func TestControllerClusterSimParentDeleteOrphanGC(t *testing.T) {
	const (
		tenantName = "alpha"
		delayMs    = int64(2)
	)
	tplV1 := singleContainerTpl("ghcr.io/example/web:v1")

	buildCfg := func(seed uint64, jitterFree bool, withFaults bool) clustersim.ControllerSimConfig {
		cfg := clustersim.ControllerSimConfig{
			Seed:           seed,
			Tenant:         tenantName,
			Nodes:          []string{"node-0", "node-1", "node-2"},
			Controllers:    clustersim.DefaultControllerSpecs(tenantName),
			JitterFree:     jitterFree,
			MaxDelayMs:     delayMs,
			NodeTickMs:     clustersim.DefaultNodeTickMs,
			ResyncInterval: controller.DefaultResyncInterval,
			QuiescenceMs:   220,
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 10,
					Kind: clustersim.AdminCreateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 3,
						Template: tplV1,
					},
				},
				{
					AtMs: 200,
					Kind: clustersim.AdminDeleteWorkload,
					Name: "web",
				},
			},
		}
		if jitterFree {
			cfg.MaxDelayMs = clustersim.JitterFreeDelayMs
		}
		if withFaults {
			cfg.Faults = clustersim.FaultConfig{
				CASPermille:        150,
				K502CommitPermille: 50,
				K502AbortPermille:  50,
				MaxInjected:        8,
			}
			cfg.LifecycleEvents = []clustersim.ControllerLifecycleEvent{
				{AtMs: 202, Controller: clustersim.ControllerWorkload, Kind: clustersim.LifecycleCrash},
				{AtMs: 210, Controller: clustersim.ControllerWorkload, Kind: clustersim.LifecycleRestart},
			}
		}
		return cfg
	}

	// 1. Jitter-free reference run within ADR 0074 ComputeScriptBounds.
	jfCfg := buildCfg(clustersim.DefaultReferenceSeeds[0], true, false)
	bounds := clustersim.ComputeScriptBounds(jfCfg.AdminWrites)
	jfEv, err := clustersim.RunEvaluatedControllerSim(jfCfg, clustersim.EvalOptions{
		Scenario:              "parent-delete-gc/jf",
		CheckJitterFreeBounds: true,
		ScriptBounds:          bounds,
	})
	if err != nil {
		t.Fatalf("jitter-free harness error: %v", err)
	}
	if jfEv.Outcome != clustersim.OutcomeConverged || jfEv.Err != nil {
		t.Fatalf("jitter-free failed: outcome=%s err=%v", jfEv.Outcome, jfEv.Err)
	}
	if len(jfEv.Sim.FinalStore.Workloads) != 0 || len(jfEv.Sim.FinalStore.Units) != 0 {
		t.Fatalf("jitter-free residual objects: workloads=%d units=%d", len(jfEv.Sim.FinalStore.Workloads), len(jfEv.Sim.FinalStore.Units))
	}
	if len(jfEv.RankReport.Violations) != 0 {
		t.Fatalf("jitter-free rank violations: %v", jfEv.RankReport.Violations)
	}

	// 2. Measure R on fault-free [1, D] across 200 seeds, then verify fault+restart runs within 20*R budget.
	seeds := clustersim.EvalSeeds(clustersim.DefaultEvalSeedCount)
	bm, err := clustersim.MeasureFaultFreeBudgetR(func(seed uint64) clustersim.ControllerSimConfig {
		return buildCfg(seed, false, false)
	}, seeds)
	if err != nil {
		t.Fatalf("MeasureFaultFreeBudgetR: %v", err)
	}

	for _, seed := range seeds {
		cfg := buildCfg(seed, false, true)
		cfg.MaxRecoveryEvents = bm.Budget
		ev, rerr := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
			Scenario:       "parent-delete-gc/fault",
			Budget:         bm.Budget,
			ReplayOnBudget: true,
		})
		if rerr != nil {
			t.Fatalf("seed %d harness error: %v", seed, rerr)
		}
		if ev.Outcome != clustersim.OutcomeConverged || ev.Err != nil {
			t.Fatalf("seed %d failed: outcome=%s err=%v", seed, ev.Outcome, ev.Err)
		}
		if len(ev.Sim.FinalStore.Units) != 0 {
			t.Fatalf("seed %d left %d orphan units", seed, len(ev.Sim.FinalStore.Units))
		}
		if len(ev.RankReport.Violations) != 0 {
			t.Fatalf("seed %d rank violations: %v", seed, ev.RankReport.Violations)
		}
	}
}

func TestControllerClusterSimSameNameDeleteRecreate(t *testing.T) {
	const (
		tenantName = "alpha"
		delayMs    = int64(2)
	)
	tplV1 := singleContainerTpl("ghcr.io/example/web:v1")
	tplV2 := singleContainerTpl("ghcr.io/example/web:v2")

	buildCfg := func(seed uint64, jitterFree bool) clustersim.ControllerSimConfig {
		cfg := clustersim.ControllerSimConfig{
			Seed:           seed,
			Tenant:         tenantName,
			Nodes:          []string{"node-0", "node-1"},
			Controllers:    clustersim.DefaultControllerSpecs(tenantName),
			JitterFree:     jitterFree,
			MaxDelayMs:     delayMs,
			NodeTickMs:     clustersim.DefaultNodeTickMs,
			ResyncInterval: controller.DefaultResyncInterval,
			QuiescenceMs:   210,
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 10,
					Kind: clustersim.AdminCreateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 2,
						Template: tplV1,
					},
				},
				{
					AtMs: 180,
					Kind: clustersim.AdminDeleteWorkload,
					Name: "web",
				},
				{
					AtMs: 185,
					Kind: clustersim.AdminCreateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 2,
						Template: tplV2,
					},
				},
			},
		}
		if jitterFree {
			cfg.MaxDelayMs = clustersim.JitterFreeDelayMs
		}
		return cfg
	}

	// 1. Jitter-free reference run: verify ComputeScriptBounds (MaxCreates=2, MaxDeletes=1) and non-adoption.
	jfCfg := buildCfg(clustersim.DefaultReferenceSeeds[0], true)
	bounds := clustersim.ComputeScriptBounds(jfCfg.AdminWrites)
	for _, name := range []string{"web-0", "web-1"} {
		b := bounds[keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: name}]
		if b.MaxCreates != 2 || b.MaxDeletes != 1 {
			t.Fatalf("script bound for %s = %+v, want MaxCreates=2 MaxDeletes=1", name, b)
		}
	}
	jfEv, err := clustersim.RunEvaluatedControllerSim(jfCfg, clustersim.EvalOptions{
		Scenario:              "same-name-recreate/jf",
		CheckJitterFreeBounds: true,
		ScriptBounds:          bounds,
	})
	if err != nil {
		t.Fatalf("jitter-free harness error: %v", err)
	}
	if jfEv.Outcome != clustersim.OutcomeConverged || jfEv.Err != nil {
		t.Fatalf("jitter-free failed: outcome=%s err=%v", jfEv.Outcome, jfEv.Err)
	}
	if len(jfEv.Sim.FinalStore.Workloads) != 1 || len(jfEv.Sim.FinalStore.Units) != 2 {
		t.Fatalf("final counts: workloads=%d units=%d, want 1/2", len(jfEv.Sim.FinalStore.Workloads), len(jfEv.Sim.FinalStore.Units))
	}
	newWl, err := controller.DecodeWorkloadItem(jfEv.Sim.FinalStore.Workloads[0])
	if err != nil {
		t.Fatalf("decode final workload: %v", err)
	}
	for _, name := range []string{"web-0", "web-1"} {
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: name}
		obs := jfEv.Sim.ObservedBounds[uObj]
		if obs.Deletes < 1 || obs.Creates < 2 {
			t.Fatalf("%s expected stale delete + recreate (no adoption), got observed=%+v", name, obs)
		}
	}
	for _, doc := range jfEv.Sim.FinalStore.Units {
		u, derr := controller.DecodeUnitItem(doc)
		if derr != nil {
			t.Fatalf("decode unit: %v", derr)
		}
		if u.Spec.OwnerUID != newWl.UID {
			t.Fatalf("unit %s ownerUid=%q, want new workload UID %q", u.Name, u.Spec.OwnerUID, newWl.UID)
		}
		if u.Spec.Containers["main"].Image != "ghcr.io/example/web:v2" {
			t.Fatalf("unit %s image=%q, want v2", u.Name, u.Spec.Containers["main"].Image)
		}
	}

	// 2. 200-seed delayed run within 20*R budget.
	seeds := clustersim.EvalSeeds(clustersim.DefaultEvalSeedCount)
	bm, err := clustersim.MeasureFaultFreeBudgetR(func(seed uint64) clustersim.ControllerSimConfig {
		return buildCfg(seed, false)
	}, seeds)
	if err != nil {
		t.Fatalf("MeasureFaultFreeBudgetR: %v", err)
	}
	for _, seed := range seeds {
		cfg := buildCfg(seed, false)
		cfg.MaxRecoveryEvents = bm.Budget
		ev, rerr := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
			Scenario:       "same-name-recreate/delayed",
			Budget:         bm.Budget,
			ReplayOnBudget: true,
		})
		if rerr != nil {
			t.Fatalf("seed %d harness error: %v", seed, rerr)
		}
		if ev.Outcome != clustersim.OutcomeConverged || ev.Err != nil {
			t.Fatalf("seed %d failed: outcome=%s err=%v", seed, ev.Outcome, ev.Err)
		}
		if len(ev.RankReport.Violations) != 0 {
			t.Fatalf("seed %d rank violations: %v", seed, ev.RankReport.Violations)
		}
	}
}

func TestControllerClusterSimPerKindSnapshotLagSparesLiveUnit(t *testing.T) {
	const tenantName = "alpha"
	for seed := uint64(1); seed <= 30; seed++ {
		cfg := clustersim.ControllerSimConfig{
			Seed:           seed,
			Tenant:         tenantName,
			Nodes:          []string{"node-0"},
			Controllers:    clustersim.DefaultControllerSpecs(tenantName),
			JitterFree:     false,
			MaxDelayMs:     50,
			NodeTickMs:     clustersim.DefaultNodeTickMs,
			ResyncInterval: controller.DefaultResyncInterval,
			QuiescenceMs:   300,
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 10, Kind: clustersim.AdminCreateWorkload, Name: "web",
					Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")},
				},
				{
					AtMs: 10, Kind: clustersim.AdminCustom, Name: "web-0",
					Custom: func(ctx context.Context, objs *resource.Objects, _ tenant.Store) error {
						wlDoc, err := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"})
						if err != nil {
							return err
						}
						uSpec := work.UnitSpecFromTemplate(lkal.Ref{work.QualifiedWorkload, "web"}, singleContainerTpl("img:v1"), nil, nil)
						uSpec.OwnerUID = controller.EnvelopeUID(wlDoc)
						uSpecRec, err := work.EncodeUnitSpec(uSpec)
						if err != nil {
							return err
						}
						uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
						_, err = objs.Apply(ctx, clustersim.PrincipalWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpecRec), resource.ApplyOptions{CreateOnly: true})
						return err
					},
				},
			},
		}
		ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
			Scenario: "per-kind-lag-spares-live-unit",
		})
		if err != nil {
			t.Fatalf("seed %d harness error: %v", seed, err)
		}
		if ev.Outcome != clustersim.OutcomeConverged || ev.Err != nil {
			t.Fatalf("seed %d failed: outcome=%s err=%v", seed, ev.Outcome, ev.Err)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
		obs := ev.Sim.ObservedBounds[uObj]
		if obs.Deletes > 0 {
			t.Fatalf("seed %d deleted live non-orphan unit web-0 (deletes=%d creates=%d) while workload/web was never deleted", seed, obs.Deletes, obs.Creates)
		}
	}
}
