package cryptotest_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/crypto"
	"github.com/Kaikei-e/Nayutar/core/store/crypto/cryptotest"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
)

func testKEK(seed byte) []byte {
	k := make([]byte, crypto.KEKSize)
	for i := range k {
		k[i] = seed + byte(i*13)
	}
	return k
}

func TestDeterministicConstructorsAndNilRandRejection(t *testing.T) {
	ctx := t.Context()
	kek := testKEK(5)

	if _, err := cryptotest.NewLocalKeyRing("kek-1", map[string][]byte{"kek-1": kek}, nil); !errors.Is(err, crypto.ErrInvalidOption) {
		t.Fatalf("NewLocalKeyRing(nil rand) = %v, want ErrInvalidOption", err)
	}
	ring, err := cryptotest.NewLocalKeyRing("kek-1", map[string][]byte{"kek-1": kek}, sim.NewDetRand(1))
	if err != nil {
		t.Fatalf("NewLocalKeyRing: %v", err)
	}
	t.Cleanup(ring.Close)

	if _, err := cryptotest.New(memstore.New(), crypto.Options{Wrapper: ring}, nil); !errors.Is(err, crypto.ErrInvalidOption) {
		t.Fatalf("New(nil rand) = %v, want ErrInvalidOption", err)
	}

	disk := sim.NewMemDisk()
	doc := []byte("@lkal \"0.1\"\n\nkeys {\n\t\"kek-1\" {\n\t\tkeyBase64 = \"" + base64.StdEncoding.EncodeToString(kek) + "\"\n\t\tstate = .primary\n\t}\n}\n")
	if err := disk.WriteFile("/ring.lkal", doc, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := cryptotest.LoadKeyRing(disk, "/ring.lkal", "kek-1", nil); !errors.Is(err, crypto.ErrInvalidOption) {
		t.Fatalf("LoadKeyRing(nil rand) = %v, want ErrInvalidOption", err)
	}

	sealOnce := func() []byte {
		r, err := cryptotest.LoadKeyRing(disk, "/ring.lkal", "kek-1", sim.NewDetRand(11))
		if err != nil {
			t.Fatalf("LoadKeyRing: %v", err)
		}
		defer r.Close()
		raw := memstore.New()
		enc, err := cryptotest.New(raw, crypto.Options{Wrapper: r}, sim.NewDetRand(22))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		const key = "/t/alpha/o/core/secret/det"
		ok, _, err := enc.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: key, Value: []byte("payload")}})
		if err != nil || !ok {
			t.Fatalf("Txn = (%v, %v)", ok, err)
		}
		kv, _, err := raw.Get(ctx, key, 0)
		if err != nil {
			t.Fatalf("raw.Get: %v", err)
		}
		return kv.Value
	}

	b1 := sealOnce()
	b2 := sealOnce()
	if !bytes.Equal(b1, b2) {
		t.Fatalf("deterministic constructors produced divergent ciphertexts")
	}
}
