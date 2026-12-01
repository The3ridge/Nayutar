package clustersim_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/work"
)

type ctrlAllowAllRefs struct{}

func (ctrlAllowAllRefs) Authorize(refs.Request) bool { return true }

var (
	ctrlAdmin     = refs.Principal{Type: "User", ID: "admin"}
	ctrlWorkload  = refs.Principal{Type: "ServiceAccount", ID: "workload"}
	ctrlPlacement = refs.Principal{Type: "ServiceAccount", ID: "unit-placement"}
	ctrlRogue     = refs.Principal{Type: "User", ID: "rogue"}
)

func ctrlScopeResolver(p refs.Principal, obj keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
	switch p {
	case ctrlAdmin:
		return "User:admin", ownership.RootScope(ownership.PermAll), nil
	case ctrlRogue:
		return "User:rogue", ownership.RootScope(ownership.PermAll), nil
	case ctrlWorkload:
		if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
			return "ServiceAccount:workload", work.WorkloadUnitScope(), nil
		}
		return "ServiceAccount:workload", ownership.RootScope(ownership.PermRegular), nil
	case ctrlPlacement:
		if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
			return "ServiceAccount:unit-placement", work.PlacementUnitScope(), nil
		}
		return "", ownership.Scope{}, errors.New("unit-placement only writes unit objects")
	default:
		return "", ownership.Scope{}, errors.New("unknown principal")
	}
}

type ctrlInstantClock struct {
	now time.Time
}

func (c *ctrlInstantClock) Now() time.Time { return c.now }

func (c *ctrlInstantClock) After(d time.Duration) <-chan time.Time {
	c.now = c.now.Add(d)
	ch := make(chan time.Time, 1)
	ch <- c.now
	return ch
}

func (c *ctrlInstantClock) NewTimer(d time.Duration) sim.Timer {
	ch := c.After(d)
	return ctrlInstantTimer{ch: ch}
}

type ctrlInstantTimer struct{ ch <-chan time.Time }

func (t ctrlInstantTimer) C() <-chan time.Time      { return t.ch }
func (t ctrlInstantTimer) Stop() bool               { return true }
func (t ctrlInstantTimer) Reset(time.Duration) bool { return false }

// ctrlFaultBackend deterministically injects transient CAS revision conflicts and
// records exact write attempts (used to assert K201 causes 0 RoC retries).
type ctrlFaultBackend struct {
	controller.Backend
	q              *sim.Queue
	rng            sim.Rand
	partitioned    bool
	casInjectCount int
	applyCalls     int
	patchCalls     int
	statusCalls    int
	k201Observed   int
	k201ExtraCalls int
	retryOnK201    bool // sabotage mutation hook
}

func (b *ctrlFaultBackend) Apply(ctx context.Context, tenantName string, p refs.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.applyCalls++
	if b.partitioned {
		b.q.Record("apply-partition-drop", p.Type+":"+p.ID)
		return resource.ApplyResult{}, errors.New("simulated network partition")
	}
	if b.casInjectCount < 8 && b.rng.Int64N(3) == 0 {
		b.casInjectCount++
		b.q.Record("inject-cas-apply", p.Type+":"+p.ID, strconv.Itoa(b.applyCalls))
		return resource.ApplyResult{}, &envelope.Error{
			Kind:   envelope.ErrConflict,
			Path:   resource.RevisionPath,
			Detail: "injected concurrent CAS modification",
		}
	}
	res, err := b.Backend.Apply(ctx, tenantName, p, decl, opts)
	if errors.Is(err, ownership.ErrOwnershipConflict) {
		b.k201Observed++
		if b.retryOnK201 {
			b.k201ExtraCalls++
		}
		b.q.Record("apply-k201", p.Type+":"+p.ID)
		return res, err
	}
	b.q.Record("apply-ok", p.Type+":"+p.ID, strconv.FormatBool(res.Created))
	return res, err
}

func (b *ctrlFaultBackend) PatchStatus(ctx context.Context, tenantName string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
	b.patchCalls++
	if b.partitioned {
		b.q.Record("patch-status-partition-drop", obj.Name)
		return lkal.Record{}, errors.New("simulated network partition")
	}
	if b.casInjectCount < 10 && b.rng.Int64N(4) == 0 {
		b.casInjectCount++
		b.q.Record("inject-cas-patch-status", obj.Name, strconv.Itoa(b.patchCalls))
		return lkal.Record{}, &patch.Error{
			Kind:   patch.Conflict,
			Path:   resource.RevisionPath,
			Detail: "injected patchStatus revision mismatch",
		}
	}
	res, err := b.Backend.PatchStatus(ctx, tenantName, obj, ops)
	b.q.Record("patch-status", obj.Name, strconv.FormatBool(err == nil))
	return res, err
}

func (b *ctrlFaultBackend) UpdateStatus(ctx context.Context, tenantName string, cand lkal.Record) (lkal.Record, error) {
	b.statusCalls++
	if b.partitioned {
		return lkal.Record{}, errors.New("simulated network partition")
	}
	res, err := b.Backend.UpdateStatus(ctx, tenantName, cand)
	b.q.Record("update-status", strconv.FormatBool(err == nil))
	return res, err
}

type ctrlSimMutations struct {
	injectOutOfScopeWrite bool
	retryOnK201           bool
	skipEvictionReconcile bool
	skipStatusConverge    bool
}

type ctrlSimResult struct {
	traceHash       string
	scopeViolations int64
	casInjected     int
	k201Calls       int
	restarts        int
	partitions      int
	evictions       int
}

func runTwoLayerControllerSim(seed uint64, mut ctrlSimMutations) (ctrlSimResult, error) {
	ctx := context.Background()
	const tenantName = "alpha"

	q := sim.NewQueue(seed)
	clk := &ctrlInstantClock{now: sim.DefaultEpoch}
	root := memstore.New()
	tReg := tenant.NewRegistry(root)
	if err := tReg.Register(ctx, tenantName); err != nil {
		return ctrlSimResult{}, err
	}
	view, err := tReg.View(ctx, tenantName)
	if err != nil {
		return ctrlSimResult{}, err
	}
	objs := resource.NewObjects(view, resource.Config{
		Now:           clk.Now,
		Rand:          sim.RandReader(q.SubRand(10)),
		Tenant:        tenantName,
		Schemas:       work.Schemas(),
		Authorizer:    ctrlAllowAllRefs{},
		ScopeResolver: ctrlScopeResolver,
	})
	nReg := liveness.NewRegistryWithClock(root, clk)
	baseBackend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
		tenantName: {Objects: objs, Store: view},
	}, nReg)
	fb := &ctrlFaultBackend{
		Backend:     baseBackend,
		q:           q,
		rng:         q.SubRand(20),
		retryOnK201: mut.retryOnK201,
	}

	// Register 3 nodes and mark all Ready.
	nodeNames := []string{"node-0", "node-1", "node-2"}
	for i, n := range nodeNames {
		rec, err := nReg.Register(ctx, n, "rack-0", int64(100+i))
		if err != nil {
			return ctrlSimResult{}, err
		}
		if out, err := nReg.SetReady(ctx, rec, int64(200+i)); err != nil || out != liveness.Committed {
			return ctrlSimResult{}, fmt.Errorf("SetReady(%s): (%v, %v)", n, out, err)
		}
		q.Record("node-ready", n)
	}

	var scopeViolations int64
	makeClients := func(incarnation uint64) (*controller.ScopedClient, *controller.ScopedClient, error) {
		onViolation := func(req controller.Request, err error) {
			scopeViolations++
			q.Record("scope-violation", req.Verb.String(), err.Error())
		}
		wlScope := controller.WorkloadControllerScope(tenantName)
		plScope := controller.UnitPlacementControllerScope(tenantName)
		if !controller.ScopesDisjoint(wlScope, plScope) {
			return nil, nil, errors.New("workload and placement scopes are not disjoint")
		}
		wlC, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:            wlScope,
			Principal:        ctrlWorkload,
			Backend:          fb,
			Clock:            clk,
			Rand:             q.SubRand(100 + incarnation*2),
			OnScopeViolation: onViolation,
		})
		if err != nil {
			return nil, nil, err
		}
		plC, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:            plScope,
			Principal:        ctrlPlacement,
			Backend:          fb,
			Clock:            clk,
			Rand:             q.SubRand(101 + incarnation*2),
			OnScopeViolation: onViolation,
		})
		if err != nil {
			return nil, nil, err
		}
		return wlC, plC, nil
	}

	wlClient, plClient, err := makeClients(1)
	if err != nil {
		return ctrlSimResult{}, err
	}

	var (
		simErr       error
		restarts     int
		partitions   int
		evictions    int
		k201WriteCnt int
		incarnation  uint64 = 1
	)
	recordErr := func(err error) {
		if err != nil && simErr == nil {
			simErr = err
		}
	}

	// driveNodeExecution runs core/node/lifecycle purely for every placed unit on healthy nodes
	// and projects lifecycle.State into unit status via PatchStatus (preserving Scheduled/Evicted).
	driveNodeExecution := func() error {
		recs, _, err := nReg.List(ctx)
		if err != nil {
			return err
		}
		healthy := make(map[string]bool, len(recs))
		for _, r := range recs {
			if r.State == detector.StateReady && !r.Evictable {
				healthy[r.Node] = true
			}
		}
		list, err := objs.List(ctx, work.GroupWork, work.KindUnit, resource.ListOptions{})
		if err != nil {
			return err
		}
		for _, doc := range list.Items {
			u, err := controller.DecodeUnitItem(doc)
			if err != nil {
				return err
			}
			if u.Spec.Placement == nil || !healthy[u.Spec.Placement.Node] {
				if u.Status.Phase == work.PhaseRunning {
					uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: u.Name}
					stoppedSt := lifecycle.State{Phase: lifecycle.PhaseStopped}
					stoppedPhase := work.ProjectLifecyclePhase(stoppedSt)
					if _, err := objs.PatchStatus(ctx, uObj, []patch.Op{
						{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(u.Revision)},
						{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum(stoppedPhase)},
						{Kind: patch.OpSet, Path: "status/condition/" + work.ConditionReady, Value: lkal.Record{Fields: []lkal.Field{
							{Key: "state", Value: lkal.Enum("false")},
							{Key: "reason", Value: lkal.String("NodeEvicted")},
						}}},
					}); err != nil {
						return err
					}
					q.Record("node-stop-unit", u.Name, string(stoppedPhase))
				}
				continue
			}
			specRec, _ := work.EncodeUnitSpec(u.Spec)
			nodeUnit, err := work.ToNodeUnit(tenantName, u.Name, specRec)
			if err != nil {
				return err
			}
			// Drive pure lifecycle state machine to Running.
			st := lifecycle.InitState()
			st = lifecycle.ApplyEvent(nodeUnit.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvStartRequested, NowMs: q.NowMs()})
			st = lifecycle.ApplyEvent(nodeUnit.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvNetnsCreated, NowMs: q.NowMs()})
			for idx := range nodeUnit.Lifecycle.CNICount {
				st = lifecycle.ApplyEvent(nodeUnit.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvCNIAdded, CNIIndex: idx, NowMs: q.NowMs()})
			}
			st = lifecycle.ApplyEvent(nodeUnit.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvImageReady, NowMs: q.NowMs()})
			st = lifecycle.ApplyEvent(nodeUnit.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvContainerCreated, NowMs: q.NowMs()})
			st = lifecycle.ApplyEvent(nodeUnit.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvTaskStarted, NowMs: q.NowMs()})
			phase := work.ProjectLifecyclePhase(st)
			if u.Status.Phase == phase && u.Status.AssignedNode == u.Spec.Placement.Node &&
				u.Status.Conditions[work.ConditionReady].State == "true" {
				continue
			}
			uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: u.Name}
			if _, err := objs.PatchStatus(ctx, uObj, []patch.Op{
				{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(u.Revision)},
				{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum(phase)},
				{Kind: patch.OpSet, Path: "status/assignedNode", Value: lkal.String(u.Spec.Placement.Node)},
				{Kind: patch.OpSet, Path: "status/condition/" + work.ConditionReady, Value: lkal.Record{Fields: []lkal.Field{
					{Key: "state", Value: lkal.Enum("true")},
					{Key: "reason", Value: lkal.String("Running")},
				}}},
			}); err != nil {
				return err
			}
			q.Record("node-run-unit", u.Name, u.Spec.Placement.Node, string(phase))
		}
		return nil
	}

	scheduleReconcilePass := func(atMs int64, tag string, runPlacement, runWorkload bool) {
		delay := q.SubRand(30).Int64N(15)
		q.ScheduleAt(atMs+delay, func() {
			if simErr != nil {
				return
			}
			if runWorkload {
				err := controller.ExecuteWorkloadReconcile(ctx, wlClient, tenantName, "web")
				q.Record("pass-wl", tag, strconv.FormatBool(err == nil))
				if err != nil && !fb.partitioned && !errors.Is(err, controller.ErrConflictBudgetExhausted) {
					recordErr(err)
					return
				}
			}
			if runPlacement {
				list, err := objs.List(ctx, work.GroupWork, work.KindUnit, resource.ListOptions{})
				if err != nil {
					recordErr(err)
					return
				}
				for _, doc := range list.Items {
					u, derr := controller.DecodeUnitItem(doc)
					if derr != nil {
						recordErr(derr)
						return
					}
					if u.Name == "rogue-k201" {
						continue
					}
					err := controller.ExecutePlacementReconcile(ctx, plClient, tenantName, u.Name)
					q.Record("pass-pl", tag, u.Name, strconv.FormatBool(err == nil))
					if err != nil && !fb.partitioned && !errors.Is(err, controller.ErrConflictBudgetExhausted) {
						recordErr(err)
						return
					}
				}
			}
		})
	}

	// 1. Create workload web (replicas=3, image=web:v1).
	q.ScheduleAt(10, func() {
		spec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 3,
			Template: work.ContainerTemplate{Image: "ghcr.io/example/web:v1"},
		})
		if err != nil {
			recordErr(err)
			return
		}
		if _, err := objs.Create(ctx, ctrlAdmin, controller.BuildSpecEnvelope(
			keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"},
			0,
			spec,
		)); err != nil {
			recordErr(err)
			return
		}
		q.Record("create-workload", "web", "3", "v1")
	})

	// 2. Initial reconcile with delayed/reordered execution.
	scheduleReconcilePass(30, "initial", true, true)
	q.ScheduleAt(80, func() { recordErr(driveNodeExecution()) })

	// 3. Inject network partition + controller crash/restart while updating workload to v2 replicas=2.
	q.ScheduleAt(120, func() {
		fb.partitioned = true
		partitions++
		q.Record("partition-start")
	})
	scheduleReconcilePass(130, "during-partition", true, true)
	q.ScheduleAt(160, func() {
		// Controller crash + restart: fresh clients with new PRNG streams.
		incarnation++
		var err error
		wlClient, plClient, err = makeClients(incarnation)
		if err != nil {
			recordErr(err)
			return
		}
		restarts++
		fb.partitioned = false
		q.Record("controller-restart-and-heal", strconv.FormatUint(incarnation, 10))
	})

	// 4. Mark node-0 NotReady + Evictable=true (eviction permit granted) and update workload web -> v2, replicas=2.
	q.ScheduleAt(200, func() {
		rec, err := nReg.Get(ctx, "node-0")
		if err != nil {
			recordErr(err)
			return
		}
		if out, err := nReg.SetNotReady(ctx, rec, 300); err != nil || out != liveness.Committed {
			recordErr(fmt.Errorf("SetNotReady(node-0): (%v, %v)", out, err))
			return
		}
		rec, err = nReg.Get(ctx, "node-0")
		if err != nil {
			recordErr(err)
			return
		}
		if out, err := nReg.GrantEviction(ctx, rec, 400, len(nodeNames)); err != nil || out != liveness.Committed {
			recordErr(fmt.Errorf("GrantEviction(node-0): (%v, %v)", out, err))
			return
		}
		evictions++
		q.Record("node-evicted", "node-0")

		cur, err := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"})
		if err != nil {
			recordErr(err)
			return
		}
		spec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 2,
			Template: work.ContainerTemplate{Image: "ghcr.io/example/web:v2"},
		})
		if _, err := objs.Update(ctx, ctrlAdmin, controller.BuildSpecEnvelope(
			keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"},
			controller.EnvelopeRevision(cur),
			spec,
		)); err != nil {
			recordErr(err)
			return
		}
		q.Record("update-workload", "web", "2", "v2")
	})
	q.ScheduleAt(210, func() { recordErr(driveNodeExecution()) })

	// 5. Inject K201 foreign ownership conflict on a dedicated unit and verify 0 RoC retries.
	q.ScheduleAt(240, func() {
		rogueObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "rogue-k201"}
		rSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Template: work.ContainerTemplate{Image: "rogue:v1"},
		})
		if _, err := objs.Apply(ctx, ctrlRogue, controller.BuildSpecEnvelope(rogueObj, 0, rSpec), resource.ApplyOptions{}); err != nil {
			recordErr(err)
			return
		}
		// Temporarily disable random CAS injection for the deterministic K201 probe.
		savedCAS := fb.casInjectCount
		fb.casInjectCount = 100
		before := fb.applyCalls
		wantedSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Template: work.ContainerTemplate{Image: "ghcr.io/example/web:v2"},
		})
		_, err := wlClient.CheckThenApply(ctx, tenantName, rogueObj, nil, func(_ *lkal.Record) (lkal.Record, bool, error) {
			return wantedSpec, true, nil
		})
		k201WriteCnt = (fb.applyCalls - before) + fb.k201ExtraCalls
		fb.casInjectCount = savedCAS
		if !errors.Is(err, ownership.ErrOwnershipConflict) {
			recordErr(fmt.Errorf("expected K201 on rogue-k201, got %v", err))
			return
		}
		q.Record("k201-probe", strconv.Itoa(k201WriteCnt))
	})

	// Optional sabotage mutation: attempt out-of-scope write through ScopedClient.
	if mut.injectOutOfScopeWrite {
		q.ScheduleAt(250, func() {
			pRec, _ := work.EncodePlacement(work.Placement{Node: "node-1", Epoch: 1})
			_, _ = wlClient.CheckThenApply(ctx, tenantName, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}, nil, func(_ *lkal.Record) (lkal.Record, bool, error) {
				return lkal.Record{Fields: []lkal.Field{{Key: "placement", Value: pRec}}}, true, nil
			})
		})
	}

	// 6. Post-fault healing & convergence passes.
	scheduleReconcilePass(280, "post-fault-1", !mut.skipEvictionReconcile, true)
	scheduleReconcilePass(330, "post-fault-2", !mut.skipEvictionReconcile, true)
	q.ScheduleAt(380, func() { recordErr(driveNodeExecution()) })
	if !mut.skipStatusConverge {
		scheduleReconcilePass(420, "settle", !mut.skipEvictionReconcile, true)
	}

	q.Drain()
	if simErr != nil {
		return ctrlSimResult{}, simErr
	}

	res := ctrlSimResult{
		traceHash:       q.TraceHash(),
		scopeViolations: scopeViolations + wlClient.ScopeViolations() + plClient.ScopeViolations(),
		casInjected:     fb.casInjectCount,
		k201Calls:       k201WriteCnt,
		restarts:        restarts,
		partitions:      partitions,
		evictions:       evictions,
	}

	// Invariant (a): zero InScope violations.
	if res.scopeViolations != 0 {
		return res, fmt.Errorf("invariant (a) violated: scopeViolations = %d, want 0", res.scopeViolations)
	}
	// Invariant (b): K201 ownership conflict stops immediately with 0 retries (exact write count == 1).
	if res.k201Calls != 1 {
		return res, fmt.Errorf("invariant (b) violated: K201 triggered %d Apply calls, want 1 (0 retries)", res.k201Calls)
	}
	// Invariant (c): full convergence of workload -> units -> healthy placement & eviction.
	wlDoc, err := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"})
	if err != nil {
		return res, fmt.Errorf("invariant (c) get workload: %w", err)
	}
	wlItem, err := controller.DecodeWorkloadItem(wlDoc)
	if err != nil {
		return res, err
	}
	if wlItem.Status.DesiredUnits != 2 || wlItem.Status.CurrentUnits != 2 || wlItem.Status.ReadyUnits != 2 ||
		wlItem.Status.ObservedGeneration != wlItem.Generation ||
		wlItem.Status.Conditions[work.ConditionReady].State != "true" ||
		wlItem.Status.Conditions[work.ConditionProgressing].State != "false" {
		return res, fmt.Errorf("invariant (c) workload status not converged: %+v (gen=%d)", wlItem.Status, wlItem.Generation)
	}
	for _, uName := range []string{"web-0", "web-1"} {
		uDoc, err := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: uName})
		if err != nil {
			return res, fmt.Errorf("invariant (c) missing %s: %w", uName, err)
		}
		u, err := controller.DecodeUnitItem(uDoc)
		if err != nil {
			return res, err
		}
		if u.Spec.Template.Image != "ghcr.io/example/web:v2" {
			return res, fmt.Errorf("invariant (c) unit %s image=%q, want v2", uName, u.Spec.Template.Image)
		}
		if u.Spec.Placement == nil || u.Spec.Placement.Node == "node-0" || u.Spec.Placement.Node != "node-1" || u.Spec.Placement.Epoch < 2 {
			return res, fmt.Errorf("invariant (c) unit %s placement=%+v, want evicted off node-0 onto node-1 epoch>=2", uName, u.Spec.Placement)
		}
		if u.Status.Phase != work.PhaseRunning || u.Status.AssignedNode != "node-1" ||
			u.Status.Conditions[work.ConditionScheduled].State != "true" ||
			u.Status.Conditions[work.ConditionReady].State != "true" {
			return res, fmt.Errorf("invariant (c) unit %s status not converged: %+v", uName, u.Status)
		}
	}
	if _, err := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-2"}); !errors.Is(err, resource.ErrNotFound) {
		return res, fmt.Errorf("invariant (c) surplus unit web-2 still present (err=%v)", err)
	}
	if res.casInjected == 0 || res.restarts == 0 || res.partitions == 0 || res.evictions == 0 {
		return res, fmt.Errorf("simulation did not exercise all fault classes: %+v", res)
	}

	return res, nil
}

func TestControllerClusterSim100RunsDeterministicTraceHash(t *testing.T) {
	const seed = uint64(38001)
	base, err := runTwoLayerControllerSim(seed, ctrlSimMutations{})
	if err != nil {
		t.Fatalf("baseline seed %d failed: %v", seed, err)
	}
	for run := 1; run < 100; run++ {
		got, err := runTwoLayerControllerSim(seed, ctrlSimMutations{})
		if err != nil {
			t.Fatalf("run %d failed: %v", run, err)
		}
		if got.traceHash != base.traceHash {
			t.Fatalf("run %d TraceHash = %s, want %s", run, got.traceHash, base.traceHash)
		}
	}

	// Distinct seeds produce distinct deterministic traces while satisfying all invariants.
	other, err := runTwoLayerControllerSim(seed^0x9e3779b97f4a7c15, ctrlSimMutations{})
	if err != nil {
		t.Fatalf("distinct seed failed: %v", err)
	}
	if other.traceHash == base.traceHash {
		t.Fatalf("distinct seeds produced identical TraceHash %s", base.traceHash)
	}
	if !slices.Contains([]string{base.traceHash}, base.traceHash) {
		t.Fatal("unreachable")
	}
}

func TestControllerClusterSimInvariantsCatchSabotage(t *testing.T) {
	cases := []struct {
		name string
		mut  ctrlSimMutations
	}{
		{"out-of-scope write attempt", ctrlSimMutations{injectOutOfScopeWrite: true}},
		{"retry on K201 conflict", ctrlSimMutations{retryOnK201: true}},
		{"skip eviction placement reconcile", ctrlSimMutations{skipEvictionReconcile: true}},
		{"skip workload status convergence", ctrlSimMutations{skipStatusConverge: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := runTwoLayerControllerSim(38001, tc.mut); err == nil {
				t.Fatalf("expected sabotage mutation %q to fail an invariant, got nil", tc.name)
			}
		})
	}
	t.Run("no mutation", func(t *testing.T) {
		if _, err := runTwoLayerControllerSim(38001, ctrlSimMutations{}); err != nil {
			t.Fatalf("clean run failed: %v", err)
		}
	})
}
