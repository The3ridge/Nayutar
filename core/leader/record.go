package leader

import (
	"bytes"
	_ "embed"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/LKAL/schema"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

//go:embed heartbeat.schema.lkal
var heartbeatSchemaBytes []byte

//go:embed term.schema.lkal
var termSchemaBytes []byte

//go:embed gate_replica.schema.lkal
var gateReplicaSchemaBytes []byte

var (
	heartbeatSchema   *schema.Schema
	termSchema        *schema.Schema
	gateReplicaSchema *schema.Schema
)

func init() {
	hs, err := schema.Compile("heartbeat.schema.lkal", heartbeatSchemaBytes)
	if err != nil {
		panic("leader: embedded heartbeat.schema.lkal failed to compile: " + err.Error())
	}
	ts, err := schema.Compile("term.schema.lkal", termSchemaBytes)
	if err != nil {
		panic("leader: embedded term.schema.lkal failed to compile: " + err.Error())
	}
	gs, err := schema.Compile("gate_replica.schema.lkal", gateReplicaSchemaBytes)
	if err != nil {
		panic("leader: embedded gate_replica.schema.lkal failed to compile: " + err.Error())
	}
	heartbeatSchema = hs
	termSchema = ts
	gateReplicaSchema = gs
}

const (
	LeadersPrefix      = keyspace.LeadersPrefix
	GateReplicasPrefix = keyspace.GateReplicasPrefix
	SlotHeartbeat      = keyspace.LeaderSlotHeartbeat
	SlotTerm           = keyspace.LeaderSlotTerm

	MaxRecordBytes = 16384

	maxHolderLen    = 128
	maxPrincipalLen = 594
	maxSafeInt      = (int64(1) << 53) - 1
	emptyLKALJSON   = `{"$lkal":"0.1"}`
)

var (
	ErrStaleTerm     = errors.New("leader: term is stale")
	ErrInvalidRole   = errors.New("leader: invalid role")
	ErrInvalidKey    = errors.New("leader: invalid key")
	ErrInvalidConfig = errors.New("leader: invalid timing config")
	ErrInvalidHeader = errors.New("leader: invalid leader term header")
	ErrInvalidInput  = errors.New("leader: invalid input")
	ErrCorruptRecord = errors.New("leader: corrupt record")
	ErrConflict      = errors.New("leader: cas conflict")
)

type Role string

const (
	RoleReconciler Role = "reconciler"
	RoleScheduler  Role = "scheduler"
	RoleCompactor  Role = "compactor"
)

type State string

const (
	StateActive State = "active"
	StateVacant State = "vacant"
)

type HeartbeatRecord struct {
	Holder          string
	Principal       string
	TermSeq         int64
	LeaseDurationMs int64
	UpdatedAtMs     int64
}

type TermRecord struct {
	Holder    string
	Principal string
	TermSeq   int64
	State     State
}

type GateReplicaRecord struct {
	ClosedRev   int64
	UpdatedAtMs int64
}

type Snapshot struct {
	Exists          bool
	Heartbeat       HeartbeatRecord
	HeartbeatModRev int64
	Term            TermRecord
	TermModRev      int64
	StoreRev        int64
}

func ValidateRole(role Role) error {
	switch role {
	case RoleReconciler, RoleScheduler, RoleCompactor:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidRole, role)
	}
}

func HeartbeatKey(role Role) (string, error) {
	if err := ValidateRole(role); err != nil {
		return "", err
	}
	return (keyspace.Key{
		Family:     keyspace.FamilyLeader,
		Role:       string(role),
		LeaderSlot: SlotHeartbeat,
	}).Encode()
}

func TermKey(role Role) (string, error) {
	if err := ValidateRole(role); err != nil {
		return "", err
	}
	return (keyspace.Key{
		Family:     keyspace.FamilyLeader,
		Role:       string(role),
		LeaderSlot: SlotTerm,
	}).Encode()
}

func ParseKey(raw string) (Role, string, error) {
	parsed, err := keyspace.Parse(raw)
	if err != nil || parsed.Family != keyspace.FamilyLeader {
		return "", "", fmt.Errorf("%w: %q is not a valid leader key", ErrInvalidKey, raw)
	}
	role := Role(parsed.Role)
	if err := ValidateRole(role); err != nil {
		return "", "", fmt.Errorf("%w: %w", ErrInvalidKey, err)
	}
	return role, parsed.LeaderSlot, nil
}

func GateReplicaKey(instance string) (string, error) {
	k, err := (keyspace.Key{
		Family:   keyspace.FamilyGateReplica,
		Instance: instance,
	}).Encode()
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidKey, err)
	}
	return k, nil
}

func ParseGateReplicaKey(raw string) (string, error) {
	parsed, err := keyspace.Parse(raw)
	if err != nil || parsed.Family != keyspace.FamilyGateReplica {
		return "", fmt.Errorf("%w: %q is not a valid gate replica key", ErrInvalidKey, raw)
	}
	return parsed.Instance, nil
}

func validateHolder(holder string) error {
	if len(holder) < 1 || len(holder) > maxHolderLen || !utf8.ValidString(holder) {
		return fmt.Errorf("%w: holder length %d must be valid UTF-8 in 1..%d bytes", ErrInvalidInput, len(holder), maxHolderLen)
	}
	return nil
}

func validatePrincipal(principal string) error {
	if len(principal) < 1 || len(principal) > maxPrincipalLen || !utf8.ValidString(principal) {
		return fmt.Errorf("%w: principal length %d must be valid UTF-8 in 1..%d bytes", ErrInvalidInput, len(principal), maxPrincipalLen)
	}
	return nil
}

func validateTermSeq(seq int64) error {
	if seq < 1 || seq > maxSafeInt {
		return fmt.Errorf("%w: termSeq %d out of range [1, %d]", ErrInvalidInput, seq, maxSafeInt)
	}
	return nil
}

func validateLeaseDurationMs(ms int64) error {
	if ms < MinLeaseDurationMs || ms > MaxLeaseDurationMs {
		return fmt.Errorf("%w: leaseDurationMs %d out of range [%d, %d]", ErrInvalidInput, ms, MinLeaseDurationMs, MaxLeaseDurationMs)
	}
	return nil
}

func validateClosedRev(rev int64) error {
	if rev < 0 || rev > maxSafeInt {
		return fmt.Errorf("%w: closedRev %d out of range [0, %d]", ErrInvalidInput, rev, maxSafeInt)
	}
	return nil
}

func validateUpdatedAtMs(ms int64) error {
	if ms < 0 || ms > maxSafeInt {
		return fmt.Errorf("%w: updatedAtMs %d out of range [0, %d]", ErrInvalidInput, ms, maxSafeInt)
	}
	return nil
}

func validateState(state State) error {
	switch state {
	case StateActive, StateVacant:
		return nil
	default:
		return fmt.Errorf("%w: invalid state %q", ErrInvalidInput, state)
	}
}

func encodeCompactLKAL(s *schema.Schema, doc lkal.Record) ([]byte, error) {
	if err := s.ValidateValue(doc); err != nil {
		return nil, err
	}
	f, err := lkal.FromJSON([]byte(emptyLKALJSON))
	if err != nil {
		return nil, err
	}
	for _, fld := range doc.Fields {
		if err := f.Set(fld.Key, fld.Value); err != nil {
			return nil, err
		}
	}
	raw, err := lkal.ToJSON(f, false)
	if err != nil {
		return nil, err
	}
	v := jsontext.Value(raw)
	if err := v.Compact(); err != nil {
		return nil, err
	}
	if len(v) > MaxRecordBytes {
		return nil, fmt.Errorf("encoded size %d exceeds %d", len(v), MaxRecordBytes)
	}
	return []byte(v), nil
}

func EncodeHeartbeat(rec HeartbeatRecord) ([]byte, error) {
	if err := validateHolder(rec.Holder); err != nil {
		return nil, err
	}
	if err := validatePrincipal(rec.Principal); err != nil {
		return nil, err
	}
	if err := validateTermSeq(rec.TermSeq); err != nil {
		return nil, err
	}
	if err := validateLeaseDurationMs(rec.LeaseDurationMs); err != nil {
		return nil, err
	}
	if err := validateUpdatedAtMs(rec.UpdatedAtMs); err != nil {
		return nil, err
	}
	doc := lkal.Record{
		Fields: []lkal.Field{
			{Key: "holder", Value: lkal.String(rec.Holder)},
			{Key: "leaseDurationMs", Value: lkal.Int(rec.LeaseDurationMs)},
			{Key: "principal", Value: lkal.String(rec.Principal)},
			{Key: "termSeq", Value: lkal.Int(rec.TermSeq)},
			{Key: "updatedAtMs", Value: lkal.Int(rec.UpdatedAtMs)},
		},
	}
	raw, err := encodeCompactLKAL(heartbeatSchema, doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return raw, nil
}

func DecodeHeartbeat(value []byte) (HeartbeatRecord, error) {
	if len(value) > MaxRecordBytes {
		return HeartbeatRecord{}, fmt.Errorf("%w: heartbeat size %d exceeds %d", ErrCorruptRecord, len(value), MaxRecordBytes)
	}
	f, err := lkal.FromJSON(value)
	if err != nil {
		return HeartbeatRecord{}, fmt.Errorf("%w: heartbeat: %v", ErrCorruptRecord, err)
	}
	if err := heartbeatSchema.Validate(f); err != nil {
		return HeartbeatRecord{}, fmt.Errorf("%w: heartbeat: %v", ErrCorruptRecord, err)
	}
	var rec HeartbeatRecord
	for _, fld := range f.Data().Fields {
		switch fld.Key {
		case "holder":
			v, ok := fld.Value.(lkal.String)
			if !ok {
				return HeartbeatRecord{}, fmt.Errorf("%w: heartbeat: holder has unexpected type", ErrCorruptRecord)
			}
			rec.Holder = string(v)
		case "principal":
			v, ok := fld.Value.(lkal.String)
			if !ok {
				return HeartbeatRecord{}, fmt.Errorf("%w: heartbeat: principal has unexpected type", ErrCorruptRecord)
			}
			rec.Principal = string(v)
		case "termSeq":
			v, ok := fld.Value.(lkal.Int)
			if !ok {
				return HeartbeatRecord{}, fmt.Errorf("%w: heartbeat: termSeq has unexpected type", ErrCorruptRecord)
			}
			rec.TermSeq = int64(v)
		case "leaseDurationMs":
			v, ok := fld.Value.(lkal.Int)
			if !ok {
				return HeartbeatRecord{}, fmt.Errorf("%w: heartbeat: leaseDurationMs has unexpected type", ErrCorruptRecord)
			}
			rec.LeaseDurationMs = int64(v)
		case "updatedAtMs":
			v, ok := fld.Value.(lkal.Int)
			if !ok {
				return HeartbeatRecord{}, fmt.Errorf("%w: heartbeat: updatedAtMs has unexpected type", ErrCorruptRecord)
			}
			rec.UpdatedAtMs = int64(v)
		default:
			return HeartbeatRecord{}, fmt.Errorf("%w: heartbeat: unexpected field %q", ErrCorruptRecord, fld.Key)
		}
	}
	canonical, err := EncodeHeartbeat(rec)
	if err != nil || !bytes.Equal(canonical, value) {
		return HeartbeatRecord{}, fmt.Errorf("%w: heartbeat: non-canonical encoding", ErrCorruptRecord)
	}
	return rec, nil
}

func EncodeTerm(rec TermRecord) ([]byte, error) {
	if err := validateHolder(rec.Holder); err != nil {
		return nil, err
	}
	if err := validatePrincipal(rec.Principal); err != nil {
		return nil, err
	}
	if err := validateTermSeq(rec.TermSeq); err != nil {
		return nil, err
	}
	if err := validateState(rec.State); err != nil {
		return nil, err
	}
	doc := lkal.Record{
		Fields: []lkal.Field{
			{Key: "holder", Value: lkal.String(rec.Holder)},
			{Key: "principal", Value: lkal.String(rec.Principal)},
			{Key: "state", Value: lkal.Enum(string(rec.State))},
			{Key: "termSeq", Value: lkal.Int(rec.TermSeq)},
		},
	}
	raw, err := encodeCompactLKAL(termSchema, doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return raw, nil
}

func DecodeTerm(value []byte) (TermRecord, error) {
	if len(value) > MaxRecordBytes {
		return TermRecord{}, fmt.Errorf("%w: term size %d exceeds %d", ErrCorruptRecord, len(value), MaxRecordBytes)
	}
	f, err := lkal.FromJSON(value)
	if err != nil {
		return TermRecord{}, fmt.Errorf("%w: term: %v", ErrCorruptRecord, err)
	}
	if err := termSchema.Validate(f); err != nil {
		return TermRecord{}, fmt.Errorf("%w: term: %v", ErrCorruptRecord, err)
	}
	var rec TermRecord
	for _, fld := range f.Data().Fields {
		switch fld.Key {
		case "holder":
			v, ok := fld.Value.(lkal.String)
			if !ok {
				return TermRecord{}, fmt.Errorf("%w: term: holder has unexpected type", ErrCorruptRecord)
			}
			rec.Holder = string(v)
		case "principal":
			v, ok := fld.Value.(lkal.String)
			if !ok {
				return TermRecord{}, fmt.Errorf("%w: term: principal has unexpected type", ErrCorruptRecord)
			}
			rec.Principal = string(v)
		case "termSeq":
			v, ok := fld.Value.(lkal.Int)
			if !ok {
				return TermRecord{}, fmt.Errorf("%w: term: termSeq has unexpected type", ErrCorruptRecord)
			}
			rec.TermSeq = int64(v)
		case "state":
			v, ok := fld.Value.(lkal.Enum)
			if !ok {
				return TermRecord{}, fmt.Errorf("%w: term: state has unexpected type", ErrCorruptRecord)
			}
			rec.State = State(v)
		default:
			return TermRecord{}, fmt.Errorf("%w: term: unexpected field %q", ErrCorruptRecord, fld.Key)
		}
	}
	canonical, err := EncodeTerm(rec)
	if err != nil || !bytes.Equal(canonical, value) {
		return TermRecord{}, fmt.Errorf("%w: term: non-canonical encoding", ErrCorruptRecord)
	}
	return rec, nil
}

func EncodeGateReplica(rec GateReplicaRecord) ([]byte, error) {
	if err := validateClosedRev(rec.ClosedRev); err != nil {
		return nil, err
	}
	if err := validateUpdatedAtMs(rec.UpdatedAtMs); err != nil {
		return nil, err
	}
	doc := lkal.Record{
		Fields: []lkal.Field{
			{Key: "closedRev", Value: lkal.Int(rec.ClosedRev)},
			{Key: "updatedAtMs", Value: lkal.Int(rec.UpdatedAtMs)},
		},
	}
	raw, err := encodeCompactLKAL(gateReplicaSchema, doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return raw, nil
}

func DecodeGateReplica(value []byte) (GateReplicaRecord, error) {
	if len(value) > MaxRecordBytes {
		return GateReplicaRecord{}, fmt.Errorf("%w: gate replica size %d exceeds %d", ErrCorruptRecord, len(value), MaxRecordBytes)
	}
	f, err := lkal.FromJSON(value)
	if err != nil {
		return GateReplicaRecord{}, fmt.Errorf("%w: gate replica: %v", ErrCorruptRecord, err)
	}
	if err := gateReplicaSchema.Validate(f); err != nil {
		return GateReplicaRecord{}, fmt.Errorf("%w: gate replica: %v", ErrCorruptRecord, err)
	}
	var rec GateReplicaRecord
	for _, fld := range f.Data().Fields {
		switch fld.Key {
		case "closedRev":
			v, ok := fld.Value.(lkal.Int)
			if !ok {
				return GateReplicaRecord{}, fmt.Errorf("%w: gate replica: closedRev has unexpected type", ErrCorruptRecord)
			}
			rec.ClosedRev = int64(v)
		case "updatedAtMs":
			v, ok := fld.Value.(lkal.Int)
			if !ok {
				return GateReplicaRecord{}, fmt.Errorf("%w: gate replica: updatedAtMs has unexpected type", ErrCorruptRecord)
			}
			rec.UpdatedAtMs = int64(v)
		default:
			return GateReplicaRecord{}, fmt.Errorf("%w: gate replica: unexpected field %q", ErrCorruptRecord, fld.Key)
		}
	}
	canonical, err := EncodeGateReplica(rec)
	if err != nil || !bytes.Equal(canonical, value) {
		return GateReplicaRecord{}, fmt.Errorf("%w: gate replica: non-canonical encoding", ErrCorruptRecord)
	}
	return rec, nil
}
