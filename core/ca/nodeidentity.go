package ca

import (
	"bytes"
	"crypto/subtle"
	"crypto/x509"
	_ "embed"
	"fmt"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/LKAL/schema"
	"github.com/Kaikei-e/Nayutar/core/store"
)

//go:embed nodeidentity.schema.lkal
var nodeIdentitySchemaBytes []byte

var nodeIdentitySchema *schema.Schema

func init() {
	s, err := schema.Compile("nodeidentity.schema.lkal", nodeIdentitySchemaBytes)
	if err != nil {
		panic("ca: embedded nodeidentity.schema.lkal failed to compile: " + err.Error())
	}
	nodeIdentitySchema = s
}

const NodeIdentityKeyPrefix = "/sys/node-identities/"

// NodeIdentityKey returns /sys/node-identities/<node> after validating node as an RFC 1123 label.
func NodeIdentityKey(node string) (string, error) {
	if err := ValidateLabel(node); err != nil {
		return "", err
	}
	return NodeIdentityKeyPrefix + node, nil
}

// NodeIdentityRecord tracks a node's bootstrap generation lineage, active/previous SVID serials,
// and fail-closed revocation tombstone under /sys/node-identities/<node>.
type NodeIdentityRecord struct {
	Node               string
	Generation         int64
	BootstrapSerialHex string
	ActiveSerialHex    string
	PreviousSerialHex  string
	Revoked            bool
	UpdatedAt          time.Time
	ModRev             store.Rev
}

func validateNodeIdentityFields(rec NodeIdentityRecord, baseErr error) error {
	if rec.Node != "" {
		if err := ValidateLabel(rec.Node); err != nil {
			return fmt.Errorf("%w: invalid node label", baseErr)
		}
	}
	if rec.Generation < 1 || rec.Generation >= maxSafeInt {
		return fmt.Errorf("%w: generation out of range", baseErr)
	}
	if !isLowerHexLen(rec.BootstrapSerialHex, 1, 64) {
		return fmt.Errorf("%w: invalid bootstrapSerialHex", baseErr)
	}
	if !isLowerHexLen(rec.ActiveSerialHex, 1, 64) {
		return fmt.Errorf("%w: invalid activeSerialHex", baseErr)
	}
	if rec.PreviousSerialHex != "" && !isLowerHexLen(rec.PreviousSerialHex, 1, 64) {
		return fmt.Errorf("%w: invalid previousSerialHex", baseErr)
	}
	return nil
}

// EncodeNodeIdentity encodes rec into canonical unspaced LKAL-JSON validated against nodeidentity.schema.lkal.
func EncodeNodeIdentity(rec NodeIdentityRecord) ([]byte, error) {
	if err := validateNodeIdentityFields(rec, ErrInvalidInput); err != nil {
		return nil, err
	}
	updatedStr, err := formatTimestamp(rec.UpdatedAt)
	if err != nil {
		return nil, err
	}
	fields := make([]lkal.Field, 0, 6)
	fields = append(fields,
		lkal.Field{Key: "activeSerialHex", Value: lkal.String(rec.ActiveSerialHex)},
		lkal.Field{Key: "bootstrapSerialHex", Value: lkal.String(rec.BootstrapSerialHex)},
		lkal.Field{Key: "generation", Value: lkal.Int(rec.Generation)},
	)
	if rec.PreviousSerialHex != "" {
		fields = append(fields, lkal.Field{Key: "previousSerialHex", Value: lkal.String(rec.PreviousSerialHex)})
	}
	fields = append(fields,
		lkal.Field{Key: "revoked", Value: lkal.Bool(rec.Revoked)},
		lkal.Field{Key: "updatedAt", Value: lkal.String(updatedStr)},
	)
	raw, err := encodeCompactLKAL(nodeIdentitySchema, lkal.Record{Fields: fields})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return raw, nil
}

// DecodeNodeIdentity validates canonical LKAL-JSON against nodeidentity.schema.lkal.
func DecodeNodeIdentity(node string, value []byte, modRev store.Rev) (NodeIdentityRecord, error) {
	if err := ValidateLabel(node); err != nil {
		return NodeIdentityRecord{}, err
	}
	if len(value) == 0 || len(value) > MaxRecordBytes {
		return NodeIdentityRecord{}, fmt.Errorf("%w: node identity record size out of bounds", ErrCorruptRecord)
	}
	f, err := lkal.FromJSON(value)
	if err != nil {
		return NodeIdentityRecord{}, fmt.Errorf("%w: invalid node identity LKAL-JSON", ErrCorruptRecord)
	}
	if err := nodeIdentitySchema.Validate(f); err != nil {
		return NodeIdentityRecord{}, fmt.Errorf("%w: node identity schema validation failed", ErrCorruptRecord)
	}
	rec := NodeIdentityRecord{Node: node, ModRev: modRev}
	for _, fld := range f.Data().Fields {
		switch fld.Key {
		case "generation":
			rec.Generation = int64(fld.Value.(lkal.Int))
		case "bootstrapSerialHex":
			rec.BootstrapSerialHex = string(fld.Value.(lkal.String))
		case "activeSerialHex":
			rec.ActiveSerialHex = string(fld.Value.(lkal.String))
		case "previousSerialHex":
			rec.PreviousSerialHex = string(fld.Value.(lkal.String))
		case "revoked":
			rec.Revoked = bool(fld.Value.(lkal.Bool))
		case "updatedAt":
			t, err := parseTimestamp(string(fld.Value.(lkal.String)))
			if err != nil {
				return NodeIdentityRecord{}, err
			}
			rec.UpdatedAt = t
		}
	}
	canonical, err := EncodeNodeIdentity(rec)
	if err != nil || !bytes.Equal(canonical, value) {
		return NodeIdentityRecord{}, fmt.Errorf("%w: non-canonical node identity encoding", ErrCorruptRecord)
	}
	return rec, nil
}

// ApplyBootstrapNodeIdentity computes the pure bootstrap or re-bootstrap transition for /sys/node-identities/<node>.
// When cur is nil, generation starts at 1. When cur is non-nil, it requires cur.Revoked or replaceExisting,
// increments generation, clears previousSerialHex, and clears revoked.
func ApplyBootstrapNodeIdentity(cur *NodeIdentityRecord, node, newSerialHex string, replaceExisting bool, now time.Time) (NodeIdentityRecord, error) {
	if err := ValidateLabel(node); err != nil {
		return NodeIdentityRecord{}, fmt.Errorf("%w: invalid node label", ErrInvalidInput)
	}
	if !isLowerHexLen(newSerialHex, 1, 64) {
		return NodeIdentityRecord{}, fmt.Errorf("%w: invalid newSerialHex", ErrInvalidInput)
	}
	if err := validateTimestamp(now); err != nil {
		return NodeIdentityRecord{}, err
	}
	ts := now.UTC().Truncate(time.Second)
	if cur == nil {
		return NodeIdentityRecord{
			Node:               node,
			Generation:         1,
			BootstrapSerialHex: newSerialHex,
			ActiveSerialHex:    newSerialHex,
			Revoked:            false,
			UpdatedAt:          ts,
		}, nil
	}
	if err := validateNodeIdentityFields(*cur, ErrInvalidInput); err != nil {
		return NodeIdentityRecord{}, err
	}
	if cur.Node != "" && cur.Node != node {
		return NodeIdentityRecord{}, fmt.Errorf("%w: node identity record mismatch", ErrInvalidInput)
	}
	if !cur.Revoked && !replaceExisting {
		return NodeIdentityRecord{}, ErrNodeAlreadyExists
	}
	if cur.Generation+1 >= maxSafeInt {
		return NodeIdentityRecord{}, fmt.Errorf("%w: generation overflow", ErrInvalidInput)
	}
	return NodeIdentityRecord{
		Node:               node,
		Generation:         cur.Generation + 1,
		BootstrapSerialHex: newSerialHex,
		ActiveSerialHex:    newSerialHex,
		PreviousSerialHex:  "",
		Revoked:            false,
		UpdatedAt:          ts,
	}, nil
}

// ApplyRevokeNodeIdentity computes the pure revocation tombstone transition setting revoked=true
// without deleting the record or altering its generation lineage.
func ApplyRevokeNodeIdentity(cur *NodeIdentityRecord, now time.Time) (NodeIdentityRecord, error) {
	if cur == nil {
		return NodeIdentityRecord{}, ErrNodeIdentityNotFound
	}
	if err := validateNodeIdentityFields(*cur, ErrInvalidInput); err != nil {
		return NodeIdentityRecord{}, err
	}
	if err := validateTimestamp(now); err != nil {
		return NodeIdentityRecord{}, err
	}
	return NodeIdentityRecord{
		Node:               cur.Node,
		Generation:         cur.Generation,
		BootstrapSerialHex: cur.BootstrapSerialHex,
		ActiveSerialHex:    cur.ActiveSerialHex,
		PreviousSerialHex:  cur.PreviousSerialHex,
		Revoked:            true,
		UpdatedAt:          now.UTC().Truncate(time.Second),
	}, nil
}

// CheckNodeSerial verifies fail-closed that rec exists, is well-formed, is not revoked,
// and that serialHex matches rec.ActiveSerialHex or a non-empty rec.PreviousSerialHex.
func CheckNodeSerial(rec *NodeIdentityRecord, serialHex string) error {
	if !isLowerHexLen(serialHex, 1, 64) {
		return fmt.Errorf("%w: invalid certificate serialHex", ErrInvalidInput)
	}
	if rec == nil {
		return ErrNodeIdentityNotFound
	}
	if err := validateNodeIdentityFields(*rec, ErrCorruptRecord); err != nil {
		return err
	}
	if rec.Revoked {
		return ErrNodeRevoked
	}
	got := []byte(serialHex)
	matched := 0
	if len(rec.ActiveSerialHex) == len(got) && subtle.ConstantTimeCompare(got, []byte(rec.ActiveSerialHex)) == 1 {
		matched = 1
	}
	if rec.PreviousSerialHex != "" && len(rec.PreviousSerialHex) == len(got) && subtle.ConstantTimeCompare(got, []byte(rec.PreviousSerialHex)) == 1 {
		matched = 1
	}
	if matched != 1 {
		return ErrNodeSerialMismatch
	}
	return nil
}

// CheckNodeCertSerial verifies fail-closed that cert's canonical serial number matches rec.
func CheckNodeCertSerial(rec *NodeIdentityRecord, cert *x509.Certificate) error {
	serialHex, err := CertSerialHex(cert)
	if err != nil {
		return err
	}
	return CheckNodeSerial(rec, serialHex)
}

// ApplyRenewNodeIdentity computes the pure self-renewal transition after verifying presentedSerialHex
// against cur, shifting previousSerialHex = cur.ActiveSerialHex and activeSerialHex = newSerialHex.
func ApplyRenewNodeIdentity(cur *NodeIdentityRecord, presentedSerialHex, newSerialHex string, now time.Time) (NodeIdentityRecord, error) {
	if err := CheckNodeSerial(cur, presentedSerialHex); err != nil {
		return NodeIdentityRecord{}, err
	}
	if !isLowerHexLen(newSerialHex, 1, 64) {
		return NodeIdentityRecord{}, fmt.Errorf("%w: invalid newSerialHex", ErrInvalidInput)
	}
	if newSerialHex == cur.ActiveSerialHex {
		return NodeIdentityRecord{}, fmt.Errorf("%w: renewed serial must differ from activeSerialHex", ErrInvalidInput)
	}
	if err := validateTimestamp(now); err != nil {
		return NodeIdentityRecord{}, err
	}
	return NodeIdentityRecord{
		Node:               cur.Node,
		Generation:         cur.Generation,
		BootstrapSerialHex: cur.BootstrapSerialHex,
		ActiveSerialHex:    newSerialHex,
		PreviousSerialHex:  cur.ActiveSerialHex,
		Revoked:            false,
		UpdatedAt:          now.UTC().Truncate(time.Second),
	}, nil
}
