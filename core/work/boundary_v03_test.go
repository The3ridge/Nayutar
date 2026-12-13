package work

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/resource"
)

func assertLKALCode(t *testing.T, err error, wantCode, wantPath string) {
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

func parseLKALData(t *testing.T, src string) lkal.Record {
	t.Helper()
	f, err := lkal.Parse("test.lkal", []byte(src))
	if err != nil {
		t.Fatalf("lkal.Parse: %v", err)
	}
	return f.Data()
}

func TestEmbeddedWorkSchemasDeclareVersion03(t *testing.T) {
	schemas := []struct {
		name string
		src  []byte
	}{
		{"workload.schema.lkal", workloadSchemaBytes},
		{"unit.schema.lkal", unitSchemaBytes},
		{"secret.schema.lkal", secretSchemaBytes},
		{"configmap.schema.lkal", configmapSchemaBytes},
	}
	for _, sc := range schemas {
		t.Run(sc.name, func(t *testing.T) {
			f, err := lkal.Parse(sc.name, sc.src)
			if err != nil {
				t.Fatalf("lkal.Parse(%s): %v", sc.name, err)
			}
			v, err := f.Get("lkal-schema")
			if err != nil {
				t.Fatalf("Get(lkal-schema): %v", err)
			}
			if got, ok := v.(lkal.String); !ok || string(got) != "0.3" {
				t.Fatalf("lkal-schema = %v, want \"0.3\"", v)
			}
		})
	}
}

func TestWorkBackoffNonDecreasingStandaloneAndCompleted(t *testing.T) {
	t.Run("workload_schema", func(t *testing.T) {
		s := WorkloadSchema().Schema()

		equalDoc := parseLKALData(t, `@lkal "0.1"
spec {
  replicas = 1
  template {
    containers "app" { order = 10, image = "img:1" }
    backoffBaseMs = 5000
    backoffMaxMs = 5000
  }
}
`)
		if err := s.ValidateValue(equalDoc); err != nil {
			t.Fatalf("equal backoff rejected: %v", err)
		}

		explicitBad := parseLKALData(t, `@lkal "0.1"
spec {
  replicas = 1
  template {
    containers "app" { order = 10, image = "img:1" }
    backoffBaseMs = 5000
    backoffMaxMs = 1000
  }
}
`)
		assertLKALCode(t, s.ValidateValue(explicitBad), "L504", "spec/template/backoffMaxMs")

		oneSidedBase := parseLKALData(t, `@lkal "0.1"
spec {
  replicas = 1
  template {
    containers "app" { order = 10, image = "img:1" }
    backoffBaseMs = 500000
  }
}
`)
		if err := s.ValidateValue(oneSidedBase); err != nil {
			t.Fatalf("standalone ValidateValue(one-sided base) = %v, want nil before Complete", err)
		}
		completedBase, err := s.Complete(oneSidedBase)
		if err != nil {
			t.Fatalf("Complete(one-sided base): %v", err)
		}
		assertLKALCode(t, s.ValidateValue(completedBase), "L504", "spec/template/backoffMaxMs")

		oneSidedMax := parseLKALData(t, `@lkal "0.1"
spec {
  replicas = 1
  template {
    containers "app" { order = 10, image = "img:1" }
    backoffMaxMs = 500
  }
}
`)
		if err := s.ValidateValue(oneSidedMax); err != nil {
			t.Fatalf("standalone ValidateValue(one-sided max) = %v, want nil before Complete", err)
		}
		completedMax, err := s.Complete(oneSidedMax)
		if err != nil {
			t.Fatalf("Complete(one-sided max): %v", err)
		}
		assertLKALCode(t, s.ValidateValue(completedMax), "L504", "spec/template/backoffMaxMs")
	})

	t.Run("unit_template_subschema", func(t *testing.T) {
		s := UnitTemplateSchema()

		explicitBad := parseLKALData(t, `@lkal "0.1"
containers "app" { order = 10, image = "img:1" }
backoffBaseMs = 5000
backoffMaxMs = 1000
`)
		assertLKALCode(t, s.ValidateValue(explicitBad), "L504", "backoffMaxMs")

		oneSidedBase := parseLKALData(t, `@lkal "0.1"
containers "app" { order = 10, image = "img:1" }
backoffBaseMs = 500000
`)
		if err := s.ValidateValue(oneSidedBase); err != nil {
			t.Fatalf("standalone ValidateValue(one-sided base) = %v, want nil before Complete", err)
		}
		completedBase, err := s.Complete(oneSidedBase)
		if err != nil {
			t.Fatalf("Complete(one-sided base): %v", err)
		}
		assertLKALCode(t, s.ValidateValue(completedBase), "L504", "backoffMaxMs")
	})

	t.Run("unit_schema", func(t *testing.T) {
		s := UnitSchema().Schema()

		explicitBad := parseLKALData(t, `@lkal "0.1"
spec {
  containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 5000
  backoffMaxMs = 1000
}
`)
		assertLKALCode(t, s.ValidateValue(explicitBad), "L504", "spec/backoffMaxMs")

		oneSidedBase := parseLKALData(t, `@lkal "0.1"
spec {
  containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 500000
}
`)
		if err := s.ValidateValue(oneSidedBase); err != nil {
			t.Fatalf("standalone ValidateValue(one-sided base) = %v, want nil before Complete", err)
		}
		completedBase, err := s.Complete(oneSidedBase)
		if err != nil {
			t.Fatalf("Complete(one-sided base): %v", err)
		}
		assertLKALCode(t, s.ValidateValue(completedBase), "L504", "spec/backoffMaxMs")
	})
}

func TestWorkBackoffNonDecreasingMutationControl(t *testing.T) {
	const rule = `non-decreasing "backoff" = ["backoffBaseMs", "backoffMaxMs"]`

	t.Run("workload_schema", func(t *testing.T) {
		raw := string(workloadSchemaBytes)
		if !strings.Contains(raw, rule) {
			t.Fatalf("workload.schema.lkal does not contain %s", rule)
		}
		mutated := strings.Replace(raw, rule, "", 1)
		mutKS, err := resource.CompileKindSchema("workload-mut.schema.lkal", []byte(mutated))
		if err != nil {
			t.Fatalf("CompileKindSchema(mutated): %v", err)
		}
		mutSub, err := compileUnitTemplateSubschema("workload-mut.schema.lkal", []byte(mutated))
		if err != nil {
			t.Fatalf("compileUnitTemplateSubschema(mutated): %v", err)
		}

		badWorkload := parseLKALData(t, `@lkal "0.1"
spec {
  replicas = 1
  template {
    containers "app" { order = 10, image = "img:1" }
    backoffBaseMs = 5000
    backoffMaxMs = 1000
  }
}
`)
		assertLKALCode(t, WorkloadSchema().Schema().ValidateValue(badWorkload), "L504", "spec/template/backoffMaxMs")
		if err := mutKS.Schema().ValidateValue(badWorkload); err != nil {
			t.Fatalf("mutated workload schema unexpectedly rejected violating doc: %v", err)
		}

		oneSidedWorkload := parseLKALData(t, `@lkal "0.1"
spec {
  replicas = 1
  template {
    containers "app" { order = 10, image = "img:1" }
    backoffBaseMs = 500000
  }
}
`)
		completedOrig, err := WorkloadSchema().Schema().Complete(oneSidedWorkload)
		if err != nil {
			t.Fatalf("Complete(orig): %v", err)
		}
		assertLKALCode(t, WorkloadSchema().Schema().ValidateValue(completedOrig), "L504", "spec/template/backoffMaxMs")
		completedMut, err := mutKS.Schema().Complete(oneSidedWorkload)
		if err != nil {
			t.Fatalf("Complete(mut): %v", err)
		}
		if err := mutKS.Schema().ValidateValue(completedMut); err != nil {
			t.Fatalf("mutated workload schema unexpectedly rejected completed one-sided doc: %v", err)
		}

		badTmpl := parseLKALData(t, `@lkal "0.1"
containers "app" { order = 10, image = "img:1" }
backoffBaseMs = 5000
backoffMaxMs = 1000
`)
		assertLKALCode(t, UnitTemplateSchema().ValidateValue(badTmpl), "L504", "backoffMaxMs")
		if err := mutSub.ValidateValue(badTmpl); err != nil {
			t.Fatalf("mutated unit-template subschema unexpectedly rejected violating doc: %v", err)
		}
	})

	t.Run("unit_schema", func(t *testing.T) {
		raw := string(unitSchemaBytes)
		if !strings.Contains(raw, rule) {
			t.Fatalf("unit.schema.lkal does not contain %s", rule)
		}
		mutated := strings.Replace(raw, rule, "", 1)
		mutKS, err := resource.CompileKindSchema("unit-mut.schema.lkal", []byte(mutated))
		if err != nil {
			t.Fatalf("CompileKindSchema(mutated): %v", err)
		}

		badUnit := parseLKALData(t, `@lkal "0.1"
spec {
  containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 5000
  backoffMaxMs = 1000
}
`)
		assertLKALCode(t, UnitSchema().Schema().ValidateValue(badUnit), "L504", "spec/backoffMaxMs")
		if err := mutKS.Schema().ValidateValue(badUnit); err != nil {
			t.Fatalf("mutated unit schema unexpectedly rejected violating doc: %v", err)
		}

		oneSidedUnit := parseLKALData(t, `@lkal "0.1"
spec {
  containers "app" { order = 10, image = "img:1" }
  backoffBaseMs = 500000
}
`)
		completedOrig, err := UnitSchema().Schema().Complete(oneSidedUnit)
		if err != nil {
			t.Fatalf("Complete(orig): %v", err)
		}
		assertLKALCode(t, UnitSchema().Schema().ValidateValue(completedOrig), "L504", "spec/backoffMaxMs")
		completedMut, err := mutKS.Schema().Complete(oneSidedUnit)
		if err != nil {
			t.Fatalf("Complete(mut): %v", err)
		}
		if err := mutKS.Schema().ValidateValue(completedMut); err != nil {
			t.Fatalf("mutated unit schema unexpectedly rejected completed one-sided doc: %v", err)
		}
	})
}

func TestToNodeUnitBoundaryCases(t *testing.T) {
	validSpec := parseLKALData(t, `@lkal "0.1"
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
`)
	if _, err := ToNodeUnit("alpha", "web-0", validSpec); err != nil {
		t.Fatalf("ToNodeUnit(valid): %v", err)
	}

	cases := []struct {
		name     string
		specSrc  string
		wantCode string
	}{
		{
			name: "env_key_1A",
			specSrc: `@lkal "0.1"
containers "app" {
  order = 10
  image = "img:1"
  env { "1A" = "bad" }
}
`,
			wantCode: "L510",
		},
		{
			name: "duplicate_mount_destination",
			specSrc: `@lkal "0.1"
containers "app" {
  order = 10
  image = "img:1"
  mounts "m1" { source = "/host/a", destination = "/same" }
  mounts "m2" { source = "/host/b", destination = "/same" }
}
`,
			wantCode: "L509",
		},
		{
			name: "empty_mount_option",
			specSrc: `@lkal "0.1"
containers "app" {
  order = 10
  image = "img:1"
  mounts "m1" { source = "/host/a", destination = "/data", options = [""] }
}
`,
			wantCode: "L504",
		},
		{
			name: "stopGraceMs_3600001",
			specSrc: `@lkal "0.1"
containers "app" { order = 10, image = "img:1" }
stopGraceMs = 3600001
`,
			wantCode: "L504",
		},
		{
			name: "backoff_base_gt_max_explicit",
			specSrc: `@lkal "0.1"
containers "app" { order = 10, image = "img:1" }
backoffBaseMs = 5000
backoffMaxMs = 1000
`,
			wantCode: "L504",
		},
		{
			name: "backoff_base_one_sided_default_collision",
			specSrc: `@lkal "0.1"
containers "app" { order = 10, image = "img:1" }
backoffBaseMs = 500000
`,
			wantCode: "L504",
		},
		{
			name: "backoff_max_one_sided_default_collision",
			specSrc: `@lkal "0.1"
containers "app" { order = 10, image = "img:1" }
backoffMaxMs = 500
`,
			wantCode: "L504",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := parseLKALData(t, tc.specSrc)
			_, err := ToNodeUnit("alpha", "web-0", spec)
			assertLKALCode(t, err, tc.wantCode, "")
		})
	}
}

func TestMountSchemaBounds(t *testing.T) {
	wrapDoc := func(kind, containerBody string) lkal.Record {
		if kind == "unit" {
			return parseLKALData(t, "@lkal \"0.1\"\nspec {\n  containers \"app\" {\n    order = 10\n    image = \"img:1\"\n"+containerBody+"\n  }\n}\n")
		}
		return parseLKALData(t, "@lkal \"0.1\"\nspec {\n  replicas = 1\n  template {\n    containers \"app\" {\n      order = 10\n      image = \"img:1\"\n"+containerBody+"\n    }\n  }\n}\n")
	}

	buildMounts := func(n int) string {
		var sb strings.Builder
		sb.WriteString("    mounts {\n")
		for i := range n {
			fmt.Fprintf(&sb, "      m%02d { source = \"/srv/d%02d\", destination = \"/data/d%02d\", type = \"bind\" }\n", i, i, i)
		}
		sb.WriteString("    }")
		return sb.String()
	}

	buildOptions := func(n int, dup bool) string {
		items := make([]string, n)
		for i := range n {
			if dup && i == n-1 {
				items[i] = fmt.Sprintf("\"opt%02d\"", 0)
			} else {
				items[i] = fmt.Sprintf("\"opt%02d\"", i)
			}
		}
		return fmt.Sprintf("    mounts \"m\" { source = \"/srv/a\", destination = \"/data\", options = [%s] }", strings.Join(items, ", "))
	}

	schemas := []struct {
		kind string
		s    *resource.KindSchema
	}{
		{"unit", UnitSchema()},
		{"workload", WorkloadSchema()},
	}

	for _, sc := range schemas {
		t.Run(sc.kind, func(t *testing.T) {
			validCases := []struct {
				name string
				body string
			}{
				{
					name: "bind_default_type",
					body: `    mounts "m" { source = "/srv/a", destination = "/data" }`,
				},
				{
					name: "bind_explicit",
					body: `    mounts "m" { source = "/srv/a", destination = "/data", type = "bind", options = ["ro", "noexec"] }`,
				},
				{
					name: "tmpfs_explicit",
					body: `    mounts "m" { source = "tmpfs", destination = "/cache", type = "tmpfs", options = ["size=1048576", "mode=0755"] }`,
				},
				{
					name: "max_32_mounts",
					body: buildMounts(32),
				},
				{
					name: "max_16_unique_options",
					body: buildOptions(16, false),
				},
				{
					name: "max_4096_path_and_64_option",
					body: fmt.Sprintf("    mounts \"m\" { source = %q, destination = %q, options = [%q] }",
						"/"+strings.Repeat("a", 4095), "/"+strings.Repeat("b", 4095), strings.Repeat("x", 64)),
				},
			}
			for _, tc := range validCases {
				t.Run("valid/"+tc.name, func(t *testing.T) {
					doc := wrapDoc(sc.kind, tc.body)
					comp, err := sc.s.Schema().Complete(doc)
					if err != nil {
						t.Fatalf("Complete failed: %v", err)
					}
					if err := sc.s.Schema().ValidateValue(comp); err != nil {
						t.Fatalf("ValidateValue failed: %v", err)
					}
				})
			}

			invalidCases := []struct {
				name string
				body string
			}{
				{name: "type_proc", body: `    mounts "m" { source = "proc", destination = "/p", type = "proc" }`},
				{name: "type_sysfs", body: `    mounts "m" { source = "sysfs", destination = "/s", type = "sysfs" }`},
				{name: "type_devtmpfs", body: `    mounts "m" { source = "devtmpfs", destination = "/d", type = "devtmpfs" }`},
				{name: "type_cgroup2", body: `    mounts "m" { source = "cgroup2", destination = "/c", type = "cgroup2" }`},
				{name: "type_overlay", body: `    mounts "m" { source = "overlay", destination = "/o", type = "overlay" }`},
				{name: "type_none", body: `    mounts "m" { source = "/srv/a", destination = "/n", type = "none" }`},
				{name: "type_nfs", body: `    mounts "m" { source = "host:/exp", destination = "/n", type = "nfs" }`},
				{name: "mounts_0_entries", body: `    mounts {}`},
				{name: "mounts_33_entries", body: buildMounts(33)},
				{name: "options_17_items", body: buildOptions(17, false)},
				{name: "options_duplicate", body: buildOptions(3, true)},
				{name: "option_65_bytes", body: fmt.Sprintf("    mounts \"m\" { source = \"/srv/a\", destination = \"/data\", options = [%q] }", strings.Repeat("x", 65))},
				{name: "source_4097_bytes", body: fmt.Sprintf("    mounts \"m\" { source = %q, destination = \"/data\" }", "/"+strings.Repeat("a", 4096))},
				{name: "destination_4097_bytes", body: fmt.Sprintf("    mounts \"m\" { source = \"/srv/a\", destination = %q }", "/"+strings.Repeat("b", 4096))},
			}
			for _, tc := range invalidCases {
				t.Run("invalid/"+tc.name, func(t *testing.T) {
					doc := wrapDoc(sc.kind, tc.body)
					comp, err := sc.s.Schema().Complete(doc)
					if err != nil {
						return
					}
					if err := sc.s.Schema().ValidateValue(comp); err == nil {
						t.Fatalf("expected schema rejection for %s, got nil", tc.name)
					}
				})
			}
		})
	}
}
