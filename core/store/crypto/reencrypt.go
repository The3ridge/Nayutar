package crypto

import (
	"context"
	"errors"
	"fmt"

	"github.com/Kaikei-e/Nayutar/core/store"
)

const reEncryptPageSize = 128

// ErrReEncryptIncomplete is returned when VerifyReEncrypted finds matched keys not sealed under the primary KEK.
var ErrReEncryptIncomplete = errors.New("crypto: re-encryption incomplete")

// ReEncryptStats reports counts gathered during an online CAS re-encryption pass.
type ReEncryptStats struct {
	Scanned     int
	ReEncrypted int
	Skipped     int
	Conflicts   int
}

// VerifyReport summarizes the encryption state of keys scanned by VerifyReEncrypted.
type VerifyReport struct {
	Revision  store.Rev
	Scanned   int
	Matched   int
	Skipped   int
	KEKCounts map[string]int
	Plaintext int
	Corrupt   int
}

// ReEncrypt scans raw under each prefix and atomically re-encrypts matched keys whose
// NYTRENC1 header does not match enc.PrimaryKeyID() using compare-and-swap on ModRev.
// When enc was constructed with AllowLegacyPlaintextRead, unencrypted matched keys are
// migrated to NYTRENC1 as well.
func ReEncrypt(ctx context.Context, raw store.Store, enc *EncryptedStore, prefixes []string, maxRetries int) (ReEncryptStats, error) {
	if maxRetries < 0 {
		return ReEncryptStats{}, fmt.Errorf("%w: negative maxRetries %d", ErrInvalidOption, maxRetries)
	}
	primaryID, err := validateReEncryptArgs(ctx, raw, enc)
	if err != nil {
		return ReEncryptStats{}, err
	}

	var stats ReEncryptStats
	for _, prefix := range prefixes {
		cont := ""
		var snapRev store.Rev
		for {
			kvs, rev, next, err := raw.Range(ctx, prefix, snapRev, reEncryptPageSize, cont)
			if err != nil {
				return stats, err
			}
			if snapRev == 0 {
				snapRev = rev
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

// VerifyReEncrypted scans raw under prefixes at one pinned revision without writing and
// returns a report with counts per KEK ID, plaintext values, and corrupt envelopes.
// It returns an error wrapping ErrReEncryptIncomplete when any matched key is not sealed
// under enc.PrimaryKeyID().
func VerifyReEncrypted(ctx context.Context, raw store.Store, enc *EncryptedStore, prefixes []string) (VerifyReport, error) {
	primaryID, err := validateReEncryptArgs(ctx, raw, enc)
	if err != nil {
		return VerifyReport{}, err
	}

	report := VerifyReport{
		KEKCounts: make(map[string]int),
	}
	var snapRev store.Rev
	for _, prefix := range prefixes {
		cont := ""
		for {
			kvs, rev, next, err := raw.Range(ctx, prefix, snapRev, reEncryptPageSize, cont)
			if err != nil {
				return report, err
			}
			if snapRev == 0 {
				snapRev = rev
				report.Revision = rev
			}
			for _, kv := range kvs {
				report.Scanned++
				if !enc.ShouldEncrypt(kv.Key) {
					report.Skipped++
					continue
				}
				report.Matched++
				kekID, ok, err := InspectHeader(kv.Value)
				if err != nil {
					report.Corrupt++
					continue
				}
				if !ok {
					report.Plaintext++
					continue
				}
				report.KEKCounts[kekID]++
			}
			if next == "" {
				break
			}
			cont = next
		}
	}
	if err := verifyReportError(primaryID, report); err != nil {
		return report, err
	}
	return report, nil
}

func validateReEncryptArgs(ctx context.Context, raw store.Store, enc *EncryptedStore) (string, error) {
	if raw == nil {
		return "", fmt.Errorf("%w: nil raw store", ErrInvalidOption)
	}
	if enc == nil {
		return "", fmt.Errorf("%w: nil encrypted store", ErrInvalidOption)
	}
	primaryID := enc.PrimaryKeyID()
	if err := validateEnvelopeKEKID(primaryID); err != nil {
		return "", fmt.Errorf("%w: invalid primary KEK ID: %s", ErrInvalidKeyRing, err.Error())
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return primaryID, nil
}

type verifyError struct {
	msg    string
	causes []error
}

func (e *verifyError) Error() string   { return e.msg }
func (e *verifyError) Unwrap() []error { return e.causes }

func verifyReportError(primaryID string, report VerifyReport) error {
	var nonPrimary int
	for kekID, count := range report.KEKCounts {
		if kekID != primaryID {
			nonPrimary += count
		}
	}
	if nonPrimary == 0 && report.Plaintext == 0 && report.Corrupt == 0 {
		return nil
	}
	causes := []error{ErrReEncryptIncomplete}
	if report.Plaintext > 0 {
		causes = append(causes, ErrNotEncrypted)
	}
	if report.Corrupt > 0 {
		causes = append(causes, ErrCorruptEnvelope)
	}
	return &verifyError{
		msg:    fmt.Sprintf("%s: nonPrimary=%d plaintext=%d corrupt=%d (want primary=%q)", ErrReEncryptIncomplete, nonPrimary, report.Plaintext, report.Corrupt, primaryID),
		causes: causes,
	}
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
