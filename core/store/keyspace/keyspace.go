// Package keyspace encodes, validates, and parses store keys across the canonical key families.
package keyspace

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	TenantsPrefix        = "/sys/tenants/"
	NodesPrefix          = "/sys/nodes/"
	NodeHealthPrefix     = "/sys/node-health/"
	EvictionBudgetKey    = "/sys/liveness/evictions"
	LeadersPrefix        = "/sys/leaders/"
	GateReplicasPrefix   = "/sys/gate-replicas/"
	CABundleKey          = "/sys/ca/bundle"
	CASignersPrefix      = "/sys/ca/signers/"
	CSRPrefix            = "/sys/csr/"
	JoinTokensPrefix     = "/sys/join-tokens/"
	NodeIdentitiesPrefix = "/sys/node-identities/"
	PoliciesPrefix       = "/sys/policies/"
	PolicyEntitiesPrefix = "/sys/policy-entities/"
	NodeInventoryPrefix  = "/sys/node-inventory/"
	HostPortsPrefix      = "/sys/host-ports/"
	TenantNetworksPrefix = "/sys/tenant-networks/"
	SubnetLeasesPrefix   = "/sys/subnet-leases/"
	CIDRQuarantinePrefix = "/sys/cidr-quarantine/"

	BindingPrefix  = "bind/"
	BackRefsPrefix = "ref/"
)

// Family identifies one of the canonical store key families.
type Family uint8

const (
	FamilyObject Family = iota + 1
	FamilyOwnership
	FamilyBackRef
	FamilyBinding
	FamilySchema
	FamilyTenant
	FamilyNode
	FamilyEvictionBudget
	FamilyNodeHealth
	FamilyLeader
	FamilyGateReplica
	FamilyCABundle
	FamilyCASigner
	FamilyCSR
	FamilyJoinToken
	FamilyNodeIdentity
	FamilyPolicy
	FamilyPolicyEntity
	FamilyNodeInventory
	FamilyHostPort
	FamilyTenantNetwork
	FamilySubnetLease
	FamilyCIDRQuarantine
)

// Object identifies a resource object by group, kind, and name.
type Object struct{ Group, Kind, Name string }

// Key represents a canonical store key in one of the canonical key families.
type Key struct {
	Family       Family
	Tenant       string
	Object       Object
	Source       Object
	IdentityHash string
	Version      string
	Node         string
	Role         string
	LeaderSlot   string
	Instance     string
	ID           string
	TokenID      string
	Name         string
	Proto        string
	Port         int
	IPFamily     string
	PrefixKey    string
}

// TenantPrefix returns the absolute prefix "/t/<tenant>/".
func TenantPrefix(tenant string) (string, error) {
	if err := ValidateTenant(tenant); err != nil {
		return "", err
	}
	return "/t/" + tenant + "/", nil
}

// SchemaPrefix returns the absolute prefix "/x/<identityHash>/schema/".
func SchemaPrefix(identityHash string) (string, error) {
	if err := ValidateIdentityHash(identityHash); err != nil {
		return "", err
	}
	return "/x/" + identityHash + "/schema/", nil
}

// ObjectPrefix returns the tenant-relative prefix "o/<group>/<kind>/".
func ObjectPrefix(group, kind string) (string, error) {
	return groupKindPrefix("o/", group, kind)
}

// OwnershipPrefix returns the tenant-relative prefix "own/<group>/<kind>/".
func OwnershipPrefix(group, kind string) (string, error) {
	return groupKindPrefix("own/", group, kind)
}

func groupKindPrefix(area, group, kind string) (string, error) {
	if err := ValidateGroup(group); err != nil {
		return "", err
	}
	if err := ValidateKind(kind); err != nil {
		return "", err
	}
	return area + group + "/" + kind + "/", nil
}

// BackRefPrefix returns the tenant-relative prefix "ref/<targetQKind>/<targetName>/".
func BackRefPrefix(target Object) (string, error) {
	qKind, err := QualifiedKind(target.Group, target.Kind)
	if err != nil {
		return "", err
	}
	if err := ValidateName(target.Name); err != nil {
		return "", err
	}
	return "ref/" + qKind + "/" + target.Name + "/", nil
}

func LeaderRolePrefix(role string) (string, error) {
	if err := ValidateRole(role); err != nil {
		return "", err
	}
	return LeadersPrefix + role + "/", nil
}

func HostPortNodePrefix(node string) (string, error) {
	if err := ValidateNode(node); err != nil {
		return "", err
	}
	return HostPortsPrefix + node + "/", nil
}

func SubnetLeaseNodePrefix(node string) (string, error) {
	if err := ValidateNode(node); err != nil {
		return "", err
	}
	return SubnetLeasesPrefix + node + "/", nil
}

func CIDRQuarantineFamilyPrefix(ipFamily string) (string, error) {
	if err := ValidateIPFamily(ipFamily); err != nil {
		return "", err
	}
	return CIDRQuarantinePrefix + ipFamily + "/", nil
}

// Encode formats k as a canonical absolute store key.
func (k Key) Encode() (string, error) {
	switch k.Family {
	case FamilyObject, FamilyOwnership, FamilyBackRef, FamilyBinding:
		rel, err := k.Rel()
		if err != nil {
			return "", err
		}
		return "/t/" + k.Tenant + "/" + rel, nil
	case FamilySchema:
		if k != (Key{Family: FamilySchema, IdentityHash: k.IdentityHash, Version: k.Version}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidateIdentityHash(k.IdentityHash); err != nil {
			return "", err
		}
		if err := ValidateVersion(k.Version); err != nil {
			return "", err
		}
		return "/x/" + k.IdentityHash + "/schema/" + k.Version, nil
	case FamilyTenant:
		if k != (Key{Family: FamilyTenant, Tenant: k.Tenant}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidateTenant(k.Tenant); err != nil {
			return "", err
		}
		return TenantsPrefix + k.Tenant, nil
	case FamilyNode:
		if k != (Key{Family: FamilyNode, Node: k.Node}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidateNode(k.Node); err != nil {
			return "", err
		}
		return NodesPrefix + k.Node, nil
	case FamilyEvictionBudget:
		if k != (Key{Family: FamilyEvictionBudget}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		return EvictionBudgetKey, nil
	case FamilyNodeHealth:
		if k != (Key{Family: FamilyNodeHealth, Node: k.Node}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidateNode(k.Node); err != nil {
			return "", err
		}
		return NodeHealthPrefix + k.Node, nil
	case FamilyLeader:
		if k != (Key{Family: FamilyLeader, Role: k.Role, LeaderSlot: k.LeaderSlot}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidateRole(k.Role); err != nil {
			return "", err
		}
		if err := ValidateLeaderSlot(k.LeaderSlot); err != nil {
			return "", err
		}
		return LeadersPrefix + k.Role + "/" + k.LeaderSlot, nil
	case FamilyGateReplica:
		if k != (Key{Family: FamilyGateReplica, Instance: k.Instance}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidateInstance(k.Instance); err != nil {
			return "", err
		}
		return GateReplicasPrefix + k.Instance, nil
	case FamilyCABundle:
		if k != (Key{Family: FamilyCABundle}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		return CABundleKey, nil
	case FamilyCASigner:
		if k != (Key{Family: FamilyCASigner, ID: k.ID}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidateID(k.ID); err != nil {
			return "", err
		}
		return CASignersPrefix + k.ID, nil
	case FamilyCSR:
		if k != (Key{Family: FamilyCSR, ID: k.ID}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidateID(k.ID); err != nil {
			return "", err
		}
		return CSRPrefix + k.ID, nil
	case FamilyJoinToken:
		if k != (Key{Family: FamilyJoinToken, TokenID: k.TokenID}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidateTokenID(k.TokenID); err != nil {
			return "", err
		}
		return JoinTokensPrefix + k.TokenID, nil
	case FamilyNodeIdentity:
		if k != (Key{Family: FamilyNodeIdentity, Node: k.Node}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidateNode(k.Node); err != nil {
			return "", err
		}
		return NodeIdentitiesPrefix + k.Node, nil
	case FamilyPolicy:
		if k != (Key{Family: FamilyPolicy, Name: k.Name}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidatePolicyName(k.Name); err != nil {
			return "", err
		}
		return PoliciesPrefix + k.Name, nil
	case FamilyPolicyEntity:
		if k != (Key{Family: FamilyPolicyEntity, Name: k.Name}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidatePolicyName(k.Name); err != nil {
			return "", err
		}
		return PolicyEntitiesPrefix + k.Name, nil
	case FamilyNodeInventory:
		if k != (Key{Family: FamilyNodeInventory, Node: k.Node}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidateNode(k.Node); err != nil {
			return "", err
		}
		return NodeInventoryPrefix + k.Node, nil
	case FamilyHostPort:
		if k != (Key{Family: FamilyHostPort, Node: k.Node, Proto: k.Proto, Port: k.Port}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidateNode(k.Node); err != nil {
			return "", err
		}
		if err := ValidateProto(k.Proto); err != nil {
			return "", err
		}
		if err := ValidatePort(k.Port); err != nil {
			return "", err
		}
		return HostPortsPrefix + k.Node + "/" + k.Proto + "/" + strconv.Itoa(k.Port), nil
	case FamilyTenantNetwork:
		if k != (Key{Family: FamilyTenantNetwork, Tenant: k.Tenant}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidateTenant(k.Tenant); err != nil {
			return "", err
		}
		return TenantNetworksPrefix + k.Tenant, nil
	case FamilySubnetLease:
		if k != (Key{Family: FamilySubnetLease, Node: k.Node, Tenant: k.Tenant}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidateNode(k.Node); err != nil {
			return "", err
		}
		if err := ValidateTenant(k.Tenant); err != nil {
			return "", err
		}
		return SubnetLeasesPrefix + k.Node + "/" + k.Tenant, nil
	case FamilyCIDRQuarantine:
		if k != (Key{Family: FamilyCIDRQuarantine, IPFamily: k.IPFamily, PrefixKey: k.PrefixKey}) {
			return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
		}
		if err := ValidateCIDRPrefixKey(k.IPFamily, k.PrefixKey); err != nil {
			return "", err
		}
		return CIDRQuarantinePrefix + k.IPFamily + "/" + k.PrefixKey, nil
	default:
		return "", fmt.Errorf("%w: unknown family %d", ErrInvalid, k.Family)
	}
}

// Rel formats k as a tenant-relative store key. It fails for cluster-scoped families.
func (k Key) Rel() (string, error) {
	switch k.Family {
	case FamilyObject:
		return encodeObjectRel("o", k)
	case FamilyOwnership:
		return encodeObjectRel("own", k)
	case FamilyBackRef:
		return encodeBackRefRel(k)
	case FamilyBinding:
		return encodeBindingRel(k)
	case FamilySchema, FamilyTenant, FamilyNode, FamilyEvictionBudget, FamilyNodeHealth,
		FamilyLeader, FamilyGateReplica, FamilyCABundle, FamilyCASigner, FamilyCSR,
		FamilyJoinToken, FamilyNodeIdentity, FamilyPolicy, FamilyPolicyEntity,
		FamilyNodeInventory, FamilyHostPort, FamilyTenantNetwork, FamilySubnetLease,
		FamilyCIDRQuarantine:
		return "", fmt.Errorf("%w: family %d has no tenant-relative key", ErrInvalid, k.Family)
	default:
		return "", fmt.Errorf("%w: unknown family %d", ErrInvalid, k.Family)
	}
}

func validateObject(obj Object) error {
	if err := ValidateGroup(obj.Group); err != nil {
		return err
	}
	if err := ValidateKind(obj.Kind); err != nil {
		return err
	}
	return ValidateName(obj.Name)
}

func encodeObjectRel(area string, k Key) (string, error) {
	if k != (Key{Family: k.Family, Tenant: k.Tenant, Object: k.Object}) {
		return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
	}
	if err := ValidateTenant(k.Tenant); err != nil {
		return "", err
	}
	if err := validateObject(k.Object); err != nil {
		return "", err
	}
	return area + "/" + k.Object.Group + "/" + k.Object.Kind + "/" + k.Object.Name, nil
}

func encodeBackRefRel(k Key) (string, error) {
	if k != (Key{Family: FamilyBackRef, Tenant: k.Tenant, Object: k.Object, Source: k.Source}) {
		return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
	}
	if err := ValidateTenant(k.Tenant); err != nil {
		return "", err
	}
	tQKind, err := QualifiedKind(k.Object.Group, k.Object.Kind)
	if err != nil {
		return "", err
	}
	if err := ValidateName(k.Object.Name); err != nil {
		return "", err
	}
	sQKind, err := QualifiedKind(k.Source.Group, k.Source.Kind)
	if err != nil {
		return "", err
	}
	if err := ValidateName(k.Source.Name); err != nil {
		return "", err
	}
	return "ref/" + tQKind + "/" + k.Object.Name + "/" + sQKind + "/" + k.Source.Name, nil
}

func encodeBindingRel(k Key) (string, error) {
	if k != (Key{Family: FamilyBinding, Tenant: k.Tenant, IdentityHash: k.IdentityHash}) {
		return "", fmt.Errorf("%w: unexpected non-zero fields for family %d", ErrInvalid, k.Family)
	}
	if err := ValidateTenant(k.Tenant); err != nil {
		return "", err
	}
	if err := ValidateIdentityHash(k.IdentityHash); err != nil {
		return "", err
	}
	return BindingPrefix + k.IdentityHash, nil
}

// Parse parses a canonical absolute store key.
func Parse(key string) (Key, error) {
	switch {
	case strings.HasPrefix(key, "/t/"):
		tenant, rel, ok := strings.Cut(key[len("/t/"):], "/")
		if !ok {
			return Key{}, fmt.Errorf("%w: key %q missing tenant-relative part", ErrInvalid, key)
		}
		return ParseRel(tenant, rel)
	case strings.HasPrefix(key, "/x/"):
		hash, area, ver, ok := split3(key[len("/x/"):])
		if !ok || area != "schema" {
			return Key{}, fmt.Errorf("%w: invalid schema key %q", ErrInvalid, key)
		}
		if err := ValidateIdentityHash(hash); err != nil {
			return Key{}, err
		}
		if err := ValidateVersion(ver); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilySchema, IdentityHash: hash, Version: ver}, nil
	case strings.HasPrefix(key, TenantsPrefix):
		tenant := key[len(TenantsPrefix):]
		if err := ValidateTenant(tenant); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilyTenant, Tenant: tenant}, nil
	case strings.HasPrefix(key, NodesPrefix):
		node := key[len(NodesPrefix):]
		if err := ValidateNode(node); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilyNode, Node: node}, nil
	case strings.HasPrefix(key, NodeHealthPrefix):
		node := key[len(NodeHealthPrefix):]
		if err := ValidateNode(node); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilyNodeHealth, Node: node}, nil
	case key == EvictionBudgetKey:
		return Key{Family: FamilyEvictionBudget}, nil
	case strings.HasPrefix(key, LeadersPrefix):
		role, slot, ok := split2(key[len(LeadersPrefix):])
		if !ok {
			return Key{}, fmt.Errorf("%w: invalid leader key %q", ErrInvalid, key)
		}
		if err := ValidateRole(role); err != nil {
			return Key{}, err
		}
		if err := ValidateLeaderSlot(slot); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilyLeader, Role: role, LeaderSlot: slot}, nil
	case strings.HasPrefix(key, GateReplicasPrefix):
		inst := key[len(GateReplicasPrefix):]
		if err := ValidateInstance(inst); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilyGateReplica, Instance: inst}, nil
	case key == CABundleKey:
		return Key{Family: FamilyCABundle}, nil
	case strings.HasPrefix(key, CASignersPrefix):
		id := key[len(CASignersPrefix):]
		if err := ValidateID(id); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilyCASigner, ID: id}, nil
	case strings.HasPrefix(key, CSRPrefix):
		id := key[len(CSRPrefix):]
		if err := ValidateID(id); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilyCSR, ID: id}, nil
	case strings.HasPrefix(key, JoinTokensPrefix):
		tokenID := key[len(JoinTokensPrefix):]
		if err := ValidateTokenID(tokenID); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilyJoinToken, TokenID: tokenID}, nil
	case strings.HasPrefix(key, NodeIdentitiesPrefix):
		node := key[len(NodeIdentitiesPrefix):]
		if err := ValidateNode(node); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilyNodeIdentity, Node: node}, nil
	case strings.HasPrefix(key, PoliciesPrefix):
		name := key[len(PoliciesPrefix):]
		if err := ValidatePolicyName(name); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilyPolicy, Name: name}, nil
	case strings.HasPrefix(key, PolicyEntitiesPrefix):
		name := key[len(PolicyEntitiesPrefix):]
		if err := ValidatePolicyName(name); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilyPolicyEntity, Name: name}, nil
	case strings.HasPrefix(key, NodeInventoryPrefix):
		node := key[len(NodeInventoryPrefix):]
		if err := ValidateNode(node); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilyNodeInventory, Node: node}, nil
	case strings.HasPrefix(key, HostPortsPrefix):
		node, proto, portStr, ok := split3(key[len(HostPortsPrefix):])
		if !ok {
			return Key{}, fmt.Errorf("%w: invalid host port key %q", ErrInvalid, key)
		}
		if err := ValidateNode(node); err != nil {
			return Key{}, err
		}
		if err := ValidateProto(proto); err != nil {
			return Key{}, err
		}
		port, ok := parsePosDecimal(portStr, 1, 65535)
		if !ok {
			return Key{}, fmt.Errorf("%w: invalid port %q", ErrInvalid, portStr)
		}
		return Key{Family: FamilyHostPort, Node: node, Proto: proto, Port: port}, nil
	case strings.HasPrefix(key, TenantNetworksPrefix):
		tenant := key[len(TenantNetworksPrefix):]
		if err := ValidateTenant(tenant); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilyTenantNetwork, Tenant: tenant}, nil
	case strings.HasPrefix(key, SubnetLeasesPrefix):
		node, tenant, ok := split2(key[len(SubnetLeasesPrefix):])
		if !ok {
			return Key{}, fmt.Errorf("%w: invalid subnet lease key %q", ErrInvalid, key)
		}
		if err := ValidateNode(node); err != nil {
			return Key{}, err
		}
		if err := ValidateTenant(tenant); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilySubnetLease, Node: node, Tenant: tenant}, nil
	case strings.HasPrefix(key, CIDRQuarantinePrefix):
		ipFamily, prefixKey, ok := split2(key[len(CIDRQuarantinePrefix):])
		if !ok {
			return Key{}, fmt.Errorf("%w: invalid cidr quarantine key %q", ErrInvalid, key)
		}
		if err := ValidateCIDRPrefixKey(ipFamily, prefixKey); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilyCIDRQuarantine, IPFamily: ipFamily, PrefixKey: prefixKey}, nil
	default:
		return Key{}, fmt.Errorf("%w: unknown key prefix in %q", ErrInvalid, key)
	}
}

// ParseRel parses a canonical tenant-relative store key for the given tenant.
func ParseRel(tenant, rel string) (Key, error) {
	if err := ValidateTenant(tenant); err != nil {
		return Key{}, err
	}
	if rel == "" || rel[0] == '/' {
		return Key{}, fmt.Errorf("%w: invalid relative key %q", ErrInvalid, rel)
	}
	area, rest, ok := strings.Cut(rel, "/")
	if !ok {
		return Key{}, fmt.Errorf("%w: relative key %q missing area separator", ErrInvalid, rel)
	}
	switch area {
	case "o":
		return parseObjectRel(FamilyObject, tenant, rest)
	case "own":
		return parseObjectRel(FamilyOwnership, tenant, rest)
	case "ref":
		return parseBackRefRel(tenant, rest)
	case "bind":
		if err := ValidateIdentityHash(rest); err != nil {
			return Key{}, err
		}
		return Key{Family: FamilyBinding, Tenant: tenant, IdentityHash: rest}, nil
	default:
		return Key{}, fmt.Errorf("%w: unknown tenant-relative area %q", ErrInvalid, area)
	}
}

func parseObjectRel(fam Family, tenant, rest string) (Key, error) {
	group, kind, name, ok := split3(rest)
	if !ok {
		return Key{}, fmt.Errorf("%w: invalid object key segments %q", ErrInvalid, rest)
	}
	obj := Object{Group: group, Kind: kind, Name: name}
	if err := validateObject(obj); err != nil {
		return Key{}, err
	}
	return Key{Family: fam, Tenant: tenant, Object: obj}, nil
}

func parseBackRefRel(tenant, rest string) (Key, error) {
	tQKind, tName, sQKind, sName, ok := split4(rest)
	if !ok {
		return Key{}, fmt.Errorf("%w: invalid back-reference segments %q", ErrInvalid, rest)
	}
	tGroup, tKind, err := ParseQualifiedKind(tQKind)
	if err != nil {
		return Key{}, err
	}
	if err := ValidateName(tName); err != nil {
		return Key{}, err
	}
	sGroup, sKind, err := ParseQualifiedKind(sQKind)
	if err != nil {
		return Key{}, err
	}
	if err := ValidateName(sName); err != nil {
		return Key{}, err
	}
	return Key{
		Family: FamilyBackRef,
		Tenant: tenant,
		Object: Object{Group: tGroup, Kind: tKind, Name: tName},
		Source: Object{Group: sGroup, Kind: sKind, Name: sName},
	}, nil
}

func split2(s string) (a, b string, ok bool) {
	a, b, ok = strings.Cut(s, "/")
	if !ok || strings.IndexByte(b, '/') >= 0 {
		return "", "", false
	}
	return a, b, true
}

func split3(s string) (a, b, c string, ok bool) {
	a, rest, ok := strings.Cut(s, "/")
	if !ok {
		return "", "", "", false
	}
	b, c, ok = strings.Cut(rest, "/")
	if !ok || strings.IndexByte(c, '/') >= 0 {
		return "", "", "", false
	}
	return a, b, c, true
}

func split4(s string) (a, b, c, d string, ok bool) {
	a, rest, ok := strings.Cut(s, "/")
	if !ok {
		return "", "", "", "", false
	}
	b, c, d, ok = split3(rest)
	return a, b, c, d, ok
}
