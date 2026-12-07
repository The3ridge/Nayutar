// Package refcedar implements refs.Authorizer using cedar-go.
package refcedar

import (
	"fmt"

	"github.com/cedar-policy/cedar-go"
	"github.com/cedar-policy/cedar-go/types"

	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

const (
	actionEntityType = cedar.EntityType("Nayutar::Action")
	actionID         = cedar.String("Reference")
	objectEntityType = cedar.EntityType("Nayutar::Object")
	unitEntityType   = cedar.EntityType(identity.PrincipalTypeUnit)
	tenantEntityType = cedar.EntityType(identity.EntityTypeTenant)
)

var referenceActionUID = cedar.NewEntityUID(actionEntityType, actionID)

// Authorizer evaluates reference authorization requests against a Cedar policy set and entity store.
type Authorizer struct {
	policies    *cedar.PolicySet
	entities    cedar.EntityMap
	trustDomain identity.TrustDomain
}

var _ refs.Authorizer = (*Authorizer)(nil)

// New returns an Authorizer configured with policies, entities, and a mandatory trust domain.
// A nil policies argument is treated as an empty policy set.
// It rejects a zero or invalid trust domain, any Nayutar::Object entity or reference,
// malformed or transitively nested Nayutar::Tenant entities, invalid or contradictory
// Nayutar::Unit entities (including any transitive foreign Nayutar::Tenant ancestor),
// and any entity having a Nayutar::Unit parent.
func New(policies *cedar.PolicySet, entities cedar.EntityMap, trustDomain identity.TrustDomain) (*Authorizer, error) {
	if _, err := identity.ParseTrustDomain(trustDomain.String()); err != nil {
		return nil, fmt.Errorf("refcedar: %w", err)
	}
	cloned := entities.Clone()
	for uid, ent := range cloned {
		if uid.Type == objectEntityType || ent.UID.Type == objectEntityType {
			return nil, fmt.Errorf("refcedar: entities must not contain %s (%s)", objectEntityType, uid)
		}
		for parent := range ent.Parents.All() {
			if parent.Type == objectEntityType {
				return nil, fmt.Errorf("refcedar: entity %s parents must not contain %s (%s)", uid, objectEntityType, parent)
			}
			if parent.Type == unitEntityType {
				return nil, fmt.Errorf("refcedar: entity %s parents must not contain %s (%s)", uid, unitEntityType, parent)
			}
		}
		if bad, ok := findObjectUID(ent.Attributes); ok {
			return nil, fmt.Errorf("refcedar: entity %s attributes must not contain %s (%s)", uid, objectEntityType, bad)
		}
		if bad, ok := findObjectUID(ent.Tags); ok {
			return nil, fmt.Errorf("refcedar: entity %s tags must not contain %s (%s)", uid, objectEntityType, bad)
		}
		if uid.Type == tenantEntityType || ent.UID.Type == tenantEntityType {
			if uid != ent.UID {
				return nil, fmt.Errorf("refcedar: %s key %s does not match entity UID %s", tenantEntityType, uid, ent.UID)
			}
			if err := keyspace.ValidateTenant(string(uid.ID)); err != nil {
				return nil, fmt.Errorf("refcedar: invalid %s ID %q: %w", tenantEntityType, uid.ID, err)
			}
			if err := validateTransitiveTenants(cloned, uid, ""); err != nil {
				return nil, err
			}
		}
		if uid.Type == unitEntityType || ent.UID.Type == unitEntityType {
			if uid != ent.UID {
				return nil, fmt.Errorf("refcedar: %s key %s does not match entity UID %s", unitEntityType, uid, ent.UID)
			}
			parsedID, err := identity.Parse(string(uid.ID), trustDomain)
			if err != nil {
				return nil, fmt.Errorf("refcedar: invalid %s %s: %w", unitEntityType, uid, err)
			}
			if err := validateTransitiveTenants(cloned, uid, parsedID.Tenant()); err != nil {
				return nil, err
			}
			if err := validateUnitStaticAttributes(uid, ent.Attributes, parsedID); err != nil {
				return nil, err
			}
		}
	}
	if policies == nil {
		policies = cedar.NewPolicySet()
	}
	return &Authorizer{
		policies:    policies,
		entities:    cloned,
		trustDomain: trustDomain,
	}, nil
}

func validateTransitiveTenants(entities cedar.EntityMap, start cedar.EntityUID, allowedTenant string) error {
	startEnt, ok := entities[start]
	if !ok {
		return nil
	}
	visited := make(map[cedar.EntityUID]struct{})
	queue := make([]cedar.EntityUID, 0, startEnt.Parents.Len())
	for p := range startEnt.Parents.All() {
		queue = append(queue, p)
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if _, seen := visited[cur]; seen {
			continue
		}
		visited[cur] = struct{}{}
		if cur.Type == tenantEntityType && (allowedTenant == "" || string(cur.ID) != allowedTenant) {
			return fmt.Errorf("refcedar: entity %s transitively inherits forbidden %s ancestor %s", start, tenantEntityType, cur)
		}
		if ent, exists := entities[cur]; exists {
			for p := range ent.Parents.All() {
				if _, seen := visited[p]; !seen {
					queue = append(queue, p)
				}
			}
		}
	}
	return nil
}

func validateUnitStaticAttributes(uid cedar.EntityUID, attrs cedar.Record, id identity.ID) error {
	reserved := []struct {
		key  cedar.String
		want cedar.String
	}{
		{"trustDomain", cedar.String(id.TrustDomain().String())},
		{"tenant", cedar.String(id.Tenant())},
		{"unit", cedar.String(id.Unit())},
		{"spiffeID", cedar.String(id.String())},
	}
	for _, r := range reserved {
		val, ok := attrs.Get(r.key)
		if !ok {
			continue
		}
		s, isStr := val.(cedar.String)
		if !isStr || s != r.want {
			return fmt.Errorf("refcedar: %s %s attribute %q contradicts parsed identity", unitEntityType, uid, r.key)
		}
	}
	return nil
}

// UnitEntity constructs the canonical Cedar entity for a workload unit identity.
func UnitEntity(id identity.ID) (cedar.Entity, error) {
	if id.IsZero() || id.Kind() != identity.KindUnit {
		return cedar.Entity{}, fmt.Errorf("refcedar: %w: invalid unit identity", identity.ErrInvalidPrincipal)
	}
	return cedar.Entity{
		UID:     cedar.NewEntityUID(unitEntityType, cedar.String(id.String())),
		Parents: cedar.NewEntityUIDSet(cedar.NewEntityUID(tenantEntityType, cedar.String(id.Tenant()))),
		Attributes: cedar.NewRecord(cedar.RecordMap{
			"trustDomain": cedar.String(id.TrustDomain().String()),
			"tenant":      cedar.String(id.Tenant()),
			"unit":        cedar.String(id.Unit()),
			"spiffeID":    cedar.String(id.String()),
		}),
	}, nil
}

func findObjectUID(v cedar.Value) (cedar.EntityUID, bool) {
	switch x := v.(type) {
	case cedar.EntityUID:
		if x.Type == objectEntityType {
			return x, true
		}
	case *cedar.EntityUID:
		if x != nil && x.Type == objectEntityType {
			return *x, true
		}
	case cedar.Record:
		for _, elem := range x.All() {
			if bad, ok := findObjectUID(elem); ok {
				return bad, true
			}
		}
	case *cedar.Record:
		if x != nil {
			for _, elem := range x.All() {
				if bad, ok := findObjectUID(elem); ok {
					return bad, true
				}
			}
		}
	case cedar.Set:
		for elem := range x.All() {
			if bad, ok := findObjectUID(elem); ok {
				return bad, true
			}
		}
	case *cedar.Set:
		if x != nil {
			for elem := range x.All() {
				if bad, ok := findObjectUID(elem); ok {
					return bad, true
				}
			}
		}
	}
	return cedar.EntityUID{}, false
}

// Authorize reports whether req is allowed by the configured Cedar policies and entities.
func (a *Authorizer) Authorize(req refs.Request) bool {
	if a == nil || a.policies == nil || a.trustDomain.IsZero() || req.Principal.Type == "" || req.Principal.ID == "" {
		return false
	}
	if identity.IsReservedPrincipalType(req.Principal.Type) {
		return false
	}
	principalType, err := types.NewEntityType(req.Principal.Type)
	if err != nil {
		return false
	}
	if err := keyspace.ValidateTenant(req.Tenant); err != nil {
		return false
	}
	if err := keyspace.ValidateName(req.Source.Name); err != nil {
		return false
	}
	if err := keyspace.ValidateName(req.Target.Name); err != nil {
		return false
	}
	targetQKind, err := keyspace.QualifiedKind(req.Target.Group, req.Target.Kind)
	if err != nil {
		return false
	}
	sourceQKind, err := keyspace.QualifiedKind(req.Source.Group, req.Source.Kind)
	if err != nil {
		return false
	}

	var (
		unitID  identity.ID
		hasUnit bool
	)
	if req.Principal.Type == identity.PrincipalTypeUnit {
		parsedID, err := identity.FromPrincipal(req.Principal, a.trustDomain)
		if err != nil {
			return false
		}
		if err := parsedID.CheckTenant(req.Tenant); err != nil {
			return false
		}
		unitID = parsedID
		hasUnit = true
	}

	resourceUID := cedar.NewEntityUID(
		objectEntityType,
		cedar.String(req.Tenant+"/"+targetQKind+"/"+req.Target.Name),
	)

	cedarReq := cedar.Request{
		Principal: cedar.NewEntityUID(principalType, cedar.String(req.Principal.ID)),
		Action:    referenceActionUID,
		Resource:  resourceUID,
		Context: cedar.NewRecord(cedar.RecordMap{
			"tenant":     cedar.String(req.Tenant),
			"sourceKind": cedar.String(sourceQKind),
			"sourceName": cedar.String(req.Source.Name),
			"sourcePath": cedar.String(req.SourcePath),
		}),
	}

	var entities types.EntityGetter = a.entities
	if req.TargetExists || hasUnit {
		re := requestEntities{base: a.entities}
		if req.TargetExists {
			re.hasResource = true
			re.resource = cedar.Entity{
				UID:     resourceUID,
				Parents: cedar.NewEntityUIDSet(),
				Attributes: cedar.NewRecord(cedar.RecordMap{
					"tenant": cedar.String(req.Tenant),
					"kind":   cedar.String(targetQKind),
					"name":   cedar.String(req.Target.Name),
					"labels": labelsRecord(req.TargetLabels),
				}),
			}
		}
		if hasUnit {
			unitEnt, err := UnitEntity(unitID)
			if err != nil {
				return false
			}
			if staticEnt, ok := a.entities.Get(unitEnt.UID); ok {
				unitEnt = mergeUnitEntity(unitEnt, staticEnt)
			}
			re.hasUnit = true
			re.unit = unitEnt
			re.hasTenant = true
			re.tenant = cedar.Entity{
				UID:        cedar.NewEntityUID(tenantEntityType, cedar.String(unitID.Tenant())),
				Parents:    cedar.NewEntityUIDSet(),
				Attributes: cedar.NewRecord(nil),
			}
		}
		entities = re
	}

	decision, diag := cedar.Authorize(a.policies, entities, cedarReq)
	// cedar-go skips policies that error during evaluation, so treat any evaluation error as deny to fail closed.
	return decision == cedar.Allow && len(diag.Errors) == 0
}

type requestEntities struct {
	base        cedar.EntityMap
	hasResource bool
	resource    cedar.Entity
	hasUnit     bool
	unit        cedar.Entity
	hasTenant   bool
	tenant      cedar.Entity
}

func (e requestEntities) Get(uid cedar.EntityUID) (cedar.Entity, bool) {
	if e.hasResource && uid == e.resource.UID {
		return e.resource, true
	}
	if e.hasUnit && uid == e.unit.UID {
		return e.unit, true
	}
	if e.hasTenant && uid == e.tenant.UID {
		return e.tenant, true
	}
	return e.base.Get(uid)
}

func mergeUnitEntity(base, static cedar.Entity) cedar.Entity {
	parents := make([]cedar.EntityUID, 0, base.Parents.Len()+static.Parents.Len())
	for p := range base.Parents.All() {
		parents = append(parents, p)
	}
	for p := range static.Parents.All() {
		if p.Type == tenantEntityType || p.Type == objectEntityType || p.Type == unitEntityType {
			continue
		}
		parents = append(parents, p)
	}
	attrs := make(cedar.RecordMap, static.Attributes.Len()+base.Attributes.Len())
	for k, v := range static.Attributes.All() {
		attrs[k] = v
	}
	for k, v := range base.Attributes.All() {
		attrs[k] = v
	}
	return cedar.Entity{
		UID:        base.UID,
		Parents:    cedar.NewEntityUIDSet(parents...),
		Attributes: cedar.NewRecord(attrs),
		Tags:       static.Tags,
	}
}

func labelsRecord(labels map[string]string) cedar.Record {
	if len(labels) == 0 {
		return cedar.NewRecord(nil)
	}
	m := make(cedar.RecordMap, len(labels))
	for k, v := range labels {
		m[cedar.String(k)] = cedar.String(v)
	}
	return cedar.NewRecord(m)
}
