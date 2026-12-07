package resource_test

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
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/work"
)

type allowAllWorkAuth struct{}

func (allowAllWorkAuth) Authorize(refs.Request) bool { return true }

func newWorkTestObjects(t *testing.T) *resource.Objects {
	t.Helper()
	ctx := context.Background()
	root := memstore.New()
	reg := tenant.NewRegistry(root)
	if err := reg.Register(ctx, "alpha"); err != nil {
		t.Fatalf("register tenant: %v", err)
	}
	view, err := reg.View(ctx, "alpha")
	if err != nil {
		t.Fatalf("open tenant view: %v", err)
	}
	fixedNow := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	return resource.NewObjects(view, resource.Config{
		Now:        func() time.Time { return fixedNow },
		Rand:       &seqRand{},
		Tenant:     "alpha",
		Schemas:    work.Schemas(),
		Authorizer: allowAllWorkAuth{},
	})
}

func parseEnvelopeDoc(t *testing.T, src string) lkal.Record {
	t.Helper()
	f, err := lkal.Parse("obj.lkal", []byte(src))
	if err != nil {
		t.Fatalf("lkal.Parse: %v", err)
	}
	return f.Data()
}

func assertEnvelopeMalformedCode(t *testing.T, err error, wantCode string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected ErrMalformed (%s), got nil", wantCode)
	}
	var ee *envelope.Error
	if !errors.As(err, &ee) {
		t.Fatalf("got error %T (%v), want *envelope.Error", err, err)
	}
	if ee.Kind != envelope.ErrMalformed {
		t.Fatalf("got envelope.Error Kind=%v Detail=%q, want ErrMalformed (%s)", ee.Kind, ee.Detail, wantCode)
	}
	if !strings.Contains(ee.Detail, wantCode) {
		t.Fatalf("got envelope.Error Detail=%q (Path=%q), want %s", ee.Detail, ee.Path, wantCode)
	}
}

func TestObjectsCreateWorkBoundaryCases(t *testing.T) {
	ctx := context.Background()
	principal := identity.Principal{Type: "User", ID: "admin"}

	objs := newWorkTestObjects(t)
	validUnit := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-valid"
}
spec {
  containers "app" {
    order = 10
    image = "img:1"
    env { GOOD_KEY = "ok" }
    mounts "m1" { source = "/host/a", destination = "/data/a", options = ["ro"] }
  }
  stopGraceMs = 10000
  backoffBaseMs = 1000
  backoffMaxMs = 300000
}
`)
	if _, err := objs.Create(ctx, principal, validUnit); err != nil {
		t.Fatalf("Create(valid unit): %v", err)
	}

	validWorkload := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "w-valid"
}
spec {
  replicas = 1
  template {
    containers "app" {
      order = 10
      image = "img:1"
      env { GOOD_KEY = "ok" }
      mounts "m1" { source = "/host/a", destination = "/data/a", options = ["ro"] }
    }
    stopGraceMs = 10000
    backoffBaseMs = 1000
    backoffMaxMs = 300000
  }
}
`)
	if _, err := objs.Create(ctx, principal, validWorkload); err != nil {
		t.Fatalf("Create(valid workload): %v", err)
	}

	unitBodyCases := []struct {
		name     string
		body     string
		wantCode string
	}{
		{
			name: "env_key_1A",
			body: `containers "app" {
    order = 10
    image = "img:1"
    env { "1A" = "bad" }
  }`,
			wantCode: "L510",
		},
		{
			name: "duplicate_mount_destination",
			body: `containers "app" {
    order = 10
    image = "img:1"
    mounts "m1" { source = "/host/a", destination = "/same" }
    mounts "m2" { source = "/host/b", destination = "/same" }
  }`,
			wantCode: "L509",
		},
		{
			name: "empty_mount_option",
			body: `containers "app" {
    order = 10
    image = "img:1"
    mounts "m1" { source = "/host/a", destination = "/data", options = [""] }
  }`,
			wantCode: "L504",
		},
		{
			name: "stopGraceMs_3600001",
			body: `containers "app" { order = 10, image = "img:1" }
  stopGraceMs = 3600001`,
			wantCode: "L504",
		},
		{
			name: "backoff_base_gt_max_explicit",
			body: `containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 5000
  backoffMaxMs = 1000`,
			wantCode: "L504",
		},
		{
			name: "backoff_base_one_sided_default_collision",
			body: `containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 500000`,
			wantCode: "L504",
		},
		{
			name: "backoff_max_one_sided_default_collision",
			body: `containers "app" { order = 10, image = "img:1" }
  backoffMaxMs = 500`,
			wantCode: "L504",
		},
	}

	for i, tc := range unitBodyCases {
		idx := strconv.Itoa(i)
		t.Run("unit/"+tc.name, func(t *testing.T) {
			doc := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-bad-`+idx+`"
}
spec {
  `+tc.body+`
}
`)
			_, err := objs.Create(ctx, principal, doc)
			assertEnvelopeMalformedCode(t, err, tc.wantCode)
		})

		t.Run("workload/"+tc.name, func(t *testing.T) {
			doc := parseEnvelopeDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "workload"
  name = "w-bad-`+idx+`"
}
spec {
  replicas = 1
  template {
    `+tc.body+`
  }
}
`)
			_, err := objs.Create(ctx, principal, doc)
			assertEnvelopeMalformedCode(t, err, tc.wantCode)
		})
	}
}
