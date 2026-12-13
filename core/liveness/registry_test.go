package liveness_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/nodehealth"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
)

func recordsEqual(a, b liveness.Record) bool {
	return a.Node == b.Node &&
		a.State == b.State &&
		a.Since == b.Since &&
		slices.Equal(a.Topology, b.Topology) &&
		a.Evictable == b.Evictable &&
		a.ModRev == b.ModRev
}

func TestRegistry(t *testing.T) {
	checkRegistryCore(t, func(*testing.T) store.Store {
		return memstore.New()
	})
}

func checkRegistryCore(t *testing.T, newRoot func(t *testing.T) store.Store) {
	t.Helper()

	t.Run("RegisterAndGet", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		root := newRoot(t)
		reg := liveness.NewRegistry(root)

		inTopo := []string{"zone-a", "rack-a"}
		rec, err := reg.Register(ctx, "node-1", inTopo, 1700000000000)
		if err != nil {
			t.Fatalf("Register: %v", err)
		}
		inTopo[0] = "mutated"
		cur, err := root.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Node != "node-1" || rec.State != detector.StatePending || rec.Since != 1700000000000 ||
			!slices.Equal(rec.Topology, []string{"zone-a", "rack-a"}) || rec.Evictable || rec.ModRev != cur {
			t.Fatalf("Register returned %+v, want Pending at ModRev %d", rec, cur)
		}

		got, err := reg.Get(ctx, "node-1")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if !recordsEqual(got, rec) {
			t.Fatalf("Get = %+v, want %+v", got, rec)
		}

		if _, err := reg.Register(ctx, "node-1", []string{"zone-a", "rack-a"}, 1700000001000); !errors.Is(err, liveness.ErrExists) {
			t.Fatalf("duplicate Register = %v, want ErrExists", err)
		}
	})

	t.Run("ListCountsAndOrder", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		root := newRoot(t)
		reg := liveness.NewRegistry(root)

		base, err := root.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}
		recs, rev, err := reg.List(ctx)
		if err != nil || len(recs) != 0 || rev != base {
			t.Fatalf("List(0) = (%+v, %d, %v), want ([], %d, nil)", recs, rev, err, base)
		}

		if _, err := reg.Register(ctx, "n-000", []string{"r1"}, 1000); err != nil {
			t.Fatalf("Register(n-000): %v", err)
		}
		cur, err := root.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}
		recs, rev, err = reg.List(ctx)
		if err != nil || len(recs) != 1 || rev != cur || recs[0].Node != "n-000" {
			t.Fatalf("List(1) = (%+v, %d, %v), want 1 record at rev %d", recs, rev, err, cur)
		}

		const total = 150
		for i := total - 1; i >= 1; i-- {
			name := fmt.Sprintf("n-%03d", i)
			if _, err := reg.Register(ctx, name, []string{"r1"}, int64(1000+i)); err != nil {
				t.Fatalf("Register(%s): %v", name, err)
			}
		}
		cur, err = root.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}
		recs, rev, err = reg.List(ctx)
		if err != nil || len(recs) != total || rev != cur {
			t.Fatalf("List(150) = (len=%d, rev=%d, err=%v), want len=%d rev=%d", len(recs), rev, err, total, cur)
		}
		for i := range total {
			want := fmt.Sprintf("n-%03d", i)
			if recs[i].Node != want {
				t.Fatalf("List[%d].Node = %q, want %q", i, recs[i].Node, want)
			}
		}
	})

	t.Run("SetReadyAndSetNotReady", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		root := newRoot(t)
		reg := liveness.NewRegistry(root)

		wantTopo := []string{"zone-0", "rack-1", "sw-0", "nvlink-0"}
		rec, err := reg.Register(ctx, "n1", wantTopo, 1000)
		if err != nil {
			t.Fatal(err)
		}
		revBefore, err := root.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := reg.SetNotReady(ctx, rec, 2000); err != nil || out != liveness.Stale {
			t.Fatalf("SetNotReady(Pending) = (%v, %v), want (Stale, nil)", out, err)
		}
		if revAfter, err := root.CurrentRev(ctx); err != nil || revAfter != revBefore {
			t.Fatalf("rev changed on Stale SetNotReady: %d -> %d", revBefore, revAfter)
		}

		if out, err := reg.SetReady(ctx, rec, 2000); err != nil || out != liveness.Committed {
			t.Fatalf("SetReady(Pending) = (%v, %v), want (Committed, nil)", out, err)
		}
		readyRec, err := reg.Get(ctx, "n1")
		if err != nil {
			t.Fatal(err)
		}
		if readyRec.State != detector.StateReady || readyRec.Since != 2000 || !slices.Equal(readyRec.Topology, wantTopo) || readyRec.Evictable || readyRec.ModRev <= rec.ModRev {
			t.Fatalf("after SetReady = %+v", readyRec)
		}

		// Stale when already Ready.
		revBefore = readyRec.ModRev
		if out, err := reg.SetReady(ctx, readyRec, 3000); err != nil || out != liveness.Stale {
			t.Fatalf("SetReady(Ready) = (%v, %v), want (Stale, nil)", out, err)
		}
		if revAfter, err := root.CurrentRev(ctx); err != nil || revAfter != revBefore {
			t.Fatalf("rev changed on Stale SetReady: %d -> %d", revBefore, revAfter)
		}

		// Conflict with old ModRev.
		if out, err := reg.SetNotReady(ctx, rec, 3000); err != nil || out != liveness.Stale {
			t.Fatalf("SetNotReady(old pending) = (%v, %v), want (Stale, nil)", out, err)
		}
		staleReady := readyRec
		staleReady.ModRev--
		if out, err := reg.SetNotReady(ctx, staleReady, 3000); err != nil || out != liveness.Conflict {
			t.Fatalf("SetNotReady(conflict) = (%v, %v), want (Conflict, nil)", out, err)
		}
		if revAfter, err := root.CurrentRev(ctx); err != nil || revAfter != revBefore {
			t.Fatalf("rev changed on Conflict SetNotReady: %d -> %d", revBefore, revAfter)
		}

		// Ready -> NotReady.
		if out, err := reg.SetNotReady(ctx, readyRec, 4000); err != nil || out != liveness.Committed {
			t.Fatalf("SetNotReady(Ready) = (%v, %v), want (Committed, nil)", out, err)
		}
		nrRec, err := reg.Get(ctx, "n1")
		if err != nil {
			t.Fatal(err)
		}
		if nrRec.State != detector.StateNotReady || nrRec.Since != 4000 || !slices.Equal(nrRec.Topology, wantTopo) || nrRec.Evictable || nrRec.ModRev <= readyRec.ModRev {
			t.Fatalf("after SetNotReady = %+v", nrRec)
		}

		// Stale SetNotReady on NotReady.
		if out, err := reg.SetNotReady(ctx, nrRec, 5000); err != nil || out != liveness.Stale {
			t.Fatalf("SetNotReady(NotReady) = (%v, %v), want (Stale, nil)", out, err)
		}

		// Conflict SetReady with old ModRev.
		if out, err := reg.SetReady(ctx, rec, 5000); err != nil || out != liveness.Conflict {
			t.Fatalf("SetReady(conflict) = (%v, %v), want (Conflict, nil)", out, err)
		}
		if revAfter, err := root.CurrentRev(ctx); err != nil || revAfter != nrRec.ModRev {
			t.Fatalf("rev changed on Conflict SetReady: %d -> %d", nrRec.ModRev, revAfter)
		}

		// Grant eviction then SetReady clears Evictable.
		if out, err := reg.GrantEviction(ctx, nrRec, 5000, 10); err != nil || out != liveness.Committed {
			t.Fatalf("GrantEviction = (%v, %v), want (Committed, nil)", out, err)
		}
		evRec, err := reg.Get(ctx, "n1")
		if err != nil {
			t.Fatal(err)
		}
		if !evRec.Evictable || !slices.Equal(evRec.Topology, wantTopo) {
			t.Fatalf("expected Evictable=true with preserved topology %q, got %+v", wantTopo, evRec)
		}
		if out, err := reg.SetReady(ctx, evRec, 6000); err != nil || out != liveness.Committed {
			t.Fatalf("SetReady(NotReady+Evictable) = (%v, %v), want (Committed, nil)", out, err)
		}
		recovered, err := reg.Get(ctx, "n1")
		if err != nil {
			t.Fatal(err)
		}
		if recovered.State != detector.StateReady || recovered.Since != 6000 || recovered.Evictable || !slices.Equal(recovered.Topology, wantTopo) {
			t.Fatalf("recovered = %+v, want Ready Evictable=false Since=6000", recovered)
		}
	})

	t.Run("TopologyImmutableAcrossTransitions", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		root := newRoot(t)
		reg := liveness.NewRegistry(root)

		origTopo := []string{"zone-a", "rack-1"}
		mutations := []struct {
			name string
			topo []string
		}{
			{"different", []string{"zone-b", "rack-9"}},
			{"appended", []string{"zone-a", "rack-1", "nvlink-0"}},
			{"nil", nil},
		}

		assertRejected := func(t *testing.T, label string, cur liveness.Record, call func(liveness.Record) (liveness.Outcome, error)) {
			t.Helper()
			for _, m := range mutations {
				revBefore, err := root.CurrentRev(ctx)
				if err != nil {
					t.Fatal(err)
				}
				mut := cur
				mut.Topology = slices.Clone(m.topo)
				out, err := call(mut)
				if !errors.Is(err, liveness.ErrInvalidTopology) || out != 0 {
					t.Fatalf("%s(%s) = (%v, %v), want (0, ErrInvalidTopology)", label, m.name, out, err)
				}
				if revAfter, err := root.CurrentRev(ctx); err != nil || revAfter != revBefore {
					t.Fatalf("%s(%s) advanced rev: %d -> %d", label, m.name, revBefore, revAfter)
				}
				got, err := reg.Get(ctx, cur.Node)
				if err != nil {
					t.Fatalf("%s(%s) Get: %v", label, m.name, err)
				}
				if !recordsEqual(got, cur) {
					t.Fatalf("%s(%s) mutated store record: got %+v, want %+v", label, m.name, got, cur)
				}
			}
		}

		pendRec, err := reg.Register(ctx, "n-immut", origTopo, 1000)
		if err != nil {
			t.Fatal(err)
		}

		assertRejected(t, "SetReady(Pending)", pendRec, func(r liveness.Record) (liveness.Outcome, error) {
			return reg.SetReady(ctx, r, 2000)
		})
		if out, err := reg.SetReady(ctx, pendRec, 2000); err != nil || out != liveness.Committed {
			t.Fatalf("SetReady(Pending) legitimate = (%v, %v), want (Committed, nil)", out, err)
		}
		readyRec, err := reg.Get(ctx, "n-immut")
		if err != nil {
			t.Fatal(err)
		}
		if readyRec.State != detector.StateReady || !slices.Equal(readyRec.Topology, origTopo) {
			t.Fatalf("after SetReady = %+v", readyRec)
		}

		assertRejected(t, "SetNotReady(Ready)", readyRec, func(r liveness.Record) (liveness.Outcome, error) {
			return reg.SetNotReady(ctx, r, 3000)
		})
		if out, err := reg.SetNotReady(ctx, readyRec, 3000); err != nil || out != liveness.Committed {
			t.Fatalf("SetNotReady(Ready) legitimate = (%v, %v), want (Committed, nil)", out, err)
		}
		nrRec, err := reg.Get(ctx, "n-immut")
		if err != nil {
			t.Fatal(err)
		}
		if nrRec.State != detector.StateNotReady || !slices.Equal(nrRec.Topology, origTopo) {
			t.Fatalf("after SetNotReady = %+v", nrRec)
		}

		assertRejected(t, "GrantEviction", nrRec, func(r liveness.Record) (liveness.Outcome, error) {
			return reg.GrantEviction(ctx, r, 4000, 10)
		})
		if _, _, err := root.Get(ctx, keyspace.EvictionBudgetKey, 0); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("budget key after rejected GrantEviction = %v, want ErrNotFound", err)
		}
		if out, err := reg.GrantEviction(ctx, nrRec, 4000, 10); err != nil || out != liveness.Committed {
			t.Fatalf("GrantEviction legitimate = (%v, %v), want (Committed, nil)", out, err)
		}
		evRec, err := reg.Get(ctx, "n-immut")
		if err != nil {
			t.Fatal(err)
		}
		if !evRec.Evictable || !slices.Equal(evRec.Topology, origTopo) {
			t.Fatalf("after GrantEviction = %+v", evRec)
		}

		assertRejected(t, "SetReady(NotReady+Evictable)", evRec, func(r liveness.Record) (liveness.Outcome, error) {
			return reg.SetReady(ctx, r, 5000)
		})
		if out, err := reg.SetReady(ctx, evRec, 5000); err != nil || out != liveness.Committed {
			t.Fatalf("SetReady(NotReady+Evictable) legitimate = (%v, %v), want (Committed, nil)", out, err)
		}
		recovRec, err := reg.Get(ctx, "n-immut")
		if err != nil {
			t.Fatal(err)
		}
		if recovRec.State != detector.StateReady || recovRec.Evictable || !slices.Equal(recovRec.Topology, origTopo) {
			t.Fatalf("after recovery SetReady = %+v", recovRec)
		}

		// Delete + Register establishes a new topology; a stale pre-delete record still returns Conflict.
		if err := reg.Delete(ctx, "n-immut"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		newTopo := []string{"zone-b", "rack-9", "nvlink-1"}
		reReg, err := reg.Register(ctx, "n-immut", newTopo, 6000)
		if err != nil {
			t.Fatalf("Register(newTopo): %v", err)
		}
		if !slices.Equal(reReg.Topology, newTopo) {
			t.Fatalf("re-registered Topology = %q, want %q", reReg.Topology, newTopo)
		}
		if out, err := reg.SetReady(ctx, evRec, 6500); err != nil || out != liveness.Conflict {
			t.Fatalf("SetReady(stale pre-delete record) = (%v, %v), want (Conflict, nil)", out, err)
		}
		if out, err := reg.SetReady(ctx, reReg, 7000); err != nil || out != liveness.Committed {
			t.Fatalf("SetReady(re-registered) = (%v, %v), want (Committed, nil)", out, err)
		}
		got, err := reg.Get(ctx, "n-immut")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != detector.StateReady || !slices.Equal(got.Topology, newTopo) {
			t.Fatalf("after re-register SetReady = %+v, want Ready with %q", got, newTopo)
		}
	})

	t.Run("GrantEvictionAndBudget", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		root := newRoot(t)
		reg := liveness.NewRegistry(root)

		pRec, err := reg.Register(ctx, "n-pending", []string{"r1"}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := reg.GrantEviction(ctx, pRec, 2000, 10); err != nil || out != liveness.Stale {
			t.Fatalf("GrantEviction(Pending) = (%v, %v), want (Stale, nil)", out, err)
		}

		rRec, err := reg.Register(ctx, "n-ready", []string{"r1"}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := reg.SetReady(ctx, rRec, 1500); err != nil || out != liveness.Committed {
			t.Fatalf("SetReady: (%v, %v)", out, err)
		}
		rRec, err = reg.Get(ctx, "n-ready")
		if err != nil {
			t.Fatal(err)
		}
		if out, err := reg.GrantEviction(ctx, rRec, 2000, 10); err != nil || out != liveness.Stale {
			t.Fatalf("GrantEviction(Ready) = (%v, %v), want (Stale, nil)", out, err)
		}

		// Two NotReady nodes; totalNodes=10 gives limit=1.
		n1, err := reg.Register(ctx, "n1", []string{"r1"}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := reg.SetReady(ctx, n1, 1500); err != nil || out != liveness.Committed {
			t.Fatal(out, err)
		}
		n1, _ = reg.Get(ctx, "n1")
		if out, err := reg.SetNotReady(ctx, n1, 2000); err != nil || out != liveness.Committed {
			t.Fatal(out, err)
		}
		n1, _ = reg.Get(ctx, "n1")

		n2, err := reg.Register(ctx, "n2", []string{"r1"}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := reg.SetReady(ctx, n2, 1500); err != nil || out != liveness.Committed {
			t.Fatal(out, err)
		}
		n2, _ = reg.Get(ctx, "n2")
		if out, err := reg.SetNotReady(ctx, n2, 2000); err != nil || out != liveness.Committed {
			t.Fatal(out, err)
		}
		n2, _ = reg.Get(ctx, "n2")

		// Grant n1 at wall=10000.
		if out, err := reg.GrantEviction(ctx, n1, 10000, 10); err != nil || out != liveness.Committed {
			t.Fatalf("GrantEviction(n1) = (%v, %v), want (Committed, nil)", out, err)
		}
		n1After, err := reg.Get(ctx, "n1")
		if err != nil {
			t.Fatal(err)
		}
		if !n1After.Evictable || n1After.State != detector.StateNotReady || n1After.Since != 2000 || !slices.Equal(n1After.Topology, []string{"r1"}) {
			t.Fatalf("n1 after grant = %+v", n1After)
		}
		bKV, _, err := root.Get(ctx, keyspace.EvictionBudgetKey, 0)
		if err != nil {
			t.Fatalf("Get budget: %v", err)
		}
		if n1After.ModRev != bKV.ModRev {
			t.Fatalf("n1 ModRev=%d != budget ModRev=%d", n1After.ModRev, bKV.ModRev)
		}
		if got := decodeTestBudget(t, bKV.Value); len(got) != 1 || got[0] != 10000 {
			t.Fatalf("budget = %v, want [10000]", got)
		}

		// Stale when already evictable.
		if out, err := reg.GrantEviction(ctx, n1After, 11000, 10); err != nil || out != liveness.Stale {
			t.Fatalf("GrantEviction(already evictable) = (%v, %v), want (Stale, nil)", out, err)
		}

		// OverBudget when window is full (limit=1, wall=69999 -> cutoff=9999, 10000 kept).
		revBefore := bKV.ModRev
		if out, err := reg.GrantEviction(ctx, n2, 69999, 10); err != nil || out != liveness.OverBudget {
			t.Fatalf("GrantEviction(over budget) = (%v, %v), want (OverBudget, nil)", out, err)
		}
		// Slow wall clock behind last stamp (wall=5000 < 10000) is also evaluated at 10000 -> OverBudget.
		if out, err := reg.GrantEviction(ctx, n2, 5000, 10); err != nil || out != liveness.OverBudget {
			t.Fatalf("GrantEviction(slow wall over budget) = (%v, %v), want (OverBudget, nil)", out, err)
		}
		if revAfter, err := root.CurrentRev(ctx); err != nil || revAfter != revBefore {
			t.Fatalf("rev changed on OverBudget: %d -> %d", revBefore, revAfter)
		}

		// Conflict when record changed since it was read (n1 has old ModRev).
		if out, err := reg.GrantEviction(ctx, n1, 70000, 10); err != nil || out != liveness.Conflict {
			t.Fatalf("GrantEviction(record conflict) = (%v, %v), want (Conflict, nil)", out, err)
		}

		// Pruning: at wall=70000, cutoff = 70000 - 60000 = 10000, so entry 10000 is pruned.
		if out, err := reg.GrantEviction(ctx, n2, 70000, 10); err != nil || out != liveness.Committed {
			t.Fatalf("GrantEviction(n2 after prune) = (%v, %v), want (Committed, nil)", out, err)
		}
		bKV, _, err = root.Get(ctx, keyspace.EvictionBudgetKey, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := decodeTestBudget(t, bKV.Value); len(got) != 1 || got[0] != 70000 {
			t.Fatalf("budget after prune = %v, want [70000]", got)
		}

		// Slow wall clock when budget has room (totalNodes=200 -> limit=2) clamps recorded stamp to 70000.
		n3, err := reg.Register(ctx, "n3", []string{"r1"}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := reg.SetReady(ctx, n3, 1500); err != nil || out != liveness.Committed {
			t.Fatal(out, err)
		}
		n3, _ = reg.Get(ctx, "n3")
		if out, err := reg.SetNotReady(ctx, n3, 2000); err != nil || out != liveness.Committed {
			t.Fatal(out, err)
		}
		n3, _ = reg.Get(ctx, "n3")
		if out, err := reg.GrantEviction(ctx, n3, 5000, 200); err != nil || out != liveness.Committed {
			t.Fatalf("GrantEviction(n3 slow wall) = (%v, %v), want (Committed, nil)", out, err)
		}
		bKV, _, err = root.Get(ctx, keyspace.EvictionBudgetKey, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := decodeTestBudget(t, bKV.Value); len(got) != 2 || got[0] != 70000 || got[1] != 70000 {
			t.Fatalf("budget after slow wall grant = %v, want [70000 70000]", got)
		}

		// Wall clock ahead of last stamp records the ahead wall timestamp and keeps list non-decreasing.
		n4, err := reg.Register(ctx, "n4", []string{"r1"}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := reg.SetReady(ctx, n4, 1500); err != nil || out != liveness.Committed {
			t.Fatal(out, err)
		}
		n4, _ = reg.Get(ctx, "n4")
		if out, err := reg.SetNotReady(ctx, n4, 2000); err != nil || out != liveness.Committed {
			t.Fatal(out, err)
		}
		n4, _ = reg.Get(ctx, "n4")
		if out, err := reg.GrantEviction(ctx, n4, 75000, 300); err != nil || out != liveness.Committed {
			t.Fatalf("GrantEviction(n4 ahead wall) = (%v, %v), want (Committed, nil)", out, err)
		}
		bKV, _, err = root.Get(ctx, keyspace.EvictionBudgetKey, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := decodeTestBudget(t, bKV.Value); len(got) != 3 || got[0] != 70000 || got[1] != 70000 || got[2] != 75000 {
			t.Fatalf("budget after ahead wall grant = %v, want [70000 70000 75000]", got)
		}
	})

	t.Run("GrantEvictionConcurrency", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		root := newRoot(t)
		reg := liveness.NewRegistry(root)

		const n = 16
		recs := make([]liveness.Record, n)
		for i := range n {
			name := fmt.Sprintf("node-%02d", i)
			r, err := reg.Register(ctx, name, []string{"r1"}, 1000)
			if err != nil {
				t.Fatal(err)
			}
			if out, err := reg.SetReady(ctx, r, 2000); err != nil || out != liveness.Committed {
				t.Fatalf("SetReady(%s): (%v, %v)", name, out, err)
			}
			r, err = reg.Get(ctx, name)
			if err != nil {
				t.Fatal(err)
			}
			if out, err := reg.SetNotReady(ctx, r, 3000); err != nil || out != liveness.Committed {
				t.Fatalf("SetNotReady(%s): (%v, %v)", name, out, err)
			}
			recs[i], err = reg.Get(ctx, name)
			if err != nil {
				t.Fatal(err)
			}
		}

		outcomes := make([]liveness.Outcome, n)
		errs := make([]error, n)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				<-start
				outcomes[idx], errs[idx] = reg.GrantEviction(ctx, recs[idx], 100000, 200)
			}(i)
		}
		close(start)
		wg.Wait()

		var committed int
		for i := range n {
			if errs[i] != nil {
				t.Fatalf("goroutine %d err = %v", i, errs[i])
			}
			switch outcomes[i] {
			case liveness.Committed:
				committed++
			case liveness.OverBudget, liveness.Conflict:
			default:
				t.Fatalf("goroutine %d unexpected outcome %v", i, outcomes[i])
			}
		}
		if committed < 1 || committed > 2 {
			t.Fatalf("first wave committed=%d, want in [1, 2]", committed)
		}

		bKV, _, err := root.Get(ctx, keyspace.EvictionBudgetKey, 0)
		if err != nil {
			t.Fatalf("Get budget: %v", err)
		}
		if granted := decodeTestBudget(t, bKV.Value); len(granted) != committed {
			t.Fatalf("first wave budget len = %d (%v), want %d", len(granted), granted, committed)
		}
		all, _, err := reg.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		evictableCount := 0
		for _, rec := range all {
			if rec.Evictable {
				evictableCount++
			}
		}
		if evictableCount != committed {
			t.Fatalf("first wave evictableCount = %d, want %d", evictableCount, committed)
		}

		// Sequentially retry every Conflict node until no call returns Conflict.
		for i := range n {
			if outcomes[i] != liveness.Conflict {
				continue
			}
			for {
				rec, err := reg.Get(ctx, recs[i].Node)
				if err != nil {
					t.Fatalf("Get(%s) for retry: %v", recs[i].Node, err)
				}
				out, err := reg.GrantEviction(ctx, rec, 100000, 200)
				if err != nil {
					t.Fatalf("retry GrantEviction(%s): %v", recs[i].Node, err)
				}
				if out == liveness.Conflict {
					continue
				}
				switch out {
				case liveness.Committed:
					if committed >= 2 {
						t.Fatalf("retried node %s committed past limit 2", recs[i].Node)
					}
					committed++
				case liveness.OverBudget:
				default:
					t.Fatalf("retry GrantEviction(%s) unexpected outcome %v", recs[i].Node, out)
				}
				break
			}
		}

		if committed != 2 {
			t.Fatalf("final committed = %d, want 2", committed)
		}
		bKV, _, err = root.Get(ctx, keyspace.EvictionBudgetKey, 0)
		if err != nil {
			t.Fatalf("Get final budget: %v", err)
		}
		if granted := decodeTestBudget(t, bKV.Value); len(granted) != 2 {
			t.Fatalf("final budget len = %d (%v), want 2", len(granted), granted)
		}
		all, _, err = reg.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		evictableCount = 0
		for _, rec := range all {
			if rec.Evictable {
				evictableCount++
			}
		}
		if evictableCount != 2 {
			t.Fatalf("final evictableCount = %d, want 2", evictableCount)
		}
	})

	t.Run("DeleteAtomicallyRemovesNodeHealth", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		root := newRoot(t)
		reg := liveness.NewRegistry(root)
		hReg := nodehealth.NewRegistry(root)

		if _, err := reg.Register(ctx, "n-del", []string{"r1"}, 1000); err != nil {
			t.Fatalf("Register: %v", err)
		}
		if _, out, err := hReg.SetCordon(ctx, nodehealth.Record{Node: "n-del"}, "maintenance", 2000); err != nil || out != nodehealth.Committed {
			t.Fatalf("SetCordon = (%v, %v), want (Committed, nil)", out, err)
		}

		nKey, err := (keyspace.Key{Family: keyspace.FamilyNode, Node: "n-del"}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		hKey, err := (keyspace.Key{Family: keyspace.FamilyNodeHealth, Node: "n-del"}).Encode()
		if err != nil {
			t.Fatal(err)
		}

		revBefore, err := root.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := reg.Delete(ctx, "n-del"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		revAfter, err := root.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if revAfter != revBefore+1 {
			t.Fatalf("Delete advanced revision from %d to %d, want single revision %d", revBefore, revAfter, revBefore+1)
		}
		if _, _, err := root.Get(ctx, nKey, revBefore); err != nil {
			t.Fatalf("node key absent before delete rev %d: %v", revBefore, err)
		}
		if _, _, err := root.Get(ctx, hKey, revBefore); err != nil {
			t.Fatalf("health key absent before delete rev %d: %v", revBefore, err)
		}
		if _, _, err := root.Get(ctx, nKey, revAfter); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("node key after delete = %v, want ErrNotFound", err)
		}
		if _, _, err := root.Get(ctx, hKey, revAfter); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("health key after delete = %v, want ErrNotFound", err)
		}
		if _, ok, err := hReg.Get(ctx, "n-del"); err != nil || ok {
			t.Fatalf("nodehealth.Get after Delete = (ok=%v, err=%v), want (false, nil)", ok, err)
		}

		// Delete succeeds cleanly when no health record exists.
		if _, err := reg.Register(ctx, "n-nohealth", []string{"r1"}, 1000); err != nil {
			t.Fatalf("Register(n-nohealth): %v", err)
		}
		if err := reg.Delete(ctx, "n-nohealth"); err != nil {
			t.Fatalf("Delete(n-nohealth): %v", err)
		}
		if _, ok, err := hReg.Get(ctx, "n-nohealth"); err != nil || ok {
			t.Fatalf("nodehealth.Get(n-nohealth) = (ok=%v, err=%v), want (false, nil)", ok, err)
		}
	})

	t.Run("DeleteAndConcurrentHealthWriteLeaveNoOrphan", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		root := newRoot(t)
		reg := liveness.NewRegistry(root)
		hReg := nodehealth.NewRegistry(root)

		// Deterministic both-orders check:
		// Order 1: health write commits before Delete -> Delete removes both.
		if _, err := reg.Register(ctx, "n-order-1", []string{"r1"}, 1000); err != nil {
			t.Fatal(err)
		}
		if _, out, err := hReg.SetDeviceHealth(ctx, nodehealth.Record{Node: "n-order-1"}, "nvidia.com/gpu=0", nodehealth.StateFailed, "ecc", 2000); err != nil || out != nodehealth.Committed {
			t.Fatalf("order-1 SetDeviceHealth = (%v, %v)", out, err)
		}
		if err := reg.Delete(ctx, "n-order-1"); err != nil {
			t.Fatalf("order-1 Delete: %v", err)
		}
		if _, ok, err := hReg.Get(ctx, "n-order-1"); err != nil || ok {
			t.Fatalf("order-1 orphan health record: ok=%v err=%v", ok, err)
		}

		// Order 2: Delete commits before health write -> health write fails with ErrNodeNotRegistered, no orphan.
		if _, err := reg.Register(ctx, "n-order-2", []string{"r1"}, 1000); err != nil {
			t.Fatal(err)
		}
		if err := reg.Delete(ctx, "n-order-2"); err != nil {
			t.Fatalf("order-2 Delete: %v", err)
		}
		if _, _, err := hReg.SetCordon(ctx, nodehealth.Record{Node: "n-order-2"}, "late", 2000); !errors.Is(err, nodehealth.ErrNodeNotRegistered) {
			t.Fatalf("order-2 SetCordon = %v, want ErrNodeNotRegistered", err)
		}
		if _, ok, err := hReg.Get(ctx, "n-order-2"); err != nil || ok {
			t.Fatalf("order-2 orphan health record: ok=%v err=%v", ok, err)
		}

		// Concurrent races across multiple nodes on the same store (memstore and etcd).
		const trials = 12
		for i := range trials {
			node := fmt.Sprintf("n-race-%02d", i)
			if _, err := reg.Register(ctx, node, []string{"r1"}, 1000); err != nil {
				t.Fatalf("Register(%s): %v", node, err)
			}
			start := make(chan struct{})
			var wg sync.WaitGroup
			var delErr, healthErr error
			var healthOut nodehealth.Outcome
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				delErr = reg.Delete(ctx, node)
			}()
			go func() {
				defer wg.Done()
				<-start
				_, healthOut, healthErr = hReg.SetCordon(ctx, nodehealth.Record{Node: node}, "race", 2000)
			}()
			close(start)
			wg.Wait()

			if delErr != nil {
				t.Fatalf("trial %d Delete(%s): %v", i, node, delErr)
			}
			if healthErr != nil && !errors.Is(healthErr, nodehealth.ErrNodeNotRegistered) {
				t.Fatalf("trial %d SetCordon(%s) unexpected err = %v", i, node, healthErr)
			}
			if healthErr == nil && healthOut != nodehealth.Committed {
				t.Fatalf("trial %d SetCordon(%s) unexpected outcome = %v", i, node, healthOut)
			}
			if _, err := reg.Get(ctx, node); !errors.Is(err, liveness.ErrNotRegistered) {
				t.Fatalf("trial %d liveness.Get(%s) = %v, want ErrNotRegistered", i, node, err)
			}
			if _, ok, err := hReg.Get(ctx, node); err != nil || ok {
				t.Fatalf("trial %d orphan health record for %s: ok=%v err=%v", i, node, ok, err)
			}
		}
	})
}

func decodeTestBudget(t *testing.T, raw []byte) []int64 {
	t.Helper()
	var doc struct {
		Lkal    string  `json:"$lkal"`
		Granted []int64 `json:"granted"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal budget %q: %v", raw, err)
	}
	return doc.Granted
}

type hookTxnStore struct {
	store.Store
	onTxn func(cmps []store.Cmp, ops []store.Op)
}

func (h *hookTxnStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	if h.onTxn != nil {
		h.onTxn(cmps, ops)
	}
	return h.Store.Txn(ctx, cmps, ops)
}

type hookRangeStore struct {
	store.Store
	onRange func(prefix string, atRev store.Rev, limit int, cont string, kvs []store.KV, rev store.Rev, next string)
}

func (h *hookRangeStore) Range(ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error) {
	kvs, rev, next, err := h.Store.Range(ctx, prefix, atRev, limit, cont)
	if err == nil && h.onRange != nil {
		h.onRange(prefix, atRev, limit, cont, kvs, rev, next)
	}
	return kvs, rev, next, err
}

type failTxnStore struct {
	store.Store
	err error
}

func (f *failTxnStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	return false, 0, f.err
}

type noStoreCall struct {
	store.Store
	t *testing.T
}

func (n *noStoreCall) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	n.t.Helper()
	n.t.Fatalf("unexpected store.Get(%q)", key)
	return store.KV{}, 0, errors.New("unexpected store call")
}

func (n *noStoreCall) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	n.t.Helper()
	n.t.Fatal("unexpected store.Txn")
	return false, 0, errors.New("unexpected store call")
}

func TestRegistryValidationAndEdgeCases(t *testing.T) {
	t.Run("ValidationBeforeWrite", func(t *testing.T) {
		ctx := context.Background()
		root := memstore.New()
		reg := liveness.NewRegistry(root)
		base, err := root.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}

		badNodes := []string{"", "BAD", "a/b", "-a", "a-", strings.Repeat("a", 254)}
		for _, node := range badNodes {
			if _, err := reg.Register(ctx, node, []string{"r1"}, 1000); !errors.Is(err, keyspace.ErrInvalid) {
				t.Errorf("Register(%q) = %v, want keyspace.ErrInvalid", node, err)
			}
			if _, err := reg.Get(ctx, node); !errors.Is(err, keyspace.ErrInvalid) {
				t.Errorf("Get(%q) = %v, want keyspace.ErrInvalid", node, err)
			}
			if err := reg.Delete(ctx, node); !errors.Is(err, keyspace.ErrInvalid) {
				t.Errorf("Delete(%q) = %v, want keyspace.ErrInvalid", node, err)
			}
		}

		depth17 := make([]string, 17)
		for i := range depth17 {
			depth17[i] = "r0"
		}
		badTopologies := [][]string{
			nil,
			{},
			{""},
			{"R1"},
			{"-r"},
			{"r-"},
			{"r.1"},
			{"r/1"},
			{"r_1"},
			{strings.Repeat("a", 64)},
			depth17,
		}
		for _, topo := range badTopologies {
			if _, err := reg.Register(ctx, "n1", topo, 1000); !errors.Is(err, liveness.ErrInvalidTopology) {
				t.Errorf("Register(topology=%q) = %v, want ErrInvalidTopology", topo, err)
			}
		}

		// Validation order: wall -> node -> topology (never touching the store).
		if _, err := reg.Register(ctx, "BAD", nil, -1); !errors.Is(err, liveness.ErrInvalidTime) {
			t.Errorf("Register(bad wall, bad node, bad topo) = %v, want ErrInvalidTime", err)
		}
		if _, err := reg.Register(ctx, "BAD", nil, 1000); !errors.Is(err, keyspace.ErrInvalid) {
			t.Errorf("Register(good wall, bad node, bad topo) = %v, want keyspace.ErrInvalid", err)
		}
		if _, err := reg.Register(ctx, "n1", nil, 1000); !errors.Is(err, liveness.ErrInvalidTopology) {
			t.Errorf("Register(good wall, good node, bad topo) = %v, want ErrInvalidTopology", err)
		}

		if cur, err := root.CurrentRev(ctx); err != nil || cur != base {
			t.Fatalf("store rev changed on invalid input: %d -> %d", base, cur)
		}
	})

	t.Run("InvalidWallTimeBeforeStore", func(t *testing.T) {
		ctx := context.Background()
		root := memstore.New()
		reg := liveness.NewRegistry(root)

		validPending, err := reg.Register(ctx, "n-pend", []string{"r1"}, 0)
		if err != nil {
			t.Fatalf("Register(0): %v", err)
		}
		const maxWall = (int64(1) << 53) - 1
		if _, err := reg.Register(ctx, "n-max", []string{"r1"}, maxWall); err != nil {
			t.Fatalf("Register(maxWall): %v", err)
		}
		if out, err := reg.SetReady(ctx, validPending, maxWall); err != nil || out != liveness.Committed {
			t.Fatalf("SetReady(maxWall) = (%v, %v), want Committed", out, err)
		}
		readyRec, err := reg.Get(ctx, "n-pend")
		if err != nil {
			t.Fatal(err)
		}
		if out, err := reg.SetNotReady(ctx, readyRec, maxWall); err != nil || out != liveness.Committed {
			t.Fatalf("SetNotReady(maxWall) = (%v, %v), want Committed", out, err)
		}
		notReadyRec, err := reg.Get(ctx, "n-pend")
		if err != nil {
			t.Fatal(err)
		}

		// Wrap root with a store that fails on any call so we prove ErrInvalidTime never touches the store.
		untouched := liveness.NewRegistry(&failTxnStore{Store: &noStoreCall{t: t}, err: errors.New("should not touch store")})
		for _, badWall := range []int64{-1, -1000, int64(1) << 53, (int64(1) << 53) + 1} {
			if _, err := untouched.Register(ctx, "n-bad", []string{"r1"}, badWall); !errors.Is(err, liveness.ErrInvalidTime) {
				t.Errorf("Register(wall=%d) = %v, want ErrInvalidTime", badWall, err)
			}
			if _, err := untouched.SetReady(ctx, validPending, badWall); !errors.Is(err, liveness.ErrInvalidTime) {
				t.Errorf("SetReady(wall=%d) = %v, want ErrInvalidTime", badWall, err)
			}
			if _, err := untouched.SetNotReady(ctx, readyRec, badWall); !errors.Is(err, liveness.ErrInvalidTime) {
				t.Errorf("SetNotReady(wall=%d) = %v, want ErrInvalidTime", badWall, err)
			}
			if _, err := untouched.GrantEviction(ctx, notReadyRec, badWall, 10); !errors.Is(err, liveness.ErrInvalidTime) {
				t.Errorf("GrantEviction(wall=%d) = %v, want ErrInvalidTime", badWall, err)
			}
		}
	})

	t.Run("GetMissingAndCorrupt", func(t *testing.T) {
		ctx := context.Background()
		root := memstore.New()
		reg := liveness.NewRegistry(root)

		if _, err := reg.Get(ctx, "missing"); !errors.Is(err, liveness.ErrNotRegistered) {
			t.Fatalf("Get(missing) = %v, want ErrNotRegistered", err)
		}
		if ok, _, err := root.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/sys/nodes/bad", Value: []byte("corrupt")}}); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if _, err := reg.Get(ctx, "bad"); !errors.Is(err, liveness.ErrCorruptRecord) {
			t.Fatalf("Get(bad) = %v, want ErrCorruptRecord", err)
		}
		if _, _, err := reg.List(ctx); !errors.Is(err, liveness.ErrCorruptRecord) {
			t.Fatalf("List with corrupt value = %v, want ErrCorruptRecord", err)
		}

		// Old-shape rack record and mixed record are rejected fail-closed with ErrCorruptRecord.
		for _, tc := range []struct {
			name string
			raw  string
		}{
			{"old-rack", `{"$lkal":"0.1","evictable":false,"rack":"r1","since":0,"state":{"$enum":"ready"}}`},
			{"mixed-rack-topology", `{"$lkal":"0.1","evictable":false,"rack":"r1","since":0,"state":{"$enum":"ready"},"topology":["r1"]}`},
		} {
			st := memstore.New()
			r := liveness.NewRegistry(st)
			if ok, _, err := st.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: "/sys/nodes/legacy", Value: []byte(tc.raw)}}); err != nil || !ok {
				t.Fatalf("%s put = (%v, %v)", tc.name, ok, err)
			}
			if _, err := r.Get(ctx, "legacy"); !errors.Is(err, liveness.ErrCorruptRecord) {
				t.Fatalf("Get(%s) = %v, want ErrCorruptRecord", tc.name, err)
			}
			if _, _, err := r.List(ctx); !errors.Is(err, liveness.ErrCorruptRecord) {
				t.Fatalf("List(%s) = %v, want ErrCorruptRecord", tc.name, err)
			}
		}
	})

	t.Run("ListForeignKeyUnderNodesPrefix", func(t *testing.T) {
		for _, badKey := range []string{"/sys/nodes/BAD", "/sys/nodes/a/b"} {
			ctx := context.Background()
			root := memstore.New()
			reg := liveness.NewRegistry(root)
			val := []byte(`{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"pending"},"topology":["r1"]}`)
			if ok, _, err := root.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: badKey, Value: val}}); err != nil || !ok {
				t.Fatal(ok, err)
			}
			if _, _, err := reg.List(ctx); !errors.Is(err, liveness.ErrCorruptRecord) {
				t.Fatalf("List(%q) = %v, want ErrCorruptRecord", badKey, err)
			}
		}
	})

	t.Run("ListSnapshotConsistency", func(t *testing.T) {
		ctx := context.Background()
		root := memstore.New()
		reg := liveness.NewRegistry(root)
		const total = 70
		for i := range total {
			if _, err := reg.Register(ctx, fmt.Sprintf("n-%03d", i), []string{"r1"}, 1000); err != nil {
				t.Fatal(err)
			}
		}

		var fired bool
		var page1Rev store.Rev
		hooked := &hookRangeStore{
			Store: root,
			onRange: func(prefix string, _ store.Rev, _ int, _ string, _ []store.KV, rev store.Rev, next string) {
				if fired || prefix != keyspace.NodesPrefix || next == "" {
					return
				}
				fired = true
				page1Rev = rev
				if err := reg.Delete(ctx, "n-000"); err != nil {
					t.Errorf("concurrent Delete: %v", err)
				}
				if _, err := reg.Register(ctx, "zz-new", []string{"r1"}, 2000); err != nil {
					t.Errorf("concurrent Register: %v", err)
				}
			},
		}

		recs, rev, err := liveness.NewRegistry(hooked).List(ctx)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if !fired || rev != page1Rev || len(recs) != total {
			t.Fatalf("fired=%v rev=%d page1Rev=%d len=%d", fired, rev, page1Rev, len(recs))
		}
		if recs[0].Node != "n-000" || recs[len(recs)-1].Node != "n-069" {
			t.Fatalf("List boundary = (%s, %s), want (n-000, n-069)", recs[0].Node, recs[len(recs)-1].Node)
		}
	})

	t.Run("DeleteAndRetryOnCASFailure", func(t *testing.T) {
		ctx := context.Background()
		root := memstore.New()
		reg := liveness.NewRegistry(root)

		if err := reg.Delete(ctx, "missing"); !errors.Is(err, liveness.ErrNotRegistered) {
			t.Fatalf("Delete(missing) = %v, want ErrNotRegistered", err)
		}

		rec, err := reg.Register(ctx, "n1", []string{"r1"}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		var attempts atomic.Int32
		hooked := &hookTxnStore{
			Store: root,
			onTxn: func(_ []store.Cmp, ops []store.Op) {
				if len(ops) == 2 && ops[0].Type == store.OpDelete && ops[1].Type == store.OpDelete && attempts.Add(1) == 1 {
					if out, err := reg.SetReady(ctx, rec, 2000); err != nil || out != liveness.Committed {
						t.Errorf("concurrent SetReady = (%v, %v)", out, err)
					}
				}
			},
		}
		if err := liveness.NewRegistry(hooked).Delete(ctx, "n1"); err != nil {
			t.Fatalf("Delete with CAS retry: %v", err)
		}
		if attempts.Load() != 2 {
			t.Fatalf("Delete attempts = %d, want 2", attempts.Load())
		}
		if _, err := reg.Get(ctx, "n1"); !errors.Is(err, liveness.ErrNotRegistered) {
			t.Fatalf("Get after Delete = %v, want ErrNotRegistered", err)
		}
	})

	t.Run("DeleteAndHealthWriteDeterministicRaceOrders", func(t *testing.T) {
		ctx := context.Background()

		// Order A: health write commits between Delete's Get and Delete's Txn.
		// Because SetCordon does not bump /sys/nodes/<node> ModRev, Delete commits on attempt 1 and removes both keys.
		rootA := memstore.New()
		regA := liveness.NewRegistry(rootA)
		hRegA := nodehealth.NewRegistry(rootA)
		if _, err := regA.Register(ctx, "n-race-a", []string{"r1"}, 1000); err != nil {
			t.Fatal(err)
		}
		var injectedA bool
		hookA := &hookTxnStore{
			Store: rootA,
			onTxn: func(_ []store.Cmp, ops []store.Op) {
				if !injectedA && len(ops) == 2 && ops[0].Type == store.OpDelete {
					injectedA = true
					if _, out, err := hRegA.SetCordon(ctx, nodehealth.Record{Node: "n-race-a"}, "mid-delete", 2000); err != nil || out != nodehealth.Committed {
						t.Errorf("mid-delete SetCordon = (%v, %v), want (Committed, nil)", out, err)
					}
				}
			},
		}
		if err := liveness.NewRegistry(hookA).Delete(ctx, "n-race-a"); err != nil {
			t.Fatalf("Order A Delete: %v", err)
		}
		if !injectedA {
			t.Fatal("Order A hook did not fire")
		}
		if _, ok, err := hRegA.Get(ctx, "n-race-a"); err != nil || ok {
			t.Fatalf("Order A orphan health record: ok=%v err=%v", ok, err)
		}

		// Order B: Delete commits right before SetCordon's Txn.
		// SetCordon must fail with ErrNodeNotRegistered and leave no orphan health record.
		rootB := memstore.New()
		regB := liveness.NewRegistry(rootB)
		if _, err := regB.Register(ctx, "n-race-b", []string{"r1"}, 1000); err != nil {
			t.Fatal(err)
		}
		var injectedB bool
		hookB := &hookTxnStore{
			Store: rootB,
			onTxn: func(_ []store.Cmp, ops []store.Op) {
				if !injectedB && len(ops) == 1 && ops[0].Type == store.OpPut {
					injectedB = true
					if err := regB.Delete(ctx, "n-race-b"); err != nil {
						t.Errorf("mid-health-write Delete: %v", err)
					}
				}
			},
		}
		if _, _, err := nodehealth.NewRegistry(hookB).SetCordon(ctx, nodehealth.Record{Node: "n-race-b"}, "after-delete", 2000); !errors.Is(err, nodehealth.ErrNodeNotRegistered) {
			t.Fatalf("Order B SetCordon = %v, want ErrNodeNotRegistered", err)
		}
		if !injectedB {
			t.Fatal("Order B hook did not fire")
		}
		if _, ok, err := nodehealth.NewRegistry(rootB).Get(ctx, "n-race-b"); err != nil || ok {
			t.Fatalf("Order B orphan health record: ok=%v err=%v", ok, err)
		}
	})

	t.Run("GrantEvictionBudgetConflict", func(t *testing.T) {
		ctx := context.Background()
		root := memstore.New()
		reg := liveness.NewRegistry(root)

		rec, err := reg.Register(ctx, "n1", []string{"r1"}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := reg.SetReady(ctx, rec, 2000); err != nil || out != liveness.Committed {
			t.Fatal(out, err)
		}
		rec, _ = reg.Get(ctx, "n1")
		if out, err := reg.SetNotReady(ctx, rec, 3000); err != nil || out != liveness.Committed {
			t.Fatal(out, err)
		}
		rec, _ = reg.Get(ctx, "n1")

		var fired bool
		concurrentVal := []byte(`{"$lkal":"0.1","granted":[5000]}`)
		hooked := &hookTxnStore{
			Store: root,
			onTxn: func(_ []store.Cmp, ops []store.Op) {
				if fired {
					return
				}
				for _, op := range ops {
					if op.Key == keyspace.EvictionBudgetKey {
						fired = true
						if ok, _, err := root.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: keyspace.EvictionBudgetKey, Value: concurrentVal}}); err != nil || !ok {
							t.Errorf("concurrent budget write = (%v, %v)", ok, err)
						}
						return
					}
				}
			},
		}

		out, err := liveness.NewRegistry(hooked).GrantEviction(ctx, rec, 10000, 100)
		if err != nil || out != liveness.Conflict {
			t.Fatalf("GrantEviction(budget conflict) = (%v, %v), want (Conflict, nil)", out, err)
		}
		if !fired {
			t.Fatal("expected budget conflict hook to fire")
		}
		after, err := reg.Get(ctx, "n1")
		if err != nil || after.Evictable {
			t.Fatalf("n1 after budget conflict = (%+v, %v), want Evictable=false", after, err)
		}
		bKV, _, err := root.Get(ctx, keyspace.EvictionBudgetKey, 0)
		if err != nil || string(bKV.Value) != string(concurrentVal) {
			t.Fatalf("budget = (%s, %v), want %s", bKV.Value, err, concurrentVal)
		}
	})

	t.Run("TxnErrorPropagated", func(t *testing.T) {
		ctx := context.Background()
		root := memstore.New()
		reg := liveness.NewRegistry(root)

		nPend, err := reg.Register(ctx, "n-pend", []string{"r1"}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		nReady, err := reg.Register(ctx, "n-ready", []string{"r1"}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := reg.SetReady(ctx, nReady, 2000); err != nil {
			t.Fatal(err)
		}
		nReady, _ = reg.Get(ctx, "n-ready")

		nNotReady, err := reg.Register(ctx, "n-nr", []string{"r1"}, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := reg.SetReady(ctx, nNotReady, 2000); err != nil {
			t.Fatal(err)
		}
		nNotReady, _ = reg.Get(ctx, "n-nr")
		if _, err := reg.SetNotReady(ctx, nNotReady, 3000); err != nil {
			t.Fatal(err)
		}
		nNotReady, _ = reg.Get(ctx, "n-nr")

		wantErr := errors.New("injected store error")
		failing := liveness.NewRegistry(&failTxnStore{Store: root, err: wantErr})

		if _, err := failing.Register(ctx, "n-new", []string{"r1"}, 1000); !errors.Is(err, wantErr) {
			t.Errorf("Register err = %v, want %v", err, wantErr)
		}
		if err := failing.Delete(ctx, "n-pend"); !errors.Is(err, wantErr) {
			t.Errorf("Delete err = %v, want %v", err, wantErr)
		}
		if _, err := failing.SetReady(ctx, nPend, 4000); !errors.Is(err, wantErr) {
			t.Errorf("SetReady err = %v, want %v", err, wantErr)
		}
		if _, err := failing.SetNotReady(ctx, nReady, 4000); !errors.Is(err, wantErr) {
			t.Errorf("SetNotReady err = %v, want %v", err, wantErr)
		}
		if _, err := failing.GrantEviction(ctx, nNotReady, 4000, 10); !errors.Is(err, wantErr) {
			t.Errorf("GrantEviction err = %v, want %v", err, wantErr)
		}
	})
}

type recordingClock struct {
	*sim.FakeClock
	mu      sync.Mutex
	waits   []time.Duration
	onAfter func(d time.Duration, n int)
}

func (c *recordingClock) After(d time.Duration) <-chan time.Time {
	ch := c.FakeClock.After(d)
	c.mu.Lock()
	c.waits = append(c.waits, d)
	n := len(c.waits)
	cb := c.onAfter
	c.mu.Unlock()
	if cb != nil {
		cb(d, n)
	}
	return ch
}

func (c *recordingClock) recordedWaits() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.waits)
}

func TestRegistryDeleteBackoffAndCancel(t *testing.T) {
	bumpNodeModRev := func(t *testing.T, root store.Store, node string) {
		t.Helper()
		key, err := (keyspace.Key{Family: keyspace.FamilyNode, Node: node}).Encode()
		if err != nil {
			t.Fatalf("node key: %v", err)
		}
		kv, _, err := root.Get(context.Background(), key, 0)
		if err != nil {
			t.Fatalf("get %s: %v", key, err)
		}
		ok, _, err := root.Txn(context.Background(),
			[]store.Cmp{{Key: key, Op: store.CmpEqual, ModRev: kv.ModRev}},
			[]store.Op{{Type: store.OpPut, Key: key, Value: kv.Value}},
		)
		if err != nil || !ok {
			t.Fatalf("bump %s = (%v, %v)", key, ok, err)
		}
	}

	t.Run("ContentionCancelAndIncreasingWaits", func(t *testing.T) {
		root := memstore.New()
		baseReg := liveness.NewRegistry(root)
		if _, err := baseReg.Register(context.Background(), "n1", []string{"r1"}, 1000); err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		fakeClk := sim.NewFakeClock(time.Time{})
		start := fakeClk.Now()
		clk := &recordingClock{
			FakeClock: fakeClk,
			onAfter: func(d time.Duration, _ int) {
				fakeClk.Advance(d)
			},
		}

		var attempts atomic.Int32
		hooked := &hookTxnStore{
			Store: root,
			onTxn: func(_ []store.Cmp, ops []store.Op) {
				if len(ops) == 2 && ops[0].Type == store.OpDelete {
					bumpNodeModRev(t, root, "n1")
					if attempts.Add(1) >= 5 {
						cancel()
					}
				}
			},
		}

		reg := liveness.NewRegistryWithClockAndRand(hooked, clk, sim.NewDetRand(1))
		err := reg.Delete(ctx, "n1")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Delete = %v, want context.Canceled", err)
		}
		if got := attempts.Load(); got != 5 {
			t.Fatalf("attempts = %d, want 5", got)
		}
		waits := clk.recordedWaits()
		if len(waits) != 4 {
			t.Fatalf("waits = %v (len %d), want 4 waits", waits, len(waits))
		}
		var total time.Duration
		for i, w := range waits {
			if w <= 0 {
				t.Fatalf("waits[%d] = %v, want > 0", i, w)
			}
			if i > 0 && w <= waits[i-1] {
				t.Fatalf("waits not increasing: %v", waits)
			}
			total += w
		}
		if elapsed := fakeClk.Now().Sub(start); elapsed != total {
			t.Fatalf("clock elapsed = %v, want %v", elapsed, total)
		}
	})

	t.Run("CancelDuringBackoffWait", func(t *testing.T) {
		root := memstore.New()
		baseReg := liveness.NewRegistry(root)
		if _, err := baseReg.Register(context.Background(), "n1", []string{"r1"}, 1000); err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		fakeClk := sim.NewFakeClock(time.Time{})
		clk := &recordingClock{
			FakeClock: fakeClk,
			onAfter: func(_ time.Duration, _ int) {
				cancel()
			},
		}

		var attempts atomic.Int32
		hooked := &hookTxnStore{
			Store: root,
			onTxn: func(_ []store.Cmp, ops []store.Op) {
				if len(ops) == 2 && ops[0].Type == store.OpDelete {
					bumpNodeModRev(t, root, "n1")
					if attempts.Add(1) >= 5 {
						cancel()
					}
				}
			},
		}

		reg := liveness.NewRegistryWithClock(hooked, clk)
		err := reg.Delete(ctx, "n1")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Delete = %v, want context.Canceled", err)
		}
		if got := attempts.Load(); got != 1 {
			t.Fatalf("attempts = %d, want 1", got)
		}
		if waits := clk.recordedWaits(); len(waits) != 1 || waits[0] <= 0 {
			t.Fatalf("waits = %v, want 1 positive wait", waits)
		}
	})

	t.Run("CancelledContextCheckedBeforeStore", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		reg := liveness.NewRegistryWithClock(&noStoreCall{t: t}, sim.NewFakeClock(time.Time{}))
		if err := reg.Delete(ctx, "n1"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Delete(cancelled) = %v, want context.Canceled", err)
		}
	})

	t.Run("ContentionClearsAfterNAttempts", func(t *testing.T) {
		root := memstore.New()
		baseReg := liveness.NewRegistry(root)
		if _, err := baseReg.Register(context.Background(), "n1", []string{"r1"}, 1000); err != nil {
			t.Fatal(err)
		}

		fakeClk := sim.NewFakeClock(time.Time{})
		start := fakeClk.Now()
		clk := &recordingClock{
			FakeClock: fakeClk,
			onAfter: func(d time.Duration, _ int) {
				fakeClk.Advance(d)
			},
		}

		const failCount = 3
		var attempts atomic.Int32
		hooked := &hookTxnStore{
			Store: root,
			onTxn: func(_ []store.Cmp, ops []store.Op) {
				if len(ops) == 2 && ops[0].Type == store.OpDelete {
					if attempts.Add(1) <= failCount {
						bumpNodeModRev(t, root, "n1")
					}
				}
			},
		}

		reg := liveness.NewRegistryWithClockAndRand(hooked, clk, sim.NewDetRand(2))
		if err := reg.Delete(context.Background(), "n1"); err != nil {
			t.Fatalf("Delete = %v, want nil", err)
		}
		if got := attempts.Load(); got != failCount+1 {
			t.Fatalf("attempts = %d, want %d", got, failCount+1)
		}
		waits := clk.recordedWaits()
		if len(waits) != failCount {
			t.Fatalf("waits = %v (len %d), want %d", waits, len(waits), failCount)
		}
		var total time.Duration
		for i, w := range waits {
			if w <= 0 {
				t.Fatalf("waits[%d] = %v, want > 0", i, w)
			}
			if i > 0 && w <= waits[i-1] {
				t.Fatalf("waits not increasing: %v", waits)
			}
			total += w
		}
		if elapsed := fakeClk.Now().Sub(start); elapsed != total {
			t.Fatalf("clock elapsed = %v, want %v", elapsed, total)
		}
		if _, err := baseReg.Get(context.Background(), "n1"); !errors.Is(err, liveness.ErrNotRegistered) {
			t.Fatalf("Get after Delete = %v, want ErrNotRegistered", err)
		}
	})
}
