//go:build etcd

package cryptoetcd_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	clientv3 "go.etcd.io/etcd/client/v3"

	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/crypto"
	"github.com/Kaikei-e/Nayutar/core/store/crypto/cryptotest"
	"github.com/Kaikei-e/Nayutar/core/store/etcdstore"
	"github.com/Kaikei-e/Nayutar/core/store/etcdstore/etcdtest"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/storetest"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

var (
	etcdClient *clientv3.Client
	etcdScopes atomic.Int64
)

func TestMain(m *testing.M) {
	os.Exit(runEtcdTests(m))
}

func runEtcdTests(m *testing.M) int {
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
	_, base, err := rawEtcd.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/nayutar-wire-crypto-test/bump"}})
	if err != nil {
		t.Fatalf("bump revision: %v", err)
	}
	prefix = fmt.Sprintf("/nayutar-wire-crypto-test/%d", etcdScopes.Add(1))
	return rawEtcd, prefix, storetest.Scope(rawEtcd, prefix, base-1)
}

func detKey(seed uint64) []byte {
	key := make([]byte, crypto.KEKSize)
	sim.NewDetRand(seed).Fill(key)
	return key
}

type wireStack struct {
	reg    *tenant.Registry
	caches *watchcache.Manager
	client *wire.Client
	proto  *atomic.Int32
	stop   func()
}

func startWireStack(t *testing.T, root store.Store, randSeed uint64) *wireStack {
	t.Helper()
	reg := tenant.NewRegistry(root)
	caches, err := watchcache.NewManager(root, watchcache.Config{
		MinEvents:        4,
		MaxEvents:        32,
		MinAge:           time.Nanosecond,
		ProgressInterval: 20 * time.Millisecond,
		BookmarkInterval: 200 * time.Millisecond,
		ReadWait:         3 * time.Second,
	})
	if err != nil {
		t.Fatalf("watchcache.NewManager: %v", err)
	}

	fixedNow := func() time.Time {
		return time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	}
	h, err := wire.New(wire.Config{
		Registry: reg,
		Caches:   caches,
		Schemas:  work.Schemas(),
		Now:      fixedNow,
		Rand:     sim.RandReader(sim.NewDetRand(randSeed)),
	})
	if err != nil {
		caches.Close()
		t.Fatalf("wire.New: %v", err)
	}

	var proto atomic.Int32
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proto.Store(int32(r.ProtoMajor))
		h.ServeHTTP(w, r)
	})

	mn := sim.NewMemNet()
	ln, err := mn.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = mn.Close()
		caches.Close()
		t.Fatalf("memnet listen: %v", err)
	}
	srv := &http.Server{Handler: wrapped}
	wire.ConfigureServer(srv, true)
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		_ = srv.Serve(ln)
	}()

	client := wire.NewH2CClientWithNet("http://"+ln.Addr().String(), mn)
	var stopped atomic.Bool
	stop := func() {
		if !stopped.CompareAndSwap(false, true) {
			return
		}
		client.CloseIdleConnections()
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
		_ = mn.Close()
		<-srvDone
		caches.Close()
	}
	t.Cleanup(stop)

	return &wireStack{
		reg:    reg,
		caches: caches,
		client: client,
		proto:  &proto,
		stop:   stop,
	}
}

func encodeObjectKey(t *testing.T, tenantName string, obj keyspace.Object) string {
	t.Helper()
	key, err := (keyspace.Key{
		Family: keyspace.FamilyObject,
		Tenant: tenantName,
		Object: obj,
	}).Encode()
	if err != nil {
		t.Fatalf("encode key (%s, %+v): %v", tenantName, obj, err)
	}
	return key
}

func makeSecretDoc(t *testing.T, name string, spec work.SecretSpec) lkal.Record {
	t.Helper()
	specRec, err := work.EncodeSecretSpec(spec)
	if err != nil {
		t.Fatalf("EncodeSecretSpec(%q): %v", name, err)
	}
	return lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "kind", Value: lkal.String(work.KindSecret)},
			{Key: "name", Value: lkal.String(name)},
		}}},
		{Key: "spec", Value: specRec},
	}}
}

func makeConfigMapDoc(t *testing.T, name string, spec work.ConfigMapSpec) lkal.Record {
	t.Helper()
	specRec, err := work.EncodeConfigMapSpec(spec)
	if err != nil {
		t.Fatalf("EncodeConfigMapSpec(%q): %v", name, err)
	}
	return lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "kind", Value: lkal.String(work.KindConfigMap)},
			{Key: "name", Value: lkal.String(name)},
		}}},
		{Key: "spec", Value: specRec},
	}}
}

func makeUnitDoc(t *testing.T, name string, spec work.UnitSpec) lkal.Record {
	t.Helper()
	specRec, err := work.EncodeUnitSpec(spec)
	if err != nil {
		t.Fatalf("EncodeUnitSpec(%q): %v", name, err)
	}
	return lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "group", Value: lkal.String(work.GroupWork)},
			{Key: "kind", Value: lkal.String(work.KindUnit)},
			{Key: "name", Value: lkal.String(name)},
		}}},
		{Key: "spec", Value: specRec},
	}}
}

func specRecord(t *testing.T, doc lkal.Record) lkal.Record {
	t.Helper()
	for _, f := range doc.Fields {
		if f.Key == "spec" {
			rec, ok := f.Value.(lkal.Record)
			if !ok {
				t.Fatalf("spec field is %T, want lkal.Record", f.Value)
			}
			return rec
		}
	}
	t.Fatal("document missing spec field")
	return lkal.Record{}
}

func assertRawCiphertext(t *testing.T, ctx context.Context, rawEtcd store.Store, fullKey, wantKEKID string, forbidden ...string) {
	t.Helper()
	rawKV, _, err := rawEtcd.Get(ctx, fullKey, 0)
	if err != nil {
		t.Fatalf("rawEtcd.Get(%q): %v", fullKey, err)
	}
	if !bytes.HasPrefix(rawKV.Value, []byte(crypto.Magic)) {
		t.Fatalf("raw etcd value at %q lacks %s prefix", fullKey, crypto.Magic)
	}
	gotKEK, hasHdr, err := crypto.InspectHeader(rawKV.Value)
	if err != nil || !hasHdr || gotKEK != wantKEKID {
		t.Fatalf("InspectHeader(%q) = (%q, %v, %v), want (%q, true, nil)", fullKey, gotKEK, hasHdr, err, wantKEKID)
	}
	for _, needle := range forbidden {
		if bytes.Contains(rawKV.Value, []byte(needle)) {
			t.Fatalf("raw etcd value at %q leaked plaintext substring %q", fullKey, needle)
		}
	}
}

func assertRawPlaintext(t *testing.T, ctx context.Context, rawEtcd store.Store, fullKey string) lkal.Record {
	t.Helper()
	rawKV, _, err := rawEtcd.Get(ctx, fullKey, 0)
	if err != nil {
		t.Fatalf("rawEtcd.Get(%q): %v", fullKey, err)
	}
	if bytes.HasPrefix(rawKV.Value, []byte(crypto.Magic)) {
		t.Fatalf("raw etcd value at %q unexpectedly carries %s prefix", fullKey, crypto.Magic)
	}
	gotKEK, hasHdr, err := crypto.InspectHeader(rawKV.Value)
	if err != nil || hasHdr || gotKEK != "" {
		t.Fatalf("InspectHeader(%q) = (%q, %v, %v), want (\"\", false, nil)", fullKey, gotKEK, hasHdr, err)
	}
	doc, err := resource.Decode(rawKV.Value)
	if err != nil {
		t.Fatalf("resource.Decode(%q): %v", fullKey, err)
	}
	return doc
}

func TestWireWatchCacheOverEncryptedEtcd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	rawEtcd, prefix, scopedRaw := isolatedEtcd(t)

	k1 := detKey(101)
	k2 := detKey(102)

	ring1, err := cryptotest.NewLocalKeyRing("kek-1", map[string][]byte{"kek-1": k1}, sim.NewDetRand(1))
	if err != nil {
		t.Fatalf("NewLocalKeyRing(kek-1): %v", err)
	}
	t.Cleanup(ring1.Close)

	enc1, err := cryptotest.New(scopedRaw, crypto.Options{Wrapper: ring1}, sim.NewDetRand(2))
	if err != nil {
		t.Fatalf("crypto.New(enc1): %v", err)
	}

	stack1 := startWireStack(t, enc1, 3)
	for _, ten := range []string{"acme", "beta"} {
		if err := stack1.reg.Register(ctx, ten); err != nil {
			t.Fatalf("register tenant %q: %v", ten, err)
		}
	}

	const (
		secretPassV1 = "db-secret-pass-v1"
		secretPassV2 = "db-secret-pass-v2"
		secretPassV3 = "db-secret-pass-v3"
		tokenVal     = "beta-api-token-secret"
		cfgMode      = "production"
		unitImage    = "busybox:1"
	)
	certB64 := base64.StdEncoding.EncodeToString([]byte("wire-secret-binary-cert"))

	dbObj := keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "db"}
	tokenObj := keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "token"}
	cfgObj := keyspace.Object{Group: work.GroupCore, Kind: work.KindConfigMap, Name: "app-cfg"}
	unitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}

	dbKey := encodeObjectKey(t, "acme", dbObj)
	tokenKey := encodeObjectKey(t, "beta", tokenObj)
	cfgKey := encodeObjectKey(t, "acme", cfgObj)
	unitKey := encodeObjectKey(t, "acme", unitObj)

	if !enc1.ShouldEncrypt(dbKey) || !enc1.ShouldEncrypt(tokenKey) {
		t.Fatalf("matcher unexpectedly skipped secret keys: db=%v token=%v", enc1.ShouldEncrypt(dbKey), enc1.ShouldEncrypt(tokenKey))
	}
	if enc1.ShouldEncrypt(cfgKey) || enc1.ShouldEncrypt(unitKey) {
		t.Fatalf("matcher unexpectedly matched non-secret keys: configmap=%v unit=%v", enc1.ShouldEncrypt(cfgKey), enc1.ShouldEncrypt(unitKey))
	}

	if _, err := stack1.client.Create(ctx, "acme", work.GroupCore, work.KindSecret, makeSecretDoc(t, "db", work.SecretSpec{
		Data:       map[string]string{"password": secretPassV1},
		BinaryData: map[string]string{"cert": certB64},
	})); err != nil {
		t.Fatalf("Create(acme/secret/db): %v", err)
	}
	if stack1.proto.Load() != 2 {
		t.Fatalf("expected HTTP/2, got HTTP/%d", stack1.proto.Load())
	}
	if _, err := stack1.client.Create(ctx, "beta", work.GroupCore, work.KindSecret, makeSecretDoc(t, "token", work.SecretSpec{
		Data: map[string]string{"apiKey": tokenVal},
	})); err != nil {
		t.Fatalf("Create(beta/secret/token): %v", err)
	}
	if _, err := stack1.client.Create(ctx, "acme", work.GroupCore, work.KindConfigMap, makeConfigMapDoc(t, "app-cfg", work.ConfigMapSpec{
		Data: map[string]string{"mode": cfgMode},
	})); err != nil {
		t.Fatalf("Create(acme/configmap/app-cfg): %v", err)
	}
	if _, err := stack1.client.Create(ctx, "acme", work.GroupWork, work.KindUnit, makeUnitDoc(t, "web-0", work.UnitSpec{
		Containers: map[string]work.ContainerSpec{
			"app": {Order: 10, Image: unitImage},
		},
	})); err != nil {
		t.Fatalf("Create(acme/unit/web-0): %v", err)
	}

	assertRawCiphertext(t, ctx, rawEtcd, prefix+dbKey, "kek-1", secretPassV1, certB64)
	assertRawCiphertext(t, ctx, rawEtcd, prefix+tokenKey, "kek-1", tokenVal)

	rawCfgDoc := assertRawPlaintext(t, ctx, rawEtcd, prefix+cfgKey)
	rawCfgSpec, err := work.DecodeConfigMapSpec(specRecord(t, rawCfgDoc))
	if err != nil || rawCfgSpec.Data["mode"] != cfgMode {
		t.Fatalf("raw etcd configmap spec = (%+v, %v), want mode=%q", rawCfgSpec, err, cfgMode)
	}
	rawUnitDoc := assertRawPlaintext(t, ctx, rawEtcd, prefix+unitKey)
	rawUnitSpec, err := work.DecodeUnitSpec(specRecord(t, rawUnitDoc))
	if err != nil || rawUnitSpec.Containers["app"].Image != unitImage {
		t.Fatalf("raw etcd unit spec = (%+v, %v), want image=%q", rawUnitSpec, err, unitImage)
	}

	gotDB, err := stack1.client.Get(ctx, "acme", dbObj, 0)
	if err != nil {
		t.Fatalf("Get(acme/secret/db): %v", err)
	}
	gotDBSpec, err := work.DecodeSecretSpec(specRecord(t, gotDB))
	if err != nil || gotDBSpec.Data["password"] != secretPassV1 || gotDBSpec.BinaryData["cert"] != certB64 {
		t.Fatalf("Get(acme/secret/db) spec = (%+v, %v), want password=%q cert=%q", gotDBSpec, err, secretPassV1, certB64)
	}
	gotToken, err := stack1.client.Get(ctx, "beta", tokenObj, 0)
	if err != nil {
		t.Fatalf("Get(beta/secret/token): %v", err)
	}
	gotTokenSpec, err := work.DecodeSecretSpec(specRecord(t, gotToken))
	if err != nil || gotTokenSpec.Data["apiKey"] != tokenVal {
		t.Fatalf("Get(beta/secret/token) spec = (%+v, %v), want apiKey=%q", gotTokenSpec, err, tokenVal)
	}

	wCtx, cancelWatch := context.WithCancel(ctx)
	defer cancelWatch()
	ws, err := stack1.client.Watch(wCtx, "acme", work.GroupCore, work.KindSecret, wire.WatchOptions{
		SendInitialEvents: true,
	})
	if err != nil {
		t.Fatalf("Watch(acme/secret): %v", err)
	}
	defer func() { _ = ws.Close() }()
	if ws.ProtoMajor() != 2 {
		t.Fatalf("WatchStream ProtoMajor = %d, want 2", ws.ProtoMajor())
	}

	sawInitialDB := false
	for {
		ev, ok := ws.Next()
		if !ok {
			t.Fatalf("watch ended during initial events: %v", ws.Err())
		}
		if ev.Type == wire.EventPut {
			if ev.Object == nil {
				t.Fatal("watch initial EventPut has nil Object")
			}
			spec, decErr := work.DecodeSecretSpec(specRecord(t, *ev.Object))
			if decErr != nil || spec.Data["password"] != secretPassV1 || spec.BinaryData["cert"] != certB64 {
				t.Fatalf("watch initial EventPut spec = (%+v, %v), want password=%q cert=%q", spec, decErr, secretPassV1, certB64)
			}
			sawInitialDB = true
		}
		if ev.Type == wire.EventBookmark && ev.InitialEventsEnd {
			break
		}
	}
	if !sawInitialDB {
		t.Fatal("watch did not emit initial plaintext EventPut for acme/secret/db")
	}

	if _, err := stack1.client.Patch(ctx, "acme", dbObj, []patch.Op{
		{Kind: patch.OpSet, Path: "spec/data/password", Value: lkal.String(secretPassV2)},
	}); err != nil {
		t.Fatalf("Patch(acme/secret/db): %v", err)
	}

	for {
		ev, ok := ws.Next()
		if !ok {
			t.Fatalf("watch ended before live Patch EventPut: %v", ws.Err())
		}
		if ev.Type != wire.EventPut {
			continue
		}
		if ev.Object == nil {
			t.Fatal("watch live EventPut has nil Object")
		}
		spec, decErr := work.DecodeSecretSpec(specRecord(t, *ev.Object))
		if decErr != nil || spec.Data["password"] != secretPassV2 || spec.BinaryData["cert"] != certB64 {
			t.Fatalf("watch live EventPut spec = (%+v, %v), want password=%q cert=%q", spec, decErr, secretPassV2, certB64)
		}
		break
	}
	cancelWatch()
	_ = ws.Close()

	assertRawCiphertext(t, ctx, rawEtcd, prefix+dbKey, "kek-1", secretPassV1, secretPassV2, certB64)

	// Stop the kek-1-only stack before writing kek-2 envelopes so rotation follows the dual-KEK phase.
	stack1.stop()

	ring2, err := cryptotest.NewLocalKeyRing("kek-2", map[string][]byte{"kek-1": k1, "kek-2": k2}, sim.NewDetRand(4))
	if err != nil {
		t.Fatalf("NewLocalKeyRing(kek-2 dual): %v", err)
	}
	t.Cleanup(ring2.Close)

	enc2, err := cryptotest.New(scopedRaw, crypto.Options{Wrapper: ring2}, sim.NewDetRand(5))
	if err != nil {
		t.Fatalf("crypto.New(enc2): %v", err)
	}
	stack2 := startWireStack(t, enc2, 6)

	if _, err := stack2.client.Get(ctx, "acme", dbObj, 0); err != nil {
		t.Fatalf("stack2 pre-reencrypt Get(acme/secret/db): %v", err)
	}

	stats, err := crypto.ReEncrypt(ctx, scopedRaw, enc2, []string{"/t/"}, 3)
	if err != nil {
		t.Fatalf("ReEncrypt: %v", err)
	}
	if stats.ReEncrypted != 2 || stats.Conflicts != 0 || stats.Skipped < 2 {
		t.Fatalf("ReEncrypt stats = %+v, want ReEncrypted=2 Conflicts=0 Skipped>=2", stats)
	}

	assertRawCiphertext(t, ctx, rawEtcd, prefix+dbKey, "kek-2", secretPassV1, secretPassV2, certB64)
	assertRawCiphertext(t, ctx, rawEtcd, prefix+tokenKey, "kek-2", tokenVal)
	_ = assertRawPlaintext(t, ctx, rawEtcd, prefix+cfgKey)
	_ = assertRawPlaintext(t, ctx, rawEtcd, prefix+unitKey)

	gotDBDual, err := stack2.client.Get(ctx, "acme", dbObj, 0)
	if err != nil {
		t.Fatalf("stack2 post-reencrypt Get(acme/secret/db): %v", err)
	}
	gotDBDualSpec, err := work.DecodeSecretSpec(specRecord(t, gotDBDual))
	if err != nil || gotDBDualSpec.Data["password"] != secretPassV2 || gotDBDualSpec.BinaryData["cert"] != certB64 {
		t.Fatalf("stack2 post-reencrypt Get spec = (%+v, %v), want password=%q cert=%q", gotDBDualSpec, err, secretPassV2, certB64)
	}
	stack2.stop()

	ring3, err := cryptotest.NewLocalKeyRing("kek-2", map[string][]byte{"kek-2": k2}, sim.NewDetRand(7))
	if err != nil {
		t.Fatalf("NewLocalKeyRing(kek-2 only): %v", err)
	}
	t.Cleanup(ring3.Close)

	enc3, err := cryptotest.New(scopedRaw, crypto.Options{Wrapper: ring3}, sim.NewDetRand(8))
	if err != nil {
		t.Fatalf("crypto.New(enc3): %v", err)
	}
	stack3 := startWireStack(t, enc3, 9)

	gotDBAfter, err := stack3.client.Get(ctx, "acme", dbObj, 0)
	if err != nil {
		t.Fatalf("stack3 Get(acme/secret/db) after drop kek-1: %v", err)
	}
	gotDBAfterSpec, err := work.DecodeSecretSpec(specRecord(t, gotDBAfter))
	if err != nil || gotDBAfterSpec.Data["password"] != secretPassV2 || gotDBAfterSpec.BinaryData["cert"] != certB64 {
		t.Fatalf("stack3 Get(acme/secret/db) spec = (%+v, %v), want password=%q cert=%q", gotDBAfterSpec, err, secretPassV2, certB64)
	}
	gotTokenAfter, err := stack3.client.Get(ctx, "beta", tokenObj, 0)
	if err != nil {
		t.Fatalf("stack3 Get(beta/secret/token) after drop kek-1: %v", err)
	}
	gotTokenAfterSpec, err := work.DecodeSecretSpec(specRecord(t, gotTokenAfter))
	if err != nil || gotTokenAfterSpec.Data["apiKey"] != tokenVal {
		t.Fatalf("stack3 Get(beta/secret/token) spec = (%+v, %v), want apiKey=%q", gotTokenAfterSpec, err, tokenVal)
	}
	gotCfgAfter, err := stack3.client.Get(ctx, "acme", cfgObj, 0)
	if err != nil {
		t.Fatalf("stack3 Get(acme/configmap/app-cfg): %v", err)
	}
	gotCfgAfterSpec, err := work.DecodeConfigMapSpec(specRecord(t, gotCfgAfter))
	if err != nil || gotCfgAfterSpec.Data["mode"] != cfgMode {
		t.Fatalf("stack3 Get(acme/configmap/app-cfg) spec = (%+v, %v), want mode=%q", gotCfgAfterSpec, err, cfgMode)
	}
	gotUnitAfter, err := stack3.client.Get(ctx, "acme", unitObj, 0)
	if err != nil {
		t.Fatalf("stack3 Get(acme/unit/web-0): %v", err)
	}
	gotUnitAfterSpec, err := work.DecodeUnitSpec(specRecord(t, gotUnitAfter))
	if err != nil || gotUnitAfterSpec.Containers["app"].Image != unitImage {
		t.Fatalf("stack3 Get(acme/unit/web-0) spec = (%+v, %v), want image=%q", gotUnitAfterSpec, err, unitImage)
	}

	w3Ctx, cancelW3 := context.WithCancel(ctx)
	defer cancelW3()
	ws3, err := stack3.client.Watch(w3Ctx, "acme", work.GroupCore, work.KindSecret, wire.WatchOptions{
		SendInitialEvents: true,
	})
	if err != nil {
		t.Fatalf("stack3 Watch(acme/secret): %v", err)
	}
	defer func() { _ = ws3.Close() }()

	sawInitialAfter := false
	for {
		ev, ok := ws3.Next()
		if !ok {
			t.Fatalf("stack3 watch ended during initial events: %v", ws3.Err())
		}
		if ev.Type == wire.EventPut {
			if ev.Object == nil {
				t.Fatal("stack3 watch initial EventPut has nil Object")
			}
			spec, decErr := work.DecodeSecretSpec(specRecord(t, *ev.Object))
			if decErr != nil || spec.Data["password"] != secretPassV2 || spec.BinaryData["cert"] != certB64 {
				t.Fatalf("stack3 watch initial EventPut spec = (%+v, %v), want password=%q cert=%q", spec, decErr, secretPassV2, certB64)
			}
			sawInitialAfter = true
		}
		if ev.Type == wire.EventBookmark && ev.InitialEventsEnd {
			break
		}
	}
	if !sawInitialAfter {
		t.Fatal("stack3 watch did not emit initial plaintext EventPut for acme/secret/db")
	}

	if _, err := stack3.client.Patch(ctx, "acme", dbObj, []patch.Op{
		{Kind: patch.OpSet, Path: "spec/data/password", Value: lkal.String(secretPassV3)},
	}); err != nil {
		t.Fatalf("stack3 Patch(acme/secret/db): %v", err)
	}
	for {
		ev, ok := ws3.Next()
		if !ok {
			t.Fatalf("stack3 watch ended before post-rotation Patch EventPut: %v", ws3.Err())
		}
		if ev.Type != wire.EventPut {
			continue
		}
		if ev.Object == nil {
			t.Fatal("stack3 watch live EventPut has nil Object")
		}
		spec, decErr := work.DecodeSecretSpec(specRecord(t, *ev.Object))
		if decErr != nil || spec.Data["password"] != secretPassV3 || spec.BinaryData["cert"] != certB64 {
			t.Fatalf("stack3 watch live EventPut spec = (%+v, %v), want password=%q cert=%q", spec, decErr, secretPassV3, certB64)
		}
		break
	}
	cancelW3()
	_ = ws3.Close()

	assertRawCiphertext(t, ctx, rawEtcd, prefix+dbKey, "kek-2", secretPassV1, secretPassV2, secretPassV3, certB64)
}
