package controller_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/nodehealth"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func TestScopeDeepCopyRefSourceKindsAndNegativeChecks(t *testing.T) {
	ctx := context.Background()
	tc := newTestCluster(t, "acme", 201)

	t.Run("MutationIsolationAfterNewScopedClientAndScope", func(t *testing.T) {
		origWlScope := controller.WorkloadControllerScope("acme")
		wlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     origWlScope,
			Principal: pWorkload,
			Backend:   tc.backend,
			Clock:     tc.clock,
			Rand:      tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient(wl): %v", err)
		}

		// Mutate every slice and map on the caller-owned scope after construction.
		origWlScope.Tenants[0] = "evil"
		origWlScope.PrimaryKinds[0] = controller.GroupKind{Group: work.GroupCore, Kind: work.KindSecret}
		origWlScope.RefSourceKinds[0] = controller.GroupKind{Group: work.GroupWork, Kind: work.KindUnit}
		origWlScope.Writes[0] = controller.WritePerm{Group: work.GroupCore, Kind: work.KindSecret, Entrance: controller.EntranceSpec, Verb: controller.VerbDelete}
		origWlScope.OwnershipScopes[controller.GroupKind{Group: work.GroupWork, Kind: work.KindUnit}] = ownership.RootScope(ownership.PermAll)

		// Mutate every slice and map returned by Scope().
		gotScope := wlClient.Scope()
		gotScope.Tenants[0] = "evil2"
		gotScope.PrimaryKinds[0] = controller.GroupKind{Group: work.GroupCore, Kind: work.KindSecret}
		gotScope.RefSourceKinds[0] = controller.GroupKind{Group: work.GroupWork, Kind: work.KindUnit}
		gotScope.Writes[0] = controller.WritePerm{Group: work.GroupCore, Kind: work.KindSecret, Entrance: controller.EntranceSpec, Verb: controller.VerbDelete}
		gotScope.OwnershipScopes[controller.GroupKind{Group: work.GroupWork, Kind: work.KindUnit}] = ownership.RootScope(ownership.PermAll)

		// Client must still reject secret List and foreign tenant Get, and still allow acme workload List.
		if _, err := wlClient.List(ctx, "acme", work.GroupCore, work.KindSecret, resource.ListOptions{}); !errors.Is(err, controller.ErrOutOfScope) {
			t.Fatalf("List(secret) after scope mutation = %v, want ErrOutOfScope", err)
		}
		if _, _, err := wlClient.Get(ctx, "evil", keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}); !errors.Is(err, controller.ErrOutOfScope) {
			t.Fatalf("Get(evil tenant) after scope mutation = %v, want ErrOutOfScope", err)
		}
		if _, err := wlClient.List(ctx, "acme", work.GroupWork, work.KindWorkload, resource.ListOptions{}); err != nil {
			t.Fatalf("List(acme workload) after scope mutation = %v, want nil", err)
		}

		// Also verify StatusPrefixes deep copy on unit-placement scope.
		origPlScope := controller.UnitPlacementControllerScope("acme")
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     origPlScope,
			Principal: pPlacement,
			Backend:   tc.backend,
			Clock:     tc.clock,
			Rand:      tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient(pl): %v", err)
		}
		unitGK := controller.GroupKind{Group: work.GroupWork, Kind: work.KindUnit}
		origPlScope.ReadOnlySys[0] = "/sys/evil/"
		origPlScope.StatusPrefixes[unitGK][0][2] = "Phase"
		origPlScope.StatusPrefixes[unitGK] = append(origPlScope.StatusPrefixes[unitGK], ownership.Path{"status", "phase"})

		gotPl := plClient.Scope()
		gotPl.StatusPrefixes[unitGK][0][1] = "phase"
		gotPl.ReadOnlySys[0] = "/sys/other/"

		freshPl := plClient.Scope()
		if !slices.Equal(freshPl.ReadOnlySys, []controller.SysResource{controller.SysNodes, controller.SysNodeHealth}) {
			t.Fatalf("ReadOnlySys corrupted: %v", freshPl.ReadOnlySys)
		}
		if got := freshPl.StatusPrefixes[unitGK]; len(got) != 2 || !got[0].Equal(ownership.Path{"status", "condition", work.ConditionScheduled}) {
			t.Fatalf("StatusPrefixes corrupted: %v", got)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-0"}
		dummyDoc := controller.BuildSpecEnvelope(uObj, 1, lkal.Record{})
		if _, err := plClient.CheckThenPatchStatus(ctx, "acme", uObj, &dummyDoc, func(lkal.Record) ([]patch.Op, bool, error) {
			return []patch.Op{{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum("running")}}, true, nil
		}); !errors.Is(err, controller.ErrOutOfScope) {
			t.Fatalf("PatchStatus(status/phase) after StatusPrefixes mutation = %v, want ErrOutOfScope", err)
		}
	})

	t.Run("UnitSourcedRefProofRejectedAndWorkloadSourcedAllowed", func(t *testing.T) {
		secSpec, _ := work.EncodeSecretSpec(work.SecretSpec{Data: map[string]string{"k": "v"}})
		wlSecret := keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "from-wl"}
		unitSecret := keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "from-unit"}
		for _, sObj := range []keyspace.Object{wlSecret, unitSecret} {
			if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(sObj, 0, secSpec)); err != nil {
				t.Fatalf("create %v: %v", sObj, err)
			}
		}

		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "app"}
		if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("app", 1, "alpine", map[string]lkal.Ref{
			"db": {"secret", "from-wl"},
		})); err != nil {
			t.Fatalf("create workload: %v", err)
		}
		// Admin creates a unit referencing from-unit (creates real back-ref index AND spec/refs).
		adminUnit := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "admin-unit"}
		adminUnitSpec, err := work.EncodeUnitSpec(work.UnitSpec{
			Containers: singleContainer("alpine"),
			Refs:       map[string]lkal.Ref{"tok": {"secret", "from-unit"}},
		})
		if err != nil {
			t.Fatalf("encode admin unit: %v", err)
		}
		if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(adminUnit, 0, adminUnitSpec)); err != nil {
			t.Fatalf("create admin-unit: %v", err)
		}

		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
		})
		plClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
		})

		if _, ok, err := wlClient.GetReferenced(ctx, "acme", wlSecret, wlObj); err != nil || !ok {
			t.Fatalf("wl GetReferenced(from-wl via workload) = (%v, %v), want (true, nil)", ok, err)
		}
		if _, _, err := wlClient.GetReferenced(ctx, "acme", unitSecret, adminUnit); !errors.Is(err, controller.ErrOutOfScope) {
			t.Fatalf("wl GetReferenced(from-unit via unit) = %v, want ErrOutOfScope", err)
		}
		if _, _, err := plClient.GetReferenced(ctx, "acme", unitSecret, adminUnit); !errors.Is(err, controller.ErrOutOfScope) {
			t.Fatalf("pl GetReferenced(from-unit via unit) = %v, want ErrOutOfScope", err)
		}
	})

	t.Run("NegativeCrossTenantWriteUnauthorizedKindWriteAndCheckWatchOnRun", func(t *testing.T) {
		wlScope := controller.WorkloadControllerScope("acme")
		plScope := controller.UnitPlacementControllerScope("acme")

		unitSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			Containers: singleContainer("alpine"),
		})
		unitDecl := controller.BuildSpecEnvelope(keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}, 1, unitSpec)
		secSpec, _ := work.EncodeSecretSpec(work.SecretSpec{Data: map[string]string{"a": "b"}})
		secDecl := controller.BuildSpecEnvelope(keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "s"}, 1, secSpec)
		wlDecl := makeWorkloadEnv("w", 1, "alpine", nil)

		neg := []struct {
			name  string
			scope controller.ControllerScope
			req   controller.Request
		}{
			{
				name:  "cross-tenant unit apply",
				scope: wlScope,
				req:   controller.Request{Tenant: "beta", Object: keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}, Entrance: controller.EntranceSpec, Verb: controller.VerbApply, Declaration: &unitDecl},
			},
			{
				name:  "cross-tenant unit delete",
				scope: wlScope,
				req:   controller.Request{Tenant: "beta", Object: keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}, Entrance: controller.EntranceSpec, Verb: controller.VerbDelete},
			},
			{
				name:  "cross-tenant placement status patch",
				scope: plScope,
				req:   controller.Request{Tenant: "beta", Object: keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}, Entrance: controller.EntranceStatus, Verb: controller.VerbPatchStatus, StatusPaths: []ownership.Path{{"status", "condition", work.ConditionScheduled}}},
			},
			{
				name:  "unauthorized kind secret apply by workload",
				scope: wlScope,
				req:   controller.Request{Tenant: "acme", Object: keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "s"}, Entrance: controller.EntranceSpec, Verb: controller.VerbApply, Declaration: &secDecl},
			},
			{
				name:  "unauthorized workload spec apply by workload",
				scope: wlScope,
				req:   controller.Request{Tenant: "acme", Object: keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}, Entrance: controller.EntranceSpec, Verb: controller.VerbApply, Declaration: &wlDecl},
			},
			{
				name:  "unauthorized workload status update by placement",
				scope: plScope,
				req:   controller.Request{Tenant: "acme", Object: keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}, Entrance: controller.EntranceStatus, Verb: controller.VerbUpdateStatus, StatusPaths: []ownership.Path{{"status", "desiredUnits"}}},
			},
		}
		for _, tcCase := range neg {
			if err := controller.InScope(tcCase.scope, tcCase.req); !errors.Is(err, controller.ErrOutOfScope) {
				t.Errorf("%s: InScope = %v, want ErrOutOfScope", tcCase.name, err)
			}
		}

		// Controller.Run rejects out-of-scope watches at startup via CheckWatch.
		synctest.Test(t, func(t *testing.T) {
			mgr, err := watchcache.NewManager(tc.root, watchcache.Config{
				ProgressInterval: time.Hour,
				BookmarkInterval: time.Hour,
			})
			if err != nil {
				t.Fatalf("NewManager: %v", err)
			}
			defer mgr.Close()
			secCache, err := mgr.Objects("acme", work.GroupCore, work.KindSecret)
			if err != nil {
				t.Fatalf("mgr.Objects(secret): %v", err)
			}
			wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope: wlScope, Principal: pWorkload, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
			})
			badWatchCtrl, err := controller.NewController(controller.RunnerConfig{
				Client: wlClient,
				Watches: []controller.WatchSource{
					{Tenant: "acme", Group: work.GroupCore, Kind: work.KindSecret, Cache: secCache},
				},
				Reconcile: func(context.Context, string) error { return nil },
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}
			if err := badWatchCtrl.Run(ctx); !errors.Is(err, controller.ErrOutOfScope) {
				t.Fatalf("Run(non-primary secret watch) = %v, want ErrOutOfScope", err)
			}

			wlCache, err := mgr.Objects("acme", work.GroupWork, work.KindWorkload)
			if err != nil {
				t.Fatalf("mgr.Objects(workload): %v", err)
			}
			badTenantWatchCtrl, err := controller.NewController(controller.RunnerConfig{
				Client: wlClient,
				Watches: []controller.WatchSource{
					{Tenant: "other", Group: work.GroupWork, Kind: work.KindWorkload, Cache: wlCache},
				},
				Reconcile: func(context.Context, string) error { return nil },
			})
			if err != nil {
				t.Fatalf("NewController(foreign tenant): %v", err)
			}
			if err := badTenantWatchCtrl.Run(ctx); !errors.Is(err, controller.ErrOutOfScope) {
				t.Fatalf("Run(foreign tenant watch) = %v, want ErrOutOfScope", err)
			}
		})
	})
}

func TestRoCAllFiveEntrancesFailClosedBudgetCreateOnlyAndReadFailures(t *testing.T) {
	t.Run("FailClosedZeroRetriesOnAllFiveEntrances", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 301)
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		wlUID := controller.EnvelopeUID(wlDoc)
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		uSpecV1, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:    lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID: wlUID,
			Containers: map[string]work.ContainerSpec{
				"main": {Order: 10, Image: "v1", Env: map[string]string{"A": "1", "B": "2"}},
			},
		})
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpecV1), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed unit: %v", err)
		}
		uSpecV2, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:    lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID: wlUID,
			Containers: map[string]work.ContainerSpec{
				"main": {Order: 10, Image: "v2", Env: map[string]string{"A": "1"}},
			},
		})
		wlStatusRec, _ := work.EncodeWorkloadStatus(work.WorkloadStatus{
			ObservedGeneration: 1, DesiredUnits: 1, CurrentUnits: 1, ReadyUnits: 0,
			Conditions: map[string]work.Condition{
				work.ConditionReady:       {State: "false", Reason: "Reconciling"},
				work.ConditionProgressing: {State: "true", Reason: "Reconciling"},
			},
		})

		failClosedErrs := []struct {
			name string
			err  error
		}{
			{"K201", &ownership.Error{Code: ownership.CodeOwnershipConflict}},
			{"K401", &ownership.Error{Code: ownership.CodePolicyDenied}},
			{"non-rev patch.Conflict", &patch.Error{Kind: patch.Conflict, Path: "status/phase"}},
			{"tenant.ErrFenced", tenant.ErrFenced},
			{"store.ErrTooLarge", store.ErrTooLarge},
			{"wire 403", &wire.Error{Kind: wire.KindForbidden, Status: 403, Message: "forbidden"}},
			{"read failure ErrReadFailed", fmt.Errorf("%w: store down", resource.ErrReadFailed)},
			{"read failure wire 503 no code", &wire.Error{Kind: wire.KindUnavailable, Status: 503, Message: "unavailable"}},
		}

		for _, fc := range failClosedErrs {
			t.Run("Apply/"+fc.name, func(t *testing.T) {
				fb := &faultBackend{
					Backend: tc.backend,
					onApply: func(int, context.Context, string, identity.Principal, lkal.Record, resource.ApplyOptions) (resource.ApplyResult, error) {
						return resource.ApplyResult{}, fc.err
					},
				}
				cl, _ := controller.NewScopedClient(controller.ClientConfig{
					Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: tc.clock, Rand: tc.rand,
				})
				out, err := cl.CheckThenApply(ctx, "acme", uObj, nil, func(*lkal.Record) (lkal.Record, bool, error) {
					return uSpecV2, true, nil
				})
				if err == nil || fb.applyCalls != 1 || out.Attempts != 1 {
					t.Fatalf("CheckThenApply(%s): calls=%d attempts=%d err=%v, want 1/1/non-nil", fc.name, fb.applyCalls, out.Attempts, err)
				}
			})
			t.Run("Prune/"+fc.name, func(t *testing.T) {
				fb := &faultBackend{
					Backend: tc.backend,
					onPrune: func(int, context.Context, string, identity.Principal, lkal.Record, resource.ApplyOptions) (resource.ApplyResult, error) {
						return resource.ApplyResult{}, fc.err
					},
				}
				cl, _ := controller.NewScopedClient(controller.ClientConfig{
					Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: fb, Clock: tc.clock, Rand: tc.rand,
				})
				out, err := cl.CheckThenPrune(ctx, "acme", uObj, nil, func(lkal.Record) (lkal.Record, bool, error) {
					return lkal.Record{}, true, nil
				})
				if err == nil || fb.pruneCalls != 1 || out.Attempts != 1 {
					t.Fatalf("CheckThenPrune(%s): calls=%d attempts=%d err=%v, want 1/1/non-nil", fc.name, fb.pruneCalls, out.Attempts, err)
				}
			})
			t.Run("ApplyExact/"+fc.name, func(t *testing.T) {
				fb := &faultBackend{
					Backend: tc.backend,
					onApplyExact: func(int, context.Context, string, identity.Principal, lkal.Record, resource.ApplyOptions) (resource.ApplyResult, error) {
						return resource.ApplyResult{}, fc.err
					},
				}
				cl, _ := controller.NewScopedClient(controller.ClientConfig{
					Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: tc.clock, Rand: tc.rand,
				})
				out, err := cl.CheckThenApplyExact(ctx, "acme", uObj, nil, func(lkal.Record) (lkal.Record, bool, error) {
					return uSpecV2, true, nil
				})
				if err == nil || fb.applyExactCalls != 1 || out.Attempts != 1 {
					t.Fatalf("CheckThenApplyExact(%s): calls=%d attempts=%d err=%v, want 1/1/non-nil", fc.name, fb.applyExactCalls, out.Attempts, err)
				}
			})
			t.Run("UpdateStatus/"+fc.name, func(t *testing.T) {
				fb := &faultBackend{
					Backend: tc.backend,
					onStatusCall: func(int, context.Context, string, lkal.Record) (lkal.Record, error) {
						return lkal.Record{}, fc.err
					},
				}
				cl, _ := controller.NewScopedClient(controller.ClientConfig{
					Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: tc.clock, Rand: tc.rand,
				})
				out, err := cl.CheckThenUpdateStatus(ctx, "acme", wlObj, nil, func(lkal.Record) (lkal.Record, bool, error) {
					return wlStatusRec, true, nil
				})
				if err == nil || fb.statusCalls != 1 || out.Attempts != 1 {
					t.Fatalf("CheckThenUpdateStatus(%s): calls=%d attempts=%d err=%v, want 1/1/non-nil", fc.name, fb.statusCalls, out.Attempts, err)
				}
			})
			t.Run("PatchStatus/"+fc.name, func(t *testing.T) {
				fb := &faultBackend{
					Backend: tc.backend,
					onPatch: func(int, context.Context, string, keyspace.Object, []patch.Op) (lkal.Record, error) {
						return lkal.Record{}, fc.err
					},
				}
				cl, _ := controller.NewScopedClient(controller.ClientConfig{
					Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: fb, Clock: tc.clock, Rand: tc.rand,
				})
				out, err := cl.CheckThenPatchStatus(ctx, "acme", uObj, nil, func(lkal.Record) ([]patch.Op, bool, error) {
					return []patch.Op{{
						Kind: patch.OpSet,
						Path: "status/condition/" + work.ConditionScheduled,
						Value: lkal.Record{Fields: []lkal.Field{
							{Key: "state", Value: lkal.Enum("false")},
							{Key: "reason", Value: lkal.String("Unschedulable")},
						}},
					}}, true, nil
				})
				if err == nil || fb.patchCalls != 1 || out.Attempts != 1 {
					t.Fatalf("CheckThenPatchStatus(%s): calls=%d attempts=%d err=%v, want 1/1/non-nil", fc.name, fb.patchCalls, out.Attempts, err)
				}
			})
			t.Run("Delete/"+fc.name, func(t *testing.T) {
				fb := &faultBackend{
					Backend: tc.backend,
					onDelete: func(int, context.Context, string, keyspace.Object, int64) error {
						return fc.err
					},
				}
				cl, _ := controller.NewScopedClient(controller.ClientConfig{
					Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: tc.clock, Rand: tc.rand,
				})
				deleted, err := cl.CheckThenDelete(ctx, "acme", uObj, nil, func(lkal.Record) (bool, error) {
					return true, nil
				})
				if err == nil || deleted || fb.deleteCalls != 1 {
					t.Fatalf("CheckThenDelete(%s): calls=%d deleted=%v err=%v, want 1/false/non-nil", fc.name, fb.deleteCalls, deleted, err)
				}
			})
		}

		// Positive CheckThenApplyExact execution against real Objects retires removed env leaf atomically.
		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
		})
		pruned, err := wlClient.CheckThenApplyExact(ctx, "acme", uObj, nil, func(lkal.Record) (lkal.Record, bool, error) {
			return uSpecV2, true, nil
		})
		if err != nil || !pruned.Applied || pruned.Attempts != 1 {
			t.Fatalf("CheckThenApplyExact real objects = (%+v, %v), want Applied=true Attempts=1", pruned, err)
		}
		gotU, err := controller.DecodeUnitItem(pruned.Object)
		if err != nil {
			t.Fatalf("DecodeUnitItem: %v", err)
		}
		if _, stillHasB := gotU.Spec.Containers["main"].Env["B"]; stillHasB {
			t.Fatalf("CheckThenApplyExact did not retire env B: %+v", gotU.Spec.Containers["main"].Env)
		}
	})

	t.Run("DefaultMaxImmediateRetriesIsLiterally6Attempts", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 303)
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		uSpecV1, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("v1"),
		})
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpecV1), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed unit: %v", err)
		}
		casErr := &envelope.Error{Kind: envelope.ErrConflict, Path: resource.RevisionPath, Detail: "always conflict"}
		for _, cfgMax := range []int{0, -1, 5} {
			fb := &faultBackend{
				Backend: tc.backend,
				onApply: func(int, context.Context, string, identity.Principal, lkal.Record, resource.ApplyOptions) (resource.ApplyResult, error) {
					return resource.ApplyResult{}, casErr
				},
			}
			cl, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope:               controller.WorkloadControllerScope("acme"),
				Principal:           pWorkload,
				Backend:             fb,
				Clock:               &instantSimClock{now: tc.clock.Now()},
				Rand:                sim.NewDetRand(303),
				MaxImmediateRetries: cfgMax,
			})
			out, err := cl.CheckThenApply(ctx, "acme", uObj, nil, func(*lkal.Record) (lkal.Record, bool, error) {
				return uSpecV1, true, nil
			})
			if !errors.Is(err, controller.ErrConflictBudgetExhausted) {
				t.Fatalf("cfgMax=%d: err=%v, want ErrConflictBudgetExhausted", cfgMax, err)
			}
			if !errors.Is(err, casErr) {
				t.Fatalf("cfgMax=%d: err=%v does not unwrap cause via errors.Is", cfgMax, err)
			}
			if out.Attempts != 6 || fb.applyCalls != 6 {
				t.Fatalf("cfgMax=%d: attempts=%d applyCalls=%d, want literal 6", cfgMax, out.Attempts, fb.applyCalls)
			}
		}
	})

	t.Run("CreateOnlyPreventsSamePrincipalOverwriteOnRealObjects", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 307)
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		wlUID := controller.EnvelopeUID(wlDoc)
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		peerSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   wlUID,
			Containers: singleContainer("peer:v1"),
		})
		mySpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   wlUID,
			Containers: singleContainer("mine:v1"),
		})

		var sawCreateOnly bool
		var sawCASConflict bool
		fb := &faultBackend{Backend: tc.backend}
		fb.onApply = func(call int, callCtx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
			if call == 1 {
				sawCreateOnly = opts.CreateOnly && controller.EnvelopeRevision(decl) == 0
				// Same principal creates the unit first before our CreateOnly Apply runs.
				if _, err := tc.objects.Apply(callCtx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, peerSpec), resource.ApplyOptions{}); err != nil {
					return resource.ApplyResult{}, err
				}
			}
			res, err := tc.backend.Apply(callCtx, tn, p, decl, opts)
			if call == 1 && resource.IsTransientCASConflict(err) {
				sawCASConflict = true
			}
			return res, err
		}

		cl, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.WorkloadControllerScope("acme"),
			Principal: pWorkload,
			Backend:   fb,
			Clock:     &instantSimClock{now: tc.clock.Now()},
			Rand:      sim.NewDetRand(307),
		})
		out, err := cl.CheckThenApply(ctx, "acme", uObj, nil, func(latest *lkal.Record) (lkal.Record, bool, error) {
			if latest != nil {
				return lkal.Record{}, false, nil
			}
			return mySpec, true, nil
		})
		if err != nil {
			t.Fatalf("CheckThenApply(CreateOnly race): %v", err)
		}
		if !sawCreateOnly {
			t.Fatal("absent-target CheckThenApply did not set ApplyOptions.CreateOnly=true with rev=0")
		}
		if !sawCASConflict {
			t.Fatal("real Objects.Apply did not return CAS conflict on CreateOnly race")
		}
		if out.Applied || fb.applyCalls != 1 {
			t.Fatalf("expected NoOp after re-read without overwrite, got applied=%v calls=%d", out.Applied, fb.applyCalls)
		}
		stored, err := tc.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get stored unit: %v", err)
		}
		gotU, _ := controller.DecodeUnitItem(stored)
		if gotU.Spec.Containers["main"].Image != "peer:v1" {
			t.Fatalf("CreateOnly race overwrote peer image: got %q, want peer:v1", gotU.Spec.Containers["main"].Image)
		}
	})

	t.Run("ReadFailureClassificationAndShellWrapping", func(t *testing.T) {
		readFailCases := []struct {
			name string
			err  error
			want bool
		}{
			{"nil", nil, false},
			{"resource.ErrReadFailed", resource.ErrReadFailed, true},
			{"wrapped ErrReadFailed", fmt.Errorf("backend: %w", resource.ErrReadFailed), true},
			{"wire 503 empty code", &wire.Error{Kind: wire.KindUnavailable, Status: http.StatusServiceUnavailable, Message: "store unavailable"}, true},
			{"wire 503 K502 is NOT read failure", &wire.Error{Kind: wire.KindUnavailable, Status: http.StatusServiceUnavailable, Code: ownership.CodeIndeterminateOutcome, Message: "indeterminate"}, false},
			{"wire 410 Gone", &wire.Error{Kind: wire.KindGone, Status: http.StatusGone, Message: "compacted"}, false},
			{"wire 422 Unprocessable", &wire.Error{Kind: wire.KindUnprocessable, Status: http.StatusUnprocessableEntity, Message: "bad"}, false},
			{"wire 400 BadRequest", &wire.Error{Kind: wire.KindBadRequest, Status: http.StatusBadRequest, Message: "bad"}, false},
			{"wire 413 TooLarge", &wire.Error{Kind: wire.KindTooLarge, Status: http.StatusRequestEntityTooLarge, Message: "large"}, false},
			{"wire 409 Conflict", &wire.Error{Kind: wire.KindConflict, Status: http.StatusConflict, Code: ownership.CodeOwnershipConflict, Message: "k201"}, false},
			{"wire 409 CasConflict", &wire.Error{Kind: wire.KindCasConflict, Status: http.StatusConflict, Path: "meta/revision", Message: "cas"}, false},
			{"joined fail-closed + wire 503 no-code", errors.Join(&wire.Error{Kind: wire.KindForbidden, Status: 403, Message: "no"}, &wire.Error{Kind: wire.KindUnavailable, Status: 503, Message: "down"}), true},
			{"joined wire 403 + wire 503 K502", errors.Join(&wire.Error{Kind: wire.KindForbidden, Status: 403, Message: "no"}, &wire.Error{Kind: wire.KindUnavailable, Status: 503, Code: ownership.CodeIndeterminateOutcome, Message: "k502"}), false},
		}
		for _, rc := range readFailCases {
			if got := controller.IsReadFailure(rc.err); got != rc.want {
				t.Errorf("IsReadFailure(%s) = %v, want %v", rc.name, got, rc.want)
			}
			if rc.want {
				if disp := controller.ClassifyWriteError(rc.err); disp != controller.DispositionFailClosed {
					t.Errorf("ClassifyWriteError(%s) = %v, want DispositionFailClosed (no in-place retry)", rc.name, disp)
				}
				if !controller.ShouldRequeueError(rc.err) {
					t.Errorf("ShouldRequeueError(%s) = false, want true", rc.name)
				}
			}
		}
		// Joined wire 403 + wire 503 K502 must still be requeueable as indeterminate.
		joinedK502 := errors.Join(
			&wire.Error{Kind: wire.KindForbidden, Status: 403, Message: "no"},
			&wire.Error{Kind: wire.KindUnavailable, Status: 503, Code: ownership.CodeIndeterminateOutcome, Message: "k502"},
		)
		if !controller.ShouldRequeueError(joinedK502) {
			t.Fatal("ShouldRequeueError(joined 403 + K502) = false, want true")
		}

		// Shell read wrapping: Get, List, ListNodes, GetReferenced wrap transient read errors
		// with resource.ErrReadFailed, and never wrap ErrNotFound.
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 311)
		rawErr := errors.New("backend transport reset")
		rb := &readFaultBackend{Backend: tc.backend}
		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: rb, Clock: tc.clock, Rand: tc.rand,
		})
		plClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: rb, Clock: tc.clock, Rand: tc.rand,
		})
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}

		rb.getErr = rawErr
		if _, _, err := wlClient.Get(ctx, "acme", wlObj); !errors.Is(err, resource.ErrReadFailed) || !errors.Is(err, rawErr) {
			t.Fatalf("Get wrap = %v, want ErrReadFailed wrapping rawErr", err)
		}
		rb.getErr = resource.ErrNotFound
		if _, _, err := wlClient.Get(ctx, "acme", wlObj); errors.Is(err, resource.ErrReadFailed) || !errors.Is(err, resource.ErrNotFound) {
			t.Fatalf("Get(ErrNotFound) = %v, must NOT wrap with ErrReadFailed", err)
		}
		rb.getErr = nil

		rb.listErr = rawErr
		if _, err := wlClient.List(ctx, "acme", work.GroupWork, work.KindUnit, resource.ListOptions{}); !errors.Is(err, resource.ErrReadFailed) || !errors.Is(err, rawErr) {
			t.Fatalf("List wrap = %v, want ErrReadFailed wrapping rawErr", err)
		}
		rb.listErr = nil

		rb.listNodesErr = rawErr
		if _, _, err := plClient.ListNodes(ctx); !errors.Is(err, resource.ErrReadFailed) || !errors.Is(err, rawErr) {
			t.Fatalf("ListNodes wrap = %v, want ErrReadFailed wrapping rawErr", err)
		}
		rb.listNodesErr = nil

		// GetReferenced wraps HasBackRef errors once source spec references target.
		secObj := keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "s"}
		secSpec, _ := work.EncodeSecretSpec(work.SecretSpec{Data: map[string]string{"k": "v"}})
		if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(secObj, 0, secSpec)); err != nil {
			t.Fatalf("create s: %v", err)
		}
		if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", map[string]lkal.Ref{
			"s": {"secret", "s"},
		})); err != nil {
			t.Fatalf("create w: %v", err)
		}
		rb.hasBackRefErr = rawErr
		if _, _, err := wlClient.GetReferenced(ctx, "acme", secObj, wlObj); !errors.Is(err, resource.ErrReadFailed) || !errors.Is(err, rawErr) {
			t.Fatalf("GetReferenced(HasBackRef err) = %v, want ErrReadFailed wrapping rawErr", err)
		}
	})

	t.Run("ComputeIdempotencyOnPostWriteState", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 313)
		tc.addReadyNode(t, "node-a")
		if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 2, "v1", nil)); err != nil {
			t.Fatalf("create w: %v", err)
		}
		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
		})
		plClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
		})

		// Converge workload + units + placements.
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "w"); err != nil {
			t.Fatalf("wl pass 1: %v", err)
		}
		for _, name := range []string{"w-0", "w-1"} {
			if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", name); err != nil {
				t.Fatalf("pl %s: %v", name, err)
			}
			// Passing post-write unit state back into ReconcilePlacement yields 0 actions.
			uDoc, _ := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: name})
			uItem, _ := controller.DecodeUnitItem(uDoc)
			recs, _, _ := tc.nodes.List(ctx)
			cands := make([]work.NodeCandidate, len(recs))
			for i, r := range recs {
				cands[i] = work.NodeCandidateFromRecords(r, nil)
			}
			if acts, err := controller.ReconcilePlacement(controller.PlacementSnapshot{Tenant: "acme", Unit: uItem, Nodes: cands}); err != nil || len(acts) != 0 {
				t.Fatalf("post-write ReconcilePlacement(%s) = (%d acts, %v), want 0", name, len(acts), err)
			}
		}
		// Run workload pass 2 so workload status reflects the created units, then verify 0 actions.
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "w"); err != nil {
			t.Fatalf("wl pass 2: %v", err)
		}
		wlDoc, _ := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"})
		wlItem, _ := controller.DecodeWorkloadItem(wlDoc)
		uList, _ := tc.objects.List(ctx, work.GroupWork, work.KindUnit, resource.ListOptions{})
		units := make([]controller.UnitItem, len(uList.Items))
		for i, d := range uList.Items {
			units[i], _ = controller.DecodeUnitItem(d)
		}
		if acts, err := controller.ReconcileWorkload(controller.WorkloadSnapshot{Tenant: "acme", WorkloadName: wlItem.Name, Workload: &wlItem, Units: units}); err != nil || len(acts) != 0 {
			t.Fatalf("post-write ReconcileWorkload = (%d acts, %v), want 0", len(acts), err)
		}
	})
}

type readFaultBackend struct {
	controller.Backend
	getErr            error
	listErr           error
	listNodesErr      error
	listNodeHealthErr error
	hasBackRefErr     error
}

func (b *readFaultBackend) Get(ctx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
	if b.getErr != nil {
		return lkal.Record{}, false, b.getErr
	}
	return b.Backend.Get(ctx, tn, obj)
}

func (b *readFaultBackend) List(ctx context.Context, tn, g, k string, opts resource.ListOptions) (resource.ListResult, error) {
	if b.listErr != nil {
		return resource.ListResult{}, b.listErr
	}
	return b.Backend.List(ctx, tn, g, k, opts)
}

func (b *readFaultBackend) ListNodes(ctx context.Context) ([]liveness.Record, store.Rev, error) {
	if b.listNodesErr != nil {
		return nil, 0, b.listNodesErr
	}
	return b.Backend.ListNodes(ctx)
}

func (b *readFaultBackend) ListNodeHealth(ctx context.Context, atRev store.Rev) ([]nodehealth.Record, error) {
	if b.listNodeHealthErr != nil {
		return nil, b.listNodeHealthErr
	}
	return b.Backend.ListNodeHealth(ctx, atRev)
}

func (b *readFaultBackend) HasBackRef(ctx context.Context, tn string, target, source keyspace.Object) (bool, error) {
	if b.hasBackRefErr != nil {
		return false, b.hasBackRefErr
	}
	return b.Backend.HasBackRef(ctx, tn, target, source)
}

func TestRoCFullInputReevaluationOnRetry(t *testing.T) {
	t.Run("WorkloadStatusRetryObservesFreshChildUnitPhase", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 401)
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}
		wlCreated, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlCreated),
			Containers: singleContainer("v1"),
		})
		uRes, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("seed w-0: %v", err)
		}

		// Right before UpdateStatus call 1, mark w-0 Running AND bump workload revision so UpdateStatus hits real CAS conflict.
		fb := &faultBackend{Backend: tc.backend}
		fb.onStatusCall = func(call int, callCtx context.Context, tn string, cand lkal.Record) (lkal.Record, error) {
			if call == 1 {
				if _, err := tc.objects.PatchStatus(callCtx, uObj, []patch.Op{
					{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(controller.EnvelopeRevision(uRes.Object))},
					{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum(work.PhaseRunning)},
				}); err != nil {
					return lkal.Record{}, err
				}
				curWl, err := tc.objects.Get(callCtx, wlObj)
				if err != nil {
					return lkal.Record{}, err
				}
				if _, err := tc.objects.Patch(callCtx, pAdmin, wlObj, []patch.Op{
					{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(controller.EnvelopeRevision(curWl))},
					{Kind: patch.OpSet, Path: "meta/labels/bump", Value: lkal.String("1")},
				}); err != nil {
					return lkal.Record{}, err
				}
			}
			return tc.backend.UpdateStatus(callCtx, tn, cand)
		}

		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb,
			Clock: &instantSimClock{now: tc.clock.Now()}, Rand: sim.NewDetRand(401),
		})
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "w"); err != nil {
			t.Fatalf("ExecuteWorkloadReconcile: %v", err)
		}
		if fb.statusCalls != 2 {
			t.Fatalf("statusCalls = %d, want 2 (1 CAS conflict + 1 re-evaluated retry)", fb.statusCalls)
		}
		wlDoc, _ := tc.objects.Get(ctx, wlObj)
		wlItem, _ := controller.DecodeWorkloadItem(wlDoc)
		if wlItem.Status.ReadyUnits != 1 || wlItem.Status.Conditions[work.ConditionReady].State != "true" {
			t.Fatalf("retried UpdateStatus did not observe fresh Running child unit: %+v", wlItem.Status)
		}
	})

	t.Run("WorkloadApplyRetryAbortsWhenActionKindChangesToDelete", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 403)
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 2, "v2", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		u0 := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		u1 := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-1"}
		oldSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("v1"),
		})
		for _, obj := range []keyspace.Object{u0, u1} {
			if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(obj, 0, oldSpec), resource.ApplyOptions{}); err != nil {
				t.Fatalf("seed %v: %v", obj, err)
			}
		}

		// When ApplyExact(w-1) hits call 1, scale workload down to replicas=1 so w-1 now wants ActionDelete (changed kind!).
		var w1ApplyExactCalls int
		fb := &faultBackend{Backend: tc.backend}
		fb.onApplyExact = func(call int, callCtx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
			obj, _ := envelope.Object(decl)
			if obj == u1 {
				w1ApplyExactCalls++
				if w1ApplyExactCalls == 1 {
					scaledSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
						Replicas: 1, Template: singleContainerTemplate("v2"),
					})
					if _, err := tc.objects.Update(callCtx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(wlDoc), scaledSpec)); err != nil {
						return resource.ApplyResult{}, err
					}
					return resource.ApplyResult{}, &envelope.Error{Kind: envelope.ErrConflict, Path: resource.RevisionPath, Detail: "cas"}
				}
			}
			return tc.backend.ApplyExact(callCtx, tn, p, decl, opts)
		}

		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb,
			Clock: &instantSimClock{now: tc.clock.Now()}, Rand: sim.NewDetRand(403),
		})
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "w"); err != nil {
			t.Fatalf("ExecuteWorkloadReconcile: %v", err)
		}
		if w1ApplyExactCalls != 1 || fb.deleteCalls != 0 {
			t.Fatalf("w1ApplyExactCalls=%d deleteCalls=%d, want 1 and 0 (changed kind finishes as no-op)", w1ApplyExactCalls, fb.deleteCalls)
		}
		// w-1 must still exist with v1 (neither updated to v2 nor deleted during the Apply retry).
		u1Doc, err := tc.objects.Get(ctx, u1)
		if err != nil {
			t.Fatalf("w-1 unexpectedly deleted during Apply retry: %v", err)
		}
		u1Item, _ := controller.DecodeUnitItem(u1Doc)
		if u1Item.Spec.Containers["main"].Image != "v1" {
			t.Fatalf("w-1 image = %q, want v1 unchanged", u1Item.Spec.Containers["main"].Image)
		}
	})

	t.Run("PlacementRetryObservesFreshNodeList", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 407)
		tc.addReadyNode(t, "node-a")
		tc.addReadyNode(t, "node-b")
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("v1"),
		})
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed w-0: %v", err)
		}

		// Initial pass chooses node-a; right before Apply call 1, evict node-a and inject CAS conflict.
		// Retry must re-read ListNodes and place onto node-b instead of stale node-a.
		fb := &faultBackend{Backend: tc.backend}
		fb.onApply = func(call int, callCtx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
			if call == 1 {
				tc.markNodeEvictable(t, "node-a", 2)
				return resource.ApplyResult{}, &envelope.Error{Kind: envelope.ErrConflict, Path: resource.RevisionPath, Detail: "cas"}
			}
			return tc.backend.Apply(callCtx, tn, p, decl, opts)
		}
		plClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: fb,
			Clock: &instantSimClock{now: tc.clock.Now()}, Rand: sim.NewDetRand(407),
		})
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("ExecutePlacementReconcile: %v", err)
		}
		if fb.applyCalls != 2 {
			t.Fatalf("applyCalls = %d, want 2", fb.applyCalls)
		}
		uDoc, _ := tc.objects.Get(ctx, uObj)
		uItem, _ := controller.DecodeUnitItem(uDoc)
		if uItem.Spec.Placement == nil || uItem.Spec.Placement.Node != "node-b" {
			t.Fatalf("retried placement = %+v, want node-b from fresh ListNodes", uItem.Spec.Placement)
		}
	})
}

func TestContinueOnFailClosedAndPureCoreFailureReasons(t *testing.T) {
	t.Run("WorkloadContinuesOtherTargetsRecordsUnitsReconciledAndIdempotentSecondPass", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 501)
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 3, "app:v2", nil))
		if err != nil {
			t.Fatalf("create web: %v", err)
		}
		// Rogue pre-creates web-0 so workload Apply on web-0 fails closed with K201.
		u0 := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
		rogueSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "web"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("rogue:v1"),
		})
		if _, err := tc.objects.Apply(ctx, pRogue, controller.BuildSpecEnvelope(u0, 0, rogueSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed rogue web-0: %v", err)
		}

		fb := &faultBackend{Backend: tc.backend}
		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: tc.clock, Rand: tc.rand,
		})

		// Pass 1: web-0 hits K201, web-1 and web-2 still get created, workload status records UnitsReconciled=false/OwnershipConflict.
		err = controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web")
		if !errors.Is(err, ownership.ErrOwnershipConflict) {
			t.Fatalf("pass 1 err = %v, want K201", err)
		}
		for _, name := range []string{"web-1", "web-2"} {
			uDoc, gerr := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: name})
			if gerr != nil {
				t.Fatalf("independent unit %s was not created after web-0 K201: %v", name, gerr)
			}
			uItem, _ := controller.DecodeUnitItem(uDoc)
			if uItem.Spec.Containers["main"].Image != "app:v2" {
				t.Fatalf("unit %s image = %q, want app:v2", name, uItem.Spec.Containers["main"].Image)
			}
		}
		wlDoc1, _ := tc.objects.Get(ctx, wlObj)
		wlItem1, _ := controller.DecodeWorkloadItem(wlDoc1)
		cond := wlItem1.Status.Conditions[controller.ConditionUnitsReconciled]
		if cond.State != "false" || cond.Reason != "OwnershipConflict" {
			t.Fatalf("UnitsReconciled = %+v, want false/OwnershipConflict", cond)
		}
		if wlItem1.Status.Conditions[work.ConditionReady].State != "false" {
			t.Fatalf("Ready condition = %+v, want false", wlItem1.Status.Conditions[work.ConditionReady])
		}
		revAfterPass1 := wlItem1.Revision

		// Pass 2 on the exact same state must NOT perform any workload UpdateStatus write!
		statusCallsBefore := fb.statusCalls
		err2 := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web")
		if !errors.Is(err2, ownership.ErrOwnershipConflict) {
			t.Fatalf("pass 2 err = %v, want K201", err2)
		}
		if fb.statusCalls != statusCallsBefore {
			t.Fatalf("pass 2 wrote workload status (%d -> %d); expected 0 status writes for identical fail-closed state", statusCallsBefore, fb.statusCalls)
		}
		wlDoc2, _ := tc.objects.Get(ctx, wlObj)
		if controller.EnvelopeRevision(wlDoc2) != revAfterPass1 {
			t.Fatalf("workload revision advanced on pass 2: %d -> %d", revAfterPass1, controller.EnvelopeRevision(wlDoc2))
		}

		// After external repair (deleting rogue web-0), pass 3 converges and clears UnitsReconciled.
		u0Cur, _ := tc.objects.Get(ctx, u0)
		if err := tc.objects.Delete(ctx, u0, controller.EnvelopeRevision(u0Cur)); err != nil {
			t.Fatalf("delete rogue web-0: %v", err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
			t.Fatalf("pass 3 after repair: %v", err)
		}
		wlDoc3, _ := tc.objects.Get(ctx, wlObj)
		wlItem3, _ := controller.DecodeWorkloadItem(wlDoc3)
		if _, hasCond := wlItem3.Status.Conditions[controller.ConditionUnitsReconciled]; hasCond {
			t.Fatalf("UnitsReconciled should be cleared after repair, got %+v", wlItem3.Status.Conditions)
		}
	})

	t.Run("WorkloadRequeueableErrorStopsImmediatelyAndDoesNotRecordStatus", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 503)
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 2, "app:v1", nil)); err != nil {
			t.Fatalf("create web: %v", err)
		}
		fb := &faultBackend{
			Backend: tc.backend,
			onApply: func(int, context.Context, string, identity.Principal, lkal.Record, resource.ApplyOptions) (resource.ApplyResult, error) {
				return resource.ApplyResult{}, fmt.Errorf("%w: store unavailable", resource.ErrReadFailed)
			},
		}
		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: tc.clock, Rand: tc.rand,
		})
		err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web")
		if !controller.IsReadFailure(err) {
			t.Fatalf("err = %v, want read failure", err)
		}
		if fb.applyCalls != 1 || fb.statusCalls != 0 {
			t.Fatalf("applyCalls=%d statusCalls=%d, want 1 and 0 (stop immediately without writing status)", fb.applyCalls, fb.statusCalls)
		}
		wlDoc, _ := tc.objects.Get(ctx, wlObj)
		wlItem, _ := controller.DecodeWorkloadItem(wlDoc)
		if wlItem.HasStatus {
			t.Fatalf("requeueable error must not be recorded in workload status: %+v", wlItem.Status)
		}
	})

	t.Run("PlacementRecordsFailureInScheduledOnlyAndIdempotentSecondPass", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 509)
		tc.addReadyNode(t, "node-a")
		tc.addReadyNode(t, "node-b")
		tc.markNodeEvictable(t, "node-a", 2)

		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil))
		if err != nil {
			t.Fatalf("create web: %v", err)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
		// Rogue owns spec/placement on web-0 (placed on evicted node-a) so unit-placement Apply hits K201.
		rogueSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "web"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("app:v1"),
			Placement:  &work.Placement{Node: "node-a", Epoch: 1},
		})
		if _, err := tc.objects.Apply(ctx, pRogue, controller.BuildSpecEnvelope(uObj, 0, rogueSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed rogue web-0: %v", err)
		}

		var patchPaths [][]string
		fb := &faultBackend{Backend: tc.backend}
		fb.onPatch = func(_ int, callCtx context.Context, tn string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
			var ps []string
			for _, op := range ops {
				if op.Kind != patch.OpTest {
					ps = append(ps, op.Path)
				}
			}
			patchPaths = append(patchPaths, ps)
			return tc.backend.PatchStatus(callCtx, tn, obj, ops)
		}
		plClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: fb, Clock: tc.clock, Rand: tc.rand,
		})

		// Pass 1: K201 -> records Scheduled=false/OwnershipConflict and writes ONLY status/condition/Scheduled.
		err1 := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "web-0")
		if !errors.Is(err1, ownership.ErrOwnershipConflict) {
			t.Fatalf("placement pass 1 err = %v, want K201", err1)
		}
		if len(patchPaths) != 1 || !slices.Equal(patchPaths[0], []string{"status/condition/" + work.ConditionScheduled}) {
			t.Fatalf("placement failure patch paths = %v, want [[status/condition/Scheduled]]", patchPaths)
		}
		uDoc1, _ := tc.objects.Get(ctx, uObj)
		uItem1, _ := controller.DecodeUnitItem(uDoc1)
		sched := uItem1.Status.Conditions[work.ConditionScheduled]
		if sched.State != "false" || sched.Reason != "OwnershipConflict" {
			t.Fatalf("Scheduled = %+v, want false/OwnershipConflict", sched)
		}
		if len(uItem1.Status.Conditions) != 1 {
			t.Fatalf("placement added unexpected condition types: %+v", uItem1.Status.Conditions)
		}
		revAfterPass1 := uItem1.Revision

		// Pass 2 on identical state: 0 status writes!
		err2 := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "web-0")
		if !errors.Is(err2, ownership.ErrOwnershipConflict) {
			t.Fatalf("placement pass 2 err = %v, want K201", err2)
		}
		if len(patchPaths) != 1 {
			t.Fatalf("placement pass 2 wrote status again (patches=%v); expected 0 writes", patchPaths)
		}
		uDoc2, _ := tc.objects.Get(ctx, uObj)
		if controller.EnvelopeRevision(uDoc2) != revAfterPass1 {
			t.Fatalf("unit revision advanced on pass 2: %d -> %d", revAfterPass1, controller.EnvelopeRevision(uDoc2))
		}
	})
}

func TestRunnerCoreSyncBehaviorAndControllerRunRequeueBackoffResync(t *testing.T) {
	t.Run("RunnerCoreDirectSynchronousContract", func(t *testing.T) {
		var order []string
		var core *controller.RunnerCore
		var err error
		core, err = controller.NewRunnerCore(controller.RunnerCoreConfig{
			Rand:            sim.NewDetRand(601),
			RequeueDelay:    10 * time.Millisecond,
			RequeueMaxDelay: 40 * time.Millisecond,
			Reconcile: func(_ context.Context, key string) error {
				order = append(order, "reconcile:"+key)
				if key == "dirty-while-busy" && len(order) == 1 {
					// Mark dirty while processing; Done must re-enqueue after Reconcile returns.
					core.Enqueue("dirty-while-busy")
				}
				if key == "budget" {
					return controller.ErrConflictBudgetExhausted
				}
				if key == "k502" {
					return &ownership.Error{Code: ownership.CodeIndeterminateOutcome}
				}
				if key == "readfail" {
					return &wire.Error{Kind: wire.KindUnavailable, Status: 503, Message: "down"}
				}
				if key == "joined" {
					return errors.Join(&ownership.Error{Code: ownership.CodeOwnershipConflict}, resource.ErrReadFailed)
				}
				if key == "failclosed" {
					return &ownership.Error{Code: ownership.CodeOwnershipConflict}
				}
				return nil
			},
		})
		if err != nil {
			t.Fatalf("NewRunnerCore: %v", err)
		}

		// Empty Step is non-blocking.
		if res := core.Step(context.Background()); res.Handled {
			t.Fatalf("Step on empty queue = %+v, want Handled=false", res)
		}

		// Watch event mapping ignores bookmarks and maps normal puts.
		src := controller.WatchSource{Tenant: "acme", Group: work.GroupWork, Kind: work.KindUnit}
		if _, ok := core.EnqueueWatchEvent(src, watchcache.Event{Type: watchcache.EventBookmark, Rev: 1}); ok {
			t.Fatal("bookmark event should not enqueue a key")
		}
		unitKey, _ := (keyspace.Key{
			Family: keyspace.FamilyObject,
			Tenant: "acme",
			Object: keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "dirty-while-busy"},
		}).Rel()
		if k, ok := core.EnqueueWatchEvent(src, watchcache.Event{Type: watchcache.EventPut, Rev: 2, Key: unitKey}); !ok || k != "dirty-while-busy" {
			t.Fatalf("EnqueueWatchEvent = (%q, %v), want (dirty-while-busy, true)", k, ok)
		}
		r1 := core.Step(context.Background())
		if !r1.Handled || r1.Key != "dirty-while-busy" || r1.Requeue {
			t.Fatalf("step 1 = %+v", r1)
		}
		// Done re-enqueued dirty-while-busy.
		r2 := core.Step(context.Background())
		if !r2.Handled || r2.Key != "dirty-while-busy" {
			t.Fatalf("dirty-while-busy was not re-enqueued by Done: %+v", r2)
		}

		// Exponential backoff bounds and cap + reset on success + per-instance isolation.
		wantBounds := [][2]time.Duration{
			{5 * time.Millisecond, 10 * time.Millisecond},
			{10 * time.Millisecond, 20 * time.Millisecond},
			{20 * time.Millisecond, 40 * time.Millisecond},
			{20 * time.Millisecond, 40 * time.Millisecond},
		}
		for i, wb := range wantBounds {
			core.Enqueue("budget")
			res := core.Step(context.Background())
			if !res.Requeue || res.Delay < wb[0] || res.Delay > wb[1] {
				t.Fatalf("attempt %d: requeue=%v delay=%v, want true in [%v, %v]", i, res.Requeue, res.Delay, wb[0], wb[1])
			}
		}
		if got := core.Attempts("budget"); got != 4 {
			t.Fatalf("Attempts(budget) = %d, want 4", got)
		}

		// EnqueueListItems (resync) must NOT modify per-key backoff counts!
		budgetRel, _ := (keyspace.Key{
			Family: keyspace.FamilyObject,
			Tenant: "acme",
			Object: keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "budget"},
		}).Rel()
		if n := core.EnqueueListItems(src, []store.KV{{Key: budgetRel}}, 5); n != 1 {
			t.Fatalf("EnqueueListItems = %d, want 1", n)
		}
		if got := core.Attempts("budget"); got != 4 {
			t.Fatalf("EnqueueListItems modified Attempts(budget) to %d, want 4", got)
		}
		// Drain the resynced key.
		_ = core.Step(context.Background())

		// Success resets attempts.
		if req, delay := core.DecideRequeue("budget", nil); req || delay != 0 || core.Attempts("budget") != 0 {
			t.Fatalf("success did not reset Attempts(budget): req=%v delay=%v attempts=%d", req, delay, core.Attempts("budget"))
		}

		// K502, wire 503 no-code, and joined(fail-closed, readfail) all requeue; pure fail-closed does not.
		for _, k := range []string{"k502", "readfail", "joined"} {
			core.Enqueue(k)
			res := core.Step(context.Background())
			if !res.Requeue || res.Delay <= 0 {
				t.Errorf("key %q: expected requeue with positive delay, got %+v", k, res)
			}
		}
		core.Enqueue("failclosed")
		if res := core.Step(context.Background()); res.Requeue || res.Delay != 0 {
			t.Fatalf("failclosed requeued: %+v", res)
		}
	})

	t.Run("ControllerRunRequeueBackoffCancelZeroLeaksAndResync", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tc := newTestCluster(t, "acme", 607)
			wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
			})

			var (
				mu             sync.Mutex
				callTimes      = map[string][]time.Duration{}
				failClosedFix  atomic.Bool
				budgetFixed    atomic.Bool
				readFailFixed  atomic.Bool
				k502Fixed      atomic.Bool
				startTime      = tc.clock.Now()
				resyncAttempts atomic.Int64
			)
			recordCall := func(key string) int {
				mu.Lock()
				defer mu.Unlock()
				callTimes[key] = append(callTimes[key], tc.clock.Now().Sub(startTime))
				return len(callTimes[key])
			}

			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client:          wlClient,
				Clock:           tc.clock,
				Rand:            sim.NewDetRand(607),
				RequeueDelay:    20 * time.Millisecond,
				RequeueMaxDelay: 80 * time.Millisecond,
				ResyncInterval:  500 * time.Millisecond,
				ResyncKeys: func(context.Context) ([]string, error) {
					resyncAttempts.Add(1)
					return []string{"fail-closed-key", "still-failing"}, nil
				},
				Reconcile: func(_ context.Context, key string) error {
					n := recordCall(key)
					switch key {
					case "budget-key":
						if n <= 3 && !budgetFixed.Load() {
							return controller.ErrConflictBudgetExhausted
						}
						return nil
					case "k502-key":
						if !k502Fixed.Load() && n == 1 {
							return &ownership.Error{Code: ownership.CodeIndeterminateOutcome}
						}
						return nil
					case "readfail-key":
						if !readFailFixed.Load() && n == 1 {
							return &wire.Error{Kind: wire.KindUnavailable, Status: 503, Message: "store down"}
						}
						return nil
					case "fail-closed-key":
						if !failClosedFix.Load() {
							return &ownership.Error{Code: ownership.CodeOwnershipConflict}
						}
						return nil
					case "still-failing":
						return controller.ErrConflictBudgetExhausted
					}
					return nil
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			runCtx, cancel := context.WithCancel(context.Background())
			runDone := make(chan error, 1)
			go func() {
				runDone <- ctrl.Run(runCtx)
			}()
			synctest.Wait()

			ctrl.Enqueue("budget-key")
			ctrl.Enqueue("k502-key")
			ctrl.Enqueue("readfail-key")
			ctrl.Enqueue("fail-closed-key")
			ctrl.Enqueue("still-failing")
			synctest.Wait()

			// Advance 250ms in 5ms steps: budget-key, k502-key, readfail-key converge via requeue;
			// fail-closed-key MUST NOT requeue before resync (500ms/2 = 250ms).
			for range 45 {
				tc.clock.Advance(5 * time.Millisecond)
				synctest.Wait()
			}

			mu.Lock()
			bTimes := slices.Clone(callTimes["budget-key"])
			kTimes := slices.Clone(callTimes["k502-key"])
			rTimes := slices.Clone(callTimes["readfail-key"])
			fcCountBeforeResync := len(callTimes["fail-closed-key"])
			mu.Unlock()

			if len(bTimes) != 4 {
				t.Fatalf("budget-key calls = %v (len %d), want 4 (3 failures + 1 success)", bTimes, len(bTimes))
			}
			// Verify exponential backoff growth: gap 1 in [10ms,20ms], gap 2 in [20ms,40ms], gap 3 in [40ms,80ms].
			g1 := bTimes[1] - bTimes[0]
			g2 := bTimes[2] - bTimes[1]
			g3 := bTimes[3] - bTimes[2]
			if g1 < 10*time.Millisecond || g1 > 25*time.Millisecond ||
				g2 < 20*time.Millisecond || g2 > 45*time.Millisecond ||
				g3 < 40*time.Millisecond || g3 > 85*time.Millisecond {
				t.Fatalf("budget-key backoff gaps = (%v, %v, %v), want growing exponential backoff", g1, g2, g3)
			}
			// After success, budget-key attempt count must reset to 0.
			if got := ctrl.Core().Attempts("budget-key"); got != 0 {
				t.Fatalf("Attempts(budget-key) after success = %d, want 0", got)
			}
			if len(kTimes) != 2 {
				t.Fatalf("k502-key calls = %v, want 2", kTimes)
			}
			if len(rTimes) != 2 {
				t.Fatalf("readfail-key calls = %v, want 2", rTimes)
			}
			if fcCountBeforeResync != 1 {
				t.Fatalf("fail-closed-key requeued before resync: calls=%d, want 1", fcCountBeforeResync)
			}

			// Repair fail-closed-key externally and advance past ResyncInterval (500ms).
			// Also verify resync enqueues still-failing without resetting its backoff attempt count.
			failClosedFix.Store(true)
			attemptsBeforeResync := ctrl.Core().Attempts("still-failing")
			if attemptsBeforeResync < 2 {
				t.Fatalf("still-failing attempts before resync = %d, want >= 2", attemptsBeforeResync)
			}
			for range 60 {
				tc.clock.Advance(10 * time.Millisecond)
				synctest.Wait()
				if resyncAttempts.Load() >= 1 {
					break
				}
			}
			if resyncAttempts.Load() < 1 {
				t.Fatal("periodic resync did not fire within ResyncInterval")
			}
			if after := ctrl.Core().Attempts("still-failing"); after < attemptsBeforeResync {
				t.Fatalf("resync decreased backoff attempts of still-failing: %d -> %d", attemptsBeforeResync, after)
			}
			mu.Lock()
			fcCountAfterResync := len(callTimes["fail-closed-key"])
			mu.Unlock()
			if fcCountAfterResync < 2 {
				t.Fatalf("periodic resync did not heal repaired fail-closed-key: calls=%d", fcCountAfterResync)
			}

			// Cancel ctx while still-failing has an active requeue timer waiting on clock.After.
			// Controller.Run must exit cleanly with zero leaked goroutines (enforced by synctest.Test).
			cancel()
			synctest.Wait()
			if err := <-runDone; !errors.Is(err, context.Canceled) {
				t.Fatalf("Run return = %v, want context.Canceled", err)
			}
		})
	})
}

type failGetTenantStore struct {
	tenant.Store
	failKey string
	getErr  error
}

func (s *failGetTenantStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	if s.failKey != "" && key == s.failKey && s.getErr != nil {
		return store.KV{}, 0, s.getErr
	}
	return s.Store.Get(ctx, key, atRev)
}

type compactBeforeOwnGetStore struct {
	tenant.Store
	root    store.Store
	ownKey  string
	fired   atomic.Bool
	compErr error
}

func (s *compactBeforeOwnGetStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	if key == s.ownKey && atRev > 0 && s.fired.CompareAndSwap(false, true) {
		_, rev, err := s.root.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/sys/compaction-race-bump", Value: []byte("1")}})
		if err != nil {
			s.compErr = err
		} else if err := s.root.Compact(ctx, rev); err != nil {
			s.compErr = err
		}
	}
	return s.Store.Get(ctx, key, atRev)
}

type compactBeforeNodesPage2Store struct {
	store.Store
	armed   atomic.Bool
	fired   atomic.Int32
	compErr error
}

func (s *compactBeforeNodesPage2Store) Range(ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error) {
	if prefix == keyspace.NodesPrefix && atRev > 0 && cont != "" && s.armed.CompareAndSwap(true, false) {
		s.fired.Add(1)
		_, rev, err := s.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/sys/nodes-compaction-race-bump", Value: []byte("1")}})
		if err != nil {
			s.compErr = err
		} else if err := s.Compact(ctx, rev); err != nil {
			s.compErr = err
		}
	}
	return s.Store.Range(ctx, prefix, atRev, limit, cont)
}

type k502ThenReReadFailBackend struct {
	controller.Backend
	failReRead bool
}

func (b *k502ThenReReadFailBackend) Get(ctx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
	if b.failReRead {
		return lkal.Record{}, false, errors.New("transport reset during post-K502 re-read")
	}
	return b.Backend.Get(ctx, tn, obj)
}

func (b *k502ThenReReadFailBackend) Apply(ctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	res, err := b.Backend.Apply(ctx, tn, p, decl, opts)
	if err != nil {
		return res, err
	}
	b.failReRead = true
	return resource.ApplyResult{}, &ownership.Error{
		Code:   ownership.CodeIndeterminateOutcome,
		Detail: "committed Txn, lost response",
	}
}

func TestADR0051D3ReadFailureExclusionsAndJoinBranching(t *testing.T) {
	ctx := context.Background()

	t.Run("PostK502ReReadFailureIsNotReadFailureButStillRequeues", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 701)
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		wlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: singleContainerTemplate("app:v1")})
		wlDoc, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpec))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		kb := &k502ThenReReadFailBackend{Backend: tc.backend}
		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: kb, Clock: tc.clock, Rand: tc.rand,
		})
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
		uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner: lkal.Ref{work.QualifiedWorkload, "web"}, OwnerUID: controller.EnvelopeUID(wlDoc), Containers: singleContainer("app:v1"),
		})
		_, err = wlClient.CheckThenApply(ctx, "acme", uObj, nil, func(*lkal.Record) (lkal.Record, bool, error) {
			return uSpec, true, nil
		})
		if err == nil {
			t.Fatal("expected post-K502 re-read error, got nil")
		}
		if controller.IsReadFailure(err) {
			t.Fatalf("IsReadFailure(post-K502 re-read err %v) = true, want false", err)
		}
		if !controller.ShouldRequeueError(err) {
			t.Fatalf("ShouldRequeueError(post-K502 re-read err %v) = false, want true via K502", err)
		}
		if !errors.Is(err, ownership.ErrIndeterminateOutcome) {
			t.Fatalf("post-K502 re-read err lost K502 lineage: %v", err)
		}
	})

	t.Run("ObjectsWrappedHigherPrioritySentinelsNotReadFailureNorRequeueable", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 702)
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		wlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: singleContainerTemplate("app:v1")})
		wlDoc, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpec))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner: lkal.Ref{work.QualifiedWorkload, "web"}, OwnerUID: controller.EnvelopeUID(wlDoc), Containers: singleContainer("app:v1"),
		})
		for i := range 3 {
			tmp := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: fmt.Sprintf("tmp-%d", i)}
			doc, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(tmp, 0, uSpec), resource.ApplyOptions{})
			if err != nil {
				t.Fatalf("apply tmp: %v", err)
			}
			if err := tc.objects.Delete(ctx, tmp, controller.EnvelopeRevision(doc.Object)); err != nil {
				t.Fatalf("delete tmp: %v", err)
			}
		}
		curRev, err := tc.root.CurrentRev(ctx)
		if err != nil {
			t.Fatalf("CurrentRev: %v", err)
		}
		if err := tc.root.Compact(ctx, curRev); err != nil {
			t.Fatalf("Compact: %v", err)
		}
		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
		})
		for _, lc := range []struct {
			name    string
			opts    resource.ListOptions
			wantErr error
		}{
			{"compacted AtRev=1", resource.ListOptions{AtRev: 1}, store.ErrCompacted},
			{"future AtRev=curRev+100", resource.ListOptions{AtRev: curRev + 100}, store.ErrFutureRev},
			{"invalid AtRev=-1", resource.ListOptions{AtRev: -1}, store.ErrInvalidArgument},
			{"invalid Limit=-1", resource.ListOptions{Limit: -1}, store.ErrInvalidArgument},
			{"invalid Continue outside prefix", resource.ListOptions{Continue: "o/other/x/y"}, store.ErrInvalidArgument},
		} {
			_, listErr := wlClient.List(ctx, "acme", work.GroupWork, work.KindUnit, lc.opts)
			if !errors.Is(listErr, lc.wantErr) {
				t.Fatalf("List(%s): expected %v, got %v", lc.name, lc.wantErr, listErr)
			}
			if errors.Is(listErr, resource.ErrReadFailed) || controller.IsReadFailure(listErr) || controller.ShouldRequeueError(listErr) {
				t.Fatalf("List(%s) misclassified: ErrReadFailed=%v IsReadFailure=%v ShouldRequeueError=%v err=%v",
					lc.name, errors.Is(listErr, resource.ErrReadFailed), controller.IsReadFailure(listErr), controller.ShouldRequeueError(listErr), listErr)
			}
		}

		// Backend store.ErrInvalidArgument on shell read paths (Get, List, ListNodes) also stays unwrapped and fail-closed.
		invRB := &readFaultBackend{
			Backend:      tc.backend,
			getErr:       store.ErrInvalidArgument,
			listErr:      store.ErrInvalidArgument,
			listNodesErr: store.ErrInvalidArgument,
		}
		invWlCli, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: invRB, Clock: tc.clock, Rand: tc.rand,
		})
		invPlCli, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: invRB, Clock: tc.clock, Rand: tc.rand,
		})
		for _, bc := range []struct {
			name string
			err  error
		}{
			{"Get(ErrInvalidArgument)", func() error { _, _, e := invWlCli.Get(ctx, "acme", wlObj); return e }()},
			{"List(AtRev=0, ErrInvalidArgument)", func() error {
				_, e := invWlCli.List(ctx, "acme", work.GroupWork, work.KindUnit, resource.ListOptions{})
				return e
			}()},
			{"ListNodes(ErrInvalidArgument)", func() error { _, _, e := invPlCli.ListNodes(ctx); return e }()},
		} {
			if !errors.Is(bc.err, store.ErrInvalidArgument) || errors.Is(bc.err, resource.ErrReadFailed) || controller.IsReadFailure(bc.err) || controller.ShouldRequeueError(bc.err) {
				t.Fatalf("%s misclassified: err=%v IsReadFailure=%v ShouldRequeue=%v",
					bc.name, bc.err, controller.IsReadFailure(bc.err), controller.ShouldRequeueError(bc.err))
			}
		}

		// Direct Objects pre-Txn read errors wrapping higher-priority fail-closed sentinels.
		fgStore := &failGetTenantStore{Store: tc.view, failKey: "o/work.nayutar/unit/web-0"}
		fgObjs := resource.NewObjects(fgStore, resource.Config{
			Now:           tc.clock.Now,
			Rand:          sim.RandReader(tc.rand),
			Tenant:        "acme",
			Schemas:       work.Schemas(),
			Authorizer:    allowAllRefs{},
			ScopeResolver: testScopeResolver,
		})
		fgBackend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
			"acme": {Objects: fgObjs, Store: fgStore},
		}, tc.nodes, tc.health)
		fgClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fgBackend, Clock: tc.clock, Rand: tc.rand,
		})
		for _, sentinel := range []struct {
			name string
			err  error
		}{
			{"tenant.ErrTerminating", tenant.ErrTerminating},
			{"tenant.ErrFenced", tenant.ErrFenced},
			{"watchcache.ErrTooOld", watchcache.ErrTooOld},
			{"wire.ErrGone", wire.ErrGone},
			{"tenant.ErrNotRegistered", tenant.ErrNotRegistered},
			{"tenant.ErrInvalidName", tenant.ErrInvalidName},
			{"tenant.ErrCorruptRecord", tenant.ErrCorruptRecord},
			{"resource.ErrCorrupt", resource.ErrCorrupt},
			{"keyspace.ErrInvalid", keyspace.ErrInvalid},
			{"resource.ErrNotFound", resource.ErrNotFound},
			{"controller.ErrOutOfScope", controller.ErrOutOfScope},
		} {
			// Pure single-chain classification check.
			wrapped := fmt.Errorf("%w: get: %w", resource.ErrReadFailed, sentinel.err)
			if controller.IsReadFailure(wrapped) || controller.ShouldRequeueError(wrapped) {
				t.Errorf("single chain %s: IsReadFailure=%v ShouldRequeueError=%v, want false/false",
					sentinel.name, controller.IsReadFailure(wrapped), controller.ShouldRequeueError(wrapped))
			}

			// End-to-end RunnerCore non-requeue check for domain sentinels returned through Objects.Apply.
			if sentinel.err == resource.ErrNotFound || sentinel.err == controller.ErrOutOfScope || sentinel.err == resource.ErrCorrupt || sentinel.err == keyspace.ErrInvalid {
				continue
			}
			fgStore.getErr = sentinel.err
			core, _ := controller.NewRunnerCore(controller.RunnerCoreConfig{
				Rand: sim.NewDetRand(702),
				Reconcile: func(rctx context.Context, key string) error {
					return controller.ExecuteWorkloadReconcile(rctx, fgClient, "acme", key)
				},
			})
			core.Enqueue("web")
			step := core.Step(ctx)
			if step.Err == nil {
				t.Errorf("%s: expected error from ExecuteWorkloadReconcile, got nil", sentinel.name)
				continue
			}
			if controller.IsReadFailure(step.Err) || controller.ShouldRequeueError(step.Err) || step.Requeue {
				t.Errorf("%s via Objects+RunnerCore: IsReadFailure=%v ShouldRequeue=%v step.Requeue=%v err=%v, want all false",
					sentinel.name, controller.IsReadFailure(step.Err), controller.ShouldRequeueError(step.Err), step.Requeue, step.Err)
			}
		}

		// Pre-Txn store read errors wrapped in ErrReadFailed (internal snapshot compaction,
		// pre-Txn ErrTooLarge, etc.) MUST requeue as read failures, while unwrapped store
		// sentinels (from Txn exclusions or explicit caller AtRev) remain fail-closed.
		for _, sentinel := range []struct {
			name string
			err  error
		}{
			{"store.ErrCompacted", store.ErrCompacted},
			{"store.ErrFutureRev", store.ErrFutureRev},
			{"store.ErrTooLarge", store.ErrTooLarge},
			{"store.ErrInvalidArgument", store.ErrInvalidArgument},
		} {
			if controller.IsReadFailure(sentinel.err) || controller.ShouldRequeueError(sentinel.err) {
				t.Errorf("unwrapped %s: IsReadFailure=%v ShouldRequeueError=%v, want false/false",
					sentinel.name, controller.IsReadFailure(sentinel.err), controller.ShouldRequeueError(sentinel.err))
			}
			wrapped := fmt.Errorf("%w: get: %w", resource.ErrReadFailed, sentinel.err)
			if !controller.IsReadFailure(wrapped) || !controller.ShouldRequeueError(wrapped) {
				t.Errorf("ErrReadFailed wrapping %s: IsReadFailure=%v ShouldRequeueError=%v, want true/true",
					sentinel.name, controller.IsReadFailure(wrapped), controller.ShouldRequeueError(wrapped))
			}
			if disp := controller.ClassifyWriteError(wrapped); disp != controller.DispositionFailClosed {
				t.Errorf("ClassifyWriteError(ErrReadFailed wrapping %s) = %v, want DispositionFailClosed", sentinel.name, disp)
			}

			fgStore.getErr = sentinel.err
			core, _ := controller.NewRunnerCore(controller.RunnerCoreConfig{
				Rand: sim.NewDetRand(702),
				Reconcile: func(rctx context.Context, key string) error {
					return controller.ExecuteWorkloadReconcile(rctx, fgClient, "acme", key)
				},
			})
			core.Enqueue("web")
			step := core.Step(ctx)
			if step.Err == nil {
				t.Errorf("%s: expected error from ExecuteWorkloadReconcile, got nil", sentinel.name)
				continue
			}
			if !controller.IsReadFailure(step.Err) || !controller.ShouldRequeueError(step.Err) || !step.Requeue {
				t.Errorf("%s pre-Txn read via Objects+RunnerCore: IsReadFailure=%v ShouldRequeue=%v step.Requeue=%v err=%v, want all true",
					sentinel.name, controller.IsReadFailure(step.Err), controller.ShouldRequeueError(step.Err), step.Requeue, step.Err)
			}
		}
	})

	t.Run("CompactionRaceBetweenObjectAndOwnershipReadRequeues", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 703)
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		wlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: singleContainerTemplate("app:v2")})
		wlDoc, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpec))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		unitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
		oldUnitSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner: lkal.Ref{work.QualifiedWorkload, "web"}, OwnerUID: controller.EnvelopeUID(wlDoc), Containers: singleContainer("app:v1"),
		})
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(unitObj, 0, oldUnitSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed unit: %v", err)
		}

		raceStore := &compactBeforeOwnGetStore{
			Store:  tc.view,
			root:   tc.root,
			ownKey: "own/work.nayutar/unit/web-0",
		}
		raceObjs := resource.NewObjects(raceStore, resource.Config{
			Now:           tc.clock.Now,
			Rand:          sim.RandReader(tc.rand),
			Tenant:        "acme",
			Schemas:       work.Schemas(),
			Authorizer:    allowAllRefs{},
			ScopeResolver: testScopeResolver,
		})
		raceBackend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
			"acme": {Objects: raceObjs, Store: raceStore},
		}, tc.nodes, tc.health)
		raceClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: raceBackend, Clock: tc.clock, Rand: tc.rand,
		})

		core, _ := controller.NewRunnerCore(controller.RunnerCoreConfig{
			Rand: sim.NewDetRand(703),
			Reconcile: func(rctx context.Context, key string) error {
				return controller.ExecuteWorkloadReconcile(rctx, raceClient, "acme", key)
			},
		})
		core.Enqueue("web")
		step := core.Step(ctx)
		if raceStore.compErr != nil {
			t.Fatalf("compaction hook failed: %v", raceStore.compErr)
		}
		if !raceStore.fired.Load() {
			t.Fatal("compaction hook did not trigger on own/ read")
		}
		if step.Err == nil {
			t.Fatal("expected ErrReadFailed wrapping ErrCompacted, got nil")
		}
		if !errors.Is(step.Err, resource.ErrReadFailed) || !errors.Is(step.Err, store.ErrCompacted) {
			t.Fatalf("step.Err = %v, want ErrReadFailed wrapping store.ErrCompacted", step.Err)
		}
		if disp := controller.ClassifyWriteError(step.Err); disp != controller.DispositionFailClosed {
			t.Fatalf("ClassifyWriteError = %v, want DispositionFailClosed (no in-place RoC retry)", disp)
		}
		if !controller.IsReadFailure(step.Err) || !controller.ShouldRequeueError(step.Err) || !step.Requeue {
			t.Fatalf("compaction race during Apply: IsReadFailure=%v ShouldRequeue=%v step.Requeue=%v err=%v, want all true",
				controller.IsReadFailure(step.Err), controller.ShouldRequeueError(step.Err), step.Requeue, step.Err)
		}

		// Subsequent requeued reconcile succeeds once the transient race passes.
		core.Enqueue("web")
		step2 := core.Step(ctx)
		if step2.Err != nil || step2.Requeue {
			t.Fatalf("retry after compaction race: err=%v requeue=%v, want nil/false", step2.Err, step2.Requeue)
		}
	})

	t.Run("ListNodesPage2CompactionRaceRequeuesOnInitialAndRoCReEval", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 704)
		for i := range 65 {
			tc.addReadyNode(t, fmt.Sprintf("node-%02d", i))
		}
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		wlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: singleContainerTemplate("app:v1")})
		wlDoc, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpec))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		wlUID := controller.EnvelopeUID(wlDoc)
		unitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
		uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner: lkal.Ref{work.QualifiedWorkload, "web"}, OwnerUID: wlUID, Containers: singleContainer("app:v1"),
		})
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(unitObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed unit: %v", err)
		}

		hookRoot := &compactBeforeNodesPage2Store{Store: tc.root}
		raceNodes := liveness.NewRegistryWithClock(hookRoot, tc.clock)
		raceBackend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
			"acme": {Objects: tc.objects, Store: tc.view},
		}, raceNodes, tc.health)
		plClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: raceBackend, Clock: tc.clock, Rand: tc.rand,
		})

		// (a) Initial ListNodes page-2 compaction race must wrap ErrReadFailed and requeue without fail-closed status write.
		hookRoot.armed.Store(true)
		core, _ := controller.NewRunnerCore(controller.RunnerCoreConfig{
			Rand: sim.NewDetRand(704),
			Reconcile: func(rctx context.Context, key string) error {
				return controller.ExecutePlacementReconcile(rctx, plClient, "acme", key)
			},
		})
		core.Enqueue("web-0")
		step := core.Step(ctx)
		if hookRoot.compErr != nil {
			t.Fatalf("compaction hook err: %v", hookRoot.compErr)
		}
		if hookRoot.fired.Load() != 1 {
			t.Fatalf("initial ListNodes compaction hook fired %d times, want 1", hookRoot.fired.Load())
		}
		if !errors.Is(step.Err, resource.ErrReadFailed) || !errors.Is(step.Err, store.ErrCompacted) {
			t.Fatalf("initial ListNodes compaction race err = %v, want ErrReadFailed wrapping ErrCompacted", step.Err)
		}
		if !controller.IsReadFailure(step.Err) || !controller.ShouldRequeueError(step.Err) || !step.Requeue {
			t.Fatalf("initial ListNodes compaction race: IsReadFailure=%v ShouldRequeue=%v step.Requeue=%v err=%v, want all true",
				controller.IsReadFailure(step.Err), controller.ShouldRequeueError(step.Err), step.Requeue, step.Err)
		}

		// (b) RoC re-evaluation (attempt >= 1) ListNodes page-2 compaction race must requeue and NOT write ReconcileFailed status.
		hookBackend := &placementHookBackend{
			Backend: raceBackend,
			onFirstApply: func(hctx context.Context) {
				// Bump unit ModRev via pWorkload to force a CAS conflict on attempt 0, then arm page-2 compaction for attempt 1's ListNodes.
				bumpedSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
					Owner: lkal.Ref{work.QualifiedWorkload, "web"}, OwnerUID: wlUID, Containers: singleContainer("app:v2"),
				})
				if _, err := tc.objects.Apply(hctx, pWorkload, controller.BuildSpecEnvelope(unitObj, 0, bumpedSpec), resource.ApplyOptions{}); err != nil {
					t.Errorf("concurrent workload apply: %v", err)
				}
				hookRoot.armed.Store(true)
			},
		}
		plRoCClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: hookBackend, Clock: &instantTestClock{now: tc.clock.Now()}, Rand: tc.rand,
		})
		coreRoC, _ := controller.NewRunnerCore(controller.RunnerCoreConfig{
			Rand: sim.NewDetRand(704),
			Reconcile: func(rctx context.Context, key string) error {
				return controller.ExecutePlacementReconcile(rctx, plRoCClient, "acme", key)
			},
		})
		coreRoC.Enqueue("web-0")
		stepRoC := coreRoC.Step(ctx)
		if hookRoot.compErr != nil {
			t.Fatalf("RoC compaction hook err: %v", hookRoot.compErr)
		}
		if hookRoot.fired.Load() != 2 {
			t.Fatalf("RoC re-eval ListNodes compaction hook fired total %d times, want 2", hookRoot.fired.Load())
		}
		if !errors.Is(stepRoC.Err, resource.ErrReadFailed) || !errors.Is(stepRoC.Err, store.ErrCompacted) {
			t.Fatalf("RoC re-eval ListNodes compaction race err = %v, want ErrReadFailed wrapping ErrCompacted", stepRoC.Err)
		}
		if !controller.IsReadFailure(stepRoC.Err) || !controller.ShouldRequeueError(stepRoC.Err) || !stepRoC.Requeue {
			t.Fatalf("RoC re-eval ListNodes compaction race: IsReadFailure=%v ShouldRequeue=%v step.Requeue=%v err=%v, want all true",
				controller.IsReadFailure(stepRoC.Err), controller.ShouldRequeueError(stepRoC.Err), stepRoC.Requeue, stepRoC.Err)
		}
		storedDoc, err := tc.objects.Get(ctx, unitObj)
		if err != nil {
			t.Fatalf("get unit after RoC ListNodes compaction race: %v", err)
		}
		storedItem, err := controller.DecodeUnitItem(storedDoc)
		if err != nil {
			t.Fatalf("decode unit: %v", err)
		}
		if cond, ok := storedItem.Status.Conditions[work.ConditionScheduled]; ok && cond.Reason == "ReconcileFailed" {
			t.Fatalf("RoC ListNodes compaction race wrote fail-closed Scheduled condition: %+v", storedItem.Status.Conditions)
		}
		if hookBackend.patchStatusCall != 0 {
			t.Fatalf("expected 0 PatchStatus calls on RoC ListNodes read failure, got %d", hookBackend.patchStatusCall)
		}

		// Subsequent requeued reconcile succeeds once the transient race clears.
		coreRoC.Enqueue("web-0")
		stepRecover := coreRoC.Step(ctx)
		if stepRecover.Err != nil || stepRecover.Requeue {
			t.Fatalf("retry after ListNodes compaction race: err=%v requeue=%v, want nil/false", stepRecover.Err, stepRecover.Requeue)
		}
	})

	t.Run("GetReferencedHasBackRefTooLargeWrapsErrReadFailed", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 705)
		secObj := keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "db"}
		secSpec := lkal.Record{Fields: []lkal.Field{
			{Key: "data", Value: lkal.Record{Fields: []lkal.Field{{Key: "k", Value: lkal.String("v")}}}},
		}}
		if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(secObj, 0, secSpec)); err != nil {
			t.Fatalf("create secret: %v", err)
		}
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", map[string]lkal.Ref{"db": {work.KindSecret, "db"}})); err != nil {
			t.Fatalf("create workload: %v", err)
		}
		brRel, err := (keyspace.Key{
			Family: keyspace.FamilyBackRef,
			Tenant: "acme",
			Object: secObj,
			Source: wlObj,
		}).Rel()
		if err != nil {
			t.Fatalf("backref rel key: %v", err)
		}
		tooLargeErr := fmt.Errorf("%w: grpc: received message larger than max", store.ErrTooLarge)
		brStore := &failGetTenantStore{Store: tc.view, failKey: brRel, getErr: tooLargeErr}
		brBackend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
			"acme": {Objects: tc.objects, Store: brStore},
		}, tc.nodes, tc.health)
		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: brBackend, Clock: tc.clock, Rand: tc.rand,
		})
		_, _, err = wlClient.GetReferenced(ctx, "acme", secObj, wlObj)
		if !errors.Is(err, resource.ErrReadFailed) || !errors.Is(err, store.ErrTooLarge) {
			t.Fatalf("GetReferenced(HasBackRef ErrTooLarge) = %v, want ErrReadFailed wrapping store.ErrTooLarge", err)
		}
		if !controller.IsReadFailure(err) || !controller.ShouldRequeueError(err) {
			t.Fatalf("GetReferenced(HasBackRef ErrTooLarge): IsReadFailure=%v ShouldRequeue=%v, want true/true",
				controller.IsReadFailure(err), controller.ShouldRequeueError(err))
		}
	})

	t.Run("JoinedErrorsEvaluateEachBranchIndependently", func(t *testing.T) {
		realReadErr := fmt.Errorf("%w: io timeout", resource.ErrReadFailed)
		wire503Err := &wire.Error{Kind: wire.KindUnavailable, Status: http.StatusServiceUnavailable, Message: "unavailable"}
		compactedReadErr := fmt.Errorf("%w: get: %w", resource.ErrReadFailed, store.ErrCompacted)
		domainReadErr := fmt.Errorf("%w: get: %w", resource.ErrReadFailed, tenant.ErrNotRegistered)
		k502PostReRead := fmt.Errorf("%w: %w", &ownership.Error{Code: ownership.CodeIndeterminateOutcome}, realReadErr)
		k201Err := &ownership.Error{Code: ownership.CodeOwnershipConflict}

		for _, tc := range []struct {
			name        string
			err         error
			wantRead    bool
			wantRequeue bool
		}{
			{"join(ErrTerminating, realReadErr)", errors.Join(tenant.ErrTerminating, realReadErr), true, true},
			{"wrapped join(ErrTerminating, realReadErr)", fmt.Errorf("reconcile: %w", errors.Join(tenant.ErrTerminating, realReadErr)), true, true},
			{"join(ErrTooLarge, wire503NoCode)", errors.Join(store.ErrTooLarge, wire503Err), true, true},
			{"join(ErrTerminating, compactedReadErr)", errors.Join(tenant.ErrTerminating, compactedReadErr), true, true},
			{"join(ErrTerminating, rawErrCompacted)", errors.Join(tenant.ErrTerminating, store.ErrCompacted), false, false},
			{"join(ErrTerminating, domainReadErr)", errors.Join(tenant.ErrTerminating, domainReadErr), false, false},
			{"join(k201, k502PostReRead)", errors.Join(k201Err, k502PostReRead), false, true},
			{"join(domainReadErr, realReadErr)", errors.Join(domainReadErr, realReadErr), true, true},
		} {
			if got := controller.IsReadFailure(tc.err); got != tc.wantRead {
				t.Errorf("%s: IsReadFailure = %v, want %v", tc.name, got, tc.wantRead)
			}
			if got := controller.ShouldRequeueError(tc.err); got != tc.wantRequeue {
				t.Errorf("%s: ShouldRequeueError = %v, want %v", tc.name, got, tc.wantRequeue)
			}
		}
	})
}

type placementHookBackend struct {
	controller.Backend
	onFirstApply    func(ctx context.Context)
	onFirstPrune    func(ctx context.Context)
	patchStatusCall int
}

func (b *placementHookBackend) Apply(ctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	if b.onFirstApply != nil {
		fn := b.onFirstApply
		b.onFirstApply = nil
		fn(ctx)
	}
	return b.Backend.Apply(ctx, tn, p, decl, opts)
}

func (b *placementHookBackend) Prune(ctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	if b.onFirstPrune != nil {
		fn := b.onFirstPrune
		b.onFirstPrune = nil
		fn(ctx)
	}
	return b.Backend.Prune(ctx, tn, p, decl, opts)
}

func (b *placementHookBackend) PatchStatus(ctx context.Context, tn string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
	b.patchStatusCall++
	return b.Backend.PatchStatus(ctx, tn, obj, ops)
}

type instantTestClock struct{ now time.Time }

func (c *instantTestClock) Now() time.Time { return c.now }
func (c *instantTestClock) NewTimer(d time.Duration) sim.Timer {
	return instantTestTimer{ch: c.After(d)}
}
func (c *instantTestClock) After(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	ch <- c.now
	return ch
}

type instantTestTimer struct{ ch <-chan time.Time }

func (t instantTestTimer) C() <-chan time.Time      { return t.ch }
func (t instantTestTimer) Stop() bool               { return true }
func (t instantTestTimer) Reset(time.Duration) bool { return false }

func makeNodeEvictable(t *testing.T, tc *testCluster, name string, totalNodes int) {
	t.Helper()
	ctx := context.Background()
	rec, err := tc.nodes.Get(ctx, name)
	if err != nil {
		rec = tc.addReadyNode(t, name)
	}
	if rec.State != detector.StateNotReady {
		if _, err := tc.nodes.SetNotReady(ctx, rec, 2000); err != nil {
			t.Fatalf("SetNotReady(%s): %v", name, err)
		}
		rec, err = tc.nodes.Get(ctx, name)
		if err != nil {
			t.Fatalf("Get(%s): %v", name, err)
		}
	}
	if !rec.Evictable {
		out, err := tc.nodes.GrantEviction(ctx, rec, 2100, totalNodes)
		if err != nil || out != liveness.Committed {
			t.Fatalf("GrantEviction(%s) = (%v, %v), want (Committed, nil)", name, out, err)
		}
		rec, err = tc.nodes.Get(ctx, name)
		if err != nil || !rec.Evictable {
			t.Fatalf("node %s not evictable after GrantEviction: rec=%+v err=%v", name, rec, err)
		}
	}
}

func TestADR0051D3PlacementReconcileReReadAbortAndConcurrentDelete(t *testing.T) {
	ctx := context.Background()
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}
	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}

	t.Run("ApplyReReadAbortDoesNotStampStalePlacedStatus", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 710)
		iclk := &instantTestClock{now: tc.clock.Now()}
		tc.addReadyNode(t, "node-a")

		wlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: singleContainerTemplate("v1")})
		wlDoc, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpec))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		wlUID := controller.EnvelopeUID(wlDoc)
		uSpec1, _ := work.EncodeUnitSpec(work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "w"}, OwnerUID: wlUID, Containers: singleContainer("v1")})
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec1), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed unit: %v", err)
		}

		var hookFired bool
		hb := &placementHookBackend{
			Backend: tc.backend,
			onFirstApply: func(cctx context.Context) {
				hookFired = true
				makeNodeEvictable(t, tc, "node-a", 3)
				uSpec2, _ := work.EncodeUnitSpec(work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "w"}, OwnerUID: wlUID, Containers: singleContainer("v2")})
				cur, _ := tc.objects.Get(cctx, uObj)
				_, _ = tc.objects.Apply(cctx, pWorkload, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(cur), uSpec2), resource.ApplyOptions{})
			},
		}
		plClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: hb, Clock: iclk, Rand: sim.NewDetRand(710),
		})
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("ExecutePlacementReconcile: %v", err)
		}
		if !hookFired {
			t.Fatal("onFirstApply hook did not fire")
		}
		stored, _ := tc.objects.Get(ctx, uObj)
		uGot, _ := controller.DecodeUnitItem(stored)
		sched := uGot.Status.Conditions[work.ConditionScheduled]
		if uGot.Spec.Placement != nil {
			t.Fatalf("expected unplaced unit, got placement=%+v", uGot.Spec.Placement)
		}
		if sched.State != "false" || sched.Reason != "Unschedulable" {
			t.Fatalf("unplaced unit status Scheduled = %+v, want {false Unschedulable}", sched)
		}
	})

	t.Run("PruneReReadAbortToHealthyNodeDoesNotStampUnschedulable", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 711)
		iclk := &instantTestClock{now: tc.clock.Now()}
		makeNodeEvictable(t, tc, "node-a", 3)

		wlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: singleContainerTemplate("v1")})
		wlDoc, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpec))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		wlUID := controller.EnvelopeUID(wlDoc)
		uSpec1, _ := work.EncodeUnitSpec(work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "w"}, OwnerUID: wlUID, Containers: singleContainer("v1")})
		created, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec1), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("seed unit: %v", err)
		}
		pRecA, _ := work.EncodePlacement(work.Placement{Node: "node-a", Epoch: 1})
		if _, err := tc.objects.Apply(ctx, pPlacement, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(created.Object), lkal.Record{
			Fields: []lkal.Field{{Key: "placement", Value: pRecA}},
		}), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed placement: %v", err)
		}

		var hookFired bool
		hb := &placementHookBackend{
			Backend: tc.backend,
			onFirstPrune: func(cctx context.Context) {
				hookFired = true
				// Before Prune commits, node-a recovers to Ready and workload bumps revision -> Prune aborts.
				rA, _ := tc.nodes.Get(cctx, "node-a")
				_, _ = tc.nodes.SetReady(cctx, rA, 3000)
				uSpec2, _ := work.EncodeUnitSpec(work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "w"}, OwnerUID: wlUID, Containers: singleContainer("v2")})
				cur, _ := tc.objects.Get(cctx, uObj)
				_, _ = tc.objects.Apply(cctx, pWorkload, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(cur), uSpec2), resource.ApplyOptions{})
			},
		}
		plClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: hb, Clock: iclk, Rand: sim.NewDetRand(711),
		})
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("ExecutePlacementReconcile: %v", err)
		}
		if !hookFired {
			t.Fatal("onFirstPrune hook did not fire")
		}
		stored, _ := tc.objects.Get(ctx, uObj)
		uGot, _ := controller.DecodeUnitItem(stored)
		sched := uGot.Status.Conditions[work.ConditionScheduled]
		if uGot.Spec.Placement == nil || uGot.Spec.Placement.Node != "node-a" {
			t.Fatalf("expected unit to remain on node-a, got %+v", uGot.Spec.Placement)
		}
		if sched.State != "true" || sched.Reason != "Placed" {
			t.Fatalf("placed unit status Scheduled = %+v, want {true Placed}", sched)
		}
	})

	t.Run("PruneAbortActionKindFlipToApplyLeavesStatusUntouched", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 712)
		iclk := &instantTestClock{now: tc.clock.Now()}
		makeNodeEvictable(t, tc, "node-a", 3)

		wlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: singleContainerTemplate("v1")})
		wlDoc, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpec))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		wlUID := controller.EnvelopeUID(wlDoc)
		uSpec1, _ := work.EncodeUnitSpec(work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "w"}, OwnerUID: wlUID, Containers: singleContainer("v1")})
		created, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec1), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("seed unit: %v", err)
		}
		pRecA, _ := work.EncodePlacement(work.Placement{Node: "node-a", Epoch: 1})
		if _, err := tc.objects.Apply(ctx, pPlacement, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(created.Object), lkal.Record{
			Fields: []lkal.Field{{Key: "placement", Value: pRecA}},
		}), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed placement: %v", err)
		}

		var hookFired bool
		hb := &placementHookBackend{
			Backend: tc.backend,
			onFirstPrune: func(cctx context.Context) {
				hookFired = true
				// Before Prune commits, node-b becomes Ready and workload bumps rev -> ReconcilePlacement flips to ActionApply(node-b).
				tc.addReadyNode(t, "node-b")
				uSpec2, _ := work.EncodeUnitSpec(work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "w"}, OwnerUID: wlUID, Containers: singleContainer("v2")})
				cur, _ := tc.objects.Get(cctx, uObj)
				_, _ = tc.objects.Apply(cctx, pWorkload, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(cur), uSpec2), resource.ApplyOptions{})
			},
		}
		plClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: hb, Clock: iclk, Rand: sim.NewDetRand(712),
		})
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("ExecutePlacementReconcile: %v", err)
		}
		if !hookFired {
			t.Fatal("onFirstPrune hook did not fire")
		}
		if hb.patchStatusCall != 0 {
			t.Fatalf("PatchStatus called %d times after Prune flipped to unexecuted Apply, want 0", hb.patchStatusCall)
		}
	})

	t.Run("ConcurrentDeleteDuringApplyOrPruneSkipsPatchStatusAndReturnsNil", func(t *testing.T) {
		for _, op := range []string{"Apply", "Prune"} {
			t.Run(op, func(t *testing.T) {
				tc := newTestCluster(t, "acme", 713)
				iclk := &instantTestClock{now: tc.clock.Now()}
				wlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: singleContainerTemplate("v1")})
				wlDoc, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpec))
				if err != nil {
					t.Fatalf("create workload: %v", err)
				}
				uSpec1, _ := work.EncodeUnitSpec(work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "w"}, OwnerUID: controller.EnvelopeUID(wlDoc), Containers: singleContainer("v1")})
				created, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec1), resource.ApplyOptions{})
				if err != nil {
					t.Fatalf("seed unit: %v", err)
				}

				var hookFired bool
				hb := &placementHookBackend{Backend: tc.backend}
				if op == "Apply" {
					tc.addReadyNode(t, "node-a")
					hb.onFirstApply = func(cctx context.Context) {
						hookFired = true
						_ = tc.objects.Delete(cctx, uObj, controller.EnvelopeRevision(created.Object))
					}
				} else {
					makeNodeEvictable(t, tc, "node-a", 3)
					pRecA, _ := work.EncodePlacement(work.Placement{Node: "node-a", Epoch: 1})
					placed, _ := tc.objects.Apply(ctx, pPlacement, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(created.Object), lkal.Record{
						Fields: []lkal.Field{{Key: "placement", Value: pRecA}},
					}), resource.ApplyOptions{})
					hb.onFirstPrune = func(cctx context.Context) {
						hookFired = true
						_ = tc.objects.Delete(cctx, uObj, controller.EnvelopeRevision(placed.Object))
					}
				}

				plClient, _ := controller.NewScopedClient(controller.ClientConfig{
					Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: hb, Clock: iclk, Rand: sim.NewDetRand(713),
				})
				if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
					t.Fatalf("%s concurrent delete returned %v, want nil", op, err)
				}
				if !hookFired {
					t.Fatalf("%s concurrent delete hook did not fire", op)
				}
				if hb.patchStatusCall != 0 {
					t.Fatalf("%s concurrent delete invoked PatchStatus %d times, want 0", op, hb.patchStatusCall)
				}
			})
		}
	})
}

type deleteFaultStatusCountBackend struct {
	controller.Backend
	mode        string // "k502" or "notfound"
	injected    bool
	statusCalls int
}

func (b *deleteFaultStatusCountBackend) Delete(ctx context.Context, tn string, obj keyspace.Object, rev int64) error {
	if !b.injected {
		b.injected = true
		switch b.mode {
		case "k502":
			err := b.Backend.Delete(ctx, tn, obj, rev)
			if err == nil {
				return &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "delete committed, response lost"}
			}
			return err
		case "notfound":
			_ = b.Backend.Delete(ctx, tn, obj, rev)
			return resource.ErrNotFound
		}
	}
	return b.Backend.Delete(ctx, tn, obj, rev)
}

func (b *deleteFaultStatusCountBackend) UpdateStatus(ctx context.Context, tn string, cand lkal.Record) (lkal.Record, error) {
	b.statusCalls++
	return b.Backend.UpdateStatus(ctx, tn, cand)
}

func TestADR0051D4WorkloadDeleteK502AndNotFoundUpdatesLiveUnitsIdempotently(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"k502", "notfound"} {
		t.Run(mode, func(t *testing.T) {
			tc := newTestCluster(t, "acme", 720)
			wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
			wlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: singleContainerTemplate("app:v2")})
			wlDoc, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpec))
			if err != nil {
				t.Fatalf("create workload: %v", err)
			}
			wlUID := controller.EnvelopeUID(wlDoc)

			// web-0 owned by rogue -> K201 fail-closed.
			u0 := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
			rogueSpec, _ := work.EncodeUnitSpec(work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "web"}, OwnerUID: wlUID, Containers: singleContainer("rogue:v1")})
			if _, err := tc.objects.Apply(ctx, pRogue, controller.BuildSpecEnvelope(u0, 0, rogueSpec), resource.ApplyOptions{}); err != nil {
				t.Fatalf("seed rogue web-0: %v", err)
			}

			// web-1 surplus unit -> ActionDelete(web-1).
			u1 := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-1"}
			u1Spec, _ := work.EncodeUnitSpec(work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "web"}, OwnerUID: wlUID, Containers: singleContainer("app:v1")})
			if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(u1, 0, u1Spec), resource.ApplyOptions{}); err != nil {
				t.Fatalf("seed surplus web-1: %v", err)
			}

			db := &deleteFaultStatusCountBackend{Backend: tc.backend, mode: mode}
			wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: db, Clock: tc.clock, Rand: tc.rand,
			})

			err1 := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web")
			if !errors.Is(err1, ownership.ErrOwnershipConflict) {
				t.Fatalf("pass 1 err = %v, want ErrOwnershipConflict", err1)
			}
			wlDoc1, _ := tc.objects.Get(ctx, wlObj)
			wl1, _ := controller.DecodeWorkloadItem(wlDoc1)
			if wl1.Status.CurrentUnits != 1 {
				t.Fatalf("pass 1 CurrentUnits = %d, want 1", wl1.Status.CurrentUnits)
			}
			if c := wl1.Status.Conditions[controller.ConditionUnitsReconciled]; c.State != "false" || c.Reason != "OwnershipConflict" {
				t.Fatalf("pass 1 UnitsReconciled = %+v, want {false OwnershipConflict}", c)
			}

			statusBeforePass2 := db.statusCalls
			err2 := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web")
			if !errors.Is(err2, ownership.ErrOwnershipConflict) {
				t.Fatalf("pass 2 err = %v, want ErrOwnershipConflict", err2)
			}
			if writes := db.statusCalls - statusBeforePass2; writes != 0 {
				t.Fatalf("pass 2 performed %d UpdateStatus writes on identical store state, want 0", writes)
			}
		})
	}
}

type placementC1Backend struct {
	controller.Backend
	onApply    func(call int, ctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error)
	onPrune    func(call int, ctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error)
	applyCalls int
	pruneCalls int
	patchCalls int
}

func (b *placementC1Backend) Apply(ctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.applyCalls++
	if b.onApply != nil {
		return b.onApply(b.applyCalls, ctx, tn, p, decl, opts)
	}
	return b.Backend.Apply(ctx, tn, p, decl, opts)
}

func (b *placementC1Backend) Prune(ctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.pruneCalls++
	if b.onPrune != nil {
		return b.onPrune(b.pruneCalls, ctx, tn, p, decl, opts)
	}
	return b.Backend.Prune(ctx, tn, p, decl, opts)
}

func (b *placementC1Backend) PatchStatus(ctx context.Context, tn string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
	b.patchCalls++
	return b.Backend.PatchStatus(ctx, tn, obj, ops)
}

func TestPlacementAttempt0StatusValidatesMutatedPlacementAgainstFreshNodes(t *testing.T) {
	ctx := context.Background()
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}
	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}

	t.Run("ApplyMutatesThenNodeBecomesEvictableDoesNotStampPlaced", func(t *testing.T) {
		for _, mode := range []string{"k502", "peer-cas"} {
			t.Run(mode, func(t *testing.T) {
				tc := newTestCluster(t, "acme", 810)
				iclk := &instantTestClock{now: tc.clock.Now()}
				tc.addReadyNode(t, "node-a")

				wlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: singleContainerTemplate("v1")})
				wlDoc, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpec))
				if err != nil {
					t.Fatalf("create workload: %v", err)
				}
				uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "w"}, OwnerUID: controller.EnvelopeUID(wlDoc), Containers: singleContainer("v1")})
				if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
					t.Fatalf("seed unit: %v", err)
				}

				pb := &placementC1Backend{Backend: tc.backend}
				pb.onApply = func(call int, cctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
					if call == 1 {
						if mode == "k502" {
							if _, err := tc.backend.Apply(cctx, tn, p, decl, opts); err != nil {
								return resource.ApplyResult{}, err
							}
							makeNodeEvictable(t, tc, "node-a", 3)
							return resource.ApplyResult{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "committed then lost response"}
						}
						// Peer replica commits the same placement first, then node-a becomes evictable -> real CAS conflict.
						if _, err := tc.backend.Apply(cctx, tn, p, decl, opts); err != nil {
							return resource.ApplyResult{}, err
						}
						makeNodeEvictable(t, tc, "node-a", 3)
						return tc.backend.Apply(cctx, tn, p, decl, opts)
					}
					return tc.backend.Apply(cctx, tn, p, decl, opts)
				}

				plClient, _ := controller.NewScopedClient(controller.ClientConfig{
					Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: pb, Clock: iclk, Rand: sim.NewDetRand(810),
				})
				if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
					t.Fatalf("ExecutePlacementReconcile: %v", err)
				}
				if pb.patchCalls != 0 {
					t.Fatalf("PatchStatus called %d times on unit placed on evicted node-a, want 0", pb.patchCalls)
				}
				stored, err := tc.objects.Get(ctx, uObj)
				if err != nil {
					t.Fatalf("get unit: %v", err)
				}
				uGot, _ := controller.DecodeUnitItem(stored)
				if sched := uGot.Status.Conditions[work.ConditionScheduled]; sched.State == "true" || sched.Reason == "Placed" {
					t.Fatalf("stamped stale Scheduled=%+v onto unit placed on evicted node-a", sched)
				}
				if ev := uGot.Status.Conditions[work.ConditionEvicted]; ev.Reason == "Healthy" {
					t.Fatalf("stamped stale Evicted=%+v onto unit placed on evicted node-a", ev)
				}
			})
		}
	})

	t.Run("PruneMutatesThenNodeBecomesReadyDoesNotStampUnschedulable", func(t *testing.T) {
		for _, mode := range []string{"k502", "peer-cas"} {
			t.Run(mode, func(t *testing.T) {
				tc := newTestCluster(t, "acme", 811)
				iclk := &instantTestClock{now: tc.clock.Now()}
				makeNodeEvictable(t, tc, "node-a", 3)

				wlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{Replicas: 1, Template: singleContainerTemplate("v1")})
				wlDoc, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpec))
				if err != nil {
					t.Fatalf("create workload: %v", err)
				}
				uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{Owner: lkal.Ref{work.QualifiedWorkload, "w"}, OwnerUID: controller.EnvelopeUID(wlDoc), Containers: singleContainer("v1")})
				created, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{})
				if err != nil {
					t.Fatalf("seed unit: %v", err)
				}
				pRecA, _ := work.EncodePlacement(work.Placement{Node: "node-a", Epoch: 1})
				if _, err := tc.objects.Apply(ctx, pPlacement, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(created.Object), lkal.Record{
					Fields: []lkal.Field{{Key: "placement", Value: pRecA}},
				}), resource.ApplyOptions{}); err != nil {
					t.Fatalf("seed placement: %v", err)
				}

				pb := &placementC1Backend{Backend: tc.backend}
				pb.onPrune = func(call int, cctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
					if call == 1 {
						if mode == "k502" {
							if _, err := tc.backend.Prune(cctx, tn, p, decl, opts); err != nil {
								return resource.ApplyResult{}, err
							}
							tc.addReadyNode(t, "node-b")
							return resource.ApplyResult{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "prune committed then lost response"}
						}
						if _, err := tc.backend.Prune(cctx, tn, p, decl, opts); err != nil {
							return resource.ApplyResult{}, err
						}
						tc.addReadyNode(t, "node-b")
						return tc.backend.Prune(cctx, tn, p, decl, opts)
					}
					return tc.backend.Prune(cctx, tn, p, decl, opts)
				}

				plClient, _ := controller.NewScopedClient(controller.ClientConfig{
					Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: pb, Clock: iclk, Rand: sim.NewDetRand(811),
				})
				if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
					t.Fatalf("ExecutePlacementReconcile: %v", err)
				}
				if pb.patchCalls != 0 {
					t.Fatalf("PatchStatus called %d times despite Ready node-b in candidates, want 0", pb.patchCalls)
				}
				stored, err := tc.objects.Get(ctx, uObj)
				if err != nil {
					t.Fatalf("get unit: %v", err)
				}
				uGot, _ := controller.DecodeUnitItem(stored)
				if sched := uGot.Status.Conditions[work.ConditionScheduled]; sched.Reason == "Unschedulable" {
					t.Fatalf("stamped stale Scheduled=%+v despite Ready node-b", sched)
				}
				if ev := uGot.Status.Conditions[work.ConditionEvicted]; ev.State == "true" || ev.Reason == "NodeEvicted" {
					t.Fatalf("stamped stale Evicted=%+v despite Ready node-b", ev)
				}
			})
		}
	})
}

type countingReadBackend struct {
	controller.Backend
	getCalls        int
	hasBackRefCalls int
	hasBackRefErr   error
}

func (b *countingReadBackend) Get(ctx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
	b.getCalls++
	return b.Backend.Get(ctx, tn, obj)
}

func (b *countingReadBackend) HasBackRef(ctx context.Context, tn string, target, source keyspace.Object) (bool, error) {
	b.hasBackRefCalls++
	if b.hasBackRefErr != nil {
		return false, b.hasBackRefErr
	}
	return b.Backend.HasBackRef(ctx, tn, target, source)
}

func TestGetReferencedPreChecksBeforeBackendAndInvalidIdentityFailClosed(t *testing.T) {
	ctx := context.Background()
	tc := newTestCluster(t, "acme", 820)

	secSpec, _ := work.EncodeSecretSpec(work.SecretSpec{Data: map[string]string{"k": "v"}})
	refSec := keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "ref-s"}
	unrefSec := keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "unref-s"}
	unitSec := keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "unit-s"}
	for _, sObj := range []keyspace.Object{refSec, unrefSec, unitSec} {
		if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(sObj, 0, secSpec)); err != nil {
			t.Fatalf("create %v: %v", sObj, err)
		}
	}
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "app"}
	wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("app", 1, "alpine", map[string]lkal.Ref{
		"s": {"secret", "ref-s"},
	}))
	if err != nil {
		t.Fatalf("create workload: %v", err)
	}
	unitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "app-0"}
	unitSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
		Owner:      lkal.Ref{work.QualifiedWorkload, "app"},
		OwnerUID:   controller.EnvelopeUID(wlDoc),
		Containers: singleContainer("alpine"),
		Refs:       map[string]lkal.Ref{"u": {"secret", "unit-s"}},
	})
	if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(unitObj, 0, unitSpec)); err != nil {
		t.Fatalf("create unit: %v", err)
	}

	cb := &countingReadBackend{Backend: tc.backend}
	var violationCBCount int
	wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
		Scope:     controller.WorkloadControllerScope("acme"),
		Principal: pWorkload,
		Backend:   cb,
		Clock:     tc.clock,
		Rand:      tc.rand,
		OnScopeViolation: func(controller.Request, error) {
			violationCBCount++
		},
	})

	preCheckCases := []struct {
		name   string
		tenant string
		target keyspace.Object
		source keyspace.Object
	}{
		{
			name:   "invalid target kind uppercase",
			tenant: "acme",
			target: keyspace.Object{Group: work.GroupCore, Kind: "Secret", Name: "ref-s"},
			source: wlObj,
		},
		{
			name:   "invalid target empty name",
			tenant: "acme",
			target: keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: ""},
			source: wlObj,
		},
		{
			name:   "invalid target group",
			tenant: "acme",
			target: keyspace.Object{Group: "BAD_GROUP", Kind: work.KindSecret, Name: "ref-s"},
			source: wlObj,
		},
		{
			name:   "disallowed RefSourceKind unit on WorkloadControllerScope",
			tenant: "acme",
			target: unitSec,
			source: unitObj,
		},
		{
			name:   "foreign tenant",
			tenant: "other",
			target: refSec,
			source: wlObj,
		},
	}

	// Even when HasBackRef would return a transient error, pre-checks must reject before touching backend.
	cb.hasBackRefErr = errors.New("transient etcd read error")
	for _, tcCase := range preCheckCases {
		t.Run(tcCase.name, func(t *testing.T) {
			beforeGet := cb.getCalls
			beforeBR := cb.hasBackRefCalls
			beforeViol := wlClient.ScopeViolations()
			beforeCB := violationCBCount

			_, _, err := wlClient.GetReferenced(ctx, tcCase.tenant, tcCase.target, tcCase.source)
			if !errors.Is(err, controller.ErrOutOfScope) {
				t.Fatalf("err = %v, want ErrOutOfScope", err)
			}
			if controller.IsReadFailure(err) || controller.ShouldRequeueError(err) {
				t.Fatalf("err %v misclassified: IsReadFailure=%v ShouldRequeue=%v, want false/false",
					err, controller.IsReadFailure(err), controller.ShouldRequeueError(err))
			}
			if cb.getCalls != beforeGet || cb.hasBackRefCalls != beforeBR {
				t.Fatalf("backend touched on rejected pre-check: getCalls=%d->%d hasBackRefCalls=%d->%d",
					beforeGet, cb.getCalls, beforeBR, cb.hasBackRefCalls)
			}
			if wlClient.ScopeViolations() != beforeViol+1 || violationCBCount != beforeCB+1 {
				t.Fatalf("ScopeViolations=%d (want %d), callback=%d (want %d)",
					wlClient.ScopeViolations(), beforeViol+1, violationCBCount, beforeCB+1)
			}
		})
	}

	t.Run("UnreferencedTargetRejectedBeforeHasBackRef", func(t *testing.T) {
		beforeGet := cb.getCalls
		beforeBR := cb.hasBackRefCalls
		beforeViol := wlClient.ScopeViolations()
		cb.hasBackRefErr = errors.New("transient etcd read error")

		_, _, err := wlClient.GetReferenced(ctx, "acme", unrefSec, wlObj)
		if !errors.Is(err, controller.ErrOutOfScope) {
			t.Fatalf("err = %v, want ErrOutOfScope", err)
		}
		if controller.IsReadFailure(err) || controller.ShouldRequeueError(err) {
			t.Fatalf("unreferenced target misclassified: IsReadFailure=%v ShouldRequeue=%v",
				controller.IsReadFailure(err), controller.ShouldRequeueError(err))
		}
		if cb.getCalls != beforeGet+1 || cb.hasBackRefCalls != beforeBR {
			t.Fatalf("expected 1 Get(source) and 0 HasBackRef calls, got get=%d hasBackRef=%d",
				cb.getCalls-beforeGet, cb.hasBackRefCalls-beforeBR)
		}
		if wlClient.ScopeViolations() != beforeViol+1 {
			t.Fatalf("ScopeViolations = %d, want %d", wlClient.ScopeViolations(), beforeViol+1)
		}
	})

	t.Run("BackendKeyspaceErrInvalidRemainsFailClosed", func(t *testing.T) {
		cb.hasBackRefErr = fmt.Errorf("bad key: %w", keyspace.ErrInvalid)
		_, _, err := wlClient.GetReferenced(ctx, "acme", refSec, wlObj)
		if !errors.Is(err, keyspace.ErrInvalid) {
			t.Fatalf("err = %v, want keyspace.ErrInvalid", err)
		}
		if errors.Is(err, resource.ErrReadFailed) || controller.IsReadFailure(err) || controller.ShouldRequeueError(err) {
			t.Fatalf("keyspace.ErrInvalid misclassified as read failure/requeue: err=%v IsReadFailure=%v ShouldRequeue=%v",
				err, controller.IsReadFailure(err), controller.ShouldRequeueError(err))
		}
	})
}

func TestRoCCASBackoffContextExpiryRequeuesAndStopsFurtherCalls(t *testing.T) {
	casErr := &envelope.Error{Kind: envelope.ErrConflict, Path: resource.RevisionPath, Detail: "cas conflict"}

	t.Run("WorkloadTrailingStatusCASBackoffExpiryRequeues", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			tc := newTestCluster(t, "acme", 830)
			wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
			if err != nil {
				t.Fatalf("create w: %v", err)
			}
			uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
			uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
				OwnerUID:   controller.EnvelopeUID(wlDoc),
				Containers: singleContainer("v1"),
			})
			if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
				t.Fatalf("seed w-0: %v", err)
			}

			fb := &faultBackend{
				Backend: tc.backend,
				onStatusCall: func(int, context.Context, string, lkal.Record) (lkal.Record, error) {
					return lkal.Record{}, casErr
				},
			}
			wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope:       controller.WorkloadControllerScope("acme"),
				Principal:   pWorkload,
				Backend:     fb,
				Clock:       tc.clock,
				Rand:        sim.NewDetRand(830),
				BaseBackoff: 20 * time.Millisecond,
				MaxBackoff:  40 * time.Millisecond,
			})

			reconcileCtx, cancel := sim.WithTimeout(ctx, tc.clock, 2*time.Millisecond)
			defer cancel()

			errCh := make(chan error, 1)
			go func() {
				errCh <- controller.ExecuteWorkloadReconcile(reconcileCtx, wlClient, "acme", "w")
			}()
			synctest.Wait()
			tc.clock.Advance(3 * time.Millisecond)
			synctest.Wait()

			err = <-errCh
			if !errors.Is(err, controller.ErrConflictBudgetExhausted) || !errors.Is(err, casErr) || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("err = %v, want ErrConflictBudgetExhausted wrapping casErr and DeadlineExceeded", err)
			}
			if !controller.ShouldRequeueError(err) {
				t.Fatalf("ShouldRequeueError(%v) = false, want true", err)
			}
			if controller.IsReadFailure(err) {
				t.Fatalf("IsReadFailure(%v) = true, want false", err)
			}
			core, _ := controller.NewRunnerCore(controller.RunnerCoreConfig{
				Rand:      sim.NewDetRand(830),
				Reconcile: func(context.Context, string) error { return err },
			})
			if requeue, delay := core.DecideRequeue("w", err); !requeue || delay <= 0 {
				t.Fatalf("DecideRequeue = (%v, %v), want (true, >0)", requeue, delay)
			}
		})
	})

	t.Run("WorkloadSpecOpCASBackoffExpiryStopsWithoutReconcileFailed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			tc := newTestCluster(t, "acme", 831)
			wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}
			if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 2, "v1", nil)); err != nil {
				t.Fatalf("create w: %v", err)
			}

			fb := &faultBackend{
				Backend: tc.backend,
				onApply: func(int, context.Context, string, identity.Principal, lkal.Record, resource.ApplyOptions) (resource.ApplyResult, error) {
					return resource.ApplyResult{}, casErr
				},
			}
			wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope:       controller.WorkloadControllerScope("acme"),
				Principal:   pWorkload,
				Backend:     fb,
				Clock:       tc.clock,
				Rand:        sim.NewDetRand(831),
				BaseBackoff: 20 * time.Millisecond,
				MaxBackoff:  40 * time.Millisecond,
			})

			reconcileCtx, cancel := sim.WithTimeout(ctx, tc.clock, 2*time.Millisecond)
			defer cancel()

			errCh := make(chan error, 1)
			go func() {
				errCh <- controller.ExecuteWorkloadReconcile(reconcileCtx, wlClient, "acme", "w")
			}()
			synctest.Wait()
			tc.clock.Advance(3 * time.Millisecond)
			synctest.Wait()

			err := <-errCh
			if !errors.Is(err, controller.ErrConflictBudgetExhausted) || !errors.Is(err, casErr) || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("err = %v, want ErrConflictBudgetExhausted wrapping casErr and DeadlineExceeded", err)
			}
			if !controller.ShouldRequeueError(err) {
				t.Fatalf("ShouldRequeueError(%v) = false, want true", err)
			}
			if fb.applyCalls != 1 || fb.statusCalls != 0 {
				t.Fatalf("applyCalls=%d statusCalls=%d, want 1 and 0 (must stop immediately on expired ctx)", fb.applyCalls, fb.statusCalls)
			}
			wlDoc, _ := tc.objects.Get(ctx, wlObj)
			wlItem, _ := controller.DecodeWorkloadItem(wlDoc)
			if wlItem.HasStatus {
				t.Fatalf("workload status must not record ReconcileFailed after CAS-backoff expiry: %+v", wlItem.Status)
			}
		})
	})

	t.Run("PlacementSpecOpAndTrailingStatusCASBackoffExpiry", func(t *testing.T) {
		for _, target := range []string{"spec", "status"} {
			t.Run(target, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx := context.Background()
					tc := newTestCluster(t, "acme", 832)
					tc.addReadyNode(t, "node-a")
					wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
					if err != nil {
						t.Fatalf("create w: %v", err)
					}
					uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
					uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
						Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
						OwnerUID:   controller.EnvelopeUID(wlDoc),
						Containers: singleContainer("v1"),
					})
					if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
						t.Fatalf("seed w-0: %v", err)
					}

					fb := &faultBackend{Backend: tc.backend}
					if target == "spec" {
						fb.onApply = func(int, context.Context, string, identity.Principal, lkal.Record, resource.ApplyOptions) (resource.ApplyResult, error) {
							return resource.ApplyResult{}, casErr
						}
					} else {
						fb.onPatch = func(int, context.Context, string, keyspace.Object, []patch.Op) (lkal.Record, error) {
							return lkal.Record{}, casErr
						}
					}
					plClient, _ := controller.NewScopedClient(controller.ClientConfig{
						Scope:       controller.UnitPlacementControllerScope("acme"),
						Principal:   pPlacement,
						Backend:     fb,
						Clock:       tc.clock,
						Rand:        sim.NewDetRand(832),
						BaseBackoff: 20 * time.Millisecond,
						MaxBackoff:  40 * time.Millisecond,
					})

					reconcileCtx, cancel := sim.WithTimeout(ctx, tc.clock, 2*time.Millisecond)
					defer cancel()

					errCh := make(chan error, 1)
					go func() {
						errCh <- controller.ExecutePlacementReconcile(reconcileCtx, plClient, "acme", "w-0")
					}()
					synctest.Wait()
					tc.clock.Advance(3 * time.Millisecond)
					synctest.Wait()

					err = <-errCh
					if !errors.Is(err, controller.ErrConflictBudgetExhausted) || !errors.Is(err, casErr) || !errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("err = %v, want ErrConflictBudgetExhausted wrapping casErr and DeadlineExceeded", err)
					}
					if !controller.ShouldRequeueError(err) {
						t.Fatalf("ShouldRequeueError(%v) = false, want true", err)
					}
					if target == "spec" && fb.patchCalls != 0 {
						t.Fatalf("patchCalls = %d after spec CAS-backoff expiry, want 0", fb.patchCalls)
					}
				})
			})
		}
	})
}

func TestFailClosedStatusRetryDropsStaleFailureReasons(t *testing.T) {
	ctx := context.Background()

	t.Run("PlacementRecoveredNodeDropsStaleOwnershipConflict", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 840)
		iclk := &instantTestClock{now: tc.clock.Now()}
		tc.addReadyNode(t, "node-b")
		makeNodeEvictable(t, tc, "node-a", 3)

		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		// Rogue owns spec/placement on evicted node-a so unit-placement Apply(node-b) fails with K201.
		rogueSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("v1"),
			Placement:  &work.Placement{Node: "node-a", Epoch: 1},
		})
		if _, err := tc.objects.Apply(ctx, pRogue, controller.BuildSpecEnvelope(uObj, 0, rogueSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed rogue unit: %v", err)
		}

		fb := &faultBackend{Backend: tc.backend}
		fb.onPatch = func(call int, cctx context.Context, tn string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
			if call == 1 {
				// Before PatchStatus commits, node-a recovers to Ready and u-0 ModRev advances -> CAS conflict.
				recA, err := tc.nodes.Get(cctx, "node-a")
				if err != nil {
					return lkal.Record{}, err
				}
				if _, err := tc.nodes.SetReady(cctx, recA, 5000); err != nil {
					return lkal.Record{}, err
				}
				cur, err := tc.objects.Get(cctx, uObj)
				if err != nil {
					return lkal.Record{}, err
				}
				if _, err := tc.objects.Patch(cctx, pAdmin, uObj, []patch.Op{
					{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(controller.EnvelopeRevision(cur))},
					{Kind: patch.OpSet, Path: "meta/labels/bump", Value: lkal.String("1")},
				}); err != nil {
					return lkal.Record{}, err
				}
			}
			return tc.backend.PatchStatus(cctx, tn, obj, ops)
		}

		plClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: fb, Clock: iclk, Rand: sim.NewDetRand(840),
		})
		err = controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0")
		if !errors.Is(err, ownership.ErrOwnershipConflict) {
			t.Fatalf("err = %v, want K201", err)
		}
		if fb.patchCalls != 2 {
			t.Fatalf("patchCalls = %d, want 2 (1 CAS conflict + 1 re-evaluated retry)", fb.patchCalls)
		}
		stored, _ := tc.objects.Get(ctx, uObj)
		uGot, _ := controller.DecodeUnitItem(stored)
		sched := uGot.Status.Conditions[work.ConditionScheduled]
		if sched.State != "true" || sched.Reason != "Placed" {
			t.Fatalf("Scheduled = %+v, want {true Placed} after node-a recovered", sched)
		}
		ev := uGot.Status.Conditions[work.ConditionEvicted]
		if ev.State != "false" || ev.Reason != "Healthy" {
			t.Fatalf("Evicted = %+v, want {false Healthy} after node-a recovered", ev)
		}
	})

	t.Run("PlacementUnresolvedFailureRetainsOwnershipConflictOnStatusRetry", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 841)
		iclk := &instantTestClock{now: tc.clock.Now()}
		tc.addReadyNode(t, "node-b")
		makeNodeEvictable(t, tc, "node-a", 3)

		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		rogueSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("v1"),
			Placement:  &work.Placement{Node: "node-a", Epoch: 1},
		})
		if _, err := tc.objects.Apply(ctx, pRogue, controller.BuildSpecEnvelope(uObj, 0, rogueSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed rogue unit: %v", err)
		}

		fb := &faultBackend{Backend: tc.backend}
		fb.onPatch = func(call int, cctx context.Context, tn string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
			if call == 1 {
				cur, err := tc.objects.Get(cctx, uObj)
				if err != nil {
					return lkal.Record{}, err
				}
				if _, err := tc.objects.Patch(cctx, pAdmin, uObj, []patch.Op{
					{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(controller.EnvelopeRevision(cur))},
					{Kind: patch.OpSet, Path: "meta/labels/bump", Value: lkal.String("1")},
				}); err != nil {
					return lkal.Record{}, err
				}
			}
			return tc.backend.PatchStatus(cctx, tn, obj, ops)
		}

		plClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: fb, Clock: iclk, Rand: sim.NewDetRand(841),
		})
		err = controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0")
		if !errors.Is(err, ownership.ErrOwnershipConflict) {
			t.Fatalf("err = %v, want K201", err)
		}
		stored, _ := tc.objects.Get(ctx, uObj)
		uGot, _ := controller.DecodeUnitItem(stored)
		sched := uGot.Status.Conditions[work.ConditionScheduled]
		if sched.State != "false" || sched.Reason != "OwnershipConflict" {
			t.Fatalf("Scheduled = %+v, want {false OwnershipConflict} while node-a stays evictable", sched)
		}
	})

	t.Run("WorkloadGenerationChangeDropsStaleOwnershipConflict", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 842)
		iclk := &instantTestClock{now: tc.clock.Now()}
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		wlCreated, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "app:v2", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		rogueSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlCreated),
			Containers: singleContainer("rogue:v1"),
		})
		rogueCreated, err := tc.objects.Apply(ctx, pRogue, controller.BuildSpecEnvelope(uObj, 0, rogueSpec), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("seed rogue unit: %v", err)
		}

		fb := &faultBackend{Backend: tc.backend}
		fb.onStatusCall = func(call int, cctx context.Context, tn string, cand lkal.Record) (lkal.Record, error) {
			if call == 1 {
				// Scale workload to Generation=2, Replicas=0 and remove rogue w-0 before UpdateStatus commits.
				if err := tc.objects.Delete(cctx, uObj, controller.EnvelopeRevision(rogueCreated.Object)); err != nil {
					return lkal.Record{}, err
				}
				curWl, err := tc.objects.Get(cctx, wlObj)
				if err != nil {
					return lkal.Record{}, err
				}
				scaledSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
					Replicas: 0,
					Template: singleContainerTemplate("app:v2"),
				})
				if _, err := tc.objects.Update(cctx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(curWl), scaledSpec)); err != nil {
					return lkal.Record{}, err
				}
			}
			return tc.backend.UpdateStatus(cctx, tn, cand)
		}

		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: iclk, Rand: sim.NewDetRand(842),
		})
		err = controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "w")
		if !errors.Is(err, ownership.ErrOwnershipConflict) {
			t.Fatalf("err = %v, want K201", err)
		}
		if fb.statusCalls != 2 {
			t.Fatalf("statusCalls = %d, want 2 (1 CAS conflict + 1 re-evaluated retry)", fb.statusCalls)
		}
		wlDoc, _ := tc.objects.Get(ctx, wlObj)
		wlGot, _ := controller.DecodeWorkloadItem(wlDoc)
		if wlGot.Status.ObservedGeneration != 2 {
			t.Fatalf("ObservedGeneration = %d, want 2", wlGot.Status.ObservedGeneration)
		}
		if ready := wlGot.Status.Conditions[work.ConditionReady]; ready.State != "true" || ready.Reason != "Available" {
			t.Fatalf("Ready = %+v, want {true Available} on settled Replicas=0 Generation=2", ready)
		}
		if cond, has := wlGot.Status.Conditions[controller.ConditionUnitsReconciled]; has {
			t.Fatalf("unexpected stale UnitsReconciled=%+v on Generation=2 Replicas=0", cond)
		}
	})

	t.Run("WorkloadSameGenerationRepairDropsAndUnresolvedRetainsOwnershipConflict", func(t *testing.T) {
		for _, repaired := range []bool{true, false} {
			name := "unresolved"
			if repaired {
				name = "repaired"
			}
			t.Run(name, func(t *testing.T) {
				tc := newTestCluster(t, "acme", 843)
				iclk := &instantTestClock{now: tc.clock.Now()}
				wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}
				uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
				wlCreated, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "app:v2", nil))
				if err != nil {
					t.Fatalf("create w: %v", err)
				}
				wlUID := controller.EnvelopeUID(wlCreated)
				rogueSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
					Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
					OwnerUID:   wlUID,
					Containers: singleContainer("rogue:v1"),
				})
				if _, err := tc.objects.Apply(ctx, pRogue, controller.BuildSpecEnvelope(uObj, 0, rogueSpec), resource.ApplyOptions{}); err != nil {
					t.Fatalf("seed rogue unit: %v", err)
				}

				fb := &faultBackend{Backend: tc.backend}
				fb.onStatusCall = func(call int, cctx context.Context, tn string, cand lkal.Record) (lkal.Record, error) {
					if call == 1 {
						if repaired {
							curU, err := tc.objects.Get(cctx, uObj)
							if err != nil {
								return lkal.Record{}, err
							}
							fixedSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
								Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
								OwnerUID:   wlUID,
								Containers: singleContainer("app:v2"),
							})
							if _, err := tc.objects.Update(cctx, pAdmin, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(curU), fixedSpec)); err != nil {
								return lkal.Record{}, err
							}
						}
						curWl, err := tc.objects.Get(cctx, wlObj)
						if err != nil {
							return lkal.Record{}, err
						}
						// Patch label only: keeps Generation=1 while advancing ModRev to force CAS conflict.
						if _, err := tc.objects.Patch(cctx, pAdmin, wlObj, []patch.Op{
							{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(controller.EnvelopeRevision(curWl))},
							{Kind: patch.OpSet, Path: "meta/labels/bump", Value: lkal.String("1")},
						}); err != nil {
							return lkal.Record{}, err
						}
					}
					return tc.backend.UpdateStatus(cctx, tn, cand)
				}

				wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
					Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: iclk, Rand: sim.NewDetRand(843),
				})
				err = controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "w")
				if !errors.Is(err, ownership.ErrOwnershipConflict) {
					t.Fatalf("err = %v, want K201", err)
				}
				wlDoc, _ := tc.objects.Get(ctx, wlObj)
				wlGot, _ := controller.DecodeWorkloadItem(wlDoc)
				cond, has := wlGot.Status.Conditions[controller.ConditionUnitsReconciled]
				if repaired {
					if has {
						t.Fatalf("repaired same-generation workload kept stale UnitsReconciled=%+v", cond)
					}
				} else {
					if !has || cond.State != "false" || cond.Reason != "OwnershipConflict" {
						t.Fatalf("unresolved same-generation workload UnitsReconciled=%+v (has=%v), want {false OwnershipConflict}", cond, has)
					}
				}
			})
		}
	})
}

func TestControllerRunWatchCachePeriodicResyncRecoversFailClosedWithoutEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 850)

		mgr, err := watchcache.NewManager(tc.root, watchcache.Config{
			Clock:            tc.clock,
			ProgressInterval: 50 * time.Millisecond,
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

		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v2", nil))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		rogueSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "web"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("rogue:v1"),
		})
		rogueCreated, err := tc.objects.Apply(ctx, pRogue, controller.BuildSpecEnvelope(uObj, 0, rogueSpec), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("seed rogue web-0: %v", err)
		}

		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: tc.backend, Clock: tc.clock, Rand: sim.NewDetRand(850),
		})

		var (
			reconcileCalls atomic.Int64
			errMu          sync.Mutex
			ctrlErrs       []string
		)
		ctrl, err := controller.NewController(controller.RunnerConfig{
			Client:         wlClient,
			Clock:          tc.clock,
			Rand:           sim.NewDetRand(850),
			ResyncInterval: 500 * time.Millisecond,
			ResyncKeys:     nil,
			Watches: []controller.WatchSource{
				{Tenant: "acme", Group: work.GroupWork, Kind: work.KindWorkload, Cache: wlCache},
			},
			Reconcile: func(rctx context.Context, key string) error {
				reconcileCalls.Add(1)
				return controller.ExecuteWorkloadReconcile(rctx, wlClient, "acme", key)
			},
			OnError: func(key string, err error) {
				errMu.Lock()
				ctrlErrs = append(ctrlErrs, fmt.Sprintf("%s: %v", key, err))
				errMu.Unlock()
			},
		})
		if err != nil {
			t.Fatalf("NewController: %v", err)
		}

		runCtx, cancel := context.WithCancel(ctx)
		runDone := make(chan error, 1)
		go func() {
			runDone <- ctrl.Run(runCtx)
		}()
		stopped := false
		defer func() {
			if !stopped {
				cancel()
				synctest.Wait()
				<-runDone
			}
		}()
		synctest.Wait()

		// Initial list hits K201 and records UnitsReconciled=false/OwnershipConflict, then settles.
		wlDoc1, err := tc.objects.Get(ctx, wlObj)
		if err != nil {
			t.Fatalf("get workload after initial reconcile: %v", err)
		}
		wl1, _ := controller.DecodeWorkloadItem(wlDoc1)
		if c := wl1.Status.Conditions[controller.ConditionUnitsReconciled]; c.State != "false" || c.Reason != "OwnershipConflict" {
			t.Fatalf("initial UnitsReconciled = %+v, want {false OwnershipConflict}", c)
		}
		callsSettled := reconcileCalls.Load()
		if callsSettled == 0 {
			t.Fatal("expected initial watch list reconcile to run")
		}

		// Advance 200ms (< ResyncInterval/2 = 250ms): fail-closed object must NOT requeue.
		for range 10 {
			tc.clock.Advance(20 * time.Millisecond)
			synctest.Wait()
		}
		if got := reconcileCalls.Load(); got != callsSettled {
			t.Fatalf("fail-closed workload reconciled before resync: %d -> %d", callsSettled, got)
		}

		// Externally repair by deleting rogue web-0 (unit kind is NOT watched -> 0 watch events on wlCache).
		if err := tc.objects.Delete(ctx, uObj, controller.EnvelopeRevision(rogueCreated.Object)); err != nil {
			t.Fatalf("delete rogue web-0: %v", err)
		}
		synctest.Wait()
		if got := reconcileCalls.Load(); got != callsSettled {
			t.Fatalf("unexpected watch event on wlCache after unit delete: %d -> %d", callsSettled, got)
		}

		// Advance past ResyncInterval so periodic resync scans wlCache and recovers web without new watch events.
		for range 30 {
			tc.clock.Advance(20 * time.Millisecond)
			synctest.Wait()
			if doc, gerr := tc.objects.Get(ctx, uObj); gerr == nil {
				if u, derr := controller.DecodeUnitItem(doc); derr == nil && u.Spec.Containers["main"].Image == "app:v2" {
					break
				}
			}
		}
		uDoc, err := tc.objects.Get(ctx, uObj)
		if err != nil {
			errMu.Lock()
			errs := slices.Clone(ctrlErrs)
			errMu.Unlock()
			cRev, cReady := wlCache.ClosedRev()
			curRev, _ := tc.root.CurrentRev(ctx)
			t.Fatalf("periodic watch-cache resync did not recreate web-0: %v (reconcileCalls=%d -> %d, closedRev=%d ready=%v curRev=%d pendingTimers=%d now=%v errs=%v)",
				err, callsSettled, reconcileCalls.Load(), cRev, cReady, curRev, tc.clock.PendingTimers(), tc.clock.Now(), errs)
		}
		uItem, _ := controller.DecodeUnitItem(uDoc)
		if uItem.Spec.Containers["main"].Image != "app:v2" {
			t.Fatalf("recreated web-0 image = %q, want app:v2", uItem.Spec.Containers["main"].Image)
		}
		wlDoc2, _ := tc.objects.Get(ctx, wlObj)
		wl2, _ := controller.DecodeWorkloadItem(wlDoc2)
		if c, has := wl2.Status.Conditions[controller.ConditionUnitsReconciled]; has {
			t.Fatalf("UnitsReconciled not cleared after watch-cache resync recovery: %+v", c)
		}

		stopped = true
		cancel()
		synctest.Wait()
		if err := <-runDone; !errors.Is(err, context.Canceled) {
			t.Fatalf("Run return = %v, want context.Canceled", err)
		}
	})
}

func TestWorkloadPruneAndDeleteRoCRetryReevaluation(t *testing.T) {
	ctx := context.Background()

	t.Run("PruneRetryRecomputesSpecWhenDesiredChanges", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 860)
		iclk := &instantTestClock{now: tc.clock.Now()}
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}

		initWlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 1,
			Template: work.UnitTemplate{
				Containers: map[string]work.ContainerSpec{
					"main": {Order: 10, Image: "v1", Env: map[string]string{"KEEP": "1"}},
				},
			},
		})
		wlCreated, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, initWlSpec))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:    lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID: controller.EnvelopeUID(wlCreated),
			Containers: map[string]work.ContainerSpec{
				"main": {Order: 10, Image: "v1", Env: map[string]string{"KEEP": "1", "OLD1": "a", "OLD2": "b"}},
			},
		})
		uCreated, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("seed w-0: %v", err)
		}

		fb := &faultBackend{Backend: tc.backend}
		fb.onApplyExact = func(call int, cctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
			if call == 1 {
				// Update workload to keep OLD1 (only OLD2 remains retired) and bump w-0 ModRev -> real CAS conflict.
				nextWlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
					Replicas: 1,
					Template: work.UnitTemplate{
						Containers: map[string]work.ContainerSpec{
							"main": {Order: 10, Image: "v1", Env: map[string]string{"KEEP": "1", "OLD1": "a"}},
						},
					},
				})
				if _, err := tc.objects.Update(cctx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(wlCreated), nextWlSpec)); err != nil {
					return resource.ApplyResult{}, err
				}
				pRec, _ := work.EncodePlacement(work.Placement{Node: "node-a", Epoch: 1})
				if _, err := tc.objects.Apply(cctx, pPlacement, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(uCreated.Object), lkal.Record{
					Fields: []lkal.Field{{Key: "placement", Value: pRec}},
				}), resource.ApplyOptions{}); err != nil {
					return resource.ApplyResult{}, err
				}
			}
			return tc.backend.ApplyExact(cctx, tn, p, decl, opts)
		}

		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: iclk, Rand: sim.NewDetRand(860),
		})
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "w"); err != nil {
			t.Fatalf("ExecuteWorkloadReconcile: %v", err)
		}
		if fb.applyExactCalls != 2 {
			t.Fatalf("applyExactCalls = %d, want 2 (1 CAS conflict + 1 recomputed retry)", fb.applyExactCalls)
		}
		stored, err := tc.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get w-0: %v", err)
		}
		uGot, _ := controller.DecodeUnitItem(stored)
		if uGot.Spec.Containers["main"].Env["OLD1"] != "a" {
			t.Fatalf("retried Prune wrongly retired OLD1 kept by updated workload: env=%+v", uGot.Spec.Containers["main"].Env)
		}
		if _, hasOld2 := uGot.Spec.Containers["main"].Env["OLD2"]; hasOld2 {
			t.Fatalf("retried Prune did not retire OLD2: env=%+v", uGot.Spec.Containers["main"].Env)
		}
	})

	t.Run("PruneRetryAbortsWhenRetiredLeafDisappears", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 861)
		iclk := &instantTestClock{now: tc.clock.Now()}
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}

		initWlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 1,
			Template: work.UnitTemplate{
				Containers: map[string]work.ContainerSpec{
					"main": {Order: 10, Image: "v1", Env: map[string]string{"KEEP": "1"}},
				},
			},
		})
		wlCreated, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, 0, initWlSpec))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:    lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID: controller.EnvelopeUID(wlCreated),
			Containers: map[string]work.ContainerSpec{
				"main": {Order: 10, Image: "v1", Env: map[string]string{"KEEP": "1", "OLD": "a"}},
			},
		})
		uCreated, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("seed w-0: %v", err)
		}

		fb := &faultBackend{Backend: tc.backend}
		fb.onApplyExact = func(call int, cctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
			if call == 1 {
				// Restore OLD on workload so no retired leaf remains, and bump w-0 ModRev -> real CAS conflict.
				nextWlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
					Replicas: 1,
					Template: work.UnitTemplate{
						Containers: map[string]work.ContainerSpec{
							"main": {Order: 10, Image: "v1", Env: map[string]string{"KEEP": "1", "OLD": "a"}},
						},
					},
				})
				if _, err := tc.objects.Update(cctx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(wlCreated), nextWlSpec)); err != nil {
					return resource.ApplyResult{}, err
				}
				pRec, _ := work.EncodePlacement(work.Placement{Node: "node-a", Epoch: 1})
				if _, err := tc.objects.Apply(cctx, pPlacement, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(uCreated.Object), lkal.Record{
					Fields: []lkal.Field{{Key: "placement", Value: pRec}},
				}), resource.ApplyOptions{}); err != nil {
					return resource.ApplyResult{}, err
				}
			}
			return tc.backend.ApplyExact(cctx, tn, p, decl, opts)
		}

		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: iclk, Rand: sim.NewDetRand(861),
		})
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "w"); err != nil {
			t.Fatalf("ExecuteWorkloadReconcile: %v", err)
		}
		if fb.applyExactCalls != 1 {
			t.Fatalf("applyExactCalls = %d, want 1 (abort on retry when retired leaf disappears)", fb.applyExactCalls)
		}
		stored, err := tc.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get w-0: %v", err)
		}
		uGot, _ := controller.DecodeUnitItem(stored)
		if uGot.Spec.Containers["main"].Env["OLD"] != "a" {
			t.Fatalf("aborted Prune wrongly removed OLD: env=%+v", uGot.Spec.Containers["main"].Env)
		}
	})

	t.Run("DeleteRetryAbortsWhenWorkloadScalesUp", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 862)
		iclk := &instantTestClock{now: tc.clock.Now()}
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}
		u0 := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		u1 := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-1"}

		wlCreated, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlCreated),
			Containers: singleContainer("v1"),
		})
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(u0, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed w-0: %v", err)
		}
		u1Created, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(u1, 0, uSpec), resource.ApplyOptions{})
		if err != nil {
			t.Fatalf("seed w-1: %v", err)
		}

		fb := &faultBackend{Backend: tc.backend}
		fb.onDelete = func(call int, cctx context.Context, tn string, obj keyspace.Object, rev int64) error {
			if call == 1 && obj == u1 {
				// Scale workload back up to Replicas=2 and bump w-1 ModRev -> real CAS conflict on Delete.
				scaledSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
					Replicas: 2,
					Template: singleContainerTemplate("v1"),
				})
				if _, err := tc.objects.Update(cctx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(wlCreated), scaledSpec)); err != nil {
					return err
				}
				pRec, _ := work.EncodePlacement(work.Placement{Node: "node-a", Epoch: 1})
				if _, err := tc.objects.Apply(cctx, pPlacement, controller.BuildSpecEnvelope(u1, controller.EnvelopeRevision(u1Created.Object), lkal.Record{
					Fields: []lkal.Field{{Key: "placement", Value: pRec}},
				}), resource.ApplyOptions{}); err != nil {
					return err
				}
			}
			return tc.backend.Delete(cctx, tn, obj, rev)
		}

		wlClient, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: iclk, Rand: sim.NewDetRand(862),
		})
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "w"); err != nil {
			t.Fatalf("ExecuteWorkloadReconcile: %v", err)
		}
		if fb.deleteCalls != 1 {
			t.Fatalf("deleteCalls = %d, want 1 (abort delete when workload scales up)", fb.deleteCalls)
		}
		if _, err := tc.objects.Get(ctx, u1); err != nil {
			t.Fatalf("w-1 was deleted despite workload scaling up to Replicas=2: %v", err)
		}
	})
}

type nodeHealthSpyBackend struct {
	controller.Backend
	mu              sync.Mutex
	listNodesRevs   []store.Rev
	listHealthAtRev []store.Rev
	onListHealth    func(ctx context.Context, atRev store.Rev) ([]nodehealth.Record, error)
}

func (b *nodeHealthSpyBackend) ListNodes(ctx context.Context) ([]liveness.Record, store.Rev, error) {
	recs, rev, err := b.Backend.ListNodes(ctx)
	if err == nil {
		b.mu.Lock()
		b.listNodesRevs = append(b.listNodesRevs, rev)
		b.mu.Unlock()
	}
	return recs, rev, err
}

func (b *nodeHealthSpyBackend) ListNodeHealth(ctx context.Context, atRev store.Rev) ([]nodehealth.Record, error) {
	b.mu.Lock()
	b.listHealthAtRev = append(b.listHealthAtRev, atRev)
	fn := b.onListHealth
	b.mu.Unlock()
	if fn != nil {
		return fn(ctx, atRev)
	}
	return b.Backend.ListNodeHealth(ctx, atRev)
}

type cmpInspectTenantStore struct {
	tenant.Store
	sawSysHealthCmp atomic.Bool
}

func (s *cmpInspectTenantStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	for _, c := range cmps {
		if strings.Contains(c.Key, "node-health") {
			s.sawSysHealthCmp.Store(true)
		}
	}
	return s.Store.Txn(ctx, cmps, ops)
}

func TestNodeHealthScopeSameSnapshotCordonAndFailClosed(t *testing.T) {
	ctx := context.Background()

	t.Run("ScopeAllowAndDeny", func(t *testing.T) {
		plScope := controller.UnitPlacementControllerScope("acme")
		wlScope := controller.WorkloadControllerScope("acme")

		if err := controller.InScope(plScope, controller.Request{
			SysResource: controller.SysNodeHealth,
			Entrance:    controller.EntranceNone,
			Verb:        controller.VerbList,
		}); err != nil {
			t.Fatalf("placement List /sys/node-health/ = %v, want nil", err)
		}
		for _, verb := range []controller.Verb{
			controller.VerbApply,
			controller.VerbPrune,
			controller.VerbApplyExact,
			controller.VerbDelete,
			controller.VerbUpdateStatus,
			controller.VerbPatchStatus,
		} {
			if err := controller.InScope(plScope, controller.Request{
				SysResource: controller.SysNodeHealth,
				Entrance:    controller.EntranceNone,
				Verb:        verb,
			}); !errors.Is(err, controller.ErrOutOfScope) {
				t.Fatalf("placement %s /sys/node-health/ = %v, want ErrOutOfScope", verb, err)
			}
		}
		for _, verb := range []controller.Verb{controller.VerbGet, controller.VerbList, controller.VerbWatch} {
			if err := controller.InScope(wlScope, controller.Request{
				SysResource: controller.SysNodeHealth,
				Entrance:    controller.EntranceNone,
				Verb:        verb,
			}); !errors.Is(err, controller.ErrOutOfScope) {
				t.Fatalf("workload %s /sys/node-health/ = %v, want ErrOutOfScope", verb, err)
			}
		}

		tc := newTestCluster(t, "acme", 901)
		spy := &nodeHealthSpyBackend{Backend: tc.backend}
		wlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: wlScope, Principal: pWorkload, Backend: spy, Clock: tc.clock, Rand: tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient(wl): %v", err)
		}
		if _, err := wlClient.ListNodeHealth(ctx, 0); !errors.Is(err, controller.ErrOutOfScope) {
			t.Fatalf("wlClient.ListNodeHealth = %v, want ErrOutOfScope", err)
		}
		if len(spy.listHealthAtRev) != 0 {
			t.Fatalf("out-of-scope workload ListNodeHealth reached backend (%d calls)", len(spy.listHealthAtRev))
		}
	})

	t.Run("NilHealthRegistryFailsClosed", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 902)
		tc.addReadyNode(t, "node-a")
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("v1"),
		})
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed w-0: %v", err)
		}

		nilBackend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
			"acme": {Objects: tc.objects, Store: tc.view},
		}, tc.nodes, nil)
		if _, err := nilBackend.ListNodeHealth(ctx, 0); err == nil || err.Error() != "controller: node health registry unavailable" {
			t.Fatalf("nilBackend.ListNodeHealth = %v, want \"controller: node health registry unavailable\"", err)
		}
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: nilBackend, Clock: tc.clock, Rand: tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient(pl): %v", err)
		}
		err = controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0")
		if err == nil || !strings.Contains(err.Error(), "controller: node health registry unavailable") {
			t.Fatalf("ExecutePlacementReconcile with nil health = %v, want unavailable error", err)
		}
		uDoc, gerr := tc.objects.Get(ctx, uObj)
		if gerr != nil {
			t.Fatalf("get w-0: %v", gerr)
		}
		uItem, _ := controller.DecodeUnitItem(uDoc)
		if uItem.Spec.Placement != nil {
			t.Fatalf("nil health registry wrote placement %+v, want nil", uItem.Spec.Placement)
		}
	})

	t.Run("SameSnapshotReadCordonExclusionNoEvictionAndNoHealthCmp", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 903)
		tc.addReadyNode(t, "node-a")
		tc.addReadyNode(t, "node-b")

		// Cordon node-a; leave node-b without a health record (absent = eligible).
		curA, exists, err := tc.health.Get(ctx, "node-a")
		if err != nil || exists {
			t.Fatalf("initial health Get(node-a) = (%v, %v, %v)", curA, exists, err)
		}
		curA, out, err := tc.health.SetCordon(ctx, curA, "maintenance", 1000)
		if err != nil || out != nodehealth.Committed {
			t.Fatalf("SetCordon(node-a) = (%v, %v)", out, err)
		}

		// Record a failed device on node-b without cordon; node-b must remain eligible.
		curB, _, err := tc.health.Get(ctx, "node-b")
		if err != nil {
			t.Fatalf("Get(node-b): %v", err)
		}
		if _, out, err := tc.health.SetDeviceHealth(ctx, curB, "nvidia.com/gpu=0", nodehealth.StateFailed, "ecc", 1001); err != nil || out != nodehealth.Committed {
			t.Fatalf("SetDeviceHealth(node-b) = (%v, %v)", out, err)
		}

		inspectStore := &cmpInspectTenantStore{Store: tc.view}
		inspectObjs := resource.NewObjects(inspectStore, resource.Config{
			Now:           tc.clock.Now,
			Rand:          sim.RandReader(tc.rand),
			Tenant:        "acme",
			Schemas:       work.Schemas(),
			Authorizer:    allowAllRefs{},
			ScopeResolver: testScopeResolver,
		})
		inspectBackend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
			"acme": {Objects: inspectObjs, Store: inspectStore},
		}, tc.nodes, tc.health)
		spy := &nodeHealthSpyBackend{Backend: inspectBackend}

		wlDoc, err := inspectObjs.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("v1"),
		})
		if _, err := inspectObjs.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed w-0: %v", err)
		}

		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: spy, Clock: tc.clock, Rand: tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient(pl): %v", err)
		}
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("ExecutePlacementReconcile: %v", err)
		}
		if len(spy.listNodesRevs) != 1 || len(spy.listHealthAtRev) != 1 || spy.listNodesRevs[0] != spy.listHealthAtRev[0] || spy.listNodesRevs[0] == 0 {
			t.Fatalf("same-snapshot check failed: listNodesRevs=%v listHealthAtRev=%v", spy.listNodesRevs, spy.listHealthAtRev)
		}
		if inspectStore.sawSysHealthCmp.Load() {
			t.Fatal("placement Txn unexpectedly included a compare on /sys/node-health/")
		}
		uDoc, err := inspectObjs.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get w-0: %v", err)
		}
		uItem, _ := controller.DecodeUnitItem(uDoc)
		if uItem.Spec.Placement == nil || uItem.Spec.Placement.Node != "node-b" {
			t.Fatalf("placement = %+v, want node-b (node-a cordoned)", uItem.Spec.Placement)
		}

		// Cordoning node-b after placement must NOT evict w-0.
		curB, _, err = tc.health.Get(ctx, "node-b")
		if err != nil {
			t.Fatalf("Get(node-b): %v", err)
		}
		if _, out, err := tc.health.SetCordon(ctx, curB, "drain", 1002); err != nil || out != nodehealth.Committed {
			t.Fatalf("SetCordon(node-b) = (%v, %v)", out, err)
		}
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("ExecutePlacementReconcile after cordon(node-b): %v", err)
		}
		uDoc, _ = inspectObjs.Get(ctx, uObj)
		uItem, _ = controller.DecodeUnitItem(uDoc)
		if uItem.Spec.Placement == nil || uItem.Spec.Placement.Node != "node-b" {
			t.Fatalf("cordon evicted existing placement: got %+v, want node-b", uItem.Spec.Placement)
		}

		// Clear cordon on node-a so a new unit w-1 gets placed on node-a.
		if _, out, err := tc.health.ClearCordon(ctx, curA); err != nil || out != nodehealth.Committed {
			t.Fatalf("ClearCordon(node-a) = (%v, %v)", out, err)
		}
		u1Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-1"}
		if _, err := inspectObjs.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(u1Obj, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed w-1: %v", err)
		}
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-1"); err != nil {
			t.Fatalf("ExecutePlacementReconcile(w-1): %v", err)
		}
		u1Doc, _ := inspectObjs.Get(ctx, u1Obj)
		u1Item, _ := controller.DecodeUnitItem(u1Doc)
		if u1Item.Spec.Placement == nil || u1Item.Spec.Placement.Node != "node-a" {
			t.Fatalf("w-1 placement after uncordon = %+v, want node-a", u1Item.Spec.Placement)
		}
	})

	t.Run("CorruptHealthRecordAndCompactionReadFailure", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 904)
		tc.addReadyNode(t, "node-a")
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create w: %v", err)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("v1"),
		})
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed w-0: %v", err)
		}

		// Corrupt health record must be fail-closed, write no placement, and NOT requeue.
		corruptKey, err := (keyspace.Key{Family: keyspace.FamilyNodeHealth, Node: "node-a"}).Encode()
		if err != nil {
			t.Fatalf("encode health key: %v", err)
		}
		if ok, _, err := tc.root.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: corruptKey, Value: []byte("{corrupt")}}); err != nil || !ok {
			t.Fatalf("inject corrupt health record: (%v, %v)", ok, err)
		}
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient(pl): %v", err)
		}
		core, err := controller.NewRunnerCore(controller.RunnerCoreConfig{
			Rand: sim.NewDetRand(904),
			Reconcile: func(rctx context.Context, key string) error {
				return controller.ExecutePlacementReconcile(rctx, plClient, "acme", key)
			},
		})
		if err != nil {
			t.Fatalf("NewRunnerCore: %v", err)
		}
		core.Enqueue("w-0")
		step := core.Step(ctx)
		if !errors.Is(step.Err, nodehealth.ErrCorruptRecord) {
			t.Fatalf("corrupt health step.Err = %v, want nodehealth.ErrCorruptRecord", step.Err)
		}
		if controller.IsReadFailure(step.Err) || controller.ShouldRequeueError(step.Err) || step.Requeue {
			t.Fatalf("corrupt health classification: IsReadFailure=%v ShouldRequeue=%v step.Requeue=%v, want all false",
				controller.IsReadFailure(step.Err), controller.ShouldRequeueError(step.Err), step.Requeue)
		}
		uDoc, _ := tc.objects.Get(ctx, uObj)
		uItem, _ := controller.DecodeUnitItem(uDoc)
		if uItem.Spec.Placement != nil {
			t.Fatalf("corrupt health record wrote placement %+v, want nil", uItem.Spec.Placement)
		}

		// Repair the corrupt record by deleting it.
		if err := tc.health.Delete(ctx, "node-a"); err != nil {
			t.Fatalf("delete corrupt health record: %v", err)
		}

		// Compaction between ListNodes and ListNodeHealth(ctx, snapRev) wraps ErrReadFailed and requeues.
		var compactOnce atomic.Bool
		compactOnce.Store(true)
		spy := &nodeHealthSpyBackend{
			Backend: tc.backend,
			onListHealth: func(rctx context.Context, atRev store.Rev) ([]nodehealth.Record, error) {
				if compactOnce.CompareAndSwap(true, false) {
					return nil, store.ErrCompacted
				}
				return tc.backend.ListNodeHealth(rctx, atRev)
			},
		}
		plCompactClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: spy, Clock: tc.clock, Rand: tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient(plCompact): %v", err)
		}
		coreCompact, err := controller.NewRunnerCore(controller.RunnerCoreConfig{
			Rand: sim.NewDetRand(905),
			Reconcile: func(rctx context.Context, key string) error {
				return controller.ExecutePlacementReconcile(rctx, plCompactClient, "acme", key)
			},
		})
		if err != nil {
			t.Fatalf("NewRunnerCore(compact): %v", err)
		}
		coreCompact.Enqueue("w-0")
		cStep := coreCompact.Step(ctx)
		if !errors.Is(cStep.Err, resource.ErrReadFailed) || !errors.Is(cStep.Err, store.ErrCompacted) {
			t.Fatalf("compacted health err = %v, want ErrReadFailed wrapping store.ErrCompacted", cStep.Err)
		}
		if !controller.IsReadFailure(cStep.Err) || !controller.ShouldRequeueError(cStep.Err) || !cStep.Requeue {
			t.Fatalf("compacted health classification: IsReadFailure=%v ShouldRequeue=%v step.Requeue=%v, want all true",
				controller.IsReadFailure(cStep.Err), controller.ShouldRequeueError(cStep.Err), cStep.Requeue)
		}
		uDoc, _ = tc.objects.Get(ctx, uObj)
		uItem, _ = controller.DecodeUnitItem(uDoc)
		if uItem.Spec.Placement != nil {
			t.Fatalf("compacted health read wrote placement %+v, want nil", uItem.Spec.Placement)
		}

		// Subsequent retry succeeds and places w-0 on node-a.
		coreCompact.Enqueue("w-0")
		cStep2 := coreCompact.Step(ctx)
		if cStep2.Err != nil || cStep2.Requeue {
			t.Fatalf("retry after compaction: err=%v requeue=%v, want nil/false", cStep2.Err, cStep2.Requeue)
		}
		uDoc, _ = tc.objects.Get(ctx, uObj)
		uItem, _ = controller.DecodeUnitItem(uDoc)
		if uItem.Spec.Placement == nil || uItem.Spec.Placement.Node != "node-a" {
			t.Fatalf("placement after recovery = %+v, want node-a", uItem.Spec.Placement)
		}
	})
}
