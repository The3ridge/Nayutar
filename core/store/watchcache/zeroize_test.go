package watchcache_test

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
)

func TestSecretReaderValuesSurviveEvictionAndClose(t *testing.T) {
	opts := memstoreOpts()
	opts.cfg.MinEvents = 1
	opts.cfg.MinAge = time.Millisecond
	opts.cfg.MaxEvents = 1
	runScenario(t, opts, func(t *testing.T) {
		const keyA = "o/core/secret/a"
		const keyB = "o/core/secret/b"
		s := memstore.New()
		mustTxn(t, s, putOp(keyA, "orig-a"), putOp(keyB, "orig-b"))
		c := mustNewCache(t, newTestSource(s), "o/core/secret/", opts.cfg)
		waitReadyTimeout(t, c, opts.timeout)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		got, _, err := c.Get(ctx, keyB, 0)
		if err != nil || string(got.Value) != "orig-b" {
			t.Fatalf("Get = (%q, %v), want orig-b", got.Value, err)
		}
		listed, _, _, err := c.Range(ctx, "o/core/secret/", 0, 0, "")
		if err != nil || len(listed) != 2 {
			t.Fatalf("Range = (%v, %v), want 2 keys", listed, err)
		}

		w, err := c.Watch(ctx, "o/core/secret/", watchcache.WatchOptions{SendInitialEvents: true})
		if err != nil {
			t.Fatalf("Watch: %v", err)
		}

		for i := range 4 {
			want := "new-b-" + string(rune('0'+i))
			mustTxn(t, s, putOp(keyB, want))
			waitUntil(t, opts.timeout, func() bool {
				kv, _, err := c.Get(ctx, keyB, 0)
				return err == nil && string(kv.Value) == want
			}, "cache sees "+want)
		}
		if kv, _, err := c.Get(ctx, keyB, 0); err != nil || string(kv.Value) != "new-b-3" {
			t.Fatalf("Get latest = (%q, %v), want new-b-3", kv.Value, err)
		}
		if oldest, ok := c.OldestRev(); !ok || oldest <= got.ModRev+1 {
			t.Fatalf("OldestRev = (%d, %v), want past the first update of %s", oldest, ok, keyB)
		}

		ev, ok := nextEvent(t, w, opts.timeout)
		if !ok || ev.Key != keyA || string(ev.Value) != "orig-a" {
			t.Fatalf("first initial event = (%+v, %v), want %s=orig-a", ev, ok, keyA)
		}
		ev, ok = nextEvent(t, w, opts.timeout)
		if !ok || ev.Key != keyB || string(ev.Value) != "orig-b" {
			t.Fatalf("second initial event = (%q=%q, %v), want %s=orig-b", ev.Key, ev.Value, ok, keyB)
		}

		c.Close()
		if string(got.Value) != "orig-b" {
			t.Fatalf("Get result mutated after Close: %q", got.Value)
		}
		if string(listed[0].Value) != "orig-a" || string(listed[1].Value) != "orig-b" {
			t.Fatalf("Range result mutated after Close: %q %q", listed[0].Value, listed[1].Value)
		}
		if string(ev.Value) != "orig-b" {
			t.Fatalf("watch-list value mutated after Close: %q", ev.Value)
		}
	})
}

type failWatchSource struct {
	*testSource
	mu     sync.Mutex
	listed [][]byte
}

func (s *failWatchSource) Range(ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error) {
	kvs, rev, next, err := s.testSource.Range(ctx, prefix, atRev, limit, cont)
	s.mu.Lock()
	for _, kv := range kvs {
		s.listed = append(s.listed, kv.Value)
	}
	s.mu.Unlock()
	return kvs, rev, next, err
}

func (s *failWatchSource) Watch(context.Context, string, store.Rev) (store.WatchStream, error) {
	return nil, errors.New("watch refused")
}

func TestSecretListDroppedOnWatchErrorIsCleared(t *testing.T) {
	opts := memstoreOpts()
	runScenario(t, opts, func(t *testing.T) {
		s := memstore.New()
		mustTxn(t, s, putOp("o/core/secret/a", "listed-secret"), putOp("o/core/configmap/b", "plain"))
		src := &failWatchSource{testSource: newTestSource(s)}
		c, err := watchcache.New(src, "o/core/", opts.cfg)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer c.Close()
		synctest.Wait()
		src.mu.Lock()
		defer src.mu.Unlock()
		if len(src.listed) < 2 {
			t.Fatalf("listed %d values, want 2", len(src.listed))
		}
		if string(src.listed[0]) != "plain" {
			t.Fatalf("non-secret listed value modified: %q", src.listed[0])
		}
		if !bytes.Equal(src.listed[1], make([]byte, len(src.listed[1]))) {
			t.Fatalf("secret list dropped on Watch error not cleared: %q", src.listed[1])
		}
	})
}

func TestSecretEventRejectedByWindowIsCleared(t *testing.T) {
	opts := memstoreOpts()
	runScenario(t, opts, func(t *testing.T) {
		s := memstore.New()
		mustTxn(t, s, putOp("o/core/secret/a", "v1"))
		mustTxn(t, s, putOp("o/core/secret/a", "v2"))
		src := newTestSource(s)
		c := mustNewCache(t, src, "o/core/secret/", opts.cfg)
		waitReadyTimeout(t, c, opts.timeout)
		stale := []byte("stale-secret")
		if !src.injectEvent(store.Event{Type: store.EventPut, Rev: 1, Key: "o/core/secret/a", Value: stale}) {
			t.Fatal("injectEvent failed")
		}
		synctest.Wait()
		if !bytes.Equal(stale, make([]byte, len(stale))) {
			t.Fatalf("secret event rejected by the window not cleared: %q", stale)
		}
	})
}
