package crypto

import (
	"context"
	"errors"
	"fmt"

	"github.com/Kaikei-e/Nayutar/core/store"
)

const reEncryptPageSize = 128

// ReEncryptStats reports counts gathered during an online CAS re-encryption pass.
type ReEncryptStats struct {
	Scanned     int
	ReEncrypted int
	Skipped     int
	Conflicts   int
}

// ReEncrypt scans raw under each prefix and atomically re-encrypts matched keys whose
// NYTRENC1 header does not match enc.PrimaryKeyID() using compare-and-swap on ModRev.
// When enc was constructed with AllowLegacyPlaintextRead, unencrypted matched keys are
// migrated to NYTRENC1 as well.
func ReEncrypt(ctx context.Context, raw store.Store, enc *EncryptedStore, prefixes []string, maxRetries int) (ReEncryptStats, error) {
	if raw == nil {
		return ReEncryptStats{}, fmt.Errorf("%w: nil raw store", ErrInvalidOption)
	}
	if enc == nil {
		return ReEncryptStats{}, fmt.Errorf("%w: nil encrypted store", ErrInvalidOption)
	}
	if maxRetries < 0 {
		return ReEncryptStats{}, fmt.Errorf("%w: negative maxRetries %d", ErrInvalidOption, maxRetries)
	}
	primaryID := enc.PrimaryKeyID()
	if err := validateEnvelopeKEKID(primaryID); err != nil {
		return ReEncryptStats{}, fmt.Errorf("%w: invalid primary KEK ID: %s", ErrInvalidKeyRing, err.Error())
	}
	if err := ctx.Err(); err != nil {
		return ReEncryptStats{}, err
	}

	var stats ReEncryptStats
	for _, prefix := range prefixes {
		cont := ""
		for {
			kvs, _, next, err := raw.Range(ctx, prefix, 0, reEncryptPageSize, cont)
			if err != nil {
				return stats, err
			}
			for _, kv := range kvs {
				stats.Scanned++
				if !enc.ShouldEncrypt(kv.Key) {
					stats.Skipped++
					continue
				}
				if err := reEncryptKey(ctx, raw, enc, primaryID, kv, maxRetries, &stats); err != nil {
					return stats, err
				}
			}
			if next == "" {
				break
			}
			cont = next
		}
	}
	return stats, nil
}

func reEncryptKey(ctx context.Context, raw store.Store, enc *EncryptedStore, primaryID string, cur store.KV, maxRetries int, stats *ReEncryptStats) error {
	for attempt := 0; ; attempt++ {
		kekID, ok, err := InspectHeader(cur.Value)
		if err != nil {
			return fmt.Errorf("%w: key %q", err, cur.Key)
		}
		if ok && kekID == primaryID {
			stats.Skipped++
			return nil
		}
		ct, err := reSealValue(ctx, enc, cur.Key, cur.Value, primaryID)
		if err != nil {
			return err
		}
		applied, _, err := raw.Txn(ctx,
			[]store.Cmp{{Key: cur.Key, Op: store.CmpEqual, ModRev: cur.ModRev}},
			[]store.Op{{Type: store.OpPut, Key: cur.Key, Value: ct}},
		)
		if err != nil {
			return err
		}
		if applied {
			stats.ReEncrypted++
			return nil
		}
		stats.Conflicts++
		if attempt >= maxRetries {
			return fmt.Errorf("crypto: re-encrypt conflict limit exceeded for key %q after %d retries", cur.Key, maxRetries)
		}
		latest, _, err := raw.Get(ctx, cur.Key, 0)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				stats.Skipped++
				return nil
			}
			return err
		}
		cur = latest
	}
}

func reSealValue(ctx context.Context, enc *EncryptedStore, key string, rawVal []byte, primaryID string) ([]byte, error) {
	pt, err := enc.decrypt(ctx, key, rawVal)
	if err != nil {
		return nil, err
	}
	defer clear(pt)
	return enc.encryptWithKEK(ctx, key, pt, primaryID)
}
