package node_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
)

var containerdIDPattern = regexp.MustCompile(`^[A-Za-z0-9]+(?:[._-](?:[A-Za-z0-9]+))*$`)

func TestContainerID(t *testing.T) {
	wantHash := func(unitID, cname string) string {
		sum := sha256.Sum256([]byte(unitID + "\x00" + cname))
		return hex.EncodeToString(sum[:])[:16]
	}

	cases := []struct {
		name       string
		unitID     string
		container  string
		wantPrefix string
	}{
		{
			name:       "simple",
			unitID:     "web-1",
			container:  "app",
			wantPrefix: "web-1-app-",
		},
		{
			name:       "double_dash_collapsed",
			unitID:     "a--b",
			container:  "c--d",
			wantPrefix: "a-b-c-d-",
		},
		{
			name:       "dots_and_underscores_collapsed",
			unitID:     "unit..1__x",
			container:  "ctr--2",
			wantPrefix: "unit-1-x-ctr-2-",
		},
		{
			name:       "leading_digits",
			unitID:     "0-unit",
			container:  "9app",
			wantPrefix: "0-unit-9app-",
		},
		{
			name:       "leading_and_trailing_non_alnum_stripped",
			unitID:     "--unit.1--",
			container:  "..app_2..",
			wantPrefix: "unit-1-app-2-",
		},
		{
			name:       "max_63_byte_inputs_truncated",
			unitID:     strings.Repeat("a", 63),
			container:  strings.Repeat("b", 63),
			wantPrefix: strings.Repeat("a", 20) + "-" + strings.Repeat("b", 16) + "-",
		},
		{
			name:       "max_63_byte_mixed_digits_dots_double_dashes",
			unitID:     "0--" + strings.Repeat("u.1--", 12),
			container:  "9--" + strings.Repeat("c--2.", 12),
			wantPrefix: "0-u-1-u-1-u-1-u-1-u-9-c-2-c-2-c-2-c-",
		},
		{
			name:       "truncation_strips_trailing_dash",
			unitID:     strings.Repeat("a", 19) + "-zzzzz",
			container:  strings.Repeat("b", 15) + "-yyyyy",
			wantPrefix: strings.Repeat("a", 19) + "-" + strings.Repeat("b", 15) + "-",
		},
		{
			name:       "empty_unit_slug",
			unitID:     "---",
			container:  "app",
			wantPrefix: "app-",
		},
		{
			name:       "empty_container_slug",
			unitID:     "u1",
			container:  "...",
			wantPrefix: "u1-",
		},
		{
			name:       "both_slugs_empty",
			unitID:     "---",
			container:  "...",
			wantPrefix: "c-",
		},
		{
			name:       "both_empty_strings",
			unitID:     "",
			container:  "",
			wantPrefix: "c-",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := node.ContainerID(tc.unitID, tc.container)
			want := tc.wantPrefix + wantHash(tc.unitID, tc.container)
			if got != want {
				t.Fatalf("ContainerID(%q, %q) = %q, want %q", tc.unitID, tc.container, got, want)
			}
			if got2 := node.ContainerID(tc.unitID, tc.container); got2 != got {
				t.Fatalf("ContainerID not deterministic: %q != %q", got2, got)
			}
			if len(got) > 54 {
				t.Fatalf("ContainerID length %d > 54: %q", len(got), got)
			}
			if !containerdIDPattern.MatchString(got) {
				t.Fatalf("ContainerID %q violates containerd identifier grammar", got)
			}
			if strings.Contains(got, "--") {
				t.Fatalf("ContainerID %q contains consecutive dashes", got)
			}
		})
	}

	t.Run("boundary_collision_resistance", func(t *testing.T) {
		a := node.ContainerID("a-b", "c")
		b := node.ContainerID("a", "b-c")
		if a == b {
			t.Fatalf("boundary collision: %q == %q", a, b)
		}
		c := node.ContainerID("a--b", "c")
		if a == c {
			t.Fatalf("double-dash collision: %q == %q", a, c)
		}
		d := node.ContainerID("unit-1", "alpha")
		e := node.ContainerID("unit-1", "beta")
		if d == e {
			t.Fatalf("same-unit peer collision: %q == %q", d, e)
		}
	})
}

func TestResolveRuntime(t *testing.T) {
	defaultList := map[string]string{
		node.DefaultRuntimeClass: node.DefaultRuntimeShim,
	}
	customOnly := map[string]string{
		"kata": "io.containerd.kata.v2",
	}

	cases := []struct {
		name      string
		allowlist map[string]string
		class     string
		wantShim  string
		wantErr   bool
	}{
		{
			name:      "default_runc",
			allowlist: defaultList,
			class:     "runc",
			wantShim:  "io.containerd.runc.v2",
		},
		{
			name:      "custom_allowed",
			allowlist: customOnly,
			class:     "kata",
			wantShim:  "io.containerd.kata.v2",
		},
		{
			name:      "custom_allowlist_no_implicit_runc_fallback",
			allowlist: customOnly,
			class:     "runc",
			wantErr:   true,
		},
		{
			name:      "unknown_class",
			allowlist: defaultList,
			class:     "gvisor",
			wantErr:   true,
		},
		{
			name:      "empty_class",
			allowlist: defaultList,
			class:     "",
			wantErr:   true,
		},
		{
			name:      "nil_allowlist",
			allowlist: nil,
			class:     "runc",
			wantErr:   true,
		},
		{
			name:      "empty_shim_value_rejected",
			allowlist: map[string]string{"runc": ""},
			class:     "runc",
			wantErr:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := node.ResolveRuntime(tc.allowlist, tc.class)
			if tc.wantErr {
				if !errors.Is(err, node.ErrUnknownRuntimeClass) {
					t.Fatalf("ResolveRuntime err = %v, want ErrUnknownRuntimeClass", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveRuntime unexpected err: %v", err)
			}
			if got != tc.wantShim {
				t.Fatalf("ResolveRuntime = %q, want %q", got, tc.wantShim)
			}
		})
	}
}

func TestDecodeConfigDefaultsAndComplete(t *testing.T) {
	src := `
@lkal "0.1"

containerd {}

cni {
  ranges "primary" {
    subnet = "10.88.0.0/16"
    gateway = "10.88.0.1"
  }
}

unit {
  id = "web-1"
  containers "sidecar" {
    order = 20
    image = "oci.local/proxy:v1"
    workingDir = "/srv"
    cdiDevices = ["nayutar.test/gpu=dev0", "vendor.io/pci=0000:01:00.0"]
  }
  containers "app" {
    order = 10
    image = "oci.local/web:v1"
    command = ["/bin/web"]
    args = ["--port", "8080"]
    env {
      Z_KEY = "last"
      A_KEY = "first"
    }
    mounts "data" {
      source = "/var/lib/data"
      destination = "/data"
      options = ["rbind", "ro"]
    }
  }
}
`
	cfg, err := node.DecodeConfig("test.lkal", []byte(src))
	if err != nil {
		t.Fatalf("DecodeConfig failed: %v", err)
	}
	if cfg.Containerd.Socket != "/run/containerd/containerd.sock" {
		t.Fatalf("socket = %q", cfg.Containerd.Socket)
	}
	if cfg.Containerd.Namespace != "nayutar" || cfg.Containerd.Snapshotter != "overlayfs" {
		t.Fatalf("containerd defaults not applied: %+v", cfg.Containerd)
	}
	if cfg.CNI.BinDir != "/opt/cni/bin" || cfg.CNI.NetnsDir != "/run/netns" || cfg.CNI.Bridge != "nayutar0" {
		t.Fatalf("cni defaults not applied: %+v", cfg.CNI)
	}
	wantRuntimes := map[string]string{node.DefaultRuntimeClass: node.DefaultRuntimeShim}
	if !reflect.DeepEqual(cfg.Runtimes, wantRuntimes) {
		t.Fatalf("runtimes = %v, want %v", cfg.Runtimes, wantRuntimes)
	}
	if cfg.CDISpecDirs != nil {
		t.Fatalf("CDISpecDirs = %v, want nil", cfg.CDISpecDirs)
	}
	if cfg.Unit.RuntimeClass != node.DefaultRuntimeClass {
		t.Fatalf("runtimeClass = %q, want %q", cfg.Unit.RuntimeClass, node.DefaultRuntimeClass)
	}
	if cfg.Unit.Lifecycle.RestartPolicy != lifecycle.RestartOnFailure ||
		cfg.Unit.Lifecycle.StopGraceMs != 10000 ||
		cfg.Unit.Lifecycle.BackoffBaseMs != 1000 ||
		cfg.Unit.Lifecycle.BackoffMaxMs != 300000 ||
		cfg.Unit.Lifecycle.BackoffResetMs != 60000 ||
		cfg.Unit.Lifecycle.CNICount != 2 ||
		cfg.Unit.Lifecycle.ContainerCount != 2 {
		t.Fatalf("lifecycle defaults not applied: %+v", cfg.Unit.Lifecycle)
	}
	if len(cfg.Unit.Containers) != 2 {
		t.Fatalf("containers len = %d, want 2", len(cfg.Unit.Containers))
	}
	if cfg.Unit.Containers[0].Name != "app" || cfg.Unit.Containers[0].Order != 10 ||
		cfg.Unit.Containers[1].Name != "sidecar" || cfg.Unit.Containers[1].Order != 20 {
		t.Fatalf("containers not sorted ascending by order: %+v", cfg.Unit.Containers)
	}
	wantEnv := []string{"A_KEY=first", "Z_KEY=last"}
	if !reflect.DeepEqual(cfg.Unit.Containers[0].Env, wantEnv) {
		t.Fatalf("env = %v, want %v", cfg.Unit.Containers[0].Env, wantEnv)
	}
	if len(cfg.Unit.Containers[0].Mounts) != 1 || cfg.Unit.Containers[0].Mounts[0].Type != "bind" {
		t.Fatalf("mount default type not applied: %+v", cfg.Unit.Containers[0].Mounts)
	}
	wantCDI := []string{"nayutar.test/gpu=dev0", "vendor.io/pci=0000:01:00.0"}
	if !reflect.DeepEqual(cfg.Unit.Containers[1].CDIDevices, wantCDI) {
		t.Fatalf("cdiDevices = %v, want %v", cfg.Unit.Containers[1].CDIDevices, wantCDI)
	}
}

func TestDecodeConfigExplicitRuntimesAndCDI(t *testing.T) {
	t.Run("explicit_runtimes_and_cdi_spec_dirs", func(t *testing.T) {
		src := `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
runtimes {
  kata = "io.containerd.kata.v2"
}
cdi {
  specDirs = ["/etc/cdi", "/var/run/cdi"]
}
unit {
  id = "u1"
  runtimeClass = "kata"
  containers "main" {
    order = 10
    image = "img:1"
  }
}
`
		cfg, err := node.DecodeConfig("custom.lkal", []byte(src))
		if err != nil {
			t.Fatalf("DecodeConfig failed: %v", err)
		}
		wantRuntimes := map[string]string{"kata": "io.containerd.kata.v2"}
		if !reflect.DeepEqual(cfg.Runtimes, wantRuntimes) {
			t.Fatalf("runtimes = %v, want %v", cfg.Runtimes, wantRuntimes)
		}
		if cfg.Unit.RuntimeClass != "kata" {
			t.Fatalf("runtimeClass = %q, want kata", cfg.Unit.RuntimeClass)
		}
		wantDirs := []string{"/etc/cdi", "/var/run/cdi"}
		if !reflect.DeepEqual(cfg.CDISpecDirs, wantDirs) {
			t.Fatalf("CDISpecDirs = %v, want %v", cfg.CDISpecDirs, wantDirs)
		}
	})

	t.Run("empty_cdi_block_leaves_spec_dirs_nil", func(t *testing.T) {
		src := `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
cdi {}
unit {
  id = "u1"
  containers "main" { order = 10, image = "img:1" }
}
`
		cfg, err := node.DecodeConfig("cdi-empty.lkal", []byte(src))
		if err != nil {
			t.Fatalf("DecodeConfig failed: %v", err)
		}
		if cfg.CDISpecDirs != nil {
			t.Fatalf("CDISpecDirs = %v, want nil", cfg.CDISpecDirs)
		}
	})

	t.Run("single_container_accepted", func(t *testing.T) {
		src := `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "a" { order = 10, image = "img:1" }
}
`
		cfg, err := node.DecodeConfig("one.lkal", []byte(src))
		if err != nil {
			t.Fatalf("DecodeConfig 1 container failed: %v", err)
		}
		if len(cfg.Unit.Containers) != 1 || cfg.Unit.Lifecycle.ContainerCount != 1 {
			t.Fatalf("got %d containers (lc=%d), want 1", len(cfg.Unit.Containers), cfg.Unit.Lifecycle.ContainerCount)
		}
	})

	t.Run("containers_sorted_by_order_regardless_of_textual_order", func(t *testing.T) {
		src := `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u-ord"
  containers "fourth" { order = 30, image = "img:4" }
  containers "first" { order = -10, image = "img:1" }
  containers "third" { order = 10, image = "img:3" }
  containers "second" { order = 0, image = "img:2" }
}
`
		cfg, err := node.DecodeConfig("order.lkal", []byte(src))
		if err != nil {
			t.Fatalf("DecodeConfig failed: %v", err)
		}
		gotNames := make([]string, len(cfg.Unit.Containers))
		gotOrders := make([]int64, len(cfg.Unit.Containers))
		for i, c := range cfg.Unit.Containers {
			gotNames[i] = c.Name
			gotOrders[i] = c.Order
		}
		wantNames := []string{"first", "second", "third", "fourth"}
		wantOrders := []int64{-10, 0, 10, 30}
		if !reflect.DeepEqual(gotNames, wantNames) || !reflect.DeepEqual(gotOrders, wantOrders) {
			t.Fatalf("got names=%v orders=%v, want names=%v orders=%v", gotNames, gotOrders, wantNames, wantOrders)
		}
	})

	t.Run("valid_container_names_accepted", func(t *testing.T) {
		validNames := []string{
			"a",
			"0",
			"a-1",
			"0-worker-9",
			strings.Repeat("x", 63),
		}
		for _, cname := range validNames {
			src := fmt.Sprintf(`@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers %q { order = 10, image = "img:1" }
}
`, cname)
			cfg, err := node.DecodeConfig("cname.lkal", []byte(src))
			if err != nil {
				t.Fatalf("valid container name %q rejected: %v", cname, err)
			}
			if cfg.Unit.Containers[0].Name != cname {
				t.Fatalf("name = %q, want %q", cfg.Unit.Containers[0].Name, cname)
			}
		}
	})

	t.Run("valid_cdi_device_names_accepted", func(t *testing.T) {
		validDevices := []string{
			"nvidia.com/gpu=all",
			"nvidia.com/gpu=0",
			"vendor.io/pci=0000:01:00.0",
			"a/b=0",
			"Vendor_1-a.b/Class_2-c.d=Dev_3-e.f:4",
		}
		quoted := make([]string, len(validDevices))
		for i, d := range validDevices {
			quoted[i] = fmt.Sprintf("%q", d)
		}
		src := fmt.Sprintf(`@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = [%s]
  }
}
`, strings.Join(quoted, ", "))
		cfg, err := node.DecodeConfig("cdi-valid.lkal", []byte(src))
		if err != nil {
			t.Fatalf("valid cdiDevices rejected: %v", err)
		}
		if !reflect.DeepEqual(cfg.Unit.Containers[0].CDIDevices, validDevices) {
			t.Fatalf("cdiDevices = %v, want %v", cfg.Unit.Containers[0].CDIDevices, validDevices)
		}
	})

	t.Run("max_32_containers_accepted", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("@lkal \"0.1\"\ncontainerd {}\ncni { ranges \"r0\" { subnet = \"10.88.0.0/24\" } }\nunit {\n  id = \"u32\"\n")
		for i := range node.MaxContainers {
			fmt.Fprintf(&b, "  containers \"c%d\" { order = %d, image = \"img:%d\" }\n", i, (i+1)*10, i)
		}
		b.WriteString("}\n")
		cfg, err := node.DecodeConfig("max32.lkal", []byte(b.String()))
		if err != nil {
			t.Fatalf("DecodeConfig 32 containers failed: %v", err)
		}
		if len(cfg.Unit.Containers) != node.MaxContainers || cfg.Unit.Lifecycle.ContainerCount != node.MaxContainers {
			t.Fatalf("got %d containers (lc=%d), want %d", len(cfg.Unit.Containers), cfg.Unit.Lifecycle.ContainerCount, node.MaxContainers)
		}
	})
}

func TestDecodeConfigRejectsInvalidInputs(t *testing.T) {
	var tooMany strings.Builder
	tooMany.WriteString("@lkal \"0.1\"\ncontainerd {}\ncni { ranges \"r0\" { subnet = \"10.88.0.0/24\" } }\nunit {\n  id = \"u33\"\n")
	for i := range node.MaxContainers + 1 {
		fmt.Fprintf(&tooMany, "  containers \"c%d\" { order = %d, image = \"img:%d\" }\n", i, (i+1)*10, i)
	}
	tooMany.WriteString("}\n")

	cases := []struct {
		name    string
		src     string
		wantErr string
		wantIs  error
	}{
		{
			name: "missing_ranges",
			src: `@lkal "0.1"
containerd {}
cni {}
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "ranges",
		},
		{
			name: "gateway_outside_subnet",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.89.0.1" } }
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "outside subnet",
		},
		{
			name: "backoff_max_less_than_base",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", backoffBaseMs = 5000, backoffMaxMs = 1000, containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "L504",
		},
		{
			name: "old_single_container_image_field_rejected",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", image = "img:1", containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "image",
		},
		{
			name: "old_single_container_command_field_rejected",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", command = ["/bin/sh"], containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "command",
		},
		{
			name: "old_single_container_args_field_rejected",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", args = ["-c", "true"], containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "args",
		},
		{
			name: "old_single_container_env_field_rejected",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", env { A = "1" }, containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "env",
		},
		{
			name: "old_single_container_mounts_field_rejected",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", mounts "m0" { source = "/tmp/a", destination = "/data" }, containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "mounts",
		},
		{
			name: "old_single_container_workingDir_field_rejected",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", workingDir = "/app", containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "workingDir",
		},
		{
			name: "missing_containers",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1" }`,
			wantErr: "containers",
		},
		{
			name: "empty_containers",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", containers {} }`,
			wantErr: "containers",
		},
		{
			name: "missing_container_order",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", containers "app" { image = "img:1" } }`,
			wantErr: "order",
		},
		{
			name: "duplicate_container_order",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "a" { order = 10, image = "img:1" }
  containers "b" { order = 10, image = "img:2" }
}`,
			wantErr: "order",
		},
		{
			name: "invalid_container_name_uppercase_underscore",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", containers "Bad_Name" { order = 10, image = "img:1" } }`,
			wantErr: "Bad_Name",
		},
		{
			name: "invalid_container_name_leading_dash",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", containers "-app" { order = 10, image = "img:1" } }`,
			wantErr: "-app",
		},
		{
			name: "invalid_container_name_trailing_dash",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", containers "app-" { order = 10, image = "img:1" } }`,
			wantErr: "app-",
		},
		{
			name: "invalid_container_name_dot",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", containers "app.1" { order = 10, image = "img:1" } }`,
			wantErr: "app.1",
		},
		{
			name: "invalid_container_name_64_bytes",
			src: fmt.Sprintf(`@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", containers %q { order = 10, image = "img:1" } }`, strings.Repeat("a", 64)),
			wantErr: "containers",
		},
		{
			name:    "too_many_containers_33",
			src:     tooMany.String(),
			wantErr: "containers",
		},
		{
			name: "unknown_runtime_class_against_default",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", runtimeClass = "kata", containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "unknown runtimeClass",
			wantIs:  node.ErrUnknownRuntimeClass,
		},
		{
			name: "explicit_runtimes_without_runc_rejects_default_runc",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
runtimes { kata = "io.containerd.kata.v2" }
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "unknown runtimeClass",
			wantIs:  node.ErrUnknownRuntimeClass,
		},
		{
			name: "explicit_runtimes_without_runc_rejects_explicit_runc",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
runtimes { kata = "io.containerd.kata.v2" }
unit { id = "u1", runtimeClass = "runc", containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "unknown runtimeClass",
			wantIs:  node.ErrUnknownRuntimeClass,
		},
		{
			name: "empty_runtimes_block_rejected",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
runtimes {}
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "runtimes",
		},
		{
			name: "relative_mount_destination",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    mounts "m0" { source = "/tmp/a", destination = "relative/path" }
  }
}`,
			wantErr: "clean absolute path",
		},
		{
			name: "root_mount_destination",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    mounts "m0" { source = "/tmp/a", destination = "/" }
  }
}`,
			wantErr: "must not be root",
		},
		{
			name: "unclean_mount_destination",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    mounts "m0" { source = "/tmp/a", destination = "/data/../etc" }
  }
}`,
			wantErr: "clean absolute path",
		},
		{
			name: "relative_bind_source",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    mounts "m0" { source = "rel/src", destination = "/data" }
  }
}`,
			wantErr: "clean absolute path for bind mount",
		},
		{
			name: "unclean_bind_source",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    mounts "m0" { source = "/tmp/../etc", destination = "/data" }
  }
}`,
			wantErr: "clean absolute path for bind mount",
		},
		{
			name: "relative_working_dir",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    workingDir = "app"
  }
}`,
			wantErr: "workingDir",
		},
		{
			name: "unclean_working_dir",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    workingDir = "/app/../root"
  }
}`,
			wantErr: "workingDir",
		},
		{
			name: "invalid_cdi_device_missing_slash",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = ["gpu=0"]
  }
}`,
			wantErr: "cdiDevices",
		},
		{
			name: "invalid_cdi_device_missing_equals",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = ["nvidia.com/gpu"]
  }
}`,
			wantErr: "cdiDevices",
		},
		{
			name: "invalid_cdi_device_empty_name",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = ["nvidia.com/gpu="]
  }
}`,
			wantErr: "cdiDevices",
		},
		{
			name: "invalid_cdi_device_leading_digit_vendor",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = ["1vendor/gpu=0"]
  }
}`,
			wantErr: "cdiDevices",
		},
		{
			name: "invalid_cdi_device_leading_digit_class",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = ["vendor/1gpu=0"]
  }
}`,
			wantErr: "cdiDevices",
		},
		{
			name: "invalid_cdi_device_trailing_punct_vendor",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = ["vendor./gpu=0"]
  }
}`,
			wantErr: "cdiDevices",
		},
		{
			name: "invalid_cdi_device_trailing_punct_class",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = ["vendor/gpu-=0"]
  }
}`,
			wantErr: "cdiDevices",
		},
		{
			name: "invalid_cdi_device_leading_colon_name",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = ["vendor/gpu=:0"]
  }
}`,
			wantErr: "cdiDevices",
		},
		{
			name: "invalid_cdi_device_trailing_colon_name",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = ["vendor/gpu=0:"]
  }
}`,
			wantErr: "cdiDevices",
		},
		{
			name: "invalid_cdi_device_extra_slash",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = ["vendor/sub/gpu=0"]
  }
}`,
			wantErr: "cdiDevices",
		},
		{
			name: "invalid_cdi_device_extra_equals",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = ["vendor/gpu=a=b"]
  }
}`,
			wantErr: "cdiDevices",
		},
		{
			name: "invalid_cdi_device_empty_vendor",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = ["/gpu=0"]
  }
}`,
			wantErr: "cdiDevices",
		},
		{
			name: "invalid_cdi_device_empty_class",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = ["vendor/=0"]
  }
}`,
			wantErr: "cdiDevices",
		},
		{
			name: "invalid_cdi_device_space_in_name",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = ["vendor/gpu=bad name"]
  }
}`,
			wantErr: "cdiDevices",
		},
		{
			name: "duplicate_cdi_devices",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    cdiDevices = ["nayutar.test/gpu=dev0", "nayutar.test/gpu=dev0"]
  }
}`,
			wantErr: "cdiDevices",
		},
		{
			name: "relative_cdi_spec_dir",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
cdi { specDirs = ["etc/cdi"] }
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "specDirs",
		},
		{
			name: "unclean_cdi_spec_dir",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
cdi { specDirs = ["/etc/../var/cdi"] }
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "specDirs",
		},
		{
			name: "trailing_slash_cdi_spec_dir",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
cdi { specDirs = ["/etc/cdi/"] }
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "specDirs",
		},
		{
			name: "empty_cdi_spec_dirs_list",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
cdi { specDirs = [] }
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "specDirs",
		},
		{
			name: "dotdot_unit_id",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "a..b", containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "..",
		},
		{
			name: "root_netns_dir",
			src: `@lkal "0.1"
containerd {}
cni { netnsDir = "/", ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "non-root",
		},
		{
			name: "invalid_unit_tenant",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", tenant = "Bad_Tenant", containers "app" { order = 10, image = "img:1" } }`,
			wantErr: "tenant",
		},
		{
			name: "relative_netpol_policy_file",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }
netpol { policyFile = "rel/policy.lkal" }`,
			wantErr: "policyFile",
		},
		{
			name: "relative_netpol_nft_bin",
			src: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }
netpol { policyFile = "/etc/nayutar/policy.lkal", nftBin = "nft" }`,
			wantErr: "nftBin",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := node.DecodeConfig(tc.name+".lkal", []byte(tc.src))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErr)
			}
			if tc.wantIs != nil && !errors.Is(err, tc.wantIs) {
				t.Fatalf("error %v does not match errors.Is(_, %v)", err, tc.wantIs)
			}
		})
	}
}

func TestDecodeConfigTenantBridgeAndNetpol(t *testing.T) {
	t.Run("tenant_selects_deterministic_bridge_when_bridge_omitted", func(t *testing.T) {
		src := `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit { id = "u1", tenant = "alpha", containers "app" { order = 10, image = "img:1" } }
netpol { policyFile = "/etc/nayutar/netpol.lkal" }
`
		cfg, err := node.DecodeConfig("tenant.lkal", []byte(src))
		if err != nil {
			t.Fatalf("DecodeConfig: %v", err)
		}
		if cfg.Unit.Tenant != "alpha" {
			t.Fatalf("tenant = %q, want alpha", cfg.Unit.Tenant)
		}
		if want := netpol.TenantBridgeName("alpha"); cfg.CNI.Bridge != want {
			t.Fatalf("bridge = %q, want %q", cfg.CNI.Bridge, want)
		}
		if cfg.Netpol == nil || cfg.Netpol.PolicyFile != "/etc/nayutar/netpol.lkal" || cfg.Netpol.NftBin != "/usr/sbin/nft" {
			t.Fatalf("unexpected netpol config: %+v", cfg.Netpol)
		}
	})

	cfgSrc := func(bridge, tenant, np string) string {
		b := ""
		if bridge != "" {
			b = `bridge = "` + bridge + `", `
		}
		tn := ""
		if tenant != "" {
			tn = `, tenant = "` + tenant + `"`
		}
		return `@lkal "0.1"
containerd {}
cni { ` + b + `ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit { id = "u1"` + tn + `, containers "app" { order = 10, image = "img:1" } }
` + np
	}
	const np = `netpol { policyFile = "/etc/nayutar/netpol.lkal" }`

	t.Run("explicit_bridge_equal_to_tenant_bridge_accepted", func(t *testing.T) {
		want := netpol.TenantBridgeName("alpha")
		cfg, err := node.DecodeConfig("t.lkal", []byte(cfgSrc(want, "alpha", np)))
		if err != nil {
			t.Fatalf("DecodeConfig: %v", err)
		}
		if cfg.CNI.Bridge != want {
			t.Fatalf("bridge = %q, want %q", cfg.CNI.Bridge, want)
		}
	})

	rejected := []struct {
		name, src, wantErr string
	}{
		{"tenant_without_netpol", cfgSrc("", "alpha", ""), "requires a netpol block"},
		{"tenant_without_netpol_explicit_bridge", cfgSrc(netpol.TenantBridgeName("alpha"), "alpha", ""), "requires a netpol block"},
		{"tenant_with_custom_bridge", cfgSrc("custom0", "alpha", np), "must equal the tenant bridge"},
		{"tenant_with_other_tenant_bridge", cfgSrc(netpol.TenantBridgeName("beta"), "alpha", np), "must equal the tenant bridge"},
		{"tenant_with_default_bridge", cfgSrc("cni0", "alpha", np), "must equal the tenant bridge"},
		{"untenanted_with_tenant_bridge", cfgSrc(netpol.TenantBridgeName("alpha"), "", np), "reserved"},
		{"untenanted_with_tenant_bridge_no_netpol", cfgSrc(netpol.TenantBridgePrefix+"x", "", ""), "reserved"},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			_, err := node.DecodeConfig("t.lkal", []byte(tc.src))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}

	t.Run("untenanted_custom_and_default_bridge_accepted", func(t *testing.T) {
		for _, br := range []string{"", "custom0"} {
			cfg, err := node.DecodeConfig("t.lkal", []byte(cfgSrc(br, "", "")))
			if err != nil {
				t.Fatalf("bridge %q: %v", br, err)
			}
			if br != "" && cfg.CNI.Bridge != br {
				t.Fatalf("bridge = %q, want %q", cfg.CNI.Bridge, br)
			}
			if netpol.IsTenantBridgeName(cfg.CNI.Bridge) {
				t.Fatalf("default bridge %q is in the tenant namespace", cfg.CNI.Bridge)
			}
		}
	})
}

func TestDecodeConfigDeviceCatalogAndCDIGrammarAgreement(t *testing.T) {
	t.Run("valid_device_catalog_decoded", func(t *testing.T) {
		src := `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }
deviceCatalog {
  gpu-0 { class = "gpu-h100", cdiName = "nvidia.com/gpu=0" }
  gpu-1 { class = "gpu-h100", cdiName = "nvidia.com/gpu=0:1" }
  acc-0 { class = "fpga", cdiName = "a/b=0" }
}
`
		cfg, err := node.DecodeConfig("cat.lkal", []byte(src))
		if err != nil {
			t.Fatalf("DecodeConfig: %v", err)
		}
		want := map[string]node.DeviceCatalogEntry{
			"gpu-0": {Class: "gpu-h100", CDIName: "nvidia.com/gpu=0"},
			"gpu-1": {Class: "gpu-h100", CDIName: "nvidia.com/gpu=0:1"},
			"acc-0": {Class: "fpga", CDIName: "a/b=0"},
		}
		if !reflect.DeepEqual(cfg.DeviceCatalog, want) {
			t.Fatalf("DeviceCatalog = %+v, want %+v", cfg.DeviceCatalog, want)
		}
	})

	t.Run("omitted_device_catalog_is_nil", func(t *testing.T) {
		src := `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }
`
		cfg, err := node.DecodeConfig("nocat.lkal", []byte(src))
		if err != nil {
			t.Fatalf("DecodeConfig: %v", err)
		}
		if cfg.DeviceCatalog != nil {
			t.Fatalf("DeviceCatalog = %+v, want nil", cfg.DeviceCatalog)
		}
	})

	t.Run("duplicate_cdiName_and_empty_catalog_rejected", func(t *testing.T) {
		badCatalogs := []struct {
			name    string
			block   string
			wantErr string
		}{
			{
				name:    "empty_deviceCatalog",
				block:   `deviceCatalog {}`,
				wantErr: "deviceCatalog",
			},
			{
				name: "duplicate_cdiName",
				block: `deviceCatalog {
  gpu-0 { class = "gpu-h100", cdiName = "nvidia.com/gpu=0" }
  gpu-1 { class = "gpu-h100", cdiName = "nvidia.com/gpu=0" }
}`,
				wantErr: "L509",
			},
			{
				name: "invalid_cdiName_pattern",
				block: `deviceCatalog {
  gpu-0 { class = "gpu-h100", cdiName = "not-a-cdi-name" }
}`,
				wantErr: "L505",
			},
			{
				name: "invalid_class_with_slash",
				block: `deviceCatalog {
  gpu-0 { class = "nvidia.com/gpu", cdiName = "nvidia.com/gpu=0" }
}`,
				wantErr: "L505",
			},
			{
				name: "invalid_key_uppercase",
				block: `deviceCatalog {
  GPU0 { class = "gpu-h100", cdiName = "nvidia.com/gpu=0" }
}`,
				wantErr: "L510",
			},
		}
		for _, tc := range badCatalogs {
			t.Run(tc.name, func(t *testing.T) {
				src := `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }
` + tc.block
				_, err := node.DecodeConfig(tc.name+".lkal", []byte(src))
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
				}
			})
		}
	})

	t.Run("cdiName_schema_and_IsQualifiedCDIDevice_agree_both_ways", func(t *testing.T) {
		maxValid := "a/b=" + strings.Repeat("x", 249)
		overMax := "a/b=" + strings.Repeat("x", 250)
		candidates := []struct {
			name    string
			cdiName string
			want    bool
		}{
			{"one_char_vendor_and_class", "a/b=0", true},
			{"one_char_vendor_multi_class", "a/gpu=0", true},
			{"multi_vendor_one_char_class", "nvidia.com/g=0", true},
			{"uppercase_one_char_vendor_class", "Z/Y=z", true},
			{"two_char_vendor_class_name", "ab/cd=ef", true},
			{"standard_gpu", "nvidia.com/gpu=0", true},
			{"pci_colon_name", "vendor.io/pci=0000:01:00.0", true},
			{"punct_middle", "Vendor_1-a.b/Class_2-c.d=Dev_3-e.f:4", true},
			{"max_253_bytes", maxValid, true},
			{"over_253_bytes", overMax, false},
			{"empty", "", false},
			{"too_short_no_name", "a/b=", false},
			{"leading_digit_one_char_vendor", "1/b=0", false},
			{"leading_digit_one_char_class", "a/1=0", false},
			{"leading_digit_vendor", "1vendor/gpu=0", false},
			{"leading_digit_class", "vendor/1gpu=0", false},
			{"trailing_dot_vendor", "a./b=0", false},
			{"trailing_dash_class", "a/b-=0", false},
			{"leading_dash_vendor", "-/b=0", false},
			{"leading_dash_class", "a/-=0", false},
			{"leading_colon_name", "a/b=:0", false},
			{"trailing_colon_name", "a/b=0:", false},
			{"punct_only_name", "a/b=-", false},
			{"missing_slash", "gpu=0", false},
			{"missing_equals", "nvidia.com/gpu", false},
			{"extra_slash", "a/b/c=0", false},
			{"extra_equals", "a/b=c=d", false},
			{"space_in_name", "a/b=c d", false},
		}
		for _, tc := range candidates {
			t.Run(tc.name, func(t *testing.T) {
				gotGo := node.IsQualifiedCDIDevice(tc.cdiName)
				if gotGo != tc.want {
					t.Fatalf("IsQualifiedCDIDevice(%q) = %v, want %v", tc.cdiName, gotGo, tc.want)
				}
				src := fmt.Sprintf(`@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }
deviceCatalog {
  d0 { class = "gpu", cdiName = %q }
}
`, tc.cdiName)
				_, err := node.DecodeConfig("agree.lkal", []byte(src))
				gotSchema := err == nil
				if gotSchema != tc.want {
					t.Fatalf("DecodeConfig(deviceCatalog cdiName=%q) accepted=%v (err=%v), want %v", tc.cdiName, gotSchema, err, tc.want)
				}
				if gotSchema != gotGo {
					t.Fatalf("disagreement for %q: schema=%v, IsQualifiedCDIDevice=%v", tc.cdiName, gotSchema, gotGo)
				}
			})
		}
	})
}
