package wire_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func TestWorkloadMetaNameBoundWireRoundTrip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		principal := identity.Principal{Type: "User", ID: "admin"}
		env := startTestEnv(t, envOpts{
			schemas: work.Schemas(),
			authFn: func(*http.Request) (identity.Principal, error) {
				return principal, nil
			},
		})

		wlTpl := work.UnitTemplate{
			Containers: map[string]work.ContainerSpec{
				"main": {Order: 10, Image: "ghcr.io/example/api:1.0"},
			},
		}
		wlSpec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 2,
			Template: wlTpl,
		})
		if err != nil {
			t.Fatalf("EncodeWorkloadSpec: %v", err)
		}
		makeWL := func(name string, spec lkal.Record) lkal.Record {
			return rec(
				fld("meta", rec(
					fld("group", lkal.String(work.GroupWork)),
					fld("kind", lkal.String(work.KindWorkload)),
					fld("name", lkal.String(name)),
				)),
				fld("spec", spec),
			)
		}

		// 59-byte workload names succeed over HTTP/2 on Create, Apply (absent), and Apply (CreateOnly).
		if _, err := env.client.Create(ctx, "acme", work.GroupWork, work.KindWorkload, makeWL("c"+strings.Repeat("a", 58), wlSpec)); err != nil {
			t.Fatalf("wire Create(59B): %v", err)
		}
		apply59Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "b" + strings.Repeat("a", 58)}
		if res, err := env.client.Apply(ctx, "acme", apply59Obj, makeWL(apply59Obj.Name, wlSpec), resource.ApplyOptions{}); err != nil || !res.Created {
			t.Fatalf("wire Apply(59B absent) = (%+v, %v), want Created=true", res, err)
		}
		createOnly59Obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "d" + strings.Repeat("a", 58)}
		if res, err := env.client.Apply(ctx, "acme", createOnly59Obj, makeWL(createOnly59Obj.Name, wlSpec), resource.ApplyOptions{CreateOnly: true}); err != nil || !res.Created {
			t.Fatalf("wire Apply(59B CreateOnly) = (%+v, %v), want Created=true", res, err)
		}

		// 60-byte workload names fail over HTTP/2 with 422 Unprocessable Content (envelope.ErrMalformed -> KindUnprocessable).
		name60 := strings.Repeat("w", 60)
		obj60 := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: name60}
		assertWireMetaRejected := func(op string, err error) {
			t.Helper()
			var we *wire.Error
			if !errors.As(err, &we) || !errors.Is(err, wire.ErrUnprocessable) ||
				we.Status != http.StatusUnprocessableEntity || we.Kind != wire.KindUnprocessable ||
				we.Path != "meta/name" || !strings.Contains(we.Message, "L504") {
				t.Fatalf("wire %s(60B) = %v, want 422 KindUnprocessable at meta/name with L504", op, err)
			}
		}
		_, err = env.client.Create(ctx, "acme", work.GroupWork, work.KindWorkload, makeWL(name60, wlSpec))
		assertWireMetaRejected("Create", err)
		_, err = env.client.Apply(ctx, "acme", obj60, makeWL(name60, wlSpec), resource.ApplyOptions{})
		assertWireMetaRejected("Apply(absent)", err)
		_, err = env.client.Apply(ctx, "acme", obj60, makeWL(name60, wlSpec), resource.ApplyOptions{CreateOnly: true})
		assertWireMetaRejected("Apply(CreateOnly)", err)

		// Kinds without field "meta" remain unaffected over HTTP/2.
		secSpec, err := work.EncodeSecretSpec(work.SecretSpec{Data: map[string]string{"k": "v"}})
		if err != nil {
			t.Fatalf("EncodeSecretSpec: %v", err)
		}
		sec60 := rec(
			fld("meta", rec(
				fld("kind", lkal.String(work.KindSecret)),
				fld("name", lkal.String(strings.Repeat("s", 60))),
			)),
			fld("spec", secSpec),
		)
		if _, err := env.client.Create(ctx, "acme", work.GroupCore, work.KindSecret, sec60); err != nil {
			t.Fatalf("wire Create(60B secret): %v", err)
		}

		// Seed a pre-existing 60-byte workload directly in the backing tenant store.
		legacyName := strings.Repeat("z", 60)
		legacyObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: legacyName}
		legacyCand := makeWL(legacyName, wlSpec)
		completedVal, err := work.WorkloadSchema().Schema().Complete(rec(fld("spec", wlSpec)))
		if err != nil {
			t.Fatalf("complete legacy spec: %v", err)
		}
		completedSpec, _ := getField(completedVal.(lkal.Record), "spec")
		legacyDoc, err := envelope.Create(makeWL(legacyName, completedSpec.(lkal.Record)), "11111111-2222-4333-8444-555555555555")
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
		view, err := env.reg.View(ctx, "acme")
		if err != nil {
			t.Fatalf("open acme view: %v", err)
		}
		objKey, err := (keyspace.Key{Family: keyspace.FamilyObject, Tenant: "acme", Object: legacyObj}).Rel()
		if err != nil {
			t.Fatalf("objKey: %v", err)
		}
		ownKey, err := (keyspace.Key{Family: keyspace.FamilyOwnership, Tenant: "acme", Object: legacyObj}).Rel()
		if err != nil {
			t.Fatalf("ownKey: %v", err)
		}
		ok, _, err := view.Txn(ctx, nil, []store.Op{
			{Type: store.OpPut, Key: objKey, Value: docBytes},
			{Type: store.OpPut, Key: ownKey, Value: ownBytes},
		})
		if err != nil || !ok {
			t.Fatalf("seed legacy 60B workload: ok=%v err=%v", ok, err)
		}

		// Apply(CreateOnly: true) against existing 60B workload returns 409 casConflict over HTTP/2.
		if _, err := env.client.Apply(ctx, "acme", legacyObj, legacyCand, resource.ApplyOptions{CreateOnly: true}); !wire.IsCasConflict(err) {
			t.Fatalf("wire Apply(CreateOnly existing 60B) = %v, want 409 KindCasConflict", err)
		}

		// Update, Patch, Apply (existing), UpdateStatus, PatchStatus, and Delete succeed over HTTP/2.
		wlSpec3, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 3,
			Template: wlTpl,
		})
		if err != nil {
			t.Fatalf("EncodeWorkloadSpec(3): %v", err)
		}
		if _, err := env.client.Update(ctx, "acme", legacyObj, makeWL(legacyName, wlSpec3)); err != nil {
			t.Fatalf("wire Update(existing 60B): %v", err)
		}
		if _, err := env.client.Patch(ctx, "acme", legacyObj, []patch.Op{
			{Kind: patch.OpSet, Path: "spec/replicas", Value: lkal.Int(4)},
		}); err != nil {
			t.Fatalf("wire Patch(existing 60B): %v", err)
		}
		wlSpec5, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
			Replicas: 5,
			Template: wlTpl,
		})
		if err != nil {
			t.Fatalf("EncodeWorkloadSpec(5): %v", err)
		}
		if res, err := env.client.Apply(ctx, "acme", legacyObj, makeWL(legacyName, wlSpec5), resource.ApplyOptions{}); err != nil || res.Created {
			t.Fatalf("wire Apply(existing 60B) = (%+v, %v), want Created=false", res, err)
		}
		stRec, err := work.EncodeWorkloadStatus(work.WorkloadStatus{
			ObservedGeneration: 4,
			DesiredUnits:       5,
			CurrentUnits:       5,
			ReadyUnits:         5,
		})
		if err != nil {
			t.Fatalf("EncodeWorkloadStatus: %v", err)
		}
		statusDoc := rec(
			fld("meta", rec(
				fld("group", lkal.String(work.GroupWork)),
				fld("kind", lkal.String(work.KindWorkload)),
				fld("name", lkal.String(legacyName)),
			)),
			fld("status", stRec),
		)
		if _, err := env.client.UpdateStatus(ctx, "acme", legacyObj, statusDoc); err != nil {
			t.Fatalf("wire UpdateStatus(existing 60B): %v", err)
		}
		if _, err := env.client.PatchStatus(ctx, "acme", legacyObj, []patch.Op{
			{Kind: patch.OpSet, Path: "status/readyUnits", Value: lkal.Int(4)},
		}); err != nil {
			t.Fatalf("wire PatchStatus(existing 60B): %v", err)
		}
		if err := env.client.Delete(ctx, "acme", legacyObj, 0); err != nil {
			t.Fatalf("wire Delete(existing 60B): %v", err)
		}
	})
}
