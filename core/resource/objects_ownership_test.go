package resource_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
)

func checkObjectsOwnership(t *testing.T, newStore func(*testing.T) tenant.Store) {
	t.Helper()

	alice := identity.Principal{Type: "User", ID: "alice"}
	bob := identity.Principal{Type: "User", ID: "bob"}
	hpa := identity.Principal{Type: "ServiceAccount", ID: "hpa"}

	resolver := func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
		actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
		if err != nil {
			return "", ownership.Scope{}, err
		}
		switch p {
		case alice, bob:
			return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
		case hpa:
			r, err := ownership.NewExactRule(ownership.Path{"spec", "replicas"}, ownership.PermSet|ownership.PermOwn|ownership.PermResolve)
			if err != nil {
				return "", ownership.Scope{}, err
			}
			return ownership.ActorID(actor), ownership.MustNewScope(r), nil
		default:
			return "", ownership.Scope{}, errors.New("unknown principal")
		}
	}

	t.Run("ApplyPruneDefaultsOrderedSetAndMetadataOnlyCAS", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		st := newStore(t)
		cfg, _ := patchObjectsConfig()
		cfg.ScopeResolver = resolver
		objs := resource.NewObjects(st, cfg)
		obj := keyspace.Object{Group: "core", Kind: "workload", Name: "api"}

		// Unknown principal fails closed with K401.
		if _, err := objs.Apply(ctx, identity.Principal{}, workloadCand("api", 2), resource.ApplyOptions{}); !errors.Is(err, ownership.ErrPolicyDenied) {
			t.Fatalf("Apply(unknown principal) = %v, want K401", err)
		}

		// Nested empty record in Apply declaration fails with K102.
		badNested := rec(
			f("meta", rec(f("kind", lkal.String("workload")), f("name", lkal.String("api")))),
			f("spec", rec(f("probe", rec()))),
		)
		if _, err := objs.Apply(ctx, alice, badNested, resource.ApplyOptions{}); !errors.Is(err, ownership.ErrEmptyRecord) {
			t.Fatalf("Apply(nested empty) = %v, want K102", err)
		}

		// Alice creates via Apply omitting defaulted spec/replicas and spec/plugin/a/enabled.
		aliceDecl1 := rec(
			f("meta", rec(
				f("kind", lkal.String("workload")),
				f("name", lkal.String("api")),
				f("labels", rec(f("env", lkal.String("prod")))),
			)),
			f("spec", rec(
				f("probe", rec(f("path", lkal.String("/healthz")))),
				f("plugin", rec(
					f("a", rec(f("order", lkal.Int(10)))),
				)),
			)),
		)
		res1, err := objs.Apply(ctx, alice, aliceDecl1, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("Apply(create): %v", err)
		}
		if !res1.Created || res1.OwnerRevision < 1 {
			t.Fatalf("Apply(create) = (created=%v ownerRev=%d)", res1.Created, res1.OwnerRevision)
		}
		spec1, _ := getRecordField(res1.Object, "spec")
		if got := getIntField(spec1, "replicas"); got != 3 {
			t.Fatalf("default replicas = %d, want 3", got)
		}

		// Explain shows defaulted fields as StateDefaulted and Alice's leaves as StateOwned/Created.
		exp1, err := objs.Explain(ctx, obj, 0)
		if err != nil {
			t.Fatalf("Explain(1): %v", err)
		}
		findLeaf := func(exp ownership.Explanation, path string) ownership.LeafExplanation {
			for _, lf := range exp.Leaves {
				if lf.Path.String() == path {
					return lf
				}
			}
			t.Fatalf("leaf %s missing from explain %+v", path, exp.Leaves)
			return ownership.LeafExplanation{}
		}
		if lf := findLeaf(exp1, "spec/replicas"); lf.State != ownership.StateDefaulted {
			t.Fatalf("spec/replicas state = %s, want defaulted", lf.State)
		}
		if lf := findLeaf(exp1, "spec/plugin/a/enabled"); lf.State != ownership.StateDefaulted {
			t.Fatalf("spec/plugin/a/enabled state = %s, want defaulted", lf.State)
		}
		if lf := findLeaf(exp1, "spec/plugin/a/order"); lf.State != ownership.StateOwned || lf.Owner != "ext:4:User:alice" || lf.Origin != ownership.OriginCreated {
			t.Fatalf("spec/plugin/a/order = %+v, want (ext:4:User:alice, created)", lf)
		}

		// HPA (scoped strictly to spec/replicas) claims defaulted spec/replicas = 5 without K206.
		hpaDecl := rec(
			f("meta", rec(f("kind", lkal.String("workload")), f("name", lkal.String("api")))),
			f("spec", rec(f("replicas", lkal.Int(5)))),
		)
		resHPA, err := objs.Apply(ctx, hpa, hpaDecl, resource.ApplyOptions{
			Expect:           exp1.Expect,
			ExpectedOwnerRev: res1.OwnerRevision,
		})
		if err != nil {
			t.Fatalf("Apply(hpa): %v", err)
		}
		if resHPA.Created {
			t.Fatal("HPA apply reported Created=true on existing object")
		}
		// HPA attempting to write spec/probe/path fails with K201 (Alice owns it; K201 > K401).
		hpaBad := rec(
			f("meta", rec(f("kind", lkal.String("workload")), f("name", lkal.String("api")))),
			f("spec", rec(f("replicas", lkal.Int(6)), f("probe", rec(f("path", lkal.String("/bad")))))),
		)
		if _, err := objs.Apply(ctx, hpa, hpaBad, resource.ApplyOptions{}); !errors.Is(err, ownership.ErrOwnershipConflict) {
			t.Fatalf("HPA foreign overlap = %v, want K201", err)
		}
		// HPA attempting to write unowned spec/ratio outside its scope fails with K401.
		hpaOutOfScope := rec(
			f("meta", rec(f("kind", lkal.String("workload")), f("name", lkal.String("api")))),
			f("spec", rec(f("replicas", lkal.Int(5)), f("ratio", lkal.Decimal("1.5")))),
		)
		if _, err := objs.Apply(ctx, hpa, hpaOutOfScope, resource.ApplyOptions{}); !errors.Is(err, ownership.ErrPolicyDenied) {
			t.Fatalf("HPA out of scope = %v, want K401", err)
		}

		// Alice retires spec/plugin/a and meta/labels/env: Apply emits K604 and does not delete.
		aliceDecl2 := rec(
			f("meta", rec(f("kind", lkal.String("workload")), f("name", lkal.String("api")))),
			f("spec", rec(f("probe", rec(f("path", lkal.String("/healthz")))))),
		)
		resApplyRetire, err := objs.Apply(ctx, alice, aliceDecl2, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("Apply(retire): %v", err)
		}
		hasK604 := false
		for _, d := range resApplyRetire.Diagnostics {
			if d.Code == ownership.CodePruneRequired {
				hasK604 = true
			}
		}
		if !hasK604 {
			t.Fatalf("expected K604 notice on Apply, got %+v", resApplyRetire.Diagnostics)
		}

		// Alice runs Prune: removes ordered-set element spec/plugin/a (with defaulted enabled) and meta/labels/env!
		resPrune, err := objs.Prune(ctx, alice, aliceDecl2, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("Prune(alice): %v", err)
		}
		specPruned, _ := getRecordField(resPrune.Object, "spec")
		if _, exists := getField(specPruned, "plugin"); exists {
			t.Fatal("spec/plugin was not bottom-up pruned")
		}
		if got := getIntField(specPruned, "replicas"); got != 5 {
			t.Fatalf("HPA replicas after Alice prune = %d, want 5", got)
		}

		// Explicit Release by Alice on spec/probe/path must NOT modify o/ ModRev (metadata-only CAS)!
		expBeforeRel, err := objs.Explain(ctx, obj, 0)
		if err != nil {
			t.Fatalf("Explain before release: %v", err)
		}
		pathLeaf := findLeaf(expBeforeRel, "spec/probe/path")
		relRes, err := objs.Release(ctx, alice, obj, resource.ResolveOptions{
			Path:             "spec/probe/path",
			Expect:           pathLeaf.Expect,
			ExpectedOwnerRev: store.Rev(expBeforeRel.OwnerRevision),
		})
		if err != nil {
			t.Fatalf("Release: %v", err)
		}
		if relRes.Explanation.Revision != expBeforeRel.Revision {
			t.Fatalf("Release mutated o/ ModRev %d -> %d, want unchanged", expBeforeRel.Revision, relRes.Explanation.Revision)
		}
		if relRes.Explanation.OwnerRevision <= expBeforeRel.OwnerRevision {
			t.Fatalf("Release did not advance ownerRevision: %d -> %d", expBeforeRel.OwnerRevision, relRes.Explanation.OwnerRevision)
		}

		// Bob Patching unowned spec/probe/path to new value fails with K206!
		if _, err := objs.Patch(ctx, bob, obj, []patch.Op{
			{Kind: patch.OpSet, Path: "spec/probe/path", Value: lkal.String("/readyz")},
		}); !errors.Is(err, ownership.ErrUnownedValueConflict) {
			t.Fatalf("Patch unowned mismatch = %v, want K206", err)
		}

		// Bob Adopts spec/probe/path (metadata-only CAS, o/ ModRev stays unchanged!), then Updates it.
		unownedLeaf := findLeaf(relRes.Explanation, "spec/probe/path")
		adoptRes, err := objs.Adopt(ctx, bob, obj, resource.ResolveOptions{
			Path:             "spec/probe/path",
			Expect:           unownedLeaf.Expect,
			ExpectedOwnerRev: store.Rev(relRes.Explanation.OwnerRevision),
		})
		if err != nil {
			t.Fatalf("Adopt: %v", err)
		}
		if adoptRes.Explanation.Revision != expBeforeRel.Revision {
			t.Fatalf("Adopt mutated o/ ModRev %d -> %d, want unchanged", expBeforeRel.Revision, adoptRes.Explanation.Revision)
		}
		if lf := findLeaf(adoptRes.Explanation, "spec/probe/path"); lf.Owner != "ext:4:User:bob" || lf.Origin != ownership.OriginModified {
			t.Fatalf("adopted leaf = %+v, want (ext:4:User:bob, modified)", lf)
		}

		// Bob updates spec/probe/path via Apply -> keeps OriginModified, now succeeds.
		bobApply := rec(
			f("meta", rec(f("kind", lkal.String("workload")), f("name", lkal.String("api")))),
			f("spec", rec(f("probe", rec(f("path", lkal.String("/readyz")))))),
		)
		if _, err := objs.Apply(ctx, bob, bobApply, resource.ApplyOptions{}); err != nil {
			t.Fatalf("Apply(bob after adopt): %v", err)
		}

		// HPA Prune of its own OriginCreated spec/replicas restores schema default = 3 and marks it .defaulted!
		hpaEmpty := rec(
			f("meta", rec(f("kind", lkal.String("workload")), f("name", lkal.String("api")))),
			f("spec", rec()),
		)
		hpaPruneScope := func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
			if p == hpa {
				actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
				if err != nil {
					return "", ownership.Scope{}, err
				}
				r, _ := ownership.NewExactRule(ownership.Path{"spec", "replicas"}, ownership.PermAll)
				return ownership.ActorID(actor), ownership.MustNewScope(r), nil
			}
			return resolver(p, obj)
		}
		cfgPrune := cfg
		cfgPrune.ScopeResolver = hpaPruneScope
		pruneObjs := resource.NewObjects(st, cfgPrune)
		prunedHPA, err := pruneObjs.Prune(ctx, hpa, hpaEmpty, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("Prune(hpa): %v", err)
		}
		specRestored, _ := getRecordField(prunedHPA.Object, "spec")
		if got := getIntField(specRestored, "replicas"); got != 3 {
			t.Fatalf("replicas after HPA prune = %d, want default 3", got)
		}
		expRestored, err := pruneObjs.Explain(ctx, obj, 0)
		if err != nil {
			t.Fatalf("Explain after HPA prune: %v", err)
		}
		if lf := findLeaf(expRestored, "spec/replicas"); lf.State != ownership.StateDefaulted {
			t.Fatalf("spec/replicas after HPA prune = %+v, want defaulted", lf)
		}

		// Delete removes both o/ and own/ atomically.
		if err := objs.Delete(ctx, obj, 0); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		ownKey, _ := (keyspace.Key{Family: keyspace.FamilyOwnership, Tenant: "t", Object: obj}).Rel()
		if _, _, err := st.Get(ctx, ownKey, 0); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("own/ key still present after Delete: %v", err)
		}
	})
}

func TestMemObjectsOwnership(t *testing.T) {
	checkObjectsOwnership(t, func(t *testing.T) tenant.Store {
		t.Helper()
		return memstore.New()
	})
}

func TestObjectsOwnershipDefaultModeAndConflictErrors(t *testing.T) {
	ctx := context.Background()
	st := memstore.New()
	cfg, _ := patchObjectsConfig()
	objs := resource.NewObjects(st, cfg)
	obj := keyspace.Object{Group: "core", Kind: "workload", Name: "def"}

	// Default library mode (ScopeResolver == nil): complete principal maps to DefaultActorID with PermRegular (no PermResolve).
	alice := identity.Principal{Type: "User", ID: "alice"}
	bob := identity.Principal{Type: "User", ID: "bob"}
	if _, err := objs.Create(ctx, alice, workloadCand("def", 4)); err != nil {
		t.Fatalf("Create: %v", err)
	}
	exp, err := objs.Explain(ctx, obj, 0)
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if exp.DefaultOwner != "ext:4:User:alice" {
		t.Fatalf("DefaultOwner = %q, want ext:4:User:alice", exp.DefaultOwner)
	}
	// Release requires PermResolve -> denied in default mode.
	if _, err := objs.Release(ctx, alice, obj, resource.ResolveOptions{
		Path:             "spec/replicas",
		Expect:           exp.Leaves[0].Expect,
		ExpectedOwnerRev: store.Rev(exp.OwnerRevision),
	}); !errors.Is(err, ownership.ErrPolicyDenied) {
		t.Fatalf("Release in default mode = %v, want K401", err)
	}
	// Bob Update modifying Alice's leaf fails with K201.
	if _, err := objs.Update(ctx, bob, workloadCand("def", 9)); !errors.Is(err, ownership.ErrOwnershipConflict) {
		t.Fatalf("Bob Update foreign leaf = %v, want K201", err)
	}
	// CAS failure on Apply/Adopt returns envelope.ErrConflict.
	casObjs := resource.NewObjects(&conflictOnceStore{Store: st}, cfg)
	if _, err := casObjs.Apply(ctx, alice, workloadCand("def", 7), resource.ApplyOptions{}); !errors.Is(err, envelope.ErrConflict) {
		t.Fatalf("Apply CAS conflict = %v, want envelope.ErrConflict", err)
	}
}

func TestObjectsUnitPrincipalBoundary(t *testing.T) {
	ctx := context.Background()
	td, err := identity.ParseTrustDomain("cluster.local")
	if err != nil {
		t.Fatalf("ParseTrustDomain: %v", err)
	}
	foreignTD, err := identity.ParseTrustDomain("other.local")
	if err != nil {
		t.Fatalf("ParseTrustDomain foreign: %v", err)
	}
	unitAlpha, err := identity.NewUnit(td, "alpha", "web")
	if err != nil {
		t.Fatalf("NewUnit alpha: %v", err)
	}
	unitBeta, err := identity.NewUnit(td, "beta", "api")
	if err != nil {
		t.Fatalf("NewUnit beta: %v", err)
	}
	unitForeign, err := identity.NewUnit(foreignTD, "beta", "api")
	if err != nil {
		t.Fatalf("NewUnit foreign: %v", err)
	}

	obj := keyspace.Object{Group: "core", Kind: "workload", Name: "svc"}

	// Seed an existing object in tenant "beta" so Update, Patch, Prune, Adopt, Release have a real target.
	seedTenantBeta := func(t *testing.T, withTrustDomain bool, scopeResolver resource.ScopeResolver) (*resource.Objects, ownership.Explanation, int64) {
		t.Helper()
		st := memstore.New()
		cfg, _ := patchObjectsConfig()
		cfg.Tenant = "beta"
		if withTrustDomain {
			cfg.TrustDomain = td
		}
		admin := identity.Principal{Type: "User", ID: "admin"}
		seedObjs := resource.NewObjects(st, cfg)
		if _, err := seedObjs.Create(ctx, admin, workloadCand("svc", 2)); err != nil {
			t.Fatalf("seed Create: %v", err)
		}
		exp, err := seedObjs.Explain(ctx, obj, 0)
		if err != nil {
			t.Fatalf("seed Explain: %v", err)
		}
		cfg.ScopeResolver = scopeResolver
		return resource.NewObjects(st, cfg), exp, exp.Revision
	}

	badPrincipals := []struct {
		name            string
		withTrustDomain bool
		principal       identity.Principal
	}{
		{"cross-tenant unit", true, unitAlpha.Principal()},
		{"foreign trust domain unit", true, unitForeign.Principal()},
		{"uppercase scheme unit", true, identity.Principal{Type: identity.PrincipalTypeUnit, ID: "SPIFFE://cluster.local/tenant/beta/unit/api"}},
		{"percent-encoded unit", true, identity.Principal{Type: identity.PrincipalTypeUnit, ID: "spiffe://cluster.local/tenant/beta/unit/a%70i"}},
		{"unset TrustDomain fail-closed", false, unitBeta.Principal()},
	}

	for _, tc := range badPrincipals {
		t.Run(tc.name, func(t *testing.T) {
			resolverCalls := 0
			spyResolver := func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
				resolverCalls++
				return "User:admin", ownership.RootScope(ownership.PermAll), nil
			}
			objs, exp, rev := seedTenantBeta(t, tc.withTrustDomain, spyResolver)
			var leafExpect string
			for _, lf := range exp.Leaves {
				if lf.Path.String() == "spec/replicas" {
					leafExpect = lf.Expect
					break
				}
			}

			entrances := []struct {
				name string
				run  func() error
			}{
				{"Create", func() error {
					_, err := objs.Create(ctx, tc.principal, workloadCand("fresh", 1))
					return err
				}},
				{"Update", func() error {
					cand := workloadCand("svc", 5)
					cand = withMetaRev(cand, rev)
					_, err := objs.Update(ctx, tc.principal, cand)
					return err
				}},
				{"Patch", func() error {
					_, err := objs.Patch(ctx, tc.principal, obj, []patch.Op{{Kind: patch.OpSet, Path: "spec/replicas", Value: lkal.Int(5)}})
					return err
				}},
				{"Apply", func() error {
					_, err := objs.Apply(ctx, tc.principal, workloadCand("fresh-apply", 1), resource.ApplyOptions{})
					return err
				}},
				{"ApplyExact", func() error {
					_, err := objs.ApplyExact(ctx, tc.principal, workloadCand("fresh-apply-exact", 1), resource.ApplyOptions{})
					return err
				}},
				{"Prune", func() error {
					_, err := objs.Prune(ctx, tc.principal, workloadCand("svc", 2), resource.ApplyOptions{})
					return err
				}},
				{"Adopt", func() error {
					_, err := objs.Adopt(ctx, tc.principal, obj, resource.ResolveOptions{
						Path:             "spec/replicas",
						Expect:           leafExpect,
						ExpectedOwnerRev: store.Rev(exp.OwnerRevision),
					})
					return err
				}},
				{"Release", func() error {
					_, err := objs.Release(ctx, tc.principal, obj, resource.ResolveOptions{
						Path:             "spec/replicas",
						Expect:           leafExpect,
						ExpectedOwnerRev: store.Rev(exp.OwnerRevision),
					})
					return err
				}},
			}

			for _, ent := range entrances {
				err := ent.run()
				var oe *ownership.Error
				if !errors.Is(err, ownership.ErrPolicyDenied) || !errors.As(err, &oe) || oe.Code != ownership.CodePolicyDenied {
					t.Errorf("%s: err = %v, want K401 (ownership.ErrPolicyDenied)", ent.name, err)
				}
			}
			if resolverCalls != 0 {
				t.Fatalf("ScopeResolver called %d times for rejected unit principal, want 0", resolverCalls)
			}
		})
	}

	t.Run("same-tenant unit succeeds and stores canonical SPIFFE URI as ActorID", func(t *testing.T) {
		st := memstore.New()
		cfg, _ := patchObjectsConfig()
		cfg.Tenant = "beta"
		cfg.TrustDomain = td
		objs := resource.NewObjects(st, cfg)

		created, err := objs.Create(ctx, unitBeta.Principal(), workloadCand("svc", 2))
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		exp, err := objs.Explain(ctx, obj, 0)
		if err != nil {
			t.Fatalf("Explain: %v", err)
		}
		wantActor := ownership.ActorID(unitBeta.ActorID())
		if exp.DefaultOwner != wantActor {
			t.Fatalf("DefaultOwner = %q, want %q", exp.DefaultOwner, wantActor)
		}
		if lf := findLeafEntry(t, exp, "spec/replicas"); lf.Owner != wantActor {
			t.Fatalf("spec/replicas owner = %q, want %q", lf.Owner, wantActor)
		}

		updCand := withMetaRev(workloadCand("svc", 4), exp.Revision)
		_ = created
		if _, err := objs.Update(ctx, unitBeta.Principal(), updCand); err != nil {
			t.Fatalf("Update: %v", err)
		}
		if _, err := objs.Patch(ctx, unitBeta.Principal(), obj, []patch.Op{{Kind: patch.OpSet, Path: "spec/replicas", Value: lkal.Int(5)}}); err != nil {
			t.Fatalf("Patch: %v", err)
		}
		if _, err := objs.Apply(ctx, unitBeta.Principal(), workloadCand("svc", 6), resource.ApplyOptions{}); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		if _, err := objs.ApplyExact(ctx, unitBeta.Principal(), workloadCand("svc", 6), resource.ApplyOptions{}); err != nil {
			t.Fatalf("ApplyExact: %v", err)
		}
		if _, err := objs.Prune(ctx, unitBeta.Principal(), workloadCand("svc", 6), resource.ApplyOptions{}); err != nil {
			t.Fatalf("Prune: %v", err)
		}

		// With PermResolve scope, Adopt and Release also succeed for the same-tenant unit.
		cfg.ScopeResolver = func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
			id, err := identity.FromPrincipal(p, td)
			if err != nil {
				return "", ownership.Scope{}, err
			}
			return ownership.ActorID(id.ActorID()), ownership.RootScope(ownership.PermAll), nil
		}
		resolveObjs := resource.NewObjects(st, cfg)
		exp2, err := resolveObjs.Explain(ctx, obj, 0)
		if err != nil {
			t.Fatalf("Explain before Release: %v", err)
		}
		lf := findLeafEntry(t, exp2, "spec/replicas")
		relRes, err := resolveObjs.Release(ctx, unitBeta.Principal(), obj, resource.ResolveOptions{
			Path:             "spec/replicas",
			Expect:           lf.Expect,
			ExpectedOwnerRev: store.Rev(exp2.OwnerRevision),
		})
		if err != nil {
			t.Fatalf("Release: %v", err)
		}
		lfAfterRel := findLeafEntry(t, relRes.Explanation, "spec/replicas")
		if _, err := resolveObjs.Adopt(ctx, unitBeta.Principal(), obj, resource.ResolveOptions{
			Path:             "spec/replicas",
			Expect:           lfAfterRel.Expect,
			ExpectedOwnerRev: store.Rev(relRes.Explanation.OwnerRevision),
		}); err != nil {
			t.Fatalf("Adopt: %v", err)
		}
	})
}

func findLeafEntry(t *testing.T, exp ownership.Explanation, path string) ownership.LeafExplanation {
	t.Helper()
	for _, lf := range exp.Leaves {
		if lf.Path.String() == path {
			return lf
		}
	}
	t.Fatalf("leaf %q not found in explanation", path)
	return ownership.LeafExplanation{}
}

func withMetaRev(doc lkal.Record, rev int64) lkal.Record {
	out := lkal.Record{Fields: make([]lkal.Field, len(doc.Fields))}
	for i, fl := range doc.Fields {
		if fl.Key == "meta" {
			m := fl.Value.(lkal.Record)
			mf := make([]lkal.Field, len(m.Fields), len(m.Fields)+1)
			copy(mf, m.Fields)
			mf = append(mf, lkal.Field{Key: "revision", Value: lkal.Int(rev)})
			out.Fields[i] = lkal.Field{Key: "meta", Value: lkal.Record{Fields: mf}}
		} else {
			out.Fields[i] = fl
		}
	}
	return out
}

func TestObjectsSpiffeActorIDReservation(t *testing.T) {
	ctx := context.Background()
	td, err := identity.ParseTrustDomain("cluster.local")
	if err != nil {
		t.Fatalf("ParseTrustDomain: %v", err)
	}
	unitBeta, err := identity.NewUnit(td, "beta", "api")
	if err != nil {
		t.Fatalf("NewUnit beta: %v", err)
	}
	unitOtherBeta, err := identity.NewUnit(td, "beta", "other")
	if err != nil {
		t.Fatalf("NewUnit other beta: %v", err)
	}
	unitAlpha, err := identity.NewUnit(td, "alpha", "api")
	if err != nil {
		t.Fatalf("NewUnit alpha: %v", err)
	}
	obj := keyspace.Object{Group: "core", Kind: "workload", Name: "svc"}

	seedUnitOwned := func(t *testing.T, resolver resource.ScopeResolver) (*resource.Objects, ownership.Explanation, int64) {
		t.Helper()
		st := memstore.New()
		cfg, _ := patchObjectsConfig()
		cfg.Tenant = "beta"
		cfg.TrustDomain = td
		seedObjs := resource.NewObjects(st, cfg)
		if _, err := seedObjs.Create(ctx, unitBeta.Principal(), workloadCand("svc", 2)); err != nil {
			t.Fatalf("seed Create: %v", err)
		}
		exp, err := seedObjs.Explain(ctx, obj, 0)
		if err != nil {
			t.Fatalf("seed Explain: %v", err)
		}
		cfg.ScopeResolver = resolver
		return resource.NewObjects(st, cfg), exp, exp.Revision
	}

	assertAllEntrancesK401 := func(t *testing.T, objs *resource.Objects, exp ownership.Explanation, rev int64, p identity.Principal) {
		t.Helper()
		leafExpect := findLeafEntry(t, exp, "spec/replicas").Expect
		entrances := []struct {
			name string
			run  func() error
		}{
			{"Create", func() error {
				_, err := objs.Create(ctx, p, workloadCand("fresh", 1))
				return err
			}},
			{"Update", func() error {
				_, err := objs.Update(ctx, p, withMetaRev(workloadCand("svc", 9), rev))
				return err
			}},
			{"Patch", func() error {
				_, err := objs.Patch(ctx, p, obj, []patch.Op{{Kind: patch.OpSet, Path: "spec/replicas", Value: lkal.Int(9)}})
				return err
			}},
			{"Apply", func() error {
				_, err := objs.Apply(ctx, p, workloadCand("svc", 9), resource.ApplyOptions{})
				return err
			}},
			{"ApplyExact", func() error {
				_, err := objs.ApplyExact(ctx, p, workloadCand("svc", 9), resource.ApplyOptions{})
				return err
			}},
			{"Prune", func() error {
				_, err := objs.Prune(ctx, p, workloadCand("svc", 2), resource.ApplyOptions{})
				return err
			}},
			{"Adopt", func() error {
				_, err := objs.Adopt(ctx, p, obj, resource.ResolveOptions{
					Path:             "spec/replicas",
					Expect:           leafExpect,
					ExpectedOwnerRev: store.Rev(exp.OwnerRevision),
				})
				return err
			}},
			{"Release", func() error {
				_, err := objs.Release(ctx, p, obj, resource.ResolveOptions{
					Path:             "spec/replicas",
					Expect:           leafExpect,
					ExpectedOwnerRev: store.Rev(exp.OwnerRevision),
				})
				return err
			}},
		}
		for _, ent := range entrances {
			err := ent.run()
			var oe *ownership.Error
			if !errors.Is(err, ownership.ErrPolicyDenied) || !errors.As(err, &oe) || oe.Code != ownership.CodePolicyDenied {
				t.Errorf("%s(%+v): err = %v, want K401 (ownership.ErrPolicyDenied)", ent.name, p, err)
			}
		}
	}

	spoofedPrincipals := []struct {
		name string
		p    identity.Principal
	}{
		{"spiffe type with double-slash ID", identity.Principal{Type: "spiffe", ID: "//cluster.local/tenant/beta/unit/api"}},
		{"spiffe type forging cross-tenant URI", identity.Principal{Type: "spiffe", ID: "//cluster.local/tenant/alpha/unit/api"}},
		{"spiffe prefix inside type", identity.Principal{Type: "spiffe://cluster.local/tenant/beta", ID: "unit/api"}},
	}

	for _, tc := range spoofedPrincipals {
		t.Run("without resolver/"+tc.name, func(t *testing.T) {
			objs, exp, rev := seedUnitOwned(t, nil)
			assertAllEntrancesK401(t, objs, exp, rev, tc.p)
		})

		t.Run("with resolver zero side effects/"+tc.name, func(t *testing.T) {
			resolverCalls := 0
			spy := func(identity.Principal, keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
				resolverCalls++
				return "User:fallback", ownership.RootScope(ownership.PermAll), nil
			}
			objs, exp, rev := seedUnitOwned(t, spy)
			assertAllEntrancesK401(t, objs, exp, rev, tc.p)
			if resolverCalls != 0 {
				t.Fatalf("ScopeResolver called %d times for spoofed spiffe principal, want 0", resolverCalls)
			}
		})
	}

	t.Run("resolver returning spiffe actor for non-unit principal", func(t *testing.T) {
		spoofResolver := func(identity.Principal, keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
			return ownership.ActorID(unitBeta.ActorID()), ownership.RootScope(ownership.PermAll), nil
		}
		objs, exp, rev := seedUnitOwned(t, spoofResolver)
		assertAllEntrancesK401(t, objs, exp, rev, identity.Principal{Type: "User", ID: "mallory"})
	})

	t.Run("resolver returning mismatched spiffe actor for valid unit principal", func(t *testing.T) {
		for _, badActor := range []ownership.ActorID{
			ownership.ActorID(unitOtherBeta.ActorID()),
			ownership.ActorID(unitAlpha.ActorID()),
			ownership.ActorID("spiffe://cluster.local/node/n1"),
		} {
			mismatchResolver := func(identity.Principal, keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
				return badActor, ownership.RootScope(ownership.PermAll), nil
			}
			objs, exp, rev := seedUnitOwned(t, mismatchResolver)
			assertAllEntrancesK401(t, objs, exp, rev, unitBeta.Principal())
		}
	})
}

func TestObjectsRejectsReservedNayutarPrincipals(t *testing.T) {
	ctx := context.Background()
	td, err := identity.ParseTrustDomain("cluster.local")
	if err != nil {
		t.Fatalf("ParseTrustDomain: %v", err)
	}
	obj := keyspace.Object{Group: "core", Kind: "workload", Name: "svc"}

	reserved := []identity.Principal{
		{Type: "Nayutar::Tenant", ID: "beta"},
		{Type: "Nayutar::Object", ID: "beta/workload/svc"},
		{Type: "Nayutar::Action", ID: "Reference"},
		{Type: "Nayutar::Group", ID: "ops"},
		{Type: "Nayutar::Controller", ID: "workload"},
	}

	for _, p := range reserved {
		t.Run(p.Type, func(t *testing.T) {
			st := memstore.New()
			cfg, _ := patchObjectsConfig()
			cfg.Tenant = "beta"
			cfg.TrustDomain = td
			seedObjs := resource.NewObjects(st, cfg)
			if _, err := seedObjs.Create(ctx, identity.Principal{Type: "User", ID: "admin"}, workloadCand("svc", 2)); err != nil {
				t.Fatalf("seed Create: %v", err)
			}
			exp, err := seedObjs.Explain(ctx, obj, 0)
			if err != nil {
				t.Fatalf("seed Explain: %v", err)
			}
			leafExpect := findLeafEntry(t, exp, "spec/replicas").Expect

			resolverCalls := 0
			cfg.ScopeResolver = func(identity.Principal, keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
				resolverCalls++
				return "User:admin", ownership.RootScope(ownership.PermAll), nil
			}
			objs := resource.NewObjects(st, cfg)

			entrances := []struct {
				name string
				run  func() error
			}{
				{"Create", func() error {
					_, err := objs.Create(ctx, p, workloadCand("fresh", 1))
					return err
				}},
				{"Update", func() error {
					_, err := objs.Update(ctx, p, withMetaRev(workloadCand("svc", 5), exp.Revision))
					return err
				}},
				{"Patch", func() error {
					_, err := objs.Patch(ctx, p, obj, []patch.Op{{Kind: patch.OpSet, Path: "spec/replicas", Value: lkal.Int(5)}})
					return err
				}},
				{"Apply", func() error {
					_, err := objs.Apply(ctx, p, workloadCand("fresh-apply", 1), resource.ApplyOptions{})
					return err
				}},
				{"ApplyExact", func() error {
					_, err := objs.ApplyExact(ctx, p, workloadCand("fresh-apply-exact", 1), resource.ApplyOptions{})
					return err
				}},
				{"Prune", func() error {
					_, err := objs.Prune(ctx, p, workloadCand("svc", 2), resource.ApplyOptions{})
					return err
				}},
				{"Adopt", func() error {
					_, err := objs.Adopt(ctx, p, obj, resource.ResolveOptions{
						Path:             "spec/replicas",
						Expect:           leafExpect,
						ExpectedOwnerRev: store.Rev(exp.OwnerRevision),
					})
					return err
				}},
				{"Release", func() error {
					_, err := objs.Release(ctx, p, obj, resource.ResolveOptions{
						Path:             "spec/replicas",
						Expect:           leafExpect,
						ExpectedOwnerRev: store.Rev(exp.OwnerRevision),
					})
					return err
				}},
			}
			for _, ent := range entrances {
				err := ent.run()
				var oe *ownership.Error
				if !errors.Is(err, ownership.ErrPolicyDenied) || !errors.As(err, &oe) || oe.Code != ownership.CodePolicyDenied {
					t.Errorf("%s(%+v): err = %v, want K401 (ownership.ErrPolicyDenied)", ent.name, p, err)
				}
			}
			if resolverCalls != 0 {
				t.Fatalf("ScopeResolver called %d times for reserved principal %+v, want 0", resolverCalls, p)
			}
		})
	}
}

func TestObjectsDefaultActorIDNoCollisionAcrossPrincipalKinds(t *testing.T) {
	ctx := context.Background()
	td, err := identity.ParseTrustDomain("cluster.local")
	if err != nil {
		t.Fatalf("ParseTrustDomain: %v", err)
	}
	spiffeAlice, err := identity.NewUser(td, "alice")
	if err != nil {
		t.Fatalf("NewUser: %v", err)
	}

	principals := []struct {
		name      string
		principal identity.Principal
		wantActor ownership.ActorID
	}{
		{"controller-workload", identity.Principal{Type: "controller", ID: "workload"}, "ext:10:controller:workload"},
		{"user-alice", identity.Principal{Type: "user", ID: "alice"}, "ext:4:user:alice"},
		{"spiffe-user-alice", spiffeAlice.Principal(), "user:alice"},
		{"colon-split-1", identity.Principal{Type: "a:b", ID: "c"}, "ext:3:a:b:c"},
		{"colon-split-2", identity.Principal{Type: "a", ID: "b:c"}, "ext:1:a:b:c"},
	}

	for i, owner := range principals {
		t.Run("owner="+owner.name, func(t *testing.T) {
			st := memstore.New()
			cfg, _ := patchObjectsConfig()
			cfg.Tenant = "beta"
			cfg.TrustDomain = td
			objs := resource.NewObjects(st, cfg)
			obj := keyspace.Object{Group: "core", Kind: "workload", Name: "svc"}

			if _, err := objs.Create(ctx, owner.principal, workloadCand("svc", 2)); err != nil {
				t.Fatalf("Create(%s): %v", owner.name, err)
			}
			exp, err := objs.Explain(ctx, obj, 0)
			if err != nil {
				t.Fatalf("Explain: %v", err)
			}
			if exp.DefaultOwner != owner.wantActor {
				t.Fatalf("DefaultOwner = %q, want %q", exp.DefaultOwner, owner.wantActor)
			}

			for j, other := range principals {
				if i == j {
					continue
				}
				if _, err := objs.Update(ctx, other.principal, withMetaRev(workloadCand("svc", 5), exp.Revision)); !errors.Is(err, ownership.ErrOwnershipConflict) {
					t.Fatalf("Update by %s against %s = %v, want K201", other.name, owner.name, err)
				}
				if _, err := objs.Apply(ctx, other.principal, workloadCand("svc", 5), resource.ApplyOptions{}); !errors.Is(err, ownership.ErrOwnershipConflict) {
					t.Fatalf("Apply by %s against %s = %v, want K201", other.name, owner.name, err)
				}
				// Prune by another principal must not retire owner's leaf.
				emptySpec := rec(
					f("meta", rec(f("kind", lkal.String("workload")), f("name", lkal.String("svc")))),
					f("spec", rec()),
				)
				if _, err := objs.Prune(ctx, other.principal, emptySpec, resource.ApplyOptions{}); err != nil {
					t.Fatalf("Prune by %s: %v", other.name, err)
				}
				expAfter, err := objs.Explain(ctx, obj, 0)
				if err != nil {
					t.Fatalf("Explain after prune: %v", err)
				}
				if lf := findLeafEntry(t, expAfter, "spec/replicas"); lf.Owner != owner.wantActor {
					t.Fatalf("spec/replicas owner after %s Prune = %q, want %q", other.name, lf.Owner, owner.wantActor)
				}
			}
		})
	}

	// Half-empty principals and spiffe:// spoofed principals are rejected at all 8 entrances with K401.
	badPrincipals := []struct {
		name string
		p    identity.Principal
	}{
		{"empty-type", identity.Principal{Type: "", ID: "alice"}},
		{"empty-id", identity.Principal{Type: "User", ID: ""}},
		{"spiffe-spoof", identity.Principal{Type: "spiffe", ID: "//cluster.local/tenant/beta/unit/api"}},
		{"hash-id", identity.Principal{Type: "User", ID: "alice#fm"}},
	}
	for _, tc := range badPrincipals {
		t.Run("reject-all-8/"+tc.name, func(t *testing.T) {
			st := memstore.New()
			cfg, _ := patchObjectsConfig()
			cfg.Tenant = "beta"
			cfg.TrustDomain = td
			objs := resource.NewObjects(st, cfg)
			obj := keyspace.Object{Group: "core", Kind: "workload", Name: "svc"}
			if _, err := objs.Create(ctx, identity.Principal{Type: "User", ID: "seed"}, workloadCand("svc", 2)); err != nil {
				t.Fatalf("seed Create: %v", err)
			}
			exp, err := objs.Explain(ctx, obj, 0)
			if err != nil {
				t.Fatalf("seed Explain: %v", err)
			}
			leafExpect := findLeafEntry(t, exp, "spec/replicas").Expect
			entrances := []struct {
				name string
				run  func() error
			}{
				{"Create", func() error { _, err := objs.Create(ctx, tc.p, workloadCand("fresh", 1)); return err }},
				{"Update", func() error {
					_, err := objs.Update(ctx, tc.p, withMetaRev(workloadCand("svc", 5), exp.Revision))
					return err
				}},
				{"Patch", func() error {
					_, err := objs.Patch(ctx, tc.p, obj, []patch.Op{{Kind: patch.OpSet, Path: "spec/replicas", Value: lkal.Int(5)}})
					return err
				}},
				{"Apply", func() error {
					_, err := objs.Apply(ctx, tc.p, workloadCand("svc", 5), resource.ApplyOptions{})
					return err
				}},
				{"ApplyExact", func() error {
					_, err := objs.ApplyExact(ctx, tc.p, workloadCand("svc", 5), resource.ApplyOptions{})
					return err
				}},
				{"Prune", func() error {
					_, err := objs.Prune(ctx, tc.p, workloadCand("svc", 2), resource.ApplyOptions{})
					return err
				}},
				{"Adopt", func() error {
					_, err := objs.Adopt(ctx, tc.p, obj, resource.ResolveOptions{Path: "spec/replicas", Expect: leafExpect, ExpectedOwnerRev: store.Rev(exp.OwnerRevision)})
					return err
				}},
				{"Release", func() error {
					_, err := objs.Release(ctx, tc.p, obj, resource.ResolveOptions{Path: "spec/replicas", Expect: leafExpect, ExpectedOwnerRev: store.Rev(exp.OwnerRevision)})
					return err
				}},
			}
			for _, ent := range entrances {
				err := ent.run()
				var oe *ownership.Error
				if !errors.Is(err, ownership.ErrPolicyDenied) || !errors.As(err, &oe) || oe.Code != ownership.CodePolicyDenied {
					t.Errorf("%s(%+v) = %v, want K401", ent.name, tc.p, err)
				}
			}
		})
	}
}

func TestObjectsRejectsForgedActorIDAtAllEightEntrances(t *testing.T) {
	ctx := context.Background()
	td, err := identity.ParseTrustDomain("cluster.local")
	if err != nil {
		t.Fatalf("ParseTrustDomain: %v", err)
	}
	unitBeta, _ := identity.NewUnit(td, "beta", "api")
	spiffeAlice, _ := identity.NewUser(td, "alice")
	nonSpiffeAlice := identity.Principal{Type: "User", ID: "alice"}
	obj := keyspace.Object{Group: "core", Kind: "workload", Name: "svc"}

	longActor := ownership.ActorID(strings.Repeat("a", identity.MaxActorIDLen+1))

	cases := []struct {
		name        string
		principal   identity.Principal
		forgedActor ownership.ActorID
		wantCode    ownership.Code
	}{
		{"forged-controller", nonSpiffeAlice, "controller:workload", ownership.CodePolicyDenied},
		{"forged-placement", nonSpiffeAlice, "controller:unit-placement", ownership.CodePolicyDenied},
		{"forged-node", nonSpiffeAlice, "node:n1", ownership.CodePolicyDenied},
		{"forged-user", nonSpiffeAlice, "user:alice", ownership.CodePolicyDenied},
		{"forged-user-hash-fm", spiffeAlice.Principal(), "user:alice/bad#fm", ownership.CodePolicyDenied},
		{"forged-user-dotdot-fm", spiffeAlice.Principal(), "user:alice/../bob", ownership.CodePolicyDenied},
		{"forged-system-anon", nonSpiffeAlice, "system:anonymous", ownership.CodePolicyDenied},
		{"forged-spiffe", nonSpiffeAlice, ownership.ActorID(unitBeta.ActorID()), ownership.CodePolicyDenied},
		{"forged-other-ext", nonSpiffeAlice, "ext:4:User:bob", ownership.CodePolicyDenied},
		{"forged-unprefixed", nonSpiffeAlice, "User:alice", ownership.CodePolicyDenied},
		{"forged-over-2048", nonSpiffeAlice, longActor, ownership.CodePolicyDenied},
		{"mismatched-unit-actor", unitBeta.Principal(), "controller:workload", ownership.CodePolicyDenied},
		{"mismatched-spiffe-user-actor", spiffeAlice.Principal(), "user:bob", ownership.CodePolicyDenied},
		{"empty-actor-k101", nonSpiffeAlice, "", ownership.CodeInvalidInput},
		{"ctrl-char-actor-k101", nonSpiffeAlice, "ext:4:User:al\x00ice", ownership.CodeInvalidInput},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := memstore.New()
			cfg, _ := patchObjectsConfig()
			cfg.Tenant = "beta"
			cfg.TrustDomain = td
			seedObjs := resource.NewObjects(st, cfg)
			if _, err := seedObjs.Create(ctx, identity.Principal{Type: "User", ID: "seed"}, workloadCand("svc", 2)); err != nil {
				t.Fatalf("seed Create: %v", err)
			}
			expBefore, err := seedObjs.Explain(ctx, obj, 0)
			if err != nil {
				t.Fatalf("seed Explain: %v", err)
			}
			leafExpect := findLeafEntry(t, expBefore, "spec/replicas").Expect

			cfg.ScopeResolver = func(identity.Principal, keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
				return tc.forgedActor, ownership.RootScope(ownership.PermAll), nil
			}
			objs := resource.NewObjects(st, cfg)

			entrances := []struct {
				name string
				run  func() error
			}{
				{"Create", func() error { _, err := objs.Create(ctx, tc.principal, workloadCand("fresh", 1)); return err }},
				{"Update", func() error {
					_, err := objs.Update(ctx, tc.principal, withMetaRev(workloadCand("svc", 9), expBefore.Revision))
					return err
				}},
				{"Patch", func() error {
					_, err := objs.Patch(ctx, tc.principal, obj, []patch.Op{{Kind: patch.OpSet, Path: "spec/replicas", Value: lkal.Int(9)}})
					return err
				}},
				{"Apply", func() error {
					_, err := objs.Apply(ctx, tc.principal, workloadCand("svc", 9), resource.ApplyOptions{})
					return err
				}},
				{"ApplyExact", func() error {
					_, err := objs.ApplyExact(ctx, tc.principal, workloadCand("svc", 9), resource.ApplyOptions{})
					return err
				}},
				{"Prune", func() error {
					_, err := objs.Prune(ctx, tc.principal, workloadCand("svc", 2), resource.ApplyOptions{})
					return err
				}},
				{"Adopt", func() error {
					_, err := objs.Adopt(ctx, tc.principal, obj, resource.ResolveOptions{Path: "spec/replicas", Expect: leafExpect, ExpectedOwnerRev: store.Rev(expBefore.OwnerRevision)})
					return err
				}},
				{"Release", func() error {
					_, err := objs.Release(ctx, tc.principal, obj, resource.ResolveOptions{Path: "spec/replicas", Expect: leafExpect, ExpectedOwnerRev: store.Rev(expBefore.OwnerRevision)})
					return err
				}},
			}

			for _, ent := range entrances {
				err := ent.run()
				var oe *ownership.Error
				if !errors.As(err, &oe) || oe.Code != tc.wantCode {
					t.Errorf("%s: err = %v, want ownership code %s", ent.name, err, tc.wantCode)
				}
			}

			// Verify no store write occurred.
			expAfter, err := seedObjs.Explain(ctx, obj, 0)
			if err != nil {
				t.Fatalf("Explain after: %v", err)
			}
			if expAfter.Revision != expBefore.Revision || expAfter.OwnerRevision != expBefore.OwnerRevision {
				t.Fatalf("store mutated on rejected writes: rev %d->%d, ownerRev %d->%d",
					expBefore.Revision, expAfter.Revision, expBefore.OwnerRevision, expAfter.OwnerRevision)
			}
		})
	}

	// Pre-rejected principals must never invoke ScopeResolver at any of the 8 entrances.
	preRejected := []identity.Principal{
		{Type: "", ID: "alice"},
		{Type: "User", ID: ""},
		{Type: "User", ID: "alice#fm"},
		{Type: "spiffe", ID: "//cluster.local/tenant/beta/unit/api"},
		{Type: "Nayutar::User", ID: "spiffe://other.local/user/alice"},
		{Type: "Nayutar::User", ID: "spiffe://cluster.local/node/n1"},
		{Type: "Nayutar::Controller", ID: "spiffe://cluster.local/controller/workload"},
	}
	for _, p := range preRejected {
		t.Run("pre-reject-zero-resolver-calls/"+p.Type+"/"+p.ID, func(t *testing.T) {
			st := memstore.New()
			cfg, _ := patchObjectsConfig()
			cfg.Tenant = "beta"
			cfg.TrustDomain = td
			seedObjs := resource.NewObjects(st, cfg)
			if _, err := seedObjs.Create(ctx, identity.Principal{Type: "User", ID: "seed"}, workloadCand("svc", 2)); err != nil {
				t.Fatalf("seed Create: %v", err)
			}
			expBefore, err := seedObjs.Explain(ctx, obj, 0)
			if err != nil {
				t.Fatalf("seed Explain: %v", err)
			}
			leafExpect := findLeafEntry(t, expBefore, "spec/replicas").Expect
			calls := 0
			cfg.ScopeResolver = func(identity.Principal, keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
				calls++
				return "ext:4:User:seed", ownership.RootScope(ownership.PermAll), nil
			}
			objs := resource.NewObjects(st, cfg)
			entrances := []struct {
				name string
				run  func() error
			}{
				{"Create", func() error { _, err := objs.Create(ctx, p, workloadCand("fresh", 1)); return err }},
				{"Update", func() error {
					_, err := objs.Update(ctx, p, withMetaRev(workloadCand("svc", 9), expBefore.Revision))
					return err
				}},
				{"Patch", func() error {
					_, err := objs.Patch(ctx, p, obj, []patch.Op{{Kind: patch.OpSet, Path: "spec/replicas", Value: lkal.Int(9)}})
					return err
				}},
				{"Apply", func() error {
					_, err := objs.Apply(ctx, p, workloadCand("svc", 9), resource.ApplyOptions{})
					return err
				}},
				{"ApplyExact", func() error {
					_, err := objs.ApplyExact(ctx, p, workloadCand("svc", 9), resource.ApplyOptions{})
					return err
				}},
				{"Prune", func() error {
					_, err := objs.Prune(ctx, p, workloadCand("svc", 2), resource.ApplyOptions{})
					return err
				}},
				{"Adopt", func() error {
					_, err := objs.Adopt(ctx, p, obj, resource.ResolveOptions{Path: "spec/replicas", Expect: leafExpect, ExpectedOwnerRev: store.Rev(expBefore.OwnerRevision)})
					return err
				}},
				{"Release", func() error {
					_, err := objs.Release(ctx, p, obj, resource.ResolveOptions{Path: "spec/replicas", Expect: leafExpect, ExpectedOwnerRev: store.Rev(expBefore.OwnerRevision)})
					return err
				}},
			}
			for _, ent := range entrances {
				if err := ent.run(); !errors.Is(err, ownership.ErrPolicyDenied) {
					t.Errorf("%s(%+v) = %v, want K401", ent.name, p, err)
				}
			}
			if calls != 0 {
				t.Fatalf("ScopeResolver called %d times across 8 entrances, want 0", calls)
			}
		})
	}

	t.Run("valid-spiffe-user-with-field-manager-accepted", func(t *testing.T) {
		st := memstore.New()
		cfg, _ := patchObjectsConfig()
		cfg.Tenant = "beta"
		cfg.TrustDomain = td
		cfg.ScopeResolver = func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
			id, err := identity.FromPrincipal(p, td)
			if err != nil {
				return "", ownership.Scope{}, err
			}
			actor, err := id.UserActorID("ci-bot")
			if err != nil {
				return "", ownership.Scope{}, err
			}
			return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
		}
		objs := resource.NewObjects(st, cfg)
		if _, err := objs.Create(ctx, spiffeAlice.Principal(), workloadCand("svc", 2)); err != nil {
			t.Fatalf("Create with valid fieldManager: %v", err)
		}
		exp, err := objs.Explain(ctx, obj, 0)
		if err != nil {
			t.Fatalf("Explain: %v", err)
		}
		if exp.DefaultOwner != "user:alice/ci-bot" {
			t.Fatalf("DefaultOwner = %q, want user:alice/ci-bot", exp.DefaultOwner)
		}
	})
}
