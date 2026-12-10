package hostport

import (
	"bytes"
	_ "embed"
	"encoding/json/jsontext"
	"fmt"
	"net/netip"
	"slices"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/LKAL/schema"
)

//go:embed hostport.schema.lkal
var hostPortSchemaBytes []byte

var hostPortSchema *schema.Schema

const emptyLKALJSON = `{"$lkal":"0.1"}`

func init() {
	s, err := schema.Compile("hostport.schema.lkal", hostPortSchemaBytes)
	if err != nil {
		panic("hostport: embedded hostport.schema.lkal failed to compile: " + err.Error())
	}
	hostPortSchema = s
}

func encodeBindingRecord(b Binding) (lkal.Record, error) {
	if err := validateBinding(b); err != nil {
		return lkal.Record{}, err
	}
	return lkal.Record{
		Fields: []lkal.Field{
			{Key: "containerPort", Value: lkal.Int(b.ContainerPort)},
			{Key: "placementEpoch", Value: lkal.Int(b.PlacementEpoch)},
			{Key: "tenant", Value: lkal.String(b.Tenant)},
			{Key: "unit", Value: lkal.String(b.Unit)},
			{Key: "unitUID", Value: lkal.String(b.UnitUID)},
		},
	}, nil
}

func validateRecordBindings(bindings map[string]Binding) ([]string, error) {
	if len(bindings) == 0 {
		return nil, fmt.Errorf("%w: bindings must be non-empty", ErrInvalidInput)
	}
	if len(bindings) > MaxHostPortsPerUnit {
		return nil, fmt.Errorf("%w: record has %d bindings, max %d", ErrTooManyBindings, len(bindings), MaxHostPortsPerUnit)
	}
	keys := make([]string, 0, len(bindings))
	for k := range bindings {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	addrs := make([]netip.Addr, 0, len(keys))
	for _, k := range keys {
		addr, err := ValidateHostIP(k)
		if err != nil {
			return nil, err
		}
		for _, prev := range addrs {
			if Conflicts(prev, addr) {
				return nil, fmt.Errorf("%w: hostIP %s conflicts with %s", ErrHostPortConflict, addr, prev)
			}
		}
		addrs = append(addrs, addr)
		if err := validateBinding(bindings[k]); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

func EncodeRecord(rec Record) ([]byte, error) {
	keys, err := validateRecordBindings(rec.Bindings)
	if err != nil {
		return nil, err
	}
	fields := make([]lkal.Field, len(keys))
	for i, k := range keys {
		br, err := encodeBindingRecord(rec.Bindings[k])
		if err != nil {
			return nil, err
		}
		fields[i] = lkal.Field{Key: k, Value: br}
	}
	doc := lkal.Record{
		Fields: []lkal.Field{
			{Key: "bindings", Value: lkal.Record{Fields: fields}},
		},
	}
	if err := hostPortSchema.ValidateValue(doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	f, err := lkal.FromJSON([]byte(emptyLKALJSON))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if err := f.Set("bindings", doc.Fields[0].Value); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	raw, err := lkal.ToJSON(f, false)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	v := jsontext.Value(raw)
	if err := v.Compact(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	out := []byte(v)
	if len(out) > MaxRecordBytes {
		return nil, fmt.Errorf("%w: encoded size %d exceeds %d", ErrInvalidInput, len(out), MaxRecordBytes)
	}
	return out, nil
}

func decodeBindingRecord(r lkal.Record) (Binding, error) {
	var b Binding
	var seen int
	for _, fld := range r.Fields {
		switch fld.Key {
		case "containerPort":
			v, ok := fld.Value.(lkal.Int)
			if !ok || v < 1 || v > 65535 {
				return Binding{}, fmt.Errorf("invalid containerPort")
			}
			b.ContainerPort = uint16(v)
			seen |= 1 << 0
		case "placementEpoch":
			v, ok := fld.Value.(lkal.Int)
			if !ok {
				return Binding{}, fmt.Errorf("invalid placementEpoch")
			}
			b.PlacementEpoch = int64(v)
			seen |= 1 << 1
		case "tenant":
			v, ok := fld.Value.(lkal.String)
			if !ok {
				return Binding{}, fmt.Errorf("invalid tenant")
			}
			b.Tenant = string(v)
			seen |= 1 << 2
		case "unit":
			v, ok := fld.Value.(lkal.String)
			if !ok {
				return Binding{}, fmt.Errorf("invalid unit")
			}
			b.Unit = string(v)
			seen |= 1 << 3
		case "unitUID":
			v, ok := fld.Value.(lkal.String)
			if !ok {
				return Binding{}, fmt.Errorf("invalid unitUID")
			}
			b.UnitUID = string(v)
			seen |= 1 << 4
		default:
			return Binding{}, fmt.Errorf("unknown binding field %q", fld.Key)
		}
	}
	if seen != (1<<5)-1 {
		return Binding{}, fmt.Errorf("missing required binding field")
	}
	return b, nil
}

func DecodeRecord(raw []byte) (Record, error) {
	if len(raw) == 0 || len(raw) > MaxRecordBytes {
		return Record{}, fmt.Errorf("%w: size %d out of range 1..%d", ErrCorruptRecord, len(raw), MaxRecordBytes)
	}
	f, err := lkal.FromJSON(raw)
	if err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrCorruptRecord, err)
	}
	if err := hostPortSchema.Validate(f); err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrCorruptRecord, err)
	}
	data := f.Data()
	if len(data.Fields) != 1 || data.Fields[0].Key != "bindings" {
		return Record{}, fmt.Errorf("%w: expected single bindings field", ErrCorruptRecord)
	}
	bRec, ok := data.Fields[0].Value.(lkal.Record)
	if !ok {
		return Record{}, fmt.Errorf("%w: bindings is not a record", ErrCorruptRecord)
	}
	bindings := make(map[string]Binding, len(bRec.Fields))
	for _, bf := range bRec.Fields {
		if _, dup := bindings[bf.Key]; dup {
			return Record{}, fmt.Errorf("%w: duplicate hostIP %q", ErrCorruptRecord, bf.Key)
		}
		entryRec, ok := bf.Value.(lkal.Record)
		if !ok {
			return Record{}, fmt.Errorf("%w: binding for %q is not a record", ErrCorruptRecord, bf.Key)
		}
		b, err := decodeBindingRecord(entryRec)
		if err != nil {
			return Record{}, fmt.Errorf("%w: binding for %q: %v", ErrCorruptRecord, bf.Key, err)
		}
		bindings[bf.Key] = b
	}
	rec := Record{Bindings: bindings}
	canonical, err := EncodeRecord(rec)
	if err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrCorruptRecord, err)
	}
	if !bytes.Equal(canonical, raw) {
		return Record{}, fmt.Errorf("%w: non-canonical encoding", ErrCorruptRecord)
	}
	return rec, nil
}
