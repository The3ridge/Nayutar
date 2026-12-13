// Package containerd adapts containerd v2.3 LTS directly to node.Runtime without CRI.
package containerd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/sim"
	tasks "github.com/containerd/containerd/api/services/tasks/v1"
	"github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/containers"
	"github.com/containerd/containerd/v2/core/leases"
	ctrdcdi "github.com/containerd/containerd/v2/pkg/cdi"
	"github.com/containerd/containerd/v2/pkg/cio"
	"github.com/containerd/containerd/v2/pkg/namespaces"
	"github.com/containerd/containerd/v2/pkg/oci"
	"github.com/containerd/errdefs"
	"github.com/opencontainers/runtime-spec/specs-go"
	"tags.cncf.io/container-device-interface/pkg/cdi"
)

const (
	// DefaultAddress is the standard containerd Unix socket path.
	DefaultAddress = "/run/containerd/containerd.sock"
	// DefaultNamespace is the default containerd namespace for Nayutar workloads.
	DefaultNamespace = "nayutar"
	// DefaultSnapshotter is the default containerd snapshotter.
	DefaultSnapshotter = "overlayfs"
	// LabelManagedBy identifies containers managed by the Nayutar node adapter.
	LabelManagedBy = "nayutar.io/managed-by"
	// ManagedByValue is the LabelManagedBy value written on every created container.
	ManagedByValue = "nayutar-node"
	// LabelUnitID stores the owning unit identifier across all containerd runtimes.
	LabelUnitID = "nayutar.io/unit-id"

	defaultCleanupTimeout = 30 * time.Second
	defaultLeaseTTL       = 5 * time.Minute
	runcV2GroupAnnotation = "io.containerd.runc.v2.group"
)

// Config configures the containerd v2.3 Runtime adapter.
type Config struct {
	Address                 string
	Namespace               string
	Snapshotter             string
	Runtimes                map[string]string
	CDISpecDirs             []string
	MountPolicy             *node.MountPolicy
	HostPathVerifier        node.HostPathVerifier
	CleanupTimeout          time.Duration
	IOCreator               cio.Creator
	Clock                   sim.Clock
	DeleteTaskMaxRetries    int
	DeleteTaskBackoffBaseMs int64
	DeleteTaskBackoffMaxMs  int64
}

func (c Config) withDefaults() Config {
	if c.Address == "" {
		c.Address = DefaultAddress
	}
	if c.Namespace == "" {
		c.Namespace = DefaultNamespace
	}
	if c.Snapshotter == "" {
		c.Snapshotter = DefaultSnapshotter
	}
	if c.Runtimes == nil {
		c.Runtimes = map[string]string{
			node.DefaultRuntimeClass: node.DefaultRuntimeShim,
		}
	} else {
		c.Runtimes = maps.Clone(c.Runtimes)
	}
	c.CDISpecDirs = slices.Clone(c.CDISpecDirs)
	c.MountPolicy = node.CloneMountPolicy(c.MountPolicy)
	if c.CleanupTimeout <= 0 {
		c.CleanupTimeout = defaultCleanupTimeout
	}
	if c.Clock == nil {
		c.Clock = sim.RealClock()
	}
	if c.IOCreator == nil {
		c.IOCreator = cio.NullIO
	}
	if c.DeleteTaskMaxRetries == 0 {
		c.DeleteTaskMaxRetries = lifecycle.DefaultDeleteTaskMaxRetries
	}
	if c.DeleteTaskBackoffBaseMs == 0 {
		c.DeleteTaskBackoffBaseMs = lifecycle.DefaultDeleteTaskBackoffBaseMs
	}
	if c.DeleteTaskBackoffMaxMs == 0 {
		c.DeleteTaskBackoffMaxMs = lifecycle.DefaultDeleteTaskBackoffMaxMs
	}
	return c
}

func validateDeleteTaskRetry(cfg Config) error {
	if cfg.DeleteTaskMaxRetries < 0 {
		return errors.New("containerd: delete task max retries must be >= 0")
	}
	if cfg.DeleteTaskBackoffBaseMs < 0 {
		return errors.New("containerd: delete task backoff base ms must be >= 0")
	}
	if cfg.DeleteTaskBackoffMaxMs < 0 {
		return errors.New("containerd: delete task backoff max ms must be >= 0")
	}
	base := cfg.DeleteTaskBackoffBaseMs
	if base == 0 {
		base = lifecycle.DefaultDeleteTaskBackoffBaseMs
	}
	maxMs := cfg.DeleteTaskBackoffMaxMs
	if maxMs == 0 {
		maxMs = lifecycle.DefaultDeleteTaskBackoffMaxMs
	}
	if maxMs < base {
		return errors.New("containerd: delete task backoff max ms must be >= delete task backoff base ms")
	}
	return nil
}

func validateRuntimes(runtimes map[string]string) error {
	if len(runtimes) == 0 {
		return errors.New("containerd: runtimes allowlist must be non-empty")
	}
	for k, v := range runtimes {
		if k == "" || v == "" {
			return fmt.Errorf("containerd: invalid runtime allowlist entry %q -> %q", k, v)
		}
	}
	return nil
}

func validateCDISpecDirs(dirs []string) error {
	for _, dir := range dirs {
		if dir == "" {
			return errors.New("containerd: cdi spec dir must be non-empty")
		}
	}
	return nil
}

func configureCDI(dirs []string) error {
	if len(dirs) == 0 {
		return nil
	}
	if err := cdi.Configure(cdi.WithSpecDirs(dirs...)); err != nil {
		return fmt.Errorf("containerd: configure CDI spec dirs: %w", err)
	}
	return nil
}

// Adapter implements node.Runtime directly on top of containerd's v2 Go client.
type Adapter struct {
	client            *client.Client
	cfg               Config
	ownedVerifier     io.Closer
	mu                sync.Mutex
	tasks             map[string]client.Task
	snapSeq           atomic.Uint64
	createContainerFn func(ctx context.Context, spec node.ContainerSpec, runtimeName string) error
	loadContainerFn   func(ctx context.Context, id string) (client.Container, error)
	listTaskIDsFn     func(ctx context.Context) ([]string, error)
}

// New dials containerd at cfg.Address and returns a ready Adapter.
func New(cfg Config) (*Adapter, error) {
	if err := validateDeleteTaskRetry(cfg); err != nil {
		return nil, err
	}
	cfg = cfg.withDefaults()
	if err := validateRuntimes(cfg.Runtimes); err != nil {
		return nil, err
	}
	if err := validateCDISpecDirs(cfg.CDISpecDirs); err != nil {
		return nil, err
	}
	if err := node.ValidateMountPolicy(cfg.MountPolicy); err != nil {
		return nil, err
	}
	c, err := client.New(cfg.Address, client.WithDefaultNamespace(cfg.Namespace))
	if err != nil {
		return nil, fmt.Errorf("containerd: dial %s: %w", cfg.Address, err)
	}
	a, err := NewWithClient(c, cfg)
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	return a, nil
}

// NewWithClient wraps an existing *client.Client with cfg.
func NewWithClient(c *client.Client, cfg Config) (*Adapter, error) {
	if err := validateDeleteTaskRetry(cfg); err != nil {
		return nil, err
	}
	cfg = cfg.withDefaults()
	if err := validateRuntimes(cfg.Runtimes); err != nil {
		return nil, err
	}
	if err := validateCDISpecDirs(cfg.CDISpecDirs); err != nil {
		return nil, err
	}
	if err := node.ValidateMountPolicy(cfg.MountPolicy); err != nil {
		return nil, err
	}
	if err := configureCDI(cfg.CDISpecDirs); err != nil {
		return nil, err
	}
	var ownedVerifier io.Closer
	if cfg.HostPathVerifier == nil {
		v, closer, err := newDefaultHostPathVerifier(cfg.MountPolicy)
		if err != nil {
			return nil, err
		}
		cfg.HostPathVerifier = v
		ownedVerifier = closer
	}
	return &Adapter{
		client:        c,
		cfg:           cfg,
		ownedVerifier: ownedVerifier,
		tasks:         make(map[string]client.Task),
	}, nil
}

// Client returns the underlying containerd v2 client.
func (a *Adapter) Client() *client.Client {
	return a.client
}

// Close closes owned host-path verifier descriptors and the underlying containerd client connection.
func (a *Adapter) Close() error {
	var errs []error
	if a.ownedVerifier != nil {
		if err := a.ownedVerifier.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if a.client != nil {
		if err := a.client.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (a *Adapter) nsContext(ctx context.Context) context.Context {
	return namespaces.WithNamespace(ctx, a.cfg.Namespace)
}

func (a *Adapter) cleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	base := a.nsContext(context.WithoutCancel(ctx))
	return sim.WithTimeout(base, a.cfg.Clock, a.cfg.CleanupTimeout)
}

// withTempLease acquires a short-lived containerd GC lease so content/snapshots cannot be
// reaped between image pull/unpack and container creation.
func (a *Adapter) withTempLease(ctx context.Context) (context.Context, func(), error) {
	nsCtx := a.nsContext(ctx)
	ls := a.client.LeasesService()
	lease, err := ls.Create(nsCtx, leases.WithRandomID(), leases.WithExpiration(defaultLeaseTTL))
	if err != nil {
		return nil, nil, fmt.Errorf("containerd: create GC lease: %w", err)
	}
	leaseCtx := leases.WithLease(nsCtx, lease.ID)
	release := func() {
		relCtx, cancel := a.cleanupContext(context.Background())
		defer cancel()
		_ = ls.Delete(relCtx, lease)
	}
	return leaseCtx, release, nil
}

// Import loads an OCI image archive stream into containerd and unpacks each imported image.
func (a *Adapter) Import(ctx context.Context, r io.Reader, opts ...client.ImportOpt) ([]string, error) {
	leaseCtx, release, err := a.withTempLease(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	imgs, err := a.client.Import(leaseCtx, r, opts...)
	if err != nil {
		return nil, fmt.Errorf("containerd: import archive: %w", err)
	}
	names := make([]string, 0, len(imgs))
	for _, meta := range imgs {
		img := client.NewImage(a.client, meta)
		if err := img.Unpack(leaseCtx, a.cfg.Snapshotter); err != nil {
			return nil, fmt.Errorf("containerd: unpack imported image %s: %w", meta.Name, err)
		}
		names = append(names, meta.Name)
	}
	return names, nil
}

// EnsureImage verifies that ref is present and unpacked in containerd, pulling if absent.
func (a *Adapter) EnsureImage(ctx context.Context, ref string) error {
	if ref == "" {
		return errors.New("containerd: image reference must be non-empty")
	}
	leaseCtx, release, err := a.withTempLease(ctx)
	if err != nil {
		return err
	}
	defer release()

	img, err := a.client.GetImage(leaseCtx, ref)
	if err == nil {
		unpacked, uerr := img.IsUnpacked(leaseCtx, a.cfg.Snapshotter)
		if uerr != nil {
			return fmt.Errorf("containerd: check unpacked %s: %w", ref, uerr)
		}
		if !unpacked {
			if err := img.Unpack(leaseCtx, a.cfg.Snapshotter); err != nil {
				return fmt.Errorf("containerd: unpack %s: %w", ref, err)
			}
		}
		return nil
	}
	if !errdefs.IsNotFound(err) {
		return fmt.Errorf("containerd: get image %s: %w", ref, err)
	}
	_, err = a.client.Pull(leaseCtx, ref,
		client.WithPullUnpack,
		client.WithPullSnapshotter(a.cfg.Snapshotter),
	)
	if err != nil {
		return fmt.Errorf("containerd: pull %s: %w", ref, err)
	}
	return nil
}

// ContainerLabels returns the runtime-independent containerd metadata labels attached to spec.
func ContainerLabels(spec node.ContainerSpec) map[string]string {
	labels := map[string]string{
		LabelManagedBy: ManagedByValue,
	}
	if spec.UnitID != "" {
		labels[LabelUnitID] = spec.UnitID
	}
	return labels
}

// BuildSpecOpts constructs the OCI runtime spec options for spec against img and shimRuntime.
func BuildSpecOpts(img client.Image, spec node.ContainerSpec, shimRuntime string) []oci.SpecOpts {
	opts := []oci.SpecOpts{oci.WithImageConfig(img)}
	if len(spec.Command) > 0 || len(spec.Args) > 0 {
		args := make([]string, 0, len(spec.Command)+len(spec.Args))
		args = append(args, spec.Command...)
		args = append(args, spec.Args...)
		opts = append(opts, oci.WithProcessArgs(args...))
	}
	if len(spec.Env) > 0 {
		opts = append(opts, oci.WithEnv(slices.Clone(spec.Env)))
	}
	if spec.WorkingDir != "" {
		opts = append(opts, oci.WithProcessCwd(spec.WorkingDir))
	}
	if len(spec.Mounts) > 0 {
		mounts := make([]specs.Mount, len(spec.Mounts))
		for i, m := range spec.Mounts {
			mounts[i] = specs.Mount{
				Source:      m.Source,
				Destination: m.Destination,
				Type:        m.Type,
				Options:     slices.Clone(m.Options),
			}
		}
		opts = append(opts, oci.WithMounts(mounts))
	}
	if spec.NetnsPath != "" {
		opts = append(opts, oci.WithLinuxNamespace(specs.LinuxNamespace{
			Type: specs.NetworkNamespace,
			Path: spec.NetnsPath,
		}))
	}
	if shimRuntime == node.DefaultRuntimeShim && spec.UnitID != "" {
		opts = append(opts, oci.WithAnnotations(map[string]string{
			runcV2GroupAnnotation: spec.UnitID,
		}))
	}
	// CDI must stay last so later SpecOpts cannot overwrite or reset CDI-injected env, mounts, or hooks.
	if len(spec.CDIDevices) > 0 {
		opts = append(opts, withCDIDevices(spec.CDIDevices))
	}
	return opts
}

func withCDIDevices(devices []string) oci.SpecOpts {
	inject := ctrdcdi.WithCDIDevices(slices.Clone(devices)...)
	return func(ctx context.Context, client oci.Client, c *containers.Container, s *oci.Spec) error {
		if err := inject(ctx, client, c, s); err != nil {
			return fmt.Errorf("%w: %w", node.ErrCDIDeviceUnresolved, err)
		}
		return nil
	}
}

func precheckCDIDevices(devices []string) error {
	if len(devices) == 0 {
		return nil
	}
	cache := cdi.GetDefaultCache()
	_ = cache.Refresh()
	var unresolved []string
	for _, dev := range devices {
		if cache.GetDevice(dev) == nil {
			unresolved = append(unresolved, dev)
		}
	}
	if len(unresolved) > 0 {
		return fmt.Errorf("%w: unresolvable CDI devices %s", node.ErrCDIDeviceUnresolved, strings.Join(unresolved, ", "))
	}
	return nil
}

// CreateContainer creates a containerd container and snapshot under a temporary GC lease.
func (a *Adapter) CreateContainer(ctx context.Context, spec node.ContainerSpec) error {
	if spec.ID == "" {
		return errors.New("containerd: container ID must be non-empty")
	}
	runtimeName, err := node.ResolveRuntime(a.cfg.Runtimes, spec.RuntimeClass)
	if err != nil {
		return err
	}
	if err := precheckCDIDevices(spec.CDIDevices); err != nil {
		return err
	}
	evaluatedMounts, err := node.EvaluateMounts(a.cfg.MountPolicy, spec.Tenant, spec.Mounts)
	if err != nil {
		return err
	}
	normalizedSpec := spec
	if len(evaluatedMounts) > 0 {
		normalizedMounts := make([]node.Mount, len(evaluatedMounts))
		for i, em := range evaluatedMounts {
			m := em.Mount
			if m.Type == "bind" {
				if a.cfg.HostPathVerifier == nil {
					return fmt.Errorf("%w: host path verifier is not configured", node.ErrMountSourceEscape)
				}
				verified, err := a.cfg.HostPathVerifier.VerifyHostPath(em.AllowedRoot, m.Source)
				if err != nil {
					return err
				}
				if verified != m.Source {
					return fmt.Errorf("%w: verified host path %q does not match requested %q", node.ErrMountSourceEscape, verified, m.Source)
				}
				m.Source = verified
			}
			normalizedMounts[i] = m
		}
		normalizedSpec.Mounts = normalizedMounts
	}
	if a.createContainerFn != nil {
		return a.createContainerFn(ctx, normalizedSpec, runtimeName)
	}
	return a.createContainerInDaemon(ctx, normalizedSpec, runtimeName)
}

func (a *Adapter) createContainerInDaemon(ctx context.Context, spec node.ContainerSpec, runtimeName string) error {
	leaseCtx, release, err := a.withTempLease(ctx)
	if err != nil {
		return err
	}
	defer release()

	img, err := a.client.GetImage(leaseCtx, spec.Image)
	if err != nil {
		return fmt.Errorf("containerd: get image %s: %w", spec.Image, err)
	}
	unpacked, err := img.IsUnpacked(leaseCtx, a.cfg.Snapshotter)
	if err != nil {
		return fmt.Errorf("containerd: check unpacked %s: %w", spec.Image, err)
	}
	if !unpacked {
		if err := img.Unpack(leaseCtx, a.cfg.Snapshotter); err != nil {
			return fmt.Errorf("containerd: unpack %s: %w", spec.Image, err)
		}
	}

	snapKey := fmt.Sprintf("%s-snap-%d", spec.ID, a.snapSeq.Add(1))
	specOpts := BuildSpecOpts(img, spec, runtimeName)
	_, err = a.client.NewContainer(leaseCtx, spec.ID,
		client.WithImage(img),
		client.WithSnapshotter(a.cfg.Snapshotter),
		client.WithNewSnapshot(snapKey, img),
		client.WithRuntime(runtimeName, nil),
		client.WithAdditionalContainerLabels(ContainerLabels(spec)),
		client.WithNewSpec(specOpts...),
	)
	if err != nil {
		return fmt.Errorf("containerd: new container %s: %w", spec.ID, err)
	}
	return nil
}

func (a *Adapter) loadContainer(ctx context.Context, id string) (client.Container, error) {
	if a.loadContainerFn != nil {
		return a.loadContainerFn(ctx, id)
	}
	return a.client.LoadContainer(ctx, id)
}

func (a *Adapter) listTaskIDs(ctx context.Context) ([]string, error) {
	if a.listTaskIDsFn != nil {
		return a.listTaskIDsFn(ctx)
	}
	resp, err := a.client.TaskService().List(ctx, &tasks.ListTasksRequest{})
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(resp.GetTasks()))
	for _, p := range resp.GetTasks() {
		// containerd v2 local TaskService().List populates Process.ID while leaving ContainerID empty.
		cid := p.GetContainerID()
		if cid == "" {
			cid = p.GetID()
		}
		if cid != "" {
			ids = append(ids, cid)
		}
	}
	return ids, nil
}

// StartTask creates a container task, arms task.Wait strictly BEFORE task.Start, and returns its exit channel.
func (a *Adapter) StartTask(ctx context.Context, containerID string) (<-chan node.ExitResult, error) {
	nsCtx := a.nsContext(ctx)
	ctr, err := a.loadContainer(nsCtx, containerID)
	if err != nil {
		return nil, fmt.Errorf("containerd: load container %s: %w", containerID, err)
	}
	task, err := ctr.NewTask(nsCtx, a.cfg.IOCreator)
	if err != nil {
		return nil, fmt.Errorf("containerd: new task %s: %w", containerID, err)
	}

	// Arm Wait before Start so short-lived processes cannot exit before Wait subscribes.
	waitCtx, waitCancel := context.WithCancel(a.nsContext(context.Background()))
	cleanupTask := func() error {
		waitCancel()
		cctx, cancel := a.cleanupContext(context.Background())
		defer cancel()
		if _, delErr := task.Delete(cctx, client.WithProcessKill); delErr != nil && !errdefs.IsNotFound(delErr) {
			a.mu.Lock()
			a.tasks[containerID] = task
			a.mu.Unlock()
			return fmt.Errorf("%w: %w", node.ErrTaskNotDeleted, delErr)
		}
		return nil
	}

	waitCh, err := task.Wait(waitCtx)
	if err != nil {
		if cerr := cleanupTask(); cerr != nil {
			return nil, fmt.Errorf("containerd: wait task %s: %w (cleanup: %w)", containerID, err, cerr)
		}
		return nil, fmt.Errorf("containerd: wait task %s: %w", containerID, err)
	}
	if err := task.Start(nsCtx); err != nil {
		if cerr := cleanupTask(); cerr != nil {
			return nil, fmt.Errorf("containerd: start task %s: %w (cleanup: %w)", containerID, err, cerr)
		}
		return nil, fmt.Errorf("containerd: start task %s: %w", containerID, err)
	}

	a.mu.Lock()
	a.tasks[containerID] = task
	a.mu.Unlock()

	outCh := make(chan node.ExitResult, 1)
	go func() {
		defer waitCancel()
		defer close(outCh)
		status, ok := <-waitCh
		if !ok {
			outCh <- node.ExitResult{ExitCode: 0}
			return
		}
		code, _, werr := status.Result()
		outCh <- node.ExitResult{ExitCode: code, Err: werr}
	}()
	return outCh, nil
}

func (a *Adapter) lookupTask(ctx context.Context, containerID string) (client.Task, error) {
	a.mu.Lock()
	task, ok := a.tasks[containerID]
	a.mu.Unlock()
	if ok {
		return task, nil
	}
	ctr, err := a.loadContainer(ctx, containerID)
	if err != nil {
		if errdefs.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	task, err = ctr.Task(ctx, nil)
	if err != nil {
		if errdefs.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	if task != nil {
		a.mu.Lock()
		if existing, ok := a.tasks[containerID]; ok {
			task = existing
		} else {
			a.tasks[containerID] = task
		}
		a.mu.Unlock()
	}
	return task, nil
}

// SignalTask sends sig to every process in containerID's task using client.WithKillAll.
func (a *Adapter) SignalTask(ctx context.Context, containerID string, sig syscall.Signal) error {
	cctx, cancel := a.cleanupContext(ctx)
	defer cancel()

	task, err := a.lookupTask(cctx, containerID)
	if err != nil {
		return fmt.Errorf("containerd: lookup task %s: %w", containerID, err)
	}
	if task == nil {
		return nil
	}
	if err := task.Kill(cctx, sig, client.WithKillAll); err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("containerd: kill task %s (%v): %w", containerID, sig, err)
	}
	return nil
}

// DeleteTask deletes the task for containerID with a bounded cleanup context and client.WithProcessKill.
// Non-NotFound failures retain task tracking so retries reuse the handle without dropping ownership.
func (a *Adapter) DeleteTask(ctx context.Context, containerID string) error {
	cctx, cancel := a.cleanupContext(ctx)
	defer cancel()

	task, err := a.lookupTask(cctx, containerID)
	if err != nil {
		return fmt.Errorf("containerd: lookup task %s: %w", containerID, err)
	}
	if task == nil {
		a.mu.Lock()
		delete(a.tasks, containerID)
		a.mu.Unlock()
		return nil
	}
	if _, err := task.Delete(cctx, client.WithProcessKill); err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("containerd: delete task %s: %w", containerID, err)
	}
	a.mu.Lock()
	delete(a.tasks, containerID)
	a.mu.Unlock()
	return nil
}

// DeleteContainer removes containerID and its snapshot with a bounded cleanup context.
func (a *Adapter) DeleteContainer(ctx context.Context, containerID string) error {
	cctx, cancel := a.cleanupContext(ctx)
	defer cancel()

	ctr, err := a.loadContainer(cctx, containerID)
	if err != nil {
		if errdefs.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("containerd: load container %s: %w", containerID, err)
	}
	if err := ctr.Delete(cctx, client.WithSnapshotCleanup); err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("containerd: delete container %s: %w", containerID, err)
	}
	return nil
}

// ReconcileUnit removes residual tasks and their containers belonging to unitID (matched by containerIDs
// or the nayutar.io/unit-id label) before unit startup, failing closed on list, inspect, or delete errors.
func (a *Adapter) ReconcileUnit(ctx context.Context, unitID string, containerIDs []string) error {
	if unitID == "" {
		return errors.New("containerd: reconcile unit ID must be non-empty")
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("containerd: reconcile unit %s: %w", unitID, err)
	}

	knownIDs := make(map[string]struct{}, len(containerIDs))
	for _, cid := range containerIDs {
		if cid != "" {
			knownIDs[cid] = struct{}{}
		}
	}

	listCtx, cancelList := sim.WithTimeout(a.nsContext(ctx), a.cfg.Clock, a.cfg.CleanupTimeout)
	rawIDs, err := a.listTaskIDs(listCtx)
	cancelList()
	if err != nil {
		return fmt.Errorf("containerd: reconcile unit %s: list tasks: %w", unitID, err)
	}

	seen := make(map[string]struct{}, len(rawIDs))
	uniqueIDs := make([]string, 0, len(rawIDs))
	for _, cid := range rawIDs {
		if cid == "" {
			continue
		}
		if _, dup := seen[cid]; dup {
			continue
		}
		seen[cid] = struct{}{}
		uniqueIDs = append(uniqueIDs, cid)
	}
	slices.Sort(uniqueIDs)

	var targets []string
	for _, cid := range uniqueIDs {
		if _, ok := knownIDs[cid]; ok {
			targets = append(targets, cid)
			continue
		}
		inspCtx, cancelInsp := sim.WithTimeout(a.nsContext(ctx), a.cfg.Clock, a.cfg.CleanupTimeout)
		ctr, lerr := a.loadContainer(inspCtx, cid)
		if lerr != nil {
			cancelInsp()
			if errdefs.IsNotFound(lerr) {
				continue
			}
			return fmt.Errorf("containerd: reconcile unit %s: load container %s: %w", unitID, cid, lerr)
		}
		labels, labErr := ctr.Labels(inspCtx)
		cancelInsp()
		if labErr != nil {
			if errdefs.IsNotFound(labErr) {
				continue
			}
			return fmt.Errorf("containerd: reconcile unit %s: labels %s: %w", unitID, cid, labErr)
		}
		if labels[LabelUnitID] == unitID {
			targets = append(targets, cid)
		}
	}

	for _, cid := range targets {
		if err := a.deleteTaskWithRetry(ctx, unitID, cid); err != nil {
			return err
		}
		if err := a.DeleteContainer(ctx, cid); err != nil {
			return fmt.Errorf("containerd: reconcile unit %s: delete container %s: %w", unitID, cid, err)
		}
	}
	return nil
}

func (a *Adapter) deleteTaskWithRetry(ctx context.Context, unitID, cid string) error {
	maxRetries := a.cfg.DeleteTaskMaxRetries
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if err := a.DeleteTask(ctx, cid); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if attempt == maxRetries {
			break
		}
		delayMs := lifecycle.BackoffMs(a.cfg.DeleteTaskBackoffBaseMs, a.cfg.DeleteTaskBackoffMaxMs, attempt)
		timer := a.cfg.Clock.After(time.Duration(delayMs) * time.Millisecond)
		select {
		case <-ctx.Done():
			return fmt.Errorf("containerd: reconcile unit %s: delete task %s: %w (last error: %w)", unitID, cid, ctx.Err(), lastErr)
		case <-timer:
		}
	}
	return fmt.Errorf("containerd: reconcile unit %s: delete task %s after %d attempts: %w", unitID, cid, maxRetries+1, lastErr)
}
