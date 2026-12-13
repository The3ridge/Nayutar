package controller_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

const (
	uidWlV1 = "11111111-1111-4111-8111-111111111111"
	uidWlV2 = "22222222-2222-4222-8222-222222222222"
	uidU0   = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	uidU1   = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	uidU2   = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
)

func completedTestTemplate(image string) work.UnitTemplate {
	sg := int64(10000)
	bb := int64(1000)
	bm := int64(300000)
	br := int64(60000)
	return work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"main": {Order: 10, Image: image},
		},
		RuntimeClass:   "runc",
		Restart:        "onFailure",
		StopGraceMs:    &sg,
		BackoffBaseMs:  &bb,
		BackoffMaxMs:   &bm,
		BackoffResetMs: &br,
	}
}

func TestPureReconcileWorkloadOrphanGCAndOwnerUIDPinning(t *testing.T) {
	ownerWeb := lkal.Ref{work.QualifiedWorkload, "web"}
	ownerOther := lkal.Ref{work.QualifiedWorkload, "other"}
	tplV1 := completedTestTemplate("app:v1")
	tplV2 := completedTestTemplate("app:v2")

	t.Run("parent_absent_emits_only_deleteOrphan_for_matching_owner", func(t *testing.T) {
		u1 := work.UnitSpecFromTemplate(ownerWeb, tplV1, nil, nil)
		u1.OwnerUID = uidWlV1
		u0 := work.UnitSpecFromTemplate(ownerWeb, tplV1, nil, nil)
		// Empty ownerUid on legacy/unverified orphan must still be deleted when parent is absent.
		uOther := work.UnitSpecFromTemplate(ownerOther, tplV1, nil, nil)
		uOther.OwnerUID = uidWlV2
		uStandalone := work.UnitSpecFromTemplate(nil, tplV1, nil, nil)

		acts, err := controller.ReconcileWorkload(controller.WorkloadSnapshot{
			Tenant:       "acme",
			WorkloadName: "web",
			Workload:     nil,
			Units: []controller.UnitItem{
				{Name: "web-1", UID: uidU1, Revision: 12, Spec: u1},
				{Name: "other-0", UID: uidU2, Revision: 13, Spec: uOther},
				{Name: "standalone-0", UID: uidU2, Revision: 14, Spec: uStandalone},
				{Name: "web-0", UID: uidU0, Revision: 11, Spec: u0},
			},
		})
		if err != nil {
			t.Fatalf("ReconcileWorkload(absent): %v", err)
		}
		if len(acts) != 2 {
			t.Fatalf("len(actions) = %d, want 2: %+v", len(acts), acts)
		}
		if acts[0].Kind != controller.ActionDeleteOrphan || acts[0].Kind.String() != "deleteOrphan" ||
			acts[0].Object.Name != "web-0" || acts[0].ExpectedRev != 11 || acts[0].ExpectedUID != uidU0 {
			t.Fatalf("acts[0] = %+v, want deleteOrphan web-0 rev=11 uid=%s", acts[0], uidU0)
		}
		if acts[1].Kind != controller.ActionDeleteOrphan ||
			acts[1].Object.Name != "web-1" || acts[1].ExpectedRev != 12 || acts[1].ExpectedUID != uidU1 {
			t.Fatalf("acts[1] = %+v, want deleteOrphan web-1 rev=12 uid=%s", acts[1], uidU1)
		}
		scope := controller.WorkloadControllerScope("acme")
		for _, a := range acts {
			req := a.ToRequest()
			if req.Entrance != controller.EntranceSpec || req.Verb != controller.VerbDelete {
				t.Fatalf("ToRequest(%v) = %+v, want EntranceSpec/VerbDelete", a.Kind, req)
			}
			if err := controller.InScope(scope, req); err != nil {
				t.Fatalf("ActionDeleteOrphan out of scope: %v", err)
			}
		}
	})

	t.Run("parent_absent_zero_orphans_returns_empty", func(t *testing.T) {
		acts, err := controller.ReconcileWorkload(controller.WorkloadSnapshot{
			Tenant:       "acme",
			WorkloadName: "web",
			Workload:     nil,
		})
		if err != nil || len(acts) != 0 {
			t.Fatalf("ReconcileWorkload(absent, empty) = (%+v, %v), want empty/nil", acts, err)
		}
	})

	t.Run("present_parent_validation_fail_closed", func(t *testing.T) {
		wl := &controller.WorkloadItem{
			Name: "web", UID: "", Generation: 1, Revision: 5,
			Spec: work.WorkloadSpec{Replicas: 1, Template: tplV1},
		}
		if _, err := controller.ReconcileWorkload(controller.WorkloadSnapshot{
			Tenant: "acme", WorkloadName: "web", Workload: wl,
		}); err == nil {
			t.Fatal("expected error for empty Workload.UID")
		}
		wlMismatch := &controller.WorkloadItem{
			Name: "other", UID: uidWlV1, Generation: 1, Revision: 5,
			Spec: work.WorkloadSpec{Replicas: 1, Template: tplV1},
		}
		if _, err := controller.ReconcileWorkload(controller.WorkloadSnapshot{
			Tenant: "acme", WorkloadName: "web", Workload: wlMismatch,
		}); err == nil {
			t.Fatal("expected error for Workload.Name != WorkloadName")
		}
	})

	t.Run("same_name_recreation_never_adopts_stale_uid_and_suppresses_create_until_deleted", func(t *testing.T) {
		stale0 := work.UnitSpecFromTemplate(ownerWeb, tplV1, nil, nil)
		stale0.OwnerUID = uidWlV1
		staleExtra := work.UnitSpecFromTemplate(ownerWeb, tplV1, nil, nil)
		staleExtra.OwnerUID = "" // unverified empty ownerUid is also stale

		wlNew := &controller.WorkloadItem{
			Name:       "web",
			UID:        uidWlV2,
			Generation: 1,
			Revision:   20,
			Spec:       work.WorkloadSpec{Replicas: 2, Template: tplV2},
		}
		units := []controller.UnitItem{
			{
				Name: "web-0", UID: uidU0, Revision: 10, Spec: stale0,
				Status: work.UnitStatus{Phase: work.PhaseRunning}, HasStatus: true,
			},
			{
				Name: "web-extra", UID: uidU1, Revision: 11, Spec: staleExtra,
				Status: work.UnitStatus{Phase: work.PhaseRunning}, HasStatus: true,
			},
		}
		acts, err := controller.ReconcileWorkload(controller.WorkloadSnapshot{
			Tenant:       "acme",
			WorkloadName: "web",
			Workload:     wlNew,
			Units:        units,
		})
		if err != nil {
			t.Fatalf("ReconcileWorkload: %v", err)
		}

		// Expect: Apply(web-1 with ownerUid=U2), DeleteOrphan(web-0), DeleteOrphan(web-extra), UpdateStatus(current=0, ready=0).
		// Must NOT emit Apply or ApplyExact for web-0 while stale web-0 still exists.
		var kinds []string
		for _, a := range acts {
			kinds = append(kinds, a.Kind.String()+":"+a.Object.Name)
			if a.Object.Name == "web-0" && (a.Kind == controller.ActionApply || a.Kind == controller.ActionApplyExact) {
				t.Fatalf("must not apply/adopt stale web-0: %+v", a)
			}
			if a.Kind == controller.ActionApply && a.Object.Name == "web-1" {
				dec, derr := work.DecodeUnitSpec(*a.Spec)
				if derr != nil {
					t.Fatalf("DecodeUnitSpec(apply web-1): %v", derr)
				}
				if dec.OwnerUID != uidWlV2 {
					t.Fatalf("web-1 applied ownerUid = %q, want %q", dec.OwnerUID, uidWlV2)
				}
			}
			if a.Kind == controller.ActionUpdateStatus {
				st, serr := work.DecodeWorkloadStatus(*a.Status)
				if serr != nil {
					t.Fatalf("DecodeWorkloadStatus: %v", serr)
				}
				if st.CurrentUnits != 0 || st.ReadyUnits != 0 {
					t.Fatalf("stale units counted in status: current=%d ready=%d, want 0/0", st.CurrentUnits, st.ReadyUnits)
				}
			}
		}
		want := []string{"apply:web-1", "deleteOrphan:web-0", "deleteOrphan:web-extra", "updateStatus:web"}
		if !slices.Equal(kinds, want) {
			t.Fatalf("actions = %v, want %v", kinds, want)
		}

		// Check WorkloadSpecRank strictly decreases as stale orphans are deleted and new unit is created.
		desired := controller.DesiredWorkload{Name: "web", UID: uidWlV2, Generation: 1, Spec: wlNew.Spec}
		r0 := controller.WorkloadSpecRank(desired, units)
		// absentDesired=2 (web-0, web-1) + stale=2 (web-0, web-extra) => 2*(2+2) = 8
		if r0 != 8 {
			t.Fatalf("initial WorkloadSpecRank = %d, want 8", r0)
		}
		// Delete stale web-0 => absent=2, stale=1 => rank=6
		r1 := controller.WorkloadSpecRank(desired, units[1:])
		if r1 != 6 || r1 >= r0 {
			t.Fatalf("rank after deleting stale web-0 = %d, want 6 (< %d)", r1, r0)
		}
		// AbsentWorkloadSpecRank and ProjectedAbsentWorkloadMatched
		if ar := controller.AbsentWorkloadSpecRank("web", units); ar != 4 {
			t.Fatalf("AbsentWorkloadSpecRank = %d, want 4", ar)
		}
		if controller.ProjectedAbsentWorkloadMatched("web", units) {
			t.Fatal("ProjectedAbsentWorkloadMatched unexpectedly true with 2 orphans")
		}
		if !controller.ProjectedAbsentWorkloadMatched("web", nil) {
			t.Fatal("ProjectedAbsentWorkloadMatched unexpectedly false with 0 orphans")
		}
	})
}

func TestExecuteWorkloadReconcileAbsentParentAndUIDPinnedDelete(t *testing.T) {
	ctx := context.Background()

	t.Run("delete_parent_collects_orphans_including_uncompleted_and_spares_foreign", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 7001)
		wlCreated, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 2, "app:v1", nil))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		wlUID := controller.EnvelopeUID(wlCreated)
		if wlUID == "" {
			t.Fatal("created workload missing meta/uid")
		}

		// Also create a standalone unit and another workload's unit.
		otherWl, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("other", 1, "other:v1", nil))
		if err != nil {
			t.Fatalf("create other workload: %v", err)
		}
		standaloneSpec, err := work.EncodeUnitSpec(work.UnitSpec{
			Containers: map[string]work.ContainerSpec{"main": {Order: 10, Image: "solo:v1"}},
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec(standalone): %v", err)
		}
		standaloneObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "solo-0"}
		if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(standaloneObj, 0, standaloneSpec)); err != nil {
			t.Fatalf("create standalone unit: %v", err)
		}

		wlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
			t.Fatalf("reconcile web: %v", err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "other"); err != nil {
			t.Fatalf("reconcile other: %v", err)
		}

		// Seed an uncompleted orphan unit owned by "web" directly in the store
		// (omitting schema defaults: runtimeClass, restart, stopGraceMs, backoff*, and devices/gpu0/count).
		uncompObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-uncompleted"}
		gpuFile, err := lkal.Parse("gpu.lkal", []byte("@lkal \"0.1\"\ngpu0 { class = \"gpu\", container = \"main\" }\n"))
		if err != nil {
			t.Fatalf("parse uncompleted devices: %v", err)
		}
		uncompSpec, err := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "web"},
			OwnerUID:   wlUID,
			Containers: map[string]work.ContainerSpec{"main": {Order: 10, Image: "app:v1"}},
			Devices:    gpuFile.Data(),
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec(uncompleted): %v", err)
		}
		storedUncomp, err := envelope.Create(controller.BuildSpecEnvelope(uncompObj, 0, uncompSpec), uidU2)
		if err != nil {
			t.Fatalf("envelope.Create(uncompleted): %v", err)
		}
		rawUncomp, err := resource.Encode(storedUncomp)
		if err != nil {
			t.Fatalf("resource.Encode(uncompleted): %v", err)
		}
		uncompKey, err := (keyspace.Key{Family: keyspace.FamilyObject, Tenant: "acme", Object: uncompObj}).Encode()
		if err != nil {
			t.Fatalf("key.Encode(uncompleted): %v", err)
		}
		if ok, _, err := tc.root.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: uncompKey, Value: rawUncomp}}); err != nil || !ok {
			t.Fatalf("seed raw uncompleted unit: ok=%v err=%v", ok, err)
		}
		seededDoc, err := tc.objects.Get(ctx, uncompObj)
		if err != nil {
			t.Fatalf("Get(web-uncompleted): %v", err)
		}
		seededItem, err := controller.DecodeUnitItem(seededDoc)
		if err != nil {
			t.Fatalf("DecodeUnitItem(web-uncompleted): %v", err)
		}
		if err := controller.CheckUnitTemplateCompleted(seededItem.Spec.UnitTemplate()); !errors.Is(err, controller.ErrUncompletedDocument) {
			t.Fatalf("CheckUnitTemplateCompleted(web-uncompleted) = %v, want ErrUncompletedDocument", err)
		}
		// While parent "web" is still live, the uncompleted owned unit triggers the ADR 0102 guard.
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); !errors.Is(err, controller.ErrUncompletedDocument) {
			t.Fatalf("ExecuteWorkloadReconcile(live web with uncompleted unit) = %v, want ErrUncompletedDocument", err)
		}

		// Delete parent workload "web".
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		if err := tc.objects.Delete(ctx, wlObj, 0); err != nil {
			t.Fatalf("delete workload web: %v", err)
		}

		// Reconciling deleted "web" must collect completed web-0, web-1 AND uncompleted web-uncompleted
		// while leaving solo-0 and other-0 intact.
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
			t.Fatalf("ExecuteWorkloadReconcile(deleted web): %v", err)
		}
		for _, gone := range []string{"web-0", "web-1", "web-uncompleted"} {
			_, gerr := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: gone})
			if !errors.Is(gerr, resource.ErrNotFound) {
				t.Fatalf("orphan unit %s still exists (err=%v)", gone, gerr)
			}
		}
		for _, kept := range []string{"solo-0", "other-0"} {
			if _, gerr := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: kept}); gerr != nil {
				t.Fatalf("non-orphan unit %s missing (err=%v)", kept, gerr)
			}
		}
		_ = otherWl
	})

	t.Run("cas_conflict_during_orphan_delete_aborts_if_recreated_with_new_uid", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tc := newTestCluster(t, "acme", 7002)
			wl1, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil))
			if err != nil {
				t.Fatalf("create wl1: %v", err)
			}
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: tc.backend, Rand: tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}
			if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
				t.Fatalf("reconcile wl1: %v", err)
			}
			wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
			u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
			u0Old, err := tc.objects.Get(ctx, u0Obj)
			if err != nil {
				t.Fatalf("get u0Old: %v", err)
			}
			oldUnitUID := controller.EnvelopeUID(u0Old)

			// Delete parent workload web.
			if err := tc.objects.Delete(ctx, wlObj, 0); err != nil {
				t.Fatalf("delete wl1: %v", err)
			}

			// Intercept first Delete on web-0: replace web + web-0 with a brand-new UID incarnation and return CAS conflict.
			var newUnitUID string
			var deleteCalls int
			fb := &faultBackend{
				Backend: tc.backend,
				onDelete: func(call int, callCtx context.Context, tn string, obj keyspace.Object, rev int64) error {
					deleteCalls++
					if call == 1 && obj == u0Obj {
						// Simulate another worker deleting old web-0 and recreating web + web-0 with a new UID.
						if derr := tc.objects.Delete(callCtx, u0Obj, 0); derr != nil {
							return derr
						}
						wl2, cerr := tc.objects.Create(callCtx, pAdmin, makeWorkloadEnv("web", 1, "app:v2", nil))
						if cerr != nil {
							return cerr
						}
						wl2UID := controller.EnvelopeUID(wl2)
						u2Spec := work.UnitSpecFromTemplate(lkal.Ref{work.QualifiedWorkload, "web"}, completedTestTemplate("app:v2"), nil, nil)
						u2Spec.OwnerUID = wl2UID
						u2SpecRec, eerr := work.EncodeUnitSpec(u2Spec)
						if eerr != nil {
							return eerr
						}
						res, aerr := tc.objects.Apply(callCtx, pWorkload, controller.BuildSpecEnvelope(u0Obj, 0, u2SpecRec), resource.ApplyOptions{CreateOnly: true})
						if aerr != nil {
							return aerr
						}
						newUnitUID = controller.EnvelopeUID(res.Object)
						return &envelope.Error{Kind: envelope.ErrConflict, Path: resource.RevisionPath, Detail: "revision mismatch"}
					}
					return tc.backend.Delete(callCtx, tn, obj, rev)
				},
			}
			raceClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Rand: tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient(race): %v", err)
			}

			if err := controller.ExecuteWorkloadReconcile(ctx, raceClient, "acme", "web"); err != nil {
				t.Fatalf("ExecuteWorkloadReconcile(race): %v", err)
			}
			if deleteCalls != 1 {
				t.Fatalf("deleteCalls = %d, want 1 (must not retry delete against new UID)", deleteCalls)
			}
			u0Now, err := tc.objects.Get(ctx, u0Obj)
			if err != nil {
				t.Fatalf("new web-0 was wrongly deleted! err=%v", err)
			}
			if gotUID := controller.EnvelopeUID(u0Now); gotUID != newUnitUID || gotUID == oldUnitUID {
				t.Fatalf("web-0 UID = %q, want new %q (old %q)", gotUID, newUnitUID, oldUnitUID)
			}
			_ = wl1
		})
	})

	t.Run("k502_during_orphan_delete_aborts_if_recreated_with_new_uid", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 7003)
		if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil)); err != nil {
			t.Fatalf("create wl1: %v", err)
		}
		wlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: tc.backend, Clock: tc.clock, Rand: tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
			t.Fatalf("reconcile wl1: %v", err)
		}
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
		u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
		if err := tc.objects.Delete(ctx, wlObj, 0); err != nil {
			t.Fatalf("delete wl1: %v", err)
		}

		var newUnitUID string
		var deleteCalls int
		fb := &faultBackend{
			Backend: tc.backend,
			onDelete: func(call int, callCtx context.Context, tn string, obj keyspace.Object, rev int64) error {
				deleteCalls++
				if call == 1 && obj == u0Obj {
					if derr := tc.objects.Delete(callCtx, u0Obj, 0); derr != nil {
						return derr
					}
					wl2, cerr := tc.objects.Create(callCtx, pAdmin, makeWorkloadEnv("web", 1, "app:v2", nil))
					if cerr != nil {
						return cerr
					}
					u2Spec := work.UnitSpecFromTemplate(lkal.Ref{work.QualifiedWorkload, "web"}, completedTestTemplate("app:v2"), nil, nil)
					u2Spec.OwnerUID = controller.EnvelopeUID(wl2)
					u2SpecRec, eerr := work.EncodeUnitSpec(u2Spec)
					if eerr != nil {
						return eerr
					}
					res, aerr := tc.objects.Apply(callCtx, pWorkload, controller.BuildSpecEnvelope(u0Obj, 0, u2SpecRec), resource.ApplyOptions{CreateOnly: true})
					if aerr != nil {
						return aerr
					}
					newUnitUID = controller.EnvelopeUID(res.Object)
					return &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "simulated K502"}
				}
				return tc.backend.Delete(callCtx, tn, obj, rev)
			},
		}
		raceClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: tc.clock, Rand: tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient(k502): %v", err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, raceClient, "acme", "web"); err != nil {
			t.Fatalf("ExecuteWorkloadReconcile(k502): %v", err)
		}
		if deleteCalls != 1 {
			t.Fatalf("deleteCalls = %d, want 1", deleteCalls)
		}
		u0Now, err := tc.objects.Get(ctx, u0Obj)
		if err != nil || controller.EnvelopeUID(u0Now) != newUnitUID {
			t.Fatalf("new web-0 corrupted after K502: uid=%q want=%q err=%v", controller.EnvelopeUID(u0Now), newUnitUID, err)
		}
	})

	t.Run("concurrent_placement_update_retries_and_deletes_same_uid_orphan", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tc := newTestCluster(t, "acme", 7004)
			if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil)); err != nil {
				t.Fatalf("create wl: %v", err)
			}
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: tc.backend, Rand: tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}
			if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "web"); err != nil {
				t.Fatalf("reconcile wl: %v", err)
			}
			wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
			u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
			if err := tc.objects.Delete(ctx, wlObj, 0); err != nil {
				t.Fatalf("delete wl: %v", err)
			}

			var deleteCalls int
			fb := &faultBackend{
				Backend: tc.backend,
				onDelete: func(call int, callCtx context.Context, tn string, obj keyspace.Object, rev int64) error {
					deleteCalls++
					if call == 1 && obj == u0Obj {
						// Simulate unit-placement writing spec/placement concurrently, bumping ModRev while keeping same UID.
						pRec, perr := work.EncodePlacement(work.Placement{Node: "node-a", Epoch: 1})
						if perr != nil {
							return perr
						}
						pSpec := lkal.Record{Fields: []lkal.Field{{Key: "placement", Value: pRec}}}
						if _, aerr := tc.objects.Apply(callCtx, pPlacement, controller.BuildSpecEnvelope(u0Obj, rev, pSpec), resource.ApplyOptions{}); aerr != nil {
							return aerr
						}
					}
					return tc.backend.Delete(callCtx, tn, obj, rev)
				},
			}
			retryClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Rand: tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient(retry): %v", err)
			}
			if err := controller.ExecuteWorkloadReconcile(ctx, retryClient, "acme", "web"); err != nil {
				t.Fatalf("ExecuteWorkloadReconcile(placement race): %v", err)
			}
			if deleteCalls != 2 {
				t.Fatalf("deleteCalls = %d, want 2 (conflict + retry)", deleteCalls)
			}
			if _, err := tc.objects.Get(ctx, u0Obj); !errors.Is(err, resource.ErrNotFound) {
				t.Fatalf("orphan web-0 still exists after retry (err=%v)", err)
			}
		})
	})

	t.Run("checkThenDelete_rejects_empty_uid_fail_closed", func(t *testing.T) {
		tc := newTestCluster(t, "acme", 7005)
		u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
		badDoc := controller.BuildSpecEnvelope(u0Obj, 5, lkal.Record{Fields: []lkal.Field{
			{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
				{Key: "main", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "order", Value: lkal.Int(10)},
					{Key: "image", Value: lkal.String("app:v1")},
				}}},
			}}},
		}})
		var deleteCalls int
		fb := &faultBackend{
			Backend: tc.backend,
			onDelete: func(int, context.Context, string, keyspace.Object, int64) error {
				deleteCalls++
				return nil
			},
		}
		cl, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: tc.clock, Rand: tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}
		deleted, err := cl.CheckThenDelete(ctx, "acme", u0Obj, &badDoc, func(lkal.Record) (bool, error) {
			return true, nil
		})
		if err == nil || deleted || deleteCalls != 0 {
			t.Fatalf("CheckThenDelete(empty UID) = (deleted=%v calls=%d err=%v), want false/0/ErrCorrupt", deleted, deleteCalls, err)
		}
		if !errors.Is(err, resource.ErrCorrupt) {
			t.Fatalf("error = %v, want resource.ErrCorrupt", err)
		}
	})
}

type orphanParentFenceTestBackend struct {
	controller.Backend
	wlObj                keyspace.Object
	overrideWl           *lkal.Record
	useOverride          bool
	onGetWl              func(ctx context.Context)
	staleLinearizableRev store.Rev
}

func (b *orphanParentFenceTestBackend) GetLinearizable(ctx context.Context, tenantName string, obj keyspace.Object, minRev store.Rev) (lkal.Record, bool, store.Rev, error) {
	if obj == b.wlObj && b.staleLinearizableRev > 0 {
		return lkal.Record{}, false, b.staleLinearizableRev, nil
	}
	return b.Backend.GetLinearizable(ctx, tenantName, obj, minRev)
}

func (b *orphanParentFenceTestBackend) Get(ctx context.Context, tenantName string, obj keyspace.Object) (lkal.Record, bool, error) {
	if obj == b.wlObj {
		if b.onGetWl != nil {
			fn := b.onGetWl
			b.onGetWl = nil
			doc, exists, err := b.Backend.Get(ctx, tenantName, obj)
			fn(ctx)
			return doc, exists, err
		}
		if b.useOverride {
			if b.overrideWl == nil {
				return lkal.Record{}, false, nil
			}
			return *b.overrideWl, true, nil
		}
	}
	return b.Backend.Get(ctx, tenantName, obj)
}

func TestADR0132_OrphanGCParentSideFence(t *testing.T) {
	t.Run("linearizable_get_list_toctou_absent_to_created_spares_live_unit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			tc := newTestCluster(t, "acme", 9200)
			wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
			u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}

			var wlUID string
			sb := &orphanParentFenceTestBackend{
				Backend: tc.backend,
				wlObj:   wlObj,
				onGetWl: func(callCtx context.Context) {
					wlDoc, err := tc.objects.Create(callCtx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil))
					if err != nil {
						t.Errorf("create wl: %v", err)
						return
					}
					wlUID = controller.EnvelopeUID(wlDoc)
					uSpec := work.UnitSpecFromTemplate(lkal.Ref{work.QualifiedWorkload, "web"}, completedTestTemplate("app:v1"), nil, nil)
					uSpec.OwnerUID = wlUID
					uSpecRec, err := work.EncodeUnitSpec(uSpec)
					if err != nil {
						t.Errorf("encode unit spec: %v", err)
						return
					}
					if _, err := tc.objects.Apply(callCtx, pWorkload, controller.BuildSpecEnvelope(u0Obj, 0, uSpecRec), resource.ApplyOptions{CreateOnly: true}); err != nil {
						t.Errorf("create web-0: %v", err)
					}
				},
			}
			cl, err := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: sb, Rand: tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}
			if err := controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web"); err != nil {
				t.Fatalf("ExecuteWorkloadReconcile: %v", err)
			}
			if _, gerr := tc.objects.Get(ctx, u0Obj); errors.Is(gerr, resource.ErrNotFound) {
				t.Fatalf("live non-orphan unit web-0 (parent web UID=%s) was deleted due to Get/List TOCTOU", wlUID)
			}
		})
	})

	t.Run("linearizable_get_list_toctou_incarnation_replace_spares_live_unit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			tc := newTestCluster(t, "acme", 9201)
			wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
			u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}

			wl1Doc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil))
			if err != nil {
				t.Fatalf("create wl1: %v", err)
			}
			var wl2UID string
			sb := &orphanParentFenceTestBackend{
				Backend: tc.backend,
				wlObj:   wlObj,
				onGetWl: func(callCtx context.Context) {
					if err := tc.objects.Delete(callCtx, wlObj, 0); err != nil {
						t.Errorf("delete wl1: %v", err)
						return
					}
					wl2Doc, err := tc.objects.Create(callCtx, pAdmin, makeWorkloadEnv("web", 1, "app:v2", nil))
					if err != nil {
						t.Errorf("create wl2: %v", err)
						return
					}
					wl2UID = controller.EnvelopeUID(wl2Doc)
					uSpec := work.UnitSpecFromTemplate(lkal.Ref{work.QualifiedWorkload, "web"}, completedTestTemplate("app:v2"), nil, nil)
					uSpec.OwnerUID = wl2UID
					uSpecRec, err := work.EncodeUnitSpec(uSpec)
					if err != nil {
						t.Errorf("encode unit spec: %v", err)
						return
					}
					if _, err := tc.objects.Apply(callCtx, pWorkload, controller.BuildSpecEnvelope(u0Obj, 0, uSpecRec), resource.ApplyOptions{CreateOnly: true}); err != nil {
						t.Errorf("create web-0(U2): %v", err)
					}
				},
			}
			cl, err := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: sb, Rand: tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}
			_ = controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web")
			if _, gerr := tc.objects.Get(ctx, u0Obj); errors.Is(gerr, resource.ErrNotFound) {
				t.Fatalf("live unit web-0(ownerUid=%s) deleted due to Get/List TOCTOU while Get saw old U1=%s", wl2UID, controller.EnvelopeUID(wl1Doc))
			}
		})
	})

	t.Run("stale_workload_cache_absent_spares_live_unit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			tc := newTestCluster(t, "acme", 9202)
			wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
			u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}

			wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil))
			if err != nil {
				t.Fatalf("create wl: %v", err)
			}
			wlUID := controller.EnvelopeUID(wlDoc)
			uSpec := work.UnitSpecFromTemplate(lkal.Ref{work.QualifiedWorkload, "web"}, completedTestTemplate("app:v1"), nil, nil)
			uSpec.OwnerUID = wlUID
			uSpecRec, err := work.EncodeUnitSpec(uSpec)
			if err != nil {
				t.Fatalf("encode unit spec: %v", err)
			}
			if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(u0Obj, 0, uSpecRec), resource.ApplyOptions{CreateOnly: true}); err != nil {
				t.Fatalf("create web-0: %v", err)
			}

			sb := &orphanParentFenceTestBackend{Backend: tc.backend, wlObj: wlObj, overrideWl: nil, useOverride: true}
			cl, err := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: sb, Rand: tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}
			_ = controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web")
			if _, gerr := tc.objects.Get(ctx, u0Obj); errors.Is(gerr, resource.ErrNotFound) {
				t.Fatalf("live non-orphan unit web-0 (parent web UID=%s) deleted due to stale absent workload cache", wlUID)
			}
		})
	})

	t.Run("stale_workload_cache_old_incarnation_spares_new_live_unit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			tc := newTestCluster(t, "acme", 9203)
			wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
			u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}

			wl1Doc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil))
			if err != nil {
				t.Fatalf("create wl1: %v", err)
			}
			if err := tc.objects.Delete(ctx, wlObj, 0); err != nil {
				t.Fatalf("delete wl1: %v", err)
			}
			wl2Doc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v2", nil))
			if err != nil {
				t.Fatalf("create wl2: %v", err)
			}
			wl2UID := controller.EnvelopeUID(wl2Doc)
			u2Spec := work.UnitSpecFromTemplate(lkal.Ref{work.QualifiedWorkload, "web"}, completedTestTemplate("app:v2"), nil, nil)
			u2Spec.OwnerUID = wl2UID
			u2SpecRec, err := work.EncodeUnitSpec(u2Spec)
			if err != nil {
				t.Fatalf("encode unit spec: %v", err)
			}
			if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(u0Obj, 0, u2SpecRec), resource.ApplyOptions{CreateOnly: true}); err != nil {
				t.Fatalf("create web-0(U2): %v", err)
			}

			sb := &orphanParentFenceTestBackend{Backend: tc.backend, wlObj: wlObj, overrideWl: &wl1Doc, useOverride: true}
			cl, err := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: sb, Rand: tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}
			_ = controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web")
			if _, gerr := tc.objects.Get(ctx, u0Obj); errors.Is(gerr, resource.ErrNotFound) {
				t.Fatalf("live web-0(ownerUid=%s) deleted due to stale workload cache U1=%s", wl2UID, controller.EnvelopeUID(wl1Doc))
			}
		})
	})

	t.Run("stale_linearizable_backend_below_minRev_fails_closed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			tc := newTestCluster(t, "acme", 9204)
			wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
			u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}

			wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil))
			if err != nil {
				t.Fatalf("create wl: %v", err)
			}
			uSpec := work.UnitSpecFromTemplate(lkal.Ref{work.QualifiedWorkload, "web"}, completedTestTemplate("app:v1"), nil, nil)
			uSpec.OwnerUID = controller.EnvelopeUID(wlDoc)
			uSpecRec, err := work.EncodeUnitSpec(uSpec)
			if err != nil {
				t.Fatalf("encode unit spec: %v", err)
			}
			if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(u0Obj, 0, uSpecRec), resource.ApplyOptions{CreateOnly: true}); err != nil {
				t.Fatalf("create web-0: %v", err)
			}

			sb := &orphanParentFenceTestBackend{
				Backend:              tc.backend,
				wlObj:                wlObj,
				overrideWl:           nil,
				useOverride:          true,
				staleLinearizableRev: 1,
			}
			cl, err := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: sb, Rand: tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}
			err = controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web")
			if !errors.Is(err, resource.ErrReadFailed) || !controller.ShouldRequeueError(err) {
				t.Fatalf("ExecuteWorkloadReconcile(stale linearizable rev) = %v, want requeuable ErrReadFailed", err)
			}
			if _, gerr := tc.objects.Get(ctx, u0Obj); gerr != nil {
				t.Fatalf("live web-0 deleted despite stale linearizable rev: %v", gerr)
			}
		})
	})
}

type recomputeFenceSpyBackend struct {
	controller.Backend
	wlObj                keyspace.Object
	events               []string
	deleteCalls          int
	applyExactCalls      int
	linMinRevs           []store.Rev
	linObservedRevs      []store.Rev
	linObservedExists    []bool
	staleAbsentGet       bool
	staleLinearizableRev store.Rev
	onDelete             func(call int, ctx context.Context, tenantName string, obj keyspace.Object, rev int64) error
	onApplyExact         func(call int, ctx context.Context, tenantName string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error)
}

func (b *recomputeFenceSpyBackend) List(ctx context.Context, tenantName, group, kind string, opts resource.ListOptions) (resource.ListResult, error) {
	if group == work.GroupWork && kind == work.KindUnit {
		b.events = append(b.events, "list_units")
	}
	return b.Backend.List(ctx, tenantName, group, kind, opts)
}

func (b *recomputeFenceSpyBackend) Get(ctx context.Context, tenantName string, obj keyspace.Object) (lkal.Record, bool, error) {
	if obj == b.wlObj {
		b.events = append(b.events, "get_wl")
		if b.staleAbsentGet {
			return lkal.Record{}, false, nil
		}
	}
	return b.Backend.Get(ctx, tenantName, obj)
}

func (b *recomputeFenceSpyBackend) GetLinearizable(ctx context.Context, tenantName string, obj keyspace.Object, minRev store.Rev) (lkal.Record, bool, store.Rev, error) {
	if obj == b.wlObj {
		b.events = append(b.events, "get_lin_wl")
		b.linMinRevs = append(b.linMinRevs, minRev)
		if b.staleLinearizableRev > 0 {
			b.linObservedRevs = append(b.linObservedRevs, b.staleLinearizableRev)
			b.linObservedExists = append(b.linObservedExists, false)
			return lkal.Record{}, false, b.staleLinearizableRev, nil
		}
		doc, exists, rev, err := b.Backend.GetLinearizable(ctx, tenantName, obj, minRev)
		b.linObservedRevs = append(b.linObservedRevs, rev)
		b.linObservedExists = append(b.linObservedExists, exists)
		return doc, exists, rev, err
	}
	return b.Backend.GetLinearizable(ctx, tenantName, obj, minRev)
}

func (b *recomputeFenceSpyBackend) Delete(ctx context.Context, tenantName string, obj keyspace.Object, rev int64) error {
	b.deleteCalls++
	b.events = append(b.events, "delete")
	if b.onDelete != nil {
		return b.onDelete(b.deleteCalls, ctx, tenantName, obj, rev)
	}
	return b.Backend.Delete(ctx, tenantName, obj, rev)
}

func (b *recomputeFenceSpyBackend) ApplyExact(ctx context.Context, tenantName string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.applyExactCalls++
	b.events = append(b.events, "apply_exact")
	if b.onApplyExact != nil {
		return b.onApplyExact(b.applyExactCalls, ctx, tenantName, p, decl, opts)
	}
	return b.Backend.ApplyExact(ctx, tenantName, p, decl, opts)
}

func TestADR0132_RecomputeForUnitConcurrentParentDelete(t *testing.T) {
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
	u0Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
	u1Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-1"}

	setupScaledDownWeb := func(t *testing.T, seed uint64) *testCluster {
		t.Helper()
		ctx := context.Background()
		tc := newTestCluster(t, "acme", seed)
		if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 2, "app:v1", nil)); err != nil {
			t.Fatalf("create web(2): %v", err)
		}
		baseClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: tc.backend, Rand: tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}
		if err := controller.ExecuteWorkloadReconcile(ctx, baseClient, "acme", "web"); err != nil {
			t.Fatalf("initial reconcile web: %v", err)
		}
		curWl, err := tc.objects.Get(ctx, wlObj)
		if err != nil {
			t.Fatalf("get web: %v", err)
		}
		scaleSpec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 1,
			Template: singleContainerTemplate("app:v1"),
		})
		if err != nil {
			t.Fatalf("EncodeWorkloadSpec(1): %v", err)
		}
		if _, err := tc.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(curWl), scaleSpec)); err != nil {
			t.Fatalf("scale down web to 1: %v", err)
		}
		return tc
	}

	bumpUnitPlacement := func(ctx context.Context, tc *testCluster, obj keyspace.Object, rev int64) (store.Rev, error) {
		pRec, err := work.EncodePlacement(work.Placement{Node: "node-a", Epoch: 1})
		if err != nil {
			return 0, err
		}
		pSpec := lkal.Record{Fields: []lkal.Field{{Key: "placement", Value: pRec}}}
		res, err := tc.objects.Apply(ctx, pPlacement, controller.BuildSpecEnvelope(obj, rev, pSpec), resource.ApplyOptions{})
		if err != nil {
			return 0, err
		}
		return store.Rev(controller.EnvelopeRevision(res.Object)), nil
	}

	t.Run("delete_retry_collects_only_after_linearizable_fence_observes_parent_absent", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			tc := setupScaledDownWeb(t, 9301)

			var bumpedRev store.Rev
			spy := &recomputeFenceSpyBackend{Backend: tc.backend, wlObj: wlObj}
			spy.onDelete = func(call int, callCtx context.Context, tn string, obj keyspace.Object, rev int64) error {
				if call == 1 && obj == u1Obj {
					var err error
					bumpedRev, err = bumpUnitPlacement(callCtx, tc, u1Obj, rev)
					if err != nil {
						return err
					}
					if err := tc.objects.Delete(callCtx, wlObj, 0); err != nil {
						return err
					}
				}
				return tc.backend.Delete(callCtx, tn, obj, rev)
			}
			cl, err := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: spy, Rand: tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			err = controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web")
			// Trailing status update against the concurrently deleted parent returns ErrNotFound.
			if err != nil && !errors.Is(err, resource.ErrNotFound) {
				t.Fatalf("ExecuteWorkloadReconcile = %v, want nil or ErrNotFound from status write", err)
			}
			if spy.deleteCalls != 2 {
				t.Fatalf("deleteCalls = %d, want 2 (CAS conflict + linearizable-fenced retry)", spy.deleteCalls)
			}
			if len(spy.linMinRevs) != 1 || spy.linMinRevs[0] < bumpedRev {
				t.Fatalf("GetLinearizable minRevs = %v, want single call with minRev >= %d", spy.linMinRevs, bumpedRev)
			}
			if spy.linObservedExists[0] || spy.linObservedRevs[0] < spy.linMinRevs[0] {
				t.Fatalf("GetLinearizable observed (exists=%v rev=%d), want (false, >= %d)", spy.linObservedExists[0], spy.linObservedRevs[0], spy.linMinRevs[0])
			}
			// Verify List(unit) -> GetLinearizable(wl) -> retry Delete order inside recomputeForUnit.
			firstDel := slices.Index(spy.events, "delete")
			retryEvents := spy.events[firstDel+1:]
			listIdx := slices.Index(retryEvents, "list_units")
			linIdx := slices.Index(retryEvents, "get_lin_wl")
			secondDelIdx := slices.Index(retryEvents, "delete")
			if listIdx < 0 || linIdx <= listIdx || secondDelIdx <= linIdx {
				t.Fatalf("retry event order = %v, want list_units < get_lin_wl < delete", retryEvents)
			}
			if _, gerr := tc.objects.Get(ctx, u1Obj); !errors.Is(gerr, resource.ErrNotFound) {
				t.Fatalf("web-1 still exists after linearizable-fenced retry delete: err=%v", gerr)
			}
		})
	})

	t.Run("delete_retry_stale_linearizable_rev_below_minRev_spares_unit_until_fence_advances", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			tc := setupScaledDownWeb(t, 9302)

			spy := &recomputeFenceSpyBackend{Backend: tc.backend, wlObj: wlObj, staleLinearizableRev: 1}
			spy.onDelete = func(call int, callCtx context.Context, tn string, obj keyspace.Object, rev int64) error {
				if call == 1 && obj == u1Obj {
					if _, err := bumpUnitPlacement(callCtx, tc, u1Obj, rev); err != nil {
						return err
					}
					if err := tc.objects.Delete(callCtx, wlObj, 0); err != nil {
						return err
					}
				}
				return tc.backend.Delete(callCtx, tn, obj, rev)
			}
			cl, err := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: spy, Rand: tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			err = controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web")
			if !errors.Is(err, resource.ErrReadFailed) || !controller.ShouldRequeueError(err) {
				t.Fatalf("ExecuteWorkloadReconcile(stale lin rev in recomputeForUnit) = %v, want requeueable ErrReadFailed", err)
			}
			if spy.deleteCalls != 1 {
				t.Fatalf("deleteCalls = %d, want 1 (must not retry delete with rev < minRev)", spy.deleteCalls)
			}
			if _, gerr := tc.objects.Get(ctx, u1Obj); gerr != nil {
				t.Fatalf("web-1 was deleted despite stale linearizable fence: %v", gerr)
			}

			// Once linearizable reads catch up (rev >= minRev), next reconcile collects all orphans.
			spy.staleLinearizableRev = 0
			spy.onDelete = nil
			if err := controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web"); err != nil {
				t.Fatalf("ExecuteWorkloadReconcile(after fence catch-up): %v", err)
			}
			for _, u := range []keyspace.Object{u0Obj, u1Obj} {
				if _, gerr := tc.objects.Get(ctx, u); !errors.Is(gerr, resource.ErrNotFound) {
					t.Fatalf("orphan %s still exists after fence catch-up: %v", u.Name, gerr)
				}
			}
		})
	})

	t.Run("delete_retry_live_parent_never_treated_as_absent_despite_stale_get_cache", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			tc := setupScaledDownWeb(t, 9303)

			var bumpedRev store.Rev
			spy := &recomputeFenceSpyBackend{Backend: tc.backend, wlObj: wlObj}
			spy.onDelete = func(call int, callCtx context.Context, tn string, obj keyspace.Object, rev int64) error {
				if call == 1 && obj == u1Obj {
					var err error
					bumpedRev, err = bumpUnitPlacement(callCtx, tc, u1Obj, rev)
					if err != nil {
						return err
					}
					// Scale live parent back up to replicas=2 so web-1 is desired again,
					// while non-linearizable Get(wlObj) lies and reports parent absent.
					curWl, gerr := tc.objects.Get(callCtx, wlObj)
					if gerr != nil {
						return gerr
					}
					upSpec, eerr := work.EncodeWorkloadSpec(work.WorkloadSpec{
						Replicas: 2,
						Template: singleContainerTemplate("app:v1"),
					})
					if eerr != nil {
						return eerr
					}
					if _, uerr := tc.objects.Update(callCtx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(curWl), upSpec)); uerr != nil {
						return uerr
					}
					spy.staleAbsentGet = true
				}
				return tc.backend.Delete(callCtx, tn, obj, rev)
			}
			cl, err := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: spy, Rand: tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			if err := controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web"); err != nil {
				t.Fatalf("ExecuteWorkloadReconcile: %v", err)
			}
			if spy.deleteCalls != 1 {
				t.Fatalf("deleteCalls = %d, want 1 (must abort delete when linearizable fence sees live parent)", spy.deleteCalls)
			}
			if len(spy.linMinRevs) != 1 || spy.linMinRevs[0] < bumpedRev || !spy.linObservedExists[0] {
				t.Fatalf("GetLinearizable = (minRevs=%v exists=%v), want 1 call minRev>=%d exists=true", spy.linMinRevs, spy.linObservedExists, bumpedRev)
			}
			if _, gerr := tc.objects.Get(ctx, u1Obj); gerr != nil {
				t.Fatalf("live unit web-1 was wrongly deleted despite live parent: %v", gerr)
			}
		})
	})

	t.Run("apply_exact_retry_concurrent_parent_delete_aborts_without_zombie_write", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			tc := newTestCluster(t, "acme", 9304)
			if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "app:v1", nil)); err != nil {
				t.Fatalf("create web: %v", err)
			}
			baseClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: tc.backend, Rand: tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}
			if err := controller.ExecuteWorkloadReconcile(ctx, baseClient, "acme", "web"); err != nil {
				t.Fatalf("initial reconcile: %v", err)
			}
			curWl, err := tc.objects.Get(ctx, wlObj)
			if err != nil {
				t.Fatalf("get web: %v", err)
			}
			v2Spec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
				Replicas: 1,
				Template: singleContainerTemplate("app:v2"),
			})
			if err != nil {
				t.Fatalf("EncodeWorkloadSpec(v2): %v", err)
			}
			if _, err := tc.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(curWl), v2Spec)); err != nil {
				t.Fatalf("update web to v2: %v", err)
			}

			spy := &recomputeFenceSpyBackend{Backend: tc.backend, wlObj: wlObj}
			spy.onApplyExact = func(call int, callCtx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
				if call == 1 {
					if _, err := bumpUnitPlacement(callCtx, tc, u0Obj, controller.EnvelopeRevision(decl)); err != nil {
						return resource.ApplyResult{}, err
					}
					if err := tc.objects.Delete(callCtx, wlObj, 0); err != nil {
						return resource.ApplyResult{}, err
					}
				}
				return tc.backend.ApplyExact(callCtx, tn, p, decl, opts)
			}
			cl, err := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: spy, Rand: tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			err = controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web")
			if err != nil && !errors.Is(err, resource.ErrNotFound) {
				t.Fatalf("ExecuteWorkloadReconcile = %v, want nil or ErrNotFound from status write", err)
			}
			if spy.applyExactCalls != 1 {
				t.Fatalf("applyExactCalls = %d, want 1 (must abort ApplyExact retry after concurrent parent delete)", spy.applyExactCalls)
			}
			u0Doc, gerr := tc.objects.Get(ctx, u0Obj)
			if gerr != nil {
				t.Fatalf("get web-0: %v", gerr)
			}
			u0Item, derr := controller.DecodeUnitItem(u0Doc)
			if derr != nil {
				t.Fatalf("DecodeUnitItem(web-0): %v", derr)
			}
			if gotImg := u0Item.Spec.Containers["main"].Image; gotImg != "app:v1" {
				t.Fatalf("web-0 image = %q, want app:v1 (no zombie v2 update after parent delete)", gotImg)
			}
			// Next reconcile pass collects the orphaned web-0.
			spy.onApplyExact = nil
			if err := controller.ExecuteWorkloadReconcile(ctx, cl, "acme", "web"); err != nil {
				t.Fatalf("ExecuteWorkloadReconcile(collect after delete): %v", err)
			}
			if _, gerr := tc.objects.Get(ctx, u0Obj); !errors.Is(gerr, resource.ErrNotFound) {
				t.Fatalf("orphan web-0 still exists after follow-up reconcile: %v", gerr)
			}
		})
	})
}
