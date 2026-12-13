package netpol

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"slices"

	"github.com/Kaikei-e/Nayutar/core/hostport"
)

var errNilCompiled = errors.New("netpol: compiled policy must be non-nil")

// DeployErrorCode classifies deployability failures that lie outside the modelled policy semantics.
type DeployErrorCode string

const (
	ErrWholeAddressSpaceCIDR DeployErrorCode = "whole_address_space_cidr"
	ErrIPv4MappedCIDR        DeployErrorCode = "ipv4_mapped_cidr"
	ErrBridgeNameCollision   DeployErrorCode = "bridge_name_collision"
	ErrInvalidHostPort       DeployErrorCode = "invalid_host_port"
)

// DeployError reports a bundle that compiles but cannot be enforced safely on a node.
type DeployError struct {
	Code    DeployErrorCode
	Message string
	Err     error
}

func (e *DeployError) Error() string {
	if e.Message == "" {
		return "netpol: " + string(e.Code)
	}
	return fmt.Sprintf("netpol: %s: %s", e.Code, e.Message)
}

func (e *DeployError) Unwrap() error {
	return e.Err
}

// HostPortConfig supplies active host-port bindings together with node-local subnet, range, and address bounds.
type HostPortConfig struct {
	Bindings      []hostport.HostPortBinding
	LocalSubnets  map[string][]netip.Prefix
	AllowedRanges hostport.AllowedRanges
	LocalAddrs    []netip.Addr
}

var (
	ipv4MappedPrefix   = Prefix{Family: FamilyIPv6, Lo: 0x0000ffff00000000, Bits: 96}
	ipv4LoopbackPrefix = Prefix{Family: FamilyIPv4, Lo: 0x7f000000, Bits: 8}
	ipv6LoopbackPrefix = Prefix{Family: FamilyIPv6, Lo: 1, Bits: 128}
)

func prefixToNetip(p Prefix) netip.Prefix {
	if p.Family == FamilyIPv4 {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], uint32(p.Lo))
		return netip.PrefixFrom(netip.AddrFrom4(b), p.Bits)
	}
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], p.Hi)
	binary.BigEndian.PutUint64(b[8:], p.Lo)
	return netip.PrefixFrom(netip.AddrFrom16(b), p.Bits)
}

// SingleNodeLocalSubnets builds a localSubnets map covering each tenant's full policy CIDRs.
func SingleNodeLocalSubnets(cp *CompiledPolicy) map[string][]netip.Prefix {
	if cp == nil {
		return nil
	}
	out := make(map[string][]netip.Prefix, len(cp.Tenants))
	for _, t := range cp.Tenants {
		pfxs := make([]netip.Prefix, len(t.CIDRs))
		for i, c := range t.CIDRs {
			pfxs[i] = prefixToNetip(c)
		}
		out[t.Tenant] = pfxs
	}
	return out
}

// CheckDeployable rejects tenant CIDRs that cover the whole address space or touch ::ffff:0:0/96,
// and tenants whose bridge names collide.
func CheckDeployable(tenants []TenantPolicy) error {
	bridges := make(map[string]string, len(tenants))
	for _, t := range tenants {
		for _, c := range t.CIDRs {
			if c.Bits == 0 {
				return &DeployError{
					Code:    ErrWholeAddressSpaceCIDR,
					Message: fmt.Sprintf("tenant %q CIDR %s covers the whole address space", t.Tenant, c.String()),
				}
			}
			if c.Family == FamilyIPv6 && PrefixesOverlap(c, ipv4MappedPrefix) {
				return &DeployError{
					Code:    ErrIPv4MappedCIDR,
					Message: fmt.Sprintf("tenant %q CIDR %s overlaps ::ffff:0:0/96", t.Tenant, c.String()),
				}
			}
		}
		br := TenantBridgeName(t.Tenant)
		if other, dup := bridges[br]; dup {
			return &DeployError{
				Code:    ErrBridgeNameCollision,
				Message: fmt.Sprintf("tenants %q and %q share bridge name %s", other, t.Tenant, br),
			}
		}
		bridges[br] = t.Tenant
	}
	return nil
}

// CheckDeployableWithHostPorts extends CheckDeployable with host-port range, tenant CIDR,
// and node-local subnet validation.
func CheckDeployableWithHostPorts(tenants []TenantPolicy, hp HostPortConfig) error {
	if err := CheckDeployable(tenants); err != nil {
		return err
	}
	tenantMap := make(map[string]TenantPolicy, len(tenants))
	var allCIDRs []netip.Prefix
	for _, t := range tenants {
		tenantMap[t.Tenant] = t
		for _, c := range t.CIDRs {
			if len(hp.Bindings) > 0 {
				if c.Family == FamilyIPv4 && PrefixesOverlap(c, ipv4LoopbackPrefix) {
					return &DeployError{
						Code:    ErrInvalidHostPort,
						Message: fmt.Sprintf("tenant %q CIDR %s overlaps 127.0.0.0/8", t.Tenant, c.String()),
						Err:     hostport.ErrInvalidInput,
					}
				}
				if c.Family == FamilyIPv6 && PrefixesOverlap(c, ipv6LoopbackPrefix) {
					return &DeployError{
						Code:    ErrInvalidHostPort,
						Message: fmt.Sprintf("tenant %q CIDR %s overlaps ::1/128", t.Tenant, c.String()),
						Err:     hostport.ErrInvalidInput,
					}
				}
			}
			allCIDRs = append(allCIDRs, prefixToNetip(c))
		}
	}
	for _, b := range hp.Bindings {
		if b.Tenant == "" {
			continue
		}
		if _, ok := tenantMap[b.Tenant]; !ok {
			return &DeployError{
				Code:    ErrInvalidHostPort,
				Message: fmt.Sprintf("binding tenant %q is not in policy", b.Tenant),
				Err:     hostport.ErrInvalidInput,
			}
		}
	}
	if err := hostport.ValidateDeployable(hp.Bindings, allCIDRs, hp.LocalSubnets, hp.AllowedRanges, hp.LocalAddrs); err != nil {
		return &DeployError{
			Code:    ErrInvalidHostPort,
			Message: err.Error(),
			Err:     err,
		}
	}
	subnetTenants := make([]string, 0, len(hp.LocalSubnets))
	for t := range hp.LocalSubnets {
		subnetTenants = append(subnetTenants, t)
	}
	slices.Sort(subnetTenants)
	for _, t := range subnetTenants {
		tp, ok := tenantMap[t]
		if !ok {
			continue
		}
		for _, sub := range hp.LocalSubnets[t] {
			subPfx, err := PrefixFromNetip(sub)
			if err != nil {
				return &DeployError{
					Code:    ErrInvalidHostPort,
					Message: err.Error(),
					Err:     hostport.ErrInvalidInput,
				}
			}
			covered := false
			for _, c := range tp.CIDRs {
				if c.ContainsPrefix(subPfx) {
					covered = true
					break
				}
			}
			if !covered {
				return &DeployError{
					Code:    ErrInvalidHostPort,
					Message: fmt.Sprintf("localSubnet %s for tenant %q is outside tenant CIDRs", sub, t),
					Err:     hostport.ErrCrossNodeTarget,
				}
			}
		}
	}
	return nil
}

func canonicalHostPortBindings(in []hostport.HostPortBinding) []hostport.HostPortBinding {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	slices.SortFunc(out, func(a, b hostport.HostPortBinding) int {
		if c := cmp.Compare(a.Tenant, b.Tenant); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Protocol, b.Protocol); c != 0 {
			return c
		}
		if c := cmp.Compare(a.HostPort, b.HostPort); c != 0 {
			return c
		}
		if a.HostIP.Is4() != b.HostIP.Is4() {
			if a.HostIP.Is4() {
				return -1
			}
			return 1
		}
		if c := a.HostIP.Compare(b.HostIP); c != 0 {
			return c
		}
		if c := a.UnitIP.Compare(b.UnitIP); c != 0 {
			return c
		}
		return cmp.Compare(a.ContainerPort, b.ContainerPort)
	})
	return out
}

func verifyDeployable(cp *CompiledPolicy) (*CompiledPolicy, error) {
	if cp == nil {
		return nil, errNilCompiled
	}
	verified, cerr := Compile(PolicyBundle{Tenants: cp.Tenants})
	if cerr != nil {
		return nil, cerr
	}
	if err := CheckDeployable(verified.Tenants); err != nil {
		return nil, err
	}
	return verified, nil
}

func verifyDeployableWithHostPorts(cp *CompiledPolicy, hp HostPortConfig) (*CompiledPolicy, []hostport.HostPortBinding, error) {
	if cp == nil {
		return nil, nil, errNilCompiled
	}
	verified, cerr := Compile(PolicyBundle{Tenants: cp.Tenants})
	if cerr != nil {
		return nil, nil, cerr
	}
	if err := CheckDeployableWithHostPorts(verified.Tenants, hp); err != nil {
		return nil, nil, err
	}
	return verified, canonicalHostPortBindings(hp.Bindings), nil
}
