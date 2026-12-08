// Package controller implements the Welder-inspired request-centric rely-guarantee
// scope enforcement, CAS-only Retry-on-Conflict (RoC) transaction abstraction, pure
// two-layer reconciler cores, and watchcache-backed SDK runner specified by ADR 0038.
package controller

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

// ErrOutOfScope is returned whenever a controller request violates its declared ControllerScope.
var ErrOutOfScope = errors.New("controller: request out of scope")

// Verb identifies a controller read, watch, or write operation.
type Verb uint8

const (
	VerbGet Verb = iota + 1
	VerbList
	VerbWatch
	VerbApply
	VerbPrune
	VerbDelete
	VerbUpdateStatus
	VerbPatchStatus
	VerbApplyExact
)

// String returns the canonical name of v.
func (v Verb) String() string {
	switch v {
	case VerbGet:
		return "get"
	case VerbList:
		return "list"
	case VerbWatch:
		return "watch"
	case VerbApply:
		return "apply"
	case VerbPrune:
		return "prune"
	case VerbDelete:
		return "delete"
	case VerbUpdateStatus:
		return "updateStatus"
	case VerbPatchStatus:
		return "patchStatus"
	case VerbApplyExact:
		return "applyExact"
	default:
		return fmt.Sprintf("Verb(%d)", v)
	}
}

// IsRead reports whether v is a read or watch verb.
func (v Verb) IsRead() bool {
	return v == VerbGet || v == VerbList || v == VerbWatch
}

// IsWrite reports whether v is a mutating verb.
func (v Verb) IsWrite() bool {
	return v == VerbApply || v == VerbPrune || v == VerbApplyExact || v == VerbDelete || v == VerbUpdateStatus || v == VerbPatchStatus
}

// Entrance selects which resource envelope entrance a request targets.
type Entrance uint8

const (
	EntranceNone Entrance = iota
	EntranceSpec
	EntranceStatus
)

// String returns the canonical name of e.
func (e Entrance) String() string {
	switch e {
	case EntranceNone:
		return "none"
	case EntranceSpec:
		return "spec"
	case EntranceStatus:
		return "status"
	default:
		return fmt.Sprintf("Entrance(%d)", e)
	}
}

// SysResource identifies a cluster-wide read-only /sys/ resource family.
type SysResource string

const (
	// SysNodes grants read-only access to /sys/nodes/* liveness records.
	SysNodes SysResource = "/sys/nodes/"
	// SysNodeHealth grants read-only access to /sys/node-health/* node-health records.
	SysNodeHealth SysResource = "/sys/node-health/"
)

// GroupKind identifies a resource kind within a group.
type GroupKind struct {
	Group string
	Kind  string
}

// WritePerm authorizes one (group, kind, entrance, verb) write tuple.
type WritePerm struct {
	Group    string
	Kind     string
	Entrance Entrance
	Verb     Verb
}

// RefProof witnesses that a non-primary intra-tenant read target is referenced by a
// primary object via both the /t/<tenant>/ref/... back-reference index and the source
// object's spec LKAL Ref fields (ADR 0010 D7 / ADR 0026 D8).
type RefProof struct {
	Source         keyspace.Object
	BackRefPresent bool
	SourceDoc      lkal.Record
}

// Request describes one controller read, watch, or write operation checked by InScope.
type Request struct {
	Tenant       string
	SysResource  SysResource
	Object       keyspace.Object
	Entrance     Entrance
	Verb         Verb
	LeafPaths    []ownership.Path
	Declaration  *lkal.Record
	StatusPaths  []ownership.Path
	TestPaths    []ownership.Path
	RefProof     *RefProof
	IdentityHash string
}

// BindingChecker is the extension point for cross-tenant Export/Binding read authorization.
type BindingChecker interface {
	AllowBinding(controller string, req Request) bool
}

// IntraTenantOnlyBindingChecker is the fail-closed default checker rejecting cross-tenant bindings.
type IntraTenantOnlyBindingChecker struct{}

// AllowBinding always returns false.
func (IntraTenantOnlyBindingChecker) AllowBinding(string, Request) bool { return false }

// ControllerScope is the immutable request-centric rely-guarantee scope descriptor of one controller.
type ControllerScope struct {
	Name            string
	Tenants         []string
	ReadOnlySys     []SysResource
	PrimaryKinds    []GroupKind
	RefSourceKinds  []GroupKind
	Writes          []WritePerm
	OwnershipScopes map[GroupKind]ownership.Scope
	StatusPrefixes  map[GroupKind][]ownership.Path
	Bindings        BindingChecker
}

// Clone returns a deep copy of s so caller mutations cannot affect a stored scope.
func (s ControllerScope) Clone() ControllerScope {
	out := ControllerScope{
		Name:           s.Name,
		Tenants:        slices.Clone(s.Tenants),
		ReadOnlySys:    slices.Clone(s.ReadOnlySys),
		PrimaryKinds:   slices.Clone(s.PrimaryKinds),
		RefSourceKinds: slices.Clone(s.RefSourceKinds),
		Writes:         slices.Clone(s.Writes),
		Bindings:       s.Bindings,
	}
	if s.OwnershipScopes != nil {
		out.OwnershipScopes = make(map[GroupKind]ownership.Scope, len(s.OwnershipScopes))
		for k, v := range s.OwnershipScopes {
			if cloned, err := ownership.NewScope(v.Rules()...); err == nil {
				out.OwnershipScopes[k] = cloned
			} else {
				out.OwnershipScopes[k] = v
			}
		}
	}
	if s.StatusPrefixes != nil {
		out.StatusPrefixes = make(map[GroupKind][]ownership.Path, len(s.StatusPrefixes))
		for k, paths := range s.StatusPrefixes {
			if paths == nil {
				out.StatusPrefixes[k] = nil
				continue
			}
			cp := make([]ownership.Path, len(paths))
			for i, p := range paths {
				cp[i] = slices.Clone(p)
			}
			out.StatusPrefixes[k] = cp
		}
	}
	return out
}

// InScope enforces all four ADR 0038 Decision 2 boundaries fail-closed, returning ErrOutOfScope on any violation.
func InScope(scope ControllerScope, req Request) error {
	if !req.Verb.IsRead() && !req.Verb.IsWrite() {
		return fmt.Errorf("%w: unknown verb %v", ErrOutOfScope, req.Verb)
	}
	if len(req.TestPaths) > 0 && req.Verb != VerbPatchStatus {
		return fmt.Errorf("%w: TestPaths only permitted on patchStatus", ErrOutOfScope)
	}

	// 1. Cluster-wide /sys/ boundary: strictly read-only and explicitly allowlisted.
	if req.SysResource != "" {
		if req.Tenant != "" || req.Object != (keyspace.Object{}) || req.Entrance != EntranceNone {
			return fmt.Errorf("%w: /sys/ request must not carry tenant, object, or entrance", ErrOutOfScope)
		}
		if !req.Verb.IsRead() {
			return fmt.Errorf("%w: write verb %s forbidden on system resource %q", ErrOutOfScope, req.Verb, req.SysResource)
		}
		if !slices.Contains(scope.ReadOnlySys, req.SysResource) {
			return fmt.Errorf("%w: system resource %q not in controller %q readOnlySys allowlist", ErrOutOfScope, req.SysResource, scope.Name)
		}
		return nil
	}

	// 2. Tenant boundary (extensible via BindingChecker for future cross-tenant bindings).
	if err := keyspace.ValidateTenant(req.Tenant); err != nil {
		return fmt.Errorf("%w: invalid tenant %q: %v", ErrOutOfScope, req.Tenant, err)
	}
	inTenant := slices.Contains(scope.Tenants, req.Tenant)
	if !inTenant {
		if req.Verb.IsRead() && req.IdentityHash != "" && bindingAllows(scope, req) {
			return validateReadObjectIdentity(req)
		}
		return fmt.Errorf("%w: tenant %q outside controller %q scope", ErrOutOfScope, req.Tenant, scope.Name)
	}

	if err := keyspace.ValidateGroup(req.Object.Group); err != nil {
		return fmt.Errorf("%w: invalid group %q", ErrOutOfScope, req.Object.Group)
	}
	if err := keyspace.ValidateKind(req.Object.Kind); err != nil {
		return fmt.Errorf("%w: invalid kind %q", ErrOutOfScope, req.Object.Kind)
	}
	gk := GroupKind{Group: req.Object.Group, Kind: req.Object.Kind}

	// 3. Read / Watch boundary (ADR 0010 D7 + ADR 0026 D8).
	if req.Verb.IsRead() {
		if req.Entrance != EntranceNone {
			return fmt.Errorf("%w: read verb %s must use EntranceNone", ErrOutOfScope, req.Verb)
		}
		if err := validateReadObjectIdentity(req); err != nil {
			return err
		}
		if slices.Contains(scope.PrimaryKinds, gk) {
			return nil
		}
		if req.Verb != VerbGet {
			return fmt.Errorf("%w: %s on non-primary kind %s/%s forbidden", ErrOutOfScope, req.Verb, gk.Group, gk.Kind)
		}
		if req.IdentityHash != "" && bindingAllows(scope, req) {
			return nil
		}
		return checkRefProof(scope, req.Object, req.RefProof)
	}

	// 4. Write boundary: (group, kind, entrance, verb) + leaf-path / status-prefix checks.
	if err := keyspace.ValidateName(req.Object.Name); err != nil {
		return fmt.Errorf("%w: invalid object name %q", ErrOutOfScope, req.Object.Name)
	}
	switch req.Verb {
	case VerbApply, VerbPrune, VerbApplyExact, VerbDelete:
		if req.Entrance != EntranceSpec {
			return fmt.Errorf("%w: verb %s requires EntranceSpec", ErrOutOfScope, req.Verb)
		}
	case VerbUpdateStatus, VerbPatchStatus:
		if req.Entrance != EntranceStatus {
			return fmt.Errorf("%w: verb %s requires EntranceStatus", ErrOutOfScope, req.Verb)
		}
	}
	wantPerm := WritePerm{
		Group:    gk.Group,
		Kind:     gk.Kind,
		Entrance: req.Entrance,
		Verb:     req.Verb,
	}
	if !slices.Contains(scope.Writes, wantPerm) {
		return fmt.Errorf("%w: write (%s/%s, %s, %s) denied for controller %q", ErrOutOfScope, gk.Group, gk.Kind, req.Entrance, req.Verb, scope.Name)
	}

	if req.Entrance == EntranceSpec && (req.Verb == VerbApply || req.Verb == VerbPrune || req.Verb == VerbApplyExact) {
		ownScope, ok := scope.OwnershipScopes[gk]
		if !ok {
			return fmt.Errorf("%w: missing ownership scope for %s/%s", ErrOutOfScope, gk.Group, gk.Kind)
		}
		if err := ownScope.Validate(); err != nil {
			return fmt.Errorf("%w: invalid ownership scope: %v", ErrOutOfScope, err)
		}
		reqPerm := ownership.PermSet | ownership.PermOwn
		if req.Verb == VerbPrune || req.Verb == VerbApplyExact {
			if req.Verb == VerbPrune {
				reqPerm |= ownership.PermDelete
			}
			hasDeleteRule := false
			for _, r := range ownScope.Rules() {
				if r.Perms.Has(ownership.PermDelete) {
					hasDeleteRule = true
					break
				}
			}
			if !hasDeleteRule {
				return fmt.Errorf("%w: ownership scope for %s/%s does not grant Delete for %s", ErrOutOfScope, gk.Group, gk.Kind, req.Verb)
			}
		}
		var paths []ownership.Path
		if len(req.LeafPaths) > 0 {
			paths = append(paths, req.LeafPaths...)
		}
		if req.Declaration != nil {
			projected, err := ownership.ProjectDeclaration(*req.Declaration, false)
			if err != nil {
				return fmt.Errorf("%w: project declaration: %v", ErrOutOfScope, err)
			}
			for _, lf := range projected {
				paths = append(paths, lf.Path)
			}
		}
		if (req.Verb == VerbApply || req.Verb == VerbApplyExact) && len(paths) == 0 {
			return fmt.Errorf("%w: %s request must specify leaf paths or non-empty declaration", ErrOutOfScope, req.Verb)
		}
		for _, p := range paths {
			if !ownScope.Allows(p, reqPerm) {
				return fmt.Errorf("%w: leaf path %s exceeds ownership scope for %s/%s", ErrOutOfScope, p.String(), gk.Group, gk.Kind)
			}
		}
		return nil
	}

	if req.Entrance == EntranceStatus {
		if req.Verb == VerbPatchStatus {
			if len(req.StatusPaths) == 0 {
				return fmt.Errorf("%w: patchStatus on %s/%s must declare at least one mutation StatusPath", ErrOutOfScope, gk.Group, gk.Kind)
			}
			for _, sp := range req.StatusPaths {
				if !isValidStatusMutationPath(sp) {
					return fmt.Errorf("%w: invalid patchStatus mutation path %q", ErrOutOfScope, sp.String())
				}
			}
			if len(req.TestPaths) > 0 && !slices.Contains(scope.PrimaryKinds, gk) {
				return fmt.Errorf("%w: patchStatus TestPaths on non-primary kind %s/%s forbidden", ErrOutOfScope, gk.Group, gk.Kind)
			}
			for _, tp := range req.TestPaths {
				if !isValidTestPath(tp) {
					return fmt.Errorf("%w: invalid patchStatus test path %q", ErrOutOfScope, tp.String())
				}
			}
		}
		if prefixes := scope.StatusPrefixes[gk]; len(prefixes) > 0 {
			if len(req.StatusPaths) == 0 {
				return fmt.Errorf("%w: restricted status write on %s/%s must declare StatusPaths", ErrOutOfScope, gk.Group, gk.Kind)
			}
			for _, sp := range req.StatusPaths {
				if !matchesAnyPrefix(sp, prefixes) {
					return fmt.Errorf("%w: status path %s outside controller %q status prefixes", ErrOutOfScope, sp.String(), scope.Name)
				}
			}
		}
	}
	return nil
}

func validateReadObjectIdentity(req Request) error {
	if err := keyspace.ValidateGroup(req.Object.Group); err != nil {
		return fmt.Errorf("%w: invalid group %q", ErrOutOfScope, req.Object.Group)
	}
	if err := keyspace.ValidateKind(req.Object.Kind); err != nil {
		return fmt.Errorf("%w: invalid kind %q", ErrOutOfScope, req.Object.Kind)
	}
	if req.Verb == VerbGet {
		if err := keyspace.ValidateName(req.Object.Name); err != nil {
			return fmt.Errorf("%w: invalid object name %q", ErrOutOfScope, req.Object.Name)
		}
	} else if req.Object.Name != "" {
		return fmt.Errorf("%w: %s must not specify object name %q", ErrOutOfScope, req.Verb, req.Object.Name)
	}
	return nil
}

func bindingAllows(scope ControllerScope, req Request) bool {
	checker := scope.Bindings
	if checker == nil {
		checker = IntraTenantOnlyBindingChecker{}
	}
	return checker.AllowBinding(scope.Name, req)
}

func checkRefReadPreflight(scope ControllerScope, req Request, source keyspace.Object) error {
	if err := keyspace.ValidateTenant(req.Tenant); err != nil {
		return fmt.Errorf("%w: invalid tenant %q: %v", ErrOutOfScope, req.Tenant, err)
	}
	inTenant := slices.Contains(scope.Tenants, req.Tenant)
	if !inTenant {
		if req.Verb.IsRead() && req.IdentityHash != "" && bindingAllows(scope, req) {
			return validateReadObjectIdentity(req)
		}
		return fmt.Errorf("%w: tenant %q outside controller %q scope", ErrOutOfScope, req.Tenant, scope.Name)
	}
	if err := validateReadObjectIdentity(req); err != nil {
		return err
	}
	if err := validateReadObjectIdentity(Request{
		Tenant:   req.Tenant,
		Object:   source,
		Entrance: EntranceNone,
		Verb:     VerbGet,
	}); err != nil {
		return err
	}
	if req.IdentityHash != "" && bindingAllows(scope, req) {
		return nil
	}
	srcGK := GroupKind{Group: source.Group, Kind: source.Kind}
	if !slices.Contains(scope.PrimaryKinds, srcGK) || !slices.Contains(scope.RefSourceKinds, srcGK) {
		return fmt.Errorf("%w: RefProof source kind %s/%s is not an allowed ref source kind of controller %q", ErrOutOfScope, srcGK.Group, srcGK.Kind, scope.Name)
	}
	return nil
}

func checkRefProof(scope ControllerScope, target keyspace.Object, proof *RefProof) error {
	if proof == nil {
		return fmt.Errorf("%w: reading non-primary object %s/%s/%s requires RefProof", ErrOutOfScope, target.Group, target.Kind, target.Name)
	}
	if !proof.BackRefPresent {
		return fmt.Errorf("%w: back-reference index missing for target %s/%s/%s from %s/%s/%s",
			ErrOutOfScope, target.Group, target.Kind, target.Name, proof.Source.Group, proof.Source.Kind, proof.Source.Name)
	}
	srcGK := GroupKind{Group: proof.Source.Group, Kind: proof.Source.Kind}
	if !slices.Contains(scope.PrimaryKinds, srcGK) || !slices.Contains(scope.RefSourceKinds, srcGK) {
		return fmt.Errorf("%w: RefProof source kind %s/%s is not an allowed ref source kind of controller %q", ErrOutOfScope, srcGK.Group, srcGK.Kind, scope.Name)
	}
	docObj, err := envelope.Object(proof.SourceDoc)
	if err != nil || docObj != proof.Source {
		return fmt.Errorf("%w: RefProof source document identity does not match %v", ErrOutOfScope, proof.Source)
	}
	if !docSpecReferences(proof.SourceDoc, target) {
		return fmt.Errorf("%w: RefProof source document %v spec does not reference target %v", ErrOutOfScope, proof.Source, target)
	}
	return nil
}

func docSpecReferences(doc lkal.Record, target keyspace.Object) bool {
	for _, f := range doc.Fields {
		if f.Key == "spec" {
			return valueReferences(f.Value, target)
		}
	}
	return false
}

func valueReferences(v lkal.Value, target keyspace.Object) bool {
	switch x := v.(type) {
	case lkal.Ref:
		parsed, err := refs.Parse(x)
		return err == nil && parsed.Object == target
	case lkal.Record:
		for _, f := range x.Fields {
			if valueReferences(f.Value, target) {
				return true
			}
		}
		return false
	case lkal.List:
		for _, el := range x {
			if valueReferences(el, target) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func isValidTestPath(p ownership.Path) bool {
	if len(p) < 2 || ownership.ValidatePath(p) != nil {
		return false
	}
	switch p[0] {
	case "meta", "spec", "status":
	default:
		return false
	}
	for _, seg := range p {
		if seg == "." || seg == ".." || strings.Contains(seg, "/") {
			return false
		}
	}
	return true
}

func isValidStatusMutationPath(p ownership.Path) bool {
	return isValidTestPath(p) && p[0] == "status"
}

func matchesAnyPrefix(p ownership.Path, prefixes []ownership.Path) bool {
	if len(p) == 0 {
		return false
	}
	for _, pfx := range prefixes {
		if pfx.Equal(p) || pfx.IsProperAncestorOf(p) {
			return true
		}
	}
	return false
}

// ScopesDisjoint reports whether two controller scopes have disjoint write footprints
// across every (group, kind, entrance) tuple (for EntranceSpec, disjoint leaf-path scopes;
// for EntranceStatus, disjoint status prefixes).
func ScopesDisjoint(a, b ControllerScope) bool {
	for _, wa := range a.Writes {
		for _, wb := range b.Writes {
			if wa.Group != wb.Group || wa.Kind != wb.Kind || wa.Entrance != wb.Entrance {
				continue
			}
			gk := GroupKind{Group: wa.Group, Kind: wa.Kind}
			switch wa.Entrance {
			case EntranceSpec:
				// Two controllers must not both hold Delete on the same kind;
				// a parent lifecycle owner's Delete is disjoint from a sibling's leaf-path Apply/Prune/ApplyExact.
				if wa.Verb == VerbDelete && wb.Verb == VerbDelete {
					return false
				}
				if wa.Verb == VerbDelete || wb.Verb == VerbDelete {
					continue
				}
				sa, oka := a.OwnershipScopes[gk]
				sb, okb := b.OwnershipScopes[gk]
				if !oka || !okb || ownershipScopesOverlap(sa, sb) {
					return false
				}
			case EntranceStatus:
				pa := a.StatusPrefixes[gk]
				pb := b.StatusPrefixes[gk]
				if len(pa) == 0 || len(pb) == 0 || statusPrefixesOverlap(pa, pb) {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

func ownershipScopesOverlap(a, b ownership.Scope) bool {
	for _, ra := range a.Rules() {
		for _, rb := range b.Rules() {
			if rulesOverlap(ra, rb) {
				return true
			}
		}
	}
	return false
}

func rulesOverlap(a, b ownership.Rule) bool {
	if a.Match == ownership.MatchRoot || b.Match == ownership.MatchRoot {
		return true
	}
	if a.Prefix.Equal(b.Prefix) {
		return true
	}
	if a.Match == ownership.MatchSubtree && a.Prefix.IsProperAncestorOf(b.Prefix) {
		return true
	}
	if b.Match == ownership.MatchSubtree && b.Prefix.IsProperAncestorOf(a.Prefix) {
		return true
	}
	return false
}

func statusPrefixesOverlap(a, b []ownership.Path) bool {
	for _, pa := range a {
		for _, pb := range b {
			if pa.Equal(pb) || pa.IsProperAncestorOf(pb) || pb.IsProperAncestorOf(pa) {
				return true
			}
		}
	}
	return false
}

// WorkloadControllerScope returns the canonical scope for the workload controller:
//   - Writes: work.nayutar/workload EntranceStatus (UpdateStatus/PatchStatus),
//     work.nayutar/unit EntranceSpec (Apply/ApplyExact across all 11 parent-owned rules:
//     spec/owner, spec/containers/**, spec/runtimeClass, spec/restart, spec/stopGraceMs,
//     spec/backoffBaseMs, spec/backoffMaxMs, spec/backoffResetMs, spec/devices/**,
//     spec/deviceTopology/**, spec/refs/**; Delete).
//   - Reads: work.nayutar/workload, work.nayutar/unit, plus intra-tenant Ref targets via RefProof.
//   - /sys/: none.
func WorkloadControllerScope(tenants ...string) ControllerScope {
	unitGK := GroupKind{Group: work.GroupWork, Kind: work.KindUnit}
	wlGK := GroupKind{Group: work.GroupWork, Kind: work.KindWorkload}
	return ControllerScope{
		Name:           "workload",
		Tenants:        slices.Clone(tenants),
		PrimaryKinds:   []GroupKind{wlGK, unitGK},
		RefSourceKinds: []GroupKind{wlGK},
		Writes: []WritePerm{
			{Group: work.GroupWork, Kind: work.KindWorkload, Entrance: EntranceStatus, Verb: VerbUpdateStatus},
			{Group: work.GroupWork, Kind: work.KindWorkload, Entrance: EntranceStatus, Verb: VerbPatchStatus},
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: EntranceSpec, Verb: VerbApply},
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: EntranceSpec, Verb: VerbApplyExact},
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: EntranceSpec, Verb: VerbDelete},
		},
		OwnershipScopes: map[GroupKind]ownership.Scope{
			unitGK: work.WorkloadUnitScope(),
		},
		Bindings: IntraTenantOnlyBindingChecker{},
	}
}

// UnitPlacementControllerScope returns the canonical scope for the unit-placement controller:
//   - Writes: work.nayutar/unit EntranceSpec (Apply/Prune/ApplyExact on spec/placement/**),
//     work.nayutar/unit EntranceStatus (PatchStatus on status/condition/Scheduled and status/condition/Evicted).
//   - Reads: work.nayutar/unit and read-only /sys/nodes/*, /sys/node-health/*.
func UnitPlacementControllerScope(tenants ...string) ControllerScope {
	unitGK := GroupKind{Group: work.GroupWork, Kind: work.KindUnit}
	return ControllerScope{
		Name:         "unit-placement",
		Tenants:      slices.Clone(tenants),
		ReadOnlySys:  []SysResource{SysNodes, SysNodeHealth},
		PrimaryKinds: []GroupKind{unitGK},
		Writes: []WritePerm{
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: EntranceSpec, Verb: VerbApply},
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: EntranceSpec, Verb: VerbPrune},
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: EntranceSpec, Verb: VerbApplyExact},
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: EntranceStatus, Verb: VerbPatchStatus},
		},
		OwnershipScopes: map[GroupKind]ownership.Scope{
			unitGK: work.PlacementUnitScope(),
		},
		StatusPrefixes: map[GroupKind][]ownership.Path{
			unitGK: {
				{"status", "condition", work.ConditionScheduled},
				{"status", "condition", work.ConditionEvicted},
			},
		},
		Bindings: IntraTenantOnlyBindingChecker{},
	}
}

// NodeUnitStatusScope returns the canonical scope for the node-agent status writer on nodeName:
//   - Writes: work.nayutar/unit EntranceStatus (PatchStatus only) restricted to the 7 node-owned
//     status prefixes (observedGeneration, phase, assignedNode, restartCount, lastExitCode,
//     containers, condition/Ready), disjoint from UnitPlacementControllerScope.
//   - Reads: work.nayutar/unit (get/list/watch).
//   - /sys/: none.
func NodeUnitStatusScope(nodeName string, tenants ...string) ControllerScope {
	unitGK := GroupKind{Group: work.GroupWork, Kind: work.KindUnit}
	return ControllerScope{
		Name:         "node:" + nodeName,
		Tenants:      slices.Clone(tenants),
		PrimaryKinds: []GroupKind{unitGK},
		Writes: []WritePerm{
			{Group: work.GroupWork, Kind: work.KindUnit, Entrance: EntranceStatus, Verb: VerbPatchStatus},
		},
		StatusPrefixes: map[GroupKind][]ownership.Path{
			unitGK: {
				{"status", "observedGeneration"},
				{"status", "phase"},
				{"status", "assignedNode"},
				{"status", "restartCount"},
				{"status", "lastExitCode"},
				{"status", "containers"},
				{"status", "condition", work.ConditionReady},
			},
		},
		Bindings: IntraTenantOnlyBindingChecker{},
	}
}
