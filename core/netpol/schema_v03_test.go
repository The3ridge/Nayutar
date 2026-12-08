package netpol_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/LKAL/schema"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
)

func mustParseLKAL(t *testing.T, name, src string) *lkal.File {
	t.Helper()
	f, err := lkal.Parse(name, []byte(src))
	if err != nil {
		t.Fatalf("lkal.Parse(%s): %v", name, err)
	}
	return f
}

func assertSchemaError(t *testing.T, err error, wantCode, wantPath string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want %s at %q", wantCode, wantPath)
	}
	var el *lkal.ErrorList
	if !errors.As(err, &el) || len(el.Errors) == 0 {
		t.Fatalf("expected *lkal.ErrorList, got %T: %v", err, err)
	}
	for _, item := range el.Errors {
		if item.Code == wantCode && item.Path == wantPath {
			return
		}
	}
	t.Fatalf("missing expected error (%s, %q); got:\n%v", wantCode, wantPath, el)
}

func assertEnvelopeMalformed(t *testing.T, err error, wantCode, wantPath string) {
	t.Helper()
	if !errors.Is(err, envelope.ErrMalformed) {
		t.Fatalf("got err = %v, want envelope.ErrMalformed", err)
	}
	var ee *envelope.Error
	if !errors.As(err, &ee) {
		t.Fatalf("expected *envelope.Error, got %T: %v", err, err)
	}
	if ee.Path != wantPath || !strings.Contains(ee.Detail, wantCode) {
		t.Fatalf("envelope error = (Path=%q, Detail=%q), want Path=%q with code %s", ee.Path, ee.Detail, wantPath, wantCode)
	}
}

func newTestNetpolObjects(t *testing.T) (*resource.Objects, *resource.KindSchema) {
	t.Helper()
	ks, err := netpol.KindSchema()
	if err != nil {
		t.Fatalf("KindSchema: %v", err)
	}
	objs := resource.NewObjects(memstore.New(), resource.Config{
		Tenant:  "alpha",
		Schemas: resource.Schemas{netpol.QualifiedResourceKind: ks},
		Now:     sim.NewFakeClock(sim.DefaultEpoch).Now,
		Rand:    sim.RandReader(sim.NewDetRand(42)),
	})
	return objs, ks
}

func extractSpecField(t *testing.T, f *lkal.File) lkal.Record {
	t.Helper()
	for _, fld := range f.Data().Fields {
		if fld.Key == "spec" {
			rec, ok := fld.Value.(lkal.Record)
			if !ok {
				t.Fatalf("spec is %T, want lkal.Record", fld.Value)
			}
			return rec
		}
	}
	t.Fatal("missing spec field in test document")
	return lkal.Record{}
}

func netpolCandidate(name string, spec lkal.Record) lkal.Record {
	return lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
			{Key: "group", Value: lkal.String(netpol.ResourceGroup)},
			{Key: "kind", Value: lkal.String(netpol.ResourceKind)},
			{Key: "name", Value: lkal.String(name)},
		}}},
		{Key: "spec", Value: spec},
	}}
}

func TestNetpolV03SchemaRulesAndEntrances(t *testing.T) {
	objs, ks := newTestNetpolObjects(t)
	principal := identity.Principal{Type: "user", ID: "admin"}

	bundleCases := []struct {
		name     string
		doc      string
		wantCode string
		wantPath string
	}{
		{
			name: "port_range_min_gt_max",
			doc: `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
  rules "r1" {
    order = 10
    direction = .egress
    peerCIDR = "198.51.100.0/24"
    protocol = .tcp
    ports {
      min = 443
      max = 80
    }
  }
}
`,
			wantCode: "L504",
			wantPath: "tenants/alpha/rules/r1/ports/max",
		},
		{
			name: "rule_neither_peer",
			doc: `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
  rules "r1" {
    order = 10
    direction = .egress
  }
}
`,
			wantCode: "L502",
			wantPath: "tenants/alpha/rules/r1/peerTenant",
		},
		{
			name: "rule_both_peers",
			doc: `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
  rules "r1" {
    order = 10
    direction = .egress
    peerTenant = "alpha"
    peerCIDR = "198.51.100.0/24"
  }
}
`,
			wantCode: "L511",
			wantPath: "tenants/alpha/rules/r1/peerCIDR",
		},
		{
			name: "unknown_peer_tenant",
			doc: `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
  rules "r1" {
    order = 10
    direction = .egress
    peerTenant = "ghost"
  }
}
`,
			wantCode: "L512",
			wantPath: "tenants/alpha/rules/r1/peerTenant",
		},
	}

	for _, tc := range bundleCases {
		t.Run("bundle_"+tc.name, func(t *testing.T) {
			f := mustParseLKAL(t, tc.name+".lkal", tc.doc)
			assertSchemaError(t, netpol.Schema().Validate(f), tc.wantCode, tc.wantPath)
			assertSchemaError(t, netpol.Schema().ValidateValue(f.Data()), tc.wantCode, tc.wantPath)
			_, err := netpol.DecodeBundle(tc.name+".lkal", []byte(tc.doc))
			assertSchemaError(t, err, tc.wantCode, tc.wantPath)
		})
	}

	kindCases := []struct {
		name     string
		doc      string
		wantCode string
		wantPath string
	}{
		{
			name: "port_range_min_gt_max",
			doc: `@lkal "0.1"
spec {
  rules "r1" {
    order = 10
    direction = .egress
    peerCIDR = "198.51.100.0/24"
    protocol = .tcp
    ports {
      min = 443
      max = 80
    }
  }
}
`,
			wantCode: "L504",
			wantPath: "spec/rules/r1/ports/max",
		},
		{
			name: "rule_neither_peer",
			doc: `@lkal "0.1"
spec {
  rules "r1" {
    order = 10
    direction = .egress
  }
}
`,
			wantCode: "L502",
			wantPath: "spec/rules/r1/peerTenant",
		},
		{
			name: "rule_both_peers",
			doc: `@lkal "0.1"
spec {
  rules "r1" {
    order = 10
    direction = .egress
    peerTenant = "alpha"
    peerCIDR = "198.51.100.0/24"
  }
}
`,
			wantCode: "L511",
			wantPath: "spec/rules/r1/peerCIDR",
		},
	}

	for _, tc := range kindCases {
		t.Run("kind_"+tc.name, func(t *testing.T) {
			f := mustParseLKAL(t, tc.name+".lkal", tc.doc)
			assertSchemaError(t, ks.Schema().Validate(f), tc.wantCode, tc.wantPath)
			assertSchemaError(t, ks.Schema().ValidateValue(f.Data()), tc.wantCode, tc.wantPath)

			specRec := extractSpecField(t, f)
			_, err := objs.Create(context.Background(), principal, netpolCandidate("bad-"+strings.ReplaceAll(tc.name, "_", "-"), specRec))
			assertEnvelopeMalformed(t, err, tc.wantCode, tc.wantPath)
		})
	}

	t.Run("kind_allows_cross_tenant_peer_without_key_ref", func(t *testing.T) {
		doc := `@lkal "0.1"
spec {
  rules "r1" {
    order = 10
    direction = .egress
    peerTenant = "beta"
  }
}
`
		f := mustParseLKAL(t, "cross-tenant.lkal", doc)
		if err := ks.Schema().Validate(f); err != nil {
			t.Fatalf("kind schema rejected cross-tenant peer: %v", err)
		}
		if err := ks.Schema().ValidateValue(f.Data()); err != nil {
			t.Fatalf("kind schema ValidateValue rejected cross-tenant peer: %v", err)
		}
		specRec := extractSpecField(t, f)
		created, err := objs.Create(context.Background(), principal, netpolCandidate("allow-beta", specRec))
		if err != nil {
			t.Fatalf("Objects.Create rejected cross-tenant peer: %v", err)
		}
		if got := mustRecordField(t, created, "spec", "intraTenant"); got != lkal.Enum("allow") {
			t.Fatalf("spec/intraTenant = %#v, want .allow", got)
		}
		rulesVal := mustRecordField(t, created, "spec", "rules")
		rulesRec, ok := rulesVal.(lkal.Record)
		if !ok || len(rulesRec.Fields) != 1 {
			t.Fatalf("spec/rules = %#v, want 1 rule", rulesVal)
		}
		if got := mustRecordField(t, created, "spec", "rules", "r1", "protocol"); got != lkal.Enum("any") {
			t.Fatalf("spec/rules/r1/protocol = %#v, want .any", got)
		}
		if got := mustRecordField(t, created, "spec", "rules", "r1", "peerTenant"); got != lkal.String("beta") {
			t.Fatalf("spec/rules/r1/peerTenant = %#v, want %q", got, "beta")
		}
	})
}

func TestNetpolV03MutationControls(t *testing.T) {
	mutateSchema := func(t *testing.T, name string, src []byte, deletePath string) []byte {
		t.Helper()
		f, err := lkal.Parse(name, src)
		if err != nil {
			t.Fatalf("lkal.Parse(%s): %v", name, err)
		}
		if err := f.Delete(deletePath); err != nil {
			t.Fatalf("Delete(%q) on %s: %v", deletePath, name, err)
		}
		return f.Format()
	}

	bundleMutations := []struct {
		name       string
		deletePath string
		doc        string
	}{
		{
			name:       "strip_non_decreasing",
			deletePath: "def/port-range/non-decreasing",
			doc: `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
  rules "r1" {
    order = 10
    direction = .egress
    peerCIDR = "198.51.100.0/24"
    protocol = .tcp
    ports {
      min = 443
      max = 80
    }
  }
}
`,
		},
		{
			name:       "strip_at_least_one",
			deletePath: "def/rule/at-least-one",
			doc: `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
  rules "r1" {
    order = 10
    direction = .egress
  }
}
`,
		},
		{
			name:       "strip_at_most_one",
			deletePath: "def/rule/at-most-one",
			doc: `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
  rules "r1" {
    order = 10
    direction = .egress
    peerTenant = "alpha"
    peerCIDR = "198.51.100.0/24"
  }
}
`,
		},
		{
			name:       "strip_key_ref",
			deletePath: "root/key-ref",
			doc: `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
  rules "r1" {
    order = 10
    direction = .egress
    peerTenant = "ghost"
  }
}
`,
		},
	}

	for _, tc := range bundleMutations {
		t.Run("bundle_"+tc.name, func(t *testing.T) {
			mutSrc := mutateSchema(t, "netpol.schema.lkal", netpol.BundleSchemaSource(), tc.deletePath)
			mutSchema, err := schema.Compile("mutated-netpol.schema.lkal", mutSrc)
			if err != nil {
				t.Fatalf("schema.Compile(mutated): %v", err)
			}
			f := mustParseLKAL(t, tc.name+".lkal", tc.doc)
			if err := mutSchema.Validate(f); err != nil {
				t.Fatalf("mutated bundle schema still rejected doc: %v", err)
			}
			if err := mutSchema.ValidateValue(f.Data()); err != nil {
				t.Fatalf("mutated bundle schema ValidateValue still rejected doc: %v", err)
			}
		})
	}

	kindMutations := []struct {
		name       string
		deletePath string
		doc        string
	}{
		{
			name:       "strip_non_decreasing",
			deletePath: "def/port-range/non-decreasing",
			doc: `@lkal "0.1"
spec {
  rules "r1" {
    order = 10
    direction = .egress
    peerCIDR = "198.51.100.0/24"
    protocol = .tcp
    ports {
      min = 443
      max = 80
    }
  }
}
`,
		},
		{
			name:       "strip_at_least_one",
			deletePath: "def/rule/at-least-one",
			doc: `@lkal "0.1"
spec {
  rules "r1" {
    order = 10
    direction = .egress
  }
}
`,
		},
		{
			name:       "strip_at_most_one",
			deletePath: "def/rule/at-most-one",
			doc: `@lkal "0.1"
spec {
  rules "r1" {
    order = 10
    direction = .egress
    peerTenant = "alpha"
    peerCIDR = "198.51.100.0/24"
  }
}
`,
		},
	}

	for _, tc := range kindMutations {
		t.Run("kind_"+tc.name, func(t *testing.T) {
			mutSrc := mutateSchema(t, "kind.schema.lkal", netpol.KindSchemaSource(), tc.deletePath)
			mutKS, err := resource.CompileKindSchema("mutated-kind.schema.lkal", mutSrc)
			if err != nil {
				t.Fatalf("CompileKindSchema(mutated): %v", err)
			}
			f := mustParseLKAL(t, tc.name+".lkal", tc.doc)
			if err := mutKS.Schema().Validate(f); err != nil {
				t.Fatalf("mutated kind schema still rejected doc: %v", err)
			}
			if err := mutKS.Schema().ValidateValue(f.Data()); err != nil {
				t.Fatalf("mutated kind schema ValidateValue still rejected doc: %v", err)
			}
		})
	}
}
