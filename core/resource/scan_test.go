package resource_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/work"
)

type readOnlyStore struct {
	store.Store
	t *testing.T
}

func (r *readOnlyStore) Txn(context.Context, []store.Cmp, []store.Op) (bool, store.Rev, error) {
	r.t.Helper()
	r.t.Fatal("ScanStoredSpecs called Txn on read-only store")
	return false, 0, errors.New("read-only store")
}

func (r *readOnlyStore) Compact(context.Context, store.Rev) error {
	r.t.Helper()
	r.t.Fatal("ScanStoredSpecs called Compact on read-only store")
	return errors.New("read-only store")
}

func seedRawStoredObject(t *testing.T, root store.Store, tenantName, uid, docSrc string) {
	t.Helper()
	cand := parseEnvelopeDoc(t, docSrc)
	obj, err := envelope.Object(cand)
	if err != nil {
		t.Fatalf("envelope.Object: %v", err)
	}
	storedDoc, err := envelope.Create(cand, uid)
	if err != nil {
		t.Fatalf("envelope.Create(%v): %v", obj, err)
	}
	raw, err := resource.Encode(storedDoc)
	if err != nil {
		t.Fatalf("resource.Encode(%v): %v", obj, err)
	}
	key, err := (keyspace.Key{
		Family: keyspace.FamilyObject,
		Tenant: tenantName,
		Object: obj,
	}).Encode()
	if err != nil {
		t.Fatalf("key.Encode(%s, %v): %v", tenantName, obj, err)
	}
	ok, _, err := root.Txn(context.Background(), nil, []store.Op{
		{Type: store.OpPut, Key: key, Value: raw},
	})
	if err != nil || !ok {
		t.Fatalf("seed %s: ok=%v err=%v", key, ok, err)
	}
}

func migrationScanSchemas(t *testing.T) resource.Schemas {
	t.Helper()
	schemas := maps.Clone(work.Schemas())
	npSchema, err := netpol.KindSchema()
	if err != nil {
		t.Fatalf("netpol.KindSchema: %v", err)
	}
	schemas[netpol.QualifiedResourceKind] = npSchema
	return schemas
}

func seedMigrationFixture(t *testing.T) (store.Store, []resource.ScanViolation) {
	t.Helper()
	ctx := context.Background()
	root := memstore.New()
	reg := tenant.NewRegistry(root)
	// Register tenants out of order to verify deterministic output ordering.
	if err := reg.Register(ctx, "beta"); err != nil {
		t.Fatalf("register beta: %v", err)
	}
	if err := reg.Register(ctx, "alpha"); err != nil {
		t.Fatalf("register alpha: %v", err)
	}

	// Non-object tenant key under own/ must not be scanned as an object.
	ownKey, err := (keyspace.Key{
		Family: keyspace.FamilyOwnership,
		Tenant: "alpha",
		Object: keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-ok"},
	}).Encode()
	if err != nil {
		t.Fatalf("ownKey: %v", err)
	}
	if ok, _, err := root.Txn(ctx, nil, []store.Op{
		{Type: store.OpPut, Key: ownKey, Value: []byte(`{"$lkal":"0.1"}`)},
	}); err != nil || !ok {
		t.Fatalf("seed own key: ok=%v err=%v", ok, err)
	}

	seedRawStoredObject(t, root, "alpha", "00000000-0000-4000-8000-000000000001", `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-ok"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 1000
  backoffMaxMs = 300000
}
`)
	seedRawStoredObject(t, root, "alpha", "00000000-0000-4000-8000-000000000002", `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "w-ok"
}
spec {
  replicas = 1
  template {
    containers "app" { order = 10, image = "img:1" }
    backoffBaseMs = 1000
    backoffMaxMs = 5000
  }
}
`)
	seedRawStoredObject(t, root, "alpha", "00000000-0000-4000-8000-000000000003", `@lkal "0.1"
meta {
  group = "net.nayutar"
  kind = "networkpolicy"
  name = "np-ok"
}
spec {
  rules "allow-http" {
    order = 10
    direction = .ingress
    peerTenant = "beta"
    protocol = .tcp
    ports { min = 80, max = 443 }
  }
}
`)
	seedRawStoredObject(t, root, "beta", "00000000-0000-4000-8000-000000000004", `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-ok-beta"
}
spec {
  containers "app" { order = 10, image = "img:1" }
}
`)

	seedRawStoredObject(t, root, "alpha", "00000000-0000-4000-8000-000000000010", `@lkal "0.1"
meta {
  group = "net.nayutar"
  kind = "networkpolicy"
  name = "np-bad-port"
}
spec {
  rules "bad-port" {
    order = 10
    direction = .ingress
    peerTenant = "beta"
    protocol = .tcp
    ports { min = 8080, max = 80 }
  }
}
`)
	seedRawStoredObject(t, root, "alpha", "00000000-0000-4000-8000-000000000011", `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-bad-backoff"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 5000
  backoffMaxMs = 1000
}
`)
	// One-sided backoffBaseMs exceeds default backoffMaxMs (300000) only after completion.
	seedRawStoredObject(t, root, "alpha", "00000000-0000-4000-8000-000000000012", `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-bad-backoff-onesided"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 500000
}
`)
	seedRawStoredObject(t, root, "alpha", "00000000-0000-4000-8000-000000000013", `@lkal "0.1"
meta {
  group = "apps.example.io"
  kind = "widget"
  name = "legacy-widget"
}
spec {
  size = 3
}
`)
	seedRawStoredObject(t, root, "beta", "00000000-0000-4000-8000-000000000014", `@lkal "0.1"
meta {
  group = "net.nayutar"
  kind = "networkpolicy"
  name = "np-no-peer"
}
spec {
  rules "no-peer" {
    order = 10
    direction = .egress
  }
}
`)
	seedRawStoredObject(t, root, "beta", "00000000-0000-4000-8000-000000000015", `@lkal "0.1"
meta {
  group = "net.nayutar"
  kind = "networkpolicy"
  name = "np-both-peers"
}
spec {
  rules "both-peers" {
    order = 10
    direction = .ingress
    peerTenant = "alpha"
    peerCIDR = "10.0.0.0/8"
  }
}
`)
	seedRawStoredObject(t, root, "beta", "00000000-0000-4000-8000-000000000016", `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "w-bad-backoff"
}
spec {
  replicas = 1
  template {
    containers "app" { order = 10, image = "img:1" }
    backoffBaseMs = 4000
    backoffMaxMs = 2000
  }
}
`)

	want := []resource.ScanViolation{
		{
			Tenant: "alpha",
			Kind:   netpol.QualifiedResourceKind,
			Name:   "np-bad-port",
			Code:   "L504",
			Path:   "spec/rules/bad-port/ports/max",
		},
		{
			Tenant: "alpha",
			Kind:   work.QualifiedUnit,
			Name:   "u-bad-backoff",
			Code:   "L504",
			Path:   "spec/backoffMaxMs",
		},
		{
			Tenant: "alpha",
			Kind:   work.QualifiedUnit,
			Name:   "u-bad-backoff-onesided",
			Code:   "L504",
			Path:   "spec/backoffMaxMs",
		},
		{
			Tenant: "alpha",
			Kind:   "widget.apps.example.io",
			Name:   "legacy-widget",
			Code:   resource.ScanCodeUnregisteredKind,
			Path:   "meta/kind",
		},
		{
			Tenant: "beta",
			Kind:   netpol.QualifiedResourceKind,
			Name:   "np-both-peers",
			Code:   "L511",
			Path:   "spec/rules/both-peers/peerCIDR",
		},
		{
			Tenant: "beta",
			Kind:   netpol.QualifiedResourceKind,
			Name:   "np-no-peer",
			Code:   "L502",
			Path:   "spec/rules/no-peer/peerTenant",
		},
		{
			Tenant: "beta",
			Kind:   work.QualifiedWorkload,
			Name:   "w-bad-backoff",
			Code:   "L504",
			Path:   "spec/template/backoffMaxMs",
		},
	}
	return root, want
}

func checkExpectedScanViolations(got, want []resource.ScanViolation) error {
	if len(got) != len(want) {
		return fmt.Errorf("violation count = %d, want %d\ngot:  %+v\nwant: %+v", len(got), len(want), got, want)
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.Tenant != w.Tenant || g.Kind != w.Kind || g.Name != w.Name || g.Code != w.Code || g.Path != w.Path {
			return fmt.Errorf("violation[%d] = (%s, %s, %s, %s, %s), want (%s, %s, %s, %s, %s)",
				i, g.Tenant, g.Kind, g.Name, g.Code, g.Path, w.Tenant, w.Kind, w.Name, w.Code, w.Path)
		}
		if g.Detail == "" {
			return fmt.Errorf("violation[%d] (%s/%s/%s) has empty Detail", i, g.Tenant, g.Kind, g.Name)
		}
	}
	return nil
}

func TestScanStoredSpecs(t *testing.T) {
	ctx := context.Background()
	root, want := seedMigrationFixture(t)
	schemas := migrationScanSchemas(t)

	ro := &readOnlyStore{Store: root, t: t}
	got1, err := resource.ScanStoredSpecs(ctx, ro, schemas)
	if err != nil {
		t.Fatalf("ScanStoredSpecs(1): %v", err)
	}
	if err := checkExpectedScanViolations(got1, want); err != nil {
		t.Fatal(err)
	}

	got2, err := resource.ScanStoredSpecs(ctx, ro, schemas)
	if err != nil {
		t.Fatalf("ScanStoredSpecs(2): %v", err)
	}
	if !slices.Equal(got1, got2) {
		t.Fatalf("non-deterministic scan order:\nrun1=%+v\nrun2=%+v", got1, got2)
	}
}

func TestScanStoredSpecsMutationControl(t *testing.T) {
	ctx := context.Background()
	root, want := seedMigrationFixture(t)

	openSpecSchema, err := resource.CompileKindSchema("open.schema.lkal", []byte(`@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    open = true
  }
}
`))
	if err != nil {
		t.Fatalf("compile open spec schema: %v", err)
	}

	t.Run("skip_validation_permissive_schemas", func(t *testing.T) {
		permissive := resource.Schemas{
			work.QualifiedUnit:           openSpecSchema,
			work.QualifiedWorkload:       openSpecSchema,
			netpol.QualifiedResourceKind: openSpecSchema,
		}
		got, err := resource.ScanStoredSpecs(ctx, root, permissive)
		if err != nil {
			t.Fatalf("ScanStoredSpecs(permissive): %v", err)
		}
		if len(got) != 1 || got[0].Code != resource.ScanCodeUnregisteredKind {
			t.Fatalf("permissive scan = %+v, want only unregistered kind", got)
		}
		if err := checkExpectedScanViolations(got, want); err == nil {
			t.Fatal("mutation (permissive schemas skipping spec validation) unexpectedly satisfied checkExpectedScanViolations")
		}
	})

	t.Run("skip_validation_via_hook", func(t *testing.T) {
		schemas := migrationScanSchemas(t)
		var got []resource.ScanViolation
		var scanErr error
		resource.WithScanSpecValidationDisabled(func() {
			got, scanErr = resource.ScanStoredSpecs(ctx, root, schemas)
		})
		if scanErr != nil {
			t.Fatalf("ScanStoredSpecs(disabled): %v", scanErr)
		}
		if len(got) != 1 || got[0].Code != resource.ScanCodeUnregisteredKind {
			t.Fatalf("disabled-validation scan = %+v, want only unregistered kind", got)
		}
		if err := checkExpectedScanViolations(got, want); err == nil {
			t.Fatal("mutation (disabled spec validation hook) unexpectedly satisfied checkExpectedScanViolations")
		}
	})
}

func TestScanStoredSpecsRejectsNilStoreAndInvalidSchemas(t *testing.T) {
	ctx := context.Background()
	if _, err := resource.ScanStoredSpecs(ctx, nil, nil); err == nil {
		t.Fatal("ScanStoredSpecs(nil store) = nil, want error")
	}
	if _, err := resource.ScanStoredSpecs(ctx, memstore.New(), resource.Schemas{"unit.work.nayutar": nil}); err == nil {
		t.Fatal("ScanStoredSpecs(nil KindSchema) = nil, want error")
	}
	got, err := resource.ScanStoredSpecs(ctx, memstore.New(), migrationScanSchemas(t))
	if err != nil {
		t.Fatalf("ScanStoredSpecs(empty): %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("ScanStoredSpecs(empty) = %+v, want empty", got)
	}
}
