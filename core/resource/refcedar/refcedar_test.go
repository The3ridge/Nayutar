package refcedar_test

import (
	"errors"
	"testing"

	"github.com/cedar-policy/cedar-go"

	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource/refcedar"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

func mustPolicySet(t *testing.T, src string) *cedar.PolicySet {
	t.Helper()
	ps, err := cedar.NewPolicySetFromBytes("test.cedar", []byte(src))
	if err != nil {
		t.Fatalf("NewPolicySetFromBytes failed: %v", err)
	}
	return ps
}

func testTrustDomain(t *testing.T) identity.TrustDomain {
	t.Helper()
	td, err := identity.ParseTrustDomain("cluster.local")
	if err != nil {
		t.Fatalf("ParseTrustDomain failed: %v", err)
	}
	return td
}

func mustAuthorizer(t *testing.T, policies *cedar.PolicySet, entities cedar.EntityMap) *refcedar.Authorizer {
	t.Helper()
	auth, err := refcedar.New(policies, entities, testTrustDomain(t))
	if err != nil {
		t.Fatalf("refcedar.New failed: %v", err)
	}
	return auth
}

func baseRequest() refs.Request {
	return refs.Request{
		Tenant: "acme",
		Principal: identity.Principal{
			Type: "Nayutar::User",
			ID:   "alice",
		},
		Source: keyspace.Object{
			Group: keyspace.CoreGroup,
			Kind:  "workload",
			Name:  "web",
		},
		SourcePath: "spec/secretRef",
		Target: keyspace.Object{
			Group: keyspace.CoreGroup,
			Kind:  "secret",
			Name:  "db",
		},
		TargetExists: true,
	}
}

func TestAuthorize(t *testing.T) {
	opsEntities := cedar.EntityMap{
		cedar.NewEntityUID("Nayutar::User", "alice"): {
			UID:     cedar.NewEntityUID("Nayutar::User", "alice"),
			Parents: cedar.NewEntityUIDSet(cedar.NewEntityUID("Nayutar::Group", "team-a")),
		},
		cedar.NewEntityUID("Nayutar::Group", "team-a"): {
			UID:     cedar.NewEntityUID("Nayutar::Group", "team-a"),
			Parents: cedar.NewEntityUIDSet(cedar.NewEntityUID("Nayutar::Group", "ops")),
		},
		cedar.NewEntityUID("Nayutar::User", "bob"): {
			UID:     cedar.NewEntityUID("Nayutar::User", "bob"),
			Parents: cedar.NewEntityUIDSet(),
		},
	}

	cases := []struct {
		name     string
		policies string
		nilPS    bool
		entities cedar.EntityMap
		mutate   func(*refs.Request)
		want     bool
	}{
		{
			name:     "permit by principal allowed",
			policies: `permit(principal == Nayutar::User::"alice", action == Nayutar::Action::"Reference", resource);`,
			want:     true,
		},
		{
			name:     "permit by principal denied for other principal",
			policies: `permit(principal == Nayutar::User::"alice", action == Nayutar::Action::"Reference", resource);`,
			mutate: func(r *refs.Request) {
				r.Principal.ID = "bob"
			},
			want: false,
		},
		{
			name:     "no policy denies",
			policies: "",
			want:     false,
		},
		{
			name:  "nil policy set denies",
			nilPS: true,
			want:  false,
		},
		{
			name: "forbid overrides permit",
			policies: `
				permit(principal, action == Nayutar::Action::"Reference", resource);
				forbid(principal == Nayutar::User::"alice", action == Nayutar::Action::"Reference", resource);
			`,
			want: false,
		},
		{
			name:     "label opt-in allows target with matching label",
			policies: `permit(principal, action == Nayutar::Action::"Reference", resource) when { resource has labels && resource.labels has "share" && resource.labels["share"] == "yes" };`,
			mutate: func(r *refs.Request) {
				r.TargetLabels = map[string]string{"share": "yes"}
			},
			want: true,
		},
		{
			name:     "label opt-in denies target with wrong label value",
			policies: `permit(principal, action == Nayutar::Action::"Reference", resource) when { resource has labels && resource.labels has "share" && resource.labels["share"] == "yes" };`,
			mutate: func(r *refs.Request) {
				r.TargetLabels = map[string]string{"share": "no"}
			},
			want: false,
		},
		{
			name:     "label opt-in denies target with nil labels",
			policies: `permit(principal, action == Nayutar::Action::"Reference", resource) when { resource has labels && resource.labels has "share" };`,
			mutate: func(r *refs.Request) {
				r.TargetLabels = nil
			},
			want: false,
		},
		{
			name:     "label opt-in denies target with empty labels",
			policies: `permit(principal, action == Nayutar::Action::"Reference", resource) when { resource has labels && resource.labels has "share" };`,
			mutate: func(r *refs.Request) {
				r.TargetLabels = map[string]string{}
			},
			want: false,
		},
		{
			name: "forbid with evaluation error denies even when permit matches",
			policies: `
				permit(principal == Nayutar::User::"alice", action == Nayutar::Action::"Reference", resource);
				forbid(principal, action == Nayutar::Action::"Reference", resource) when { resource.missingAttr == "x" };
			`,
			want: false,
		},
		{
			name: "permit with evaluation error denies even when another permit matches",
			policies: `
				permit(principal == Nayutar::User::"alice", action == Nayutar::Action::"Reference", resource);
				permit(principal, action == Nayutar::Action::"Reference", resource) when { resource.missingAttr == "x" };
			`,
			want: false,
		},
		{
			name:     "attribute-dependent policy on missing target denies with has check",
			policies: `permit(principal, action == Nayutar::Action::"Reference", resource) when { resource has labels && resource.labels has "share" };`,
			mutate: func(r *refs.Request) {
				r.TargetExists = false
				r.TargetLabels = map[string]string{"share": "yes"}
			},
			want: false,
		},
		{
			name:     "attribute-dependent policy on missing target denies on direct attr access",
			policies: `permit(principal, action == Nayutar::Action::"Reference", resource) when { resource.tenant == "acme" };`,
			mutate: func(r *refs.Request) {
				r.TargetExists = false
			},
			want: false,
		},
		{
			name:     "resource pinned to tenant acme allows acme",
			policies: `permit(principal == Nayutar::User::"alice", action == Nayutar::Action::"Reference", resource == Nayutar::Object::"acme/secret/db");`,
			want:     true,
		},
		{
			name:     "resource pinned to tenant acme denies other tenant for same target",
			policies: `permit(principal == Nayutar::User::"alice", action == Nayutar::Action::"Reference", resource == Nayutar::Object::"acme/secret/db");`,
			mutate: func(r *refs.Request) {
				r.Tenant = "other"
			},
			want: false,
		},
		{
			name:     "non-core target qualified kind in resource UID and attributes",
			policies: `permit(principal == Nayutar::User::"alice", action == Nayutar::Action::"Reference", resource == Nayutar::Object::"acme/secret.vault.example.com/db") when { resource.kind == "secret.vault.example.com" && resource.name == "db" && resource.tenant == "acme" };`,
			mutate: func(r *refs.Request) {
				r.Target.Group = "vault.example.com"
			},
			want: true,
		},
		{
			name:     "context sourcePath and sourceKind match",
			policies: `permit(principal == Nayutar::User::"alice", action == Nayutar::Action::"Reference", resource) when { context.tenant == "acme" && context.sourceKind == "workload" && context.sourceName == "web" && context.sourcePath == "spec/secretRef" };`,
			want:     true,
		},
		{
			name:     "context non-core sourceKind matches",
			policies: `permit(principal == Nayutar::User::"alice", action == Nayutar::Action::"Reference", resource) when { context.sourceKind == "deployment.apps.example.com" && context.sourcePath == "spec/volumes" };`,
			mutate: func(r *refs.Request) {
				r.Source = keyspace.Object{Group: "apps.example.com", Kind: "deployment", Name: "api"}
				r.SourcePath = "spec/volumes"
			},
			want: true,
		},
		{
			name:     "context sourcePath mismatch denies",
			policies: `permit(principal == Nayutar::User::"alice", action == Nayutar::Action::"Reference", resource) when { context.sourceKind == "workload" && context.sourcePath == "spec/secretRef" };`,
			mutate: func(r *refs.Request) {
				r.SourcePath = "spec/otherRef"
			},
			want: false,
		},
		{
			name:     "context sourceKind mismatch denies",
			policies: `permit(principal == Nayutar::User::"alice", action == Nayutar::Action::"Reference", resource) when { context.sourceKind == "workload" && context.sourcePath == "spec/secretRef" };`,
			mutate: func(r *refs.Request) {
				r.Source.Kind = "job"
			},
			want: false,
		},
		{
			name:     "principal in parent group from configured entities allowed",
			policies: `permit(principal in Nayutar::Group::"ops", action == Nayutar::Action::"Reference", resource);`,
			entities: opsEntities,
			want:     true,
		},
		{
			name:     "principal not in parent group denied",
			policies: `permit(principal in Nayutar::Group::"ops", action == Nayutar::Action::"Reference", resource);`,
			entities: opsEntities,
			mutate: func(r *refs.Request) {
				r.Principal.ID = "bob"
			},
			want: false,
		},
		{
			name:     "empty principal type returns false",
			policies: `permit(principal, action, resource);`,
			mutate: func(r *refs.Request) {
				r.Principal.Type = ""
			},
			want: false,
		},
		{
			name:     "empty principal ID returns false",
			policies: `permit(principal, action, resource);`,
			mutate: func(r *refs.Request) {
				r.Principal.ID = ""
			},
			want: false,
		},
		{
			name:     "invalid target group returns false",
			policies: `permit(principal, action, resource);`,
			mutate: func(r *refs.Request) {
				r.Target.Group = ""
			},
			want: false,
		},
		{
			name:     "invalid source group returns false",
			policies: `permit(principal, action, resource);`,
			mutate: func(r *refs.Request) {
				r.Source.Group = ""
			},
			want: false,
		},
		{
			name:     "empty tenant returns false",
			policies: `permit(principal, action, resource);`,
			mutate: func(r *refs.Request) {
				r.Tenant = ""
			},
			want: false,
		},
		{
			name:     "invalid tenant returns false",
			policies: `permit(principal, action, resource);`,
			mutate: func(r *refs.Request) {
				r.Tenant = "acme/evil"
			},
			want: false,
		},
		{
			name:     "empty source name returns false",
			policies: `permit(principal, action, resource);`,
			mutate: func(r *refs.Request) {
				r.Source.Name = ""
			},
			want: false,
		},
		{
			name:     "invalid source name returns false",
			policies: `permit(principal, action, resource);`,
			mutate: func(r *refs.Request) {
				r.Source.Name = "Web"
			},
			want: false,
		},
		{
			name:     "empty target name returns false",
			policies: `permit(principal, action, resource);`,
			mutate: func(r *refs.Request) {
				r.Target.Name = ""
			},
			want: false,
		},
		{
			name:     "invalid target name returns false",
			policies: `permit(principal, action, resource);`,
			mutate: func(r *refs.Request) {
				r.Target.Name = "db/other"
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ps *cedar.PolicySet
			if !tc.nilPS {
				ps = mustPolicySet(t, tc.policies)
			}
			auth := mustAuthorizer(t, ps, tc.entities)
			req := baseRequest()
			if tc.mutate != nil {
				tc.mutate(&req)
			}
			if got := auth.Authorize(req); got != tc.want {
				t.Fatalf("Authorize(%+v) = %v, want %v", req, got, tc.want)
			}
		})
	}
}

func TestNewRejectsObjectEntities(t *testing.T) {
	ps := mustPolicySet(t, `permit(principal, action, resource);`)

	cases := []struct {
		name     string
		entities cedar.EntityMap
		wantErr  bool
	}{
		{
			name:     "nil entities accepted",
			entities: nil,
			wantErr:  false,
		},
		{
			name: "user and group entities accepted",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::User", "alice"): {
					UID:     cedar.NewEntityUID("Nayutar::User", "alice"),
					Parents: cedar.NewEntityUIDSet(cedar.NewEntityUID("Nayutar::Group", "ops")),
				},
			},
			wantErr: false,
		},
		{
			name: "Nayutar::Object entity rejected",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::Object", "acme/secret/db"): {
					UID: cedar.NewEntityUID("Nayutar::Object", "acme/secret/db"),
				},
			},
			wantErr: true,
		},
		{
			name: "mismatched key with Nayutar::Object entity UID rejected",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::User", "spoof"): {
					UID: cedar.NewEntityUID("Nayutar::Object", "acme/secret/db"),
				},
			},
			wantErr: true,
		},
		{
			name: "entity with Nayutar::Object parent rejected",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::User", "alice"): {
					UID: cedar.NewEntityUID("Nayutar::User", "alice"),
					Parents: cedar.NewEntityUIDSet(
						cedar.NewEntityUID("Nayutar::Group", "ops"),
						cedar.NewEntityUID("Nayutar::Object", "acme/secret/db"),
					),
				},
			},
			wantErr: true,
		},
		{
			name: "entity with Nayutar::Object in direct attribute rejected",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::User", "alice"): {
					UID: cedar.NewEntityUID("Nayutar::User", "alice"),
					Attributes: cedar.NewRecord(cedar.RecordMap{
						"target": cedar.NewEntityUID("Nayutar::Object", "acme/secret/db"),
					}),
				},
			},
			wantErr: true,
		},
		{
			name: "entity with Nayutar::Object in nested record attribute rejected",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::User", "alice"): {
					UID: cedar.NewEntityUID("Nayutar::User", "alice"),
					Attributes: cedar.NewRecord(cedar.RecordMap{
						"nested": cedar.NewRecord(cedar.RecordMap{
							"ref": cedar.NewEntityUID("Nayutar::Object", "acme/secret/db"),
						}),
					}),
				},
			},
			wantErr: true,
		},
		{
			name: "entity with Nayutar::Object in set inside record attribute rejected",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::User", "alice"): {
					UID: cedar.NewEntityUID("Nayutar::User", "alice"),
					Attributes: cedar.NewRecord(cedar.RecordMap{
						"items": cedar.NewSet(
							cedar.NewRecord(cedar.RecordMap{
								"obj": cedar.NewEntityUID("Nayutar::Object", "acme/secret/db"),
							}),
						),
					}),
				},
			},
			wantErr: true,
		},
		{
			name: "entity with Nayutar::Object in tags rejected",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::User", "alice"): {
					UID: cedar.NewEntityUID("Nayutar::User", "alice"),
					Tags: cedar.NewRecord(cedar.RecordMap{
						"tagRef": cedar.NewSet(cedar.NewEntityUID("Nayutar::Object", "acme/secret/db")),
					}),
				},
			},
			wantErr: true,
		},
		{
			name: "entity with non-object EntityUID in nested attributes and tags accepted",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::User", "alice"): {
					UID: cedar.NewEntityUID("Nayutar::User", "alice"),
					Attributes: cedar.NewRecord(cedar.RecordMap{
						"team": cedar.NewEntityUID("Nayutar::Group", "ops"),
						"nested": cedar.NewRecord(cedar.RecordMap{
							"members": cedar.NewSet(cedar.NewEntityUID("Nayutar::User", "bob")),
						}),
					}),
					Tags: cedar.NewRecord(cedar.RecordMap{
						"owner": cedar.NewEntityUID("Nayutar::Group", "ops"),
					}),
				},
			},
			wantErr: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := refcedar.New(ps, tc.entities, testTrustDomain(t))
			if (err != nil) != tc.wantErr {
				t.Fatalf("New() error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestNewRejectsPrincipalInObjectParent(t *testing.T) {
	ps := mustPolicySet(t, `permit (principal, action, resource) when { principal in resource };`)
	entities := cedar.EntityMap{
		cedar.NewEntityUID("Nayutar::User", "alice"): {
			UID:     cedar.NewEntityUID("Nayutar::User", "alice"),
			Parents: cedar.NewEntityUIDSet(cedar.NewEntityUID("Nayutar::Object", "acme/secret/db")),
		},
	}
	if _, err := refcedar.New(ps, entities, testTrustDomain(t)); err == nil {
		t.Fatal("New() unexpectedly accepted principal with Nayutar::Object parent")
	}
}

func TestNewClonesEntities(t *testing.T) {
	ps := mustPolicySet(t, `permit(principal in Nayutar::Group::"ops", action == Nayutar::Action::"Reference", resource);`)
	aliceUID := cedar.NewEntityUID("Nayutar::User", "alice")
	entities := cedar.EntityMap{
		aliceUID: {
			UID:     aliceUID,
			Parents: cedar.NewEntityUIDSet(cedar.NewEntityUID("Nayutar::Group", "ops")),
		},
	}
	auth := mustAuthorizer(t, ps, entities)
	delete(entities, aliceUID)

	if !auth.Authorize(baseRequest()) {
		t.Fatal("Authorize() returned false after mutating caller EntityMap")
	}
}

func TestNewRejectsZeroTrustDomain(t *testing.T) {
	ps := mustPolicySet(t, `permit(principal, action, resource);`)
	if _, err := refcedar.New(ps, nil, identity.TrustDomain{}); !errors.Is(err, identity.ErrInvalidTrustDomain) {
		t.Fatalf("New() with zero TrustDomain err = %v, want ErrInvalidTrustDomain", err)
	}
}

func TestUnitEntity(t *testing.T) {
	if _, err := refcedar.UnitEntity(identity.ID{}); err == nil {
		t.Fatal("UnitEntity(zero) succeeded, want error")
	}

	td := testTrustDomain(t)
	id, err := identity.NewUnit(td, "acme", "web")
	if err != nil {
		t.Fatalf("NewUnit: %v", err)
	}
	ent, err := refcedar.UnitEntity(id)
	if err != nil {
		t.Fatalf("UnitEntity: %v", err)
	}
	wantUID := cedar.NewEntityUID(cedar.EntityType(identity.PrincipalTypeUnit), cedar.String(id.String()))
	if ent.UID != wantUID {
		t.Fatalf("UID = %v, want %v", ent.UID, wantUID)
	}
	wantParent := cedar.NewEntityUID(cedar.EntityType(identity.EntityTypeTenant), cedar.String("acme"))
	if !ent.Parents.Contains(wantParent) || ent.Parents.Len() != 1 {
		t.Fatalf("Parents = %v, want {%v}", ent.Parents, wantParent)
	}
	for k, want := range map[cedar.String]cedar.String{
		"trustDomain": cedar.String("cluster.local"),
		"tenant":      cedar.String("acme"),
		"unit":        cedar.String("web"),
		"spiffeID":    cedar.String(id.String()),
	} {
		got, ok := ent.Attributes.Get(k)
		if !ok || got != want {
			t.Fatalf("attribute %q = (%v, %v), want %v", k, got, ok, want)
		}
	}
}

func TestNewStaticEntityUnitAndTenantRejections(t *testing.T) {
	ps := mustPolicySet(t, `permit(principal, action, resource);`)
	td := testTrustDomain(t)
	validID, err := identity.NewUnit(td, "acme", "web")
	if err != nil {
		t.Fatalf("NewUnit: %v", err)
	}
	validUnitUID := cedar.NewEntityUID(cedar.EntityType(identity.PrincipalTypeUnit), cedar.String(validID.String()))
	acmeTenantUID := cedar.NewEntityUID(cedar.EntityType(identity.EntityTypeTenant), cedar.String("acme"))
	otherTenantUID := cedar.NewEntityUID(cedar.EntityType(identity.EntityTypeTenant), cedar.String("other"))
	opsGroupUID := cedar.NewEntityUID("Nayutar::Group", "ops")

	cases := []struct {
		name     string
		entities cedar.EntityMap
		wantErr  bool
	}{
		{
			name: "valid Nayutar::Tenant accepted",
			entities: cedar.EntityMap{
				acmeTenantUID: {UID: acmeTenantUID},
			},
			wantErr: false,
		},
		{
			name: "malformed Nayutar::Tenant empty ID rejected",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::Tenant", ""): {UID: cedar.NewEntityUID("Nayutar::Tenant", "")},
			},
			wantErr: true,
		},
		{
			name: "malformed Nayutar::Tenant uppercase ID rejected",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::Tenant", "Acme"): {UID: cedar.NewEntityUID("Nayutar::Tenant", "Acme")},
			},
			wantErr: true,
		},
		{
			name: "mismatched key and UID for Nayutar::Tenant rejected",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::User", "spoof"): {UID: acmeTenantUID},
			},
			wantErr: true,
		},
		{
			name: "nested Nayutar::Tenant rejected",
			entities: cedar.EntityMap{
				acmeTenantUID: {
					UID:     acmeTenantUID,
					Parents: cedar.NewEntityUIDSet(otherTenantUID),
				},
			},
			wantErr: true,
		},
		{
			name: "self-parented Nayutar::Tenant rejected",
			entities: cedar.EntityMap{
				acmeTenantUID: {
					UID:     acmeTenantUID,
					Parents: cedar.NewEntityUIDSet(acmeTenantUID),
				},
			},
			wantErr: true,
		},
		{
			name: "Nayutar::Unit with foreign trust domain rejected",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::Unit", "spiffe://other.local/tenant/acme/unit/web"): {
					UID: cedar.NewEntityUID("Nayutar::Unit", "spiffe://other.local/tenant/acme/unit/web"),
				},
			},
			wantErr: true,
		},
		{
			name: "Nayutar::Unit with uppercase scheme rejected",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::Unit", "SPIFFE://cluster.local/tenant/acme/unit/web"): {
					UID: cedar.NewEntityUID("Nayutar::Unit", "SPIFFE://cluster.local/tenant/acme/unit/web"),
				},
			},
			wantErr: true,
		},
		{
			name: "Nayutar::Unit with mismatched map key rejected",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::User", "spoof"): {UID: validUnitUID},
			},
			wantErr: true,
		},
		{
			name: "Nayutar::Unit with different Nayutar::Tenant parent rejected",
			entities: cedar.EntityMap{
				validUnitUID: {
					UID:     validUnitUID,
					Parents: cedar.NewEntityUIDSet(otherTenantUID),
				},
			},
			wantErr: true,
		},
		{
			name: "Nayutar::Unit with contradicting trustDomain attribute rejected",
			entities: cedar.EntityMap{
				validUnitUID: {
					UID: validUnitUID,
					Attributes: cedar.NewRecord(cedar.RecordMap{
						"trustDomain": cedar.String("other.local"),
					}),
				},
			},
			wantErr: true,
		},
		{
			name: "Nayutar::Unit with contradicting tenant attribute rejected",
			entities: cedar.EntityMap{
				validUnitUID: {
					UID: validUnitUID,
					Attributes: cedar.NewRecord(cedar.RecordMap{
						"tenant": cedar.String("other"),
					}),
				},
			},
			wantErr: true,
		},
		{
			name: "Nayutar::Unit with contradicting unit attribute rejected",
			entities: cedar.EntityMap{
				validUnitUID: {
					UID: validUnitUID,
					Attributes: cedar.NewRecord(cedar.RecordMap{
						"unit": cedar.String("api"),
					}),
				},
			},
			wantErr: true,
		},
		{
			name: "Nayutar::Unit with contradicting spiffeID attribute rejected",
			entities: cedar.EntityMap{
				validUnitUID: {
					UID: validUnitUID,
					Attributes: cedar.NewRecord(cedar.RecordMap{
						"spiffeID": cedar.String("spiffe://cluster.local/tenant/other/unit/web"),
					}),
				},
			},
			wantErr: true,
		},
		{
			name: "Nayutar::Unit with non-string reserved attribute rejected",
			entities: cedar.EntityMap{
				validUnitUID: {
					UID: validUnitUID,
					Attributes: cedar.NewRecord(cedar.RecordMap{
						"tenant": cedar.Long(1),
					}),
				},
			},
			wantErr: true,
		},
		{
			name: "valid Nayutar::Unit with matching parent, group parent, and matching attributes accepted",
			entities: cedar.EntityMap{
				validUnitUID: {
					UID:     validUnitUID,
					Parents: cedar.NewEntityUIDSet(acmeTenantUID, opsGroupUID),
					Attributes: cedar.NewRecord(cedar.RecordMap{
						"trustDomain": cedar.String("cluster.local"),
						"tenant":      cedar.String("acme"),
						"unit":        cedar.String("web"),
						"spiffeID":    cedar.String(validID.String()),
						"role":        cedar.String("frontend"),
					}),
				},
			},
			wantErr: false,
		},
		{
			name: "Nayutar::User with Nayutar::Unit parent rejected",
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::User", "alice"): {
					UID:     cedar.NewEntityUID("Nayutar::User", "alice"),
					Parents: cedar.NewEntityUIDSet(validUnitUID),
				},
			},
			wantErr: true,
		},
		{
			name: "Nayutar::Group with Nayutar::Unit parent rejected",
			entities: cedar.EntityMap{
				opsGroupUID: {
					UID:     opsGroupUID,
					Parents: cedar.NewEntityUIDSet(validUnitUID),
				},
			},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := refcedar.New(ps, tc.entities, td)
			if (err != nil) != tc.wantErr {
				t.Fatalf("New() err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestAuthorizeUnitPrincipalEnforcementAndInjection(t *testing.T) {
	td := testTrustDomain(t)
	unitAcme, err := identity.NewUnit(td, "acme", "web")
	if err != nil {
		t.Fatalf("NewUnit acme: %v", err)
	}
	unitOther, err := identity.NewUnit(td, "other", "web")
	if err != nil {
		t.Fatalf("NewUnit other: %v", err)
	}
	foreignTD, err := identity.ParseTrustDomain("foreign.local")
	if err != nil {
		t.Fatalf("ParseTrustDomain foreign: %v", err)
	}
	unitForeign, err := identity.NewUnit(foreignTD, "acme", "web")
	if err != nil {
		t.Fatalf("NewUnit foreign: %v", err)
	}

	allowAll := `permit(principal, action, resource);`
	allowRef := `permit(principal, action == Nayutar::Action::"Reference", resource);`

	cases := []struct {
		name     string
		policies string
		entities cedar.EntityMap
		mutate   func(*refs.Request)
		want     bool
	}{
		{
			name:     "same-tenant unit allowed under broad permit",
			policies: allowAll,
			mutate: func(r *refs.Request) {
				r.Tenant = "acme"
				r.Principal = unitAcme.Principal()
			},
			want: true,
		},
		{
			name:     "cross-tenant unit denied even under broad permit",
			policies: allowAll,
			mutate: func(r *refs.Request) {
				r.Tenant = "other"
				r.Principal = unitAcme.Principal()
			},
			want: false,
		},
		{
			name:     "cross-tenant unit denied under reference permit",
			policies: allowRef,
			mutate: func(r *refs.Request) {
				r.Tenant = "acme"
				r.Principal = unitOther.Principal()
			},
			want: false,
		},
		{
			name:     "foreign trust domain unit denied under broad permit",
			policies: allowAll,
			mutate: func(r *refs.Request) {
				r.Tenant = "acme"
				r.Principal = unitForeign.Principal()
			},
			want: false,
		},
		{
			name:     "uppercase scheme unit denied under broad permit",
			policies: allowAll,
			mutate: func(r *refs.Request) {
				r.Tenant = "acme"
				r.Principal = identity.Principal{
					Type: identity.PrincipalTypeUnit,
					ID:   "SPIFFE://cluster.local/tenant/acme/unit/web",
				}
			},
			want: false,
		},
		{
			name:     "uppercase trust domain unit denied under broad permit",
			policies: allowAll,
			mutate: func(r *refs.Request) {
				r.Tenant = "acme"
				r.Principal = identity.Principal{
					Type: identity.PrincipalTypeUnit,
					ID:   "spiffe://CLUSTER.LOCAL/tenant/acme/unit/web",
				}
			},
			want: false,
		},
		{
			name:     "percent-encoded unit ID denied under broad permit",
			policies: allowAll,
			mutate: func(r *refs.Request) {
				r.Tenant = "acme"
				r.Principal = identity.Principal{
					Type: identity.PrincipalTypeUnit,
					ID:   "spiffe://cluster.local/tenant/acme/unit/w%65b",
				}
			},
			want: false,
		},
		{
			name:     "non-unit SPIFFE path under Nayutar::Unit denied",
			policies: allowAll,
			mutate: func(r *refs.Request) {
				r.Tenant = "acme"
				r.Principal = identity.Principal{
					Type: identity.PrincipalTypeUnit,
					ID:   "spiffe://cluster.local/node/n1",
				}
			},
			want: false,
		},
		{
			name:     "invalid Cedar entity type in principal denied under broad permit",
			policies: allowAll,
			mutate: func(r *refs.Request) {
				r.Principal = identity.Principal{
					Type: "Nayutar::Bad Type",
					ID:   "alice",
				}
			},
			want: false,
		},
		{
			name:     "reserved Cedar keyword as principal type denied",
			policies: allowAll,
			mutate: func(r *refs.Request) {
				r.Principal = identity.Principal{
					Type: "in",
					ID:   "alice",
				}
			},
			want: false,
		},
		{
			name:     "trailing separator principal type denied",
			policies: allowAll,
			mutate: func(r *refs.Request) {
				r.Principal = identity.Principal{
					Type: "Nayutar::User::",
					ID:   "alice",
				}
			},
			want: false,
		},
		{
			name:     "principal in Nayutar::Tenant evaluates true with empty static entities",
			policies: `permit(principal in Nayutar::Tenant::"acme", action == Nayutar::Action::"Reference", resource);`,
			mutate: func(r *refs.Request) {
				r.Tenant = "acme"
				r.Principal = unitAcme.Principal()
			},
			want: true,
		},
		{
			name:     "principal in Nayutar::Tenant evaluates true when target does not exist",
			policies: `permit(principal in Nayutar::Tenant::"acme", action == Nayutar::Action::"Reference", resource);`,
			mutate: func(r *refs.Request) {
				r.Tenant = "acme"
				r.Principal = unitAcme.Principal()
				r.TargetExists = false
			},
			want: true,
		},
		{
			name:     "principal in wrong Nayutar::Tenant evaluates false",
			policies: `permit(principal in Nayutar::Tenant::"other", action == Nayutar::Action::"Reference", resource);`,
			mutate: func(r *refs.Request) {
				r.Tenant = "acme"
				r.Principal = unitAcme.Principal()
			},
			want: false,
		},
		{
			name:     "principal attribute predicates evaluate true with empty static entities",
			policies: `permit(principal is Nayutar::Unit, action == Nayutar::Action::"Reference", resource) when { principal.tenant == "acme" && principal.unit == "web" && principal.trustDomain == "cluster.local" && principal.spiffeID == "spiffe://cluster.local/tenant/acme/unit/web" && principal.tenant == resource.tenant };`,
			mutate: func(r *refs.Request) {
				r.Tenant = "acme"
				r.Principal = unitAcme.Principal()
			},
			want: true,
		},
		{
			name:     "principal.tenant attribute mismatch evaluates false",
			policies: `permit(principal, action == Nayutar::Action::"Reference", resource) when { principal.tenant == "other" };`,
			mutate: func(r *refs.Request) {
				r.Tenant = "acme"
				r.Principal = unitAcme.Principal()
			},
			want: false,
		},
		{
			name:     "static unit group parent and extra attribute merge with injected tenant and fixed attributes",
			policies: `permit(principal in Nayutar::Group::"ops", action == Nayutar::Action::"Reference", resource) when { principal in Nayutar::Tenant::"acme" && principal.role == "frontend" && principal.tenant == "acme" };`,
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::Unit", cedar.String(unitAcme.String())): {
					UID:     cedar.NewEntityUID("Nayutar::Unit", cedar.String(unitAcme.String())),
					Parents: cedar.NewEntityUIDSet(cedar.NewEntityUID("Nayutar::Group", "ops")),
					Attributes: cedar.NewRecord(cedar.RecordMap{
						"role": cedar.String("frontend"),
					}),
				},
			},
			mutate: func(r *refs.Request) {
				r.Tenant = "acme"
				r.Principal = unitAcme.Principal()
			},
			want: true,
		},
		{
			name:     "static tenant entity cannot spoof extra parents or attributes",
			policies: `permit(principal in Nayutar::Group::"super", action == Nayutar::Action::"Reference", resource);`,
			entities: cedar.EntityMap{
				cedar.NewEntityUID("Nayutar::Tenant", "acme"): {
					UID:     cedar.NewEntityUID("Nayutar::Tenant", "acme"),
					Parents: cedar.NewEntityUIDSet(cedar.NewEntityUID("Nayutar::Group", "super")),
				},
			},
			mutate: func(r *refs.Request) {
				r.Tenant = "acme"
				r.Principal = unitAcme.Principal()
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			auth := mustAuthorizer(t, mustPolicySet(t, tc.policies), tc.entities)
			req := baseRequest()
			if tc.mutate != nil {
				tc.mutate(&req)
			}
			if got := auth.Authorize(req); got != tc.want {
				t.Fatalf("Authorize(%+v) = %v, want %v", req, got, tc.want)
			}
		})
	}

	t.Run("zero Authorizer denies unit principal", func(t *testing.T) {
		var zero refcedar.Authorizer
		req := baseRequest()
		req.Principal = unitAcme.Principal()
		if zero.Authorize(req) {
			t.Fatal("zero Authorizer unexpectedly allowed request")
		}
	})
}

func TestNewTransitiveTenantAncestry(t *testing.T) {
	td := testTrustDomain(t)
	unitAcme, err := identity.NewUnit(td, "acme", "web")
	if err != nil {
		t.Fatalf("NewUnit acme: %v", err)
	}
	unitUID := cedar.NewEntityUID(cedar.EntityType(identity.PrincipalTypeUnit), cedar.String(unitAcme.String()))
	acmeTenant := cedar.NewEntityUID(cedar.EntityType(identity.EntityTypeTenant), "acme")
	betaTenant := cedar.NewEntityUID(cedar.EntityType(identity.EntityTypeTenant), "beta")
	sharedGroup := cedar.NewEntityUID("Group", "shared")
	groupX := cedar.NewEntityUID("Group", "x")
	groupTeam := cedar.NewEntityUID("Group", "team-a")
	groupOps := cedar.NewEntityUID("Group", "ops")
	cycA := cedar.NewEntityUID("Group", "cyc-a")
	cycB := cedar.NewEntityUID("Group", "cyc-b")

	ps := mustPolicySet(t, `permit(principal in Nayutar::Tenant::"beta", action == Nayutar::Action::"Reference", resource);`)

	rejectCases := []struct {
		name     string
		entities cedar.EntityMap
	}{
		{
			name: "unit to group to other tenant",
			entities: cedar.EntityMap{
				unitUID:     {UID: unitUID, Parents: cedar.NewEntityUIDSet(sharedGroup)},
				sharedGroup: {UID: sharedGroup, Parents: cedar.NewEntityUIDSet(betaTenant)},
			},
		},
		{
			name: "unit through two groups to other tenant",
			entities: cedar.EntityMap{
				unitUID:     {UID: unitUID, Parents: cedar.NewEntityUIDSet(groupTeam)},
				groupTeam:   {UID: groupTeam, Parents: cedar.NewEntityUIDSet(sharedGroup)},
				sharedGroup: {UID: sharedGroup, Parents: cedar.NewEntityUIDSet(betaTenant)},
			},
		},
		{
			name: "tenant to group to other tenant",
			entities: cedar.EntityMap{
				acmeTenant: {UID: acmeTenant, Parents: cedar.NewEntityUIDSet(groupX)},
				groupX:     {UID: groupX, Parents: cedar.NewEntityUIDSet(betaTenant)},
			},
		},
		{
			name: "tenant cycle through group back to self",
			entities: cedar.EntityMap{
				acmeTenant: {UID: acmeTenant, Parents: cedar.NewEntityUIDSet(groupX)},
				groupX:     {UID: groupX, Parents: cedar.NewEntityUIDSet(acmeTenant)},
			},
		},
		{
			name: "unit cycle through groups that also reaches other tenant",
			entities: cedar.EntityMap{
				unitUID: {UID: unitUID, Parents: cedar.NewEntityUIDSet(cycA)},
				cycA:    {UID: cycA, Parents: cedar.NewEntityUIDSet(cycB)},
				cycB:    {UID: cycB, Parents: cedar.NewEntityUIDSet(cycA, betaTenant)},
			},
		},
	}

	for _, tc := range rejectCases {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			if _, err := refcedar.New(ps, tc.entities, td); err == nil {
				t.Fatalf("New() accepted forbidden transitive tenant graph %q", tc.name)
			}
		})
	}

	t.Run("legitimate multi-hop group membership still works", func(t *testing.T) {
		entities := cedar.EntityMap{
			unitUID:   {UID: unitUID, Parents: cedar.NewEntityUIDSet(groupTeam)},
			groupTeam: {UID: groupTeam, Parents: cedar.NewEntityUIDSet(groupOps)},
		}
		allowOps := mustPolicySet(t, `permit(principal in Group::"ops", action == Nayutar::Action::"Reference", resource) when { principal in Nayutar::Tenant::"acme" };`)
		auth := mustAuthorizer(t, allowOps, entities)
		req := baseRequest()
		req.Tenant = "acme"
		req.Principal = unitAcme.Principal()
		if !auth.Authorize(req) {
			t.Fatal("Authorize() denied legitimate multi-hop group membership")
		}
		denyBeta := mustAuthorizer(t, ps, entities)
		if denyBeta.Authorize(req) {
			t.Fatal("Authorize() allowed unit in wrong tenant")
		}
	})

	t.Run("group cycle without foreign tenant terminates and preserves isolation", func(t *testing.T) {
		entities := cedar.EntityMap{
			unitUID:    {UID: unitUID, Parents: cedar.NewEntityUIDSet(cycA)},
			acmeTenant: {UID: acmeTenant, Parents: cedar.NewEntityUIDSet(cycA)},
			cycA:       {UID: cycA, Parents: cedar.NewEntityUIDSet(cycB)},
			cycB:       {UID: cycB, Parents: cedar.NewEntityUIDSet(cycA)},
		}
		allowCyc := mustPolicySet(t, `permit(principal in Group::"cyc-b", action == Nayutar::Action::"Reference", resource) when { principal in Nayutar::Tenant::"acme" };`)
		auth := mustAuthorizer(t, allowCyc, entities)
		req := baseRequest()
		req.Tenant = "acme"
		req.Principal = unitAcme.Principal()
		if !auth.Authorize(req) {
			t.Fatal("Authorize() denied unit in benign group cycle")
		}
		denyBeta := mustAuthorizer(t, ps, entities)
		if denyBeta.Authorize(req) {
			t.Fatal("Authorize() allowed unit in wrong tenant under group cycle")
		}
	})
}

func TestAuthorizeRejectsReservedNayutarPrincipals(t *testing.T) {
	cases := []struct {
		name      string
		policies  string
		tenant    string
		principal identity.Principal
	}{
		{
			name:      "Nayutar::Tenant denied even under matching in-tenant policy",
			policies:  `permit(principal in Nayutar::Tenant::"beta", action == Nayutar::Action::"Reference", resource);`,
			tenant:    "beta",
			principal: identity.Principal{Type: "Nayutar::Tenant", ID: "beta"},
		},
		{
			name:      "Nayutar::Object denied even when matching synthesized resource UID",
			policies:  `permit(principal, action == Nayutar::Action::"Reference", resource) when { principal.tenant == "acme" };`,
			tenant:    "acme",
			principal: identity.Principal{Type: "Nayutar::Object", ID: "acme/secret/db"},
		},
		{
			name:      "Nayutar::Action denied under broad permit",
			policies:  `permit(principal, action, resource);`,
			tenant:    "acme",
			principal: identity.Principal{Type: "Nayutar::Action", ID: "Reference"},
		},
		{
			name:      "Nayutar::Group denied even under matching in-group policy",
			policies:  `permit(principal in Nayutar::Group::"ops", action == Nayutar::Action::"Reference", resource);`,
			tenant:    "acme",
			principal: identity.Principal{Type: "Nayutar::Group", ID: "ops"},
		},
		{
			name:      "Nayutar::Controller denied under broad permit",
			policies:  `permit(principal, action, resource);`,
			tenant:    "acme",
			principal: identity.Principal{Type: "Nayutar::Controller", ID: "workload"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			auth := mustAuthorizer(t, mustPolicySet(t, tc.policies), nil)
			req := baseRequest()
			req.Tenant = tc.tenant
			req.Principal = tc.principal
			if auth.Authorize(req) {
				t.Fatalf("Authorize(%+v) = true, want false", req)
			}
		})
	}
}

func TestNewRejectsNonUnitWithTenantAncestor(t *testing.T) {
	td := testTrustDomain(t)
	ps := mustPolicySet(t, `permit(principal in Nayutar::Tenant::"acme", action == Nayutar::Action::"Reference", resource);`)

	acmeTenant := cedar.NewEntityUID(cedar.EntityType(identity.EntityTypeTenant), "acme")
	unitAcme, err := identity.NewUnit(td, "acme", "web")
	if err != nil {
		t.Fatalf("NewUnit acme: %v", err)
	}
	userAlice, err := identity.NewUser(td, "alice")
	if err != nil {
		t.Fatalf("NewUser alice: %v", err)
	}
	ctrlWL, err := identity.NewController(td, "workload")
	if err != nil {
		t.Fatalf("NewController workload: %v", err)
	}
	nodeN1, err := identity.NewNode(td, "n1")
	if err != nil {
		t.Fatalf("NewNode n1: %v", err)
	}

	unitUID := cedar.NewEntityUID(cedar.EntityType(identity.PrincipalTypeUnit), cedar.String(unitAcme.String()))
	group1 := cedar.NewEntityUID("Group", "g1")
	group2 := cedar.NewEntityUID("Group", "g2")
	cycA := cedar.NewEntityUID("Group", "cyc-a")
	cycB := cedar.NewEntityUID("Group", "cyc-b")

	nonUnitEntities := []struct {
		name string
		uid  cedar.EntityUID
	}{
		{"Nayutar::User", cedar.NewEntityUID("Nayutar::User", cedar.String(userAlice.String()))},
		{"Nayutar::Group", cedar.NewEntityUID("Nayutar::Group", "ops")},
		{"Nayutar::Controller", cedar.NewEntityUID("Nayutar::Controller", cedar.String(ctrlWL.String()))},
		{"Nayutar::Node", cedar.NewEntityUID("Nayutar::Node", cedar.String(nodeN1.String()))},
		{"User", cedar.NewEntityUID("User", "alice")},
		{"Group", cedar.NewEntityUID("Group", "devs")},
		{"ServiceAccount", cedar.NewEntityUID("ServiceAccount", "hpa")},
	}

	for _, ent := range nonUnitEntities {
		t.Run("direct/"+ent.name, func(t *testing.T) {
			entities := cedar.EntityMap{
				ent.uid: {UID: ent.uid, Parents: cedar.NewEntityUIDSet(acmeTenant)},
			}
			if _, err := refcedar.New(ps, entities, td); err == nil {
				t.Fatalf("New() accepted %s with direct Tenant parent", ent.name)
			}
		})
		t.Run("transitive/"+ent.name, func(t *testing.T) {
			entities := cedar.EntityMap{
				ent.uid: {UID: ent.uid, Parents: cedar.NewEntityUIDSet(group1)},
				group1:  {UID: group1, Parents: cedar.NewEntityUIDSet(group2)},
				group2:  {UID: group2, Parents: cedar.NewEntityUIDSet(acmeTenant)},
			}
			if _, err := refcedar.New(ps, entities, td); err == nil {
				t.Fatalf("New() accepted %s with transitive Tenant ancestor", ent.name)
			}
		})
		t.Run("cyclic-transitive/"+ent.name, func(t *testing.T) {
			entities := cedar.EntityMap{
				ent.uid: {UID: ent.uid, Parents: cedar.NewEntityUIDSet(cycA)},
				cycA:    {UID: cycA, Parents: cedar.NewEntityUIDSet(cycB)},
				cycB:    {UID: cycB, Parents: cedar.NewEntityUIDSet(cycA, acmeTenant)},
			}
			if _, err := refcedar.New(ps, entities, td); err == nil {
				t.Fatalf("New() accepted %s with cyclic transitive Tenant ancestor", ent.name)
			}
		})
	}

	t.Run("unit through intermediate group to same tenant rejected", func(t *testing.T) {
		entities := cedar.EntityMap{
			unitUID: {UID: unitUID, Parents: cedar.NewEntityUIDSet(group1)},
			group1:  {UID: group1, Parents: cedar.NewEntityUIDSet(acmeTenant)},
		}
		if _, err := refcedar.New(ps, entities, td); err == nil {
			t.Fatal("New() accepted Unit -> Group -> same Tenant")
		}
	})

	t.Run("non-KindUnit SPIFFE URI in Nayutar::Unit entity rejected", func(t *testing.T) {
		for _, badURI := range []string{userAlice.String(), ctrlWL.String(), nodeN1.String()} {
			badUID := cedar.NewEntityUID(cedar.EntityType(identity.PrincipalTypeUnit), cedar.String(badURI))
			entities := cedar.EntityMap{
				badUID: {UID: badUID},
			}
			if _, err := refcedar.New(ps, entities, td); err == nil {
				t.Fatalf("New() accepted Nayutar::Unit with non-unit SPIFFE URI %q", badURI)
			}
		}
	})

	t.Run("mismatched map key and entity UID rejected for non-unit non-tenant entity", func(t *testing.T) {
		keyUID := cedar.NewEntityUID("User", "alice")
		entUID := cedar.NewEntityUID("User", "bob")
		entities := cedar.EntityMap{
			keyUID: {UID: entUID},
		}
		if _, err := refcedar.New(ps, entities, td); err == nil {
			t.Fatal("New() accepted mismatched map key and entity UID for User")
		}
	})
}
