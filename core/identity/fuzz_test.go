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
	if len(got) > identity.MaxIDLen {
		t.Fatalf("accepted ID length %d exceeds MaxIDLen for %q", len(got), got)
	}
	reparsed, err := identity.Parse(got, id.TrustDomain())
	if err != nil {
		t.Fatalf("Parse(id.String(), td) failed: %v", err)
	}
	if reparsed != id {
		t.Fatalf("Parse round trip mismatch: got %+v, want %+v", reparsed, id)
	}

	var rebuilt identity.ID
	var maxLen int
	switch id.Kind() {
	case identity.KindUnit:
		maxLen = identity.MaxUnitIDLen
		if len(got) < identity.MinUnitIDLen {
			t.Fatalf("accepted unit ID length %d below MinUnitIDLen for %q", len(got), got)
		}
		rebuilt, err = identity.NewUnit(td, id.Tenant(), id.Unit())
	case identity.KindGate:
		maxLen = identity.MaxGateIDLen
		rebuilt, err = identity.NewGate(td, id.Instance())
	case identity.KindController:
		maxLen = identity.MaxControllerIDLen
		rebuilt, err = identity.NewController(td, id.Controller())
	case identity.KindScheduler:
		maxLen = identity.MaxSchedulerIDLen
		rebuilt, err = identity.NewScheduler(td, id.Scheduler())
	case identity.KindLive:
		maxLen = identity.MaxLiveIDLen
		rebuilt, err = identity.NewLive(td, id.Instance())
	case identity.KindNode:
		maxLen = identity.MaxNodeIDLen
		rebuilt, err = identity.NewNode(td, id.Node())
	case identity.KindUser:
		maxLen = identity.MaxUserIDLen
		rebuilt, err = identity.NewUser(td, id.User())
	default:
		t.Fatalf("accepted unknown kind %v", id.Kind())
	}
	if len(got) > maxLen {
		t.Fatalf("accepted %s ID length %d exceeds %d for %q", id.Kind(), len(got), maxLen, got)
	}
	if err != nil || rebuilt != id {
		t.Fatalf("constructor round trip mismatch for %s: got (%+v, %v), want %+v", id.Kind(), rebuilt, err, id)
	}
	fromP, err := identity.FromPrincipal(id.Principal(), td)
	if err != nil || fromP != id {
		t.Fatalf("FromPrincipal(id.Principal(), td) mismatch: got (%+v, %v), want %+v", fromP, err, id)
	}

	actor := id.ActorID()
	if id.Kind() == identity.KindGate || id.Kind() == identity.KindLive {
		if actor != "" {
			t.Fatalf("%s must have empty ActorID, got %q", id.Kind(), actor)
		}
	} else {
		if id.Kind() != identity.KindUnit && len(actor) >= 9 && actor[:9] == "spiffe://" {
			t.Fatalf("non-unit %s returned spiffe:// ActorID %q", id.Kind(), actor)
		}
		if err := ownership.ValidateActorID(ownership.ActorID(actor)); err != nil {
			t.Fatalf("ownership.ValidateActorID(%q) failed: %v", actor, err)
		}
	}
	if id.Kind() == identity.KindUnit {
		if !id.IsTenantScoped() {
			t.Fatal("KindUnit must be tenant-scoped")
		}
		if err := id.CheckTenant(id.Tenant()); err != nil {
			t.Fatalf("id.CheckTenant(id.Tenant()) failed: %v", err)
		}
	} else {
		if id.IsTenantScoped() {
			t.Fatalf("non-unit %s must not be tenant-scoped", id.Kind())
		}
		if err := id.CheckTenant("acme"); err != nil {
			t.Fatalf("non-unit CheckTenant(acme) failed: %v", err)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add("spiffe://cluster.local/tenant/acme/unit/web-0", "cluster.local")
	f.Add("spiffe://a/tenant/a/unit/a", "a")
	f.Add("spiffe://cluster.local/gate/gate-0", "cluster.local")
	f.Add("spiffe://cluster.local/controller/workload", "cluster.local")
	f.Add("spiffe://cluster.local/controller/unit-placement", "cluster.local")
	f.Add("spiffe://cluster.local/controller/live", "cluster.local")
	f.Add("spiffe://cluster.local/scheduler/default", "cluster.local")
	f.Add("spiffe://cluster.local/live/live-0", "cluster.local")
	f.Add("spiffe://cluster.local/node/node-0", "cluster.local")
	f.Add("spiffe://cluster.local/user/admin.ops", "cluster.local")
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
	f.Add("Nayutar::Gate", "spiffe://cluster.local/gate/gate-0", "cluster.local")
	f.Add("Nayutar::Controller", "spiffe://cluster.local/controller/workload", "cluster.local")
	f.Add("Nayutar::Controller", "spiffe://cluster.local/controller/unit-placement", "cluster.local")
	f.Add("Nayutar::Controller", "spiffe://cluster.local/controller/live", "cluster.local")
	f.Add("Nayutar::Scheduler", "spiffe://cluster.local/scheduler/default", "cluster.local")
	f.Add("Nayutar::Live", "spiffe://cluster.local/live/live-0", "cluster.local")
	f.Add("Nayutar::Node", "spiffe://cluster.local/node/node-0", "cluster.local")
	f.Add("Nayutar::User", "spiffe://cluster.local/user/admin", "cluster.local")
	f.Add("Nayutar::User", "alice", "cluster.local")
	f.Add("Nayutar::Unit", "spiffe://cluster.local/node/node-0", "cluster.local")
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

func FuzzDefaultActorIDInjective(f *testing.F) {
	f.Add("controller", "workload", "Nayutar::Controller", "spiffe://cluster.local/controller/workload", "cluster.local")
	f.Add("a:b", "c", "a", "b:c", "cluster.local")
	f.Add("user", "alice", "Nayutar::User", "spiffe://cluster.local/user/alice", "cluster.local")
	f.Add("Nayutar::User", "alice", "Nayutar::User", "spiffe://cluster.local/user/alice", "cluster.local")
	f.Add("system", "anonymous", "", "", "cluster.local")
	f.Add("ext", "4:user:alice", "user", "alice", "cluster.local")
	f.Add("spiffe", "//cluster.local/tenant/acme/unit/web-0", "Nayutar::Unit", "spiffe://cluster.local/tenant/acme/unit/web-0", "cluster.local")
	f.Add("Nayutar::Scheduler", "spiffe://cluster.local/scheduler/a", "Nayutar::Scheduler", "spiffe://cluster.local/scheduler/b", "cluster.local")
	f.Add("User", "alice#fm", "User", "alice", "")

	f.Fuzz(func(t *testing.T, t1, id1, t2, id2, rawTD string) {
		td, _ := identity.ParseTrustDomain(rawTD)
		p1 := identity.Principal{Type: t1, ID: id1}
		p2 := identity.Principal{Type: t2, ID: id2}

		a1, err1 := identity.DefaultActorID(p1, td)
		if err1 == nil {
			if len(a1) > identity.MaxActorIDLen {
				t.Fatalf("DefaultActorID(%+v) length %d exceeds MaxActorIDLen", p1, len(a1))
			}
			if !identity.IsReservedActorPrefix(a1) {
				t.Fatalf("DefaultActorID(%+v) = %q lacks reserved prefix", p1, a1)
			}
			if err := ownership.ValidateActorID(ownership.ActorID(a1)); err != nil {
				t.Fatalf("DefaultActorID(%+v) = %q failed ownership.ValidateActorID: %v", p1, a1, err)
			}
			if err := identity.ValidateActorBinding(p1, td, a1); err != nil {
				t.Fatalf("ValidateActorBinding(%+v, %q) failed: %v", p1, a1, err)
			}
		}

		a2, err2 := identity.DefaultActorID(p2, td)
		if err1 != nil || err2 != nil {
			return
		}
		if a1 == a2 && p1 != p2 {
			// Only KindScheduler intentionally maps distinct instances to controller:unit-placement.
			if p1.Type == identity.PrincipalTypeScheduler && p2.Type == identity.PrincipalTypeScheduler {
				return
			}
			t.Fatalf("DefaultActorID collision: %+v and %+v both mapped to %q", p1, p2, a1)
		}
	})
}
