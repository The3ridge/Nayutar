package containerd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/containers"
	"github.com/containerd/containerd/v2/pkg/oci"
	"github.com/opencontainers/runtime-spec/specs-go"
	"tags.cncf.io/container-device-interface/pkg/cdi"
)

func TestConfigDefaults(t *testing.T) {
	cfg := (Config{}).withDefaults()
	wantRuntimes := map[string]string{
		node.DefaultRuntimeClass: node.DefaultRuntimeShim,
	}
	if cfg.Address != DefaultAddress ||
		cfg.Namespace != DefaultNamespace ||
		cfg.Snapshotter != DefaultSnapshotter ||
		!reflect.DeepEqual(cfg.Runtimes, wantRuntimes) ||
		cfg.CleanupTimeout <= 0 ||
		cfg.IOCreator == nil {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestConfigValidationRejectsInvalidRuntimesAndCDIDirs(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
	}{
		{"empty_non_nil_runtimes", Config{Runtimes: map[string]string{}}},
		{"empty_runtime_value", Config{Runtimes: map[string]string{"runc": ""}}},
		{"empty_runtime_key", Config{Runtimes: map[string]string{"": node.DefaultRuntimeShim}}},
		{"empty_cdi_spec_dir", Config{CDISpecDirs: []string{""}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.cfg); err == nil {
				t.Fatalf("New(%+v) succeeded, want error", tc.cfg)
			}
			if _, err := NewWithClient((*client.Client)(nil), tc.cfg); err == nil {
				t.Fatalf("NewWithClient(%+v) succeeded, want error", tc.cfg)
			}
		})
	}
}

func TestCreateContainerRejectsUnknownRuntimeBeforeRPC(t *testing.T) {
	t.Run("default_allowlist_rejects_unknown_and_empty", func(t *testing.T) {
		a, err := NewWithClient((*client.Client)(nil), Config{})
		if err != nil {
			t.Fatalf("NewWithClient: %v", err)
		}
		for _, rc := range []string{"", "kata"} {
			err := a.CreateContainer(context.Background(), node.ContainerSpec{
				ID:           node.ContainerID("u1", "app"),
				UnitID:       "u1",
				Name:         "app",
				RuntimeClass: rc,
				Image:        "oci.local/app:v1",
			})
			if !errors.Is(err, node.ErrUnknownRuntimeClass) {
				t.Fatalf("runtimeClass=%q err = %v, want ErrUnknownRuntimeClass", rc, err)
			}
		}
	})

	t.Run("custom_allowlist_without_runc_rejects_runc", func(t *testing.T) {
		a, err := NewWithClient((*client.Client)(nil), Config{
			Runtimes: map[string]string{"kata": "io.containerd.kata.v2"},
		})
		if err != nil {
			t.Fatalf("NewWithClient: %v", err)
		}
		err = a.CreateContainer(context.Background(), node.ContainerSpec{
			ID:           node.ContainerID("u1", "app"),
			UnitID:       "u1",
			Name:         "app",
			RuntimeClass: node.DefaultRuntimeClass,
			Image:        "oci.local/app:v1",
		})
		if !errors.Is(err, node.ErrUnknownRuntimeClass) {
			t.Fatalf("err = %v, want ErrUnknownRuntimeClass", err)
		}
	})
}

func effectiveEnv(env []string, key string) (string, bool) {
	prefix := key + "="
	var val string
	var found bool
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			val = entry[len(prefix):]
			found = true
		}
	}
	return val, found
}

func applySpecOptsWithoutImage(t *testing.T, cid string, opts []oci.SpecOpts) (oci.Spec, error) {
	t.Helper()
	var ociSpec oci.Spec
	ociSpec.Process = &specs.Process{}
	ociSpec.Linux = &specs.Linux{
		Namespaces: []specs.LinuxNamespace{
			{Type: specs.PIDNamespace},
			{Type: specs.NetworkNamespace},
		},
	}
	for _, opt := range opts[1:] {
		if err := opt(context.Background(), nil, &containers.Container{ID: cid}, &ociSpec); err != nil {
			return ociSpec, err
		}
	}
	return ociSpec, nil
}

func TestBuildSpecOptsAppliesArgsEnvMountsNetnsAndGroupAnnotation(t *testing.T) {
	cid := node.ContainerID("u1", "app")
	spec := node.ContainerSpec{
		ID:           cid,
		UnitID:       "u1",
		Name:         "app",
		RuntimeClass: node.DefaultRuntimeClass,
		Image:        "oci.local/app:v1",
		Command:      []string{"/bin/probe"},
		Args:         []string{"--once"},
		Env:          []string{"A=1", "B=2"},
		WorkingDir:   "/work",
		NetnsPath:    "/run/netns/u1",
		Mounts: []node.Mount{
			{Source: "/host/data", Destination: "/data", Options: []string{"rbind", "ro"}},
		},
	}

	opts := BuildSpecOpts(nil, spec, node.DefaultRuntimeShim)
	ociSpec, err := applySpecOptsWithoutImage(t, cid, opts)
	if err != nil {
		t.Fatalf("apply spec opts: %v", err)
	}

	if !reflect.DeepEqual(ociSpec.Process.Args, []string{"/bin/probe", "--once"}) {
		t.Fatalf("args = %v", ociSpec.Process.Args)
	}
	if !slices.Contains(ociSpec.Process.Env, "A=1") || !slices.Contains(ociSpec.Process.Env, "B=2") {
		t.Fatalf("env = %v", ociSpec.Process.Env)
	}
	if ociSpec.Process.Cwd != "/work" {
		t.Fatalf("cwd = %q", ociSpec.Process.Cwd)
	}
	if len(ociSpec.Mounts) != 1 || ociSpec.Mounts[0].Type != "bind" || ociSpec.Mounts[0].Destination != "/data" {
		t.Fatalf("mounts = %+v", ociSpec.Mounts)
	}

	netCount := 0
	var netPath string
	for _, ns := range ociSpec.Linux.Namespaces {
		if ns.Type == specs.NetworkNamespace {
			netCount++
			netPath = ns.Path
		}
	}
	if netCount != 1 || netPath != "/run/netns/u1" {
		t.Fatalf("expected single replaced network namespace with /run/netns/u1, got count=%d path=%q", netCount, netPath)
	}
	if got := ociSpec.Annotations[runcV2GroupAnnotation]; got != "u1" {
		t.Fatalf("annotation %s = %q, want %q", runcV2GroupAnnotation, got, "u1")
	}

	t.Run("non_runc_shim_omits_runc_group_annotation", func(t *testing.T) {
		nonRuncOpts := BuildSpecOpts(nil, spec, "io.containerd.kata.v2")
		got, err := applySpecOptsWithoutImage(t, cid, nonRuncOpts)
		if err != nil {
			t.Fatalf("apply spec opts: %v", err)
		}
		if _, ok := got.Annotations[runcV2GroupAnnotation]; ok {
			t.Fatalf("unexpected %s annotation for non-runc shim: %+v", runcV2GroupAnnotation, got.Annotations)
		}
	})

	t.Run("empty_unit_id_omits_runc_group_annotation", func(t *testing.T) {
		noUnit := spec
		noUnit.UnitID = ""
		noUnitOpts := BuildSpecOpts(nil, noUnit, node.DefaultRuntimeShim)
		got, err := applySpecOptsWithoutImage(t, cid, noUnitOpts)
		if err != nil {
			t.Fatalf("apply spec opts: %v", err)
		}
		if _, ok := got.Annotations[runcV2GroupAnnotation]; ok {
			t.Fatalf("unexpected %s annotation when UnitID is empty: %+v", runcV2GroupAnnotation, got.Annotations)
		}
	})

	// Compile-time check that *Adapter satisfies node.Runtime.
	a, err := NewWithClient((*client.Client)(nil), Config{})
	if err != nil {
		t.Fatalf("NewWithClient: %v", err)
	}
	var _ node.Runtime = a
}

func TestBuildSpecOptsCDIDeviceOrderContract(t *testing.T) {
	specDir := t.TempDir()
	// Stop the CDI fsnotify watcher before t.TempDir removes specDir.
	t.Cleanup(func() {
		_ = cdi.Configure(cdi.WithAutoRefresh(false), cdi.WithSpecDirs(cdi.DefaultSpecDirs...))
	})

	const fakeCDISpecJSON = `{
  "cdiVersion": "0.6.0",
  "kind": "nayutar.test/gpu",
  "devices": [
    {
      "name": "dev0",
      "containerEdits": {
        "env": [
          "CDI_GPU_DEVICE=dev0",
          "CDI_SHARED_KEY=from-cdi"
        ],
        "mounts": [
          {
            "hostPath": "/var/cdi/dev0",
            "containerPath": "/dev/nayutar-gpu0",
            "type": "none",
            "options": ["bind", "ro"]
          }
        ],
        "hooks": [
          {
            "hookName": "createRuntime",
            "path": "/usr/bin/nayutar-cdi-hook",
            "args": ["nayutar-cdi-hook", "--dev=dev0"]
          }
        ]
      }
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(specDir, "nayutar-gpu.json"), []byte(fakeCDISpecJSON), 0o600); err != nil {
		t.Fatalf("write fake CDI spec: %v", err)
	}

	if _, err := NewWithClient((*client.Client)(nil), Config{CDISpecDirs: []string{specDir}}); err != nil {
		t.Fatalf("NewWithClient with CDISpecDirs: %v", err)
	}

	cid := node.ContainerID("u-cdi", "gpu-worker")
	spec := node.ContainerSpec{
		ID:           cid,
		UnitID:       "u-cdi",
		Name:         "gpu-worker",
		RuntimeClass: node.DefaultRuntimeClass,
		Image:        "oci.local/worker:v1",
		Command:      []string{"/bin/worker"},
		Env:          []string{"APP_ENV=from-container", "CDI_SHARED_KEY=from-container"},
		WorkingDir:   "/work",
		NetnsPath:    "/run/netns/u-cdi",
		Mounts: []node.Mount{
			{Source: "/host/data", Destination: "/data", Options: []string{"rbind", "ro"}},
		},
		CDIDevices: []string{"nayutar.test/gpu=dev0"},
	}

	opts := BuildSpecOpts(nil, spec, node.DefaultRuntimeShim)
	ociSpec, err := applySpecOptsWithoutImage(t, cid, opts)
	if err != nil {
		t.Fatalf("apply spec opts with CDI device: %v", err)
	}

	if got, ok := effectiveEnv(ociSpec.Process.Env, "APP_ENV"); !ok || got != "from-container" {
		t.Fatalf("container env APP_ENV = %q (ok=%v), want from-container; env=%v", got, ok, ociSpec.Process.Env)
	}
	if got, ok := effectiveEnv(ociSpec.Process.Env, "CDI_GPU_DEVICE"); !ok || got != "dev0" {
		t.Fatalf("CDI env CDI_GPU_DEVICE = %q (ok=%v), want dev0; env=%v", got, ok, ociSpec.Process.Env)
	}
	if got, ok := effectiveEnv(ociSpec.Process.Env, "CDI_SHARED_KEY"); !ok || got != "from-cdi" {
		t.Fatalf("CDI env CDI_SHARED_KEY = %q (ok=%v), want from-cdi; env=%v", got, ok, ociSpec.Process.Env)
	}
	if ociSpec.Process.Cwd != "/work" {
		t.Fatalf("cwd = %q, want /work", ociSpec.Process.Cwd)
	}

	var hasContainerMount, hasCDIMount bool
	for _, m := range ociSpec.Mounts {
		if m.Destination == "/data" && m.Source == "/host/data" {
			hasContainerMount = true
		}
		if m.Destination == "/dev/nayutar-gpu0" && m.Source == "/var/cdi/dev0" {
			hasCDIMount = true
		}
	}
	if !hasContainerMount || !hasCDIMount {
		t.Fatalf("mounts missing expected entries (container=%v, cdi=%v): %+v", hasContainerMount, hasCDIMount, ociSpec.Mounts)
	}

	var hasCDIHook bool
	if ociSpec.Hooks != nil {
		for _, h := range ociSpec.Hooks.CreateRuntime {
			if h.Path == "/usr/bin/nayutar-cdi-hook" && reflect.DeepEqual(h.Args, []string{"nayutar-cdi-hook", "--dev=dev0"}) {
				hasCDIHook = true
			}
		}
	}
	if !hasCDIHook {
		t.Fatalf("CDI createRuntime hook missing: %+v", ociSpec.Hooks)
	}
	if got := ociSpec.Annotations[runcV2GroupAnnotation]; got != "u-cdi" {
		t.Fatalf("annotation %s = %q, want %q", runcV2GroupAnnotation, got, "u-cdi")
	}

	t.Run("unresolved_device_returns_ErrCDIDeviceUnresolved", func(t *testing.T) {
		badSpec := spec
		badSpec.CDIDevices = []string{"nayutar.test/gpu=missing"}
		badOpts := BuildSpecOpts(nil, badSpec, node.DefaultRuntimeShim)
		_, err := applySpecOptsWithoutImage(t, cid, badOpts)
		if !errors.Is(err, node.ErrCDIDeviceUnresolved) {
			t.Fatalf("err = %v, want errors.Is(err, node.ErrCDIDeviceUnresolved)", err)
		}
	})
}

func TestCreateContainerPrechecksCDIDevicesBeforeSnapshot(t *testing.T) {
	specDir := t.TempDir()
	// Stop the CDI fsnotify watcher before t.TempDir removes specDir.
	t.Cleanup(func() {
		_ = cdi.Configure(cdi.WithAutoRefresh(false), cdi.WithSpecDirs(cdi.DefaultSpecDirs...))
	})

	const specJSON = `{
  "cdiVersion": "0.6.0",
  "kind": "nayutar.test/gpu",
  "devices": [
    {
      "name": "dev0",
      "containerEdits": {
        "env": ["CDI_GPU_DEVICE=dev0"]
      }
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(specDir, "nayutar-gpu.json"), []byte(specJSON), 0o600); err != nil {
		t.Fatalf("write fake CDI spec: %v", err)
	}

	a, err := NewWithClient((*client.Client)(nil), Config{CDISpecDirs: []string{specDir}})
	if err != nil {
		t.Fatalf("NewWithClient: %v", err)
	}

	baseSpec := node.ContainerSpec{
		ID:           node.ContainerID("u-cdi-pre", "worker"),
		UnitID:       "u-cdi-pre",
		Name:         "worker",
		RuntimeClass: node.DefaultRuntimeClass,
		Image:        "oci.local/worker:v1",
	}

	t.Run("unknown_device_fails_before_snapshot_step", func(t *testing.T) {
		snapshotStepCalled := false
		a.createContainerFn = func(_ context.Context, _ node.ContainerSpec, _ string) error {
			snapshotStepCalled = true
			return nil
		}
		badSpec := baseSpec
		badSpec.CDIDevices = []string{"nayutar.test/gpu=missing"}
		err := a.CreateContainer(context.Background(), badSpec)
		if !errors.Is(err, node.ErrCDIDeviceUnresolved) {
			t.Fatalf("err = %v, want ErrCDIDeviceUnresolved", err)
		}
		if snapshotStepCalled {
			t.Fatal("snapshot/container creation step ran despite unresolved CDI device")
		}
		if got := a.snapSeq.Load(); got != 0 {
			t.Fatalf("snapSeq = %d, want 0", got)
		}
	})

	t.Run("mixed_known_and_unknown_fails_before_snapshot_step", func(t *testing.T) {
		snapshotStepCalled := false
		a.createContainerFn = func(_ context.Context, _ node.ContainerSpec, _ string) error {
			snapshotStepCalled = true
			return nil
		}
		badSpec := baseSpec
		badSpec.CDIDevices = []string{"nayutar.test/gpu=dev0", "nayutar.test/gpu=missing"}
		err := a.CreateContainer(context.Background(), badSpec)
		if !errors.Is(err, node.ErrCDIDeviceUnresolved) {
			t.Fatalf("err = %v, want ErrCDIDeviceUnresolved", err)
		}
		if !strings.Contains(err.Error(), "nayutar.test/gpu=missing") {
			t.Fatalf("err = %v, want unresolved device name in message", err)
		}
		if snapshotStepCalled {
			t.Fatal("snapshot/container creation step ran despite unresolved CDI device")
		}
	})

	t.Run("known_device_proceeds_to_snapshot_step", func(t *testing.T) {
		snapshotStepCalled := false
		a.createContainerFn = func(_ context.Context, _ node.ContainerSpec, _ string) error {
			snapshotStepCalled = true
			return nil
		}
		goodSpec := baseSpec
		goodSpec.CDIDevices = []string{"nayutar.test/gpu=dev0"}
		if err := a.CreateContainer(context.Background(), goodSpec); err != nil {
			t.Fatalf("CreateContainer with known CDI device failed: %v", err)
		}
		if !snapshotStepCalled {
			t.Fatal("expected known CDI device to proceed to snapshot/container creation step")
		}
	})

	t.Run("no_cdi_devices_proceeds_to_snapshot_step", func(t *testing.T) {
		snapshotStepCalled := false
		a.createContainerFn = func(_ context.Context, _ node.ContainerSpec, _ string) error {
			snapshotStepCalled = true
			return nil
		}
		if err := a.CreateContainer(context.Background(), baseSpec); err != nil {
			t.Fatalf("CreateContainer without CDI devices failed: %v", err)
		}
		if !snapshotStepCalled {
			t.Fatal("expected empty CDI devices to proceed to snapshot/container creation step")
		}
	})

	t.Run("unknown_device_with_nil_client_returns_error_before_lease_rpc", func(t *testing.T) {
		nilClientAdapter, err := NewWithClient((*client.Client)(nil), Config{CDISpecDirs: []string{specDir}})
		if err != nil {
			t.Fatalf("NewWithClient: %v", err)
		}
		badSpec := baseSpec
		badSpec.CDIDevices = []string{"nayutar.test/gpu=missing"}
		err = nilClientAdapter.CreateContainer(context.Background(), badSpec)
		if !errors.Is(err, node.ErrCDIDeviceUnresolved) {
			t.Fatalf("err = %v, want ErrCDIDeviceUnresolved", err)
		}
	})
}
