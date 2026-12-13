package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/Nayutar/core/hostport"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/cni"
	"github.com/Kaikei-e/Nayutar/core/node/nodesim"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/work"
)

type cni100Wrapper struct {
	inner node.CNIRunner
	ips   []string
}

func (w *cni100Wrapper) Count() int { return w.inner.Count() }

func (w *cni100Wrapper) Add(ctx context.Context, step int, containerID, netnsPath string, prevResult []byte) ([]byte, error) {
	res, err := w.inner.Add(ctx, step, containerID, netnsPath, prevResult)
	if err != nil {
		return nil, err
	}
	if step != w.inner.Count()-1 {
		return res, nil
	}
	ipCfgs := make([]cni.IPConfig, len(w.ips))
	for i, addr := range w.ips {
		ipCfgs[i] = cni.IPConfig{Address: addr}
	}
	return json.Marshal(cni.Result{
		CNIVersion: cni.CNIVersion,
		IPs:        ipCfgs,
	})
}

func (w *cni100Wrapper) Del(ctx context.Context, step int, containerID, netnsPath string, prevResult []byte) error {
	return w.inner.Del(ctx, step, containerID, netnsPath, prevResult)
}

type observeStartRuntime struct {
	node.Runtime
	onStart func()
}

func (o *observeStartRuntime) StartTask(ctx context.Context, containerID string) (<-chan node.ExitResult, error) {
	if o.onStart != nil {
		o.onStart()
	}
	return o.Runtime.StartTask(ctx, containerID)
}

func int64Ptr(v int64) *int64 { return &v }

func TestRunMainHostPortsFromWorkUnitSchemaAndRouteLocalnet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		env := startWireTestEnv(t, "alpha")
		env.net.SetLocalAddrs(netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.0.2.10"))
		_, fence := env.createPlacedUnit(t, "alpha", "web-0", "node-a", 1, map[string]work.ContainerSpec{
			"first": {
				Order: 10,
				Image: "oci.local/first:v1",
				Ports: map[string]work.ContainerPort{
					"http":    {ContainerPort: 8080, Protocol: "tcp", HostPort: int64Ptr(18080)},
					"metrics": {ContainerPort: 9090, Protocol: "tcp"},
				},
			},
			"second": {
				Order: 20,
				Image: "oci.local/second:v1",
				Ports: map[string]work.ContainerPort{
					"edge": {ContainerPort: 8443, Protocol: "tcp", HostPort: int64Ptr(18443), HostIP: "192.0.2.10"},
				},
			},
		}, true)

		disk := sim.NewMemDisk()
		writeMemFile(t, disk, "/sim/netpol.lkal", `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
}
`)
		writeMemFile(t, disk, "/sim/web.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit {
  id = "web-0"
  tenant = "alpha"
  restart = .never
  containers "second" { order = 20, image = "oci.local/second:v1" }
  containers "first" { order = 10, image = "oci.local/first:v1" }
}
netpol {
  policyFile = "/sim/netpol.lkal"
}
hostPorts {
  allowedRanges "app" {
    min = 18000
    max = 18999
    protocols = [.tcp]
  }
}
`)

		alphaBr := netpol.TenantBridgeName("alpha")
		routeLocalnetPath, err := netpol.RouteLocalnetSysctl(alphaBr)
		if err != nil {
			t.Fatalf("RouteLocalnetSysctl: %v", err)
		}
		sysctl := sim.NewMemDisk()
		if err := sysctl.MkdirAll("ipv4/conf/"+alphaBr, 0o755); err != nil {
			t.Fatalf("MkdirAll sysctl: %v", err)
		}

		f := nodesim.DefaultFaults()
		f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
			return nodesim.TaskScript{RunDuration: 15 * time.Millisecond, ExitCode: 0}
		}
		world := nodesim.NewWorld(node.RealClock(), 2, f)

		var (
			routeLocalnetBeforeHostPortBatch string
			routeLocalnetAtStartTask         string
			observedStart                    bool
		)
		fakeNft := &netpol.FakeNftRunner{}
		fakeNft.OnExec = func(_ context.Context, script string) error {
			if strings.Contains(script, "chain nat_output {") {
				raw, _ := sysctl.ReadFile(routeLocalnetPath)
				routeLocalnetBeforeHostPortBatch = string(raw)
			}
			return nil
		}
		rt := &observeStartRuntime{
			Runtime: world,
			onStart: func() {
				if !observedStart {
					observedStart = true
					raw, _ := sysctl.ReadFile(routeLocalnetPath)
					routeLocalnetAtStartTask = string(raw)
				}
			},
		}

		deps := runtimeDeps{
			checkCgroupV2: func() error { return nil },
			signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
				return context.WithCancel(p)
			},
			buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) {
				return fakeNft, nil
			},
			buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
				return rt, world, &cni100Wrapper{inner: world, ips: []string{"10.40.0.10/24"}}, nil, nil
			},
			clock:  node.RealClock(),
			rand:   sim.NewDetRand(11),
			net:    env.net,
			disk:   disk,
			sysctl: sysctl,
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
		if err := world.AssertClean(); err != nil {
			t.Fatal(err)
		}

		scripts := fakeNft.Scripts()
		if len(scripts) != 3 {
			t.Fatalf("nft batch count = %d, want 3 (baseline, host-ports, revert)", len(scripts))
		}
		if strings.Contains(scripts[0], "chain nat_output {") {
			t.Fatalf("initial baseline batch should not have NAT chains:\n%s", scripts[0])
		}
		hpBatch := scripts[1]
		for _, wantLine := range []string{
			`iifname "nbr-*" ip daddr 127.0.0.0/8 ct direction original drop`,
			`chain forward_dispatch {`,
			`ip daddr 10.40.0.10 tcp dport 8443 jump tenant_alpha_in`,
			`ip daddr 127.0.0.1 fib daddr type local tcp dport 18080 dnat ip to 10.40.0.10:8080`,
			`ip daddr 192.0.2.10 fib daddr type local tcp dport 18443 dnat ip to 10.40.0.10:8443`,
			`ip saddr 127.0.0.0/8 oifname "` + alphaBr + `" ct status dnat masquerade`,
			`iifname "` + alphaBr + `" oifname "` + alphaBr + `" ct status dnat masquerade`,
			`ct status dnat return`,
		} {
			if !strings.Contains(hpBatch, wantLine) {
				t.Fatalf("host-port nft batch missing %q:\n%s", wantLine, hpBatch)
			}
		}
		if strings.Contains(hpBatch, "9090") {
			t.Fatalf("informational containerPort 9090 without hostPort must not appear in nft batch:\n%s", hpBatch)
		}
		if routeLocalnetBeforeHostPortBatch == "1\n" {
			t.Fatal("route_localnet=1 must not be set before the host-port nft batch is applied")
		}
		if !observedStart || routeLocalnetAtStartTask != "1\n" {
			t.Fatalf("route_localnet at StartTask = %q (observed=%v), want \"1\\n\"", routeLocalnetAtStartTask, observedStart)
		}
		if strings.Contains(scripts[2], "chain nat_output {") {
			t.Fatalf("teardown batch must remove NAT chains:\n%s", scripts[2])
		}
		rawAfter, err := sysctl.ReadFile(routeLocalnetPath)
		if err != nil || string(rawAfter) != "0\n" {
			t.Fatalf("route_localnet after teardown = (%q, %v), want \"0\\n\"", string(rawAfter), err)
		}
		for _, forbidden := range []string{"ipv4/conf/all/route_localnet", "ipv4/conf/default/route_localnet"} {
			if _, err := sysctl.Stat(forbidden); err == nil {
				t.Fatalf("forbidden sysctl %s was written", forbidden)
			}
		}
	})
}

func TestRunMainHostPortsLoopbackAndNonLoopback(t *testing.T) {
	cases := []struct {
		name               string
		hostIP             string
		wantRouteLocalnet1 bool
	}{
		{name: "non_loopback_skips_route_localnet", hostIP: "192.0.2.10", wantRouteLocalnet1: false},
		{name: "wildcard_zero_enables_route_localnet", hostIP: "0.0.0.0", wantRouteLocalnet1: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				env := startWireTestEnv(t, "alpha")
				env.net.SetLocalAddrs(netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.0.2.10"))
				_, fence := env.createPlacedUnit(t, "alpha", "api-0", "node-a", 1, map[string]work.ContainerSpec{
					"app": {
						Order: 10,
						Image: "oci.local/app:v1",
						Ports: map[string]work.ContainerPort{
							"api": {ContainerPort: 8080, Protocol: "tcp", HostPort: int64Ptr(18080), HostIP: tc.hostIP},
						},
					},
				}, true)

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
  id = "api-0"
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
hostPorts {
  allowedRanges "api" {
    min = 18080
    max = 18080
  }
}
`)

				alphaBr := netpol.TenantBridgeName("alpha")
				routeLocalnetPath, err := netpol.RouteLocalnetSysctl(alphaBr)
				if err != nil {
					t.Fatalf("RouteLocalnetSysctl: %v", err)
				}
				sysctl := sim.NewMemDisk()
				if err := sysctl.MkdirAll("ipv4/conf/"+alphaBr, 0o755); err != nil {
					t.Fatalf("MkdirAll: %v", err)
				}

				f := nodesim.DefaultFaults()
				f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
					return nodesim.TaskScript{RunDuration: 10 * time.Millisecond, ExitCode: 0}
				}
				world := nodesim.NewWorld(node.RealClock(), 2, f)
				var atStart string
				rt := &observeStartRuntime{
					Runtime: world,
					onStart: func() {
						raw, _ := sysctl.ReadFile(routeLocalnetPath)
						atStart = string(raw)
					},
				}
				fakeNft := &netpol.FakeNftRunner{}
				deps := runtimeDeps{
					checkCgroupV2: func() error { return nil },
					signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
						return context.WithCancel(p)
					},
					buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) { return fakeNft, nil },
					buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
						return rt, world, &cni100Wrapper{inner: world, ips: []string{"10.40.0.15/24"}}, nil, nil
					},
					clock:  node.RealClock(),
					rand:   sim.NewDetRand(11),
					net:    env.net,
					disk:   disk,
					sysctl: sysctl,
				}
				var stdout, stderr bytes.Buffer
				args := []string{
					"-config", "/sim/cfg.lkal",
					"-control-plane", env.baseURL,
					"-node-name", "node-a",
					"-unit-uid", fence.UnitUID,
					"-placement-epoch", "1",
					"-unit-generation", "1",
				}
				if code := runMain(context.Background(), args, &stdout, &stderr, deps); code != 0 {
					t.Fatalf("exit code = %d, want 0 (stderr=%s)", code, stderr.String())
				}
				if tc.wantRouteLocalnet1 {
					if atStart != "1\n" {
						t.Fatalf("route_localnet at start = %q, want \"1\\n\"", atStart)
					}
					after, err := sysctl.ReadFile(routeLocalnetPath)
					if err != nil || string(after) != "0\n" {
						t.Fatalf("route_localnet after teardown = (%q, %v), want \"0\\n\"", string(after), err)
					}
				} else {
					if _, err := sysctl.Stat(routeLocalnetPath); err == nil {
						t.Fatalf("non-loopback hostIP must not write %s", routeLocalnetPath)
					}
				}
				if err := world.AssertClean(); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestRunMainHostPortsFailClosedAllowedRangesCrossNodeAndRollback(t *testing.T) {
	const policyBody = `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/16"]
}
`
	preflightCases := []struct {
		name         string
		hostPortsCfg string
		wantErr      string
	}{
		{
			name:         "omitted_hostPorts_denies_all",
			hostPortsCfg: "",
			wantErr:      "HostPortNotAllowed",
		},
		{
			name:         "empty_allowedRanges_denies_all",
			hostPortsCfg: "hostPorts { allowedRanges {} }\n",
			wantErr:      "HostPortNotAllowed",
		},
		{
			name:         "port_outside_allowedRanges",
			hostPortsCfg: "hostPorts { allowedRanges \"r\" { min = 19000, max = 19999 } }\n",
			wantErr:      "HostPortNotAllowed",
		},
		{
			name:         "protocol_outside_allowedRanges",
			hostPortsCfg: "hostPorts { allowedRanges \"r\" { min = 18000, max = 18999, protocols = [.udp] } }\n",
			wantErr:      "HostPortNotAllowed",
		},
	}

	for _, tc := range preflightCases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				env := startWireTestEnv(t, "alpha")
				_, fence := env.createPlacedUnit(t, "alpha", "web-0", "node-a", 1, map[string]work.ContainerSpec{
					"app": {
						Order: 10,
						Image: "oci.local/app:v1",
						Ports: map[string]work.ContainerPort{
							"http": {ContainerPort: 8080, Protocol: "tcp", HostPort: int64Ptr(18080)},
						},
					},
				}, true)

				disk := sim.NewMemDisk()
				writeMemFile(t, disk, "/sim/netpol.lkal", policyBody)
				writeMemFile(t, disk, "/sim/cfg.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.1.0/24", gateway = "10.40.1.1" } }
unit {
  id = "web-0"
  tenant = "alpha"
  restart = .never
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
netpol { policyFile = "/sim/netpol.lkal" }
`+tc.hostPortsCfg)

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
					rand:   sim.NewDetRand(11),
					net:    env.net,
					disk:   disk,
					sysctl: sim.NewMemDisk(),
				}
				var stdout, stderr bytes.Buffer
				args := []string{
					"-config", "/sim/cfg.lkal",
					"-control-plane", env.baseURL,
					"-node-name", "node-a",
					"-unit-uid", fence.UnitUID,
					"-placement-epoch", "1",
					"-unit-generation", "1",
				}
				if code := runMain(context.Background(), args, &stdout, &stderr, deps); code != 1 {
					t.Fatalf("exit code = %d, want 1 (stderr=%s)", code, stderr.String())
				}
				if fakeNft.CallCount() != 0 || adaptersCalled {
					t.Fatalf("must fail closed before nft/adapters: nftCalls=%d adaptersCalled=%v", fakeNft.CallCount(), adaptersCalled)
				}
				if !strings.Contains(stderr.String(), tc.wantErr) {
					t.Fatalf("stderr = %q, want substring %q", stderr.String(), tc.wantErr)
				}
			})
		})
	}

	t.Run("cross_node_unitIP_outside_localSubnet_fails_closed_and_cleans_up", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			_, fence := env.createPlacedUnit(t, "alpha", "web-0", "node-a", 1, map[string]work.ContainerSpec{
				"app": {
					Order: 10,
					Image: "oci.local/app:v1",
					Ports: map[string]work.ContainerPort{
						"http": {ContainerPort: 8080, Protocol: "tcp", HostPort: int64Ptr(18080)},
					},
				},
			}, true)

			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/netpol.lkal", policyBody)
			writeMemFile(t, disk, "/sim/cfg.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.1.0/24", gateway = "10.40.1.1" } }
unit {
  id = "web-0"
  tenant = "alpha"
  restart = .never
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
netpol { policyFile = "/sim/netpol.lkal" }
hostPorts { allowedRanges "app" { min = 18000, max = 18999 } }
`)
			world := nodesim.NewWorld(node.RealClock(), 2, nodesim.DefaultFaults())
			fakeNft := &netpol.FakeNftRunner{}
			sysctl := sim.NewMemDisk()
			alphaBr := netpol.TenantBridgeName("alpha")
			if err := sysctl.MkdirAll("ipv4/conf/"+alphaBr, 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) { return fakeNft, nil },
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					// Return an IP in alpha's cluster CIDR (10.40.0.0/16) but outside this node's local subnet (10.40.1.0/24).
					return world, world, &cni100Wrapper{inner: world, ips: []string{"10.40.9.10/24"}}, nil, nil
				},
				clock:  node.RealClock(),
				rand:   sim.NewDetRand(11),
				net:    env.net,
				disk:   disk,
				sysctl: sysctl,
			}
			var stdout, stderr bytes.Buffer
			args := []string{
				"-config", "/sim/cfg.lkal",
				"-control-plane", env.baseURL,
				"-node-name", "node-a",
				"-unit-uid", fence.UnitUID,
				"-placement-epoch", "1",
				"-unit-generation", "1",
			}
			if code := runMain(context.Background(), args, &stdout, &stderr, deps); code != 1 {
				t.Fatalf("exit code = %d, want 1 (stderr=%s)", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), "outside local subnets") {
				t.Fatalf("stderr = %q, want cross-node rejection", stderr.String())
			}
			if fakeNft.CallCount() != 1 {
				t.Fatalf("nft calls = %d, want 1 (only baseline; host-port batch rejected before exec)", fakeNft.CallCount())
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("route_localnet_write_failure_rolls_back_nft_batch", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			_, fence := env.createPlacedUnit(t, "alpha", "web-0", "node-a", 1, map[string]work.ContainerSpec{
				"app": {
					Order: 10,
					Image: "oci.local/app:v1",
					Ports: map[string]work.ContainerPort{
						"http": {ContainerPort: 8080, Protocol: "tcp", HostPort: int64Ptr(18080)},
					},
				},
			}, true)

			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/netpol.lkal", policyBody)
			writeMemFile(t, disk, "/sim/cfg.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.1.0/24", gateway = "10.40.1.1" } }
unit {
  id = "web-0"
  tenant = "alpha"
  restart = .never
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
netpol { policyFile = "/sim/netpol.lkal" }
hostPorts { allowedRanges "app" { min = 18000, max = 18999 } }
`)
			world := nodesim.NewWorld(node.RealClock(), 2, nodesim.DefaultFaults())
			fakeNft := &netpol.FakeNftRunner{}
			// Leave sysctl without ipv4/conf/<br> so SetBridgeRouteLocalnet fails with fs.ErrNotExist.
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) { return fakeNft, nil },
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return world, world, &cni100Wrapper{inner: world, ips: []string{"10.40.1.10/24"}}, nil, nil
				},
				clock:  node.RealClock(),
				rand:   sim.NewDetRand(11),
				net:    env.net,
				disk:   disk,
				sysctl: sim.NewMemDisk(),
			}
			var stdout, stderr bytes.Buffer
			args := []string{
				"-config", "/sim/cfg.lkal",
				"-control-plane", env.baseURL,
				"-node-name", "node-a",
				"-unit-uid", fence.UnitUID,
				"-placement-epoch", "1",
				"-unit-generation", "1",
			}
			if code := runMain(context.Background(), args, &stdout, &stderr, deps); code != 1 {
				t.Fatalf("exit code = %d, want 1 (stderr=%s)", code, stderr.String())
			}
			scripts := fakeNft.Scripts()
			if len(scripts) != 3 {
				t.Fatalf("nft calls = %d, want 3 (baseline, host-port attempt, rollback)", len(scripts))
			}
			if strings.Contains(scripts[2], "chain nat_output {") {
				t.Fatalf("rollback batch must strip host-port NAT chains:\n%s", scripts[2])
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})
}

func TestDeriveHostPortSpecsAndDualStackBindings(t *testing.T) {
	spec := work.UnitSpec{
		Containers: map[string]work.ContainerSpec{
			"app": {
				Order: 10,
				Image: "oci.local/app:v1",
				Ports: map[string]work.ContainerPort{
					"v4":   {ContainerPort: 8080, Protocol: "tcp", HostPort: int64Ptr(18080)},
					"v6":   {ContainerPort: 5353, Protocol: "udp", HostPort: int64Ptr(15353), HostIP: "::"},
					"info": {ContainerPort: 9090, Protocol: "tcp"},
				},
			},
		},
	}
	portSpecs, err := deriveHostPortSpecsFromWorkUnit(spec)
	if err != nil {
		t.Fatalf("deriveHostPortSpecsFromWorkUnit: %v", err)
	}
	rawCNI, err := json.Marshal(cni.Result{
		CNIVersion: cni.CNIVersion,
		IPs: []cni.IPConfig{
			{Address: "fd00:40::10/64"},
			{Address: "10.40.0.10/24"},
		},
	})
	if err != nil {
		t.Fatalf("Marshal CNI result: %v", err)
	}
	unitIPs, err := parseCNIUnitIPs(rawCNI)
	if err != nil {
		t.Fatalf("parseCNIUnitIPs: %v", err)
	}
	if len(unitIPs) != 2 || unitIPs[0] != netip.MustParseAddr("10.40.0.10") || unitIPs[1] != netip.MustParseAddr("fd00:40::10") {
		t.Fatalf("unitIPs = %v, want [10.40.0.10 fd00:40::10]", unitIPs)
	}
	bindings, err := deriveHostPortBindings("alpha", unitIPs, portSpecs)
	if err != nil {
		t.Fatalf("deriveHostPortBindings: %v", err)
	}
	if len(bindings) != 2 {
		t.Fatalf("len(bindings) = %d, want 2", len(bindings))
	}
	if bindings[0].HostIP != netip.MustParseAddr("127.0.0.1") || bindings[0].UnitIP != netip.MustParseAddr("10.40.0.10") || bindings[0].HostPort != 18080 {
		t.Fatalf("bindings[0] = %+v", bindings[0])
	}
	if bindings[1].HostIP != netip.MustParseAddr("::") || bindings[1].UnitIP != netip.MustParseAddr("fd00:40::10") || bindings[1].Protocol != hostport.ProtocolUDP {
		t.Fatalf("bindings[1] = %+v", bindings[1])
	}

	// Missing IPv6 unit IP fails closed with ErrFamilyMismatch.
	if _, err := deriveHostPortBindings("alpha", []netip.Addr{netip.MustParseAddr("10.40.0.10")}, portSpecs); !errors.Is(err, hostport.ErrFamilyMismatch) {
		t.Fatalf("missing IPv6 unit IP err = %v, want ErrFamilyMismatch", err)
	}
}

func TestRunMainHostPortsRejectsListenPortOverlapAtStartup(t *testing.T) {
	nodeListeners := []hostport.ListenPort{
		{Name: "network.wireguard.listenPort", Proto: hostport.ProtocolUDP, Port: 51820},
		{Name: "liveness.listenAddr", Proto: hostport.ProtocolTCP, Port: 10445},
		{Name: "logs.listenAddr", Proto: hostport.ProtocolTCP, Port: 10446},
		{Name: "healthListen.addr", Proto: hostport.ProtocolTCP, Port: 10447},
		{Name: "dns", Proto: hostport.ProtocolUDP, Port: 53},
		{Name: "dns", Proto: hostport.ProtocolTCP, Port: 53},
	}

	cases := []struct {
		name         string
		hostPortsCfg string
		wantCode     int
		wantErrSub   string
	}{
		{
			name:         "overlap_liveness_tcp_fails_closed_before_adapters",
			hostPortsCfg: "hostPorts { allowedRanges \"bad\" { min = 10440, max = 10450, protocols = [.tcp] } }\n",
			wantCode:     1,
			wantErrSub:   "liveness.listenAddr",
		},
		{
			name:         "overlap_logs_tcp_fails_closed",
			hostPortsCfg: "hostPorts { allowedRanges \"bad\" { min = 10446, max = 10446, protocols = [.tcp] } }\n",
			wantCode:     1,
			wantErrSub:   "logs.listenAddr",
		},
		{
			name:         "overlap_health_tcp_omitted_protocols_fails_closed",
			hostPortsCfg: "hostPorts { allowedRanges \"bad\" { min = 10447, max = 10447 } }\n",
			wantCode:     1,
			wantErrSub:   "healthListen.addr",
		},
		{
			name:         "overlap_wireguard_udp_omitted_protocols_fails_closed",
			hostPortsCfg: "hostPorts { allowedRanges \"bad\" { min = 51820, max = 51820 } }\n",
			wantCode:     1,
			wantErrSub:   "network.wireguard.listenPort",
		},
		{
			name:         "overlap_dns_53_fails_closed",
			hostPortsCfg: "hostPorts { allowedRanges \"bad\" { min = 50, max = 60, protocols = [.udp] } }\n",
			wantCode:     1,
			wantErrSub:   "dns",
		},
		{
			name:         "different_protocol_on_wireguard_port_allowed",
			hostPortsCfg: "hostPorts { allowedRanges \"ok\" { min = 51820, max = 51820, protocols = [.tcp] } }\n",
			wantCode:     0,
		},
		{
			name:         "disjoint_range_allowed",
			hostPortsCfg: "hostPorts { allowedRanges \"ok\" { min = 18000, max = 18999 } }\n",
			wantCode:     0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				disk := sim.NewMemDisk()
				writeMemFile(t, disk, "/sim/netpol.lkal", `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
}
`)
				// Unit declares no hostPorts to prove listener overlap is rejected at startup config validation.
				writeMemFile(t, disk, "/sim/cfg.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit {
  id = "web-0"
  tenant = "alpha"
  restart = .never
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
netpol { policyFile = "/sim/netpol.lkal" }
`+tc.hostPortsCfg)

				f := nodesim.DefaultFaults()
				f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
					return nodesim.TaskScript{RunDuration: 5 * time.Millisecond, ExitCode: 0}
				}
				world := nodesim.NewWorld(node.RealClock(), 2, f)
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
						return world, world, world, nil, nil
					},
					clock:       node.RealClock(),
					disk:        disk,
					sysctl:      sim.NewMemDisk(),
					listenPorts: nodeListeners,
				}

				var stdout, stderr bytes.Buffer
				code := runMain(context.Background(), []string{"-config", "/sim/cfg.lkal"}, &stdout, &stderr, deps)
				if code != tc.wantCode {
					t.Fatalf("exit code = %d, want %d (stderr=%s)", code, tc.wantCode, stderr.String())
				}
				if tc.wantCode != 0 {
					if fakeNft.CallCount() != 0 || adaptersCalled {
						t.Fatalf("must fail closed before netpol/adapters: nftCalls=%d adaptersCalled=%v", fakeNft.CallCount(), adaptersCalled)
					}
					if !strings.Contains(stderr.String(), tc.wantErrSub) || !strings.Contains(stderr.String(), hostport.ErrListenPortOverlap.Error()) {
						t.Fatalf("stderr = %q, want %q and %q", stderr.String(), tc.wantErrSub, hostport.ErrListenPortOverlap.Error())
					}
				} else if err := world.AssertClean(); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestRunMainDefaultDepsRejectsDNS53Overlap(t *testing.T) {
	cases := []struct {
		name         string
		hostPortsCfg string
		wantProto    string
	}{
		{
			name:         "dns_53_tcp",
			hostPortsCfg: "hostPorts { allowedRanges \"bad\" { min = 53, max = 53, protocols = [.tcp] } }\n",
			wantProto:    "tcp/53",
		},
		{
			name:         "dns_53_udp",
			hostPortsCfg: "hostPorts { allowedRanges \"bad\" { min = 53, max = 53, protocols = [.udp] } }\n",
			wantProto:    "udp/53",
		},
		{
			name:         "dns_53_omitted_protocols",
			hostPortsCfg: "hostPorts { allowedRanges \"bad\" { min = 50, max = 60 } }\n",
			wantProto:    "/53",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/netpol.lkal", `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
}
`)
			writeMemFile(t, disk, "/sim/cfg.lkal", `@lkal "0.1"
containerd { socket = "/nonexistent/containerd.sock" }
cni { ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit {
  id = "web-0"
  tenant = "alpha"
  restart = .never
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
netpol { policyFile = "/sim/netpol.lkal", nftBin = "/nonexistent/nft" }
`+tc.hostPortsCfg)

			deps := defaultDeps()
			deps.checkCgroupV2 = func() error { return nil }
			deps.disk = disk

			var stdout, stderr bytes.Buffer
			code := runMain(context.Background(), []string{"-config", "/sim/cfg.lkal"}, &stdout, &stderr, deps)
			if code != 1 {
				t.Fatalf("exit code = %d, want 1 (stderr=%s)", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), hostport.ErrListenPortOverlap.Error()) ||
				!strings.Contains(stderr.String(), "dns") ||
				!strings.Contains(stderr.String(), tc.wantProto) {
				t.Fatalf("stderr = %q, want %q, %q, and %q", stderr.String(), hostport.ErrListenPortOverlap.Error(), "dns", tc.wantProto)
			}
		})
	}
}

func TestRunMainHostPortsSourcePolicy(t *testing.T) {
	cases := []struct {
		name             string
		configPortsBlock string
		withControlPlane bool
		unitPorts        map[string]work.ContainerPort
		wantCode         int
		wantErrSub       string
		wantNFTCalls     int
		wantDNATLine     string
	}{
		{
			name: "config_declares_host_port_standalone_fails_closed",
			configPortsBlock: `
    ports "http" {
      containerPort = 8080
      hostPort = 18080
    }`,
			withControlPlane: false,
			wantCode:         1,
			wantErrSub:       "unit.containers.app.ports",
		},
		{
			name: "config_declares_container_port_only_standalone_fails_closed",
			configPortsBlock: `
    ports "metrics" {
      containerPort = 9090
    }`,
			withControlPlane: false,
			wantCode:         1,
			wantErrSub:       "unit.containers.app.ports",
		},
		{
			name: "config_declares_ports_with_control_plane_fails_closed",
			configPortsBlock: `
    ports "http" {
      containerPort = 8080
      hostPort = 18080
    }`,
			withControlPlane: true,
			unitPorts: map[string]work.ContainerPort{
				"http": {ContainerPort: 8080, Protocol: "tcp", HostPort: int64Ptr(18081)},
			},
			wantCode:   1,
			wantErrSub: "unit.containers.app.ports",
		},
		{
			name:             "control_plane_supplies_unit_with_ports",
			withControlPlane: true,
			unitPorts: map[string]work.ContainerPort{
				"http": {ContainerPort: 8080, Protocol: "tcp", HostPort: int64Ptr(18080)},
			},
			wantCode:     0,
			wantNFTCalls: 3,
			wantDNATLine: `ip daddr 127.0.0.1 fib daddr type local tcp dport 18080 dnat ip to 10.40.0.10:8080`,
		},
		{
			name:             "neither_supplies_ports_standalone",
			withControlPlane: false,
			wantCode:         0,
			wantNFTCalls:     1,
		},
		{
			name:             "neither_supplies_ports_with_control_plane",
			withControlPlane: true,
			wantCode:         0,
			wantNFTCalls:     1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				args := []string{"-config", "/sim/cfg.lkal"}
				var envNet sim.Net
				if tc.withControlPlane {
					env := startWireTestEnv(t, "alpha")
					envNet = env.net
					_, fence := env.createPlacedUnit(t, "alpha", "web-0", "node-a", 1, map[string]work.ContainerSpec{
						"app": {
							Order: 10,
							Image: "oci.local/app:v1",
							Ports: tc.unitPorts,
						},
					}, true)
					args = append(args,
						"-control-plane", env.baseURL,
						"-node-name", "node-a",
						"-unit-uid", fence.UnitUID,
						"-placement-epoch", "1",
						"-unit-generation", "1",
					)
				}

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
  id = "web-0"
  tenant = "alpha"
  restart = .never
  containers "app" {
    order = 10
    image = "oci.local/app:v1"`+tc.configPortsBlock+`
  }
}
netpol { policyFile = "/sim/netpol.lkal" }
hostPorts {
  allowedRanges "app" {
    min = 18000
    max = 18999
    protocols = [.tcp]
  }
}
`)

				alphaBr := netpol.TenantBridgeName("alpha")
				sysctl := sim.NewMemDisk()
				if err := sysctl.MkdirAll("ipv4/conf/"+alphaBr, 0o755); err != nil {
					t.Fatalf("MkdirAll sysctl: %v", err)
				}

				f := nodesim.DefaultFaults()
				f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
					return nodesim.TaskScript{RunDuration: 10 * time.Millisecond, ExitCode: 0}
				}
				world := nodesim.NewWorld(node.RealClock(), 2, f)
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
						return world, world, &cni100Wrapper{inner: world, ips: []string{"10.40.0.10/24"}}, nil, nil
					},
					clock:  node.RealClock(),
					rand:   sim.NewDetRand(13),
					net:    envNet,
					disk:   disk,
					sysctl: sysctl,
				}

				var stdout, stderr bytes.Buffer
				code := runMain(context.Background(), args, &stdout, &stderr, deps)
				if code != tc.wantCode {
					t.Fatalf("exit code = %d, want %d (stderr=%s)", code, tc.wantCode, stderr.String())
				}
				if tc.wantCode != 0 {
					if fakeNft.CallCount() != 0 || adaptersCalled {
						t.Fatalf("must fail closed before netpol/adapters: nftCalls=%d adaptersCalled=%v", fakeNft.CallCount(), adaptersCalled)
					}
					if !strings.Contains(stderr.String(), tc.wantErrSub) {
						t.Fatalf("stderr = %q, want substring %q", stderr.String(), tc.wantErrSub)
					}
					return
				}
				if err := world.AssertClean(); err != nil {
					t.Fatal(err)
				}
				scripts := fakeNft.Scripts()
				if len(scripts) != tc.wantNFTCalls {
					t.Fatalf("nft batch count = %d, want %d", len(scripts), tc.wantNFTCalls)
				}
				if tc.wantDNATLine != "" {
					if !strings.Contains(scripts[1], tc.wantDNATLine) {
						t.Fatalf("host-port nft batch missing %q:\n%s", tc.wantDNATLine, scripts[1])
					}
					if strings.Contains(scripts[2], "chain nat_output {") {
						t.Fatalf("teardown batch must remove NAT chains:\n%s", scripts[2])
					}
				} else if strings.Contains(scripts[0], "chain nat_output {") {
					t.Fatalf("expected no host-port NAT chains:\n%s", scripts[0])
				}
			})
		})
	}
}

func TestRunMainDefaultDepsDerivesListenPortsFromConfig(t *testing.T) {
	cases := []struct {
		name        string
		extraCfg    string
		wantCode    int
		wantErrSubs []string
	}{
		{
			name:        "default_wireguard_51820_udp_rejected",
			extraCfg:    "hostPorts { allowedRanges \"wg\" { min = 51820, max = 51820, protocols = [.udp] } }\n",
			wantCode:    1,
			wantErrSubs: []string{hostport.ErrListenPortOverlap.Error(), "network.wireguard.listenPort", "udp/51820"},
		},
		{
			name:        "default_wireguard_51820_omitted_protocols_rejected",
			extraCfg:    "hostPorts { allowedRanges \"wg\" { min = 51800, max = 51850 } }\n",
			wantCode:    1,
			wantErrSubs: []string{hostport.ErrListenPortOverlap.Error(), "network.wireguard.listenPort", "udp/51820"},
		},
		{
			name:     "default_wireguard_51820_tcp_only_allowed",
			extraCfg: "hostPorts { allowedRanges \"wg-tcp\" { min = 51820, max = 51820, protocols = [.tcp] } }\n",
			wantCode: 0,
		},
		{
			name: "custom_wireguard_port_rejected",
			extraCfg: `network { wireguard { listenPort = 51821 } }
hostPorts { allowedRanges "wg" { min = 51821, max = 51821, protocols = [.udp] } }
`,
			wantCode:    1,
			wantErrSubs: []string{hostport.ErrListenPortOverlap.Error(), "network.wireguard.listenPort", "udp/51821"},
		},
		{
			name: "custom_wireguard_port_frees_old_default_51820_udp",
			extraCfg: `network { wireguard { listenPort = 51821 } }
hostPorts { allowedRanges "old-wg" { min = 51820, max = 51820, protocols = [.udp] } }
`,
			wantCode: 0,
		},
		{
			name:        "default_healthListen_10447_tcp_rejected",
			extraCfg:    "hostPorts { allowedRanges \"hl\" { min = 10447, max = 10447, protocols = [.tcp] } }\n",
			wantCode:    1,
			wantErrSubs: []string{hostport.ErrListenPortOverlap.Error(), "healthListen.addr", "tcp/10447"},
		},
		{
			name:        "default_healthListen_10447_omitted_protocols_rejected",
			extraCfg:    "hostPorts { allowedRanges \"hl\" { min = 10440, max = 10450 } }\n",
			wantCode:    1,
			wantErrSubs: []string{hostport.ErrListenPortOverlap.Error(), "healthListen.addr", "tcp/10447"},
		},
		{
			name:     "default_healthListen_10447_udp_only_allowed",
			extraCfg: "hostPorts { allowedRanges \"hl-udp\" { min = 10447, max = 10447, protocols = [.udp] } }\n",
			wantCode: 0,
		},
		{
			name: "custom_healthListen_addr_rejected",
			extraCfg: `healthListen { addr = "127.0.0.1:20447" }
hostPorts { allowedRanges "hl" { min = 20447, max = 20447, protocols = [.tcp] } }
`,
			wantCode:    1,
			wantErrSubs: []string{hostport.ErrListenPortOverlap.Error(), "healthListen.addr", "tcp/20447"},
		},
		{
			name: "custom_healthListen_addr_frees_old_default_10447_tcp",
			extraCfg: `healthListen { addr = "127.0.0.1:20447" }
hostPorts { allowedRanges "old-hl" { min = 10447, max = 10447, protocols = [.tcp] } }
`,
			wantCode: 0,
		},
		{
			name: "configured_liveness_listenAddr_tcp_rejected",
			extraCfg: `liveness {
  endpoints = ["https://10.0.0.1:10444"]
  listenAddr = "0.0.0.0:10445"
  advertiseAddr = "192.0.2.10:10445"
}
hostPorts { allowedRanges "lv" { min = 10445, max = 10445, protocols = [.tcp] } }
`,
			wantCode:    1,
			wantErrSubs: []string{hostport.ErrListenPortOverlap.Error(), "liveness.listenAddr", "tcp/10445"},
		},
		{
			name: "configured_liveness_listenAddr_udp_only_allowed",
			extraCfg: `liveness {
  endpoints = ["https://10.0.0.1:10444"]
  listenAddr = "0.0.0.0:10445"
  advertiseAddr = "192.0.2.10:10445"
}
hostPorts { allowedRanges "lv-udp" { min = 10445, max = 10445, protocols = [.udp] } }
`,
			wantCode: 0,
		},
		{
			name: "configured_logs_listenAddr_tcp_rejected",
			extraCfg: `logs {
  listenAddr = "[::]:10446"
  advertiseAddr = "[fd00::10]:10446"
}
hostPorts { allowedRanges "lg" { min = 10446, max = 10446 } }
`,
			wantCode:    1,
			wantErrSubs: []string{hostport.ErrListenPortOverlap.Error(), "logs.listenAddr", "tcp/10446"},
		},
		{
			name: "configured_logs_listenAddr_udp_only_allowed",
			extraCfg: `logs {
  listenAddr = "[::]:10446"
  advertiseAddr = "[fd00::10]:10446"
}
hostPorts { allowedRanges "lg-udp" { min = 10446, max = 10446, protocols = [.udp] } }
`,
			wantCode: 0,
		},
		{
			name: "all_listeners_configured_with_disjoint_ranges_allowed",
			extraCfg: `liveness {
  endpoints = ["https://10.0.0.1:10444"]
  listenAddr = ":10445"
  advertiseAddr = "192.0.2.10:10445"
}
logs {
  listenAddr = ":10446"
  advertiseAddr = "192.0.2.10:10446"
}
healthListen { addr = "127.0.0.1:10447" }
network { wireguard { listenPort = 51820 } }
hostPorts {
  allowedRanges "app" { min = 18000, max = 18999 }
}
`,
			wantCode: 0,
		},
		{
			name: "dns_53_still_rejected_with_all_custom_listeners",
			extraCfg: `liveness {
  endpoints = ["https://10.0.0.1:10444"]
  listenAddr = ":10445"
  advertiseAddr = "192.0.2.10:10445"
}
logs {
  listenAddr = ":10446"
  advertiseAddr = "192.0.2.10:10446"
}
healthListen { addr = "127.0.0.1:20447" }
network { wireguard { listenPort = 51821 } }
hostPorts { allowedRanges "bad-dns" { min = 53, max = 53, protocols = [.udp] } }
`,
			wantCode:    1,
			wantErrSubs: []string{hostport.ErrListenPortOverlap.Error(), "dns", "udp/53"},
		},
		{
			name: "wildcard_liveness_advertiseAddr_rejected_at_startup",
			extraCfg: `liveness {
  endpoints = ["https://10.0.0.1:10444"]
  listenAddr = ":10445"
  advertiseAddr = "0.0.0.0:10445"
}
`,
			wantCode:    1,
			wantErrSubs: []string{"liveness.advertiseAddr", "wildcard"},
		},
		{
			name: "wildcard_logs_advertiseAddr_rejected_at_startup",
			extraCfg: `logs {
  listenAddr = ":10446"
  advertiseAddr = "[::]:10446"
}
`,
			wantCode:    1,
			wantErrSubs: []string{"logs.advertiseAddr", "wildcard"},
		},
		{
			name:        "malformed_healthListen_addr_rejected_at_startup",
			extraCfg:    "healthListen { addr = \"127.0.0.1:0\" }\n",
			wantCode:    1,
			wantErrSubs: []string{"healthListen.addr"},
		},
		{
			name: "colliding_liveness_and_logs_ports_rejected_at_startup",
			extraCfg: `liveness {
  endpoints = ["https://10.0.0.1:10444"]
  listenAddr = "0.0.0.0:10445"
  advertiseAddr = "192.0.2.10:10445"
}
logs {
  listenAddr = "127.0.0.1:10445"
  advertiseAddr = "192.0.2.10:10445"
}
`,
			wantCode:    1,
			wantErrSubs: []string{"collides", "logs.listenAddr", "liveness.listenAddr"},
		},
		{
			name: "non_https_liveness_endpoint_rejected_at_startup",
			extraCfg: `liveness {
  endpoints = ["http://10.0.0.1:10444"]
  listenAddr = ":10445"
  advertiseAddr = "192.0.2.10:10445"
}
`,
			wantCode:    1,
			wantErrSubs: []string{"liveness.endpoints[0]", "https"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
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
  id = "web-0"
  tenant = "alpha"
  restart = .never
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
netpol { policyFile = "/sim/netpol.lkal" }
`+tc.extraCfg)

				f := nodesim.DefaultFaults()
				f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
					return nodesim.TaskScript{RunDuration: 5 * time.Millisecond, ExitCode: 0}
				}
				world := nodesim.NewWorld(node.RealClock(), 2, f)
				fakeNft := &netpol.FakeNftRunner{}
				adaptersCalled := false

				deps := defaultDeps()
				deps.checkCgroupV2 = func() error { return nil }
				deps.signalContext = func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				}
				deps.buildNetpol = func(_ node.NetpolConfig) (netpol.NftRunner, error) { return fakeNft, nil }
				deps.buildAdapters = func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					adaptersCalled = true
					return world, world, world, nil, nil
				}
				deps.disk = disk
				deps.sysctl = sim.NewMemDisk()

				var stdout, stderr bytes.Buffer
				code := runMain(context.Background(), []string{"-config", "/sim/cfg.lkal"}, &stdout, &stderr, deps)
				if code != tc.wantCode {
					t.Fatalf("exit code = %d, want %d (stderr=%s)", code, tc.wantCode, stderr.String())
				}
				if tc.wantCode != 0 {
					if fakeNft.CallCount() != 0 || adaptersCalled {
						t.Fatalf("must fail closed before netpol/adapters: nftCalls=%d adaptersCalled=%v", fakeNft.CallCount(), adaptersCalled)
					}
					for _, sub := range tc.wantErrSubs {
						if !strings.Contains(stderr.String(), sub) {
							t.Fatalf("stderr = %q, want substring %q", stderr.String(), sub)
						}
					}
					return
				}
				if err := world.AssertClean(); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

type hookCNIRunner struct {
	inner     node.CNIRunner
	onLastAdd func()
}

func (h *hookCNIRunner) Count() int { return h.inner.Count() }

func (h *hookCNIRunner) Add(ctx context.Context, step int, containerID, netnsPath string, prevResult []byte) ([]byte, error) {
	if step == h.inner.Count()-1 && h.onLastAdd != nil {
		h.onLastAdd()
	}
	return h.inner.Add(ctx, step, containerID, netnsPath, prevResult)
}

func (h *hookCNIRunner) Del(ctx context.Context, step int, containerID, netnsPath string, prevResult []byte) error {
	return h.inner.Del(ctx, step, containerID, netnsPath, prevResult)
}

func TestRunMainHostPortsLocalAddrPreflightAndTOCTOU(t *testing.T) {
	if defaultDeps().net == nil {
		t.Fatal("defaultDeps().net must not be nil")
	}

	const policyBody = `@lkal "0.1"
tenants "alpha" {
  cidrs = ["10.40.0.0/24"]
}
`
	preflightCases := []struct {
		name         string
		hostIP       string
		hostPortsCfg string
		hasNetpol    bool
		setLocal     bool
		localAddrs   []netip.Addr
		probeErr     error
		wantErrSubs  []string
	}{
		{
			name:         "non_local_ipv4_rejected_before_netpol_and_adapters",
			hostIP:       "192.0.2.10",
			hostPortsCfg: "hostPorts { allowedRanges \"app\" { min = 18000, max = 18999 } }\n",
			hasNetpol:    true,
			wantErrSubs:  []string{"HostIPNotLocal", hostport.ErrHostIPNotLocal.Error()},
		},
		{
			name:         "missing_loopback_rejected_before_netpol_and_adapters",
			hostIP:       "",
			hostPortsCfg: "hostPorts { allowedRanges \"app\" { min = 18000, max = 18999 } }\n",
			hasNetpol:    true,
			setLocal:     true,
			localAddrs:   nil,
			wantErrSubs:  []string{"HostIPNotLocal", hostport.ErrHostIPNotLocal.Error()},
		},
		{
			name:         "disallowed_port_not_masked_by_non_local_hostIP",
			hostIP:       "192.0.2.10",
			hostPortsCfg: "hostPorts { allowedRanges \"app\" { min = 19000, max = 19999 } }\n",
			hasNetpol:    true,
			wantErrSubs:  []string{"HostPortNotAllowed", hostport.ErrHostPortNotAllowed.Error()},
		},
		{
			name:         "tenant_cidr_hostIP_not_masked_by_non_local_hostIP",
			hostIP:       "10.40.0.1",
			hostPortsCfg: "hostPorts { allowedRanges \"app\" { min = 18000, max = 18999 } }\n",
			hasNetpol:    true,
			wantErrSubs:  []string{hostport.ErrInvalidHostIP.Error(), "tenant CIDR"},
		},
		{
			name:         "probe_error_fails_closed_before_netpol_and_adapters",
			hostIP:       "127.0.0.1",
			hostPortsCfg: "hostPorts { allowedRanges \"app\" { min = 18000, max = 18999 } }\n",
			hasNetpol:    true,
			probeErr:     errors.New("interface probe failed"),
			wantErrSubs:  []string{"interface probe failed"},
		},
		{
			name:         "tenanted_missing_netpol_rejected_at_decode_config",
			hostIP:       "127.0.0.1",
			hostPortsCfg: "hostPorts { allowedRanges \"app\" { min = 18000, max = 18999 } }\n",
			hasNetpol:    false,
			probeErr:     errors.New("must not probe when netpol is absent"),
			wantErrSubs:  []string{"netpol"},
		},
	}

	for _, tc := range preflightCases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				env := startWireTestEnv(t, "alpha")
				if tc.setLocal {
					env.net.SetLocalAddrs(tc.localAddrs...)
				}
				if tc.probeErr != nil {
					env.net.SetInterfaceAddrsErr(tc.probeErr)
				}
				_, fence := env.createPlacedUnit(t, "alpha", "web-0", "node-a", 1, map[string]work.ContainerSpec{
					"app": {
						Order: 10,
						Image: "oci.local/app:v1",
						Ports: map[string]work.ContainerPort{
							"http": {ContainerPort: 8080, Protocol: "tcp", HostPort: int64Ptr(18080), HostIP: tc.hostIP},
						},
					},
				}, true)

				disk := sim.NewMemDisk()
				writeMemFile(t, disk, "/sim/netpol.lkal", policyBody)
				netpolCfg := ""
				if tc.hasNetpol {
					netpolCfg = "netpol { policyFile = \"/sim/netpol.lkal\" }\n"
				}
				cfgBody := `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit {
  id = "web-0"
  tenant = "alpha"
  restart = .never
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
` + netpolCfg + tc.hostPortsCfg
				writeMemFile(t, disk, "/sim/cfg.lkal", cfgBody)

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
					rand:   sim.NewDetRand(11),
					net:    env.net,
					disk:   disk,
					sysctl: sim.NewMemDisk(),
				}
				var stdout, stderr bytes.Buffer
				args := []string{
					"-config", "/sim/cfg.lkal",
					"-control-plane", env.baseURL,
					"-node-name", "node-a",
					"-unit-uid", fence.UnitUID,
					"-placement-epoch", "1",
					"-unit-generation", "1",
				}
				if code := runMain(context.Background(), args, &stdout, &stderr, deps); code != 1 {
					t.Fatalf("exit code = %d, want 1 (stderr=%s)", code, stderr.String())
				}
				if fakeNft.CallCount() != 0 || adaptersCalled {
					t.Fatalf("must fail closed before netpol/adapters: nftCalls=%d adaptersCalled=%v", fakeNft.CallCount(), adaptersCalled)
				}
				for _, sub := range tc.wantErrSubs {
					if !strings.Contains(stderr.String(), sub) {
						t.Fatalf("stderr = %q, want substring %q", stderr.String(), sub)
					}
				}
			})
		})
	}

	t.Run("standalone_without_netpol_skips_interface_addrs_probe", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			memNet := sim.NewMemNet()
			memNet.SetInterfaceAddrsErr(errors.New("must not probe when netpol is absent"))
			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/cfg.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit {
  id = "web-0"
  restart = .never
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
`)
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 5 * time.Millisecond, ExitCode: 0}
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
				clock:  node.RealClock(),
				rand:   sim.NewDetRand(11),
				net:    memNet,
				disk:   disk,
				sysctl: sim.NewMemDisk(),
			}
			var stdout, stderr bytes.Buffer
			if code := runMain(context.Background(), []string{"-config", "/sim/cfg.lkal"}, &stdout, &stderr, deps); code != 0 {
				t.Fatalf("exit code = %d, want 0 (stderr=%s)", code, stderr.String())
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("preflight_host_ports_without_netpol_rejects_without_local_addrs", func(t *testing.T) {
		specs := []hostport.PortSpec{{
			Name:          "http",
			ContainerPort: 8080,
			Protocol:      hostport.ProtocolTCP,
			HostPort:      18080,
			HostIP:        "127.0.0.1",
		}}
		allowed := hostport.AllowedRanges{"app": {Min: 18000, Max: 18999}}
		err := preflightHostPorts("alpha", specs, false, nil, nil, allowed, nil)
		if err == nil || !strings.Contains(err.Error(), "netpol") || errors.Is(err, hostport.ErrHostIPNotLocal) {
			t.Fatalf("preflightHostPorts(..., hasNetpol=false, localAddrs=nil) = %v, want missing-netpol error", err)
		}
	})

	t.Run("no_active_host_ports_skips_interface_addrs_probe", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			env := startWireTestEnv(t, "alpha")
			env.net.SetInterfaceAddrsErr(errors.New("must not probe without active hostPorts"))
			_, fence := env.createPlacedUnit(t, "alpha", "web-0", "node-a", 1, map[string]work.ContainerSpec{
				"app": {
					Order: 10,
					Image: "oci.local/app:v1",
					Ports: map[string]work.ContainerPort{
						"metrics": {ContainerPort: 9090, Protocol: "tcp"},
					},
				},
			}, true)

			disk := sim.NewMemDisk()
			writeMemFile(t, disk, "/sim/netpol.lkal", policyBody)
			writeMemFile(t, disk, "/sim/cfg.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit {
  id = "web-0"
  tenant = "alpha"
  restart = .never
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
netpol { policyFile = "/sim/netpol.lkal" }
`)
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 5 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			fakeNft := &netpol.FakeNftRunner{}
			deps := runtimeDeps{
				checkCgroupV2: func() error { return nil },
				signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
					return context.WithCancel(p)
				},
				buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) { return fakeNft, nil },
				buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
					return world, world, world, nil, nil
				},
				clock:  node.RealClock(),
				rand:   sim.NewDetRand(11),
				net:    env.net,
				disk:   disk,
				sysctl: sim.NewMemDisk(),
			}
			var stdout, stderr bytes.Buffer
			args := []string{
				"-config", "/sim/cfg.lkal",
				"-control-plane", env.baseURL,
				"-node-name", "node-a",
				"-unit-uid", fence.UnitUID,
				"-placement-epoch", "1",
				"-unit-generation", "1",
			}
			if code := runMain(context.Background(), args, &stdout, &stderr, deps); code != 0 {
				t.Fatalf("exit code = %d, want 0 (stderr=%s)", code, stderr.String())
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	toctouCases := []struct {
		name       string
		mutateNet  func(*sim.MemNet)
		wantErrSub string
	}{
		{
			name: "address_removed_between_preflight_and_cni_add",
			mutateNet: func(mn *sim.MemNet) {
				mn.SetLocalAddrs(netip.MustParseAddr("127.0.0.1"))
			},
			wantErrSub: hostport.ErrHostIPNotLocal.Error(),
		},
		{
			name: "probe_error_between_preflight_and_cni_add",
			mutateNet: func(mn *sim.MemNet) {
				mn.SetInterfaceAddrsErr(errors.New("re-probe failed"))
			},
			wantErrSub: "re-probe failed",
		},
	}

	for _, tc := range toctouCases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				env := startWireTestEnv(t, "alpha")
				env.net.SetLocalAddrs(netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.0.2.10"))
				_, fence := env.createPlacedUnit(t, "alpha", "web-0", "node-a", 1, map[string]work.ContainerSpec{
					"app": {
						Order: 10,
						Image: "oci.local/app:v1",
						Ports: map[string]work.ContainerPort{
							"edge": {ContainerPort: 8443, Protocol: "tcp", HostPort: int64Ptr(18443), HostIP: "192.0.2.10"},
						},
					},
				}, true)

				disk := sim.NewMemDisk()
				writeMemFile(t, disk, "/sim/netpol.lkal", policyBody)
				writeMemFile(t, disk, "/sim/cfg.lkal", `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.40.0.0/24", gateway = "10.40.0.1" } }
unit {
  id = "web-0"
  tenant = "alpha"
  restart = .never
  containers "app" {
    order = 10
    image = "oci.local/app:v1"
  }
}
netpol { policyFile = "/sim/netpol.lkal" }
hostPorts { allowedRanges "app" { min = 18000, max = 18999 } }
`)
				world := nodesim.NewWorld(node.RealClock(), 2, nodesim.DefaultFaults())
				fakeNft := &netpol.FakeNftRunner{}
				deps := runtimeDeps{
					checkCgroupV2: func() error { return nil },
					signalContext: func(p context.Context) (context.Context, context.CancelFunc) {
						return context.WithCancel(p)
					},
					buildNetpol: func(_ node.NetpolConfig) (netpol.NftRunner, error) { return fakeNft, nil },
					buildAdapters: func(_ node.Config) (node.Runtime, node.NetnsManager, node.CNIRunner, func() error, error) {
						inner := &cni100Wrapper{inner: world, ips: []string{"10.40.0.10/24"}}
						return world, world, &hookCNIRunner{
							inner: inner,
							onLastAdd: func() {
								tc.mutateNet(env.net)
							},
						}, nil, nil
					},
					clock:  node.RealClock(),
					rand:   sim.NewDetRand(11),
					net:    env.net,
					disk:   disk,
					sysctl: sim.NewMemDisk(),
				}
				var stdout, stderr bytes.Buffer
				args := []string{
					"-config", "/sim/cfg.lkal",
					"-control-plane", env.baseURL,
					"-node-name", "node-a",
					"-unit-uid", fence.UnitUID,
					"-placement-epoch", "1",
					"-unit-generation", "1",
				}
				if code := runMain(context.Background(), args, &stdout, &stderr, deps); code != 1 {
					t.Fatalf("exit code = %d, want 1 (stderr=%s)", code, stderr.String())
				}
				if !strings.Contains(stderr.String(), tc.wantErrSub) {
					t.Fatalf("stderr = %q, want substring %q", stderr.String(), tc.wantErrSub)
				}
				if fakeNft.CallCount() != 1 {
					t.Fatalf("nft calls = %d, want 1 (only baseline; host-port batch must not be applied)", fakeNft.CallCount())
				}
				if strings.Contains(fakeNft.LastScript(), "chain nat_output {") {
					t.Fatalf("DNAT batch must not be applied after TOCTOU address removal:\n%s", fakeNft.LastScript())
				}
				if err := world.AssertClean(); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}
