package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/sim"
)

func TestRunMainBoundaryCases(t *testing.T) {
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
			synctest.Test(t, func(t *testing.T) {
				disk := sim.NewMemDisk()
				cfgPath := "/sim/" + tc.name + ".lkal"
				writeMemFile(t, disk, cfgPath, tc.cfgSrc)

				adaptersCalled := false
				deps := runtimeDeps{
					checkCgroupV2: func() error { return nil },
					signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
						return context.WithCancel(p)
					},
					buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
						adaptersCalled = true
						return nil, nil, nil, nil, errors.New("unexpected adapter build")
					},
					clock: node.RealClock(),
					disk:  disk,
				}

				var stdout, stderr bytes.Buffer
				code := runMain(context.Background(), []string{"-config", cfgPath}, &stdout, &stderr, deps)
				if code != 1 {
					t.Fatalf("exit code = %d, want 1 (stderr=%q)", code, stderr.String())
				}
				if adaptersCalled {
					t.Fatal("buildAdapters called despite schema validation failure")
				}
				if !strings.Contains(stderr.String(), tc.wantCode) {
					t.Fatalf("stderr = %q, want schema error code %s", stderr.String(), tc.wantCode)
				}
			})
		})
	}
}
