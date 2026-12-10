package ca

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/json/jsontext"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/LKAL/schema"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/store"
)

//go:embed bundle.schema.lkal
var bundleSchemaBytes []byte

//go:embed signer.schema.lkal
var signerSchemaBytes []byte

//go:embed csr.schema.lkal
var csrSchemaBytes []byte

//go:embed jointoken.schema.lkal
var joinTokenSchemaBytes []byte

var (
	bundleSchema    *schema.Schema
	signerSchema    *schema.Schema
	csrSchema       *schema.Schema
	joinTokenSchema *schema.Schema
)

func init() {
	mustCompile := func(name string, raw []byte) *schema.Schema {
		s, err := schema.Compile(name, raw)
		if err != nil {
			panic("ca: embedded " + name + " failed to compile: " + err.Error())
		}
		return s
	}
	bundleSchema = mustCompile("bundle.schema.lkal", bundleSchemaBytes)
	signerSchema = mustCompile("signer.schema.lkal", signerSchemaBytes)
	csrSchema = mustCompile("csr.schema.lkal", csrSchemaBytes)
	joinTokenSchema = mustCompile("jointoken.schema.lkal", joinTokenSchemaBytes)
}

const (
	BundleKey          = "/sys/ca/bundle"
	SignerKeyPrefix    = "/sys/ca/signers/"
	CSRKeyPrefix       = "/sys/csr/"
	JoinTokenKeyPrefix = "/sys/join-tokens/"

	MaxBundleRoots         = 4
	MaxBundleIntermediates = 4
	MaxRecordBytes         = 65536
	RootOrderStep          = 10
	emptyLKALJSON          = `{"$lkal":"0.1"}`
	maxSafeInt             = int64(1) << 53
	bootstrapPrefix        = "bootstrap:"
)

// SignerKey returns /sys/ca/signers/<id> after validating id as an RFC 1123 label.
func SignerKey(id string) (string, error) {
	if err := ValidateLabel(id); err != nil {
		return "", err
	}
	return SignerKeyPrefix + id, nil
}

// CSRKey returns /sys/csr/<id> after validating id as an RFC 1123 label.
func CSRKey(id string) (string, error) {
	if err := ValidateLabel(id); err != nil {
		return "", err
	}
	return CSRKeyPrefix + id, nil
}

// JoinTokenKey returns /sys/join-tokens/<tokenID> after validating tokenID.
func JoinTokenKey(tokenID string) (string, error) {
	if err := ValidateJoinTokenID(tokenID); err != nil {
		return "", err
	}
	return JoinTokenKeyPrefix + tokenID, nil
}

type CAState string

const (
	StateVerifying CAState = "verifying"
	StateActive    CAState = "active"
	StateRetiring  CAState = "retiring"
)

type SignerRole string

const (
	RoleRoot         SignerRole = "root"
	RoleIntermediate SignerRole = "intermediate"
)

type CSRState string

const (
	CSRPending  CSRState = "pending"
	CSRApproved CSRState = "approved"
	CSRIssued   CSRState = "issued"
	CSRDenied   CSRState = "denied"
	CSRExpired  CSRState = "expired"
)

type BundleRoot struct {
	Order      int64
	ID         string
	CertPEM    string
	SPKISHA256 string
	NotBefore  time.Time
	NotAfter   time.Time
	State      CAState
}

type BundleIntermediate struct {
	Order      int64
	ID         string
	SPKISHA256 string
	NotBefore  time.Time
	NotAfter   time.Time
	State      CAState
}

type BundleRecord struct {
	TrustDomain         identity.TrustDomain
	Generation          int64
	Roots               []BundleRoot
	ActiveIntermediates []BundleIntermediate
	ModRev              store.Rev
}

// ActiveIntermediateSPKIs returns the allowlisted intermediate CA SPKI SHA-256 hashes in ascending Order.
func (b BundleRecord) ActiveIntermediateSPKIs() ([]string, error) {
	ordered := slices.Clone(b.ActiveIntermediates)
	slices.SortFunc(ordered, func(a, b BundleIntermediate) int { return cmp.Compare(a.Order, b.Order) })
	out := make([]string, len(ordered))
	for i, inter := range ordered {
		if !isLowerHexLen(inter.SPKISHA256, sha256.Size*2, sha256.Size*2) {
			return nil, fmt.Errorf("%w: intermediate %q invalid spkiSHA256", ErrCorruptRecord, inter.ID)
		}
		out[i] = inter.SPKISHA256
	}
	return out, nil
}

// IntermediateEntryFromMaterial builds a BundleIntermediate entry from an Intermediate CA SignerMaterial without private key data.
func IntermediateEntryFromMaterial(mat SignerMaterial, order int64, state CAState) (BundleIntermediate, error) {
	if err := ValidateLabel(mat.ID); err != nil {
		return BundleIntermediate{}, err
	}
	if err := validateCAState(state); err != nil {
		return BundleIntermediate{}, err
	}
	if order < 0 || order >= maxSafeInt {
		return BundleIntermediate{}, fmt.Errorf("%w: intermediate order out of range", ErrInvalidInput)
	}
	if mat.Cert == nil {
		return BundleIntermediate{}, fmt.Errorf("%w: intermediate cert required", ErrInvalidInput)
	}
	return BundleIntermediate{
		Order:      order,
		ID:         mat.ID,
		SPKISHA256: SPKISHA256Hex(mat.Cert),
		NotBefore:  mat.Cert.NotBefore.UTC().Truncate(time.Second),
		NotAfter:   mat.Cert.NotAfter.UTC().Truncate(time.Second),
		State:      state,
	}, nil
}

// RootCerts parses and returns all root certificates in ascending Order.
func (b BundleRecord) RootCerts() ([]*x509.Certificate, error) {
	ordered := slices.Clone(b.Roots)
	slices.SortFunc(ordered, func(a, b BundleRoot) int { return cmp.Compare(a.Order, b.Order) })
	out := make([]*x509.Certificate, len(ordered))
	for i, r := range ordered {
		cert, err := ParseCertificatePEM([]byte(r.CertPEM))
		if err != nil {
			return nil, fmt.Errorf("%w: root %q: %v", ErrCorruptRecord, r.ID, err)
		}
		if SPKISHA256Hex(cert) != r.SPKISHA256 {
			return nil, fmt.Errorf("%w: root %q SPKI SHA-256 mismatch", ErrCorruptRecord, r.ID)
		}
		out[i] = cert
	}
	return out, nil
}

// RootEntryFromMaterial builds a BundleRoot entry from a Root CA SignerMaterial without private key data.
func RootEntryFromMaterial(mat SignerMaterial, order int64, state CAState) (BundleRoot, error) {
	if err := ValidateLabel(mat.ID); err != nil {
		return BundleRoot{}, err
	}
	if err := validateCAState(state); err != nil {
		return BundleRoot{}, err
	}
	if order < 0 || order >= maxSafeInt {
		return BundleRoot{}, fmt.Errorf("%w: root order out of range", ErrInvalidInput)
	}
	if mat.Cert == nil {
		return BundleRoot{}, fmt.Errorf("%w: root cert required", ErrInvalidInput)
	}
	certPEM := mat.CertPEM
	if certPEM == "" {
		var err error
		certPEM, err = EncodeCertificatePEM(mat.Cert)
		if err != nil {
			return BundleRoot{}, err
		}
	}
	return BundleRoot{
		Order:      order,
		ID:         mat.ID,
		CertPEM:    certPEM,
		SPKISHA256: SPKISHA256Hex(mat.Cert),
		NotBefore:  mat.Cert.NotBefore.UTC().Truncate(time.Second),
		NotAfter:   mat.Cert.NotAfter.UTC().Truncate(time.Second),
		State:      state,
	}, nil
}

type SignerRecord struct {
	ID        string
	Role      SignerRole
	State     CAState
	CertPEM   string
	ChainPEM  string
	KeyPEM    string
	NotBefore time.Time
	NotAfter  time.Time
	ModRev    store.Rev
}

type CSRRecord struct {
	ID                string
	Requester         string
	RequestedSpiffeID string
	CSRPEM            string
	TTLSeconds        int64
	State             CSRState
	CertChainPEM      string
	SerialHex         string
	DecidedBy         string
	CreatedAt         time.Time
	ExpiresAt         time.Time
	ModRev            store.Rev
}

type JoinTokenRecord struct {
	TokenID           string
	BoundNode         string
	SaltHex           string
	SecretHashHex     string
	ReplaceExisting   bool
	CreatedBy         string
	CreatedAt         time.Time
	ExpiresAt         time.Time
	Used              bool
	ConsumedAt        time.Time
	ConsumedSerialHex string
	ModRev            store.Rev
}

func validateCAState(s CAState) error {
	switch s {
	case StateVerifying, StateActive, StateRetiring:
		return nil
	default:
		return fmt.Errorf("%w: invalid CA state %q", ErrInvalidInput, s)
	}
}

func validateSignerRole(r SignerRole) error {
	switch r {
	case RoleRoot, RoleIntermediate:
		return nil
	default:
		return fmt.Errorf("%w: invalid signer role %q", ErrInvalidInput, r)
	}
}

func validateCSRState(s CSRState) error {
	switch s {
	case CSRPending, CSRApproved, CSRIssued, CSRDenied, CSRExpired:
		return nil
	default:
		return fmt.Errorf("%w: invalid CSR state %q", ErrInvalidInput, s)
	}
}

func validateTimestamp(t time.Time) error {
	if t.IsZero() {
		return fmt.Errorf("%w: timestamp must not be zero", ErrInvalidInput)
	}
	u := t.UTC().Truncate(time.Second)
	if y := u.Year(); y < 1 || y > 9999 {
		return fmt.Errorf("%w: timestamp year %d out of range [1, 9999]", ErrInvalidInput, y)
	}
	return nil
}

func formatTimestamp(t time.Time) (string, error) {
	if err := validateTimestamp(t); err != nil {
		return "", err
	}
	return t.UTC().Truncate(time.Second).Format(time.RFC3339), nil
}

func parseTimestamp(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil || t.UTC().Format(time.RFC3339) != s {
		return time.Time{}, fmt.Errorf("%w: non-canonical RFC 3339 UTC timestamp", ErrCorruptRecord)
	}
	if err := validateTimestamp(t); err != nil {
		return time.Time{}, fmt.Errorf("%w: invalid timestamp", ErrCorruptRecord)
	}
	return t.UTC(), nil
}

func validateRequester(s string) error {
	if tokID, ok := strings.CutPrefix(s, bootstrapPrefix); ok {
		return ValidateJoinTokenID(tokID)
	}
	_, err := parseAnySVID(s)
	return err
}

func encodeCompactLKAL(s *schema.Schema, doc lkal.Record) ([]byte, error) {
	if err := s.ValidateValue(doc); err != nil {
		return nil, err
	}
	f, err := lkal.FromJSON([]byte(emptyLKALJSON))
	if err != nil {
		return nil, err
	}
	for _, fld := range doc.Fields {
		if err := f.Set(fld.Key, fld.Value); err != nil {
			return nil, err
		}
	}
	raw, err := lkal.ToJSON(f, false)
	if err != nil {
		return nil, err
	}
	v := jsontext.Value(raw)
	if err := v.Compact(); err != nil {
		return nil, err
	}
	if len(v) > MaxRecordBytes {
		return nil, fmt.Errorf("%w: encoded record exceeds %d bytes", ErrInvalidInput, MaxRecordBytes)
	}
	return []byte(v), nil
}

// EncodeBundle encodes rec into canonical unspaced LKAL-JSON validated against bundle.schema.lkal.
func EncodeBundle(rec BundleRecord) ([]byte, error) {
	if err := validateExpectedTD(rec.TrustDomain); err != nil {
		return nil, err
	}
	if rec.Generation < 1 || rec.Generation >= maxSafeInt {
		return nil, fmt.Errorf("%w: generation out of range", ErrInvalidInput)
	}
	if len(rec.Roots) < 1 || len(rec.Roots) > MaxBundleRoots {
		return nil, fmt.Errorf("%w: bundle root count %d must be 1..%d", ErrInvalidInput, len(rec.Roots), MaxBundleRoots)
	}
	if len(rec.ActiveIntermediates) < 1 || len(rec.ActiveIntermediates) > MaxBundleIntermediates {
		return nil, fmt.Errorf("%w: bundle activeIntermediates count %d must be 1..%d", ErrInvalidInput, len(rec.ActiveIntermediates), MaxBundleIntermediates)
	}

	sortedByKey := slices.Clone(rec.Roots)
	slices.SortFunc(sortedByKey, func(a, b BundleRoot) int { return cmp.Compare(a.ID, b.ID) })

	seenIDs := make(map[string]struct{}, len(sortedByKey))
	seenOrders := make(map[int64]struct{}, len(sortedByKey))
	rootFields := make([]lkal.Field, len(sortedByKey))

	for i, r := range sortedByKey {
		if err := ValidateLabel(r.ID); err != nil {
			return nil, fmt.Errorf("%w: invalid root id", ErrInvalidInput)
		}
		if _, dup := seenIDs[r.ID]; dup {
			return nil, fmt.Errorf("%w: duplicate root id %q", ErrInvalidInput, r.ID)
		}
		seenIDs[r.ID] = struct{}{}
		if r.Order < 0 || r.Order >= maxSafeInt {
			return nil, fmt.Errorf("%w: root %q order out of range", ErrInvalidInput, r.ID)
		}
		if _, dup := seenOrders[r.Order]; dup {
			return nil, fmt.Errorf("%w: duplicate root order %d", ErrInvalidInput, r.Order)
		}
		seenOrders[r.Order] = struct{}{}
		if err := validateCAState(r.State); err != nil {
			return nil, err
		}
		if !isLowerHexLen(r.SPKISHA256, sha256.Size*2, sha256.Size*2) {
			return nil, fmt.Errorf("%w: root %q invalid spkiSHA256", ErrInvalidInput, r.ID)
		}
		cert, err := ParseCertificatePEM([]byte(r.CertPEM))
		if err != nil {
			return nil, fmt.Errorf("%w: root %q certPEM: %v", ErrInvalidInput, r.ID, err)
		}
		if SPKISHA256Hex(cert) != r.SPKISHA256 {
			return nil, fmt.Errorf("%w: root %q spkiSHA256 does not match certPEM", ErrInvalidInput, r.ID)
		}
		nb, err := formatTimestamp(r.NotBefore)
		if err != nil {
			return nil, err
		}
		na, err := formatTimestamp(r.NotAfter)
		if err != nil {
			return nil, err
		}
		if !r.NotAfter.UTC().Truncate(time.Second).After(r.NotBefore.UTC().Truncate(time.Second)) {
			return nil, fmt.Errorf("%w: root %q notAfter must be after notBefore", ErrInvalidInput, r.ID)
		}
		rootFields[i] = lkal.Field{
			Key: r.ID,
			Value: lkal.Record{
				Fields: []lkal.Field{
					{Key: "certPEM", Value: lkal.String(r.CertPEM)},
					{Key: "id", Value: lkal.String(r.ID)},
					{Key: "notAfter", Value: lkal.String(na)},
					{Key: "notBefore", Value: lkal.String(nb)},
					{Key: "order", Value: lkal.Int(r.Order)},
					{Key: "spkiSHA256", Value: lkal.String(r.SPKISHA256)},
					{Key: "state", Value: lkal.Enum(string(r.State))},
				},
			},
		}
	}

	sortedInterByKey := slices.Clone(rec.ActiveIntermediates)
	slices.SortFunc(sortedInterByKey, func(a, b BundleIntermediate) int { return cmp.Compare(a.ID, b.ID) })

	seenInterIDs := make(map[string]struct{}, len(sortedInterByKey))
	seenInterOrders := make(map[int64]struct{}, len(sortedInterByKey))
	seenInterSPKIs := make(map[string]struct{}, len(sortedInterByKey))
	interFields := make([]lkal.Field, len(sortedInterByKey))

	for i, inter := range sortedInterByKey {
		if err := ValidateLabel(inter.ID); err != nil {
			return nil, fmt.Errorf("%w: invalid intermediate id", ErrInvalidInput)
		}
		if _, dup := seenInterIDs[inter.ID]; dup {
			return nil, fmt.Errorf("%w: duplicate intermediate id %q", ErrInvalidInput, inter.ID)
		}
		seenInterIDs[inter.ID] = struct{}{}
		if inter.Order < 0 || inter.Order >= maxSafeInt {
			return nil, fmt.Errorf("%w: intermediate %q order out of range", ErrInvalidInput, inter.ID)
		}
		if _, dup := seenInterOrders[inter.Order]; dup {
			return nil, fmt.Errorf("%w: duplicate intermediate order %d", ErrInvalidInput, inter.Order)
		}
		seenInterOrders[inter.Order] = struct{}{}
		if err := validateCAState(inter.State); err != nil {
			return nil, err
		}
		if !isLowerHexLen(inter.SPKISHA256, sha256.Size*2, sha256.Size*2) {
			return nil, fmt.Errorf("%w: intermediate %q invalid spkiSHA256", ErrInvalidInput, inter.ID)
		}
		if _, dup := seenInterSPKIs[inter.SPKISHA256]; dup {
			return nil, fmt.Errorf("%w: duplicate intermediate spkiSHA256", ErrInvalidInput)
		}
		seenInterSPKIs[inter.SPKISHA256] = struct{}{}
		nb, err := formatTimestamp(inter.NotBefore)
		if err != nil {
			return nil, err
		}
		na, err := formatTimestamp(inter.NotAfter)
		if err != nil {
			return nil, err
		}
		if !inter.NotAfter.UTC().Truncate(time.Second).After(inter.NotBefore.UTC().Truncate(time.Second)) {
			return nil, fmt.Errorf("%w: intermediate %q notAfter must be after notBefore", ErrInvalidInput, inter.ID)
		}
		interFields[i] = lkal.Field{
			Key: inter.ID,
			Value: lkal.Record{
				Fields: []lkal.Field{
					{Key: "id", Value: lkal.String(inter.ID)},
					{Key: "notAfter", Value: lkal.String(na)},
					{Key: "notBefore", Value: lkal.String(nb)},
					{Key: "order", Value: lkal.Int(inter.Order)},
					{Key: "spkiSHA256", Value: lkal.String(inter.SPKISHA256)},
					{Key: "state", Value: lkal.Enum(string(inter.State))},
				},
			},
		}
	}

	doc := lkal.Record{
		Fields: []lkal.Field{
			{Key: "activeIntermediates", Value: lkal.Record{Fields: interFields}},
			{Key: "generation", Value: lkal.Int(rec.Generation)},
			{Key: "roots", Value: lkal.Record{Fields: rootFields}},
			{Key: "trustDomain", Value: lkal.String(rec.TrustDomain.String())},
		},
	}
	raw, err := encodeCompactLKAL(bundleSchema, doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return raw, nil
}

// DecodeBundle validates canonical LKAL-JSON against bundle.schema.lkal and returns Roots sorted by Order.
func DecodeBundle(value []byte, modRev store.Rev) (BundleRecord, error) {
	if len(value) == 0 || len(value) > MaxRecordBytes {
		return BundleRecord{}, fmt.Errorf("%w: bundle size out of bounds", ErrCorruptRecord)
	}
	f, err := lkal.FromJSON(value)
	if err != nil {
		return BundleRecord{}, fmt.Errorf("%w: invalid bundle LKAL-JSON", ErrCorruptRecord)
	}
	if err := bundleSchema.Validate(f); err != nil {
		return BundleRecord{}, fmt.Errorf("%w: bundle schema validation failed", ErrCorruptRecord)
	}
	rec := BundleRecord{ModRev: modRev}
	for _, fld := range f.Data().Fields {
		switch fld.Key {
		case "trustDomain":
			td, err := identity.ParseTrustDomain(string(fld.Value.(lkal.String)))
			if err != nil {
				return BundleRecord{}, fmt.Errorf("%w: invalid trustDomain", ErrCorruptRecord)
			}
			rec.TrustDomain = td
		case "generation":
			rec.Generation = int64(fld.Value.(lkal.Int))
		case "roots":
			rm := fld.Value.(lkal.Record)
			roots := make([]BundleRoot, 0, len(rm.Fields))
			for _, rf := range rm.Fields {
				entryRec := rf.Value.(lkal.Record)
				var entry BundleRoot
				for _, ef := range entryRec.Fields {
					switch ef.Key {
					case "order":
						entry.Order = int64(ef.Value.(lkal.Int))
					case "id":
						entry.ID = string(ef.Value.(lkal.String))
					case "certPEM":
						entry.CertPEM = string(ef.Value.(lkal.String))
					case "spkiSHA256":
						entry.SPKISHA256 = string(ef.Value.(lkal.String))
					case "notBefore":
						t, err := parseTimestamp(string(ef.Value.(lkal.String)))
						if err != nil {
							return BundleRecord{}, err
						}
						entry.NotBefore = t
					case "notAfter":
						t, err := parseTimestamp(string(ef.Value.(lkal.String)))
						if err != nil {
							return BundleRecord{}, err
						}
						entry.NotAfter = t
					case "state":
						entry.State = CAState(ef.Value.(lkal.Enum))
					}
				}
				if entry.ID != rf.Key {
					return BundleRecord{}, fmt.Errorf("%w: bundle root key/id mismatch", ErrCorruptRecord)
				}
				roots = append(roots, entry)
			}
			slices.SortFunc(roots, func(a, b BundleRoot) int { return cmp.Compare(a.Order, b.Order) })
			rec.Roots = roots
		case "activeIntermediates":
			im := fld.Value.(lkal.Record)
			inters := make([]BundleIntermediate, 0, len(im.Fields))
			for _, inf := range im.Fields {
				entryRec := inf.Value.(lkal.Record)
				var entry BundleIntermediate
				for _, ef := range entryRec.Fields {
					switch ef.Key {
					case "order":
						entry.Order = int64(ef.Value.(lkal.Int))
					case "id":
						entry.ID = string(ef.Value.(lkal.String))
					case "spkiSHA256":
						entry.SPKISHA256 = string(ef.Value.(lkal.String))
					case "notBefore":
						t, err := parseTimestamp(string(ef.Value.(lkal.String)))
						if err != nil {
							return BundleRecord{}, err
						}
						entry.NotBefore = t
					case "notAfter":
						t, err := parseTimestamp(string(ef.Value.(lkal.String)))
						if err != nil {
							return BundleRecord{}, err
						}
						entry.NotAfter = t
					case "state":
						entry.State = CAState(ef.Value.(lkal.Enum))
					}
				}
				if entry.ID != inf.Key {
					return BundleRecord{}, fmt.Errorf("%w: bundle intermediate key/id mismatch", ErrCorruptRecord)
				}
				inters = append(inters, entry)
			}
			slices.SortFunc(inters, func(a, b BundleIntermediate) int { return cmp.Compare(a.Order, b.Order) })
			rec.ActiveIntermediates = inters
		}
	}
	canonical, err := EncodeBundle(rec)
	if err != nil || !bytes.Equal(canonical, value) {
		return BundleRecord{}, fmt.Errorf("%w: non-canonical bundle encoding", ErrCorruptRecord)
	}
	return rec, nil
}

// EncodeSigner encodes rec into canonical unspaced LKAL-JSON without leaking keyPEM on error.
func EncodeSigner(rec SignerRecord) ([]byte, error) {
	if err := validateSignerRole(rec.Role); err != nil {
		return nil, err
	}
	if err := validateCAState(rec.State); err != nil {
		return nil, err
	}
	cert, err := ParseCertificatePEM([]byte(rec.CertPEM))
	if err != nil {
		return nil, fmt.Errorf("%w: invalid signer certPEM", ErrInvalidInput)
	}
	switch rec.Role {
	case RoleRoot:
		if rec.ChainPEM != "" {
			return nil, fmt.Errorf("%w: root signer must not carry chainPEM", ErrInvalidInput)
		}
	case RoleIntermediate:
		if _, err := validateIntermediateChainPEM(cert, rec.ChainPEM); err != nil {
			return nil, err
		}
	}
	key, err := ParsePrivateKeyPEM([]byte(rec.KeyPEM))
	if err != nil {
		return nil, fmt.Errorf("%w: invalid signer keyPEM", ErrInvalidInput)
	}
	if !publicKeysEqual(cert.PublicKey, key.Public()) {
		return nil, ErrKeyMismatch
	}
	nb, err := formatTimestamp(rec.NotBefore)
	if err != nil {
		return nil, err
	}
	na, err := formatTimestamp(rec.NotAfter)
	if err != nil {
		return nil, err
	}
	if !rec.NotAfter.UTC().Truncate(time.Second).After(rec.NotBefore.UTC().Truncate(time.Second)) {
		return nil, fmt.Errorf("%w: signer notAfter must be after notBefore", ErrInvalidInput)
	}

	fields := make([]lkal.Field, 0, 7)
	fields = append(fields, lkal.Field{Key: "certPEM", Value: lkal.String(rec.CertPEM)})
	if rec.ChainPEM != "" {
		fields = append(fields, lkal.Field{Key: "chainPEM", Value: lkal.String(rec.ChainPEM)})
	}
	fields = append(fields,
		lkal.Field{Key: "keyPEM", Value: lkal.String(rec.KeyPEM)},
		lkal.Field{Key: "notAfter", Value: lkal.String(na)},
		lkal.Field{Key: "notBefore", Value: lkal.String(nb)},
		lkal.Field{Key: "role", Value: lkal.Enum(string(rec.Role))},
		lkal.Field{Key: "state", Value: lkal.Enum(string(rec.State))},
	)
	raw, err := encodeCompactLKAL(signerSchema, lkal.Record{Fields: fields})
	if err != nil {
		// Fixed error text prevents private key PEM bytes from surfacing in logs or errors.
		return nil, fmt.Errorf("%w: signer record failed schema validation", ErrInvalidInput)
	}
	return raw, nil
}

// DecodeSigner validates canonical LKAL-JSON against signer.schema.lkal without leaking keyPEM on error.
func DecodeSigner(id string, value []byte, modRev store.Rev) (SignerRecord, error) {
	if err := ValidateLabel(id); err != nil {
		return SignerRecord{}, err
	}
	if len(value) == 0 || len(value) > MaxRecordBytes {
		return SignerRecord{}, fmt.Errorf("%w: signer record size out of bounds", ErrCorruptRecord)
	}
	f, err := lkal.FromJSON(value)
	if err != nil {
		return SignerRecord{}, fmt.Errorf("%w: invalid signer LKAL-JSON", ErrCorruptRecord)
	}
	if err := signerSchema.Validate(f); err != nil {
		return SignerRecord{}, fmt.Errorf("%w: signer schema validation failed", ErrCorruptRecord)
	}
	rec := SignerRecord{ID: id, ModRev: modRev}
	for _, fld := range f.Data().Fields {
		switch fld.Key {
		case "role":
			rec.Role = SignerRole(fld.Value.(lkal.Enum))
		case "state":
			rec.State = CAState(fld.Value.(lkal.Enum))
		case "certPEM":
			rec.CertPEM = string(fld.Value.(lkal.String))
		case "chainPEM":
			rec.ChainPEM = string(fld.Value.(lkal.String))
		case "keyPEM":
			rec.KeyPEM = string(fld.Value.(lkal.String))
		case "notBefore":
			t, err := parseTimestamp(string(fld.Value.(lkal.String)))
			if err != nil {
				return SignerRecord{}, err
			}
			rec.NotBefore = t
		case "notAfter":
			t, err := parseTimestamp(string(fld.Value.(lkal.String)))
			if err != nil {
				return SignerRecord{}, err
			}
			rec.NotAfter = t
		}
	}
	canonical, err := EncodeSigner(rec)
	if err != nil || !bytes.Equal(canonical, value) {
		return SignerRecord{}, fmt.Errorf("%w: non-canonical signer encoding", ErrCorruptRecord)
	}
	return rec, nil
}

// EncodeCSR encodes rec into canonical unspaced LKAL-JSON validated against csr.schema.lkal.
func EncodeCSR(rec CSRRecord) ([]byte, error) {
	if err := validateRequester(rec.Requester); err != nil {
		return nil, fmt.Errorf("%w: invalid requester", ErrInvalidInput)
	}
	parsedSVID, err := parseAnySVID(rec.RequestedSpiffeID)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid requestedSpiffeID", ErrInvalidInput)
	}
	if rec.CSRPEM == "" || len(rec.CSRPEM) > MaxPEMBytes {
		return nil, fmt.Errorf("%w: invalid csrPEM", ErrInvalidInput)
	}
	_, classMax := TTLPolicy(parsedSVID.Kind)
	maxTTLSec := int64(classMax / time.Second)
	if rec.TTLSeconds < int64(MinLeafTTL/time.Second) || rec.TTLSeconds > maxTTLSec {
		return nil, fmt.Errorf("%w: ttlSeconds %d out of range [60, %d] for kind %s", ErrInvalidTTL, rec.TTLSeconds, maxTTLSec, parsedSVID.Kind)
	}
	if err := validateCSRState(rec.State); err != nil {
		return nil, err
	}
	if rec.State == CSRIssued {
		if rec.CertChainPEM == "" || rec.SerialHex == "" {
			return nil, fmt.Errorf("%w: issued CSR requires certChainPEM and serialHex", ErrInvalidInput)
		}
		if _, err := ParseCertificatesPEM([]byte(rec.CertChainPEM)); err != nil {
			return nil, fmt.Errorf("%w: invalid certChainPEM", ErrInvalidInput)
		}
		if !isLowerHexLen(rec.SerialHex, 1, 64) {
			return nil, fmt.Errorf("%w: invalid serialHex", ErrInvalidInput)
		}
	} else if rec.CertChainPEM != "" || rec.SerialHex != "" {
		return nil, fmt.Errorf("%w: certChainPEM and serialHex allowed only when state is issued", ErrInvalidInput)
	}
	if rec.DecidedBy != "" {
		if _, err := parseAnySVID(rec.DecidedBy); err != nil {
			return nil, fmt.Errorf("%w: invalid decidedBy", ErrInvalidInput)
		}
	}
	caStr, err := formatTimestamp(rec.CreatedAt)
	if err != nil {
		return nil, err
	}
	eaStr, err := formatTimestamp(rec.ExpiresAt)
	if err != nil {
		return nil, err
	}
	if !rec.ExpiresAt.UTC().Truncate(time.Second).After(rec.CreatedAt.UTC().Truncate(time.Second)) {
		return nil, fmt.Errorf("%w: expiresAt must be after createdAt", ErrInvalidInput)
	}

	fields := make([]lkal.Field, 0, 10)
	if rec.CertChainPEM != "" {
		fields = append(fields, lkal.Field{Key: "certChainPEM", Value: lkal.String(rec.CertChainPEM)})
	}
	fields = append(fields,
		lkal.Field{Key: "createdAt", Value: lkal.String(caStr)},
		lkal.Field{Key: "csrPEM", Value: lkal.String(rec.CSRPEM)},
	)
	if rec.DecidedBy != "" {
		fields = append(fields, lkal.Field{Key: "decidedBy", Value: lkal.String(rec.DecidedBy)})
	}
	fields = append(fields,
		lkal.Field{Key: "expiresAt", Value: lkal.String(eaStr)},
		lkal.Field{Key: "requestedSpiffeID", Value: lkal.String(rec.RequestedSpiffeID)},
		lkal.Field{Key: "requester", Value: lkal.String(rec.Requester)},
	)
	if rec.SerialHex != "" {
		fields = append(fields, lkal.Field{Key: "serialHex", Value: lkal.String(rec.SerialHex)})
	}
	fields = append(fields,
		lkal.Field{Key: "state", Value: lkal.Enum(string(rec.State))},
		lkal.Field{Key: "ttlSeconds", Value: lkal.Int(rec.TTLSeconds)},
	)
	raw, err := encodeCompactLKAL(csrSchema, lkal.Record{Fields: fields})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return raw, nil
}

// DecodeCSR validates canonical LKAL-JSON against csr.schema.lkal.
func DecodeCSR(id string, value []byte, modRev store.Rev) (CSRRecord, error) {
	if err := ValidateLabel(id); err != nil {
		return CSRRecord{}, err
	}
	if len(value) == 0 || len(value) > MaxRecordBytes {
		return CSRRecord{}, fmt.Errorf("%w: CSR record size out of bounds", ErrCorruptRecord)
	}
	f, err := lkal.FromJSON(value)
	if err != nil {
		return CSRRecord{}, fmt.Errorf("%w: invalid CSR LKAL-JSON", ErrCorruptRecord)
	}
	if err := csrSchema.Validate(f); err != nil {
		return CSRRecord{}, fmt.Errorf("%w: CSR schema validation failed", ErrCorruptRecord)
	}
	rec := CSRRecord{ID: id, ModRev: modRev}
	for _, fld := range f.Data().Fields {
		switch fld.Key {
		case "requester":
			rec.Requester = string(fld.Value.(lkal.String))
		case "requestedSpiffeID":
			rec.RequestedSpiffeID = string(fld.Value.(lkal.String))
		case "csrPEM":
			rec.CSRPEM = string(fld.Value.(lkal.String))
		case "ttlSeconds":
			rec.TTLSeconds = int64(fld.Value.(lkal.Int))
		case "state":
			rec.State = CSRState(fld.Value.(lkal.Enum))
		case "certChainPEM":
			rec.CertChainPEM = string(fld.Value.(lkal.String))
		case "serialHex":
			rec.SerialHex = string(fld.Value.(lkal.String))
		case "decidedBy":
			rec.DecidedBy = string(fld.Value.(lkal.String))
		case "createdAt":
			t, err := parseTimestamp(string(fld.Value.(lkal.String)))
			if err != nil {
				return CSRRecord{}, err
			}
			rec.CreatedAt = t
		case "expiresAt":
			t, err := parseTimestamp(string(fld.Value.(lkal.String)))
			if err != nil {
				return CSRRecord{}, err
			}
			rec.ExpiresAt = t
		}
	}
	canonical, err := EncodeCSR(rec)
	if err != nil || !bytes.Equal(canonical, value) {
		return CSRRecord{}, fmt.Errorf("%w: non-canonical CSR encoding", ErrCorruptRecord)
	}
	return rec, nil
}

// EncodeJoinToken encodes rec into canonical unspaced LKAL-JSON validated against jointoken.schema.lkal.
func EncodeJoinToken(rec JoinTokenRecord) ([]byte, error) {
	if err := ValidateLabel(rec.BoundNode); err != nil {
		return nil, fmt.Errorf("%w: invalid boundNode", ErrInvalidInput)
	}
	if !isLowerHexLen(rec.SaltHex, JoinTokenSaltBytes*2, JoinTokenSaltBytes*2) {
		return nil, fmt.Errorf("%w: invalid saltHex", ErrInvalidInput)
	}
	if !isLowerHexLen(rec.SecretHashHex, sha256.Size*2, sha256.Size*2) {
		return nil, fmt.Errorf("%w: invalid secretHashHex", ErrInvalidInput)
	}
	if _, err := parseAnySVID(rec.CreatedBy); err != nil {
		return nil, fmt.Errorf("%w: invalid createdBy", ErrInvalidInput)
	}
	caStr, err := formatTimestamp(rec.CreatedAt)
	if err != nil {
		return nil, err
	}
	eaStr, err := formatTimestamp(rec.ExpiresAt)
	if err != nil {
		return nil, err
	}
	if !rec.ExpiresAt.UTC().Truncate(time.Second).After(rec.CreatedAt.UTC().Truncate(time.Second)) {
		return nil, fmt.Errorf("%w: expiresAt must be after createdAt", ErrInvalidInput)
	}
	var consumedAtStr string
	if rec.Used {
		consumedAtStr, err = formatTimestamp(rec.ConsumedAt)
		if err != nil {
			return nil, fmt.Errorf("%w: used token requires consumedAt", ErrInvalidInput)
		}
		if rec.ConsumedSerialHex != "" && !isLowerHexLen(rec.ConsumedSerialHex, 1, 64) {
			return nil, fmt.Errorf("%w: invalid consumedSerialHex", ErrInvalidInput)
		}
	} else if !rec.ConsumedAt.IsZero() || rec.ConsumedSerialHex != "" {
		return nil, fmt.Errorf("%w: unused token must not carry consumed fields", ErrInvalidInput)
	}

	fields := make([]lkal.Field, 0, 10)
	fields = append(fields, lkal.Field{Key: "boundNode", Value: lkal.String(rec.BoundNode)})
	if consumedAtStr != "" {
		fields = append(fields, lkal.Field{Key: "consumedAt", Value: lkal.String(consumedAtStr)})
	}
	if rec.ConsumedSerialHex != "" {
		fields = append(fields, lkal.Field{Key: "consumedSerialHex", Value: lkal.String(rec.ConsumedSerialHex)})
	}
	fields = append(fields,
		lkal.Field{Key: "createdAt", Value: lkal.String(caStr)},
		lkal.Field{Key: "createdBy", Value: lkal.String(rec.CreatedBy)},
		lkal.Field{Key: "expiresAt", Value: lkal.String(eaStr)},
		lkal.Field{Key: "replaceExisting", Value: lkal.Bool(rec.ReplaceExisting)},
		lkal.Field{Key: "saltHex", Value: lkal.String(rec.SaltHex)},
		lkal.Field{Key: "secretHashHex", Value: lkal.String(rec.SecretHashHex)},
		lkal.Field{Key: "used", Value: lkal.Bool(rec.Used)},
	)
	raw, err := encodeCompactLKAL(joinTokenSchema, lkal.Record{Fields: fields})
	if err != nil {
		return nil, fmt.Errorf("%w: join token record failed schema validation", ErrInvalidInput)
	}
	return raw, nil
}

// DecodeJoinToken validates canonical LKAL-JSON against jointoken.schema.lkal.
func DecodeJoinToken(tokenID string, value []byte, modRev store.Rev) (JoinTokenRecord, error) {
	if err := ValidateJoinTokenID(tokenID); err != nil {
		return JoinTokenRecord{}, err
	}
	if len(value) == 0 || len(value) > MaxRecordBytes {
		return JoinTokenRecord{}, fmt.Errorf("%w: join token record size out of bounds", ErrCorruptRecord)
	}
	f, err := lkal.FromJSON(value)
	if err != nil {
		return JoinTokenRecord{}, fmt.Errorf("%w: invalid join token LKAL-JSON", ErrCorruptRecord)
	}
	if err := joinTokenSchema.Validate(f); err != nil {
		return JoinTokenRecord{}, fmt.Errorf("%w: join token schema validation failed", ErrCorruptRecord)
	}
	rec := JoinTokenRecord{TokenID: tokenID, ModRev: modRev}
	for _, fld := range f.Data().Fields {
		switch fld.Key {
		case "boundNode":
			rec.BoundNode = string(fld.Value.(lkal.String))
		case "saltHex":
			rec.SaltHex = string(fld.Value.(lkal.String))
		case "secretHashHex":
			rec.SecretHashHex = string(fld.Value.(lkal.String))
		case "replaceExisting":
			rec.ReplaceExisting = bool(fld.Value.(lkal.Bool))
		case "createdBy":
			rec.CreatedBy = string(fld.Value.(lkal.String))
		case "createdAt":
			t, err := parseTimestamp(string(fld.Value.(lkal.String)))
			if err != nil {
				return JoinTokenRecord{}, err
			}
			rec.CreatedAt = t
		case "expiresAt":
			t, err := parseTimestamp(string(fld.Value.(lkal.String)))
			if err != nil {
				return JoinTokenRecord{}, err
			}
			rec.ExpiresAt = t
		case "used":
			rec.Used = bool(fld.Value.(lkal.Bool))
		case "consumedAt":
			t, err := parseTimestamp(string(fld.Value.(lkal.String)))
			if err != nil {
				return JoinTokenRecord{}, err
			}
			rec.ConsumedAt = t
		case "consumedSerialHex":
			rec.ConsumedSerialHex = string(fld.Value.(lkal.String))
		}
	}
	canonical, err := EncodeJoinToken(rec)
	if err != nil || !bytes.Equal(canonical, value) {
		return JoinTokenRecord{}, fmt.Errorf("%w: non-canonical join token encoding", ErrCorruptRecord)
	}
	return rec, nil
}
