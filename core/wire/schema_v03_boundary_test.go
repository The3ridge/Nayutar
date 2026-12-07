package wire_test

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func parseWireTestDoc(t *testing.T, src string) lkal.Record {
	t.Helper()
	f, err := lkal.Parse("wire-doc.lkal", []byte(src))
	if err != nil {
		t.Fatalf("lkal.Parse: %v", err)
	}
	return f.Data()
}

func assertWireUnprocessableCode(t *testing.T, err error, wantCode, wantPath string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want HTTP 422 KindUnprocessable (%s at %q)", wantCode, wantPath)
	}
	var we *wire.Error
	if !errors.As(err, &we) {
		t.Fatalf("got %T (%v), want *wire.Error", err, err)
	}
	if !errors.Is(err, wire.ErrUnprocessable) ||
		we.Status != http.StatusUnprocessableEntity ||
		we.Kind != wire.KindUnprocessable ||
		we.Path != wantPath ||
		!strings.Contains(we.Message, wantCode) {
		t.Fatalf("got wire error status=%d kind=%s path=%q message=%q, want 422 %s at %q containing %s",
			we.Status, we.Kind, we.Path, we.Message, wire.KindUnprocessable, wantPath, wantCode)
	}
}

func TestWireSchemaV03L511AndL512Mapping(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		principal := identity.Principal{Type: "User", ID: "admin"}

		npSchema, err := netpol.KindSchema()
		if err != nil {
			t.Fatalf("netpol.KindSchema: %v", err)
		}

		// No built-in kind schema currently declares key-ref, so compile a test kind
		// schema with key-ref inside a def referenced by spec.
		routeSchema, err := resource.CompileKindSchema("route.schema.lkal", []byte(`@lkal "0.1"
lkal-schema = "0.3"

def "route-spec" {
  type = .record
  field "backends" {
    type = .map
    value { type = .string }
  }
  field "defaultBackend" {
    type = .string
    required = true
  }
  key-ref "default-backend" {
    from = "defaultBackend"
    to = "backends"
  }
}

root {
  field "spec" {
    required = true
    use = &def/route-spec
  }
}
`))
		if err != nil {
			t.Fatalf("CompileKindSchema(route key-ref): %v", err)
		}

		env := startTestEnv(t, envOpts{
			schemas: resource.Schemas{
				netpol.QualifiedResourceKind: npSchema,
				"route.net.example.io":       routeSchema,
			},
			authFn: func(*http.Request) (identity.Principal, error) {
				return principal, nil
			},
		})

		validNP := parseWireTestDoc(t, `@lkal "0.1"
meta {
  group = "net.nayutar"
  kind = "networkpolicy"
  name = "np-ok"
}
spec {
  rules "r1" {
    order = 10
    direction = .ingress
    peerTenant = "acme"
  }
}
`)
		if _, err := env.client.Create(ctx, "acme", netpol.ResourceGroup, netpol.ResourceKind, validNP); err != nil {
			t.Fatalf("Create(valid networkpolicy): %v", err)
		}
		if got := env.proto.Load(); got != 2 {
			t.Fatalf("ProtoMajor = %d, want 2", got)
		}

		invalidNP := parseWireTestDoc(t, `@lkal "0.1"
meta {
  group = "net.nayutar"
  kind = "networkpolicy"
  name = "np-l511"
}
spec {
  rules "both" {
    order = 10
    direction = .ingress
    peerTenant = "acme"
    peerCIDR = "10.0.0.0/8"
  }
}
`)
		_, err = env.client.Create(ctx, "acme", netpol.ResourceGroup, netpol.ResourceKind, invalidNP)
		assertWireUnprocessableCode(t, err, "L511", "spec/rules/both/peerCIDR")

		validRoute := parseWireTestDoc(t, `@lkal "0.1"
meta {
  group = "net.example.io"
  kind = "route"
  name = "rt-ok"
}
spec {
  backends { primary = "10.0.0.1:8080" }
  defaultBackend = "primary"
}
`)
		if _, err := env.client.Create(ctx, "acme", "net.example.io", "route", validRoute); err != nil {
			t.Fatalf("Create(valid route): %v", err)
		}

		invalidRoute := parseWireTestDoc(t, `@lkal "0.1"
meta {
  group = "net.example.io"
  kind = "route"
  name = "rt-l512"
}
spec {
  backends { primary = "10.0.0.1:8080" }
  defaultBackend = "missing"
}
`)
		_, err = env.client.Create(ctx, "acme", "net.example.io", "route", invalidRoute)
		assertWireUnprocessableCode(t, err, "L512", "spec/defaultBackend")
	})
}

func TestWireWorkUnitBoundaryCases(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		principal := identity.Principal{Type: "User", ID: "admin"}
		env := startTestEnv(t, envOpts{
			schemas: work.Schemas(),
			authFn: func(*http.Request) (identity.Principal, error) {
				return principal, nil
			},
		})

		validUnit := parseWireTestDoc(t, `@lkal "0.1"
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
		if _, err := env.client.Create(ctx, "acme", work.GroupWork, work.KindUnit, validUnit); err != nil {
			t.Fatalf("Create(valid unit): %v", err)
		}
		if got := env.proto.Load(); got != 2 {
			t.Fatalf("ProtoMajor = %d, want 2", got)
		}

		cases := []struct {
			name     string
			body     string
			wantCode string
			wantPath string
		}{
			{
				name: "env_key_1A",
				body: `containers "app" {
    order = 10
    image = "img:1"
    env { "1A" = "bad" }
  }`,
				wantCode: "L510",
				wantPath: "spec/containers/app/env/1A",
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
				wantPath: "spec/containers/app/mounts/m2/destination",
			},
			{
				name: "empty_mount_option",
				body: `containers "app" {
    order = 10
    image = "img:1"
    mounts "m1" { source = "/host/a", destination = "/data", options = [""] }
  }`,
				wantCode: "L504",
				wantPath: "spec/containers/app/mounts/m1/options",
			},
			{
				name: "stopGraceMs_3600001",
				body: `containers "app" { order = 10, image = "img:1" }
  stopGraceMs = 3600001`,
				wantCode: "L504",
				wantPath: "spec/stopGraceMs",
			},
			{
				name: "backoff_base_gt_max",
				body: `containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 5000
  backoffMaxMs = 1000`,
				wantCode: "L504",
				wantPath: "spec/backoffMaxMs",
			},
			{
				name: "backoff_base_one_sided_500000",
				body: `containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 500000`,
				wantCode: "L504",
				wantPath: "spec/backoffMaxMs",
			},
		}

		for i, tc := range cases {
			doc := parseWireTestDoc(t, `@lkal "0.1"
meta {
  group = "work.nayutar"
  kind = "unit"
  name = "u-bad-`+strconv.Itoa(i)+`"
}
spec {
  `+tc.body+`
}
`)
			_, err := env.client.Create(ctx, "acme", work.GroupWork, work.KindUnit, doc)
			assertWireUnprocessableCode(t, err, tc.wantCode, tc.wantPath)
		}
	})
}
