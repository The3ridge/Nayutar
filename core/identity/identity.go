// Package identity implements canonical SPIFFE ID parsing, formatting,
// Cedar principal and ownership ActorID mapping, and tenant checking.
package identity

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

const (
	Scheme            = "spiffe"
	MaxIDLen          = 2048
	MaxTrustDomainLen = 255
	MinUnitIDLen      = 26
	MaxUnitIDLen      = 594
	PrincipalTypeUnit = "Nayutar::Unit"
	EntityTypeTenant  = "Nayutar::Tenant"
)

const (
	schemePrefix           = Scheme + "://"
	nayutarNamespacePrefix = "Nayutar::"
	provisionalUserType    = "Nayutar::User"
)

// IsReservedPrincipalType reports whether typ is in the Nayutar:: namespace
// and is not permitted as a principal type.
func IsReservedPrincipalType(typ string) bool {
	if !strings.HasPrefix(typ, nayutarNamespacePrefix) {
		return false
	}
	return typ != PrincipalTypeUnit && typ != provisionalUserType
}

var (
	ErrInvalidTrustDomain = errors.New("identity: invalid trust domain")
	ErrInvalidSyntax      = errors.New("identity: invalid SPIFFE ID syntax")
	ErrForeignTrustDomain = errors.New("identity: foreign trust domain")
	ErrUnknownKind        = errors.New("identity: unknown identity kind")
	ErrInvalidTenant      = errors.New("identity: invalid tenant")
	ErrInvalidUnit        = errors.New("identity: invalid unit")
	ErrInvalidPrincipal   = errors.New("identity: invalid principal")
	ErrTenantMismatch     = errors.New("identity: tenant mismatch")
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
	KindUnknown Kind = 0
	KindUnit    Kind = 1
)

// String returns the canonical lowercase name of k.
func (k Kind) String() string {
	switch k {
	case KindUnit:
		return "unit"
	default:
		return "unknown"
	}
}

// Principal identifies an authorization principal by Cedar entity type and ID.
type Principal struct {
	Type string
	ID   string
}

// ID is a validated canonical workload SPIFFE identity.
type ID struct {
	td     TrustDomain
	kind   Kind
	tenant string
	unit   string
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
	if len(segments) != 4 || segments[0] != "tenant" || segments[2] != "unit" {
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
}

// FromPrincipal maps a Cedar Principal back to its canonical ID under expectedTD.
func FromPrincipal(p Principal, expectedTD TrustDomain) (ID, error) {
	if err := validateTrustDomain(expectedTD); err != nil {
		return ID{}, err
	}
	if p.Type == "" || p.ID == "" {
		return ID{}, fmt.Errorf("%w: principal type and ID must be non-empty", ErrInvalidPrincipal)
	}
	if p.Type != PrincipalTypeUnit {
		return ID{}, fmt.Errorf("%w: unsupported principal type %q", ErrUnknownKind, p.Type)
	}
	return Parse(p.ID, expectedTD)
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

// Tenant returns the identity's tenant name.
func (id ID) Tenant() string {
	return id.tenant
}

// Unit returns the identity's unit name.
func (id ID) Unit() string {
	return id.unit
}

// Path returns the canonical SPIFFE path, or "" for the zero value.
func (id ID) Path() string {
	if id.IsZero() || id.kind != KindUnit {
		return ""
	}
	return "/tenant/" + id.tenant + "/unit/" + id.unit
}

// String returns the canonical SPIFFE URI, or "" for the zero value.
func (id ID) String() string {
	if id.IsZero() || id.kind != KindUnit {
		return ""
	}
	return schemePrefix + id.td.raw + id.Path()
}

// ActorID returns the ownership ActorID string, equal to the canonical SPIFFE URI.
func (id ID) ActorID() string {
	return id.String()
}

// Principal returns the one-to-one Cedar Principal for id, or the zero Principal if id is zero.
func (id ID) Principal() Principal {
	if id.IsZero() || id.kind != KindUnit {
		return Principal{}
	}
	return Principal{
		Type: PrincipalTypeUnit,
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
