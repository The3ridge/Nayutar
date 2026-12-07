package work

import (
	"slices"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/LKAL/schema"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/resource"
)

const okUnitDoc = `@lkal "0.1"

spec {
  containers {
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
      attributes {
        memory {
          type = .bytes
          min = 80Gi
          maxExclusive = 160Gi
        }
        hbmBw {
          type = .bandwidth
          minExclusive = 400Gbps
          max = 10Tbps
        }
        cudaMajor {
          type = .int
          min = 9
          max = 12
        }
        smCount {
          type = .int
          in = [114, 132]
        }
        clockGhz {
          type = .decimal
          minExclusive = 1.5
          maxExclusive = 2.5
        }
        model {
          type = .string
          equals = "h100-sxm"
        }
        family {
          type = .string
          in = ["hopper", "blackwell"]
        }
        ecc {
          type = .bool
          equals = true
        }
      }
      profile = "3g.40gb"
      timeSliced {
        maxClients = 2
        containers = ["trainer", "monitor"]
      }
    }
    slice-gpu {
      class = "gpu-h100"
      slice {
        memory = 20Gi
        compute = 1.0
      }
      container = "trainer"
    }
    frac-gpu {
      class = "gpu-h100"
      fractional {
        share = 0.5
        containers = ["trainer", "monitor"]
      }
    }
    excl-nic {
      class = "rdma-nic"
      count = 2
      container = "trainer"
    }
  }
  deviceTopology {
    gpu-nic-pcie {
      requests = ["shared-gpu", "excl-nic"]
      relation = .same
      level = .pcie-root
    }
    gpu-numa-sep {
      requests = ["slice-gpu", "frac-gpu"]
      relation = .distinct
      level = .numa
    }
  }
  placement {
    node = "node-01"
    epoch = 1
    devices {
      shared-gpu {
        forNode = "node-01"
        forRequest {
          class = "gpu-h100"
          count = 1
          attributes {
            memory {
              type = .bytes
              min = 80Gi
              maxExclusive = 160Gi
            }
            hbmBw {
              type = .bandwidth
              minExclusive = 400Gbps
              max = 10Tbps
            }
            cudaMajor {
              type = .int
              min = 9
              max = 12
            }
            smCount {
              type = .int
              in = [114, 132]
            }
            clockGhz {
              type = .decimal
              minExclusive = 1.5
              maxExclusive = 2.5
            }
            model {
              type = .string
              equals = "h100-sxm"
            }
            family {
              type = .string
              in = ["hopper", "blackwell"]
            }
            ecc {
              type = .bool
              equals = true
            }
          }
          profile = "3g.40gb"
          timeSliced {
            maxClients = 2
            containers = ["trainer", "monitor"]
          }
        }
        ids = ["gpu-0"]
      }
      slice-gpu {
        forNode = "node-01"
        forRequest {
          class = "gpu-h100"
          slice {
            memory = 20Gi
            compute = 1.0
          }
          container = "trainer"
        }
        ids = ["gpu-1"]
      }
      frac-gpu {
        forNode = "node-01"
        forRequest {
          class = "gpu-h100"
          fractional {
            share = 0.5
            containers = ["trainer", "monitor"]
          }
        }
        ids = ["gpu-2"]
      }
      excl-nic {
        forNode = "node-01"
        forRequest {
          class = "rdma-nic"
          count = 2
          container = "trainer"
        }
        ids = ["nic-0", "nic-1"]
      }
    }
    forTopology {
      gpu-nic-pcie {
        requests = ["shared-gpu", "excl-nic"]
        relation = .same
        level = .pcie-root
      }
      gpu-numa-sep {
        requests = ["slice-gpu", "frac-gpu"]
        relation = .distinct
        level = .numa
      }
    }
  }
}
`

const badUnboundRequestDoc = `@lkal "0.1"

spec {
  containers {
    trainer {
      order = 10
      image = "registry.local/train:v1"
    }
  }
  devices {
    gpu-a {
      class = "gpu-h100"
    }
  }
}
`

const badTwoSharingDoc = `@lkal "0.1"

spec {
  containers {
    trainer {
      order = 10
      image = "registry.local/train:v1"
    }
  }
  devices {
    gpu-a {
      class = "gpu-h100"
      container = "trainer"
      timeSliced {
        maxClients = 2
        containers = ["trainer"]
      }
    }
  }
}
`

const badTwoPartitionDoc = `@lkal "0.1"

spec {
  containers {
    trainer {
      order = 10
      image = "registry.local/train:v1"
    }
  }
  devices {
    gpu-a {
      class = "gpu-h100"
      profile = "3g.40gb"
      slice {
        compute = 0.5
      }
      container = "trainer"
    }
  }
}
`

const badSliceFractionalDoc = `@lkal "0.1"

spec {
  containers {
    trainer {
      order = 10
      image = "registry.local/train:v1"
    }
  }
  devices {
    gpu-a {
      class = "gpu-h100"
      slice {
        compute = 0.5
      }
      fractional {
        share = 0.5
        containers = ["trainer"]
      }
    }
  }
}
`

const badKeyrefContainerDoc = `@lkal "0.1"

spec {
  containers {
    trainer {
      order = 10
      image = "registry.local/train:v1"
    }
  }
  devices {
    gpu-a {
      class = "gpu-h100"
      container = "ghost"
    }
  }
}
`

const badKeyrefSharedContainersDoc = `@lkal "0.1"

spec {
  containers {
    trainer {
      order = 10
      image = "registry.local/train:v1"
    }
  }
  devices {
    gpu-a {
      class = "gpu-h100"
      timeSliced {
        maxClients = 2
        containers = ["trainer", "ghost"]
      }
    }
  }
}
`

const badKeyrefFractionalContainersDoc = `@lkal "0.1"

spec {
  containers {
    trainer {
      order = 10
      image = "registry.local/train:v1"
    }
  }
  devices {
    gpu-a {
      class = "gpu-h100"
      fractional {
        share = 0.5
        containers = ["trainer", "ghost"]
      }
    }
  }
}
`

const badKeyrefTopologyDoc = `@lkal "0.1"

spec {
  containers {
    trainer {
      order = 10
      image = "registry.local/train:v1"
    }
  }
  devices {
    gpu-a {
      class = "gpu-h100"
      container = "trainer"
    }
  }
  deviceTopology {
    link {
      requests = ["gpu-a", "ghost-nic"]
      relation = .same
      level = .pcie-root
    }
  }
}
`

const badCDILeakAllocDoc = `@lkal "0.1"

spec {
  containers {
    trainer {
      order = 10
      image = "registry.local/train:v1"
    }
  }
  devices {
    gpu-a {
      class = "gpu-h100"
      container = "trainer"
    }
  }
  placement {
    node = "node-01"
    epoch = 1
    devices {
      gpu-a {
        forNode = "node-01"
        forRequest {
          class = "gpu-h100"
          container = "trainer"
        }
        ids = ["nvidia.com/gpu=0"]
      }
    }
  }
}
`

const badComputeIntLiteralDoc = `@lkal "0.1"

spec {
  containers {
    trainer {
      order = 10
      image = "registry.local/train:v1"
    }
  }
  devices {
    gpu-a {
      class = "gpu-h100"
      slice {
        compute = 0
      }
      container = "trainer"
    }
  }
}
`

const badComputeZeroDecimalDoc = `@lkal "0.1"

spec {
  containers {
    trainer {
      order = 10
      image = "registry.local/train:v1"
    }
  }
  devices {
    gpu-a {
      class = "gpu-h100"
      slice {
        compute = 0.0
      }
      container = "trainer"
    }
  }
}
`

const badAttrInvertedBoundsDoc = `@lkal "0.1"

spec {
  containers {
    trainer {
      order = 10
      image = "registry.local/train:v1"
    }
  }
  devices {
    gpu-a {
      class = "gpu-h100"
      attributes {
        memory {
          type = .bytes
          min = 80Gi
          max = 40Gi
        }
      }
      container = "trainer"
    }
  }
}
`

const badAttrIntExclDisallowedDoc = `@lkal "0.1"

spec {
  containers {
    trainer {
      order = 10
      image = "registry.local/train:v1"
    }
  }
  devices {
    gpu-a {
      class = "gpu-h100"
      attributes {
        cudaMajor {
          type = .int
          min = 9
          minExclusive = 8
        }
      }
      container = "trainer"
    }
  }
}
`

const okNodeCatalogDoc = `@lkal "0.1"

containerd {}
cni {
  ranges "r0" {
    subnet = "10.88.0.0/24"
  }
}
unit {
  id = "u1"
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
    cdiName = "nvidia.com/gpu=0:1"
  }
  acc-0 {
    class = "fpga"
    cdiName = "a/b=0"
  }
}
`

const badNodeCDIPatternDoc = `@lkal "0.1"

containerd {}
cni {
  ranges "r0" {
    subnet = "10.88.0.0/24"
  }
}
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "registry.local/app:v1"
  }
}
deviceCatalog {
  gpu-0 {
    class = "gpu-h100"
    cdiName = "not-a-cdi-name"
  }
}
`

const badNodeCDIDupDoc = `@lkal "0.1"

containerd {}
cni {
  ranges "r0" {
    subnet = "10.88.0.0/24"
  }
}
unit {
  id = "u1"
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
    cdiName = "nvidia.com/gpu=0"
  }
}
`

func stripRecordField(rec lkal.Record, key string) lkal.Record {
	fields := make([]lkal.Field, 0, len(rec.Fields))
	for _, f := range rec.Fields {
		if f.Key == key {
			continue
		}
		fields = append(fields, f)
	}
	return lkal.Record{Fields: fields}
}

func unitSpecAsTemplate(t *testing.T, unitDoc lkal.Record) lkal.Record {
	t.Helper()
	specRec, ok := recordField(unitDoc, "spec")
	if !ok {
		t.Fatal("unit doc missing spec")
	}
	return stripRecordField(specRec, "placement")
}

func wrapTemplateAsWorkload(tmpl lkal.Record) lkal.Record {
	return lkal.Record{Fields: []lkal.Field{
		{Key: "spec", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "replicas", Value: lkal.Int(1)},
			{Key: "template", Value: tmpl},
		}}},
	}}
}

func TestDeviceSchemaControlDocuments(t *testing.T) {
	unitS := UnitSchema().Schema()
	wlS := WorkloadSchema().Schema()
	tmplS := UnitTemplateSchema()
	nodeS := node.Schema()

	t.Run("ok-unit", func(t *testing.T) {
		doc := parseLKALData(t, okUnitDoc)
		if err := unitS.ValidateValue(doc); err != nil {
			t.Fatalf("UnitSchema ValidateValue(ok-unit): %v", err)
		}
		completed, err := unitS.Complete(doc)
		if err != nil {
			t.Fatalf("UnitSchema Complete(ok-unit): %v", err)
		}
		if err := unitS.ValidateValue(completed); err != nil {
			t.Fatalf("UnitSchema ValidateValue(completed ok-unit): %v", err)
		}

		tmpl := unitSpecAsTemplate(t, doc)
		if err := tmplS.ValidateValue(tmpl); err != nil {
			t.Fatalf("UnitTemplateSchema ValidateValue(ok-unit template): %v", err)
		}
		completedTmpl, err := tmplS.Complete(tmpl)
		if err != nil {
			t.Fatalf("UnitTemplateSchema Complete(ok-unit template): %v", err)
		}
		if err := tmplS.ValidateValue(completedTmpl); err != nil {
			t.Fatalf("UnitTemplateSchema ValidateValue(completed ok-unit template): %v", err)
		}

		wl := wrapTemplateAsWorkload(tmpl)
		if err := wlS.ValidateValue(wl); err != nil {
			t.Fatalf("WorkloadSchema ValidateValue(ok-unit workload): %v", err)
		}
		completedWL, err := wlS.Complete(wl)
		if err != nil {
			t.Fatalf("WorkloadSchema Complete(ok-unit workload): %v", err)
		}
		if err := wlS.ValidateValue(completedWL); err != nil {
			t.Fatalf("WorkloadSchema ValidateValue(completed ok-unit workload): %v", err)
		}
	})

	t.Run("ok-node", func(t *testing.T) {
		doc := parseLKALData(t, okNodeCatalogDoc)
		if err := nodeS.ValidateValue(doc); err != nil {
			t.Fatalf("node.Schema ValidateValue(ok-node): %v", err)
		}
		completed, err := nodeS.Complete(doc)
		if err != nil {
			t.Fatalf("node.Schema Complete(ok-node): %v", err)
		}
		if err := nodeS.ValidateValue(completed); err != nil {
			t.Fatalf("node.Schema ValidateValue(completed ok-node): %v", err)
		}
	})

	unitCases := []struct {
		name     string
		src      string
		wantCode string
		relPath  string
		unitOnly bool
	}{
		{
			name:     "bad-unbound-request",
			src:      badUnboundRequestDoc,
			wantCode: "L502",
			relPath:  "devices/gpu-a/container",
		},
		{
			name:     "bad-two-sharing",
			src:      badTwoSharingDoc,
			wantCode: "L511",
			relPath:  "devices/gpu-a/timeSliced",
		},
		{
			name:     "bad-two-partition",
			src:      badTwoPartitionDoc,
			wantCode: "L511",
			relPath:  "devices/gpu-a/slice",
		},
		{
			name:     "bad-slice-fractional",
			src:      badSliceFractionalDoc,
			wantCode: "L511",
			relPath:  "devices/gpu-a/fractional",
		},
		{
			name:     "bad-keyref-container",
			src:      badKeyrefContainerDoc,
			wantCode: "L512",
			relPath:  "devices/gpu-a/container",
		},
		{
			name:     "bad-keyref-shared-containers",
			src:      badKeyrefSharedContainersDoc,
			wantCode: "L512",
			relPath:  "devices/gpu-a/timeSliced/containers",
		},
		{
			name:     "bad-keyref-fractional-containers",
			src:      badKeyrefFractionalContainersDoc,
			wantCode: "L512",
			relPath:  "devices/gpu-a/fractional/containers",
		},
		{
			name:     "bad-keyref-topology",
			src:      badKeyrefTopologyDoc,
			wantCode: "L512",
			relPath:  "deviceTopology/link/requests",
		},
		{
			name:     "bad-cdi-leak-alloc",
			src:      badCDILeakAllocDoc,
			wantCode: "L505",
			relPath:  "placement/devices/gpu-a/ids",
			unitOnly: true,
		},
		{
			name:     "bad-compute-int-literal",
			src:      badComputeIntLiteralDoc,
			wantCode: "L501",
			relPath:  "devices/gpu-a/slice/compute",
		},
		{
			name:     "bad-compute-zero-decimal",
			src:      badComputeZeroDecimalDoc,
			wantCode: "L504",
			relPath:  "devices/gpu-a/slice/compute",
		},
		{
			name:     "bad-attr-inverted-bounds",
			src:      badAttrInvertedBoundsDoc,
			wantCode: "L504",
			relPath:  "devices/gpu-a/attributes/memory/max",
		},
		{
			name:     "bad-attr-int-excl-disallowed",
			src:      badAttrIntExclDisallowedDoc,
			wantCode: "L503",
			relPath:  "devices/gpu-a/attributes/cudaMajor/minExclusive",
		},
	}

	for _, tc := range unitCases {
		t.Run(tc.name, func(t *testing.T) {
			doc := parseLKALData(t, tc.src)
			assertLKALCode(t, unitS.ValidateValue(doc), tc.wantCode, "spec/"+tc.relPath)
			if tc.unitOnly {
				return
			}
			tmpl := unitSpecAsTemplate(t, doc)
			assertLKALCode(t, tmplS.ValidateValue(tmpl), tc.wantCode, tc.relPath)
			wl := wrapTemplateAsWorkload(tmpl)
			assertLKALCode(t, wlS.ValidateValue(wl), tc.wantCode, "spec/template/"+tc.relPath)
		})
	}

	nodeCases := []struct {
		name     string
		src      string
		wantCode string
		wantPath string
	}{
		{
			name:     "bad-node-cdi-pattern",
			src:      badNodeCDIPatternDoc,
			wantCode: "L505",
			wantPath: "deviceCatalog/gpu-0/cdiName",
		},
		{
			name:     "bad-node-cdi-dup",
			src:      badNodeCDIDupDoc,
			wantCode: "L509",
			wantPath: "deviceCatalog/gpu-1/cdiName",
		},
	}

	for _, tc := range nodeCases {
		t.Run(tc.name, func(t *testing.T) {
			doc := parseLKALData(t, tc.src)
			assertLKALCode(t, nodeS.ValidateValue(doc), tc.wantCode, tc.wantPath)
		})
	}
}

func mutateSchemaViaLKAL(t *testing.T, name string, raw []byte, mutate func(lkal.Record) lkal.Record) []byte {
	t.Helper()
	f, err := lkal.Parse(name, raw)
	if err != nil {
		t.Fatalf("lkal.Parse(%s): %v", name, err)
	}
	next := mutate(f.Data())
	jf, err := lkal.FromJSON([]byte(`{"$lkal":"0.1"}`))
	if err != nil {
		t.Fatalf("lkal.FromJSON: %v", err)
	}
	for _, fld := range next.Fields {
		if err := jf.Set(fld.Key, fld.Value); err != nil {
			t.Fatalf("jf.Set(%q): %v", fld.Key, err)
		}
	}
	return jf.Format()
}

func deleteRecordPath(t *testing.T, rec lkal.Record, path ...string) lkal.Record {
	t.Helper()
	out, deleted := deleteRecordPathRec(rec, path)
	if !deleted {
		t.Fatalf("path %v not found in schema record", path)
	}
	return out
}

func deleteRecordPathRec(rec lkal.Record, path []string) (lkal.Record, bool) {
	if len(path) == 0 {
		return rec, false
	}
	fields := make([]lkal.Field, 0, len(rec.Fields))
	deleted := false
	for _, f := range rec.Fields {
		if f.Key == path[0] {
			if len(path) == 1 {
				deleted = true
				continue
			}
			sub, ok := f.Value.(lkal.Record)
			if !ok {
				fields = append(fields, f)
				continue
			}
			nextSub, subDeleted := deleteRecordPathRec(sub, path[1:])
			deleted = deleted || subDeleted
			if len(nextSub.Fields) == 0 && subDeleted {
				continue
			}
			fields = append(fields, lkal.Field{Key: f.Key, Value: nextSub})
			continue
		}
		fields = append(fields, f)
	}
	return lkal.Record{Fields: fields}, deleted
}

func replaceRecordPath(t *testing.T, rec lkal.Record, val lkal.Value, path ...string) lkal.Record {
	t.Helper()
	out, replaced := replaceRecordPathRec(rec, val, path)
	if !replaced {
		t.Fatalf("path %v not found in schema record", path)
	}
	return out
}

func replaceRecordPathRec(rec lkal.Record, val lkal.Value, path []string) (lkal.Record, bool) {
	if len(path) == 0 {
		return rec, false
	}
	fields := make([]lkal.Field, len(rec.Fields))
	replaced := false
	for i, f := range rec.Fields {
		if f.Key == path[0] {
			if len(path) == 1 {
				fields[i] = lkal.Field{Key: f.Key, Value: val}
				replaced = true
				continue
			}
			sub, ok := f.Value.(lkal.Record)
			if !ok {
				fields[i] = f
				continue
			}
			nextSub, subReplaced := replaceRecordPathRec(sub, val, path[1:])
			replaced = replaced || subReplaced
			fields[i] = lkal.Field{Key: f.Key, Value: nextSub}
			continue
		}
		fields[i] = f
	}
	return lkal.Record{Fields: fields}, replaced
}

func compileMutatedUnitSchema(t *testing.T, mutate func(lkal.Record) lkal.Record) *schema.Schema {
	t.Helper()
	mutSrc := mutateSchemaViaLKAL(t, "unit.schema.lkal", unitSchemaBytes, mutate)
	ks, err := resource.CompileKindSchema("unit-mut.schema.lkal", mutSrc)
	if err != nil {
		t.Fatalf("CompileKindSchema(mutated unit): %v", err)
	}
	return ks.Schema()
}

func compileMutatedWorkloadSchemas(t *testing.T, mutate func(lkal.Record) lkal.Record) (*schema.Schema, *schema.Schema) {
	t.Helper()
	mutSrc := mutateSchemaViaLKAL(t, "workload.schema.lkal", workloadSchemaBytes, mutate)
	ks, err := resource.CompileKindSchema("workload-mut.schema.lkal", mutSrc)
	if err != nil {
		t.Fatalf("CompileKindSchema(mutated workload): %v", err)
	}
	sub, err := compileUnitTemplateSubschema("workload-mut.schema.lkal", mutSrc)
	if err != nil {
		t.Fatalf("compileUnitTemplateSubschema(mutated workload): %v", err)
	}
	return ks.Schema(), sub
}

func TestDeviceSchemaMutationControls(t *testing.T) {
	t.Run("relax_ids_pattern_allows_cdi_leak", func(t *testing.T) {
		doc := parseLKALData(t, badCDILeakAllocDoc)
		assertLKALCode(t, UnitSchema().Schema().ValidateValue(doc), "L505", "spec/placement/devices/gpu-a/ids")

		mutUnit := compileMutatedUnitSchema(t, func(r lkal.Record) lkal.Record {
			return replaceRecordPath(t, r, lkal.String(".+"), "def", "device-allocation", "field", "ids", "items", "pattern")
		})
		if err := mutUnit.ValidateValue(doc); err != nil {
			t.Fatalf("mutated unit schema with relaxed ids pattern rejected CDI leak: %v", err)
		}
	})

	t.Run("delete_slice_fractional_at_most_one_allows_combination", func(t *testing.T) {
		doc := parseLKALData(t, badSliceFractionalDoc)
		tmpl := unitSpecAsTemplate(t, doc)
		wl := wrapTemplateAsWorkload(tmpl)

		assertLKALCode(t, UnitSchema().Schema().ValidateValue(doc), "L511", "spec/devices/gpu-a/fractional")
		assertLKALCode(t, UnitTemplateSchema().ValidateValue(tmpl), "L511", "devices/gpu-a/fractional")
		assertLKALCode(t, WorkloadSchema().Schema().ValidateValue(wl), "L511", "spec/template/devices/gpu-a/fractional")

		stripSliceFrac := func(r lkal.Record) lkal.Record {
			return deleteRecordPath(t, r, "def", "device-request", "at-most-one", "slice-fractional")
		}
		mutUnit := compileMutatedUnitSchema(t, stripSliceFrac)
		if err := mutUnit.ValidateValue(doc); err != nil {
			t.Fatalf("mutated unit schema without slice-fractional rejected doc: %v", err)
		}
		mutWL, mutTmpl := compileMutatedWorkloadSchemas(t, stripSliceFrac)
		if err := mutTmpl.ValidateValue(tmpl); err != nil {
			t.Fatalf("mutated unit-template schema without slice-fractional rejected doc: %v", err)
		}
		if err := mutWL.ValidateValue(wl); err != nil {
			t.Fatalf("mutated workload schema without slice-fractional rejected doc: %v", err)
		}
	})

	keyrefCases := []struct {
		name    string
		keyRef  string
		src     string
		relPath string
	}{
		{
			name:    "delete_keyref_exclusive_container",
			keyRef:  "device-exclusive-container",
			src:     badKeyrefContainerDoc,
			relPath: "devices/gpu-a/container",
		},
		{
			name:    "delete_keyref_timesliced_containers",
			keyRef:  "device-timesliced-containers",
			src:     badKeyrefSharedContainersDoc,
			relPath: "devices/gpu-a/timeSliced/containers",
		},
		{
			name:    "delete_keyref_fractional_containers",
			keyRef:  "device-fractional-containers",
			src:     badKeyrefFractionalContainersDoc,
			relPath: "devices/gpu-a/fractional/containers",
		},
		{
			name:    "delete_keyref_topology_requests",
			keyRef:  "topology-requests",
			src:     badKeyrefTopologyDoc,
			relPath: "deviceTopology/link/requests",
		},
	}

	for _, tc := range keyrefCases {
		t.Run(tc.name, func(t *testing.T) {
			doc := parseLKALData(t, tc.src)
			tmpl := unitSpecAsTemplate(t, doc)
			wl := wrapTemplateAsWorkload(tmpl)

			assertLKALCode(t, UnitSchema().Schema().ValidateValue(doc), "L512", "spec/"+tc.relPath)
			assertLKALCode(t, UnitTemplateSchema().ValidateValue(tmpl), "L512", tc.relPath)
			assertLKALCode(t, WorkloadSchema().Schema().ValidateValue(wl), "L512", "spec/template/"+tc.relPath)

			mutUnit := compileMutatedUnitSchema(t, func(r lkal.Record) lkal.Record {
				return deleteRecordPath(t, r, "root", "field", "spec", "key-ref", tc.keyRef)
			})
			if err := mutUnit.ValidateValue(doc); err != nil {
				t.Fatalf("mutated unit schema without key-ref %q rejected doc: %v", tc.keyRef, err)
			}
			mutWL, mutTmpl := compileMutatedWorkloadSchemas(t, func(r lkal.Record) lkal.Record {
				return deleteRecordPath(t, r, "def", "unit-template", "key-ref", tc.keyRef)
			})
			if err := mutTmpl.ValidateValue(tmpl); err != nil {
				t.Fatalf("mutated unit-template schema without key-ref %q rejected doc: %v", tc.keyRef, err)
			}
			if err := mutWL.ValidateValue(wl); err != nil {
				t.Fatalf("mutated workload schema without key-ref %q rejected doc: %v", tc.keyRef, err)
			}
		})
	}
}

func TestDeviceCodecRoundTrips(t *testing.T) {
	t.Run("placement_without_and_with_devices", func(t *testing.T) {
		plain := Placement{Node: "node-01", Epoch: 2}
		plainRec, err := EncodePlacement(plain)
		if err != nil {
			t.Fatalf("EncodePlacement(plain): %v", err)
		}
		if _, has := recordField(plainRec, "devices"); has {
			t.Fatalf("plain placement unexpectedly encoded devices field: %+v", plainRec)
		}
		decPlain, err := DecodePlacement(plainRec)
		if err != nil {
			t.Fatalf("DecodePlacement(plain): %v", err)
		}
		if !decPlain.Equal(plain) || decPlain.Devices != nil {
			t.Fatalf("DecodePlacement(plain) = %+v, want %+v", decPlain, plain)
		}

		nicReq := parseLKALData(t, "@lkal \"0.1\"\nclass = \"rdma-nic\"\ncount = 2\ncontainer = \"trainer\"\n")
		gpuReq := parseLKALData(t, "@lkal \"0.1\"\nclass = \"gpu-h100\"\ncontainer = \"trainer\"\n")
		topoRec := parseLKALData(t, "@lkal \"0.1\"\ngpu-nic { requests = [\"shared-gpu\", \"excl-nic\"], relation = .same, level = .pcie-root }\n")
		withDevs := Placement{
			Node:  "node-01",
			Epoch: 3,
			Devices: map[string]DeviceAllocation{
				"excl-nic": {
					ForNode:    "node-01",
					ForRequest: nicReq,
					IDs:        []string{"nic-1", "nic-0"},
				},
				"shared-gpu": {
					ForNode:    "node-01",
					ForRequest: gpuReq,
					IDs:        []string{"gpu-0"},
				},
			},
			ForTopology: topoRec,
		}
		rec, err := EncodePlacement(withDevs)
		if err != nil {
			t.Fatalf("EncodePlacement(withDevs): %v", err)
		}
		dec, err := DecodePlacement(rec)
		if err != nil {
			t.Fatalf("DecodePlacement(withDevs): %v", err)
		}
		if !dec.Equal(withDevs) {
			t.Fatalf("DecodePlacement(withDevs) = %+v, want %+v", dec, withDevs)
		}
		if !slices.Equal(dec.Devices["excl-nic"].IDs, []string{"nic-1", "nic-0"}) {
			t.Fatalf("ids order not preserved: got %v", dec.Devices["excl-nic"].IDs)
		}
		if !lkal.Equal(dec.ForTopology, topoRec) {
			t.Fatalf("forTopology not preserved: got %+v", dec.ForTopology)
		}
		rec2, err := EncodePlacement(dec)
		if err != nil {
			t.Fatalf("re-EncodePlacement(withDevs): %v", err)
		}
		if !lkal.Equal(rec, rec2) {
			t.Fatalf("Placement round-trip not lkal.Equal:\nfirst:  %#v\nsecond: %#v", rec, rec2)
		}
		reordered := Placement{
			Node:  "node-01",
			Epoch: 3,
			Devices: map[string]DeviceAllocation{
				"excl-nic": {
					ForNode:    "node-01",
					ForRequest: parseLKALData(t, "@lkal \"0.1\"\ncontainer = \"trainer\"\ncount = 2\nclass = \"rdma-nic\"\n"),
					IDs:        []string{"nic-1", "nic-0"},
				},
				"shared-gpu": {
					ForNode:    "node-01",
					ForRequest: parseLKALData(t, "@lkal \"0.1\"\ncontainer = \"trainer\"\nclass = \"gpu-h100\"\n"),
					IDs:        []string{"gpu-0"},
				},
			},
			ForTopology: parseLKALData(t, "@lkal \"0.1\"\ngpu-nic { level = .pcie-root, relation = .same, requests = [\"shared-gpu\", \"excl-nic\"] }\n"),
		}
		if !withDevs.Equal(reordered) {
			t.Fatal("Placement.Equal should be key-order insensitive for ForRequest and ForTopology")
		}
	})

	t.Run("placement_devices_reject_invalid", func(t *testing.T) {
		sampleReq := parseLKALData(t, "@lkal \"0.1\"\nclass = \"gpu-h100\"\ncontainer = \"trainer\"\n")
		badEncode := []struct {
			name string
			p    Placement
		}{
			{
				name: "bad_request_key",
				p: Placement{
					Node:  "node-01",
					Epoch: 1,
					Devices: map[string]DeviceAllocation{
						"Bad_Key": {ForNode: "node-01", ForRequest: sampleReq, IDs: []string{"gpu-0"}},
					},
				},
			},
			{
				name: "bad_forNode",
				p: Placement{
					Node:  "node-01",
					Epoch: 1,
					Devices: map[string]DeviceAllocation{
						"gpu-a": {ForNode: "Bad_Node", ForRequest: sampleReq, IDs: []string{"gpu-0"}},
					},
				},
			},
			{
				name: "empty_forRequest",
				p: Placement{
					Node:  "node-01",
					Epoch: 1,
					Devices: map[string]DeviceAllocation{
						"gpu-a": {ForNode: "node-01", ForRequest: lkal.Record{}, IDs: []string{"gpu-0"}},
					},
				},
			},
			{
				name: "empty_ids",
				p: Placement{
					Node:  "node-01",
					Epoch: 1,
					Devices: map[string]DeviceAllocation{
						"gpu-a": {ForNode: "node-01", ForRequest: sampleReq, IDs: nil},
					},
				},
			},
			{
				name: "cdi_leak_in_ids",
				p: Placement{
					Node:  "node-01",
					Epoch: 1,
					Devices: map[string]DeviceAllocation{
						"gpu-a": {ForNode: "node-01", ForRequest: sampleReq, IDs: []string{"nvidia.com/gpu=0"}},
					},
				},
			},
			{
				name: "duplicate_ids",
				p: Placement{
					Node:  "node-01",
					Epoch: 1,
					Devices: map[string]DeviceAllocation{
						"gpu-a": {ForNode: "node-01", ForRequest: sampleReq, IDs: []string{"gpu-0", "gpu-0"}},
					},
				},
			},
		}
		for _, tc := range badEncode {
			if _, err := EncodePlacement(tc.p); err == nil {
				t.Fatalf("EncodePlacement(%s) succeeded, want error", tc.name)
			}
		}

		badDecodeSrcs := []struct {
			name string
			src  string
		}{
			{
				name: "empty_devices_record",
				src:  `@lkal "0.1"` + "\nnode = \"node-01\"\nepoch = 1\ndevices {}\n",
			},
			{
				name: "empty_forTopology_record",
				src:  `@lkal "0.1"` + "\nnode = \"node-01\"\nepoch = 1\nforTopology {}\n",
			},
			{
				name: "missing_forNode",
				src:  `@lkal "0.1"` + "\nnode = \"node-01\"\nepoch = 1\ndevices { gpu-a { forRequest { class = \"gpu\", container = \"a\" }, ids = [\"gpu-0\"] } }\n",
			},
			{
				name: "missing_forRequest",
				src:  `@lkal "0.1"` + "\nnode = \"node-01\"\nepoch = 1\ndevices { gpu-a { forNode = \"node-01\", ids = [\"gpu-0\"] } }\n",
			},
			{
				name: "empty_forRequest",
				src:  `@lkal "0.1"` + "\nnode = \"node-01\"\nepoch = 1\ndevices { gpu-a { forNode = \"node-01\", forRequest {}, ids = [\"gpu-0\"] } }\n",
			},
			{
				name: "legacy_forGeneration_rejected",
				src:  `@lkal "0.1"` + "\nnode = \"node-01\"\nepoch = 1\ndevices { gpu-a { forNode = \"node-01\", forGeneration = 1, ids = [\"gpu-0\"] } }\n",
			},
			{
				name: "missing_ids",
				src:  `@lkal "0.1"` + "\nnode = \"node-01\"\nepoch = 1\ndevices { gpu-a { forNode = \"node-01\", forRequest { class = \"gpu\", container = \"a\" } } }\n",
			},
			{
				name: "unknown_alloc_field",
				src:  `@lkal "0.1"` + "\nnode = \"node-01\"\nepoch = 1\ndevices { gpu-a { forNode = \"node-01\", forRequest { class = \"gpu\", container = \"a\" }, ids = [\"gpu-0\"], extra = 1 } }\n",
			},
			{
				name: "cdi_leak_id",
				src:  `@lkal "0.1"` + "\nnode = \"node-01\"\nepoch = 1\ndevices { gpu-a { forNode = \"node-01\", forRequest { class = \"gpu\", container = \"a\" }, ids = [\"nvidia.com/gpu=0\"] } }\n",
			},
			{
				name: "duplicate_ids",
				src:  `@lkal "0.1"` + "\nnode = \"node-01\"\nepoch = 1\ndevices { gpu-a { forNode = \"node-01\", forRequest { class = \"gpu\", container = \"a\" }, ids = [\"gpu-0\", \"gpu-0\"] } }\n",
			},
		}
		for _, tc := range badDecodeSrcs {
			rec := parseLKALData(t, tc.src)
			if _, err := DecodePlacement(rec); err == nil {
				t.Fatalf("DecodePlacement(%s) succeeded, want error", tc.name)
			}
		}
	})

	t.Run("unit_spec_template_workload_roundtrip", func(t *testing.T) {
		okDoc := parseLKALData(t, okUnitDoc)
		specRec, ok := recordField(okDoc, "spec")
		if !ok {
			t.Fatal("ok-unit missing spec")
		}

		us, err := DecodeUnitSpec(specRec)
		if err != nil {
			t.Fatalf("DecodeUnitSpec(ok-unit): %v", err)
		}
		if len(us.Devices.Fields) != 4 {
			t.Fatalf("len(us.Devices.Fields) = %d, want 4", len(us.Devices.Fields))
		}
		if len(us.DeviceTopology.Fields) != 2 {
			t.Fatalf("len(us.DeviceTopology.Fields) = %d, want 2", len(us.DeviceTopology.Fields))
		}
		if us.Placement == nil || len(us.Placement.Devices) != 4 {
			t.Fatalf("us.Placement = %+v, want 4 device allocations", us.Placement)
		}
		exclReq, ok := recordField(us.Devices, "excl-nic")
		if !ok {
			t.Fatal("ok-unit missing spec/devices/excl-nic")
		}
		if got := us.Placement.Devices["excl-nic"]; got.ForNode != "node-01" || !lkal.Equal(got.ForRequest, exclReq) || !slices.Equal(got.IDs, []string{"nic-0", "nic-1"}) {
			t.Fatalf("us.Placement.Devices[excl-nic] = %+v", got)
		}
		if !lkal.Equal(us.Placement.ForTopology, us.DeviceTopology) {
			t.Fatalf("us.Placement.ForTopology = %+v, want %+v", us.Placement.ForTopology, us.DeviceTopology)
		}

		reEncUnit, err := EncodeUnitSpec(us)
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		if !lkal.Equal(specRec, reEncUnit) {
			t.Fatalf("UnitSpec round-trip not lkal.Equal:\nwant: %#v\ngot:  %#v", specRec, reEncUnit)
		}

		// UnitSpec <-> UnitTemplate propagation.
		tmpl := us.UnitTemplate()
		if !lkal.Equal(tmpl.Devices, us.Devices) || !lkal.Equal(tmpl.DeviceTopology, us.DeviceTopology) {
			t.Fatal("UnitSpec.UnitTemplate() did not preserve Devices / DeviceTopology")
		}
		rebuilt := UnitSpecFromTemplate(lkal.Ref{QualifiedWorkload, "train"}, tmpl, nil, us.Placement)
		if !lkal.Equal(rebuilt.Devices, us.Devices) || !lkal.Equal(rebuilt.DeviceTopology, us.DeviceTopology) {
			t.Fatal("UnitSpecFromTemplate did not preserve Devices / DeviceTopology")
		}

		// UnitTemplate round-trip.
		tmplRec, err := EncodeUnitTemplate(tmpl)
		if err != nil {
			t.Fatalf("EncodeUnitTemplate: %v", err)
		}
		decTmpl, err := DecodeUnitTemplate(tmplRec)
		if err != nil {
			t.Fatalf("DecodeUnitTemplate: %v", err)
		}
		if !lkal.Equal(decTmpl.Devices, tmpl.Devices) || !lkal.Equal(decTmpl.DeviceTopology, tmpl.DeviceTopology) {
			t.Fatal("UnitTemplate round-trip lost Devices / DeviceTopology")
		}
		if err := UnitTemplateSchema().ValidateValue(tmplRec); err != nil {
			t.Fatalf("UnitTemplateSchema().ValidateValue(encoded): %v", err)
		}

		// WorkloadSpec round-trip.
		wlSpec := WorkloadSpec{Replicas: 2, Template: tmpl}
		wlRec, err := EncodeWorkloadSpec(wlSpec)
		if err != nil {
			t.Fatalf("EncodeWorkloadSpec: %v", err)
		}
		decWL, err := DecodeWorkloadSpec(wlRec)
		if err != nil {
			t.Fatalf("DecodeWorkloadSpec: %v", err)
		}
		if !lkal.Equal(decWL.Template.Devices, tmpl.Devices) || !lkal.Equal(decWL.Template.DeviceTopology, tmpl.DeviceTopology) {
			t.Fatal("WorkloadSpec round-trip lost Devices / DeviceTopology")
		}
		wlRec2, err := EncodeWorkloadSpec(decWL)
		if err != nil {
			t.Fatalf("re-EncodeWorkloadSpec: %v", err)
		}
		if !lkal.Equal(wlRec, wlRec2) {
			t.Fatalf("WorkloadSpec round-trip not lkal.Equal")
		}
		if err := WorkloadSchema().Schema().ValidateValue(lkal.Record{Fields: []lkal.Field{{Key: "spec", Value: wlRec}}}); err != nil {
			t.Fatalf("WorkloadSchema().ValidateValue(encoded): %v", err)
		}
	})

	t.Run("empty_devices_and_topology_rejected_on_decode_and_omitted_on_encode", func(t *testing.T) {
		emptyDevices := parseLKALData(t, `@lkal "0.1"
containers "app" { order = 10, image = "img:1" }
devices {}
`)
		if _, err := DecodeUnitTemplate(emptyDevices); err == nil {
			t.Fatal("DecodeUnitTemplate(empty devices) succeeded, want error")
		}
		if _, err := DecodeUnitSpec(emptyDevices); err == nil {
			t.Fatal("DecodeUnitSpec(empty devices) succeeded, want error")
		}

		emptyTopo := parseLKALData(t, `@lkal "0.1"
containers "app" { order = 10, image = "img:1" }
deviceTopology {}
`)
		if _, err := DecodeUnitTemplate(emptyTopo); err == nil {
			t.Fatal("DecodeUnitTemplate(empty deviceTopology) succeeded, want error")
		}
		if _, err := DecodeUnitSpec(emptyTopo); err == nil {
			t.Fatal("DecodeUnitSpec(empty deviceTopology) succeeded, want error")
		}

		plain := UnitTemplate{
			Containers: map[string]ContainerSpec{
				"app": {Order: 10, Image: "img:1"},
			},
		}
		plainRec, err := EncodeUnitTemplate(plain)
		if err != nil {
			t.Fatalf("EncodeUnitTemplate(plain): %v", err)
		}
		if _, has := recordField(plainRec, "devices"); has {
			t.Fatalf("plain template encoded devices field: %+v", plainRec)
		}
		if _, has := recordField(plainRec, "deviceTopology"); has {
			t.Fatalf("plain template encoded deviceTopology field: %+v", plainRec)
		}
	})
}
