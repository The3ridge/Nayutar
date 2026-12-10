package crypto

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

// CASignersPrefix is the canonical store key prefix for built-in CA signing key records.
const CASignersPrefix = "/sys/ca/signers/"

// Matcher reports whether the value stored at key must be encrypted.
type Matcher func(key string) bool

// DefaultShouldEncrypt reports whether key belongs to the default encrypted key set:
// canonical tenant core/secret objects (/t/<tenant>/o/core/secret/<name>) and
// built-in CA signer records (/sys/ca/signers/<id>).
func DefaultShouldEncrypt(key string) bool {
	if strings.HasPrefix(key, "/t/") {
		parsed, err := keyspace.Parse(key)
		return err == nil &&
			parsed.Family == keyspace.FamilyObject &&
			parsed.Object.Group == "core" &&
			parsed.Object.Kind == "secret"
	}
	if strings.HasPrefix(key, CASignersPrefix) {
		return len(key) > len(CASignersPrefix)
	}
	return false
}

// DefaultMatcher returns the default key encryption matcher.
func DefaultMatcher() Matcher {
	return DefaultShouldEncrypt
}

// MatchAll returns a Matcher that encrypts every store key.
func MatchAll() Matcher {
	return func(string) bool { return true }
}

// NewMatcher returns a Matcher covering DefaultShouldEncrypt plus any non-empty extraPrefixes.
func NewMatcher(extraPrefixes []string) (Matcher, error) {
	return buildMatcher(DefaultShouldEncrypt, extraPrefixes)
}

func buildMatcher(base func(string) bool, extraPrefixes []string) (Matcher, error) {
	for i, p := range extraPrefixes {
		if p == "" {
			return nil, fmt.Errorf("%w: extra prefix at index %d is empty", ErrInvalidOption, i)
		}
	}
	if base == nil {
		base = DefaultShouldEncrypt
	}
	if len(extraPrefixes) == 0 {
		return base, nil
	}
	extras := slices.Clone(extraPrefixes)
	return func(key string) bool {
		if base(key) {
			return true
		}
		for _, p := range extras {
			if strings.HasPrefix(key, p) {
				return true
			}
		}
		return false
	}, nil
}
