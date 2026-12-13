package controller_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func TestADR0102DeviceDefaultCompletionAndTemplateEquivalent(t *testing.T) {
	ctx := context.Background()
	tc := newTestCluster(t, "acme", 4041)

	parseRec := func(src string) lkal.Record {
		t.Helper()
		f, err := lkal.Parse("test.lkal", []byte("@lkal \"0.1\"\n"+src))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		return f.Data()
	}

	tOmit := work.UnitTemplate{
		Containers:     singleContainer("app:v1"),
		RuntimeClass:   "runc",
		Restart:        "onFailure",
		StopGraceMs:    int64Ptr(10000),
		BackoffBaseMs:  int64Ptr(1000),
		BackoffMaxMs:   int64Ptr(300000),
		BackoffResetMs: int64Ptr(60000),
		Devices:        parseRec(`gpu0 { class = "gpu", container = "main" }`),
	}
	tExplicit := tOmit
	tExplicit.Devices = parseRec(`gpu0 { class = "gpu", count = 1, container = "main" }`)

	if controller.TemplateEquivalent(tOmit, tExplicit) {
		t.Fatal("TemplateEquivalent(uncompleted omit count, explicit count=1) = true, want false per ADR 0102 D1")
	}
	if err := controller.CheckUnitTemplateCompleted(tOmit); !errors.Is(err, controller.ErrUncompletedDocument) {
		t.Fatalf("CheckUnitTemplateCompleted(tOmit) = %v, want ErrUncompletedDocument", err)
	}
	if err := controller.CheckUnitTemplateCompleted(tExplicit); err != nil {
		t.Fatalf("CheckUnitTemplateCompleted(tExplicit) = %v, want nil", err)
	}

	encOmit, err := work.EncodeUnitTemplate(tOmit)
	if err != nil {
		t.Fatalf("EncodeUnitTemplate(tOmit): %v", err)
	}
	compOmitVal, err := work.UnitTemplateSchema().Complete(encOmit)
	if err != nil {
		t.Fatalf("Complete(tOmit): %v", err)
	}
	decOmit, err := work.DecodeUnitTemplate(compOmitVal.(lkal.Record))
	if err != nil {
		t.Fatalf("DecodeUnitTemplate(compOmit): %v", err)
	}
	if !controller.TemplateEquivalent(decOmit, tExplicit) {
		t.Fatalf("TemplateEquivalent(completed(tOmit), tExplicit) = false, want true (devices=%v)", decOmit.Devices)
	}
	if err := controller.CheckUnitTemplateCompleted(decOmit); err != nil {
		t.Fatalf("CheckUnitTemplateCompleted(completed(tOmit)) = %v, want nil", err)
	}

	wlSpecOmit, err := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: tOmit})
	if err != nil {
		t.Fatalf("EncodeWorkloadSpec: %v", err)
	}
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "dev-wl"}
	createdWl, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpecOmit))
	if err != nil {
		t.Fatalf("Create workload omitting devices/gpu0/count: %v", err)
	}
	wlItem, err := controller.DecodeWorkloadItem(createdWl)
	if err != nil {
		t.Fatalf("DecodeWorkloadItem: %v", err)
	}
	if !controller.TemplateEquivalent(wlItem.Spec.Template, tExplicit) {
		t.Fatalf("stored workload after Create did not materialize devices/gpu0/count=1: %v", wlItem.Spec.Template.Devices)
	}

	patchedWl, err := tc.objects.Patch(ctx, pAdmin, wlObj, []patch.Op{
		{Kind: patch.OpDel, Path: "spec/template/devices/gpu0/count"},
	})
	if err != nil {
		t.Fatalf("Patch delete count: %v", err)
	}
	wlItemPatched, err := controller.DecodeWorkloadItem(patchedWl)
	if err != nil {
		t.Fatalf("DecodeWorkloadItem(patched): %v", err)
	}
	if err := controller.CheckUnitTemplateCompleted(wlItemPatched.Spec.Template); err != nil {
		t.Fatalf("Patch delete count left uncompleted document: %v", err)
	}

	updWl, err := tc.objects.Update(ctx, pAdmin, withEnvelopeUIDAndRev(t, controller.BuildSpecEnvelope(wlObj, 0, wlSpecOmit), patchedWl))
	if err != nil {
		t.Fatalf("Update omitting count: %v", err)
	}
	wlItemUpd, err := controller.DecodeWorkloadItem(updWl)
	if err != nil {
		t.Fatalf("DecodeWorkloadItem(updated): %v", err)
	}
	if err := controller.CheckUnitTemplateCompleted(wlItemUpd.Spec.Template); err != nil {
		t.Fatalf("Update omitting count left uncompleted document: %v", err)
	}

	res, err := tc.objects.Apply(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpecOmit), resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply(existing) omitting count: %v", err)
	}
	wi, err := controller.DecodeWorkloadItem(res.Object)
	if err != nil {
		t.Fatalf("DecodeWorkloadItem(apply): %v", err)
	}
	if err := controller.CheckUnitTemplateCompleted(wi.Spec.Template); err != nil {
		t.Fatalf("Apply(existing) left uncompleted: %v", err)
	}

	res, err = tc.objects.ApplyExact(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpecOmit), resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyExact(existing) omitting count: %v", err)
	}
	wi, err = controller.DecodeWorkloadItem(res.Object)
	if err != nil {
		t.Fatalf("DecodeWorkloadItem(applyExact): %v", err)
	}
	if err := controller.CheckUnitTemplateCompleted(wi.Spec.Template); err != nil {
		t.Fatalf("ApplyExact(existing) left uncompleted: %v", err)
	}

	res, err = tc.objects.Prune(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpecOmit), resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("Prune omitting count: %v", err)
	}
	wi, err = controller.DecodeWorkloadItem(res.Object)
	if err != nil {
		t.Fatalf("DecodeWorkloadItem(prune): %v", err)
	}
	if err := controller.CheckUnitTemplateCompleted(wi.Spec.Template); err != nil {
		t.Fatalf("Prune left uncompleted: %v", err)
	}

	if viols, err := resource.ScanStoredSpecs(ctx, tc.root, work.Schemas()); err != nil || len(viols) != 0 {
		t.Fatalf("ScanStoredSpecs = (%v, %v), want empty", viols, err)
	}

	cl, err := controller.NewScopedClient(controller.ClientConfig{
		Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
	})
	if err != nil {
		t.Fatalf("NewScopedClient: %v", err)
	}
	if err := controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "dev-wl"); err != nil {
		t.Fatalf("ExecuteWorkloadReconcile pass 1: %v", err)
	}
	u0Doc, err := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "dev-wl-0"})
	if err != nil {
		t.Fatalf("Get dev-wl-0: %v", err)
	}
	u0Item, err := controller.DecodeUnitItem(u0Doc)
	if err != nil {
		t.Fatalf("DecodeUnitItem: %v", err)
	}
	if !controller.TemplateEquivalent(wlItem.Spec.Template, u0Item.Spec.UnitTemplate()) {
		t.Fatalf("reconciled unit template not equivalent to workload template: %v vs %v", wlItem.Spec.Template.Devices, u0Item.Spec.UnitTemplate().Devices)
	}
}

func TestADR0102K502RetryUncompletedDocumentNotRequeued(t *testing.T) {
	ctx := context.Background()
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
	u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}

	parseRec := func(src string) lkal.Record {
		t.Helper()
		f, err := lkal.Parse("test.lkal", []byte("@lkal \"0.1\"\n"+src))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		return f.Data()
	}

	uncompletedWlSpec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
		Replicas: 1,
		Template: work.UnitTemplate{
			Containers:     singleContainer("app:v1"),
			RuntimeClass:   "runc",
			Restart:        "onFailure",
			StopGraceMs:    int64Ptr(10000),
			BackoffBaseMs:  int64Ptr(1000),
			BackoffMaxMs:   int64Ptr(300000),
			BackoffResetMs: int64Ptr(60000),
			Devices:        parseRec(`gpu0 { class = "gpu", container = "main" }`),
		},
	})
	if err != nil {
		t.Fatalf("EncodeWorkloadSpec: %v", err)
	}
	uncompletedWlDoc := controller.BuildSpecEnvelope(wlObj, 2, uncompletedWlSpec)

	k502 := &ownership.Error{
		Code:   ownership.CodeIndeterminateOutcome,
		Detail: "injected K502",
	}

	assertFailClosedNotK502 := func(t *testing.T, err, wantSentinel error) {
		t.Helper()
		if !errors.Is(err, wantSentinel) {
			t.Fatalf("err = %v, want %v", err, wantSentinel)
		}
		if errors.Is(err, ownership.ErrIndeterminateOutcome) {
			t.Fatalf("err %v unexpectedly attributed to earlier K502", err)
		}
		if controller.IsReadFailure(err) {
			t.Fatalf("IsReadFailure(%v) = true, want false", err)
		}
		if controller.ShouldRequeueError(err) {
			t.Fatalf("ShouldRequeueError(%v) = true, want false", err)
		}
		if got := controller.ClassifyWriteError(err); got != controller.DispositionFailClosed {
			t.Fatalf("ClassifyWriteError(%v) = %v, want DispositionFailClosed", err, got)
		}
		rc, rerr := controller.NewRunnerCore(controller.RunnerCoreConfig{
			Reconcile: func(context.Context, string) error { return err },
			Rand:      sim.NewDetRand(42),
		})
		if rerr != nil {
			t.Fatalf("NewRunnerCore: %v", rerr)
		}
		if requeue, delay := rc.DecideRequeue("web", err); requeue || delay != 0 {
			t.Fatalf("DecideRequeue(%v) = (%v, %v), want (false, 0)", err, requeue, delay)
		}
	}

	t.Run("ApplyK502ThenUncompletedWorkload", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 4042)
		if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil)); err != nil {
			t.Fatalf("create wl: %v", err)
		}
		wlGets := 0
		fb := &faultBackend{
			Backend: tc.backend,
			onGet: func(_ int, callCtx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
				if obj == wlObj {
					wlGets++
					if wlGets >= 2 {
						return uncompletedWlDoc, true, nil
					}
				}
				return tc.backend.Get(callCtx, tn, obj)
			},
			onApply: func(call int, callCtx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
				if call == 1 {
					return resource.ApplyResult{}, k502
				}
				return tc.backend.Apply(callCtx, tn, p, decl, opts)
			},
		}
		cl, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb,
			Clock: &instantSimClock{now: tc.clock.Now()}, Rand: tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}
		err = controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web")
		assertFailClosedNotK502(t, err, controller.ErrUncompletedDocument)
		if fb.applyCalls != 1 || fb.statusCalls != 0 {
			t.Fatalf("calls = (apply=%d status=%d), want (1, 0)", fb.applyCalls, fb.statusCalls)
		}
	})

	t.Run("UpdateStatusK502ThenUncompletedUnit", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 4043)
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil))
		if err != nil {
			t.Fatalf("create wl: %v", err)
		}
		uncompletedUnitSpec, err := work.EncodeUnitSpec(work.UnitSpec{
			Owner:          lkal.Ref{work.QualifiedWorkload, "web"},
			OwnerUID:       controller.EnvelopeUID(wlDoc),
			Containers:     singleContainer("app:v1"),
			RuntimeClass:   "runc",
			Restart:        "onFailure",
			StopGraceMs:    int64Ptr(10000),
			BackoffBaseMs:  int64Ptr(1000),
			BackoffMaxMs:   int64Ptr(300000),
			BackoffResetMs: int64Ptr(60000),
			Devices:        parseRec(`gpu0 { class = "gpu", container = "main" }`),
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		uncompletedUnitDoc := controller.BuildSpecEnvelope(u0Obj, 2, uncompletedUnitSpec)

		listCalls := 0
		lb := &listOverrideBackend{Backend: tc.backend}
		lb.onList = func(callCtx context.Context, tn, g, k string, opts resource.ListOptions) (resource.ListResult, error) {
			listCalls++
			if listCalls >= 2 {
				return resource.ListResult{Items: []lkal.Record{uncompletedUnitDoc}}, nil
			}
			return tc.backend.List(callCtx, tn, g, k, opts)
		}
		fb := &faultBackend{
			Backend: lb,
			onStatusCall: func(call int, callCtx context.Context, tn string, cand lkal.Record) (lkal.Record, error) {
				if call == 1 {
					return lkal.Record{}, k502
				}
				return lb.UpdateStatus(callCtx, tn, cand)
			},
		}
		cl, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb,
			Clock: &instantSimClock{now: tc.clock.Now()}, Rand: tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}
		err = controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web")
		assertFailClosedNotK502(t, err, controller.ErrUncompletedDocument)
		if fb.statusCalls != 1 {
			t.Fatalf("statusCalls = %d, want 1", fb.statusCalls)
		}
	})

	t.Run("AllRoCEntrancesDoNotWrapFailClosedAfterK502", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 4044)
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil))
		if err != nil {
			t.Fatalf("create wl: %v", err)
		}
		wlUID := controller.EnvelopeUID(wlDoc)
		uSpecV1, err := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "web"},
			OwnerUID:   wlUID,
			Containers: singleContainer("app:v1"),
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec(v1): %v", err)
		}
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(u0Obj, 0, uSpecV1), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed u0: %v", err)
		}
		uSpecV2, err := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "web"},
			OwnerUID:   wlUID,
			Containers: singleContainer("app:v2"),
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec(v2): %v", err)
		}
		wlStatusRec, err := work.EncodeWorkloadStatus(work.WorkloadStatus{
			ObservedGeneration: 1,
			DesiredUnits:       1,
			CurrentUnits:       1,
			ReadyUnits:         0,
			Conditions: map[string]work.Condition{
				work.ConditionReady:       {State: "false", Reason: "Reconciling"},
				work.ConditionProgressing: {State: "true", Reason: "Reconciling"},
			},
		})
		if err != nil {
			t.Fatalf("EncodeWorkloadStatus: %v", err)
		}
		patchOps := []patch.Op{{
			Kind: patch.OpSet,
			Path: "status/condition/" + work.ConditionScheduled,
			Value: lkal.Record{Fields: []lkal.Field{
				{Key: "state", Value: lkal.Enum("false")},
				{Key: "reason", Value: lkal.String("Unschedulable")},
			}},
		}}

		newClient := func(scope controller.ControllerScope, p identity.Principal, fb *faultBackend) *controller.ScopedClient {
			t.Helper()
			cl, cerr := controller.NewScopedClient(controller.ClientConfig{
				Scope: scope, Principal: p, Backend: fb, Clock: tc.clock, Rand: tc.rand,
			})
			if cerr != nil {
				t.Fatalf("NewScopedClient: %v", cerr)
			}
			return cl
		}

		// Compute returning ErrUncompletedDocument after K502 across all 6 RoC entrances.
		for _, mode := range []string{"compute", "getCorrupt"} {
			t.Run(mode+"/CheckThenApply", func(t *testing.T) {
				fb := &faultBackend{
					Backend: tc.backend,
					onApply: func(_ int, _ context.Context, _ string, _ identity.Principal, _ lkal.Record, _ resource.ApplyOptions) (resource.ApplyResult, error) {
						return resource.ApplyResult{}, k502
					},
				}
				want := controller.ErrUncompletedDocument
				if mode == "getCorrupt" {
					want = resource.ErrCorrupt
					fb.onGet = func(call int, callCtx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
						if call == 2 {
							return lkal.Record{}, false, resource.ErrCorrupt
						}
						return tc.backend.Get(callCtx, tn, obj)
					}
				}
				calls := 0
				cl := newClient(controller.WorkloadControllerScope("acme"), pWorkload, fb)
				_, err := cl.CheckThenApply(ctx, "acme", u0Obj, nil, func(_ *lkal.Record) (lkal.Record, bool, error) {
					calls++
					if calls == 2 {
						return lkal.Record{}, false, controller.ErrUncompletedDocument
					}
					return uSpecV2, true, nil
				})
				assertFailClosedNotK502(t, err, want)
			})

			t.Run(mode+"/CheckThenPrune", func(t *testing.T) {
				fb := &faultBackend{
					Backend: tc.backend,
					onPrune: func(_ int, _ context.Context, _ string, _ identity.Principal, _ lkal.Record, _ resource.ApplyOptions) (resource.ApplyResult, error) {
						return resource.ApplyResult{}, k502
					},
				}
				want := controller.ErrUncompletedDocument
				if mode == "getCorrupt" {
					want = resource.ErrCorrupt
					fb.onGet = func(call int, callCtx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
						if call == 2 {
							return lkal.Record{}, false, resource.ErrCorrupt
						}
						return tc.backend.Get(callCtx, tn, obj)
					}
				}
				calls := 0
				cl := newClient(controller.UnitPlacementControllerScope("acme"), pPlacement, fb)
				_, err := cl.CheckThenPrune(ctx, "acme", u0Obj, nil, func(_ lkal.Record) (lkal.Record, bool, error) {
					calls++
					if calls == 2 {
						return lkal.Record{}, false, controller.ErrUncompletedDocument
					}
					return lkal.Record{}, true, nil
				})
				assertFailClosedNotK502(t, err, want)
			})

			t.Run(mode+"/CheckThenApplyExact", func(t *testing.T) {
				fb := &faultBackend{
					Backend: tc.backend,
					onApplyExact: func(_ int, _ context.Context, _ string, _ identity.Principal, _ lkal.Record, _ resource.ApplyOptions) (resource.ApplyResult, error) {
						return resource.ApplyResult{}, k502
					},
				}
				want := controller.ErrUncompletedDocument
				if mode == "getCorrupt" {
					want = resource.ErrCorrupt
					fb.onGet = func(call int, callCtx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
						if call == 2 {
							return lkal.Record{}, false, resource.ErrCorrupt
						}
						return tc.backend.Get(callCtx, tn, obj)
					}
				}
				calls := 0
				cl := newClient(controller.WorkloadControllerScope("acme"), pWorkload, fb)
				_, err := cl.CheckThenApplyExact(ctx, "acme", u0Obj, nil, func(_ lkal.Record) (lkal.Record, bool, error) {
					calls++
					if calls == 2 {
						return lkal.Record{}, false, controller.ErrUncompletedDocument
					}
					return uSpecV2, true, nil
				})
				assertFailClosedNotK502(t, err, want)
			})

			t.Run(mode+"/CheckThenUpdateStatus", func(t *testing.T) {
				fb := &faultBackend{
					Backend: tc.backend,
					onStatusCall: func(_ int, _ context.Context, _ string, _ lkal.Record) (lkal.Record, error) {
						return lkal.Record{}, k502
					},
				}
				want := controller.ErrUncompletedDocument
				if mode == "getCorrupt" {
					want = resource.ErrCorrupt
					fb.onGet = func(call int, callCtx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
						if call == 2 {
							return lkal.Record{}, false, resource.ErrCorrupt
						}
						return tc.backend.Get(callCtx, tn, obj)
					}
				}
				calls := 0
				cl := newClient(controller.WorkloadControllerScope("acme"), pWorkload, fb)
				_, err := cl.CheckThenUpdateStatus(ctx, "acme", wlObj, nil, func(_ lkal.Record) (lkal.Record, bool, error) {
					calls++
					if calls == 2 {
						return lkal.Record{}, false, controller.ErrUncompletedDocument
					}
					return wlStatusRec, true, nil
				})
				assertFailClosedNotK502(t, err, want)
			})

			t.Run(mode+"/CheckThenPatchStatus", func(t *testing.T) {
				fb := &faultBackend{
					Backend: tc.backend,
					onPatch: func(_ int, _ context.Context, _ string, _ keyspace.Object, _ []patch.Op) (lkal.Record, error) {
						return lkal.Record{}, k502
					},
				}
				want := controller.ErrUncompletedDocument
				if mode == "getCorrupt" {
					want = resource.ErrCorrupt
					fb.onGet = func(call int, callCtx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
						if call == 2 {
							return lkal.Record{}, false, resource.ErrCorrupt
						}
						return tc.backend.Get(callCtx, tn, obj)
					}
				}
				calls := 0
				cl := newClient(controller.UnitPlacementControllerScope("acme"), pPlacement, fb)
				_, err := cl.CheckThenPatchStatus(ctx, "acme", u0Obj, nil, func(_ lkal.Record) ([]patch.Op, bool, error) {
					calls++
					if calls == 2 {
						return nil, false, controller.ErrUncompletedDocument
					}
					return patchOps, true, nil
				})
				assertFailClosedNotK502(t, err, want)
			})

			t.Run(mode+"/CheckThenDelete", func(t *testing.T) {
				fb := &faultBackend{
					Backend: tc.backend,
					onDelete: func(_ int, _ context.Context, _ string, _ keyspace.Object, _ int64) error {
						return k502
					},
				}
				want := controller.ErrUncompletedDocument
				if mode == "getCorrupt" {
					want = resource.ErrCorrupt
					fb.onGet = func(call int, callCtx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
						if call == 2 {
							return lkal.Record{}, false, resource.ErrCorrupt
						}
						return tc.backend.Get(callCtx, tn, obj)
					}
				}
				calls := 0
				cl := newClient(controller.WorkloadControllerScope("acme"), pWorkload, fb)
				_, err := cl.CheckThenDelete(ctx, "acme", u0Obj, nil, func(_ lkal.Record) (bool, error) {
					calls++
					if calls == 2 {
						return false, controller.ErrUncompletedDocument
					}
					return true, nil
				})
				assertFailClosedNotK502(t, err, want)
			})
		}
	})

	t.Run("TransientReReadFailureInComputePreservesK502", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 4045)
		if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil)); err != nil {
			t.Fatalf("create wl: %v", err)
		}
		listCalls := 0
		lb := &listOverrideBackend{Backend: tc.backend}
		lb.onList = func(callCtx context.Context, tn, g, k string, opts resource.ListOptions) (resource.ListResult, error) {
			listCalls++
			if listCalls >= 2 {
				return resource.ListResult{}, errors.New("transient store reset")
			}
			return tc.backend.List(callCtx, tn, g, k, opts)
		}
		fb := &faultBackend{
			Backend: lb,
			onApply: func(call int, callCtx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
				if call == 1 {
					return resource.ApplyResult{}, k502
				}
				return lb.Apply(callCtx, tn, p, decl, opts)
			},
		}
		cl, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb,
			Clock: &instantSimClock{now: tc.clock.Now()}, Rand: tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}
		err = controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web")
		if !errors.Is(err, ownership.ErrIndeterminateOutcome) || !errors.Is(err, resource.ErrReadFailed) {
			t.Fatalf("err = %v, want wrapped K502 and ErrReadFailed", err)
		}
		if controller.IsReadFailure(err) {
			t.Fatalf("IsReadFailure(%v) = true, want false for unresolved K502", err)
		}
		if !controller.ShouldRequeueError(err) {
			t.Fatalf("ShouldRequeueError(%v) = false, want true for unresolved K502", err)
		}
	})
}

func withEnvelopeUIDAndRev(t *testing.T, cand, current lkal.Record) lkal.Record {
	t.Helper()
	var uid string
	var rev int64
	for _, f := range current.Fields {
		if f.Key == "meta" {
			m := f.Value.(lkal.Record)
			for _, mf := range m.Fields {
				if mf.Key == "uid" {
					uid = string(mf.Value.(lkal.String))
				}
				if mf.Key == "revision" {
					rev = int64(mf.Value.(lkal.Int))
				}
			}
		}
	}
	out := make([]lkal.Field, len(cand.Fields))
	for i, f := range cand.Fields {
		if f.Key == "meta" {
			m := f.Value.(lkal.Record)
			mFields := append([]lkal.Field{}, m.Fields...)
			mFields = append(mFields,
				lkal.Field{Key: "uid", Value: lkal.String(uid)},
				lkal.Field{Key: "revision", Value: lkal.Int(rev)},
			)
			out[i] = lkal.Field{Key: "meta", Value: lkal.Record{Fields: mFields}}
			continue
		}
		out[i] = f
	}
	return lkal.Record{Fields: out}
}
