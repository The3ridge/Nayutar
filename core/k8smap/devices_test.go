package k8smap_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/k8smap"
)

func assertK8sMapErrorPath(t *testing.T, err error, wantKind k8smap.ErrorKind, wantPath string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected k8smap error %v at %q, got nil", wantKind, wantPath)
	}
	var ke *k8smap.Error
	if !errors.As(err, &ke) {
		t.Fatalf("got error %T (%v), want *k8smap.Error", err, err)
	}
	if ke.Kind != wantKind {
		t.Fatalf("got Error.Kind=%v Path=%q Detail=%q, want %v at %q", ke.Kind, ke.Path, ke.Detail, wantKind, wantPath)
	}
	if wantPath != "" && ke.Path != wantPath {
		t.Fatalf("got Error.Path=%q (Kind=%v Detail=%q), want %q", ke.Path, ke.Kind, ke.Detail, wantPath)
	}
}

func TestToKRMDevicesUnsupported(t *testing.T) {
	cases := []struct {
		name     string
		doc      string
		wantPath string
	}{
		{
			name: "unit_spec_devices",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-dev"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  devices "gpu" {
    class = "gpu"
    container = "app"
  }
}
`,
			wantPath: "spec/devices",
		},
		{
			name: "unit_spec_deviceTopology",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-topo"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  devices "gpu0" {
    class = "gpu"
    container = "app"
  }
  devices "nic0" {
    class = "nic"
    container = "app"
  }
  deviceTopology "colocate" {
    requests = ["gpu0", "nic0"]
    relation = .same
    level = .numa
  }
}
`,
			wantPath: "spec/deviceTopology",
		},
		{
			name: "unit_spec_placement_devices_without_spec_devices",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-pdev-only"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  placement {
    node = "node-1"
    epoch = 1
    devices "gpu" {
      forNode = "node-1"
      forRequest {
        class = "gpu"
        container = "app"
      }
      ids = ["gpu0"]
    }
  }
}
`,
			wantPath: "spec/placement/devices",
		},
		{
			name: "unit_spec_placement_devices_with_spec_devices",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-pdev-both"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  devices "gpu" {
    class = "gpu"
    container = "app"
  }
  placement {
    node = "node-1"
    epoch = 1
    devices "gpu" {
      forNode = "node-1"
      forRequest {
        class = "gpu"
        container = "app"
      }
      ids = ["gpu0"]
    }
  }
}
`,
			wantPath: "spec/devices",
		},
		{
			name: "unit_spec_placement_forTopology_without_spec_devices",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-ptopo-only"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  placement {
    node = "node-1"
    epoch = 1
    forTopology "colocate" {
      requests = ["gpu0", "nic0"]
      relation = .same
      level = .numa
    }
  }
}
`,
			wantPath: "spec/placement/forTopology",
		},
		{
			name: "unit_spec_placement_forTopology_with_placement_devices",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-ptopo-pdev"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  placement {
    node = "node-1"
    epoch = 1
    devices "gpu" {
      forNode = "node-1"
      forRequest {
        class = "gpu"
        container = "app"
      }
      ids = ["gpu0"]
    }
    forTopology "colocate" {
      requests = ["gpu0", "nic0"]
      relation = .same
      level = .numa
    }
  }
}
`,
			wantPath: "spec/placement/devices",
		},
		{
			name: "workload_template_devices",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "w-dev"
}
spec {
  replicas = 1
  template {
    restart = .always
    containers "app" { order = 10, image = "img:1" }
    devices "gpu" {
      class = "gpu"
      container = "app"
    }
  }
}
`,
			wantPath: "spec/template/devices",
		},
		{
			name: "workload_template_deviceTopology",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "w-topo"
}
spec {
  replicas = 1
  template {
    restart = .always
    containers "app" { order = 10, image = "img:1" }
    devices "gpu0" {
      class = "gpu"
      container = "app"
    }
    devices "nic0" {
      class = "nic"
      container = "app"
    }
    deviceTopology "colocate" {
      requests = ["gpu0", "nic0"]
      relation = .same
      level = .pcie-root
    }
  }
}
`,
			wantPath: "spec/template/deviceTopology",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := parseK8sMapDoc(t, tc.doc)
			_, err := k8smap.ToKRM("alpha", doc)
			assertK8sMapErrorPath(t, err, k8smap.ErrUnsupportedFeature, tc.wantPath)
		})
	}
}

func TestToKRMDevicesSchemaErrorPriority(t *testing.T) {
	cases := []struct {
		name string
		doc  string
	}{
		{
			name: "unit_device_unknown_container_keyref",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-bad-dev"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  devices "gpu" {
    class = "gpu"
    container = "missing"
  }
}
`,
		},
		{
			name: "unit_deviceTopology_missing_request_keyref",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-bad-topo"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  devices "gpu0" {
    class = "gpu"
    container = "app"
  }
  deviceTopology "colocate" {
    requests = ["gpu0", "missing"]
    relation = .same
    level = .numa
  }
}
`,
		},
		{
			name: "unit_placement_devices_cdi_leak",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-bad-pdev"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  placement {
    node = "node-1"
    epoch = 1
    devices "gpu" {
      forNode = "node-1"
      forRequest {
        class = "gpu"
        container = "app"
      }
      ids = ["nvidia.com/gpu=0"]
    }
  }
}
`,
		},
		{
			name: "unit_placement_forTopology_single_request",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-bad-ptopo"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  placement {
    node = "node-1"
    epoch = 1
    forTopology "colocate" {
      requests = ["gpu0"]
      relation = .same
      level = .numa
    }
  }
}
`,
		},
		{
			name: "unit_valid_placement_forTopology_with_schema_error_elsewhere",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-ptopo-bad-grace"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  stopGraceMs = 3600001
  placement {
    node = "node-1"
    epoch = 1
    forTopology "colocate" {
      requests = ["gpu0", "nic0"]
      relation = .same
      level = .numa
    }
  }
}
`,
		},
		{
			name: "unit_valid_placement_forTopology_with_env_ref_collision",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-ptopo-env-ref"
}
spec {
  containers "app" {
    order = 10
    image = "img:1"
    env { FOO = "bar" }
  }
  refs { FOO = &secret/s/spec/data/k }
  placement {
    node = "node-1"
    epoch = 1
    forTopology "colocate" {
      requests = ["gpu0", "nic0"]
      relation = .same
      level = .numa
    }
  }
}
`,
		},
		{
			name: "workload_device_missing_binding",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "w-bad-dev"
}
spec {
  replicas = 1
  template {
    restart = .always
    containers "app" { order = 10, image = "img:1" }
    devices "gpu" {
      class = "gpu"
    }
  }
}
`,
		},
		{
			name: "unit_valid_devices_with_schema_error_elsewhere",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-dev-bad-grace"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  stopGraceMs = 3600001
  devices "gpu" {
    class = "gpu"
    container = "app"
  }
}
`,
		},
		{
			name: "unit_backoff_base_gt_max",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-backoff-inv"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 5000
  backoffMaxMs = 1000
}
`,
		},
		{
			name: "unit_backoff_base_one_sided_500000",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-backoff-500k"
}
spec {
  containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 500000
}
`,
		},
		{
			name: "workload_backoff_base_gt_max",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "w-backoff-inv"
}
spec {
  replicas = 1
  template {
    restart = .always
    containers "app" { order = 10, image = "img:1" }
    backoffBaseMs = 5000
    backoffMaxMs = 1000
  }
}
`,
		},
		{
			name: "workload_backoff_base_one_sided_500000",
			doc: `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "w-backoff-500k"
}
spec {
  replicas = 1
  template {
    restart = .always
    containers "app" { order = 10, image = "img:1" }
    backoffBaseMs = 500000
  }
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := parseK8sMapDoc(t, tc.doc)
			_, err := k8smap.ToKRM("alpha", doc)
			assertK8sMapError(t, err, k8smap.ErrMalformed, "")
		})
	}
}

func TestFromKRMDevices(t *testing.T) {
	resourceClaimsVal := k8smap.KrmArray{
		kObj(
			kFld("name", k8smap.KrmString("gpu")),
			kFld("resourceClaimName", k8smap.KrmString("my-gpu-claim")),
		),
	}
	resourcesVal := kObj(
		kFld("limits", kObj(kFld("nvidia.com/gpu", k8smap.KrmString("1")))),
		kFld("claims", k8smap.KrmArray{kObj(kFld("name", k8smap.KrmString("gpu")))}),
	)

	cases := []struct {
		name        string
		specFields  []k8smap.KrmField
		wantPodPath string
		wantRSPath  string
	}{
		{
			name: "resourceClaims",
			specFields: []k8smap.KrmField{
				kFld("resourceClaims", resourceClaimsVal),
				kFld("containers", k8smap.KrmArray{
					kObj(kFld("name", k8smap.KrmString("app")), kFld("image", k8smap.KrmString("img:1"))),
				}),
			},
			wantPodPath: "spec.resourceClaims",
			wantRSPath:  "spec.template.spec.resourceClaims",
		},
		{
			name: "container_resources",
			specFields: []k8smap.KrmField{
				kFld("containers", k8smap.KrmArray{
					kObj(
						kFld("name", k8smap.KrmString("app")),
						kFld("image", k8smap.KrmString("img:1")),
						kFld("resources", resourcesVal),
					),
				}),
			},
			wantPodPath: "spec.containers[0].resources",
			wantRSPath:  "spec.template.spec.containers[0].resources",
		},
	}

	for _, tc := range cases {
		t.Run("pod/strict/"+tc.name, func(t *testing.T) {
			_, err := k8smap.FromKRM(k8smap.ModeStrict, kPodWithSpec(tc.specFields...))
			assertK8sMapErrorPath(t, err, k8smap.ErrUnsupportedFeature, tc.wantPodPath)
		})
		t.Run("pod/oracle/"+tc.name, func(t *testing.T) {
			res, err := k8smap.FromKRM(k8smap.ModeOracleProject, kPodWithSpec(tc.specFields...))
			if err != nil {
				t.Fatalf("FromKRM(ModeOracleProject): %v", err)
			}
			if !slices.Contains(res.DroppedFields, tc.wantPodPath) {
				t.Fatalf("DroppedFields = %v, want %q", res.DroppedFields, tc.wantPodPath)
			}
		})
		t.Run("replicaset/strict/"+tc.name, func(t *testing.T) {
			_, err := k8smap.FromKRM(k8smap.ModeStrict, kReplicaSetWithPodSpec(tc.specFields...))
			assertK8sMapErrorPath(t, err, k8smap.ErrUnsupportedFeature, tc.wantRSPath)
		})
		t.Run("replicaset/oracle/"+tc.name, func(t *testing.T) {
			res, err := k8smap.FromKRM(k8smap.ModeOracleProject, kReplicaSetWithPodSpec(tc.specFields...))
			if err != nil {
				t.Fatalf("FromKRM(ModeOracleProject): %v", err)
			}
			if !slices.Contains(res.DroppedFields, tc.wantRSPath) {
				t.Fatalf("DroppedFields = %v, want %q", res.DroppedFields, tc.wantRSPath)
			}
		})
	}
}
