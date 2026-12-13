package hostport

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

const (
	DefaultHostIP       = "127.0.0.1"
	HostPortsPrefix     = "/sys/host-ports/"
	MaxHostPortsPerUnit = 16
	MaxContainerPorts   = 32
	MaxRecordBytes      = 16384

	maxUnitUIDLen = 128
	maxSafeInt    = (int64(1) << 53) - 1
)

var (
	ipv4Loopback     = netip.AddrFrom4([4]byte{127, 0, 0, 1})
	ipv4Broadcast    = netip.AddrFrom4([4]byte{255, 255, 255, 255})
	ipv4MappedPrefix = netip.MustParsePrefix("::ffff:0:0/96")

	ErrHostPortConflict   = errors.New("hostport: host port conflict")
	ErrHostPortNotAllowed = errors.New("hostport: host port not allowed")
	ErrListenPortOverlap  = errors.New("hostport: allowed range overlaps node listen port")
	ErrCrossNodeTarget    = errors.New("hostport: target unitIP outside local subnets")
	ErrInvalidHostIP      = errors.New("hostport: invalid host IP")
	ErrHostIPNotLocal     = errors.New("hostport: host IP is not assigned to a local interface")
	ErrInvalidPort        = errors.New("hostport: invalid port")
	ErrInvalidProtocol    = errors.New("hostport: invalid protocol")
	ErrInvalidKey         = errors.New("hostport: invalid key")
	ErrInvalidInput       = errors.New("hostport: invalid input")
	ErrCorruptRecord      = errors.New("hostport: corrupt record")
	ErrMissingRecord      = errors.New("hostport: missing current record")
	ErrTooManyBindings    = errors.New("hostport: too many bindings")
	ErrFamilyMismatch     = errors.New("hostport: address family mismatch")
	ErrConflict           = errors.New("hostport: store transaction conflict")
)

type Protocol string

const (
	ProtocolTCP Protocol = "tcp"
	ProtocolUDP Protocol = "udp"
)

func ValidateProtocol(p Protocol) error {
	switch p {
	case ProtocolTCP, ProtocolUDP:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidProtocol, p)
	}
}

type AllowedRange struct {
	Min       uint16
	Max       uint16
	Protocols []Protocol
}

func (r AllowedRange) Validate() error {
	if r.Min == 0 || r.Max == 0 || r.Min > r.Max {
		return fmt.Errorf("%w: %w: range [%d, %d] must satisfy 1 <= min <= max <= 65535", ErrInvalidInput, ErrInvalidPort, r.Min, r.Max)
	}
	var seenTCP, seenUDP bool
	for _, p := range r.Protocols {
		if err := ValidateProtocol(p); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
		if p == ProtocolTCP {
			if seenTCP {
				return fmt.Errorf("%w: duplicate protocol %q", ErrInvalidInput, p)
			}
			seenTCP = true
		} else {
			if seenUDP {
				return fmt.Errorf("%w: duplicate protocol %q", ErrInvalidInput, p)
			}
			seenUDP = true
		}
	}
	return nil
}

func (r AllowedRange) Allows(proto Protocol, port uint16) bool {
	if r.Validate() != nil || ValidateProtocol(proto) != nil {
		return false
	}
	if port < r.Min || port > r.Max {
		return false
	}
	if len(r.Protocols) == 0 {
		return true
	}
	return slices.Contains(r.Protocols, proto)
}

// AllowedRanges maps range names to permitted host port ranges; nil or empty denies all host ports fail-closed.
type AllowedRanges map[string]AllowedRange

func (r AllowedRanges) Validate() error {
	names := make([]string, 0, len(r))
	for name := range r {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if err := keyspace.ValidateTenant(name); err != nil {
			return fmt.Errorf("%w: invalid allowedRanges key %q", ErrInvalidInput, name)
		}
		if err := r[name].Validate(); err != nil {
			return fmt.Errorf("allowedRanges[%q]: %w", name, err)
		}
	}
	return nil
}

func (r AllowedRanges) Allows(proto Protocol, port uint16) bool {
	if ValidateProtocol(proto) != nil || port == 0 || r.Validate() != nil {
		return false
	}
	for _, rng := range r {
		if rng.Allows(proto, port) {
			return true
		}
	}
	return false
}

type ListenPort struct {
	Name  string
	Proto Protocol
	Port  uint16
}

func (p ListenPort) Validate() error {
	if err := ValidateProtocol(p.Proto); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	if p.Port == 0 {
		return fmt.Errorf("%w: %w: listen port must be 1..65535", ErrInvalidInput, ErrInvalidPort)
	}
	return nil
}

func ParseListenAddr(name string, proto Protocol, addr string) (ListenPort, error) {
	if err := ValidateProtocol(proto); err != nil {
		return ListenPort{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return ListenPort{}, fmt.Errorf("%w: listen address %q: %v", ErrInvalidInput, addr, err)
	}
	port, err := parseStrictPort(portStr)
	if err != nil {
		return ListenPort{}, fmt.Errorf("%w: listen address %q: %w", ErrInvalidInput, addr, err)
	}
	return ListenPort{Name: name, Proto: proto, Port: port}, nil
}

func (r AllowedRanges) ValidateNoListenOverlap(listeners []ListenPort) error {
	if err := r.Validate(); err != nil {
		return err
	}
	for i, lp := range listeners {
		if err := lp.Validate(); err != nil {
			if lp.Name != "" {
				return fmt.Errorf("listener %q: %w", lp.Name, err)
			}
			return fmt.Errorf("listeners[%d]: %w", i, err)
		}
	}
	if len(r) == 0 || len(listeners) == 0 {
		return nil
	}
	names := make([]string, 0, len(r))
	for name := range r {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		rng := r[name]
		for _, lp := range listeners {
			if rng.Allows(lp.Proto, lp.Port) {
				if lp.Name != "" {
					return fmt.Errorf("%w: allowedRanges[%q] (%d..%d) overlaps %s (%s/%d)", ErrListenPortOverlap, name, rng.Min, rng.Max, lp.Name, lp.Proto, lp.Port)
				}
				return fmt.Errorf("%w: allowedRanges[%q] (%d..%d) overlaps %s/%d", ErrListenPortOverlap, name, rng.Min, rng.Max, lp.Proto, lp.Port)
			}
		}
	}
	return nil
}

type Key struct {
	Node  string
	Proto Protocol
	Port  uint16
}

func validateNodeLabel(node string) error {
	if err := keyspace.ValidateTenant(node); err != nil {
		return fmt.Errorf("invalid node label %q", node)
	}
	return nil
}

func (k Key) Encode() (string, error) {
	if err := validateNodeLabel(k.Node); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidKey, err)
	}
	if err := ValidateProtocol(k.Proto); err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidKey, err)
	}
	if k.Port == 0 {
		return "", fmt.Errorf("%w: %w: port must be 1..65535", ErrInvalidKey, ErrInvalidPort)
	}
	return HostPortsPrefix + k.Node + "/" + string(k.Proto) + "/" + strconv.FormatUint(uint64(k.Port), 10), nil
}

func ParseKey(raw string) (Key, error) {
	rem, ok := strings.CutPrefix(raw, HostPortsPrefix)
	if !ok {
		return Key{}, fmt.Errorf("%w: key %q missing prefix %q", ErrInvalidKey, raw, HostPortsPrefix)
	}
	node, rest, ok := strings.Cut(rem, "/")
	if !ok {
		return Key{}, fmt.Errorf("%w: key %q missing protocol segment", ErrInvalidKey, raw)
	}
	protoStr, portStr, ok := strings.Cut(rest, "/")
	if !ok || strings.Contains(portStr, "/") {
		return Key{}, fmt.Errorf("%w: key %q must have format %s<node>/<proto>/<port>", ErrInvalidKey, raw, HostPortsPrefix)
	}
	if err := validateNodeLabel(node); err != nil {
		return Key{}, fmt.Errorf("%w: %v", ErrInvalidKey, err)
	}
	proto := Protocol(protoStr)
	if err := ValidateProtocol(proto); err != nil {
		return Key{}, fmt.Errorf("%w: %w", ErrInvalidKey, err)
	}
	port, err := parseStrictPort(portStr)
	if err != nil {
		return Key{}, fmt.Errorf("%w: %w", ErrInvalidKey, err)
	}
	return Key{Node: node, Proto: proto, Port: port}, nil
}

func parseStrictPort(s string) (uint16, error) {
	if len(s) == 0 || len(s) > 5 || s[0] < '1' || s[0] > '9' {
		return 0, fmt.Errorf("%w: %q must be decimal 1..65535 without leading zeros", ErrInvalidPort, s)
	}
	for i := 1; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("%w: %q contains non-digit byte", ErrInvalidPort, s)
		}
	}
	v, err := strconv.ParseUint(s, 10, 16)
	if err != nil || v == 0 {
		return 0, fmt.Errorf("%w: %q out of range 1..65535", ErrInvalidPort, s)
	}
	return uint16(v), nil
}

type PortSpec struct {
	Name          string
	ContainerPort int
	Protocol      Protocol
	HostPort      int
	HostIP        string
}

type Binding struct {
	Tenant         string
	Unit           string
	UnitUID        string
	PlacementEpoch int64
	ContainerPort  uint16
}

type Record struct {
	Bindings map[string]Binding
}

type RecordEntry struct {
	Exists bool
	ModRev store.Rev
	Record Record
}

type BindingRequest struct {
	Node           string
	Proto          Protocol
	HostPort       uint16
	HostIP         string
	UnitUID        string
	PlacementEpoch int64
	ContainerPort  uint16
}

type HostPortBinding struct {
	Tenant        string
	UnitIP        netip.Addr
	HostIP        netip.Addr
	HostPort      uint16
	ContainerPort uint16
	Protocol      Protocol
}

func validateUnitUID(uid string) error {
	if len(uid) < 1 || len(uid) > maxUnitUIDLen {
		return fmt.Errorf("%w: unitUID byte length %d must be 1..%d", ErrInvalidInput, len(uid), maxUnitUIDLen)
	}
	if !utf8.ValidString(uid) {
		return fmt.Errorf("%w: unitUID is not valid UTF-8", ErrInvalidInput)
	}
	for i := range len(uid) {
		if uid[i] <= 0x20 || uid[i] == 0x7f {
			return fmt.Errorf("%w: unitUID contains invalid byte 0x%02x", ErrInvalidInput, uid[i])
		}
	}
	return nil
}

func validatePlacementEpoch(epoch int64) error {
	if epoch < 0 || epoch > maxSafeInt {
		return fmt.Errorf("%w: placementEpoch %d out of range [0, %d]", ErrInvalidInput, epoch, maxSafeInt)
	}
	return nil
}

func validateBinding(b Binding) error {
	if err := keyspace.ValidateTenant(b.Tenant); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if err := keyspace.ValidateName(b.Unit); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if err := validateUnitUID(b.UnitUID); err != nil {
		return err
	}
	if err := validatePlacementEpoch(b.PlacementEpoch); err != nil {
		return err
	}
	if b.ContainerPort == 0 {
		return fmt.Errorf("%w: containerPort must be 1..65535", ErrInvalidPort)
	}
	return nil
}

func checkHostIPAddr(addr netip.Addr) error {
	if !addr.IsValid() {
		return fmt.Errorf("%w: empty address", ErrInvalidHostIP)
	}
	if addr.Zone() != "" {
		return fmt.Errorf("%w: zone is not allowed in %q", ErrInvalidHostIP, addr)
	}
	if addr.Is4In6() {
		return fmt.Errorf("%w: IPv4-mapped IPv6 address %q is not allowed", ErrInvalidHostIP, addr)
	}
	if addr.IsMulticast() || addr.IsLinkLocalMulticast() || addr.IsInterfaceLocalMulticast() {
		return fmt.Errorf("%w: multicast address %q is not allowed", ErrInvalidHostIP, addr)
	}
	if addr.IsLinkLocalUnicast() {
		return fmt.Errorf("%w: link-local address %q is not allowed", ErrInvalidHostIP, addr)
	}
	if addr.Is6() && addr.IsLoopback() {
		return fmt.Errorf("%w: IPv6 loopback %q is not allowed", ErrInvalidHostIP, addr)
	}
	if addr.Is4() {
		// Only 127.0.0.1 is treated as IPv4 loopback hostIP; other 127.0.0.0/8 addresses are rejected fail-closed.
		if addr.IsLoopback() && addr != ipv4Loopback {
			return fmt.Errorf("%w: non-127.0.0.1 IPv4 loopback %q is not allowed", ErrInvalidHostIP, addr)
		}
		if addr.As4()[0] == 0 && !addr.IsUnspecified() {
			return fmt.Errorf("%w: reserved address %q is not allowed", ErrInvalidHostIP, addr)
		}
		if addr == ipv4Broadcast {
			return fmt.Errorf("%w: broadcast address %q is not allowed", ErrInvalidHostIP, addr)
		}
	}
	return nil
}

func checkUnitIPAddr(addr netip.Addr) error {
	if !addr.IsValid() {
		return fmt.Errorf("%w: empty unitIP", ErrInvalidInput)
	}
	if addr.Zone() != "" || addr.Is4In6() || addr.IsUnspecified() || addr.IsLoopback() ||
		addr.IsMulticast() || addr.IsLinkLocalMulticast() || addr.IsInterfaceLocalMulticast() ||
		addr.IsLinkLocalUnicast() {
		return fmt.Errorf("%w: invalid unitIP %q", ErrInvalidInput, addr)
	}
	if addr.Is4() && (addr.As4()[0] == 0 || addr == ipv4Broadcast) {
		return fmt.Errorf("%w: invalid unitIP %q", ErrInvalidInput, addr)
	}
	return nil
}

func ValidateHostIP(raw string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("%w: %q: %v", ErrInvalidHostIP, raw, err)
	}
	if addr.Zone() != "" {
		return netip.Addr{}, fmt.Errorf("%w: zone is not allowed in %q", ErrInvalidHostIP, raw)
	}
	if addr.String() != raw {
		return netip.Addr{}, fmt.Errorf("%w: %q is not canonical (want %q)", ErrInvalidHostIP, raw, addr.String())
	}
	if err := checkHostIPAddr(addr); err != nil {
		return netip.Addr{}, err
	}
	return addr, nil
}

func Conflicts(a, b netip.Addr) bool {
	if !a.IsValid() || !b.IsValid() || a.Is4In6() || b.Is4In6() || a.Zone() != "" || b.Zone() != "" {
		return false
	}
	if a.Is4() != b.Is4() {
		return false
	}
	return a == b || a.IsUnspecified() || b.IsUnspecified()
}

type portKey struct {
	proto Protocol
	port  uint16
}

func normalizeHostIP(raw string) (string, netip.Addr, error) {
	if raw == "" {
		raw = DefaultHostIP
	}
	addr, err := ValidateHostIP(raw)
	if err != nil {
		return "", netip.Addr{}, err
	}
	return raw, addr, nil
}

func ValidateUnitPorts(ports []PortSpec) error {
	hostPortCount := 0
	seen := make(map[portKey][]netip.Addr)
	for _, p := range ports {
		if p.Name != "" {
			if err := keyspace.ValidateTenant(p.Name); err != nil {
				return fmt.Errorf("%w: invalid port name %q", ErrInvalidInput, p.Name)
			}
		}
		if err := ValidateProtocol(p.Protocol); err != nil {
			return err
		}
		if p.ContainerPort < 1 || p.ContainerPort > 65535 {
			return fmt.Errorf("%w: containerPort %d must be 1..65535", ErrInvalidPort, p.ContainerPort)
		}
		if p.HostPort < 0 || p.HostPort > 65535 {
			return fmt.Errorf("%w: hostPort %d must be 0..65535", ErrInvalidPort, p.HostPort)
		}
		if p.HostPort == 0 {
			if p.HostIP != "" {
				return fmt.Errorf("%w: %w: hostIP %q requires hostPort", ErrInvalidInput, ErrInvalidHostIP, p.HostIP)
			}
			continue
		}
		hostPortCount++
		if hostPortCount > MaxHostPortsPerUnit {
			return fmt.Errorf("%w: unit declares more than %d host ports", ErrTooManyBindings, MaxHostPortsPerUnit)
		}
		_, addr, err := normalizeHostIP(p.HostIP)
		if err != nil {
			return err
		}
		pk := portKey{proto: p.Protocol, port: uint16(p.HostPort)}
		for _, prev := range seen[pk] {
			if Conflicts(prev, addr) {
				return fmt.Errorf("%w: %s/%d hostIP %s conflicts with %s", ErrHostPortConflict, p.Protocol, p.HostPort, addr, prev)
			}
		}
		seen[pk] = append(seen[pk], addr)
	}
	return nil
}

func ExtractRequests(node, unitUID string, placementEpoch int64, ports []PortSpec) ([]BindingRequest, error) {
	if err := validateNodeLabel(node); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidKey, err)
	}
	if err := validateUnitUID(unitUID); err != nil {
		return nil, err
	}
	if err := validatePlacementEpoch(placementEpoch); err != nil {
		return nil, err
	}
	if err := ValidateUnitPorts(ports); err != nil {
		return nil, err
	}
	var reqs []BindingRequest
	for _, p := range ports {
		if p.HostPort == 0 {
			continue
		}
		hostIP := p.HostIP
		if hostIP == "" {
			hostIP = DefaultHostIP
		}
		reqs = append(reqs, BindingRequest{
			Node:           node,
			Proto:          p.Protocol,
			HostPort:       uint16(p.HostPort),
			HostIP:         hostIP,
			UnitUID:        unitUID,
			PlacementEpoch: placementEpoch,
			ContainerPort:  uint16(p.ContainerPort),
		})
	}
	slices.SortFunc(reqs, func(a, b BindingRequest) int {
		if c := cmp.Compare(a.Proto, b.Proto); c != 0 {
			return c
		}
		if c := cmp.Compare(a.HostPort, b.HostPort); c != 0 {
			return c
		}
		return cmp.Compare(a.HostIP, b.HostIP)
	})
	return reqs, nil
}

func validatePrefix(pfx netip.Prefix, label string) error {
	if !pfx.IsValid() || pfx.Addr().Is4In6() || pfx.Addr().Zone() != "" || pfx.Bits() == 0 || pfx != pfx.Masked() {
		return fmt.Errorf("%w: invalid %s %q", ErrInvalidInput, label, pfx)
	}
	if pfx.Addr().Is6() && pfx.Overlaps(ipv4MappedPrefix) {
		return fmt.Errorf("%w: %s %q overlaps IPv4-mapped IPv6 range", ErrInvalidInput, label, pfx)
	}
	return nil
}

func ValidateDeployable(
	bindings []HostPortBinding,
	tenantCIDRs []netip.Prefix,
	localSubnets map[string][]netip.Prefix,
	allowedRanges AllowedRanges,
	localAddrs []netip.Addr,
) error {
	for _, pfx := range tenantCIDRs {
		if err := validatePrefix(pfx, "tenant CIDR"); err != nil {
			return err
		}
	}
	subnetTenants := make([]string, 0, len(localSubnets))
	for t := range localSubnets {
		subnetTenants = append(subnetTenants, t)
	}
	slices.Sort(subnetTenants)
	for _, t := range subnetTenants {
		if err := keyspace.ValidateTenant(t); err != nil {
			return fmt.Errorf("%w: invalid localSubnets tenant %q", ErrInvalidInput, t)
		}
		for _, pfx := range localSubnets[t] {
			if err := validatePrefix(pfx, "local subnet"); err != nil {
				return err
			}
		}
	}
	if err := allowedRanges.Validate(); err != nil {
		return err
	}
	localSet := make(map[netip.Addr]struct{}, len(localAddrs))
	for _, addr := range localAddrs {
		if !addr.IsValid() || addr.Zone() != "" || addr.Is4In6() {
			return fmt.Errorf("%w: invalid local address %q", ErrInvalidInput, addr)
		}
		localSet[addr] = struct{}{}
	}
	seen := make(map[portKey][]netip.Addr)
	for _, b := range bindings {
		if err := keyspace.ValidateTenant(b.Tenant); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
		if err := ValidateProtocol(b.Protocol); err != nil {
			return err
		}
		if b.HostPort == 0 {
			return fmt.Errorf("%w: hostPort must be 1..65535", ErrInvalidPort)
		}
		if b.ContainerPort == 0 {
			return fmt.Errorf("%w: containerPort must be 1..65535", ErrInvalidPort)
		}
		if err := checkHostIPAddr(b.HostIP); err != nil {
			return err
		}
		if err := checkUnitIPAddr(b.UnitIP); err != nil {
			return err
		}
		if b.HostIP.Is4() != b.UnitIP.Is4() {
			return fmt.Errorf("%w: hostIP %s and unitIP %s must share address family", ErrFamilyMismatch, b.HostIP, b.UnitIP)
		}
		if !allowedRanges.Allows(b.Protocol, b.HostPort) {
			return fmt.Errorf("%w: %s/%d", ErrHostPortNotAllowed, b.Protocol, b.HostPort)
		}
		// Wildcard 0.0.0.0 / :: is allowed because nftables excludes tenant CIDRs explicitly.
		if !b.HostIP.IsUnspecified() {
			for _, pfx := range tenantCIDRs {
				if pfx.Contains(b.HostIP) {
					return fmt.Errorf("%w: hostIP %s falls inside tenant CIDR %s", ErrInvalidHostIP, b.HostIP, pfx)
				}
			}
		}
		inLocal := false
		for _, pfx := range localSubnets[b.Tenant] {
			if pfx.Contains(b.UnitIP) {
				inLocal = true
				break
			}
		}
		if !inLocal {
			return fmt.Errorf("%w: tenant %q unitIP %s is not in localSubnets", ErrCrossNodeTarget, b.Tenant, b.UnitIP)
		}
		pk := portKey{proto: b.Protocol, port: b.HostPort}
		for _, prev := range seen[pk] {
			if Conflicts(prev, b.HostIP) {
				return fmt.Errorf("%w: %s/%d hostIP %s conflicts with %s", ErrHostPortConflict, b.Protocol, b.HostPort, b.HostIP, prev)
			}
		}
		if len(seen[pk]) >= MaxHostPortsPerUnit {
			return fmt.Errorf("%w: %s/%d exceeds %d bindings", ErrTooManyBindings, b.Protocol, b.HostPort, MaxHostPortsPerUnit)
		}
		if !b.HostIP.IsUnspecified() {
			if _, ok := localSet[b.HostIP]; !ok {
				return fmt.Errorf("%w: hostIP %s is not assigned to a local interface", ErrHostIPNotLocal, b.HostIP)
			}
		}
		seen[pk] = append(seen[pk], b.HostIP)
	}
	return nil
}
