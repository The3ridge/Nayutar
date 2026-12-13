//go:build drt

package drt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

type keyspaceKey struct {
	Family     string `json:"family"`
	Tenant     string `json:"tenant"`
	Group      string `json:"group"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	SGroup     string `json:"sgroup"`
	SKind      string `json:"skind"`
	SName      string `json:"sname"`
	Hash       string `json:"hash"`
	Version    string `json:"version"`
	Node       string `json:"node"`
	Role       string `json:"role"`
	LeaderSlot string `json:"leader_slot"`
	Instance   string `json:"instance"`
	ID         string `json:"id"`
	TokenID    string `json:"token_id"`
	PolicyName string `json:"policy_name"`
	Proto      string `json:"proto"`
	Port       int    `json:"port"`
	IPFamily   string `json:"ip_family"`
	PrefixKey  string `json:"prefix_key"`
}

type keyspaceCase struct {
	ID     int
	Op     string
	Key    keyspaceKey
	Tenant string
	Text   string
}

func (c keyspaceCase) MarshalJSON() ([]byte, error) {
	switch c.Op {
	case "encode", "rel":
		return json.Marshal(struct {
			ID  int         `json:"id"`
			Op  string      `json:"op"`
			Key keyspaceKey `json:"key"`
		}{c.ID, c.Op, c.Key})
	case "parse":
		return json.Marshal(struct {
			ID   int    `json:"id"`
			Op   string `json:"op"`
			Text string `json:"text"`
		}{c.ID, c.Op, c.Text})
	case "parserel":
		return json.Marshal(struct {
			ID     int    `json:"id"`
			Op     string `json:"op"`
			Tenant string `json:"tenant"`
			Text   string `json:"text"`
		}{c.ID, c.Op, c.Tenant, c.Text})
	default:
		return nil, fmt.Errorf("unknown op %q", c.Op)
	}
}

type keyspaceResult struct {
	ID   int         `json:"id"`
	OK   bool        `json:"ok"`
	Text string      `json:"text"`
	Key  keyspaceKey `json:"key"`
}

var (
	keyspaceOps         = []string{"encode", "rel", "parse", "parserel"}
	keyspaceRelFamilies = []string{"object", "ownership", "backref", "binding"}
	keyspaceSysFamilies = []string{
		"tenant", "node", "eviction_budget", "node_health",
		"leader", "gate_replica", "ca_bundle", "ca_signer", "csr",
		"join_token", "node_identity", "policy", "policy_entity",
		"node_inventory", "host_port", "tenant_network", "subnet_lease",
		"cidr_quarantine",
	}
	keyspaceClusterFamilies = append([]string{"schema"}, keyspaceSysFamilies...)
	keyspaceFamilyNames     = append(append([]string{}, keyspaceRelFamilies...), keyspaceClusterFamilies...)
	keyspaceAlnum           = "abcdefghijklmnopqrstuvwxyz0123456789"
	keyspaceHexLower        = "0123456789abcdef"
	keyspaceSampleHash      = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	keyspaceMax253Group = strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 61)
	keyspaceMax254Group = strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 62)

	keyspaceHostileValues = []string{
		"",
		".",
		"..",
		"a..b",
		".a",
		"a.",
		"-a",
		"a-",
		"A",
		"a_b",
		"a/b",
		"a%2Fb",
		"a b",
		"a\x00",
		"\x7f",
		"é",
		"α",
		"core",
		"apps",
		"x.core",
		"widget.apps",
		strings.Repeat("a", 64),
		strings.Repeat("a", 254),
		keyspaceMax254Group,
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcde",
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0",
		"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF",
		strings.Repeat("0", 31) + "g" + strings.Repeat("0", 32),
		"ab-12c",
		"abc12",
		"abc1234",
		"0.0.0.0_0",
		"10.20.0.1_16",
		"010.20.0.0_16",
		"10.20.0.0_016",
		"10.20.0.0_33",
		"256.0.0.0_8",
		"00000000000000000000000000000000_0",
		"00000000000000000000000000000000_1",
		"00000000000000000000000000000000_80",
		"00000000000000000000800000000000_81",
		"00000000000000000000ffff00000000_96",
		"00000000000000000000ffff0a000001_128",
		"FD000010000000000000000000000000_48",
		"fd000010000000000000000000000001_48",
		"fd000010000000000000000000000000_048",
		"fd000010000000000000000000000000_129",
	}

	keyspaceBackRefValidQKinds = []string{
		"secret",
		"widget.widgets.example.com",
		"core",
		"a.b.c",
		"widget." + strings.Repeat("a", 64) + ".b",
		"widget." + strings.Repeat("a", 100) + ".example.com",
		strings.Repeat("k", 63),
		strings.Repeat("k", 63) + "." + keyspaceMax253Group,
	}

	keyspaceBackRefNearMissQKinds = []string{
		"widget.apps",
		"x.core",
		"core.core",
		"a.b",
		".widgets.example.com",
		"widget.",
		"widget..example.com",
		"widget.a.b.",
		"Widget.widgets.example.com",
		"widget.Widgets.example.com",
		strings.Repeat("k", 64) + ".widgets.example.com",
		"widget." + keyspaceMax254Group,
	}

	keyspaceBackRefAllQKinds = append(append([]string{}, keyspaceBackRefValidQKinds...), keyspaceBackRefNearMissQKinds...)

	keyspaceBackRefGroupPool = []string{
		"core",
		"apps",
		"x.core",
		"core.core",
		"a.b",
		strings.Repeat("a", 64) + ".b",
		strings.Repeat("a", 100) + ".example.com",
		keyspaceMax253Group,
		keyspaceMax254Group,
	}

	keyspaceValidV4PrefixKeys = []string{
		"0.0.0.0_1",
		"128.0.0.0_1",
		"10.0.0.0_8",
		"10.20.0.0_16",
		"192.168.1.0_24",
		"192.168.1.128_25",
		"255.255.255.255_32",
	}

	keyspaceValidV6PrefixKeys = []string{
		"80000000000000000000000000000000_1",
		"fd000010000000000000000000000000_48",
		"20010db8000000000000000000000000_64",
		"00000000000000000000000000000000_81",
		"00000000000000000000fffe00000000_96",
		"00000000000000000001000000000000_96",
		"00000000000000000000000000000001_128",
		"ffffffffffffffffffffffffffffffff_128",
	}

	keyspaceHostilePorts = []int{0, 65536, 99999}

	keyspaceHostileLeadingZeroPortStrings = []string{"080", "0080", "01", "00"}
	keyspaceHostileOutOfRangePortStrings  = []string{"65536", "65537", "99999", "100000"}
	keyspaceHostileMalformedPortStrings   = []string{"", "-1", "+80", "80a"}

	keyspaceHostileV4ZeroPrefixKeys        = []string{"0.0.0.0_0"}
	keyspaceHostileV4LeadingZeroOctetKeys  = []string{"010.20.0.0_16", "10.020.0.0_16", "10.20.00.0_16", "10.20.0.00_24"}
	keyspaceHostileV4LeadingZeroLengthKeys = []string{"10.20.0.0_016", "10.0.0.0_08", "0.0.0.0_01"}
	keyspaceHostileV4NonZeroHostBitKeys    = []string{"10.20.0.1_16", "192.168.1.1_24", "10.0.0.1_8", "192.168.1.129_25"}
	keyspaceHostileV4OtherPrefixKeys       = []string{"10.20.0.0_33", "256.0.0.0_8", "10.20.0_16", "10.20.0.0-16", "10.20.0.0_16_1", "fd000010000000000000000000000000_48"}

	keyspaceHostileV6ZeroPrefixKeys        = []string{"00000000000000000000000000000000_0"}
	keyspaceHostileV6LeadingZeroLengthKeys = []string{"fd000010000000000000000000000000_048", "20010db8000000000000000000000000_064", "80000000000000000000000000000000_01"}
	keyspaceHostileV6NonZeroHostBitKeys    = []string{"fd000010000000000000000000000001_48", "fd000010000000010000000000000000_48", "20010db8000000000000000000000001_64", "fd000010000000000000000000000001_127"}
	keyspaceHostileV6IPv4MappedOverlapKeys = []string{"00000000000000000000ffff00000000_96", "00000000000000000000ffff0a000001_128", "00000000000000000000000000000000_80", "00000000000000000000800000000000_81", "00000000000000000000000000000000_1"}
	keyspaceHostileV6OtherPrefixKeys       = []string{"FD000010000000000000000000000000_48", "fd000010000000000000000000000000_129", "fd00001000000000000000000000000_48", "fd0000100000000000000000000000000_48", "fd000010000000000000000000000000-48", "10.20.0.0_16"}

	keyspaceHostileProtos      = []string{"", "TCP", "UDP", "Tcp", "sctp", "icmp", "tcp6", "udp4", "tcp ", "all"}
	keyspaceHostileIPFamilies  = []string{"", "V4", "V6", "ipv4", "ipv6", "4", "6", "v5"}
	keyspaceHostileLeaderSlots = []string{"", "Heartbeat", "TERM", "lease", "leader", "heartbeat1", "term-1"}
	keyspaceHostileIDs         = []string{"", "-a", "a-", "A", "a_b", "a.b", "a b", "é", "a\x00", strings.Repeat("a", 64)}
	keyspaceHostileTokenIDs    = []string{"", "abc12", "abc1234", "ab-12c", "Ab12cd", "ab12c_", "ab12.c", "ab12cé"}
	keyspaceHostileSubdomains  = []string{"", ".", "..", "a..b", ".a", "a.", "-a", "a-", "A", "a_b", "a b", "é", strings.Repeat("a", 254), keyspaceMax254Group}
	keyspaceHostileGroups      = []string{"", "apps", "a.b.", ".a.b", "a..b", "A.b", "a_b.c", keyspaceMax254Group}
	keyspaceHostileHashes      = []string{
		"",
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcde",
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0",
		"0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF",
		strings.Repeat("0", 31) + "g" + strings.Repeat("0", 32),
	}

	keyspaceMutationRunes = []rune{'a', '0', '-', '.', '/', 'A', '_', '%', ' ', '\x00', '\x7f', 'é', 'α'}

	keyspaceSegmentPool = append([]string{
		"", "t", "x", "sys", "o", "own", "ref", "bind", "schema", "tenants",
		"nodes", "node-health", "liveness", "evictions",
		"leaders", "heartbeat", "term", "gate-replicas", "ca", "bundle", "signers",
		"csr", "join-tokens", "node-identities", "policies", "policy-entities",
		"node-inventory", "host-ports", "tcp", "udp", "80", "080", "65536",
		"tenant-networks", "subnet-leases", "cidr-quarantine", "v4", "v6",
		"10.20.0.0_16", "fd000010000000000000000000000000_48",
		"a", "ab12cd", "pod", "acme", "v1", "a.b", keyspaceSampleHash,
	}, keyspaceHostileValues...)
)

func genKeyspaceLabelLen(rng *rand.Rand, length int) string {
	b := make([]byte, length)
	for i := range length {
		if i > 0 && i < length-1 && chance(rng, 15) {
			b[i] = '-'
			continue
		}
		b[i] = keyspaceAlnum[rng.IntN(len(keyspaceAlnum))]
	}
	return string(b)
}

func genKeyspaceLabel(rng *rand.Rand) string {
	r := rng.IntN(100)
	switch {
	case r < 15:
		return genKeyspaceLabelLen(rng, 1)
	case r < 30:
		return genKeyspaceLabelLen(rng, 63)
	case r < 80:
		return genKeyspaceLabelLen(rng, 2+rng.IntN(7))
	default:
		return genKeyspaceLabelLen(rng, 9+rng.IntN(54))
	}
}

func genKeyspaceTokenID(rng *rand.Rand) string {
	b := make([]byte, 6)
	for i := range 6 {
		b[i] = keyspaceAlnum[rng.IntN(len(keyspaceAlnum))]
	}
	return string(b)
}

func genKeyspaceMaxSubdomain(rng *rand.Rand, minElems int) string {
	if minElems == 1 && chance(rng, 35) {
		return genKeyspaceLabelLen(rng, 253)
	}
	if chance(rng, 50) {
		l1 := 64 + rng.IntN(137)
		l2 := 253 - 1 - l1
		return genKeyspaceLabelLen(rng, l1) + "." + genKeyspaceLabelLen(rng, l2)
	}
	rem := 253
	var elems []string
	for rem > 63 {
		maxLen := min(63, rem-2)
		minLen := min(20, maxLen)
		l := minLen + rng.IntN(maxLen-minLen+1)
		elems = append(elems, genKeyspaceLabelLen(rng, l))
		rem -= l + 1
	}
	elems = append(elems, genKeyspaceLabelLen(rng, rem))
	return strings.Join(elems, ".")
}

func genKeyspaceSubdomain(rng *rand.Rand, minElems int) string {
	if minElems == 1 && chance(rng, 25) {
		return genKeyspaceLabel(rng)
	}
	if minElems == 1 && chance(rng, 15) {
		return genKeyspaceLabelLen(rng, 64+rng.IntN(137))
	}
	if chance(rng, 18) {
		return genKeyspaceMaxSubdomain(rng, minElems)
	}
	if chance(rng, 25) {
		count := max(minElems, 2) + rng.IntN(2)
		longIdx := rng.IntN(count)
		elems := make([]string, count)
		for i := range count {
			if i == longIdx {
				elems[i] = genKeyspaceLabelLen(rng, 64+rng.IntN(137))
			} else if chance(rng, 20) {
				elems[i] = genKeyspaceLabelLen(rng, 1)
			} else {
				elems[i] = genKeyspaceLabelLen(rng, 2+rng.IntN(11))
			}
		}
		return strings.Join(elems, ".")
	}
	count := max(minElems, 2) + rng.IntN(4)
	elems := make([]string, count)
	for i := range count {
		if chance(rng, 20) {
			elems[i] = genKeyspaceLabelLen(rng, 1)
		} else {
			elems[i] = genKeyspaceLabelLen(rng, 2+rng.IntN(12))
		}
	}
	return strings.Join(elems, ".")
}

func genKeyspaceGroup(rng *rand.Rand) string {
	if chance(rng, 45) {
		return keyspace.CoreGroup
	}
	return genKeyspaceSubdomain(rng, 2)
}

func genKeyspaceHash(rng *rand.Rand) string {
	b := make([]byte, 64)
	for i := range 64 {
		b[i] = keyspaceHexLower[rng.IntN(len(keyspaceHexLower))]
	}
	return string(b)
}

func genValidKeyspaceCIDR(rng *rand.Rand) (string, string) {
	if chance(rng, 50) {
		if chance(rng, 40) {
			return "v4", pick(rng, keyspaceValidV4PrefixKeys)
		}
		bits := 1 + rng.IntN(32)
		addr := rng.Uint32()
		if bits < 32 {
			mask := ^((uint32(1) << uint(32-bits)) - 1)
			addr &= mask
		}
		pkey := fmt.Sprintf("%d.%d.%d.%d_%d",
			(addr>>24)&0xff, (addr>>16)&0xff, (addr>>8)&0xff, addr&0xff, bits)
		return "v4", pkey
	}
	if chance(rng, 45) {
		return "v6", pick(rng, keyspaceValidV6PrefixKeys)
	}
	for {
		bits := 1 + rng.IntN(128)
		hi := rng.Uint64()
		lo := rng.Uint64()
		switch {
		case bits < 64:
			mask := ^((uint64(1) << uint(64-bits)) - 1)
			hi &= mask
			lo = 0
		case bits == 64:
			lo = 0
		case bits < 128:
			mask := ^((uint64(1) << uint(128-bits)) - 1)
			lo &= mask
		}
		pkey := fmt.Sprintf("%016x%016x_%d", hi, lo, bits)
		if keyspace.ValidateCIDRPrefixKey("v6", pkey) == nil {
			return "v6", pkey
		}
	}
}

func genValidKeyspaceKey(rng *rand.Rand, fam string) keyspaceKey {
	switch fam {
	case "object", "ownership":
		return keyspaceKey{
			Family: fam,
			Tenant: genKeyspaceLabel(rng),
			Group:  genKeyspaceGroup(rng),
			Kind:   genKeyspaceLabel(rng),
			Name:   genKeyspaceSubdomain(rng, 1),
		}
	case "backref":
		return keyspaceKey{
			Family: fam,
			Tenant: genKeyspaceLabel(rng),
			Group:  genKeyspaceGroup(rng),
			Kind:   genKeyspaceLabel(rng),
			Name:   genKeyspaceSubdomain(rng, 1),
			SGroup: genKeyspaceGroup(rng),
			SKind:  genKeyspaceLabel(rng),
			SName:  genKeyspaceSubdomain(rng, 1),
		}
	case "binding":
		return keyspaceKey{
			Family: fam,
			Tenant: genKeyspaceLabel(rng),
			Hash:   genKeyspaceHash(rng),
		}
	case "schema":
		return keyspaceKey{
			Family:  fam,
			Hash:    genKeyspaceHash(rng),
			Version: genKeyspaceLabel(rng),
		}
	case "tenant", "tenant_network":
		return keyspaceKey{
			Family: fam,
			Tenant: genKeyspaceLabel(rng),
		}
	case "node", "node_health", "node_identity", "node_inventory":
		return keyspaceKey{
			Family: fam,
			Node:   genKeyspaceSubdomain(rng, 1),
		}
	case "eviction_budget", "ca_bundle":
		return keyspaceKey{
			Family: fam,
		}
	case "leader":
		return keyspaceKey{
			Family:     fam,
			Role:       genKeyspaceLabel(rng),
			LeaderSlot: pick(rng, []string{"heartbeat", "term"}),
		}
	case "gate_replica":
		return keyspaceKey{
			Family:   fam,
			Instance: genKeyspaceLabel(rng),
		}
	case "ca_signer", "csr":
		return keyspaceKey{
			Family: fam,
			ID:     genKeyspaceLabel(rng),
		}
	case "join_token":
		return keyspaceKey{
			Family:  fam,
			TokenID: genKeyspaceTokenID(rng),
		}
	case "policy", "policy_entity":
		return keyspaceKey{
			Family:     fam,
			PolicyName: genKeyspaceLabel(rng),
		}
	case "host_port":
		return keyspaceKey{
			Family: fam,
			Node:   genKeyspaceSubdomain(rng, 1),
			Proto:  pick(rng, []string{"tcp", "udp"}),
			Port:   1 + rng.IntN(65535),
		}
	case "subnet_lease":
		return keyspaceKey{
			Family: fam,
			Node:   genKeyspaceSubdomain(rng, 1),
			Tenant: genKeyspaceLabel(rng),
		}
	case "cidr_quarantine":
		ipFam, pkey := genValidKeyspaceCIDR(rng)
		return keyspaceKey{
			Family:    fam,
			IPFamily:  ipFam,
			PrefixKey: pkey,
		}
	default:
		panic("unknown family: " + fam)
	}
}

type keyspaceField int

const (
	ksFieldTenant keyspaceField = iota
	ksFieldGroup
	ksFieldKind
	ksFieldName
	ksFieldSGroup
	ksFieldSKind
	ksFieldSName
	ksFieldHash
	ksFieldVersion
	ksFieldNode
	ksFieldRole
	ksFieldLeaderSlot
	ksFieldInstance
	ksFieldID
	ksFieldTokenID
	ksFieldPolicyName
	ksFieldProto
	ksFieldPort
	ksFieldIPFamily
	ksFieldPrefixKey
)

var allKeyspaceFields = []keyspaceField{
	ksFieldTenant, ksFieldGroup, ksFieldKind, ksFieldName,
	ksFieldSGroup, ksFieldSKind, ksFieldSName, ksFieldHash,
	ksFieldVersion, ksFieldNode, ksFieldRole, ksFieldLeaderSlot,
	ksFieldInstance, ksFieldID, ksFieldTokenID, ksFieldPolicyName,
	ksFieldProto, ksFieldPort, ksFieldIPFamily, ksFieldPrefixKey,
}

func setKeyspaceField(k *keyspaceKey, f keyspaceField, v string) {
	switch f {
	case ksFieldTenant:
		k.Tenant = v
	case ksFieldGroup:
		k.Group = v
	case ksFieldKind:
		k.Kind = v
	case ksFieldName:
		k.Name = v
	case ksFieldSGroup:
		k.SGroup = v
	case ksFieldSKind:
		k.SKind = v
	case ksFieldSName:
		k.SName = v
	case ksFieldHash:
		k.Hash = v
	case ksFieldVersion:
		k.Version = v
	case ksFieldNode:
		k.Node = v
	case ksFieldRole:
		k.Role = v
	case ksFieldLeaderSlot:
		k.LeaderSlot = v
	case ksFieldInstance:
		k.Instance = v
	case ksFieldID:
		k.ID = v
	case ksFieldTokenID:
		k.TokenID = v
	case ksFieldPolicyName:
		k.PolicyName = v
	case ksFieldProto:
		k.Proto = v
	case ksFieldPort:
		if v == "" {
			k.Port = 0
		} else if v == "overflow" {
			k.Port = 65536
		} else {
			k.Port = 80
		}
	case ksFieldIPFamily:
		k.IPFamily = v
	case ksFieldPrefixKey:
		k.PrefixKey = v
	}
}

func keyspaceUsedFields(fam string) []keyspaceField {
	switch fam {
	case "object", "ownership":
		return []keyspaceField{ksFieldTenant, ksFieldGroup, ksFieldKind, ksFieldName}
	case "backref":
		return []keyspaceField{ksFieldTenant, ksFieldGroup, ksFieldKind, ksFieldName, ksFieldSGroup, ksFieldSKind, ksFieldSName}
	case "binding":
		return []keyspaceField{ksFieldTenant, ksFieldHash}
	case "schema":
		return []keyspaceField{ksFieldHash, ksFieldVersion}
	case "tenant", "tenant_network":
		return []keyspaceField{ksFieldTenant}
	case "node", "node_health", "node_identity", "node_inventory":
		return []keyspaceField{ksFieldNode}
	case "eviction_budget", "ca_bundle":
		return nil
	case "leader":
		return []keyspaceField{ksFieldRole, ksFieldLeaderSlot}
	case "gate_replica":
		return []keyspaceField{ksFieldInstance}
	case "ca_signer", "csr":
		return []keyspaceField{ksFieldID}
	case "join_token":
		return []keyspaceField{ksFieldTokenID}
	case "policy", "policy_entity":
		return []keyspaceField{ksFieldPolicyName}
	case "host_port":
		return []keyspaceField{ksFieldNode, ksFieldProto, ksFieldPort}
	case "subnet_lease":
		return []keyspaceField{ksFieldNode, ksFieldTenant}
	case "cidr_quarantine":
		return []keyspaceField{ksFieldIPFamily, ksFieldPrefixKey}
	default:
		panic("unknown family: " + fam)
	}
}

func keyspaceFieldPartition(fam string) (used, unused []keyspaceField) {
	used = keyspaceUsedFields(fam)
	for _, f := range allKeyspaceFields {
		if !slices.Contains(used, f) {
			unused = append(unused, f)
		}
	}
	return used, unused
}

func genHostilePortString(rng *rand.Rand) string {
	switch rng.IntN(4) {
	case 0:
		return "0"
	case 1:
		return pick(rng, keyspaceHostileLeadingZeroPortStrings)
	case 2:
		return pick(rng, keyspaceHostileOutOfRangePortStrings)
	default:
		return pick(rng, keyspaceHostileMalformedPortStrings)
	}
}

func genHostileV4PrefixKey(rng *rand.Rand) string {
	switch rng.IntN(5) {
	case 0:
		return pick(rng, keyspaceHostileV4ZeroPrefixKeys)
	case 1:
		return pick(rng, keyspaceHostileV4LeadingZeroOctetKeys)
	case 2:
		return pick(rng, keyspaceHostileV4LeadingZeroLengthKeys)
	case 3:
		return pick(rng, keyspaceHostileV4NonZeroHostBitKeys)
	default:
		return pick(rng, keyspaceHostileV4OtherPrefixKeys)
	}
}

func genHostileV6PrefixKey(rng *rand.Rand) string {
	switch rng.IntN(5) {
	case 0:
		return pick(rng, keyspaceHostileV6ZeroPrefixKeys)
	case 1:
		return pick(rng, keyspaceHostileV6LeadingZeroLengthKeys)
	case 2:
		return pick(rng, keyspaceHostileV6NonZeroHostBitKeys)
	case 3:
		return pick(rng, keyspaceHostileV6IPv4MappedOverlapKeys)
	default:
		return pick(rng, keyspaceHostileV6OtherPrefixKeys)
	}
}

func genHostileKeyspaceFieldValue(rng *rand.Rand, k keyspaceKey, f keyspaceField) string {
	switch f {
	case ksFieldProto:
		return pick(rng, keyspaceHostileProtos)
	case ksFieldPrefixKey:
		if k.IPFamily == "v4" {
			return genHostileV4PrefixKey(rng)
		}
		return genHostileV6PrefixKey(rng)
	case ksFieldIPFamily:
		return pick(rng, keyspaceHostileIPFamilies)
	case ksFieldLeaderSlot:
		return pick(rng, keyspaceHostileLeaderSlots)
	case ksFieldTokenID:
		return pick(rng, keyspaceHostileTokenIDs)
	case ksFieldHash:
		return pick(rng, keyspaceHostileHashes)
	case ksFieldID, ksFieldRole, ksFieldInstance, ksFieldPolicyName, ksFieldTenant, ksFieldVersion, ksFieldKind, ksFieldSKind:
		if chance(rng, 80) {
			return pick(rng, keyspaceHostileIDs)
		}
		return pick(rng, keyspaceHostileValues)
	case ksFieldNode, ksFieldName, ksFieldSName:
		if chance(rng, 80) {
			return pick(rng, keyspaceHostileSubdomains)
		}
		return pick(rng, keyspaceHostileValues)
	case ksFieldGroup, ksFieldSGroup:
		if chance(rng, 80) {
			return pick(rng, keyspaceHostileGroups)
		}
		return pick(rng, keyspaceHostileValues)
	default:
		return pick(rng, keyspaceHostileValues)
	}
}

func genNearValidKeyspaceKey(rng *rand.Rand, fam string) keyspaceKey {
	k := genValidKeyspaceKey(rng, fam)
	used, unused := keyspaceFieldPartition(fam)
	if len(used) > 0 && chance(rng, 70) {
		f := pick(rng, used)
		if fam == "cidr_quarantine" && chance(rng, 80) {
			f = ksFieldPrefixKey
		} else if fam == "host_port" && chance(rng, 60) {
			f = ksFieldPort
		}
		if f == ksFieldPort {
			k.Port = pick(rng, keyspaceHostilePorts)
		} else {
			setKeyspaceField(&k, f, genHostileKeyspaceFieldValue(rng, k, f))
		}
		return k
	}
	f := pick(rng, unused)
	if f == ksFieldPort {
		k.Port = pick(rng, []int{1, 80, 65535, 65536})
		return k
	}
	var v string
	if chance(rng, 60) {
		switch f {
		case ksFieldHash:
			v = genKeyspaceHash(rng)
		case ksFieldGroup, ksFieldSGroup:
			v = "core"
		default:
			v = "x"
		}
	} else {
		for {
			v = pick(rng, keyspaceHostileValues)
			if v != "" {
				break
			}
		}
	}
	setKeyspaceField(&k, f, v)
	return k
}

func encodeValidKeyspaceKey(k keyspaceKey, rel bool) string {
	typed, err := toKeyspaceKey(k)
	if err != nil {
		panic(err)
	}
	var out string
	if rel {
		out, err = typed.Rel()
	} else {
		out, err = typed.Encode()
	}
	if err != nil {
		panic(err)
	}
	return out
}

func mutateKeyspaceSegmentInPlace(rng *rand.Rand, s string, rel bool) (string, bool) {
	segs := strings.Split(s, "/")
	if rel {
		switch {
		case (segs[0] == "o" || segs[0] == "own") && len(segs) == 4:
			switch rng.IntN(3) {
			case 0:
				segs[1] = pick(rng, keyspaceHostileGroups)
			case 1:
				segs[2] = pick(rng, keyspaceHostileIDs)
			default:
				segs[3] = pick(rng, keyspaceHostileSubdomains)
			}
		case segs[0] == "ref" && len(segs) == 5:
			switch rng.IntN(4) {
			case 0:
				segs[1] = pick(rng, keyspaceBackRefNearMissQKinds)
			case 1:
				segs[2] = pick(rng, keyspaceHostileSubdomains)
			case 2:
				segs[3] = pick(rng, keyspaceBackRefNearMissQKinds)
			default:
				segs[4] = pick(rng, keyspaceHostileSubdomains)
			}
		case segs[0] == "bind" && len(segs) == 2:
			segs[1] = pick(rng, keyspaceHostileHashes)
		default:
			return "", false
		}
		return strings.Join(segs, "/"), true
	}
	if len(segs) < 4 || segs[0] != "" {
		return "", false
	}
	switch segs[1] {
	case "t":
		if len(segs) < 5 {
			return "", false
		}
		if chance(rng, 25) {
			segs[2] = pick(rng, keyspaceHostileIDs)
			return strings.Join(segs, "/"), true
		}
		mutRel, ok := mutateKeyspaceSegmentInPlace(rng, strings.Join(segs[3:], "/"), true)
		if !ok {
			return "", false
		}
		return "/t/" + segs[2] + "/" + mutRel, true
	case "x":
		if len(segs) != 5 || segs[3] != "schema" {
			return "", false
		}
		if chance(rng, 50) {
			segs[2] = pick(rng, keyspaceHostileHashes)
		} else {
			segs[4] = pick(rng, keyspaceHostileIDs)
		}
		return strings.Join(segs, "/"), true
	case "sys":
		switch segs[2] {
		case "tenants", "gate-replicas", "csr", "policies", "policy-entities", "tenant-networks":
			if len(segs) != 4 {
				return "", false
			}
			segs[3] = pick(rng, keyspaceHostileIDs)
		case "nodes", "node-health", "node-identities", "node-inventory":
			if len(segs) != 4 {
				return "", false
			}
			segs[3] = pick(rng, keyspaceHostileSubdomains)
		case "join-tokens":
			if len(segs) != 4 {
				return "", false
			}
			segs[3] = pick(rng, keyspaceHostileTokenIDs)
		case "leaders":
			if len(segs) != 5 {
				return "", false
			}
			if chance(rng, 50) {
				segs[3] = pick(rng, keyspaceHostileIDs)
			} else {
				segs[4] = pick(rng, keyspaceHostileLeaderSlots)
			}
		case "ca":
			if len(segs) != 5 || segs[3] != "signers" {
				return "", false
			}
			segs[4] = pick(rng, keyspaceHostileIDs)
		case "subnet-leases":
			if len(segs) != 5 {
				return "", false
			}
			if chance(rng, 50) {
				segs[3] = pick(rng, keyspaceHostileSubdomains)
			} else {
				segs[4] = pick(rng, keyspaceHostileIDs)
			}
		case "host-ports":
			if len(segs) != 6 {
				return "", false
			}
			r := rng.IntN(100)
			switch {
			case r < 75:
				segs[5] = genHostilePortString(rng)
			case r < 90:
				segs[4] = pick(rng, keyspaceHostileProtos)
			default:
				segs[3] = pick(rng, keyspaceHostileSubdomains)
			}
		case "cidr-quarantine":
			if len(segs) != 5 {
				return "", false
			}
			if chance(rng, 85) {
				if segs[3] == "v4" {
					segs[4] = genHostileV4PrefixKey(rng)
				} else {
					segs[4] = genHostileV6PrefixKey(rng)
				}
			} else {
				segs[3] = pick(rng, keyspaceHostileIPFamilies)
			}
		default:
			return "", false
		}
		return strings.Join(segs, "/"), true
	default:
		return "", false
	}
}

func mutateKeyspaceString(rng *rand.Rand, s string, rel bool) string {
	if chance(rng, 60) {
		if mutated, ok := mutateKeyspaceSegmentInPlace(rng, s, rel); ok {
			return mutated
		}
	}
	switch rng.IntN(7) {
	case 0:
		runes := []rune(s)
		pos := rng.IntN(len(runes) + 1)
		ins := pick(rng, keyspaceMutationRunes)
		out := make([]rune, 0, len(runes)+1)
		out = append(out, runes[:pos]...)
		out = append(out, ins)
		out = append(out, runes[pos:]...)
		return string(out)
	case 1:
		runes := []rune(s)
		pos := rng.IntN(len(runes))
		return string(append(runes[:pos], runes[pos+1:]...))
	case 2:
		runes := []rune(s)
		pos := rng.IntN(len(runes))
		runes[pos] = pick(rng, keyspaceMutationRunes)
		return string(runes)
	case 3:
		return s + "/"
	case 4:
		if rel && chance(rng, 45) {
			return "/" + s
		}
		if !rel && strings.HasPrefix(s, "/") && chance(rng, 30) {
			return s[1:]
		}
		var slashes []int
		for i := range len(s) {
			if s[i] == '/' {
				slashes = append(slashes, i)
			}
		}
		if len(slashes) == 0 {
			return "/" + s
		}
		idx := pick(rng, slashes)
		return s[:idx] + "/" + s[idx:]
	case 5:
		segs := strings.Split(s, "/")
		relAreas := []string{"o", "own", "ref", "bind", "schema", "tenants", "other", "", "O"}
		if rel {
			segs[0] = pick(rng, relAreas)
			return strings.Join(segs, "/")
		}
		switch segs[1] {
		case "t":
			if len(segs) > 3 {
				segs[3] = pick(rng, relAreas)
			}
		case "x":
			if len(segs) > 3 {
				segs[3] = pick(rng, []string{"schemas", "o", "bind", "other", ""})
			}
		case "sys":
			if chance(rng, 30) {
				segs[1] = pick(rng, []string{"t", "x", "system", ""})
			} else if len(segs) > 3 && segs[2] == "liveness" && chance(rng, 50) {
				segs[3] = pick(rng, []string{"eviction", "evictions", "other", ""})
			} else if len(segs) > 3 && segs[2] == "ca" && chance(rng, 50) {
				segs[3] = pick(rng, []string{"bundle", "signers", "keys", "other", ""})
			} else if len(segs) > 2 {
				segs[2] = pick(rng, []string{
					"tenant", "tenants", "nodes", "node", "node-health", "node_health",
					"liveness", "leaders", "gate-replicas", "ca", "csr", "join-tokens",
					"node-identities", "policies", "policy-entities", "node-inventory",
					"host-ports", "tenant-networks", "subnet-leases", "cidr-quarantine",
					"o", "schema", "other", "",
				})
			}
		}
		return strings.Join(segs, "/")
	default:
		segs := strings.Split(s, "/")
		if chance(rng, 50) && len(segs) > 1 {
			drop := rng.IntN(len(segs))
			return strings.Join(slices.Delete(segs, drop, drop+1), "/")
		}
		pos := rng.IntN(len(segs) + 1)
		ins := pick(rng, keyspaceSegmentPool)
		return strings.Join(slices.Insert(segs, pos, ins), "/")
	}
}

func assembleKeyspaceString(rng *rand.Rand, rel bool) string {
	count := 1 + rng.IntN(6)
	segs := make([]string, count)
	for i := range count {
		segs[i] = pick(rng, keyspaceSegmentPool)
	}
	s := strings.Join(segs, "/")
	if !rel && chance(rng, 70) {
		s = "/" + s
	} else if rel && chance(rng, 20) {
		s = "/" + s
	}
	if chance(rng, 15) {
		s += "/"
	}
	return s
}

func genBackRefEncodeKey(rng *rand.Rand) keyspaceKey {
	pickGroup := func() string {
		if chance(rng, 25) {
			return genKeyspaceSubdomain(rng, 2)
		}
		return pick(rng, keyspaceBackRefGroupPool)
	}
	pickKind := func() string {
		if chance(rng, 80) {
			return genKeyspaceLabel(rng)
		}
		return pick(rng, keyspaceHostileValues)
	}
	pickName := func() string {
		if chance(rng, 85) {
			return genKeyspaceSubdomain(rng, 1)
		}
		return pick(rng, keyspaceHostileValues)
	}
	tenant := genKeyspaceLabel(rng)
	if chance(rng, 10) {
		tenant = pick(rng, keyspaceHostileValues)
	}
	return keyspaceKey{
		Family: "backref",
		Tenant: tenant,
		Group:  pickGroup(),
		Kind:   pickKind(),
		Name:   pickName(),
		SGroup: pickGroup(),
		SKind:  pickKind(),
		SName:  pickName(),
	}
}

func genBackRefName(rng *rand.Rand) string {
	if chance(rng, 80) {
		return genKeyspaceSubdomain(rng, 1)
	}
	return pick(rng, keyspaceHostileValues)
}

func genBackRefQKindPair(rng *rand.Rand) (string, string) {
	r := rng.IntN(100)
	switch {
	case r < 25:
		return pick(rng, keyspaceBackRefValidQKinds), pick(rng, keyspaceBackRefValidQKinds)
	case r < 75:
		valid := pick(rng, keyspaceBackRefValidQKinds)
		near := pick(rng, keyspaceBackRefNearMissQKinds)
		if chance(rng, 50) {
			return near, valid
		}
		return valid, near
	default:
		return pick(rng, keyspaceBackRefAllQKinds), pick(rng, keyspaceBackRefAllQKinds)
	}
}

func genBackRefParseCase(rng *rand.Rand, rel bool) (tenant, text string) {
	if rel && chance(rng, 15) {
		tenant = pick(rng, keyspaceHostileValues)
	} else {
		tenant = genKeyspaceLabel(rng)
	}
	tQKind, sQKind := genBackRefQKindPair(rng)
	tName := genBackRefName(rng)
	sName := genBackRefName(rng)
	relText := "ref/" + tQKind + "/" + tName + "/" + sQKind + "/" + sName
	if rel {
		return tenant, relText
	}
	if chance(rng, 5) {
		tenant = pick(rng, keyspaceHostileValues)
	}
	return "", "/t/" + tenant + "/" + relText
}

func generateKeyspaceCases(seed uint64, n int) []keyspaceCase {
	rng := rand.New(rand.NewPCG(seed, 0x736b657973706163))
	cases := make([]keyspaceCase, n)
	for i := range n {
		op := pick(rng, keyspaceOps)
		tc := keyspaceCase{ID: i, Op: op}
		switch op {
		case "encode":
			r := rng.IntN(100)
			switch {
			case r < 10:
				tc.Key = genBackRefEncodeKey(rng)
			case r < 48:
				tc.Key = genValidKeyspaceKey(rng, pick(rng, keyspaceFamilyNames))
			case r < 76:
				tc.Key = genNearValidKeyspaceKey(rng, pick(rng, keyspaceFamilyNames))
			default:
				if chance(rng, 75) {
					tc.Key = genNearValidKeyspaceKey(rng, "cidr_quarantine")
				} else {
					tc.Key = genNearValidKeyspaceKey(rng, "host_port")
				}
			}
		case "rel":
			r := rng.IntN(100)
			switch {
			case r < 14:
				tc.Key = genBackRefEncodeKey(rng)
			case r < 54:
				tc.Key = genValidKeyspaceKey(rng, pick(rng, keyspaceRelFamilies))
			case r < 74:
				tc.Key = genValidKeyspaceKey(rng, pick(rng, keyspaceClusterFamilies))
			default:
				tc.Key = genNearValidKeyspaceKey(rng, pick(rng, keyspaceRelFamilies))
			}
		case "parse":
			r := rng.IntN(100)
			switch {
			case r < 10:
				_, tc.Text = genBackRefParseCase(rng, false)
			case r < 46:
				k := genValidKeyspaceKey(rng, pick(rng, keyspaceFamilyNames))
				tc.Text = encodeValidKeyspaceKey(k, false)
			case r < 66:
				k := genValidKeyspaceKey(rng, pick(rng, keyspaceFamilyNames))
				tc.Text = mutateKeyspaceString(rng, encodeValidKeyspaceKey(k, false), false)
			case r < 90:
				fam := "cidr_quarantine"
				if chance(rng, 30) {
					fam = "host_port"
				}
				k := genValidKeyspaceKey(rng, fam)
				tc.Text = mutateKeyspaceString(rng, encodeValidKeyspaceKey(k, false), false)
			default:
				tc.Text = assembleKeyspaceString(rng, false)
			}
		case "parserel":
			r := rng.IntN(100)
			switch {
			case r < 16:
				tc.Tenant, tc.Text = genBackRefParseCase(rng, true)
			case r < 46:
				k := genValidKeyspaceKey(rng, pick(rng, keyspaceRelFamilies))
				tc.Tenant = k.Tenant
				tc.Text = encodeValidKeyspaceKey(k, true)
			case r < 80:
				k := genValidKeyspaceKey(rng, pick(rng, keyspaceRelFamilies))
				relText := encodeValidKeyspaceKey(k, true)
				if chance(rng, 20) {
					tc.Tenant = pick(rng, keyspaceHostileValues)
					tc.Text = relText
				} else {
					tc.Tenant = k.Tenant
					tc.Text = mutateKeyspaceString(rng, relText, true)
				}
			default:
				if chance(rng, 40) {
					tc.Tenant = pick(rng, keyspaceHostileValues)
				} else {
					tc.Tenant = genKeyspaceLabel(rng)
				}
				tc.Text = assembleKeyspaceString(rng, true)
			}
		}
		cases[i] = tc
	}
	return cases
}

func assertValidUTF8(t *testing.T, id int, field, val string) {
	t.Helper()
	if !utf8.ValidString(val) {
		t.Fatalf("case id=%d field %s is not valid UTF-8: %q", id, field, val)
	}
}

func encodeKeyspaceCases(t *testing.T, cases []keyspaceCase) [][]byte {
	t.Helper()
	encoded := make([][]byte, len(cases))
	for i, tc := range cases {
		switch tc.Op {
		case "encode", "rel":
			if _, err := keyspaceFamilyFromName(tc.Key.Family); err != nil {
				t.Fatalf("case id=%d invalid family %q", tc.ID, tc.Key.Family)
			}
			assertValidUTF8(t, tc.ID, "key.family", tc.Key.Family)
			assertValidUTF8(t, tc.ID, "key.tenant", tc.Key.Tenant)
			assertValidUTF8(t, tc.ID, "key.group", tc.Key.Group)
			assertValidUTF8(t, tc.ID, "key.kind", tc.Key.Kind)
			assertValidUTF8(t, tc.ID, "key.name", tc.Key.Name)
			assertValidUTF8(t, tc.ID, "key.sgroup", tc.Key.SGroup)
			assertValidUTF8(t, tc.ID, "key.skind", tc.Key.SKind)
			assertValidUTF8(t, tc.ID, "key.sname", tc.Key.SName)
			assertValidUTF8(t, tc.ID, "key.hash", tc.Key.Hash)
			assertValidUTF8(t, tc.ID, "key.version", tc.Key.Version)
			assertValidUTF8(t, tc.ID, "key.node", tc.Key.Node)
			assertValidUTF8(t, tc.ID, "key.role", tc.Key.Role)
			assertValidUTF8(t, tc.ID, "key.leader_slot", tc.Key.LeaderSlot)
			assertValidUTF8(t, tc.ID, "key.instance", tc.Key.Instance)
			assertValidUTF8(t, tc.ID, "key.id", tc.Key.ID)
			assertValidUTF8(t, tc.ID, "key.token_id", tc.Key.TokenID)
			assertValidUTF8(t, tc.ID, "key.policy_name", tc.Key.PolicyName)
			assertValidUTF8(t, tc.ID, "key.proto", tc.Key.Proto)
			assertValidUTF8(t, tc.ID, "key.ip_family", tc.Key.IPFamily)
			assertValidUTF8(t, tc.ID, "key.prefix_key", tc.Key.PrefixKey)
		case "parse":
			assertValidUTF8(t, tc.ID, "text", tc.Text)
		case "parserel":
			assertValidUTF8(t, tc.ID, "tenant", tc.Tenant)
			assertValidUTF8(t, tc.ID, "text", tc.Text)
		}
		b, err := json.Marshal(tc)
		if err != nil {
			t.Fatal(err)
		}
		encoded[i] = b
	}
	return encoded
}

func keyspaceFamilyFromName(name string) (keyspace.Family, error) {
	switch name {
	case "object":
		return keyspace.FamilyObject, nil
	case "ownership":
		return keyspace.FamilyOwnership, nil
	case "backref":
		return keyspace.FamilyBackRef, nil
	case "binding":
		return keyspace.FamilyBinding, nil
	case "schema":
		return keyspace.FamilySchema, nil
	case "tenant":
		return keyspace.FamilyTenant, nil
	case "node":
		return keyspace.FamilyNode, nil
	case "eviction_budget":
		return keyspace.FamilyEvictionBudget, nil
	case "node_health":
		return keyspace.FamilyNodeHealth, nil
	case "leader":
		return keyspace.FamilyLeader, nil
	case "gate_replica":
		return keyspace.FamilyGateReplica, nil
	case "ca_bundle":
		return keyspace.FamilyCABundle, nil
	case "ca_signer":
		return keyspace.FamilyCASigner, nil
	case "csr":
		return keyspace.FamilyCSR, nil
	case "join_token":
		return keyspace.FamilyJoinToken, nil
	case "node_identity":
		return keyspace.FamilyNodeIdentity, nil
	case "policy":
		return keyspace.FamilyPolicy, nil
	case "policy_entity":
		return keyspace.FamilyPolicyEntity, nil
	case "node_inventory":
		return keyspace.FamilyNodeInventory, nil
	case "host_port":
		return keyspace.FamilyHostPort, nil
	case "tenant_network":
		return keyspace.FamilyTenantNetwork, nil
	case "subnet_lease":
		return keyspace.FamilySubnetLease, nil
	case "cidr_quarantine":
		return keyspace.FamilyCIDRQuarantine, nil
	default:
		return 0, fmt.Errorf("unknown family %q", name)
	}
}

func keyspaceFamilyName(f keyspace.Family) string {
	switch f {
	case keyspace.FamilyObject:
		return "object"
	case keyspace.FamilyOwnership:
		return "ownership"
	case keyspace.FamilyBackRef:
		return "backref"
	case keyspace.FamilyBinding:
		return "binding"
	case keyspace.FamilySchema:
		return "schema"
	case keyspace.FamilyTenant:
		return "tenant"
	case keyspace.FamilyNode:
		return "node"
	case keyspace.FamilyEvictionBudget:
		return "eviction_budget"
	case keyspace.FamilyNodeHealth:
		return "node_health"
	case keyspace.FamilyLeader:
		return "leader"
	case keyspace.FamilyGateReplica:
		return "gate_replica"
	case keyspace.FamilyCABundle:
		return "ca_bundle"
	case keyspace.FamilyCASigner:
		return "ca_signer"
	case keyspace.FamilyCSR:
		return "csr"
	case keyspace.FamilyJoinToken:
		return "join_token"
	case keyspace.FamilyNodeIdentity:
		return "node_identity"
	case keyspace.FamilyPolicy:
		return "policy"
	case keyspace.FamilyPolicyEntity:
		return "policy_entity"
	case keyspace.FamilyNodeInventory:
		return "node_inventory"
	case keyspace.FamilyHostPort:
		return "host_port"
	case keyspace.FamilyTenantNetwork:
		return "tenant_network"
	case keyspace.FamilySubnetLease:
		return "subnet_lease"
	case keyspace.FamilyCIDRQuarantine:
		return "cidr_quarantine"
	default:
		return ""
	}
}

func toKeyspaceKey(k keyspaceKey) (keyspace.Key, error) {
	fam, err := keyspaceFamilyFromName(k.Family)
	if err != nil {
		return keyspace.Key{}, err
	}
	return keyspace.Key{
		Family: fam,
		Tenant: k.Tenant,
		Object: keyspace.Object{
			Group: k.Group,
			Kind:  k.Kind,
			Name:  k.Name,
		},
		Source: keyspace.Object{
			Group: k.SGroup,
			Kind:  k.SKind,
			Name:  k.SName,
		},
		IdentityHash: k.Hash,
		Version:      k.Version,
		Node:         k.Node,
		Role:         k.Role,
		LeaderSlot:   k.LeaderSlot,
		Instance:     k.Instance,
		ID:           k.ID,
		TokenID:      k.TokenID,
		Name:         k.PolicyName,
		Proto:        k.Proto,
		Port:         k.Port,
		IPFamily:     k.IPFamily,
		PrefixKey:    k.PrefixKey,
	}, nil
}

func fromKeyspaceKey(k keyspace.Key) keyspaceKey {
	return keyspaceKey{
		Family:     keyspaceFamilyName(k.Family),
		Tenant:     k.Tenant,
		Group:      k.Object.Group,
		Kind:       k.Object.Kind,
		Name:       k.Object.Name,
		SGroup:     k.Source.Group,
		SKind:      k.Source.Kind,
		SName:      k.Source.Name,
		Hash:       k.IdentityHash,
		Version:    k.Version,
		Node:       k.Node,
		Role:       k.Role,
		LeaderSlot: k.LeaderSlot,
		Instance:   k.Instance,
		ID:         k.ID,
		TokenID:    k.TokenID,
		PolicyName: k.Name,
		Proto:      k.Proto,
		Port:       k.Port,
		IPFamily:   k.IPFamily,
		PrefixKey:  k.PrefixKey,
	}
}

type keyspaceHooks struct {
	labelMaxLenOffByOne        bool
	subdomainMaxLenOffByOne    bool
	encodeIgnoresUnusedFields  bool
	relAllowsClusterFamily     bool
	parseRelSkipsTenantCheck   bool
	parseRelAllowsLeadingSlash bool
	parseAcceptsMissingSlash   bool
	parseCleansPath            bool
	groupAllowsSingleLabel     bool
	backRefEncodesCoreExplicit bool
	backRefParseSplitsLastDot  bool
	hashAllowsUppercaseHex     bool
	tokenIDAllowsLabel         bool
	portBoundsOffByOne         bool
	portParseAllowsLeadingZero bool
	enumCaseInsensitive        bool
	cidrAllowsZeroPrefixLen    bool
	cidrAllowsLeadingZeros     bool
	cidrAllowsNonZeroHostBits  bool
	cidrV6AllowsV4Mapped       bool
}

func keyspaceHasMaxLabel(k keyspaceKey) bool {
	return len(k.Tenant) == 63 || len(k.Kind) == 63 || len(k.SKind) == 63 ||
		len(k.Version) == 63 || len(k.Role) == 63 || len(k.Instance) == 63 ||
		len(k.ID) == 63 || len(k.PolicyName) == 63
}

func keyspaceHasMaxSubdomain(k keyspaceKey) bool {
	return len(k.Group) == 253 || len(k.Name) == 253 || len(k.SGroup) == 253 ||
		len(k.SName) == 253 || len(k.Node) == 253
}

func zeroUnusedKeyspaceFields(k keyspaceKey) keyspaceKey {
	_, unused := keyspaceFieldPartition(k.Family)
	for _, f := range unused {
		setKeyspaceField(&k, f, "")
	}
	return k
}

func matchCIDRBrokenHook(ipFam, pkey string, hooks keyspaceHooks) bool {
	switch classifyCIDRNearMiss(ipFam, pkey) {
	case "cidr-prefix-zero":
		return hooks.cidrAllowsZeroPrefixLen
	case "cidr-leading-zero-octet", "cidr-leading-zero-length":
		return hooks.cidrAllowsLeadingZeros
	case "cidr-nonzero-host-bits":
		return hooks.cidrAllowsNonZeroHostBits
	case "cidr-v6-ipv4-mapped-overlap":
		return hooks.cidrV6AllowsV4Mapped
	default:
		return false
	}
}

func splitSingleLabelQKind(qkind string) (kind, singleGroup string, ok bool) {
	k, g, cutOK := strings.Cut(qkind, ".")
	if !cutOK || strings.Contains(g, ".") {
		return "", "", false
	}
	if keyspace.ValidateKind(k) != nil || keyspace.ValidateKind(g) != nil {
		return "", "", false
	}
	return k, g, true
}

func runKeyspaceCase(tc keyspaceCase, hooks keyspaceHooks) (keyspaceResult, error) {
	res := keyspaceResult{ID: tc.ID}
	switch tc.Op {
	case "encode":
		keyIn := tc.Key
		if hooks.encodeIgnoresUnusedFields {
			keyIn = zeroUnusedKeyspaceFields(keyIn)
		}
		k, err := toKeyspaceKey(keyIn)
		if err != nil {
			return keyspaceResult{}, err
		}
		text, err := k.Encode()
		if err == nil {
			res.OK = true
			res.Text = text
		} else {
			if hooks.groupAllowsSingleLabel && (keyIn.Family == "object" || keyIn.Family == "ownership" || keyIn.Family == "backref") {
				alt := keyIn
				changed := false
				if alt.Group != keyspace.CoreGroup && keyspace.ValidateKind(alt.Group) == nil {
					alt.Group = "a.b"
					changed = true
				}
				if keyIn.Family == "backref" && alt.SGroup != keyspace.CoreGroup && keyspace.ValidateKind(alt.SGroup) == nil {
					alt.SGroup = "c.d"
					changed = true
				}
				if changed {
					if altK, convErr := toKeyspaceKey(alt); convErr == nil {
						if _, encErr := altK.Encode(); encErr == nil {
							res.OK = true
							switch keyIn.Family {
							case "object":
								res.Text = "/t/" + keyIn.Tenant + "/o/" + keyIn.Group + "/" + keyIn.Kind + "/" + keyIn.Name
							case "ownership":
								res.Text = "/t/" + keyIn.Tenant + "/own/" + keyIn.Group + "/" + keyIn.Kind + "/" + keyIn.Name
							case "backref":
								tQK := keyIn.Kind
								if keyIn.Group != keyspace.CoreGroup {
									tQK = keyIn.Kind + "." + keyIn.Group
								}
								sQK := keyIn.SKind
								if keyIn.SGroup != keyspace.CoreGroup {
									sQK = keyIn.SKind + "." + keyIn.SGroup
								}
								res.Text = "/t/" + keyIn.Tenant + "/ref/" + tQK + "/" + keyIn.Name + "/" + sQK + "/" + keyIn.SName
							}
						}
					}
				}
			}
			if !res.OK && hooks.hashAllowsUppercaseHex && (keyIn.Family == "binding" || keyIn.Family == "schema") {
				low := strings.ToLower(keyIn.Hash)
				if low != keyIn.Hash {
					alt := keyIn
					alt.Hash = low
					if altK, convErr := toKeyspaceKey(alt); convErr == nil {
						if altText, encErr := altK.Encode(); encErr == nil {
							res.OK = true
							res.Text = strings.Replace(altText, low, keyIn.Hash, 1)
						}
					}
				}
			}
			if !res.OK && hooks.tokenIDAllowsLabel && keyIn.Family == "join_token" &&
				keyIn == (keyspaceKey{Family: "join_token", TokenID: keyIn.TokenID}) &&
				keyspace.ValidateTenant(keyIn.TokenID) == nil {
				res.OK = true
				res.Text = keyspace.JoinTokensPrefix + keyIn.TokenID
			}
			if !res.OK && hooks.portBoundsOffByOne && keyIn.Family == "host_port" && (keyIn.Port == 0 || keyIn.Port == 65536) {
				alt := keyIn
				alt.Port = 80
				if altK, convErr := toKeyspaceKey(alt); convErr == nil {
					if _, encErr := altK.Encode(); encErr == nil {
						res.OK = true
						res.Text = keyspace.HostPortsPrefix + keyIn.Node + "/" + keyIn.Proto + "/" + strconv.Itoa(keyIn.Port)
					}
				}
			}
			if !res.OK && hooks.enumCaseInsensitive {
				switch keyIn.Family {
				case "host_port":
					low := strings.ToLower(keyIn.Proto)
					if low != keyIn.Proto {
						alt := keyIn
						alt.Proto = low
						if altK, convErr := toKeyspaceKey(alt); convErr == nil {
							if _, encErr := altK.Encode(); encErr == nil {
								res.OK = true
								res.Text = keyspace.HostPortsPrefix + keyIn.Node + "/" + keyIn.Proto + "/" + strconv.Itoa(keyIn.Port)
							}
						}
					}
				case "leader":
					low := strings.ToLower(keyIn.LeaderSlot)
					if low != keyIn.LeaderSlot {
						alt := keyIn
						alt.LeaderSlot = low
						if altK, convErr := toKeyspaceKey(alt); convErr == nil {
							if _, encErr := altK.Encode(); encErr == nil {
								res.OK = true
								res.Text = keyspace.LeadersPrefix + keyIn.Role + "/" + keyIn.LeaderSlot
							}
						}
					}
				case "cidr_quarantine":
					low := strings.ToLower(keyIn.IPFamily)
					if low != keyIn.IPFamily {
						alt := keyIn
						alt.IPFamily = low
						if altK, convErr := toKeyspaceKey(alt); convErr == nil {
							if _, encErr := altK.Encode(); encErr == nil {
								res.OK = true
								res.Text = keyspace.CIDRQuarantinePrefix + keyIn.IPFamily + "/" + keyIn.PrefixKey
							}
						}
					}
				}
			}
			if !res.OK && keyIn.Family == "cidr_quarantine" &&
				keyIn == (keyspaceKey{Family: "cidr_quarantine", IPFamily: keyIn.IPFamily, PrefixKey: keyIn.PrefixKey}) &&
				matchCIDRBrokenHook(keyIn.IPFamily, keyIn.PrefixKey, hooks) {
				res.OK = true
				res.Text = keyspace.CIDRQuarantinePrefix + keyIn.IPFamily + "/" + keyIn.PrefixKey
			}
		}
		if res.OK && hooks.backRefEncodesCoreExplicit && keyIn.Family == "backref" &&
			(keyIn.Group == keyspace.CoreGroup || keyIn.SGroup == keyspace.CoreGroup) {
			res.Text = "/t/" + keyIn.Tenant + "/ref/" + keyIn.Kind + "." + keyIn.Group + "/" + keyIn.Name + "/" + keyIn.SKind + "." + keyIn.SGroup + "/" + keyIn.SName
		}
		if res.OK && hooks.labelMaxLenOffByOne && keyspaceHasMaxLabel(keyIn) {
			res = keyspaceResult{ID: tc.ID}
		}
		if res.OK && hooks.subdomainMaxLenOffByOne && keyspaceHasMaxSubdomain(keyIn) {
			res = keyspaceResult{ID: tc.ID}
		}
	case "rel":
		keyIn := tc.Key
		if hooks.encodeIgnoresUnusedFields {
			keyIn = zeroUnusedKeyspaceFields(keyIn)
		}
		k, err := toKeyspaceKey(keyIn)
		if err != nil {
			return keyspaceResult{}, err
		}
		text, err := k.Rel()
		if err == nil {
			res.OK = true
			res.Text = text
		} else {
			if hooks.relAllowsClusterFamily && slices.Contains(keyspaceClusterFamilies, keyIn.Family) {
				if encText, encErr := k.Encode(); encErr == nil {
					res.OK = true
					res.Text = encText
				}
			}
			if !res.OK && hooks.groupAllowsSingleLabel && (keyIn.Family == "object" || keyIn.Family == "ownership" || keyIn.Family == "backref") {
				alt := keyIn
				changed := false
				if alt.Group != keyspace.CoreGroup && keyspace.ValidateKind(alt.Group) == nil {
					alt.Group = "a.b"
					changed = true
				}
				if keyIn.Family == "backref" && alt.SGroup != keyspace.CoreGroup && keyspace.ValidateKind(alt.SGroup) == nil {
					alt.SGroup = "c.d"
					changed = true
				}
				if changed {
					if altK, convErr := toKeyspaceKey(alt); convErr == nil {
						if _, relErr := altK.Rel(); relErr == nil {
							res.OK = true
							switch keyIn.Family {
							case "object":
								res.Text = "o/" + keyIn.Group + "/" + keyIn.Kind + "/" + keyIn.Name
							case "ownership":
								res.Text = "own/" + keyIn.Group + "/" + keyIn.Kind + "/" + keyIn.Name
							case "backref":
								tQK := keyIn.Kind
								if keyIn.Group != keyspace.CoreGroup {
									tQK = keyIn.Kind + "." + keyIn.Group
								}
								sQK := keyIn.SKind
								if keyIn.SGroup != keyspace.CoreGroup {
									sQK = keyIn.SKind + "." + keyIn.SGroup
								}
								res.Text = "ref/" + tQK + "/" + keyIn.Name + "/" + sQK + "/" + keyIn.SName
							}
						}
					}
				}
			}
			if !res.OK && hooks.hashAllowsUppercaseHex && keyIn.Family == "binding" {
				low := strings.ToLower(keyIn.Hash)
				if low != keyIn.Hash {
					alt := keyIn
					alt.Hash = low
					if altK, convErr := toKeyspaceKey(alt); convErr == nil {
						if altText, relErr := altK.Rel(); relErr == nil {
							res.OK = true
							res.Text = strings.Replace(altText, low, keyIn.Hash, 1)
						}
					}
				}
			}
		}
		if res.OK && hooks.backRefEncodesCoreExplicit && keyIn.Family == "backref" &&
			(keyIn.Group == keyspace.CoreGroup || keyIn.SGroup == keyspace.CoreGroup) {
			res.Text = "ref/" + keyIn.Kind + "." + keyIn.Group + "/" + keyIn.Name + "/" + keyIn.SKind + "." + keyIn.SGroup + "/" + keyIn.SName
		}
		if res.OK && hooks.labelMaxLenOffByOne && keyspaceHasMaxLabel(keyIn) {
			res = keyspaceResult{ID: tc.ID}
		}
		if res.OK && hooks.subdomainMaxLenOffByOne && keyspaceHasMaxSubdomain(keyIn) {
			res = keyspaceResult{ID: tc.ID}
		}
	case "parse":
		text := tc.Text
		if hooks.parseAcceptsMissingSlash && !strings.HasPrefix(text, "/") {
			text = "/" + text
		}
		k, err := keyspace.Parse(text)
		if err == nil {
			res.OK = true
			res.Key = fromKeyspaceKey(k)
		} else {
			if hooks.parseCleansPath && text != "" {
				if cleaned, cleanErr := keyspace.Parse(path.Clean(text)); cleanErr == nil {
					res.OK = true
					res.Key = fromKeyspaceKey(cleaned)
				}
			}
			if !res.OK && hooks.groupAllowsSingleLabel {
				segs := strings.Split(text, "/")
				switch {
				case len(segs) == 7 && segs[0] == "" && segs[1] == "t" && (segs[3] == "o" || segs[3] == "own") &&
					segs[4] != keyspace.CoreGroup && keyspace.ValidateKind(segs[4]) == nil:
					origGroup := segs[4]
					segs[4] = "a.b"
					if altK, altErr := keyspace.Parse(strings.Join(segs, "/")); altErr == nil {
						res.OK = true
						res.Key = fromKeyspaceKey(altK)
						res.Key.Group = origGroup
					}
				case len(segs) == 8 && segs[0] == "" && segs[1] == "t" && segs[3] == "ref":
					tKind, tGroup, tOK := splitSingleLabelQKind(segs[4])
					sKind, sGroup, sOK := splitSingleLabelQKind(segs[6])
					if tOK || sOK {
						altSegs := slices.Clone(segs)
						if tOK {
							altSegs[4] = tKind + ".a.b"
						}
						if sOK {
							altSegs[6] = sKind + ".c.d"
						}
						if altK, altErr := keyspace.Parse(strings.Join(altSegs, "/")); altErr == nil {
							res.OK = true
							res.Key = fromKeyspaceKey(altK)
							if tOK {
								res.Key.Group = tGroup
							}
							if sOK {
								res.Key.SGroup = sGroup
							}
						}
					}
				}
			}
			if !res.OK && hooks.hashAllowsUppercaseHex {
				segs := strings.Split(text, "/")
				switch {
				case len(segs) == 5 && segs[0] == "" && segs[1] == "t" && segs[3] == "bind" && segs[4] != strings.ToLower(segs[4]):
					origHash := segs[4]
					segs[4] = strings.ToLower(origHash)
					if altK, altErr := keyspace.Parse(strings.Join(segs, "/")); altErr == nil {
						res.OK = true
						res.Key = fromKeyspaceKey(altK)
						res.Key.Hash = origHash
					}
				case len(segs) == 5 && segs[0] == "" && segs[1] == "x" && segs[3] == "schema" && segs[2] != strings.ToLower(segs[2]):
					origHash := segs[2]
					segs[2] = strings.ToLower(origHash)
					if altK, altErr := keyspace.Parse(strings.Join(segs, "/")); altErr == nil {
						res.OK = true
						res.Key = fromKeyspaceKey(altK)
						res.Key.Hash = origHash
					}
				}
			}
			if !res.OK && hooks.tokenIDAllowsLabel {
				if tok, ok := strings.CutPrefix(text, keyspace.JoinTokensPrefix); ok && keyspace.ValidateTenant(tok) == nil {
					res.OK = true
					res.Key = keyspaceKey{Family: "join_token", TokenID: tok}
				}
			}
			if !res.OK && hooks.portBoundsOffByOne {
				segs := strings.Split(text, "/")
				if len(segs) == 6 && segs[0] == "" && segs[1] == "sys" && segs[2] == "host-ports" &&
					(segs[5] == "0" || segs[5] == "65536") &&
					keyspace.ValidateNode(segs[3]) == nil && keyspace.ValidateProto(segs[4]) == nil {
					p, _ := strconv.Atoi(segs[5])
					res.OK = true
					res.Key = keyspaceKey{Family: "host_port", Node: segs[3], Proto: segs[4], Port: p}
				}
			}
			if !res.OK && hooks.portParseAllowsLeadingZero {
				segs := strings.Split(text, "/")
				if len(segs) == 6 && segs[0] == "" && segs[1] == "sys" && segs[2] == "host-ports" &&
					len(segs[5]) > 1 && segs[5][0] == '0' &&
					keyspace.ValidateNode(segs[3]) == nil && keyspace.ValidateProto(segs[4]) == nil {
					if p, ok := parseAllDigitsCapped(segs[5], 65536); ok && p >= 1 && p <= 65535 {
						res.OK = true
						res.Key = keyspaceKey{Family: "host_port", Node: segs[3], Proto: segs[4], Port: p}
					}
				}
			}
			if !res.OK && hooks.enumCaseInsensitive {
				segs := strings.Split(text, "/")
				switch {
				case len(segs) == 6 && segs[0] == "" && segs[1] == "sys" && segs[2] == "host-ports":
					origProto := segs[4]
					low := strings.ToLower(origProto)
					if low != origProto {
						segs[4] = low
						if altK, altErr := keyspace.Parse(strings.Join(segs, "/")); altErr == nil {
							res.OK = true
							res.Key = fromKeyspaceKey(altK)
							res.Key.Proto = origProto
						}
					}
				case len(segs) == 5 && segs[0] == "" && segs[1] == "sys" && segs[2] == "leaders":
					origSlot := segs[4]
					low := strings.ToLower(origSlot)
					if low != origSlot {
						segs[4] = low
						if altK, altErr := keyspace.Parse(strings.Join(segs, "/")); altErr == nil {
							res.OK = true
							res.Key = fromKeyspaceKey(altK)
							res.Key.LeaderSlot = origSlot
						}
					}
				case len(segs) == 5 && segs[0] == "" && segs[1] == "sys" && segs[2] == "cidr-quarantine":
					origFam := segs[3]
					low := strings.ToLower(origFam)
					if low != origFam {
						segs[3] = low
						if altK, altErr := keyspace.Parse(strings.Join(segs, "/")); altErr == nil {
							res.OK = true
							res.Key = fromKeyspaceKey(altK)
							res.Key.IPFamily = origFam
						}
					}
				}
			}
			if !res.OK {
				segs := strings.Split(text, "/")
				if len(segs) == 5 && segs[0] == "" && segs[1] == "sys" && segs[2] == "cidr-quarantine" &&
					matchCIDRBrokenHook(segs[3], segs[4], hooks) {
					res.OK = true
					res.Key = keyspaceKey{Family: "cidr_quarantine", IPFamily: segs[3], PrefixKey: segs[4]}
				}
			}
		}
		if res.OK && hooks.backRefParseSplitsLastDot && res.Key.Family == "backref" &&
			(res.Key.Group != keyspace.CoreGroup || res.Key.SGroup != keyspace.CoreGroup) {
			res = keyspaceResult{ID: tc.ID}
		}
		if res.OK && hooks.labelMaxLenOffByOne && keyspaceHasMaxLabel(res.Key) {
			res = keyspaceResult{ID: tc.ID}
		}
		if res.OK && hooks.subdomainMaxLenOffByOne && keyspaceHasMaxSubdomain(res.Key) {
			res = keyspaceResult{ID: tc.ID}
		}
	case "parserel":
		text := tc.Text
		if hooks.parseRelAllowsLeadingSlash {
			text = strings.TrimPrefix(text, "/")
		}
		k, err := keyspace.ParseRel(tc.Tenant, text)
		if err == nil {
			res.OK = true
			res.Key = fromKeyspaceKey(k)
		} else {
			if hooks.parseRelSkipsTenantCheck && keyspace.ValidateTenant(tc.Tenant) != nil {
				if altK, altErr := keyspace.ParseRel("t", text); altErr == nil {
					res.OK = true
					res.Key = fromKeyspaceKey(altK)
					res.Key.Tenant = tc.Tenant
				}
			}
			if !res.OK && hooks.groupAllowsSingleLabel {
				segs := strings.Split(text, "/")
				switch {
				case len(segs) == 4 && (segs[0] == "o" || segs[0] == "own") &&
					segs[1] != keyspace.CoreGroup && keyspace.ValidateKind(segs[1]) == nil:
					origGroup := segs[1]
					segs[1] = "a.b"
					if altK, altErr := keyspace.ParseRel(tc.Tenant, strings.Join(segs, "/")); altErr == nil {
						res.OK = true
						res.Key = fromKeyspaceKey(altK)
						res.Key.Group = origGroup
					}
				case len(segs) == 5 && segs[0] == "ref":
					tKind, tGroup, tOK := splitSingleLabelQKind(segs[1])
					sKind, sGroup, sOK := splitSingleLabelQKind(segs[3])
					if tOK || sOK {
						altSegs := slices.Clone(segs)
						if tOK {
							altSegs[1] = tKind + ".a.b"
						}
						if sOK {
							altSegs[3] = sKind + ".c.d"
						}
						if altK, altErr := keyspace.ParseRel(tc.Tenant, strings.Join(altSegs, "/")); altErr == nil {
							res.OK = true
							res.Key = fromKeyspaceKey(altK)
							if tOK {
								res.Key.Group = tGroup
							}
							if sOK {
								res.Key.SGroup = sGroup
							}
						}
					}
				}
			}
			if !res.OK && hooks.hashAllowsUppercaseHex {
				segs := strings.Split(text, "/")
				if len(segs) == 2 && segs[0] == "bind" && segs[1] != strings.ToLower(segs[1]) {
					origHash := segs[1]
					segs[1] = strings.ToLower(origHash)
					if altK, altErr := keyspace.ParseRel(tc.Tenant, strings.Join(segs, "/")); altErr == nil {
						res.OK = true
						res.Key = fromKeyspaceKey(altK)
						res.Key.Hash = origHash
					}
				}
			}
		}
		if res.OK && hooks.backRefParseSplitsLastDot && res.Key.Family == "backref" &&
			(res.Key.Group != keyspace.CoreGroup || res.Key.SGroup != keyspace.CoreGroup) {
			res = keyspaceResult{ID: tc.ID}
		}
		if res.OK && hooks.labelMaxLenOffByOne && keyspaceHasMaxLabel(res.Key) {
			res = keyspaceResult{ID: tc.ID}
		}
		if res.OK && hooks.subdomainMaxLenOffByOne && keyspaceHasMaxSubdomain(res.Key) {
			res = keyspaceResult{ID: tc.ID}
		}
	default:
		return keyspaceResult{}, fmt.Errorf("unknown op %q", tc.Op)
	}
	return res, nil
}

func decodeKeyspaceKey(raw json.RawMessage) (keyspaceKey, error) {
	obj, err := decodeObject(raw,
		"family", "tenant", "group", "kind", "name",
		"sgroup", "skind", "sname", "hash", "version", "node",
		"role", "leader_slot", "instance", "id", "token_id",
		"policy_name", "proto", "port", "ip_family", "prefix_key",
	)
	if err != nil {
		return keyspaceKey{}, err
	}
	var k keyspaceKey
	if k.Family, err = decodeString(obj["family"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("family: %w", err)
	}
	if k.Tenant, err = decodeString(obj["tenant"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("tenant: %w", err)
	}
	if k.Group, err = decodeString(obj["group"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("group: %w", err)
	}
	if k.Kind, err = decodeString(obj["kind"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("kind: %w", err)
	}
	if k.Name, err = decodeString(obj["name"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("name: %w", err)
	}
	if k.SGroup, err = decodeString(obj["sgroup"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("sgroup: %w", err)
	}
	if k.SKind, err = decodeString(obj["skind"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("skind: %w", err)
	}
	if k.SName, err = decodeString(obj["sname"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("sname: %w", err)
	}
	if k.Hash, err = decodeString(obj["hash"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("hash: %w", err)
	}
	if k.Version, err = decodeString(obj["version"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("version: %w", err)
	}
	if k.Node, err = decodeString(obj["node"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("node: %w", err)
	}
	if k.Role, err = decodeString(obj["role"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("role: %w", err)
	}
	if k.LeaderSlot, err = decodeString(obj["leader_slot"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("leader_slot: %w", err)
	}
	if k.Instance, err = decodeString(obj["instance"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("instance: %w", err)
	}
	if k.ID, err = decodeString(obj["id"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("id: %w", err)
	}
	if k.TokenID, err = decodeString(obj["token_id"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("token_id: %w", err)
	}
	if k.PolicyName, err = decodeString(obj["policy_name"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("policy_name: %w", err)
	}
	if k.Proto, err = decodeString(obj["proto"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("proto: %w", err)
	}
	if k.Port, err = decodeNonNegInt(obj["port"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("port: %w", err)
	}
	if k.IPFamily, err = decodeString(obj["ip_family"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("ip_family: %w", err)
	}
	if k.PrefixKey, err = decodeString(obj["prefix_key"]); err != nil {
		return keyspaceKey{}, fmt.Errorf("prefix_key: %w", err)
	}
	return k, nil
}

func decodeKeyspaceResult(line []byte) (keyspaceResult, error) {
	trimmed := bytes.TrimSpace(line)
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var rawTop json.RawMessage
	if err := dec.Decode(&rawTop); err != nil {
		return keyspaceResult{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return keyspaceResult{}, fmt.Errorf("unexpected trailing data in result line: %v", err)
	}
	top, err := decodeObject(rawTop, "id", "ok", "text", "key")
	if err != nil {
		return keyspaceResult{}, err
	}
	id, err := decodeNonNegInt(top["id"])
	if err != nil {
		return keyspaceResult{}, fmt.Errorf("invalid id: %w", err)
	}
	var ok bool
	if err := decodeStrictJSON(top["ok"], &ok); err != nil {
		return keyspaceResult{}, fmt.Errorf("ok: %w", err)
	}
	text, err := decodeString(top["text"])
	if err != nil {
		return keyspaceResult{}, fmt.Errorf("text: %w", err)
	}
	key, err := decodeKeyspaceKey(top["key"])
	if err != nil {
		return keyspaceResult{}, fmt.Errorf("key: %w", err)
	}
	return keyspaceResult{ID: id, OK: ok, Text: text, Key: key}, nil
}

func compareKeyspaceResult(want, got keyspaceResult) string {
	switch {
	case want.ID != got.ID:
		return fmt.Sprintf("id mismatch: lean=%d go=%d", want.ID, got.ID)
	case want.OK != got.OK:
		return fmt.Sprintf("ok mismatch: lean=%v go=%v", want.OK, got.OK)
	case want.Text != got.Text:
		return fmt.Sprintf("text mismatch: lean=%q go=%q", want.Text, got.Text)
	case want.Key.Family != got.Key.Family:
		return fmt.Sprintf("key.family mismatch: lean=%q go=%q", want.Key.Family, got.Key.Family)
	case want.Key.Tenant != got.Key.Tenant:
		return fmt.Sprintf("key.tenant mismatch: lean=%q go=%q", want.Key.Tenant, got.Key.Tenant)
	case want.Key.Group != got.Key.Group:
		return fmt.Sprintf("key.group mismatch: lean=%q go=%q", want.Key.Group, got.Key.Group)
	case want.Key.Kind != got.Key.Kind:
		return fmt.Sprintf("key.kind mismatch: lean=%q go=%q", want.Key.Kind, got.Key.Kind)
	case want.Key.Name != got.Key.Name:
		return fmt.Sprintf("key.name mismatch: lean=%q go=%q", want.Key.Name, got.Key.Name)
	case want.Key.SGroup != got.Key.SGroup:
		return fmt.Sprintf("key.sgroup mismatch: lean=%q go=%q", want.Key.SGroup, got.Key.SGroup)
	case want.Key.SKind != got.Key.SKind:
		return fmt.Sprintf("key.skind mismatch: lean=%q go=%q", want.Key.SKind, got.Key.SKind)
	case want.Key.SName != got.Key.SName:
		return fmt.Sprintf("key.sname mismatch: lean=%q go=%q", want.Key.SName, got.Key.SName)
	case want.Key.Hash != got.Key.Hash:
		return fmt.Sprintf("key.hash mismatch: lean=%q go=%q", want.Key.Hash, got.Key.Hash)
	case want.Key.Version != got.Key.Version:
		return fmt.Sprintf("key.version mismatch: lean=%q go=%q", want.Key.Version, got.Key.Version)
	case want.Key.Node != got.Key.Node:
		return fmt.Sprintf("key.node mismatch: lean=%q go=%q", want.Key.Node, got.Key.Node)
	case want.Key.Role != got.Key.Role:
		return fmt.Sprintf("key.role mismatch: lean=%q go=%q", want.Key.Role, got.Key.Role)
	case want.Key.LeaderSlot != got.Key.LeaderSlot:
		return fmt.Sprintf("key.leader_slot mismatch: lean=%q go=%q", want.Key.LeaderSlot, got.Key.LeaderSlot)
	case want.Key.Instance != got.Key.Instance:
		return fmt.Sprintf("key.instance mismatch: lean=%q go=%q", want.Key.Instance, got.Key.Instance)
	case want.Key.ID != got.Key.ID:
		return fmt.Sprintf("key.id mismatch: lean=%q go=%q", want.Key.ID, got.Key.ID)
	case want.Key.TokenID != got.Key.TokenID:
		return fmt.Sprintf("key.token_id mismatch: lean=%q go=%q", want.Key.TokenID, got.Key.TokenID)
	case want.Key.PolicyName != got.Key.PolicyName:
		return fmt.Sprintf("key.policy_name mismatch: lean=%q go=%q", want.Key.PolicyName, got.Key.PolicyName)
	case want.Key.Proto != got.Key.Proto:
		return fmt.Sprintf("key.proto mismatch: lean=%q go=%q", want.Key.Proto, got.Key.Proto)
	case want.Key.Port != got.Key.Port:
		return fmt.Sprintf("key.port mismatch: lean=%d go=%d", want.Key.Port, got.Key.Port)
	case want.Key.IPFamily != got.Key.IPFamily:
		return fmt.Sprintf("key.ip_family mismatch: lean=%q go=%q", want.Key.IPFamily, got.Key.IPFamily)
	case want.Key.PrefixKey != got.Key.PrefixKey:
		return fmt.Sprintf("key.prefix_key mismatch: lean=%q go=%q", want.Key.PrefixKey, got.Key.PrefixKey)
	default:
		return ""
	}
}

func leanKeyspaceResults(t *testing.T, cases []keyspaceCase) ([][]byte, [][]byte, []keyspaceResult) {
	t.Helper()
	encoded := encodeKeyspaceCases(t, cases)
	lines, err := RunModel("keyspace", encoded)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != len(cases) {
		t.Fatalf("RunModel returned %d lines, want %d", len(lines), len(cases))
	}
	results := make([]keyspaceResult, len(lines))
	for i, line := range lines {
		res, err := decodeKeyspaceResult(line)
		if err != nil {
			t.Fatalf("id=%d decode error: %v\ncase: %s\nlean: %s", cases[i].ID, err, encoded[i], line)
		}
		results[i] = res
	}
	return encoded, lines, results
}

func TestKeyspaceMatchesLeanModel(t *testing.T) {
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	cases := generateKeyspaceCases(cfg.Seed, cfg.Cases)
	encoded, leanLines, leanResults := leanKeyspaceResults(t, cases)

	repro := fmt.Sprintf("NAYUTAR_DRT_SEED=%d NAYUTAR_DRT_CASES=%d go test -tags drt -run '^TestKeyspaceMatchesLeanModel$' ./core/drt/...", cfg.Seed, cfg.Cases)
	for i, tc := range cases {
		goRes, err := runKeyspaceCase(tc, keyspaceHooks{})
		if err != nil {
			t.Fatalf("seed=%d id=%d go error: %v\ncase: %s\nlean: %s\nreproduce: %s",
				cfg.Seed, tc.ID, err, encoded[i], leanLines[i], repro)
		}
		if diff := compareKeyspaceResult(leanResults[i], goRes); diff != "" {
			goJSON, marshalErr := json.Marshal(goRes)
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			t.Fatalf("seed=%d id=%d mismatch (%s)\ncase: %s\nlean: %s\ngo:   %s\nreproduce: %s",
				cfg.Seed, tc.ID, diff, encoded[i], leanLines[i], goJSON, repro)
		}
	}
	t.Logf("compared %d cases (seed=%d)", len(cases), cfg.Seed)
}

func isFiveSegmentRefParse(text string) bool {
	segs := strings.Split(text, "/")
	return len(segs) == 8 && segs[0] == "" && segs[1] == "t" && segs[2] != "" && segs[3] == "ref"
}

func parseAllDigitsCapped(s string, capVal int) (int, bool) {
	if len(s) == 0 {
		return 0, false
	}
	v := 0
	for i := range len(s) {
		b := s[i]
		if b < '0' || b > '9' {
			return 0, false
		}
		if v < capVal {
			v = v*10 + int(b-'0')
			if v > capVal {
				v = capVal
			}
		}
	}
	return v, true
}

func parseLowerHex16(s string) (uint64, bool) {
	if len(s) != 16 {
		return 0, false
	}
	var v uint64
	for i := range 16 {
		b := s[i]
		var d uint64
		switch {
		case b >= '0' && b <= '9':
			d = uint64(b - '0')
		case b >= 'a' && b <= 'f':
			d = uint64(b-'a') + 10
		default:
			return 0, false
		}
		v = (v << 4) | d
	}
	return v, true
}

func classifyHostPortStringNearMiss(portStr string) string {
	if portStr == "0" {
		return "host-port-zero"
	}
	v, ok := parseAllDigitsCapped(portStr, 100000)
	if !ok {
		return ""
	}
	if portStr[0] == '0' {
		return "host-port-leading-zero"
	}
	if v > 65535 {
		return "host-port-out-of-range"
	}
	return ""
}

func classifyCIDRNearMiss(ipFamily, prefixKey string) string {
	addrStr, bitsStr, ok := strings.Cut(prefixKey, "_")
	if !ok || strings.Contains(bitsStr, "_") {
		return ""
	}
	bits, ok := parseAllDigitsCapped(bitsStr, 1000)
	if !ok {
		return ""
	}
	hasLeadingZeroBits := len(bitsStr) > 1 && bitsStr[0] == '0'
	switch ipFamily {
	case "v4":
		parts := strings.Split(addrStr, ".")
		if len(parts) != 4 {
			return ""
		}
		var addr uint32
		hasLeadingZeroOctet := false
		for _, p := range parts {
			o, ok := parseAllDigitsCapped(p, 256)
			if !ok || o > 255 {
				return ""
			}
			if len(p) > 1 && p[0] == '0' {
				hasLeadingZeroOctet = true
			}
			addr = (addr << 8) | uint32(o)
		}
		if bitsStr == "0" && !hasLeadingZeroOctet && addr == 0 {
			return "cidr-prefix-zero"
		}
		if bits < 1 || bits > 32 {
			return ""
		}
		hostBitsZero := bits == 32 || (addr&((uint32(1)<<uint(32-bits))-1)) == 0
		switch {
		case hasLeadingZeroBits && !hasLeadingZeroOctet && hostBitsZero:
			return "cidr-leading-zero-length"
		case !hasLeadingZeroBits && hasLeadingZeroOctet && hostBitsZero:
			return "cidr-leading-zero-octet"
		case !hasLeadingZeroBits && !hasLeadingZeroOctet && !hostBitsZero:
			return "cidr-nonzero-host-bits"
		default:
			return ""
		}
	case "v6":
		if len(addrStr) != 32 {
			return ""
		}
		hi, okHi := parseLowerHex16(addrStr[:16])
		lo, okLo := parseLowerHex16(addrStr[16:])
		if !okHi || !okLo {
			return ""
		}
		if bitsStr == "0" && hi == 0 && lo == 0 {
			return "cidr-prefix-zero"
		}
		if bits < 1 || bits > 128 {
			return ""
		}
		var hostBitsZero bool
		var endHi, endLo uint64
		switch {
		case bits < 64:
			hiMask := (uint64(1) << uint(64-bits)) - 1
			hostBitsZero = lo == 0 && (hi&hiMask) == 0
			endHi = hi | hiMask
			endLo = ^uint64(0)
		case bits == 64:
			hostBitsZero = lo == 0
			endHi = hi
			endLo = ^uint64(0)
		case bits < 128:
			loMask := (uint64(1) << uint(128-bits)) - 1
			hostBitsZero = (lo & loMask) == 0
			endHi = hi
			endLo = lo | loMask
		default:
			hostBitsZero = true
			endHi = hi
			endLo = lo
		}
		const (
			ipv4MappedStartLo uint64 = 0x0000ffff00000000
			ipv4MappedEndLo   uint64 = 0x0000ffffffffffff
		)
		overlaps := hi == 0 && lo <= ipv4MappedEndLo && (endHi > 0 || endLo >= ipv4MappedStartLo)
		switch {
		case hasLeadingZeroBits && hostBitsZero && !overlaps:
			return "cidr-leading-zero-length"
		case !hasLeadingZeroBits && !hostBitsZero:
			return "cidr-nonzero-host-bits"
		case !hasLeadingZeroBits && hostBitsZero && overlaps:
			return "cidr-v6-ipv4-mapped-overlap"
		default:
			return ""
		}
	default:
		return ""
	}
}

func classifyKeyspaceNearMiss(tc keyspaceCase) string {
	switch tc.Op {
	case "parse":
		segs := strings.Split(tc.Text, "/")
		switch {
		case len(segs) == 6 && segs[0] == "" && segs[1] == "sys" && segs[2] == "host-ports":
			if keyspace.ValidateNode(segs[3]) == nil && keyspace.ValidateProto(segs[4]) == nil {
				if cls := classifyHostPortStringNearMiss(segs[5]); cls != "" {
					return "parse/" + cls
				}
			}
		case len(segs) == 5 && segs[0] == "" && segs[1] == "sys" && segs[2] == "cidr-quarantine":
			if segs[3] == "v4" || segs[3] == "v6" {
				if cls := classifyCIDRNearMiss(segs[3], segs[4]); cls != "" {
					return "parse/" + cls
				}
			}
		}
	case "encode":
		switch tc.Key.Family {
		case "host_port":
			clean := keyspaceKey{Family: "host_port", Node: tc.Key.Node, Proto: tc.Key.Proto, Port: tc.Key.Port}
			if tc.Key == clean && keyspace.ValidateNode(tc.Key.Node) == nil && keyspace.ValidateProto(tc.Key.Proto) == nil {
				if tc.Key.Port == 0 {
					return "encode/host-port-zero"
				}
				if tc.Key.Port > 65535 {
					return "encode/host-port-out-of-range"
				}
			}
		case "cidr_quarantine":
			clean := keyspaceKey{Family: "cidr_quarantine", IPFamily: tc.Key.IPFamily, PrefixKey: tc.Key.PrefixKey}
			if tc.Key == clean && (tc.Key.IPFamily == "v4" || tc.Key.IPFamily == "v6") {
				if cls := classifyCIDRNearMiss(tc.Key.IPFamily, tc.Key.PrefixKey); cls != "" {
					return "encode/" + cls
				}
			}
		}
	}
	return ""
}

func TestKeyspaceCasesReachEveryOutcome(t *testing.T) {
	cases := generateKeyspaceCases(1, 3000)
	encoded, leanLines, results := leanKeyspaceResults(t, cases)

	seen := map[string]int{}
	for i, tc := range cases {
		res := results[i]
		goRes, err := runKeyspaceCase(tc, keyspaceHooks{})
		if err != nil {
			t.Fatalf("id=%d go error: %v\ncase: %s\nlean: %s", tc.ID, err, encoded[i], leanLines[i])
		}
		if diff := compareKeyspaceResult(res, goRes); diff != "" {
			goJSON, marshalErr := json.Marshal(goRes)
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			t.Fatalf("id=%d mismatch (%s)\ncase: %s\nlean: %s\ngo:   %s", tc.ID, diff, encoded[i], leanLines[i], goJSON)
		}
		seen[fmt.Sprintf("%s/ok=%v", tc.Op, res.OK)]++
		if nm := classifyKeyspaceNearMiss(tc); nm != "" {
			if res.OK {
				t.Fatalf("id=%d near-miss %s was unexpectedly accepted\ncase: %s", tc.ID, nm, encoded[i])
			}
			seen[nm]++
		}
		if res.OK {
			switch tc.Op {
			case "encode", "rel":
				seen[fmt.Sprintf("%s/family=%s", tc.Op, tc.Key.Family)]++
			case "parse", "parserel":
				seen[fmt.Sprintf("%s/family=%s", tc.Op, res.Key.Family)]++
			}
			if tc.Op == "parse" && res.Key.Family == "backref" {
				if res.Key.Group != keyspace.CoreGroup {
					seen["parse/backref-target-noncore"]++
				}
				if res.Key.SGroup != keyspace.CoreGroup {
					seen["parse/backref-source-noncore"]++
				}
			}
		} else if tc.Op == "parse" && strings.Contains(tc.Text, "/ref/") && isFiveSegmentRefParse(tc.Text) {
			seen["parse/ref-five-segments-invalid"]++
		}
	}

	// Leading-zero port text only applies to parse because encode takes an integer port.
	nearMissOutcomes := []string{
		"parse/host-port-leading-zero",
		"parse/host-port-zero",
		"encode/host-port-zero",
		"parse/host-port-out-of-range",
		"encode/host-port-out-of-range",
		"parse/cidr-prefix-zero",
		"encode/cidr-prefix-zero",
		"parse/cidr-leading-zero-octet",
		"encode/cidr-leading-zero-octet",
		"parse/cidr-leading-zero-length",
		"encode/cidr-leading-zero-length",
		"parse/cidr-nonzero-host-bits",
		"encode/cidr-nonzero-host-bits",
		"parse/cidr-v6-ipv4-mapped-overlap",
		"encode/cidr-v6-ipv4-mapped-overlap",
	}

	var expected []string
	for _, op := range keyspaceOps {
		expected = append(expected, op+"/ok=true", op+"/ok=false")
	}
	for _, fam := range keyspaceFamilyNames {
		expected = append(expected, "encode/family="+fam, "parse/family="+fam)
	}
	for _, fam := range keyspaceRelFamilies {
		expected = append(expected, "rel/family="+fam, "parserel/family="+fam)
	}
	expected = append(expected,
		"parse/backref-target-noncore",
		"parse/backref-source-noncore",
		"parse/ref-five-segments-invalid",
	)
	expected = append(expected, nearMissOutcomes...)

	var missing []string
	for _, outcome := range expected {
		if seen[outcome] == 0 {
			missing = append(missing, outcome)
		}
	}
	for _, outcome := range nearMissOutcomes {
		t.Logf("near-miss %s: %d", outcome, seen[outcome])
	}
	if len(missing) > 0 {
		t.Fatalf("missing outcomes: %s", strings.Join(missing, ", "))
	}
}

func TestGenerateKeyspaceCasesIsDeterministic(t *testing.T) {
	a := bytes.Join(encodeKeyspaceCases(t, generateKeyspaceCases(1, 100)), []byte("\n"))
	b := bytes.Join(encodeKeyspaceCases(t, generateKeyspaceCases(1, 100)), []byte("\n"))
	c := bytes.Join(encodeKeyspaceCases(t, generateKeyspaceCases(2, 100)), []byte("\n"))

	if !bytes.Equal(a, b) {
		t.Fatal("same seed produced different encoded cases")
	}
	if bytes.Equal(a, c) {
		t.Fatal("different seeds produced identical encoded cases")
	}
}

func TestKeyspaceComparisonDetectsEveryFieldMutation(t *testing.T) {
	cases := generateKeyspaceCases(1, 200)
	_, leanLines, results := leanKeyspaceResults(t, cases)

	applied := map[string]int{}
	assertDetects := func(kind string, orig keyspaceResult, mutate func(r *keyspaceResult)) {
		t.Helper()
		mut := orig
		mutate(&mut)
		applied[kind]++
		if compareKeyspaceResult(orig, mut) == "" {
			t.Fatalf("mutation %q on case %d was not detected", kind, orig.ID)
		}
	}

	for _, orig := range results {
		assertDetects("id+1", orig, func(r *keyspaceResult) { r.ID++ })
		assertDetects("flip-ok", orig, func(r *keyspaceResult) { r.OK = !r.OK })
		assertDetects("text-changed", orig, func(r *keyspaceResult) { r.Text += "x" })
		assertDetects("key-family-changed", orig, func(r *keyspaceResult) { r.Key.Family += "x" })
		assertDetects("key-tenant-changed", orig, func(r *keyspaceResult) { r.Key.Tenant += "x" })
		assertDetects("key-group-changed", orig, func(r *keyspaceResult) { r.Key.Group += "x" })
		assertDetects("key-kind-changed", orig, func(r *keyspaceResult) { r.Key.Kind += "x" })
		assertDetects("key-name-changed", orig, func(r *keyspaceResult) { r.Key.Name += "x" })
		assertDetects("key-sgroup-changed", orig, func(r *keyspaceResult) { r.Key.SGroup += "x" })
		assertDetects("key-skind-changed", orig, func(r *keyspaceResult) { r.Key.SKind += "x" })
		assertDetects("key-sname-changed", orig, func(r *keyspaceResult) { r.Key.SName += "x" })
		assertDetects("key-hash-changed", orig, func(r *keyspaceResult) { r.Key.Hash += "x" })
		assertDetects("key-version-changed", orig, func(r *keyspaceResult) { r.Key.Version += "x" })
		assertDetects("key-node-changed", orig, func(r *keyspaceResult) { r.Key.Node += "x" })
		assertDetects("key-role-changed", orig, func(r *keyspaceResult) { r.Key.Role += "x" })
		assertDetects("key-leader-slot-changed", orig, func(r *keyspaceResult) { r.Key.LeaderSlot += "x" })
		assertDetects("key-instance-changed", orig, func(r *keyspaceResult) { r.Key.Instance += "x" })
		assertDetects("key-id-changed", orig, func(r *keyspaceResult) { r.Key.ID += "x" })
		assertDetects("key-token-id-changed", orig, func(r *keyspaceResult) { r.Key.TokenID += "x" })
		assertDetects("key-policy-name-changed", orig, func(r *keyspaceResult) { r.Key.PolicyName += "x" })
		assertDetects("key-proto-changed", orig, func(r *keyspaceResult) { r.Key.Proto += "x" })
		assertDetects("key-port-changed", orig, func(r *keyspaceResult) { r.Key.Port++ })
		assertDetects("key-ip-family-changed", orig, func(r *keyspaceResult) { r.Key.IPFamily += "x" })
		assertDetects("key-prefix-key-changed", orig, func(r *keyspaceResult) { r.Key.PrefixKey += "x" })
	}

	for _, kind := range []string{
		"id+1", "flip-ok", "text-changed",
		"key-family-changed", "key-tenant-changed", "key-group-changed", "key-kind-changed", "key-name-changed",
		"key-sgroup-changed", "key-skind-changed", "key-sname-changed", "key-hash-changed", "key-version-changed", "key-node-changed",
		"key-role-changed", "key-leader-slot-changed", "key-instance-changed", "key-id-changed", "key-token-id-changed",
		"key-policy-name-changed", "key-proto-changed", "key-port-changed", "key-ip-family-changed", "key-prefix-key-changed",
	} {
		if applied[kind] == 0 {
			t.Errorf("mutation %q was never applicable across %d cases", kind, len(cases))
		}
	}

	const emptyKey = `{"family":"","tenant":"","group":"","kind":"","name":"","sgroup":"","skind":"","sname":"","hash":"","version":"","node":"","role":"","leader_slot":"","instance":"","id":"","token_id":"","policy_name":"","proto":"","port":0,"ip_family":"","prefix_key":""}`
	var raw map[string]any
	if err := json.Unmarshal(leanLines[0], &raw); err != nil {
		t.Fatal(err)
	}
	raw["extra"] = 1
	withTopExtra, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	invalidLines := []struct {
		name string
		line string
	}{
		{"unknown top-level field", string(withTopExtra)},
		{"missing id", `{"ok":false,"text":"","key":` + emptyKey + `}`},
		{"missing key", `{"id":0,"ok":false,"text":""}`},
		{"null key", `{"id":0,"ok":false,"text":"","key":null}`},
		{"trailing object", `{"id":0,"ok":false,"text":"","key":` + emptyKey + `}{"id":1}`},
		{"empty key object", `{"id":0,"ok":false,"text":"","key":{}}`},
		{"missing prefix_key field", `{"id":0,"ok":false,"text":"","key":{"family":"","tenant":"","group":"","kind":"","name":"","sgroup":"","skind":"","sname":"","hash":"","version":"","node":"","role":"","leader_slot":"","instance":"","id":"","token_id":"","policy_name":"","proto":"","port":0,"ip_family":""}}`},
		{"unknown key field", `{"id":0,"ok":false,"text":"","key":{"family":"","tenant":"","group":"","kind":"","name":"","sgroup":"","skind":"","sname":"","hash":"","version":"","node":"","role":"","leader_slot":"","instance":"","id":"","token_id":"","policy_name":"","proto":"","port":0,"ip_family":"","prefix_key":"","extra":1}}`},
		{"non-string node", `{"id":0,"ok":false,"text":"","key":{"family":"","tenant":"","group":"","kind":"","name":"","sgroup":"","skind":"","sname":"","hash":"","version":"","node":1,"role":"","leader_slot":"","instance":"","id":"","token_id":"","policy_name":"","proto":"","port":0,"ip_family":"","prefix_key":""}}`},
		{"non-int port", `{"id":0,"ok":false,"text":"","key":{"family":"","tenant":"","group":"","kind":"","name":"","sgroup":"","skind":"","sname":"","hash":"","version":"","node":"","role":"","leader_slot":"","instance":"","id":"","token_id":"","policy_name":"","proto":"","port":"80","ip_family":"","prefix_key":""}}`},
	}
	for _, tc := range invalidLines {
		if _, err := decodeKeyspaceResult([]byte(tc.line)); err == nil {
			t.Errorf("decodeKeyspaceResult accepted %s: %s", tc.name, tc.line)
		}
	}

	valid := `{"id":7,"ok":true,"text":"","key":{"family":"host_port","tenant":"","group":"","kind":"","name":"","sgroup":"","skind":"","sname":"","hash":"","version":"","node":"node-1.rack-a","role":"","leader_slot":"","instance":"","id":"","token_id":"","policy_name":"","proto":"tcp","port":8080,"ip_family":"","prefix_key":""}}`
	got, err := decodeKeyspaceResult([]byte(valid))
	if err != nil {
		t.Fatalf("decodeKeyspaceResult(%s): %v", valid, err)
	}
	want := keyspaceResult{
		ID: 7,
		OK: true,
		Key: keyspaceKey{
			Family: "host_port",
			Node:   "node-1.rack-a",
			Proto:  "tcp",
			Port:   8080,
		},
	}
	if diff := compareKeyspaceResult(want, got); diff != "" {
		t.Fatalf("decodeKeyspaceResult(%s) differs from expected: %s", valid, diff)
	}
}

func TestKeyspaceDRTCatchesBrokenImplementations(t *testing.T) {
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	cases := generateKeyspaceCases(cfg.Seed, cfg.Cases)
	_, _, leanResults := leanKeyspaceResults(t, cases)

	variants := []struct {
		name  string
		hooks keyspaceHooks
	}{
		{"label max length off by one (rejects 63-byte labels)", keyspaceHooks{labelMaxLenOffByOne: true}},
		{"subdomain max length off by one (rejects 253-byte subdomains)", keyspaceHooks{subdomainMaxLenOffByOne: true}},
		{"encode and rel ignore non-zero unused fields", keyspaceHooks{encodeIgnoresUnusedFields: true}},
		{"rel accepts cluster-scoped families", keyspaceHooks{relAllowsClusterFamily: true}},
		{"parserel skips tenant validation", keyspaceHooks{parseRelSkipsTenantCheck: true}},
		{"parserel accepts leading slash", keyspaceHooks{parseRelAllowsLeadingSlash: true}},
		{"parse accepts missing leading slash", keyspaceHooks{parseAcceptsMissingSlash: true}},
		{"parse applies path.Clean (collapses slashes and trailing slash)", keyspaceHooks{parseCleansPath: true}},
		{"group accepts single-label non-core names", keyspaceHooks{groupAllowsSingleLabel: true}},
		{"backref encodes core group explicitly as kind.core", keyspaceHooks{backRefEncodesCoreExplicit: true}},
		{"backref parse splits qualified kind on last dot", keyspaceHooks{backRefParseSplitsLastDot: true}},
		{"identity hash accepts uppercase hex", keyspaceHooks{hashAllowsUppercaseHex: true}},
		{"join token accepts arbitrary RFC 1123 label", keyspaceHooks{tokenIDAllowsLabel: true}},
		{"host_port bounds off by one (accepts 0 and 65536)", keyspaceHooks{portBoundsOffByOne: true}},
		{"host_port parse accepts leading-zero ports", keyspaceHooks{portParseAllowsLeadingZero: true}},
		{"enum matching is case-insensitive (proto, leader slot, ip family)", keyspaceHooks{enumCaseInsensitive: true}},
		{"cidr_quarantine allows /0 prefix length", keyspaceHooks{cidrAllowsZeroPrefixLen: true}},
		{"cidr_quarantine allows leading zeros in octet or prefix length", keyspaceHooks{cidrAllowsLeadingZeros: true}},
		{"cidr_quarantine allows non-zero host bits", keyspaceHooks{cidrAllowsNonZeroHostBits: true}},
		{"cidr_quarantine v6 allows IPv4-mapped overlap", keyspaceHooks{cidrV6AllowsV4Mapped: true}},
	}

	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			mismatches := 0
			for i, tc := range cases {
				goRes, err := runKeyspaceCase(tc, v.hooks)
				if err != nil {
					t.Fatalf("id=%d: broken implementation failed instead of answering wrongly: %v", tc.ID, err)
				}
				if compareKeyspaceResult(leanResults[i], goRes) != "" {
					mismatches++
				}
			}
			if mismatches == 0 {
				t.Fatalf("broken implementation %q had 0 mismatches against the Lean model", v.name)
			}
			t.Logf("%d of %d cases differ", mismatches, len(cases))
		})
	}
}
