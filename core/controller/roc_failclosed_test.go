package controller

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/nodehealth"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/work"
)

type failClosedAllowAllRefs struct{}

var ClassifyErrorClassForTest = classifyErrorClass

func (failClosedAllowAllRefs) Authorize(refs.Request) bool { return true }

type countingWriteBackend struct {
	Backend
	applyCalls        atomic.Int32
	pruneCalls        atomic.Int32
	applyExactCalls   atomic.Int32
	deleteCalls       atomic.Int32
	updateStatusCalls atomic.Int32
	patchStatusCalls  atomic.Int32
}

func (b *countingWriteBackend) totalWrites() int32 {
	return b.applyCalls.Load() +
		b.pruneCalls.Load() +
		b.applyExactCalls.Load() +
		b.deleteCalls.Load() +
		b.updateStatusCalls.Load() +
		b.patchStatusCalls.Load()
}

func (b *countingWriteBackend) Apply(ctx context.Context, tenantName string, principal identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.applyCalls.Add(1)
	return b.Backend.Apply(ctx, tenantName, principal, decl, opts)
}

func (b *countingWriteBackend) Prune(ctx context.Context, tenantName string, principal identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.pruneCalls.Add(1)
	return b.Backend.Prune(ctx, tenantName, principal, decl, opts)
}

func (b *countingWriteBackend) ApplyExact(ctx context.Context, tenantName string, principal identity.Principal, decl lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	b.applyExactCalls.Add(1)
	return b.Backend.ApplyExact(ctx, tenantName, principal, decl, opts)
}

func (b *countingWriteBackend) Delete(ctx context.Context, tenantName string, obj keyspace.Object, rev int64) error {
	b.deleteCalls.Add(1)
	return b.Backend.Delete(ctx, tenantName, obj, rev)
}

func (b *countingWriteBackend) UpdateStatus(ctx context.Context, tenantName string, cand lkal.Record) (lkal.Record, error) {
	b.updateStatusCalls.Add(1)
	return b.Backend.UpdateStatus(ctx, tenantName, cand)
}

func (b *countingWriteBackend) PatchStatus(ctx context.Context, tenantName string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
	b.patchStatusCalls.Add(1)
	return b.Backend.PatchStatus(ctx, tenantName, obj, ops)
}

func stripMetaRevision(doc lkal.Record) lkal.Record {
	out := lkal.Record{Fields: make([]lkal.Field, 0, len(doc.Fields))}
	for _, f := range doc.Fields {
		if f.Key != "meta" {
			out.Fields = append(out.Fields, f)
			continue
		}
		meta, ok := f.Value.(lkal.Record)
		if !ok {
			out.Fields = append(out.Fields, f)
			continue
		}
		kept := make([]lkal.Field, 0, len(meta.Fields))
		for _, mf := range meta.Fields {
			if mf.Key == "revision" {
				continue
			}
			kept = append(kept, mf)
		}
		out.Fields = append(out.Fields, lkal.Field{Key: "meta", Value: lkal.Record{Fields: kept}})
	}
	return out
}

func setMetaRevision(doc lkal.Record, rev int64) lkal.Record {
	stripped := stripMetaRevision(doc)
	for i, f := range stripped.Fields {
		if f.Key == "meta" {
			if meta, ok := f.Value.(lkal.Record); ok {
				meta.Fields = append(meta.Fields, lkal.Field{Key: "revision", Value: lkal.Int(rev)})
				stripped.Fields[i].Value = meta
			}
		}
	}
	return stripped
}

func TestRoCFailClosedOnMissingRevision(t *testing.T) {
	ctx := context.Background()
	raw := memstore.New()
	clk := sim.NewFakeClock(sim.DefaultEpoch)
	rnd := sim.NewDetRand(42)

	tReg := tenant.NewRegistry(raw)
	if err := tReg.Register(ctx, "acme"); err != nil {
		t.Fatalf("register tenant: %v", err)
	}
	view, err := tReg.View(ctx, "acme")
	if err != nil {
		t.Fatalf("open view: %v", err)
	}

	pAdmin := identity.Principal{Type: "User", ID: "admin"}
	pWorkload := identity.Principal{Type: "ServiceAccount", ID: "workload"}
	pPlacement := identity.Principal{Type: "ServiceAccount", ID: "unit-placement"}
	objs := resource.NewObjects(view, resource.Config{
		Now:        clk.Now,
		Rand:       sim.RandReader(rnd),
		Tenant:     "acme",
		Schemas:    work.Schemas(),
		Authorizer: failClosedAllowAllRefs{},
		ScopeResolver: func(p identity.Principal, obj keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
			actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
			if err != nil {
				return "", ownership.Scope{}, err
			}
			switch p {
			case pAdmin:
				return ownership.ActorID(actor), ownership.RootScope(ownership.PermAll), nil
			case pWorkload:
				if obj.Group == work.GroupWork && obj.Kind == work.KindUnit {
					return ownership.ActorID(actor), work.WorkloadUnitScope(), nil
				}
				return ownership.ActorID(actor), ownership.RootScope(ownership.PermRegular), nil
			case pPlacement:
				return ownership.ActorID(actor), work.PlacementUnitScope(), nil
			default:
				return "", ownership.Scope{}, errors.New("unknown principal")
			}
		},
	})
	baseBackend := NewObjectsBackend(map[string]TenantObjects{
		"acme": {Objects: objs, Store: view},
	}, liveness.NewRegistryWithClock(raw, clk), nodehealth.NewRegistryWithClock(raw, clk))

	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "web"}
	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}

	wlSpec, err := work.EncodeWorkloadSpec(work.WorkloadSpec{
		Replicas: 1,
		Template: work.UnitTemplate{
			Containers: map[string]work.ContainerSpec{
				"main": {Order: 1, Image: "app:v1"},
			},
		},
	})
	if err != nil {
		t.Fatalf("encode workload spec: %v", err)
	}
	wlDoc, err := objs.Create(ctx, pAdmin, BuildSpecEnvelope(wlObj, 0, wlSpec))
	if err != nil {
		t.Fatalf("create workload: %v", err)
	}
	uSpec, err := work.EncodeUnitSpec(work.UnitSpec{
		Owner:    lkal.Ref{work.QualifiedWorkload, "web"},
		OwnerUID: EnvelopeUID(wlDoc),
		Containers: map[string]work.ContainerSpec{
			"main": {Order: 1, Image: "app:v1"},
		},
	})
	if err != nil {
		t.Fatalf("encode unit spec: %v", err)
	}
	uDoc, err := objs.Create(ctx, pAdmin, BuildSpecEnvelope(uObj, 0, uSpec))
	if err != nil {
		t.Fatalf("create unit: %v", err)
	}

	assertFailClosed := func(t *testing.T, name string, err error, spy *countingWriteBackend) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: expected fail-closed error, got nil (writes=%d)", name, spy.totalWrites())
		}
		if !errors.Is(err, resource.ErrCorrupt) {
			t.Fatalf("%s: err = %v, want resource.ErrCorrupt", name, err)
		}
		if spy.totalWrites() != 0 {
			t.Fatalf("%s: backend writes = %d, want 0 (err=%v)", name, spy.totalWrites(), err)
		}
		if ClassifyWriteError(err) != DispositionFailClosed {
			t.Fatalf("%s: ClassifyWriteError = %v, want DispositionFailClosed", name, ClassifyWriteError(err))
		}
		if ShouldRequeueError(err) {
			t.Fatalf("%s: ShouldRequeueError = true, want false (err=%v)", name, err)
		}
		if IsReadFailure(err) {
			t.Fatalf("%s: IsReadFailure = true, want false (err=%v)", name, err)
		}
	}

	newClients := func(t *testing.T) (*countingWriteBackend, *ScopedClient, *ScopedClient) {
		t.Helper()
		spy := &countingWriteBackend{Backend: baseBackend}
		wlClient, err := NewScopedClient(ClientConfig{
			Scope:     WorkloadControllerScope("acme"),
			Principal: pWorkload,
			Backend:   spy,
			Rand:      rnd,
		})
		if err != nil {
			t.Fatalf("NewScopedClient(wl): %v", err)
		}
		plClient, err := NewScopedClient(ClientConfig{
			Scope:     UnitPlacementControllerScope("acme"),
			Principal: pPlacement,
			Backend:   spy,
			Rand:      rnd,
		})
		if err != nil {
			t.Fatalf("NewScopedClient(pl): %v", err)
		}
		return spy, wlClient, plClient
	}

	badRevs := []struct {
		name  string
		strip func(lkal.Record) lkal.Record
	}{
		{"missing_revision", stripMetaRevision},
		{"negative_revision", func(d lkal.Record) lkal.Record { return setMetaRevision(d, -1) }},
	}

	for _, br := range badRevs {
		badUnit := br.strip(uDoc)
		badWl := br.strip(wlDoc)

		t.Run(br.name+"/CheckThenDelete", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				spy, wlClient, _ := newClients(t)
				deleted, err := wlClient.CheckThenDelete(ctx, "acme", uObj, &badUnit, func(lkal.Record) (bool, error) {
					return true, nil
				})
				if deleted {
					t.Fatal("CheckThenDelete returned deleted=true")
				}
				assertFailClosed(t, "CheckThenDelete", err, spy)
			})
		})

		t.Run(br.name+"/CheckThenApply", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				spy, wlClient, _ := newClients(t)
				out, err := wlClient.CheckThenApply(ctx, "acme", uObj, &badUnit, func(*lkal.Record) (lkal.Record, bool, error) {
					return uSpec, true, nil
				})
				if out.Applied {
					t.Fatal("CheckThenApply returned Applied=true")
				}
				assertFailClosed(t, "CheckThenApply", err, spy)
			})
		})

		t.Run(br.name+"/CheckThenPrune", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				spy, _, plClient := newClients(t)
				out, err := plClient.CheckThenPrune(ctx, "acme", uObj, &badUnit, func(lkal.Record) (lkal.Record, bool, error) {
					return lkal.Record{}, true, nil
				})
				if out.Applied {
					t.Fatal("CheckThenPrune returned Applied=true")
				}
				assertFailClosed(t, "CheckThenPrune", err, spy)
			})
		})

		t.Run(br.name+"/CheckThenApplyExact", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				spy, wlClient, _ := newClients(t)
				out, err := wlClient.CheckThenApplyExact(ctx, "acme", uObj, &badUnit, func(lkal.Record) (lkal.Record, bool, error) {
					return uSpec, true, nil
				})
				if out.Applied {
					t.Fatal("CheckThenApplyExact returned Applied=true")
				}
				assertFailClosed(t, "CheckThenApplyExact", err, spy)
			})
		})

		t.Run(br.name+"/CheckThenUpdateStatus", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				spy, wlClient, _ := newClients(t)
				statusRec := lkal.Record{Fields: []lkal.Field{
					{Key: "observedGeneration", Value: lkal.Int(1)},
				}}
				out, err := wlClient.CheckThenUpdateStatus(ctx, "acme", wlObj, &badWl, func(lkal.Record) (lkal.Record, bool, error) {
					return statusRec, true, nil
				})
				if out.Updated {
					t.Fatal("CheckThenUpdateStatus returned Updated=true")
				}
				assertFailClosed(t, "CheckThenUpdateStatus", err, spy)
			})
		})

		t.Run(br.name+"/CheckThenPatchStatus", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				spy, _, plClient := newClients(t)
				ops := []patch.Op{{
					Kind: patch.OpSet,
					Path: "status/condition/Scheduled",
					Value: lkal.Record{Fields: []lkal.Field{
						{Key: "state", Value: lkal.Enum("true")},
						{Key: "reason", Value: lkal.String("Scheduled")},
					}},
				}}
				out, err := plClient.CheckThenPatchStatus(ctx, "acme", uObj, &badUnit, func(lkal.Record) ([]patch.Op, bool, error) {
					return ops, true, nil
				})
				if out.Updated {
					t.Fatal("CheckThenPatchStatus returned Updated=true")
				}
				assertFailClosed(t, "CheckThenPatchStatus", err, spy)
			})
		})
	}
}

func TestCheckUnitTemplateCompletedDeterministic(t *testing.T) {
	stopGrace := int64(30000)
	backoffBase := int64(1000)
	backoffMax := int64(60000)
	backoffReset := int64(300000)

	tpl := work.UnitTemplate{
		RuntimeClass:   "runc",
		Restart:        "always",
		StopGraceMs:    &stopGrace,
		BackoffBaseMs:  &backoffBase,
		BackoffMaxMs:   &backoffMax,
		BackoffResetMs: &backoffReset,
		Containers: map[string]work.ContainerSpec{
			"beta": {
				Order: 2,
				Image: "app:v1",
				Mounts: map[string]work.Mount{
					"z-mnt": {Source: "/tmp/z", Destination: "/z"},
					"a-mnt": {Source: "/tmp/a", Destination: "/a"},
				},
			},
			"alpha": {
				Order: 1,
				Image: "app:v1",
				Mounts: map[string]work.Mount{
					"z-mnt": {Source: "/tmp/z", Destination: "/z"},
					"a-mnt": {Source: "/tmp/a", Destination: "/a"},
				},
				Ports: map[string]work.ContainerPort{
					"http": {ContainerPort: 80},
				},
			},
		},
	}

	firstErr := CheckUnitTemplateCompleted(tpl)
	if !errors.Is(firstErr, ErrUncompletedDocument) {
		t.Fatalf("CheckUnitTemplateCompleted = %v, want ErrUncompletedDocument", firstErr)
	}
	want := firstErr.Error()
	for i := 1; i < 100; i++ {
		err := CheckUnitTemplateCompleted(tpl)
		if !errors.Is(err, ErrUncompletedDocument) {
			t.Fatalf("call %d: err = %v, want ErrUncompletedDocument", i, err)
		}
		if err.Error() != want {
			t.Fatalf("call %d: nondeterministic error text: got %q, want %q", i, err.Error(), want)
		}
	}
}
