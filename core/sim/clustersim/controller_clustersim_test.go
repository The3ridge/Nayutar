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
	now         time.Time
	q           *sim.Queue
	extraWaitNs int64
}

func (c *ctrlInstantClock) Now() time.Time { return c.now }

func (c *ctrlInstantClock) After(d time.Duration) <-chan time.Time {
	wait := d + time.Duration(c.extraWaitNs)
	if c.q != nil {
		c.q.Record("clock-wait", strconv.FormatInt(wait.Nanoseconds(), 10))
	}
	c.now = c.now.Add(wait)
	ch := make(chan time.Time, 1)
	ch <- c.now
	return ch
}

func (c *ctrlInstantClock) NewTimer(d time.Duration) sim.Timer {
	ch := c.After(d)
	return ctrlInstantTimer{ch: ch}
}

func encodeRecordTrace(rec lkal.Record) string {
	b, err := resource.Encode(rec)
	if err != nil {
		return "encode-err:" + err.Error()
	}
	return string(b)
}

func encodePatchOpsTrace(ops []patch.Op) string {
	parts := make([]string, len(ops))
	for i, op := range ops {
		val := ""
		if op.Value != nil {
			f, err := lkal.FromJSON([]byte(`{"$lkal":"0.1"}`))
			if err != nil {
				val = "fromjson-err:" + err.Error()
			} else if err := f.Set("v", op.Value); err != nil {
				val = "set-err:" + err.Error()
			} else if raw, err := lkal.ToJSON(f, false); err != nil {
				val = "encode-err:" + err.Error()
			} else {
				val = string(raw)
			}
		}
		parts[i] = fmt.Sprintf("%d:%s=%s", op.Kind, op.Path, val)
	}
	return fmt.Sprintf("%v", parts)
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
	pruneCalls     int
	deleteCalls    int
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
	b.q.Record("apply-ok", p.Type+":"+p.ID, strconv.FormatBool(res.Created), encodeRecordTrace(decl))
	return res, err
}

func (b *ctrlFaultBackend) Prune(ctx context.Context, tenantName string, p refs.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.pruneCalls++
	if b.partitioned {
		b.q.Record("prune-partition-drop", p.Type+":"+p.ID)
		return resource.ApplyResult{}, errors.New("simulated network partition")
	}
	res, err := b.Backend.Prune(ctx, tenantName, p, decl, opts)
	b.q.Record("prune-ok", p.Type+":"+p.ID, strconv.FormatBool(err == nil), encodeRecordTrace(decl))
	return res, err
}

func (b *ctrlFaultBackend) Delete(ctx context.Context, tenantName string, obj keyspace.Object, rev int64) error {
	b.deleteCalls++
	if b.partitioned {
		b.q.Record("delete-partition-drop", obj.Name)
		return errors.New("simulated network partition")
	}
	err := b.Backend.Delete(ctx, tenantName, obj, rev)
	b.q.Record("delete", obj.Group+"/"+obj.Kind+"/"+obj.Name, strconv.FormatInt(rev, 10), strconv.FormatBool(err == nil))
	return err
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
	b.q.Record("patch-status", obj.Name, strconv.FormatBool(err == nil), encodePatchOpsTrace(ops))
	return res, err
}

func (b *ctrlFaultBackend) UpdateStatus(ctx context.Context, tenantName string, cand lkal.Record) (lkal.Record, error) {
	b.statusCalls++
	if b.partitioned {
		return lkal.Record{}, errors.New("simulated network partition")
	}
	res, err := b.Backend.UpdateStatus(ctx, tenantName, cand)
	b.q.Record("update-status", strconv.FormatBool(err == nil), encodeRecordTrace(cand))
	return res, err
}

type ctrlSimMutations struct {
	injectOutOfScopeWrite bool
	retryOnK201           bool
	skipEvictionReconcile bool
	skipStatusConverge    bool
	extraWaitNs           int64
	updateImageOverride   string
	updateReplicas        int64
}

type ctrlSimResult struct {
	traceHash       string
	scopeViolations int64
	casInjected     int
	deleteCalls     int
	k201Calls       int
	restarts        int
	partitions      int
	evictions       int
}

func runTwoLayerControllerSim(seed uint64, mut ctrlSimMutations) (ctrlSimResult, error) {
	ctx := context.Background()
	const tenantName = "alpha"

	q := sim.NewQueue(seed)
	clk := &ctrlInstantClock{now: sim.DefaultEpoch, q: q, extraWaitNs: mut.extraWaitNs}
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
		wantImage := "ghcr.io/example/web:v2"
		if mut.updateImageOverride != "" {
			wantImage = mut.updateImageOverride
		}
		wantReplicas := int64(2)
		if mut.updateReplicas > 0 {
			wantReplicas = mut.updateReplicas
		}
		spec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: wantReplicas,
			Template: work.ContainerTemplate{Image: wantImage},
		})
		if _, err := objs.Update(ctx, ctrlAdmin, controller.BuildSpecEnvelope(
			keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"},
			controller.EnvelopeRevision(cur),
			spec,
		)); err != nil {
			recordErr(err)
			return
		}
		q.Record("update-workload", "web", strconv.FormatInt(wantReplicas, 10), wantImage)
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
		deleteCalls:     fb.deleteCalls,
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
	wantImage := "ghcr.io/example/web:v2"
	if mut.updateImageOverride != "" {
		wantImage = mut.updateImageOverride
	}
	wantReplicas := int64(2)
	if mut.updateReplicas > 0 {
		wantReplicas = mut.updateReplicas
	}
	wlDoc, err := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"})
	if err != nil {
		return res, fmt.Errorf("invariant (c) get workload: %w", err)
	}
	wlItem, err := controller.DecodeWorkloadItem(wlDoc)
	if err != nil {
		return res, err
	}
	if wlItem.Status.DesiredUnits != wantReplicas || wlItem.Status.CurrentUnits != wantReplicas || wlItem.Status.ReadyUnits != wantReplicas ||
		wlItem.Status.ObservedGeneration != wlItem.Generation ||
		wlItem.Status.Conditions[work.ConditionReady].State != "true" ||
		wlItem.Status.Conditions[work.ConditionProgressing].State != "false" {
		return res, fmt.Errorf("invariant (c) workload status not converged: %+v (gen=%d)", wlItem.Status, wlItem.Generation)
	}
	for i := range int(wantReplicas) {
		uName := controller.UnitName("web", i)
		uDoc, err := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: uName})
		if err != nil {
			return res, fmt.Errorf("invariant (c) missing %s: %w", uName, err)
		}
		u, err := controller.DecodeUnitItem(uDoc)
		if err != nil {
			return res, err
		}
		if u.Spec.Template.Image != wantImage {
			return res, fmt.Errorf("invariant (c) unit %s image=%q, want %q", uName, u.Spec.Template.Image, wantImage)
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
	if wantReplicas < 3 {
		if _, err := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-2"}); !errors.Is(err, resource.ErrNotFound) {
			return res, fmt.Errorf("invariant (c) surplus unit web-2 still present (err=%v)", err)
		}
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

type noopTraceBackend struct {
	controller.Backend
}

func (noopTraceBackend) Apply(context.Context, string, refs.Principal, lkal.Record, resource.ApplyOptions) (resource.ApplyResult, error) {
	return resource.ApplyResult{Created: true}, nil
}

func (noopTraceBackend) Prune(context.Context, string, refs.Principal, lkal.Record, resource.ApplyOptions) (resource.ApplyResult, error) {
	return resource.ApplyResult{}, nil
}

func (noopTraceBackend) Delete(context.Context, string, keyspace.Object, int64) error {
	return nil
}

func (noopTraceBackend) UpdateStatus(context.Context, string, lkal.Record) (lkal.Record, error) {
	return lkal.Record{}, nil
}

func (noopTraceBackend) PatchStatus(context.Context, string, keyspace.Object, []patch.Op) (lkal.Record, error) {
	return lkal.Record{}, nil
}

func TestControllerClusterSimTraceHashSensitivity(t *testing.T) {
	const seed = uint64(38001)
	ctx := context.Background()
	base, err := runTwoLayerControllerSim(seed, ctrlSimMutations{})
	if err != nil {
		t.Fatalf("baseline failed: %v", err)
	}
	if base.deleteCalls == 0 {
		t.Fatal("baseline recorded 0 Delete calls")
	}

	t.Run("WaitDurationChangesTraceHash", func(t *testing.T) {
		got, err := runTwoLayerControllerSim(seed, ctrlSimMutations{extraWaitNs: int64(time.Millisecond)})
		if err != nil {
			t.Fatalf("perturbed wait run failed: %v", err)
		}
		if got.traceHash == base.traceHash {
			t.Fatalf("TraceHash insensitive to backoff wait duration: %s", got.traceHash)
		}
		t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		q1 := sim.NewQueue(1)
		q2 := sim.NewQueue(1)
		c1 := &ctrlInstantClock{now: t0, q: q1}
		c2 := &ctrlInstantClock{now: t0, q: q2}
		<-c1.After(5 * time.Millisecond)
		<-c2.After(6 * time.Millisecond)
		if q1.TraceHash() == q2.TraceHash() {
			t.Fatalf("isolated ctrlInstantClock.After TraceHash insensitive to wait duration: %s", q1.TraceHash())
		}
	})

	t.Run("WrittenPayloadChangesTraceHash", func(t *testing.T) {
		got, err := runTwoLayerControllerSim(seed, ctrlSimMutations{updateImageOverride: "ghcr.io/example/web:v2b"})
		if err != nil {
			t.Fatalf("perturbed payload run failed: %v", err)
		}
		if got.traceHash == base.traceHash {
			t.Fatalf("TraceHash insensitive to written payload content: %s", got.traceHash)
		}

		// Isolated backend checks with identical setup/metadata so stripping controller payload
		// tracing from Apply, Prune, UpdateStatus, or PatchStatus immediately fails this test.
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		newIsolatedBackend := func() (*sim.Queue, *ctrlFaultBackend) {
			q := sim.NewQueue(1)
			return q, &ctrlFaultBackend{
				Backend:        noopTraceBackend{},
				q:              q,
				rng:            sim.NewDetRand(1),
				casInjectCount: 100, // disable random CAS injection so only the write payload differs
			}
		}

		declA := controller.BuildSpecEnvelope(uObj, 1, lkal.Record{Fields: []lkal.Field{{Key: "image", Value: lkal.String("app:v1")}}})
		declB := controller.BuildSpecEnvelope(uObj, 1, lkal.Record{Fields: []lkal.Field{{Key: "image", Value: lkal.String("app:v2")}}})
		{
			q1, b1 := newIsolatedBackend()
			q2, b2 := newIsolatedBackend()
			_, _ = b1.Apply(ctx, "acme", ctrlWorkload, declA, resource.ApplyOptions{})
			_, _ = b2.Apply(ctx, "acme", ctrlWorkload, declB, resource.ApplyOptions{})
			if q1.TraceHash() == q2.TraceHash() {
				t.Fatalf("Apply TraceHash insensitive to written declaration payload: %s", q1.TraceHash())
			}
		}
		{
			q1, b1 := newIsolatedBackend()
			q2, b2 := newIsolatedBackend()
			_, _ = b1.Prune(ctx, "acme", ctrlWorkload, declA, resource.ApplyOptions{})
			_, _ = b2.Prune(ctx, "acme", ctrlWorkload, declB, resource.ApplyOptions{})
			if q1.TraceHash() == q2.TraceHash() {
				t.Fatalf("Prune TraceHash insensitive to written declaration payload: %s", q1.TraceHash())
			}
		}
		{
			stA := controller.BuildStatusEnvelope(wlObj, 1, lkal.Record{Fields: []lkal.Field{{Key: "readyUnits", Value: lkal.Int(0)}}})
			stB := controller.BuildStatusEnvelope(wlObj, 1, lkal.Record{Fields: []lkal.Field{{Key: "readyUnits", Value: lkal.Int(1)}}})
			q1, b1 := newIsolatedBackend()
			q2, b2 := newIsolatedBackend()
			_, _ = b1.UpdateStatus(ctx, "acme", stA)
			_, _ = b2.UpdateStatus(ctx, "acme", stB)
			if q1.TraceHash() == q2.TraceHash() {
				t.Fatalf("UpdateStatus TraceHash insensitive to written status payload: %s", q1.TraceHash())
			}
		}
		{
			opsA := []patch.Op{{Kind: patch.OpSet, Path: "status/condition/Scheduled", Value: lkal.String("Placed")}}
			opsB := []patch.Op{{Kind: patch.OpSet, Path: "status/condition/Scheduled", Value: lkal.String("Unschedulable")}}
			q1, b1 := newIsolatedBackend()
			q2, b2 := newIsolatedBackend()
			_, _ = b1.PatchStatus(ctx, "acme", uObj, opsA)
			_, _ = b2.PatchStatus(ctx, "acme", uObj, opsB)
			if q1.TraceHash() == q2.TraceHash() {
				t.Fatalf("PatchStatus TraceHash insensitive to written patch ops: %s", q1.TraceHash())
			}
		}
	})

	t.Run("DeleteOccurrenceChangesTraceHash", func(t *testing.T) {
		got, err := runTwoLayerControllerSim(seed, ctrlSimMutations{updateReplicas: 3})
		if err != nil {
			t.Fatalf("no-delete run failed: %v", err)
		}
		if got.deleteCalls != 0 {
			t.Fatalf("expected 0 Delete calls when replicas stay 3, got %d", got.deleteCalls)
		}
		if got.traceHash == base.traceHash {
			t.Fatalf("TraceHash insensitive to Delete occurrence: %s", got.traceHash)
		}

		// Isolated Delete check with zero setup events so stripping b.q.Record("delete", ...) fails immediately.
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-2"}
		qEmpty := sim.NewQueue(1)
		qDel1 := sim.NewQueue(1)
		qDel2 := sim.NewQueue(1)
		b1 := &ctrlFaultBackend{Backend: noopTraceBackend{}, q: qDel1, rng: sim.NewDetRand(1)}
		b2 := &ctrlFaultBackend{Backend: noopTraceBackend{}, q: qDel2, rng: sim.NewDetRand(1)}
		if err := b1.Delete(ctx, "acme", uObj, 7); err != nil {
			t.Fatalf("Delete(rev 7): %v", err)
		}
		if err := b2.Delete(ctx, "acme", uObj, 8); err != nil {
			t.Fatalf("Delete(rev 8): %v", err)
		}
		if qDel1.TraceHash() == qEmpty.TraceHash() {
			t.Fatalf("Delete did not change TraceHash from empty trace: %s", qDel1.TraceHash())
		}
		if qDel1.TraceHash() == qDel2.TraceHash() {
			t.Fatalf("Delete TraceHash insensitive to revision/arguments: %s", qDel1.TraceHash())
		}
	})
}

type k502PartitionBackend struct {
	controller.Backend
	q             *sim.Queue
	dropResponses bool
	applyCalls    int
	pruneCalls    int
	deleteCalls   int
	statusCalls   int
	patchCalls    int
	k502Committed int
}

func (b *k502PartitionBackend) Apply(ctx context.Context, tn string, p refs.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.applyCalls++
	res, err := b.Backend.Apply(ctx, tn, p, decl, opts)
	if err == nil && b.dropResponses {
		b.k502Committed++
		b.q.Record("k502-apply-committed", p.Type+":"+p.ID, encodeRecordTrace(decl))
		return resource.ApplyResult{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "committed but response lost"}
	}
	b.q.Record("k502-sim-apply", p.Type+":"+p.ID, strconv.FormatBool(err == nil), encodeRecordTrace(decl))
	return res, err
}

func (b *k502PartitionBackend) Prune(ctx context.Context, tn string, p refs.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.pruneCalls++
	res, err := b.Backend.Prune(ctx, tn, p, decl, opts)
	if err == nil && b.dropResponses {
		b.k502Committed++
		b.q.Record("k502-prune-committed", p.Type+":"+p.ID, encodeRecordTrace(decl))
		return resource.ApplyResult{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "committed but response lost"}
	}
	b.q.Record("k502-sim-prune", p.Type+":"+p.ID, strconv.FormatBool(err == nil), encodeRecordTrace(decl))
	return res, err
}

func (b *k502PartitionBackend) Delete(ctx context.Context, tn string, obj keyspace.Object, rev int64) error {
	b.deleteCalls++
	err := b.Backend.Delete(ctx, tn, obj, rev)
	if err == nil && b.dropResponses {
		b.k502Committed++
		b.q.Record("k502-delete-committed", obj.Name, strconv.FormatInt(rev, 10))
		return &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "committed but response lost"}
	}
	b.q.Record("k502-sim-delete", obj.Name, strconv.FormatInt(rev, 10), strconv.FormatBool(err == nil))
	return err
}

func (b *k502PartitionBackend) UpdateStatus(ctx context.Context, tn string, cand lkal.Record) (lkal.Record, error) {
	b.statusCalls++
	res, err := b.Backend.UpdateStatus(ctx, tn, cand)
	if err == nil && b.dropResponses {
		b.k502Committed++
		b.q.Record("k502-status-committed", encodeRecordTrace(cand))
		return lkal.Record{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "committed but response lost"}
	}
	b.q.Record("k502-sim-status", strconv.FormatBool(err == nil), encodeRecordTrace(cand))
	return res, err
}

func (b *k502PartitionBackend) PatchStatus(ctx context.Context, tn string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
	b.patchCalls++
	res, err := b.Backend.PatchStatus(ctx, tn, obj, ops)
	if err == nil && b.dropResponses {
		b.k502Committed++
		b.q.Record("k502-patch-committed", obj.Name, encodePatchOpsTrace(ops))
		return lkal.Record{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "committed but response lost"}
	}
	b.q.Record("k502-sim-patch", obj.Name, strconv.FormatBool(err == nil), encodePatchOpsTrace(ops))
	return res, err
}

func runCommittedResponseLostK502Sim(seed uint64) (traceHash string, k502Count int, err error) {
	ctx := context.Background()
	const tenantName = "alpha"

	q := sim.NewQueue(seed)
	clk := &ctrlInstantClock{now: sim.DefaultEpoch, q: q}
	root := memstore.New()
	tReg := tenant.NewRegistry(root)
	if err := tReg.Register(ctx, tenantName); err != nil {
		return "", 0, err
	}
	view, err := tReg.View(ctx, tenantName)
	if err != nil {
		return "", 0, err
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
	for i, n := range []string{"node-0", "node-1"} {
		rec, rerr := nReg.Register(ctx, n, "rack-0", int64(100+i))
		if rerr != nil {
			return "", 0, rerr
		}
		if out, serr := nReg.SetReady(ctx, rec, int64(200+i)); serr != nil || out != liveness.Committed {
			return "", 0, fmt.Errorf("SetReady(%s): (%v, %v)", n, out, serr)
		}
	}

	baseBackend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
		tenantName: {Objects: objs, Store: view},
	}, nReg)
	kb := &k502PartitionBackend{Backend: baseBackend, q: q, dropResponses: true}

	wlClient, err := controller.NewScopedClient(controller.ClientConfig{
		Scope: controller.WorkloadControllerScope(tenantName), Principal: ctrlWorkload, Backend: kb, Clock: clk, Rand: q.SubRand(20),
	})
	if err != nil {
		return "", 0, err
	}
	plClient, err := controller.NewScopedClient(controller.ClientConfig{
		Scope: controller.UnitPlacementControllerScope(tenantName), Principal: ctrlPlacement, Backend: kb, Clock: clk, Rand: q.SubRand(21),
	})
	if err != nil {
		return "", 0, err
	}

	var simErr error
	recordErr := func(e error) {
		if e != nil && simErr == nil {
			simErr = e
		}
	}

	// 1. Create workload web (replicas=2, v1) and reconcile while EVERY write commits then loses its response (K502).
	q.ScheduleAt(10, func() {
		spec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 2,
			Template: work.ContainerTemplate{Image: "ghcr.io/example/web:v1"},
		})
		_, e := objs.Create(ctx, ctrlAdmin, controller.BuildSpecEnvelope(
			keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}, 0, spec,
		))
		recordErr(e)
	})
	q.ScheduleAt(20, func() {
		beforeApply := kb.applyCalls
		beforeStatus := kb.statusCalls
		recordErr(controller.ExecuteWorkloadReconcile(ctx, wlClient, tenantName, "web"))
		// 2 units created: each commits once, returns K502, re-reads idempotently -> ZERO blind resends.
		if kb.applyCalls-beforeApply != 2 {
			recordErr(fmt.Errorf("K502 workload Apply blind resend: calls=%d, want 2", kb.applyCalls-beforeApply))
		}
		// UpdateStatus commits initial currentUnits=0 (K502), re-evaluates fresh child units (currentUnits=2),
		// commits currentUnits=2 (K502), then re-reads idempotently without a 3rd write.
		if kb.statusCalls-beforeStatus != 2 {
			recordErr(fmt.Errorf("K502 workload UpdateStatus calls=%d, want 2 (initial + re-evaluated currentUnits=2, then idempotent no-op)", kb.statusCalls-beforeStatus))
		}
	})
	q.ScheduleAt(30, func() {
		for _, uName := range []string{"web-0", "web-1"} {
			beforeApply := kb.applyCalls
			beforePatch := kb.patchCalls
			recordErr(controller.ExecutePlacementReconcile(ctx, plClient, tenantName, uName))
			if kb.applyCalls-beforeApply != 1 || kb.patchCalls-beforePatch != 1 {
				recordErr(fmt.Errorf("K502 placement %s blind resend: apply=%d patch=%d, want 1/1", uName, kb.applyCalls-beforeApply, kb.patchCalls-beforePatch))
			}
		}
	})

	// 2. Scale down to replicas=1 v2 while K502 response drops are still active (covers Apply update + Delete + UpdateStatus).
	q.ScheduleAt(40, func() {
		cur, gerr := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"})
		if gerr != nil {
			recordErr(gerr)
			return
		}
		spec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 1,
			Template: work.ContainerTemplate{Image: "ghcr.io/example/web:v2"},
		})
		_, uerr := objs.Update(ctx, ctrlAdmin, controller.BuildSpecEnvelope(
			keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}, controller.EnvelopeRevision(cur), spec,
		))
		recordErr(uerr)
	})
	q.ScheduleAt(50, func() {
		beforeDel := kb.deleteCalls
		recordErr(controller.ExecuteWorkloadReconcile(ctx, wlClient, tenantName, "web"))
		if kb.deleteCalls-beforeDel != 1 {
			recordErr(fmt.Errorf("K502 Delete blind resend: calls=%d, want 1", kb.deleteCalls-beforeDel))
		}
	})
	// 2b. Mark web-0 Running and run a pure UpdateStatus pass under K502: exact 1 status call (0 blind resends).
	q.ScheduleAt(55, func() {
		u0Doc, gerr := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"})
		if gerr != nil {
			recordErr(gerr)
			return
		}
		if _, perr := objs.PatchStatus(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}, []patch.Op{
			{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(controller.EnvelopeRevision(u0Doc))},
			{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum(work.PhaseRunning)},
		}); perr != nil {
			recordErr(perr)
			return
		}
		beforeStatus := kb.statusCalls
		recordErr(controller.ExecuteWorkloadReconcile(ctx, wlClient, tenantName, "web"))
		if kb.statusCalls-beforeStatus != 1 {
			recordErr(fmt.Errorf("K502 pure UpdateStatus blind resend: calls=%d, want 1", kb.statusCalls-beforeStatus))
		}
	})
	// 3. Heal partition and run a settle pass.
	q.ScheduleAt(60, func() {
		kb.dropResponses = false
		recordErr(controller.ExecuteWorkloadReconcile(ctx, wlClient, tenantName, "web"))
		recordErr(controller.ExecutePlacementReconcile(ctx, plClient, tenantName, "web-0"))
	})

	q.Drain()
	if simErr != nil {
		return "", 0, simErr
	}
	if wlClient.ScopeViolations() != 0 || plClient.ScopeViolations() != 0 {
		return "", 0, fmt.Errorf("scope violations: wl=%d pl=%d", wlClient.ScopeViolations(), plClient.ScopeViolations())
	}
	if kb.k502Committed < 8 {
		return "", 0, fmt.Errorf("expected >= 8 committed-but-response-lost K502 writes, got %d", kb.k502Committed)
	}
	// Verify full convergence.
	u0Doc, gerr := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"})
	if gerr != nil {
		return "", 0, fmt.Errorf("missing web-0: %w", gerr)
	}
	u0, derr := controller.DecodeUnitItem(u0Doc)
	if derr != nil {
		return "", 0, derr
	}
	if u0.Spec.Template.Image != "ghcr.io/example/web:v2" || u0.Spec.Placement == nil || u0.Spec.Placement.Node != "node-0" ||
		u0.Status.Conditions[work.ConditionScheduled].State != "true" {
		return "", 0, fmt.Errorf("web-0 not converged after K502 partition: %+v", u0)
	}
	if _, gerr := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-1"}); !errors.Is(gerr, resource.ErrNotFound) {
		return "", 0, fmt.Errorf("web-1 not deleted after K502 partition: err=%v", gerr)
	}
	wlDoc, gerr := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"})
	if gerr != nil {
		return "", 0, gerr
	}
	wlItem, _ := controller.DecodeWorkloadItem(wlDoc)
	if wlItem.Status.DesiredUnits != 1 || wlItem.Status.CurrentUnits != 1 || wlItem.Status.ObservedGeneration != wlItem.Generation {
		return "", 0, fmt.Errorf("workload status not converged: %+v", wlItem.Status)
	}
	return q.TraceHash(), kb.k502Committed, nil
}

func TestControllerClusterSimCommittedResponseLostK502(t *testing.T) {
	const seed = uint64(51002)
	baseHash, k502Count, err := runCommittedResponseLostK502Sim(seed)
	if err != nil {
		t.Fatalf("K502 committed-response-lost sim failed: %v", err)
	}
	for run := 1; run < 20; run++ {
		h, c, err := runCommittedResponseLostK502Sim(seed)
		if err != nil {
			t.Fatalf("run %d failed: %v", run, err)
		}
		if h != baseHash || c != k502Count {
			t.Fatalf("run %d nondeterministic: hash=%s (want %s) k502=%d (want %d)", run, h, baseHash, c, k502Count)
		}
	}
}
