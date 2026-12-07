package resource

import (
	"errors"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
)

func parseRecord(t *testing.T, src string) lkal.Record {
	t.Helper()
	f, err := lkal.Parse("doc.lkal", []byte(src))
	if err != nil {
		t.Fatalf("lkal.Parse: %v", err)
	}
	return f.Data()
}

func assertMalformedCode(t *testing.T, err error, wantCode string) {
	t.Helper()
	var ee *envelope.Error
	if !errors.As(err, &ee) || ee.Kind != envelope.ErrMalformed || !strings.Contains(ee.Detail, wantCode) {
		t.Fatalf("got err = %v, want envelope.ErrMalformed containing %s", err, wantCode)
	}
}

func TestKindSchemaVersionPropagationV03AndV02(t *testing.T) {
	const v03Schema = `@lkal "0.1"
lkal-schema = "0.3"

def "range" {
  type = .record
  field "min" { type = .int, min = 0 }
  field "max" { type = .int, min = 0 }
  non-decreasing "bounds" = ["min", "max"]
}

def "peer" {
  type = .record
  field "tenant" { type = .string, min-length = 1 }
  field "cidr" { type = .string, min-length = 1 }
  at-least-one "target" = ["tenant", "cidr"]
  at-most-one "target" = ["tenant", "cidr"]
}

def "sharing" {
  type = .record
  discriminator = "mode"
  field "mode" { type = .enum, required = true, values = [.exclusive, .time-sliced] }
  variant "exclusive" {}
  variant "time-sliced" {
    field "maxClients" { type = .int, required = true, min = 2 }
  }
}

root {
  field "meta" {
    type = .record
    open = true
    field "name" { type = .string, max-length = 32 }
    field "tagA" { type = .string, min-length = 1 }
    field "tagB" { type = .string, min-length = 1 }
    at-most-one "tag" = ["tagA", "tagB"]
  }
  field "spec" {
    type = .record
    field "range" { use = &def/range }
    field "peer" { use = &def/peer }
    field "sharing" { use = &def/sharing }
    field "secret" { type = .ref, targets = [&secret] }
  }
  field "status" {
    type = .record
    discriminator = "phase"
    field "phase" { type = .enum, required = true, values = [.idle, .active] }
    variant "idle" {}
    variant "active" {
      field "workers" { type = .int, required = true, min = 1 }
    }
  }
}
`
	ks, err := CompileKindSchema("v03.schema.lkal", []byte(v03Schema))
	if err != nil {
		t.Fatalf("CompileKindSchema(v03): %v", err)
	}

	validDoc := parseRecord(t, `@lkal "0.1"
meta {
  name = "ok"
  tagA = "alpha"
}
spec {
  range { min = 10, max = 20 }
  peer { tenant = "acme" }
  sharing { mode = .time-sliced, maxClients = 4 }
  secret = &secret/s1
}
status {
  phase = .active
  workers = 2
}
`)
	if err := ks.validateMeta(validDoc); err != nil {
		t.Fatalf("validateMeta(valid): %v", err)
	}
	if err := ks.validateSpec(validDoc); err != nil {
		t.Fatalf("validateSpec(valid): %v", err)
	}
	if err := ks.validateStatus(validDoc); err != nil {
		t.Fatalf("validateStatus(valid): %v", err)
	}

	assertMalformedCode(t, ks.validateMeta(parseRecord(t, `@lkal "0.1"
meta {
  name = "ok"
  tagA = "alpha"
  tagB = "beta"
}
`)), "L511")

	assertMalformedCode(t, ks.validateSpec(parseRecord(t, `@lkal "0.1"
spec {
  range { min = 30, max = 10 }
}
`)), "L504")

	assertMalformedCode(t, ks.validateSpec(parseRecord(t, `@lkal "0.1"
spec {
  peer { tenant = "acme", cidr = "10.0.0.0/8" }
}
`)), "L511")

	assertMalformedCode(t, ks.validateSpec(parseRecord(t, `@lkal "0.1"
spec {
  peer {}
}
`)), "L502")

	assertMalformedCode(t, ks.validateSpec(parseRecord(t, `@lkal "0.1"
spec {
  sharing { mode = .time-sliced }
}
`)), "L502")

	assertMalformedCode(t, ks.validateSpec(parseRecord(t, `@lkal "0.1"
spec {
  sharing { mode = .exclusive, maxClients = 4 }
}
`)), "L503")

	assertMalformedCode(t, ks.validateStatus(parseRecord(t, `@lkal "0.1"
status {
  phase = .active
}
`)), "L502")

	assertMalformedCode(t, ks.validateStatus(parseRecord(t, `@lkal "0.1"
status {
  phase = .idle
  workers = 1
}
`)), "L503")

	const v03WithDocVersion = `@lkal "0.1"
lkal-schema = "0.3"
version = "9.9.9"
root {
  field "spec" {
    type = .record
    field "min" { type = .int }
    field "max" { type = .int }
    non-decreasing "bounds" = ["min", "max"]
  }
}
`
	ksDocVer, err := CompileKindSchema("v03-doc-version.schema.lkal", []byte(v03WithDocVersion))
	if err != nil {
		t.Fatalf("CompileKindSchema(v03 with document version): %v", err)
	}
	assertMalformedCode(t, ksDocVer.validateSpec(parseRecord(t, `@lkal "0.1"
spec { min = 5, max = 1 }
`)), "L504")

	const v02Schema = `@lkal "0.1"
lkal-schema = "0.2"
root {
  field "meta" {
    type = .record
    open = true
    field "name" { type = .string, max-length = 8 }
  }
  field "spec" {
    type = .record
    field "count" { type = .int, default = 1 }
  }
  field "status" {
    type = .record
    field "ready" { type = .bool }
  }
}
`
	ks02, err := CompileKindSchema("v02.schema.lkal", []byte(v02Schema))
	if err != nil {
		t.Fatalf("CompileKindSchema(v02): %v", err)
	}
	if err := ks02.validateMeta(parseRecord(t, `@lkal "0.1"
meta { name = "ok" }
`)); err != nil {
		t.Fatalf("v02 validateMeta(valid): %v", err)
	}
	assertMalformedCode(t, ks02.validateMeta(parseRecord(t, `@lkal "0.1"
meta { name = "too-long-name" }
`)), "L504")
	completed02, err := ks02.completeCandidate(parseRecord(t, `@lkal "0.1"
spec {}
`))
	if err != nil {
		t.Fatalf("v02 completeCandidate: %v", err)
	}
	if err := ks02.validateSpec(completed02); err != nil {
		t.Fatalf("v02 validateSpec(completed): %v", err)
	}
	if err := ks02.validateStatus(parseRecord(t, `@lkal "0.1"
status { ready = true, observedGeneration = 1 }
`)); err != nil {
		t.Fatalf("v02 validateStatus(valid): %v", err)
	}

	const v02WithV03Keyword = `@lkal "0.1"
lkal-schema = "0.2"
def "range" {
  type = .record
  field "min" { type = .int }
  field "max" { type = .int }
  non-decreasing "bounds" = ["min", "max"]
}
root {
  field "spec" {
    type = .record
    field "range" { use = &def/range }
  }
}
`
	if _, err := CompileKindSchema("v02-with-v03-kw.schema.lkal", []byte(v02WithV03Keyword)); err == nil {
		t.Fatal("CompileKindSchema(v02 with non-decreasing) succeeded, want compile-time rejection")
	}

	v03File, err := lkal.Parse("v03.schema.lkal", []byte(v03Schema))
	if err != nil {
		t.Fatalf("lkal.Parse(v03): %v", err)
	}
	v03Data := v03File.Data()
	v03Defs, _ := collectSchemaDefs(v03Data)
	v03Root, _ := findRecordField(v03Data, "root")
	v03Fields, _ := findRecordField(v03Root, "field")
	v03Meta, _ := findRecordField(v03Fields, "meta")
	v03Spec, _ := findRecordField(v03Fields, "spec")
	v03Status, _ := findRecordField(v03Fields, "status")
	if _, err := buildMetaSubschema("0.2", v03Data, v03Meta); err == nil {
		t.Fatal("buildMetaSubschema(0.2) accepted 0.3 keyword, want compile-time rejection")
	}
	if _, err := buildSpecSubschema("0.2", v03Data, true, v03Spec); err == nil {
		t.Fatal("buildSpecSubschema(0.2) accepted 0.3 keyword, want compile-time rejection")
	}
	if _, err := buildStatusSubschema("0.2", v03Data, v03Defs, v03Status); err == nil {
		t.Fatal("buildStatusSubschema(0.2) accepted 0.3 keyword, want compile-time rejection")
	}
}

func TestKindSchemaVariantTraversalCycles(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "cycle via direct variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
def "node" {
  type = .record
  discriminator = "kind"
  field "kind" { type = .enum, required = true, values = [.leaf, .branch] }
  variant "leaf" {}
  variant "branch" {
    field "child" { use = &def/node }
  }
}
root {
  field "spec" { use = &def/node }
}
`,
		},
		{
			name: "cycle via nested variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
def "node" {
  type = .record
  discriminator = "kind"
  field "kind" { type = .enum, required = true, values = [.leaf, .branch] }
  variant "leaf" {}
  variant "branch" {
    discriminator = "sub"
    field "sub" { type = .enum, required = true, values = [.end, .rec] }
    variant "end" {}
    variant "rec" {
      field "child" { use = &def/node }
    }
  }
}
root {
  field "spec" { use = &def/node }
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileKindSchema(tc.name+".schema.lkal", []byte(tc.src))
			if err == nil || !strings.Contains(err.Error(), "recursive schema definition") {
				t.Fatalf("CompileKindSchema = %v, want recursive schema definition error", err)
			}
		})
	}
}

func TestKindSchemaVariantTraversalOrderedSets(t *testing.T) {
	badCases := []struct {
		name    string
		src     string
		wantSub string
	}{
		{
			name: "unique-by order missing field inside variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "mode"
    field "mode" { type = .enum, required = true, values = [.a, .b] }
    variant "a" {
      field "items" {
        type = .map
        unique-by = ["order"]
        value {
          type = .record
          open = true
        }
      }
    }
    variant "b" {}
  }
}
`,
			wantSub: `must explicitly declare field "order"`,
		},
		{
			name: "order field without unique-by inside nested variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "mode"
    field "mode" { type = .enum, required = true, values = [.a, .b] }
    variant "a" {
      discriminator = "sub"
      field "sub" { type = .enum, required = true, values = [.s1, .s2] }
      variant "s1" {
        field "items" {
          type = .map
          value {
            type = .record
            field "order" { type = .int, required = true }
          }
        }
      }
      variant "s2" {}
    }
    variant "b" {}
  }
}
`,
			wantSub: `without unique-by = ["order"]`,
		},
		{
			name: "map value declares order field inside variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    field "items" {
      type = .map
      value {
        type = .record
        discriminator = "kind"
        field "kind" { type = .enum, required = true, values = [.a, .b] }
        variant "a" {
          field "order" { type = .int, required = true }
        }
        variant "b" {}
      }
    }
  }
}
`,
			wantSub: `cannot declare field "order"`,
		},
		{
			name: "map value declares order field inside nested variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    field "items" {
      type = .map
      value {
        type = .record
        discriminator = "kind"
        field "kind" { type = .enum, required = true, values = [.a, .b] }
        variant "a" {
          discriminator = "sub"
          field "sub" { type = .enum, required = true, values = [.x, .y] }
          variant "x" {
            field "order" { type = .int, required = true }
          }
          variant "y" {}
        }
        variant "b" {}
      }
    }
  }
}
`,
			wantSub: `cannot declare field "order"`,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileKindSchema(tc.name+".schema.lkal", []byte(tc.src))
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("CompileKindSchema = %v, want error containing %q", err, tc.wantSub)
			}
		})
	}

	const validOrderedInVariant = `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "mode"
    field "mode" { type = .enum, required = true, values = [.a, .b] }
    variant "a" {
      field "items" {
        type = .map
        unique-by = ["order"]
        value {
          type = .record
          field "order" { type = .int, required = true }
          field "name" { type = .string, required = true }
        }
      }
    }
    variant "b" {}
  }
}
`
	ks, err := CompileKindSchema("valid-ordered-variant.schema.lkal", []byte(validOrderedInVariant))
	if err != nil {
		t.Fatalf("CompileKindSchema(valid ordered set in variant): %v", err)
	}
	assertMalformedCode(t, ks.validateSpec(parseRecord(t, `@lkal "0.1"
spec {
  mode = .a
  items {
    x { order = 10, name = "first" }
    y { order = 10, name = "second" }
  }
}
`)), "L509")
}

func TestKindSchemaVariantTraversalDisallowedInMetaAndStatus(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		wantSub string
	}{
		{
			name: "ref inside status variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "status" {
    type = .record
    discriminator = "phase"
    field "phase" { type = .enum, required = true, values = [.a, .b] }
    variant "a" {
      field "owner" { type = .ref, targets = [&workload] }
    }
    variant "b" {}
  }
}
`,
			wantSub: ".ref type is only allowed under spec",
		},
		{
			name: "default inside nested status variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "status" {
    type = .record
    discriminator = "phase"
    field "phase" { type = .enum, required = true, values = [.a, .b] }
    variant "a" {
      discriminator = "sub"
      field "sub" { type = .enum, required = true, values = [.x, .y] }
      variant "x" {
        field "retries" { type = .int, default = 1 }
      }
      variant "y" {}
    }
    variant "b" {}
  }
}
`,
			wantSub: "default is only allowed under spec",
		},
		{
			name: "ref inside meta variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "meta" {
    type = .record
    open = true
    discriminator = "tier"
    field "tier" { type = .enum, required = true, values = [.a, .b] }
    variant "a" {
      field "ref" { type = .ref, targets = [&secret] }
    }
    variant "b" {}
  }
}
`,
			wantSub: ".ref type is only allowed under spec",
		},
		{
			name: "default inside meta variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "meta" {
    type = .record
    open = true
    discriminator = "tier"
    field "tier" { type = .enum, required = true, values = [.a, .b] }
    variant "a" {
      field "tag" { type = .string, default = "x" }
    }
    variant "b" {}
  }
}
`,
			wantSub: "default is only allowed under spec",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileKindSchema(tc.name+".schema.lkal", []byte(tc.src))
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("CompileKindSchema = %v, want error containing %q", err, tc.wantSub)
			}
		})
	}
}

func TestKindSchemaVariantRefRejection(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "direct ref in variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "mode"
    field "mode" { type = .enum, required = true, values = [.a, .b] }
    variant "a" {
      field "secret" { type = .ref, targets = [&secret] }
    }
    variant "b" {}
  }
}
`,
		},
		{
			name: "ref in nested variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "mode"
    field "mode" { type = .enum, required = true, values = [.a, .b] }
    variant "a" {
      discriminator = "sub"
      field "sub" { type = .enum, required = true, values = [.x, .y] }
      variant "x" {
        field "secret" { type = .ref, targets = [&secret] }
      }
      variant "y" {}
    }
    variant "b" {}
  }
}
`,
		},
		{
			name: "ref nested in record inside variant with sibling any",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "mode"
    field "mode" { type = .enum, required = true, values = [.a, .b] }
    variant "a" {
      field "cfg" {
        type = .record
        field "r" { type = .ref, targets = [&secret] }
      }
    }
    variant "b" {
      field "cfg" { type = .any }
    }
  }
}
`,
		},
		{
			name: "ref via def inside variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
def "secret-ref" {
  type = .ref
  targets = [&secret]
}
root {
  field "spec" {
    type = .record
    discriminator = "mode"
    field "mode" { type = .enum, required = true, values = [.a, .b] }
    variant "a" {
      field "secret" { use = &def/secret-ref }
    }
    variant "b" {}
  }
}
`,
		},
		{
			name: "union ref inside variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "mode"
    field "mode" { type = .enum, required = true, values = [.a, .b] }
    variant "a" {
      field "src" { types = [.string, .ref], targets = [&secret] }
    }
    variant "b" {}
  }
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileKindSchema(tc.name+".schema.lkal", []byte(tc.src))
			if !errors.Is(err, ErrVariantRefNotSupported) {
				t.Fatalf("CompileKindSchema = %v, want ErrVariantRefNotSupported", err)
			}
		})
	}

	const mainBodyRefWithVariant = `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "mode"
    field "mode" { type = .enum, required = true, values = [.a, .b] }
    field "secret" { type = .ref, targets = [&secret] }
    variant "a" { field "x" { type = .int } }
    variant "b" {}
  }
}
`
	ks, err := CompileKindSchema("main-ref-variant.schema.lkal", []byte(mainBodyRefWithVariant))
	if err != nil {
		t.Fatalf("CompileKindSchema(main body ref + variant): %v", err)
	}
	if len(ks.RefRules()) != 1 || strings.Join(ks.RefRules()[0].Path, "/") != "spec/secret" {
		t.Fatalf("RefRules() = %+v, want [spec/secret]", ks.RefRules())
	}
}

func TestStripRefTargetsWalksVariants(t *testing.T) {
	f, err := lkal.Parse("strip.schema.lkal", []byte(`@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "mode"
    field "mode" { type = .enum, required = true, values = [.a, .b] }
    field "a" { type = .int }
    field "b" { type = .int }
    non-decreasing "ord" = ["a", "b"]
    variant "a" {
      field "r1" { type = .ref, targets = [&secret] }
      discriminator = "sub"
      field "sub" { type = .enum, required = true, values = [.x, .y] }
      variant "x" {
        field "r2" { type = .ref, targets = [&configmap] }
      }
      variant "y" {}
    }
    variant "b" {}
  }
}
`))
	if err != nil {
		t.Fatalf("lkal.Parse: %v", err)
	}
	rootRec, _ := findRecordField(f.Data(), "root")
	fieldsRec, _ := findRecordField(rootRec, "field")
	specRec, _ := findRecordField(fieldsRec, "spec")

	stripped := stripRefTargets(specRec)
	if !hasFieldKey(stripped, "discriminator") || !hasFieldKey(stripped, "non-decreasing") {
		t.Fatalf("stripRefTargets dropped 0.3 keywords from record")
	}
	variantsRec, ok := findRecordField(stripped, "variant")
	if !ok {
		t.Fatal("stripRefTargets dropped variant block")
	}
	varA, _ := findRecordField(variantsRec, "a")
	varAFields, _ := findRecordField(varA, "field")
	r1, _ := findRecordField(varAFields, "r1")
	if hasFieldKey(r1, "targets") {
		t.Fatal("stripRefTargets did not strip targets from variant a field r1")
	}
	subVariants, _ := findRecordField(varA, "variant")
	varX, _ := findRecordField(subVariants, "x")
	varXFields, _ := findRecordField(varX, "field")
	r2, _ := findRecordField(varXFields, "r2")
	if hasFieldKey(r2, "targets") {
		t.Fatal("stripRefTargets did not strip targets from nested variant x field r2")
	}
}

func TestKindSchemaRootConstraintRejections(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "root at-least-one cross-section",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" { type = .record }
  field "status" { type = .record }
  at-least-one "either" = ["spec", "status"]
}
`,
		},
		{
			name: "root at-most-one cross-section",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" { type = .record }
  field "status" { type = .record }
  at-most-one "only" = ["spec", "status"]
}
`,
		},
		{
			name: "root non-decreasing",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "a" { type = .int }
  field "b" { type = .int }
  non-decreasing "ord" = ["a", "b"]
}
`,
		},
		{
			name: "root discriminator and variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  discriminator = "mode"
  field "mode" { type = .enum, required = true, values = [.a, .b] }
  variant "a" {}
  variant "b" {}
}
`,
		},
		{
			name: "root key-ref cross-section",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    field "items" {
      type = .map
      value { type = .string }
    }
  }
  field "status" {
    type = .record
    field "active" { type = .string }
  }
  key-ref "active-item" { from = "status/active", to = "spec/items" }
}
`,
		},
		{
			name: "root key-ref within spec",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    field "items" {
      type = .map
      value { type = .string }
    }
    field "active" { type = .string }
  }
  key-ref "active-item" { from = "spec/active", to = "spec/items" }
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileKindSchema(tc.name+".schema.lkal", []byte(tc.src))
			if !errors.Is(err, ErrRootConstraintNotSupported) {
				t.Fatalf("CompileKindSchema = %v, want ErrRootConstraintNotSupported", err)
			}
		})
	}
}

func TestKindSchemaRecordDefaultRejections(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "spec itself has record default",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    default {}
    field "x" { type = .int }
  }
}
`,
		},
		{
			name: "nested record field default",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    field "retry" {
      type = .record
      default { attempts = 3 }
      field "attempts" { type = .int }
    }
  }
}
`,
		},
		{
			name: "record default inside variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "mode"
    field "mode" { type = .enum, required = true, values = [.a, .b] }
    variant "a" {
      field "cfg" {
        type = .record
        default { x = 1 }
        field "x" { type = .int }
      }
    }
    variant "b" {}
  }
}
`,
		},
		{
			name: "record default on field using def",
			src: `@lkal "0.1"
lkal-schema = "0.3"
def "cfg" {
  type = .record
  field "x" { type = .int }
}
root {
  field "spec" {
    type = .record
    field "cfg" {
      use = &def/cfg
      default { x = 1 }
    }
  }
}
`,
		},
		{
			name: "any field with record default",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    field "cfg" {
      type = .any
      default { x = 1 }
    }
  }
}
`,
		},
		{
			name: "record default on field inside def",
			src: `@lkal "0.1"
lkal-schema = "0.3"
def "outer" {
  type = .record
  field "inner" {
    type = .record
    default { x = 1 }
    field "x" { type = .int }
  }
}
root {
  field "spec" {
    type = .record
    field "cfg" {
      use = &def/outer
    }
  }
}
`,
		},
		{
			name: "record default inside map value",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    field "items" {
      type = .map
      value {
        type = .record
        field "sub" {
          type = .record
          default {}
        }
      }
    }
  }
}
`,
		},
		{
			name: "map default with entries",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    field "a" { type = .int }
    field "m" { type = .map, value { type = .int }, default { k = 1 } }
  }
}
`,
		},
		{
			name: "map default with entries and min-entries",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    field "a" { type = .int }
    field "m" { type = .map, value { type = .int }, default { k = 1 }, min-entries = 1 }
  }
}
`,
		},
		{
			name: "empty map default",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    field "m" { type = .map, value { type = .int }, default {} }
  }
}
`,
		},
		{
			name: "spec itself has map default",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .map
    value { type = .int }
    default { k = 1 }
  }
}
`,
		},
		{
			name: "map default inside variant",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "mode"
    field "mode" { type = .enum, required = true, values = [.a, .b] }
    variant "a" {
      field "m" { type = .map, value { type = .int }, default { k = 1 } }
    }
    variant "b" {}
  }
}
`,
		},
		{
			name: "map default inside map value",
			src: `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    field "items" {
      type = .map
      value {
        type = .record
        field "m" {
          type = .map
          value { type = .int }
          default { k = 1 }
        }
      }
    }
  }
}
`,
		},
		{
			name: "map default on field using def",
			src: `@lkal "0.1"
lkal-schema = "0.3"
def "int-map" {
  type = .map
  value { type = .int }
}
root {
  field "spec" {
    type = .record
    field "m" {
      use = &def/int-map
      default { k = 1 }
    }
  }
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileKindSchema(tc.name+".schema.lkal", []byte(tc.src))
			if !errors.Is(err, ErrRecordDefaultNotSupported) {
				t.Fatalf("CompileKindSchema = %v, want ErrRecordDefaultNotSupported", err)
			}
		})
	}

	unionCases := []struct {
		name string
		rec  lkal.Record
	}{
		{
			name: "union with map default",
			rec: lkal.Record{Fields: []lkal.Field{
				{Key: "types", Value: lkal.List{lkal.Enum("int"), lkal.Enum("map")}},
				{Key: "default", Value: lkal.Record{Fields: []lkal.Field{{Key: "k", Value: lkal.Int(1)}}}},
			}},
		},
		{
			name: "union with map and scalar default",
			rec: lkal.Record{Fields: []lkal.Field{
				{Key: "types", Value: lkal.List{lkal.Enum("int"), lkal.Enum("map")}},
				{Key: "default", Value: lkal.Int(1)},
			}},
		},
		{
			name: "union with record default",
			rec: lkal.Record{Fields: []lkal.Field{
				{Key: "types", Value: lkal.List{lkal.Enum("int"), lkal.Enum("record")}},
				{Key: "default", Value: lkal.Int(1)},
			}},
		},
		{
			name: "map default inside list items",
			rec: lkal.Record{Fields: []lkal.Field{
				{Key: "type", Value: lkal.Enum("list")},
				{Key: "items", Value: lkal.Record{Fields: []lkal.Field{
					{Key: "type", Value: lkal.Enum("map")},
					{Key: "default", Value: lkal.Record{Fields: []lkal.Field{{Key: "k", Value: lkal.Int(1)}}}},
				}}},
			}},
		},
	}
	for _, tc := range unionCases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkNoRecordDefaults(tc.rec, nil, "spec/m")
			if !errors.Is(err, ErrRecordDefaultNotSupported) {
				t.Fatalf("checkNoRecordDefaults = %v, want ErrRecordDefaultNotSupported", err)
			}
		})
	}

	const scalarDefaultsAllowed = `@lkal "0.1"
lkal-schema = "0.3"
root {
  field "spec" {
    type = .record
    discriminator = "mode"
    field "mode" { type = .enum, required = true, values = [.a, .b] }
    field "replicas" { type = .int, default = 1 }
    variant "a" {
      field "timeout" { type = .int, default = 30 }
    }
    variant "b" {}
  }
}
`
	if _, err := CompileKindSchema("scalar-defaults.schema.lkal", []byte(scalarDefaultsAllowed)); err != nil {
		t.Fatalf("CompileKindSchema(scalar defaults): %v", err)
	}
}

func WithScanSpecValidationDisabled(body func()) {
	prev := scanSpecValidator
	scanSpecValidator = func(*KindSchema, lkal.Record) []scanIssue { return nil }
	defer func() { scanSpecValidator = prev }()
	body()
}
