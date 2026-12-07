package nodehealth

import (
	"bytes"
	_ "embed"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/LKAL/schema"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

//go:embed nodehealth.schema.lkal
var nodeHealthSchemaBytes []byte

var nodeHealthSchema *schema.Schema

func init() {
	s, err := schema.Compile("nodehealth.schema.lkal", nodeHealthSchemaBytes)
	if err != nil {
		panic("nodehealth: embedded nodehealth.schema.lkal failed to compile: " + err.Error())
	}
	nodeHealthSchema = s
}

const (
	MaxDevices      = 256
	MaxLinks        = 256
	MaxReasonRunes  = 256
	MaxReasonBytes  = 256
	MaxRecordBytes  = 65536
	MaxCordonBytes  = 2048
	MaxDevicesBytes = 31720
	MaxLinksBytes   = 31720

	minDeviceIDLen = 5
	maxDeviceIDLen = 253
	minLinkIDLen   = 3
	maxLinkIDLen   = 128
	maxLinkKindLen = 31

	emptyLKALJSON = `{"$lkal":"0.1"}`
	maxSafeInt    = int64(1) << 53
)

var (
	ErrNodeNotRegistered = errors.New("nodehealth: node not registered")
	ErrCorruptRecord     = errors.New("nodehealth: unreadable record")
	ErrInvalidInput      = errors.New("nodehealth: invalid input")
	ErrInvalidTime       = errors.New("nodehealth: invalid wall time")
	ErrRecordTooLarge    = errors.New("nodehealth: record exceeds maximum byte size")
)

type State string

const (
	StateHealthy  State = "healthy"
	StateDegraded State = "degraded"
	StateFailed   State = "failed"
)

type Cordon struct {
	Reason string
	Since  int64
}

type Entry struct {
	State  State
	Reason string
	Since  int64
}

type Record struct {
	Node    string
	Cordon  *Cordon
	Devices map[string]Entry
	Links   map[string]Entry
	ModRev  store.Rev
}

func (r Record) IsEmpty() bool {
	return r.Cordon == nil && len(r.Devices) == 0 && len(r.Links) == 0
}

type EntryInput struct {
	State  State
	Reason string
}

type Patch struct {
	SetCordon     *string
	ClearCordon   bool
	SetDevices    map[string]EntryInput
	DeleteDevices []string
	SetLinks      map[string]EntryInput
	DeleteLinks   []string
}

func validateWall(wall int64) error {
	if wall < 0 || wall >= maxSafeInt {
		return fmt.Errorf("%w: %d out of range [0, 2^53)", ErrInvalidTime, wall)
	}
	return nil
}

func validateState(s State) error {
	switch s {
	case StateHealthy, StateDegraded, StateFailed:
		return nil
	default:
		return fmt.Errorf("%w: invalid state %q", ErrInvalidInput, s)
	}
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIILower(b byte) bool {
	return b >= 'a' && b <= 'z'
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isASCIIAlnum(b byte) bool {
	return isASCIIAlpha(b) || isASCIIDigit(b)
}

func isCDIVendorOrClass(s string) bool {
	if len(s) == 0 || !isASCIIAlpha(s[0]) {
		return false
	}
	if len(s) == 1 {
		return true
	}
	if !isASCIIAlnum(s[len(s)-1]) {
		return false
	}
	for i := 1; i < len(s)-1; i++ {
		b := s[i]
		if !isASCIIAlnum(b) && b != '_' && b != '.' && b != '-' {
			return false
		}
	}
	return true
}

func isIdentifierName(s string) bool {
	if len(s) == 0 || !isASCIIAlnum(s[0]) {
		return false
	}
	if len(s) == 1 {
		return true
	}
	if !isASCIIAlnum(s[len(s)-1]) {
		return false
	}
	for i := 1; i < len(s)-1; i++ {
		b := s[i]
		if !isASCIIAlnum(b) && b != '_' && b != '.' && b != ':' && b != '-' {
			return false
		}
	}
	return true
}

func isLinkKind(s string) bool {
	if len(s) < 1 || len(s) > maxLinkKindLen || !isASCIILower(s[0]) {
		return false
	}
	if len(s) == 1 {
		return true
	}
	last := s[len(s)-1]
	if !isASCIILower(last) && !isASCIIDigit(last) {
		return false
	}
	for i := 1; i < len(s)-1; i++ {
		b := s[i]
		if !isASCIILower(b) && !isASCIIDigit(b) && b != '-' {
			return false
		}
	}
	return true
}

func ValidateDeviceID(id string) error {
	if len(id) < minDeviceIDLen || len(id) > maxDeviceIDLen {
		return fmt.Errorf("%w: device id %q length %d must be %d..%d", ErrInvalidInput, id, len(id), minDeviceIDLen, maxDeviceIDLen)
	}
	vendor, rest, ok := strings.Cut(id, "/")
	if !ok {
		return fmt.Errorf("%w: device id %q missing '/'", ErrInvalidInput, id)
	}
	class, name, ok := strings.Cut(rest, "=")
	if !ok {
		return fmt.Errorf("%w: device id %q missing '='", ErrInvalidInput, id)
	}
	if !isCDIVendorOrClass(vendor) || !isCDIVendorOrClass(class) || !isIdentifierName(name) {
		return fmt.Errorf("%w: invalid device id %q", ErrInvalidInput, id)
	}
	return nil
}

func ValidateLinkID(id string) error {
	if len(id) < minLinkIDLen || len(id) > maxLinkIDLen {
		return fmt.Errorf("%w: link id %q length %d must be %d..%d", ErrInvalidInput, id, len(id), minLinkIDLen, maxLinkIDLen)
	}
	kind, name, ok := strings.Cut(id, "/")
	if !ok {
		return fmt.Errorf("%w: link id %q missing '/'", ErrInvalidInput, id)
	}
	if !isLinkKind(kind) || !isIdentifierName(name) {
		return fmt.Errorf("%w: invalid link id %q", ErrInvalidInput, id)
	}
	return nil
}

func ValidateReason(reason string) error {
	if len(reason) < 1 || len(reason) > MaxReasonBytes {
		return fmt.Errorf("%w: reason byte length %d must be 1..%d", ErrInvalidInput, len(reason), MaxReasonBytes)
	}
	if !utf8.ValidString(reason) {
		return fmt.Errorf("%w: reason is not valid UTF-8", ErrInvalidInput)
	}
	if utf8.RuneCountInString(reason) > MaxReasonRunes {
		return fmt.Errorf("%w: reason rune count exceeds %d", ErrInvalidInput, MaxReasonRunes)
	}
	hasNonSpace := false
	for i := range len(reason) {
		b := reason[i]
		if b < 0x20 || b == 0x7f {
			return fmt.Errorf("%w: reason contains control byte 0x%02x", ErrInvalidInput, b)
		}
		if b != 0x20 {
			hasNonSpace = true
		}
	}
	if !hasNonSpace {
		return fmt.Errorf("%w: reason must contain a non-space character", ErrInvalidInput)
	}
	return nil
}

func healthKey(node string) (string, error) {
	key, err := (keyspace.Key{Family: keyspace.FamilyNodeHealth, Node: node}).Encode()
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	return key, nil
}

func nodeKey(node string) (string, error) {
	key, err := (keyspace.Key{Family: keyspace.FamilyNode, Node: node}).Encode()
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	return key, nil
}

func encodeEntryRecord(e Entry) (lkal.Record, error) {
	if err := validateState(e.State); err != nil {
		return lkal.Record{}, err
	}
	if err := validateWall(e.Since); err != nil {
		return lkal.Record{}, err
	}
	if e.Reason != "" {
		if err := ValidateReason(e.Reason); err != nil {
			return lkal.Record{}, err
		}
	}
	fields := make([]lkal.Field, 0, 3)
	if e.Reason != "" {
		fields = append(fields, lkal.Field{Key: "reason", Value: lkal.String(e.Reason)})
	}
	fields = append(fields,
		lkal.Field{Key: "since", Value: lkal.Int(e.Since)},
		lkal.Field{Key: "state", Value: lkal.Enum(string(e.State))},
	)
	return lkal.Record{Fields: fields}, nil
}

func encodeEntryMap(m map[string]Entry, maxEntries int, validateKey func(string) error) (lkal.Record, error) {
	if len(m) > maxEntries {
		return lkal.Record{}, fmt.Errorf("%w: map has %d entries, max %d", ErrInvalidInput, len(m), maxEntries)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		if err := validateKey(k); err != nil {
			return lkal.Record{}, err
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)
	fields := make([]lkal.Field, len(keys))
	for i, k := range keys {
		rec, err := encodeEntryRecord(m[k])
		if err != nil {
			return lkal.Record{}, err
		}
		fields[i] = lkal.Field{Key: k, Value: rec}
	}
	return lkal.Record{Fields: fields}, nil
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

func sectionEncodedSizes(raw []byte) (cordonBytes, devicesBytes, linksBytes int, err error) {
	dec := jsontext.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.ReadToken()
	if err != nil || tok.Kind() != '{' {
		return 0, 0, 0, fmt.Errorf("expected object start: %w", err)
	}
	for dec.PeekKind() != '}' {
		kTok, err := dec.ReadToken()
		if err != nil {
			return 0, 0, 0, err
		}
		key := kTok.String()
		val, err := dec.ReadValue()
		if err != nil {
			return 0, 0, 0, err
		}
		switch key {
		case "cordon":
			cordonBytes = len(val)
		case "devices":
			devicesBytes = len(val)
		case "links":
			linksBytes = len(val)
		}
	}
	return cordonBytes, devicesBytes, linksBytes, nil
}

func encodeRecord(rec Record) ([]byte, error) {
	fields := make([]lkal.Field, 0, 3)
	if rec.Cordon != nil {
		if err := ValidateReason(rec.Cordon.Reason); err != nil {
			return nil, err
		}
		if err := validateWall(rec.Cordon.Since); err != nil {
			return nil, err
		}
		fields = append(fields, lkal.Field{
			Key: "cordon",
			Value: lkal.Record{
				Fields: []lkal.Field{
					{Key: "reason", Value: lkal.String(rec.Cordon.Reason)},
					{Key: "since", Value: lkal.Int(rec.Cordon.Since)},
				},
			},
		})
	}
	if len(rec.Devices) > 0 {
		m, err := encodeEntryMap(rec.Devices, MaxDevices, ValidateDeviceID)
		if err != nil {
			return nil, err
		}
		fields = append(fields, lkal.Field{Key: "devices", Value: m})
	}
	if len(rec.Links) > 0 {
		m, err := encodeEntryMap(rec.Links, MaxLinks, ValidateLinkID)
		if err != nil {
			return nil, err
		}
		fields = append(fields, lkal.Field{Key: "links", Value: m})
	}
	raw, err := encodeCompactLKAL(nodeHealthSchema, lkal.Record{Fields: fields})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	cordonBytes, devicesBytes, linksBytes, err := sectionEncodedSizes(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if cordonBytes > MaxCordonBytes {
		return nil, fmt.Errorf("%w: cordon encoded size %d exceeds %d", ErrRecordTooLarge, cordonBytes, MaxCordonBytes)
	}
	if devicesBytes > MaxDevicesBytes {
		return nil, fmt.Errorf("%w: devices encoded size %d exceeds %d", ErrRecordTooLarge, devicesBytes, MaxDevicesBytes)
	}
	if linksBytes > MaxLinksBytes {
		return nil, fmt.Errorf("%w: links encoded size %d exceeds %d", ErrRecordTooLarge, linksBytes, MaxLinksBytes)
	}
	if len(raw) > MaxRecordBytes {
		return nil, fmt.Errorf("%w: encoded size %d exceeds %d", ErrRecordTooLarge, len(raw), MaxRecordBytes)
	}
	return raw, nil
}

func decodeEntryRecord(r lkal.Record) (Entry, error) {
	var e Entry
	for _, fld := range r.Fields {
		switch fld.Key {
		case "reason":
			e.Reason = string(fld.Value.(lkal.String))
			if err := ValidateReason(e.Reason); err != nil {
				return Entry{}, err
			}
		case "since":
			e.Since = int64(fld.Value.(lkal.Int))
		case "state":
			e.State = State(fld.Value.(lkal.Enum))
		}
	}
	if err := validateState(e.State); err != nil {
		return Entry{}, err
	}
	return e, nil
}

func DecodeRecord(node string, value []byte, modRev store.Rev) (Record, error) {
	key, err := healthKey(node)
	if err != nil {
		return Record{}, err
	}
	if len(value) > MaxRecordBytes {
		return Record{}, fmt.Errorf("%w: key %s: size %d exceeds %d", ErrCorruptRecord, key, len(value), MaxRecordBytes)
	}
	f, err := lkal.FromJSON(value)
	if err != nil {
		return Record{}, fmt.Errorf("%w: key %s: %v", ErrCorruptRecord, key, err)
	}
	if err := nodeHealthSchema.Validate(f); err != nil {
		return Record{}, fmt.Errorf("%w: key %s: %v", ErrCorruptRecord, key, err)
	}

	rec := Record{Node: node, ModRev: modRev}
	for _, fld := range f.Data().Fields {
		switch fld.Key {
		case "cordon":
			cRec := fld.Value.(lkal.Record)
			var c Cordon
			for _, cf := range cRec.Fields {
				switch cf.Key {
				case "reason":
					c.Reason = string(cf.Value.(lkal.String))
				case "since":
					c.Since = int64(cf.Value.(lkal.Int))
				}
			}
			if err := ValidateReason(c.Reason); err != nil {
				return Record{}, fmt.Errorf("%w: key %s: %v", ErrCorruptRecord, key, err)
			}
			rec.Cordon = &c
		case "devices":
			dRec := fld.Value.(lkal.Record)
			devs := make(map[string]Entry, len(dRec.Fields))
			for _, df := range dRec.Fields {
				entry, err := decodeEntryRecord(df.Value.(lkal.Record))
				if err != nil {
					return Record{}, fmt.Errorf("%w: key %s: %v", ErrCorruptRecord, key, err)
				}
				devs[df.Key] = entry
			}
			rec.Devices = devs
		case "links":
			lRec := fld.Value.(lkal.Record)
			links := make(map[string]Entry, len(lRec.Fields))
			for _, lf := range lRec.Fields {
				entry, err := decodeEntryRecord(lf.Value.(lkal.Record))
				if err != nil {
					return Record{}, fmt.Errorf("%w: key %s: %v", ErrCorruptRecord, key, err)
				}
				links[lf.Key] = entry
			}
			rec.Links = links
		}
	}

	canonical, err := encodeRecord(rec)
	if err != nil || !bytes.Equal(canonical, value) {
		return Record{}, fmt.Errorf("%w: key %s: non-canonical encoding", ErrCorruptRecord, key)
	}
	return rec, nil
}
