package work_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/work"
)

type allowAllAuthorizer struct{}

func (allowAllAuthorizer) Authorize(refs.Request) bool { return true }

var (
	actorAdmin     = refs.Principal{Type: "User", ID: "admin"}
	actorWorkload  = refs.Principal{Type: "ServiceAccount", ID: "workload"}
	actorPlacement = refs.Principal{Type: "ServiceAccount", ID: "unit-placement"}
)

func newTestObjects(t *testing.T, tenantName string, resolver resource.ScopeResolver) (*resource.Objects, tenant.Store) {
	t.Helper()
	ctx := context.Background()
	root := memstore.New()
	reg := tenant.NewRegistry(root)
	if err := reg.Register(ctx, tenantName); err != nil {
		t.Fatalf("register tenant %q: %v", tenantName, err)
	}
	view, err := reg.View(ctx, tenantName)
	if err != nil {
		t.Fatalf("open tenant view %q: %v", tenantName, err)
	}
	fixedNow := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	objs := resource.NewObjects(view, resource.Config{
		Now:           func() time.Time { return fixedNow },
		Rand:          sim.RandReader(sim.NewDetRand(1)),
		Tenant:        tenantName,
		Schemas:       work.Schemas(),
		Authorizer:    allowAllAuthorizer{},
		ScopeResolver: resolver,
	})
	return objs, view
}

func twoControllerScopeResolver(p refs.Principal, obj keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
	switch p {
	case actorAdmin:
		return "User:admin", ownership.RootScope(ownership.PermAll), nil
	case actorWorkload:
		if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
			return "ServiceAccount:workload", work.WorkloadUnitScope(), nil
		}
		return "ServiceAccount:workload", ownership.RootScope(ownership.PermRegular), nil
	case actorPlacement:
		if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
			return "ServiceAccount:unit-placement", work.PlacementUnitScope(), nil
		}
		return "", ownership.Scope{}, errors.New("unit-placement only writes unit objects")
	default:
		return "", ownership.Scope{}, errors.New("unknown principal")
	}
}

func workEnvelope(group, kind, name string, spec lkal.Record) lkal.Record {
	metaFields := make([]lkal.Field, 0, 3)
	if group != "" && group != work.GroupCore {
		metaFields = append(metaFields, lkal.Field{Key: "group", Value: lkal.String(group)})
	}
	metaFields = append(metaFields,
		lkal.Field{Key: "kind", Value: lkal.String(kind)},
		lkal.Field{Key: "name", Value: lkal.String(name)},
	)
	return lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: lkal.Record{Fields: metaFields}},
		{Key: "spec", Value: spec},
	}}
}

func fieldRecord(t *testing.T, rec lkal.Record, key string) lkal.Record {
	t.Helper()
	for _, f := range rec.Fields {
		if f.Key == key {
			r, ok := f.Value.(lkal.Record)
			if !ok {
				t.Fatalf("field %q is %T, want lkal.Record", key, f.Value)
			}
			return r
		}
	}
	t.Fatalf("missing field %q", key)
	return lkal.Record{}
}

func hasRecordField(rec lkal.Record, key string) bool {
	for _, f := range rec.Fields {
		if f.Key == key {
			return true
		}
	}
	return false
}

func int64Ptr(v int64) *int64 { return &v }

func TestSchemasCompileAndRegister(t *testing.T) {
	schemas := work.Schemas()
	for _, qkind := range []string{
		work.QualifiedWorkload,
		work.QualifiedUnit,
		work.QualifiedSecret,
		work.QualifiedConfigMap,
	} {
		ks := schemas[qkind]
		if ks == nil || ks.Schema() == nil {
			t.Fatalf("missing compiled KindSchema for %q", qkind)
		}
	}

	if work.WorkloadSchema() != schemas[work.QualifiedWorkload] {
		t.Fatal("WorkloadSchema mismatch")
	}
	if work.UnitSchema() != schemas[work.QualifiedUnit] {
		t.Fatal("UnitSchema mismatch")
	}
	if work.SecretSchema() != schemas[work.QualifiedSecret] {
		t.Fatal("SecretSchema mismatch")
	}
	if work.ConfigMapSchema() != schemas[work.QualifiedConfigMap] {
		t.Fatal("ConfigMapSchema mismatch")
	}

	// RegisterSchemas merges cleanly into an existing map and tolerates nil.
	work.RegisterSchemas(nil)
	dst := make(resource.Schemas)
	work.RegisterSchemas(dst)
	if len(dst) != 4 {
		t.Fatalf("RegisterSchemas populated %d entries, want 4", len(dst))
	}

	// Verify derived ref rules match ADR 0037.
	wlRules := work.WorkloadSchema().RefRules()
	if len(wlRules) != 1 || !slices.Equal(wlRules[0].Path, []string{"spec", "refs", "*"}) ||
		!slices.Equal(wlRules[0].Targets, []string{"secret", "configmap"}) {
		t.Fatalf("workload ref rules = %+v, want [spec/refs/* -> secret,configmap]", wlRules)
	}
	unitRules := work.UnitSchema().RefRules()
	if len(unitRules) != 2 {
		t.Fatalf("unit ref rules = %+v, want 2 rules", unitRules)
	}
	if !slices.Equal(unitRules[0].Path, []string{"spec", "owner"}) ||
		!slices.Equal(unitRules[0].Targets, []string{"workload.work.nayutar"}) {
		t.Fatalf("unit owner ref rule = %+v, want spec/owner -> workload.work.nayutar", unitRules[0])
	}
	if !slices.Equal(unitRules[1].Path, []string{"spec", "refs", "*"}) ||
		!slices.Equal(unitRules[1].Targets, []string{"secret", "configmap"}) {
		t.Fatalf("unit refs rule = %+v, want spec/refs/* -> secret,configmap", unitRules[1])
	}
	if len(work.SecretSchema().RefRules()) != 0 || len(work.ConfigMapSchema().RefRules()) != 0 {
		t.Fatal("secret/configmap must not declare ref rules")
	}
}

func TestWorkloadDefaultsBoundsRefsAndStatus(t *testing.T) {
	ctx := context.Background()
	objs, st := newTestObjects(t, "acme", twoControllerScopeResolver)

	// Create target secret and configmap in core group (meta/group omitted).
	secSpec, err := work.EncodeSecretSpec(work.SecretSpec{Data: map[string]string{"token": "s3cr3t"}})
	if err != nil {
		t.Fatalf("EncodeSecretSpec: %v", err)
	}
	if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupCore, work.KindSecret, "db-creds", secSpec)); err != nil {
		t.Fatalf("create secret: %v", err)
	}
	cmSpec, err := work.EncodeConfigMapSpec(work.ConfigMapSpec{Data: map[string]string{"mode": "prod"}})
	if err != nil {
		t.Fatalf("EncodeConfigMapSpec: %v", err)
	}
	if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupCore, work.KindConfigMap, "app-cfg", cmSpec)); err != nil {
		t.Fatalf("create configmap: %v", err)
	}

	// Create minimal workload referencing both secret and configmap; verify template defaults materialize.
	wlSpecRec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
		Replicas: 2,
		Template: work.ContainerTemplate{
			Image: "ghcr.io/example/api:1.0",
			Mounts: map[string]work.Mount{
				"data": {Source: "/var/lib/api", Destination: "/data"},
			},
		},
		Refs: map[string]lkal.Ref{
			"cfg":    {"configmap", "app-cfg"},
			"secret": {"secret", "db-creds"},
		},
	})
	if err != nil {
		t.Fatalf("EncodeWorkloadSpec: %v", err)
	}
	created, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindWorkload, "api", wlSpecRec))
	if err != nil {
		t.Fatalf("create workload: %v", err)
	}

	gotSpec, err := work.DecodeWorkloadSpec(fieldRecord(t, created, "spec"))
	if err != nil {
		t.Fatalf("DecodeWorkloadSpec: %v", err)
	}
	if gotSpec.Replicas != 2 {
		t.Fatalf("replicas = %d, want 2", gotSpec.Replicas)
	}
	if gotSpec.Template.Restart != "onFailure" {
		t.Fatalf("default restart = %q, want onFailure", gotSpec.Template.Restart)
	}
	if gotSpec.Template.StopGraceMs == nil || *gotSpec.Template.StopGraceMs != 10000 {
		t.Fatalf("default stopGraceMs = %v, want 10000", gotSpec.Template.StopGraceMs)
	}
	if gotSpec.Template.BackoffBaseMs == nil || *gotSpec.Template.BackoffBaseMs != 1000 {
		t.Fatalf("default backoffBaseMs = %v, want 1000", gotSpec.Template.BackoffBaseMs)
	}
	if gotSpec.Template.BackoffMaxMs == nil || *gotSpec.Template.BackoffMaxMs != 300000 {
		t.Fatalf("default backoffMaxMs = %v, want 300000", gotSpec.Template.BackoffMaxMs)
	}
	if gotSpec.Template.BackoffResetMs == nil || *gotSpec.Template.BackoffResetMs != 60000 {
		t.Fatalf("default backoffResetMs = %v, want 60000", gotSpec.Template.BackoffResetMs)
	}
	if gotSpec.Template.Mounts["data"].Type != "bind" {
		t.Fatalf("default mount type = %q, want bind", gotSpec.Template.Mounts["data"].Type)
	}

	// Verify back-reference index keys exist for both secret and configmap.
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "api"}
	for _, target := range []keyspace.Object{
		{Group: work.GroupCore, Kind: work.KindSecret, Name: "db-creds"},
		{Group: work.GroupCore, Kind: work.KindConfigMap, Name: "app-cfg"},
	} {
		brKey, err := (keyspace.Key{
			Family: keyspace.FamilyBackRef,
			Tenant: "acme",
			Object: target,
			Source: wlObj,
		}).Rel()
		if err != nil {
			t.Fatalf("backRefKey: %v", err)
		}
		if _, _, err := st.Get(ctx, brKey, 0); err != nil {
			t.Fatalf("expected back-ref %s: %v", brKey, err)
		}
	}

	// Replicas bounds: 0 and 1000 accepted; -1 and 1001 rejected.
	for _, replicas := range []int64{0, 1000} {
		sRec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: replicas,
			Template: work.ContainerTemplate{Image: "busybox:1.36"},
		})
		if err != nil {
			t.Fatalf("encode replicas=%d: %v", replicas, err)
		}
		name := "bound-zero"
		if replicas == 1000 {
			name = "bound-max"
		}
		if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindWorkload, name, sRec)); err != nil {
			t.Fatalf("create replicas=%d failed: %v", replicas, err)
		}
	}
	for _, badReplicas := range []int64{-1, 1001} {
		sRec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: badReplicas,
			Template: work.ContainerTemplate{Image: "busybox:1.36"},
		})
		if err != nil {
			t.Fatalf("encode bad replicas=%d: %v", badReplicas, err)
		}
		if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindWorkload, "bad-replicas", sRec)); !errors.Is(err, envelope.ErrMalformed) {
			t.Fatalf("create replicas=%d = %v, want ErrMalformed", badReplicas, err)
		}
	}

	// Ref to disallowed kind (workload referencing another workload) fails with refs.ErrKind.
	badRefSpec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
		Replicas: 1,
		Template: work.ContainerTemplate{Image: "busybox:1.36"},
		Refs:     map[string]lkal.Ref{"parent": {work.QualifiedWorkload, "api"}},
	})
	if err != nil {
		t.Fatalf("encode bad ref spec: %v", err)
	}
	_, err = objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindWorkload, "bad-ref", badRefSpec))
	var refErr *refs.Error
	if !errors.As(err, &refErr) || refErr.Kind != refs.ErrKind {
		t.Fatalf("create workload ref to workload = %v, want refs.ErrKind", err)
	}

	// Duplicate mount destination violates unique-by = ["destination"].
	dupMountSpec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
		Replicas: 1,
		Template: work.ContainerTemplate{
			Image: "busybox:1.36",
			Mounts: map[string]work.Mount{
				"a": {Source: "/src/a", Destination: "/data"},
				"b": {Source: "/src/b", Destination: "/data"},
			},
		},
	})
	if err != nil {
		t.Fatalf("encode dup mount spec: %v", err)
	}
	if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindWorkload, "dup-mount", dupMountSpec)); !errors.Is(err, envelope.ErrMalformed) {
		t.Fatalf("create duplicate mount destination = %v, want ErrMalformed", err)
	}

	// Status update accepts augmented observedGeneration + condition + workload counters.
	wlStatusRec, err := work.EncodeWorkloadStatus(work.WorkloadStatus{
		ObservedGeneration: 1,
		Conditions: map[string]work.Condition{
			work.ConditionReady:       {State: "false", Reason: "Reconciling"},
			work.ConditionProgressing: {State: "true", Reason: "CreatingUnits"},
		},
		DesiredUnits: 2,
		CurrentUnits: 1,
		ReadyUnits:   0,
	})
	if err != nil {
		t.Fatalf("EncodeWorkloadStatus: %v", err)
	}
	statusCand := lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: fieldRecord(t, created, "meta")},
		{Key: "status", Value: wlStatusRec},
	}}
	updated, err := objs.UpdateStatus(ctx, statusCand)
	if err != nil {
		t.Fatalf("UpdateStatus(workload): %v", err)
	}
	gotStatus, err := work.DecodeWorkloadStatus(fieldRecord(t, updated, "status"))
	if err != nil {
		t.Fatalf("DecodeWorkloadStatus: %v", err)
	}
	if gotStatus.ObservedGeneration != 1 || gotStatus.DesiredUnits != 2 || gotStatus.CurrentUnits != 1 || gotStatus.ReadyUnits != 0 {
		t.Fatalf("decoded workload status = %+v", gotStatus)
	}
	if gotStatus.Conditions[work.ConditionReady].State != "false" || gotStatus.Conditions[work.ConditionReady].Since == "" {
		t.Fatalf("expected server-stamped Ready condition, got %+v", gotStatus.Conditions[work.ConditionReady])
	}
}

func TestUnitCooperativeOwnershipPruneAndBackRefs(t *testing.T) {
	ctx := context.Background()
	objs, st := newTestObjects(t, "acme", twoControllerScopeResolver)

	// Setup parent workload and referenced secret.
	secSpec, _ := work.EncodeSecretSpec(work.SecretSpec{Data: map[string]string{"k": "v"}})
	if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupCore, work.KindSecret, "tls", secSpec)); err != nil {
		t.Fatalf("create secret: %v", err)
	}
	wlSpec, _ := work.EncodeWorkloadSpec(work.WorkloadSpec{
		Replicas: 1,
		Template: work.ContainerTemplate{Image: "ghcr.io/example/web:1.0"},
	})
	if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindWorkload, "web", wlSpec)); err != nil {
		t.Fatalf("create workload: %v", err)
	}

	// Negative test: empty spec/placement = {} is rejected with K102.
	emptyPlacementDecl := workEnvelope(work.GroupWork, work.KindUnit, "web-0", lkal.Record{Fields: []lkal.Field{
		{Key: "owner", Value: lkal.Ref{work.QualifiedWorkload, "web"}},
		{Key: "template", Value: lkal.Record{Fields: []lkal.Field{{Key: "image", Value: lkal.String("ghcr.io/example/web:1.0")}}}},
		{Key: "placement", Value: lkal.Record{}},
	}})
	if _, err := objs.Apply(ctx, actorAdmin, emptyPlacementDecl, resource.ApplyOptions{}); !errors.Is(err, ownership.ErrEmptyRecord) {
		t.Fatalf("Apply(empty placement {}) = %v, want K102 ErrEmptyRecord", err)
	}

	// Actor 1 (workload controller) creates unit with absent spec/placement.
	unitSpecRec, err := work.EncodeUnitSpec(work.UnitSpec{
		Owner: lkal.Ref{work.QualifiedWorkload, "web"},
		Template: work.ContainerTemplate{
			Image: "ghcr.io/example/web:1.0",
			Env:   map[string]string{"PORT": "8080"},
		},
		Refs: map[string]lkal.Ref{
			"tls": {work.QualifiedSecret, "tls"},
		},
	})
	if err != nil {
		t.Fatalf("EncodeUnitSpec: %v", err)
	}
	if hasRecordField(unitSpecRec, "placement") {
		t.Fatal("unplaced UnitSpec must omit spec/placement")
	}

	resCreate, err := objs.Apply(ctx, actorWorkload, workEnvelope(work.GroupWork, work.KindUnit, "web-0", unitSpecRec), resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply(workload create unit): %v", err)
	}
	if !resCreate.Created {
		t.Fatal("expected Created=true")
	}
	if hasRecordField(fieldRecord(t, resCreate.Object, "spec"), "placement") {
		t.Fatal("newly created unit must not have spec/placement")
	}

	// Verify back-reference indices for spec/owner and spec/refs.
	unitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}
	for _, target := range []keyspace.Object{
		{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"},
		{Group: work.GroupCore, Kind: work.KindSecret, Name: "tls"},
	} {
		brKey, err := (keyspace.Key{
			Family: keyspace.FamilyBackRef,
			Tenant: "acme",
			Object: target,
			Source: unitObj,
		}).Rel()
		if err != nil {
			t.Fatalf("backRefKey: %v", err)
		}
		if _, _, err := st.Get(ctx, brKey, 0); err != nil {
			t.Fatalf("expected back-ref %s: %v", brKey, err)
		}
	}

	// Actor 2 (unit-placement controller) applies spec/placement without touching owner/template/refs.
	placeRec, err := work.EncodePlacement(work.Placement{Node: "node-a", Epoch: 1})
	if err != nil {
		t.Fatalf("EncodePlacement: %v", err)
	}
	placeDecl := workEnvelope(work.GroupWork, work.KindUnit, "web-0", lkal.Record{Fields: []lkal.Field{
		{Key: "placement", Value: placeRec},
	}})
	resPlace, err := objs.Apply(ctx, actorPlacement, placeDecl, resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply(unit-placement place): %v", err)
	}
	placedSpec, err := work.DecodeUnitSpec(fieldRecord(t, resPlace.Object, "spec"))
	if err != nil {
		t.Fatalf("DecodeUnitSpec(placed): %v", err)
	}
	if placedSpec.Placement == nil || placedSpec.Placement.Node != "node-a" || placedSpec.Placement.Epoch != 1 {
		t.Fatalf("placement = %+v, want {node-a 1}", placedSpec.Placement)
	}

	// Actor 1 updates spec/template/image while Actor 2 owns spec/placement — no K201 conflict!
	updatedUnitSpecRec, err := work.EncodeUnitSpec(work.UnitSpec{
		Owner: lkal.Ref{work.QualifiedWorkload, "web"},
		Template: work.ContainerTemplate{
			Image: "ghcr.io/example/web:1.1",
			Env:   map[string]string{"PORT": "8080"},
		},
		Refs: map[string]lkal.Ref{
			"tls": {work.QualifiedSecret, "tls"},
		},
	})
	if err != nil {
		t.Fatalf("EncodeUnitSpec(v1.1): %v", err)
	}
	resUpdate, err := objs.Apply(ctx, actorWorkload, workEnvelope(work.GroupWork, work.KindUnit, "web-0", updatedUnitSpecRec), resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply(workload template update alongside placement): %v", err)
	}
	afterUpdate, err := work.DecodeUnitSpec(fieldRecord(t, resUpdate.Object, "spec"))
	if err != nil {
		t.Fatalf("DecodeUnitSpec(afterUpdate): %v", err)
	}
	if afterUpdate.Template.Image != "ghcr.io/example/web:1.1" {
		t.Fatalf("image = %q, want 1.1", afterUpdate.Template.Image)
	}
	if afterUpdate.Placement == nil || afterUpdate.Placement.Node != "node-a" || afterUpdate.Placement.Epoch != 1 {
		t.Fatalf("placement disturbed by workload apply: %+v", afterUpdate.Placement)
	}

	// Negative cross-subtree tests: both actors attempting to write the other's owned subtree fail with K201!
	placementTriesTemplate := workEnvelope(work.GroupWork, work.KindUnit, "web-0", lkal.Record{Fields: []lkal.Field{
		{Key: "template", Value: lkal.Record{Fields: []lkal.Field{{Key: "image", Value: lkal.String("evil:latest")}}}},
		{Key: "placement", Value: placeRec},
	}})
	if _, err := objs.Apply(ctx, actorPlacement, placementTriesTemplate, resource.ApplyOptions{}); !errors.Is(err, ownership.ErrOwnershipConflict) {
		t.Fatalf("unit-placement writing spec/template/image = %v, want K201 ErrOwnershipConflict", err)
	}

	workloadTriesPlacement := workEnvelope(work.GroupWork, work.KindUnit, "web-0", lkal.Record{Fields: []lkal.Field{
		{Key: "owner", Value: lkal.Ref{work.QualifiedWorkload, "web"}},
		{Key: "template", Value: lkal.Record{Fields: []lkal.Field{{Key: "image", Value: lkal.String("ghcr.io/example/web:1.1")}}}},
		{Key: "placement", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "node", Value: lkal.String("node-b")},
			{Key: "epoch", Value: lkal.Int(2)},
		}}},
	}})
	if _, err := objs.Apply(ctx, actorWorkload, workloadTriesPlacement, resource.ApplyOptions{}); !errors.Is(err, ownership.ErrOwnershipConflict) {
		t.Fatalf("workload writing spec/placement = %v, want K201 ErrOwnershipConflict", err)
	}

	// Actor 2 prunes spec/placement on eviction -> bottom-up removes spec/placement cleanly without K102 or K201!
	pruneDecl := workEnvelope(work.GroupWork, work.KindUnit, "web-0", lkal.Record{})
	resPrune, err := objs.Prune(ctx, actorPlacement, pruneDecl, resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("Prune(unit-placement evict): %v", err)
	}
	prunedSpecRec := fieldRecord(t, resPrune.Object, "spec")
	if hasRecordField(prunedSpecRec, "placement") {
		t.Fatalf("spec/placement was not bottom-up removed by Prune: %+v", prunedSpecRec)
	}
	prunedSpec, err := work.DecodeUnitSpec(prunedSpecRec)
	if err != nil {
		t.Fatalf("DecodeUnitSpec(pruned): %v", err)
	}
	if prunedSpec.Placement != nil || prunedSpec.Template.Image != "ghcr.io/example/web:1.1" || !slices.Equal(prunedSpec.Owner, lkal.Ref{work.QualifiedWorkload, "web"}) {
		t.Fatalf("unexpected spec after placement prune: %+v", prunedSpec)
	}

	// Actor 2 re-places unit on node-b with epoch = 2.
	rePlaceRec, err := work.EncodePlacement(work.Placement{Node: "node-b", Epoch: 2})
	if err != nil {
		t.Fatalf("EncodePlacement(re-place): %v", err)
	}
	resRePlace, err := objs.Apply(ctx, actorPlacement, workEnvelope(work.GroupWork, work.KindUnit, "web-0", lkal.Record{Fields: []lkal.Field{
		{Key: "placement", Value: rePlaceRec},
	}}), resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply(re-place): %v", err)
	}
	rePlacedSpec, err := work.DecodeUnitSpec(fieldRecord(t, resRePlace.Object, "spec"))
	if err != nil {
		t.Fatalf("DecodeUnitSpec(re-placed): %v", err)
	}
	if rePlacedSpec.Placement == nil || rePlacedSpec.Placement.Node != "node-b" || rePlacedSpec.Placement.Epoch != 2 {
		t.Fatalf("re-placed placement = %+v, want {node-b 2}", rePlacedSpec.Placement)
	}

	// Verify unit status update & decode (phase, assignedNode, restartCount, lastExitCode, conditions).
	unitStatusRec, err := work.EncodeUnitStatus(work.UnitStatus{
		ObservedGeneration: 4,
		Conditions: map[string]work.Condition{
			work.ConditionScheduled: {State: "true", Reason: "Placed"},
			work.ConditionReady:     {State: "true", Reason: "Running"},
			work.ConditionEvicted:   {State: "false", Reason: "Healthy"},
		},
		Phase:        work.PhaseRunning,
		AssignedNode: "node-b",
		RestartCount: int64Ptr(0),
		LastExitCode: int64Ptr(0),
	})
	if err != nil {
		t.Fatalf("EncodeUnitStatus: %v", err)
	}
	resStatus, err := objs.UpdateStatus(ctx, lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: fieldRecord(t, resRePlace.Object, "meta")},
		{Key: "status", Value: unitStatusRec},
	}})
	if err != nil {
		t.Fatalf("UpdateStatus(unit): %v", err)
	}
	gotStatus, err := work.DecodeUnitStatus(fieldRecord(t, resStatus, "status"))
	if err != nil {
		t.Fatalf("DecodeUnitStatus: %v", err)
	}
	if gotStatus.Phase != work.PhaseRunning || gotStatus.AssignedNode != "node-b" ||
		gotStatus.RestartCount == nil || *gotStatus.RestartCount != 0 ||
		gotStatus.LastExitCode == nil || *gotStatus.LastExitCode != 0 {
		t.Fatalf("unexpected decoded unit status: %+v", gotStatus)
	}

	// Standalone unit (without spec/owner) is allowed and creates no owner back-ref.
	standaloneSpec, err := work.EncodeUnitSpec(work.UnitSpec{
		Template: work.ContainerTemplate{Image: "busybox:1.36"},
	})
	if err != nil {
		t.Fatalf("EncodeUnitSpec(standalone): %v", err)
	}
	if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindUnit, "standalone-0", standaloneSpec)); err != nil {
		t.Fatalf("create standalone unit: %v", err)
	}
	standaloneObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "standalone-0"}
	prefix, _ := keyspace.BackRefPrefix(keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"})
	kvs, _, _, err := st.Range(ctx, prefix, 0, 100, "")
	if err != nil {
		t.Fatalf("range backrefs: %v", err)
	}
	for _, kv := range kvs {
		parsed, err := keyspace.ParseRel("acme", kv.Key)
		if err != nil {
			t.Fatalf("ParseRel(%s): %v", kv.Key, err)
		}
		if parsed.Source == standaloneObj {
			t.Fatalf("standalone unit unexpectedly has owner back-ref %s", kv.Key)
		}
	}
}

func TestToNodeUnit(t *testing.T) {
	specRec, err := work.EncodeUnitSpec(work.UnitSpec{
		Owner: lkal.Ref{work.QualifiedWorkload, "api"},
		Template: work.ContainerTemplate{
			Image:   "ghcr.io/example/api:2.0",
			Command: []string{"/bin/api"},
			Args:    []string{"--port", "8080"},
			Env: map[string]string{
				"Z_VAR": "last",
				"A_VAR": "first",
			},
			Mounts: map[string]work.Mount{
				"z-logs": {Source: "/var/log/api", Destination: "/logs", Options: []string{"ro"}},
				"a-data": {Source: "/var/lib/api", Destination: "/data"},
			},
			WorkingDir: "/app",
		},
		Placement: &work.Placement{Node: "node-a", Epoch: 1},
	})
	if err != nil {
		t.Fatalf("EncodeUnitSpec: %v", err)
	}

	got, err := work.ToNodeUnit("tenant-a", "api-0", specRec)
	if err != nil {
		t.Fatalf("ToNodeUnit: %v", err)
	}
	if got.ID != "api-0" || got.Tenant != "tenant-a" || got.Image != "ghcr.io/example/api:2.0" {
		t.Fatalf("identity/image = (%q, %q, %q)", got.ID, got.Tenant, got.Image)
	}
	if !slices.Equal(got.Command, []string{"/bin/api"}) || !slices.Equal(got.Args, []string{"--port", "8080"}) {
		t.Fatalf("command/args = (%v, %v)", got.Command, got.Args)
	}
	if !slices.Equal(got.Env, []string{"A_VAR=first", "Z_VAR=last"}) {
		t.Fatalf("env = %v, want sorted [A_VAR=first Z_VAR=last]", got.Env)
	}
	if len(got.Mounts) != 2 || got.Mounts[0].Destination != "/data" || got.Mounts[0].Type != "bind" ||
		got.Mounts[1].Destination != "/logs" || !slices.Equal(got.Mounts[1].Options, []string{"ro"}) {
		t.Fatalf("mounts = %+v", got.Mounts)
	}
	if got.WorkingDir != "/app" {
		t.Fatalf("workingDir = %q, want /app", got.WorkingDir)
	}
	wantLC := lifecycle.Spec{
		RestartPolicy:  lifecycle.RestartOnFailure,
		StopGraceMs:    10000,
		BackoffBaseMs:  1000,
		BackoffMaxMs:   300000,
		BackoffResetMs: 60000,
		CNICount:       2,
	}
	if got.Lifecycle != wantLC {
		t.Fatalf("lifecycle = %+v, want %+v", got.Lifecycle, wantLC)
	}

	// Explicit zero values for stopGraceMs/backoffResetMs and restart=.never are preserved.
	explicitSpec, err := work.EncodeUnitSpec(work.UnitSpec{
		Template: work.ContainerTemplate{
			Image:          "busybox:1.36",
			Restart:        "never",
			StopGraceMs:    int64Ptr(0),
			BackoffBaseMs:  int64Ptr(500),
			BackoffMaxMs:   int64Ptr(5000),
			BackoffResetMs: int64Ptr(0),
		},
	})
	if err != nil {
		t.Fatalf("EncodeUnitSpec(explicit): %v", err)
	}
	gotExplicit, err := work.ToNodeUnit("tenant-a", "job-0", explicitSpec)
	if err != nil {
		t.Fatalf("ToNodeUnit(explicit): %v", err)
	}
	if gotExplicit.Lifecycle.RestartPolicy != lifecycle.RestartNever ||
		gotExplicit.Lifecycle.StopGraceMs != 0 ||
		gotExplicit.Lifecycle.BackoffBaseMs != 500 ||
		gotExplicit.Lifecycle.BackoffMaxMs != 5000 ||
		gotExplicit.Lifecycle.BackoffResetMs != 0 {
		t.Fatalf("explicit lifecycle = %+v", gotExplicit.Lifecycle)
	}

	// Cross-check parity with core/node.DecodeConfig on the same unit fields.
	nodeCfg, err := node.DecodeConfig("parity.lkal", []byte(`@lkal "0.1"
containerd { socket = "/run/containerd/containerd.sock" }
cni {
  ranges {
    primary { subnet = "10.244.0.0/24" }
  }
}
netpol { policyFile = "/etc/nayutar/netpol.lkal" }
unit {
  id = "api-0"
  tenant = "tenant-a"
  image = "ghcr.io/example/api:2.0"
  command = ["/bin/api"]
  args = ["--port", "8080"]
  env {
    Z_VAR = "last"
    A_VAR = "first"
  }
  mounts {
    z-logs {
      source = "/var/log/api"
      destination = "/logs"
      options = ["ro"]
    }
    a-data {
      source = "/var/lib/api"
      destination = "/data"
    }
  }
  workingDir = "/app"
}
`))
	if err != nil {
		t.Fatalf("node.DecodeConfig: %v", err)
	}
	if got.ID != nodeCfg.Unit.ID || got.Tenant != nodeCfg.Unit.Tenant || got.Image != nodeCfg.Unit.Image ||
		!slices.Equal(got.Command, nodeCfg.Unit.Command) || !slices.Equal(got.Args, nodeCfg.Unit.Args) ||
		!slices.Equal(got.Env, nodeCfg.Unit.Env) || got.WorkingDir != nodeCfg.Unit.WorkingDir ||
		got.Lifecycle != nodeCfg.Unit.Lifecycle || len(got.Mounts) != len(nodeCfg.Unit.Mounts) {
		t.Fatalf("ToNodeUnit diverged from node.DecodeConfig:\ngot:  %+v\nwant: %+v", got, nodeCfg.Unit)
	}

	// Rejection cases: invalid tenant, invalid/overlong unit name, injected tenant field,
	// backoffMaxMs < backoffBaseMs, unclean paths, root mount destination, duplicate mount destination.
	badCases := []struct {
		name     string
		tenant   string
		unitName string
		spec     lkal.Record
	}{
		{
			name:     "invalid tenant",
			tenant:   "BAD_TENANT",
			unitName: "api-0",
			spec:     specRec,
		},
		{
			name:     "invalid unit name",
			tenant:   "tenant-a",
			unitName: "BAD_NAME",
			spec:     specRec,
		},
		{
			name:     "overlong unit name (>63)",
			tenant:   "tenant-a",
			unitName: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			spec:     specRec,
		},
		{
			name:     "spec attempts tenant injection",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "tenant", Value: lkal.String("tenant-b")},
				{Key: "template", Value: lkal.Record{Fields: []lkal.Field{{Key: "image", Value: lkal.String("busybox")}}}},
			}},
		},
		{
			name:     "template attempts tenant injection",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "template", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "tenant", Value: lkal.String("tenant-b")},
					{Key: "image", Value: lkal.String("busybox")},
				}}},
			}},
		},
		{
			name:     "backoffMaxMs < backoffBaseMs",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "template", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "image", Value: lkal.String("busybox")},
					{Key: "backoffBaseMs", Value: lkal.Int(5000)},
					{Key: "backoffMaxMs", Value: lkal.Int(1000)},
				}}},
			}},
		},
		{
			name:     "relative workingDir",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "template", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "image", Value: lkal.String("busybox")},
					{Key: "workingDir", Value: lkal.String("relative/dir")},
				}}},
			}},
		},
		{
			name:     "root mount destination",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "template", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "image", Value: lkal.String("busybox")},
					{Key: "mounts", Value: lkal.Record{Fields: []lkal.Field{
						{Key: "root", Value: lkal.Record{Fields: []lkal.Field{
							{Key: "source", Value: lkal.String("/var/data")},
							{Key: "destination", Value: lkal.String("/")},
						}}},
					}}},
				}}},
			}},
		},
		{
			name:     "relative bind mount source",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "template", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "image", Value: lkal.String("busybox")},
					{Key: "mounts", Value: lkal.Record{Fields: []lkal.Field{
						{Key: "m", Value: lkal.Record{Fields: []lkal.Field{
							{Key: "source", Value: lkal.String("rel/path")},
							{Key: "destination", Value: lkal.String("/data")},
						}}},
					}}},
				}}},
			}},
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := work.ToNodeUnit(tc.tenant, tc.unitName, tc.spec); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestProjectLifecyclePhase(t *testing.T) {
	cases := []struct {
		name string
		st   lifecycle.State
		want work.Phase
	}{
		{"init", lifecycle.State{Phase: lifecycle.PhaseInit}, work.PhasePending},
		{"starting", lifecycle.State{Phase: lifecycle.PhaseStarting, DesiredRunning: true}, work.PhasePending},
		{"running", lifecycle.State{Phase: lifecycle.PhaseRunning, DesiredRunning: true}, work.PhaseRunning},
		{"backoff", lifecycle.State{Phase: lifecycle.PhaseBackoff, DesiredRunning: true, HasExited: true, LastExitCode: 1}, work.PhasePending},
		{"rolling_back", lifecycle.State{Phase: lifecycle.PhaseRollingBack, Failed: true}, work.PhaseFailed},
		{"stopping_explicit_unexited", lifecycle.State{Phase: lifecycle.PhaseStopping}, work.PhaseStopped},
		{"stopping_after_exit_zero", lifecycle.State{Phase: lifecycle.PhaseStopping, HasExited: true, LastExitCode: 0}, work.PhaseSucceeded},
		{"stopping_after_exit_nonzero", lifecycle.State{Phase: lifecycle.PhaseStopping, HasExited: true, LastExitCode: 137}, work.PhaseFailed},
		{"stopping_failed_flag", lifecycle.State{Phase: lifecycle.PhaseStopping, Failed: true, HasExited: true, LastExitCode: 0}, work.PhaseFailed},
		{"stopped_explicit_never_ran", lifecycle.State{Phase: lifecycle.PhaseStopped}, work.PhaseStopped},
		{"stopped_setup_failed", lifecycle.State{Phase: lifecycle.PhaseStopped, Failed: true}, work.PhaseFailed},
		{"stopped_succeeded", lifecycle.State{Phase: lifecycle.PhaseStopped, HasExited: true, LastExitCode: 0}, work.PhaseSucceeded},
		{"stopped_failed_nonzero", lifecycle.State{Phase: lifecycle.PhaseStopped, HasExited: true, LastExitCode: 2}, work.PhaseFailed},
		{"stopped_failed_flag_precedence", lifecycle.State{Phase: lifecycle.PhaseStopped, Failed: true, HasExited: true, LastExitCode: 0}, work.PhaseFailed},
		{"unknown_phase_defensive", lifecycle.State{Phase: lifecycle.Phase(99)}, work.PhasePending},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := work.ProjectLifecyclePhase(tc.st)
			if got != tc.want {
				t.Fatalf("ProjectLifecyclePhase(%+v) = %q, want %q", tc.st, got, tc.want)
			}
			if !got.Valid() {
				t.Fatalf("projected phase %q is not valid", got)
			}
		})
	}
}

func TestSelectPlacementNodeAndEviction(t *testing.T) {
	// Empty list -> no selection.
	if got, ok := work.SelectPlacementNode("web-0", nil); ok || got != "" {
		t.Fatalf("empty candidates = (%q, %v), want (\"\", false)", got, ok)
	}

	// Excludes pending, notready, evictable=true, and invalid node names.
	ineligible := []work.NodeCandidate{
		{Name: "node-a", State: detector.StatePending, Evictable: false},
		{Name: "node-b", State: detector.StateNotReady, Evictable: false},
		{Name: "node-c", State: detector.StateNotReady, Evictable: true},
		{Name: "node-d", State: detector.StateReady, Evictable: true},
		{Name: "INVALID_NODE", State: detector.StateReady, Evictable: false},
	}
	if got, ok := work.SelectPlacementNode("web-0", ineligible); ok || got != "" {
		t.Fatalf("all ineligible = (%q, %v), want (\"\", false)", got, ok)
	}

	// Deterministic lexicographic minimum regardless of input slice order.
	base := []work.NodeCandidate{
		work.NodeCandidateFromRecord(liveness.Record{Node: "node-c", State: detector.StateReady, Evictable: false}),
		work.NodeCandidateFromRecord(liveness.Record{Node: "node-a", State: detector.StateReady, Evictable: true}),
		work.NodeCandidateFromRecord(liveness.Record{Node: "node-b", State: detector.StateReady, Evictable: false}),
		work.NodeCandidateFromRecord(liveness.Record{Node: "node-0", State: detector.StateNotReady, Evictable: false}),
	}
	got1, ok1 := work.SelectPlacementNode("web-0", base)
	if !ok1 || got1 != "node-b" {
		t.Fatalf("SelectPlacementNode(base) = (%q, %v), want (\"node-b\", true)", got1, ok1)
	}
	rev := slices.Clone(base)
	slices.Reverse(rev)
	got2, ok2 := work.SelectPlacementNode("web-0", rev)
	if !ok2 || got2 != got1 {
		t.Fatalf("SelectPlacementNode(reversed) = (%q, %v), want (%q, true)", got2, ok2, got1)
	}

	// Eviction predicate respects rate-limited evictable flag and missing registration.
	if work.ShouldEvictPlacement("", base) {
		t.Fatal("empty nodeName should not trigger eviction")
	}
	if work.ShouldEvictPlacement("node-b", base) {
		t.Fatal("ready non-evictable node-b should not be evicted")
	}
	if work.ShouldEvictPlacement("node-0", base) {
		t.Fatal("notready but non-evictable node-0 must not be evicted before permit")
	}
	if !work.ShouldEvictPlacement("node-a", base) {
		t.Fatal("evictable=true node-a must trigger eviction")
	}
	if !work.ShouldEvictPlacement("node-missing", base) {
		t.Fatal("deregistered node-missing must trigger eviction")
	}
}

func TestSpecAndStatusCodecRoundTripsAndErrors(t *testing.T) {
	// ContainerTemplate, WorkloadSpec, WorkloadStatus, UnitSpec, UnitStatus, SecretSpec, ConfigMapSpec round-trips.
	wlSpec := work.WorkloadSpec{
		Replicas: 3,
		Template: work.ContainerTemplate{
			Image:          "alpine:3.20",
			Command:        []string{"/bin/sh"},
			Args:           []string{"-c", "sleep 60"},
			Env:            map[string]string{"FOO": "bar"},
			Mounts:         map[string]work.Mount{"cfg": {Source: "/etc/cfg", Destination: "/cfg", Type: "bind", Options: []string{"ro"}}},
			WorkingDir:     "/work",
			Restart:        "always",
			StopGraceMs:    int64Ptr(5000),
			BackoffBaseMs:  int64Ptr(200),
			BackoffMaxMs:   int64Ptr(10000),
			BackoffResetMs: int64Ptr(30000),
		},
		Refs: map[string]lkal.Ref{"cfg": {"configmap", "app"}},
	}
	wlRec, err := work.EncodeWorkloadSpec(wlSpec)
	if err != nil {
		t.Fatalf("EncodeWorkloadSpec: %v", err)
	}
	wlDec, err := work.DecodeWorkloadSpec(wlRec)
	if err != nil {
		t.Fatalf("DecodeWorkloadSpec: %v", err)
	}
	wlRec2, err := work.EncodeWorkloadSpec(wlDec)
	if err != nil {
		t.Fatalf("re-encode WorkloadSpec: %v", err)
	}
	if !lkal.Equal(wlRec, wlRec2) {
		t.Fatalf("WorkloadSpec round-trip mismatch:\n%v\nvs\n%v", wlRec, wlRec2)
	}

	unitSpec := work.UnitSpec{
		Owner:     lkal.Ref{work.QualifiedWorkload, "api"},
		Template:  wlSpec.Template,
		Refs:      wlSpec.Refs,
		Placement: &work.Placement{Node: "node-1", Epoch: 2},
	}
	unitRec, err := work.EncodeUnitSpec(unitSpec)
	if err != nil {
		t.Fatalf("EncodeUnitSpec: %v", err)
	}
	unitDec, err := work.DecodeUnitSpec(unitRec)
	if err != nil {
		t.Fatalf("DecodeUnitSpec: %v", err)
	}
	unitRec2, err := work.EncodeUnitSpec(unitDec)
	if err != nil {
		t.Fatalf("re-encode UnitSpec: %v", err)
	}
	if !lkal.Equal(unitRec, unitRec2) {
		t.Fatalf("UnitSpec round-trip mismatch")
	}

	// Secret and ConfigMap empty spec round-trip without K102 nested empty map.
	emptySec, err := work.EncodeSecretSpec(work.SecretSpec{})
	if err != nil || len(emptySec.Fields) != 0 {
		t.Fatalf("EncodeSecretSpec(empty) = (%+v, %v), want empty record", emptySec, err)
	}
	if dec, err := work.DecodeSecretSpec(emptySec); err != nil || len(dec.Data) != 0 {
		t.Fatalf("DecodeSecretSpec(empty) = (%+v, %v)", dec, err)
	}
	cmRec, err := work.EncodeConfigMapSpec(work.ConfigMapSpec{Data: map[string]string{"a": "1", "b": "2"}})
	if err != nil {
		t.Fatalf("EncodeConfigMapSpec: %v", err)
	}
	cmDec, err := work.DecodeConfigMapSpec(cmRec)
	if err != nil || cmDec.Data["a"] != "1" || cmDec.Data["b"] != "2" {
		t.Fatalf("DecodeConfigMapSpec = (%+v, %v)", cmDec, err)
	}

	// Placement and UnitStatus error checks.
	if _, err := work.EncodePlacement(work.Placement{Node: "node-a", Epoch: 0}); err == nil {
		t.Fatal("expected error for epoch 0")
	}
	if _, err := work.EncodePlacement(work.Placement{Node: "Bad_Node", Epoch: 1}); err == nil {
		t.Fatal("expected error for invalid node label")
	}
	if _, err := work.EncodeUnitStatus(work.UnitStatus{Phase: work.Phase("bogus")}); err == nil {
		t.Fatal("expected error for bogus phase")
	}
	if _, err := work.DecodeUnitSpec(lkal.Record{Fields: []lkal.Field{{Key: "unknown", Value: lkal.Int(1)}}}); err == nil {
		t.Fatal("expected error for unknown unit spec field")
	}
	if _, err := work.DecodeWorkloadStatus(lkal.Record{Fields: []lkal.Field{{Key: "unknown", Value: lkal.Int(1)}}}); err == nil {
		t.Fatal("expected error for unknown workload status field")
	}
	if _, err := work.DecodeUnitStatus(lkal.Record{Fields: []lkal.Field{{Key: "unknown", Value: lkal.Int(1)}}}); err == nil {
		t.Fatal("expected error for unknown unit status field")
	}
	if _, err := work.DecodeSecretSpec(lkal.Record{Fields: []lkal.Field{{Key: "unknown", Value: lkal.Int(1)}}}); err == nil {
		t.Fatal("expected error for unknown secret spec field")
	}
}

// Verify work.Schemas() works cleanly with store.Rev / Objects.Get after Create.
func TestSecretAndConfigMapEmptyCreateInObjects(t *testing.T) {
	ctx := context.Background()
	objs, _ := newTestObjects(t, "acme", twoControllerScopeResolver)

	emptySec, _ := work.EncodeSecretSpec(work.SecretSpec{})
	secObj, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupCore, work.KindSecret, "empty-sec", emptySec))
	if err != nil {
		t.Fatalf("create empty secret: %v", err)
	}
	gotSec, err := objs.Get(ctx, keyspace.Object{Group: work.GroupCore, Kind: work.KindSecret, Name: "empty-sec"})
	if err != nil || !lkal.Equal(secObj, gotSec) {
		t.Fatalf("get empty secret = (%v, %v)", gotSec, err)
	}

	emptyCM, _ := work.EncodeConfigMapSpec(work.ConfigMapSpec{})
	cmObj, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupCore, work.KindConfigMap, "empty-cm", emptyCM))
	if err != nil {
		t.Fatalf("create empty configmap: %v", err)
	}
	gotCM, err := objs.Get(ctx, keyspace.Object{Group: work.GroupCore, Kind: work.KindConfigMap, Name: "empty-cm"})
	if err != nil || !lkal.Equal(cmObj, gotCM) {
		t.Fatalf("get empty configmap = (%v, %v)", gotCM, err)
	}

	// List returns both created core objects at a valid revision.
	listRes, err := objs.List(ctx, work.GroupCore, work.KindSecret, resource.ListOptions{})
	if err != nil || listRes.Revision < store.Rev(1) || len(listRes.Items) != 1 {
		t.Fatalf("list secrets = (%+v, %v)", listRes, err)
	}
}
