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
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func newValidatedWorkObjects(t *testing.T, view tenant.Store, scopeResolver resource.ScopeResolver) *resource.Objects {
	t.Helper()
	fixedNow := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	return resource.NewObjects(view, resource.Config{
		Now:           func() time.Time { return fixedNow },
		Rand:          &seqRand{},
		Tenant:        "alpha",
		Schemas:       work.Schemas(),
		Authorizer:    allowAllWorkAuth{},
		ScopeResolver: scopeResolver,
	})
}

func newUnvalidatedWorkObjects(t *testing.T, view tenant.Store) *resource.Objects {
	t.Helper()
	fixedNow := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	schemas := work.Schemas()
	for k, ks := range schemas {
		schemas[k] = ks.UnsafeWithoutSpecValidatorForTest()
	}
	return resource.NewObjects(view, resource.Config{
		Now:        func() time.Time { return fixedNow },
		Rand:       &seqRand{},
		Tenant:     "alpha",
		Schemas:    schemas,
		Authorizer: allowAllWorkAuth{},
	})
}

func newTenantView(t *testing.T) tenant.Store {
	t.Helper()
	ctx := context.Background()
	root := memstore.New()
	reg := tenant.NewRegistry(root)
	if err := reg.Register(ctx, "alpha"); err != nil {
		t.Fatalf("register tenant: %v", err)
	}
	view, err := reg.View(ctx, "alpha")
	if err != nil {
		t.Fatalf("open tenant view: %v", err)
	}
	return view
}

func assertMalformedWithPath(t *testing.T, err error, wantPath string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected ErrMalformed at %q, got nil", wantPath)
	}
	var ee *envelope.Error
	if !errors.As(err, &ee) || ee.Kind != envelope.ErrMalformed {
		t.Fatalf("got error %v, want *envelope.Error{Kind: ErrMalformed}", err)
	}
	if ee.Path != wantPath {
		t.Fatalf("error path = %q, want %q (detail=%q)", ee.Path, wantPath, ee.Detail)
	}
	if strings.TrimSpace(ee.Detail) == "" {
		t.Fatalf("expected non-empty detail in %+v", ee)
	}
}

func validUnitDoc(t *testing.T, name string) lkal.Record {
	t.Helper()
	return parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "`+name+`"
}
spec {
  containers {
    a {
      order = 10
      image = "busybox:1"
    }
    b {
      order = 20
      image = "busybox:1"
    }
    c {
      order = 30
      image = "busybox:1"
    }
  }
}
`)
}

func badTimeSlicedUnitDoc(t *testing.T, name string) lkal.Record {
	t.Helper()
	return parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "`+name+`"
}
spec {
  containers {
    a {
      order = 10
      image = "busybox:1"
    }
    b {
      order = 20
      image = "busybox:1"
    }
    c {
      order = 30
      image = "busybox:1"
    }
  }
  devices {
    gpu {
      class = "gpu-h100"
      timeSliced {
        maxClients = 2
        containers = ["a", "b", "c"]
      }
    }
  }
}
`)
}

func badForNodeUnitDoc(t *testing.T, name string) lkal.Record {
	t.Helper()
	return parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "`+name+`"
}
spec {
  containers {
    a {
      order = 10
      image = "busybox:1"
    }
  }
  devices {
    gpu {
      class = "gpu-h100"
      container = "a"
    }
  }
  placement {
    node = "node-1"
    epoch = 1
    devices {
      gpu {
        forNode = "node-2"
        forRequest {
          class = "gpu-h100"
          container = "a"
        }
        ids = ["gpu-0"]
      }
    }
  }
}
`)
}

func withUIDAndRev(t *testing.T, doc lkal.Record, existing lkal.Record) lkal.Record {
	t.Helper()
	var uid lkal.Value
	var rev lkal.Value
	for _, f := range existing.Fields {
		if f.Key == "meta" {
			for _, mf := range f.Value.(lkal.Record).Fields {
				if mf.Key == "uid" {
					uid = mf.Value
				}
				if mf.Key == "revision" {
					rev = mf.Value
				}
			}
		}
	}
	out := make([]lkal.Field, len(doc.Fields))
	copy(out, doc.Fields)
	for i, f := range out {
		if f.Key == "meta" {
			m := f.Value.(lkal.Record)
			mf := make([]lkal.Field, len(m.Fields), len(m.Fields)+2)
			copy(mf, m.Fields)
			mf = append(mf,
				lkal.Field{Key: "uid", Value: uid},
				lkal.Field{Key: "revision", Value: rev},
			)
			out[i].Value = lkal.Record{Fields: mf}
		}
	}
	return lkal.Record{Fields: out}
}

func envelopeUID(t *testing.T, doc lkal.Record) string {
	t.Helper()
	for _, f := range doc.Fields {
		if f.Key != "meta" {
			continue
		}
		meta, ok := f.Value.(lkal.Record)
		if !ok {
			break
		}
		for _, mf := range meta.Fields {
			if mf.Key == "uid" {
				uid, ok := mf.Value.(lkal.String)
				if !ok || string(uid) == "" {
					t.Fatalf("meta/uid is not a non-empty string: %T (%v)", mf.Value, mf.Value)
				}
				return string(uid)
			}
		}
	}
	t.Fatal("missing meta/uid in envelope")
	return ""
}

func withLabel(doc lkal.Record, k, v string) lkal.Record {
	out := make([]lkal.Field, len(doc.Fields))
	copy(out, doc.Fields)
	for i, f := range out {
		if f.Key == "meta" {
			m := f.Value.(lkal.Record)
			mf := make([]lkal.Field, len(m.Fields), len(m.Fields)+1)
			copy(mf, m.Fields)
			mf = append(mf, lkal.Field{
				Key:   "labels",
				Value: lkal.Record{Fields: []lkal.Field{{Key: k, Value: lkal.String(v)}}},
			})
			out[i].Value = lkal.Record{Fields: mf}
		}
	}
	return lkal.Record{Fields: out}
}

func TestSpecValidatorRejectsUnitAllWriteEntrances(t *testing.T) {
	ctx := context.Background()
	principal := identity.Principal{Type: "User", ID: "alice"}

	type ruleCase struct {
		name      string
		wantPath  string
		badDoc    func(t *testing.T, name string) lkal.Record
		patchOps  func(t *testing.T) []patch.Op
		applyDecl func(t *testing.T, name string) lkal.Record
	}

	rules := []ruleCase{
		{
			name:     "timeSliced_exceeds_maxClients",
			wantPath: "spec/devices/gpu/timeSliced/containers",
			badDoc:   badTimeSlicedUnitDoc,
			patchOps: func(t *testing.T) []patch.Op {
				devRec := parseEnvelopeDoc(t, `@lkal "0.1"
gpu {
  class = "gpu-h100"
  timeSliced {
    maxClients = 2
    containers = ["a", "b", "c"]
  }
}
`)
				return []patch.Op{{Kind: patch.OpSet, Path: "spec/devices", Value: devRec}}
			},
			applyDecl: func(t *testing.T, name string) lkal.Record {
				return parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "`+name+`"
}
spec {
  devices {
    gpu {
      class = "gpu-h100"
      timeSliced {
        maxClients = 2
        containers = ["a", "b", "c"]
      }
    }
  }
}
`)
			},
		},
		{
			name:     "forNode_mismatch",
			wantPath: "spec/placement/devices/gpu/forNode",
			badDoc:   badForNodeUnitDoc,
			patchOps: func(t *testing.T) []patch.Op {
				plRec := parseEnvelopeDoc(t, `@lkal "0.1"
node = "node-1"
epoch = 1
devices {
  gpu {
    forNode = "node-2"
    forRequest {
      class = "gpu-h100"
      container = "a"
    }
    ids = ["gpu-0"]
  }
}
`)
				return []patch.Op{{Kind: patch.OpSet, Path: "spec/placement", Value: plRec}}
			},
			applyDecl: func(t *testing.T, name string) lkal.Record {
				return parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "`+name+`"
}
spec {
  placement {
    node = "node-1"
    epoch = 1
    devices {
      gpu {
        forNode = "node-2"
        forRequest {
          class = "gpu-h100"
          container = "a"
        }
        ids = ["gpu-0"]
      }
    }
  }
}
`)
			},
		},
	}

	for _, rc := range rules {
		t.Run(rc.name, func(t *testing.T) {
			t.Run("Create", func(t *testing.T) {
				objs := newValidatedWorkObjects(t, newTenantView(t), nil)
				_, err := objs.Create(ctx, principal, rc.badDoc(t, "u-create"))
				assertMalformedWithPath(t, err, rc.wantPath)
			})

			t.Run("Update", func(t *testing.T) {
				objs := newValidatedWorkObjects(t, newTenantView(t), nil)
				created, err := objs.Create(ctx, principal, validUnitDoc(t, "u-update"))
				if err != nil {
					t.Fatalf("seed Create: %v", err)
				}
				cand := withUIDAndRev(t, rc.badDoc(t, "u-update"), created)
				_, err = objs.Update(ctx, principal, cand)
				assertMalformedWithPath(t, err, rc.wantPath)
			})

			t.Run("Patch", func(t *testing.T) {
				objs := newValidatedWorkObjects(t, newTenantView(t), nil)
				if _, err := objs.Create(ctx, principal, validUnitDoc(t, "u-patch")); err != nil {
					t.Fatalf("seed Create: %v", err)
				}
				obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-patch"}
				_, err := objs.Patch(ctx, principal, obj, rc.patchOps(t))
				assertMalformedWithPath(t, err, rc.wantPath)
			})

			t.Run("Apply_create", func(t *testing.T) {
				objs := newValidatedWorkObjects(t, newTenantView(t), nil)
				_, err := objs.Apply(ctx, principal, rc.badDoc(t, "u-apply-new"), resource.ApplyOptions{})
				assertMalformedWithPath(t, err, rc.wantPath)
			})

			t.Run("Apply_existing", func(t *testing.T) {
				objs := newValidatedWorkObjects(t, newTenantView(t), nil)
				if _, err := objs.Create(ctx, principal, validUnitDoc(t, "u-apply-upd")); err != nil {
					t.Fatalf("seed Create: %v", err)
				}
				_, err := objs.Apply(ctx, principal, rc.applyDecl(t, "u-apply-upd"), resource.ApplyOptions{})
				assertMalformedWithPath(t, err, rc.wantPath)
			})

			t.Run("ApplyExact_create", func(t *testing.T) {
				objs := newValidatedWorkObjects(t, newTenantView(t), nil)
				_, err := objs.ApplyExact(ctx, principal, rc.badDoc(t, "u-apply-exact-new"), resource.ApplyOptions{})
				assertMalformedWithPath(t, err, rc.wantPath)
			})

			t.Run("ApplyExact_existing", func(t *testing.T) {
				objs := newValidatedWorkObjects(t, newTenantView(t), nil)
				if _, err := objs.Create(ctx, principal, validUnitDoc(t, "u-apply-exact-upd")); err != nil {
					t.Fatalf("seed Create: %v", err)
				}
				_, err := objs.ApplyExact(ctx, principal, rc.badDoc(t, "u-apply-exact-upd"), resource.ApplyOptions{})
				assertMalformedWithPath(t, err, rc.wantPath)
			})

			t.Run("Prune", func(t *testing.T) {
				view := newTenantView(t)
				unvalidated := newUnvalidatedWorkObjects(t, view)
				seeded := withLabel(rc.badDoc(t, "u-prune"), "tmp", "drop-me")
				if _, err := unvalidated.Create(ctx, principal, seeded); err != nil {
					t.Fatalf("seed unvalidated Create: %v", err)
				}
				objs := newValidatedWorkObjects(t, view, nil)
				_, err := objs.Prune(ctx, principal, rc.badDoc(t, "u-prune"), resource.ApplyOptions{})
				assertMalformedWithPath(t, err, rc.wantPath)
			})
		})
	}
}

func TestSpecValidatorRejectsWorkloadTimeSliced(t *testing.T) {
	ctx := context.Background()
	principal := identity.Principal{Type: "User", ID: "alice"}

	badWorkload := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "wl-bad"
}
spec {
  replicas = 1
  template {
    containers {
      a {
        order = 10
        image = "busybox:1"
      }
      b {
        order = 20
        image = "busybox:1"
      }
      c {
        order = 30
        image = "busybox:1"
      }
    }
    devices {
      gpu {
        class = "gpu-h100"
        timeSliced {
          maxClients = 2
          containers = ["a", "b", "c"]
        }
      }
    }
  }
}
`)
	objs := newValidatedWorkObjects(t, newTenantView(t), nil)
	_, err := objs.Create(ctx, principal, badWorkload)
	assertMalformedWithPath(t, err, "spec/template/devices/gpu/timeSliced/containers")
}

func TestSpecValidatorAllowsLegitimateParentWorkloadWriteWithChildPlacementDevices(t *testing.T) {
	ctx := context.Background()
	workloadCtrl := identity.Principal{Type: "Controller", ID: "workload"}
	placementCtrl := identity.Principal{Type: "Controller", ID: "placement"}

	mustExact := func(seg string) ownership.Rule {
		r, err := ownership.NewExactRule(ownership.Path{"spec", seg}, ownership.PermRegular)
		if err != nil {
			t.Fatalf("exact rule %s: %v", seg, err)
		}
		return r
	}
	mustSubtree := func(seg string) ownership.Rule {
		r, err := ownership.NewSubtreeRule(ownership.Path{"spec", seg}, ownership.PermRegular)
		if err != nil {
			t.Fatalf("subtree rule %s: %v", seg, err)
		}
		return r
	}
	parentUnitScope := ownership.MustNewScope(
		mustExact("owner"),
		mustExact("ownerUid"),
		mustSubtree("containers"),
		mustExact("runtimeClass"),
		mustExact("restart"),
		mustExact("stopGraceMs"),
		mustExact("backoffBaseMs"),
		mustExact("backoffMaxMs"),
		mustExact("backoffResetMs"),
		mustSubtree("devices"),
		mustSubtree("deviceTopology"),
		mustSubtree("refs"),
	)

	resolver := func(p identity.Principal, obj keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
		actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
		if err != nil {
			return "", ownership.Scope{}, err
		}
		if obj.Kind == work.KindUnit {
			switch p.ID {
			case "workload":
				return ownership.ActorID(actor), parentUnitScope, nil
			case "placement":
				return ownership.ActorID(actor), work.PlacementUnitScope(), nil
			}
		}
		return ownership.ActorID(actor), ownership.RootScope(ownership.PermRegular), nil
	}

	objs := newValidatedWorkObjects(t, newTenantView(t), resolver)

	wlDoc := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "app"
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
    devices {
      gpu {
        class = "gpu-h100"
        container = "a"
      }
    }
  }
}
`)
	wlCreated, err := objs.Create(ctx, workloadCtrl, wlDoc)
	if err != nil {
		t.Fatalf("create workload: %v", err)
	}
	wlUID := envelopeUID(t, wlCreated)

	unitDoc := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "app-0"
}
spec {
  owner = &workload.work.nayutar/app
  ownerUid = "`+wlUID+`"
  containers {
    a {
      order = 10
      image = "busybox:1"
    }
  }
  devices {
    gpu {
      class = "gpu-h100"
      container = "a"
    }
  }
}
`)
	if _, err := objs.Apply(ctx, workloadCtrl, unitDoc, resource.ApplyOptions{CreateOnly: true}); err != nil {
		t.Fatalf("create child unit: %v", err)
	}

	placementDecl := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "app-0"
}
spec {
  placement {
    node = "node-1"
    epoch = 1
    devices {
      gpu {
        forNode = "node-1"
        forRequest {
          class = "gpu-h100"
          container = "a"
        }
        ids = ["gpu-0"]
      }
    }
  }
}
`)
	if _, err := objs.Apply(ctx, placementCtrl, placementDecl, resource.ApplyOptions{}); err != nil {
		t.Fatalf("apply placement with devices: %v", err)
	}

	wlUpdated := withUIDAndRev(t, parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "app"
}
spec {
  replicas = 1
  template {
    containers {
      a {
        order = 10
        image = "busybox:2"
      }
    }
  }
}
`), wlCreated)
	if _, err := objs.Update(ctx, workloadCtrl, wlUpdated); err != nil {
		t.Fatalf("update parent workload while child has placement/devices: %v", err)
	}

	unitPruneDevices := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "app-0"
}
spec {
  owner = &workload.work.nayutar/app
  ownerUid = "`+wlUID+`"
  containers {
    a {
      order = 10
      image = "busybox:2"
    }
  }
}
`)
	if _, err := objs.Apply(ctx, workloadCtrl, unitPruneDevices, resource.ApplyOptions{}); err != nil {
		t.Fatalf("apply child unit image update while placement/devices exists: %v", err)
	}
	if _, err := objs.Prune(ctx, workloadCtrl, unitPruneDevices, resource.ApplyOptions{}); err != nil {
		t.Fatalf("prune child unit spec/devices while placement/devices exists: %v", err)
	}
}

func TestSpecValidatorInvocationAndReadExclusion(t *testing.T) {
	ctx := context.Background()
	principal := identity.Principal{Type: "User", ID: "alice"}

	var calls int
	var sawRuntimeClass string
	spyUnitSchema, err := work.UnitSchema().UnsafeWithoutSpecValidatorForTest().WithSpecValidator(func(spec lkal.Record) error {
		calls++
		for _, f := range spec.Fields {
			if f.Key == "runtimeClass" {
				if s, ok := f.Value.(lkal.String); ok {
					sawRuntimeClass = string(s)
				}
			}
		}
		return work.ValidateUnitSpec(spec)
	})
	if err != nil {
		t.Fatalf("bind spy validator: %v", err)
	}
	schemas := work.Schemas()
	schemas[work.QualifiedUnit] = spyUnitSchema
	objs := resource.NewObjects(newTenantView(t), resource.Config{
		Now:        func() time.Time { return time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC) },
		Rand:       &seqRand{},
		Tenant:     "alpha",
		Schemas:    schemas,
		Authorizer: allowAllWorkAuth{},
		ScopeResolver: func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
			actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
			if err != nil {
				return "", ownership.Scope{}, err
			}
			return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
		},
	})

	created, err := objs.Create(ctx, principal, validUnitDoc(t, "u-spy"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls after Create = %d, want 1", calls)
	}
	if sawRuntimeClass != work.DefaultRuntimeClass {
		t.Fatalf("SpecValidator did not see completed default runtimeClass: got %q, want %q", sawRuntimeClass, work.DefaultRuntimeClass)
	}

	obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-spy"}
	if _, err := objs.Get(ctx, obj); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if _, err := objs.List(ctx, work.GroupWork, work.KindUnit, resource.ListOptions{}); err != nil {
		t.Fatalf("List: %v", err)
	}
	if _, err := objs.Explain(ctx, obj, 0); err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls after Get/List/Explain = %d, want 1", calls)
	}

	statusDoc := withUIDAndRev(t, parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-spy"
}
status {
  observedGeneration = 1
  phase = .pending
}
`), created)
	if _, err := objs.UpdateStatus(ctx, statusDoc); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls after UpdateStatus = %d, want 1", calls)
	}
	if _, err := objs.PatchStatus(ctx, obj, []patch.Op{
		{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum("running")},
	}); err != nil {
		t.Fatalf("PatchStatus: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls after PatchStatus = %d, want 1", calls)
	}

	exp, err := objs.Explain(ctx, obj, 0)
	if err != nil {
		t.Fatalf("Explain before Release: %v", err)
	}
	var imgExpect string
	for _, lf := range exp.Leaves {
		if lf.Path.String() == "spec/containers/a/image" {
			imgExpect = lf.Expect
			break
		}
	}
	if imgExpect == "" {
		t.Fatal("missing spec/containers/a/image leaf in Explain output")
	}
	relRes, err := objs.Release(ctx, principal, obj, resource.ResolveOptions{
		Path:             "spec/containers/a/image",
		Expect:           imgExpect,
		ExpectedOwnerRev: store.Rev(exp.OwnerRevision),
	})
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls after Release = %d, want 1", calls)
	}
	var unownedExpect string
	for _, lf := range relRes.Explanation.Leaves {
		if lf.Path.String() == "spec/containers/a/image" {
			unownedExpect = lf.Expect
			break
		}
	}
	if _, err := objs.Adopt(ctx, identity.Principal{Type: "User", ID: "bob"}, obj, resource.ResolveOptions{
		Path:             "spec/containers/a/image",
		Expect:           unownedExpect,
		ExpectedOwnerRev: store.Rev(relRes.Explanation.OwnerRevision),
	}); err != nil {
		t.Fatalf("Adopt: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls after Adopt = %d, want 1", calls)
	}

	if err := objs.Delete(ctx, obj, 0); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls after Delete = %d, want 1", calls)
	}
}

func TestKindSchemaWithSpecValidatorContract(t *testing.T) {
	noop := func(lkal.Record) error { return nil }

	var nilSchema *resource.KindSchema
	if _, err := nilSchema.WithSpecValidator(noop); err == nil {
		t.Fatal("nil KindSchema WithSpecValidator succeeded, want error")
	}
	if got := nilSchema.UnsafeWithoutSpecValidatorForTest(); got != nil {
		t.Fatalf("nil KindSchema UnsafeWithoutSpecValidatorForTest = %v, want nil", got)
	}
	if _, err := (&resource.KindSchema{}).WithSpecValidator(noop); err == nil {
		t.Fatal("zero KindSchema (nil specSchema) WithSpecValidator succeeded, want error")
	}
	fresh, err := resource.CompileKindSchema("fresh-contract.schema.lkal", []byte(`@lkal "0.1"
lkal-schema = "0.3"
id = "nayutar:test/fresh-contract/0.3"
version = "0.3.0"
root {
  field "spec" {
    type = .record
    field "value" {
      type = .string
    }
  }
}
`))
	if err != nil {
		t.Fatalf("CompileKindSchema(fresh): %v", err)
	}
	if _, err := fresh.WithSpecValidator(nil); err == nil {
		t.Fatal("WithSpecValidator(nil) succeeded, want error")
	}
	if _, err := work.UnitSchema().WithSpecValidator(noop); err == nil {
		t.Fatal("overwrite bound UnitSchema validator succeeded, want error")
	}
	if _, err := work.WorkloadSchema().WithSpecValidator(noop); err == nil {
		t.Fatal("overwrite bound WorkloadSchema validator succeeded, want error")
	}
	if _, err := work.SecretSchema().WithSpecValidator(noop); err == nil {
		t.Fatal("overwrite bound SecretSchema validator succeeded, want error")
	}
	if _, err := work.ConfigMapSchema().WithSpecValidator(noop); err == nil {
		t.Fatal("overwrite bound ConfigMapSchema validator succeeded, want error")
	}

	// Binding and clearing return copies without mutating the receiver.
	base := fresh
	bound, err := base.WithSpecValidator(noop)
	if err != nil {
		t.Fatalf("bind validator on fresh KindSchema: %v", err)
	}
	if bound == base {
		t.Fatal("WithSpecValidator returned receiver instead of a copy")
	}
	if _, err := bound.WithSpecValidator(noop); err == nil {
		t.Fatal("re-binding bound schema succeeded, want error")
	}
	if _, err := base.WithSpecValidator(noop); err != nil {
		t.Fatalf("base schema mutated by WithSpecValidator: %v", err)
	}

	stripped := work.UnitSchema().UnsafeWithoutSpecValidatorForTest()
	if stripped == work.UnitSchema() {
		t.Fatal("UnsafeWithoutSpecValidatorForTest returned receiver instead of a copy")
	}
	if _, err := work.UnitSchema().WithSpecValidator(noop); err == nil {
		t.Fatal("UnsafeWithoutSpecValidatorForTest mutated original UnitSchema")
	}
	if _, err := stripped.WithSpecValidator(noop); err != nil {
		t.Fatalf("re-binding stripped copy failed: %v", err)
	}

	noopTransition := func(lkal.Record, lkal.Record) error { return nil }
	if _, err := nilSchema.WithSpecTransitionValidator(noopTransition); err == nil {
		t.Fatal("nil KindSchema WithSpecTransitionValidator succeeded, want error")
	}
	if _, err := (&resource.KindSchema{}).WithSpecTransitionValidator(noopTransition); err == nil {
		t.Fatal("zero KindSchema WithSpecTransitionValidator succeeded, want error")
	}
	if _, err := fresh.WithSpecTransitionValidator(nil); err == nil {
		t.Fatal("WithSpecTransitionValidator(nil) succeeded, want error")
	}
	if _, err := work.UnitSchema().WithSpecTransitionValidator(noopTransition); err == nil {
		t.Fatal("overwrite bound UnitSchema transition validator succeeded, want error")
	}
	boundT, err := base.WithSpecTransitionValidator(noopTransition)
	if err != nil {
		t.Fatalf("bind transition validator on fresh KindSchema: %v", err)
	}
	if boundT == base {
		t.Fatal("WithSpecTransitionValidator returned receiver instead of a copy")
	}
	if _, err := boundT.WithSpecTransitionValidator(noopTransition); err == nil {
		t.Fatal("re-binding bound transition validator succeeded, want error")
	}
	if _, err := stripped.WithSpecTransitionValidator(noopTransition); err != nil {
		t.Fatalf("re-binding transition validator on stripped copy failed: %v", err)
	}

	// Nil KindSchema in Config.Schemas still fails closed with refs.ErrInternal.
	ctx := context.Background()
	principal := identity.Principal{Type: "User", ID: "alice"}
	badSchemas := work.Schemas()
	badSchemas[work.QualifiedUnit] = nil
	objs := resource.NewObjects(newTenantView(t), resource.Config{
		Now:        func() time.Time { return time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC) },
		Rand:       &seqRand{},
		Tenant:     "alpha",
		Schemas:    badSchemas,
		Authorizer: allowAllWorkAuth{},
	})
	_, err = objs.Create(ctx, principal, validUnitDoc(t, "u-nil"))
	var re *refs.Error
	if !errors.As(err, &re) || re.Kind != refs.ErrInternal {
		t.Fatalf("nil schema config err = %v, want refs.ErrInternal", err)
	}
}
