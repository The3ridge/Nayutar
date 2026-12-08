//go:build etcd

package controller_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	clientv3 "go.etcd.io/etcd/client/v3"

	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/nodehealth"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/etcdstore"
	"github.com/Kaikei-e/Nayutar/core/store/etcdstore/etcdtest"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/storetest"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/work"
)

var (
	etcdClient *clientv3.Client
	etcdScopes atomic.Int64
)

func TestMain(m *testing.M) {
	os.Exit(runEtcdControllerTests(m))
}

func runEtcdControllerTests(m *testing.M) int {
	cluster, err := etcdtest.Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer cluster.Stop()
	etcdClient, err = cluster.Client()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = etcdClient.Close() }()
	return m.Run()
}

func isolatedEtcdRoot(t *testing.T) store.Store {
	t.Helper()
	inner := etcdstore.New(etcdClient)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, base, err := inner.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/nayutar-ctrl-test/bump"}})
	if err != nil {
		t.Fatalf("bump revision: %v", err)
	}
	return storetest.Scope(inner, fmt.Sprintf("/nayutar-ctrl-test/%d/", etcdScopes.Add(1)), base-1)
}

type etcdCtrlEnv struct {
	root    store.Store
	view    tenant.Store
	objects *resource.Objects
	nodes   *liveness.Registry
	health  *nodehealth.Registry
	backend *controller.ObjectsBackend
	clock   *sim.FakeClock
	rand    sim.Rand
}

func newEtcdCtrlEnv(t *testing.T, seed uint64) *etcdCtrlEnv {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	root := isolatedEtcdRoot(t)
	tReg := tenant.NewRegistry(root)
	if err := tReg.Register(ctx, "acme"); err != nil {
		t.Fatalf("register acme: %v", err)
	}
	view, err := tReg.View(ctx, "acme")
	if err != nil {
		t.Fatalf("view acme: %v", err)
	}
	clk := sim.NewFakeClock(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	rnd := sim.NewDetRand(seed)
	objs := resource.NewObjects(view, resource.Config{
		Now:           clk.Now,
		Rand:          sim.RandReader(rnd),
		Tenant:        "acme",
		Schemas:       work.Schemas(),
		Authorizer:    allowAllRefs{},
		ScopeResolver: testScopeResolver,
	})
	nReg := liveness.NewRegistryWithClock(root, clk)
	hReg := nodehealth.NewRegistryWithClock(root, clk)
	backend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
		"acme": {Objects: objs, Store: view},
	}, nReg, hReg)
	return &etcdCtrlEnv{
		root:    root,
		view:    view,
		objects: objs,
		nodes:   nReg,
		health:  hReg,
		backend: backend,
		clock:   clk,
		rand:    rnd,
	}
}

func TestEtcdControllerRoC(t *testing.T) {
	t.Run("TwoLayerConvergenceAndCASConflictRetries", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		env := newEtcdCtrlEnv(t, 901)

		for i, name := range []string{"node-a", "node-b"} {
			rec, err := env.nodes.Register(ctx, name, []string{"rack-1"}, int64(100+i))
			if err != nil {
				t.Fatalf("register %s: %v", name, err)
			}
			if out, err := env.nodes.SetReady(ctx, rec, int64(200+i)); err != nil || out != liveness.Committed {
				t.Fatalf("SetReady(%s): (%v, %v)", name, out, err)
			}
		}

		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		initSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 2,
			Template: work.UnitTemplate{
				Containers: map[string]work.ContainerSpec{
					"main": {Order: 10, Image: "app:v1", Env: map[string]string{"KEEP": "1", "OLD": "1"}},
				},
			},
		})
		wlDoc, err := env.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, initSpec))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}

		instantClk := &instantSimClock{now: env.clock.Now()}
		wlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.WorkloadControllerScope("acme"),
			Principal: pWorkload,
			Backend:   env.backend,
			Clock:     instantClk,
			Rand:      sim.NewDetRand(902),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(wl): %v", err)
		}
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.UnitPlacementControllerScope("acme"),
			Principal: pPlacement,
			Backend:   env.backend,
			Clock:     instantClk,
			Rand:      sim.NewDetRand(903),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(pl): %v", err)
		}

		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
			t.Fatalf("initial ExecuteWorkloadReconcile: %v", err)
		}
		for _, uName := range []string{"web-0", "web-1"} {
			if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", uName); err != nil {
				t.Fatalf("initial ExecutePlacementReconcile(%s): %v", uName, err)
			}
		}

		// Force a real etcd CAS conflict via stale initial doc on CheckThenApply and CheckThenPatchStatus.
		u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
		staleU0, err := env.objects.Get(ctx, u0Obj)
		if err != nil {
			t.Fatalf("get web-0: %v", err)
		}
		if _, err := env.objects.PatchStatus(ctx, u0Obj, []patch.Op{
			{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(controller.EnvelopeRevision(staleU0))},
			{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum(work.PhaseRunning)},
		}); err != nil {
			t.Fatalf("bump web-0 status: %v", err)
		}
		v2UnitSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner: lkal.Ref{work.QualifiedWorkload, "web"},
			Containers: map[string]work.ContainerSpec{
				"main": {Order: 10, Image: "app:v2", Env: map[string]string{"KEEP": "1"}},
			},
		})
		out, err := wlClient.CheckThenApplyExact(ctx, "acme", u0Obj, &staleU0, func(lkal.Record) (lkal.Record, bool, error) {
			return v2UnitSpec, true, nil
		})
		if err != nil || !out.Applied || out.Attempts != 2 {
			t.Fatalf("CheckThenApplyExact under real etcd CAS conflict = (%+v, %v), want Applied=true Attempts=2", out, err)
		}

		// Update workload to replicas=1 v2 (triggers Delete of web-1) and reconcile.
		curWl, _ := env.objects.Get(ctx, wlObj)
		nextWlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 1,
			Template: work.UnitTemplate{
				Containers: map[string]work.ContainerSpec{
					"main": {Order: 10, Image: "app:v2", Env: map[string]string{"KEEP": "1"}},
				},
			},
		})
		if _, err := env.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(curWl), nextWlSpec)); err != nil {
			t.Fatalf("update workload (rev %d): %v", controller.EnvelopeRevision(wlDoc), err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
			t.Fatalf("scale-down ExecuteWorkloadReconcile: %v", err)
		}
		if _, err := env.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-1"}); !errors.Is(err, resource.ErrNotFound) {
			t.Fatalf("expected web-1 deleted on etcd, got err=%v", err)
		}
	})

	t.Run("CreateOnlyRaceAndVersionedApplyAfterDeleteOnEtcd", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		env := newEtcdCtrlEnv(t, 911)
		if _, err := env.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil)); err != nil {
			t.Fatalf("create w: %v", err)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		peerSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			Containers: singleContainer("peer:v1"),
		})
		mySpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			Containers: singleContainer("mine:v2"),
		})

		// CreateOnly race with same principal on real etcd.
		var sawCAS bool
		fb := &faultBackend{Backend: env.backend}
		fb.onApply = func(call int, callCtx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
			if call == 1 {
				if !opts.CreateOnly {
					t.Errorf("expected CreateOnly=true on absent target")
				}
				if _, err := env.objects.Apply(callCtx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, peerSpec), resource.ApplyOptions{}); err != nil {
					return resource.ApplyResult{}, err
				}
			}
			res, err := env.backend.Apply(callCtx, tn, p, decl, opts)
			if call == 1 && resource.IsTransientCASConflict(err) {
				sawCAS = true
			}
			return res, err
		}
		cl, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb,
			Clock: &instantSimClock{now: env.clock.Now()}, Rand: sim.NewDetRand(912),
		})
		out, err := cl.CheckThenApply(ctx, "acme", uObj, nil, func(latest *lkal.Record) (lkal.Record, bool, error) {
			if latest != nil {
				return lkal.Record{}, false, nil
			}
			return mySpec, true, nil
		})
		if err != nil || out.Applied || !sawCAS {
			t.Fatalf("etcd CreateOnly race: applied=%v sawCAS=%v err=%v", out.Applied, sawCAS, err)
		}

		// Versioned Apply after concurrent Delete on real etcd returns casConflict and recreates cleanly.
		curDoc, err := env.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get w-0: %v", err)
		}
		if err := env.objects.Delete(ctx, uObj, controller.EnvelopeRevision(curDoc)); err != nil {
			t.Fatalf("delete w-0: %v", err)
		}
		recreateOut, err := cl.CheckThenApply(ctx, "acme", uObj, &curDoc, func(*lkal.Record) (lkal.Record, bool, error) {
			return mySpec, true, nil
		})
		if err != nil || !recreateOut.Applied || recreateOut.Attempts != 2 {
			t.Fatalf("versioned Apply after Delete on etcd = (%+v, %v), want Applied=true Attempts=2", recreateOut, err)
		}
	})

	t.Run("K502AfterEtcdCommitReReadIdempotencyAndK201ZeroRetries", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		env := newEtcdCtrlEnv(t, 921)
		if _, err := env.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 2, "v2", nil)); err != nil {
			t.Fatalf("create w: %v", err)
		}
		u0 := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		v1Spec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			Containers: singleContainer("v1"),
		})
		v2Spec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			Containers: singleContainer("v2"),
		})
		if _, err := env.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(u0, 0, v1Spec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed w-0: %v", err)
		}

		// Wrap etcd tenant store so Txn #1 commits to real etcd and then returns DeadlineExceeded -> real Objects returns K502!
		var txnCalls atomic.Int64
		wrapped := &hookTxnStore{
			Store: env.view,
			onTxn: func(callCtx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
				if txnCalls.Add(1) == 1 {
					if _, _, err := env.view.Txn(callCtx, cmps, ops); err != nil {
						return false, 0, err
					}
					return false, 0, context.DeadlineExceeded
				}
				return env.view.Txn(callCtx, cmps, ops)
			},
		}
		k502Objs := resource.NewObjects(wrapped, resource.Config{
			Now:           env.clock.Now,
			Rand:          sim.RandReader(sim.NewDetRand(922)),
			Tenant:        "acme",
			Schemas:       work.Schemas(),
			Authorizer:    allowAllRefs{},
			ScopeResolver: testScopeResolver,
		})
		k502Backend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
			"acme": {Objects: k502Objs, Store: wrapped},
		}, env.nodes, env.health)
		cl, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: k502Backend,
			Clock: &instantSimClock{now: env.clock.Now()}, Rand: sim.NewDetRand(923),
		})
		out, err := cl.CheckThenApply(ctx, "acme", u0, nil, func(latest *lkal.Record) (lkal.Record, bool, error) {
			if latest != nil {
				u, derr := controller.DecodeUnitItem(*latest)
				if derr != nil {
					return lkal.Record{}, false, derr
				}
				if u.Spec.Containers["main"].Image == "v2" {
					return lkal.Record{}, false, nil
				}
			}
			return v2Spec, true, nil
		})
		if err != nil || out.Applied || txnCalls.Load() != 1 {
			t.Fatalf("etcd K502 after commit = (applied=%v txnCalls=%d err=%v), want false/1/nil", out.Applied, txnCalls.Load(), err)
		}

		// Real K201 on etcd: 0 retries.
		u1 := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-1"}
		if _, err := env.objects.Apply(ctx, pRogue, controller.BuildSpecEnvelope(u1, 0, v1Spec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("rogue seed w-1: %v", err)
		}
		fb := &faultBackend{Backend: env.backend}
		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb,
			Clock: &instantSimClock{now: env.clock.Now()}, Rand: sim.NewDetRand(924),
		})
		kOut, kErr := wlClient.CheckThenApply(ctx, "acme", u1, nil, func(*lkal.Record) (lkal.Record, bool, error) {
			return v2Spec, true, nil
		})
		if !errors.Is(kErr, ownership.ErrOwnershipConflict) || kOut.Attempts != 1 || fb.applyCalls != 1 {
			t.Fatalf("etcd K201 = (attempts=%d calls=%d err=%v), want 1/1/K201", kOut.Attempts, fb.applyCalls, kErr)
		}
	})
}
