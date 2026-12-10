//go:build etcd

package ca_test

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"

	"github.com/Kaikei-e/Nayutar/core/ca"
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

func isolatedEtcdStore(t *testing.T) (store.Store, string) {
	t.Helper()
	inner := etcdstore.New(etcdClient)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, base, err := inner.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/nayutar-test/ca-bump"}})
	if err != nil {
		t.Fatalf("bump revision: %v", err)
	}
	prefix := fmt.Sprintf("/nayutar-test/ca-%d/", etcdScopes.Add(1))
	return storetest.Scope(inner, prefix, base-1), prefix
}

func TestEtcdConcurrentConsumeJoinTokenAndNoPlaintextSecret(t *testing.T) {
	st, prefix := isolatedEtcdStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	rng := sim.NewDetRand(501)
	td := mustTD(t, "cluster.local")
	pkiRoot, pkiInter, _ := mustPKI(t, td, 502, baseTime)
	if _, _, err := ca.InitCA(ctx, st, td, pkiRoot, pkiInter); err != nil {
		t.Fatalf("InitCA: %v", err)
	}
	raw, _, err := ca.IssueJoinToken(ctx, st, "worker-etcd", "spiffe://cluster.local/user/admin", 10*time.Minute, false, baseTime, rng)
	if err != nil {
		t.Fatalf("IssueJoinToken: %v", err)
	}
	tokenID, _, secret, err := ca.ParseJoinToken(raw)
	if err != nil {
		t.Fatalf("ParseJoinToken: %v", err)
	}

	// Raw etcd Get must contain zero plaintext token secret.
	tokKey, err := ca.JoinTokenKey(tokenID)
	if err != nil {
		t.Fatalf("JoinTokenKey: %v", err)
	}
	resp, err := etcdClient.Get(ctx, prefix+tokKey)
	if err != nil {
		t.Fatalf("raw etcd Get: %v", err)
	}
	if len(resp.Kvs) != 1 {
		t.Fatalf("expected 1 raw KV at %s, got %d", prefix+tokKey, len(resp.Kvs))
	}
	if bytes.Contains(resp.Kvs[0].Value, []byte(secret)) || bytes.Contains(resp.Kvs[0].Value, []byte(raw)) {
		t.Fatal("raw etcd join token record contains plaintext secret")
	}

	// 2 concurrent ConsumeJoinToken calls: strictly 1 succeeds, 1 fails.
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			_, errs[idx] = ca.ConsumeJoinToken(ctx, st, raw, "worker-etcd", "0123456789abcdef", baseTime.Add(time.Second))
		}(i)
	}
	close(start)
	wg.Wait()

	wins := 0
	for _, cErr := range errs {
		if cErr == nil {
			wins++
		} else if !errors.Is(cErr, ca.ErrJoinTokenUsed) && !errors.Is(cErr, ca.ErrConflict) {
			t.Fatalf("unexpected loser error: %v", cErr)
		}
	}
	if wins != 1 {
		t.Fatalf("expected strictly 1 winner, got %d (errs=%v)", wins, errs)
	}

	// Confirm raw etcd record still holds zero plaintext secret after consumption.
	respAfter, err := etcdClient.Get(ctx, prefix+tokKey)
	if err != nil || len(respAfter.Kvs) != 1 {
		t.Fatalf("raw etcd Get after consume: len=%d err=%v", len(respAfter.Kvs), err)
	}
	if bytes.Contains(respAfter.Kvs[0].Value, []byte(secret)) || bytes.Contains(respAfter.Kvs[0].Value, []byte(raw)) {
		t.Fatalf("raw etcd join token record contains plaintext secret after consume")
	}
}

func TestEtcdConsumeJoinTokenV2BundleBinding(t *testing.T) {
	runConsumeV2Scenarios(t, func(t *testing.T) store.Store {
		st, _ := isolatedEtcdStore(t)
		return st
	})
}

func TestEtcdFourPhaseRootRotationMonotonicBundle(t *testing.T) {
	st, _ := isolatedEtcdStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	td := mustTD(t, "cluster.local")
	root1, inter1, rng := mustPKI(t, td, 502, baseTime)
	b1, _, err := ca.InitCA(ctx, st, td, root1, inter1)
	if err != nil || b1.Generation != 1 {
		t.Fatalf("InitCA: gen=%d err=%v", b1.Generation, err)
	}

	nodeID, _ := ca.NewSVID(td, ca.KindNode, "", "node-etcd")
	csr1, _ := ca.CreateCSR(nodeID, mustP256Key(t, rng), rng)
	leaf1, err := ca.IssueLeafFromCSR(csr1, td, inter1, time.Hour, nil, nil, baseTime, rng)
	if err != nil {
		t.Fatalf("issue leaf1: %v", err)
	}

	root2, err := ca.GenerateRootCA("root-2", td, baseTime, rng)
	if err != nil {
		t.Fatalf("GenerateRootCA root-2: %v", err)
	}
	inter2, err := ca.GenerateIntermediateCA("inter-2", td, root2, baseTime, rng)
	if err != nil {
		t.Fatalf("GenerateIntermediateCA inter-2: %v", err)
	}

	// Phase 1: Prepare root-2 -> generation 2.
	b2, _, err := ca.PrepareRoot(ctx, st, root2)
	if err != nil || b2.Generation != 2 || len(b2.Roots) != 2 {
		t.Fatalf("PrepareRoot: gen=%d len=%d err=%v", b2.Generation, len(b2.Roots), err)
	}

	// Phase 2: Promote root-2 -> generation 3, then prepare & promote inter-2 -> generations 4, 5.
	if _, err := ca.PromoteSigner(ctx, st, ca.RoleRoot, "root-1", "root-2"); err != nil {
		t.Fatalf("PromoteSigner root: %v", err)
	}
	if _, err := ca.PrepareIntermediate(ctx, st, td, inter2); err != nil {
		t.Fatalf("PrepareIntermediate inter-2: %v", err)
	}
	if _, err := ca.PromoteSigner(ctx, st, ca.RoleIntermediate, inter1.ID, inter2.ID); err != nil {
		t.Fatalf("PromoteSigner inter-2: %v", err)
	}
	b5, ok, err := ca.GetBundle(ctx, st)
	if err != nil || !ok || b5.Generation != 5 {
		t.Fatalf("GetBundle phase 2: ok=%v gen=%d err=%v", ok, b5.Generation, err)
	}

	csr2, _ := ca.CreateCSR(nodeID, mustP256Key(t, rng), rng)
	leaf2, err := ca.IssueLeafFromCSR(csr2, td, inter2, time.Hour, nil, nil, baseTime, rng)
	if err != nil {
		t.Fatalf("issue leaf2: %v", err)
	}
	if _, err := ca.VerifyX509SVIDWithBundle([]*x509.Certificate{leaf1.Cert, inter1.Cert}, b5, td, baseTime); err != nil {
		t.Fatalf("old leaf rejected during phase 2 overlap: %v", err)
	}
	if _, err := ca.VerifyX509SVIDWithBundle([]*x509.Certificate{leaf2.Cert, inter2.Cert}, b5, td, baseTime); err != nil {
		t.Fatalf("new leaf rejected during phase 2 overlap: %v", err)
	}

	// Phase 4: Prune inter-1 -> generation 6 (old leaf rejected by activeIntermediates even before root prune).
	if _, err := ca.PruneIntermediate(ctx, st, inter1.ID); err != nil {
		t.Fatalf("PruneIntermediate: %v", err)
	}
	b6, ok, err := ca.GetBundle(ctx, st)
	if err != nil || !ok || b6.Generation != 6 || len(b6.ActiveIntermediates) != 1 || b6.ActiveIntermediates[0].ID != inter2.ID {
		t.Fatalf("GetBundle after PruneIntermediate: ok=%v b=%+v err=%v", ok, b6, err)
	}
	if _, err := ca.VerifyX509SVIDWithBundle([]*x509.Certificate{leaf1.Cert, inter1.Cert}, b6, td, baseTime); !errors.Is(err, ca.ErrIntermediateNotAllowed) {
		t.Fatalf("old leaf after PruneIntermediate: got %v, want ErrIntermediateNotAllowed", err)
	}
	if _, err := ca.VerifyX509SVIDWithBundle([]*x509.Certificate{leaf2.Cert, inter2.Cert}, b6, td, baseTime); err != nil {
		t.Fatalf("new leaf rejected after PruneIntermediate: %v", err)
	}

	// Prune root-1 -> generation 7.
	b7, _, err := ca.PruneRoot(ctx, st, "root-1")
	if err != nil || b7.Generation != 7 || len(b7.Roots) != 1 || b7.Roots[0].ID != "root-2" {
		t.Fatalf("PruneRoot: %+v err=%v", b7, err)
	}
	if _, err := ca.VerifyX509SVIDWithBundle([]*x509.Certificate{leaf2.Cert, inter2.Cert}, b7, td, baseTime); err != nil {
		t.Fatalf("new leaf rejected after prune: %v", err)
	}
	if _, err := ca.VerifyX509SVIDWithBundle([]*x509.Certificate{leaf1.Cert, inter1.Cert}, b7, td, baseTime); !errors.Is(err, ca.ErrUntrustedChain) {
		t.Fatalf("old leaf after prune: got %v, want ErrUntrustedChain", err)
	}
}
