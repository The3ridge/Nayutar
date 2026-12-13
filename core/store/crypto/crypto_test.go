package crypto_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/crypto"
	"github.com/Kaikei-e/Nayutar/core/store/crypto/cryptotest"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/storetest"
)

func testKey(seed byte) []byte {
	k := make([]byte, crypto.KEKSize)
	for i := range k {
		k[i] = seed + byte(i*7)
	}
	return k
}

func mustRing(t *testing.T, primary string, keys map[string][]byte, seed uint64) *crypto.LocalKeyRing {
	t.Helper()
	ring, err := cryptotest.NewLocalKeyRing(primary, keys, sim.NewDetRand(seed))
	if err != nil {
		t.Fatalf("NewLocalKeyRing(%q): %v", primary, err)
	}
	t.Cleanup(ring.Close)
	return ring
}

func mustStore(t *testing.T, raw store.Store, opts crypto.Options, rng sim.Rand) *crypto.EncryptedStore {
	t.Helper()
	if rng == nil {
		rng = sim.NewDetRand(100)
	}
	enc, err := cryptotest.New(raw, opts, rng)
	if err != nil {
		t.Fatalf("crypto.New: %v", err)
	}
	return enc
}

func mustPut(t *testing.T, s store.Store, key string, val []byte) store.Rev {
	t.Helper()
	ok, rev, err := s.Txn(t.Context(), nil, []store.Op{{Type: store.OpPut, Key: key, Value: val}})
	if err != nil || !ok {
		t.Fatalf("Txn Put(%q) = (%v, %d, %v), want applied", key, ok, rev, err)
	}
	return rev
}

func formatKeyRingLKAL(entries map[string]struct {
	keyB64 string
	state  string
}) []byte {
	var b strings.Builder
	b.WriteString("@lkal \"0.1\"\n\nkeys {\n")
	for id, e := range entries {
		fmt.Fprintf(&b, "  %q {\n    keyBase64 = %q\n    state = .%s\n  }\n", id, e.keyB64, e.state)
	}
	b.WriteString("}\n")
	return []byte(b.String())
}

func TestRoundTripAndExactOverhead(t *testing.T) {
	ctx := t.Context()
	oneMiB := bytes.Repeat([]byte("S3CR3T-B10CK-0123"), (1<<20)/17+1)[:1<<20]

	kekIDs := []string{"k", "kek-2026-01", strings.Repeat("a", crypto.MaxKEKIDLen)}
	for idx, kekID := range kekIDs {
		raw := memstore.New()
		ring := mustRing(t, kekID, map[string][]byte{kekID: testKey(byte(idx + 1))}, uint64(idx+1))
		enc := mustStore(t, raw, crypto.Options{Wrapper: ring}, sim.NewDetRand(uint64(idx+10)))

		cases := []struct {
			name    string
			key     string
			val     []byte
			wantNil bool
		}{
			{"empty-slice", "/t/alpha/o/core/secret/empty", []byte{}, true},
			{"nil-slice", "/t/alpha/o/core/secret/nilval", nil, true},
			{"small-secret", "/t/alpha/o/core/secret/db", []byte("super-secret-password"), false},
			{"signer-key", "/sys/ca/signers/root-1", []byte("PRIVATE-KEY-PEM-MATERIAL"), false},
			{"one-mib", "/t/alpha/o/core/secret/big", oneMiB, false},
		}
		for _, tc := range cases {
			t.Run(fmt.Sprintf("kekLen=%d/%s", len(kekID), tc.name), func(t *testing.T) {
				mustPut(t, enc, tc.key, tc.val)

				rawKV, _, err := raw.Get(ctx, tc.key, 0)
				if err != nil {
					t.Fatalf("raw.Get(%q): %v", tc.key, err)
				}
				if !bytes.HasPrefix(rawKV.Value, []byte(crypto.Magic)) {
					t.Fatalf("raw value missing NYTRENC1 prefix")
				}
				wantLen := 101 + len(kekID) + len(tc.val)
				if len(rawKV.Value) != wantLen {
					t.Fatalf("envelope len = %d, want %d (101 + %d + %d)", len(rawKV.Value), wantLen, len(kekID), len(tc.val))
				}
				if len(tc.val) > 0 && bytes.Contains(rawKV.Value, tc.val) {
					t.Fatalf("raw ciphertext contains plaintext bytes")
				}
				gotKEK, ok, err := crypto.InspectHeader(rawKV.Value)
				if err != nil || !ok || gotKEK != kekID {
					t.Fatalf("InspectHeader = (%q, %v, %v), want (%q, true, nil)", gotKEK, ok, err, kekID)
				}

				gotKV, _, err := enc.Get(ctx, tc.key, 0)
				if err != nil {
					t.Fatalf("enc.Get(%q): %v", tc.key, err)
				}
				if tc.wantNil {
					if gotKV.Value != nil {
						t.Fatalf("got non-nil empty value: len=%d", len(gotKV.Value))
					}
				} else if !bytes.Equal(gotKV.Value, tc.val) {
					t.Fatalf("round-trip mismatch for %q", tc.key)
				}
			})
		}
	}
}

func TestDistinctCiphertextsAndCallerIsolation(t *testing.T) {
	ctx := t.Context()
	raw := memstore.New()
	ring := mustRing(t, "kek-1", map[string][]byte{"kek-1": testKey(1)}, 1)
	enc := mustStore(t, raw, crypto.Options{Wrapper: ring}, sim.NewDetRand(2))

	const key = "/t/alpha/o/core/secret/token"
	plain := []byte("identical-secret-value")
	orig := bytes.Clone(plain)
	ops := []store.Op{{Type: store.OpPut, Key: key, Value: plain}}

	ok, r1, err := enc.Txn(ctx, nil, ops)
	if err != nil || !ok {
		t.Fatalf("first Txn = (%v, %d, %v)", ok, r1, err)
	}
	if !bytes.Equal(ops[0].Value, orig) || !bytes.Equal(plain, orig) {
		t.Fatalf("Txn mutated caller op or value buffer")
	}
	ct1, _, err := raw.Get(ctx, key, r1)
	if err != nil {
		t.Fatalf("raw.Get(r1): %v", err)
	}

	ok, r2, err := enc.Txn(ctx, nil, ops)
	if err != nil || !ok {
		t.Fatalf("second Txn = (%v, %d, %v)", ok, r2, err)
	}
	ct2, _, err := raw.Get(ctx, key, r2)
	if err != nil {
		t.Fatalf("raw.Get(r2): %v", err)
	}
	if bytes.Equal(ct1.Value, ct2.Value) {
		t.Fatalf("two puts of identical plaintext produced identical ciphertexts")
	}

	got, _, err := enc.Get(ctx, key, 0)
	if err != nil {
		t.Fatalf("enc.Get: %v", err)
	}
	got.Value[0] ^= 0xff
	got2, _, err := enc.Get(ctx, key, 0)
	if err != nil {
		t.Fatalf("enc.Get second: %v", err)
	}
	if !bytes.Equal(got2.Value, orig) {
		t.Fatalf("mutating Get result corrupted stored plaintext")
	}
}

func TestWrongKEKAndCrossKeyAADSubstitution(t *testing.T) {
	ctx := t.Context()
	raw := memstore.New()
	ring1 := mustRing(t, "kek-1", map[string][]byte{"kek-1": testKey(1)}, 1)
	enc1 := mustStore(t, raw, crypto.Options{Wrapper: ring1}, sim.NewDetRand(2))

	secretA := "/t/alpha/o/core/secret/db"
	secretB := "/t/beta/o/core/secret/db"
	secretA2 := "/t/alpha/o/core/secret/other"
	signer1 := "/sys/ca/signers/root-1"
	signer2 := "/sys/ca/signers/int-1"

	mustPut(t, enc1, secretA, []byte("alpha-db-secret"))
	mustPut(t, enc1, signer1, []byte("root-signer-key"))

	rawSecretA, _, err := raw.Get(ctx, secretA, 0)
	if err != nil {
		t.Fatalf("raw.Get(%q): %v", secretA, err)
	}
	rawSigner1, _, err := raw.Get(ctx, signer1, 0)
	if err != nil {
		t.Fatalf("raw.Get(%q): %v", signer1, err)
	}

	// Unknown KEK ID fails with ErrUnknownKEK.
	ringMissing := mustRing(t, "kek-other", map[string][]byte{"kek-other": testKey(2)}, 3)
	encMissing := mustStore(t, raw, crypto.Options{Wrapper: ringMissing}, sim.NewDetRand(4))
	if _, _, err := encMissing.Get(ctx, secretA, 0); !errors.Is(err, crypto.ErrUnknownKEK) {
		t.Fatalf("Get with missing KEK err = %v, want ErrUnknownKEK", err)
	}

	// Same KEK ID with wrong key bytes fails with ErrDecryptFailed.
	ringWrongBytes := mustRing(t, "kek-1", map[string][]byte{"kek-1": testKey(99)}, 5)
	encWrongBytes := mustStore(t, raw, crypto.Options{Wrapper: ringWrongBytes}, sim.NewDetRand(6))
	if _, _, err := encWrongBytes.Get(ctx, secretA, 0); !errors.Is(err, crypto.ErrDecryptFailed) {
		t.Fatalf("Get with wrong KEK material err = %v, want ErrDecryptFailed", err)
	}

	// Same key bytes and same storeKey under a renamed KEK ID in header fails AAD check.
	const aliasKey = "/t/alpha/o/core/secret/alias"
	mustPut(t, enc1, aliasKey, []byte("alias-secret"))
	rawAlias, _, err := raw.Get(ctx, aliasKey, 0)
	if err != nil {
		t.Fatalf("raw.Get(%q): %v", aliasKey, err)
	}
	ringAlias := mustRing(t, "kek-2", map[string][]byte{"kek-2": testKey(1)}, 7)
	encAlias := mustStore(t, raw, crypto.Options{Wrapper: ringAlias}, sim.NewDetRand(8))
	renamed := bytes.Clone(rawAlias.Value)
	copy(renamed[11:16], "kek-2")
	mustPut(t, raw, aliasKey, renamed)
	if _, _, err := encAlias.Get(ctx, aliasKey, 0); !errors.Is(err, crypto.ErrDecryptFailed) {
		t.Fatalf("Get with renamed KEK header err = %v, want ErrDecryptFailed", err)
	}

	// Cross-tenant, cross-key, and /sys/ca/signers/ ciphertext substitution must fail AAD auth.
	substitutions := []struct {
		name   string
		target string
		blob   []byte
	}{
		{"cross-tenant", secretB, rawSecretA.Value},
		{"cross-secret-same-tenant", secretA2, rawSecretA.Value},
		{"secret-into-ca-signer", signer2, rawSecretA.Value},
		{"ca-signer-into-ca-signer", signer2, rawSigner1.Value},
		{"ca-signer-into-tenant-secret", secretB, rawSigner1.Value},
	}
	for _, tc := range substitutions {
		t.Run(tc.name, func(t *testing.T) {
			mustPut(t, raw, tc.target, tc.blob)
			if _, _, err := enc1.Get(ctx, tc.target, 0); !errors.Is(err, crypto.ErrDecryptFailed) {
				t.Fatalf("Get(%q) after %s substitution err = %v, want ErrDecryptFailed", tc.target, tc.name, err)
			}
			if _, _, _, err := enc1.Range(ctx, tc.target, 0, 0, ""); !errors.Is(err, crypto.ErrDecryptFailed) {
				t.Fatalf("Range(%q) after %s substitution err = %v, want ErrDecryptFailed", tc.target, tc.name, err)
			}
		})
	}
}

func TestTamperAndTruncatedEnvelopes(t *testing.T) {
	ctx := t.Context()
	raw := memstore.New()
	const kekID = "kek-1"
	ring := mustRing(t, kekID, map[string][]byte{kekID: testKey(1)}, 1)
	enc := mustStore(t, raw, crypto.Options{Wrapper: ring}, sim.NewDetRand(2))

	const key = "/t/alpha/o/core/secret/tamper"
	mustPut(t, enc, key, []byte("payload-bytes-for-tamper-test"))
	valid, _, err := raw.Get(ctx, key, 0)
	if err != nil {
		t.Fatalf("raw.Get: %v", err)
	}

	kekStart := 11
	wrappedLenOff := kekStart + len(kekID)
	wrappedStart := wrappedLenOff + 2
	dataNonceStart := wrappedStart + crypto.WrappedDEKSize
	dataCTStart := dataNonceStart + crypto.NonceSize
	dataTagStart := len(valid.Value) - crypto.TagSize

	flips := []struct {
		name string
		off  int
		want error
	}{
		{"magic", 0, crypto.ErrNotEncrypted},
		{"version", 8, crypto.ErrCorruptEnvelope},
		{"kekIDLen-hi", 9, crypto.ErrCorruptEnvelope},
		{"kekIDLen-lo", 10, crypto.ErrCorruptEnvelope},
		{"kekID-byte", kekStart, crypto.ErrUnknownKEK},
		{"wrappedDEKLen-lo", wrappedLenOff + 1, crypto.ErrCorruptEnvelope},
		{"wrappedDEK-nonce", wrappedStart, crypto.ErrDecryptFailed},
		{"wrappedDEK-ct", wrappedStart + crypto.NonceSize, crypto.ErrDecryptFailed},
		{"wrappedDEK-tag", wrappedStart + crypto.WrappedDEKSize - 1, crypto.ErrDecryptFailed},
		{"dataNonce", dataNonceStart, crypto.ErrDecryptFailed},
		{"dataCiphertext", dataCTStart, crypto.ErrDecryptFailed},
		{"dataTag", dataTagStart, crypto.ErrDecryptFailed},
	}
	for _, tc := range flips {
		t.Run("flip/"+tc.name, func(t *testing.T) {
			mut := bytes.Clone(valid.Value)
			mut[tc.off] ^= 0x01
			mustPut(t, raw, key, mut)
			_, _, err := enc.Get(ctx, key, 0)
			if !errors.Is(err, tc.want) {
				t.Fatalf("flip %s (off=%d) err = %v, want %v", tc.name, tc.off, err, tc.want)
			}
		})
	}

	// Trailing byte appended to a valid envelope must fail GCM authentication.
	t.Run("trailing-byte-append", func(t *testing.T) {
		extended := append(bytes.Clone(valid.Value), 0x00)
		mustPut(t, raw, key, extended)
		if _, _, err := enc.Get(ctx, key, 0); !errors.Is(err, crypto.ErrDecryptFailed) {
			t.Fatalf("Get(trailing byte) err = %v, want ErrDecryptFailed", err)
		}
	})

	// Empty plaintext envelope: every truncation from len(Magic) to len-1 must fail InspectHeader with ErrCorruptEnvelope.
	const emptyKey = "/t/alpha/o/core/secret/empty-trunc"
	mustPut(t, enc, emptyKey, nil)
	emptyBlob, _, err := raw.Get(ctx, emptyKey, 0)
	if err != nil {
		t.Fatalf("raw.Get(empty): %v", err)
	}
	for n := len(crypto.Magic); n < len(emptyBlob.Value); n++ {
		if _, ok, err := crypto.InspectHeader(emptyBlob.Value[:n]); ok || !errors.Is(err, crypto.ErrCorruptEnvelope) {
			t.Fatalf("InspectHeader(trunc %d) = (ok=%v, err=%v), want (false, ErrCorruptEnvelope)", n, ok, err)
		}
		mustPut(t, raw, emptyKey, emptyBlob.Value[:n])
		if _, _, err := enc.Get(ctx, emptyKey, 0); !errors.Is(err, crypto.ErrCorruptEnvelope) {
			t.Fatalf("Get(trunc %d) err = %v, want ErrCorruptEnvelope", n, err)
		}
	}

	// Non-prefixed data yields ok=false, err=nil.
	for _, nonEnv := range [][]byte{nil, {}, []byte("NYTRENC"), []byte(`{"$lkal":"0.1"}`)} {
		if id, ok, err := crypto.InspectHeader(nonEnv); id != "" || ok || err != nil {
			t.Fatalf("InspectHeader(%q) = (%q, %v, %v), want (\"\", false, nil)", nonEnv, id, ok, err)
		}
	}

	// Malformed header invariants.
	badHeaders := []struct {
		name string
		blob []byte
	}{
		{"version-2", append(append([]byte(crypto.Magic), 0x02), make([]byte, 100)...)},
		{"zero-kek-len", append(append([]byte(crypto.Magic), 0x01, 0x00, 0x00), make([]byte, 100)...)},
		{"oversize-kek-len", func() []byte {
			b := append([]byte(crypto.Magic), 0x01)
			b = binary.BigEndian.AppendUint16(b, 256)
			return append(b, make([]byte, 400)...)
		}()},
		{"nul-in-kek-id", func() []byte {
			b := append([]byte(crypto.Magic), 0x01)
			b = binary.BigEndian.AppendUint16(b, 3)
			b = append(b, 'a', 0, 'b')
			b = binary.BigEndian.AppendUint16(b, 60)
			return append(b, make([]byte, 100)...)
		}()},
		{"zero-wrapped-len", func() []byte {
			b := append([]byte(crypto.Magic), 0x01)
			b = binary.BigEndian.AppendUint16(b, 1)
			b = append(b, 'k')
			b = binary.BigEndian.AppendUint16(b, 0)
			return append(b, make([]byte, 100)...)
		}()},
	}
	for _, tc := range badHeaders {
		if _, ok, err := crypto.InspectHeader(tc.blob); ok || !errors.Is(err, crypto.ErrCorruptEnvelope) {
			t.Fatalf("InspectHeader(%s) = (ok=%v, err=%v), want (false, ErrCorruptEnvelope)", tc.name, ok, err)
		}
	}
}

func TestPlaintextDowngradeAndWatchFailClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		raw := memstore.New()
		ring := mustRing(t, "kek-1", map[string][]byte{"kek-1": testKey(1)}, 1)
		strict := mustStore(t, raw, crypto.Options{Wrapper: ring}, sim.NewDetRand(2))
		legacy := mustStore(t, raw, crypto.Options{Wrapper: ring, AllowLegacyPlaintextRead: true}, sim.NewDetRand(3))

		const key = "/t/alpha/o/core/secret/legacy"
		plain := []byte("legacy-unencrypted-secret")
		r1 := mustPut(t, raw, key, plain)

		if _, _, err := strict.Get(ctx, key, 0); !errors.Is(err, crypto.ErrNotEncrypted) {
			t.Fatalf("strict.Get err = %v, want ErrNotEncrypted", err)
		}
		if _, _, _, err := strict.Range(ctx, "/t/alpha/", 0, 0, ""); !errors.Is(err, crypto.ErrNotEncrypted) {
			t.Fatalf("strict.Range err = %v, want ErrNotEncrypted", err)
		}

		// Watch must fail closed without delivering plaintext downgrade bytes.
		wCtx, wCancel := context.WithCancel(ctx)
		defer wCancel()
		ws, err := strict.Watch(wCtx, "/t/alpha/", r1)
		if err != nil {
			t.Fatalf("strict.Watch: %v", err)
		}
		if ev, open := <-ws.Events(); open {
			t.Fatalf("strict.Watch delivered unencrypted event: %+v", ev)
		}
		if !errors.Is(ws.Err(), crypto.ErrNotEncrypted) {
			t.Fatalf("ws.Err() = %v, want ErrNotEncrypted", ws.Err())
		}
		if err := ws.RequestProgress(ctx); !errors.Is(err, crypto.ErrNotEncrypted) {
			t.Fatalf("ws.RequestProgress = %v, want ErrNotEncrypted", err)
		}
		canceledCtx, cancelNow := context.WithCancel(ctx)
		cancelNow()
		if err := ws.RequestProgress(canceledCtx); !errors.Is(err, context.Canceled) {
			t.Fatalf("ws.RequestProgress(canceled) = %v, want context.Canceled", err)
		}

		// Also verify Watch terminates on tampered ciphertext mid-stream without emitting raw ciphertext.
		liveCtx, liveCancel := context.WithCancel(ctx)
		defer liveCancel()
		liveWS, err := strict.Watch(liveCtx, "/sys/ca/signers/", 0)
		if err != nil {
			t.Fatalf("strict.Watch(signers): %v", err)
		}
		mustPut(t, strict, "/sys/ca/signers/ok", []byte("valid-signer"))
		ev, open := <-liveWS.Events()
		if !open || ev.Type != store.EventPut || string(ev.Value) != "valid-signer" {
			t.Fatalf("first event = (%+v, open=%v), want valid-signer", ev, open)
		}
		rawSigner, _, err := raw.Get(ctx, "/sys/ca/signers/ok", 0)
		if err != nil {
			t.Fatalf("raw.Get(signer): %v", err)
		}
		bad := bytes.Clone(rawSigner.Value)
		bad[len(bad)-1] ^= 0x80
		mustPut(t, raw, "/sys/ca/signers/bad", bad)
		if ev, open := <-liveWS.Events(); open {
			t.Fatalf("Watch leaked tampered event: %+v", ev)
		}
		if !errors.Is(liveWS.Err(), crypto.ErrDecryptFailed) {
			t.Fatalf("liveWS.Err() = %v, want ErrDecryptFailed", liveWS.Err())
		}

		// Legacy reader succeeds and ReEncrypt migrates plaintext to NYTRENC1.
		got, _, err := legacy.Get(ctx, key, 0)
		if err != nil || !bytes.Equal(got.Value, plain) {
			t.Fatalf("legacy.Get = (%q, %v), want (%q, nil)", got.Value, err, plain)
		}
		if _, err := crypto.ReEncrypt(ctx, raw, strict, []string{"/t/alpha/"}, 2); !errors.Is(err, crypto.ErrNotEncrypted) {
			t.Fatalf("strict ReEncrypt on legacy plaintext err = %v, want ErrNotEncrypted", err)
		}
		stats, err := crypto.ReEncrypt(ctx, raw, legacy, []string{"/t/alpha/"}, 2)
		if err != nil {
			t.Fatalf("legacy ReEncrypt: %v", err)
		}
		if stats.Scanned != 1 || stats.ReEncrypted != 1 || stats.Skipped != 0 || stats.Conflicts != 0 {
			t.Fatalf("legacy ReEncrypt stats = %+v, want {1 1 0 0}", stats)
		}
		gotStrict, _, err := strict.Get(ctx, key, 0)
		if err != nil || !bytes.Equal(gotStrict.Value, plain) {
			t.Fatalf("strict.Get after migration = (%q, %v), want (%q, nil)", gotStrict.Value, err, plain)
		}
	})
}

func TestLoadKeyRingPermissionsAndValidation(t *testing.T) {
	k1B64 := base64.StdEncoding.EncodeToString(testKey(1))
	k2B64 := base64.StdEncoding.EncodeToString(testKey(2))
	validDoc := formatKeyRingLKAL(map[string]struct {
		keyB64 string
		state  string
	}{
		"kek-1": {k1B64, "primary"},
		"kek-2": {k2B64, "decryptOnly"},
	})

	disk := sim.NewMemDisk()
	if err := disk.MkdirAll("/etc/nayutar", 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if crypto.KeyRingSchema() == nil {
		t.Fatal("KeyRingSchema() returned nil")
	}

	for _, perm := range []fs.FileMode{0o644, 0o640, 0o604, 0o620, 0o601, 0o777} {
		path := fmt.Sprintf("/etc/nayutar/ring-%o.lkal", perm)
		if err := disk.WriteFile(path, validDoc, perm); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
		if _, err := cryptotest.LoadKeyRing(disk, path, "kek-1", sim.NewDetRand(1)); !errors.Is(err, crypto.ErrInsecurePermissions) {
			t.Fatalf("LoadKeyRing(mode=%04o) err = %v, want ErrInsecurePermissions", perm, err)
		}
	}

	for _, perm := range []fs.FileMode{0o600, 0o400} {
		path := fmt.Sprintf("/etc/nayutar/ok-%o.lkal", perm)
		if err := disk.WriteFile(path, validDoc, perm); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
		ring, err := cryptotest.LoadKeyRing(disk, path, "kek-1", sim.NewDetRand(1))
		if err != nil {
			t.Fatalf("LoadKeyRing(mode=%04o): %v", perm, err)
		}
		if ring.PrimaryKeyID() != "kek-1" {
			t.Fatalf("PrimaryKeyID = %q, want kek-1", ring.PrimaryKeyID())
		}
		ring.Close()
	}

	if _, err := cryptotest.LoadKeyRing(nil, "/etc/nayutar/ok-600.lkal", "kek-1", sim.NewDetRand(1)); !errors.Is(err, crypto.ErrInvalidOption) {
		t.Fatalf("LoadKeyRing(nil disk) err = %v, want ErrInvalidOption", err)
	}
	if _, err := cryptotest.LoadKeyRing(disk, "", "kek-1", sim.NewDetRand(1)); !errors.Is(err, crypto.ErrInvalidOption) {
		t.Fatalf("LoadKeyRing(empty path) err = %v, want ErrInvalidOption", err)
	}
	if _, err := cryptotest.LoadKeyRing(disk, "/etc/nayutar/missing.lkal", "kek-1", sim.NewDetRand(1)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("LoadKeyRing(missing) err = %v, want fs.ErrNotExist", err)
	}
	if _, err := cryptotest.LoadKeyRing(disk, "/etc/nayutar", "kek-1", sim.NewDetRand(1)); !errors.Is(err, crypto.ErrInvalidKeyRing) {
		t.Fatalf("LoadKeyRing(dir) err = %v, want ErrInvalidKeyRing", err)
	}

	// Stub sim.Disk preserves special mode bits and non-regular types that MemDisk masks.
	for _, tc := range []struct {
		name string
		mode fs.FileMode
		want error
	}{
		{"setuid", fs.ModeSetuid | 0o600, crypto.ErrInsecurePermissions},
		{"setgid", fs.ModeSetgid | 0o600, crypto.ErrInsecurePermissions},
		{"sticky", fs.ModeSticky | 0o600, crypto.ErrInsecurePermissions},
		{"symlink", fs.ModeSymlink | 0o600, crypto.ErrInvalidKeyRing},
	} {
		t.Run("stub-mode/"+tc.name, func(t *testing.T) {
			sd := stubModeDisk{mode: tc.mode, data: validDoc}
			if _, err := cryptotest.LoadKeyRing(sd, "/etc/nayutar/ring.lkal", "kek-1", sim.NewDetRand(1)); !errors.Is(err, tc.want) {
				t.Fatalf("LoadKeyRing(%s mode=%v) err = %v, want %v", tc.name, tc.mode, err, tc.want)
			}
		})
	}

	shortB64 := base64.StdEncoding.EncodeToString(testKey(1)[:31])
	longB64 := base64.StdEncoding.EncodeToString(append(testKey(1), 0x42))
	rawB64 := base64.RawStdEncoding.EncodeToString(testKey(1))

	invalidCases := []struct {
		name      string
		primaryID string
		content   string
	}{
		{"invalid-syntax", "kek-1", `@lkal "0.1" keys { bad`},
		{"empty-keys", "kek-1", "@lkal \"0.1\"\nkeys {}\n"},
		{"unknown-state", "kek-1", fmt.Sprintf("@lkal \"0.1\"\nkeys { kek-1 { keyBase64 = %q state = .retired } }\n", k1B64)},
		{"bad-key-id-char", "kek/1", fmt.Sprintf("@lkal \"0.1\"\nkeys { \"kek/1\" { keyBase64 = %q state = .primary } }\n", k1B64)},
		{"duplicate-key-id", "kek-1", fmt.Sprintf("@lkal \"0.1\"\nkeys {\n  kek-1 { keyBase64 = %q state = .primary }\n  kek-1 { keyBase64 = %q state = .decryptOnly }\n}\n", k1B64, k2B64)},
		{"bad-base64", "kek-1", "@lkal \"0.1\"\nkeys { kek-1 { keyBase64 = \"not!valid!base64==\" state = .primary } }\n"},
		{"unpadded-base64", "kek-1", fmt.Sprintf("@lkal \"0.1\"\nkeys { kek-1 { keyBase64 = %q state = .primary } }\n", rawB64)},
		{"newline-in-base64", "kek-1", fmt.Sprintf("@lkal \"0.1\"\nkeys { kek-1 { keyBase64 = %q state = .primary } }\n", k1B64[:20]+"\n"+k1B64[20:])},
		{"short-key-31b", "kek-1", fmt.Sprintf("@lkal \"0.1\"\nkeys { kek-1 { keyBase64 = %q state = .primary } }\n", shortB64)},
		{"long-key-33b", "kek-1", fmt.Sprintf("@lkal \"0.1\"\nkeys { kek-1 { keyBase64 = %q state = .primary } }\n", longB64)},
		{"zero-primaries", "kek-1", fmt.Sprintf("@lkal \"0.1\"\nkeys { kek-1 { keyBase64 = %q state = .decryptOnly } }\n", k1B64)},
		{"two-primaries", "kek-1", fmt.Sprintf("@lkal \"0.1\"\nkeys {\n  kek-1 { keyBase64 = %q state = .primary }\n  kek-2 { keyBase64 = %q state = .primary }\n}\n", k1B64, k2B64)},
		{"primary-missing", "kek-9", string(validDoc)},
		{"primary-is-decrypt-only", "kek-2", string(validDoc)},
		{"empty-primary-arg", "", string(validDoc)},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			p := "/etc/nayutar/bad-" + tc.name + ".lkal"
			if err := disk.WriteFile(p, []byte(tc.content), 0o600); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			if _, err := cryptotest.LoadKeyRing(disk, p, tc.primaryID, sim.NewDetRand(1)); !errors.Is(err, crypto.ErrInvalidKeyRing) {
				t.Fatalf("LoadKeyRing(%s) err = %v, want ErrInvalidKeyRing", tc.name, err)
			}
		})
	}
}

func TestLocalKeyRingDefensiveCopyCloseAndOptions(t *testing.T) {
	ctx := t.Context()
	rawKey := testKey(5)
	ring, err := cryptotest.NewLocalKeyRing("kek-1", map[string][]byte{"kek-1": rawKey}, sim.NewDetRand(1))
	if err != nil {
		t.Fatalf("NewLocalKeyRing: %v", err)
	}
	// Mutating caller's slice must not affect the ring.
	clear(rawKey)

	dek := testKey(9)
	wrapped, err := ring.Wrap(ctx, "kek-1", dek, []byte("aad"))
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}
	if len(wrapped) != crypto.WrappedDEKSize {
		t.Fatalf("wrapped len = %d, want %d", len(wrapped), crypto.WrappedDEKSize)
	}
	unwrapped, err := ring.Unwrap(ctx, "kek-1", wrapped, []byte("aad"))
	if err != nil || !bytes.Equal(unwrapped, dek) {
		t.Fatalf("Unwrap mismatch: err=%v", err)
	}
	if _, err := ring.Wrap(ctx, "kek-1", dek[:16], []byte("aad")); !errors.Is(err, crypto.ErrInvalidOption) {
		t.Fatalf("Wrap(short dek) err = %v, want ErrInvalidOption", err)
	}
	if _, err := ring.Unwrap(ctx, "kek-1", wrapped[:10], []byte("aad")); !errors.Is(err, crypto.ErrCorruptEnvelope) {
		t.Fatalf("Unwrap(short wrapped) err = %v, want ErrCorruptEnvelope", err)
	}

	ring.Close()
	if _, err := ring.Wrap(ctx, "kek-1", dek, []byte("aad")); !errors.Is(err, crypto.ErrUnknownKEK) {
		t.Fatalf("Wrap after Close err = %v, want ErrUnknownKEK", err)
	}
	if _, err := ring.Unwrap(ctx, "kek-1", wrapped, []byte("aad")); !errors.Is(err, crypto.ErrUnknownKEK) {
		t.Fatalf("Unwrap after Close err = %v, want ErrUnknownKEK", err)
	}

	// Constructor validation.
	raw := memstore.New()
	r2 := mustRing(t, "kek-1", map[string][]byte{"kek-1": testKey(1)}, 2)
	if _, err := crypto.New(nil, crypto.Options{Wrapper: r2}); !errors.Is(err, crypto.ErrInvalidOption) {
		t.Fatalf("New(nil store) err = %v, want ErrInvalidOption", err)
	}
	if _, err := crypto.New(raw, crypto.Options{}); !errors.Is(err, crypto.ErrInvalidOption) {
		t.Fatalf("New(nil wrapper) err = %v, want ErrInvalidOption", err)
	}
	if _, err := crypto.New(raw, crypto.Options{Wrapper: r2, ExtraPrefixes: []string{""}}); !errors.Is(err, crypto.ErrInvalidOption) {
		t.Fatalf("New(empty extra prefix) err = %v, want ErrInvalidOption", err)
	}
	if _, err := crypto.NewLocalKeyRing("kek-1", nil); !errors.Is(err, crypto.ErrInvalidKeyRing) {
		t.Fatalf("NewLocalKeyRing(empty) err = %v, want ErrInvalidKeyRing", err)
	}
	if _, err := crypto.NewLocalKeyRing("kek-2", map[string][]byte{"kek-1": testKey(1)}); !errors.Is(err, crypto.ErrInvalidKeyRing) {
		t.Fatalf("NewLocalKeyRing(missing primary) err = %v, want ErrInvalidKeyRing", err)
	}
}

func TestDefaultShouldEncryptAndExtraPrefixes(t *testing.T) {
	cases := []struct {
		key  string
		want bool
	}{
		{"/t/alpha/o/core/secret/db", true},
		{"/t/a-1/o/core/secret/my.db-2", true},
		{"/sys/ca/signers/root-1", true},
		{"/sys/ca/signers/int-1", true},
		{"/sys/ca/signers/nested/id", true},
		{"/t/alpha/own/core/secret/db", false},
		{"/t/alpha/ref/secret/db/unit.work.nayutar/u1", false},
		{"/t/alpha/o/core/configmap/cfg", false},
		{"/t/alpha/o/work.nayutar/secret/db", false},
		{"/t/alpha/o/core/secret/", false},
		{"/t/alpha/o/core/secret", false},
		{"/t/alpha/o/core/secret/db/extra", false},
		{"/t/Alpha/o/core/secret/db", false},
		{"/t//o/core/secret/db", false},
		{"/t/alpha/bind/abcdef", false},
		{"/sys/ca/signers/", false},
		{"/sys/ca/signers", false},
		{"/sys/ca/signers2/root-1", false},
		{"/sys/ca/bundle", false},
		{"/sys/csr/req-1", false},
		{"/sys/join-tokens/abc123", false},
		{"/sys/tenants/alpha", false},
		{"/sys/nodes/node-1", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := crypto.DefaultShouldEncrypt(tc.key); got != tc.want {
			t.Errorf("DefaultShouldEncrypt(%q) = %v, want %v", tc.key, got, tc.want)
		}
		if got := crypto.DefaultMatcher()(tc.key); got != tc.want {
			t.Errorf("DefaultMatcher()(%q) = %v, want %v", tc.key, got, tc.want)
		}
	}

	m, err := crypto.NewMatcher([]string{"/t/alpha/o/core/configmap/"})
	if err != nil {
		t.Fatalf("NewMatcher: %v", err)
	}
	if !m("/t/alpha/o/core/configmap/app") {
		t.Fatal("expected extra prefix configmap in alpha to match")
	}
	if m("/t/beta/o/core/configmap/app") {
		t.Fatal("unexpected match for configmap in beta")
	}
	if !m("/t/beta/o/core/secret/db") {
		t.Fatal("expected default secret match to remain enabled")
	}
	if _, err := crypto.NewMatcher([]string{"/t/alpha/", ""}); !errors.Is(err, crypto.ErrInvalidOption) {
		t.Fatalf("NewMatcher(empty prefix) err = %v, want ErrInvalidOption", err)
	}
}

func TestTwoPhaseKEKRotationAndReEncrypt(t *testing.T) {
	ctx := t.Context()
	raw := memstore.New()
	k1 := testKey(11)
	k2 := testKey(22)

	// Phase 0: encrypt with kek-1.
	ring0 := mustRing(t, "kek-1", map[string][]byte{"kek-1": k1}, 1)
	enc0 := mustStore(t, raw, crypto.Options{Wrapper: ring0}, sim.NewDetRand(2))

	const (
		sec1  = "/t/alpha/o/core/secret/db"
		sec2  = "/t/beta/o/core/secret/api"
		sec3  = "/t/alpha/o/core/secret/new"
		sign1 = "/sys/ca/signers/root-1"
		cfg1  = "/t/alpha/o/core/configmap/app"
		own1  = "/t/alpha/own/core/secret/db"
	)
	mustPut(t, enc0, sec1, []byte("db-pass-1"))
	mustPut(t, enc0, sec2, []byte("api-key-2"))
	mustPut(t, enc0, sign1, []byte("ca-private-key"))
	mustPut(t, enc0, cfg1, []byte("plain-config"))
	mustPut(t, enc0, own1, []byte("ownership-meta"))

	// Unmatched keys remain plaintext in raw store.
	if kv, _, err := raw.Get(ctx, cfg1, 0); err != nil || string(kv.Value) != "plain-config" {
		t.Fatalf("raw configmap = (%q, %v), want plain-config", kv.Value, err)
	}
	if kv, _, err := raw.Get(ctx, own1, 0); err != nil || string(kv.Value) != "ownership-meta" {
		t.Fatalf("raw own = (%q, %v), want ownership-meta", kv.Value, err)
	}

	// Phase 1: distribute kek-2 as decryptOnly, keep kek-1 primary.
	disk := sim.NewMemDisk()
	phase1Doc := formatKeyRingLKAL(map[string]struct {
		keyB64 string
		state  string
	}{
		"kek-1": {base64.StdEncoding.EncodeToString(k1), "primary"},
		"kek-2": {base64.StdEncoding.EncodeToString(k2), "decryptOnly"},
	})
	if err := disk.WriteFile("/ring.lkal", phase1Doc, 0o600); err != nil {
		t.Fatalf("WriteFile phase1: %v", err)
	}
	ring1, err := cryptotest.LoadKeyRing(disk, "/ring.lkal", "kek-1", sim.NewDetRand(3))
	if err != nil {
		t.Fatalf("LoadKeyRing phase1: %v", err)
	}
	defer ring1.Close()

	// Phase 2: promote kek-2 to primary, keep kek-1 decryptOnly.
	phase2Doc := formatKeyRingLKAL(map[string]struct {
		keyB64 string
		state  string
	}{
		"kek-1": {base64.StdEncoding.EncodeToString(k1), "decryptOnly"},
		"kek-2": {base64.StdEncoding.EncodeToString(k2), "primary"},
	})
	if err := disk.WriteFile("/ring.lkal", phase2Doc, 0o600); err != nil {
		t.Fatalf("WriteFile phase2: %v", err)
	}
	ring2, err := cryptotest.LoadKeyRing(disk, "/ring.lkal", "kek-2", sim.NewDetRand(4))
	if err != nil {
		t.Fatalf("LoadKeyRing phase2: %v", err)
	}
	defer ring2.Close()
	enc2 := mustStore(t, raw, crypto.Options{Wrapper: ring2}, sim.NewDetRand(5))

	// New write uses kek-2; phase-1 replica can already decrypt it.
	mustPut(t, enc2, sec3, []byte("new-secret-3"))
	enc1 := mustStore(t, raw, crypto.Options{Wrapper: ring1}, sim.NewDetRand(6))
	if kv, _, err := enc1.Get(ctx, sec3, 0); err != nil || string(kv.Value) != "new-secret-3" {
		t.Fatalf("phase1 read of phase2 write = (%q, %v)", kv.Value, err)
	}

	// ReEncrypt rotates sec1, sec2, sign1 and skips cfg1, own1, sec3.
	stats, err := crypto.ReEncrypt(ctx, raw, enc2, []string{"/t/", "/sys/ca/signers/"}, 3)
	if err != nil {
		t.Fatalf("ReEncrypt: %v", err)
	}
	if stats.Scanned != 6 || stats.ReEncrypted != 3 || stats.Skipped != 3 || stats.Conflicts != 0 {
		t.Fatalf("ReEncrypt stats = %+v, want {6 3 3 0}", stats)
	}

	// Second pass is a no-op.
	stats2, err := crypto.ReEncrypt(ctx, raw, enc2, []string{"/t/", "/sys/ca/signers/"}, 3)
	if err != nil {
		t.Fatalf("ReEncrypt second pass: %v", err)
	}
	if stats2.Scanned != 6 || stats2.ReEncrypted != 0 || stats2.Skipped != 6 || stats2.Conflicts != 0 {
		t.Fatalf("second ReEncrypt stats = %+v, want {6 0 6 0}", stats2)
	}

	// Drop kek-1 completely; every secret and signer remains readable under kek-2 only.
	ring3 := mustRing(t, "kek-2", map[string][]byte{"kek-2": k2}, 7)
	enc3 := mustStore(t, raw, crypto.Options{Wrapper: ring3}, sim.NewDetRand(8))
	want := map[string]string{
		sec1:  "db-pass-1",
		sec2:  "api-key-2",
		sec3:  "new-secret-3",
		sign1: "ca-private-key",
		cfg1:  "plain-config",
		own1:  "ownership-meta",
	}
	for k, w := range want {
		kv, _, err := enc3.Get(ctx, k, 0)
		if err != nil || string(kv.Value) != w {
			t.Fatalf("enc3.Get(%q) = (%q, %v), want (%q, nil)", k, kv.Value, err, w)
		}
	}
}

type stubModeFileInfo struct {
	name string
	size int64
	mode fs.FileMode
}

func (fi stubModeFileInfo) Name() string       { return fi.name }
func (fi stubModeFileInfo) Size() int64        { return fi.size }
func (fi stubModeFileInfo) Mode() fs.FileMode  { return fi.mode }
func (fi stubModeFileInfo) ModTime() time.Time { return time.Time{} }
func (fi stubModeFileInfo) IsDir() bool        { return fi.mode.IsDir() }
func (fi stubModeFileInfo) Sys() any           { return nil }

type stubModeDisk struct {
	mode fs.FileMode
	data []byte
}

func (d stubModeDisk) ReadFile(string) ([]byte, error)             { return bytes.Clone(d.data), nil }
func (d stubModeDisk) WriteFile(string, []byte, fs.FileMode) error { return fs.ErrPermission }
func (d stubModeDisk) MkdirAll(string, fs.FileMode) error          { return fs.ErrPermission }
func (d stubModeDisk) Remove(string) error                         { return fs.ErrPermission }
func (d stubModeDisk) Stat(name string) (fs.FileInfo, error) {
	return stubModeFileInfo{name: name, size: int64(len(d.data)), mode: d.mode}, nil
}

type hookStore struct {
	store.Store
	beforeTxn   func(ctx context.Context, cmps []store.Cmp, ops []store.Op)
	beforeRange func(ctx context.Context, prefix string, atRev store.Rev, limit int, cont string)
}

func (h *hookStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	if h.beforeTxn != nil {
		h.beforeTxn(ctx, cmps, ops)
	}
	return h.Store.Txn(ctx, cmps, ops)
}

func (h *hookStore) Range(ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error) {
	if h.beforeRange != nil {
		h.beforeRange(ctx, prefix, atRev, limit, cont)
	}
	return h.Store.Range(ctx, prefix, atRev, limit, cont)
}

func TestReEncryptConflictsAndPagination(t *testing.T) {
	ctx := t.Context()
	k1 := testKey(31)
	k2 := testKey(32)
	const key = "/t/alpha/o/core/secret/contended"

	t.Run("retry-on-old-kek-update", func(t *testing.T) {
		raw := memstore.New()
		enc1 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-1", map[string][]byte{"kek-1": k1}, 1)}, sim.NewDetRand(2))
		enc2 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-2", map[string][]byte{"kek-1": k1, "kek-2": k2}, 3)}, sim.NewDetRand(4))
		mustPut(t, enc1, key, []byte("v1"))

		var fired atomic.Bool
		hs := &hookStore{
			Store: raw,
			beforeTxn: func(ctx context.Context, _ []store.Cmp, _ []store.Op) {
				if fired.CompareAndSwap(false, true) {
					_, _, _ = enc1.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: key, Value: []byte("v2")}})
				}
			},
		}
		stats, err := crypto.ReEncrypt(ctx, hs, enc2, []string{"/t/"}, 2)
		if err != nil {
			t.Fatalf("ReEncrypt: %v", err)
		}
		if stats.Conflicts != 1 || stats.ReEncrypted != 1 || stats.Skipped != 0 {
			t.Fatalf("stats = %+v, want conflicts=1 reencrypted=1 skipped=0", stats)
		}
		kv, _, err := enc2.Get(ctx, key, 0)
		if err != nil || string(kv.Value) != "v2" {
			t.Fatalf("got (%q, %v), want v2", kv.Value, err)
		}
	})

	t.Run("skip-when-concurrently-migrated", func(t *testing.T) {
		raw := memstore.New()
		enc1 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-1", map[string][]byte{"kek-1": k1}, 1)}, sim.NewDetRand(2))
		enc2 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-2", map[string][]byte{"kek-1": k1, "kek-2": k2}, 3)}, sim.NewDetRand(4))
		mustPut(t, enc1, key, []byte("v1"))

		var fired atomic.Bool
		hs := &hookStore{
			Store: raw,
			beforeTxn: func(ctx context.Context, _ []store.Cmp, _ []store.Op) {
				if fired.CompareAndSwap(false, true) {
					_, _, _ = enc2.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: key, Value: []byte("v2-new-kek")}})
				}
			},
		}
		stats, err := crypto.ReEncrypt(ctx, hs, enc2, []string{"/t/"}, 2)
		if err != nil {
			t.Fatalf("ReEncrypt: %v", err)
		}
		if stats.Conflicts != 1 || stats.ReEncrypted != 0 || stats.Skipped != 1 {
			t.Fatalf("stats = %+v, want conflicts=1 reencrypted=0 skipped=1", stats)
		}
	})

	t.Run("skip-when-concurrently-deleted", func(t *testing.T) {
		raw := memstore.New()
		enc1 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-1", map[string][]byte{"kek-1": k1}, 1)}, sim.NewDetRand(2))
		enc2 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-2", map[string][]byte{"kek-1": k1, "kek-2": k2}, 3)}, sim.NewDetRand(4))
		mustPut(t, enc1, key, []byte("v1"))

		var fired atomic.Bool
		hs := &hookStore{
			Store: raw,
			beforeTxn: func(ctx context.Context, _ []store.Cmp, _ []store.Op) {
				if fired.CompareAndSwap(false, true) {
					_, _, _ = raw.Txn(ctx, nil, []store.Op{{Type: store.OpDelete, Key: key}})
				}
			},
		}
		stats, err := crypto.ReEncrypt(ctx, hs, enc2, []string{"/t/"}, 2)
		if err != nil {
			t.Fatalf("ReEncrypt: %v", err)
		}
		if stats.Conflicts != 1 || stats.ReEncrypted != 0 || stats.Skipped != 1 {
			t.Fatalf("stats = %+v, want conflicts=1 reencrypted=0 skipped=1", stats)
		}
	})

	t.Run("bounded-conflict-failure", func(t *testing.T) {
		raw := memstore.New()
		enc1 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-1", map[string][]byte{"kek-1": k1}, 1)}, sim.NewDetRand(2))
		enc2 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-2", map[string][]byte{"kek-1": k1, "kek-2": k2}, 3)}, sim.NewDetRand(4))
		mustPut(t, enc1, key, []byte("v0"))

		var n atomic.Int32
		hs := &hookStore{
			Store: raw,
			beforeTxn: func(ctx context.Context, _ []store.Cmp, _ []store.Op) {
				v := fmt.Sprintf("v-%d", n.Add(1))
				_, _, _ = enc1.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: key, Value: []byte(v)}})
			},
		}
		stats, err := crypto.ReEncrypt(ctx, hs, enc2, []string{"/t/"}, 2)
		if err == nil {
			t.Fatal("expected error after conflict retry exhaustion")
		}
		if stats.Conflicts != 3 || stats.ReEncrypted != 0 {
			t.Fatalf("stats = %+v, want conflicts=3 reencrypted=0", stats)
		}
	})

	t.Run("pagination-over-150-keys", func(t *testing.T) {
		raw := memstore.New()
		enc1 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-1", map[string][]byte{"kek-1": k1}, 1)}, sim.NewDetRand(2))
		enc2 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-2", map[string][]byte{"kek-1": k1, "kek-2": k2}, 3)}, sim.NewDetRand(4))
		const total = 150
		for i := range total {
			mustPut(t, enc1, fmt.Sprintf("/t/alpha/o/core/secret/s-%03d", i), fmt.Appendf(nil, "val-%d", i))
		}
		stats, err := crypto.ReEncrypt(ctx, raw, enc2, []string{"/t/"}, 1)
		if err != nil {
			t.Fatalf("ReEncrypt pagination: %v", err)
		}
		if stats.Scanned != total || stats.ReEncrypted != total {
			t.Fatalf("stats = %+v, want scanned=%d reencrypted=%d", stats, total, total)
		}
	})

	t.Run("pagination-pinned-page2-retries-stale-conflict", func(t *testing.T) {
		raw := memstore.New()
		enc1 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-1", map[string][]byte{"kek-1": k1}, 1)}, sim.NewDetRand(2))
		enc2 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-2", map[string][]byte{"kek-1": k1, "kek-2": k2}, 3)}, sim.NewDetRand(4))
		const total = 150
		for i := range total {
			mustPut(t, enc1, fmt.Sprintf("/t/alpha/o/core/secret/s-%03d", i), fmt.Appendf(nil, "val-%d", i))
		}
		const page2Key = "/t/alpha/o/core/secret/s-140"
		var fired atomic.Bool
		hs := &hookStore{
			Store: raw,
			beforeTxn: func(ctx context.Context, _ []store.Cmp, _ []store.Op) {
				if fired.CompareAndSwap(false, true) {
					_, _, _ = enc2.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: page2Key, Value: []byte("live-update-kek2")}})
				}
			},
		}
		stats, err := crypto.ReEncrypt(ctx, hs, enc2, []string{"/t/"}, 1)
		if err != nil {
			t.Fatalf("ReEncrypt with maxRetries=1: %v", err)
		}
		if stats.Scanned != total || stats.ReEncrypted != total-1 || stats.Skipped != 1 || stats.Conflicts != 1 {
			t.Fatalf("stats = %+v, want scanned=%d reencrypted=%d skipped=1 conflicts=1", stats, total, total-1)
		}
		kv, _, err := enc2.Get(ctx, page2Key, 0)
		if err != nil || string(kv.Value) != "live-update-kek2" {
			t.Fatalf("page2Key = (%q, %v), want live-update-kek2", kv.Value, err)
		}
	})

	t.Run("pinned-snapshot-pagination-and-compaction", func(t *testing.T) {
		t.Run("pins-first-page-rev", func(t *testing.T) {
			raw := memstore.New()
			enc1 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-1", map[string][]byte{"kek-1": k1}, 1)}, sim.NewDetRand(2))
			enc2 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-2", map[string][]byte{"kek-1": k1, "kek-2": k2}, 3)}, sim.NewDetRand(4))
			const total = 150
			for i := range total {
				mustPut(t, enc1, fmt.Sprintf("/t/alpha/o/core/secret/s-%03d", i), fmt.Appendf(nil, "val-%d", i))
			}
			seededRev, err := raw.CurrentRev(ctx)
			if err != nil {
				t.Fatalf("CurrentRev: %v", err)
			}

			var rangeRevs []store.Rev
			hs := &hookStore{
				Store: raw,
				beforeRange: func(_ context.Context, _ string, atRev store.Rev, _ int, _ string) {
					rangeRevs = append(rangeRevs, atRev)
				},
			}
			stats, err := crypto.ReEncrypt(ctx, hs, enc2, []string{"/t/"}, 1)
			if err != nil {
				t.Fatalf("ReEncrypt: %v", err)
			}
			if stats.Scanned != total || stats.ReEncrypted != total {
				t.Fatalf("stats = %+v, want scanned=%d reencrypted=%d", stats, total, total)
			}
			if len(rangeRevs) != 2 || rangeRevs[0] != 0 || rangeRevs[1] != seededRev {
				t.Fatalf("range atRevs = %v, want [0 %d]", rangeRevs, seededRev)
			}
		})

		t.Run("compaction-returns-err-compacted", func(t *testing.T) {
			raw := memstore.New()
			enc1 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-1", map[string][]byte{"kek-1": k1}, 1)}, sim.NewDetRand(2))
			enc2 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-2", map[string][]byte{"kek-1": k1, "kek-2": k2}, 3)}, sim.NewDetRand(4))
			const total = 150
			for i := range total {
				mustPut(t, enc1, fmt.Sprintf("/t/alpha/o/core/secret/s-%03d", i), fmt.Appendf(nil, "val-%d", i))
			}
			seededRev, err := raw.CurrentRev(ctx)
			if err != nil {
				t.Fatalf("CurrentRev: %v", err)
			}
			var compacted atomic.Bool
			hs := &hookStore{
				Store: raw,
				beforeRange: func(rctx context.Context, _ string, _ store.Rev, _ int, cont string) {
					if cont != "" && compacted.CompareAndSwap(false, true) {
						if cerr := raw.Compact(rctx, seededRev+1); cerr != nil {
							t.Fatalf("Compact: %v", cerr)
						}
					}
				},
			}
			if _, err := crypto.ReEncrypt(ctx, hs, enc2, []string{"/t/"}, 1); !errors.Is(err, store.ErrCompacted) {
				t.Fatalf("ReEncrypt after compaction err = %v, want ErrCompacted", err)
			}
		})
	})

	t.Run("invalid-args", func(t *testing.T) {
		raw := memstore.New()
		enc := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-1", map[string][]byte{"kek-1": k1}, 1)}, sim.NewDetRand(2))
		if _, err := crypto.ReEncrypt(ctx, nil, enc, nil, 0); !errors.Is(err, crypto.ErrInvalidOption) {
			t.Fatalf("nil raw err = %v", err)
		}
		if _, err := crypto.ReEncrypt(ctx, raw, nil, nil, 0); !errors.Is(err, crypto.ErrInvalidOption) {
			t.Fatalf("nil enc err = %v", err)
		}
		if _, err := crypto.ReEncrypt(ctx, raw, enc, nil, -1); !errors.Is(err, crypto.ErrInvalidOption) {
			t.Fatalf("negative retries err = %v", err)
		}
	})
}

func TestVerifyReEncrypted(t *testing.T) {
	ctx := t.Context()
	k1 := testKey(51)
	k2 := testKey(52)

	t.Run("mixed-old-primary-plaintext-then-reencrypt", func(t *testing.T) {
		raw := memstore.New()
		enc1 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-1", map[string][]byte{"kek-1": k1}, 1)}, sim.NewDetRand(2))
		enc2 := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-2", map[string][]byte{"kek-1": k1, "kek-2": k2}, 3)}, sim.NewDetRand(4))
		enc2Legacy := mustStore(t, raw, crypto.Options{
			Wrapper:                  mustRing(t, "kek-2", map[string][]byte{"kek-1": k1, "kek-2": k2}, 5),
			AllowLegacyPlaintextRead: true,
		}, sim.NewDetRand(6))

		mustPut(t, enc1, "/t/alpha/o/core/secret/old-1", []byte("old-secret-1"))
		mustPut(t, enc1, "/sys/ca/signers/old-ca", []byte("old-signer"))
		mustPut(t, enc2, "/t/alpha/o/core/secret/cur-1", []byte("primary-secret-1"))
		mustPut(t, raw, "/t/beta/o/core/secret/plain-1", []byte("legacy-plaintext-secret"))
		mustPut(t, enc2, "/t/alpha/o/core/configmap/cfg-1", []byte("unmatched-config"))
		mustPut(t, enc2, "/t/alpha/own/core/secret/old-1", []byte("unmatched-own"))

		revBefore, err := raw.CurrentRev(ctx)
		if err != nil {
			t.Fatalf("CurrentRev before: %v", err)
		}

		var txnCalls atomic.Int32
		hs := &hookStore{
			Store: raw,
			beforeTxn: func(context.Context, []store.Cmp, []store.Op) {
				txnCalls.Add(1)
			},
		}

		prefixes := []string{"/t/", "/sys/ca/signers/"}
		report, err := crypto.VerifyReEncrypted(ctx, hs, enc2, prefixes)
		if !errors.Is(err, crypto.ErrReEncryptIncomplete) {
			t.Fatalf("VerifyReEncrypted before migration err = %v, want ErrReEncryptIncomplete", err)
		}
		if !errors.Is(err, crypto.ErrNotEncrypted) {
			t.Fatalf("VerifyReEncrypted before migration err = %v, want wrapped ErrNotEncrypted", err)
		}
		if txnCalls.Load() != 0 {
			t.Fatalf("VerifyReEncrypted executed %d Txn calls, want 0", txnCalls.Load())
		}
		revAfterVerify1, err := raw.CurrentRev(ctx)
		if err != nil {
			t.Fatalf("CurrentRev after verify1: %v", err)
		}
		if revAfterVerify1 != revBefore {
			t.Fatalf("store revision changed during VerifyReEncrypted: got %d, want %d", revAfterVerify1, revBefore)
		}
		if report.Revision != revBefore || report.Scanned != 6 || report.Matched != 4 || report.Skipped != 2 {
			t.Fatalf("report summary = %+v, want Revision=%d Scanned=6 Matched=4 Skipped=2", report, revBefore)
		}
		if report.Plaintext != 1 || report.Corrupt != 0 || report.KEKCounts["kek-1"] != 2 || report.KEKCounts["kek-2"] != 1 || len(report.KEKCounts) != 2 {
			t.Fatalf("report counts = %+v, want kek-1=2 kek-2=1 Plaintext=1 Corrupt=0", report)
		}

		if _, err := crypto.ReEncrypt(ctx, raw, enc2Legacy, prefixes, 3); err != nil {
			t.Fatalf("ReEncrypt: %v", err)
		}

		revAfterReEncrypt, err := raw.CurrentRev(ctx)
		if err != nil {
			t.Fatalf("CurrentRev after ReEncrypt: %v", err)
		}
		reportAfter, err := crypto.VerifyReEncrypted(ctx, hs, enc2, prefixes)
		if err != nil {
			t.Fatalf("VerifyReEncrypted after migration err = %v, want nil", err)
		}
		if txnCalls.Load() != 0 {
			t.Fatalf("VerifyReEncrypted after executed %d Txn calls, want 0", txnCalls.Load())
		}
		revAfterVerify2, err := raw.CurrentRev(ctx)
		if err != nil {
			t.Fatalf("CurrentRev after verify2: %v", err)
		}
		if revAfterVerify2 != revAfterReEncrypt {
			t.Fatalf("store revision changed during post-ReEncrypt VerifyReEncrypted: got %d, want %d", revAfterVerify2, revAfterReEncrypt)
		}
		if reportAfter.Revision != revAfterReEncrypt || reportAfter.Scanned != 6 || reportAfter.Matched != 4 || reportAfter.Skipped != 2 {
			t.Fatalf("reportAfter summary = %+v, want Revision=%d Scanned=6 Matched=4 Skipped=2", reportAfter, revAfterReEncrypt)
		}
		if reportAfter.Plaintext != 0 || reportAfter.Corrupt != 0 || reportAfter.KEKCounts["kek-2"] != 4 || len(reportAfter.KEKCounts) != 1 {
			t.Fatalf("reportAfter counts = %+v, want kek-2=4 Plaintext=0 Corrupt=0", reportAfter)
		}
	})

	t.Run("corrupt-envelope-counted-and-fails", func(t *testing.T) {
		raw := memstore.New()
		enc := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-2", map[string][]byte{"kek-2": k2}, 1)}, sim.NewDetRand(2))
		mustPut(t, enc, "/t/alpha/o/core/secret/good", []byte("good"))
		mustPut(t, raw, "/t/alpha/o/core/secret/bad", append([]byte(crypto.Magic), 0x99))

		revBefore, err := raw.CurrentRev(ctx)
		if err != nil {
			t.Fatalf("CurrentRev: %v", err)
		}
		report, err := crypto.VerifyReEncrypted(ctx, raw, enc, []string{"/t/"})
		if !errors.Is(err, crypto.ErrReEncryptIncomplete) || !errors.Is(err, crypto.ErrCorruptEnvelope) {
			t.Fatalf("VerifyReEncrypted corrupt err = %v, want ErrReEncryptIncomplete and ErrCorruptEnvelope", err)
		}
		if report.Corrupt != 1 || report.Plaintext != 0 || report.KEKCounts["kek-2"] != 1 || report.Matched != 2 {
			t.Fatalf("report = %+v, want kek-2=1 Corrupt=1 Plaintext=0 Matched=2", report)
		}
		revAfter, err := raw.CurrentRev(ctx)
		if err != nil {
			t.Fatalf("CurrentRev after: %v", err)
		}
		if revAfter != revBefore {
			t.Fatalf("store revision changed: got %d, want %d", revAfter, revBefore)
		}
	})

	t.Run("pinned-snapshot-across-pages-and-prefixes", func(t *testing.T) {
		raw := memstore.New()
		enc := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-2", map[string][]byte{"kek-2": k2}, 1)}, sim.NewDetRand(2))
		const total = 150
		for i := range total {
			mustPut(t, enc, fmt.Sprintf("/t/alpha/o/core/secret/s-%03d", i), fmt.Appendf(nil, "val-%d", i))
		}
		mustPut(t, enc, "/sys/ca/signers/s-1", []byte("signer"))
		snapRev, err := raw.CurrentRev(ctx)
		if err != nil {
			t.Fatalf("CurrentRev: %v", err)
		}

		var rangeRevs []store.Rev
		var mutated atomic.Bool
		hs := &hookStore{
			Store: raw,
			beforeRange: func(rctx context.Context, _ string, atRev store.Rev, _ int, cont string) {
				rangeRevs = append(rangeRevs, atRev)
				if cont != "" && mutated.CompareAndSwap(false, true) {
					mustPut(t, raw, "/t/alpha/o/core/secret/s-145", []byte("late-plaintext"))
					mustPut(t, raw, "/sys/ca/signers/s-2", []byte("late-signer-plaintext"))
				}
			},
		}
		report, err := crypto.VerifyReEncrypted(ctx, hs, enc, []string{"/t/", "/sys/ca/signers/"})
		if err != nil {
			t.Fatalf("VerifyReEncrypted pinned snapshot err = %v, want nil", err)
		}
		if len(rangeRevs) != 3 || rangeRevs[0] != 0 || rangeRevs[1] != snapRev || rangeRevs[2] != snapRev {
			t.Fatalf("range atRevs = %v, want [0 %d %d]", rangeRevs, snapRev, snapRev)
		}
		if report.Revision != snapRev || report.KEKCounts["kek-2"] != total+1 {
			t.Fatalf("report = %+v, want Revision=%d kek-2=%d", report, snapRev, total+1)
		}

		// Subsequent call sees the post-mutation state and fails.
		reportNext, err := crypto.VerifyReEncrypted(ctx, raw, enc, []string{"/t/", "/sys/ca/signers/"})
		if !errors.Is(err, crypto.ErrReEncryptIncomplete) || !errors.Is(err, crypto.ErrNotEncrypted) {
			t.Fatalf("VerifyReEncrypted after mutation err = %v, want ErrReEncryptIncomplete + ErrNotEncrypted", err)
		}
		if reportNext.Plaintext != 2 || reportNext.KEKCounts["kek-2"] != total {
			t.Fatalf("reportNext = %+v, want Plaintext=2 kek-2=%d", reportNext, total)
		}
	})

	t.Run("compaction-during-scan-returns-err-compacted", func(t *testing.T) {
		raw := memstore.New()
		enc := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-2", map[string][]byte{"kek-2": k2}, 1)}, sim.NewDetRand(2))
		const total = 150
		for i := range total {
			mustPut(t, enc, fmt.Sprintf("/t/alpha/o/core/secret/s-%03d", i), fmt.Appendf(nil, "val-%d", i))
		}
		snapRev, err := raw.CurrentRev(ctx)
		if err != nil {
			t.Fatalf("CurrentRev: %v", err)
		}
		var compacted atomic.Bool
		hs := &hookStore{
			Store: raw,
			beforeRange: func(rctx context.Context, _ string, _ store.Rev, _ int, cont string) {
				if cont != "" && compacted.CompareAndSwap(false, true) {
					mustPut(t, enc, "/t/alpha/o/core/secret/extra", []byte("bump"))
					if cerr := raw.Compact(rctx, snapRev+1); cerr != nil {
						t.Fatalf("Compact: %v", cerr)
					}
				}
			},
		}
		if _, err := crypto.VerifyReEncrypted(ctx, hs, enc, []string{"/t/"}); !errors.Is(err, store.ErrCompacted) {
			t.Fatalf("VerifyReEncrypted after compaction err = %v, want ErrCompacted", err)
		}
	})

	t.Run("invalid-args", func(t *testing.T) {
		raw := memstore.New()
		enc := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-1", map[string][]byte{"kek-1": k1}, 1)}, sim.NewDetRand(2))
		if _, err := crypto.VerifyReEncrypted(ctx, nil, enc, nil); !errors.Is(err, crypto.ErrInvalidOption) {
			t.Fatalf("nil raw err = %v", err)
		}
		if _, err := crypto.VerifyReEncrypted(ctx, raw, nil, nil); !errors.Is(err, crypto.ErrInvalidOption) {
			t.Fatalf("nil enc err = %v", err)
		}
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := crypto.VerifyReEncrypted(cctx, raw, enc, []string{"/t/"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled ctx err = %v", err)
		}
	})
}

func TestNoSecretOrKEKLeakageInErrors(t *testing.T) {
	ctx := t.Context()
	secretPlain := "TOP_SECRET_CANARY_TOKEN_987654321"
	kekBytes := []byte("KEK_MATERIAL_CANARY_0123456789AB")
	kekB64 := base64.StdEncoding.EncodeToString(kekBytes)
	kekHex := hex.EncodeToString(kekBytes)
	badB64Canary := "BAD_KEK_CANARY_NOT_BASE64!!!"

	checkClean := func(label string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: expected error, got nil", label)
		}
		msg := err.Error()
		for _, needle := range []string{secretPlain, string(kekBytes), kekB64, kekHex, badB64Canary} {
			if strings.Contains(msg, needle) {
				t.Fatalf("%s: error message leaked sensitive substring %q: %s", label, needle, msg)
			}
		}
	}

	raw := memstore.New()
	ring1 := mustRing(t, "kek-1", map[string][]byte{"kek-1": kekBytes}, 1)
	enc1 := mustStore(t, raw, crypto.Options{Wrapper: ring1}, sim.NewDetRand(2))
	const key = "/t/alpha/o/core/secret/canary"

	// Plaintext downgrade error must not contain plaintext bytes.
	mustPut(t, raw, key, []byte(secretPlain))
	_, _, err := enc1.Get(ctx, key, 0)
	checkClean("plaintext-downgrade", err)

	// Corrupt envelope error must not contain payload bytes.
	mustPut(t, raw, key, append([]byte(crypto.Magic), []byte(secretPlain)...))
	_, _, err = enc1.Get(ctx, key, 0)
	checkClean("corrupt-envelope", err)

	// Wrong KEK / unknown KEK errors must not leak KEK bytes.
	mustPut(t, enc1, key, []byte(secretPlain))
	encWrong := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-1", map[string][]byte{"kek-1": testKey(77)}, 3)}, sim.NewDetRand(4))
	_, _, err = encWrong.Get(ctx, key, 0)
	checkClean("wrong-kek", err)

	encMissing := mustStore(t, raw, crypto.Options{Wrapper: mustRing(t, "kek-2", map[string][]byte{"kek-2": kekBytes}, 5)}, sim.NewDetRand(6))
	_, _, err = encMissing.Get(ctx, key, 0)
	checkClean("unknown-kek", err)

	// LoadKeyRing errors must not echo keyBase64 text on syntax, schema, base64, length, or permission failure.
	disk := sim.NewMemDisk()
	files := []struct {
		name string
		perm fs.FileMode
		body string
	}{
		{"parse", 0o600, fmt.Sprintf("@lkal \"0.1\"\nkeys { kek-1 { keyBase64 = %q ", kekB64)},
		{"schema", 0o600, fmt.Sprintf("@lkal \"0.1\"\nkeys { kek-1 { keyBase64 = %q state = .bogus } }\n", kekB64)},
		{"bad-b64", 0o600, fmt.Sprintf("@lkal \"0.1\"\nkeys { kek-1 { keyBase64 = %q state = .primary } }\n", badB64Canary)},
		{"perm", 0o644, fmt.Sprintf("@lkal \"0.1\"\nkeys { kek-1 { keyBase64 = %q state = .primary } }\n", kekB64)},
		{"mismatch", 0o600, fmt.Sprintf("@lkal \"0.1\"\nkeys { kek-1 { keyBase64 = %q state = .decryptOnly } }\n", kekB64)},
	}
	for _, tc := range files {
		p := "/" + tc.name + ".lkal"
		if err := disk.WriteFile(p, []byte(tc.body), tc.perm); err != nil {
			t.Fatalf("WriteFile(%s): %v", tc.name, err)
		}
		_, err := cryptotest.LoadKeyRing(disk, p, "kek-1", sim.NewDetRand(7))
		checkClean("load-"+tc.name, err)
	}
}

func newMatchAllEncryptedStore(t *testing.T) store.Store {
	t.Helper()
	ring := mustRing(t, "kek-contract", map[string][]byte{"kek-contract": testKey(42)}, 42)
	return mustStore(t, memstore.New(), crypto.Options{
		Wrapper:       ring,
		ShouldEncrypt: crypto.MatchAll(),
	}, sim.NewDetRand(43))
}

func TestNewDefaultCryptoRandProducesDistinctNonces(t *testing.T) {
	ctx := t.Context()
	raw := memstore.New()
	const kekID = "kek-default"

	ring, err := crypto.NewLocalKeyRing(kekID, map[string][]byte{kekID: testKey(7)})
	if err != nil {
		t.Fatalf("NewLocalKeyRing: %v", err)
	}
	t.Cleanup(ring.Close)

	enc, err := crypto.New(raw, crypto.Options{Wrapper: ring})
	if err != nil {
		t.Fatalf("crypto.New: %v", err)
	}

	const key = "/t/alpha/o/core/secret/default-rand"
	plain := []byte("same-secret-sealed-twice")
	r1 := mustPut(t, enc, key, plain)
	r2 := mustPut(t, enc, key, plain)

	blob1, _, err := raw.Get(ctx, key, r1)
	if err != nil {
		t.Fatalf("raw.Get(r1): %v", err)
	}
	blob2, _, err := raw.Get(ctx, key, r2)
	if err != nil {
		t.Fatalf("raw.Get(r2): %v", err)
	}

	wrappedStart := 11 + len(kekID) + 2
	dataNonceStart := wrappedStart + crypto.WrappedDEKSize
	wrapNonce1 := blob1.Value[wrappedStart : wrappedStart+crypto.NonceSize]
	wrapNonce2 := blob2.Value[wrappedStart : wrappedStart+crypto.NonceSize]
	dataNonce1 := blob1.Value[dataNonceStart : dataNonceStart+crypto.NonceSize]
	dataNonce2 := blob2.Value[dataNonceStart : dataNonceStart+crypto.NonceSize]

	if bytes.Equal(wrapNonce1, wrapNonce2) {
		t.Fatalf("two seals reused wrap nonce: %x", wrapNonce1)
	}
	if bytes.Equal(dataNonce1, dataNonce2) {
		t.Fatalf("two seals reused data nonce: %x", dataNonce1)
	}

	for _, rev := range []store.Rev{r1, r2} {
		got, _, err := enc.Get(ctx, key, rev)
		if err != nil || !bytes.Equal(got.Value, plain) {
			t.Fatalf("enc.Get(rev=%d) = (%q, %v), want (%q, nil)", rev, got.Value, err, plain)
		}
	}

	disk := sim.NewMemDisk()
	doc := formatKeyRingLKAL(map[string]struct {
		keyB64 string
		state  string
	}{
		kekID: {base64.StdEncoding.EncodeToString(testKey(8)), "primary"},
	})
	if err := disk.WriteFile("/ring.lkal", doc, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	loaded, err := crypto.LoadKeyRing(disk, "/ring.lkal", kekID)
	if err != nil {
		t.Fatalf("LoadKeyRing: %v", err)
	}
	t.Cleanup(loaded.Close)
	w1, err := loaded.Wrap(ctx, kekID, testKey(9), []byte("aad"))
	if err != nil {
		t.Fatalf("Wrap 1: %v", err)
	}
	w2, err := loaded.Wrap(ctx, kekID, testKey(9), []byte("aad"))
	if err != nil {
		t.Fatalf("Wrap 2: %v", err)
	}
	if bytes.Equal(w1[:crypto.NonceSize], w2[:crypto.NonceSize]) {
		t.Fatalf("LoadKeyRing reused wrap nonce: %x", w1[:crypto.NonceSize])
	}
}

func TestEncryptedStoreContract(t *testing.T) {
	storetest.RunSynctest(t, newMatchAllEncryptedStore)
}

func TestEncryptedStoreLinearizability(t *testing.T) {
	storetest.RunLinearizabilitySynctest(t, newMatchAllEncryptedStore)
}
