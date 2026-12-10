package keyspace

import (
	"errors"
	"fmt"
	"strings"
)

// ErrInvalid is wrapped by every validation, encoding, and parsing error in this package.
var ErrInvalid = errors.New("keyspace: invalid")

// CoreGroup is the reserved group name for built-in kinds.
const CoreGroup = "core"

const (
	LeaderSlotHeartbeat = "heartbeat"
	LeaderSlotTerm      = "term"

	ProtoTCP = "tcp"
	ProtoUDP = "udp"

	IPFamilyV4 = "v4"
	IPFamilyV6 = "v6"

	ipv4MappedStartLo uint64 = 0x0000ffff00000000
	ipv4MappedEndLo   uint64 = 0x0000ffffffffffff
)

func isAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

func isHexLower(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f')
}

func hexVal(b byte) (uint64, bool) {
	switch {
	case b >= '0' && b <= '9':
		return uint64(b - '0'), true
	case b >= 'a' && b <= 'f':
		return uint64(b-'a') + 10, true
	default:
		return 0, false
	}
}

func validateElement(s, field string) error {
	if len(s) < 1 {
		return fmt.Errorf("%w: %s element must not be empty", ErrInvalid, field)
	}
	for i := range len(s) {
		b := s[i]
		if isAlnum(b) {
			continue
		}
		if b == '-' && i > 0 && i < len(s)-1 {
			continue
		}
		return fmt.Errorf("%w: %s invalid byte %q at index %d", ErrInvalid, field, b, i)
	}
	return nil
}

func validateLabel(s, field string) error {
	if len(s) < 1 || len(s) > 63 {
		return fmt.Errorf("%w: %s length %d must be 1..63", ErrInvalid, field, len(s))
	}
	return validateElement(s, field)
}

func validateSubdomain(s, field string) (int, error) {
	if len(s) < 1 || len(s) > 253 {
		return 0, fmt.Errorf("%w: %s length %d must be 1..253", ErrInvalid, field, len(s))
	}
	elemStart := 0
	elems := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == '.' {
			if err := validateElement(s[elemStart:i], field); err != nil {
				return 0, err
			}
			elems++
			elemStart = i + 1
		}
	}
	return elems, nil
}

// ValidateTenant reports whether s is a valid tenant label.
func ValidateTenant(s string) error {
	return validateLabel(s, "tenant")
}

// ValidateGroup reports whether s is CoreGroup or a subdomain with at least two elements.
func ValidateGroup(s string) error {
	if s == CoreGroup {
		return nil
	}
	elems, err := validateSubdomain(s, "group")
	if err != nil {
		return err
	}
	if elems < 2 {
		return fmt.Errorf("%w: group %q must be %q or contain a dot", ErrInvalid, s, CoreGroup)
	}
	return nil
}

// ValidateKind reports whether s is a valid kind label.
func ValidateKind(s string) error {
	return validateLabel(s, "kind")
}

// ValidateName reports whether s is a valid object name subdomain.
func ValidateName(s string) error {
	_, err := validateSubdomain(s, "name")
	return err
}

// ValidateNode reports whether s is a valid node name subdomain.
func ValidateNode(s string) error {
	_, err := validateSubdomain(s, "node")
	return err
}

// ValidateIdentityHash reports whether s is 64 lowercase hexadecimal bytes.
func ValidateIdentityHash(s string) error {
	if len(s) != 64 {
		return fmt.Errorf("%w: identity hash length %d must be 64", ErrInvalid, len(s))
	}
	for i := range len(s) {
		if !isHexLower(s[i]) {
			return fmt.Errorf("%w: identity hash invalid byte %q at index %d", ErrInvalid, s[i], i)
		}
	}
	return nil
}

// ValidateVersion reports whether s is a valid schema version label.
func ValidateVersion(s string) error {
	return validateLabel(s, "version")
}

func ValidateRole(s string) error {
	return validateLabel(s, "role")
}

func ValidateLeaderSlot(s string) error {
	if s != LeaderSlotHeartbeat && s != LeaderSlotTerm {
		return fmt.Errorf("%w: invalid leader slot %q", ErrInvalid, s)
	}
	return nil
}

func ValidateInstance(s string) error {
	return validateLabel(s, "instance")
}

func ValidateID(s string) error {
	return validateLabel(s, "id")
}

func ValidateTokenID(s string) error {
	if len(s) != 6 {
		return fmt.Errorf("%w: tokenId length %d must be 6", ErrInvalid, len(s))
	}
	for i := range len(s) {
		if !isAlnum(s[i]) {
			return fmt.Errorf("%w: tokenId invalid byte %q at index %d", ErrInvalid, s[i], i)
		}
	}
	return nil
}

func ValidatePolicyName(s string) error {
	return validateLabel(s, "name")
}

func ValidateProto(s string) error {
	if s != ProtoTCP && s != ProtoUDP {
		return fmt.Errorf("%w: invalid proto %q", ErrInvalid, s)
	}
	return nil
}

func ValidatePort(port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("%w: port %d must be 1..65535", ErrInvalid, port)
	}
	return nil
}

func ValidateIPFamily(s string) error {
	if s != IPFamilyV4 && s != IPFamilyV6 {
		return fmt.Errorf("%w: invalid ip family %q", ErrInvalid, s)
	}
	return nil
}

func parsePosDecimal(s string, lo, hi int) (int, bool) {
	if len(s) == 0 || len(s) > 5 || s[0] < '1' || s[0] > '9' {
		return 0, false
	}
	n := 0
	for i := range len(s) {
		b := s[i]
		if b < '0' || b > '9' {
			return 0, false
		}
		n = n*10 + int(b-'0')
	}
	if n < lo || n > hi {
		return 0, false
	}
	return n, true
}

func parseOctet(s string) (uint32, bool) {
	if s == "0" {
		return 0, true
	}
	if len(s) == 0 || len(s) > 3 || s[0] < '1' || s[0] > '9' {
		return 0, false
	}
	var n uint32
	for i := range len(s) {
		b := s[i]
		if b < '0' || b > '9' {
			return 0, false
		}
		n = n*10 + uint32(b-'0')
	}
	if n > 255 {
		return 0, false
	}
	return n, true
}

func parseHex16(s string) (uint64, bool) {
	if len(s) != 16 {
		return 0, false
	}
	var v uint64
	for i := range 16 {
		d, ok := hexVal(s[i])
		if !ok {
			return 0, false
		}
		v = (v << 4) | d
	}
	return v, true
}

func ValidateCIDRPrefixKey(ipFamily, prefixKey string) error {
	if err := ValidateIPFamily(ipFamily); err != nil {
		return err
	}
	addrStr, bitsStr, ok := strings.Cut(prefixKey, "_")
	if !ok || strings.IndexByte(bitsStr, '_') >= 0 {
		return fmt.Errorf("%w: invalid prefix key %q", ErrInvalid, prefixKey)
	}
	if ipFamily == IPFamilyV4 {
		bits, ok := parsePosDecimal(bitsStr, 1, 32)
		if !ok {
			return fmt.Errorf("%w: invalid IPv4 prefix length in %q", ErrInvalid, prefixKey)
		}
		a, b, c, d, ok := split4Sep(addrStr, ".")
		if !ok {
			return fmt.Errorf("%w: invalid IPv4 address in %q", ErrInvalid, prefixKey)
		}
		o0, ok0 := parseOctet(a)
		o1, ok1 := parseOctet(b)
		o2, ok2 := parseOctet(c)
		o3, ok3 := parseOctet(d)
		if !ok0 || !ok1 || !ok2 || !ok3 {
			return fmt.Errorf("%w: invalid IPv4 octet in %q", ErrInvalid, prefixKey)
		}
		addr := (o0 << 24) | (o1 << 16) | (o2 << 8) | o3
		if bits < 32 {
			hostMask := (uint32(1) << uint(32-bits)) - 1
			if (addr & hostMask) != 0 {
				return fmt.Errorf("%w: non-zero IPv4 host bits in %q", ErrInvalid, prefixKey)
			}
		}
		return nil
	}
	bits, ok := parsePosDecimal(bitsStr, 1, 128)
	if !ok {
		return fmt.Errorf("%w: invalid IPv6 prefix length in %q", ErrInvalid, prefixKey)
	}
	if len(addrStr) != 32 {
		return fmt.Errorf("%w: invalid IPv6 address length in %q", ErrInvalid, prefixKey)
	}
	hi, okHi := parseHex16(addrStr[:16])
	lo, okLo := parseHex16(addrStr[16:])
	if !okHi || !okLo {
		return fmt.Errorf("%w: invalid IPv6 hex address in %q", ErrInvalid, prefixKey)
	}
	var endHi, endLo uint64
	switch {
	case bits < 64:
		hiMask := (uint64(1) << uint(64-bits)) - 1
		if lo != 0 || (hi&hiMask) != 0 {
			return fmt.Errorf("%w: non-zero IPv6 host bits in %q", ErrInvalid, prefixKey)
		}
		endHi = hi | hiMask
		endLo = ^uint64(0)
	case bits == 64:
		if lo != 0 {
			return fmt.Errorf("%w: non-zero IPv6 host bits in %q", ErrInvalid, prefixKey)
		}
		endHi = hi
		endLo = ^uint64(0)
	case bits < 128:
		loMask := (uint64(1) << uint(128-bits)) - 1
		if (lo & loMask) != 0 {
			return fmt.Errorf("%w: non-zero IPv6 host bits in %q", ErrInvalid, prefixKey)
		}
		endHi = hi
		endLo = lo | loMask
	default:
		endHi = hi
		endLo = lo
	}
	if hi == 0 && lo <= ipv4MappedEndLo && (endHi > 0 || endLo >= ipv4MappedStartLo) {
		return fmt.Errorf("%w: IPv4-mapped IPv6 overlap in %q", ErrInvalid, prefixKey)
	}
	return nil
}

func split4Sep(s, sep string) (a, b, c, d string, ok bool) {
	a, rest, ok := strings.Cut(s, sep)
	if !ok {
		return "", "", "", "", false
	}
	b, rest, ok = strings.Cut(rest, sep)
	if !ok {
		return "", "", "", "", false
	}
	c, d, ok = strings.Cut(rest, sep)
	if !ok || strings.Contains(d, sep) {
		return "", "", "", "", false
	}
	return a, b, c, d, true
}

// QualifiedKind formats group and kind as <kind> when group is CoreGroup, or <kind>.<group> otherwise.
func QualifiedKind(group, kind string) (string, error) {
	if err := ValidateGroup(group); err != nil {
		return "", err
	}
	if err := ValidateKind(kind); err != nil {
		return "", err
	}
	if group == CoreGroup {
		return kind, nil
	}
	return kind + "." + group, nil
}

// ParseQualifiedKind splits a qualified kind into its group and kind.
func ParseQualifiedKind(s string) (group, kind string, err error) {
	kindPart, groupPart, ok := strings.Cut(s, ".")
	if !ok {
		if err := ValidateKind(s); err != nil {
			return "", "", err
		}
		return CoreGroup, s, nil
	}
	if err := ValidateKind(kindPart); err != nil {
		return "", "", err
	}
	elems, err := validateSubdomain(groupPart, "group")
	if err != nil {
		return "", "", err
	}
	if elems < 2 {
		return "", "", fmt.Errorf("%w: qualified kind group %q must contain a dot", ErrInvalid, groupPart)
	}
	return groupPart, kindPart, nil
}
