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
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func TestObjectsApplyExact(t *testing.T) {
	newStore := func(t *testing.T) tenant.Store {
		t.Helper()
		return newTenantView(t)
	}
	checkObjectsApplyExact(t, newStore)
}

func checkObjectsApplyExact(t *testing.T, newStore func(*testing.T) tenant.Store) {
	ctx := context.Background()
	fixedNow := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)

	wlCtrl := identity.Principal{Type: "Controller", ID: "workload"}
	plCtrl := identity.Principal{Type: "Controller", ID: "placement"}
	admin := identity.Principal{Type: "User", ID: "admin"}
	alice := identity.Principal{Type: "User", ID: "alice"}

	unitResolver := func(p identity.Principal, obj keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
		actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
		if err != nil {
			return "", ownership.Scope{}, err
		}
		if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
			switch p {
			case wlCtrl:
				return ownership.ActorID(actor), work.WorkloadUnitScope(), nil
			case plCtrl:
				return ownership.ActorID(actor), work.PlacementUnitScope(), nil
			}
		}
		return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
	}

	newWorkObjs := func(st tenant.Store, auth refs.Authorizer, resolver resource.ScopeResolver) *resource.Objects {
		if auth == nil {
			auth = allowAllWorkAuth{}
		}
		if resolver == nil {
			resolver = unitResolver
		}
		return resource.NewObjects(st, resource.Config{
			Now:           func() time.Time { return fixedNow },
			Rand:          &seqRand{},
			Tenant:        "alpha",
			Schemas:       work.Schemas(),
			Authorizer:    auth,
			ScopeResolver: resolver,
		})
	}

	assertNoK604 := func(t *testing.T, diags []ownership.Diagnostic) {
		t.Helper()
		for _, d := range diags {
			if d.Code == ownership.CodePruneRequired {
				t.Fatalf("unexpected K604 diagnostic in ApplyExact: %+v", diags)
			}
		}
	}

	getFieldVal := func(rec lkal.Record, key string) (lkal.Value, bool) {
		for _, fld := range rec.Fields {
			if fld.Key == key {
				return fld.Value, true
			}
		}
		return nil, false
	}

	getMetaInt := func(t *testing.T, doc lkal.Record, key string) int64 {
		t.Helper()
		mv, ok := getFieldVal(doc, "meta")
		if !ok {
			t.Fatalf("missing meta in %+v", doc)
		}
		fv, ok := getFieldVal(mv.(lkal.Record), key)
		if !ok {
			t.Fatalf("missing meta/%s in %+v", key, doc)
		}
		return int64(fv.(lkal.Int))
	}

	t.Run("create_and_preconditions", func(t *testing.T) {
		hs := &hookedTenantStore{Store: newStore(t)}
		objs := newWorkObjs(hs, nil, nil)
		unitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-new"}
		decl := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-new"
}
spec {
  containers {
    a {
      order = 10
      image = "busybox:1"
    }
  }
}
`)

		// CreateOnly is rejected with K101 before any store read on absent objects.
		_, err := objs.ApplyExact(ctx, wlCtrl, decl, resource.ApplyOptions{CreateOnly: true})
		var oe *ownership.Error
		if !errors.As(err, &oe) || oe.Code != ownership.CodeInvalidInput || oe.Path != "createOnly" {
			t.Fatalf("ApplyExact(CreateOnly, absent) err = %v, want K101 path=createOnly", err)
		}
		if hs.getCalls.Load() != 0 || hs.txnCalls.Load() != 0 {
			t.Fatalf("CreateOnly issued store ops: get=%d txn=%d", hs.getCalls.Load(), hs.txnCalls.Load())
		}

		// Negative ExpectedOwnerRev is rejected with K101 before any store read.
		oe = nil
		_, err = objs.ApplyExact(ctx, wlCtrl, decl, resource.ApplyOptions{ExpectedOwnerRev: -1})
		if !errors.As(err, &oe) || oe.Code != ownership.CodeInvalidInput || oe.Path != "ownerRevision" {
			t.Fatalf("ApplyExact(ownerRev=-1) err = %v, want K101 path=ownerRevision", err)
		}
		if hs.getCalls.Load() != 0 || hs.txnCalls.Load() != 0 {
			t.Fatalf("negative ownerRev issued store ops: get=%d txn=%d", hs.getCalls.Load(), hs.txnCalls.Load())
		}

		// Absent with meta/revision -> ErrConflict at meta/revision (transient CAS conflict).
		versionedDecl := withMetaRev(decl, 1)
		_, err = objs.ApplyExact(ctx, wlCtrl, versionedDecl, resource.ApplyOptions{})
		var ee *envelope.Error
		if !errors.As(err, &ee) || ee.Kind != envelope.ErrConflict || ee.Path != resource.RevisionPath {
			t.Fatalf("ApplyExact(absent, versioned) err = %v, want ErrConflict at meta/revision", err)
		}
		if !resource.IsTransientCASConflict(err) {
			t.Fatalf("expected IsTransientCASConflict(true) for %v", err)
		}

		// Absent with ExpectedOwnerRev > 0 -> K201; absent with Expect != "" -> K203.
		oe = nil
		_, err = objs.ApplyExact(ctx, wlCtrl, decl, resource.ApplyOptions{ExpectedOwnerRev: 1})
		if !errors.As(err, &oe) || oe.Code != ownership.CodeOwnershipConflict {
			t.Fatalf("ApplyExact(absent, ownerRev=1) err = %v, want K201", err)
		}
		oe = nil
		_, err = objs.ApplyExact(ctx, wlCtrl, decl, resource.ApplyOptions{Expect: "tok"})
		if !errors.As(err, &oe) || oe.Code != ownership.CodeExternalDrift {
			t.Fatalf("ApplyExact(absent, expect) err = %v, want K203", err)
		}

		// Create-only meta schema validation rejects 60-byte workload name on ApplyExact create.
		longName := "w" + strings.Repeat("a", 59)
		longWL := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "`+longName+`"
}
spec {
  replicas = 1
  template {
    containers {
      a {
        order = 10
        image = "busybox:1"
      }
    }
  }
}
`)
		_, err = objs.ApplyExact(ctx, admin, longWL, resource.ApplyOptions{})
		ee = nil
		if !errors.As(err, &ee) || ee.Kind != envelope.ErrMalformed || !strings.HasPrefix(ee.Path, "meta/name") {
			t.Fatalf("ApplyExact(create 60B workload) err = %v, want ErrMalformed at meta/name", err)
		}

		// Absent without meta/revision creates the object with Created=true, defaults marked StateDefaulted.
		res, err := objs.ApplyExact(ctx, wlCtrl, decl, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("ApplyExact(create): %v", err)
		}
		if !res.Created || res.OwnerRevision < 1 {
			t.Fatalf("ApplyExact(create) = (created=%v ownerRev=%d), want (true, >=1)", res.Created, res.OwnerRevision)
		}
		if gen := getMetaInt(t, res.Object, "generation"); gen != 1 {
			t.Fatalf("generation = %d, want 1", gen)
		}
		exp, err := objs.Explain(ctx, unitObj, 0)
		if err != nil {
			t.Fatalf("Explain: %v", err)
		}
		if lf := findLeafEntry(t, exp, "spec/containers/a/image"); lf.State != ownership.StateOwned || lf.Owner != "ext:10:Controller:workload" || lf.Origin != ownership.OriginCreated {
			t.Fatalf("spec/containers/a/image = %+v, want owned(ext:10:Controller:workload, created)", lf)
		}
		if lf := findLeafEntry(t, exp, "spec/runtimeClass"); lf.State != ownership.StateDefaulted {
			t.Fatalf("spec/runtimeClass = %+v, want defaulted", lf)
		}

		// CreateOnly is also rejected with K101 before store read on existing objects.
		getsBefore := hs.getCalls.Load()
		txnsBefore := hs.txnCalls.Load()
		oe = nil
		_, err = objs.ApplyExact(ctx, wlCtrl, decl, resource.ApplyOptions{CreateOnly: true})
		if !errors.As(err, &oe) || oe.Code != ownership.CodeInvalidInput || oe.Path != "createOnly" {
			t.Fatalf("ApplyExact(CreateOnly, existing) err = %v, want K101 path=createOnly", err)
		}
		if hs.getCalls.Load() != getsBefore || hs.txnCalls.Load() != txnsBefore {
			t.Fatal("CreateOnly on existing object issued unexpected store ops")
		}
	})

	t.Run("validateMeta_not_called_on_existing_update", func(t *testing.T) {
		rawSchema, err := resource.CompileKindSchema("loose.schema.lkal", []byte(`@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    field "v" { type = .string, required = true }
  }
}
`))
		if err != nil {
			t.Fatalf("compile loose schema: %v", err)
		}
		strictSchema, err := resource.CompileKindSchema("strict.schema.lkal", []byte(`@lkal "0.1"
lkal-schema = "0.3"
root {
  field "meta" {
    type = .record
    field "name" { type = .string, max-length = 5 }
  }
  field "spec" {
    type = .record
    field "v" { type = .string, required = true }
  }
}
`))
		if err != nil {
			t.Fatalf("compile strict schema: %v", err)
		}
		st := newStore(t)
		looseObjs := resource.NewObjects(st, resource.Config{
			Now:     func() time.Time { return fixedNow },
			Rand:    &seqRand{},
			Tenant:  "alpha",
			Schemas: resource.Schemas{"item": rawSchema},
		})
		strictObjs := resource.NewObjects(st, resource.Config{
			Now:     func() time.Time { return fixedNow },
			Rand:    &seqRand{},
			Tenant:  "alpha",
			Schemas: resource.Schemas{"item": strictSchema},
		})
		seed := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  kind = "item"
  name = "longname"
}
spec {
  v = "one"
}
`)
		if _, err := looseObjs.ApplyExact(ctx, alice, seed, resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed loose ApplyExact: %v", err)
		}
		// Creating a new long name fails strict validateMeta.
		badNew := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  kind = "item"
  name = "longnew"
}
spec {
  v = "one"
}
`)
		if _, err := strictObjs.ApplyExact(ctx, alice, badNew, resource.ApplyOptions{}); err == nil {
			t.Fatal("expected strict validateMeta rejection on ApplyExact create")
		}
		// Updating the existing long-name object skips validateMeta.
		upd := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  kind = "item"
  name = "longname"
}
spec {
  v = "two"
}
`)
		res, err := strictObjs.ApplyExact(ctx, alice, upd, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("ApplyExact existing update unexpectedly failed validateMeta: %v", err)
		}
		if res.Created {
			t.Fatal("expected Created=false on existing update")
		}
	})

	t.Run("unit_full_container_replacements_and_lex_order", func(t *testing.T) {
		unitWithContainers := func(name, containersBlock string) lkal.Record {
			return parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "`+name+`"
}
spec {
  containers {
`+containersBlock+`
  }
}
`)
		}

		scenarios := []struct {
			name     string
			initial  string
			target   string
			wantKeys []string
		}{
			{
				name:     "same_order_a_to_c",
				initial:  "    a { order = 10, image = \"busybox:1\" }",
				target:   "    c { order = 10, image = \"busybox:2\" }",
				wantKeys: []string{"c"},
			},
			{
				name:     "same_order_c_to_a",
				initial:  "    c { order = 10, image = \"busybox:1\" }",
				target:   "    a { order = 10, image = \"busybox:2\" }",
				wantKeys: []string{"a"},
			},
			{
				name:     "different_order_a_to_c",
				initial:  "    a { order = 10, image = \"busybox:1\" }",
				target:   "    c { order = 20, image = \"busybox:2\" }",
				wantKeys: []string{"c"},
			},
			{
				name:     "one_to_two_reuse_order",
				initial:  "    a { order = 10, image = \"busybox:1\" }",
				target:   "    c { order = 10, image = \"busybox:2\" }\n    d { order = 20, image = \"busybox:3\" }",
				wantKeys: []string{"c", "d"},
			},
		}

		for _, sc := range scenarios {
			t.Run(sc.name, func(t *testing.T) {
				hs := &hookedTenantStore{Store: newStore(t)}
				objs := newWorkObjs(hs, nil, nil)
				uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u"}

				if _, err := objs.Apply(ctx, wlCtrl, unitWithContainers("u", sc.initial), resource.ApplyOptions{CreateOnly: true}); err != nil {
					t.Fatalf("seed Apply: %v", err)
				}
				// Seed foreign-owned spec/placement/** managed by placement controller.
				plDecl := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u"
}
spec {
  placement {
    node = "node-1"
    epoch = 1
  }
}
`)
				if _, err := objs.Apply(ctx, plCtrl, plDecl, resource.ApplyOptions{}); err != nil {
					t.Fatalf("seed placement Apply: %v", err)
				}

				txnsBefore := hs.txnCalls.Load()
				res, err := objs.ApplyExact(ctx, wlCtrl, unitWithContainers("u", sc.target), resource.ApplyOptions{})
				if err != nil {
					t.Fatalf("ApplyExact: %v", err)
				}
				if res.Created {
					t.Fatal("expected Created=false")
				}
				assertNoK604(t, res.Diagnostics)
				if got := hs.txnCalls.Load() - txnsBefore; got != 1 {
					t.Fatalf("txn calls = %d, want 1 atomic Txn", got)
				}

				specVal, _ := getFieldVal(res.Object, "spec")
				specRec := specVal.(lkal.Record)
				cVal, _ := getFieldVal(specRec, "containers")
				cRec := cVal.(lkal.Record)
				if len(cRec.Fields) != len(sc.wantKeys) {
					t.Fatalf("containers = %+v, want keys %v", cRec.Fields, sc.wantKeys)
				}
				for _, k := range sc.wantKeys {
					if _, ok := getFieldVal(cRec, k); !ok {
						t.Fatalf("missing container %q in %+v", k, cRec)
					}
				}
				// Foreign spec/placement/** preserved intact.
				pVal, ok := getFieldVal(specRec, "placement")
				if !ok {
					t.Fatal("spec/placement lost after ApplyExact")
				}
				nodeVal, _ := getFieldVal(pVal.(lkal.Record), "node")
				if !lkal.Equal(nodeVal, lkal.String("node-1")) {
					t.Fatalf("spec/placement/node = %v, want node-1", nodeVal)
				}
				exp, err := objs.Explain(ctx, uObj, 0)
				if err != nil {
					t.Fatalf("Explain: %v", err)
				}
				if lf := findLeafEntry(t, exp, "spec/placement/node"); lf.Owner != "ext:10:Controller:placement" {
					t.Fatalf("spec/placement/node owner = %q, want ext:10:Controller:placement", lf.Owner)
				}
			})
		}
	})

	t.Run("preserve_apply_and_prune_semantics", func(t *testing.T) {
		objs := newWorkObjs(newStore(t), nil, nil)
		uInit := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-d2"
  labels {
    keep = "1"
    drop = "2"
  }
}
spec {
  containers {
    a { order = 10, image = "busybox:1" }
  }
}
`)
		if _, err := objs.Apply(ctx, admin, uInit, resource.ApplyOptions{CreateOnly: true}); err != nil {
			t.Fatalf("seed Apply: %v", err)
		}
		uNext := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-d2"
  labels {
    keep = "1"
    added = "3"
  }
}
spec {
  containers {
    a { order = 10, image = "busybox:1" }
  }
}
`)
		// Apply never deletes retired meta/labels/drop and emits K604.
		applyRes, err := objs.Apply(ctx, admin, uNext, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("Apply: %v", err)
		}
		sawK604 := false
		for _, d := range applyRes.Diagnostics {
			if d.Code == ownership.CodePruneRequired {
				sawK604 = true
			}
		}
		if !sawK604 {
			t.Fatalf("expected K604 from Apply, got %+v", applyRes.Diagnostics)
		}
		mv, _ := getFieldVal(applyRes.Object, "meta")
		lv, _ := getFieldVal(mv.(lkal.Record), "labels")
		if _, exists := getFieldVal(lv.(lkal.Record), "drop"); !exists {
			t.Fatal("Apply unexpectedly deleted retired label")
		}
		// Prune deletes retired label without setting new leaves.
		uPrune := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-d2"
  labels {
    keep = "1"
    added = "3"
    notset = "4"
  }
}
spec {
  containers {
    a { order = 10, image = "busybox:1" }
  }
}
`)
		pruneRes, err := objs.Prune(ctx, admin, uPrune, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("Prune: %v", err)
		}
		mv, _ = getFieldVal(pruneRes.Object, "meta")
		lv, _ = getFieldVal(mv.(lkal.Record), "labels")
		if _, exists := getFieldVal(lv.(lkal.Record), "drop"); exists {
			t.Fatal("Prune did not delete retired label")
		}
		if _, exists := getFieldVal(lv.(lkal.Record), "notset"); exists {
			t.Fatal("Prune unexpectedly set new label")
		}
	})

	t.Run("atomic_container_and_device_key_ref_rename", func(t *testing.T) {
		objs := newWorkObjs(newStore(t), nil, nil)
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-gpu"}

		initDoc := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-gpu"
}
spec {
  containers {
    a {
      order = 10
      image = "busybox:1"
      mounts {
        m1 {
          source = "/data1"
          destination = "/mnt/data"
        }
      }
    }
  }
  devices {
    gpu-old-1 {
      class = "gpu-h100"
      container = "a"
    }
    gpu-old-2 {
      class = "gpu-h100"
      container = "a"
    }
  }
  deviceTopology {
    pair {
      requests = ["gpu-old-1", "gpu-old-2"]
      relation = .same
      level = .numa
    }
  }
}
`)
		if _, err := objs.ApplyExact(ctx, wlCtrl, initDoc, resource.ApplyOptions{}); err != nil {
			t.Fatalf("initial ApplyExact: %v", err)
		}

		// Rename container a -> c (reusing order=10 and mount destination) AND rename devices in 1 step.
		renamedDoc := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-gpu"
}
spec {
  containers {
    c {
      order = 10
      image = "busybox:2"
      mounts {
        m2 {
          source = "/data2"
          destination = "/mnt/data"
        }
      }
    }
  }
  devices {
    gpu-new-1 {
      class = "gpu-h100"
      container = "c"
    }
    gpu-new-2 {
      class = "gpu-h100"
      container = "c"
    }
  }
  deviceTopology {
    pair {
      requests = ["gpu-new-1", "gpu-new-2"]
      relation = .same
      level = .numa
    }
  }
}
`)
		res, err := objs.ApplyExact(ctx, wlCtrl, renamedDoc, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("atomic key-ref rename ApplyExact: %v", err)
		}
		assertNoK604(t, res.Diagnostics)
		revAfter := getMetaInt(t, res.Object, "revision")
		ownRevAfter := res.OwnerRevision

		// Dangling key-ref (retire container c while device still references c) fails with ErrMalformed (L511/L512) and leaves state untouched.
		danglingDoc := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-gpu"
}
spec {
  containers {
    d {
      order = 10
      image = "busybox:3"
    }
  }
  devices {
    gpu-new-1 {
      class = "gpu-h100"
      container = "c"
    }
  }
}
`)
		_, err = objs.ApplyExact(ctx, wlCtrl, danglingDoc, resource.ApplyOptions{})
		var ee *envelope.Error
		if !errors.As(err, &ee) || ee.Kind != envelope.ErrMalformed || (!strings.Contains(ee.Detail, "L511") && !strings.Contains(ee.Detail, "L512")) {
			t.Fatalf("dangling key-ref err = %v, want ErrMalformed (L511/L512)", err)
		}
		exp, err := objs.Explain(ctx, uObj, 0)
		if err != nil {
			t.Fatalf("Explain: %v", err)
		}
		if exp.Revision != revAfter || store.Rev(exp.OwnerRevision) != ownRevAfter {
			t.Fatalf("failed dangling key-ref mutated revisions: got (%d,%d), want (%d,%d)", exp.Revision, exp.OwnerRevision, revAfter, ownRevAfter)
		}
	})

	t.Run("strip_defaulted_and_variant_switch", func(t *testing.T) {
		varSchema, err := resource.CompileKindSchema("variant.schema.lkal", []byte(`@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "mode"
    field "mode" { type = .enum, values = [.v0, .v1], required = true }
    field "common" { type = .string, default = "base" }
    variant "v0" {
      field "v0def" { type = .int, default = 10 }
      field "sharedDef" { type = .int, default = 100 }
      field "v0own" { type = .string }
    }
    variant "v1" {
      field "v1def" { type = .int, default = 20 }
      field "sharedDef" { type = .int, default = 200 }
      field "v1own" { type = .string }
    }
  }
}
`))
		if err != nil {
			t.Fatalf("compile variant schema: %v", err)
		}
		objs := resource.NewObjects(newStore(t), resource.Config{
			Now:     func() time.Time { return fixedNow },
			Rand:    &seqRand{},
			Tenant:  "alpha",
			Schemas: resource.Schemas{"item": varSchema},
		})
		itemObj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "item", Name: "sw"}

		v0Doc := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  kind = "item"
  name = "sw"
}
spec {
  mode = .v0
  common = "custom"
  v0own = "owned-v0"
}
`)
		if _, err := objs.ApplyExact(ctx, alice, v0Doc, resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed v0 ApplyExact: %v", err)
		}

		// Switch v0 -> v1, retire v0own and common in 1 atomic step; v0def stripped, v1def/sharedDef=200/common="base" completed as defaulted.
		v1Doc := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  kind = "item"
  name = "sw"
}
spec {
  mode = .v1
  v1own = "owned-v1"
}
`)
		res, err := objs.ApplyExact(ctx, alice, v1Doc, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("v0->v1 ApplyExact: %v", err)
		}
		specVal, _ := getFieldVal(res.Object, "spec")
		specRec := specVal.(lkal.Record)
		if _, stale := getFieldVal(specRec, "v0def"); stale {
			t.Fatalf("stale v0def retained in %+v", specRec)
		}
		if _, stale := getFieldVal(specRec, "v0own"); stale {
			t.Fatalf("stale v0own retained in %+v", specRec)
		}
		for _, want := range []struct {
			k string
			v lkal.Value
		}{
			{"common", lkal.String("base")},
			{"v1def", lkal.Int(20)},
			{"sharedDef", lkal.Int(200)},
		} {
			got, ok := getFieldVal(specRec, want.k)
			if !ok || !lkal.Equal(got, want.v) {
				t.Fatalf("spec/%s = (%v, %v), want %v", want.k, got, ok, want.v)
			}
		}
		exp, err := objs.Explain(ctx, itemObj, 0)
		if err != nil {
			t.Fatalf("Explain: %v", err)
		}
		for _, path := range []string{"spec/common", "spec/v1def", "spec/sharedDef"} {
			if lf := findLeafEntry(t, exp, path); lf.State != ownership.StateDefaulted {
				t.Fatalf("%s = %+v, want defaulted", path, lf)
			}
		}
		if lf := findLeafEntry(t, exp, "spec/v1own"); lf.State != ownership.StateOwned || lf.Origin != ownership.OriginCreated {
			t.Fatalf("spec/v1own = %+v, want owned/created", lf)
		}
	})

	t.Run("noop_claim_defaulted_retire_default_value_and_retired_modified", func(t *testing.T) {
		hs := &hookedTenantStore{Store: newStore(t)}
		objs := newWorkObjs(hs, nil, nil)
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-meta"}

		baseDecl := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-meta"
  labels {
    note = "keep"
  }
}
spec {
  containers {
    a { order = 10, image = "busybox:1" }
  }
}
`)
		created, err := objs.ApplyExact(ctx, admin, baseDecl, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("create ApplyExact: %v", err)
		}
		oRev0 := getMetaInt(t, created.Object, "revision")
		ownRev0 := created.OwnerRevision

		// 1. Exact no-op issues zero Txn calls and leaves both revisions unchanged.
		txnsBefore := hs.txnCalls.Load()
		noopRes, err := objs.ApplyExact(ctx, admin, baseDecl, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("noop ApplyExact: %v", err)
		}
		if hs.txnCalls.Load() != txnsBefore {
			t.Fatalf("noop issued %d Txn calls, want 0", hs.txnCalls.Load()-txnsBefore)
		}
		if getMetaInt(t, noopRes.Object, "revision") != oRev0 || noopRes.OwnerRevision != ownRev0 {
			t.Fatalf("noop moved revisions: (%d,%d) != (%d,%d)", getMetaInt(t, noopRes.Object, "revision"), noopRes.OwnerRevision, oRev0, ownRev0)
		}

		// 2. Claiming equal-value .defaulted leaf (spec/runtimeClass = "runc") updates own/ only.
		claimDecl := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-meta"
  labels {
    note = "keep"
  }
}
spec {
  runtimeClass = "runc"
  containers {
    a { order = 10, image = "busybox:1" }
  }
}
`)
		claimRes, err := objs.ApplyExact(ctx, admin, claimDecl, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("claim defaulted ApplyExact: %v", err)
		}
		if getMetaInt(t, claimRes.Object, "revision") != oRev0 {
			t.Fatalf("claim equal defaulted bumped o/ revision %d -> %d", oRev0, getMetaInt(t, claimRes.Object, "revision"))
		}
		if claimRes.OwnerRevision <= ownRev0 {
			t.Fatalf("claim equal defaulted did not bump own/ revision: %d <= %d", claimRes.OwnerRevision, ownRev0)
		}
		expClaim, err := objs.Explain(ctx, uObj, 0)
		if err != nil {
			t.Fatalf("Explain after claim: %v", err)
		}
		if lf := findLeafEntry(t, expClaim, "spec/runtimeClass"); lf.State != ownership.StateOwned || lf.Origin != ownership.OriginCreated {
			t.Fatalf("spec/runtimeClass = %+v, want owned/created", lf)
		}

		// 3. Retiring owned default-value leaf returns it to StateDefaulted via metadata-only own/ update.
		retireDefRes, err := objs.ApplyExact(ctx, admin, baseDecl, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("retire equal default ApplyExact: %v", err)
		}
		if getMetaInt(t, retireDefRes.Object, "revision") != oRev0 {
			t.Fatalf("retire equal default bumped o/ revision %d -> %d", oRev0, getMetaInt(t, retireDefRes.Object, "revision"))
		}
		if retireDefRes.OwnerRevision <= claimRes.OwnerRevision {
			t.Fatalf("retire equal default did not bump own/ revision")
		}
		expRetDef, err := objs.Explain(ctx, uObj, 0)
		if err != nil {
			t.Fatalf("Explain after retire default: %v", err)
		}
		if lf := findLeafEntry(t, expRetDef, "spec/runtimeClass"); lf.State != ownership.StateDefaulted {
			t.Fatalf("spec/runtimeClass = %+v, want defaulted", lf)
		}

		// 4. Retired .modified leaf (Release -> Adopt) is unmanaged without deleting value.
		noteLeaf := findLeafEntry(t, expRetDef, "meta/labels/note")
		relRes, err := objs.Release(ctx, admin, uObj, resource.ResolveOptions{
			Path:             "meta/labels/note",
			Expect:           noteLeaf.Expect,
			ExpectedOwnerRev: store.Rev(expRetDef.OwnerRevision),
		})
		if err != nil {
			t.Fatalf("Release: %v", err)
		}
		unownedNote := findLeafEntry(t, relRes.Explanation, "meta/labels/note")
		adoptRes, err := objs.Adopt(ctx, admin, uObj, resource.ResolveOptions{
			Path:             "meta/labels/note",
			Expect:           unownedNote.Expect,
			ExpectedOwnerRev: store.Rev(relRes.Explanation.OwnerRevision),
		})
		if err != nil {
			t.Fatalf("Adopt: %v", err)
		}
		if lf := findLeafEntry(t, adoptRes.Explanation, "meta/labels/note"); lf.Origin != ownership.OriginModified {
			t.Fatalf("adopted origin = %v, want modified", lf.Origin)
		}
		omitNoteDecl := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-meta"
}
spec {
  containers {
    a { order = 10, image = "busybox:1" }
  }
}
`)
		unmanRes, err := objs.ApplyExact(ctx, admin, omitNoteDecl, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("unmanage retired modified ApplyExact: %v", err)
		}
		if getMetaInt(t, unmanRes.Object, "revision") != oRev0 {
			t.Fatalf("unmanage bumped o/ rev %d -> %d", oRev0, getMetaInt(t, unmanRes.Object, "revision"))
		}
		if unmanRes.OwnerRevision <= store.Rev(adoptRes.Explanation.OwnerRevision) {
			t.Fatal("unmanage did not advance own/ rev")
		}
		mv, _ := getFieldVal(unmanRes.Object, "meta")
		lv, _ := getFieldVal(mv.(lkal.Record), "labels")
		if v, ok := getFieldVal(lv.(lkal.Record), "note"); !ok || !lkal.Equal(v, lkal.String("keep")) {
			t.Fatalf("retired modified value deleted or altered: (%v, %v)", v, ok)
		}
		expUnman, err := objs.Explain(ctx, uObj, 0)
		if err != nil {
			t.Fatalf("Explain after unmanage: %v", err)
		}
		if lf := findLeafEntry(t, expUnman, "meta/labels/note"); lf.State != ownership.StateUnowned {
			t.Fatalf("meta/labels/note = %+v, want unowned", lf)
		}
	})

	t.Run("foreign_conflict_k201_and_retired_container_foreign_leaf_l502", func(t *testing.T) {
		objs := newWorkObjs(newStore(t), nil, nil)
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-foreign"}

		initDoc := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-foreign"
}
spec {
  containers {
    a { order = 10, image = "busybox:1" }
  }
}
`)
		if _, err := objs.Apply(ctx, wlCtrl, initDoc, resource.ApplyOptions{CreateOnly: true}); err != nil {
			t.Fatalf("seed unit: %v", err)
		}
		plDoc := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-foreign"
}
spec {
  placement {
    node = "node-1"
    epoch = 1
  }
}
`)
		if _, err := objs.Apply(ctx, plCtrl, plDoc, resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed placement: %v", err)
		}
		// Admin adds a foreign leaf under container a.
		envDoc := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-foreign"
}
spec {
  containers {
    a {
      env {
        X = "1"
      }
    }
  }
}
`)
		seeded, err := objs.Apply(ctx, admin, envDoc, resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("seed admin env leaf: %v", err)
		}
		revBefore := getMetaInt(t, seeded.Object, "revision")
		ownRevBefore := seeded.OwnerRevision

		// K201 All-or-Nothing conflict when admin-scoped caller declares foreign placement leaf alongside container swap.
		conflictDoc := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-foreign"
}
spec {
  containers {
    c { order = 10, image = "busybox:2" }
  }
  placement {
    node = "node-9"
    epoch = 1
  }
}
`)
		_, err = objs.ApplyExact(ctx, admin, conflictDoc, resource.ApplyOptions{})
		var oe *ownership.Error
		if !errors.As(err, &oe) || oe.Code != ownership.CodeOwnershipConflict {
			t.Fatalf("foreign overlap err = %v, want K201", err)
		}
		exp, err := objs.Explain(ctx, uObj, 0)
		if err != nil {
			t.Fatalf("Explain after K201: %v", err)
		}
		if exp.Revision != revBefore || store.Rev(exp.OwnerRevision) != ownRevBefore {
			t.Fatalf("K201 mutated store: (%d,%d) != (%d,%d)", exp.Revision, exp.OwnerRevision, revBefore, ownRevBefore)
		}

		// Workload controller replacing {a} -> {c} while admin owns spec/containers/a/env/X fails with L502 (not K201).
		replaceDoc := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-foreign"
}
spec {
  containers {
    c { order = 10, image = "busybox:2" }
  }
}
`)
		_, err = objs.ApplyExact(ctx, wlCtrl, replaceDoc, resource.ApplyOptions{})
		var ee *envelope.Error
		if !errors.As(err, &ee) || ee.Kind != envelope.ErrMalformed || !strings.Contains(ee.Detail, "L502") {
			t.Fatalf("retired container with foreign leaf err = %v, want ErrMalformed containing L502", err)
		}
		if errors.Is(err, ownership.ErrOwnershipConflict) {
			t.Fatalf("expected L502, not K201: %v", err)
		}
		exp2, err := objs.Explain(ctx, uObj, 0)
		if err != nil {
			t.Fatalf("Explain after L502: %v", err)
		}
		if exp2.Revision != revBefore || store.Rev(exp2.OwnerRevision) != ownRevBefore {
			t.Fatalf("L502 mutated store: (%d,%d) != (%d,%d)", exp2.Revision, exp2.OwnerRevision, revBefore, ownRevBefore)
		}
	})

	t.Run("missing_perm_delete_k401_and_k603_k204", func(t *testing.T) {
		flexSchema, err := resource.CompileKindSchema("flex.schema.lkal", []byte(`@lkal "0.1"
lkal-schema = "0.2"
root {
  field "spec" {
    type = .record
    field "a" { type = .string }
    field "b" { type = .string }
    field "dyn" { type = .any }
  }
}
`))
		if err != nil {
			t.Fatalf("compile flex schema: %v", err)
		}
		noDelete := identity.Principal{Type: "User", ID: "nodelete"}
		allowDelete := false
		resolver := func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
			actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
			if err != nil {
				return "", ownership.Scope{}, err
			}
			if p == noDelete && !allowDelete {
				return ownership.ActorID(actor), ownership.RootScope(ownership.PermSet | ownership.PermOwn), nil
			}
			return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
		}
		objs := resource.NewObjects(newStore(t), resource.Config{
			Now:           func() time.Time { return fixedNow },
			Rand:          &seqRand{},
			Tenant:        "alpha",
			Schemas:       resource.Schemas{"flex": flexSchema},
			ScopeResolver: resolver,
		})
		flexObj := keyspace.Object{Group: keyspace.CoreGroup, Kind: "flex", Name: "f1"}

		// Create with a="1", then without PermDelete try retiring a while setting b="2" -> K401 all-or-nothing.
		if _, err := objs.ApplyExact(ctx, noDelete, parseEnvelopeDoc(t, `@lkal "0.1"
meta { kind = "flex", name = "f1" }
spec { a = "1" }
`), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed flex: %v", err)
		}
		_, err = objs.ApplyExact(ctx, noDelete, parseEnvelopeDoc(t, `@lkal "0.1"
meta { kind = "flex", name = "f1" }
spec { b = "2" }
`), resource.ApplyOptions{})
		var oe *ownership.Error
		if !errors.As(err, &oe) || oe.Code != ownership.CodePolicyDenied {
			t.Fatalf("missing PermDelete err = %v, want K401", err)
		}
		gotDoc, err := objs.Get(ctx, flexObj)
		if err != nil {
			t.Fatalf("Get after K401: %v", err)
		}
		sv, _ := getFieldVal(gotDoc, "spec")
		if _, hasB := getFieldVal(sv.(lkal.Record), "b"); hasB {
			t.Fatal("K401 partially applied spec/b")
		}

		// K204 migration conflict when retired self .created leaf overlaps declared ancestor.
		flexObj2 := keyspace.Object{Group: keyspace.CoreGroup, Kind: "flex", Name: "f2"}
		if _, err := objs.ApplyExact(ctx, alice, parseEnvelopeDoc(t, `@lkal "0.1"
meta { kind = "flex", name = "f2" }
spec { dyn { leaf = "x" } }
`), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed f2: %v", err)
		}
		oe = nil
		_, err = objs.ApplyExact(ctx, alice, parseEnvelopeDoc(t, `@lkal "0.1"
meta { kind = "flex", name = "f2" }
spec { dyn = "scalar" }
`), resource.ApplyOptions{})
		if !errors.As(err, &oe) || oe.Code != ownership.CodeMigrationRequired {
			t.Fatalf("created overlap err = %v, want K204", err)
		}

		// K603 preserved when retired self .modified leaf overlaps declared ancestor.
		exp2, err := objs.Explain(ctx, flexObj2, 0)
		if err != nil {
			t.Fatalf("Explain f2: %v", err)
		}
		dynLeaf := findLeafEntry(t, exp2, "spec/dyn/leaf")
		rel, err := objs.Release(ctx, alice, flexObj2, resource.ResolveOptions{
			Path:             "spec/dyn/leaf",
			Expect:           dynLeaf.Expect,
			ExpectedOwnerRev: store.Rev(exp2.OwnerRevision),
		})
		if err != nil {
			t.Fatalf("Release dyn/leaf: %v", err)
		}
		unownedDyn := findLeafEntry(t, rel.Explanation, "spec/dyn/leaf")
		if _, err := objs.Adopt(ctx, alice, flexObj2, resource.ResolveOptions{
			Path:             "spec/dyn/leaf",
			Expect:           unownedDyn.Expect,
			ExpectedOwnerRev: store.Rev(rel.Explanation.OwnerRevision),
		}); err != nil {
			t.Fatalf("Adopt dyn/leaf: %v", err)
		}
		k603Res, err := objs.ApplyExact(ctx, alice, parseEnvelopeDoc(t, `@lkal "0.1"
meta { kind = "flex", name = "f2" }
spec { dyn = "scalar" }
`), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("ApplyExact K603: %v", err)
		}
		sawK603 := false
		for _, d := range k603Res.Diagnostics {
			if d.Code == ownership.CodeDeferredUntilRelease {
				sawK603 = true
			}
		}
		if !sawK603 {
			t.Fatalf("expected K603 diagnostic, got %+v", k603Res.Diagnostics)
		}
	})

	t.Run("refs_validation_and_backref_atomic_swap", func(t *testing.T) {
		st := newStore(t)
		objs := newWorkObjs(st, nil, nil)
		s1 := parseEnvelopeDoc(t, `@lkal "0.1"
meta { kind = "secret", name = "s1" }
spec { data { k = "1" } }
`)
		s2 := parseEnvelopeDoc(t, `@lkal "0.1"
meta { kind = "secret", name = "s2" }
spec { data { k = "2" } }
`)
		if _, err := objs.Create(ctx, admin, s1); err != nil {
			t.Fatalf("create s1: %v", err)
		}
		if _, err := objs.Create(ctx, admin, s2); err != nil {
			t.Fatalf("create s2: %v", err)
		}

		uS1 := parseEnvelopeDoc(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-ref" }
spec {
  containers { a { order = 10, image = "busybox:1" } }
  refs { r1 = &secret/s1 }
}
`)
		if _, err := objs.ApplyExact(ctx, wlCtrl, uS1, resource.ApplyOptions{}); err != nil {
			t.Fatalf("ApplyExact create with ref s1: %v", err)
		}

		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-ref"}
		brKey := func(secretName string) string {
			k, err := (keyspace.Key{
				Family: keyspace.FamilyBackRef,
				Tenant: "alpha",
				Object: keyspace.Object{Group: keyspace.CoreGroup, Kind: "secret", Name: secretName},
				Source: uObj,
			}).Rel()
			if err != nil {
				t.Fatalf("backref key: %v", err)
			}
			return k
		}
		if _, _, err := st.Get(ctx, brKey("s1"), 0); err != nil {
			t.Fatalf("expected backref to s1: %v", err)
		}

		// Replace spec/refs { r1 = &secret/s1 } -> { r2 = &secret/s2 } atomically.
		uS2 := parseEnvelopeDoc(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-ref" }
spec {
  containers { a { order = 10, image = "busybox:1" } }
  refs { r2 = &secret/s2 }
}
`)
		if _, err := objs.ApplyExact(ctx, wlCtrl, uS2, resource.ApplyOptions{}); err != nil {
			t.Fatalf("ApplyExact swap refs s1->s2: %v", err)
		}
		if _, _, err := st.Get(ctx, brKey("s1"), 0); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("expected stale backref to s1 deleted, got err=%v", err)
		}
		if _, _, err := st.Get(ctx, brKey("s2"), 0); err != nil {
			t.Fatalf("expected new backref to s2: %v", err)
		}

		// Missing target ref fails with refs.ErrNotFound and keeps s2 backref intact.
		uMissing := parseEnvelopeDoc(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-ref" }
spec {
  containers { a { order = 10, image = "busybox:1" } }
  refs { r3 = &secret/missing }
}
`)
		_, err := objs.ApplyExact(ctx, wlCtrl, uMissing, resource.ApplyOptions{})
		var re *refs.Error
		if !errors.As(err, &re) || re.Kind != refs.ErrNotFound {
			t.Fatalf("missing ref err = %v, want refs.ErrNotFound", err)
		}
		if _, _, err := st.Get(ctx, brKey("s2"), 0); err != nil {
			t.Fatalf("failed ref update dropped backref to s2: %v", err)
		}
	})

	t.Run("revision_cas_k502_exclusions_and_read_failed", func(t *testing.T) {
		cfg, aliceP, _, _ := adr0052Config()
		base := newStore(t)
		hs := &hookedTenantStore{Store: base}
		objs := resource.NewObjects(hs, cfg)

		created, err := objs.ApplyExact(ctx, aliceP, adrWorkloadDoc("w-cas", 0, f("payload", lkal.String("v1"))), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("seed ApplyExact: %v", err)
		}
		rev := getMetaInt(t, created.Object, "revision")

		// Stale meta/revision -> ErrConflict at meta/revision.
		_, err = objs.ApplyExact(ctx, aliceP, adrWorkloadDoc("w-cas", rev+99, f("payload", lkal.String("v2"))), resource.ApplyOptions{})
		var ee *envelope.Error
		if !errors.As(err, &ee) || ee.Kind != envelope.ErrConflict || ee.Path != resource.RevisionPath {
			t.Fatalf("stale meta/revision err = %v, want ErrConflict", err)
		}

		// Stale ExpectedOwnerRev -> K201; stale Expect -> K203.
		_, err = objs.ApplyExact(ctx, aliceP, adrWorkloadDoc("w-cas", rev, f("payload", lkal.String("v2"))), resource.ApplyOptions{ExpectedOwnerRev: created.OwnerRevision + 5})
		var oe *ownership.Error
		if !errors.As(err, &oe) || oe.Code != ownership.CodeOwnershipConflict {
			t.Fatalf("stale ownerRev err = %v, want K201", err)
		}
		oe = nil
		_, err = objs.ApplyExact(ctx, aliceP, adrWorkloadDoc("w-cas", rev, f("payload", lkal.String("v2"))), resource.ApplyOptions{Expect: "bogus"})
		if !errors.As(err, &oe) || oe.Code != ownership.CodeExternalDrift {
			t.Fatalf("stale expect err = %v, want K203", err)
		}

		// Concurrent Txn CAS ok=false -> ErrConflict at meta/revision.
		hs.onTxn = func(_ int32, _ context.Context, _ []store.Cmp, _ []store.Op) (bool, store.Rev, error, bool) {
			return false, 0, nil, true
		}
		ee = nil
		_, err = objs.ApplyExact(ctx, aliceP, adrWorkloadDoc("w-cas", rev, f("payload", lkal.String("v2"))), resource.ApplyOptions{})
		if !errors.As(err, &ee) || ee.Kind != envelope.ErrConflict || ee.Path != resource.RevisionPath {
			t.Fatalf("concurrent Txn failure err = %v, want ErrConflict", err)
		}

		// Indeterminate Txn error -> K502 on both create and existing.
		sentinel := errors.New("injected transport timeout")
		hs.onTxn = func(_ int32, _ context.Context, _ []store.Cmp, _ []store.Op) (bool, store.Rev, error, bool) {
			return false, 0, sentinel, true
		}
		for _, tc := range []struct {
			label string
			doc   lkal.Record
		}{
			{"create", adrWorkloadDoc("w-k502-new", 0, f("payload", lkal.String("v1")))},
			{"existing", adrWorkloadDoc("w-cas", rev, f("payload", lkal.String("v2")))},
		} {
			_, err = objs.ApplyExact(ctx, aliceP, tc.doc, resource.ApplyOptions{})
			if !errors.Is(err, ownership.ErrIndeterminateOutcome) || !errors.Is(err, sentinel) {
				t.Fatalf("Txn error (%s) = %v, want K502 wrapping sentinel", tc.label, err)
			}
			if errors.Is(err, resource.ErrReadFailed) {
				t.Fatalf("Txn error (%s) must not match ErrReadFailed: %v", tc.label, err)
			}
		}

		// 3 excluded Txn errors pass through without K502.
		for _, excl := range []error{store.ErrTooLarge, store.ErrInvalidArgument, tenant.ErrFenced} {
			hs.onTxn = func(_ int32, _ context.Context, _ []store.Cmp, _ []store.Op) (bool, store.Rev, error, bool) {
				return false, 0, excl, true
			}
			_, err = objs.ApplyExact(ctx, aliceP, adrWorkloadDoc("w-cas", rev, f("payload", lkal.String("v2"))), resource.ApplyOptions{})
			if !errors.Is(err, excl) || errors.Is(err, ownership.ErrIndeterminateOutcome) {
				t.Fatalf("excluded Txn err %v mapped to %v", excl, err)
			}
		}
		hs.onTxn = nil

		// Pre-Txn Get failure -> ErrReadFailed (not K502).
		hs.onGet = func(_ int32, _ context.Context, _ string, _ store.Rev) (store.KV, store.Rev, error, bool) {
			return store.KV{}, 0, errors.New("read failed"), true
		}
		_, err = objs.ApplyExact(ctx, aliceP, adrWorkloadDoc("w-cas", 0, f("payload", lkal.String("v2"))), resource.ApplyOptions{})
		if !errors.Is(err, resource.ErrReadFailed) || errors.Is(err, ownership.ErrIndeterminateOutcome) {
			t.Fatalf("pre-Txn Get failure = %v, want ErrReadFailed", err)
		}
		hs.onGet = nil

		// Canceled context before Txn -> ErrReadFailed (not K502).
		cancelCtx, cancel := context.WithCancel(ctx)
		hs.onGet = func(_ int32, gctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error, bool) {
			kv, r, gerr := base.Get(ctx, key, atRev)
			cancel()
			return kv, r, gerr, true
		}
		txnsBefore := hs.txnCalls.Load()
		_, err = objs.ApplyExact(cancelCtx, aliceP, adrWorkloadDoc("w-new-cancel", 0, f("payload", lkal.String("v1"))), resource.ApplyOptions{})
		if !errors.Is(err, resource.ErrReadFailed) || errors.Is(err, ownership.ErrIndeterminateOutcome) {
			t.Fatalf("canceled ctx pre-Txn create = %v, want ErrReadFailed", err)
		}
		if hs.txnCalls.Load() != txnsBefore {
			t.Fatal("canceled ctx issued Txn")
		}
		hs.onGet = nil
	})

	t.Run("spiffe_tenant_spoofing_rejected_before_resolver_and_store", func(t *testing.T) {
		td, err := identity.ParseTrustDomain("cluster.local")
		if err != nil {
			t.Fatalf("ParseTrustDomain: %v", err)
		}
		unitBeta, err := identity.NewUnit(td, "beta", "api")
		if err != nil {
			t.Fatalf("NewUnit beta: %v", err)
		}
		unitAlpha, err := identity.NewUnit(td, "alpha", "web")
		if err != nil {
			t.Fatalf("NewUnit alpha: %v", err)
		}
		hs := &hookedTenantStore{Store: memstore.New()}
		resolverCalls := 0
		cfg, _ := patchObjectsConfig()
		cfg.Tenant = "alpha"
		cfg.TrustDomain = td
		cfg.ScopeResolver = func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
			resolverCalls++
			id, idErr := identity.FromPrincipal(p, td)
			if idErr != nil {
				return "", ownership.Scope{}, idErr
			}
			return ownership.ActorID(id.ActorID()), ownership.RootScope(ownership.PermRegular), nil
		}
		objs := resource.NewObjects(hs, cfg)
		_, err = objs.ApplyExact(ctx, unitBeta.Principal(), workloadCand("svc", 2), resource.ApplyOptions{})
		if !errors.Is(err, ownership.ErrPolicyDenied) {
			t.Fatalf("cross-tenant unit ApplyExact err = %v, want K401", err)
		}
		if resolverCalls != 0 || hs.getCalls.Load() != 0 {
			t.Fatalf("cross-tenant check ran resolver=%d get=%d, want 0", resolverCalls, hs.getCalls.Load())
		}
		res, err := objs.ApplyExact(ctx, unitAlpha.Principal(), workloadCand("svc", 2), resource.ApplyOptions{})
		if err != nil || !res.Created {
			t.Fatalf("same-tenant unit ApplyExact = (%+v, %v), want created", res, err)
		}
	})
}
