package work_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func parseUnitSpecRecord(t *testing.T, src string) lkal.Record {
	t.Helper()
	f, err := lkal.Parse("unit.lkal", []byte(src))
	if err != nil {
		t.Fatalf("lkal.Parse: %v", err)
	}
	v, err := f.Get("spec")
	if err != nil {
		t.Fatalf("get spec: %v", err)
	}
	rec, ok := v.(lkal.Record)
	if !ok {
		t.Fatalf("spec is %T, want lkal.Record", v)
	}
	return rec
}

func testDeviceCatalog(t *testing.T) map[string]node.DeviceCatalogEntry {
	t.Helper()
	const nodeCfg = `@lkal "0.1"
containerd {}
cni {
  ranges "r0" {
    subnet = "10.88.0.0/24"
  }
}
unit {
  id = "u0"
  containers "app" {
    order = 10
    image = "registry.local/app:v1"
  }
}
deviceCatalog {
  gpu-0 {
    class = "gpu-h100"
    cdiName = "nvidia.com/gpu=0"
  }
  gpu-1 {
    class = "gpu-h100"
    cdiName = "nvidia.com/gpu=1"
  }
  gpu-2 {
    class = "gpu-h100"
    cdiName = "nvidia.com/gpu=0:1"
  }
  nic-0 {
    class = "rdma-nic"
    cdiName = "vendor.io/pci=0000:01:00.0"
  }
  nic-1 {
    class = "rdma-nic"
    cdiName = "vendor.io/pci=0000:02:00.0"
  }
  acc-0 {
    class = "fpga"
    cdiName = "a/b=0"
  }
}
`
	cfg, err := node.DecodeConfig("catalog.lkal", []byte(nodeCfg))
	if err != nil {
		t.Fatalf("node.DecodeConfig: %v", err)
	}
	return cfg.DeviceCatalog
}

func TestToNodeUnitWithDevicesSuccess(t *testing.T) {
	catalog := testDeviceCatalog(t)
	const src = `@lkal "0.1"
spec {
  containers {
    sidecar {
      order = 30
      image = "registry.local/sidecar:v1"
    }
    trainer {
      order = 10
      image = "registry.local/train:v1"
    }
    monitor {
      order = 20
      image = "registry.local/mon:v1"
    }
  }
  devices {
    shared-gpu {
      class = "gpu-h100"
      count = 1
      profile = "3g.40gb"
      timeSliced {
        maxClients = 4
        containers = ["trainer", "monitor"]
      }
    }
    excl-nic {
      class = "rdma-nic"
      count = 2
      container = "trainer"
    }
    frac-gpu {
      class = "gpu-h100"
      fractional {
        share = 0.5
        containers = ["monitor"]
      }
    }
    tiny-acc {
      class = "fpga"
      container = "monitor"
    }
  }
  deviceTopology {
    gpu-nic {
      requests = ["shared-gpu", "excl-nic"]
      relation = .same
      level = .pcie-root
    }
  }
  placement {
    node = "node-01"
    epoch = 3
    devices {
      shared-gpu {
        forNode = "node-01"
        forRequest {
          class = "gpu-h100"
          count = 1
          profile = "3g.40gb"
          timeSliced {
            maxClients = 4
            containers = ["trainer", "monitor"]
          }
        }
        ids = ["gpu-0"]
      }
      excl-nic {
        forNode = "node-01"
        forRequest {
          class = "rdma-nic"
          count = 2
          container = "trainer"
        }
        ids = ["nic-1", "nic-0"]
      }
      frac-gpu {
        forNode = "node-01"
        forRequest {
          class = "gpu-h100"
          fractional {
            share = 0.5
            containers = ["monitor"]
          }
        }
        ids = ["gpu-2"]
      }
      tiny-acc {
        forNode = "node-01"
        forRequest {
          class = "fpga"
          container = "monitor"
        }
        ids = ["acc-0"]
      }
    }
    forTopology {
      gpu-nic {
        requests = ["shared-gpu", "excl-nic"]
        relation = .same
        level = .pcie-root
      }
    }
  }
}
`
	spec := parseUnitSpecRecord(t, src)
	got, err := work.ToNodeUnitWithDevices("tenant-a", "train-0", "node-01", spec, catalog)
	if err != nil {
		t.Fatalf("ToNodeUnitWithDevices: %v", err)
	}
	if got.ID != "train-0" || got.Tenant != "tenant-a" || len(got.Containers) != 3 {
		t.Fatalf("unexpected header: %+v", got)
	}
	if got.Containers[0].Name != "trainer" || got.Containers[1].Name != "monitor" || got.Containers[2].Name != "sidecar" {
		t.Fatalf("unexpected container order: %+v", got.Containers)
	}
	wantTrainer := []string{"vendor.io/pci=0000:02:00.0", "vendor.io/pci=0000:01:00.0", "nvidia.com/gpu=0"}
	if !slices.Equal(got.Containers[0].CDIDevices, wantTrainer) {
		t.Fatalf("trainer CDIDevices = %v, want %v", got.Containers[0].CDIDevices, wantTrainer)
	}
	wantMonitor := []string{"nvidia.com/gpu=0:1", "nvidia.com/gpu=0", "a/b=0"}
	if !slices.Equal(got.Containers[1].CDIDevices, wantMonitor) {
		t.Fatalf("monitor CDIDevices = %v, want %v", got.Containers[1].CDIDevices, wantMonitor)
	}
	if got.Containers[2].CDIDevices != nil {
		t.Fatalf("unreferenced sidecar CDIDevices = %v, want nil", got.Containers[2].CDIDevices)
	}
}

func TestToNodeUnitWithDevicesDeterministicOrder(t *testing.T) {
	catalog := testDeviceCatalog(t)
	const docA = `@lkal "0.1"
spec {
  containers {
    b { order = 20, image = "img:2" }
    a { order = 10, image = "img:1" }
  }
  devices {
    z-req { class = "rdma-nic", count = 2, container = "a" }
    a-req { class = "gpu-h100", count = 2, timeSliced { maxClients = 2, containers = ["a", "b"] } }
    m-req { class = "fpga", container = "a" }
  }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      m-req { forNode = "node-a", forRequest { class = "fpga", container = "a" }, ids = ["acc-0"] }
      z-req { forNode = "node-a", forRequest { class = "rdma-nic", count = 2, container = "a" }, ids = ["nic-1", "nic-0"] }
      a-req { forNode = "node-a", forRequest { class = "gpu-h100", count = 2, timeSliced { maxClients = 2, containers = ["a", "b"] } }, ids = ["gpu-2", "gpu-0"] }
    }
  }
}
`
	const docB = `@lkal "0.1"
spec {
  containers {
    a { order = 10, image = "img:1" }
    b { order = 20, image = "img:2" }
  }
  devices {
    a-req { class = "gpu-h100", count = 2, timeSliced { maxClients = 2, containers = ["b", "a"] } }
    m-req { class = "fpga", container = "a" }
    z-req { class = "rdma-nic", count = 2, container = "a" }
  }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      a-req { forNode = "node-a", forRequest { class = "gpu-h100", count = 2, timeSliced { maxClients = 2, containers = ["b", "a"] } }, ids = ["gpu-2", "gpu-0"] }
      z-req { forNode = "node-a", forRequest { class = "rdma-nic", count = 2, container = "a" }, ids = ["nic-1", "nic-0"] }
      m-req { forNode = "node-a", forRequest { class = "fpga", container = "a" }, ids = ["acc-0"] }
    }
  }
}
`
	gotA, err := work.ToNodeUnitWithDevices("tenant-a", "u-0", "node-a", parseUnitSpecRecord(t, docA), catalog)
	if err != nil {
		t.Fatalf("docA: %v", err)
	}
	gotB, err := work.ToNodeUnitWithDevices("tenant-a", "u-0", "node-a", parseUnitSpecRecord(t, docB), catalog)
	if err != nil {
		t.Fatalf("docB: %v", err)
	}
	if !reflect.DeepEqual(gotA, gotB) {
		t.Fatalf("order depended on declaration order:\nA=%+v\nB=%+v", gotA, gotB)
	}
	wantA := []string{
		"nvidia.com/gpu=0:1",
		"nvidia.com/gpu=0",
		"a/b=0",
		"vendor.io/pci=0000:02:00.0",
		"vendor.io/pci=0000:01:00.0",
	}
	if !slices.Equal(gotA.Containers[0].CDIDevices, wantA) {
		t.Fatalf("container a CDIDevices = %v, want %v", gotA.Containers[0].CDIDevices, wantA)
	}
	wantB := []string{"nvidia.com/gpu=0:1", "nvidia.com/gpu=0"}
	if !slices.Equal(gotA.Containers[1].CDIDevices, wantB) {
		t.Fatalf("container b CDIDevices = %v, want %v", gotA.Containers[1].CDIDevices, wantB)
	}
}

func TestToNodeUnitWithDevicesNoDevicesAndLegacyWrapper(t *testing.T) {
	const noDevPlaced = `@lkal "0.1"
spec {
  containers {
    app { order = 10, image = "img:1" }
  }
  placement {
    node = "node-a"
    epoch = 1
  }
}
`
	u1, err := work.ToNodeUnit("tenant-a", "u-0", parseUnitSpecRecord(t, noDevPlaced))
	if err != nil {
		t.Fatalf("ToNodeUnit(no devices): %v", err)
	}
	if u1.Containers[0].CDIDevices != nil {
		t.Fatalf("expected nil CDIDevices, got %v", u1.Containers[0].CDIDevices)
	}

	const withDevPlaced = `@lkal "0.1"
spec {
  containers {
    app { order = 10, image = "img:1" }
  }
  devices {
    gpu { class = "gpu-h100", container = "app" }
  }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
    }
  }
}
`
	if _, err := work.ToNodeUnit("tenant-a", "u-0", parseUnitSpecRecord(t, withDevPlaced)); !errors.Is(err, work.ErrDeviceAllocationNodeMismatch) {
		t.Fatalf("ToNodeUnit(placed devices) err = %v, want ErrDeviceAllocationNodeMismatch", err)
	}

	const withDevUnplaced = `@lkal "0.1"
spec {
  containers {
    app { order = 10, image = "img:1" }
  }
  devices {
    gpu { class = "gpu-h100", container = "app" }
  }
}
`
	if _, err := work.ToNodeUnit("tenant-a", "u-0", parseUnitSpecRecord(t, withDevUnplaced)); !errors.Is(err, work.ErrUnallocatedDeviceRequest) {
		t.Fatalf("ToNodeUnit(unplaced devices) err = %v, want ErrUnallocatedDeviceRequest", err)
	}

	const orphanOnly = `@lkal "0.1"
spec {
  containers {
    app { order = 10, image = "img:1" }
  }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      stale { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
    }
  }
}
`
	if _, err := work.ToNodeUnit("tenant-a", "u-0", parseUnitSpecRecord(t, orphanOnly)); !errors.Is(err, work.ErrOrphanDeviceAllocation) {
		t.Fatalf("ToNodeUnit(orphan placement.devices) err = %v, want ErrOrphanDeviceAllocation", err)
	}
}

func TestToNodeUnitWithDevicesSentinels(t *testing.T) {
	baseCatalog := testDeviceCatalog(t)

	cases := []struct {
		name     string
		nodeName string
		doc      string
		catalog  map[string]node.DeviceCatalogEntry
		wantErr  error
	}{
		{
			name:     "invalid_device_spec_timesliced_exceeds_maxClients",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers {
    c1 { order = 10, image = "img:1" }
    c2 { order = 20, image = "img:2" }
    c3 { order = 30, image = "img:3" }
  }
  devices {
    shared {
      class = "gpu-h100"
      timeSliced {
        maxClients = 2
        containers = ["c1", "c2", "c3"]
      }
    }
  }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      shared {
        forNode = "node-a"
        forRequest {
          class = "gpu-h100"
          timeSliced {
            maxClients = 2
            containers = ["c1", "c2", "c3"]
          }
        }
        ids = ["gpu-0"]
      }
    }
  }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrInvalidDeviceSpec,
		},
		{
			name:     "unallocated_missing_placement",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrUnallocatedDeviceRequest,
		},
		{
			name:     "unallocated_missing_placement_devices",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
  placement { node = "node-a", epoch = 1 }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrUnallocatedDeviceRequest,
		},
		{
			name:     "unallocated_missing_one_request",
			nodeName: "node-a",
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
    }
  }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrUnallocatedDeviceRequest,
		},
		{
			name:     "orphan_allocation_without_spec_devices",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      stale { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
    }
  }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrOrphanDeviceAllocation,
		},
		{
			name:     "orphan_extra_allocation_key",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
      ghost { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-1"] }
    }
  }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrOrphanDeviceAllocation,
		},
		{
			name:     "node_mismatch_empty_nodeName",
			nodeName: "",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
    }
  }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrDeviceAllocationNodeMismatch,
		},
		{
			name:     "node_mismatch_placement_node_differs",
			nodeName: "node-b",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
    }
  }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrDeviceAllocationNodeMismatch,
		},
		{
			name:     "node_mismatch_forNode_differs_from_placement_node",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-b", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
    }
  }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrDeviceAllocationNodeMismatch,
		},
		{
			name:     "stale_request_count_changed",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", count = 2, container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", count = 1, container = "app" }, ids = ["gpu-0"] }
    }
  }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrStaleDeviceAllocation,
		},
		{
			name:     "stale_topology_missing",
			nodeName: "node-a",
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
			catalog: baseCatalog,
			wantErr: work.ErrStaleDeviceAllocation,
		},
		{
			name:     "count_mismatch_too_few",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", count = 2, container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", count = 2, container = "app" }, ids = ["gpu-0"] }
    }
  }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrDeviceAllocationCountMismatch,
		},
		{
			name:     "count_mismatch_default_one_vs_two",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0", "gpu-1"] }
    }
  }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrDeviceAllocationCountMismatch,
		},
		{
			name:     "exclusive_conflict_two_exclusive_requests",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers {
    c1 { order = 10, image = "img:1" }
    c2 { order = 20, image = "img:2" }
  }
  devices {
    req-a { class = "gpu-h100", container = "c1" }
    req-b { class = "gpu-h100", container = "c2" }
  }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      req-a { forNode = "node-a", forRequest { class = "gpu-h100", container = "c1" }, ids = ["gpu-0"] }
      req-b { forNode = "node-a", forRequest { class = "gpu-h100", container = "c2" }, ids = ["gpu-0"] }
    }
  }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrExclusiveDeviceConflict,
		},
		{
			name:     "exclusive_conflict_shared_then_exclusive",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers {
    c1 { order = 10, image = "img:1" }
    c2 { order = 20, image = "img:2" }
  }
  devices {
    a-shared { class = "gpu-h100", timeSliced { maxClients = 2, containers = ["c1"] } }
    z-excl { class = "gpu-h100", container = "c2" }
  }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      a-shared { forNode = "node-a", forRequest { class = "gpu-h100", timeSliced { maxClients = 2, containers = ["c1"] } }, ids = ["gpu-0"] }
      z-excl { forNode = "node-a", forRequest { class = "gpu-h100", container = "c2" }, ids = ["gpu-0"] }
    }
  }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrExclusiveDeviceConflict,
		},
		{
			name:     "unknown_device_id",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-99"] }
    }
  }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrUnknownDeviceID,
		},
		{
			name:     "class_mismatch",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["nic-0"] }
    }
  }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrDeviceClassMismatch,
		},
		{
			name:     "duplicate_resolved_device_shared_requests_same_container",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices {
    req-a { class = "gpu-h100", timeSliced { maxClients = 2, containers = ["app"] } }
    req-b { class = "gpu-h100", fractional { share = 0.5, containers = ["app"] } }
  }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      req-a { forNode = "node-a", forRequest { class = "gpu-h100", timeSliced { maxClients = 2, containers = ["app"] } }, ids = ["gpu-0"] }
      req-b { forNode = "node-a", forRequest { class = "gpu-h100", fractional { share = 0.5, containers = ["app"] } }, ids = ["gpu-0"] }
    }
  }
}`,
			catalog: baseCatalog,
			wantErr: work.ErrDuplicateResolvedDevice,
		},
		{
			name:     "invalid_catalog_entry_duplicate_cdi_name_single_container",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", count = 2, container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", count = 2, container = "app" }, ids = ["gpu-a", "gpu-b"] }
    }
  }
}`,
			catalog: map[string]node.DeviceCatalogEntry{
				"gpu-a": {Class: "gpu-h100", CDIName: "nvidia.com/gpu=0"},
				"gpu-b": {Class: "gpu-h100", CDIName: "nvidia.com/gpu=0"},
			},
			wantErr: work.ErrInvalidCatalogEntry,
		},
		{
			name:     "invalid_catalog_entry_empty_class",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
    }
  }
}`,
			catalog: map[string]node.DeviceCatalogEntry{
				"gpu-0": {Class: "", CDIName: "nvidia.com/gpu=0"},
			},
			wantErr: work.ErrInvalidCatalogEntry,
		},
		{
			name:     "invalid_catalog_entry_bad_cdi_name",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
    }
  }
}`,
			catalog: map[string]node.DeviceCatalogEntry{
				"gpu-0": {Class: "gpu-h100", CDIName: "not-a-cdi-name"},
			},
			wantErr: work.ErrInvalidCatalogEntry,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := parseUnitSpecRecord(t, tc.doc)
			_, err := work.ToNodeUnitWithDevices("tenant-a", "u-0", tc.nodeName, spec, tc.catalog)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want errors.Is(_, %v)", err, tc.wantErr)
			}
		})
	}
}

func TestToNodeUnitWithDevicesDuplicateCatalogCDIName(t *testing.T) {
	t.Run("two_exclusive_requests_distinct_containers", func(t *testing.T) {
		spec := parseUnitSpecRecord(t, `@lkal "0.1"
spec {
  containers {
    a { order = 10, image = "img:1" }
    b { order = 20, image = "img:2" }
  }
  devices {
    ra { class = "gpu", container = "a" }
    rb { class = "gpu", container = "b" }
  }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      ra { forNode = "node-a", forRequest { class = "gpu", container = "a" }, ids = ["gpu-0"] }
      rb { forNode = "node-a", forRequest { class = "gpu", container = "b" }, ids = ["gpu-1"] }
    }
  }
}`)
		cat := map[string]node.DeviceCatalogEntry{
			"gpu-0": {Class: "gpu", CDIName: "nvidia.com/gpu=0"},
			"gpu-1": {Class: "gpu", CDIName: "nvidia.com/gpu=0"},
		}
		_, err := work.ToNodeUnitWithDevices("tenant-a", "u-0", "node-a", spec, cat)
		if !errors.Is(err, work.ErrInvalidCatalogEntry) {
			t.Fatalf("err = %v, want errors.Is(_, %v)", err, work.ErrInvalidCatalogEntry)
		}
	})

	t.Run("deterministic_across_unreferenced_duplicate_entries", func(t *testing.T) {
		spec := parseUnitSpecRecord(t, `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu", container = "app" }, ids = ["gpu-0"] }
    }
  }
}`)
		cat := map[string]node.DeviceCatalogEntry{
			"gpu-0": {Class: "gpu", CDIName: "nvidia.com/gpu=0"},
			"gpu-1": {Class: "gpu", CDIName: "nvidia.com/gpu=1"},
			"gpu-2": {Class: "gpu", CDIName: "nvidia.com/gpu=1"},
			"gpu-3": {Class: "gpu", CDIName: "nvidia.com/gpu=0"},
		}
		var first string
		for i := range 32 {
			_, err := work.ToNodeUnitWithDevices("tenant-a", "u-0", "node-a", spec, cat)
			if !errors.Is(err, work.ErrInvalidCatalogEntry) {
				t.Fatalf("iter %d: err = %v, want errors.Is(_, %v)", i, err, work.ErrInvalidCatalogEntry)
			}
			if i == 0 {
				first = err.Error()
			} else if err.Error() != first {
				t.Fatalf("iter %d: non-deterministic error %q != %q", i, err.Error(), first)
			}
		}
	})
}

func TestToNodeUnitWithDevicesErrorPrecedence(t *testing.T) {
	baseCatalog := testDeviceCatalog(t)

	cases := []struct {
		name     string
		nodeName string
		doc      string
		wantErr  error
	}{
		{
			name:     "placement_node_mismatch_without_allocations",
			nodeName: "node-b",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
  }
}`,
			wantErr: work.ErrDeviceAllocationNodeMismatch,
		},
		{
			name:     "placement_node_mismatch_with_allocations_for_placement_node",
			nodeName: "node-b",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
    }
  }
}`,
			wantErr: work.ErrDeviceAllocationNodeMismatch,
		},
		{
			name:     "placement_node_mismatch_with_orphan_allocation_for_placement_node",
			nodeName: "node-b",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
      ghost { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-1"] }
    }
  }
}`,
			wantErr: work.ErrDeviceAllocationNodeMismatch,
		},
		{
			name:     "forNode_mismatch_with_placement_node_no_spec_devices",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      stale { forNode = "node-b", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
    }
  }
}`,
			wantErr: work.ErrDeviceAllocationNodeMismatch,
		},
		{
			name:     "forNode_mismatch_with_placement_node_on_orphan_allocation",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-a", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
      ghost { forNode = "node-b", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-1"] }
    }
  }
}`,
			wantErr: work.ErrDeviceAllocationNodeMismatch,
		},
		{
			name:     "forNode_mismatch_with_placement_node_on_matching_request",
			nodeName: "node-a",
			doc: `@lkal "0.1"
spec {
  containers { app { order = 10, image = "img:1" } }
  devices { gpu { class = "gpu-h100", container = "app" } }
  placement {
    node = "node-a"
    epoch = 1
    devices {
      gpu { forNode = "node-b", forRequest { class = "gpu-h100", container = "app" }, ids = ["gpu-0"] }
    }
  }
}`,
			wantErr: work.ErrDeviceAllocationNodeMismatch,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := parseUnitSpecRecord(t, tc.doc)
			_, err := work.ToNodeUnitWithDevices("tenant-a", "u-0", tc.nodeName, spec, baseCatalog)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want errors.Is(_, %v)", err, tc.wantErr)
			}
		})
	}
}

type tenantCaptureRuntime struct {
	policy *node.MountPolicy
	specs  []node.ContainerSpec
}

func (r *tenantCaptureRuntime) EnsureImage(context.Context, string) error { return nil }
func (r *tenantCaptureRuntime) CreateContainer(_ context.Context, spec node.ContainerSpec) error {
	r.specs = append(r.specs, spec)
	if _, err := node.EvaluateMounts(r.policy, spec.Tenant, spec.Mounts); err != nil {
		return err
	}
	return nil
}
func (r *tenantCaptureRuntime) StartTask(context.Context, string) (<-chan node.ExitResult, error) {
	ch := make(chan node.ExitResult, 1)
	ch <- node.ExitResult{ExitCode: 0}
	return ch, nil
}
func (r *tenantCaptureRuntime) SignalTask(context.Context, string, syscall.Signal) error { return nil }
func (r *tenantCaptureRuntime) DeleteTask(context.Context, string) error                 { return nil }
func (r *tenantCaptureRuntime) DeleteContainer(context.Context, string) error            { return nil }

type noopNetns struct{}

func (noopNetns) Create(context.Context, string) (string, error) { return "/run/netns/test", nil }
func (noopNetns) Remove(context.Context, string) error           { return nil }

type noopCNI struct{}

func (noopCNI) Count() int { return 2 }
func (noopCNI) Add(context.Context, int, string, string, []byte) ([]byte, error) {
	return []byte(`{}`), nil
}
func (noopCNI) Del(context.Context, int, string, string, []byte) error { return nil }

func TestToNodeUnitWithDevicesTenant(t *testing.T) {
	const validSrc = `@lkal "0.1"
spec {
  restart = .never
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        data { source = "/srv/tenant-a/data", destination = "/data", options = ["ro"] }
      }
    }
    helper {
      order = 20
      image = "img:2"
      mounts {
        cache { source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["size=1048576"] }
      }
    }
  }
}
`
	spec := parseUnitSpecRecord(t, validSrc)

	// Empty or invalid tenant is rejected fail-closed.
	for _, badTenant := range []string{"", "BAD_TENANT", "tenant/a"} {
		if _, err := work.ToNodeUnitWithDevices(badTenant, "u-0", "node-a", spec, nil); err == nil {
			t.Fatalf("ToNodeUnitWithDevices(%q) succeeded, want error", badTenant)
		}
	}

	// Valid call sets UnitSpec.Tenant and forwards it to node.ContainerSpec.Tenant via Runner.
	unitSpec, err := work.ToNodeUnitWithDevices("tenant-a", "u-0", "node-a", spec, nil)
	if err != nil {
		t.Fatalf("ToNodeUnitWithDevices: %v", err)
	}
	if unitSpec.Tenant != "tenant-a" {
		t.Fatalf("UnitSpec.Tenant = %q, want tenant-a", unitSpec.Tenant)
	}

	policy := &node.MountPolicy{
		AllowedHostPaths: map[string]node.AllowedHostPath{
			"a-data": {PathPrefix: "/srv/tenant-a", Tenant: "tenant-a", ReadOnly: true},
		},
		AllowTmpfs: true,
	}
	rt := &tenantCaptureRuntime{policy: policy}
	runner, err := node.NewRunner(node.RunnerConfig{
		Unit:    unitSpec,
		Runtime: rt,
		Netns:   noopNetns{},
		CNI:     noopCNI{},
		Clock:   sim.NewFakeClock(time.Unix(0, 0)),
	})
	if err != nil {
		t.Fatalf("node.NewRunner: %v", err)
	}
	if _, err := runner.Run(context.Background()); err != nil {
		t.Fatalf("runner.Run(tenant-a): %v", err)
	}
	if len(rt.specs) != 2 {
		t.Fatalf("captured ContainerSpecs = %d, want 2", len(rt.specs))
	}
	for i, cs := range rt.specs {
		if cs.Tenant != "tenant-a" {
			t.Fatalf("ContainerSpec[%d].Tenant = %q, want tenant-a", i, cs.Tenant)
		}
	}

	// Different tenant using tenant-a's host path is rejected by node.EvaluateMounts via ContainerSpec.Tenant.
	unitB, err := work.ToNodeUnitWithDevices("tenant-b", "u-0", "node-a", spec, nil)
	if err != nil {
		t.Fatalf("ToNodeUnitWithDevices(tenant-b): %v", err)
	}
	if unitB.Tenant != "tenant-b" {
		t.Fatalf("UnitSpec.Tenant = %q, want tenant-b", unitB.Tenant)
	}
	rtB := &tenantCaptureRuntime{policy: policy}
	runnerB, err := node.NewRunner(node.RunnerConfig{
		Unit:    unitB,
		Runtime: rtB,
		Netns:   noopNetns{},
		CNI:     noopCNI{},
		Clock:   sim.NewFakeClock(time.Unix(0, 0)),
	})
	if err != nil {
		t.Fatalf("node.NewRunner(tenant-b): %v", err)
	}
	if _, err := runnerB.Run(context.Background()); !errors.Is(err, node.ErrMountPolicyDenied) {
		t.Fatalf("runner.Run(tenant-b) err = %v, want ErrMountPolicyDenied", err)
	}
	if len(rtB.specs) != 1 || rtB.specs[0].Tenant != "tenant-b" {
		t.Fatalf("tenant-b captured specs = %+v, want single spec with Tenant=tenant-b", rtB.specs)
	}

	// Forbidden mount in ToNodeUnitWithDevices is rejected with ErrInvalidMountSpec.
	const badMountSrc = `@lkal "0.1"
spec {
  containers {
    app {
      order = 10
      image = "img:1"
      mounts {
        bad { source = "/etc/passwd", destination = "/cfg" }
      }
    }
  }
}
`
	if _, err := work.ToNodeUnitWithDevices("tenant-a", "u-0", "node-a", parseUnitSpecRecord(t, badMountSrc), nil); !errors.Is(err, work.ErrInvalidMountSpec) {
		t.Fatalf("ToNodeUnitWithDevices(forbidden mount) err = %v, want ErrInvalidMountSpec", err)
	}
}
