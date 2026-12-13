//go:build linux && nftables

package netpol_test

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Kaikei-e/Nayutar/core/hostport"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/sim"
)

func mustLocalAddrs(t *testing.T) []netip.Addr {
	t.Helper()
	addrs, err := sim.RealNet().InterfaceAddrs()
	if err != nil {
		t.Fatalf("sim.RealNet().InterfaceAddrs(): %v", err)
	}
	return addrs
}

func probeHostTCP(dst netip.Addr, port int, timeout time.Duration) error {
	network := "tcp6"
	if dst.Is4() {
		network = "tcp4"
	}
	conn, err := net.DialTimeout(network, net.JoinHostPort(dst.String(), strconv.Itoa(port)), timeout)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write([]byte("ping")); err != nil {
		return err
	}
	reply := make([]byte, 4)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return err
	}
	if string(reply) != "pong" {
		return fmt.Errorf("unexpected reply %q", string(reply))
	}
	return nil
}

func startHostEchoServer(t *testing.T, addr string) (int, func()) {
	t.Helper()
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatalf("host listen %s: %v", addr, err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				_ = c.SetDeadline(time.Now().Add(2 * time.Second))
				buf := make([]byte, 4)
				if _, err := io.ReadFull(c, buf); err != nil {
					return
				}
				_, _ = c.Write([]byte("pong"))
			}(conn)
		}
	}()
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		t.Fatalf("unexpected listener addr type %T", ln.Addr())
	}
	return tcpAddr.Port, func() {
		_ = ln.Close()
		<-done
	}
}

func enableContainerLoopbackEgress(t *testing.T, netnsPath string) {
	t.Helper()
	ipInNetns(t, netnsPath, "addr", "del", "127.0.0.1/8", "dev", "lo")
	err := runInNetns(netnsPath, func() error {
		return os.WriteFile("/proc/sys/net/ipv4/conf/eth0/route_localnet", []byte("1\n"), 0o644)
	})
	if err != nil {
		t.Fatalf("enable route_localnet in %s: %v", netnsPath, err)
	}
}

func TestNftablesHostPort(t *testing.T) {
	if reexecIsolated(t, "TestNftablesHostPort") {
		return
	}
	l := newLab(t)
	runIP(t, "link", "set", "lo", "up")

	sysctl := newSysctlDisk(t)
	alphaBr := netpol.TenantBridgeName("alpha")
	alphaChain := l.chain("alpha", "10.60.0.0/24", "10.60.0.1")
	betaChain := l.chain("beta", "10.61.0.0/24", "10.61.0.1")
	extChain := l.plainChain("ext", "ext0", "192.0.2.0/24", "192.0.2.1")

	a1 := l.endpoint("alpha-1", alphaChain)
	a2 := l.endpoint("alpha-2", alphaChain)
	aLoop := l.endpoint("alpha-loop", alphaChain)
	b1 := l.endpoint("beta-1", betaChain)
	ext := l.endpoint("ext-1", extChain)

	defer startEchoServerInNetns(t, a1.netnsPath, a1.ip, 8080)()
	defer startEchoServerInNetns(t, a1.netnsPath, a1.ip, 8081)()

	hostOnlyPort, stopHostOnly := startHostEchoServer(t, "127.0.0.1:0")
	defer stopHostOnly()

	enableContainerLoopbackEgress(t, aLoop.netnsPath)
	enableContainerLoopbackEgress(t, ext.netnsPath)

	hostNIC := netip.MustParseAddr("192.0.2.1")
	loopbackIP := netip.MustParseAddr("127.0.0.1")
	const hostPortV4 uint16 = 18080

	allowedRanges := hostport.AllowedRanges{
		"test": {Min: 18000, Max: 18999, Protocols: []hostport.Protocol{hostport.ProtocolTCP}},
	}
	alphaCIDR := mustCIDR(t, "10.60.0.0/24")
	betaCIDR := mustCIDR(t, "10.61.0.0/24")
	extCIDR := mustCIDR(t, "192.0.2.0/24")
	localSubnetsV4 := map[string][]netip.Prefix{
		"alpha": {netip.MustParsePrefix("10.60.0.0/24")},
		"beta":  {netip.MustParsePrefix("10.61.0.0/24")},
	}

	// Baseline: with route_localnet=1 on nbr-alpha and no nftables policy, container traffic to host 127.0.0.1 succeeds.
	if err := netpol.SetBridgeRouteLocalnet(sysctl, alphaBr, true); err != nil {
		t.Fatalf("SetBridgeRouteLocalnet(true): %v", err)
	}
	expectDelivered(t, "baseline before policy: alpha-loop -> host 127.0.0.1", aLoop, aLoop.ip, loopbackIP, hostOnlyPort)

	// 1. Default hostIP=127.0.0.1 + route_localnet=1 + ct direction original positive/negative and mutation test.
	loopbackBundle := netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{
			{Tenant: "alpha", IntraTenant: netpol.IntraTenantAllow, CIDRs: []netpol.Prefix{alphaCIDR}},
			{Tenant: "beta", IntraTenant: netpol.IntraTenantAllow, CIDRs: []netpol.Prefix{betaCIDR}},
		},
	}
	loopbackHP := netpol.HostPortConfig{
		Bindings: []hostport.HostPortBinding{
			{Tenant: "alpha", UnitIP: a1.ip, HostIP: loopbackIP, HostPort: hostPortV4, ContainerPort: 8080, Protocol: hostport.ProtocolTCP},
		},
		LocalSubnets:  localSubnetsV4,
		AllowedRanges: allowedRanges,
		LocalAddrs:    mustLocalAddrs(t),
	}
	cpLoop, err := l.enforcer.ApplyWithHostPorts(l.ctx, loopbackBundle, loopbackHP)
	if err != nil {
		t.Fatalf("ApplyWithHostPorts(loopback): %v", err)
	}
	if err := probeHostTCP(loopbackIP, int(hostPortV4), 2*time.Second); err != nil {
		t.Fatalf("host -> 127.0.0.1:%d failed: %v", hostPortV4, err)
	}
	expectBlocked(t, "alpha-loop -> host 127.0.0.1:hostPort", aLoop, aLoop.ip, loopbackIP, int(hostPortV4))
	expectBlocked(t, "alpha-loop -> host 127.0.0.1:hostOnlyPort", aLoop, aLoop.ip, loopbackIP, hostOnlyPort)

	// 2. External client cannot reach 127.0.0.1:<hostPort> or <hostNIC>:<hostPort> while hostIP=127.0.0.1.
	expectBlocked(t, "ext -> 127.0.0.1:hostPort", ext, ext.ip, loopbackIP, int(hostPortV4))
	expectBlocked(t, "ext -> hostNIC:hostPort when hostIP=127.0.0.1", ext, ext.ip, hostNIC, int(hostPortV4))

	// Mutation check: stripping "ct direction original" from guard_input breaks host -> 127.0.0.1:<hostPort>.
	rendered, err := netpol.RenderNftWithHostPorts(cpLoop, loopbackHP)
	if err != nil {
		t.Fatalf("RenderNftWithHostPorts(loopback): %v", err)
	}
	const guardedLine = `iifname "nbr-*" ip daddr 127.0.0.0/8 ct direction original drop`
	const mutatedLine = `iifname "nbr-*" ip daddr 127.0.0.0/8 drop`
	if !strings.Contains(rendered, guardedLine) {
		t.Fatalf("rendered loopback script missing %q", guardedLine)
	}
	mutated := strings.Replace(rendered, guardedLine, mutatedLine, 1)
	if err := l.runner.ExecBatch(l.ctx, mutated); err != nil {
		t.Fatalf("ExecBatch(mutated): %v", err)
	}
	if err := probeHostTCP(loopbackIP, int(hostPortV4), 400*time.Millisecond); err == nil {
		t.Fatal("host -> 127.0.0.1:hostPort unexpectedly succeeded without ct direction original")
	}
	if err := l.enforcer.ApplyCompiledWithHostPorts(l.ctx, cpLoop, loopbackHP); err != nil {
		t.Fatalf("re-apply unmutated loopback batch: %v", err)
	}
	if err := probeHostTCP(loopbackIP, int(hostPortV4), 2*time.Second); err != nil {
		t.Fatalf("host -> 127.0.0.1:%d failed after restoring ct direction original: %v", hostPortV4, err)
	}
	if err := netpol.SetBridgeRouteLocalnet(sysctl, alphaBr, false); err != nil {
		t.Fatalf("SetBridgeRouteLocalnet(false): %v", err)
	}

	// 3. Non-loopback hostIP=<hostNIC>: default-deny without ingress rule, allowed once PeerKindCIDR ingress rule is added.
	nonLoopbackHP := netpol.HostPortConfig{
		Bindings: []hostport.HostPortBinding{
			{Tenant: "alpha", UnitIP: a1.ip, HostIP: hostNIC, HostPort: hostPortV4, ContainerPort: 8080, Protocol: hostport.ProtocolTCP},
		},
		LocalSubnets:  localSubnetsV4,
		AllowedRanges: allowedRanges,
		LocalAddrs:    mustLocalAddrs(t),
	}
	if _, err := l.enforcer.ApplyWithHostPorts(l.ctx, loopbackBundle, nonLoopbackHP); err != nil {
		t.Fatalf("ApplyWithHostPorts(non-loopback default-deny): %v", err)
	}
	expectBlocked(t, "ext -> hostNIC:hostPort without alpha ingress rule", ext, ext.ip, hostNIC, int(hostPortV4))

	allowExtBundle := netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{
			{
				Tenant:      "alpha",
				IntraTenant: netpol.IntraTenantAllow,
				CIDRs:       []netpol.Prefix{alphaCIDR},
				Rules: []netpol.Rule{
					{Order: 10, Direction: netpol.DirectionIngress, PeerKind: netpol.PeerKindCIDR, PeerCIDR: extCIDR, Protocol: netpol.RuleProtoTCP, HasPorts: true, PortMin: 8080, PortMax: 8080},
				},
			},
			{Tenant: "beta", IntraTenant: netpol.IntraTenantAllow, CIDRs: []netpol.Prefix{betaCIDR}},
		},
	}
	if _, err := l.enforcer.ApplyWithHostPorts(l.ctx, allowExtBundle, nonLoopbackHP); err != nil {
		t.Fatalf("ApplyWithHostPorts(non-loopback ingress allowed): %v", err)
	}
	expectDelivered(t, "ext -> hostNIC:hostPort with alpha ingress rule", ext, ext.ip, hostNIC, int(hostPortV4))
	expectBlocked(t, "ext -> undeclared hostPort hostNIC:18081", ext, ext.ip, hostNIC, 18081)
	expectBlocked(t, "ext -> undeclared port a1:8081", ext, ext.ip, a1.ip, 8081)

	// 4. Cross-tenant beta on nbr-beta and remote-tenant source in @all_tenant_cidrs on ext0 are blocked.
	expectBlocked(t, "beta-1 -> hostNIC:hostPort cross-tenant", b1, b1.ip, hostNIC, int(hostPortV4))
	remoteBeta := netip.MustParseAddr("10.61.0.99")
	addrInNetns(t, ext.netnsPath, remoteBeta.String()+"/32")
	expectBlocked(t, "ext spoofing remote-tenant source -> hostNIC:hostPort", ext, remoteBeta, hostNIC, int(hostPortV4))

	// 5. Same-tenant peer and self hairpin with bridge-nf-call-iptables=0 and no hairpinMode.
	expectDelivered(t, "hairpin peer a2 -> hostNIC:hostPort (intraTenant=allow)", a2, a2.ip, hostNIC, int(hostPortV4))
	expectDelivered(t, "hairpin self a1 -> hostNIC:hostPort (intraTenant=allow)", a1, a1.ip, hostNIC, int(hostPortV4))

	denyIntraBundle := netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{
			{
				Tenant:      "alpha",
				IntraTenant: netpol.IntraTenantDeny,
				CIDRs:       []netpol.Prefix{alphaCIDR},
				Rules: []netpol.Rule{
					{Order: 10, Direction: netpol.DirectionIngress, PeerKind: netpol.PeerKindCIDR, PeerCIDR: extCIDR, Protocol: netpol.RuleProtoTCP, HasPorts: true, PortMin: 8080, PortMax: 8080},
				},
			},
			{Tenant: "beta", IntraTenant: netpol.IntraTenantAllow, CIDRs: []netpol.Prefix{betaCIDR}},
		},
	}
	if _, err := l.enforcer.ApplyWithHostPorts(l.ctx, denyIntraBundle, nonLoopbackHP); err != nil {
		t.Fatalf("ApplyWithHostPorts(intraTenant=deny): %v", err)
	}
	expectBlocked(t, "hairpin peer a2 -> hostNIC:hostPort (intraTenant=deny)", a2, a2.ip, hostNIC, int(hostPortV4))
	expectBlocked(t, "hairpin self a1 -> hostNIC:hostPort (intraTenant=deny)", a1, a1.ip, hostNIC, int(hostPortV4))
	expectDelivered(t, "ext -> hostNIC:hostPort still allowed under intraTenant=deny", ext, ext.ip, hostNIC, int(hostPortV4))

	// 5b. Removing a bound specific hostIP via ip addr del immediately stops DNAT capture via fib daddr type local.
	ephemeralVIP := netip.MustParseAddr("198.51.100.50")
	runIP(t, "addr", "add", ephemeralVIP.String()+"/32", "dev", "ext0")
	runIP(t, "route", "replace", "198.51.100.0/24", "via", ext.ip.String(), "dev", "ext0")
	vipHP := netpol.HostPortConfig{
		Bindings: []hostport.HostPortBinding{
			{Tenant: "alpha", UnitIP: a1.ip, HostIP: ephemeralVIP, HostPort: hostPortV4, ContainerPort: 8080, Protocol: hostport.ProtocolTCP},
		},
		LocalSubnets:  localSubnetsV4,
		AllowedRanges: allowedRanges,
		LocalAddrs:    mustLocalAddrs(t),
	}
	if _, err := l.enforcer.ApplyWithHostPorts(l.ctx, allowExtBundle, vipHP); err != nil {
		t.Fatalf("ApplyWithHostPorts(ephemeral VIP): %v", err)
	}
	expectDelivered(t, "ext -> ephemeralVIP:hostPort while assigned locally", ext, ext.ip, ephemeralVIP, int(hostPortV4))
	if err := probeHostTCP(ephemeralVIP, int(hostPortV4), 2*time.Second); err != nil {
		t.Fatalf("host -> %s:%d failed while assigned locally: %v", ephemeralVIP, hostPortV4, err)
	}
	runIP(t, "addr", "del", ephemeralVIP.String()+"/32", "dev", "ext0")
	expectBlocked(t, "ext -> ephemeralVIP:hostPort after ip addr del", ext, ext.ip, ephemeralVIP, int(hostPortV4))
	if err := probeHostTCP(ephemeralVIP, int(hostPortV4), 400*time.Millisecond); err == nil {
		t.Fatalf("host -> %s:%d unexpectedly captured after ip addr del", ephemeralVIP, hostPortV4)
	}
	vipHP.LocalAddrs = mustLocalAddrs(t)
	if _, err := l.enforcer.ApplyWithHostPorts(l.ctx, allowExtBundle, vipHP); !errors.Is(err, hostport.ErrHostIPNotLocal) {
		t.Fatalf("re-apply after ip addr del err = %v, want ErrHostIPNotLocal", err)
	}
	runIP(t, "route", "del", "198.51.100.0/24", "via", ext.ip.String(), "dev", "ext0")

	// 6. Removing bindings atomically revokes external reachability.
	if _, err := l.enforcer.ApplyWithHostPorts(l.ctx, allowExtBundle, netpol.HostPortConfig{}); err != nil {
		t.Fatalf("ApplyWithHostPorts(empty bindings): %v", err)
	}
	expectBlocked(t, "ext -> hostNIC:hostPort after binding removal", ext, ext.ip, hostNIC, int(hostPortV4))

	// 7. IPv6 non-loopback ULA hostIP -> IPv6 unit, plus fail-closed rejection of ::1.
	runIP(t, "-6", "addr", "add", "fd00:60::1/64", "dev", alphaBr, "nodad")
	runIP(t, "-6", "addr", "add", "fd00:99::1/64", "dev", "ext0", "nodad")
	a1v6 := netip.MustParseAddr("fd00:60::11")
	extV6 := netip.MustParseAddr("fd00:99::11")
	hostV6 := netip.MustParseAddr("fd00:99::1")
	addrInNetns(t, a1.netnsPath, "fd00:60::11/64")
	ipInNetns(t, a1.netnsPath, "-6", "route", "add", "default", "via", "fd00:60::1", "dev", "eth0")
	addrInNetns(t, ext.netnsPath, "fd00:99::11/64")
	ipInNetns(t, ext.netnsPath, "-6", "route", "add", "default", "via", "fd00:99::1", "dev", "eth0")
	defer startEchoServerInNetns(t, a1.netnsPath, a1v6, 8080)()
	time.Sleep(1500 * time.Millisecond)

	alphaV6CIDR := mustCIDR(t, "fd00:60::/64")
	extV6CIDR := mustCIDR(t, "fd00:99::/64")
	localSubnetsDual := map[string][]netip.Prefix{
		"alpha": {netip.MustParsePrefix("10.60.0.0/24"), netip.MustParsePrefix("fd00:60::/64")},
		"beta":  {netip.MustParsePrefix("10.61.0.0/24")},
	}
	v6DenyBundle := netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{
			{Tenant: "alpha", IntraTenant: netpol.IntraTenantAllow, CIDRs: []netpol.Prefix{alphaCIDR, alphaV6CIDR}},
			{Tenant: "beta", IntraTenant: netpol.IntraTenantAllow, CIDRs: []netpol.Prefix{betaCIDR}},
		},
	}
	const hostPortV6 uint16 = 18443

	if _, err := l.enforcer.ApplyWithHostPorts(l.ctx, v6DenyBundle, netpol.HostPortConfig{
		Bindings: []hostport.HostPortBinding{
			{Tenant: "alpha", UnitIP: a1v6, HostIP: netip.MustParseAddr("::1"), HostPort: hostPortV6, ContainerPort: 8080, Protocol: hostport.ProtocolTCP},
		},
		LocalSubnets:  localSubnetsDual,
		AllowedRanges: allowedRanges,
		LocalAddrs:    mustLocalAddrs(t),
	}); !errors.Is(err, hostport.ErrInvalidHostIP) {
		t.Fatalf("IPv6 ::1 hostIP err = %v, want ErrInvalidHostIP", err)
	}

	v6HP := netpol.HostPortConfig{
		Bindings: []hostport.HostPortBinding{
			{Tenant: "alpha", UnitIP: a1v6, HostIP: hostV6, HostPort: hostPortV6, ContainerPort: 8080, Protocol: hostport.ProtocolTCP},
		},
		LocalSubnets:  localSubnetsDual,
		AllowedRanges: allowedRanges,
		LocalAddrs:    mustLocalAddrs(t),
	}
	if _, err := l.enforcer.ApplyWithHostPorts(l.ctx, v6DenyBundle, v6HP); err != nil {
		t.Fatalf("ApplyWithHostPorts(v6 default-deny): %v", err)
	}
	expectBlocked(t, "ext v6 -> hostV6:hostPortV6 without ingress rule", ext, extV6, hostV6, int(hostPortV6))

	v6AllowBundle := netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{
			{
				Tenant:      "alpha",
				IntraTenant: netpol.IntraTenantAllow,
				CIDRs:       []netpol.Prefix{alphaCIDR, alphaV6CIDR},
				Rules: []netpol.Rule{
					{Order: 10, Direction: netpol.DirectionIngress, PeerKind: netpol.PeerKindCIDR, PeerCIDR: extV6CIDR, Protocol: netpol.RuleProtoTCP, HasPorts: true, PortMin: 8080, PortMax: 8080},
				},
			},
			{Tenant: "beta", IntraTenant: netpol.IntraTenantAllow, CIDRs: []netpol.Prefix{betaCIDR}},
		},
	}
	if _, err := l.enforcer.ApplyWithHostPorts(l.ctx, v6AllowBundle, v6HP); err != nil {
		t.Fatalf("ApplyWithHostPorts(v6 ingress allowed): %v", err)
	}
	expectDelivered(t, "ext v6 -> hostV6:hostPortV6 with ingress rule", ext, extV6, hostV6, int(hostPortV6))
	if err := probeHostTCP(hostV6, int(hostPortV6), 2*time.Second); err != nil {
		t.Fatalf("host -> [%s]:%d failed: %v", hostV6, hostPortV6, err)
	}
}
