package resource_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/identity"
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
  runtimeClass = "runc"
  restart = .onFailure
  stopGraceMs = 10000
  backoffBaseMs = 1000
  backoffMaxMs = 300000
  backoffResetMs = 60000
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
    runtimeClass = "runc"
    restart = .onFailure
    stopGraceMs = 10000
    backoffBaseMs = 1000
    backoffMaxMs = 5000
    backoffResetMs = 60000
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
  intraTenant = .allow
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
  runtimeClass = "runc"
  restart = .onFailure
  stopGraceMs = 10000
  backoffBaseMs = 1000
  backoffMaxMs = 300000
  backoffResetMs = 60000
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

	seedRawStoredObject(t, root, "alpha", "00000000-0000-4000-8000-000000000017", `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-uncompleted-default"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  runtimeClass = "runc"
  restart = .onFailure
  stopGraceMs = 10000
  backoffBaseMs = 1000
  backoffMaxMs = 300000
  backoffResetMs = 60000
  devices "gpu" {
    class = "gpu"
    container = "app"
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
			Kind:   work.QualifiedUnit,
			Name:   "u-uncompleted-default",
			Code:   resource.ScanCodeUncompletedDefault,
			Path:   "spec",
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

func TestScanStoredSpecsUncompletedDefault(t *testing.T) {
	ctx := context.Background()
	schemas := migrationScanSchemas(t)

	cases := []struct {
		name      string
		kind      string
		objName   string
		doc       string
		wantCode  string
		wantPath  string
		wantClean bool
	}{
		{
			name:      "unit_all_defaults_present_reordered",
			kind:      work.QualifiedUnit,
			objName:   "u-complete",
			wantClean: true,
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-complete"
}
spec {
  backoffResetMs = 60000
  restart = .onFailure
  devices "gpu" {
    container = "app"
    count = 1
    class = "gpu"
    slice { memory = 1.0Gi, compute = 0.50 }
  }
  placement {
    node = "node-1"
    epoch = 1
    devices "gpu" {
      forNode = "node-1"
      forRequest {
        class = "gpu"
        count = 1
        container = "app"
      }
      ids = ["gpu-0"]
    }
  }
  backoffMaxMs = 300000
  runtimeClass = "runc"
  stopGraceMs = 10000
  backoffBaseMs = 1000
  containers "app" {
    image = "img:1"
    order = 10
    mounts "data" {
      source = "/src"
      destination = "/dst"
      type = "bind"
    }
  }
}
`,
		},
		{
			name:     "unit_missing_runtimeClass",
			kind:     work.QualifiedUnit,
			objName:  "u-no-rc",
			wantCode: resource.ScanCodeUncompletedDefault,
			wantPath: "spec",
			doc: `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-no-rc" }
spec {
  containers "app" { order = 10, image = "img:1" }
  restart = .onFailure
  stopGraceMs = 10000
  backoffBaseMs = 1000
  backoffMaxMs = 300000
  backoffResetMs = 60000
}
`,
		},
		{
			name:     "unit_missing_restart",
			kind:     work.QualifiedUnit,
			objName:  "u-no-restart",
			wantCode: resource.ScanCodeUncompletedDefault,
			wantPath: "spec",
			doc: `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-no-restart" }
spec {
  containers "app" { order = 10, image = "img:1" }
  runtimeClass = "runc"
  stopGraceMs = 10000
  backoffBaseMs = 1000
  backoffMaxMs = 300000
  backoffResetMs = 60000
}
`,
		},
		{
			name:     "unit_missing_stopGraceMs",
			kind:     work.QualifiedUnit,
			objName:  "u-no-grace",
			wantCode: resource.ScanCodeUncompletedDefault,
			wantPath: "spec",
			doc: `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-no-grace" }
spec {
  containers "app" { order = 10, image = "img:1" }
  runtimeClass = "runc"
  restart = .onFailure
  backoffBaseMs = 1000
  backoffMaxMs = 300000
  backoffResetMs = 60000
}
`,
		},
		{
			name:     "unit_missing_backoffBaseMs",
			kind:     work.QualifiedUnit,
			objName:  "u-no-bbase",
			wantCode: resource.ScanCodeUncompletedDefault,
			wantPath: "spec",
			doc: `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-no-bbase" }
spec {
  containers "app" { order = 10, image = "img:1" }
  runtimeClass = "runc"
  restart = .onFailure
  stopGraceMs = 10000
  backoffMaxMs = 300000
  backoffResetMs = 60000
}
`,
		},
		{
			name:     "unit_missing_backoffMaxMs",
			kind:     work.QualifiedUnit,
			objName:  "u-no-bmax",
			wantCode: resource.ScanCodeUncompletedDefault,
			wantPath: "spec",
			doc: `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-no-bmax" }
spec {
  containers "app" { order = 10, image = "img:1" }
  runtimeClass = "runc"
  restart = .onFailure
  stopGraceMs = 10000
  backoffBaseMs = 1000
  backoffResetMs = 60000
}
`,
		},
		{
			name:     "unit_missing_backoffResetMs",
			kind:     work.QualifiedUnit,
			objName:  "u-no-breset",
			wantCode: resource.ScanCodeUncompletedDefault,
			wantPath: "spec",
			doc: `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-no-breset" }
spec {
  containers "app" { order = 10, image = "img:1" }
  runtimeClass = "runc"
  restart = .onFailure
  stopGraceMs = 10000
  backoffBaseMs = 1000
  backoffMaxMs = 300000
}
`,
		},
		{
			name:     "unit_missing_mount_type",
			kind:     work.QualifiedUnit,
			objName:  "u-no-mount-type",
			wantCode: resource.ScanCodeUncompletedDefault,
			wantPath: "spec",
			doc: `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-no-mount-type" }
spec {
  containers "app" {
    order = 10
    image = "img:1"
    mounts "data" { source = "/src", destination = "/dst" }
  }
  runtimeClass = "runc"
  restart = .onFailure
  stopGraceMs = 10000
  backoffBaseMs = 1000
  backoffMaxMs = 300000
  backoffResetMs = 60000
}
`,
		},
		{
			name:     "unit_missing_device_count",
			kind:     work.QualifiedUnit,
			objName:  "u-no-dev-count",
			wantCode: resource.ScanCodeUncompletedDefault,
			wantPath: "spec",
			doc: `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-no-dev-count" }
spec {
  containers "app" { order = 10, image = "img:1" }
  runtimeClass = "runc"
  restart = .onFailure
  stopGraceMs = 10000
  backoffBaseMs = 1000
  backoffMaxMs = 300000
  backoffResetMs = 60000
  devices "gpu" { class = "gpu", container = "app" }
}
`,
		},
		{
			name:     "unit_missing_placement_forRequest_count",
			kind:     work.QualifiedUnit,
			objName:  "u-no-place-count",
			wantCode: resource.ScanCodeUncompletedDefault,
			wantPath: "spec",
			doc: `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-no-place-count" }
spec {
  containers "app" { order = 10, image = "img:1" }
  runtimeClass = "runc"
  restart = .onFailure
  stopGraceMs = 10000
  backoffBaseMs = 1000
  backoffMaxMs = 300000
  backoffResetMs = 60000
  devices "gpu" { class = "gpu", count = 1, container = "app" }
  placement {
    node = "node-1"
    epoch = 1
    devices "gpu" {
      forNode = "node-1"
      forRequest { class = "gpu", container = "app" }
      ids = ["gpu-0"]
    }
  }
}
`,
		},
		{
			name:     "workload_missing_device_count",
			kind:     work.QualifiedWorkload,
			objName:  "w-no-dev-count",
			wantCode: resource.ScanCodeUncompletedDefault,
			wantPath: "spec",
			doc: `@lkal "0.1"
meta { group = "work.nayutar", kind = "workload", name = "w-no-dev-count" }
spec {
  replicas = 1
  template {
    containers "app" { order = 10, image = "img:1" }
    runtimeClass = "runc"
    restart = .onFailure
    stopGraceMs = 10000
    backoffBaseMs = 1000
    backoffMaxMs = 300000
    backoffResetMs = 60000
    devices "gpu" { class = "gpu", container = "app" }
  }
}
`,
		},
		{
			name:     "workload_missing_mount_type",
			kind:     work.QualifiedWorkload,
			objName:  "w-no-mount-type",
			wantCode: resource.ScanCodeUncompletedDefault,
			wantPath: "spec",
			doc: `@lkal "0.1"
meta { group = "work.nayutar", kind = "workload", name = "w-no-mount-type" }
spec {
  replicas = 1
  template {
    containers "app" {
      order = 10
      image = "img:1"
      mounts "data" { source = "/src", destination = "/dst" }
    }
    runtimeClass = "runc"
    restart = .onFailure
    stopGraceMs = 10000
    backoffBaseMs = 1000
    backoffMaxMs = 300000
    backoffResetMs = 60000
  }
}
`,
		},
		{
			name:     "netpol_missing_intraTenant",
			kind:     netpol.QualifiedResourceKind,
			objName:  "np-no-intra",
			wantCode: resource.ScanCodeUncompletedDefault,
			wantPath: "spec",
			doc: `@lkal "0.1"
meta { group = "net.nayutar", kind = "networkpolicy", name = "np-no-intra" }
spec {
  rules "r1" {
    order = 10
    direction = .ingress
    peerTenant = "beta"
    protocol = .tcp
  }
}
`,
		},
		{
			name:     "netpol_missing_rule_protocol",
			kind:     netpol.QualifiedResourceKind,
			objName:  "np-no-proto",
			wantCode: resource.ScanCodeUncompletedDefault,
			wantPath: "spec",
			doc: `@lkal "0.1"
meta { group = "net.nayutar", kind = "networkpolicy", name = "np-no-proto" }
spec {
  intraTenant = .allow
  rules "r1" {
    order = 10
    direction = .ingress
    peerTenant = "beta"
  }
}
`,
		},
		{
			name:     "post_complete_schema_error_precedes_uncompleted_default",
			kind:     work.QualifiedUnit,
			objName:  "u-onesided",
			wantCode: "L504",
			wantPath: "spec/backoffMaxMs",
			doc: `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-onesided" }
spec {
  containers "app" { order = 10, image = "img:1" }
  runtimeClass = "runc"
  restart = .onFailure
  stopGraceMs = 10000
  backoffBaseMs = 500000
  backoffResetMs = 60000
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := memstore.New()
			if err := tenant.NewRegistry(root).Register(ctx, "alpha"); err != nil {
				t.Fatalf("register alpha: %v", err)
			}
			seedRawStoredObject(t, root, "alpha", "00000000-0000-4000-8000-000000000101", tc.doc)

			got, err := resource.ScanStoredSpecs(ctx, &readOnlyStore{Store: root, t: t}, schemas)
			if err != nil {
				t.Fatalf("ScanStoredSpecs: %v", err)
			}
			if tc.wantClean {
				if len(got) != 0 {
					t.Fatalf("got violations %+v, want none", got)
				}
				return
			}
			want := []resource.ScanViolation{{
				Tenant: "alpha",
				Kind:   tc.kind,
				Name:   tc.objName,
				Code:   tc.wantCode,
				Path:   tc.wantPath,
			}}
			if err := checkExpectedScanViolations(got, want); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestScanStoredSpecsAcceptsObjectsCreateAndDetectsSchemaDefaultUpgrade(t *testing.T) {
	ctx := context.Background()
	td, err := identity.ParseTrustDomain("cluster.local")
	if err != nil {
		t.Fatalf("ParseTrustDomain: %v", err)
	}

	t.Run("objects_create_materializes_defaults", func(t *testing.T) {
		root := memstore.New()
		reg := tenant.NewRegistry(root)
		if err := reg.Register(ctx, "alpha"); err != nil {
			t.Fatalf("register alpha: %v", err)
		}
		tv, err := reg.View(ctx, "alpha")
		if err != nil {
			t.Fatalf("reg.View: %v", err)
		}
		schemas := migrationScanSchemas(t)
		objs := resource.NewObjects(tv, resource.Config{
			Tenant:      "alpha",
			TrustDomain: td,
			Schemas:     schemas,
		})
		cand := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "w-created"
}
spec {
  replicas = 1
  template {
    containers "app" {
      order = 10
      image = "img:1"
      mounts "data" { source = "/src", destination = "/dst" }
    }
    devices "gpu" {
      class = "gpu"
      container = "app"
      slice { memory = 2Gi, compute = 0.5 }
    }
  }
}
`)
		if _, err := objs.Create(ctx, identity.Principal{}, cand); err != nil {
			t.Fatalf("objs.Create: %v", err)
		}
		got, err := resource.ScanStoredSpecs(ctx, &readOnlyStore{Store: root, t: t}, schemas)
		if err != nil {
			t.Fatalf("ScanStoredSpecs: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("ScanStoredSpecs after Objects.Create = %+v, want none", got)
		}
	})

	t.Run("schema_upgrade_adding_default_and_variant_default", func(t *testing.T) {
		schemaV1, err := resource.CompileKindSchema("item-v1.schema.lkal", []byte(`@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "kind"
    field "kind" {
      type = .enum
      required = true
      values = [.a, .b]
    }
    variant "a" {
      field "mode" { type = .string }
    }
    variant "b" {
      field "flag" { type = .bool }
    }
  }
}
`))
		if err != nil {
			t.Fatalf("compile v1: %v", err)
		}
		schemaV2, err := resource.CompileKindSchema("item-v2.schema.lkal", []byte(`@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "kind"
    field "kind" {
      type = .enum
      required = true
      values = [.a, .b]
    }
    variant "a" {
      field "mode" {
        type = .string
        default = "fast"
      }
    }
    variant "b" {
      field "flag" { type = .bool }
    }
  }
}
`))
		if err != nil {
			t.Fatalf("compile v2: %v", err)
		}

		root := memstore.New()
		if err := tenant.NewRegistry(root).Register(ctx, "alpha"); err != nil {
			t.Fatalf("register alpha: %v", err)
		}
		seedRawStoredObject(t, root, "alpha", "00000000-0000-4000-8000-000000000201", `@lkal "0.1"
meta { kind = "item", name = "var-a" }
spec { kind = .a }
`)
		seedRawStoredObject(t, root, "alpha", "00000000-0000-4000-8000-000000000202", `@lkal "0.1"
meta { kind = "item", name = "var-b" }
spec { kind = .b }
`)
		seedRawStoredObject(t, root, "alpha", "00000000-0000-4000-8000-000000000203", `@lkal "0.1"
meta { kind = "item", name = "no-spec" }
`)

		ro := &readOnlyStore{Store: root, t: t}
		gotV1, err := resource.ScanStoredSpecs(ctx, ro, resource.Schemas{"item": schemaV1})
		if err != nil {
			t.Fatalf("ScanStoredSpecs(v1): %v", err)
		}
		if len(gotV1) != 0 {
			t.Fatalf("v1 violations = %+v, want none", gotV1)
		}

		gotV2, err := resource.ScanStoredSpecs(ctx, ro, resource.Schemas{"item": schemaV2})
		if err != nil {
			t.Fatalf("ScanStoredSpecs(v2): %v", err)
		}
		wantV2 := []resource.ScanViolation{{
			Tenant: "alpha",
			Kind:   "item",
			Name:   "var-a",
			Code:   resource.ScanCodeUncompletedDefault,
			Path:   "spec",
		}}
		if err := checkExpectedScanViolations(gotV2, wantV2); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("empty_spec_with_child_default_is_flagged", func(t *testing.T) {
		ks, err := resource.CompileKindSchema("opt.schema.lkal", []byte(`@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    field "tier" {
      type = .string
      default = "std"
    }
  }
}
`))
		if err != nil {
			t.Fatalf("compile opt: %v", err)
		}
		root := memstore.New()
		if err := tenant.NewRegistry(root).Register(ctx, "alpha"); err != nil {
			t.Fatalf("register alpha: %v", err)
		}
		seedRawStoredObject(t, root, "alpha", "00000000-0000-4000-8000-000000000301", `@lkal "0.1"
meta { kind = "opt", name = "empty-spec" }
spec {}
`)
		seedRawStoredObject(t, root, "alpha", "00000000-0000-4000-8000-000000000302", `@lkal "0.1"
meta { kind = "opt", name = "absent-spec" }
`)
		got, err := resource.ScanStoredSpecs(ctx, &readOnlyStore{Store: root, t: t}, resource.Schemas{"opt": ks})
		if err != nil {
			t.Fatalf("ScanStoredSpecs: %v", err)
		}
		want := []resource.ScanViolation{{
			Tenant: "alpha",
			Kind:   "opt",
			Name:   "empty-spec",
			Code:   resource.ScanCodeUncompletedDefault,
			Path:   "spec",
		}}
		if err := checkExpectedScanViolations(got, want); err != nil {
			t.Fatal(err)
		}
	})
}
