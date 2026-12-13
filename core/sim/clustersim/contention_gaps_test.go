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
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/nodehealth"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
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
	beforeApply      func(ctx context.Context, decl lkal.Record)
	afterApply       func(decl lkal.Record, opts resource.ApplyOptions, err error)
	beforePrune      func(ctx context.Context, decl lkal.Record)
	afterPrune       func(decl lkal.Record, err error)
	beforeApplyExact func(ctx context.Context, decl lkal.Record)
	afterApplyExact  func(decl lkal.Record, err error)
	beforeDelete     func(ctx context.Context, obj keyspace.Object, rev int64)
}

func (b *gapHookBackend) Apply(ctx context.Context, t string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	if b.beforeApply != nil {
		b.beforeApply(ctx, decl)
	}
	res, err := b.Backend.Apply(ctx, t, p, decl, opts)
	if b.afterApply != nil {
		b.afterApply(decl, opts, err)
	}
	return res, err
}

func (b *gapHookBackend) Prune(ctx context.Context, t string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	if b.beforePrune != nil {
		b.beforePrune(ctx, decl)
	}
	res, err := b.Backend.Prune(ctx, t, p, decl, opts)
	if b.afterPrune != nil {
		b.afterPrune(decl, err)
	}
	return res, err
}

func (b *gapHookBackend) ApplyExact(ctx context.Context, t string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	if b.beforeApplyExact != nil {
		b.beforeApplyExact(ctx, decl)
	}
	res, err := b.Backend.ApplyExact(ctx, t, p, decl, opts)
	if b.afterApplyExact != nil {
		b.afterApplyExact(decl, err)
	}
	return res, err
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
	}, nReg, nodehealth.NewRegistryWithClock(root, clk))
	return ctx, view, objs, base
}

func createWorkloadAndUnit(t *testing.T, ctx context.Context, objs *resource.Objects, wlSpec work.WorkloadSpec, unitName string, unitTemplate work.UnitTemplate) (lkal.Record, lkal.Record) {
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
	uSpec := work.UnitSpecFromTemplate(
		lkal.Ref{work.QualifiedWorkload, "web"},
		unitTemplate,
		nil,
		nil,
	)
	uSpec.OwnerUID = controller.EnvelopeUID(wlDoc)
	uSpecRec, err := work.EncodeUnitSpec(uSpec)
	if err != nil {
		t.Fatalf("encode unit spec: %v", err)
	}
	res, err := objs.Apply(ctx, ctrlWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpecRec), resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("create unit %s: %v", unitName, err)
	}
	return wlDoc, res.Object
}

// TestApplyAfterDeleteRetriesAsCASConflictAndConverges verifies that when RoC re-reads
// an existing object at revision R and sends Apply carrying meta/revision = R after a
// concurrent actor deletes the object, Objects.Apply returns a transient CAS conflict
// on meta/revision, so CheckThenApply retries, observes the absent target, and recreates
// the object with CreateOnly=true.
func TestApplyAfterDeleteRetriesAsCASConflictAndConverges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := sim.NewFakeClock(sim.DefaultEpoch)
		ctx, _, objs, base := setupGapEnv(t, clk)

		v1 := singleContainerTpl("ghcr.io/example/web:v1")
		v2 := singleContainerTpl("ghcr.io/example/web:v2")
		v3 := singleContainerTpl("ghcr.io/example/web:v3")
		wlDoc, initialDoc := createWorkloadAndUnit(t, ctx, objs, work.WorkloadSpec{Replicas: 2, Template: v1}, "web-1", v1)
		wlUID := controller.EnvelopeUID(wlDoc)
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-1"}

		// Advance web-1 so initialDoc carries a stale revision, forcing RoC to hit a real CAS conflict and re-read.
		v2Unit := work.UnitSpecFromTemplate(
			lkal.Ref{work.QualifiedWorkload, "web"},
			v2,
			nil,
			nil,
		)
		v2Unit.OwnerUID = wlUID
		v2Spec, err := work.EncodeUnitSpec(v2Unit)
		if err != nil {
			t.Fatalf("encode v2 spec: %v", err)
		}
		bumped, err := objs.Apply(ctx, ctrlWorkload, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(initialDoc), v2Spec), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("bump unit to v2: %v", err)
		}
		bumpedRev := controller.EnvelopeRevision(bumped.Object)

		v3Unit := work.UnitSpecFromTemplate(
			lkal.Ref{work.QualifiedWorkload, "web"},
			v3,
			nil,
			nil,
		)
		v3Unit.OwnerUID = wlUID
		v3Spec, err := work.EncodeUnitSpec(v3Unit)
		if err != nil {
			t.Fatalf("encode v3 spec: %v", err)
		}

		applyCalls := 0
		deletedBetweenReReadAndApply := false
		var call2Err error
		var call3CreateOnly bool
		var call3Rev int64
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
			afterApply: func(decl lkal.Record, opts resource.ApplyOptions, aerr error) {
				if applyCalls == 2 {
					call2Err = aerr
				}
				if applyCalls == 3 {
					call3CreateOnly = opts.CreateOnly
					call3Rev = controller.EnvelopeRevision(decl)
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
		for range 5 {
			synctest.Wait()
			select {
			case got := <-done:
				if !deletedBetweenReReadAndApply {
					t.Fatal("test setup did not delete web-1 between RoC re-read and Apply")
				}
				var envErr *envelope.Error
				if !errors.As(call2Err, &envErr) || envErr.Kind != envelope.ErrConflict || envErr.Path != resource.RevisionPath {
					t.Fatalf("versioned Apply after delete returned %v, want CAS conflict on meta/revision", call2Err)
				}
				if got.err != nil || !got.res.Applied || got.res.Attempts != 3 {
					t.Fatalf("CheckThenApply = (applied=%v attempts=%d err=%v), want applied=true attempts=3 err=nil",
						got.res.Applied, got.res.Attempts, got.err)
				}
				if !call3CreateOnly || call3Rev != 0 {
					t.Fatalf("attempt 3 after absent re-read: createOnly=%v rev=%d, want true and 0", call3CreateOnly, call3Rev)
				}
				uItem, derr := controller.DecodeUnitItem(got.res.Object)
				if derr != nil {
					t.Fatalf("decode converged unit: %v", derr)
				}
				if !controller.TemplateEquivalent(v3, uItem.Spec.UnitTemplate()) {
					t.Fatalf("converged unit template = %+v, want %+v", uItem.Spec.UnitTemplate(), v3)
				}
				return
			default:
				clk.Advance(10 * time.Millisecond)
			}
		}
		t.Fatal("CheckThenApply did not converge")
	})
}

// TestPruneAfterDeleteRetriesAsCASConflictAndConverges verifies that versioned Prune
// against a concurrently deleted target returns a transient CAS conflict on meta/revision,
// allowing CheckThenPrune to retry, observe the absent target without fail-closed error,
// and letting the subsequent watch delete event recreate the unit cleanly.
func TestPruneAfterDeleteRetriesAsCASConflictAndConverges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := sim.NewFakeClock(sim.DefaultEpoch)
		ctx, view, objs, base := setupGapEnv(t, clk)

		v1 := work.UnitTemplate{
			Containers: map[string]work.ContainerSpec{
				"main": {
					Order: 10,
					Image: "ghcr.io/example/web:v1",
					Env:   map[string]string{"MODE": "init", "TMP": "1"},
				},
			},
		}
		v2 := work.UnitTemplate{
			Containers: map[string]work.ContainerSpec{
				"main": {
					Order: 10,
					Image: "ghcr.io/example/web:v2",
					Env:   map[string]string{"MODE": "wave1"},
				},
			},
		}
		wlDoc, u0Doc := createWorkloadAndUnit(t, ctx, objs, work.WorkloadSpec{Replicas: 1, Template: v1}, "web-0", v1)
		u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
		u1Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-1"}

		// Create surplus web-1 to confirm CheckThenDelete still treats write-time ErrNotFound as success.
		u1Spec := work.UnitSpecFromTemplate(
			lkal.Ref{work.QualifiedWorkload, "web"},
			v1,
			nil,
			nil,
		)
		u1Spec.OwnerUID = controller.EnvelopeUID(wlDoc)
		u1SpecRec, err := work.EncodeUnitSpec(u1Spec)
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

		// Pause the unit watch stream while the racing delete occurs.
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
		var pruneWriteErr error
		hbPrune := &gapHookBackend{
			Backend: base,
			beforeApplyExact: func(ctx context.Context, decl lkal.Record) {
				pruneCalls++
				if !pruneRaced {
					pruneRaced = true
					if delErr := objs.Delete(ctx, u0Obj, controller.EnvelopeRevision(u0Doc)); delErr != nil {
						t.Errorf("concurrent delete web-0 before applyExact: %v", delErr)
					}
				}
			},
			afterApplyExact: func(_ lkal.Record, perr error) {
				if pruneCalls == 1 {
					pruneWriteErr = perr
				}
			},
		}
		pruneClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:       controller.WorkloadControllerScope("alpha"),
			Principal:   ctrlWorkload,
			Backend:     hbPrune,
			Clock:       clk,
			Rand:        sim.NewDetRand(302),
			BaseBackoff: time.Millisecond,
			MaxBackoff:  2 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("NewScopedClient(prune): %v", err)
		}

		var (
			reconcileCalls atomic.Int64
			errCount       atomic.Int64
			lastErr        error
		)
		ctrl, err := controller.NewController(controller.RunnerConfig{
			Client:         pruneClient,
			Clock:          clk,
			RequeueDelay:   20 * time.Millisecond,
			ResyncInterval: -1,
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

		if !pruneRaced {
			ctrl.Enqueue("web")
			synctest.Wait()
		}
		// Advance past the single CAS backoff so CheckThenPrune re-reads and observes the absent target.
		clk.Advance(10 * time.Millisecond)
		synctest.Wait()

		if !pruneRaced {
			t.Fatal("prune race did not fire")
		}
		if pruneCalls != 1 {
			t.Fatalf("expected 1 prune write attempt (re-read sees absent target -> no-op), got %d", pruneCalls)
		}
		var envErr *envelope.Error
		if !errors.As(pruneWriteErr, &envErr) || envErr.Kind != envelope.ErrConflict || envErr.Path != resource.RevisionPath {
			t.Fatalf("versioned Prune after delete returned %v, want CAS conflict on meta/revision", pruneWriteErr)
		}
		if errCount.Load() != 0 {
			t.Fatalf("expected 0 controller errors after CAS retry observed absent target, got %d (lastErr=%v)", errCount.Load(), lastErr)
		}

		// Deliver the watch delete event so workload reconciles and recreates web-0 with v2.
		callsBeforeWatch := reconcileCalls.Load()
		close(gate)
		synctest.Wait()
		if reconcileCalls.Load() <= callsBeforeWatch {
			t.Fatalf("expected watch delete event to trigger recovery reconcile (before=%d after=%d)",
				callsBeforeWatch, reconcileCalls.Load())
		}
		recreated, gerr := objs.Get(ctx, u0Obj)
		if gerr != nil {
			t.Fatalf("expected web-0 to be recreated after watch event arrived: %v", gerr)
		}
		u0Item, derr := controller.DecodeUnitItem(recreated)
		if derr != nil {
			t.Fatalf("decode recreated web-0: %v", derr)
		}
		if !controller.TemplateEquivalent(v2, u0Item.Spec.UnitTemplate()) {
			t.Fatalf("recreated web-0 template = %+v, want %+v", u0Item.Spec.UnitTemplate(), v2)
		}

		cancel()
		synctest.Wait()
		<-runDone
	})
}
