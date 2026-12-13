//go:build etcd

package controller_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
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
			Owner:    lkal.Ref{work.QualifiedWorkload, "web"},
			OwnerUID: controller.EnvelopeUID(wlDoc),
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
		wlDoc, err := env.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		wlUID := controller.EnvelopeUID(wlDoc)
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		peerSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   wlUID,
			Containers: singleContainer("peer:v1"),
		})
		mySpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   wlUID,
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
		wlDoc, err := env.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 2, "v2", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		wlUID := controller.EnvelopeUID(wlDoc)
		u0 := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		v1Spec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   wlUID,
			Containers: singleContainer("v1"),
		})
		v2Spec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   wlUID,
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

func TestEtcdControllerNodeHealthAndCordon(t *testing.T) {
	t.Run("ScopeAndNilHealthRegistryFailClosed", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		env := newEtcdCtrlEnv(t, 931)

		plScope := controller.UnitPlacementControllerScope("acme")
		wlScope := controller.WorkloadControllerScope("acme")

		if err := controller.InScope(plScope, controller.Request{
			SysResource: controller.SysNodeHealth,
			Entrance:    controller.EntranceNone,
			Verb:        controller.VerbList,
		}); err != nil {
			t.Fatalf("placement List /sys/node-health/ = %v, want nil", err)
		}
		for _, verb := range []controller.Verb{
			controller.VerbApply,
			controller.VerbPrune,
			controller.VerbApplyExact,
			controller.VerbDelete,
			controller.VerbUpdateStatus,
			controller.VerbPatchStatus,
		} {
			if err := controller.InScope(plScope, controller.Request{
				SysResource: controller.SysNodeHealth,
				Entrance:    controller.EntranceNone,
				Verb:        verb,
			}); !errors.Is(err, controller.ErrOutOfScope) {
				t.Fatalf("placement %s /sys/node-health/ = %v, want ErrOutOfScope", verb, err)
			}
		}
		for _, verb := range []controller.Verb{controller.VerbGet, controller.VerbList, controller.VerbWatch} {
			if err := controller.InScope(wlScope, controller.Request{
				SysResource: controller.SysNodeHealth,
				Entrance:    controller.EntranceNone,
				Verb:        verb,
			}); !errors.Is(err, controller.ErrOutOfScope) {
				t.Fatalf("workload %s /sys/node-health/ = %v, want ErrOutOfScope", verb, err)
			}
		}

		spy := &nodeHealthSpyBackend{Backend: env.backend}
		wlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     wlScope,
			Principal: pWorkload,
			Backend:   spy,
			Clock:     &instantSimClock{now: env.clock.Now()},
			Rand:      sim.NewDetRand(932),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(wl): %v", err)
		}
		if _, err := wlClient.ListNodeHealth(ctx, 0); !errors.Is(err, controller.ErrOutOfScope) {
			t.Fatalf("wlClient.ListNodeHealth = %v, want ErrOutOfScope", err)
		}
		if len(spy.listHealthAtRev) != 0 {
			t.Fatalf("out-of-scope workload ListNodeHealth reached etcd backend (%d calls)", len(spy.listHealthAtRev))
		}

		rec, err := env.nodes.Register(ctx, "node-a", []string{"zone-a", "rack-0"}, 100)
		if err != nil {
			t.Fatalf("register node-a: %v", err)
		}
		if out, err := env.nodes.SetReady(ctx, rec, 200); err != nil || out != liveness.Committed {
			t.Fatalf("SetReady(node-a) = (%v, %v)", out, err)
		}
		wlDoc, err := env.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		uSpec, err := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("v1"),
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		if _, err := env.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed w-0: %v", err)
		}

		nilBackend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
			"acme": {Objects: env.objects, Store: env.view},
		}, env.nodes, nil)
		if _, err := nilBackend.ListNodeHealth(ctx, 0); err == nil || err.Error() != "controller: node health registry unavailable" {
			t.Fatalf("nilBackend.ListNodeHealth = %v, want \"controller: node health registry unavailable\"", err)
		}
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     plScope,
			Principal: pPlacement,
			Backend:   nilBackend,
			Clock:     &instantSimClock{now: env.clock.Now()},
			Rand:      sim.NewDetRand(933),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(pl): %v", err)
		}
		err = controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0")
		if err == nil || !strings.Contains(err.Error(), "controller: node health registry unavailable") {
			t.Fatalf("ExecutePlacementReconcile with nil health = %v, want unavailable error", err)
		}
		uDoc, err := env.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get w-0: %v", err)
		}
		uItem, err := controller.DecodeUnitItem(uDoc)
		if err != nil {
			t.Fatalf("DecodeUnitItem(w-0): %v", err)
		}
		if uItem.Spec.Placement != nil {
			t.Fatalf("nil health registry wrote placement %+v, want nil", uItem.Spec.Placement)
		}
	})

	t.Run("SameSnapshotCordonExclusionNoEvictionAndModRevDecoupling", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		env := newEtcdCtrlEnv(t, 941)

		topoA := []string{"zone-a", "rack-0"}
		topoB := []string{"zone-a", "rack-1", "nvlink-0"}
		recA, err := env.nodes.Register(ctx, "node-a", topoA, 100)
		if err != nil {
			t.Fatalf("register node-a: %v", err)
		}
		if out, err := env.nodes.SetReady(ctx, recA, 200); err != nil || out != liveness.Committed {
			t.Fatalf("SetReady(node-a) = (%v, %v)", out, err)
		}
		recB, err := env.nodes.Register(ctx, "node-b", topoB, 101)
		if err != nil {
			t.Fatalf("register node-b: %v", err)
		}
		if out, err := env.nodes.SetReady(ctx, recB, 201); err != nil || out != liveness.Committed {
			t.Fatalf("SetReady(node-b) = (%v, %v)", out, err)
		}

		recA, err = env.nodes.Get(ctx, "node-a")
		if err != nil {
			t.Fatalf("get node-a: %v", err)
		}
		recB, err = env.nodes.Get(ctx, "node-b")
		if err != nil {
			t.Fatalf("get node-b: %v", err)
		}
		if !slices.Equal(recA.Topology, topoA) || !slices.Equal(recB.Topology, topoB) {
			t.Fatalf("topologies after SetReady = (%v, %v), want (%v, %v)", recA.Topology, recB.Topology, topoA, topoB)
		}
		nodeAModRev := recA.ModRev
		nodeBModRev := recB.ModRev

		curA, exists, err := env.health.Get(ctx, "node-a")
		if err != nil || exists {
			t.Fatalf("initial health Get(node-a) = (%+v, %v, %v), want absent", curA, exists, err)
		}
		curB, exists, err := env.health.Get(ctx, "node-b")
		if err != nil || exists {
			t.Fatalf("initial health Get(node-b) = (%+v, %v, %v), want absent", curB, exists, err)
		}
		if !work.IsPlacementEligible(work.NodeCandidateFromRecords(recB, nil)) {
			t.Fatal("absent health record must be placement-eligible")
		}

		curA, out, err := env.health.SetCordon(ctx, curA, "maintenance", 1000)
		if err != nil || out != nodehealth.Committed {
			t.Fatalf("SetCordon(node-a) = (%v, %v)", out, err)
		}
		candA := work.NodeCandidateFromRecords(recA, &curA)
		if work.IsPlacementEligible(candA) {
			t.Fatal("cordoned node-a must not be placement-eligible")
		}
		if work.ShouldEvictPlacement("node-a", []work.NodeCandidate{candA}) {
			t.Fatal("cordoned node-a must not trigger eviction")
		}
		gotA, err := env.nodes.Get(ctx, "node-a")
		if err != nil || gotA.ModRev != nodeAModRev || !slices.Equal(gotA.Topology, topoA) {
			t.Fatalf("SetCordon mutated /sys/nodes/node-a: (%+v, %v), want ModRev=%d Topology=%v", gotA, err, nodeAModRev, topoA)
		}

		inspectStore := &cmpInspectTenantStore{Store: env.view}
		inspectObjs := resource.NewObjects(inspectStore, resource.Config{
			Now:           env.clock.Now,
			Rand:          sim.RandReader(sim.NewDetRand(942)),
			Tenant:        "acme",
			Schemas:       work.Schemas(),
			Authorizer:    allowAllRefs{},
			ScopeResolver: testScopeResolver,
		})
		inspectBackend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
			"acme": {Objects: inspectObjs, Store: inspectStore},
		}, env.nodes, env.health)
		spy := &nodeHealthSpyBackend{Backend: inspectBackend}

		wlDoc, err := inspectObjs.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		uSpec, err := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("v1"),
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		if _, err := inspectObjs.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(u0Obj, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed w-0: %v", err)
		}

		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.UnitPlacementControllerScope("acme"),
			Principal: pPlacement,
			Backend:   spy,
			Clock:     &instantSimClock{now: env.clock.Now()},
			Rand:      sim.NewDetRand(943),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(pl): %v", err)
		}
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("ExecutePlacementReconcile(w-0): %v", err)
		}
		if len(spy.listNodesRevs) != 1 || len(spy.listHealthAtRev) != 1 || spy.listNodesRevs[0] != spy.listHealthAtRev[0] || spy.listNodesRevs[0] == 0 {
			t.Fatalf("same-snapshot check failed: listNodesRevs=%v listHealthAtRev=%v", spy.listNodesRevs, spy.listHealthAtRev)
		}
		if inspectStore.sawSysHealthCmp.Load() {
			t.Fatal("placement Txn unexpectedly compared /sys/node-health/")
		}
		u0Doc, err := inspectObjs.Get(ctx, u0Obj)
		if err != nil {
			t.Fatalf("get w-0: %v", err)
		}
		u0Item, err := controller.DecodeUnitItem(u0Doc)
		if err != nil {
			t.Fatalf("DecodeUnitItem(w-0): %v", err)
		}
		if u0Item.Spec.Placement == nil || u0Item.Spec.Placement.Node != "node-b" || u0Item.Spec.Placement.Epoch != 1 {
			t.Fatalf("w-0 placement = %+v, want node-b epoch 1", u0Item.Spec.Placement)
		}
		if cond := u0Item.Status.Conditions[work.ConditionScheduled]; cond.State != "true" || cond.Reason != "Placed" {
			t.Fatalf("w-0 Scheduled = %+v, want true/Placed", cond)
		}

		// Failed device and degraded link without cordon must keep node-b eligible and leave /sys/nodes/node-b ModRev intact.
		curB, out, err = env.health.SetDeviceHealth(ctx, curB, "nvidia.com/gpu=0", nodehealth.StateFailed, "ecc", 1001)
		if err != nil || out != nodehealth.Committed {
			t.Fatalf("SetDeviceHealth(node-b) = (%v, %v)", out, err)
		}
		curB, out, err = env.health.SetLinkHealth(ctx, curB, "nvlink/0", nodehealth.StateDegraded, "flap", 1002)
		if err != nil || out != nodehealth.Committed {
			t.Fatalf("SetLinkHealth(node-b) = (%v, %v)", out, err)
		}
		gotB, err := env.nodes.Get(ctx, "node-b")
		if err != nil || gotB.ModRev != nodeBModRev || !slices.Equal(gotB.Topology, topoB) {
			t.Fatalf("device/link health write mutated /sys/nodes/node-b: (%+v, %v), want ModRev=%d Topology=%v", gotB, err, nodeBModRev, topoB)
		}
		uDevObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-dev"}
		if _, err := inspectObjs.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uDevObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed w-dev: %v", err)
		}
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-dev"); err != nil {
			t.Fatalf("ExecutePlacementReconcile(w-dev): %v", err)
		}
		uDevDoc, err := inspectObjs.Get(ctx, uDevObj)
		if err != nil {
			t.Fatalf("get w-dev: %v", err)
		}
		uDevItem, err := controller.DecodeUnitItem(uDevDoc)
		if err != nil {
			t.Fatalf("DecodeUnitItem(w-dev): %v", err)
		}
		if uDevItem.Spec.Placement == nil || uDevItem.Spec.Placement.Node != "node-b" {
			t.Fatalf("w-dev placement = %+v, want node-b (failed device without cordon stays eligible)", uDevItem.Spec.Placement)
		}

		// Cordoning node-b must NOT evict existing w-0 placement.
		if _, out, err := env.health.SetCordon(ctx, curB, "drain", 1003); err != nil || out != nodehealth.Committed {
			t.Fatalf("SetCordon(node-b) = (%v, %v)", out, err)
		}
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("ExecutePlacementReconcile(w-0 after cordon): %v", err)
		}
		u0Doc, err = inspectObjs.Get(ctx, u0Obj)
		if err != nil {
			t.Fatalf("get w-0 after cordon: %v", err)
		}
		u0Item, err = controller.DecodeUnitItem(u0Doc)
		if err != nil {
			t.Fatalf("DecodeUnitItem(w-0 after cordon): %v", err)
		}
		if u0Item.Spec.Placement == nil || u0Item.Spec.Placement.Node != "node-b" || u0Item.Spec.Placement.Epoch != 1 {
			t.Fatalf("cordon evicted existing w-0 placement: got %+v, want node-b epoch 1", u0Item.Spec.Placement)
		}
		if cond := u0Item.Status.Conditions[work.ConditionEvicted]; cond.State == "true" {
			t.Fatalf("cordon set Evicted=true on w-0: %+v", cond)
		}

		// With all Ready nodes cordoned, new unit w-1 stays unplaced with Scheduled=false/Unschedulable.
		u1Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-1"}
		if _, err := inspectObjs.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(u1Obj, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed w-1: %v", err)
		}
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-1"); err != nil {
			t.Fatalf("ExecutePlacementReconcile(w-1 all cordoned): %v", err)
		}
		u1Doc, err := inspectObjs.Get(ctx, u1Obj)
		if err != nil {
			t.Fatalf("get w-1 all cordoned: %v", err)
		}
		u1Item, err := controller.DecodeUnitItem(u1Doc)
		if err != nil {
			t.Fatalf("DecodeUnitItem(w-1 all cordoned): %v", err)
		}
		if u1Item.Spec.Placement != nil {
			t.Fatalf("w-1 placed while all nodes cordoned: %+v", u1Item.Spec.Placement)
		}
		if cond := u1Item.Status.Conditions[work.ConditionScheduled]; cond.State != "false" || cond.Reason != "Unschedulable" {
			t.Fatalf("w-1 Scheduled = %+v, want false/Unschedulable", cond)
		}

		// Clearing cordon on node-a auto-deletes its empty health record and unblocks w-1 without bumping /sys/nodes/node-a ModRev.
		if _, out, err := env.health.ClearCordon(ctx, curA); err != nil || out != nodehealth.Committed {
			t.Fatalf("ClearCordon(node-a) = (%v, %v)", out, err)
		}
		if _, exists, err := env.health.Get(ctx, "node-a"); err != nil || exists {
			t.Fatalf("health Get(node-a) after ClearCordon = (exists=%v, err=%v), want auto-deleted", exists, err)
		}
		gotA, err = env.nodes.Get(ctx, "node-a")
		if err != nil || gotA.ModRev != nodeAModRev {
			t.Fatalf("ClearCordon mutated /sys/nodes/node-a ModRev: (%+v, %v), want %d", gotA, err, nodeAModRev)
		}
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-1"); err != nil {
			t.Fatalf("ExecutePlacementReconcile(w-1 after uncordon): %v", err)
		}
		u1Doc, err = inspectObjs.Get(ctx, u1Obj)
		if err != nil {
			t.Fatalf("get w-1 after uncordon: %v", err)
		}
		u1Item, err = controller.DecodeUnitItem(u1Doc)
		if err != nil {
			t.Fatalf("DecodeUnitItem(w-1 after uncordon): %v", err)
		}
		if u1Item.Spec.Placement == nil || u1Item.Spec.Placement.Node != "node-a" {
			t.Fatalf("w-1 placement after uncordon = %+v, want node-a", u1Item.Spec.Placement)
		}
		if cond := u1Item.Status.Conditions[work.ConditionScheduled]; cond.State != "true" || cond.Reason != "Placed" {
			t.Fatalf("w-1 Scheduled after uncordon = %+v, want true/Placed", cond)
		}

		// Deleting node-b atomically removes /sys/node-health/node-b on etcd.
		if err := env.nodes.Delete(ctx, "node-b"); err != nil {
			t.Fatalf("nodes.Delete(node-b): %v", err)
		}
		if _, exists, err := env.health.Get(ctx, "node-b"); err != nil || exists {
			t.Fatalf("health Get(node-b) after nodes.Delete = (exists=%v, err=%v), want absent", exists, err)
		}
	})

	t.Run("CorruptHealthRecordAndRealEtcdCompactionFailClosed", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		env := newEtcdCtrlEnv(t, 951)

		rec, err := env.nodes.Register(ctx, "node-a", []string{"zone-a", "rack-0"}, 100)
		if err != nil {
			t.Fatalf("register node-a: %v", err)
		}
		if out, err := env.nodes.SetReady(ctx, rec, 200); err != nil || out != liveness.Committed {
			t.Fatalf("SetReady(node-a) = (%v, %v)", out, err)
		}
		wlDoc, err := env.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		uSpec, err := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("v1"),
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		if _, err := env.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed w-0: %v", err)
		}

		corruptKey, err := (keyspace.Key{Family: keyspace.FamilyNodeHealth, Node: "node-a"}).Encode()
		if err != nil {
			t.Fatalf("encode health key: %v", err)
		}
		if ok, _, err := env.root.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: corruptKey, Value: []byte("{corrupt")}}); err != nil || !ok {
			t.Fatalf("inject corrupt health record: (%v, %v)", ok, err)
		}
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.UnitPlacementControllerScope("acme"),
			Principal: pPlacement,
			Backend:   env.backend,
			Clock:     &instantSimClock{now: env.clock.Now()},
			Rand:      sim.NewDetRand(952),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(pl): %v", err)
		}
		core, err := controller.NewRunnerCore(controller.RunnerCoreConfig{
			Rand: sim.NewDetRand(953),
			Reconcile: func(rctx context.Context, key string) error {
				return controller.ExecutePlacementReconcile(rctx, plClient, "acme", key)
			},
		})
		if err != nil {
			t.Fatalf("NewRunnerCore: %v", err)
		}
		core.Enqueue("w-0")
		step := core.Step(ctx)
		if !errors.Is(step.Err, nodehealth.ErrCorruptRecord) {
			t.Fatalf("corrupt health step.Err = %v, want nodehealth.ErrCorruptRecord", step.Err)
		}
		if controller.IsReadFailure(step.Err) || controller.ShouldRequeueError(step.Err) || step.Requeue {
			t.Fatalf("corrupt health classification: IsReadFailure=%v ShouldRequeue=%v step.Requeue=%v, want all false",
				controller.IsReadFailure(step.Err), controller.ShouldRequeueError(step.Err), step.Requeue)
		}
		uDoc, err := env.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get w-0 after corrupt health: %v", err)
		}
		uItem, err := controller.DecodeUnitItem(uDoc)
		if err != nil {
			t.Fatalf("DecodeUnitItem(w-0): %v", err)
		}
		if uItem.Spec.Placement != nil {
			t.Fatalf("corrupt health record wrote placement %+v, want nil", uItem.Spec.Placement)
		}

		if err := env.health.Delete(ctx, "node-a"); err != nil {
			t.Fatalf("delete corrupt health record: %v", err)
		}

		// Real etcd compaction between ListNodes and ListNodeHealth(atRev) produces ErrReadFailed wrapping ErrCompacted and requeues.
		var (
			compactOnce     atomic.Bool
			compactSetupErr error
		)
		compactOnce.Store(true)
		spy := &nodeHealthSpyBackend{
			Backend: env.backend,
			onListHealth: func(rctx context.Context, atRev store.Rev) ([]nodehealth.Record, error) {
				if compactOnce.CompareAndSwap(true, false) {
					curA, _, gerr := env.health.Get(rctx, "node-a")
					if gerr != nil {
						compactSetupErr = fmt.Errorf("health Get: %w", gerr)
					} else if bumped, out, serr := env.health.SetDeviceHealth(rctx, curA, "nvidia.com/gpu=0", nodehealth.StateHealthy, "bump", 2000); serr != nil || out != nodehealth.Committed {
						compactSetupErr = fmt.Errorf("SetDeviceHealth bump: (%v, %w)", out, serr)
					} else if bumped.ModRev <= atRev {
						compactSetupErr = fmt.Errorf("expected bumped.ModRev (%d) > atRev (%d)", bumped.ModRev, atRev)
					} else if cerr := env.root.Compact(rctx, bumped.ModRev); cerr != nil {
						compactSetupErr = fmt.Errorf("Compact(%d): %w", bumped.ModRev, cerr)
					}
				}
				return env.backend.ListNodeHealth(rctx, atRev)
			},
		}
		plCompactClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.UnitPlacementControllerScope("acme"),
			Principal: pPlacement,
			Backend:   spy,
			Clock:     &instantSimClock{now: env.clock.Now()},
			Rand:      sim.NewDetRand(954),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(plCompact): %v", err)
		}
		coreCompact, err := controller.NewRunnerCore(controller.RunnerCoreConfig{
			Rand: sim.NewDetRand(955),
			Reconcile: func(rctx context.Context, key string) error {
				return controller.ExecutePlacementReconcile(rctx, plCompactClient, "acme", key)
			},
		})
		if err != nil {
			t.Fatalf("NewRunnerCore(compact): %v", err)
		}
		coreCompact.Enqueue("w-0")
		cStep := coreCompact.Step(ctx)
		if compactSetupErr != nil {
			t.Fatalf("compaction setup failed: %v", compactSetupErr)
		}
		if !errors.Is(cStep.Err, resource.ErrReadFailed) || !errors.Is(cStep.Err, store.ErrCompacted) {
			t.Fatalf("compacted health err = %v, want ErrReadFailed wrapping store.ErrCompacted", cStep.Err)
		}
		if !controller.IsReadFailure(cStep.Err) || !controller.ShouldRequeueError(cStep.Err) || !cStep.Requeue {
			t.Fatalf("compacted health classification: IsReadFailure=%v ShouldRequeue=%v step.Requeue=%v, want all true",
				controller.IsReadFailure(cStep.Err), controller.ShouldRequeueError(cStep.Err), cStep.Requeue)
		}
		uDoc, err = env.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get w-0 after compaction: %v", err)
		}
		uItem, err = controller.DecodeUnitItem(uDoc)
		if err != nil {
			t.Fatalf("DecodeUnitItem(w-0 after compaction): %v", err)
		}
		if uItem.Spec.Placement != nil {
			t.Fatalf("compacted health read wrote placement %+v, want nil", uItem.Spec.Placement)
		}

		coreCompact.Enqueue("w-0")
		cStep2 := coreCompact.Step(ctx)
		if cStep2.Err != nil || cStep2.Requeue {
			t.Fatalf("retry after compaction = (err=%v requeue=%v), want (nil, false)", cStep2.Err, cStep2.Requeue)
		}
		uDoc, err = env.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get w-0 after recovery: %v", err)
		}
		uItem, err = controller.DecodeUnitItem(uDoc)
		if err != nil {
			t.Fatalf("DecodeUnitItem(w-0 after recovery): %v", err)
		}
		if uItem.Spec.Placement == nil || uItem.Spec.Placement.Node != "node-a" {
			t.Fatalf("w-0 placement after compaction recovery = %+v, want node-a", uItem.Spec.Placement)
		}
	})

	t.Run("TopologyPreservedAcrossTransitionsAndLegacyRackRejected", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		env := newEtcdCtrlEnv(t, 961)

		revBefore, err := env.root.CurrentRev(ctx)
		if err != nil {
			t.Fatalf("CurrentRev: %v", err)
		}
		if _, err := env.nodes.Register(ctx, "node-bad", nil, 100); !errors.Is(err, liveness.ErrInvalidTopology) {
			t.Fatalf("Register(nil topology) err = %v, want ErrInvalidTopology", err)
		}
		revAfter, err := env.root.CurrentRev(ctx)
		if err != nil || revAfter != revBefore {
			t.Fatalf("invalid topology changed revision: before=%d after=%d err=%v", revBefore, revAfter, err)
		}

		wantTopo := []string{"zone-a", "rack-02", "sw-01", "nvlink-3"}
		inputTopo := slices.Clone(wantTopo)
		rec, err := env.nodes.Register(ctx, "node-t", inputTopo, 1000)
		if err != nil {
			t.Fatalf("Register(node-t): %v", err)
		}
		inputTopo[0] = "mutated"
		if !slices.Equal(rec.Topology, wantTopo) {
			t.Fatalf("caller slice mutation leaked into Record.Topology: got %v, want %v", rec.Topology, wantTopo)
		}
		if _, err := env.nodes.Register(ctx, "node-peer", []string{"zone-a", "rack-03"}, 1001); err != nil {
			t.Fatalf("Register(node-peer): %v", err)
		}

		checkTopo := func(step string) liveness.Record {
			t.Helper()
			got, gerr := env.nodes.Get(ctx, "node-t")
			if gerr != nil {
				t.Fatalf("Get(node-t) after %s: %v", step, gerr)
			}
			if !slices.Equal(got.Topology, wantTopo) {
				t.Fatalf("Topology after %s = %v, want %v", step, got.Topology, wantTopo)
			}
			return got
		}

		if out, err := env.nodes.SetReady(ctx, rec, 2000); err != nil || out != liveness.Committed {
			t.Fatalf("SetReady #1 = (%v, %v)", out, err)
		}
		rec = checkTopo("SetReady #1")

		if out, err := env.nodes.SetNotReady(ctx, rec, 3000); err != nil || out != liveness.Committed {
			t.Fatalf("SetNotReady = (%v, %v)", out, err)
		}
		rec = checkTopo("SetNotReady")

		if out, err := env.nodes.GrantEviction(ctx, rec, 4000, 2); err != nil || out != liveness.Committed {
			t.Fatalf("GrantEviction = (%v, %v)", out, err)
		}
		rec = checkTopo("GrantEviction")
		if !rec.Evictable {
			t.Fatal("expected Evictable=true after GrantEviction")
		}

		if out, err := env.nodes.SetReady(ctx, rec, 5000); err != nil || out != liveness.Committed {
			t.Fatalf("SetReady #2 = (%v, %v)", out, err)
		}
		rec = checkTopo("SetReady #2")
		if rec.Evictable {
			t.Fatal("expected Evictable=false after SetReady #2")
		}

		legacyKey, err := (keyspace.Key{Family: keyspace.FamilyNode, Node: "node-legacy"}).Encode()
		if err != nil {
			t.Fatalf("encode legacy node key: %v", err)
		}
		legacyVal := []byte(`{"$lkal":"0.1","evictable":false,"rack":"r1","since":0,"state":{"$enum":"ready"}}`)
		if ok, _, err := env.root.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: legacyKey, Value: legacyVal}}); err != nil || !ok {
			t.Fatalf("inject legacy rack node record: (%v, %v)", ok, err)
		}
		if _, err := env.nodes.Get(ctx, "node-legacy"); !errors.Is(err, liveness.ErrCorruptRecord) {
			t.Fatalf("nodes.Get(legacy rack) = %v, want liveness.ErrCorruptRecord", err)
		}
		if _, _, err := env.nodes.List(ctx); !errors.Is(err, liveness.ErrCorruptRecord) {
			t.Fatalf("nodes.List(with legacy rack) = %v, want liveness.ErrCorruptRecord", err)
		}

		wlDoc, err := env.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		uSpec, err := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("v1"),
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		if _, err := env.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed w-0: %v", err)
		}
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.UnitPlacementControllerScope("acme"),
			Principal: pPlacement,
			Backend:   env.backend,
			Clock:     &instantSimClock{now: env.clock.Now()},
			Rand:      sim.NewDetRand(962),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(pl): %v", err)
		}
		err = controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0")
		if !errors.Is(err, liveness.ErrCorruptRecord) {
			t.Fatalf("ExecutePlacementReconcile(legacy rack) = %v, want liveness.ErrCorruptRecord", err)
		}
		if controller.IsReadFailure(err) || controller.ShouldRequeueError(err) {
			t.Fatalf("legacy rack classification: IsReadFailure=%v ShouldRequeue=%v, want false/false",
				controller.IsReadFailure(err), controller.ShouldRequeueError(err))
		}
		uDoc, err := env.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get w-0 after legacy rack: %v", err)
		}
		uItem, err := controller.DecodeUnitItem(uDoc)
		if err != nil {
			t.Fatalf("DecodeUnitItem(w-0): %v", err)
		}
		if uItem.Spec.Placement != nil {
			t.Fatalf("legacy rack record allowed placement %+v, want nil", uItem.Spec.Placement)
		}
	})
}

func TestEtcdControllerOrphanGC(t *testing.T) {
	t.Run("ParentDeletionCollectsOrphansSparesForeignAndSameNameRecreation", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		env := newEtcdCtrlEnv(t, 971)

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
		if _, err := env.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 2, "app:v1", nil)); err != nil {
			t.Fatalf("create web: %v", err)
		}
		if _, err := env.objects.Create(ctx, pAdmin, makeWorkloadEnv("other", 1, "other:v1", nil)); err != nil {
			t.Fatalf("create other: %v", err)
		}
		soloSpec, err := work.EncodeUnitSpec(work.UnitSpec{
			Containers: singleContainer("solo:v1"),
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec(solo): %v", err)
		}
		soloObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "solo-0"}
		if _, err := env.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(soloObj, 0, soloSpec)); err != nil {
			t.Fatalf("create solo-0: %v", err)
		}

		instantClk := &instantSimClock{now: env.clock.Now()}
		wlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: env.backend,
			Clock: instantClk, Rand: sim.NewDetRand(972),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(wl): %v", err)
		}
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: env.backend,
			Clock: instantClk, Rand: sim.NewDetRand(973),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(pl): %v", err)
		}

		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
			t.Fatalf("reconcile web: %v", err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "other"); err != nil {
			t.Fatalf("reconcile other: %v", err)
		}
		for _, uName := range []string{"web-0", "web-1", "other-0"} {
			if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", uName); err != nil {
				t.Fatalf("place %s: %v", uName, err)
			}
		}

		// Delete parent workload "web" on real etcd and reconcile to collect orphans.
		if err := env.objects.Delete(ctx, wlObj, 0); err != nil {
			t.Fatalf("delete web: %v", err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
			t.Fatalf("ExecuteWorkloadReconcile(deleted web): %v", err)
		}
		for _, gone := range []string{"web-0", "web-1"} {
			if _, gerr := env.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: gone}); !errors.Is(gerr, resource.ErrNotFound) {
				t.Fatalf("orphan unit %s still exists on etcd (err=%v)", gone, gerr)
			}
		}
		for _, kept := range []string{"other-0", "solo-0"} {
			if _, gerr := env.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: kept}); gerr != nil {
				t.Fatalf("non-orphan unit %s missing on etcd: %v", kept, gerr)
			}
		}

		// Same-name recreation before orphan GC: stale-UID unit is collected without adoption, then new unit is created.
		wl2, err := env.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v2", nil))
		if err != nil {
			t.Fatalf("create web U2: %v", err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
			t.Fatalf("reconcile web U2: %v", err)
		}
		u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
		u0V2, err := env.objects.Get(ctx, u0Obj)
		if err != nil {
			t.Fatalf("get web-0(U2): %v", err)
		}
		u0V2UID := controller.EnvelopeUID(u0V2)

		if err := env.objects.Delete(ctx, wlObj, 0); err != nil {
			t.Fatalf("delete web U2: %v", err)
		}
		wl3, err := env.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v3", nil))
		if err != nil {
			t.Fatalf("recreate web U3: %v", err)
		}
		wl3UID := controller.EnvelopeUID(wl3)
		if wl3UID == controller.EnvelopeUID(wl2) {
			t.Fatalf("recreated workload reused UID %s", wl3UID)
		}

		// Pass 1 collects stale web-0(U2) via ActionDeleteOrphan and suppresses CreateOnly.
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
			t.Fatalf("reconcile web U3 pass 1: %v", err)
		}
		if _, gerr := env.objects.Get(ctx, u0Obj); !errors.Is(gerr, resource.ErrNotFound) {
			t.Fatalf("stale web-0(U2) still exists after pass 1 (err=%v)", gerr)
		}
		// Pass 2 creates fresh web-0(U3) pinned to wl3UID.
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
			t.Fatalf("reconcile web U3 pass 2: %v", err)
		}
		u0V3, err := env.objects.Get(ctx, u0Obj)
		if err != nil {
			t.Fatalf("get web-0(U3): %v", err)
		}
		u0V3Item, err := controller.DecodeUnitItem(u0V3)
		if err != nil {
			t.Fatalf("DecodeUnitItem(web-0 U3): %v", err)
		}
		if controller.EnvelopeUID(u0V3) == u0V2UID || u0V3Item.Spec.OwnerUID != wl3UID || u0V3Item.Spec.Containers["main"].Image != "app:v3" {
			t.Fatalf("web-0(U3) = (uid=%s ownerUid=%s image=%s), want new uid != %s ownerUid=%s image=app:v3",
				controller.EnvelopeUID(u0V3), u0V3Item.Spec.OwnerUID, u0V3Item.Spec.Containers["main"].Image, u0V2UID, wl3UID)
		}
	})

	t.Run("ConcurrentUnitPlacementCASConflictDuringOrphanDelete", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		env := newEtcdCtrlEnv(t, 974)

		rec, err := env.nodes.Register(ctx, "node-a", []string{"rack-1"}, 100)
		if err != nil {
			t.Fatalf("register node-a: %v", err)
		}
		if out, err := env.nodes.SetReady(ctx, rec, 200); err != nil || out != liveness.Committed {
			t.Fatalf("SetReady(node-a): (%v, %v)", out, err)
		}

		instantClk := &instantSimClock{now: env.clock.Now()}
		baseWlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: env.backend,
			Clock: instantClk, Rand: sim.NewDetRand(975),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(baseWl): %v", err)
		}
		basePlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: env.backend,
			Clock: instantClk, Rand: sim.NewDetRand(976),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(basePl): %v", err)
		}

		// Direction A: unit-placement writes spec/placement concurrently on etcd while workload orphan Delete is in flight.
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "race-a"}
		u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "race-a-0"}
		if _, err := env.objects.Create(ctx, pAdmin, makeWorkloadEnv("race-a", 1, "app:v1", nil)); err != nil {
			t.Fatalf("create race-a: %v", err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, baseWlClient, "acme", "race-a"); err != nil {
			t.Fatalf("reconcile race-a: %v", err)
		}
		if err := env.objects.Delete(ctx, wlObj, 0); err != nil {
			t.Fatalf("delete race-a: %v", err)
		}

		var sawDeleteCAS bool
		fbDel := &faultBackend{Backend: env.backend}
		fbDel.onDelete = func(call int, callCtx context.Context, tn string, obj keyspace.Object, rev int64) error {
			if call == 1 && obj == u0Obj {
				if perr := controller.ExecutePlacementReconcile(callCtx, basePlClient, "acme", u0Obj.Name); perr != nil {
					return perr
				}
			}
			err := env.backend.Delete(callCtx, tn, obj, rev)
			if call == 1 && resource.IsTransientCASConflict(err) {
				sawDeleteCAS = true
			}
			return err
		}
		raceWlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fbDel,
			Clock: instantClk, Rand: sim.NewDetRand(977),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(raceWl): %v", err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, raceWlClient, "acme", "race-a"); err != nil {
			t.Fatalf("ExecuteWorkloadReconcile(race-a): %v", err)
		}
		if !sawDeleteCAS || fbDel.deleteCalls != 2 {
			t.Fatalf("Direction A = (sawDeleteCAS=%v deleteCalls=%d), want (true, 2)", sawDeleteCAS, fbDel.deleteCalls)
		}
		if _, gerr := env.objects.Get(ctx, u0Obj); !errors.Is(gerr, resource.ErrNotFound) {
			t.Fatalf("race-a-0 still exists on etcd after CAS retry delete: %v", gerr)
		}

		// Direction B: workload orphan Delete commits first on etcd while unit-placement Apply is in flight.
		wlObjB := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "race-b"}
		u0ObjB := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "race-b-0"}
		if _, err := env.objects.Create(ctx, pAdmin, makeWorkloadEnv("race-b", 1, "app:v1", nil)); err != nil {
			t.Fatalf("create race-b: %v", err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, baseWlClient, "acme", "race-b"); err != nil {
			t.Fatalf("reconcile race-b: %v", err)
		}

		var sawApplyCAS bool
		fbPl := &faultBackend{Backend: env.backend}
		fbPl.onApply = func(call int, callCtx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
			if call == 1 {
				if derr := env.objects.Delete(callCtx, wlObjB, 0); derr != nil {
					return resource.ApplyResult{}, derr
				}
				if rerr := controller.ExecuteWorkloadReconcile(callCtx, baseWlClient, "acme", "race-b"); rerr != nil {
					return resource.ApplyResult{}, rerr
				}
			}
			res, err := env.backend.Apply(callCtx, tn, p, decl, opts)
			if call == 1 && resource.IsTransientCASConflict(err) {
				sawApplyCAS = true
			}
			return res, err
		}
		racePlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: fbPl,
			Clock: instantClk, Rand: sim.NewDetRand(978),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(racePl): %v", err)
		}
		if err := controller.ExecutePlacementReconcile(ctx, racePlClient, "acme", u0ObjB.Name); err != nil {
			t.Fatalf("ExecutePlacementReconcile(race-b-0 after orphan delete): %v", err)
		}
		if !sawApplyCAS || fbPl.applyCalls != 1 {
			t.Fatalf("Direction B = (sawApplyCAS=%v applyCalls=%d), want (true, 1)", sawApplyCAS, fbPl.applyCalls)
		}
		if _, gerr := env.objects.Get(ctx, u0ObjB); !errors.Is(gerr, resource.ErrNotFound) {
			t.Fatalf("race-b-0 was recreated after orphan delete on etcd: %v", gerr)
		}
	})
}
