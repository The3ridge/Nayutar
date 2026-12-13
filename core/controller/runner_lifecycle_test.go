package controller_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

type scriptedRand struct {
	mu       sync.Mutex
	values   []int64
	idx      int
	fallback sim.Rand
}

func (r *scriptedRand) Uint64() uint64 {
	return r.fallback.Uint64()
}

func (r *scriptedRand) Int64N(n int64) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.idx < len(r.values) {
		v := r.values[r.idx]
		r.idx++
		if v < 0 {
			return 0
		}
		if v >= n {
			return n - 1
		}
		return v
	}
	return r.fallback.Int64N(n)
}

func (r *scriptedRand) Fill(p []byte) {
	r.fallback.Fill(p)
}

type plainAfterClock struct {
	fc         *sim.FakeClock
	afterCalls atomic.Int64
}

func (c *plainAfterClock) Now() time.Time {
	return c.fc.Now()
}

func (c *plainAfterClock) After(d time.Duration) <-chan time.Time {
	c.afterCalls.Add(1)
	return c.fc.After(d)
}

func TestControllerRunLifecycleStaleTermStepDown(t *testing.T) {
	t.Run("NilOnStaleTermStepsDownWithoutCallerCancel", func(t *testing.T) {
		cases := []struct {
			name string
			err  error
		}{
			{"wrapped leader.ErrStaleTerm", fmt.Errorf("apply unit: %w", leader.ErrStaleTerm)},
			{"wire 412 staleTerm", &wire.Error{Kind: wire.KindStaleTerm, Status: http.StatusPreconditionFailed, Path: "/sys/leaders/reconciler/term", Message: "leader term is stale"}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					cl := newTestCluster(t, "acme", 901)
					mgr, err := watchcache.NewManager(cl.root, watchcache.Config{
						Clock:            cl.clock,
						ProgressInterval: time.Hour,
						BookmarkInterval: time.Hour,
					})
					if err != nil {
						t.Fatalf("watchcache.NewManager: %v", err)
					}
					defer mgr.Close()

					wlCache, err := mgr.Objects("acme", work.GroupWork, work.KindWorkload)
					if err != nil {
						t.Fatalf("mgr.Objects(workload): %v", err)
					}
					wlClient, err := controller.NewScopedClient(controller.ClientConfig{
						Scope:     controller.WorkloadControllerScope("acme"),
						Principal: pWorkload,
						Backend:   cl.backend,
						Clock:     cl.clock,
						Rand:      cl.rand,
					})
					if err != nil {
						t.Fatalf("NewScopedClient: %v", err)
					}

					var mu sync.Mutex
					var reconciled []string
					ctrl, err := controller.NewController(controller.RunnerConfig{
						Client:         wlClient,
						Clock:          cl.clock,
						Rand:           sim.NewDetRand(902),
						ResyncInterval: 500 * time.Millisecond,
						Watches: []controller.WatchSource{
							{Tenant: "acme", Group: work.GroupWork, Kind: work.KindWorkload, Cache: wlCache},
						},
						OnStaleTerm: nil,
						Reconcile: func(_ context.Context, key string) error {
							mu.Lock()
							reconciled = append(reconciled, key)
							mu.Unlock()
							return tc.err
						},
					})
					if err != nil {
						t.Fatalf("NewController: %v", err)
					}

					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()

					errCh := make(chan error, 1)
					go func() {
						errCh <- ctrl.Run(ctx)
					}()
					synctest.Wait()

					ctrl.Enqueue("k1")
					ctrl.Enqueue("k2")
					synctest.Wait()

					var runErr error
					select {
					case runErr = <-errCh:
					default:
						cancel()
						synctest.Wait()
						<-errCh
						t.Fatal("Controller.Run remained alive as a zombie after ErrStaleTerm with nil OnStaleTerm")
					}

					if !errors.Is(runErr, leader.ErrStaleTerm) {
						t.Fatalf("Controller.Run = %v, want leader.ErrStaleTerm", runErr)
					}
					if ctx.Err() != nil {
						t.Fatalf("caller ctx.Err() = %v, want nil", ctx.Err())
					}
					mu.Lock()
					gotKeys := append([]string(nil), reconciled...)
					mu.Unlock()
					if len(gotKeys) != 1 || gotKeys[0] != "k1" {
						t.Fatalf("reconciled keys = %v, want [k1]", gotKeys)
					}
					if got := ctrl.Core().Attempts("k1"); got != 0 {
						t.Fatalf("Attempts(k1) = %d, want 0", got)
					}
				})
			})
		}
	})

	t.Run("OnStaleTermCancelingCtxStillReturnsStaleTerm", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cl := newTestCluster(t, "acme", 905)
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   cl.backend,
				Clock:     cl.clock,
				Rand:      cl.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client:         wlClient,
				Clock:          cl.clock,
				Rand:           sim.NewDetRand(906),
				ResyncInterval: -1,
				Reconcile: func(context.Context, string) error {
					return leader.ErrStaleTerm
				},
				OnStaleTerm: func() {
					cancel()
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			ctrl.Enqueue("k1")
			runErr := ctrl.Run(ctx)
			if !errors.Is(runErr, leader.ErrStaleTerm) {
				t.Fatalf("Controller.Run = %v, want leader.ErrStaleTerm", runErr)
			}
			if !errors.Is(ctx.Err(), context.Canceled) {
				t.Fatalf("caller ctx.Err() = %v, want context.Canceled", ctx.Err())
			}
		})
	})

	t.Run("CallerCtxEndedFirstReturnsCtxErr", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cl := newTestCluster(t, "acme", 903)
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   cl.backend,
				Clock:     cl.clock,
				Rand:      cl.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			entered := make(chan struct{})
			release := make(chan struct{})
			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client:         wlClient,
				Clock:          cl.clock,
				Rand:           sim.NewDetRand(904),
				ResyncInterval: -1,
				Reconcile: func(rctx context.Context, _ string) error {
					close(entered)
					<-release
					<-rctx.Done()
					return leader.ErrStaleTerm
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			errCh := make(chan error, 1)
			go func() {
				errCh <- ctrl.Run(ctx)
			}()
			ctrl.Enqueue("k1")
			<-entered
			cancel()
			close(release)
			synctest.Wait()

			runErr := <-errCh
			if !errors.Is(runErr, context.Canceled) {
				t.Fatalf("Controller.Run = %v, want context.Canceled", runErr)
			}
			if errors.Is(runErr, leader.ErrStaleTerm) {
				t.Fatalf("Controller.Run = %v, must not return ErrStaleTerm when caller ctx ended first", runErr)
			}
		})
	})
}

func TestRunnerCoreLifecycleAttemptsResetOnFailClosedAndStaleTerm(t *testing.T) {
	t.Run("FailClosedResetsAttempts", func(t *testing.T) {
		var nextErr error
		rc, err := controller.NewRunnerCore(controller.RunnerCoreConfig{
			Rand:            sim.NewDetRand(910),
			RequeueDelay:    20 * time.Millisecond,
			RequeueMaxDelay: 160 * time.Millisecond,
			Reconcile: func(context.Context, string) error {
				return nextErr
			},
		})
		if err != nil {
			t.Fatalf("NewRunnerCore: %v", err)
		}

		requeueErrs := []error{
			controller.ErrConflictBudgetExhausted,
			&ownership.Error{Code: ownership.CodeIndeterminateOutcome},
			resource.ErrReadFailed,
		}
		for i, rerr := range requeueErrs {
			nextErr = rerr
			rc.Enqueue("k1")
			res := rc.Step(context.Background())
			if !res.Requeue || rc.Attempts("k1") != i+1 {
				t.Fatalf("step %d: res=%+v attempts=%d", i, res, rc.Attempts("k1"))
			}
		}

		nextErr = resource.ErrReadFailed
		rc.Enqueue("k2")
		_ = rc.Step(context.Background())
		if got := rc.Attempts("k2"); got != 1 {
			t.Fatalf("Attempts(k2) = %d, want 1", got)
		}

		nextErr = &ownership.Error{Code: ownership.CodeOwnershipConflict}
		rc.Enqueue("k1")
		res := rc.Step(context.Background())
		if res.Requeue || res.Delay != 0 {
			t.Fatalf("fail-closed step = %+v, want Requeue=false Delay=0", res)
		}
		if got := rc.Attempts("k1"); got != 0 {
			t.Fatalf("Attempts(k1) after fail-closed = %d, want 0", got)
		}
		if got := rc.Attempts("k2"); got != 1 {
			t.Fatalf("Attempts(k2) changed to %d, want 1", got)
		}

		nextErr = controller.ErrConflictBudgetExhausted
		rc.Enqueue("k1")
		res = rc.Step(context.Background())
		if !res.Requeue || res.Delay < 10*time.Millisecond || res.Delay > 20*time.Millisecond {
			t.Fatalf("first requeue after reset = %+v, want delay in [10ms, 20ms]", res)
		}
		if got := rc.Attempts("k1"); got != 1 {
			t.Fatalf("Attempts(k1) after fresh requeue = %d, want 1", got)
		}
	})

	t.Run("StaleTermResetsAttempts", func(t *testing.T) {
		cases := []struct {
			name string
			err  error
		}{
			{"direct leader.ErrStaleTerm", leader.ErrStaleTerm},
			{"wire 412 staleTerm", &wire.Error{Kind: wire.KindStaleTerm, Status: http.StatusPreconditionFailed, Message: "leader term is stale"}},
			{"joined read failure + staleTerm", errors.Join(resource.ErrReadFailed, leader.ErrStaleTerm)},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var nextErr error
				var attemptsInHook int
				var rc *controller.RunnerCore
				var err error
				rc, err = controller.NewRunnerCore(controller.RunnerCoreConfig{
					Rand:            sim.NewDetRand(911),
					RequeueDelay:    20 * time.Millisecond,
					RequeueMaxDelay: 160 * time.Millisecond,
					Reconcile: func(context.Context, string) error {
						return nextErr
					},
					OnStaleTerm: func() {
						attemptsInHook = rc.Attempts("k1")
					},
				})
				if err != nil {
					t.Fatalf("NewRunnerCore: %v", err)
				}

				nextErr = controller.ErrConflictBudgetExhausted
				for range 3 {
					rc.Enqueue("k1")
					_ = rc.Step(context.Background())
				}
				if got := rc.Attempts("k1"); got != 3 {
					t.Fatalf("Attempts(k1) before staleTerm = %d, want 3", got)
				}

				nextErr = tc.err
				rc.Enqueue("k1")
				res := rc.Step(context.Background())
				if res.Requeue || res.Delay != 0 {
					t.Fatalf("staleTerm step = %+v, want Requeue=false Delay=0", res)
				}
				if attemptsInHook != 0 {
					t.Fatalf("Attempts(k1) inside OnStaleTerm = %d, want 0", attemptsInHook)
				}
				if got := rc.Attempts("k1"); got != 0 {
					t.Fatalf("Attempts(k1) after staleTerm = %d, want 0", got)
				}

				if req, _ := rc.DecideRequeue("k3", resource.ErrReadFailed); !req || rc.Attempts("k3") != 1 {
					t.Fatalf("Attempts(k3) = %d, want 1", rc.Attempts("k3"))
				}
				if req, delay := rc.DecideRequeue("k3", tc.err); req || delay != 0 || rc.Attempts("k3") != 0 {
					t.Fatalf("DecideRequeue(k3, staleTerm) = (%v, %v) attempts=%d, want (false, 0, 0)", req, delay, rc.Attempts("k3"))
				}
			})
		}
	})
}

func TestControllerRunLifecycleRequeueTimersBoundedAndCoalesced(t *testing.T) {
	t.Run("RepeatedFailuresSameKeyBoundPendingTimers", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cl := newTestCluster(t, "acme", 920)
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   cl.backend,
				Clock:     cl.clock,
				Rand:      cl.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			var calls atomic.Int32
			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client:          wlClient,
				Clock:           cl.clock,
				Rand:            sim.NewDetRand(921),
				RequeueDelay:    100 * time.Millisecond,
				RequeueMaxDelay: 400 * time.Millisecond,
				ResyncInterval:  -1,
				Reconcile: func(context.Context, string) error {
					calls.Add(1)
					return controller.ErrConflictBudgetExhausted
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			errCh := make(chan error, 1)
			go func() {
				errCh <- ctrl.Run(ctx)
			}()
			stopped := false
			defer func() {
				if !stopped {
					cancel()
					synctest.Wait()
					<-errCh
				}
			}()
			synctest.Wait()

			for i := 1; i <= 15; i++ {
				ctrl.Enqueue("hot-key")
				synctest.Wait()
				if got := calls.Load(); got != int32(i) {
					t.Fatalf("iteration %d: calls = %d, want %d", i, got, i)
				}
				if pending := cl.clock.PendingTimers(); pending != 1 {
					t.Fatalf("iteration %d: PendingTimers = %d, want 1", i, pending)
				}
			}

			// First delay lies in [50ms, 100ms]; advancing 100ms must fire the coalesced deadline.
			cl.clock.Advance(100 * time.Millisecond)
			synctest.Wait()
			if got := calls.Load(); got < 16 {
				t.Fatalf("coalesced requeue did not fire within 100ms: calls = %d", got)
			}
			if pending := cl.clock.PendingTimers(); pending != 1 {
				t.Fatalf("PendingTimers after requeue fire = %d, want 1", pending)
			}

			stopped = true
			cancel()
			synctest.Wait()
			if runErr := <-errCh; !errors.Is(runErr, context.Canceled) {
				t.Fatalf("Controller.Run = %v, want context.Canceled", runErr)
			}
			if pending := cl.clock.PendingTimers(); pending != 0 {
				t.Fatalf("PendingTimers after shutdown = %d, want 0", pending)
			}
		})
	})

	t.Run("CoalesceKeepsEarliestDeadlineInBothDirections", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cl := newTestCluster(t, "acme", 922)
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   cl.backend,
				Clock:     cl.clock,
				Rand:      cl.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			// With RequeueDelay = RequeueMaxDelay = 100ms, jitterDuration picks in [50ms, 100ms].
			// Scripted Int64N offsets:
			//   call 1 at T=0:    +50ms -> delay 100ms (deadline T=100ms)
			//   call 2 at T=10ms: +0ms  -> delay 50ms  (deadline T=60ms, earlier -> replaces T=100ms)
			//   call 3 at T=60ms: returns nil (converges)
			rnd := &scriptedRand{
				values:   []int64{int64(50 * time.Millisecond), 0},
				fallback: sim.NewDetRand(923),
			}
			var calls atomic.Int32
			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client:          wlClient,
				Clock:           cl.clock,
				Rand:            rnd,
				RequeueDelay:    100 * time.Millisecond,
				RequeueMaxDelay: 100 * time.Millisecond,
				ResyncInterval:  -1,
				Reconcile: func(context.Context, string) error {
					if calls.Add(1) <= 2 {
						return resource.ErrReadFailed
					}
					return nil
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			errCh := make(chan error, 1)
			go func() {
				errCh <- ctrl.Run(ctx)
			}()
			stopped := false
			defer func() {
				if !stopped {
					cancel()
					synctest.Wait()
					<-errCh
				}
			}()
			synctest.Wait()

			ctrl.Enqueue("k")
			synctest.Wait()
			if calls.Load() != 1 || cl.clock.PendingTimers() != 1 {
				t.Fatalf("after call 1: calls=%d pending=%d, want 1/1", calls.Load(), cl.clock.PendingTimers())
			}

			cl.clock.Advance(10 * time.Millisecond)
			ctrl.Enqueue("k")
			synctest.Wait()
			if calls.Load() != 2 || cl.clock.PendingTimers() != 1 {
				t.Fatalf("after call 2: calls=%d pending=%d, want 2/1", calls.Load(), cl.clock.PendingTimers())
			}

			cl.clock.Advance(49 * time.Millisecond)
			synctest.Wait()
			if calls.Load() != 2 {
				t.Fatalf("fired early at T=59ms: calls=%d, want 2", calls.Load())
			}

			cl.clock.Advance(1 * time.Millisecond)
			synctest.Wait()
			if calls.Load() != 3 {
				t.Fatalf("did not fire at T=60ms: calls=%d, want 3", calls.Load())
			}
			if pending := cl.clock.PendingTimers(); pending != 0 {
				t.Fatalf("PendingTimers after convergence = %d, want 0", pending)
			}

			cl.clock.Advance(100 * time.Millisecond)
			synctest.Wait()
			if calls.Load() != 3 {
				t.Fatalf("superseded T=100ms timer fired: calls=%d, want 3", calls.Load())
			}

			stopped = true
			cancel()
			synctest.Wait()
			<-errCh
		})
	})

	t.Run("PlainClockFallbackBoundsTimersAndShutsDownCleanly", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cl := newTestCluster(t, "acme", 924)
			pclk := &plainAfterClock{fc: cl.clock}
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   cl.backend,
				Clock:     pclk,
				Rand:      cl.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			var calls atomic.Int32
			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client:          wlClient,
				Clock:           pclk,
				Rand:            sim.NewDetRand(925),
				RequeueDelay:    40 * time.Millisecond,
				RequeueMaxDelay: 200 * time.Millisecond,
				ResyncInterval:  -1,
				Reconcile: func(context.Context, string) error {
					if calls.Add(1) <= 6 {
						return controller.ErrConflictBudgetExhausted
					}
					return nil
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			errCh := make(chan error, 1)
			go func() {
				errCh <- ctrl.Run(ctx)
			}()
			stopped := false
			defer func() {
				if !stopped {
					cancel()
					synctest.Wait()
					<-errCh
				}
			}()
			synctest.Wait()

			// 5 immediate failures at T=0; exponential backoff yields later deadlines,
			// so the coalesced deadline stays at attempt 1's deadline and calls After once.
			for range 5 {
				ctrl.Enqueue("k")
				synctest.Wait()
			}
			if got := pclk.afterCalls.Load(); got != 1 {
				t.Fatalf("plain Clock After calls = %d, want 1", got)
			}

			cl.clock.Advance(40 * time.Millisecond)
			synctest.Wait()
			if got := calls.Load(); got != 6 {
				t.Fatalf("calls after first deadline = %d, want 6", got)
			}

			stopped = true
			cancel()
			synctest.Wait()
			if runErr := <-errCh; !errors.Is(runErr, context.Canceled) {
				t.Fatalf("Controller.Run = %v, want context.Canceled", runErr)
			}
		})
	})

	t.Run("FailClosedOrSuccessCancelsPendingRequeueTimer", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cl := newTestCluster(t, "acme", 926)
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   cl.backend,
				Clock:     cl.clock,
				Rand:      cl.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			var calls atomic.Int32
			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client:          wlClient,
				Clock:           cl.clock,
				Rand:            sim.NewDetRand(927),
				RequeueDelay:    100 * time.Millisecond,
				RequeueMaxDelay: 100 * time.Millisecond,
				ResyncInterval:  -1,
				Reconcile: func(context.Context, string) error {
					if calls.Add(1) == 1 {
						return resource.ErrReadFailed
					}
					return &ownership.Error{Code: ownership.CodeOwnershipConflict}
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			errCh := make(chan error, 1)
			go func() {
				errCh <- ctrl.Run(ctx)
			}()
			stopped := false
			defer func() {
				if !stopped {
					cancel()
					synctest.Wait()
					<-errCh
				}
			}()
			synctest.Wait()

			ctrl.Enqueue("k")
			synctest.Wait()
			if pending := cl.clock.PendingTimers(); pending != 1 {
				t.Fatalf("PendingTimers after requeueable failure = %d, want 1", pending)
			}

			cl.clock.Advance(10 * time.Millisecond)
			ctrl.Enqueue("k")
			synctest.Wait()
			if pending := cl.clock.PendingTimers(); pending != 0 {
				t.Fatalf("PendingTimers after fail-closed = %d, want 0", pending)
			}
			if got := ctrl.Core().Attempts("k"); got != 0 {
				t.Fatalf("Attempts(k) after fail-closed = %d, want 0", got)
			}

			cl.clock.Advance(200 * time.Millisecond)
			synctest.Wait()
			if got := calls.Load(); got != 2 {
				t.Fatalf("canceled timer fired spuriously: calls = %d, want 2", got)
			}

			stopped = true
			cancel()
			synctest.Wait()
			<-errCh
		})
	})

	t.Run("MultipleKeysKeepAtMostOneTimerPerKeyAndConverge", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cl := newTestCluster(t, "acme", 928)
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   cl.backend,
				Clock:     cl.clock,
				Rand:      cl.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			var (
				mu     sync.Mutex
				counts = map[string]int{}
			)
			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client:          wlClient,
				Clock:           cl.clock,
				Rand:            sim.NewDetRand(929),
				RequeueDelay:    40 * time.Millisecond,
				RequeueMaxDelay: 160 * time.Millisecond,
				ResyncInterval:  -1,
				Reconcile: func(_ context.Context, key string) error {
					mu.Lock()
					counts[key]++
					n := counts[key]
					mu.Unlock()
					if n == 1 {
						return resource.ErrReadFailed
					}
					return nil
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			errCh := make(chan error, 1)
			go func() {
				errCh <- ctrl.Run(ctx)
			}()
			stopped := false
			defer func() {
				if !stopped {
					cancel()
					synctest.Wait()
					<-errCh
				}
			}()
			synctest.Wait()

			const nKeys = 8
			for i := range nKeys {
				ctrl.Enqueue(fmt.Sprintf("k-%d", i))
			}
			synctest.Wait()
			if pending := cl.clock.PendingTimers(); pending != 1 {
				t.Fatalf("PendingTimers for %d keys = %d, want 1", nKeys, pending)
			}

			cl.clock.Advance(40 * time.Millisecond)
			synctest.Wait()
			mu.Lock()
			for i := range nKeys {
				k := fmt.Sprintf("k-%d", i)
				if counts[k] != 2 {
					t.Errorf("key %s calls = %d, want 2", k, counts[k])
				}
			}
			mu.Unlock()
			if pending := cl.clock.PendingTimers(); pending != 0 {
				t.Fatalf("PendingTimers after all keys converged = %d, want 0", pending)
			}

			stopped = true
			cancel()
			synctest.Wait()
			<-errCh
		})
	})
}

func TestControllerRunLifecycleSingleUse(t *testing.T) {
	t.Run("ConcurrentSecondRunReturnsErrAlreadyRunAndLeavesFirstUnaffected", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cl := newTestCluster(t, "acme", 930)
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   cl.backend,
				Clock:     cl.clock,
				Rand:      cl.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			var k0Calls atomic.Int32
			entered := make(chan struct{})
			release := make(chan struct{})
			var enteredOnce sync.Once
			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client:         wlClient,
				Clock:          cl.clock,
				Rand:           sim.NewDetRand(931),
				ResyncInterval: -1,
				Reconcile: func(rctx context.Context, key string) error {
					if key == "k0" {
						k0Calls.Add(1)
						return nil
					}
					enteredOnce.Do(func() { close(entered) })
					<-release
					<-rctx.Done()
					return leader.ErrStaleTerm
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			ctx1, cancel1 := context.WithCancel(context.Background())
			errCh1 := make(chan error, 1)
			go func() {
				errCh1 <- ctrl.Run(ctx1)
			}()
			synctest.Wait()

			ctx2, cancel2 := context.WithCancel(context.Background())
			errCh2 := make(chan error, 1)
			go func() {
				errCh2 <- ctrl.Run(ctx2)
			}()
			synctest.Wait()

			var err2 error
			select {
			case err2 = <-errCh2:
			default:
				cancel2()
				synctest.Wait()
				err2 = <-errCh2
				cancel1()
				synctest.Wait()
				err1 := <-errCh1
				t.Fatalf("second concurrent Run blocked instead of returning ErrAlreadyRun immediately (err2=%v, err1=%v)", err2, err1)
			}
			cancel2()
			if !errors.Is(err2, controller.ErrAlreadyRun) {
				cancel1()
				synctest.Wait()
				<-errCh1
				t.Fatalf("second concurrent Run = %v, want ErrAlreadyRun", err2)
			}

			canceledCtx, cancelImmediate := context.WithCancel(context.Background())
			cancelImmediate()
			if err3 := ctrl.Run(canceledCtx); !errors.Is(err3, controller.ErrAlreadyRun) {
				cancel1()
				synctest.Wait()
				<-errCh1
				t.Fatalf("concurrent Run with canceled ctx = %v, want ErrAlreadyRun", err3)
			}

			ctrl.Enqueue("k0")
			synctest.Wait()
			if got := k0Calls.Load(); got != 1 {
				cancel1()
				synctest.Wait()
				<-errCh1
				t.Fatalf("k0 reconcile calls after rejected second Run = %d, want 1", got)
			}

			ctrl.Enqueue("k1")
			<-entered
			cancel1()
			close(release)
			synctest.Wait()

			err1 := <-errCh1
			if !errors.Is(err1, context.Canceled) {
				t.Fatalf("first Run = %v, want context.Canceled", err1)
			}
			if errors.Is(err1, leader.ErrStaleTerm) {
				t.Fatalf("first Run = %v, must not return ErrStaleTerm when caller ctx ended first", err1)
			}
		})
	})

	t.Run("SecondRunAfterCompletedRunReturnsErrAlreadyRun", func(t *testing.T) {
		t.Run("AfterContextCanceled", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cl := newTestCluster(t, "acme", 932)
				wlClient, err := controller.NewScopedClient(controller.ClientConfig{
					Scope:     controller.WorkloadControllerScope("acme"),
					Principal: pWorkload,
					Backend:   cl.backend,
					Clock:     cl.clock,
					Rand:      cl.rand,
				})
				if err != nil {
					t.Fatalf("NewScopedClient: %v", err)
				}

				ctrl, err := controller.NewController(controller.RunnerConfig{
					Client:         wlClient,
					Clock:          cl.clock,
					Rand:           sim.NewDetRand(933),
					ResyncInterval: -1,
					Reconcile: func(context.Context, string) error {
						return nil
					},
				})
				if err != nil {
					t.Fatalf("NewController: %v", err)
				}

				ctx1, cancel1 := context.WithCancel(context.Background())
				errCh1 := make(chan error, 1)
				go func() {
					errCh1 <- ctrl.Run(ctx1)
				}()
				synctest.Wait()
				cancel1()
				synctest.Wait()
				if err1 := <-errCh1; !errors.Is(err1, context.Canceled) {
					t.Fatalf("first Run = %v, want context.Canceled", err1)
				}

				ctx2, cancel2 := context.WithCancel(context.Background())
				errCh2 := make(chan error, 1)
				go func() {
					errCh2 <- ctrl.Run(ctx2)
				}()
				synctest.Wait()

				var err2 error
				select {
				case err2 = <-errCh2:
				default:
					cancel2()
					synctest.Wait()
					err2 = <-errCh2
					t.Fatalf("second Run after context cancel blocked instead of returning ErrAlreadyRun immediately (err2=%v)", err2)
				}
				cancel2()
				if !errors.Is(err2, controller.ErrAlreadyRun) {
					t.Fatalf("second Run after context cancel = %v, want ErrAlreadyRun", err2)
				}
			})
		})

		t.Run("AfterStaleTermStepDown", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cl := newTestCluster(t, "acme", 934)
				wlClient, err := controller.NewScopedClient(controller.ClientConfig{
					Scope:     controller.WorkloadControllerScope("acme"),
					Principal: pWorkload,
					Backend:   cl.backend,
					Clock:     cl.clock,
					Rand:      cl.rand,
				})
				if err != nil {
					t.Fatalf("NewScopedClient: %v", err)
				}

				ctrl, err := controller.NewController(controller.RunnerConfig{
					Client:         wlClient,
					Clock:          cl.clock,
					Rand:           sim.NewDetRand(935),
					ResyncInterval: -1,
					Reconcile: func(context.Context, string) error {
						return leader.ErrStaleTerm
					},
				})
				if err != nil {
					t.Fatalf("NewController: %v", err)
				}

				ctrl.Enqueue("k1")
				if err1 := ctrl.Run(context.Background()); !errors.Is(err1, leader.ErrStaleTerm) {
					t.Fatalf("first Run = %v, want leader.ErrStaleTerm", err1)
				}

				ctx2, cancel2 := context.WithCancel(context.Background())
				errCh2 := make(chan error, 1)
				go func() {
					errCh2 <- ctrl.Run(ctx2)
				}()
				synctest.Wait()

				var err2 error
				select {
				case err2 = <-errCh2:
				default:
					cancel2()
					synctest.Wait()
					err2 = <-errCh2
					t.Fatalf("second Run after stale-term step-down blocked instead of returning ErrAlreadyRun immediately (err2=%v)", err2)
				}
				cancel2()
				if !errors.Is(err2, controller.ErrAlreadyRun) {
					t.Fatalf("second Run after stale-term step-down = %v, want ErrAlreadyRun", err2)
				}
			})
		})
	})
}
