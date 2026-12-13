package crypto

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	_ "embed"
	"encoding/base64"
	"fmt"
	"io/fs"
	"strings"
	"sync"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/LKAL/schema"
	"github.com/Kaikei-e/Nayutar/core/sim"
)

const (
	// MaxKeyRingEntries is the maximum number of KEKs allowed in a LocalKeyRing.
	MaxKeyRingEntries = 64

	maxKeyRingFileBytes = 1 << 20
)

//go:embed keyring.schema.lkal
var keyringSchemaBytes []byte

var keyringSchema *schema.Schema

func init() {
	s, err := schema.Compile("keyring.schema.lkal", keyringSchemaBytes)
	if err != nil {
		panic("crypto: embedded keyring.schema.lkal failed to compile: " + err.Error())
	}
	keyringSchema = s
}

// KeyRingSchema returns the compiled LKAL v0.3 schema for local keyring files.
func KeyRingSchema() *schema.Schema {
	return keyringSchema
}

// KeyWrapper wraps and unwraps per-object 32-byte DEKs under named KEKs.
type KeyWrapper interface {
	PrimaryKeyID() string
	Wrap(ctx context.Context, kekID string, dek, aad []byte) ([]byte, error)
	Unwrap(ctx context.Context, kekID string, wrapped, aad []byte) ([]byte, error)
}

// ValidateKeyID checks that id is 1..255 ASCII bytes matching [A-Za-z0-9._-]+.
func ValidateKeyID(id string) error {
	if len(id) == 0 || len(id) > MaxKEKIDLen {
		return fmt.Errorf("%w: KEK ID length %d out of range [1, %d]", ErrInvalidKeyRing, len(id), MaxKEKIDLen)
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '.' && c != '_' && c != '-' {
			return fmt.Errorf("%w: invalid byte in KEK ID %q", ErrInvalidKeyRing, id)
		}
	}
	return nil
}

// LocalKeyRing holds 32-byte AES-256-GCM KEKs in memory and implements KeyWrapper.
type LocalKeyRing struct {
	mu        sync.RWMutex
	primaryID string
	keys      map[string][]byte
	rng       sim.Rand
}

var _ KeyWrapper = (*LocalKeyRing)(nil)

// NewLocalKeyRing constructs a LocalKeyRing with defensive copies of all 32-byte keys.
func NewLocalKeyRing(primaryKekID string, keys map[string][]byte) (*LocalKeyRing, error) {
	return newLocalKeyRingWithRand(primaryKekID, keys, sim.CryptoRand())
}

func newLocalKeyRingWithRand(primaryKekID string, keys map[string][]byte, rng sim.Rand) (*LocalKeyRing, error) {
	if err := ValidateKeyID(primaryKekID); err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("%w: keyring must contain at least one key", ErrInvalidKeyRing)
	}
	if len(keys) > MaxKeyRingEntries {
		return nil, fmt.Errorf("%w: keyring contains %d keys, max %d", ErrInvalidKeyRing, len(keys), MaxKeyRingEntries)
	}
	copied := make(map[string][]byte, len(keys))
	ok := false
	defer func() {
		if !ok {
			for _, k := range copied {
				clear(k)
			}
		}
	}()
	for id, raw := range keys {
		if err := ValidateKeyID(id); err != nil {
			return nil, err
		}
		if len(raw) != KEKSize {
			return nil, fmt.Errorf("%w: KEK %q has length %d, want %d", ErrInvalidKeyRing, id, len(raw), KEKSize)
		}
		copied[id] = bytes.Clone(raw)
	}
	if _, exists := copied[primaryKekID]; !exists {
		return nil, fmt.Errorf("%w: primary KEK %q not found in keyring", ErrInvalidKeyRing, primaryKekID)
	}
	if rng == nil {
		rng = sim.CryptoRand()
	}
	ok = true
	return &LocalKeyRing{
		primaryID: primaryKekID,
		keys:      copied,
		rng:       rng,
	}, nil
}

// LoadKeyRing loads, permission-checks, and schema-validates an LKAL keyring file via disk.
// It fails closed on non-regular files, group/other or special mode bits, schema or base64 errors,
// key lengths other than 32 bytes, or any mismatch with primaryKekID being the sole primary entry.
func LoadKeyRing(disk sim.Disk, path, primaryKekID string) (*LocalKeyRing, error) {
	return loadKeyRingWithRand(disk, path, primaryKekID, sim.CryptoRand())
}

func loadKeyRingWithRand(disk sim.Disk, path, primaryKekID string, rng sim.Rand) (*LocalKeyRing, error) {
	if disk == nil {
		return nil, fmt.Errorf("%w: nil disk", ErrInvalidOption)
	}
	if path == "" {
		return nil, fmt.Errorf("%w: empty keyring path", ErrInvalidOption)
	}
	info, err := disk.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("crypto: stat keyring %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: keyring %q is not a regular file", ErrInvalidKeyRing, path)
	}
	if info.Mode().Perm()&0o077 != 0 || info.Mode()&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky) != 0 {
		return nil, fmt.Errorf("%w: keyring %q has mode %04o", ErrInsecurePermissions, path, info.Mode().Perm())
	}
	if info.Size() > maxKeyRingFileBytes {
		return nil, fmt.Errorf("%w: keyring %q exceeds maximum file size", ErrInvalidKeyRing, path)
	}

	src, err := disk.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("crypto: read keyring %q: %w", path, err)
	}
	defer clear(src)
	if len(src) > maxKeyRingFileBytes {
		return nil, fmt.Errorf("%w: keyring %q exceeds maximum file size", ErrInvalidKeyRing, path)
	}

	// Do not propagate raw parser or schema diagnostics that could echo keyBase64 text.
	f, err := lkal.Parse(path, src)
	if err != nil {
		return nil, fmt.Errorf("%w: keyring %q failed to parse", ErrInvalidKeyRing, path)
	}
	if err := keyringSchema.Validate(f); err != nil {
		return nil, fmt.Errorf("%w: keyring %q failed schema validation", ErrInvalidKeyRing, path)
	}
	if err := ValidateKeyID(primaryKekID); err != nil {
		return nil, err
	}

	keysRec, hasKeys := findRecordField(f.Data(), "keys")
	if !hasKeys || len(keysRec.Fields) == 0 {
		return nil, fmt.Errorf("%w: keyring %q has no keys", ErrInvalidKeyRing, path)
	}

	rawKeys := make(map[string][]byte, len(keysRec.Fields))
	defer func() {
		for _, k := range rawKeys {
			clear(k)
		}
	}()

	primaryCount := 0
	foundPrimary := ""
	for _, entry := range keysRec.Fields {
		if err := ValidateKeyID(entry.Key); err != nil {
			return nil, err
		}
		if _, dup := rawKeys[entry.Key]; dup {
			return nil, fmt.Errorf("%w: duplicate KEK ID %q", ErrInvalidKeyRing, entry.Key)
		}
		rec, ok := entry.Value.(lkal.Record)
		if !ok {
			return nil, fmt.Errorf("%w: KEK %q entry is not a record", ErrInvalidKeyRing, entry.Key)
		}
		b64, ok := findStringField(rec, "keyBase64")
		if !ok || strings.ContainsAny(b64, "\r\n") {
			return nil, fmt.Errorf("%w: invalid base64 for KEK %q", ErrInvalidKeyRing, entry.Key)
		}
		decoded, err := base64.StdEncoding.Strict().DecodeString(b64)
		if err != nil {
			clear(decoded)
			return nil, fmt.Errorf("%w: invalid base64 for KEK %q", ErrInvalidKeyRing, entry.Key)
		}
		if len(decoded) != KEKSize {
			clear(decoded)
			return nil, fmt.Errorf("%w: KEK %q has decoded length %d, want %d", ErrInvalidKeyRing, entry.Key, len(decoded), KEKSize)
		}
		rawKeys[entry.Key] = decoded

		state, ok := findEnumField(rec, "state")
		if !ok {
			return nil, fmt.Errorf("%w: missing state for KEK %q", ErrInvalidKeyRing, entry.Key)
		}
		switch state {
		case "primary":
			primaryCount++
			foundPrimary = entry.Key
		case "decryptOnly":
		default:
			return nil, fmt.Errorf("%w: unknown state %q for KEK %q", ErrInvalidKeyRing, state, entry.Key)
		}
	}

	if primaryCount == 0 {
		return nil, fmt.Errorf("%w: keyring %q has no primary KEK", ErrInvalidKeyRing, path)
	}
	if primaryCount > 1 {
		return nil, fmt.Errorf("%w: keyring %q has %d primary KEKs, want 1", ErrInvalidKeyRing, path, primaryCount)
	}
	if _, exists := rawKeys[primaryKekID]; !exists {
		return nil, fmt.Errorf("%w: primary KEK %q not found in keyring", ErrInvalidKeyRing, primaryKekID)
	}
	if foundPrimary != primaryKekID {
		return nil, fmt.Errorf("%w: requested primary KEK %q does not match keyring primary %q", ErrInvalidKeyRing, primaryKekID, foundPrimary)
	}

	return newLocalKeyRingWithRand(primaryKekID, rawKeys, rng)
}

// PrimaryKeyID returns the identifier of the primary KEK used for new writes.
func (r *LocalKeyRing) PrimaryKeyID() string {
	return r.primaryID
}

// Wrap encrypts a 32-byte dek under kekID using AES-256-GCM and a fresh 12-byte nonce,
// returning nonce(12B) || ciphertext(32B) || tag(16B).
func (r *LocalKeyRing) Wrap(ctx context.Context, kekID string, dek, authData []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(dek) != DEKSize {
		return nil, fmt.Errorf("%w: DEK length %d, want %d", ErrInvalidOption, len(dek), DEKSize)
	}
	var nonce [NonceSize]byte
	r.rng.Fill(nonce[:])

	r.mu.RLock()
	defer r.mu.RUnlock()
	kek, ok := r.keys[kekID]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKEK, kekID)
	}
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, fmt.Errorf("crypto: initialize wrap cipher for %q: %w", kekID, err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("crypto: initialize wrap AEAD for %q: %w", kekID, err)
	}
	out := make([]byte, NonceSize, WrappedDEKSize)
	copy(out, nonce[:])
	return gcm.Seal(out, nonce[:], dek, authData), nil
}

// Unwrap decrypts a 60-byte AES-256-GCM wrapped DEK under kekID and returns a fresh 32-byte slice.
func (r *LocalKeyRing) Unwrap(ctx context.Context, kekID string, wrapped, authData []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(wrapped) != WrappedDEKSize {
		return nil, fmt.Errorf("%w: wrapped DEK length %d, want %d", ErrCorruptEnvelope, len(wrapped), WrappedDEKSize)
	}

	r.mu.RLock()
	defer r.mu.RUnlock()
	kek, ok := r.keys[kekID]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKEK, kekID)
	}
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, fmt.Errorf("%w: kek %q", ErrDecryptFailed, kekID)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("%w: kek %q", ErrDecryptFailed, kekID)
	}
	dek, err := gcm.Open(nil, wrapped[:NonceSize], wrapped[NonceSize:], authData)
	if err != nil {
		return nil, fmt.Errorf("%w: kek %q", ErrDecryptFailed, kekID)
	}
	if len(dek) != DEKSize {
		clear(dek)
		return nil, fmt.Errorf("%w: kek %q: unexpected DEK length %d", ErrDecryptFailed, kekID, len(dek))
	}
	return dek, nil
}

// Close zeroizes all KEK byte slices held by the keyring.
func (r *LocalKeyRing) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, k := range r.keys {
		clear(k)
		delete(r.keys, id)
	}
	r.keys = nil
}

func findRecordField(rec lkal.Record, key string) (lkal.Record, bool) {
	for _, f := range rec.Fields {
		if f.Key == key {
			r, ok := f.Value.(lkal.Record)
			return r, ok
		}
	}
	return lkal.Record{}, false
}

func findStringField(rec lkal.Record, key string) (string, bool) {
	for _, f := range rec.Fields {
		if f.Key == key {
			s, ok := f.Value.(lkal.String)
			return string(s), ok
		}
	}
	return "", false
}

func findEnumField(rec lkal.Record, key string) (string, bool) {
	for _, f := range rec.Fields {
		if f.Key == key {
			e, ok := f.Value.(lkal.Enum)
			return string(e), ok
		}
	}
	return "", false
}
