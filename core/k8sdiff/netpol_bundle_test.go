package k8sdiff

import (
	"context"
	"reflect"
	"testing"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/netpol"
	"github.com/Kaikei-e/Nayutar/core/resource/orderedset"
)

func mustParsePrefix(t *testing.T, cidr string) netpol.Prefix {
	t.Helper()
	p, err := netpol.ParsePrefix(cidr)
	if err != nil {
		t.Fatalf("netpol.ParsePrefix(%q): %v", cidr, err)
	}
	return p
}

func makeNetpolRuleRecord(name string, dir netpol.Direction, peerTenant string, proto netpol.RuleProto, portMin, portMax int64) lkal.Record {
	fields := []lkal.Field{
		{Key: "name", Value: lkal.String(name)},
		{Key: "direction", Value: lkal.Enum(dir)},
		{Key: "peerTenant", Value: lkal.String(peerTenant)},
		{Key: "protocol", Value: lkal.Enum(proto)},
	}
	if portMin > 0 && portMax >= portMin {
		fields = append(fields, lkal.Field{
			Key: "ports",
			Value: lkal.Record{Fields: []lkal.Field{
				{Key: "min", Value: lkal.Int(portMin)},
				{Key: "max", Value: lkal.Int(portMax)},
			}},
		})
	}
	return lkal.Record{Fields: fields}
}

func makeNetpolDoc(t *testing.T, name string, intra netpol.IntraTenantMode, rules []lkal.Record) lkal.Record {
	t.Helper()
	specFields := []lkal.Field{}
	if intra != "" {
		specFields = append(specFields, lkal.Field{Key: "intraTenant", Value: lkal.Enum(intra)})
	}
	if len(rules) > 0 {
		rulesRec, err := orderedset.FromKeyedSlice(rules, "name")
		if err != nil {
			t.Fatalf("orderedset.FromKeyedSlice(%s): %v", name, err)
		}
		specFields = append(specFields, lkal.Field{Key: "rules", Value: rulesRec})
	}
	return lkal.Record{Fields: []lkal.Field{
		{
			Key: "meta",
			Value: lkal.Record{Fields: []lkal.Field{
				{Key: "group", Value: lkal.String(netpol.ResourceGroup)},
				{Key: "kind", Value: lkal.String(netpol.ResourceKind)},
				{Key: "name", Value: lkal.String(name)},
			}},
		},
		{Key: "spec", Value: lkal.Record{Fields: specFields}},
	}}
}

func TestDeriveNetpolBundleLKALRoundTrip(t *testing.T) {
	cases := []struct {
		name  string
		decls func(t *testing.T) []NetpolTenantDecl
		want  func(t *testing.T) netpol.PolicyBundle
	}{
		{
			name: "single tenant intra-tenant allow",
			decls: func(t *testing.T) []NetpolTenantDecl {
				return []NetpolTenantDecl{
					{
						Tenant: "tenant-a",
						CIDRs:  []string{"10.200.1.0/24"},
						Doc:    makeNetpolDoc(t, "intra-allow", netpol.IntraTenantAllow, nil),
					},
				}
			},
			want: func(t *testing.T) netpol.PolicyBundle {
				return netpol.PolicyBundle{
					Tenants: []netpol.TenantPolicy{
						{
							Tenant:      "tenant-a",
							IntraTenant: netpol.IntraTenantAllow,
							CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.200.1.0/24")},
						},
					},
				}
			},
		},
		{
			name: "two tenants mutual allow",
			decls: func(t *testing.T) []NetpolTenantDecl {
				return []NetpolTenantDecl{
					{
						Tenant: "tenant-b",
						CIDRs:  []string{"10.201.2.0/24"},
						Doc: makeNetpolDoc(t, "allow-from-a", netpol.IntraTenantDeny, []lkal.Record{
							makeNetpolRuleRecord("in-a", netpol.DirectionIngress, "tenant-a", netpol.RuleProtoTCP, 8080, 8080),
						}),
					},
					{
						Tenant: "tenant-a",
						CIDRs:  []string{"10.201.1.0/24"},
						Doc: makeNetpolDoc(t, "allow-to-b", netpol.IntraTenantAllow, []lkal.Record{
							makeNetpolRuleRecord("out-b", netpol.DirectionEgress, "tenant-b", netpol.RuleProtoTCP, 8080, 8080),
						}),
					},
				}
			},
			want: func(t *testing.T) netpol.PolicyBundle {
				return netpol.PolicyBundle{
					Tenants: []netpol.TenantPolicy{
						{
							Tenant:      "tenant-a",
							IntraTenant: netpol.IntraTenantAllow,
							CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.201.1.0/24")},
							Rules: []netpol.Rule{
								{
									Order:      orderedset.Step,
									Direction:  netpol.DirectionEgress,
									PeerKind:   netpol.PeerKindTenant,
									PeerTenant: "tenant-b",
									Protocol:   netpol.RuleProtoTCP,
									HasPorts:   true,
									PortMin:    8080,
									PortMax:    8080,
								},
							},
						},
						{
							Tenant:      "tenant-b",
							IntraTenant: netpol.IntraTenantDeny,
							CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.201.2.0/24")},
							Rules: []netpol.Rule{
								{
									Order:      orderedset.Step,
									Direction:  netpol.DirectionIngress,
									PeerKind:   netpol.PeerKindTenant,
									PeerTenant: "tenant-a",
									Protocol:   netpol.RuleProtoTCP,
									HasPorts:   true,
									PortMin:    8080,
									PortMax:    8080,
								},
							},
						},
					},
				}
			},
		},
		{
			name: "one-sided allow",
			decls: func(t *testing.T) []NetpolTenantDecl {
				return []NetpolTenantDecl{
					{
						Tenant: "tenant-a",
						CIDRs:  []string{"10.202.1.0/24"},
						Doc: makeNetpolDoc(t, "egress-only", netpol.IntraTenantDeny, []lkal.Record{
							makeNetpolRuleRecord("out-b", netpol.DirectionEgress, "tenant-b", netpol.RuleProtoTCP, 8080, 8080),
						}),
					},
					{
						Tenant: "tenant-b",
						CIDRs:  []string{"10.202.2.0/24"},
						Doc:    makeNetpolDoc(t, "no-ingress", netpol.IntraTenantDeny, nil),
					},
				}
			},
			want: func(t *testing.T) netpol.PolicyBundle {
				return netpol.PolicyBundle{
					Tenants: []netpol.TenantPolicy{
						{
							Tenant:      "tenant-a",
							IntraTenant: netpol.IntraTenantDeny,
							CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.202.1.0/24")},
							Rules: []netpol.Rule{
								{
									Order:      orderedset.Step,
									Direction:  netpol.DirectionEgress,
									PeerKind:   netpol.PeerKindTenant,
									PeerTenant: "tenant-b",
									Protocol:   netpol.RuleProtoTCP,
									HasPorts:   true,
									PortMin:    8080,
									PortMax:    8080,
								},
							},
						},
						{
							Tenant:      "tenant-b",
							IntraTenant: netpol.IntraTenantDeny,
							CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.202.2.0/24")},
						},
					},
				}
			},
		},
		{
			name: "port ranges",
			decls: func(t *testing.T) []NetpolTenantDecl {
				return []NetpolTenantDecl{
					{
						Tenant: "tenant-a",
						CIDRs:  []string{"10.203.1.0/24"},
						Doc: makeNetpolDoc(t, "egress-range", netpol.IntraTenantDeny, []lkal.Record{
							makeNetpolRuleRecord("range-out", netpol.DirectionEgress, "tenant-b", netpol.RuleProtoTCP, 8080, 8082),
						}),
					},
					{
						Tenant: "tenant-b",
						CIDRs:  []string{"10.203.2.0/24"},
						Doc: makeNetpolDoc(t, "ingress-range", netpol.IntraTenantDeny, []lkal.Record{
							makeNetpolRuleRecord("range-in", netpol.DirectionIngress, "tenant-a", netpol.RuleProtoTCP, 8080, 8082),
						}),
					},
				}
			},
			want: func(t *testing.T) netpol.PolicyBundle {
				return netpol.PolicyBundle{
					Tenants: []netpol.TenantPolicy{
						{
							Tenant:      "tenant-a",
							IntraTenant: netpol.IntraTenantDeny,
							CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.203.1.0/24")},
							Rules: []netpol.Rule{
								{
									Order:      orderedset.Step,
									Direction:  netpol.DirectionEgress,
									PeerKind:   netpol.PeerKindTenant,
									PeerTenant: "tenant-b",
									Protocol:   netpol.RuleProtoTCP,
									HasPorts:   true,
									PortMin:    8080,
									PortMax:    8082,
								},
							},
						},
						{
							Tenant:      "tenant-b",
							IntraTenant: netpol.IntraTenantDeny,
							CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.203.2.0/24")},
							Rules: []netpol.Rule{
								{
									Order:      orderedset.Step,
									Direction:  netpol.DirectionIngress,
									PeerKind:   netpol.PeerKindTenant,
									PeerTenant: "tenant-a",
									Protocol:   netpol.RuleProtoTCP,
									HasPorts:   true,
									PortMin:    8080,
									PortMax:    8082,
								},
							},
						},
					},
				}
			},
		},
		{
			name: "omitted intraTenant defaults to allow on decode",
			decls: func(t *testing.T) []NetpolTenantDecl {
				return []NetpolTenantDecl{
					{
						Tenant: "tenant-a",
						CIDRs:  []string{"10.204.1.0/24"},
						Doc:    makeNetpolDoc(t, "default-intra", "", nil),
					},
				}
			},
			want: func(t *testing.T) netpol.PolicyBundle {
				return netpol.PolicyBundle{
					Tenants: []netpol.TenantPolicy{
						{
							Tenant:      "tenant-a",
							IntraTenant: netpol.IntraTenantAllow,
							CIDRs:       []netpol.Prefix{mustParsePrefix(t, "10.204.1.0/24")},
						},
					},
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := DeriveNetpolBundleLKAL(tc.decls(t))
			if err != nil {
				t.Fatalf("DeriveNetpolBundleLKAL() error = %v", err)
			}
			got, err := netpol.DecodeBundle(tc.name+".lkal", raw)
			if err != nil {
				t.Fatalf("netpol.DecodeBundle() error = %v", err)
			}
			want := tc.want(t)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("decoded bundle mismatch:\ngot:  %+v\nwant: %+v", got, want)
			}
		})
	}
}

func TestDeriveNetpolBundleLKALErrors(t *testing.T) {
	validDoc := makeNetpolDoc(t, "valid", netpol.IntraTenantAllow, nil)
	cases := []struct {
		name  string
		decls []NetpolTenantDecl
	}{
		{
			name:  "empty declaration list",
			decls: nil,
		},
		{
			name: "empty tenant name",
			decls: []NetpolTenantDecl{
				{Tenant: "", CIDRs: []string{"10.200.1.0/24"}, Doc: validDoc},
			},
		},
		{
			name: "duplicate tenant",
			decls: []NetpolTenantDecl{
				{Tenant: "tenant-a", CIDRs: []string{"10.200.1.0/24"}, Doc: validDoc},
				{Tenant: "tenant-a", CIDRs: []string{"10.200.2.0/24"}, Doc: validDoc},
			},
		},
		{
			name: "empty cidrs",
			decls: []NetpolTenantDecl{
				{Tenant: "tenant-a", CIDRs: nil, Doc: validDoc},
			},
		},
		{
			name: "missing meta record",
			decls: []NetpolTenantDecl{
				{
					Tenant: "tenant-a",
					CIDRs:  []string{"10.200.1.0/24"},
					Doc: lkal.Record{Fields: []lkal.Field{
						{Key: "spec", Value: lkal.Record{}},
					}},
				},
			},
		},
		{
			name: "wrong meta group",
			decls: []NetpolTenantDecl{
				{
					Tenant: "tenant-a",
					CIDRs:  []string{"10.200.1.0/24"},
					Doc: lkal.Record{Fields: []lkal.Field{
						{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
							{Key: "group", Value: lkal.String("work.nayutar")},
							{Key: "kind", Value: lkal.String(netpol.ResourceKind)},
						}}},
						{Key: "spec", Value: lkal.Record{}},
					}},
				},
			},
		},
		{
			name: "wrong meta kind",
			decls: []NetpolTenantDecl{
				{
					Tenant: "tenant-a",
					CIDRs:  []string{"10.200.1.0/24"},
					Doc: lkal.Record{Fields: []lkal.Field{
						{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
							{Key: "group", Value: lkal.String(netpol.ResourceGroup)},
							{Key: "kind", Value: lkal.String("unit")},
						}}},
						{Key: "spec", Value: lkal.Record{}},
					}},
				},
			},
		},
		{
			name: "missing spec record",
			decls: []NetpolTenantDecl{
				{
					Tenant: "tenant-a",
					CIDRs:  []string{"10.200.1.0/24"},
					Doc: lkal.Record{Fields: []lkal.Field{
						{Key: "meta", Value: lkal.Record{Fields: []lkal.Field{
							{Key: "group", Value: lkal.String(netpol.ResourceGroup)},
							{Key: "kind", Value: lkal.String(netpol.ResourceKind)},
						}}},
					}},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DeriveNetpolBundleLKAL(tc.decls); err == nil {
				t.Fatalf("DeriveNetpolBundleLKAL(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func TestCompileNetpolBundleFromDecls(t *testing.T) {
	type flowCheck struct {
		src, dst string
		port     int
		cs       netpol.ConnState
		want     bool
	}
	cases := []struct {
		name   string
		decls  func(t *testing.T) []NetpolTenantDecl
		checks []flowCheck
	}{
		{
			name: "single tenant intra-tenant allow",
			decls: func(t *testing.T) []NetpolTenantDecl {
				return []NetpolTenantDecl{
					{
						Tenant: "tenant-a",
						CIDRs:  []string{"10.210.1.0/24"},
						Doc:    makeNetpolDoc(t, "intra", netpol.IntraTenantAllow, nil),
					},
				}
			},
			checks: []flowCheck{
				{src: "10.210.1.10", dst: "10.210.1.11", port: 8080, cs: netpol.ConnStateNew, want: true},
				{src: "10.210.1.10", dst: "10.210.2.10", port: 8080, cs: netpol.ConnStateNew, want: false},
			},
		},
		{
			name: "two tenants mutual allow",
			decls: func(t *testing.T) []NetpolTenantDecl {
				return []NetpolTenantDecl{
					{
						Tenant: "tenant-a",
						CIDRs:  []string{"10.211.1.0/24"},
						Doc: makeNetpolDoc(t, "a", netpol.IntraTenantDeny, []lkal.Record{
							makeNetpolRuleRecord("to-b", netpol.DirectionEgress, "tenant-b", netpol.RuleProtoTCP, 8080, 8080),
						}),
					},
					{
						Tenant: "tenant-b",
						CIDRs:  []string{"10.211.2.0/24"},
						Doc: makeNetpolDoc(t, "b", netpol.IntraTenantDeny, []lkal.Record{
							makeNetpolRuleRecord("from-a", netpol.DirectionIngress, "tenant-a", netpol.RuleProtoTCP, 8080, 8080),
						}),
					},
				}
			},
			checks: []flowCheck{
				{src: "10.211.1.10", dst: "10.211.2.10", port: 8080, cs: netpol.ConnStateNew, want: true},
				{src: "10.211.1.10", dst: "10.211.2.10", port: 8081, cs: netpol.ConnStateNew, want: false},
				{src: "10.211.2.10", dst: "10.211.1.10", port: 8080, cs: netpol.ConnStateNew, want: false},
				{src: "10.211.2.10", dst: "10.211.1.10", port: 40000, cs: netpol.ConnStateEstablished, want: true},
			},
		},
		{
			name: "one-sided allow denies cross-tenant flow",
			decls: func(t *testing.T) []NetpolTenantDecl {
				return []NetpolTenantDecl{
					{
						Tenant: "tenant-a",
						CIDRs:  []string{"10.212.1.0/24"},
						Doc: makeNetpolDoc(t, "a", netpol.IntraTenantDeny, []lkal.Record{
							makeNetpolRuleRecord("to-b", netpol.DirectionEgress, "tenant-b", netpol.RuleProtoTCP, 8080, 8080),
						}),
					},
					{
						Tenant: "tenant-b",
						CIDRs:  []string{"10.212.2.0/24"},
						Doc:    makeNetpolDoc(t, "b", netpol.IntraTenantDeny, nil),
					},
				}
			},
			checks: []flowCheck{
				{src: "10.212.1.10", dst: "10.212.2.10", port: 8080, cs: netpol.ConnStateNew, want: false},
			},
		},
		{
			name: "port range allows inclusive bounds only",
			decls: func(t *testing.T) []NetpolTenantDecl {
				return []NetpolTenantDecl{
					{
						Tenant: "tenant-a",
						CIDRs:  []string{"10.213.1.0/24"},
						Doc: makeNetpolDoc(t, "a", netpol.IntraTenantDeny, []lkal.Record{
							makeNetpolRuleRecord("range-out", netpol.DirectionEgress, "tenant-b", netpol.RuleProtoTCP, 8080, 8082),
						}),
					},
					{
						Tenant: "tenant-b",
						CIDRs:  []string{"10.213.2.0/24"},
						Doc: makeNetpolDoc(t, "b", netpol.IntraTenantDeny, []lkal.Record{
							makeNetpolRuleRecord("range-in", netpol.DirectionIngress, "tenant-a", netpol.RuleProtoTCP, 8080, 8082),
						}),
					},
				}
			},
			checks: []flowCheck{
				{src: "10.213.1.10", dst: "10.213.2.10", port: 8079, cs: netpol.ConnStateNew, want: false},
				{src: "10.213.1.10", dst: "10.213.2.10", port: 8080, cs: netpol.ConnStateNew, want: true},
				{src: "10.213.1.10", dst: "10.213.2.10", port: 8081, cs: netpol.ConnStateNew, want: true},
				{src: "10.213.1.10", dst: "10.213.2.10", port: 8082, cs: netpol.ConnStateNew, want: true},
				{src: "10.213.1.10", dst: "10.213.2.10", port: 8083, cs: netpol.ConnStateNew, want: false},
			},
		},
	}

	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cp, table, script, err := CompileNetpolBundleFromDecls(ctx, tc.name+".lkal", tc.decls(t))
			if err != nil {
				t.Fatalf("CompileNetpolBundleFromDecls() error = %v", err)
			}
			if cp == nil {
				t.Fatal("CompileNetpolBundleFromDecls() returned nil CompiledPolicy")
			}
			if script == "" {
				t.Fatal("CompileNetpolBundleFromDecls() returned empty nftables script")
			}
			for _, ck := range tc.checks {
				got, err := EvaluateNetpolTCP(cp, table, ck.src, ck.dst, ck.port, ck.cs)
				if err != nil {
					t.Fatalf("EvaluateNetpolTCP(%s->%s:%d %s) error = %v", ck.src, ck.dst, ck.port, ck.cs, err)
				}
				if got != ck.want {
					t.Errorf("EvaluateNetpolTCP(%s->%s:%d %s) = %v, want %v", ck.src, ck.dst, ck.port, ck.cs, got, ck.want)
				}
			}
		})
	}
}

func TestCompileNetpolBundleFromDeclsErrors(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name  string
		decls func(t *testing.T) []NetpolTenantDecl
	}{
		{
			name:  "empty declaration list",
			decls: func(t *testing.T) []NetpolTenantDecl { return nil },
		},
		{
			name: "invalid CIDR rejected by DecodeBundle",
			decls: func(t *testing.T) []NetpolTenantDecl {
				return []NetpolTenantDecl{
					{
						Tenant: "tenant-a",
						CIDRs:  []string{"not-a-cidr"},
						Doc:    makeNetpolDoc(t, "bad-cidr", netpol.IntraTenantAllow, nil),
					},
				}
			},
		},
		{
			name: "overlapping tenant CIDRs rejected",
			decls: func(t *testing.T) []NetpolTenantDecl {
				return []NetpolTenantDecl{
					{
						Tenant: "tenant-a",
						CIDRs:  []string{"10.220.1.0/24"},
						Doc:    makeNetpolDoc(t, "a", netpol.IntraTenantAllow, nil),
					},
					{
						Tenant: "tenant-b",
						CIDRs:  []string{"10.220.1.0/24"},
						Doc:    makeNetpolDoc(t, "b", netpol.IntraTenantAllow, nil),
					},
				}
			},
		},
		{
			name: "inverted port range rejected",
			decls: func(t *testing.T) []NetpolTenantDecl {
				badRule := lkal.Record{Fields: []lkal.Field{
					{Key: "name", Value: lkal.String("bad-ports")},
					{Key: "direction", Value: lkal.Enum(netpol.DirectionEgress)},
					{Key: "peerTenant", Value: lkal.String("tenant-b")},
					{Key: "protocol", Value: lkal.Enum(netpol.RuleProtoTCP)},
					{Key: "ports", Value: lkal.Record{Fields: []lkal.Field{
						{Key: "min", Value: lkal.Int(9000)},
						{Key: "max", Value: lkal.Int(8000)},
					}}},
				}}
				return []NetpolTenantDecl{
					{
						Tenant: "tenant-a",
						CIDRs:  []string{"10.221.1.0/24"},
						Doc:    makeNetpolDoc(t, "a", netpol.IntraTenantDeny, []lkal.Record{badRule}),
					},
					{
						Tenant: "tenant-b",
						CIDRs:  []string{"10.221.2.0/24"},
						Doc:    makeNetpolDoc(t, "b", netpol.IntraTenantDeny, nil),
					},
				}
			},
		},
		{
			name: "unknown peer tenant rejected by Compile",
			decls: func(t *testing.T) []NetpolTenantDecl {
				return []NetpolTenantDecl{
					{
						Tenant: "tenant-a",
						CIDRs:  []string{"10.222.1.0/24"},
						Doc: makeNetpolDoc(t, "a", netpol.IntraTenantDeny, []lkal.Record{
							makeNetpolRuleRecord("ghost", netpol.DirectionEgress, "missing-tenant", netpol.RuleProtoTCP, 8080, 8080),
						}),
					},
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, err := CompileNetpolBundleFromDecls(ctx, tc.name+".lkal", tc.decls(t)); err == nil {
				t.Fatalf("CompileNetpolBundleFromDecls(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func TestEvaluateNetpolTCPErrors(t *testing.T) {
	cp, table, _, err := CompileNetpolBundleFromDecls(context.Background(), "ip-err.lkal", []NetpolTenantDecl{
		{
			Tenant: "tenant-a",
			CIDRs:  []string{"10.225.1.0/24"},
			Doc:    makeNetpolDoc(t, "a", netpol.IntraTenantAllow, nil),
		},
	})
	if err != nil {
		t.Fatalf("CompileNetpolBundleFromDecls: %v", err)
	}
	cases := []struct {
		name     string
		src, dst string
	}{
		{name: "invalid srcIP", src: "bad-ip", dst: "10.225.1.10"},
		{name: "invalid dstIP", src: "10.225.1.10", dst: "bad-ip"},
		{name: "ipv6 srcIP", src: "fd00::1", dst: "10.225.1.10"},
		{name: "ipv6 dstIP", src: "10.225.1.10", dst: "fd00::2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := EvaluateNetpolTCP(cp, table, tc.src, tc.dst, 8080, netpol.ConnStateNew); err == nil {
				t.Fatalf("EvaluateNetpolTCP(%q, %q) succeeded, want error", tc.src, tc.dst)
			}
		})
	}
}
