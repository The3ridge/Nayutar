// Package k8smap implements pure bidirectional path-mapping conversions between
// Kubernetes v1.37 Resource Model (KRM) plain-JSON trees and Nayutar LKAL envelopes.
package k8smap

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/Kaikei-e/LKAL"
)

// KrmValue represents a node in a plain Kubernetes JSON tree.
type KrmValue interface {
	krmValue()
}

// KrmNull represents JSON null.
type KrmNull struct{}

// KrmBool represents a JSON boolean.
type KrmBool bool

// KrmInt represents a JSON 64-bit signed integer.
type KrmInt int64

// KrmString represents a JSON string.
type KrmString string

// KrmArray represents a JSON array.
type KrmArray []KrmValue

// KrmField pairs an object member key with its value.
type KrmField struct {
	Key   string
	Value KrmValue
}

// KrmObject represents a JSON object preserving explicit field entries so duplicate keys
// and arbitrary field orderings can be tested and canonicalized deterministically.
type KrmObject struct {
	Fields []KrmField
}

func (KrmNull) krmValue()   {}
func (KrmBool) krmValue()   {}
func (KrmInt) krmValue()    {}
func (KrmString) krmValue() {}
func (KrmArray) krmValue()  {}
func (KrmObject) krmValue() {}

// Get returns the value of the first field named key in o.
func (o KrmObject) Get(key string) (KrmValue, bool) {
	for _, f := range o.Fields {
		if f.Key == key {
			return f.Value, true
		}
	}
	return nil, false
}

// KrmUnique reports whether v is a well-formed KRM tree with no duplicate object keys at any depth.
func KrmUnique(v KrmValue) bool {
	switch val := v.(type) {
	case KrmNull, KrmBool, KrmInt, KrmString:
		return true
	case KrmArray:
		for _, elem := range val {
			if !KrmUnique(elem) {
				return false
			}
		}
		return true
	case KrmObject:
		seen := make(map[string]struct{}, len(val.Fields))
		for _, f := range val.Fields {
			if _, dup := seen[f.Key]; dup {
				return false
			}
			seen[f.Key] = struct{}{}
			if !KrmUnique(f.Value) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// KrmEqual reports whether a and b are structurally equal, ignoring object field order
// while preserving array element order.
func KrmEqual(a, b KrmValue) bool {
	switch av := a.(type) {
	case KrmNull:
		_, ok := b.(KrmNull)
		return ok
	case KrmBool:
		bv, ok := b.(KrmBool)
		return ok && av == bv
	case KrmInt:
		bv, ok := b.(KrmInt)
		return ok && av == bv
	case KrmString:
		bv, ok := b.(KrmString)
		return ok && av == bv
	case KrmArray:
		bv, ok := b.(KrmArray)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !KrmEqual(av[i], bv[i]) {
				return false
			}
		}
		return true
	case KrmObject:
		bv, ok := b.(KrmObject)
		if !ok || len(av.Fields) != len(bv.Fields) {
			return false
		}
		for _, f := range av.Fields {
			bw, found := bv.Get(f.Key)
			if !found || !KrmEqual(f.Value, bw) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// CloneKrm returns a deep copy of v.
func CloneKrm(v KrmValue) KrmValue {
	switch val := v.(type) {
	case KrmArray:
		if len(val) == 0 {
			return KrmArray(nil)
		}
		out := make(KrmArray, len(val))
		for i, elem := range val {
			out[i] = CloneKrm(elem)
		}
		return out
	case KrmObject:
		return CloneKrmObject(val)
	default:
		return v
	}
}

// CloneKrmObject returns a deep copy of o.
func CloneKrmObject(o KrmObject) KrmObject {
	if len(o.Fields) == 0 {
		return KrmObject{}
	}
	fields := make([]KrmField, len(o.Fields))
	for i, f := range o.Fields {
		fields[i] = KrmField{Key: f.Key, Value: CloneKrm(f.Value)}
	}
	return KrmObject{Fields: fields}
}

// CanonKrm recursively sorts every object's fields lexicographically by key.
// For unique inputs, canonicalization is invariant under object field permutations.
func CanonKrm(v KrmValue) KrmValue {
	switch val := v.(type) {
	case KrmArray:
		if len(val) == 0 {
			return KrmArray(nil)
		}
		out := make(KrmArray, len(val))
		for i, elem := range val {
			out[i] = CanonKrm(elem)
		}
		return out
	case KrmObject:
		return CanonKrmObject(val)
	default:
		return v
	}
}

// CanonKrmObject returns a copy of o with all nested object fields sorted by key.
func CanonKrmObject(o KrmObject) KrmObject {
	if len(o.Fields) == 0 {
		return KrmObject{}
	}
	fields := make([]KrmField, len(o.Fields))
	for i, f := range o.Fields {
		fields[i] = KrmField{Key: f.Key, Value: CanonKrm(f.Value)}
	}
	slices.SortStableFunc(fields, func(a, b KrmField) int {
		return strings.Compare(a.Key, b.Key)
	})
	return KrmObject{Fields: fields}
}

// CanonValue recursively sorts every LKAL record's fields lexicographically by key.
func CanonValue(v lkal.Value) lkal.Value {
	switch val := v.(type) {
	case lkal.List:
		if len(val) == 0 {
			return lkal.List(nil)
		}
		out := make(lkal.List, len(val))
		for i, elem := range val {
			out[i] = CanonValue(elem)
		}
		return out
	case lkal.Record:
		return CanonRecord(val)
	case lkal.Ref:
		return lkal.Ref(slices.Clone(val))
	default:
		return v
	}
}

// CanonRecord returns a copy of r with all nested record fields sorted by key.
func CanonRecord(r lkal.Record) lkal.Record {
	if len(r.Fields) == 0 {
		return lkal.Record{}
	}
	fields := make([]lkal.Field, len(r.Fields))
	for i, f := range r.Fields {
		fields[i] = lkal.Field{Key: f.Key, Value: CanonValue(f.Value)}
	}
	slices.SortStableFunc(fields, func(a, b lkal.Field) int {
		return strings.Compare(a.Key, b.Key)
	})
	return lkal.Record{Fields: fields}
}

// ParseKrmJSON decodes a plain Kubernetes JSON object into a KrmObject.
// It rejects trailing tokens, non-integer JSON numbers, and duplicate object keys.
func ParseKrmJSON(data []byte) (KrmObject, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	val, err := decodeKrmTokenValue(dec)
	if err != nil {
		return KrmObject{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return KrmObject{}, errors.New("k8smap: trailing JSON data")
	}
	obj, ok := val.(KrmObject)
	if !ok {
		return KrmObject{}, errors.New("k8smap: top-level KRM JSON must be an object")
	}
	return obj, nil
}

func decodeKrmTokenValue(dec *json.Decoder) (KrmValue, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("k8smap: parse JSON: %w", err)
	}
	return decodeKrmAfterToken(dec, tok)
}

func decodeKrmAfterToken(dec *json.Decoder, tok json.Token) (KrmValue, error) {
	switch t := tok.(type) {
	case nil:
		return KrmNull{}, nil
	case bool:
		return KrmBool(t), nil
	case string:
		return KrmString(t), nil
	case json.Number:
		n, err := strconv.ParseInt(string(t), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("k8smap: JSON number %q is not an int64", string(t))
		}
		return KrmInt(n), nil
	case json.Delim:
		switch t {
		case '[':
			var items KrmArray
			for dec.More() {
				elem, err := decodeKrmTokenValue(dec)
				if err != nil {
					return nil, err
				}
				items = append(items, elem)
			}
			end, err := dec.Token()
			if err != nil || end != json.Delim(']') {
				return nil, errors.New("k8smap: expected closing ']'")
			}
			return items, nil
		case '{':
			var fields []KrmField
			seen := map[string]struct{}{}
			for dec.More() {
				kTok, err := dec.Token()
				if err != nil {
					return nil, fmt.Errorf("k8smap: parse object key: %w", err)
				}
				key, ok := kTok.(string)
				if !ok {
					return nil, errors.New("k8smap: object key must be a string")
				}
				if _, dup := seen[key]; dup {
					return nil, fmt.Errorf("k8smap: duplicate JSON key %q", key)
				}
				seen[key] = struct{}{}
				val, err := decodeKrmTokenValue(dec)
				if err != nil {
					return nil, err
				}
				fields = append(fields, KrmField{Key: key, Value: val})
			}
			end, err := dec.Token()
			if err != nil || end != json.Delim('}') {
				return nil, errors.New("k8smap: expected closing '}'")
			}
			return KrmObject{Fields: fields}, nil
		default:
			return nil, fmt.Errorf("k8smap: unexpected delimiter %q", t)
		}
	default:
		return nil, fmt.Errorf("k8smap: unexpected JSON token %T", tok)
	}
}

// MarshalKrmJSON serializes o as deterministic compact plain JSON.
func MarshalKrmJSON(o KrmObject) ([]byte, error) {
	if !KrmUnique(o) {
		return nil, &Error{Kind: ErrMalformed, Detail: "duplicate key or invalid KRM value"}
	}
	var buf bytes.Buffer
	if err := writeKrmJSON(&buf, o); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeKrmJSON(buf *bytes.Buffer, v KrmValue) error {
	switch val := v.(type) {
	case KrmNull:
		buf.WriteString("null")
	case KrmBool:
		if val {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case KrmInt:
		buf.WriteString(strconv.FormatInt(int64(val), 10))
	case KrmString:
		b, err := json.Marshal(string(val))
		if err != nil {
			return err
		}
		buf.Write(b)
	case KrmArray:
		buf.WriteByte('[')
		for i, elem := range val {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeKrmJSON(buf, elem); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case KrmObject:
		buf.WriteByte('{')
		for i, f := range val.Fields {
			if i > 0 {
				buf.WriteByte(',')
			}
			kb, err := json.Marshal(f.Key)
			if err != nil {
				return err
			}
			buf.Write(kb)
			buf.WriteByte(':')
			if err := writeKrmJSON(buf, f.Value); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		return fmt.Errorf("k8smap: unsupported KrmValue %T", v)
	}
	return nil
}
