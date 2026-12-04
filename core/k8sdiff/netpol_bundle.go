package k8sdiff

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/sim"
)

// NetpolTenantDecl pairs a tenant and its assigned CIDRs with the
// net.nayutar/networkpolicy LKAL declaration that governs that tenant.
// Because resource-to-bundle integration is deferred, scenarios use this explicit
// correspondence so both Kubernetes (via k8smap.ToKRM) and Nayutar (via
// netpol.DecodeBundle) consume the same declaration.
type NetpolTenantDecl struct {
	Tenant string
	CIDRs  []string
	Doc    lkal.Record
}

// DeriveNetpolBundleLKAL builds a canonical LKAL PolicyBundle document from
// per-tenant net.nayutar/networkpolicy declarations using the LKAL Go module.
func DeriveNetpolBundleLKAL(decls []NetpolTenantDecl) ([]byte, error) {
	if len(decls) == 0 {
		return nil, errors.New("k8sdiff: DeriveNetpolBundleLKAL requires at least one tenant declaration")
	}
	seen := make(map[string]struct{}, len(decls))
	tenantFields := make([]lkal.Field, 0, len(decls))
	for i, d := range decls {
		if d.Tenant == "" {
			return nil, fmt.Errorf("k8sdiff: decl[%d]: tenant must be non-empty", i)
		}
		if _, dup := seen[d.Tenant]; dup {
			return nil, fmt.Errorf("k8sdiff: duplicate tenant %q in bundle declarations", d.Tenant)
		}
		seen[d.Tenant] = struct{}{}
		if len(d.CIDRs) == 0 {
			return nil, fmt.Errorf("k8sdiff: tenant %q: cidrs must be non-empty", d.Tenant)
		}

		metaRec, ok := lkalRecordField(d.Doc, "meta")
		if !ok {
			return nil, fmt.Errorf("k8sdiff: tenant %q: networkpolicy declaration missing meta record", d.Tenant)
		}
		if g, _ := lkalStringField(metaRec, "group"); g != netpol.ResourceGroup {
			return nil, fmt.Errorf("k8sdiff: tenant %q: meta/group = %q, want %q", d.Tenant, g, netpol.ResourceGroup)
		}
		if k, _ := lkalStringField(metaRec, "kind"); k != netpol.ResourceKind {
			return nil, fmt.Errorf("k8sdiff: tenant %q: meta/kind = %q, want %q", d.Tenant, k, netpol.ResourceKind)
		}
		specRec, ok := lkalRecordField(d.Doc, "spec")
		if !ok {
			return nil, fmt.Errorf("k8sdiff: tenant %q: networkpolicy declaration missing spec record", d.Tenant)
		}

		cidrList := make(lkal.List, len(d.CIDRs))
		for j, c := range d.CIDRs {
			cidrList[j] = lkal.String(c)
		}
		bodyFields := make([]lkal.Field, 0, 3)
		if intra, ok := lkalField(specRec, "intraTenant"); ok {
			bodyFields = append(bodyFields, lkal.Field{Key: "intraTenant", Value: intra})
		}
		bodyFields = append(bodyFields, lkal.Field{Key: "cidrs", Value: cidrList})
		if rulesVal, ok := lkalRecordField(specRec, "rules"); ok && len(rulesVal.Fields) > 0 {
			bodyFields = append(bodyFields, lkal.Field{Key: "rules", Value: rulesVal})
		}
		tenantFields = append(tenantFields, lkal.Field{
			Key:   d.Tenant,
			Value: lkal.Record{Fields: bodyFields},
		})
	}

	f, err := lkal.Parse("bundle.lkal", []byte("@lkal \"0.1\"\n"))
	if err != nil {
		return nil, fmt.Errorf("k8sdiff: init empty LKAL bundle: %w", err)
	}
	if err := f.Set("tenants", lkal.Record{Fields: tenantFields}); err != nil {
		return nil, fmt.Errorf("k8sdiff: encode LKAL bundle tenants: %w", err)
	}
	return f.Format(), nil
}

// CompileNetpolBundleFromDecls derives an LKAL bundle document from decls, decodes
// it with netpol.DecodeBundle (matching lk-node), compiles and enforces it through
// netpol.Enforcer (running deploy checks, sysctl checks, and RenderNft), and returns
// the compiled policy, nftables AST, and rendered nftables batch.
func CompileNetpolBundleFromDecls(
	ctx context.Context,
	name string,
	decls []NetpolTenantDecl,
) (*netpol.CompiledPolicy, netpol.NftTable, string, error) {
	src, err := DeriveNetpolBundleLKAL(decls)
	if err != nil {
		return nil, netpol.NftTable{}, "", err
	}
	bundle, err := netpol.DecodeBundle(name, src)
	if err != nil {
		return nil, netpol.NftTable{}, "", fmt.Errorf("k8sdiff: netpol.DecodeBundle(%s): %w", name, err)
	}
	cp, cerr := netpol.Compile(bundle)
	if cerr != nil {
		return nil, netpol.NftTable{}, "", fmt.Errorf("k8sdiff: netpol.Compile(%s): %w", name, cerr)
	}
	runner := &netpol.FakeNftRunner{}
	enforcer, err := netpol.NewEnforcer(runner, sim.NewMemDisk())
	if err != nil {
		return nil, netpol.NftTable{}, "", fmt.Errorf("k8sdiff: netpol.NewEnforcer(%s): %w", name, err)
	}
	if err := enforcer.ApplyCompiled(ctx, cp); err != nil {
		return nil, netpol.NftTable{}, "", fmt.Errorf("k8sdiff: netpol.Enforcer.ApplyCompiled(%s): %w", name, err)
	}
	script := runner.LastScript()
	if script == "" {
		return nil, netpol.NftTable{}, "", fmt.Errorf("k8sdiff: netpol.Enforcer(%s) rendered empty nftables script", name)
	}
	table := netpol.CompileNft(cp)
	return cp, table, script, nil
}

// EvaluateNetpolTCP evaluates an IPv4 TCP packet against both netpol.Evaluate and
// netpol.EvalNft, returning an error if the two disagree or an IP is invalid.
func EvaluateNetpolTCP(
	cp *netpol.CompiledPolicy,
	table netpol.NftTable,
	srcIP, dstIP string,
	port int,
	cs netpol.ConnState,
) (bool, error) {
	srcLo, err := parseIPv4Lo(srcIP)
	if err != nil {
		return false, fmt.Errorf("k8sdiff: srcIP %q: %w", srcIP, err)
	}
	dstLo, err := parseIPv4Lo(dstIP)
	if err != nil {
		return false, fmt.Errorf("k8sdiff: dstIP %q: %w", dstIP, err)
	}
	pkt := netpol.Packet{
		Family:    netpol.FamilyIPv4,
		SrcLo:     srcLo,
		DstLo:     dstLo,
		Protocol:  netpol.PacketProtoTCP,
		DstPort:   port,
		ConnState: cs,
	}
	vEval := netpol.Evaluate(cp, pkt)
	vNft := netpol.EvalNft(table, pkt)
	if vEval != vNft {
		return false, fmt.Errorf("k8sdiff: netpol.Evaluate (%s) != netpol.EvalNft (%s) for %s -> %s:%d (%s)", vEval, vNft, srcIP, dstIP, port, cs)
	}
	return vEval == netpol.VerdictAccept, nil
}

func parseIPv4Lo(ip string) (uint64, error) {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return 0, err
	}
	if !addr.Is4() {
		return 0, fmt.Errorf("not an IPv4 address")
	}
	b := addr.As4()
	return uint64(binary.BigEndian.Uint32(b[:])), nil
}

func lkalField(rec lkal.Record, key string) (lkal.Value, bool) {
	for _, f := range rec.Fields {
		if f.Key == key {
			return f.Value, true
		}
	}
	return nil, false
}

func lkalRecordField(rec lkal.Record, key string) (lkal.Record, bool) {
	v, ok := lkalField(rec, key)
	if !ok {
		return lkal.Record{}, false
	}
	r, ok := v.(lkal.Record)
	return r, ok
}

func lkalStringField(rec lkal.Record, key string) (string, bool) {
	v, ok := lkalField(rec, key)
	if !ok {
		return "", false
	}
	s, ok := v.(lkal.String)
	return string(s), ok
}
