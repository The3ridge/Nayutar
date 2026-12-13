package node

import (
	"errors"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/LKAL/schema"
)

func assertNodeLKALCode(t *testing.T, err error, wantCode, wantPath string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error with code %s (path %q), got nil", wantCode, wantPath)
	}
	var el *lkal.ErrorList
	if !errors.As(err, &el) || len(el.Errors) == 0 {
		t.Fatalf("got error %T (%v), want *lkal.ErrorList with code %s", err, err, wantCode)
	}
	for _, item := range el.Errors {
		if item.Code == wantCode && (wantPath == "" || item.Path == wantPath) {
			return
		}
	}
	t.Fatalf("got LKAL errors %v, want code %s at path %q", el.Errors, wantCode, wantPath)
}

func parseNodeDoc(t *testing.T, src string) lkal.Record {
	t.Helper()
	f, err := lkal.Parse("node.lkal", []byte(src))
	if err != nil {
		t.Fatalf("lkal.Parse: %v", err)
	}
	return f.Data()
}

func TestEmbeddedNodeSchemaDeclaresVersion03(t *testing.T) {
	f, err := lkal.Parse("node.schema.lkal", nodeSchemaBytes)
	if err != nil {
		t.Fatalf("lkal.Parse(node.schema.lkal): %v", err)
	}
	v, err := f.Get("lkal-schema")
	if err != nil {
		t.Fatalf("Get(lkal-schema): %v", err)
	}
	if got, ok := v.(lkal.String); !ok || string(got) != "0.3" {
		t.Fatalf("lkal-schema = %v, want \"0.3\"", v)
	}
}

func TestNodeBackoffNonDecreasingStandaloneAndMutationControl(t *testing.T) {
	const rule = `non-decreasing "backoff" = ["backoffBaseMs", "backoffMaxMs"]`

	equalDoc := parseNodeDoc(t, `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "u1"
  containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 5000
  backoffMaxMs = 5000
}
`)
	if err := Schema().ValidateValue(equalDoc); err != nil {
		t.Fatalf("equal backoff rejected: %v", err)
	}

	explicitBad := parseNodeDoc(t, `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "u1"
  containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 5000
  backoffMaxMs = 1000
}
`)
	assertNodeLKALCode(t, Schema().ValidateValue(explicitBad), "L504", "unit/backoffMaxMs")

	oneSidedBase := parseNodeDoc(t, `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "u1"
  containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 500000
}
`)
	if err := Schema().ValidateValue(oneSidedBase); err != nil {
		t.Fatalf("standalone ValidateValue(one-sided base) = %v, want nil before Complete", err)
	}
	completedOrig, err := Schema().Complete(oneSidedBase)
	if err != nil {
		t.Fatalf("Complete(one-sided base): %v", err)
	}
	assertNodeLKALCode(t, Schema().ValidateValue(completedOrig), "L504", "unit/backoffMaxMs")

	raw := string(nodeSchemaBytes)
	if !strings.Contains(raw, rule) {
		t.Fatalf("node.schema.lkal does not contain %s", rule)
	}
	mutated := strings.Replace(raw, rule, "", 1)
	mutSchema, err := schema.Compile("node-mut.schema.lkal", []byte(mutated))
	if err != nil {
		t.Fatalf("schema.Compile(mutated): %v", err)
	}
	if err := mutSchema.ValidateValue(explicitBad); err != nil {
		t.Fatalf("mutated node schema unexpectedly rejected explicit violating doc: %v", err)
	}
	completedMut, err := mutSchema.Complete(oneSidedBase)
	if err != nil {
		t.Fatalf("mutSchema.Complete(one-sided base): %v", err)
	}
	if err := mutSchema.ValidateValue(completedMut); err != nil {
		t.Fatalf("mutated node schema unexpectedly rejected completed one-sided doc: %v", err)
	}
}

func TestDecodeConfigBoundaryCases(t *testing.T) {
	validCfg := `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
netpol { policyFile = "/etc/nayutar/netpol.lkal" }
mountPolicy {
  allowedHostPaths "a" {
    pathPrefix = "/host/a"
    tenant = "alpha"
  }
}
unit {
  id = "u1"
  tenant = "alpha"
  containers "app" {
    order = 10
    image = "img:1"
    env { GOOD_KEY = "ok" }
    mounts "m1" {
      source = "/host/a"
      destination = "/data/a"
      options = ["ro"]
    }
  }
  stopGraceMs = 10000
  backoffBaseMs = 1000
  backoffMaxMs = 300000
}
`
	if _, err := DecodeConfig("valid.lkal", []byte(validCfg)); err != nil {
		t.Fatalf("DecodeConfig(valid): %v", err)
	}

	cases := []struct {
		name     string
		cfgSrc   string
		wantCode string
	}{
		{
			name: "env_key_1A",
			cfgSrc: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    env { "1A" = "bad" }
  }
}
`,
			wantCode: "L510",
		},
		{
			name: "duplicate_mount_destination",
			cfgSrc: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    mounts "m1" { source = "/host/a", destination = "/same" }
    mounts "m2" { source = "/host/b", destination = "/same" }
  }
}
`,
			wantCode: "L509",
		},
		{
			name: "empty_mount_option",
			cfgSrc: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "u1"
  containers "app" {
    order = 10
    image = "img:1"
    mounts "m1" { source = "/host/a", destination = "/data", options = [""] }
  }
}
`,
			wantCode: "L504",
		},
		{
			name: "stopGraceMs_3600001",
			cfgSrc: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "u1"
  containers "app" { order = 10, image = "img:1" }
  stopGraceMs = 3600001
}
`,
			wantCode: "L504",
		},
		{
			name: "backoff_base_gt_max_explicit",
			cfgSrc: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "u1"
  containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 5000
  backoffMaxMs = 1000
}
`,
			wantCode: "L504",
		},
		{
			name: "backoff_base_one_sided_default_collision",
			cfgSrc: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "u1"
  containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 500000
}
`,
			wantCode: "L504",
		},
		{
			name: "backoff_max_one_sided_default_collision",
			cfgSrc: `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "u1"
  containers "app" { order = 10, image = "img:1" }
  backoffMaxMs = 500
}
`,
			wantCode: "L504",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeConfig(tc.name+".lkal", []byte(tc.cfgSrc))
			assertNodeLKALCode(t, err, tc.wantCode, "")
		})
	}
}
