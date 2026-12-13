package netpol_test

import (
	"errors"
	"math/rand/v2"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/hostport"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/sim"
)

func testHostPortBundle(t *testing.T) *netpol.CompiledPolicy {
	t.Helper()
	cp, cerr := netpol.Compile(netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{
			{
				Tenant:      "alpha",
				IntraTenant: netpol.IntraTenantDeny,
				CIDRs: []netpol.Prefix{
					mustPrefix(t, "10.40.0.0/24"),
					mustPrefix(t, "fd00:40::/64"),
				},
				Rules: []netpol.Rule{
					{Order: 10, Direction: netpol.DirectionEgress, PeerKind: netpol.PeerKindTenant, PeerTenant: "beta", Protocol: netpol.RuleProtoTCP, HasPorts: true, PortMin: 8080, PortMax: 8080},
					{Order: 20, Direction: netpol.DirectionIngress, PeerKind: netpol.PeerKindCIDR, PeerCIDR: mustPrefix(t, "198.51.100.0/24"), Protocol: netpol.RuleProtoTCP, HasPorts: true, PortMin: 8080, PortMax: 8080},
					{Order: 30, Direction: netpol.DirectionIngress, PeerKind: netpol.PeerKindCIDR, PeerCIDR: mustPrefix(t, "2001:db8:99::/64"), Protocol: netpol.RuleProtoUDP, HasPorts: true, PortMin: 5353, PortMax: 5353},
				},
			},
			{
				Tenant:      "beta",
				IntraTenant: netpol.IntraTenantAllow,
				CIDRs:       []netpol.Prefix{mustPrefix(t, "10.41.0.0/24")},
			},
		},
	})
	if cerr != nil {
		t.Fatalf("Compile: %v", cerr)
	}
	return cp
}

func TestRenderNftWithHostPortsEmptyMatchesRenderNft(t *testing.T) {
	bundles := []*netpol.CompiledPolicy{
		testHostPortBundle(t),
	}
	allowCP, cerr := netpol.Compile(netpol.PolicyBundle{Tenants: twoTenantTenants(t, netpol.IntraTenantAllow)})
	if cerr != nil {
		t.Fatalf("Compile allow: %v", cerr)
	}
	emptyCP, cerr := netpol.Compile(netpol.PolicyBundle{})
	if cerr != nil {
		t.Fatalf("Compile empty: %v", cerr)
	}
	bundles = append(bundles, allowCP, emptyCP)

	for i, cp := range bundles {
		base, err := netpol.RenderNft(cp)
		if err != nil {
			t.Fatalf("bundle %d RenderNft: %v", i, err)
		}
		got, err := netpol.RenderNftWithHostPorts(cp, netpol.HostPortConfig{})
		if err != nil {
			t.Fatalf("bundle %d RenderNftWithHostPorts(empty): %v", i, err)
		}
		if got != base {
			t.Fatalf("bundle %d empty host-port render differs from RenderNft.\n--- got ---\n%s\n--- want ---\n%s", i, got, base)
		}
	}
}

func TestRenderNftWithHostPortsGoldenDualStack(t *testing.T) {
	cp := testHostPortBundle(t)
	must := netip.MustParseAddr
	hp := netpol.HostPortConfig{
		Bindings: []hostport.HostPortBinding{
			{Tenant: "beta", UnitIP: must("10.41.0.20"), HostIP: must("0.0.0.0"), HostPort: 9000, ContainerPort: 9000, Protocol: hostport.ProtocolTCP},
			{Tenant: "alpha", UnitIP: must("fd00:40::10"), HostIP: must("::"), HostPort: 5353, ContainerPort: 5353, Protocol: hostport.ProtocolUDP},
			{Tenant: "alpha", UnitIP: must("10.40.0.10"), HostIP: must("192.0.2.10"), HostPort: 8081, ContainerPort: 8080, Protocol: hostport.ProtocolTCP},
			{Tenant: "alpha", UnitIP: must("10.40.0.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			{Tenant: "alpha", UnitIP: must("fd00:40::11"), HostIP: must("fd00:99::1"), HostPort: 8443, ContainerPort: 443, Protocol: hostport.ProtocolTCP},
		},
		LocalSubnets: netpol.SingleNodeLocalSubnets(cp),
		AllowedRanges: hostport.AllowedRanges{
			"edge": {Min: 5000, Max: 9999},
		},
		LocalAddrs: []netip.Addr{must("127.0.0.1"), must("192.0.2.10"), must("fd00:99::1")},
	}

	got, err := netpol.RenderNftWithHostPorts(cp, hp)
	if err != nil {
		t.Fatalf("RenderNftWithHostPorts: %v", err)
	}

	alphaBr, betaBr := netpol.TenantBridgeName("alpha"), netpol.TenantBridgeName("beta")
	want := strings.NewReplacer("@A@", alphaBr, "@B@", betaBr).Replace(`table inet nayutar
delete table inet nayutar
table bridge nayutar
delete table bridge nayutar
table inet nayutar {
  chain guard_forward {
    type filter hook forward priority -10; policy accept;
    iifname "nbr-*" ip daddr 127.0.0.0/8 drop
    iifname "nbr-*" ip6 daddr ::1 drop
    iifname "nbr-*" iifname != { "@A@", "@B@" } drop
    oifname "nbr-*" oifname != { "@A@", "@B@" } drop
    iifname "@A@" ip saddr != { 10.40.0.0/24 } drop
    iifname != "@A@" ip saddr { 10.40.0.0/24 } drop
    oifname != "@A@" ip daddr { 10.40.0.0/24 } drop
    iifname "@A@" ip6 saddr != { fd00:40::/64 } drop
    iifname != "@A@" ip6 saddr { fd00:40::/64 } drop
    oifname != "@A@" ip6 daddr { fd00:40::/64 } drop
    iifname "@B@" ip saddr != { 10.41.0.0/24 } drop
    iifname != "@B@" ip saddr { 10.41.0.0/24 } drop
    oifname != "@B@" ip daddr { 10.41.0.0/24 } drop
    iifname "@B@" meta nfproto ipv6 drop
  }
  chain guard_input {
    type filter hook input priority 0; policy accept;
    iifname "nbr-*" ip daddr 127.0.0.0/8 ct direction original drop
    iifname "nbr-*" ip6 daddr ::1 drop
    iifname "nbr-*" iifname != { "@A@", "@B@" } drop
    iifname "nbr-*" icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert, nd-router-solicit } accept
    iifname "@A@" ip saddr != { 10.40.0.0/24 } drop
    iifname "@A@" ip6 saddr != { fd00:40::/64 } drop
    iifname "@B@" ip saddr != { 10.41.0.0/24 } drop
    iifname "@B@" meta nfproto ipv6 drop
    iifname != { "@A@", "lo" } ip saddr { 10.40.0.0/24 } drop
    iifname != { "@A@", "lo" } ip6 saddr { fd00:40::/64 } drop
    iifname != { "@B@", "lo" } ip saddr { 10.41.0.0/24 } drop
    iifname "nbr-*" ct state { established, related } accept
    iifname "@A@" ip daddr { 10.40.0.0/24 } icmp type echo-request accept
    iifname "@A@" ip6 daddr { fd00:40::/64 } icmpv6 type echo-request accept
    iifname "@B@" ip daddr { 10.41.0.0/24 } icmp type echo-request accept
    iifname "nbr-*" drop
  }
  chain forward_dispatch {
    type filter hook forward priority 0; policy drop;
    ct state invalid drop
    ct state { established, related } accept
    iifname != "nbr-*" ip saddr != { 10.40.0.0/24, 10.41.0.0/24 } ct status dnat jump hostport_in
    iifname != "nbr-*" ip6 saddr != { fd00:40::/64 } ct status dnat jump hostport_in
    jump forward
  }
  chain hostport_in {
    ip daddr 10.40.0.10 tcp dport 8080 jump tenant_alpha_in
    ip6 daddr fd00:40::11 tcp dport 443 jump tenant_alpha_in
    ip6 daddr fd00:40::10 udp dport 5353 jump tenant_alpha_in
    ip daddr 10.41.0.20 tcp dport 9000 jump tenant_beta_in
    drop
  }
  chain forward {
    ct state invalid drop
    ct state { established, related } accept
    ip saddr 10.40.0.0/24 jump tenant_alpha
    ip6 saddr fd00:40::/64 jump tenant_alpha
    ip saddr 10.41.0.0/24 jump tenant_beta
    ip daddr 10.40.0.0/24 jump tenant_alpha_in
    ip6 daddr fd00:40::/64 jump tenant_alpha_in
    ip daddr 10.41.0.0/24 jump tenant_beta_in
    ip saddr 10.40.0.0/24 accept
    ip6 saddr fd00:40::/64 accept
    ip saddr 10.41.0.0/24 accept
  }
  chain tenant_alpha {
    ip daddr 10.41.0.0/24 tcp dport 8080 return
    drop
  }
  chain tenant_alpha_in {
    ip saddr 198.51.100.0/24 tcp dport 8080 accept
    ip6 saddr 2001:db8:99::/64 udp dport 5353 accept
    drop
  }
  chain tenant_beta {
    ip daddr 10.41.0.0/24 accept
    drop
  }
  chain tenant_beta_in {
    drop
  }
  chain nat_prerouting {
    type nat hook prerouting priority dstnat; policy accept;
    iifname != "nbr-*" ip saddr != { 10.40.0.0/24, 10.41.0.0/24 } ip daddr 192.0.2.10 fib daddr type local tcp dport 8081 dnat ip to 10.40.0.10:8080
    iifname "@A@" ip daddr 192.0.2.10 fib daddr type local tcp dport 8081 dnat ip to 10.40.0.10:8080
    iifname != "nbr-*" ip6 saddr != { fd00:40::/64 } ip6 daddr fd00:99::1 fib daddr type local tcp dport 8443 dnat ip6 to [fd00:40::11]:443
    iifname "@A@" ip6 daddr fd00:99::1 fib daddr type local tcp dport 8443 dnat ip6 to [fd00:40::11]:443
    iifname != "nbr-*" ip6 saddr != { fd00:40::/64 } fib daddr type local ip6 daddr != { ::1, fd00:40::/64 } udp dport 5353 dnat ip6 to [fd00:40::10]:5353
    iifname "@A@" fib daddr type local ip6 daddr != { ::1, fd00:40::/64 } udp dport 5353 dnat ip6 to [fd00:40::10]:5353
    iifname != "nbr-*" ip saddr != { 10.40.0.0/24, 10.41.0.0/24 } fib daddr type local ip daddr != { 127.0.0.0/8, 10.40.0.0/24, 10.41.0.0/24 } tcp dport 9000 dnat ip to 10.41.0.20:9000
    iifname "@B@" fib daddr type local ip daddr != { 127.0.0.0/8, 10.40.0.0/24, 10.41.0.0/24 } tcp dport 9000 dnat ip to 10.41.0.20:9000
  }
  chain nat_output {
    type nat hook output priority dstnat; policy accept;
    ip daddr 127.0.0.1 fib daddr type local tcp dport 8080 dnat ip to 10.40.0.10:80
    ip daddr 192.0.2.10 fib daddr type local tcp dport 8081 dnat ip to 10.40.0.10:8080
    ip6 daddr fd00:99::1 fib daddr type local tcp dport 8443 dnat ip6 to [fd00:40::11]:443
    fib daddr type local ip6 daddr != { ::1, fd00:40::/64 } udp dport 5353 dnat ip6 to [fd00:40::10]:5353
    fib daddr type local ip daddr != { 10.40.0.0/24, 10.41.0.0/24 } tcp dport 9000 dnat ip to 10.41.0.20:9000
  }
  chain nat_postrouting {
    type nat hook postrouting priority srcnat; policy accept;
    ip saddr 127.0.0.0/8 oifname "@A@" ct status dnat masquerade
    ip saddr 127.0.0.0/8 oifname "@B@" ct status dnat masquerade
    iifname "@A@" oifname "@A@" ct status dnat masquerade
    iifname "@B@" oifname "@B@" ct status dnat masquerade
    ct status dnat return
  }
}
table bridge nayutar {
  chain forward {
    type filter hook forward priority 0; policy accept;
    meta ibrname != { "@A@" } accept
    ether type arp accept
    icmpv6 type { nd-router-solicit, nd-router-advert } drop
    icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert } accept
    ether type != { ip, ip6 } drop
    meta ibrname "@A@" ip saddr != { 10.40.0.0/24 } drop
    meta ibrname "@A@" ip daddr != { 10.40.0.0/24 } drop
    meta ibrname "@A@" ip6 saddr != { fd00:40::/64 } drop
    meta ibrname "@A@" ip6 daddr != { fd00:40::/64 } drop
    ct state invalid drop
    ct state { established, related } accept
    ip saddr 10.40.0.0/24 jump tenant_alpha
    ip6 saddr fd00:40::/64 jump tenant_alpha
    ip saddr 10.41.0.0/24 jump tenant_beta
    ip daddr 10.40.0.0/24 jump tenant_alpha_in
    ip6 daddr fd00:40::/64 jump tenant_alpha_in
    ip daddr 10.41.0.0/24 jump tenant_beta_in
    drop
  }
  chain tenant_alpha {
    ip daddr 10.41.0.0/24 tcp dport 8080 return
    drop
  }
  chain tenant_alpha_in {
    ip saddr 198.51.100.0/24 tcp dport 8080 accept
    ip6 saddr 2001:db8:99::/64 udp dport 5353 accept
    drop
  }
  chain tenant_beta {
    ip daddr 10.41.0.0/24 accept
    drop
  }
  chain tenant_beta_in {
    drop
  }
}
`)
	if got != want {
		t.Fatalf("rendered batch differs from golden.\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	if strings.Contains(got, "ct status != dnat") {
		t.Fatal("rendered batch must never use ct status != dnat")
	}
	if strings.Contains(got, "flush ruleset") {
		t.Fatal("rendered batch must never flush ruleset")
	}
}

func TestRenderNftWithHostPortsGoldenSingleFamilyEmptyPeerSet(t *testing.T) {
	must := netip.MustParseAddr
	alphaBr := netpol.TenantBridgeName("alpha")

	t.Run("ipv4-only loopback preserves meta nfproto ipv6 in forward_dispatch", func(t *testing.T) {
		cp, cerr := netpol.Compile(netpol.PolicyBundle{
			Tenants: []netpol.TenantPolicy{
				{Tenant: "alpha", IntraTenant: netpol.IntraTenantAllow, CIDRs: []netpol.Prefix{mustPrefix(t, "10.40.0.0/24")}},
			},
		})
		if cerr != nil {
			t.Fatalf("Compile: %v", cerr)
		}
		got, err := netpol.RenderNftWithHostPorts(cp, netpol.HostPortConfig{
			Bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("10.40.0.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			LocalSubnets:  netpol.SingleNodeLocalSubnets(cp),
			AllowedRanges: hostport.AllowedRanges{"local": {Min: 8080, Max: 8080, Protocols: []hostport.Protocol{hostport.ProtocolTCP}}},
			LocalAddrs:    []netip.Addr{must("127.0.0.1")},
		})
		if err != nil {
			t.Fatalf("RenderNftWithHostPorts: %v", err)
		}
		want := strings.ReplaceAll(`table inet nayutar
delete table inet nayutar
table bridge nayutar
delete table bridge nayutar
table inet nayutar {
  chain guard_forward {
    type filter hook forward priority -10; policy accept;
    iifname "nbr-*" ip daddr 127.0.0.0/8 drop
    iifname "nbr-*" ip6 daddr ::1 drop
    iifname "nbr-*" iifname != { "@A@" } drop
    oifname "nbr-*" oifname != { "@A@" } drop
    iifname "@A@" ip saddr != { 10.40.0.0/24 } drop
    iifname != "@A@" ip saddr { 10.40.0.0/24 } drop
    oifname != "@A@" ip daddr { 10.40.0.0/24 } drop
    iifname "@A@" meta nfproto ipv6 drop
  }
  chain guard_input {
    type filter hook input priority 0; policy accept;
    iifname "nbr-*" ip daddr 127.0.0.0/8 ct direction original drop
    iifname "nbr-*" ip6 daddr ::1 drop
    iifname "nbr-*" iifname != { "@A@" } drop
    iifname "nbr-*" icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert, nd-router-solicit } accept
    iifname "@A@" ip saddr != { 10.40.0.0/24 } drop
    iifname "@A@" meta nfproto ipv6 drop
    iifname != { "@A@", "lo" } ip saddr { 10.40.0.0/24 } drop
    iifname "nbr-*" ct state { established, related } accept
    iifname "@A@" ip daddr { 10.40.0.0/24 } icmp type echo-request accept
    iifname "nbr-*" drop
  }
  chain forward_dispatch {
    type filter hook forward priority 0; policy drop;
    ct state invalid drop
    ct state { established, related } accept
    iifname != "nbr-*" ip saddr != { 10.40.0.0/24 } ct status dnat jump hostport_in
    iifname != "nbr-*" meta nfproto ipv6 ct status dnat jump hostport_in
    jump forward
  }
  chain hostport_in {
    drop
  }
  chain forward {
    ct state invalid drop
    ct state { established, related } accept
    ip saddr 10.40.0.0/24 jump tenant_alpha
    ip daddr 10.40.0.0/24 jump tenant_alpha_in
    ip saddr 10.40.0.0/24 accept
  }
  chain tenant_alpha {
    ip daddr 10.40.0.0/24 accept
    drop
  }
  chain tenant_alpha_in {
    drop
  }
  chain nat_prerouting {
    type nat hook prerouting priority dstnat; policy accept;
  }
  chain nat_output {
    type nat hook output priority dstnat; policy accept;
    ip daddr 127.0.0.1 fib daddr type local tcp dport 8080 dnat ip to 10.40.0.10:80
  }
  chain nat_postrouting {
    type nat hook postrouting priority srcnat; policy accept;
    ip saddr 127.0.0.0/8 oifname "@A@" ct status dnat masquerade
    ct status dnat return
  }
}
`, "@A@", alphaBr)
		if got != want {
			t.Fatalf("ipv4-only render differs from golden.\n--- got ---\n%s\n--- want ---\n%s", got, want)
		}
	})

	t.Run("ipv6-only preserves meta nfproto ipv4 in forward_dispatch", func(t *testing.T) {
		cp, cerr := netpol.Compile(netpol.PolicyBundle{
			Tenants: []netpol.TenantPolicy{
				{Tenant: "alpha", IntraTenant: netpol.IntraTenantAllow, CIDRs: []netpol.Prefix{mustPrefix(t, "fd00:40::/64")}},
			},
		})
		if cerr != nil {
			t.Fatalf("Compile: %v", cerr)
		}
		got, err := netpol.RenderNftWithHostPorts(cp, netpol.HostPortConfig{
			Bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("fd00:40::10"), HostIP: must("fd00:99::1"), HostPort: 8443, ContainerPort: 443, Protocol: hostport.ProtocolTCP},
			},
			LocalSubnets:  netpol.SingleNodeLocalSubnets(cp),
			AllowedRanges: hostport.AllowedRanges{"tls": {Min: 8443, Max: 8443}},
			LocalAddrs:    []netip.Addr{must("fd00:99::1")},
		})
		if err != nil {
			t.Fatalf("RenderNftWithHostPorts: %v", err)
		}
		want := strings.ReplaceAll(`table inet nayutar
delete table inet nayutar
table bridge nayutar
delete table bridge nayutar
table inet nayutar {
  chain guard_forward {
    type filter hook forward priority -10; policy accept;
    iifname "nbr-*" ip daddr 127.0.0.0/8 drop
    iifname "nbr-*" ip6 daddr ::1 drop
    iifname "nbr-*" iifname != { "@A@" } drop
    oifname "nbr-*" oifname != { "@A@" } drop
    iifname "@A@" meta nfproto ipv4 drop
    iifname "@A@" ip6 saddr != { fd00:40::/64 } drop
    iifname != "@A@" ip6 saddr { fd00:40::/64 } drop
    oifname != "@A@" ip6 daddr { fd00:40::/64 } drop
  }
  chain guard_input {
    type filter hook input priority 0; policy accept;
    iifname "nbr-*" ip daddr 127.0.0.0/8 ct direction original drop
    iifname "nbr-*" ip6 daddr ::1 drop
    iifname "nbr-*" iifname != { "@A@" } drop
    iifname "nbr-*" icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert, nd-router-solicit } accept
    iifname "@A@" meta nfproto ipv4 drop
    iifname "@A@" ip6 saddr != { fd00:40::/64 } drop
    iifname != { "@A@", "lo" } ip6 saddr { fd00:40::/64 } drop
    iifname "nbr-*" ct state { established, related } accept
    iifname "@A@" ip6 daddr { fd00:40::/64 } icmpv6 type echo-request accept
    iifname "nbr-*" drop
  }
  chain forward_dispatch {
    type filter hook forward priority 0; policy drop;
    ct state invalid drop
    ct state { established, related } accept
    iifname != "nbr-*" meta nfproto ipv4 ct status dnat jump hostport_in
    iifname != "nbr-*" ip6 saddr != { fd00:40::/64 } ct status dnat jump hostport_in
    jump forward
  }
  chain hostport_in {
    ip6 daddr fd00:40::10 tcp dport 443 jump tenant_alpha_in
    drop
  }
  chain forward {
    ct state invalid drop
    ct state { established, related } accept
    ip6 saddr fd00:40::/64 jump tenant_alpha
    ip6 daddr fd00:40::/64 jump tenant_alpha_in
    ip6 saddr fd00:40::/64 accept
  }
  chain tenant_alpha {
    ip6 daddr fd00:40::/64 accept
    drop
  }
  chain tenant_alpha_in {
    drop
  }
  chain nat_prerouting {
    type nat hook prerouting priority dstnat; policy accept;
    iifname != "nbr-*" ip6 saddr != { fd00:40::/64 } ip6 daddr fd00:99::1 fib daddr type local tcp dport 8443 dnat ip6 to [fd00:40::10]:443
    iifname "@A@" ip6 daddr fd00:99::1 fib daddr type local tcp dport 8443 dnat ip6 to [fd00:40::10]:443
  }
  chain nat_output {
    type nat hook output priority dstnat; policy accept;
    ip6 daddr fd00:99::1 fib daddr type local tcp dport 8443 dnat ip6 to [fd00:40::10]:443
  }
  chain nat_postrouting {
    type nat hook postrouting priority srcnat; policy accept;
    iifname "@A@" oifname "@A@" ct status dnat masquerade
    ct status dnat return
  }
}
`, "@A@", alphaBr)
		if got != want {
			t.Fatalf("ipv6-only render differs from golden.\n--- got ---\n%s\n--- want ---\n%s", got, want)
		}
	})
}

func TestRenderNftWithHostPortsDeterministicUnderShuffle(t *testing.T) {
	cp := testHostPortBundle(t)
	must := netip.MustParseAddr
	base := []hostport.HostPortBinding{
		{Tenant: "alpha", UnitIP: must("10.40.0.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
		{Tenant: "alpha", UnitIP: must("10.40.0.10"), HostIP: must("192.0.2.10"), HostPort: 8081, ContainerPort: 8080, Protocol: hostport.ProtocolTCP},
		{Tenant: "alpha", UnitIP: must("fd00:40::11"), HostIP: must("fd00:99::1"), HostPort: 8443, ContainerPort: 443, Protocol: hostport.ProtocolTCP},
		{Tenant: "alpha", UnitIP: must("fd00:40::10"), HostIP: must("::"), HostPort: 5353, ContainerPort: 5353, Protocol: hostport.ProtocolUDP},
		{Tenant: "beta", UnitIP: must("10.41.0.20"), HostIP: must("0.0.0.0"), HostPort: 9000, ContainerPort: 9000, Protocol: hostport.ProtocolTCP},
	}
	hp := netpol.HostPortConfig{
		Bindings:      base,
		LocalSubnets:  netpol.SingleNodeLocalSubnets(cp),
		AllowedRanges: hostport.AllowedRanges{"all": {Min: 5000, Max: 9999}},
		LocalAddrs:    []netip.Addr{must("127.0.0.1"), must("192.0.2.10"), must("fd00:99::1")},
	}
	want, err := netpol.RenderNftWithHostPorts(cp, hp)
	if err != nil {
		t.Fatalf("RenderNftWithHostPorts: %v", err)
	}
	rng := rand.New(rand.NewPCG(19, 23))
	for range 50 {
		shuffled := slices.Clone(base)
		rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		got, err := netpol.RenderNftWithHostPorts(cp, netpol.HostPortConfig{
			Bindings:      shuffled,
			LocalSubnets:  hp.LocalSubnets,
			AllowedRanges: hp.AllowedRanges,
			LocalAddrs:    hp.LocalAddrs,
		})
		if err != nil {
			t.Fatalf("shuffled RenderNftWithHostPorts: %v", err)
		}
		if got != want {
			t.Fatalf("host-port render depends on binding order:\n%s\nvs\n%s", got, want)
		}
	}
}

func TestRenderNftWithHostPortsDeduplicatesHostPortIn(t *testing.T) {
	cp := testHostPortBundle(t)
	must := netip.MustParseAddr
	script, err := netpol.RenderNftWithHostPorts(cp, netpol.HostPortConfig{
		Bindings: []hostport.HostPortBinding{
			{Tenant: "alpha", UnitIP: must("10.40.0.10"), HostIP: must("192.0.2.10"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			{Tenant: "alpha", UnitIP: must("10.40.0.10"), HostIP: must("192.0.2.11"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
		},
		LocalSubnets:  netpol.SingleNodeLocalSubnets(cp),
		AllowedRanges: hostport.AllowedRanges{"web": {Min: 8080, Max: 8080}},
		LocalAddrs:    []netip.Addr{must("192.0.2.10"), must("192.0.2.11")},
	})
	if err != nil {
		t.Fatalf("RenderNftWithHostPorts: %v", err)
	}
	if n := strings.Count(script, "ip daddr 10.40.0.10 tcp dport 80 jump tenant_alpha_in"); n != 1 {
		t.Fatalf("expected deduplicated single hostport_in rule, got %d:\n%s", n, script)
	}
}

func TestHostPortDeployableFailClosed(t *testing.T) {
	cp, cerr := netpol.Compile(netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{
			{
				Tenant: "alpha",
				CIDRs:  []netpol.Prefix{mustPrefix(t, "10.40.0.0/16"), mustPrefix(t, "fd00:40::/48")},
			},
			{
				Tenant: "beta",
				CIDRs:  []netpol.Prefix{mustPrefix(t, "10.41.0.0/24")},
			},
		},
	})
	if cerr != nil {
		t.Fatalf("Compile: %v", cerr)
	}
	localSubnets := map[string][]netip.Prefix{
		"alpha": {netip.MustParsePrefix("10.40.1.0/24"), netip.MustParsePrefix("fd00:40:0:1::/64")},
		"beta":  {netip.MustParsePrefix("10.41.0.0/24")},
	}
	allowed := hostport.AllowedRanges{
		"tcp-app": {Min: 8080, Max: 8090, Protocols: []hostport.Protocol{hostport.ProtocolTCP}},
	}
	must := netip.MustParseAddr
	defaultLocal := []netip.Addr{must("127.0.0.1"), must("192.0.2.10"), must("fd00:99::1")}

	cases := []struct {
		name      string
		cp        *netpol.CompiledPolicy
		hp        netpol.HostPortConfig
		wantInner error
	}{
		{
			name: "nil allowedRanges denies binding",
			cp:   cp,
			hp: netpol.HostPortConfig{
				Bindings:     []hostport.HostPortBinding{{Tenant: "alpha", UnitIP: must("10.40.1.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP}},
				LocalSubnets: localSubnets,
				LocalAddrs:   defaultLocal,
			},
			wantInner: hostport.ErrHostPortNotAllowed,
		},
		{
			name: "port outside allowedRanges",
			cp:   cp,
			hp: netpol.HostPortConfig{
				Bindings:      []hostport.HostPortBinding{{Tenant: "alpha", UnitIP: must("10.40.1.10"), HostIP: must("127.0.0.1"), HostPort: 9000, ContainerPort: 80, Protocol: hostport.ProtocolTCP}},
				LocalSubnets:  localSubnets,
				AllowedRanges: allowed,
				LocalAddrs:    defaultLocal,
			},
			wantInner: hostport.ErrHostPortNotAllowed,
		},
		{
			name: "protocol outside allowedRanges",
			cp:   cp,
			hp: netpol.HostPortConfig{
				Bindings:      []hostport.HostPortBinding{{Tenant: "alpha", UnitIP: must("10.40.1.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolUDP}},
				LocalSubnets:  localSubnets,
				AllowedRanges: allowed,
				LocalAddrs:    defaultLocal,
			},
			wantInner: hostport.ErrHostPortNotAllowed,
		},
		{
			name: "ipv6 loopback rejected",
			cp:   cp,
			hp: netpol.HostPortConfig{
				Bindings:      []hostport.HostPortBinding{{Tenant: "alpha", UnitIP: must("fd00:40:0:1::10"), HostIP: must("::1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP}},
				LocalSubnets:  localSubnets,
				AllowedRanges: allowed,
				LocalAddrs:    defaultLocal,
			},
			wantInner: hostport.ErrInvalidHostIP,
		},
		{
			name: "hostIP inside tenant CIDR rejected",
			cp:   cp,
			hp: netpol.HostPortConfig{
				Bindings:      []hostport.HostPortBinding{{Tenant: "alpha", UnitIP: must("10.40.1.10"), HostIP: must("10.41.0.5"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP}},
				LocalSubnets:  localSubnets,
				AllowedRanges: allowed,
				LocalAddrs:    []netip.Addr{must("10.41.0.5")},
			},
			wantInner: hostport.ErrInvalidHostIP,
		},
		{
			name: "cross-node unitIP outside localSubnets rejected",
			cp:   cp,
			hp: netpol.HostPortConfig{
				Bindings:      []hostport.HostPortBinding{{Tenant: "alpha", UnitIP: must("10.40.2.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP}},
				LocalSubnets:  localSubnets,
				AllowedRanges: allowed,
				LocalAddrs:    defaultLocal,
			},
			wantInner: hostport.ErrCrossNodeTarget,
		},
		{
			name: "localSubnets outside tenant policy CIDR rejected",
			cp:   cp,
			hp: netpol.HostPortConfig{
				Bindings: []hostport.HostPortBinding{{Tenant: "alpha", UnitIP: must("10.99.0.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP}},
				LocalSubnets: map[string][]netip.Prefix{
					"alpha": {netip.MustParsePrefix("10.99.0.0/24")},
				},
				AllowedRanges: allowed,
				LocalAddrs:    defaultLocal,
			},
			wantInner: hostport.ErrCrossNodeTarget,
		},
		{
			name: "address family mismatch rejected",
			cp:   cp,
			hp: netpol.HostPortConfig{
				Bindings:      []hostport.HostPortBinding{{Tenant: "alpha", UnitIP: must("fd00:40:0:1::10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP}},
				LocalSubnets:  localSubnets,
				AllowedRanges: allowed,
				LocalAddrs:    defaultLocal,
			},
			wantInner: hostport.ErrFamilyMismatch,
		},
		{
			name: "undeclared tenant rejected",
			cp:   cp,
			hp: netpol.HostPortConfig{
				Bindings:      []hostport.HostPortBinding{{Tenant: "ghost", UnitIP: must("10.40.1.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP}},
				LocalSubnets:  localSubnets,
				AllowedRanges: allowed,
				LocalAddrs:    defaultLocal,
			},
			wantInner: hostport.ErrInvalidInput,
		},
		{
			name: "wildcard conflict rejected",
			cp:   cp,
			hp: netpol.HostPortConfig{
				Bindings: []hostport.HostPortBinding{
					{Tenant: "alpha", UnitIP: must("10.40.1.10"), HostIP: must("0.0.0.0"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
					{Tenant: "beta", UnitIP: must("10.41.0.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
				},
				LocalSubnets:  localSubnets,
				AllowedRanges: allowed,
				LocalAddrs:    defaultLocal,
			},
			wantInner: hostport.ErrHostPortConflict,
		},
		{
			name: "nil LocalAddrs rejects loopback hostIP",
			cp:   cp,
			hp: netpol.HostPortConfig{
				Bindings:      []hostport.HostPortBinding{{Tenant: "alpha", UnitIP: must("10.40.1.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP}},
				LocalSubnets:  localSubnets,
				AllowedRanges: allowed,
			},
			wantInner: hostport.ErrHostIPNotLocal,
		},
		{
			name: "empty LocalAddrs rejects specific ipv4 hostIP",
			cp:   cp,
			hp: netpol.HostPortConfig{
				Bindings:      []hostport.HostPortBinding{{Tenant: "alpha", UnitIP: must("10.40.1.10"), HostIP: must("192.0.2.10"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP}},
				LocalSubnets:  localSubnets,
				AllowedRanges: allowed,
				LocalAddrs:    []netip.Addr{},
			},
			wantInner: hostport.ErrHostIPNotLocal,
		},
		{
			name: "missing specific ipv6 hostIP in LocalAddrs rejected",
			cp:   cp,
			hp: netpol.HostPortConfig{
				Bindings:      []hostport.HostPortBinding{{Tenant: "alpha", UnitIP: must("fd00:40:0:1::10"), HostIP: must("fd00:99::2"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP}},
				LocalSubnets:  localSubnets,
				AllowedRanges: allowed,
				LocalAddrs:    defaultLocal,
			},
			wantInner: hostport.ErrHostIPNotLocal,
		},
		{
			name: "invalid LocalAddrs rejected even with no bindings",
			cp:   cp,
			hp: netpol.HostPortConfig{
				LocalAddrs: []netip.Addr{must("::ffff:127.0.0.1")},
			},
			wantInner: hostport.ErrInvalidInput,
		},
	}

	for _, tc := range cases {
		if err := netpol.CheckDeployableWithHostPorts(tc.cp.Tenants, tc.hp); err == nil {
			t.Fatalf("%s: CheckDeployableWithHostPorts = nil, want error", tc.name)
		} else {
			var derr *netpol.DeployError
			if !errors.As(err, &derr) || derr.Code != netpol.ErrInvalidHostPort {
				t.Fatalf("%s: CheckDeployableWithHostPorts err = %v, want DeployError(%s)", tc.name, err, netpol.ErrInvalidHostPort)
			}
			if tc.wantInner != nil && !errors.Is(err, tc.wantInner) {
				t.Fatalf("%s: CheckDeployableWithHostPorts err = %v, want wrapped %v", tc.name, err, tc.wantInner)
			}
		}
		script, err := netpol.RenderNftWithHostPorts(tc.cp, tc.hp)
		if err == nil || script != "" {
			t.Fatalf("%s: RenderNftWithHostPorts = (%q, %v), want error", tc.name, script, err)
		}
		var derr *netpol.DeployError
		if !errors.As(err, &derr) || derr.Code != netpol.ErrInvalidHostPort {
			t.Fatalf("%s: err = %v, want DeployError(%s)", tc.name, err, netpol.ErrInvalidHostPort)
		}
		if tc.wantInner != nil && !errors.Is(err, tc.wantInner) {
			t.Fatalf("%s: err = %v, want wrapped %v", tc.name, err, tc.wantInner)
		}
	}

	if _, err := netpol.RenderNftWithHostPorts(cp, netpol.HostPortConfig{
		Bindings: []hostport.HostPortBinding{
			{Tenant: "alpha", UnitIP: must("10.40.1.10"), HostIP: must("0.0.0.0"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			{Tenant: "alpha", UnitIP: must("fd00:40:0:1::10"), HostIP: must("::"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
		},
		LocalSubnets:  localSubnets,
		AllowedRanges: allowed,
	}); err != nil {
		t.Fatalf("wildcard bindings with nil LocalAddrs unexpectedly failed: %v", err)
	}

	if _, err := netpol.RenderNftWithHostPorts(nil, netpol.HostPortConfig{}); err == nil {
		t.Fatal("RenderNftWithHostPorts(nil) must fail")
	}

	loopbackTenant, cerr := netpol.Compile(netpol.PolicyBundle{
		Tenants: []netpol.TenantPolicy{{Tenant: "alpha", CIDRs: []netpol.Prefix{mustPrefix(t, "127.1.0.0/16")}}},
	})
	if cerr != nil {
		t.Fatalf("Compile loopbackTenant: %v", cerr)
	}
	_, err := netpol.RenderNftWithHostPorts(loopbackTenant, netpol.HostPortConfig{
		Bindings:      []hostport.HostPortBinding{{Tenant: "alpha", UnitIP: must("127.1.0.10"), HostIP: must("0.0.0.0"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP}},
		LocalSubnets:  netpol.SingleNodeLocalSubnets(loopbackTenant),
		AllowedRanges: allowed,
	})
	var derr *netpol.DeployError
	if !errors.As(err, &derr) || derr.Code != netpol.ErrInvalidHostPort {
		t.Fatalf("loopback-overlapping tenant CIDR err = %v, want DeployError(%s)", err, netpol.ErrInvalidHostPort)
	}
}

func TestHostPortChainNamesNeverCollide(t *testing.T) {
	reserved := []string{
		netpol.GuardForwardChain,
		netpol.GuardInputChain,
		netpol.ForwardDispatchChain,
		netpol.HostPortInChain,
		netpol.NatPreroutingChain,
		netpol.NatOutputChain,
		netpol.NatPostroutingChain,
	}
	seen := make(map[string]struct{}, len(reserved))
	for _, name := range reserved {
		if _, dup := seen[name]; dup {
			t.Fatalf("duplicate reserved chain name %q", name)
		}
		seen[name] = struct{}{}
		if name == "forward" || strings.HasPrefix(name, "tenant_") {
			t.Fatalf("reserved chain %q collides with policy chains", name)
		}
	}
	for _, tenant := range []string{"a", "forward", "forward-dispatch", "hostport-in", "nat-output"} {
		for _, c := range []string{netpol.TenantChainName(tenant), netpol.TenantInChainName(tenant)} {
			if _, ok := seen[c]; ok || c == "forward" {
				t.Fatalf("tenant %q chain %q collides with reserved chain", tenant, c)
			}
		}
	}
}

func TestEnforcerHostPortsAndRouteLocalnet(t *testing.T) {
	runner := &netpol.FakeNftRunner{}
	sysctl := sim.NewMemDisk()
	enf, err := netpol.NewEnforcer(runner, sysctl)
	if err != nil {
		t.Fatalf("NewEnforcer: %v", err)
	}
	cp := testHostPortBundle(t)
	must := netip.MustParseAddr
	bindings := []hostport.HostPortBinding{
		{Tenant: "beta", UnitIP: must("10.41.0.20"), HostIP: must("0.0.0.0"), HostPort: 9000, ContainerPort: 9000, Protocol: hostport.ProtocolTCP},
		{Tenant: "alpha", UnitIP: must("10.40.0.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
		{Tenant: "alpha", UnitIP: must("fd00:40::10"), HostIP: must("fd00:99::1"), HostPort: 8443, ContainerPort: 443, Protocol: hostport.ProtocolTCP},
	}
	hp := netpol.HostPortConfig{
		Bindings:      bindings,
		LocalSubnets:  netpol.SingleNodeLocalSubnets(cp),
		AllowedRanges: hostport.AllowedRanges{"edge": {Min: 8000, Max: 9999}},
		LocalAddrs:    []netip.Addr{must("127.0.0.1"), must("fd00:99::1")},
	}

	// Invalid config fails closed without calling runner.
	if err := enf.ApplyCompiledWithHostPorts(t.Context(), cp, netpol.HostPortConfig{
		Bindings:     bindings,
		LocalSubnets: hp.LocalSubnets,
		LocalAddrs:   hp.LocalAddrs,
	}); !errors.Is(err, hostport.ErrHostPortNotAllowed) {
		t.Fatalf("missing allowedRanges err = %v, want ErrHostPortNotAllowed", err)
	}
	if err := enf.ApplyCompiledWithHostPorts(t.Context(), cp, netpol.HostPortConfig{
		Bindings:      bindings,
		LocalSubnets:  hp.LocalSubnets,
		AllowedRanges: hp.AllowedRanges,
	}); !errors.Is(err, hostport.ErrHostIPNotLocal) {
		t.Fatalf("missing LocalAddrs err = %v, want ErrHostIPNotLocal", err)
	} else {
		var derr *netpol.DeployError
		if !errors.As(err, &derr) || derr.Code != netpol.ErrInvalidHostPort {
			t.Fatalf("missing LocalAddrs err = %v, want DeployError(%s)", err, netpol.ErrInvalidHostPort)
		}
	}
	if runner.CallCount() != 0 || enf.Applied() != nil || len(enf.AppliedHostPorts()) != 0 {
		t.Fatalf("failed apply must leave enforcer and runner untouched")
	}

	if err := enf.ApplyCompiledWithHostPorts(t.Context(), cp, hp); err != nil {
		t.Fatalf("ApplyCompiledWithHostPorts: %v", err)
	}
	if runner.CallCount() != 1 {
		t.Fatalf("runner calls = %d, want 1", runner.CallCount())
	}
	applied := enf.AppliedHostPorts()
	if len(applied) != 3 {
		t.Fatalf("AppliedHostPorts len = %d, want 3", len(applied))
	}
	applied[0].HostPort = 1
	if enf.AppliedHostPorts()[0].HostPort == 1 {
		t.Fatal("AppliedHostPorts leaked internal slice")
	}
	if !strings.Contains(runner.LastScript(), "chain forward_dispatch {") || !strings.Contains(runner.LastScript(), "chain nat_postrouting {") {
		t.Fatalf("applied batch missing host-port chains:\n%s", runner.LastScript())
	}

	// Plain ApplyCompiled clears applied host ports and drops NAT chains atomically.
	if err := enf.ApplyCompiled(t.Context(), cp); err != nil {
		t.Fatalf("ApplyCompiled: %v", err)
	}
	if len(enf.AppliedHostPorts()) != 0 {
		t.Fatalf("AppliedHostPorts after plain ApplyCompiled = %+v, want empty", enf.AppliedHostPorts())
	}
	if strings.Contains(runner.LastScript(), "chain nat_output {") {
		t.Fatalf("plain ApplyCompiled should not emit NAT chains:\n%s", runner.LastScript())
	}

	// ApplyWithHostPorts + Teardown round-trip.
	bundle := netpol.PolicyBundle{Tenants: cp.Tenants}
	if _, err := enf.ApplyWithHostPorts(t.Context(), bundle, hp); err != nil {
		t.Fatalf("ApplyWithHostPorts: %v", err)
	}
	if len(enf.AppliedHostPorts()) != 3 {
		t.Fatalf("AppliedHostPorts len = %d, want 3", len(enf.AppliedHostPorts()))
	}
	if err := enf.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	if len(enf.AppliedHostPorts()) != 0 || enf.Applied() != nil {
		t.Fatalf("Teardown must clear applied state")
	}

	// LoopbackHostPortBridges includes 127.0.0.1 and 0.0.0.0 only, sorted uniquely.
	gotBridges := netpol.LoopbackHostPortBridges([]hostport.HostPortBinding{
		{Tenant: "beta", HostIP: must("0.0.0.0")},
		{Tenant: "alpha", HostIP: must("127.0.0.1")},
		{Tenant: "alpha", HostIP: must("127.0.0.1")},
		{Tenant: "gamma", HostIP: must("192.0.2.10")},
		{Tenant: "delta", HostIP: must("::")},
	})
	wantBridges := []string{netpol.TenantBridgeName("alpha"), netpol.TenantBridgeName("beta")}
	slices.Sort(wantBridges)
	if !slices.Equal(gotBridges, wantBridges) {
		t.Fatalf("LoopbackHostPortBridges = %v, want %v", gotBridges, wantBridges)
	}

	// SetBridgeRouteLocalnet enforces strict tenant bridge scope and rejects global/NIC names.
	alphaBr := netpol.TenantBridgeName("alpha")
	if err := sysctl.MkdirAll("ipv4/conf/"+alphaBr, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := netpol.SetBridgeRouteLocalnet(sysctl, alphaBr, true); err != nil {
		t.Fatalf("SetBridgeRouteLocalnet(true): %v", err)
	}
	raw, err := sysctl.ReadFile("ipv4/conf/" + alphaBr + "/route_localnet")
	if err != nil || string(raw) != "1\n" {
		t.Fatalf("route_localnet = (%q, %v), want \"1\\n\"", string(raw), err)
	}
	if err := netpol.SetBridgeRouteLocalnet(sysctl, alphaBr, false); err != nil {
		t.Fatalf("SetBridgeRouteLocalnet(false): %v", err)
	}
	raw, err = sysctl.ReadFile("ipv4/conf/" + alphaBr + "/route_localnet")
	if err != nil || string(raw) != "0\n" {
		t.Fatalf("route_localnet = (%q, %v), want \"0\\n\"", string(raw), err)
	}
	for _, bad := range []string{"", "all", "default", "lo", "eth0", "nbr-short", "nbr-0123456789A", "nbr-../all", "nbr-0123456789ab"} {
		if err := netpol.SetBridgeRouteLocalnet(sysctl, bad, true); err == nil {
			t.Fatalf("SetBridgeRouteLocalnet(%q) unexpectedly succeeded", bad)
		}
	}
	if err := netpol.SetBridgeRouteLocalnet(nil, alphaBr, true); err == nil {
		t.Fatal("SetBridgeRouteLocalnet(nil) must fail")
	}
}
