package resource_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
)

func TestOrphanOwnershipKeyFailsClosed(t *testing.T) {
	ctx := context.Background()
	alice := identity.Principal{Type: "User", ID: "alice"}

	entrances := []struct {
		name string
		call func(*resource.Objects, string) error
	}{
		{
			name: "Create",
			call: func(objs *resource.Objects, name string) error {
				_, err := objs.Create(ctx, alice, workloadCand(name, 2))
				return err
			},
		},
		{
			name: "Apply",
			call: func(objs *resource.Objects, name string) error {
				_, err := objs.Apply(ctx, alice, workloadCand(name, 2), resource.ApplyOptions{})
				return err
			},
		},
		{
			name: "ApplyExact",
			call: func(objs *resource.Objects, name string) error {
				_, err := objs.ApplyExact(ctx, alice, workloadCand(name, 2), resource.ApplyOptions{})
				return err
			},
		},
	}

	for _, tc := range entrances {
		t.Run("OrphanOwnReturnsErrCorrupt/"+tc.name, func(t *testing.T) {
			raw := memstore.New()
			reg := tenant.NewRegistry(raw)
			if err := reg.Register(ctx, "alpha"); err != nil {
				t.Fatalf("register tenant: %v", err)
			}
			view, err := reg.View(ctx, "alpha")
			if err != nil {
				t.Fatalf("open tenant view: %v", err)
			}

			objName := "orphan-" + strings.ToLower(tc.name)
			obj := keyspace.Object{Group: "core", Kind: "workload", Name: objName}
			absOwnKey, err := (keyspace.Key{
				Family: keyspace.FamilyOwnership,
				Tenant: "alpha",
				Object: obj,
			}).Encode()
			if err != nil {
				t.Fatalf("encode abs own key: %v", err)
			}
			relOwnKey, err := (keyspace.Key{
				Family: keyspace.FamilyOwnership,
				Tenant: "t",
				Object: obj,
			}).Rel()
			if err != nil {
				t.Fatalf("encode rel own key: %v", err)
			}

			ok, _, err := raw.Txn(ctx, nil, []store.Op{{
				Type:  store.OpPut,
				Key:   absOwnKey,
				Value: []byte(`{"$lkal":"0.1"}`),
			}})
			if err != nil || !ok {
				t.Fatalf("seed orphaned own/ key = (%v, %v)", ok, err)
			}

			cfg, _ := testObjectsConfig()
			cfg.Tenant = "alpha"
			objs := resource.NewObjects(view, cfg)

			err = tc.call(objs, objName)
			if !errors.Is(err, resource.ErrCorrupt) {
				t.Fatalf("%s with orphaned own/ = %v, want errors.Is(err, ErrCorrupt)", tc.name, err)
			}
			if resource.IsTransientCASConflict(err) {
				t.Fatalf("%s with orphaned own/ must not be a transient CAS conflict: %v", tc.name, err)
			}
			if !strings.Contains(err.Error(), relOwnKey) {
				t.Fatalf("%s error %q does not name orphaned ownership key %q", tc.name, err.Error(), relOwnKey)
			}
		})

		t.Run("OwnReadFailureReturnsErrReadFailed/"+tc.name, func(t *testing.T) {
			raw := memstore.New()
			reg := tenant.NewRegistry(raw)
			if err := reg.Register(ctx, "alpha"); err != nil {
				t.Fatalf("register tenant: %v", err)
			}
			view, err := reg.View(ctx, "alpha")
			if err != nil {
				t.Fatalf("open tenant view: %v", err)
			}

			const expectedSnapRev store.Rev = 42
			var seenOwnAtRev store.Rev
			hs := &hookedTenantStore{
				Store: view,
				onTxn: func(_ int32, _ context.Context, _ []store.Cmp, _ []store.Op) (bool, store.Rev, error, bool) {
					return false, expectedSnapRev, nil, true
				},
				onGet: func(_ int32, _ context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error, bool) {
					if strings.HasPrefix(key, "o/core/workload/") {
						return store.KV{}, expectedSnapRev, store.ErrNotFound, true
					}
					if strings.HasPrefix(key, "own/core/workload/") {
						seenOwnAtRev = atRev
						return store.KV{}, 0, store.ErrCompacted, true
					}
					return store.KV{}, 0, nil, false
				},
			}

			cfg, _ := testObjectsConfig()
			cfg.Tenant = "alpha"
			objs := resource.NewObjects(hs, cfg)

			err = tc.call(objs, "read-fail")
			if seenOwnAtRev != expectedSnapRev {
				t.Fatalf("%s read own/ atRev = %d, want snapshot rev %d", tc.name, seenOwnAtRev, expectedSnapRev)
			}
			if !errors.Is(err, resource.ErrReadFailed) || !errors.Is(err, store.ErrCompacted) {
				t.Fatalf("%s own/ read failure = %v, want ErrReadFailed wrapping ErrCompacted", tc.name, err)
			}
			if resource.IsTransientCASConflict(err) || errors.Is(err, ownership.ErrIndeterminateOutcome) {
				t.Fatalf("%s own/ read failure misclassified: %v", tc.name, err)
			}
		})

		t.Run("AbsentOwnPreservesTransientConflict/"+tc.name, func(t *testing.T) {
			raw := memstore.New()
			reg := tenant.NewRegistry(raw)
			if err := reg.Register(ctx, "alpha"); err != nil {
				t.Fatalf("register tenant: %v", err)
			}
			view, err := reg.View(ctx, "alpha")
			if err != nil {
				t.Fatalf("open tenant view: %v", err)
			}

			hs := &hookedTenantStore{
				Store: view,
				onTxn: func(_ int32, _ context.Context, _ []store.Cmp, _ []store.Op) (bool, store.Rev, error, bool) {
					return false, 1, nil, true
				},
			}

			cfg, _ := testObjectsConfig()
			cfg.Tenant = "alpha"
			objs := resource.NewObjects(hs, cfg)

			err = tc.call(objs, "absent-both")
			if !resource.IsTransientCASConflict(err) {
				t.Fatalf("%s with absent o/ and own/ = %v, want transient CAS conflict", tc.name, err)
			}
			if errors.Is(err, resource.ErrCorrupt) || errors.Is(err, resource.ErrReadFailed) {
				t.Fatalf("%s with absent o/ and own/ misclassified: %v", tc.name, err)
			}
		})
	}
}
