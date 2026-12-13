package wire_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

type allowAllWireRefs struct{}

func (allowAllWireRefs) Authorize(refs.Request) bool { return true }

type specValWireEnv struct {
	root   *memstore.Store
	reg    *tenant.Registry
	client *wire.Client
	proto  *atomic.Int32
}

func startSpecValidatorWireEnv(
	t *testing.T,
	authFn func(*http.Request) (identity.Principal, error),
	scopeResolver resource.ScopeResolver,
) *specValWireEnv {
	t.Helper()
	root := memstore.New()
	reg := tenant.NewRegistry(root)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := reg.Register(ctx, "acme"); err != nil {
		t.Fatalf("register acme: %v", err)
	}
	caches, err := watchcache.NewManager(root, watchcache.Config{
		ProgressInterval: 10 * time.Millisecond,
		BookmarkInterval: 100 * time.Millisecond,
		ReadWait:         2 * time.Second,
	})
	if err != nil {
		t.Fatalf("new watchcache manager: %v", err)
	}
	t.Cleanup(caches.Close)

	clk := &fixedClock{t: time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)}
	h, err := wire.New(wire.Config{
		Registry:      reg,
		Caches:        caches,
		Schemas:       work.Schemas(),
		Authorizer:    allowAllWireRefs{},
		ScopeResolver: scopeResolver,
		Authenticate:  authFn,
		Now:           clk.Now,
		Rand:          sim.RandReader(sim.NewDetRand(7)),
	})
	if err != nil {
		t.Fatalf("wire.New: %v", err)
	}

	var proto atomic.Int32
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proto.Store(int32(r.ProtoMajor))
		h.ServeHTTP(w, r)
	})
	mn := sim.NewMemNet()
	ln, err := mn.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = mn.Close()
		t.Fatalf("memnet listen: %v", err)
	}
	srv := &http.Server{Handler: wrapped}
	wire.ConfigureServer(srv, true)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ln)
	}()
	client := wire.NewH2CClientWithNet("http://"+ln.Addr().String(), mn)
	t.Cleanup(func() {
		client.CloseIdleConnections()
		_ = srv.Close()
		_ = mn.Close()
		<-done
	})
	return &specValWireEnv{
		root:   root,
		reg:    reg,
		client: client,
		proto:  &proto,
	}
}

func parseWireLKAL(t *testing.T, src string) lkal.Record {
	t.Helper()
	f, err := lkal.Parse("wire.lkal", []byte(src))
	if err != nil {
		t.Fatalf("lkal.Parse: %v", err)
	}
	return f.Data()
}

func withWireUIDAndRev(t *testing.T, doc lkal.Record, existing lkal.Record) lkal.Record {
	t.Helper()
	var uid, rev lkal.Value
	for _, f := range existing.Fields {
		if f.Key == "meta" {
			for _, mf := range f.Value.(lkal.Record).Fields {
				if mf.Key == "uid" {
					uid = mf.Value
				}
				if mf.Key == "revision" {
					rev = mf.Value
				}
			}
		}
	}
	out := make([]lkal.Field, len(doc.Fields))
	copy(out, doc.Fields)
	for i, f := range out {
		if f.Key == "meta" {
			m := f.Value.(lkal.Record)
			mf := make([]lkal.Field, len(m.Fields), len(m.Fields)+2)
			copy(mf, m.Fields)
			mf = append(mf,
				lkal.Field{Key: "uid", Value: uid},
				lkal.Field{Key: "revision", Value: rev},
			)
			out[i].Value = lkal.Record{Fields: mf}
		}
	}
	return lkal.Record{Fields: out}
}

func wireEnvelopeUID(t *testing.T, doc lkal.Record) string {
	t.Helper()
	for _, f := range doc.Fields {
		if f.Key != "meta" {
			continue
		}
		meta, ok := f.Value.(lkal.Record)
		if !ok {
			break
		}
		for _, mf := range meta.Fields {
			if mf.Key == "uid" {
				uid, ok := mf.Value.(lkal.String)
				if !ok || string(uid) == "" {
					t.Fatalf("meta/uid is not a non-empty string: %T (%v)", mf.Value, mf.Value)
				}
				return string(uid)
			}
		}
	}
	t.Fatal("missing meta/uid in envelope")
	return ""
}

func assertWireMalformed422(t *testing.T, err error, wantPath string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected wire 422 error at %q, got nil", wantPath)
	}
	var we *wire.Error
	if !errors.As(err, &we) {
		t.Fatalf("expected *wire.Error, got %T: %v", err, err)
	}
	if we.Status != http.StatusUnprocessableEntity || we.Kind != wire.KindUnprocessable {
		t.Fatalf("wire error = (status=%d, kind=%q), want (422, %q); full=%v", we.Status, we.Kind, wire.KindUnprocessable, we)
	}
	if we.Path != wantPath {
		t.Fatalf("wire error path = %q, want %q (msg=%q)", we.Path, wantPath, we.Message)
	}
	if strings.TrimSpace(we.Message) == "" {
		t.Fatalf("expected non-empty wire error message")
	}
}

func TestWireSpecValidatorRejectsUnitRulesOverHTTP2(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		principal := identity.Principal{Type: "User", ID: "alice"}
		env := startSpecValidatorWireEnv(t, func(*http.Request) (identity.Principal, error) {
			return principal, nil
		}, nil)

		validUnit := func(name string) lkal.Record {
			return parseWireLKAL(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "`+name+`"
}
spec {
  containers {
    a {
      order = 10
      image = "busybox:1"
    }
    b {
      order = 20
      image = "busybox:1"
    }
    c {
      order = 30
      image = "busybox:1"
    }
  }
}
`)
		}

		badTimeSliced := func(name string) lkal.Record {
			return parseWireLKAL(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "`+name+`"
}
spec {
  containers {
    a {
      order = 10
      image = "busybox:1"
    }
    b {
      order = 20
      image = "busybox:1"
    }
    c {
      order = 30
      image = "busybox:1"
    }
  }
  devices {
    gpu {
      class = "gpu-h100"
      timeSliced {
        maxClients = 2
        containers = ["a", "b", "c"]
      }
    }
  }
}
`)
		}

		badForNode := func(name string) lkal.Record {
			return parseWireLKAL(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "`+name+`"
}
spec {
  containers {
    a {
      order = 10
      image = "busybox:1"
    }
  }
  devices {
    gpu {
      class = "gpu-h100"
      container = "a"
    }
  }
  placement {
    node = "node-1"
    epoch = 1
    devices {
      gpu {
        forNode = "node-2"
        forRequest {
          class = "gpu-h100"
          container = "a"
        }
        ids = ["gpu-0"]
      }
    }
  }
}
`)
		}

		// Create rejects both rules.
		_, err := env.client.Create(ctx, "acme", work.GroupWork, work.KindUnit, badTimeSliced("u-ts"))
		assertWireMalformed422(t, err, "spec/devices/gpu/timeSliced/containers")
		if got := env.proto.Load(); got != 2 {
			t.Fatalf("HTTP proto major = %d, want 2", got)
		}

		_, err = env.client.Create(ctx, "acme", work.GroupWork, work.KindUnit, badForNode("u-fn"))
		assertWireMalformed422(t, err, "spec/placement/devices/gpu/forNode")

		// Seed a valid unit, then verify Update, Patch, Apply reject both rules.
		created, err := env.client.Create(ctx, "acme", work.GroupWork, work.KindUnit, validUnit("u-mut"))
		if err != nil {
			t.Fatalf("seed Create: %v", err)
		}
		unitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-mut"}

		_, err = env.client.Update(ctx, "acme", unitObj, withWireUIDAndRev(t, badTimeSliced("u-mut"), created))
		assertWireMalformed422(t, err, "spec/devices/gpu/timeSliced/containers")

		_, err = env.client.Update(ctx, "acme", unitObj, withWireUIDAndRev(t, badForNode("u-mut"), created))
		assertWireMalformed422(t, err, "spec/placement/devices/gpu/forNode")

		badDevPatch := parseWireLKAL(t, `@lkal "0.1"
gpu {
  class = "gpu-h100"
  timeSliced {
    maxClients = 2
    containers = ["a", "b", "c"]
  }
}
`)
		_, err = env.client.Patch(ctx, "acme", unitObj, []patch.Op{
			{Kind: patch.OpSet, Path: "spec/devices", Value: badDevPatch},
		})
		assertWireMalformed422(t, err, "spec/devices/gpu/timeSliced/containers")

		badPlPatch := parseWireLKAL(t, `@lkal "0.1"
node = "node-1"
epoch = 1
devices {
  gpu {
    forNode = "node-2"
    forRequest {
      class = "gpu-h100"
      container = "a"
    }
    ids = ["gpu-0"]
  }
}
`)
		_, err = env.client.Patch(ctx, "acme", unitObj, []patch.Op{
			{Kind: patch.OpSet, Path: "spec/placement", Value: badPlPatch},
		})
		assertWireMalformed422(t, err, "spec/placement/devices/gpu/forNode")

		_, err = env.client.Apply(ctx, "acme", unitObj, parseWireLKAL(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-mut"
}
spec {
  devices {
    gpu {
      class = "gpu-h100"
      timeSliced {
        maxClients = 2
        containers = ["a", "b", "c"]
      }
    }
  }
}
`), resource.ApplyOptions{})
		assertWireMalformed422(t, err, "spec/devices/gpu/timeSliced/containers")

		_, err = env.client.Apply(ctx, "acme", unitObj, parseWireLKAL(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-mut"
}
spec {
  placement {
    node = "node-1"
    epoch = 1
    devices {
      gpu {
        forNode = "node-2"
        forRequest {
          class = "gpu-h100"
          container = "a"
        }
        ids = ["gpu-0"]
      }
    }
  }
}
`), resource.ApplyOptions{})
		assertWireMalformed422(t, err, "spec/placement/devices/gpu/forNode")

		_, err = env.client.ApplyExact(ctx, "acme", keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-ae-ts"}, badTimeSliced("u-ae-ts"), resource.ApplyOptions{})
		assertWireMalformed422(t, err, "spec/devices/gpu/timeSliced/containers")

		_, err = env.client.ApplyExact(ctx, "acme", unitObj, badTimeSliced("u-mut"), resource.ApplyOptions{})
		assertWireMalformed422(t, err, "spec/devices/gpu/timeSliced/containers")

		_, err = env.client.ApplyExact(ctx, "acme", unitObj, badForNode("u-mut"), resource.ApplyOptions{})
		assertWireMalformed422(t, err, "spec/placement/devices/gpu/forNode")

		// Seed invalid unit directly using the test-only validator bypass, then verify wire Prune rejects it.
		view, err := env.reg.View(ctx, "acme")
		if err != nil {
			t.Fatalf("tenant view: %v", err)
		}
		unvalidatedSchemas := work.Schemas()
		unvalidatedSchemas[work.QualifiedUnit] = work.UnitSchema().UnsafeWithoutSpecValidatorForTest()
		rawObjs := resource.NewObjects(view, resource.Config{
			Now:        func() time.Time { return time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC) },
			Rand:       sim.RandReader(sim.NewDetRand(11)),
			Tenant:     "acme",
			Schemas:    unvalidatedSchemas,
			Authorizer: allowAllWireRefs{},
		})
		pruneSeed := parseWireLKAL(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-prune"
  labels {
    drop = "yes"
  }
}
spec {
  containers {
    a {
      order = 10
      image = "busybox:1"
    }
  }
  devices {
    gpu {
      class = "gpu-h100"
      container = "a"
    }
  }
  placement {
    node = "node-1"
    epoch = 1
    devices {
      gpu {
        forNode = "node-2"
        forRequest {
          class = "gpu-h100"
          container = "a"
        }
        ids = ["gpu-0"]
      }
    }
  }
}
`)
		if _, err := rawObjs.Create(ctx, principal, pruneSeed); err != nil {
			t.Fatalf("seed raw invalid unit for prune: %v", err)
		}
		_, err = env.client.Prune(ctx, "acme", keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "u-prune"}, badForNode("u-prune"), resource.ApplyOptions{})
		assertWireMalformed422(t, err, "spec/placement/devices/gpu/forNode")

		// Workload template timeSliced rule is also enforced over HTTP/2.
		badWL := parseWireLKAL(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "wl-bad"
}
spec {
  replicas = 1
  template {
    containers {
      a {
        order = 10
        image = "busybox:1"
      }
      b {
        order = 20
        image = "busybox:1"
      }
      c {
        order = 30
        image = "busybox:1"
      }
    }
    devices {
      gpu {
        class = "gpu-h100"
        timeSliced {
          maxClients = 2
          containers = ["a", "b", "c"]
        }
      }
    }
  }
}
`)
		_, err = env.client.Create(ctx, "acme", work.GroupWork, work.KindWorkload, badWL)
		assertWireMalformed422(t, err, "spec/template/devices/gpu/timeSliced/containers")
	})
}

func TestWireSpecValidatorAllowsParentWorkloadWriteWithChildPlacementDevices(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		var activePrincipal identity.Principal
		activePrincipal = identity.Principal{Type: "Controller", ID: "workload"}

		mustExact := func(seg string) ownership.Rule {
			r, err := ownership.NewExactRule(ownership.Path{"spec", seg}, ownership.PermRegular)
			if err != nil {
				t.Fatalf("exact rule %s: %v", seg, err)
			}
			return r
		}
		mustSubtree := func(seg string) ownership.Rule {
			r, err := ownership.NewSubtreeRule(ownership.Path{"spec", seg}, ownership.PermRegular)
			if err != nil {
				t.Fatalf("subtree rule %s: %v", seg, err)
			}
			return r
		}
		parentScope := ownership.MustNewScope(
			mustExact("owner"),
			mustExact("ownerUid"),
			mustSubtree("containers"),
			mustExact("runtimeClass"),
			mustExact("restart"),
			mustExact("stopGraceMs"),
			mustExact("backoffBaseMs"),
			mustExact("backoffMaxMs"),
			mustExact("backoffResetMs"),
			mustSubtree("devices"),
			mustSubtree("deviceTopology"),
			mustSubtree("refs"),
		)

		env := startSpecValidatorWireEnv(
			t,
			func(*http.Request) (identity.Principal, error) { return activePrincipal, nil },
			func(p identity.Principal, obj keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
				actor, err := identity.DefaultActorID(p, identity.TrustDomain{})
				if err != nil {
					return "", ownership.Scope{}, err
				}
				if obj.Kind == work.KindUnit {
					if p.ID == "workload" {
						return ownership.ActorID(actor), parentScope, nil
					}
					if p.ID == "placement" {
						return ownership.ActorID(actor), work.PlacementUnitScope(), nil
					}
				}
				return ownership.ActorID(actor), ownership.RootScope(ownership.PermRegular), nil
			},
		)

		wlDoc := parseWireLKAL(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "app"
}
spec {
  replicas = 1
  template {
    containers {
      a {
        order = 10
        image = "busybox:1"
      }
    }
    devices {
      gpu {
        class = "gpu-h100"
        container = "a"
      }
    }
  }
}
`)
		wlCreated, err := env.client.Create(ctx, "acme", work.GroupWork, work.KindWorkload, wlDoc)
		if err != nil {
			t.Fatalf("wire Create workload: %v", err)
		}
		wlUID := wireEnvelopeUID(t, wlCreated)

		unitObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "app-0"}
		unitDoc := parseWireLKAL(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "app-0"
}
spec {
  owner = &workload.work.nayutar/app
  ownerUid = "`+wlUID+`"
  containers {
    a {
      order = 10
      image = "busybox:1"
    }
  }
  devices {
    gpu {
      class = "gpu-h100"
      container = "a"
    }
  }
}
`)
		if _, err := env.client.Apply(ctx, "acme", unitObj, unitDoc, resource.ApplyOptions{CreateOnly: true}); err != nil {
			t.Fatalf("wire Apply unit create: %v", err)
		}

		activePrincipal = identity.Principal{Type: "Controller", ID: "placement"}
		placementDecl := parseWireLKAL(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "app-0"
}
spec {
  placement {
    node = "node-1"
    epoch = 1
    devices {
      gpu {
        forNode = "node-1"
        forRequest {
          class = "gpu-h100"
          container = "a"
        }
        ids = ["gpu-0"]
      }
    }
  }
}
`)
		if _, err := env.client.Apply(ctx, "acme", unitObj, placementDecl, resource.ApplyOptions{}); err != nil {
			t.Fatalf("wire Apply placement: %v", err)
		}

		activePrincipal = identity.Principal{Type: "Controller", ID: "workload"}
		wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: "app"}
		wlUpdate := withWireUIDAndRev(t, parseWireLKAL(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "app"
}
spec {
  replicas = 1
  template {
    containers {
      a {
        order = 10
        image = "busybox:2"
      }
    }
  }
}
`), wlCreated)
		if _, err := env.client.Update(ctx, "acme", wlObj, wlUpdate); err != nil {
			t.Fatalf("wire Update parent workload: %v", err)
		}

		unitNoDevices := parseWireLKAL(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "app-0"
}
spec {
  owner = &workload.work.nayutar/app
  ownerUid = "`+wlUID+`"
  containers {
    a {
      order = 10
      image = "busybox:2"
    }
  }
}
`)
		if _, err := env.client.Apply(ctx, "acme", unitObj, unitNoDevices, resource.ApplyOptions{}); err != nil {
			t.Fatalf("wire Apply child unit update: %v", err)
		}
		if _, err := env.client.Prune(ctx, "acme", unitObj, unitNoDevices, resource.ApplyOptions{}); err != nil {
			t.Fatalf("wire Prune child unit spec/devices: %v", err)
		}
	})
}

func TestWireNewRejectsInvalidSchemas(t *testing.T) {
	root := memstore.New()
	reg := tenant.NewRegistry(root)
	caches, err := watchcache.NewManager(root, watchcache.Config{
		ProgressInterval: 10 * time.Millisecond,
		BookmarkInterval: 100 * time.Millisecond,
		ReadWait:         time.Second,
	})
	if err != nil {
		t.Fatalf("new watchcache manager: %v", err)
	}
	defer caches.Close()

	if _, err := wire.New(wire.Config{
		Registry: reg,
		Caches:   caches,
		Schemas:  resource.Schemas{work.QualifiedUnit: nil},
	}); err == nil {
		t.Fatal("wire.New with nil KindSchema succeeded, want error")
	}
	if _, err := wire.New(wire.Config{
		Registry: reg,
		Caches:   caches,
		Schemas:  resource.Schemas{"BadKind": work.UnitSchema()},
	}); err == nil {
		t.Fatal("wire.New with invalid schema kind succeeded, want error")
	}
}
