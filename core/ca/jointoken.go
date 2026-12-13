package ca

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Kaikei-e/Nayutar/core/sim"
)

const (
	JoinTokenPrefix     = "ntj2"
	JoinTokenIDLen      = 6
	JoinTokenSecretLen  = 32
	JoinTokenSaltBytes  = 16
	JoinTokenSPKILen    = sha256.Size * 2
	MinJoinTokenSPKIs   = 1
	MaxJoinTokenSPKIs   = 4
	DefaultJoinTokenTTL = 15 * time.Minute
	MinJoinTokenTTL     = 60 * time.Second
	MaxJoinTokenTTL     = 24 * time.Hour
	JoinTokenGCGrace    = time.Hour

	joinTokenFixedLen   = len(JoinTokenPrefix) + 1 + JoinTokenIDLen + 1 + 1 + JoinTokenSecretLen
	MinJoinTokenLen     = joinTokenFixedLen + MinJoinTokenSPKIs*JoinTokenSPKILen + (MinJoinTokenSPKIs - 1)
	MaxJoinTokenLen     = joinTokenFixedLen + MaxJoinTokenSPKIs*JoinTokenSPKILen + (MaxJoinTokenSPKIs - 1)
	joinTokenAlphabet   = "0123456789abcdefghijklmnopqrstuvwxyz"
	joinTokenRejectFrom = 252 // 36 * 7; reject >= 252 to eliminate modulo bias
	joinTokenHashDomain = "nayutar-join-token-v2:"
)

func isBase36Byte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z')
}

func isBase36Len(s string, want int) bool {
	if len(s) != want {
		return false
	}
	for i := range len(s) {
		if !isBase36Byte(s[i]) {
			return false
		}
	}
	return true
}

func isLowerHexLen(s string, minLen, maxLen int) bool {
	if len(s) < minLen || len(s) > maxLen {
		return false
	}
	for i := range len(s) {
		b := s[i]
		if (b < '0' || b > '9') && (b < 'a' || b > 'f') {
			return false
		}
	}
	return true
}

// ValidateJoinTokenID checks that id matches [a-z0-9]{6}.
func ValidateJoinTokenID(id string) error {
	if !isBase36Len(id, JoinTokenIDLen) {
		return fmt.Errorf("%w: join token ID must match [a-z0-9]{6}", ErrInvalidInput)
	}
	return nil
}

func randomBase36(n int, rng sim.Rand) string {
	out := make([]byte, n)
	var buf [64]byte
	i := 0
	for i < n {
		rng.Fill(buf[:])
		for _, b := range buf {
			if b >= joinTokenRejectFrom {
				continue
			}
			out[i] = joinTokenAlphabet[b%36]
			i++
			if i == n {
				break
			}
		}
	}
	return string(out)
}

// canonicalSPKIs reports whether spkis is 1..4 lowercase SHA-256 hex values in strictly ascending order.
func canonicalSPKIs(spkis []string) bool {
	if len(spkis) < MinJoinTokenSPKIs || len(spkis) > MaxJoinTokenSPKIs {
		return false
	}
	for i, s := range spkis {
		if !isLowerHexLen(s, JoinTokenSPKILen, JoinTokenSPKILen) {
			return false
		}
		if i > 0 && spkis[i-1] >= s {
			return false
		}
	}
	return true
}

// CanonicalJoinTokenSPKIs sorts spkis and rejects counts outside 1..4, invalid hex, and duplicates.
func CanonicalJoinTokenSPKIs(spkis []string) ([]string, error) {
	out := slices.Clone(spkis)
	slices.Sort(out)
	if !canonicalSPKIs(out) {
		return nil, fmt.Errorf("%w: join token requires %d..%d unique lowercase SPKI SHA-256 hex values", ErrInvalidInput, MinJoinTokenSPKIs, MaxJoinTokenSPKIs)
	}
	return out, nil
}

func hashJoinTokenSecretRaw(salt []byte, spkis []string, secret string) [sha256.Size]byte {
	h := sha256.New()
	h.Write(salt)
	h.Write([]byte(joinTokenHashDomain))
	h.Write([]byte(strings.Join(spkis, "-")))
	h.Write([]byte("."))
	h.Write([]byte(secret))
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return sum
}

// HashJoinTokenSecret computes hex(SHA-256(salt || "nayutar-join-token-v2:" || join(spkis, "-") || "." || secret)).
func HashJoinTokenSecret(salt []byte, spkis []string, secret string) (string, error) {
	if len(salt) != JoinTokenSaltBytes {
		return "", fmt.Errorf("%w: salt must be %d bytes", ErrInvalidInput, JoinTokenSaltBytes)
	}
	if !canonicalSPKIs(spkis) || !isBase36Len(secret, JoinTokenSecretLen) {
		return "", ErrInvalidJoinToken
	}
	sum := hashJoinTokenSecretRaw(salt, spkis, secret)
	return hex.EncodeToString(sum[:]), nil
}

// GenerateJoinToken creates a one-time node join token (ntj2.<tokenId>.<spki>[-<spki>...].<secret>)
// binding the intermediate CA SPKI set, and its store record containing only salt and SHA-256 hash.
func GenerateJoinToken(boundNode, createdBy string, intermediateSPKIs []string, ttl time.Duration, replaceExisting bool, now time.Time, rng sim.Rand) (string, JoinTokenRecord, error) {
	if err := ValidateLabel(boundNode); err != nil {
		return "", JoinTokenRecord{}, fmt.Errorf("%w: invalid boundNode", ErrInvalidInput)
	}
	spkis, err := CanonicalJoinTokenSPKIs(intermediateSPKIs)
	if err != nil {
		return "", JoinTokenRecord{}, err
	}
	if _, err := parseAnySVID(createdBy); err != nil {
		return "", JoinTokenRecord{}, fmt.Errorf("%w: invalid createdBy SPIFFE ID", ErrInvalidInput)
	}
	if err := validateTimestamp(now); err != nil {
		return "", JoinTokenRecord{}, err
	}
	if ttl == 0 {
		ttl = DefaultJoinTokenTTL
	}
	if ttl < MinJoinTokenTTL || ttl > MaxJoinTokenTTL {
		return "", JoinTokenRecord{}, fmt.Errorf("%w: join token TTL must be within [%s, %s]", ErrInvalidTTL, MinJoinTokenTTL, MaxJoinTokenTTL)
	}
	rng = defaultRand(rng)
	tokenID := randomBase36(JoinTokenIDLen, rng)
	secret := randomBase36(JoinTokenSecretLen, rng)

	var salt [JoinTokenSaltBytes]byte
	rng.Fill(salt[:])
	sum := hashJoinTokenSecretRaw(salt[:], spkis, secret)

	createdAt := now.UTC().Truncate(time.Second)
	expiresAt := createdAt.Add(ttl.Truncate(time.Second))
	if err := validateTimestamp(expiresAt); err != nil {
		return "", JoinTokenRecord{}, err
	}

	plaintext := FormatJoinToken(tokenID, spkis, secret)
	rec := JoinTokenRecord{
		TokenID:         tokenID,
		BoundNode:       boundNode,
		SaltHex:         hex.EncodeToString(salt[:]),
		SecretHashHex:   hex.EncodeToString(sum[:]),
		ReplaceExisting: replaceExisting,
		CreatedBy:       createdBy,
		CreatedAt:       createdAt,
		ExpiresAt:       expiresAt,
		Used:            false,
	}
	return plaintext, rec, nil
}

// FormatJoinToken renders the canonical ntj2 string. Callers must pass canonical spkis.
func FormatJoinToken(tokenID string, spkis []string, secret string) string {
	return JoinTokenPrefix + "." + tokenID + "." + strings.Join(spkis, "-") + "." + secret
}

// ParseJoinToken parses ntj2.<tokenId>.<spki>[-<spki>...].<secret> without echoing secret material on error.
// Only the canonical form (1..4 strictly ascending lowercase SPKI SHA-256 hex values) is accepted.
func ParseJoinToken(raw string) (tokenID string, spkis []string, secret string, err error) {
	if len(raw) < MinJoinTokenLen || len(raw) > MaxJoinTokenLen {
		return "", nil, "", ErrInvalidJoinToken
	}
	for i := range len(raw) {
		b := raw[i]
		if !isBase36Byte(b) && b != '.' && b != '-' {
			return "", nil, "", ErrInvalidJoinToken
		}
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 4 || parts[0] != JoinTokenPrefix {
		return "", nil, "", ErrInvalidJoinToken
	}
	tokenID, secret = parts[1], parts[3]
	if !isBase36Len(tokenID, JoinTokenIDLen) || !isBase36Len(secret, JoinTokenSecretLen) {
		return "", nil, "", ErrInvalidJoinToken
	}
	spkis = strings.Split(parts[2], "-")
	if !canonicalSPKIs(spkis) {
		return "", nil, "", ErrInvalidJoinToken
	}
	return tokenID, spkis, secret, nil
}

// VerifyJoinTokenSecret checks the SPKI set and secret against rec in constant time.
func VerifyJoinTokenSecret(rec JoinTokenRecord, spkis []string, secret string) bool {
	if !isLowerHexLen(rec.SaltHex, JoinTokenSaltBytes*2, JoinTokenSaltBytes*2) {
		return false
	}
	if !isLowerHexLen(rec.SecretHashHex, sha256.Size*2, sha256.Size*2) {
		return false
	}
	if !canonicalSPKIs(spkis) || !isBase36Len(secret, JoinTokenSecretLen) {
		return false
	}
	salt, err := hex.DecodeString(rec.SaltHex)
	if err != nil || len(salt) != JoinTokenSaltBytes {
		return false
	}
	want, err := hex.DecodeString(rec.SecretHashHex)
	if err != nil || len(want) != sha256.Size {
		return false
	}
	got := hashJoinTokenSecretRaw(salt, spkis, secret)
	return subtle.ConstantTimeCompare(got[:], want) == 1
}
