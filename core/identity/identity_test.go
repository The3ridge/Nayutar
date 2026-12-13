package identity_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
)

func mustTD(t *testing.T, raw string) identity.TrustDomain {
	t.Helper()
	td, err := identity.ParseTrustDomain(raw)
	if err != nil {
		t.Fatalf("ParseTrustDomain(%q) unexpected error: %v", raw, err)
	}
	return td
}

func TestConstants(t *testing.T) {
	if identity.Scheme != "spiffe" {
		t.Fatalf("Scheme = %q, want %q", identity.Scheme, "spiffe")
	}
	if identity.MaxIDLen != 2048 {
		t.Fatalf("MaxIDLen = %d, want 2048", identity.MaxIDLen)
	}
	if identity.MaxTrustDomainLen != 255 {
		t.Fatalf("MaxTrustDomainLen = %d, want 255", identity.MaxTrustDomainLen)
	}
	if identity.MinUnitIDLen != 26 {
		t.Fatalf("MinUnitIDLen = %d, want 26", identity.MinUnitIDLen)
	}
	if identity.MaxGateIDLen != 333 {
		t.Fatalf("MaxGateIDLen = %d, want 333", identity.MaxGateIDLen)
	}
	if identity.MaxControllerIDLen != 339 {
		t.Fatalf("MaxControllerIDLen = %d, want 339", identity.MaxControllerIDLen)
	}
	if identity.MaxSchedulerIDLen != 338 {
		t.Fatalf("MaxSchedulerIDLen = %d, want 338", identity.MaxSchedulerIDLen)
	}
	if identity.MaxLiveIDLen != 333 {
		t.Fatalf("MaxLiveIDLen = %d, want 333", identity.MaxLiveIDLen)
	}
	if identity.MaxNodeIDLen != 333 {
		t.Fatalf("MaxNodeIDLen = %d, want 333", identity.MaxNodeIDLen)
	}
	if identity.MaxUserIDLen != 523 {
		t.Fatalf("MaxUserIDLen = %d, want 523", identity.MaxUserIDLen)
	}
	if identity.MaxUnitIDLen != 594 {
		t.Fatalf("MaxUnitIDLen = %d, want 594", identity.MaxUnitIDLen)
	}
	if identity.PrincipalTypeGate != "Nayutar::Gate" ||
		identity.PrincipalTypeController != "Nayutar::Controller" ||
		identity.PrincipalTypeScheduler != "Nayutar::Scheduler" ||
		identity.PrincipalTypeLive != "Nayutar::Live" ||
		identity.PrincipalTypeNode != "Nayutar::Node" ||
		identity.PrincipalTypeUser != "Nayutar::User" ||
		identity.PrincipalTypeUnit != "Nayutar::Unit" {
		t.Fatalf("unexpected principal type constants")
	}
	if identity.EntityTypeTenant != "Nayutar::Tenant" {
		t.Fatalf("EntityTypeTenant = %q, want %q", identity.EntityTypeTenant, "Nayutar::Tenant")
	}
	if identity.KindUnknown != 0 || identity.KindUnit != 1 {
		t.Fatalf("Kind values = (%d, %d), want (0, 1)", identity.KindUnknown, identity.KindUnit)
	}
	kindNames := []struct {
		k    identity.Kind
		want string
	}{
		{identity.KindUnknown, "unknown"},
		{identity.KindUnit, "unit"},
		{identity.KindGate, "gate"},
		{identity.KindController, "controller"},
		{identity.KindScheduler, "scheduler"},
		{identity.KindLive, "live"},
		{identity.KindNode, "node"},
		{identity.KindUser, "user"},
	}
	for _, tc := range kindNames {
		if tc.k.String() != tc.want {
			t.Fatalf("Kind(%d).String() = %q, want %q", tc.k, tc.k.String(), tc.want)
		}
	}
}

func TestParseTrustDomain(t *testing.T) {
	td255 := strings.Repeat("a", 255)
	td256 := strings.Repeat("a", 256)

	valid := []string{
		"a",
		"0",
		".",
		"..",
		"_",
		"-",
		"cluster.local",
		"prod-1.us_east.example.org",
		td255,
	}
	for _, raw := range valid {
		td, err := identity.ParseTrustDomain(raw)
		if err != nil {
			t.Errorf("ParseTrustDomain(%q) error = %v, want nil", raw, err)
			continue
		}
		if td.IsZero() {
			t.Errorf("ParseTrustDomain(%q).IsZero() = true, want false", raw)
		}
		if td.String() != raw {
			t.Errorf("ParseTrustDomain(%q).String() = %q, want %q", raw, td.String(), raw)
		}
	}

	invalid := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"256 bytes", td256},
		{"uppercase", "Cluster.local"},
		{"all uppercase", "CLUSTER.LOCAL"},
		{"userinfo", "user@cluster.local"},
		{"port", "cluster.local:443"},
		{"slash", "cluster.local/a"},
		{"query", "cluster.local?x=1"},
		{"fragment", "cluster.local#frag"},
		{"percent", "cluster%2elocal"},
		{"space", "cluster local"},
		{"tab", "cluster\tlocal"},
		{"newline", "cluster\nlocal"},
		{"nul", "cluster\x00local"},
		{"control", "cluster\x1flocal"},
		{"del", "cluster\x7flocal"},
		{"non-ascii utf8", "clüster.local"},
		{"invalid utf8", "cluster\xfflocal"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			td, err := identity.ParseTrustDomain(tc.raw)
			if !errors.Is(err, identity.ErrInvalidTrustDomain) {
				t.Fatalf("ParseTrustDomain(%q) err = %v, want ErrInvalidTrustDomain", tc.raw, err)
			}
			if !td.IsZero() || td.String() != "" {
				t.Fatalf("ParseTrustDomain(%q) returned non-zero %+v on error", tc.raw, td)
			}
		})
	}

	var zero identity.TrustDomain
	if !zero.IsZero() || zero.String() != "" {
		t.Fatalf("zero TrustDomain = (%v, %q), want (true, %q)", zero.IsZero(), zero.String(), "")
	}
}

func TestZeroID(t *testing.T) {
	var id identity.ID
	if !id.IsZero() {
		t.Fatal("zero ID.IsZero() = false, want true")
	}
	if !id.TrustDomain().IsZero() {
		t.Fatalf("zero ID.TrustDomain() = %q, want zero", id.TrustDomain())
	}
	if id.Kind() != identity.KindUnknown {
		t.Fatalf("zero ID.Kind() = %v, want KindUnknown", id.Kind())
	}
	if id.Tenant() != "" || id.Unit() != "" || id.Instance() != "" || id.Controller() != "" || id.Scheduler() != "" || id.Node() != "" || id.User() != "" || id.Path() != "" || id.String() != "" || id.ActorID() != "" {
		t.Fatalf("zero ID accessors non-empty: tenant=%q unit=%q instance=%q controller=%q scheduler=%q node=%q user=%q path=%q string=%q actor=%q",
			id.Tenant(), id.Unit(), id.Instance(), id.Controller(), id.Scheduler(), id.Node(), id.User(), id.Path(), id.String(), id.ActorID())
	}
	if p := id.Principal(); p != (identity.Principal{}) {
		t.Fatalf("zero ID.Principal() = %+v, want zero", p)
	}
	if id.IsTenantScoped() {
		t.Fatal("zero ID.IsTenantScoped() = true, want false")
	}
	if err := id.CheckTenant("acme"); !errors.Is(err, identity.ErrInvalidPrincipal) {
		t.Fatalf("zero ID.CheckTenant(acme) = %v, want ErrInvalidPrincipal", err)
	}
}

func TestNewUnitBoundsAndWorkloadDerivedNames(t *testing.T) {
	tdMin := mustTD(t, "a")
	idMin, err := identity.NewUnit(tdMin, "a", "a")
	if err != nil {
		t.Fatalf("NewUnit min error: %v", err)
	}
	if len(idMin.String()) != identity.MinUnitIDLen {
		t.Fatalf("len(min unit ID) = %d, want %d (%q)", len(idMin.String()), identity.MinUnitIDLen, idMin.String())
	}

	tdMax := mustTD(t, strings.Repeat("t", identity.MaxTrustDomainLen))
	tenantMax := strings.Repeat("a", 63)
	unitMax := strings.Repeat("u", 63) + "." + strings.Repeat("v", 63) + "." + strings.Repeat("w", 63) + "." + strings.Repeat("x", 61)
	if len(unitMax) != 253 {
		t.Fatalf("len(unitMax) = %d, want 253", len(unitMax))
	}
	idMax, err := identity.NewUnit(tdMax, tenantMax, unitMax)
	if err != nil {
		t.Fatalf("NewUnit max error: %v", err)
	}
	if len(idMax.String()) != identity.MaxUnitIDLen {
		t.Fatalf("len(max unit ID) = %d, want %d", len(idMax.String()), identity.MaxUnitIDLen)
	}
	if err := ownership.ValidateActorID(ownership.ActorID(idMax.ActorID())); err != nil {
		t.Fatalf("ValidateActorID(max) = %v, want nil", err)
	}

	// Single-label 253-byte unit is also a valid DNS subdomain under keyspace.ValidateName.
	td := mustTD(t, "cluster.local")
	unitSingle253 := strings.Repeat("z", 253)
	id253, err := identity.NewUnit(td, "acme", unitSingle253)
	if err != nil {
		t.Fatalf("NewUnit(253-byte single label) error: %v", err)
	}
	parsed253, err := identity.Parse(id253.String(), td)
	if err != nil || parsed253 != id253 {
		t.Fatalf("round trip 253-byte unit failed: got (%+v, %v), want %+v", parsed253, err, id253)
	}

	// A 59-byte workload name yields a 63-byte derived child unit name (<name>-999).
	wl59 := strings.Repeat("w", 59)
	derived63 := wl59 + "-999"
	if len(derived63) != 63 {
		t.Fatalf("len(derived63) = %d, want 63", len(derived63))
	}
	id63, err := identity.NewUnit(td, "acme", derived63)
	if err != nil {
		t.Fatalf("NewUnit(63-byte derived unit) error: %v", err)
	}
	if id63.Unit() != derived63 || id63.Path() != "/tenant/acme/unit/"+derived63 {
		t.Fatalf("unexpected derived unit fields: unit=%q path=%q", id63.Unit(), id63.Path())
	}
}

func TestNewUnitPrecedence(t *testing.T) {
	var zeroTD identity.TrustDomain
	td := mustTD(t, "cluster.local")

	cases := []struct {
		name   string
		td     identity.TrustDomain
		tenant string
		unit   string
		want   error
	}{
		{"zero td beats bad tenant and unit", zeroTD, "", "", identity.ErrInvalidTrustDomain},
		{"bad tenant beats bad unit", td, "Acme", "Bad_Unit", identity.ErrInvalidTenant},
		{"empty tenant", td, "", "web-0", identity.ErrInvalidTenant},
		{"tenant 64 bytes", td, strings.Repeat("a", 64), "web-0", identity.ErrInvalidTenant},
		{"tenant with dot", td, "a.b", "web-0", identity.ErrInvalidTenant},
		{"tenant leading dash", td, "-a", "web-0", identity.ErrInvalidTenant},
		{"tenant trailing dash", td, "a-", "web-0", identity.ErrInvalidTenant},
		{"empty unit", td, "acme", "", identity.ErrInvalidUnit},
		{"unit 254 bytes", td, "acme", strings.Repeat("a", 254), identity.ErrInvalidUnit},
		{"unit uppercase", td, "acme", "Web-0", identity.ErrInvalidUnit},
		{"unit underscore", td, "acme", "web_0", identity.ErrInvalidUnit},
		{"unit leading dot", td, "acme", ".web", identity.ErrInvalidUnit},
		{"unit trailing dot", td, "acme", "web.", identity.ErrInvalidUnit},
		{"unit double dot", td, "acme", "web..0", identity.ErrInvalidUnit},
		{"unit leading dash", td, "acme", "-web", identity.ErrInvalidUnit},
		{"unit trailing dash", td, "acme", "web-", identity.ErrInvalidUnit},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, err := identity.NewUnit(tc.td, tc.tenant, tc.unit)
			if !errors.Is(err, tc.want) {
				t.Fatalf("NewUnit(%q, %q, %q) err = %v, want %v", tc.td, tc.tenant, tc.unit, err, tc.want)
			}
			if !id.IsZero() {
				t.Fatalf("NewUnit returned non-zero ID on error: %+v", id)
			}
		})
	}
}

func TestParseValidAndBijection(t *testing.T) {
	cases := []struct {
		td     string
		tenant string
		unit   string
	}{
		{"a", "a", "a"},
		{"cluster.local", "acme", "web-0"},
		{"prod-1.us_east.example.org", "t-0", "ns.app-1.web-0"},
		{strings.Repeat("d", 255), strings.Repeat("t", 63), strings.Repeat("u", 253)},
		{"cluster.local", "acme", strings.Repeat("w", 59) + "-999"},
	}

	for _, tc := range cases {
		td := mustTD(t, tc.td)
		raw := "spiffe://" + tc.td + "/tenant/" + tc.tenant + "/unit/" + tc.unit
		id, err := identity.Parse(raw, td)
		if err != nil {
			t.Fatalf("Parse(%q) error = %v", raw, err)
		}
		if id.IsZero() {
			t.Fatalf("Parse(%q).IsZero() = true", raw)
		}
		if id.TrustDomain() != td {
			t.Fatalf("TrustDomain() = %q, want %q", id.TrustDomain(), td)
		}
		if id.Kind() != identity.KindUnit {
			t.Fatalf("Kind() = %v, want KindUnit", id.Kind())
		}
		if id.Tenant() != tc.tenant {
			t.Fatalf("Tenant() = %q, want %q", id.Tenant(), tc.tenant)
		}
		if id.Unit() != tc.unit {
			t.Fatalf("Unit() = %q, want %q", id.Unit(), tc.unit)
		}
		wantPath := "/tenant/" + tc.tenant + "/unit/" + tc.unit
		if id.Path() != wantPath {
			t.Fatalf("Path() = %q, want %q", id.Path(), wantPath)
		}
		if id.String() != raw {
			t.Fatalf("String() = %q, want %q", id.String(), raw)
		}
		if id.ActorID() != raw {
			t.Fatalf("ActorID() = %q, want %q", id.ActorID(), raw)
		}
		if err := ownership.ValidateActorID(ownership.ActorID(id.ActorID())); err != nil {
			t.Fatalf("ValidateActorID(%q) = %v", id.ActorID(), err)
		}
		if !id.IsTenantScoped() {
			t.Fatal("IsTenantScoped() = false, want true")
		}
		if err := id.CheckTenant(tc.tenant); err != nil {
			t.Fatalf("CheckTenant(%q) = %v, want nil", tc.tenant, err)
		}

		// Bijection round trips.
		rebuilt, err := identity.NewUnit(td, tc.tenant, tc.unit)
		if err != nil || rebuilt != id {
			t.Fatalf("NewUnit round trip = (%+v, %v), want %+v", rebuilt, err, id)
		}
		reparsed, err := identity.Parse(id.String(), id.TrustDomain())
		if err != nil || reparsed != id {
			t.Fatalf("Parse(id.String()) = (%+v, %v), want %+v", reparsed, err, id)
		}
		p := id.Principal()
		if p.Type != identity.PrincipalTypeUnit || p.ID != raw {
			t.Fatalf("Principal() = %+v, want {%q, %q}", p, identity.PrincipalTypeUnit, raw)
		}
		fromP, err := identity.FromPrincipal(p, td)
		if err != nil || fromP != id {
			t.Fatalf("FromPrincipal(id.Principal()) = (%+v, %v), want %+v", fromP, err, id)
		}
	}
}

func TestParseEdgeCasesAndPrecedence(t *testing.T) {
	var zeroTD identity.TrustDomain
	td := mustTD(t, "cluster.local")

	// Build exact 2048-byte and 2049-byte SPIFFE IDs with valid syntax.
	// "spiffe://cluster.local/" is 23 bytes.
	prefixSame := "spiffe://cluster.local/"
	seg2048 := prefixSame + strings.Repeat("a", identity.MaxIDLen-len(prefixSame))
	seg2049 := seg2048 + "a"
	if len(seg2048) != 2048 || len(seg2049) != 2049 {
		t.Fatalf("length setup failed: %d, %d", len(seg2048), len(seg2049))
	}

	prefixForeign := "spiffe://other.local/"
	foreign2048 := prefixForeign + strings.Repeat("a", identity.MaxIDLen-len(prefixForeign))
	foreign2049 := foreign2048 + "a"

	cases := []struct {
		name string
		raw  string
		td   identity.TrustDomain
		want error
	}{
		// Step 1: expectedTD invalid/zero takes precedence over everything.
		{"zero expectedTD on valid input", "spiffe://cluster.local/tenant/acme/unit/web", zeroTD, identity.ErrInvalidTrustDomain},
		{"zero expectedTD beats bad syntax", "not-a-uri", zeroTD, identity.ErrInvalidTrustDomain},
		{"zero expectedTD beats 2049 bytes", seg2049, zeroTD, identity.ErrInvalidTrustDomain},

		// Step 2: SPIFFE syntax and canonical form.
		{"empty string", "", td, identity.ErrInvalidSyntax},
		{"scheme only", "spiffe://", td, identity.ErrInvalidSyntax},
		{"single slash scheme", "spiffe:/cluster.local/tenant/acme/unit/web", td, identity.ErrInvalidSyntax},
		{"missing colon", "spiffe//cluster.local/tenant/acme/unit/web", td, identity.ErrInvalidSyntax},
		{"http scheme", "http://cluster.local/tenant/acme/unit/web", td, identity.ErrInvalidSyntax},
		{"uppercase scheme all", "SPIFFE://cluster.local/tenant/acme/unit/web", td, identity.ErrInvalidSyntax},
		{"mixed case scheme", "Spiffe://cluster.local/tenant/acme/unit/web", td, identity.ErrInvalidSyntax},
		{"leading space", " spiffe://cluster.local/tenant/acme/unit/web", td, identity.ErrInvalidSyntax},
		{"trailing space", "spiffe://cluster.local/tenant/acme/unit/web ", td, identity.ErrInvalidSyntax},
		{"empty trust domain with path", "spiffe:///tenant/acme/unit/web", td, identity.ErrInvalidSyntax},
		{"uppercase trust domain", "spiffe://Cluster.local/tenant/acme/unit/web", td, identity.ErrInvalidSyntax},
		{"trust domain 256 bytes", "spiffe://" + strings.Repeat("a", 256) + "/tenant/acme/unit/web", td, identity.ErrInvalidSyntax},
		{"userinfo in trust domain", "spiffe://user@cluster.local/tenant/acme/unit/web", td, identity.ErrInvalidSyntax},
		{"port in trust domain", "spiffe://cluster.local:443/tenant/acme/unit/web", td, identity.ErrInvalidSyntax},
		{"percent in trust domain", "spiffe://cluster%2elocal/tenant/acme/unit/web", td, identity.ErrInvalidSyntax},
		{"query in trust domain", "spiffe://cluster.local?a=b", td, identity.ErrInvalidSyntax},
		{"fragment in trust domain", "spiffe://cluster.local#frag", td, identity.ErrInvalidSyntax},
		{"trailing slash after trust domain", "spiffe://cluster.local/", td, identity.ErrInvalidSyntax},
		{"trailing slash after unit", "spiffe://cluster.local/tenant/acme/unit/web/", td, identity.ErrInvalidSyntax},
		{"empty segment double slash at start", "spiffe://cluster.local//tenant/acme/unit/web", td, identity.ErrInvalidSyntax},
		{"empty segment double slash in middle", "spiffe://cluster.local/tenant//unit/web", td, identity.ErrInvalidSyntax},
		{"empty segment between tenant and unit", "spiffe://cluster.local/tenant/acme//unit/web", td, identity.ErrInvalidSyntax},
		{"dot segment first", "spiffe://cluster.local/./tenant/acme/unit/web", td, identity.ErrInvalidSyntax},
		{"dotdot segment first", "spiffe://cluster.local/../tenant/acme/unit/web", td, identity.ErrInvalidSyntax},
		{"dot segment as tenant", "spiffe://cluster.local/tenant/./unit/web", td, identity.ErrInvalidSyntax},
		{"dotdot segment as tenant", "spiffe://cluster.local/tenant/../unit/web", td, identity.ErrInvalidSyntax},
		{"dot segment as unit", "spiffe://cluster.local/tenant/acme/unit/.", td, identity.ErrInvalidSyntax},
		{"dotdot segment as unit", "spiffe://cluster.local/tenant/acme/unit/..", td, identity.ErrInvalidSyntax},
		{"percent encoded lowercase a", "spiffe://cluster.local/tenant/%61cme/unit/web", td, identity.ErrInvalidSyntax},
		{"percent encoded slash lower", "spiffe://cluster.local/tenant/acme/unit/a%2fb", td, identity.ErrInvalidSyntax},
		{"percent encoded slash upper", "spiffe://cluster.local/tenant/acme/unit/a%2Fb", td, identity.ErrInvalidSyntax},
		{"percent encoded dot", "spiffe://cluster.local/tenant/acme/unit/%2e", td, identity.ErrInvalidSyntax},
		{"query in path", "spiffe://cluster.local/tenant/acme/unit/web?k=v", td, identity.ErrInvalidSyntax},
		{"fragment in path", "spiffe://cluster.local/tenant/acme/unit/web#top", td, identity.ErrInvalidSyntax},
		{"at-sign in path", "spiffe://cluster.local/tenant/acme/unit/web@1", td, identity.ErrInvalidSyntax},
		{"colon in path", "spiffe://cluster.local/tenant/acme/unit/web:1", td, identity.ErrInvalidSyntax},
		{"space in path", "spiffe://cluster.local/tenant/acme/unit/web 0", td, identity.ErrInvalidSyntax},
		{"nul byte in path", "spiffe://cluster.local/tenant/acme/unit/web\x00", td, identity.ErrInvalidSyntax},
		{"control byte in path", "spiffe://cluster.local/tenant/acme/unit/web\x01", td, identity.ErrInvalidSyntax},
		{"del byte in path", "spiffe://cluster.local/tenant/acme/unit/web\x7f", td, identity.ErrInvalidSyntax},
		{"non-ascii utf8 in path", "spiffe://cluster.local/tenant/acme/unit/wéb", td, identity.ErrInvalidSyntax},
		{"non-ascii utf8 in tenant", "spiffe://cluster.local/tenant/α/unit/web", td, identity.ErrInvalidSyntax},
		{"invalid utf8 bytes", "spiffe://cluster.local/tenant/acme/unit/\xff", td, identity.ErrInvalidSyntax},
		{"2049 bytes same td", seg2049, td, identity.ErrInvalidSyntax},
		{"2049 bytes foreign td syntax beats foreign", foreign2049, td, identity.ErrInvalidSyntax},
		{"foreign td with query syntax beats foreign", "spiffe://other.local/tenant/acme/unit/web?x=1", td, identity.ErrInvalidSyntax},
		{"foreign td with trailing slash syntax beats foreign", "spiffe://other.local/tenant/acme/unit/web/", td, identity.ErrInvalidSyntax},
		{"foreign td with uppercase scheme syntax beats foreign", "SPIFFE://other.local/tenant/acme/unit/web", td, identity.ErrInvalidSyntax},

		// Step 3: Foreign trust domain beats unknown kind / empty path / invalid tenant / invalid unit.
		{"foreign td valid unit path", "spiffe://other.local/tenant/acme/unit/web", td, identity.ErrForeignTrustDomain},
		{"foreign td empty path", "spiffe://other.local", td, identity.ErrForeignTrustDomain},
		{"foreign td reserved controller", "spiffe://other.local/controller/workload", td, identity.ErrForeignTrustDomain},
		{"foreign td invalid tenant and unit", "spiffe://other.local/tenant/Acme/unit/Bad_Unit", td, identity.ErrForeignTrustDomain},
		{"foreign td 2048 bytes valid syntax", foreign2048, td, identity.ErrForeignTrustDomain},
		{"foreign td 255 bytes valid syntax", "spiffe://" + strings.Repeat("b", 255) + "/tenant/acme/unit/web", td, identity.ErrForeignTrustDomain},

		// Step 4: Kind namespace (empty path, extra/missing segments, unknown kinds, case-sensitive literals).
		{"empty path same td", "spiffe://cluster.local", td, identity.ErrUnknownKind},
		{"unknown kind system", "spiffe://cluster.local/system/admin", td, identity.ErrUnknownKind},
		{"unit without tenant", "spiffe://cluster.local/unit/web", td, identity.ErrUnknownKind},
		{"uppercase Gate literal", "spiffe://cluster.local/Gate/g1", td, identity.ErrUnknownKind},
		{"uppercase Controller literal", "spiffe://cluster.local/Controller/workload", td, identity.ErrUnknownKind},
		{"uppercase Scheduler literal", "spiffe://cluster.local/Scheduler/default", td, identity.ErrUnknownKind},
		{"uppercase Live literal", "spiffe://cluster.local/Live/l1", td, identity.ErrUnknownKind},
		{"uppercase Node literal", "spiffe://cluster.local/Node/n1", td, identity.ErrUnknownKind},
		{"uppercase User literal", "spiffe://cluster.local/User/alice", td, identity.ErrUnknownKind},
		{"missing gate instance", "spiffe://cluster.local/gate", td, identity.ErrUnknownKind},
		{"extra segment after gate", "spiffe://cluster.local/gate/g1/extra", td, identity.ErrUnknownKind},
		{"extra segment after controller", "spiffe://cluster.local/controller/workload/extra", td, identity.ErrUnknownKind},
		{"extra segment after scheduler", "spiffe://cluster.local/scheduler/default/extra", td, identity.ErrUnknownKind},
		{"extra segment after live", "spiffe://cluster.local/live/l1/extra", td, identity.ErrUnknownKind},
		{"extra segment after node", "spiffe://cluster.local/node/n1/extra", td, identity.ErrUnknownKind},
		{"extra segment after user", "spiffe://cluster.local/user/alice/extra", td, identity.ErrUnknownKind},
		{"tenant subkind controller", "spiffe://cluster.local/tenant/acme/controller/x", td, identity.ErrUnknownKind},
		{"tenant subkind user", "spiffe://cluster.local/tenant/acme/user/alice", td, identity.ErrUnknownKind},
		{"tenant subkind invalid tenant still unknown kind", "spiffe://cluster.local/tenant/Acme/controller/x", td, identity.ErrUnknownKind},
		{"missing segments tenant only", "spiffe://cluster.local/tenant", td, identity.ErrUnknownKind},
		{"missing segments tenant and name", "spiffe://cluster.local/tenant/acme", td, identity.ErrUnknownKind},
		{"missing unit name", "spiffe://cluster.local/tenant/acme/unit", td, identity.ErrUnknownKind},
		{"extra segment after unit", "spiffe://cluster.local/tenant/acme/unit/web/extra", td, identity.ErrUnknownKind},
		{"uppercase Tenant literal", "spiffe://cluster.local/Tenant/acme/unit/web", td, identity.ErrUnknownKind},
		{"uppercase Unit literal", "spiffe://cluster.local/tenant/acme/Unit/web", td, identity.ErrUnknownKind},
		{"unreserved first segment", "spiffe://cluster.local/other/acme/unit/web", td, identity.ErrUnknownKind},
		{"2048 bytes same td unknown kind", seg2048, td, identity.ErrUnknownKind},

		// Step 5: Kind-specific parameter validation.
		{"gate 64 bytes", "spiffe://cluster.local/gate/" + strings.Repeat("a", 64), td, identity.ErrInvalidGate},
		{"gate with dot", "spiffe://cluster.local/gate/a.b", td, identity.ErrInvalidGate},
		{"gate uppercase", "spiffe://cluster.local/gate/Gate1", td, identity.ErrInvalidGate},
		{"controller reserved unit-placement", "spiffe://cluster.local/controller/unit-placement", td, identity.ErrInvalidController},
		{"controller reserved live", "spiffe://cluster.local/controller/live", td, identity.ErrInvalidController},
		{"controller 64 bytes", "spiffe://cluster.local/controller/" + strings.Repeat("a", 64), td, identity.ErrInvalidController},
		{"controller with dot", "spiffe://cluster.local/controller/a.b", td, identity.ErrInvalidController},
		{"scheduler 64 bytes", "spiffe://cluster.local/scheduler/" + strings.Repeat("a", 64), td, identity.ErrInvalidScheduler},
		{"scheduler with dot", "spiffe://cluster.local/scheduler/a.b", td, identity.ErrInvalidScheduler},
		{"live 64 bytes", "spiffe://cluster.local/live/" + strings.Repeat("a", 64), td, identity.ErrInvalidLive},
		{"live with dot", "spiffe://cluster.local/live/a.b", td, identity.ErrInvalidLive},
		{"node 64 bytes", "spiffe://cluster.local/node/" + strings.Repeat("a", 64), td, identity.ErrInvalidNode},
		{"node with dot", "spiffe://cluster.local/node/node.1", td, identity.ErrInvalidNode},
		{"user 254 bytes", "spiffe://cluster.local/user/" + strings.Repeat("a", 254), td, identity.ErrInvalidUser},
		{"user uppercase", "spiffe://cluster.local/user/Alice", td, identity.ErrInvalidUser},
		{"user double dot", "spiffe://cluster.local/user/a..b", td, identity.ErrInvalidUser},

		// Step 5 (unit): Tenant validation beats unit validation.
		{"uppercase tenant beats bad unit", "spiffe://cluster.local/tenant/Acme/unit/Bad_Unit", td, identity.ErrInvalidTenant},
		{"tenant 64 bytes", "spiffe://cluster.local/tenant/" + strings.Repeat("a", 64) + "/unit/web", td, identity.ErrInvalidTenant},
		{"tenant with dot", "spiffe://cluster.local/tenant/a.b/unit/web", td, identity.ErrInvalidTenant},
		{"tenant with underscore", "spiffe://cluster.local/tenant/a_b/unit/web", td, identity.ErrInvalidTenant},
		{"tenant leading dash", "spiffe://cluster.local/tenant/-acme/unit/web", td, identity.ErrInvalidTenant},
		{"tenant trailing dash", "spiffe://cluster.local/tenant/acme-/unit/web", td, identity.ErrInvalidTenant},
		{"tenant three dots", "spiffe://cluster.local/tenant/.../unit/web", td, identity.ErrInvalidTenant},

		// Step 6: Unit validation.
		{"unit 254 bytes", "spiffe://cluster.local/tenant/acme/unit/" + strings.Repeat("a", 254), td, identity.ErrInvalidUnit},
		{"unit uppercase", "spiffe://cluster.local/tenant/acme/unit/Web", td, identity.ErrInvalidUnit},
		{"unit underscore", "spiffe://cluster.local/tenant/acme/unit/web_0", td, identity.ErrInvalidUnit},
		{"unit leading dot", "spiffe://cluster.local/tenant/acme/unit/.web", td, identity.ErrInvalidUnit},
		{"unit trailing dot", "spiffe://cluster.local/tenant/acme/unit/web.", td, identity.ErrInvalidUnit},
		{"unit double dot", "spiffe://cluster.local/tenant/acme/unit/a..b", td, identity.ErrInvalidUnit},
		{"unit leading dash", "spiffe://cluster.local/tenant/acme/unit/-web", td, identity.ErrInvalidUnit},
		{"unit trailing dash", "spiffe://cluster.local/tenant/acme/unit/web-", td, identity.ErrInvalidUnit},
		{"unit three dots", "spiffe://cluster.local/tenant/acme/unit/...", td, identity.ErrInvalidUnit},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, err := identity.Parse(tc.raw, tc.td)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Parse(%q, %q) err = %v, want %v", tc.raw, tc.td, err, tc.want)
			}
			if !id.IsZero() {
				t.Fatalf("Parse returned non-zero ID on error: %+v", id)
			}
		})
	}
}

func TestFromPrincipalPrecedence(t *testing.T) {
	var zeroTD identity.TrustDomain
	td := mustTD(t, "cluster.local")
	validURI := "spiffe://cluster.local/tenant/acme/unit/web-0"

	id, err := identity.FromPrincipal(identity.Principal{Type: identity.PrincipalTypeUnit, ID: validURI}, td)
	if err != nil {
		t.Fatalf("FromPrincipal valid error: %v", err)
	}
	if id.String() != validURI || id.Tenant() != "acme" || id.Unit() != "web-0" {
		t.Fatalf("unexpected ID from FromPrincipal: %+v", id)
	}

	cases := []struct {
		name string
		p    identity.Principal
		td   identity.TrustDomain
		want error
	}{
		{"zero td beats empty principal", identity.Principal{}, zeroTD, identity.ErrInvalidTrustDomain},
		{"zero td beats unknown type", identity.Principal{Type: "Nayutar::User", ID: "alice"}, zeroTD, identity.ErrInvalidTrustDomain},
		{"empty type and id", identity.Principal{}, td, identity.ErrInvalidPrincipal},
		{"empty type with valid id", identity.Principal{Type: "", ID: validURI}, td, identity.ErrInvalidPrincipal},
		{"unit type with empty id", identity.Principal{Type: identity.PrincipalTypeUnit, ID: ""}, td, identity.ErrInvalidPrincipal},
		{"unknown type with empty id prefers invalid principal", identity.Principal{Type: "Nayutar::Group", ID: ""}, td, identity.ErrInvalidPrincipal},
		{"unknown type with non-empty id", identity.Principal{Type: "Nayutar::Group", ID: "ops"}, td, identity.ErrUnknownKind},
		{"user type with non-spiffe id", identity.Principal{Type: identity.PrincipalTypeUser, ID: "alice"}, td, identity.ErrInvalidSyntax},
		{"wrong case unit type", identity.Principal{Type: "nayutar::unit", ID: validURI}, td, identity.ErrUnknownKind},
		{"unit type with bad syntax", identity.Principal{Type: identity.PrincipalTypeUnit, ID: "SPIFFE://cluster.local/tenant/acme/unit/web"}, td, identity.ErrInvalidSyntax},
		{"unit type with foreign td", identity.Principal{Type: identity.PrincipalTypeUnit, ID: "spiffe://other.local/tenant/acme/unit/web"}, td, identity.ErrForeignTrustDomain},
		{"unit type with unknown kind path", identity.Principal{Type: identity.PrincipalTypeUnit, ID: "spiffe://cluster.local/other/n1"}, td, identity.ErrUnknownKind},
		{"unit type with node path mismatch", identity.Principal{Type: identity.PrincipalTypeUnit, ID: "spiffe://cluster.local/node/n1"}, td, identity.ErrInvalidPrincipal},
		{"controller type with scheduler path mismatch", identity.Principal{Type: identity.PrincipalTypeController, ID: "spiffe://cluster.local/scheduler/default"}, td, identity.ErrInvalidPrincipal},
		{"controller type with reserved unit-placement", identity.Principal{Type: identity.PrincipalTypeController, ID: "spiffe://cluster.local/controller/unit-placement"}, td, identity.ErrInvalidController},
		{"controller type with reserved live", identity.Principal{Type: identity.PrincipalTypeController, ID: "spiffe://cluster.local/controller/live"}, td, identity.ErrInvalidController},
		{"unit type with bad tenant", identity.Principal{Type: identity.PrincipalTypeUnit, ID: "spiffe://cluster.local/tenant/Acme/unit/web"}, td, identity.ErrInvalidTenant},
		{"unit type with bad unit", identity.Principal{Type: identity.PrincipalTypeUnit, ID: "spiffe://cluster.local/tenant/acme/unit/Web"}, td, identity.ErrInvalidUnit},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := identity.FromPrincipal(tc.p, tc.td)
			if !errors.Is(err, tc.want) {
				t.Fatalf("FromPrincipal(%+v, %q) err = %v, want %v", tc.p, tc.td, err, tc.want)
			}
			if !got.IsZero() {
				t.Fatalf("FromPrincipal returned non-zero ID on error: %+v", got)
			}
		})
	}
}

func TestCheckTenantPrecedence(t *testing.T) {
	td := mustTD(t, "cluster.local")
	id, err := identity.NewUnit(td, "acme", "web-0")
	if err != nil {
		t.Fatalf("NewUnit error: %v", err)
	}
	var zeroID identity.ID

	cases := []struct {
		name   string
		id     identity.ID
		target string
		want   error
	}{
		{"zero ID beats invalid target tenant", zeroID, "", identity.ErrInvalidPrincipal},
		{"zero ID beats uppercase target tenant", zeroID, "Acme", identity.ErrInvalidPrincipal},
		{"zero ID with valid target tenant", zeroID, "acme", identity.ErrInvalidPrincipal},
		{"empty target tenant", id, "", identity.ErrInvalidTenant},
		{"uppercase target tenant", id, "Acme", identity.ErrInvalidTenant},
		{"64-byte target tenant", id, strings.Repeat("a", 64), identity.ErrInvalidTenant},
		{"dot target tenant", id, "a.b", identity.ErrInvalidTenant},
		{"different valid tenant", id, "beta", identity.ErrTenantMismatch},
		{"matching tenant", id, "acme", nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.id.CheckTenant(tc.target)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("CheckTenant(%q) = %v, want nil", tc.target, err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("CheckTenant(%q) = %v, want %v", tc.target, err, tc.want)
			}
		})
	}
}

func TestIsReservedPrincipalType(t *testing.T) {
	cases := []struct {
		typ  string
		want bool
	}{
		{"Nayutar::Unit", false},
		{"Nayutar::User", false},
		{"User", false},
		{"ServiceAccount", false},
		{"", false},
		{"Nayutar::Tenant", true},
		{"Nayutar::Object", true},
		{"Nayutar::Action", true},
		{"Nayutar::Group", true},
		{"Nayutar::Controller", true},
		{"Nayutar::Node", true},
		{"Nayutar::", true},
		{"Nayutar::Unit::Sub", true},
		{"Nayutar::User::Sub", true},
	}
	for _, tc := range cases {
		if got := identity.IsReservedPrincipalType(tc.typ); got != tc.want {
			t.Errorf("IsReservedPrincipalType(%q) = %v, want %v", tc.typ, got, tc.want)
		}
	}
}

func TestNonUnitKindsConstructorsAccessorsAndBijection(t *testing.T) {
	td := mustTD(t, "cluster.local")
	tdMax := mustTD(t, strings.Repeat("t", identity.MaxTrustDomainLen))
	maxLabel := strings.Repeat("a", 63)
	maxSub := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 61)

	cases := []struct {
		name           string
		build          func(identity.TrustDomain) (identity.ID, error)
		buildMax       func(identity.TrustDomain) (identity.ID, error)
		kind           identity.Kind
		wantPath       string
		wantPType      string
		wantActor      string
		wantMaxLen     int
		wantInstance   string
		wantController string
		wantScheduler  string
		wantNode       string
		wantUser       string
	}{
		{
			name:         "gate",
			build:        func(d identity.TrustDomain) (identity.ID, error) { return identity.NewGate(d, "gate-0") },
			buildMax:     func(d identity.TrustDomain) (identity.ID, error) { return identity.NewGate(d, maxLabel) },
			kind:         identity.KindGate,
			wantPath:     "/gate/gate-0",
			wantPType:    identity.PrincipalTypeGate,
			wantActor:    "",
			wantMaxLen:   identity.MaxGateIDLen,
			wantInstance: "gate-0",
		},
		{
			name:           "controller",
			build:          func(d identity.TrustDomain) (identity.ID, error) { return identity.NewController(d, "workload") },
			buildMax:       func(d identity.TrustDomain) (identity.ID, error) { return identity.NewController(d, maxLabel) },
			kind:           identity.KindController,
			wantPath:       "/controller/workload",
			wantPType:      identity.PrincipalTypeController,
			wantActor:      "controller:workload",
			wantMaxLen:     identity.MaxControllerIDLen,
			wantController: "workload",
		},
		{
			name:          "scheduler-default",
			build:         func(d identity.TrustDomain) (identity.ID, error) { return identity.NewScheduler(d, "default") },
			buildMax:      func(d identity.TrustDomain) (identity.ID, error) { return identity.NewScheduler(d, maxLabel) },
			kind:          identity.KindScheduler,
			wantPath:      "/scheduler/default",
			wantPType:     identity.PrincipalTypeScheduler,
			wantActor:     "controller:unit-placement",
			wantMaxLen:    identity.MaxSchedulerIDLen,
			wantScheduler: "default",
		},
		{
			name:          "scheduler-custom-still-maps-unit-placement",
			build:         func(d identity.TrustDomain) (identity.ID, error) { return identity.NewScheduler(d, "gpu") },
			buildMax:      func(d identity.TrustDomain) (identity.ID, error) { return identity.NewScheduler(d, maxLabel) },
			kind:          identity.KindScheduler,
			wantPath:      "/scheduler/gpu",
			wantPType:     identity.PrincipalTypeScheduler,
			wantActor:     "controller:unit-placement",
			wantMaxLen:    identity.MaxSchedulerIDLen,
			wantScheduler: "gpu",
		},
		{
			name:         "live",
			build:        func(d identity.TrustDomain) (identity.ID, error) { return identity.NewLive(d, "live-0") },
			buildMax:     func(d identity.TrustDomain) (identity.ID, error) { return identity.NewLive(d, maxLabel) },
			kind:         identity.KindLive,
			wantPath:     "/live/live-0",
			wantPType:    identity.PrincipalTypeLive,
			wantActor:    "",
			wantMaxLen:   identity.MaxLiveIDLen,
			wantInstance: "live-0",
		},
		{
			name:       "node",
			build:      func(d identity.TrustDomain) (identity.ID, error) { return identity.NewNode(d, "worker-1") },
			buildMax:   func(d identity.TrustDomain) (identity.ID, error) { return identity.NewNode(d, maxLabel) },
			kind:       identity.KindNode,
			wantPath:   "/node/worker-1",
			wantPType:  identity.PrincipalTypeNode,
			wantActor:  "node:worker-1",
			wantMaxLen: identity.MaxNodeIDLen,
			wantNode:   "worker-1",
		},
		{
			name:       "user",
			build:      func(d identity.TrustDomain) (identity.ID, error) { return identity.NewUser(d, "admin.ops") },
			buildMax:   func(d identity.TrustDomain) (identity.ID, error) { return identity.NewUser(d, maxSub) },
			kind:       identity.KindUser,
			wantPath:   "/user/admin.ops",
			wantPType:  identity.PrincipalTypeUser,
			wantActor:  "user:admin.ops",
			wantMaxLen: identity.MaxUserIDLen,
			wantUser:   "admin.ops",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, err := tc.build(td)
			if err != nil {
				t.Fatalf("build error: %v", err)
			}
			if id.IsZero() || id.Kind() != tc.kind || id.TrustDomain() != td {
				t.Fatalf("unexpected id metadata: %+v", id)
			}
			if id.Path() != tc.wantPath {
				t.Fatalf("Path = %q, want %q", id.Path(), tc.wantPath)
			}
			wantURI := "spiffe://cluster.local" + tc.wantPath
			if id.String() != wantURI {
				t.Fatalf("String = %q, want %q", id.String(), wantURI)
			}
			if id.ActorID() != tc.wantActor {
				t.Fatalf("ActorID = %q, want %q", id.ActorID(), tc.wantActor)
			}
			if strings.HasPrefix(id.ActorID(), "spiffe://") {
				t.Fatalf("non-unit ActorID must not start with spiffe://: %q", id.ActorID())
			}
			if tc.wantActor != "" {
				if err := ownership.ValidateActorID(ownership.ActorID(id.ActorID())); err != nil {
					t.Fatalf("ValidateActorID(%q) = %v", id.ActorID(), err)
				}
			}
			if id.Tenant() != "" || id.Unit() != "" ||
				id.Instance() != tc.wantInstance ||
				id.Controller() != tc.wantController ||
				id.Scheduler() != tc.wantScheduler ||
				id.Node() != tc.wantNode ||
				id.User() != tc.wantUser {
				t.Fatalf("accessors mismatch: tenant=%q unit=%q inst=%q ctrl=%q sched=%q node=%q user=%q",
					id.Tenant(), id.Unit(), id.Instance(), id.Controller(), id.Scheduler(), id.Node(), id.User())
			}
			if id.IsTenantScoped() {
				t.Fatal("non-unit IsTenantScoped = true, want false")
			}
			if err := id.CheckTenant("acme"); err != nil {
				t.Fatalf("CheckTenant(acme) = %v, want nil", err)
			}
			if err := id.CheckTenant("Bad"); !errors.Is(err, identity.ErrInvalidTenant) {
				t.Fatalf("CheckTenant(Bad) = %v, want ErrInvalidTenant", err)
			}

			parsed, err := identity.Parse(wantURI, td)
			if err != nil || parsed != id {
				t.Fatalf("Parse round trip = (%+v, %v), want %+v", parsed, err, id)
			}
			p := id.Principal()
			if p.Type != tc.wantPType || p.ID != wantURI {
				t.Fatalf("Principal = %+v, want {%q, %q}", p, tc.wantPType, wantURI)
			}
			fromP, err := identity.FromPrincipal(p, td)
			if err != nil || fromP != id {
				t.Fatalf("FromPrincipal round trip = (%+v, %v), want %+v", fromP, err, id)
			}

			idMax, err := tc.buildMax(tdMax)
			if err != nil {
				t.Fatalf("buildMax error: %v", err)
			}
			if len(idMax.String()) != tc.wantMaxLen {
				t.Fatalf("len(max %s URI) = %d, want %d", tc.name, len(idMax.String()), tc.wantMaxLen)
			}
		})
	}
}

func TestReservedControllerNamesAndNearMisses(t *testing.T) {
	td := mustTD(t, "cluster.local")
	var zeroTD identity.TrustDomain

	for _, reserved := range []string{"unit-placement", "live"} {
		if _, err := identity.NewController(td, reserved); !errors.Is(err, identity.ErrInvalidController) {
			t.Fatalf("NewController(%q) = %v, want ErrInvalidController", reserved, err)
		}
		if _, err := identity.Parse("spiffe://cluster.local/controller/"+reserved, td); !errors.Is(err, identity.ErrInvalidController) {
			t.Fatalf("Parse(/controller/%s) = %v, want ErrInvalidController", reserved, err)
		}
		if _, err := identity.NewController(zeroTD, reserved); !errors.Is(err, identity.ErrInvalidTrustDomain) {
			t.Fatalf("NewController(zeroTD, %q) = %v, want ErrInvalidTrustDomain", reserved, err)
		}
		// Reserved controller names remain valid for other kinds.
		if _, err := identity.NewGate(td, reserved); err != nil {
			t.Fatalf("NewGate(%q) unexpected error: %v", reserved, err)
		}
		if _, err := identity.NewScheduler(td, reserved); err != nil {
			t.Fatalf("NewScheduler(%q) unexpected error: %v", reserved, err)
		}
		if _, err := identity.NewLive(td, reserved); err != nil {
			t.Fatalf("NewLive(%q) unexpected error: %v", reserved, err)
		}
		if _, err := identity.NewNode(td, reserved); err != nil {
			t.Fatalf("NewNode(%q) unexpected error: %v", reserved, err)
		}
		if _, err := identity.NewUser(td, reserved); err != nil {
			t.Fatalf("NewUser(%q) unexpected error: %v", reserved, err)
		}
		if _, err := identity.NewUnit(td, reserved, reserved); err != nil {
			t.Fatalf("NewUnit(%q, %q) unexpected error: %v", reserved, reserved, err)
		}
	}

	for _, nearMiss := range []string{"unit-placement-1", "my-unit-placement", "live-0", "alive", "workload", "job", "endpoints", "volume", "subnet-ipam"} {
		id, err := identity.NewController(td, nearMiss)
		if err != nil {
			t.Fatalf("NewController(%q) unexpected error: %v", nearMiss, err)
		}
		if id.ActorID() != "controller:"+nearMiss {
			t.Fatalf("Controller(%q).ActorID() = %q", nearMiss, id.ActorID())
		}
	}

	// Constructor validation errors for non-unit kinds.
	if _, err := identity.NewGate(zeroTD, "g1"); !errors.Is(err, identity.ErrInvalidTrustDomain) {
		t.Fatalf("NewGate zeroTD: %v", err)
	}
	if _, err := identity.NewGate(td, "g.1"); !errors.Is(err, identity.ErrInvalidGate) {
		t.Fatalf("NewGate dot: %v", err)
	}
	if _, err := identity.NewScheduler(td, strings.Repeat("s", 64)); !errors.Is(err, identity.ErrInvalidScheduler) {
		t.Fatalf("NewScheduler 64B: %v", err)
	}
	if _, err := identity.NewLive(td, "Live"); !errors.Is(err, identity.ErrInvalidLive) {
		t.Fatalf("NewLive upper: %v", err)
	}
	if _, err := identity.NewNode(td, "node.1"); !errors.Is(err, identity.ErrInvalidNode) {
		t.Fatalf("NewNode dot: %v", err)
	}
	if _, err := identity.NewUser(td, strings.Repeat("u", 254)); !errors.Is(err, identity.ErrInvalidUser) {
		t.Fatalf("NewUser 254B: %v", err)
	}
}

func TestActorPrefixesAndUserActorID(t *testing.T) {
	if identity.ActorPrefixSPIFFE != "spiffe://" ||
		identity.ActorPrefixController != "controller:" ||
		identity.ActorPrefixNode != "node:" ||
		identity.ActorPrefixUser != "user:" ||
		identity.ActorPrefixSystem != "system:" ||
		identity.ActorPrefixExternal != "ext:" ||
		identity.MaxActorIDLen != identity.MaxIDLen {
		t.Fatal("unexpected actor prefix or max length constants")
	}

	prefixes := []string{
		identity.ActorPrefixSPIFFE,
		identity.ActorPrefixController,
		identity.ActorPrefixNode,
		identity.ActorPrefixUser,
		identity.ActorPrefixSystem,
		identity.ActorPrefixExternal,
	}
	for i, a := range prefixes {
		if !identity.IsReservedActorPrefix(a) || !identity.IsReservedActorPrefix(a+"x") {
			t.Fatalf("IsReservedActorPrefix(%q) = false, want true", a)
		}
		for j, b := range prefixes {
			if i != j && strings.HasPrefix(a, b) {
				t.Fatalf("prefixes not prefix-free: %q has prefix %q", a, b)
			}
		}
	}
	for _, nonReserved := range []string{"", "User:alice", "SPIFFE://cluster.local/x", "controller", "user", "ext", "system"} {
		if identity.IsReservedActorPrefix(nonReserved) {
			t.Fatalf("IsReservedActorPrefix(%q) = true, want false", nonReserved)
		}
	}

	td := mustTD(t, "cluster.local")
	userID, err := identity.NewUser(td, "alice.ops")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := userID.UserActorID(""); err != nil || got != "user:alice.ops" {
		t.Fatalf("UserActorID(\"\") = (%q, %v), want (\"user:alice.ops\", nil)", got, err)
	}
	if got, err := userID.UserActorID("ci-bot-1"); err != nil || got != "user:alice.ops/ci-bot-1" {
		t.Fatalf("UserActorID(\"ci-bot-1\") = (%q, %v), want (\"user:alice.ops/ci-bot-1\", nil)", got, err)
	}
	for _, badFM := range []string{"Bad", "a/b", "a#b", "a.b", "-a", "a-", strings.Repeat("m", 64), "a b"} {
		if err := identity.ValidateUserFieldManager(badFM); !errors.Is(err, identity.ErrInvalidUser) {
			t.Fatalf("ValidateUserFieldManager(%q) = %v, want ErrInvalidUser", badFM, err)
		}
		if _, err := userID.UserActorID(badFM); !errors.Is(err, identity.ErrInvalidUser) {
			t.Fatalf("UserActorID(%q) = %v, want ErrInvalidUser", badFM, err)
		}
	}
	if err := identity.ValidateUserFieldManager(""); !errors.Is(err, identity.ErrInvalidUser) {
		t.Fatalf("ValidateUserFieldManager(\"\") = %v, want ErrInvalidUser", err)
	}

	nonUsers := []identity.ID{
		{},
	}
	u, _ := identity.NewUnit(td, "acme", "web-0")
	c, _ := identity.NewController(td, "workload")
	n, _ := identity.NewNode(td, "n1")
	g, _ := identity.NewGate(td, "g1")
	nonUsers = append(nonUsers, u, c, n, g)
	for _, id := range nonUsers {
		if _, err := id.UserActorID(""); !errors.Is(err, identity.ErrInvalidPrincipal) {
			t.Fatalf("%s.UserActorID(\"\") = %v, want ErrInvalidPrincipal", id.Kind(), err)
		}
	}
}

func TestDefaultActorIDCrossKindDisjointAndInjective(t *testing.T) {
	td := mustTD(t, "cluster.local")
	var zeroTD identity.TrustDomain

	unitID, _ := identity.NewUnit(td, "acme", "web-0")
	ctrlID, _ := identity.NewController(td, "workload")
	sched1, _ := identity.NewScheduler(td, "default")
	sched2, _ := identity.NewScheduler(td, "alt")
	nodeID, _ := identity.NewNode(td, "n1")
	userID, _ := identity.NewUser(td, "alice")
	gateID, _ := identity.NewGate(td, "g0")
	liveID, _ := identity.NewLive(td, "l0")

	distinct := []struct {
		name      string
		principal identity.Principal
		td        identity.TrustDomain
		want      string
	}{
		{"empty", identity.Principal{}, zeroTD, "system:anonymous"},
		{"spiffe-unit", unitID.Principal(), td, unitID.String()},
		{"spiffe-controller", ctrlID.Principal(), td, "controller:workload"},
		{"spiffe-scheduler-1", sched1.Principal(), td, "controller:unit-placement"},
		{"spiffe-node", nodeID.Principal(), td, "node:n1"},
		{"spiffe-user", userID.Principal(), td, "user:alice"},
		{"non-spiffe-controller-workload", identity.Principal{Type: "controller", ID: "workload"}, zeroTD, "ext:10:controller:workload"},
		{"non-spiffe-controller-placement", identity.Principal{Type: "controller", ID: "unit-placement"}, zeroTD, "ext:10:controller:unit-placement"},
		{"non-spiffe-user-alice", identity.Principal{Type: "user", ID: "alice"}, zeroTD, "ext:4:user:alice"},
		{"non-spiffe-node-n1", identity.Principal{Type: "node", ID: "n1"}, zeroTD, "ext:4:node:n1"},
		{"non-spiffe-system-anon", identity.Principal{Type: "system", ID: "anonymous"}, zeroTD, "ext:6:system:anonymous"},
		{"non-spiffe-ext-mimic", identity.Principal{Type: "ext", ID: "4:user:alice"}, zeroTD, "ext:3:ext:4:user:alice"},
		{"colon-split-1", identity.Principal{Type: "a:b", ID: "c"}, zeroTD, "ext:3:a:b:c"},
		{"colon-split-2", identity.Principal{Type: "a", ID: "b:c"}, zeroTD, "ext:1:a:b:c"},
		{"non-spiffe-nayutar-user", identity.Principal{Type: identity.PrincipalTypeUser, ID: "alice"}, zeroTD, "ext:13:Nayutar::User:alice"},
		{"non-spiffe-user-uppercase", identity.Principal{Type: "User", ID: "alice"}, zeroTD, "ext:4:User:alice"},
	}

	seen := make(map[string]string, len(distinct))
	for _, tc := range distinct {
		got, err := identity.DefaultActorID(tc.principal, tc.td)
		if err != nil {
			t.Fatalf("%s: DefaultActorID(%+v) error = %v, want nil", tc.name, tc.principal, err)
		}
		if got != tc.want {
			t.Fatalf("%s: DefaultActorID(%+v) = %q, want %q", tc.name, tc.principal, got, tc.want)
		}
		if !identity.IsReservedActorPrefix(got) {
			t.Fatalf("%s: actor %q does not have a reserved prefix", tc.name, got)
		}
		if err := ownership.ValidateActorID(ownership.ActorID(got)); err != nil {
			t.Fatalf("%s: ownership.ValidateActorID(%q) = %v", tc.name, got, err)
		}
		if prev, dup := seen[got]; dup {
			t.Fatalf("collision between %s and %s: %q", prev, tc.name, got)
		}
		seen[got] = tc.name
	}

	// KindScheduler intentionally maps all instances to controller:unit-placement.
	gotSched2, err := identity.DefaultActorID(sched2.Principal(), td)
	if err != nil || gotSched2 != "controller:unit-placement" {
		t.Fatalf("scheduler 2 DefaultActorID = (%q, %v), want (\"controller:unit-placement\", nil)", gotSched2, err)
	}

	// Exact 2048B boundary for ext: encoding.
	prefix2048 := "ext:1:a:"
	maxID := strings.Repeat("x", identity.MaxActorIDLen-len(prefix2048))
	if got, err := identity.DefaultActorID(identity.Principal{Type: "a", ID: maxID}, zeroTD); err != nil || len(got) != identity.MaxActorIDLen {
		t.Fatalf("2048B ext actor = (len=%d, %v), want (2048, nil)", len(got), err)
	}
	if _, err := identity.DefaultActorID(identity.Principal{Type: "a", ID: maxID + "x"}, zeroTD); !errors.Is(err, identity.ErrInvalidPrincipal) {
		t.Fatalf("2049B ext actor = %v, want ErrInvalidPrincipal", err)
	}

	rejected := []struct {
		name      string
		principal identity.Principal
		td        identity.TrustDomain
		wantErr   error
	}{
		{"unknown-nayutar-tenant", identity.Principal{Type: identity.EntityTypeTenant, ID: "acme"}, td, identity.ErrUnknownKind},
		{"unknown-nayutar-group-empty-id", identity.Principal{Type: "Nayutar::Group", ID: ""}, zeroTD, identity.ErrUnknownKind},
		{"unknown-nayutar-object", identity.Principal{Type: "Nayutar::Object", ID: "acme/pod/p"}, td, identity.ErrUnknownKind},
		{"half-empty-type", identity.Principal{Type: "", ID: "alice"}, td, identity.ErrInvalidPrincipal},
		{"half-empty-id", identity.Principal{Type: "User", ID: ""}, td, identity.ErrInvalidPrincipal},
		{"invalid-utf8-type", identity.Principal{Type: "\xff", ID: "a"}, zeroTD, identity.ErrInvalidPrincipal},
		{"invalid-utf8-id", identity.Principal{Type: "User", ID: "\xff"}, zeroTD, identity.ErrInvalidPrincipal},
		{"ctrl-char-type", identity.Principal{Type: "Us\x00er", ID: "a"}, zeroTD, identity.ErrInvalidPrincipal},
		{"ctrl-char-id", identity.Principal{Type: "User", ID: "a\x1fb"}, zeroTD, identity.ErrInvalidPrincipal},
		{"del-char-id", identity.Principal{Type: "User", ID: "a\x7fb"}, zeroTD, identity.ErrInvalidPrincipal},
		{"hash-type", identity.Principal{Type: "User#1", ID: "a"}, zeroTD, identity.ErrInvalidPrincipal},
		{"hash-id", identity.Principal{Type: "User", ID: "alice#fm"}, zeroTD, identity.ErrInvalidPrincipal},
		{"spaces-only-type", identity.Principal{Type: "   ", ID: "alice"}, zeroTD, identity.ErrInvalidPrincipal},
		{"spaces-only-id", identity.Principal{Type: "User", ID: "   "}, zeroTD, identity.ErrInvalidPrincipal},
		{"spiffe-spoof-non-unit", identity.Principal{Type: "spiffe", ID: "//cluster.local/tenant/acme/unit/web-0"}, td, identity.ErrInvalidPrincipal},
		{"spiffe-spoof-type", identity.Principal{Type: "spiffe://cluster.local", ID: "x"}, td, identity.ErrInvalidPrincipal},
		{"unit-zero-td", unitID.Principal(), zeroTD, identity.ErrInvalidTrustDomain},
		{"spiffe-user-zero-td", userID.Principal(), zeroTD, identity.ErrInvalidTrustDomain},
		{"controller-zero-td", ctrlID.Principal(), zeroTD, identity.ErrInvalidTrustDomain},
		{"gate-no-actor", gateID.Principal(), td, identity.ErrNoActorID},
		{"live-no-actor", liveID.Principal(), td, identity.ErrNoActorID},
	}
	for _, tc := range rejected {
		if got, err := identity.DefaultActorID(tc.principal, tc.td); !errors.Is(err, tc.wantErr) {
			t.Fatalf("%s: DefaultActorID(%+v) = (%q, %v), want %v", tc.name, tc.principal, got, err, tc.wantErr)
		}
	}
}

func TestValidateActorBinding(t *testing.T) {
	td := mustTD(t, "cluster.local")
	var zeroTD identity.TrustDomain

	unitID, _ := identity.NewUnit(td, "acme", "web-0")
	ctrlID, _ := identity.NewController(td, "workload")
	schedID, _ := identity.NewScheduler(td, "default")
	nodeID, _ := identity.NewNode(td, "n1")
	userID, _ := identity.NewUser(td, "alice")
	gateID, _ := identity.NewGate(td, "g0")
	liveID, _ := identity.NewLive(td, "l0")

	valid := []struct {
		name      string
		principal identity.Principal
		td        identity.TrustDomain
		actor     string
	}{
		{"empty-anon", identity.Principal{}, zeroTD, "system:anonymous"},
		{"unit", unitID.Principal(), td, unitID.ActorID()},
		{"controller", ctrlID.Principal(), td, "controller:workload"},
		{"scheduler", schedID.Principal(), td, "controller:unit-placement"},
		{"node", nodeID.Principal(), td, "node:n1"},
		{"user-bare", userID.Principal(), td, "user:alice"},
		{"user-with-fm", userID.Principal(), td, "user:alice/ci-bot"},
		{"non-spiffe", identity.Principal{Type: "User", ID: "alice"}, zeroTD, "ext:4:User:alice"},
		{"non-spiffe-nayutar-user", identity.Principal{Type: identity.PrincipalTypeUser, ID: "alice"}, zeroTD, "ext:13:Nayutar::User:alice"},
	}
	for _, tc := range valid {
		if err := identity.ValidateActorBinding(tc.principal, tc.td, tc.actor); err != nil {
			t.Fatalf("%s: ValidateActorBinding(%+v, %q) = %v, want nil", tc.name, tc.principal, tc.actor, err)
		}
	}

	invalid := []struct {
		name      string
		principal identity.Principal
		td        identity.TrustDomain
		actor     string
		wantErr   error
	}{
		{"empty-wrong-actor", identity.Principal{}, zeroTD, "ext:0::", identity.ErrActorMismatch},
		{"non-spiffe-forged-controller", identity.Principal{Type: "User", ID: "alice"}, td, "controller:workload", identity.ErrActorMismatch},
		{"non-spiffe-forged-placement", identity.Principal{Type: "ServiceAccount", ID: "unit-placement"}, td, "controller:unit-placement", identity.ErrActorMismatch},
		{"non-spiffe-forged-node", identity.Principal{Type: "User", ID: "alice"}, td, "node:n1", identity.ErrActorMismatch},
		{"non-spiffe-forged-user", identity.Principal{Type: "User", ID: "alice"}, td, "user:alice", identity.ErrActorMismatch},
		{"non-spiffe-forged-system", identity.Principal{Type: "User", ID: "alice"}, td, "system:anonymous", identity.ErrActorMismatch},
		{"non-spiffe-forged-spiffe", identity.Principal{Type: "User", ID: "alice"}, td, unitID.ActorID(), identity.ErrActorMismatch},
		{"non-spiffe-forged-other-ext", identity.Principal{Type: "User", ID: "alice"}, td, "ext:4:User:bob", identity.ErrActorMismatch},
		{"non-spiffe-unprefixed", identity.Principal{Type: "User", ID: "alice"}, td, "User:alice", identity.ErrActorMismatch},
		{"user-bad-fm-hash", userID.Principal(), td, "user:alice/bad#fm", identity.ErrActorMismatch},
		{"user-bad-fm-slash", userID.Principal(), td, "user:alice/../bob", identity.ErrActorMismatch},
		{"user-bad-fm-empty", userID.Principal(), td, "user:alice/", identity.ErrActorMismatch},
		{"user-wrong-user", userID.Principal(), td, "user:bob", identity.ErrActorMismatch},
		{"unit-mismatch", unitID.Principal(), td, "controller:workload", identity.ErrActorMismatch},
		{"gate-rejected", gateID.Principal(), td, "gate:g0", identity.ErrNoActorID},
		{"live-rejected", liveID.Principal(), td, "live:l0", identity.ErrNoActorID},
		{"unknown-nayutar", identity.Principal{Type: "Nayutar::Group", ID: "g"}, td, "ext:14:Nayutar::Group:g", identity.ErrUnknownKind},
		{"actor-over-2048", identity.Principal{Type: "User", ID: "alice"}, zeroTD, strings.Repeat("a", identity.MaxActorIDLen+1), identity.ErrActorMismatch},
	}
	for _, tc := range invalid {
		if err := identity.ValidateActorBinding(tc.principal, tc.td, tc.actor); !errors.Is(err, tc.wantErr) {
			t.Fatalf("%s: ValidateActorBinding(%+v, %q) = %v, want %v", tc.name, tc.principal, tc.actor, err, tc.wantErr)
		}
	}
}
