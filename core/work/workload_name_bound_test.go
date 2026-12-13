package work

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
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
)

func mustNestedField(t *testing.T, rec lkal.Record, path ...string) lkal.Value {
	t.Helper()
	cur := rec
	for i, seg := range path {
		var found lkal.Value
		ok := false
		for _, f := range cur.Fields {
			if f.Key == seg {
				found = f.Value
				ok = true
				break
			}
		}
		if !ok {
			t.Fatalf("missing field %q at path %s", seg, strings.Join(path[:i+1], "/"))
		}
		if i == len(path)-1 {
			return found
		}
		next, isRec := found.(lkal.Record)
		if !isRec {
			t.Fatalf("field %s is %T, want lkal.Record", strings.Join(path[:i+1], "/"), found)
		}
		cur = next
	}
	return nil
}

func singleContainerTemplate(image string) UnitTemplate {
	return UnitTemplate{
		Containers: map[string]ContainerSpec{
			"app": {Order: 10, Image: image},
		},
	}
}

func TestWorkloadMetaNameBoundMatchesDerivedUnitFormula(t *testing.T) {
	f, err := lkal.Parse("workload.schema.lkal", workloadSchemaBytes)
	if err != nil {
		t.Fatalf("parse workload.schema.lkal: %v", err)
	}
	data := f.Data()

	maxRepVal := mustNestedField(t, data, "root", "field", "spec", "field", "replicas", "max")
	maxReplicas, ok := maxRepVal.(lkal.Int)
	if !ok || maxReplicas < 1 {
		t.Fatalf("spec/replicas max = %#v, want positive int", maxRepVal)
	}

	metaRec, ok := mustNestedField(t, data, "root", "field", "meta").(lkal.Record)
	if !ok {
		t.Fatal("root/field/meta is not a record")
	}
	if openVal, ok := mustNestedField(t, metaRec, "open").(lkal.Bool); !ok || !bool(openVal) {
		t.Fatalf("root/field/meta/open = %#v, want true", openVal)
	}
	for _, fld := range metaRec.Fields {
		if fld.Key == "required" {
			if b, isBool := fld.Value.(lkal.Bool); isBool && bool(b) {
				t.Fatal("root/field/meta must remain optional so spec-only validation stays compatible")
			}
		}
	}

	maxNameVal := mustNestedField(t, data, "root", "field", "meta", "field", "name", "max-length")
	maxNameLen, ok := maxNameVal.(lkal.Int)
	if !ok {
		t.Fatalf("meta/name max-length = %#v, want int", maxNameVal)
	}

	wantMaxNameLen := maxNodeUnitIDLen - 1 - len(strconv.Itoa(int(maxReplicas)-1))
	if int(maxNameLen) != wantMaxNameLen {
		t.Fatalf("workload meta/name max-length = %d, want %d (maxNodeUnitIDLen=%d, maxReplicas=%d)",
			maxNameLen, wantMaxNameLen, maxNodeUnitIDLen, maxReplicas)
	}
	if wantMaxNameLen != 59 {
		t.Fatalf("derived max workload name length = %d, want 59", wantMaxNameLen)
	}

	name59 := strings.Repeat("a", wantMaxNameLen)
	us := UnitSpecFromTemplate(
		lkal.Ref{QualifiedWorkload, name59},
		singleContainerTemplate("ghcr.io/example/app:1.0"),
		nil,
		nil,
	)
	us.OwnerUID = "11111111-1111-4111-8111-111111111111"
	unitSpec, err := EncodeUnitSpec(us)
	if err != nil {
		t.Fatalf("EncodeUnitSpec: %v", err)
	}

	boundaryIdx := map[int]bool{
		0: true, 1: true, 9: true, 10: true, 99: true, 100: true, int(maxReplicas) - 1: true,
	}
	for i := range int(maxReplicas) {
		unitName := name59 + "-" + strconv.Itoa(i)
		if len(unitName) > maxNodeUnitIDLen {
			t.Fatalf("derived unit name %q length %d exceeds maxNodeUnitIDLen %d", unitName, len(unitName), maxNodeUnitIDLen)
		}
		if err := keyspace.ValidateName(unitName); err != nil {
			t.Fatalf("ValidateName(%q): %v", unitName, err)
		}
		if boundaryIdx[i] {
			if _, err := ToNodeUnit("acme", unitName, unitSpec); err != nil {
				t.Fatalf("ToNodeUnit(%q): %v", unitName, err)
			}
		}
	}

	name60 := strings.Repeat("a", wantMaxNameLen+1)
	for _, idx := range []int{100, int(maxReplicas) - 1} {
		unitName := name60 + "-" + strconv.Itoa(idx)
		if _, err := ToNodeUnit("acme", unitName, unitSpec); err == nil {
			t.Fatalf("ToNodeUnit(%q) succeeded for 60-byte workload at index %d, want error", unitName, idx)
		}
	}

	// Spec-only validation/completion (as used by core/k8smap) must keep working when meta is omitted.
	wlSpec, err := EncodeWorkloadSpec(WorkloadSpec{
		Replicas: 1,
		Template: singleContainerTemplate("ghcr.io/example/app:1.0"),
	})
	if err != nil {
		t.Fatalf("EncodeWorkloadSpec: %v", err)
	}
	specOnly := lkal.Record{Fields: []lkal.Field{{Key: "spec", Value: wlSpec}}}
	completedSpecOnly, err := WorkloadSchema().Schema().Complete(specOnly)
	if err != nil {
		t.Fatalf("WorkloadSchema().Schema().Complete(specOnly): %v", err)
	}
	if err := WorkloadSchema().Schema().ValidateValue(completedSpecOnly); err != nil {
		t.Fatalf("WorkloadSchema().Schema().ValidateValue(specOnly): %v", err)
	}

	full59 := lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "group", Value: lkal.String(GroupWork)},
			{Key: "kind", Value: lkal.String(KindWorkload)},
			{Key: "name", Value: lkal.String(name59)},
		}}},
		{Key: "spec", Value: wlSpec},
	}}
	if err := WorkloadSchema().Schema().ValidateValue(full59); err != nil {
		t.Fatalf("WorkloadSchema().Schema().ValidateValue(59B): %v", err)
	}
	full60 := lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "group", Value: lkal.String(GroupWork)},
			{Key: "kind", Value: lkal.String(KindWorkload)},
			{Key: "name", Value: lkal.String(name60)},
		}}},
		{Key: "spec", Value: wlSpec},
	}}
	if err := WorkloadSchema().Schema().ValidateValue(full60); err == nil {
		t.Fatal("WorkloadSchema().Schema().ValidateValue(60B) succeeded, want L504 error")
	}
}

type permitAllAuth struct{}

func (permitAllAuth) Authorize(refs.Request) bool { return true }

func TestWorkloadNameLengthEnforcedOnlyOnCreate(t *testing.T) {
	ctx := context.Background()
	root := memstore.New()
	reg := tenant.NewRegistry(root)
	if err := reg.Register(ctx, "acme"); err != nil {
		t.Fatalf("register tenant: %v", err)
	}
	view, err := reg.View(ctx, "acme")
	if err != nil {
		t.Fatalf("open tenant view: %v", err)
	}
	fixedNow := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	objs := resource.NewObjects(view, resource.Config{
		Now:        func() time.Time { return fixedNow },
		Rand:       sim.RandReader(sim.NewDetRand(7)),
		Tenant:     "acme",
		Schemas:    Schemas(),
		Authorizer: permitAllAuth{},
		ScopeResolver: func(p identity.Principal, _ keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
			actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
			if err != nil {
				return "", ownership.Scope{}, err
			}
			return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
		},
	})
	principal := identity.Principal{Type: "User", ID: "admin"}

	wlSpec, err := EncodeWorkloadSpec(WorkloadSpec{
		Replicas: 2,
		Template: singleContainerTemplate("ghcr.io/example/api:1.0"),
	})
	if err != nil {
		t.Fatalf("EncodeWorkloadSpec: %v", err)
	}
	makeWL := func(name string, spec lkal.Record) lkal.Record {
		return lkal.Record{Fields: []lkal.Field{
			{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
				{Key: "group", Value: lkal.String(GroupWork)},
				{Key: "kind", Value: lkal.String(KindWorkload)},
				{Key: "name", Value: lkal.String(name)},
			}}},
			{Key: "spec", Value: spec},
		}}
	}

	// 59-byte names succeed across Create, Apply (absent), and Apply (CreateOnly).
	nameCreate59 := "c" + strings.Repeat("a", 58)
	if _, err := objs.Create(ctx, principal, makeWL(nameCreate59, wlSpec)); err != nil {
		t.Fatalf("Create(59B): %v", err)
	}
	nameApply59 := "b" + strings.Repeat("a", 58)
	if res, err := objs.Apply(ctx, principal, makeWL(nameApply59, wlSpec), resource.ApplyOptions{}); err != nil || !res.Created {
		t.Fatalf("Apply(59B absent) = (%+v, %v), want Created=true", res, err)
	}
	nameCreateOnly59 := "d" + strings.Repeat("a", 58)
	if res, err := objs.Apply(ctx, principal, makeWL(nameCreateOnly59, wlSpec), resource.ApplyOptions{CreateOnly: true}); err != nil || !res.Created {
		t.Fatalf("Apply(59B CreateOnly) = (%+v, %v), want Created=true", res, err)
	}

	// 60-byte names fail on Create, Apply (absent), and Apply (CreateOnly) with L504 on meta/name.
	name60 := strings.Repeat("w", 60)
	assertNameTooLong := func(op string, err error) {
		t.Helper()
		var ee *envelope.Error
		if !errors.As(err, &ee) || ee.Kind != envelope.ErrMalformed || ee.Path != "meta/name" || !strings.Contains(ee.Detail, "L504") {
			t.Fatalf("%s(60B) = %v, want envelope.ErrMalformed at meta/name containing L504", op, err)
		}
	}
	_, err = objs.Create(ctx, principal, makeWL(name60, wlSpec))
	assertNameTooLong("Create", err)
	_, err = objs.Apply(ctx, principal, makeWL(name60, wlSpec), resource.ApplyOptions{})
	assertNameTooLong("Apply(absent)", err)
	_, err = objs.Apply(ctx, principal, makeWL(name60, wlSpec), resource.ApplyOptions{CreateOnly: true})
	assertNameTooLong("Apply(CreateOnly)", err)

	// Other work kinds without field "meta" remain unaffected at 60 bytes.
	secSpec, err := EncodeSecretSpec(SecretSpec{Data: map[string]string{"k": "v"}})
	if err != nil {
		t.Fatalf("EncodeSecretSpec: %v", err)
	}
	sec60 := lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "kind", Value: lkal.String(KindSecret)},
			{Key: "name", Value: lkal.String(strings.Repeat("s", 60))},
		}}},
		{Key: "spec", Value: secSpec},
	}}
	if _, err := objs.Create(ctx, principal, sec60); err != nil {
		t.Fatalf("Create(60B secret): %v", err)
	}

	// Seed a pre-existing 60-byte workload directly in the backing store to verify existing-object operations stay allowed.
	legacyName := strings.Repeat("z", 60)
	legacyObj := keyspace.Object{Group: GroupWork, Kind: KindWorkload, Name: legacyName}
	legacyCand := makeWL(legacyName, wlSpec)
	completedVal, err := WorkloadSchema().Schema().Complete(lkal.Record{Fields: []lkal.Field{{Key: "spec", Value: wlSpec}}})
	if err != nil {
		t.Fatalf("complete legacy spec: %v", err)
	}
	completedSpec := mustNestedField(t, completedVal.(lkal.Record), "spec").(lkal.Record)
	legacyDoc, err := envelope.Create(makeWL(legacyName, completedSpec), "11111111-2222-4333-8444-555555555555")
	if err != nil {
		t.Fatalf("envelope.Create(legacy): %v", err)
	}
	actorStr, err := identity.DefaultActorID(principal, identity.TrustDomain{})
	if err != nil {
		t.Fatalf("DefaultActorID(legacy): %v", err)
	}
	actor := ownership.ActorID(actorStr)
	rawOwn, err := ownership.Create(actor, ownership.RootScope(ownership.PermRegular), legacyCand)
	if err != nil {
		t.Fatalf("ownership.Create(legacy): %v", err)
	}
	ownState := ownership.MarkCompletedDefaults(rawOwn, legacyCand, legacyDoc)
	docBytes, err := resource.Encode(legacyDoc)
	if err != nil {
		t.Fatalf("encode legacy doc: %v", err)
	}
	ownBytes, err := ownership.Encode(ownState, legacyDoc)
	if err != nil {
		t.Fatalf("encode legacy own: %v", err)
	}
	objKey, err := (keyspace.Key{Family: keyspace.FamilyObject, Tenant: "acme", Object: legacyObj}).Rel()
	if err != nil {
		t.Fatalf("object key: %v", err)
	}
	ownKey, err := (keyspace.Key{Family: keyspace.FamilyOwnership, Tenant: "acme", Object: legacyObj}).Rel()
	if err != nil {
		t.Fatalf("ownership key: %v", err)
	}
	ok, _, err := view.Txn(ctx, nil, []store.Op{
		{Type: store.OpPut, Key: objKey, Value: docBytes},
		{Type: store.OpPut, Key: ownKey, Value: ownBytes},
	})
	if err != nil || !ok {
		t.Fatalf("seed legacy 60B workload: ok=%v err=%v", ok, err)
	}

	// Apply(CreateOnly: true) against an existing 60-byte workload returns casConflict, not ErrMalformed.
	if _, err := objs.Apply(ctx, principal, legacyCand, resource.ApplyOptions{CreateOnly: true}); !resource.IsTransientCASConflict(err) {
		t.Fatalf("Apply(CreateOnly existing 60B) = %v, want transient CAS conflict", err)
	}

	// Update, Patch, Apply (existing), UpdateStatus, PatchStatus, and Delete all succeed on pre-existing 60B workload.
	wlSpec3, err := EncodeWorkloadSpec(WorkloadSpec{
		Replicas: 3,
		Template: singleContainerTemplate("ghcr.io/example/api:1.0"),
	})
	if err != nil {
		t.Fatalf("EncodeWorkloadSpec(3): %v", err)
	}
	if _, err := objs.Update(ctx, principal, makeWL(legacyName, wlSpec3)); err != nil {
		t.Fatalf("Update(existing 60B): %v", err)
	}
	if _, err := objs.Patch(ctx, principal, legacyObj, []patch.Op{
		{Kind: patch.OpSet, Path: "spec/replicas", Value: lkal.Int(4)},
	}); err != nil {
		t.Fatalf("Patch(existing 60B): %v", err)
	}
	wlSpec5, err := EncodeWorkloadSpec(WorkloadSpec{
		Replicas: 5,
		Template: singleContainerTemplate("ghcr.io/example/api:1.0"),
	})
	if err != nil {
		t.Fatalf("EncodeWorkloadSpec(5): %v", err)
	}
	if res, err := objs.Apply(ctx, principal, makeWL(legacyName, wlSpec5), resource.ApplyOptions{}); err != nil || res.Created {
		t.Fatalf("Apply(existing 60B) = (%+v, %v), want Created=false", res, err)
	}
	findLeaf := func(exp ownership.Explanation, path string) ownership.LeafExplanation {
		t.Helper()
		for _, lf := range exp.Leaves {
			if lf.Path.String() == path {
				return lf
			}
		}
		t.Fatalf("leaf %s missing from explain %+v", path, exp.Leaves)
		return ownership.LeafExplanation{}
	}
	exp, err := objs.Explain(ctx, legacyObj, 0)
	if err != nil {
		t.Fatalf("Explain(existing 60B): %v", err)
	}
	replicasLeaf := findLeaf(exp, "spec/replicas")
	relRes, err := objs.Release(ctx, principal, legacyObj, resource.ResolveOptions{
		Path:             "spec/replicas",
		Expect:           replicasLeaf.Expect,
		ExpectedOwnerRev: store.Rev(exp.OwnerRevision),
	})
	if err != nil {
		t.Fatalf("Release(existing 60B): %v", err)
	}
	unownedLeaf := findLeaf(relRes.Explanation, "spec/replicas")
	if _, err := objs.Adopt(ctx, principal, legacyObj, resource.ResolveOptions{
		Path:             "spec/replicas",
		Expect:           unownedLeaf.Expect,
		ExpectedOwnerRev: store.Rev(relRes.Explanation.OwnerRevision),
	}); err != nil {
		t.Fatalf("Adopt(existing 60B): %v", err)
	}
	stRec, err := EncodeWorkloadStatus(WorkloadStatus{
		ObservedGeneration: 4,
		DesiredUnits:       5,
		CurrentUnits:       5,
		ReadyUnits:         5,
	})
	if err != nil {
		t.Fatalf("EncodeWorkloadStatus: %v", err)
	}
	statusCand := lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "group", Value: lkal.String(GroupWork)},
			{Key: "kind", Value: lkal.String(KindWorkload)},
			{Key: "name", Value: lkal.String(legacyName)},
		}}},
		{Key: "status", Value: stRec},
	}}
	if _, err := objs.UpdateStatus(ctx, statusCand); err != nil {
		t.Fatalf("UpdateStatus(existing 60B): %v", err)
	}
	if _, err := objs.PatchStatus(ctx, legacyObj, []patch.Op{
		{Kind: patch.OpSet, Path: "status/readyUnits", Value: lkal.Int(4)},
	}); err != nil {
		t.Fatalf("PatchStatus(existing 60B): %v", err)
	}
	if err := objs.Delete(ctx, legacyObj, 0); err != nil {
		t.Fatalf("Delete(existing 60B): %v", err)
	}
}

func TestEmbeddedSchemasCanonicalFormatAndMetadata(t *testing.T) {
	cases := []struct {
		name    string
		src     []byte
		wantID  string
		wantVer string
	}{
		{"unit.schema.lkal", unitSchemaBytes, "nayutar:work.nayutar/unit/0.3", "0.3.0"},
		{"workload.schema.lkal", workloadSchemaBytes, "nayutar:work.nayutar/workload/0.3", "0.3.0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := lkal.Parse(tc.name, tc.src)
			if err != nil {
				t.Fatalf("lkal.Parse(%s): %v", tc.name, err)
			}
			formatted := f.Format()
			if string(formatted) != string(tc.src) {
				t.Fatalf("%s is not canonically formatted by lkal.File.Format():\n--- got ---\n%s\n--- want ---\n%s", tc.name, string(tc.src), string(formatted))
			}
			idVal, ok := mustNestedField(t, f.Data(), "id").(lkal.String)
			if !ok || string(idVal) != tc.wantID {
				t.Fatalf("%s id = %#v, want %q", tc.name, idVal, tc.wantID)
			}
			verVal, ok := mustNestedField(t, f.Data(), "version").(lkal.String)
			if !ok || string(verVal) != tc.wantVer {
				t.Fatalf("%s version = %#v, want %q", tc.name, verVal, tc.wantVer)
			}
			if strings.Contains(string(tc.src), "container-template") {
				t.Fatalf("%s still references retired container-template", tc.name)
			}
		})
	}

	// Verify unit.schema.lkal does not declare spec/template and stays aligned with workload def/unit-template.
	unitFile, err := lkal.Parse("unit.schema.lkal", unitSchemaBytes)
	if err != nil {
		t.Fatalf("parse unit.schema.lkal: %v", err)
	}
	wlFile, err := lkal.Parse("workload.schema.lkal", workloadSchemaBytes)
	if err != nil {
		t.Fatalf("parse workload.schema.lkal: %v", err)
	}
	unitSpecFields := mustNestedField(t, unitFile.Data(), "root", "field", "spec", "field").(lkal.Record)
	for _, fld := range unitSpecFields.Fields {
		if fld.Key == "template" {
			t.Fatal("unit.schema.lkal must not declare retired spec/template")
		}
	}
	for _, sharedDef := range []string{
		"mount",
		"container-spec",
		"container-name-list",
		"bytes-quantity",
		"bandwidth-quantity",
		"attr-constraint",
		"device-slice",
		"device-time-sliced",
		"device-fractional",
		"device-request",
		"device-topology-constraint",
	} {
		uDef := mustNestedField(t, unitFile.Data(), "def", sharedDef)
		wDef := mustNestedField(t, wlFile.Data(), "def", sharedDef)
		if !lkal.Equal(uDef, wDef) {
			t.Fatalf("def %q diverged between unit.schema.lkal and workload.schema.lkal", sharedDef)
		}
	}
	for _, sharedField := range []string{
		"containers",
		"runtimeClass",
		"restart",
		"stopGraceMs",
		"backoffBaseMs",
		"backoffMaxMs",
		"backoffResetMs",
		"devices",
		"deviceTopology",
	} {
		uField := mustNestedField(t, unitFile.Data(), "root", "field", "spec", "field", sharedField)
		wField := mustNestedField(t, wlFile.Data(), "def", "unit-template", "field", sharedField)
		if !lkal.Equal(uField, wField) {
			t.Fatalf("field %q diverged between unit spec and workload def/unit-template", sharedField)
		}
	}
}
