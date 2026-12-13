package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"path"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/nodesim"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func writeMemFile(t *testing.T, disk *sim.MemDisk, filePath, body string) {
	t.Helper()
	if err := disk.MkdirAll(path.Dir(filePath), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path.Dir(filePath), err)
	}
	if err := disk.WriteFile(filePath, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", filePath, err)
	}
}

func TestRunMainFlagAndConfigValidationErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		disk := sim.NewMemDisk()
		deps := defaultDeps()
		deps.checkCgroupV2 = func() error { return nil }
		deps.disk = disk

		var stdout, stderr bytes.Buffer
		if code := runMain(context.Background(), nil, &stdout, &stderr, deps); code != 2 {
			t.Fatalf("missing -config exit code = %d, want 2", code)
		}

		stdout.Reset()
		stderr.Reset()
		if code := runMain(context.Background(), []string{"-config", "/nonexistent/file.lkal"}, &stdout, &stderr, deps); code != 1 {
			t.Fatalf("missing file exit code = %d, want 1", code)
		}

		const badCfg = "/sim/bad.lkal"
		writeMemFile(t, disk, badCfg, `@lkal "0.1"
containerd {}
cni {}
unit { id = "u1", containers "app" { order = 10, image = "img:1" } }
`)
		stdout.Reset()
		stderr.Reset()
		if code := runMain(context.Background(), []string{"-config", badCfg}, &stdout, &stderr, deps); code != 1 {
			t.Fatalf("invalid config exit code = %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), "ranges") {
			t.Fatalf("expected schema validation message in stderr, got: %s", stderr.String())
		}
	})
}

func TestRunMainExitCodesRestartAndCleanSignalShutdown(t *testing.T) {
	t.Run("exit_code_propagation_never", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			const cfgPath = "/sim/unit.lkal"
			writeMemFile(t, disk, cfgPath, `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "job-1"
  restart = .never
  containers "main" {
    order = 10
    image = "oci.local/job:v1"
  }
}
`)
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 50 * time.Millisecond, ExitCode: 42}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			closed := false
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return world, world, world, func() error { closed = true; return nil }, nil
				},
				clock: node.RealClock(),
				disk:  disk,
			}

			var stdout, stderr bytes.Buffer
			code := runMain(context.Background(), []string{"-config", cfgPath}, &stdout, &stderr, deps)
			if code != 42 {
				t.Fatalf("exit code = %d, want 42 (stderr=%s)", code, stderr.String())
			}
			if !closed {
				t.Fatal("expected adapter closeFn to run")
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
			wantStdout := "unit=job-1 phase=stopped restarts=0 exited=true exitCode=42\ncontainer=main exited=true exitCode=42\n"
			if stdout.String() != wantStdout {
				t.Fatalf("stdout = %q, want %q", stdout.String(), wantStdout)
			}
		})
	})

	t.Run("signal_cancellation_triggers_clean_lifo_teardown", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			const cfgPath = "/sim/srv.lkal"
			writeMemFile(t, disk, cfgPath, `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "srv-1"
  restart = .always
  stopGraceMs = 1000
  containers "main" {
    order = 10
    image = "oci.local/srv:v1"
  }
}
`)
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 0, TermDelay: 20 * time.Millisecond}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			ctx, cancel := sim.WithTimeout(context.Background(), node.RealClock(), 200*time.Millisecond)
			defer cancel()

			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return world, world, world, nil, nil
				},
				clock: node.RealClock(),
				disk:  disk,
			}

			var stdout, stderr bytes.Buffer
			code := runMain(ctx, []string{"-config", cfgPath}, &stdout, &stderr, deps)
			if code != 143 {
				t.Fatalf("exit code = %d, want 143 on SIGTERM shutdown (stderr=%s)", code, stderr.String())
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("setup_failure_returns_code_1_and_rolls_back", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			const cfgPath = "/sim/broken.lkal"
			writeMemFile(t, disk, cfgPath, `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "broken-1"
  containers "main" {
    order = 10
    image = "oci.local/broken:v1"
  }
}
`)
			f := nodesim.DefaultFaults()
			f.FailAddCNIStep = 1
			f.LeakIPBeforeStep1Fail = true
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return world, world, world, nil, nil
				},
				clock: node.RealClock(),
				disk:  disk,
			}

			var stdout, stderr bytes.Buffer
			code := runMain(context.Background(), []string{"-config", cfgPath}, &stdout, &stderr, deps)
			if code != 1 {
				t.Fatalf("exit code = %d, want 1 on CNI failure", code)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("netpol_applied_before_unit_start_and_tenant_bridge_selected", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			const cfgPath = "/sim/tenant-unit.lkal"
			const policyPath = "/sim/netpol.lkal"
			writeMemFile(t, disk, policyPath, `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
}
tenants "beta" {
  cidrs = ["10.41.0.0/24"]
}
`)
			writeMemFile(t, disk, cfgPath, `@lkal "0.1"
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
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 10 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			fakeNft := &netpol.FakeNftRunner{}
			var seenBridge string
			var appliedBeforeAdapters bool

			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildNetpol: func(nc node.NetpolConfig) (netpol.NftRunner, error) {
					if nc.NftBin != netpol.DefaultNftBin {
						t.Errorf("nftBin = %q, want %q", nc.NftBin, netpol.DefaultNftBin)
					}
					return fakeNft, nil
				},
				buildAdapters: func(cfg node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					seenBridge = cfg.CNI.Bridge
					appliedBeforeAdapters = fakeNft.CallCount() == 1
					return world, world, world, nil, nil
				},
				clock:  node.RealClock(),
				disk:   disk,
				sysctl: sim.NewMemDisk(),
			}

			var stdout, stderr bytes.Buffer
			code := runMain(context.Background(), []string{"-config", cfgPath}, &stdout, &stderr, deps)
			if code != 0 {
				t.Fatalf("exit code = %d, want 0 (stderr=%s)", code, stderr.String())
			}
			if !appliedBeforeAdapters {
				t.Fatal("expected netpol to be applied before building container adapters")
			}
			if want := netpol.TenantBridgeName("alpha"); seenBridge != want {
				t.Fatalf("CNI bridge = %q, want %q", seenBridge, want)
			}
			if !strings.Contains(fakeNft.LastScript(), "ip saddr 10.40.0.0/24 jump tenant_alpha") {
				t.Fatalf("unexpected nft script:\n%s", fakeNft.LastScript())
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("netpol_apply_failure_fails_closed_before_container_start", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			const cfgPath = "/sim/tenant-unit.lkal"
			const policyPath = "/sim/netpol.lkal"
			writeMemFile(t, disk, policyPath, `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
}
`)
			writeMemFile(t, disk, cfgPath, `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit {
  id = "alpha-1"
  tenant = "alpha"
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
netpol {
  policyFile = "/sim/netpol.lkal"
}
`)
			adaptersCalled := false
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) {
					return &netpol.FakeNftRunner{Err: errors.New("nft unavailable")}, nil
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
			code := runMain(context.Background(), []string{"-config", cfgPath}, &stdout, &stderr, deps)
			if code != 1 {
				t.Fatalf("exit code = %d, want 1", code)
			}
			if adaptersCalled {
				t.Fatal("container adapters must not be constructed when netpol apply fails")
			}
			if !strings.Contains(stderr.String(), "nft unavailable") {
				t.Fatalf("stderr missing netpol error: %s", stderr.String())
			}
		})
	})

	t.Run("netpol_refused_when_bridge_netfilter_is_enabled", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/netpol.lkal", `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
}
`)
			writeMemFile(t, disk, "/sim/cfg.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit {
  id = "alpha-1"
  tenant = "alpha"
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
netpol {
  policyFile = "/sim/netpol.lkal"
}
`)
			sysctl := sim.NewMemDisk()
			writeMemFile(t, sysctl, netpol.BridgeNetfilterSysctls[0], "1\n")
			fakeNft := &netpol.FakeNftRunner{}
			adaptersCalled := false
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) { return fakeNft, nil },
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					adaptersCalled = true
					return nil, nil, nil, nil, nil
				},
				clock:  node.RealClock(),
				disk:   disk,
				sysctl: sysctl,
			}
			var stdout, stderr bytes.Buffer
			code := runMain(context.Background(), []string{"-config", "/sim/cfg.lkal"}, &stdout, &stderr, deps)
			if code != 1 || fakeNft.CallCount() != 0 || adaptersCalled {
				t.Fatalf("code=%d nftCalls=%d adaptersCalled=%v, want fail-closed", code, fakeNft.CallCount(), adaptersCalled)
			}
			if !strings.Contains(stderr.String(), "br_netfilter") {
				t.Fatalf("unexpected stderr: %s", stderr.String())
			}
		})
	})

	t.Run("netpol_rejects_unit_subnet_outside_tenant_cidr", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			const cfgPath = "/sim/mismatch.lkal"
			const policyPath = "/sim/netpol.lkal"
			writeMemFile(t, disk, policyPath, `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
}
`)
			writeMemFile(t, disk, cfgPath, `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.99.0.0/24", gateway = "10.99.0.1" } }
unit {
  id = "alpha-1"
  tenant = "alpha"
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
netpol {
  policyFile = "/sim/netpol.lkal"
}
`)
			fakeNft := &netpol.FakeNftRunner{}
			adaptersCalled := false
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) {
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
			code := runMain(context.Background(), []string{"-config", cfgPath}, &stdout, &stderr, deps)
			if code != 1 {
				t.Fatalf("exit code = %d, want 1", code)
			}
			if fakeNft.CallCount() != 0 || adaptersCalled {
				t.Fatalf("expected fail-closed before nft/adapters, got nftCalls=%d adaptersCalled=%v", fakeNft.CallCount(), adaptersCalled)
			}
			if !strings.Contains(stderr.String(), "outside tenant") {
				t.Fatalf("unexpected stderr: %s", stderr.String())
			}
		})
	})
	t.Run("untenanted_unit_subnet_overlapping_tenant_cidr_is_rejected", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/netpol.lkal", `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
}
`)
			writeMemFile(t, disk, "/sim/untenanted.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.0.0/25", gateway = "10.40.0.1" } }
unit {
  id = "plain-1"
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
netpol {
  policyFile = "/sim/netpol.lkal"
}
`)
			fakeNft := &netpol.FakeNftRunner{}
			adaptersCalled := false
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) {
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
			code := runMain(context.Background(), []string{"-config", "/sim/untenanted.lkal"}, &stdout, &stderr, deps)
			if code != 1 {
				t.Fatalf("exit code = %d, want 1", code)
			}
			if fakeNft.CallCount() != 0 || adaptersCalled {
				t.Fatalf("expected fail-closed before nft/adapters, got nftCalls=%d adaptersCalled=%v", fakeNft.CallCount(), adaptersCalled)
			}
			if !strings.Contains(stderr.String(), "overlaps tenant") {
				t.Fatalf("unexpected stderr: %s", stderr.String())
			}
		})
	})

	t.Run("untenanted_unit_with_disjoint_subnet_runs", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/netpol.lkal", `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
}
`)
			writeMemFile(t, disk, "/sim/untenanted.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.99.0.0/24", gateway = "10.99.0.1" } }
unit {
  id = "plain-1"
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
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 10 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) {
					return &netpol.FakeNftRunner{}, nil
				},
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return world, world, world, nil, nil
				},
				clock:  node.RealClock(),
				disk:   disk,
				sysctl: sim.NewMemDisk(),
			}
			var stdout, stderr bytes.Buffer
			code := runMain(context.Background(), []string{"-config", "/sim/untenanted.lkal"}, &stdout, &stderr, deps)
			if code != 0 {
				t.Fatalf("exit code = %d, want 0 (stderr=%s)", code, stderr.String())
			}
		})
	})

	t.Run("tenant_without_netpol_is_rejected_before_any_adapter", func(t *testing.T) {
		disk := sim.NewMemDisk()
		writeMemFile(t, disk, "/sim/nonp.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit {
  id = "alpha-1"
  tenant = "alpha"
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
`)
		adaptersCalled := false
		netpolBuilt := false
		deps := runtimeDeps{
			checkCgroupV2: func() error { return nil },
			signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
				return context.WithCancel(p)
			},
			buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) {
				netpolBuilt = true
				return &netpol.FakeNftRunner{}, nil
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
		code := runMain(context.Background(), []string{"-config", "/sim/nonp.lkal"}, &stdout, &stderr, deps)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if adaptersCalled || netpolBuilt {
			t.Fatalf("adaptersCalled=%v netpolBuilt=%v, want neither", adaptersCalled, netpolBuilt)
		}
		if !strings.Contains(stderr.String(), "requires a netpol block") {
			t.Fatalf("unexpected stderr: %s", stderr.String())
		}
	})

	t.Run("two_container_clean_completion_and_summary", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			const cfgPath = "/sim/two-clean.lkal"
			writeMemFile(t, disk, cfgPath, `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "pair-ok"
  restart = .never
  containers "beta" {
    order = 20
    image = "oci.local/beta:v1"
  }
  containers "alpha" {
    order = 10
    image = "oci.local/alpha:v1"
  }
}
`)
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, spec node.ContainerSpec) nodesim.TaskScript {
				if spec.Name == "alpha" {
					return nodesim.TaskScript{RunDuration: 20 * time.Millisecond, ExitCode: 0}
				}
				return nodesim.TaskScript{RunDuration: 60 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return world, world, world, nil, nil
				},
				clock: node.RealClock(),
				disk:  disk,
			}

			var stdout, stderr bytes.Buffer
			code := runMain(context.Background(), []string{"-config", cfgPath}, &stdout, &stderr, deps)
			if code != 0 {
				t.Fatalf("exit code = %d, want 0 (stderr=%s)", code, stderr.String())
			}
			wantStdout := strings.Join([]string{
				"unit=pair-ok phase=stopped restarts=0 exited=true exitCode=0",
				"container=alpha exited=true exitCode=0",
				"container=beta exited=true exitCode=0",
				"",
			}, "\n")
			if stdout.String() != wantStdout {
				t.Fatalf("stdout =\n%s\nwant\n%s", stdout.String(), wantStdout)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("two_container_onFailure_restart_summary", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			const cfgPath = "/sim/two-restart.lkal"
			writeMemFile(t, disk, cfgPath, `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "pair-rs"
  restart = .onFailure
  backoffBaseMs = 100
  backoffMaxMs = 200
  containers "beta" {
    order = 20
    image = "oci.local/beta:v1"
  }
  containers "alpha" {
    order = 10
    image = "oci.local/alpha:v1"
  }
}
`)
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(attempt int, spec node.ContainerSpec) nodesim.TaskScript {
				if attempt == 0 && spec.Name == "beta" {
					return nodesim.TaskScript{RunDuration: 30 * time.Millisecond, ExitCode: 2}
				}
				if attempt == 0 {
					return nodesim.TaskScript{RunDuration: 0}
				}
				return nodesim.TaskScript{RunDuration: 20 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return world, world, world, nil, nil
				},
				clock: node.RealClock(),
				disk:  disk,
			}

			var stdout, stderr bytes.Buffer
			code := runMain(context.Background(), []string{"-config", cfgPath}, &stdout, &stderr, deps)
			if code != 0 {
				t.Fatalf("exit code = %d, want 0 (stderr=%s)", code, stderr.String())
			}
			wantStdout := strings.Join([]string{
				"unit=pair-rs phase=stopped restarts=1 exited=true exitCode=0",
				"container=alpha exited=true exitCode=0",
				"container=beta exited=true exitCode=0",
				"",
			}, "\n")
			if stdout.String() != wantStdout {
				t.Fatalf("stdout =\n%s\nwant\n%s", stdout.String(), wantStdout)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("multi_container_stdout_prints_summary_then_containers_in_ascending_order", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			const cfgPath = "/sim/multi.lkal"
			writeMemFile(t, disk, cfgPath, `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "multi-1"
  restart = .never
  containers "second" {
    order = 20
    image = "oci.local/second:v1"
  }
  containers "first" {
    order = 10
    image = "oci.local/first:v1"
  }
  containers "third" {
    order = 30
    image = "oci.local/third:v1"
  }
}
`)
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, spec node.ContainerSpec) nodesim.TaskScript {
				switch spec.Name {
				case "first":
					return nodesim.TaskScript{RunDuration: 20 * time.Millisecond, ExitCode: 0}
				case "second":
					return nodesim.TaskScript{RunDuration: 50 * time.Millisecond, ExitCode: 7}
				default:
					return nodesim.TaskScript{RunDuration: 0}
				}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return world, world, world, nil, nil
				},
				clock: node.RealClock(),
				disk:  disk,
			}

			var stdout, stderr bytes.Buffer
			code := runMain(context.Background(), []string{"-config", cfgPath}, &stdout, &stderr, deps)
			if code != 7 {
				t.Fatalf("exit code = %d, want 7 (stderr=%s)", code, stderr.String())
			}
			wantStdout := strings.Join([]string{
				"unit=multi-1 phase=stopped restarts=0 exited=true exitCode=7",
				"container=first exited=true exitCode=0",
				"container=second exited=true exitCode=7",
				"container=third exited=true exitCode=143",
				"",
			}, "\n")
			if stdout.String() != wantStdout {
				t.Fatalf("stdout =\n%s\nwant\n%s", stdout.String(), wantStdout)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("unknown_runtime_class_rejected_before_adapters", func(t *testing.T) {
		disk := sim.NewMemDisk()
		writeMemFile(t, disk, "/sim/bad-rt.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "bad-rt-1"
  runtimeClass = "kata"
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
`)
		adaptersCalled := false
		deps := runtimeDeps{
			checkCgroupV2: func() error { return nil },
			signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
				return context.WithCancel(p)
			},
			buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
				adaptersCalled = true
				return nil, nil, nil, nil, nil
			},
			clock: node.RealClock(),
			disk:  disk,
		}
		var stdout, stderr bytes.Buffer
		code := runMain(context.Background(), []string{"-config", "/sim/bad-rt.lkal"}, &stdout, &stderr, deps)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if adaptersCalled {
			t.Fatal("buildAdapters must not be called when runtimeClass is unknown")
		}
		if !strings.Contains(stderr.String(), "unknown runtimeClass") {
			t.Fatalf("unexpected stderr: %s", stderr.String())
		}
	})

	t.Run("stop_during_restart_starting_exits_zero_and_reports_not_exited", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			const cfgPath = "/sim/restart-stop.lkal"
			writeMemFile(t, disk, cfgPath, `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "rs-stop"
  restart = .onFailure
  backoffBaseMs = 100
  backoffMaxMs = 200
  containers "a" {
    order = 10
    image = "oci.local/a:v1"
  }
  containers "b" {
    order = 20
    image = "oci.local/b:v1"
  }
}
`)
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(attempt int, spec node.ContainerSpec) nodesim.TaskScript {
				if attempt == 0 && spec.Name == "b" {
					return nodesim.TaskScript{RunDuration: 30 * time.Millisecond, ExitCode: 7}
				}
				return nodesim.TaskScript{RunDuration: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			rt := &cancelOnSecondCreateRuntime{
				Runtime:    world,
				targetName: "a",
				cancel:     cancel,
			}
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return rt, world, world, nil, nil
				},
				clock: node.RealClock(),
				disk:  disk,
			}

			var stdout, stderr bytes.Buffer
			code := runMain(ctx, []string{"-config", cfgPath}, &stdout, &stderr, deps)
			if code != 0 {
				t.Fatalf("exit code = %d, want 0 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
			}
			wantStdout := strings.Join([]string{
				"unit=rs-stop phase=stopped restarts=1 exited=false exitCode=0",
				"container=a exited=false exitCode=0",
				"container=b exited=false exitCode=0",
				"",
			}, "\n")
			if stdout.String() != wantStdout {
				t.Fatalf("stdout =\n%s\nwant\n%s", stdout.String(), wantStdout)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})
}

type cancelOnSecondCreateRuntime struct {
	node.Runtime
	targetName string
	creates    int
	cancel     context.CancelFunc
}

func (r *cancelOnSecondCreateRuntime) CreateContainer(ctx context.Context, spec node.ContainerSpec) error {
	if err := r.Runtime.CreateContainer(ctx, spec); err != nil {
		return err
	}
	if spec.Name == r.targetName {
		r.creates++
		if r.creates == 2 {
			r.cancel()
		}
	}
	return nil
}

type fakeReconcilingRuntime struct {
	node.Runtime
	reconcileErr  error
	called        bool
	gotUnitID     string
	gotIDs        []string
	opsBeforeCall int
	world         *nodesim.World
}

func (f *fakeReconcilingRuntime) ReconcileUnit(_ context.Context, unitID string, containerIDs []string) error {
	f.called = true
	f.gotUnitID = unitID
	f.gotIDs = append([]string(nil), containerIDs...)
	f.opsBeforeCall = len(f.world.Ops())
	return f.reconcileErr
}

func TestRunMainReconcileUnitAndTeardownFailed(t *testing.T) {
	const unitCfg = `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "rec-unit"
  restart = .never
  containers "second" {
    order = 20
    image = "oci.local/second:v1"
  }
  containers "first" {
    order = 10
    image = "oci.local/first:v1"
  }
}
`

	t.Run("reconcile_unit_runs_before_runner_with_ordered_container_ids", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/rec.lkal", unitCfg)
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 10 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			recRT := &fakeReconcilingRuntime{Runtime: world, world: world}
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return recRT, world, world, nil, nil
				},
				clock: node.RealClock(),
				disk:  disk,
			}

			var stdout, stderr bytes.Buffer
			code := runMain(context.Background(), []string{"-config", "/sim/rec.lkal"}, &stdout, &stderr, deps)
			if code != 0 {
				t.Fatalf("exit code = %d, want 0 (stderr=%s)", code, stderr.String())
			}
			if !recRT.called || recRT.opsBeforeCall != 0 {
				t.Fatalf("ReconcileUnit called=%v opsBeforeCall=%d, want true and 0", recRT.called, recRT.opsBeforeCall)
			}
			wantIDs := []string{
				node.ContainerID("rec-unit", "first"),
				node.ContainerID("rec-unit", "second"),
			}
			if recRT.gotUnitID != "rec-unit" || !reflect.DeepEqual(recRT.gotIDs, wantIDs) {
				t.Fatalf("ReconcileUnit(%q, %v), want (%q, %v)", recRT.gotUnitID, recRT.gotIDs, "rec-unit", wantIDs)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("reconcile_unit_failure_exits_1_closes_adapter_and_skips_runner", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/rec-fail.lkal", unitCfg)
			world := nodesim.NewWorld(node.RealClock(), 2, nodesim.DefaultFaults())
			recRT := &fakeReconcilingRuntime{
				Runtime:      world,
				world:        world,
				reconcileErr: errors.New("stale shim wedged"),
			}
			closed := false
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return recRT, world, world, func() error { closed = true; return nil }, nil
				},
				clock: node.RealClock(),
				disk:  disk,
			}

			var stdout, stderr bytes.Buffer
			code := runMain(context.Background(), []string{"-config", "/sim/rec-fail.lkal"}, &stdout, &stderr, deps)
			if code != 1 {
				t.Fatalf("exit code = %d, want 1", code)
			}
			if !closed {
				t.Fatal("expected adapter closeFn to run when ReconcileUnit fails")
			}
			if len(world.Ops()) != 0 {
				t.Fatalf("Runner must not execute any operations on ReconcileUnit error, got %+v", world.Ops())
			}
			if !strings.Contains(stderr.String(), "stale shim wedged") {
				t.Fatalf("stderr missing reconcile error: %s", stderr.String())
			}
		})
	})

	t.Run("permanent_delete_task_failure_exits_1_with_teardown_failed_phase", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/td-fail.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "td-fail"
  restart = .never
  containers "main" {
    order = 10
    image = "oci.local/main:v1"
  }
}
`)
			f := nodesim.DefaultFaults()
			f.FailDeleteTask = true
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 10 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return world, world, world, nil, nil
				},
				clock: node.RealClock(),
				disk:  disk,
			}

			var stdout, stderr bytes.Buffer
			code := runMain(context.Background(), []string{"-config", "/sim/td-fail.lkal"}, &stdout, &stderr, deps)
			if code != 1 {
				t.Fatalf("exit code = %d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
			}
			if !strings.Contains(stdout.String(), "unit=td-fail phase=teardown_failed ") {
				t.Fatalf("stdout missing phase=teardown_failed: %q", stdout.String())
			}
			if err := world.AssertNoViolations(); err != nil {
				t.Fatal(err)
			}
		})
	})
}

func TestRunMainStatusWriter(t *testing.T) {
	const testUID = "11111111-2222-4333-8444-555555555555"
	const policyBody = `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
}
`
	const tenantedCfg = `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit {
  id = "web-0"
  tenant = "alpha"
  restart = .never
  containers "second" {
    order = 20
    image = "oci.local/second:v1"
  }
  containers "first" {
    order = 10
    image = "oci.local/first:v1"
  }
}
netpol {
  policyFile = "/sim/netpol.lkal"
}
`

	t.Run("standalone_mode_never_builds_status_client", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/plain.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "plain-0"
  restart = .never
  containers "app" { order = 10, image = "oci.local/app:v1" }
}
`)
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 5 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			statusClientBuilt := false
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return world, world, world, nil, nil
				},
				buildStatusClient: func(_ string) (unitStatusAPI, func(), error) {
					statusClientBuilt = true
					return nil, nil, errors.New("unexpected")
				},
				clock: node.RealClock(),
				disk:  disk,
			}
			var stdout, stderr bytes.Buffer
			if code := runMain(context.Background(), []string{"-config", "/sim/plain.lkal"}, &stdout, &stderr, deps); code != 0 {
				t.Fatalf("exit code = %d, want 0 (stderr=%s)", code, stderr.String())
			}
			if statusClientBuilt {
				t.Fatal("standalone mode must not build a status client")
			}
		})
	})

	t.Run("partial_and_invalid_flags_fail_closed_with_code_2", func(t *testing.T) {
		cases := []struct {
			name    string
			args    []string
			wantErr string
		}{
			{
				name:    "only_control_plane",
				args:    []string{"-config", "/sim/u.lkal", "-control-plane", "http://127.0.0.1:8080"},
				wantErr: "incomplete status writer flags",
			},
			{
				name:    "missing_unit_generation",
				args:    []string{"-config", "/sim/u.lkal", "-control-plane", "http://127.0.0.1:8080", "-node-name", "node-a", "-unit-uid", testUID, "-placement-epoch", "1"},
				wantErr: "-unit-generation",
			},
			{
				name:    "explicit_zero_epoch_counts_as_partial",
				args:    []string{"-config", "/sim/u.lkal", "-placement-epoch", "0"},
				wantErr: "incomplete status writer flags",
			},
			{
				name:    "bad_scheme",
				args:    []string{"-config", "/sim/u.lkal", "-control-plane", "ftp://127.0.0.1:8080", "-node-name", "node-a", "-unit-uid", testUID, "-placement-epoch", "1", "-unit-generation", "1"},
				wantErr: "must be http or https",
			},
			{
				name:    "empty_host",
				args:    []string{"-config", "/sim/u.lkal", "-control-plane", "http:///t/alpha", "-node-name", "node-a", "-unit-uid", testUID, "-placement-epoch", "1", "-unit-generation", "1"},
				wantErr: "host is required",
			},
			{
				name:    "embedded_userinfo",
				args:    []string{"-config", "/sim/u.lkal", "-control-plane", "http://user:pass@127.0.0.1:8080", "-node-name", "node-a", "-unit-uid", testUID, "-placement-epoch", "1", "-unit-generation", "1"},
				wantErr: "userinfo",
			},
			{
				name:    "query_rejected",
				args:    []string{"-config", "/sim/u.lkal", "-control-plane", "http://127.0.0.1:8080?x=1", "-node-name", "node-a", "-unit-uid", testUID, "-placement-epoch", "1", "-unit-generation", "1"},
				wantErr: "query and fragment",
			},
			{
				name:    "bare_trailing_query_rejected",
				args:    []string{"-config", "/sim/u.lkal", "-control-plane", "http://127.0.0.1:8080?", "-node-name", "node-a", "-unit-uid", testUID, "-placement-epoch", "1", "-unit-generation", "1"},
				wantErr: "query and fragment",
			},
			{
				name:    "bare_trailing_fragment_rejected",
				args:    []string{"-config", "/sim/u.lkal", "-control-plane", "http://127.0.0.1:8080#", "-node-name", "node-a", "-unit-uid", testUID, "-placement-epoch", "1", "-unit-generation", "1"},
				wantErr: "query and fragment",
			},
			{
				name:    "invalid_node_name",
				args:    []string{"-config", "/sim/u.lkal", "-control-plane", "http://127.0.0.1:8080", "-node-name", "Bad_Node", "-unit-uid", testUID, "-placement-epoch", "1", "-unit-generation", "1"},
				wantErr: "invalid node name",
			},
			{
				name:    "invalid_uid",
				args:    []string{"-config", "/sim/u.lkal", "-control-plane", "http://127.0.0.1:8080", "-node-name", "node-a", "-unit-uid", "bad", "-placement-epoch", "1", "-unit-generation", "1"},
				wantErr: "invalid meta/uid",
			},
			{
				name:    "zero_epoch",
				args:    []string{"-config", "/sim/u.lkal", "-control-plane", "http://127.0.0.1:8080", "-node-name", "node-a", "-unit-uid", testUID, "-placement-epoch", "0", "-unit-generation", "1"},
				wantErr: "placement epoch",
			},
			{
				name:    "zero_generation",
				args:    []string{"-config", "/sim/u.lkal", "-control-plane", "http://127.0.0.1:8080", "-node-name", "node-a", "-unit-uid", testUID, "-placement-epoch", "1", "-unit-generation", "0"},
				wantErr: "run spec generation",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				cgroupChecked := false
				deps := runtimeDeps{
					checkCgroupV2: func() error { cgroupChecked = true; return nil },
				}
				var stdout, stderr bytes.Buffer
				if code := runMain(context.Background(), tc.args, &stdout, &stderr, deps); code != 2 {
					t.Fatalf("exit code = %d, want 2 (stderr=%q)", code, stderr.String())
				}
				if cgroupChecked {
					t.Fatal("invalid flags must fail before checkCgroupV2")
				}
				if !strings.Contains(stderr.String(), tc.wantErr) {
					t.Fatalf("stderr = %q, want substring %q", stderr.String(), tc.wantErr)
				}
			})
		}
	})

	t.Run("untenanted_config_rejected_when_status_writer_enabled", func(t *testing.T) {
		disk := sim.NewMemDisk()
		writeMemFile(t, disk, "/sim/untenanted.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24", gateway = "10.88.0.1" } }
unit {
  id = "plain-0"
  containers "app" { order = 10, image = "oci.local/app:v1" }
}
`)
		adaptersCalled := false
		deps := runtimeDeps{
			checkCgroupV2: func() error { return nil },
			signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
				return context.WithCancel(p)
			},
			buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
				adaptersCalled = true
				return nil, nil, nil, nil, nil
			},
			clock: node.RealClock(),
			rand:  sim.NewDetRand(1),
			disk:  disk,
		}
		var stdout, stderr bytes.Buffer
		args := []string{
			"-config", "/sim/untenanted.lkal",
			"-control-plane", "http://127.0.0.1:8080",
			"-node-name", "node-a",
			"-unit-uid", testUID,
			"-placement-epoch", "1",
			"-unit-generation", "1",
		}
		if code := runMain(context.Background(), args, &stdout, &stderr, deps); code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if adaptersCalled || !strings.Contains(stderr.String(), "unit.tenant") {
			t.Fatalf("adaptersCalled=%v stderr=%q", adaptersCalled, stderr.String())
		}
	})

	t.Run("initial_fence_mismatch_fails_before_netpol_and_adapters", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			_, fence := env.createPlacedUnit(t, "alpha", "web-0", "node-other", 1, map[string]work.ContainerSpec{
				"first":  {Order: 10, Image: "oci.local/first:v1"},
				"second": {Order: 20, Image: "oci.local/second:v1"},
			}, true)

			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/netpol.lkal", policyBody)
			writeMemFile(t, disk, "/sim/web.lkal", tenantedCfg)
			fakeNft := &netpol.FakeNftRunner{}
			adaptersCalled := false
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) { return fakeNft, nil },
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					adaptersCalled = true
					return nil, nil, nil, nil, nil
				},
				clock:  node.RealClock(),
				rand:   sim.NewDetRand(2),
				net:    env.net,
				disk:   disk,
				sysctl: sim.NewMemDisk(),
			}
			var stdout, stderr bytes.Buffer
			args := []string{
				"-config", "/sim/web.lkal",
				"-control-plane", env.baseURL,
				"-node-name", "node-a",
				"-unit-uid", fence.UnitUID,
				"-placement-epoch", "1",
				"-unit-generation", "1",
			}
			if code := runMain(context.Background(), args, &stdout, &stderr, deps); code != 1 {
				t.Fatalf("exit code = %d, want 1", code)
			}
			if fakeNft.CallCount() != 0 || adaptersCalled {
				t.Fatalf("nftCalls=%d adaptersCalled=%v, want fail-closed before netpol/adapters", fakeNft.CallCount(), adaptersCalled)
			}
			if !strings.Contains(stderr.String(), "placement fence lost") {
				t.Fatalf("stderr = %q, want placement fence lost", stderr.String())
			}
		})
	})

	t.Run("e2e_h2c_preserves_reconcile_unit_and_flushes_terminal_status", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			created, fence := env.createPlacedUnit(t, "alpha", "web-0", "node-a", 1, map[string]work.ContainerSpec{
				"first":  {Order: 10, Image: "oci.local/first:v1"},
				"second": {Order: 20, Image: "oci.local/second:v1"},
			}, true)
			origScheduled := mustUnitStatus(t, created).Conditions[work.ConditionScheduled]

			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/netpol.lkal", policyBody)
			writeMemFile(t, disk, "/sim/web.lkal", tenantedCfg)
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 15 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			recRT := &fakeReconcilingRuntime{Runtime: world, world: world}
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) { return &netpol.FakeNftRunner{}, nil },
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return recRT, world, world, nil, nil
				},
				clock:  node.RealClock(),
				rand:   sim.NewDetRand(3),
				net:    env.net,
				disk:   disk,
				sysctl: sim.NewMemDisk(),
			}
			var stdout, stderr bytes.Buffer
			args := []string{
				"-config", "/sim/web.lkal",
				"-control-plane", env.baseURL,
				"-node-name", "node-a",
				"-unit-uid", fence.UnitUID,
				"-placement-epoch", "1",
				"-unit-generation", "1",
			}
			if code := runMain(context.Background(), args, &stdout, &stderr, deps); code != 0 {
				t.Fatalf("exit code = %d, want 0 (stderr=%s)", code, stderr.String())
			}
			if !recRT.called || recRT.opsBeforeCall != 0 {
				t.Fatalf("ReconcileUnit must still run before Runner: called=%v opsBefore=%d", recRT.called, recRT.opsBeforeCall)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
			doc, err := env.client.Get(context.Background(), "alpha", keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}, 0)
			if err != nil {
				t.Fatalf("Get final unit: %v", err)
			}
			st := mustUnitStatus(t, doc)
			if st.Phase != work.PhaseSucceeded || st.AssignedNode != "node-a" || st.ObservedGeneration != 1 {
				t.Fatalf("unexpected final status: %+v", st)
			}
			if st.Containers["first"].State != work.ContainerStateExited || st.Containers["second"].State != work.ContainerStateExited {
				t.Fatalf("unexpected final containers: %+v", st.Containers)
			}
			if st.Conditions[work.ConditionScheduled] != origScheduled {
				t.Fatalf("Scheduled condition modified: got %+v, want %+v", st.Conditions[work.ConditionScheduled], origScheduled)
			}
			if st.Conditions[work.ConditionReady].State != "false" || st.Conditions[work.ConditionReady].Reason != work.ReadyReasonSucceeded {
				t.Fatalf("Ready condition = %+v", st.Conditions[work.ConditionReady])
			}
		})
	})

	t.Run("e2e_teardown_failed_reports_failed_phase_and_reason", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			_, fence := env.createPlacedUnit(t, "alpha", "web-0", "node-a", 1, map[string]work.ContainerSpec{
				"first":  {Order: 10, Image: "oci.local/first:v1"},
				"second": {Order: 20, Image: "oci.local/second:v1"},
			}, true)
			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/netpol.lkal", policyBody)
			writeMemFile(t, disk, "/sim/web.lkal", tenantedCfg)
			f := nodesim.DefaultFaults()
			f.FailDeleteTask = true
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 10 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) { return &netpol.FakeNftRunner{}, nil },
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return world, world, world, nil, nil
				},
				clock:  node.RealClock(),
				rand:   sim.NewDetRand(4),
				net:    env.net,
				disk:   disk,
				sysctl: sim.NewMemDisk(),
			}
			var stdout, stderr bytes.Buffer
			args := []string{
				"-config", "/sim/web.lkal",
				"-control-plane", env.baseURL,
				"-node-name", "node-a",
				"-unit-uid", fence.UnitUID,
				"-placement-epoch", "1",
				"-unit-generation", "1",
			}
			if code := runMain(context.Background(), args, &stdout, &stderr, deps); code != 1 {
				t.Fatalf("exit code = %d, want 1 (stderr=%s)", code, stderr.String())
			}
			doc, err := env.client.Get(context.Background(), "alpha", keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"}, 0)
			if err != nil {
				t.Fatalf("Get final unit: %v", err)
			}
			st := mustUnitStatus(t, doc)
			if st.Phase != work.PhaseFailed || st.Conditions[work.ConditionReady].Reason != work.ReadyReasonTeardownFailed {
				t.Fatalf("got phase=%q ready=%+v, want failed / TeardownFailed", st.Phase, st.Conditions[work.ConditionReady])
			}
		})
	})

	t.Run("e2e_mid_run_hijack_triggers_teardown_and_exits_1", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			created, fence := env.createPlacedUnit(t, "alpha", "srv-0", "node-a", 1, nil, true)
			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/netpol.lkal", policyBody)
			writeMemFile(t, disk, "/sim/srv.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit {
  id = "srv-0"
  tenant = "alpha"
  restart = .always
  stopGraceMs = 1000
  containers "app" { order = 10, image = "oci.local/app:v1" }
}
netpol { policyFile = "/sim/netpol.lkal" }
`)
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 0, TermDelay: 10 * time.Millisecond}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			obj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "srv-0"}
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) { return &netpol.FakeNftRunner{}, nil },
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					// Hijack placement right after VerifyInitialFence succeeded and before Runner starts.
					if _, err := env.client.Patch(context.Background(), "alpha", obj, []patch.Op{
						{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(mustMetaInt(t, created, "revision"))},
						{Kind: patch.OpSet, Path: "spec/placement/node", Value: lkal.String("node-b")},
						{Kind: patch.OpSet, Path: "spec/placement/epoch", Value: lkal.Int(2)},
					}); err != nil {
						return nil, nil, nil, nil, err
					}
					return world, world, world, nil, nil
				},
				clock:  node.RealClock(),
				rand:   sim.NewDetRand(5),
				net:    env.net,
				disk:   disk,
				sysctl: sim.NewMemDisk(),
			}
			var stdout, stderr bytes.Buffer
			args := []string{
				"-config", "/sim/srv.lkal",
				"-control-plane", env.baseURL,
				"-node-name", "node-a",
				"-unit-uid", fence.UnitUID,
				"-placement-epoch", "1",
				"-unit-generation", "1",
			}
			if code := runMain(context.Background(), args, &stdout, &stderr, deps); code != 1 {
				t.Fatalf("exit code = %d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
			}
			if !strings.Contains(stderr.String(), "placement fence lost") {
				t.Fatalf("stderr = %q, want placement fence lost", stderr.String())
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	failClosedCases := []struct {
		name    string
		werr    *wire.Error
		wantSub string
	}{
		{
			name:    "e2e_403_forbidden_no_mid_run_teardown_but_exits_1",
			werr:    &wire.Error{Kind: wire.KindForbidden, Status: http.StatusForbidden, Message: "forbidden"},
			wantSub: "forbidden",
		},
		{
			name:    "e2e_422_unprocessable_no_mid_run_teardown_but_exits_1",
			werr:    &wire.Error{Kind: wire.KindUnprocessable, Status: http.StatusUnprocessableEntity, Message: "invalid status"},
			wantSub: "invalid status",
		},
	}
	for _, tc := range failClosedCases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				env := startWireTestEnv(t, "alpha")
				_, fence := env.createPlacedUnit(t, "alpha", "web-0", "node-a", 1, map[string]work.ContainerSpec{
					"first":  {Order: 10, Image: "oci.local/first:v1"},
					"second": {Order: 20, Image: "oci.local/second:v1"},
				}, true)
				disk := sim.NewMemDisk()
				writeMemFile(t, disk, "/sim/netpol.lkal", policyBody)
				writeMemFile(t, disk, "/sim/web.lkal", tenantedCfg)

				const runDur = 500 * time.Millisecond
				f := nodesim.DefaultFaults()
				f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
					return nodesim.TaskScript{RunDuration: runDur, ExitCode: 0}
				}
				world := nodesim.NewWorld(node.RealClock(), 2, f)
				spy := &interceptStatusClient{inner: env.client}
				spy.onPatch = func(_ context.Context, _ int, _ string, _ keyspace.Object, _ []patch.Op) (lkal.Record, error, bool) {
					return lkal.Record{}, tc.werr, true
				}
				deps := runtimeDeps{
					checkCgroupV2: func() error { return nil },
					signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
						return context.WithCancel(p)
					},
					buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) { return &netpol.FakeNftRunner{}, nil },
					buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
						return world, world, world, nil, nil
					},
					buildStatusClient: func(_ string) (unitStatusAPI, func(), error) {
						return spy, nil, nil
					},
					clock:  node.RealClock(),
					rand:   sim.NewDetRand(6),
					disk:   disk,
					sysctl: sim.NewMemDisk(),
				}
				var stdout, stderr bytes.Buffer
				args := []string{
					"-config", "/sim/web.lkal",
					"-control-plane", env.baseURL,
					"-node-name", "node-a",
					"-unit-uid", fence.UnitUID,
					"-placement-epoch", "1",
					"-unit-generation", "1",
				}
				start := node.RealClock().Now()
				code := runMain(context.Background(), args, &stdout, &stderr, deps)
				elapsed := node.RealClock().Now().Sub(start)

				if code != 1 {
					t.Fatalf("exit code = %d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
				}
				if elapsed < runDur {
					t.Fatalf("elapsed = %v, want >= %v (must not tear down healthy running container mid-run)", elapsed, runDur)
				}
				wantStdout := strings.Join([]string{
					"unit=web-0 phase=stopped restarts=0 exited=true exitCode=0",
					"container=first exited=true exitCode=0",
					"container=second exited=true exitCode=0",
					"",
				}, "\n")
				if stdout.String() != wantStdout {
					t.Fatalf("stdout =\n%s\nwant\n%s", stdout.String(), wantStdout)
				}
				if !strings.Contains(stderr.String(), "status writer:") || !strings.Contains(stderr.String(), tc.wantSub) {
					t.Fatalf("stderr = %q, want status writer error containing %q", stderr.String(), tc.wantSub)
				}
				if strings.Contains(stderr.String(), "placement fence lost") {
					t.Fatalf("stderr = %q, must not report placement fence lost", stderr.String())
				}
				if gets, patches := spy.counts(); gets != 1 || patches != 1 {
					t.Fatalf("gets=%d patches=%d, want 1 and 1 (0 retries)", gets, patches)
				}
				if err := world.AssertClean(); err != nil {
					t.Fatal(err)
				}
			})
		})
	}

	t.Run("e2e_terminal_flush_timeout_exits_1_after_clean_container_exit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			_, fence := env.createPlacedUnit(t, "alpha", "web-0", "node-a", 1, map[string]work.ContainerSpec{
				"first":  {Order: 10, Image: "oci.local/first:v1"},
				"second": {Order: 20, Image: "oci.local/second:v1"},
			}, true)
			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/netpol.lkal", policyBody)
			writeMemFile(t, disk, "/sim/web.lkal", tenantedCfg)

			const runDur = 50 * time.Millisecond
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: runDur, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			spy := &interceptStatusClient{inner: env.client}
			spy.onPatch = func(_ context.Context, _ int, _ string, _ keyspace.Object, _ []patch.Op) (lkal.Record, error, bool) {
				return lkal.Record{}, &wire.Error{
					Kind:    wire.KindUnavailable,
					Status:  http.StatusServiceUnavailable,
					Message: "backend unavailable",
				}, true
			}
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) { return &netpol.FakeNftRunner{}, nil },
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return world, world, world, nil, nil
				},
				buildStatusClient: func(_ string) (unitStatusAPI, func(), error) {
					return spy, nil, nil
				},
				clock:  node.RealClock(),
				rand:   sim.NewDetRand(7),
				disk:   disk,
				sysctl: sim.NewMemDisk(),
			}
			var stdout, stderr bytes.Buffer
			args := []string{
				"-config", "/sim/web.lkal",
				"-control-plane", env.baseURL,
				"-node-name", "node-a",
				"-unit-uid", fence.UnitUID,
				"-placement-epoch", "1",
				"-unit-generation", "1",
			}
			start := node.RealClock().Now()
			code := runMain(context.Background(), args, &stdout, &stderr, deps)
			elapsed := node.RealClock().Now().Sub(start)

			if code != 1 {
				t.Fatalf("exit code = %d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
			}
			if elapsed < runDur+defaultStatusFlushTimeout {
				t.Fatalf("elapsed = %v, want >= %v", elapsed, runDur+defaultStatusFlushTimeout)
			}
			wantStdout := strings.Join([]string{
				"unit=web-0 phase=stopped restarts=0 exited=true exitCode=0",
				"container=first exited=true exitCode=0",
				"container=second exited=true exitCode=0",
				"",
			}, "\n")
			if stdout.String() != wantStdout {
				t.Fatalf("stdout =\n%s\nwant\n%s", stdout.String(), wantStdout)
			}
			if !strings.Contains(stderr.String(), "status writer:") || !strings.Contains(stderr.String(), context.DeadlineExceeded.Error()) {
				t.Fatalf("stderr = %q, want status writer deadline exceeded error", stderr.String())
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})
}

func TestContainerdConfigFromNodeConfigWiresMountPolicy(t *testing.T) {
	mp := &node.MountPolicy{
		AllowedHostPaths: map[string]node.AllowedHostPath{
			"alpha-data": {
				PathPrefix: "/srv/tenants/alpha",
				Tenant:     "alpha",
				ReadOnly:   true,
			},
		},
		AllowTmpfs:            false,
		DefaultTmpfsSizeBytes: 16 << 20,
		MaxTmpfsSizeBytes:     32 << 20,
	}
	cfg := node.Config{
		Containerd: node.ContainerdConfig{
			Socket:      "/run/containerd/containerd.sock",
			Namespace:   "nayutar",
			Snapshotter: "overlayfs",
		},
		Runtimes:    map[string]string{node.DefaultRuntimeClass: node.DefaultRuntimeShim},
		CDISpecDirs: []string{"/etc/cdi"},
		MountPolicy: mp,
	}
	got := containerdConfigFromNodeConfig(cfg)
	if !reflect.DeepEqual(got.MountPolicy, mp) {
		t.Fatalf("ctrd.Config.MountPolicy = %+v, want %+v", got.MountPolicy, mp)
	}
}
