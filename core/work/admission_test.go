package work_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Kaikei-e/LKAL"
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

func TestAdmissionSpecValidatorsMap(t *testing.T) {
	validators := work.SpecValidators()
	if validators[work.QualifiedUnit] == nil {
		t.Fatalf("missing validator for %s", work.QualifiedUnit)
	}
	if validators[work.QualifiedWorkload] == nil {
		t.Fatalf("missing validator for %s", work.QualifiedWorkload)
	}
}

func pathOf(err error) string {
	var pc validationPathCarrier
	if errors.As(err, &pc) {
		return pc.ValidationPath()
	}
	return ""
}
