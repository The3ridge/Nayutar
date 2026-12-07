package liveness

import (
	"bytes"
	_ "embed"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/LKAL/schema"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

//go:embed node.schema.lkal
var nodeSchemaBytes []byte

//go:embed evictions.schema.lkal
var evictionsSchemaBytes []byte

var (
	nodeSchema      *schema.Schema
	evictionsSchema *schema.Schema
)

func init() {
	ns, err := schema.Compile("node.schema.lkal", nodeSchemaBytes)
	if err != nil {
		panic("liveness: embedded node.schema.lkal failed to compile: " + err.Error())
	}
	nodeSchema = ns

	es, err := schema.Compile("evictions.schema.lkal", evictionsSchemaBytes)
	if err != nil {
		panic("liveness: embedded evictions.schema.lkal failed to compile: " + err.Error())
	}
	evictionsSchema = es
}

const (
	// EvictionWindow is the sliding window duration in milliseconds for eviction permits.
	EvictionWindow = 60000
	// EvictionPercent is the percentage of nodes allowed eviction permits per window.
	EvictionPercent = 1

	// MinTopologyDepth is the minimum number of segments in a node topology path.
	MinTopologyDepth = 1
	// MaxTopologyDepth is the maximum number of segments in a node topology path.
	MaxTopologyDepth = 16
	// MaxTopologySegmentLen is the maximum length in bytes of each topology segment.
	MaxTopologySegmentLen = 63

	emptyLKALJSON = `{"$lkal":"0.1"}`
	maxSafeInt    = int64(1) << 53
)

var (
	// ErrExists is returned by Register when the node is already registered.
	ErrExists = errors.New("liveness: node already registered")
	// ErrNotRegistered is returned when no record exists for the node.
	ErrNotRegistered = errors.New("liveness: node not registered")
	// ErrCorruptRecord is returned when a record key or value cannot be decoded.
	ErrCorruptRecord = errors.New("liveness: unreadable record")
	// ErrInvalidTopology is returned when a topology path violates depth or RFC 1123 label bounds.
	ErrInvalidTopology = errors.New("liveness: invalid topology")
	// ErrInvalidTime is returned when a wall time argument is outside [0, 2^53).
	ErrInvalidTime = errors.New("liveness: invalid wall time")
)

func validateWall(wall int64) error {
	if wall < 0 || wall >= maxSafeInt {
		return fmt.Errorf("%w: %d out of range [0, 2^53)", ErrInvalidTime, wall)
	}
	return nil
}

// Record is a node's liveness record in the store.
type Record struct {
	Node      string
	State     detector.State // StatePending, StateReady, StateNotReady
	Since     int64          // wall ms of the last state change
	Topology  []string
	Evictable bool
	ModRev    store.Rev
}

// ValidateTopology checks that path has 1..16 RFC 1123 label segments of 1..63 ASCII bytes each.
func ValidateTopology(path []string) error {
	if len(path) < MinTopologyDepth || len(path) > MaxTopologyDepth {
		return fmt.Errorf("%w: depth %d must be %d..%d", ErrInvalidTopology, len(path), MinTopologyDepth, MaxTopologyDepth)
	}
	for idx, seg := range path {
		if len(seg) < 1 || len(seg) > MaxTopologySegmentLen {
			return fmt.Errorf("%w: segment %d length %d must be 1..%d", ErrInvalidTopology, idx, len(seg), MaxTopologySegmentLen)
		}
		for i := range len(seg) {
			b := seg[i]
			alnum := (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
			if alnum {
				continue
			}
			if b == '-' && i > 0 && i < len(seg)-1 {
				continue
			}
			return fmt.Errorf("%w: segment %d invalid byte %q at index %d", ErrInvalidTopology, idx, b, i)
		}
	}
	return nil
}

// FailureDomain returns a copy of the failure-domain prefix of path at depth;
// depth <= 0 returns the full path, and depth >= 1 returns the first min(depth, len(path)) segments.
func FailureDomain(path []string, depth int) []string {
	if depth <= 0 || depth >= len(path) {
		return slices.Clone(path)
	}
	return slices.Clone(path[:depth])
}

// SameDomainAtDepth reports whether a and b share the exact root-to-depth prefix of length depth.
func SameDomainAtDepth(a, b []string, depth int) bool {
	return depth >= 1 && len(a) >= depth && len(b) >= depth && slices.Equal(a[:depth], b[:depth])
}

func stateString(s detector.State) (string, error) {
	switch s {
	case detector.StatePending:
		return "pending", nil
	case detector.StateReady:
		return "ready", nil
	case detector.StateNotReady:
		return "notready", nil
	default:
		return "", fmt.Errorf("%w: unknown state %d", ErrCorruptRecord, s)
	}
}

func parseState(s string) (detector.State, error) {
	switch s {
	case "pending":
		return detector.StatePending, nil
	case "ready":
		return detector.StateReady, nil
	case "notready":
		return detector.StateNotReady, nil
	default:
		return 0, fmt.Errorf("%w: unknown state %q", ErrCorruptRecord, s)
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
	return []byte(v), nil
}

func encodeRecord(rec Record) ([]byte, error) {
	if err := ValidateTopology(rec.Topology); err != nil {
		return nil, err
	}
	st, err := stateString(rec.State)
	if err != nil {
		return nil, err
	}
	topo := make(lkal.List, len(rec.Topology))
	for i, seg := range rec.Topology {
		topo[i] = lkal.String(seg)
	}
	doc := lkal.Record{
		Fields: []lkal.Field{
			{Key: "evictable", Value: lkal.Bool(rec.Evictable)},
			{Key: "since", Value: lkal.Int(rec.Since)},
			{Key: "state", Value: lkal.Enum(st)},
			{Key: "topology", Value: topo},
		},
	}
	raw, err := encodeCompactLKAL(nodeSchema, doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorruptRecord, err)
	}
	return raw, nil
}

// DecodeRecord decodes the value stored at a node key (used by watchers).
func DecodeRecord(node string, value []byte, modRev store.Rev) (Record, error) {
	key, err := (keyspace.Key{Family: keyspace.FamilyNode, Node: node}).Encode()
	if err != nil {
		return Record{}, err
	}
	f, err := lkal.FromJSON(value)
	if err != nil {
		return Record{}, fmt.Errorf("%w: key %s: %v", ErrCorruptRecord, key, err)
	}
	if err := nodeSchema.Validate(f); err != nil {
		return Record{}, fmt.Errorf("%w: key %s: %v", ErrCorruptRecord, key, err)
	}

	var (
		evictable bool
		topology  []string
		since     int64
		stateName string
	)
	for _, fld := range f.Data().Fields {
		switch fld.Key {
		case "evictable":
			evictable = bool(fld.Value.(lkal.Bool))
		case "since":
			since = int64(fld.Value.(lkal.Int))
		case "state":
			stateName = string(fld.Value.(lkal.Enum))
		case "topology":
			list := fld.Value.(lkal.List)
			topology = make([]string, len(list))
			for i, el := range list {
				topology[i] = string(el.(lkal.String))
			}
		}
	}
	st, err := parseState(stateName)
	if err != nil {
		return Record{}, fmt.Errorf("%w: key %s: %v", ErrCorruptRecord, key, err)
	}
	rec := Record{
		Node:      node,
		State:     st,
		Since:     since,
		Topology:  topology,
		Evictable: evictable,
		ModRev:    modRev,
	}
	canonical, err := encodeRecord(rec)
	if err != nil || !bytes.Equal(canonical, value) {
		return Record{}, fmt.Errorf("%w: key %s: non-canonical encoding", ErrCorruptRecord, key)
	}
	return rec, nil
}

func encodeBudget(granted []int64) ([]byte, error) {
	items := make(lkal.List, len(granted))
	var prev int64 = -1
	for i, g := range granted {
		if g < prev {
			return nil, fmt.Errorf("%w: key %s: timestamps not ascending", ErrCorruptRecord, keyspace.EvictionBudgetKey)
		}
		prev = g
		items[i] = lkal.Int(g)
	}
	doc := lkal.Record{
		Fields: []lkal.Field{
			{Key: "granted", Value: items},
		},
	}
	raw, err := encodeCompactLKAL(evictionsSchema, doc)
	if err != nil {
		return nil, fmt.Errorf("%w: key %s: %v", ErrCorruptRecord, keyspace.EvictionBudgetKey, err)
	}
	return raw, nil
}

func decodeBudget(key string, value []byte) ([]int64, error) {
	f, err := lkal.FromJSON(value)
	if err != nil {
		return nil, fmt.Errorf("%w: key %s: %v", ErrCorruptRecord, key, err)
	}
	if err := evictionsSchema.Validate(f); err != nil {
		return nil, fmt.Errorf("%w: key %s: %v", ErrCorruptRecord, key, err)
	}

	var list lkal.List
	for _, fld := range f.Data().Fields {
		if fld.Key == "granted" {
			list = fld.Value.(lkal.List)
		}
	}
	granted := make([]int64, len(list))
	var prev int64 = -1
	for i, el := range list {
		g := int64(el.(lkal.Int))
		if g < prev {
			return nil, fmt.Errorf("%w: key %s: timestamps not ascending", ErrCorruptRecord, key)
		}
		prev = g
		granted[i] = g
	}
	canonical, err := encodeBudget(granted)
	if err != nil || !bytes.Equal(canonical, value) {
		return nil, fmt.Errorf("%w: key %s: non-canonical encoding", ErrCorruptRecord, key)
	}
	return granted, nil
}
