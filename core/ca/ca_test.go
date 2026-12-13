package ca_test

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"math/big"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kaikei-e/Nayutar/core/ca"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	storecrypto "github.com/Kaikei-e/Nayutar/core/store/crypto"
	"github.com/Kaikei-e/Nayutar/core/store/crypto/cryptotest"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
)

var (
	oidSAN    = asn1.ObjectIdentifier{2, 5, 29, 17}
	oidBC     = asn1.ObjectIdentifier{2, 5, 29, 19}
	oidKU     = asn1.ObjectIdentifier{2, 5, 29, 15}
	oidCustom = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 55555, 1, 1}
	baseTime  = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
)

func mustTD(t *testing.T, raw string) identity.TrustDomain {
	t.Helper()
	td, err := identity.ParseTrustDomain(raw)
	if err != nil {
		t.Fatalf("ParseTrustDomain(%q): %v", raw, err)
	}
	return td
}

func mustPKI(t *testing.T, td identity.TrustDomain, seed uint64, now time.Time) (ca.SignerMaterial, ca.SignerMaterial, sim.Rand) {
	t.Helper()
	rng := sim.NewDetRand(seed)
	root, err := ca.GenerateRootCA("root-1", td, now, rng)
	if err != nil {
		t.Fatalf("GenerateRootCA: %v", err)
	}
	inter, err := ca.GenerateIntermediateCA("inter-1", td, root, now, rng)
	if err != nil {
		t.Fatalf("GenerateIntermediateCA: %v", err)
	}
	return root, inter, rng
}

func mustP256Key(t *testing.T, rng sim.Rand) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), sim.RandReader(rng))
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}
	return k
}

func encodeRawSAN(t *testing.T, critical bool, uris, dns []string, ips []netip.Addr, emails []string) pkix.Extension {
	t.Helper()
	var entries []asn1.RawValue
	for _, u := range uris {
		entries = append(entries, asn1.RawValue{Tag: 6, Class: asn1.ClassContextSpecific, Bytes: []byte(u)})
	}
	for _, d := range dns {
		entries = append(entries, asn1.RawValue{Tag: 2, Class: asn1.ClassContextSpecific, Bytes: []byte(d)})
	}
	for _, ip := range ips {
		entries = append(entries, asn1.RawValue{Tag: 7, Class: asn1.ClassContextSpecific, Bytes: ip.Unmap().AsSlice()})
	}
	for _, e := range emails {
		entries = append(entries, asn1.RawValue{Tag: 1, Class: asn1.ClassContextSpecific, Bytes: []byte(e)})
	}
	raw, err := asn1.Marshal(entries)
	if err != nil {
		t.Fatalf("marshal SAN: %v", err)
	}
	return pkix.Extension{Id: oidSAN, Critical: critical, Value: raw}
}

func TestParseSVIDAllSevenKinds(t *testing.T) {
	td := mustTD(t, "cluster.local")
	maxLabel := strings.Repeat("a", 63)
	maxSub := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 61)
	if len(maxSub) != 253 {
		t.Fatalf("expected 253B subdomain, got %d", len(maxSub))
	}

	cases := []struct {
		uri           string
		kind          ca.SVIDKind
		tenant        string
		name          string
		principalType string
		actorID       string
		tenantScoped  bool
		serverSANs    bool
		defTTL        time.Duration
		maxTTL        time.Duration
	}{
		{
			uri: "spiffe://cluster.local/gate/" + maxLabel, kind: ca.KindGate, name: maxLabel,
			principalType: "Nayutar::Gate", actorID: "", serverSANs: true,
			defTTL: 4 * time.Hour, maxTTL: 12 * time.Hour,
		},
		{
			uri: "spiffe://cluster.local/controller/workload", kind: ca.KindController, name: "workload",
			principalType: "Nayutar::Controller", actorID: "controller:workload",
			defTTL: 4 * time.Hour, maxTTL: 12 * time.Hour,
		},
		{
			uri: "spiffe://cluster.local/scheduler/default", kind: ca.KindScheduler, name: "default",
			principalType: "Nayutar::Scheduler", actorID: "controller:unit-placement",
			defTTL: 4 * time.Hour, maxTTL: 12 * time.Hour,
		},
		{
			uri: "spiffe://cluster.local/live/live-0", kind: ca.KindLive, name: "live-0",
			principalType: "Nayutar::Live", actorID: "", serverSANs: true,
			defTTL: 4 * time.Hour, maxTTL: 12 * time.Hour,
		},
		{
			uri: "spiffe://cluster.local/node/" + maxLabel, kind: ca.KindNode, name: maxLabel,
			principalType: "Nayutar::Node", actorID: "node:" + maxLabel, serverSANs: true,
			defTTL: 12 * time.Hour, maxTTL: 24 * time.Hour,
		},
		{
			uri: "spiffe://cluster.local/user/" + maxSub, kind: ca.KindUser, name: maxSub,
			principalType: "Nayutar::User", actorID: "user:" + maxSub,
			defTTL: 8 * time.Hour, maxTTL: 24 * time.Hour,
		},
		{
			uri: "spiffe://cluster.local/tenant/" + maxLabel + "/unit/" + maxSub, kind: ca.KindUnit,
			tenant: maxLabel, name: maxSub,
			principalType: "Nayutar::Unit",
			actorID:       "spiffe://cluster.local/tenant/" + maxLabel + "/unit/" + maxSub,
			tenantScoped:  true,
			defTTL:        1 * time.Hour, maxTTL: 4 * time.Hour,
		},
	}

	for _, tc := range cases {
		t.Run(tc.kind.String(), func(t *testing.T) {
			got, err := ca.ParseSVID(tc.uri, td)
			if err != nil {
				t.Fatalf("ParseSVID(%q): %v", tc.uri, err)
			}
			if got.Kind != tc.kind || got.Tenant != tc.tenant || got.Name != tc.name || got.String() != tc.uri {
				t.Fatalf("unexpected ParsedSVID: %+v", got)
			}
			if got.PrincipalType() != tc.principalType {
				t.Fatalf("PrincipalType = %q, want %q", got.PrincipalType(), tc.principalType)
			}
			if got.ActorID() != tc.actorID {
				t.Fatalf("ActorID = %q, want %q", got.ActorID(), tc.actorID)
			}
			if tc.kind != ca.KindUnit && strings.HasPrefix(got.ActorID(), "spiffe://") {
				t.Fatalf("non-unit kind %s returned spiffe:// ActorID %q", tc.kind, got.ActorID())
			}
			if got.IsTenantScoped() != tc.tenantScoped {
				t.Fatalf("IsTenantScoped = %v, want %v", got.IsTenantScoped(), tc.tenantScoped)
			}
			if got.AllowsServerSANs() != tc.serverSANs {
				t.Fatalf("AllowsServerSANs = %v, want %v", got.AllowsServerSANs(), tc.serverSANs)
			}
			d, m := ca.TTLPolicy(tc.kind)
			if d != tc.defTTL || m != tc.maxTTL {
				t.Fatalf("TTLPolicy = (%s, %s), want (%s, %s)", d, m, tc.defTTL, tc.maxTTL)
			}
			built, err := ca.NewSVID(td, tc.kind, tc.tenant, tc.name)
			if err != nil || built != got {
				t.Fatalf("NewSVID mismatch: got=%+v err=%v want=%+v", built, err, got)
			}
			id, err := identity.Parse(tc.uri, td)
			if err != nil || id.String() != got.String() || id.Principal().Type != got.PrincipalType() || id.ActorID() != got.ActorID() || id.IsTenantScoped() != got.IsTenantScoped() {
				t.Fatalf("%s diverged from identity.Parse: id=%+v err=%v", tc.kind, id, err)
			}
		})
	}
}

func TestParseSVIDRejectsInvalid(t *testing.T) {
	td := mustTD(t, "cluster.local")
	tooLongLabel := strings.Repeat("a", 64)
	tooLongSub := strings.Repeat("a", 254)

	if _, err := ca.ParseSVID("spiffe://cluster.local/node/n1", identity.TrustDomain{}); !errors.Is(err, ca.ErrInvalidTrustDomain) {
		t.Fatalf("zero TD: got %v, want ErrInvalidTrustDomain", err)
	}

	cases := []struct {
		name string
		raw  string
		want error
	}{
		{"empty", "", ca.ErrInvalidSPIFFEID},
		{"https scheme", "https://cluster.local/node/n1", ca.ErrInvalidSPIFFEID},
		{"uppercase scheme", "SPIFFE://cluster.local/node/n1", ca.ErrInvalidSPIFFEID},
		{"uppercase td", "spiffe://Cluster.local/node/n1", ca.ErrInvalidSPIFFEID},
		{"port", "spiffe://cluster.local:8443/node/n1", ca.ErrInvalidSPIFFEID},
		{"userinfo", "spiffe://u@cluster.local/node/n1", ca.ErrInvalidSPIFFEID},
		{"query", "spiffe://cluster.local/node/n1?x=1", ca.ErrInvalidSPIFFEID},
		{"fragment", "spiffe://cluster.local/user/admin#fm", ca.ErrInvalidSPIFFEID},
		{"percent encoding", "spiffe://cluster.local/node/n%31", ca.ErrInvalidSPIFFEID},
		{"trailing slash", "spiffe://cluster.local/node/n1/", ca.ErrInvalidSPIFFEID},
		{"double slash", "spiffe://cluster.local/node//n1", ca.ErrInvalidSPIFFEID},
		{"dot seg", "spiffe://cluster.local/node/.", ca.ErrInvalidSPIFFEID},
		{"dotdot seg", "spiffe://cluster.local/node/..", ca.ErrInvalidSPIFFEID},
		{"foreign td", "spiffe://other.local/node/n1", ca.ErrForeignTrustDomain},
		{"pathless td uri", "spiffe://cluster.local", ca.ErrUnknownSVIDKind},
		{"unknown kind", "spiffe://cluster.local/system/a", ca.ErrUnknownSVIDKind},
		{"uppercase kind", "spiffe://cluster.local/Node/n1", ca.ErrUnknownSVIDKind},
		{"extra segment", "spiffe://cluster.local/node/n1/extra", ca.ErrUnknownSVIDKind},
		{"wrong tenant child", "spiffe://cluster.local/tenant/t1/pod/p1", ca.ErrUnknownSVIDKind},
		{"uppercase node", "spiffe://cluster.local/node/Node1", ca.ErrInvalidSPIFFEID},
		{"64B node", "spiffe://cluster.local/node/" + tooLongLabel, ca.ErrInvalidSPIFFEID},
		{"64B gate", "spiffe://cluster.local/gate/" + tooLongLabel, ca.ErrInvalidSPIFFEID},
		{"64B controller", "spiffe://cluster.local/controller/" + tooLongLabel, ca.ErrInvalidSPIFFEID},
		{"reserved controller unit-placement", "spiffe://cluster.local/controller/unit-placement", identity.ErrInvalidController},
		{"reserved controller live", "spiffe://cluster.local/controller/live", identity.ErrInvalidController},
		{"64B scheduler", "spiffe://cluster.local/scheduler/" + tooLongLabel, ca.ErrInvalidSPIFFEID},
		{"64B live", "spiffe://cluster.local/live/" + tooLongLabel, ca.ErrInvalidSPIFFEID},
		{"64B tenant", "spiffe://cluster.local/tenant/" + tooLongLabel + "/unit/u1", ca.ErrInvalidSPIFFEID},
		{"dot in node", "spiffe://cluster.local/node/n1.example", ca.ErrInvalidSPIFFEID},
		{"leading hyphen", "spiffe://cluster.local/node/-n1", ca.ErrInvalidSPIFFEID},
		{"trailing hyphen", "spiffe://cluster.local/node/n1-", ca.ErrInvalidSPIFFEID},
		{"254B user", "spiffe://cluster.local/user/" + tooLongSub, ca.ErrInvalidSPIFFEID},
		{"254B unit", "spiffe://cluster.local/tenant/t1/unit/" + tooLongSub, ca.ErrInvalidSPIFFEID},
		{"over 2048B", "spiffe://cluster.local/user/" + strings.Repeat("a", 2040), ca.ErrInvalidSPIFFEID},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ca.ParseSVID(tc.raw, td)
			if !errors.Is(err, tc.want) {
				t.Fatalf("ParseSVID(%q): got %v, want %v", tc.raw, err, tc.want)
			}
		})
	}

	// Reserved controller names must be rejected by NewSVID, ParseSVID, VerifyCSR, IssueLeafFromCSR, and VerifyX509SVID.
	root, inter, rng := mustPKI(t, td, 91, baseTime)
	reader := sim.RandReader(rng)
	key := mustP256Key(t, rng)
	for _, reserved := range []string{"unit-placement", "live"} {
		uri := "spiffe://cluster.local/controller/" + reserved
		if _, err := ca.NewSVID(td, ca.KindController, "", reserved); !errors.Is(err, ca.ErrInvalidSPIFFEID) || !errors.Is(err, identity.ErrInvalidController) {
			t.Fatalf("NewSVID reserved controller %q: got %v", reserved, err)
		}
		if _, err := ca.ParseSVID(uri, td); !errors.Is(err, ca.ErrInvalidSPIFFEID) || !errors.Is(err, identity.ErrInvalidController) {
			t.Fatalf("ParseSVID reserved controller %q: got %v", reserved, err)
		}
		csrDER, err := x509.CreateCertificateRequest(reader, &x509.CertificateRequest{
			ExtraExtensions: []pkix.Extension{encodeRawSAN(t, true, []string{uri}, nil, nil, nil)},
		}, key)
		if err != nil {
			t.Fatalf("create reserved controller CSR: %v", err)
		}
		csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
		if _, _, err := ca.VerifyCSR(csrPEM, td); !errors.Is(err, ca.ErrInvalidSPIFFEID) || !errors.Is(err, identity.ErrInvalidController) {
			t.Fatalf("VerifyCSR reserved controller %q: got %v", reserved, err)
		}
		if _, err := ca.IssueLeafFromCSR(csrPEM, td, inter, time.Hour, nil, nil, baseTime, rng); !errors.Is(err, ca.ErrInvalidSPIFFEID) || !errors.Is(err, identity.ErrInvalidController) {
			t.Fatalf("IssueLeafFromCSR reserved controller %q: got %v", reserved, err)
		}
		leafDER, err := x509.CreateCertificate(reader, &x509.Certificate{
			Version:               3,
			SerialNumber:          big.NewInt(555),
			NotBefore:             baseTime.Add(-ca.ClockSkewGrace),
			NotAfter:              baseTime.Add(time.Hour),
			SignatureAlgorithm:    x509.ECDSAWithSHA256,
			KeyUsage:              x509.KeyUsageDigitalSignature,
			ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
			BasicConstraintsValid: true,
			ExtraExtensions:       []pkix.Extension{encodeRawSAN(t, true, []string{uri}, nil, nil, nil)},
		}, inter.Cert, key.Public(), inter.Key)
		if err != nil {
			t.Fatalf("create reserved controller cert: %v", err)
		}
		leafCert, _ := x509.ParseCertificate(leafDER)
		if _, err := ca.VerifyX509SVID([]*x509.Certificate{leafCert, inter.Cert}, []*x509.Certificate{root.Cert}, []string{ca.SPKISHA256Hex(inter.Cert)}, td, baseTime); !errors.Is(err, ca.ErrInvalidSPIFFEID) || !errors.Is(err, identity.ErrInvalidController) {
			t.Fatalf("VerifyX509SVID reserved controller %q: got %v", reserved, err)
		}
	}
}

func TestRootAndIntermediateProfiles(t *testing.T) {
	td := mustTD(t, "cluster.local")
	root, inter, rng := mustPKI(t, td, 1, baseTime)

	if root.Cert.Version != 3 || !root.Cert.IsCA || root.Cert.MaxPathLen != 1 {
		t.Fatalf("unexpected root basic constraints: v=%d isCA=%v maxPath=%d", root.Cert.Version, root.Cert.IsCA, root.Cert.MaxPathLen)
	}
	if root.Cert.Subject.CommonName != "nayutar-root-root-1" {
		t.Fatalf("root CN = %q", root.Cert.Subject.CommonName)
	}
	if root.Cert.SignatureAlgorithm != x509.ECDSAWithSHA384 {
		t.Fatalf("root sigAlg = %s, want ECDSA-SHA384", root.Cert.SignatureAlgorithm)
	}
	if pub, ok := root.Cert.PublicKey.(*ecdsa.PublicKey); !ok || pub.Curve != elliptic.P384() {
		t.Fatalf("root key not P-384: %T", root.Cert.PublicKey)
	}
	if root.Cert.KeyUsage != x509.KeyUsageCertSign {
		t.Fatalf("root KeyUsage = %v", root.Cert.KeyUsage)
	}
	if !root.NotBefore.Equal(baseTime.Add(-ca.ClockSkewGrace)) || !root.NotAfter.Equal(baseTime.Add(ca.RootCATTL)) {
		t.Fatalf("root validity mismatch: [%s, %s]", root.NotBefore, root.NotAfter)
	}
	if len(ca.SPKISHA256Hex(root.Cert)) != 64 || !strings.HasPrefix(ca.SPKIPin(root.Cert), "sha256:") {
		t.Fatalf("bad root SPKI pin: %q", ca.SPKIPin(root.Cert))
	}

	if inter.Cert.Version != 3 || !inter.Cert.IsCA || inter.Cert.MaxPathLen != 0 || !inter.Cert.MaxPathLenZero {
		t.Fatalf("unexpected inter basic constraints: v=%d isCA=%v maxPath=%d zero=%v", inter.Cert.Version, inter.Cert.IsCA, inter.Cert.MaxPathLen, inter.Cert.MaxPathLenZero)
	}
	if inter.Cert.Subject.CommonName != "nayutar-intermediate-inter-1" {
		t.Fatalf("inter CN = %q", inter.Cert.Subject.CommonName)
	}
	if pub, ok := inter.Cert.PublicKey.(*ecdsa.PublicKey); !ok || pub.Curve != elliptic.P256() {
		t.Fatalf("inter key not P-256: %T", inter.Cert.PublicKey)
	}
	if !inter.NotAfter.Equal(baseTime.Add(ca.IntermediateTTL)) {
		t.Fatalf("inter NotAfter = %s, want %s", inter.NotAfter, baseTime.Add(ca.IntermediateTTL))
	}

	// Intermediate NotAfter clamps to root NotAfter when root has < 90d remaining.
	nearExpiry := root.NotAfter.Add(-10 * 24 * time.Hour)
	clamped, err := ca.GenerateIntermediateCA("inter-clamped", td, root, nearExpiry, rng)
	if err != nil {
		t.Fatalf("GenerateIntermediateCA near root expiry: %v", err)
	}
	if !clamped.NotAfter.Equal(root.NotAfter) {
		t.Fatalf("expected clamped NotAfter %s, got %s", root.NotAfter, clamped.NotAfter)
	}

	// Intermediate cannot sign a grandchild CA.
	if _, err := ca.GenerateIntermediateCA("grandchild", td, inter, baseTime, rng); !errors.Is(err, ca.ErrInvalidIssuer) {
		t.Fatalf("grandchild CA: got %v, want ErrInvalidIssuer", err)
	}

	// Leaf cannot be issued directly from root CA.
	svid, _ := ca.NewSVID(td, ca.KindNode, "", "n1")
	csr, err := ca.CreateCSR(svid, mustP256Key(t, rng), rng)
	if err != nil {
		t.Fatalf("CreateCSR: %v", err)
	}
	if _, err := ca.IssueLeafFromCSR(csr, td, root, 0, nil, nil, baseTime, rng); !errors.Is(err, ca.ErrInvalidIssuer) {
		t.Fatalf("leaf from root: got %v, want ErrInvalidIssuer", err)
	}
}

func TestIssueAndVerifyLeafKeyTypesAndServerSANs(t *testing.T) {
	td := mustTD(t, "cluster.local")
	root, inter, rng := mustPKI(t, td, 2, baseTime)
	reader := sim.RandReader(rng)

	p256Key, _ := ecdsa.GenerateKey(elliptic.P256(), reader)
	p384Key, _ := ecdsa.GenerateKey(elliptic.P384(), reader)
	_, edKey, _ := ed25519.GenerateKey(reader)
	rsa2048Key, err := rsa.GenerateKey(reader, 2048)
	if err != nil {
		t.Fatalf("rsa 2048: %v", err)
	}

	svid, _ := ca.NewSVID(td, ca.KindGate, "", "gate-0")
	for name, key := range map[string]crypto.Signer{
		"ecdsa-p256": p256Key,
		"ecdsa-p384": p384Key,
		"ed25519":    edKey,
		"rsa-2048":   rsa2048Key,
	} {
		t.Run(name, func(t *testing.T) {
			csrPEM, err := ca.CreateCSR(svid, key, rng)
			if err != nil {
				t.Fatalf("CreateCSR: %v", err)
			}
			issued, err := ca.IssueLeafFromCSR(
				csrPEM, td, inter, 0,
				[]string{"gate.internal"},
				[]netip.Addr{netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("::ffff:10.0.0.2"), netip.MustParseAddr("fd00::1")},
				baseTime, rng,
			)
			if err != nil {
				t.Fatalf("IssueLeafFromCSR: %v", err)
			}
			chain, err := ca.ParseCertificatesPEM([]byte(issued.ChainPEM))
			if err != nil || len(chain) != 2 {
				t.Fatalf("expected 2-cert chain (leaf+inter), got len=%d err=%v", len(chain), err)
			}
			verified, err := ca.VerifyX509SVID(chain, []*x509.Certificate{root.Cert}, []string{ca.SPKISHA256Hex(inter.Cert)}, td, baseTime)
			if err != nil {
				t.Fatalf("VerifyX509SVID: %v", err)
			}
			if verified != svid {
				t.Fatalf("verified = %+v, want %+v", verified, svid)
			}
			if !bytes.Equal(issued.Cert.RawSubject, []byte{0x30, 0x00}) {
				t.Fatalf("expected empty DER subject, got %x", issued.Cert.RawSubject)
			}
			if len(issued.Cert.DNSNames) != 1 || issued.Cert.DNSNames[0] != "gate.internal" || len(issued.Cert.IPAddresses) != 3 {
				t.Fatalf("unexpected SANs: dns=%v ips=%v", issued.Cert.DNSNames, issued.Cert.IPAddresses)
			}
		})
	}

	// Reject weak RSA-1024, unsupported P-224, and SHA-1 CSR.
	rsa1024, err := rsa.GenerateKey(reader, 1024)
	if err != nil {
		t.Fatalf("rsa 1024: %v", err)
	}
	sanExt := encodeRawSAN(t, true, []string{svid.String()}, nil, nil, nil)
	weakDER, err := x509.CreateCertificateRequest(reader, &x509.CertificateRequest{ExtraExtensions: []pkix.Extension{sanExt}}, rsa1024)
	if err != nil {
		t.Fatalf("create rsa1024 csr: %v", err)
	}
	weakPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: weakDER})
	if _, _, err := ca.VerifyCSR(weakPEM, td); !errors.Is(err, ca.ErrWeakKey) {
		t.Fatalf("RSA-1024 CSR: got %v, want ErrWeakKey", err)
	}

	p224, _ := ecdsa.GenerateKey(elliptic.P224(), reader)
	p224DER, _ := x509.CreateCertificateRequest(reader, &x509.CertificateRequest{ExtraExtensions: []pkix.Extension{sanExt}}, p224)
	p224PEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: p224DER})
	if _, _, err := ca.VerifyCSR(p224PEM, td); !errors.Is(err, ca.ErrUnsupportedKey) {
		t.Fatalf("P-224 CSR: got %v, want ErrUnsupportedKey", err)
	}

	sha1DER, err := x509.CreateCertificateRequest(reader, &x509.CertificateRequest{
		SignatureAlgorithm: x509.SHA1WithRSA,
		ExtraExtensions:    []pkix.Extension{sanExt},
	}, rsa2048Key)
	if err != nil {
		t.Fatalf("create sha1 csr: %v", err)
	}
	sha1PEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: sha1DER})
	if _, _, err := ca.VerifyCSR(sha1PEM, td); !errors.Is(err, ca.ErrWeakSignature) {
		t.Fatalf("SHA-1 CSR: got %v, want ErrWeakSignature", err)
	}

	// Reject DNS/IP SANs for non-server SVID kinds.
	for _, tc := range []struct {
		kind   ca.SVIDKind
		tenant string
		name   string
	}{
		{ca.KindController, "", "workload"},
		{ca.KindScheduler, "", "default"},
		{ca.KindUser, "", "admin"},
		{ca.KindUnit, "acme", "web-0"},
	} {
		id, _ := ca.NewSVID(td, tc.kind, tc.tenant, tc.name)
		csrPEM, _ := ca.CreateCSR(id, p256Key, rng)
		if _, err := ca.IssueLeafFromCSR(csrPEM, td, inter, 0, []string{"srv.internal"}, nil, baseTime, rng); !errors.Is(err, ca.ErrServerSANNotAllowed) {
			t.Fatalf("%s with DNS SAN: got %v, want ErrServerSANNotAllowed", tc.kind, err)
		}
		if _, err := ca.IssueLeafFromCSR(csrPEM, td, inter, 0, nil, []netip.Addr{netip.MustParseAddr("10.0.0.5")}, baseTime, rng); !errors.Is(err, ca.ErrServerSANNotAllowed) {
			t.Fatalf("%s with IP SAN: got %v, want ErrServerSANNotAllowed", tc.kind, err)
		}
		_, maxTTL := ca.TTLPolicy(tc.kind)
		if _, err := ca.IssueLeafFromCSR(csrPEM, td, inter, ca.MinLeafTTL-time.Second, nil, nil, baseTime, rng); !errors.Is(err, ca.ErrInvalidTTL) {
			t.Fatalf("%s below min TTL: got %v, want ErrInvalidTTL", tc.kind, err)
		}
		if _, err := ca.IssueLeafFromCSR(csrPEM, td, inter, maxTTL+time.Second, nil, nil, baseTime, rng); !errors.Is(err, ca.ErrInvalidTTL) {
			t.Fatalf("%s above max TTL: got %v, want ErrInvalidTTL", tc.kind, err)
		}
	}
}

func TestVerifyX509SVIDRejectsProfileViolations(t *testing.T) {
	td := mustTD(t, "cluster.local")
	root, inter, rng := mustPKI(t, td, 3, baseTime)
	reader := sim.RandReader(rng)
	leafKey := mustP256Key(t, rng)

	makeLeaf := func(mutate func(*x509.Certificate)) *x509.Certificate {
		t.Helper()
		tmpl := &x509.Certificate{
			Version:               3,
			SerialNumber:          big.NewInt(12345),
			NotBefore:             baseTime.Add(-ca.ClockSkewGrace),
			NotAfter:              baseTime.Add(time.Hour),
			SignatureAlgorithm:    x509.ECDSAWithSHA256,
			KeyUsage:              x509.KeyUsageDigitalSignature,
			ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
			BasicConstraintsValid: true,
			IsCA:                  false,
			AuthorityKeyId:        inter.Cert.SubjectKeyId,
			ExtraExtensions:       []pkix.Extension{encodeRawSAN(t, true, []string{"spiffe://cluster.local/node/n1"}, nil, nil, nil)},
		}
		mutate(tmpl)
		der, err := x509.CreateCertificate(reader, tmpl, inter.Cert, leafKey.Public(), inter.Key)
		if err != nil {
			t.Fatalf("CreateCertificate: %v", err)
		}
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatalf("ParseCertificate: %v", err)
		}
		return cert
	}

	// Sanity check baseline passes.
	allowedInter := []string{ca.SPKISHA256Hex(inter.Cert)}
	validLeaf := makeLeaf(func(*x509.Certificate) {})
	if _, err := ca.VerifyX509SVID([]*x509.Certificate{validLeaf, inter.Cert}, []*x509.Certificate{root.Cert}, allowedInter, td, baseTime); err != nil {
		t.Fatalf("baseline valid leaf failed: %v", err)
	}
	if _, err := ca.VerifyX509SVID([]*x509.Certificate{validLeaf, inter.Cert}, []*x509.Certificate{root.Cert}, allowedInter, td, time.Time{}); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("zero now: got %v, want ErrInvalidInput", err)
	}
	// Empty or mismatched activeIntermediates allowlist must fail closed even when root chain is valid.
	if _, err := ca.VerifyX509SVID([]*x509.Certificate{validLeaf, inter.Cert}, []*x509.Certificate{root.Cert}, nil, td, baseTime); !errors.Is(err, ca.ErrIntermediateNotAllowed) || !errors.Is(err, ca.ErrUntrustedChain) {
		t.Fatalf("empty allowed intermediates: got %v, want ErrIntermediateNotAllowed/ErrUntrustedChain", err)
	}
	if _, err := ca.VerifyX509SVID([]*x509.Certificate{validLeaf, inter.Cert}, []*x509.Certificate{root.Cert}, []string{"not-hex"}, td, baseTime); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("malformed allowed intermediate SPKI: got %v, want ErrInvalidInput", err)
	}
	otherInter, err := ca.GenerateIntermediateCA("other-inter", td, root, baseTime, rng)
	if err != nil {
		t.Fatalf("GenerateIntermediateCA other: %v", err)
	}
	if _, err := ca.VerifyX509SVID([]*x509.Certificate{validLeaf, inter.Cert}, []*x509.Certificate{root.Cert}, []string{ca.SPKISHA256Hex(otherInter.Cert)}, td, baseTime); !errors.Is(err, ca.ErrIntermediateNotAllowed) || !errors.Is(err, ca.ErrUntrustedChain) {
		t.Fatalf("disallowed intermediate SPKI: got %v, want ErrIntermediateNotAllowed/ErrUntrustedChain", err)
	}

	cases := []struct {
		name   string
		mutate func(*x509.Certificate)
		at     time.Time
		want   error
	}{
		{"0 URI SANs", func(c *x509.Certificate) {
			c.ExtraExtensions = []pkix.Extension{encodeRawSAN(t, true, nil, []string{"n1.internal"}, nil, nil)}
		}, baseTime, ca.ErrInvalidSAN},
		{"2 URI SANs", func(c *x509.Certificate) {
			c.ExtraExtensions = []pkix.Extension{encodeRawSAN(t, true, []string{"spiffe://cluster.local/node/n1", "spiffe://cluster.local/user/admin"}, nil, nil, nil)}
		}, baseTime, ca.ErrInvalidSAN},
		{"fragment URI SAN", func(c *x509.Certificate) {
			c.ExtraExtensions = []pkix.Extension{encodeRawSAN(t, true, []string{"spiffe://cluster.local/node/n1#frag"}, nil, nil, nil)}
		}, baseTime, ca.ErrInvalidSPIFFEID},
		{"uppercase URI SAN", func(c *x509.Certificate) {
			c.ExtraExtensions = []pkix.Extension{encodeRawSAN(t, true, []string{"spiffe://cluster.local/node/Node1"}, nil, nil, nil)}
		}, baseTime, ca.ErrInvalidSPIFFEID},
		{"foreign TD URI SAN", func(c *x509.Certificate) {
			c.ExtraExtensions = []pkix.Extension{encodeRawSAN(t, true, []string{"spiffe://evil.local/node/n1"}, nil, nil, nil)}
		}, baseTime, ca.ErrForeignTrustDomain},
		{"64B node name", func(c *x509.Certificate) {
			c.ExtraExtensions = []pkix.Extension{encodeRawSAN(t, true, []string{"spiffe://cluster.local/node/" + strings.Repeat("n", 64)}, nil, nil, nil)}
		}, baseTime, ca.ErrInvalidSPIFFEID},
		{"non-critical SAN", func(c *x509.Certificate) {
			c.ExtraExtensions = []pkix.Extension{encodeRawSAN(t, false, []string{"spiffe://cluster.local/node/n1"}, nil, nil, nil)}
		}, baseTime, ca.ErrNonCriticalSAN},
		{"non-empty Subject", func(c *x509.Certificate) {
			c.Subject = pkix.Name{CommonName: "spoof"}
		}, baseTime, ca.ErrNonEmptySubject},
		{"IsCA=true leaf", func(c *x509.Certificate) {
			c.IsCA = true
		}, baseTime, ca.ErrInvalidBasicConstraints},
		{"non-critical BasicConstraints", func(c *x509.Certificate) {
			raw, _ := asn1.Marshal(struct{}{})
			c.ExtraExtensions = append(c.ExtraExtensions, pkix.Extension{Id: oidBC, Critical: false, Value: raw})
		}, baseTime, ca.ErrInvalidBasicConstraints},
		{"keyCertSign leaf", func(c *x509.Certificate) {
			c.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign
		}, baseTime, ca.ErrInvalidKeyUsage},
		{"cRLSign leaf", func(c *x509.Certificate) {
			c.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageCRLSign
		}, baseTime, ca.ErrInvalidKeyUsage},
		{"keyEncipherment leaf", func(c *x509.Certificate) {
			c.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
		}, baseTime, ca.ErrInvalidKeyUsage},
		{"non-critical KeyUsage", func(c *x509.Certificate) {
			raw, _ := asn1.Marshal(asn1.BitString{Bytes: []byte{0x80}, BitLength: 1})
			c.ExtraExtensions = append(c.ExtraExtensions, pkix.Extension{Id: oidKU, Critical: false, Value: raw})
		}, baseTime, ca.ErrInvalidKeyUsage},
		{"missing EKU", func(c *x509.Certificate) {
			c.ExtKeyUsage = nil
		}, baseTime, ca.ErrInvalidExtKeyUsage},
		{"only serverAuth EKU", func(c *x509.Certificate) {
			c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		}, baseTime, ca.ErrInvalidExtKeyUsage},
		{"only clientAuth EKU", func(c *x509.Certificate) {
			c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		}, baseTime, ca.ErrInvalidExtKeyUsage},
		{"extra EKU", func(c *x509.Certificate) {
			c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageCodeSigning}
		}, baseTime, ca.ErrInvalidExtKeyUsage},
		{"DNS SAN on unit", func(c *x509.Certificate) {
			c.ExtraExtensions = []pkix.Extension{encodeRawSAN(t, true, []string{"spiffe://cluster.local/tenant/t1/unit/u1"}, []string{"evil.local"}, nil, nil)}
		}, baseTime, ca.ErrServerSANNotAllowed},
		{"unit TTL over class max 4h", func(c *x509.Certificate) {
			c.ExtraExtensions = []pkix.Extension{encodeRawSAN(t, true, []string{"spiffe://cluster.local/tenant/t1/unit/u1"}, nil, nil, nil)}
			c.NotAfter = baseTime.Add(4*time.Hour + time.Second)
		}, baseTime, ca.ErrInvalidTTL},
		{"gate TTL over class max 12h", func(c *x509.Certificate) {
			c.ExtraExtensions = []pkix.Extension{encodeRawSAN(t, true, []string{"spiffe://cluster.local/gate/g1"}, nil, nil, nil)}
			c.NotAfter = baseTime.Add(12*time.Hour + time.Second)
		}, baseTime, ca.ErrInvalidTTL},
		{"node TTL over class max 24h", func(c *x509.Certificate) {
			c.NotAfter = baseTime.Add(24*time.Hour + time.Second)
		}, baseTime, ca.ErrInvalidTTL},
		{"expired leaf", func(*x509.Certificate) {}, baseTime.Add(2 * time.Hour), ca.ErrUntrustedChain},
		{"not yet valid leaf", func(*x509.Certificate) {}, baseTime.Add(-time.Minute), ca.ErrUntrustedChain},
		{"SHA-1 signature", func(c *x509.Certificate) {
			c.SignatureAlgorithm = x509.ECDSAWithSHA1
		}, baseTime, ca.ErrWeakSignature},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			leaf := makeLeaf(tc.mutate)
			_, err := ca.VerifyX509SVID([]*x509.Certificate{leaf, inter.Cert}, []*x509.Certificate{root.Cert}, allowedInter, td, tc.at)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got err=%v, want %v", err, tc.want)
			}
		})
	}

	// Direct root-signed leaf (missing intermediate tier) must fail.
	directDER, err := x509.CreateCertificate(reader, &x509.Certificate{
		Version:               3,
		SerialNumber:          big.NewInt(99),
		NotBefore:             baseTime.Add(-ca.ClockSkewGrace),
		NotAfter:              baseTime.Add(time.Hour),
		SignatureAlgorithm:    x509.ECDSAWithSHA384,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		ExtraExtensions:       []pkix.Extension{encodeRawSAN(t, true, []string{"spiffe://cluster.local/node/n1"}, nil, nil, nil)},
	}, root.Cert, leafKey.Public(), root.Key)
	if err != nil {
		t.Fatalf("direct leaf: %v", err)
	}
	directCert, _ := x509.ParseCertificate(directDER)
	if _, err := ca.VerifyX509SVID([]*x509.Certificate{directCert}, []*x509.Certificate{root.Cert}, allowedInter, td, baseTime); !errors.Is(err, ca.ErrInvalidIssuer) {
		t.Fatalf("direct root-signed leaf: got %v, want ErrInvalidIssuer", err)
	}

	// Intermediate CA with foreign trust domain URI SAN must be rejected.
	badInterKey := mustP256Key(t, rng)
	badInterDER, err := x509.CreateCertificate(reader, &x509.Certificate{
		Version:               3,
		SerialNumber:          big.NewInt(100),
		Subject:               pkix.Name{CommonName: "nayutar-intermediate-bad"},
		NotBefore:             baseTime.Add(-ca.ClockSkewGrace),
		NotAfter:              baseTime.Add(24 * time.Hour),
		SignatureAlgorithm:    x509.ECDSAWithSHA384,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		ExtraExtensions:       []pkix.Extension{encodeRawSAN(t, true, []string{"spiffe://foreign.local"}, nil, nil, nil)},
	}, root.Cert, badInterKey.Public(), root.Key)
	if err != nil {
		t.Fatalf("bad intermediate: %v", err)
	}
	badInter, _ := x509.ParseCertificate(badInterDER)
	badLeafDER, _ := x509.CreateCertificate(reader, &x509.Certificate{
		Version:               3,
		SerialNumber:          big.NewInt(101),
		NotBefore:             baseTime.Add(-ca.ClockSkewGrace),
		NotAfter:              baseTime.Add(time.Hour),
		SignatureAlgorithm:    x509.ECDSAWithSHA256,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		ExtraExtensions:       []pkix.Extension{encodeRawSAN(t, true, []string{"spiffe://cluster.local/node/n1"}, nil, nil, nil)},
	}, badInter, leafKey.Public(), badInterKey)
	badLeaf, _ := x509.ParseCertificate(badLeafDER)
	if _, err := ca.VerifyX509SVID([]*x509.Certificate{badLeaf, badInter}, []*x509.Certificate{root.Cert}, []string{ca.SPKISHA256Hex(badInter)}, td, baseTime); !errors.Is(err, ca.ErrForeignTrustDomain) {
		t.Fatalf("foreign intermediate URI SAN: got %v, want ErrForeignTrustDomain", err)
	}
}

func TestAdversarialCSRStrippedAndRejected(t *testing.T) {
	td := mustTD(t, "cluster.local")
	root, inter, rng := mustPKI(t, td, 4, baseTime)
	reader := sim.RandReader(rng)
	key := mustP256Key(t, rng)

	bcRaw, _ := asn1.Marshal(struct {
		IsCA       bool
		MaxPathLen int
	}{IsCA: true, MaxPathLen: 5})
	kuRaw, _ := asn1.Marshal(asn1.BitString{Bytes: []byte{0xff}, BitLength: 7})
	sanWithExtras := encodeRawSAN(
		t, false,
		[]string{"spiffe://cluster.local/node/worker-1"},
		[]string{"evil.example.com"},
		[]netip.Addr{netip.MustParseAddr("192.0.2.99")},
		[]string{"attacker@example.com"},
	)

	csrDER, err := x509.CreateCertificateRequest(reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: "root", Organization: []string{"evil-org"}},
		ExtraExtensions: []pkix.Extension{
			sanWithExtras,
			{Id: oidBC, Critical: true, Value: bcRaw},
			{Id: oidKU, Critical: true, Value: kuRaw},
			{Id: oidCustom, Critical: true, Value: []byte{0x04, 0x03, 'b', 'a', 'd'}},
		},
	}, key)
	if err != nil {
		t.Fatalf("CreateCertificateRequest: %v", err)
	}
	csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})

	issued, err := ca.IssueLeafFromCSR(csrPEM, td, inter, 2*time.Hour, nil, nil, baseTime, rng)
	if err != nil {
		t.Fatalf("IssueLeafFromCSR should strip hostile CSR extensions, got: %v", err)
	}
	if !bytes.Equal(issued.Cert.RawSubject, []byte{0x30, 0x00}) {
		t.Fatalf("Subject was not stripped: %v", issued.Cert.Subject)
	}
	if issued.Cert.IsCA || issued.Cert.KeyUsage != x509.KeyUsageDigitalSignature {
		t.Fatalf("CA/KeyUsage leaked from CSR: isCA=%v ku=%v", issued.Cert.IsCA, issued.Cert.KeyUsage)
	}
	if len(issued.Cert.DNSNames) != 0 || len(issued.Cert.IPAddresses) != 0 || len(issued.Cert.EmailAddresses) != 0 {
		t.Fatalf("extra SANs leaked from CSR: dns=%v ips=%v email=%v", issued.Cert.DNSNames, issued.Cert.IPAddresses, issued.Cert.EmailAddresses)
	}
	for _, ext := range issued.Cert.Extensions {
		if ext.Id.Equal(oidCustom) {
			t.Fatalf("custom extension leaked from CSR")
		}
	}
	got, err := ca.VerifyX509SVID([]*x509.Certificate{issued.Cert, inter.Cert}, []*x509.Certificate{root.Cert}, []string{ca.SPKISHA256Hex(inter.Cert)}, td, baseTime)
	if err != nil || got.String() != "spiffe://cluster.local/node/worker-1" {
		t.Fatalf("VerifyX509SVID failed after stripping: got=%q err=%v", got.String(), err)
	}

	// Reject CSR with 2 URI SANs.
	twoURIsDER, _ := x509.CreateCertificateRequest(reader, &x509.CertificateRequest{
		ExtraExtensions: []pkix.Extension{encodeRawSAN(t, true, []string{
			"spiffe://cluster.local/node/worker-1",
			"spiffe://cluster.local/user/admin",
		}, nil, nil, nil)},
	}, key)
	if _, _, err := ca.VerifyCSR(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: twoURIsDER}), td); !errors.Is(err, ca.ErrInvalidSAN) {
		t.Fatalf("2-URI CSR: got %v, want ErrInvalidSAN", err)
	}

	// Reject CSR with broken PoP signature.
	tampered := bytes.Clone(csrDER)
	tampered[len(tampered)-1] ^= 0xff
	if _, _, err := ca.VerifyCSR(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: tampered}), td); !errors.Is(err, ca.ErrInvalidCSR) {
		t.Fatalf("tampered CSR: got %v, want ErrInvalidCSR", err)
	}
}

func TestVerifyServerPin(t *testing.T) {
	td := mustTD(t, "cluster.local")
	root, inter, rng := mustPKI(t, td, 5, baseTime)
	evilRoot, evilInter, _ := mustPKI(t, td, 6, baseTime)

	gateID, _ := ca.NewSVID(td, ca.KindGate, "", "gate-0")
	gateCSR, _ := ca.CreateCSR(gateID, mustP256Key(t, rng), rng)
	gateLeaf, err := ca.IssueLeafFromCSR(gateCSR, td, inter, 0, nil, nil, baseTime, rng)
	if err != nil {
		t.Fatalf("issue gate leaf: %v", err)
	}

	nodeID, _ := ca.NewSVID(td, ca.KindNode, "", "node-0")
	nodeCSR, _ := ca.CreateCSR(nodeID, mustP256Key(t, rng), rng)
	nodeLeaf, _ := ca.IssueLeafFromCSR(nodeCSR, td, inter, 0, nil, nil, baseTime, rng)

	evilGateLeaf, _ := ca.IssueLeafFromCSR(gateCSR, td, evilInter, 0, nil, nil, baseTime, rng)

	pin := ca.SPKIPin(root.Cert)
	interP := []string{ca.SPKISHA256Hex(inter.Cert)}
	got, err := ca.VerifyServerPin([]*x509.Certificate{gateLeaf.Cert, inter.Cert, root.Cert}, pin, interP, td, baseTime)
	if err != nil || got != gateID {
		t.Fatalf("VerifyServerPin valid: got=%+v err=%v", got, err)
	}
	if _, err := ca.VerifyServerPin([]*x509.Certificate{gateLeaf.Cert, inter.Cert}, pin, interP, td, baseTime); !errors.Is(err, ca.ErrPinMismatch) {
		t.Fatalf("missing root in chain: got %v, want ErrPinMismatch", err)
	}
	if _, err := ca.VerifyServerPin([]*x509.Certificate{gateLeaf.Cert, inter.Cert, root.Cert}, ca.SPKIPin(evilRoot.Cert), interP, td, baseTime); !errors.Is(err, ca.ErrPinMismatch) {
		t.Fatalf("wrong root pin: got %v, want ErrPinMismatch", err)
	}
	if _, err := ca.VerifyServerPin([]*x509.Certificate{gateLeaf.Cert, inter.Cert, root.Cert}, ca.SPKIPin(inter.Cert), interP, td, baseTime); !errors.Is(err, ca.ErrPinMismatch) {
		t.Fatalf("intermediate pin accepted as root: got %v, want ErrPinMismatch", err)
	}
	if _, err := ca.VerifyServerPin([]*x509.Certificate{evilGateLeaf.Cert, evilInter.Cert, root.Cert}, pin, interP, td, baseTime); !errors.Is(err, ca.ErrUntrustedChain) {
		t.Fatalf("injected pinned root with evil leaf: got %v, want ErrUntrustedChain", err)
	}
	if _, err := ca.VerifyServerPin([]*x509.Certificate{nodeLeaf.Cert, inter.Cert, root.Cert}, pin, interP, td, baseTime); !errors.Is(err, ca.ErrUnexpectedSVIDKind) {
		t.Fatalf("non-gate leaf: got %v, want ErrUnexpectedSVIDKind", err)
	}
	if _, err := ca.VerifyServerPin([]*x509.Certificate{gateLeaf.Cert, inter.Cert, root.Cert}, "sha256:ZZZZ", interP, td, baseTime); !errors.Is(err, ca.ErrInvalidPin) {
		t.Fatalf("bad pin format: got %v, want ErrInvalidPin", err)
	}
}

type scriptedRand struct {
	stream []byte
	pos    int
}

func (s *scriptedRand) Uint64() uint64     { return 0 }
func (s *scriptedRand) Int64N(int64) int64 { return 0 }
func (s *scriptedRand) Fill(p []byte) {
	for i := range p {
		p[i] = s.stream[s.pos%len(s.stream)]
		s.pos++
	}
}

func TestJoinTokensRejectionSamplingAndCAS(t *testing.T) {
	// Bytes 252..255 must be skipped so alphabet mapping is strictly unbiased (36*7 = 252).
	sr := &scriptedRand{stream: []byte{252, 253, 254, 255, 0, 35, 36, 251}}
	creator := "spiffe://cluster.local/user/admin"
	td := mustTD(t, "cluster.local")
	pkiRoot, pkiInter, _ := mustPKI(t, td, 71, baseTime)
	pinned := []string{ca.SPKISHA256Hex(pkiInter.Cert)}
	raw, rec, err := ca.GenerateJoinToken("worker-1", creator, pinned, 0, false, baseTime, sr)
	if err != nil {
		t.Fatalf("GenerateJoinToken: %v", err)
	}
	id, gotP, sec, err := ca.ParseJoinToken(raw)
	if err != nil {
		t.Fatalf("ParseJoinToken: %v", err)
	}
	// First 6 accepted bytes cycle [0, 35, 36, 251] -> mod 36 = [0, 35, 0, 35] -> "0z0z0z".
	if id != "0z0z0z" || len(sec) != 32 || len(raw) != ca.MinJoinTokenLen || len(gotP) != 1 || gotP[0] != pinned[0] {
		t.Fatalf("rejection sampling mismatch: id=%q len(sec)=%d len(raw)=%d", id, len(sec), len(raw))
	}
	if !rec.ExpiresAt.Equal(baseTime.Add(ca.DefaultJoinTokenTTL)) {
		t.Fatalf("default TTL mismatch: expiresAt=%s", rec.ExpiresAt)
	}
	if !ca.VerifyJoinTokenSecret(rec, pinned, sec) {
		t.Fatal("VerifyJoinTokenSecret returned false for valid secret")
	}
	flipped := "1" + sec[1:]
	if sec[0] == '1' {
		flipped = "2" + sec[1:]
	}
	if ca.VerifyJoinTokenSecret(rec, pinned, flipped) {
		t.Fatal("VerifyJoinTokenSecret returned true for flipped secret")
	}

	// Encoded record must not contain plaintext secret.
	encoded, err := ca.EncodeJoinToken(rec)
	if err != nil {
		t.Fatalf("EncodeJoinToken: %v", err)
	}
	if bytes.Contains(encoded, []byte(sec)) || bytes.Contains(encoded, []byte(raw)) {
		t.Fatal("encoded join token record leaked plaintext secret")
	}

	// Parse errors must never leak secret bytes.
	sentinelSecret := "supersecretvalue1234567890abcdef"
	for _, bad := range []string{
		"ntj2.abc123." + sentinelSecret,
		"ntj1.abc123." + pinned[0] + "." + sentinelSecret,
		"ntj2.ABC123." + pinned[0] + "." + sentinelSecret,
		"ntj2.abc123." + pinned[0] + "." + sentinelSecret + "x",
		"ntj2.abc123-" + pinned[0] + "." + sentinelSecret,
	} {
		_, _, _, err := ca.ParseJoinToken(bad)
		if !errors.Is(err, ca.ErrInvalidJoinToken) {
			t.Fatalf("bad token: got %v, want ErrInvalidJoinToken", err)
		}
		if strings.Contains(err.Error(), sentinelSecret) {
			t.Fatalf("ParseJoinToken error leaked secret: %q", err.Error())
		}
	}

	// Reject invalid generation arguments.
	rng := sim.NewDetRand(7)
	if _, _, err := ca.GenerateJoinToken("", creator, pinned, 0, false, baseTime, rng); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("empty boundNode: got %v", err)
	}
	if _, _, err := ca.GenerateJoinToken(strings.Repeat("n", 64), creator, pinned, 0, false, baseTime, rng); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("64B boundNode: got %v", err)
	}
	if _, _, err := ca.GenerateJoinToken("n1", creator, pinned, 59*time.Second, false, baseTime, rng); !errors.Is(err, ca.ErrInvalidTTL) {
		t.Fatalf("too short TTL: got %v", err)
	}
	if _, _, err := ca.GenerateJoinToken("n1", creator, pinned, 24*time.Hour+time.Second, false, baseTime, rng); !errors.Is(err, ca.ErrInvalidTTL) {
		t.Fatalf("too long TTL: got %v", err)
	}

	ctx := context.Background()
	st := mustEncryptedStore(t, memstore.New(), 72, nil)
	if _, _, err := ca.InitCA(ctx, st, td, pkiRoot, pkiInter); err != nil {
		t.Fatalf("InitCA: %v", err)
	}
	if _, err := ca.PutJoinToken(ctx, st, rec); err != nil {
		t.Fatalf("PutJoinToken: %v", err)
	}
	if _, err := ca.PutJoinToken(ctx, st, rec); !errors.Is(err, ca.ErrConflict) {
		t.Fatalf("duplicate PutJoinToken: got %v, want ErrConflict", err)
	}

	// Rejected attempts must leave token unused.
	if _, err := ca.ConsumeJoinToken(ctx, st, ca.FormatJoinToken(id, pinned, flipped), "worker-1", "abcd", baseTime); !errors.Is(err, ca.ErrInvalidJoinToken) {
		t.Fatalf("wrong secret: got %v", err)
	}
	if _, err := ca.ConsumeJoinToken(ctx, st, raw, "worker-2", "abcd", baseTime); !errors.Is(err, ca.ErrJoinTokenNodeMismatch) {
		t.Fatalf("wrong node: got %v", err)
	}
	if _, err := ca.ConsumeJoinToken(ctx, st, raw, "worker-1", "abcd", rec.ExpiresAt); !errors.Is(err, ca.ErrJoinTokenExpired) {
		t.Fatalf("expired at boundary: got %v", err)
	}

	// Pre-existing /sys/nodes/worker-1 blocks consume when replaceExisting == false without consuming token.
	nKey, _ := (keyspace.Key{Family: keyspace.FamilyNode, Node: "worker-1"}).Encode()
	_, _, err = st.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: nKey, Value: []byte(`{"$lkal":"0.1"}`)}})
	if err != nil {
		t.Fatalf("seed node key: %v", err)
	}
	if _, err := ca.ConsumeJoinToken(ctx, st, raw, "worker-1", "abcd", baseTime); !errors.Is(err, ca.ErrNodeAlreadyExists) {
		t.Fatalf("existing node replaceExisting=false: got %v, want ErrNodeAlreadyExists", err)
	}
	stillUnused, ok, err := ca.GetJoinToken(ctx, st, id)
	if err != nil || !ok || stillUnused.Used {
		t.Fatalf("token should remain unused after ErrNodeAlreadyExists: %+v err=%v", stillUnused, err)
	}

	// replaceExisting == true succeeds even when /sys/nodes/worker-1 exists.
	rawRep, recRep, err := ca.GenerateJoinToken("worker-1", creator, pinned, 5*time.Minute, true, baseTime, rng)
	if err != nil {
		t.Fatalf("GenerateJoinToken replaceExisting: %v", err)
	}
	if _, err := ca.PutJoinToken(ctx, st, recRep); err != nil {
		t.Fatalf("PutJoinToken replaceExisting: %v", err)
	}
	if _, err := ca.ConsumeJoinToken(ctx, st, rawRep, "worker-1", "0123deadbeef", baseTime.Add(time.Second)); err != nil {
		t.Fatalf("ConsumeJoinToken replaceExisting=true: %v", err)
	}

	// Remove node key and race 16 goroutines on the first token: strictly 1 winner.
	_, _, _ = st.Txn(ctx, nil, []store.Op{{Type: store.OpDelete, Key: nKey}})
	const workers = 16
	start := make(chan struct{})
	var wins atomic.Int32
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			_, cErr := ca.ConsumeJoinToken(ctx, st, raw, "worker-1", "deadbeef", baseTime.Add(2*time.Second))
			if cErr == nil {
				wins.Add(1)
			}
			errs[idx] = cErr
		}(i)
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("concurrent ConsumeJoinToken wins = %d, want 1 (errs=%v)", wins.Load(), errs)
	}

	listed, _, err := ca.ListJoinTokens(ctx, st)
	if err != nil || len(listed) != 2 {
		t.Fatalf("ListJoinTokens: len=%d err=%v", len(listed), err)
	}
	if err := ca.DeleteJoinToken(ctx, st, id); err != nil {
		t.Fatalf("DeleteJoinToken: %v", err)
	}
	if _, exists, err := ca.GetJoinToken(ctx, st, id); err != nil || exists {
		t.Fatalf("expected deleted token absent: exists=%v err=%v", exists, err)
	}
}

func runTLS13Handshake(t *testing.T, netSim *sim.MemNet, addr string, srvCert, cliCert tls.Certificate, bundle ca.BundleRecord, td identity.TrustDomain, now time.Time) error {
	t.Helper()
	verifyPeer := func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		chain := make([]*x509.Certificate, len(rawCerts))
		for i, der := range rawCerts {
			c, err := x509.ParseCertificate(der)
			if err != nil {
				return err
			}
			chain[i] = c
		}
		_, err := ca.VerifyX509SVIDWithBundle(chain, bundle, td, now)
		return err
	}

	ln, err := netSim.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()

	srvErrCh := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			srvErrCh <- err
			return
		}
		defer func() { _ = conn.Close() }()
		tc := tls.Server(conn, &tls.Config{
			MinVersion:             tls.VersionTLS13,
			MaxVersion:             tls.VersionTLS13,
			SessionTicketsDisabled: true,
			Certificates:           []tls.Certificate{srvCert},
			ClientAuth:             tls.RequireAnyClientCert,
			VerifyPeerCertificate:  verifyPeer,
			Time:                   func() time.Time { return now },
		})
		if err := tc.Handshake(); err != nil {
			srvErrCh <- err
			return
		}
		_, err = tc.Write([]byte{1})
		srvErrCh <- err
	}()

	conn, err := netSim.DialContext(context.Background(), "tcp", addr)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	cli := tls.Client(conn, &tls.Config{
		MinVersion:            tls.VersionTLS13,
		MaxVersion:            tls.VersionTLS13,
		Certificates:          []tls.Certificate{cliCert},
		InsecureSkipVerify:    true,
		VerifyPeerCertificate: verifyPeer,
		Time:                  func() time.Time { return now },
	})
	cliErr := cli.Handshake()
	if cliErr == nil {
		var b [1]byte
		_, cliErr = cli.Read(b[:])
	}
	_ = cli.Close()
	srvErr := <-srvErrCh
	return errors.Join(cliErr, srvErr)
}

func makeTLSCert(t *testing.T, issued ca.IssuedCert, key crypto.Signer) tls.Certificate {
	t.Helper()
	keyPEM, err := ca.EncodePrivateKeyPEM(key)
	if err != nil {
		t.Fatalf("EncodePrivateKeyPEM: %v", err)
	}
	cert, err := tls.X509KeyPair([]byte(issued.ChainPEM), []byte(keyPEM))
	if err != nil {
		t.Fatalf("tls.X509KeyPair: %v", err)
	}
	return cert
}

func TestFourPhaseRootAndIntermediateRotationWithTLS13(t *testing.T) {
	ctx := context.Background()
	td := mustTD(t, "cluster.local")
	clock := sim.NewFakeClock(baseTime)
	netSim := sim.NewMemNetWithClock(clock)
	st := mustEncryptedStore(t, memstore.New(), 11, nil)

	root1, inter1, rng := mustPKI(t, td, 10, clock.Now())
	bundle, _, err := ca.InitCA(ctx, st, td, root1, inter1)
	if err != nil || bundle.Generation != 1 || len(bundle.ActiveIntermediates) != 1 || bundle.ActiveIntermediates[0].ID != inter1.ID {
		t.Fatalf("InitCA: b=%+v err=%v", bundle, err)
	}
	if _, _, err := ca.InitCA(ctx, st, td, root1, inter1); !errors.Is(err, ca.ErrConflict) {
		t.Fatalf("re-InitCA: got %v, want ErrConflict", err)
	}

	// Cannot prune the sole active root or sole active intermediate.
	if _, _, err := ca.PruneRoot(ctx, st, root1.ID); !errors.Is(err, ca.ErrBundleLastRoot) {
		t.Fatalf("prune sole root: got %v, want ErrBundleLastRoot", err)
	}
	if _, err := ca.PruneIntermediate(ctx, st, inter1.ID); !errors.Is(err, ca.ErrBundleLastIntermediate) {
		t.Fatalf("prune sole intermediate: got %v, want ErrBundleLastIntermediate", err)
	}

	gateID, _ := ca.NewSVID(td, ca.KindGate, "", "gate-0")
	nodeID, _ := ca.NewSVID(td, ca.KindNode, "", "node-0")
	gateKey1, nodeKey1 := mustP256Key(t, rng), mustP256Key(t, rng)
	gateCSR1, _ := ca.CreateCSR(gateID, gateKey1, rng)
	nodeCSR1, _ := ca.CreateCSR(nodeID, nodeKey1, rng)
	oldGateLeaf, _ := ca.IssueLeafFromCSR(gateCSR1, td, inter1, 2*time.Hour, nil, nil, clock.Now(), rng)
	oldNodeLeaf, _ := ca.IssueLeafFromCSR(nodeCSR1, td, inter1, 2*time.Hour, nil, nil, clock.Now(), rng)
	oldGateTLS := makeTLSCert(t, oldGateLeaf, gateKey1)
	oldNodeTLS := makeTLSCert(t, oldNodeLeaf, nodeKey1)

	// Intermediate CA 4-phase rotation under root1 updates activeIntermediates and generation (1 -> 2 -> 3 -> 4).
	inter1b, err := ca.GenerateIntermediateCA("inter-1b", td, root1, clock.Now(), rng)
	if err != nil {
		t.Fatalf("GenerateIntermediateCA inter-1b: %v", err)
	}
	if _, err := ca.PrepareIntermediate(ctx, st, td, inter1b); err != nil {
		t.Fatalf("PrepareIntermediate: %v", err)
	}
	if bPrepInter, _, err := ca.GetBundle(ctx, st); err != nil || bPrepInter.Generation != 2 || len(bPrepInter.ActiveIntermediates) != 2 || bPrepInter.ActiveIntermediates[1].State != ca.StateVerifying {
		t.Fatalf("bundle after PrepareIntermediate: %+v err=%v", bPrepInter, err)
	}
	if _, err := ca.PromoteSigner(ctx, st, ca.RoleIntermediate, inter1.ID, inter1b.ID); err != nil {
		t.Fatalf("PromoteSigner intermediate: %v", err)
	}
	bInterOverlap, _, err := ca.GetBundle(ctx, st)
	if err != nil || bInterOverlap.Generation != 3 || bInterOverlap.ActiveIntermediates[0].State != ca.StateRetiring || bInterOverlap.ActiveIntermediates[1].State != ca.StateActive {
		t.Fatalf("bundle after PromoteSigner intermediate: %+v err=%v", bInterOverlap, err)
	}
	newInterGateKey := mustP256Key(t, rng)
	newInterGateCSR, _ := ca.CreateCSR(gateID, newInterGateKey, rng)
	newInterGateLeaf, err := ca.IssueLeafFromCSR(newInterGateCSR, td, inter1b, 2*time.Hour, nil, nil, clock.Now(), rng)
	if err != nil {
		t.Fatalf("issue gate under inter-1b: %v", err)
	}
	newInterNodeKey := mustP256Key(t, rng)
	newInterNodeCSR, _ := ca.CreateCSR(nodeID, newInterNodeKey, rng)
	newInterNodeLeaf, err := ca.IssueLeafFromCSR(newInterNodeCSR, td, inter1b, 2*time.Hour, nil, nil, clock.Now(), rng)
	if err != nil {
		t.Fatalf("issue under inter-1b: %v", err)
	}
	newInterGateTLS := makeTLSCert(t, newInterGateLeaf, newInterGateKey)
	newInterNodeTLS := makeTLSCert(t, newInterNodeLeaf, newInterNodeKey)
	if err := runTLS13Handshake(t, netSim, "inter-overlap:443", oldGateTLS, newInterNodeTLS, bInterOverlap, td, clock.Now()); err != nil {
		t.Fatalf("TLS 1.3 handshake during intermediate overlap failed: %v", err)
	}
	if _, err := ca.PruneIntermediate(ctx, st, inter1.ID); err != nil {
		t.Fatalf("PruneIntermediate: %v", err)
	}
	bInterPruned, _, err := ca.GetBundle(ctx, st)
	if err != nil || bInterPruned.Generation != 4 || len(bInterPruned.ActiveIntermediates) != 1 || bInterPruned.ActiveIntermediates[0].ID != inter1b.ID {
		t.Fatalf("bundle after PruneIntermediate: %+v err=%v", bInterPruned, err)
	}
	// Revoked intermediate inter-1 must be rejected immediately without rotating root-1.
	if err := runTLS13Handshake(t, netSim, "inter-revoked-srv:443", oldGateTLS, newInterNodeTLS, bInterPruned, td, clock.Now()); !errors.Is(err, ca.ErrIntermediateNotAllowed) {
		t.Fatalf("expected pruned intermediate server leaf rejected with ErrIntermediateNotAllowed, got: %v", err)
	}
	if err := runTLS13Handshake(t, netSim, "inter-revoked-cli:443", newInterGateTLS, oldNodeTLS, bInterPruned, td, clock.Now()); !errors.Is(err, ca.ErrIntermediateNotAllowed) {
		t.Fatalf("expected pruned intermediate client leaf rejected with ErrIntermediateNotAllowed, got: %v", err)
	}
	if err := runTLS13Handshake(t, netSim, "inter-active-ok:443", newInterGateTLS, newInterNodeTLS, bInterPruned, td, clock.Now()); err != nil {
		t.Fatalf("active inter-1b TLS 1.3 handshake failed under unchanged root-1: %v", err)
	}

	// Phase 1: Prepare Root 2 (verifying), generation -> 5.
	root2, err := ca.GenerateRootCA("root-2", td, clock.Now(), rng)
	if err != nil {
		t.Fatalf("GenerateRootCA root-2: %v", err)
	}
	inter2, err := ca.GenerateIntermediateCA("inter-2", td, root2, clock.Now(), rng)
	if err != nil {
		t.Fatalf("GenerateIntermediateCA inter-2: %v", err)
	}
	b5, _, err := ca.PrepareRoot(ctx, st, root2)
	if err != nil || b5.Generation != 5 || len(b5.Roots) != 2 {
		t.Fatalf("PrepareRoot: gen=%d len=%d err=%v", b5.Generation, len(b5.Roots), err)
	}
	if b5.Roots[0].ID != "root-1" || b5.Roots[0].State != ca.StateActive || b5.Roots[1].ID != "root-2" || b5.Roots[1].State != ca.StateVerifying {
		t.Fatalf("unexpected phase 1 root states: %+v", b5.Roots)
	}
	if _, _, err := ca.PruneRoot(ctx, st, "root-2"); !errors.Is(err, ca.ErrInvalidStateTransition) {
		t.Fatalf("prune verifying root: got %v, want ErrInvalidStateTransition", err)
	}
	if _, _, err := ca.PruneRoot(ctx, st, "root-1"); !errors.Is(err, ca.ErrInvalidStateTransition) {
		t.Fatalf("prune active root: got %v, want ErrInvalidStateTransition", err)
	}

	// Phase 2: Promote Root 2 -> generation 6, Prepare inter-2 -> generation 7, Promote inter-2 -> generation 8.
	if _, err := ca.PromoteSigner(ctx, st, ca.RoleRoot, "root-1", "root-2"); err != nil {
		t.Fatalf("PromoteSigner root: %v", err)
	}
	if _, err := ca.PrepareIntermediate(ctx, st, td, inter2); err != nil {
		t.Fatalf("PrepareIntermediate inter-2: %v", err)
	}
	if _, err := ca.PromoteSigner(ctx, st, ca.RoleIntermediate, inter1b.ID, inter2.ID); err != nil {
		t.Fatalf("PromoteSigner inter-2: %v", err)
	}
	b8, _, err := ca.GetBundle(ctx, st)
	if err != nil || b8.Generation != 8 {
		t.Fatalf("GetBundle phase 2: gen=%d err=%v", b8.Generation, err)
	}

	gateKey2, nodeKey2 := mustP256Key(t, rng), mustP256Key(t, rng)
	gateCSR2, _ := ca.CreateCSR(gateID, gateKey2, rng)
	nodeCSR2, _ := ca.CreateCSR(nodeID, nodeKey2, rng)
	newGateLeaf, _ := ca.IssueLeafFromCSR(gateCSR2, td, inter2, 4*time.Hour, nil, nil, clock.Now(), rng)
	newNodeLeaf, _ := ca.IssueLeafFromCSR(nodeCSR2, td, inter2, 4*time.Hour, nil, nil, clock.Now(), rng)
	newGateTLS := makeTLSCert(t, newGateLeaf, gateKey2)
	newNodeTLS := makeTLSCert(t, newNodeLeaf, nodeKey2)

	// Cross-CA TLS 1.3 handshakes both succeed during overlap (inter-1b under root-1 <-> inter-2 under root-2).
	if err := runTLS13Handshake(t, netSim, "old-srv-new-cli:443", newInterGateTLS, newNodeTLS, b8, td, clock.Now()); err != nil {
		t.Fatalf("old server / new client overlap failed: %v", err)
	}
	if err := runTLS13Handshake(t, netSim, "new-srv-old-cli:443", newGateTLS, newInterNodeTLS, b8, td, clock.Now()); err != nil {
		t.Fatalf("new server / old client overlap failed: %v", err)
	}

	// Phase 3: Drain check.
	if ca.IsDrained(newInterGateLeaf.NotAfter, newInterGateLeaf.NotAfter.Add(ca.DefaultDrainMargin-time.Second), ca.DefaultDrainMargin) {
		t.Fatal("IsDrained returned true before drain margin elapsed")
	}
	if !ca.IsDrained(newInterGateLeaf.NotAfter, newInterGateLeaf.NotAfter.Add(ca.DefaultDrainMargin), ca.DefaultDrainMargin) {
		t.Fatal("IsDrained returned false at drain margin boundary")
	}

	// Phase 4: Prune Root 1 -> generation 9, Prune inter-1b -> generation 10.
	b9, _, err := ca.PruneRoot(ctx, st, "root-1")
	if err != nil || b9.Generation != 9 || len(b9.Roots) != 1 || b9.Roots[0].ID != "root-2" {
		t.Fatalf("PruneRoot: %+v err=%v", b9, err)
	}
	if _, exists, err := ca.GetSigner(ctx, st, "root-1"); err != nil || exists {
		t.Fatalf("root-1 signer should be deleted: exists=%v err=%v", exists, err)
	}
	if _, err := ca.PruneIntermediate(ctx, st, inter1b.ID); err != nil {
		t.Fatalf("PruneIntermediate inter-1b: %v", err)
	}
	b10, _, err := ca.GetBundle(ctx, st)
	if err != nil || b10.Generation != 10 || len(b10.ActiveIntermediates) != 1 || b10.ActiveIntermediates[0].ID != inter2.ID {
		t.Fatalf("GetBundle after phase 4: %+v err=%v", b10, err)
	}

	// New leaf <-> new leaf succeeds; old leaf is rejected even before its TTL expires.
	if err := runTLS13Handshake(t, netSim, "new-only:443", newGateTLS, newNodeTLS, b10, td, clock.Now()); err != nil {
		t.Fatalf("new-only TLS 1.3 failed after prune: %v", err)
	}
	if err := runTLS13Handshake(t, netSim, "old-cli-rejected:443", newGateTLS, newInterNodeTLS, b10, td, clock.Now()); !errors.Is(err, ca.ErrUntrustedChain) {
		t.Fatalf("expected old-CA client leaf rejected with ErrUntrustedChain after prune, got: %v", err)
	}
	if err := runTLS13Handshake(t, netSim, "old-srv-rejected:443", newInterGateTLS, newNodeTLS, b10, td, clock.Now()); !errors.Is(err, ca.ErrUntrustedChain) {
		t.Fatalf("expected old-CA server leaf rejected with ErrUntrustedChain after prune, got: %v", err)
	}
	if _, err := ca.VerifyX509SVIDWithBundle([]*x509.Certificate{newInterGateLeaf.Cert, inter1b.Cert}, b10, td, clock.Now()); !errors.Is(err, ca.ErrUntrustedChain) {
		t.Fatalf("old-CA leaf verify after prune: got %v, want ErrUntrustedChain", err)
	}

	// Bundle activeIntermediates cap (max 4).
	for _, id := range []string{"inter-3", "inter-4", "inter-5"} {
		ic, err := ca.GenerateIntermediateCA(id, td, root2, clock.Now(), rng)
		if err != nil {
			t.Fatalf("GenerateIntermediateCA %s: %v", id, err)
		}
		if _, err := ca.PrepareIntermediate(ctx, st, td, ic); err != nil {
			t.Fatalf("PrepareIntermediate %s: %v", id, err)
		}
	}
	ic6, _ := ca.GenerateIntermediateCA("inter-6", td, root2, clock.Now(), rng)
	if _, err := ca.PrepareIntermediate(ctx, st, td, ic6); !errors.Is(err, ca.ErrBundleFull) {
		t.Fatalf("5th intermediate: got %v, want ErrBundleFull", err)
	}

	// Bundle root cap (max 4).
	for _, id := range []string{"root-3", "root-4", "root-5"} {
		r, err := ca.GenerateRootCA(id, td, clock.Now(), rng)
		if err != nil {
			t.Fatalf("GenerateRootCA %s: %v", id, err)
		}
		if _, _, err := ca.PrepareRoot(ctx, st, r); err != nil {
			t.Fatalf("PrepareRoot %s: %v", id, err)
		}
	}
	r6, _ := ca.GenerateRootCA("root-6", td, clock.Now(), rng)
	if _, _, err := ca.PrepareRoot(ctx, st, r6); !errors.Is(err, ca.ErrBundleFull) {
		t.Fatalf("5th root: got %v, want ErrBundleFull", err)
	}
}

func TestSchemasCanonicalRoundTripAndSecretSafety(t *testing.T) {
	td := mustTD(t, "cluster.local")
	root, inter, rng := mustPKI(t, td, 20, baseTime)
	r1, err := ca.RootEntryFromMaterial(root, 20, ca.StateActive)
	if err != nil {
		t.Fatalf("RootEntryFromMaterial: %v", err)
	}
	rootB, _ := ca.GenerateRootCA("alpha", td, baseTime, rng)
	r2, _ := ca.RootEntryFromMaterial(rootB, 10, ca.StateVerifying)
	i1, err := ca.IntermediateEntryFromMaterial(inter, 20, ca.StateActive)
	if err != nil {
		t.Fatalf("IntermediateEntryFromMaterial: %v", err)
	}
	interB, _ := ca.GenerateIntermediateCA("beta-inter", td, rootB, baseTime, rng)
	i2, _ := ca.IntermediateEntryFromMaterial(interB, 10, ca.StateVerifying)

	// Bundle round-trip sorts decoded Roots and ActiveIntermediates by Order and rejects non-canonical whitespace / extra fields.
	bRaw, err := ca.EncodeBundle(ca.BundleRecord{
		TrustDomain:         td,
		Generation:          2,
		Roots:               []ca.BundleRoot{r1, r2},
		ActiveIntermediates: []ca.BundleIntermediate{i1, i2},
	})
	if err != nil {
		t.Fatalf("EncodeBundle: %v", err)
	}
	if bytes.Contains(bRaw, []byte("PRIVATE KEY")) {
		t.Fatal("bundle contains private key text")
	}
	bDec, err := ca.DecodeBundle(bRaw, 7)
	if err != nil {
		t.Fatalf("DecodeBundle: %v", err)
	}
	if len(bDec.Roots) != 2 || bDec.Roots[0].ID != "alpha" || bDec.Roots[1].ID != "root-1" || bDec.ModRev != 7 {
		t.Fatalf("unexpected decoded bundle root order: %+v", bDec)
	}
	if len(bDec.ActiveIntermediates) != 2 || bDec.ActiveIntermediates[0].ID != "beta-inter" || bDec.ActiveIntermediates[1].ID != "inter-1" {
		t.Fatalf("unexpected decoded bundle intermediate order: %+v", bDec.ActiveIntermediates)
	}
	// Bundle without activeIntermediates must be rejected.
	if _, err := ca.EncodeBundle(ca.BundleRecord{TrustDomain: td, Generation: 1, Roots: []ca.BundleRoot{r1}}); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("bundle without activeIntermediates: got %v, want ErrInvalidInput", err)
	}
	if _, err := ca.DecodeBundle(append([]byte(" "), bRaw...), 7); !errors.Is(err, ca.ErrCorruptRecord) {
		t.Fatalf("non-canonical bundle whitespace: got %v", err)
	}
	// Inject closed-record extra field keyPEM.
	injected := bytes.Replace(bRaw, []byte(`"generation":2`), []byte(`"generation":2,"keyPEM":"secret"`), 1)
	if _, err := ca.DecodeBundle(injected, 7); !errors.Is(err, ca.ErrCorruptRecord) {
		t.Fatalf("bundle extra keyPEM field: got %v, want ErrCorruptRecord", err)
	}

	// Signer round-trip for root and intermediate + zero keyPEM leakage on error.
	for _, orig := range []ca.SignerMaterial{root, inter} {
		sr := orig.ToRecord(ca.StateActive)
		raw, err := ca.EncodeSigner(sr)
		if err != nil {
			t.Fatalf("EncodeSigner(%s): %v", sr.ID, err)
		}
		dec, err := ca.DecodeSigner(sr.ID, raw, 9)
		if err != nil {
			t.Fatalf("DecodeSigner(%s): %v", sr.ID, err)
		}
		mat, err := dec.ToMaterial(sr.ID)
		if err != nil || mat.Cert.SerialNumber.Cmp(orig.Cert.SerialNumber) != 0 {
			t.Fatalf("ToMaterial(%s): %v", sr.ID, err)
		}
	}
	fakeKeyBody := "MIGHAgEAMBMGByqGSM49AgEGSECRETKEYMATERIAL"
	badSigner := root.ToRecord(ca.StateActive)
	badSigner.KeyPEM = "-----BEGIN PRIVATE KEY-----\n" + fakeKeyBody + "\n-----END PRIVATE KEY-----\n"
	if _, err := ca.EncodeSigner(badSigner); err == nil || strings.Contains(err.Error(), fakeKeyBody) {
		t.Fatalf("EncodeSigner error missing or leaked key material: %v", err)
	}
	if _, err := ca.DecodeSigner("root-1", []byte(`{"$lkal":"0.1","keyPEM":"`+fakeKeyBody+`"}`), 1); !errors.Is(err, ca.ErrCorruptRecord) || strings.Contains(err.Error(), fakeKeyBody) {
		t.Fatalf("DecodeSigner error wrong or leaked key material: %v", err)
	}

	// CSR round-trip and CAS transition guards.
	nodeID, _ := ca.NewSVID(td, ca.KindNode, "", "n1")
	csrPEM, _ := ca.CreateCSR(nodeID, mustP256Key(t, rng), rng)
	issued, _ := ca.IssueLeafFromCSR(csrPEM, td, inter, time.Hour, nil, nil, baseTime, rng)
	csrRec := ca.CSRRecord{
		ID:                "0123456789abcdef0123456789abcdef",
		Requester:         "bootstrap:abc123",
		RequestedSpiffeID: nodeID.String(),
		CSRPEM:            string(csrPEM),
		TTLSeconds:        3600,
		State:             ca.CSRPending,
		CreatedAt:         baseTime,
		ExpiresAt:         baseTime.Add(time.Hour),
	}
	csrRaw, err := ca.EncodeCSR(csrRec)
	if err != nil {
		t.Fatalf("EncodeCSR pending: %v", err)
	}
	if _, err := ca.DecodeCSR(csrRec.ID, csrRaw, 3); err != nil {
		t.Fatalf("DecodeCSR pending: %v", err)
	}
	badPending := csrRec
	badPending.CertChainPEM = issued.ChainPEM
	badPending.SerialHex = issued.SerialHex
	if _, err := ca.EncodeCSR(badPending); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("pending CSR with certChainPEM: got %v", err)
	}

	st := memstore.New()
	ctx := context.Background()
	rev, err := ca.PutCSR(ctx, st, csrRec)
	if err != nil {
		t.Fatalf("PutCSR: %v", err)
	}
	curCSR, ok, err := ca.GetCSR(ctx, st, csrRec.ID)
	if err != nil || !ok || curCSR.ModRev != rev {
		t.Fatalf("GetCSR: ok=%v rev=%d err=%v", ok, curCSR.ModRev, err)
	}
	issuedCSR := curCSR
	issuedCSR.State = ca.CSRIssued
	issuedCSR.CertChainPEM = issued.ChainPEM
	issuedCSR.SerialHex = issued.SerialHex
	issuedCSR.DecidedBy = "spiffe://cluster.local/user/admin"
	rev2, err := ca.TransitionCSR(ctx, st, curCSR, issuedCSR)
	if err != nil {
		t.Fatalf("TransitionCSR pending->issued: %v", err)
	}
	issuedCSR.ModRev = rev2
	denied := issuedCSR
	denied.State = ca.CSRDenied
	denied.CertChainPEM = ""
	denied.SerialHex = ""
	if _, err := ca.TransitionCSR(ctx, st, issuedCSR, denied); !errors.Is(err, ca.ErrInvalidStateTransition) {
		t.Fatalf("terminal CSR transition: got %v, want ErrInvalidStateTransition", err)
	}

	// JoinToken schema round-trip for both unused and used states.
	_, jt, _ := ca.GenerateJoinToken("n1", "spiffe://cluster.local/user/admin", []string{strings.Repeat("a", 64)}, 10*time.Minute, false, baseTime, rng)
	jtRaw, err := ca.EncodeJoinToken(jt)
	if err != nil {
		t.Fatalf("EncodeJoinToken unused: %v", err)
	}
	if dec, err := ca.DecodeJoinToken(jt.TokenID, jtRaw, 1); err != nil || dec.Used || dec.ReplaceExisting {
		t.Fatalf("DecodeJoinToken unused: %+v err=%v", dec, err)
	}
	jtUsed := jt
	jtUsed.Used = true
	jtUsed.ReplaceExisting = true
	jtUsed.ConsumedAt = baseTime.Add(time.Minute)
	jtUsed.ConsumedSerialHex = issued.SerialHex
	jtUsedRaw, err := ca.EncodeJoinToken(jtUsed)
	if err != nil {
		t.Fatalf("EncodeJoinToken used: %v", err)
	}
	if dec, err := ca.DecodeJoinToken(jt.TokenID, jtUsedRaw, 2); err != nil || !dec.Used || !dec.ReplaceExisting || dec.ConsumedSerialHex != issued.SerialHex {
		t.Fatalf("DecodeJoinToken used: %+v err=%v", dec, err)
	}
}

func TestRenewalDelayAndBackoff(t *testing.T) {
	if d := ca.NextRenewalDelay(baseTime, baseTime, sim.NewDetRand(1)); d != 0 {
		t.Fatalf("zero lifetime delay = %s, want 0", d)
	}
	if d := ca.NextRenewalDelay(baseTime, baseTime.Add(-time.Minute), sim.NewDetRand(1)); d != 0 {
		t.Fatalf("negative lifetime delay = %s, want 0", d)
	}

	for _, life := range []time.Duration{time.Hour, 4 * time.Hour, 12 * time.Hour, 24 * time.Hour} {
		rng := sim.NewDetRand(42)
		minBound := life * 45 / 100
		maxBound := life * 55 / 100
		half := life / 2
		sawBelow, sawAbove := false, false
		for range 500 {
			d := ca.NextRenewalDelay(baseTime, baseTime.Add(life), rng)
			if d < minBound || d > maxBound {
				t.Fatalf("life=%s delay=%s outside [%s, %s]", life, d, minBound, maxBound)
			}
			if d < half {
				sawBelow = true
			}
			if d > half {
				sawAbove = true
			}
		}
		if !sawBelow || !sawAbove {
			t.Fatalf("life=%s jitter did not cover both sides of 50%%", life)
		}
	}

	// Deterministic replay with equal seed.
	d1 := ca.NextRenewalDelay(baseTime, baseTime.Add(4*time.Hour), sim.NewDetRand(99))
	d2 := ca.NextRenewalDelay(baseTime, baseTime.Add(4*time.Hour), sim.NewDetRand(99))
	if d1 != d2 {
		t.Fatalf("NextRenewalDelay not deterministic: %s != %s", d1, d2)
	}

	wantBases := []struct {
		attempt int
		base    time.Duration
	}{
		{-1, 5 * time.Second},
		{0, 5 * time.Second},
		{1, 10 * time.Second},
		{2, 20 * time.Second},
		{3, 40 * time.Second},
		{4, 80 * time.Second},
		{5, 160 * time.Second},
		{6, 5 * time.Minute},
		{10, 5 * time.Minute},
		{100, 5 * time.Minute},
	}
	rng := sim.NewDetRand(77)
	for _, tc := range wantBases {
		d := ca.RenewalBackoff(tc.attempt, rng)
		maxAllowed := tc.base + tc.base/10
		if d < tc.base || d > maxAllowed {
			t.Fatalf("attempt=%d backoff=%s outside [%s, %s]", tc.attempt, d, tc.base, maxAllowed)
		}
	}
}

func runBootstrapTLS13Handshake(t *testing.T, netSim *sim.MemNet, addr string, srvCert tls.Certificate, pin string, pinnedP []string, td identity.TrustDomain, now time.Time) (ca.ParsedSVID, error) {
	t.Helper()
	ln, err := netSim.Listen("tcp", addr)
	if err != nil {
		return ca.ParsedSVID{}, err
	}
	defer func() { _ = ln.Close() }()

	srvErrCh := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			srvErrCh <- err
			return
		}
		defer func() { _ = conn.Close() }()
		tc := tls.Server(conn, &tls.Config{
			MinVersion:             tls.VersionTLS13,
			MaxVersion:             tls.VersionTLS13,
			SessionTicketsDisabled: true,
			Certificates:           []tls.Certificate{srvCert},
			ClientAuth:             tls.NoClientCert,
			Time:                   func() time.Time { return now },
		})
		if err := tc.Handshake(); err != nil {
			srvErrCh <- err
			return
		}
		_, err = tc.Write([]byte{1})
		srvErrCh <- err
	}()

	conn, err := netSim.DialContext(context.Background(), "tcp", addr)
	if err != nil {
		return ca.ParsedSVID{}, err
	}
	defer func() { _ = conn.Close() }()
	var got ca.ParsedSVID
	cli := tls.Client(conn, &tls.Config{
		MinVersion:         tls.VersionTLS13,
		MaxVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true,
		Time:               func() time.Time { return now },
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			chain := make([]*x509.Certificate, len(rawCerts))
			for i, der := range rawCerts {
				c, err := x509.ParseCertificate(der)
				if err != nil {
					return err
				}
				chain[i] = c
			}
			parsed, err := ca.VerifyServerPin(chain, pin, pinnedP, td, now)
			if err != nil {
				return err
			}
			got = parsed
			return nil
		},
	})
	cliErr := cli.Handshake()
	if cliErr == nil {
		var b [1]byte
		_, cliErr = cli.Read(b[:])
	}
	_ = cli.Close()
	srvErr := <-srvErrCh
	return got, errors.Join(cliErr, srvErr)
}

func TestBootstrapChainPEMAndTLS13VerifyServerPin(t *testing.T) {
	td := mustTD(t, "cluster.local")
	clock := sim.NewFakeClock(baseTime)
	netSim := sim.NewMemNetWithClock(clock)
	root, inter, rng := mustPKI(t, td, 31, clock.Now())
	otherRoot, _, _ := mustPKI(t, td, 32, clock.Now())

	gateID, _ := ca.NewSVID(td, ca.KindGate, "", "gate-0")
	gateKey := mustP256Key(t, rng)
	gateCSR, _ := ca.CreateCSR(gateID, gateKey, rng)
	gateLeaf, err := ca.IssueLeafFromCSR(gateCSR, td, inter, 0, nil, nil, clock.Now(), rng)
	if err != nil {
		t.Fatalf("IssueLeafFromCSR gate: %v", err)
	}
	mtlsCerts, err := ca.ParseCertificatesPEM([]byte(gateLeaf.ChainPEM))
	if err != nil || len(mtlsCerts) != 2 {
		t.Fatalf("ChainPEM len=%d err=%v, want 2", len(mtlsCerts), err)
	}
	bootCerts, err := ca.ParseCertificatesPEM([]byte(gateLeaf.BootstrapChainPEM))
	if err != nil || len(bootCerts) != 3 {
		t.Fatalf("BootstrapChainPEM len=%d err=%v, want 3", len(bootCerts), err)
	}
	gateKeyPEM, _ := ca.EncodePrivateKeyPEM(gateKey)
	bootTLS, err := tls.X509KeyPair([]byte(gateLeaf.BootstrapChainPEM), []byte(gateKeyPEM))
	if err != nil {
		t.Fatalf("tls.X509KeyPair bootstrap: %v", err)
	}
	mtlsTLS := makeTLSCert(t, gateLeaf, gateKey)

	nodeID, _ := ca.NewSVID(td, ca.KindNode, "", "node-0")
	nodeKey := mustP256Key(t, rng)
	nodeCSR, _ := ca.CreateCSR(nodeID, nodeKey, rng)
	nodeLeaf, _ := ca.IssueLeafFromCSR(nodeCSR, td, inter, 0, nil, nil, clock.Now(), rng)
	nodeKeyPEM, _ := ca.EncodePrivateKeyPEM(nodeKey)
	nodeBootTLS, _ := tls.X509KeyPair([]byte(nodeLeaf.BootstrapChainPEM), []byte(nodeKeyPEM))

	pin := ca.SPKIPin(root.Cert)
	bootP := []string{ca.SPKISHA256Hex(inter.Cert)}
	got, err := runBootstrapTLS13Handshake(t, netSim, "boot-ok:443", bootTLS, pin, bootP, td, clock.Now())
	if err != nil || got != gateID {
		t.Fatalf("TLS 1.3 VerifyServerPin valid: got=%+v err=%v", got, err)
	}
	if _, err := runBootstrapTLS13Handshake(t, netSim, "boot-2cert:443", mtlsTLS, pin, bootP, td, clock.Now()); !errors.Is(err, ca.ErrPinMismatch) {
		t.Fatalf("TLS 1.3 2-cert chain: got %v, want ErrPinMismatch", err)
	}
	if _, err := runBootstrapTLS13Handshake(t, netSim, "boot-wrong-pin:443", bootTLS, ca.SPKIPin(otherRoot.Cert), bootP, td, clock.Now()); !errors.Is(err, ca.ErrPinMismatch) {
		t.Fatalf("TLS 1.3 wrong pin: got %v, want ErrPinMismatch", err)
	}
	if _, err := runBootstrapTLS13Handshake(t, netSim, "boot-node-leaf:443", nodeBootTLS, pin, bootP, td, clock.Now()); !errors.Is(err, ca.ErrUnexpectedSVIDKind) {
		t.Fatalf("TLS 1.3 non-gate leaf: got %v, want ErrUnexpectedSVIDKind", err)
	}

	// SignerRecord intermediate ChainPEM enforcement & SignerMaterial.ToRecord fallbacks.
	interRec := inter.ToRecord(ca.StateActive)
	noChain := interRec
	noChain.ChainPEM = ""
	if _, err := ca.EncodeSigner(noChain); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("EncodeSigner intermediate without chainPEM: got %v, want ErrInvalidInput", err)
	}
	if _, err := noChain.ToMaterial(inter.ID); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("ToMaterial intermediate without chainPEM: got %v, want ErrInvalidInput", err)
	}
	wrongChain := interRec
	wrongChain.ChainPEM = otherRoot.CertPEM
	if _, err := ca.EncodeSigner(wrongChain); !errors.Is(err, ca.ErrInvalidIssuer) {
		t.Fatalf("EncodeSigner intermediate wrong chainPEM: got %v, want ErrInvalidIssuer", err)
	}
	if _, err := wrongChain.ToMaterial(inter.ID); !errors.Is(err, ca.ErrInvalidIssuer) {
		t.Fatalf("ToMaterial intermediate wrong chainPEM: got %v, want ErrInvalidIssuer", err)
	}
	badIssuer := inter
	badIssuer.ChainPEM = otherRoot.CertPEM
	if _, err := ca.IssueLeafFromCSR(gateCSR, td, badIssuer, 0, nil, nil, clock.Now(), rng); !errors.Is(err, ca.ErrInvalidIssuer) {
		t.Fatalf("IssueLeafFromCSR wrong issuer chainPEM: got %v, want ErrInvalidIssuer", err)
	}
	rootWithChain := root.ToRecord(ca.StateActive)
	rootWithChain.ChainPEM = root.CertPEM
	if _, err := ca.EncodeSigner(rootWithChain); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("EncodeSigner root with chainPEM: got %v, want ErrInvalidInput", err)
	}
	minimalMat := ca.SignerMaterial{ID: inter.ID, Role: ca.RoleIntermediate, Cert: inter.Cert, ChainPEM: root.CertPEM, Key: inter.Key}
	filled := minimalMat.ToRecord(ca.StateActive)
	if filled.CertPEM == "" || filled.KeyPEM == "" || filled.NotBefore.IsZero() || filled.NotAfter.IsZero() {
		t.Fatalf("ToRecord failed to populate fallbacks from Cert/Key")
	}
	if _, err := ca.EncodeSigner(filled); err != nil {
		t.Fatalf("EncodeSigner(fallback ToRecord): %v", err)
	}
}

func TestOfflineRootRotationAndPrepareIntermediateVerification(t *testing.T) {
	ctx := context.Background()
	td := mustTD(t, "cluster.local")
	foreignTD := mustTD(t, "foreign.local")
	rng := sim.NewDetRand(41)

	root1, err := ca.GenerateRootCA("root-1", td, baseTime, rng)
	if err != nil {
		t.Fatalf("GenerateRootCA root-1: %v", err)
	}
	inter1, err := ca.GenerateIntermediateCA("inter-1", td, root1, baseTime, rng)
	if err != nil {
		t.Fatalf("GenerateIntermediateCA inter-1: %v", err)
	}
	// PrepareIntermediate before InitCA fails with ErrBundleNotFound.
	st := mustEncryptedStore(t, memstore.New(), 42, nil)
	if _, err := ca.PrepareIntermediate(ctx, st, td, inter1); !errors.Is(err, ca.ErrBundleNotFound) {
		t.Fatalf("PrepareIntermediate without bundle: got %v, want ErrBundleNotFound", err)
	}

	// Offline root 1 -> offline root 2 -> managed root 3 -> offline root 4.
	offline := func(m ca.SignerMaterial) ca.SignerMaterial {
		m.Key = nil
		m.KeyPEM = ""
		return m
	}
	inter1NoChain := inter1
	inter1NoChain.ChainPEM = ""
	b1, _, err := ca.InitCA(ctx, st, td, offline(root1), inter1NoChain)
	if err != nil || b1.Generation != 1 {
		t.Fatalf("InitCA offline: gen=%d err=%v", b1.Generation, err)
	}
	if _, exists, err := ca.GetSigner(ctx, st, root1.ID); err != nil || exists {
		t.Fatalf("offline root-1 must not store signer key: exists=%v err=%v", exists, err)
	}
	// Verify InitCA auto-populated inter1's ChainPEM from root1.
	storedInter1, ok, err := ca.GetSigner(ctx, st, inter1.ID)
	if err != nil || !ok || storedInter1.ChainPEM != root1.CertPEM {
		t.Fatalf("InitCA failed to populate inter1 chainPEM: ok=%v err=%v", ok, err)
	}

	// Foreign TD and untrusted intermediate must be rejected by PrepareIntermediate.
	if _, err := ca.PrepareIntermediate(ctx, st, foreignTD, inter1); !errors.Is(err, ca.ErrInvalidIssuer) {
		t.Fatalf("PrepareIntermediate foreign cert/TD: got %v", err)
	}
	foreignRoot, _ := ca.GenerateRootCA("foreign-r", foreignTD, baseTime, rng)
	foreignInter, _ := ca.GenerateIntermediateCA("foreign-i", foreignTD, foreignRoot, baseTime, rng)
	if _, err := ca.PrepareIntermediate(ctx, st, foreignTD, foreignInter); !errors.Is(err, ca.ErrForeignTrustDomain) {
		t.Fatalf("PrepareIntermediate mismatched bundle TD: got %v, want ErrForeignTrustDomain", err)
	}
	untrustedRoot, _ := ca.GenerateRootCA("rogue", td, baseTime, rng)
	untrustedInter, _ := ca.GenerateIntermediateCA("rogue-i", td, untrustedRoot, baseTime, rng)
	if _, err := ca.PrepareIntermediate(ctx, st, td, untrustedInter); !errors.Is(err, ca.ErrInvalidIssuer) {
		t.Fatalf("PrepareIntermediate untrusted root: got %v, want ErrInvalidIssuer", err)
	}

	// Phase 1 & 2: .offline -> .offline.
	root2, _ := ca.GenerateRootCA("root-2", td, baseTime, rng)
	if _, _, err := ca.PrepareRoot(ctx, st, offline(root2)); err != nil {
		t.Fatalf("PrepareRoot offline root-2: %v", err)
	}
	// Intermediate signed by verifying root-2 succeeds even when ChainPEM omitted (auto-filled).
	inter2, _ := ca.GenerateIntermediateCA("inter-2", td, root2, baseTime, rng)
	inter2BadChain := inter2
	inter2BadChain.ChainPEM = root1.CertPEM
	if _, err := ca.PrepareIntermediate(ctx, st, td, inter2BadChain); !errors.Is(err, ca.ErrInvalidIssuer) {
		t.Fatalf("PrepareIntermediate mismatched chainPEM: got %v, want ErrInvalidIssuer", err)
	}
	inter2NoChain := inter2
	inter2NoChain.ChainPEM = ""
	if _, err := ca.PrepareIntermediate(ctx, st, td, inter2NoChain); err != nil {
		t.Fatalf("PrepareIntermediate under verifying root-2: %v", err)
	}
	if _, err := ca.PromoteSigner(ctx, st, ca.RoleRoot, "root-1", "root-2"); err != nil {
		t.Fatalf("PromoteSigner offline->offline: %v", err)
	}
	// Intermediate signed by retiring root-1 must be rejected.
	inter1Retiring, _ := ca.GenerateIntermediateCA("inter-1-ret", td, root1, baseTime, rng)
	if _, err := ca.PrepareIntermediate(ctx, st, td, inter1Retiring); !errors.Is(err, ca.ErrInvalidIssuer) {
		t.Fatalf("PrepareIntermediate under retiring root-1: got %v, want ErrInvalidIssuer", err)
	}
	b5, _, err := ca.PruneRoot(ctx, st, "root-1")
	if err != nil || b5.Generation != 5 || len(b5.Roots) != 1 || b5.Roots[0].ID != "root-2" {
		t.Fatalf("PruneRoot offline root-1: %+v err=%v", b5, err)
	}

	// .offline -> .managed -> .offline.
	root3, _ := ca.GenerateRootCA("root-3", td, baseTime, rng)
	if _, _, err := ca.PrepareRoot(ctx, st, root3); err != nil {
		t.Fatalf("PrepareRoot managed root-3: %v", err)
	}
	if _, err := ca.PromoteSigner(ctx, st, ca.RoleRoot, "root-2", "root-3"); err != nil {
		t.Fatalf("PromoteSigner offline->managed: %v", err)
	}
	s3, ok, err := ca.GetSigner(ctx, st, "root-3")
	if err != nil || !ok || s3.State != ca.StateActive {
		t.Fatalf("managed root-3 expected active: ok=%v state=%s err=%v", ok, s3.State, err)
	}
	root4, _ := ca.GenerateRootCA("root-4", td, baseTime, rng)
	if _, _, err := ca.PrepareRoot(ctx, st, offline(root4)); err != nil {
		t.Fatalf("PrepareRoot offline root-4: %v", err)
	}
	if _, err := ca.PromoteSigner(ctx, st, ca.RoleRoot, "root-3", "root-4"); err != nil {
		t.Fatalf("PromoteSigner managed->offline: %v", err)
	}
	s3Ret, ok, err := ca.GetSigner(ctx, st, "root-3")
	if err != nil || !ok || s3Ret.State != ca.StateRetiring {
		t.Fatalf("managed root-3 expected retiring: ok=%v state=%s err=%v", ok, s3Ret.State, err)
	}

	// RoleIntermediate still requires both signer records to exist.
	if _, err := ca.PromoteSigner(ctx, st, ca.RoleIntermediate, "inter-1", "missing-inter"); !errors.Is(err, ca.ErrSignerNotFound) {
		t.Fatalf("PromoteSigner missing intermediate: got %v, want ErrSignerNotFound", err)
	}

	// Concurrent bundle modification during PrepareIntermediate fails with ErrConflict via BundleKey ModRev guard.
	inter4, _ := ca.GenerateIntermediateCA("inter-4", td, root4, baseTime, rng)
	racedBundle := &hookStore{
		Store: st,
		beforeTxn: func(ctx context.Context) {
			if _, _, pErr := ca.PruneRoot(ctx, st, "root-2"); pErr != nil {
				t.Errorf("concurrent PruneRoot failed: %v", pErr)
			}
		},
	}
	if _, err := ca.PrepareIntermediate(ctx, racedBundle, td, inter4); !errors.Is(err, ca.ErrConflict) {
		t.Fatalf("PrepareIntermediate concurrent bundle mutation: got %v, want ErrConflict", err)
	}
}

func TestCASANCriticalityRFC5280AndOfflineStandardCA(t *testing.T) {
	td := mustTD(t, "cluster.local")
	root, inter, rng := mustPKI(t, td, 51, baseTime)
	reader := sim.RandReader(rng)

	findSAN := func(cert *x509.Certificate) pkix.Extension {
		t.Helper()
		for _, ext := range cert.Extensions {
			if ext.Id.Equal(oidSAN) {
				return ext
			}
		}
		t.Fatalf("SAN extension missing on %q", cert.Subject.CommonName)
		return pkix.Extension{}
	}
	if findSAN(root.Cert).Critical {
		t.Fatal("generated root CA with non-empty Subject must mark SAN non-critical")
	}
	if findSAN(inter.Cert).Critical {
		t.Fatal("generated intermediate CA with non-empty Subject must mark SAN non-critical")
	}

	// Standard Go x509.CreateCertificate (Subject + URIs -> non-critical SAN) works end-to-end.
	tdURL, _ := url.Parse("spiffe://cluster.local")
	stdRootKey, _ := ecdsa.GenerateKey(elliptic.P384(), reader)
	stdRootTmpl := &x509.Certificate{
		Version:               3,
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "offline-root"},
		NotBefore:             baseTime.Add(-ca.ClockSkewGrace),
		NotAfter:              baseTime.Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            1,
		URIs:                  []*url.URL{tdURL},
	}
	stdRootDER, err := x509.CreateCertificate(reader, stdRootTmpl, stdRootTmpl, stdRootKey.Public(), stdRootKey)
	if err != nil {
		t.Fatalf("std root: %v", err)
	}
	stdRootCert, _ := x509.ParseCertificate(stdRootDER)
	if findSAN(stdRootCert).Critical {
		t.Fatal("expected stdlib root SAN to be non-critical")
	}
	stdRootPEM, _ := ca.EncodeCertificatePEM(stdRootCert)

	// Critical SAN CA with non-empty Subject also remains accepted.
	critInterKey := mustP256Key(t, rng)
	critInterTmpl := &x509.Certificate{
		Version:               3,
		SerialNumber:          big.NewInt(2),
		Subject:               pkix.Name{CommonName: "offline-inter"},
		NotBefore:             baseTime.Add(-ca.ClockSkewGrace),
		NotAfter:              baseTime.Add(90 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		ExtraExtensions:       []pkix.Extension{encodeRawSAN(t, true, []string{"spiffe://cluster.local"}, nil, nil, nil)},
	}
	critInterDER, _ := x509.CreateCertificate(reader, critInterTmpl, stdRootCert, critInterKey.Public(), stdRootKey)
	critInterCert, _ := x509.ParseCertificate(critInterDER)
	critInterMat := ca.SignerMaterial{ID: "std-i", Role: ca.RoleIntermediate, Cert: critInterCert, ChainPEM: stdRootPEM, Key: critInterKey}
	nodeID, _ := ca.NewSVID(td, ca.KindNode, "", "n1")
	csr, _ := ca.CreateCSR(nodeID, mustP256Key(t, rng), rng)
	leaf, err := ca.IssueLeafFromCSR(csr, td, critInterMat, time.Hour, nil, nil, baseTime, rng)
	if err != nil {
		t.Fatalf("IssueLeafFromCSR with std offline CA: %v", err)
	}
	if !findSAN(leaf.Cert).Critical {
		t.Fatal("leaf SVID with empty Subject must mark SAN critical")
	}
	if _, err := ca.VerifyX509SVID([]*x509.Certificate{leaf.Cert, critInterCert}, []*x509.Certificate{stdRootCert}, []string{ca.SPKISHA256Hex(critInterCert)}, td, baseTime); err != nil {
		t.Fatalf("VerifyX509SVID std offline CA: %v", err)
	}

	// Empty-Subject CA with non-critical SAN must still fail closed with ErrNonCriticalSAN.
	emptySubjInterKey := mustP256Key(t, rng)
	emptySubjDER, _ := x509.CreateCertificate(reader, &x509.Certificate{
		Version:               3,
		SerialNumber:          big.NewInt(3),
		NotBefore:             baseTime.Add(-ca.ClockSkewGrace),
		NotAfter:              baseTime.Add(90 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		ExtraExtensions:       []pkix.Extension{encodeRawSAN(t, false, []string{"spiffe://cluster.local"}, nil, nil, nil)},
	}, stdRootCert, emptySubjInterKey.Public(), stdRootKey)
	emptySubjCert, _ := x509.ParseCertificate(emptySubjDER)
	badMat := ca.SignerMaterial{ID: "bad-i", Role: ca.RoleIntermediate, Cert: emptySubjCert, ChainPEM: stdRootPEM, Key: emptySubjInterKey}
	if _, err := ca.IssueLeafFromCSR(csr, td, badMat, time.Hour, nil, nil, baseTime, rng); !errors.Is(err, ca.ErrInvalidIssuer) {
		t.Fatalf("empty-subject non-critical CA: got %v, want ErrInvalidIssuer", err)
	}
}

type hookStore struct {
	store.Store
	beforeTxn func(ctx context.Context)
	fired     atomic.Bool
}

func (h *hookStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	if h.beforeTxn != nil && h.fired.CompareAndSwap(false, true) {
		h.beforeTxn(ctx)
	}
	return h.Store.Txn(ctx, cmps, ops)
}

func (h *hookStore) ShouldEncrypt(key string) bool {
	if s, ok := h.Store.(ca.SignerStore); ok {
		return s.ShouldEncrypt(key)
	}
	return false
}

func TestConsumeJoinTokenReplayErrorOrdering(t *testing.T) {
	ctx := context.Background()
	rng := sim.NewDetRand(61)
	base := mustEncryptedStore(t, memstore.New(), 63, nil)
	btd := mustTD(t, "cluster.local")
	bRoot, bInter, _ := mustPKI(t, btd, 62, baseTime)
	if _, _, err := ca.InitCA(ctx, base, btd, bRoot, bInter); err != nil {
		t.Fatalf("InitCA: %v", err)
	}
	raw, rec, err := ca.GenerateJoinToken("worker-race", "spiffe://cluster.local/user/admin", []string{ca.SPKISHA256Hex(bInter.Cert)}, 10*time.Minute, false, baseTime, rng)
	if err != nil {
		t.Fatalf("GenerateJoinToken: %v", err)
	}
	if _, err := ca.PutJoinToken(ctx, base, rec); err != nil {
		t.Fatalf("PutJoinToken: %v", err)
	}
	nKey, _ := (keyspace.Key{Family: keyspace.FamilyNode, Node: "worker-race"}).Encode()

	// Simulate winner both consuming the token and writing /sys/nodes/worker-race before loser's Txn.
	raced := &hookStore{
		Store: base,
		beforeTxn: func(ctx context.Context) {
			if _, cErr := ca.ConsumeJoinToken(ctx, base, raw, "worker-race", "aabb", baseTime.Add(time.Second)); cErr != nil {
				t.Errorf("winner consume failed: %v", cErr)
			}
			_, _, _ = base.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: nKey, Value: []byte(`{"$lkal":"0.1"}`)}})
		},
	}
	if _, err := ca.ConsumeJoinToken(ctx, raced, raw, "worker-race", "ccdd", baseTime.Add(time.Second)); !errors.Is(err, ca.ErrJoinTokenUsed) {
		t.Fatalf("concurrent replay after node creation: got %v, want ErrJoinTokenUsed", err)
	}
}

func TestStrictCSRTTLImmutabilitySerialAndSAN(t *testing.T) {
	td := mustTD(t, "cluster.local")
	root, inter, rng := mustPKI(t, td, 71, baseTime)
	reader := sim.RandReader(rng)

	// Per-kind CSR TTL enforcement in EncodeCSR.
	ctrlID, _ := ca.NewSVID(td, ca.KindController, "", "workload")
	ctrlCSR, _ := ca.CreateCSR(ctrlID, mustP256Key(t, rng), rng)
	baseCSR := ca.CSRRecord{
		ID:                "csr-1",
		Requester:         ctrlID.String(),
		RequestedSpiffeID: ctrlID.String(),
		CSRPEM:            string(ctrlCSR),
		TTLSeconds:        12 * 3600,
		State:             ca.CSRPending,
		CreatedAt:         baseTime,
		ExpiresAt:         baseTime.Add(time.Hour),
	}
	if _, err := ca.EncodeCSR(baseCSR); err != nil {
		t.Fatalf("EncodeCSR at class max 12h: %v", err)
	}
	overCtrl := baseCSR
	overCtrl.TTLSeconds = 12*3600 + 1
	if _, err := ca.EncodeCSR(overCtrl); !errors.Is(err, ca.ErrInvalidTTL) {
		t.Fatalf("EncodeCSR controller 12h+1s: got %v, want ErrInvalidTTL", err)
	}
	unitID, _ := ca.NewSVID(td, ca.KindUnit, "acme", "web-0")
	overUnit := baseCSR
	overUnit.RequestedSpiffeID = unitID.String()
	overUnit.TTLSeconds = 4*3600 + 1
	if _, err := ca.EncodeCSR(overUnit); !errors.Is(err, ca.ErrInvalidTTL) {
		t.Fatalf("EncodeCSR unit 4h+1s: got %v, want ErrInvalidTTL", err)
	}

	// Immutable CSR submission fields in TransitionCSR.
	ctx := context.Background()
	st := memstore.New()
	rev, err := ca.PutCSR(ctx, st, baseCSR)
	if err != nil {
		t.Fatalf("PutCSR: %v", err)
	}
	cur := baseCSR
	cur.ModRev = rev
	mutations := []struct {
		name string
		mod  func(*ca.CSRRecord)
	}{
		{"requester", func(r *ca.CSRRecord) { r.Requester = "spiffe://cluster.local/user/admin" }},
		{"requestedSpiffeID", func(r *ca.CSRRecord) { r.RequestedSpiffeID = "spiffe://cluster.local/controller/job" }},
		{"csrPEM", func(r *ca.CSRRecord) { r.CSRPEM = "changed" }},
		{"ttlSeconds", func(r *ca.CSRRecord) { r.TTLSeconds = 3600 }},
		{"createdAt", func(r *ca.CSRRecord) { r.CreatedAt = baseTime.Add(time.Second) }},
		{"expiresAt", func(r *ca.CSRRecord) { r.ExpiresAt = baseTime.Add(2 * time.Hour) }},
	}
	for _, tc := range mutations {
		t.Run("immutable/"+tc.name, func(t *testing.T) {
			next := cur
			next.State = ca.CSRApproved
			tc.mod(&next)
			if _, err := ca.TransitionCSR(ctx, st, cur, next); !errors.Is(err, ca.ErrInvalidInput) {
				t.Fatalf("mutating %s: got %v, want ErrInvalidInput", tc.name, err)
			}
		})
	}

	// IssueLeafFromCSR rejects IP literal in allowedDNS.
	gateID, _ := ca.NewSVID(td, ca.KindGate, "", "gate-0")
	gateCSR, _ := ca.CreateCSR(gateID, mustP256Key(t, rng), rng)
	if _, err := ca.IssueLeafFromCSR(gateCSR, td, inter, time.Hour, []string{"10.0.0.1"}, nil, baseTime, rng); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("IP literal in allowedDNS: got %v, want ErrInvalidInput", err)
	}

	// Serial == 0, 21-octet serial, 16-byte IPv4-mapped IPv6 SAN, and IP literal dNSName SAN rejected.
	leafKey := mustP256Key(t, rng)
	buildLeaf := func(serial *big.Int, sanExt pkix.Extension) *x509.Certificate {
		t.Helper()
		der, err := x509.CreateCertificate(reader, &x509.Certificate{
			Version:               3,
			SerialNumber:          serial,
			NotBefore:             baseTime.Add(-ca.ClockSkewGrace),
			NotAfter:              baseTime.Add(time.Hour),
			SignatureAlgorithm:    x509.ECDSAWithSHA256,
			KeyUsage:              x509.KeyUsageDigitalSignature,
			ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
			BasicConstraintsValid: true,
			ExtraExtensions:       []pkix.Extension{sanExt},
		}, inter.Cert, leafKey.Public(), inter.Key)
		if err != nil {
			t.Fatalf("CreateCertificate: %v", err)
		}
		c, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatalf("ParseCertificate: %v", err)
		}
		return c
	}
	goodSAN := encodeRawSAN(t, true, []string{"spiffe://cluster.local/gate/gate-0"}, nil, nil, nil)
	allowedInter := []string{ca.SPKISHA256Hex(inter.Cert)}
	if _, err := ca.VerifyX509SVID([]*x509.Certificate{buildLeaf(big.NewInt(0), goodSAN), inter.Cert}, []*x509.Certificate{root.Cert}, allowedInter, td, baseTime); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("zero serial: got %v, want ErrInvalidInput", err)
	}
	serial21 := new(big.Int).Lsh(big.NewInt(1), 160)
	if _, err := ca.VerifyX509SVID([]*x509.Certificate{buildLeaf(serial21, goodSAN), inter.Cert}, []*x509.Certificate{root.Cert}, allowedInter, td, baseTime); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("21-octet serial: got %v, want ErrInvalidInput", err)
	}
	mappedIP := netip.MustParseAddr("::ffff:10.0.0.1").AsSlice()
	mappedRaw, _ := asn1.Marshal([]asn1.RawValue{
		{Tag: 6, Class: asn1.ClassContextSpecific, Bytes: []byte("spiffe://cluster.local/gate/gate-0")},
		{Tag: 7, Class: asn1.ClassContextSpecific, Bytes: mappedIP},
	})
	mappedSAN := pkix.Extension{Id: oidSAN, Critical: true, Value: mappedRaw}
	// Replace SAN extension on a parsed leaf to exercise VerifyX509SVID's own Is4In6 guard directly.
	mappedLeaf := *buildLeaf(big.NewInt(7), goodSAN)
	mappedExts := make([]pkix.Extension, len(mappedLeaf.Extensions))
	copy(mappedExts, mappedLeaf.Extensions)
	for i := range mappedExts {
		if mappedExts[i].Id.Equal(oidSAN) {
			mappedExts[i] = mappedSAN
		}
	}
	mappedLeaf.Extensions = mappedExts
	if _, err := ca.VerifyX509SVID([]*x509.Certificate{&mappedLeaf, inter.Cert}, []*x509.Certificate{root.Cert}, allowedInter, td, baseTime); !errors.Is(err, ca.ErrInvalidSAN) {
		t.Fatalf("IPv4-mapped IPv6 wire SAN: got %v, want ErrInvalidSAN", err)
	}
	ipInDNSSAN := encodeRawSAN(t, true, []string{"spiffe://cluster.local/gate/gate-0"}, []string{"10.0.0.1"}, nil, nil)
	if _, err := ca.VerifyX509SVID([]*x509.Certificate{buildLeaf(big.NewInt(8), ipInDNSSAN), inter.Cert}, []*x509.Certificate{root.Cert}, allowedInter, td, baseTime); !errors.Is(err, ca.ErrInvalidSAN) {
		t.Fatalf("IP literal in dNSName wire SAN: got %v, want ErrInvalidSAN", err)
	}
}

func TestNodeIdentitySchemaRevokeAndSerialChecks(t *testing.T) {
	td := mustTD(t, "cluster.local")
	_, inter, rng := mustPKI(t, td, 81, baseTime)
	nodeID, err := ca.NewSVID(td, ca.KindNode, "", "worker-1")
	if err != nil {
		t.Fatalf("NewSVID node: %v", err)
	}

	// NodeIdentityKey validates 1..63B RFC 1123 labels.
	if k, err := ca.NodeIdentityKey("worker-1"); err != nil || k != "/sys/node-identities/worker-1" {
		t.Fatalf("NodeIdentityKey valid: k=%q err=%v", k, err)
	}
	for _, bad := range []string{"", "Worker-1", "worker.1", "-worker", strings.Repeat("n", 64)} {
		if _, err := ca.NodeIdentityKey(bad); !errors.Is(err, ca.ErrInvalidInput) {
			t.Fatalf("NodeIdentityKey(%q): got %v, want ErrInvalidInput", bad, err)
		}
	}

	issueNodeCert := func(at time.Time) ca.IssuedCert {
		t.Helper()
		csrPEM, err := ca.CreateCSR(nodeID, mustP256Key(t, rng), rng)
		if err != nil {
			t.Fatalf("CreateCSR: %v", err)
		}
		issued, err := ca.IssueLeafFromCSR(csrPEM, td, inter, time.Hour, nil, nil, at, rng)
		if err != nil {
			t.Fatalf("IssueLeafFromCSR: %v", err)
		}
		gotHex, err := ca.CertSerialHex(issued.Cert)
		if err != nil || gotHex != issued.SerialHex {
			t.Fatalf("CertSerialHex mismatch: got=%q err=%v want=%q", gotHex, err, issued.SerialHex)
		}
		return issued
	}

	cert1 := issueNodeCert(baseTime)
	cert2 := issueNodeCert(baseTime.Add(time.Minute))
	cert3 := issueNodeCert(baseTime.Add(2 * time.Minute))
	cert4 := issueNodeCert(baseTime.Add(3 * time.Minute))
	cert5 := issueNodeCert(baseTime.Add(4 * time.Minute))

	// Absent record fails closed on serial check, renew, and revoke.
	if err := ca.CheckNodeCertSerial(nil, cert1.Cert); !errors.Is(err, ca.ErrNodeIdentityNotFound) {
		t.Fatalf("nil record CheckNodeCertSerial: got %v, want ErrNodeIdentityNotFound", err)
	}
	if _, err := ca.ApplyRevokeNodeIdentity(nil, baseTime); !errors.Is(err, ca.ErrNodeIdentityNotFound) {
		t.Fatalf("nil record ApplyRevokeNodeIdentity: got %v, want ErrNodeIdentityNotFound", err)
	}
	if _, err := ca.ApplyRenewNodeIdentity(nil, cert1.SerialHex, cert2.SerialHex, baseTime); !errors.Is(err, ca.ErrNodeIdentityNotFound) {
		t.Fatalf("nil record ApplyRenewNodeIdentity: got %v, want ErrNodeIdentityNotFound", err)
	}

	// Generation 1 bootstrap.
	gen1, err := ca.ApplyBootstrapNodeIdentity(nil, "worker-1", cert1.SerialHex, false, baseTime)
	if err != nil {
		t.Fatalf("ApplyBootstrapNodeIdentity gen1: %v", err)
	}
	if gen1.Generation != 1 || gen1.BootstrapSerialHex != cert1.SerialHex || gen1.ActiveSerialHex != cert1.SerialHex || gen1.PreviousSerialHex != "" || gen1.Revoked {
		t.Fatalf("unexpected gen1 record: %+v", gen1)
	}

	// Schema canonical encode/decode round-trip (initial record omits previousSerialHex).
	raw1, err := ca.EncodeNodeIdentity(gen1)
	if err != nil {
		t.Fatalf("EncodeNodeIdentity gen1: %v", err)
	}
	if bytes.Contains(raw1, []byte("previousSerialHex")) {
		t.Fatalf("expected previousSerialHex omitted on initial bootstrap: %s", raw1)
	}
	dec1, err := ca.DecodeNodeIdentity("worker-1", raw1, 10)
	if err != nil || dec1.Generation != 1 || dec1.ActiveSerialHex != cert1.SerialHex || dec1.ModRev != 10 {
		t.Fatalf("DecodeNodeIdentity gen1: %+v err=%v", dec1, err)
	}
	// Reject non-canonical whitespace and closed-record extra fields.
	if _, err := ca.DecodeNodeIdentity("worker-1", append([]byte(" "), raw1...), 10); !errors.Is(err, ca.ErrCorruptRecord) {
		t.Fatalf("non-canonical whitespace: got %v, want ErrCorruptRecord", err)
	}
	injected := bytes.Replace(raw1, []byte(`"generation":1`), []byte(`"generation":1,"extra":true`), 1)
	if _, err := ca.DecodeNodeIdentity("worker-1", injected, 10); !errors.Is(err, ca.ErrCorruptRecord) {
		t.Fatalf("extra field: got %v, want ErrCorruptRecord", err)
	}

	// Serial checks on gen1.
	if err := ca.CheckNodeCertSerial(&gen1, cert1.Cert); err != nil {
		t.Fatalf("CheckNodeCertSerial gen1 active: %v", err)
	}
	if err := ca.CheckNodeCertSerial(&gen1, cert2.Cert); !errors.Is(err, ca.ErrNodeSerialMismatch) {
		t.Fatalf("CheckNodeCertSerial gen1 wrong cert: got %v, want ErrNodeSerialMismatch", err)
	}
	if err := ca.CheckNodeSerial(&gen1, ""); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("CheckNodeSerial empty: got %v, want ErrInvalidInput", err)
	}
	if err := ca.CheckNodeCertSerial(&gen1, nil); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("CheckNodeCertSerial nil cert: got %v, want ErrInvalidInput", err)
	}

	// Active node blocks re-bootstrap when replaceExisting == false.
	if _, err := ca.ApplyBootstrapNodeIdentity(&gen1, "worker-1", cert2.SerialHex, false, baseTime.Add(time.Minute)); !errors.Is(err, ca.ErrNodeAlreadyExists) {
		t.Fatalf("re-bootstrap active without replaceExisting: got %v, want ErrNodeAlreadyExists", err)
	}

	// Self-renewal shifts previousSerialHex = cert1, activeSerialHex = cert2; both accepted in switch window.
	renewed1, err := ca.ApplyRenewNodeIdentity(&gen1, cert1.SerialHex, cert2.SerialHex, baseTime.Add(time.Minute))
	if err != nil {
		t.Fatalf("ApplyRenewNodeIdentity 1->2: %v", err)
	}
	if renewed1.Generation != 1 || renewed1.BootstrapSerialHex != cert1.SerialHex || renewed1.ActiveSerialHex != cert2.SerialHex || renewed1.PreviousSerialHex != cert1.SerialHex || renewed1.Revoked {
		t.Fatalf("unexpected renewed1: %+v", renewed1)
	}
	rawRen1, err := ca.EncodeNodeIdentity(renewed1)
	if err != nil {
		t.Fatalf("EncodeNodeIdentity renewed1: %v", err)
	}
	if decRen1, err := ca.DecodeNodeIdentity("worker-1", rawRen1, 11); err != nil || decRen1.PreviousSerialHex != cert1.SerialHex {
		t.Fatalf("DecodeNodeIdentity renewed1: %+v err=%v", decRen1, err)
	}
	if err := ca.CheckNodeCertSerial(&renewed1, cert2.Cert); err != nil {
		t.Fatalf("renewed1 active cert2 rejected: %v", err)
	}
	if err := ca.CheckNodeCertSerial(&renewed1, cert1.Cert); err != nil {
		t.Fatalf("renewed1 previous cert1 rejected during switch window: %v", err)
	}
	if err := ca.CheckNodeCertSerial(&renewed1, cert3.Cert); !errors.Is(err, ca.ErrNodeSerialMismatch) {
		t.Fatalf("renewed1 unknown cert3: got %v, want ErrNodeSerialMismatch", err)
	}
	if _, err := ca.ApplyRenewNodeIdentity(&renewed1, cert2.SerialHex, cert2.SerialHex, baseTime.Add(2*time.Minute)); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("renew to same active serial: got %v, want ErrInvalidInput", err)
	}

	// Second renewal shifts out cert1: cert3 active, cert2 previous, cert1 now rejected.
	renewed2, err := ca.ApplyRenewNodeIdentity(&renewed1, cert2.SerialHex, cert3.SerialHex, baseTime.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("ApplyRenewNodeIdentity 2->3: %v", err)
	}
	if err := ca.CheckNodeCertSerial(&renewed2, cert1.Cert); !errors.Is(err, ca.ErrNodeSerialMismatch) {
		t.Fatalf("expired-out cert1 still accepted: got %v, want ErrNodeSerialMismatch", err)
	}
	if err := ca.CheckNodeCertSerial(&renewed2, cert2.Cert); err != nil {
		t.Fatalf("previous cert2 rejected: %v", err)
	}
	if err := ca.CheckNodeCertSerial(&renewed2, cert3.Cert); err != nil {
		t.Fatalf("active cert3 rejected: %v", err)
	}

	// Revoke writes revoked=true tombstone preserving lineage; all serials and self-renewal are rejected fail-closed.
	revoked, err := ca.ApplyRevokeNodeIdentity(&renewed2, baseTime.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("ApplyRevokeNodeIdentity: %v", err)
	}
	if !revoked.Revoked || revoked.Generation != 1 || revoked.BootstrapSerialHex != cert1.SerialHex || revoked.ActiveSerialHex != cert3.SerialHex {
		t.Fatalf("unexpected revoked tombstone: %+v", revoked)
	}
	rawRev, err := ca.EncodeNodeIdentity(revoked)
	if err != nil {
		t.Fatalf("EncodeNodeIdentity revoked: %v", err)
	}
	if decRev, err := ca.DecodeNodeIdentity("worker-1", rawRev, 12); err != nil || !decRev.Revoked {
		t.Fatalf("DecodeNodeIdentity revoked: %+v err=%v", decRev, err)
	}
	for _, c := range []*x509.Certificate{cert1.Cert, cert2.Cert, cert3.Cert} {
		if err := ca.CheckNodeCertSerial(&revoked, c); !errors.Is(err, ca.ErrNodeRevoked) {
			t.Fatalf("revoked node accepted cert: got %v, want ErrNodeRevoked", err)
		}
	}
	if _, err := ca.ApplyRenewNodeIdentity(&revoked, cert3.SerialHex, cert4.SerialHex, baseTime.Add(4*time.Minute)); !errors.Is(err, ca.ErrNodeRevoked) {
		t.Fatalf("self-renewal on revoked node: got %v, want ErrNodeRevoked", err)
	}

	// Re-bootstrap after revoke advances to generation 2, clears previousSerialHex & revoked, and keeps old gen1 certs rejected.
	gen2, err := ca.ApplyBootstrapNodeIdentity(&revoked, "worker-1", cert4.SerialHex, false, baseTime.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("ApplyBootstrapNodeIdentity after revoke: %v", err)
	}
	if gen2.Generation != 2 || gen2.Revoked || gen2.PreviousSerialHex != "" || gen2.BootstrapSerialHex != cert4.SerialHex || gen2.ActiveSerialHex != cert4.SerialHex {
		t.Fatalf("unexpected gen2 record: %+v", gen2)
	}
	if err := ca.CheckNodeCertSerial(&gen2, cert4.Cert); err != nil {
		t.Fatalf("gen2 active cert4 rejected: %v", err)
	}
	if err := ca.CheckNodeCertSerial(&gen2, cert3.Cert); !errors.Is(err, ca.ErrNodeSerialMismatch) {
		t.Fatalf("gen1 cert3 accepted under gen2: got %v, want ErrNodeSerialMismatch", err)
	}

	// Re-bootstrap with replaceExisting == true advances to generation 3 and clears previousSerialHex.
	gen3, err := ca.ApplyBootstrapNodeIdentity(&gen2, "worker-1", cert5.SerialHex, true, baseTime.Add(6*time.Minute))
	if err != nil {
		t.Fatalf("ApplyBootstrapNodeIdentity replaceExisting=true: %v", err)
	}
	if gen3.Generation != 3 || gen3.Revoked || gen3.PreviousSerialHex != "" || gen3.ActiveSerialHex != cert5.SerialHex {
		t.Fatalf("unexpected gen3 record: %+v", gen3)
	}
	if err := ca.CheckNodeCertSerial(&gen3, cert5.Cert); err != nil {
		t.Fatalf("gen3 active cert5 rejected: %v", err)
	}
	if err := ca.CheckNodeCertSerial(&gen3, cert4.Cert); !errors.Is(err, ca.ErrNodeSerialMismatch) {
		t.Fatalf("gen2 cert4 accepted after replaceExisting gen3: got %v, want ErrNodeSerialMismatch", err)
	}

	// Leading zero byte in randomSerial still produces a canonical CertSerialHex match.
	zeroPrefixRand := &scriptedRand{stream: []byte{0x00, 0x0a, 0xbc, 0xde, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99, 0xaa, 0xbb, 0xcc}}
	csrZero, _ := ca.CreateCSR(nodeID, mustP256Key(t, rng), rng)
	issuedZero, err := ca.IssueLeafFromCSR(csrZero, td, inter, time.Hour, nil, nil, baseTime, zeroPrefixRand)
	if err != nil {
		t.Fatalf("IssueLeafFromCSR leading zero byte: %v", err)
	}
	gotZeroHex, err := ca.CertSerialHex(issuedZero.Cert)
	if err != nil || gotZeroHex != issuedZero.SerialHex {
		t.Fatalf("leading-zero serial mismatch: CertSerialHex=%q IssuedCert.SerialHex=%q err=%v", gotZeroHex, issuedZero.SerialHex, err)
	}
}

func testKEK(seed byte) []byte {
	k := make([]byte, storecrypto.KEKSize)
	for i := range k {
		k[i] = seed + byte(i*7)
	}
	return k
}

func mustEncryptedStore(t *testing.T, raw store.Store, seed uint64, matcher func(string) bool) *storecrypto.EncryptedStore {
	t.Helper()
	ring, err := cryptotest.NewLocalKeyRing("kek-test", map[string][]byte{"kek-test": testKEK(byte(seed))}, sim.NewDetRand(seed))
	if err != nil {
		t.Fatalf("NewLocalKeyRing: %v", err)
	}
	t.Cleanup(ring.Close)
	enc, err := cryptotest.New(raw, storecrypto.Options{
		Wrapper:       ring,
		ShouldEncrypt: matcher,
	}, sim.NewDetRand(seed+1))
	if err != nil {
		t.Fatalf("crypto.New: %v", err)
	}
	return enc
}

var _ ca.SignerStore = (*storecrypto.EncryptedStore)(nil)

func TestSignerStoreRequiresEncryption(t *testing.T) {
	ctx := context.Background()
	td := mustTD(t, "cluster.local")
	root1, inter1, rng := mustPKI(t, td, 901, baseTime)
	root2, err := ca.GenerateRootCA("root-2", td, baseTime, rng)
	if err != nil {
		t.Fatalf("GenerateRootCA root-2: %v", err)
	}
	inter2, err := ca.GenerateIntermediateCA("inter-2", td, root1, baseTime, rng)
	if err != nil {
		t.Fatalf("GenerateIntermediateCA inter-2: %v", err)
	}

	excludeSigners := func(key string) bool {
		return strings.HasPrefix(key, "/t/")
	}

	t.Run("matcher excluding signers rejected", func(t *testing.T) {
		raw := memstore.New()
		badEnc := mustEncryptedStore(t, raw, 910, excludeSigners)

		if _, _, err := ca.InitCA(ctx, badEnc, td, root1, inter1); !errors.Is(err, ca.ErrUnencryptedSignerStore) {
			t.Fatalf("InitCA: got %v, want ErrUnencryptedSignerStore", err)
		}
		offlineRoot := root1
		offlineRoot.Key = nil
		offlineRoot.KeyPEM = ""
		if _, _, err := ca.InitCA(ctx, badEnc, td, offlineRoot, inter1); !errors.Is(err, ca.ErrUnencryptedSignerStore) {
			t.Fatalf("InitCA offline root: got %v, want ErrUnencryptedSignerStore", err)
		}
		kvs, _, _, err := raw.Range(ctx, "/sys/", 0, 10, "")
		if err != nil || len(kvs) != 0 {
			t.Fatalf("rejected InitCA wrote keys: len=%d err=%v", len(kvs), err)
		}
		if _, _, err := ca.GetSigner(ctx, badEnc, root1.ID); !errors.Is(err, ca.ErrUnencryptedSignerStore) {
			t.Fatalf("GetSigner: got %v, want ErrUnencryptedSignerStore", err)
		}
		if _, _, err := ca.PrepareRoot(ctx, badEnc, root2); !errors.Is(err, ca.ErrUnencryptedSignerStore) {
			t.Fatalf("PrepareRoot: got %v, want ErrUnencryptedSignerStore", err)
		}
		if _, err := ca.PrepareIntermediate(ctx, badEnc, td, inter2); !errors.Is(err, ca.ErrUnencryptedSignerStore) {
			t.Fatalf("PrepareIntermediate: got %v, want ErrUnencryptedSignerStore", err)
		}
		if _, err := ca.PromoteSigner(ctx, badEnc, ca.RoleRoot, root1.ID, root2.ID); !errors.Is(err, ca.ErrUnencryptedSignerStore) {
			t.Fatalf("PromoteSigner: got %v, want ErrUnencryptedSignerStore", err)
		}
		if _, _, err := ca.PruneRoot(ctx, badEnc, root1.ID); !errors.Is(err, ca.ErrUnencryptedSignerStore) {
			t.Fatalf("PruneRoot: got %v, want ErrUnencryptedSignerStore", err)
		}
		if _, err := ca.PruneIntermediate(ctx, badEnc, inter1.ID); !errors.Is(err, ca.ErrUnencryptedSignerStore) {
			t.Fatalf("PruneIntermediate: got %v, want ErrUnencryptedSignerStore", err)
		}
	})

	t.Run("default matcher persists NYTRENC1 ciphertext", func(t *testing.T) {
		raw := memstore.New()
		enc := mustEncryptedStore(t, raw, 920, nil)

		assertEncryptedSigner := func(mat ca.SignerMaterial) {
			t.Helper()
			sKey, err := ca.SignerKey(mat.ID)
			if err != nil {
				t.Fatalf("SignerKey(%s): %v", mat.ID, err)
			}
			rawKV, _, err := raw.Get(ctx, sKey, 0)
			if err != nil {
				t.Fatalf("raw.Get(%s): %v", sKey, err)
			}
			if !bytes.HasPrefix(rawKV.Value, []byte(storecrypto.Magic)) {
				t.Fatalf("backing store value for %s does not start with %s", sKey, storecrypto.Magic)
			}
			if bytes.Contains(rawKV.Value, []byte("PRIVATE KEY")) || bytes.Contains(rawKV.Value, []byte(mat.KeyPEM)) {
				t.Fatalf("backing store value for %s leaked plaintext private key", sKey)
			}
			got, ok, err := ca.GetSigner(ctx, enc, mat.ID)
			if err != nil || !ok || got.KeyPEM != mat.KeyPEM {
				t.Fatalf("GetSigner(%s): ok=%v err=%v", mat.ID, ok, err)
			}
		}

		if _, _, err := ca.InitCA(ctx, enc, td, root1, inter1); err != nil {
			t.Fatalf("InitCA: %v", err)
		}
		assertEncryptedSigner(root1)
		assertEncryptedSigner(inter1)

		badEnc := mustEncryptedStore(t, raw, 930, excludeSigners)
		if _, _, err := ca.GetSigner(ctx, badEnc, root1.ID); !errors.Is(err, ca.ErrUnencryptedSignerStore) {
			t.Fatalf("GetSigner on seeded store: got %v, want ErrUnencryptedSignerStore", err)
		}
		if _, _, err := ca.PrepareRoot(ctx, badEnc, root2); !errors.Is(err, ca.ErrUnencryptedSignerStore) {
			t.Fatalf("PrepareRoot on seeded store: got %v, want ErrUnencryptedSignerStore", err)
		}
		if _, err := ca.PrepareIntermediate(ctx, badEnc, td, inter2); !errors.Is(err, ca.ErrUnencryptedSignerStore) {
			t.Fatalf("PrepareIntermediate on seeded store: got %v, want ErrUnencryptedSignerStore", err)
		}
		if _, _, err := ca.PrepareRoot(ctx, enc, root2); err != nil {
			t.Fatalf("PrepareRoot: %v", err)
		}
		assertEncryptedSigner(root2)
		if _, err := ca.PrepareIntermediate(ctx, enc, td, inter2); err != nil {
			t.Fatalf("PrepareIntermediate: %v", err)
		}
		assertEncryptedSigner(inter2)
		if _, err := ca.PromoteSigner(ctx, badEnc, ca.RoleRoot, root1.ID, root2.ID); !errors.Is(err, ca.ErrUnencryptedSignerStore) {
			t.Fatalf("PromoteSigner root: got %v, want ErrUnencryptedSignerStore", err)
		}
		if _, err := ca.PromoteSigner(ctx, badEnc, ca.RoleIntermediate, inter1.ID, inter2.ID); !errors.Is(err, ca.ErrUnencryptedSignerStore) {
			t.Fatalf("PromoteSigner intermediate: got %v, want ErrUnencryptedSignerStore", err)
		}
		if _, err := ca.PromoteSigner(ctx, enc, ca.RoleRoot, root1.ID, root2.ID); err != nil {
			t.Fatalf("PromoteSigner root: %v", err)
		}
		assertEncryptedSigner(root2)
		if _, err := ca.PromoteSigner(ctx, enc, ca.RoleIntermediate, inter1.ID, inter2.ID); err != nil {
			t.Fatalf("PromoteSigner intermediate: %v", err)
		}
		assertEncryptedSigner(inter2)
		if _, _, err := ca.PruneRoot(ctx, badEnc, root1.ID); !errors.Is(err, ca.ErrUnencryptedSignerStore) {
			t.Fatalf("PruneRoot: got %v, want ErrUnencryptedSignerStore", err)
		}
		if _, err := ca.PruneIntermediate(ctx, badEnc, inter1.ID); !errors.Is(err, ca.ErrUnencryptedSignerStore) {
			t.Fatalf("PruneIntermediate: got %v, want ErrUnencryptedSignerStore", err)
		}
	})
}

type gcHookStore struct {
	store.Store
	beforeTxn func(ctx context.Context, ops []store.Op)
	txnCalls  atomic.Int32
}

func (h *gcHookStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	h.txnCalls.Add(1)
	if h.beforeTxn != nil {
		h.beforeTxn(ctx, ops)
	}
	return h.Store.Txn(ctx, cmps, ops)
}

func TestGCJoinTokens(t *testing.T) {
	ctx := context.Background()
	creator := "spiffe://cluster.local/user/admin"
	td := mustTD(t, "cluster.local")
	root, inter, rng := mustPKI(t, td, 940, baseTime)
	pinned := []string{ca.SPKISHA256Hex(inter.Cert)}

	st := mustEncryptedStore(t, memstore.New(), 941, nil)
	if _, _, err := ca.InitCA(ctx, st, td, root, inter); err != nil {
		t.Fatalf("InitCA: %v", err)
	}

	if _, err := ca.GCJoinTokens(ctx, nil, baseTime); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("nil store: got %v, want ErrInvalidInput", err)
	}
	if _, err := ca.GCJoinTokens(ctx, st, time.Time{}); !errors.Is(err, ca.ErrInvalidInput) {
		t.Fatalf("zero now: got %v, want ErrInvalidInput", err)
	}
	if n, err := ca.GCJoinTokens(ctx, st, baseTime); err != nil || n != 0 {
		t.Fatalf("empty store GCJoinTokens = (%d, %v), want (0, nil)", n, err)
	}

	_, recUnused, err := ca.GenerateJoinToken("worker-a", creator, pinned, 15*time.Minute, false, baseTime, rng)
	if err != nil {
		t.Fatalf("GenerateJoinToken unused: %v", err)
	}
	rawUsed, recUsed, err := ca.GenerateJoinToken("worker-b", creator, pinned, 15*time.Minute, false, baseTime, rng)
	if err != nil {
		t.Fatalf("GenerateJoinToken used: %v", err)
	}
	_, recLater, err := ca.GenerateJoinToken("worker-c", creator, pinned, 30*time.Minute, false, baseTime, rng)
	if err != nil {
		t.Fatalf("GenerateJoinToken later: %v", err)
	}
	for _, r := range []ca.JoinTokenRecord{recUnused, recUsed, recLater} {
		if _, err := ca.PutJoinToken(ctx, st, r); err != nil {
			t.Fatalf("PutJoinToken(%s): %v", r.TokenID, err)
		}
	}
	if _, err := ca.ConsumeJoinToken(ctx, st, rawUsed, "worker-b", "aabbcc", baseTime.Add(time.Minute)); err != nil {
		t.Fatalf("ConsumeJoinToken: %v", err)
	}

	expiry := recUnused.ExpiresAt

	n, err := ca.GCJoinTokens(ctx, st, expiry.Add(59*time.Minute+59*time.Second))
	if err != nil || n != 0 {
		t.Fatalf("GCJoinTokens at expiry+59m59s = (%d, %v), want (0, nil)", n, err)
	}
	for _, id := range []string{recUnused.TokenID, recUsed.TokenID, recLater.TokenID} {
		if _, ok, err := ca.GetJoinToken(ctx, st, id); err != nil || !ok {
			t.Fatalf("token %s should be retained at expiry+59m59s: ok=%v err=%v", id, ok, err)
		}
	}

	n, err = ca.GCJoinTokens(ctx, st, expiry.Add(time.Hour))
	if err != nil || n != 2 {
		t.Fatalf("GCJoinTokens at expiry+1h = (%d, %v), want (2, nil)", n, err)
	}
	for _, id := range []string{recUnused.TokenID, recUsed.TokenID} {
		if _, ok, err := ca.GetJoinToken(ctx, st, id); err != nil || ok {
			t.Fatalf("token %s should be deleted at expiry+1h: ok=%v err=%v", id, ok, err)
		}
	}
	if _, ok, err := ca.GetJoinToken(ctx, st, recLater.TokenID); err != nil || !ok {
		t.Fatalf("later token %s should remain: ok=%v err=%v", recLater.TokenID, ok, err)
	}

	_, recRace1, err := ca.GenerateJoinToken("worker-r1", creator, pinned, 15*time.Minute, false, baseTime, rng)
	if err != nil {
		t.Fatalf("GenerateJoinToken r1: %v", err)
	}
	_, recRace2, err := ca.GenerateJoinToken("worker-r2", creator, pinned, 15*time.Minute, false, baseTime, rng)
	if err != nil {
		t.Fatalf("GenerateJoinToken r2: %v", err)
	}
	if recRace1.TokenID > recRace2.TokenID {
		recRace1, recRace2 = recRace2, recRace1
	}
	if _, err := ca.PutJoinToken(ctx, st, recRace1); err != nil {
		t.Fatalf("PutJoinToken r1: %v", err)
	}
	if _, err := ca.PutJoinToken(ctx, st, recRace2); err != nil {
		t.Fatalf("PutJoinToken r2: %v", err)
	}

	race1Key, err := ca.JoinTokenKey(recRace1.TokenID)
	if err != nil {
		t.Fatalf("JoinTokenKey: %v", err)
	}
	var modifiedOnce atomic.Bool
	raced := &gcHookStore{
		Store: st,
		beforeTxn: func(ctx context.Context, ops []store.Op) {
			if len(ops) == 1 && ops[0].Key == race1Key && modifiedOnce.CompareAndSwap(false, true) {
				updated := recRace1
				updated.Used = true
				updated.ConsumedAt = expiry.Add(-time.Minute)
				updated.ConsumedSerialHex = "deadbeef"
				val, eErr := ca.EncodeJoinToken(updated)
				if eErr != nil {
					t.Errorf("EncodeJoinToken: %v", eErr)
					return
				}
				if ok, _, tErr := st.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: race1Key, Value: val}}); tErr != nil || !ok {
					t.Errorf("concurrent update failed: ok=%v err=%v", ok, tErr)
				}
			}
		},
	}

	n, err = ca.GCJoinTokens(ctx, raced, expiry.Add(time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("GCJoinTokens with concurrent modification = (%d, %v), want (1, nil)", n, err)
	}
	if gotCalls := raced.txnCalls.Load(); gotCalls != 2 {
		t.Fatalf("GCJoinTokens Txn calls = %d, want 2 (no retry loop)", gotCalls)
	}
	kept, ok, err := ca.GetJoinToken(ctx, st, recRace1.TokenID)
	if err != nil || !ok || !kept.Used || kept.ConsumedSerialHex != "deadbeef" {
		t.Fatalf("concurrently modified token should be skipped and preserved: ok=%v rec=%+v err=%v", ok, kept, err)
	}
	if _, ok, err := ca.GetJoinToken(ctx, st, recRace2.TokenID); err != nil || ok {
		t.Fatalf("unmodified expired token should be deleted: ok=%v err=%v", ok, err)
	}
}
