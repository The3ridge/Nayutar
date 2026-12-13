package crypto

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
)

// Options configures an EncryptedStore.
type Options struct {
	Wrapper                  KeyWrapper
	ShouldEncrypt            func(key string) bool
	ExtraPrefixes            []string
	AllowLegacyPlaintextRead bool
}

// EncryptedStore wraps a store.Store and transparently encrypts and decrypts matched keys
// using NYTRENC1 single-envelope AES-256-GCM.
type EncryptedStore struct {
	inner                store.Store
	wrapper              KeyWrapper
	rng                  sim.Rand
	match                Matcher
	allowLegacyPlaintext bool
}

var _ store.Store = (*EncryptedStore)(nil)

// New constructs an EncryptedStore wrapping inner.
func New(inner store.Store, opts Options) (*EncryptedStore, error) {
	return newWithRand(inner, opts, sim.CryptoRand())
}

func newWithRand(inner store.Store, opts Options, rng sim.Rand) (*EncryptedStore, error) {
	if inner == nil {
		return nil, fmt.Errorf("%w: nil inner store", ErrInvalidOption)
	}
	if opts.Wrapper == nil {
		return nil, fmt.Errorf("%w: nil key wrapper", ErrInvalidOption)
	}
	if err := validateEnvelopeKEKID(opts.Wrapper.PrimaryKeyID()); err != nil {
		return nil, fmt.Errorf("%w: invalid primary KEK ID: %s", ErrInvalidOption, err.Error())
	}
	match, err := buildMatcher(opts.ShouldEncrypt, opts.ExtraPrefixes)
	if err != nil {
		return nil, err
	}
	if rng == nil {
		rng = sim.CryptoRand()
	}
	return &EncryptedStore{
		inner:                inner,
		wrapper:              opts.Wrapper,
		rng:                  rng,
		match:                match,
		allowLegacyPlaintext: opts.AllowLegacyPlaintextRead,
	}, nil
}

// PrimaryKeyID returns the wrapper's current primary KEK identifier.
func (s *EncryptedStore) PrimaryKeyID() string {
	return s.wrapper.PrimaryKeyID()
}

// ShouldEncrypt reports whether key is encrypted by this store.
func (s *EncryptedStore) ShouldEncrypt(key string) bool {
	return s.match(key)
}

func (s *EncryptedStore) encrypt(ctx context.Context, key string, plaintext []byte) ([]byte, error) {
	return sealEnvelope(ctx, s.wrapper, s.rng, key, s.wrapper.PrimaryKeyID(), plaintext)
}

func (s *EncryptedStore) encryptWithKEK(ctx context.Context, key string, plaintext []byte, kekID string) ([]byte, error) {
	return sealEnvelope(ctx, s.wrapper, s.rng, key, kekID, plaintext)
}

func (s *EncryptedStore) decrypt(ctx context.Context, key string, blob []byte) ([]byte, error) {
	return openEnvelope(ctx, s.wrapper, key, blob, s.allowLegacyPlaintext)
}

// Get reads key at atRev and decrypts its value when matched.
func (s *EncryptedStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	kv, rev, err := s.inner.Get(ctx, key, atRev)
	if err != nil {
		return store.KV{}, rev, err
	}
	if s.match(kv.Key) {
		pt, decErr := s.decrypt(ctx, kv.Key, kv.Value)
		if decErr != nil {
			return store.KV{}, 0, decErr
		}
		kv.Value = pt
	} else {
		kv.Value = cloneValue(kv.Value)
	}
	return kv, rev, nil
}

// Range lists keys matching prefix at atRev and decrypts matched values.
func (s *EncryptedStore) Range(ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error) {
	kvs, rev, next, err := s.inner.Range(ctx, prefix, atRev, limit, cont)
	if err != nil {
		return nil, 0, "", err
	}
	for i := range kvs {
		if s.match(kvs[i].Key) {
			pt, decErr := s.decrypt(ctx, kvs[i].Key, kvs[i].Value)
			if decErr != nil {
				for j := range i {
					if s.match(kvs[j].Key) {
						clear(kvs[j].Value)
					}
				}
				return nil, 0, "", decErr
			}
			kvs[i].Value = pt
		} else {
			kvs[i].Value = cloneValue(kvs[i].Value)
		}
	}
	return kvs, rev, next, nil
}

// Txn validates inputs, encrypts matched OpPut values into a cloned slice, and delegates to inner.
func (s *EncryptedStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	if err := store.ValidateTxn(cmps, ops); err != nil {
		return false, 0, err
	}
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	innerOps := make([]store.Op, len(ops))
	for i, op := range ops {
		if op.Type == store.OpPut {
			if s.match(op.Key) {
				ct, err := s.encrypt(ctx, op.Key, op.Value)
				if err != nil {
					return false, 0, err
				}
				innerOps[i] = store.Op{Type: store.OpPut, Key: op.Key, Value: ct}
			} else {
				innerOps[i] = store.Op{Type: store.OpPut, Key: op.Key, Value: cloneValue(op.Value)}
			}
			continue
		}
		innerOps[i] = store.Op{Type: op.Type, Key: op.Key}
	}
	return s.inner.Txn(ctx, slices.Clone(cmps), innerOps)
}

// CurrentRev returns the underlying store revision.
func (s *EncryptedStore) CurrentRev(ctx context.Context) (store.Rev, error) {
	return s.inner.CurrentRev(ctx)
}

// Compact passes compaction through to the underlying store.
func (s *EncryptedStore) Compact(ctx context.Context, rev store.Rev) error {
	return s.inner.Compact(ctx, rev)
}

// Watch streams events matching prefix from fromRev, decrypting matched EventPut values.
// On decryption failure it terminates the stream immediately without emitting raw ciphertext.
func (s *EncryptedStore) Watch(ctx context.Context, prefix string, fromRev store.Rev) (store.WatchStream, error) {
	innerCtx, innerCancel := context.WithCancel(ctx)
	inner, err := s.inner.Watch(innerCtx, prefix, fromRev)
	if err != nil {
		innerCancel()
		return nil, err
	}
	ws := &watchStream{
		inner:    inner,
		out:      make(chan store.Event),
		watchCtx: ctx,
		done:     make(chan struct{}),
	}
	go func() {
		defer func() {
			ws.mu.Lock()
			failed := ws.err != nil
			ws.mu.Unlock()
			// Cancel innerCtx before draining only on local error so parent timeout propagation keeps DeadlineExceeded.
			if failed {
				innerCancel()
			}
			for range inner.Events() {
			}
			ws.mu.Lock()
			if ws.err == nil {
				if ierr := inner.Err(); ierr != nil {
					ws.err = ierr
				} else if cerr := ctx.Err(); cerr != nil {
					ws.err = cerr
				}
			}
			ws.closed = true
			ws.mu.Unlock()
			close(ws.done)
			innerCancel()
			close(ws.out)
		}()
		for ev := range inner.Events() {
			if ev.Type == store.EventPut {
				if s.match(ev.Key) {
					pt, decErr := s.decrypt(innerCtx, ev.Key, ev.Value)
					if decErr != nil {
						ws.mu.Lock()
						ws.err = decErr
						ws.mu.Unlock()
						return
					}
					ev.Value = pt
				} else {
					ev.Value = cloneValue(ev.Value)
				}
			}
			select {
			case ws.out <- ev:
			case <-innerCtx.Done():
				return
			}
		}
	}()
	return ws, nil
}

type watchStream struct {
	inner    store.WatchStream
	out      chan store.Event
	watchCtx context.Context
	done     chan struct{}

	mu     sync.Mutex
	err    error
	closed bool
}

func (w *watchStream) Events() <-chan store.Event { return w.out }

func (w *watchStream) RequestProgress(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w.mu.Lock()
	if w.err != nil {
		err := w.err
		w.mu.Unlock()
		return err
	}
	if w.closed {
		w.mu.Unlock()
		return context.Canceled
	}
	w.mu.Unlock()

	if w.watchCtx.Err() != nil {
		select {
		case <-w.done:
			if err := w.Err(); err != nil {
				return err
			}
			return w.watchCtx.Err()
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	err := w.inner.RequestProgress(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		w.mu.Lock()
		if w.err != nil {
			err = w.err
		}
		w.mu.Unlock()
	}
	return err
}

func (w *watchStream) Err() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}
