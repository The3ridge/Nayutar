//go:build etcd

package resource_test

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
	"go.uber.org/zap"

	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/etcdstore"
	"github.com/Kaikei-e/Nayutar/core/store/etcdstore/etcdtest"
	"github.com/Kaikei-e/Nayutar/core/store/storetest"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
)

var (
	etcdCluster *etcdtest.Cluster
	client      *clientv3.Client
	scopes      atomic.Int64
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	var err error
	etcdCluster, err = etcdtest.Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer etcdCluster.Stop()
	client, err = etcdCluster.Client()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = client.Close() }()
	return m.Run()
}

func isolatedRoot(t *testing.T) store.Store {
	t.Helper()
	inner := etcdstore.New(client)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	bump := []store.Op{{Type: store.OpPut, Key: "/nayutar-test/bump"}}
	_, base, err := inner.Txn(ctx, nil, bump)
	if err != nil {
		t.Fatalf("bump revision: %v", err)
	}
	return storetest.Scope(inner, fmt.Sprintf("/nayutar-test/%d/", scopes.Add(1)), base-1)
}

func TestEtcdObjects(t *testing.T) {
	newTenantStore := func(t *testing.T) tenant.Store {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		reg := tenant.NewRegistry(isolatedRoot(t))
		if err := reg.Register(ctx, "acme"); err != nil {
			t.Fatalf("Register(acme): %v", err)
		}
		v, err := reg.View(ctx, "acme")
		if err != nil {
			t.Fatalf("View(acme): %v", err)
		}
		return v
	}
	checkObjectsCore(t, newTenantStore)
	checkObjectsPatchAndList(t, newTenantStore)
	checkObjectsOwnership(t, newTenantStore)
	checkObjectsApplyExact(t, newTenantStore)
	checkObjectsADR0052(t, newTenantStore)
	checkObjectsRefsSuite(t, isolatedRoot)
	checkObjectsPatchRefs(t, isolatedRoot)
}

func TestEtcdObjectsQuorumLossReturnsK502(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Pin a client to member 2 so pausing members 0 and 1 cleanly induces majority loss on member 2.
	survClient, err := clientv3.New(clientv3.Config{
		Endpoints:   []string{etcdCluster.Endpoints[2]},
		DialTimeout: 5 * time.Second,
		Logger:      zap.NewNop(),
	})
	if err != nil {
		t.Fatalf("dial survivor member: %v", err)
	}
	defer func() { _ = survClient.Close() }()

	inner := etcdstore.New(survClient)
	_, base, err := inner.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/nayutar-test/quorum-bump"}})
	if err != nil {
		t.Fatalf("bump revision on survivor: %v", err)
	}
	scoped := storetest.Scope(inner, fmt.Sprintf("/nayutar-test/%d/", scopes.Add(1)), base-1)
	reg := tenant.NewRegistry(scoped)
	if err := reg.Register(ctx, "acme"); err != nil {
		t.Fatalf("Register(acme): %v", err)
	}
	view, err := reg.View(ctx, "acme")
	if err != nil {
		t.Fatalf("View(acme): %v", err)
	}

	cfg, alice, _, _ := adr0052Config()
	seedObjs := resource.NewObjects(view, cfg)
	if _, err := seedObjs.Create(ctx, alice, adrWorkloadDoc("web", 0, f("payload", lkal.String("v1")))); err != nil {
		t.Fatalf("seed Create: %v", err)
	}

	var paused atomic.Bool
	pauseMajority := func() error {
		if !paused.CompareAndSwap(false, true) {
			return nil
		}
		// Cut member 2's peer links synchronously before stopping the majority so Raft cannot commit in the SIGSTOP window.
		etcdCluster.IsolateMember(2)
		if err := etcdCluster.PauseMember(0); err != nil {
			return err
		}
		return etcdCluster.PauseMember(1)
	}
	t.Cleanup(func() {
		if !paused.Load() {
			return
		}
		etcdCluster.HealPartition()
		_ = etcdCluster.ResumeMember(0)
		_ = etcdCluster.ResumeMember(1)
		recoverCtx, recoverCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer recoverCancel()
		for i, ep := range etcdCluster.Endpoints {
			cl, err := clientv3.New(clientv3.Config{
				Endpoints:   []string{ep},
				DialTimeout: 5 * time.Second,
				Logger:      zap.NewNop(),
			})
			if err != nil {
				t.Errorf("dial member %d for recovery check: %v", i, err)
				continue
			}
			s := etcdstore.New(cl)
			var lastErr error
			healthy := false
			for recoverCtx.Err() == nil {
				callCtx, callCancel := context.WithTimeout(recoverCtx, 2*time.Second)
				_, err := s.CurrentRev(callCtx)
				callCancel()
				if err == nil {
					healthy = true
					break
				}
				lastErr = err
				time.Sleep(100 * time.Millisecond)
			}
			_ = cl.Close()
			if !healthy {
				t.Errorf("member %d did not answer linearizable CurrentRev after resuming: %v", i, lastErr)
			}
		}
	})

	// 1. Induce majority loss after Apply's pre-Txn reads succeed and immediately before Store.Txn runs -> K502.
	hs := &hookedTenantStore{
		Store: view,
		onTxn: func(_ int32, _ context.Context, _ []store.Cmp, _ []store.Op) (bool, store.Rev, error, bool) {
			if err := pauseMajority(); err != nil {
				t.Errorf("pause majority: %v", err)
			}
			return false, 0, nil, false
		},
	}
	objs := resource.NewObjects(hs, cfg)
	txnCtx, txnCancel := context.WithTimeout(ctx, 3*time.Second)
	defer txnCancel()
	_, err = objs.Apply(txnCtx, alice, adrWorkloadDoc("web", 0, f("payload", lkal.String("v2"))), resource.ApplyOptions{})
	if !errors.Is(err, ownership.ErrIndeterminateOutcome) {
		t.Fatalf("Apply during quorum loss on Txn = %v, want ownership.ErrIndeterminateOutcome (K502)", err)
	}
	if errors.Is(err, resource.ErrReadFailed) {
		t.Fatalf("Apply during quorum loss on Txn must not match ErrReadFailed: %v", err)
	}

	// 2. While quorum is lost, Create (no Refs -> hits Txn directly) returns K502, whereas Apply (hits Get first) returns ErrReadFailed.
	createCtx, createCancel := context.WithTimeout(ctx, 2*time.Second)
	defer createCancel()
	_, err = seedObjs.Create(createCtx, alice, adrWorkloadDoc("quorum-create", 0, f("payload", lkal.String("v1"))))
	if !errors.Is(err, ownership.ErrIndeterminateOutcome) {
		t.Fatalf("Create during quorum loss = %v, want ownership.ErrIndeterminateOutcome (K502)", err)
	}
	if errors.Is(err, resource.ErrReadFailed) {
		t.Fatalf("Create during quorum loss must not match ErrReadFailed: %v", err)
	}

	readCtx, readCancel := context.WithTimeout(ctx, 2*time.Second)
	defer readCancel()
	_, err = seedObjs.Apply(readCtx, alice, adrWorkloadDoc("web", 0, f("payload", lkal.String("v3"))), resource.ApplyOptions{})
	if !errors.Is(err, resource.ErrReadFailed) {
		t.Fatalf("Apply pre-Txn read during quorum loss = %v, want resource.ErrReadFailed", err)
	}
	if errors.Is(err, ownership.ErrIndeterminateOutcome) {
		t.Fatalf("Apply pre-Txn read during quorum loss must not return K502: %v", err)
	}
}
