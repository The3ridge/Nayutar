package controller_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

type staleTermBackend struct {
	controller.Backend
	staleErr          error
	applyCalls        atomic.Int32
	pruneCalls        atomic.Int32
	applyExactCalls   atomic.Int32
	deleteCalls       atomic.Int32
	updateStatusCalls atomic.Int32
	patchStatusCalls  atomic.Int32
}

func (b *staleTermBackend) Apply(ctx context.Context, tenantName string, principal identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.applyCalls.Add(1)
	if b.staleErr != nil {
		return resource.ApplyResult{}, b.staleErr
	}
	return b.Backend.Apply(ctx, tenantName, principal, decl, opts)
}

func (b *staleTermBackend) Prune(ctx context.Context, tenantName string, principal identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.pruneCalls.Add(1)
	if b.staleErr != nil {
		return resource.ApplyResult{}, b.staleErr
	}
	return b.Backend.Prune(ctx, tenantName, principal, decl, opts)
}

func (b *staleTermBackend) ApplyExact(ctx context.Context, tenantName string, principal identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.applyExactCalls.Add(1)
	if b.staleErr != nil {
		return resource.ApplyResult{}, b.staleErr
	}
	return b.Backend.ApplyExact(ctx, tenantName, principal, decl, opts)
}

func (b *staleTermBackend) Delete(ctx context.Context, tenantName string, obj keyspace.Object, rev int64) error {
	b.deleteCalls.Add(1)
	if b.staleErr != nil {
		return b.staleErr
	}
	return b.Backend.Delete(ctx, tenantName, obj, rev)
}

func (b *staleTermBackend) UpdateStatus(ctx context.Context, tenantName string, cand lkal.Record) (lkal.Record, error) {
	b.updateStatusCalls.Add(1)
	if b.staleErr != nil {
		return lkal.Record{}, b.staleErr
	}
	return b.Backend.UpdateStatus(ctx, tenantName, cand)
}

func (b *staleTermBackend) PatchStatus(ctx context.Context, tenantName string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
	b.patchStatusCalls.Add(1)
	if b.staleErr != nil {
		return lkal.Record{}, b.staleErr
	}
	return b.Backend.PatchStatus(ctx, tenantName, obj, ops)
}

func TestStaleTermErrorClassification(t *testing.T) {
	wire412 := &wire.Error{
		Kind:    wire.KindStaleTerm,
		Status:  http.StatusPreconditionFailed,
		Path:    "/sys/leaders/reconciler/term",
		Message: "leader term is stale",
	}
	cases := []struct {
		name string
		err  error
	}{
		{"leader.ErrStaleTerm", leader.ErrStaleTerm},
		{"wrapped leader.ErrStaleTerm", fmt.Errorf("txn: %w", leader.ErrStaleTerm)},
		{"wire.ErrStaleTerm", wire.ErrStaleTerm},
		{"wire 412 staleTerm", wire412},
		{"ErrReadFailed wrapping ErrStaleTerm", fmt.Errorf("%w: %w", resource.ErrReadFailed, leader.ErrStaleTerm)},
		{"joined ErrReadFailed and ErrStaleTerm", errors.Join(resource.ErrReadFailed, leader.ErrStaleTerm)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := controller.ClassifyWriteError(tc.err); got != controller.DispositionFailClosed {
				t.Fatalf("ClassifyWriteError = %v, want DispositionFailClosed", got)
			}
			if controller.ShouldRequeueError(tc.err) {
				t.Fatalf("ShouldRequeueError = true, want false")
			}
			if !errors.Is(tc.err, leader.ErrStaleTerm) {
				t.Fatalf("errors.Is(..., leader.ErrStaleTerm) = false")
			}
		})
	}
	if controller.IsReadFailure(fmt.Errorf("%w: %w", resource.ErrReadFailed, leader.ErrStaleTerm)) {
		t.Fatal("IsReadFailure must exclude ErrStaleTerm")
	}
	if controller.IsReadFailure(wire412) {
		t.Fatal("IsReadFailure must exclude wire 412 staleTerm")
	}
}

func TestIsReadFailureAndPostIndeterminateExcludeJoinedStaleTerm(t *testing.T) {
	wire412 := &wire.Error{
		Kind:    wire.KindStaleTerm,
		Status:  http.StatusPreconditionFailed,
		Path:    "/sys/leaders/reconciler/term",
		Message: "leader term is stale",
	}
	wire503 := &wire.Error{
		Kind:    wire.KindUnavailable,
		Status:  http.StatusServiceUnavailable,
		Message: "store unavailable",
	}
	k502 := &ownership.Error{
		Code:   ownership.CodeIndeterminateOutcome,
		Detail: "injected K502",
	}

	cases := []struct {
		name            string
		err             error
		wantReadFailure bool
		wantWrapK502    bool
	}{
		{
			name:            "joined ErrReadFailed and ErrStaleTerm",
			err:             errors.Join(resource.ErrReadFailed, leader.ErrStaleTerm),
			wantReadFailure: false,
			wantWrapK502:    false,
		},
		{
			name:            "joined ErrStaleTerm and ErrReadFailed",
			err:             errors.Join(leader.ErrStaleTerm, resource.ErrReadFailed),
			wantReadFailure: false,
			wantWrapK502:    false,
		},
		{
			name:            "joined ErrReadFailed and wire 412 staleTerm",
			err:             errors.Join(resource.ErrReadFailed, wire412),
			wantReadFailure: false,
			wantWrapK502:    false,
		},
		{
			name:            "joined wire 503 and ErrStaleTerm",
			err:             errors.Join(wire503, leader.ErrStaleTerm),
			wantReadFailure: false,
			wantWrapK502:    false,
		},
		{
			name:            "wrapped join of ErrReadFailed and ErrStaleTerm",
			err:             fmt.Errorf("re-read: %w", errors.Join(resource.ErrReadFailed, leader.ErrStaleTerm)),
			wantReadFailure: false,
			wantWrapK502:    false,
		},
		{
			name:            "joined context.DeadlineExceeded and ErrStaleTerm",
			err:             errors.Join(context.DeadlineExceeded, leader.ErrStaleTerm),
			wantReadFailure: false,
			wantWrapK502:    false,
		},
		{
			name:            "ordinary ErrReadFailed still wraps post-K502",
			err:             resource.ErrReadFailed,
			wantReadFailure: true,
			wantWrapK502:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := controller.IsReadFailure(tc.err); got != tc.wantReadFailure {
				t.Errorf("IsReadFailure = %t, want %t", got, tc.wantReadFailure)
			}

			ctx := context.Background()
			cl := newTestCluster(t, "acme", 710)
			wlDoc, err := cl.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil))
			if err != nil {
				t.Fatalf("create workload: %v", err)
			}
			uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
			uDoc, err := cl.objects.Create(ctx, pAdmin, makeUnitEnv("web-0", "web", controller.EnvelopeUID(wlDoc), "app:v1"))
			if err != nil {
				t.Fatalf("create unit: %v", err)
			}

			var applyCalls atomic.Int32
			fb := &faultBackend{
				Backend: cl.backend,
				onApply: func(int, context.Context, string, identity.Principal, lkal.Record, resource.ApplyOptions) (resource.ApplyResult, error) {
					if applyCalls.Add(1) == 1 {
						return resource.ApplyResult{}, k502
					}
					return resource.ApplyResult{}, errors.New("unexpected second apply")
				},
			}
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:               controller.WorkloadControllerScope("acme"),
				Principal:           pWorkload,
				Backend:             fb,
				Clock:               cl.clock,
				Rand:                cl.rand,
				MaxImmediateRetries: 5,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			uSpec := uDoc.Fields[1].Value.(lkal.Record)
			computeCalls := 0
			_, gotErr := wlClient.CheckThenApply(ctx, "acme", uObj, &uDoc, func(*lkal.Record) (lkal.Record, bool, error) {
				computeCalls++
				if computeCalls == 1 {
					return uSpec, true, nil
				}
				return lkal.Record{}, false, tc.err
			})
			if gotErr == nil {
				t.Fatal("CheckThenApply returned nil error")
			}
			if got := errors.Is(gotErr, ownership.ErrIndeterminateOutcome); got != tc.wantWrapK502 {
				t.Fatalf("post-K502 Is(ErrIndeterminateOutcome) = %t, want %t (err=%v)", got, tc.wantWrapK502, gotErr)
			}
			if !tc.wantWrapK502 && !errors.Is(gotErr, leader.ErrStaleTerm) {
				t.Fatalf("post-K502 err = %v, want leader.ErrStaleTerm", gotErr)
			}
		})
	}
}

func makeUnitEnv(name, owner, ownerUID, image string) lkal.Record {
	uSpec := work.UnitSpec{
		Containers: singleContainerTemplate(image).Containers,
	}
	if owner != "" {
		uSpec.Owner = lkal.Ref{work.QualifiedWorkload, owner}
		uSpec.OwnerUID = ownerUID
	}
	spec, err := work.EncodeUnitSpec(uSpec)
	if err != nil {
		panic(err)
	}
	return controller.BuildSpecEnvelope(keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: name}, 0, spec)
}

func TestRoCEntrancesShortCircuitOnStaleTerm(t *testing.T) {
	wire412 := &wire.Error{
		Kind:    wire.KindStaleTerm,
		Status:  http.StatusPreconditionFailed,
		Path:    "/sys/leaders/reconciler/term",
		Message: "leader term is stale",
	}
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"leader.ErrStaleTerm", leader.ErrStaleTerm},
		{"wire 412 staleTerm", wire412},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			cl := newTestCluster(t, "acme", 701)

			wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
			wlDoc, err := cl.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 3, "app:v1", nil))
			if err != nil {
				t.Fatalf("create workload: %v", err)
			}
			uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
			uDoc, err := cl.objects.Create(ctx, pAdmin, makeUnitEnv("web-0", "web", controller.EnvelopeUID(wlDoc), "app:v1"))
			if err != nil {
				t.Fatalf("create unit: %v", err)
			}

			sb := &staleTermBackend{Backend: cl.backend, staleErr: tc.err}
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:               controller.WorkloadControllerScope("acme"),
				Principal:           pWorkload,
				Backend:             sb,
				Clock:               cl.clock,
				Rand:                cl.rand,
				MaxImmediateRetries: 5,
			})
			if err != nil {
				t.Fatalf("NewScopedClient(wl): %v", err)
			}

			uSpec := uDoc.Fields[1].Value.(lkal.Record)
			out, err := wlClient.CheckThenApply(ctx, "acme", uObj, &uDoc, func(*lkal.Record) (lkal.Record, bool, error) {
				return uSpec, true, nil
			})
			if !errors.Is(err, leader.ErrStaleTerm) || out.Attempts != 1 || sb.applyCalls.Load() != 1 {
				t.Fatalf("CheckThenApply = (attempts=%d calls=%d err=%v), want 1/1/ErrStaleTerm", out.Attempts, sb.applyCalls.Load(), err)
			}

			out, err = wlClient.CheckThenApplyExact(ctx, "acme", uObj, &uDoc, func(lkal.Record) (lkal.Record, bool, error) {
				return uSpec, true, nil
			})
			if !errors.Is(err, leader.ErrStaleTerm) || out.Attempts != 1 || sb.applyExactCalls.Load() != 1 {
				t.Fatalf("CheckThenApplyExact = (attempts=%d calls=%d err=%v), want 1/1/ErrStaleTerm", out.Attempts, sb.applyExactCalls.Load(), err)
			}

			if _, err := wlClient.CheckThenDelete(ctx, "acme", uObj, &uDoc, func(lkal.Record) (bool, error) {
				return true, nil
			}); !errors.Is(err, leader.ErrStaleTerm) || sb.deleteCalls.Load() != 1 {
				t.Fatalf("CheckThenDelete = (calls=%d err=%v), want 1/ErrStaleTerm", sb.deleteCalls.Load(), err)
			}

			stOut, err := wlClient.CheckThenUpdateStatus(ctx, "acme", wlObj, &wlDoc, func(lkal.Record) (lkal.Record, bool, error) {
				return lkal.Record{Fields: []lkal.Field{{Key: "observedGeneration", Value: lkal.Int(1)}}}, true, nil
			})
			if !errors.Is(err, leader.ErrStaleTerm) || stOut.Attempts != 1 || sb.updateStatusCalls.Load() != 1 {
				t.Fatalf("CheckThenUpdateStatus = (attempts=%d calls=%d err=%v), want 1/1/ErrStaleTerm", stOut.Attempts, sb.updateStatusCalls.Load(), err)
			}

			plClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:               controller.UnitPlacementControllerScope("acme"),
				Principal:           pPlacement,
				Backend:             sb,
				Clock:               cl.clock,
				Rand:                cl.rand,
				MaxImmediateRetries: 5,
			})
			if err != nil {
				t.Fatalf("NewScopedClient(pl): %v", err)
			}
			out, err = plClient.CheckThenPrune(ctx, "acme", uObj, &uDoc, func(lkal.Record) (lkal.Record, bool, error) {
				return lkal.Record{}, true, nil
			})
			if !errors.Is(err, leader.ErrStaleTerm) || out.Attempts != 1 || sb.pruneCalls.Load() != 1 {
				t.Fatalf("CheckThenPrune = (attempts=%d calls=%d err=%v), want 1/1/ErrStaleTerm", out.Attempts, sb.pruneCalls.Load(), err)
			}

			stOut, err = plClient.CheckThenPatchStatus(ctx, "acme", uObj, &uDoc, func(lkal.Record) ([]patch.Op, bool, error) {
				return []patch.Op{{
					Kind: patch.OpSet,
					Path: "status/condition/Scheduled",
					Value: lkal.Record{Fields: []lkal.Field{
						{Key: "state", Value: lkal.Enum("true")},
						{Key: "reason", Value: lkal.String("Scheduled")},
					}},
				}}, true, nil
			})
			if !errors.Is(err, leader.ErrStaleTerm) || stOut.Attempts != 1 || sb.patchStatusCalls.Load() != 1 {
				t.Fatalf("CheckThenPatchStatus = (attempts=%d calls=%d err=%v), want 1/1/ErrStaleTerm", stOut.Attempts, sb.patchStatusCalls.Load(), err)
			}
		})
	}
}

func TestExecuteReconcileShortCircuitsOnStaleTerm(t *testing.T) {
	wire412 := &wire.Error{
		Kind:    wire.KindStaleTerm,
		Status:  http.StatusPreconditionFailed,
		Path:    "/sys/leaders/reconciler/term",
		Message: "leader term is stale",
	}

	t.Run("ExecuteWorkloadReconcile skips remaining units and UpdateStatus", func(t *testing.T) {
		ctx := context.Background()
		cl := newTestCluster(t, "acme", 702)
		if _, err := cl.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 3, "app:v1", nil)); err != nil {
			t.Fatalf("create workload: %v", err)
		}

		sb := &staleTermBackend{Backend: cl.backend, staleErr: wire412}
		wlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.WorkloadControllerScope("acme"),
			Principal: pWorkload,
			Backend:   sb,
			Clock:     cl.clock,
			Rand:      cl.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}

		err = controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web")
		if !errors.Is(err, leader.ErrStaleTerm) {
			t.Fatalf("ExecuteWorkloadReconcile err = %v, want leader.ErrStaleTerm", err)
		}
		if got := sb.applyCalls.Load(); got != 1 {
			t.Fatalf("apply calls = %d, want 1 (must stop after first unit staleTerm)", got)
		}
		if got := sb.updateStatusCalls.Load(); got != 0 {
			t.Fatalf("UpdateStatus calls = %d, want 0 (must not write ReconcileFailed on staleTerm)", got)
		}
	})

	t.Run("ExecutePlacementReconcile skips PatchStatus on staleTerm", func(t *testing.T) {
		ctx := context.Background()
		cl := newTestCluster(t, "acme", 703)
		cl.addReadyNode(t, "node-a")
		if _, err := cl.objects.Create(ctx, pAdmin, makeUnitEnv("u1", "", "", "app:v1")); err != nil {
			t.Fatalf("create unit: %v", err)
		}

		sb := &staleTermBackend{Backend: cl.backend, staleErr: leader.ErrStaleTerm}
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.UnitPlacementControllerScope("acme"),
			Principal: pPlacement,
			Backend:   sb,
			Clock:     cl.clock,
			Rand:      cl.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}

		err = controller.ExecutePlacementReconcile(ctx, plClient, "acme", "u1")
		if !errors.Is(err, leader.ErrStaleTerm) {
			t.Fatalf("ExecutePlacementReconcile err = %v, want leader.ErrStaleTerm", err)
		}
		if got := sb.applyCalls.Load(); got != 1 {
			t.Fatalf("apply calls = %d, want 1", got)
		}
		if got := sb.patchStatusCalls.Load(); got != 0 {
			t.Fatalf("PatchStatus calls = %d, want 0", got)
		}
	})
}

func TestRunnerCoreAndControllerOnStaleTerm(t *testing.T) {
	t.Run("RunnerCore.ProcessKey invokes OnStaleTerm and does not requeue", func(t *testing.T) {
		cases := []struct {
			name        string
			err         error
			wantHook    int
			wantRequeue bool
		}{
			{"direct leader.ErrStaleTerm", leader.ErrStaleTerm, 1, false},
			{"wire 412 staleTerm", &wire.Error{Kind: wire.KindStaleTerm, Status: http.StatusPreconditionFailed, Message: "leader term is stale"}, 1, false},
			{"joined read failure + staleTerm", errors.Join(resource.ErrReadFailed, leader.ErrStaleTerm), 1, false},
			{"ordinary read failure does not call hook", resource.ErrReadFailed, 0, true},
			{"nil error does not call hook", nil, 0, false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				hookCalls := 0
				rc, err := controller.NewRunnerCore(controller.RunnerCoreConfig{
					Rand: sim.NewDetRand(704),
					Reconcile: func(context.Context, string) error {
						return tc.err
					},
					OnStaleTerm: func() {
						hookCalls++
					},
				})
				if err != nil {
					t.Fatalf("NewRunnerCore: %v", err)
				}
				rc.Enqueue("k1")
				res := rc.Step(context.Background())
				if !res.Handled || res.Key != "k1" {
					t.Fatalf("Step = %+v", res)
				}
				if hookCalls != tc.wantHook {
					t.Fatalf("OnStaleTerm calls = %d, want %d", hookCalls, tc.wantHook)
				}
				if res.Requeue != tc.wantRequeue {
					t.Fatalf("Requeue = %t, want %t", res.Requeue, tc.wantRequeue)
				}
				if tc.wantHook > 0 && rc.Attempts("k1") != 0 {
					t.Fatalf("Attempts(k1) = %d, want 0 on staleTerm", rc.Attempts("k1"))
				}
			})
		}
	})

	t.Run("Controller.Run cancels on OnStaleTerm and stops processing queued keys", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cl := newTestCluster(t, "acme", 705)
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

			var reconciled []string
			var staleCalls atomic.Int32
			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client:         wlClient,
				Clock:          cl.clock,
				Rand:           sim.NewDetRand(706),
				ResyncInterval: -1,
				Reconcile: func(_ context.Context, key string) error {
					reconciled = append(reconciled, key)
					return leader.ErrStaleTerm
				},
				OnStaleTerm: func() {
					staleCalls.Add(1)
					cancel()
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			ctrl.Enqueue("k1")
			ctrl.Enqueue("k2")
			ctrl.Enqueue("k3")

			runErr := ctrl.Run(ctx)
			if !errors.Is(runErr, leader.ErrStaleTerm) {
				t.Fatalf("Controller.Run = %v, want leader.ErrStaleTerm", runErr)
			}
			if !errors.Is(ctx.Err(), context.Canceled) {
				t.Fatalf("caller ctx.Err() = %v, want context.Canceled", ctx.Err())
			}
			if got := staleCalls.Load(); got != 1 {
				t.Fatalf("OnStaleTerm calls = %d, want 1", got)
			}
			if len(reconciled) != 1 || reconciled[0] != "k1" {
				t.Fatalf("reconciled keys = %v, want [k1]", reconciled)
			}
		})
	})

	t.Run("Controller.Run stops worker on staleTerm even without canceling ctx", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cl := newTestCluster(t, "acme", 707)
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

			var reconciled []string
			var staleCalls atomic.Int32
			done := make(chan struct{})
			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client:         wlClient,
				Clock:          cl.clock,
				Rand:           sim.NewDetRand(708),
				ResyncInterval: -1,
				Reconcile: func(_ context.Context, key string) error {
					reconciled = append(reconciled, key)
					return leader.ErrStaleTerm
				},
				OnStaleTerm: func() {
					staleCalls.Add(1)
					close(done)
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			ctrl.Enqueue("k1")
			ctrl.Enqueue("k2")

			errCh := make(chan error, 1)
			go func() {
				errCh <- ctrl.Run(ctx)
			}()
			<-done
			synctest.Wait()
			if runErr := <-errCh; !errors.Is(runErr, leader.ErrStaleTerm) {
				t.Fatalf("Controller.Run = %v, want leader.ErrStaleTerm", runErr)
			}
			if ctx.Err() != nil {
				t.Fatalf("caller ctx.Err() = %v, want nil", ctx.Err())
			}
			if got := staleCalls.Load(); got != 1 {
				t.Fatalf("OnStaleTerm calls = %d, want 1", got)
			}
			if len(reconciled) != 1 || reconciled[0] != "k1" {
				t.Fatalf("reconciled keys = %v, want [k1]", reconciled)
			}
		})
	})

	t.Run("Controller.ReconcileOnce invokes OnStaleTerm and returns error unchanged", func(t *testing.T) {
		cases := []struct {
			name     string
			err      error
			wantHook int
		}{
			{"joined read failure + staleTerm", errors.Join(resource.ErrReadFailed, leader.ErrStaleTerm), 1},
			{"direct leader.ErrStaleTerm", leader.ErrStaleTerm, 1},
			{"wire 412 staleTerm", &wire.Error{Kind: wire.KindStaleTerm, Status: http.StatusPreconditionFailed, Message: "leader term is stale"}, 1},
			{"ordinary read failure does not call hook", resource.ErrReadFailed, 0},
			{"nil error does not call hook", nil, 0},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				cl := newTestCluster(t, "acme", 709)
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

				hookCalls := 0
				ctrl, err := controller.NewController(controller.RunnerConfig{
					Client:         wlClient,
					Clock:          cl.clock,
					Rand:           sim.NewDetRand(709),
					ResyncInterval: -1,
					Reconcile: func(context.Context, string) error {
						return tc.err
					},
					OnStaleTerm: func() {
						hookCalls++
					},
				})
				if err != nil {
					t.Fatalf("NewController: %v", err)
				}

				gotErr := ctrl.ReconcileOnce(context.Background(), "k1")
				if gotErr != tc.err {
					t.Fatalf("ReconcileOnce err = %v, want %v", gotErr, tc.err)
				}
				if hookCalls != tc.wantHook {
					t.Fatalf("OnStaleTerm calls = %d, want %d", hookCalls, tc.wantHook)
				}
			})
		}
	})
}
