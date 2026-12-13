package clustersim_test

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/sim/clustersim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func baseCtrlTestConfig(seed uint64) clustersim.ControllerSimConfig {
	return clustersim.ControllerSimConfig{
		Seed:           seed,
		Tenant:         "alpha",
		Nodes:          []string{"node-0", "node-1", "node-2"},
		MaxDelayMs:     20,
		NodeTickMs:     100,
		ResyncInterval: -1,
		QuiescenceMs:   400,
		AdminWrites: []clustersim.AdminWrite{
			{
				AtMs: 10,
				Kind: clustersim.AdminCreateWorkload,
				Name: "web",
				Workload: work.WorkloadSpec{
					Replicas: 3,
					Template: singleContainerTpl("ghcr.io/example/web:v1"),
				},
			},
			{
				AtMs: 180,
				Kind: clustersim.AdminUpdateWorkload,
				Name: "web",
				Workload: work.WorkloadSpec{
					Replicas: 2,
					Template: singleContainerTpl("ghcr.io/example/web:v2"),
				},
			},
		},
		NodeEvents: []clustersim.NodeScriptEvent{
			{AtMs: 200, Node: "node-0", Kind: clustersim.NodeEvict},
		},
	}
}

func TestCtrlCoreDeterminismAcrossSeedsAndNoGoroutineLeak(t *testing.T) {
	const seed = uint64(42001)
	goroutinesBefore := runtime.NumGoroutine()

	base, err := clustersim.RunControllerSim(baseCtrlTestConfig(seed))
	if err != nil {
		t.Fatalf("baseline run failed: %v", err)
	}
	if !base.Quiescent {
		t.Fatalf("expected quiescent baseline run, got %+v", base)
	}
	if base.ScopeViolations != 0 {
		t.Fatalf("scopeViolations = %d, want 0", base.ScopeViolations)
	}
	if base.DelayDraws == 0 {
		t.Fatal("expected seeded delay draws > 0")
	}

	for run := 1; run < 10; run++ {
		got, rerr := clustersim.RunControllerSim(baseCtrlTestConfig(seed))
		if rerr != nil {
			t.Fatalf("repeat run %d failed: %v", run, rerr)
		}
		if got.TraceHash != base.TraceHash {
			t.Fatalf("run %d TraceHash = %s, want %s", run, got.TraceHash, base.TraceHash)
		}
		if got.UntimedSignature != base.UntimedSignature {
			t.Fatalf("run %d UntimedSignature = %s, want %s", run, got.UntimedSignature, base.UntimedSignature)
		}
		if got.DelayDraws != base.DelayDraws || got.FinalStoreRev != base.FinalStoreRev || got.TotalCtrlEvents != base.TotalCtrlEvents {
			t.Fatalf("run %d diverged: draws=%d/%d rev=%d/%d events=%d/%d",
				run, got.DelayDraws, base.DelayDraws, got.FinalStoreRev, base.FinalStoreRev, got.TotalCtrlEvents, base.TotalCtrlEvents)
		}
	}

	other, err := clustersim.RunControllerSim(baseCtrlTestConfig(seed + 77))
	if err != nil {
		t.Fatalf("distinct seed run failed: %v", err)
	}
	if other.TraceHash == base.TraceHash {
		t.Fatalf("distinct seeds produced identical TraceHash %s", base.TraceHash)
	}

	if after := runtime.NumGoroutine(); after > goroutinesBefore {
		t.Fatalf("goroutines leaked: before=%d after=%d", goroutinesBefore, after)
	}

	// Verify the harness catches a controller coroutine spawning an extra goroutine during resume.
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{})
	cfg := clustersim.ControllerSimConfig{
		Seed:           1,
		Tenant:         "alpha",
		Nodes:          []string{"node-0"},
		JitterFree:     true,
		NodeTickMs:     -1,
		ResyncInterval: -1,
		QuiescenceMs:   50,
		Controllers: []clustersim.ControllerSpec{
			{
				Name:      "rogue-spawner",
				Role:      clustersim.RoleCustom,
				Tenant:    "alpha",
				Scope:     controller.WorkloadControllerScope("alpha"),
				Principal: clustersim.PrincipalWorkload,
				Watches: []controller.WatchSource{
					{Tenant: "alpha", Group: work.GroupWork, Kind: work.KindWorkload},
				},
				Reconcile: func(context.Context, *controller.ScopedClient, string, string) error {
					go func() {
						close(started)
						<-release
					}()
					<-started
					return nil
				},
			},
		},
		AdminWrites: []clustersim.AdminWrite{
			{
				AtMs:     5,
				Kind:     clustersim.AdminCreateWorkload,
				Name:     "web",
				Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")},
			},
		},
	}
	if _, err := clustersim.RunControllerSim(cfg); err == nil || !strings.Contains(err.Error(), "spawned") {
		t.Fatalf("expected goroutine spawn error, got %v", err)
	}
}

func TestCtrlCoreCrashCleanupCancelsPendingEvents(t *testing.T) {
	var (
		crashedIncWrites int
		errCallbacks     int
		crashedOnce      bool
	)
	cfg := clustersim.ControllerSimConfig{
		Seed:                    7,
		Tenant:                  "alpha",
		Nodes:                   []string{"node-0"},
		JitterFree:              true,
		NodeTickMs:              -1,
		ResyncInterval:          -1,
		QuiescenceMs:            100,
		RetainWriteObservations: true,
		Controllers: []clustersim.ControllerSpec{
			{
				Name: clustersim.ControllerWorkload,
				Role: clustersim.RoleWorkload,
			},
		},
		AdminWrites: []clustersim.AdminWrite{
			{
				AtMs: 1,
				Kind: clustersim.AdminCreateWorkload,
				Name: "web",
				Workload: work.WorkloadSpec{
					Replicas: 3,
					Template: singleContainerTpl("img:v1"),
				},
			},
		},
		OnError: func(string, string, error) {
			errCallbacks++
		},
		OnWrite: func(h *clustersim.ControllerHarness, obs clustersim.WriteObservation) {
			if obs.Incarnation == 1 && !crashedOnce {
				crashedOnce = true
				h.CrashController(clustersim.ControllerWorkload)
				qs := h.Quiescence()
				if qs.PendingCtrlEvents != 0 {
					t.Errorf("pending ctrl events after crash = %d, want 0", qs.PendingCtrlEvents)
				}
				return
			}
			if obs.Incarnation == 1 && crashedOnce {
				crashedIncWrites++
			}
		},
	}

	res, err := clustersim.RunControllerSim(cfg)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if !crashedOnce {
		t.Fatal("expected workload incarnation 1 to crash after first write")
	}
	if crashedIncWrites != 0 {
		t.Fatalf("crashed incarnation executed %d stale write(s), want 0", crashedIncWrites)
	}
	if errCallbacks != 0 {
		t.Fatalf("OnError invoked %d time(s) during crash stop(), want 0", errCallbacks)
	}
	// Quiescence restarts the crashed instance (incarnation 2) at restart rev and creates all 3 units.
	if len(res.FinalStore.Units) != 3 {
		t.Fatalf("final units = %d, want 3", len(res.FinalStore.Units))
	}
	sawInc2 := false
	for _, w := range res.Writes {
		if w.Incarnation == 2 {
			sawInc2 = true
			break
		}
	}
	if !sawInc2 {
		t.Fatal("expected restarted incarnation 2 to run and finish creating remaining units")
	}
}

func TestCtrlCoreMonotonicSnapshotAtomicSyncNotifyAndUncachedReads(t *testing.T) {
	ctx := context.Background()
	unitKK := clustersim.KindKey{Tenant: "alpha", Group: work.GroupWork, Kind: work.KindUnit}
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
	u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
	cmObj := keyspace.Object{Group: work.GroupCore, Kind: work.KindConfigMap, Name: "cfg"}

	var (
		seenEvents      []watchcache.Event
		snapRevAtNotify []store.Rev
		firstNodeCount  int
		firstHasBackRef bool
	)

	var h *clustersim.ControllerHarness
	var err error
	h, err = clustersim.NewControllerHarness(clustersim.ControllerSimConfig{
		Seed:           99,
		Tenant:         "alpha",
		Nodes:          []string{"node-0", "node-1"},
		MaxDelayMs:     50,
		NodeTickMs:     -1,
		ResyncInterval: -1,
		QuiescenceMs:   500,
		Controllers: []clustersim.ControllerSpec{
			{
				Name:      "inspector",
				Role:      clustersim.RoleCustom,
				Tenant:    "alpha",
				Scope:     controller.WorkloadControllerScope("alpha"),
				Principal: clustersim.PrincipalWorkload,
				Watches: []controller.WatchSource{
					{
						Tenant: "alpha",
						Group:  work.GroupWork,
						Kind:   work.KindUnit,
						KeyFunc: func(ev watchcache.Event) (string, bool) {
							seenEvents = append(seenEvents, ev)
							rev, _ := h.InstanceSnapshotRev("inspector", unitKK)
							snapRevAtNotify = append(snapRevAtNotify, rev)
							if rev < ev.Rev {
								t.Errorf("notification at rev %d delivered before snapshot advanced (snapRev=%d)", ev.Rev, rev)
							}
							return "check", true
						},
					},
				},
				Reconcile: func(rctx context.Context, client *controller.ScopedClient, tenantName, _ string) error {
					_, exists, gerr := client.GetReferenced(rctx, tenantName, cmObj, wlObj)
					if gerr == nil {
						firstHasBackRef = exists
					}
					return nil
				},
			},
			{
				Name:      "node-reader",
				Role:      clustersim.RoleCustom,
				Tenant:    "alpha",
				Scope:     controller.UnitPlacementControllerScope("alpha"),
				Principal: clustersim.PrincipalPlacement,
				Watches: []controller.WatchSource{
					{Tenant: "alpha", Group: work.GroupWork, Kind: work.KindUnit},
				},
				Reconcile: func(rctx context.Context, client *controller.ScopedClient, _, _ string) error {
					recs, _, lerr := client.ListNodes(rctx)
					if lerr != nil {
						return lerr
					}
					firstNodeCount = len(recs)
					return nil
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewControllerHarness: %v", err)
	}
	defer h.Close()

	// Create configmap and workload referencing it so HasBackRef is live even on first read.
	cmSpec := lkal.Record{Fields: []lkal.Field{
		{Key: "data", Value: lkal.Record{Fields: []lkal.Field{{Key: "k", Value: lkal.String("v")}}}},
	}}
	if _, err := h.Objects().Create(ctx, clustersim.PrincipalAdmin, controller.BuildSpecEnvelope(cmObj, 0, cmSpec)); err != nil {
		t.Fatalf("create configmap: %v", err)
	}
	wlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
		Replicas: 1,
		Template: singleContainerTpl("img:v1"),
		Refs:     map[string]lkal.Ref{"cfg": {work.QualifiedConfigMap, "cfg"}},
	})
	wlDoc, err := h.Objects().Create(ctx, clustersim.PrincipalAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpec))
	if err != nil {
		t.Fatalf("create workload: %v", err)
	}
	wlUID := controller.EnvelopeUID(wlDoc)

	// Create unit web-0 (advances rev -> schedules sync+notify for inspector and node-reader).
	uV1 := singleContainerUnitSpec(
		lkal.Ref{work.QualifiedWorkload, "web"},
		"img:v1",
		nil,
	)
	uV1.OwnerUID = wlUID
	uSpecV1, _ := work.EncodeUnitSpec(uV1)
	pendingBefore := h.Quiescence().PendingCtrlEvents
	if _, err := h.Objects().Apply(ctx, clustersim.PrincipalAdmin, controller.BuildSpecEnvelope(u0Obj, 0, uSpecV1), resource.ApplyOptions{}); err != nil {
		t.Fatalf("apply web-0 v1: %v", err)
	}
	revV1, _ := h.RawStore().CurrentRev(ctx)
	pendingAfterCreate := h.Quiescence().PendingCtrlEvents
	if pendingAfterCreate != pendingBefore+2 {
		t.Fatalf("pending after create = %d, want %d (+1 per watching controller)", pendingAfterCreate, pendingBefore+2)
	}

	// No-op Apply must NOT advance rev and must NOT schedule any sync+notify event.
	if _, err := h.Objects().Apply(ctx, clustersim.PrincipalAdmin, controller.BuildSpecEnvelope(u0Obj, 0, uSpecV1), resource.ApplyOptions{}); err != nil {
		t.Fatalf("noop apply web-0: %v", err)
	}
	revAfterNoop, _ := h.RawStore().CurrentRev(ctx)
	if revAfterNoop != revV1 {
		t.Fatalf("noop apply advanced rev %d -> %d", revV1, revAfterNoop)
	}
	if got := h.Quiescence().PendingCtrlEvents; got != pendingAfterCreate {
		t.Fatalf("noop apply scheduled sync+notify: pending=%d want=%d", got, pendingAfterCreate)
	}

	// Second real write creates a second revision before first sync+notify fires.
	uV2 := singleContainerUnitSpec(
		lkal.Ref{work.QualifiedWorkload, "web"},
		"img:v2",
		nil,
	)
	uV2.OwnerUID = wlUID
	uSpecV2, _ := work.EncodeUnitSpec(uV2)
	if _, err := h.Objects().Apply(ctx, clustersim.PrincipalAdmin, controller.BuildSpecEnvelope(u0Obj, 0, uSpecV2), resource.ApplyOptions{}); err != nil {
		t.Fatalf("apply web-0 v2: %v", err)
	}
	revV2, _ := h.RawStore().CurrentRev(ctx)

	// Register node-2 live before node-reader executes first read (must see all 3 nodes without any cache!).
	rec2, err := h.Nodes().Register(ctx, "node-2", []string{"rack-0"}, 999)
	if err != nil {
		t.Fatalf("register node-2: %v", err)
	}
	if out, serr := h.Nodes().SetReady(ctx, rec2, 1000); serr != nil || out != liveness.Committed {
		t.Fatalf("SetReady(node-2): (%v, %v)", out, serr)
	}

	// Also verify inspector's snapshot is still lagging BEFORE stepping the queue.
	snapBefore, ok := h.InstanceSnapshot("inspector", unitKK)
	if !ok {
		t.Fatal("missing inspector unit snapshot")
	}
	if _, exists, _ := snapBefore.Get(u0Obj); exists {
		t.Fatal("inspector snapshot observed web-0 before sync+notify fired")
	}

	// Step all events and verify strict monotonicity of inspector's snapshot revision.
	var prevRev store.Rev
	for h.Step() {
		cur, _ := h.InstanceSnapshotRev("inspector", unitKK)
		if cur < prevRev {
			t.Fatalf("snapshot rewound from %d to %d", prevRev, cur)
		}
		prevRev = cur
	}

	if len(seenEvents) != 2 {
		t.Fatalf("expected all 2 intervening unit watch events in order, got %d", len(seenEvents))
	}
	if seenEvents[0].Rev != revV1 || seenEvents[1].Rev != revV2 {
		t.Fatalf("watch event revs = [%d, %d], want [%d, %d]", seenEvents[0].Rev, seenEvents[1].Rev, revV1, revV2)
	}
	if !firstHasBackRef {
		t.Fatal("expected uncached live HasBackRef + GetReferenced to succeed on first read")
	}
	if firstNodeCount != 3 {
		t.Fatalf("expected uncached live ListNodes count = 3 on first read, got %d", firstNodeCount)
	}

	// Verify KindSnapshot.List AtRev, Limit, Continue, and ErrFutureRev semantics.
	finalSnap, _ := h.InstanceSnapshot("inspector", unitKK)
	if _, ferr := finalSnap.List(h.History(), resource.ListOptions{AtRev: finalSnap.Rev() + 1}); !errors.Is(ferr, store.ErrFutureRev) {
		t.Fatalf("List(future rev) err = %v, want store.ErrFutureRev", ferr)
	}
	histList, herr := finalSnap.List(h.History(), resource.ListOptions{AtRev: revV1})
	if herr != nil || len(histList.Items) != 1 {
		t.Fatalf("List(revV1) = (%d items, %v), want 1 item", len(histList.Items), herr)
	}
	uHist, _ := controller.DecodeUnitItem(histList.Items[0])
	if uHist.Spec.Containers["main"].Image != "img:v1" {
		t.Fatalf("historical snapshot image = %q, want img:v1", uHist.Spec.Containers["main"].Image)
	}

	// Verify K502-after-commit still advances store history and schedules sync+notify.
	k502Res, err := clustersim.RunControllerSim(clustersim.ControllerSimConfig{
		Seed:                    13,
		Tenant:                  "alpha",
		Nodes:                   []string{"node-0"},
		MaxDelayMs:              5,
		NodeTickMs:              -1,
		ResyncInterval:          -1,
		QuiescenceMs:            150,
		RetainWriteObservations: true,
		Faults: clustersim.FaultConfig{
			K502CommitPermille: 1000,
			MaxInjected:        1,
		},
		AdminWrites: []clustersim.AdminWrite{
			{
				AtMs:     1,
				Kind:     clustersim.AdminCreateWorkload,
				Name:     "web",
				Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")},
			},
		},
	})
	if err != nil {
		t.Fatalf("k502 run failed: %v", err)
	}
	if k502Res.InjectedFaults != 1 {
		t.Fatalf("injected faults = %d, want 1", k502Res.InjectedFaults)
	}
	sawK502Committed := false
	for _, w := range k502Res.Writes {
		if w.Injected && controller.ClassifyWriteError(w.Err) == controller.DispositionReReadOnIndeterminate && w.StoreChanged {
			sawK502Committed = true
		}
	}
	if !sawK502Committed {
		t.Fatal("expected K502-after-commit observation with StoreChanged=true")
	}
	if len(k502Res.FinalStore.Units) != 1 {
		t.Fatalf("expected 1 unit after K502 recovery, got %d", len(k502Res.FinalStore.Units))
	}
}

func TestCtrlCoreInitialVsRetryInputsSeparation(t *testing.T) {
	ctx := context.Background()
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
	u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
	u1Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-1"}

	// Seed web(replicas=2, img:v1) + web-0(v1) + web-1(v1), then update web -> v2.
	// Right when workload attempts web-0 Apply(v2), trigger a concurrent CAS conflict on web-0
	// AND update workload web -> v3. On web-0's retry, retryInputs must see v3; then when the
	// same reconcile loop proceeds to web-1 (attempt 0, initial!=nil), initialInputs must still be v2!
	runCase := func(mut clustersim.ControllerSimMutations) []clustersim.WriteObservation {
		updatedToV3 := false
		var obsList []clustersim.WriteObservation
		cfg := clustersim.ControllerSimConfig{
			Seed:                    11,
			Tenant:                  "alpha",
			Nodes:                   []string{"node-0"},
			JitterFree:              true,
			NodeTickMs:              -1,
			ResyncInterval:          -1,
			QuiescenceMs:            250,
			Mutations:               mut,
			RetainWriteObservations: true,
			Controllers: []clustersim.ControllerSpec{
				{Name: clustersim.ControllerWorkload, Role: clustersim.RoleWorkload},
			},
			AdminWrites: []clustersim.AdminWrite{
				{
					AtMs:     1,
					Kind:     clustersim.AdminCreateWorkload,
					Name:     "web",
					Workload: work.WorkloadSpec{Replicas: 2, Template: singleContainerTpl("img:v1")},
				},
				{
					AtMs:     40,
					Kind:     clustersim.AdminUpdateWorkload,
					Name:     "web",
					Workload: work.WorkloadSpec{Replicas: 2, Template: singleContainerTpl("img:v2")},
				},
			},
			CustomEvents: []clustersim.CustomScriptEvent{
				{
					// Bump web-0 rev (via placement status patch) and workload -> v3 after workload reads v2
					// (at t=40 admin updates v2, t=41 sync+notify, t=42 Get(web)=v2, t=43 List(unit), t=44 Apply(web-0)).
					AtMs: 43,
					Tag:  "race-web0-and-bump-wl-v3",
					Fn: func(rctx context.Context, h *clustersim.ControllerHarness) error {
						if updatedToV3 {
							return nil
						}
						updatedToV3 = true
						curU0, gerr := h.Objects().Get(rctx, u0Obj)
						if gerr != nil {
							return gerr
						}
						if err := h.SetActiveWriter(clustersim.ControllerPlacement, true, "patchStatus", func() error {
							_, perr := h.Objects().PatchStatus(rctx, u0Obj, []patch.Op{
								{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(controller.EnvelopeRevision(curU0))},
								{Kind: patch.OpSet, Path: "status/condition/" + work.ConditionScheduled, Value: lkal.Record{Fields: []lkal.Field{
									{Key: "state", Value: lkal.Enum("true")},
									{Key: "reason", Value: lkal.String("Placed")},
								}}},
							})
							return perr
						}); err != nil {
							return err
						}
						curWl, werr := h.Objects().Get(rctx, wlObj)
						if werr != nil {
							return werr
						}
						specV3, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
							Replicas: 2,
							Template: singleContainerTpl("img:v3"),
						})
						return h.SetActiveWriter(clustersim.ActorAdmin, false, "update", func() error {
							_, uerr := h.Objects().Update(rctx, clustersim.PrincipalAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(curWl), specV3))
							return uerr
						})
					},
				},
			},
		}
		res, err := clustersim.RunControllerSim(cfg)
		if err != nil {
			t.Fatalf("run failed: %v", err)
		}
		obsList = res.Writes
		_ = ctx
		return obsList
	}

	normalWrites := runCase(clustersim.ControllerSimMutations{})
	var (
		conflictRecSeq uint64
		sawU0Retry     bool
		sawU1Initial   bool
	)
	for _, w := range normalWrites {
		if w.Object == u0Obj && w.Op == "applyExact" && w.Conflict == clustersim.ConflictRealCAS {
			conflictRecSeq = w.ReconcileSeq
		}
		if conflictRecSeq != 0 && w.ReconcileSeq == conflictRecSeq {
			if w.Object == u0Obj && w.Op == "applyExact" && w.IsRetry && w.Err == nil {
				sawU0Retry = true
				wlIn := w.Inputs.Objects[wlObj]
				wlItem, _ := controller.DecodeWorkloadItem(wlIn.Doc)
				if wlItem.Spec.Template.Containers["main"].Image != "img:v3" {
					t.Fatalf("web-0 retryInputs image = %q, want img:v3", wlItem.Spec.Template.Containers["main"].Image)
				}
				if w.RetryAfterConflict != clustersim.ConflictRealCAS {
					t.Fatalf("web-0 RetryAfterConflict = %v, want real_cas", w.RetryAfterConflict)
				}
				if !w.RetryUsedFreshNonTarget {
					t.Fatal("expected RetryUsedFreshNonTarget = true in normal run")
				}
			}
			if w.Object == u1Obj && w.Op == "applyExact" && !w.IsRetry {
				sawU1Initial = true
				wlIn := w.Inputs.Objects[wlObj]
				wlItem, _ := controller.DecodeWorkloadItem(wlIn.Doc)
				if wlItem.Spec.Template.Containers["main"].Image != "img:v2" {
					t.Fatalf("web-1 initialInputs polluted by web-0 retry: image = %q, want img:v2", wlItem.Spec.Template.Containers["main"].Image)
				}
			}
		}
	}
	if !sawU0Retry || !sawU1Initial {
		t.Fatalf("missing expected observations: sawU0Retry=%v sawU1Initial=%v (conflictRecSeq=%d)", sawU0Retry, sawU1Initial, conflictRecSeq)
	}

	// Verify ReuseStaleNonTargetInputsOnRetry serves stale v2 on web-0's retry.
	staleWrites := runCase(clustersim.ControllerSimMutations{ReuseStaleNonTargetInputsOnRetry: true})
	sawStaleRetry := false
	for _, w := range staleWrites {
		if w.Object == u0Obj && w.Op == "applyExact" && w.IsRetry && w.Err == nil {
			wlItem, _ := controller.DecodeWorkloadItem(w.Inputs.Objects[wlObj].Doc)
			if wlItem.Spec.Template.Containers["main"].Image != "img:v2" {
				t.Fatalf("expected stale non-target retry image img:v2, got %q", wlItem.Spec.Template.Containers["main"].Image)
			}
			if w.RetryUsedFreshNonTarget {
				t.Fatal("expected RetryUsedFreshNonTarget = false under ReuseStaleNonTargetInputsOnRetry")
			}
			sawStaleRetry = true
			break
		}
	}
	if !sawStaleRetry {
		t.Fatal("expected retry observation under ReuseStaleNonTargetInputsOnRetry")
	}

	// Verify ZeroImmediateRetries suppresses immediate retry while preserving ConflictRealCAS and requeue.
	zeroWrites := runCase(clustersim.ControllerSimMutations{ZeroImmediateRetries: true})
	sawConflict := false
	for _, w := range zeroWrites {
		if w.Conflict == clustersim.ConflictRealCAS {
			sawConflict = true
		}
		if w.IsRetry {
			t.Fatalf("unexpected immediate retry write under ZeroImmediateRetries: %+v", w)
		}
	}
	if !sawConflict {
		t.Fatal("expected ConflictRealCAS to still be recorded under ZeroImmediateRetries")
	}

	// Verify aborting retry (ok=false) on web-0 resets inReRead when Get(web-1) fires next.
	abortRes, err := clustersim.RunControllerSim(clustersim.ControllerSimConfig{
		Seed:                12,
		Tenant:              "alpha",
		Nodes:               []string{"node-0"},
		JitterFree:          true,
		NodeTickMs:          -1,
		ResyncInterval:      -1,
		QuiescenceMs:        200,
		RetainUntimedEvents: true,
		Controllers: []clustersim.ControllerSpec{
			{Name: clustersim.ControllerWorkload, Role: clustersim.RoleWorkload},
		},
		AdminWrites: []clustersim.AdminWrite{
			{
				AtMs:     1,
				Kind:     clustersim.AdminCreateWorkload,
				Name:     "web",
				Workload: work.WorkloadSpec{Replicas: 2, Template: singleContainerTpl("img:v1")},
			},
		},
		CustomEvents: []clustersim.CustomScriptEvent{
			{
				// At t=1 admin creates web, t=2 sync+notify, t=3 Get(web), t=4 List(unit)=empty, t=5 Get(web-0)=absent, t=6 Apply(web-0, CreateOnly).
				// Pre-create web-0 matching v1 at t=5 so Apply(web-0) hits CreateOnly CAS conflict, re-reads web-0 (now matches -> ok=false),
				// and immediately calls Get(web-1) which MUST be classified as "first" read!
				AtMs: 5,
				Tag:  "precreate-web0",
				Fn: func(rctx context.Context, h *clustersim.ControllerHarness) error {
					wlDoc, gerr := h.Objects().Get(rctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"})
					if gerr != nil {
						return gerr
					}
					uSp := singleContainerUnitSpec(
						lkal.Ref{work.QualifiedWorkload, "web"},
						"img:v1",
						nil,
					)
					uSp.OwnerUID = controller.EnvelopeUID(wlDoc)
					uSpec, _ := work.EncodeUnitSpec(uSp)
					return h.SetActiveWriter(clustersim.ActorAdmin, false, "apply", func() error {
						_, aerr := h.Objects().Apply(rctx, clustersim.PrincipalAdmin, controller.BuildSpecEnvelope(u0Obj, 0, uSpec), resource.ApplyOptions{})
						return aerr
					})
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("retry abort run failed: %v", err)
	}
	sawU0ReRead := false
	sawU1FirstAfterAbort := false
	for _, ev := range abortRes.UntimedEvents {
		if ev.Controller == clustersim.ControllerWorkload && ev.EventKind == "read:get" && strings.HasSuffix(ev.Target, "/web-0") && ev.ReadClass == "reread" {
			sawU0ReRead = true
		}
		if sawU0ReRead && ev.Controller == clustersim.ControllerWorkload && ev.EventKind == "read:get" && strings.HasSuffix(ev.Target, "/web-1") {
			if ev.ReadClass != "first" {
				t.Fatalf("Get(web-1) after web-0 retry abort had ReadClass = %q, want \"first\"", ev.ReadClass)
			}
			sawU1FirstAfterAbort = true
			break
		}
	}
	if !sawU0ReRead || !sawU1FirstAfterAbort {
		t.Fatalf("expected web-0 reread then web-1 first read: sawU0ReRead=%v sawU1FirstAfterAbort=%v", sawU0ReRead, sawU1FirstAfterAbort)
	}
}

func TestCtrlCoreDelaySchedulerAndSweepRule(t *testing.T) {
	if clustersim.ControllerDelayRandStream != 1<<20 {
		t.Fatalf("ControllerDelayRandStream = %d, want %d", clustersim.ControllerDelayRandStream, uint64(1<<20))
	}
	wantCands := []int64{2, 5, 10, 20, 50, 100, 200, 400}
	if !slices.Equal(clustersim.ControllerDelayCandidatesMs, wantCands) {
		t.Fatalf("ControllerDelayCandidatesMs = %v, want %v", clustersim.ControllerDelayCandidatesMs, wantCands)
	}

	qJF := sim.NewQueue(1)
	jf := clustersim.NewDelayScheduler(qJF, 200, true)
	for range 20 {
		if got := jf.DrawDelayMs(); got != 1 {
			t.Fatalf("jitter-free draw = %d, want 1", got)
		}
	}
	if jf.DrawCount() != 0 {
		t.Fatalf("jitter-free DrawCount = %d, want 0", jf.DrawCount())
	}

	q1 := sim.NewQueue(555)
	q2 := sim.NewQueue(555)
	d1 := clustersim.NewDelayScheduler(q1, 10, false)
	d2 := clustersim.NewDelayScheduler(q2, 10, false)
	var sawMin, sawMax bool
	for range 200 {
		v1 := d1.DrawDelayMs()
		v2 := d2.DrawDelayMs()
		if v1 != v2 {
			t.Fatalf("same seed delay mismatch: %d vs %d", v1, v2)
		}
		if v1 < 1 || v1 > 10 {
			t.Fatalf("delay %d out of [1, 10]", v1)
		}
		if v1 == 1 {
			sawMin = true
		}
		if v1 == 10 {
			sawMax = true
		}
	}
	if !sawMin || !sawMax {
		t.Fatalf("expected draws to cover endpoints [1, 10]: sawMin=%v sawMax=%v", sawMin, sawMax)
	}

	if got := clustersim.DurationToMsCeil(1500 * time.Microsecond); got != 2 {
		t.Fatalf("DurationToMsCeil(1.5ms) = %d, want 2", got)
	}
	if got := clustersim.DurationToMsCeil(5 * time.Millisecond); got != 5 {
		t.Fatalf("DurationToMsCeil(5ms) = %d, want 5", got)
	}

	// Untimed 5-tuple signature collision resistance & sensitivity.
	sA := clustersim.HashUntimedEvents([]clustersim.UntimedEvent{
		{Controller: "ab", EventKind: "c", Target: "d", ReadClass: "first", Outcome: "ok"},
	})
	sB := clustersim.HashUntimedEvents([]clustersim.UntimedEvent{
		{Controller: "a", EventKind: "bc", Target: "d", ReadClass: "first", Outcome: "ok"},
	})
	if sA == sB {
		t.Fatalf("length-prefixed 5-tuple hash collided: %s", sA)
	}

	// SweepDelayD must pick the smallest D achieving maximum distinct signatures, ignoring CAS fraction.
	seeds := []uint64{100001, 100002, 100003, 100004}
	sweep := clustersim.SweepDelayD([]int64{2, 5, 10, 20}, seeds, func(d int64, seed uint64) clustersim.DelaySweepSample {
		switch d {
		case 2:
			return clustersim.DelaySweepSample{Signature: "only-one", HasRealCASConflict: true}
		case 5:
			return clustersim.DelaySweepSample{Signature: string(rune('a' + (seed % 2))), HasRealCASConflict: true}
		case 10:
			return clustersim.DelaySweepSample{Signature: string(rune('a' + (seed % 4))), HasRealCASConflict: false}
		default:
			return clustersim.DelaySweepSample{Signature: string(rune('a' + (seed % 4))), HasRealCASConflict: true}
		}
	})
	if sweep.ChosenDelayMs != 10 || sweep.MaxDistinct != 4 {
		t.Fatalf("SweepDelayD chose D=%d (maxDistinct=%d), want D=10 (maxDistinct=4)", sweep.ChosenDelayMs, sweep.MaxDistinct)
	}
	if sweep.Entries[0].RealCASFraction() != 1.0 || sweep.Entries[2].RealCASFraction() != 0.0 {
		t.Fatalf("unexpected CAS fractions: D=2 -> %v, D=10 -> %v", sweep.Entries[0].RealCASFraction(), sweep.Entries[2].RealCASFraction())
	}

	// Verify CAS retry backoff is added onto the next backend read before the [1, D] draw.
	var conflictMs, retryWriteMs int64
	boRes, err := clustersim.RunControllerSim(clustersim.ControllerSimConfig{
		Seed:                    3,
		Tenant:                  "alpha",
		Nodes:                   []string{"node-0"},
		JitterFree:              true,
		NodeTickMs:              -1,
		ResyncInterval:          -1,
		QuiescenceMs:            200,
		RetainWriteObservations: true,
		Controllers: []clustersim.ControllerSpec{
			{
				Name:        clustersim.ControllerWorkload,
				Role:        clustersim.RoleWorkload,
				BaseBackoff: 20 * time.Millisecond,
				MaxBackoff:  20 * time.Millisecond,
			},
		},
		AdminWrites: []clustersim.AdminWrite{
			{AtMs: 1, Kind: clustersim.AdminCreateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")}},
			{AtMs: 40, Kind: clustersim.AdminUpdateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v2")}},
		},
		CustomEvents: []clustersim.CustomScriptEvent{
			{
				AtMs: 43,
				Fn: func(rctx context.Context, h *clustersim.ControllerHarness) error {
					u0 := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
					cur, gerr := h.Objects().Get(rctx, u0)
					if gerr != nil {
						return gerr
					}
					_, perr := h.Objects().PatchStatus(rctx, u0, []patch.Op{
						{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(controller.EnvelopeRevision(cur))},
						{Kind: patch.OpSet, Path: "status/condition/" + work.ConditionScheduled, Value: lkal.Record{Fields: []lkal.Field{
							{Key: "state", Value: lkal.Enum("true")},
							{Key: "reason", Value: lkal.String("Placed")},
						}}},
					})
					return perr
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("backoff run failed: %v", err)
	}
	for _, w := range boRes.Writes {
		if w.Op == "applyExact" && w.Err != nil && conflictMs == 0 {
			conflictMs = w.NowMs
		} else if w.Op == "applyExact" && w.IsRetry && w.Err == nil {
			retryWriteMs = w.NowMs
			break
		}
	}
	// Backoff jitter is in [10ms, 20ms] plus 3 re-reads (1ms each) + 1 retry write (1ms) >= 14ms.
	if conflictMs == 0 || retryWriteMs-conflictMs < 14 {
		t.Fatalf("retry backoff not applied: conflictMs=%d retryWriteMs=%d", conflictMs, retryWriteMs)
	}
}

func TestCtrlCorePerturbationMaskingGenerationAndExecution(t *testing.T) {
	// Scenario: 2 -> 3 -> 2 replicas so:
	// - intermediate plans exist (multi-write reconcile creating web-0, web-1, status)
	// - unobserved plan exists for workload watching workload (replicas 2->3->2 written by admin)
	// - unobserved plan exists for unit-placement watching unit (web-2 create->delete written by workload)
	// - self-written pair (workload creating and deleting web-2) is EXCLUDED for workload!
	baseCfg := clustersim.ControllerSimConfig{
		Tenant:         "alpha",
		Nodes:          []string{"node-0", "node-1"},
		NodeTickMs:     -1,
		ResyncInterval: -1,
		QuiescenceMs:   300,
		AdminWrites: []clustersim.AdminWrite{
			{AtMs: 1, Kind: clustersim.AdminCreateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 2, Template: singleContainerTpl("img:v1")}},
			{AtMs: 40, Kind: clustersim.AdminUpdateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 3, Template: singleContainerTpl("img:v1")}},
			{AtMs: 120, Kind: clustersim.AdminUpdateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 2, Template: singleContainerTpl("img:v1")}},
		},
	}

	plansA, reportA, refResults, err := clustersim.GeneratePerturbationPlans(baseCfg, []uint64{90001, 90002, 90003})
	if err != nil {
		t.Fatalf("GeneratePerturbationPlans A: %v", err)
	}
	plansB, _, _, err := clustersim.GeneratePerturbationPlans(baseCfg, []uint64{91001, 91002, 91003})
	if err != nil {
		t.Fatalf("GeneratePerturbationPlans B: %v", err)
	}

	if !slices.Contains(reportA.DiscoveredMaskedPaths, "work.nayutar/unit:meta/uid") {
		t.Fatalf("expected unit meta/uid to be discovered & masked, got %v", reportA.DiscoveredMaskedPaths)
	}
	if !slices.Contains(reportA.DiscoveredMaskedPaths, "work.nayutar/workload:meta/uid") {
		t.Fatalf("expected workload meta/uid to be discovered & masked, got %v", reportA.DiscoveredMaskedPaths)
	}

	namesA := make([]string, len(plansA))
	for i, p := range plansA {
		namesA[i] = p.Name
	}
	namesB := make([]string, len(plansB))
	for i, p := range plansB {
		namesB[i] = p.Name
	}
	if !slices.Equal(namesA, namesB) {
		t.Fatalf("plan names depended on reference seeds:\nA=%v\nB=%v", namesA, namesB)
	}

	var (
		interPlan   *clustersim.PerturbationPlan
		unobsWlPlan *clustersim.PerturbationPlan
		unobsPlPlan *clustersim.PerturbationPlan
	)
	for i := range plansA {
		p := &plansA[i]
		if p.Family == clustersim.PerturbationIntermediate && interPlan == nil {
			interPlan = p
		}
		if p.Family == clustersim.PerturbationUnobserved {
			if p.Controller == clustersim.ControllerWorkload && p.Object.Kind == work.KindUnit && p.Object.Name == "web-2" {
				t.Fatalf("self-written (N, N') pair for workload/web-2 was NOT excluded: %s", p.Name)
			}
			if p.Controller == clustersim.ControllerWorkload && p.Object.Kind == work.KindWorkload && unobsWlPlan == nil {
				unobsWlPlan = p
			}
			if p.Controller == clustersim.ControllerPlacement && p.Object.Kind == work.KindUnit && p.Object.Name == "web-2" && unobsPlPlan == nil {
				unobsPlPlan = p
			}
		}
	}
	if interPlan == nil {
		t.Fatalf("expected at least 1 intermediate plan, got %v", namesA)
	}
	if unobsWlPlan == nil {
		t.Fatalf("expected unobserved plan for workload watching replicas 2->3->2, got %v", namesA)
	}
	if unobsPlPlan == nil {
		t.Fatalf("expected unobserved plan for unit-placement watching web-2 create->delete, got %v", namesA)
	}

	// Execute intermediate plan (jitter-free): must crash and schedule restart at crash + 1ms.
	bounds := clustersim.ComputeScriptBounds(baseCfg.AdminWrites)
	for _, rr := range refResults {
		if viols := clustersim.CheckJitterFreeBounds(bounds, rr.ObservedBounds); len(viols) > 0 {
			t.Fatalf("reference run violated ADR 0074 bounds: %v", viols)
		}
	}

	icfg := baseCfg
	icfg.Seed = 500
	icfg.JitterFree = true
	icfg.Plan = interPlan
	ires, err := clustersim.RunControllerSim(icfg)
	if err != nil {
		t.Fatalf("intermediate plan run failed: %v", err)
	}
	if !ires.Perturbation.Triggered {
		t.Fatalf("intermediate plan %s did not trigger", interPlan.Name)
	}
	if ires.Perturbation.CrashScheduledRestartMs != ires.Perturbation.TriggeredAtMs+1 {
		t.Fatalf("restartMs=%d, want crash+1 (%d)", ires.Perturbation.CrashScheduledRestartMs, ires.Perturbation.TriggeredAtMs+1)
	}
	if viols := clustersim.CheckJitterFreeBounds(bounds, ires.ObservedBounds); len(viols) > 0 {
		t.Fatalf("intermediate plan violated bounds: %v", viols)
	}

	// Execute unobserved plan where N' arrives (replicas 2->3->2): workload never creates web-2!
	ucfg := baseCfg
	ucfg.Seed = 501
	ucfg.JitterFree = true
	ucfg.Plan = unobsWlPlan
	ures, err := clustersim.RunControllerSim(ucfg)
	if err != nil {
		t.Fatalf("unobserved plan run failed: %v", err)
	}
	if !ures.Perturbation.Triggered || !ures.Perturbation.UnblockedByCancel || ures.Perturbation.UnblockedAtQuiescence {
		t.Fatalf("unexpected unobserved outcome: %+v", ures.Perturbation)
	}
	if ures.Perturbation.EventsDeferred < 1 {
		t.Fatalf("expected EventsDeferred >= 1, got %d", ures.Perturbation.EventsDeferred)
	}
	web2Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-2"}
	if ures.ObservedBounds[web2Obj].Creates != 0 {
		t.Fatalf("workload observed replicas=3 despite unobserved hold: web-2 creates = %d", ures.ObservedBounds[web2Obj].Creates)
	}

	// Execute unobserved plan where N' NEVER arrives before quiescence -> must force-unblock at QuiescenceMs!
	qcfg := baseCfg
	qcfg.Seed = 502
	qcfg.JitterFree = true
	qcfg.Plan = unobsWlPlan
	qcfg.AdminWrites = baseCfg.AdminWrites[:2] // drop the 3 -> 2 revert
	qcfg.QuiescenceMs = 150
	qres, err := clustersim.RunControllerSim(qcfg)
	if err != nil {
		t.Fatalf("quiescence-unblock run failed: %v", err)
	}
	if !qres.Perturbation.Triggered || !qres.Perturbation.UnblockedAtQuiescence || qres.Perturbation.UnblockedByCancel {
		t.Fatalf("expected quiescence unblock, got %+v", qres.Perturbation)
	}
	if len(qres.FinalStore.Units) != 3 {
		t.Fatalf("after quiescence unblock expected 3 units, got %d", len(qres.FinalStore.Units))
	}

	// Verify SuppressPerturbations prevents trigger.
	scfg := icfg
	scfg.Mutations.SuppressPerturbations = true
	sres, err := clustersim.RunControllerSim(scfg)
	if err != nil {
		t.Fatalf("suppressed run failed: %v", err)
	}
	if sres.Perturbation.Triggered {
		t.Fatal("expected Triggered=false when SuppressPerturbations=true")
	}

	// Verify synthetic seed-varying object identity is excluded while non-identity varying field is masked.
	stableObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "stable-0"}
	varObj1 := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "rand-aaa"}
	varObj2 := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "rand-bbb"}
	t1 := &clustersim.ReferenceTrace{
		Seed: 1,
		Writes: []clustersim.RefWriteRecord{
			{Controller: "workload", ReconcileSeq: 1, Op: "apply", Object: stableObj, AfterExists: true, AfterLeaves: map[string]string{"spec/image": "v1", "meta/token": "tok-1"}},
			{Controller: "workload", ReconcileSeq: 1, Op: "apply", Object: varObj1, AfterExists: true, AfterLeaves: map[string]string{"spec/image": "v1"}},
		},
	}
	t2 := &clustersim.ReferenceTrace{
		Seed: 2,
		Writes: []clustersim.RefWriteRecord{
			{Controller: "workload", ReconcileSeq: 1, Op: "apply", Object: stableObj, AfterExists: true, AfterLeaves: map[string]string{"spec/image": "v1", "meta/token": "tok-2"}},
			{Controller: "workload", ReconcileSeq: 1, Op: "apply", Object: varObj2, AfterExists: true, AfterLeaves: map[string]string{"spec/image": "v1"}},
		},
	}
	synPlans, synRep := clustersim.GeneratePerturbationPlansFromTraces([]*clustersim.ReferenceTrace{t1, t2})
	if !slices.Contains(synRep.ExcludedObjects, varObj1) || !slices.Contains(synRep.ExcludedObjects, varObj2) {
		t.Fatalf("expected varying identities excluded, got %v", synRep.ExcludedObjects)
	}
	if !slices.Contains(synRep.DiscoveredMaskedPaths, "work.nayutar/unit:meta/token") {
		t.Fatalf("expected meta/token masked, got %v", synRep.DiscoveredMaskedPaths)
	}
	if len(synPlans) != 1 || synPlans[0].Object != stableObj {
		t.Fatalf("expected only stable-0 plan, got %+v", synPlans)
	}
	for _, ch := range synPlans[0].Trigger.Changes {
		if ch.Path == "meta/token" {
			t.Fatal("masked field meta/token leaked into Trigger.Changes")
		}
	}
}

func TestCtrlCoreScriptBoundsADR0074(t *testing.T) {
	script := []clustersim.AdminWrite{
		{AtMs: 10, Kind: clustersim.AdminCreateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 3}},
		{AtMs: 50, Kind: clustersim.AdminUpdateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 2}},
		{AtMs: 90, Kind: clustersim.AdminUpdateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 3}},
		{AtMs: 120, Kind: clustersim.AdminApplyUnit, Name: "web-9"},
		{AtMs: 150, Kind: clustersim.AdminDeleteWorkload, Name: "web"},
		{AtMs: 180, Kind: clustersim.AdminCreateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 1}},
	}
	bounds := clustersim.ComputeScriptBounds(script)
	unitObj := func(name string) keyspace.Object {
		return keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: name}
	}
	want := map[keyspace.Object]clustersim.ObjectOpBound{
		unitObj("web-0"): {MaxCreates: 2, MaxDeletes: 1},
		unitObj("web-1"): {MaxCreates: 1, MaxDeletes: 1},
		unitObj("web-2"): {MaxCreates: 2, MaxDeletes: 2},
		unitObj("web-9"): {MaxCreates: 0, MaxDeletes: 1},
	}
	for obj, wb := range want {
		if got := bounds[obj]; got != wb {
			t.Fatalf("bounds[%s] = %+v, want %+v", obj.Name, got, wb)
		}
	}

	// ExtraDeleteCreateOnRestart sabotage exceeds create/delete bounds after restart.
	sabCfg := clustersim.ControllerSimConfig{
		Seed:           21,
		Tenant:         "alpha",
		Nodes:          []string{"node-0"},
		JitterFree:     true,
		NodeTickMs:     -1,
		ResyncInterval: -1,
		QuiescenceMs:   200,
		AdminWrites: []clustersim.AdminWrite{
			{AtMs: 1, Kind: clustersim.AdminCreateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")}},
		},
		LifecycleEvents: []clustersim.ControllerLifecycleEvent{
			{AtMs: 50, Controller: clustersim.ControllerWorkload, Kind: clustersim.LifecycleCrash},
			{AtMs: 51, Controller: clustersim.ControllerWorkload, Kind: clustersim.LifecycleRestart},
		},
		Mutations: clustersim.ControllerSimMutations{
			ExtraDeleteCreateOnRestart: true,
		},
	}
	sabRes, err := clustersim.RunControllerSim(sabCfg)
	if err != nil {
		t.Fatalf("sabotage run failed: %v", err)
	}
	sabBounds := clustersim.ComputeScriptBounds(sabCfg.AdminWrites)
	viols := clustersim.CheckJitterFreeBounds(sabBounds, sabRes.ObservedBounds)
	if len(viols) == 0 {
		t.Fatalf("expected ExtraDeleteCreateOnRestart to violate bounds; observed=%+v bounds=%+v", sabRes.ObservedBounds, sabBounds)
	}
}

func TestEffectiveJitterFreeBoundsMatrix(t *testing.T) {
	unitObj := func(name string) keyspace.Object {
		return keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: name}
	}
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}

	script := []clustersim.AdminWrite{
		{AtMs: 1, Kind: clustersim.AdminApplyUnit, Name: "web-0"},
		{AtMs: 5, Kind: clustersim.AdminCreateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 3}},
		{AtMs: 45, Kind: clustersim.AdminUpdateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 2}},
		{AtMs: 60, Kind: clustersim.AdminApplyUnit, Name: "stray-9"},
	}
	base := clustersim.ComputeScriptBounds(script)
	// web-0 has MaxCreates=1, MaxDeletes=1 via early AdminApplyUnit, but never transitions desired->undesired.
	if got := base[unitObj("web-0")]; got != (clustersim.ObjectOpBound{MaxCreates: 1, MaxDeletes: 1}) {
		t.Fatalf("base[web-0] = %+v, want {1 1}", got)
	}
	if got := base[unitObj("web-1")]; got != (clustersim.ObjectOpBound{MaxCreates: 1, MaxDeletes: 0}) {
		t.Fatalf("base[web-1] = %+v, want {1 0}", got)
	}
	if got := base[unitObj("web-2")]; got != (clustersim.ObjectOpBound{MaxCreates: 1, MaxDeletes: 1}) {
		t.Fatalf("base[web-2] = %+v, want {1 1}", got)
	}
	if got := base[unitObj("stray-9")]; got != (clustersim.ObjectOpBound{MaxCreates: 0, MaxDeletes: 1}) {
		t.Fatalf("base[stray-9] = %+v, want {0 1}", got)
	}
	base[wlObj] = clustersim.ObjectOpBound{MaxCreates: 1, MaxDeletes: 1}

	twoWL := []clustersim.ControllerSpec{
		{Name: "wl-a", Role: clustersim.RoleWorkload, Tenant: "alpha"},
		{Name: "wl-b", Role: clustersim.RoleWorkload, Tenant: "alpha"},
		{Name: clustersim.ControllerPlacement, Role: clustersim.RolePlacement, Tenant: "alpha"},
	}
	oneWL := []clustersim.ControllerSpec{
		{Name: "wl-a", Role: clustersim.RoleWorkload, Tenant: "alpha"},
		{Name: clustersim.ControllerPlacement, Role: clustersim.RolePlacement, Tenant: "alpha"},
	}
	splitTenantWL := []clustersim.ControllerSpec{
		{Name: "wl-a", Role: clustersim.RoleWorkload, Tenant: "alpha"},
		{Name: "wl-b", Role: clustersim.RoleWorkload, Tenant: "beta"},
	}
	unitKind := clustersim.KindKey{Tenant: "alpha", Group: work.GroupWork, Kind: work.KindUnit}
	wlKind := clustersim.KindKey{Tenant: "alpha", Group: work.GroupWork, Kind: work.KindWorkload}
	unobsUnitPlan := &clustersim.PerturbationPlan{
		Family:     clustersim.PerturbationUnobserved,
		Controller: "wl-b",
		Kind:       unitKind,
		Object:     unitObj("web-1"),
	}

	cases := []struct {
		name      string
		ctrls     []clustersim.ControllerSpec
		plan      *clustersim.PerturbationPlan
		wantSlack bool
	}{
		{"reference_nil_plan", twoWL, nil, false},
		{"single_workload_replica", oneWL, &clustersim.PerturbationPlan{Family: clustersim.PerturbationUnobserved, Controller: "wl-a", Kind: unitKind}, false},
		{"default_empty_controllers", nil, &clustersim.PerturbationPlan{Family: clustersim.PerturbationUnobserved, Controller: clustersim.ControllerWorkload, Kind: unitKind}, false},
		{"split_tenants_one_per_tenant", splitTenantWL, &clustersim.PerturbationPlan{Family: clustersim.PerturbationUnobserved, Controller: "wl-a", Kind: unitKind}, false},
		{"intermediate_family", twoWL, &clustersim.PerturbationPlan{Family: clustersim.PerturbationIntermediate, Controller: "wl-b", Kind: unitKind}, false},
		{"non_unit_watch_kind", twoWL, &clustersim.PerturbationPlan{Family: clustersim.PerturbationUnobserved, Controller: "wl-b", Kind: wlKind}, false},
		{"non_workload_controller", twoWL, &clustersim.PerturbationPlan{Family: clustersim.PerturbationUnobserved, Controller: clustersim.ControllerPlacement, Kind: unitKind}, false},
		{"mismatched_plan_tenant", twoWL, &clustersim.PerturbationPlan{Family: clustersim.PerturbationUnobserved, Controller: "wl-b", Kind: clustersim.KindKey{Tenant: "beta", Group: work.GroupWork, Kind: work.KindUnit}}, false},
		{"unknown_controller", twoWL, &clustersim.PerturbationPlan{Family: clustersim.PerturbationUnobserved, Controller: "wl-missing", Kind: unitKind}, false},
		{"leaderless_unobserved_unit_watch", twoWL, unobsUnitPlan, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eff := clustersim.EffectiveJitterFreeBounds(base, script, tc.ctrls, "alpha", tc.plan)
			if base[unitObj("web-2")] != (clustersim.ObjectOpBound{MaxCreates: 1, MaxDeletes: 1}) {
				t.Fatalf("caller base map was mutated: %+v", base[unitObj("web-2")])
			}
			// Always-desired, stray, non-unit, and early-AdminApplyUnit objects never get slack.
			if got := eff[unitObj("web-0")]; got != (clustersim.ObjectOpBound{MaxCreates: 1, MaxDeletes: 1}) {
				t.Fatalf("web-0 = %+v, want {1 1}", got)
			}
			if got := eff[unitObj("web-1")]; got != (clustersim.ObjectOpBound{MaxCreates: 1, MaxDeletes: 0}) {
				t.Fatalf("web-1 = %+v, want {1 0}", got)
			}
			if got := eff[unitObj("stray-9")]; got != (clustersim.ObjectOpBound{MaxCreates: 0, MaxDeletes: 1}) {
				t.Fatalf("stray-9 = %+v, want {0 1}", got)
			}
			if got := eff[wlObj]; got != (clustersim.ObjectOpBound{MaxCreates: 1, MaxDeletes: 1}) {
				t.Fatalf("workload web = %+v, want {1 1}", got)
			}
			wantWeb2 := clustersim.ObjectOpBound{MaxCreates: 1, MaxDeletes: 1}
			if tc.wantSlack {
				wantWeb2 = clustersim.ObjectOpBound{MaxCreates: 2, MaxDeletes: 2}
			}
			if got := eff[unitObj("web-2")]; got != wantWeb2 {
				t.Fatalf("web-2 = %+v, want %+v", got, wantWeb2)
			}
		})
	}

	eff := clustersim.EffectiveJitterFreeBounds(base, script, twoWL, "alpha", unobsUnitPlan)
	if viols := clustersim.CheckJitterFreeBounds(eff, map[keyspace.Object]clustersim.ObjectOpCount{
		unitObj("web-2"): {Creates: 2, Deletes: 2},
	}); len(viols) != 0 {
		t.Fatalf("expected +1/+1 to pass, got %v", viols)
	}
	for _, over := range []clustersim.ObjectOpCount{{Creates: 3, Deletes: 2}, {Creates: 2, Deletes: 3}} {
		if viols := clustersim.CheckJitterFreeBounds(eff, map[keyspace.Object]clustersim.ObjectOpCount{
			unitObj("web-2"): over,
		}); len(viols) != 1 {
			t.Fatalf("expected +2 (%+v) to fail, got %v", over, viols)
		}
	}
}

func TestRunEvaluatedControllerSimUntriggeredPlanNoSlack(t *testing.T) {
	unitObj := func(name string) keyspace.Object {
		return keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: name}
	}
	web0 := unitObj("web-0")
	unitKind := clustersim.KindKey{Tenant: "alpha", Group: work.GroupWork, Kind: work.KindUnit}

	makeCfg := func(plan *clustersim.PerturbationPlan, suppress bool) clustersim.ControllerSimConfig {
		return clustersim.ControllerSimConfig{
			Seed:   21,
			Tenant: "alpha",
			Nodes:  []string{"node-0"},
			Controllers: []clustersim.ControllerSpec{
				{Name: "wl-a", Role: clustersim.RoleWorkload, Tenant: "alpha"},
				{Name: "wl-b", Role: clustersim.RoleWorkload, Tenant: "alpha"},
				{Name: clustersim.ControllerPlacement, Role: clustersim.RolePlacement, Tenant: "alpha"},
			},
			JitterFree:     true,
			NodeTickMs:     -1,
			ResyncInterval: -1,
			QuiescenceMs:   200,
			AdminWrites: []clustersim.AdminWrite{
				{AtMs: 1, Kind: clustersim.AdminCreateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")}},
				{AtMs: 100, Kind: clustersim.AdminUpdateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 0, Template: singleContainerTpl("img:v1")}},
			},
			LifecycleEvents: []clustersim.ControllerLifecycleEvent{
				{AtMs: 50, Controller: "wl-a", Kind: clustersim.LifecycleCrash},
				{AtMs: 51, Controller: "wl-a", Kind: clustersim.LifecycleRestart},
			},
			Plan: plan,
			Mutations: clustersim.ControllerSimMutations{
				ExtraDeleteCreateOnRestart: true,
				SuppressPerturbations:      suppress,
			},
		}
	}

	unmatchedPlan := &clustersim.PerturbationPlan{
		Name:       "unobserved/wl-b/work.nayutar/unit/never-matches/create-delete/test",
		Family:     clustersim.PerturbationUnobserved,
		Controller: "wl-b",
		Kind:       unitKind,
		Object:     unitObj("never-matches"),
		Trigger: clustersim.ContentMatcher{
			Object:       unitObj("never-matches"),
			BeforeExists: false,
			AfterExists:  true,
		},
		Cancel: clustersim.CancelMatcher{
			Object:   unitObj("never-matches"),
			OnDelete: true,
		},
	}
	matchingPlan := &clustersim.PerturbationPlan{
		Name:       "unobserved/wl-b/work.nayutar/unit/web-0/create-delete/test",
		Family:     clustersim.PerturbationUnobserved,
		Controller: "wl-b",
		Kind:       unitKind,
		Object:     web0,
		Trigger: clustersim.ContentMatcher{
			Object:       web0,
			BeforeExists: false,
			AfterExists:  true,
		},
		Cancel: clustersim.CancelMatcher{
			Object:   web0,
			OnDelete: true,
		},
	}

	probeCfg := makeCfg(unmatchedPlan, false)
	base := clustersim.ComputeScriptBounds(probeCfg.AdminWrites)
	if got := base[web0]; got != (clustersim.ObjectOpBound{MaxCreates: 1, MaxDeletes: 1}) {
		t.Fatalf("base[web-0] = %+v, want {1 1}", got)
	}
	for _, p := range []*clustersim.PerturbationPlan{unmatchedPlan, matchingPlan} {
		eff := clustersim.EffectiveJitterFreeBounds(base, probeCfg.AdminWrites, probeCfg.Controllers, probeCfg.Tenant, p)
		if got := eff[web0]; got != (clustersim.ObjectOpBound{MaxCreates: 2, MaxDeletes: 2}) {
			t.Fatalf("effective[web-0] for %s = %+v, want {2 2}", p.Name, got)
		}
	}

	wantObs := clustersim.ObjectOpCount{Creates: 2, Deletes: 2}
	wantViol := clustersim.BoundViolation{
		Object:     web0,
		Creates:    2,
		MaxCreates: 1,
		Deletes:    2,
		MaxDeletes: 1,
	}

	cases := []struct {
		name          string
		plan          *clustersim.PerturbationPlan
		suppress      bool
		wantTriggered bool
	}{
		{"unmatched_trigger", unmatchedPlan, false, false},
		{"suppressed_matching_plan", matchingPlan, true, false},
		{"triggered_matching_plan", matchingPlan, false, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev, err := clustersim.RunEvaluatedControllerSim(makeCfg(tc.plan, tc.suppress), clustersim.EvalOptions{
				Scenario:              "adr0105-triggered-gate/" + tc.name,
				CheckJitterFreeBounds: true,
			})
			if err != nil {
				t.Fatalf("RunEvaluatedControllerSim: %v", err)
			}
			if ev.Sim.Perturbation.Triggered != tc.wantTriggered {
				t.Fatalf("Triggered = %v, want %v (outcome=%+v)", ev.Sim.Perturbation.Triggered, tc.wantTriggered, ev.Sim.Perturbation)
			}
			if got := ev.Sim.ObservedBounds[web0]; got != wantObs {
				t.Fatalf("observed[web-0] = %+v, want %+v", got, wantObs)
			}
			if tc.wantTriggered {
				if len(ev.BoundViolations) != 0 || ev.Err != nil {
					t.Fatalf("expected triggered plan to allow +1/+1 slack, got viols=%v err=%v", ev.BoundViolations, ev.Err)
				}
				return
			}
			if len(ev.BoundViolations) != 1 || ev.BoundViolations[0] != wantViol || ev.Err == nil {
				t.Fatalf("expected strict bound violation %+v on untriggered plan, got viols=%+v err=%v", wantViol, ev.BoundViolations, ev.Err)
			}
		})
	}
}

func TestCtrlCorePeriodicResyncAndNodeTick(t *testing.T) {
	// Node periodic tick transitions placed unit to PhaseRunning without charging RecoveryCtrlEvents when idle.
	cfg := clustersim.ControllerSimConfig{
		Seed:           31,
		Tenant:         "alpha",
		Nodes:          []string{"node-0"},
		JitterFree:     true,
		NodeTickMs:     50,
		ResyncInterval: -1,
		QuiescenceMs:   200,
		AdminWrites: []clustersim.AdminWrite{
			{AtMs: 1, Kind: clustersim.AdminCreateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")}},
		},
	}
	res, err := clustersim.RunControllerSim(cfg)
	if err != nil {
		t.Fatalf("node tick run failed: %v", err)
	}
	if res.NodeTicksTotal == 0 || res.NodeTicksInRecovery == 0 {
		t.Fatalf("expected node ticks > 0: total=%d recovery=%d", res.NodeTicksTotal, res.NodeTicksInRecovery)
	}
	if res.RecoveryCtrlEvents != 0 {
		t.Fatalf("empty recovery node ticks charged RecoveryCtrlEvents = %d, want 0", res.RecoveryCtrlEvents)
	}
	if len(res.FinalStore.Units) != 1 {
		t.Fatalf("units = %d, want 1", len(res.FinalStore.Units))
	}
	u0, _ := controller.DecodeUnitItem(res.FinalStore.Units[0])
	if u0.Status.Phase != work.PhaseRunning {
		t.Fatalf("unit phase = %q, want Running", u0.Status.Phase)
	}

	// Watch-only loss (DropUnitWatchMapping + Resync disabled) leaves unit unplaced.
	dropWatch := clustersim.ControllerSimConfig{
		Seed:           32,
		Tenant:         "alpha",
		Nodes:          []string{"node-0"},
		JitterFree:     true,
		NodeTickMs:     -1,
		ResyncInterval: -1,
		QuiescenceMs:   100,
		AdminWrites: []clustersim.AdminWrite{
			{AtMs: 1, Kind: clustersim.AdminCreateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")}},
		},
		Mutations: clustersim.ControllerSimMutations{DropUnitWatchMapping: true},
	}
	dwRes, err := clustersim.RunControllerSim(dropWatch)
	if err != nil {
		t.Fatalf("drop watch run failed: %v", err)
	}
	du, _ := controller.DecodeUnitItem(dwRes.FinalStore.Units[0])
	if du.Spec.Placement != nil {
		t.Fatalf("expected unit unplaced without resync under DropUnitWatchMapping, got %+v", du.Spec.Placement)
	}

	// Enabling periodic resync recovers placement from DropUnitWatchMapping (default waits 1 full period).
	withResync := dropWatch
	withResync.ResyncInterval = 40 * time.Millisecond
	wrRes, err := clustersim.RunControllerSim(withResync)
	if err != nil {
		t.Fatalf("with resync run failed: %v", err)
	}
	if wrRes.HitRecoveryBudget || wrRes.HitTotalStepCap || !wrRes.Quiescent {
		t.Fatalf("withResync did not exit cleanly at quiescence: budget=%v cap=%v quiescent=%v", wrRes.HitRecoveryBudget, wrRes.HitTotalStepCap, wrRes.Quiescent)
	}
	wru, _ := controller.DecodeUnitItem(wrRes.FinalStore.Units[0])
	if wru.Spec.Placement == nil {
		t.Fatal("expected periodic resync to place unit despite DropUnitWatchMapping")
	}
	if wrRes.ResyncTicksInRecovery[clustersim.ControllerPlacement] == 0 {
		t.Fatalf("expected placement resync tick tracked in recovery: %+v", wrRes.ResyncTicksInRecovery)
	}

	// DropUnitResync keeps unit unplaced even with periodic resync enabled.
	dropBoth := withResync
	dropBoth.Mutations.DropUnitResync = true
	dbRes, err := clustersim.RunControllerSim(dropBoth)
	if err != nil {
		t.Fatalf("drop both run failed: %v", err)
	}
	if dbRes.HitRecoveryBudget || dbRes.HitTotalStepCap || !dbRes.Quiescent {
		t.Fatalf("dropBoth did not exit cleanly at quiescence: budget=%v cap=%v quiescent=%v", dbRes.HitRecoveryBudget, dbRes.HitTotalStepCap, dbRes.Quiescent)
	}
	dbu, _ := controller.DecodeUnitItem(dbRes.FinalStore.Units[0])
	if dbu.Spec.Placement != nil {
		t.Fatalf("expected unit unplaced under DropUnitWatchMapping+DropUnitResync, got %+v", dbu.Spec.Placement)
	}
}

func TestCtrlCoreWriteLedgerClassifyAll8Cases(t *testing.T) {
	obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
	casErr := &envelope.Error{Kind: envelope.ErrConflict, Path: resource.RevisionPath, Detail: "mismatch"}
	nonRevPatchErr := &patch.Error{Kind: patch.Conflict, Path: "status/phase", Detail: "test failed"}

	// 1. Other controller in interval -> ConflictRealCAS.
	l1 := clustersim.NewWriteLedger()
	l1.Record(clustersim.WriteLedgerEntry{Object: obj, ModRev: 6, Writer: "unit-placement", IsController: true, Op: "apply"})
	if got := clustersim.ClassifyRejectedWrite(l1, clustersim.RejectedWriteInput{
		WriterController: "workload", Object: obj, ExpectedRev: 5, RejectStoreRev: 6, Err: casErr,
	}); got != clustersim.ConflictRealCAS {
		t.Fatalf("case 1 (other): got %v, want real_cas", got)
	}

	// 2. Only self controller in interval -> ConflictSelf.
	l2 := clustersim.NewWriteLedger()
	l2.Record(clustersim.WriteLedgerEntry{Object: obj, ModRev: 6, Writer: "workload", IsController: true, Op: "apply"})
	if got := clustersim.ClassifyRejectedWrite(l2, clustersim.RejectedWriteInput{
		WriterController: "workload", Object: obj, ExpectedRev: 5, RejectStoreRev: 6, Err: casErr,
	}); got != clustersim.ConflictSelf {
		t.Fatalf("case 2 (self): got %v, want self", got)
	}

	// 3. Only environment (admin/node) in interval -> ConflictEnv.
	l3 := clustersim.NewWriteLedger()
	l3.Record(clustersim.WriteLedgerEntry{Object: obj, ModRev: 6, Writer: clustersim.ActorNode, IsController: false, Op: "patchStatus"})
	if got := clustersim.ClassifyRejectedWrite(l3, clustersim.RejectedWriteInput{
		WriterController: "workload", Object: obj, ExpectedRev: 5, RejectStoreRev: 6, Err: casErr,
	}); got != clustersim.ConflictEnv {
		t.Fatalf("case 3 (env): got %v, want env", got)
	}

	// 4. Harness-injected error -> ConflictInjected (never (a)-(d)).
	if got := clustersim.ClassifyRejectedWrite(l1, clustersim.RejectedWriteInput{
		WriterController: "workload", Object: obj, ExpectedRev: 5, RejectStoreRev: 6, Err: casErr, Injected: true,
	}); got != clustersim.ConflictInjected {
		t.Fatalf("case 4 (injected): got %v, want injected", got)
	}

	// 5. Delete and recreate: other deleted at rev 7, admin recreated at rev 9 -> ConflictRealCAS.
	l5 := clustersim.NewWriteLedger()
	l5.Record(clustersim.WriteLedgerEntry{Object: obj, ModRev: 7, Writer: "workload", IsController: true, Op: "delete"})
	l5.Record(clustersim.WriteLedgerEntry{Object: obj, ModRev: 9, Writer: clustersim.ActorAdmin, IsController: false, Op: "apply"})
	if got := clustersim.ClassifyRejectedWrite(l5, clustersim.RejectedWriteInput{
		WriterController: "unit-placement", Object: obj, ExpectedRev: 5, RejectStoreRev: 9, HasBodyCheck: true, BodyExists: true, CurrentBodyRev: 9, Err: casErr,
	}); got != clustersim.ConflictRealCAS {
		t.Fatalf("case 5 (delete+recreate): got %v, want real_cas", got)
	}

	// 6. Both self and other in interval -> ConflictRealCAS takes precedence.
	l6 := clustersim.NewWriteLedger()
	l6.Record(clustersim.WriteLedgerEntry{Object: obj, ModRev: 6, Writer: "workload", IsController: true, Op: "apply"})
	l6.Record(clustersim.WriteLedgerEntry{Object: obj, ModRev: 8, Writer: "unit-placement", IsController: true, Op: "apply"})
	if got := clustersim.ClassifyRejectedWrite(l6, clustersim.RejectedWriteInput{
		WriterController: "workload", Object: obj, ExpectedRev: 5, RejectStoreRev: 8, Err: casErr,
	}); got != clustersim.ConflictRealCAS {
		t.Fatalf("case 6 (both self & other): got %v, want real_cas", got)
	}

	// 7. Other's write strictly before/at last observation -> excluded (versioned and CreateOnly).
	l7 := clustersim.NewWriteLedger()
	l7.Record(clustersim.WriteLedgerEntry{Object: obj, ModRev: 5, Writer: "unit-placement", IsController: true, Op: "apply"})
	l7.Record(clustersim.WriteLedgerEntry{Object: obj, ModRev: 8, Writer: clustersim.ActorAdmin, IsController: false, Op: "update"})
	if got := clustersim.ClassifyRejectedWrite(l7, clustersim.RejectedWriteInput{
		WriterController: "workload", Object: obj, ExpectedRev: 5, RejectStoreRev: 8, Err: casErr,
	}); got != clustersim.ConflictEnv {
		t.Fatalf("case 7a (versioned before obs): got %v, want env", got)
	}
	if got := clustersim.ClassifyRejectedWrite(l7, clustersim.RejectedWriteInput{
		WriterController: "workload", Object: obj, ExpectedRev: 0, ObservedRev: 6, CreateOnly: true, RejectStoreRev: 8, HasBodyCheck: true, BodyExists: true, CurrentBodyRev: 8, Err: casErr,
	}); got != clustersim.ConflictEnv {
		t.Fatalf("case 7b (createOnly before obs): got %v, want env", got)
	}

	// 8. Non-body Txn compare failures -> ConflictNonBodyTxn.
	if got := clustersim.ClassifyRejectedWrite(l1, clustersim.RejectedWriteInput{
		WriterController: "workload", Object: obj, ExpectedRev: 5, RejectStoreRev: 6, Err: casErr, NonBodyTxnFail: true,
	}); got != clustersim.ConflictNonBodyTxn {
		t.Fatalf("case 8a (explicit NonBodyTxnFail): got %v, want non_body_txn", got)
	}
	if got := clustersim.ClassifyRejectedWrite(l1, clustersim.RejectedWriteInput{
		WriterController: "workload", Object: obj, ExpectedRev: 5, RejectStoreRev: 6, HasBodyCheck: true, BodyExists: true, CurrentBodyRev: 5, Err: casErr,
	}); got != clustersim.ConflictNonBodyTxn {
		t.Fatalf("case 8b (body rev unchanged): got %v, want non_body_txn", got)
	}
	if got := clustersim.ClassifyRejectedWrite(l1, clustersim.RejectedWriteInput{
		WriterController: "workload", Object: obj, ExpectedRev: 5, RejectStoreRev: 6, Err: nonRevPatchErr,
	}); got != clustersim.ConflictNonBodyTxn {
		t.Fatalf("case 8c (non-revision patch conflict): got %v, want non_body_txn", got)
	}
	if got := clustersim.ClassifyRejectedWrite(l1, clustersim.RejectedWriteInput{
		WriterController: "workload", Object: obj, ExpectedRev: 5, RejectStoreRev: 6, Err: &ownership.Error{Code: ownership.CodeOwnershipConflict},
	}); got != clustersim.ConflictNone {
		t.Fatalf("K201 ownership error should be ConflictNone, got %v", got)
	}
}

func TestCtrlCoreNodeEvictWithoutSyntheticSysNodesNotify(t *testing.T) {
	nodes := []string{"node-0", "node-1", "node-2"}
	cands := make([]work.NodeCandidate, len(nodes))
	for i, n := range nodes {
		cands[i] = work.NodeCandidate{Name: n, State: detector.StateReady}
	}
	placedNode, ok := work.SelectPlacementNode("web-0", cands)
	if !ok {
		t.Fatal("expected SelectPlacementNode to choose a node for web-0")
	}
	cfg := clustersim.ControllerSimConfig{
		Seed:                61,
		Tenant:              "alpha",
		Nodes:               nodes,
		JitterFree:          true,
		NodeTickMs:          -1,
		ResyncInterval:      -1,
		QuiescenceMs:        100,
		RetainUntimedEvents: true,
		AdminWrites: []clustersim.AdminWrite{
			{
				AtMs:     1,
				Kind:     clustersim.AdminCreateWorkload,
				Name:     "web",
				Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")},
			},
		},
		NodeEvents: []clustersim.NodeScriptEvent{
			{AtMs: 50, Node: placedNode, Kind: clustersim.NodeEvict},
		},
	}
	ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
		Scenario: "no-synthetic-sys-nodes",
	})
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	for _, ue := range ev.Sim.UntimedEvents {
		if ue.EventKind == "sync+notify" && ue.Target == "sys/nodes" {
			t.Fatalf("unexpected synthetic sys/nodes sync+notify event: %+v", ue)
		}
	}
	if ev.Outcome != clustersim.OutcomeStall {
		t.Fatalf("expected OutcomeStall for evicted Pending unit without unit write/tick/resync, got %s (err=%v)", ev.Outcome, ev.Err)
	}
	if len(ev.Sim.FinalStore.Units) != 1 {
		t.Fatalf("units = %d, want 1", len(ev.Sim.FinalStore.Units))
	}
	u0, derr := controller.DecodeUnitItem(ev.Sim.FinalStore.Units[0])
	if derr != nil {
		t.Fatalf("decode web-0: %v", derr)
	}
	if u0.Spec.Placement == nil || u0.Spec.Placement.Node != placedNode || (u0.Status.Phase != "" && u0.Status.Phase != work.PhasePending) {
		t.Fatalf("expected web-0 still unstarted on %s, got placement=%+v phase=%q", placedNode, u0.Spec.Placement, u0.Status.Phase)
	}
}

func TestCtrlCoreReReadStateMachineAndPlacementPropagation(t *testing.T) {
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
	u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
	unitSpecRecWithUID := func(img, ownerUID string) lkal.Record {
		sp := singleContainerUnitSpec(
			lkal.Ref{work.QualifiedWorkload, "web"},
			img,
			nil,
		)
		sp.OwnerUID = ownerUID
		rec, _ := work.EncodeUnitSpec(sp)
		return rec
	}
	unitSpecRec := func(img string) lkal.Record {
		return unitSpecRecWithUID(img, "11111111-1111-4111-8111-111111111111")
	}

	t.Run("NoLeakAfterMaxRetriesExhausted", func(t *testing.T) {
		ran := false
		res, err := clustersim.RunControllerSim(clustersim.ControllerSimConfig{
			Seed:                71,
			Tenant:              "alpha",
			Nodes:               []string{"node-0"},
			MaxDelayMs:          1,
			NodeTickMs:          -1,
			ResyncInterval:      -1,
			QuiescenceMs:        200,
			RetainUntimedEvents: true,
			Faults:              clustersim.FaultConfig{CASPermille: 1000},
			Controllers: []clustersim.ControllerSpec{
				{
					Name:       "exhaust-ctrl",
					Role:       clustersim.RoleCustom,
					Tenant:     "alpha",
					Scope:      controller.WorkloadControllerScope("alpha"),
					Principal:  clustersim.PrincipalWorkload,
					MaxRetries: 1,
					Watches: []controller.WatchSource{
						{Tenant: "alpha", Group: work.GroupWork, Kind: work.KindWorkload},
						{Tenant: "alpha", Group: work.GroupWork, Kind: work.KindUnit, KeyFunc: clustersim.UnitOwnerKeyFunc("alpha")},
					},
					Reconcile: func(rctx context.Context, client *controller.ScopedClient, tn, _ string) error {
						if ran {
							return nil
						}
						ran = true
						_, cerr := client.CheckThenApply(rctx, tn, u0Obj, nil, func(*lkal.Record) (lkal.Record, bool, error) {
							return unitSpecRec("img:v1"), true, nil
						})
						if !errors.Is(cerr, controller.ErrConflictBudgetExhausted) {
							t.Errorf("expected ErrConflictBudgetExhausted, got %v", cerr)
						}
						// Subsequent reads in the same reconcile must be classified as "first", not leaked "reread".
						_, _, _ = client.Get(rctx, tn, u0Obj)
						_, _ = client.List(rctx, tn, work.GroupWork, work.KindUnit, resource.ListOptions{})
						return nil
					},
				},
			},
			AdminWrites: []clustersim.AdminWrite{
				{AtMs: 1, Kind: clustersim.AdminCreateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")}},
			},
		})
		if err != nil {
			t.Fatalf("run failed: %v", err)
		}
		var getClasses []string
		var listClasses []string
		for _, ue := range res.UntimedEvents {
			if ue.Controller != "exhaust-ctrl" {
				continue
			}
			if ue.EventKind == "read:get" && strings.HasSuffix(ue.Target, "/web-0") {
				getClasses = append(getClasses, ue.ReadClass)
			}
			if ue.EventKind == "read:list" {
				listClasses = append(listClasses, ue.ReadClass)
			}
		}
		wantGets := []string{"first", "reread", "first"}
		if !slices.Equal(getClasses, wantGets) {
			t.Fatalf("Get(web-0) ReadClasses = %v, want %v", getClasses, wantGets)
		}
		if !slices.Equal(listClasses, []string{"first"}) {
			t.Fatalf("post-exhaustion List(unit) ReadClasses = %v, want [first]", listClasses)
		}
	})

	t.Run("NoLeakAfterAbortSecondGetSameTarget", func(t *testing.T) {
		ran := false
		res, err := clustersim.RunControllerSim(clustersim.ControllerSimConfig{
			Seed:                72,
			Tenant:              "alpha",
			Nodes:               []string{"node-0"},
			MaxDelayMs:          1,
			NodeTickMs:          -1,
			ResyncInterval:      -1,
			QuiescenceMs:        200,
			RetainUntimedEvents: true,
			Faults:              clustersim.FaultConfig{CASPermille: 1000, MaxInjected: 1},
			Controllers: []clustersim.ControllerSpec{
				{
					Name:      "abort-ctrl",
					Role:      clustersim.RoleCustom,
					Tenant:    "alpha",
					Scope:     controller.WorkloadControllerScope("alpha"),
					Principal: clustersim.PrincipalWorkload,
					Watches: []controller.WatchSource{
						{Tenant: "alpha", Group: work.GroupWork, Kind: work.KindWorkload},
						{Tenant: "alpha", Group: work.GroupWork, Kind: work.KindUnit, KeyFunc: clustersim.UnitOwnerKeyFunc("alpha")},
					},
					Reconcile: func(rctx context.Context, client *controller.ScopedClient, tn, _ string) error {
						if ran {
							return nil
						}
						ran = true
						calls := 0
						_, aerr := client.CheckThenApply(rctx, tn, u0Obj, nil, func(*lkal.Record) (lkal.Record, bool, error) {
							calls++
							if calls == 1 {
								return unitSpecRec("img:v1"), true, nil
							}
							return lkal.Record{}, false, nil
						})
						if aerr != nil {
							t.Errorf("unexpected apply err: %v", aerr)
						}
						// Second Get of same target web-0 without intervening write must reset inReRead.
						_, _, _ = client.Get(rctx, tn, u0Obj)
						return nil
					},
				},
			},
			AdminWrites: []clustersim.AdminWrite{
				{AtMs: 1, Kind: clustersim.AdminCreateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")}},
			},
		})
		if err != nil {
			t.Fatalf("run failed: %v", err)
		}
		var getClasses []string
		for _, ue := range res.UntimedEvents {
			if ue.Controller == "abort-ctrl" && ue.EventKind == "read:get" && strings.HasSuffix(ue.Target, "/web-0") {
				getClasses = append(getClasses, ue.ReadClass)
			}
		}
		wantGets := []string{"first", "reread", "first"}
		if !slices.Equal(getClasses, wantGets) {
			t.Fatalf("Get(web-0) ReadClasses after ok=false abort = %v, want %v", getClasses, wantGets)
		}
	})

	t.Run("NoLeakAfterNotExistsAbort", func(t *testing.T) {
		ran := false
		res, err := clustersim.RunControllerSim(clustersim.ControllerSimConfig{
			Seed:                73,
			Tenant:              "alpha",
			Nodes:               []string{"node-0"},
			JitterFree:          true,
			NodeTickMs:          -1,
			ResyncInterval:      -1,
			QuiescenceMs:        200,
			RetainUntimedEvents: true,
			Controllers: []clustersim.ControllerSpec{
				{
					Name:      "absent-ctrl",
					Role:      clustersim.RoleCustom,
					Tenant:    "alpha",
					Scope:     controller.WorkloadControllerScope("alpha"),
					Principal: clustersim.PrincipalWorkload,
					Watches: []controller.WatchSource{
						{Tenant: "alpha", Group: work.GroupWork, Kind: work.KindUnit},
					},
					Reconcile: func(rctx context.Context, client *controller.ScopedClient, tn, _ string) error {
						if ran {
							return nil
						}
						ran = true
						doc, exists, gerr := client.Get(rctx, tn, u0Obj)
						if gerr != nil || !exists {
							return gerr
						}
						_, perr := client.CheckThenApplyExact(rctx, tn, u0Obj, &doc, func(lkal.Record) (lkal.Record, bool, error) {
							rec, _ := work.EncodeUnitSpec(singleContainerUnitSpec(nil, "img:v1", nil))
							return rec, true, nil
						})
						if perr != nil {
							t.Errorf("unexpected applyExact err: %v", perr)
						}
						// After !exists abort on ApplyExact retry, List(unit) must be a "first" read.
						_, _ = client.List(rctx, tn, work.GroupWork, work.KindUnit, resource.ListOptions{})
						return nil
					},
				},
			},
			AdminWrites: []clustersim.AdminWrite{
				{AtMs: 1, Kind: clustersim.AdminApplyUnit, Name: "web-0", Unit: singleContainerUnitSpec(nil, "img:v1", nil)},
				// At t=1 apply, t=2 sync+notify, t=3 Get(web-0), t=4 Prune(web-0) -> delete at t=3 forces CAS then !exists on retry.
				{AtMs: 3, Kind: clustersim.AdminDeleteUnit, Name: "web-0"},
			},
		})
		if err != nil {
			t.Fatalf("run failed: %v", err)
		}
		var sawAbsentReRead bool
		var listClasses []string
		for _, ue := range res.UntimedEvents {
			if ue.Controller != "absent-ctrl" {
				continue
			}
			if ue.EventKind == "read:get" && ue.ReadClass == "reread" && ue.Outcome == "absent" {
				sawAbsentReRead = true
			}
			if ue.EventKind == "read:list" {
				listClasses = append(listClasses, ue.ReadClass)
			}
		}
		if !sawAbsentReRead {
			t.Fatalf("expected absent reread on deleted web-0, events=%+v", res.UntimedEvents)
		}
		if !slices.Equal(listClasses, []string{"first"}) {
			t.Fatalf("List(unit) after !exists abort = %v, want [first]", listClasses)
		}
	})

	t.Run("PlacementTrailingPatchStatusRefreshesAfterRetryCommit", func(t *testing.T) {
		var patchObs *clustersim.WriteObservation
		var retryApplyRev store.Rev
		res, err := clustersim.RunControllerSim(clustersim.ControllerSimConfig{
			Seed:                    74,
			Tenant:                  "alpha",
			Nodes:                   []string{"node-0"},
			JitterFree:              true,
			NodeTickMs:              -1,
			ResyncInterval:          -1,
			QuiescenceMs:            200,
			RetainWriteObservations: true,
			Controllers: []clustersim.ControllerSpec{
				{Name: clustersim.ControllerPlacement, Role: clustersim.RolePlacement, Tenant: "alpha"},
			},
			AdminWrites: []clustersim.AdminWrite{
				{AtMs: 1, Kind: clustersim.AdminApplyUnit, Name: "web-0", Unit: singleContainerUnitSpec(nil, "img:v1", nil)},
			},
			CustomEvents: []clustersim.CustomScriptEvent{
				{
					// t=1 create web-0, t=2 sync+notify, t=3 Get(web-0), t=4 ListNodes, t=5 Apply(web-0).
					AtMs: 4,
					Tag:  "bump-unit-and-add-node",
					Fn: func(rctx context.Context, h *clustersim.ControllerHarness) error {
						rec, rerr := h.Nodes().Register(rctx, "node-1", []string{"rack-0"}, 500)
						if rerr != nil {
							return rerr
						}
						if _, serr := h.Nodes().SetReady(rctx, rec, 501); serr != nil {
							return serr
						}
						cur, gerr := h.Objects().Get(rctx, u0Obj)
						if gerr != nil {
							return gerr
						}
						specV2, _ := work.EncodeUnitSpec(singleContainerUnitSpec(nil, "img:v2", nil))
						return h.SetActiveWriter(clustersim.ActorAdmin, false, "apply", func() error {
							_, aerr := h.Objects().Apply(rctx, clustersim.PrincipalAdmin, controller.BuildSpecEnvelope(u0Obj, controller.EnvelopeRevision(cur), specV2), resource.ApplyOptions{})
							return aerr
						})
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("run failed: %v", err)
		}
		var conflictSeq uint64
		for i := range res.Writes {
			w := &res.Writes[i]
			if w.Op == "apply" && w.Err != nil && conflictSeq == 0 {
				conflictSeq = w.ReconcileSeq
			}
			if conflictSeq != 0 && w.ReconcileSeq == conflictSeq {
				if w.Op == "apply" && w.IsRetry && w.Err == nil {
					retryApplyRev = w.RevAfter
				}
				if w.Op == "patchStatus" && !w.IsRetry && patchObs == nil {
					patchObs = w
				}
			}
		}
		if retryApplyRev == 0 || patchObs == nil {
			t.Fatalf("missing retry apply (%d) or trailing patchStatus (%v)", retryApplyRev, patchObs != nil)
		}
		uIn := patchObs.Inputs.Objects[u0Obj]
		if uIn.FromSnapshot || uIn.ReadRev != retryApplyRev {
			t.Fatalf("trailing patchStatus uObj input = {fromSnap:%v readRev:%d}, want {false %d}", uIn.FromSnapshot, uIn.ReadRev, retryApplyRev)
		}
		if len(patchObs.Inputs.Nodes.Nodes) != 2 {
			t.Fatalf("trailing patchStatus Nodes count = %d, want 2 (refreshed with node-1)", len(patchObs.Inputs.Nodes.Nodes))
		}
	})

	t.Run("PlacementTrailingPatchStatusRefreshesAfterRetryAbort", func(t *testing.T) {
		var (
			patchObs *clustersim.WriteObservation
			histRef  *clustersim.StoreHistory
		)
		res, err := clustersim.RunControllerSim(clustersim.ControllerSimConfig{
			Seed:                    75,
			Tenant:                  "alpha",
			Nodes:                   []string{"node-0"},
			JitterFree:              true,
			NodeTickMs:              -1,
			ResyncInterval:          -1,
			QuiescenceMs:            200,
			RetainWriteObservations: true,
			CaptureStoreSnapshots:   true,
			Controllers: []clustersim.ControllerSpec{
				{Name: clustersim.ControllerPlacement, Role: clustersim.RolePlacement, Tenant: "alpha"},
			},
			AdminWrites: []clustersim.AdminWrite{
				{AtMs: 1, Kind: clustersim.AdminApplyUnit, Name: "web-0", Unit: singleContainerUnitSpec(nil, "img:v1", nil)},
			},
			OnWrite: func(h *clustersim.ControllerHarness, _ clustersim.WriteObservation) {
				histRef = h.History()
			},
			CustomEvents: []clustersim.CustomScriptEvent{
				{
					// Pre-place web-0 on node-0 and add node-1 so placement's Apply retry sees it already placed (ok=false)
					// and immediately issues trailing PatchStatus(Scheduled=true).
					AtMs: 4,
					Tag:  "preplace-unit-and-add-node",
					Fn: func(rctx context.Context, h *clustersim.ControllerHarness) error {
						rec, rerr := h.Nodes().Register(rctx, "node-1", []string{"rack-0"}, 600)
						if rerr != nil {
							return rerr
						}
						if _, serr := h.Nodes().SetReady(rctx, rec, 601); serr != nil {
							return serr
						}
						cur, gerr := h.Objects().Get(rctx, u0Obj)
						if gerr != nil {
							return gerr
						}
						placedSpec, _ := work.EncodeUnitSpec(singleContainerUnitSpec(
							nil,
							"img:v1",
							&work.Placement{Node: "node-0", Epoch: 1},
						))
						return h.SetActiveWriter(clustersim.ActorAdmin, false, "apply", func() error {
							_, aerr := h.Objects().Apply(rctx, clustersim.PrincipalAdmin, controller.BuildSpecEnvelope(u0Obj, controller.EnvelopeRevision(cur), placedSpec), resource.ApplyOptions{})
							return aerr
						})
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("run failed: %v", err)
		}
		var conflictSeq uint64
		for i := range res.Writes {
			w := &res.Writes[i]
			if w.Op == "apply" && w.Err != nil && conflictSeq == 0 {
				conflictSeq = w.ReconcileSeq
			}
			if conflictSeq != 0 && w.ReconcileSeq == conflictSeq && w.Op == "patchStatus" && !w.IsRetry && patchObs == nil {
				patchObs = w
			}
		}
		if patchObs == nil {
			t.Fatalf("missing trailing patchStatus after aborted Apply retry (conflictSeq=%d)", conflictSeq)
		}
		uIn := patchObs.Inputs.Objects[u0Obj]
		if uIn.FromSnapshot {
			t.Fatalf("trailing patchStatus after ok=false abort kept stale snapshot uObj input: %+v", uIn)
		}
		if len(patchObs.Inputs.Nodes.Nodes) != 2 {
			t.Fatalf("trailing patchStatus Nodes count = %d, want 2 (refreshed with node-1)", len(patchObs.Inputs.Nodes.Nodes))
		}
		if sw, sr := clustersim.IsStaleFirstReadWrite("alpha", histRef, *patchObs); sw || sr {
			t.Fatalf("trailing patchStatus falsely classified as stale first-read: (%v, %v)", sw, sr)
		}
	})

	t.Run("ObservationalRetryFreshNonTargetDetectsOmittedReRead", func(t *testing.T) {
		ran := false
		res, err := clustersim.RunControllerSim(clustersim.ControllerSimConfig{
			Seed:                    76,
			Tenant:                  "alpha",
			Nodes:                   []string{"node-0"},
			JitterFree:              true,
			NodeTickMs:              -1,
			ResyncInterval:          -1,
			QuiescenceMs:            200,
			RetainWriteObservations: true,
			Controllers: []clustersim.ControllerSpec{
				{
					Name:      clustersim.ControllerWorkload,
					Role:      clustersim.RoleCustom,
					Tenant:    "alpha",
					Scope:     controller.WorkloadControllerScope("alpha"),
					Principal: clustersim.PrincipalWorkload,
					Watches: []controller.WatchSource{
						{Tenant: "alpha", Group: work.GroupWork, Kind: work.KindWorkload},
						{Tenant: "alpha", Group: work.GroupWork, Kind: work.KindUnit, KeyFunc: clustersim.UnitOwnerKeyFunc("alpha")},
					},
					Reconcile: func(rctx context.Context, client *controller.ScopedClient, tn, _ string) error {
						if ran {
							return nil
						}
						ran = true
						wlDoc, exists, gerr := client.Get(rctx, tn, wlObj)
						if gerr != nil || !exists {
							return gerr
						}
						wlUID := controller.EnvelopeUID(wlDoc)
						listRes, lerr := client.List(rctx, tn, work.GroupWork, work.KindUnit, resource.ListOptions{})
						if lerr != nil || len(listRes.Items) == 0 {
							return lerr
						}
						initU0 := listRes.Items[0]
						// Intentionally do NOT re-read wlObj or List(unit) on retry even though
						// ReuseStaleNonTargetInputsOnRetry is false.
						_, aerr := client.CheckThenApply(rctx, tn, u0Obj, &initU0, func(*lkal.Record) (lkal.Record, bool, error) {
							return unitSpecRecWithUID("img:v2", wlUID), true, nil
						})
						return aerr
					},
				},
			},
			AdminWrites: []clustersim.AdminWrite{
				{AtMs: 1, Kind: clustersim.AdminCreateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v2")}},
				{AtMs: 1, Kind: clustersim.AdminApplyUnit, Name: "web-0", Principal: clustersim.PrincipalWorkload, Unit: singleContainerUnitSpec(lkal.Ref{work.QualifiedWorkload, "web"}, "img:v1", nil)},
			},
			CustomEvents: []clustersim.CustomScriptEvent{
				{
					// t=1 create web + apply web-0, t=2 sync+notify(workload, unit), t=3 Get(web), t=4 List(unit), t=5 Apply(web-0).
					AtMs: 4,
					Tag:  "peer-cas-on-web0",
					Fn: func(rctx context.Context, h *clustersim.ControllerHarness) error {
						cur, gerr := h.Objects().Get(rctx, u0Obj)
						if gerr != nil {
							return gerr
						}
						return h.SetActiveWriter(clustersim.ControllerPlacement, true, "patchStatus", func() error {
							_, perr := h.Objects().PatchStatus(rctx, u0Obj, []patch.Op{
								{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(controller.EnvelopeRevision(cur))},
								{Kind: patch.OpSet, Path: "status/condition/" + work.ConditionScheduled, Value: lkal.Record{Fields: []lkal.Field{
									{Key: "state", Value: lkal.Enum("true")},
									{Key: "reason", Value: lkal.String("Placed")},
								}}},
							})
							return perr
						})
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("run failed: %v", err)
		}
		sawRetry := false
		for _, w := range res.Writes {
			if w.Object == u0Obj && w.Op == "apply" && w.IsRetry && w.Err == nil {
				sawRetry = true
				if w.RetryAfterConflict != clustersim.ConflictRealCAS {
					t.Fatalf("RetryAfterConflict = %v, want real_cas", w.RetryAfterConflict)
				}
				if w.RetryUsedFreshNonTarget {
					t.Fatal("expected RetryUsedFreshNonTarget = false when controller omitted non-target re-reads")
				}
			}
		}
		if !sawRetry {
			t.Fatalf("expected successful retry observation, writes=%+v", res.Writes)
		}
	})
}

func TestCtrlCorePreSendPartitionOnWriteRequeuesAndConverges(t *testing.T) {
	cfg := clustersim.ControllerSimConfig{
		Seed:                    81,
		Tenant:                  "alpha",
		Nodes:                   []string{"node-0"},
		JitterFree:              true,
		NodeTickMs:              -1,
		ResyncInterval:          -1,
		QuiescenceMs:            20,
		RetainWriteObservations: true,
		AdminWrites: []clustersim.AdminWrite{
			{AtMs: 1, Kind: clustersim.AdminCreateWorkload, Name: "web", Workload: work.WorkloadSpec{Replicas: 1, Template: singleContainerTpl("img:v1")}},
		},
		LifecycleEvents: []clustersim.ControllerLifecycleEvent{
			// t=1 create web, t=2 sync+notify, t=3 Get(web), t=4 List(unit), t=5 Get(web-0), t=6 Apply(web-0).
			{AtMs: 6, Controller: clustersim.ControllerWorkload, Kind: clustersim.LifecyclePartitionStart},
			{AtMs: 10, Controller: clustersim.ControllerWorkload, Kind: clustersim.LifecyclePartitionEnd},
		},
	}
	ev, err := clustersim.RunEvaluatedControllerSim(cfg, clustersim.EvalOptions{
		Scenario: "mid-reconcile-write-partition",
	})
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if ev.Outcome != clustersim.OutcomeConverged || ev.Err != nil {
		t.Fatalf("expected OutcomeConverged after mid-reconcile write partition, got outcome=%s err=%v steps=%+v", ev.Outcome, ev.Err, ev.Sim.Steps)
	}
	sawPartitionWriteErr := false
	for _, w := range ev.Sim.Writes {
		if w.Controller == clustersim.ControllerWorkload && w.Err != nil && errors.Is(w.Err, resource.ErrReadFailed) {
			sawPartitionWriteErr = true
			break
		}
	}
	if !sawPartitionWriteErr {
		t.Fatalf("expected workload write error wrapping resource.ErrReadFailed, writes=%+v", ev.Sim.Writes)
	}
	if !ev.RunCoverage.HasRequeue || !ev.RunCoverage.HasRequeueRecovered || ev.RunCoverage.Requeues.OtherRead == 0 {
		t.Fatalf("expected requeue+recovery with OtherRead>0, got hasReq=%v hasRec=%v breakdown=%+v",
			ev.RunCoverage.HasRequeue, ev.RunCoverage.HasRequeueRecovered, ev.RunCoverage.Requeues)
	}
}

func TestCtrlCoreUnobservedPreDeliveredWakesAfterHeld(t *testing.T) {
	u2Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-2"}
	unitKK := clustersim.KindKey{Tenant: "alpha", Group: work.GroupWork, Kind: work.KindUnit}
	plan := clustersim.PerturbationPlan{
		Name:       "hold-web2-create",
		Family:     clustersim.PerturbationUnobserved,
		Controller: clustersim.ControllerPlacement,
		Kind:       unitKK,
		Object:     u2Obj,
		Trigger: clustersim.ContentMatcher{
			Object:       u2Obj,
			BeforeExists: false,
			AfterExists:  true,
		},
		Cancel: clustersim.CancelMatcher{
			Object:   u2Obj,
			OnDelete: true,
		},
	}
	res, err := clustersim.RunControllerSim(clustersim.ControllerSimConfig{
		Seed:                82,
		Tenant:              "alpha",
		Nodes:               []string{"node-0"},
		JitterFree:          true,
		NodeTickMs:          -1,
		ResyncInterval:      -1,
		QuiescenceMs:        50,
		Plan:                &plan,
		RetainUntimedEvents: true,
		Mutations:           clustersim.ControllerSimMutations{SerializeControllers: true},
		Controllers: []clustersim.ControllerSpec{
			{Name: clustersim.ControllerPlacement, Role: clustersim.RolePlacement, Tenant: "alpha"},
		},
		AdminWrites: []clustersim.AdminWrite{
			// Both land at t=1 so sync+notify at t=2 delivers web-1 (pre-N) and holds web-2 (trigger N) in one batch.
			{AtMs: 1, Kind: clustersim.AdminApplyUnit, Name: "web-1", Unit: singleContainerUnitSpec(nil, "img:v1", nil)},
			{AtMs: 1, Kind: clustersim.AdminApplyUnit, Name: "web-2", Unit: singleContainerUnitSpec(nil, "img:v1", nil)},
			{AtMs: 20, Kind: clustersim.AdminDeleteUnit, Name: "web-2"},
		},
	})
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if !res.Perturbation.Triggered {
		t.Fatalf("expected unobserved plan to trigger: %+v", res.Perturbation)
	}
	heldIdx := -1
	web1ReadIdx := -1
	for i, ue := range res.UntimedEvents {
		if ue.Controller == clustersim.ControllerPlacement && ue.EventKind == "sync+notify" && ue.Outcome == "held" && heldIdx < 0 {
			heldIdx = i
		}
		if ue.Controller == clustersim.ControllerPlacement && ue.EventKind == "read:get" && strings.HasSuffix(ue.Target, "/web-1") && web1ReadIdx < 0 {
			web1ReadIdx = i
		}
	}
	if heldIdx < 0 || web1ReadIdx < 0 || heldIdx > web1ReadIdx {
		t.Fatalf("expected sync+notify held (idx=%d) strictly before pre-delivered web-1 read:get (idx=%d)", heldIdx, web1ReadIdx)
	}
}
