package identity_test

import (
	"testing"

	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
)

func checkAcceptedInvariants(t *testing.T, id identity.ID, td identity.TrustDomain, wantRaw string) {
	t.Helper()
	if id.IsZero() {
		t.Fatalf("accepted ID is zero for %q", wantRaw)
	}
	got := id.String()
	if got != wantRaw {
		t.Fatalf("non-canonical acceptance: Parse(%q) formatted as %q", wantRaw, got)
	}
	if len(got) < identity.MinUnitIDLen || len(got) > identity.MaxUnitIDLen || len(got) > identity.MaxIDLen {
		t.Fatalf("accepted ID length %d out of bounds for %q", len(got), got)
	}
	reparsed, err := identity.Parse(got, id.TrustDomain())
	if err != nil {
		t.Fatalf("Parse(id.String(), td) failed: %v", err)
	}
	if reparsed != id {
		t.Fatalf("Parse round trip mismatch: got %+v, want %+v", reparsed, id)
	}
	rebuilt, err := identity.NewUnit(td, id.Tenant(), id.Unit())
	if err != nil || rebuilt != id {
		t.Fatalf("NewUnit round trip mismatch: got (%+v, %v), want %+v", rebuilt, err, id)
	}
	fromP, err := identity.FromPrincipal(id.Principal(), td)
	if err != nil || fromP != id {
		t.Fatalf("FromPrincipal(id.Principal(), td) mismatch: got (%+v, %v), want %+v", fromP, err, id)
	}
	if err := ownership.ValidateActorID(ownership.ActorID(id.ActorID())); err != nil {
		t.Fatalf("ownership.ValidateActorID(%q) failed: %v", id.ActorID(), err)
	}
	if err := id.CheckTenant(id.Tenant()); err != nil {
		t.Fatalf("id.CheckTenant(id.Tenant()) failed: %v", err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add("spiffe://cluster.local/tenant/acme/unit/web-0", "cluster.local")
	f.Add("spiffe://a/tenant/a/unit/a", "a")
	f.Add("SPIFFE://cluster.local/tenant/acme/unit/web-0", "cluster.local")
	f.Add("spiffe://other.local/tenant/acme/unit/web-0", "cluster.local")
	f.Add("spiffe://cluster.local/controller/wl", "cluster.local")
	f.Add("spiffe://cluster.local/tenant/acme/unit/web%2f0", "cluster.local")
	f.Add("spiffe://cluster.local/tenant/acme/unit/web/", "cluster.local")
	f.Add("spiffe://cluster.local/tenant/../unit/web", "cluster.local")
	f.Add("spiffe://cluster.local/tenant/acme/unit/\xff\x00", "cluster.local")
	f.Add("", "")

	f.Fuzz(func(t *testing.T, raw, rawTD string) {
		td, tdErr := identity.ParseTrustDomain(rawTD)
		id, err := identity.Parse(raw, td)
		if tdErr != nil {
			if err == nil {
				t.Fatalf("Parse accepted with zero TrustDomain: raw=%q", raw)
			}
			return
		}
		if err != nil {
			if !id.IsZero() {
				t.Fatalf("Parse returned non-zero ID on error: %+v", id)
			}
			return
		}
		checkAcceptedInvariants(t, id, td, raw)
	})
}

func FuzzNewUnitRoundTrip(f *testing.F) {
	f.Add("cluster.local", "acme", "web-0")
	f.Add("a", "a", "a")
	f.Add("prod_1.example-org", "t-1", "ns.sub.unit-0")
	f.Add("Cluster.local", "acme", "web-0")
	f.Add("cluster.local", "Acme", "web-0")
	f.Add("cluster.local", "acme", "web_0")
	f.Add("cluster.local", "acme", "\xff")

	f.Fuzz(func(t *testing.T, rawTD, tenant, unit string) {
		td, tdErr := identity.ParseTrustDomain(rawTD)
		id, err := identity.NewUnit(td, tenant, unit)
		if tdErr != nil {
			if err == nil {
				t.Fatalf("NewUnit accepted with zero TrustDomain")
			}
			return
		}
		if err != nil {
			if !id.IsZero() {
				t.Fatalf("NewUnit returned non-zero ID on error: %+v", id)
			}
			return
		}
		checkAcceptedInvariants(t, id, td, id.String())
	})
}

func FuzzPrincipalRoundTrip(f *testing.F) {
	f.Add("Nayutar::Unit", "spiffe://cluster.local/tenant/acme/unit/web-0", "cluster.local")
	f.Add("Nayutar::User", "alice", "cluster.local")
	f.Add("", "spiffe://cluster.local/tenant/acme/unit/web-0", "cluster.local")
	f.Add("Nayutar::Unit", "", "cluster.local")
	f.Add("Nayutar::Unit", "spiffe://cluster.local/tenant/acme/unit/\xff", "cluster.local")

	f.Fuzz(func(t *testing.T, pType, pID, rawTD string) {
		td, tdErr := identity.ParseTrustDomain(rawTD)
		p := identity.Principal{Type: pType, ID: pID}
		id, err := identity.FromPrincipal(p, td)
		if tdErr != nil {
			if err == nil {
				t.Fatalf("FromPrincipal accepted with zero TrustDomain")
			}
			return
		}
		if err != nil {
			if !id.IsZero() {
				t.Fatalf("FromPrincipal returned non-zero ID on error: %+v", id)
			}
			return
		}
		if id.Principal() != p {
			t.Fatalf("FromPrincipal non-canonical: input=%+v, id.Principal()=%+v", p, id.Principal())
		}
		checkAcceptedInvariants(t, id, td, p.ID)
	})
}

func FuzzParseTrustDomain(f *testing.F) {
	f.Add("cluster.local")
	f.Add("a")
	f.Add("")
	f.Add("Cluster.local")
	f.Add("cluster.local:443")
	f.Add("user@cluster.local")
	f.Add("cluster\x00local")
	f.Add("\xff\xfe")

	f.Fuzz(func(t *testing.T, raw string) {
		td, err := identity.ParseTrustDomain(raw)
		if err != nil {
			if !td.IsZero() || td.String() != "" {
				t.Fatalf("ParseTrustDomain returned non-zero on error: %+v", td)
			}
			return
		}
		if td.IsZero() {
			t.Fatalf("ParseTrustDomain(%q) returned zero without error", raw)
		}
		if td.String() != raw {
			t.Fatalf("ParseTrustDomain(%q).String() = %q", raw, td.String())
		}
		if len(raw) < 1 || len(raw) > identity.MaxTrustDomainLen {
			t.Fatalf("ParseTrustDomain accepted out-of-range length %d", len(raw))
		}
		reparsed, err := identity.ParseTrustDomain(td.String())
		if err != nil || reparsed != td {
			t.Fatalf("ParseTrustDomain round trip failed: got (%+v, %v), want %+v", reparsed, err, td)
		}
	})
}
