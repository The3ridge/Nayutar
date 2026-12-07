package work

import (
	"errors"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
)

func TestCompileUnitTemplateSubschemaVersionPropagationAndDefs(t *testing.T) {
	const v03Workload = `@lkal "0.1"
lkal-schema = "0.3"

def "backoff-ms" {
  type = .int
  min = 100
  max = 3600000
}

def "unit-template" {
  type = .record
  discriminator = "mode"
  field "mode" { type = .enum, required = true, values = [.standard, .isolated] }
  field "backoffBaseMs" { use = &def/backoff-ms, default = 1000 }
  field "backoffMaxMs" { use = &def/backoff-ms, default = 300000 }
  non-decreasing "backoff" = ["backoffBaseMs", "backoffMaxMs"]
  variant "standard" {}
  variant "isolated" {
    field "runtime" { type = .string, required = true, min-length = 1 }
  }
}

root {
  field "spec" {
    type = .record
    field "template" { use = &def/unit-template }
  }
}
`
	sub, err := compileUnitTemplateSubschema("workload-v03.schema.lkal", []byte(v03Workload))
	if err != nil {
		t.Fatalf("compileUnitTemplateSubschema(v03): %v", err)
	}

	validate := func(doc string) error {
		f, perr := lkal.Parse("tmpl.lkal", []byte(doc))
		if perr != nil {
			t.Fatalf("lkal.Parse: %v", perr)
		}
		return sub.ValidateValue(f.Data())
	}
	assertCode := func(err error, want string) {
		t.Helper()
		var el *lkal.ErrorList
		if !errors.As(err, &el) || len(el.Errors) == 0 || !strings.Contains(el.Errors[0].Code, want) {
			t.Fatalf("got err = %v, want LKAL error code %s", err, want)
		}
	}

	if err := validate("@lkal \"0.1\"\nmode = .isolated\nruntime = \"kata\"\nbackoffBaseMs = 500\nbackoffMaxMs = 1000\n"); err != nil {
		t.Fatalf("ValidateValue(valid): %v", err)
	}
	assertCode(validate("@lkal \"0.1\"\nmode = .standard\nbackoffBaseMs = 5000\nbackoffMaxMs = 1000\n"), "L504")
	assertCode(validate("@lkal \"0.1\"\nmode = .isolated\n"), "L502")
	assertCode(validate("@lkal \"0.1\"\nmode = .standard\nruntime = \"kata\"\n"), "L503")

	const v03WithDocVersion = `@lkal "0.1"
lkal-schema = "0.3"
version = "9.9.9"

def "unit-template" {
  type = .record
  field "backoffBaseMs" { type = .int, min = 100 }
  field "backoffMaxMs" { type = .int, min = 100 }
  non-decreasing "backoff" = ["backoffBaseMs", "backoffMaxMs"]
}

root {
  field "spec" {
    type = .record
    field "template" { use = &def/unit-template }
  }
}
`
	subDocVer, err := compileUnitTemplateSubschema("workload-v03-docver.schema.lkal", []byte(v03WithDocVersion))
	if err != nil {
		t.Fatalf("compileUnitTemplateSubschema(v03 with document version): %v", err)
	}
	badDoc, err := lkal.Parse("tmpl.lkal", []byte("@lkal \"0.1\"\nbackoffBaseMs = 5000\nbackoffMaxMs = 1000\n"))
	if err != nil {
		t.Fatalf("lkal.Parse: %v", err)
	}
	assertCode(subDocVer.ValidateValue(badDoc.Data()), "L504")

	const v02Workload = `@lkal "0.1"
lkal-schema = "0.2"

def "mount" { type = .record }
def "container-spec" { type = .record }
def "unit-template" {
  type = .record
  field "restart" { type = .string, default = "onFailure" }
}

root {
  field "spec" {
    type = .record
    field "template" { use = &def/unit-template }
  }
}
`
	sub02, err := compileUnitTemplateSubschema("workload-v02.schema.lkal", []byte(v02Workload))
	if err != nil {
		t.Fatalf("compileUnitTemplateSubschema(v02): %v", err)
	}
	completed02, err := sub02.Complete(lkal.Record{})
	if err != nil {
		t.Fatalf("sub02.Complete: %v", err)
	}
	if err := sub02.ValidateValue(completed02); err != nil {
		t.Fatalf("sub02.ValidateValue(completed): %v", err)
	}
	unknown02, err := lkal.Parse("tmpl.lkal", []byte("@lkal \"0.1\"\nextra = 1\n"))
	if err != nil {
		t.Fatalf("lkal.Parse: %v", err)
	}
	assertCode(sub02.ValidateValue(unknown02.Data()), "L503")

	const v02WithV03Keyword = `@lkal "0.1"
lkal-schema = "0.2"

def "unit-template" {
  type = .record
  discriminator = "mode"
  field "mode" { type = .enum, required = true, values = [.standard, .isolated] }
  variant "standard" {}
  variant "isolated" {
    field "runtime" { type = .string, required = true }
  }
}

root {
  field "spec" {
    type = .record
    field "template" { use = &def/unit-template }
  }
}
`
	if _, err := compileUnitTemplateSubschema("workload-v02-with-v03-kw.schema.lkal", []byte(v02WithV03Keyword)); err == nil {
		t.Fatal("compileUnitTemplateSubschema(v02 with discriminator/variant) succeeded, want compile-time rejection")
	}
}
