package leader_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
)

func fencePut(t *testing.T, st *memstore.Store, key string, value []byte) store.Rev {
	t.Helper()
	ok, rev, err := st.Txn(context.Background(), nil, []store.Op{{Type: store.OpPut, Key: key, Value: value}})
	if err != nil || !ok {
		t.Fatalf("put %s: ok=%v err=%v", key, ok, err)
	}
	return rev
}

func TestFenceCorruptTermRecordFailsClosed(t *testing.T) {
	ctx := context.Background()
	st := memstore.New()
	termKey, _ := leader.TermKey(leader.RoleReconciler)
	for _, value := range [][]byte{[]byte("not lkal"), []byte(`{"$lkal":"0.1"}`)} {
		rev := fencePut(t, st, termKey, value)
		if _, err := leader.Fence(ctx, st, leader.RoleReconciler, int64(rev)); !errors.Is(err, leader.ErrStaleTerm) {
			t.Fatalf("Fence over corrupt term %q: err=%v, want ErrStaleTerm", value, err)
		}
	}
}

type rejectingStore struct {
	*memstore.Store
	err error
}

func (s rejectingStore) Txn(context.Context, []store.Cmp, []store.Op) (bool, store.Rev, error) {
	return false, 0, s.err
}

func acquireFence(t *testing.T, st leader.FenceStore, inner *memstore.Store) *leader.Fenced {
	t.Helper()
	ctx := context.Background()
	lease, err := leader.NewCoordinator(inner, sim.NewFakeClock(sim.DefaultEpoch)).Acquire(ctx, leader.RoleReconciler, "rec-a", testPrincipalReconciler, 15000, 0, 0)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	fenced, err := leader.Fence(ctx, st, leader.RoleReconciler, lease.TermModRev)
	if err != nil {
		t.Fatalf("Fence: %v", err)
	}
	return fenced
}

func TestFenceSettleKeepsRejectVerifiedInsideTerm(t *testing.T) {
	ctx := context.Background()
	st := memstore.New()
	fenced := acquireFence(t, st, st)
	other := fencePut(t, st, "/t/a/o/x", []byte("v"))
	ok, _, err := fenced.Txn(ctx, []store.Cmp{{Key: "/t/a/o/x", Op: store.CmpEqual, ModRev: other + 100}}, []store.Op{{Type: store.OpPut, Key: "/t/a/o/x", Value: []byte("w")}})
	if err != nil || ok {
		t.Fatalf("conflicting fenced Txn: ok=%v err=%v, want ok=false err=nil", ok, err)
	}
	termKey, _ := leader.TermKey(leader.RoleReconciler)
	fencePut(t, st, termKey, []byte("taken over"))
	conflict := errors.New("cas conflict")
	if err := fenced.Settle(ctx, conflict); err != conflict {
		t.Fatalf("Settle after verified reject and later takeover: err=%v, want the conflict unchanged", err)
	}
}

func TestFenceSettleDeposedKnownUnappliedErrorIsStaleTerm(t *testing.T) {
	for _, cause := range []error{store.ErrTooLarge, store.ErrInvalidArgument} {
		ctx := context.Background()
		inner := memstore.New()
		fenced := acquireFence(t, rejectingStore{Store: inner, err: cause}, inner)
		termKey, _ := leader.TermKey(leader.RoleReconciler)
		fencePut(t, inner, termKey, []byte("taken over"))
		_, _, err := fenced.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/t/a/o/x", Value: []byte("big")}})
		if !errors.Is(err, cause) {
			t.Fatalf("fenced Txn: err=%v, want %v", err, cause)
		}
		if err := fenced.Settle(ctx, err); !errors.Is(err, leader.ErrStaleTerm) {
			t.Fatalf("Settle(%v) for deposed leader: err=%v, want ErrStaleTerm", cause, err)
		}
	}
}

func TestFenceSettleDetectsTermChangeWithoutTxn(t *testing.T) {
	ctx := context.Background()
	st := memstore.New()
	coord := leader.NewCoordinator(st, sim.NewFakeClock(sim.DefaultEpoch))
	lease, err := coord.Acquire(ctx, leader.RoleReconciler, "rec-a", testPrincipalReconciler, 15000, 0, 0)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	fenced, err := leader.Fence(ctx, st, leader.RoleReconciler, lease.TermModRev)
	if err != nil {
		t.Fatalf("Fence: %v", err)
	}
	if err := fenced.Settle(ctx, nil); err != nil {
		t.Fatalf("Settle with unchanged term: %v", err)
	}
	termKey, _ := leader.TermKey(leader.RoleReconciler)
	fencePut(t, st, termKey, []byte("taken over"))
	if err := fenced.Settle(ctx, nil); !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("Settle(nil) after takeover: err=%v, want ErrStaleTerm", err)
	}
	conflict := errors.New("cas conflict")
	if err := fenced.Settle(ctx, conflict); !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("Settle(conflict) after takeover: err=%v, want ErrStaleTerm", err)
	}
}

func assertStaleTermKey(t *testing.T, err error, wantKey string) {
	t.Helper()
	var se *leader.StaleTermError
	if !errors.Is(err, leader.ErrStaleTerm) || !errors.As(err, &se) || se.Key != wantKey {
		t.Fatalf("err = %#v (%v), want *leader.StaleTermError with Key=%q", err, err, wantKey)
	}
}

func TestFenceSettleActiveTermPreservesKnownUnappliedError(t *testing.T) {
	termKey, err := leader.TermKey(leader.RoleReconciler)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		err      error
		sentinel error
	}{
		{name: "ErrTooLarge direct", err: store.ErrTooLarge, sentinel: store.ErrTooLarge},
		{name: "ErrTooLarge wrapped", err: fmt.Errorf("wrapped: %w", store.ErrTooLarge), sentinel: store.ErrTooLarge},
		{name: "ErrInvalidArgument direct", err: store.ErrInvalidArgument, sentinel: store.ErrInvalidArgument},
		{name: "ErrInvalidArgument wrapped", err: fmt.Errorf("wrapped: %w", store.ErrInvalidArgument), sentinel: store.ErrInvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			inner := memstore.New()
			fenced := acquireFence(t, rejectingStore{Store: inner, err: tc.err}, inner)
			_, _, txnErr := fenced.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/t/a/o/x", Value: []byte("v")}})
			if txnErr != tc.err || !errors.Is(txnErr, tc.sentinel) {
				t.Fatalf("fenced Txn: err=%v, want %v", txnErr, tc.err)
			}
			got := fenced.Settle(ctx, txnErr)
			if got != tc.err || !errors.Is(got, tc.sentinel) || errors.Is(got, leader.ErrStaleTerm) {
				t.Fatalf("Settle while term active: err=%v, want %v unchanged", got, tc.err)
			}
			wrappedForSettle := fmt.Errorf("wrapped: %w", txnErr)
			gotWrapped := fenced.Settle(ctx, wrappedForSettle)
			if gotWrapped != wrappedForSettle || !errors.Is(gotWrapped, tc.sentinel) || errors.Is(gotWrapped, leader.ErrStaleTerm) {
				t.Fatalf("Settle(wrapped) while term active: err=%v, want %v unchanged", gotWrapped, wrappedForSettle)
			}
			fencePut(t, inner, termKey, []byte("taken over"))
			assertStaleTermKey(t, fenced.Settle(ctx, txnErr), termKey)
		})
	}
}

func TestFenceSettleUnknownTxnErrorPreservedAfterTakeover(t *testing.T) {
	termKey, err := leader.TermKey(leader.RoleReconciler)
	if err != nil {
		t.Fatal(err)
	}
	causes := []struct {
		name string
		err  error
	}{
		{name: "DeadlineExceeded", err: context.DeadlineExceeded},
		{name: "QuorumLost", err: errors.New("quorum lost")},
	}
	for _, tc := range causes {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			inner := memstore.New()
			fenced := acquireFence(t, rejectingStore{Store: inner, err: tc.err}, inner)
			_, _, txnErr := fenced.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/t/a/o/x", Value: []byte("v")}})
			if txnErr != tc.err {
				t.Fatalf("fenced Txn: err=%v, want %v", txnErr, tc.err)
			}
			fencePut(t, inner, termKey, []byte("taken over"))
			got := fenced.Settle(ctx, txnErr)
			if got != tc.err || errors.Is(got, leader.ErrStaleTerm) {
				t.Fatalf("Settle after unknown Txn error and takeover: err=%v, want %v unchanged", got, tc.err)
			}
		})
	}
}

func TestFenceSettleDeposedByResignOrDeleteReturnsStaleTermError(t *testing.T) {
	termKey, err := leader.TermKey(leader.RoleReconciler)
	if err != nil {
		t.Fatal(err)
	}
	deposes := []struct {
		name   string
		depose func(t *testing.T, ctx context.Context, inner *memstore.Store, coord *leader.Coordinator, lease leader.Lease)
	}{
		{
			name: "Resign",
			depose: func(t *testing.T, ctx context.Context, _ *memstore.Store, coord *leader.Coordinator, lease leader.Lease) {
				t.Helper()
				if _, err := coord.Resign(ctx, lease); err != nil {
					t.Fatalf("Resign: %v", err)
				}
				snap, err := coord.Get(ctx, leader.RoleReconciler)
				if err != nil || !snap.Exists || snap.Term.State != leader.StateVacant {
					t.Fatalf("after Resign: snap=%+v err=%v, want StateVacant", snap, err)
				}
			},
		},
		{
			name: "Deleted",
			depose: func(t *testing.T, ctx context.Context, inner *memstore.Store, _ *leader.Coordinator, _ leader.Lease) {
				t.Helper()
				ok, _, err := inner.Txn(ctx, nil, []store.Op{{Type: store.OpDelete, Key: termKey}})
				if err != nil || !ok {
					t.Fatalf("delete %s: ok=%v err=%v", termKey, ok, err)
				}
			},
		},
	}
	outcomes := []struct {
		name   string
		txnErr error
	}{
		{name: "NilNoTxn", txnErr: nil},
		{name: "ErrTooLarge", txnErr: store.ErrTooLarge},
		{name: "ErrInvalidArgument", txnErr: store.ErrInvalidArgument},
	}
	for _, dp := range deposes {
		for _, oc := range outcomes {
			t.Run(dp.name+"/"+oc.name, func(t *testing.T) {
				ctx := context.Background()
				inner := memstore.New()
				coord := leader.NewCoordinator(inner, sim.NewFakeClock(sim.DefaultEpoch))
				lease, err := coord.Acquire(ctx, leader.RoleReconciler, "rec-a", testPrincipalReconciler, 15000, 0, 0)
				if err != nil {
					t.Fatalf("Acquire: %v", err)
				}
				var st leader.FenceStore = inner
				if oc.txnErr != nil {
					st = rejectingStore{Store: inner, err: oc.txnErr}
				}
				fenced, err := leader.Fence(ctx, st, leader.RoleReconciler, lease.TermModRev)
				if err != nil {
					t.Fatalf("Fence: %v", err)
				}
				dp.depose(t, ctx, inner, coord, lease)
				var settleInput error
				if oc.txnErr != nil {
					_, _, err := fenced.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/t/a/o/x", Value: []byte("v")}})
					if !errors.Is(err, oc.txnErr) {
						t.Fatalf("fenced Txn: err=%v, want %v", err, oc.txnErr)
					}
					settleInput = err
				}
				assertStaleTermKey(t, fenced.Settle(ctx, settleInput), termKey)
			})
		}
	}
}
