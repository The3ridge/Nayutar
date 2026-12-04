package clustersim_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/work"
)

type gapHookBackend struct {
	controller.Backend
	beforeApply  func(ctx context.Context, decl lkal.Record)
	beforePrune  func(ctx context.Context, decl lkal.Record)
	beforeDelete func(ctx context.Context, obj keyspace.Object, rev int64)
}

func (b *gapHookBackend) Apply(ctx context.Context, t string, p refs.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	if b.beforeApply != nil {
		b.beforeApply(ctx, decl)
	}
	return b.Backend.Apply(ctx, t, p, decl, opts)
}

func (b *gapHookBackend) Prune(ctx context.Context, t string, p refs.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	if b.beforePrune != nil {
		b.beforePrune(ctx, decl)
	}
	return b.Backend.Prune(ctx, t, p, decl, opts)
}

func (b *gapHookBackend) Delete(ctx context.Context, t string, obj keyspace.Object, rev int64) error {
	if b.beforeDelete != nil {
		b.beforeDelete(ctx, obj, rev)
	}
	return b.Backend.Delete(ctx, t, obj, rev)
}

type gapPausableSource struct {
	watchcache.Source
	gate chan struct{}
}

type gapPausableStream struct {
	store.WatchStream
	ctx context.Context
	out chan store.Event
}

func (s *gapPausableStream) Events() <-chan store.Event { return s.out }

func (s *gapPausableStream) Err() error {
	if err := s.WatchStream.Err(); err != nil {
		return err
	}
	return s.ctx.Err()
}

func (s *gapPausableSource) Watch(ctx context.Context, prefix string, fromRev store.Rev) (store.WatchStream, error) {
	inner, err := s.Source.Watch(ctx, prefix, fromRev)
	if err != nil {
		return nil, err
	}
	ps := &gapPausableStream{WatchStream: inner, ctx: ctx, out: make(chan store.Event)}
	go func() {
		defer close(ps.out)
		for {
			select {
			case ev, ok := <-inner.Events():
				if !ok {
					return
				}
				if s.gate != nil {
					select {
					case <-s.gate:
					case <-ctx.Done():
						return
					}
				}
				select {
				case ps.out <- ev:
				case <-ctx.Done():
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	return ps, nil
}

func setupGapEnv(t *testing.T, clk *sim.FakeClock) (context.Context, tenant.Store, *resource.Objects, *controller.ObjectsBackend) {
	t.Helper()
	ctx := context.Background()
	root := memstore.New()
	tReg := tenant.NewRegistry(root)
	if err := tReg.Register(ctx, "alpha"); err != nil {
		t.Fatalf("register tenant: %v", err)
	}
	view, err := tReg.View(ctx, "alpha")
	if err != nil {
		t.Fatalf("tenant view: %v", err)
	}
	objs := resource.NewObjects(view, resource.Config{
		Now:           clk.Now,
		Rand:          sim.RandReader(sim.NewDetRand(101)),
		Tenant:        "alpha",
		Schemas:       work.Schemas(),
		Authorizer:    ctrlAllowAllRefs{},
		ScopeResolver: ctrlScopeResolver,
	})
	nReg := liveness.NewRegistryWithClock(root, clk)
	base := controller.NewObjectsBackend(map[string]controller.TenantObjects{
		"alpha": {Objects: objs, Store: view},
	}, nReg)
	return ctx, view, objs, base
}

func createWorkloadAndUnit(t *testing.T, ctx context.Context, objs *resource.Objects, wlSpec work.WorkloadSpec, unitName string, unitTemplate work.ContainerTemplate) (lkal.Record, lkal.Record) {
	t.Helper()
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
	wlSpecRec, err := work.EncodeWorkloadSpec(wlSpec)
	if err != nil {
		t.Fatalf("encode workload spec: %v", err)
	}
	wlDoc, err := objs.Create(ctx, ctrlAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpecRec))
	if err != nil {
		t.Fatalf("create workload: %v", err)
	}
	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: unitName}
	uSpecRec, err := work.EncodeUnitSpec(work.UnitSpec{
		Owner:    lkal.Ref{work.QualifiedWorkload, "web"},
		Template: unitTemplate,
	})
	if err != nil {
		t.Fatalf("encode unit spec: %v", err)
	}
	res, err := objs.Apply(ctx, ctrlWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpecRec), resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("create unit %s: %v", unitName, err)
	}
	return wlDoc, res.Object
}

// TestKnownGapApplyAfterDeleteReturnsForbidden pins a known product gap:
// when RoC re-reads an existing object at revision R and sends Apply carrying
// meta/revision = R after a concurrent actor deletes the object, Objects.Apply
// dispatches to applyCreate/envelope.Create and fails closed with ErrForbidden
// instead of reporting a CAS conflict or NotFound, and Controller.runWorker does
// not timer-requeue the key. When the product is fixed, this pin will fail;
// remove this test and the applyAfterDeleteForbidden tolerance in the sweep.
func TestKnownGapApplyAfterDeleteReturnsForbidden(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := sim.NewFakeClock(sim.DefaultEpoch)
		ctx, _, objs, base := setupGapEnv(t, clk)

		v1 := work.ContainerTemplate{Image: "ghcr.io/example/web:v1"}
		v2 := work.ContainerTemplate{Image: "ghcr.io/example/web:v2"}
		v3 := work.ContainerTemplate{Image: "ghcr.io/example/web:v3"}
		_, initialDoc := createWorkloadAndUnit(t, ctx, objs, work.WorkloadSpec{Replicas: 2, Template: v1}, "web-1", v1)
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-1"}

		// Advance web-1 so initialDoc carries a stale revision, forcing RoC to hit a real CAS conflict and re-read.
		v2Spec, err := work.EncodeUnitSpec(work.UnitSpec{
			Owner:    lkal.Ref{work.QualifiedWorkload, "web"},
			Template: v2,
		})
		if err != nil {
			t.Fatalf("encode v2 spec: %v", err)
		}
		bumped, err := objs.Apply(ctx, ctrlWorkload, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(initialDoc), v2Spec), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("bump unit to v2: %v", err)
		}
		bumpedRev := controller.EnvelopeRevision(bumped.Object)

		v3Spec, err := work.EncodeUnitSpec(work.UnitSpec{
			Owner:    lkal.Ref{work.QualifiedWorkload, "web"},
			Template: v3,
		})
		if err != nil {
			t.Fatalf("encode v3 spec: %v", err)
		}

		applyCalls := 0
		deletedBetweenReReadAndApply := false
		hb := &gapHookBackend{
			Backend: base,
			beforeApply: func(ctx context.Context, decl lkal.Record) {
				applyCalls++
				if applyCalls == 2 && controller.EnvelopeRevision(decl) == bumpedRev {
					if derr := objs.Delete(ctx, uObj, bumpedRev); derr != nil {
						t.Errorf("concurrent delete before retry apply: %v", derr)
						return
					}
					deletedBetweenReReadAndApply = true
				}
			},
		}

		client, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:       controller.WorkloadControllerScope("alpha"),
			Principal:   ctrlWorkload,
			Backend:     hb,
			Clock:       clk,
			Rand:        sim.NewDetRand(202),
			BaseBackoff: time.Millisecond,
			MaxBackoff:  2 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}

		// Run CheckThenApply in a goroutine so FakeClock can advance past the single CAS backoff.
		type outcome struct {
			res controller.ApplyOutcome
			err error
		}
		done := make(chan outcome, 1)
		go func() {
			res, aerr := client.CheckThenApply(ctx, "alpha", uObj, &initialDoc, func(_ *lkal.Record) (lkal.Record, bool, error) {
				return v3Spec, true, nil
			})
			done <- outcome{res: res, err: aerr}
		}()
		synctest.Wait()
		clk.Advance(10 * time.Millisecond)
		synctest.Wait()
		got := <-done

		if !deletedBetweenReReadAndApply {
			t.Fatal("test setup did not delete web-1 between RoC re-read and Apply")
		}
		if got.res.Attempts != 2 {
			t.Fatalf("expected 2 attempts (1 CAS conflict + 1 fail-closed Apply after delete), got %d (err=%v)", got.res.Attempts, got.err)
		}
		var envErr *envelope.Error
		if !errors.As(got.err, &envErr) || envErr.Kind != envelope.ErrForbidden || envErr.Path != resource.RevisionPath {
			t.Fatalf("known gap pin no longer holds (if product was fixed, remove this pin and sweep tolerance): got err=%v", got.err)
		}
		if disp := controller.ClassifyWriteError(got.err); disp != controller.DispositionFailClosed {
			t.Fatalf("ClassifyWriteError(%v) = %v, want DispositionFailClosed", got.err, disp)
		}

		var (
			reconcileCalls atomic.Int64
			errCount       atomic.Int64
			lastErr        error
		)
		ctrl, err := controller.NewController(controller.RunnerConfig{
			Client:       client,
			Clock:        clk,
			RequeueDelay: 20 * time.Millisecond,
			Reconcile: func(_ context.Context, _ string) error {
				if reconcileCalls.Add(1) == 1 {
					return got.err
				}
				return nil
			},
			OnError: func(_ string, rerr error) {
				lastErr = rerr
				errCount.Add(1)
			},
		})
		if err != nil {
			t.Fatalf("NewController: %v", err)
		}
		runCtx, cancel := context.WithCancel(ctx)
		runDone := make(chan struct{})
		go func() {
			defer close(runDone)
			_ = ctrl.Run(runCtx)
		}()
		synctest.Wait()

		ctrl.Enqueue("web")
		synctest.Wait()
		if reconcileCalls.Load() != 1 || errCount.Load() != 1 || !errors.Is(lastErr, got.err) {
			t.Fatalf("unexpected initial runWorker state: calls=%d errs=%d lastErr=%v", reconcileCalls.Load(), errCount.Load(), lastErr)
		}

		clk.Advance(200 * time.Millisecond)
		synctest.Wait()
		if reconcileCalls.Load() != 1 {
			t.Fatalf("known gap pin no longer holds: Controller timer-requeued ErrForbidden (calls=%d)", reconcileCalls.Load())
		}

		ctrl.Enqueue("web")
		synctest.Wait()
		if reconcileCalls.Load() != 2 {
			t.Fatalf("expected manual/watch enqueue to trigger recovery reconcile, calls=%d", reconcileCalls.Load())
		}
		cancel()
		synctest.Wait()
		<-runDone
	})
}

// TestKnownGapPruneNotFoundFailsClosedWithoutTimerRequeue pins the asymmetry between
// CheckThenDelete (swallows write-time ErrNotFound) and CheckThenPrune (returns
// write-time ErrNotFound as a fail-closed error with no timer requeue in Controller.runWorker,
// so recovery depends on a later watch event).
func TestKnownGapPruneNotFoundFailsClosedWithoutTimerRequeue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := sim.NewFakeClock(sim.DefaultEpoch)
		ctx, view, objs, base := setupGapEnv(t, clk)

		v1 := work.ContainerTemplate{
			Image: "ghcr.io/example/web:v1",
			Env:   map[string]string{"MODE": "init", "TMP": "1"},
		}
		v2 := work.ContainerTemplate{
			Image: "ghcr.io/example/web:v2",
			Env:   map[string]string{"MODE": "wave1"},
		}
		wlDoc, u0Doc := createWorkloadAndUnit(t, ctx, objs, work.WorkloadSpec{Replicas: 1, Template: v1}, "web-0", v1)
		u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
		u1Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-1"}

		// Create surplus web-1 to contrast CheckThenDelete swallowing write-time ErrNotFound.
		u1SpecRec, err := work.EncodeUnitSpec(work.UnitSpec{
			Owner:    lkal.Ref{work.QualifiedWorkload, "web"},
			Template: v1,
		})
		if err != nil {
			t.Fatalf("encode web-1 spec: %v", err)
		}
		u1Res, err := objs.Apply(ctx, ctrlWorkload, controller.BuildSpecEnvelope(u1Obj, 0, u1SpecRec), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("create web-1: %v", err)
		}
		u1Doc := u1Res.Object

		deleteRaced := false
		hbDel := &gapHookBackend{
			Backend: base,
			beforeDelete: func(ctx context.Context, obj keyspace.Object, rev int64) {
				if obj == u1Obj && !deleteRaced {
					deleteRaced = true
					if derr := objs.Delete(ctx, obj, rev); derr != nil {
						t.Errorf("concurrent delete web-1: %v", derr)
					}
				}
			},
		}
		delClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.WorkloadControllerScope("alpha"),
			Principal: ctrlWorkload,
			Backend:   hbDel,
			Clock:     clk,
			Rand:      sim.NewDetRand(301),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(del): %v", err)
		}
		deleted, derr := delClient.CheckThenDelete(ctx, "alpha", u1Obj, &u1Doc, func(lkal.Record) (bool, error) {
			return true, nil
		})
		if !deleteRaced {
			t.Fatal("delete race did not fire")
		}
		if deleted || derr != nil {
			t.Fatalf("CheckThenDelete on racing NotFound = (%v, %v), want (false, nil)", deleted, derr)
		}

		// Update workload web to v2 (retiring env key TMP) so ExecuteWorkloadReconcile emits Prune for web-0.
		v2WlSpec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: v2})
		if err != nil {
			t.Fatalf("encode v2 workload: %v", err)
		}
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		if _, err := objs.Update(ctx, ctrlAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(wlDoc), v2WlSpec)); err != nil {
			t.Fatalf("update workload to v2: %v", err)
		}

		// Pause the unit watch stream while the racing delete occurs so we can verify
		// Controller.runWorker does not timer-requeue and that recovery waits for the watch event.
		unitPrefix, err := keyspace.ObjectPrefix(work.GroupWork, work.KindUnit)
		if err != nil {
			t.Fatalf("unit prefix: %v", err)
		}
		gate := make(chan struct{})
		pausable := &gapPausableSource{Source: view, gate: gate}
		unitCache, err := watchcache.New(pausable, unitPrefix, watchcache.Config{
			Clock:            clk,
			ProgressInterval: time.Hour,
			BookmarkInterval: time.Hour,
		})
		if err != nil {
			t.Fatalf("watchcache.New: %v", err)
		}
		defer unitCache.Close()
		synctest.Wait()

		pruneCalls := 0
		pruneRaced := false
		hbPrune := &gapHookBackend{
			Backend: base,
			beforePrune: func(ctx context.Context, decl lkal.Record) {
				pruneCalls++
				if !pruneRaced {
					pruneRaced = true
					if delErr := objs.Delete(ctx, u0Obj, controller.EnvelopeRevision(u0Doc)); delErr != nil {
						t.Errorf("concurrent delete web-0 before prune: %v", delErr)
					}
				}
			},
		}
		pruneClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.WorkloadControllerScope("alpha"),
			Principal: ctrlWorkload,
			Backend:   hbPrune,
			Clock:     clk,
			Rand:      sim.NewDetRand(302),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(prune): %v", err)
		}

		var (
			reconcileCalls atomic.Int64
			lastErr        error
		)
		ctrl, err := controller.NewController(controller.RunnerConfig{
			Client:       pruneClient,
			Clock:        clk,
			RequeueDelay: 20 * time.Millisecond,
			Watches: []controller.WatchSource{
				{
					Tenant: "alpha",
					Group:  work.GroupWork,
					Kind:   work.KindUnit,
					Cache:  unitCache,
					KeyFunc: func(ev watchcache.Event) (string, bool) {
						parsed, perr := keyspace.ParseRel("alpha", ev.Key)
						if perr != nil {
							return "", false
						}
						if idx := strings.LastIndex(parsed.Object.Name, "-"); idx > 0 {
							return parsed.Object.Name[:idx], true
						}
						return "", false
					},
				},
			},
			Reconcile: func(rctx context.Context, key string) error {
				reconcileCalls.Add(1)
				return controller.ExecuteWorkloadReconcile(rctx, pruneClient, "alpha", key)
			},
			OnError: func(_ string, rerr error) {
				lastErr = rerr
			},
		})
		if err != nil {
			t.Fatalf("NewController: %v", err)
		}
		runCtx, cancel := context.WithCancel(ctx)
		runDone := make(chan struct{})
		go func() {
			defer close(runDone)
			_ = ctrl.Run(runCtx)
		}()
		synctest.Wait()

		if !pruneRaced {
			ctrl.Enqueue("web")
			synctest.Wait()
		}
		if !pruneRaced {
			t.Fatal("prune race did not fire")
		}
		if pruneCalls != 1 {
			t.Fatalf("expected 1 prune write attempt (0 RoC retries), got %d", pruneCalls)
		}
		if !errors.Is(lastErr, resource.ErrNotFound) {
			t.Fatalf("known gap pin no longer holds (if CheckThenPrune was changed to handle NotFound, remove this pin): lastErr=%v", lastErr)
		}
		if disp := controller.ClassifyWriteError(lastErr); disp != controller.DispositionFailClosed {
			t.Fatalf("ClassifyWriteError(%v) = %v, want DispositionFailClosed", lastErr, disp)
		}

		callsBeforeAdvance := reconcileCalls.Load()
		clk.Advance(200 * time.Millisecond)
		synctest.Wait()
		if reconcileCalls.Load() != callsBeforeAdvance {
			t.Fatalf("known gap pin no longer holds: Controller timer-requeued CheckThenPrune NotFound (before=%d after=%d)",
				callsBeforeAdvance, reconcileCalls.Load())
		}
		if _, gerr := objs.Get(ctx, u0Obj); !errors.Is(gerr, resource.ErrNotFound) {
			t.Fatalf("expected web-0 to remain missing before watch event arrives, got err=%v", gerr)
		}

		close(gate)
		synctest.Wait()
		if reconcileCalls.Load() <= callsBeforeAdvance {
			t.Fatalf("expected watch delete event to trigger recovery reconcile (before=%d after=%d)",
				callsBeforeAdvance, reconcileCalls.Load())
		}
		recreated, gerr := objs.Get(ctx, u0Obj)
		if gerr != nil {
			t.Fatalf("expected web-0 to be recreated after watch event arrived: %v", gerr)
		}
		u0Item, derr := controller.DecodeUnitItem(recreated)
		if derr != nil {
			t.Fatalf("decode recreated web-0: %v", derr)
		}
		if !controller.TemplateEquivalent(v2, u0Item.Spec.Template) {
			t.Fatalf("recreated web-0 template = %+v, want %+v", u0Item.Spec.Template, v2)
		}

		cancel()
		synctest.Wait()
		<-runDone
	})
}
