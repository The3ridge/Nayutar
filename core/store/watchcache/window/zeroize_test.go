package window

import (
	"bytes"
	"testing"
	"time"

	"github.com/Kaikei-e/Nayutar/core/store"
)

var t0 = time.Unix(1_700_000_000, 0)

func treeValue(t *testing.T, w *Window, key string) []byte {
	t.Helper()
	kv, ok := w.applied.Get(key)
	if !ok {
		t.Fatalf("applied tree has no %q", key)
	}
	return kv.Value
}

func assertZeroed(t *testing.T, what string, b []byte) {
	t.Helper()
	if len(b) == 0 {
		t.Fatalf("%s: empty slice", what)
	}
	for i, c := range b {
		if c != 0 {
			t.Fatalf("%s: byte[%d] = %d, want 0 (%q)", what, i, c, b)
		}
	}
}

func TestSecretTreeValuesZeroedWhenUnreachable(t *testing.T) {
	const key = "o/core/secret/db"
	const other = "o/core/configmap/cfg"
	listed := []byte("listed-secret")
	w := New(Config{MinEvents: 0, MinAge: 0, MaxEvents: 1}, 10, []store.KV{{Key: key, Value: listed, ModRev: 10}})
	listedTree := treeValue(t, w, key)

	at := func(i int) time.Time { return t0.Add(time.Duration(i) * time.Second) }
	put := func(rev store.Rev, k, v string) {
		t.Helper()
		if err := w.Event(store.Event{Type: store.EventPut, Rev: rev, Key: k, Value: []byte(v)}, at(int(rev))); err != nil {
			t.Fatalf("Event put rev %d: %v", rev, err)
		}
	}

	put(11, key, "secret-v1")
	v1Tree := treeValue(t, w, key)
	put(12, other, "x")
	if w.Floor() != 11 {
		t.Fatalf("Floor = %d, want 11", w.Floor())
	}
	assertZeroed(t, "listed value after its displacing update was evicted", listedTree)
	if &listed[0] != &listedTree[0] {
		t.Fatal("New copied the listed secret instead of taking ownership")
	}
	if !bytes.Equal(v1Tree, []byte("secret-v1")) {
		t.Fatalf("live tree value mutated: %q", v1Tree)
	}

	if err := w.Event(store.Event{Type: store.EventDelete, Rev: 13, Key: key}, at(13)); err != nil {
		t.Fatalf("Event delete: %v", err)
	}
	put(14, other, "y")
	if w.Floor() != 13 {
		t.Fatalf("Floor = %d, want 13", w.Floor())
	}
	assertZeroed(t, "value after its delete was evicted", v1Tree)

	put(15, key, "secret-v2")
	v2Tree := treeValue(t, w, key)
	put(16, key, "secret-v3")
	v3Tree := treeValue(t, w, key)
	w.ClearEntries()
	assertZeroed(t, "displaced value still in the window at ClearEntries", v2Tree)
	assertZeroed(t, "live value at ClearEntries", v3Tree)
}

func TestSecretReadResultsSurviveEvictionAndClear(t *testing.T) {
	const key = "o/core/secret/db"
	w := New(Config{MinEvents: 0, MinAge: 0, MaxEvents: 1}, 0, nil)
	if err := w.Event(store.Event{Type: store.EventPut, Rev: 1, Key: key, Value: []byte("secret-v1")}, t0); err != nil {
		t.Fatal(err)
	}
	if err := w.Progress(1); err != nil {
		t.Fatal(err)
	}
	kv, _, err := w.Get(key, 1)
	if err != nil {
		t.Fatal(err)
	}
	got := bytes.Clone(kv.Value)
	if err := w.Event(store.Event{Type: store.EventPut, Rev: 2, Key: key, Value: []byte("secret-v2")}, t0); err != nil {
		t.Fatal(err)
	}
	w.ClearEntries()
	if !bytes.Equal(got, []byte("secret-v1")) {
		t.Fatalf("reader copy mutated: %q", got)
	}
}
