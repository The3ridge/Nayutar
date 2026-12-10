//go:build etcd

package tenant_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"

	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/etcdstore"
	"github.com/Kaikei-e/Nayutar/core/store/etcdstore/etcdtest"
	"github.com/Kaikei-e/Nayutar/core/store/storetest"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
)

var (
	client *clientv3.Client
	scopes atomic.Int64
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	cluster, err := etcdtest.Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer cluster.Stop()
	client, err = cluster.Client()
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

func TestEtcdIsolation(t *testing.T) {
	checkIsolation(t, isolatedRoot(t))
}

func TestEtcdContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) store.Store {
		return mustAdapter(t, isolatedRoot(t), "acme")
	})
}

func TestEtcdLinearizability(t *testing.T) {
	storetest.RunLinearizability(t, func(t *testing.T) store.Store {
		return mustAdapter(t, isolatedRoot(t), "acme")
	})
}

type etcdFenceReadFaultStore struct {
	store.Store
	fenceKey          string
	armCancelFenceGet atomic.Bool
	armErrFenceGet    atomic.Bool
	fenceGetErr       error
	fenceGetCalls     atomic.Int64
}

func (s *etcdFenceReadFaultStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	if key == s.fenceKey {
		if s.armCancelFenceGet.Load() {
			s.fenceGetCalls.Add(1)
			cctx, cancel := context.WithCancel(ctx)
			cancel()
			return s.Store.Get(cctx, key, atRev)
		}
		if s.armErrFenceGet.Load() {
			s.fenceGetCalls.Add(1)
			return store.KV{}, 0, s.fenceGetErr
		}
	}
	return s.Store.Get(ctx, key, atRev)
}

func TestEtcdFencedViewPostRejectionFenceReadFailure(t *testing.T) {
	const fenceKey = "/sys/tenants/acme"

	t.Run("RealCanceledFenceGet", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		st := &etcdFenceReadFaultStore{Store: isolatedRoot(t), fenceKey: fenceKey}
		reg := tenant.NewRegistry(st)
		if err := reg.Register(ctx, "acme"); err != nil {
			t.Fatal(err)
		}
		v, err := reg.View(ctx, "acme")
		if err != nil {
			t.Fatal(err)
		}
		ok, _, err := v.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "k", Value: []byte("v1")}})
		if err != nil || !ok {
			t.Fatalf("seed write = (%t, %v)", ok, err)
		}

		st.armCancelFenceGet.Store(true)
		ok, rev, err := v.Txn(
			ctx,
			[]store.Cmp{{Key: "k", Op: store.CmpEqual, ModRev: 0}},
			[]store.Op{{Type: store.OpPut, Key: "k", Value: []byte("v2")}},
		)
		if ok || rev != 0 {
			t.Fatalf("Txn = (%t, %d, %v), want (false, 0, err)", ok, rev, err)
		}
		if !errors.Is(err, tenant.ErrFenceReadFailed) || !errors.Is(err, context.Canceled) || errors.Is(err, tenant.ErrFenced) {
			t.Fatalf("err = %v, want tenant.ErrFenceReadFailed wrapping context.Canceled (not ErrFenced)", err)
		}
		if st.fenceGetCalls.Load() != 1 {
			t.Fatalf("fenceGetCalls = %d, want 1", st.fenceGetCalls.Load())
		}

		st.armCancelFenceGet.Store(false)
		kv, _, err := v.Get(ctx, "k", 0)
		if err != nil || string(kv.Value) != "v1" {
			t.Fatalf("Get(k) after failed Txn = (%+v, %v), want v1", kv, err)
		}
	})

	t.Run("FenceGetErrTooLarge", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		st := &etcdFenceReadFaultStore{Store: isolatedRoot(t), fenceKey: fenceKey, fenceGetErr: store.ErrTooLarge}
		reg := tenant.NewRegistry(st)
		if err := reg.Register(ctx, "acme"); err != nil {
			t.Fatal(err)
		}
		v, err := reg.View(ctx, "acme")
		if err != nil {
			t.Fatal(err)
		}
		ok, _, err := v.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "k", Value: []byte("v1")}})
		if err != nil || !ok {
			t.Fatalf("seed write = (%t, %v)", ok, err)
		}

		st.armErrFenceGet.Store(true)
		ok, rev, err := v.Txn(
			ctx,
			[]store.Cmp{{Key: "k", Op: store.CmpEqual, ModRev: 0}},
			[]store.Op{{Type: store.OpPut, Key: "k", Value: []byte("v2")}},
		)
		if ok || rev != 0 {
			t.Fatalf("Txn = (%t, %d, %v), want (false, 0, err)", ok, rev, err)
		}
		if !errors.Is(err, tenant.ErrFenceReadFailed) || !errors.Is(err, store.ErrTooLarge) || errors.Is(err, tenant.ErrFenced) {
			t.Fatalf("err = %v, want tenant.ErrFenceReadFailed wrapping store.ErrTooLarge (not ErrFenced)", err)
		}
		if st.fenceGetCalls.Load() != 1 {
			t.Fatalf("fenceGetCalls = %d, want 1", st.fenceGetCalls.Load())
		}
	})

	t.Run("RealCanceledInnerTxnNotWrapped", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		st := &etcdFenceReadFaultStore{Store: isolatedRoot(t), fenceKey: fenceKey}
		reg := tenant.NewRegistry(st)
		if err := reg.Register(ctx, "acme"); err != nil {
			t.Fatal(err)
		}
		v, err := reg.View(ctx, "acme")
		if err != nil {
			t.Fatal(err)
		}

		st.armCancelFenceGet.Store(true)
		cctx, ccancel := context.WithCancel(ctx)
		ccancel()
		ok, _, err := v.Txn(cctx, nil, []store.Op{{Type: store.OpPut, Key: "k", Value: []byte("v1")}})
		if ok || !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled Txn = (%t, %v), want (false, context.Canceled)", ok, err)
		}
		if errors.Is(err, tenant.ErrFenceReadFailed) || errors.Is(err, tenant.ErrFenced) {
			t.Fatalf("inner Txn error must not wrap tenant fence errors: %v", err)
		}
		if st.fenceGetCalls.Load() != 0 {
			t.Fatalf("fenceGetCalls = %d, want 0", st.fenceGetCalls.Load())
		}
	})

	t.Run("TenantDeletedStillFenced", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		root := isolatedRoot(t)
		reg := tenant.NewRegistry(root)
		if err := reg.Register(ctx, "acme"); err != nil {
			t.Fatal(err)
		}
		v, err := reg.View(ctx, "acme")
		if err != nil {
			t.Fatal(err)
		}
		if err := reg.Delete(ctx, "acme"); err != nil {
			t.Fatal(err)
		}
		ok, rev, err := v.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "k", Value: []byte("v1")}})
		if ok || rev != 0 || !errors.Is(err, tenant.ErrFenced) || errors.Is(err, tenant.ErrFenceReadFailed) {
			t.Fatalf("Txn after Delete = (%t, %d, %v), want (false, 0, ErrFenced only)", ok, rev, err)
		}
	})
}
