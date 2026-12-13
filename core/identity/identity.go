// Package identity implements canonical SPIFFE ID parsing, formatting,
// Cedar principal and ownership ActorID mapping, and tenant checking.
package identity

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

const (
	Scheme                  = "spiffe"
	MaxIDLen                = 2048
	MaxActorIDLen           = MaxIDLen
	MaxTrustDomainLen       = 255
	MinUnitIDLen            = 26
	MaxGateIDLen            = 333
	MaxControllerIDLen      = 339
	MaxSchedulerIDLen       = 338
	MaxLiveIDLen            = 333
	MaxNodeIDLen            = 333
	MaxUserIDLen            = 523
	MaxUnitIDLen            = 594
	PrincipalTypeGate       = "Nayutar::Gate"
	PrincipalTypeController = "Nayutar::Controller"
	PrincipalTypeScheduler  = "Nayutar::Scheduler"
	PrincipalTypeLive       = "Nayutar::Live"
	PrincipalTypeNode       = "Nayutar::Node"
	PrincipalTypeUser       = "Nayutar::User"
	PrincipalTypeUnit       = "Nayutar::Unit"
	EntityTypeTenant        = "Nayutar::Tenant"
	ActorPrefixSPIFFE       = "spiffe://"
	ActorPrefixController   = "controller:"
	ActorPrefixNode         = "node:"
	ActorPrefixUser         = "user:"
	ActorPrefixSystem       = "system:"
	ActorPrefixExternal     = "ext:"
)

const (
	schemePrefix           = ActorPrefixSPIFFE
	nayutarNamespacePrefix = "Nayutar::"
	schedulerActorID       = ActorPrefixController + "unit-placement"
	anonymousActorID       = ActorPrefixSystem + "anonymous"
)

// IsReservedPrincipalType reports whether typ is in the Nayutar:: namespace
// and is not permitted as a principal type.
func IsReservedPrincipalType(typ string) bool {
	if !strings.HasPrefix(typ, nayutarNamespacePrefix) {
		return false
	}
	return typ != PrincipalTypeUnit && typ != PrincipalTypeUser
}

// IsReservedActorPrefix reports whether actor starts with one of the six reserved ActorID prefixes.
func IsReservedActorPrefix(actor string) bool {
	return strings.HasPrefix(actor, ActorPrefixSPIFFE) ||
		strings.HasPrefix(actor, ActorPrefixController) ||
		strings.HasPrefix(actor, ActorPrefixNode) ||
		strings.HasPrefix(actor, ActorPrefixUser) ||
		strings.HasPrefix(actor, ActorPrefixSystem) ||
		strings.HasPrefix(actor, ActorPrefixExternal)
}

var (
	ErrInvalidTrustDomain = errors.New("identity: invalid trust domain")
	ErrInvalidSyntax      = errors.New("identity: invalid SPIFFE ID syntax")
	ErrForeignTrustDomain = errors.New("identity: foreign trust domain")
	ErrUnknownKind        = errors.New("identity: unknown identity kind")
	ErrInvalidGate        = errors.New("identity: invalid gate")
	ErrInvalidController  = errors.New("identity: invalid controller")
	ErrInvalidScheduler   = errors.New("identity: invalid scheduler")
	ErrInvalidLive        = errors.New("identity: invalid live")
	ErrInvalidNode        = errors.New("identity: invalid node")
	ErrInvalidUser        = errors.New("identity: invalid user")
	ErrInvalidTenant      = errors.New("identity: invalid tenant")
	ErrInvalidUnit        = errors.New("identity: invalid unit")
	ErrInvalidPrincipal   = errors.New("identity: invalid principal")
	ErrTenantMismatch     = errors.New("identity: tenant mismatch")
	ErrNoActorID          = errors.New("identity: identity kind has no ownership actor ID")
	ErrActorMismatch      = errors.New("identity: actor ID does not match principal")
)

// TrustDomain is a validated canonical SPIFFE trust domain.
type TrustDomain struct {
	raw string
}

// ParseTrustDomain validates and constructs a canonical TrustDomain.
func ParseTrustDomain(raw string) (TrustDomain, error) {
	if err := validateTrustDomainRaw(raw); err != nil {
		return TrustDomain{}, err
	}
	return TrustDomain{raw: raw}, nil
}

// String returns the canonical trust domain string, or "" for the zero value.
func (td TrustDomain) String() string {
	return td.raw
}

// IsZero reports whether td is the unset zero value.
func (td TrustDomain) IsZero() bool {
	return td.raw == ""
}

// Kind identifies the namespace kind encoded in a SPIFFE ID path.
type Kind uint8

const (
	KindUnknown    Kind = 0
	KindUnit       Kind = 1
	KindGate       Kind = 2
	KindController Kind = 3
	KindScheduler  Kind = 4
	KindLive       Kind = 5
	KindNode       Kind = 6
	KindUser       Kind = 7
)

// String returns the canonical lowercase name of k.
func (k Kind) String() string {
	switch k {
	case KindUnit:
		return "unit"
	case KindGate:
		return "gate"
	case KindController:
		return "controller"
	case KindScheduler:
		return "scheduler"
	case KindLive:
		return "live"
	case KindNode:
		return "node"
	case KindUser:
		return "user"
	default:
		return "unknown"
	}
}

// Principal identifies an authorization principal by Cedar entity type and ID.
type Principal struct {
	Type string
	ID   string
}

// ID is a validated canonical SPIFFE identity.
type ID struct {
	td     TrustDomain
	kind   Kind
	tenant string
	unit   string
	name   string
}

func isReservedControllerName(name string) bool {
	return name == "unit-placement" || name == "live"
}

func isKnownPrincipalType(typ string) bool {
	switch typ {
	case PrincipalTypeGate,
		PrincipalTypeController,
		PrincipalTypeScheduler,
		PrincipalTypeLive,
		PrincipalTypeNode,
		PrincipalTypeUser,
		PrincipalTypeUnit:
		return true
	default:
		return false
	}
}

func newLabelID(td TrustDomain, kind Kind, name string, invalidErr error) (ID, error) {
	if err := validateTrustDomain(td); err != nil {
		return ID{}, err
	}
	if err := keyspace.ValidateTenant(name); err != nil {
		return ID{}, fmt.Errorf("%w: %v", invalidErr, err)
	}
	id := ID{
		td:   td,
		kind: kind,
		name: name,
	}
	if len(id.String()) > MaxIDLen {
		return ID{}, fmt.Errorf("%w: length %d exceeds %d", ErrInvalidSyntax, len(id.String()), MaxIDLen)
	}
	return id, nil
}

// NewGate constructs a canonical gate SPIFFE ID after validating all parts.
func NewGate(td TrustDomain, instance string) (ID, error) {
	return newLabelID(td, KindGate, instance, ErrInvalidGate)
}

// NewController constructs a canonical controller SPIFFE ID after validating all parts.
func NewController(td TrustDomain, name string) (ID, error) {
	if err := validateTrustDomain(td); err != nil {
		return ID{}, err
	}
	if err := keyspace.ValidateTenant(name); err != nil {
		return ID{}, fmt.Errorf("%w: %v", ErrInvalidController, err)
	}
	if isReservedControllerName(name) {
		return ID{}, fmt.Errorf("%w: reserved controller name %q", ErrInvalidController, name)
	}
	id := ID{
		td:   td,
		kind: KindController,
		name: name,
	}
	if len(id.String()) > MaxIDLen {
		return ID{}, fmt.Errorf("%w: length %d exceeds %d", ErrInvalidSyntax, len(id.String()), MaxIDLen)
	}
	return id, nil
}

// NewScheduler constructs a canonical scheduler SPIFFE ID after validating all parts.
func NewScheduler(td TrustDomain, name string) (ID, error) {
	return newLabelID(td, KindScheduler, name, ErrInvalidScheduler)
}

// NewLive constructs a canonical live SPIFFE ID after validating all parts.
func NewLive(td TrustDomain, instance string) (ID, error) {
	return newLabelID(td, KindLive, instance, ErrInvalidLive)
}

// NewNode constructs a canonical node SPIFFE ID after validating all parts.
func NewNode(td TrustDomain, node string) (ID, error) {
	return newLabelID(td, KindNode, node, ErrInvalidNode)
}

// NewUser constructs a canonical user SPIFFE ID after validating all parts.
func NewUser(td TrustDomain, user string) (ID, error) {
	if err := validateTrustDomain(td); err != nil {
		return ID{}, err
	}
	if err := keyspace.ValidateName(user); err != nil {
		return ID{}, fmt.Errorf("%w: %v", ErrInvalidUser, err)
	}
	id := ID{
		td:   td,
		kind: KindUser,
		name: user,
	}
	if len(id.String()) > MaxIDLen {
		return ID{}, fmt.Errorf("%w: length %d exceeds %d", ErrInvalidSyntax, len(id.String()), MaxIDLen)
	}
	return id, nil
}

// NewUnit constructs a canonical unit SPIFFE ID after validating all parts.
func NewUnit(td TrustDomain, tenant, unit string) (ID, error) {
	if err := validateTrustDomain(td); err != nil {
		return ID{}, err
	}
	if err := keyspace.ValidateTenant(tenant); err != nil {
		return ID{}, fmt.Errorf("%w: %v", ErrInvalidTenant, err)
	}
	if err := keyspace.ValidateName(unit); err != nil {
		return ID{}, fmt.Errorf("%w: %v", ErrInvalidUnit, err)
	}
	id := ID{
		td:     td,
		kind:   KindUnit,
		tenant: tenant,
		unit:   unit,
	}
	if len(id.String()) > MaxIDLen {
		return ID{}, fmt.Errorf("%w: length %d exceeds %d", ErrInvalidSyntax, len(id.String()), MaxIDLen)
	}
	return id, nil
}

// Parse validates raw as a strict canonical SPIFFE ID under expectedTD.
func Parse(raw string, expectedTD TrustDomain) (ID, error) {
	if err := validateTrustDomain(expectedTD); err != nil {
		return ID{}, err
	}
	if len(raw) > MaxIDLen {
		return ID{}, fmt.Errorf("%w: length %d exceeds %d", ErrInvalidSyntax, len(raw), MaxIDLen)
	}
	if !strings.HasPrefix(raw, schemePrefix) {
		return ID{}, fmt.Errorf("%w: missing lowercase %q scheme", ErrInvalidSyntax, schemePrefix)
	}
	rest := raw[len(schemePrefix):]
	slash := strings.IndexByte(rest, '/')
	var tdStr, pathStr string
	if slash < 0 {
		tdStr = rest
	} else {
		tdStr = rest[:slash]
		pathStr = rest[slash:]
	}
	if len(tdStr) < 1 || len(tdStr) > MaxTrustDomainLen {
		return ID{}, fmt.Errorf("%w: trust domain length %d must be 1..%d", ErrInvalidSyntax, len(tdStr), MaxTrustDomainLen)
	}
	for i := range len(tdStr) {
		if !isTrustDomainByte(tdStr[i]) {
			return ID{}, fmt.Errorf("%w: invalid trust domain byte 0x%02x at index %d", ErrInvalidSyntax, tdStr[i], i)
		}
	}
	var segments []string
	if pathStr != "" {
		if pathStr[len(pathStr)-1] == '/' {
			return ID{}, fmt.Errorf("%w: trailing slash in path", ErrInvalidSyntax)
		}
		segments = strings.Split(pathStr[1:], "/")
		for _, seg := range segments {
			if seg == "" {
				return ID{}, fmt.Errorf("%w: empty path segment", ErrInvalidSyntax)
			}
			if seg == "." || seg == ".." {
				return ID{}, fmt.Errorf("%w: relative path segment %q", ErrInvalidSyntax, seg)
			}
			for i := range len(seg) {
				if !isPathSegmentByte(seg[i]) {
					return ID{}, fmt.Errorf("%w: invalid path byte 0x%02x", ErrInvalidSyntax, seg[i])
				}
			}
		}
	}
	if tdStr != expectedTD.raw {
		return ID{}, fmt.Errorf("%w: trust domain %q does not match expected %q", ErrForeignTrustDomain, tdStr, expectedTD.raw)
	}
	switch len(segments) {
	case 2:
		switch segments[0] {
		case "gate":
			if err := keyspace.ValidateTenant(segments[1]); err != nil {
				return ID{}, fmt.Errorf("%w: %v", ErrInvalidGate, err)
			}
			return ID{td: expectedTD, kind: KindGate, name: segments[1]}, nil
		case "controller":
			if err := keyspace.ValidateTenant(segments[1]); err != nil {
				return ID{}, fmt.Errorf("%w: %v", ErrInvalidController, err)
			}
			if isReservedControllerName(segments[1]) {
				return ID{}, fmt.Errorf("%w: reserved controller name %q", ErrInvalidController, segments[1])
			}
			return ID{td: expectedTD, kind: KindController, name: segments[1]}, nil
		case "scheduler":
			if err := keyspace.ValidateTenant(segments[1]); err != nil {
				return ID{}, fmt.Errorf("%w: %v", ErrInvalidScheduler, err)
			}
			return ID{td: expectedTD, kind: KindScheduler, name: segments[1]}, nil
		case "live":
			if err := keyspace.ValidateTenant(segments[1]); err != nil {
				return ID{}, fmt.Errorf("%w: %v", ErrInvalidLive, err)
			}
			return ID{td: expectedTD, kind: KindLive, name: segments[1]}, nil
		case "node":
			if err := keyspace.ValidateTenant(segments[1]); err != nil {
				return ID{}, fmt.Errorf("%w: %v", ErrInvalidNode, err)
			}
			return ID{td: expectedTD, kind: KindNode, name: segments[1]}, nil
		case "user":
			if err := keyspace.ValidateName(segments[1]); err != nil {
				return ID{}, fmt.Errorf("%w: %v", ErrInvalidUser, err)
			}
			return ID{td: expectedTD, kind: KindUser, name: segments[1]}, nil
		default:
			return ID{}, fmt.Errorf("%w: unsupported path shape", ErrUnknownKind)
		}
	case 4:
		if segments[0] != "tenant" || segments[2] != "unit" {
			return ID{}, fmt.Errorf("%w: unsupported path shape", ErrUnknownKind)
		}
		if err := keyspace.ValidateTenant(segments[1]); err != nil {
			return ID{}, fmt.Errorf("%w: %v", ErrInvalidTenant, err)
		}
		if err := keyspace.ValidateName(segments[3]); err != nil {
			return ID{}, fmt.Errorf("%w: %v", ErrInvalidUnit, err)
		}
		return ID{
			td:     expectedTD,
			kind:   KindUnit,
			tenant: segments[1],
			unit:   segments[3],
		}, nil
	default:
		return ID{}, fmt.Errorf("%w: unsupported path shape", ErrUnknownKind)
	}
}

// FromPrincipal maps a Cedar Principal back to its canonical ID under expectedTD.
func FromPrincipal(p Principal, expectedTD TrustDomain) (ID, error) {
	if err := validateTrustDomain(expectedTD); err != nil {
		return ID{}, err
	}
	if p.Type == "" || p.ID == "" {
		return ID{}, fmt.Errorf("%w: principal type and ID must be non-empty", ErrInvalidPrincipal)
	}
	if !isKnownPrincipalType(p.Type) {
		return ID{}, fmt.Errorf("%w: unsupported principal type %q", ErrUnknownKind, p.Type)
	}
	id, err := Parse(p.ID, expectedTD)
	if err != nil {
		return ID{}, err
	}
	if id.Principal() != p {
		return ID{}, fmt.Errorf("%w: principal type %q does not match SPIFFE ID kind %q", ErrInvalidPrincipal, p.Type, id.kind)
	}
	return id, nil
}

// IsZero reports whether id is the unset zero value.
func (id ID) IsZero() bool {
	return id.kind == KindUnknown || id.td.IsZero()
}

// TrustDomain returns the identity's trust domain.
func (id ID) TrustDomain() TrustDomain {
	return id.td
}

// Kind returns the identity's kind.
func (id ID) Kind() Kind {
	return id.kind
}

// Tenant returns the identity's tenant name, or "" for non-unit identities.
func (id ID) Tenant() string {
	return id.tenant
}

// Unit returns the identity's unit name, or "" for non-unit identities.
func (id ID) Unit() string {
	return id.unit
}

// Instance returns the instance label for KindGate and KindLive, or "" otherwise.
func (id ID) Instance() string {
	if id.kind == KindGate || id.kind == KindLive {
		return id.name
	}
	return ""
}

// Controller returns the controller name for KindController, or "" otherwise.
func (id ID) Controller() string {
	if id.kind == KindController {
		return id.name
	}
	return ""
}

// Scheduler returns the scheduler name for KindScheduler, or "" otherwise.
func (id ID) Scheduler() string {
	if id.kind == KindScheduler {
		return id.name
	}
	return ""
}

// Node returns the node name for KindNode, or "" otherwise.
func (id ID) Node() string {
	if id.kind == KindNode {
		return id.name
	}
	return ""
}

// User returns the user name for KindUser, or "" otherwise.
func (id ID) User() string {
	if id.kind == KindUser {
		return id.name
	}
	return ""
}

// Path returns the canonical SPIFFE path, or "" for the zero value.
func (id ID) Path() string {
	if id.IsZero() {
		return ""
	}
	switch id.kind {
	case KindUnit:
		return "/tenant/" + id.tenant + "/unit/" + id.unit
	case KindGate:
		return "/gate/" + id.name
	case KindController:
		return "/controller/" + id.name
	case KindScheduler:
		return "/scheduler/" + id.name
	case KindLive:
		return "/live/" + id.name
	case KindNode:
		return "/node/" + id.name
	case KindUser:
		return "/user/" + id.name
	default:
		return ""
	}
}

// String returns the canonical SPIFFE URI, or "" for the zero value.
func (id ID) String() string {
	p := id.Path()
	if p == "" {
		return ""
	}
	return schemePrefix + id.td.raw + p
}

// ActorID returns the ownership ActorID mapped from id, or "" for KindGate, KindLive, and zero values.
func (id ID) ActorID() string {
	if id.IsZero() {
		return ""
	}
	switch id.kind {
	case KindUnit:
		return id.String()
	case KindGate, KindLive:
		return ""
	case KindController:
		return ActorPrefixController + id.name
	case KindScheduler:
		return schedulerActorID
	case KindNode:
		return ActorPrefixNode + id.name
	case KindUser:
		return ActorPrefixUser + id.name
	default:
		return ""
	}
}

// ValidateUserFieldManager validates a user fieldManager suffix as an RFC 1123 label (1-63 bytes).
func ValidateUserFieldManager(fm string) error {
	if err := keyspace.ValidateTenant(fm); err != nil {
		return fmt.Errorf("%w: invalid field manager: %v", ErrInvalidUser, err)
	}
	return nil
}

// UserActorID returns the ownership ActorID for a KindUser identity with an optional fieldManager suffix.
func (id ID) UserActorID(fieldManager string) (string, error) {
	if id.IsZero() || id.kind != KindUser {
		return "", fmt.Errorf("%w: user actor ID requires KindUser", ErrInvalidPrincipal)
	}
	if fieldManager == "" {
		return ActorPrefixUser + id.name, nil
	}
	if err := ValidateUserFieldManager(fieldManager); err != nil {
		return "", err
	}
	return ActorPrefixUser + id.name + "/" + fieldManager, nil
}

func validatePrincipalPart(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	allSpace := true
	for i := range len(s) {
		b := s[i]
		if b <= 0x1F || b == 0x7F || b == '#' {
			return false
		}
		if b != ' ' {
			allSpace = false
		}
	}
	return !allSpace
}

func isSPIFFEPrincipalPath(p Principal) bool {
	return isKnownPrincipalType(p.Type) && (p.Type != PrincipalTypeUser || strings.HasPrefix(p.ID, ActorPrefixSPIFFE))
}

func externalActorID(p Principal) (string, error) {
	actor := fmt.Sprintf("%s%d:%s:%s", ActorPrefixExternal, len(p.Type), p.Type, p.ID)
	if len(actor) > MaxActorIDLen {
		return "", fmt.Errorf("%w: actor ID length %d exceeds %d", ErrInvalidPrincipal, len(actor), MaxActorIDLen)
	}
	return actor, nil
}

// DefaultActorID maps a Principal to its unique, prefix-partitioned default ownership ActorID.
func DefaultActorID(p Principal, expectedTD TrustDomain) (string, error) {
	if strings.HasPrefix(p.Type, nayutarNamespacePrefix) && !isKnownPrincipalType(p.Type) {
		return "", fmt.Errorf("%w: unsupported principal type %q", ErrUnknownKind, p.Type)
	}
	if p.Type == "" && p.ID == "" {
		return anonymousActorID, nil
	}
	if p.Type == "" || p.ID == "" {
		return "", fmt.Errorf("%w: principal type and ID must both be empty or non-empty", ErrInvalidPrincipal)
	}
	if !validatePrincipalPart(p.Type) || !validatePrincipalPart(p.ID) {
		return "", fmt.Errorf("%w: invalid principal characters", ErrInvalidPrincipal)
	}
	if p.Type != PrincipalTypeUnit && strings.HasPrefix(p.Type+":"+p.ID, ActorPrefixSPIFFE) {
		return "", fmt.Errorf("%w: spiffe prefix reserved for unit principal", ErrInvalidPrincipal)
	}
	if isSPIFFEPrincipalPath(p) {
		id, err := FromPrincipal(p, expectedTD)
		if err != nil {
			return "", err
		}
		actor := id.ActorID()
		if actor == "" {
			return "", fmt.Errorf("%w: %s", ErrNoActorID, id.kind)
		}
		return actor, nil
	}
	return externalActorID(p)
}

// ValidateActorBinding verifies that actor is a permitted ownership ActorID bound to p under expectedTD.
func ValidateActorBinding(p Principal, expectedTD TrustDomain, actor string) error {
	if strings.HasPrefix(p.Type, nayutarNamespacePrefix) && !isKnownPrincipalType(p.Type) {
		return fmt.Errorf("%w: unsupported principal type %q", ErrUnknownKind, p.Type)
	}
	if p.Type == "" && p.ID == "" {
		if actor != anonymousActorID {
			return fmt.Errorf("%w: empty principal must bind to %q", ErrActorMismatch, anonymousActorID)
		}
		return nil
	}
	if p.Type == "" || p.ID == "" {
		return fmt.Errorf("%w: principal type and ID must both be empty or non-empty", ErrInvalidPrincipal)
	}
	if !validatePrincipalPart(p.Type) || !validatePrincipalPart(p.ID) {
		return fmt.Errorf("%w: invalid principal characters", ErrInvalidPrincipal)
	}
	if p.Type != PrincipalTypeUnit && strings.HasPrefix(p.Type+":"+p.ID, ActorPrefixSPIFFE) {
		return fmt.Errorf("%w: spiffe prefix reserved for unit principal", ErrInvalidPrincipal)
	}
	if isSPIFFEPrincipalPath(p) {
		id, err := FromPrincipal(p, expectedTD)
		if err != nil {
			return err
		}
		base := id.ActorID()
		if base == "" {
			return fmt.Errorf("%w: %s", ErrNoActorID, id.kind)
		}
		if len(actor) > MaxActorIDLen || strings.IndexByte(actor, '#') >= 0 {
			return fmt.Errorf("%w: invalid actor ID format", ErrActorMismatch)
		}
		if id.kind == KindUser {
			if actor == base {
				return nil
			}
			if fm, ok := strings.CutPrefix(actor, base+"/"); ok && ValidateUserFieldManager(fm) == nil {
				return nil
			}
			return fmt.Errorf("%w: actor ID %q does not match user %q", ErrActorMismatch, actor, id.name)
		}
		if actor != base {
			return fmt.Errorf("%w: actor ID %q does not match %q", ErrActorMismatch, actor, base)
		}
		return nil
	}
	want, err := externalActorID(p)
	if err != nil {
		return err
	}
	if len(actor) > MaxActorIDLen || strings.IndexByte(actor, '#') >= 0 || actor != want {
		return fmt.Errorf("%w: actor ID %q does not match %q", ErrActorMismatch, actor, want)
	}
	return nil
}

// Principal returns the one-to-one Cedar Principal for id, or the zero Principal if id is zero.
func (id ID) Principal() Principal {
	if id.IsZero() {
		return Principal{}
	}
	var typ string
	switch id.kind {
	case KindUnit:
		typ = PrincipalTypeUnit
	case KindGate:
		typ = PrincipalTypeGate
	case KindController:
		typ = PrincipalTypeController
	case KindScheduler:
		typ = PrincipalTypeScheduler
	case KindLive:
		typ = PrincipalTypeLive
	case KindNode:
		typ = PrincipalTypeNode
	case KindUser:
		typ = PrincipalTypeUser
	default:
		return Principal{}
	}
	return Principal{
		Type: typ,
		ID:   id.String(),
	}
}

// IsTenantScoped reports whether id belongs to a single tenant.
func (id ID) IsTenantScoped() bool {
	return !id.IsZero() && id.kind == KindUnit
}

// CheckTenant verifies that id is valid and permitted to act within targetTenant.
func (id ID) CheckTenant(targetTenant string) error {
	if id.IsZero() {
		return fmt.Errorf("%w: zero identity", ErrInvalidPrincipal)
	}
	if err := keyspace.ValidateTenant(targetTenant); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidTenant, err)
	}
	if id.IsTenantScoped() && id.tenant != targetTenant {
		return fmt.Errorf("%w: identity tenant %q does not match target %q", ErrTenantMismatch, id.tenant, targetTenant)
	}
	return nil
}

func validateTrustDomain(td TrustDomain) error {
	if td.IsZero() {
		return fmt.Errorf("%w: trust domain must not be empty", ErrInvalidTrustDomain)
	}
	return validateTrustDomainRaw(td.raw)
}

func validateTrustDomainRaw(raw string) error {
	if len(raw) < 1 || len(raw) > MaxTrustDomainLen {
		return fmt.Errorf("%w: length %d must be 1..%d", ErrInvalidTrustDomain, len(raw), MaxTrustDomainLen)
	}
	for i := range len(raw) {
		if !isTrustDomainByte(raw[i]) {
			return fmt.Errorf("%w: invalid byte 0x%02x at index %d", ErrInvalidTrustDomain, raw[i], i)
		}
	}
	return nil
}

func isTrustDomainByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '.' || b == '_' || b == '-'
}

func isPathSegmentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '.' || b == '_' || b == '-'
}
