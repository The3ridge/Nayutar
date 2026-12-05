package wire_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/LKAL"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"

	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/wire"
)

type faultInjectStore struct {
	store.Store
	mu                    sync.Mutex
	failTenantGet         error
	failAllReads          error
	failTenantTxn         error
	fenceBeforeTxn        bool
	fencedOnce            bool
	compactBeforeOwnKey   string
	compactBeforeOwnFired bool
	compactBeforeOwnErr   error
	txnCalls              atomic.Int32
}

func (s *faultInjectStore) armCompactBeforeOwnGet(key string) {
	s.mu.Lock()
	s.compactBeforeOwnKey = key
	s.compactBeforeOwnFired = false
	s.compactBeforeOwnErr = nil
	s.mu.Unlock()
}

func (s *faultInjectStore) compactBeforeOwnResult() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.compactBeforeOwnFired, s.compactBeforeOwnErr
}

func (s *faultInjectStore) setTenantGetErr(err error) {
	s.mu.Lock()
	s.failTenantGet = err
	s.mu.Unlock()
}

func (s *faultInjectStore) setAllReadsErr(err error) {
	s.mu.Lock()
	s.failAllReads = err
	s.mu.Unlock()
}

func (s *faultInjectStore) setTenantTxnErr(err error) {
	s.mu.Lock()
	s.failTenantTxn = err
	s.mu.Unlock()
}

func (s *faultInjectStore) enableFenceBeforeNextTxn() {
	s.mu.Lock()
	s.fenceBeforeTxn = true
	s.fencedOnce = false
	s.mu.Unlock()
}

func (s *faultInjectStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	s.mu.Lock()
	allErr := s.failAllReads
	tenantErr := s.failTenantGet
	doCompact := s.compactBeforeOwnKey != "" && key == s.compactBeforeOwnKey && atRev > 0 && !s.compactBeforeOwnFired
	if doCompact {
		s.compactBeforeOwnFired = true
	}
	s.mu.Unlock()
	if doCompact {
		_, rev, err := s.Store.Txn(ctx, nil, []store.Op{{
			Type:  store.OpPut,
			Key:   "/sys/compaction-race-bump",
			Value: []byte("1"),
		}})
		if err != nil {
			s.mu.Lock()
			s.compactBeforeOwnErr = err
			s.mu.Unlock()
		} else if err := s.Compact(ctx, rev); err != nil {
			s.mu.Lock()
			s.compactBeforeOwnErr = err
			s.mu.Unlock()
		}
	}
	if allErr != nil {
		return store.KV{}, 0, allErr
	}
	if tenantErr != nil && strings.HasPrefix(key, "/t/acme/") {
		return store.KV{}, 0, tenantErr
	}
	return s.Store.Get(ctx, key, atRev)
}

func (s *faultInjectStore) Range(ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error) {
	s.mu.Lock()
	allErr := s.failAllReads
	tenantErr := s.failTenantGet
	s.mu.Unlock()
	if allErr != nil {
		return nil, 0, "", allErr
	}
	if tenantErr != nil && strings.HasPrefix(prefix, "/t/acme/") {
		return nil, 0, "", tenantErr
	}
	return s.Store.Range(ctx, prefix, atRev, limit, cont)
}

func (s *faultInjectStore) CurrentRev(ctx context.Context) (store.Rev, error) {
	s.mu.Lock()
	allErr := s.failAllReads
	tenantErr := s.failTenantGet
	s.mu.Unlock()
	if allErr != nil {
		return 0, allErr
	}
	if tenantErr != nil {
		return 0, tenantErr
	}
	return s.Store.CurrentRev(ctx)
}

func (s *faultInjectStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	s.txnCalls.Add(1)
	s.mu.Lock()
	txnErr := s.failTenantTxn
	doFence := s.fenceBeforeTxn && !s.fencedOnce
	if doFence && hasTenantOp(ops) {
		s.fencedOnce = true
	} else {
		doFence = false
	}
	s.mu.Unlock()

	if doFence {
		// Mutate the tenant registration mod revision behind the already-opened fenced view.
		_, _, _ = s.Store.Txn(ctx, nil, []store.Op{{
			Type:  store.OpPut,
			Key:   "/sys/tenants/acme",
			Value: []byte(`{"$lkal":"0.1","state":{"$enum":"active"}}`),
		}})
	}
	if txnErr != nil && hasTenantOp(ops) {
		return false, 0, txnErr
	}
	return s.Store.Txn(ctx, cmps, ops)
}

func hasTenantOp(ops []store.Op) bool {
	for _, op := range ops {
		if strings.HasPrefix(op.Key, "/t/acme/") {
			return true
		}
	}
	return false
}

func versionedWorkloadDoc(name string, rev int64, payload string) lkal.Record {
	metaFields := []lkal.Field{
		fld("kind", lkal.String("workload")),
		fld("name", lkal.String(name)),
	}
	if rev > 0 {
		metaFields = append(metaFields, fld("revision", lkal.Int(rev)))
	}
	return rec(
		fld("meta", rec(metaFields...)),
		fld("spec", rec(fld("payload", lkal.String(payload)))),
	)
}

func TestWireADR0052TxnK502ExclusionsAndReadFailedAll10Entrances(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		fs := &faultInjectStore{Store: memstore.New()}
		authFn, resolver := ownershipAuthAndResolver()
		env := startTestEnv(t, envOpts{
			root:          fs,
			authFn:        authFn,
			scopeResolver: resolver,
		})
		aliceCli := clientAs(env, "alice")
		obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "workload", Name: "web"}

		// Seed a secret (so Create with a Ref hits readTargets before Txn) and an object.
		if _, err := aliceCli.Create(ctx, "acme", keyspace.CoreGroup, "secret", rec(
			fld("meta", rec(fld("kind", lkal.String("secret")), fld("name", lkal.String("db")))),
			fld("spec", rec(fld("data", lkal.String("ok")))),
		)); err != nil {
			t.Fatalf("seed secret: %v", err)
		}
		seeded, err := aliceCli.Apply(ctx, "acme", obj, rec(
			fld("meta", rec(fld("kind", lkal.String("workload")), fld("name", lkal.String("web")))),
			fld("spec", rec(
				fld("replicas", lkal.Int(2)),
				fld("payload", lkal.String("v1")),
			)),
		), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("seed workload: %v", err)
		}
		exp, err := aliceCli.Explain(ctx, "acme", obj, 0)
		if err != nil {
			t.Fatalf("seed explain: %v", err)
		}
		var payloadExpect string
		for _, lf := range exp.Leaves {
			if lf.Path.String() == "spec/payload" {
				payloadExpect = lf.Expect
				break
			}
		}

		type rawReq struct {
			name   string
			method string
			target string
			ct     string
			body   []byte
		}
		base := env.baseURL + "/t/acme/o/core/workload"
		createWithRefBody, _ := resource.Encode(rec(
			fld("meta", rec(fld("kind", lkal.String("workload")), fld("name", lkal.String("fresh-ref")))),
			fld("spec", rec(fld("secretRef", lkal.Ref{"secret", "db"}))),
		))
		createBody, _ := resource.Encode(versionedWorkloadDoc("fresh", 0, "v1"))
		updBody, _ := resource.Encode(versionedWorkloadDoc("web", 0, "v2"))
		patchBody, _ := patch.Encode([]patch.Op{{Kind: patch.OpSet, Path: "spec/replicas", Value: lkal.Int(5)}})
		applyCreateBody, _ := resource.Encode(versionedWorkloadDoc("fresh-apply", 0, "v1"))
		pruneBody, _ := resource.Encode(rec(
			fld("meta", rec(fld("kind", lkal.String("workload")), fld("name", lkal.String("web")))),
			fld("spec", rec(fld("replicas", lkal.Int(2)))),
		))
		resolveBody, _ := wire.EncodeResolveRequest(resource.ResolveOptions{
			Path:             "spec/payload",
			Expect:           payloadExpect,
			ExpectedOwnerRev: seeded.OwnerRevision,
		})
		statusBody, _ := resource.Encode(rec(
			fld("meta", rec(fld("kind", lkal.String("workload")), fld("name", lkal.String("web")))),
			fld("status", rec(fld("phase", lkal.String("Ready")))),
		))
		patchStatusBody, _ := patch.Encode([]patch.Op{{Kind: patch.OpSet, Path: "status/phase", Value: lkal.String("Ready")}})

		entrances := []rawReq{
			{"Create", http.MethodPost, base, wire.MediaTypeResource, createBody},
			{"Update", http.MethodPut, base + "/web", wire.MediaTypeResource, updBody},
			{"Patch", http.MethodPatch, base + "/web", wire.MediaTypePatch, patchBody},
			{"ApplyCreate", http.MethodPut, base + "/fresh-apply/apply", wire.MediaTypeResource, applyCreateBody},
			{"ApplyExisting", http.MethodPut, base + "/web/apply", wire.MediaTypeResource, updBody},
			{"Prune", http.MethodPost, base + "/web/prune", wire.MediaTypeResource, pruneBody},
			{"Adopt", http.MethodPost, base + "/web/adopt", wire.MediaTypeResource, resolveBody},
			{"Release", http.MethodPost, base + "/web/release", wire.MediaTypeResource, resolveBody},
			{"UpdateStatus", http.MethodPut, base + "/web/status", wire.MediaTypeResource, statusBody},
			{"PatchStatus", http.MethodPatch, base + "/web/status", wire.MediaTypePatch, patchStatusBody},
			{"Delete", http.MethodDelete, base + "/web", "", nil},
		}

		sendReq := func(r rawReq) (*http.Response, []byte, *wire.Error) {
			t.Helper()
			var bodyReader io.Reader
			if r.body != nil {
				bodyReader = bytes.NewReader(r.body)
			}
			req, err := http.NewRequestWithContext(ctx, r.method, r.target, bodyReader)
			if err != nil {
				t.Fatalf("%s NewRequest: %v", r.name, err)
			}
			req.Header.Set("Accept", wire.MediaTypeResource)
			req.Header.Set("X-Test-Actor", "alice")
			if r.ct != "" {
				req.Header.Set("Content-Type", r.ct)
			}
			resp, err := env.rawHC.Do(req)
			if err != nil {
				t.Fatalf("%s Do: %v", r.name, err)
			}
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			we, decErr := wire.DecodeError(raw)
			if decErr != nil {
				t.Fatalf("%s DecodeError(%s): %v", r.name, raw, decErr)
			}
			return resp, raw, we
		}

		// 1. Txn errors across all 10 entrances -> HTTP 503 with Code K502 and no key/cause leak.
		for _, txnErr := range []error{
			context.DeadlineExceeded,
			context.Canceled,
			rpctypes.ErrTimeout,
			rpctypes.ErrLeaderChanged,
			rpctypes.ErrTimeoutDueToConnectionLost,
		} {
			fs.setTenantTxnErr(txnErr)
			for _, ent := range entrances {
				resp, raw, we := sendReq(ent)
				if resp.StatusCode != http.StatusServiceUnavailable || we.Kind != wire.KindUnavailable || we.Code != ownership.CodeIndeterminateOutcome || we.Path != "" {
					t.Fatalf("%s(%v): status=%d err=%+v, want 503 K502", ent.name, txnErr, resp.StatusCode, we)
				}
				for _, forbidden := range []string{"/t/acme/", "o/core/", "own/core/", "etcdserver:"} {
					if bytes.Contains(raw, []byte(forbidden)) {
						t.Fatalf("%s(%v): leaked %q in %s", ent.name, txnErr, forbidden, raw)
					}
				}
			}
		}

		// 2. The 3 exclusions on Txn never become K502.
		for _, tc := range []struct {
			err        error
			wantStatus int
			wantKind   wire.ErrorKind
		}{
			{store.ErrTooLarge, http.StatusRequestEntityTooLarge, wire.KindTooLarge},
			{store.ErrInvalidArgument, http.StatusBadRequest, wire.KindBadRequest},
			{tenant.ErrFenced, http.StatusConflict, wire.KindConflict},
		} {
			fs.setTenantTxnErr(tc.err)
			for _, ent := range entrances {
				resp, _, we := sendReq(ent)
				if resp.StatusCode != tc.wantStatus || we.Kind != tc.wantKind || we.Code != "" {
					t.Fatalf("%s(excl %v): status=%d err=%+v, want %d %s without code", ent.name, tc.err, resp.StatusCode, we, tc.wantStatus, tc.wantKind)
				}
				if tc.wantKind == wire.KindConflict && wire.IsCasConflict(we) {
					t.Fatalf("%s(excl %v): must not match IsCasConflict", ent.name, tc.err)
				}
			}
		}
		fs.setTenantTxnErr(nil)

		// 3. Pre-Txn read failures across all 10 entrances + Explain + Get + List + WatchInitial -> HTTP 503 with empty Code and zero Txn calls.
		// Test BOTH tenant-prefix read failures (hitting Objects / watchcache) AND whole-cluster read outages (hitting Registry.View / Registry.Get).
		readEntrances := append([]rawReq{
			{"CreateWithRef", http.MethodPost, base, wire.MediaTypeResource, createWithRefBody},
			{"Explain", http.MethodGet, base + "/web/explain", "", nil},
			{"Get", http.MethodGet, base + "/web", "", nil},
			{"List", http.MethodGet, base, "", nil},
			{"WatchInitial", http.MethodGet, base + "?watch=true&sendInitialEvents=true", "", nil},
		}, entrances[1:]...)

		// Warm watchcache so Get/List hit watchcache's live read path.
		if _, err := aliceCli.Get(ctx, "acme", obj, 0); err != nil {
			t.Fatalf("warm watchcache Get: %v", err)
		}

		for _, mode := range []struct {
			name   string
			reqs   []rawReq
			enable func()
			reset  func()
		}{
			{
				name:   "TenantReadTimeout",
				reqs:   readEntrances,
				enable: func() { fs.setTenantGetErr(rpctypes.ErrTimeout) },
				reset:  func() { fs.setTenantGetErr(nil) },
			},
			{
				name:   "ClusterReadTimeout",
				reqs:   append([]rawReq{entrances[0]}, readEntrances...),
				enable: func() { fs.setAllReadsErr(rpctypes.ErrTimeout) },
				reset:  func() { fs.setAllReadsErr(nil) },
			},
		} {
			mode.enable()
			for _, ent := range mode.reqs {
				beforeTxns := fs.txnCalls.Load()
				resp, raw, we := sendReq(ent)
				afterTxns := fs.txnCalls.Load()
				if resp.StatusCode != http.StatusServiceUnavailable || we.Kind != wire.KindUnavailable || we.Code != "" || we.Path != "" || we.Message != "store read unavailable" {
					t.Fatalf("%s/%s: status=%d err=%+v, want 503 unavailable without code", mode.name, ent.name, resp.StatusCode, we)
				}
				if afterTxns != beforeTxns {
					t.Fatalf("%s/%s: expected 0 Txn calls, got %d", mode.name, ent.name, afterTxns-beforeTxns)
				}
				for _, forbidden := range []string{"/t/acme/", "/sys/", "o/core/", "own/core/", "etcdserver:"} {
					if bytes.Contains(raw, []byte(forbidden)) {
						t.Fatalf("%s/%s: leaked %q in %s", mode.name, ent.name, forbidden, raw)
					}
				}
			}
			mode.reset()
		}

		// 4. End-to-end Explain ?atRev= preserves ErrCompacted (410) and ErrFutureRev (422) over ErrReadFailed.
		curRev, err := fs.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = aliceCli.Explain(ctx, "acme", obj, curRev+50)
		var weFuture *wire.Error
		if !errors.As(err, &weFuture) || weFuture.Status != http.StatusUnprocessableEntity || weFuture.Kind != wire.KindUnprocessable {
			t.Fatalf("Explain(future rev) = %v, want 422 unprocessable", err)
		}
		if _, err := aliceCli.Update(ctx, "acme", obj, versionedWorkloadDoc("web", 0, "v3")); err != nil {
			t.Fatal(err)
		}
		afterRev, err := fs.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := fs.Compact(ctx, afterRev); err != nil {
			t.Fatal(err)
		}
		_, err = aliceCli.Explain(ctx, "acme", obj, curRev)
		var weGone *wire.Error
		if !errors.As(err, &weGone) || weGone.Status != http.StatusGone || weGone.Kind != wire.KindGone {
			t.Fatalf("Explain(compacted rev) = %v, want 410 gone", err)
		}
		// Explicit caller-supplied compacted/future atRev on Get, List, and fromRev on Watch also keep 410 / 422.
		// Use rev 1 (strictly below the warmed watchcache floor and compacted in memstore) so watchcache falls back to store.
		if _, err := aliceCli.Get(ctx, "acme", obj, 1); !errors.Is(err, wire.ErrGone) {
			t.Fatalf("Get(compacted rev) = %v, want 410 gone", err)
		}
		if _, err := aliceCli.Get(ctx, "acme", obj, afterRev+50); !errors.Is(err, wire.ErrUnprocessable) {
			t.Fatalf("Get(future rev) = %v, want 422 unprocessable", err)
		}
		if _, err := aliceCli.List(ctx, "acme", keyspace.CoreGroup, "workload", resource.ListOptions{AtRev: 1, Limit: 10}); !errors.Is(err, wire.ErrGone) {
			t.Fatalf("List(compacted rev) = %v, want 410 gone", err)
		}
		if _, err := aliceCli.List(ctx, "acme", keyspace.CoreGroup, "workload", resource.ListOptions{AtRev: afterRev + 50, Limit: 10}); !errors.Is(err, wire.ErrUnprocessable) {
			t.Fatalf("List(future rev) = %v, want 422 unprocessable", err)
		}
		if _, err := aliceCli.Watch(ctx, "acme", keyspace.CoreGroup, "workload", wire.WatchOptions{FromRev: 1}); !errors.Is(err, wire.ErrGone) {
			t.Fatalf("Watch(compacted fromRev) = %v, want 410 gone", err)
		}

		// 5. Internal compaction race between o/ Get and own/ Get on memstore + wire.Handler -> 503 no code (never 410).
		ownFullKey := "/t/acme/own/core/workload/web"
		expBeforeRace, err := aliceCli.Explain(ctx, "acme", obj, 0)
		if err != nil {
			t.Fatalf("Explain before race: %v", err)
		}
		var raceExpect string
		for _, lf := range expBeforeRace.Leaves {
			if lf.Path.String() == "spec/payload" {
				raceExpect = lf.Expect
				break
			}
		}
		raceResolveBody, _ := wire.EncodeResolveRequest(resource.ResolveOptions{
			Path:             "spec/payload",
			Expect:           raceExpect,
			ExpectedOwnerRev: store.Rev(expBeforeRace.OwnerRevision),
		})
		raceEntrances := []rawReq{
			{"Apply", http.MethodPut, base + "/web/apply", wire.MediaTypeResource, updBody},
			{"Update", http.MethodPut, base + "/web", wire.MediaTypeResource, updBody},
			{"Patch", http.MethodPatch, base + "/web", wire.MediaTypePatch, patchBody},
			{"Prune", http.MethodPost, base + "/web/prune", wire.MediaTypeResource, pruneBody},
			{"Adopt", http.MethodPost, base + "/web/adopt", wire.MediaTypeResource, raceResolveBody},
			{"Release", http.MethodPost, base + "/web/release", wire.MediaTypeResource, raceResolveBody},
		}
		for _, ent := range raceEntrances {
			fs.armCompactBeforeOwnGet(ownFullKey)
			beforeTxns := fs.txnCalls.Load()
			resp, _, we := sendReq(ent)
			afterTxns := fs.txnCalls.Load()
			fired, compErr := fs.compactBeforeOwnResult()
			if compErr != nil {
				t.Fatalf("compaction race %s hook err: %v", ent.name, compErr)
			}
			if !fired {
				t.Fatalf("compaction race %s did not hit own/ Get at snapRev", ent.name)
			}
			if resp.StatusCode != http.StatusServiceUnavailable || we.Kind != wire.KindUnavailable || we.Code != "" || we.Message != "store read unavailable" {
				t.Fatalf("compaction race %s: status=%d err=%+v, want 503 unavailable without code", ent.name, resp.StatusCode, we)
			}
			if afterTxns != beforeTxns {
				t.Fatalf("compaction race %s: expected 0 object Txn calls, got %d", ent.name, afterTxns-beforeTxns)
			}
		}
		fs.armCompactBeforeOwnGet("")

		// 6. Pre-Txn store.ErrTooLarge on write entrances maps to 503 no code (never 413).
		fs.setTenantGetErr(store.ErrTooLarge)
		for _, ent := range append([]rawReq{{"CreateWithRef", http.MethodPost, base, wire.MediaTypeResource, createWithRefBody}}, entrances[1:]...) {
			beforeTxns := fs.txnCalls.Load()
			resp, _, we := sendReq(ent)
			afterTxns := fs.txnCalls.Load()
			if resp.StatusCode != http.StatusServiceUnavailable || we.Kind != wire.KindUnavailable || we.Code != "" || we.Message != "store read unavailable" {
				t.Fatalf("pre-Txn ErrTooLarge %s: status=%d err=%+v, want 503 unavailable without code", ent.name, resp.StatusCode, we)
			}
			if afterTxns != beforeTxns {
				t.Fatalf("pre-Txn ErrTooLarge %s: expected 0 Txn calls, got %d", ent.name, afterTxns-beforeTxns)
			}
		}
		fs.setTenantGetErr(nil)
	})
}

func TestWireADR0052VersionedAbsentAndCreateOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		authFn, resolver := ownershipAuthAndResolver()
		env := startTestEnv(t, envOpts{
			authFn:        authFn,
			scopeResolver: resolver,
		})
		aliceCli := clientAs(env, "alice")
		bobCli := clientAs(env, "bob")

		absentObj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "workload", Name: "absent"}
		versionedAbsent := versionedWorkloadDoc("absent", 7, "v1")

		// D2: Versioned Apply and Prune on absent target -> 409 KindCasConflict (was 403 / 404).
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"Apply", func() error {
				_, e := aliceCli.Apply(ctx, "acme", absentObj, versionedAbsent, resource.ApplyOptions{})
				return e
			}()},
			{"Prune", func() error {
				_, e := aliceCli.Prune(ctx, "acme", absentObj, versionedAbsent, resource.ApplyOptions{})
				return e
			}()},
		} {
			var we *wire.Error
			if !errors.As(tc.err, &we) || we.Status != http.StatusConflict || we.Kind != wire.KindCasConflict || we.Code != "" || we.Path != "meta/revision" || !wire.IsCasConflict(tc.err) {
				t.Fatalf("%s(versioned absent) = %v, want 409 casConflict at meta/revision", tc.name, tc.err)
			}
		}

		// Non-regression: unversioned Prune -> 404; Create with meta/revision -> 403; UpdateStatus/PatchStatus/Delete -> 404.
		if _, err := aliceCli.Prune(ctx, "acme", absentObj, versionedWorkloadDoc("absent", 0, "v1"), resource.ApplyOptions{}); !errors.Is(err, wire.ErrNotFound) {
			t.Fatalf("Prune(unversioned absent) = %v, want 404", err)
		}
		if _, err := aliceCli.Create(ctx, "acme", keyspace.CoreGroup, "workload", versionedAbsent); !errors.Is(err, wire.ErrForbidden) {
			t.Fatalf("Create(with meta/revision) = %v, want 403", err)
		}
		if _, err := aliceCli.UpdateStatus(ctx, "acme", absentObj, rec(
			fld("meta", rec(fld("kind", lkal.String("workload")), fld("name", lkal.String("absent")), fld("revision", lkal.Int(7)))),
			fld("status", rec(fld("phase", lkal.String("Ready")))),
		)); !errors.Is(err, wire.ErrNotFound) {
			t.Fatalf("UpdateStatus(absent) = %v, want 404", err)
		}
		if _, err := aliceCli.PatchStatus(ctx, "acme", absentObj, []patch.Op{{Kind: patch.OpSet, Path: "status/phase", Value: lkal.String("Ready")}}); !errors.Is(err, wire.ErrNotFound) {
			t.Fatalf("PatchStatus(absent) = %v, want 404", err)
		}
		if err := aliceCli.Delete(ctx, "acme", absentObj, 7); !errors.Is(err, wire.ErrNotFound) {
			t.Fatalf("Delete(absent) = %v, want 404", err)
		}

		// D3: Client.Apply with CreateOnly: true creates absent object (201 Created).
		onceObj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "workload", Name: "once"}
		res1, err := aliceCli.Apply(ctx, "acme", onceObj, versionedWorkloadDoc("once", 0, "v1"), resource.ApplyOptions{CreateOnly: true})
		if err != nil {
			t.Fatalf("Apply(CreateOnly, absent): %v", err)
		}
		if !res1.Created || res1.OwnerRevision < 1 {
			t.Fatalf("Apply(CreateOnly, absent) = (created=%v ownerRev=%d)", res1.Created, res1.OwnerRevision)
		}

		// D3: Client.Apply with CreateOnly: true on existing object returns 409 casConflict for same and different actors.
		for _, tc := range []struct {
			name string
			cli  *wire.Client
		}{
			{"same_actor", aliceCli},
			{"different_actor", bobCli},
		} {
			_, err := tc.cli.Apply(ctx, "acme", onceObj, versionedWorkloadDoc("once", 0, "overwrite"), resource.ApplyOptions{CreateOnly: true})
			var we *wire.Error
			if !errors.As(err, &we) || we.Status != http.StatusConflict || we.Kind != wire.KindCasConflict || we.Code != "" || !wire.IsCasConflict(err) {
				t.Fatalf("Apply(CreateOnly, existing, %s) = %v, want 409 casConflict", tc.name, err)
			}
		}

		// Verify original payload was not overwritten.
		got, err := aliceCli.Get(ctx, "acme", onceObj, 0)
		if err != nil {
			t.Fatalf("Get(once): %v", err)
		}
		gotSpec, _ := getRecord(got, "spec")
		if v := getString(gotSpec, "payload"); v != "v1" {
			t.Fatalf("payload = %q, want v1", v)
		}

		// D3: Mutual exclusion with meta/revision via client -> 400 Bad Request (K101).
		_, err = aliceCli.Apply(ctx, "acme", absentObj, versionedWorkloadDoc("absent", 5, "v1"), resource.ApplyOptions{CreateOnly: true})
		var we400 *wire.Error
		if !errors.As(err, &we400) || we400.Status != http.StatusBadRequest || we400.Kind != wire.KindBadRequest || we400.Code != ownership.CodeInvalidInput {
			t.Fatalf("Apply(CreateOnly + meta/revision) = %v, want 400 K101", err)
		}

		// D3: Prune with CreateOnly via client -> 400 Bad Request.
		_, err = aliceCli.Prune(ctx, "acme", onceObj, versionedWorkloadDoc("once", 0, "v1"), resource.ApplyOptions{CreateOnly: true})
		we400 = nil
		if !errors.As(err, &we400) || we400.Status != http.StatusBadRequest || we400.Kind != wire.KindBadRequest {
			t.Fatalf("Prune(CreateOnly) = %v, want 400 badRequest", err)
		}

		// Raw HTTP query parameter checks for createOnly on /apply and /prune.
		baseOnce := env.baseURL + "/t/acme/o/core/workload/once"
		docBytes, _ := resource.Encode(versionedWorkloadDoc("once", 0, "v2"))
		doRaw := func(method, target string, body []byte) (*http.Response, []byte) {
			t.Helper()
			req, reqErr := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
			if reqErr != nil {
				t.Fatalf("NewRequest: %v", reqErr)
			}
			req.Header.Set("Accept", wire.MediaTypeResource)
			req.Header.Set("Content-Type", wire.MediaTypeResource)
			req.Header.Set("X-Test-Actor", "alice")
			resp, doErr := env.rawHC.Do(req)
			if doErr != nil {
				t.Fatalf("Do(%s %s): %v", method, target, doErr)
			}
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			assertSecurityHeaders(t, resp.Header)
			return resp, raw
		}

		// ?createOnly=false on existing object -> 200 OK upsert!
		resp, raw := doRaw(http.MethodPut, baseOnce+"/apply?createOnly=false", docBytes)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT /apply?createOnly=false status = %d (%s), want 200", resp.StatusCode, raw)
		}
		// ?createOnly=false combined with expect/ownerRev is allowed (not mutually exclusive).
		expAfter, err := aliceCli.Explain(ctx, "acme", onceObj, 0)
		if err != nil {
			t.Fatal(err)
		}
		resp, raw = doRaw(http.MethodPut, baseOnce+"/apply?createOnly=false&expect="+expAfter.Expect, docBytes)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT /apply?createOnly=false&expect=... status = %d (%s), want 200", resp.StatusCode, raw)
		}

		// Invalid createOnly values, mutual exclusion with expect/ownerRev, and createOnly on /prune -> 400.
		for _, tc := range []struct {
			method string
			url    string
		}{
			{http.MethodPut, baseOnce + "/apply?createOnly=1"},
			{http.MethodPut, baseOnce + "/apply?createOnly=yes"},
			{http.MethodPut, baseOnce + "/apply?createOnly="},
			{http.MethodPut, baseOnce + "/apply?createOnly=true&expect=tok"},
			{http.MethodPut, baseOnce + "/apply?createOnly=true&ownerRev=1"},
			{http.MethodPost, baseOnce + "/prune?createOnly=true"},
			{http.MethodPost, baseOnce + "/prune?createOnly=false"},
		} {
			resp, raw := doRaw(tc.method, tc.url, docBytes)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("%s %s status = %d (%s), want 400", tc.method, tc.url, resp.StatusCode, raw)
			}
		}
	})
}

func TestWireADR0051ErrorMappingsK202K204AndTenantFenced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		fs := &faultInjectStore{Store: memstore.New()}
		authFn, resolver := ownershipAuthAndResolver()
		env := startTestEnv(t, envOpts{
			root:          fs,
			authFn:        authFn,
			scopeResolver: resolver,
		})
		aliceCli := clientAs(env, "alice")
		bobCli := clientAs(env, "bob")

		obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "workload", Name: "conflicts"}
		res, err := aliceCli.Apply(ctx, "acme", obj, versionedWorkloadDoc("conflicts", 0, "v1"), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("seed Apply: %v", err)
		}

		// 1. K204 (MigrationRequired): Alice declares record under retired self-Created scalar spec/payload -> 409 KindConflict (NOT KindCasConflict).
		recordUnderScalar := rec(
			fld("meta", rec(fld("kind", lkal.String("workload")), fld("name", lkal.String("conflicts")))),
			fld("spec", rec(fld("payload", rec(fld("sub", lkal.String("x")))))),
		)
		_, err = aliceCli.Apply(ctx, "acme", obj, recordUnderScalar, resource.ApplyOptions{})
		var we204 *wire.Error
		if !errors.As(err, &we204) || we204.Status != http.StatusConflict || we204.Kind != wire.KindConflict || we204.Code != ownership.CodeMigrationRequired || !errors.Is(err, wire.ErrConflict) || wire.IsCasConflict(err) || len(we204.Diagnostics) == 0 {
			t.Fatalf("K204 over wire = %v, want 409 KindConflict code=K204 with diagnostics", err)
		}

		// 2. K202 (StructureConflict): Alice releases spec/payload -> unowned scalar; Bob declares record under spec/payload -> 409 KindConflict (NOT KindCasConflict).
		exp, err := aliceCli.Explain(ctx, "acme", obj, 0)
		if err != nil {
			t.Fatalf("Explain: %v", err)
		}
		var payloadExpect string
		for _, lf := range exp.Leaves {
			if lf.Path.String() == "spec/payload" {
				payloadExpect = lf.Expect
				break
			}
		}
		if _, err := aliceCli.Release(ctx, "acme", obj, resource.ResolveOptions{
			Path:             "spec/payload",
			Expect:           payloadExpect,
			ExpectedOwnerRev: res.OwnerRevision,
		}); err != nil {
			t.Fatalf("Release: %v", err)
		}
		_, err = bobCli.Apply(ctx, "acme", obj, recordUnderScalar, resource.ApplyOptions{})
		var we202 *wire.Error
		if !errors.As(err, &we202) || we202.Status != http.StatusConflict || we202.Kind != wire.KindConflict || we202.Code != ownership.CodeStructureConflict || !errors.Is(err, wire.ErrConflict) || wire.IsCasConflict(err) || len(we202.Diagnostics) == 0 {
			t.Fatalf("K202 over wire = %v, want 409 KindConflict code=K202 with diagnostics", err)
		}

		// 3. tenant.ErrFenced: tenant registration changes between Registry.View and Txn -> 409 KindConflict without code (NOT KindCasConflict).
		fs.enableFenceBeforeNextTxn()
		fencedObj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "workload", Name: "fenced"}
		_, err = aliceCli.Apply(ctx, "acme", fencedObj, versionedWorkloadDoc("fenced", 0, "v1"), resource.ApplyOptions{})
		var weFenced *wire.Error
		if !errors.As(err, &weFenced) || weFenced.Status != http.StatusConflict || weFenced.Kind != wire.KindConflict || weFenced.Code != "" || !errors.Is(err, wire.ErrConflict) || wire.IsCasConflict(err) {
			t.Fatalf("tenant.ErrFenced over wire = %v, want 409 KindConflict without code", err)
		}
	})
}
