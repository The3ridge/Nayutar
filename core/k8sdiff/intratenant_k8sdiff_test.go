//go:build k8sdiff

package k8sdiff

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/sim"
)

func hostCIDR(t *testing.T, ip string) string {
	t.Helper()
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		t.Fatalf("parse pod IP %q: %v", ip, err)
	}
	if !addr.Is4() {
		t.Fatalf("pod IP %q is not IPv4", ip)
	}
	return netip.PrefixFrom(addr, 32).String()
}

func TestK8sDiff_S33_IntraTenantDenyBlocksSameTenantTraffic(t *testing.T) {
	k8s := mustK8sClient(t)
	ensureKubeNetworkPoliciesReady(t, k8s)
	ctx, cancel := sim.WithTimeout(context.Background(), k8s.Clock(), 90*time.Second)
	defer cancel()

	nsA := newIsolatedNamespace(t, k8s, "s33a", nil)
	nsB := newIsolatedNamespace(t, k8s, "s33b", nil)

	clientA := startEchoPod(t, k8s, ctx, nsA, "client-a", []int{8080})
	serverA := startEchoPod(t, k8s, ctx, nsA, "server-a", []int{8080})
	clientB := startEchoPod(t, k8s, ctx, nsB, "client-b", []int{8080})
	serverB := startEchoPod(t, k8s, ctx, nsB, "server-b", []int{8080})
	ctrl := startUnrestrictedControlPod(t, k8s, ctx, "s33c")

	// Prove server-a is reachable before any policy exists so later denial is attributed to policy.
	if err := k8s.WaitNetworkPolicyReady(ctx, nsA, clientA.name, serverA.ip, 8080, 20*time.Second); err != nil {
		t.Fatalf("pre-policy reachability client-a -> server-a: %v", err)
	}

	polADoc := netpolEnvelope(t, "intra-deny", netpol.IntraTenantDeny, nil)
	polBDoc := netpolEnvelope(t, "intra-allow", netpol.IntraTenantAllow, nil)
	applyK8sNetpolFromDecl(t, k8s, ctx, nsA, polADoc)
	applyK8sNetpolFromDecl(t, k8s, ctx, nsB, polBDoc)

	if err := k8s.WaitNetworkPolicyReady(ctx, nsB, clientB.name, serverB.ip, 8080, 20*time.Second); err != nil {
		t.Fatalf("positive-control barrier client-b -> server-b: %v", err)
	}
	if err := k8s.WaitNetworkPolicyDenied(ctx, nsA, clientA.name, ctrl.ip, netpolControlPort, 20*time.Second); err != nil {
		t.Fatalf("negative-control barrier client-a egress: %v", err)
	}
	if err := k8s.WaitNetworkPolicyDenied(ctx, ctrl.ns, ctrl.name, serverA.ip, 8080, 20*time.Second); err != nil {
		t.Fatalf("negative-control barrier server-a ingress: %v", err)
	}
	if err := k8s.WaitNetworkPolicyDenied(ctx, nsB, clientB.name, ctrl.ip, netpolControlPort, 20*time.Second); err != nil {
		t.Fatalf("negative-control barrier client-b egress: %v", err)
	}
	if err := k8s.WaitNetworkPolicyDenied(ctx, ctrl.ns, ctrl.name, serverB.ip, 8080, 20*time.Second); err != nil {
		t.Fatalf("negative-control barrier server-b ingress: %v", err)
	}

	if err := k8s.AssertNetworkPolicyDeniedConsistently(ctx, nsA, clientA.name, serverA.ip, 8080); err != nil {
		t.Fatalf("consistent deny intra-tenant A: %v", err)
	}
	kIntraDeny, err := k8s.ProbeTCPFromPod(ctx, nsA, clientA.name, serverA.ip, 8080)
	if err != nil {
		t.Fatalf("probe intraDeny: %v", err)
	}
	kIntraAllow, err := k8s.ProbeTCPFromPod(ctx, nsB, clientB.name, serverB.ip, 8080)
	if err != nil {
		t.Fatalf("probe intraAllow: %v", err)
	}

	// Pod-to-self loopback bypasses NetworkPolicy, confirming server-a stayed alive after the window.
	serverAAlive, err := k8s.ProbeTCPFromPod(ctx, nsA, serverA.name, "127.0.0.1", 8080)
	if err != nil {
		t.Fatalf("re-check server-a loopback listener: %v", err)
	}
	if !serverAAlive {
		t.Fatalf("server-a loopback listener 127.0.0.1:8080 unreachable after policy window")
	}

	cp, table := storeAndCompileNayutarNetpol(t, ctx, "s33.lkal", []NetpolTenantDecl{
		{Tenant: nsA, CIDRs: []string{hostCIDR(t, clientA.ip), hostCIDR(t, serverA.ip)}, Doc: polADoc},
		{Tenant: nsB, CIDRs: []string{hostCIDR(t, clientB.ip), hostCIDR(t, serverB.ip)}, Doc: polBDoc},
	})
	nIntraDeny := evalNayutarNetpolTCP(t, cp, table, clientA.ip, serverA.ip, 8080, netpol.ConnStateNew)
	nIntraAllow := evalNayutarNetpolTCP(t, cp, table, clientB.ip, serverB.ip, 8080, netpol.ConnStateNew)

	if err := CompareEquiv("S33",
		CanonicalResult{
			Status: "ok",
			Flags: map[string]bool{
				"intraDeny":  kIntraDeny,
				"intraAllow": kIntraAllow,
			},
			Matrix: []ConnectivityVerdict{
				{Source: "client-a", Target: "server-a", Protocol: "tcp", Port: 8080, Allowed: kIntraDeny},
				{Source: "client-b", Target: "server-b", Protocol: "tcp", Port: 8080, Allowed: kIntraAllow},
			},
		},
		CanonicalResult{
			Status: "ok",
			Flags: map[string]bool{
				"intraDeny":  nIntraDeny,
				"intraAllow": nIntraAllow,
			},
			Matrix: []ConnectivityVerdict{
				{Source: "client-a", Target: "server-a", Protocol: "tcp", Port: 8080, Allowed: nIntraDeny},
				{Source: "client-b", Target: "server-b", Protocol: "tcp", Port: 8080, Allowed: nIntraAllow},
			},
		},
	); err != nil {
		t.Fatal(err)
	}
}
