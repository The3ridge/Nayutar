package wire_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/wire"
)

const fenceTermPath = "/sys/leaders/reconciler/term"

func putTerm(t *testing.T, root store.Store, role leader.Role, state leader.State) int64 {
	t.Helper()
	key, err := leader.TermKey(role)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := leader.EncodeTerm(leader.TermRecord{Holder: "r1", Principal: "spiffe://nayutar.local/controller/workload", TermSeq: 1, State: state})
	if err != nil {
		t.Fatal(err)
	}
	ok, rev, err := root.Txn(context.Background(), nil, []store.Op{{Type: store.OpPut, Key: key, Value: raw}})
	if err != nil || !ok {
		t.Fatalf("put term: (%t, %v)", ok, err)
	}
	return int64(rev)
}

// raceStore bumps the term key right before the next object Txn, after the header check passed.
type raceStore struct {
	store.Store
	t        *testing.T
	armTxn   atomic.Bool
	failGet  atomic.Bool
	failNext atomic.Bool
	bumpRev  atomic.Int64
	txnCalls atomic.Int64
}

func (s *raceStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	if s.armTxn.CompareAndSwap(true, false) {
		s.bumpRev.Store(putTerm(s.t, s.Store, leader.RoleReconciler, leader.StateActive))
		if s.failNext.Load() {
			s.failGet.Store(true)
		}
	}
	s.txnCalls.Add(1)
	return s.Store.Txn(ctx, cmps, ops)
}

func (s *raceStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	if key == fenceTermPath && s.failGet.Load() {
		return store.KV{}, 0, errors.New("quorum lost")
	}
	return s.Store.Get(ctx, key, atRev)
}

func startFenceEnv(t *testing.T) (*testEnv, *raceStore, int64) {
	t.Helper()
	rs := &raceStore{Store: memstore.New(), t: t}
	term := putTerm(t, rs.Store, leader.RoleReconciler, leader.StateActive)
	env := startTestEnv(t, envOpts{
		root: rs,
		authFn: func(*http.Request) (identity.Principal, error) {
			return identity.Principal{Type: "Controller", ID: "workload"}, nil
		},
		scopeResolver: func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
			actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
			if err != nil {
				return "", ownership.Scope{}, err
			}
			return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
		},
		leaderTermSource: wire.LeaderTermSourceFunc(func(context.Context, identity.Principal) (leader.Role, int64, error) {
			return leader.RoleReconciler, term, nil
		}),
	})
	env.client.LeaderTerm = func() int64 { return term }
	return env, rs, term
}

func assertStaleTerm(t *testing.T, err error) {
	t.Helper()
	var we *wire.Error
	if !errors.As(err, &we) || we.Status != http.StatusPreconditionFailed || we.Kind != wire.KindStaleTerm ||
		we.Code != "" || we.Path != fenceTermPath || we.Message != "leader term is stale" || !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("err = %#v (%v), want 412 staleTerm path %s no code", we, err, fenceTermPath)
	}
}

func TestTermFenceRaceAllWriteEntries(t *testing.T) {
	obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "workload", Name: "web"}
	statusRec := func(r lkal.Record) lkal.Record {
		return rec(fld("meta", mustRecord(t, r, "meta")), fld("status", rec(fld("readyReplicas", lkal.Int(1)))))
	}
	resolveOpts := func(ctx context.Context, c *wire.Client) resource.ResolveOptions {
		exp, err := c.Explain(ctx, "acme", obj, 0)
		if err != nil {
			t.Fatalf("Explain: %v", err)
		}
		var leafExpect string
		for _, lf := range exp.Leaves {
			if lf.Path.String() == "spec/replicas" {
				leafExpect = lf.Expect
			}
		}
		return resource.ResolveOptions{
			Path:             "spec/replicas",
			Expect:           leafExpect,
			ExpectedOwnerRev: store.Rev(exp.OwnerRevision),
		}
	}
	entries := []struct {
		name string
		seed func(ctx context.Context, c *wire.Client)
		call func(ctx context.Context, c *wire.Client, cur lkal.Record) error
	}{
		{"Create", nil, func(ctx context.Context, c *wire.Client, _ lkal.Record) error {
			_, err := c.Create(ctx, "acme", keyspace.CoreGroup, "workload", workloadCandidate("other", 1))
			return err
		}},
		{"Update", nil, func(ctx context.Context, c *wire.Client, cur lkal.Record) error {
			_, err := c.Update(ctx, "acme", obj, rec(fld("meta", mustRecord(t, cur, "meta")), fld("spec", rec(fld("replicas", lkal.Int(5))))))
			return err
		}},
		{"Patch", nil, func(ctx context.Context, c *wire.Client, _ lkal.Record) error {
			_, err := c.Patch(ctx, "acme", obj, []patch.Op{{Kind: patch.OpSet, Path: "spec/replicas", Value: lkal.Int(5)}})
			return err
		}},
		{"Delete", nil, func(ctx context.Context, c *wire.Client, _ lkal.Record) error {
			return c.Delete(ctx, "acme", obj, 0)
		}},
		{"UpdateStatus", nil, func(ctx context.Context, c *wire.Client, cur lkal.Record) error {
			_, err := c.UpdateStatus(ctx, "acme", obj, statusRec(cur))
			return err
		}},
		{"PatchStatus", nil, func(ctx context.Context, c *wire.Client, _ lkal.Record) error {
			_, err := c.PatchStatus(ctx, "acme", obj, []patch.Op{{Kind: patch.OpSet, Path: "status/readyReplicas", Value: lkal.Int(1)}})
			return err
		}},
		{"Apply", nil, func(ctx context.Context, c *wire.Client, _ lkal.Record) error {
			_, err := c.Apply(ctx, "acme", obj, workloadCandidate("web", 5), resource.ApplyOptions{})
			return err
		}},
		{"ApplyExact", nil, func(ctx context.Context, c *wire.Client, _ lkal.Record) error {
			_, err := c.ApplyExact(ctx, "acme", obj, workloadCandidate("web", 5), resource.ApplyOptions{})
			return err
		}},
		{"Prune", func(ctx context.Context, c *wire.Client) {
			if _, err := c.Apply(ctx, "acme", obj, workloadCandidate("web", 1), resource.ApplyOptions{}); err != nil {
				t.Fatalf("seed Apply: %v", err)
			}
		}, func(ctx context.Context, c *wire.Client, _ lkal.Record) error {
			decl := rec(fld("meta", rec(fld("kind", lkal.String("workload")), fld("name", lkal.String("web")))))
			_, err := c.Prune(ctx, "acme", obj, decl, resource.ApplyOptions{})
			return err
		}},
		{"Adopt", func(ctx context.Context, c *wire.Client) {
			if _, err := c.Release(ctx, "acme", obj, resolveOpts(ctx, c)); err != nil {
				t.Fatalf("seed Release: %v", err)
			}
		}, func(ctx context.Context, c *wire.Client, _ lkal.Record) error {
			_, err := c.Adopt(ctx, "acme", obj, resolveOpts(ctx, c))
			return err
		}},
		{"Release", nil, func(ctx context.Context, c *wire.Client, _ lkal.Record) error {
			_, err := c.Release(ctx, "acme", obj, resolveOpts(ctx, c))
			return err
		}},
	}
	for _, e := range entries {
		t.Run(e.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				env, rs, _ := startFenceEnv(t)
				ctx := context.Background()
				cur, err := env.client.Create(ctx, "acme", keyspace.CoreGroup, "workload", workloadCandidate("web", 1))
				if err != nil {
					t.Fatalf("seed Create: %v", err)
				}
				if e.seed != nil {
					e.seed(ctx, env.client)
				}
				rs.armTxn.Store(true)
				callsBefore := rs.txnCalls.Load()
				err = e.call(ctx, env.client, cur)
				assertStaleTerm(t, err)
				if rs.txnCalls.Load() == callsBefore {
					t.Fatalf("%s returned before any Txn; the race was not exercised", e.name)
				}
				now, err := rs.CurrentRev(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if int64(now) != rs.bumpRev.Load() {
					t.Fatalf("%s wrote after the term bump: current rev %d, bump rev %d", e.name, now, rs.bumpRev.Load())
				}
			})
		})
	}
}

func TestTermFenceNoOpPath(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		env, rs, _ := startFenceEnv(t)
		ctx := context.Background()
		obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "workload", Name: "web"}
		if _, err := env.client.Apply(ctx, "acme", obj, workloadCandidate("web", 1), resource.ApplyOptions{}); err != nil {
			t.Fatalf("first Apply: %v", err)
		}
		before, _ := rs.CurrentRev(ctx)
		calls := rs.txnCalls.Load()
		if _, err := env.client.Apply(ctx, "acme", obj, workloadCandidate("web", 1), resource.ApplyOptions{}); err != nil {
			t.Fatalf("no-op Apply with active term = %v, want nil (no false 412)", err)
		}
		after, _ := rs.CurrentRev(ctx)
		if after != before || rs.txnCalls.Load() != calls {
			t.Fatalf("no-op Apply wrote: rev %d -> %d, txns %d -> %d", before, after, calls, rs.txnCalls.Load())
		}
		bump := putTerm(t, rs.Store, leader.RoleReconciler, leader.StateActive)
		_, err := env.client.Apply(ctx, "acme", obj, workloadCandidate("web", 1), resource.ApplyOptions{})
		assertStaleTerm(t, err)
		if now, _ := rs.CurrentRev(ctx); int64(now) != bump {
			t.Fatalf("stale no-op Apply wrote: rev %d, bump %d", now, bump)
		}
		vacant := putTerm(t, rs.Store, leader.RoleReconciler, leader.StateVacant)
		env.client.LeaderTerm = func() int64 { return vacant }
		_, err = env.client.Apply(ctx, "acme", obj, workloadCandidate("web", 1), resource.ApplyOptions{})
		var we *wire.Error
		if !errors.As(err, &we) || we.Status != http.StatusPreconditionFailed || we.Kind != wire.KindStaleTerm {
			t.Fatalf("vacant term Apply = %v, want 412 staleTerm", err)
		}
	})
}

func TestTermFenceReadFailureAfterFailedTxnIs503(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		env, rs, _ := startFenceEnv(t)
		ctx := context.Background()
		rs.failNext.Store(true)
		rs.armTxn.Store(true)
		_, err := env.client.Create(ctx, "acme", keyspace.CoreGroup, "workload", workloadCandidate("web", 1))
		var we *wire.Error
		if !errors.As(err, &we) || we.Status != http.StatusServiceUnavailable || we.Code != "" || errors.Is(err, leader.ErrStaleTerm) {
			t.Fatalf("read failure after failed Txn = %#v (%v), want 503 no code", we, err)
		}
		if now, _ := rs.CurrentRev(ctx); int64(now) != rs.bumpRev.Load() {
			t.Fatalf("wrote after the term bump: rev %d, bump %d", now, rs.bumpRev.Load())
		}
	})
}

func TestTermFenceReadFailureIs503(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		env, rs, term := startFenceEnv(t)
		ctx := context.Background()
		rs.failGet.Store(true)
		before, _ := rs.CurrentRev(ctx)
		_, err := env.client.Create(ctx, "acme", keyspace.CoreGroup, "workload", workloadCandidate("web", 1))
		var we *wire.Error
		if !errors.As(err, &we) || we.Status != http.StatusServiceUnavailable || we.Code != "" || errors.Is(err, leader.ErrStaleTerm) {
			t.Fatalf("fence read failure = %#v (%v), want 503 no code, term %s", we, err, strconv.FormatInt(term, 10))
		}
		if after, _ := rs.CurrentRev(ctx); after != before {
			t.Fatalf("fence read failure wrote: rev %d -> %d", before, after)
		}
	})
}

func putTermErr(root store.Store, role leader.Role, state leader.State) (int64, error) {
	key, err := leader.TermKey(role)
	if err != nil {
		return 0, err
	}
	raw, err := leader.EncodeTerm(leader.TermRecord{Holder: "r1", Principal: "spiffe://nayutar.local/controller/workload", TermSeq: 1, State: state})
	if err != nil {
		return 0, err
	}
	ok, rev, err := root.Txn(context.Background(), nil, []store.Op{{Type: store.OpPut, Key: key, Value: raw}})
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, errors.New("put term txn did not commit")
	}
	return int64(rev), nil
}

type casConflictThenTakeoverStore struct {
	store.Store
	conflictKey              string
	armConflict              atomic.Bool
	conflictObserved         atomic.Bool
	awaitVerify              atomic.Bool
	verifyObserved           atomic.Bool
	armTakeoverOnTenantCheck atomic.Bool
	takeoverRev              atomic.Int64
	termGetsAfterTakeover    atomic.Int64

	mu      sync.Mutex
	hookErr error
}

func (s *casConflictThenTakeoverStore) recordErr(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	if s.hookErr == nil {
		s.hookErr = err
	}
	s.mu.Unlock()
}

func (s *casConflictThenTakeoverStore) err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hookErr
}

func (s *casConflictThenTakeoverStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	if s.armConflict.CompareAndSwap(true, false) {
		kv, _, err := s.Store.Get(ctx, s.conflictKey, 0)
		if err != nil {
			s.recordErr(fmt.Errorf("get conflict key %s: %w", s.conflictKey, err))
			return false, 0, err
		}
		ok, _, err := s.Store.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: s.conflictKey, Value: kv.Value}})
		if err != nil || !ok {
			s.recordErr(fmt.Errorf("bump conflict key %s: ok=%t err=%v", s.conflictKey, ok, err))
			return false, 0, err
		}
		ok, rev, err := s.Store.Txn(ctx, cmps, ops)
		if err == nil && !ok {
			s.conflictObserved.Store(true)
			s.awaitVerify.Store(true)
		}
		return ok, rev, err
	}
	return s.Store.Txn(ctx, cmps, ops)
}

func (s *casConflictThenTakeoverStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	if key == fenceTermPath && s.takeoverRev.Load() > 0 {
		s.termGetsAfterTakeover.Add(1)
	}
	if key == fenceTermPath && s.awaitVerify.CompareAndSwap(true, false) {
		kv, rev, err := s.Store.Get(ctx, key, atRev)
		s.verifyObserved.Store(true)
		s.armTakeoverOnTenantCheck.Store(true)
		return kv, rev, err
	}
	if key == "/sys/tenants/acme" && s.armTakeoverOnTenantCheck.CompareAndSwap(true, false) {
		rev, err := putTermErr(s.Store, leader.RoleReconciler, leader.StateActive)
		if err != nil {
			s.recordErr(err)
		} else {
			s.takeoverRev.Store(rev)
		}
	}
	return s.Store.Get(ctx, key, atRev)
}

func TestTermFenceCASConflictVerifiedBeforeTakeoverIs409(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		raw := memstore.New()
		obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "workload", Name: "web"}
		objKey, err := (keyspace.Key{Family: keyspace.FamilyObject, Tenant: "acme", Object: obj}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		st := &casConflictThenTakeoverStore{Store: raw, conflictKey: objKey}
		term := putTerm(t, raw, leader.RoleReconciler, leader.StateActive)
		env := startTestEnv(t, controllerEnvOpts(st, func() int64 { return term }))
		env.client.LeaderTerm = func() int64 { return term }
		ctx := context.Background()

		cur, err := env.client.Create(ctx, "acme", keyspace.CoreGroup, "workload", workloadCandidate("web", 1))
		if err != nil {
			t.Fatalf("seed Create: %v", err)
		}

		st.armConflict.Store(true)
		_, err = env.client.Update(ctx, "acme", obj, rec(fld("meta", mustRecord(t, cur, "meta")), fld("spec", rec(fld("replicas", lkal.Int(5))))))
		if hookErr := st.err(); hookErr != nil {
			t.Fatalf("store hook error: %v", hookErr)
		}
		if !st.conflictObserved.Load() {
			t.Fatal("expected conflicting Txn to fail caller Cmp with ok=false")
		}
		if !st.verifyObserved.Load() {
			t.Fatal("expected post-Txn term verify read while term was still active")
		}
		if st.takeoverRev.Load() <= term {
			t.Fatalf("takeoverRev = %d, want > %d", st.takeoverRev.Load(), term)
		}
		if st.termGetsAfterTakeover.Load() != 0 {
			t.Fatalf("termGetsAfterTakeover = %d, want 0", st.termGetsAfterTakeover.Load())
		}
		var we *wire.Error
		if !errors.As(err, &we) || we.Status != http.StatusConflict || we.Kind != wire.KindCasConflict ||
			we.Code != "" || !wire.IsCasConflict(err) || errors.Is(err, leader.ErrStaleTerm) || wire.IsStaleTerm(err) {
			t.Fatalf("err = %#v (%v), want 409 casConflict without code and not staleTerm", we, err)
		}
	})
}

type txnErrorStore struct {
	store.Store
	arm      atomic.Bool
	txnCalls atomic.Int64
	onTxn    func(ctx context.Context) error
}

func (s *txnErrorStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	s.txnCalls.Add(1)
	if s.arm.CompareAndSwap(true, false) {
		return false, 0, s.onTxn(ctx)
	}
	return s.Store.Txn(ctx, cmps, ops)
}

func TestTermFenceKnownUnappliedTxnErrorsWire(t *testing.T) {
	causes := []struct {
		name       string
		err        error
		wantStatus int
		wantKind   wire.ErrorKind
	}{
		{name: "ErrTooLarge", err: store.ErrTooLarge, wantStatus: http.StatusRequestEntityTooLarge, wantKind: wire.KindTooLarge},
		{name: "ErrInvalidArgument", err: store.ErrInvalidArgument, wantStatus: http.StatusBadRequest, wantKind: wire.KindBadRequest},
	}
	modes := []string{"Active", "DeposedTakeover", "Resigned"}
	for _, cause := range causes {
		for _, mode := range modes {
			t.Run(cause.name+"/"+mode, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx := context.Background()
					raw := memstore.New()
					coord := leader.NewCoordinator(raw, sim.NewFakeClock(sim.DefaultEpoch))
					lease, err := coord.Acquire(ctx, leader.RoleReconciler, "r1", "spiffe://nayutar.local/controller/workload", 15000, 0, 0)
					if err != nil {
						t.Fatalf("Acquire: %v", err)
					}
					term := lease.TermModRev

					var deposeRev atomic.Int64
					var deposeErr atomic.Pointer[error]
					st := &txnErrorStore{
						Store: raw,
						onTxn: func(callCtx context.Context) error {
							switch mode {
							case "DeposedTakeover":
								rev, err := putTermErr(raw, leader.RoleReconciler, leader.StateActive)
								if err != nil {
									deposeErr.Store(&err)
								} else {
									deposeRev.Store(rev)
								}
							case "Resigned":
								rev, err := coord.Resign(callCtx, lease)
								if err != nil {
									deposeErr.Store(&err)
								} else {
									deposeRev.Store(rev)
								}
							}
							return cause.err
						},
					}
					env := startTestEnv(t, controllerEnvOpts(st, func() int64 { return term }))
					env.client.LeaderTerm = func() int64 { return term }

					revBefore, err := raw.CurrentRev(ctx)
					if err != nil {
						t.Fatal(err)
					}
					callsBefore := st.txnCalls.Load()
					st.arm.Store(true)
					_, err = env.client.Create(ctx, "acme", keyspace.CoreGroup, "workload", workloadCandidate("web", 1))
					if p := deposeErr.Load(); p != nil {
						t.Fatalf("depose failed: %v", *p)
					}
					if st.txnCalls.Load() != callsBefore+1 {
						t.Fatalf("txnCalls = %d, want %d", st.txnCalls.Load(), callsBefore+1)
					}
					revAfter, errRev := raw.CurrentRev(ctx)
					if errRev != nil {
						t.Fatal(errRev)
					}
					if mode == "Active" {
						var we *wire.Error
						if !errors.As(err, &we) || we.Status != cause.wantStatus || we.Kind != cause.wantKind ||
							we.Code != "" || errors.Is(err, leader.ErrStaleTerm) || wire.IsStaleTerm(err) {
							t.Fatalf("active %s err = %#v (%v), want %d %s no code", cause.name, we, err, cause.wantStatus, cause.wantKind)
						}
						if revAfter != revBefore {
							t.Fatalf("active %s wrote: rev %d -> %d", cause.name, revBefore, revAfter)
						}
						return
					}
					assertStaleTerm(t, err)
					if int64(revAfter) != deposeRev.Load() || deposeRev.Load() <= term {
						t.Fatalf("%s revAfter=%d deposeRev=%d term=%d", mode, revAfter, deposeRev.Load(), term)
					}
					if mode == "Resigned" {
						snap, snapErr := coord.Get(ctx, leader.RoleReconciler)
						if snapErr != nil || !snap.Exists || snap.Term.State != leader.StateVacant {
							t.Fatalf("after Resign: snap=%+v err=%v, want StateVacant", snap, snapErr)
						}
					}
				})
			})
		}
	}
}

func TestTermFenceUnknownTxnErrorPreservesK502WhenDeposed(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		resign bool
	}{
		{name: "TimeoutAfterTakeover", err: errors.New("timeout")},
		{name: "TimeoutAfterResign", err: errors.New("timeout"), resign: true},
		{name: "DeadlineExceededAfterTakeover", err: context.DeadlineExceeded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := context.Background()
				raw := memstore.New()
				coord := leader.NewCoordinator(raw, sim.NewFakeClock(sim.DefaultEpoch))
				lease, err := coord.Acquire(ctx, leader.RoleReconciler, "r1", "spiffe://nayutar.local/controller/workload", 15000, 0, 0)
				if err != nil {
					t.Fatalf("Acquire: %v", err)
				}
				term := lease.TermModRev

				var deposeRev atomic.Int64
				var deposeErr atomic.Pointer[error]
				st := &txnErrorStore{
					Store: raw,
					onTxn: func(callCtx context.Context) error {
						var (
							rev int64
							err error
						)
						if tc.resign {
							rev, err = coord.Resign(callCtx, lease)
						} else {
							rev, err = putTermErr(raw, leader.RoleReconciler, leader.StateActive)
						}
						if err != nil {
							deposeErr.Store(&err)
						} else {
							deposeRev.Store(rev)
						}
						return tc.err
					},
				}
				env := startTestEnv(t, controllerEnvOpts(st, func() int64 { return term }))
				env.client.LeaderTerm = func() int64 { return term }

				callsBefore := st.txnCalls.Load()
				st.arm.Store(true)
				_, err = env.client.Create(ctx, "acme", keyspace.CoreGroup, "workload", workloadCandidate("web", 1))
				if p := deposeErr.Load(); p != nil {
					t.Fatalf("depose failed: %v", *p)
				}
				if st.txnCalls.Load() != callsBefore+1 {
					t.Fatalf("txnCalls = %d, want %d", st.txnCalls.Load(), callsBefore+1)
				}
				if deposeRev.Load() <= term {
					t.Fatalf("deposeRev = %d, want > %d", deposeRev.Load(), term)
				}
				var we *wire.Error
				if !errors.As(err, &we) || we.Status != http.StatusServiceUnavailable || we.Kind != wire.KindUnavailable ||
					we.Code != ownership.CodeIndeterminateOutcome || errors.Is(err, leader.ErrStaleTerm) || wire.IsStaleTerm(err) {
					t.Fatalf("unknown Txn error when deposed = %#v (%v), want 503 unavailable with code %s and not 412", we, err, ownership.CodeIndeterminateOutcome)
				}
				revAfter, errRev := raw.CurrentRev(ctx)
				if errRev != nil {
					t.Fatal(errRev)
				}
				if int64(revAfter) != deposeRev.Load() {
					t.Fatalf("unknown Txn error wrote: rev %d, deposeRev %d", revAfter, deposeRev.Load())
				}
			})
		})
	}
}

type tenantFenceReadFaultStore struct {
	store.Store
	armTxn                atomic.Bool
	bumpTermOnTxn         atomic.Bool
	bumpTenantOnTxn       atomic.Bool
	failTenantGet         atomic.Bool
	failTermGet           atomic.Bool
	takeoverOnTenantGet   atomic.Bool
	failErr               error
	txnCalls              atomic.Int64
	tenantGetFails        atomic.Int64
	termGetFails          atomic.Int64
	takeoverRev           atomic.Int64
	termGetsAfterTakeover atomic.Int64

	mu      sync.Mutex
	hookErr error
}

func (s *tenantFenceReadFaultStore) recordErr(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	if s.hookErr == nil {
		s.hookErr = err
	}
	s.mu.Unlock()
}

func (s *tenantFenceReadFaultStore) err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hookErr
}

func (s *tenantFenceReadFaultStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	if s.armTxn.CompareAndSwap(true, false) {
		if s.bumpTermOnTxn.Load() {
			if _, err := putTermErr(s.Store, leader.RoleReconciler, leader.StateActive); err != nil {
				s.recordErr(err)
			} else if !s.bumpTenantOnTxn.Load() {
				s.failTermGet.Store(true)
			}
		}
		if s.bumpTenantOnTxn.Load() {
			ok, _, err := s.Store.Txn(ctx, nil, []store.Op{{
				Type:  store.OpPut,
				Key:   "/sys/tenants/acme",
				Value: []byte(`{"$lkal":"0.1","state":{"$enum":"terminating"}}`),
			}})
			if err != nil || !ok {
				s.recordErr(fmt.Errorf("bump tenant key: ok=%t err=%v", ok, err))
			} else {
				s.failTenantGet.Store(true)
			}
		}
	}
	s.txnCalls.Add(1)
	return s.Store.Txn(ctx, cmps, ops)
}

func (s *tenantFenceReadFaultStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	if key == fenceTermPath {
		if s.takeoverRev.Load() > 0 {
			s.termGetsAfterTakeover.Add(1)
		}
		if s.failTermGet.Load() {
			s.termGetFails.Add(1)
			return store.KV{}, 0, s.failErr
		}
	}
	if key == "/sys/tenants/acme" && s.failTenantGet.Load() {
		if s.takeoverOnTenantGet.CompareAndSwap(true, false) {
			rev, err := putTermErr(s.Store, leader.RoleReconciler, leader.StateActive)
			if err != nil {
				s.recordErr(err)
			} else {
				s.takeoverRev.Store(rev)
			}
		}
		s.tenantGetFails.Add(1)
		return store.KV{}, 0, s.failErr
	}
	return s.Store.Get(ctx, key, atRev)
}

func TestTenantFenceReadFailureAfterFailedTxnWire(t *testing.T) {
	obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "workload", Name: "web"}

	cases := []struct {
		name                string
		withLeaderFence     bool
		bumpTerm            bool
		bumpTenant          bool
		takeoverOnTenantGet bool
		failErr             error
		wantStaleTerm       bool
	}{
		{
			name:            "WithoutLeaderFence/GenericError",
			withLeaderFence: false,
			bumpTenant:      true,
			failErr:         errors.New("quorum lost"),
		},
		{
			name:            "WithoutLeaderFence/ErrTooLarge",
			withLeaderFence: false,
			bumpTenant:      true,
			failErr:         store.ErrTooLarge,
		},
		{
			name:            "WithLeaderFence/GenericError",
			withLeaderFence: true,
			bumpTenant:      true,
			failErr:         errors.New("quorum lost"),
		},
		{
			name:            "WithLeaderFence/ErrTooLarge",
			withLeaderFence: true,
			bumpTenant:      true,
			failErr:         store.ErrTooLarge,
		},
		{
			name:                "WithLeaderFenceAndSubsequentTakeover/GenericError",
			withLeaderFence:     true,
			bumpTenant:          true,
			takeoverOnTenantGet: true,
			failErr:             errors.New("quorum lost"),
		},
		{
			name:            "WithLeaderFenceTermReadErrTooLarge",
			withLeaderFence: true,
			bumpTerm:        true,
			failErr:         store.ErrTooLarge,
		},
		{
			name:            "WithLeaderFenceStaleTermBeatsTenantFenceReadFailure",
			withLeaderFence: true,
			bumpTerm:        true,
			bumpTenant:      true,
			failErr:         errors.New("quorum lost"),
			wantStaleTerm:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := context.Background()
				raw := memstore.New()
				st := &tenantFenceReadFaultStore{
					Store:   raw,
					failErr: tc.failErr,
				}
				st.bumpTermOnTxn.Store(tc.bumpTerm)
				st.bumpTenantOnTxn.Store(tc.bumpTenant)
				st.takeoverOnTenantGet.Store(tc.takeoverOnTenantGet)

				var (
					env  *testEnv
					term int64
				)
				if tc.withLeaderFence {
					term = putTerm(t, raw, leader.RoleReconciler, leader.StateActive)
					env = startTestEnv(t, controllerEnvOpts(st, func() int64 { return term }))
					env.client.LeaderTerm = func() int64 { return term }
				} else {
					env = startTestEnv(t, envOpts{
						root: st,
						authFn: func(*http.Request) (identity.Principal, error) {
							return identity.Principal{Type: "User", ID: "alice"}, nil
						},
						scopeResolver: func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
							actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
							if err != nil {
								return "", ownership.Scope{}, err
							}
							return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
						},
					})
				}

				cur, err := env.client.Create(ctx, "acme", keyspace.CoreGroup, "workload", workloadCandidate("web", 1))
				if err != nil {
					t.Fatalf("seed Create: %v", err)
				}

				callsBefore := st.txnCalls.Load()
				st.armTxn.Store(true)
				_, err = env.client.Update(ctx, "acme", obj, rec(
					fld("meta", mustRecord(t, cur, "meta")),
					fld("spec", rec(fld("replicas", lkal.Int(5)))),
				))
				if hookErr := st.err(); hookErr != nil {
					t.Fatalf("store hook error: %v", hookErr)
				}
				if st.txnCalls.Load() != callsBefore+1 {
					t.Fatalf("txnCalls = %d, want %d", st.txnCalls.Load(), callsBefore+1)
				}

				if tc.wantStaleTerm {
					assertStaleTerm(t, err)
					if st.tenantGetFails.Load() != 0 {
						t.Fatalf("tenantGetFails = %d, want 0 when leader term is already stale", st.tenantGetFails.Load())
					}
				} else {
					var we *wire.Error
					if !errors.As(err, &we) {
						t.Fatalf("err = %v, want *wire.Error", err)
					}
					if we.Status != http.StatusServiceUnavailable || we.Kind != wire.KindUnavailable || we.Code != "" {
						t.Fatalf("wire.Error = %#v, want code-less 503 unavailable", we)
					}
					if we.Path != "" || we.Message != "store read unavailable" || strings.Contains(we.Message, "/sys/") {
						t.Fatalf("wire.Error = %#v, unexpected path or message leak", we)
					}
					if errors.Is(err, leader.ErrStaleTerm) || wire.IsStaleTerm(err) {
						t.Fatalf("wire.Error = %#v, must not be staleTerm", we)
					}
					if tc.bumpTenant && st.tenantGetFails.Load() != 1 {
						t.Fatalf("tenantGetFails = %d, want 1", st.tenantGetFails.Load())
					}
					if tc.bumpTerm && !tc.bumpTenant && st.termGetFails.Load() != 1 {
						t.Fatalf("termGetFails = %d, want 1", st.termGetFails.Load())
					}
					if tc.takeoverOnTenantGet {
						if st.takeoverRev.Load() <= term {
							t.Fatalf("takeoverRev = %d, want > %d", st.takeoverRev.Load(), term)
						}
						if st.termGetsAfterTakeover.Load() != 0 {
							t.Fatalf("termGetsAfterTakeover = %d, want 0 (Fenced.Settle must not overwrite with 412)", st.termGetsAfterTakeover.Load())
						}
					}
				}

				objKey, err := (keyspace.Key{Family: keyspace.FamilyObject, Tenant: "acme", Object: obj}).Encode()
				if err != nil {
					t.Fatal(err)
				}
				kv, _, err := raw.Get(ctx, objKey, 0)
				if err != nil {
					t.Fatalf("raw Get object: %v", err)
				}
				stored, err := resource.DecodeObject(obj, kv.Value, kv.ModRev)
				if err != nil {
					t.Fatalf("DecodeObject: %v", err)
				}
				if got := getInt(mustRecord(t, stored, "spec"), "replicas"); got != 1 {
					t.Fatalf("stored replicas = %d, want 1 (rejected write must not apply)", got)
				}
			})
		})
	}
}
