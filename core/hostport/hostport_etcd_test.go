//go:build etcd

package hostport_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"

	"github.com/Kaikei-e/Nayutar/core/hostport"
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

func isolatedEtcdRoot(t *testing.T) store.Store {
	t.Helper()
	inner := etcdstore.New(etcdClient)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	bump := []store.Op{{Type: store.OpPut, Key: "/nayutar-test/bump"}}
	_, base, err := inner.Txn(ctx, nil, bump)
	if err != nil {
		t.Fatalf("bump revision: %v", err)
	}
	return storetest.Scope(inner, fmt.Sprintf("/nayutar-test/%d/", etcdScopes.Add(1)), base-1)
}

func readEntry(t *testing.T, ctx context.Context, st store.Store, key string) hostport.RecordEntry {
	t.Helper()
	kv, _, err := st.Get(ctx, key, 0)
	if errors.Is(err, store.ErrNotFound) {
		return hostport.RecordEntry{}
	}
	if err != nil {
		t.Fatalf("Get(%s): %v", key, err)
	}
	rec, err := hostport.DecodeRecord(kv.Value)
	if err != nil {
		t.Fatalf("DecodeRecord(%s): %v", key, err)
	}
	return hostport.RecordEntry{Exists: true, ModRev: kv.ModRev, Record: rec}
}

func TestEtcdClaimConflictReleaseAndScrub(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	st := isolatedEtcdRoot(t)
	sharedKey, err := (hostport.Key{Node: "node-1", Proto: hostport.ProtocolTCP, Port: 8080}).Encode()
	if err != nil {
		t.Fatalf("Encode key: %v", err)
	}
	soleKey, err := (hostport.Key{Node: "node-1", Proto: hostport.ProtocolUDP, Port: 9090}).Encode()
	if err != nil {
		t.Fatalf("Encode sole key: %v", err)
	}

	alphaReq := []hostport.BindingRequest{
		{Node: "node-1", Proto: hostport.ProtocolTCP, HostPort: 8080, HostIP: "0.0.0.0", UnitUID: "u-alpha", PlacementEpoch: 1, ContainerPort: 80},
	}
	betaConflict := []hostport.BindingRequest{
		{Node: "node-1", Proto: hostport.ProtocolTCP, HostPort: 8080, HostIP: "127.0.0.1", UnitUID: "u-beta", PlacementEpoch: 1, ContainerPort: 80},
	}
	betaIPv6 := []hostport.BindingRequest{
		{Node: "node-1", Proto: hostport.ProtocolTCP, HostPort: 8080, HostIP: "::", UnitUID: "u-beta", PlacementEpoch: 1, ContainerPort: 8080},
	}

	// Atomic claim by alpha on absent key; competing stale plan from beta must fail CAS.
	planAlpha, err := hostport.PlanIndexDelta("alpha", "web", nil, alphaReq, map[string]hostport.RecordEntry{
		sharedKey: readEntry(t, ctx, st, sharedKey),
	})
	if err != nil {
		t.Fatalf("planAlpha: %v", err)
	}
	staleBeta, err := hostport.PlanIndexDelta("beta", "api", nil, betaConflict, map[string]hostport.RecordEntry{
		sharedKey: {Exists: false},
	})
	if err != nil {
		t.Fatalf("staleBeta: %v", err)
	}
	ok, _, err := st.Txn(ctx, planAlpha.Cmps, planAlpha.Ops)
	if err != nil || !ok {
		t.Fatalf("commit alpha: ok=%v err=%v", ok, err)
	}
	ok, _, err = st.Txn(ctx, staleBeta.Cmps, staleBeta.Ops)
	if err != nil || ok {
		t.Fatalf("stale beta should fail CAS: ok=%v err=%v", ok, err)
	}

	// Re-planning beta IPv4 against live record returns ErrHostPortConflict.
	live := readEntry(t, ctx, st, sharedKey)
	if _, err := hostport.PlanIndexDelta("beta", "api", nil, betaConflict, map[string]hostport.RecordEntry{
		sharedKey: live,
	}); !errors.Is(err, hostport.ErrHostPortConflict) {
		t.Fatalf("beta same-family conflict err = %v, want ErrHostPortConflict", err)
	}

	// Cross-family claim (beta ::) coexists with alpha 0.0.0.0 on the same key.
	planBetaV6, err := hostport.PlanIndexDelta("beta", "api", nil, betaIPv6, map[string]hostport.RecordEntry{
		sharedKey: live,
	})
	if err != nil {
		t.Fatalf("planBetaV6: %v", err)
	}
	ok, _, err = st.Txn(ctx, planBetaV6.Cmps, planBetaV6.Ops)
	if err != nil || !ok {
		t.Fatalf("commit beta IPv6: ok=%v err=%v", ok, err)
	}

	// Also give alpha a sole-owned key.
	alphaSole := []hostport.BindingRequest{
		{Node: "node-1", Proto: hostport.ProtocolUDP, HostPort: 9090, UnitUID: "u-alpha", PlacementEpoch: 1, ContainerPort: 5353},
	}
	planSole, err := hostport.PlanIndexDelta("alpha", "dns", nil, alphaSole, map[string]hostport.RecordEntry{
		soleKey: readEntry(t, ctx, st, soleKey),
	})
	if err != nil {
		t.Fatalf("planSole: %v", err)
	}
	ok, _, err = st.Txn(ctx, planSole.Cmps, planSole.Ops)
	if err != nil || !ok {
		t.Fatalf("commit alpha sole: ok=%v err=%v", ok, err)
	}

	// Seed tenant fence key and scrub alpha.
	tenantKey := "/sys/tenants/alpha"
	ok, termRev, err := st.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: tenantKey, Value: []byte(`{"$lkal":"0.1","state":"terminating"}`)}})
	if err != nil || !ok {
		t.Fatalf("put tenant fence: ok=%v err=%v", ok, err)
	}
	stats, err := hostport.ScrubTenant(ctx, st, "alpha", tenantKey, termRev, 64)
	if err != nil {
		t.Fatalf("ScrubTenant(alpha): %v", err)
	}
	if stats.Deleted != 1 || stats.Updated != 1 || stats.Removed != 2 {
		t.Fatalf("unexpected scrub stats: %+v", stats)
	}
	if entry := readEntry(t, ctx, st, soleKey); entry.Exists {
		t.Fatalf("soleKey should be deleted after scrub")
	}
	afterShared := readEntry(t, ctx, st, sharedKey)
	if !afterShared.Exists || len(afterShared.Record.Bindings) != 1 || afterShared.Record.Bindings["::"].Tenant != "beta" {
		t.Fatalf("sharedKey after scrub = %+v, want only beta", afterShared)
	}

	// Idempotent re-run leaves beta untouched.
	again, err := hostport.ScrubTenant(ctx, st, "alpha", tenantKey, termRev, 64)
	if err != nil || again.Removed != 0 {
		t.Fatalf("re-run ScrubTenant: stats=%+v err=%v", again, err)
	}

	// Releasing beta's final binding emits OpDelete and removes sharedKey.
	planRelease, err := hostport.PlanIndexDelta("beta", "api", betaIPv6, nil, map[string]hostport.RecordEntry{
		sharedKey: afterShared,
	})
	if err != nil {
		t.Fatalf("planRelease: %v", err)
	}
	if !planRelease.Changed || len(planRelease.Ops) != 1 || planRelease.Ops[0].Type != store.OpDelete {
		t.Fatalf("expected single OpDelete, got %+v", planRelease)
	}
	ok, _, err = st.Txn(ctx, planRelease.Cmps, planRelease.Ops)
	if err != nil || !ok {
		t.Fatalf("commit release: ok=%v err=%v", ok, err)
	}
	if entry := readEntry(t, ctx, st, sharedKey); entry.Exists {
		t.Fatalf("sharedKey should be absent after final release")
	}
}
