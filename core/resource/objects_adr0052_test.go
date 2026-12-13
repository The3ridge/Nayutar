package resource_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/LKAL"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
)

var adr0052Schemas = func() resource.Schemas {
	workload, err := resource.CompileKindSchema("workload-adr0052.schema.lkal", []byte(`@lkal "0.1"
lkal-schema = "0.2"

root {
  field "spec" {
    type = .record
    field "replicas" { type = .int, default = 3 }
    field "payload" { type = .string }
    field "secretRef" { type = .ref, targets = [&secret] }
    field "nested" {
      type = .record
      field "note" { type = .string }
    }
  }
  field "status" {
    type = .record
    field "phase" { type = .string }
  }
}
`))
	if err != nil {
		panic(err)
	}
	secret, err := resource.CompileKindSchema("secret-adr0052.schema.lkal", []byte(`@lkal "0.1"
lkal-schema = "0.2"

root {
  field "spec" {
    type = .record
    field "data" { type = .string }
  }
}
`))
	if err != nil {
		panic(err)
	}
	return resource.Schemas{
		"workload": workload,
		"secret":   secret,
	}
}()

type hookedTenantStore struct {
	tenant.Store
	getCalls   atomic.Int32
	rangeCalls atomic.Int32
	txnCalls   atomic.Int32

	onGet   func(call int32, ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error, bool)
	onRange func(call int32, ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error, bool)
	onTxn   func(call int32, ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error, bool)
}

func (h *hookedTenantStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	n := h.getCalls.Add(1)
	if h.onGet != nil {
		if kv, rev, err, handled := h.onGet(n, ctx, key, atRev); handled {
			return kv, rev, err
		}
	}
	return h.Store.Get(ctx, key, atRev)
}

func (h *hookedTenantStore) Range(ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error) {
	n := h.rangeCalls.Add(1)
	if h.onRange != nil {
		if kvs, rev, next, err, handled := h.onRange(n, ctx, prefix, atRev, limit, cont); handled {
			return kvs, rev, next, err
		}
	}
	return h.Store.Range(ctx, prefix, atRev, limit, cont)
}

func (h *hookedTenantStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	n := h.txnCalls.Add(1)
	if h.onTxn != nil {
		if ok, rev, err, handled := h.onTxn(n, ctx, cmps, ops); handled {
			return ok, rev, err
		}
	}
	return h.Store.Txn(ctx, cmps, ops)
}

func adr0052Config() (resource.Config, identity.Principal, identity.Principal, identity.Principal) {
	clk := &fixedClock{t: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)}
	alice := identity.Principal{Type: "User", ID: "alice"}
	bob := identity.Principal{Type: "User", ID: "bob"}
	limited := identity.Principal{Type: "ServiceAccount", ID: "limited"}

	resolver := func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
		actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
		if err != nil {
			return "", ownership.Scope{}, err
		}
		switch p {
		case alice, bob:
			return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
		case limited:
			rule, err := ownership.NewExactRule(ownership.Path{"spec", "replicas"}, ownership.PermSet|ownership.PermDelete|ownership.PermOwn)
			if err != nil {
				return "", ownership.Scope{}, err
			}
			return ownership.ActorID(actor), ownership.MustNewScope(rule), nil
		default:
			return "", ownership.Scope{}, errors.New("unknown principal")
		}
	}
	cfg := resource.Config{
		Now:           clk.Now,
		Rand:          &seqRand{},
		Tenant:        "acme",
		Schemas:       adr0052Schemas,
		Authorizer:    &fakeAuthorizer{},
		ScopeResolver: resolver,
	}
	return cfg, alice, bob, limited
}

func adrWorkloadDoc(name string, rev int64, specFields ...lkal.Field) lkal.Record {
	metaFields := []lkal.Field{
		f("kind", lkal.String("workload")),
		f("name", lkal.String(name)),
	}
	if rev > 0 {
		metaFields = append(metaFields, f("revision", lkal.Int(rev)))
	}
	fields := []lkal.Field{f("meta", rec(metaFields...))}
	if specFields != nil {
		fields = append(fields, f("spec", rec(specFields...)))
	}
	return rec(fields...)
}

func adrSecretDoc(name string) lkal.Record {
	return rec(
		f("meta", rec(f("kind", lkal.String("secret")), f("name", lkal.String(name)))),
		f("spec", rec(f("data", lkal.String("ok")))),
	)
}

func seedADR0052Fixture(t *testing.T) (tenant.Store, resource.Config, identity.Principal, keyspace.Object, ownership.Explanation, keyspace.Object) {
	t.Helper()
	ctx := context.Background()
	st := memstore.New()
	cfg, alice, _, _ := adr0052Config()
	objs := resource.NewObjects(st, cfg)

	if _, err := objs.Create(ctx, alice, adrSecretDoc("db")); err != nil {
		t.Fatalf("seed secret: %v", err)
	}
	obj := keyspace.Object{Group: "core", Kind: "workload", Name: "web"}
	if _, err := objs.Create(ctx, alice, adrWorkloadDoc("web", 0,
		f("replicas", lkal.Int(2)),
		f("payload", lkal.String("v1")),
		f("secretRef", lkal.Ref{"secret", "db"}),
	)); err != nil {
		t.Fatalf("seed workload: %v", err)
	}
	exp, err := objs.Explain(ctx, obj, 0)
	if err != nil {
		t.Fatalf("seed explain: %v", err)
	}

	// Corrupt object with a back-reference key for deleteScanningBackRefs tests.
	corruptObj := keyspace.Object{Group: "core", Kind: "workload", Name: "corrupt"}
	corruptKey, _ := (keyspace.Key{Family: keyspace.FamilyObject, Tenant: "t", Object: corruptObj}).Rel()
	brKey, _ := (keyspace.Key{
		Family: keyspace.FamilyBackRef,
		Tenant: "t",
		Object: keyspace.Object{Group: "core", Kind: "secret", Name: "db"},
		Source: corruptObj,
	}).Rel()
	if _, _, err := st.Txn(ctx, nil, []store.Op{
		{Type: store.OpPut, Key: corruptKey, Value: []byte(`{"not":"valid lkal"}`)},
		{Type: store.OpPut, Key: brKey, Value: []byte{}},
	}); err != nil {
		t.Fatalf("seed corrupt object: %v", err)
	}
	return st, cfg, alice, obj, exp, corruptObj
}

type writeEntranceCase struct {
	name string
	run  func(ctx context.Context, objs *resource.Objects, alice identity.Principal, obj keyspace.Object, exp ownership.Explanation, corruptObj keyspace.Object) error
}

func allWriteEntrances() []writeEntranceCase {
	return []writeEntranceCase{
		{
			name: "Create",
			run: func(ctx context.Context, objs *resource.Objects, alice identity.Principal, _ keyspace.Object, _ ownership.Explanation, _ keyspace.Object) error {
				_, err := objs.Create(ctx, alice, adrWorkloadDoc("fresh", 0, f("replicas", lkal.Int(2)), f("secretRef", lkal.Ref{"secret", "db"})))
				return err
			},
		},
		{
			name: "Update",
			run: func(ctx context.Context, objs *resource.Objects, alice identity.Principal, _ keyspace.Object, _ ownership.Explanation, _ keyspace.Object) error {
				_, err := objs.Update(ctx, alice, adrWorkloadDoc("web", 0, f("replicas", lkal.Int(4)), f("payload", lkal.String("v2")), f("secretRef", lkal.Ref{"secret", "db"})))
				return err
			},
		},
		{
			name: "Patch",
			run: func(ctx context.Context, objs *resource.Objects, alice identity.Principal, obj keyspace.Object, _ ownership.Explanation, _ keyspace.Object) error {
				_, err := objs.Patch(ctx, alice, obj, []patch.Op{{Kind: patch.OpSet, Path: "spec/replicas", Value: lkal.Int(5)}})
				return err
			},
		},
		{
			name: "ApplyCreate",
			run: func(ctx context.Context, objs *resource.Objects, alice identity.Principal, _ keyspace.Object, _ ownership.Explanation, _ keyspace.Object) error {
				_, err := objs.Apply(ctx, alice, adrWorkloadDoc("fresh-apply", 0, f("payload", lkal.String("v1"))), resource.ApplyOptions{})
				return err
			},
		},
		{
			name: "ApplyExisting",
			run: func(ctx context.Context, objs *resource.Objects, alice identity.Principal, _ keyspace.Object, _ ownership.Explanation, _ keyspace.Object) error {
				_, err := objs.Apply(ctx, alice, adrWorkloadDoc("web", 0, f("payload", lkal.String("v2"))), resource.ApplyOptions{})
				return err
			},
		},
		{
			name: "Prune",
			run: func(ctx context.Context, objs *resource.Objects, alice identity.Principal, _ keyspace.Object, _ ownership.Explanation, _ keyspace.Object) error {
				_, err := objs.Prune(ctx, alice, adrWorkloadDoc("web", 0, f("replicas", lkal.Int(2))), resource.ApplyOptions{})
				return err
			},
		},
		{
			name: "Adopt",
			run: func(ctx context.Context, objs *resource.Objects, alice identity.Principal, obj keyspace.Object, exp ownership.Explanation, _ keyspace.Object) error {
				// Release first in a separate setup? Instead, Adopt on an unowned leaf:
				// Alice owns payload with OriginCreated; Adopting self-Created leaf transitions OriginCreated -> OriginModified (ownChanged=true).
				var lf ownership.LeafExplanation
				for _, l := range exp.Leaves {
					if l.Path.String() == "spec/payload" {
						lf = l
						break
					}
				}
				_, err := objs.Adopt(ctx, alice, obj, resource.ResolveOptions{
					Path:             "spec/payload",
					Expect:           lf.Expect,
					ExpectedOwnerRev: store.Rev(exp.OwnerRevision),
				})
				return err
			},
		},
		{
			name: "Release",
			run: func(ctx context.Context, objs *resource.Objects, alice identity.Principal, obj keyspace.Object, exp ownership.Explanation, _ keyspace.Object) error {
				var lf ownership.LeafExplanation
				for _, l := range exp.Leaves {
					if l.Path.String() == "spec/payload" {
						lf = l
						break
					}
				}
				_, err := objs.Release(ctx, alice, obj, resource.ResolveOptions{
					Path:             "spec/payload",
					Expect:           lf.Expect,
					ExpectedOwnerRev: store.Rev(exp.OwnerRevision),
				})
				return err
			},
		},
		{
			name: "UpdateStatus",
			run: func(ctx context.Context, objs *resource.Objects, _ identity.Principal, _ keyspace.Object, _ ownership.Explanation, _ keyspace.Object) error {
				statusDoc := rec(
					f("meta", rec(f("kind", lkal.String("workload")), f("name", lkal.String("web")))),
					f("status", rec(f("phase", lkal.String("Ready")))),
				)
				_, err := objs.UpdateStatus(ctx, statusDoc)
				return err
			},
		},
		{
			name: "PatchStatus",
			run: func(ctx context.Context, objs *resource.Objects, _ identity.Principal, obj keyspace.Object, _ ownership.Explanation, _ keyspace.Object) error {
				_, err := objs.PatchStatus(ctx, obj, []patch.Op{{Kind: patch.OpSet, Path: "status/phase", Value: lkal.String("Ready")}})
				return err
			},
		},
		{
			name: "DeleteDelta",
			run: func(ctx context.Context, objs *resource.Objects, _ identity.Principal, obj keyspace.Object, _ ownership.Explanation, _ keyspace.Object) error {
				return objs.Delete(ctx, obj, 0)
			},
		},
		{
			name: "DeleteScanBackRefBatch",
			run: func(ctx context.Context, objs *resource.Objects, _ identity.Principal, _ keyspace.Object, _ ownership.Explanation, corruptObj keyspace.Object) error {
				return objs.Delete(ctx, corruptObj, 0)
			},
		},
	}
}

func TestObjectsADR0052TxnIndeterminateOutcomeAll10Entrances(t *testing.T) {
	indeterminateErrors := []struct {
		name string
		err  error
	}{
		{"DeadlineExceeded", context.DeadlineExceeded},
		{"Canceled", context.Canceled},
		{"EtcdTimeout", rpctypes.ErrTimeout},
		{"EtcdLeaderChanged", rpctypes.ErrLeaderChanged},
		{"EtcdConnectionLost", rpctypes.ErrTimeoutDueToConnectionLost},
		{"GRPCServerMaxSendMsgSize", status.Errorf(codes.ResourceExhausted, "trying to send message larger than max (292 vs. 200)")},
	}

	for _, tc := range allWriteEntrances() {
		for _, ie := range indeterminateErrors {
			t.Run(tc.name+"/"+ie.name, func(t *testing.T) {
				st, cfg, alice, obj, exp, corruptObj := seedADR0052Fixture(t)
				hs := &hookedTenantStore{
					Store: st,
					onTxn: func(_ int32, _ context.Context, _ []store.Cmp, _ []store.Op) (bool, store.Rev, error, bool) {
						return false, 0, ie.err, true
					},
				}
				objs := resource.NewObjects(hs, cfg)
				err := tc.run(context.Background(), objs, alice, obj, exp, corruptObj)
				if err == nil {
					t.Fatalf("%s(%s): expected K502 error, got nil", tc.name, ie.name)
				}
				if hs.txnCalls.Load() == 0 {
					t.Fatalf("%s(%s): expected Txn to be invoked", tc.name, ie.name)
				}
				if !errors.Is(err, ownership.ErrIndeterminateOutcome) {
					t.Fatalf("%s(%s): err = %v, want ownership.ErrIndeterminateOutcome", tc.name, ie.name, err)
				}
				var oe *ownership.Error
				if !errors.As(err, &oe) || oe.Code != ownership.CodeIndeterminateOutcome || oe.Path != "" {
					t.Fatalf("%s(%s): ownership.Error = %+v, want K502 with empty path", tc.name, ie.name, oe)
				}
				if !errors.Is(err, ie.err) {
					t.Fatalf("%s(%s): errors.Is(err, %v) = false (err = %v)", tc.name, ie.name, ie.err, err)
				}
				if errors.Is(err, resource.ErrReadFailed) {
					t.Fatalf("%s(%s): Txn error must not match ErrReadFailed", tc.name, ie.name)
				}
				if resource.IsTransientCASConflict(err) {
					t.Fatalf("%s(%s): K502 must not match IsTransientCASConflict", tc.name, ie.name)
				}
			})
		}
	}

	// Also verify the second Txn (final o/+own/ delete) in deleteScanningBackRefs maps errors to K502.
	t.Run("DeleteScanFinalTxn/EtcdLeaderChanged", func(t *testing.T) {
		st, cfg, _, _, _, corruptObj := seedADR0052Fixture(t)
		hs := &hookedTenantStore{
			Store: st,
			onTxn: func(call int32, _ context.Context, _ []store.Cmp, _ []store.Op) (bool, store.Rev, error, bool) {
				if call == 2 {
					return false, 0, rpctypes.ErrLeaderChanged, true
				}
				return false, 0, nil, false
			},
		}
		objs := resource.NewObjects(hs, cfg)
		err := objs.Delete(context.Background(), corruptObj, 0)
		if !errors.Is(err, ownership.ErrIndeterminateOutcome) || !errors.Is(err, rpctypes.ErrLeaderChanged) {
			t.Fatalf("DeleteScanFinalTxn err = %v, want K502 wrapping ErrLeaderChanged", err)
		}
		if hs.txnCalls.Load() != 2 {
			t.Fatalf("txnCalls = %d, want 2", hs.txnCalls.Load())
		}
	})
}

func TestObjectsADR0052TxnThreeExclusionsAll10Entrances(t *testing.T) {
	exclusions := []struct {
		name string
		err  error
	}{
		{"ErrTooLarge", fmt.Errorf("wrapped: %w", store.ErrTooLarge)},
		{"ErrInvalidArgument", fmt.Errorf("wrapped: %w", store.ErrInvalidArgument)},
		{"ErrFenced", fmt.Errorf("wrapped: %w", tenant.ErrFenced)},
	}

	for _, tc := range allWriteEntrances() {
		for _, ex := range exclusions {
			t.Run(tc.name+"/"+ex.name, func(t *testing.T) {
				st, cfg, alice, obj, exp, corruptObj := seedADR0052Fixture(t)
				hs := &hookedTenantStore{
					Store: st,
					onTxn: func(_ int32, _ context.Context, _ []store.Cmp, _ []store.Op) (bool, store.Rev, error, bool) {
						return false, 0, ex.err, true
					},
				}
				objs := resource.NewObjects(hs, cfg)
				err := tc.run(context.Background(), objs, alice, obj, exp, corruptObj)
				if err == nil {
					t.Fatalf("%s(%s): expected error, got nil", tc.name, ex.name)
				}
				if !errors.Is(err, ex.err) {
					t.Fatalf("%s(%s): err = %v, want %v", tc.name, ex.name, err, ex.err)
				}
				if errors.Is(err, ownership.ErrIndeterminateOutcome) {
					t.Fatalf("%s(%s): exclusion must NOT be mapped to K502: %v", tc.name, ex.name, err)
				}
				if errors.Is(err, resource.ErrReadFailed) {
					t.Fatalf("%s(%s): Txn exclusion must NOT match ErrReadFailed: %v", tc.name, ex.name, err)
				}
				if resource.IsTransientCASConflict(err) {
					t.Fatalf("%s(%s): exclusion must NOT match IsTransientCASConflict: %v", tc.name, ex.name, err)
				}
			})
		}
	}

	// Verify all 3 exclusions on the 2nd Txn (final o/+own/ delete) in deleteScanningBackRefs do not map to K502.
	for _, ex := range exclusions {
		t.Run("DeleteScanFinalTxn/"+ex.name, func(t *testing.T) {
			st, cfg, _, _, _, corruptObj := seedADR0052Fixture(t)
			hs := &hookedTenantStore{
				Store: st,
				onTxn: func(call int32, _ context.Context, _ []store.Cmp, _ []store.Op) (bool, store.Rev, error, bool) {
					if call == 2 {
						return false, 0, ex.err, true
					}
					return false, 0, nil, false
				},
			}
			objs := resource.NewObjects(hs, cfg)
			err := objs.Delete(context.Background(), corruptObj, 0)
			if !errors.Is(err, ex.err) {
				t.Fatalf("DeleteScanFinalTxn(%s): err = %v, want %v", ex.name, err, ex.err)
			}
			if errors.Is(err, ownership.ErrIndeterminateOutcome) {
				t.Fatalf("DeleteScanFinalTxn(%s): exclusion must NOT map to K502: %v", ex.name, err)
			}
			if errors.Is(err, resource.ErrReadFailed) {
				t.Fatalf("DeleteScanFinalTxn(%s): exclusion must NOT match ErrReadFailed: %v", ex.name, err)
			}
			if hs.txnCalls.Load() != 2 {
				t.Fatalf("DeleteScanFinalTxn(%s): txnCalls = %d, want 2", ex.name, hs.txnCalls.Load())
			}
		})
	}

	// Verify real tenant.Registry fenced view returns tenant.ErrFenced (not K502) on writes after tenant deletion.
	t.Run("RealFencedViewExcludesK502", func(t *testing.T) {
		ctx := context.Background()
		root := memstore.New()
		reg := tenant.NewRegistry(root)
		if err := reg.Register(ctx, "acme"); err != nil {
			t.Fatal(err)
		}
		v, err := reg.View(ctx, "acme")
		if err != nil {
			t.Fatal(err)
		}
		cfg, alice, _, _ := adr0052Config()
		objs := resource.NewObjects(v, cfg)
		obj := keyspace.Object{Group: "core", Kind: "workload", Name: "fenced"}
		if _, err := objs.Create(ctx, alice, adrWorkloadDoc("fenced", 0, f("payload", lkal.String("v1")))); err != nil {
			t.Fatal(err)
		}
		// Change tenant registration behind the open view.
		if _, _, err := root.Txn(ctx, nil, []store.Op{{
			Type:  store.OpPut,
			Key:   "/sys/tenants/acme",
			Value: []byte(`{"$lkal":"0.1","state":{"$enum":"terminating"}}`),
		}}); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"Apply", func() error {
				_, e := objs.Apply(ctx, alice, adrWorkloadDoc("fenced", 0, f("payload", lkal.String("v2"))), resource.ApplyOptions{})
				return e
			}()},
			{"UpdateStatus", func() error {
				_, e := objs.UpdateStatus(ctx, rec(
					f("meta", rec(f("kind", lkal.String("workload")), f("name", lkal.String("fenced")))),
					f("status", rec(f("phase", lkal.String("Ready")))),
				))
				return e
			}()},
			{"PatchStatus", func() error {
				_, e := objs.PatchStatus(ctx, obj, []patch.Op{{Kind: patch.OpSet, Path: "status/phase", Value: lkal.String("Ready")}})
				return e
			}()},
			{"Delete", objs.Delete(ctx, obj, 0)},
		} {
			if !errors.Is(tc.err, tenant.ErrFenced) {
				t.Errorf("%s: err = %v, want tenant.ErrFenced", tc.name, tc.err)
			}
			if errors.Is(tc.err, ownership.ErrIndeterminateOutcome) {
				t.Errorf("%s: fenced error must not map to K502: %v", tc.name, tc.err)
			}
		}
	})
}

func TestObjectsADR0052PreTxnReadFailuresAll10Entrances(t *testing.T) {
	readErr := rpctypes.ErrTimeout

	assertReadFailed := func(t *testing.T, label string, err, wantCause error, txnCalls int32) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: expected ErrReadFailed, got nil", label)
		}
		if !errors.Is(err, resource.ErrReadFailed) {
			t.Fatalf("%s: err = %v, want resource.ErrReadFailed", label, err)
		}
		if !errors.Is(err, wantCause) {
			t.Fatalf("%s: err = %v, want cause %v", label, err, wantCause)
		}
		if errors.Is(err, ownership.ErrIndeterminateOutcome) {
			t.Fatalf("%s: read failure must NOT map to K502: %v", label, err)
		}
		if txnCalls != 0 {
			t.Fatalf("%s: Txn called %d times, want 0", label, txnCalls)
		}
	}

	// Fail every Get on all 10 write entrances (Create reads ref target; others read target o/).
	for _, tc := range allWriteEntrances() {
		if tc.name == "DeleteScanBackRefBatch" {
			continue
		}
		t.Run("GetFails/"+tc.name, func(t *testing.T) {
			st, cfg, alice, obj, exp, corruptObj := seedADR0052Fixture(t)
			hs := &hookedTenantStore{
				Store: st,
				onGet: func(_ int32, _ context.Context, _ string, _ store.Rev) (store.KV, store.Rev, error, bool) {
					return store.KV{}, 0, readErr, true
				},
			}
			objs := resource.NewObjects(hs, cfg)
			err := tc.run(context.Background(), objs, alice, obj, exp, corruptObj)
			assertReadFailed(t, tc.name, err, readErr, hs.txnCalls.Load())
		})
	}

	// Pre-canceled and pre-expired contexts fail before Store.Txn with ErrReadFailed (never K502), including Create without Refs.
	t.Run("PreCanceledContext/Apply", func(t *testing.T) {
		st, cfg, alice, _, _, _ := seedADR0052Fixture(t)
		hs := &hookedTenantStore{Store: st}
		objs := resource.NewObjects(hs, cfg)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := objs.Apply(ctx, alice, adrWorkloadDoc("web", 0, f("payload", lkal.String("v2"))), resource.ApplyOptions{})
		assertReadFailed(t, "Apply(pre-canceled)", err, context.Canceled, hs.txnCalls.Load())
	})

	t.Run("PreExpiredAndCanceledContext/CreateWithoutRefs", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			for _, tc := range []struct {
				name      string
				makeCtx   func() (context.Context, context.CancelFunc)
				wantCause error
			}{
				{
					name: "PreExpiredDeadline",
					makeCtx: func() (context.Context, context.CancelFunc) {
						return context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
					},
					wantCause: context.DeadlineExceeded,
				},
				{
					name: "PreCanceledContext",
					makeCtx: func() (context.Context, context.CancelFunc) {
						ctx, cancel := context.WithCancel(context.Background())
						cancel()
						return ctx, cancel
					},
					wantCause: context.Canceled,
				},
			} {
				st, cfg, alice, _, _, _ := seedADR0052Fixture(t)
				hs := &hookedTenantStore{Store: st}
				objs := resource.NewObjects(hs, cfg)
				ctx, cancel := tc.makeCtx()
				defer cancel()
				_, err := objs.Create(ctx, alice, adrWorkloadDoc("no-refs", 0, f("payload", lkal.String("v1"))))
				assertReadFailed(t, "Create(no refs, "+tc.name+")", err, tc.wantCause, hs.txnCalls.Load())
			}
		})
	})

	// Fail ownership record read (own/) after o/ Get succeeds on Update, Patch, Apply, Prune, Adopt, Release.
	for _, name := range []string{"Update", "Patch", "ApplyExisting", "Prune", "Adopt", "Release"} {
		t.Run("ReadOwnershipFails/"+name, func(t *testing.T) {
			st, cfg, alice, obj, exp, corruptObj := seedADR0052Fixture(t)
			hs := &hookedTenantStore{
				Store: st,
				onGet: func(_ int32, _ context.Context, key string, _ store.Rev) (store.KV, store.Rev, error, bool) {
					if strings.HasPrefix(key, "own/") {
						return store.KV{}, 0, readErr, true
					}
					return store.KV{}, 0, nil, false
				},
			}
			objs := resource.NewObjects(hs, cfg)
			var err error
			for _, tc := range allWriteEntrances() {
				if tc.name == name {
					err = tc.run(context.Background(), objs, alice, obj, exp, corruptObj)
					break
				}
			}
			assertReadFailed(t, "readOwnership/"+name, err, readErr, hs.txnCalls.Load())
		})
	}

	// Fail ref target read (readTargets) on Update / Apply / Patch adding a ref.
	t.Run("ReadTargetsFails/ApplyAddRef", func(t *testing.T) {
		st, cfg, alice, _, _, _ := seedADR0052Fixture(t)
		objsSeed := resource.NewObjects(st, cfg)
		if _, err := objsSeed.Create(context.Background(), alice, adrWorkloadDoc("noref", 0, f("payload", lkal.String("v1")))); err != nil {
			t.Fatal(err)
		}
		hs := &hookedTenantStore{
			Store: st,
			onGet: func(_ int32, _ context.Context, key string, _ store.Rev) (store.KV, store.Rev, error, bool) {
				if strings.HasPrefix(key, "o/core/secret/") {
					return store.KV{}, 0, readErr, true
				}
				return store.KV{}, 0, nil, false
			},
		}
		objs := resource.NewObjects(hs, cfg)
		_, err := objs.Apply(context.Background(), alice, adrWorkloadDoc("noref", 0, f("secretRef", lkal.Ref{"secret", "db"})), resource.ApplyOptions{})
		assertReadFailed(t, "readTargets/Apply", err, readErr, hs.txnCalls.Load())
	})

	// Fail deleteScanningBackRefs Range before any Txn runs.
	t.Run("DeleteScanBackRefsRangeFails", func(t *testing.T) {
		st, cfg, _, _, _, corruptObj := seedADR0052Fixture(t)
		hs := &hookedTenantStore{
			Store: st,
			onRange: func(_ int32, _ context.Context, _ string, _ store.Rev, _ int, _ string) ([]store.KV, store.Rev, string, error, bool) {
				return nil, 0, "", readErr, true
			},
		}
		objs := resource.NewObjects(hs, cfg)
		err := objs.Delete(context.Background(), corruptObj, 0)
		assertReadFailed(t, "DeleteScanBackRefs/Range", err, readErr, hs.txnCalls.Load())
	})

	// Paged Range in deleteScanningBackRefs hitting store.ErrCompacted on page 2+ wraps ErrReadFailed.
	t.Run("DeleteScanBackRefsPage2CompactedWrapsErrReadFailed", func(t *testing.T) {
		st, cfg, _, _, _, corruptObj := seedADR0052Fixture(t)
		hs := &hookedTenantStore{
			Store: st,
			onRange: func(call int32, _ context.Context, prefix string, _ store.Rev, _ int, _ string) ([]store.KV, store.Rev, string, error, bool) {
				if call == 1 {
					return nil, 1, prefix + "cur", nil, true
				}
				return nil, 0, "", store.ErrCompacted, true
			},
		}
		objs := resource.NewObjects(hs, cfg)
		err := objs.Delete(context.Background(), corruptObj, 0)
		assertReadFailed(t, "DeleteScanBackRefs/Page2Compacted", err, store.ErrCompacted, hs.txnCalls.Load())
	})

	// Fail post-failed-CAS Get in Create (Txn returned ok=false, err=nil, so write was NOT applied).
	t.Run("CreatePostFailedCASGetFails", func(t *testing.T) {
		st, cfg, alice, _, _, _ := seedADR0052Fixture(t)
		hs := &hookedTenantStore{
			Store: st,
			onTxn: func(_ int32, _ context.Context, _ []store.Cmp, _ []store.Op) (bool, store.Rev, error, bool) {
				return false, 1, nil, true
			},
			onGet: func(_ int32, _ context.Context, key string, _ store.Rev) (store.KV, store.Rev, error, bool) {
				if strings.HasPrefix(key, "o/core/workload/") {
					return store.KV{}, 0, readErr, true
				}
				return store.KV{}, 0, nil, false
			},
		}
		objs := resource.NewObjects(hs, cfg)
		_, err := objs.Create(context.Background(), alice, adrWorkloadDoc("raced", 0, f("payload", lkal.String("v1"))))
		if !errors.Is(err, resource.ErrReadFailed) || !errors.Is(err, readErr) || errors.Is(err, ownership.ErrIndeterminateOutcome) {
			t.Fatalf("Create post-failed-CAS Get err = %v, want ErrReadFailed wrapping ErrTimeout (not K502)", err)
		}
		if hs.txnCalls.Load() != 1 {
			t.Fatalf("txnCalls = %d, want 1", hs.txnCalls.Load())
		}
	})

	// Missing objects (ErrNotFound) are NOT read failures, while Get/List/Explain store errors wrap ErrReadFailed.
	t.Run("NotFoundIsNotReadFailedAndReadMethodsWrapErrReadFailed", func(t *testing.T) {
		st, cfg, alice, obj, _, _ := seedADR0052Fixture(t)
		objs := resource.NewObjects(st, cfg)
		absent := keyspace.Object{Group: "core", Kind: "workload", Name: "absent"}
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"Get", func() error { _, e := objs.Get(context.Background(), absent); return e }()},
			{"Prune", func() error {
				_, e := objs.Prune(context.Background(), alice, adrWorkloadDoc("absent", 0, f("payload", lkal.String("x"))), resource.ApplyOptions{})
				return e
			}()},
			{"Delete", objs.Delete(context.Background(), absent, 0)},
		} {
			if !errors.Is(tc.err, resource.ErrNotFound) {
				t.Errorf("%s(absent) = %v, want ErrNotFound", tc.name, tc.err)
			}
			if errors.Is(tc.err, resource.ErrReadFailed) {
				t.Errorf("%s(absent) must not match ErrReadFailed: %v", tc.name, tc.err)
			}
		}

		hs := &hookedTenantStore{
			Store: st,
			onGet: func(_ int32, _ context.Context, _ string, _ store.Rev) (store.KV, store.Rev, error, bool) {
				return store.KV{}, 0, readErr, true
			},
			onRange: func(_ int32, _ context.Context, _ string, _ store.Rev, _ int, _ string) ([]store.KV, store.Rev, string, error, bool) {
				return nil, 0, "", readErr, true
			},
		}
		failObjs := resource.NewObjects(hs, cfg)
		if _, err := failObjs.Get(context.Background(), obj); !errors.Is(err, resource.ErrReadFailed) {
			t.Errorf("Get store err = %v, want ErrReadFailed", err)
		}
		if _, err := failObjs.List(context.Background(), "core", "workload", resource.ListOptions{}); !errors.Is(err, resource.ErrReadFailed) {
			t.Errorf("List(Limit=0) store err = %v, want ErrReadFailed", err)
		}
		if _, err := failObjs.List(context.Background(), "core", "workload", resource.ListOptions{Limit: 10}); !errors.Is(err, resource.ErrReadFailed) || !errors.Is(err, readErr) {
			t.Errorf("List(Limit=10) store err = %v, want ErrReadFailed wrapping %v", err, readErr)
		}
		if _, err := failObjs.Explain(context.Background(), obj, 0); !errors.Is(err, resource.ErrReadFailed) {
			t.Errorf("Explain store err = %v, want ErrReadFailed", err)
		}

		// List multi-page continuation Range (page 2+) failure must also wrap ErrReadFailed.
		pageHS := &hookedTenantStore{
			Store: st,
			onRange: func(call int32, ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error, bool) {
				if call == 1 {
					kvs, rev, _, err := st.Range(ctx, prefix, atRev, 1, cont)
					if err != nil || len(kvs) == 0 {
						return kvs, rev, "", err, true
					}
					return kvs, rev, kvs[len(kvs)-1].Key, nil, true
				}
				return nil, 0, "", readErr, true
			},
		}
		pageObjs := resource.NewObjects(pageHS, cfg)
		if _, err := pageObjs.List(context.Background(), "core", "workload", resource.ListOptions{}); !errors.Is(err, resource.ErrReadFailed) || !errors.Is(err, readErr) {
			t.Errorf("List(page 2+ continuation) err = %v, want ErrReadFailed wrapping %v", err, readErr)
		}
		if pageHS.rangeCalls.Load() != 2 {
			t.Errorf("List(page 2+ continuation) rangeCalls = %d, want 2", pageHS.rangeCalls.Load())
		}

		// Caller-supplied atRev > 0 on Explain/List must NOT wrap ErrCompacted or ErrFutureRev
		// in ErrReadFailed (including on own/ read or page 2+ continuation), whereas internal
		// snapshot reads (atRev == 0) MUST wrap ErrCompacted in ErrReadFailed.
		curRev, err := st.CurrentRev(context.Background())
		if err != nil {
			t.Fatalf("CurrentRev: %v", err)
		}
		for _, revErr := range []error{store.ErrCompacted, store.ErrFutureRev} {
			// Explicit Explain atRev > 0 failing on o/ or own/ stays unwrapped.
			expHS := &hookedTenantStore{
				Store: st,
				onGet: func(_ int32, _ context.Context, key string, _ store.Rev) (store.KV, store.Rev, error, bool) {
					if strings.HasPrefix(key, "o/") {
						return store.KV{}, 0, revErr, true
					}
					return store.KV{}, 0, nil, false
				},
			}
			_, err := resource.NewObjects(expHS, cfg).Explain(context.Background(), obj, curRev)
			if !errors.Is(err, revErr) || errors.Is(err, resource.ErrReadFailed) {
				t.Errorf("Explain(atRev=%d, o/ %v) = %v, want unwrapped %v", curRev, revErr, err, revErr)
			}

			expOwnHS := &hookedTenantStore{
				Store: st,
				onGet: func(_ int32, _ context.Context, key string, _ store.Rev) (store.KV, store.Rev, error, bool) {
					if strings.HasPrefix(key, "own/") {
						return store.KV{}, 0, revErr, true
					}
					return store.KV{}, 0, nil, false
				},
			}
			_, err = resource.NewObjects(expOwnHS, cfg).Explain(context.Background(), obj, curRev)
			if !errors.Is(err, revErr) || errors.Is(err, resource.ErrReadFailed) {
				t.Errorf("Explain(atRev=%d, own/ %v) = %v, want unwrapped %v", curRev, revErr, err, revErr)
			}

			// Explain atRev == 0 failing on own/ at internal snapRev wraps ErrReadFailed.
			_, err = resource.NewObjects(expOwnHS, cfg).Explain(context.Background(), obj, 0)
			if !errors.Is(err, resource.ErrReadFailed) || !errors.Is(err, revErr) {
				t.Errorf("Explain(atRev=0, own/ %v) = %v, want ErrReadFailed wrapping %v", revErr, err, revErr)
			}

			// Explicit List AtRev > 0 (single-page and multi-page) stays unwrapped.
			listHS := &hookedTenantStore{
				Store: st,
				onRange: func(_ int32, _ context.Context, _ string, _ store.Rev, _ int, _ string) ([]store.KV, store.Rev, string, error, bool) {
					return nil, 0, "", revErr, true
				},
			}
			_, err = resource.NewObjects(listHS, cfg).List(context.Background(), "core", "workload", resource.ListOptions{AtRev: curRev, Limit: 10})
			if !errors.Is(err, revErr) || errors.Is(err, resource.ErrReadFailed) {
				t.Errorf("List(AtRev=%d, Limit=10, %v) = %v, want unwrapped %v", curRev, revErr, err, revErr)
			}
			_, err = resource.NewObjects(listHS, cfg).List(context.Background(), "core", "workload", resource.ListOptions{AtRev: curRev})
			if !errors.Is(err, revErr) || errors.Is(err, resource.ErrReadFailed) {
				t.Errorf("List(AtRev=%d, Limit=0, %v) = %v, want unwrapped %v", curRev, revErr, err, revErr)
			}
		}

		// List(AtRev=0, Limit=0) page 2+ internal compaction race wraps ErrReadFailed.
		listPageCompHS := &hookedTenantStore{
			Store: st,
			onRange: func(call int32, ctx context.Context, prefix string, atRev store.Rev, _ int, cont string) ([]store.KV, store.Rev, string, error, bool) {
				if call == 1 {
					kvs, rev, _, err := st.Range(ctx, prefix, atRev, 1, cont)
					if err != nil || len(kvs) == 0 {
						return kvs, rev, "", err, true
					}
					return kvs, rev, kvs[len(kvs)-1].Key, nil, true
				}
				return nil, 0, "", store.ErrCompacted, true
			},
		}
		if _, err := resource.NewObjects(listPageCompHS, cfg).List(context.Background(), "core", "workload", resource.ListOptions{}); !errors.Is(err, resource.ErrReadFailed) || !errors.Is(err, store.ErrCompacted) {
			t.Errorf("List(AtRev=0, page 2+ ErrCompacted) = %v, want ErrReadFailed wrapping ErrCompacted", err)
		}
	})
}

func checkObjectsADR0052(t *testing.T, newStore func(*testing.T) tenant.Store) {
	t.Helper()

	t.Run("VersionedApplyAndPruneOnAbsentTarget", func(t *testing.T) {
		ctx := context.Background()
		st := newStore(t)
		cfg, alice, _, limited := adr0052Config()
		objs := resource.NewObjects(st, cfg)

		assertCASConflict := func(label string, err error) {
			t.Helper()
			var ee *envelope.Error
			if !errors.As(err, &ee) || ee.Kind != envelope.ErrConflict || ee.Path != resource.RevisionPath {
				t.Fatalf("%s: err = %v, want envelope.ErrConflict at %s", label, err, resource.RevisionPath)
			}
			if !resource.IsTransientCASConflict(err) {
				t.Fatalf("%s: IsTransientCASConflict = false for %v", label, err)
			}
		}

		// Versioned Apply and Prune on absent target return CAS conflict even when spec/ownership/refs/options would fail.
		absentCases := []struct {
			name      string
			principal identity.Principal
			doc       lkal.Record
			opts      resource.ApplyOptions
		}{
			{
				name:      "valid_spec",
				principal: alice,
				doc:       adrWorkloadDoc("gone", 7, f("payload", lkal.String("v1"))),
			},
			{
				name:      "invalid_spec_schema",
				principal: alice,
				doc:       adrWorkloadDoc("gone", 7, f("replicas", lkal.String("bad"))),
			},
			{
				name:      "nested_empty_K102",
				principal: alice,
				doc:       adrWorkloadDoc("gone", 7, f("nested", rec())),
			},
			{
				name:      "out_of_scope_leaf_K401",
				principal: limited,
				doc:       adrWorkloadDoc("gone", 7, f("payload", lkal.String("denied"))),
			},
			{
				name:      "expected_owner_rev_K201",
				principal: alice,
				doc:       adrWorkloadDoc("gone", 7, f("payload", lkal.String("v1"))),
				opts:      resource.ApplyOptions{ExpectedOwnerRev: 3},
			},
			{
				name:      "expect_token_K203",
				principal: alice,
				doc:       adrWorkloadDoc("gone", 7, f("payload", lkal.String("v1"))),
				opts:      resource.ApplyOptions{Expect: "stale-token"},
			},
			{
				name:      "missing_ref_target",
				principal: alice,
				doc:       adrWorkloadDoc("gone", 7, f("secretRef", lkal.Ref{"secret", "missing"})),
			},
		}
		for _, tc := range absentCases {
			_, err := objs.Apply(ctx, tc.principal, tc.doc, tc.opts)
			assertCASConflict("Apply/"+tc.name, err)
			_, err = objs.Prune(ctx, tc.principal, tc.doc, tc.opts)
			assertCASConflict("Prune/"+tc.name, err)
		}

		// Checks BEFORE readStored still run first on versioned absent Apply/Prune.
		malformedMeta := rec(
			f("meta", rec(f("kind", lkal.String("workload")), f("name", lkal.String("gone")), f("revision", lkal.Int(7)), f("foo", lkal.String("bar")))),
			f("spec", rec(f("payload", lkal.String("v1")))),
		)
		for _, op := range []struct {
			name string
			err  error
		}{
			{"Apply/malformed_meta", func() error { _, e := objs.Apply(ctx, alice, malformedMeta, resource.ApplyOptions{}); return e }()},
			{"Prune/malformed_meta", func() error { _, e := objs.Prune(ctx, alice, malformedMeta, resource.ApplyOptions{}); return e }()},
		} {
			var ee *envelope.Error
			if !errors.As(op.err, &ee) || ee.Kind != envelope.ErrMalformed || ee.Path != "meta/foo" {
				t.Fatalf("%s: err = %v, want envelope.ErrMalformed at meta/foo", op.name, op.err)
			}
		}

		// Shape-valid but non-LKAL-canonical declaration (mixed-type list in spec) must fail canonicalize BEFORE absent-target casConflict.
		nonCanonical := adrWorkloadDoc("gone", 7, f("payload", lkal.List{lkal.Int(1), lkal.String("x")}))
		for _, op := range []struct {
			name string
			err  error
		}{
			{"Apply/non_canonical_lkal", func() error { _, e := objs.Apply(ctx, alice, nonCanonical, resource.ApplyOptions{}); return e }()},
			{"Prune/non_canonical_lkal", func() error { _, e := objs.Prune(ctx, alice, nonCanonical, resource.ApplyOptions{}); return e }()},
		} {
			var ee *envelope.Error
			if !errors.As(op.err, &ee) || ee.Kind != envelope.ErrMalformed {
				t.Fatalf("%s: err = %v, want envelope.ErrMalformed before absent-target casConflict", op.name, op.err)
			}
			if resource.IsTransientCASConflict(op.err) {
				t.Fatalf("%s: non-canonical LKAL must not return CAS conflict", op.name)
			}
		}

		unknownKind := rec(
			f("meta", rec(f("kind", lkal.String("unknown")), f("name", lkal.String("gone")), f("revision", lkal.Int(7)))),
			f("spec", rec()),
		)
		if _, err := objs.Apply(ctx, alice, unknownKind, resource.ApplyOptions{}); !errors.Is(err, envelope.ErrMalformed) {
			t.Fatalf("Apply(unknown kind) = %v, want ErrMalformed", err)
		}
		if _, err := objs.Prune(ctx, alice, unknownKind, resource.ApplyOptions{}); !errors.Is(err, envelope.ErrMalformed) {
			t.Fatalf("Prune(unknown kind) = %v, want ErrMalformed", err)
		}

		// ScopeResolver failure runs before target read -> K401.
		validVersioned := adrWorkloadDoc("gone", 7, f("payload", lkal.String("v1")))
		if _, err := objs.Apply(ctx, identity.Principal{}, validVersioned, resource.ApplyOptions{}); !errors.Is(err, ownership.ErrPolicyDenied) {
			t.Fatalf("Apply(ScopeResolver denied) = %v, want K401", err)
		}
		if _, err := objs.Prune(ctx, identity.Principal{}, validVersioned, resource.ApplyOptions{}); !errors.Is(err, ownership.ErrPolicyDenied) {
			t.Fatalf("Prune(ScopeResolver denied) = %v, want K401", err)
		}

		// Non-regression: Create still forbids meta/revision; unversioned Prune and UpdateStatus/PatchStatus/Delete return ErrNotFound.
		if _, err := objs.Create(ctx, alice, validVersioned); !errors.Is(err, envelope.ErrForbidden) {
			t.Fatalf("Create(with revision) = %v, want ErrForbidden", err)
		}
		if _, err := objs.Prune(ctx, alice, adrWorkloadDoc("gone", 0, f("payload", lkal.String("v1"))), resource.ApplyOptions{}); !errors.Is(err, resource.ErrNotFound) {
			t.Fatalf("Prune(unversioned absent) = %v, want ErrNotFound", err)
		}
		goneObj := keyspace.Object{Group: "core", Kind: "workload", Name: "gone"}
		statusDoc := rec(
			f("meta", rec(f("kind", lkal.String("workload")), f("name", lkal.String("gone")), f("revision", lkal.Int(7)))),
			f("status", rec(f("phase", lkal.String("Ready")))),
		)
		if _, err := objs.UpdateStatus(ctx, statusDoc); !errors.Is(err, resource.ErrNotFound) {
			t.Fatalf("UpdateStatus(absent) = %v, want ErrNotFound", err)
		}
		if _, err := objs.PatchStatus(ctx, goneObj, []patch.Op{
			{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(7)},
			{Kind: patch.OpSet, Path: "status/phase", Value: lkal.String("Ready")},
		}); !errors.Is(err, resource.ErrNotFound) {
			t.Fatalf("PatchStatus(absent) = %v, want ErrNotFound", err)
		}
		if err := objs.Delete(ctx, goneObj, 7); !errors.Is(err, resource.ErrNotFound) {
			t.Fatalf("Delete(absent) = %v, want ErrNotFound", err)
		}
	})

	t.Run("CreateOnlyPreconditionAndMutualExclusion", func(t *testing.T) {
		ctx := context.Background()
		st := newStore(t)
		cfg, alice, bob, limited := adr0052Config()
		objs := resource.NewObjects(st, cfg)
		obj := keyspace.Object{Group: "core", Kind: "workload", Name: "once"}

		// 1. CreateOnly mutual exclusion on absent target -> K101 (never CAS conflict).
		for _, tc := range []struct {
			name string
			doc  lkal.Record
			opts resource.ApplyOptions
		}{
			{"with_meta_revision", adrWorkloadDoc("once", 5, f("payload", lkal.String("v1"))), resource.ApplyOptions{CreateOnly: true}},
			{"with_expect", adrWorkloadDoc("once", 0, f("payload", lkal.String("v1"))), resource.ApplyOptions{CreateOnly: true, Expect: "tok"}},
			{"with_ownerRev", adrWorkloadDoc("once", 0, f("payload", lkal.String("v1"))), resource.ApplyOptions{CreateOnly: true, ExpectedOwnerRev: 1}},
		} {
			_, err := objs.Apply(ctx, alice, tc.doc, tc.opts)
			if !errors.Is(err, ownership.ErrInvalidInput) {
				t.Fatalf("Apply(absent, %s) = %v, want K101", tc.name, err)
			}
			if resource.IsTransientCASConflict(err) {
				t.Fatalf("Apply(absent, %s) must not return CAS conflict", tc.name)
			}
		}

		// Prune rejects CreateOnly on absent target.
		if _, err := objs.Prune(ctx, alice, adrWorkloadDoc("once", 0, f("payload", lkal.String("v1"))), resource.ApplyOptions{CreateOnly: true}); !errors.Is(err, ownership.ErrInvalidInput) {
			t.Fatalf("Prune(absent, CreateOnly) = %v, want K101", err)
		}

		// 2. CreateOnly on absent target still enforces schema, ownership scope, and refs.
		if _, err := objs.Apply(ctx, limited, adrWorkloadDoc("once", 0, f("payload", lkal.String("denied"))), resource.ApplyOptions{CreateOnly: true}); !errors.Is(err, ownership.ErrPolicyDenied) {
			t.Fatalf("Apply(CreateOnly, out-of-scope) = %v, want K401", err)
		}
		_, refErr := objs.Apply(ctx, alice, adrWorkloadDoc("once", 0, f("secretRef", lkal.Ref{"secret", "missing"})), resource.ApplyOptions{CreateOnly: true})
		var re *refs.Error
		if !errors.As(refErr, &re) || re.Kind != refs.ErrNotFound {
			t.Fatalf("Apply(CreateOnly, missing ref) = %v, want refs.ErrNotFound", refErr)
		}

		// 3. CreateOnly on absent target succeeds and creates the object.
		res1, err := objs.Apply(ctx, alice, adrWorkloadDoc("once", 0, f("payload", lkal.String("initial"))), resource.ApplyOptions{CreateOnly: true})
		if err != nil {
			t.Fatalf("Apply(CreateOnly, absent): %v", err)
		}
		if !res1.Created || res1.OwnerRevision < 1 {
			t.Fatalf("Apply(CreateOnly, absent) = (created=%v, ownerRev=%d)", res1.Created, res1.OwnerRevision)
		}

		// 4. CreateOnly on existing target returns CAS conflict for BOTH same actor and different actor (never overwrites, never ErrExists, never K201).
		for _, tc := range []struct {
			name      string
			principal identity.Principal
		}{
			{"same_actor", alice},
			{"different_actor", bob},
		} {
			_, err := objs.Apply(ctx, tc.principal, adrWorkloadDoc("once", 0, f("payload", lkal.String("overwrite"))), resource.ApplyOptions{CreateOnly: true})
			var ee *envelope.Error
			if !errors.As(err, &ee) || ee.Kind != envelope.ErrConflict || ee.Path != resource.RevisionPath || !resource.IsTransientCASConflict(err) {
				t.Fatalf("Apply(CreateOnly, existing, %s) = %v, want CAS conflict", tc.name, err)
			}
			if errors.Is(err, resource.ErrExists) || errors.Is(err, ownership.ErrOwnershipConflict) {
				t.Fatalf("Apply(CreateOnly, existing, %s) returned wrong class: %v", tc.name, err)
			}
		}

		// Stored content must remain untouched.
		got, err := objs.Get(ctx, obj)
		if err != nil {
			t.Fatalf("Get(once): %v", err)
		}
		gotSpec, _ := getRecordField(got, "spec")
		if v := getStringField(gotSpec, "payload"); v != "initial" {
			t.Fatalf("spec/payload = %q after CreateOnly conflicts, want %q", v, "initial")
		}

		// 5. Mutual exclusion and Prune rejection also hold when target already exists.
		if _, err := objs.Apply(ctx, alice, adrWorkloadDoc("once", 1, f("payload", lkal.String("v2"))), resource.ApplyOptions{CreateOnly: true}); !errors.Is(err, ownership.ErrInvalidInput) {
			t.Fatalf("Apply(existing, CreateOnly+rev) = %v, want K101", err)
		}
		if _, err := objs.Prune(ctx, alice, adrWorkloadDoc("once", 0, f("payload", lkal.String("v1"))), resource.ApplyOptions{CreateOnly: true}); !errors.Is(err, ownership.ErrInvalidInput) {
			t.Fatalf("Prune(existing, CreateOnly) = %v, want K101", err)
		}

		// 6. Default Apply (CreateOnly: false) on existing target by same actor still upserts.
		resUpsert, err := objs.Apply(ctx, alice, adrWorkloadDoc("once", 0, f("payload", lkal.String("updated"))), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("Apply(default upsert): %v", err)
		}
		if resUpsert.Created {
			t.Fatal("default Apply on existing target reported Created=true")
		}
		upSpec, _ := getRecordField(resUpsert.Object, "spec")
		if v := getStringField(upSpec, "payload"); v != "updated" {
			t.Fatalf("spec/payload after default upsert = %q, want %q", v, "updated")
		}
	})
}

func TestMemObjectsADR0052(t *testing.T) {
	checkObjectsADR0052(t, func(t *testing.T) tenant.Store {
		t.Helper()
		return memstore.New()
	})

	// Verify ModRev==0 CAS conflict when another writer creates between CreateOnly Apply's Get and Txn.
	t.Run("CreateOnlyConcurrentCreationRaceReturnsCASConflict", func(t *testing.T) {
		ctx := context.Background()
		st := memstore.New()
		cfg, alice, _, _ := adr0052Config()
		racer := resource.NewObjects(st, cfg)

		hs := &hookedTenantStore{
			Store: st,
			onTxn: func(_ int32, callCtx context.Context, _ []store.Cmp, _ []store.Op) (bool, store.Rev, error, bool) {
				// Simulate concurrent creator landing before this Txn runs.
				if _, err := racer.Create(callCtx, alice, adrWorkloadDoc("raced", 0, f("payload", lkal.String("winner")))); err != nil {
					t.Errorf("concurrent Create: %v", err)
				}
				return false, 0, nil, false
			},
		}
		objs := resource.NewObjects(hs, cfg)
		_, err := objs.Apply(ctx, alice, adrWorkloadDoc("raced", 0, f("payload", lkal.String("loser"))), resource.ApplyOptions{CreateOnly: true})
		var ee *envelope.Error
		if !errors.As(err, &ee) || ee.Kind != envelope.ErrConflict || ee.Path != resource.RevisionPath || !resource.IsTransientCASConflict(err) {
			t.Fatalf("CreateOnly race err = %v, want CAS conflict", err)
		}
	})
}
