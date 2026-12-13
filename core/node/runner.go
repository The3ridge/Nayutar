package node

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/sim"
)

// ErrAlreadyRun is returned when Runner.Run is invoked more than once.
var ErrAlreadyRun = errors.New("node: runner already started")

const defaultCleanupTimeout = 30 * time.Second

// RunnerConfig configures a single-unit Runner.
type RunnerConfig struct {
	Unit           UnitSpec
	Runtime        Runtime
	Netns          NetnsManager
	CNI            CNIRunner
	Clock          Clock         // nil -> RealClock()
	CleanupTimeout time.Duration // 0 -> 30s per teardown step
	OnTransition   func(lifecycle.State)
	OnError        func(error)
}

// Runner drives lifecycle.NextStep / ApplyEvent against Runtime, NetnsManager, and CNIRunner.
type Runner struct {
	unit           UnitSpec
	runtime        Runtime
	netns          NetnsManager
	cni            CNIRunner
	clock          Clock
	cleanupTimeout time.Duration
	onTransition   func(lifecycle.State)
	onError        func(error)
	started        atomic.Bool
}

type indexedExit struct {
	index int
	res   ExitResult
	ok    bool
}

// NewRunner validates cfg and constructs a single-use Runner.
func NewRunner(cfg RunnerConfig) (*Runner, error) {
	if cfg.Unit.ID == "" {
		return nil, errors.New("node: unit id must be non-empty")
	}
	if len(cfg.Unit.Containers) < 1 || len(cfg.Unit.Containers) > MaxContainers {
		return nil, fmt.Errorf("node: unit container count %d must be in 1..%d", len(cfg.Unit.Containers), MaxContainers)
	}
	seenNames := make(map[string]struct{}, len(cfg.Unit.Containers))
	for i, c := range cfg.Unit.Containers {
		if c.Name == "" {
			return nil, fmt.Errorf("node: unit container[%d] name must be non-empty", i)
		}
		if _, dup := seenNames[c.Name]; dup {
			return nil, fmt.Errorf("node: duplicate unit container name %q", c.Name)
		}
		seenNames[c.Name] = struct{}{}
		if c.Image == "" {
			return nil, fmt.Errorf("node: unit container %q image must be non-empty", c.Name)
		}
	}
	if err := cfg.Unit.Lifecycle.Validate(); err != nil {
		return nil, err
	}
	if cfg.Unit.Lifecycle.ContainerCount != len(cfg.Unit.Containers) {
		return nil, fmt.Errorf("node: unit container count %d != lifecycle container count %d", len(cfg.Unit.Containers), cfg.Unit.Lifecycle.ContainerCount)
	}
	if cfg.Runtime == nil {
		return nil, errors.New("node: runtime must be non-nil")
	}
	if cfg.Netns == nil {
		return nil, errors.New("node: netns manager must be non-nil")
	}
	if cfg.Unit.Lifecycle.CNICount > 0 {
		if cfg.CNI == nil {
			return nil, errors.New("node: cni runner must be non-nil when cni count > 0")
		}
		if cfg.CNI.Count() != cfg.Unit.Lifecycle.CNICount {
			return nil, fmt.Errorf("node: cni runner count %d != lifecycle cni count %d", cfg.CNI.Count(), cfg.Unit.Lifecycle.CNICount)
		}
	}
	if cfg.CleanupTimeout < 0 {
		return nil, errors.New("node: cleanup timeout must be >= 0")
	}
	cleanupTimeout := cfg.CleanupTimeout
	if cleanupTimeout == 0 {
		cleanupTimeout = defaultCleanupTimeout
	}
	clk := cfg.Clock
	if clk == nil {
		clk = RealClock()
	}
	return &Runner{
		unit:           cfg.Unit,
		runtime:        cfg.Runtime,
		netns:          cfg.Netns,
		cni:            cfg.CNI,
		clock:          clk,
		cleanupTimeout: cleanupTimeout,
		onTransition:   cfg.OnTransition,
		onError:        cfg.OnError,
	}, nil
}

// Run executes the unit lifecycle until terminal PhaseStopped or PhaseTeardownFailed.
// Canceling ctx initiates strict LIFO teardown using a detached bounded cleanup context.
func (r *Runner) Run(ctx context.Context) (lifecycle.State, error) {
	containerCount := len(r.unit.Containers)
	if !r.started.CompareAndSwap(false, true) {
		return lifecycle.InitState(containerCount), ErrAlreadyRun
	}

	spec := r.unit.Lifecycle
	containerIDs := make([]string, containerCount)
	for i, c := range r.unit.Containers {
		containerIDs[i] = ContainerID(r.unit.ID, c.Name)
	}

	startTime := r.clock.Now()
	nowMs := func() int64 {
		return max(0, r.clock.Now().Sub(startTime).Milliseconds())
	}
	reportErr := func(err error) {
		if r.onError != nil && err != nil {
			r.onError(err)
		}
	}

	st := lifecycle.InitState(containerCount)
	apply := func(ev lifecycle.Event) {
		st = lifecycle.ApplyEvent(spec, st, ev)
		if r.onTransition != nil {
			r.onTransition(st)
		}
	}

	stopSignaled := false
	if ctx.Err() != nil {
		apply(lifecycle.Event{Kind: lifecycle.EvStopRequested, NowMs: nowMs()})
		return st, ctx.Err()
	}
	apply(lifecycle.Event{Kind: lifecycle.EvStartRequested, NowMs: nowMs()})

	var (
		netnsPath     string
		cniLastResult []byte
		setupErr      error
		cleanupErrs   []error
		forwardWG     sync.WaitGroup
	)
	defer forwardWG.Wait()

	// Each running peer container sends at most one exit event before the next cycle can start.
	exitEvents := make(chan indexedExit, containerCount)

	recordSetupErr := func(err error) {
		if setupErr == nil {
			setupErr = err
		}
		reportErr(err)
	}
	recordCleanupErr := func(err error) {
		cleanupErrs = append(cleanupErrs, err)
		reportErr(err)
	}

	cleanupOpCtx := func() (context.Context, context.CancelFunc) {
		return sim.WithTimeout(context.WithoutCancel(ctx), r.clock, r.cleanupTimeout)
	}

	handleTaskExit := func(ev indexedExit) {
		var code uint32
		if ev.ok {
			code = ev.res.ExitCode
			if ev.res.Err != nil {
				recordCleanupErr(fmt.Errorf("wait task %s (%s): %w", r.unit.Containers[ev.index].Name, containerIDs[ev.index], ev.res.Err))
			}
		}
		apply(lifecycle.Event{
			Kind:           lifecycle.EvTaskExited,
			NowMs:          nowMs(),
			ContainerIndex: ev.index,
			ExitCode:       code,
		})
	}

	for st.Phase != lifecycle.PhaseStopped && st.Phase != lifecycle.PhaseTeardownFailed {
		if !stopSignaled {
			select {
			case <-ctx.Done():
				stopSignaled = true
				apply(lifecycle.Event{Kind: lifecycle.EvStopRequested, NowMs: nowMs()})
				continue
			default:
			}
		}
		select {
		case ev := <-exitEvents:
			handleTaskExit(ev)
			continue
		default:
		}

		now := nowMs()
		act := lifecycle.NextStep(spec, st, now)
		switch act.Kind {
		case lifecycle.ActionNone:
			return st, combineRunErrors(setupErr, cleanupErrs)

		case lifecycle.ActionWait:
			var timerCh <-chan time.Time
			if act.WaitUntilMs > 0 {
				waitMs := act.WaitUntilMs - now
				if waitMs <= 0 {
					continue
				}
				timerCh = r.clock.After(time.Duration(waitMs) * time.Millisecond)
			}
			var stopCh <-chan struct{}
			if !stopSignaled {
				stopCh = ctx.Done()
			}
			select {
			case ev := <-exitEvents:
				handleTaskExit(ev)
			case <-stopCh:
				stopSignaled = true
				apply(lifecycle.Event{Kind: lifecycle.EvStopRequested, NowMs: nowMs()})
			case <-timerCh:
			}

		case lifecycle.ActionCreateNetns:
			path, err := r.netns.Create(ctx, r.unit.ID)
			if err != nil {
				recordSetupErr(fmt.Errorf("create netns %s: %w", r.unit.ID, err))
				apply(lifecycle.Event{Kind: lifecycle.EvNetnsCreateFailed, NowMs: nowMs()})
				continue
			}
			netnsPath = path
			apply(lifecycle.Event{Kind: lifecycle.EvNetnsCreated, NowMs: nowMs()})

		case lifecycle.ActionAddCNI:
			res, err := r.cni.Add(ctx, act.CNIIndex, r.unit.ID, netnsPath, cniLastResult)
			if err != nil {
				recordSetupErr(fmt.Errorf("cni add step %d for %s: %w", act.CNIIndex, r.unit.ID, err))
				apply(lifecycle.Event{Kind: lifecycle.EvCNIAddFailed, NowMs: nowMs(), CNIIndex: act.CNIIndex})
				continue
			}
			if len(res) > 0 {
				cniLastResult = res
			}
			apply(lifecycle.Event{Kind: lifecycle.EvCNIAdded, NowMs: nowMs(), CNIIndex: act.CNIIndex})

		case lifecycle.ActionEnsureImage:
			idx := act.ContainerIndex
			c := r.unit.Containers[idx]
			if err := r.runtime.EnsureImage(ctx, c.Image); err != nil {
				recordSetupErr(fmt.Errorf("ensure image %s for %s: %w", c.Image, c.Name, err))
				apply(lifecycle.Event{Kind: lifecycle.EvImageFailed, NowMs: nowMs(), ContainerIndex: idx})
				continue
			}
			apply(lifecycle.Event{Kind: lifecycle.EvImageReady, NowMs: nowMs(), ContainerIndex: idx})

		case lifecycle.ActionCreateContainer:
			idx := act.ContainerIndex
			c := r.unit.Containers[idx]
			cid := containerIDs[idx]
			err := r.runtime.CreateContainer(ctx, ContainerSpec{
				ID:           cid,
				UnitID:       r.unit.ID,
				Tenant:       r.unit.Tenant,
				Name:         c.Name,
				RuntimeClass: r.unit.RuntimeClass,
				Image:        c.Image,
				Command:      c.Command,
				Args:         c.Args,
				Env:          c.Env,
				Mounts:       c.Mounts,
				NetnsPath:    netnsPath,
				WorkingDir:   c.WorkingDir,
				CDIDevices:   c.CDIDevices,
			})
			if err != nil {
				recordSetupErr(fmt.Errorf("create container %s (%s): %w", c.Name, cid, err))
				apply(lifecycle.Event{Kind: lifecycle.EvContainerCreateFailed, NowMs: nowMs(), ContainerIndex: idx})
				continue
			}
			apply(lifecycle.Event{Kind: lifecycle.EvContainerCreated, NowMs: nowMs(), ContainerIndex: idx})

		case lifecycle.ActionStartTask:
			idx := act.ContainerIndex
			c := r.unit.Containers[idx]
			cid := containerIDs[idx]
			ch, err := r.runtime.StartTask(ctx, cid)
			if err == nil && ch == nil {
				err = errors.New("runtime returned nil exit channel")
			}
			if err != nil {
				recordSetupErr(fmt.Errorf("start task %s (%s): %w", c.Name, cid, err))
				apply(lifecycle.Event{
					Kind:           lifecycle.EvTaskStartFailed,
					NowMs:          nowMs(),
					ContainerIndex: idx,
					TaskCreated:    errors.Is(err, ErrTaskNotDeleted),
				})
				continue
			}
			forwardWG.Add(1)
			go func(idx int, ch <-chan ExitResult) {
				defer forwardWG.Done()
				res, ok := <-ch
				exitEvents <- indexedExit{index: idx, res: res, ok: ok}
			}(idx, ch)
			apply(lifecycle.Event{Kind: lifecycle.EvTaskStarted, NowMs: nowMs(), ContainerIndex: idx})

		case lifecycle.ActionTermTask:
			idx := act.ContainerIndex
			cid := containerIDs[idx]
			opCtx, cancel := cleanupOpCtx()
			err := r.runtime.SignalTask(opCtx, cid, syscall.SIGTERM)
			cancel()
			if err != nil {
				reportErr(fmt.Errorf("signal SIGTERM %s (%s): %w", r.unit.Containers[idx].Name, cid, err))
			}
			apply(lifecycle.Event{Kind: lifecycle.EvTermSent, NowMs: nowMs(), ContainerIndex: idx})

		case lifecycle.ActionKillTask:
			idx := act.ContainerIndex
			cid := containerIDs[idx]
			opCtx, cancel := cleanupOpCtx()
			err := r.runtime.SignalTask(opCtx, cid, syscall.SIGKILL)
			cancel()
			if err != nil {
				reportErr(fmt.Errorf("signal SIGKILL %s (%s): %w", r.unit.Containers[idx].Name, cid, err))
			}
			apply(lifecycle.Event{Kind: lifecycle.EvKillSent, NowMs: nowMs(), ContainerIndex: idx})

		case lifecycle.ActionDeleteTask:
			idx := act.ContainerIndex
			cid := containerIDs[idx]
			opCtx, cancel := cleanupOpCtx()
			err := r.runtime.DeleteTask(opCtx, cid)
			cancel()
			if err != nil {
				recordCleanupErr(fmt.Errorf("delete task %s (%s): %w", r.unit.Containers[idx].Name, cid, err))
			}
			apply(lifecycle.Event{Kind: lifecycle.EvTaskDeleted, NowMs: nowMs(), ContainerIndex: idx, OK: err == nil})

		case lifecycle.ActionDeleteContainer:
			idx := act.ContainerIndex
			cid := containerIDs[idx]
			opCtx, cancel := cleanupOpCtx()
			err := r.runtime.DeleteContainer(opCtx, cid)
			cancel()
			if err != nil {
				recordCleanupErr(fmt.Errorf("delete container %s (%s): %w", r.unit.Containers[idx].Name, cid, err))
			}
			apply(lifecycle.Event{Kind: lifecycle.EvContainerDeleted, NowMs: nowMs(), ContainerIndex: idx, OK: err == nil})

		case lifecycle.ActionDelCNI:
			opCtx, cancel := cleanupOpCtx()
			err := r.cni.Del(opCtx, act.CNIIndex, r.unit.ID, netnsPath, cniLastResult)
			cancel()
			if err != nil {
				recordCleanupErr(fmt.Errorf("cni del step %d for %s: %w", act.CNIIndex, r.unit.ID, err))
			}
			apply(lifecycle.Event{Kind: lifecycle.EvCNIDeleted, NowMs: nowMs(), CNIIndex: act.CNIIndex, OK: err == nil})

		case lifecycle.ActionRemoveNetns:
			opCtx, cancel := cleanupOpCtx()
			err := r.netns.Remove(opCtx, r.unit.ID)
			cancel()
			if err != nil {
				recordCleanupErr(fmt.Errorf("remove netns %s: %w", r.unit.ID, err))
			}
			netnsPath = ""
			cniLastResult = nil
			apply(lifecycle.Event{Kind: lifecycle.EvNetnsRemoved, NowMs: nowMs(), OK: err == nil})
		}
	}

	return st, combineRunErrors(setupErr, cleanupErrs)
}

func combineRunErrors(setupErr error, cleanupErrs []error) error {
	if setupErr == nil && len(cleanupErrs) == 0 {
		return nil
	}
	errs := make([]error, 0, 1+len(cleanupErrs))
	if setupErr != nil {
		errs = append(errs, setupErr)
	}
	errs = append(errs, cleanupErrs...)
	return errors.Join(errs...)
}
