package work_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func parseLKALRecord(t *testing.T, src string) lkal.Record {
	t.Helper()
	f, err := lkal.Parse("test.lkal", []byte(src))
	if err != nil {
		t.Fatalf("parse LKAL: %v", err)
	}
	return f.Data()
}

type validationPathCarrier interface {
	ValidationPath() string
}

func TestAdmissionUnitSpecValid(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "no devices or placement",
			src: `@lkal "0.1"
containers {
  app {
    order = 10
    image = "busybox:latest"
  }
}
`,
		},
		{
			name: "timeSliced containers equal to maxClients",
			src: `@lkal "0.1"
containers {
  a {
    order = 10
    image = "busybox:latest"
  }
  b {
    order = 20
    image = "busybox:latest"
  }
}
devices {
  gpu {
    class = "gpu-h100"
    timeSliced {
      maxClients = 2
      containers = ["a", "b"]
    }
  }
}
`,
		},
		{
			name: "timeSliced containers fewer than maxClients",
			src: `@lkal "0.1"
containers {
  a {
    order = 10
    image = "busybox:latest"
  }
}
devices {
  gpu {
    class = "gpu-h100"
    timeSliced {
      maxClients = 4
      containers = ["a"]
    }
  }
}
`,
		},
		{
			name: "placement devices forNode matches placement node",
			src: `@lkal "0.1"
containers {
  a {
    order = 10
    image = "busybox:latest"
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
      forNode = "node-1"
      forRequest {
        class = "gpu-h100"
        container = "a"
      }
      ids = ["gpu-0"]
    }
  }
}
`,
		},
		{
			name: "orphan placement devices with matching forNode allowed at admission",
			src: `@lkal "0.1"
containers {
  a {
    order = 10
    image = "busybox:latest"
  }
}
placement {
  node = "node-1"
  epoch = 1
  devices {
    old-gpu {
      forNode = "node-1"
      forRequest {
        class = "gpu-h100"
        container = "a"
      }
      ids = ["gpu-0"]
    }
  }
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := parseLKALRecord(t, tc.src)
			if err := work.ValidateUnitSpec(spec); err != nil {
				t.Fatalf("ValidateUnitSpec unexpected error: %v", err)
			}
		})
	}
}

func TestAdmissionUnitSpecRejectsTimeSlicedExceedingMaxClients(t *testing.T) {
	spec := parseLKALRecord(t, `@lkal "0.1"
containers {
  a {
    order = 10
    image = "busybox:latest"
  }
  b {
    order = 20
    image = "busybox:latest"
  }
  c {
    order = 30
    image = "busybox:latest"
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
`)
	err := work.ValidateUnitSpec(spec)
	if !errors.Is(err, work.ErrInvalidDeviceSpec) {
		t.Fatalf("ValidateUnitSpec error = %v, want ErrInvalidDeviceSpec", err)
	}
	var pc validationPathCarrier
	if !errors.As(err, &pc) || pc.ValidationPath() != "spec/devices/gpu/timeSliced/containers" {
		t.Fatalf("validation path = %q, want spec/devices/gpu/timeSliced/containers", pathOf(err))
	}
}

func TestAdmissionUnitSpecRejectsForNodeMismatch(t *testing.T) {
	spec := parseLKALRecord(t, `@lkal "0.1"
containers {
  a {
    order = 10
    image = "busybox:latest"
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
`)
	err := work.ValidateUnitSpec(spec)
	if !errors.Is(err, work.ErrDeviceAllocationNodeMismatch) {
		t.Fatalf("ValidateUnitSpec error = %v, want ErrDeviceAllocationNodeMismatch", err)
	}
	if got := pathOf(err); got != "spec/placement/devices/gpu/forNode" {
		t.Fatalf("validation path = %q, want spec/placement/devices/gpu/forNode", got)
	}
}

func TestAdmissionUnitSpecDeterministicOrder(t *testing.T) {
	spec := parseLKALRecord(t, `@lkal "0.1"
containers {
  a {
    order = 10
    image = "busybox:latest"
  }
  b {
    order = 20
    image = "busybox:latest"
  }
  c {
    order = 30
    image = "busybox:latest"
  }
}
devices {
  z-gpu {
    class = "gpu-h100"
    timeSliced {
      maxClients = 2
      containers = ["a", "b", "c"]
    }
  }
  a-gpu {
    class = "gpu-h100"
    timeSliced {
      maxClients = 2
      containers = ["a", "b", "c"]
    }
  }
}
`)
	err := work.ValidateUnitSpec(spec)
	if !errors.Is(err, work.ErrInvalidDeviceSpec) {
		t.Fatalf("ValidateUnitSpec error = %v, want ErrInvalidDeviceSpec", err)
	}
	if got := pathOf(err); got != "spec/devices/a-gpu/timeSliced/containers" {
		t.Fatalf("validation path = %q, want spec/devices/a-gpu/timeSliced/containers", got)
	}
}

func TestAdmissionWorkloadSpec(t *testing.T) {
	valid := parseLKALRecord(t, `@lkal "0.1"
replicas = 1
template {
  containers {
    a {
    order = 10
    image = "busybox:latest"
  }
    b {
    order = 20
    image = "busybox:latest"
  }
  }
  devices {
    gpu {
      class = "gpu-h100"
      timeSliced {
        maxClients = 2
        containers = ["a", "b"]
      }
    }
  }
}
`)
	if err := work.ValidateWorkloadSpec(valid); err != nil {
		t.Fatalf("ValidateWorkloadSpec(valid) unexpected error: %v", err)
	}

	invalid := parseLKALRecord(t, `@lkal "0.1"
replicas = 1
template {
  containers {
    a {
    order = 10
    image = "busybox:latest"
  }
    b {
    order = 20
    image = "busybox:latest"
  }
    c {
    order = 30
    image = "busybox:latest"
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
	err := work.ValidateWorkloadSpec(invalid)
	if !errors.Is(err, work.ErrInvalidDeviceSpec) {
		t.Fatalf("ValidateWorkloadSpec(invalid) error = %v, want ErrInvalidDeviceSpec", err)
	}
	if got := pathOf(err); got != "spec/template/devices/gpu/timeSliced/containers" {
		t.Fatalf("validation path = %q, want spec/template/devices/gpu/timeSliced/containers", got)
	}
	if !strings.Contains(err.Error(), "maxClients") {
		t.Fatalf("error detail %q missing maxClients context", err.Error())
	}
}

func TestAdmissionValidatorsBoundToKindSchemas(t *testing.T) {
	noop := func(lkal.Record) error { return nil }
	if _, err := work.UnitSchema().WithSpecValidator(noop); err == nil {
		t.Fatal("UnitSchema missing bound SpecValidator")
	}
	if _, err := work.WorkloadSchema().WithSpecValidator(noop); err == nil {
		t.Fatal("WorkloadSchema missing bound SpecValidator")
	}
	if _, err := work.SecretSchema().WithSpecValidator(noop); err != nil {
		t.Fatalf("SecretSchema unexpectedly rejected WithSpecValidator: %v", err)
	}
	if _, err := work.ConfigMapSchema().WithSpecValidator(noop); err != nil {
		t.Fatalf("ConfigMapSchema unexpectedly rejected WithSpecValidator: %v", err)
	}

	registered := make(resource.Schemas)
	work.RegisterSchemas(registered)
	for name, schemas := range map[string]resource.Schemas{
		"Schemas":         work.Schemas(),
		"RegisterSchemas": registered,
	} {
		t.Run(name, func(t *testing.T) {
			if schemas[work.QualifiedUnit] != work.UnitSchema() {
				t.Fatalf("%s unit schema does not match work.UnitSchema()", name)
			}
			if schemas[work.QualifiedWorkload] != work.WorkloadSchema() {
				t.Fatalf("%s workload schema does not match work.WorkloadSchema()", name)
			}
			ctx := context.Background()
			reg := tenant.NewRegistry(memstore.New())
			if err := reg.Register(ctx, "acme"); err != nil {
				t.Fatalf("register tenant: %v", err)
			}
			view, err := reg.View(ctx, "acme")
			if err != nil {
				t.Fatalf("tenant view: %v", err)
			}
			objs := resource.NewObjects(view, resource.Config{
				Now:        func() time.Time { return time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC) },
				Rand:       sim.RandReader(sim.NewDetRand(101)),
				Tenant:     "acme",
				Schemas:    schemas,
				Authorizer: allowAllAuthorizer{},
			})
			principal := identity.Principal{Type: "User", ID: "alice"}

			badUnit := parseLKALRecord(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "unit", name = "u-bad" }
spec {
  containers {
    a { order = 10, image = "img:1" }
    b { order = 20, image = "img:1" }
    c { order = 30, image = "img:1" }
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
			_, err = objs.Create(ctx, principal, badUnit)
			var ee *envelope.Error
			if !errors.As(err, &ee) || ee.Kind != envelope.ErrMalformed || ee.Path != "spec/devices/gpu/timeSliced/containers" {
				t.Fatalf("bad unit Create err = %v, want ErrMalformed at spec/devices/gpu/timeSliced/containers", err)
			}

			badWorkload := parseLKALRecord(t, `@lkal "0.1"
meta { group = "work.nayutar", kind = "workload", name = "wl-bad" }
spec {
  replicas = 1
  template {
    containers {
      a { order = 10, image = "img:1" }
      b { order = 20, image = "img:1" }
      c { order = 30, image = "img:1" }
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
			_, err = objs.Create(ctx, principal, badWorkload)
			ee = nil
			if !errors.As(err, &ee) || ee.Kind != envelope.ErrMalformed || ee.Path != "spec/template/devices/gpu/timeSliced/containers" {
				t.Fatalf("bad workload Create err = %v, want ErrMalformed at spec/template/devices/gpu/timeSliced/containers", err)
			}
		})
	}
}

func pathOf(err error) string {
	var pc validationPathCarrier
	if errors.As(err, &pc) {
		return pc.ValidationPath()
	}
	return ""
}
