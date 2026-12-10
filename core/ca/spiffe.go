package ca

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

const (
	spiffeSchemePrefix = identity.Scheme + "://"

	MinLeafTTL      = 60 * time.Second
	MaxLeafTTL      = 24 * time.Hour
	ClockSkewGrace  = 30 * time.Second
	RootCATTL       = 10 * 365 * 24 * time.Hour
	IntermediateTTL = 90 * 24 * time.Hour
)

// SVIDKind identifies one of the seven disjoint cluster SPIFFE ID namespaces.
type SVIDKind uint8

const (
	KindUnknown SVIDKind = iota
	KindGate
	KindController
	KindScheduler
	KindLive
	KindNode
	KindUser
	KindUnit
)

// String returns the canonical lowercase name of k.
func (k SVIDKind) String() string {
	switch k {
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
	case KindUnit:
		return "unit"
	default:
		return "unknown"
	}
}

// AllowsServerSANs reports whether k may carry CA-allowlisted DNS or IP SANs.
func (k SVIDKind) AllowsServerSANs() bool {
	return k == KindGate || k == KindLive || k == KindNode
}

// TTLPolicy returns the default and maximum leaf SVID TTL for k.
func TTLPolicy(kind SVIDKind) (defaultTTL, maxTTL time.Duration) {
	switch kind {
	case KindGate, KindController, KindScheduler, KindLive:
		return 4 * time.Hour, 12 * time.Hour
	case KindNode:
		return 12 * time.Hour, 24 * time.Hour
	case KindUser:
		return 8 * time.Hour, 24 * time.Hour
	case KindUnit:
		return 1 * time.Hour, 4 * time.Hour
	default:
		return 0, 0
	}
}

// ParsedSVID holds a validated canonical SPIFFE ID in one of the seven kinds.
type ParsedSVID struct {
	TrustDomain identity.TrustDomain
	Kind        SVIDKind
	Name        string
	Tenant      string
	Raw         string
}

// IsZero reports whether p is the unset zero value.
func (p ParsedSVID) IsZero() bool {
	return p.Kind == KindUnknown || p.TrustDomain.IsZero()
}

// IsTenantScoped reports whether p belongs to a single tenant.
func (p ParsedSVID) IsTenantScoped() bool {
	return !p.IsZero() && p.Kind == KindUnit
}

// AllowsServerSANs reports whether p's kind may carry DNS or IP SANs.
func (p ParsedSVID) AllowsServerSANs() bool {
	return !p.IsZero() && p.Kind.AllowsServerSANs()
}

// Path returns the canonical SPIFFE path component, or "" if p is zero.
func (p ParsedSVID) Path() string {
	if p.IsZero() {
		return ""
	}
	switch p.Kind {
	case KindGate:
		return "/gate/" + p.Name
	case KindController:
		return "/controller/" + p.Name
	case KindScheduler:
		return "/scheduler/" + p.Name
	case KindLive:
		return "/live/" + p.Name
	case KindNode:
		return "/node/" + p.Name
	case KindUser:
		return "/user/" + p.Name
	case KindUnit:
		return "/tenant/" + p.Tenant + "/unit/" + p.Name
	default:
		return ""
	}
}

// String returns the canonical SPIFFE URI, or "" if p is zero.
func (p ParsedSVID) String() string {
	if p.IsZero() {
		return ""
	}
	return spiffeSchemePrefix + p.TrustDomain.String() + p.Path()
}

// PrincipalType returns the Cedar principal entity type for p.
func (p ParsedSVID) PrincipalType() string {
	switch p.Kind {
	case KindGate:
		return identity.PrincipalTypeGate
	case KindController:
		return identity.PrincipalTypeController
	case KindScheduler:
		return identity.PrincipalTypeScheduler
	case KindLive:
		return identity.PrincipalTypeLive
	case KindNode:
		return identity.PrincipalTypeNode
	case KindUser:
		return identity.PrincipalTypeUser
	case KindUnit:
		return identity.PrincipalTypeUnit
	default:
		return ""
	}
}

// ActorID returns the ownership ActorID mapped from p, or "" for KindGate, KindLive, and zero values.
func (p ParsedSVID) ActorID() string {
	if p.IsZero() {
		return ""
	}
	switch p.Kind {
	case KindGate, KindLive:
		return ""
	case KindController:
		return "controller:" + p.Name
	case KindScheduler:
		return "controller:unit-placement"
	case KindNode:
		return "node:" + p.Name
	case KindUser:
		return "user:" + p.Name
	case KindUnit:
		return p.String()
	default:
		return ""
	}
}

// ValidateLabel validates a 1..63-byte lowercase RFC 1123 label.
func ValidateLabel(s string) error {
	if err := keyspace.ValidateTenant(s); err != nil {
		return fmt.Errorf("%w: must be a 1..63-byte lowercase RFC 1123 label", ErrInvalidInput)
	}
	return nil
}

func validateExpectedTD(td identity.TrustDomain) error {
	if td.IsZero() {
		return fmt.Errorf("%w: trust domain must not be empty", ErrInvalidTrustDomain)
	}
	if _, err := identity.ParseTrustDomain(td.String()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidTrustDomain, err)
	}
	return nil
}

// TrustDomainURI returns the canonical trust-domain-only SPIFFE URI.
func TrustDomainURI(td identity.TrustDomain) (string, error) {
	if err := validateExpectedTD(td); err != nil {
		return "", err
	}
	return spiffeSchemePrefix + td.String(), nil
}

// ParseTrustDomainURI verifies raw is the exact pathless URI spiffe://<expectedTD>.
func ParseTrustDomainURI(raw string, expectedTD identity.TrustDomain) error {
	if err := validateExpectedTD(expectedTD); err != nil {
		return err
	}
	if len(raw) > identity.MaxIDLen || !strings.HasPrefix(raw, spiffeSchemePrefix) {
		return fmt.Errorf("%w: expected spiffe://<trust-domain>", ErrInvalidSPIFFEID)
	}
	rest := raw[len(spiffeSchemePrefix):]
	if strings.IndexByte(rest, '/') >= 0 {
		return fmt.Errorf("%w: CA URI SAN must not contain a path", ErrInvalidSPIFFEID)
	}
	td, err := identity.ParseTrustDomain(rest)
	if err != nil {
		return fmt.Errorf("%w: invalid trust domain in URI", ErrInvalidSPIFFEID)
	}
	if td.String() != expectedTD.String() {
		return fmt.Errorf("%w: got %q, want %q", ErrForeignTrustDomain, td.String(), expectedTD.String())
	}
	return nil
}

func mapIdentityError(err error) error {
	switch {
	case errors.Is(err, identity.ErrInvalidTrustDomain):
		return fmt.Errorf("%w: %w", ErrInvalidTrustDomain, err)
	case errors.Is(err, identity.ErrForeignTrustDomain):
		return fmt.Errorf("%w: %w", ErrForeignTrustDomain, err)
	case errors.Is(err, identity.ErrUnknownKind):
		return fmt.Errorf("%w: %w", ErrUnknownSVIDKind, err)
	default:
		return fmt.Errorf("%w: %w", ErrInvalidSPIFFEID, err)
	}
}

func svidFromIdentity(id identity.ID) ParsedSVID {
	p := ParsedSVID{
		TrustDomain: id.TrustDomain(),
		Raw:         id.String(),
	}
	switch id.Kind() {
	case identity.KindGate:
		p.Kind = KindGate
		p.Name = id.Instance()
	case identity.KindController:
		p.Kind = KindController
		p.Name = id.Controller()
	case identity.KindScheduler:
		p.Kind = KindScheduler
		p.Name = id.Scheduler()
	case identity.KindLive:
		p.Kind = KindLive
		p.Name = id.Instance()
	case identity.KindNode:
		p.Kind = KindNode
		p.Name = id.Node()
	case identity.KindUser:
		p.Kind = KindUser
		p.Name = id.User()
	case identity.KindUnit:
		p.Kind = KindUnit
		p.Tenant = id.Tenant()
		p.Name = id.Unit()
	}
	return p
}

// ParseSVID strictly validates raw as one of the seven canonical SPIFFE ID shapes under expectedTD.
func ParseSVID(raw string, expectedTD identity.TrustDomain) (ParsedSVID, error) {
	id, err := identity.Parse(raw, expectedTD)
	if err != nil {
		return ParsedSVID{}, mapIdentityError(err)
	}
	return svidFromIdentity(id), nil
}

func parseAnySVID(raw string) (ParsedSVID, error) {
	if len(raw) > identity.MaxIDLen || !strings.HasPrefix(raw, spiffeSchemePrefix) {
		return ParsedSVID{}, fmt.Errorf("%w: expected canonical spiffe:// URI", ErrInvalidSPIFFEID)
	}
	rest := raw[len(spiffeSchemePrefix):]
	tdStr, _, _ := strings.Cut(rest, "/")
	td, err := identity.ParseTrustDomain(tdStr)
	if err != nil {
		return ParsedSVID{}, fmt.Errorf("%w: invalid trust domain component", ErrInvalidSPIFFEID)
	}
	return ParseSVID(raw, td)
}

// NewSVID constructs and validates a canonical ParsedSVID.
// For non-unit kinds tenant must be empty; for KindUnit tenant must be a valid tenant label.
func NewSVID(td identity.TrustDomain, kind SVIDKind, tenant, name string) (ParsedSVID, error) {
	if err := validateExpectedTD(td); err != nil {
		return ParsedSVID{}, err
	}
	if kind != KindUnit && kind != KindUnknown && tenant != "" {
		return ParsedSVID{}, fmt.Errorf("%w: %s is not tenant-scoped", ErrInvalidSPIFFEID, kind)
	}
	var (
		id  identity.ID
		err error
	)
	switch kind {
	case KindGate:
		id, err = identity.NewGate(td, name)
	case KindController:
		id, err = identity.NewController(td, name)
	case KindScheduler:
		id, err = identity.NewScheduler(td, name)
	case KindLive:
		id, err = identity.NewLive(td, name)
	case KindNode:
		id, err = identity.NewNode(td, name)
	case KindUser:
		id, err = identity.NewUser(td, name)
	case KindUnit:
		id, err = identity.NewUnit(td, tenant, name)
	default:
		return ParsedSVID{}, fmt.Errorf("%w: unknown kind %d", ErrUnknownSVIDKind, kind)
	}
	if err != nil {
		return ParsedSVID{}, mapIdentityError(err)
	}
	return svidFromIdentity(id), nil
}
