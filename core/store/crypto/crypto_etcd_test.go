//go:build etcd

package crypto_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"

	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/crypto"
	"github.com/Kaikei-e/Nayutar/core/store/crypto/cryptotest"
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

func isolatedEtcd(t *testing.T) (rawEtcd store.Store, prefix string, scoped store.Store) {
	t.Helper()
	rawEtcd = etcdstore.New(etcdClient)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, base, err := rawEtcd.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/nayutar-crypto-test/bump"}})
	if err != nil {
		t.Fatalf("bump revision: %v", err)
	}
	prefix = fmt.Sprintf("/nayutar-crypto-test/%d", etcdScopes.Add(1))
	return rawEtcd, prefix, storetest.Scope(rawEtcd, prefix, base-1)
}

func TestEtcdEnvelopeEncryptionWatchAndRotation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	rawEtcd, prefix, scopedRaw := isolatedEtcd(t)

	k1 := testKey(1)
	k2 := testKey(2)
	ring1, err := cryptotest.NewLocalKeyRing("kek-1", map[string][]byte{"kek-1": k1}, sim.NewDetRand(1))
	if err != nil {
		t.Fatalf("NewLocalKeyRing(kek-1): %v", err)
	}
	defer ring1.Close()

	enc1, err := cryptotest.New(scopedRaw, crypto.Options{Wrapper: ring1}, sim.NewDetRand(2))
	if err != nil {
		t.Fatalf("crypto.New(enc1): %v", err)
	}

	const (
		secretKey    = "/t/alpha/o/core/secret/db"
		signerKey    = "/sys/ca/signers/int-1"
		configMapKey = "/t/alpha/o/core/configmap/app"
	)
	secretPlain := []byte(`{"$lkal":"0.1","spec":{"data":{"password":"etcd-db-secret-value"}}}`)
	signerPlain := []byte(`{"$lkal":"0.1","keyPEM":"-----BEGIN PRIVATE KEY-----ETCD-SIGNER-----END PRIVATE KEY-----"}`)
	configPlain := []byte(`{"$lkal":"0.1","spec":{"data":{"mode":"production"}}}`)

	watchCtx, watchCancel := context.WithCancel(ctx)
	defer watchCancel()
	wsSecret, err := enc1.Watch(watchCtx, "/t/alpha/o/core/secret/", 0)
	if err != nil {
		t.Fatalf("Watch(secret): %v", err)
	}
	wsSigner, err := enc1.Watch(watchCtx, "/sys/ca/signers/", 0)
	if err != nil {
		t.Fatalf("Watch(signer): %v", err)
	}

	ok, _, err := enc1.Txn(ctx, nil, []store.Op{
		{Type: store.OpPut, Key: secretKey, Value: secretPlain},
		{Type: store.OpPut, Key: signerKey, Value: signerPlain},
		{Type: store.OpPut, Key: configMapKey, Value: configPlain},
	})
	if err != nil || !ok {
		t.Fatalf("Txn put = (%v, %v)", ok, err)
	}

	// Raw etcdstore.Get must hold NYTRENC1 blobs with zero plaintext substrings for encrypted keys.
	for _, tc := range []struct {
		key    string
		needle []byte
		kekID  string
	}{
		{secretKey, []byte("etcd-db-secret-value"), "kek-1"},
		{signerKey, []byte("ETCD-SIGNER"), "kek-1"},
	} {
		rawKV, _, err := rawEtcd.Get(ctx, prefix+tc.key, 0)
		if err != nil {
			t.Fatalf("rawEtcd.Get(%q): %v", tc.key, err)
		}
		if !bytes.HasPrefix(rawKV.Value, []byte(crypto.Magic)) {
			t.Fatalf("raw etcd value for %q lacks NYTRENC1 prefix", tc.key)
		}
		if bytes.Contains(rawKV.Value, tc.needle) {
			t.Fatalf("raw etcd value for %q leaked plaintext bytes", tc.key)
		}
		gotKEK, hasHdr, err := crypto.InspectHeader(rawKV.Value)
		if err != nil || !hasHdr || gotKEK != tc.kekID {
			t.Fatalf("InspectHeader(%q) = (%q, %v, %v), want (%q, true, nil)", tc.key, gotKEK, hasHdr, err, tc.kekID)
		}
	}
	rawCfg, _, err := rawEtcd.Get(ctx, prefix+configMapKey, 0)
	if err != nil || !bytes.Equal(rawCfg.Value, configPlain) {
		t.Fatalf("raw etcd configmap = (%q, %v), want plaintext", rawCfg.Value, err)
	}

	// EncryptedStore.Get and Watch must return exact plaintext.
	if kv, _, err := enc1.Get(ctx, secretKey, 0); err != nil || !bytes.Equal(kv.Value, secretPlain) {
		t.Fatalf("enc1.Get(secret) mismatch: err=%v", err)
	}
	if kv, _, err := enc1.Get(ctx, signerKey, 0); err != nil || !bytes.Equal(kv.Value, signerPlain) {
		t.Fatalf("enc1.Get(signer) mismatch: err=%v", err)
	}
	secEvs, _, err := storetest.Sync(ctx, enc1, wsSecret)
	if err != nil || len(secEvs) != 1 || secEvs[0].Key != secretKey || !bytes.Equal(secEvs[0].Value, secretPlain) {
		t.Fatalf("Watch(secret) = (%d events, %v), want 1 matching plaintext event", len(secEvs), err)
	}
	sigEvs, _, err := storetest.Sync(ctx, enc1, wsSigner)
	if err != nil || len(sigEvs) != 1 || sigEvs[0].Key != signerKey || !bytes.Equal(sigEvs[0].Value, signerPlain) {
		t.Fatalf("Watch(signer) = (%d events, %v), want 1 matching plaintext event", len(sigEvs), err)
	}

	// KEK rotation + online CAS ReEncrypt.
	ring2, err := cryptotest.NewLocalKeyRing("kek-2", map[string][]byte{"kek-1": k1, "kek-2": k2}, sim.NewDetRand(3))
	if err != nil {
		t.Fatalf("NewLocalKeyRing(kek-2 dual): %v", err)
	}
	defer ring2.Close()
	enc2, err := cryptotest.New(scopedRaw, crypto.Options{Wrapper: ring2}, sim.NewDetRand(4))
	if err != nil {
		t.Fatalf("crypto.New(enc2): %v", err)
	}
	stats, err := crypto.ReEncrypt(ctx, scopedRaw, enc2, []string{"/t/", "/sys/ca/signers/"}, 3)
	if err != nil {
		t.Fatalf("ReEncrypt: %v", err)
	}
	if stats.Scanned != 3 || stats.ReEncrypted != 2 || stats.Skipped != 1 || stats.Conflicts != 0 {
		t.Fatalf("ReEncrypt stats = %+v, want {3 2 1 0}", stats)
	}

	// Remove old KEK (kek-1) and verify both keys remain readable and headers show kek-2.
	ring3, err := cryptotest.NewLocalKeyRing("kek-2", map[string][]byte{"kek-2": k2}, sim.NewDetRand(5))
	if err != nil {
		t.Fatalf("NewLocalKeyRing(kek-2 only): %v", err)
	}
	defer ring3.Close()
	enc3, err := cryptotest.New(scopedRaw, crypto.Options{Wrapper: ring3}, sim.NewDetRand(6))
	if err != nil {
		t.Fatalf("crypto.New(enc3): %v", err)
	}
	if kv, _, err := enc3.Get(ctx, secretKey, 0); err != nil || !bytes.Equal(kv.Value, secretPlain) {
		t.Fatalf("enc3.Get(secret) after drop kek-1: err=%v", err)
	}
	if kv, _, err := enc3.Get(ctx, signerKey, 0); err != nil || !bytes.Equal(kv.Value, signerPlain) {
		t.Fatalf("enc3.Get(signer) after drop kek-1: err=%v", err)
	}
	for _, key := range []string{secretKey, signerKey} {
		rawKV, _, err := rawEtcd.Get(ctx, prefix+key, 0)
		if err != nil {
			t.Fatalf("rawEtcd.Get(%q) post-rotation: %v", key, err)
		}
		gotKEK, hasHdr, err := crypto.InspectHeader(rawKV.Value)
		if err != nil || !hasHdr || gotKEK != "kek-2" {
			t.Fatalf("post-rotation InspectHeader(%q) = (%q, %v, %v), want (kek-2, true, nil)", key, gotKEK, hasHdr, err)
		}
	}
}
