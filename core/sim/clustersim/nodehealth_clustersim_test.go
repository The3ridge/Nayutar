package clustersim_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/liveness/agent"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/liveness/hrw"
	"github.com/Kaikei-e/Nayutar/core/nodehealth"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/sim/clustersim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func decodeUnitsByName(t *testing.T, snap *clustersim.ClusterStoreSnapshot) map[string]controller.UnitItem {
	t.Helper()
	if snap == nil {
		t.Fatal("final snapshot is nil")
	}
	out := make(map[string]controller.UnitItem, len(snap.Units))
	for _, doc := range snap.Units {
		u, err := controller.DecodeUnitItem(doc)
		if err != nil {
			t.Fatalf("DecodeUnitItem: %v", err)
		}
		out[u.Name] = u
	}
	return out
}

func cordonNode(ctx context.Context, h *clustersim.ControllerHarness, node, reason string, wall int64) error {
	cur, _, err := h.NodeHealth().Get(ctx, node)
	if err != nil {
		return err
	}
	_, out, err := h.NodeHealth().SetCordon(ctx, cur, reason, wall)
	if err != nil {
		return err
	}
	if out != nodehealth.Committed && out != nodehealth.Unchanged {
		return fmt.Errorf("SetCordon(%s) outcome = %v", node, out)
	}
	return nil
}

func uncordonNode(ctx context.Context, h *clustersim.ControllerHarness, node string) error {
	cur, _, err := h.NodeHealth().Get(ctx, node)
	if err != nil {
		return err
	}
	_, out, err := h.NodeHealth().ClearCordon(ctx, cur)
	if err != nil {
		return err
	}
	if out != nodehealth.Committed && out != nodehealth.Unchanged {
		return fmt.Errorf("ClearCordon(%s) outcome = %v", node, out)
	}
	return nil
}

func TestClusterSimNodeHealthCordonBeforePlacement(t *testing.T) {
	const (
		tenantName = "alpha"
		seed       = uint64(92001)
	)
	buildCfg := func() clustersim.ControllerSimConfig {
		return clustersim.ControllerSimConfig{
			Seed:           seed,
			Tenant:         tenantName,
			Nodes:          []string{"node-0", "node-1", "node-2"},
			Controllers:    clustersim.DefaultControllerSpecs(tenantName),
			MaxDelayMs:     5,
			NodeTickMs:     clustersim.DefaultNodeTickMs,
			ResyncInterval: 500 * time.Millisecond,
			QuiescenceMs:   60,
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 10,
					Kind: clustersim.AdminCreateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 2,
						Template: singleContainerTpl("ghcr.io/example/web:v1"),
					},
				},
			},
			CustomEvents: []clustersim.CustomScriptEvent{
				{
					AtMs: 5,
					Tag:  "cordon-node-0",
					Fn: func(ctx context.Context, h *clustersim.ControllerHarness) error {
						return cordonNode(ctx, h, "node-0", "maintenance", 100)
					},
				},
			},
		}
	}

	ev1, err := clustersim.RunEvaluatedControllerSim(buildCfg(), clustersim.EvalOptions{Scenario: "cordon-before-placement"})
	if err != nil {
		t.Fatalf("harness error: %v", err)
	}
	if ev1.Err != nil {
		t.Fatalf("evaluation failed: %v", ev1.Err)
	}
	units := decodeUnitsByName(t, ev1.Sim.FinalStore)
	if len(units) != 2 {
		t.Fatalf("unit count = %d, want 2", len(units))
	}
	for _, name := range []string{"web-0", "web-1"} {
		u, ok := units[name]
		if !ok {
			t.Fatalf("missing unit %q", name)
		}
		if u.Spec.Placement == nil {
			t.Fatalf("%s was not placed", name)
		}
		if u.Spec.Placement.Node == "node-0" {
			t.Fatalf("%s was placed on cordoned node-0", name)
		}
		if u.Spec.Placement.Node != "node-1" {
			t.Fatalf("%s placement node = %q, want node-1", name, u.Spec.Placement.Node)
		}
		cond := u.Status.Conditions[work.ConditionScheduled]
		if cond.State != "true" || cond.Reason != "Placed" {
			t.Fatalf("%s Scheduled = %+v, want true/Placed", name, cond)
		}
	}

	ev2, err := clustersim.RunEvaluatedControllerSim(buildCfg(), clustersim.EvalOptions{Scenario: "cordon-before-placement"})
	if err != nil || ev2.Err != nil {
		t.Fatalf("second run failed: err=%v evalErr=%v", err, ev2.Err)
	}
	if ev2.Sim.TraceHash != ev1.Sim.TraceHash {
		t.Fatalf("non-deterministic TraceHash: %s != %s", ev2.Sim.TraceHash, ev1.Sim.TraceHash)
	}
}

func TestClusterSimNodeHealthCordonRunningNodeNoEviction(t *testing.T) {
	const (
		tenantName = "alpha"
		seed       = uint64(92002)
	)
	buildCfg := func() clustersim.ControllerSimConfig {
		return clustersim.ControllerSimConfig{
			Seed:                    seed,
			Tenant:                  tenantName,
			Nodes:                   []string{"node-0", "node-1"},
			Controllers:             clustersim.DefaultControllerSpecs(tenantName),
			MaxDelayMs:              5,
			NodeTickMs:              clustersim.DefaultNodeTickMs,
			ResyncInterval:          200 * time.Millisecond,
			QuiescenceMs:            200,
			RetainWriteObservations: true,
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 10,
					Kind: clustersim.AdminCreateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 2,
						Template: singleContainerTpl("ghcr.io/example/web:v1"),
					},
				},
			},
			CustomEvents: []clustersim.CustomScriptEvent{
				{
					AtMs: 150,
					Tag:  "cordon-running-node-0",
					Fn: func(ctx context.Context, h *clustersim.ControllerHarness) error {
						for _, name := range []string{"web-0", "web-1"} {
							doc, err := h.Objects().Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: name})
							if err != nil {
								return fmt.Errorf("get %s before cordon: %w", name, err)
							}
							u, err := controller.DecodeUnitItem(doc)
							if err != nil {
								return err
							}
							if u.Spec.Placement == nil || u.Spec.Placement.Node != "node-0" {
								return fmt.Errorf("%s before cordon placement = %+v, want node-0", name, u.Spec.Placement)
							}
							if u.Status.Phase != work.PhaseRunning {
								return fmt.Errorf("%s before cordon phase = %q, want running", name, u.Status.Phase)
							}
						}
						return cordonNode(ctx, h, "node-0", "drain-check", 200)
					},
				},
			},
		}
	}

	ev1, err := clustersim.RunEvaluatedControllerSim(buildCfg(), clustersim.EvalOptions{Scenario: "cordon-running-no-eviction"})
	if err != nil {
		t.Fatalf("harness error: %v", err)
	}
	if ev1.Err != nil {
		t.Fatalf("evaluation failed: %v", ev1.Err)
	}
	units := decodeUnitsByName(t, ev1.Sim.FinalStore)
	for _, name := range []string{"web-0", "web-1"} {
		u := units[name]
		if u.Spec.Placement == nil || u.Spec.Placement.Node != "node-0" || u.Spec.Placement.Epoch != 1 {
			t.Fatalf("%s placement after cordon = %+v, want node-0 epoch 1", name, u.Spec.Placement)
		}
		if evCond, ok := u.Status.Conditions[work.ConditionEvicted]; ok && evCond.State == "true" {
			t.Fatalf("%s unexpectedly marked Evicted after cordon: %+v", name, evCond)
		}
	}
	for _, w := range ev1.Sim.Writes {
		if w.Role == clustersim.RolePlacement && w.Op == "prune" {
			t.Fatalf("placement controller unexpectedly pruned %v after cordon", w.Object)
		}
	}

	ev2, err := clustersim.RunEvaluatedControllerSim(buildCfg(), clustersim.EvalOptions{Scenario: "cordon-running-no-eviction"})
	if err != nil || ev2.Err != nil {
		t.Fatalf("second run failed: err=%v evalErr=%v", err, ev2.Err)
	}
	if ev2.Sim.TraceHash != ev1.Sim.TraceHash {
		t.Fatalf("non-deterministic TraceHash: %s != %s", ev2.Sim.TraceHash, ev1.Sim.TraceHash)
	}
}

func TestClusterSimNodeHealthUncordonRestoresEligibility(t *testing.T) {
	const (
		tenantName = "alpha"
		seed       = uint64(92003)
	)
	buildCfg := func() clustersim.ControllerSimConfig {
		return clustersim.ControllerSimConfig{
			Seed:           seed,
			Tenant:         tenantName,
			Nodes:          []string{"node-0", "node-1"},
			Controllers:    clustersim.DefaultControllerSpecs(tenantName),
			MaxDelayMs:     5,
			NodeTickMs:     clustersim.DefaultNodeTickMs,
			ResyncInterval: 200 * time.Millisecond,
			QuiescenceMs:   150,
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 10,
					Kind: clustersim.AdminCreateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 1,
						Template: singleContainerTpl("ghcr.io/example/web:v1"),
					},
				},
			},
			CustomEvents: []clustersim.CustomScriptEvent{
				{
					AtMs: 5,
					Tag:  "cordon-all-nodes",
					Fn: func(ctx context.Context, h *clustersim.ControllerHarness) error {
						if err := cordonNode(ctx, h, "node-0", "maint-0", 100); err != nil {
							return err
						}
						return cordonNode(ctx, h, "node-1", "maint-1", 101)
					},
				},
				{
					AtMs: 100,
					Tag:  "verify-unschedulable",
					Fn: func(ctx context.Context, h *clustersim.ControllerHarness) error {
						doc, err := h.Objects().Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"})
						if err != nil {
							return err
						}
						u, err := controller.DecodeUnitItem(doc)
						if err != nil {
							return err
						}
						if u.Spec.Placement != nil {
							return fmt.Errorf("web-0 placed while all nodes cordoned: %+v", u.Spec.Placement)
						}
						cond := u.Status.Conditions[work.ConditionScheduled]
						if cond.State != "false" || cond.Reason != "Unschedulable" {
							return fmt.Errorf("web-0 Scheduled = %+v, want false/Unschedulable", cond)
						}
						return nil
					},
				},
				{
					AtMs: 120,
					Tag:  "uncordon-node-0",
					Fn: func(ctx context.Context, h *clustersim.ControllerHarness) error {
						return uncordonNode(ctx, h, "node-0")
					},
				},
			},
		}
	}

	ev1, err := clustersim.RunEvaluatedControllerSim(buildCfg(), clustersim.EvalOptions{Scenario: "uncordon-eligibility"})
	if err != nil {
		t.Fatalf("harness error: %v", err)
	}
	if ev1.Err != nil {
		t.Fatalf("evaluation failed: %v", ev1.Err)
	}
	units := decodeUnitsByName(t, ev1.Sim.FinalStore)
	u := units["web-0"]
	if u.Spec.Placement == nil || u.Spec.Placement.Node != "node-0" {
		t.Fatalf("web-0 placement after uncordon = %+v, want node-0", u.Spec.Placement)
	}
	cond := u.Status.Conditions[work.ConditionScheduled]
	if cond.State != "true" || cond.Reason != "Placed" {
		t.Fatalf("web-0 Scheduled after uncordon = %+v, want true/Placed", cond)
	}

	ev2, err := clustersim.RunEvaluatedControllerSim(buildCfg(), clustersim.EvalOptions{Scenario: "uncordon-eligibility"})
	if err != nil || ev2.Err != nil {
		t.Fatalf("second run failed: err=%v evalErr=%v", err, ev2.Err)
	}
	if ev2.Sim.TraceHash != ev1.Sim.TraceHash {
		t.Fatalf("non-deterministic TraceHash: %s != %s", ev2.Sim.TraceHash, ev1.Sim.TraceHash)
	}
}

func TestClusterSimNodeHealthCorruptBlocksAndResumesAfterRepair(t *testing.T) {
	const (
		tenantName = "alpha"
		seed       = uint64(92004)
		repairAtMs = int64(150)
	)
	corruptKey, err := (keyspace.Key{Family: keyspace.FamilyNodeHealth, Node: "node-0"}).Encode()
	if err != nil {
		t.Fatalf("encode health key: %v", err)
	}

	buildCfg := func() clustersim.ControllerSimConfig {
		return clustersim.ControllerSimConfig{
			Seed:                    seed,
			Tenant:                  tenantName,
			Nodes:                   []string{"node-0", "node-1"},
			Controllers:             clustersim.DefaultControllerSpecs(tenantName),
			MaxDelayMs:              5,
			NodeTickMs:              clustersim.DefaultNodeTickMs,
			ResyncInterval:          200 * time.Millisecond,
			QuiescenceMs:            160,
			RetainWriteObservations: true,
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 10,
					Kind: clustersim.AdminCreateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 2,
						Template: singleContainerTpl("ghcr.io/example/web:v1"),
					},
				},
			},
			CustomEvents: []clustersim.CustomScriptEvent{
				{
					AtMs: 5,
					Tag:  "corrupt-health-node-0",
					Fn: func(ctx context.Context, h *clustersim.ControllerHarness) error {
						ok, _, err := h.RootStore().Txn(ctx, nil, []store.Op{{
							Type:  store.OpPut,
							Key:   corruptKey,
							Value: []byte("{corrupt"),
						}})
						if err != nil || !ok {
							return fmt.Errorf("inject corrupt health record: (%v, %v)", ok, err)
						}
						return nil
					},
				},
				{
					AtMs: repairAtMs,
					Tag:  "verify-blocked-and-repair",
					Fn: func(ctx context.Context, h *clustersim.ControllerHarness) error {
						for _, name := range []string{"web-0", "web-1"} {
							doc, err := h.Objects().Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: name})
							if err != nil {
								return fmt.Errorf("get %s before repair: %w", name, err)
							}
							u, err := controller.DecodeUnitItem(doc)
							if err != nil {
								return err
							}
							if u.Spec.Placement != nil {
								return fmt.Errorf("%s was placed while health record was corrupt: %+v", name, u.Spec.Placement)
							}
						}
						return h.NodeHealth().Delete(ctx, "node-0")
					},
				},
			},
		}
	}

	ev1, err := clustersim.RunEvaluatedControllerSim(buildCfg(), clustersim.EvalOptions{Scenario: "corrupt-health-blocks-then-repairs"})
	if err != nil {
		t.Fatalf("harness error: %v", err)
	}
	if ev1.Err != nil {
		t.Fatalf("evaluation failed: %v", ev1.Err)
	}
	for _, w := range ev1.Sim.Writes {
		if w.Role == clustersim.RolePlacement && w.NowMs < repairAtMs {
			t.Fatalf("placement wrote %s on %v at %dms while health record was corrupt", w.Op, w.Object, w.NowMs)
		}
	}
	sawCorruptStep := false
	for _, st := range ev1.Sim.Steps {
		if st.Controller == clustersim.ControllerPlacement && st.NowMs < repairAtMs && errors.Is(st.Err, nodehealth.ErrCorruptRecord) {
			if st.Requeue {
				t.Fatalf("corrupt health step unexpectedly requeued: %+v", st)
			}
			sawCorruptStep = true
		}
	}
	if !sawCorruptStep {
		t.Fatal("expected placement step to observe nodehealth.ErrCorruptRecord before repair")
	}

	units := decodeUnitsByName(t, ev1.Sim.FinalStore)
	for _, name := range []string{"web-0", "web-1"} {
		u := units[name]
		if u.Spec.Placement == nil || u.Spec.Placement.Node != "node-0" {
			t.Fatalf("%s placement after repair = %+v, want node-0", name, u.Spec.Placement)
		}
		cond := u.Status.Conditions[work.ConditionScheduled]
		if cond.State != "true" || cond.Reason != "Placed" {
			t.Fatalf("%s Scheduled after repair = %+v, want true/Placed", name, cond)
		}
	}

	ev2, err := clustersim.RunEvaluatedControllerSim(buildCfg(), clustersim.EvalOptions{Scenario: "corrupt-health-blocks-then-repairs"})
	if err != nil || ev2.Err != nil {
		t.Fatalf("second run failed: err=%v evalErr=%v", err, ev2.Err)
	}
	if ev2.Sim.TraceHash != ev1.Sim.TraceHash {
		t.Fatalf("non-deterministic TraceHash: %s != %s", ev2.Sim.TraceHash, ev1.Sim.TraceHash)
	}
}

func TestClusterSimNodeHealthDeviceAndLinkUpdatesDoNotFailPlacementTxn(t *testing.T) {
	const (
		tenantName = "alpha"
		seed       = uint64(92005)
	)
	runOnce := func() (*clustersim.EvaluatedRun, []int64, store.Rev, store.Rev) {
		var (
			healthUpdateTimes []int64
			node0RevBefore    store.Rev
			node0RevAfter     store.Rev
		)
		updateTimes := []int64{60, 68, 76, 84, 92, 100, 108, 116, 124, 132, 140}
		states := []nodehealth.State{nodehealth.StateDegraded, nodehealth.StateFailed, nodehealth.StateHealthy}

		customEvents := make([]clustersim.CustomScriptEvent, 0, len(updateTimes)+2)
		customEvents = append(customEvents, clustersim.CustomScriptEvent{
			AtMs: 5,
			Tag:  "snapshot-node0-rev-before",
			Fn: func(ctx context.Context, h *clustersim.ControllerHarness) error {
				rec, err := h.Nodes().Get(ctx, "node-0")
				if err != nil {
					return err
				}
				node0RevBefore = rec.ModRev
				return nil
			},
		})
		for i, atMs := range updateTimes {
			idx := i
			ts := atMs
			customEvents = append(customEvents, clustersim.CustomScriptEvent{
				AtMs: ts,
				Tag:  fmt.Sprintf("health-update-%d", idx),
				Fn: func(ctx context.Context, h *clustersim.ControllerHarness) error {
					cur, _, err := h.NodeHealth().Get(ctx, "node-0")
					if err != nil {
						return err
					}
					st := states[idx%len(states)]
					p := nodehealth.Patch{
						SetDevices: map[string]nodehealth.EntryInput{
							"nvidia.com/gpu=0": {State: st, Reason: fmt.Sprintf("gpu-%d", idx)},
						},
						SetLinks: map[string]nodehealth.EntryInput{
							"nvlink/0": {State: st, Reason: fmt.Sprintf("link-%d", idx)},
						},
					}
					_, out, err := h.NodeHealth().ApplyPatch(ctx, cur, p, 1000+ts)
					if err != nil {
						return err
					}
					if out != nodehealth.Committed {
						return fmt.Errorf("ApplyPatch at %dms outcome = %v, want Committed", ts, out)
					}
					healthUpdateTimes = append(healthUpdateTimes, h.Queue().NowMs())
					return nil
				},
			})
		}
		customEvents = append(customEvents, clustersim.CustomScriptEvent{
			AtMs: 160,
			Tag:  "snapshot-node0-rev-after",
			Fn: func(ctx context.Context, h *clustersim.ControllerHarness) error {
				rec, err := h.Nodes().Get(ctx, "node-0")
				if err != nil {
					return err
				}
				node0RevAfter = rec.ModRev
				return nil
			},
		})

		cfg := clustersim.ControllerSimConfig{
			Seed:                    seed,
			Tenant:                  tenantName,
			Nodes:                   []string{"node-0", "node-1"},
			Controllers:             clustersim.DefaultControllerSpecs(tenantName),
			MaxDelayMs:              10,
			NodeTickMs:              200,
			ResyncInterval:          500 * time.Millisecond,
			QuiescenceMs:            170,
			RetainWriteObservations: true,
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs: 10,
					Kind: clustersim.AdminCreateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 4,
						Template: singleContainerTpl("ghcr.io/example/web:v1"),
					},
				},
			},
			CustomEvents: customEvents,
		}
		ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{Scenario: "concurrent-device-link-health"})
		if err != nil {
			t.Fatalf("harness error: %v", err)
		}
		return ev, healthUpdateTimes, node0RevBefore, node0RevAfter
	}

	ev1, updateTimes, revBefore, revAfter := runOnce()
	if ev1.Err != nil {
		t.Fatalf("evaluation failed: %v", ev1.Err)
	}
	if revBefore == 0 || revAfter != revBefore {
		t.Fatalf("/sys/nodes/node-0 ModRev changed during device/link health updates: before=%d after=%d", revBefore, revAfter)
	}

	var (
		placementApplies int
		firstPlacementMs int64
		lastPlacementMs  int64
	)
	for _, w := range ev1.Sim.Writes {
		if w.Role != clustersim.RolePlacement || w.Op != "apply" {
			continue
		}
		if w.Err != nil {
			t.Fatalf("placement Apply failed during concurrent device/link health updates: obj=%v err=%v class=%v",
				w.Object, w.Err, w.Conflict)
		}
		if placementApplies == 0 || w.NowMs < firstPlacementMs {
			firstPlacementMs = w.NowMs
		}
		if w.NowMs > lastPlacementMs {
			lastPlacementMs = w.NowMs
		}
		placementApplies++
	}
	if placementApplies != 4 {
		t.Fatalf("placement Apply count = %d, want 4", placementApplies)
	}
	concurrentUpdates := 0
	for _, ts := range updateTimes {
		if ts >= firstPlacementMs && ts <= lastPlacementMs {
			concurrentUpdates++
		}
	}
	if concurrentUpdates == 0 {
		t.Fatalf("expected device/link health updates within placement window [%d, %d], updateTimes=%v",
			firstPlacementMs, lastPlacementMs, updateTimes)
	}

	units := decodeUnitsByName(t, ev1.Sim.FinalStore)
	for _, name := range []string{"web-0", "web-1", "web-2", "web-3"} {
		u := units[name]
		if u.Spec.Placement == nil || u.Spec.Placement.Node != "node-0" {
			t.Fatalf("%s placement = %+v, want node-0", name, u.Spec.Placement)
		}
	}

	ev2, _, _, _ := runOnce()
	if ev2.Err != nil {
		t.Fatalf("second run evaluation failed: %v", ev2.Err)
	}
	if ev2.Sim.TraceHash != ev1.Sim.TraceHash {
		t.Fatalf("non-deterministic TraceHash: %s != %s", ev2.Sim.TraceHash, ev1.Sim.TraceHash)
	}
}

type livenessProposalEvent struct {
	TimeMs     int64
	Aggregator string
	Kind       liveness.ProposalKind
	Node       string
	Outcome    liveness.Outcome
}

type nodeWatchRecordEvent struct {
	TimeMs int64
	Record liveness.Record
}

type livenessDecouplingConfig struct {
	seed                      uint64
	withHealthWrites          bool
	sabotageRewriteNodeRecord bool
}

type livenessDecouplingResult struct {
	Proposals                   []livenessProposalEvent
	NodeUpdates                 map[string][]nodeWatchRecordEvent
	FinalNodes                  []liveness.Record
	HealthWrites                int
	HealthWritesDuringRound     int
	HealthWritesDuringGrace     int
	WatchEventsDuringHealth     int
	NodeModRevBumpsDuringHealth int
}

func runLivenessDecouplingScenario(t *testing.T, cfg livenessDecouplingConfig) livenessDecouplingResult {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	aggIDs := []string{"agg-0", "agg-1", "agg-2"}
	nodeNames := []string{"node-0", "node-1", "node-2", "node-3", "node-4", "node-5"}

	startWall := time.UnixMilli(1_700_000_000_000)
	liveRng := sim.NewDetRandStream(cfg.seed, 1)
	q := sim.NewQueueAt(cfg.seed, startWall)
	root := memstore.New()
	liveReg := liveness.NewRegistryWithClock(root, q.Clock())
	healthReg := nodehealth.NewRegistryWithClock(root, q.Clock())

	initialRecs := make([]liveness.Record, 0, len(nodeNames))
	for i, n := range nodeNames {
		rec, err := liveReg.Register(ctx, n, []string{fmt.Sprintf("rack-%d", i%2)}, startWall.UnixMilli())
		if err != nil {
			t.Fatalf("Register(%s): %v", n, err)
		}
		initialRecs = append(initialRecs, rec)
	}
	startRev, err := root.CurrentRev(ctx)
	if err != nil {
		t.Fatalf("CurrentRev: %v", err)
	}
	watchStream, err := root.Watch(ctx, keyspace.NodesPrefix, startRev+1)
	if err != nil {
		t.Fatalf("Watch(/sys/nodes/): %v", err)
	}

	type simAgg struct {
		id      string
		engine  *liveness.AggregatorEngine
		records map[string]liveness.Record
	}
	type simNode struct {
		name    string
		engine  *liveness.NodeEngine
		stopped bool
	}

	rankedFn := func(node string) []string { return hrw.Ranked(node, aggIDs) }
	aggs := make([]*simAgg, 0, len(aggIDs))
	aggByID := make(map[string]*simAgg, len(aggIDs))
	for _, id := range aggIDs {
		engCfg := liveness.DefaultAggregatorEngineConfig(id, aggIDs)
		engCfg.Detector.RoundBase = uint64(1) << 32
		engCfg.Detector.EvictionGrace = 5_000
		eng, err := liveness.NewAggregatorEngine(engCfg)
		if err != nil {
			t.Fatalf("NewAggregatorEngine(%s): %v", id, err)
		}
		recs := make(map[string]liveness.Record, len(initialRecs))
		for _, r := range initialRecs {
			recs[r.Node] = r
			eng.Observed(0, r)
		}
		a := &simAgg{id: id, engine: eng, records: recs}
		aggs = append(aggs, a)
		aggByID[id] = a
	}

	nodes := make([]*simNode, 0, len(nodeNames))
	nodeByName := make(map[string]*simNode, len(nodeNames))
	for _, nName := range nodeNames {
		eng, err := liveness.NewNodeEngine(agent.DefaultConfig(nName, rankedFn))
		if err != nil {
			t.Fatalf("NewNodeEngine(%s): %v", nName, err)
		}
		sn := &simNode{name: nName, engine: eng}
		nodes = append(nodes, sn)
		nodeByName[nName] = sn
	}

	res := livenessDecouplingResult{
		NodeUpdates: make(map[string][]nodeWatchRecordEvent, len(nodeNames)),
	}
	roundOpen := make(map[string]bool)

	drainNodesWatch := func(duringHealth bool) {
		curRev, err := root.CurrentRev(ctx)
		if err != nil {
			t.Fatalf("CurrentRev: %v", err)
		}
		if err := watchStream.RequestProgress(ctx); err != nil {
			t.Fatalf("RequestProgress: %v", err)
		}
		for {
			ev, ok := <-watchStream.Events()
			if !ok {
				t.Fatalf("nodes watch closed: %v", watchStream.Err())
			}
			if ev.Type == store.EventProgress {
				if ev.Rev >= curRev {
					return
				}
				continue
			}
			if ev.Type != store.EventPut {
				continue
			}
			nodeName := strings.TrimPrefix(ev.Key, keyspace.NodesPrefix)
			rec, err := liveness.DecodeRecord(nodeName, ev.Value, ev.Rev)
			if err != nil {
				t.Fatalf("DecodeRecord(%s): %v", nodeName, err)
			}
			if duringHealth {
				res.WatchEventsDuringHealth++
			}
			res.NodeUpdates[nodeName] = append(res.NodeUpdates[nodeName], nodeWatchRecordEvent{
				TimeMs: q.NowMs(),
				Record: rec,
			})
			if rec.State != detector.StateReady {
				roundOpen[nodeName] = false
			}
			for _, a := range aggs {
				a.records[nodeName] = rec
				a.engine.Observed(q.NowMs(), rec)
			}
		}
	}

	var sendMsgs func(msgs []liveness.Message)
	sendMsgs = func(msgs []liveness.Message) {
		for _, m := range msgs {
			if (m.Kind == liveness.MsgVoteRequest || m.Kind == liveness.MsgProbeRequest) && !m.From.Node {
				roundOpen[m.Node] = true
			}
			msg := m
			delay := 1 + liveRng.Int64N(10)
			q.ScheduleAfter(delay, func() {
				if msg.To.Node {
					sn := nodeByName[msg.To.ID]
					if sn == nil || sn.stopped {
						return
					}
					sendMsgs(sn.engine.Handle(q.NowMs(), msg))
					return
				}
				a := aggByID[msg.To.ID]
				if a == nil {
					return
				}
				sendMsgs(a.engine.Handle(q.NowMs(), msg))
			})
		}
	}

	executeProposals := func(a *simAgg, props []liveness.Proposal) {
		wall := q.Clock().Now().UnixMilli()
		for _, p := range props {
			cur, ok := a.records[p.Node]
			if !ok || cur.ModRev != p.ModRev {
				continue
			}
			var (
				out liveness.Outcome
				err error
			)
			switch p.Kind {
			case liveness.ProposeReady:
				out, err = liveReg.SetReady(ctx, cur, wall)
			case liveness.ProposeNotReady:
				out, err = liveReg.SetNotReady(ctx, cur, wall)
			case liveness.ProposeEvictable:
				out, err = liveReg.GrantEviction(ctx, cur, wall, len(nodes))
			}
			if err != nil {
				t.Fatalf("proposal %d on %s: %v", p.Kind, p.Node, err)
			}
			res.Proposals = append(res.Proposals, livenessProposalEvent{
				TimeMs:     q.NowMs(),
				Aggregator: a.id,
				Kind:       p.Kind,
				Node:       p.Node,
				Outcome:    out,
			})
			if out == liveness.Committed {
				drainNodesWatch(false)
			}
		}
	}

	const (
		tickMs   = int64(100)
		stopAtMs = int64(5_000)
		endAtMs  = int64(25_000)
	)

	var schedAgg func(a *simAgg, delay int64)
	schedAgg = func(a *simAgg, delay int64) {
		q.ScheduleAfter(delay, func() {
			if q.NowMs() > endAtMs {
				return
			}
			msgs, props := a.engine.Tick(q.NowMs())
			sendMsgs(msgs)
			executeProposals(a, props)
			schedAgg(a, tickMs)
		})
	}
	for i, a := range aggs {
		schedAgg(a, int64(i)*17)
	}

	var schedNode func(n *simNode, delay int64)
	schedNode = func(n *simNode, delay int64) {
		q.ScheduleAfter(delay, func() {
			if q.NowMs() > endAtMs {
				return
			}
			if !n.stopped {
				sendMsgs(n.engine.Tick(q.NowMs()))
			}
			schedNode(n, tickMs)
		})
	}
	for i, sn := range nodes {
		schedNode(sn, int64(i)*13)
	}

	q.ScheduleAt(stopAtMs, func() {
		nodeByName["node-0"].stopped = true
	})

	if cfg.withHealthWrites {
		devStates := []nodehealth.State{nodehealth.StateDegraded, nodehealth.StateFailed, nodehealth.StateHealthy}
		step := 0
		for ts := int64(4_500); ts <= 20_000; ts += 200 {
			curStep := step
			step++
			q.ScheduleAt(ts, func() {
				wall := q.Clock().Now().UnixMilli()
				for _, target := range []string{"node-0", "node-1"} {
					beforeNode, err := liveReg.Get(ctx, target)
					if err != nil {
						t.Fatalf("liveReg.Get(%s): %v", target, err)
					}
					if target == "node-0" {
						if roundOpen["node-0"] && beforeNode.State == detector.StateReady {
							res.HealthWritesDuringRound++
						}
						if beforeNode.State == detector.StateNotReady && !beforeNode.Evictable {
							res.HealthWritesDuringGrace++
						}
					}

					curH, _, err := healthReg.Get(ctx, target)
					if err != nil {
						t.Fatalf("healthReg.Get(%s): %v", target, err)
					}
					var (
						out nodehealth.Outcome
					)
					switch curStep % 4 {
					case 0:
						_, out, err = healthReg.SetCordon(ctx, curH, fmt.Sprintf("maint-%d", curStep), wall)
					case 1:
						st := devStates[(curStep/4)%len(devStates)]
						_, out, err = healthReg.SetDeviceHealth(ctx, curH, "nvidia.com/gpu=0", st, fmt.Sprintf("dev-%d", curStep), wall)
					case 2:
						st := devStates[(curStep/4)%len(devStates)]
						_, out, err = healthReg.SetLinkHealth(ctx, curH, "nvlink/0", st, fmt.Sprintf("link-%d", curStep), wall)
					case 3:
						_, out, err = healthReg.ClearCordon(ctx, curH)
					}
					if err != nil || out != nodehealth.Committed {
						t.Fatalf("health write step=%d node=%s = (%v, %v), want Committed", curStep, target, out, err)
					}
					res.HealthWrites++

					if cfg.sabotageRewriteNodeRecord {
						nKey := keyspace.NodesPrefix + target
						kv, _, gerr := root.Get(ctx, nKey, 0)
						if gerr != nil {
							t.Fatalf("sabotage Get(%s): %v", nKey, gerr)
						}
						ok, _, terr := root.Txn(ctx,
							[]store.Cmp{{Key: nKey, Op: store.CmpEqual, ModRev: kv.ModRev}},
							[]store.Op{{Type: store.OpPut, Key: nKey, Value: kv.Value}},
						)
						if terr != nil || !ok {
							t.Fatalf("sabotage Put(%s) = (%v, %v)", nKey, ok, terr)
						}
					}

					afterNode, err := liveReg.Get(ctx, target)
					if err != nil {
						t.Fatalf("liveReg.Get(%s) after health write: %v", target, err)
					}
					if afterNode.ModRev != beforeNode.ModRev {
						res.NodeModRevBumpsDuringHealth++
					}
					drainNodesWatch(true)
				}
			})
		}
	}

	q.RunUntil(endAtMs)

	finalRecs, _, err := liveReg.List(ctx)
	if err != nil {
		t.Fatalf("liveReg.List: %v", err)
	}
	res.FinalNodes = finalRecs
	return res
}

func compareLivenessDecouplingRuns(base, cand livenessDecouplingResult) error {
	if cand.WatchEventsDuringHealth != 0 {
		return fmt.Errorf("health writes emitted %d /sys/nodes/ watch events, want 0", cand.WatchEventsDuringHealth)
	}
	if cand.NodeModRevBumpsDuringHealth != 0 {
		return fmt.Errorf("health writes bumped /sys/nodes/<node> ModRev %d times, want 0", cand.NodeModRevBumpsDuringHealth)
	}
	if !slices.Equal(base.Proposals, cand.Proposals) {
		return fmt.Errorf("liveness proposals diverged:\nbase=%+v\ncand=%+v", base.Proposals, cand.Proposals)
	}
	if len(base.FinalNodes) != len(cand.FinalNodes) {
		return fmt.Errorf("final node count %d != %d", len(cand.FinalNodes), len(base.FinalNodes))
	}
	for i := range base.FinalNodes {
		b, c := base.FinalNodes[i], cand.FinalNodes[i]
		if b.Node != c.Node || b.State != c.State || b.Evictable != c.Evictable || b.Since != c.Since || !slices.Equal(b.Topology, c.Topology) {
			return fmt.Errorf("final /sys/nodes/%s record diverged: base=%+v cand=%+v", b.Node, b, c)
		}
		if b.Node != "node-0" && b.ModRev != c.ModRev {
			return fmt.Errorf("untouched /sys/nodes/%s ModRev diverged: base=%d cand=%d", b.Node, b.ModRev, c.ModRev)
		}
	}
	for node, bEvs := range base.NodeUpdates {
		cEvs := cand.NodeUpdates[node]
		if len(bEvs) != len(cEvs) {
			return fmt.Errorf("/sys/nodes/%s update count diverged: base=%d cand=%d", node, len(bEvs), len(cEvs))
		}
		for i := range bEvs {
			if bEvs[i].TimeMs != cEvs[i].TimeMs ||
				bEvs[i].Record.State != cEvs[i].Record.State ||
				bEvs[i].Record.Evictable != cEvs[i].Record.Evictable ||
				bEvs[i].Record.Since != cEvs[i].Record.Since {
				return fmt.Errorf("/sys/nodes/%s update[%d] diverged: base=%+v cand=%+v", node, i, bEvs[i], cEvs[i])
			}
		}
	}
	return nil
}

func TestClusterSimNodeHealthDecoupledFromLiveness(t *testing.T) {
	const seed = uint64(92006)

	baseline := runLivenessDecouplingScenario(t, livenessDecouplingConfig{
		seed:             seed,
		withHealthWrites: false,
	})
	var sawNotReady, sawEvictable bool
	for _, p := range baseline.Proposals {
		if p.Node == "node-0" && p.Outcome == liveness.Committed {
			switch p.Kind {
			case liveness.ProposeNotReady:
				sawNotReady = true
			case liveness.ProposeEvictable:
				sawEvictable = true
			}
		}
	}
	if !sawNotReady || !sawEvictable {
		t.Fatalf("baseline did not complete NotReady+Evictable on node-0: notReady=%v evictable=%v proposals=%+v",
			sawNotReady, sawEvictable, baseline.Proposals)
	}

	withHealth := runLivenessDecouplingScenario(t, livenessDecouplingConfig{
		seed:             seed,
		withHealthWrites: true,
	})
	if withHealth.HealthWrites == 0 || withHealth.HealthWritesDuringRound == 0 || withHealth.HealthWritesDuringGrace == 0 {
		t.Fatalf("health writes did not overlap liveness phases: total=%d duringRound=%d duringGrace=%d",
			withHealth.HealthWrites, withHealth.HealthWritesDuringRound, withHealth.HealthWritesDuringGrace)
	}
	if err := compareLivenessDecouplingRuns(baseline, withHealth); err != nil {
		t.Fatalf("interleaved node-health writes affected liveness: %v", err)
	}
	withHealth2 := runLivenessDecouplingScenario(t, livenessDecouplingConfig{
		seed:             seed,
		withHealthWrites: true,
	})
	if !slices.Equal(withHealth.Proposals, withHealth2.Proposals) || len(withHealth.FinalNodes) != len(withHealth2.FinalNodes) {
		t.Fatalf("non-deterministic liveness+nodehealth replay")
	}
	for i := range withHealth.FinalNodes {
		a, b := withHealth.FinalNodes[i], withHealth2.FinalNodes[i]
		if a.Node != b.Node || a.State != b.State || a.Evictable != b.Evictable || a.Since != b.Since || a.ModRev != b.ModRev || !slices.Equal(a.Topology, b.Topology) {
			t.Fatalf("non-deterministic final node[%d]: %+v != %+v", i, a, b)
		}
	}

	// Negative control: if a health write also rewrites /sys/nodes/<node>, both the comparison and proposal timeline must diverge.
	sabotaged := runLivenessDecouplingScenario(t, livenessDecouplingConfig{
		seed:                      seed,
		withHealthWrites:          true,
		sabotageRewriteNodeRecord: true,
	})
	if err := compareLivenessDecouplingRuns(baseline, sabotaged); err == nil {
		t.Fatal("negative control failed: rewriting /sys/nodes/<node> during health writes was not detected")
	}
	if slices.Equal(baseline.Proposals, sabotaged.Proposals) {
		t.Fatal("negative control failed: rewriting /sys/nodes/<node> did not alter liveness proposals")
	}
}
