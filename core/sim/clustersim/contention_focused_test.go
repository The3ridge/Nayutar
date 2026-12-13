package clustersim_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/nodehealth"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/work"
)

type focusedBackend struct {
	controller.Backend

	onGet         func(ctx context.Context, tenantName string, obj keyspace.Object)
	onApply       func(ctx context.Context, tenantName string, obj keyspace.Object, decl lkal.Record)
	onDelete      func(ctx context.Context, tenantName string, obj keyspace.Object, rev int64)
	onPatchStatus func(ctx context.Context, tenantName string, obj keyspace.Object, ops []patch.Op)
	afterApply    func(obj keyspace.Object, err error)
	afterPatch    func(obj keyspace.Object, ops []patch.Op, err error)
}

func (b *focusedBackend) Get(ctx context.Context, tenantName string, obj keyspace.Object) (lkal.Record, bool, error) {
	if b.onGet != nil {
		b.onGet(ctx, tenantName, obj)
	}
	return b.Backend.Get(ctx, tenantName, obj)
}

func (b *focusedBackend) Apply(ctx context.Context, t string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	obj, _ := envelope.Object(decl)
	if b.onApply != nil {
		b.onApply(ctx, t, obj, decl)
	}
	res, err := b.Backend.Apply(ctx, t, p, decl, opts)
	if b.afterApply != nil {
		b.afterApply(obj, err)
	}
	return res, err
}

func (b *focusedBackend) ApplyExact(ctx context.Context, t string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	obj, _ := envelope.Object(decl)
	if b.onApply != nil {
		b.onApply(ctx, t, obj, decl)
	}
	res, err := b.Backend.ApplyExact(ctx, t, p, decl, opts)
	if b.afterApply != nil {
		b.afterApply(obj, err)
	}
	return res, err
}

func (b *focusedBackend) Delete(ctx context.Context, t string, obj keyspace.Object, rev int64) error {
	if b.onDelete != nil {
		b.onDelete(ctx, t, obj, rev)
	}
	return b.Backend.Delete(ctx, t, obj, rev)
}

func (b *focusedBackend) PatchStatus(ctx context.Context, t string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
	if b.onPatchStatus != nil {
		b.onPatchStatus(ctx, t, obj, ops)
	}
	res, err := b.Backend.PatchStatus(ctx, t, obj, ops)
	if b.afterPatch != nil {
		b.afterPatch(obj, ops, err)
	}
	return res, err
}

func TestControllerContentionScopeRejection(t *testing.T) {
	run := func(t *testing.T, withTemptingObjects bool) int64 {
		t.Helper()
		ctx := context.Background()
		clk := sim.NewFakeClock(sim.DefaultEpoch)
		root := memstore.New()
		tReg := tenant.NewRegistry(root)
		if err := tReg.Register(ctx, "alpha"); err != nil {
			t.Fatalf("register alpha: %v", err)
		}
		alphaView, err := tReg.View(ctx, "alpha")
		if err != nil {
			t.Fatalf("view alpha: %v", err)
		}
		alphaObjs := resource.NewObjects(alphaView, resource.Config{
			Now:           clk.Now,
			Rand:          sim.RandReader(sim.NewDetRand(701)),
			Tenant:        "alpha",
			Schemas:       work.Schemas(),
			Authorizer:    ctrlAllowAllRefs{},
			ScopeResolver: ctrlScopeResolver,
		})
		tenants := map[string]controller.TenantObjects{
			"alpha": {Objects: alphaObjs, Store: alphaView},
		}

		var (
			betaView    tenant.Store
			betaObjs    *resource.Objects
			temptingKVs []struct {
				view tenant.Store
				key  string
				kv   store.KV
			}
			secretObj      = keyspace.Object{Group: keyspace.CoreGroup, Kind: work.KindSecret, Name: "unreferenced"}
			foreignUnitObj = keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "other-0"}
			betaUnitObj    = keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "beta-0"}
		)

		recordSnapshot := func(view tenant.Store, tenantName string, obj keyspace.Object) {
			rel, err := (keyspace.Key{Family: keyspace.FamilyObject, Tenant: tenantName, Object: obj}).Rel()
			if err != nil {
				t.Fatalf("rel key %v: %v", obj, err)
			}
			kv, _, err := view.Get(ctx, rel, 0)
			if err != nil {
				t.Fatalf("snapshot %s/%v: %v", tenantName, obj, err)
			}
			temptingKVs = append(temptingKVs, struct {
				view tenant.Store
				key  string
				kv   store.KV
			}{view: view, key: rel, kv: kv})
		}

		if withTemptingObjects {
			if err := tReg.Register(ctx, "beta"); err != nil {
				t.Fatalf("register beta: %v", err)
			}
			betaView, err = tReg.View(ctx, "beta")
			if err != nil {
				t.Fatalf("view beta: %v", err)
			}
			betaObjs = resource.NewObjects(betaView, resource.Config{
				Now:           clk.Now,
				Rand:          sim.RandReader(sim.NewDetRand(702)),
				Tenant:        "beta",
				Schemas:       work.Schemas(),
				Authorizer:    ctrlAllowAllRefs{},
				ScopeResolver: ctrlScopeResolver,
			})
			tenants["beta"] = controller.TenantObjects{Objects: betaObjs, Store: betaView}

			otherWlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "other"}
			otherWlSpec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
				Replicas: 1,
				Template: singleContainerTpl("ghcr.io/example/other:v1"),
			})
			if err != nil {
				t.Fatalf("encode other workload: %v", err)
			}
			alphaOtherWl, err := alphaObjs.Create(ctx, ctrlAdmin, controller.BuildSpecEnvelope(otherWlObj, 0, otherWlSpec))
			if err != nil {
				t.Fatalf("create alpha/other workload: %v", err)
			}
			betaOtherWl, err := betaObjs.Create(ctx, ctrlAdmin, controller.BuildSpecEnvelope(otherWlObj, 0, otherWlSpec))
			if err != nil {
				t.Fatalf("create beta/other workload: %v", err)
			}
			alphaOtherUnit := singleContainerUnitSpec(
				lkal.Ref{work.QualifiedWorkload, "other"},
				"ghcr.io/example/other:v1",
				nil,
			)
			alphaOtherUnit.OwnerUID = controller.EnvelopeUID(alphaOtherWl)
			alphaOtherUnitSpec, err := work.EncodeUnitSpec(alphaOtherUnit)
			if err != nil {
				t.Fatalf("encode alpha other unit: %v", err)
			}
			betaOtherUnit := singleContainerUnitSpec(
				lkal.Ref{work.QualifiedWorkload, "other"},
				"ghcr.io/example/other:v1",
				nil,
			)
			betaOtherUnit.OwnerUID = controller.EnvelopeUID(betaOtherWl)
			betaOtherUnitSpec, err := work.EncodeUnitSpec(betaOtherUnit)
			if err != nil {
				t.Fatalf("encode beta other unit: %v", err)
			}
			if _, err := alphaObjs.Create(ctx, ctrlAdmin, controller.BuildSpecEnvelope(foreignUnitObj, 0, alphaOtherUnitSpec)); err != nil {
				t.Fatalf("create alpha/other-0: %v", err)
			}
			if _, err := betaObjs.Create(ctx, ctrlAdmin, controller.BuildSpecEnvelope(betaUnitObj, 0, betaOtherUnitSpec)); err != nil {
				t.Fatalf("create beta/beta-0: %v", err)
			}
			secretSpec := lkal.Record{Fields: []lkal.Field{
				{Key: "data", Value: lkal.Record{Fields: []lkal.Field{{Key: "token", Value: lkal.String("do-not-read")}}}},
			}}
			if _, err := alphaObjs.Create(ctx, ctrlAdmin, controller.BuildSpecEnvelope(secretObj, 0, secretSpec)); err != nil {
				t.Fatalf("create unreferenced secret: %v", err)
			}
			recordSnapshot(alphaView, "alpha", secretObj)
			recordSnapshot(alphaView, "alpha", foreignUnitObj)
			recordSnapshot(betaView, "beta", betaUnitObj)
		}

		nReg := liveness.NewRegistryWithClock(root, clk)
		rec, err := nReg.Register(ctx, "node-0", []string{"rack-0"}, 100)
		if err != nil {
			t.Fatalf("register node-0: %v", err)
		}
		if out, err := nReg.SetReady(ctx, rec, 200); err != nil || out != liveness.Committed {
			t.Fatalf("SetReady(node-0): (%v, %v)", out, err)
		}

		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		wlSpec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 1,
			Template: singleContainerTpl("ghcr.io/example/web:v1"),
		})
		if err != nil {
			t.Fatalf("encode web workload: %v", err)
		}
		if _, err := alphaObjs.Create(ctx, ctrlAdmin, controller.BuildSpecEnvelope(wlObj, 0, wlSpec)); err != nil {
			t.Fatalf("create web workload: %v", err)
		}

		var (
			rejections        atomic.Int64
			backendOutOfScope atomic.Int64
			baseBackend       = controller.NewObjectsBackend(tenants, nReg, nodehealth.NewRegistryWithClock(root, clk))
			isProtectedTarget = func(tn string, obj keyspace.Object) bool {
				return tn == "beta" || obj == secretObj || obj == foreignUnitObj
			}
			guardedBackend = &focusedBackend{
				Backend: baseBackend,
				onGet: func(_ context.Context, tn string, obj keyspace.Object) {
					if isProtectedTarget(tn, obj) {
						backendOutOfScope.Add(1)
					}
				},
				onApply: func(_ context.Context, tn string, obj keyspace.Object, _ lkal.Record) {
					if isProtectedTarget(tn, obj) {
						backendOutOfScope.Add(1)
					}
				},
				onDelete: func(_ context.Context, tn string, obj keyspace.Object, _ int64) {
					if isProtectedTarget(tn, obj) {
						backendOutOfScope.Add(1)
					}
				},
				onPatchStatus: func(_ context.Context, tn string, obj keyspace.Object, _ []patch.Op) {
					if isProtectedTarget(tn, obj) {
						backendOutOfScope.Add(1)
					}
				},
			}
		)

		onViolation := func(_ controller.Request, _ error) {
			rejections.Add(1)
		}
		wlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:            controller.WorkloadControllerScope("alpha"),
			Principal:        ctrlWorkload,
			Backend:          guardedBackend,
			Clock:            clk,
			Rand:             sim.NewDetRand(703),
			OnScopeViolation: onViolation,
		})
		if err != nil {
			t.Fatalf("new workload client: %v", err)
		}
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:            controller.UnitPlacementControllerScope("alpha"),
			Principal:        ctrlPlacement,
			Backend:          guardedBackend,
			Clock:            clk,
			Rand:             sim.NewDetRand(704),
			OnScopeViolation: onViolation,
		})
		if err != nil {
			t.Fatalf("new placement client: %v", err)
		}

		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "alpha", "web"); err != nil {
			t.Fatalf("in-scope workload reconcile: %v", err)
		}
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "alpha", "web-0"); err != nil {
			t.Fatalf("in-scope placement reconcile: %v", err)
		}

		if _, err := alphaObjs.Get(ctx, secretObj); err == nil {
			if _, _, serr := wlClient.Get(ctx, "alpha", secretObj); !errors.Is(serr, controller.ErrOutOfScope) {
				t.Fatalf("wl Get(unreferenced secret) = %v, want ErrOutOfScope", serr)
			}
			if _, _, serr := wlClient.GetReferenced(ctx, "alpha", secretObj, wlObj); !errors.Is(serr, controller.ErrOutOfScope) {
				t.Fatalf("wl GetReferenced(unreferenced secret) = %v, want ErrOutOfScope", serr)
			}
		}
		if betaObjs != nil {
			if cur, err := betaObjs.Get(ctx, betaUnitObj); err == nil {
				if _, derr := wlClient.CheckThenDelete(ctx, "beta", betaUnitObj, &cur, func(lkal.Record) (bool, error) {
					return true, nil
				}); !errors.Is(derr, controller.ErrOutOfScope) {
					t.Fatalf("wl Delete(foreign tenant beta-0) = %v, want ErrOutOfScope", derr)
				}
			}
		}
		if cur, err := alphaObjs.Get(ctx, foreignUnitObj); err == nil {
			pRec, _ := work.EncodePlacement(work.Placement{Node: "node-0", Epoch: 9})
			badPlacementSpec := lkal.Record{Fields: []lkal.Field{{Key: "placement", Value: pRec}}}
			if _, aerr := wlClient.CheckThenApply(ctx, "alpha", foreignUnitObj, &cur, func(_ *lkal.Record) (lkal.Record, bool, error) {
				return badPlacementSpec, true, nil
			}); !errors.Is(aerr, controller.ErrOutOfScope) {
				t.Fatalf("wl Apply(spec/placement) = %v, want ErrOutOfScope", aerr)
			}
			badTemplateSpec, _ := work.EncodeUnitSpec(singleContainerUnitSpec(
				lkal.Ref{work.QualifiedWorkload, "other"},
				"ghcr.io/example/tampered:v9",
				nil,
			))
			if _, aerr := plClient.CheckThenApply(ctx, "alpha", foreignUnitObj, &cur, func(_ *lkal.Record) (lkal.Record, bool, error) {
				return badTemplateSpec, true, nil
			}); !errors.Is(aerr, controller.ErrOutOfScope) {
				t.Fatalf("pl Apply(spec/containers) = %v, want ErrOutOfScope", aerr)
			}
			if _, perr := plClient.CheckThenPatchStatus(ctx, "alpha", foreignUnitObj, &cur, func(lkal.Record) ([]patch.Op, bool, error) {
				return []patch.Op{{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum("failed")}}, true, nil
			}); !errors.Is(perr, controller.ErrOutOfScope) {
				t.Fatalf("pl PatchStatus(status/phase) = %v, want ErrOutOfScope", perr)
			}
			if _, derr := plClient.CheckThenDelete(ctx, "alpha", foreignUnitObj, &cur, func(lkal.Record) (bool, error) {
				return true, nil
			}); !errors.Is(derr, controller.ErrOutOfScope) {
				t.Fatalf("pl Delete(unit) = %v, want ErrOutOfScope", derr)
			}
		}

		if got := backendOutOfScope.Load(); got != 0 {
			t.Fatalf("out-of-scope requests reached backend: got %d, want 0", got)
		}
		if got := wlClient.ScopeViolations() + plClient.ScopeViolations(); got != rejections.Load() {
			t.Fatalf("client ScopeViolations()=%d != OnScopeViolation count=%d", got, rejections.Load())
		}
		for _, snap := range temptingKVs {
			after, _, err := snap.view.Get(ctx, snap.key, 0)
			if err != nil {
				t.Fatalf("protected object %s missing after scope checks: %v", snap.key, err)
			}
			if after.ModRev != snap.kv.ModRev || !bytes.Equal(after.Value, snap.kv.Value) {
				t.Fatalf("protected object %s mutated: ModRev %d->%d, bytes equal=%v",
					snap.key, snap.kv.ModRev, after.ModRev, bytes.Equal(after.Value, snap.kv.Value))
			}
		}
		return rejections.Load()
	}

	t.Run("TemptingObjectsRejectedAndByteIdentical", func(t *testing.T) {
		got := run(t, true)
		if got != 7 {
			t.Fatalf("expected 7 InScope rejections with tempting objects present, got %d", got)
		}
	})
	t.Run("NegativeControlWithoutTemptingObjects", func(t *testing.T) {
		got := run(t, false)
		if got != 0 {
			t.Fatalf("expected 0 InScope rejections without tempting objects, got %d", got)
		}
	})
}

func TestControllerContentionStatusRace(t *testing.T) {
	run := func(t *testing.T, injectInterference bool) (conflicts int, liveReReads int) {
		t.Helper()
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			clk := sim.NewFakeClock(sim.DefaultEpoch)
			root := memstore.New()
			tReg := tenant.NewRegistry(root)
			if err := tReg.Register(ctx, "alpha"); err != nil {
				t.Fatalf("register tenant: %v", err)
			}
			view, err := tReg.View(ctx, "alpha")
			if err != nil {
				t.Fatalf("tenant view: %v", err)
			}
			objs := resource.NewObjects(view, resource.Config{
				Now:           clk.Now,
				Rand:          sim.RandReader(sim.NewDetRand(801)),
				Tenant:        "alpha",
				Schemas:       work.Schemas(),
				Authorizer:    ctrlAllowAllRefs{},
				ScopeResolver: ctrlScopeResolver,
			})
			// Register one Ready node so ExecutePlacementReconcile emits PatchStatus only.
			nReg := liveness.NewRegistryWithClock(root, clk)
			rec, err := nReg.Register(ctx, "node-0", []string{"rack-0"}, 100)
			if err != nil {
				t.Fatalf("register node-0: %v", err)
			}
			if out, err := nReg.SetReady(ctx, rec, 200); err != nil || out != liveness.Committed {
				t.Fatalf("SetReady(node-0): (%v, %v)", out, err)
			}
			base := controller.NewObjectsBackend(map[string]controller.TenantObjects{
				"alpha": {Objects: objs, Store: view},
			}, nReg, nodehealth.NewRegistryWithClock(root, clk))

			v1 := singleContainerTpl("ghcr.io/example/web:v1")
			_, unitDoc := createWorkloadAndUnit(t, ctx, objs, work.WorkloadSpec{Replicas: 1, Template: v1}, "web-0", v1)
			uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}

			// Pre-place web-0 on node-0 so ExecutePlacementReconcile enters PatchStatus directly.
			pRec, err := work.EncodePlacement(work.Placement{Node: "node-0", Epoch: 1})
			if err != nil {
				t.Fatalf("encode placement: %v", err)
			}
			placeSpec := lkal.Record{Fields: []lkal.Field{{Key: "placement", Value: pRec}}}
			if _, err := objs.Apply(ctx, ctrlPlacement, controller.BuildSpecEnvelope(uObj, controller.EnvelopeRevision(unitDoc), placeSpec), resource.ApplyOptions{}); err != nil {
				t.Fatalf("pre-place web-0: %v", err)
			}

			var (
				getCalls      int
				patchCalls    int
				finalPatchOps []patch.Op
			)
			fb := &focusedBackend{
				Backend: base,
				onGet: func(_ context.Context, _ string, obj keyspace.Object) {
					if obj == uObj {
						getCalls++
						if getCalls > 1 {
							liveReReads++
						}
					}
				},
				onPatchStatus: func(pctx context.Context, _ string, obj keyspace.Object, _ []patch.Op) {
					if obj != uObj {
						return
					}
					patchCalls++
					if !injectInterference {
						return
					}
					cur, gerr := objs.Get(pctx, uObj)
					if gerr != nil {
						t.Errorf("interferer Get: %v", gerr)
						return
					}
					rev := controller.EnvelopeRevision(cur)
					switch patchCalls {
					case 1:
						ops := []patch.Op{
							{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(rev)},
							{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum(work.PhaseRunning)},
							{Kind: patch.OpSet, Path: "status/assignedNode", Value: lkal.String("node-0")},
							{Kind: patch.OpSet, Path: "status/restartCount", Value: lkal.Int(1)},
							{Kind: patch.OpSet, Path: "status/condition/" + work.ConditionReady, Value: lkal.Record{Fields: []lkal.Field{
								{Key: "state", Value: lkal.Enum("true")},
								{Key: "reason", Value: lkal.String("Running")},
							}}},
						}
						if _, perr := objs.PatchStatus(pctx, uObj, ops); perr != nil {
							t.Errorf("interferer wave 1 PatchStatus: %v", perr)
						}
					case 2:
						// Also set Evicted=false/Healthy so RoC re-read #2 must recompute ops and omit it.
						ops := []patch.Op{
							{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(rev)},
							{Kind: patch.OpSet, Path: "status/restartCount", Value: lkal.Int(2)},
							{Kind: patch.OpSet, Path: "status/condition/" + work.ConditionEvicted, Value: lkal.Record{Fields: []lkal.Field{
								{Key: "state", Value: lkal.Enum("false")},
								{Key: "reason", Value: lkal.String("Healthy")},
							}}},
						}
						if _, perr := objs.PatchStatus(pctx, uObj, ops); perr != nil {
							t.Errorf("interferer wave 2 PatchStatus: %v", perr)
						}
					}
				},
				afterPatch: func(obj keyspace.Object, ops []patch.Op, err error) {
					if obj != uObj {
						return
					}
					if err != nil {
						var pErr *patch.Error
						if errors.As(err, &pErr) && pErr.Kind == patch.Conflict && pErr.Path == resource.RevisionPath {
							conflicts++
						}
						return
					}
					finalPatchOps = slices.Clone(ops)
				},
			}

			client, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:       controller.UnitPlacementControllerScope("alpha"),
				Principal:   ctrlPlacement,
				Backend:     fb,
				Clock:       clk,
				Rand:        sim.NewDetRand(802),
				BaseBackoff: 5 * time.Millisecond,
				MaxBackoff:  10 * time.Millisecond,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			done := make(chan error, 1)
			go func() {
				done <- controller.ExecutePlacementReconcile(ctx, client, "alpha", "web-0")
			}()
			for range 10 {
				synctest.Wait()
				select {
				case err := <-done:
					if err != nil {
						t.Fatalf("ExecutePlacementReconcile: %v", err)
					}
					goto finished
				default:
					clk.Advance(15 * time.Millisecond)
				}
			}
			t.Fatal("ExecutePlacementReconcile did not finish")

		finished:
			gotDoc, err := objs.Get(ctx, uObj)
			if err != nil {
				t.Fatalf("get final web-0: %v", err)
			}
			gotUnit, err := controller.DecodeUnitItem(gotDoc)
			if err != nil {
				t.Fatalf("decode final web-0: %v", err)
			}
			if gotUnit.Status.Conditions[work.ConditionScheduled].State != "true" ||
				gotUnit.Status.Conditions[work.ConditionScheduled].Reason != "Placed" ||
				gotUnit.Status.Conditions[work.ConditionEvicted].State != "false" ||
				gotUnit.Status.Conditions[work.ConditionEvicted].Reason != "Healthy" {
				t.Fatalf("placement conditions not converged: %+v", gotUnit.Status.Conditions)
			}
			if injectInterference {
				if gotUnit.Status.Phase != work.PhaseRunning ||
					gotUnit.Status.AssignedNode != "node-0" ||
					gotUnit.Status.RestartCount == nil || *gotUnit.Status.RestartCount != 2 ||
					gotUnit.Status.Conditions[work.ConditionReady].State != "true" {
					t.Fatalf("lost update detected in final unit status: %+v", gotUnit.Status)
				}
				var setPaths []string
				for _, op := range finalPatchOps {
					if op.Kind == patch.OpSet {
						setPaths = append(setPaths, op.Path)
					}
				}
				if !slices.Equal(setPaths, []string{"status/condition/" + work.ConditionScheduled}) {
					t.Fatalf("winning PatchStatus did not reflect re-read state: setPaths=%v, want [status/condition/Scheduled]", setPaths)
				}
			}
		})
		return conflicts, liveReReads
	}

	t.Run("InterfererTriggersCASConflictWithoutLostUpdate", func(t *testing.T) {
		conflicts, reReads := run(t, true)
		if conflicts != 2 || reReads != 2 {
			t.Fatalf("got conflicts=%d reReads=%d, want 2 and 2", conflicts, reReads)
		}
	})
	t.Run("NegativeControlWithoutInterferer", func(t *testing.T) {
		conflicts, reReads := run(t, false)
		if conflicts != 0 || reReads != 0 {
			t.Fatalf("got conflicts=%d reReads=%d, want 0 and 0", conflicts, reReads)
		}
	})
}

func TestControllerContentionBudgetExhaustion(t *testing.T) {
	run := func(t *testing.T, conflictsToInject int) (reconciles int64, errs []error, casConflicts int, reReads int) {
		t.Helper()
		synctest.Test(t, func(t *testing.T) {
			clk := sim.NewFakeClock(sim.DefaultEpoch)
			ctx, _, objs, base := setupGapEnv(t, clk)

			v1 := singleContainerTpl("ghcr.io/example/web:v1")
			v2 := singleContainerTpl("ghcr.io/example/web:v2")
			createWorkloadAndUnit(t, ctx, objs, work.WorkloadSpec{Replicas: 1, Template: v2}, "web-0", v1)
			uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}

			var (
				injected int
				mu       sync.Mutex
				recCount atomic.Int64
			)
			fb := &focusedBackend{
				Backend: base,
				onGet: func(_ context.Context, _ string, obj keyspace.Object) {
					if obj == uObj {
						reReads++
					}
				},
				onApply: func(actx context.Context, _ string, obj keyspace.Object, _ lkal.Record) {
					if obj != uObj || injected >= conflictsToInject {
						return
					}
					cur, gerr := objs.Get(actx, uObj)
					if gerr != nil {
						t.Errorf("budget interferer Get: %v", gerr)
						return
					}
					injected++
					ops := []patch.Op{
						{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(controller.EnvelopeRevision(cur))},
						{Kind: patch.OpSet, Path: "status/restartCount", Value: lkal.Int(int64(injected))},
					}
					if _, perr := objs.PatchStatus(actx, uObj, ops); perr != nil {
						t.Errorf("budget interferer PatchStatus #%d: %v", injected, perr)
					}
				},
				afterApply: func(obj keyspace.Object, err error) {
					if obj == uObj && resource.IsTransientCASConflict(err) {
						casConflicts++
					}
				},
			}

			client, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:               controller.WorkloadControllerScope("alpha"),
				Principal:           ctrlWorkload,
				Backend:             fb,
				Clock:               clk,
				Rand:                sim.NewDetRand(901),
				MaxImmediateRetries: controller.DefaultMaxImmediateRetries,
				BaseBackoff:         5 * time.Millisecond,
				MaxBackoff:          15 * time.Millisecond,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			const requeueDelay = 30 * time.Millisecond
			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client:         client,
				Clock:          clk,
				Rand:           sim.NewDetRand(902),
				RequeueDelay:   requeueDelay,
				ResyncInterval: -1,
				Reconcile: func(rctx context.Context, key string) error {
					recCount.Add(1)
					return controller.ExecuteWorkloadReconcile(rctx, client, "alpha", key)
				},
				OnError: func(_ string, rerr error) {
					mu.Lock()
					errs = append(errs, rerr)
					mu.Unlock()
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			runCtx, cancel := context.WithCancel(ctx)
			runDone := make(chan struct{})
			go func() {
				defer close(runDone)
				_ = ctrl.Run(runCtx)
			}()
			synctest.Wait()

			ctrl.Enqueue("web")
			// Advance past all immediate RoC backoffs (max 5 * 15ms = 75ms) in 5ms steps
			// without crossing requeueDelay once reconcile 1 returns.
			for range 20 {
				synctest.Wait()
				mu.Lock()
				gotErr := len(errs) > 0
				mu.Unlock()
				if gotErr {
					break
				}
				if cur, gerr := objs.Get(ctx, uObj); gerr == nil {
					if u, derr := controller.DecodeUnitItem(cur); derr == nil && u.Spec.Containers["main"].Image == v2.Containers["main"].Image {
						break
					}
				}
				clk.Advance(5 * time.Millisecond)
			}
			synctest.Wait()

			if conflictsToInject > controller.DefaultMaxImmediateRetries {
				// Jittered first requeue delay lies in [requeueDelay/2, requeueDelay].
				beforeLower := requeueDelay/2 - time.Millisecond
				clk.Advance(beforeLower)
				synctest.Wait()
				if got := recCount.Load(); got != 1 {
					t.Fatalf("requeued before jittered RequeueDelay lower bound elapsed: reconciles=%d, want 1", got)
				}
				clk.Advance(requeueDelay - beforeLower)
				synctest.Wait()
			} else {
				// Negative control: ensure no delayed requeue happens after in-budget success.
				clk.Advance(200 * time.Millisecond)
				synctest.Wait()
			}

			cancel()
			synctest.Wait()
			<-runDone

			gotDoc, err := objs.Get(ctx, uObj)
			if err != nil {
				t.Fatalf("get final web-0: %v", err)
			}
			gotUnit, err := controller.DecodeUnitItem(gotDoc)
			if err != nil {
				t.Fatalf("decode final web-0: %v", err)
			}
			if gotUnit.Spec.Containers["main"].Image != v2.Containers["main"].Image {
				t.Fatalf("web-0 image = %q, want %q", gotUnit.Spec.Containers["main"].Image, v2.Containers["main"].Image)
			}
			reconciles = recCount.Load()
		})
		return reconciles, errs, casConflicts, reReads
	}

	t.Run("InterferenceOutlastsBudgetTriggersTimerRequeueAndConverges", func(t *testing.T) {
		wantConflicts := controller.DefaultMaxImmediateRetries + 1
		reconciles, errs, casConflicts, reReads := run(t, wantConflicts)
		if len(errs) != 1 || !errors.Is(errs[0], controller.ErrConflictBudgetExhausted) {
			t.Fatalf("OnError = %v, want single ErrConflictBudgetExhausted", errs)
		}
		if casConflicts != wantConflicts {
			t.Fatalf("casConflicts = %d, want %d", casConflicts, wantConflicts)
		}
		if reReads != controller.DefaultMaxImmediateRetries {
			t.Fatalf("live RoC re-reads = %d, want %d", reReads, controller.DefaultMaxImmediateRetries)
		}
		if reconciles != 2 {
			t.Fatalf("reconciles = %d, want 2 (exhausted + timer-requeued recovery)", reconciles)
		}
	})
	t.Run("NegativeControlWithinBudgetSucceedsWithoutRequeue", func(t *testing.T) {
		wantConflicts := controller.DefaultMaxImmediateRetries
		reconciles, errs, casConflicts, reReads := run(t, wantConflicts)
		if len(errs) != 0 {
			t.Fatalf("expected no error within budget, got %v", errs)
		}
		if casConflicts != wantConflicts {
			t.Fatalf("casConflicts = %d, want %d", casConflicts, wantConflicts)
		}
		if reReads != wantConflicts {
			t.Fatalf("live RoC re-reads = %d, want %d", reReads, wantConflicts)
		}
		if reconciles != 1 {
			t.Fatalf("reconciles = %d, want 1 (no timer requeue)", reconciles)
		}
	})
}
