package wire_test

import (
	"bytes"
	"context"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/wire"
)

// readRaceStore bumps the term key on the first object read after it is armed, i.e. after the
// header check and the fence's opening term read passed but before the write decides its outcome.
type readRaceStore struct {
	store.Store
	t        *testing.T
	armGet   atomic.Bool
	bumpRev  atomic.Int64
	txnCalls atomic.Int64
}

func (s *readRaceStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	if strings.HasPrefix(key, "/t/acme/") && s.armGet.CompareAndSwap(true, false) {
		s.bumpRev.Store(putTerm(s.t, s.Store, leader.RoleReconciler, leader.StateActive))
	}
	return s.Store.Get(ctx, key, atRev)
}

func (s *readRaceStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	s.txnCalls.Add(1)
	return s.Store.Txn(ctx, cmps, ops)
}

func controllerEnvOpts(root store.Store, term func() int64) envOpts {
	return envOpts{
		root: root,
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
			return leader.RoleReconciler, term(), nil
		}),
	}
}

func TestTermFenceTakeoverWithoutTxn(t *testing.T) {
	obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "workload", Name: "web"}
	var (
		releaseExpect   string
		releaseOwnerRev store.Rev
	)
	cases := []struct {
		name string
		seed func(ctx context.Context, t *testing.T, c *wire.Client)
		call func(ctx context.Context, c *wire.Client, created lkal.Record) error
	}{
		{"NoOpApply", nil, func(ctx context.Context, c *wire.Client, _ lkal.Record) error {
			_, err := c.Apply(ctx, "acme", obj, workloadCandidate("web", 1), resource.ApplyOptions{})
			return err
		}},
		{"NoOpApplyExact", nil, func(ctx context.Context, c *wire.Client, _ lkal.Record) error {
			_, err := c.ApplyExact(ctx, "acme", obj, workloadCandidate("web", 1), resource.ApplyOptions{})
			return err
		}},
		{"StaleRevisionUpdate", func(ctx context.Context, t *testing.T, c *wire.Client) {
			if _, err := c.Patch(ctx, "acme", obj, []patch.Op{{Kind: patch.OpSet, Path: "spec/replicas", Value: lkal.Int(2)}}); err != nil {
				t.Fatalf("seed Patch: %v", err)
			}
		}, func(ctx context.Context, c *wire.Client, created lkal.Record) error {
			_, err := c.Update(ctx, "acme", obj, rec(fld("meta", mustRecord(t, created, "meta")), fld("spec", rec(fld("replicas", lkal.Int(5))))))
			return err
		}},
		{"StaleRevisionDelete", nil, func(ctx context.Context, c *wire.Client, _ lkal.Record) error {
			return c.Delete(ctx, "acme", obj, 1)
		}},
		{"CreateOnlyExisting", nil, func(ctx context.Context, c *wire.Client, _ lkal.Record) error {
			_, err := c.Apply(ctx, "acme", obj, workloadCandidate("web", 5), resource.ApplyOptions{CreateOnly: true})
			return err
		}},
		{"ApplyOwnerRevMismatch", nil, func(ctx context.Context, c *wire.Client, _ lkal.Record) error {
			_, err := c.Apply(ctx, "acme", obj, workloadCandidate("web", 5), resource.ApplyOptions{ExpectedOwnerRev: 1})
			return err
		}},
		{"ReleaseOwnerRevMismatch", func(ctx context.Context, t *testing.T, c *wire.Client) {
			exp, err := c.Explain(ctx, "acme", obj, 0)
			if err != nil {
				t.Fatalf("seed Explain: %v", err)
			}
			for _, lf := range exp.Leaves {
				if lf.Path.String() == "spec/replicas" {
					releaseExpect = lf.Expect
				}
			}
			releaseOwnerRev = store.Rev(exp.OwnerRevision) + 1000
		}, func(ctx context.Context, c *wire.Client, _ lkal.Record) error {
			_, err := c.Release(ctx, "acme", obj, resource.ResolveOptions{Path: "spec/replicas", Expect: releaseExpect, ExpectedOwnerRev: releaseOwnerRev})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rs := &readRaceStore{Store: memstore.New(), t: t}
				term := putTerm(t, rs.Store, leader.RoleReconciler, leader.StateActive)
				env := startTestEnv(t, controllerEnvOpts(rs, func() int64 { return term }))
				env.client.LeaderTerm = func() int64 { return term }
				ctx := context.Background()
				if _, err := env.client.Apply(ctx, "acme", obj, workloadCandidate("web", 1), resource.ApplyOptions{}); err != nil {
					t.Fatalf("seed Apply: %v", err)
				}
				created, err := env.client.Get(ctx, "acme", obj, 0)
				if err != nil {
					t.Fatalf("seed Get: %v", err)
				}
				if tc.seed != nil {
					tc.seed(ctx, t, env.client)
				}
				calls := rs.txnCalls.Load()
				rs.armGet.Store(true)
				err = tc.call(ctx, env.client, created)
				if rs.armGet.Load() {
					t.Fatalf("%s never read the object; the takeover was not exercised", tc.name)
				}
				assertStaleTerm(t, err)
				if got := rs.txnCalls.Load() - calls; got != 0 {
					t.Fatalf("%s issued %d object Txns, want none", tc.name, got)
				}
				if now, _ := rs.CurrentRev(ctx); int64(now) != rs.bumpRev.Load() {
					t.Fatalf("%s wrote after the term bump: rev %d, bump %d", tc.name, now, rs.bumpRev.Load())
				}
			})
		})
	}
}

const xfPrefix = "xf:"

func xfEncode(v []byte) []byte {
	out := append([]byte(xfPrefix), v...)
	slices.Reverse(out[len(xfPrefix):])
	return out
}

func xfDecode(v []byte) []byte {
	if !bytes.HasPrefix(v, []byte(xfPrefix)) {
		return v
	}
	out := bytes.Clone(v[len(xfPrefix):])
	slices.Reverse(out)
	return out
}

// xfStore stores every value byte-reversed behind a prefix and reverses it back on every read.
type xfStore struct{ inner store.Store }

func (s *xfStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	kv, rev, err := s.inner.Get(ctx, key, atRev)
	kv.Value = xfDecode(kv.Value)
	return kv, rev, err
}

func (s *xfStore) Range(ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error) {
	kvs, rev, next, err := s.inner.Range(ctx, prefix, atRev, limit, cont)
	for i := range kvs {
		kvs[i].Value = xfDecode(kvs[i].Value)
	}
	return kvs, rev, next, err
}

func (s *xfStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	enc := make([]store.Op, len(ops))
	for i, op := range ops {
		enc[i] = op
		if op.Type == store.OpPut {
			enc[i].Value = xfEncode(op.Value)
		}
	}
	return s.inner.Txn(ctx, cmps, enc)
}

func (s *xfStore) Watch(ctx context.Context, prefix string, fromRev store.Rev) (store.WatchStream, error) {
	ws, err := s.inner.Watch(ctx, prefix, fromRev)
	if err != nil {
		return nil, err
	}
	out := &xfWatch{WatchStream: ws, ch: make(chan store.Event)}
	go func() {
		defer close(out.ch)
		for ev := range ws.Events() {
			ev.Value = xfDecode(ev.Value)
			select {
			case out.ch <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

func (s *xfStore) CurrentRev(ctx context.Context) (store.Rev, error) { return s.inner.CurrentRev(ctx) }

func (s *xfStore) Compact(ctx context.Context, rev store.Rev) error { return s.inner.Compact(ctx, rev) }

type xfWatch struct {
	store.WatchStream
	ch chan store.Event
}

func (w *xfWatch) Events() <-chan store.Event { return w.ch }

func TestTermFenceRootTransformingStore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		raw := memstore.New()
		root := &xfStore{inner: raw}
		term := putTerm(t, root, leader.RoleReconciler, leader.StateActive)
		env := startTestEnv(t, controllerEnvOpts(root, func() int64 { return term }))
		env.client.LeaderTerm = func() int64 { return term }
		ctx := context.Background()
		obj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "workload", Name: "web"}
		created, err := env.client.Create(ctx, "acme", keyspace.CoreGroup, "workload", workloadCandidate("web", 3))
		if err != nil {
			t.Fatalf("fenced Create through transforming Root: %v", err)
		}
		kvs, _, _, err := raw.Range(ctx, "/t/acme/o/", 0, 0, "")
		if err != nil || len(kvs) != 1 {
			t.Fatalf("raw object range = (%d kvs, %v), want 1", len(kvs), err)
		}
		if !bytes.HasPrefix(kvs[0].Value, []byte(xfPrefix)) || bytes.Contains(kvs[0].Value, []byte(`"web"`)) {
			t.Fatalf("fenced write bypassed the Root transform: raw value %q", kvs[0].Value)
		}
		got, err := env.client.Get(ctx, "acme", obj, 0)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if !reflect.DeepEqual(got, created) {
			t.Fatalf("Get = %v, want %v", got, created)
		}
		if !bytes.Contains(xfDecode(kvs[0].Value), []byte(`"web"`)) {
			t.Fatalf("decoded raw value %q lacks the object name", xfDecode(kvs[0].Value))
		}
	})
}

func TestNewRejectsRootWithRegistry(t *testing.T) {
	root := memstore.New()
	caches, err := watchcache.NewManager(root, watchcache.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer caches.Close()
	_, err = wire.New(wire.Config{Caches: caches, Schemas: testSchemas(t), Root: root, Registry: tenant.NewRegistry(root)})
	if err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("New(Root+Registry) = %v, want rejection", err)
	}
}
