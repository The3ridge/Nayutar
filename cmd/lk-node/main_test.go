package main

import (
	"bytes"
	"context"
	"errors"
	"path"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/nodesim"
	"github.com/Kaikei-e/Nayutar/core/sim"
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
