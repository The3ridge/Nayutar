package resource

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/Kaikei-e/LKAL"

	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
)

func TestMapTxnErrKeepsTermFenceErrorsOutOfK502(t *testing.T) {
	stale := &leader.StaleTermError{Key: "/sys/leaders/reconciler/term", Detail: "taken over"}
	readFailed := fmt.Errorf("%w: boom", leader.ErrFenceReadFailed)
	for _, in := range []error{stale, readFailed} {
		got := mapTxnErr("update", in)
		var oe *ownership.Error
		if errors.As(got, &oe) {
			t.Errorf("mapTxnErr(%v) wrapped in ownership error code %s", in, oe.Code)
		}
		if !errors.Is(got, in) {
			t.Errorf("mapTxnErr(%v) = %v, lost the cause", in, got)
		}
	}
	if got := mapTxnErr("update", readFailed); !errors.Is(got, ErrReadFailed) {
		t.Errorf("mapTxnErr(leader.ErrFenceReadFailed) = %v, want ErrReadFailed", got)
	}
	if got := mapTxnErr("update", stale); errors.Is(got, ErrReadFailed) {
		t.Errorf("mapTxnErr(leader.ErrStaleTerm) = %v, must not match ErrReadFailed", got)
	}
}

func TestMapTxnErrPrecedenceAndFenceReadFailures(t *testing.T) {
	genericErr := errors.New("quorum lost")
	stale := &leader.StaleTermError{Key: "/sys/leaders/reconciler/term", Detail: "taken over"}

	t.Run("FenceReadFailedWrapsErrReadFailedAndPreservesCause", func(t *testing.T) {
		sentinels := []struct {
			name     string
			sentinel error
		}{
			{"TenantFenceReadFailed", tenant.ErrFenceReadFailed},
			{"LeaderFenceReadFailed", leader.ErrFenceReadFailed},
		}
		causes := []struct {
			name string
			err  error
		}{
			{"Generic", genericErr},
			{"DeadlineExceeded", context.DeadlineExceeded},
			{"ErrTooLarge", store.ErrTooLarge},
			{"ErrInvalidArgument", store.ErrInvalidArgument},
			{"ErrCompacted", store.ErrCompacted},
		}
		for _, s := range sentinels {
			for _, c := range causes {
				t.Run(s.name+"/"+c.name, func(t *testing.T) {
					in := fmt.Errorf("%w: key: %w", s.sentinel, c.err)
					got := mapTxnErr("update o/core/workload/web", in)
					var oe *ownership.Error
					if errors.As(got, &oe) {
						t.Fatalf("mapTxnErr wrapped fence read failure in ownership error %s: %v", oe.Code, got)
					}
					if !errors.Is(got, ErrReadFailed) {
						t.Fatalf("mapTxnErr = %v, want ErrReadFailed", got)
					}
					if !errors.Is(got, s.sentinel) {
						t.Fatalf("mapTxnErr = %v, want sentinel %v", got, s.sentinel)
					}
					if !errors.Is(got, c.err) {
						t.Fatalf("mapTxnErr = %v, want cause %v", got, c.err)
					}
				})
			}
		}
	})

	t.Run("FiveTierPrecedence", func(t *testing.T) {
		// Tier 1 (leader.ErrStaleTerm) beats Tier 2, Tier 3, Tier 4.
		for name, in := range map[string]error{
			"StaleOverTenantFenced":     fmt.Errorf("%w: %w", stale, tenant.ErrFenced),
			"StaleOverTenantFenceRead":  fmt.Errorf("%w: %w", stale, tenant.ErrFenceReadFailed),
			"StaleOverLeaderFenceRead":  fmt.Errorf("%w: %w", stale, leader.ErrFenceReadFailed),
			"StaleOverTooLarge":         fmt.Errorf("%w: %w", stale, store.ErrTooLarge),
			"TenantFencedOverFenceRead": fmt.Errorf("%w: %w", tenant.ErrFenced, tenant.ErrFenceReadFailed),
			"TenantFencedOverTooLarge":  fmt.Errorf("%w: %w", tenant.ErrFenced, store.ErrTooLarge),
			"BareErrTooLarge":           fmt.Errorf("txn: %w", store.ErrTooLarge),
			"BareErrInvalidArgument":    fmt.Errorf("txn: %w", store.ErrInvalidArgument),
		} {
			got := mapTxnErr("update", in)
			var oe *ownership.Error
			if errors.As(got, &oe) {
				t.Errorf("%s: unexpectedly wrapped in ownership error %s", name, oe.Code)
			}
			if errors.Is(got, ErrReadFailed) {
				t.Errorf("%s: unexpectedly wrapped in ErrReadFailed: %v", name, got)
			}
			if !errors.Is(got, in) {
				t.Errorf("%s: lost cause %v in %v", name, in, got)
			}
		}

		// Tier 5 (default): ordinary unknown errors still become K502.
		for name, in := range map[string]error{
			"GenericTimeout":   errors.New("timeout"),
			"DeadlineExceeded": context.DeadlineExceeded,
			"Canceled":         context.Canceled,
			"ErrCompacted":     store.ErrCompacted,
		} {
			got := mapTxnErr("update", in)
			var oe *ownership.Error
			if !errors.As(got, &oe) || oe.Code != ownership.CodeIndeterminateOutcome {
				t.Errorf("%s: got %v, want K502 ownership.Error", name, got)
			}
			if !errors.Is(got, ownership.ErrIndeterminateOutcome) {
				t.Errorf("%s: got %v, want ErrIndeterminateOutcome", name, got)
			}
			if !errors.Is(got, in) {
				t.Errorf("%s: lost cause %v in %v", name, in, got)
			}
			if errors.Is(got, ErrReadFailed) {
				t.Errorf("%s: K502 must not match ErrReadFailed: %v", name, got)
			}
		}
	})
}

var termFenceTestSchemas = func() Schemas {
	workload, err := CompileKindSchema("workload-term-fence.schema.lkal", []byte(`@lkal "0.1"
lkal-schema = "0.2"

root {
  field "spec" {
    type = .record
    field "replicas" { type = .int, default = 3 }
    field "payload" { type = .string }
    field "secretRef" { type = .ref, targets = [&secret] }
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
	secret, err := CompileKindSchema("secret-term-fence.schema.lkal", []byte(`@lkal "0.1"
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
	return Schemas{
		"workload": workload,
		"secret":   secret,
	}
}()

type termFenceAllowAllAuthorizer struct{}

func (termFenceAllowAllAuthorizer) Authorize(refs.Request) bool { return true }

type postRejectFenceStore struct {
	store.Store
	tenantKey      string
	termKey        string
	armBumpTenant  atomic.Bool
	armBumpTerm    atomic.Bool
	failTenantGet  atomic.Bool
	failTermGet    atomic.Bool
	fenceGetErr    error
	txnCalls       atomic.Int64
	tenantGetFails atomic.Int64
	termGetFails   atomic.Int64
	bumpRev        atomic.Int64
	directTooLarge atomic.Bool
	maxOpsOnTxn    int
}

func (s *postRejectFenceStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	if s.armBumpTenant.CompareAndSwap(true, false) {
		ok, rev, err := s.Store.Txn(ctx, nil, []store.Op{{
			Type:  store.OpPut,
			Key:   s.tenantKey,
			Value: []byte(`{"$lkal":"0.1","state":{"$enum":"terminating"}}`),
		}})
		if err != nil || !ok {
			return false, 0, fmt.Errorf("bump tenant key: ok=%t err=%w", ok, err)
		}
		s.bumpRev.Store(int64(rev))
		s.failTenantGet.Store(true)
	}
	if s.armBumpTerm.CompareAndSwap(true, false) {
		raw, err := leader.EncodeTerm(leader.TermRecord{
			Holder:    "r2",
			Principal: "spiffe://nayutar.local/controller/workload",
			TermSeq:   2,
			State:     leader.StateActive,
		})
		if err != nil {
			return false, 0, err
		}
		ok, rev, err := s.Store.Txn(ctx, nil, []store.Op{{
			Type:  store.OpPut,
			Key:   s.termKey,
			Value: raw,
		}})
		if err != nil || !ok {
			return false, 0, fmt.Errorf("bump term key: ok=%t err=%w", ok, err)
		}
		s.bumpRev.Store(int64(rev))
		s.failTermGet.Store(true)
	}
	s.txnCalls.Add(1)
	if s.directTooLarge.Load() && s.maxOpsOnTxn > 0 && len(ops) > s.maxOpsOnTxn {
		return false, 0, store.ErrTooLarge
	}
	return s.Store.Txn(ctx, cmps, ops)
}

func (s *postRejectFenceStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	if key == s.tenantKey && s.failTenantGet.Load() {
		s.tenantGetFails.Add(1)
		return store.KV{}, 0, s.fenceGetErr
	}
	if key == s.termKey && s.failTermGet.Load() {
		s.termGetFails.Add(1)
		return store.KV{}, 0, s.fenceGetErr
	}
	return s.Store.Get(ctx, key, atRev)
}

func tfField(k string, v lkal.Value) lkal.Field { return lkal.Field{Key: k, Value: v} }
func tfRec(fs ...lkal.Field) lkal.Record        { return lkal.Record{Fields: fs} }

func tfWorkloadDoc(name string, specFields ...lkal.Field) lkal.Record {
	fields := []lkal.Field{
		tfField("meta", tfRec(tfField("kind", lkal.String("workload")), tfField("name", lkal.String(name)))),
	}
	if specFields != nil {
		fields = append(fields, tfField("spec", tfRec(specFields...)))
	}
	return tfRec(fields...)
}

func tfObjectsConfig(alice identity.Principal) Config {
	clk := sim.NewFakeClock(sim.DefaultEpoch)
	return Config{
		Now:        clk.Now,
		Rand:       sim.RandReader(sim.NewDetRand(7)),
		Tenant:     "acme",
		Schemas:    termFenceTestSchemas,
		Authorizer: termFenceAllowAllAuthorizer{},
		ScopeResolver: func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
			if p == alice {
				actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
				if err != nil {
					return "", ownership.Scope{}, err
				}
				return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
			}
			return "", ownership.Scope{}, errors.New("unknown principal")
		},
	}
}

func TestObjectsPostRejectionTenantFenceReadFailureAll11Entrances(t *testing.T) {
	alice := identity.Principal{Type: "User", ID: "alice"}
	webObj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "workload", Name: "web"}
	corruptObj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "workload", Name: "corrupt"}
	const tenantKey = "/sys/tenants/acme"

	leafExpect := func(t *testing.T, exp ownership.Explanation, path string) string {
		t.Helper()
		for _, lf := range exp.Leaves {
			if lf.Path.String() == path {
				return lf.Expect
			}
		}
		t.Fatalf("missing leaf %q in explanation", path)
		return ""
	}

	entrances := []struct {
		name string
		run  func(ctx context.Context, objs *Objects, exp ownership.Explanation) error
	}{
		{"Create", func(ctx context.Context, objs *Objects, _ ownership.Explanation) error {
			_, err := objs.Create(ctx, alice, tfWorkloadDoc("fresh", tfField("replicas", lkal.Int(2)), tfField("secretRef", lkal.Ref{"secret", "db"})))
			return err
		}},
		{"Update", func(ctx context.Context, objs *Objects, _ ownership.Explanation) error {
			_, err := objs.Update(ctx, alice, tfWorkloadDoc("web", tfField("replicas", lkal.Int(4)), tfField("payload", lkal.String("v2")), tfField("secretRef", lkal.Ref{"secret", "db"})))
			return err
		}},
		{"Patch", func(ctx context.Context, objs *Objects, _ ownership.Explanation) error {
			_, err := objs.Patch(ctx, alice, webObj, []patch.Op{{Kind: patch.OpSet, Path: "spec/replicas", Value: lkal.Int(5)}})
			return err
		}},
		{"Delete", func(ctx context.Context, objs *Objects, _ ownership.Explanation) error {
			return objs.Delete(ctx, webObj, 0)
		}},
		{"DeleteScan", func(ctx context.Context, objs *Objects, _ ownership.Explanation) error {
			return objs.Delete(ctx, corruptObj, 0)
		}},
		{"UpdateStatus", func(ctx context.Context, objs *Objects, _ ownership.Explanation) error {
			doc := tfRec(
				tfField("meta", tfRec(tfField("kind", lkal.String("workload")), tfField("name", lkal.String("web")))),
				tfField("status", tfRec(tfField("phase", lkal.String("Ready")))),
			)
			_, err := objs.UpdateStatus(ctx, doc)
			return err
		}},
		{"PatchStatus", func(ctx context.Context, objs *Objects, _ ownership.Explanation) error {
			_, err := objs.PatchStatus(ctx, webObj, []patch.Op{{Kind: patch.OpSet, Path: "status/phase", Value: lkal.String("Ready")}})
			return err
		}},
		{"ApplyCreate", func(ctx context.Context, objs *Objects, _ ownership.Explanation) error {
			_, err := objs.Apply(ctx, alice, tfWorkloadDoc("fresh-apply", tfField("payload", lkal.String("v1"))), ApplyOptions{})
			return err
		}},
		{"ApplyExisting", func(ctx context.Context, objs *Objects, _ ownership.Explanation) error {
			_, err := objs.Apply(ctx, alice, tfWorkloadDoc("web", tfField("payload", lkal.String("v2"))), ApplyOptions{})
			return err
		}},
		{"ApplyExactCreate", func(ctx context.Context, objs *Objects, _ ownership.Explanation) error {
			_, err := objs.ApplyExact(ctx, alice, tfWorkloadDoc("fresh-exact", tfField("payload", lkal.String("v1"))), ApplyOptions{})
			return err
		}},
		{"ApplyExactExisting", func(ctx context.Context, objs *Objects, _ ownership.Explanation) error {
			_, err := objs.ApplyExact(ctx, alice, tfWorkloadDoc("web", tfField("replicas", lkal.Int(6))), ApplyOptions{})
			return err
		}},
		{"Prune", func(ctx context.Context, objs *Objects, _ ownership.Explanation) error {
			_, err := objs.Prune(ctx, alice, tfWorkloadDoc("web", tfField("replicas", lkal.Int(2))), ApplyOptions{})
			return err
		}},
		{"Adopt", func(ctx context.Context, objs *Objects, exp ownership.Explanation) error {
			_, err := objs.Adopt(ctx, alice, webObj, ResolveOptions{
				Path:             "spec/payload",
				Expect:           leafExpect(t, exp, "spec/payload"),
				ExpectedOwnerRev: store.Rev(exp.OwnerRevision),
			})
			return err
		}},
		{"Release", func(ctx context.Context, objs *Objects, exp ownership.Explanation) error {
			_, err := objs.Release(ctx, alice, webObj, ResolveOptions{
				Path:             "spec/payload",
				Expect:           leafExpect(t, exp, "spec/payload"),
				ExpectedOwnerRev: store.Rev(exp.OwnerRevision),
			})
			return err
		}},
	}

	causes := []struct {
		name string
		err  error
	}{
		{"QuorumLost", errors.New("quorum lost")},
		{"ErrTooLarge", store.ErrTooLarge},
	}

	for _, cause := range causes {
		for _, tc := range entrances {
			t.Run(tc.name+"/"+cause.name, func(t *testing.T) {
				ctx := context.Background()
				raw := memstore.New()
				st := &postRejectFenceStore{Store: raw, tenantKey: tenantKey, fenceGetErr: cause.err}
				reg := tenant.NewRegistry(st)
				if err := reg.Register(ctx, "acme"); err != nil {
					t.Fatal(err)
				}
				v, err := reg.View(ctx, "acme")
				if err != nil {
					t.Fatal(err)
				}
				objs := NewObjects(v, tfObjectsConfig(alice))

				secretDoc := tfRec(
					tfField("meta", tfRec(tfField("kind", lkal.String("secret")), tfField("name", lkal.String("db")))),
					tfField("spec", tfRec(tfField("data", lkal.String("ok")))),
				)
				if _, err := objs.Create(ctx, alice, secretDoc); err != nil {
					t.Fatalf("seed secret: %v", err)
				}
				if _, err := objs.Create(ctx, alice, tfWorkloadDoc("web",
					tfField("replicas", lkal.Int(2)),
					tfField("payload", lkal.String("v1")),
					tfField("secretRef", lkal.Ref{"secret", "db"}),
				)); err != nil {
					t.Fatalf("seed workload: %v", err)
				}
				exp, err := objs.Explain(ctx, webObj, 0)
				if err != nil {
					t.Fatalf("seed explain: %v", err)
				}
				corruptKey, _ := (keyspace.Key{Family: keyspace.FamilyObject, Tenant: "acme", Object: corruptObj}).Encode()
				brKey, _ := (keyspace.Key{
					Family: keyspace.FamilyBackRef,
					Tenant: "acme",
					Object: keyspace.Object{Group: keyspace.CoreGroup, Kind: "secret", Name: "db"},
					Source: corruptObj,
				}).Encode()
				if _, _, err := raw.Txn(ctx, nil, []store.Op{
					{Type: store.OpPut, Key: corruptKey, Value: []byte(`{"not":"valid lkal"}`)},
					{Type: store.OpPut, Key: brKey, Value: []byte{}},
				}); err != nil {
					t.Fatalf("seed corrupt object: %v", err)
				}

				txnsBefore := st.txnCalls.Load()
				st.armBumpTenant.Store(true)
				err = tc.run(ctx, objs, exp)
				if err == nil {
					t.Fatalf("%s: expected error, got nil", tc.name)
				}
				if st.txnCalls.Load() != txnsBefore+1 {
					t.Fatalf("%s: txnCalls = %d, want %d", tc.name, st.txnCalls.Load(), txnsBefore+1)
				}
				if st.tenantGetFails.Load() != 1 {
					t.Fatalf("%s: tenantGetFails = %d, want 1", tc.name, st.tenantGetFails.Load())
				}
				if !errors.Is(err, ErrReadFailed) {
					t.Fatalf("%s: err = %v, want ErrReadFailed", tc.name, err)
				}
				if !errors.Is(err, tenant.ErrFenceReadFailed) {
					t.Fatalf("%s: err = %v, want tenant.ErrFenceReadFailed", tc.name, err)
				}
				if !errors.Is(err, cause.err) {
					t.Fatalf("%s: err = %v, want cause %v", tc.name, err, cause.err)
				}
				var oe *ownership.Error
				if errors.As(err, &oe) || errors.Is(err, ownership.ErrIndeterminateOutcome) {
					t.Fatalf("%s: fence read failure must not map to K502: %v", tc.name, err)
				}
				if IsTransientCASConflict(err) {
					t.Fatalf("%s: fence read failure must not match IsTransientCASConflict: %v", tc.name, err)
				}
				nowRev, err := raw.CurrentRev(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if int64(nowRev) != st.bumpRev.Load() {
					t.Fatalf("%s: write applied after rejected Txn: rev %d != bumpRev %d", tc.name, nowRev, st.bumpRev.Load())
				}
			})
		}
	}
}

func TestDeleteScanningBackRefsFenceReadTooLargeDoesNotHalve(t *testing.T) {
	alice := identity.Principal{Type: "User", ID: "alice"}
	corruptObj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "workload", Name: "corrupt"}
	const (
		tenantKey = "/sys/tenants/acme"
		termKey   = "/sys/leaders/reconciler/term"
	)

	seedCorruptWithBackRefs := func(t *testing.T, raw store.Store, count int) (string, []string) {
		t.Helper()
		ctx := context.Background()
		corruptKey, err := (keyspace.Key{Family: keyspace.FamilyObject, Tenant: "acme", Object: corruptObj}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		ops := []store.Op{{Type: store.OpPut, Key: corruptKey, Value: []byte(`{"not":"valid lkal"}`)}}
		brKeys := make([]string, count)
		for i := range count {
			bk, err := (keyspace.Key{
				Family: keyspace.FamilyBackRef,
				Tenant: "acme",
				Object: keyspace.Object{Group: keyspace.CoreGroup, Kind: "secret", Name: fmt.Sprintf("db-%d", i)},
				Source: corruptObj,
			}).Encode()
			if err != nil {
				t.Fatal(err)
			}
			brKeys[i] = bk
			ops = append(ops, store.Op{Type: store.OpPut, Key: bk, Value: []byte{}})
		}
		if ok, _, err := raw.Txn(ctx, nil, ops); err != nil || !ok {
			t.Fatalf("seed corrupt + backrefs: ok=%t err=%v", ok, err)
		}
		return corruptKey, brKeys
	}

	assertUntouched := func(t *testing.T, raw store.Store, corruptKey string, brKeys []string) {
		t.Helper()
		ctx := context.Background()
		if _, _, err := raw.Get(ctx, corruptKey, 0); err != nil {
			t.Fatalf("corrupt key missing: %v", err)
		}
		for _, bk := range brKeys {
			if _, _, err := raw.Get(ctx, bk, 0); err != nil {
				t.Fatalf("backref key %s missing: %v", bk, err)
			}
		}
	}

	t.Run("TenantFenceReadErrTooLarge", func(t *testing.T) {
		ctx := context.Background()
		raw := memstore.New()
		st := &postRejectFenceStore{Store: raw, tenantKey: tenantKey, fenceGetErr: store.ErrTooLarge}
		reg := tenant.NewRegistry(st)
		if err := reg.Register(ctx, "acme"); err != nil {
			t.Fatal(err)
		}
		v, err := reg.View(ctx, "acme")
		if err != nil {
			t.Fatal(err)
		}
		corruptKey, brKeys := seedCorruptWithBackRefs(t, raw, 4)

		objs := NewObjects(v, tfObjectsConfig(alice))
		txnsBefore := st.txnCalls.Load()
		st.armBumpTenant.Store(true)
		err = objs.Delete(ctx, corruptObj, 0)
		if st.txnCalls.Load() != txnsBefore+1 {
			t.Fatalf("txnCalls = %d, want %d (must not halve batch on fence read ErrTooLarge)", st.txnCalls.Load(), txnsBefore+1)
		}
		if st.tenantGetFails.Load() != 1 {
			t.Fatalf("tenantGetFails = %d, want 1", st.tenantGetFails.Load())
		}
		if !errors.Is(err, ErrReadFailed) || !errors.Is(err, tenant.ErrFenceReadFailed) || !errors.Is(err, store.ErrTooLarge) {
			t.Fatalf("err = %v, want ErrReadFailed wrapping tenant.ErrFenceReadFailed wrapping ErrTooLarge", err)
		}
		if errors.Is(err, ownership.ErrIndeterminateOutcome) {
			t.Fatalf("err = %v, must not be K502", err)
		}
		assertUntouched(t, raw, corruptKey, brKeys)
	})

	t.Run("LeaderFenceReadErrTooLarge", func(t *testing.T) {
		ctx := context.Background()
		raw := memstore.New()
		coord := leader.NewCoordinator(raw, sim.NewFakeClock(sim.DefaultEpoch))
		lease, err := coord.Acquire(ctx, leader.RoleReconciler, "r1", "spiffe://nayutar.local/controller/workload", 15000, 0, 0)
		if err != nil {
			t.Fatalf("Acquire: %v", err)
		}
		st := &postRejectFenceStore{Store: raw, tenantKey: tenantKey, termKey: termKey, fenceGetErr: store.ErrTooLarge}
		fenced, err := leader.Fence(ctx, st, leader.RoleReconciler, lease.TermModRev)
		if err != nil {
			t.Fatalf("Fence: %v", err)
		}
		reg := tenant.NewRegistry(fenced)
		if err := reg.Register(ctx, "acme"); err != nil {
			t.Fatal(err)
		}
		v, err := reg.View(ctx, "acme")
		if err != nil {
			t.Fatal(err)
		}
		corruptKey, brKeys := seedCorruptWithBackRefs(t, raw, 4)

		objs := NewObjects(v, tfObjectsConfig(alice))
		txnsBefore := st.txnCalls.Load()
		st.armBumpTerm.Store(true)
		err = objs.Delete(ctx, corruptObj, 0)
		if st.txnCalls.Load() != txnsBefore+1 {
			t.Fatalf("txnCalls = %d, want %d (must not halve batch on leader fence read ErrTooLarge)", st.txnCalls.Load(), txnsBefore+1)
		}
		if st.termGetFails.Load() != 1 {
			t.Fatalf("termGetFails = %d, want 1", st.termGetFails.Load())
		}
		if !errors.Is(err, ErrReadFailed) || !errors.Is(err, leader.ErrFenceReadFailed) || !errors.Is(err, store.ErrTooLarge) {
			t.Fatalf("err = %v, want ErrReadFailed wrapping leader.ErrFenceReadFailed wrapping ErrTooLarge", err)
		}
		if errors.Is(err, ownership.ErrIndeterminateOutcome) {
			t.Fatalf("err = %v, must not be K502", err)
		}
		assertUntouched(t, raw, corruptKey, brKeys)
	})

	t.Run("ActualTxnErrTooLargeStillHalves", func(t *testing.T) {
		ctx := context.Background()
		raw := memstore.New()
		st := &postRejectFenceStore{Store: raw, tenantKey: tenantKey, maxOpsOnTxn: 2}
		reg := tenant.NewRegistry(st)
		if err := reg.Register(ctx, "acme"); err != nil {
			t.Fatal(err)
		}
		v, err := reg.View(ctx, "acme")
		if err != nil {
			t.Fatal(err)
		}
		corruptKey, brKeys := seedCorruptWithBackRefs(t, raw, 4)

		objs := NewObjects(v, tfObjectsConfig(alice))
		st.directTooLarge.Store(true)
		if err := objs.Delete(ctx, corruptObj, 0); err != nil {
			t.Fatalf("Delete with real batch ErrTooLarge = %v, want nil after halving", err)
		}
		if _, _, err := raw.Get(ctx, corruptKey, 0); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("corrupt key after Delete = %v, want ErrNotFound", err)
		}
		for _, bk := range brKeys {
			if _, _, err := raw.Get(ctx, bk, 0); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("backref key %s after Delete = %v, want ErrNotFound", bk, err)
			}
		}
	})
}
