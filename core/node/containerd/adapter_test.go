package containerd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/sim"
	introspectionapi "github.com/containerd/containerd/api/services/introspection/v1"
	"github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/containers"
	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/core/images"
	"github.com/containerd/containerd/v2/core/introspection"
	"github.com/containerd/containerd/v2/core/leases"
	"github.com/containerd/containerd/v2/core/mount"
	"github.com/containerd/containerd/v2/core/snapshots"
	"github.com/containerd/containerd/v2/pkg/cio"
	"github.com/containerd/containerd/v2/pkg/namespaces"
	"github.com/containerd/containerd/v2/pkg/oci"
	"github.com/containerd/errdefs"
	"github.com/opencontainers/go-digest"
	imagebase "github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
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
		cfg.IOCreator == nil ||
		cfg.DeleteTaskMaxRetries != lifecycle.DefaultDeleteTaskMaxRetries ||
		cfg.DeleteTaskBackoffBaseMs != lifecycle.DefaultDeleteTaskBackoffBaseMs ||
		cfg.DeleteTaskBackoffMaxMs != lifecycle.DefaultDeleteTaskBackoffMaxMs {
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
		{"negative_delete_task_retries", Config{DeleteTaskMaxRetries: -1}},
		{"negative_delete_task_base", Config{DeleteTaskBackoffBaseMs: -1}},
		{"negative_delete_task_max", Config{DeleteTaskBackoffMaxMs: -1}},
		{"delete_task_max_lt_base", Config{DeleteTaskBackoffBaseMs: 500, DeleteTaskBackoffMaxMs: 200}},
		{"delete_task_base_gt_default_max", Config{DeleteTaskBackoffBaseMs: 2000}},
		{"delete_task_max_lt_default_base", Config{DeleteTaskBackoffMaxMs: 50}},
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
			{Source: "/host/data", Destination: "/data", Type: "bind", Options: []string{"bind", "rprivate", "nosuid", "nodev", "noexec", "ro"}},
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
			{Source: "/host/data", Destination: "/data", Type: "bind", Options: []string{"bind", "rprivate", "nosuid", "nodev", "noexec", "ro"}},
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

type fakeTask struct {
	client.Task
	id string

	mu          sync.Mutex
	waitFn      func(context.Context) (<-chan client.ExitStatus, error)
	startFn     func(context.Context) error
	deleteFn    func(context.Context, ...client.ProcessDeleteOpts) (*client.ExitStatus, error)
	killFn      func(context.Context, syscall.Signal, ...client.KillOpts) error
	deleteCalls int
	deleteOpts  int
}

func (f *fakeTask) ID() string { return f.id }

func (f *fakeTask) Wait(ctx context.Context) (<-chan client.ExitStatus, error) {
	if f.waitFn != nil {
		return f.waitFn(ctx)
	}
	return make(chan client.ExitStatus, 1), nil
}

func (f *fakeTask) Start(ctx context.Context) error {
	if f.startFn != nil {
		return f.startFn(ctx)
	}
	return nil
}

func (f *fakeTask) Delete(ctx context.Context, opts ...client.ProcessDeleteOpts) (*client.ExitStatus, error) {
	f.mu.Lock()
	f.deleteCalls++
	f.deleteOpts = len(opts)
	fn := f.deleteFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, opts...)
	}
	return nil, nil
}

func (f *fakeTask) Kill(ctx context.Context, sig syscall.Signal, opts ...client.KillOpts) error {
	if f.killFn != nil {
		return f.killFn(ctx, sig, opts...)
	}
	return nil
}

type fakeContainer struct {
	client.Container
	id string

	mu          sync.Mutex
	labels      map[string]string
	labelsErr   error
	task        client.Task
	taskErr     error
	newTaskFn   func(context.Context, cio.Creator, ...client.NewTaskOpts) (client.Task, error)
	deleteFn    func(context.Context, ...client.DeleteOpts) error
	taskCalls   int
	deleteCalls int
	deleteOpts  int
}

func (f *fakeContainer) ID() string { return f.id }

func (f *fakeContainer) Labels(_ context.Context) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.labelsErr != nil {
		return nil, f.labelsErr
	}
	return f.labels, nil
}

func (f *fakeContainer) Task(_ context.Context, _ cio.Attach) (client.Task, error) {
	f.mu.Lock()
	f.taskCalls++
	tk, err := f.task, f.taskErr
	f.mu.Unlock()
	return tk, err
}

func (f *fakeContainer) NewTask(ctx context.Context, ioCreate cio.Creator, opts ...client.NewTaskOpts) (client.Task, error) {
	if f.newTaskFn != nil {
		return f.newTaskFn(ctx, ioCreate, opts...)
	}
	return f.task, nil
}

func (f *fakeContainer) Delete(ctx context.Context, opts ...client.DeleteOpts) error {
	f.mu.Lock()
	f.deleteCalls++
	f.deleteOpts = len(opts)
	fn := f.deleteFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, opts...)
	}
	return nil
}

func TestContainerLabelsSetAcrossAllRuntimes(t *testing.T) {
	got := ContainerLabels(node.ContainerSpec{ID: "c1", UnitID: "u-kata", RuntimeClass: "kata"})
	want := map[string]string{
		LabelManagedBy: ManagedByValue,
		LabelUnitID:    "u-kata",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ContainerLabels = %v, want %v", got, want)
	}
	gotEmpty := ContainerLabels(node.ContainerSpec{ID: "c2"})
	wantEmpty := map[string]string{
		LabelManagedBy: ManagedByValue,
	}
	if !reflect.DeepEqual(gotEmpty, wantEmpty) {
		t.Fatalf("ContainerLabels(empty unit) = %v, want %v", gotEmpty, wantEmpty)
	}
}

func TestDeleteTaskTrackingRetentionAndNotFoundIdempotency(t *testing.T) {
	t.Run("retains_cached_task_on_error_and_clears_on_success", func(t *testing.T) {
		a, err := NewWithClient((*client.Client)(nil), Config{Clock: node.RealClock()})
		if err != nil {
			t.Fatalf("NewWithClient: %v", err)
		}
		transientErr := errors.New("shim busy")
		failNext := true
		tk := &fakeTask{
			id: "cid-1",
			deleteFn: func(_ context.Context, _ ...client.ProcessDeleteOpts) (*client.ExitStatus, error) {
				if failNext {
					failNext = false
					return nil, transientErr
				}
				return nil, nil
			},
		}
		loadCalls := 0
		a.loadContainerFn = func(_ context.Context, _ string) (client.Container, error) {
			loadCalls++
			return nil, errors.New("unexpected LoadContainer fallback")
		}
		a.tasks["cid-1"] = tk

		err = a.DeleteTask(context.Background(), "cid-1")
		if !errors.Is(err, transientErr) {
			t.Fatalf("first DeleteTask err = %v, want transientErr", err)
		}
		if _, ok := a.tasks["cid-1"]; !ok {
			t.Fatal("a.tasks[cid-1] was dropped despite non-NotFound DeleteTask failure")
		}
		if err := a.DeleteTask(context.Background(), "cid-1"); err != nil {
			t.Fatalf("second DeleteTask err = %v, want nil", err)
		}
		if _, ok := a.tasks["cid-1"]; ok {
			t.Fatal("a.tasks[cid-1] was not removed after successful DeleteTask")
		}
		if loadCalls != 0 || tk.deleteCalls != 2 || tk.deleteOpts != 1 {
			t.Fatalf("loadCalls=%d deleteCalls=%d deleteOpts=%d, want 0/2/1", loadCalls, tk.deleteCalls, tk.deleteOpts)
		}
	})

	t.Run("caches_fallback_task_on_error_and_clears_on_not_found", func(t *testing.T) {
		a, err := NewWithClient((*client.Client)(nil), Config{Clock: node.RealClock()})
		if err != nil {
			t.Fatalf("NewWithClient: %v", err)
		}
		transientErr := errors.New("failed precondition")
		call := 0
		tk := &fakeTask{
			id: "cid-fb",
			deleteFn: func(_ context.Context, _ ...client.ProcessDeleteOpts) (*client.ExitStatus, error) {
				call++
				if call == 1 {
					return nil, transientErr
				}
				return nil, errdefs.ErrNotFound
			},
		}
		ctr := &fakeContainer{id: "cid-fb", task: tk}
		loadCalls := 0
		a.loadContainerFn = func(_ context.Context, id string) (client.Container, error) {
			loadCalls++
			if id != "cid-fb" {
				return nil, errdefs.ErrNotFound
			}
			return ctr, nil
		}

		if err := a.DeleteTask(context.Background(), "cid-fb"); !errors.Is(err, transientErr) {
			t.Fatalf("first DeleteTask err = %v, want transientErr", err)
		}
		if a.tasks["cid-fb"] != tk {
			t.Fatal("fallback-loaded task was not retained in a.tasks after error")
		}
		if err := a.DeleteTask(context.Background(), "cid-fb"); err != nil {
			t.Fatalf("second DeleteTask (NotFound) err = %v, want nil", err)
		}
		if _, ok := a.tasks["cid-fb"]; ok {
			t.Fatal("a.tasks[cid-fb] was not cleared on task.Delete NotFound")
		}
		if loadCalls != 1 || ctr.taskCalls != 1 || tk.deleteCalls != 2 {
			t.Fatalf("loadCalls=%d taskCalls=%d deleteCalls=%d, want 1/1/2", loadCalls, ctr.taskCalls, tk.deleteCalls)
		}
	})

	t.Run("not_found_from_load_container_and_ctr_task_is_idempotent", func(t *testing.T) {
		a, err := NewWithClient((*client.Client)(nil), Config{Clock: node.RealClock()})
		if err != nil {
			t.Fatalf("NewWithClient: %v", err)
		}
		a.loadContainerFn = func(_ context.Context, id string) (client.Container, error) {
			if id == "missing-ctr" {
				return nil, errdefs.ErrNotFound
			}
			return &fakeContainer{id: id, taskErr: errdefs.ErrNotFound}, nil
		}
		if err := a.DeleteTask(context.Background(), "missing-ctr"); err != nil {
			t.Fatalf("DeleteTask(missing-ctr) = %v, want nil", err)
		}
		if err := a.DeleteTask(context.Background(), "missing-task"); err != nil {
			t.Fatalf("DeleteTask(missing-task) = %v, want nil", err)
		}
		if len(a.tasks) != 0 {
			t.Fatalf("expected empty tasks map, got %v", a.tasks)
		}
	})
}

func TestStartTaskCleanupLeakPropagation(t *testing.T) {
	waitErr := errors.New("wait subscribe failed")
	startErr := errors.New("start exec failed")
	delErr := errors.New("delete leaked task failed")

	cases := []struct {
		name       string
		failStage  string
		cleanupErr error
		wantLeak   bool
	}{
		{"wait_fail_cleanup_ok", "wait", nil, false},
		{"wait_fail_cleanup_not_found", "wait", errdefs.ErrNotFound, false},
		{"wait_fail_cleanup_error_leaks", "wait", delErr, true},
		{"start_fail_cleanup_ok", "start", nil, false},
		{"start_fail_cleanup_not_found", "start", errdefs.ErrNotFound, false},
		{"start_fail_cleanup_error_leaks", "start", delErr, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, err := NewWithClient((*client.Client)(nil), Config{Clock: node.RealClock()})
			if err != nil {
				t.Fatalf("NewWithClient: %v", err)
			}
			delCalls := 0
			tk := &fakeTask{
				id: "cid-start",
				waitFn: func(_ context.Context) (<-chan client.ExitStatus, error) {
					if tc.failStage == "wait" {
						return nil, waitErr
					}
					return make(chan client.ExitStatus, 1), nil
				},
				startFn: func(_ context.Context) error {
					if tc.failStage == "start" {
						return startErr
					}
					return nil
				},
				deleteFn: func(_ context.Context, _ ...client.ProcessDeleteOpts) (*client.ExitStatus, error) {
					delCalls++
					if delCalls == 1 {
						return nil, tc.cleanupErr
					}
					return nil, nil
				},
			}
			ctr := &fakeContainer{id: "cid-start", task: tk}
			a.loadContainerFn = func(_ context.Context, _ string) (client.Container, error) {
				return ctr, nil
			}

			_, err = a.StartTask(context.Background(), "cid-start")
			if err == nil {
				t.Fatal("StartTask succeeded, want error")
			}
			wantStageErr := waitErr
			if tc.failStage == "start" {
				wantStageErr = startErr
			}
			if !errors.Is(err, wantStageErr) {
				t.Fatalf("err = %v, want wrapped %v", err, wantStageErr)
			}
			if gotLeak := errors.Is(err, node.ErrTaskNotDeleted); gotLeak != tc.wantLeak {
				t.Fatalf("errors.Is(ErrTaskNotDeleted) = %v, want %v (err=%v)", gotLeak, tc.wantLeak, err)
			}
			_, tracked := a.tasks["cid-start"]
			if tracked != tc.wantLeak {
				t.Fatalf("tracked = %v, want %v", tracked, tc.wantLeak)
			}
			if tc.wantLeak {
				if !errors.Is(err, delErr) {
					t.Fatalf("err = %v, want wrapped cleanup error %v", err, delErr)
				}
				if err := a.DeleteTask(context.Background(), "cid-start"); err != nil {
					t.Fatalf("subsequent DeleteTask err = %v, want nil", err)
				}
				if _, stillTracked := a.tasks["cid-start"]; stillTracked {
					t.Fatal("task still tracked after subsequent DeleteTask succeeded")
				}
			}
		})
	}
}

func TestReconcileUnitScopedRetryAndFailClosed(t *testing.T) {
	t.Run("matches_known_id_and_unit_label_retries_with_clock_and_preserves_other_unit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			clk := node.RealClock()
			start := clk.Now()
			a, err := NewWithClient((*client.Client)(nil), Config{Clock: clk})
			if err != nil {
				t.Fatalf("NewWithClient: %v", err)
			}

			var ops []string
			var knownDelTimes []int64
			knownFails := 2
			knownTask := &fakeTask{
				id: "u1-legacy-id",
				deleteFn: func(_ context.Context, _ ...client.ProcessDeleteOpts) (*client.ExitStatus, error) {
					knownDelTimes = append(knownDelTimes, clk.Now().Sub(start).Milliseconds())
					if knownFails > 0 {
						knownFails--
						ops = append(ops, "del-task:u1-legacy-id:fail")
						return nil, errors.New("busy")
					}
					ops = append(ops, "del-task:u1-legacy-id:ok")
					return nil, nil
				},
			}
			knownCtr := &fakeContainer{
				id:   "u1-legacy-id",
				task: knownTask,
				deleteFn: func(_ context.Context, _ ...client.DeleteOpts) error {
					ops = append(ops, "del-ctr:u1-legacy-id")
					return nil
				},
			}

			labeledTask := &fakeTask{
				id: "u1-renamed-id",
				deleteFn: func(_ context.Context, _ ...client.ProcessDeleteOpts) (*client.ExitStatus, error) {
					ops = append(ops, "del-task:u1-renamed-id:notfound")
					return nil, errdefs.ErrNotFound
				},
			}
			labeledCtr := &fakeContainer{
				id:     "u1-renamed-id",
				labels: map[string]string{LabelManagedBy: ManagedByValue, LabelUnitID: "unit-1"},
				task:   labeledTask,
				deleteFn: func(_ context.Context, _ ...client.DeleteOpts) error {
					ops = append(ops, "del-ctr:u1-renamed-id:notfound")
					return errdefs.ErrNotFound
				},
			}

			otherTask := &fakeTask{
				id: "u2-live-id",
				deleteFn: func(_ context.Context, _ ...client.ProcessDeleteOpts) (*client.ExitStatus, error) {
					t.Error("ReconcileUnit touched another unit's task")
					return nil, nil
				},
			}
			otherCtr := &fakeContainer{
				id:     "u2-live-id",
				labels: map[string]string{LabelManagedBy: ManagedByValue, LabelUnitID: "unit-2"},
				task:   otherTask,
				deleteFn: func(_ context.Context, _ ...client.DeleteOpts) error {
					t.Error("ReconcileUnit deleted another unit's container")
					return nil
				},
			}

			ctrs := map[string]*fakeContainer{
				"u1-legacy-id":  knownCtr,
				"u1-renamed-id": labeledCtr,
				"u2-live-id":    otherCtr,
			}
			a.listTaskIDsFn = func(_ context.Context) ([]string, error) {
				return []string{"u2-live-id", "u1-renamed-id", "vanished-id", "u1-legacy-id", "u1-legacy-id"}, nil
			}
			a.loadContainerFn = func(_ context.Context, id string) (client.Container, error) {
				c, ok := ctrs[id]
				if !ok {
					return nil, errdefs.ErrNotFound
				}
				return c, nil
			}

			if err := a.ReconcileUnit(context.Background(), "unit-1", []string{"u1-legacy-id"}); err != nil {
				t.Fatalf("ReconcileUnit: %v", err)
			}
			wantOps := []string{
				"del-task:u1-legacy-id:fail",
				"del-task:u1-legacy-id:fail",
				"del-task:u1-legacy-id:ok",
				"del-ctr:u1-legacy-id",
				"del-task:u1-renamed-id:notfound",
				"del-ctr:u1-renamed-id:notfound",
			}
			if !reflect.DeepEqual(ops, wantOps) {
				t.Fatalf("ops = %v, want %v", ops, wantOps)
			}
			wantTimes := []int64{0, 100, 300}
			if !reflect.DeepEqual(knownDelTimes, wantTimes) {
				t.Fatalf("retry timestamps = %v, want %v", knownDelTimes, wantTimes)
			}
			if otherTask.deleteCalls != 0 || otherCtr.deleteCalls != 0 {
				t.Fatalf("other unit touched: taskDel=%d ctrDel=%d", otherTask.deleteCalls, otherCtr.deleteCalls)
			}
			if len(a.tasks) != 0 {
				t.Fatalf("expected empty tracked tasks map after reconcile, got %v", a.tasks)
			}
		})
	})

	t.Run("fail_closed_on_empty_unit_list_error_inspect_error_and_delete_exhaustion", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			a, err := NewWithClient((*client.Client)(nil), Config{Clock: node.RealClock()})
			if err != nil {
				t.Fatalf("NewWithClient: %v", err)
			}
			if err := a.ReconcileUnit(context.Background(), "", nil); err == nil {
				t.Fatal("expected error for empty unitID")
			}

			listErr := errors.New("daemon unavailable")
			a.listTaskIDsFn = func(_ context.Context) ([]string, error) {
				return nil, listErr
			}
			if err := a.ReconcileUnit(context.Background(), "u1", nil); !errors.Is(err, listErr) {
				t.Fatalf("list err = %v, want %v", err, listErr)
			}

			labelErr := errors.New("metadata io error")
			a.listTaskIDsFn = func(_ context.Context) ([]string, error) {
				return []string{"unknown-id"}, nil
			}
			a.loadContainerFn = func(_ context.Context, id string) (client.Container, error) {
				return &fakeContainer{id: id, labelsErr: labelErr}, nil
			}
			if err := a.ReconcileUnit(context.Background(), "u1", nil); !errors.Is(err, labelErr) {
				t.Fatalf("label err = %v, want %v", err, labelErr)
			}

			stuckErr := errors.New("shim wedged")
			stuckTask := &fakeTask{
				id: "u1-stuck",
				deleteFn: func(_ context.Context, _ ...client.ProcessDeleteOpts) (*client.ExitStatus, error) {
					return nil, stuckErr
				},
			}
			stuckCtr := &fakeContainer{id: "u1-stuck", task: stuckTask}
			a.listTaskIDsFn = func(_ context.Context) ([]string, error) {
				return []string{"u1-stuck"}, nil
			}
			a.loadContainerFn = func(_ context.Context, _ string) (client.Container, error) {
				return stuckCtr, nil
			}
			err = a.ReconcileUnit(context.Background(), "u1", []string{"u1-stuck"})
			if !errors.Is(err, stuckErr) {
				t.Fatalf("stuck err = %v, want %v", err, stuckErr)
			}
			if stuckTask.deleteCalls != lifecycle.DefaultDeleteTaskMaxRetries+1 {
				t.Fatalf("deleteCalls = %d, want %d", stuckTask.deleteCalls, lifecycle.DefaultDeleteTaskMaxRetries+1)
			}
			if stuckCtr.deleteCalls != 0 {
				t.Fatalf("DeleteContainer called %d times despite DeleteTask exhaustion", stuckCtr.deleteCalls)
			}
			if _, ok := a.tasks["u1-stuck"]; !ok {
				t.Fatal("stuck task handle was dropped from a.tasks on exhaustion")
			}

			ctrDelErr := errors.New("snapshot busy")
			okTask := &fakeTask{id: "u1-ctr-err"}
			errCtr := &fakeContainer{
				id:   "u1-ctr-err",
				task: okTask,
				deleteFn: func(_ context.Context, _ ...client.DeleteOpts) error {
					return ctrDelErr
				},
			}
			a.listTaskIDsFn = func(_ context.Context) ([]string, error) {
				return []string{"u1-ctr-err"}, nil
			}
			a.loadContainerFn = func(_ context.Context, _ string) (client.Container, error) {
				return errCtr, nil
			}
			if err := a.ReconcileUnit(context.Background(), "u1", []string{"u1-ctr-err"}); !errors.Is(err, ctrDelErr) {
				t.Fatalf("container delete err = %v, want %v", err, ctrDelErr)
			}
		})
	})
}

func (f *fakeTask) getDeleteCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.deleteCalls
}

func (f *fakeContainer) getDeleteCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.deleteCalls
}

func TestReconcileUnitRetriesUseInjectedClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := sim.NewFakeClock(sim.DefaultEpoch)
		start := clk.Now()
		a, err := NewWithClient((*client.Client)(nil), Config{Clock: clk})
		if err != nil {
			t.Fatalf("NewWithClient: %v", err)
		}

		var mu sync.Mutex
		var delTimes []int64
		failsLeft := lifecycle.DefaultDeleteTaskMaxRetries
		tk := &fakeTask{
			id: "u1-retry",
			deleteFn: func(_ context.Context, _ ...client.ProcessDeleteOpts) (*client.ExitStatus, error) {
				mu.Lock()
				delTimes = append(delTimes, clk.Now().Sub(start).Milliseconds())
				fail := failsLeft > 0
				if fail {
					failsLeft--
				}
				mu.Unlock()
				if fail {
					return nil, errors.New("shim busy")
				}
				return nil, nil
			},
		}
		ctr := &fakeContainer{id: "u1-retry", task: tk}
		a.listTaskIDsFn = func(_ context.Context) ([]string, error) {
			return []string{"u1-retry"}, nil
		}
		a.loadContainerFn = func(_ context.Context, id string) (client.Container, error) {
			if id == "u1-retry" {
				return ctr, nil
			}
			return nil, errdefs.ErrNotFound
		}

		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		finished := false
		defer func() {
			if !finished {
				cancel()
				<-errCh
			}
			cancel()
		}()

		go func() {
			errCh <- a.ReconcileUnit(ctx, "unit-1", []string{"u1-retry"})
		}()

		synctest.Wait()

		wantBackoffs := []time.Duration{
			100 * time.Millisecond,
			200 * time.Millisecond,
			400 * time.Millisecond,
			800 * time.Millisecond,
		}
		for i, delay := range wantBackoffs {
			wantAttempts := i + 1
			if got := tk.getDeleteCalls(); got != wantAttempts {
				t.Fatalf("before backoff %d (%v): delete calls = %d, want %d", i, delay, got, wantAttempts)
			}
			if got := ctr.getDeleteCalls(); got != 0 {
				t.Fatalf("before backoff %d (%v): DeleteContainer called %d times before task deleted", i, delay, got)
			}
			if got := clk.PendingTimers(); got != 1 {
				t.Fatalf("before backoff %d (%v): FakeClock pending timers = %d, want 1", i, delay, got)
			}
			select {
			case rerr := <-errCh:
				t.Fatalf("ReconcileUnit returned early before backoff %d: %v", i, rerr)
			default:
			}

			clk.Advance(delay - time.Millisecond)
			synctest.Wait()
			if got := tk.getDeleteCalls(); got != wantAttempts {
				t.Fatalf("after %v (< %v): delete calls = %d, want %d", delay-time.Millisecond, delay, got, wantAttempts)
			}
			if got := clk.PendingTimers(); got != 1 {
				t.Fatalf("after %v (< %v): FakeClock pending timers = %d, want 1", delay-time.Millisecond, delay, got)
			}

			clk.Advance(time.Millisecond)
			synctest.Wait()
			if got := tk.getDeleteCalls(); got != wantAttempts+1 {
				t.Fatalf("after %v: delete calls = %d, want %d", delay, got, wantAttempts+1)
			}
		}

		rerr := <-errCh
		finished = true
		if rerr != nil {
			t.Fatalf("ReconcileUnit: %v", rerr)
		}
		if got := clk.PendingTimers(); got != 0 {
			t.Fatalf("FakeClock pending timers after ReconcileUnit = %d, want 0", got)
		}
		if got := ctr.getDeleteCalls(); got != 1 {
			t.Fatalf("DeleteContainer calls = %d, want 1", got)
		}
		mu.Lock()
		gotTimes := slices.Clone(delTimes)
		mu.Unlock()
		wantTimes := []int64{0, 100, 300, 700, 1500}
		if !reflect.DeepEqual(gotTimes, wantTimes) {
			t.Fatalf("retry timestamps = %v, want %v", gotTimes, wantTimes)
		}
		if len(a.tasks) != 0 {
			t.Fatalf("expected empty tracked tasks map after reconcile, got %v", a.tasks)
		}
	})
}

type fakeLeaseManager struct {
	leases.Manager
}

func (fakeLeaseManager) Create(_ context.Context, _ ...leases.Opt) (leases.Lease, error) {
	return leases.Lease{ID: "test-lease"}, nil
}

func (fakeLeaseManager) Delete(_ context.Context, _ leases.Lease, _ ...leases.DeleteOpt) error {
	return nil
}

type fakeImageStore struct {
	images.Store
	img images.Image
}

func (s *fakeImageStore) Get(_ context.Context, name string) (images.Image, error) {
	if name != s.img.Name {
		return images.Image{}, errdefs.ErrNotFound
	}
	return s.img, nil
}

type bytesReaderAt struct {
	*bytes.Reader
}

func (bytesReaderAt) Close() error { return nil }

type fakeContentStore struct {
	content.Store
	blobs map[digest.Digest][]byte
}

func (s *fakeContentStore) ReaderAt(_ context.Context, desc ocispec.Descriptor) (content.ReaderAt, error) {
	b, ok := s.blobs[desc.Digest]
	if !ok {
		return nil, errdefs.ErrNotFound
	}
	return bytesReaderAt{Reader: bytes.NewReader(b)}, nil
}

type fakeSnapshotter struct {
	snapshots.Snapshotter
}

func (fakeSnapshotter) Stat(_ context.Context, key string) (snapshots.Info, error) {
	return snapshots.Info{Name: key, Kind: snapshots.KindCommitted}, nil
}

func (fakeSnapshotter) Prepare(_ context.Context, _, _ string, _ ...snapshots.Opt) ([]mount.Mount, error) {
	return nil, nil
}

func (fakeSnapshotter) Mounts(_ context.Context, _ string) ([]mount.Mount, error) {
	return nil, nil
}

func (fakeSnapshotter) Remove(_ context.Context, _ string) error {
	return nil
}

type fakeNamespaceStore struct {
	namespaces.Store
}

func (fakeNamespaceStore) Labels(_ context.Context, _ string) (map[string]string, error) {
	return nil, nil
}

type fakeIntrospectionService struct {
	introspection.Service
}

func (fakeIntrospectionService) Plugins(_ context.Context, _ ...string) (*introspectionapi.PluginsResponse, error) {
	return &introspectionapi.PluginsResponse{
		Plugins: []*introspectionapi.Plugin{
			{Type: "io.containerd.snapshotter.v1", ID: DefaultSnapshotter},
		},
	}, nil
}

type fakeContainerStore struct {
	containers.Store
	mu      sync.Mutex
	created []containers.Container
}

func (s *fakeContainerStore) Create(_ context.Context, c containers.Container) (containers.Container, error) {
	cp := c
	cp.Labels = maps.Clone(c.Labels)
	s.mu.Lock()
	s.created = append(s.created, cp)
	s.mu.Unlock()
	return c, nil
}

func newTestInMemoryContainerdClient(t *testing.T, imageRef string) (*client.Client, *fakeContainerStore) {
	t.Helper()
	cfgBytes, err := json.Marshal(ocispec.Image{
		Platform: ocispec.Platform{OS: runtime.GOOS, Architecture: runtime.GOARCH},
		Config:   ocispec.ImageConfig{Cmd: []string{"/bin/true"}},
		RootFS: ocispec.RootFS{
			Type:    "layers",
			DiffIDs: []digest.Digest{digest.FromString("layer-0")},
		},
	})
	if err != nil {
		t.Fatalf("marshal image config: %v", err)
	}
	cfgDigest := digest.FromBytes(cfgBytes)
	manifestBytes, err := json.Marshal(ocispec.Manifest{
		Versioned: imagebase.Versioned{SchemaVersion: 2},
		MediaType: ocispec.MediaTypeImageManifest,
		Config: ocispec.Descriptor{
			MediaType: ocispec.MediaTypeImageConfig,
			Digest:    cfgDigest,
			Size:      int64(len(cfgBytes)),
		},
		Layers: []ocispec.Descriptor{
			{
				MediaType: ocispec.MediaTypeImageLayerGzip,
				Digest:    digest.FromString("layer-blob-0"),
				Size:      0,
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal image manifest: %v", err)
	}
	manifestDigest := digest.FromBytes(manifestBytes)

	ctrStore := &fakeContainerStore{}
	c, err := client.New("",
		client.WithDefaultNamespace(DefaultNamespace),
		client.WithServices(
			client.WithLeasesService(fakeLeaseManager{}),
			client.WithImageStore(&fakeImageStore{
				img: images.Image{
					Name: imageRef,
					Target: ocispec.Descriptor{
						MediaType: ocispec.MediaTypeImageManifest,
						Digest:    manifestDigest,
						Size:      int64(len(manifestBytes)),
					},
				},
			}),
			client.WithContentStore(&fakeContentStore{
				blobs: map[digest.Digest][]byte{
					cfgDigest:      cfgBytes,
					manifestDigest: manifestBytes,
				},
			}),
			client.WithSnapshotters(map[string]snapshots.Snapshotter{
				DefaultSnapshotter: fakeSnapshotter{},
			}),
			client.WithNamespaceService(fakeNamespaceStore{}),
			client.WithIntrospectionService(fakeIntrospectionService{}),
			client.WithContainerStore(ctrStore),
		),
	)
	if err != nil {
		t.Fatalf("client.New with in-memory services: %v", err)
	}
	return c, ctrStore
}

func TestCreateContainerPassesContainerLabels(t *testing.T) {
	const imageRef = "oci.local/app:v1"
	c, ctrStore := newTestInMemoryContainerdClient(t, imageRef)
	a, err := NewWithClient(c, Config{
		Clock: sim.NewFakeClock(sim.DefaultEpoch),
		Runtimes: map[string]string{
			node.DefaultRuntimeClass: node.DefaultRuntimeShim,
			"kata":                   "io.containerd.kata.v2",
		},
	})
	if err != nil {
		t.Fatalf("NewWithClient: %v", err)
	}

	cases := []struct {
		name       string
		spec       node.ContainerSpec
		wantLabels map[string]string
	}{
		{
			name: "runc_sets_managed_by_and_unit_id",
			spec: node.ContainerSpec{
				ID:           node.ContainerID("unit-runc", "app"),
				UnitID:       "unit-runc",
				Name:         "app",
				RuntimeClass: node.DefaultRuntimeClass,
				Image:        imageRef,
			},
			wantLabels: map[string]string{
				LabelManagedBy: ManagedByValue,
				LabelUnitID:    "unit-runc",
			},
		},
		{
			name: "non_runc_sets_managed_by_and_unit_id",
			spec: node.ContainerSpec{
				ID:           node.ContainerID("unit-kata", "app"),
				UnitID:       "unit-kata",
				Name:         "app",
				RuntimeClass: "kata",
				Image:        imageRef,
			},
			wantLabels: map[string]string{
				LabelManagedBy: ManagedByValue,
				LabelUnitID:    "unit-kata",
			},
		},
		{
			name: "empty_unit_id_sets_only_managed_by",
			spec: node.ContainerSpec{
				ID:           "ctr-no-unit",
				Name:         "app",
				RuntimeClass: node.DefaultRuntimeClass,
				Image:        imageRef,
			},
			wantLabels: map[string]string{
				LabelManagedBy: ManagedByValue,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := a.CreateContainer(context.Background(), tc.spec); err != nil {
				t.Fatalf("CreateContainer: %v", err)
			}
			ctrStore.mu.Lock()
			got := ctrStore.created[len(ctrStore.created)-1]
			ctrStore.mu.Unlock()
			if got.ID != tc.spec.ID {
				t.Fatalf("created container ID = %q, want %q", got.ID, tc.spec.ID)
			}
			if !reflect.DeepEqual(got.Labels, tc.wantLabels) {
				t.Fatalf("created container labels = %v, want %v", got.Labels, tc.wantLabels)
			}
		})
	}
}

type stubHostPathVerifier struct {
	fn func(allowedRoot, sourcePath string) (string, error)
}

func (s stubHostPathVerifier) VerifyHostPath(allowedRoot, sourcePath string) (string, error) {
	return s.fn(allowedRoot, sourcePath)
}

func TestCreateContainerMountFailClosed(t *testing.T) {
	t.Run("invalid_mount_policy_rejected_by_New_and_NewWithClient", func(t *testing.T) {
		badCfg := Config{
			MountPolicy: &node.MountPolicy{
				AllowedHostPaths: map[string]node.AllowedHostPath{
					"a": {PathPrefix: "/srv/shared", Tenant: "alpha", ReadOnly: true},
					"b": {PathPrefix: "/srv/shared/sub", Tenant: "beta", ReadOnly: true},
				},
			},
			HostPathVerifier: stubHostPathVerifier{
				fn: func(_, p string) (string, error) { return p, nil },
			},
		}
		if _, err := New(badCfg); !errors.Is(err, node.ErrMountPolicyDenied) {
			t.Fatalf("New err = %v, want ErrMountPolicyDenied", err)
		}
		if _, err := NewWithClient((*client.Client)(nil), badCfg); !errors.Is(err, node.ErrMountPolicyDenied) {
			t.Fatalf("NewWithClient err = %v, want ErrMountPolicyDenied", err)
		}
	})

	t.Run("rejections_happen_before_lease_or_container_creation", func(t *testing.T) {
		basePolicy := &node.MountPolicy{
			AllowedHostPaths: map[string]node.AllowedHostPath{
				"alpha-ro": {PathPrefix: "/srv/alpha", Tenant: "alpha", ReadOnly: true, AllowExec: false},
			},
			AllowTmpfs:            true,
			DefaultTmpfsSizeBytes: 64 << 20,
			MaxTmpfsSizeBytes:     128 << 20,
		}
		passVerifier := stubHostPathVerifier{
			fn: func(_, p string) (string, error) { return p, nil },
		}

		cases := []struct {
			name             string
			policy           *node.MountPolicy
			verifier         node.HostPathVerifier
			forceNilVerifier bool
			spec             node.ContainerSpec
			wantErr          error
		}{
			{
				name:     "unallowlisted_host_path",
				policy:   basePolicy,
				verifier: passVerifier,
				spec: node.ContainerSpec{
					ID:           "c1",
					UnitID:       "u1",
					Tenant:       "alpha",
					Name:         "app",
					RuntimeClass: node.DefaultRuntimeClass,
					Image:        "oci.local/app:v1",
					Mounts:       []node.Mount{{Source: "/srv/other/x", Destination: "/data", Type: "bind"}},
				},
				wantErr: node.ErrMountPolicyDenied,
			},
			{
				name:     "other_tenant_host_path",
				policy:   basePolicy,
				verifier: passVerifier,
				spec: node.ContainerSpec{
					ID:           "c2",
					UnitID:       "u1",
					Tenant:       "beta",
					Name:         "app",
					RuntimeClass: node.DefaultRuntimeClass,
					Image:        "oci.local/app:v1",
					Mounts:       []node.Mount{{Source: "/srv/alpha/x", Destination: "/data", Type: "bind"}},
				},
				wantErr: node.ErrMountPolicyDenied,
			},
			{
				name:     "empty_tenant_bind",
				policy:   basePolicy,
				verifier: passVerifier,
				spec: node.ContainerSpec{
					ID:           "c3",
					UnitID:       "u1",
					Tenant:       "",
					Name:         "app",
					RuntimeClass: node.DefaultRuntimeClass,
					Image:        "oci.local/app:v1",
					Mounts:       []node.Mount{{Source: "/srv/alpha/x", Destination: "/data", Type: "bind"}},
				},
				wantErr: node.ErrMountPolicyDenied,
			},
			{
				name:     "disallowed_type_proc",
				policy:   basePolicy,
				verifier: passVerifier,
				spec: node.ContainerSpec{
					ID:           "c4",
					UnitID:       "u1",
					Tenant:       "alpha",
					Name:         "app",
					RuntimeClass: node.DefaultRuntimeClass,
					Image:        "oci.local/app:v1",
					Mounts:       []node.Mount{{Source: "proc", Destination: "/myp", Type: "proc"}},
				},
				wantErr: node.ErrMountPolicyDenied,
			},
			{
				name:     "empty_type_no_longer_falls_back_to_bind",
				policy:   basePolicy,
				verifier: passVerifier,
				spec: node.ContainerSpec{
					ID:           "c5",
					UnitID:       "u1",
					Tenant:       "alpha",
					Name:         "app",
					RuntimeClass: node.DefaultRuntimeClass,
					Image:        "oci.local/app:v1",
					Mounts:       []node.Mount{{Source: "/srv/alpha/x", Destination: "/data", Type: ""}},
				},
				wantErr: node.ErrMountPolicyDenied,
			},
			{
				name:     "forbidden_rshared_option",
				policy:   basePolicy,
				verifier: passVerifier,
				spec: node.ContainerSpec{
					ID:           "c6",
					UnitID:       "u1",
					Tenant:       "alpha",
					Name:         "app",
					RuntimeClass: node.DefaultRuntimeClass,
					Image:        "oci.local/app:v1",
					Mounts:       []node.Mount{{Source: "/srv/alpha/x", Destination: "/data", Type: "bind", Options: []string{"rshared"}}},
				},
				wantErr: node.ErrMountPolicyDenied,
			},
			{
				name:     "rw_on_read_only_entry",
				policy:   basePolicy,
				verifier: passVerifier,
				spec: node.ContainerSpec{
					ID:           "c7",
					UnitID:       "u1",
					Tenant:       "alpha",
					Name:         "app",
					RuntimeClass: node.DefaultRuntimeClass,
					Image:        "oci.local/app:v1",
					Mounts:       []node.Mount{{Source: "/srv/alpha/x", Destination: "/data", Type: "bind", Options: []string{"rw"}}},
				},
				wantErr: node.ErrMountPolicyDenied,
			},
			{
				name:     "tmpfs_when_allow_tmpfs_false",
				policy:   &node.MountPolicy{AllowTmpfs: false},
				verifier: passVerifier,
				spec: node.ContainerSpec{
					ID:           "c8",
					UnitID:       "u1",
					Tenant:       "alpha",
					Name:         "app",
					RuntimeClass: node.DefaultRuntimeClass,
					Image:        "oci.local/app:v1",
					Mounts:       []node.Mount{{Source: "tmpfs", Destination: "/scratch", Type: "tmpfs"}},
				},
				wantErr: node.ErrMountPolicyDenied,
			},
			{
				name:     "aggregate_tmpfs_over_cap",
				policy:   basePolicy,
				verifier: passVerifier,
				spec: node.ContainerSpec{
					ID:           "c9",
					UnitID:       "u1",
					Tenant:       "alpha",
					Name:         "app",
					RuntimeClass: node.DefaultRuntimeClass,
					Image:        "oci.local/app:v1",
					Mounts: []node.Mount{
						{Source: "tmpfs", Destination: "/t1", Type: "tmpfs"},
						{Source: "tmpfs", Destination: "/t2", Type: "tmpfs"},
						{Source: "tmpfs", Destination: "/t3", Type: "tmpfs"},
					},
				},
				wantErr: node.ErrMountPolicyDenied,
			},
			{
				name:             "nil_verifier_fails_closed_for_bind",
				policy:           basePolicy,
				verifier:         passVerifier,
				forceNilVerifier: true,
				spec: node.ContainerSpec{
					ID:           "c10",
					UnitID:       "u1",
					Tenant:       "alpha",
					Name:         "app",
					RuntimeClass: node.DefaultRuntimeClass,
					Image:        "oci.local/app:v1",
					Mounts:       []node.Mount{{Source: "/srv/alpha/x", Destination: "/data", Type: "bind"}},
				},
				wantErr: node.ErrMountSourceEscape,
			},
			{
				name:   "verifier_reports_symlink_escape",
				policy: basePolicy,
				verifier: stubHostPathVerifier{
					fn: func(_, _ string) (string, error) {
						return "", node.ErrMountSourceEscape
					},
				},
				spec: node.ContainerSpec{
					ID:           "c11",
					UnitID:       "u1",
					Tenant:       "alpha",
					Name:         "app",
					RuntimeClass: node.DefaultRuntimeClass,
					Image:        "oci.local/app:v1",
					Mounts:       []node.Mount{{Source: "/srv/alpha/link", Destination: "/data", Type: "bind"}},
				},
				wantErr: node.ErrMountSourceEscape,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				a, err := NewWithClient((*client.Client)(nil), Config{
					MountPolicy:      tc.policy,
					HostPathVerifier: tc.verifier,
				})
				if err != nil {
					t.Fatalf("NewWithClient: %v", err)
				}
				if tc.forceNilVerifier {
					a.cfg.HostPathVerifier = nil
				}
				called := false
				a.createContainerFn = func(_ context.Context, _ node.ContainerSpec, _ string) error {
					called = true
					return nil
				}
				err = a.CreateContainer(context.Background(), tc.spec)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("CreateContainer err = %v, want %v", err, tc.wantErr)
				}
				if called {
					t.Fatal("createContainerFn was invoked despite rejected mount")
				}
				if got := a.snapSeq.Load(); got != 0 {
					t.Fatalf("snapSeq = %d, want 0", got)
				}
			})
		}
	})

	t.Run("allowed_bind_and_tmpfs_pass_synthesized_options_to_BuildSpecOpts", func(t *testing.T) {
		var verifiedRoot, verifiedSource string
		a, err := NewWithClient((*client.Client)(nil), Config{
			MountPolicy: &node.MountPolicy{
				AllowedHostPaths: map[string]node.AllowedHostPath{
					"alpha-ro": {PathPrefix: "/srv/alpha", Tenant: "alpha", ReadOnly: true},
				},
				AllowTmpfs: true,
			},
			HostPathVerifier: stubHostPathVerifier{
				fn: func(root, src string) (string, error) {
					verifiedRoot = root
					verifiedSource = src
					return src, nil
				},
			},
		})
		if err != nil {
			t.Fatalf("NewWithClient: %v", err)
		}
		var captured node.ContainerSpec
		a.createContainerFn = func(_ context.Context, spec node.ContainerSpec, _ string) error {
			captured = spec
			return nil
		}
		err = a.CreateContainer(context.Background(), node.ContainerSpec{
			ID:           "c-ok",
			UnitID:       "u1",
			Tenant:       "alpha",
			Name:         "app",
			RuntimeClass: node.DefaultRuntimeClass,
			Image:        "oci.local/app:v1",
			Mounts: []node.Mount{
				{Source: "/srv/alpha/sub", Destination: "/data", Type: "bind"},
				{Source: "tmpfs", Destination: "/scratch", Type: "tmpfs"},
			},
		})
		if err != nil {
			t.Fatalf("CreateContainer failed: %v", err)
		}
		if verifiedRoot != "/srv/alpha" || verifiedSource != "/srv/alpha/sub" {
			t.Fatalf("verifier called with (%q, %q), want (/srv/alpha, /srv/alpha/sub)", verifiedRoot, verifiedSource)
		}

		opts := BuildSpecOpts(nil, captured, node.DefaultRuntimeShim)
		ociSpec, err := applySpecOptsWithoutImage(t, "c-ok", opts)
		if err != nil {
			t.Fatalf("applySpecOptsWithoutImage: %v", err)
		}
		if len(ociSpec.Mounts) != 2 {
			t.Fatalf("ociSpec.Mounts len = %d, want 2", len(ociSpec.Mounts))
		}
		wantBindOpts := []string{"bind", "rprivate", "nosuid", "nodev", "noexec", "ro"}
		if ociSpec.Mounts[0].Type != "bind" || !reflect.DeepEqual(ociSpec.Mounts[0].Options, wantBindOpts) {
			t.Fatalf("oci bind mount = %+v, want options %v", ociSpec.Mounts[0], wantBindOpts)
		}
		wantTmpfsOpts := []string{"nosuid", "nodev", "noexec", "rw", "size=67108864", "mode=0755"}
		if ociSpec.Mounts[1].Type != "tmpfs" || !reflect.DeepEqual(ociSpec.Mounts[1].Options, wantTmpfsOpts) {
			t.Fatalf("oci tmpfs mount = %+v, want options %v", ociSpec.Mounts[1], wantTmpfsOpts)
		}
	})

	t.Run("BuildSpecOpts_does_not_default_empty_type_to_bind", func(t *testing.T) {
		opts := BuildSpecOpts(nil, node.ContainerSpec{
			ID:           "c-empty-type",
			UnitID:       "u1",
			Name:         "app",
			RuntimeClass: node.DefaultRuntimeClass,
			Mounts:       []node.Mount{{Source: "/srv/alpha/x", Destination: "/data", Type: ""}},
		}, node.DefaultRuntimeShim)
		ociSpec, err := applySpecOptsWithoutImage(t, "c-empty-type", opts)
		if err != nil {
			t.Fatalf("applySpecOptsWithoutImage: %v", err)
		}
		if len(ociSpec.Mounts) != 1 || ociSpec.Mounts[0].Type != "" {
			t.Fatalf("ociSpec.Mounts[0].Type = %q, want empty (no implicit bind fallback)", ociSpec.Mounts[0].Type)
		}
	})

	t.Run("default_real_verifier_rejects_missing_host_path_before_createContainerFn", func(t *testing.T) {
		allowedDir := t.TempDir()
		okFile := filepath.Join(allowedDir, "ok.txt")
		if err := os.WriteFile(okFile, []byte("ok"), 0o600); err != nil {
			t.Fatalf("write ok.txt: %v", err)
		}
		missingFile := filepath.Join(allowedDir, "missing.txt")

		a, err := NewWithClient((*client.Client)(nil), Config{
			MountPolicy: &node.MountPolicy{
				AllowedHostPaths: map[string]node.AllowedHostPath{
					"alpha-tmp": {PathPrefix: allowedDir, Tenant: "alpha", ReadOnly: true},
				},
				AllowTmpfs: true,
			},
		})
		if err != nil {
			t.Fatalf("NewWithClient with default verifier: %v", err)
		}
		t.Cleanup(func() {
			_ = a.Close()
		})

		called := false
		var captured node.ContainerSpec
		a.createContainerFn = func(_ context.Context, spec node.ContainerSpec, _ string) error {
			called = true
			captured = spec
			return nil
		}

		err = a.CreateContainer(context.Background(), node.ContainerSpec{
			ID:           "c-real-missing",
			UnitID:       "u1",
			Tenant:       "alpha",
			Name:         "app",
			RuntimeClass: node.DefaultRuntimeClass,
			Image:        "oci.local/app:v1",
			Mounts:       []node.Mount{{Source: missingFile, Destination: "/data", Type: "bind"}},
		})
		if !errors.Is(err, node.ErrMountSourceEscape) {
			t.Fatalf("CreateContainer(missing host path) err = %v, want ErrMountSourceEscape", err)
		}
		if called {
			t.Fatal("createContainerFn ran despite missing host path")
		}
		if got := a.snapSeq.Load(); got != 0 {
			t.Fatalf("snapSeq = %d, want 0", got)
		}

		err = a.CreateContainer(context.Background(), node.ContainerSpec{
			ID:           "c-real-ok",
			UnitID:       "u1",
			Tenant:       "alpha",
			Name:         "app",
			RuntimeClass: node.DefaultRuntimeClass,
			Image:        "oci.local/app:v1",
			Mounts:       []node.Mount{{Source: okFile, Destination: "/data", Type: "bind"}},
		})
		if runtime.GOOS == "linux" {
			if err != nil {
				t.Fatalf("CreateContainer(existing host file) on linux failed: %v", err)
			}
			if !called {
				t.Fatal("expected createContainerFn to run for existing host file")
			}
			wantOpts := []string{"bind", "rprivate", "nosuid", "nodev", "noexec", "ro"}
			if len(captured.Mounts) != 1 || !reflect.DeepEqual(captured.Mounts[0].Options, wantOpts) {
				t.Fatalf("captured mounts = %+v, want bind with %v", captured.Mounts, wantOpts)
			}
		} else if !errors.Is(err, node.ErrMountSourceEscape) {
			t.Fatalf("CreateContainer on non-linux err = %v, want ErrMountSourceEscape", err)
		}

		if err := a.Close(); err != nil {
			t.Fatalf("Adapter.Close: %v", err)
		}
		called = false
		err = a.CreateContainer(context.Background(), node.ContainerSpec{
			ID:           "c-real-closed",
			UnitID:       "u1",
			Tenant:       "alpha",
			Name:         "app",
			RuntimeClass: node.DefaultRuntimeClass,
			Image:        "oci.local/app:v1",
			Mounts:       []node.Mount{{Source: okFile, Destination: "/data", Type: "bind"}},
		})
		if !errors.Is(err, node.ErrMountSourceEscape) {
			t.Fatalf("CreateContainer after Close err = %v, want ErrMountSourceEscape", err)
		}
		if called {
			t.Fatal("createContainerFn ran after verifier closed")
		}
	})
}
