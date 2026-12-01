//go:build drt

package drt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
)

type (
	storeCase   = StoreCase
	storeKV     = StoreKV
	storeEvent  = StoreEvent
	storeStep   = StoreStep
	storeResult = StoreResult
)

func pick[T any](rng *rand.Rand, items []T) T {
	return items[rng.IntN(len(items))]
}

func chance(rng *rand.Rand, percent int) bool {
	return rng.IntN(100) < percent
}

func generateStoreCases(seed uint64, n int) []storeCase {
	rng := rand.New(rand.NewPCG(seed, StoreSeedStream))
	return GenerateStoreCases(rng, n)
}

func encodeStoreCases(t *testing.T, cases []storeCase) [][]byte {
	t.Helper()
	encoded, err := EncodeStoreCases(cases)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func runStoreCase(tc storeCase, s store.Store) (storeResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return RunStoreCase(ctx, tc, s)
}

func decodeObject(raw json.RawMessage, keys ...string) (map[string]json.RawMessage, error) {
	return storeDecodeObject(raw, keys...)
}

func decodeString(raw json.RawMessage) (string, error) {
	return storeDecodeString(raw)
}

func decodeStoreResult(line []byte) (storeResult, error) {
	return DecodeStoreResult(line)
}

func compareStoreResult(want, got storeResult) string {
	return CompareStoreResult(want, got)
}

func cloneStoreResult(r storeResult) storeResult {
	out := storeResult{ID: r.ID, Steps: make([]storeStep, len(r.Steps))}
	for i, s := range r.Steps {
		s.KVs = append([]storeKV{}, s.KVs...)
		s.Events = append([]storeEvent{}, s.Events...)
		out.Steps[i] = s
	}
	return out
}

func leanStoreResults(t *testing.T, cases []storeCase) ([][]byte, [][]byte, []storeResult) {
	t.Helper()
	encoded, lines, results, err := RunStoreModel(cases)
	if err != nil {
		t.Fatal(err)
	}
	return encoded, lines, results
}

// checkStoreAgainstLean runs every case on a store from newStore and requires
// each step to equal the Lean model's. newStore returns a store that looks
// empty and sits at revision 1, the model's initial state.
func checkStoreAgainstLean(t *testing.T, testName string, newStore func(t *testing.T, id int) store.Store) {
	t.Helper()
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	cases := generateStoreCases(cfg.Seed, cfg.Cases)
	encoded, leanLines, leanResults := leanStoreResults(t, cases)

	repro := fmt.Sprintf("NAYUTAR_DRT_SEED=%d NAYUTAR_DRT_CASES=%d go test -tags drt -run '^%s$' ./core/drt/...", cfg.Seed, cfg.Cases, testName)
	totalSteps := 0
	for i, tc := range cases {
		goRes, err := runStoreCase(tc, newStore(t, tc.ID))
		if err != nil {
			t.Fatalf("seed=%d id=%d store error: %v\ncase: %s\nlean: %s\nreproduce: %s",
				cfg.Seed, tc.ID, err, encoded[i], leanLines[i], repro)
		}
		if diff := compareStoreResult(leanResults[i], goRes); diff != "" {
			goJSON, marshalErr := json.Marshal(goRes)
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			t.Fatalf("seed=%d id=%d mismatch (%s)\ncase: %s\nlean: %s\ngo:   %s\nreproduce: %s",
				cfg.Seed, tc.ID, diff, encoded[i], leanLines[i], goJSON, repro)
		}
		totalSteps += len(tc.Ops)
	}
	if totalSteps == 0 {
		t.Fatal("zero ops exercised across all cases")
	}
	t.Logf("compared %d cases and %d steps (seed=%d)", len(cases), totalSteps, cfg.Seed)
}

func TestStoreMatchesLeanModel(t *testing.T) {
	checkStoreAgainstLean(t, "TestStoreMatchesLeanModel", func(*testing.T, int) store.Store {
		return memstore.New()
	})
}

func TestStoreCasesReachEveryOutcome(t *testing.T) {
	cases := generateStoreCases(1, 1000)
	_, _, results := leanStoreResults(t, cases)

	seen := map[string]int{}
	for i, tc := range cases {
		for j, o := range tc.Ops {
			s := results[i].Steps[j]
			seen[o.Op+"/"+s.Err]++
			if o.Op == "txn" && s.Err == "" {
				seen[fmt.Sprintf("txn/ok=%v", s.OK)]++
				if s.OK && j > 0 && s.Rev == lastRev(results[i].Steps[:j]) {
					seen["txn/applied-without-change"]++
				}
			}
			if o.Op == "range" && s.Cont != "" {
				seen["range/continued"]++
			}
			if o.Op == "range" && o.Cont != "" && len(s.KVs) > 0 {
				seen["range/resumed"]++
			}
			if (o.Op == "watch" || o.Op == "progress") && s.Err == "" {
				if s.Progress == 0 {
					seen["watch/unanswered"]++
				}
				if o.Op == "watch" && len(s.Events) > 0 {
					seen["watch/replayed"]++
				}
				if o.Op == "progress" && len(s.Events) > 0 {
					seen["watch/live"]++
				}
				for k := 1; k < len(s.Events); k++ {
					if s.Events[k].Rev == s.Events[k-1].Rev {
						seen["watch/multi-key-revision"]++
					}
				}
				for _, ev := range s.Events {
					seen["watch/"+ev.Type]++
				}
			}
		}
	}
	for _, outcome := range []string{
		"get/", "get/not_found", "get/compacted", "get/future_rev", "get/invalid",
		"range/", "range/compacted", "range/future_rev", "range/invalid", "range/continued", "range/resumed",
		"txn/", "txn/invalid", "txn/ok=true", "txn/ok=false", "txn/applied-without-change",
		"rev/",
		"compact/", "compact/compacted", "compact/future_rev", "compact/invalid",
		"watch/", "watch/compacted", "progress/", "progress/compacted",
		"watch/unanswered", "watch/replayed", "watch/live", "watch/multi-key-revision", "watch/put", "watch/delete",
	} {
		if seen[outcome] == 0 {
			t.Errorf("no case reaches outcome %q", outcome)
		}
	}
}

func lastRev(steps []storeStep) int {
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i].Rev != 0 {
			return steps[i].Rev
		}
	}
	return 0
}

func TestStoreComparisonDetectsEveryFieldMutation(t *testing.T) {
	cases := generateStoreCases(1, 200)
	_, leanLines, results := leanStoreResults(t, cases)

	applied := map[string]int{}
	assertDetects := func(kind string, orig storeResult, mutate func(r *storeResult)) {
		t.Helper()
		mut := cloneStoreResult(orig)
		mutate(&mut)
		applied[kind]++
		if compareStoreResult(orig, mut) == "" {
			t.Fatalf("mutation %q on case %d was not detected", kind, orig.ID)
		}
	}

	for _, orig := range results {
		assertDetects("id+1", orig, func(r *storeResult) { r.ID++ })
		if n := len(orig.Steps); n > 0 {
			assertDetects("drop-last-step", orig, func(r *storeResult) { r.Steps = r.Steps[:n-1] })
			assertDetects("append-duplicate-last-step", orig, func(r *storeResult) { r.Steps = append(r.Steps, r.Steps[n-1]) })
		}
		for j, s := range orig.Steps {
			if s.Err == "" {
				assertDetects("err-set", orig, func(r *storeResult) { r.Steps[j].Err = "invalid" })
			} else {
				assertDetects("err-cleared", orig, func(r *storeResult) { r.Steps[j].Err = "" })
				assertDetects("err-changed", orig, func(r *storeResult) { r.Steps[j].Err += "x" })
			}
			assertDetects("flip-ok", orig, func(r *storeResult) { r.Steps[j].OK = !r.Steps[j].OK })
			assertDetects("rev+1", orig, func(r *storeResult) { r.Steps[j].Rev++ })
			assertDetects("cont-changed", orig, func(r *storeResult) { r.Steps[j].Cont += "x" })
			assertDetects("progress+1", orig, func(r *storeResult) { r.Steps[j].Progress++ })
			assertDetects("kvs-append", orig, func(r *storeResult) { r.Steps[j].KVs = append(r.Steps[j].KVs, storeKV{Key: "z"}) })
			assertDetects("events-append", orig, func(r *storeResult) {
				r.Steps[j].Events = append(r.Steps[j].Events, storeEvent{Type: "put", Key: "z"})
			})
			if n := len(s.KVs); n > 0 {
				assertDetects("kvs-drop-last", orig, func(r *storeResult) { r.Steps[j].KVs = r.Steps[j].KVs[:n-1] })
				assertDetects("kv-key", orig, func(r *storeResult) { r.Steps[j].KVs[n-1].Key += "x" })
				assertDetects("kv-value", orig, func(r *storeResult) { r.Steps[j].KVs[n-1].Value += "x" })
				assertDetects("kv-mod+1", orig, func(r *storeResult) { r.Steps[j].KVs[n-1].Mod++ })
			}
			if n := len(s.KVs); n > 1 {
				assertDetects("kvs-swap", orig, func(r *storeResult) {
					kvs := r.Steps[j].KVs
					kvs[0], kvs[n-1] = kvs[n-1], kvs[0]
				})
			}
			if n := len(s.Events); n > 0 {
				assertDetects("events-drop-last", orig, func(r *storeResult) { r.Steps[j].Events = r.Steps[j].Events[:n-1] })
				assertDetects("event-type", orig, func(r *storeResult) {
					if r.Steps[j].Events[0].Type == "put" {
						r.Steps[j].Events[0].Type = "delete"
					} else {
						r.Steps[j].Events[0].Type = "put"
					}
				})
				assertDetects("event-key", orig, func(r *storeResult) { r.Steps[j].Events[n-1].Key += "x" })
				assertDetects("event-value", orig, func(r *storeResult) { r.Steps[j].Events[n-1].Value += "x" })
				assertDetects("event-rev+1", orig, func(r *storeResult) { r.Steps[j].Events[n-1].Rev++ })
			}
		}
	}
	for _, kind := range []string{
		"id+1", "drop-last-step", "append-duplicate-last-step",
		"err-set", "err-cleared", "err-changed", "flip-ok", "rev+1", "cont-changed", "progress+1",
		"kvs-append", "kvs-drop-last", "kv-key", "kv-value", "kv-mod+1", "kvs-swap",
		"events-append", "events-drop-last", "event-type", "event-key", "event-value", "event-rev+1",
	} {
		if applied[kind] == 0 {
			t.Errorf("mutation %q was never applicable across %d cases", kind, len(cases))
		}
	}

	const emptyStep = `{"err":"","ok":false,"rev":0,"kvs":[],"cont":"","events":[],"progress":0}`
	var raw map[string]any
	if err := json.Unmarshal(leanLines[0], &raw); err != nil {
		t.Fatal(err)
	}
	raw["extra"] = 1
	withTopExtra, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	invalidLines := []struct {
		name string
		line string
	}{
		{"unknown top-level field", string(withTopExtra)},
		{"missing id", `{"steps":[]}`},
		{"missing steps", `{"id":0}`},
		{"null steps", `{"id":0,"steps":null}`},
		{"null id", `{"id":null,"steps":[]}`},
		{"array instead of object", `[]`},
		{"trailing object", `{"id":0,"steps":[]} {"id":1,"steps":[]}`},
		{"empty step object", `{"id":0,"steps":[{}]}`},
		{"unknown step field", `{"id":0,"steps":[{"err":"","ok":false,"rev":0,"kvs":[],"cont":"","events":[],"progress":0,"extra":1}]}`},
		{"missing progress", `{"id":0,"steps":[{"err":"","ok":false,"rev":0,"kvs":[],"cont":"","events":[]}]}`},
		{"uppercase step keys", `{"id":0,"steps":[{"Err":"","OK":false,"Rev":0,"KVs":[],"Cont":"","Events":[],"Progress":0}]}`},
		{"unknown err name", `{"id":0,"steps":[{"err":"boom","ok":false,"rev":0,"kvs":[],"cont":"","events":[],"progress":0}]}`},
		{"null err", `{"id":0,"steps":[{"err":null,"ok":false,"rev":0,"kvs":[],"cont":"","events":[],"progress":0}]}`},
		{"null ok", `{"id":0,"steps":[{"err":"","ok":null,"rev":0,"kvs":[],"cont":"","events":[],"progress":0}]}`},
		{"negative rev", `{"id":0,"steps":[{"err":"","ok":false,"rev":-1,"kvs":[],"cont":"","events":[],"progress":0}]}`},
		{"float progress", `{"id":0,"steps":[{"err":"","ok":false,"rev":0,"kvs":[],"cont":"","events":[],"progress":1.5}]}`},
		{"null kvs", `{"id":0,"steps":[{"err":"","ok":false,"rev":0,"kvs":null,"cont":"","events":[],"progress":0}]}`},
		{"null events", `{"id":0,"steps":[{"err":"","ok":false,"rev":0,"kvs":[],"cont":"","events":null,"progress":0}]}`},
		{"kv without mod", `{"id":0,"steps":[{"err":"","ok":false,"rev":0,"kvs":[{"key":"a","value":""}],"cont":"","events":[],"progress":0}]}`},
		{"kv with extra field", `{"id":0,"steps":[{"err":"","ok":false,"rev":0,"kvs":[{"key":"a","value":"","mod":1,"x":1}],"cont":"","events":[],"progress":0}]}`},
		{"kv with numeric value", `{"id":0,"steps":[{"err":"","ok":false,"rev":0,"kvs":[{"key":"a","value":1,"mod":1}],"cont":"","events":[],"progress":0}]}`},
		{"event without rev", `{"id":0,"steps":[{"err":"","ok":false,"rev":0,"kvs":[],"cont":"","events":[{"type":"put","key":"a","value":""}],"progress":0}]}`},
		{"event with unknown type", `{"id":0,"steps":[{"err":"","ok":false,"rev":0,"kvs":[],"cont":"","events":[{"type":"progress","key":"","value":"","rev":1}],"progress":0}]}`},
	}
	for _, tc := range invalidLines {
		if _, err := decodeStoreResult([]byte(tc.line)); err == nil {
			t.Errorf("decodeStoreResult accepted %s: %s", tc.name, tc.line)
		}
	}

	valid := `{"id":3,"steps":[` + emptyStep + `,{"err":"not_found","ok":true,"rev":2,"kvs":[{"key":"a","value":"x","mod":2}],"cont":"a","events":[{"type":"delete","key":"b","value":"","rev":3}],"progress":4}]}`
	got, err := decodeStoreResult([]byte(valid))
	if err != nil {
		t.Fatalf("decodeStoreResult(%s): %v", valid, err)
	}
	want := storeResult{ID: 3, Steps: []storeStep{
		{KVs: []storeKV{}, Events: []storeEvent{}},
		{
			Err: "not_found", OK: true, Rev: 2, Cont: "a", Progress: 4,
			KVs:    []storeKV{{Key: "a", Value: "x", Mod: 2}},
			Events: []storeEvent{{Type: "delete", Key: "b", Rev: 3}},
		},
	}}
	if diff := compareStoreResult(want, got); diff != "" {
		t.Fatalf("decodeStoreResult(%s) differs from the expected result: %s", valid, diff)
	}
}

type brokenStore struct {
	store.Store
	get        func(inner store.Store, ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error)
	ranged     func(inner store.Store, ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error)
	txn        func(inner store.Store, ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error)
	currentRev func(inner store.Store, ctx context.Context) (store.Rev, error)
	compact    func(inner store.Store, ctx context.Context, rev store.Rev) error
	watch      func(inner store.Store, ctx context.Context, prefix string, fromRev store.Rev) (store.WatchStream, error)
}

func (b brokenStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	if b.get != nil {
		return b.get(b.Store, ctx, key, atRev)
	}
	return b.Store.Get(ctx, key, atRev)
}

func (b brokenStore) Range(ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error) {
	if b.ranged != nil {
		return b.ranged(b.Store, ctx, prefix, atRev, limit, cont)
	}
	return b.Store.Range(ctx, prefix, atRev, limit, cont)
}

func (b brokenStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	if b.txn != nil {
		return b.txn(b.Store, ctx, cmps, ops)
	}
	return b.Store.Txn(ctx, cmps, ops)
}

func (b brokenStore) CurrentRev(ctx context.Context) (store.Rev, error) {
	if b.currentRev != nil {
		return b.currentRev(b.Store, ctx)
	}
	return b.Store.CurrentRev(ctx)
}

func (b brokenStore) Compact(ctx context.Context, rev store.Rev) error {
	if b.compact != nil {
		return b.compact(b.Store, ctx, rev)
	}
	return b.Store.Compact(ctx, rev)
}

func (b brokenStore) Watch(ctx context.Context, prefix string, fromRev store.Rev) (store.WatchStream, error) {
	if b.watch != nil {
		return b.watch(b.Store, ctx, prefix, fromRev)
	}
	return b.Store.Watch(ctx, prefix, fromRev)
}

type filteredWatch struct {
	store.WatchStream
	out chan store.Event
}

func (w filteredWatch) Events() <-chan store.Event { return w.out }

func filterWatch(ctx context.Context, inner store.WatchStream, rewrite func(batch []store.Event) []store.Event) store.WatchStream {
	w := filteredWatch{WatchStream: inner, out: make(chan store.Event)}
	go func() {
		defer close(w.out)
		var batch []store.Event
		for ev := range inner.Events() {
			batch = append(batch, ev)
			if ev.Type != store.EventProgress {
				continue
			}
			for _, out := range rewrite(batch) {
				select {
				case w.out <- out:
				case <-ctx.Done():
					return
				}
			}
			batch = nil
		}
	}()
	return w
}

func TestStoreDRTCatchesBrokenImplementations(t *testing.T) {
	cases := generateStoreCases(1, 1000)
	_, _, leanResults := leanStoreResults(t, cases)

	variants := []struct {
		name  string
		build func() store.Store
	}{
		{"txn ignores its comparisons", func() store.Store {
			return brokenStore{Store: memstore.New(), txn: func(inner store.Store, ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
				if err := store.ValidateTxn(cmps, ops); err != nil {
					return false, 0, err
				}
				return inner.Txn(ctx, nil, ops)
			}}
		}},
		{"txn reports a failed comparison as applied", func() store.Store {
			return brokenStore{Store: memstore.New(), txn: func(inner store.Store, ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
				_, rev, err := inner.Txn(ctx, cmps, ops)
				return err == nil, rev, err
			}}
		}},
		{"txn accepts repeated keys", func() store.Store {
			return brokenStore{Store: memstore.New(), txn: func(inner store.Store, ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
				seen := map[string]bool{}
				var distinct []store.Op
				for _, op := range ops {
					if !seen[op.Key] {
						distinct = append(distinct, op)
					}
					seen[op.Key] = true
				}
				return inner.Txn(ctx, cmps, distinct)
			}}
		}},
		{"get ignores the requested revision", func() store.Store {
			return brokenStore{Store: memstore.New(), get: func(inner store.Store, ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
				return inner.Get(ctx, key, 0)
			}}
		}},
		{"get serves future revisions from the latest state", func() store.Store {
			return brokenStore{Store: memstore.New(), get: func(inner store.Store, ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
				kv, rev, err := inner.Get(ctx, key, atRev)
				if errors.Is(err, store.ErrFutureRev) {
					return inner.Get(ctx, key, 0)
				}
				return kv, rev, err
			}}
		}},
		{"get reports the wrong revision on a missing key", func() store.Store {
			return brokenStore{Store: memstore.New(), get: func(inner store.Store, ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
				kv, rev, err := inner.Get(ctx, key, atRev)
				if errors.Is(err, store.ErrNotFound) {
					return kv, 0, err
				}
				return kv, rev, err
			}}
		}},
		{"current revision lags behind writes", func() store.Store {
			return brokenStore{Store: memstore.New(), currentRev: func(inner store.Store, ctx context.Context) (store.Rev, error) {
				rev, err := inner.CurrentRev(ctx)
				if rev > 1 {
					rev--
				}
				return rev, err
			}}
		}},
		{"range ignores the limit", func() store.Store {
			return brokenStore{Store: memstore.New(), ranged: func(inner store.Store, ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error) {
				return inner.Range(ctx, prefix, atRev, 0, cont)
			}}
		}},
		{"range restarts instead of continuing", func() store.Store {
			return brokenStore{Store: memstore.New(), ranged: func(inner store.Store, ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error) {
				if err := store.ValidateRange(prefix, atRev, limit, cont); err != nil {
					return nil, 0, "", err
				}
				return inner.Range(ctx, prefix, atRev, limit, "")
			}}
		}},
		{"range resumes at the continuation key instead of after it", func() store.Store {
			return brokenStore{Store: memstore.New(), ranged: func(inner store.Store, ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error) {
				kvs, rev, next, err := inner.Range(ctx, prefix, atRev, limit, cont)
				if err != nil || cont == "" {
					return kvs, rev, next, err
				}
				if kv, _, getErr := inner.Get(ctx, cont, rev); getErr == nil {
					kvs = append([]store.KV{kv}, kvs...)
				}
				return kvs, rev, next, nil
			}}
		}},
		{"compact forgets nothing", func() store.Store {
			return brokenStore{Store: memstore.New(), compact: func(inner store.Store, ctx context.Context, rev store.Rev) error {
				return store.ValidateCompact(rev)
			}}
		}},
		{"watch ignores the start revision", func() store.Store {
			return brokenStore{Store: memstore.New(), watch: func(inner store.Store, ctx context.Context, prefix string, fromRev store.Rev) (store.WatchStream, error) {
				return inner.Watch(ctx, prefix, 0)
			}}
		}},
		{"watch ignores the prefix", func() store.Store {
			return brokenStore{Store: memstore.New(), watch: func(inner store.Store, ctx context.Context, prefix string, fromRev store.Rev) (store.WatchStream, error) {
				return inner.Watch(ctx, "", fromRev)
			}}
		}},
		{"watch drops delete events", func() store.Store {
			return brokenStore{Store: memstore.New(), watch: func(inner store.Store, ctx context.Context, prefix string, fromRev store.Rev) (store.WatchStream, error) {
				ws, err := inner.Watch(ctx, prefix, fromRev)
				if err != nil {
					return nil, err
				}
				return filterWatch(ctx, ws, func(batch []store.Event) []store.Event {
					var kept []store.Event
					for _, ev := range batch {
						if ev.Type != store.EventDelete {
							kept = append(kept, ev)
						}
					}
					return kept
				}), nil
			}}
		}},
		{"watch delivers events twice", func() store.Store {
			return brokenStore{Store: memstore.New(), watch: func(inner store.Store, ctx context.Context, prefix string, fromRev store.Rev) (store.WatchStream, error) {
				ws, err := inner.Watch(ctx, prefix, fromRev)
				if err != nil {
					return nil, err
				}
				return filterWatch(ctx, ws, func(batch []store.Event) []store.Event {
					var out []store.Event
					for _, ev := range batch {
						out = append(out, ev)
						if ev.Type != store.EventProgress {
							out = append(out, ev)
						}
					}
					return out
				}), nil
			}}
		}},
		{"watch reverses the changes of one revision", func() store.Store {
			return brokenStore{Store: memstore.New(), watch: func(inner store.Store, ctx context.Context, prefix string, fromRev store.Rev) (store.WatchStream, error) {
				ws, err := inner.Watch(ctx, prefix, fromRev)
				if err != nil {
					return nil, err
				}
				return filterWatch(ctx, ws, func(batch []store.Event) []store.Event {
					for i := 0; i+1 < len(batch); i++ {
						if batch[i].Type != store.EventProgress && batch[i+1].Type != store.EventProgress && batch[i].Rev == batch[i+1].Rev {
							batch[i], batch[i+1] = batch[i+1], batch[i]
							i++
						}
					}
					return batch
				}), nil
			}}
		}},
		{"watch reports the wrong progress revision", func() store.Store {
			return brokenStore{Store: memstore.New(), watch: func(inner store.Store, ctx context.Context, prefix string, fromRev store.Rev) (store.WatchStream, error) {
				ws, err := inner.Watch(ctx, prefix, fromRev)
				if err != nil {
					return nil, err
				}
				return filterWatch(ctx, ws, func(batch []store.Event) []store.Event {
					for i := range batch {
						if batch[i].Type == store.EventProgress {
							batch[i].Rev++
						}
					}
					return batch
				}), nil
			}}
		}},
	}

	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			mismatches := 0
			for i, tc := range cases {
				goRes, err := runStoreCase(tc, v.build())
				if err != nil {
					t.Fatalf("id=%d: broken implementation failed instead of answering wrongly: %v", tc.ID, err)
				}
				if compareStoreResult(leanResults[i], goRes) != "" {
					mismatches++
				}
			}
			if mismatches == 0 {
				t.Fatalf("broken implementation %q had 0 mismatches against the Lean model", v.name)
			}
			t.Logf("%d of %d cases differ", mismatches, len(cases))
		})
	}
}

func TestGenerateStoreCasesIsDeterministic(t *testing.T) {
	a := bytes.Join(encodeStoreCases(t, generateStoreCases(1, 100)), []byte("\n"))
	b := bytes.Join(encodeStoreCases(t, generateStoreCases(1, 100)), []byte("\n"))
	c := bytes.Join(encodeStoreCases(t, generateStoreCases(2, 100)), []byte("\n"))

	if !bytes.Equal(a, b) {
		t.Fatal("same seed produced different encoded cases")
	}
	if bytes.Equal(a, c) {
		t.Fatal("different seeds produced identical encoded cases")
	}
}

func TestStoreModelRejectsMalformedCase(t *testing.T) {
	for _, bad := range []string{
		`{"id":1,"ops":[{"op":"explode"}]}`,
		`{"id":1,"ops":[{"op":"progress","watch":0}]}`,
		`{"id":1,"ops":[{"op":"get","key":"a"}]}`,
		`{"id":1,"ops":[{"op":"txn","cmps":[{"key":"a","cmp":"le","mod":0}],"ops":[]}]}`,
	} {
		cases := [][]byte{[]byte(`{"id":0,"ops":[{"op":"rev"}]}`), []byte(bad)}
		_, err := RunModel("store", cases)
		if err == nil {
			t.Errorf("RunModel accepted malformed case %s", bad)
			continue
		}
		if !bytes.Contains([]byte(err.Error()), []byte("line 2")) {
			t.Errorf("error %q does not name line 2 for %s", err.Error(), bad)
		}
	}
}
