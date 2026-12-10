package leader

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/Kaikei-e/Nayutar/core/store"
)

// FenceStore is the store surface a term-fenced view wraps.
type FenceStore interface {
	Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error)
	Range(ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error)
	Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error)
	Watch(ctx context.Context, prefix string, fromRev store.Rev) (store.WatchStream, error)
	CurrentRev(ctx context.Context) (store.Rev, error)
}

// ErrFenceReadFailed marks a failed quorum read of the term key after a fenced Txn did not apply.
var ErrFenceReadFailed = errors.New("leader: term fence read failed")

// StaleTermError reports that a fenced Txn was rejected because the term key no longer matches.
type StaleTermError struct {
	Key    string
	Detail string
}

func (e *StaleTermError) Error() string {
	return fmt.Sprintf("%s: %s %s", ErrStaleTerm.Error(), e.Key, e.Detail)
}

func (e *StaleTermError) Unwrap() error { return ErrStaleTerm }

// Fenced is a term-fenced view of a store returned by Fence.
type Fenced struct {
	inner     FenceStore
	termKey   string
	termRev   store.Rev
	committed atomic.Bool
	rejected  atomic.Bool
	unknown   atomic.Bool
}

// Fence confirms with a quorum read that termRev is the active term of role and returns a view of
// inner whose every Txn also compares ModRev(TermKey(role)) == termRev in the same transaction.
// A caller whose write may end without a committed Txn must pass its result through Settle.
func Fence(ctx context.Context, inner FenceStore, role Role, termRev int64) (*Fenced, error) {
	if inner == nil {
		return nil, fmt.Errorf("%w: nil store", ErrInvalidInput)
	}
	termKey, err := TermKey(role)
	if err != nil {
		return nil, err
	}
	if termRev < 1 {
		return nil, &StaleTermError{Key: termKey, Detail: fmt.Sprintf("invalid term revision %d", termRev)}
	}
	f := &Fenced{inner: inner, termKey: termKey, termRev: store.Rev(termRev)}
	if err := f.verify(ctx); err != nil {
		return nil, err
	}
	return f, nil
}

// Settle re-reads the term when no fenced Txn committed, none was rejected with the term verified
// still active, and none had an unknown outcome, so a no-op or a pre-Txn conflict is bracketed by
// two reads of an unchanged term ModRev and therefore linearizes inside the term; a changed term or
// a failed read replaces err.
func (f *Fenced) Settle(ctx context.Context, err error) error {
	if f.committed.Load() || f.rejected.Load() || f.unknown.Load() || errors.Is(err, ErrStaleTerm) || errors.Is(err, ErrFenceReadFailed) {
		return err
	}
	if verr := f.verify(ctx); verr != nil {
		return verr
	}
	return err
}

func (f *Fenced) verify(ctx context.Context) error {
	kv, _, err := f.inner.Get(ctx, f.termKey, 0)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &StaleTermError{Key: f.termKey, Detail: "absent"}
		}
		return fmt.Errorf("%w: %s: %w", ErrFenceReadFailed, f.termKey, err)
	}
	if kv.ModRev != f.termRev {
		return &StaleTermError{Key: f.termKey, Detail: fmt.Sprintf("mod revision %d differs from %d", kv.ModRev, f.termRev)}
	}
	rec, derr := DecodeTerm(kv.Value)
	if derr != nil {
		return &StaleTermError{Key: f.termKey, Detail: fmt.Sprintf("undecodable term record: %v", derr)}
	}
	if rec.State != StateActive {
		return &StaleTermError{Key: f.termKey, Detail: fmt.Sprintf("state is %s", rec.State)}
	}
	return nil
}

func (f *Fenced) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	return f.inner.Get(ctx, key, atRev)
}

func (f *Fenced) Range(ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error) {
	return f.inner.Range(ctx, prefix, atRev, limit, cont)
}

func (f *Fenced) Watch(ctx context.Context, prefix string, fromRev store.Rev) (store.WatchStream, error) {
	return f.inner.Watch(ctx, prefix, fromRev)
}

func (f *Fenced) CurrentRev(ctx context.Context) (store.Rev, error) {
	return f.inner.CurrentRev(ctx)
}

func (f *Fenced) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	for _, op := range ops {
		if strings.HasPrefix(op.Key, LeadersPrefix) {
			return false, 0, fmt.Errorf("%w: fenced txn cannot mutate leader key %q", ErrInvalidInput, op.Key)
		}
	}
	all := make([]store.Cmp, 0, len(cmps)+1)
	all = append(all, cmps...)
	all = append(all, store.Cmp{Key: f.termKey, Op: store.CmpEqual, ModRev: f.termRev})
	ok, rev, err := f.inner.Txn(ctx, all, ops)
	if err != nil {
		if !errors.Is(err, store.ErrTooLarge) && !errors.Is(err, store.ErrInvalidArgument) {
			f.unknown.Store(true)
		}
		return ok, rev, err
	}
	if ok {
		f.committed.Store(true)
		return ok, rev, nil
	}
	if err := f.verify(ctx); err != nil {
		return false, 0, err
	}
	f.rejected.Store(true)
	return false, rev, nil
}
