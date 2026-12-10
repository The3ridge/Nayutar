package ca

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/netip"
	"strings"
	"time"

	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/sim"
)

const (
	MaxPEMBytes = 64 * 1024
	maxChainLen = 4
	minRSABits  = 2048
	maxRSABits  = 4096

	spkiPinPrefix = "sha256:"
	spkiPinLen    = len(spkiPinPrefix) + sha256.Size*2
)

var (
	oidExtensionKeyUsage         = asn1.ObjectIdentifier{2, 5, 29, 15}
	oidExtensionSubjectAltName   = asn1.ObjectIdentifier{2, 5, 29, 17}
	oidExtensionBasicConstraints = asn1.ObjectIdentifier{2, 5, 29, 19}
	oidExtensionExtKeyUsage      = asn1.ObjectIdentifier{2, 5, 29, 37}
)

// SignerMaterial holds an active CA certificate and its private signing key.
type SignerMaterial struct {
	ID        string
	Role      SignerRole
	Cert      *x509.Certificate
	CertPEM   string
	ChainPEM  string
	Key       crypto.Signer
	KeyPEM    string
	NotBefore time.Time
	NotAfter  time.Time
}

// ToRecord converts m into a SignerRecord with the given lifecycle state,
// filling CertPEM, KeyPEM, NotBefore, and NotAfter from Cert/Key when unset.
func (m SignerMaterial) ToRecord(state CAState) SignerRecord {
	certPEM := m.CertPEM
	if certPEM == "" && m.Cert != nil {
		certPEM, _ = EncodeCertificatePEM(m.Cert)
	}
	keyPEM := m.KeyPEM
	if keyPEM == "" && m.Key != nil {
		keyPEM, _ = EncodePrivateKeyPEM(m.Key)
	}
	notBefore := m.NotBefore
	if notBefore.IsZero() && m.Cert != nil {
		notBefore = m.Cert.NotBefore
	}
	notAfter := m.NotAfter
	if notAfter.IsZero() && m.Cert != nil {
		notAfter = m.Cert.NotAfter
	}
	return SignerRecord{
		ID:        m.ID,
		Role:      m.Role,
		State:     state,
		CertPEM:   certPEM,
		ChainPEM:  m.ChainPEM,
		KeyPEM:    keyPEM,
		NotBefore: notBefore.UTC().Truncate(time.Second),
		NotAfter:  notAfter.UTC().Truncate(time.Second),
	}
}

func validateIntermediateChainPEM(interCert *x509.Certificate, chainPEM string) (*x509.Certificate, error) {
	if chainPEM == "" {
		return nil, fmt.Errorf("%w: intermediate signer requires 1-cert root chainPEM", ErrInvalidInput)
	}
	rootCert, err := ParseCertificatePEM([]byte(chainPEM))
	if err != nil {
		return nil, fmt.Errorf("%w: invalid intermediate chainPEM", ErrInvalidInput)
	}
	if !rootCert.BasicConstraintsValid || !rootCert.IsCA || rootCert.MaxPathLen != 1 {
		return nil, fmt.Errorf("%w: chainPEM must contain a root CA certificate", ErrInvalidIssuer)
	}
	if err := rootCert.CheckSignatureFrom(rootCert); err != nil {
		return nil, fmt.Errorf("%w: chainPEM root certificate is not self-signed", ErrInvalidIssuer)
	}
	if err := interCert.CheckSignatureFrom(rootCert); err != nil {
		return nil, fmt.Errorf("%w: intermediate certificate not signed by chainPEM root", ErrInvalidIssuer)
	}
	return rootCert, nil
}

// ToMaterial parses and validates r's certificate and private key without exposing key PEM on error.
func (r SignerRecord) ToMaterial(id string) (SignerMaterial, error) {
	if err := ValidateLabel(id); err != nil {
		return SignerMaterial{}, err
	}
	if err := validateSignerRole(r.Role); err != nil {
		return SignerMaterial{}, err
	}
	cert, err := ParseCertificatePEM([]byte(r.CertPEM))
	if err != nil {
		return SignerMaterial{}, err
	}
	key, err := ParsePrivateKeyPEM([]byte(r.KeyPEM))
	if err != nil {
		return SignerMaterial{}, err
	}
	if !publicKeysEqual(cert.PublicKey, key.Public()) {
		return SignerMaterial{}, ErrKeyMismatch
	}
	switch r.Role {
	case RoleRoot:
		if r.ChainPEM != "" {
			return SignerMaterial{}, fmt.Errorf("%w: root signer must not carry chainPEM", ErrInvalidInput)
		}
	case RoleIntermediate:
		if _, err := validateIntermediateChainPEM(cert, r.ChainPEM); err != nil {
			return SignerMaterial{}, err
		}
	}
	return SignerMaterial{
		ID:        id,
		Role:      r.Role,
		Cert:      cert,
		CertPEM:   r.CertPEM,
		ChainPEM:  r.ChainPEM,
		Key:       key,
		KeyPEM:    r.KeyPEM,
		NotBefore: cert.NotBefore.UTC(),
		NotAfter:  cert.NotAfter.UTC(),
	}, nil
}

// IssuedCert holds an issued leaf X.509-SVID, its 2-cert mTLS chain (leaf + intermediate),
// and its 3-cert bootstrap chain (leaf + intermediate + root) when the issuer carries ChainPEM.
type IssuedCert struct {
	SVID              ParsedSVID
	Cert              *x509.Certificate
	CertPEM           string
	ChainPEM          string
	BootstrapChainPEM string
	SerialHex         string
	NotBefore         time.Time
	NotAfter          time.Time
}

// SPKISHA256Hex returns the 64-character lowercase hex SHA-256 of cert's SubjectPublicKeyInfo,
// or "" if cert is nil or lacks raw SPKI bytes.
func SPKISHA256Hex(cert *x509.Certificate) string {
	if cert == nil || len(cert.RawSubjectPublicKeyInfo) == 0 {
		return ""
	}
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return hex.EncodeToString(sum[:])
}

// SPKIPin returns "sha256:<64hex>" for cert's SubjectPublicKeyInfo, or "" if unavailable.
func SPKIPin(cert *x509.Certificate) string {
	h := SPKISHA256Hex(cert)
	if h == "" {
		return ""
	}
	return spkiPinPrefix + h
}

// EncodeCertificatePEM encodes cert as a canonical CERTIFICATE PEM block.
func EncodeCertificatePEM(cert *x509.Certificate) (string, error) {
	if cert == nil || len(cert.Raw) == 0 {
		return "", fmt.Errorf("%w: nil or unmarshaled certificate", ErrInvalidPEM)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})), nil
}

// ParseCertificatePEM parses exactly one CERTIFICATE PEM block with no trailing content.
func ParseCertificatePEM(raw []byte) (*x509.Certificate, error) {
	if len(raw) == 0 || len(raw) > MaxPEMBytes {
		return nil, fmt.Errorf("%w: certificate PEM size out of bounds", ErrInvalidPEM)
	}
	block, rest := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 {
		return nil, fmt.Errorf("%w: expected CERTIFICATE block", ErrInvalidPEM)
	}
	if len(bytes.TrimSpace(rest)) != 0 {
		return nil, fmt.Errorf("%w: unexpected trailing data after CERTIFICATE block", ErrInvalidPEM)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidPEM, err)
	}
	return cert, nil
}

// ParseCertificatesPEM parses 1..4 CERTIFICATE PEM blocks with no trailing content.
func ParseCertificatesPEM(raw []byte) ([]*x509.Certificate, error) {
	if len(raw) == 0 || len(raw) > MaxPEMBytes {
		return nil, fmt.Errorf("%w: certificate chain PEM size out of bounds", ErrInvalidPEM)
	}
	var out []*x509.Certificate
	rest := bytes.TrimSpace(raw)
	for len(rest) > 0 {
		if len(out) >= maxChainLen {
			return nil, fmt.Errorf("%w: certificate chain exceeds %d entries", ErrInvalidPEM, maxChainLen)
		}
		block, next := pem.Decode(rest)
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 {
			return nil, fmt.Errorf("%w: expected CERTIFICATE block", ErrInvalidPEM)
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidPEM, err)
		}
		out = append(out, cert)
		rest = bytes.TrimSpace(next)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: empty certificate chain", ErrInvalidPEM)
	}
	return out, nil
}

// EncodePrivateKeyPEM encodes key as a PKCS #8 PRIVATE KEY PEM block without leaking key material on error.
func EncodePrivateKeyPEM(key crypto.Signer) (string, error) {
	if key == nil {
		return "", fmt.Errorf("%w: nil private key", ErrInvalidPEM)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", fmt.Errorf("%w: failed to marshal PKCS #8 private key", ErrInvalidPEM)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), nil
}

// ParsePrivateKeyPEM parses exactly one PKCS #8 PRIVATE KEY PEM block without leaking key material on error.
func ParsePrivateKeyPEM(raw []byte) (crypto.Signer, error) {
	if len(raw) == 0 || len(raw) > MaxPEMBytes {
		return nil, fmt.Errorf("%w: private key PEM size out of bounds", ErrInvalidPEM)
	}
	block, rest := pem.Decode(raw)
	if block == nil || block.Type != "PRIVATE KEY" || len(block.Headers) != 0 {
		return nil, fmt.Errorf("%w: expected PKCS #8 PRIVATE KEY block", ErrInvalidPEM)
	}
	if len(bytes.TrimSpace(rest)) != 0 {
		return nil, fmt.Errorf("%w: unexpected trailing data after PRIVATE KEY block", ErrInvalidPEM)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid PKCS #8 private key", ErrInvalidPEM)
	}
	signer, ok := parsed.(crypto.Signer)
	if !ok {
		return nil, ErrUnsupportedKey
	}
	if err := validatePublicKey(signer.Public()); err != nil {
		return nil, err
	}
	return signer, nil
}

func publicKeysEqual(a, b crypto.PublicKey) bool {
	eq, ok := a.(interface{ Equal(crypto.PublicKey) bool })
	if !ok {
		return false
	}
	return eq.Equal(b)
}

func validatePublicKey(pub crypto.PublicKey) error {
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		if k == nil {
			return ErrUnsupportedKey
		}
		switch k.Curve {
		case elliptic.P256(), elliptic.P384():
			return nil
		default:
			return fmt.Errorf("%w: unsupported ECDSA curve", ErrUnsupportedKey)
		}
	case ed25519.PublicKey:
		if len(k) != ed25519.PublicKeySize {
			return fmt.Errorf("%w: invalid Ed25519 public key length", ErrUnsupportedKey)
		}
		return nil
	case *rsa.PublicKey:
		if k == nil || k.N == nil {
			return ErrUnsupportedKey
		}
		bits := k.N.BitLen()
		if bits < minRSABits {
			return fmt.Errorf("%w: RSA key size %d below minimum %d", ErrWeakKey, bits, minRSABits)
		}
		if bits > maxRSABits {
			return fmt.Errorf("%w: RSA key size %d exceeds maximum %d", ErrUnsupportedKey, bits, maxRSABits)
		}
		return nil
	default:
		return ErrUnsupportedKey
	}
}

func validateSignatureAlgorithm(alg x509.SignatureAlgorithm) error {
	switch alg {
	case x509.ECDSAWithSHA256,
		x509.ECDSAWithSHA384,
		x509.ECDSAWithSHA512,
		x509.PureEd25519,
		x509.SHA256WithRSA,
		x509.SHA384WithRSA,
		x509.SHA512WithRSA,
		x509.SHA256WithRSAPSS,
		x509.SHA384WithRSAPSS,
		x509.SHA512WithRSAPSS:
		return nil
	default:
		return fmt.Errorf("%w: %s", ErrWeakSignature, alg)
	}
}

func signatureAlgorithmForSigner(signer crypto.Signer) (x509.SignatureAlgorithm, error) {
	switch k := signer.Public().(type) {
	case *ecdsa.PublicKey:
		switch k.Curve {
		case elliptic.P256():
			return x509.ECDSAWithSHA256, nil
		case elliptic.P384():
			return x509.ECDSAWithSHA384, nil
		default:
			return x509.UnknownSignatureAlgorithm, ErrUnsupportedKey
		}
	case ed25519.PublicKey:
		return x509.PureEd25519, nil
	case *rsa.PublicKey:
		if err := validatePublicKey(k); err != nil {
			return x509.UnknownSignatureAlgorithm, err
		}
		return x509.SHA256WithRSA, nil
	default:
		return x509.UnknownSignatureAlgorithm, ErrUnsupportedKey
	}
}

func randomSerial(rng sim.Rand) (*big.Int, string) {
	var buf [16]byte
	for {
		rng.Fill(buf[:])
		var nonzero byte
		for _, b := range buf {
			nonzero |= b
		}
		if nonzero != 0 {
			sn := new(big.Int).SetBytes(buf[:])
			return sn, hex.EncodeToString(sn.Bytes())
		}
	}
}

func skiFromPublicKey(pub crypto.PublicKey) ([]byte, error) {
	spki, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(spki)
	out := make([]byte, 20)
	copy(out, sum[:20])
	return out, nil
}

func validateSerialNumber(sn *big.Int) error {
	if sn == nil || sn.Sign() <= 0 || len(sn.Bytes()) > 20 {
		return fmt.Errorf("%w: certificate serial must be positive and at most 20 octets", ErrInvalidInput)
	}
	return nil
}

// FormatSerialHex encodes a positive X.509 certificate serial number as canonical lowercase hex.
func FormatSerialHex(sn *big.Int) (string, error) {
	if err := validateSerialNumber(sn); err != nil {
		return "", err
	}
	return hex.EncodeToString(sn.Bytes()), nil
}

// CertSerialHex returns the canonical lowercase hex serial number of cert.
func CertSerialHex(cert *x509.Certificate) (string, error) {
	if cert == nil {
		return "", fmt.Errorf("%w: nil certificate", ErrInvalidInput)
	}
	return FormatSerialHex(cert.SerialNumber)
}

func validateDNSName(s string) error {
	if len(s) < 1 || len(s) > 253 {
		return fmt.Errorf("%w: invalid DNS name length %d", ErrInvalidInput, len(s))
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return fmt.Errorf("%w: DNS name must not be an IP literal %q", ErrInvalidInput, s)
	}
	parts := strings.Split(s, ".")
	for _, p := range parts {
		if err := ValidateLabel(p); err != nil {
			return fmt.Errorf("%w: invalid DNS name %q", ErrInvalidInput, s)
		}
	}
	return nil
}

func buildSANExtension(critical bool, uri string, dnsNames []string, ips []netip.Addr) (pkix.Extension, error) {
	entries := make([]asn1.RawValue, 0, 1+len(dnsNames)+len(ips))
	entries = append(entries, asn1.RawValue{
		Tag:   6,
		Class: asn1.ClassContextSpecific,
		Bytes: []byte(uri),
	})
	for _, d := range dnsNames {
		entries = append(entries, asn1.RawValue{
			Tag:   2,
			Class: asn1.ClassContextSpecific,
			Bytes: []byte(d),
		})
	}
	for _, addr := range ips {
		entries = append(entries, asn1.RawValue{
			Tag:   7,
			Class: asn1.ClassContextSpecific,
			Bytes: addr.Unmap().AsSlice(),
		})
	}
	raw, err := asn1.Marshal(entries)
	if err != nil {
		return pkix.Extension{}, fmt.Errorf("%w: marshal SAN: %v", ErrInvalidSAN, err)
	}
	return pkix.Extension{
		Id:       oidExtensionSubjectAltName,
		Critical: critical,
		Value:    raw,
	}, nil
}

type parsedSAN struct {
	uris   []string
	dns    []string
	ips    []netip.Addr
	others int
}

func isPrintableIA5(b []byte) bool {
	for _, c := range b {
		if c < 0x20 || c >= 0x7f {
			return false
		}
	}
	return true
}

func parseSANExtension(val []byte) (parsedSAN, error) {
	var seq asn1.RawValue
	rest, err := asn1.Unmarshal(val, &seq)
	if err != nil || len(rest) != 0 || seq.Class != asn1.ClassUniversal || seq.Tag != asn1.TagSequence || !seq.IsCompound {
		return parsedSAN{}, fmt.Errorf("%w: malformed GeneralNames sequence", ErrInvalidSAN)
	}
	var out parsedSAN
	inner := seq.Bytes
	for len(inner) > 0 {
		var elem asn1.RawValue
		inner, err = asn1.Unmarshal(inner, &elem)
		if err != nil || elem.Class != asn1.ClassContextSpecific {
			return parsedSAN{}, fmt.Errorf("%w: malformed GeneralName entry", ErrInvalidSAN)
		}
		switch elem.Tag {
		case 6:
			if elem.IsCompound || !isPrintableIA5(elem.Bytes) {
				return parsedSAN{}, fmt.Errorf("%w: invalid URI IA5String", ErrInvalidSAN)
			}
			out.uris = append(out.uris, string(elem.Bytes))
		case 2:
			if elem.IsCompound || !isPrintableIA5(elem.Bytes) || len(elem.Bytes) == 0 {
				return parsedSAN{}, fmt.Errorf("%w: invalid DNS IA5String", ErrInvalidSAN)
			}
			out.dns = append(out.dns, string(elem.Bytes))
		case 7:
			if elem.IsCompound {
				return parsedSAN{}, fmt.Errorf("%w: invalid IP OCTET STRING", ErrInvalidSAN)
			}
			addr, ok := netip.AddrFromSlice(elem.Bytes)
			if !ok {
				return parsedSAN{}, fmt.Errorf("%w: invalid IP SAN length %d", ErrInvalidSAN, len(elem.Bytes))
			}
			if addr.Is4In6() {
				return parsedSAN{}, fmt.Errorf("%w: IPv4-mapped IPv6 SAN is not allowed", ErrInvalidSAN)
			}
			out.ips = append(out.ips, addr)
		default:
			out.others++
		}
	}
	if len(out.uris)+len(out.dns)+len(out.ips)+out.others == 0 {
		return parsedSAN{}, fmt.Errorf("%w: empty GeneralNames", ErrInvalidSAN)
	}
	return out, nil
}

func findSingleExtension(exts []pkix.Extension, oid asn1.ObjectIdentifier) (pkix.Extension, bool, error) {
	var found pkix.Extension
	count := 0
	for _, ext := range exts {
		if ext.Id.Equal(oid) {
			found = ext
			count++
		}
	}
	if count == 0 {
		return pkix.Extension{}, false, nil
	}
	if count > 1 {
		return pkix.Extension{}, false, fmt.Errorf("duplicate extension %s", oid)
	}
	return found, true, nil
}

func validateBasicConstraintsExt(cert *x509.Certificate, expectCA bool, wantPathLen int) error {
	ext, ok, err := findSingleExtension(cert.Extensions, oidExtensionBasicConstraints)
	if err != nil || !ok {
		return fmt.Errorf("%w: missing or duplicate BasicConstraints", ErrInvalidBasicConstraints)
	}
	if !ext.Critical {
		return fmt.Errorf("%w: BasicConstraints must be critical", ErrInvalidBasicConstraints)
	}
	var seq asn1.RawValue
	rest, err := asn1.Unmarshal(ext.Value, &seq)
	if err != nil || len(rest) != 0 || seq.Class != asn1.ClassUniversal || seq.Tag != asn1.TagSequence || !seq.IsCompound {
		return fmt.Errorf("%w: malformed BasicConstraints DER", ErrInvalidBasicConstraints)
	}
	if !expectCA {
		if !cert.BasicConstraintsValid || cert.IsCA || cert.MaxPathLen != -1 || cert.MaxPathLenZero {
			return fmt.Errorf("%w: leaf must have cA=false with no pathLenConstraint", ErrInvalidBasicConstraints)
		}
		if len(seq.Bytes) > 0 {
			var caFlag bool
			rem, err := asn1.Unmarshal(seq.Bytes, &caFlag)
			if err != nil || len(rem) != 0 || caFlag {
				return fmt.Errorf("%w: leaf BasicConstraints must not carry cA=true or pathLenConstraint", ErrInvalidBasicConstraints)
			}
		}
		return nil
	}
	if !cert.BasicConstraintsValid || !cert.IsCA {
		return fmt.Errorf("%w: CA certificate must have cA=true", ErrInvalidBasicConstraints)
	}
	var caFlag bool
	rem, err := asn1.Unmarshal(seq.Bytes, &caFlag)
	if err != nil || !caFlag || len(rem) == 0 {
		return fmt.Errorf("%w: CA certificate must set cA=true and explicit pathLenConstraint", ErrInvalidBasicConstraints)
	}
	var pathLen int
	rem, err = asn1.Unmarshal(rem, &pathLen)
	if err != nil || len(rem) != 0 || pathLen != wantPathLen {
		return fmt.Errorf("%w: expected pathLenConstraint=%d", ErrInvalidBasicConstraints, wantPathLen)
	}
	return nil
}

func validateKeyUsageExt(cert *x509.Certificate, wantBit int, wantKU x509.KeyUsage) error {
	ext, ok, err := findSingleExtension(cert.Extensions, oidExtensionKeyUsage)
	if err != nil || !ok {
		return fmt.Errorf("%w: missing or duplicate KeyUsage", ErrInvalidKeyUsage)
	}
	if !ext.Critical {
		return fmt.Errorf("%w: KeyUsage must be critical", ErrInvalidKeyUsage)
	}
	if cert.KeyUsage != wantKU {
		return fmt.Errorf("%w: unexpected KeyUsage bits", ErrInvalidKeyUsage)
	}
	var bs asn1.BitString
	rest, err := asn1.Unmarshal(ext.Value, &bs)
	if err != nil || len(rest) != 0 || bs.BitLength <= wantBit {
		return fmt.Errorf("%w: malformed KeyUsage bit string", ErrInvalidKeyUsage)
	}
	for i := range bs.BitLength {
		bit := bs.At(i)
		if (i == wantBit && bit != 1) || (i != wantBit && bit != 0) {
			return fmt.Errorf("%w: disallowed KeyUsage bit %d", ErrInvalidKeyUsage, i)
		}
	}
	return nil
}

func validateCAProfile(cert *x509.Certificate, expectedTD identity.TrustDomain, wantPathLen int) error {
	if cert == nil {
		return fmt.Errorf("%w: nil CA certificate", ErrInvalidIssuer)
	}
	if cert.Version != 3 {
		return ErrInvalidX509Version
	}
	if err := validateSerialNumber(cert.SerialNumber); err != nil {
		return err
	}
	if len(cert.UnhandledCriticalExtensions) != 0 {
		return fmt.Errorf("%w: unhandled critical extension in CA", ErrInvalidIssuer)
	}
	if err := validateSignatureAlgorithm(cert.SignatureAlgorithm); err != nil {
		return err
	}
	if err := validatePublicKey(cert.PublicKey); err != nil {
		return err
	}
	if err := validateBasicConstraintsExt(cert, true, wantPathLen); err != nil {
		return err
	}
	// RFC 5280 keyCertSign is bit 5.
	if err := validateKeyUsageExt(cert, 5, x509.KeyUsageCertSign); err != nil {
		return err
	}
	if len(cert.ExtKeyUsage) != 0 || len(cert.UnknownExtKeyUsage) != 0 {
		return fmt.Errorf("%w: CA certificate must not carry ExtKeyUsage", ErrInvalidExtKeyUsage)
	}
	ext, ok, err := findSingleExtension(cert.Extensions, oidExtensionSubjectAltName)
	if err != nil || !ok {
		return fmt.Errorf("%w: CA certificate missing SAN extension", ErrInvalidSAN)
	}
	if isEmptyDERSequence(cert.RawSubject) && !ext.Critical {
		return ErrNonCriticalSAN
	}
	san, err := parseSANExtension(ext.Value)
	if err != nil {
		return err
	}
	if len(san.uris) != 1 || len(san.dns) != 0 || len(san.ips) != 0 || san.others != 0 {
		return fmt.Errorf("%w: CA SAN must contain strictly one URI SAN and no other entries", ErrInvalidSAN)
	}
	if err := ParseTrustDomainURI(san.uris[0], expectedTD); err != nil {
		return err
	}
	if !cert.NotAfter.After(cert.NotBefore) {
		return fmt.Errorf("%w: CA certificate has non-positive lifetime", ErrInvalidTTL)
	}
	return nil
}

func isEmptyDERSequence(raw []byte) bool {
	return len(raw) == 2 && raw[0] == 0x30 && raw[1] == 0x00
}

func validateLeafProfile(leaf *x509.Certificate, expectedTD identity.TrustDomain) (ParsedSVID, error) {
	if leaf == nil {
		return ParsedSVID{}, fmt.Errorf("%w: nil leaf certificate", ErrInvalidInput)
	}
	if leaf.Version != 3 {
		return ParsedSVID{}, ErrInvalidX509Version
	}
	if err := validateSerialNumber(leaf.SerialNumber); err != nil {
		return ParsedSVID{}, err
	}
	if len(leaf.UnhandledCriticalExtensions) != 0 {
		return ParsedSVID{}, fmt.Errorf("%w: unhandled critical extension in leaf", ErrUntrustedChain)
	}
	if err := validateSignatureAlgorithm(leaf.SignatureAlgorithm); err != nil {
		return ParsedSVID{}, err
	}
	if err := validatePublicKey(leaf.PublicKey); err != nil {
		return ParsedSVID{}, err
	}
	if !isEmptyDERSequence(leaf.RawSubject) {
		return ParsedSVID{}, ErrNonEmptySubject
	}
	if err := validateBasicConstraintsExt(leaf, false, -1); err != nil {
		return ParsedSVID{}, err
	}
	// RFC 5280 digitalSignature is bit 0.
	if err := validateKeyUsageExt(leaf, 0, x509.KeyUsageDigitalSignature); err != nil {
		return ParsedSVID{}, err
	}
	if _, ok, err := findSingleExtension(leaf.Extensions, oidExtensionExtKeyUsage); err != nil || !ok {
		return ParsedSVID{}, fmt.Errorf("%w: missing or duplicate ExtKeyUsage", ErrInvalidExtKeyUsage)
	}
	var hasServer, hasClient bool
	for _, u := range leaf.ExtKeyUsage {
		switch u {
		case x509.ExtKeyUsageServerAuth:
			hasServer = true
		case x509.ExtKeyUsageClientAuth:
			hasClient = true
		}
	}
	if !hasServer || !hasClient || len(leaf.ExtKeyUsage) != 2 || len(leaf.UnknownExtKeyUsage) != 0 {
		return ParsedSVID{}, fmt.Errorf("%w: leaf must carry both serverAuth and clientAuth only", ErrInvalidExtKeyUsage)
	}
	ext, ok, err := findSingleExtension(leaf.Extensions, oidExtensionSubjectAltName)
	if err != nil || !ok {
		return ParsedSVID{}, fmt.Errorf("%w: missing or duplicate SAN extension", ErrInvalidSAN)
	}
	if !ext.Critical {
		return ParsedSVID{}, ErrNonCriticalSAN
	}
	san, err := parseSANExtension(ext.Value)
	if err != nil {
		return ParsedSVID{}, err
	}
	if len(san.uris) != 1 || san.others != 0 {
		return ParsedSVID{}, fmt.Errorf("%w: leaf must contain strictly one URI SAN", ErrInvalidSAN)
	}
	parsed, err := ParseSVID(san.uris[0], expectedTD)
	if err != nil {
		return ParsedSVID{}, err
	}
	if (len(san.dns) > 0 || len(san.ips) > 0) && !parsed.AllowsServerSANs() {
		return ParsedSVID{}, ErrServerSANNotAllowed
	}
	for _, d := range san.dns {
		if err := validateDNSName(d); err != nil {
			return ParsedSVID{}, fmt.Errorf("%w: invalid DNS SAN", ErrInvalidSAN)
		}
	}
	if !leaf.NotAfter.After(leaf.NotBefore) {
		return ParsedSVID{}, fmt.Errorf("%w: leaf has non-positive lifetime", ErrInvalidTTL)
	}
	_, classMax := TTLPolicy(parsed.Kind)
	if classMax <= 0 || classMax > MaxLeafTTL {
		return ParsedSVID{}, ErrInvalidTTL
	}
	if leaf.NotAfter.Sub(leaf.NotBefore) > classMax+ClockSkewGrace {
		return ParsedSVID{}, fmt.Errorf("%w: leaf lifetime exceeds class max %s plus skew grace", ErrInvalidTTL, classMax)
	}
	return parsed, nil
}

// GenerateRootCA creates a self-signed ECDSA P-384 / SHA-384 Root CA certificate and PKCS #8 private key.
func GenerateRootCA(id string, td identity.TrustDomain, now time.Time, rng sim.Rand) (SignerMaterial, error) {
	if err := ValidateLabel(id); err != nil {
		return SignerMaterial{}, fmt.Errorf("%w: invalid root CA id", ErrInvalidInput)
	}
	tdURI, err := TrustDomainURI(td)
	if err != nil {
		return SignerMaterial{}, err
	}
	if err := validateTimestamp(now); err != nil {
		return SignerMaterial{}, err
	}
	rng = defaultRand(rng)
	reader := sim.RandReader(rng)

	key, err := ecdsa.GenerateKey(elliptic.P384(), reader)
	if err != nil {
		return SignerMaterial{}, fmt.Errorf("ca: generate root key: %w", err)
	}
	ski, err := skiFromPublicKey(key.Public())
	if err != nil {
		return SignerMaterial{}, err
	}
	// RFC 5280 section 4.2.1.6: non-empty Subject CA marks SAN non-critical.
	sanExt, err := buildSANExtension(false, tdURI, nil, nil)
	if err != nil {
		return SignerMaterial{}, err
	}
	serial, _ := randomSerial(rng)
	base := now.UTC().Truncate(time.Second)
	notBefore := base.Add(-ClockSkewGrace)
	notAfter := base.Add(RootCATTL)
	if err := validateTimestamp(notAfter); err != nil {
		return SignerMaterial{}, err
	}

	tmpl := &x509.Certificate{
		Version:               3,
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "nayutar-root-" + id},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		SignatureAlgorithm:    x509.ECDSAWithSHA384,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            1,
		SubjectKeyId:          ski,
		ExtraExtensions:       []pkix.Extension{sanExt},
	}
	der, err := x509.CreateCertificate(reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return SignerMaterial{}, fmt.Errorf("ca: create root certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return SignerMaterial{}, fmt.Errorf("ca: parse generated root certificate: %w", err)
	}
	certPEM, err := EncodeCertificatePEM(cert)
	if err != nil {
		return SignerMaterial{}, err
	}
	keyPEM, err := EncodePrivateKeyPEM(key)
	if err != nil {
		return SignerMaterial{}, err
	}
	return SignerMaterial{
		ID:        id,
		Role:      RoleRoot,
		Cert:      cert,
		CertPEM:   certPEM,
		Key:       key,
		KeyPEM:    keyPEM,
		NotBefore: cert.NotBefore.UTC(),
		NotAfter:  cert.NotAfter.UTC(),
	}, nil
}

// GenerateIntermediateCA creates an ECDSA P-256 intermediate issuing CA signed by root.
func GenerateIntermediateCA(id string, td identity.TrustDomain, root SignerMaterial, now time.Time, rng sim.Rand) (SignerMaterial, error) {
	if err := ValidateLabel(id); err != nil {
		return SignerMaterial{}, fmt.Errorf("%w: invalid intermediate CA id", ErrInvalidInput)
	}
	tdURI, err := TrustDomainURI(td)
	if err != nil {
		return SignerMaterial{}, err
	}
	if err := validateTimestamp(now); err != nil {
		return SignerMaterial{}, err
	}
	if root.Role != "" && root.Role != RoleRoot {
		return SignerMaterial{}, fmt.Errorf("%w: issuer role must be root", ErrInvalidIssuer)
	}
	if root.Cert == nil || root.Key == nil {
		return SignerMaterial{}, fmt.Errorf("%w: root certificate and key required", ErrInvalidIssuer)
	}
	if err := validateCAProfile(root.Cert, td, 1); err != nil {
		return SignerMaterial{}, fmt.Errorf("%w: %v", ErrInvalidIssuer, err)
	}
	if !publicKeysEqual(root.Cert.PublicKey, root.Key.Public()) {
		return SignerMaterial{}, ErrKeyMismatch
	}
	base := now.UTC().Truncate(time.Second)
	if base.Before(root.Cert.NotBefore) || !base.Before(root.Cert.NotAfter) {
		return SignerMaterial{}, ErrIssuerExpired
	}
	rootSigAlg, err := signatureAlgorithmForSigner(root.Key)
	if err != nil {
		return SignerMaterial{}, err
	}

	rng = defaultRand(rng)
	reader := sim.RandReader(rng)

	key, err := ecdsa.GenerateKey(elliptic.P256(), reader)
	if err != nil {
		return SignerMaterial{}, fmt.Errorf("ca: generate intermediate key: %w", err)
	}
	ski, err := skiFromPublicKey(key.Public())
	if err != nil {
		return SignerMaterial{}, err
	}
	// RFC 5280 section 4.2.1.6: non-empty Subject CA marks SAN non-critical.
	sanExt, err := buildSANExtension(false, tdURI, nil, nil)
	if err != nil {
		return SignerMaterial{}, err
	}
	serial, _ := randomSerial(rng)
	notBefore := base.Add(-ClockSkewGrace)
	notAfter := base.Add(IntermediateTTL)
	if notAfter.After(root.Cert.NotAfter) {
		notAfter = root.Cert.NotAfter.UTC()
	}
	if !notAfter.After(base) {
		return SignerMaterial{}, ErrIssuerExpired
	}

	tmpl := &x509.Certificate{
		Version:               3,
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "nayutar-intermediate-" + id},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		SignatureAlgorithm:    rootSigAlg,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		SubjectKeyId:          ski,
		AuthorityKeyId:        root.Cert.SubjectKeyId,
		ExtraExtensions:       []pkix.Extension{sanExt},
	}
	der, err := x509.CreateCertificate(reader, tmpl, root.Cert, key.Public(), root.Key)
	if err != nil {
		return SignerMaterial{}, fmt.Errorf("ca: create intermediate certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return SignerMaterial{}, fmt.Errorf("ca: parse generated intermediate certificate: %w", err)
	}
	certPEM, err := EncodeCertificatePEM(cert)
	if err != nil {
		return SignerMaterial{}, err
	}
	rootPEM := root.CertPEM
	if rootPEM == "" {
		rootPEM, err = EncodeCertificatePEM(root.Cert)
		if err != nil {
			return SignerMaterial{}, err
		}
	}
	keyPEM, err := EncodePrivateKeyPEM(key)
	if err != nil {
		return SignerMaterial{}, err
	}
	return SignerMaterial{
		ID:        id,
		Role:      RoleIntermediate,
		Cert:      cert,
		CertPEM:   certPEM,
		ChainPEM:  rootPEM,
		Key:       key,
		KeyPEM:    keyPEM,
		NotBefore: cert.NotBefore.UTC(),
		NotAfter:  cert.NotAfter.UTC(),
	}, nil
}

// CreateCSR generates a canonical PKCS #10 PEM CSR for svid with an empty Subject and single URI SAN.
func CreateCSR(svid ParsedSVID, key crypto.Signer, rng sim.Rand) ([]byte, error) {
	if svid.IsZero() {
		return nil, ErrInvalidSPIFFEID
	}
	if _, err := ParseSVID(svid.String(), svid.TrustDomain); err != nil {
		return nil, err
	}
	if key == nil {
		return nil, fmt.Errorf("%w: nil signer key", ErrInvalidInput)
	}
	sigAlg, err := signatureAlgorithmForSigner(key)
	if err != nil {
		return nil, err
	}
	sanExt, err := buildSANExtension(true, svid.String(), nil, nil)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.CertificateRequest{
		SignatureAlgorithm: sigAlg,
		ExtraExtensions:    []pkix.Extension{sanExt},
	}
	der, err := x509.CreateCertificateRequest(sim.RandReader(rng), tmpl, key)
	if err != nil {
		return nil, fmt.Errorf("ca: create CSR: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}), nil
}

// VerifyCSR validates a PKCS #10 PEM CSR's proof-of-possession signature, key strength,
// and single canonical SPIFFE URI SAN under expectedTD. All other CSR fields and extensions
// are ignored so IssueLeafFromCSR can strip them unconditionally.
func VerifyCSR(csrPEM []byte, expectedTD identity.TrustDomain) (*x509.CertificateRequest, ParsedSVID, error) {
	if err := validateExpectedTD(expectedTD); err != nil {
		return nil, ParsedSVID{}, err
	}
	if len(csrPEM) == 0 || len(csrPEM) > MaxPEMBytes {
		return nil, ParsedSVID{}, fmt.Errorf("%w: CSR PEM size out of bounds", ErrInvalidCSR)
	}
	block, rest := pem.Decode(csrPEM)
	if block == nil || block.Type != "CERTIFICATE REQUEST" || len(block.Headers) != 0 {
		return nil, ParsedSVID{}, fmt.Errorf("%w: expected CERTIFICATE REQUEST block", ErrInvalidCSR)
	}
	if len(bytes.TrimSpace(rest)) != 0 {
		return nil, ParsedSVID{}, fmt.Errorf("%w: unexpected trailing data after CSR block", ErrInvalidCSR)
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, ParsedSVID{}, fmt.Errorf("%w: %v", ErrInvalidCSR, err)
	}
	if err := validateSignatureAlgorithm(csr.SignatureAlgorithm); err != nil {
		return nil, ParsedSVID{}, err
	}
	if err := validatePublicKey(csr.PublicKey); err != nil {
		return nil, ParsedSVID{}, err
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, ParsedSVID{}, fmt.Errorf("%w: signature verification failed", ErrInvalidCSR)
	}
	ext, ok, err := findSingleExtension(csr.Extensions, oidExtensionSubjectAltName)
	if err != nil || !ok {
		return nil, ParsedSVID{}, fmt.Errorf("%w: missing or duplicate SAN extension", ErrInvalidSAN)
	}
	san, err := parseSANExtension(ext.Value)
	if err != nil {
		return nil, ParsedSVID{}, err
	}
	if len(san.uris) != 1 {
		return nil, ParsedSVID{}, fmt.Errorf("%w: CSR must contain strictly one URI SAN", ErrInvalidSAN)
	}
	parsed, err := ParseSVID(san.uris[0], expectedTD)
	if err != nil {
		return nil, ParsedSVID{}, err
	}
	return csr, parsed, nil
}

// IssueLeafFromCSR verifies csrPEM and issues an X.509-SVID signed by the intermediate issuer.
// All CSR Subject fields, DNS/IP SANs, BasicConstraints, KeyUsage, ExtKeyUsage, and extra extensions
// are unconditionally stripped; only csr.PublicKey and the single verified URI SAN are kept.
func IssueLeafFromCSR(
	csrPEM []byte,
	expectedTD identity.TrustDomain,
	issuer SignerMaterial,
	ttl time.Duration,
	allowedDNS []string,
	allowedIPs []netip.Addr,
	now time.Time,
	rng sim.Rand,
) (IssuedCert, error) {
	if err := validateTimestamp(now); err != nil {
		return IssuedCert{}, err
	}
	if issuer.Role != "" && issuer.Role != RoleIntermediate {
		return IssuedCert{}, fmt.Errorf("%w: leaf SVIDs must be signed by an intermediate CA", ErrInvalidIssuer)
	}
	if issuer.Cert == nil || issuer.Key == nil {
		return IssuedCert{}, fmt.Errorf("%w: intermediate certificate and key required", ErrInvalidIssuer)
	}
	if err := validateCAProfile(issuer.Cert, expectedTD, 0); err != nil {
		return IssuedCert{}, fmt.Errorf("%w: %v", ErrInvalidIssuer, err)
	}
	if !publicKeysEqual(issuer.Cert.PublicKey, issuer.Key.Public()) {
		return IssuedCert{}, ErrKeyMismatch
	}
	base := now.UTC().Truncate(time.Second)
	if base.Before(issuer.Cert.NotBefore) || !base.Before(issuer.Cert.NotAfter) {
		return IssuedCert{}, ErrIssuerExpired
	}
	issuerSigAlg, err := signatureAlgorithmForSigner(issuer.Key)
	if err != nil {
		return IssuedCert{}, err
	}

	csr, parsed, err := VerifyCSR(csrPEM, expectedTD)
	if err != nil {
		return IssuedCert{}, err
	}

	defaultTTL, maxTTL := TTLPolicy(parsed.Kind)
	if ttl == 0 {
		ttl = defaultTTL
	}
	if ttl < MinLeafTTL || ttl > maxTTL {
		return IssuedCert{}, fmt.Errorf("%w: TTL %s outside [%s, %s] for kind %s", ErrInvalidTTL, ttl, MinLeafTTL, maxTTL, parsed.Kind)
	}

	if (len(allowedDNS) > 0 || len(allowedIPs) > 0) && !parsed.AllowsServerSANs() {
		return IssuedCert{}, ErrServerSANNotAllowed
	}
	cleanDNS := make([]string, 0, len(allowedDNS))
	seenDNS := make(map[string]struct{}, len(allowedDNS))
	for _, d := range allowedDNS {
		if err := validateDNSName(d); err != nil {
			return IssuedCert{}, err
		}
		if _, dup := seenDNS[d]; dup {
			return IssuedCert{}, fmt.Errorf("%w: duplicate allowed DNS %q", ErrInvalidInput, d)
		}
		seenDNS[d] = struct{}{}
		cleanDNS = append(cleanDNS, d)
	}
	cleanIPs := make([]netip.Addr, 0, len(allowedIPs))
	seenIPs := make(map[netip.Addr]struct{}, len(allowedIPs))
	for _, addr := range allowedIPs {
		if !addr.IsValid() || addr.Zone() != "" {
			return IssuedCert{}, fmt.Errorf("%w: invalid allowed IP address", ErrInvalidInput)
		}
		u := addr.Unmap()
		if _, dup := seenIPs[u]; dup {
			return IssuedCert{}, fmt.Errorf("%w: duplicate allowed IP %s", ErrInvalidInput, u)
		}
		seenIPs[u] = struct{}{}
		cleanIPs = append(cleanIPs, u)
	}

	notBefore := base.Add(-ClockSkewGrace)
	notAfter := base.Add(ttl.Truncate(time.Second))
	if notAfter.After(issuer.Cert.NotAfter) {
		notAfter = issuer.Cert.NotAfter.UTC()
	}
	if !notAfter.After(base) || !notAfter.After(notBefore) {
		return IssuedCert{}, ErrIssuerExpired
	}

	sanExt, err := buildSANExtension(true, parsed.String(), cleanDNS, cleanIPs)
	if err != nil {
		return IssuedCert{}, err
	}
	var rootPEM string
	if issuer.ChainPEM != "" {
		rootCert, err := validateIntermediateChainPEM(issuer.Cert, issuer.ChainPEM)
		if err != nil {
			return IssuedCert{}, fmt.Errorf("%w: %v", ErrInvalidIssuer, err)
		}
		if err := validateCAProfile(rootCert, expectedTD, 1); err != nil {
			return IssuedCert{}, fmt.Errorf("%w: %v", ErrInvalidIssuer, err)
		}
		rootPEM, err = EncodeCertificatePEM(rootCert)
		if err != nil {
			return IssuedCert{}, err
		}
	}
	rng = defaultRand(rng)
	serial, serialHex := randomSerial(rng)

	tmpl := &x509.Certificate{
		Version:               3,
		SerialNumber:          serial,
		Subject:               pkix.Name{},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		SignatureAlgorithm:    issuerSigAlg,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
		AuthorityKeyId:        issuer.Cert.SubjectKeyId,
		ExtraExtensions:       []pkix.Extension{sanExt},
	}
	der, err := x509.CreateCertificate(sim.RandReader(rng), tmpl, issuer.Cert, csr.PublicKey, issuer.Key)
	if err != nil {
		return IssuedCert{}, fmt.Errorf("ca: create leaf certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return IssuedCert{}, fmt.Errorf("ca: parse generated leaf certificate: %w", err)
	}
	certPEM, err := EncodeCertificatePEM(cert)
	if err != nil {
		return IssuedCert{}, err
	}
	issuerPEM, err := EncodeCertificatePEM(issuer.Cert)
	if err != nil {
		return IssuedCert{}, err
	}
	var bootstrapChainPEM string
	if rootPEM != "" {
		bootstrapChainPEM = certPEM + issuerPEM + rootPEM
	}
	return IssuedCert{
		SVID:              parsed,
		Cert:              cert,
		CertPEM:           certPEM,
		ChainPEM:          certPEM + issuerPEM,
		BootstrapChainPEM: bootstrapChainPEM,
		SerialHex:         serialHex,
		NotBefore:         cert.NotBefore.UTC(),
		NotAfter:          cert.NotAfter.UTC(),
	}, nil
}

func matchesAllowedSPKI(spkiHex string, allowlist []string) bool {
	if !isLowerHexLen(spkiHex, sha256.Size*2, sha256.Size*2) {
		return false
	}
	got := []byte(spkiHex)
	matched := 0
	for _, allowed := range allowlist {
		if len(allowed) == len(got) && subtle.ConstantTimeCompare(got, []byte(allowed)) == 1 {
			matched = 1
		}
	}
	return matched == 1
}

// VerifyX509SVID strictly verifies a leaf X.509-SVID certificate chain against roots
// and the activeIntermediates SPKI SHA-256 allowlist at now.
func VerifyX509SVID(chain []*x509.Certificate, roots []*x509.Certificate, allowedIntermediateSPKIs []string, expectedTD identity.TrustDomain, now time.Time) (ParsedSVID, error) {
	return verifyX509SVID(chain, roots, allowedIntermediateSPKIs, true, expectedTD, now)
}

// VerifyX509SVIDWithBundle verifies chain against bundle's roots and activeIntermediates allowlist.
func VerifyX509SVIDWithBundle(chain []*x509.Certificate, bundle BundleRecord, expectedTD identity.TrustDomain, now time.Time) (ParsedSVID, error) {
	if err := validateExpectedTD(expectedTD); err != nil {
		return ParsedSVID{}, err
	}
	if err := validateExpectedTD(bundle.TrustDomain); err != nil {
		return ParsedSVID{}, err
	}
	if bundle.TrustDomain.String() != expectedTD.String() {
		return ParsedSVID{}, fmt.Errorf("%w: bundle trust domain %q does not match %q", ErrForeignTrustDomain, bundle.TrustDomain, expectedTD)
	}
	roots, err := bundle.RootCerts()
	if err != nil {
		return ParsedSVID{}, err
	}
	allowed, err := bundle.ActiveIntermediateSPKIs()
	if err != nil {
		return ParsedSVID{}, err
	}
	return VerifyX509SVID(chain, roots, allowed, expectedTD, now)
}

func verifyX509SVID(chain []*x509.Certificate, roots []*x509.Certificate, allowedIntermediateSPKIs []string, enforceIntermediates bool, expectedTD identity.TrustDomain, now time.Time) (ParsedSVID, error) {
	if err := validateExpectedTD(expectedTD); err != nil {
		return ParsedSVID{}, err
	}
	if err := validateTimestamp(now); err != nil {
		return ParsedSVID{}, err
	}
	if len(chain) == 0 || len(chain) > maxChainLen {
		return ParsedSVID{}, fmt.Errorf("%w: chain length %d must be 1..%d", ErrUntrustedChain, len(chain), maxChainLen)
	}
	if len(roots) == 0 {
		return ParsedSVID{}, fmt.Errorf("%w: at least one root certificate required", ErrUntrustedChain)
	}
	if enforceIntermediates {
		if len(allowedIntermediateSPKIs) == 0 {
			return ParsedSVID{}, fmt.Errorf("%w: %w", ErrUntrustedChain, ErrIntermediateNotAllowed)
		}
		for _, spki := range allowedIntermediateSPKIs {
			if !isLowerHexLen(spki, sha256.Size*2, sha256.Size*2) {
				return ParsedSVID{}, fmt.Errorf("%w: invalid allowed intermediate SPKI SHA-256", ErrInvalidInput)
			}
		}
	}
	for _, c := range chain {
		if c == nil {
			return ParsedSVID{}, fmt.Errorf("%w: nil certificate in chain", ErrUntrustedChain)
		}
	}
	rootPool := x509.NewCertPool()
	for _, r := range roots {
		if r == nil {
			return ParsedSVID{}, fmt.Errorf("%w: nil root certificate", ErrUntrustedChain)
		}
		rootPool.AddCert(r)
	}

	parsed, err := validateLeafProfile(chain[0], expectedTD)
	if err != nil {
		return ParsedSVID{}, err
	}

	interPool := x509.NewCertPool()
	for _, c := range chain[1:] {
		interPool.AddCert(c)
	}
	opts := x509.VerifyOptions{
		Roots:         rootPool,
		Intermediates: interPool,
		CurrentTime:   now.UTC(),
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	verifiedChains, err := chain[0].Verify(opts)
	if err != nil {
		return ParsedSVID{}, fmt.Errorf("%w: %w", ErrUntrustedChain, err)
	}

	var lastCAErr error
	for _, vc := range verifiedChains {
		if len(vc) != 3 {
			lastCAErr = fmt.Errorf("%w: expected 2-tier chain (leaf, intermediate, root), got length %d", ErrInvalidIssuer, len(vc))
			continue
		}
		if err := validateCAProfile(vc[1], expectedTD, 0); err != nil {
			lastCAErr = err
			continue
		}
		if err := validateCAProfile(vc[2], expectedTD, 1); err != nil {
			lastCAErr = err
			continue
		}
		if enforceIntermediates && !matchesAllowedSPKI(SPKISHA256Hex(vc[1]), allowedIntermediateSPKIs) {
			lastCAErr = fmt.Errorf("%w: %w", ErrUntrustedChain, ErrIntermediateNotAllowed)
			continue
		}
		return parsed, nil
	}
	if lastCAErr != nil {
		return ParsedSVID{}, lastCAErr
	}
	return ParsedSVID{}, ErrUntrustedChain
}

// ValidateSPKIPin verifies pin matches "sha256:<64 lowercase hex>".
func ValidateSPKIPin(pin string) error {
	if len(pin) != spkiPinLen || !strings.HasPrefix(pin, spkiPinPrefix) {
		return ErrInvalidPin
	}
	if !isLowerHexLen(pin[len(spkiPinPrefix):], sha256.Size*2, sha256.Size*2) {
		return ErrInvalidPin
	}
	return nil
}

// VerifyServerPin verifies a bootstrap server chain against a pinned Root CA SPKI
// ("sha256:<64hex>") in constant time, requires the leaf SVID to be KindGate, and requires the
// intermediate CA that directly signed the leaf in the verified chain to be in pinnedIntermediateSPKIs.
func VerifyServerPin(chain []*x509.Certificate, pin string, pinnedIntermediateSPKIs []string, expectedTD identity.TrustDomain, now time.Time) (ParsedSVID, error) {
	if err := ValidateSPKIPin(pin); err != nil {
		return ParsedSVID{}, err
	}
	if len(pinnedIntermediateSPKIs) == 0 {
		return ParsedSVID{}, ErrIntermediateNotPinned
	}
	for _, spki := range pinnedIntermediateSPKIs {
		if !isLowerHexLen(spki, sha256.Size*2, sha256.Size*2) {
			return ParsedSVID{}, ErrIntermediateNotPinned
		}
	}
	if len(chain) < 3 || len(chain) > maxChainLen {
		return ParsedSVID{}, ErrPinMismatch
	}
	wantPin := []byte(pin)
	var matchedRoots []*x509.Certificate
	for _, c := range chain[1:] {
		if c == nil {
			return ParsedSVID{}, fmt.Errorf("%w: nil certificate in chain", ErrUntrustedChain)
		}
		gotPin := SPKIPin(c)
		if len(gotPin) == len(wantPin) && subtle.ConstantTimeCompare([]byte(gotPin), wantPin) == 1 {
			if err := c.CheckSignatureFrom(c); err == nil {
				matchedRoots = append(matchedRoots, c)
			}
		}
	}
	if len(matchedRoots) == 0 {
		return ParsedSVID{}, ErrPinMismatch
	}
	// The verified chain's leaf issuer must be one of the intermediates pinned by the join token.
	parsed, err := verifyX509SVID(chain, matchedRoots, pinnedIntermediateSPKIs, true, expectedTD, now)
	if err != nil {
		if errors.Is(err, ErrIntermediateNotAllowed) {
			return ParsedSVID{}, fmt.Errorf("%w: leaf issuer SPKI SHA-256 not in join token", ErrIntermediateNotPinned)
		}
		return ParsedSVID{}, err
	}
	if parsed.Kind != KindGate {
		return ParsedSVID{}, fmt.Errorf("%w: expected %s, got %s", ErrUnexpectedSVIDKind, KindGate, parsed.Kind)
	}
	return parsed, nil
}
