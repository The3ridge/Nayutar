package ca_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"strings"
	"testing"
	"time"

	"github.com/Kaikei-e/Nayutar/core/ca"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/sim"
)

func FuzzVerifyX509SVID(f *testing.F) {
	td, err := identity.ParseTrustDomain("cluster.local")
	if err != nil {
		f.Fatal(err)
	}
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	rng := sim.NewDetRand(101)
	root, err := ca.GenerateRootCA("root-1", td, now, rng)
	if err != nil {
		f.Fatal(err)
	}
	inter, err := ca.GenerateIntermediateCA("inter-1", td, root, now, rng)
	if err != nil {
		f.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), sim.RandReader(rng))
	if err != nil {
		f.Fatal(err)
	}
	svid, err := ca.NewSVID(td, ca.KindNode, "", "node-1")
	if err != nil {
		f.Fatal(err)
	}
	csrPEM, err := ca.CreateCSR(svid, key, rng)
	if err != nil {
		f.Fatal(err)
	}
	issued, err := ca.IssueLeafFromCSR(csrPEM, td, inter, time.Hour, nil, nil, now, rng)
	if err != nil {
		f.Fatal(err)
	}

	f.Add(issued.Cert.Raw)
	f.Add(inter.Cert.Raw)
	f.Add(root.Cert.Raw)
	f.Add([]byte{})
	f.Add([]byte{0x30, 0x00})

	roots := []*x509.Certificate{root.Cert}
	allowedIntermediates := []string{ca.SPKISHA256Hex(inter.Cert)}
	f.Fuzz(func(t *testing.T, der []byte) {
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return
		}
		got, err := ca.VerifyX509SVID([]*x509.Certificate{cert, inter.Cert}, roots, allowedIntermediates, td, now)
		if err != nil {
			return
		}
		reparsed, err := ca.ParseSVID(got.String(), td)
		if err != nil || reparsed != got {
			t.Fatalf("accepted non-canonical SVID %+v: err=%v", got, err)
		}
	})
}

func FuzzVerifyCSR(f *testing.F) {
	td, err := identity.ParseTrustDomain("cluster.local")
	if err != nil {
		f.Fatal(err)
	}
	rng := sim.NewDetRand(102)
	key, err := ecdsa.GenerateKey(elliptic.P256(), sim.RandReader(rng))
	if err != nil {
		f.Fatal(err)
	}
	svid, err := ca.NewSVID(td, ca.KindController, "", "workload")
	if err != nil {
		f.Fatal(err)
	}
	validPEM, err := ca.CreateCSR(svid, key, rng)
	if err != nil {
		f.Fatal(err)
	}

	f.Add(validPEM)
	f.Add([]byte{})
	f.Add([]byte("-----BEGIN CERTIFICATE REQUEST-----\nAAAA\n-----END CERTIFICATE REQUEST-----\n"))

	f.Fuzz(func(t *testing.T, csrPEM []byte) {
		csr, got, err := ca.VerifyCSR(csrPEM, td)
		if err != nil {
			return
		}
		if err := csr.CheckSignature(); err != nil {
			t.Fatalf("VerifyCSR accepted invalid signature: %v", err)
		}
		reparsed, err := ca.ParseSVID(got.String(), td)
		if err != nil || reparsed != got {
			t.Fatalf("VerifyCSR accepted non-canonical SVID %+v: err=%v", got, err)
		}
	})
}

func FuzzParseJoinToken(f *testing.F) {
	spkiA := strings.Repeat("0", 63) + "1"
	spkiB := strings.Repeat("a", 64)
	spkiC := strings.Repeat("b", 64)
	spkiD := strings.Repeat("f", 64)
	sec := "0123456789abcdefghijklmnopqrstuv"
	f.Add("ntj2.abc123." + spkiA + "." + sec)
	f.Add("ntj2.000000." + spkiA + "-" + spkiB + "-" + spkiC + "-" + spkiD + "." + sec)
	f.Add("ntj2.abc123." + spkiB + "-" + spkiA + "." + sec)
	f.Add("ntj2.abc123." + spkiA + "-" + spkiA + "." + sec)
	f.Add("ntj2.abc123." + strings.ToUpper(spkiB) + "." + sec)
	f.Add("ntj1.abc123." + spkiA + "." + sec)
	f.Add("ntj1.abc123.0123456789abcdefghijklmnopqrstuv")
	f.Add("")

	f.Fuzz(func(t *testing.T, raw string) {
		id, spkis, secret, err := ca.ParseJoinToken(raw)
		if err != nil {
			if len(raw) >= 12 && strings.Contains(err.Error(), raw) {
				t.Fatalf("ParseJoinToken error leaked input")
			}
			if i := strings.LastIndexByte(raw, '.'); i >= 0 && len(raw)-i-1 >= 8 && strings.Contains(err.Error(), raw[i+1:]) {
				t.Fatalf("ParseJoinToken error leaked secret part")
			}
			return
		}
		if len(raw) > ca.MaxJoinTokenLen || len(raw) < ca.MinJoinTokenLen {
			t.Fatalf("accepted token length %d outside [%d, %d]", len(raw), ca.MinJoinTokenLen, ca.MaxJoinTokenLen)
		}
		if len(id) != 6 || len(secret) != 32 || len(spkis) < 1 || len(spkis) > 4 {
			t.Fatalf("unexpected shape: id=%d secret=%d spkis=%d", len(id), len(secret), len(spkis))
		}
		if ca.FormatJoinToken(id, spkis, secret) != raw {
			t.Fatalf("Format(Parse(s)) != s for token ID %q", id)
		}
	})
}
