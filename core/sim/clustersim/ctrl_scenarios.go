package clustersim

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

const (
	// DefaultEvalSeedCount is the standard evaluation seed count N=200 (seeds 1..200, ADR 0015/0064).
	DefaultEvalSeedCount = 200
	// SelectionSeedStart is the first ADR 0070 selection seed, strictly disjoint from 1..200.
	SelectionSeedStart uint64 = 100001
	// DefaultSelectionSeedCount is the selection sweep set size (seeds 100001..100200).
	DefaultSelectionSeedCount = 200

	// Recorded per-scenario delay bounds D (ms) selected by ADR 0070 sweep over {2,5,10,20,50,100,200,400}
	// on disjoint selection seeds 100001..100200 (N=200, smallest D maximizing distinct untimed 5-tuple
	// signatures without synthetic sys/nodes watch notifications; all three scenarios reached 200/200
	// distinct signatures at D=2 ms with 200/200 informational real-CAS runs).
	DelayMsMonotoneEvictK201       int64 = 2
	DelayMsRevertingLifecycle      int64 = 2
	DelayMsMultiWorkloadContention int64 = 2
)

// SelectionSeeds returns count consecutive ADR 0070 selection seeds starting at SelectionSeedStart.
func SelectionSeeds(count int) []uint64 {
	if count <= 0 {
		count = DefaultSelectionSeedCount
	}
	out := make([]uint64, count)
	for i := range count {
		out[i] = SelectionSeedStart + uint64(i)
	}
	return out
}

// EvalSeeds returns count consecutive evaluation seeds 1..count.
func EvalSeeds(count int) []uint64 {
	if count <= 0 {
		count = DefaultEvalSeedCount
	}
	out := make([]uint64, count)
	for i := range count {
		out[i] = uint64(i + 1)
	}
	return out
}

// ControllerScenario defines one named simulation scenario, its recorded ADR 0070 delay bound D,
// and config builders for fault-free, fault-phase, and jitter-free reference execution.
type ControllerScenario struct {
	Name                  string
	Description           string
	DelayMs               int64
	ExpectIntermediate    bool
	ExpectUnobserved      bool
	BuildFaultFreeConfig  func(seed uint64, delayMs int64) ControllerSimConfig
	BuildFaultPhaseConfig func(seed uint64, delayMs int64) ControllerSimConfig
	BuildReferenceConfig  func(seed uint64) ControllerSimConfig
	ValidateFrozenDesired func(desired DesiredClusterState) error
}

// StandardControllerScenarios returns the complete set of monotone, reverting, and multi-instance
// contention scenarios for the unified controller clustersim suite.
func StandardControllerScenarios() []ControllerScenario {
	return []ControllerScenario{
		MonotoneEvictK201Scenario(),
		RevertingLifecycleScenario(),
		MultiWorkloadContentionScenario(),
	}
}

type k201CountingBackend struct {
	controller.Backend
	applyCalls int
}

func (b *k201CountingBackend) Apply(ctx context.Context, t string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.applyCalls++
	return b.Backend.Apply(ctx, t, p, decl, opts)
}

// RunK201ForeignOwnershipProbe verifies through a fresh ScopedClient that attempting to overwrite
// a unit owned by PrincipalRogue returns K201 with exactly 1 Apply attempt (0 RoC retries).
func RunK201ForeignOwnershipProbe(ctx context.Context, h *ControllerHarness, tenantName, unitName string) (int, error) {
	rogueObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: unitName}
	base := controller.NewObjectsBackend(map[string]controller.TenantObjects{
		tenantName: {Objects: h.Objects(), Store: h.RawStore()},
	}, h.Nodes(), h.NodeHealth())
	counter := &k201CountingBackend{Backend: base}
	probeClient, err := controller.NewScopedClient(controller.ClientConfig{
		Scope:     controller.WorkloadControllerScope(tenantName),
		Principal: PrincipalWorkload,
		Backend:   counter,
		Clock:     h.Queue().Clock(),
		Rand:      h.Queue().SubRand(controllerStreamBase + 999),
	})
	if err != nil {
		return 0, err
	}
	wantedSpec, err := work.EncodeUnitSpec(work.UnitSpec{
		Containers: map[string]work.ContainerSpec{
			"main": {Order: 10, Image: "ghcr.io/example/web:v2"},
		},
	})
	if err != nil {
		return 0, err
	}
	_, aerr := probeClient.CheckThenApply(ctx, tenantName, rogueObj, nil, func(*lkal.Record) (lkal.Record, bool, error) {
		return wantedSpec, true, nil
	})
	if !errors.Is(aerr, ownership.ErrOwnershipConflict) {
		return counter.applyCalls, fmt.Errorf("expected K201 on %s, got %v", unitName, aerr)
	}
	if counter.applyCalls != 1 {
		return counter.applyCalls, fmt.Errorf("K201 on %s triggered %d Apply calls, want 1 (0 retries)", unitName, counter.applyCalls)
	}
	h.Queue().Record("k201-probe", unitName, strconv.Itoa(counter.applyCalls))
	return counter.applyCalls, nil
}

// MonotoneEvictK201Scenario runs a monotone rollout/scale-down (3->2, v1->v2 retiring env TMP),
// node-0 eviction, an unowned rogue-k201 ownership-conflict probe (0 RoC retries), and in fault-phase
// runs a workload network partition + restart leaving unit-placement alive across quiescence.
func MonotoneEvictK201Scenario() ControllerScenario {
	const tenantName = "alpha"
	finalTpl := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"main": {
				Order: 10,
				Image: "ghcr.io/example/web:v2",
				Env:   map[string]string{"MODE": "wave1"},
			},
			"sidecar": {
				Order: 20,
				Image: "ghcr.io/example/proxy:v2",
			},
		},
	}
	base := func(seed uint64, delayMs int64, withFaults bool) ControllerSimConfig {
		cfg := ControllerSimConfig{
			Seed:           seed,
			Tenant:         tenantName,
			Nodes:          []string{"node-0", "node-1", "node-2"},
			Controllers:    DefaultControllerSpecs(tenantName),
			MaxDelayMs:     delayMs,
			NodeTickMs:     DefaultNodeTickMs,
			ResyncInterval: controller.DefaultResyncInterval,
			QuiescenceMs:   202,
			AdminWrites: []AdminWrite{
				{
					AtMs: 10,
					Kind: AdminCreateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 3,
						Template: work.UnitTemplate{
							Containers: map[string]work.ContainerSpec{
								"main": {
									Order: 10,
									Image: "ghcr.io/example/web:v1",
									Env:   map[string]string{"MODE": "init", "TMP": "1"},
								},
								"sidecar": {
									Order: 20,
									Image: "ghcr.io/example/proxy:v1",
								},
							},
						},
					},
				},
				{
					AtMs:      180,
					Kind:      AdminApplyUnit,
					Name:      "rogue-k201",
					Principal: PrincipalRogue,
					Unit: work.UnitSpec{
						Containers: map[string]work.ContainerSpec{
							"main": {Order: 10, Image: "rogue:v1"},
						},
					},
				},
				{
					AtMs: 200,
					Kind: AdminUpdateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 2,
						Template: finalTpl,
					},
				},
			},
			NodeEvents: []NodeScriptEvent{
				{AtMs: 200, Node: "node-0", Kind: NodeEvict},
			},
			CustomEvents: []CustomScriptEvent{
				{
					AtMs: 185,
					Tag:  "k201-probe",
					Fn: func(ctx context.Context, h *ControllerHarness) error {
						_, err := RunK201ForeignOwnershipProbe(ctx, h, tenantName, "rogue-k201")
						return err
					},
				},
			},
		}
		if withFaults {
			// Partition workload during node-tick status updates (100ms..160ms) so RunnerCore exercises
			// real requeue/recovery on ErrReadFailed, then restart workload while keeping unit-placement alive.
			cfg.LifecycleEvents = []ControllerLifecycleEvent{
				{AtMs: 95, Controller: ControllerWorkload, Kind: LifecyclePartitionStart},
				{AtMs: 165, Controller: ControllerWorkload, Kind: LifecyclePartitionEnd},
				{AtMs: 170, Controller: ControllerWorkload, Kind: LifecycleRestart},
			}
		}
		return cfg
	}
	return ControllerScenario{
		Name:               "monotone-evict-k201",
		Description:        "Monotone scale-down 3->2, v1->v2 (retire env TMP), node-0 eviction, rogue-k201 probe, workload partition+restart",
		DelayMs:            DelayMsMonotoneEvictK201,
		ExpectIntermediate: true,
		ExpectUnobserved:   false,
		BuildFaultFreeConfig: func(seed uint64, delayMs int64) ControllerSimConfig {
			return base(seed, delayMs, false)
		},
		BuildFaultPhaseConfig: func(seed uint64, delayMs int64) ControllerSimConfig {
			return base(seed, delayMs, true)
		},
		BuildReferenceConfig: func(seed uint64) ControllerSimConfig {
			cfg := base(seed, JitterFreeDelayMs, false)
			cfg.JitterFree = true
			return cfg
		},
		ValidateFrozenDesired: func(desired DesiredClusterState) error {
			return validateSingleWorkloadDesired(desired, "web", 2, finalTpl, "node-0")
		},
	}
}

// RevertingLifecycleScenario executes a reverting admin script (replicas 2->3->2, image v1->v2->v1,
// plus an admin-created surplus owned unit web-extra) so both intermediate and unobserved Sieve
// perturbation families are non-empty and fire naturally.
func RevertingLifecycleScenario() ControllerScenario {
	const tenantName = "alpha"
	v1Tpl := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"main": {
				Order: 10,
				Image: "ghcr.io/example/web:v1",
				Env:   map[string]string{"MODE": "base"},
			},
		},
	}
	v2Tpl := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"main": {
				Order: 10,
				Image: "ghcr.io/example/web:v2",
				Env:   map[string]string{"MODE": "canary"},
			},
		},
	}
	base := func(seed uint64, delayMs int64) ControllerSimConfig {
		return ControllerSimConfig{
			Seed:           seed,
			Tenant:         tenantName,
			Nodes:          []string{"node-0", "node-1", "node-2"},
			Controllers:    DefaultControllerSpecs(tenantName),
			MaxDelayMs:     delayMs,
			NodeTickMs:     DefaultNodeTickMs,
			ResyncInterval: controller.DefaultResyncInterval,
			QuiescenceMs:   322,
			AdminWrites: []AdminWrite{
				{
					AtMs: 10,
					Kind: AdminCreateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 2,
						Template: v1Tpl,
					},
				},
				{
					AtMs: 80,
					Kind: AdminApplyUnit,
					Name: "web-extra",
					Unit: work.UnitSpecFromTemplate(lkal.Ref{work.QualifiedWorkload, "web"}, v1Tpl, nil, nil),
				},
				{
					AtMs: 150,
					Kind: AdminUpdateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 3,
						Template: v2Tpl,
					},
				},
				{
					AtMs: 260,
					Kind: AdminUpdateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 2,
						Template: v1Tpl,
					},
				},
			},
			NodeEvents: []NodeScriptEvent{
				{AtMs: 320, Node: "node-0", Kind: NodeEvict},
			},
		}
	}
	return ControllerScenario{
		Name:               "reverting-lifecycle",
		Description:        "Reverting script (replicas 2->3->2, image v1->v2->v1) + admin surplus web-extra + node-0 eviction",
		DelayMs:            DelayMsRevertingLifecycle,
		ExpectIntermediate: true,
		ExpectUnobserved:   true,
		BuildFaultFreeConfig: func(seed uint64, delayMs int64) ControllerSimConfig {
			return base(seed, delayMs)
		},
		BuildFaultPhaseConfig: func(seed uint64, delayMs int64) ControllerSimConfig {
			return base(seed, delayMs)
		},
		BuildReferenceConfig: func(seed uint64) ControllerSimConfig {
			cfg := base(seed, JitterFreeDelayMs)
			cfg.JitterFree = true
			return cfg
		},
		ValidateFrozenDesired: func(desired DesiredClusterState) error {
			return validateSingleWorkloadDesired(desired, "web", 2, v1Tpl, "node-0")
		},
	}
}

// MultiWorkloadContentionScenario replaces legacy contention_clustersim_test.go with two concurrent
// workload controller replicas (wl-a, wl-b) plus unit-placement driving real store CAS conflicts,
// stale first-read writes, depth-2 stale conflicts, self conflicts, and live RoC retries with zero
// injected errors.
func MultiWorkloadContentionScenario() ControllerScenario {
	const tenantName = "alpha"
	v1Tpl := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"main": {
				Order: 10,
				Image: "ghcr.io/example/web:v1",
				Env:   map[string]string{"MODE": "init", "TMP": "1"},
			},
			"sidecar": {
				Order: 20,
				Image: "ghcr.io/example/proxy:v1",
			},
		},
	}
	v2Tpl := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"main": {
				Order: 10,
				Image: "ghcr.io/example/web:v2",
				Env:   map[string]string{"MODE": "wave1"},
			},
		},
	}
	v3Tpl := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"main": {
				Order: 10,
				Image: "ghcr.io/example/web:v3",
				Env:   map[string]string{"MODE": "final"},
			},
		},
	}
	base := func(seed uint64, delayMs int64) ControllerSimConfig {
		return ControllerSimConfig{
			Seed:   seed,
			Tenant: tenantName,
			Nodes:  []string{"node-0", "node-1"},
			Controllers: []ControllerSpec{
				{Name: "wl-a", Role: RoleWorkload, Tenant: tenantName},
				{Name: "wl-b", Role: RoleWorkload, Tenant: tenantName},
				{Name: ControllerPlacement, Role: RolePlacement, Tenant: tenantName},
			},
			MaxDelayMs:     delayMs,
			NodeTickMs:     DefaultNodeTickMs,
			ResyncInterval: controller.DefaultResyncInterval,
			QuiescenceMs:   97,
			AdminWrites: []AdminWrite{
				{
					AtMs: 5,
					Kind: AdminCreateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 3,
						Template: v1Tpl,
					},
				},
				{
					AtMs: 45,
					Kind: AdminUpdateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 2,
						Template: v2Tpl,
					},
				},
				{
					AtMs: 95,
					Kind: AdminUpdateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 1,
						Template: v3Tpl,
					},
				},
			},
			NodeEvents: []NodeScriptEvent{
				{AtMs: 45, Node: "node-0", Kind: NodeEvict},
			},
		}
	}
	return ControllerScenario{
		Name:               "multi-workload-contention",
		Description:        "Two concurrent workload controllers (wl-a, wl-b) + unit-placement over v1(3)->v2(2,prune)->v3(1) + node-0 eviction",
		DelayMs:            DelayMsMultiWorkloadContention,
		ExpectIntermediate: true,
		ExpectUnobserved:   false,
		BuildFaultFreeConfig: func(seed uint64, delayMs int64) ControllerSimConfig {
			return base(seed, delayMs)
		},
		BuildFaultPhaseConfig: func(seed uint64, delayMs int64) ControllerSimConfig {
			return base(seed, delayMs)
		},
		BuildReferenceConfig: func(seed uint64) ControllerSimConfig {
			cfg := base(seed, JitterFreeDelayMs)
			cfg.JitterFree = true
			return cfg
		},
		ValidateFrozenDesired: func(desired DesiredClusterState) error {
			return validateSingleWorkloadDesired(desired, "web", 1, v3Tpl, "node-0")
		},
	}
}

// ContainerRemovalPruneScenario creates a 2-container workload, lets child units reach Running,
// removes one peer container from the workload template, and verifies child units are pruned
// to the remaining container set.
func ContainerRemovalPruneScenario() ControllerScenario {
	const tenantName = "alpha"
	initTpl := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"main": {
				Order: 10,
				Image: "ghcr.io/example/web:v1",
				Env:   map[string]string{"MODE": "multi"},
			},
			"sidecar": {
				Order: 20,
				Image: "ghcr.io/example/proxy:v1",
			},
		},
	}
	finalTpl := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"main": {
				Order: 10,
				Image: "ghcr.io/example/web:v1",
				Env:   map[string]string{"MODE": "multi"},
			},
		},
	}
	base := func(seed uint64, delayMs int64) ControllerSimConfig {
		return ControllerSimConfig{
			Seed:           seed,
			Tenant:         tenantName,
			Nodes:          []string{"node-0", "node-1"},
			Controllers:    DefaultControllerSpecs(tenantName),
			MaxDelayMs:     delayMs,
			NodeTickMs:     DefaultNodeTickMs,
			ResyncInterval: controller.DefaultResyncInterval,
			QuiescenceMs:   160,
			AdminWrites: []AdminWrite{
				{
					AtMs: 10,
					Kind: AdminCreateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 2,
						Template: initTpl,
					},
				},
				{
					AtMs: 150,
					Kind: AdminUpdateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 2,
						Template: finalTpl,
					},
				},
			},
		}
	}
	return ControllerScenario{
		Name:               "container-removal-prune",
		Description:        "Remove sidecar container from 2-container workload template and prune child units",
		DelayMs:            DelayMsMonotoneEvictK201,
		ExpectIntermediate: true,
		ExpectUnobserved:   false,
		BuildFaultFreeConfig: func(seed uint64, delayMs int64) ControllerSimConfig {
			return base(seed, delayMs)
		},
		BuildFaultPhaseConfig: func(seed uint64, delayMs int64) ControllerSimConfig {
			return base(seed, delayMs)
		},
		BuildReferenceConfig: func(seed uint64) ControllerSimConfig {
			cfg := base(seed, JitterFreeDelayMs)
			cfg.JitterFree = true
			return cfg
		},
		ValidateFrozenDesired: func(desired DesiredClusterState) error {
			return validateSingleWorkloadDesired(desired, "web", 2, finalTpl, "")
		},
	}
}

// RuntimeClassOnlyChangeScenario creates a 2-container workload with the default runtimeClass,
// updates only runtimeClass while keeping all containers unchanged, and verifies convergence.
func RuntimeClassOnlyChangeScenario() ControllerScenario {
	const tenantName = "alpha"
	containers := map[string]work.ContainerSpec{
		"main": {
			Order: 10,
			Image: "ghcr.io/example/web:v1",
		},
		"sidecar": {
			Order: 20,
			Image: "ghcr.io/example/proxy:v1",
		},
	}
	initTpl := work.UnitTemplate{
		Containers: containers,
	}
	finalTpl := work.UnitTemplate{
		Containers:   containers,
		RuntimeClass: "kata",
	}
	base := func(seed uint64, delayMs int64) ControllerSimConfig {
		return ControllerSimConfig{
			Seed:           seed,
			Tenant:         tenantName,
			Nodes:          []string{"node-0", "node-1"},
			Controllers:    DefaultControllerSpecs(tenantName),
			MaxDelayMs:     delayMs,
			NodeTickMs:     DefaultNodeTickMs,
			ResyncInterval: controller.DefaultResyncInterval,
			QuiescenceMs:   160,
			AdminWrites: []AdminWrite{
				{
					AtMs: 10,
					Kind: AdminCreateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 2,
						Template: initTpl,
					},
				},
				{
					AtMs: 150,
					Kind: AdminUpdateWorkload,
					Name: "web",
					Workload: work.WorkloadSpec{
						Replicas: 2,
						Template: finalTpl,
					},
				},
			},
		}
	}
	return ControllerScenario{
		Name:               "runtimeclass-only-change",
		Description:        "Update only spec/template/runtimeClass on a 2-container workload and converge child units",
		DelayMs:            DelayMsMonotoneEvictK201,
		ExpectIntermediate: true,
		ExpectUnobserved:   false,
		BuildFaultFreeConfig: func(seed uint64, delayMs int64) ControllerSimConfig {
			return base(seed, delayMs)
		},
		BuildFaultPhaseConfig: func(seed uint64, delayMs int64) ControllerSimConfig {
			return base(seed, delayMs)
		},
		BuildReferenceConfig: func(seed uint64) ControllerSimConfig {
			cfg := base(seed, JitterFreeDelayMs)
			cfg.JitterFree = true
			return cfg
		},
		ValidateFrozenDesired: func(desired DesiredClusterState) error {
			return validateSingleWorkloadDesired(desired, "web", 2, finalTpl, "")
		},
	}
}

// SweepScenarioDelayD executes the ADR 0070 D sweep over ControllerDelayCandidatesMs on selectionSeeds
// using the exact untimed 5-tuple signature (ADR 0065 D2).
func SweepScenarioDelayD(sc ControllerScenario, candidates []int64, selectionSeeds []uint64) (DelaySweepResult, error) {
	if len(candidates) == 0 {
		candidates = ControllerDelayCandidatesMs
	}
	if len(selectionSeeds) == 0 {
		selectionSeeds = SelectionSeeds(DefaultSelectionSeedCount)
	}
	var firstErr error
	res := SweepDelayD(candidates, selectionSeeds, func(delayMs int64, seed uint64) DelaySweepSample {
		if firstErr != nil {
			return DelaySweepSample{}
		}
		cfg := sc.BuildFaultFreeConfig(seed, delayMs)
		simRes, err := RunControllerSim(cfg)
		if err != nil {
			firstErr = fmt.Errorf("scenario %s D=%dms seed=%d: %w", sc.Name, delayMs, seed, err)
			return DelaySweepSample{}
		}
		return DelaySweepSample{
			Signature:          simRes.UntimedSignature,
			HasRealCASConflict: simRes.HasRealCASConflict,
		}
	})
	if firstErr != nil {
		return DelaySweepResult{}, firstErr
	}
	return res, nil
}

func validateSingleWorkloadDesired(desired DesiredClusterState, wlName string, wantReplicas int64, wantTpl work.UnitTemplate, evictedNode string) error {
	if len(desired.Workloads) != 1 || desired.Workloads[0].Name != wlName {
		return fmt.Errorf("expected single workload %q, got %+v", wlName, desired.Workloads)
	}
	dw := desired.Workloads[0]
	if dw.Spec.Replicas != wantReplicas {
		return fmt.Errorf("workload %q replicas=%d, want %d", wlName, dw.Spec.Replicas, wantReplicas)
	}
	if !controller.TemplateEquivalent(wantTpl, dw.Spec.Template) {
		return fmt.Errorf("workload %q template=%+v, want equivalent to %+v", wlName, dw.Spec.Template, wantTpl)
	}
	for _, n := range desired.Nodes {
		if n.Name == evictedNode {
			if n.State == detector.StateReady || !n.Evictable {
				return fmt.Errorf("node %q = {state:%v evictable:%v}, want {non-ready true}", evictedNode, n.State, n.Evictable)
			}
		} else if n.State != detector.StateReady || n.Evictable {
			return fmt.Errorf("node %q = {state:%v evictable:%v}, want {ready false}", n.Name, n.State, n.Evictable)
		}
	}
	return nil
}
