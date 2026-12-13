package controller_test

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/nodehealth"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

type allowAllRefs struct{}

func (allowAllRefs) Authorize(refs.Request) bool { return true }

var (
	pAdmin     = identity.Principal{Type: "User", ID: "admin"}
	pWorkload  = identity.Principal{Type: "ServiceAccount", ID: "workload"}
	pPlacement = identity.Principal{Type: "ServiceAccount", ID: "unit-placement"}
	pRogue     = identity.Principal{Type: "User", ID: "rogue"}
)

func testScopeResolver(p identity.Principal, obj keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
	actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
	if err != nil {
		return "", ownership.Scope{}, err
	}
	switch p {
	case pAdmin, pRogue:
		return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
	case pWorkload:
		if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
			return ownership.ActorID(actor), work.WorkloadUnitScope(), nil
		}
		return ownership.ActorID(actor), ownership.RootScope(ownership.PermRegular), nil
	case pPlacement:
		if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
			return ownership.ActorID(actor), work.PlacementUnitScope(), nil
		}
		return "", ownership.Scope{}, errors.New("unit-placement only writes unit objects")
	default:
		return "", ownership.Scope{}, errors.New("unknown principal")
	}
}

type testCluster struct {
	root    *memstore.Store
	tenants *tenant.Registry
	nodes   *liveness.Registry
	health  *nodehealth.Registry
	view    tenant.Store
	objects *resource.Objects
	backend *controller.ObjectsBackend
	clock   *sim.FakeClock
	rand    sim.Rand
}

func newTestCluster(t *testing.T, tenantName string, seed uint64) *testCluster {
	t.Helper()
	ctx := context.Background()
	root := memstore.New()
	tReg := tenant.NewRegistry(root)
	if err := tReg.Register(ctx, tenantName); err != nil {
		t.Fatalf("register tenant %q: %v", tenantName, err)
	}
	view, err := tReg.View(ctx, tenantName)
	if err != nil {
		t.Fatalf("open tenant view %q: %v", tenantName, err)
	}
	clk := sim.NewFakeClock(time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC))
	rnd := sim.NewDetRand(seed)
	objs := resource.NewObjects(view, resource.Config{
		Now:           clk.Now,
		Rand:          sim.RandReader(rnd),
		Tenant:        tenantName,
		Schemas:       work.Schemas(),
		Authorizer:    allowAllRefs{},
		ScopeResolver: testScopeResolver,
	})
	nReg := liveness.NewRegistryWithClock(root, clk)
	hReg := nodehealth.NewRegistryWithClock(root, clk)
	backend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
		tenantName: {Objects: objs, Store: view},
	}, nReg, hReg)
	return &testCluster{
		root:    root,
		tenants: tReg,
		nodes:   nReg,
		health:  hReg,
		view:    view,
		objects: objs,
		backend: backend,
		clock:   clk,
		rand:    rnd,
	}
}

func (tc *testCluster) addReadyNode(t *testing.T, name string) liveness.Record {
	t.Helper()
	ctx := context.Background()
	rec, err := tc.nodes.Register(ctx, name, []string{"rack-1"}, 1000)
	if err != nil {
		t.Fatalf("register node %q: %v", name, err)
	}
	out, err := tc.nodes.SetReady(ctx, rec, 2000)
	if err != nil || out != liveness.Committed {
		t.Fatalf("SetReady(%s) = (%v, %v)", name, out, err)
	}
	rec, err = tc.nodes.Get(ctx, name)
	if err != nil {
		t.Fatalf("get node %q: %v", name, err)
	}
	return rec
}

func (tc *testCluster) markNodeEvictable(t *testing.T, name string, totalNodes int) {
	t.Helper()
	ctx := context.Background()
	rec, err := tc.nodes.Get(ctx, name)
	if err != nil {
		t.Fatalf("get node %q: %v", name, err)
	}
	if rec.State == detector.StateReady {
		out, err := tc.nodes.SetNotReady(ctx, rec, 3000)
		if err != nil || out != liveness.Committed {
			t.Fatalf("SetNotReady(%s) = (%v, %v)", name, out, err)
		}
		rec, err = tc.nodes.Get(ctx, name)
		if err != nil {
			t.Fatalf("get node %q after NotReady: %v", name, err)
		}
	}
	out, err := tc.nodes.GrantEviction(ctx, rec, 4000, totalNodes)
	if err != nil || out != liveness.Committed {
		t.Fatalf("GrantEviction(%s) = (%v, %v)", name, out, err)
	}
}

func makeWorkloadEnv(name string, replicas int64, image string, refMap map[string]lkal.Ref) lkal.Record {
	spec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
		Replicas: replicas,
		Template: singleContainerTemplate(image),
		Refs:     refMap,
	})
	if err != nil {
		panic(err)
	}
	return controller.BuildSpecEnvelope(keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: name}, 0, spec)
}

func TestClassifyWriteErrorAndDecideRetry(t *testing.T) {
	retryCAS := []struct {
		name string
		err  error
	}{
		{"envelope meta/revision conflict", &envelope.Error{Kind: envelope.ErrConflict, Path: "meta/revision", Detail: "concurrent modification"}},
		{"patch meta/revision conflict", &patch.Error{Kind: patch.Conflict, Path: "meta/revision", Detail: "test value mismatch"}},
		{"wire KindCasConflict", &wire.Error{Kind: wire.KindCasConflict, Status: 409, Path: "meta/revision", Message: "conflict"}},
		{"wrapped wire ErrCasConflict", fmt.Errorf("http: %w", wire.ErrCasConflict)},
	}
	for _, tc := range retryCAS {
		if got := controller.ClassifyWriteError(tc.err); got != controller.DispositionRetryCAS {
			t.Errorf("ClassifyWriteError(%s) = %v, want DispositionRetryCAS", tc.name, got)
		}
	}

	indeterminate := []struct {
		name string
		err  error
	}{
		{"ownership K502", &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "indeterminate"}},
		{"wire K502", &wire.Error{Kind: wire.KindUnavailable, Status: 503, Code: ownership.CodeIndeterminateOutcome, Message: "indeterminate"}},
	}
	for _, tc := range indeterminate {
		if got := controller.ClassifyWriteError(tc.err); got != controller.DispositionReReadOnIndeterminate {
			t.Errorf("ClassifyWriteError(%s) = %v, want DispositionReReadOnIndeterminate", tc.name, got)
		}
	}

	failClosed := []struct {
		name string
		err  error
	}{
		{"nil", nil},
		{"K201", &ownership.Error{Code: ownership.CodeOwnershipConflict}},
		{"K202", &ownership.Error{Code: ownership.CodeStructureConflict}},
		{"K203", &ownership.Error{Code: ownership.CodeExternalDrift}},
		{"K204", &ownership.Error{Code: ownership.CodeMigrationRequired}},
		{"K206", &ownership.Error{Code: ownership.CodeUnownedValueConflict}},
		{"K401", &ownership.Error{Code: ownership.CodePolicyDenied}},
		{"K101", &ownership.Error{Code: ownership.CodeInvalidInput}},
		{"K102", &ownership.Error{Code: ownership.CodeEmptyRecordNotSupported}},
		{"non-revision patch conflict", &patch.Error{Kind: patch.Conflict, Path: "spec/replicas"}},
		{"wire KindConflict K201", &wire.Error{Kind: wire.KindConflict, Status: 409, Code: ownership.CodeOwnershipConflict, Message: "conflict"}},
		{"wire KindCasConflict with bogus code", &wire.Error{Kind: wire.KindCasConflict, Status: 409, Code: ownership.CodeOwnershipConflict, Message: "conflict"}},
		{"wire KindForbidden", &wire.Error{Kind: wire.KindForbidden, Status: 403, Message: "forbidden"}},
		{"wire KindUnprocessable", &wire.Error{Kind: wire.KindUnprocessable, Status: 422, Message: "bad"}},
		{"wire KindRefKind", &wire.Error{Kind: wire.KindRefKind, Status: 422, Message: "bad kind"}},
		{"wire KindRefNotFound", &wire.Error{Kind: wire.KindRefNotFound, Status: 422, Message: "missing ref"}},
		{"resource ErrExists", resource.ErrExists},
		{"tenant ErrTerminating", tenant.ErrTerminating},
		{"tenant ErrFenced", tenant.ErrFenced},
		{"ErrOutOfScope", controller.ErrOutOfScope},
	}
	for _, tc := range failClosed {
		if got := controller.ClassifyWriteError(tc.err); got != controller.DispositionFailClosed {
			t.Errorf("ClassifyWriteError(%s) = %v, want DispositionFailClosed", tc.name, got)
		}
	}

	if controller.DecideRetry(controller.ErrorClassCASConflict) != controller.DispositionRetryCAS {
		t.Fatal("DecideRetry(CASConflict) mismatch")
	}
	if controller.DecideRetry(controller.ErrorClassIndeterminate) != controller.DispositionReReadOnIndeterminate {
		t.Fatal("DecideRetry(Indeterminate) mismatch")
	}
	if controller.DecideRetry(controller.ErrorClassOwnershipConflict) != controller.DispositionFailClosed {
		t.Fatal("DecideRetry(OwnershipConflict) mismatch")
	}

	casEnvelope := &envelope.Error{Kind: envelope.ErrConflict, Path: resource.RevisionPath, Detail: "concurrent modification"}
	casPatch := &patch.Error{Kind: patch.Conflict, Path: resource.RevisionPath, Detail: "test value mismatch"}
	casWire := &wire.Error{Kind: wire.KindCasConflict, Status: 409, Path: resource.RevisionPath, Message: "conflict"}
	k502Own := &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "indeterminate"}
	k502Wire := &wire.Error{Kind: wire.KindUnavailable, Status: 503, Code: ownership.CodeIndeterminateOutcome, Message: "indeterminate"}

	classCases := []struct {
		name      string
		err       error
		wantClass controller.ErrorClass
	}{
		{"cas/envelope", casEnvelope, controller.ErrorClassCASConflict},
		{"cas/patch", casPatch, controller.ErrorClassCASConflict},
		{"cas/wire", casWire, controller.ErrorClassCASConflict},
		{"cas/wrapped_wire_sentinel", fmt.Errorf("http: %w", wire.ErrCasConflict), controller.ErrorClassCASConflict},
		{"cas/joined_with_failclosed", errors.Join(resource.ErrExists, casEnvelope), controller.ErrorClassCASConflict},

		{"indeterminate/ownership", k502Own, controller.ErrorClassIndeterminate},
		{"indeterminate/wire", k502Wire, controller.ErrorClassIndeterminate},
		{"indeterminate/wrapped_sentinel", fmt.Errorf("apply: %w", ownership.ErrIndeterminateOutcome), controller.ErrorClassIndeterminate},
		{"indeterminate/joined_beats_cas", errors.Join(casEnvelope, k502Own), controller.ErrorClassIndeterminate},

		{"ownership/K201", &ownership.Error{Code: ownership.CodeOwnershipConflict}, controller.ErrorClassOwnershipConflict},
		{"ownership/K202", &ownership.Error{Code: ownership.CodeStructureConflict}, controller.ErrorClassOwnershipConflict},
		{"ownership/K203", &ownership.Error{Code: ownership.CodeExternalDrift}, controller.ErrorClassOwnershipConflict},
		{"ownership/K204", &ownership.Error{Code: ownership.CodeMigrationRequired}, controller.ErrorClassOwnershipConflict},
		{"ownership/K206", &ownership.Error{Code: ownership.CodeUnownedValueConflict}, controller.ErrorClassOwnershipConflict},
		{"ownership/wire_conflict_K201", &wire.Error{Kind: wire.KindConflict, Status: 409, Code: ownership.CodeOwnershipConflict, Message: "conflict"}, controller.ErrorClassOwnershipConflict},
		{"ownership/wire_cas_with_K201", &wire.Error{Kind: wire.KindCasConflict, Status: 409, Code: ownership.CodeOwnershipConflict, Message: "conflict"}, controller.ErrorClassOwnershipConflict},
		{"ownership/wrapped_sentinel", fmt.Errorf("apply: %w", ownership.ErrOwnershipConflict), controller.ErrorClassOwnershipConflict},
		{"ownership/joined", errors.Join(errors.New("ctx"), &ownership.Error{Code: ownership.CodeStructureConflict}), controller.ErrorClassOwnershipConflict},

		{"policy/K401", &ownership.Error{Code: ownership.CodePolicyDenied}, controller.ErrorClassPolicyDenied},
		{"policy/wire_forbidden", &wire.Error{Kind: wire.KindForbidden, Status: 403, Message: "forbidden"}, controller.ErrorClassPolicyDenied},
		{"policy/wire_unauthorized", &wire.Error{Kind: wire.KindUnauthorized, Status: 401, Message: "unauthorized"}, controller.ErrorClassPolicyDenied},
		{"policy/refs_denied", &refs.Error{Kind: refs.ErrDenied, Detail: "denied"}, controller.ErrorClassPolicyDenied},
		{"policy/envelope_forbidden", &envelope.Error{Kind: envelope.ErrForbidden, Detail: "forbidden"}, controller.ErrorClassPolicyDenied},
		{"policy/patch_forbidden", &patch.Error{Kind: patch.Forbidden, Path: "spec/replicas"}, controller.ErrorClassPolicyDenied},
		{"policy/wrapped_sentinel", fmt.Errorf("authz: %w", ownership.ErrPolicyDenied), controller.ErrorClassPolicyDenied},
		{"policy/joined", errors.Join(errors.New("ctx"), &wire.Error{Kind: wire.KindForbidden, Status: 403, Message: "denied"}), controller.ErrorClassPolicyDenied},

		{"invalid/K101", &ownership.Error{Code: ownership.CodeInvalidInput}, controller.ErrorClassInvalidInput},
		{"invalid/K102", &ownership.Error{Code: ownership.CodeEmptyRecordNotSupported}, controller.ErrorClassInvalidInput},
		{"invalid/wire_unprocessable", &wire.Error{Kind: wire.KindUnprocessable, Status: 422, Message: "bad"}, controller.ErrorClassInvalidInput},
		{"invalid/wire_ref_kind", &wire.Error{Kind: wire.KindRefKind, Status: 422, Message: "bad kind"}, controller.ErrorClassInvalidInput},
		{"invalid/wire_ref_not_found", &wire.Error{Kind: wire.KindRefNotFound, Status: 422, Message: "missing ref"}, controller.ErrorClassInvalidInput},
		{"invalid/refs_malformed", &refs.Error{Kind: refs.ErrMalformed, Detail: "bad ref"}, controller.ErrorClassInvalidInput},
		{"invalid/refs_kind", &refs.Error{Kind: refs.ErrKind, Detail: "bad kind"}, controller.ErrorClassInvalidInput},
		{"invalid/refs_not_found", &refs.Error{Kind: refs.ErrNotFound, Detail: "missing target"}, controller.ErrorClassInvalidInput},
		{"invalid/envelope_malformed", &envelope.Error{Kind: envelope.ErrMalformed, Path: "meta/name"}, controller.ErrorClassInvalidInput},
		{"invalid/patch_malformed", &patch.Error{Kind: patch.Malformed, Path: "bad"}, controller.ErrorClassInvalidInput},
		{"invalid/store_too_large", store.ErrTooLarge, controller.ErrorClassInvalidInput},
		{"invalid/store_invalid_arg", store.ErrInvalidArgument, controller.ErrorClassInvalidInput},
		{"invalid/wrapped", fmt.Errorf("req: %w", &ownership.Error{Code: ownership.CodeInvalidInput}), controller.ErrorClassInvalidInput},
		{"invalid/joined", errors.Join(errors.New("ctx"), store.ErrInvalidArgument), controller.ErrorClassInvalidInput},

		{"non_rev_patch/direct", &patch.Error{Kind: patch.Conflict, Path: "spec/replicas"}, controller.ErrorClassNonRevisionPatchConflict},
		{"non_rev_patch/wrapped", fmt.Errorf("patch: %w", &patch.Error{Kind: patch.Conflict, Path: "status/phase"}), controller.ErrorClassNonRevisionPatchConflict},
		{"non_rev_patch/joined", errors.Join(errors.New("ctx"), &patch.Error{Kind: patch.Conflict, Path: "spec/replicas"}), controller.ErrorClassNonRevisionPatchConflict},

		{"exists/direct", resource.ErrExists, controller.ErrorClassExists},
		{"exists/wrapped", fmt.Errorf("create: %w", resource.ErrExists), controller.ErrorClassExists},
		{"exists/joined", errors.Join(errors.New("ctx"), resource.ErrExists), controller.ErrorClassExists},

		{"tenant/terminating", tenant.ErrTerminating, controller.ErrorClassTenantLifecycle},
		{"tenant/fenced", tenant.ErrFenced, controller.ErrorClassTenantLifecycle},
		{"tenant/not_registered", tenant.ErrNotRegistered, controller.ErrorClassTenantLifecycle},
		{"tenant/wrapped", fmt.Errorf("tenant: %w", tenant.ErrFenced), controller.ErrorClassTenantLifecycle},
		{"tenant/joined", errors.Join(errors.New("ctx"), tenant.ErrTerminating), controller.ErrorClassTenantLifecycle},

		{"out_of_scope/direct", controller.ErrOutOfScope, controller.ErrorClassOutOfScope},
		{"out_of_scope/wrapped", fmt.Errorf("scope: %w", controller.ErrOutOfScope), controller.ErrorClassOutOfScope},
		{"out_of_scope/joined", errors.Join(errors.New("ctx"), controller.ErrOutOfScope), controller.ErrorClassOutOfScope},

		{"other_fatal/nil", nil, controller.ErrorClassOtherFatal},
		{"other_fatal/stale_term", leader.ErrStaleTerm, controller.ErrorClassOtherFatal},
		{"other_fatal/wrapped_stale_term", fmt.Errorf("fence: %w", leader.ErrStaleTerm), controller.ErrorClassOtherFatal},
		{"other_fatal/joined_stale_term_beats_k502", errors.Join(leader.ErrStaleTerm, k502Own), controller.ErrorClassOtherFatal},
		{"other_fatal/joined_stale_term_beats_cas", errors.Join(leader.ErrStaleTerm, casEnvelope), controller.ErrorClassOtherFatal},
		{"other_fatal/uncompleted_doc", controller.ErrUncompletedDocument, controller.ErrorClassOtherFatal},
		{"other_fatal/corrupt", resource.ErrCorrupt, controller.ErrorClassOtherFatal},
		{"other_fatal/refs_internal", &refs.Error{Kind: refs.ErrInternal, Detail: "corrupt stored ref"}, controller.ErrorClassOtherFatal},
		{"other_fatal/refs_unknown", &refs.Error{Kind: refs.ErrorKind(99), Detail: "unknown"}, controller.ErrorClassOtherFatal},
		{"other_fatal/read_failed", resource.ErrReadFailed, controller.ErrorClassOtherFatal},
		{"other_fatal/unknown", errors.New("unexpected fatal"), controller.ErrorClassOtherFatal},
	}

	seenClasses := make(map[controller.ErrorClass]bool)
	for _, tc := range classCases {
		gotClass := controller.ClassifyErrorClassForTest(tc.err)
		if gotClass != tc.wantClass {
			t.Errorf("classifyErrorClass(%s) = %v, want %v", tc.name, gotClass, tc.wantClass)
		}
		seenClasses[tc.wantClass] = true
		wantDisp := controller.DecideRetry(gotClass)
		if gotDisp := controller.ClassifyWriteError(tc.err); gotDisp != wantDisp {
			t.Errorf("ClassifyWriteError(%s) = %v, want DecideRetry(%v) = %v", tc.name, gotDisp, gotClass, wantDisp)
		}
	}
	for _, cls := range []controller.ErrorClass{
		controller.ErrorClassCASConflict,
		controller.ErrorClassIndeterminate,
		controller.ErrorClassOwnershipConflict,
		controller.ErrorClassPolicyDenied,
		controller.ErrorClassInvalidInput,
		controller.ErrorClassNonRevisionPatchConflict,
		controller.ErrorClassExists,
		controller.ErrorClassTenantLifecycle,
		controller.ErrorClassOutOfScope,
		controller.ErrorClassOtherFatal,
	} {
		if !seenClasses[cls] {
			t.Errorf("ErrorClass %v not covered in classifyErrorClass table", cls)
		}
	}
}

type allowBindingForHash struct{ allowHash string }

func (a allowBindingForHash) AllowBinding(_ string, req controller.Request) bool {
	return req.IdentityHash == a.allowHash
}

func TestInScopeEnforcementAndDisjointness(t *testing.T) {
	ctx := context.Background()
	tc := newTestCluster(t, "acme", 7)

	wlScope := controller.WorkloadControllerScope("acme")
	plScope := controller.UnitPlacementControllerScope("acme")
	if !controller.ScopesDisjoint(wlScope, plScope) {
		t.Fatal("expected workload and unit-placement scopes to be disjoint")
	}
	if controller.ScopesDisjoint(wlScope, wlScope) {
		t.Fatal("expected identical workload scopes not to be disjoint")
	}
	// If placement also claimed Delete or spec/containers, scopes must NOT be disjoint.
	badPl := plScope
	badPl.Writes = append(slices.Clone(plScope.Writes), controller.WritePerm{
		Group: work.GroupWork, Kind: work.KindUnit, Entrance: controller.EntranceSpec, Verb: controller.VerbDelete,
	})
	if controller.ScopesDisjoint(wlScope, badPl) {
		t.Fatal("expected duplicate Delete on same kind to fail ScopesDisjoint")
	}

	// Verify all 9 rules of WorkloadControllerScope allow writes and forbid spec/placement and retired spec/template.
	unitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
	allowedWorkloadPaths := []ownership.Path{
		{"spec", "owner"},
		{"spec", "containers", "main", "order"},
		{"spec", "containers", "main", "image"},
		{"spec", "containers", "main", "env", "K"},
		{"spec", "containers", "main", "mounts", "cfg", "destination"},
		{"spec", "runtimeClass"},
		{"spec", "restart"},
		{"spec", "stopGraceMs"},
		{"spec", "backoffBaseMs"},
		{"spec", "backoffMaxMs"},
		{"spec", "backoffResetMs"},
		{"spec", "refs", "cfg"},
	}
	for _, p := range allowedWorkloadPaths {
		req := controller.Request{
			Tenant:    "acme",
			Object:    unitObj,
			Entrance:  controller.EntranceSpec,
			Verb:      controller.VerbApply,
			LeafPaths: []ownership.Path{p},
		}
		if err := controller.InScope(wlScope, req); err != nil {
			t.Errorf("workload apply on %s: InScope = %v, want nil", p.String(), err)
		}
	}
	forbiddenWorkloadPaths := []ownership.Path{
		{"spec", "placement", "node"},
		{"spec", "placement", "epoch"},
		{"spec", "template", "image"},
		{"spec", "runtimeClass", "extra"},
		{"spec", "restart", "extra"},
	}
	for _, p := range forbiddenWorkloadPaths {
		req := controller.Request{
			Tenant:    "acme",
			Object:    unitObj,
			Entrance:  controller.EntranceSpec,
			Verb:      controller.VerbApply,
			LeafPaths: []ownership.Path{p},
		}
		if err := controller.InScope(wlScope, req); !errors.Is(err, controller.ErrOutOfScope) {
			t.Errorf("workload apply on %s: InScope = %v, want ErrOutOfScope", p.String(), err)
		}
	}

	// Negative tests for InScope.
	placementSpec := lkal.Record{Fields: []lkal.Field{{Key: "placement", Value: lkal.Record{Fields: []lkal.Field{
		{Key: "node", Value: lkal.String("n1")},
		{Key: "epoch", Value: lkal.Int(1)},
	}}}}}
	placementDecl := controller.BuildSpecEnvelope(unitObj, 1, placementSpec)
	containersSpec, _ := work.EncodeUnitSpec(work.UnitSpec{Containers: singleContainer("alpine")})
	containersDecl := controller.BuildSpecEnvelope(unitObj, 1, containersSpec)

	badReqs := []struct {
		name  string
		scope controller.ControllerScope
		req   controller.Request
	}{
		{
			name:  "cross-tenant read",
			scope: wlScope,
			req:   controller.Request{Tenant: "other", Object: keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}, Verb: controller.VerbGet},
		},
		{
			name:  "workload reads /sys/nodes",
			scope: wlScope,
			req:   controller.Request{SysResource: controller.SysNodes, Verb: controller.VerbList},
		},
		{
			name:  "placement writes /sys/nodes",
			scope: plScope,
			req:   controller.Request{SysResource: controller.SysNodes, Verb: controller.VerbApply},
		},
		{
			name:  "workload writes unit spec/placement",
			scope: wlScope,
			req:   controller.Request{Tenant: "acme", Object: unitObj, Entrance: controller.EntranceSpec, Verb: controller.VerbApply, Declaration: &placementDecl},
		},
		{
			name:  "placement writes unit spec/containers",
			scope: plScope,
			req:   controller.Request{Tenant: "acme", Object: unitObj, Entrance: controller.EntranceSpec, Verb: controller.VerbApply, Declaration: &containersDecl},
		},
		{
			name:  "placement deletes unit",
			scope: plScope,
			req:   controller.Request{Tenant: "acme", Object: keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}, Entrance: controller.EntranceSpec, Verb: controller.VerbDelete},
		},
		{
			name:  "placement patches unit status/phase (outside Scheduled/Evicted prefixes)",
			scope: plScope,
			req:   controller.Request{Tenant: "acme", Object: keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}, Entrance: controller.EntranceStatus, Verb: controller.VerbPatchStatus, StatusPaths: []ownership.Path{{"status", "phase"}}},
		},
		{
			name:  "placement reads workload directly (non-primary)",
			scope: plScope,
			req:   controller.Request{Tenant: "acme", Object: keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}, Verb: controller.VerbGet},
		},
		{
			name:  "workload lists secrets directly (non-primary)",
			scope: wlScope,
			req:   controller.Request{Tenant: "acme", Object: keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret}, Verb: controller.VerbList},
		},
		{
			name:  "workload reads unreferenced secret without RefProof",
			scope: wlScope,
			req:   controller.Request{Tenant: "acme", Object: keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "s1"}, Verb: controller.VerbGet},
		},
	}
	for _, br := range badReqs {
		if err := controller.InScope(br.scope, br.req); !errors.Is(err, controller.ErrOutOfScope) {
			t.Errorf("%s: InScope = %v, want ErrOutOfScope", br.name, err)
		}
	}

	// Verify intra-tenant Ref-based read boundary end-to-end (both back-ref index AND source spec verified).
	secSpec, _ := work.EncodeSecretSpec(work.SecretSpec{Data: map[string]string{"pw": "ok"}})
	if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "s-ref"}, 0, secSpec)); err != nil {
		t.Fatalf("create s-ref: %v", err)
	}
	if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "s-unref"}, 0, secSpec)); err != nil {
		t.Fatalf("create s-unref: %v", err)
	}
	wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("app", 1, "alpine", map[string]lkal.Ref{"db": {"secret", "s-ref"}}))
	if err != nil {
		t.Fatalf("create workload: %v", err)
	}

	wlClient, err := controller.NewScopedClient(controller.ClientConfig{
		Scope:     wlScope,
		Principal: pWorkload,
		Backend:   tc.backend,
		Clock:     tc.clock,
		Rand:      tc.rand,
	})
	if err != nil {
		t.Fatalf("NewScopedClient: %v", err)
	}
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "app"}
	refSecObj := keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "s-ref"}
	unrefSecObj := keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "s-unref"}

	// Referenced secret succeeds via GetReferenced.
	if _, ok, err := wlClient.GetReferenced(ctx, "acme", refSecObj, wlObj); err != nil || !ok {
		t.Fatalf("GetReferenced(s-ref) = (%v, %v), want (true, nil)", ok, err)
	}
	// Unreferenced secret fails with ErrOutOfScope.
	if _, _, err := wlClient.GetReferenced(ctx, "acme", unrefSecObj, wlObj); !errors.Is(err, controller.ErrOutOfScope) {
		t.Fatalf("GetReferenced(s-unref) = %v, want ErrOutOfScope", err)
	}
	// Forged back-ref index entry without corresponding Ref in source spec MUST STILL fail (ADR 0026 D8)!
	forgedBR, err := (keyspace.Key{
		Family: keyspace.FamilyBackRef,
		Tenant: "acme",
		Object: unrefSecObj,
		Source: wlObj,
	}).Rel()
	if err != nil {
		t.Fatalf("forged back-ref key: %v", err)
	}
	if _, _, err := tc.view.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: forgedBR, Value: []byte{}}}); err != nil {
		t.Fatalf("inject forged back-ref: %v", err)
	}
	if _, _, err := wlClient.GetReferenced(ctx, "acme", unrefSecObj, wlObj); !errors.Is(err, controller.ErrOutOfScope) {
		t.Fatalf("GetReferenced(forged back-ref without source spec Ref) = %v, want ErrOutOfScope", err)
	}
	// Missing back-ref even when SourceDoc contains Ref MUST fail too!
	if err := controller.InScope(wlScope, controller.Request{
		Tenant: "acme",
		Object: refSecObj,
		Verb:   controller.VerbGet,
		RefProof: &controller.RefProof{
			Source:         wlObj,
			BackRefPresent: false,
			SourceDoc:      wlDoc,
		},
	}); !errors.Is(err, controller.ErrOutOfScope) {
		t.Fatalf("InScope(BackRefPresent=false) = %v, want ErrOutOfScope", err)
	}

	// Extensible BindingChecker hook for future cross-tenant bindings.
	extScope := wlScope
	extScope.Bindings = allowBindingForHash{allowHash: strings.Repeat("a", 64)}
	if err := controller.InScope(extScope, controller.Request{
		Tenant:       "other-tenant",
		Object:       keyspace.Object{Group: work.GroupCore, Kind: work.KindConfigMap, Name: "shared"},
		Verb:         controller.VerbGet,
		IdentityHash: strings.Repeat("a", 64),
	}); err != nil {
		t.Fatalf("InScope with matching BindingChecker = %v, want nil", err)
	}
}

// faultBackend wraps a Backend to inject scripted CAS conflicts, K502 indeterminate outcomes,
// or non-retryable errors while counting exact backend write calls.
type faultBackend struct {
	controller.Backend
	mu              sync.Mutex
	getCalls        int
	applyCalls      int
	pruneCalls      int
	applyExactCalls int
	deleteCalls     int
	statusCalls     int
	patchCalls      int
	onGet           func(call int, ctx context.Context, tenantName string, obj keyspace.Object) (lkal.Record, bool, error)
	onApply         func(call int, ctx context.Context, tenantName string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error)
	onPrune         func(call int, ctx context.Context, tenantName string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error)
	onApplyExact    func(call int, ctx context.Context, tenantName string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error)
	onDelete        func(call int, ctx context.Context, tenantName string, obj keyspace.Object, rev int64) error
	onPatch         func(call int, ctx context.Context, tenantName string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error)
	onStatusCall    func(call int, ctx context.Context, tenantName string, cand lkal.Record) (lkal.Record, error)
}

func (f *faultBackend) Get(ctx context.Context, tenantName string, obj keyspace.Object) (lkal.Record, bool, error) {
	f.mu.Lock()
	f.getCalls++
	n := f.getCalls
	fn := f.onGet
	f.mu.Unlock()
	if fn != nil {
		return fn(n, ctx, tenantName, obj)
	}
	return f.Backend.Get(ctx, tenantName, obj)
}

func (f *faultBackend) Apply(ctx context.Context, tenantName string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	f.mu.Lock()
	f.applyCalls++
	n := f.applyCalls
	fn := f.onApply
	f.mu.Unlock()
	if fn != nil {
		return fn(n, ctx, tenantName, p, decl, opts)
	}
	return f.Backend.Apply(ctx, tenantName, p, decl, opts)
}

func (f *faultBackend) Prune(ctx context.Context, tenantName string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	f.mu.Lock()
	f.pruneCalls++
	n := f.pruneCalls
	fn := f.onPrune
	f.mu.Unlock()
	if fn != nil {
		return fn(n, ctx, tenantName, p, decl, opts)
	}
	return f.Backend.Prune(ctx, tenantName, p, decl, opts)
}

func (f *faultBackend) ApplyExact(ctx context.Context, tenantName string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	f.mu.Lock()
	f.applyExactCalls++
	n := f.applyExactCalls
	fn := f.onApplyExact
	f.mu.Unlock()
	if fn != nil {
		return fn(n, ctx, tenantName, p, decl, opts)
	}
	return f.Backend.ApplyExact(ctx, tenantName, p, decl, opts)
}

func (f *faultBackend) Delete(ctx context.Context, tenantName string, obj keyspace.Object, rev int64) error {
	f.mu.Lock()
	f.deleteCalls++
	n := f.deleteCalls
	fn := f.onDelete
	f.mu.Unlock()
	if fn != nil {
		return fn(n, ctx, tenantName, obj, rev)
	}
	return f.Backend.Delete(ctx, tenantName, obj, rev)
}

func (f *faultBackend) UpdateStatus(ctx context.Context, tenantName string, cand lkal.Record) (lkal.Record, error) {
	f.mu.Lock()
	f.statusCalls++
	n := f.statusCalls
	fn := f.onStatusCall
	f.mu.Unlock()
	if fn != nil {
		return fn(n, ctx, tenantName, cand)
	}
	return f.Backend.UpdateStatus(ctx, tenantName, cand)
}

func (f *faultBackend) PatchStatus(ctx context.Context, tenantName string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
	f.mu.Lock()
	f.patchCalls++
	n := f.patchCalls
	fn := f.onPatch
	f.mu.Unlock()
	if fn != nil {
		return fn(n, ctx, tenantName, obj, ops)
	}
	return f.Backend.PatchStatus(ctx, tenantName, obj, ops)
}

func TestRoCConvergenceFailClosedAndK502Idempotency(t *testing.T) {
	t.Run("ConvergesUnderInjectedCASConflictsAndExhaustsAtMax5", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			tc := newTestCluster(t, "acme", 11)
			wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
			if err != nil {
				t.Fatalf("create workload: %v", err)
			}
			wlUID := controller.EnvelopeUID(wlDoc)
			uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
			unitSpecV1, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
				OwnerUID:   wlUID,
				Containers: singleContainer("v1"),
			})
			if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, unitSpecV1), resource.ApplyOptions{}); err != nil {
				t.Fatalf("seed unit: %v", err)
			}

			// Fail first 3 Apply calls with transient CAS conflict, then succeed on 4th.
			fb := &faultBackend{Backend: tc.backend}
			fb.onApply = func(call int, ctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
				if call <= 3 {
					return resource.ApplyResult{}, &envelope.Error{Kind: envelope.ErrConflict, Path: "meta/revision", Detail: "injected CAS conflict"}
				}
				return tc.backend.Apply(ctx, tn, p, decl, opts)
			}

			// Inside synctest.Test, default Clock (nil) uses the virtual bubble clock.
			client, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   fb,
				Rand:      sim.NewDetRand(99),
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			unitSpecV2, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
				OwnerUID:   wlUID,
				Containers: singleContainer("v2"),
			})
			out, err := client.CheckThenApply(ctx, "acme", uObj, nil, func(_ *lkal.Record) (lkal.Record, bool, error) {
				return unitSpecV2, true, nil
			})
			if err != nil || !out.Applied || out.Attempts != 4 {
				t.Fatalf("CheckThenApply under 3 CAS conflicts = (%+v, %v), want Applied=true Attempts=4", out, err)
			}

			// Exhaust retry budget (>5 consecutive CAS conflicts) -> ErrConflictBudgetExhausted with 6 total attempts (1 + 5 retries).
			fb.applyCalls = 0
			fb.onApply = func(_ int, _ context.Context, _ string, _ identity.Principal, _ lkal.Record, _ resource.ApplyOptions) (resource.ApplyResult, error) {
				return resource.ApplyResult{}, &wire.Error{Kind: wire.KindCasConflict, Status: 409, Path: "meta/revision", Message: "always stale"}
			}
			out, err = client.CheckThenApply(ctx, "acme", uObj, nil, func(_ *lkal.Record) (lkal.Record, bool, error) {
				return unitSpecV2, true, nil
			})
			if !errors.Is(err, controller.ErrConflictBudgetExhausted) || out.Attempts != 6 {
				t.Fatalf("exhausted RoC = (attempts=%d, err=%v), want ErrConflictBudgetExhausted after 6 attempts", out.Attempts, err)
			}
			var wireErr *wire.Error
			if !errors.Is(err, wire.ErrCasConflict) || !errors.As(err, &wireErr) || wireErr.Kind != wire.KindCasConflict {
				t.Fatalf("exhausted RoC err %v must unwrap underlying wire CAS conflict via errors.Is/errors.As", err)
			}
		})
	})

	t.Run("ZeroRetriesOnSemanticAndNonCASFailures", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 13)
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		wlUID := controller.EnvelopeUID(wlDoc)
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		unitSpecV1, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   wlUID,
			Containers: singleContainer("v1"),
		})
		if _, err := tc.objects.Apply(ctx, pRogue, controller.BuildSpecEnvelope(uObj, 0, unitSpecV1), resource.ApplyOptions{}); err != nil {
			t.Fatalf("rogue seed unit: %v", err)
		}

		// Real K201 ownership conflict from Objects.Apply -> MUST stop in 1 call (0 retries)!
		fbReal := &faultBackend{Backend: tc.backend}
		wlClientReal, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.WorkloadControllerScope("acme"),
			Principal: pWorkload,
			Backend:   fbReal,
			Clock:     tc.clock,
			Rand:      tc.rand,
		})
		unitSpecV2, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   wlUID,
			Containers: singleContainer("v2"),
		})
		out, err := wlClientReal.CheckThenApply(ctx, "acme", uObj, nil, func(_ *lkal.Record) (lkal.Record, bool, error) {
			return unitSpecV2, true, nil
		})
		if !errors.Is(err, ownership.ErrOwnershipConflict) || fbReal.applyCalls != 1 || out.Attempts != 1 {
			t.Fatalf("real K201 = (calls=%d attempts=%d err=%v), want 1 call (0 retries) K201", fbReal.applyCalls, out.Attempts, err)
		}

		// All other fail-closed errors MUST stop after 1 backend call (0 retries).
		nonRetryable := []struct {
			name string
			err  error
		}{
			{"K201", &ownership.Error{Code: ownership.CodeOwnershipConflict}},
			{"K202", &ownership.Error{Code: ownership.CodeStructureConflict}},
			{"K203", &ownership.Error{Code: ownership.CodeExternalDrift}},
			{"K204", &ownership.Error{Code: ownership.CodeMigrationRequired}},
			{"K206", &ownership.Error{Code: ownership.CodeUnownedValueConflict}},
			{"K401", &ownership.Error{Code: ownership.CodePolicyDenied}},
			{"K101", &ownership.Error{Code: ownership.CodeInvalidInput}},
			{"K102", &ownership.Error{Code: ownership.CodeEmptyRecordNotSupported}},
			{"tenant.ErrTerminating", tenant.ErrTerminating},
			{"tenant.ErrFenced", tenant.ErrFenced},
			{"resource.ErrExists", resource.ErrExists},
			{"non-revision patch.Conflict", &patch.Error{Kind: patch.Conflict, Path: "spec/containers/main/image"}},
			{"wire KindForbidden", &wire.Error{Kind: wire.KindForbidden, Status: 403, Message: "denied"}},
			{"wire KindUnprocessable", &wire.Error{Kind: wire.KindUnprocessable, Status: 422, Message: "bad"}},
			{"wire KindRefKind", &wire.Error{Kind: wire.KindRefKind, Status: 422, Message: "bad ref kind"}},
			{"wire KindRefNotFound", &wire.Error{Kind: wire.KindRefNotFound, Status: 422, Message: "ref missing"}},
		}
		for _, nr := range nonRetryable {
			fb := &faultBackend{
				Backend: tc.backend,
				onApply: func(_ int, _ context.Context, _ string, _ identity.Principal, _ lkal.Record, _ resource.ApplyOptions) (resource.ApplyResult, error) {
					return resource.ApplyResult{}, nr.err
				},
			}
			cl, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   fb,
				Clock:     tc.clock,
				Rand:      tc.rand,
			})
			o, err := cl.CheckThenApply(ctx, "acme", uObj, nil, func(_ *lkal.Record) (lkal.Record, bool, error) {
				return unitSpecV2, true, nil
			})
			if err == nil || fb.applyCalls != 1 || o.Attempts != 1 {
				t.Errorf("%s: got (calls=%d attempts=%d err=%v), want 1 call (0 retries) and non-nil error", nr.name, fb.applyCalls, o.Attempts, err)
			}
		}
	})

	t.Run("K502ReReadsAndAvoidsBlindResend", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 17)
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		wlUID := controller.EnvelopeUID(wlDoc)
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		unitSpecV1, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   wlUID,
			Containers: singleContainer("v1"),
		})
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, unitSpecV1), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed unit: %v", err)
		}

		// Commit actually succeeds on call 1, but transport returns K502 (indeterminate outcome).
		// RoC must re-read latest, see image == "v2", compute returns NoOp, and NEVER send a 2nd write!
		fb := &faultBackend{Backend: tc.backend}
		fb.onApply = func(call int, ctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
			if call == 1 {
				if _, err := tc.backend.Apply(ctx, tn, p, decl, opts); err != nil {
					return resource.ApplyResult{}, err
				}
				return resource.ApplyResult{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "timeout after commit"}
			}
			return tc.backend.Apply(ctx, tn, p, decl, opts)
		}
		client, _ := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.WorkloadControllerScope("acme"),
			Principal: pWorkload,
			Backend:   fb,
			Clock:     tc.clock,
			Rand:      tc.rand,
		})
		unitSpecV2, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   wlUID,
			Containers: singleContainer("v2"),
		})
		out, err := client.CheckThenApply(ctx, "acme", uObj, nil, func(latest *lkal.Record) (lkal.Record, bool, error) {
			if latest != nil {
				u, err := controller.DecodeUnitItem(*latest)
				if err != nil {
					return lkal.Record{}, false, err
				}
				if u.Spec.Containers["main"].Image == "v2" {
					return lkal.Record{}, false, nil
				}
			}
			return unitSpecV2, true, nil
		})
		if err != nil || out.Applied || fb.applyCalls != 1 {
			t.Fatalf("K502 after commit = (applied=%v calls=%d err=%v), want applied=false calls=1 err=nil", out.Applied, fb.applyCalls, err)
		}
	})

	t.Run("AbsentCreateApplyConcurrency", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			tc := newTestCluster(t, "acme", 23)
			wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
			if err != nil {
				t.Fatalf("create workload: %v", err)
			}
			uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
			unitSpecV1, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
				OwnerUID:   controller.EnvelopeUID(wlDoc),
				Containers: singleContainer("v1"),
			})

			// Simulate a concurrent creator winning ModRev == 0 right before our first Apply commits.
			fb := &faultBackend{Backend: tc.backend}
			fb.onApply = func(call int, ctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
				if call == 1 {
					// Verify absent-create declaration omitted meta/revision!
					if controller.EnvelopeRevision(decl) != 0 {
						t.Errorf("absent-create Apply carried meta/revision=%d, want 0 (omitted)", controller.EnvelopeRevision(decl))
					}
					// Racing peer creates the object first; our Apply then hits internal ModRev==0 CAS conflict.
					if _, err := tc.backend.Apply(ctx, tn, p, decl, opts); err != nil {
						return resource.ApplyResult{}, err
					}
					return resource.ApplyResult{}, &envelope.Error{Kind: envelope.ErrConflict, Path: "meta/revision", Detail: "concurrent modification"}
				}
				return tc.backend.Apply(ctx, tn, p, decl, opts)
			}

			client, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   fb,
				Rand:      sim.NewDetRand(23),
			})
			out, err := client.CheckThenApply(ctx, "acme", uObj, nil, func(latest *lkal.Record) (lkal.Record, bool, error) {
				if latest != nil {
					return lkal.Record{}, false, nil
				}
				return unitSpecV1, true, nil
			})
			if err != nil || out.Applied || fb.applyCalls != 1 {
				t.Fatalf("concurrent absent-create Apply = (applied=%v calls=%d err=%v), want NoOp after re-read", out.Applied, fb.applyCalls, err)
			}
		})
	})

	t.Run("PatchStatusPreservesSiblingNodeFieldsAndRetriesOnCASConflict", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			tc := newTestCluster(t, "acme", 29)
			tc.addReadyNode(t, "node-a")
			wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
			if err != nil {
				t.Fatalf("create workload: %v", err)
			}
			uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
			uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
				OwnerUID:   controller.EnvelopeUID(wlDoc),
				Containers: singleContainer("v1"),
				Placement:  &work.Placement{Node: "node-a", Epoch: 1},
			})
			created, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(uObj, 0, uSpec))
			if err != nil {
				t.Fatalf("create unit: %v", err)
			}
			// Node reports phase=running, assignedNode=node-a, restartCount=2, lastExitCode=0, Ready=true.
			rc := int64(2)
			ec := int64(0)
			nodeStatus, _ := work.EncodeUnitStatus(work.UnitStatus{
				ObservedGeneration: 1,
				Phase:              work.PhaseRunning,
				AssignedNode:       "node-a",
				RestartCount:       &rc,
				LastExitCode:       &ec,
				Conditions:         map[string]work.Condition{work.ConditionReady: {State: "true", Reason: "Running"}},
			})
			withNodeStatus, err := tc.objects.UpdateStatus(ctx, controller.BuildStatusEnvelope(uObj, controller.EnvelopeRevision(created), nodeStatus))
			if err != nil {
				t.Fatalf("UpdateStatus(node): %v", err)
			}

			// First PatchStatus fails because unit-placement started with stale initial rev (created instead of withNodeStatus).
			plClient, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.UnitPlacementControllerScope("acme"),
				Principal: pPlacement,
				Backend:   tc.backend,
				Rand:      sim.NewDetRand(29),
			})
			out, err := plClient.CheckThenPatchStatus(ctx, "acme", uObj, &created, func(_ lkal.Record) ([]patch.Op, bool, error) {
				return []patch.Op{
					{
						Kind: patch.OpSet,
						Path: "status/condition/" + work.ConditionScheduled,
						Value: lkal.Record{Fields: []lkal.Field{
							{Key: "state", Value: lkal.Enum("true")},
							{Key: "reason", Value: lkal.String("Placed")},
						}},
					},
				}, true, nil
			})
			if err != nil || !out.Updated || out.Attempts != 2 {
				t.Fatalf("CheckThenPatchStatus = (updated=%v attempts=%d err=%v), want updated=true attempts=2", out.Updated, out.Attempts, err)
			}

			// Verify ALL node-reported fields survived alongside Scheduled!
			gotUnit, err := controller.DecodeUnitItem(out.Object)
			if err != nil {
				t.Fatalf("DecodeUnitItem: %v", err)
			}
			if gotUnit.Status.Phase != work.PhaseRunning || gotUnit.Status.AssignedNode != "node-a" ||
				gotUnit.Status.RestartCount == nil || *gotUnit.Status.RestartCount != 2 ||
				gotUnit.Status.LastExitCode == nil || *gotUnit.Status.LastExitCode != 0 ||
				gotUnit.Status.Conditions[work.ConditionReady].State != "true" ||
				gotUnit.Status.Conditions[work.ConditionScheduled].State != "true" {
				t.Fatalf("node status clobbered after PatchStatus: %+v (before rev=%d)", gotUnit.Status, controller.EnvelopeRevision(withNodeStatus))
			}
		})
	})
}

func TestRunnerWatchCacheConvergenceAnd410GoneRelist(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		tc := newTestCluster(t, "acme", 41)
		tc.addReadyNode(t, "node-a")
		tc.addReadyNode(t, "node-b")

		// Tiny watchcache retention so rapid writes force ErrTooOld (410 Gone) re-list!
		mgr, err := watchcache.NewManager(tc.root, watchcache.Config{
			MinEvents:        2,
			MinAge:           time.Millisecond,
			MaxEvents:        4,
			ReadWait:         200 * time.Millisecond,
			ProgressInterval: 10 * time.Millisecond,
			BookmarkInterval: time.Second,
		})
		if err != nil {
			t.Fatalf("watchcache.NewManager: %v", err)
		}
		defer mgr.Close()

		wlCache, err := mgr.Objects("acme", work.GroupWork, work.KindWorkload)
		if err != nil {
			t.Fatalf("mgr.Objects(workload): %v", err)
		}
		unitCache, err := mgr.Objects("acme", work.GroupWork, work.KindUnit)
		if err != nil {
			t.Fatalf("mgr.Objects(unit): %v", err)
		}

		wlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.WorkloadControllerScope("acme"),
			Principal: pWorkload,
			Backend:   tc.backend,
			Rand:      sim.NewDetRand(41),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(wl): %v", err)
		}
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.UnitPlacementControllerScope("acme"),
			Principal: pPlacement,
			Backend:   tc.backend,
			Rand:      sim.NewDetRand(42),
		})
		if err != nil {
			t.Fatalf("NewScopedClient(pl): %v", err)
		}

		var wlErrs, plErrs atomic.Int64
		wlCtrl, err := controller.NewController(controller.RunnerConfig{
			Client: wlClient,
			Watches: []controller.WatchSource{
				{Tenant: "acme", Group: work.GroupWork, Kind: work.KindWorkload, Cache: wlCache},
				{
					Tenant: "acme",
					Group:  work.GroupWork,
					Kind:   work.KindUnit,
					Cache:  unitCache,
					KeyFunc: func(ev watchcache.Event) (string, bool) {
						parsed, err := keyspace.ParseRel("acme", ev.Key)
						if err != nil {
							return "", false
						}
						if idx := strings.LastIndex(parsed.Object.Name, "-"); idx > 0 {
							return parsed.Object.Name[:idx], true
						}
						return "", false
					},
				},
			},
			Reconcile: func(ctx context.Context, key string) error {
				return controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", key)
			},
			OnError: func(_ string, _ error) { wlErrs.Add(1) },
		})
		if err != nil {
			t.Fatalf("NewController(wl): %v", err)
		}

		plCtrl, err := controller.NewController(controller.RunnerConfig{
			Client: plClient,
			Watches: []controller.WatchSource{
				{Tenant: "acme", Group: work.GroupWork, Kind: work.KindUnit, Cache: unitCache},
			},
			Reconcile: func(ctx context.Context, key string) error {
				return controller.ExecutePlacementReconcile(ctx, plClient, "acme", key)
			},
			OnError: func(_ string, _ error) { plErrs.Add(1) },
		})
		if err != nil {
			t.Fatalf("NewController(pl): %v", err)
		}

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = wlCtrl.Run(ctx)
		}()
		go func() {
			defer wg.Done()
			_ = plCtrl.Run(ctx)
		}()

		// Create workload with 2 replicas and let both controllers converge via watchcache.
		if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 2, "nginx:1.27", nil)); err != nil {
			t.Fatalf("create workload: %v", err)
		}

		for range 50 {
			time.Sleep(20 * time.Millisecond)
			synctest.Wait()
			u0, err0 := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"})
			u1, err1 := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-1"})
			if err0 == nil && err1 == nil {
				i0, _ := controller.DecodeUnitItem(u0)
				i1, _ := controller.DecodeUnitItem(u1)
				if i0.Spec.Placement != nil && i1.Spec.Placement != nil &&
					i0.Status.Conditions[work.ConditionScheduled].State == "true" &&
					i1.Status.Conditions[work.ConditionScheduled].State == "true" {
					break
				}
			}
		}

		// Verify converged state and zero scope violations.
		for _, name := range []string{"web-0", "web-1"} {
			doc, err := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: name})
			if err != nil {
				t.Fatalf("unit %s missing: %v", name, err)
			}
			item, err := controller.DecodeUnitItem(doc)
			if err != nil {
				t.Fatalf("decode unit %s: %v", name, err)
			}
			if item.Spec.Placement == nil || item.Spec.Placement.Node != "node-a" {
				t.Fatalf("unit %s placement = %+v, want node-a", name, item.Spec.Placement)
			}
			if item.Status.Conditions[work.ConditionScheduled].State != "true" {
				t.Fatalf("unit %s Scheduled condition = %+v", name, item.Status.Conditions[work.ConditionScheduled])
			}
		}

		// Force 410 Gone (ErrTooOld) by advancing time past MinAge and writing enough updates to overflow MaxEvents=4,
		// and verify the runner recovers via automatic re-list and converges on the final replica count!
		time.Sleep(10 * time.Millisecond)
		synctest.Wait()
		for i := range 8 {
			cur, err := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"})
			if err != nil {
				t.Fatalf("get web: %v", err)
			}
			spec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
				Replicas: int64(1 + (i % 3)),
				Template: singleContainerTemplate(fmt.Sprintf("nginx:1.27.%d", i)),
			})
			cand := controller.BuildSpecEnvelope(
				keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"},
				controller.EnvelopeRevision(cur),
				spec,
			)
			if _, err := tc.objects.Update(ctx, pAdmin, cand); err != nil {
				t.Fatalf("update web %d: %v", i, err)
			}
			time.Sleep(2 * time.Millisecond)
		}

		// Final desired state: replicas=2 (i=7 -> 1+(7%3)=2), image="nginx:1.27.7".
		for range 80 {
			time.Sleep(20 * time.Millisecond)
			synctest.Wait()
			list, err := tc.objects.List(ctx, work.GroupWork, work.KindUnit, resource.ListOptions{})
			if err == nil && len(list.Items) == 2 {
				allOK := true
				for _, doc := range list.Items {
					u, _ := controller.DecodeUnitItem(doc)
					if u.Spec.Containers["main"].Image != "nginx:1.27.7" || u.Spec.Placement == nil {
						allOK = false
					}
				}
				if allOK {
					break
				}
			}
		}

		list, err := tc.objects.List(ctx, work.GroupWork, work.KindUnit, resource.ListOptions{})
		if err != nil || len(list.Items) != 2 {
			t.Fatalf("final units count = %d (err=%v), want 2", len(list.Items), err)
		}
		for _, doc := range list.Items {
			u, _ := controller.DecodeUnitItem(doc)
			if u.Spec.Containers["main"].Image != "nginx:1.27.7" || u.Spec.Placement == nil {
				t.Fatalf("unit %s did not converge after burst: %+v", u.Name, u)
			}
		}
		if wlClient.ScopeViolations() != 0 || plClient.ScopeViolations() != 0 {
			t.Fatalf("unexpected scope violations: wl=%d pl=%d", wlClient.ScopeViolations(), plClient.ScopeViolations())
		}

		cancel()
		wg.Wait()
	})

	t.Run("ForcedErrTooOldTriggersAutomaticRelist", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			tc := newTestCluster(t, "acme", 43)
			mgr, err := watchcache.NewManager(tc.root, watchcache.Config{
				MinEvents:        1,
				MinAge:           time.Millisecond,
				MaxEvents:        2,
				ReadWait:         200 * time.Millisecond,
				ProgressInterval: 10 * time.Millisecond,
				BookmarkInterval: time.Second,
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
				Backend:   tc.backend,
				Rand:      sim.NewDetRand(43),
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			// Seed initial workload so watch starts, then block KeyFunc on the first live event
			// while overflowing MaxEvents=2 past MinAge=1ms so the watch cursor is evicted with ErrTooOld!
			if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "img:0", nil)); err != nil {
				t.Fatalf("create w: %v", err)
			}

			blockCh := make(chan struct{})
			blockedOnce := make(chan struct{})
			var blockFlag atomic.Bool
			var sawFinal atomic.Bool
			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client: wlClient,
				Watches: []controller.WatchSource{{
					Tenant: "acme",
					Group:  work.GroupWork,
					Kind:   work.KindWorkload,
					Cache:  wlCache,
					KeyFunc: func(ev watchcache.Event) (string, bool) {
						if ev.Type == watchcache.EventPut && blockFlag.CompareAndSwap(false, true) {
							close(blockedOnce)
							<-blockCh
						}
						return "w", true
					},
				}},
				Reconcile: func(ctx context.Context, key string) error {
					doc, exists, err := wlClient.Get(ctx, "acme", keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: key})
					if err == nil && exists {
						if item, derr := controller.DecodeWorkloadItem(doc); derr == nil && item.Spec.Template.Containers["main"].Image == "img:5" {
							sawFinal.Store(true)
						}
					}
					return nil
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = ctrl.Run(ctx)
			}()

			<-blockedOnce
			// While the watch consumer is stalled on event 0, write 5 updates spaced by 2ms (> MinAge)
			// so watchcache evicts the stalled cursor's revision -> ErrTooOld!
			for i := 1; i <= 5; i++ {
				time.Sleep(2 * time.Millisecond)
				cur, err := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"})
				if err != nil {
					t.Fatalf("get w %d: %v", i, err)
				}
				spec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
					Replicas: 1,
					Template: singleContainerTemplate(fmt.Sprintf("img:%d", i)),
				})
				if _, err := tc.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(
					keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"},
					controller.EnvelopeRevision(cur),
					spec,
				)); err != nil {
					t.Fatalf("update w %d: %v", i, err)
				}
			}
			time.Sleep(5 * time.Millisecond)
			synctest.Wait()
			close(blockCh)

			for range 40 {
				time.Sleep(10 * time.Millisecond)
				synctest.Wait()
				if ctrl.RelistCount() >= 1 && sawFinal.Load() {
					break
				}
			}
			if ctrl.RelistCount() < 1 {
				t.Fatalf("expected RelistCount >= 1 after ErrTooOld eviction, got %d", ctrl.RelistCount())
			}
			if !sawFinal.Load() {
				t.Fatal("controller did not observe final img:5 state after 410 Gone re-list")
			}

			cancel()
			wg.Wait()
		})
	})
}

func TestTwoLayerDeterministicSimulation100RunsSameTraceHash(t *testing.T) {
	const seed = uint64(20261128)

	runOnce := func() (string, error) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", seed)
		tc.addReadyNode(t, "node-a")
		tc.addReadyNode(t, "node-b")

		q := sim.NewQueue(seed)
		record := func(tag string, fields ...string) {
			q.Record(tag, fields...)
		}

		// Track CAS conflicts injected and K201 zero-retry verification.
		var injectedCAS int
		fb := &faultBackend{Backend: tc.backend}
		fb.onApply = func(call int, ctx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
			// Deterministically inject a transient CAS conflict on every 3rd Apply (up to 4 times).
			if call%3 == 1 && injectedCAS < 4 {
				injectedCAS++
				record("cas-conflict", fmt.Sprintf("%d", call), p.Type+":"+p.ID)
				return resource.ApplyResult{}, &envelope.Error{Kind: envelope.ErrConflict, Path: "meta/revision", Detail: "injected CAS"}
			}
			res, err := tc.backend.Apply(ctx, tn, p, decl, opts)
			record("apply", fmt.Sprintf("%d", call), p.Type+":"+p.ID, fmt.Sprintf("%v", res.Created), fmt.Sprintf("%v", err != nil))
			return res, err
		}

		var scopeViolations int
		onViolation := func(req controller.Request, err error) {
			scopeViolations++
			record("scope-violation", req.Verb.String(), err.Error())
		}

		instantClk := &instantSimClock{now: tc.clock.Now()}
		wlClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:            controller.WorkloadControllerScope("acme"),
			Principal:        pWorkload,
			Backend:          fb,
			Clock:            instantClk,
			Rand:             q.SubRand(1),
			OnScopeViolation: onViolation,
		})
		if err != nil {
			return "", err
		}
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:            controller.UnitPlacementControllerScope("acme"),
			Principal:        pPlacement,
			Backend:          fb,
			Clock:            instantClk,
			Rand:             q.SubRand(2),
			OnScopeViolation: onViolation,
		})
		if err != nil {
			return "", err
		}

		// Step 1 (t=10ms): create workload "api" with replicas=3.
		var apiUID string
		q.ScheduleAt(10, func() {
			apiDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("api", 3, "app:v1", nil))
			if err != nil {
				t.Fatalf("create api: %v", err)
			}
			apiUID = controller.EnvelopeUID(apiDoc)
			record("create-workload", "api", "3")
		})
		// Step 2 (t=20ms): workload reconciles -> creates api-0, api-1, api-2.
		q.ScheduleAt(20, func() {
			if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "api"); err != nil {
				t.Fatalf("wl reconcile 1: %v", err)
			}
			record("wl-reconcile", "1")
		})
		// Step 3 (t=30ms): unit-placement places all 3 units on node-a.
		q.ScheduleAt(30, func() {
			for _, u := range []string{"api-0", "api-1", "api-2"} {
				if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", u); err != nil {
					t.Fatalf("pl reconcile %s: %v", u, err)
				}
			}
			record("pl-reconcile", "1")
		})
		// Step 4 (t=40ms): node-a runs units and reports phase=running via PatchStatus.
		q.ScheduleAt(40, func() {
			for _, u := range []string{"api-0", "api-1", "api-2"} {
				uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: u}
				cur, err := tc.objects.Get(ctx, uObj)
				if err != nil {
					t.Fatalf("get %s: %v", u, err)
				}
				if _, err := tc.objects.PatchStatus(ctx, uObj, []patch.Op{
					{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(controller.EnvelopeRevision(cur))},
					{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum("running")},
					{Kind: patch.OpSet, Path: "status/assignedNode", Value: lkal.String("node-a")},
				}); err != nil {
					t.Fatalf("node patchStatus %s: %v", u, err)
				}
			}
			record("node-running", "node-a")
		})
		// Step 5 (t=50ms): node-a becomes NotReady + Evictable=true; workload also updates image to app:v2 & scales to 2!
		q.ScheduleAt(50, func() {
			tc.markNodeEvictable(t, "node-a", 2)
			cur, err := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "api"})
			if err != nil {
				t.Fatalf("get api: %v", err)
			}
			spec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
				Replicas: 2,
				Template: singleContainerTemplate("app:v2"),
			})
			if _, err := tc.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(
				keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "api"},
				controller.EnvelopeRevision(cur),
				spec,
			)); err != nil {
				t.Fatalf("update api: %v", err)
			}
			record("fault-evict-and-update", "node-a", "app:v2", "2")
		})
		// Step 6 (t=60ms): interleaved workload + placement reconciles converge api-0/api-1 to v2 on node-b (epoch=2) and delete api-2.
		q.ScheduleAt(60, func() {
			if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "api"); err != nil {
				t.Fatalf("wl reconcile 2: %v", err)
			}
			for _, u := range []string{"api-0", "api-1"} {
				if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", u); err != nil {
					t.Fatalf("pl reconcile eviction %s: %v", u, err)
				}
			}
			// Node-b starts running relocated units.
			for _, u := range []string{"api-0", "api-1"} {
				uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: u}
				cur, err := tc.objects.Get(ctx, uObj)
				if err != nil {
					t.Fatalf("get %s: %v", u, err)
				}
				if _, err := tc.objects.PatchStatus(ctx, uObj, []patch.Op{
					{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(controller.EnvelopeRevision(cur))},
					{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum("running")},
					{Kind: patch.OpSet, Path: "status/assignedNode", Value: lkal.String("node-b")},
				}); err != nil {
					t.Fatalf("node-b patchStatus %s: %v", u, err)
				}
			}
			// Final settlement pass for both controllers.
			if err := controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", "api"); err != nil {
				t.Fatalf("wl reconcile final: %v", err)
			}
			for _, u := range []string{"api-0", "api-1"} {
				if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", u); err != nil {
					t.Fatalf("pl reconcile final %s: %v", u, err)
				}
			}
			record("settled")
		})
		// Step 7 (t=70ms): K201 injection on a rogue-owned unit verifies 0 retries.
		q.ScheduleAt(70, func() {
			rogueObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "rogue-0"}
			rSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "api"},
				OwnerUID:   apiUID,
				Containers: singleContainer("rogue:v1"),
			})
			if _, err := tc.objects.Apply(ctx, pRogue, controller.BuildSpecEnvelope(rogueObj, 0, rSpec), resource.ApplyOptions{}); err != nil {
				t.Fatalf("create rogue-0: %v", err)
			}
			beforeCalls := fb.applyCalls
			rSpec2, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "api"},
				OwnerUID:   apiUID,
				Containers: singleContainer("app:v2"),
			})
			_, err := wlClient.CheckThenApply(ctx, "acme", rogueObj, nil, func(_ *lkal.Record) (lkal.Record, bool, error) {
				return rSpec2, true, nil
			})
			if !errors.Is(err, ownership.ErrOwnershipConflict) {
				t.Fatalf("expected K201 on rogue-0, got %v", err)
			}
			if fb.applyCalls-beforeCalls != 1 {
				t.Fatalf("expected 1 Apply call (0 retries) on K201, got %d", fb.applyCalls-beforeCalls)
			}
			record("k201-zero-retry", "ok")
		})

		q.Drain()

		// Verify final invariants:
		if scopeViolations != 0 || wlClient.ScopeViolations() != 0 || plClient.ScopeViolations() != 0 {
			return "", fmt.Errorf("scope violations detected: %d", scopeViolations)
		}
		if injectedCAS == 0 {
			return "", errors.New("expected injected CAS conflicts to exercise RoC")
		}
		wlDoc, err := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "api"})
		if err != nil {
			return "", err
		}
		wlItem, err := controller.DecodeWorkloadItem(wlDoc)
		if err != nil {
			return "", err
		}
		if wlItem.Status.DesiredUnits != 2 || wlItem.Status.CurrentUnits != 2 || wlItem.Status.ReadyUnits != 2 ||
			wlItem.Status.Conditions[work.ConditionReady].State != "true" {
			return "", fmt.Errorf("workload status not converged: %+v", wlItem.Status)
		}
		for _, uName := range []string{"api-0", "api-1"} {
			doc, err := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: uName})
			if err != nil {
				return "", err
			}
			u, err := controller.DecodeUnitItem(doc)
			if err != nil {
				return "", err
			}
			if u.Spec.Containers["main"].Image != "app:v2" || u.Spec.Placement == nil || u.Spec.Placement.Node != "node-b" || u.Spec.Placement.Epoch != 2 {
				return "", fmt.Errorf("unit %s not converged: %+v", uName, u)
			}
			record("final-unit", u.Name, u.Spec.Containers["main"].Image, u.Spec.Placement.Node, fmt.Sprintf("%d", u.Spec.Placement.Epoch), string(u.Status.Phase))
		}
		if _, err := tc.objects.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "api-2"}); !errors.Is(err, resource.ErrNotFound) {
			return "", fmt.Errorf("expected surplus api-2 deleted, got err=%v", err)
		}

		return q.TraceHash(), nil
	}

	firstHash, err := runOnce()
	if err != nil {
		t.Fatalf("run 0 failed: %v", err)
	}
	for i := 1; i < 100; i++ {
		h, err := runOnce()
		if err != nil {
			t.Fatalf("run %d failed: %v", i, err)
		}
		if h != firstHash {
			t.Fatalf("run %d TraceHash = %s, want %s", i, h, firstHash)
		}
	}
}

type instantSimClock struct {
	now time.Time
}

func (c *instantSimClock) Now() time.Time { return c.now }
func (c *instantSimClock) After(d time.Duration) <-chan time.Time {
	c.now = c.now.Add(d)
	ch := make(chan time.Time, 1)
	ch <- c.now
	return ch
}
func (c *instantSimClock) NewTimer(d time.Duration) sim.Timer {
	ch := c.After(d)
	return instantTimer{ch: ch}
}

type instantTimer struct{ ch <-chan time.Time }

func (t instantTimer) C() <-chan time.Time      { return t.ch }
func (t instantTimer) Stop() bool               { return true }
func (t instantTimer) Reset(time.Duration) bool { return false }

func TestPureReconcilersEdgeCasesAndNoOpFixedPoint(t *testing.T) {
	// Placement on unplaced unit with no eligible nodes -> Scheduled=false/Unschedulable, no spec Apply.
	acts, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
		Tenant: "acme",
		Unit: controller.UnitItem{
			Name:     "u-0",
			Revision: 1,
			Spec:     work.UnitSpec{Containers: singleContainer("alpine")},
		},
		Nodes: []work.NodeCandidate{
			{Name: "n1", State: detector.StateNotReady, Evictable: false},
		},
	})
	if err != nil || len(acts) != 1 || acts[0].Kind != controller.ActionPatchStatus {
		t.Fatalf("unschedulable placement = (%+v, %v), want 1 ActionPatchStatus", acts, err)
	}
	if err := controller.InScope(controller.UnitPlacementControllerScope("acme"), acts[0].ToRequest()); err != nil {
		t.Fatalf("ActionPatchStatus out of scope: %v", err)
	}

	// Placement on evicted node with NO replacement node -> Prune spec/placement + PatchStatus Evicted=true.
	acts, err = controller.ReconcilePlacement(controller.PlacementSnapshot{
		Tenant: "acme",
		Unit: controller.UnitItem{
			Name:     "u-0",
			Revision: 3,
			Spec: work.UnitSpec{
				Containers: singleContainer("alpine"),
				Placement:  &work.Placement{Node: "n1", Epoch: 1},
			},
		},
		Nodes: []work.NodeCandidate{
			{Name: "n1", State: detector.StateNotReady, Evictable: true},
		},
	})
	if err != nil || len(acts) != 2 || acts[0].Kind != controller.ActionPrune || acts[1].Kind != controller.ActionPatchStatus {
		t.Fatalf("evict without replacement = (%+v, %v), want [Prune, PatchStatus]", acts, err)
	}
	for _, a := range acts {
		if err := controller.InScope(controller.UnitPlacementControllerScope("acme"), a.ToRequest()); err != nil {
			t.Fatalf("evict action %v out of scope: %v", a.Kind, err)
		}
	}

	// Settled placement -> 0 actions (fixed point).
	acts, err = controller.ReconcilePlacement(controller.PlacementSnapshot{
		Tenant: "acme",
		Unit: controller.UnitItem{
			Name:     "u-0",
			Revision: 4,
			Spec: work.UnitSpec{
				Containers: singleContainer("alpine"),
				Placement:  &work.Placement{Node: "n1", Epoch: 1},
			},
			Status: work.UnitStatus{
				Conditions: map[string]work.Condition{
					work.ConditionScheduled: {State: "true", Reason: "Placed"},
					work.ConditionEvicted:   {State: "false", Reason: "Healthy"},
				},
			},
		},
		Nodes: []work.NodeCandidate{
			{Name: "n1", State: detector.StateReady, Evictable: false},
		},
	})
	if err != nil || len(acts) != 0 {
		t.Fatalf("settled placement = (%+v, %v), want empty fixed point", acts, err)
	}

	// Settled workload -> 0 actions (fixed point), even when default template fields are omitted on desired vs materialized on unit.
	sg := int64(10000)
	bb := int64(1000)
	bm := int64(300000)
	br := int64(60000)
	wlActs, err := controller.ReconcileWorkload(controller.WorkloadSnapshot{
		Tenant:       "acme",
		WorkloadName: "w",
		Workload: &controller.WorkloadItem{
			Name:       "w",
			UID:        "11111111-1111-4111-8111-111111111111",
			Generation: 1,
			Revision:   5,
			Spec: work.WorkloadSpec{
				Replicas: 1,
				Template: singleContainerTemplate("alpine"),
			},
			Status: work.WorkloadStatus{
				ObservedGeneration: 1,
				DesiredUnits:       1,
				CurrentUnits:       1,
				ReadyUnits:         1,
				Conditions: map[string]work.Condition{
					work.ConditionReady:       {State: "true", Reason: "Available"},
					work.ConditionProgressing: {State: "false", Reason: "Settled"},
				},
			},
			HasStatus: true,
		},
		Units: []controller.UnitItem{
			{
				Name:     "w-0",
				UID:      "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
				Revision: 6,
				Spec: work.UnitSpec{
					Owner:          lkal.Ref{work.QualifiedWorkload, "w"},
					OwnerUID:       "11111111-1111-4111-8111-111111111111",
					Containers:     singleContainer("alpine"),
					RuntimeClass:   work.DefaultRuntimeClass,
					Restart:        "onFailure",
					StopGraceMs:    &sg,
					BackoffBaseMs:  &bb,
					BackoffMaxMs:   &bm,
					BackoffResetMs: &br,
					Placement:      &work.Placement{Node: "n1", Epoch: 1},
				},
				Status: work.UnitStatus{Phase: work.PhaseRunning},
			},
		},
	})
	if err != nil || len(wlActs) != 0 {
		t.Fatalf("settled workload = (%+v, %v), want empty fixed point", wlActs, err)
	}

	// Verify retired env/ref triggers ActionApplyExact.
	pruneActs, err := controller.ReconcileWorkload(controller.WorkloadSnapshot{
		Tenant:       "acme",
		WorkloadName: "w",
		Workload: &controller.WorkloadItem{
			Name:       "w",
			UID:        "11111111-1111-4111-8111-111111111111",
			Generation: 2,
			Revision:   7,
			Spec: work.WorkloadSpec{
				Replicas: 1,
				Template: singleContainerTemplate("alpine"),
			},
		},
		Units: []controller.UnitItem{
			{
				Name:     "w-0",
				UID:      "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
				Revision: 8,
				Spec: work.UnitSpec{
					Owner:    lkal.Ref{work.QualifiedWorkload, "w"},
					OwnerUID: "11111111-1111-4111-8111-111111111111",
					Containers: map[string]work.ContainerSpec{
						"main": {Order: 10, Image: "alpine", Env: map[string]string{"OLD": "1"}},
					},
				},
			},
		},
	})
	if err != nil || len(pruneActs) == 0 || pruneActs[0].Kind != controller.ActionApplyExact {
		t.Fatalf("retired env leaf = (%+v, %v), want ActionApplyExact first", pruneActs, err)
	}
	if !slices.Contains([]controller.ActionKind{controller.ActionApplyExact}, pruneActs[0].Kind) {
		t.Fatal("unreachable")
	}
}

type hookTxnStore struct {
	tenant.Store
	onTxn func(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error)
}

func (s *hookTxnStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	if s.onTxn != nil {
		return s.onTxn(ctx, cmps, ops)
	}
	return s.Store.Txn(ctx, cmps, ops)
}

func TestExecutePlacementReconcilePreservesEvictedConditions(t *testing.T) {
	t.Run("EvictedWithoutReplacementWritesNodeEvictedAndStabilizes", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 71)
		tc.addReadyNode(t, "node-a")

		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "alpine:3.20", nil))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		uSpec, err := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("alpine:3.20"),
		})
		if err != nil {
			t.Fatalf("EncodeUnitSpec: %v", err)
		}
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed unit: %v", err)
		}

		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.UnitPlacementControllerScope("acme"),
			Principal: pPlacement,
			Backend:   tc.backend,
			Clock:     tc.clock,
			Rand:      tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}

		// Initial placement onto node-a (epoch 1).
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("initial ExecutePlacementReconcile: %v", err)
		}
		doc, err := tc.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get placed unit: %v", err)
		}
		item, err := controller.DecodeUnitItem(doc)
		if err != nil {
			t.Fatalf("decode placed unit: %v", err)
		}
		if item.Spec.Placement == nil || item.Spec.Placement.Node != "node-a" || item.Spec.Placement.Epoch != 1 {
			t.Fatalf("initial placement = %+v, want node-a epoch 1", item.Spec.Placement)
		}
		if item.Status.Conditions[work.ConditionEvicted].State != "false" || item.Status.Conditions[work.ConditionEvicted].Reason != "Healthy" {
			t.Fatalf("initial Evicted = %+v, want false/Healthy", item.Status.Conditions[work.ConditionEvicted])
		}

		// Evict node-a with no replacement node available -> Prune + Evicted=true/NodeEvicted.
		tc.markNodeEvictable(t, "node-a", 1)
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("eviction ExecutePlacementReconcile: %v", err)
		}
		doc, err = tc.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get evicted unit: %v", err)
		}
		item, err = controller.DecodeUnitItem(doc)
		if err != nil {
			t.Fatalf("decode evicted unit: %v", err)
		}
		if item.Spec.Placement != nil {
			t.Fatalf("expected placement pruned on NodeEvicted, got %+v", item.Spec.Placement)
		}
		if got := item.Status.Conditions[work.ConditionScheduled]; got.State != "false" || got.Reason != "Unschedulable" {
			t.Fatalf("Scheduled after prune = %+v, want false/Unschedulable", got)
		}
		if got := item.Status.Conditions[work.ConditionEvicted]; got.State != "true" || got.Reason != "NodeEvicted" {
			t.Fatalf("Evicted after prune = %+v, want true/NodeEvicted", got)
		}

		// Second pass while still unschedulable must be a zero-write fixed point preserving Evicted=true/NodeEvicted.
		revAfterEvict := item.Revision
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("second unschedulable ExecutePlacementReconcile: %v", err)
		}
		doc, err = tc.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get unit after 2nd pass: %v", err)
		}
		item, err = controller.DecodeUnitItem(doc)
		if err != nil {
			t.Fatalf("decode unit after 2nd pass: %v", err)
		}
		if item.Revision != revAfterEvict {
			t.Fatalf("expected zero writes on steady unschedulable pass, rev advanced %d -> %d", revAfterEvict, item.Revision)
		}
		if got := item.Status.Conditions[work.ConditionEvicted]; got.State != "true" || got.Reason != "NodeEvicted" {
			t.Fatalf("Evicted after 2nd pass = %+v, want preserved true/NodeEvicted", got)
		}

		// Once a healthy node-b joins, placement resumes and Evicted clears to false/Healthy.
		tc.addReadyNode(t, "node-b")
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("recovery ExecutePlacementReconcile: %v", err)
		}
		doc, err = tc.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get recovered unit: %v", err)
		}
		item, err = controller.DecodeUnitItem(doc)
		if err != nil {
			t.Fatalf("decode recovered unit: %v", err)
		}
		if item.Spec.Placement == nil || item.Spec.Placement.Node != "node-b" {
			t.Fatalf("recovered placement = %+v, want node-b", item.Spec.Placement)
		}
		if got := item.Status.Conditions[work.ConditionEvicted]; got.State != "false" || got.Reason != "Healthy" {
			t.Fatalf("Evicted after recovery = %+v, want false/Healthy", got)
		}
	})

	t.Run("EvictedWithReplacementWritesReassignedAfterEvictionThenSettlesHealthy", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 73)
		tc.addReadyNode(t, "node-a")
		tc.addReadyNode(t, "node-b")

		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "alpine:3.20", nil))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("alpine:3.20"),
		})
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed unit: %v", err)
		}

		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.UnitPlacementControllerScope("acme"),
			Principal: pPlacement,
			Backend:   tc.backend,
			Clock:     tc.clock,
			Rand:      tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}

		// Initial placement on node-a (epoch 1).
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("initial ExecutePlacementReconcile: %v", err)
		}

		// Evict node-a while node-b is Ready -> pass 1 reassigns to node-b (epoch 2) and writes Evicted=true/ReassignedAfterEviction.
		tc.markNodeEvictable(t, "node-a", 2)
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("reassignment ExecutePlacementReconcile: %v", err)
		}
		doc, err := tc.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get reassigned unit: %v", err)
		}
		item, err := controller.DecodeUnitItem(doc)
		if err != nil {
			t.Fatalf("decode reassigned unit: %v", err)
		}
		if item.Spec.Placement == nil || item.Spec.Placement.Node != "node-b" || item.Spec.Placement.Epoch != 2 {
			t.Fatalf("reassigned placement = %+v, want node-b epoch 2", item.Spec.Placement)
		}
		if got := item.Status.Conditions[work.ConditionScheduled]; got.State != "true" || got.Reason != "Placed" {
			t.Fatalf("Scheduled after reassignment = %+v, want true/Placed", got)
		}
		if got := item.Status.Conditions[work.ConditionEvicted]; got.State != "true" || got.Reason != "ReassignedAfterEviction" {
			t.Fatalf("Evicted after reassignment = %+v, want true/ReassignedAfterEviction", got)
		}

		// Pass 2 on healthy node-b transitions Evicted from ReassignedAfterEviction -> Healthy, matching Esr.lean.
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("settlement ExecutePlacementReconcile: %v", err)
		}
		doc, err = tc.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get settled unit: %v", err)
		}
		item, err = controller.DecodeUnitItem(doc)
		if err != nil {
			t.Fatalf("decode settled unit: %v", err)
		}
		if got := item.Status.Conditions[work.ConditionEvicted]; got.State != "false" || got.Reason != "Healthy" {
			t.Fatalf("Evicted after settlement = %+v, want false/Healthy", got)
		}

		// Pass 3 must be a zero-write fixed point.
		revSettled := item.Revision
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("fixed-point ExecutePlacementReconcile: %v", err)
		}
		doc, err = tc.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get fixed-point unit: %v", err)
		}
		if gotRev := controller.EnvelopeRevision(doc); gotRev != revSettled {
			t.Fatalf("expected zero writes at fixed point, rev advanced %d -> %d", revSettled, gotRev)
		}
	})

	t.Run("EvictionPatchStatusSurvivesCASConflictAndK502Idempotency", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 79)
		tc.addReadyNode(t, "node-a")
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "alpine:3.20", nil))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   controller.EnvelopeUID(wlDoc),
			Containers: singleContainer("alpine:3.20"),
		})
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed unit: %v", err)
		}

		instantClk := &instantSimClock{now: tc.clock.Now()}
		fb := &faultBackend{Backend: tc.backend}
		plClient, err := controller.NewScopedClient(controller.ClientConfig{
			Scope:     controller.UnitPlacementControllerScope("acme"),
			Principal: pPlacement,
			Backend:   fb,
			Clock:     instantClk,
			Rand:      tc.rand,
		})
		if err != nil {
			t.Fatalf("NewScopedClient: %v", err)
		}
		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("initial ExecutePlacementReconcile: %v", err)
		}

		// On eviction PatchStatus: call 1 injects a CAS conflict while a sibling node status field updates;
		// call 2 commits the patch and returns K502 -> RoC must re-read and NOT issue call 3!
		tc.markNodeEvictable(t, "node-a", 1)
		fb.patchCalls = 0
		fb.onPatch = func(call int, ctx context.Context, tn string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
			if call == 1 {
				cur, err := tc.objects.Get(ctx, obj)
				if err != nil {
					return lkal.Record{}, err
				}
				if _, err := tc.objects.PatchStatus(ctx, obj, []patch.Op{
					{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(controller.EnvelopeRevision(cur))},
					{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum("stopped")},
				}); err != nil {
					return lkal.Record{}, err
				}
				return lkal.Record{}, &patch.Error{Kind: patch.Conflict, Path: resource.RevisionPath, Detail: "concurrent node status"}
			}
			if call == 2 {
				if _, err := tc.backend.PatchStatus(ctx, tn, obj, ops); err != nil {
					return lkal.Record{}, err
				}
				return lkal.Record{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "timeout after commit"}
			}
			return tc.backend.PatchStatus(ctx, tn, obj, ops)
		}

		if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
			t.Fatalf("eviction ExecutePlacementReconcile under CAS+K502: %v", err)
		}
		if fb.patchCalls != 2 {
			t.Fatalf("PatchStatus calls = %d, want 2 (1 CAS retry + 1 K502 commit without blind resend)", fb.patchCalls)
		}
		doc, err := tc.objects.Get(ctx, uObj)
		if err != nil {
			t.Fatalf("get unit: %v", err)
		}
		item, err := controller.DecodeUnitItem(doc)
		if err != nil {
			t.Fatalf("decode unit: %v", err)
		}
		if item.Status.Phase != work.PhaseStopped {
			t.Fatalf("sibling node status phase = %v, want stopped", item.Status.Phase)
		}
		if got := item.Status.Conditions[work.ConditionEvicted]; got.State != "true" || got.Reason != "NodeEvicted" {
			t.Fatalf("Evicted = %+v, want true/NodeEvicted", got)
		}
	})

	t.Run("K502AfterCommitOnActionPruneAndActionApplyPreservesEvictedTrue", func(t *testing.T) {
		ctx := context.Background()
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}

		// Case A: K502 after commit on ActionPrune (no replacement node) must still write Evicted=true/NodeEvicted.
		{
			tc := newTestCluster(t, "acme", 107)
			tc.addReadyNode(t, "node-a")
			wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "alpine:3.20", nil))
			if err != nil {
				t.Fatalf("create workload: %v", err)
			}
			uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
				OwnerUID:   controller.EnvelopeUID(wlDoc),
				Containers: singleContainer("alpine:3.20"),
			})
			if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
				t.Fatalf("seed unit: %v", err)
			}
			fb := &faultBackend{Backend: tc.backend}
			plClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.UnitPlacementControllerScope("acme"),
				Principal: pPlacement,
				Backend:   fb,
				Clock:     &instantSimClock{now: tc.clock.Now()},
				Rand:      tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}
			if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
				t.Fatalf("initial ExecutePlacementReconcile: %v", err)
			}

			tc.markNodeEvictable(t, "node-a", 1)
			fb.pruneCalls = 0
			fb.patchCalls = 0
			fb.onPrune = func(call int, callCtx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
				if call == 1 {
					if _, err := tc.backend.Prune(callCtx, tn, p, decl, opts); err != nil {
						return resource.ApplyResult{}, err
					}
					return resource.ApplyResult{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "timeout after prune commit"}
				}
				return tc.backend.Prune(callCtx, tn, p, decl, opts)
			}

			if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
				t.Fatalf("eviction ExecutePlacementReconcile (K502 on Prune): %v", err)
			}
			if fb.pruneCalls != 1 {
				t.Fatalf("Prune calls = %d, want 1 (no blind resend after K502)", fb.pruneCalls)
			}
			if fb.patchCalls != 1 {
				t.Fatalf("PatchStatus calls = %d, want 1 (fresh currentDoc from K502 re-read)", fb.patchCalls)
			}
			doc, err := tc.objects.Get(ctx, uObj)
			if err != nil {
				t.Fatalf("get unit: %v", err)
			}
			item, err := controller.DecodeUnitItem(doc)
			if err != nil {
				t.Fatalf("decode unit: %v", err)
			}
			if item.Spec.Placement != nil {
				t.Fatalf("placement = %+v, want nil", item.Spec.Placement)
			}
			if got := item.Status.Conditions[work.ConditionScheduled]; got.State != "false" || got.Reason != "Unschedulable" {
				t.Fatalf("Scheduled = %+v, want false/Unschedulable", got)
			}
			if got := item.Status.Conditions[work.ConditionEvicted]; got.State != "true" || got.Reason != "NodeEvicted" {
				t.Fatalf("Evicted = %+v, want true/NodeEvicted", got)
			}
		}

		// Case B: K502 after commit on ActionApply (reassignment to node-b) must still write Evicted=true/ReassignedAfterEviction.
		{
			tc := newTestCluster(t, "acme", 109)
			tc.addReadyNode(t, "node-a")
			tc.addReadyNode(t, "node-b")
			wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "alpine:3.20", nil))
			if err != nil {
				t.Fatalf("create workload: %v", err)
			}
			uSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
				OwnerUID:   controller.EnvelopeUID(wlDoc),
				Containers: singleContainer("alpine:3.20"),
			})
			if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpec), resource.ApplyOptions{}); err != nil {
				t.Fatalf("seed unit: %v", err)
			}
			fb := &faultBackend{Backend: tc.backend}
			plClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.UnitPlacementControllerScope("acme"),
				Principal: pPlacement,
				Backend:   fb,
				Clock:     &instantSimClock{now: tc.clock.Now()},
				Rand:      tc.rand,
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}
			if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
				t.Fatalf("initial ExecutePlacementReconcile: %v", err)
			}

			tc.markNodeEvictable(t, "node-a", 2)
			fb.applyCalls = 0
			fb.patchCalls = 0
			fb.onApply = func(call int, callCtx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
				if call == 1 {
					if _, err := tc.backend.Apply(callCtx, tn, p, decl, opts); err != nil {
						return resource.ApplyResult{}, err
					}
					return resource.ApplyResult{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "timeout after apply commit"}
				}
				return tc.backend.Apply(callCtx, tn, p, decl, opts)
			}

			if err := controller.ExecutePlacementReconcile(ctx, plClient, "acme", "w-0"); err != nil {
				t.Fatalf("reassignment ExecutePlacementReconcile (K502 on Apply): %v", err)
			}
			if fb.applyCalls != 1 {
				t.Fatalf("Apply calls = %d, want 1 (no blind resend after K502)", fb.applyCalls)
			}
			if fb.patchCalls != 1 {
				t.Fatalf("PatchStatus calls = %d, want 1 (fresh currentDoc from K502 re-read)", fb.patchCalls)
			}
			doc, err := tc.objects.Get(ctx, uObj)
			if err != nil {
				t.Fatalf("get unit: %v", err)
			}
			item, err := controller.DecodeUnitItem(doc)
			if err != nil {
				t.Fatalf("decode unit: %v", err)
			}
			if item.Spec.Placement == nil || item.Spec.Placement.Node != "node-b" || item.Spec.Placement.Epoch != 2 {
				t.Fatalf("placement = %+v, want node-b epoch 2", item.Spec.Placement)
			}
			if got := item.Status.Conditions[work.ConditionScheduled]; got.State != "true" || got.Reason != "Placed" {
				t.Fatalf("Scheduled = %+v, want true/Placed", got)
			}
			if got := item.Status.Conditions[work.ConditionEvicted]; got.State != "true" || got.Reason != "ReassignedAfterEviction" {
				t.Fatalf("Evicted = %+v, want true/ReassignedAfterEviction", got)
			}
		}
	})
}

func TestRunnerSecondaryWatch410GoneRecoversDeletedChildUnit(t *testing.T) {
	t.Run("PrimaryCacheEnumeratedOnSecondaryWatchRelist", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			tc := newTestCluster(t, "acme", 83)
			mgr, err := watchcache.NewManager(tc.root, watchcache.Config{
				MinEvents:        1,
				MinAge:           time.Millisecond,
				MaxEvents:        2,
				ReadWait:         200 * time.Millisecond,
				ProgressInterval: 10 * time.Millisecond,
				BookmarkInterval: time.Second,
			})
			if err != nil {
				t.Fatalf("watchcache.NewManager: %v", err)
			}
			defer mgr.Close()

			wlCache, err := mgr.Objects("acme", work.GroupWork, work.KindWorkload)
			if err != nil {
				t.Fatalf("mgr.Objects(workload): %v", err)
			}
			unitCache, err := mgr.Objects("acme", work.GroupWork, work.KindUnit)
			if err != nil {
				t.Fatalf("mgr.Objects(unit): %v", err)
			}
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   tc.backend,
				Rand:      sim.NewDetRand(83),
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			blockCh := make(chan struct{})
			blockedOnce := make(chan struct{})
			var blockFlag atomic.Bool

			wlCtrl, err := controller.NewController(controller.RunnerConfig{
				Client: wlClient,
				Watches: []controller.WatchSource{
					{Tenant: "acme", Group: work.GroupWork, Kind: work.KindWorkload, Cache: wlCache},
					{
						Tenant: "acme",
						Group:  work.GroupWork,
						Kind:   work.KindUnit,
						Cache:  unitCache,
						KeyFunc: func(ev watchcache.Event) (string, bool) {
							parsed, err := keyspace.ParseRel("acme", ev.Key)
							if err != nil {
								return "", false
							}
							if parsed.Object.Name == "churn-0" {
								if ev.Type == watchcache.EventPut && blockFlag.CompareAndSwap(false, true) {
									close(blockedOnce)
									<-blockCh
								}
								return "", false
							}
							if idx := strings.LastIndex(parsed.Object.Name, "-"); idx > 0 {
								return parsed.Object.Name[:idx], true
							}
							return "", false
						},
					},
				},
				Reconcile: func(ctx context.Context, key string) error {
					return controller.ExecuteWorkloadReconcile(ctx, wlClient, "acme", key)
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = wlCtrl.Run(ctx)
			}()

			// Create workload "web" (replicas=1) and wait until web-0 exists and workload status is recorded.
			if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "nginx:1.27", nil)); err != nil {
				t.Fatalf("create web: %v", err)
			}
			webUnitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
			for range 40 {
				time.Sleep(10 * time.Millisecond)
				synctest.Wait()
				if _, err := tc.objects.Get(ctx, webUnitObj); err == nil {
					break
				}
			}
			if _, err := tc.objects.Get(ctx, webUnitObj); err != nil {
				t.Fatalf("initial web-0 missing: %v", err)
			}
			// Let any follow-up status reconcile drain completely before inducing unitCache ErrTooOld.
			time.Sleep(20 * time.Millisecond)
			synctest.Wait()

			// Create standalone churn-0 to stall unitCache's watch consumer without modifying workload "web".
			churnObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "churn-0"}
			churnSpec, _ := work.EncodeUnitSpec(work.UnitSpec{
				Containers: singleContainer("churn:0"),
			})
			if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(churnObj, 0, churnSpec)); err != nil {
				t.Fatalf("create churn-0: %v", err)
			}
			<-blockedOnce

			// While unitCache watch is stalled, delete web-0 and overflow unitCache retention (MaxEvents=2, MinAge=1ms)
			// so the deletion event is evicted before the watch resumes -> ErrTooOld (410 Gone) relist!
			if err := tc.objects.Delete(ctx, webUnitObj, 0); err != nil {
				t.Fatalf("delete web-0: %v", err)
			}
			for i := 1; i <= 5; i++ {
				time.Sleep(2 * time.Millisecond)
				cur, err := tc.objects.Get(ctx, churnObj)
				if err != nil {
					t.Fatalf("get churn-0 %d: %v", i, err)
				}
				spec, _ := work.EncodeUnitSpec(work.UnitSpec{
					Containers: singleContainer(fmt.Sprintf("churn:%d", i)),
				})
				if _, err := tc.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(churnObj, controller.EnvelopeRevision(cur), spec)); err != nil {
					t.Fatalf("update churn-0 %d: %v", i, err)
				}
			}
			time.Sleep(5 * time.Millisecond)
			synctest.Wait()
			close(blockCh)

			// Wait for unitCache relist and automatic primary enqueue of "web" to recreate web-0.
			recreated := false
			for range 60 {
				time.Sleep(10 * time.Millisecond)
				synctest.Wait()
				if wlCtrl.RelistCount() >= 1 {
					if _, err := tc.objects.Get(ctx, webUnitObj); err == nil {
						recreated = true
						break
					}
				}
			}
			if wlCtrl.RelistCount() < 1 {
				t.Fatalf("expected RelistCount >= 1 after unitCache ErrTooOld, got %d", wlCtrl.RelistCount())
			}
			if !recreated {
				t.Fatal("deleted child unit web-0 was not recreated after secondary watch 410 Gone relist")
			}

			cancel()
			wg.Wait()
		})
	})

	t.Run("CustomOnRelistCallbackEnqueuesKeys", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			tc := newTestCluster(t, "acme", 89)
			mgr, err := watchcache.NewManager(tc.root, watchcache.Config{
				MinEvents:        1,
				MinAge:           time.Millisecond,
				MaxEvents:        2,
				ReadWait:         200 * time.Millisecond,
				ProgressInterval: 10 * time.Millisecond,
				BookmarkInterval: time.Second,
			})
			if err != nil {
				t.Fatalf("watchcache.NewManager: %v", err)
			}
			defer mgr.Close()

			unitCache, err := mgr.Objects("acme", work.GroupWork, work.KindUnit)
			if err != nil {
				t.Fatalf("mgr.Objects(unit): %v", err)
			}
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   tc.backend,
				Rand:      sim.NewDetRand(89),
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			blockCh := make(chan struct{})
			blockedOnce := make(chan struct{})
			var blockFlag atomic.Bool
			var onRelistCalls atomic.Int64
			var sawRecoveredKey atomic.Bool

			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client: wlClient,
				Watches: []controller.WatchSource{{
					Tenant: "acme",
					Group:  work.GroupWork,
					Kind:   work.KindUnit,
					Cache:  unitCache,
					KeyFunc: func(ev watchcache.Event) (string, bool) {
						if ev.Type == watchcache.EventPut && blockFlag.CompareAndSwap(false, true) {
							close(blockedOnce)
							<-blockCh
						}
						return "", false
					},
					OnRelist: func(context.Context) ([]string, error) {
						onRelistCalls.Add(1)
						return []string{"recovered-workload"}, nil
					},
				}},
				Reconcile: func(_ context.Context, key string) error {
					if key == "recovered-workload" {
						sawRecoveredKey.Store(true)
					}
					return nil
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = ctrl.Run(ctx)
			}()

			churnObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-0"}
			spec0, _ := work.EncodeUnitSpec(work.UnitSpec{Containers: singleContainer("img:0")})
			if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(churnObj, 0, spec0)); err != nil {
				t.Fatalf("create u-0: %v", err)
			}
			<-blockedOnce

			for i := 1; i <= 5; i++ {
				time.Sleep(2 * time.Millisecond)
				cur, err := tc.objects.Get(ctx, churnObj)
				if err != nil {
					t.Fatalf("get u-0 %d: %v", i, err)
				}
				spec, _ := work.EncodeUnitSpec(work.UnitSpec{Containers: singleContainer(fmt.Sprintf("img:%d", i))})
				if _, err := tc.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(churnObj, controller.EnvelopeRevision(cur), spec)); err != nil {
					t.Fatalf("update u-0 %d: %v", i, err)
				}
			}
			time.Sleep(5 * time.Millisecond)
			synctest.Wait()
			close(blockCh)

			for range 40 {
				time.Sleep(10 * time.Millisecond)
				synctest.Wait()
				if onRelistCalls.Load() >= 1 && sawRecoveredKey.Load() {
					break
				}
			}
			if onRelistCalls.Load() < 1 || !sawRecoveredKey.Load() {
				t.Fatalf("OnRelist calls=%d sawRecoveredKey=%v, want >=1 and true", onRelistCalls.Load(), sawRecoveredKey.Load())
			}

			cancel()
			wg.Wait()
		})
	})

	t.Run("MultiTenantPrimaryWatchWithKeyFuncRecoveredOnSecondaryRelist", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			tc := newTestCluster(t, "acme", 113)
			mgr, err := watchcache.NewManager(tc.root, watchcache.Config{
				MinEvents:        1,
				MinAge:           time.Millisecond,
				MaxEvents:        2,
				ReadWait:         200 * time.Millisecond,
				ProgressInterval: 10 * time.Millisecond,
				BookmarkInterval: time.Second,
			})
			if err != nil {
				t.Fatalf("watchcache.NewManager: %v", err)
			}
			defer mgr.Close()

			wlCache, err := mgr.Objects("acme", work.GroupWork, work.KindWorkload)
			if err != nil {
				t.Fatalf("mgr.Objects(workload): %v", err)
			}
			unitCache, err := mgr.Objects("acme", work.GroupWork, work.KindUnit)
			if err != nil {
				t.Fatalf("mgr.Objects(unit): %v", err)
			}
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme", "beta"),
				Principal: pWorkload,
				Backend:   tc.backend,
				Rand:      sim.NewDetRand(113),
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			blockCh := make(chan struct{})
			blockedOnce := make(chan struct{})
			var blockFlag atomic.Bool

			wlCtrl, err := controller.NewController(controller.RunnerConfig{
				Client: wlClient,
				Watches: []controller.WatchSource{
					{
						Tenant: "acme",
						Group:  work.GroupWork,
						Kind:   work.KindWorkload,
						Cache:  wlCache,
						KeyFunc: func(ev watchcache.Event) (string, bool) {
							parsed, err := keyspace.ParseRel("acme", ev.Key)
							if err != nil {
								return "", false
							}
							return "acme/" + parsed.Object.Name, true
						},
					},
					{
						Tenant: "acme",
						Group:  work.GroupWork,
						Kind:   work.KindUnit,
						Cache:  unitCache,
						KeyFunc: func(ev watchcache.Event) (string, bool) {
							parsed, err := keyspace.ParseRel("acme", ev.Key)
							if err != nil {
								return "", false
							}
							if parsed.Object.Name == "churn-0" {
								if ev.Type == watchcache.EventPut && blockFlag.CompareAndSwap(false, true) {
									close(blockedOnce)
									<-blockCh
								}
								return "", false
							}
							if idx := strings.LastIndex(parsed.Object.Name, "-"); idx > 0 {
								return "acme/" + parsed.Object.Name[:idx], true
							}
							return "", false
						},
					},
				},
				Reconcile: func(runCtx context.Context, key string) error {
					tn, name, ok := strings.Cut(key, "/")
					if !ok {
						return nil
					}
					return controller.ExecuteWorkloadReconcile(runCtx, wlClient, tn, name)
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = wlCtrl.Run(ctx)
			}()

			if _, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("web", 1, "nginx:1.27", nil)); err != nil {
				t.Fatalf("create web: %v", err)
			}
			webUnitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
			for range 40 {
				time.Sleep(10 * time.Millisecond)
				synctest.Wait()
				if _, err := tc.objects.Get(ctx, webUnitObj); err == nil {
					break
				}
			}
			if _, err := tc.objects.Get(ctx, webUnitObj); err != nil {
				t.Fatalf("initial web-0 missing: %v", err)
			}
			time.Sleep(20 * time.Millisecond)
			synctest.Wait()

			churnObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "churn-0"}
			churnSpec, _ := work.EncodeUnitSpec(work.UnitSpec{Containers: singleContainer("churn:0")})
			if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(churnObj, 0, churnSpec)); err != nil {
				t.Fatalf("create churn-0: %v", err)
			}
			<-blockedOnce

			if err := tc.objects.Delete(ctx, webUnitObj, 0); err != nil {
				t.Fatalf("delete web-0: %v", err)
			}
			for i := 1; i <= 5; i++ {
				time.Sleep(2 * time.Millisecond)
				cur, err := tc.objects.Get(ctx, churnObj)
				if err != nil {
					t.Fatalf("get churn-0 %d: %v", i, err)
				}
				spec, _ := work.EncodeUnitSpec(work.UnitSpec{Containers: singleContainer(fmt.Sprintf("churn:%d", i))})
				if _, err := tc.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(churnObj, controller.EnvelopeRevision(cur), spec)); err != nil {
					t.Fatalf("update churn-0 %d: %v", i, err)
				}
			}
			time.Sleep(5 * time.Millisecond)
			synctest.Wait()
			close(blockCh)

			recreated := false
			for range 60 {
				time.Sleep(10 * time.Millisecond)
				synctest.Wait()
				if wlCtrl.RelistCount() >= 1 {
					if _, err := tc.objects.Get(ctx, webUnitObj); err == nil {
						recreated = true
						break
					}
				}
			}
			if wlCtrl.RelistCount() < 1 {
				t.Fatalf("expected RelistCount >= 1, got %d", wlCtrl.RelistCount())
			}
			if !recreated {
				t.Fatal("deleted child unit web-0 was not recreated when primary watch used multi-tenant KeyFunc")
			}

			cancel()
			wg.Wait()
		})
	})

	t.Run("OnRelistTransientErrorRetriesWithBackoffUntilSuccess", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			tc := newTestCluster(t, "acme", 127)
			mgr, err := watchcache.NewManager(tc.root, watchcache.Config{
				MinEvents:        1,
				MinAge:           time.Millisecond,
				MaxEvents:        2,
				ReadWait:         200 * time.Millisecond,
				ProgressInterval: 10 * time.Millisecond,
				BookmarkInterval: time.Second,
			})
			if err != nil {
				t.Fatalf("watchcache.NewManager: %v", err)
			}
			defer mgr.Close()

			unitCache, err := mgr.Objects("acme", work.GroupWork, work.KindUnit)
			if err != nil {
				t.Fatalf("mgr.Objects(unit): %v", err)
			}
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   tc.backend,
				Rand:      sim.NewDetRand(127),
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			blockCh := make(chan struct{})
			blockedOnce := make(chan struct{})
			var blockFlag atomic.Bool
			var onRelistCalls atomic.Int64
			var errCalls atomic.Int64
			var sawRecoveredKey atomic.Bool

			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client:       wlClient,
				WatchBackoff: 5 * time.Millisecond,
				Watches: []controller.WatchSource{{
					Tenant: "acme",
					Group:  work.GroupWork,
					Kind:   work.KindUnit,
					Cache:  unitCache,
					KeyFunc: func(ev watchcache.Event) (string, bool) {
						if ev.Type == watchcache.EventPut && blockFlag.CompareAndSwap(false, true) {
							close(blockedOnce)
							<-blockCh
						}
						return "", false
					},
					OnRelist: func(context.Context) ([]string, error) {
						if onRelistCalls.Add(1) == 1 {
							return nil, errors.New("transient relist failure")
						}
						return []string{"recovered-after-retry"}, nil
					},
				}},
				Reconcile: func(_ context.Context, key string) error {
					if key == "recovered-after-retry" {
						sawRecoveredKey.Store(true)
					}
					return nil
				},
				OnError: func(_ string, _ error) {
					errCalls.Add(1)
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = ctrl.Run(ctx)
			}()

			churnObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-0"}
			spec0, _ := work.EncodeUnitSpec(work.UnitSpec{Containers: singleContainer("img:0")})
			if _, err := tc.objects.Create(ctx, pAdmin, controller.BuildSpecEnvelope(churnObj, 0, spec0)); err != nil {
				t.Fatalf("create u-0: %v", err)
			}
			<-blockedOnce

			for i := 1; i <= 5; i++ {
				time.Sleep(2 * time.Millisecond)
				cur, err := tc.objects.Get(ctx, churnObj)
				if err != nil {
					t.Fatalf("get u-0 %d: %v", i, err)
				}
				spec, _ := work.EncodeUnitSpec(work.UnitSpec{Containers: singleContainer(fmt.Sprintf("img:%d", i))})
				if _, err := tc.objects.Update(ctx, pAdmin, controller.BuildSpecEnvelope(churnObj, controller.EnvelopeRevision(cur), spec)); err != nil {
					t.Fatalf("update u-0 %d: %v", i, err)
				}
			}
			time.Sleep(5 * time.Millisecond)
			synctest.Wait()
			close(blockCh)

			for range 40 {
				time.Sleep(10 * time.Millisecond)
				synctest.Wait()
				if onRelistCalls.Load() >= 2 && sawRecoveredKey.Load() {
					break
				}
			}
			if onRelistCalls.Load() < 2 || errCalls.Load() < 1 || !sawRecoveredKey.Load() {
				t.Fatalf("onRelistCalls=%d errCalls=%d sawRecoveredKey=%v, want >=2, >=1, true", onRelistCalls.Load(), errCalls.Load(), sawRecoveredKey.Load())
			}

			cancel()
			wg.Wait()
		})
	})
}

func TestRoCK502OnExpiredContextPreservesIndeterminateAndRequeues(t *testing.T) {
	t.Run("CheckThenApplyPreservesK502FromRealObjectsOnExpiredCtx", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			tc := newTestCluster(t, "acme", 97)
			wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
			if err != nil {
				t.Fatalf("create workload: %v", err)
			}
			wlUID := controller.EnvelopeUID(wlDoc)
			uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
			uSpecV1, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
				OwnerUID:   wlUID,
				Containers: singleContainer("v1"),
			})
			if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpecV1), resource.ApplyOptions{}); err != nil {
				t.Fatalf("seed unit: %v", err)
			}

			// Wrap tenant.Store so Txn expires the per-call deadline and returns context.DeadlineExceeded,
			// causing real Objects.Apply to produce K502 while callCtx.Err() == context.DeadlineExceeded.
			var txnCalls atomic.Int64
			wrappedStore := &hookTxnStore{
				Store: tc.view,
				onTxn: func(callCtx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
					txnCalls.Add(1)
					time.Sleep(20 * time.Millisecond)
					return false, 0, callCtx.Err()
				},
			}
			objs := resource.NewObjects(wrappedStore, resource.Config{
				Now:           tc.clock.Now,
				Rand:          sim.RandReader(sim.NewDetRand(98)),
				Tenant:        "acme",
				Schemas:       work.Schemas(),
				Authorizer:    allowAllRefs{},
				ScopeResolver: testScopeResolver,
			})
			backend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
				"acme": {Objects: objs, Store: wrappedStore},
			}, tc.nodes, tc.health)
			client, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   backend,
				Rand:      sim.NewDetRand(97),
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			callCtx, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
			defer cancel()

			uSpecV2, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
				OwnerUID:   wlUID,
				Containers: singleContainer("v2"),
			})
			out, err := client.CheckThenApply(callCtx, "acme", uObj, nil, func(_ *lkal.Record) (lkal.Record, bool, error) {
				return uSpecV2, true, nil
			})
			if err == nil {
				t.Fatal("expected K502 error on expired per-call ctx, got nil")
			}
			if out.Attempts != 1 || txnCalls.Load() != 1 {
				t.Fatalf("attempts=%d txnCalls=%d, want 1 (no blind resend on expired ctx)", out.Attempts, txnCalls.Load())
			}
			if !errors.Is(err, ownership.ErrIndeterminateOutcome) {
				t.Fatalf("err %v does not match ownership.ErrIndeterminateOutcome", err)
			}
			var oe *ownership.Error
			if !errors.As(err, &oe) || oe.Code != ownership.CodeIndeterminateOutcome {
				t.Fatalf("errors.As(*ownership.Error) failed on %v", err)
			}
			if got := controller.ClassifyWriteError(err); got != controller.DispositionReReadOnIndeterminate {
				t.Fatalf("ClassifyWriteError(%v) = %v, want DispositionReReadOnIndeterminate", err, got)
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("err %v does not also unwrap context.DeadlineExceeded", err)
			}
		})
	})

	t.Run("RunnerRequeuesIndeterminateK502FromPerAttemptTimeoutAndNotFailClosed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			tc := newTestCluster(t, "acme", 101)
			wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
			if err != nil {
				t.Fatalf("create workload: %v", err)
			}
			wlUID := controller.EnvelopeUID(wlDoc)
			uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
			uSpecV1, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
				OwnerUID:   wlUID,
				Containers: singleContainer("v1"),
			})
			if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpecV1), resource.ApplyOptions{}); err != nil {
				t.Fatalf("seed unit: %v", err)
			}

			var attempts atomic.Int64
			fb := &faultBackend{Backend: tc.backend}
			fb.onApply = func(call int, callCtx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
				if call == 1 {
					// Expire the per-attempt context and return K502 (matching real Objects Txn deadline).
					time.Sleep(20 * time.Millisecond)
					return resource.ApplyResult{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "indeterminate transaction outcome"}
				}
				return tc.backend.Apply(callCtx, tn, p, decl, opts)
			}
			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   fb,
				Rand:      sim.NewDetRand(101),
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}

			uSpecV2, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
				OwnerUID:   wlUID,
				Containers: singleContainer("v2"),
			})
			var k201Attempts atomic.Int64
			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client:       wlClient,
				RequeueDelay: 15 * time.Millisecond,
				Reconcile: func(runCtx context.Context, key string) error {
					if key == "fail-closed" {
						k201Attempts.Add(1)
						return &ownership.Error{Code: ownership.CodeOwnershipConflict, Detail: "foreign owner"}
					}
					attempts.Add(1)
					attemptCtx, attemptCancel := context.WithTimeout(runCtx, 10*time.Millisecond)
					defer attemptCancel()
					_, err := wlClient.CheckThenApply(attemptCtx, "acme", uObj, nil, func(_ *lkal.Record) (lkal.Record, bool, error) {
						return uSpecV2, true, nil
					})
					return err
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = ctrl.Run(ctx)
			}()

			ctrl.Enqueue("w")
			ctrl.Enqueue("fail-closed")

			for range 20 {
				time.Sleep(10 * time.Millisecond)
				synctest.Wait()
				if attempts.Load() >= 2 {
					break
				}
			}
			if attempts.Load() != 2 {
				t.Fatalf("reconcile attempts for K502 key = %d, want 2 (initial timeout + requeued recovery)", attempts.Load())
			}
			if k201Attempts.Load() != 1 {
				t.Fatalf("reconcile attempts for fail-closed K201 key = %d, want 1 (must not requeue)", k201Attempts.Load())
			}
			doc, err := tc.objects.Get(ctx, uObj)
			if err != nil {
				t.Fatalf("get recovered unit: %v", err)
			}
			item, err := controller.DecodeUnitItem(doc)
			if err != nil {
				t.Fatalf("decode recovered unit: %v", err)
			}
			if item.Spec.Containers["main"].Image != "v2" {
				t.Fatalf("recovered unit image = %q, want v2", item.Spec.Containers["main"].Image)
			}

			cancel()
			wg.Wait()
		})
	})

	t.Run("UnresolvedK502PreservedWhenStep1ReReadGetFailsAcrossAllRoCEntrances", func(t *testing.T) {
		ctx := context.Background()
		tc := newTestCluster(t, "acme", 131)
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "w"}
		wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
		if err != nil {
			t.Fatalf("create workload: %v", err)
		}
		wlUID := controller.EnvelopeUID(wlDoc)
		uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
		uSpecV1, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   wlUID,
			Containers: singleContainer("v1"),
		})
		if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpecV1), resource.ApplyOptions{}); err != nil {
			t.Fatalf("seed unit: %v", err)
		}
		uSpecV2, _ := work.EncodeUnitSpec(work.UnitSpec{
			Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
			OwnerUID:   wlUID,
			Containers: singleContainer("v2"),
		})
		wlStatusRec, _ := work.EncodeWorkloadStatus(work.WorkloadStatus{
			ObservedGeneration: 1,
			DesiredUnits:       1,
			CurrentUnits:       1,
			ReadyUnits:         0,
			Conditions: map[string]work.Condition{
				work.ConditionReady:       {State: "false", Reason: "Reconciling"},
				work.ConditionProgressing: {State: "true", Reason: "Reconciling"},
			},
		})
		k502Err := &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "indeterminate write"}
		readErr := context.DeadlineExceeded

		checkPreserved := func(name string, attempts int, err error) {
			t.Helper()
			if err == nil {
				t.Fatalf("%s: expected wrapped K502 error, got nil", name)
			}
			if attempts != 1 {
				t.Fatalf("%s: attempts = %d, want 1", name, attempts)
			}
			if !errors.Is(err, ownership.ErrIndeterminateOutcome) {
				t.Fatalf("%s: err %v lost ownership.ErrIndeterminateOutcome", name, err)
			}
			if !errors.Is(err, readErr) {
				t.Fatalf("%s: err %v lost step-1 Get cause %v", name, err, readErr)
			}
			if got := controller.ClassifyWriteError(err); got != controller.DispositionReReadOnIndeterminate {
				t.Fatalf("%s: ClassifyWriteError = %v, want DispositionReReadOnIndeterminate", name, got)
			}
		}

		// 1. CheckThenApply
		{
			fb := &faultBackend{Backend: tc.backend}
			fb.onGet = func(call int, callCtx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
				if call == 2 {
					return lkal.Record{}, false, readErr
				}
				return tc.backend.Get(callCtx, tn, obj)
			}
			fb.onApply = func(_ int, _ context.Context, _ string, _ identity.Principal, _ lkal.Record, _ resource.ApplyOptions) (resource.ApplyResult, error) {
				return resource.ApplyResult{}, k502Err
			}
			cl, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: tc.clock, Rand: tc.rand,
			})
			out, err := cl.CheckThenApply(ctx, "acme", uObj, nil, func(_ *lkal.Record) (lkal.Record, bool, error) {
				return uSpecV2, true, nil
			})
			checkPreserved("CheckThenApply", out.Attempts, err)
		}

		// 2. CheckThenPrune
		{
			fb := &faultBackend{Backend: tc.backend}
			fb.onGet = func(call int, callCtx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
				if call == 2 {
					return lkal.Record{}, false, readErr
				}
				return tc.backend.Get(callCtx, tn, obj)
			}
			fb.onPrune = func(_ int, _ context.Context, _ string, _ identity.Principal, _ lkal.Record, _ resource.ApplyOptions) (resource.ApplyResult, error) {
				return resource.ApplyResult{}, k502Err
			}
			cl, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: fb, Clock: tc.clock, Rand: tc.rand,
			})
			out, err := cl.CheckThenPrune(ctx, "acme", uObj, nil, func(_ lkal.Record) (lkal.Record, bool, error) {
				return lkal.Record{}, true, nil
			})
			checkPreserved("CheckThenPrune", out.Attempts, err)
		}

		// 2b. CheckThenApplyExact
		{
			fb := &faultBackend{Backend: tc.backend}
			fb.onGet = func(call int, callCtx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
				if call == 2 {
					return lkal.Record{}, false, readErr
				}
				return tc.backend.Get(callCtx, tn, obj)
			}
			fb.onApplyExact = func(_ int, _ context.Context, _ string, _ identity.Principal, _ lkal.Record, _ resource.ApplyOptions) (resource.ApplyResult, error) {
				return resource.ApplyResult{}, k502Err
			}
			cl, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: tc.clock, Rand: tc.rand,
			})
			out, err := cl.CheckThenApplyExact(ctx, "acme", uObj, nil, func(_ lkal.Record) (lkal.Record, bool, error) {
				return uSpecV2, true, nil
			})
			checkPreserved("CheckThenApplyExact", out.Attempts, err)
		}

		// 3. CheckThenUpdateStatus
		{
			fb := &faultBackend{Backend: tc.backend}
			fb.onGet = func(call int, callCtx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
				if call == 2 {
					return lkal.Record{}, false, readErr
				}
				return tc.backend.Get(callCtx, tn, obj)
			}
			fb.onStatusCall = func(_ int, _ context.Context, _ string, _ lkal.Record) (lkal.Record, error) {
				return lkal.Record{}, k502Err
			}
			cl, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: tc.clock, Rand: tc.rand,
			})
			out, err := cl.CheckThenUpdateStatus(ctx, "acme", wlObj, nil, func(_ lkal.Record) (lkal.Record, bool, error) {
				return wlStatusRec, true, nil
			})
			checkPreserved("CheckThenUpdateStatus", out.Attempts, err)
		}

		// 4. CheckThenPatchStatus
		{
			fb := &faultBackend{Backend: tc.backend}
			fb.onGet = func(call int, callCtx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
				if call == 2 {
					return lkal.Record{}, false, readErr
				}
				return tc.backend.Get(callCtx, tn, obj)
			}
			fb.onPatch = func(_ int, _ context.Context, _ string, _ keyspace.Object, _ []patch.Op) (lkal.Record, error) {
				return lkal.Record{}, k502Err
			}
			cl, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.UnitPlacementControllerScope("acme"), Principal: pPlacement, Backend: fb, Clock: tc.clock, Rand: tc.rand,
			})
			out, err := cl.CheckThenPatchStatus(ctx, "acme", uObj, nil, func(_ lkal.Record) ([]patch.Op, bool, error) {
				return []patch.Op{{
					Kind: patch.OpSet,
					Path: "status/condition/" + work.ConditionScheduled,
					Value: lkal.Record{Fields: []lkal.Field{
						{Key: "state", Value: lkal.Enum("false")},
						{Key: "reason", Value: lkal.String("Unschedulable")},
					}},
				}}, true, nil
			})
			checkPreserved("CheckThenPatchStatus", out.Attempts, err)
		}

		// 5. CheckThenDelete
		{
			fb := &faultBackend{Backend: tc.backend}
			fb.onGet = func(call int, callCtx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
				if call == 2 {
					return lkal.Record{}, false, readErr
				}
				return tc.backend.Get(callCtx, tn, obj)
			}
			fb.onDelete = func(_ int, _ context.Context, _ string, _ keyspace.Object, _ int64) error {
				return k502Err
			}
			cl, _ := controller.NewScopedClient(controller.ClientConfig{
				Scope: controller.WorkloadControllerScope("acme"), Principal: pWorkload, Backend: fb, Clock: tc.clock, Rand: tc.rand,
			})
			_, err := cl.CheckThenDelete(ctx, "acme", uObj, nil, func(_ lkal.Record) (bool, error) {
				return true, nil
			})
			checkPreserved("CheckThenDelete", 1, err)
		}
	})

	t.Run("RunnerRequeuesWhenStep1ReReadGetTimesOutAfterLiveK502", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			tc := newTestCluster(t, "acme", 137)
			wlDoc, err := tc.objects.Create(ctx, pAdmin, makeWorkloadEnv("w", 1, "v1", nil))
			if err != nil {
				t.Fatalf("create workload: %v", err)
			}
			wlUID := controller.EnvelopeUID(wlDoc)
			uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "w-0"}
			uSpecV1, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
				OwnerUID:   wlUID,
				Containers: singleContainer("v1"),
			})
			if _, err := tc.objects.Apply(ctx, pWorkload, controller.BuildSpecEnvelope(uObj, 0, uSpecV1), resource.ApplyOptions{}); err != nil {
				t.Fatalf("seed unit: %v", err)
			}
			uSpecV2, _ := work.EncodeUnitSpec(work.UnitSpec{
				Owner:      lkal.Ref{work.QualifiedWorkload, "w"},
				OwnerUID:   wlUID,
				Containers: singleContainer("v2"),
			})

			// Reconcile 1: Apply returns K502 while attemptCtx is still live, then step-1 re-read Get fails with context.DeadlineExceeded.
			// Reconcile 2 (triggered by Runner requeue): Get + Apply succeed and converge to v2.
			var reconcileCalls atomic.Int64
			fb := &faultBackend{Backend: tc.backend}
			fb.onApply = func(call int, callCtx context.Context, tn string, p identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
				if call == 1 {
					return resource.ApplyResult{}, &ownership.Error{Code: ownership.CodeIndeterminateOutcome, Detail: "live K502"}
				}
				return tc.backend.Apply(callCtx, tn, p, decl, opts)
			}
			fb.onGet = func(call int, callCtx context.Context, tn string, obj keyspace.Object) (lkal.Record, bool, error) {
				if call == 2 {
					return lkal.Record{}, false, context.DeadlineExceeded
				}
				return tc.backend.Get(callCtx, tn, obj)
			}

			wlClient, err := controller.NewScopedClient(controller.ClientConfig{
				Scope:     controller.WorkloadControllerScope("acme"),
				Principal: pWorkload,
				Backend:   fb,
				Rand:      sim.NewDetRand(137),
			})
			if err != nil {
				t.Fatalf("NewScopedClient: %v", err)
			}
			ctrl, err := controller.NewController(controller.RunnerConfig{
				Client:       wlClient,
				RequeueDelay: 15 * time.Millisecond,
				Reconcile: func(runCtx context.Context, _ string) error {
					reconcileCalls.Add(1)
					_, err := wlClient.CheckThenApply(runCtx, "acme", uObj, nil, func(_ *lkal.Record) (lkal.Record, bool, error) {
						return uSpecV2, true, nil
					})
					return err
				},
			})
			if err != nil {
				t.Fatalf("NewController: %v", err)
			}

			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = ctrl.Run(ctx)
			}()

			ctrl.Enqueue("w")
			for range 20 {
				time.Sleep(10 * time.Millisecond)
				synctest.Wait()
				if reconcileCalls.Load() >= 2 {
					break
				}
			}
			if reconcileCalls.Load() != 2 {
				t.Fatalf("reconcileCalls = %d, want 2 (Runner must requeue unresolved K502 on step-1 Get failure)", reconcileCalls.Load())
			}
			doc, err := tc.objects.Get(ctx, uObj)
			if err != nil {
				t.Fatalf("get unit: %v", err)
			}
			item, err := controller.DecodeUnitItem(doc)
			if err != nil {
				t.Fatalf("decode unit: %v", err)
			}
			if item.Spec.Containers["main"].Image != "v2" {
				t.Fatalf("stored image = %q, want v2", item.Spec.Containers["main"].Image)
			}

			cancel()
			wg.Wait()
		})
	})
}

func TestUnitTemplateComparisonAndPeerContainerReconcile(t *testing.T) {
	cloneTemplate := func(in work.UnitTemplate) work.UnitTemplate {
		out := in
		out.Containers = cloneContainerMap(in.Containers)
		out.StopGraceMs = cloneInt64Ptr(in.StopGraceMs)
		out.BackoffBaseMs = cloneInt64Ptr(in.BackoffBaseMs)
		out.BackoffMaxMs = cloneInt64Ptr(in.BackoffMaxMs)
		out.BackoffResetMs = cloneInt64Ptr(in.BackoffResetMs)
		return out
	}

	base := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"app": {
				Order:      10,
				Image:      "app:v1",
				Command:    []string{"/app"},
				Args:       []string{"--serve"},
				Env:        map[string]string{"K": "V"},
				Mounts:     map[string]work.Mount{"cfg": {Source: "/src", Destination: "/dst", Type: "bind", Options: []string{"ro"}}},
				WorkingDir: "/work",
			},
		},
		RuntimeClass:   work.DefaultRuntimeClass,
		Restart:        "onFailure",
		StopGraceMs:    int64Ptr(10000),
		BackoffBaseMs:  int64Ptr(1000),
		BackoffMaxMs:   int64Ptr(300000),
		BackoffResetMs: int64Ptr(60000),
	}

	// Defaulted fields omitted must be equivalent to schema defaults.
	omittedDefaults := cloneTemplate(base)
	omittedDefaults.RuntimeClass = ""
	omittedDefaults.Restart = ""
	omittedDefaults.StopGraceMs = nil
	omittedDefaults.BackoffBaseMs = nil
	omittedDefaults.BackoffMaxMs = nil
	omittedDefaults.BackoffResetMs = nil
	c := omittedDefaults.Containers["app"]
	c.Mounts = map[string]work.Mount{"cfg": {Source: "/src", Destination: "/dst", Type: "", Options: []string{"ro"}}}
	omittedDefaults.Containers["app"] = c
	if !controller.TemplateEquivalent(base, omittedDefaults) {
		t.Fatal("expected omitted defaults to be equivalent to explicit schema defaults")
	}

	// Detect a change in each of the 7 UnitTemplate fields and each of the 7 ContainerSpec fields.
	diffCases := []struct {
		name   string
		mutate func(*work.UnitTemplate)
	}{
		{"template/containers_added", func(u *work.UnitTemplate) {
			u.Containers["proxy"] = work.ContainerSpec{Order: 20, Image: "proxy:v1"}
		}},
		{"template/containers_removed", func(u *work.UnitTemplate) {
			delete(u.Containers, "app")
			u.Containers["other"] = work.ContainerSpec{Order: 10, Image: "app:v1"}
		}},
		{"template/runtimeClass", func(u *work.UnitTemplate) { u.RuntimeClass = "kata" }},
		{"template/restart", func(u *work.UnitTemplate) { u.Restart = "always" }},
		{"template/stopGraceMs", func(u *work.UnitTemplate) { u.StopGraceMs = int64Ptr(5000) }},
		{"template/backoffBaseMs", func(u *work.UnitTemplate) { u.BackoffBaseMs = int64Ptr(2000) }},
		{"template/backoffMaxMs", func(u *work.UnitTemplate) { u.BackoffMaxMs = int64Ptr(120000) }},
		{"template/backoffResetMs", func(u *work.UnitTemplate) { u.BackoffResetMs = int64Ptr(30000) }},
		{"container/order", func(u *work.UnitTemplate) {
			cs := u.Containers["app"]
			cs.Order = 20
			u.Containers["app"] = cs
		}},
		{"container/image", func(u *work.UnitTemplate) {
			cs := u.Containers["app"]
			cs.Image = "app:v2"
			u.Containers["app"] = cs
		}},
		{"container/command", func(u *work.UnitTemplate) {
			cs := u.Containers["app"]
			cs.Command = []string{"/other"}
			u.Containers["app"] = cs
		}},
		{"container/args", func(u *work.UnitTemplate) {
			cs := u.Containers["app"]
			cs.Args = []string{"--debug"}
			u.Containers["app"] = cs
		}},
		{"container/env", func(u *work.UnitTemplate) {
			cs := u.Containers["app"]
			cs.Env["K"] = "V2"
			u.Containers["app"] = cs
		}},
		{"container/mounts", func(u *work.UnitTemplate) {
			cs := u.Containers["app"]
			cs.Mounts["cfg"] = work.Mount{Source: "/src", Destination: "/dst", Type: "tmpfs", Options: []string{"ro"}}
			u.Containers["app"] = cs
		}},
		{"container/workingDir", func(u *work.UnitTemplate) {
			cs := u.Containers["app"]
			cs.WorkingDir = "/other"
			u.Containers["app"] = cs
		}},
	}
	for _, tc := range diffCases {
		t.Run(tc.name, func(t *testing.T) {
			mut := cloneTemplate(base)
			tc.mutate(&mut)
			if controller.TemplateEquivalent(base, mut) {
				t.Fatalf("TemplateEquivalent failed to detect change in %s", tc.name)
			}
		})
	}

	ownerRef := lkal.Ref{work.QualifiedWorkload, "web"}

	t.Run("RemoveContainerTriggersActionApplyExact", func(t *testing.T) {
		acts, err := controller.ReconcileWorkload(controller.WorkloadSnapshot{
			Tenant:       "acme",
			WorkloadName: "web",
			Workload: &controller.WorkloadItem{
				Name:       "web",
				UID:        "11111111-1111-4111-8111-111111111111",
				Generation: 2,
				Revision:   2,
				Spec: work.WorkloadSpec{
					Replicas: 1,
					Template: work.UnitTemplate{
						Containers: map[string]work.ContainerSpec{
							"app": {Order: 10, Image: "app:v1"},
						},
					},
				},
			},
			Units: []controller.UnitItem{{
				Name:     "web-0",
				UID:      "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
				Revision: 3,
				Spec: work.UnitSpec{
					Owner:    ownerRef,
					OwnerUID: "11111111-1111-4111-8111-111111111111",
					Containers: map[string]work.ContainerSpec{
						"app":   {Order: 10, Image: "app:v1"},
						"proxy": {Order: 20, Image: "proxy:v1"},
					},
				},
			}},
		})
		if err != nil {
			t.Fatalf("ReconcileWorkload: %v", err)
		}
		if len(acts) == 0 || acts[0].Kind != controller.ActionApplyExact || acts[0].Object.Name != "web-0" {
			t.Fatalf("actions = %+v, want ActionApplyExact on web-0 first", acts)
		}
		if err := controller.InScope(controller.WorkloadControllerScope("acme"), acts[0].ToRequest()); err != nil {
			t.Fatalf("ActionApplyExact out of scope: %v", err)
		}
	})

	t.Run("AddContainerTriggersActionApplyExact", func(t *testing.T) {
		acts, err := controller.ReconcileWorkload(controller.WorkloadSnapshot{
			Tenant:       "acme",
			WorkloadName: "web",
			Workload: &controller.WorkloadItem{
				Name:       "web",
				UID:        "11111111-1111-4111-8111-111111111111",
				Generation: 2,
				Revision:   2,
				Spec: work.WorkloadSpec{
					Replicas: 1,
					Template: work.UnitTemplate{
						Containers: map[string]work.ContainerSpec{
							"app":   {Order: 10, Image: "app:v1"},
							"proxy": {Order: 20, Image: "proxy:v1"},
						},
					},
				},
			},
			Units: []controller.UnitItem{{
				Name:     "web-0",
				UID:      "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
				Revision: 3,
				Spec: work.UnitSpec{
					Owner:    ownerRef,
					OwnerUID: "11111111-1111-4111-8111-111111111111",
					Containers: map[string]work.ContainerSpec{
						"app": {Order: 10, Image: "app:v1"},
					},
				},
			}},
		})
		if err != nil {
			t.Fatalf("ReconcileWorkload: %v", err)
		}
		if len(acts) == 0 || acts[0].Kind != controller.ActionApplyExact || acts[0].Object.Name != "web-0" {
			t.Fatalf("actions = %+v, want ActionApplyExact on web-0 first", acts)
		}
		if err := controller.InScope(controller.WorkloadControllerScope("acme"), acts[0].ToRequest()); err != nil {
			t.Fatalf("ActionApplyExact out of scope: %v", err)
		}
	})

	t.Run("ChangeOnlyRuntimeClassTriggersActionApplyExact", func(t *testing.T) {
		acts, err := controller.ReconcileWorkload(controller.WorkloadSnapshot{
			Tenant:       "acme",
			WorkloadName: "web",
			Workload: &controller.WorkloadItem{
				Name:       "web",
				UID:        "11111111-1111-4111-8111-111111111111",
				Generation: 2,
				Revision:   2,
				Spec: work.WorkloadSpec{
					Replicas: 1,
					Template: work.UnitTemplate{
						Containers:   map[string]work.ContainerSpec{"app": {Order: 10, Image: "app:v1"}},
						RuntimeClass: "kata",
					},
				},
			},
			Units: []controller.UnitItem{{
				Name:     "web-0",
				UID:      "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
				Revision: 3,
				Spec: work.UnitSpec{
					Owner:        ownerRef,
					OwnerUID:     "11111111-1111-4111-8111-111111111111",
					Containers:   map[string]work.ContainerSpec{"app": {Order: 10, Image: "app:v1"}},
					RuntimeClass: work.DefaultRuntimeClass,
				},
			}},
		})
		if err != nil {
			t.Fatalf("ReconcileWorkload: %v", err)
		}
		if len(acts) == 0 || acts[0].Kind != controller.ActionApplyExact || acts[0].Object.Name != "web-0" {
			t.Fatalf("actions = %+v, want ActionApplyExact on web-0 first", acts)
		}
		if err := controller.InScope(controller.WorkloadControllerScope("acme"), acts[0].ToRequest()); err != nil {
			t.Fatalf("ActionApplyExact out of scope: %v", err)
		}
	})
}
