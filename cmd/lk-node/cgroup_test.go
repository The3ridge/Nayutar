package main

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/nodesim"
	"github.com/Kaikei-e/Nayutar/core/sim"
)

type recordingDisk struct {
	sim.Disk
	readCalled bool
	onRead     func()
}

func (d *recordingDisk) ReadFile(name string) ([]byte, error) {
	d.readCalled = true
	if d.onRead != nil {
		d.onRead()
	}
	return d.Disk.ReadFile(name)
}

type staticCgroupProbe struct {
	magic       int64
	statfsErr   error
	controllers []byte
	readErr     error
}

func (p staticCgroupProbe) StatfsMagic(string) (int64, error)      { return p.magic, p.statfsErr }
func (p staticCgroupProbe) ReadControllers(string) ([]byte, error) { return p.controllers, p.readErr }

func TestRunMainCgroupV2Preflight(t *testing.T) {
	t.Run("failure_exits_1_before_config_netpol_or_adapters", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			mem := sim.NewMemDisk()
			writeMemFile(t, mem, "/sim/netpol.lkal", `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
}
`)
			writeMemFile(t, mem, "/sim/unit.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit {
  id = "alpha-1"
  tenant = "alpha"
  restart = .never
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
netpol {
  policyFile = "/sim/netpol.lkal"
}
`)
			disk := &recordingDisk{Disk: mem}
			signalCalled := false
			netpolBuilt := false
			fakeNft := &netpol.FakeNftRunner{}
			adaptersCalled := false

			deps := runtimeDeps{
				checkCgroupV2: func() error {
					return node.CheckCgroupV2(staticCgroupProbe{magic: 0x01021994})
				},
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					signalCalled = true
					return context.WithCancel(p)
				},
				buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) {
					netpolBuilt = true
					return fakeNft, nil
				},
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					adaptersCalled = true
					return nil, nil, nil, nil, nil
				},
				clock:  node.RealClock(),
				disk:   disk,
				sysctl: sim.NewMemDisk(),
			}

			var stdout, stderr bytes.Buffer
			code := runMain(context.Background(), []string{"-config", "/sim/unit.lkal"}, &stdout, &stderr, deps)
			if code != 1 {
				t.Fatalf("exit code = %d, want 1", code)
			}
			if stdout.Len() != 0 {
				t.Fatalf("expected empty stdout, got: %q", stdout.String())
			}
			wantStderr := "lk-node: node: cgroup v2 unified hierarchy required: /sys/fs/cgroup has filesystem magic 0x1021994, want cgroup2 (0x63677270)\n"
			if stderr.String() != wantStderr {
				t.Fatalf("stderr = %q, want %q", stderr.String(), wantStderr)
			}
			if disk.readCalled {
				t.Fatal("config disk ReadFile must not be called when cgroup v2 preflight fails")
			}
			if signalCalled {
				t.Fatal("signalContext must not be called when cgroup v2 preflight fails")
			}
			if netpolBuilt || fakeNft.CallCount() != 0 {
				t.Fatalf("netpol must not run when cgroup v2 preflight fails (built=%v calls=%d)", netpolBuilt, fakeNft.CallCount())
			}
			if adaptersCalled {
				t.Fatal("buildAdapters must not be called when cgroup v2 preflight fails")
			}
		})
	})

	t.Run("pass_runs_preflight_first_and_proceeds", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			if defaultDeps().checkCgroupV2 == nil {
				t.Fatal("defaultDeps().checkCgroupV2 must not be nil")
			}

			mem := sim.NewMemDisk()
			writeMemFile(t, mem, "/sim/netpol.lkal", `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
}
`)
			writeMemFile(t, mem, "/sim/unit.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit {
  id = "alpha-1"
  tenant = "alpha"
  restart = .never
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
netpol {
  policyFile = "/sim/netpol.lkal"
}
`)
			var order []string
			disk := &recordingDisk{
				Disk: mem,
				onRead: func() {
					if len(order) == 0 || order[len(order)-1] != "disk" {
						order = append(order, "disk")
					}
				},
			}
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 10 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			fakeNft := &netpol.FakeNftRunner{}

			deps := runtimeDeps{
				checkCgroupV2: func() error {
					order = append(order, "cgroup")
					return node.CheckCgroupV2(staticCgroupProbe{
						magic:       0x63677270,
						controllers: []byte("cpu memory\n"),
					})
				},
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) {
					order = append(order, "netpol")
					return fakeNft, nil
				},
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					order = append(order, "adapters")
					return world, world, world, nil, nil
				},
				clock:  node.RealClock(),
				disk:   disk,
				sysctl: sim.NewMemDisk(),
			}

			var stdout, stderr bytes.Buffer
			code := runMain(context.Background(), []string{"-config", "/sim/unit.lkal"}, &stdout, &stderr, deps)
			if code != 0 {
				t.Fatalf("exit code = %d, want 0 (stderr=%s)", code, stderr.String())
			}
			wantOrder := []string{"cgroup", "disk", "netpol", "adapters"}
			if !slices.Equal(order, wantOrder) {
				t.Fatalf("execution order = %v, want %v", order, wantOrder)
			}
			if !strings.Contains(stdout.String(), "unit=alpha-1 phase=stopped restarts=0 exited=true exitCode=0") {
				t.Fatalf("unexpected stdout: %s", stdout.String())
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})
}
