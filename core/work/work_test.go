package work_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/nodehealth"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/orderedset"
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
	actorAdmin     = identity.Principal{Type: "User", ID: "admin"}
	actorWorkload  = identity.Principal{Type: "ServiceAccount", ID: "workload"}
	actorPlacement = identity.Principal{Type: "ServiceAccount", ID: "unit-placement"}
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

func twoControllerScopeResolver(p identity.Principal, obj keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
	actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
	if err != nil {
		return "", ownership.Scope{}, err
	}
	switch p {
	case actorAdmin:
		return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
	case actorWorkload:
		if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
			return ownership.ActorID(actor), work.WorkloadUnitScope(), nil
		}
		return ownership.ActorID(actor), ownership.RootScope(ownership.PermRegular), nil
	case actorPlacement:
		if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
			return ownership.ActorID(actor), work.PlacementUnitScope(), nil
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

func oneContainer(image string) map[string]work.ContainerSpec {
	return map[string]work.ContainerSpec{
		"app": {Order: 10, Image: image},
	}
}

func rawContainer(order int64, image string, extra ...lkal.Field) lkal.Record {
	fields := []lkal.Field{
		{Key: "order", Value: lkal.Int(order)},
		{Key: "image", Value: lkal.String(image)},
	}
	fields = append(fields, extra...)
	return lkal.Record{Fields: fields}
}

func rawNContainers(n int) lkal.Record {
	fields := make([]lkal.Field, n)
	for i := range n {
		fields[i] = lkal.Field{
			Key:   fmt.Sprintf("c-%d", i),
			Value: rawContainer(int64((i+1)*10), "busybox:1.36"),
		}
	}
	return lkal.Record{Fields: fields}
}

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
	if work.UnitTemplateSchema() == nil {
		t.Fatal("UnitTemplateSchema returned nil")
	}

	// RegisterSchemas merges cleanly into an existing map and tolerates nil.
	work.RegisterSchemas(nil)
	dst := make(resource.Schemas)
	work.RegisterSchemas(dst)
	if len(dst) != 4 {
		t.Fatalf("RegisterSchemas populated %d entries, want 4", len(dst))
	}

	// Verify derived ref rules match schema declarations.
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

	// Verify standalone UnitTemplateSchema completes defaults and validates.
	tmplRec, err := work.EncodeUnitTemplate(work.UnitTemplate{
		Containers: oneContainer("busybox:1.36"),
	})
	if err != nil {
		t.Fatalf("EncodeUnitTemplate: %v", err)
	}
	completed, err := work.UnitTemplateSchema().Complete(tmplRec)
	if err != nil {
		t.Fatalf("UnitTemplateSchema().Complete: %v", err)
	}
	if err := work.UnitTemplateSchema().ValidateValue(completed); err != nil {
		t.Fatalf("UnitTemplateSchema().ValidateValue: %v", err)
	}
	decTmpl, err := work.DecodeUnitTemplate(completed.(lkal.Record))
	if err != nil {
		t.Fatalf("DecodeUnitTemplate(completed): %v", err)
	}
	if decTmpl.RuntimeClass != work.DefaultRuntimeClass || decTmpl.Restart != "onFailure" {
		t.Fatalf("completed template defaults = %+v", decTmpl)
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
		Template: work.UnitTemplate{
			Containers: map[string]work.ContainerSpec{
				"api": {
					Order: 10,
					Image: "ghcr.io/example/api:1.0",
					Mounts: map[string]work.Mount{
						"data": {Source: "/var/lib/api", Destination: "/data"},
					},
				},
				"proxy": {
					Order: 20,
					Image: "ghcr.io/example/proxy:1.0",
				},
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
	if gotSpec.Template.RuntimeClass != "runc" {
		t.Fatalf("default runtimeClass = %q, want runc", gotSpec.Template.RuntimeClass)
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
	if gotSpec.Template.Containers["api"].Mounts["data"].Type != "bind" {
		t.Fatalf("default mount type = %q, want bind", gotSpec.Template.Containers["api"].Mounts["data"].Type)
	}
	if len(gotSpec.Template.Containers) != 2 || gotSpec.Template.Containers["proxy"].Order != 20 {
		t.Fatalf("containers = %+v", gotSpec.Template.Containers)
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
			Template: work.UnitTemplate{Containers: oneContainer("busybox:1.36")},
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
			Template: work.UnitTemplate{Containers: oneContainer("busybox:1.36")},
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
		Template: work.UnitTemplate{Containers: oneContainer("busybox:1.36")},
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
		Template: work.UnitTemplate{
			Containers: map[string]work.ContainerSpec{
				"app": {
					Order: 10,
					Image: "busybox:1.36",
					Mounts: map[string]work.Mount{
						"a": {Source: "/src/a", Destination: "/data"},
						"b": {Source: "/src/b", Destination: "/data"},
					},
				},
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

func TestUnitAndWorkloadSchemaAcceptRejectTables(t *testing.T) {
	ctx := context.Background()
	objs, _ := newTestObjects(t, "acme", twoControllerScopeResolver)

	label63 := strings.Repeat("a", 63)
	label64 := strings.Repeat("a", 64)

	unitSpecCases := []struct {
		name    string
		spec    lkal.Record
		wantErr bool
		wantRC  string
	}{
		{
			name: "1 container with default runtimeClass",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: rawNContainers(1)},
			}},
			wantRC: "runc",
		},
		{
			name: "32 containers accepted",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: rawNContainers(32)},
			}},
			wantRC: "runc",
		},
		{
			name: "negative and zero unique orders accepted",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "first", Value: rawContainer(-10, "busybox:1.36")},
					{Key: "second", Value: rawContainer(0, "busybox:1.36")},
					{Key: "third", Value: rawContainer(10, "busybox:1.36")},
				}}},
			}},
			wantRC: "runc",
		},
		{
			name: "single-char and 63-byte container names and custom runtimeClass accepted",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "a", Value: rawContainer(1, "busybox:1.36")},
					{Key: "0", Value: rawContainer(2, "busybox:1.36")},
					{Key: label63, Value: rawContainer(3, "busybox:1.36")},
				}}},
				{Key: "runtimeClass", Value: lkal.String(label63)},
			}},
			wantRC: label63,
		},
		{
			name: "0 containers rejected",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{}},
			}},
			wantErr: true,
		},
		{
			name: "missing containers rejected",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "runtimeClass", Value: lkal.String("runc")},
			}},
			wantErr: true,
		},
		{
			name: "33 containers rejected",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: rawNContainers(33)},
			}},
			wantErr: true,
		},
		{
			name: "duplicate order rejected",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "a", Value: rawContainer(10, "busybox:1.36")},
					{Key: "b", Value: rawContainer(10, "busybox:1.36")},
				}}},
			}},
			wantErr: true,
		},
		{
			name: "missing order rejected",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "a", Value: lkal.Record{Fields: []lkal.Field{
						{Key: "image", Value: lkal.String("busybox:1.36")},
					}}},
				}}},
			}},
			wantErr: true,
		},
		{
			name: "bad container name uppercase rejected",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "App", Value: rawContainer(10, "busybox:1.36")},
				}}},
			}},
			wantErr: true,
		},
		{
			name: "bad container name leading dash rejected",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "-app", Value: rawContainer(10, "busybox:1.36")},
				}}},
			}},
			wantErr: true,
		},
		{
			name: "bad container name trailing dash rejected",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "app-", Value: rawContainer(10, "busybox:1.36")},
				}}},
			}},
			wantErr: true,
		},
		{
			name: "bad container name underscore rejected",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "app_1", Value: rawContainer(10, "busybox:1.36")},
				}}},
			}},
			wantErr: true,
		},
		{
			name: "bad container name dot rejected",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "app.1", Value: rawContainer(10, "busybox:1.36")},
				}}},
			}},
			wantErr: true,
		},
		{
			name: "bad container name 64 bytes rejected",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: label64, Value: rawContainer(10, "busybox:1.36")},
				}}},
			}},
			wantErr: true,
		},
		{
			name: "bad runtimeClass empty rejected",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: rawNContainers(1)},
				{Key: "runtimeClass", Value: lkal.String("")},
			}},
			wantErr: true,
		},
		{
			name: "bad runtimeClass uppercase rejected",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: rawNContainers(1)},
				{Key: "runtimeClass", Value: lkal.String("Kata")},
			}},
			wantErr: true,
		},
		{
			name: "bad runtimeClass underscore rejected",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: rawNContainers(1)},
				{Key: "runtimeClass", Value: lkal.String("kata_v2")},
			}},
			wantErr: true,
		},
		{
			name: "bad runtimeClass 64 bytes rejected",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: rawNContainers(1)},
				{Key: "runtimeClass", Value: lkal.String(label64)},
			}},
			wantErr: true,
		},
		{
			name: "closed unit spec rejects legacy spec/template",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "template", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "image", Value: lkal.String("busybox:1.36")},
				}}},
			}},
			wantErr: true,
		},
		{
			name: "closed unit spec rejects legacy spec/template alongside containers",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: rawNContainers(1)},
				{Key: "template", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "image", Value: lkal.String("busybox:1.36")},
				}}},
			}},
			wantErr: true,
		},
		{
			name: "closed container-spec rejects node-only cdiDevices",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "app", Value: rawContainer(10, "busybox:1.36", lkal.Field{
						Key:   "cdiDevices",
						Value: lkal.List{lkal.String("nvidia.com/gpu=all")},
					})},
				}}},
			}},
			wantErr: true,
		},
	}

	for i, tc := range unitSpecCases {
		t.Run("unit/"+tc.name, func(t *testing.T) {
			uName := fmt.Sprintf("u-case-%d", i)
			created, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindUnit, uName, tc.spec))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Create(%s) succeeded, want error", tc.name)
				}
				return
			}
			if err != nil {
				t.Fatalf("Create(%s) failed: %v", tc.name, err)
			}
			dec, err := work.DecodeUnitSpec(fieldRecord(t, created, "spec"))
			if err != nil {
				t.Fatalf("DecodeUnitSpec(%s): %v", tc.name, err)
			}
			if dec.RuntimeClass != tc.wantRC {
				t.Fatalf("runtimeClass = %q, want %q", dec.RuntimeClass, tc.wantRC)
			}
		})
	}

	// Mirror key container bounds and closed-record rejections on work.nayutar/workload.
	workloadSpecCases := []struct {
		name    string
		tmpl    lkal.Record
		wantErr bool
	}{
		{
			name: "1 container accepted",
			tmpl: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: rawNContainers(1)},
			}},
		},
		{
			name: "32 containers accepted",
			tmpl: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: rawNContainers(32)},
			}},
		},
		{
			name: "0 containers rejected",
			tmpl: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{}},
			}},
			wantErr: true,
		},
		{
			name: "33 containers rejected",
			tmpl: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: rawNContainers(33)},
			}},
			wantErr: true,
		},
		{
			name: "duplicate order rejected",
			tmpl: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "a", Value: rawContainer(10, "busybox:1.36")},
					{Key: "b", Value: rawContainer(10, "busybox:1.36")},
				}}},
			}},
			wantErr: true,
		},
		{
			name: "legacy single-container template/image rejected",
			tmpl: lkal.Record{Fields: []lkal.Field{
				{Key: "image", Value: lkal.String("busybox:1.36")},
			}},
			wantErr: true,
		},
		{
			name: "node-only cdiDevices rejected in workload template",
			tmpl: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "app", Value: rawContainer(10, "busybox:1.36", lkal.Field{
						Key:   "cdiDevices",
						Value: lkal.List{lkal.String("nvidia.com/gpu=all")},
					})},
				}}},
			}},
			wantErr: true,
		},
		{
			name: "bad runtimeClass rejected",
			tmpl: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: rawNContainers(1)},
				{Key: "runtimeClass", Value: lkal.String("BAD")},
			}},
			wantErr: true,
		},
	}

	for i, tc := range workloadSpecCases {
		t.Run("workload/"+tc.name, func(t *testing.T) {
			wName := fmt.Sprintf("wl-case-%d", i)
			spec := lkal.Record{Fields: []lkal.Field{
				{Key: "replicas", Value: lkal.Int(1)},
				{Key: "template", Value: tc.tmpl},
			}}
			_, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindWorkload, wName, spec))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Create(workload %s) succeeded, want error", tc.name)
				}
				return
			}
			if err != nil {
				t.Fatalf("Create(workload %s) failed: %v", tc.name, err)
			}
		})
	}

	// Unit status/containers accept/reject table.
	statusUnitSpec, err := work.EncodeUnitSpec(work.UnitSpec{Containers: oneContainer("busybox:1.36")})
	if err != nil {
		t.Fatalf("EncodeUnitSpec: %v", err)
	}
	baseUnit, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindUnit, "status-target", statusUnitSpec))
	if err != nil {
		t.Fatalf("create status-target: %v", err)
	}

	statusCases := []struct {
		name    string
		status  lkal.Record
		wantErr bool
	}{
		{
			name: "valid pending running exited container statuses",
			status: lkal.Record{Fields: []lkal.Field{
				{Key: "phase", Value: lkal.Enum("running")},
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "init-peer", Value: lkal.Record{Fields: []lkal.Field{
						{Key: "state", Value: lkal.Enum("exited")},
						{Key: "lastExitCode", Value: lkal.Int(0)},
					}}},
					{Key: "app", Value: lkal.Record{Fields: []lkal.Field{
						{Key: "state", Value: lkal.Enum("running")},
					}}},
					{Key: "helper", Value: lkal.Record{Fields: []lkal.Field{
						{Key: "state", Value: lkal.Enum("pending")},
					}}},
				}}},
			}},
		},
		{
			name: "missing state rejected",
			status: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "app", Value: lkal.Record{Fields: []lkal.Field{
						{Key: "lastExitCode", Value: lkal.Int(0)},
					}}},
				}}},
			}},
			wantErr: true,
		},
		{
			name: "invalid state enum rejected",
			status: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "app", Value: lkal.Record{Fields: []lkal.Field{
						{Key: "state", Value: lkal.Enum("crashed")},
					}}},
				}}},
			}},
			wantErr: true,
		},
		{
			name: "invalid container name key rejected",
			status: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "BAD_NAME", Value: lkal.Record{Fields: []lkal.Field{
						{Key: "state", Value: lkal.Enum("running")},
					}}},
				}}},
			}},
			wantErr: true,
		},
		{
			name: "unknown field in container-status rejected",
			status: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "app", Value: lkal.Record{Fields: []lkal.Field{
						{Key: "state", Value: lkal.Enum("running")},
						{Key: "extra", Value: lkal.Int(1)},
					}}},
				}}},
			}},
			wantErr: true,
		},
	}

	curMeta := fieldRecord(t, baseUnit, "meta")
	for _, tc := range statusCases {
		t.Run("unit-status/"+tc.name, func(t *testing.T) {
			cand := lkal.Record{Fields: []lkal.Field{
				{Key: "meta", Value: curMeta},
				{Key: "status", Value: tc.status},
			}}
			updated, err := objs.UpdateStatus(ctx, cand)
			if tc.wantErr {
				if !errors.Is(err, envelope.ErrMalformed) {
					t.Fatalf("UpdateStatus(%s) = %v, want ErrMalformed", tc.name, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("UpdateStatus(%s): %v", tc.name, err)
			}
			curMeta = fieldRecord(t, updated, "meta")
		})
	}
}

func TestUnitScopesAndDisjointness(t *testing.T) {
	wlScope := work.WorkloadUnitScope()
	plScope := work.PlacementUnitScope()

	wlRules := wlScope.Rules()
	if len(wlRules) != 12 {
		t.Fatalf("WorkloadUnitScope rule count = %d, want 12: %+v", len(wlRules), wlRules)
	}
	wantWorkloadRules := []struct {
		path  ownership.Path
		match ownership.MatchMode
	}{
		{ownership.Path{"spec", "owner"}, ownership.MatchExact},
		{ownership.Path{"spec", "containers"}, ownership.MatchSubtree},
		{ownership.Path{"spec", "runtimeClass"}, ownership.MatchExact},
		{ownership.Path{"spec", "restart"}, ownership.MatchExact},
		{ownership.Path{"spec", "stopGraceMs"}, ownership.MatchExact},
		{ownership.Path{"spec", "backoffBaseMs"}, ownership.MatchExact},
		{ownership.Path{"spec", "backoffMaxMs"}, ownership.MatchExact},
		{ownership.Path{"spec", "backoffResetMs"}, ownership.MatchExact},
		{ownership.Path{"spec", "devices"}, ownership.MatchSubtree},
		{ownership.Path{"spec", "deviceTopology"}, ownership.MatchSubtree},
		{ownership.Path{"spec", "refs"}, ownership.MatchSubtree},
		{ownership.Path{"spec", "ownerUid"}, ownership.MatchExact},
	}
	for i, want := range wantWorkloadRules {
		got := wlRules[i]
		if !got.Prefix.Equal(want.path) || got.Match != want.match || got.Perms != ownership.PermRegular {
			t.Fatalf("WorkloadUnitScope rule[%d] = %+v, want {Prefix:%v Match:%v Perms:PermRegular}", i, got, want.path, want.match)
		}
	}

	plRules := plScope.Rules()
	if len(plRules) != 1 || !plRules[0].Prefix.Equal(ownership.Path{"spec", "placement"}) ||
		plRules[0].Match != ownership.MatchSubtree || plRules[0].Perms != ownership.PermRegular {
		t.Fatalf("PlacementUnitScope rules = %+v, want [Subtree(spec/placement, PermRegular)]", plRules)
	}

	// Verify pairwise rule disjointness.
	rulesOverlap := func(a, b ownership.Rule) bool {
		if a.Match == ownership.MatchRoot || b.Match == ownership.MatchRoot {
			return true
		}
		if a.Prefix.Equal(b.Prefix) {
			return true
		}
		if a.Match == ownership.MatchSubtree && a.Prefix.IsProperAncestorOf(b.Prefix) {
			return true
		}
		if b.Match == ownership.MatchSubtree && b.Prefix.IsProperAncestorOf(a.Prefix) {
			return true
		}
		return false
	}
	for _, wr := range wlRules {
		for _, pr := range plRules {
			if rulesOverlap(wr, pr) {
				t.Fatalf("WorkloadUnitScope rule %+v overlaps PlacementUnitScope rule %+v", wr, pr)
			}
		}
	}

	// Verify concrete leaf path permissions across both scopes.
	workloadPaths := []ownership.Path{
		{"spec", "owner"},
		{"spec", "ownerUid"},
		{"spec", "containers", "app", "order"},
		{"spec", "containers", "app", "image"},
		{"spec", "containers", "app", "mounts", "data", "destination"},
		{"spec", "runtimeClass"},
		{"spec", "restart"},
		{"spec", "stopGraceMs"},
		{"spec", "backoffBaseMs"},
		{"spec", "backoffMaxMs"},
		{"spec", "backoffResetMs"},
		{"spec", "devices", "gpu0", "class"},
		{"spec", "devices", "gpu0", "attributes", "memory", "min"},
		{"spec", "deviceTopology", "nvlink", "requests"},
		{"spec", "refs", "tls"},
	}
	for _, p := range workloadPaths {
		if wlScope.PermissionsFor(p) != ownership.PermRegular {
			t.Fatalf("WorkloadUnitScope.PermissionsFor(%s) = %v, want PermRegular", p, wlScope.PermissionsFor(p))
		}
		if plScope.PermissionsFor(p) != ownership.PermNone {
			t.Fatalf("PlacementUnitScope.PermissionsFor(%s) = %v, want PermNone", p, plScope.PermissionsFor(p))
		}
	}

	placementPaths := []ownership.Path{
		{"spec", "placement", "node"},
		{"spec", "placement", "epoch"},
		{"spec", "placement", "devices", "gpu0", "forNode"},
		{"spec", "placement", "devices", "gpu0", "ids"},
	}
	for _, p := range placementPaths {
		if plScope.PermissionsFor(p) != ownership.PermRegular {
			t.Fatalf("PlacementUnitScope.PermissionsFor(%s) = %v, want PermRegular", p, plScope.PermissionsFor(p))
		}
		if wlScope.PermissionsFor(p) != ownership.PermNone {
			t.Fatalf("WorkloadUnitScope.PermissionsFor(%s) = %v, want PermNone", p, wlScope.PermissionsFor(p))
		}
	}

	// Retired spec/template and nested paths under Exact rules are out of scope for both controllers.
	deniedPaths := []ownership.Path{
		{"spec", "template"},
		{"spec", "template", "image"},
		{"spec", "runtimeClass", "nested"},
		{"spec", "restart", "nested"},
		{"spec", "owner", "nested"},
		{"spec", "ownerUid", "nested"},
	}
	for _, p := range deniedPaths {
		if wlScope.PermissionsFor(p) != ownership.PermNone {
			t.Fatalf("WorkloadUnitScope.PermissionsFor(%s) = %v, want PermNone", p, wlScope.PermissionsFor(p))
		}
		if plScope.PermissionsFor(p) != ownership.PermNone {
			t.Fatalf("PlacementUnitScope.PermissionsFor(%s) = %v, want PermNone", p, plScope.PermissionsFor(p))
		}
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
		Template: work.UnitTemplate{Containers: oneContainer("ghcr.io/example/web:1.0")},
	})
	if _, err := objs.Create(ctx, actorAdmin, workEnvelope(work.GroupWork, work.KindWorkload, "web", wlSpec)); err != nil {
		t.Fatalf("create workload: %v", err)
	}

	// Negative test: empty spec/placement = {} is rejected with K102.
	emptyPlacementDecl := workEnvelope(work.GroupWork, work.KindUnit, "web-0", lkal.Record{Fields: []lkal.Field{
		{Key: "owner", Value: lkal.Ref{work.QualifiedWorkload, "web"}},
		{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "app", Value: rawContainer(10, "ghcr.io/example/web:1.0")},
		}}},
		{Key: "placement", Value: lkal.Record{}},
	}})
	if _, err := objs.Apply(ctx, actorAdmin, emptyPlacementDecl, resource.ApplyOptions{}); !errors.Is(err, ownership.ErrEmptyRecord) {
		t.Fatalf("Apply(empty placement {}) = %v, want K102 ErrEmptyRecord", err)
	}

	// Actor 1 (workload controller) creates unit with absent spec/placement.
	unitSpecRec, err := work.EncodeUnitSpec(work.UnitSpec{
		Owner:    lkal.Ref{work.QualifiedWorkload, "web"},
		OwnerUID: testOwnerUID1,
		Containers: map[string]work.ContainerSpec{
			"app": {
				Order: 10,
				Image: "ghcr.io/example/web:1.0",
				Env:   map[string]string{"PORT": "8080"},
			},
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

	// Out-of-scope write to unowned spec/placement by workload controller fails with K401 ErrPolicyDenied.
	workloadTriesUnownedPlacement := workEnvelope(work.GroupWork, work.KindUnit, "web-0", lkal.Record{Fields: []lkal.Field{
		{Key: "owner", Value: lkal.Ref{work.QualifiedWorkload, "web"}},
		{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "app", Value: rawContainer(10, "ghcr.io/example/web:1.0")},
		}}},
		{Key: "placement", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "node", Value: lkal.String("node-a")},
			{Key: "epoch", Value: lkal.Int(1)},
		}}},
	}})
	if _, err := objs.Apply(ctx, actorWorkload, workloadTriesUnownedPlacement, resource.ApplyOptions{}); !errors.Is(err, ownership.ErrPolicyDenied) {
		t.Fatalf("workload writing unowned spec/placement = %v, want K401 ErrPolicyDenied", err)
	}

	// Out-of-scope unit creation by unit-placement controller fails with K401 ErrPolicyDenied.
	placementTriesCreate := workEnvelope(work.GroupWork, work.KindUnit, "rogue-0", lkal.Record{Fields: []lkal.Field{
		{Key: "containers", Value: rawNContainers(1)},
		{Key: "placement", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "node", Value: lkal.String("node-a")},
			{Key: "epoch", Value: lkal.Int(1)},
		}}},
	}})
	if _, err := objs.Apply(ctx, actorPlacement, placementTriesCreate, resource.ApplyOptions{}); !errors.Is(err, ownership.ErrPolicyDenied) {
		t.Fatalf("unit-placement creating unit with spec/containers = %v, want K401 ErrPolicyDenied", err)
	}

	// Actor 2 (unit-placement controller) applies spec/placement without touching workload-owned fields.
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

	// Actor 1 updates spec/containers and spec/runtimeClass while Actor 2 owns spec/placement — no K201 conflict.
	updatedUnitSpecRec, err := work.EncodeUnitSpec(work.UnitSpec{
		Owner:    lkal.Ref{work.QualifiedWorkload, "web"},
		OwnerUID: testOwnerUID1,
		Containers: map[string]work.ContainerSpec{
			"app": {
				Order: 10,
				Image: "ghcr.io/example/web:1.1",
				Env:   map[string]string{"PORT": "8080"},
			},
			"proxy": {
				Order: 20,
				Image: "ghcr.io/example/proxy:1.0",
			},
		},
		RuntimeClass: "runc",
		Refs: map[string]lkal.Ref{
			"tls": {work.QualifiedSecret, "tls"},
		},
	})
	if err != nil {
		t.Fatalf("EncodeUnitSpec(v1.1): %v", err)
	}
	resUpdate, err := objs.Apply(ctx, actorWorkload, workEnvelope(work.GroupWork, work.KindUnit, "web-0", updatedUnitSpecRec), resource.ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply(workload containers update alongside placement): %v", err)
	}
	afterUpdate, err := work.DecodeUnitSpec(fieldRecord(t, resUpdate.Object, "spec"))
	if err != nil {
		t.Fatalf("DecodeUnitSpec(afterUpdate): %v", err)
	}
	if afterUpdate.Containers["app"].Image != "ghcr.io/example/web:1.1" || len(afterUpdate.Containers) != 2 {
		t.Fatalf("containers = %+v, want app v1.1 + proxy", afterUpdate.Containers)
	}
	if afterUpdate.Placement == nil || afterUpdate.Placement.Node != "node-a" || afterUpdate.Placement.Epoch != 1 {
		t.Fatalf("placement disturbed by workload apply: %+v", afterUpdate.Placement)
	}

	// Negative cross-subtree tests: both actors attempting to write the other's owned subtree fail with K201.
	placementTriesContainers := workEnvelope(work.GroupWork, work.KindUnit, "web-0", lkal.Record{Fields: []lkal.Field{
		{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "app", Value: rawContainer(10, "evil:latest")},
		}}},
		{Key: "placement", Value: placeRec},
	}})
	if _, err := objs.Apply(ctx, actorPlacement, placementTriesContainers, resource.ApplyOptions{}); !errors.Is(err, ownership.ErrOwnershipConflict) {
		t.Fatalf("unit-placement writing spec/containers = %v, want K201 ErrOwnershipConflict", err)
	}

	placementTriesRuntimeClass := workEnvelope(work.GroupWork, work.KindUnit, "web-0", lkal.Record{Fields: []lkal.Field{
		{Key: "runtimeClass", Value: lkal.String("kata")},
		{Key: "placement", Value: placeRec},
	}})
	if _, err := objs.Apply(ctx, actorPlacement, placementTriesRuntimeClass, resource.ApplyOptions{}); !errors.Is(err, ownership.ErrOwnershipConflict) {
		t.Fatalf("unit-placement writing spec/runtimeClass = %v, want K201 ErrOwnershipConflict", err)
	}

	workloadTriesPlacement := workEnvelope(work.GroupWork, work.KindUnit, "web-0", lkal.Record{Fields: []lkal.Field{
		{Key: "owner", Value: lkal.Ref{work.QualifiedWorkload, "web"}},
		{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "app", Value: rawContainer(10, "ghcr.io/example/web:1.1")},
		}}},
		{Key: "placement", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "node", Value: lkal.String("node-b")},
			{Key: "epoch", Value: lkal.Int(2)},
		}}},
	}})
	if _, err := objs.Apply(ctx, actorWorkload, workloadTriesPlacement, resource.ApplyOptions{}); !errors.Is(err, ownership.ErrOwnershipConflict) {
		t.Fatalf("workload writing spec/placement = %v, want K201 ErrOwnershipConflict", err)
	}

	// Workload pruning all containers (leaving empty containers) fails fail-closed.
	emptyContainersPrune := workEnvelope(work.GroupWork, work.KindUnit, "web-0", lkal.Record{Fields: []lkal.Field{
		{Key: "owner", Value: lkal.Ref{work.QualifiedWorkload, "web"}},
	}})
	if _, err := objs.Prune(ctx, actorWorkload, emptyContainersPrune, resource.ApplyOptions{}); err == nil {
		t.Fatal("Prune removing all containers succeeded, want error")
	}

	// Actor 2 prunes spec/placement on eviction -> bottom-up removes spec/placement cleanly without K102 or K201.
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
	if prunedSpec.Placement != nil || prunedSpec.Containers["app"].Image != "ghcr.io/example/web:1.1" || !slices.Equal(prunedSpec.Owner, lkal.Ref{work.QualifiedWorkload, "web"}) {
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

	// Verify unit status update & decode (phase, assignedNode, restartCount, lastExitCode, containers, conditions).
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
		Containers: map[string]work.ContainerStatus{
			"app":   {State: work.ContainerStateRunning},
			"proxy": {State: work.ContainerStateExited, LastExitCode: int64Ptr(0)},
		},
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
		gotStatus.LastExitCode == nil || *gotStatus.LastExitCode != 0 ||
		len(gotStatus.Containers) != 2 ||
		gotStatus.Containers["app"].State != work.ContainerStateRunning ||
		gotStatus.Containers["app"].LastExitCode != nil ||
		gotStatus.Containers["proxy"].State != work.ContainerStateExited ||
		gotStatus.Containers["proxy"].LastExitCode == nil || *gotStatus.Containers["proxy"].LastExitCode != 0 {
		t.Fatalf("unexpected decoded unit status: %+v", gotStatus)
	}

	// Standalone unit (without spec/owner) is allowed and creates no owner back-ref.
	standaloneSpec, err := work.EncodeUnitSpec(work.UnitSpec{
		Containers: oneContainer("busybox:1.36"),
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
		Owner:    lkal.Ref{work.QualifiedWorkload, "api"},
		OwnerUID: testOwnerUID1,
		Containers: map[string]work.ContainerSpec{
			"api": {
				Order:   10,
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
	if got.ID != "api-0" || got.Tenant != "tenant-a" || got.RuntimeClass != "runc" || len(got.Containers) != 1 {
		t.Fatalf("identity/runtimeClass/containers = (%q, %q, %q, %d)", got.ID, got.Tenant, got.RuntimeClass, len(got.Containers))
	}
	c0 := got.Containers[0]
	if c0.Name != "api" || c0.Order != 10 || c0.Image != "ghcr.io/example/api:2.0" || len(c0.CDIDevices) != 0 {
		t.Fatalf("container[0] = %+v", c0)
	}
	if !slices.Equal(c0.Command, []string{"/bin/api"}) || !slices.Equal(c0.Args, []string{"--port", "8080"}) {
		t.Fatalf("command/args = (%v, %v)", c0.Command, c0.Args)
	}
	if !slices.Equal(c0.Env, []string{"A_VAR=first", "Z_VAR=last"}) {
		t.Fatalf("env = %v, want sorted [A_VAR=first Z_VAR=last]", c0.Env)
	}
	if len(c0.Mounts) != 2 || c0.Mounts[0].Destination != "/data" || c0.Mounts[0].Type != "bind" ||
		c0.Mounts[1].Destination != "/logs" || !slices.Equal(c0.Mounts[1].Options, []string{"ro"}) {
		t.Fatalf("mounts = %+v", c0.Mounts)
	}
	if c0.WorkingDir != "/app" {
		t.Fatalf("workingDir = %q, want /app", c0.WorkingDir)
	}
	wantLC := lifecycle.Spec{
		RestartPolicy:  lifecycle.RestartOnFailure,
		StopGraceMs:    10000,
		BackoffBaseMs:  1000,
		BackoffMaxMs:   300000,
		BackoffResetMs: 60000,
		CNICount:       2,
		ContainerCount: 1,
	}
	if got.Lifecycle != wantLC {
		t.Fatalf("lifecycle = %+v, want %+v", got.Lifecycle, wantLC)
	}

	// Containers declared in scrambled textual order must come out strictly sorted by order.
	scrambledSpec := lkal.Record{Fields: []lkal.Field{
		{Key: "runtimeClass", Value: lkal.String("kata")},
		{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "third", Value: rawContainer(30, "img:3")},
			{Key: "first", Value: rawContainer(-5, "img:1")},
			{Key: "fourth", Value: rawContainer(100, "img:4")},
			{Key: "second", Value: rawContainer(0, "img:2")},
		}}},
	}}
	gotMulti, err := work.ToNodeUnit("tenant-a", "multi-0", scrambledSpec)
	if err != nil {
		t.Fatalf("ToNodeUnit(scrambled): %v", err)
	}
	if gotMulti.RuntimeClass != "kata" || gotMulti.Lifecycle.ContainerCount != 4 || len(gotMulti.Containers) != 4 {
		t.Fatalf("multi unit header = (rc=%q, lcCount=%d, len=%d)", gotMulti.RuntimeClass, gotMulti.Lifecycle.ContainerCount, len(gotMulti.Containers))
	}
	wantNames := []string{"first", "second", "third", "fourth"}
	wantOrders := []int64{-5, 0, 30, 100}
	for i := range wantNames {
		if gotMulti.Containers[i].Name != wantNames[i] || gotMulti.Containers[i].Order != wantOrders[i] {
			t.Fatalf("container[%d] = (%q, %d), want (%q, %d)",
				i, gotMulti.Containers[i].Name, gotMulti.Containers[i].Order, wantNames[i], wantOrders[i])
		}
		if len(gotMulti.Containers[i].CDIDevices) != 0 {
			t.Fatalf("container[%d] unexpectedly populated CDIDevices: %v", i, gotMulti.Containers[i].CDIDevices)
		}
	}

	// Explicit zero values for stopGraceMs/backoffResetMs and restart=.never are preserved.
	explicitSpec, err := work.EncodeUnitSpec(work.UnitSpec{
		Containers:     oneContainer("busybox:1.36"),
		Restart:        "never",
		StopGraceMs:    int64Ptr(0),
		BackoffBaseMs:  int64Ptr(500),
		BackoffMaxMs:   int64Ptr(5000),
		BackoffResetMs: int64Ptr(0),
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
		gotExplicit.Lifecycle.BackoffResetMs != 0 ||
		gotExplicit.Lifecycle.ContainerCount != 1 {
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
mountPolicy {
  allowedHostPaths {
    api-logs { pathPrefix = "/var/log/api", tenant = "tenant-a" }
    api-data { pathPrefix = "/var/lib/api", tenant = "tenant-a" }
  }
}
unit {
  id = "api-0"
  tenant = "tenant-a"
  containers {
    api {
      order = 10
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
  }
}
`))
	if err != nil {
		t.Fatalf("node.DecodeConfig: %v", err)
	}
	if got.ID != nodeCfg.Unit.ID || got.Tenant != nodeCfg.Unit.Tenant || got.RuntimeClass != nodeCfg.Unit.RuntimeClass ||
		got.Lifecycle != nodeCfg.Unit.Lifecycle || len(got.Containers) != len(nodeCfg.Unit.Containers) {
		t.Fatalf("ToNodeUnit diverged from node.DecodeConfig:\ngot:  %+v\nwant: %+v", got, nodeCfg.Unit)
	}
	nc0 := nodeCfg.Unit.Containers[0]
	if c0.Name != nc0.Name || c0.Order != nc0.Order || c0.Image != nc0.Image ||
		!slices.Equal(c0.Command, nc0.Command) || !slices.Equal(c0.Args, nc0.Args) ||
		!slices.Equal(c0.Env, nc0.Env) || c0.WorkingDir != nc0.WorkingDir ||
		len(c0.Mounts) != len(nc0.Mounts) {
		t.Fatalf("ToNodeUnit container[0] diverged from node.DecodeConfig:\ngot:  %+v\nwant: %+v", c0, nc0)
	}

	// Rejection cases: invalid tenant, invalid/overlong unit name, injected tenant/template/cdiDevices,
	// 0/33 containers, duplicate order, invalid runtimeClass, backoffMaxMs < backoffBaseMs,
	// unclean paths, root mount destination, relative bind mount source, duplicate mount destination.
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
			unitName: strings.Repeat("a", 64),
			spec:     specRec,
		},
		{
			name:     "spec attempts tenant injection",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "tenant", Value: lkal.String("tenant-b")},
				{Key: "containers", Value: rawNContainers(1)},
			}},
		},
		{
			name:     "container attempts tenant injection",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "app", Value: rawContainer(10, "busybox", lkal.Field{Key: "tenant", Value: lkal.String("tenant-b")})},
				}}},
			}},
		},
		{
			name:     "legacy spec/template rejected",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "template", Value: lkal.Record{Fields: []lkal.Field{{Key: "image", Value: lkal.String("busybox")}}}},
			}},
		},
		{
			name:     "container cdiDevices rejected",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "app", Value: rawContainer(10, "busybox", lkal.Field{
						Key:   "cdiDevices",
						Value: lkal.List{lkal.String("nvidia.com/gpu=all")},
					})},
				}}},
			}},
		},
		{
			name:     "0 containers",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{}},
			}},
		},
		{
			name:     "33 containers",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: rawNContainers(33)},
			}},
		},
		{
			name:     "duplicate container order",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "a", Value: rawContainer(10, "busybox")},
					{Key: "b", Value: rawContainer(10, "busybox")},
				}}},
			}},
		},
		{
			name:     "invalid runtimeClass",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: rawNContainers(1)},
				{Key: "runtimeClass", Value: lkal.String("BAD_RC")},
			}},
		},
		{
			name:     "backoffMaxMs < backoffBaseMs",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: rawNContainers(1)},
				{Key: "backoffBaseMs", Value: lkal.Int(5000)},
				{Key: "backoffMaxMs", Value: lkal.Int(1000)},
			}},
		},
		{
			name:     "relative workingDir",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "app", Value: rawContainer(10, "busybox", lkal.Field{Key: "workingDir", Value: lkal.String("relative/dir")})},
				}}},
			}},
		},
		{
			name:     "root mount destination",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "app", Value: rawContainer(10, "busybox", lkal.Field{
						Key: "mounts",
						Value: lkal.Record{Fields: []lkal.Field{
							{Key: "root", Value: lkal.Record{Fields: []lkal.Field{
								{Key: "source", Value: lkal.String("/var/data")},
								{Key: "destination", Value: lkal.String("/")},
							}}},
						}},
					})},
				}}},
			}},
		},
		{
			name:     "relative bind mount source",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "app", Value: rawContainer(10, "busybox", lkal.Field{
						Key: "mounts",
						Value: lkal.Record{Fields: []lkal.Field{
							{Key: "m", Value: lkal.Record{Fields: []lkal.Field{
								{Key: "source", Value: lkal.String("rel/path")},
								{Key: "destination", Value: lkal.String("/data")},
							}}},
						}},
					})},
				}}},
			}},
		},
		{
			name:     "duplicate mount destination",
			tenant:   "tenant-a",
			unitName: "api-0",
			spec: lkal.Record{Fields: []lkal.Field{
				{Key: "containers", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "app", Value: rawContainer(10, "busybox", lkal.Field{
						Key: "mounts",
						Value: lkal.Record{Fields: []lkal.Field{
							{Key: "a", Value: lkal.Record{Fields: []lkal.Field{
								{Key: "source", Value: lkal.String("/src/a")},
								{Key: "destination", Value: lkal.String("/data")},
							}}},
							{Key: "b", Value: lkal.Record{Fields: []lkal.Field{
								{Key: "source", Value: lkal.String("/src/b")},
								{Key: "destination", Value: lkal.String("/data")},
							}}},
						}},
					})},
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
	slotRunning := lifecycle.ContainerSlot{ImageReady: true, ContainerCreated: true, TaskCreated: true, TaskRunning: true}
	slotExitedZero := lifecycle.ContainerSlot{HasExited: true, LastExitCode: 0}
	slotExitedNonZero := lifecycle.ContainerSlot{HasExited: true, LastExitCode: 2}
	slotPending := lifecycle.ContainerSlot{}

	cases := []struct {
		name string
		st   lifecycle.State
		want work.Phase
	}{
		{"init", lifecycle.InitState(2), work.PhasePending},
		{"starting", lifecycle.State{Phase: lifecycle.PhaseStarting, DesiredRunning: true, Containers: []lifecycle.ContainerSlot{slotRunning, slotPending}}, work.PhasePending},
		{"running_all", lifecycle.State{Phase: lifecycle.PhaseRunning, DesiredRunning: true, Containers: []lifecycle.ContainerSlot{slotRunning, slotRunning}}, work.PhaseRunning},
		{"running_one_exited_zero_other_running", lifecycle.State{Phase: lifecycle.PhaseRunning, DesiredRunning: true, Containers: []lifecycle.ContainerSlot{slotExitedZero, slotRunning}}, work.PhaseRunning},
		{"backoff", lifecycle.State{Phase: lifecycle.PhaseBackoff, DesiredRunning: true, HasExited: true, LastExitCode: 1, Containers: []lifecycle.ContainerSlot{slotExitedZero, slotExitedNonZero}}, work.PhasePending},
		{"rolling_back", lifecycle.State{Phase: lifecycle.PhaseRollingBack, Failed: true, Containers: []lifecycle.ContainerSlot{slotExitedZero, slotPending}}, work.PhaseFailed},
		{"stopping_explicit_unexited", lifecycle.State{Phase: lifecycle.PhaseStopping, Containers: []lifecycle.ContainerSlot{slotPending, slotPending}}, work.PhaseStopped},
		{"stopping_explicit_one_clean_one_still_running", lifecycle.State{Phase: lifecycle.PhaseStopping, Containers: []lifecycle.ContainerSlot{slotExitedZero, slotRunning}}, work.PhaseStopped},
		{"stopping_all_exited_zero", lifecycle.State{Phase: lifecycle.PhaseStopping, HasExited: true, LastExitCode: 0, Containers: []lifecycle.ContainerSlot{slotExitedZero, slotExitedZero}}, work.PhaseSucceeded},
		{"stopping_after_exit_nonzero", lifecycle.State{Phase: lifecycle.PhaseStopping, HasExited: true, LastExitCode: 137, Containers: []lifecycle.ContainerSlot{slotExitedZero, {HasExited: true, LastExitCode: 137}}}, work.PhaseFailed},
		{"stopping_slot_nonzero_without_unit_has_exited", lifecycle.State{Phase: lifecycle.PhaseStopping, Containers: []lifecycle.ContainerSlot{slotExitedZero, slotExitedNonZero}}, work.PhaseFailed},
		{"stopping_failed_flag", lifecycle.State{Phase: lifecycle.PhaseStopping, Failed: true, HasExited: true, LastExitCode: 0, Containers: []lifecycle.ContainerSlot{slotExitedZero}}, work.PhaseFailed},
		{"stopped_explicit_never_ran", lifecycle.State{Phase: lifecycle.PhaseStopped, Containers: []lifecycle.ContainerSlot{slotPending}}, work.PhaseStopped},
		{"stopped_setup_failed", lifecycle.State{Phase: lifecycle.PhaseStopped, Failed: true, Containers: []lifecycle.ContainerSlot{slotPending}}, work.PhaseFailed},
		{"stopped_all_exited_zero", lifecycle.State{Phase: lifecycle.PhaseStopped, HasExited: true, LastExitCode: 0, Containers: []lifecycle.ContainerSlot{slotExitedZero, slotExitedZero}}, work.PhaseSucceeded},
		{"stopped_empty_slots_even_if_has_exited_zero", lifecycle.State{Phase: lifecycle.PhaseStopped, HasExited: true, LastExitCode: 0}, work.PhaseStopped},
		{"stopped_one_zero_one_nonzero_under_never", lifecycle.State{Phase: lifecycle.PhaseStopped, HasExited: true, LastExitCode: 2, Containers: []lifecycle.ContainerSlot{slotExitedZero, slotExitedNonZero}}, work.PhaseFailed},
		{"stopped_failed_nonzero_unit_only", lifecycle.State{Phase: lifecycle.PhaseStopped, HasExited: true, LastExitCode: 2}, work.PhaseFailed},
		{"stopped_failed_flag_precedence", lifecycle.State{Phase: lifecycle.PhaseStopped, Failed: true, HasExited: true, LastExitCode: 0, Containers: []lifecycle.ContainerSlot{slotExitedZero}}, work.PhaseFailed},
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

func TestProjectContainerStatusesAndLifecycleTransitions(t *testing.T) {
	if got := work.ProjectContainerStatuses(lifecycle.InitState(2), nil); got != nil {
		t.Fatalf("ProjectContainerStatuses(nil names) = %+v, want nil", got)
	}
	if got := work.ProjectContainerStatuses(lifecycle.State{}, []string{"a"}); got != nil {
		t.Fatalf("ProjectContainerStatuses(empty slots) = %+v, want nil", got)
	}

	// Drive real lifecycle.ApplyEvent on a 2-container .never unit:
	// 1. Start both containers -> both running, phase running.
	// 2. Container 0 exits 0 while container 1 runs -> phase remains running, statuses={a: exited(0), b: running}.
	// 3a. Branch A: container 1 exits 0 -> phase succeeded, statuses={a: exited(0), b: exited(0)}.
	// 3b. Branch B: container 1 exits 2 -> phase failed, statuses={a: exited(0), b: exited(2)}.
	spec := lifecycle.Spec{
		RestartPolicy:  lifecycle.RestartNever,
		StopGraceMs:    1000,
		BackoffBaseMs:  1000,
		BackoffMaxMs:   5000,
		BackoffResetMs: 10000,
		CNICount:       2,
		ContainerCount: 2,
	}
	names := []string{"a", "b"}
	st := lifecycle.InitState(2)
	initStatuses := work.ProjectContainerStatuses(st, names)
	if len(initStatuses) != 2 ||
		initStatuses["a"].State != work.ContainerStatePending || initStatuses["a"].LastExitCode != nil ||
		initStatuses["b"].State != work.ContainerStatePending || initStatuses["b"].LastExitCode != nil {
		t.Fatalf("init statuses = %+v", initStatuses)
	}

	bootEvents := []lifecycle.Event{
		{Kind: lifecycle.EvStartRequested, NowMs: 1},
		{Kind: lifecycle.EvNetnsCreated, NowMs: 2},
		{Kind: lifecycle.EvCNIAdded, CNIIndex: 0, NowMs: 3},
		{Kind: lifecycle.EvCNIAdded, CNIIndex: 1, NowMs: 4},
		{Kind: lifecycle.EvImageReady, ContainerIndex: 0, NowMs: 5},
		{Kind: lifecycle.EvImageReady, ContainerIndex: 1, NowMs: 6},
		{Kind: lifecycle.EvContainerCreated, ContainerIndex: 0, NowMs: 7},
		{Kind: lifecycle.EvContainerCreated, ContainerIndex: 1, NowMs: 8},
		{Kind: lifecycle.EvTaskStarted, ContainerIndex: 0, NowMs: 9},
		{Kind: lifecycle.EvTaskStarted, ContainerIndex: 1, NowMs: 10},
	}
	for _, ev := range bootEvents {
		st = lifecycle.ApplyEvent(spec, st, ev)
	}
	if work.ProjectLifecyclePhase(st) != work.PhaseRunning {
		t.Fatalf("after boot phase = %q, want running", work.ProjectLifecyclePhase(st))
	}

	// Container 0 exits 0 while container 1 keeps running.
	stAfterA := lifecycle.ApplyEvent(spec, st, lifecycle.Event{
		Kind:           lifecycle.EvTaskExited,
		ContainerIndex: 0,
		ExitCode:       0,
		NowMs:          20,
	})
	if got := work.ProjectLifecyclePhase(stAfterA); got != work.PhaseRunning {
		t.Fatalf("after container 0 exit 0, phase = %q, want running", got)
	}
	csAfterA := work.ProjectContainerStatuses(stAfterA, names)
	if csAfterA["a"].State != work.ContainerStateExited || csAfterA["a"].LastExitCode == nil || *csAfterA["a"].LastExitCode != 0 ||
		csAfterA["b"].State != work.ContainerStateRunning || csAfterA["b"].LastExitCode != nil {
		t.Fatalf("statuses after a exit 0 = %+v", csAfterA)
	}

	// Branch A: container 1 also exits 0 -> succeeded.
	stSucc := lifecycle.ApplyEvent(spec, stAfterA, lifecycle.Event{
		Kind:           lifecycle.EvTaskExited,
		ContainerIndex: 1,
		ExitCode:       0,
		NowMs:          30,
	})
	if got := work.ProjectLifecyclePhase(stSucc); got != work.PhaseSucceeded {
		t.Fatalf("after both exit 0, phase = %q, want succeeded", got)
	}
	csSucc := work.ProjectContainerStatuses(stSucc, names)
	if csSucc["a"].LastExitCode == csSucc["b"].LastExitCode {
		t.Fatal("distinct container statuses must not alias LastExitCode pointers")
	}
	if csSucc["b"].State != work.ContainerStateExited || csSucc["b"].LastExitCode == nil || *csSucc["b"].LastExitCode != 0 {
		t.Fatalf("statuses on success = %+v", csSucc)
	}

	// Branch B: container 1 exits non-zero (2) under .never -> failed.
	stFail := lifecycle.ApplyEvent(spec, stAfterA, lifecycle.Event{
		Kind:           lifecycle.EvTaskExited,
		ContainerIndex: 1,
		ExitCode:       2,
		NowMs:          30,
	})
	if got := work.ProjectLifecyclePhase(stFail); got != work.PhaseFailed {
		t.Fatalf("after container 1 exit 2 under .never, phase = %q, want failed", got)
	}
	csFail := work.ProjectContainerStatuses(stFail, names)
	if csFail["a"].State != work.ContainerStateExited || csFail["a"].LastExitCode == nil || *csFail["a"].LastExitCode != 0 ||
		csFail["b"].State != work.ContainerStateExited || csFail["b"].LastExitCode == nil || *csFail["b"].LastExitCode != 2 {
		t.Fatalf("statuses on failure = %+v", csFail)
	}

	// Verify TaskRunning takes precedence over HasExited if both are set.
	mixed := lifecycle.State{
		Containers: []lifecycle.ContainerSlot{
			{TaskRunning: true, HasExited: true, LastExitCode: 9},
		},
	}
	csMixed := work.ProjectContainerStatuses(mixed, []string{"x"})
	if csMixed["x"].State != work.ContainerStateRunning || csMixed["x"].LastExitCode != nil {
		t.Fatalf("running slot status = %+v, want running with nil LastExitCode", csMixed["x"])
	}
}

func TestProjectLifecyclePhaseStopDuringRestartStarting(t *testing.T) {
	cases := []struct {
		name      string
		names     []string
		failIndex int
	}{
		{name: "single_container", names: []string{"a"}, failIndex: 0},
		{name: "two_containers", names: []string{"a", "b"}, failIndex: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := len(tc.names)
			spec := lifecycle.Spec{
				RestartPolicy:  lifecycle.RestartOnFailure,
				StopGraceMs:    1000,
				BackoffBaseMs:  1000,
				BackoffMaxMs:   5000,
				BackoffResetMs: 10000,
				CNICount:       2,
				ContainerCount: n,
			}
			st := lifecycle.InitState(n)
			now := int64(1000)
			st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvStartRequested, NowMs: now})
			st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvNetnsCreated, NowMs: now})
			st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvCNIAdded, CNIIndex: 0, NowMs: now})
			st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvCNIAdded, CNIIndex: 1, NowMs: now})
			for i := range n {
				st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvImageReady, ContainerIndex: i, NowMs: now})
			}
			for i := range n {
				st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvContainerCreated, ContainerIndex: i, NowMs: now})
			}
			for i := range n {
				st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvTaskStarted, ContainerIndex: i, NowMs: now})
			}

			st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{
				Kind:           lifecycle.EvTaskExited,
				ContainerIndex: tc.failIndex,
				ExitCode:       7,
				NowMs:          1500,
			})
			for i := n - 1; i >= 0; i-- {
				if st.Containers[i].TaskRunning {
					st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvTermSent, ContainerIndex: i, NowMs: 1510})
					st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvTaskExited, ContainerIndex: i, ExitCode: 143, NowMs: 1520})
				}
			}
			for i := n - 1; i >= 0; i-- {
				st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvTaskDeleted, ContainerIndex: i, OK: true, NowMs: 1530})
			}
			for i := n - 1; i >= 0; i-- {
				st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvContainerDeleted, ContainerIndex: i, OK: true, NowMs: 1540})
			}

			restartAt := st.NextStartAtMs
			st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvContainerCreated, ContainerIndex: 0, NowMs: restartAt})
			st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvStopRequested, NowMs: restartAt + 1})
			st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvContainerDeleted, ContainerIndex: 0, OK: true, NowMs: restartAt + 2})
			st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvCNIDeleted, CNIIndex: 1, OK: true, NowMs: restartAt + 3})
			st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvCNIDeleted, CNIIndex: 0, OK: true, NowMs: restartAt + 4})
			st = lifecycle.ApplyEvent(spec, st, lifecycle.Event{Kind: lifecycle.EvNetnsRemoved, OK: true, NowMs: restartAt + 5})

			if st.Phase != lifecycle.PhaseStopped || st.HasExited || st.RestartCount != 1 {
				t.Fatalf("unexpected final lifecycle state: %+v", st)
			}
			if got := work.ProjectLifecyclePhase(st); got != work.PhaseStopped {
				t.Fatalf("ProjectLifecyclePhase = %q, want %q", got, work.PhaseStopped)
			}
			cs := work.ProjectContainerStatuses(st, tc.names)
			for _, name := range tc.names {
				if cs[name].State != work.ContainerStatePending || cs[name].LastExitCode != nil {
					t.Fatalf("container %s status = %+v, want pending with nil LastExitCode", name, cs[name])
				}
			}
		})
	}
}

func TestSelectPlacementNodeAndEviction(t *testing.T) {
	// Empty list -> no selection.
	if got, ok := work.SelectPlacementNode("web-0", nil); ok || got != "" {
		t.Fatalf("empty candidates = (%q, %v), want (\"\", false)", got, ok)
	}

	// Excludes pending, notready, evictable=true, cordoned=true, and invalid node names.
	ineligible := []work.NodeCandidate{
		{Name: "node-a", State: detector.StatePending, Evictable: false},
		{Name: "node-b", State: detector.StateNotReady, Evictable: false},
		{Name: "node-c", State: detector.StateNotReady, Evictable: true},
		{Name: "node-d", State: detector.StateReady, Evictable: true},
		{Name: "node-e", State: detector.StateReady, Evictable: false, Cordoned: true},
		{Name: "INVALID_NODE", State: detector.StateReady, Evictable: false},
	}
	if got, ok := work.SelectPlacementNode("web-0", ineligible); ok || got != "" {
		t.Fatalf("all ineligible = (%q, %v), want (\"\", false)", got, ok)
	}

	// Deterministic lexicographic minimum regardless of input slice order.
	cordonedHealth := &nodehealth.Record{
		Node:   "node-a2",
		Cordon: &nodehealth.Cordon{Reason: "maintenance", Since: 1000},
	}
	degradedDeviceHealth := &nodehealth.Record{
		Node: "node-b",
		Devices: map[string]nodehealth.Entry{
			"nvidia.com/gpu=0": {State: nodehealth.StateFailed, Reason: "ecc", Since: 1000},
		},
		Links: map[string]nodehealth.Entry{
			"nvlink/0": {State: nodehealth.StateDegraded, Reason: "flap", Since: 1000},
		},
	}
	base := []work.NodeCandidate{
		work.NodeCandidateFromRecords(liveness.Record{Node: "node-c", State: detector.StateReady, Evictable: false}, nil),
		work.NodeCandidateFromRecords(liveness.Record{Node: "node-a", State: detector.StateReady, Evictable: true}, nil),
		work.NodeCandidateFromRecords(liveness.Record{Node: "node-a2", State: detector.StateReady, Evictable: false}, cordonedHealth),
		work.NodeCandidateFromRecords(liveness.Record{Node: "node-b", State: detector.StateReady, Evictable: false}, degradedDeviceHealth),
		work.NodeCandidateFromRecords(liveness.Record{Node: "node-0", State: detector.StateNotReady, Evictable: false}, nil),
	}
	if !base[2].Cordoned || work.IsPlacementEligible(base[2]) {
		t.Fatalf("cordoned node-a2 should be ineligible: %+v", base[2])
	}
	if base[3].Cordoned || !work.IsPlacementEligible(base[3]) {
		t.Fatalf("device/link failed but uncordoned node-b must remain eligible: %+v", base[3])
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

	// Eviction predicate respects rate-limited evictable flag and missing registration; cordon never evicts.
	if work.ShouldEvictPlacement("", base) {
		t.Fatal("empty nodeName should not trigger eviction")
	}
	if work.ShouldEvictPlacement("node-b", base) {
		t.Fatal("ready non-evictable node-b should not be evicted")
	}
	if work.ShouldEvictPlacement("node-a2", base) {
		t.Fatal("cordoned but non-evictable node-a2 must not trigger eviction")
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
	// ContainerSpec, UnitTemplate, WorkloadSpec, WorkloadStatus, UnitSpec, UnitStatus, SecretSpec, ConfigMapSpec round-trips.
	tmpl := work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"app": {
				Order:      10,
				Image:      "alpine:3.20",
				Command:    []string{"/bin/sh"},
				Args:       []string{"-c", "sleep 60"},
				Env:        map[string]string{"FOO": "bar"},
				Mounts:     map[string]work.Mount{"cfg": {Source: "/srv/cfg", Destination: "/cfg", Type: "bind", Options: []string{"ro"}}},
				WorkingDir: "/work",
			},
			"metrics": {
				Order: 20,
				Image: "ghcr.io/example/metrics:1.0",
			},
		},
		RuntimeClass:   "runc",
		Restart:        "always",
		StopGraceMs:    int64Ptr(5000),
		BackoffBaseMs:  int64Ptr(200),
		BackoffMaxMs:   int64Ptr(10000),
		BackoffResetMs: int64Ptr(30000),
	}
	wlSpec := work.WorkloadSpec{
		Replicas: 3,
		Template: tmpl,
		Refs:     map[string]lkal.Ref{"cfg": {"configmap", "app"}},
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

	unitSpec := work.UnitSpecFromTemplate(
		lkal.Ref{work.QualifiedWorkload, "api"},
		wlSpec.Template,
		wlSpec.Refs,
		&work.Placement{Node: "node-1", Epoch: 2},
	)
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

	// Single ContainerSpec codec round-trip.
	cRec, err := work.EncodeContainerSpec(tmpl.Containers["app"])
	if err != nil {
		t.Fatalf("EncodeContainerSpec: %v", err)
	}
	cDec, err := work.DecodeContainerSpec(cRec)
	if err != nil {
		t.Fatalf("DecodeContainerSpec: %v", err)
	}
	cRec2, err := work.EncodeContainerSpec(cDec)
	if err != nil {
		t.Fatalf("re-encode ContainerSpec: %v", err)
	}
	if !lkal.Equal(cRec, cRec2) {
		t.Fatalf("ContainerSpec round-trip mismatch")
	}

	// OrderedContainers sorts strictly ascending by Order.
	ordered, err := work.OrderedContainers(tmpl.Containers)
	if err != nil || len(ordered) != 2 || ordered[0].Name != "app" || ordered[1].Name != "metrics" {
		t.Fatalf("OrderedContainers = (%+v, %v)", ordered, err)
	}

	// UnitStatus round-trip with Containers.
	uStatus := work.UnitStatus{
		ObservedGeneration: 2,
		Phase:              work.PhaseRunning,
		AssignedNode:       "node-1",
		RestartCount:       int64Ptr(1),
		LastExitCode:       int64Ptr(0),
		Containers: map[string]work.ContainerStatus{
			"app":     {State: work.ContainerStateRunning},
			"metrics": {State: work.ContainerStateExited, LastExitCode: int64Ptr(0)},
		},
	}
	usRec, err := work.EncodeUnitStatus(uStatus)
	if err != nil {
		t.Fatalf("EncodeUnitStatus: %v", err)
	}
	usDec, err := work.DecodeUnitStatus(usRec)
	if err != nil {
		t.Fatalf("DecodeUnitStatus: %v", err)
	}
	usRec2, err := work.EncodeUnitStatus(usDec)
	if err != nil {
		t.Fatalf("re-encode UnitStatus: %v", err)
	}
	if !lkal.Equal(usRec, usRec2) {
		t.Fatalf("UnitStatus round-trip mismatch")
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

	// Error checks for codecs.
	if _, err := work.OrderedContainers(nil); err == nil {
		t.Fatal("expected error for 0 containers")
	}
	if _, err := work.OrderedContainers(map[string]work.ContainerSpec{
		"a": {Order: 10, Image: "x"},
		"b": {Order: 10, Image: "y"},
	}); !errors.Is(err, orderedset.ErrDuplicateOrder) {
		t.Fatalf("duplicate order err = %v, want orderedset.ErrDuplicateOrder", err)
	}
	if _, err := work.DecodeContainers(lkal.Record{Fields: []lkal.Field{
		{Key: "a", Value: rawContainer(10, "x")},
		{Key: "b", Value: rawContainer(10, "y")},
	}}); !errors.Is(err, orderedset.ErrDuplicateOrder) {
		t.Fatalf("DecodeContainers duplicate order = %v, want orderedset.ErrDuplicateOrder", err)
	}
	if _, err := work.EncodeUnitSpec(work.UnitSpec{Containers: oneContainer("x"), RuntimeClass: "BAD"}); err == nil {
		t.Fatal("expected error for invalid runtimeClass")
	}
	if _, err := work.EncodePlacement(work.Placement{Node: "node-a", Epoch: 0}); err == nil {
		t.Fatal("expected error for epoch 0")
	}
	if _, err := work.EncodePlacement(work.Placement{Node: "Bad_Node", Epoch: 1}); err == nil {
		t.Fatal("expected error for invalid node label")
	}
	if _, err := work.EncodeUnitStatus(work.UnitStatus{Phase: work.Phase("bogus")}); err == nil {
		t.Fatal("expected error for bogus phase")
	}
	if _, err := work.EncodeUnitStatus(work.UnitStatus{
		Containers: map[string]work.ContainerStatus{"app": {State: work.ContainerState("bogus")}},
	}); err == nil {
		t.Fatal("expected error for bogus container status state")
	}
	if _, err := work.DecodeUnitSpec(lkal.Record{Fields: []lkal.Field{{Key: "unknown", Value: lkal.Int(1)}}}); err == nil {
		t.Fatal("expected error for unknown unit spec field")
	}
	if _, err := work.DecodeUnitSpec(lkal.Record{Fields: []lkal.Field{
		{Key: "template", Value: lkal.Record{Fields: []lkal.Field{{Key: "image", Value: lkal.String("busybox")}}}},
	}}); err == nil {
		t.Fatal("expected error for legacy spec/template on unit")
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
