// Package crypto wraps a store.Store with NYTRENC1 single-envelope AES-256-GCM encryption at rest.
package crypto

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/Kaikei-e/Nayutar/core/sim"
)

const (
	// Magic identifies NYTRENC1 binary envelope blobs.
	Magic = "NYTRENC1"
	// FormatVersion is the binary format version encoded immediately after Magic.
	FormatVersion byte = 0x01
	// DEKSize is the byte length of each per-object AES-256 data encryption key.
	DEKSize = 32
	// KEKSize is the byte length of each local AES-256 key encryption key.
	KEKSize = 32
	// NonceSize is the AES-GCM standard nonce byte length.
	NonceSize = 12
	// TagSize is the AES-GCM authentication tag byte length.
	TagSize = 16
	// WrappedDEKSize is the byte length of a LocalKeyRing AES-256-GCM wrapped DEK (nonce || ct || tag).
	WrappedDEKSize = NonceSize + DEKSize + TagSize
	// MaxKEKIDLen is the maximum byte length of a KEK identifier.
	MaxKEKIDLen = 255

	aadPrefix       = "nayutar:enc:v1:"
	fixedHeaderSize = len(Magic) + 1 + 2
)

var magicBytes = []byte(Magic)

var (
	// ErrNotEncrypted is returned when a matched key holds data without the NYTRENC1 prefix.
	ErrNotEncrypted = errors.New("crypto: value is not encrypted")
	// ErrCorruptEnvelope is returned when a NYTRENC1 envelope has an invalid version, length, or truncation.
	ErrCorruptEnvelope = errors.New("crypto: corrupt envelope")
	// ErrUnknownKEK is returned when an envelope or caller references a KEK absent from the wrapper.
	ErrUnknownKEK = errors.New("crypto: unknown KEK")
	// ErrDecryptFailed is returned when DEK unwrapping or payload authentication fails.
	ErrDecryptFailed = errors.New("crypto: decryption failed")
	// ErrInvalidKeyRing is returned when a keyring file or in-memory key map fails validation.
	ErrInvalidKeyRing = errors.New("crypto: invalid keyring")
	// ErrInsecurePermissions is returned when a keyring file grants group/other or special mode bits.
	ErrInsecurePermissions = errors.New("crypto: insecure keyring file permissions")
	// ErrInvalidOption is returned when constructor or helper arguments are invalid.
	ErrInvalidOption = errors.New("crypto: invalid option")
)

type parsedEnvelope struct {
	kekID      string
	wrappedDEK []byte
	dataNonce  []byte
	sealedData []byte
}

func aad(storeKey, kekID string) []byte {
	out := make([]byte, 0, len(aadPrefix)+len(storeKey)+1+len(kekID))
	out = append(out, aadPrefix...)
	out = append(out, storeKey...)
	out = append(out, 0)
	out = append(out, kekID...)
	return out
}

func validateEnvelopeKEKID(kekID string) error {
	if len(kekID) == 0 || len(kekID) > MaxKEKIDLen {
		return fmt.Errorf("KEK ID length %d out of range [1, %d]", len(kekID), MaxKEKIDLen)
	}
	if strings.IndexByte(kekID, 0) >= 0 {
		return errors.New("KEK ID contains NUL byte")
	}
	return nil
}

// InspectHeader checks whether blob is a NYTRENC1 envelope and returns its KEK ID.
// It returns ("", false, nil) if blob does not begin with Magic, and wraps
// ErrCorruptEnvelope if blob begins with Magic but fails version or bounds checks.
func InspectHeader(blob []byte) (kekID string, ok bool, err error) {
	if !bytes.HasPrefix(blob, magicBytes) {
		return "", false, nil
	}
	env, err := parseEnvelope(blob)
	if err != nil {
		return "", false, err
	}
	return env.kekID, true, nil
}

func parseEnvelope(blob []byte) (parsedEnvelope, error) {
	if len(blob) < fixedHeaderSize {
		return parsedEnvelope{}, fmt.Errorf("%w: truncated header", ErrCorruptEnvelope)
	}
	if ver := blob[len(Magic)]; ver != FormatVersion {
		return parsedEnvelope{}, fmt.Errorf("%w: unsupported version 0x%02x", ErrCorruptEnvelope, ver)
	}
	kekIDLen := int(binary.BigEndian.Uint16(blob[len(Magic)+1 : fixedHeaderSize]))
	if kekIDLen == 0 || kekIDLen > MaxKEKIDLen {
		return parsedEnvelope{}, fmt.Errorf("%w: invalid KEK ID length %d", ErrCorruptEnvelope, kekIDLen)
	}
	if len(blob)-fixedHeaderSize < kekIDLen+2 {
		return parsedEnvelope{}, fmt.Errorf("%w: truncated KEK ID or wrapped DEK length", ErrCorruptEnvelope)
	}
	kekID := string(blob[fixedHeaderSize : fixedHeaderSize+kekIDLen])
	if strings.IndexByte(kekID, 0) >= 0 {
		return parsedEnvelope{}, fmt.Errorf("%w: KEK ID contains NUL byte", ErrCorruptEnvelope)
	}
	off := fixedHeaderSize + kekIDLen
	wrappedLen := int(binary.BigEndian.Uint16(blob[off : off+2]))
	if wrappedLen == 0 {
		return parsedEnvelope{}, fmt.Errorf("%w: empty wrapped DEK", ErrCorruptEnvelope)
	}
	off += 2
	if len(blob)-off < wrappedLen+NonceSize+TagSize {
		return parsedEnvelope{}, fmt.Errorf("%w: truncated payload", ErrCorruptEnvelope)
	}
	wrappedDEK := blob[off : off+wrappedLen]
	off += wrappedLen
	dataNonce := blob[off : off+NonceSize]
	sealedData := blob[off+NonceSize:]
	return parsedEnvelope{
		kekID:      kekID,
		wrappedDEK: wrappedDEK,
		dataNonce:  dataNonce,
		sealedData: sealedData,
	}, nil
}

func sealEnvelope(ctx context.Context, wrapper KeyWrapper, rng sim.Rand, storeKey, kekID string, plaintext []byte) ([]byte, error) {
	if err := validateEnvelopeKEKID(kekID); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidKeyRing, err.Error())
	}
	dek := make([]byte, DEKSize)
	defer clear(dek)
	rng.Fill(dek)

	authData := aad(storeKey, kekID)
	wrappedDEK, err := wrapper.Wrap(ctx, kekID, dek, authData)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		if errors.Is(err, ErrUnknownKEK) || errors.Is(err, ErrInvalidKeyRing) || errors.Is(err, ErrInvalidOption) {
			return nil, fmt.Errorf("%w: key %q kek %q", unwrapSentinel(err), storeKey, kekID)
		}
		return nil, fmt.Errorf("crypto: wrap DEK for key %q kek %q: %w", storeKey, kekID, err)
	}
	if len(wrappedDEK) == 0 || len(wrappedDEK) > math.MaxUint16 {
		return nil, fmt.Errorf("%w: wrapped DEK length %d out of range", ErrCorruptEnvelope, len(wrappedDEK))
	}

	block, err := aes.NewCipher(dek)
	if err != nil {
		return nil, fmt.Errorf("crypto: initialize AES cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("crypto: initialize AES-GCM: %w", err)
	}

	var dataNonce [NonceSize]byte
	rng.Fill(dataNonce[:])

	total := fixedHeaderSize + len(kekID) + 2 + len(wrappedDEK) + NonceSize + len(plaintext) + TagSize
	out := make([]byte, 0, total)
	out = append(out, magicBytes...)
	out = append(out, FormatVersion)
	out = binary.BigEndian.AppendUint16(out, uint16(len(kekID)))
	out = append(out, kekID...)
	out = binary.BigEndian.AppendUint16(out, uint16(len(wrappedDEK)))
	out = append(out, wrappedDEK...)
	out = append(out, dataNonce[:]...)
	out = gcm.Seal(out, dataNonce[:], plaintext, authData)
	return out, nil
}

func openEnvelope(ctx context.Context, wrapper KeyWrapper, storeKey string, blob []byte, allowLegacyPlaintext bool) ([]byte, error) {
	if !bytes.HasPrefix(blob, magicBytes) {
		if allowLegacyPlaintext {
			return cloneValue(blob), nil
		}
		return nil, fmt.Errorf("%w: key %q", ErrNotEncrypted, storeKey)
	}
	env, err := parseEnvelope(blob)
	if err != nil {
		return nil, fmt.Errorf("%w: key %q", err, storeKey)
	}

	authData := aad(storeKey, env.kekID)
	dek, err := wrapper.Unwrap(ctx, env.kekID, env.wrappedDEK, authData)
	defer clear(dek)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		if errors.Is(err, ErrUnknownKEK) {
			return nil, fmt.Errorf("%w: key %q kek %q", ErrUnknownKEK, storeKey, env.kekID)
		}
		if errors.Is(err, ErrCorruptEnvelope) {
			return nil, fmt.Errorf("%w: key %q kek %q", ErrCorruptEnvelope, storeKey, env.kekID)
		}
		return nil, fmt.Errorf("%w: key %q kek %q", ErrDecryptFailed, storeKey, env.kekID)
	}
	if len(dek) != DEKSize {
		return nil, fmt.Errorf("%w: key %q: unexpected DEK length %d", ErrDecryptFailed, storeKey, len(dek))
	}

	block, err := aes.NewCipher(dek)
	if err != nil {
		return nil, fmt.Errorf("%w: key %q: cipher initialization failed", ErrDecryptFailed, storeKey)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("%w: key %q: AEAD initialization failed", ErrDecryptFailed, storeKey)
	}

	pt, err := gcm.Open(nil, env.dataNonce, env.sealedData, authData)
	if err != nil {
		return nil, fmt.Errorf("%w: key %q kek %q", ErrDecryptFailed, storeKey, env.kekID)
	}
	if len(pt) == 0 {
		return nil, nil
	}
	return pt, nil
}

func unwrapSentinel(err error) error {
	switch {
	case errors.Is(err, ErrUnknownKEK):
		return ErrUnknownKEK
	case errors.Is(err, ErrInvalidKeyRing):
		return ErrInvalidKeyRing
	case errors.Is(err, ErrInvalidOption):
		return ErrInvalidOption
	default:
		return err
	}
}

func cloneValue(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	return bytes.Clone(b)
}
