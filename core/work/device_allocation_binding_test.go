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
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func TestDeviceAllocationState(t *testing.T) {
	gpuReq := parseLKALRecord(t, "@lkal \"0.1\"\nclass = \"gpu-h100\"\ncount = 1\ncontainer = \"app\"\n")
	gpuReqReordered := parseLKALRecord(t, "@lkal \"0.1\"\ncontainer = \"app\"\ncount = 1\nclass = \"gpu-h100\"\n")
	gpuReqStaleCount := parseLKALRecord(t, "@lkal \"0.1\"\nclass = \"gpu-h100\"\ncount = 2\ncontainer = \"app\"\n")
	nicReq := parseLKALRecord(t, "@lkal \"0.1\"\nclass = \"rdma-nic\"\ncount = 1\ncontainer = \"app\"\n")
	topo := parseLKALRecord(t, "@lkal \"0.1\"\npair { requests = [\"gpu\", \"nic\"], relation = .same, level = .numa }\n")
	topoReordered := parseLKALRecord(t, "@lkal \"0.1\"\npair { level = .numa, relation = .same, requests = [\"gpu\", \"nic\"] }\n")
	topoDiff := parseLKALRecord(t, "@lkal \"0.1\"\npair { requests = [\"gpu\", \"nic\"], relation = .distinct, level = .numa }\n")

	devsOne := lkal.Record{Fields: []lkal.Field{{Key: "gpu", Value: gpuReq}}}
	devsTwo := lkal.Record{Fields: []lkal.Field{
		{Key: "gpu", Value: gpuReq},
		{Key: "nic", Value: nicReq},
	}}

	cases := []struct {
		name        string
		spec        work.UnitSpec
		wantCurrent bool
		wantOrphans []string
	}{
		{
			name:        "no_placement",
			spec:        work.UnitSpec{Devices: devsOne},
			wantCurrent: false,
			wantOrphans: nil,
		},
		{
			name: "no_devices_plain_placement",
			spec: work.UnitSpec{
				Placement: &work.Placement{Node: "node-a", Epoch: 1},
			},
			wantCurrent: true,
			wantOrphans: nil,
		},
		{
			name: "no_devices_with_orphans_sorted",
			spec: work.UnitSpec{
				Placement: &work.Placement{
					Node:  "node-a",
					Epoch: 1,
					Devices: map[string]work.DeviceAllocation{
						"z-old": {ForNode: "node-a", ForRequest: gpuReq, IDs: []string{"gpu-1"}},
						"a-old": {ForNode: "node-a", ForRequest: gpuReq, IDs: []string{"gpu-0"}},
					},
				},
			},
			wantCurrent: true,
			wantOrphans: []string{"a-old", "z-old"},
		},
		{
			name: "complete_and_current_key_order_insensitive",
			spec: work.UnitSpec{
				Devices:        devsTwo,
				DeviceTopology: topo,
				Placement: &work.Placement{
					Node:  "node-a",
					Epoch: 1,
					Devices: map[string]work.DeviceAllocation{
						"gpu": {ForNode: "node-a", ForRequest: gpuReqReordered, IDs: []string{"gpu-0"}},
						"nic": {ForNode: "node-a", ForRequest: nicReq, IDs: []string{"nic-0"}},
					},
					ForTopology: topoReordered,
				},
			},
			wantCurrent: true,
			wantOrphans: nil,
		},
		{
			name: "current_with_orphan_allocation",
			spec: work.UnitSpec{
				Devices: devsOne,
				Placement: &work.Placement{
					Node:  "node-a",
					Epoch: 1,
					Devices: map[string]work.DeviceAllocation{
						"gpu":   {ForNode: "node-a", ForRequest: gpuReq, IDs: []string{"gpu-0"}},
						"z-orp": {ForNode: "node-a", ForRequest: nicReq, IDs: []string{"nic-0"}},
						"a-orp": {ForNode: "node-a", ForRequest: nicReq, IDs: []string{"nic-1"}},
					},
				},
			},
			wantCurrent: true,
			wantOrphans: []string{"a-orp", "z-orp"},
		},
		{
			name: "missing_allocation_for_request",
			spec: work.UnitSpec{
				Devices: devsTwo,
				Placement: &work.Placement{
					Node:  "node-a",
					Epoch: 1,
					Devices: map[string]work.DeviceAllocation{
						"gpu": {ForNode: "node-a", ForRequest: gpuReq, IDs: []string{"gpu-0"}},
					},
				},
			},
			wantCurrent: false,
			wantOrphans: nil,
		},
		{
			name: "forNode_mismatch",
			spec: work.UnitSpec{
				Devices: devsOne,
				Placement: &work.Placement{
					Node:  "node-a",
					Epoch: 1,
					Devices: map[string]work.DeviceAllocation{
						"gpu": {ForNode: "node-b", ForRequest: gpuReq, IDs: []string{"gpu-0"}},
					},
				},
			},
			wantCurrent: false,
			wantOrphans: nil,
		},
		{
			name: "forRequest_stale",
			spec: work.UnitSpec{
				Devices: devsOne,
				Placement: &work.Placement{
					Node:  "node-a",
					Epoch: 1,
					Devices: map[string]work.DeviceAllocation{
						"gpu": {ForNode: "node-a", ForRequest: gpuReqStaleCount, IDs: []string{"gpu-0"}},
					},
				},
			},
			wantCurrent: false,
			wantOrphans: nil,
		},
		{
			name: "forTopology_missing",
			spec: work.UnitSpec{
				Devices:        devsTwo,
				DeviceTopology: topo,
				Placement: &work.Placement{
					Node:  "node-a",
					Epoch: 1,
					Devices: map[string]work.DeviceAllocation{
						"gpu": {ForNode: "node-a", ForRequest: gpuReq, IDs: []string{"gpu-0"}},
						"nic": {ForNode: "node-a", ForRequest: nicReq, IDs: []string{"nic-0"}},
					},
				},
			},
			wantCurrent: false,
			wantOrphans: nil,
		},
		{
			name: "forTopology_different",
			spec: work.UnitSpec{
				Devices:        devsTwo,
				DeviceTopology: topo,
				Placement: &work.Placement{
					Node:  "node-a",
					Epoch: 1,
					Devices: map[string]work.DeviceAllocation{
						"gpu": {ForNode: "node-a", ForRequest: gpuReq, IDs: []string{"gpu-0"}},
						"nic": {ForNode: "node-a", ForRequest: nicReq, IDs: []string{"nic-0"}},
					},
					ForTopology: topoDiff,
				},
			},
			wantCurrent: false,
			wantOrphans: nil,
		},
		{
			name: "forTopology_present_when_unit_has_none",
			spec: work.UnitSpec{
				Devices: devsOne,
				Placement: &work.Placement{
					Node:  "node-a",
					Epoch: 1,
					Devices: map[string]work.DeviceAllocation{
						"gpu": {ForNode: "node-a", ForRequest: gpuReq, IDs: []string{"gpu-0"}},
					},
					ForTopology: topo,
				},
			},
			wantCurrent: false,
			wantOrphans: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotCurrent, gotOrphans := work.DeviceAllocationState(tc.spec)
			if gotCurrent != tc.wantCurrent || !slices.Equal(gotOrphans, tc.wantOrphans) {
				t.Fatalf("DeviceAllocationState() = (%v, %v), want (%v, %v)", gotCurrent, gotOrphans, tc.wantCurrent, tc.wantOrphans)
			}
		})
	}
}

func TestToNodeUnitWithDevicesStaleAllocation(t *testing.T) {
	catalog := testDeviceCatalog(t)
	cases := []struct {
		name string
		doc  string
	}{
		{
			name: "stale_request_count_changed",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", count = 2, container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", count = 1, container = "app" }, ids = ["gpu-0", "gpu-1"] }
    }
  }
}`,
		},
		{
			name: "stale_request_class_changed",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "rdma-nic", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["nic-0"] }
    }
  }
}`,
		},
		{
			name: "stale_request_attr_changed",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices {
    gpu {
      class = "gpu-h100"
      attributes {
        memory { type = .bytes, min = 80Gi }
      }
      container = "app"
    }
  }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu {
        forNode = "node-a"
        forRequest {
          class = "gpu-h100"
          attributes {
            memory { type = .bytes, min = 40Gi }
          }
          container = "app"
        }
        ids = ["gpu-0"]
      }
    }
  }
}`,
		},
		{
			name: "stale_topology_missing",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices {
    gpu { class = "gpu-h100", container = "app" }
    nic { class = "rdma-nic", container = "app" }
  }
  deviceTopology {
    pair { requests = ["gpu", "nic"], relation = .same, level = .numa }
  }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
      nic { forNode = "node-a", forRequest { class = "rdma-nic", container = "app" }, ids = ["nic-0"] }
    }
  }
}`,
		},
		{
			name: "stale_topology_different",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices {
    gpu { class = "gpu-h100", container = "app" }
    nic { class = "rdma-nic", container = "app" }
  }
  deviceTopology {
    pair { requests = ["gpu", "nic"], relation = .same, level = .pcie-root }
  }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
      nic { forNode = "node-a", forRequest { class = "rdma-nic", container = "app" }, ids = ["nic-0"] }
    }
    forTopology {
      pair { requests = ["gpu", "nic"], relation = .same, level = .numa }
    }
  }
}`,
		},
		{
			name: "stale_topology_present_when_unit_has_none",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices {
    gpu { class = "gpu-h100", container = "app" }
    nic { class = "rdma-nic", container = "app" }
  }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
      nic { forNode = "node-a", forRequest { class = "rdma-nic", container = "app" }, ids = ["nic-0"] }
    }
    forTopology {
      pair { requests = ["gpu", "nic"], relation = .same, level = .numa }
    }
  }
}`,
		},
		{
			name: "stale_topology_present_without_spec_devices",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  placement {
    node = "node-a"
    epoch = 1
    forTopology {
      pair { requests = ["gpu", "nic"], relation = .same, level = .numa }
    }
  }
}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := parseUnitSpecRecord(t, tc.doc)
			_, err := work.ToNodeUnitWithDevices("tenant-a", "u-0", "node-a", spec, catalog)
			if !errors.Is(err, work.ErrStaleDeviceAllocation) {
				t.Fatalf("err = %v, want errors.Is(_, %v)", err, work.ErrStaleDeviceAllocation)
			}
		})
	}
}

func TestToNodeUnitWithDevicesKeyOrderInsensitive(t *testing.T) {
	catalog := testDeviceCatalog(t)
	spec := parseUnitSpecRecord(t, `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices {
    gpu {
      class = "gpu-h100"
      attributes {
        memory { type = .bytes, min = 80Gi, max = 160Gi }
        ecc { type = .bool, equals = true }
      }
      container = "app"
    }
    nic { class = "rdma-nic", container = "app" }
  }
  deviceTopology {
    pair { requests = ["gpu", "nic"], relation = .same, level = .numa }
  }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu {
        forNode = "node-a"
        forRequest {
          container = "app"
          count = 1
          attributes {
            ecc { equals = true, type = .bool }
            memory { max = 160Gi, min = 80Gi, type = .bytes }
          }
          class = "gpu-h100"
        }
        ids = ["gpu-0"]
      }
      nic {
        forNode = "node-a"
        forRequest { container = "app", class = "rdma-nic" }
        ids = ["nic-0"]
      }
    }
    forTopology {
      pair { level = .numa, relation = .same, requests = ["gpu", "nic"] }
    }
  }
}`)
	got, err := work.ToNodeUnitWithDevices("tenant-a", "u-0", "node-a", spec, catalog)
	if err != nil {
		t.Fatalf("ToNodeUnitWithDevices: %v", err)
	}
	want := []string{"nvidia.com/gpu=0", "vendor.io/pci=0000:01:00.0"}
	if !slices.Equal(got.Containers[0].CDIDevices, want) {
		t.Fatalf("CDIDevices = %v, want %v", got.Containers[0].CDIDevices, want)
	}
}

func TestToNodeUnitWithDevicesStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	root := memstore.New()
	reg := tenant.NewRegistry(root)
	if err := reg.Register(ctx, "acme"); err != nil {
		t.Fatalf("register tenant: %v", err)
	}
	view, err := reg.View(ctx, "acme")
	if err != nil {
		t.Fatalf("open tenant view: %v", err)
	}
	pWorkload := identity.Principal{Type: "Controller", ID: "workload"}
	pPlacement := identity.Principal{Type: "Controller", ID: "unit-placement"}
	objs := resource.NewObjects(view, resource.Config{
		Now:        func() time.Time { return time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC) },
		Rand:       sim.RandReader(sim.NewDetRand(96)),
		Tenant:     "acme",
		Schemas:    work.Schemas(),
		Authorizer: allowAllAuthorizer{},
		ScopeResolver: func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
			actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
			if err != nil {
				return "", ownership.Scope{}, err
			}
			switch p {
			case pWorkload:
				return ownership.ActorID(actor), work.WorkloadUnitScope(), nil
			case pPlacement:
				return ownership.ActorID(actor), work.PlacementUnitScope(), nil
			default:
				return "", ownership.Scope{}, errors.New("unknown principal")
			}
		},
	})

	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-0"}
	createDoc := parseLKALRecord(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-0" }
spec {
  containers { main { order = 10, image = "img:v1" } }
  devices {
    gpu {
      class = "gpu-h100"
      attributes {
        memory { type = .bytes, min = 80Gi }
      }
      container = "main"
    }
    nic {
      class = "rdma-nic"
      container = "main"
    }
  }
  deviceTopology {
    pair { requests = ["gpu", "nic"], relation = .same, level = .pcie-root }
  }
}
`)
	created, err := objs.Apply(ctx, pWorkload, createDoc, resource.ApplyOptions{CreateOnly: true})
	if err != nil {
		t.Fatalf("workload create: %v", err)
	}
	createdSpecRec := mustRecordField(t, created.Object, "spec")
	createdSpec, err := work.DecodeUnitSpec(createdSpecRec)
	if err != nil {
		t.Fatalf("DecodeUnitSpec(created): %v", err)
	}
	gpuReq := mustRecordField(t, createdSpec.Devices, "gpu")
	nicReq := mustRecordField(t, createdSpec.Devices, "nic")

	pRec, err := work.EncodePlacement(work.Placement{
		Node:  "node-a",
		Epoch: 1,
		Devices: map[string]work.DeviceAllocation{
			"gpu": {ForNode: "node-a", ForRequest: gpuReq, IDs: []string{"gpu-0"}},
			"nic": {ForNode: "node-a", ForRequest: nicReq, IDs: []string{"nic-0"}},
		},
		ForTopology: createdSpec.DeviceTopology,
	})
	if err != nil {
		t.Fatalf("EncodePlacement: %v", err)
	}
	applyPlacement := lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "group", Value: lkal.String(work.GroupWork)},
			{Key: "kind", Value: lkal.String(work.KindUnit)},
			{Key: "name", Value: lkal.String("u-0")},
			{Key: "revision", Value: lkal.Int(metaIntField(t, created.Object, "revision"))},
		}}},
		{Key: "spec", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "placement", Value: pRec},
		}}},
	}}
	placed, err := objs.Apply(ctx, pPlacement, applyPlacement, resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("placement apply: %v", err)
	}
	if gen := metaIntField(t, placed.Object, "generation"); gen != 2 {
		t.Fatalf("generation after placement apply = %d, want 2", gen)
	}

	gotObj, err := objs.Get(ctx, uObj)
	if err != nil {
		t.Fatalf("Get placed unit: %v", err)
	}
	storedSpecRec := mustRecordField(t, gotObj, "spec")
	storedSpec, err := work.DecodeUnitSpec(storedSpecRec)
	if err != nil {
		t.Fatalf("DecodeUnitSpec(stored): %v", err)
	}
	current, orphans := work.DeviceAllocationState(storedSpec)
	if !current || len(orphans) != 0 {
		t.Fatalf("DeviceAllocationState(stored) = (%v, %v), want (true, nil)", current, orphans)
	}
	catalog := testDeviceCatalog(t)
	nodeUnit, err := work.ToNodeUnitWithDevices("acme", "u-0", "node-a", storedSpecRec, catalog)
	if err != nil {
		t.Fatalf("ToNodeUnitWithDevices(stored): %v", err)
	}
	wantCDI := []string{"nvidia.com/gpu=0", "vendor.io/pci=0000:01:00.0"}
	if !slices.Equal(nodeUnit.Containers[0].CDIDevices, wantCDI) {
		t.Fatalf("CDIDevices = %v, want %v", nodeUnit.Containers[0].CDIDevices, wantCDI)
	}

	// Unrelated spec update bumps generation again without invalidating allocations.
	unrelatedDoc := lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "group", Value: lkal.String(work.GroupWork)},
			{Key: "kind", Value: lkal.String(work.KindUnit)},
			{Key: "name", Value: lkal.String("u-0")},
			{Key: "revision", Value: lkal.Int(metaIntField(t, gotObj, "revision"))},
		}}},
		{Key: "spec", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
				{Key: "main", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "order", Value: lkal.Int(10)},
					{Key: "image", Value: lkal.String("img:v2")},
				}}},
			}}},
		}}},
	}}
	updated, err := objs.Apply(ctx, pWorkload, unrelatedDoc, resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("unrelated workload apply: %v", err)
	}
	if gen := metaIntField(t, updated.Object, "generation"); gen != 3 {
		t.Fatalf("generation after unrelated update = %d, want 3", gen)
	}
	updatedSpecRec := mustRecordField(t, updated.Object, "spec")
	updatedSpec, err := work.DecodeUnitSpec(updatedSpecRec)
	if err != nil {
		t.Fatalf("DecodeUnitSpec(updated): %v", err)
	}
	if current, orphans := work.DeviceAllocationState(updatedSpec); !current || len(orphans) != 0 {
		t.Fatalf("DeviceAllocationState(unrelated update) = (%v, %v), want (true, nil)", current, orphans)
	}
	if _, err := work.ToNodeUnitWithDevices("acme", "u-0", "node-a", updatedSpecRec, catalog); err != nil {
		t.Fatalf("ToNodeUnitWithDevices(unrelated update): %v", err)
	}

	// Device request mutation makes the allocation stale.
	staleSpec := parseLKALRecord(t, `@lkal "0.1"
devices {
  gpu {
    class = "gpu-h100"
    count = 2
    attributes {
      memory { type = .bytes, min = 80Gi }
    }
    container = "main"
  }
}
`)
	staleDoc := lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "group", Value: lkal.String(work.GroupWork)},
			{Key: "kind", Value: lkal.String(work.KindUnit)},
			{Key: "name", Value: lkal.String("u-0")},
			{Key: "revision", Value: lkal.Int(metaIntField(t, updated.Object, "revision"))},
		}}},
		{Key: "spec", Value: staleSpec},
	}}
	staled, err := objs.Apply(ctx, pWorkload, staleDoc, resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("device mutation apply: %v", err)
	}
	staledSpecRec := mustRecordField(t, staled.Object, "spec")
	staledSpec, err := work.DecodeUnitSpec(staledSpecRec)
	if err != nil {
		t.Fatalf("DecodeUnitSpec(staled): %v", err)
	}
	if current, _ := work.DeviceAllocationState(staledSpec); current {
		t.Fatal("DeviceAllocationState(staled) = true, want false")
	}
	if _, err := work.ToNodeUnitWithDevices("acme", "u-0", "node-a", staledSpecRec, catalog); !errors.Is(err, work.ErrStaleDeviceAllocation) {
		t.Fatalf("ToNodeUnitWithDevices(staled) err = %v, want ErrStaleDeviceAllocation", err)
	}
}

func mustRecordField(t *testing.T, rec lkal.Record, key string) lkal.Record {
	t.Helper()
	for _, f := range rec.Fields {
		if f.Key == key {
			r, ok := f.Value.(lkal.Record)
			if !ok {
				t.Fatalf("field %q is %T, want lkal.Record", key, f.Value)
			}
			return r
		}
	}
	t.Fatalf("missing record field %q", key)
	return lkal.Record{}
}

func metaIntField(t *testing.T, doc lkal.Record, key string) int64 {
	t.Helper()
	meta := mustRecordField(t, doc, "meta")
	for _, f := range meta.Fields {
		if f.Key == key {
			v, ok := f.Value.(lkal.Int)
			if !ok {
				t.Fatalf("meta.%s is %T, want lkal.Int", key, f.Value)
			}
			return int64(v)
		}
	}
	t.Fatalf("missing meta.%s", key)
	return 0
}
