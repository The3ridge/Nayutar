package ownership_test

import (
	"errors"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
)

func TestModeApplyExactValueAndString(t *testing.T) {
	if ownership.ModeApplyExact != 3 {
		t.Fatalf("ModeApplyExact = %d, want 3", ownership.ModeApplyExact)
	}
	cases := []struct {
		mode ownership.Mode
		want string
	}{
		{ownership.ModeApply, "apply"},
		{ownership.ModePrune, "prune"},
		{ownership.ModeApplyExact, "applyExact"},
		{ownership.Mode(0), "invalid"},
		{ownership.Mode(99), "invalid"},
	}
	for _, tc := range cases {
		if got := tc.mode.String(); got != tc.want {
			t.Fatalf("Mode(%d).String() = %q, want %q", tc.mode, got, tc.want)
		}
	}
}

func TestSelectModeForPathFullTable(t *testing.T) {
	type expected struct {
		sel      ownership.SelectionKind
		act      ownership.ActionKind
		req      ownership.Perm
		wantK604 bool
	}
	rows := []struct {
		name       string
		sc         ownership.StateClass
		apply      expected
		prune      expected
		applyExact expected
	}{
		{
			name:       "outside_domain",
			sc:         ownership.ClassOutsideDomain,
			apply:      expected{ownership.SelectNoOp, ownership.ActionNone, ownership.PermNone, false},
			prune:      expected{ownership.SelectNoOp, ownership.ActionNone, ownership.PermNone, false},
			applyExact: expected{ownership.SelectNoOp, ownership.ActionNone, ownership.PermNone, false},
		},
		{
			name:       "converged",
			sc:         ownership.ClassConverged,
			apply:      expected{ownership.SelectNoOp, ownership.ActionNone, ownership.PermNone, false},
			prune:      expected{ownership.SelectNoOp, ownership.ActionNone, ownership.PermNone, false},
			applyExact: expected{ownership.SelectNoOp, ownership.ActionNone, ownership.PermNone, false},
		},
		{
			name:       "declared_set",
			sc:         ownership.ClassDeclaredSet,
			apply:      expected{ownership.SelectCandidate, ownership.ActionSet, ownership.PermSet | ownership.PermOwn, false},
			prune:      expected{ownership.SelectDeferred, ownership.ActionSet, ownership.PermNone, false},
			applyExact: expected{ownership.SelectCandidate, ownership.ActionSet, ownership.PermSet | ownership.PermOwn, false},
		},
		{
			name:       "declared_adopt_modified",
			sc:         ownership.ClassDeclaredAdoptModified,
			apply:      expected{ownership.SelectCandidate, ownership.ActionAdoptModified, ownership.PermOwn, false},
			prune:      expected{ownership.SelectDeferred, ownership.ActionAdoptModified, ownership.PermNone, false},
			applyExact: expected{ownership.SelectCandidate, ownership.ActionAdoptModified, ownership.PermOwn, false},
		},
		{
			name:       "declared_conflict",
			sc:         ownership.ClassDeclaredConflict,
			apply:      expected{ownership.SelectBlocker, ownership.ActionNone, ownership.PermNone, false},
			prune:      expected{ownership.SelectDeferred, ownership.ActionNone, ownership.PermNone, false},
			applyExact: expected{ownership.SelectBlocker, ownership.ActionNone, ownership.PermNone, false},
		},
		{
			name:       "deferred_until_release",
			sc:         ownership.ClassDeferredUntilRelease,
			apply:      expected{ownership.SelectDeferred, ownership.ActionNone, ownership.PermNone, false},
			prune:      expected{ownership.SelectDeferred, ownership.ActionNone, ownership.PermNone, false},
			applyExact: expected{ownership.SelectDeferred, ownership.ActionNone, ownership.PermNone, false},
		},
		{
			name:       "retired_modified_known",
			sc:         ownership.ClassRetiredModifiedKnown,
			apply:      expected{ownership.SelectCandidate, ownership.ActionUnmanage, ownership.PermOwn, false},
			prune:      expected{ownership.SelectDeferred, ownership.ActionUnmanage, ownership.PermNone, false},
			applyExact: expected{ownership.SelectCandidate, ownership.ActionUnmanage, ownership.PermOwn, false},
		},
		{
			name:       "retired_modified_unknown",
			sc:         ownership.ClassRetiredModifiedUnknown,
			apply:      expected{ownership.SelectBlocker, ownership.ActionNone, ownership.PermNone, false},
			prune:      expected{ownership.SelectDeferred, ownership.ActionNone, ownership.PermNone, false},
			applyExact: expected{ownership.SelectBlocker, ownership.ActionNone, ownership.PermNone, false},
		},
		{
			name:       "retired_created_absent",
			sc:         ownership.ClassRetiredCreatedAbsent,
			apply:      expected{ownership.SelectCandidate, ownership.ActionClearRecord, ownership.PermOwn, false},
			prune:      expected{ownership.SelectCandidate, ownership.ActionClearRecord, ownership.PermOwn, false},
			applyExact: expected{ownership.SelectCandidate, ownership.ActionClearRecord, ownership.PermOwn, false},
		},
		{
			name:       "retired_created_prunable",
			sc:         ownership.ClassRetiredCreatedPrunable,
			apply:      expected{ownership.SelectDeferred, ownership.ActionDelete, ownership.PermNone, true},
			prune:      expected{ownership.SelectCandidate, ownership.ActionDelete, ownership.PermDelete | ownership.PermOwn, false},
			applyExact: expected{ownership.SelectCandidate, ownership.ActionDelete, ownership.PermDelete | ownership.PermOwn, false},
		},
		{
			name:       "retired_created_anomaly",
			sc:         ownership.ClassRetiredCreatedAnomaly,
			apply:      expected{ownership.SelectDeferred, ownership.ActionNone, ownership.PermNone, false},
			prune:      expected{ownership.SelectBlocker, ownership.ActionNone, ownership.PermNone, false},
			applyExact: expected{ownership.SelectBlocker, ownership.ActionNone, ownership.PermNone, false},
		},
		{
			name:       "migration_required",
			sc:         ownership.ClassMigrationRequired,
			apply:      expected{ownership.SelectBlocker, ownership.ActionNone, ownership.PermNone, false},
			prune:      expected{ownership.SelectBlocker, ownership.ActionNone, ownership.PermNone, false},
			applyExact: expected{ownership.SelectBlocker, ownership.ActionNone, ownership.PermNone, false},
		},
	}

	var emptyScope ownership.Scope
	for _, row := range rows {
		for _, m := range []struct {
			mode ownership.Mode
			want expected
		}{
			{ownership.ModeApply, row.apply},
			{ownership.ModePrune, row.prune},
			{ownership.ModeApplyExact, row.applyExact},
		} {
			t.Run(row.name+"/"+m.mode.String(), func(t *testing.T) {
				in := ownership.PathPlan{
					Path:       ownership.Path{"spec", "x"},
					StateClass: row.sc,
				}
				got := ownership.SelectModeForPath(in, m.mode)
				if got.Selection != m.want.sel || got.Action != m.want.act || got.RequiredPerms != m.want.req {
					t.Fatalf("got (sel=%v, act=%v, req=%v), want (sel=%v, act=%v, req=%v)",
						got.Selection, got.Action, got.RequiredPerms,
						m.want.sel, m.want.act, m.want.req)
				}
				hasK604 := false
				for _, d := range got.Diagnostics {
					if d.Code == ownership.CodePruneRequired {
						hasK604 = true
					}
				}
				if hasK604 != m.want.wantK604 {
					t.Fatalf("hasK604 = %v, want %v (diags=%+v)", hasK604, m.want.wantK604, got.Diagnostics)
				}
				if m.want.wantK604 && got.PrimaryCode != ownership.CodePruneRequired {
					t.Fatalf("PrimaryCode = %q, want K604", got.PrimaryCode)
				}
				if !m.want.wantK604 && got.PrimaryCode == ownership.CodePruneRequired {
					t.Fatalf("unexpected K604 PrimaryCode in %s", m.mode)
				}

				auth := ownership.AuthorizePath(got, emptyScope)
				if m.want.sel == ownership.SelectCandidate {
					if auth.Decision != ownership.DecisionPolicyDenied || auth.PrimaryCode != ownership.CodePolicyDenied {
						t.Fatalf("candidate under empty scope = (%v, %q), want (PolicyDenied, K401)", auth.Decision, auth.PrimaryCode)
					}
				} else if auth.Decision == ownership.DecisionPolicyDenied || auth.PrimaryCode == ownership.CodePolicyDenied {
					t.Fatalf("non-candidate under empty scope triggered K401: %+v", auth)
				}
			})
		}
	}

	for _, badMode := range []ownership.Mode{0, 4, 255} {
		got := ownership.SelectModeForPath(ownership.PathPlan{
			Path:       ownership.Path{"spec", "x"},
			StateClass: ownership.ClassRetiredCreatedPrunable,
		}, badMode)
		if got.Selection != ownership.SelectBlocker || got.Action != ownership.ActionNone || got.RequiredPerms != ownership.PermNone {
			t.Fatalf("invalid mode %d got (%v, %v, %v), want fail-closed blocker", badMode, got.Selection, got.Action, got.RequiredPerms)
		}
	}
}

func TestPlanApplyExactTwoPassOrderingAndLexIndependence(t *testing.T) {
	alice := ownership.ActorID("controller:workload")
	placement := ownership.ActorID("controller:unit-placement")
	scope := ownership.RootScope(ownership.PermRegular)

	mkDoc := func(containerName string, order int64, image string, includeDef bool) lkal.Record {
		containers := []lkal.Field{
			fld(containerName, rec(
				fld("order", lkal.Int(order)),
				fld("image", lkal.String(image)),
			)),
		}
		if includeDef {
			containers = append(containers, fld("def", rec(fld("enabled", lkal.Bool(true)))))
		}
		return objDoc("web",
			&lkal.Record{Fields: []lkal.Field{fld("app", lkal.String(containerName))}},
			&lkal.Record{Fields: []lkal.Field{
				fld("containers", lkal.Record{Fields: containers}),
				fld("placement", rec(fld("node", lkal.String("node-1")))),
			}},
		)
	}
	mkState := func(containerName string, includeDef bool) ownership.State {
		st := ownership.NewState(alice)
		st.Set(ownership.Path{"meta", "labels", "app"}, ownership.Entry{State: ownership.StateOwned, Owner: alice, Origin: ownership.OriginCreated})
		st.Set(ownership.Path{"spec", "containers", containerName, "order"}, ownership.Entry{State: ownership.StateOwned, Owner: alice, Origin: ownership.OriginCreated})
		st.Set(ownership.Path{"spec", "containers", containerName, "image"}, ownership.Entry{State: ownership.StateOwned, Owner: alice, Origin: ownership.OriginCreated})
		if includeDef {
			st.Set(ownership.Path{"spec", "containers", "def", "enabled"}, ownership.Entry{State: ownership.StateDefaulted})
		}
		st.Set(ownership.Path{"spec", "placement", "node"}, ownership.Entry{State: ownership.StateOwned, Owner: placement, Origin: ownership.OriginCreated})
		return st
	}
	mkDecl := func(containerName string, order int64, image string) lkal.Record {
		return objDoc("web",
			&lkal.Record{Fields: []lkal.Field{fld("app", lkal.String(containerName))}},
			&lkal.Record{Fields: []lkal.Field{
				fld("containers", rec(
					fld(containerName, rec(
						fld("order", lkal.Int(order)),
						fld("image", lkal.String(image)),
					)),
				)),
			}},
		)
	}

	// Replace a -> c (delete path < set path) and z -> c (set path < delete path), both with sibling .defaulted under spec/containers.
	resAC, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object:          testObj,
		Actor:           alice,
		Scope:           scope,
		CurrentDoc:      mkDoc("a", 10, "img:v1", true),
		CurrentState:    mkState("a", true),
		CurrentOwnerRev: 1,
		Declaration:     mkDecl("c", 10, "img:v2"),
	})
	if err != nil || resAC.Blocked {
		t.Fatalf("a->c failed: err=%v blocked=%v resErr=%v", err, resAC.Blocked, resAC.Err())
	}
	resZC, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object:          testObj,
		Actor:           alice,
		Scope:           scope,
		CurrentDoc:      mkDoc("z", 10, "img:v1", true),
		CurrentState:    mkState("z", true),
		CurrentOwnerRev: 1,
		Declaration:     mkDecl("c", 10, "img:v2"),
	})
	if err != nil || resZC.Blocked {
		t.Fatalf("z->c failed: err=%v blocked=%v resErr=%v", err, resZC.Blocked, resZC.Err())
	}
	if resAC.Mode != ownership.ModeApplyExact || !resAC.EnvChanged || !resAC.OwnChanged {
		t.Fatalf("a->c flags = (mode=%v, env=%v, own=%v)", resAC.Mode, resAC.EnvChanged, resAC.OwnChanged)
	}
	if !lkal.Equal(resAC.NextDoc, resZC.NextDoc) {
		t.Fatalf("a->c and z->c produced different NextDoc:\na->c: %+v\nz->c: %+v", resAC.NextDoc, resZC.NextDoc)
	}
	if !resAC.NextState.Equal(resZC.NextState) {
		t.Fatalf("a->c and z->c produced different NextState:\na->c: %+v\nz->c: %+v", resAC.NextState, resZC.NextState)
	}
	if resAC.EnvChanged != resZC.EnvChanged || resAC.OwnChanged != resZC.OwnChanged || len(resAC.Diagnostics) != 0 || len(resZC.Diagnostics) != 0 {
		t.Fatalf("flags/diags mismatch: ac=(%v,%v,%+v) zc=(%v,%v,%+v)",
			resAC.EnvChanged, resAC.OwnChanged, resAC.Diagnostics,
			resZC.EnvChanged, resZC.OwnChanged, resZC.Diagnostics)
	}
	// Pass 1 set c before Pass 2 deleted a, so sibling .defaulted under spec/containers survived.
	obsDef, _ := ownership.InspectDocPath(resAC.NextDoc, ownership.Path{"spec", "containers", "def", "enabled"})
	if obsDef.Kind != ownership.ObsLeaf || !lkal.Equal(obsDef.Value, lkal.Bool(true)) {
		t.Fatalf("sibling defaulted under shared parent lost in a->c: %+v", obsDef)
	}
	if eDef, ok := resAC.NextState.Get(ownership.Path{"spec", "containers", "def", "enabled"}); !ok || eDef.State != ownership.StateDefaulted {
		t.Fatalf("sibling defaulted entry lost: (%+v, %v)", eDef, ok)
	}
	obsOld, _ := ownership.InspectDocPath(resAC.NextDoc, ownership.Path{"spec", "containers", "a"})
	if obsOld.Kind != ownership.ObsAbsent {
		t.Fatalf("retired container a not removed: %+v", obsOld)
	}
	// Foreign placement leaf untouched.
	obsPlace, _ := ownership.InspectDocPath(resAC.NextDoc, ownership.Path{"spec", "placement", "node"})
	if obsPlace.Kind != ownership.ObsLeaf || !lkal.Equal(obsPlace.Value, lkal.String("node-1")) {
		t.Fatalf("foreign placement damaged: %+v", obsPlace)
	}

	// Symmetric c -> a replacement without defaulted sibling.
	resCA, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object:          testObj,
		Actor:           alice,
		Scope:           scope,
		CurrentDoc:      mkDoc("c", 10, "img:v2", false),
		CurrentState:    mkState("c", false),
		CurrentOwnerRev: 2,
		Declaration:     mkDecl("a", 10, "img:v1"),
	})
	if err != nil || resCA.Blocked || !resCA.EnvChanged || !resCA.OwnChanged {
		t.Fatalf("c->a failed: err=%v blocked=%v resErr=%v", err, resCA.Blocked, resCA.Err())
	}
	if !lkal.Equal(resCA.NextDoc, mkDoc("a", 10, "img:v1", false)) || !resCA.NextState.Equal(mkState("a", false)) {
		t.Fatalf("c->a did not converge to exact target")
	}

	// Claiming an equal-value .defaulted sibling while deleting an earlier retired leaf keeps shared parent.
	resClaim, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object:          testObj,
		Actor:           alice,
		Scope:           scope,
		CurrentDoc:      mkDoc("a", 10, "img:v1", true),
		CurrentState:    mkState("a", true),
		CurrentOwnerRev: 1,
		Declaration: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{
			fld("containers", rec(fld("def", rec(fld("enabled", lkal.Bool(true)))))),
		}}),
	})
	if err != nil || resClaim.Blocked {
		t.Fatalf("claim defaulted + delete retired failed: err=%v blocked=%v resErr=%v", err, resClaim.Blocked, resClaim.Err())
	}
	eClaimed, ok := resClaim.NextState.Get(ownership.Path{"spec", "containers", "def", "enabled"})
	if !ok || eClaimed.State != ownership.StateOwned || eClaimed.Owner != alice || eClaimed.Origin != ownership.OriginCreated {
		t.Fatalf("claimed defaulted entry = (%+v, %v), want (alice, created)", eClaimed, ok)
	}
	obsClaimed, _ := ownership.InspectDocPath(resClaim.NextDoc, ownership.Path{"spec", "containers", "def", "enabled"})
	if obsClaimed.Kind != ownership.ObsLeaf || !lkal.Equal(obsClaimed.Value, lkal.Bool(true)) {
		t.Fatalf("claimed defaulted leaf pruned: %+v", obsClaimed)
	}
	// meta/labels removed because app label was retired.
	obsLabels, _ := ownership.InspectDocPath(resClaim.NextDoc, ownership.Path{"meta", "labels"})
	if obsLabels.Kind != ownership.ObsAbsent {
		t.Fatalf("emptied meta/labels not removed: %+v", obsLabels)
	}

	// 1 -> 2 container replacement {a (order=10)} -> {c (order=10), d (order=20)}.
	res1to2, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object:          testObj,
		Actor:           alice,
		Scope:           scope,
		CurrentDoc:      mkDoc("a", 10, "img:v1", false),
		CurrentState:    mkState("a", false),
		CurrentOwnerRev: 1,
		Declaration: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{
			fld("containers", rec(
				fld("c", rec(fld("order", lkal.Int(10)), fld("image", lkal.String("img:v2")))),
				fld("d", rec(fld("order", lkal.Int(20)), fld("image", lkal.String("img:v3")))),
			)),
		}}),
	})
	if err != nil || res1to2.Blocked || !res1to2.EnvChanged || !res1to2.OwnChanged {
		t.Fatalf("1->2 failed: err=%v blocked=%v env=%v own=%v resErr=%v", err, res1to2.Blocked, res1to2.EnvChanged, res1to2.OwnChanged, res1to2.Err())
	}
	if obs, _ := ownership.InspectDocPath(res1to2.NextDoc, ownership.Path{"spec", "containers", "a"}); obs.Kind != ownership.ObsAbsent {
		t.Fatalf("1->2 kept retired container a: %+v", obs)
	}
	for _, name := range []string{"c", "d"} {
		if obs, _ := ownership.InspectDocPath(res1to2.NextDoc, ownership.Path{"spec", "containers", name, "image"}); obs.Kind != ownership.ObsLeaf {
			t.Fatalf("1->2 missing container %s: %+v", name, obs)
		}
	}

	// Subtree-scoped missing PermDelete on retiring container blocks the entire batch with K401.
	rNew, err := ownership.NewSubtreeRule(ownership.Path{"spec", "containers", "c"}, ownership.PermRegular)
	if err != nil {
		t.Fatal(err)
	}
	rOld, err := ownership.NewSubtreeRule(ownership.Path{"spec", "containers", "a"}, ownership.PermSet|ownership.PermOwn)
	if err != nil {
		t.Fatal(err)
	}
	rLbl, err := ownership.NewSubtreeRule(ownership.Path{"meta", "labels"}, ownership.PermRegular)
	if err != nil {
		t.Fatal(err)
	}
	subScope := ownership.MustNewScope(rNew, rOld, rLbl)
	resSubDeny, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object:          testObj,
		Actor:           alice,
		Scope:           subScope,
		CurrentDoc:      mkDoc("a", 10, "img:v1", false),
		CurrentState:    mkState("a", false),
		CurrentOwnerRev: 1,
		Declaration:     mkDecl("c", 10, "img:v2"),
	})
	if err != nil || !resSubDeny.Blocked || !errors.Is(resSubDeny.Err(), ownership.ErrPolicyDenied) {
		t.Fatalf("subtree missing PermDelete = (%v, %v, %v), want K401", err, resSubDeny.Blocked, resSubDeny.Err())
	}
	if !lkal.Equal(resSubDeny.NextDoc, mkDoc("a", 10, "img:v1", false)) {
		t.Fatal("subtree K401 mutated NextDoc")
	}

	// Verify ModeApply and ModePrune semantics remain preserved (D2).
	resApplyOnly, err := ownership.PlanApply(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: scope,
		CurrentDoc: mkDoc("a", 10, "img:v1", false), CurrentState: mkState("a", false),
		CurrentOwnerRev: 1, Declaration: mkDecl("c", 10, "img:v2"),
	})
	if err != nil || resApplyOnly.Blocked {
		t.Fatalf("PlanApply preservation: err=%v resErr=%v", err, resApplyOnly.Err())
	}
	if obs, _ := ownership.InspectDocPath(resApplyOnly.NextDoc, ownership.Path{"spec", "containers", "a", "image"}); obs.Kind != ownership.ObsLeaf {
		t.Fatalf("PlanApply must never delete retired container a: %+v", obs)
	}
	resPruneOnly, err := ownership.PlanPrune(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: scope,
		CurrentDoc: mkDoc("a", 10, "img:v1", false), CurrentState: mkState("a", false),
		CurrentOwnerRev: 1,
		Declaration: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{
			fld("containers", rec(fld("c", rec(fld("order", lkal.Int(10)))))),
			fld("placement", rec(fld("node", lkal.String("conflict-ignored-by-prune")))),
		}}),
	})
	if err != nil || resPruneOnly.Blocked {
		t.Fatalf("PlanPrune preservation: err=%v resErr=%v", err, resPruneOnly.Err())
	}
	if obs, _ := ownership.InspectDocPath(resPruneOnly.NextDoc, ownership.Path{"spec", "containers", "c"}); obs.Kind != ownership.ObsAbsent {
		t.Fatalf("PlanPrune must defer declared container c: %+v", obs)
	}
}

func TestPlanApplyExactForeignLeavesAndNoForceBypass(t *testing.T) {
	// Verify PlanInput has no force-conflicts field (ADR 0094 D6).
	rt := reflect.TypeFor[ownership.PlanInput]()
	for i := range rt.NumField() {
		if strings.Contains(strings.ToLower(rt.Field(i).Name), "force") {
			t.Fatalf("PlanInput unexpectedly exposes force field %q", rt.Field(i).Name)
		}
	}

	wl := ownership.ActorID("controller:workload")
	admin := ownership.ActorID("user:admin")
	scope := ownership.RootScope(ownership.PermAll)

	doc := objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{
		fld("containers", rec(
			fld("a", rec(
				fld("order", lkal.Int(10)),
				fld("image", lkal.String("img:v1")),
				fld("env", rec(fld("X", lkal.String("keep")))),
			)),
		)),
	}})
	st := ownership.NewState(wl)
	st.Set(ownership.Path{"spec", "containers", "a", "order"}, ownership.Entry{State: ownership.StateOwned, Owner: wl, Origin: ownership.OriginCreated})
	st.Set(ownership.Path{"spec", "containers", "a", "image"}, ownership.Entry{State: ownership.StateOwned, Owner: wl, Origin: ownership.OriginCreated})
	st.Set(ownership.Path{"spec", "containers", "a", "env", "X"}, ownership.Entry{State: ownership.StateOwned, Owner: admin, Origin: ownership.OriginCreated})

	// 1. Surviving container with foreign leaf: self leaf updates, foreign leaf untouched.
	resSurv, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: wl, Scope: scope,
		CurrentDoc: doc, CurrentState: st, CurrentOwnerRev: 1,
		Declaration: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{
			fld("containers", rec(
				fld("a", rec(
					fld("order", lkal.Int(10)),
					fld("image", lkal.String("img:v2")),
				)),
			)),
		}}),
	})
	if err != nil || resSurv.Blocked || !resSurv.EnvChanged || resSurv.OwnChanged {
		t.Fatalf("surviving container update: err=%v blocked=%v env=%v own=%v resErr=%v",
			err, resSurv.Blocked, resSurv.EnvChanged, resSurv.OwnChanged, resSurv.Err())
	}
	obsEnv, _ := ownership.InspectDocPath(resSurv.NextDoc, ownership.Path{"spec", "containers", "a", "env", "X"})
	if obsEnv.Kind != ownership.ObsLeaf || !lkal.Equal(obsEnv.Value, lkal.String("keep")) {
		t.Fatalf("foreign env/X damaged: %+v", obsEnv)
	}
	if eEnv, _ := resSurv.NextState.Get(ownership.Path{"spec", "containers", "a", "env", "X"}); eEnv.Owner != admin {
		t.Fatalf("foreign env/X owner changed: %+v", eEnv)
	}

	// 2. Retiring container with foreign leaf: self created leaves deleted, foreign leaf retained in NextDoc and NextState.
	resRet, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: wl, Scope: scope,
		CurrentDoc: doc, CurrentState: st, CurrentOwnerRev: 1,
		Declaration: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{
			fld("containers", rec(
				fld("c", rec(
					fld("order", lkal.Int(10)),
					fld("image", lkal.String("img:v2")),
				)),
			)),
		}}),
	})
	if err != nil || resRet.Blocked || !resRet.EnvChanged || !resRet.OwnChanged {
		t.Fatalf("retiring container with foreign leaf: err=%v blocked=%v env=%v own=%v resErr=%v",
			err, resRet.Blocked, resRet.EnvChanged, resRet.OwnChanged, resRet.Err())
	}
	if obs, _ := ownership.InspectDocPath(resRet.NextDoc, ownership.Path{"spec", "containers", "a", "image"}); obs.Kind != ownership.ObsAbsent {
		t.Fatalf("retired self leaf a/image not deleted: %+v", obs)
	}
	if obs, _ := ownership.InspectDocPath(resRet.NextDoc, ownership.Path{"spec", "containers", "a", "order"}); obs.Kind != ownership.ObsAbsent {
		t.Fatalf("retired self leaf a/order not deleted: %+v", obs)
	}
	if obs, _ := ownership.InspectDocPath(resRet.NextDoc, ownership.Path{"spec", "containers", "a", "env", "X"}); obs.Kind != ownership.ObsLeaf || !lkal.Equal(obs.Value, lkal.String("keep")) {
		t.Fatalf("foreign leaf a/env/X must survive retiring container: %+v", obs)
	}
	if e, ok := resRet.NextState.Get(ownership.Path{"spec", "containers", "a", "env", "X"}); !ok || e.Owner != admin {
		t.Fatalf("foreign entry a/env/X lost: (%+v, %v)", e, ok)
	}
	if obs, _ := ownership.InspectDocPath(resRet.NextDoc, ownership.Path{"spec", "containers", "c", "image"}); obs.Kind != ownership.ObsLeaf {
		t.Fatalf("new container c/image missing: %+v", obs)
	}

	// 3. Same-value, proper-ancestor, and proper-descendant foreign overlap all block with K201 and suppress set+delete.
	conflicts := []struct {
		name string
		decl lkal.Record
	}{
		{
			name: "equal_value_same_path",
			decl: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{
				fld("containers", rec(
					fld("a", rec(fld("env", rec(fld("X", lkal.String("keep")))))),
					fld("c", rec(fld("image", lkal.String("img:v2")))),
				)),
			}}),
		},
		{
			name: "proper_ancestor_overlap",
			decl: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{
				fld("containers", rec(
					fld("a", rec(fld("env", lkal.String("flat")))),
				)),
			}}),
		},
		{
			name: "proper_descendant_overlap",
			decl: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{
				fld("containers", rec(
					fld("a", rec(fld("env", rec(fld("X", rec(fld("sub", lkal.Int(1)))))))),
				)),
			}}),
		},
	}
	for _, tc := range conflicts {
		t.Run(tc.name, func(t *testing.T) {
			res, err := ownership.PlanApplyExact(ownership.PlanInput{
				Object: testObj, Actor: wl, Scope: scope,
				CurrentDoc: doc, CurrentState: st, CurrentOwnerRev: 1,
				Declaration: tc.decl,
			})
			if err != nil || !res.Blocked || !errors.Is(res.Err(), ownership.ErrOwnershipConflict) {
				t.Fatalf("got err=%v blocked=%v resErr=%v, want K201 blocker", err, res.Blocked, res.Err())
			}
			if !lkal.Equal(res.NextDoc, doc) || !res.NextState.Equal(st) {
				t.Fatal("blocked K201 plan mutated NextDoc or NextState")
			}
			if res.EnvChanged || res.OwnChanged {
				t.Fatal("blocked plan reported changed flags")
			}
		})
	}
}

func TestPlanApplyExactErrorsDiagnosticsAndRetireAll(t *testing.T) {
	alice := ownership.ActorID("User:alice")
	bob := ownership.ActorID("User:bob")
	allScope := ownership.RootScope(ownership.PermRegular)

	doc := objDoc("web",
		&lkal.Record{Fields: []lkal.Field{fld("env", lkal.String("prod"))}},
		&lkal.Record{Fields: []lkal.Field{
			fld("created", lkal.String("c1")),
			fld("modified", lkal.String("m1")),
			fld("unowned", lkal.String("u1")),
			fld("def", lkal.Int(7)),
			fld("foreign", lkal.Int(9)),
			fld("nested", rec(
				fld("own", lkal.Int(1)),
				fld("defOnly", lkal.Bool(true)),
			)),
		}},
	)
	st := ownership.NewState(alice)
	st.Set(ownership.Path{"meta", "labels", "env"}, ownership.Entry{State: ownership.StateOwned, Owner: alice, Origin: ownership.OriginCreated})
	st.Set(ownership.Path{"spec", "created"}, ownership.Entry{State: ownership.StateOwned, Owner: alice, Origin: ownership.OriginCreated})
	st.Set(ownership.Path{"spec", "modified"}, ownership.Entry{State: ownership.StateOwned, Owner: alice, Origin: ownership.OriginModified})
	st.Set(ownership.Path{"spec", "unowned"}, ownership.Entry{State: ownership.StateUnowned})
	st.Set(ownership.Path{"spec", "def"}, ownership.Entry{State: ownership.StateDefaulted})
	st.Set(ownership.Path{"spec", "foreign"}, ownership.Entry{State: ownership.StateOwned, Owner: bob, Origin: ownership.OriginCreated})
	st.Set(ownership.Path{"spec", "nested", "own"}, ownership.Entry{State: ownership.StateOwned, Owner: alice, Origin: ownership.OriginCreated})
	st.Set(ownership.Path{"spec", "nested", "defOnly"}, ownership.Entry{State: ownership.StateDefaulted})
	st.Set(ownership.Path{"spec", "absentCreated"}, ownership.Entry{State: ownership.StateOwned, Owner: alice, Origin: ownership.OriginCreated})
	st.Set(ownership.Path{"spec", "absentModified"}, ownership.Entry{State: ownership.StateOwned, Owner: alice, Origin: ownership.OriginModified})

	// K101: invalid actor, negative ownerRev.
	if _, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: " ", Scope: allScope, CurrentDoc: doc, CurrentState: st, Declaration: objDoc("web", nil, &lkal.Record{}),
	}); !errors.Is(err, ownership.ErrInvalidInput) {
		t.Fatalf("empty actor = %v, want K101", err)
	}
	if _, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: allScope, CurrentDoc: doc, CurrentState: st, ExpectedOwnerRev: -1, Declaration: objDoc("web", nil, &lkal.Record{}),
	}); !errors.Is(err, ownership.ErrInvalidInput) {
		t.Fatalf("negative ownerRev = %v, want K101", err)
	}

	// K102: nested empty record rejected.
	if _, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: allScope, CurrentDoc: doc, CurrentState: st,
		Declaration: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{fld("empty", rec())}}),
	}); !errors.Is(err, ownership.ErrEmptyRecord) {
		t.Fatalf("nested {} = %v, want K102", err)
	}

	// K201: stale ownerRevision precondition.
	if _, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: allScope, CurrentDoc: doc, CurrentState: st,
		CurrentOwnerRev: 5, ExpectedOwnerRev: 4, Declaration: objDoc("web", nil, &lkal.Record{}),
	}); !errors.Is(err, ownership.ErrOwnershipConflict) {
		t.Fatalf("stale ownerRev = %v, want K201", err)
	}

	// K203: stale expect doc token precondition.
	if _, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: allScope, CurrentDoc: doc, CurrentState: st,
		Expect:      "ksg-doc-v1:0000000000000000000000000000000000000000000000000000000000000000",
		Declaration: objDoc("web", nil, &lkal.Record{}),
	}); !errors.Is(err, ownership.ErrExternalDrift) {
		t.Fatalf("stale expect = %v, want K203", err)
	}

	// K202: declared record target, declared leaf ancestor, and retired created record anomaly.
	stRecAnom := st.Clone()
	stRecAnom.Set(ownership.Path{"spec", "nested"}, ownership.Entry{State: ownership.StateOwned, Owner: alice, Origin: ownership.OriginCreated})
	stRecAnom.Delete(ownership.Path{"spec", "nested", "own"})
	resAnom, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: allScope, CurrentDoc: doc, CurrentState: stRecAnom,
		Declaration: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{fld("created", lkal.String("c2"))}}),
	})
	if err != nil || !resAnom.Blocked || !errors.Is(resAnom.Err(), ownership.ErrStructureConflict) {
		t.Fatalf("retired created anomaly = (%v, %v, %v), want K202 blocker", err, resAnom.Blocked, resAnom.Err())
	}
	// Confirm PlanApply still defers retired created anomaly (D2 preservation).
	resApplyAnom, err := ownership.PlanApply(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: allScope, CurrentDoc: doc, CurrentState: stRecAnom,
		Declaration: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{fld("created", lkal.String("c2"))}}),
	})
	if err != nil || resApplyAnom.Blocked {
		t.Fatalf("PlanApply must still defer retired created anomaly: err=%v resErr=%v", err, resApplyAnom.Err())
	}

	// K203: drift-deleted declared self-owned leaf.
	resDrift, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: allScope, CurrentDoc: doc, CurrentState: st,
		Declaration: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{fld("absentCreated", lkal.Int(1))}}),
	})
	if err != nil || !resDrift.Blocked || !errors.Is(resDrift.Err(), ownership.ErrExternalDrift) {
		t.Fatalf("drift-deleted declared = (%v, %v, %v), want K203", err, resDrift.Blocked, resDrift.Err())
	}

	// K204: leaf <-> record migration required against retired self-created.
	for _, decl := range []lkal.Record{
		objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{fld("created", rec(fld("child", lkal.Int(1))))}}),
		objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{fld("nested", lkal.String("flat"))}}),
	} {
		resMig, err := ownership.PlanApplyExact(ownership.PlanInput{
			Object: testObj, Actor: alice, Scope: allScope, CurrentDoc: doc, CurrentState: st, Declaration: decl,
		})
		if err != nil || !resMig.Blocked || !errors.Is(resMig.Err(), ownership.ErrMigrationRequired) {
			t.Fatalf("migration = (%v, %v, %v), want K204", err, resMig.Blocked, resMig.Err())
		}
	}

	// K206: unowned leaf value mismatch.
	resK206, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: allScope, CurrentDoc: doc, CurrentState: st,
		Declaration: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{fld("unowned", lkal.String("different"))}}),
	})
	if err != nil || !resK206.Blocked || !errors.Is(resK206.Err(), ownership.ErrUnownedValueConflict) {
		t.Fatalf("unowned mismatch = (%v, %v, %v), want K206", err, resK206.Blocked, resK206.Err())
	}

	// K301 and K302 stage checks under ModeApplyExact.
	cpRetModUnk := ownership.ClassifyPath(ownership.PathInput{
		Path: ownership.Path{"spec", "m"}, Actor: alice, Declared: false,
		Observed: ownership.Observed{Kind: ownership.ObsUnknown, Reason: "unavailable"},
		Entry:    ownership.Entry{State: ownership.StateOwned, Owner: alice, Origin: ownership.OriginModified}, HasEntry: true,
	})
	spRetModUnk := ownership.SelectModeForPath(cpRetModUnk, ownership.ModeApplyExact)
	if spRetModUnk.Selection != ownership.SelectBlocker || spRetModUnk.PrimaryCode != ownership.CodeObservationUnavailable {
		t.Fatalf("retired modified unknown = %+v, want K301 blocker", spRetModUnk)
	}
	cpOpaque := ownership.ClassifyPath(ownership.PathInput{
		Path: ownership.Path{"spec", "o"}, Actor: alice, Declared: false,
		Observed: ownership.Observed{Kind: ownership.ObsOpaque, Reason: "opaque"},
		Entry:    ownership.Entry{State: ownership.StateOwned, Owner: alice, Origin: ownership.OriginCreated}, HasEntry: true,
	})
	spOpaque := ownership.SelectModeForPath(cpOpaque, ownership.ModeApplyExact)
	if spOpaque.Selection != ownership.SelectBlocker || spOpaque.PrimaryCode != ownership.CodeUnrepresentable {
		t.Fatalf("retired created opaque = %+v, want K302 blocker", spOpaque)
	}

	// K401: missing PermDelete, missing PermSet, missing PermOwn each block the whole batch.
	for _, perm := range []ownership.Perm{
		ownership.PermSet | ownership.PermOwn,
		ownership.PermDelete | ownership.PermOwn,
		ownership.PermSet | ownership.PermDelete,
	} {
		resDeny, err := ownership.PlanApplyExact(ownership.PlanInput{
			Object: testObj, Actor: alice, Scope: ownership.RootScope(perm),
			CurrentDoc: doc, CurrentState: st,
			Declaration: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{fld("created", lkal.String("c2"))}}),
		})
		if err != nil || !resDeny.Blocked || !errors.Is(resDeny.Err(), ownership.ErrPolicyDenied) {
			t.Fatalf("perm %s got (%v, %v, %v), want K401", perm, err, resDeny.Blocked, resDeny.Err())
		}
		if !lkal.Equal(resDeny.NextDoc, doc) || !resDeny.NextState.Equal(st) {
			t.Fatalf("perm %s blocked plan mutated output", perm)
		}
	}

	// K603: overlap with retired self-modified is deferred while self-modified is unmanaged and retired created is deleted.
	resK603, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: allScope, CurrentDoc: doc, CurrentState: st,
		Declaration: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{
			fld("absentModified", rec(fld("sub", lkal.Int(1)))),
			fld("unowned", lkal.String("u1")),
		}}),
	})
	if err != nil || resK603.Blocked || !resK603.EnvChanged || !resK603.OwnChanged {
		t.Fatalf("K603 pass 1 = (%v, %v, env=%v, own=%v, resErr=%v)", err, resK603.Blocked, resK603.EnvChanged, resK603.OwnChanged, resK603.Err())
	}
	if len(resK603.Diagnostics) != 1 || resK603.Diagnostics[0].Code != ownership.CodeDeferredUntilRelease {
		t.Fatalf("K603 diags = %+v, want single K603 (and no K604)", resK603.Diagnostics)
	}
	if _, exists := resK603.NextState.Get(ownership.Path{"spec", "absentModified"}); exists {
		t.Fatal("absentModified should be removed when unmanaged")
	}
	if eUn, _ := resK603.NextState.Get(ownership.Path{"spec", "unowned"}); eUn.State != ownership.StateOwned || eUn.Origin != ownership.OriginModified {
		t.Fatalf("matching unowned leaf not adopted as modified: %+v", eUn)
	}

	// Empty declaration (retire-all): deletes self .created, prunes defaulted-only nested and meta/labels,
	// unmanages present self .modified without deleting it from doc, clears absent entries, keeps foreign.
	resAll, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: allScope, CurrentDoc: doc, CurrentState: st,
		Declaration: objDoc("web", &lkal.Record{}, &lkal.Record{}),
	})
	if err != nil || resAll.Blocked || !resAll.EnvChanged || !resAll.OwnChanged {
		t.Fatalf("retire-all failed: err=%v blocked=%v env=%v own=%v resErr=%v",
			err, resAll.Blocked, resAll.EnvChanged, resAll.OwnChanged, resAll.Err())
	}
	if len(resAll.Diagnostics) != 0 {
		t.Fatalf("retire-all emitted unexpected diags: %+v", resAll.Diagnostics)
	}
	if obs, _ := ownership.InspectDocPath(resAll.NextDoc, ownership.Path{"spec", "created"}); obs.Kind != ownership.ObsAbsent {
		t.Fatalf("spec/created not deleted: %+v", obs)
	}
	if obs, _ := ownership.InspectDocPath(resAll.NextDoc, ownership.Path{"spec", "nested"}); obs.Kind != ownership.ObsAbsent {
		t.Fatalf("defaulted-only spec/nested not pruned: %+v", obs)
	}
	if _, exists := resAll.NextState.Get(ownership.Path{"spec", "nested", "defOnly"}); exists {
		t.Fatal("orphaned defaulted entry under pruned spec/nested remained")
	}
	if obs, _ := ownership.InspectDocPath(resAll.NextDoc, ownership.Path{"meta", "labels"}); obs.Kind != ownership.ObsAbsent {
		t.Fatalf("emptied meta/labels not removed: %+v", obs)
	}
	if obs, _ := ownership.InspectDocPath(resAll.NextDoc, ownership.Path{"spec", "modified"}); obs.Kind != ownership.ObsLeaf {
		t.Fatalf("retired OriginModified leaf was deleted from doc: %+v", obs)
	}
	if eMod, _ := resAll.NextState.Get(ownership.Path{"spec", "modified"}); eMod.State != ownership.StateUnowned {
		t.Fatalf("retired OriginModified state = %+v, want unowned", eMod)
	}
	if _, exists := resAll.NextState.Get(ownership.Path{"spec", "absentCreated"}); exists {
		t.Fatal("absentCreated entry not cleared")
	}
	if obs, _ := ownership.InspectDocPath(resAll.NextDoc, ownership.Path{"spec", "foreign"}); obs.Kind != ownership.ObsLeaf {
		t.Fatalf("foreign leaf deleted: %+v", obs)
	}
	// Second retire-all is an exact converged no-op.
	resNoOp, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: allScope, CurrentDoc: resAll.NextDoc, CurrentState: resAll.NextState,
		Declaration: objDoc("web", &lkal.Record{}, &lkal.Record{}),
	})
	if err != nil || resNoOp.Blocked || resNoOp.EnvChanged || resNoOp.OwnChanged || len(resNoOp.Diagnostics) != 0 {
		t.Fatalf("second retire-all not a clean no-op: err=%v blocked=%v env=%v own=%v diags=%+v",
			err, resNoOp.Blocked, resNoOp.EnvChanged, resNoOp.OwnChanged, resNoOp.Diagnostics)
	}
	// Top-level spec = {} preserved when sole actor deletes every spec leaf.
	soleDoc := objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{fld("only", lkal.Int(1))}})
	soleSt, err := ownership.Create(alice, allScope, soleDoc)
	if err != nil {
		t.Fatal(err)
	}
	resSole, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: allScope, CurrentDoc: soleDoc, CurrentState: soleSt,
		Declaration: objDoc("web", nil, &lkal.Record{}),
	})
	if err != nil || resSole.Blocked {
		t.Fatalf("sole retire-all: err=%v resErr=%v", err, resSole.Err())
	}
	if obs, _ := ownership.InspectDocPath(resSole.NextDoc, ownership.Path{"spec"}); obs.Kind != ownership.ObsRecord {
		t.Fatalf("top-level spec record must be preserved, got %+v", obs)
	}

	// Equal-value defaulted claim with no retired leaves: EnvChanged=false, OwnChanged=true.
	defDoc := objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{fld("d", lkal.Int(7))}})
	defSt := ownership.NewState(alice)
	defSt.Set(ownership.Path{"spec", "d"}, ownership.Entry{State: ownership.StateDefaulted})
	resDefEq, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: allScope, CurrentDoc: defDoc, CurrentState: defSt,
		Declaration: defDoc,
	})
	if err != nil || resDefEq.Blocked || resDefEq.EnvChanged || !resDefEq.OwnChanged {
		t.Fatalf("equal-value defaulted claim = (err=%v, blk=%v, env=%v, own=%v)", err, resDefEq.Blocked, resDefEq.EnvChanged, resDefEq.OwnChanged)
	}
	if e, _ := resDefEq.NextState.Get(ownership.Path{"spec", "d"}); e.State != ownership.StateOwned || e.Origin != ownership.OriginCreated {
		t.Fatalf("claimed defaulted = %+v, want (alice, created)", e)
	}

	// Updating a self-owned OriginModified leaf preserves OriginModified (no origin escalation).
	modDoc := objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{fld("m", lkal.String("v1"))}})
	modSt := ownership.NewState(alice)
	modSt.Set(ownership.Path{"spec", "m"}, ownership.Entry{State: ownership.StateOwned, Owner: alice, Origin: ownership.OriginModified})
	resModUpd, err := ownership.PlanApplyExact(ownership.PlanInput{
		Object: testObj, Actor: alice, Scope: allScope, CurrentDoc: modDoc, CurrentState: modSt,
		Declaration: objDoc("web", nil, &lkal.Record{Fields: []lkal.Field{fld("m", lkal.String("v2"))}}),
	})
	if err != nil || resModUpd.Blocked || !resModUpd.EnvChanged || resModUpd.OwnChanged {
		t.Fatalf("modified update = (err=%v, blk=%v, env=%v, own=%v)", err, resModUpd.Blocked, resModUpd.EnvChanged, resModUpd.OwnChanged)
	}
	if e, _ := resModUpd.NextState.Get(ownership.Path{"spec", "m"}); e.Origin != ownership.OriginModified {
		t.Fatalf("modified origin escalated: %+v", e)
	}
}

func TestPlanApplyExactRandomizedInvariants(t *testing.T) {
	rng := rand.New(rand.NewPCG(94, 0x0094))
	alice := ownership.ActorID("User:alice")
	bob := ownership.ActorID("User:bob")
	scope := ownership.RootScope(ownership.PermRegular)
	groups := []string{"a", "b", "c", "d"}
	keys := []string{"k1", "k2", "k3"}

	shuffleFields := func(r lkal.Record) lkal.Record {
		fs := slices.Clone(r.Fields)
		rng.Shuffle(len(fs), func(i, j int) { fs[i], fs[j] = fs[j], fs[i] })
		for i, f := range fs {
			if sub, ok := f.Value.(lkal.Record); ok {
				fs[i].Value = lkal.Record{Fields: slices.Clone(sub.Fields)}
				subFs := fs[i].Value.(lkal.Record).Fields
				rng.Shuffle(len(subFs), func(a, b int) { subFs[a], subFs[b] = subFs[b], subFs[a] })
			}
		}
		return lkal.Record{Fields: fs}
	}

	for iter := range 200 {
		st := ownership.NewState(alice)
		var grpFields []lkal.Field
		for _, g := range groups {
			var leafFields []lkal.Field
			for _, k := range keys {
				mode := rng.IntN(6)
				if mode == 0 {
					continue
				}
				v := lkal.Int(rng.IntN(3))
				leafFields = append(leafFields, fld(k, v))
				p := ownership.Path{"spec", "grp", g, k}
				switch mode {
				case 1:
					st.Set(p, ownership.Entry{State: ownership.StateOwned, Owner: alice, Origin: ownership.OriginCreated})
				case 2:
					st.Set(p, ownership.Entry{State: ownership.StateOwned, Owner: alice, Origin: ownership.OriginModified})
				case 3:
					st.Set(p, ownership.Entry{State: ownership.StateOwned, Owner: bob, Origin: ownership.OriginCreated})
				case 4:
					st.Set(p, ownership.Entry{State: ownership.StateDefaulted})
				case 5:
					st.Set(p, ownership.Entry{State: ownership.StateUnowned})
				}
			}
			if len(leafFields) > 0 {
				grpFields = append(grpFields, fld(g, lkal.Record{Fields: leafFields}))
			}
		}
		var specFields []lkal.Field
		if len(grpFields) > 0 {
			specFields = append(specFields, fld("grp", lkal.Record{Fields: grpFields}))
		}
		doc := objDoc("web", nil, &lkal.Record{Fields: specFields})

		var declGrp []lkal.Field
		for _, g := range groups {
			var leafFields []lkal.Field
			for _, k := range keys {
				if rng.IntN(3) == 0 {
					leafFields = append(leafFields, fld(k, lkal.Int(rng.IntN(3))))
				}
			}
			if len(leafFields) > 0 {
				declGrp = append(declGrp, fld(g, lkal.Record{Fields: leafFields}))
			}
		}
		var declSpec []lkal.Field
		if len(declGrp) > 0 {
			declSpec = append(declSpec, fld("grp", lkal.Record{Fields: declGrp}))
		}
		decl := objDoc("web", nil, &lkal.Record{Fields: declSpec})

		res, err := ownership.PlanApplyExact(ownership.PlanInput{
			Object: testObj, Actor: alice, Scope: scope,
			CurrentDoc: doc, CurrentState: st, CurrentOwnerRev: 1, Declaration: decl,
		})
		if err != nil {
			t.Fatalf("iter %d unexpected err: %v", iter, err)
		}

		// Never emits K604.
		for _, d := range res.Diagnostics {
			if d.Code == ownership.CodePruneRequired {
				t.Fatalf("iter %d emitted K604 in PlanApplyExact: %+v", iter, res.Diagnostics)
			}
		}

		// Deterministic across shuffled declaration fields.
		declShuf := objDoc("web", nil, &lkal.Record{Fields: shuffleFields(lkal.Record{Fields: declSpec}).Fields})
		resShuf, err := ownership.PlanApplyExact(ownership.PlanInput{
			Object: testObj, Actor: alice, Scope: scope,
			CurrentDoc: doc, CurrentState: st, CurrentOwnerRev: 1, Declaration: declShuf,
		})
		if err != nil || resShuf.Blocked != res.Blocked || !lkal.Equal(resShuf.NextDoc, res.NextDoc) || !resShuf.NextState.Equal(res.NextState) {
			t.Fatalf("iter %d not invariant to field shuffle", iter)
		}

		if res.Blocked {
			if !lkal.Equal(res.NextDoc, doc) || !res.NextState.Equal(st) {
				t.Fatalf("iter %d blocked plan mutated state", iter)
			}
			continue
		}

		// Foreign leaves and present self-modified leaves are never deleted from doc.
		for _, p := range st.SortedPaths() {
			e, _ := st.Get(p)
			if e.State == ownership.StateOwned && e.Owner == bob {
				beforeObs, _ := ownership.InspectDocPath(doc, p)
				afterObs, _ := ownership.InspectDocPath(res.NextDoc, p)
				if afterObs.Kind != beforeObs.Kind || !lkal.Equal(afterObs.Value, beforeObs.Value) {
					t.Fatalf("iter %d mutated foreign leaf %s", iter, p)
				}
				afterE, ok := res.NextState.Get(p)
				if !ok || !afterE.Equal(e) {
					t.Fatalf("iter %d mutated foreign entry %s", iter, p)
				}
			}
			if e.State == ownership.StateOwned && e.Owner == alice && e.Origin == ownership.OriginModified {
				afterObs, _ := ownership.InspectDocPath(res.NextDoc, p)
				if afterObs.Kind != ownership.ObsLeaf {
					t.Fatalf("iter %d deleted OriginModified leaf %s", iter, p)
				}
			}
		}

		// Idempotent fixed point on immediate re-application.
		res2, err := ownership.PlanApplyExact(ownership.PlanInput{
			Object: testObj, Actor: alice, Scope: scope,
			CurrentDoc: res.NextDoc, CurrentState: res.NextState, CurrentOwnerRev: 2, Declaration: decl,
		})
		if err != nil || res2.Blocked || res2.EnvChanged || res2.OwnChanged {
			t.Fatalf("iter %d re-apply not fixed point: err=%v blocked=%v env=%v own=%v",
				iter, err, res2.Blocked, res2.EnvChanged, res2.OwnChanged)
		}
	}
}
