package ca_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Kaikei-e/Nayutar/core/ca"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
)

func TestVerifyServerPinRejectsRemovedIntermediate(t *testing.T) {
	td := mustTD(t, "cluster.local")
	root, kept, rng := mustPKI(t, td, 41, baseTime)
	removed, err := ca.GenerateIntermediateCA("inter-removed", td, root, baseTime, rng)
	if err != nil {
		t.Fatalf("GenerateIntermediateCA: %v", err)
	}
	gateID, _ := ca.NewSVID(td, ca.KindGate, "", "gate-0")
	gateCSR, _ := ca.CreateCSR(gateID, mustP256Key(t, rng), rng)
	evilLeaf, err := ca.IssueLeafFromCSR(gateCSR, td, removed, 0, nil, nil, baseTime, rng)
	if err != nil {
		t.Fatalf("issue leaf: %v", err)
	}
	goodLeaf, err := ca.IssueLeafFromCSR(gateCSR, td, kept, 0, nil, nil, baseTime, rng)
	if err != nil {
		t.Fatalf("issue leaf: %v", err)
	}
	pin := ca.SPKIPin(root.Cert)
	p := []string{ca.SPKISHA256Hex(kept.Cert)}

	if got, err := ca.VerifyServerPin([]*x509.Certificate{goodLeaf.Cert, kept.Cert, root.Cert}, pin, p, td, baseTime); err != nil || got != gateID {
		t.Fatalf("pinned intermediate chain: got=%+v err=%v", got, err)
	}
	// The attack: the removed intermediate still chains to the pinned root.
	if _, err := ca.VerifyServerPin([]*x509.Certificate{evilLeaf.Cert, removed.Cert, root.Cert}, pin, p, td, baseTime); !errors.Is(err, ca.ErrIntermediateNotPinned) {
		t.Fatalf("removed intermediate chain: got %v, want ErrIntermediateNotPinned", err)
	}
	// An extra pinned intermediate in the presented chain that did not sign the leaf.
	if _, err := ca.VerifyServerPin([]*x509.Certificate{evilLeaf.Cert, kept.Cert, removed.Cert, root.Cert}, pin, p, td, baseTime); !errors.Is(err, ca.ErrIntermediateNotPinned) {
		t.Fatalf("extra unused pinned intermediate: got %v, want ErrIntermediateNotPinned", err)
	}
	if _, err := ca.VerifyServerPin([]*x509.Certificate{goodLeaf.Cert, kept.Cert, root.Cert}, pin, nil, td, baseTime); !errors.Is(err, ca.ErrIntermediateNotPinned) {
		t.Fatalf("empty P: got %v, want ErrIntermediateNotPinned", err)
	}
}

func fakeSPKI(c byte) string { return strings.Repeat(string(c), 64) }

func TestJoinTokenV2RoundTripAndRejections(t *testing.T) {
	creator := "spiffe://cluster.local/user/admin"
	all := []string{fakeSPKI('d'), fakeSPKI('a'), fakeSPKI('c'), fakeSPKI('b')}
	for n := 1; n <= 4; n++ {
		rng := sim.NewDetRand(uint64(80 + n))
		raw, rec, err := ca.GenerateJoinToken("worker-1", creator, all[:n], 0, false, baseTime, rng)
		if err != nil {
			t.Fatalf("GenerateJoinToken(%d): %v", n, err)
		}
		id, spkis, sec, err := ca.ParseJoinToken(raw)
		if err != nil {
			t.Fatalf("ParseJoinToken(%d): %v", n, err)
		}
		want := slices.Clone(all[:n])
		slices.Sort(want)
		if id != rec.TokenID || !slices.Equal(spkis, want) || ca.FormatJoinToken(id, spkis, sec) != raw {
			t.Fatalf("round trip %d mismatch: spkis=%v", n, spkis)
		}
		if len(raw) != ca.MinJoinTokenLen+(n-1)*65 {
			t.Fatalf("token length %d for %d SPKIs", len(raw), n)
		}
		if !ca.VerifyJoinTokenSecret(rec, spkis, sec) {
			t.Fatalf("VerifyJoinTokenSecret(%d) false", n)
		}
	}
	rng := sim.NewDetRand(90)
	for _, bad := range [][]string{nil, {fakeSPKI('a'), fakeSPKI('b'), fakeSPKI('c'), fakeSPKI('d'), fakeSPKI('e')}, {fakeSPKI('a'), fakeSPKI('a')}, {strings.Repeat("A", 64)}, {strings.Repeat("a", 63)}} {
		if _, _, err := ca.GenerateJoinToken("worker-1", creator, bad, 0, false, baseTime, rng); !errors.Is(err, ca.ErrInvalidInput) {
			t.Fatalf("GenerateJoinToken(%v): got %v, want ErrInvalidInput", bad, err)
		}
	}

	sec := "s3cr3tsentinel0123456789abcdefgh"
	a, b, c, d, e := fakeSPKI('a'), fakeSPKI('b'), fakeSPKI('c'), fakeSPKI('d'), fakeSPKI('e')
	cases := map[string]string{
		"zero":        "ntj2.abc123.." + sec,
		"five":        "ntj2.abc123." + strings.Join([]string{a, b, c, d, e}, "-") + "." + sec,
		"descending":  "ntj2.abc123." + b + "-" + a + "." + sec,
		"duplicate":   "ntj2.abc123." + a + "-" + a + "." + sec,
		"uppercase":   "ntj2.abc123." + strings.ToUpper(a) + "." + sec,
		"short-spki":  "ntj2.abc123." + a[:63] + "-" + b + "." + sec,
		"empty-elem":  "ntj2.abc123." + a + "--" + b + "." + sec,
		"ntj1":        "ntj1.abc123." + a + "." + sec,
		"under-109":   ("ntj2.abc123." + a + "." + sec)[:108],
		"over-304":    "ntj2.abc123." + strings.Join([]string{a, b, c, d}, "-") + "." + sec + "0",
		"ntj1-legacy": "ntj1.abc123." + sec,
	}
	for name, raw := range cases {
		_, _, _, err := ca.ParseJoinToken(raw)
		if !errors.Is(err, ca.ErrInvalidJoinToken) {
			t.Fatalf("%s: got %v, want ErrInvalidJoinToken", name, err)
		}
		if strings.Contains(err.Error(), sec) || strings.Contains(err.Error(), "s3cr3t") {
			t.Fatalf("%s: error leaked secret: %q", name, err.Error())
		}
	}
}

func runPinnedBootstrapClient(t *testing.T, netSim *sim.MemNet, addr string, srvCert tls.Certificate, pin string, p []string, td identity.TrustDomain, now time.Time) (int, error) {
	t.Helper()
	ln, err := netSim.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	received := make(chan int, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			received <- 0
			return
		}
		defer func() { _ = conn.Close() }()
		tc := tls.Server(conn, &tls.Config{
			MinVersion:   tls.VersionTLS13,
			MaxVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{srvCert},
			Time:         func() time.Time { return now },
		})
		if err := tc.Handshake(); err != nil {
			received <- 0
			return
		}
		data, _ := io.ReadAll(tc)
		received <- len(data)
	}()
	conn, err := netSim.DialContext(context.Background(), "tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	cli := tls.Client(conn, &tls.Config{
		MinVersion:         tls.VersionTLS13,
		MaxVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true,
		Time:               func() time.Time { return now },
		VerifyConnection: func(cs tls.ConnectionState) error {
			_, err := ca.VerifyServerPin(cs.PeerCertificates, pin, p, td, now)
			return err
		},
	})
	hsErr := cli.Handshake()
	if hsErr == nil {
		_, hsErr = cli.Write([]byte("join-secret"))
	}
	_ = cli.Close()
	return <-received, hsErr
}

func TestBootstrapTLS13RemovedIntermediateFakeGateReceivesNothing(t *testing.T) {
	td := mustTD(t, "cluster.local")
	clock := sim.NewFakeClock(baseTime)
	netSim := sim.NewMemNetWithClock(clock)
	root, kept, rng := mustPKI(t, td, 43, clock.Now())
	removed, err := ca.GenerateIntermediateCA("inter-removed", td, root, clock.Now(), rng)
	if err != nil {
		t.Fatalf("GenerateIntermediateCA: %v", err)
	}
	gateID, _ := ca.NewSVID(td, ca.KindGate, "", "gate-0")
	gateKey := mustP256Key(t, rng)
	gateCSR, _ := ca.CreateCSR(gateID, gateKey, rng)
	keyPEM, _ := ca.EncodePrivateKeyPEM(gateKey)
	mk := func(issuer ca.SignerMaterial) tls.Certificate {
		leaf, err := ca.IssueLeafFromCSR(gateCSR, td, issuer, 0, nil, nil, clock.Now(), rng)
		if err != nil {
			t.Fatalf("issue: %v", err)
		}
		c, err := tls.X509KeyPair([]byte(leaf.BootstrapChainPEM), []byte(keyPEM))
		if err != nil {
			t.Fatalf("X509KeyPair: %v", err)
		}
		return c
	}
	pin := ca.SPKIPin(root.Cert)
	p := []string{ca.SPKISHA256Hex(kept.Cert)}

	n, err := runPinnedBootstrapClient(t, netSim, "gate-ok:443", mk(kept), pin, p, td, clock.Now())
	if err != nil || n != len("join-secret") {
		t.Fatalf("pinned gate: received=%d err=%v", n, err)
	}
	n, err = runPinnedBootstrapClient(t, netSim, "gate-fake:443", mk(removed), pin, p, td, clock.Now())
	if !errors.Is(err, ca.ErrIntermediateNotPinned) {
		t.Fatalf("fake gate handshake: got %v, want ErrIntermediateNotPinned", err)
	}
	if n != 0 {
		t.Fatalf("fake gate received %d application bytes, want 0", n)
	}
}

func removeIntermediate(t *testing.T, ctx context.Context, st store.Store, id string) {
	t.Helper()
	cur, ok, err := ca.GetBundle(ctx, st)
	if err != nil || !ok {
		t.Fatalf("GetBundle: ok=%v err=%v", ok, err)
	}
	next := cur
	next.ActiveIntermediates = slices.DeleteFunc(slices.Clone(cur.ActiveIntermediates), func(b ca.BundleIntermediate) bool { return b.ID == id })
	next.Generation++
	val, err := ca.EncodeBundle(next)
	if err != nil {
		t.Fatalf("EncodeBundle: %v", err)
	}
	okTxn, _, err := st.Txn(ctx, []store.Cmp{{Key: ca.BundleKey, Op: store.CmpEqual, ModRev: cur.ModRev}}, []store.Op{{Type: store.OpPut, Key: ca.BundleKey, Value: val}})
	if err != nil || !okTxn {
		t.Fatalf("remove intermediate: ok=%v err=%v", okTxn, err)
	}
}

func assertUnused(t *testing.T, ctx context.Context, st store.Store, id string) {
	t.Helper()
	rec, ok, err := ca.GetJoinToken(ctx, st, id)
	if err != nil || !ok || rec.Used {
		t.Fatalf("token %s should remain unused: ok=%v used=%v err=%v", id, ok, rec.Used, err)
	}
}

func runConsumeV2Scenarios(t *testing.T, newStore func(t *testing.T) ca.SignerStore) {
	ctx := context.Background()
	creator := "spiffe://cluster.local/user/admin"
	td := mustTD(t, "cluster.local")
	setup := func(seed uint64) (ca.SignerStore, ca.SignerMaterial, ca.SignerMaterial, sim.Rand) {
		st := newStore(t)
		root, inter1, rng := mustPKI(t, td, seed, baseTime)
		if _, _, err := ca.InitCA(ctx, st, td, root, inter1); err != nil {
			t.Fatalf("InitCA: %v", err)
		}
		inter2, err := ca.GenerateIntermediateCA("inter-2", td, root, baseTime, rng)
		if err != nil {
			t.Fatalf("GenerateIntermediateCA: %v", err)
		}
		if _, err := ca.PrepareIntermediate(ctx, st, td, inter2); err != nil {
			t.Fatalf("PrepareIntermediate: %v", err)
		}
		return st, root, inter2, rng
	}
	now := baseTime.Add(time.Second)

	t.Run("issue embeds all and removal after issue rejects without consuming", func(t *testing.T) {
		st, _, inter2, rng := setup(301)
		raw, rec, err := ca.IssueJoinToken(ctx, st, "worker-a", creator, 0, false, baseTime, rng)
		if err != nil {
			t.Fatalf("IssueJoinToken: %v", err)
		}
		_, p, _, _ := ca.ParseJoinToken(raw)
		b, _, _ := ca.GetBundle(ctx, st)
		active, _ := b.ActiveIntermediateSPKIs()
		slices.Sort(active)
		if !slices.Equal(p, active) || len(p) != 2 {
			t.Fatalf("embedded P=%v, want all active %v", p, active)
		}
		removeIntermediate(t, ctx, st, inter2.ID)
		if _, err := ca.ConsumeJoinToken(ctx, st, raw, "worker-a", "abcd", now); !errors.Is(err, ca.ErrInvalidJoinToken) {
			t.Fatalf("consume after removal: got %v, want ErrInvalidJoinToken", err)
		}
		assertUnused(t, ctx, st, rec.TokenID)
	})

	t.Run("tampered P is rejected", func(t *testing.T) {
		st, _, inter2, rng := setup(302)
		raw, rec, err := ca.IssueJoinToken(ctx, st, "worker-b", creator, 0, false, baseTime, rng)
		if err != nil {
			t.Fatalf("IssueJoinToken: %v", err)
		}
		id, p, sec, _ := ca.ParseJoinToken(raw)
		var shrunk []string
		for _, s := range p {
			if s != ca.SPKISHA256Hex(inter2.Cert) {
				shrunk = append(shrunk, s)
			}
		}
		if _, err := ca.ConsumeJoinToken(ctx, st, ca.FormatJoinToken(id, shrunk, sec), "worker-b", "abcd", now); !errors.Is(err, ca.ErrInvalidJoinToken) {
			t.Fatalf("tampered P: got %v, want ErrInvalidJoinToken", err)
		}
		assertUnused(t, ctx, st, rec.TokenID)
		if _, err := ca.ConsumeJoinToken(ctx, st, raw, "worker-b", "abcd", now); err != nil {
			t.Fatalf("untampered consume: %v", err)
		}
	})

	t.Run("concurrent bundle update makes exactly one side succeed", func(t *testing.T) {
		st, root, _, rng := setup(303)
		raw, rec, err := ca.IssueJoinToken(ctx, st, "worker-c", creator, 0, false, baseTime, rng)
		if err != nil {
			t.Fatalf("IssueJoinToken: %v", err)
		}
		inter3, err := ca.GenerateIntermediateCA("inter-3", td, root, baseTime, rng)
		if err != nil {
			t.Fatalf("GenerateIntermediateCA: %v", err)
		}
		var updErr error
		raced := &hookStore{Store: st, beforeTxn: func(ctx context.Context) {
			_, updErr = ca.PrepareIntermediate(ctx, st, td, inter3)
		}}
		_, cErr := ca.ConsumeJoinToken(ctx, raced, raw, "worker-c", "abcd", now)
		if updErr != nil {
			t.Fatalf("bundle update side failed: %v", updErr)
		}
		if !errors.Is(cErr, ca.ErrConflict) {
			t.Fatalf("consume racing bundle update: got %v, want ErrConflict", cErr)
		}
		assertUnused(t, ctx, st, rec.TokenID)
	})

	t.Run("issue racing bundle prune does not commit stale P", func(t *testing.T) {
		st, _, inter2, rng := setup(304)
		raced := &hookStore{Store: st, beforeTxn: func(ctx context.Context) {
			removeIntermediate(t, ctx, st, inter2.ID)
		}}
		_, _, err := ca.IssueJoinToken(ctx, raced, "worker-d", creator, 0, false, baseTime, rng)
		if !errors.Is(err, ca.ErrConflict) {
			t.Fatalf("issue racing bundle prune: got %v, want ErrConflict", err)
		}
		toks, _, err := ca.ListJoinTokens(ctx, st)
		if err != nil {
			t.Fatalf("ListJoinTokens: %v", err)
		}
		if len(toks) != 0 {
			t.Fatalf("expected no join token committed, got %d", len(toks))
		}
		raw, _, err := ca.IssueJoinToken(ctx, st, "worker-d", creator, 0, false, baseTime, rng)
		if err != nil {
			t.Fatalf("reissue after prune: %v", err)
		}
		_, p, _, err := ca.ParseJoinToken(raw)
		if err != nil {
			t.Fatalf("ParseJoinToken: %v", err)
		}
		if slices.Contains(p, ca.SPKISHA256Hex(inter2.Cert)) || len(p) != 1 {
			t.Fatalf("reissued token pinned %v, want only surviving intermediate", p)
		}
	})
}

func TestConsumeJoinTokenV2BundleBinding(t *testing.T) {
	var seed uint64 = 350
	runConsumeV2Scenarios(t, func(t *testing.T) ca.SignerStore {
		seed += 2
		return mustEncryptedStore(t, memstore.New(), seed, nil)
	})
}
