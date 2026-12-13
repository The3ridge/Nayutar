package work_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/work"
)

const testOwnerUID1 = "11111111-1111-4111-8111-111111111111"

type ownerAllowAllRefs struct{}

func (ownerAllowAllRefs) Authorize(refs.Request) bool { return true }

func TestUnitOwnerUIDSchemaAndValidation(t *testing.T) {
	t.Run("schema_pattern_accepts_valid_uuidv4_and_rejects_invalid", func(t *testing.T) {
		schema := work.UnitSchema().Schema()
		validDoc := parseLKALRecord(t, `@lkal "0.1"
spec {
  owner = &workload.work.nayutar/web
  ownerUid = "`+testOwnerUID1+`"
  containers {
    app {
      order = 10
      image = "busybox:1"
    }
  }
}
`)
		if err := schema.ValidateValue(validDoc); err != nil {
			t.Fatalf("schema rejected valid ownerUid: %v", err)
		}

		// Schema itself keeps ownerUid optional so k8smap ModeOracleProject is unaffected.
		ownerOnlySchemaDoc := parseLKALRecord(t, `@lkal "0.1"
spec {
  owner = &workload.work.nayutar/web
  containers {
    app {
      order = 10
      image = "busybox:1"
    }
  }
}
`)
		if err := schema.ValidateValue(ownerOnlySchemaDoc); err != nil {
			t.Fatalf("unit.schema.lkal should keep ownerUid optional for k8smap parity: %v", err)
		}

		invalidUIDs := []string{
			"",
			"not-a-uuid",
			"11111111-1111-3111-8111-111111111111", // version 3, not 4
			"11111111-1111-4111-c111-111111111111", // invalid variant
			"11111111-1111-4111-8111-11111111111A", // uppercase
		}
		for _, bad := range invalidUIDs {
			doc := parseLKALRecord(t, `@lkal "0.1"
spec {
  ownerUid = "`+bad+`"
  containers {
    app {
      order = 10
      image = "busybox:1"
    }
  }
}
`)
			if err := schema.ValidateValue(doc); err == nil {
				t.Fatalf("schema unexpectedly accepted invalid ownerUid %q", bad)
			}
		}
	})

	t.Run("validate_unit_spec_enforces_owner_and_ownerUid_copresence", func(t *testing.T) {
		bothAbsent := parseLKALRecord(t, `@lkal "0.1"
containers {
  app {
    order = 10
    image = "busybox:1"
  }
}
`)
		if err := work.ValidateUnitSpec(bothAbsent); err != nil {
			t.Fatalf("ValidateUnitSpec rejected standalone unit: %v", err)
		}

		bothPresent := parseLKALRecord(t, `@lkal "0.1"
owner = &workload.work.nayutar/web
ownerUid = "`+testOwnerUID1+`"
containers {
  app {
    order = 10
    image = "busybox:1"
  }
}
`)
		if err := work.ValidateUnitSpec(bothPresent); err != nil {
			t.Fatalf("ValidateUnitSpec rejected paired owner+ownerUid: %v", err)
		}

		ownerOnly := parseLKALRecord(t, `@lkal "0.1"
owner = &workload.work.nayutar/web
containers {
  app {
    order = 10
    image = "busybox:1"
  }
}
`)
		if err := work.ValidateUnitSpec(ownerOnly); err == nil {
			t.Fatal("ValidateUnitSpec accepted owner without ownerUid")
		}

		uidOnly := parseLKALRecord(t, `@lkal "0.1"
ownerUid = "`+testOwnerUID1+`"
containers {
  app {
    order = 10
    image = "busybox:1"
  }
}
`)
		if err := work.ValidateUnitSpec(uidOnly); err == nil {
			t.Fatal("ValidateUnitSpec accepted ownerUid without owner")
		}

		if _, err := work.ToNodeUnit("acme", "web-0", ownerOnly); err == nil {
			t.Fatal("ToNodeUnit accepted owner without ownerUid")
		}
		if _, err := work.ToNodeUnit("acme", "web-0", uidOnly); err == nil {
			t.Fatal("ToNodeUnit accepted ownerUid without owner")
		}
		if _, err := work.ToNodeUnit("acme", "web-0", bothPresent); err != nil {
			t.Fatalf("ToNodeUnit rejected paired owner+ownerUid: %v", err)
		}
	})

	t.Run("encode_decode_roundtrip_and_scope_rule_12", func(t *testing.T) {
		spec := work.UnitSpec{
			Owner:    lkal.Ref{work.QualifiedWorkload, "web"},
			OwnerUID: testOwnerUID1,
			Containers: map[string]work.ContainerSpec{
				"app": {Order: 10, Image: "busybox:1"},
			},
		}
		rec, err := work.EncodeUnitSpec(spec)
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		dec, err := work.DecodeUnitSpec(rec)
		if err != nil {
			t.Fatalf("DecodeUnitSpec: %v", err)
		}
		if !slices.Equal(dec.Owner, spec.Owner) || dec.OwnerUID != testOwnerUID1 {
			t.Fatalf("decoded owner=%v ownerUid=%q, want %v %q", dec.Owner, dec.OwnerUID, spec.Owner, testOwnerUID1)
		}

		rules := work.WorkloadUnitScope().Rules()
		if len(rules) != 12 {
			t.Fatalf("WorkloadUnitScope rule count = %d, want 12", len(rules))
		}
		last := rules[11]
		if !last.Prefix.Equal(ownership.Path{"spec", "ownerUid"}) || last.Match != ownership.MatchExact || last.Perms != ownership.PermRegular {
			t.Fatalf("rule[11] = %+v, want Exact(spec/ownerUid, PermRegular)", last)
		}
		if work.WorkloadUnitScope().PermissionsFor(ownership.Path{"spec", "ownerUid"}) != ownership.PermRegular {
			t.Fatal("WorkloadUnitScope does not grant PermRegular on spec/ownerUid")
		}
		if work.PlacementUnitScope().PermissionsFor(ownership.Path{"spec", "ownerUid"}) != ownership.PermNone {
			t.Fatal("PlacementUnitScope unexpectedly grants permissions on spec/ownerUid")
		}
	})

	t.Run("objects_five_spec_entrances_enforce_owner_uid_copresence", func(t *testing.T) {
		ctx := context.Background()
		reg := tenant.NewRegistry(memstore.New())
		if err := reg.Register(ctx, "acme"); err != nil {
			t.Fatalf("register tenant: %v", err)
		}
		view, err := reg.View(ctx, "acme")
		if err != nil {
			t.Fatalf("tenant view: %v", err)
		}
		admin := identity.Principal{Type: "User", ID: "admin"}
		wlCtrl := identity.Principal{Type: "ServiceAccount", ID: "workload"}
		objs := resource.NewObjects(view, resource.Config{
			Now:        func() time.Time { return time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC) },
			Rand:       sim.RandReader(sim.NewDetRand(42)),
			Tenant:     "acme",
			Schemas:    work.Schemas(),
			Authorizer: ownerAllowAllRefs{},
			ScopeResolver: func(p identity.Principal, obj keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
				actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
				if err != nil {
					return "", ownership.Scope{}, err
				}
				if p == wlCtrl && obj.Kind == work.KindUnit {
					return ownership.ActorID(actor), work.WorkloadUnitScope(), nil
				}
				return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
			},
		})

		wlDoc := parseLKALRecord(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "web"
}
spec {
  replicas = 1
  template {
    containers {
      app {
        order = 10
        image = "busybox:1"
      }
    }
  }
}
`)
		if _, err := objs.Create(ctx, admin, wlDoc); err != nil {
			t.Fatalf("create workload: %v", err)
		}

		mkUnitDoc := func(name, ownerBlock string) lkal.Record {
			return parseLKALRecord(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "`+name+`"
}
spec {
`+ownerBlock+`
  containers {
    app {
      order = 10
      image = "busybox:1"
    }
  }
}
`)
		}
		assertMalformed := func(op string, err error) {
			t.Helper()
			if err == nil {
				t.Fatalf("%s unexpectedly succeeded", op)
			}
			var ee *envelope.Error
			if !errors.As(err, &ee) || ee.Kind != envelope.ErrMalformed {
				t.Fatalf("%s error = %v, want envelope.ErrMalformed", op, err)
			}
		}

		// 1. Create
		_, err = objs.Create(ctx, admin, mkUnitDoc("u-create-owner", "  owner = &workload.work.nayutar/web\n"))
		assertMalformed("Create(owner only)", err)
		_, err = objs.Create(ctx, admin, mkUnitDoc("u-create-uid", `  ownerUid = "`+testOwnerUID1+"\"\n"))
		assertMalformed("Create(ownerUid only)", err)

		created, err := objs.Create(ctx, admin, mkUnitDoc("u-valid", "  owner = &workload.work.nayutar/web\n  ownerUid = \""+testOwnerUID1+"\"\n"))
		if err != nil {
			t.Fatalf("Create(paired): %v", err)
		}

		// 2. Update: dropping ownerUid while keeping owner must fail.
		updDoc := mkUnitDoc("u-valid", "  owner = &workload.work.nayutar/web\n")
		_, err = objs.Update(ctx, admin, updDoc)
		assertMalformed("Update(owner only)", err)
		_ = created

		// 3. Patch: deleting ownerUid while keeping owner must fail.
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-valid"}
		_, err = objs.Patch(ctx, admin, uObj, []patch.Op{{Kind: patch.OpDel, Path: "spec/ownerUid"}})
		assertMalformed("Patch(del ownerUid)", err)

		// 4. Apply (CreateOnly): owner-only must fail, paired must succeed.
		_, err = objs.Apply(ctx, wlCtrl, mkUnitDoc("u-apply-bad", "  owner = &workload.work.nayutar/web\n"), resource.ApplyOptions{CreateOnly: true})
		assertMalformed("Apply(owner only)", err)

		applied, err := objs.Apply(ctx, wlCtrl, mkUnitDoc("u-apply-ok", "  owner = &workload.work.nayutar/web\n  ownerUid = \""+testOwnerUID1+"\"\n"), resource.ApplyOptions{CreateOnly: true})
		if err != nil {
			t.Fatalf("Apply(paired): %v", err)
		}

		// 5. ApplyExact: omitting ownerUid (which retires it) while keeping owner must fail.
		_, err = objs.ApplyExact(ctx, wlCtrl, mkUnitDoc("u-apply-ok", "  owner = &workload.work.nayutar/web\n"), resource.ApplyOptions{})
		assertMalformed("ApplyExact(retire ownerUid)", err)

		// Prune: omitting ownerUid while keeping owner must fail.
		_, err = objs.Prune(ctx, wlCtrl, mkUnitDoc("u-apply-ok", "  owner = &workload.work.nayutar/web\n"), resource.ApplyOptions{})
		assertMalformed("Prune(ownerUid only)", err)
		_ = applied
	})
}

func TestUnitOwnerAndOwnerUIDImmutableAfterCreation(t *testing.T) {
	const testOwnerUID2 = "22222222-2222-4222-8222-222222222222"

	ctx := context.Background()
	reg := tenant.NewRegistry(memstore.New())
	if err := reg.Register(ctx, "acme"); err != nil {
		t.Fatalf("register tenant: %v", err)
	}
	view, err := reg.View(ctx, "acme")
	if err != nil {
		t.Fatalf("tenant view: %v", err)
	}
	admin := identity.Principal{Type: "User", ID: "admin"}
	wlCtrl := identity.Principal{Type: "ServiceAccount", ID: "workload"}
	plCtrl := identity.Principal{Type: "ServiceAccount", ID: "placement"}
	objs := resource.NewObjects(view, resource.Config{
		Now:        func() time.Time { return time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC) },
		Rand:       sim.RandReader(sim.NewDetRand(43)),
		Tenant:     "acme",
		Schemas:    work.Schemas(),
		Authorizer: ownerAllowAllRefs{},
		ScopeResolver: func(p identity.Principal, obj keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
			actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
			if err != nil {
				return "", ownership.Scope{}, err
			}
			if obj.Kind == work.KindUnit {
				if p == wlCtrl {
					return ownership.ActorID(actor), work.WorkloadUnitScope(), nil
				}
				if p == plCtrl {
					return ownership.ActorID(actor), work.PlacementUnitScope(), nil
				}
			}
			return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
		},
	})

	mkWlDoc := func(name string) lkal.Record {
		return parseLKALRecord(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "`+name+`"
}
spec {
  replicas = 1
  template {
    containers {
      app {
        order = 10
        image = "busybox:1"
      }
    }
  }
}
`)
	}
	if _, err := objs.Create(ctx, admin, mkWlDoc("web")); err != nil {
		t.Fatalf("create workload web: %v", err)
	}
	if _, err := objs.Create(ctx, admin, mkWlDoc("other")); err != nil {
		t.Fatalf("create workload other: %v", err)
	}

	mkUnitDoc := func(name, ownerBlock, image string) lkal.Record {
		return parseLKALRecord(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "`+name+`"
}
spec {
`+ownerBlock+`
  containers {
    app {
      order = 10
      image = "`+image+`"
    }
  }
}
`)
	}
	assertMalformedPath := func(op string, err error, wantPath string) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s unexpectedly succeeded", op)
		}
		var ee *envelope.Error
		if !errors.As(err, &ee) || ee.Kind != envelope.ErrMalformed {
			t.Fatalf("%s error = %v, want envelope.ErrMalformed", op, err)
		}
		if ee.Path != wantPath {
			t.Fatalf("%s error path = %q, want %q (detail=%q)", op, ee.Path, wantPath, ee.Detail)
		}
	}

	// Create owned unit via Apply(CreateOnly) owned by wlCtrl.
	ownedName := "owned-0"
	ownedObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: ownedName}
	origOwnerBlock := "  owner = &workload.work.nayutar/web\n  ownerUid = \"" + testOwnerUID1 + "\"\n"
	mutUIDBlock := "  owner = &workload.work.nayutar/web\n  ownerUid = \"" + testOwnerUID2 + "\"\n"
	mutOwnerBlock := "  owner = &workload.work.nayutar/other\n  ownerUid = \"" + testOwnerUID1 + "\"\n"
	if _, err := objs.Apply(ctx, wlCtrl, mkUnitDoc(ownedName, origOwnerBlock, "busybox:1"), resource.ApplyOptions{CreateOnly: true}); err != nil {
		t.Fatalf("create owned unit: %v", err)
	}

	// 1. Mutating spec/ownerUid on owned unit must be rejected at Update, Patch, Apply, ApplyExact.
	_, err = objs.Update(ctx, wlCtrl, mkUnitDoc(ownedName, mutUIDBlock, "busybox:1"))
	assertMalformedPath("Update(mutate ownerUid)", err, "spec/ownerUid")
	_, err = objs.Patch(ctx, wlCtrl, ownedObj, []patch.Op{{Kind: patch.OpSet, Path: "spec/ownerUid", Value: lkal.String(testOwnerUID2)}})
	assertMalformedPath("Patch(mutate ownerUid)", err, "spec/ownerUid")
	_, err = objs.Apply(ctx, wlCtrl, mkUnitDoc(ownedName, mutUIDBlock, "busybox:1"), resource.ApplyOptions{})
	assertMalformedPath("Apply(mutate ownerUid)", err, "spec/ownerUid")
	_, err = objs.ApplyExact(ctx, wlCtrl, mkUnitDoc(ownedName, mutUIDBlock, "busybox:1"), resource.ApplyOptions{})
	assertMalformedPath("ApplyExact(mutate ownerUid)", err, "spec/ownerUid")

	// 2. Mutating spec/owner on owned unit must be rejected at Update, Patch, Apply, ApplyExact.
	_, err = objs.Update(ctx, wlCtrl, mkUnitDoc(ownedName, mutOwnerBlock, "busybox:1"))
	assertMalformedPath("Update(mutate owner)", err, "spec/owner")
	_, err = objs.Patch(ctx, wlCtrl, ownedObj, []patch.Op{{Kind: patch.OpSet, Path: "spec/owner", Value: lkal.Ref{work.QualifiedWorkload, "other"}}})
	assertMalformedPath("Patch(mutate owner)", err, "spec/owner")
	_, err = objs.Apply(ctx, wlCtrl, mkUnitDoc(ownedName, mutOwnerBlock, "busybox:1"), resource.ApplyOptions{})
	assertMalformedPath("Apply(mutate owner)", err, "spec/owner")
	_, err = objs.ApplyExact(ctx, wlCtrl, mkUnitDoc(ownedName, mutOwnerBlock, "busybox:1"), resource.ApplyOptions{})
	assertMalformedPath("ApplyExact(mutate owner)", err, "spec/owner")

	// 3. Removing both spec/owner and spec/ownerUid (owned -> standalone) must be rejected at Update, Patch, ApplyExact, Prune.
	_, err = objs.Update(ctx, wlCtrl, mkUnitDoc(ownedName, "", "busybox:1"))
	assertMalformedPath("Update(clear owner+ownerUid)", err, "spec/owner")
	_, err = objs.Patch(ctx, wlCtrl, ownedObj, []patch.Op{
		{Kind: patch.OpDel, Path: "spec/owner"},
		{Kind: patch.OpDel, Path: "spec/ownerUid"},
	})
	assertMalformedPath("Patch(clear owner+ownerUid)", err, "spec/owner")
	_, err = objs.ApplyExact(ctx, wlCtrl, mkUnitDoc(ownedName, "", "busybox:1"), resource.ApplyOptions{})
	assertMalformedPath("ApplyExact(clear owner+ownerUid)", err, "spec/owner")
	_, err = objs.Prune(ctx, wlCtrl, mkUnitDoc(ownedName, "", "busybox:1"), resource.ApplyOptions{})
	assertMalformedPath("Prune(clear owner+ownerUid)", err, "spec/owner")

	// 4. Legitimate updates preserving spec/owner + spec/ownerUid unchanged must still succeed across entrances.
	if _, err := objs.ApplyExact(ctx, wlCtrl, mkUnitDoc(ownedName, origOwnerBlock, "busybox:2"), resource.ApplyOptions{}); err != nil {
		t.Fatalf("ApplyExact(preserve owner+ownerUid): %v", err)
	}
	placeDoc := parseLKALRecord(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "`+ownedName+`"
}
spec {
  placement {
    node = "node-0"
    epoch = 1
  }
}
`)
	if _, err := objs.Apply(ctx, plCtrl, placeDoc, resource.ApplyOptions{}); err != nil {
		t.Fatalf("Apply(placement on owned unit): %v", err)
	}
	emptyPlaceDoc := parseLKALRecord(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "`+ownedName+`"
}
spec {}
`)
	if _, err := objs.Prune(ctx, plCtrl, emptyPlaceDoc, resource.ApplyOptions{}); err != nil {
		t.Fatalf("Prune(placement on owned unit): %v", err)
	}

	// 5. Converting standalone unit -> owned unit by adding owner + ownerUid must be rejected at Update, Patch, Apply, ApplyExact.
	soloName := "solo-imm"
	soloObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: soloName}
	if _, err := objs.Create(ctx, admin, mkUnitDoc(soloName, "", "busybox:1")); err != nil {
		t.Fatalf("create solo unit: %v", err)
	}
	_, err = objs.Update(ctx, admin, mkUnitDoc(soloName, mutUIDBlock, "busybox:1"))
	assertMalformedPath("Update(standalone->owned)", err, "spec/owner")
	_, err = objs.Patch(ctx, admin, soloObj, []patch.Op{
		{Kind: patch.OpSet, Path: "spec/owner", Value: lkal.Ref{work.QualifiedWorkload, "web"}},
		{Kind: patch.OpSet, Path: "spec/ownerUid", Value: lkal.String(testOwnerUID2)},
	})
	assertMalformedPath("Patch(standalone->owned)", err, "spec/owner")
	_, err = objs.Apply(ctx, admin, mkUnitDoc(soloName, mutUIDBlock, "busybox:1"), resource.ApplyOptions{})
	assertMalformedPath("Apply(standalone->owned)", err, "spec/owner")
	_, err = objs.ApplyExact(ctx, admin, mkUnitDoc(soloName, mutUIDBlock, "busybox:1"), resource.ApplyOptions{})
	assertMalformedPath("ApplyExact(standalone->owned)", err, "spec/owner")

	// Updating other fields on standalone unit still succeeds.
	if _, err := objs.Update(ctx, admin, mkUnitDoc(soloName, "", "busybox:2")); err != nil {
		t.Fatalf("Update(standalone image change): %v", err)
	}
}
