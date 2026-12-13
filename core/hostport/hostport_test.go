package hostport_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/hostport"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
)

func TestDefaultsAndAllowedRanges(t *testing.T) {
	if hostport.DefaultHostIP != "127.0.0.1" {
		t.Fatalf("DefaultHostIP = %q, want %q", hostport.DefaultHostIP, "127.0.0.1")
	}
	if hostport.HostPortsPrefix != "/sys/host-ports/" {
		t.Fatalf("HostPortsPrefix = %q, want %q", hostport.HostPortsPrefix, "/sys/host-ports/")
	}
	if hostport.MaxHostPortsPerUnit != 16 {
		t.Fatalf("MaxHostPortsPerUnit = %d, want 16", hostport.MaxHostPortsPerUnit)
	}
	if hostport.MaxContainerPorts != 32 {
		t.Fatalf("MaxContainerPorts = %d, want 32", hostport.MaxContainerPorts)
	}
	if hostport.MaxRecordBytes != 16384 {
		t.Fatalf("MaxRecordBytes = %d, want 16384", hostport.MaxRecordBytes)
	}

	var nilRanges hostport.AllowedRanges
	if err := nilRanges.Validate(); err != nil {
		t.Fatalf("nil AllowedRanges.Validate() error: %v", err)
	}
	if nilRanges.Allows(hostport.ProtocolTCP, 8080) || nilRanges.Allows(hostport.ProtocolUDP, 8080) {
		t.Fatalf("nil AllowedRanges must deny all host ports fail-closed")
	}
	emptyRanges := hostport.AllowedRanges{}
	if err := emptyRanges.Validate(); err != nil {
		t.Fatalf("empty AllowedRanges.Validate() error: %v", err)
	}
	if emptyRanges.Allows(hostport.ProtocolTCP, 8080) {
		t.Fatalf("empty AllowedRanges must deny all host ports fail-closed")
	}

	ranges := hostport.AllowedRanges{
		"edge-tcp": {Min: 8000, Max: 8099, Protocols: []hostport.Protocol{hostport.ProtocolTCP}},
		"quic":     {Min: 8443, Max: 8443, Protocols: []hostport.Protocol{hostport.ProtocolUDP}},
		"both":     {Min: 9000, Max: 9010},
	}
	if err := ranges.Validate(); err != nil {
		t.Fatalf("valid AllowedRanges.Validate() error: %v", err)
	}
	if !ranges.Allows(hostport.ProtocolTCP, 8000) || !ranges.Allows(hostport.ProtocolTCP, 8099) {
		t.Fatalf("edge-tcp should allow TCP 8000 and 8099")
	}
	if ranges.Allows(hostport.ProtocolUDP, 8080) || ranges.Allows(hostport.ProtocolTCP, 7999) || ranges.Allows(hostport.ProtocolTCP, 8100) {
		t.Fatalf("edge-tcp should deny UDP 8080 and out-of-range TCP")
	}
	if !ranges.Allows(hostport.ProtocolUDP, 8443) || ranges.Allows(hostport.ProtocolTCP, 8443) {
		t.Fatalf("quic should allow only UDP 8443")
	}
	if !ranges.Allows(hostport.ProtocolTCP, 9005) || !ranges.Allows(hostport.ProtocolUDP, 9005) {
		t.Fatalf("omitted protocols should allow both TCP and UDP")
	}
	if ranges.Allows("sctp", 9005) || ranges.Allows(hostport.ProtocolTCP, 0) {
		t.Fatalf("invalid protocol or port 0 must be denied")
	}

	badRanges := []struct {
		name   string
		ranges hostport.AllowedRanges
		want   error
	}{
		{"empty key", hostport.AllowedRanges{"": {Min: 80, Max: 80}}, hostport.ErrInvalidInput},
		{"uppercase key", hostport.AllowedRanges{"Web": {Min: 80, Max: 80}}, hostport.ErrInvalidInput},
		{"dot key", hostport.AllowedRanges{"web.1": {Min: 80, Max: 80}}, hostport.ErrInvalidInput},
		{"64-byte key", hostport.AllowedRanges{strings.Repeat("a", 64): {Min: 80, Max: 80}}, hostport.ErrInvalidInput},
		{"zero min", hostport.AllowedRanges{"bad": {Min: 0, Max: 80}}, hostport.ErrInvalidPort},
		{"zero max", hostport.AllowedRanges{"bad": {Min: 80, Max: 0}}, hostport.ErrInvalidPort},
		{"min > max", hostport.AllowedRanges{"bad": {Min: 90, Max: 80}}, hostport.ErrInvalidPort},
		{"bad proto", hostport.AllowedRanges{"bad": {Min: 80, Max: 90, Protocols: []hostport.Protocol{"sctp"}}}, hostport.ErrInvalidProtocol},
		{"dup proto", hostport.AllowedRanges{"bad": {Min: 80, Max: 90, Protocols: []hostport.Protocol{hostport.ProtocolTCP, hostport.ProtocolTCP}}}, hostport.ErrInvalidInput},
	}
	for _, tc := range badRanges {
		if err := tc.ranges.Validate(); !errors.Is(err, tc.want) {
			t.Fatalf("AllowedRanges(%s).Validate() err = %v, want %v", tc.name, err, tc.want)
		}
		if tc.ranges.Allows(hostport.ProtocolTCP, 80) {
			t.Fatalf("invalid AllowedRanges(%s) must deny Allows fail-closed", tc.name)
		}
	}
}

func TestKeyEncodeAndParse(t *testing.T) {
	label63 := strings.Repeat("a", 63)
	label64 := strings.Repeat("a", 64)

	valid := []struct {
		key hostport.Key
		raw string
	}{
		{hostport.Key{Node: "n1", Proto: hostport.ProtocolTCP, Port: 1}, "/sys/host-ports/n1/tcp/1"},
		{hostport.Key{Node: "worker-01", Proto: hostport.ProtocolUDP, Port: 8080}, "/sys/host-ports/worker-01/udp/8080"},
		{hostport.Key{Node: label63, Proto: hostport.ProtocolTCP, Port: 65535}, "/sys/host-ports/" + label63 + "/tcp/65535"},
	}
	for _, tc := range valid {
		got, err := tc.key.Encode()
		if err != nil {
			t.Fatalf("Encode(%+v) error: %v", tc.key, err)
		}
		if got != tc.raw {
			t.Fatalf("Encode(%+v) = %q, want %q", tc.key, got, tc.raw)
		}
		parsed, err := hostport.ParseKey(tc.raw)
		if err != nil {
			t.Fatalf("ParseKey(%q) error: %v", tc.raw, err)
		}
		if parsed != tc.key {
			t.Fatalf("ParseKey(%q) = %+v, want %+v", tc.raw, parsed, tc.key)
		}
	}

	badEncode := []struct {
		key  hostport.Key
		want error
	}{
		{hostport.Key{Node: "", Proto: hostport.ProtocolTCP, Port: 80}, hostport.ErrInvalidKey},
		{hostport.Key{Node: "Node1", Proto: hostport.ProtocolTCP, Port: 80}, hostport.ErrInvalidKey},
		{hostport.Key{Node: "node.1", Proto: hostport.ProtocolTCP, Port: 80}, hostport.ErrInvalidKey},
		{hostport.Key{Node: "-node", Proto: hostport.ProtocolTCP, Port: 80}, hostport.ErrInvalidKey},
		{hostport.Key{Node: "node-", Proto: hostport.ProtocolTCP, Port: 80}, hostport.ErrInvalidKey},
		{hostport.Key{Node: label64, Proto: hostport.ProtocolTCP, Port: 80}, hostport.ErrInvalidKey},
		{hostport.Key{Node: "node1", Proto: "sctp", Port: 80}, hostport.ErrInvalidProtocol},
		{hostport.Key{Node: "node1", Proto: "", Port: 80}, hostport.ErrInvalidProtocol},
		{hostport.Key{Node: "node1", Proto: hostport.ProtocolTCP, Port: 0}, hostport.ErrInvalidPort},
	}
	for _, tc := range badEncode {
		_, err := tc.key.Encode()
		if !errors.Is(err, hostport.ErrInvalidKey) || !errors.Is(err, tc.want) {
			t.Fatalf("Encode(%+v) err = %v, want ErrInvalidKey + %v", tc.key, err, tc.want)
		}
	}

	badParse := []string{
		"",
		"/sys/host-ports",
		"/sys/host-ports/",
		"/sys/host-ports/node1",
		"/sys/host-ports/node1/tcp",
		"/sys/host-ports/node1/tcp/",
		"/sys/host-ports/node1/tcp/80/",
		"/sys/host-ports/node1/tcp/80/extra",
		"/sys/host-ports/node1/tcp/0",
		"/sys/host-ports/node1/tcp/080",
		"/sys/host-ports/node1/tcp/+80",
		"/sys/host-ports/node1/tcp/-1",
		"/sys/host-ports/node1/tcp/65536",
		"/sys/host-ports/node1/tcp/999999",
		"/sys/host-ports/node1/sctp/80",
		"/sys/host-ports/node1/TCP/80",
		"/sys/host-ports/node.fqdn/tcp/80",
		"/sys/host-ports/Node1/tcp/80",
		"/sys/host-ports/" + label64 + "/tcp/80",
		"/sys/other/node1/tcp/80",
	}
	for _, raw := range badParse {
		if _, err := hostport.ParseKey(raw); !errors.Is(err, hostport.ErrInvalidKey) {
			t.Fatalf("ParseKey(%q) err = %v, want ErrInvalidKey", raw, err)
		}
	}
}

func TestValidateHostIP(t *testing.T) {
	allowed := []string{
		"127.0.0.1",
		"0.0.0.0",
		"::",
		"10.0.0.5",
		"192.0.2.10",
		"203.0.113.42",
		"fd00::1",
		"fd00::",
		"::2",
		"2001:db8::1",
		"2001:db8:0:1:2:3:4:5",
		"2001:db8:1:2:3:4:5:6",
	}
	for _, raw := range allowed {
		addr, err := hostport.ValidateHostIP(raw)
		if err != nil {
			t.Fatalf("ValidateHostIP(%q) unexpected error: %v", raw, err)
		}
		if addr.String() != raw {
			t.Fatalf("ValidateHostIP(%q) = %q", raw, addr.String())
		}
	}

	rejected := []string{
		"",
		"not-an-ip",
		"::1",
		"0:0:0:0:0:0:0:1",
		"127.0.0.2",
		"127.255.255.254",
		"0.1.2.3",
		"255.255.255.255",
		"::ffff:127.0.0.1",
		"::ffff:192.0.2.1",
		"::ffff:0.0.0.0",
		"::ffff:7f00:1",
		"224.0.0.1",
		"239.255.255.250",
		"ff02::1",
		"ff01::1",
		"ff0e::1",
		"169.254.1.1",
		"fe80::1",
		"fe80::1%eth0",
		"fd00::1%eth0",
		"FD00::1",
		"fd00:0000::1",
		"2001:db8:0:0::1",
		"2001:db8::1:2:3:4:5",
		"0.0.0.00",
		"192.0.2.01",
		" 127.0.0.1",
		"127.0.0.1 ",
	}
	for _, raw := range rejected {
		if _, err := hostport.ValidateHostIP(raw); !errors.Is(err, hostport.ErrInvalidHostIP) {
			t.Fatalf("ValidateHostIP(%q) err = %v, want ErrInvalidHostIP", raw, err)
		}
	}
}

func TestConflicts(t *testing.T) {
	must := netip.MustParseAddr
	cases := []struct {
		a, b netip.Addr
		want bool
	}{
		{must("0.0.0.0"), must("127.0.0.1"), true},
		{must("127.0.0.1"), must("0.0.0.0"), true},
		{must("0.0.0.0"), must("0.0.0.0"), true},
		{must("127.0.0.1"), must("127.0.0.1"), true},
		{must("127.0.0.1"), must("192.0.2.1"), false},
		{must("::"), must("fd00::1"), true},
		{must("fd00::1"), must("::"), true},
		{must("::"), must("::"), true},
		{must("fd00::1"), must("fd00::1"), true},
		{must("fd00::1"), must("fd00::2"), false},
		{must("0.0.0.0"), must("::"), false},
		{must("::"), must("0.0.0.0"), false},
		{must("127.0.0.1"), must("fd00::1"), false},
		{netip.Addr{}, must("0.0.0.0"), false},
		{must("::ffff:127.0.0.1"), must("::"), false},
	}
	for _, tc := range cases {
		if got := hostport.Conflicts(tc.a, tc.b); got != tc.want {
			t.Fatalf("Conflicts(%s, %s) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCodecRoundTripAndCanonicalRejection(t *testing.T) {
	rec := hostport.Record{
		Bindings: map[string]hostport.Binding{
			"fd00::1": {
				Tenant:         "beta",
				Unit:           "api.v1",
				UnitUID:        "uid-beta-1",
				PlacementEpoch: 9007199254740991,
				ContainerPort:  8443,
			},
			"127.0.0.1": {
				Tenant:         "alpha",
				Unit:           "web",
				UnitUID:        "uid-alpha-1",
				PlacementEpoch: 0,
				ContainerPort:  8080,
			},
		},
	}
	raw, err := hostport.EncodeRecord(rec)
	if err != nil {
		t.Fatalf("EncodeRecord error: %v", err)
	}
	wantRaw := `{"$lkal":"0.1","bindings":{"127.0.0.1":{"containerPort":8080,"placementEpoch":0,"tenant":"alpha","unit":"web","unitUID":"uid-alpha-1"},"fd00::1":{"containerPort":8443,"placementEpoch":9007199254740991,"tenant":"beta","unit":"api.v1","unitUID":"uid-beta-1"}}}`
	if string(raw) != wantRaw {
		t.Fatalf("EncodeRecord = %s\nwant         = %s", raw, wantRaw)
	}
	decoded, err := hostport.DecodeRecord(raw)
	if err != nil {
		t.Fatalf("DecodeRecord error: %v", err)
	}
	if !maps.Equal(decoded.Bindings, rec.Bindings) {
		t.Fatalf("DecodeRecord mismatch: got %+v, want %+v", decoded.Bindings, rec.Bindings)
	}

	dualWildcard := hostport.Record{
		Bindings: map[string]hostport.Binding{
			"0.0.0.0": {Tenant: "alpha", Unit: "web", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
			"::":      {Tenant: "beta", Unit: "web", UnitUID: "u2", PlacementEpoch: 2, ContainerPort: 80},
		},
	}
	dwRaw, err := hostport.EncodeRecord(dualWildcard)
	if err != nil {
		t.Fatalf("EncodeRecord dual wildcard error: %v", err)
	}
	if _, err := hostport.DecodeRecord(dwRaw); err != nil {
		t.Fatalf("DecodeRecord dual wildcard error: %v", err)
	}

	corruptCases := []struct {
		name string
		raw  []byte
	}{
		{"empty", nil},
		{"too large", bytes.Repeat([]byte("a"), hostport.MaxRecordBytes+1)},
		{"extra whitespace", []byte(strings.Replace(wantRaw, ":", ": ", 1))},
		{"trailing newline", append(append([]byte(nil), raw...), '\n')},
		{"unsorted binding keys", []byte(`{"$lkal":"0.1","bindings":{"fd00::1":{"containerPort":8443,"placementEpoch":9007199254740991,"tenant":"beta","unit":"api.v1","unitUID":"uid-beta-1"},"127.0.0.1":{"containerPort":8080,"placementEpoch":0,"tenant":"alpha","unit":"web","unitUID":"uid-alpha-1"}}}`)},
		{"unsorted fields", []byte(`{"$lkal":"0.1","bindings":{"127.0.0.1":{"unitUID":"uid-alpha-1","containerPort":8080,"placementEpoch":0,"tenant":"alpha","unit":"web"}}}`)},
		{"empty bindings", []byte(`{"$lkal":"0.1","bindings":{}}`)},
		{"unknown root field", []byte(`{"$lkal":"0.1","bindings":{"127.0.0.1":{"containerPort":8080,"placementEpoch":0,"tenant":"alpha","unit":"web","unitUID":"u1"}},"extra":1}`)},
		{"unknown binding field", []byte(`{"$lkal":"0.1","bindings":{"127.0.0.1":{"containerPort":8080,"extra":1,"placementEpoch":0,"tenant":"alpha","unit":"web","unitUID":"u1"}}}`)},
		{"ipv6 loopback", []byte(`{"$lkal":"0.1","bindings":{"::1":{"containerPort":8080,"placementEpoch":0,"tenant":"alpha","unit":"web","unitUID":"u1"}}}`)},
		{"ipv4 mapped ipv6", []byte(`{"$lkal":"0.1","bindings":{"::ffff:127.0.0.1":{"containerPort":8080,"placementEpoch":0,"tenant":"alpha","unit":"web","unitUID":"u1"}}}`)},
		{"non-canonical ipv6", []byte(`{"$lkal":"0.1","bindings":{"2001:db8::1:2:3:4:5":{"containerPort":8080,"placementEpoch":0,"tenant":"alpha","unit":"web","unitUID":"u1"}}}`)},
		{"internal same-family conflict", []byte(`{"$lkal":"0.1","bindings":{"0.0.0.0":{"containerPort":8080,"placementEpoch":0,"tenant":"alpha","unit":"web","unitUID":"u1"},"127.0.0.1":{"containerPort":8080,"placementEpoch":0,"tenant":"beta","unit":"api","unitUID":"u2"}}}`)},
		{"missing field", []byte(`{"$lkal":"0.1","bindings":{"127.0.0.1":{"containerPort":8080,"placementEpoch":0,"tenant":"alpha","unit":"web"}}}`)},
		{"epoch overflow", []byte(`{"$lkal":"0.1","bindings":{"127.0.0.1":{"containerPort":8080,"placementEpoch":9007199254740992,"tenant":"alpha","unit":"web","unitUID":"u1"}}}`)},
		{"port zero", []byte(`{"$lkal":"0.1","bindings":{"127.0.0.1":{"containerPort":0,"placementEpoch":0,"tenant":"alpha","unit":"web","unitUID":"u1"}}}`)},
	}
	for _, tc := range corruptCases {
		if _, err := hostport.DecodeRecord(tc.raw); !errors.Is(err, hostport.ErrCorruptRecord) {
			t.Fatalf("DecodeRecord(%s) err = %v, want ErrCorruptRecord", tc.name, err)
		}
	}

	if _, err := hostport.EncodeRecord(hostport.Record{}); !errors.Is(err, hostport.ErrInvalidInput) {
		t.Fatalf("EncodeRecord(empty) err = %v, want ErrInvalidInput", err)
	}
	if _, err := hostport.EncodeRecord(hostport.Record{
		Bindings: map[string]hostport.Binding{
			"0.0.0.0":   {Tenant: "alpha", Unit: "web", UnitUID: "u1", ContainerPort: 80},
			"127.0.0.1": {Tenant: "beta", Unit: "api", UnitUID: "u2", ContainerPort: 80},
		},
	}); !errors.Is(err, hostport.ErrHostPortConflict) {
		t.Fatalf("EncodeRecord(conflict) err = %v, want ErrHostPortConflict", err)
	}
	tooMany := make(map[string]hostport.Binding, 17)
	for i := 1; i <= 17; i++ {
		tooMany[fmt.Sprintf("192.0.2.%d", i)] = hostport.Binding{Tenant: "alpha", Unit: "web", UnitUID: "u1", ContainerPort: 80}
	}
	if _, err := hostport.EncodeRecord(hostport.Record{Bindings: tooMany}); !errors.Is(err, hostport.ErrTooManyBindings) {
		t.Fatalf("EncodeRecord(17) err = %v, want ErrTooManyBindings", err)
	}
}

func TestValidateUnitPortsAndExtractRequests(t *testing.T) {
	sixteen := make([]hostport.PortSpec, 0, 20)
	for i := range 16 {
		sixteen = append(sixteen, hostport.PortSpec{
			Name:          fmt.Sprintf("p%d", i),
			ContainerPort: 8000 + i,
			Protocol:      hostport.ProtocolTCP,
			HostPort:      9000 + i,
		})
	}
	// Informational container ports do not count toward MaxHostPortsPerUnit.
	for i := range 4 {
		sixteen = append(sixteen, hostport.PortSpec{
			Name:          fmt.Sprintf("info%d", i),
			ContainerPort: 7000 + i,
			Protocol:      hostport.ProtocolUDP,
		})
	}
	if err := hostport.ValidateUnitPorts(sixteen); err != nil {
		t.Fatalf("ValidateUnitPorts(16 hostPorts + 4 info) error: %v", err)
	}

	seventeen := append(slices.Clone(sixteen), hostport.PortSpec{
		Name:          "p16",
		ContainerPort: 8016,
		Protocol:      hostport.ProtocolTCP,
		HostPort:      9016,
	})
	if err := hostport.ValidateUnitPorts(seventeen); !errors.Is(err, hostport.ErrTooManyBindings) {
		t.Fatalf("ValidateUnitPorts(17) err = %v, want ErrTooManyBindings", err)
	}

	if err := hostport.ValidateUnitPorts([]hostport.PortSpec{
		{ContainerPort: 80, Protocol: hostport.ProtocolTCP, HostIP: "127.0.0.1"},
	}); !errors.Is(err, hostport.ErrInvalidInput) {
		t.Fatalf("hostIP without hostPort err = %v, want ErrInvalidInput", err)
	}

	if err := hostport.ValidateUnitPorts([]hostport.PortSpec{
		{ContainerPort: 0, Protocol: hostport.ProtocolTCP, HostPort: 8080},
	}); !errors.Is(err, hostport.ErrInvalidPort) {
		t.Fatalf("containerPort 0 err = %v, want ErrInvalidPort", err)
	}
	if err := hostport.ValidateUnitPorts([]hostport.PortSpec{
		{ContainerPort: 80, Protocol: hostport.ProtocolTCP, HostPort: 65536},
	}); !errors.Is(err, hostport.ErrInvalidPort) {
		t.Fatalf("hostPort 65536 err = %v, want ErrInvalidPort", err)
	}
	if err := hostport.ValidateUnitPorts([]hostport.PortSpec{
		{ContainerPort: 80, Protocol: "sctp", HostPort: 8080},
	}); !errors.Is(err, hostport.ErrInvalidProtocol) {
		t.Fatalf("bad protocol err = %v, want ErrInvalidProtocol", err)
	}
	if err := hostport.ValidateUnitPorts([]hostport.PortSpec{
		{ContainerPort: 80, Protocol: hostport.ProtocolTCP, HostPort: 8080, HostIP: "::1"},
	}); !errors.Is(err, hostport.ErrInvalidHostIP) {
		t.Fatalf("ipv6 loopback err = %v, want ErrInvalidHostIP", err)
	}
	// Empty hostIP defaults to 127.0.0.1 and conflicts with 0.0.0.0 on the same (proto, hostPort).
	if err := hostport.ValidateUnitPorts([]hostport.PortSpec{
		{ContainerPort: 80, Protocol: hostport.ProtocolTCP, HostPort: 8080},
		{ContainerPort: 81, Protocol: hostport.ProtocolTCP, HostPort: 8080, HostIP: "0.0.0.0"},
	}); !errors.Is(err, hostport.ErrHostPortConflict) {
		t.Fatalf("default 127.0.0.1 vs 0.0.0.0 err = %v, want ErrHostPortConflict", err)
	}
	// Cross-family wildcards on same (proto, hostPort) and same IP on different protocols do not conflict.
	reqs, err := hostport.ExtractRequests("node-1", "uid-1", 3, []hostport.PortSpec{
		{ContainerPort: 81, Protocol: hostport.ProtocolUDP, HostPort: 8080},
		{ContainerPort: 80, Protocol: hostport.ProtocolTCP, HostPort: 8080, HostIP: "::"},
		{ContainerPort: 80, Protocol: hostport.ProtocolTCP, HostPort: 8080, HostIP: "0.0.0.0"},
		{ContainerPort: 9090, Protocol: hostport.ProtocolTCP},
	})
	if err != nil {
		t.Fatalf("ExtractRequests error: %v", err)
	}
	if len(reqs) != 3 {
		t.Fatalf("len(reqs) = %d, want 3", len(reqs))
	}
	if reqs[0].Proto != hostport.ProtocolTCP || reqs[0].HostIP != "0.0.0.0" ||
		reqs[1].Proto != hostport.ProtocolTCP || reqs[1].HostIP != "::" ||
		reqs[2].Proto != hostport.ProtocolUDP || reqs[2].HostIP != hostport.DefaultHostIP {
		t.Fatalf("unexpected normalized requests: %+v", reqs)
	}
}

func TestValidateDeployable(t *testing.T) {
	cidrs := []netip.Prefix{
		netip.MustParsePrefix("10.200.0.0/16"),
		netip.MustParsePrefix("fd10::/32"),
	}
	localSubnets := map[string][]netip.Prefix{
		"alpha": {
			netip.MustParsePrefix("10.200.0.0/24"),
			netip.MustParsePrefix("fd10:0:1::/64"),
		},
		"beta": {
			netip.MustParsePrefix("10.200.2.0/24"),
			netip.MustParsePrefix("fd10:0:2::/64"),
		},
	}
	allowed := hostport.AllowedRanges{
		"app-tcp": {Min: 8080, Max: 8090, Protocols: []hostport.Protocol{hostport.ProtocolTCP}},
		"app-udp": {Min: 9000, Max: 9010},
	}
	must := netip.MustParseAddr
	localAddrs := []netip.Addr{must("127.0.0.1"), must("192.0.2.10"), must("fd00::1")}

	valid := []hostport.HostPortBinding{
		{Tenant: "alpha", UnitIP: must("10.200.0.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
		{Tenant: "alpha", UnitIP: must("10.200.0.10"), HostIP: must("192.0.2.10"), HostPort: 8082, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
		{Tenant: "alpha", UnitIP: must("fd10:0:1::10"), HostIP: must("fd00::1"), HostPort: 8082, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
		{Tenant: "beta", UnitIP: must("fd10:0:2::10"), HostIP: must("::"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
		{Tenant: "alpha", UnitIP: must("10.200.0.11"), HostIP: must("0.0.0.0"), HostPort: 8081, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
		{Tenant: "alpha", UnitIP: must("10.200.0.12"), HostIP: must("127.0.0.1"), HostPort: 9005, ContainerPort: 5353, Protocol: hostport.ProtocolUDP},
	}
	if err := hostport.ValidateDeployable(valid, cidrs, localSubnets, allowed, localAddrs); err != nil {
		t.Fatalf("ValidateDeployable(valid) error: %v", err)
	}
	if err := hostport.ValidateDeployable(nil, cidrs, localSubnets, nil, nil); err != nil {
		t.Fatalf("ValidateDeployable(no bindings, nil allowedRanges, nil localAddrs) error: %v", err)
	}
	wildcards := []hostport.HostPortBinding{
		{Tenant: "alpha", UnitIP: must("10.200.0.11"), HostIP: must("0.0.0.0"), HostPort: 8081, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
		{Tenant: "beta", UnitIP: must("fd10:0:2::10"), HostIP: must("::"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
	}
	if err := hostport.ValidateDeployable(wildcards, cidrs, localSubnets, allowed, nil); err != nil {
		t.Fatalf("ValidateDeployable(wildcards, nil localAddrs) error: %v", err)
	}

	cases := []struct {
		name         string
		bindings     []hostport.HostPortBinding
		cidrs        []netip.Prefix
		localSubnets map[string][]netip.Prefix
		allowed      hostport.AllowedRanges
		localAddrs   []netip.Addr
		want         error
	}{
		{
			name: "family mismatch v4 host v6 unit",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("fd10:0:1::10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   localAddrs,
			want:         hostport.ErrFamilyMismatch,
		},
		{
			name: "nil allowedRanges denies all bindings",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("10.200.0.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      nil,
			localAddrs:   localAddrs,
			want:         hostport.ErrHostPortNotAllowed,
		},
		{
			name: "empty allowedRanges denies all bindings",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("10.200.0.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      hostport.AllowedRanges{},
			localAddrs:   localAddrs,
			want:         hostport.ErrHostPortNotAllowed,
		},
		{
			name: "port outside allowedRanges",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("10.200.0.10"), HostIP: must("127.0.0.1"), HostPort: 8443, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   localAddrs,
			want:         hostport.ErrHostPortNotAllowed,
		},
		{
			name: "protocol outside allowedRanges",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("10.200.0.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolUDP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   localAddrs,
			want:         hostport.ErrHostPortNotAllowed,
		},
		{
			name: "cross-node ipv4 target outside localSubnets",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("10.200.9.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   localAddrs,
			want:         hostport.ErrCrossNodeTarget,
		},
		{
			name: "cross-node ipv6 target outside localSubnets",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("fd10:0:9::10"), HostIP: must("fd00::1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   localAddrs,
			want:         hostport.ErrCrossNodeTarget,
		},
		{
			name: "unitIP in another tenant localSubnet rejected",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("10.200.2.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   localAddrs,
			want:         hostport.ErrCrossNodeTarget,
		},
		{
			name: "tenant missing from localSubnets rejected",
			bindings: []hostport.HostPortBinding{
				{Tenant: "gamma", UnitIP: must("10.200.0.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   localAddrs,
			want:         hostport.ErrCrossNodeTarget,
		},
		{
			name: "hostIP inside ipv4 tenant CIDR rejected even if in localAddrs",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("10.200.0.10"), HostIP: must("10.200.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   []netip.Addr{must("10.200.0.1")},
			want:         hostport.ErrInvalidHostIP,
		},
		{
			name: "hostIP inside ipv6 tenant CIDR rejected even if in localAddrs",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("fd10:0:1::10"), HostIP: must("fd10:0:1::1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   []netip.Addr{must("fd10:0:1::1")},
			want:         hostport.ErrInvalidHostIP,
		},
		{
			name: "ipv6 loopback rejected",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("fd10:0:1::10"), HostIP: must("::1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   localAddrs,
			want:         hostport.ErrInvalidHostIP,
		},
		{
			name: "loopback unitIP rejected",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("127.0.0.1"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   localAddrs,
			want:         hostport.ErrInvalidInput,
		},
		{
			name: "same-family wildcard conflict",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("fd10:0:1::10"), HostIP: must("::"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
				{Tenant: "beta", UnitIP: must("fd10:0:2::11"), HostIP: must("fd00::1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   localAddrs,
			want:         hostport.ErrHostPortConflict,
		},
		{
			name: "unassigned ipv4 hostIP rejected fail-closed",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("10.200.0.10"), HostIP: must("192.0.2.99"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   localAddrs,
			want:         hostport.ErrHostIPNotLocal,
		},
		{
			name: "unassigned ipv6 hostIP rejected fail-closed",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("fd10:0:1::10"), HostIP: must("fd00::99"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   localAddrs,
			want:         hostport.ErrHostIPNotLocal,
		},
		{
			name: "loopback hostIP rejected when localAddrs nil",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("10.200.0.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   nil,
			want:         hostport.ErrHostIPNotLocal,
		},
		{
			name: "loopback hostIP rejected when localAddrs empty",
			bindings: []hostport.HostPortBinding{
				{Tenant: "alpha", UnitIP: must("10.200.0.10"), HostIP: must("127.0.0.1"), HostPort: 8080, ContainerPort: 80, Protocol: hostport.ProtocolTCP},
			},
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   []netip.Addr{},
			want:         hostport.ErrHostIPNotLocal,
		},
		{
			name:         "invalid zero localAddr rejected even with no bindings",
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   []netip.Addr{{}},
			want:         hostport.ErrInvalidInput,
		},
		{
			name:         "zoned localAddr rejected even with no bindings",
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   []netip.Addr{must("fd00::1%eth0")},
			want:         hostport.ErrInvalidInput,
		},
		{
			name:         "ipv4-mapped localAddr rejected even with no bindings",
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      allowed,
			localAddrs:   []netip.Addr{must("::ffff:127.0.0.1")},
			want:         hostport.ErrInvalidInput,
		},
		{
			name:         "invalid tenant CIDR prefix",
			cidrs:        []netip.Prefix{{}},
			localSubnets: localSubnets,
			allowed:      allowed,
			want:         hostport.ErrInvalidInput,
		},
		{
			name:         "zero-length ipv4 tenant CIDR",
			cidrs:        []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")},
			localSubnets: localSubnets,
			allowed:      allowed,
			want:         hostport.ErrInvalidInput,
		},
		{
			name:         "zero-length ipv6 tenant CIDR",
			cidrs:        []netip.Prefix{netip.MustParsePrefix("::/0")},
			localSubnets: localSubnets,
			allowed:      allowed,
			want:         hostport.ErrInvalidInput,
		},
		{
			name:         "unmasked ipv4 tenant CIDR",
			cidrs:        []netip.Prefix{netip.MustParsePrefix("10.200.0.1/24")},
			localSubnets: localSubnets,
			allowed:      allowed,
			want:         hostport.ErrInvalidInput,
		},
		{
			name:         "unmasked ipv6 tenant CIDR",
			cidrs:        []netip.Prefix{netip.MustParsePrefix("fd10::1/64")},
			localSubnets: localSubnets,
			allowed:      allowed,
			want:         hostport.ErrInvalidInput,
		},
		{
			name:         "ipv4-mapped ipv6 tenant CIDR",
			cidrs:        []netip.Prefix{netip.MustParsePrefix("::ffff:0:0/96")},
			localSubnets: localSubnets,
			allowed:      allowed,
			want:         hostport.ErrInvalidInput,
		},
		{
			name:  "invalid localSubnets tenant",
			cidrs: cidrs,
			localSubnets: map[string][]netip.Prefix{
				"BAD": {netip.MustParsePrefix("10.200.0.0/24")},
			},
			allowed: allowed,
			want:    hostport.ErrInvalidInput,
		},
		{
			name:  "unmasked localSubnets prefix",
			cidrs: cidrs,
			localSubnets: map[string][]netip.Prefix{
				"alpha": {netip.MustParsePrefix("10.200.0.1/24")},
			},
			allowed: allowed,
			want:    hostport.ErrInvalidInput,
		},
		{
			name:         "invalid allowedRanges fails even with no bindings",
			cidrs:        cidrs,
			localSubnets: localSubnets,
			allowed:      hostport.AllowedRanges{"bad": {Min: 90, Max: 80}},
			want:         hostport.ErrInvalidPort,
		},
	}
	for _, tc := range cases {
		if err := hostport.ValidateDeployable(tc.bindings, tc.cidrs, tc.localSubnets, tc.allowed, tc.localAddrs); !errors.Is(err, tc.want) {
			t.Fatalf("ValidateDeployable(%s) err = %v, want %v", tc.name, err, tc.want)
		}
	}

	sixteen := make([]hostport.HostPortBinding, 0, hostport.MaxHostPortsPerUnit)
	sixteenLocal := make([]netip.Addr, 0, hostport.MaxHostPortsPerUnit+1)
	for i := 1; i <= hostport.MaxHostPortsPerUnit; i++ {
		ip := must(fmt.Sprintf("192.0.2.%d", i))
		sixteenLocal = append(sixteenLocal, ip)
		sixteen = append(sixteen, hostport.HostPortBinding{
			Tenant:        "alpha",
			UnitIP:        must(fmt.Sprintf("10.200.0.%d", i+10)),
			HostIP:        ip,
			HostPort:      8080,
			ContainerPort: 80,
			Protocol:      hostport.ProtocolTCP,
		})
	}
	if err := hostport.ValidateDeployable(sixteen, cidrs, localSubnets, allowed, sixteenLocal); err != nil {
		t.Fatalf("ValidateDeployable(16 per port) unexpected error: %v", err)
	}
	seventeenLocal := append(slices.Clone(sixteenLocal), must("192.0.2.17"))
	seventeen := append(slices.Clone(sixteen), hostport.HostPortBinding{
		Tenant:        "beta",
		UnitIP:        must("10.200.2.99"),
		HostIP:        must("192.0.2.17"),
		HostPort:      8080,
		ContainerPort: 80,
		Protocol:      hostport.ProtocolTCP,
	})
	if err := hostport.ValidateDeployable(seventeen, cidrs, localSubnets, allowed, seventeenLocal); !errors.Is(err, hostport.ErrTooManyBindings) {
		t.Fatalf("ValidateDeployable(17 per port) err = %v, want ErrTooManyBindings", err)
	}
}

func TestPlanIndexDelta(t *testing.T) {
	k1 := "/sys/host-ports/n1/tcp/8080"
	k2 := "/sys/host-ports/n2/tcp/8080"

	t.Run("noop when normalized sets equal", func(t *testing.T) {
		oldReqs := []hostport.BindingRequest{
			{Node: "n1", Proto: hostport.ProtocolTCP, HostPort: 8080, HostIP: "", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
		}
		newReqs := []hostport.BindingRequest{
			{Node: "n1", Proto: hostport.ProtocolTCP, HostPort: 8080, HostIP: "127.0.0.1", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
		}
		plan, err := hostport.PlanIndexDelta("alpha", "web", oldReqs, newReqs, nil)
		if err != nil {
			t.Fatalf("PlanIndexDelta noop error: %v", err)
		}
		if plan.Changed || len(plan.Cmps) != 0 || len(plan.Ops) != 0 {
			t.Fatalf("expected empty noop plan, got %+v", plan)
		}
	})

	t.Run("missing current key fails closed", func(t *testing.T) {
		newReqs := []hostport.BindingRequest{
			{Node: "n1", Proto: hostport.ProtocolTCP, HostPort: 8080, UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
		}
		if _, err := hostport.PlanIndexDelta("alpha", "web", nil, newReqs, map[string]hostport.RecordEntry{}); !errors.Is(err, hostport.ErrMissingRecord) {
			t.Fatalf("err = %v, want ErrMissingRecord", err)
		}
	})

	t.Run("claim absent key defaults to 127.0.0.1", func(t *testing.T) {
		newReqs := []hostport.BindingRequest{
			{Node: "n1", Proto: hostport.ProtocolTCP, HostPort: 8080, UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
		}
		plan, err := hostport.PlanIndexDelta("alpha", "web", nil, newReqs, map[string]hostport.RecordEntry{
			k1: {Exists: false},
		})
		if err != nil {
			t.Fatalf("claim error: %v", err)
		}
		if !plan.Changed || len(plan.Cmps) != 1 || len(plan.Ops) != 1 {
			t.Fatalf("unexpected plan: %+v", plan)
		}
		if plan.Cmps[0] != (store.Cmp{Key: k1, Op: store.CmpEqual, ModRev: 0}) {
			t.Fatalf("cmp = %+v", plan.Cmps[0])
		}
		if plan.Ops[0].Type != store.OpPut || plan.Ops[0].Key != k1 {
			t.Fatalf("op = %+v", plan.Ops[0])
		}
		rec, err := hostport.DecodeRecord(plan.Ops[0].Value)
		if err != nil {
			t.Fatalf("DecodeRecord error: %v", err)
		}
		b, ok := rec.Bindings["127.0.0.1"]
		if !ok || b.Tenant != "alpha" || b.Unit != "web" || b.ContainerPort != 80 {
			t.Fatalf("unexpected binding: %+v", rec.Bindings)
		}
	})

	t.Run("update containerPort and widen to wildcard alone", func(t *testing.T) {
		oldReqs := []hostport.BindingRequest{
			{Node: "n1", Proto: hostport.ProtocolTCP, HostPort: 8080, HostIP: "127.0.0.1", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
		}
		newReqs := []hostport.BindingRequest{
			{Node: "n1", Proto: hostport.ProtocolTCP, HostPort: 8080, HostIP: "0.0.0.0", UnitUID: "u1", PlacementEpoch: 2, ContainerPort: 81},
		}
		plan, err := hostport.PlanIndexDelta("alpha", "web", oldReqs, newReqs, map[string]hostport.RecordEntry{
			k1: {
				Exists: true,
				ModRev: 5,
				Record: hostport.Record{Bindings: map[string]hostport.Binding{
					"127.0.0.1": {Tenant: "alpha", Unit: "web", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
				}},
			},
		})
		if err != nil {
			t.Fatalf("update error: %v", err)
		}
		if !plan.Changed || plan.Cmps[0].ModRev != 5 || plan.Ops[0].Type != store.OpPut {
			t.Fatalf("unexpected plan: %+v", plan)
		}
		rec, err := hostport.DecodeRecord(plan.Ops[0].Value)
		if err != nil {
			t.Fatalf("DecodeRecord error: %v", err)
		}
		if len(rec.Bindings) != 1 || rec.Bindings["0.0.0.0"].ContainerPort != 81 || rec.Bindings["0.0.0.0"].PlacementEpoch != 2 {
			t.Fatalf("unexpected updated bindings: %+v", rec.Bindings)
		}
	})

	t.Run("move between nodes sorts keys and deletes emptied old key", func(t *testing.T) {
		oldReqs := []hostport.BindingRequest{
			{Node: "n1", Proto: hostport.ProtocolTCP, HostPort: 8080, HostIP: "127.0.0.1", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
		}
		newReqs := []hostport.BindingRequest{
			{Node: "n2", Proto: hostport.ProtocolTCP, HostPort: 8080, HostIP: "127.0.0.1", UnitUID: "u1", PlacementEpoch: 2, ContainerPort: 80},
		}
		plan, err := hostport.PlanIndexDelta("alpha", "web", oldReqs, newReqs, map[string]hostport.RecordEntry{
			k1: {
				Exists: true,
				ModRev: 3,
				Record: hostport.Record{Bindings: map[string]hostport.Binding{
					"127.0.0.1": {Tenant: "alpha", Unit: "web", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
				}},
			},
			k2: {Exists: false},
		})
		if err != nil {
			t.Fatalf("move error: %v", err)
		}
		if !plan.Changed || len(plan.Ops) != 2 {
			t.Fatalf("unexpected plan: %+v", plan)
		}
		if plan.Ops[0].Key != k1 || plan.Ops[0].Type != store.OpDelete || plan.Cmps[0].ModRev != 3 {
			t.Fatalf("expected delete on %s, got cmp=%+v op=%+v", k1, plan.Cmps[0], plan.Ops[0])
		}
		if plan.Ops[1].Key != k2 || plan.Ops[1].Type != store.OpPut || plan.Cmps[1].ModRev != 0 {
			t.Fatalf("expected put on %s, got cmp=%+v op=%+v", k2, plan.Cmps[1], plan.Ops[1])
		}
	})

	t.Run("release preserves peer tenant on shared key", func(t *testing.T) {
		kShared := "/sys/host-ports/n1/tcp/9443"
		oldReqs := []hostport.BindingRequest{
			{Node: "n1", Proto: hostport.ProtocolTCP, HostPort: 9443, HostIP: "127.0.0.1", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
		}
		plan, err := hostport.PlanIndexDelta("alpha", "web", oldReqs, nil, map[string]hostport.RecordEntry{
			kShared: {
				Exists: true,
				ModRev: 7,
				Record: hostport.Record{Bindings: map[string]hostport.Binding{
					"127.0.0.1": {Tenant: "alpha", Unit: "web", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
					"::":        {Tenant: "beta", Unit: "api", UnitUID: "u2", PlacementEpoch: 1, ContainerPort: 443},
				}},
			},
		})
		if err != nil {
			t.Fatalf("release error: %v", err)
		}
		if !plan.Changed || len(plan.Ops) != 1 || plan.Ops[0].Type != store.OpPut {
			t.Fatalf("unexpected plan: %+v", plan)
		}
		rec, err := hostport.DecodeRecord(plan.Ops[0].Value)
		if err != nil {
			t.Fatalf("DecodeRecord error: %v", err)
		}
		if len(rec.Bindings) != 1 || rec.Bindings["::"].Tenant != "beta" {
			t.Fatalf("peer binding not preserved: %+v", rec.Bindings)
		}
	})

	t.Run("conflict with peer wildcard only; low ports not filtered in index delta", func(t *testing.T) {
		newReqs := []hostport.BindingRequest{
			{Node: "n1", Proto: hostport.ProtocolTCP, HostPort: 8080, HostIP: "127.0.0.1", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
		}
		if _, err := hostport.PlanIndexDelta("alpha", "web", nil, newReqs, map[string]hostport.RecordEntry{
			k1: {
				Exists: true,
				ModRev: 2,
				Record: hostport.Record{Bindings: map[string]hostport.Binding{
					"0.0.0.0": {Tenant: "beta", Unit: "api", UnitUID: "u2", PlacementEpoch: 1, ContainerPort: 80},
				}},
			},
		}); !errors.Is(err, hostport.ErrHostPortConflict) {
			t.Fatalf("wildcard conflict err = %v, want ErrHostPortConflict", err)
		}

		// PlanIndexDelta checks only same-family exclusion; port allowance is enforced by scheduler/node.
		for _, port := range []uint16{22, 53, 2379, 2380} {
			k := fmt.Sprintf("/sys/host-ports/n1/tcp/%d", port)
			reqs := []hostport.BindingRequest{
				{Node: "n1", Proto: hostport.ProtocolTCP, HostPort: port, HostIP: "127.0.0.1", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
			}
			plan, err := hostport.PlanIndexDelta("alpha", "web", nil, reqs, map[string]hostport.RecordEntry{
				k: {Exists: false},
			})
			if err != nil || !plan.Changed {
				t.Fatalf("PlanIndexDelta(port %d) = (%+v, %v), want allowed index delta", port, plan, err)
			}
		}
	})

	t.Run("unchanged key skipped when adding second key", func(t *testing.T) {
		shared := hostport.BindingRequest{Node: "n1", Proto: hostport.ProtocolTCP, HostPort: 8080, HostIP: "127.0.0.1", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80}
		added := hostport.BindingRequest{Node: "n2", Proto: hostport.ProtocolTCP, HostPort: 8080, HostIP: "127.0.0.1", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80}
		plan, err := hostport.PlanIndexDelta("alpha", "web", []hostport.BindingRequest{shared}, []hostport.BindingRequest{shared, added}, map[string]hostport.RecordEntry{
			k1: {
				Exists: true,
				ModRev: 4,
				Record: hostport.Record{Bindings: map[string]hostport.Binding{
					"127.0.0.1": {Tenant: "alpha", Unit: "web", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
				}},
			},
			k2: {Exists: false},
		})
		if err != nil {
			t.Fatalf("add second key error: %v", err)
		}
		if !plan.Changed || len(plan.Ops) != 1 || plan.Ops[0].Key != k2 {
			t.Fatalf("expected only %s mutated, got %+v", k2, plan)
		}
	})

	t.Run("exceeding 16 bindings on single key returns ErrTooManyBindings", func(t *testing.T) {
		existing := make(map[string]hostport.Binding, 16)
		for i := 1; i <= 16; i++ {
			existing[fmt.Sprintf("192.0.2.%d", i)] = hostport.Binding{Tenant: "beta", Unit: "api", UnitUID: "u2", ContainerPort: 80}
		}
		newReqs := []hostport.BindingRequest{
			{Node: "n1", Proto: hostport.ProtocolTCP, HostPort: 8080, HostIP: "192.0.2.17", UnitUID: "u1", ContainerPort: 80},
		}
		if _, err := hostport.PlanIndexDelta("alpha", "web", nil, newReqs, map[string]hostport.RecordEntry{
			k1: {Exists: true, ModRev: 9, Record: hostport.Record{Bindings: existing}},
		}); !errors.Is(err, hostport.ErrTooManyBindings) {
			t.Fatalf("17th binding err = %v, want ErrTooManyBindings", err)
		}
	})
}

type maxTxnOpsStore struct {
	store.Store
	maxOps     int
	tooLarge   int
	maxSeenOps int
}

func (s *maxTxnOpsStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	if len(ops) > s.maxOps {
		s.tooLarge++
		return false, 0, store.ErrTooLarge
	}
	if len(ops) > s.maxSeenOps {
		s.maxSeenOps = len(ops)
	}
	return s.Store.Txn(ctx, cmps, ops)
}

func mustPutRecord(t *testing.T, ctx context.Context, st store.Store, key string, rec hostport.Record) {
	t.Helper()
	raw, err := hostport.EncodeRecord(rec)
	if err != nil {
		t.Fatalf("EncodeRecord(%s): %v", key, err)
	}
	ok, _, err := st.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: key, Value: raw}})
	if err != nil || !ok {
		t.Fatalf("put %s: ok=%v err=%v", key, ok, err)
	}
}

func TestScrubTenant(t *testing.T) {
	ctx := t.Context()
	st := memstore.New()
	tenantKey := "/sys/tenants/alpha"
	ok, termRev, err := st.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: tenantKey, Value: []byte(`{"$lkal":"0.1","state":"terminating"}`)}})
	if err != nil || !ok {
		t.Fatalf("seed tenant key: ok=%v err=%v", ok, err)
	}

	kSole := "/sys/host-ports/n1/tcp/8080"
	kShared := "/sys/host-ports/n1/tcp/8081"
	kPeer := "/sys/host-ports/n1/tcp/8082"

	mustPutRecord(t, ctx, st, kSole, hostport.Record{
		Bindings: map[string]hostport.Binding{
			"127.0.0.1": {Tenant: "alpha", Unit: "web", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
			"fd00::1":   {Tenant: "alpha", Unit: "web", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
		},
	})
	mustPutRecord(t, ctx, st, kShared, hostport.Record{
		Bindings: map[string]hostport.Binding{
			"0.0.0.0": {Tenant: "alpha", Unit: "web", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
			"::":      {Tenant: "beta", Unit: "api", UnitUID: "u2", PlacementEpoch: 1, ContainerPort: 443},
		},
	})
	mustPutRecord(t, ctx, st, kPeer, hostport.Record{
		Bindings: map[string]hostport.Binding{
			"127.0.0.1": {Tenant: "beta", Unit: "api", UnitUID: "u2", PlacementEpoch: 1, ContainerPort: 9000},
		},
	})

	// Stale tenant ModRev fails closed with ErrConflict and leaves all keys untouched.
	if _, err := hostport.ScrubTenant(ctx, st, "alpha", tenantKey, termRev+1, 64); !errors.Is(err, hostport.ErrConflict) {
		t.Fatalf("stale tenantModRev err = %v, want ErrConflict", err)
	}
	if _, _, err := st.Get(ctx, kSole, 0); err != nil {
		t.Fatalf("sole key should still exist after fence conflict: %v", err)
	}

	// Scrub with matching fence deletes sole key, updates shared key keeping beta, ignores peer-only key.
	stats, err := hostport.ScrubTenant(ctx, st, "alpha", tenantKey, termRev, 64)
	if err != nil {
		t.Fatalf("ScrubTenant error: %v", err)
	}
	if stats.Scanned != 3 || stats.Deleted != 1 || stats.Updated != 1 || stats.Removed != 3 || stats.Txns != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if _, _, err := st.Get(ctx, kSole, 0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("sole key err = %v, want ErrNotFound", err)
	}
	kvShared, _, err := st.Get(ctx, kShared, 0)
	if err != nil {
		t.Fatalf("get shared key: %v", err)
	}
	recShared, err := hostport.DecodeRecord(kvShared.Value)
	if err != nil {
		t.Fatalf("decode shared key: %v", err)
	}
	if len(recShared.Bindings) != 1 || recShared.Bindings["::"].Tenant != "beta" {
		t.Fatalf("shared key bindings = %+v, want only beta", recShared.Bindings)
	}

	// Idempotent re-run reports Removed == 0.
	again, err := hostport.ScrubTenant(ctx, st, "alpha", tenantKey, termRev, 64)
	if err != nil {
		t.Fatalf("re-run ScrubTenant error: %v", err)
	}
	if again.Removed != 0 || again.Deleted != 0 || again.Updated != 0 || again.Txns != 0 {
		t.Fatalf("re-run stats = %+v, want zero mutations", again)
	}

	// Even with zero matching bindings, a stale tenantModRev fails closed with ErrConflict.
	if _, err := hostport.ScrubTenant(ctx, st, "alpha", tenantKey, termRev+1, 64); !errors.Is(err, hostport.ErrConflict) {
		t.Fatalf("empty scrub stale fence err = %v, want ErrConflict", err)
	}
}

func TestScrubTenantBatchHalvingOnTooLarge(t *testing.T) {
	ctx := t.Context()
	base := memstore.New()
	for i := range 9 {
		k := fmt.Sprintf("/sys/host-ports/n1/tcp/%d", 10000+i)
		mustPutRecord(t, ctx, base, k, hostport.Record{
			Bindings: map[string]hostport.Binding{
				"127.0.0.1": {Tenant: "alpha", Unit: "web", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
			},
		})
	}
	wrapped := &maxTxnOpsStore{Store: base, maxOps: 3}
	stats, err := hostport.ScrubTenant(ctx, wrapped, "alpha", "", 0, 8)
	if err != nil {
		t.Fatalf("ScrubTenant with halving error: %v", err)
	}
	if stats.Scanned != 9 || stats.Deleted != 9 || stats.Removed != 9 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if wrapped.tooLarge < 2 {
		t.Fatalf("expected batch halving retries (8 -> 4 -> 2), got tooLarge=%d", wrapped.tooLarge)
	}
	if wrapped.maxSeenOps > 2 {
		t.Fatalf("maxSeenOps = %d, want <= 2 after halving 8 -> 4 -> 2", wrapped.maxSeenOps)
	}
	kvs, _, _, err := base.Range(ctx, hostport.HostPortsPrefix, 0, 0, "")
	if err != nil || len(kvs) != 0 {
		t.Fatalf("remaining keys = %d, err = %v", len(kvs), err)
	}

	// Single-op ErrTooLarge propagates without infinite loop.
	mustPutRecord(t, ctx, base, "/sys/host-ports/n1/tcp/11000", hostport.Record{
		Bindings: map[string]hostport.Binding{
			"127.0.0.1": {Tenant: "alpha", Unit: "web", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
		},
	})
	impossible := &maxTxnOpsStore{Store: base, maxOps: 0}
	if _, err := hostport.ScrubTenant(ctx, impossible, "alpha", "", 0, 4); !errors.Is(err, store.ErrTooLarge) {
		t.Fatalf("single-op ErrTooLarge err = %v, want store.ErrTooLarge", err)
	}
}

type failNthTxnStore struct {
	store.Store
	calls  int
	failAt int
}

func (s *failNthTxnStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	s.calls++
	if s.calls == s.failAt {
		return false, 0, nil
	}
	return s.Store.Txn(ctx, cmps, ops)
}

func TestScrubTenantPartialResumeAndFailClosed(t *testing.T) {
	ctx := t.Context()
	st := memstore.New()
	for i := range 5 {
		k := fmt.Sprintf("/sys/host-ports/n1/tcp/%d", 12000+i)
		mustPutRecord(t, ctx, st, k, hostport.Record{
			Bindings: map[string]hostport.Binding{
				"127.0.0.1": {Tenant: "alpha", Unit: "web", UnitUID: "u1", PlacementEpoch: 1, ContainerPort: 80},
			},
		})
	}
	flaky := &failNthTxnStore{Store: st, failAt: 2}
	partial, err := hostport.ScrubTenant(ctx, flaky, "alpha", "", 0, 2)
	if !errors.Is(err, hostport.ErrConflict) {
		t.Fatalf("partial scrub err = %v, want ErrConflict", err)
	}
	if partial.Deleted != 2 || partial.Removed != 2 || partial.Txns != 1 {
		t.Fatalf("partial stats = %+v, want 2 deleted in 1 txn", partial)
	}
	resumed, err := hostport.ScrubTenant(ctx, st, "alpha", "", 0, 2)
	if err != nil {
		t.Fatalf("resumed scrub error: %v", err)
	}
	if resumed.Deleted != 3 || resumed.Removed != 3 || resumed.Txns != 2 {
		t.Fatalf("resumed stats = %+v, want 3 deleted in 2 txns", resumed)
	}
	done, err := hostport.ScrubTenant(ctx, st, "alpha", "", 0, 2)
	if err != nil || done.Removed != 0 {
		t.Fatalf("final scrub stats=%+v err=%v", done, err)
	}

	// Corrupt record fails closed.
	ok, _, err := st.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/sys/host-ports/n1/tcp/13000", Value: []byte(`{"$lkal":"0.1","bindings":{}}`)}})
	if err != nil || !ok {
		t.Fatalf("seed corrupt record: ok=%v err=%v", ok, err)
	}
	if _, err := hostport.ScrubTenant(ctx, st, "alpha", "", 0, 4); !errors.Is(err, hostport.ErrCorruptRecord) {
		t.Fatalf("corrupt record err = %v, want ErrCorruptRecord", err)
	}

	// Invalid arguments fail closed.
	if _, err := hostport.ScrubTenant(ctx, nil, "alpha", "", 0, 4); !errors.Is(err, hostport.ErrInvalidInput) {
		t.Fatalf("nil store err = %v, want ErrInvalidInput", err)
	}
	if _, err := hostport.ScrubTenant(ctx, st, "BAD", "", 0, 4); !errors.Is(err, hostport.ErrInvalidInput) {
		t.Fatalf("invalid tenant err = %v, want ErrInvalidInput", err)
	}
	if _, err := hostport.ScrubTenant(ctx, st, "alpha", "", 1, 4); !errors.Is(err, hostport.ErrInvalidInput) {
		t.Fatalf("modRev without tenantKey err = %v, want ErrInvalidInput", err)
	}
	if _, err := hostport.ScrubTenant(ctx, st, "alpha", "/sys/tenants/alpha", 0, 4); !errors.Is(err, hostport.ErrInvalidInput) {
		t.Fatalf("zero modRev with tenantKey err = %v, want ErrInvalidInput", err)
	}
}

type hookAfterFirstTxnStore struct {
	store.Store
	rangeCalls int
	triggered  bool
	onFirstTxn func(ctx context.Context) error
}

func (s *hookAfterFirstTxnStore) Range(ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error) {
	s.rangeCalls++
	return s.Store.Range(ctx, prefix, atRev, limit, cont)
}

func (s *hookAfterFirstTxnStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	ok, rev, err := s.Store.Txn(ctx, cmps, ops)
	if err == nil && ok && !s.triggered && s.onFirstTxn != nil {
		s.triggered = true
		if hookErr := s.onFirstTxn(ctx); hookErr != nil {
			return false, 0, hookErr
		}
	}
	return ok, rev, err
}

func TestScrubTenantMultiPageConcurrentPeerAndCompaction(t *testing.T) {
	ctx := t.Context()
	base := memstore.New()
	tenantKey := "/sys/tenants/alpha"
	ok, termRev, err := base.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: tenantKey, Value: []byte(`{"$lkal":"0.1","state":"terminating"}`)}})
	if err != nil || !ok {
		t.Fatalf("seed tenant key: ok=%v err=%v", ok, err)
	}

	const totalKeys = 300
	for i := range totalKeys - 1 {
		k := fmt.Sprintf("/sys/host-ports/n1/tcp/%d", 10000+i)
		mustPutRecord(t, ctx, base, k, hostport.Record{
			Bindings: map[string]hostport.Binding{
				"127.0.0.1": {Tenant: "alpha", Unit: "web", UnitUID: "u-alpha", PlacementEpoch: 1, ContainerPort: 80},
			},
		})
	}
	page2SharedKey := fmt.Sprintf("/sys/host-ports/n1/tcp/%d", 10000+totalKeys-1)
	mustPutRecord(t, ctx, base, page2SharedKey, hostport.Record{
		Bindings: map[string]hostport.Binding{
			"127.0.0.1": {Tenant: "alpha", Unit: "web", UnitUID: "u-alpha", PlacementEpoch: 1, ContainerPort: 80},
			"fd00::1":   {Tenant: "beta", Unit: "api", UnitUID: "u-beta", PlacementEpoch: 1, ContainerPort: 443},
		},
	})

	wrapped := &hookAfterFirstTxnStore{
		Store: base,
		onFirstTxn: func(ctx context.Context) error {
			updatedRaw, err := hostport.EncodeRecord(hostport.Record{
				Bindings: map[string]hostport.Binding{
					"127.0.0.1": {Tenant: "alpha", Unit: "web", UnitUID: "u-alpha", PlacementEpoch: 1, ContainerPort: 80},
					"fd00::1":   {Tenant: "beta", Unit: "api", UnitUID: "u-beta", PlacementEpoch: 2, ContainerPort: 8443},
					"fd00::2":   {Tenant: "beta", Unit: "worker", UnitUID: "u-beta-2", PlacementEpoch: 1, ContainerPort: 8444},
				},
			})
			if err != nil {
				return err
			}
			ok, rev, err := base.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: page2SharedKey, Value: updatedRaw}})
			if err != nil || !ok {
				return fmt.Errorf("concurrent peer update failed: ok=%v err=%v", ok, err)
			}
			return base.Compact(ctx, rev)
		},
	}

	stats, err := hostport.ScrubTenant(ctx, wrapped, "alpha", tenantKey, termRev, 256)
	if err != nil {
		t.Fatalf("ScrubTenant multi-page error: %v", err)
	}
	if !wrapped.triggered || wrapped.rangeCalls < 2 {
		t.Fatalf("expected multi-page scan with hook triggered, got triggered=%v rangeCalls=%d", wrapped.triggered, wrapped.rangeCalls)
	}
	if stats.Scanned != totalKeys || stats.Deleted != totalKeys-1 || stats.Updated != 1 || stats.Removed != totalKeys || stats.Txns != 2 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	kvs, _, _, err := base.Range(ctx, hostport.HostPortsPrefix, 0, 0, "")
	if err != nil {
		t.Fatalf("Range remaining: %v", err)
	}
	if len(kvs) != 1 || kvs[0].Key != page2SharedKey {
		t.Fatalf("remaining keys = %d, want only %s", len(kvs), page2SharedKey)
	}
	rec, err := hostport.DecodeRecord(kvs[0].Value)
	if err != nil {
		t.Fatalf("DecodeRecord(%s): %v", page2SharedKey, err)
	}
	if len(rec.Bindings) != 2 || rec.Bindings["fd00::1"].ContainerPort != 8443 || rec.Bindings["fd00::2"].ContainerPort != 8444 {
		t.Fatalf("concurrent peer update not preserved: %+v", rec.Bindings)
	}
}

func TestParseListenAddr(t *testing.T) {
	valid := []struct {
		name     string
		proto    hostport.Protocol
		addr     string
		wantPort uint16
	}{
		{name: "healthListen.addr", proto: hostport.ProtocolTCP, addr: "127.0.0.1:10447", wantPort: 10447},
		{name: "liveness.listenAddr", proto: hostport.ProtocolTCP, addr: "[::1]:10445", wantPort: 10445},
		{name: "logs.listenAddr", proto: hostport.ProtocolTCP, addr: "0.0.0.0:10446", wantPort: 10446},
		{name: "dns", proto: hostport.ProtocolUDP, addr: ":53", wantPort: 53},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			got, err := hostport.ParseListenAddr(tc.name, tc.proto, tc.addr)
			if err != nil {
				t.Fatalf("ParseListenAddr(%q, %q, %q) unexpected error: %v", tc.name, tc.proto, tc.addr, err)
			}
			want := hostport.ListenPort{Name: tc.name, Proto: tc.proto, Port: tc.wantPort}
			if got != want {
				t.Fatalf("ParseListenAddr = %+v, want %+v", got, want)
			}
		})
	}

	invalid := []struct {
		name  string
		proto hostport.Protocol
		addr  string
		want  error
	}{
		{name: "empty_addr", proto: hostport.ProtocolTCP, addr: "", want: hostport.ErrInvalidInput},
		{name: "missing_port", proto: hostport.ProtocolTCP, addr: "127.0.0.1", want: hostport.ErrInvalidInput},
		{name: "zero_port", proto: hostport.ProtocolTCP, addr: "127.0.0.1:0", want: hostport.ErrInvalidPort},
		{name: "leading_zero_port", proto: hostport.ProtocolTCP, addr: "127.0.0.1:080", want: hostport.ErrInvalidPort},
		{name: "port_overflow", proto: hostport.ProtocolTCP, addr: "127.0.0.1:65536", want: hostport.ErrInvalidPort},
		{name: "named_service_port", proto: hostport.ProtocolTCP, addr: "127.0.0.1:http", want: hostport.ErrInvalidPort},
		{name: "bad_proto", proto: "sctp", addr: "127.0.0.1:10447", want: hostport.ErrInvalidProtocol},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := hostport.ParseListenAddr(tc.name, tc.proto, tc.addr); !errors.Is(err, tc.want) {
				t.Fatalf("ParseListenAddr(%s) err = %v, want %v", tc.name, err, tc.want)
			}
		})
	}
}

func TestAllowedRangesValidateNoListenOverlap(t *testing.T) {
	nodeListeners := []hostport.ListenPort{
		{Name: "network.wireguard.listenPort", Proto: hostport.ProtocolUDP, Port: 51820},
		{Name: "liveness.listenAddr", Proto: hostport.ProtocolTCP, Port: 10445},
		{Name: "logs.listenAddr", Proto: hostport.ProtocolTCP, Port: 10446},
		{Name: "healthListen.addr", Proto: hostport.ProtocolTCP, Port: 10447},
		{Name: "dns", Proto: hostport.ProtocolUDP, Port: 53},
		{Name: "dns", Proto: hostport.ProtocolTCP, Port: 53},
	}

	cases := []struct {
		name      string
		ranges    hostport.AllowedRanges
		listeners []hostport.ListenPort
		wantErr   error
	}{
		{
			name:      "nil_ranges_with_listeners_ok",
			ranges:    nil,
			listeners: nodeListeners,
		},
		{
			name:      "empty_ranges_with_listeners_ok",
			ranges:    hostport.AllowedRanges{},
			listeners: nodeListeners,
		},
		{
			name: "disjoint_and_adjacent_boundaries_ok",
			ranges: hostport.AllowedRanges{
				"below-dns":  {Min: 1, Max: 52},
				"above-dns":  {Min: 54, Max: 10444},
				"above-mgmt": {Min: 10448, Max: 51819},
				"above-wg":   {Min: 51821, Max: 65535},
			},
			listeners: nodeListeners,
		},
		{
			name: "different_protocol_on_same_port_ok",
			ranges: hostport.AllowedRanges{
				"wg-tcp-only":   {Min: 51820, Max: 51820, Protocols: []hostport.Protocol{hostport.ProtocolTCP}},
				"mgmt-udp-only": {Min: 10445, Max: 10447, Protocols: []hostport.Protocol{hostport.ProtocolUDP}},
			},
			listeners: nodeListeners,
		},
		{
			name: "overlap_wireguard_udp_explicit",
			ranges: hostport.AllowedRanges{
				"wg": {Min: 51800, Max: 51820, Protocols: []hostport.Protocol{hostport.ProtocolUDP}},
			},
			listeners: nodeListeners,
			wantErr:   hostport.ErrListenPortOverlap,
		},
		{
			name: "overlap_wireguard_udp_omitted_protocols",
			ranges: hostport.AllowedRanges{
				"wg": {Min: 51820, Max: 51900},
			},
			listeners: nodeListeners,
			wantErr:   hostport.ErrListenPortOverlap,
		},
		{
			name: "overlap_liveness_tcp",
			ranges: hostport.AllowedRanges{
				"app": {Min: 10400, Max: 10445, Protocols: []hostport.Protocol{hostport.ProtocolTCP}},
			},
			listeners: nodeListeners,
			wantErr:   hostport.ErrListenPortOverlap,
		},
		{
			name: "overlap_logs_tcp",
			ranges: hostport.AllowedRanges{
				"app": {Min: 10446, Max: 10446, Protocols: []hostport.Protocol{hostport.ProtocolTCP}},
			},
			listeners: nodeListeners,
			wantErr:   hostport.ErrListenPortOverlap,
		},
		{
			name: "overlap_health_tcp_omitted_protocols",
			ranges: hostport.AllowedRanges{
				"app": {Min: 10447, Max: 10500},
			},
			listeners: nodeListeners,
			wantErr:   hostport.ErrListenPortOverlap,
		},
		{
			name: "overlap_dns_tcp",
			ranges: hostport.AllowedRanges{
				"dns-tcp": {Min: 53, Max: 53, Protocols: []hostport.Protocol{hostport.ProtocolTCP}},
			},
			listeners: nodeListeners,
			wantErr:   hostport.ErrListenPortOverlap,
		},
		{
			name: "overlap_dns_udp",
			ranges: hostport.AllowedRanges{
				"dns-udp": {Min: 53, Max: 53, Protocols: []hostport.Protocol{hostport.ProtocolUDP}},
			},
			listeners: nodeListeners,
			wantErr:   hostport.ErrListenPortOverlap,
		},
		{
			name: "invalid_ranges_fails_closed_even_without_listeners",
			ranges: hostport.AllowedRanges{
				"bad": {Min: 90, Max: 80},
			},
			listeners: nil,
			wantErr:   hostport.ErrInvalidPort,
		},
		{
			name:   "invalid_listener_port_zero_fails_closed_even_with_nil_ranges",
			ranges: nil,
			listeners: []hostport.ListenPort{
				{Name: "bad", Proto: hostport.ProtocolTCP, Port: 0},
			},
			wantErr: hostport.ErrInvalidPort,
		},
		{
			name:   "invalid_listener_protocol_fails_closed",
			ranges: hostport.AllowedRanges{},
			listeners: []hostport.ListenPort{
				{Name: "bad", Proto: "sctp", Port: 10447},
			},
			wantErr: hostport.ErrInvalidProtocol,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.ranges.ValidateNoListenOverlap(tc.listeners)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("ValidateNoListenOverlap() unexpected error: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ValidateNoListenOverlap() err = %v, want %v", err, tc.wantErr)
			}
		})
	}
}
