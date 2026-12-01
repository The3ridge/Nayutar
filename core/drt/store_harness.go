//go:build drt

package drt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/storetest"
)

// StoreSeedStream is the PCG stream constant used to generate store DRT cases.
const StoreSeedStream uint64 = 0x51ed270b6f4a7c15

// StoreRNG supplies the deterministic draws needed by GenerateStoreCases.
type StoreRNG interface {
	IntN(n int) int
	Int64N(n int64) int64
	Perm(n int) []int
}

// StoreCmp is one transaction comparison in a store DRT case.
type StoreCmp struct {
	Key string `json:"key"`
	Cmp string `json:"cmp"`
	Mod int64  `json:"mod"`
}

// StoreWrite is one transaction write operation in a store DRT case.
type StoreWrite struct {
	Type  string `json:"type"`
	Key   string `json:"key"`
	Value string `json:"value"`
}

// StoreOp is one operation in a store DRT case.
type StoreOp struct {
	Op     string
	Key    string
	Prefix string
	Rev    int64
	Limit  int
	Cont   string
	Cmps   []StoreCmp
	Writes []StoreWrite
	Watch  int
}

func (o StoreOp) MarshalJSON() ([]byte, error) {
	switch o.Op {
	case "get":
		return json.Marshal(struct {
			Op  string `json:"op"`
			Key string `json:"key"`
			Rev int64  `json:"rev"`
		}{o.Op, o.Key, o.Rev})
	case "range":
		return json.Marshal(struct {
			Op     string `json:"op"`
			Prefix string `json:"prefix"`
			Rev    int64  `json:"rev"`
			Limit  int    `json:"limit"`
			Cont   string `json:"cont"`
		}{o.Op, o.Prefix, o.Rev, o.Limit, o.Cont})
	case "txn":
		cmps, writes := o.Cmps, o.Writes
		if cmps == nil {
			cmps = []StoreCmp{}
		}
		if writes == nil {
			writes = []StoreWrite{}
		}
		return json.Marshal(struct {
			Op   string       `json:"op"`
			Cmps []StoreCmp   `json:"cmps"`
			Ops  []StoreWrite `json:"ops"`
		}{o.Op, cmps, writes})
	case "rev":
		return json.Marshal(struct {
			Op string `json:"op"`
		}{o.Op})
	case "compact":
		return json.Marshal(struct {
			Op  string `json:"op"`
			Rev int64  `json:"rev"`
		}{o.Op, o.Rev})
	case "watch":
		return json.Marshal(struct {
			Op     string `json:"op"`
			Prefix string `json:"prefix"`
			Rev    int64  `json:"rev"`
		}{o.Op, o.Prefix, o.Rev})
	case "progress":
		return json.Marshal(struct {
			Op    string `json:"op"`
			Watch int    `json:"watch"`
		}{o.Op, o.Watch})
	default:
		return nil, fmt.Errorf("unknown op %q", o.Op)
	}
}

// StoreCase is one generated sequence of store operations.
type StoreCase struct {
	ID  int       `json:"id"`
	Ops []StoreOp `json:"ops"`
}

// StoreKV is one key-value entry in a store DRT result step.
type StoreKV struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Mod   int    `json:"mod"`
}

// StoreEvent is one watch event in a store DRT result step.
type StoreEvent struct {
	Type  string `json:"type"`
	Key   string `json:"key"`
	Value string `json:"value"`
	Rev   int    `json:"rev"`
}

// StoreStep is the observable outcome of one store operation.
type StoreStep struct {
	Err      string       `json:"err"`
	OK       bool         `json:"ok"`
	Rev      int          `json:"rev"`
	KVs      []StoreKV    `json:"kvs"`
	Cont     string       `json:"cont"`
	Events   []StoreEvent `json:"events"`
	Progress int          `json:"progress"`
}

// StoreResult is the observable outcome of one StoreCase.
type StoreResult struct {
	ID    int         `json:"id"`
	Steps []StoreStep `json:"steps"`
}

var (
	storeKeys     = []string{"a", "a/1", "a/1/x", "a/2", "a/β", "b", "b/1", "α", "α/1"}
	storePrefixes = []string{"", "a", "a/", "a/1", "a/1/", "b", "b/1", "c", "α", "α/"}
	storeValues   = []string{"", "x", "y", "λ", "val/β"}
	storeCmpOps   = map[string]store.CmpOp{
		"eq": store.CmpEqual,
		"ne": store.CmpNotEqual,
		"lt": store.CmpLess,
		"gt": store.CmpGreater,
	}
	storeCmpNames = []string{"eq", "ne", "lt", "gt"}
)

const storeMaxWatches = 4

type storeRangeChain struct {
	prefix string
	rev    int64
	limit  int
	cont   string
}

func storePick[T any](rng StoreRNG, items []T) T {
	return items[rng.IntN(len(items))]
}

func storeChance(rng StoreRNG, percent int) bool {
	return rng.IntN(100) < percent
}

// GenerateStoreCases steers its choices with an in-memory store, so that
// revisions and mod revisions land near the interesting boundaries. The
// steering store only shapes the cases; it is not the oracle.
func GenerateStoreCases(rng StoreRNG, n int) []StoreCase {
	ctx := context.Background()
	cases := make([]StoreCase, n)
	for i := range n {
		shadow := memstore.New()
		current := func() int64 {
			rev, err := shadow.CurrentRev(ctx)
			if err != nil {
				panic(err)
			}
			return int64(rev)
		}
		readRev := func() int64 {
			if storeChance(rng, 40) {
				return 0
			}
			return 1 + rng.Int64N(current()+2)
		}
		var chain *storeRangeChain
		watches := 0
		dirtyWatch := make([]bool, 0, storeMaxWatches)
		markDirty := func() {
			for w := range dirtyWatch {
				dirtyWatch[w] = true
			}
		}
		numOps := rng.IntN(32)
		ops := make([]StoreOp, 0, numOps)
		for range numOps {
			roll := rng.IntN(100)
			if roll >= 88 && watches == 0 {
				roll = 0
			}
			if roll >= 79 && roll < 88 && watches == storeMaxWatches {
				roll = 0
			}
			switch {
			case roll < 45:
				op := StoreOp{Op: "txn"}
				for range []int{0, 0, 1, 1, 2, 2, 3, 4}[rng.IntN(8)] {
					key := storePick(rng, storeKeys)
					var actual int64
					if kv, _, err := shadow.Get(ctx, key, 0); err == nil {
						actual = int64(kv.ModRev)
					}
					mod := actual
					switch rng.IntN(6) {
					case 0:
						mod = actual + 1
					case 1:
						mod = max(actual-1, 0)
					case 2:
						mod = rng.Int64N(current() + 2)
					}
					if storeChance(rng, 1) {
						key = ""
					}
					op.Cmps = append(op.Cmps, StoreCmp{Key: key, Cmp: storePick(rng, storeCmpNames), Mod: mod})
				}
				order := rng.Perm(len(storeKeys))
				for j := range []int{0, 1, 1, 2, 2, 3, 4, 5}[rng.IntN(8)] {
					w := StoreWrite{Type: "put", Key: storeKeys[order[j]], Value: storePick(rng, storeValues)}
					if storeChance(rng, 35) {
						w = StoreWrite{Type: "delete", Key: w.Key}
					}
					op.Writes = append(op.Writes, w)
				}
				if len(op.Writes) >= 2 && storeChance(rng, 4) {
					op.Writes[1].Key = op.Writes[0].Key
				}
				if len(op.Writes) >= 1 && storeChance(rng, 2) {
					op.Writes[0].Key = ""
				}
				ops = append(ops, op)
				_, _, _ = shadow.Txn(ctx, storeToCmps(op.Cmps), storeToOps(op.Writes))
				markDirty()
			case roll < 57:
				key := storePick(rng, storeKeys)
				if storeChance(rng, 2) {
					key = ""
				}
				ops = append(ops, StoreOp{Op: "get", Key: key, Rev: readRev()})
			case roll < 69:
				var op StoreOp
				chained := false
				if chain != nil && storeChance(rng, 60) {
					op = StoreOp{Op: "range", Prefix: chain.prefix, Rev: chain.rev, Limit: chain.limit, Cont: chain.cont}
					chained = true
				} else {
					prefix := storePick(rng, storePrefixes)
					op = StoreOp{Op: "range", Prefix: prefix, Rev: readRev(), Limit: storePick(rng, []int{0, 0, 1, 2, 3})}
					if storeChance(rng, 45) {
						if storeChance(rng, 60) {
							var matching []string
							if prefix != "" {
								matching = append(matching, prefix)
							}
							for _, k := range storeKeys {
								if strings.HasPrefix(k, prefix) {
									matching = append(matching, k)
								}
							}
							if len(matching) > 0 {
								op.Cont = storePick(rng, matching)
							} else {
								op.Cont = storePick(rng, storeKeys)
							}
						} else {
							op.Cont = storePick(rng, storeKeys)
						}
					}
				}
				ops = append(ops, op)
				if _, rRev, nextCont, err := shadow.Range(ctx, op.Prefix, store.Rev(op.Rev), op.Limit, op.Cont); err == nil && nextCont != "" {
					chain = &storeRangeChain{prefix: op.Prefix, rev: int64(rRev), limit: op.Limit, cont: nextCont}
				} else if chained {
					chain = nil
				}
			case roll < 73:
				ops = append(ops, StoreOp{Op: "rev"})
			case roll < 79:
				var rev int64
				if !storeChance(rng, 15) {
					rev = 1 + rng.Int64N(current()+1)
				}
				op := StoreOp{Op: "compact", Rev: rev}
				ops = append(ops, op)
				_ = shadow.Compact(ctx, store.Rev(op.Rev))
				markDirty()
			case roll < 88:
				op := StoreOp{Op: "watch", Prefix: storePick(rng, storePrefixes)}
				if !storeChance(rng, 35) {
					op.Rev = 1 + rng.Int64N(current()+2)
				}
				ops = append(ops, op)
				watches++
				dirtyWatch = append(dirtyWatch, false)
			default:
				idx := rng.IntN(watches)
				if storeChance(rng, 75) {
					var dirty []int
					for w, d := range dirtyWatch {
						if d {
							dirty = append(dirty, w)
						}
					}
					if len(dirty) > 0 {
						idx = storePick(rng, dirty)
					}
				}
				dirtyWatch[idx] = false
				ops = append(ops, StoreOp{Op: "progress", Watch: idx})
			}
		}
		cases[i] = StoreCase{ID: i, Ops: ops}
	}
	return cases
}

func storeToCmps(cmps []StoreCmp) []store.Cmp {
	out := make([]store.Cmp, len(cmps))
	for i, c := range cmps {
		out[i] = store.Cmp{Key: c.Key, Op: storeCmpOps[c.Cmp], ModRev: store.Rev(c.Mod)}
	}
	return out
}

func storeToOps(writes []StoreWrite) []store.Op {
	out := make([]store.Op, len(writes))
	for i, w := range writes {
		if w.Type == "put" {
			out[i] = store.Op{Type: store.OpPut, Key: w.Key, Value: []byte(w.Value)}
		} else {
			out[i] = store.Op{Type: store.OpDelete, Key: w.Key}
		}
	}
	return out
}

// EncodeStoreCases marshals each StoreCase as one JSON line for nayutar-drt.
func EncodeStoreCases(cases []StoreCase) ([][]byte, error) {
	encoded := make([][]byte, len(cases))
	for i, tc := range cases {
		b, err := json.Marshal(tc)
		if err != nil {
			return nil, err
		}
		encoded[i] = b
	}
	return encoded, nil
}

// RunStoreModel runs the Lean store model over cases and decodes every result line.
func RunStoreModel(cases []StoreCase) ([][]byte, [][]byte, []StoreResult, error) {
	encoded, err := EncodeStoreCases(cases)
	if err != nil {
		return nil, nil, nil, err
	}
	lines, err := RunModel("store", encoded)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(lines) != len(cases) {
		return nil, nil, nil, fmt.Errorf("RunModel returned %d lines, want %d", len(lines), len(cases))
	}
	results := make([]StoreResult, len(lines))
	for i, line := range lines {
		res, err := DecodeStoreResult(line)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("id=%d decode error: %w\ncase: %s\nlean: %s", cases[i].ID, err, encoded[i], line)
		}
		results[i] = res
	}
	return encoded, lines, results, nil
}

func storeErrName(err error) (string, error) {
	switch {
	case err == nil:
		return "", nil
	case errors.Is(err, store.ErrNotFound):
		return "not_found", nil
	case errors.Is(err, store.ErrCompacted):
		return "compacted", nil
	case errors.Is(err, store.ErrFutureRev):
		return "future_rev", nil
	case errors.Is(err, store.ErrInvalidArgument):
		return "invalid", nil
	default:
		return "", err
	}
}

func toStoreKVs(kvs []store.KV) []StoreKV {
	out := make([]StoreKV, len(kvs))
	for i, kv := range kvs {
		out[i] = StoreKV{Key: kv.Key, Value: string(kv.Value), Mod: int(kv.ModRev)}
	}
	return out
}

type storeWatch struct {
	stream  store.WatchStream
	fromRev store.Rev
}

// pollStoreWatch reports what the watch delivers up to the store revision. A
// store answers no progress request below fromRev, and no change at or above
// fromRev exists yet, so such a watch has nothing to report and the stream is
// left alone; a notification it sent anyway would surface as a stale progress
// revision in a later step.
func pollStoreWatch(ctx context.Context, s store.Store, w storeWatch) (StoreStep, error) {
	step := StoreStep{KVs: []StoreKV{}, Events: []StoreEvent{}}
	current, err := s.CurrentRev(ctx)
	if err != nil {
		return step, err
	}
	if w.fromRev > current {
		return step, nil
	}
	events, progress, err := storetest.Sync(ctx, s, w.stream)
	if err != nil {
		step.Err, err = storeErrName(err)
		return step, err
	}
	for _, ev := range events {
		out := StoreEvent{Type: "put", Key: ev.Key, Value: string(ev.Value), Rev: int(ev.Rev)}
		if ev.Type == store.EventDelete {
			out.Type = "delete"
		} else if ev.Type != store.EventPut {
			return step, fmt.Errorf("unexpected event type %d", ev.Type)
		}
		step.Events = append(step.Events, out)
	}
	step.Progress = int(progress)
	return step, nil
}

// RunStoreCase executes one generated StoreCase against s under ctx.
func RunStoreCase(ctx context.Context, tc StoreCase, s store.Store) (StoreResult, error) {
	res := StoreResult{ID: tc.ID, Steps: make([]StoreStep, 0, len(tc.Ops))}
	var watches []storeWatch
	for i, o := range tc.Ops {
		step := StoreStep{KVs: []StoreKV{}, Events: []StoreEvent{}}
		var err error
		switch o.Op {
		case "get":
			var kv store.KV
			var rev store.Rev
			kv, rev, err = s.Get(ctx, o.Key, store.Rev(o.Rev))
			if err == nil {
				step.KVs = toStoreKVs([]store.KV{kv})
			}
			if err == nil || errors.Is(err, store.ErrNotFound) {
				step.Rev = int(rev)
			}
			step.Err, err = storeErrName(err)
		case "range":
			var kvs []store.KV
			var rev store.Rev
			var next string
			kvs, rev, next, err = s.Range(ctx, o.Prefix, store.Rev(o.Rev), o.Limit, o.Cont)
			if err == nil {
				step.KVs, step.Rev, step.Cont = toStoreKVs(kvs), int(rev), next
			}
			step.Err, err = storeErrName(err)
		case "txn":
			var ok bool
			var rev store.Rev
			ok, rev, err = s.Txn(ctx, storeToCmps(o.Cmps), storeToOps(o.Writes))
			if err == nil {
				step.OK, step.Rev = ok, int(rev)
			}
			step.Err, err = storeErrName(err)
		case "rev":
			var rev store.Rev
			rev, err = s.CurrentRev(ctx)
			step.Rev = int(rev)
		case "compact":
			step.Err, err = storeErrName(s.Compact(ctx, store.Rev(o.Rev)))
		case "watch":
			var stream store.WatchStream
			stream, err = s.Watch(ctx, o.Prefix, store.Rev(o.Rev))
			if err == nil {
				w := storeWatch{stream: stream, fromRev: store.Rev(o.Rev)}
				watches = append(watches, w)
				step, err = pollStoreWatch(ctx, s, w)
			}
		case "progress":
			step, err = pollStoreWatch(ctx, s, watches[o.Watch])
		default:
			err = fmt.Errorf("unknown op %q", o.Op)
		}
		if err != nil {
			return res, fmt.Errorf("step[%d] %s: %w", i, o.Op, err)
		}
		res.Steps = append(res.Steps, step)
	}
	return res, nil
}

func storeDecodeStrictJSON(raw json.RawMessage, dst any) error {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return fmt.Errorf("unexpected null value")
	}
	return json.Unmarshal(raw, dst)
}

func storeDecodeNonNegInt(raw json.RawMessage) (int, error) {
	var n int
	if err := storeDecodeStrictJSON(raw, &n); err != nil {
		return 0, err
	}
	if n < 0 {
		return 0, fmt.Errorf("negative integer %d", n)
	}
	return n, nil
}

func storeDecodeObject(raw json.RawMessage, keys ...string) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := storeDecodeStrictJSON(raw, &obj); err != nil {
		return nil, err
	}
	if len(obj) != len(keys) {
		return nil, fmt.Errorf("object must have exact keys %v: %s", keys, raw)
	}
	for _, key := range keys {
		if _, ok := obj[key]; !ok {
			return nil, fmt.Errorf("object must have exact keys %v: %s", keys, raw)
		}
	}
	return obj, nil
}

func storeDecodeString(raw json.RawMessage) (string, error) {
	var s string
	if err := storeDecodeStrictJSON(raw, &s); err != nil {
		return "", err
	}
	return s, nil
}

// DecodeStoreResult strictly decodes one JSON result line from nayutar-drt store.
func DecodeStoreResult(line []byte) (StoreResult, error) {
	trimmed := bytes.TrimSpace(line)
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var rawTop json.RawMessage
	if err := dec.Decode(&rawTop); err != nil {
		return StoreResult{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return StoreResult{}, fmt.Errorf("unexpected trailing data in result line: %v", err)
	}
	top, err := storeDecodeObject(rawTop, "id", "steps")
	if err != nil {
		return StoreResult{}, err
	}
	id, err := storeDecodeNonNegInt(top["id"])
	if err != nil {
		return StoreResult{}, fmt.Errorf("invalid id: %w", err)
	}
	var rawSteps []json.RawMessage
	if err := storeDecodeStrictJSON(top["steps"], &rawSteps); err != nil {
		return StoreResult{}, fmt.Errorf("invalid steps: %w", err)
	}
	res := StoreResult{ID: id, Steps: make([]StoreStep, len(rawSteps))}
	for i, rs := range rawSteps {
		step, err := decodeStoreStep(rs)
		if err != nil {
			return StoreResult{}, fmt.Errorf("step[%d]: %w", i, err)
		}
		res.Steps[i] = step
	}
	return res, nil
}

func decodeStoreStep(raw json.RawMessage) (StoreStep, error) {
	obj, err := storeDecodeObject(raw, "err", "ok", "rev", "kvs", "cont", "events", "progress")
	if err != nil {
		return StoreStep{}, err
	}
	step := StoreStep{KVs: []StoreKV{}, Events: []StoreEvent{}}
	if step.Err, err = storeDecodeString(obj["err"]); err != nil {
		return StoreStep{}, fmt.Errorf("err: %w", err)
	}
	switch step.Err {
	case "", "not_found", "compacted", "future_rev", "invalid":
	default:
		return StoreStep{}, fmt.Errorf("unknown err %q", step.Err)
	}
	if err := storeDecodeStrictJSON(obj["ok"], &step.OK); err != nil {
		return StoreStep{}, fmt.Errorf("ok: %w", err)
	}
	if step.Rev, err = storeDecodeNonNegInt(obj["rev"]); err != nil {
		return StoreStep{}, fmt.Errorf("rev: %w", err)
	}
	if step.Cont, err = storeDecodeString(obj["cont"]); err != nil {
		return StoreStep{}, fmt.Errorf("cont: %w", err)
	}
	if step.Progress, err = storeDecodeNonNegInt(obj["progress"]); err != nil {
		return StoreStep{}, fmt.Errorf("progress: %w", err)
	}
	var rawKVs, rawEvents []json.RawMessage
	if err := storeDecodeStrictJSON(obj["kvs"], &rawKVs); err != nil {
		return StoreStep{}, fmt.Errorf("kvs: %w", err)
	}
	for i, rk := range rawKVs {
		kvObj, err := storeDecodeObject(rk, "key", "value", "mod")
		if err != nil {
			return StoreStep{}, fmt.Errorf("kvs[%d]: %w", i, err)
		}
		var kv StoreKV
		if kv.Key, err = storeDecodeString(kvObj["key"]); err != nil {
			return StoreStep{}, fmt.Errorf("kvs[%d].key: %w", i, err)
		}
		if kv.Value, err = storeDecodeString(kvObj["value"]); err != nil {
			return StoreStep{}, fmt.Errorf("kvs[%d].value: %w", i, err)
		}
		if kv.Mod, err = storeDecodeNonNegInt(kvObj["mod"]); err != nil {
			return StoreStep{}, fmt.Errorf("kvs[%d].mod: %w", i, err)
		}
		step.KVs = append(step.KVs, kv)
	}
	if err := storeDecodeStrictJSON(obj["events"], &rawEvents); err != nil {
		return StoreStep{}, fmt.Errorf("events: %w", err)
	}
	for i, re := range rawEvents {
		evObj, err := storeDecodeObject(re, "type", "key", "value", "rev")
		if err != nil {
			return StoreStep{}, fmt.Errorf("events[%d]: %w", i, err)
		}
		var ev StoreEvent
		if ev.Type, err = storeDecodeString(evObj["type"]); err != nil {
			return StoreStep{}, fmt.Errorf("events[%d].type: %w", i, err)
		}
		if ev.Type != "put" && ev.Type != "delete" {
			return StoreStep{}, fmt.Errorf("events[%d]: unknown type %q", i, ev.Type)
		}
		if ev.Key, err = storeDecodeString(evObj["key"]); err != nil {
			return StoreStep{}, fmt.Errorf("events[%d].key: %w", i, err)
		}
		if ev.Value, err = storeDecodeString(evObj["value"]); err != nil {
			return StoreStep{}, fmt.Errorf("events[%d].value: %w", i, err)
		}
		if ev.Rev, err = storeDecodeNonNegInt(evObj["rev"]); err != nil {
			return StoreStep{}, fmt.Errorf("events[%d].rev: %w", i, err)
		}
		step.Events = append(step.Events, ev)
	}
	return step, nil
}

// CompareStoreResult returns a description of the first mismatch between want and got, or "".
func CompareStoreResult(want, got StoreResult) string {
	if want.ID != got.ID {
		return fmt.Sprintf("id mismatch: lean=%d go=%d", want.ID, got.ID)
	}
	if len(want.Steps) != len(got.Steps) {
		return fmt.Sprintf("steps len mismatch: lean=%d go=%d", len(want.Steps), len(got.Steps))
	}
	for i := range want.Steps {
		w, g := want.Steps[i], got.Steps[i]
		at := fmt.Sprintf("step[%d]", i)
		switch {
		case w.Err != g.Err:
			return fmt.Sprintf("%s.err mismatch: lean=%q go=%q", at, w.Err, g.Err)
		case w.OK != g.OK:
			return fmt.Sprintf("%s.ok mismatch: lean=%v go=%v", at, w.OK, g.OK)
		case w.Rev != g.Rev:
			return fmt.Sprintf("%s.rev mismatch: lean=%d go=%d", at, w.Rev, g.Rev)
		case w.Cont != g.Cont:
			return fmt.Sprintf("%s.cont mismatch: lean=%q go=%q", at, w.Cont, g.Cont)
		case w.Progress != g.Progress:
			return fmt.Sprintf("%s.progress mismatch: lean=%d go=%d", at, w.Progress, g.Progress)
		case len(w.KVs) != len(g.KVs):
			return fmt.Sprintf("%s.kvs len mismatch: lean=%d go=%d", at, len(w.KVs), len(g.KVs))
		case len(w.Events) != len(g.Events):
			return fmt.Sprintf("%s.events len mismatch: lean=%d go=%d", at, len(w.Events), len(g.Events))
		}
		for j := range w.KVs {
			if w.KVs[j] != g.KVs[j] {
				return fmt.Sprintf("%s.kvs[%d] mismatch: lean=%+v go=%+v", at, j, w.KVs[j], g.KVs[j])
			}
		}
		for j := range w.Events {
			if w.Events[j] != g.Events[j] {
				return fmt.Sprintf("%s.events[%d] mismatch: lean=%+v go=%+v", at, j, w.Events[j], g.Events[j])
			}
		}
	}
	return ""
}
