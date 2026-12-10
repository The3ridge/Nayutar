//go:build etcd

package leader_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"

	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/etcdstore"
	"github.com/Kaikei-e/Nayutar/core/store/etcdstore/etcdtest"
	"github.com/Kaikei-e/Nayutar/core/store/storetest"
)

var (
	etcdClient *clientv3.Client
	etcdScopes atomic.Int64
)

func TestMain(m *testing.M) {
	os.Exit(runEtcd(m))
}

func runEtcd(m *testing.M) int {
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

func isolatedRoot(t *testing.T) store.Store {
	t.Helper()
	inner := etcdstore.New(etcdClient)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, base, err := inner.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/nayutar-test/bump"}})
	if err != nil {
		t.Fatalf("bump revision: %v", err)
	}
	return storetest.Scope(inner, fmt.Sprintf("/nayutar-test/%d/", etcdScopes.Add(1)), base-1)
}

func TestEtcdLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	root := isolatedRoot(t)
	clock := sim.NewFakeClock(sim.DefaultEpoch)
	coord := leader.NewCoordinator(root, clock)

	snap0, err := coord.Get(ctx, leader.RoleReconciler)
	if err != nil || snap0.Exists {
		t.Fatalf("initial Get = (%+v, %v), want absent", snap0, err)
	}

	leaseA, err := coord.Acquire(ctx, leader.RoleReconciler, "rec-a", testPrincipalReconciler, 15000, 0, 0)
	if err != nil {
		t.Fatalf("Acquire A: %v", err)
	}
	if leaseA.TermSeq != 1 || leaseA.AcquireRev != leaseA.TermModRev {
		t.Fatalf("unexpected leaseA: %+v", leaseA)
	}

	clock.Advance(2 * time.Second)
	leaseA2, err := coord.Renew(ctx, leaseA, 15000)
	if err != nil {
		t.Fatalf("Renew A: %v", err)
	}
	if leaseA2.TermModRev != leaseA.TermModRev || leaseA2.HeartbeatModRev <= leaseA.HeartbeatModRev {
		t.Fatalf("unexpected Renew result: %+v (prev %+v)", leaseA2, leaseA)
	}

	// Write fenced by initial TermModRev still succeeds after Renew.
	ok, _, err := coord.FencedTxn(ctx, leader.RoleReconciler, leaseA.TermModRev, nil, []store.Op{
		{Type: store.OpPut, Key: "/t/alpha/o/core/configmap/cm1", Value: []byte("a")},
	})
	if err != nil || !ok {
		t.Fatalf("FencedTxn A after renew = (%t, %v)", ok, err)
	}

	// Takeover by B strictly advances TermModRev and fences A.
	leaseB, err := coord.Acquire(ctx, leader.RoleReconciler, "rec-b", testPrincipalReconciler, 15000, leaseA2.HeartbeatModRev, leaseA2.TermModRev)
	if err != nil {
		t.Fatalf("takeover B: %v", err)
	}
	if leaseB.TermModRev <= leaseA2.TermModRev || leaseB.TermSeq != 2 {
		t.Fatalf("unexpected leaseB: %+v", leaseB)
	}
	if _, err := coord.Renew(ctx, leaseA2, 15000); !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("stale A Renew = %v, want ErrStaleTerm", err)
	}
	if ok, _, err := coord.FencedTxn(ctx, leader.RoleReconciler, leaseA2.TermModRev, nil, []store.Op{
		{Type: store.OpPut, Key: "/sys/subnet-leases/node-1/alpha", Value: []byte("stale")},
	}); ok || !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("stale A FencedTxn = (%t, %v), want (false, ErrStaleTerm)", ok, err)
	}

	// Resign B marks term vacant and fences B.
	resignRev, err := coord.Resign(ctx, leaseB)
	if err != nil {
		t.Fatalf("Resign B: %v", err)
	}
	if resignRev <= leaseB.TermModRev {
		t.Fatalf("resignRev %d <= %d", resignRev, leaseB.TermModRev)
	}
	snapVac, err := coord.Get(ctx, leader.RoleReconciler)
	if err != nil || !snapVac.Exists || snapVac.Term.State != leader.StateVacant || snapVac.Term.TermSeq != 3 {
		t.Fatalf("vacant Get = (%+v, %v)", snapVac, err)
	}
	if err := coord.CheckTerm(ctx, leader.RoleReconciler, leaseB.TermModRev); !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("CheckTerm B after resign = %v, want ErrStaleTerm", err)
	}
	if err := coord.CheckTerm(ctx, leader.RoleReconciler, resignRev); !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("CheckTerm resignRev = %v, want ErrStaleTerm", err)
	}

	// C acquires cleanly from vacant state.
	leaseC, err := coord.Acquire(ctx, leader.RoleReconciler, "rec-c", testPrincipalReconciler, 15000, snapVac.HeartbeatModRev, snapVac.TermModRev)
	if err != nil {
		t.Fatalf("Acquire C: %v", err)
	}
	if leaseC.TermModRev <= resignRev || leaseC.TermSeq != 4 {
		t.Fatalf("unexpected leaseC: %+v", leaseC)
	}
}

func TestEtcdFencedTxnSeparation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	root := isolatedRoot(t)
	coord := leader.NewCoordinator(root, nil)

	lease1, err := coord.Acquire(ctx, leader.RoleScheduler, "sched-1", testPrincipalScheduler, 15000, 0, 0)
	if err != nil {
		t.Fatalf("Acquire 1: %v", err)
	}

	// Wrong object ModRev under valid active term returns plain CAS conflict (ok=false, err=nil).
	wrongCmp := []store.Cmp{{Key: "/t/alpha/o/work.nayutar/unit/u1", Op: store.CmpEqual, ModRev: 999999}}
	ok, rev, err := coord.FencedTxn(ctx, leader.RoleScheduler, lease1.TermModRev, wrongCmp, []store.Op{
		{Type: store.OpPut, Key: "/t/alpha/o/work.nayutar/unit/u1", Value: []byte("x")},
	})
	if err != nil || ok || rev < 1 {
		t.Fatalf("ordinary CAS conflict = (%t, %d, %v), want (false, >0, nil)", ok, rev, err)
	}

	// After takeover, the same request returns ErrStaleTerm instead of plain CAS conflict.
	if _, err := coord.Acquire(ctx, leader.RoleScheduler, "sched-2", testPrincipalScheduler, 15000, lease1.HeartbeatModRev, lease1.TermModRev); err != nil {
		t.Fatalf("takeover 2: %v", err)
	}
	ok, _, err = coord.FencedTxn(ctx, leader.RoleScheduler, lease1.TermModRev, wrongCmp, []store.Op{
		{Type: store.OpPut, Key: "/t/alpha/o/work.nayutar/unit/u1", Value: []byte("x")},
	})
	if ok || !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("stale term with wrong cmp = (%t, %v), want (false, ErrStaleTerm)", ok, err)
	}
}

func TestEtcdConcurrentTakeoverAtomicity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	root := isolatedRoot(t)
	coord := leader.NewCoordinator(root, sim.NewFakeClock(sim.DefaultEpoch))

	initial, err := coord.Acquire(ctx, leader.RoleCompactor, "gate-0", testPrincipalCompactor, 15000, 0, 0)
	if err != nil {
		t.Fatalf("initial acquire: %v", err)
	}

	const contenders = 6
	start := make(chan struct{})
	wins := make(chan leader.Lease, contenders)
	errs := make(chan error, contenders)
	var wg sync.WaitGroup
	for i := range contenders {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			l, err := coord.Acquire(ctx, leader.RoleCompactor, fmt.Sprintf("gate-%d", id+1), testPrincipalCompactor, 15000, initial.HeartbeatModRev, initial.TermModRev)
			if err != nil {
				errs <- err
				return
			}
			wins <- l
		}(i)
	}
	close(start)
	wg.Wait()
	close(wins)
	close(errs)

	var won []leader.Lease
	for l := range wins {
		won = append(won, l)
	}
	if len(won) != 1 {
		t.Fatalf("takeover winners = %d, want 1", len(won))
	}
	for err := range errs {
		if !errors.Is(err, leader.ErrConflict) {
			t.Fatalf("loser err = %v, want ErrConflict", err)
		}
	}
	snap, err := coord.Get(ctx, leader.RoleCompactor)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if snap.Term.Holder != won[0].Holder || snap.TermModRev != won[0].TermModRev || snap.Term.TermSeq != 2 {
		t.Fatalf("snapshot mismatch: got %+v, winner %+v", snap, won[0])
	}
}

func TestEtcdDeleteStaleGateReplica(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	root := isolatedRoot(t)
	coord := leader.NewCoordinator(root, sim.NewFakeClock(sim.DefaultEpoch))

	lease1, err := coord.Acquire(ctx, leader.RoleCompactor, "gate-1", testPrincipalCompactor, 15000, 0, 0)
	if err != nil {
		t.Fatalf("Acquire compactor: %v", err)
	}
	key, err := leader.GateReplicaKey("gate-dead")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := leader.EncodeGateReplica(leader.GateReplicaRecord{ClosedRev: 7, UpdatedAtMs: 1})
	if err != nil {
		t.Fatal(err)
	}
	ok, rev, err := root.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: key, Value: raw}})
	if err != nil || !ok {
		t.Fatalf("put gate replica: ok=%t err=%v", ok, err)
	}

	deleted, err := coord.DeleteStaleGateReplica(ctx, lease1.TermModRev, leader.GateReplicaGCTarget{
		Instance:       "gate-dead",
		Key:            key,
		ObservedModRev: int64(rev),
	})
	if err != nil || !deleted {
		t.Fatalf("DeleteStaleGateReplica = (%t, %v), want (true, nil)", deleted, err)
	}
	if _, _, err := root.Get(ctx, key, 0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Get after GC = %v, want ErrNotFound", err)
	}
}
