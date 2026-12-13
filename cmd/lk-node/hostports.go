package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"slices"
	"sync"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/hostport"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/cni"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func effectiveNodeListenPorts(cfgPorts, extra []hostport.ListenPort) []hostport.ListenPort {
	if len(extra) == 0 {
		return slices.Clone(cfgPorts)
	}
	out := slices.Clone(extra)
	for _, lp := range cfgPorts {
		found := false
		for _, existing := range out {
			if existing.Proto == lp.Proto && existing.Port == lp.Port {
				found = true
				break
			}
		}
		if !found {
			out = append(out, lp)
		}
	}
	return out
}

func recordFieldValue(rec lkal.Record, key string) (lkal.Value, bool) {
	for _, fld := range rec.Fields {
		if fld.Key == key {
			return fld.Value, true
		}
	}
	return nil, false
}

func rejectNodeConfigPorts(name string, src []byte) error {
	f, err := lkal.Parse(name, src)
	if err != nil {
		return fmt.Errorf("parse %s: %w", name, err)
	}
	root := f.Data()
	unitVal, ok := recordFieldValue(root, "unit")
	if !ok {
		return nil
	}
	unitRec, ok := unitVal.(lkal.Record)
	if !ok {
		return nil
	}
	ctrsVal, ok := recordFieldValue(unitRec, "containers")
	if !ok {
		return nil
	}
	ctrsRec, ok := ctrsVal.(lkal.Record)
	if !ok {
		return nil
	}
	fields := slices.Clone(ctrsRec.Fields)
	slices.SortFunc(fields, func(a, b lkal.Field) int {
		return cmp.Compare(a.Key, b.Key)
	})
	for _, cf := range fields {
		cRec, ok := cf.Value.(lkal.Record)
		if !ok {
			continue
		}
		if _, ok := recordFieldValue(cRec, "ports"); ok {
			return fmt.Errorf("unit.containers.%s.ports is not allowed in node config; host-port bindings are derived only from the placed unit", cf.Key)
		}
	}
	return nil
}

func deriveHostPortSpecsFromWorkDoc(doc lkal.Record) ([]hostport.PortSpec, error) {
	specVal, ok := recordFieldValue(doc, "spec")
	if !ok {
		return nil, errors.New("unit document missing spec")
	}
	specRec, ok := specVal.(lkal.Record)
	if !ok {
		return nil, errors.New("unit document spec must be a record")
	}
	spec, err := work.DecodeUnitSpec(specRec)
	if err != nil {
		return nil, fmt.Errorf("decode unit spec: %w", err)
	}
	return deriveHostPortSpecsFromWorkUnit(spec)
}

func deriveHostPortSpecsFromWorkUnit(spec work.UnitSpec) ([]hostport.PortSpec, error) {
	ordered, err := work.OrderedContainers(spec.Containers)
	if err != nil {
		return nil, fmt.Errorf("order unit containers: %w", err)
	}
	var specs []hostport.PortSpec
	for _, c := range ordered {
		names := make([]string, 0, len(c.Spec.Ports))
		for name := range c.Spec.Ports {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			cp := c.Spec.Ports[name]
			proto := hostport.Protocol(cp.Protocol)
			if proto == "" {
				proto = hostport.ProtocolTCP
			}
			var hp int
			if cp.HostPort != nil {
				hp = int(*cp.HostPort)
			}
			specs = append(specs, hostport.PortSpec{
				Name:          name,
				ContainerPort: int(cp.ContainerPort),
				Protocol:      proto,
				HostPort:      hp,
				HostIP:        cp.HostIP,
			})
		}
	}
	if err := hostport.ValidateUnitPorts(specs); err != nil {
		return nil, err
	}
	return specs, nil
}

func hasActiveHostPorts(specs []hostport.PortSpec) bool {
	for _, p := range specs {
		if p.HostPort > 0 {
			return true
		}
	}
	return false
}

func parseLocalSubnets(tenant string, ranges []node.CNIRangeConfig) (map[string][]netip.Prefix, error) {
	if tenant == "" {
		return nil, nil
	}
	pfxs := make([]netip.Prefix, 0, len(ranges))
	for _, r := range ranges {
		pfx, err := netip.ParsePrefix(r.Subnet)
		if err != nil {
			return nil, fmt.Errorf("parse cni subnet %q: %w", r.Subnet, err)
		}
		if pfx != pfx.Masked() {
			return nil, fmt.Errorf("cni subnet %q must have zero host bits", r.Subnet)
		}
		pfxs = append(pfxs, pfx)
	}
	return map[string][]netip.Prefix{tenant: pfxs}, nil
}

func preflightHostPorts(
	tenant string,
	specs []hostport.PortSpec,
	hasNetpol bool,
	cp *netpol.CompiledPolicy,
	localSubnets map[string][]netip.Prefix,
	allowedRanges hostport.AllowedRanges,
	localAddrs []netip.Addr,
) error {
	if err := allowedRanges.Validate(); err != nil {
		return err
	}
	localSet := make(map[netip.Addr]struct{}, len(localAddrs))
	for _, addr := range localAddrs {
		if !addr.IsValid() || addr.Zone() != "" || addr.Is4In6() {
			return fmt.Errorf("%w: invalid local address %q", hostport.ErrInvalidInput, addr)
		}
		localSet[addr] = struct{}{}
	}
	if !hasActiveHostPorts(specs) {
		return nil
	}
	if tenant == "" || !hasNetpol || cp == nil {
		return errors.New("host ports require a tenanted unit with a netpol block")
	}
	if err := hostport.ValidateUnitPorts(specs); err != nil {
		return err
	}

	var hasV4Subnet, hasV6Subnet bool
	for _, pfx := range localSubnets[tenant] {
		if pfx.Addr().Is4() {
			hasV4Subnet = true
		} else if pfx.Addr().Is6() {
			hasV6Subnet = true
		}
	}
	allCIDRs := netpol.SingleNodeLocalSubnets(cp)
	for _, p := range specs {
		if p.HostPort == 0 {
			continue
		}
		if !allowedRanges.Allows(p.Protocol, uint16(p.HostPort)) {
			return fmt.Errorf("HostPortNotAllowed: %w: %s/%d", hostport.ErrHostPortNotAllowed, p.Protocol, p.HostPort)
		}
		rawIP := p.HostIP
		if rawIP == "" {
			rawIP = hostport.DefaultHostIP
		}
		hostIP, err := hostport.ValidateHostIP(rawIP)
		if err != nil {
			return err
		}
		if hostIP.Is4() && !hasV4Subnet {
			return fmt.Errorf("%w: IPv4 hostIP %s requires an IPv4 CNI range", hostport.ErrFamilyMismatch, hostIP)
		}
		if hostIP.Is6() && !hasV6Subnet {
			return fmt.Errorf("%w: IPv6 hostIP %s requires an IPv6 CNI range", hostport.ErrFamilyMismatch, hostIP)
		}
		if !hostIP.IsUnspecified() {
			for _, pfxs := range allCIDRs {
				for _, pfx := range pfxs {
					if pfx.Contains(hostIP) {
						return fmt.Errorf("%w: hostIP %s falls inside tenant CIDR %s", hostport.ErrInvalidHostIP, hostIP, pfx)
					}
				}
			}
			if _, ok := localSet[hostIP]; !ok {
				return fmt.Errorf("HostIPNotLocal: %w: %s", hostport.ErrHostIPNotLocal, hostIP)
			}
		}
	}
	return nil
}

func parseCNIUnitIPs(raw []byte) ([]netip.Addr, error) {
	res, err := cni.ParseResult(raw)
	if err != nil {
		return nil, err
	}
	var v4, v6 netip.Addr
	for _, entry := range res.IPs {
		var addr netip.Addr
		if pfx, perr := netip.ParsePrefix(entry.Address); perr == nil {
			addr = pfx.Addr()
		} else if a, aerr := netip.ParseAddr(entry.Address); aerr == nil {
			addr = a
		} else {
			return nil, fmt.Errorf("invalid CNI IP %q", entry.Address)
		}
		if !addr.IsValid() || addr.Is4In6() || addr.Zone() != "" {
			return nil, fmt.Errorf("unsupported CNI IP %q", entry.Address)
		}
		if addr.Is4() {
			if v4.IsValid() {
				return nil, fmt.Errorf("duplicate IPv4 address %s in CNI result", addr)
			}
			v4 = addr
		} else {
			if v6.IsValid() {
				return nil, fmt.Errorf("duplicate IPv6 address %s in CNI result", addr)
			}
			v6 = addr
		}
	}
	var out []netip.Addr
	if v4.IsValid() {
		out = append(out, v4)
	}
	if v6.IsValid() {
		out = append(out, v6)
	}
	if len(out) == 0 {
		return nil, errors.New("CNI ADD result contained no unit IPs")
	}
	return out, nil
}

func deriveHostPortBindings(tenant string, unitIPs []netip.Addr, specs []hostport.PortSpec) ([]hostport.HostPortBinding, error) {
	var v4, v6 netip.Addr
	for _, addr := range unitIPs {
		if addr.Is4() {
			v4 = addr
		} else if addr.Is6() {
			v6 = addr
		}
	}
	var bindings []hostport.HostPortBinding
	for _, p := range specs {
		if p.HostPort == 0 {
			continue
		}
		rawIP := p.HostIP
		if rawIP == "" {
			rawIP = hostport.DefaultHostIP
		}
		hostIP, err := hostport.ValidateHostIP(rawIP)
		if err != nil {
			return nil, err
		}
		var unitIP netip.Addr
		if hostIP.Is4() {
			if !v4.IsValid() {
				return nil, fmt.Errorf("%w: no IPv4 unit IP for hostIP %s", hostport.ErrFamilyMismatch, hostIP)
			}
			unitIP = v4
		} else {
			if !v6.IsValid() {
				return nil, fmt.Errorf("%w: no IPv6 unit IP for hostIP %s", hostport.ErrFamilyMismatch, hostIP)
			}
			unitIP = v6
		}
		bindings = append(bindings, hostport.HostPortBinding{
			Tenant:        tenant,
			UnitIP:        unitIP,
			HostIP:        hostIP,
			HostPort:      uint16(p.HostPort),
			ContainerPort: uint16(p.ContainerPort),
			Protocol:      p.Protocol,
		})
	}
	return bindings, nil
}

type hostPortCNIRunner struct {
	inner         node.CNIRunner
	enforcer      *netpol.Enforcer
	net           sim.Net
	sysctl        sim.Disk
	cp            *netpol.CompiledPolicy
	tenant        string
	specs         []hostport.PortSpec
	localSubnets  map[string][]netip.Prefix
	allowedRanges hostport.AllowedRanges
	onError       func(error)

	mu            sync.Mutex
	active        bool
	activeBridges []string
}

func (r *hostPortCNIRunner) Count() int {
	return r.inner.Count()
}

func (r *hostPortCNIRunner) Add(ctx context.Context, step int, containerID, netnsPath string, prevResult []byte) ([]byte, error) {
	res, err := r.inner.Add(ctx, step, containerID, netnsPath, prevResult)
	if err != nil {
		return nil, err
	}
	if step != r.inner.Count()-1 {
		return res, nil
	}
	unitIPs, err := parseCNIUnitIPs(res)
	if err != nil {
		return nil, fmt.Errorf("derive host-port bindings: %w", err)
	}
	bindings, err := deriveHostPortBindings(r.tenant, unitIPs, r.specs)
	if err != nil {
		return nil, fmt.Errorf("derive host-port bindings: %w", err)
	}
	if len(bindings) == 0 {
		return res, nil
	}
	if r.net == nil {
		return nil, errors.New("probe local interface addresses: nil sim.Net")
	}
	localAddrs, err := r.net.InterfaceAddrs()
	if err != nil {
		return nil, fmt.Errorf("probe local interface addresses: %w", err)
	}
	hpCfg := netpol.HostPortConfig{
		Bindings:      bindings,
		LocalSubnets:  r.localSubnets,
		AllowedRanges: r.allowedRanges,
		LocalAddrs:    localAddrs,
	}
	// Install the loopback guard and NAT rules before enabling route_localnet on any tenant bridge.
	if err := r.enforcer.ApplyCompiledWithHostPorts(ctx, r.cp, hpCfg); err != nil {
		return nil, fmt.Errorf("apply netpol host ports: %w", err)
	}
	bridges := netpol.LoopbackHostPortBridges(bindings)
	var enabled []string
	for _, br := range bridges {
		if err := netpol.SetBridgeRouteLocalnet(r.sysctl, br, true); err != nil {
			for _, doneBr := range enabled {
				_ = netpol.SetBridgeRouteLocalnet(r.sysctl, doneBr, false)
			}
			_ = r.enforcer.ApplyCompiled(context.WithoutCancel(ctx), r.cp)
			return nil, fmt.Errorf("enable route_localnet on %s: %w", br, err)
		}
		enabled = append(enabled, br)
	}
	r.mu.Lock()
	r.active = true
	r.activeBridges = enabled
	r.mu.Unlock()
	return res, nil
}

func (r *hostPortCNIRunner) Del(ctx context.Context, step int, containerID, netnsPath string, prevResult []byte) error {
	var cleanupErr error
	if step == r.inner.Count()-1 {
		r.mu.Lock()
		wasActive := r.active
		bridges := r.activeBridges
		r.active = false
		r.activeBridges = nil
		r.mu.Unlock()
		if wasActive {
			for _, br := range bridges {
				if err := netpol.SetBridgeRouteLocalnet(r.sysctl, br, false); err != nil && !errors.Is(err, fs.ErrNotExist) {
					cleanupErr = errors.Join(cleanupErr, err)
					if r.onError != nil {
						r.onError(fmt.Errorf("disable route_localnet on %s: %w", br, err))
					}
				}
			}
			// Remove host-port DNAT rules before IPAM releases the unit IP.
			if err := r.enforcer.ApplyCompiled(ctx, r.cp); err != nil {
				cleanupErr = errors.Join(cleanupErr, err)
				if r.onError != nil {
					r.onError(fmt.Errorf("revert netpol host ports: %w", err))
				}
			}
		}
	}
	delErr := r.inner.Del(ctx, step, containerID, netnsPath, prevResult)
	return errors.Join(cleanupErr, delErr)
}
