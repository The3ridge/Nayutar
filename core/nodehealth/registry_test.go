package nodehealth_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kaikei-e/Nayutar/core/nodehealth"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
)

func putNodeRecord(t *testing.T, ctx context.Context, root store.Store, node string) store.Rev {
	t.Helper()
	key, err := (keyspace.Key{Family: keyspace.FamilyNode, Node: node}).Encode()
	if err != nil {
		t.Fatalf("node key %q: %v", node, err)
	}
	val := []byte(`{"$lkal":"0.1","evictable":false,"since":0,"state":{"$enum":"ready"},"topology":["r1"]}`)
	ok, rev, err := root.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: key, Value: val}})
	if err != nil || !ok {
		t.Fatalf("put node %q = (%v, %v)", node, ok, err)
	}
	return rev
}

func deleteNodeAtomically(ctx context.Context, root store.Store, node string) error {
	nKey, err := (keyspace.Key{Family: keyspace.FamilyNode, Node: node}).Encode()
	if err != nil {
		return err
	}
	hKey, err := (keyspace.Key{Family: keyspace.FamilyNodeHealth, Node: node}).Encode()
	if err != nil {
		return err
	}
	for {
		kv, _, err := root.Get(ctx, nKey, 0)
		if err != nil {
			return err
		}
		ok, _, err := root.Txn(ctx,
			[]store.Cmp{{Key: nKey, Op: store.CmpEqual, ModRev: kv.ModRev}},
			[]store.Op{
				{Type: store.OpDelete, Key: nKey},
				{Type: store.OpDelete, Key: hKey},
			},
		)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
	}
}

type countingTxnStore struct {
	store.Store
	txns atomic.Int64
}

func (c *countingTxnStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	c.txns.Add(1)
	return c.Store.Txn(ctx, cmps, ops)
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

type failGetStore struct {
	store.Store
	err error
}

func (f *failGetStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	return store.KV{}, 0, f.err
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

func TestRegistry(t *testing.T) {
	checkHealthRegistryCore(t, func(*testing.T) store.Store {
		return memstore.New()
	})
}

func checkHealthRegistryCore(t *testing.T, newRoot func(t *testing.T) store.Store) {
	t.Helper()

	t.Run("GetAbsentAndAllMutations", func(t *testing.T) {
		ctx := t.Context()
		root := newRoot(t)
		reg := nodehealth.NewRegistry(root)
		nodeModRev := putNodeRecord(t, ctx, root, "n1")

		rec, ok, err := reg.Get(ctx, "n1")
		if err != nil || ok || rec.Node != "n1" || !rec.IsEmpty() || rec.ModRev != 0 {
			t.Fatalf("Get(absent) = (%+v, %v, %v), want empty Record{Node:n1}, false, nil", rec, ok, err)
		}

		// SetCordon
		rec, out, err := reg.SetCordon(ctx, rec, "maintenance", 1000)
		if err != nil || out != nodehealth.Committed || rec.Cordon == nil || rec.Cordon.Reason != "maintenance" || rec.Cordon.Since != 1000 || rec.ModRev == 0 {
			t.Fatalf("SetCordon = (%+v, %v, %v)", rec, out, err)
		}
		// Verify /sys/nodes/n1 ModRev was NOT modified.
		nKV, _, err := root.Get(ctx, keyspace.NodesPrefix+"n1", 0)
		if err != nil || nKV.ModRev != nodeModRev {
			t.Fatalf("/sys/nodes/n1 ModRev changed: got %d err %v, want %d", nKV.ModRev, err, nodeModRev)
		}

		// SetDeviceHealth
		rec, out, err = reg.SetDeviceHealth(ctx, rec, "nvidia.com/gpu=0", nodehealth.StateHealthy, "", 2000)
		if err != nil || out != nodehealth.Committed || rec.Devices["nvidia.com/gpu=0"] != (nodehealth.Entry{State: nodehealth.StateHealthy, Since: 2000}) {
			t.Fatalf("SetDeviceHealth = (%+v, %v, %v)", rec, out, err)
		}
		if rec.Cordon == nil || rec.Cordon.Reason != "maintenance" || rec.Cordon.Since != 1000 {
			t.Fatalf("SetDeviceHealth altered Cordon: %+v", rec.Cordon)
		}

		// SetLinkHealth
		rec, out, err = reg.SetLinkHealth(ctx, rec, "nvlink/gpu0-link3", nodehealth.StateDegraded, "crc-burst", 3000)
		if err != nil || out != nodehealth.Committed || rec.Links["nvlink/gpu0-link3"] != (nodehealth.Entry{State: nodehealth.StateDegraded, Reason: "crc-burst", Since: 3000}) {
			t.Fatalf("SetLinkHealth = (%+v, %v, %v)", rec, out, err)
		}

		// Get reflects full record
		got, ok, err := reg.Get(ctx, "n1")
		if err != nil || !ok || got.ModRev != rec.ModRev || got.Cordon == nil || len(got.Devices) != 1 || len(got.Links) != 1 {
			t.Fatalf("Get = (%+v, %v, %v), want %+v", got, ok, err, rec)
		}

		// ApplyPatch atomic multi-section transition preserving unchanged Since
		sameCordon := "maintenance"
		rec, out, err = reg.ApplyPatch(ctx, rec, nodehealth.Patch{
			SetCordon: &sameCordon,
			SetDevices: map[string]nodehealth.EntryInput{
				"nvidia.com/gpu=0": {State: nodehealth.StateHealthy, Reason: ""},
				"nvidia.com/gpu=1": {State: nodehealth.StateFailed, Reason: "xid-79"},
			},
			SetLinks: map[string]nodehealth.EntryInput{
				"nic/eth0": {State: nodehealth.StateFailed, Reason: "link-down"},
			},
			DeleteLinks: []string{"nvlink/gpu0-link3"},
		}, 4000)
		if err != nil || out != nodehealth.Committed {
			t.Fatalf("ApplyPatch = (%+v, %v, %v)", rec, out, err)
		}
		if rec.Cordon.Since != 1000 {
			t.Fatalf("unchanged cordon Since bumped to %d, want 1000", rec.Cordon.Since)
		}
		if rec.Devices["nvidia.com/gpu=0"].Since != 2000 {
			t.Fatalf("unchanged device Since bumped to %d, want 2000", rec.Devices["nvidia.com/gpu=0"].Since)
		}
		if rec.Devices["nvidia.com/gpu=1"] != (nodehealth.Entry{State: nodehealth.StateFailed, Reason: "xid-79", Since: 4000}) {
			t.Fatalf("new device = %+v", rec.Devices["nvidia.com/gpu=1"])
		}
		if _, exists := rec.Links["nvlink/gpu0-link3"]; exists {
			t.Fatalf("deleted link still present")
		}
		if rec.Links["nic/eth0"] != (nodehealth.Entry{State: nodehealth.StateFailed, Reason: "link-down", Since: 4000}) {
			t.Fatalf("new link = %+v", rec.Links["nic/eth0"])
		}

		// DeleteDeviceHealth & DeleteLinkHealth & ClearCordon until empty -> auto-delete
		rec, out, err = reg.DeleteDeviceHealth(ctx, rec, "nvidia.com/gpu=0")
		if err != nil || out != nodehealth.Committed || len(rec.Devices) != 1 {
			t.Fatalf("DeleteDeviceHealth(0) = (%+v, %v, %v)", rec, out, err)
		}
		rec, out, err = reg.DeleteDeviceHealth(ctx, rec, "nvidia.com/gpu=1")
		if err != nil || out != nodehealth.Committed || len(rec.Devices) != 0 {
			t.Fatalf("DeleteDeviceHealth(1) = (%+v, %v, %v)", rec, out, err)
		}
		rec, out, err = reg.DeleteLinkHealth(ctx, rec, "nic/eth0")
		if err != nil || out != nodehealth.Committed || len(rec.Links) != 0 {
			t.Fatalf("DeleteLinkHealth = (%+v, %v, %v)", rec, out, err)
		}
		// Still non-empty (cordon remains), so key still exists.
		if _, ok, err := reg.Get(ctx, "n1"); err != nil || !ok {
			t.Fatalf("expected key to remain while cordon set: ok=%v err=%v", ok, err)
		}

		// ClearCordon makes record empty -> automatic OpDelete.
		rec, out, err = reg.ClearCordon(ctx, rec)
		if err != nil || out != nodehealth.Committed || !rec.IsEmpty() || rec.ModRev != 0 || rec.Node != "n1" {
			t.Fatalf("ClearCordon(last) = (%+v, %v, %v)", rec, out, err)
		}
		got, ok, err = reg.Get(ctx, "n1")
		if err != nil || ok || !got.IsEmpty() {
			t.Fatalf("Get after auto-delete = (%+v, %v, %v), want absent", got, ok, err)
		}
		if _, _, err := root.Get(ctx, keyspace.NodeHealthPrefix+"n1", 0); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("raw store.Get after auto-delete = %v, want ErrNotFound", err)
		}
	})

	t.Run("UnchangedIssuesNoTxn", func(t *testing.T) {
		ctx := t.Context()
		raw := newRoot(t)
		counted := &countingTxnStore{Store: raw}
		reg := nodehealth.NewRegistry(counted)
		putNodeRecord(t, ctx, raw, "n1")

		emptyRec := nodehealth.Record{Node: "n1"}
		revBefore, err := raw.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}
		txnsBefore := counted.txns.Load()

		// ClearCordon / DeleteDeviceHealth / DeleteLinkHealth / empty ApplyPatch on empty record -> Unchanged, no Txn.
		if got, out, err := reg.ClearCordon(ctx, emptyRec); err != nil || out != nodehealth.Unchanged || !got.IsEmpty() {
			t.Fatalf("ClearCordon(empty) = (%+v, %v, %v), want Unchanged", got, out, err)
		}
		if got, out, err := reg.DeleteDeviceHealth(ctx, emptyRec, "nvidia.com/gpu=0"); err != nil || out != nodehealth.Unchanged || !got.IsEmpty() {
			t.Fatalf("DeleteDeviceHealth(absent) = (%+v, %v, %v), want Unchanged", got, out, err)
		}
		if got, out, err := reg.DeleteLinkHealth(ctx, emptyRec, "nic/eth0"); err != nil || out != nodehealth.Unchanged || !got.IsEmpty() {
			t.Fatalf("DeleteLinkHealth(absent) = (%+v, %v, %v), want Unchanged", got, out, err)
		}
		if got, out, err := reg.ApplyPatch(ctx, emptyRec, nodehealth.Patch{}, 100); err != nil || out != nodehealth.Unchanged || !got.IsEmpty() {
			t.Fatalf("ApplyPatch(noop) = (%+v, %v, %v), want Unchanged", got, out, err)
		}
		if counted.txns.Load() != txnsBefore {
			t.Fatalf("Unchanged on empty issued %d Txns, want 0", counted.txns.Load()-txnsBefore)
		}
		if revAfter, err := raw.CurrentRev(ctx); err != nil || revAfter != revBefore {
			t.Fatalf("store rev changed on Unchanged: %d -> %d", revBefore, revAfter)
		}

		// Populate all sections.
		cordonReason := "maint"
		rec, out, err := reg.ApplyPatch(ctx, emptyRec, nodehealth.Patch{
			SetCordon:  &cordonReason,
			SetDevices: map[string]nodehealth.EntryInput{"nvidia.com/gpu=0": {State: nodehealth.StateDegraded, Reason: "ecc"}},
			SetLinks:   map[string]nodehealth.EntryInput{"nic/eth0": {State: nodehealth.StateHealthy}},
		}, 1000)
		if err != nil || out != nodehealth.Committed {
			t.Fatalf("seed ApplyPatch = (%+v, %v, %v)", rec, out, err)
		}

		revBefore, err = raw.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}
		txnsBefore = counted.txns.Load()

		// Re-setting semantically identical values with a newer wall clock must return Unchanged, keep old Since, and issue 0 Txns.
		if got, out, err := reg.SetCordon(ctx, rec, "maint", 9999); err != nil || out != nodehealth.Unchanged || got.Cordon.Since != 1000 || got.ModRev != rec.ModRev {
			t.Fatalf("SetCordon(same) = (%+v, %v, %v), want Unchanged with Since=1000", got, out, err)
		}
		if got, out, err := reg.SetDeviceHealth(ctx, rec, "nvidia.com/gpu=0", nodehealth.StateDegraded, "ecc", 9999); err != nil || out != nodehealth.Unchanged || got.Devices["nvidia.com/gpu=0"].Since != 1000 {
			t.Fatalf("SetDeviceHealth(same) = (%+v, %v, %v), want Unchanged with Since=1000", got, out, err)
		}
		if got, out, err := reg.SetLinkHealth(ctx, rec, "nic/eth0", nodehealth.StateHealthy, "", 9999); err != nil || out != nodehealth.Unchanged || got.Links["nic/eth0"].Since != 1000 {
			t.Fatalf("SetLinkHealth(same) = (%+v, %v, %v), want Unchanged with Since=1000", got, out, err)
		}
		if got, out, err := reg.DeleteDeviceHealth(ctx, rec, "nvidia.com/gpu=9"); err != nil || out != nodehealth.Unchanged {
			t.Fatalf("DeleteDeviceHealth(missing) = (%+v, %v, %v), want Unchanged", got, out, err)
		}
		if counted.txns.Load() != txnsBefore {
			t.Fatalf("Unchanged issued %d Txns, want 0", counted.txns.Load()-txnsBefore)
		}
		if revAfter, err := raw.CurrentRev(ctx); err != nil || revAfter != revBefore {
			t.Fatalf("store rev changed on Unchanged: %d -> %d", revBefore, revAfter)
		}
	})

	t.Run("StaleCurNoOpReturnsConflict", func(t *testing.T) {
		ctx := t.Context()
		raw := newRoot(t)
		counted := &countingTxnStore{Store: raw}
		reg := nodehealth.NewRegistry(counted)
		putNodeRecord(t, ctx, raw, "n1")

		cordoned, out, err := reg.SetCordon(ctx, nodehealth.Record{Node: "n1"}, "maint", 1000)
		if err != nil || out != nodehealth.Committed {
			t.Fatalf("seed SetCordon = (%v, %v)", out, err)
		}

		// Case 1: ClearCordon with zero ModRev while store holds a cordon must return Conflict.
		txnsBefore := counted.txns.Load()
		revBefore, err := raw.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, out, err := reg.ClearCordon(ctx, nodehealth.Record{Node: "n1"}); err != nil || out != nodehealth.Conflict {
			t.Fatalf("ClearCordon(zero ModRev while cordoned) = (%v, %v), want (Conflict, nil)", out, err)
		}
		if counted.txns.Load() != txnsBefore {
			t.Fatalf("stale ClearCordon issued %d Txns, want 0", counted.txns.Load()-txnsBefore)
		}
		if revAfter, err := raw.CurrentRev(ctx); err != nil || revAfter != revBefore {
			t.Fatalf("store rev changed on stale ClearCordon: %d -> %d", revBefore, revAfter)
		}

		// Case 2: Concurrent modification to another section bumps ModRev; stale SetCordon no-op must return Conflict.
		withDev, out, err := reg.SetDeviceHealth(ctx, cordoned, "nvidia.com/gpu=0", nodehealth.StateDegraded, "ecc", 2000)
		if err != nil || out != nodehealth.Committed {
			t.Fatalf("SetDeviceHealth = (%v, %v)", out, err)
		}
		txnsBefore = counted.txns.Load()
		if _, out, err := reg.SetCordon(ctx, cordoned, "maint", 2500); err != nil || out != nodehealth.Conflict {
			t.Fatalf("SetCordon(stale ModRev, same cordon) = (%v, %v), want (Conflict, nil)", out, err)
		}
		if counted.txns.Load() != txnsBefore {
			t.Fatalf("stale SetCordon issued %d Txns, want 0", counted.txns.Load()-txnsBefore)
		}

		// Case 3: Cordon cleared and record auto-deleted; stale SetCordon with old cordoned record must return Conflict.
		cleared, out, err := reg.DeleteDeviceHealth(ctx, withDev, "nvidia.com/gpu=0")
		if err != nil || out != nodehealth.Committed {
			t.Fatalf("DeleteDeviceHealth = (%v, %v)", out, err)
		}
		if _, out, err := reg.ClearCordon(ctx, cleared); err != nil || out != nodehealth.Committed {
			t.Fatalf("ClearCordon = (%v, %v)", out, err)
		}
		txnsBefore = counted.txns.Load()
		revBefore, err = raw.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, out, err := reg.SetCordon(ctx, cordoned, "maint", 3000); err != nil || out != nodehealth.Conflict {
			t.Fatalf("SetCordon(stale after clear) = (%v, %v), want (Conflict, nil)", out, err)
		}
		if counted.txns.Load() != txnsBefore {
			t.Fatalf("stale SetCordon after clear issued %d Txns, want 0", counted.txns.Load()-txnsBefore)
		}
		if revAfter, err := raw.CurrentRev(ctx); err != nil || revAfter != revBefore {
			t.Fatalf("store rev changed on stale SetCordon after clear: %d -> %d", revBefore, revAfter)
		}
		if _, ok, err := reg.Get(ctx, "n1"); err != nil || ok {
			t.Fatalf("expected record still absent after Conflict, ok=%v err=%v", ok, err)
		}

		// Case 4: Non-empty cur with ModRev 0 while store key is absent must return Conflict without issuing a Txn.
		decodedZeroRev, err := nodehealth.DecodeRecord("n1", []byte(`{"$lkal":"0.1","cordon":{"reason":"maint","since":1000}}`), 0)
		if err != nil {
			t.Fatalf("DecodeRecord(modRev=0): %v", err)
		}
		zeroRevCases := []struct {
			name string
			call func() (nodehealth.Record, nodehealth.Outcome, error)
		}{
			{
				name: "SetCordon",
				call: func() (nodehealth.Record, nodehealth.Outcome, error) {
					cur := nodehealth.Record{Node: "n1", Cordon: &nodehealth.Cordon{Reason: "maint", Since: 1000}}
					return reg.SetCordon(ctx, cur, "maint", 4000)
				},
			},
			{
				name: "SetDeviceHealth",
				call: func() (nodehealth.Record, nodehealth.Outcome, error) {
					cur := nodehealth.Record{
						Node:    "n1",
						Devices: map[string]nodehealth.Entry{"nvidia.com/gpu=0": {State: nodehealth.StateDegraded, Reason: "ecc", Since: 1000}},
					}
					return reg.SetDeviceHealth(ctx, cur, "nvidia.com/gpu=0", nodehealth.StateDegraded, "ecc", 4000)
				},
			},
			{
				name: "SetLinkHealth",
				call: func() (nodehealth.Record, nodehealth.Outcome, error) {
					cur := nodehealth.Record{
						Node:  "n1",
						Links: map[string]nodehealth.Entry{"nic/eth0": {State: nodehealth.StateHealthy, Since: 1000}},
					}
					return reg.SetLinkHealth(ctx, cur, "nic/eth0", nodehealth.StateHealthy, "", 4000)
				},
			},
			{
				name: "ApplyPatchNoOpDecodedZeroRev",
				call: func() (nodehealth.Record, nodehealth.Outcome, error) {
					return reg.ApplyPatch(ctx, decodedZeroRev, nodehealth.Patch{}, 4000)
				},
			},
		}
		for _, tc := range zeroRevCases {
			txnsBefore = counted.txns.Load()
			got, out, err := tc.call()
			if err != nil || out != nodehealth.Conflict || got.Node != "" || got.ModRev != 0 || !got.IsEmpty() {
				t.Fatalf("%s(non-empty ModRev=0 while absent) = (%+v, %v, %v), want (zero, Conflict, nil)", tc.name, got, out, err)
			}
			if counted.txns.Load() != txnsBefore {
				t.Fatalf("%s(non-empty ModRev=0 while absent) issued %d Txns, want 0", tc.name, counted.txns.Load()-txnsBefore)
			}
		}
		if revAfter, err := raw.CurrentRev(ctx); err != nil || revAfter != revBefore {
			t.Fatalf("store rev changed on non-empty ModRev=0 no-op: %d -> %d", revBefore, revAfter)
		}
		if _, ok, err := reg.Get(ctx, "n1"); err != nil || ok {
			t.Fatalf("expected record still absent after ModRev=0 Conflict, ok=%v err=%v", ok, err)
		}

		// Current empty cur returns Unchanged without advancing store rev.
		emptyCur, ok, err := reg.Get(ctx, "n1")
		if err != nil || ok {
			t.Fatalf("Get(absent) = (%+v, %v, %v)", emptyCur, ok, err)
		}
		if _, out, err := reg.ClearCordon(ctx, emptyCur); err != nil || out != nodehealth.Unchanged {
			t.Fatalf("ClearCordon(current absent) = (%v, %v), want (Unchanged, nil)", out, err)
		}
		if revAfter, err := raw.CurrentRev(ctx); err != nil || revAfter != revBefore {
			t.Fatalf("store rev changed on true Unchanged: %d -> %d", revBefore, revAfter)
		}
	})

	t.Run("UnregisteredNodeRefusedAndNothingWritten", func(t *testing.T) {
		ctx := t.Context()
		root := newRoot(t)
		reg := nodehealth.NewRegistry(root)
		revBefore, err := root.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}

		empty := nodehealth.Record{Node: "ghost"}
		if _, _, err := reg.SetCordon(ctx, empty, "maint", 1000); !errors.Is(err, nodehealth.ErrNodeNotRegistered) {
			t.Fatalf("SetCordon(unregistered) = %v, want ErrNodeNotRegistered", err)
		}
		if _, _, err := reg.SetDeviceHealth(ctx, empty, "nvidia.com/gpu=0", nodehealth.StateFailed, "xid", 1000); !errors.Is(err, nodehealth.ErrNodeNotRegistered) {
			t.Fatalf("SetDeviceHealth(unregistered) = %v, want ErrNodeNotRegistered", err)
		}
		if _, _, err := reg.SetLinkHealth(ctx, empty, "nic/eth0", nodehealth.StateFailed, "down", 1000); !errors.Is(err, nodehealth.ErrNodeNotRegistered) {
			t.Fatalf("SetLinkHealth(unregistered) = %v, want ErrNodeNotRegistered", err)
		}
		if revAfter, err := root.CurrentRev(ctx); err != nil || revAfter != revBefore {
			t.Fatalf("store rev changed on unregistered node: %d -> %d", revBefore, revAfter)
		}
		if _, _, err := root.Get(ctx, keyspace.NodeHealthPrefix+"ghost", 0); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("orphan health key written for unregistered node: err=%v", err)
		}
	})

	t.Run("ConcurrentWritersConflictAndRetryConverges", func(t *testing.T) {
		ctx := t.Context()
		root := newRoot(t)
		reg := nodehealth.NewRegistry(root)
		putNodeRecord(t, ctx, root, "n1")

		base, _, err := reg.Get(ctx, "n1")
		if err != nil {
			t.Fatal(err)
		}

		start := make(chan struct{})
		var outC, outD nodehealth.Outcome
		var errC, errD error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, outC, errC = reg.SetCordon(ctx, base, "ops-drain", 1000)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, outD, errD = reg.SetDeviceHealth(ctx, base, "nvidia.com/gpu=0", nodehealth.StateFailed, "xid-79", 2000)
		}()
		close(start)
		wg.Wait()

		if errC != nil || errD != nil {
			t.Fatalf("concurrent errors: cordon=%v device=%v", errC, errD)
		}
		if !((outC == nodehealth.Committed && outD == nodehealth.Conflict) || (outD == nodehealth.Committed && outC == nodehealth.Conflict)) {
			t.Fatalf("concurrent outcomes = (cordon=%v, device=%v), want one Committed and one Conflict", outC, outD)
		}

		// Retry the loser on the freshly read record; both sections must converge without clobbering.
		latest, ok, err := reg.Get(ctx, "n1")
		if err != nil || !ok {
			t.Fatalf("Get after race = (%+v, %v, %v)", latest, ok, err)
		}
		if outC == nodehealth.Conflict {
			_, out, err := reg.SetCordon(ctx, latest, "ops-drain", 1000)
			if err != nil || out != nodehealth.Committed {
				t.Fatalf("retry SetCordon = (%v, %v), want Committed", out, err)
			}
		} else {
			_, out, err := reg.SetDeviceHealth(ctx, latest, "nvidia.com/gpu=0", nodehealth.StateFailed, "xid-79", 2000)
			if err != nil || out != nodehealth.Committed {
				t.Fatalf("retry SetDeviceHealth = (%v, %v), want Committed", out, err)
			}
		}

		final, ok, err := reg.Get(ctx, "n1")
		if err != nil || !ok {
			t.Fatalf("final Get = (%+v, %v, %v)", final, ok, err)
		}
		if final.Cordon == nil || final.Cordon.Reason != "ops-drain" || final.Devices["nvidia.com/gpu=0"].State != nodehealth.StateFailed {
			t.Fatalf("final record did not preserve both sections: %+v", final)
		}
	})

	t.Run("ListAndListAtPagingSnapshotAndDelete", func(t *testing.T) {
		ctx := t.Context()
		root := newRoot(t)
		reg := nodehealth.NewRegistry(root)

		base, err := root.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}
		recs, rev, err := reg.List(ctx)
		if err != nil || len(recs) != 0 || rev != base {
			t.Fatalf("List(0) = (%+v, %d, %v), want ([], %d, nil)", recs, rev, err, base)
		}

		const total = 140
		for i := total - 1; i >= 0; i-- {
			name := fmt.Sprintf("n-%03d", i)
			putNodeRecord(t, ctx, root, name)
			_, out, err := reg.SetCordon(ctx, nodehealth.Record{Node: name}, "maint", int64(1000+i))
			if err != nil || out != nodehealth.Committed {
				t.Fatalf("SetCordon(%s) = (%v, %v)", name, out, err)
			}
		}
		snapRev, err := root.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}

		// Mutate after snapRev: delete n-000, add n-999.
		if err := reg.Delete(ctx, "n-000"); err != nil {
			t.Fatalf("Delete(n-000): %v", err)
		}
		// Delete is idempotent on absent node (and works even for unregistered node).
		if err := reg.Delete(ctx, "n-000"); err != nil {
			t.Fatalf("Delete(absent): %v", err)
		}
		if err := reg.Delete(ctx, "never-registered"); err != nil {
			t.Fatalf("Delete(unregistered): %v", err)
		}
		putNodeRecord(t, ctx, root, "n-999")
		if _, out, err := reg.SetCordon(ctx, nodehealth.Record{Node: "n-999"}, "new", 5000); err != nil || out != nodehealth.Committed {
			t.Fatalf("SetCordon(n-999) = (%v, %v)", out, err)
		}

		// ListAt(snapRev) reads the exact historical snapshot across >2 pages.
		atRecs, err := reg.ListAt(ctx, snapRev)
		if err != nil {
			t.Fatalf("ListAt(%d): %v", snapRev, err)
		}
		if len(atRecs) != total {
			t.Fatalf("ListAt len = %d, want %d", len(atRecs), total)
		}
		for i := range total {
			want := fmt.Sprintf("n-%03d", i)
			if atRecs[i].Node != want {
				t.Fatalf("ListAt[%d].Node = %q, want %q", i, atRecs[i].Node, want)
			}
		}

		// Current List reflects the post-snapshot state.
		curRecs, curRev, err := reg.List(ctx)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(curRecs) != total || curRev <= snapRev || curRecs[0].Node != "n-001" || curRecs[len(curRecs)-1].Node != "n-999" {
			t.Fatalf("List after mutation = (len=%d rev=%d first=%s last=%s)", len(curRecs), curRev, curRecs[0].Node, curRecs[len(curRecs)-1].Node)
		}
	})
}

func TestRegistryMemStoreEdgeCases(t *testing.T) {
	t.Run("ValidationBeforeStore", func(t *testing.T) {
		ctx := t.Context()
		reg := nodehealth.NewRegistry(&failTxnStore{Store: &noStoreCall{t: t}, err: errors.New("should not touch store")})

		for _, badNode := range []string{"", "BAD", "a/b", "-a", strings.Repeat("a", 254)} {
			if _, _, err := reg.Get(ctx, badNode); !errors.Is(err, nodehealth.ErrInvalidInput) {
				t.Errorf("Get(%q) = %v, want ErrInvalidInput", badNode, err)
			}
			if err := reg.Delete(ctx, badNode); !errors.Is(err, nodehealth.ErrInvalidInput) {
				t.Errorf("Delete(%q) = %v, want ErrInvalidInput", badNode, err)
			}
			if _, _, err := reg.SetCordon(ctx, nodehealth.Record{Node: badNode}, "ok", 0); !errors.Is(err, nodehealth.ErrInvalidInput) {
				t.Errorf("SetCordon(%q) = %v, want ErrInvalidInput", badNode, err)
			}
		}

		for _, badWall := range []int64{-1, int64(1) << 53} {
			if _, _, err := reg.SetCordon(ctx, nodehealth.Record{Node: "n1"}, "ok", badWall); !errors.Is(err, nodehealth.ErrInvalidTime) {
				t.Errorf("SetCordon(wall=%d) = %v, want ErrInvalidTime", badWall, err)
			}
			if _, _, err := reg.ApplyPatch(ctx, nodehealth.Record{Node: "n1"}, nodehealth.Patch{ClearCordon: true}, badWall); !errors.Is(err, nodehealth.ErrInvalidTime) {
				t.Errorf("ApplyPatch(wall=%d) = %v, want ErrInvalidTime", badWall, err)
			}
		}

		// Contradictory patches.
		r := "maint"
		if _, _, err := reg.ApplyPatch(ctx, nodehealth.Record{Node: "n1"}, nodehealth.Patch{SetCordon: &r, ClearCordon: true}, 0); !errors.Is(err, nodehealth.ErrInvalidInput) {
			t.Errorf("SetCordon+ClearCordon = %v, want ErrInvalidInput", err)
		}
		if _, _, err := reg.ApplyPatch(ctx, nodehealth.Record{Node: "n1"}, nodehealth.Patch{
			SetDevices:    map[string]nodehealth.EntryInput{"nvidia.com/gpu=0": {State: nodehealth.StateHealthy}},
			DeleteDevices: []string{"nvidia.com/gpu=0"},
		}, 0); !errors.Is(err, nodehealth.ErrInvalidInput) {
			t.Errorf("SetDevices+DeleteDevices overlap = %v, want ErrInvalidInput", err)
		}
		if _, _, err := reg.ApplyPatch(ctx, nodehealth.Record{Node: "n1"}, nodehealth.Patch{
			SetLinks:    map[string]nodehealth.EntryInput{"nic/eth0": {State: nodehealth.StateHealthy}},
			DeleteLinks: []string{"nic/eth0"},
		}, 0); !errors.Is(err, nodehealth.ErrInvalidInput) {
			t.Errorf("SetLinks+DeleteLinks overlap = %v, want ErrInvalidInput", err)
		}

		// Invalid IDs, states, and reasons.
		if _, _, err := reg.SetDeviceHealth(ctx, nodehealth.Record{Node: "n1"}, "bad-dev", nodehealth.StateHealthy, "", 0); !errors.Is(err, nodehealth.ErrInvalidInput) {
			t.Errorf("bad device ID = %v, want ErrInvalidInput", err)
		}
		if _, _, err := reg.DeleteDeviceHealth(ctx, nodehealth.Record{Node: "n1"}, "bad-dev"); !errors.Is(err, nodehealth.ErrInvalidInput) {
			t.Errorf("DeleteDeviceHealth bad ID = %v, want ErrInvalidInput", err)
		}
		if _, _, err := reg.SetLinkHealth(ctx, nodehealth.Record{Node: "n1"}, "BAD/eth0", nodehealth.StateHealthy, "", 0); !errors.Is(err, nodehealth.ErrInvalidInput) {
			t.Errorf("bad link ID = %v, want ErrInvalidInput", err)
		}
		if _, _, err := reg.DeleteLinkHealth(ctx, nodehealth.Record{Node: "n1"}, "BAD/eth0"); !errors.Is(err, nodehealth.ErrInvalidInput) {
			t.Errorf("DeleteLinkHealth bad ID = %v, want ErrInvalidInput", err)
		}
		if _, _, err := reg.SetDeviceHealth(ctx, nodehealth.Record{Node: "n1"}, "nvidia.com/gpu=0", nodehealth.State("unknown"), "", 0); !errors.Is(err, nodehealth.ErrInvalidInput) {
			t.Errorf("unknown state = %v, want ErrInvalidInput", err)
		}
		if _, _, err := reg.SetCordon(ctx, nodehealth.Record{Node: "n1"}, "   ", 0); !errors.Is(err, nodehealth.ErrInvalidInput) {
			t.Errorf("whitespace reason = %v, want ErrInvalidInput", err)
		}

		// Exceeding per-area budgets fails before store access even when total would be under MaxRecordBytes.
		devs := make(map[string]nodehealth.EntryInput, 140)
		longReason := strings.Repeat("r", 220)
		for i := range 140 {
			devs[fmt.Sprintf("vendor.example.com/gpu=%03d-%s", i, strings.Repeat("d", 50))] = nodehealth.EntryInput{
				State:  nodehealth.StateDegraded,
				Reason: longReason,
			}
		}
		if _, _, err := reg.ApplyPatch(ctx, nodehealth.Record{Node: "n1"}, nodehealth.Patch{SetDevices: devs}, 0); !errors.Is(err, nodehealth.ErrRecordTooLarge) {
			t.Errorf("oversize devices ApplyPatch = %v, want ErrRecordTooLarge", err)
		}
		links := make(map[string]nodehealth.EntryInput, 140)
		for i := range 140 {
			links[fmt.Sprintf("nvlink/link-%03d-%s", i, strings.Repeat("l", 50))] = nodehealth.EntryInput{
				State:  nodehealth.StateDegraded,
				Reason: longReason,
			}
		}
		if _, _, err := reg.ApplyPatch(ctx, nodehealth.Record{Node: "n1"}, nodehealth.Patch{SetLinks: links}, 0); !errors.Is(err, nodehealth.ErrRecordTooLarge) {
			t.Errorf("oversize links ApplyPatch = %v, want ErrRecordTooLarge", err)
		}
	})

	t.Run("RaceHealthWriteAgainstNodeDeleteLeavesNoOrphan", func(t *testing.T) {
		ctx := t.Context()

		// Order 1: health write linearizes BEFORE atomic node+health delete -> delete removes both.
		t.Run("HealthWriteFirst", func(t *testing.T) {
			root := memstore.New()
			reg := nodehealth.NewRegistry(root)
			putNodeRecord(t, ctx, root, "n1")

			var fired bool
			hooked := &hookTxnStore{
				Store: root,
				onTxn: func(_ []store.Cmp, ops []store.Op) {
					if fired {
						return
					}
					for _, op := range ops {
						if op.Type == store.OpDelete && op.Key == keyspace.NodesPrefix+"n1" {
							fired = true
							if _, out, err := reg.SetCordon(ctx, nodehealth.Record{Node: "n1"}, "maint", 1000); err != nil || out != nodehealth.Committed {
								t.Errorf("interleaved SetCordon = (%v, %v)", out, err)
							}
							return
						}
					}
				},
			}
			if err := deleteNodeAtomically(ctx, hooked, "n1"); err != nil {
				t.Fatalf("deleteNodeAtomically: %v", err)
			}
			if !fired {
				t.Fatal("expected hook to fire")
			}
			if _, _, err := root.Get(ctx, keyspace.NodeHealthPrefix+"n1", 0); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("orphan health key remained after delete: err=%v", err)
			}
			if _, _, err := root.Get(ctx, keyspace.NodesPrefix+"n1", 0); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("node key remained after delete: err=%v", err)
			}
		})

		// Order 2: atomic node+health delete linearizes BEFORE health write -> health write fails with ErrNodeNotRegistered, no orphan.
		t.Run("NodeDeleteFirst", func(t *testing.T) {
			root := memstore.New()
			putNodeRecord(t, ctx, root, "n1")

			var fired bool
			hooked := &hookTxnStore{
				Store: root,
				onTxn: func(_ []store.Cmp, ops []store.Op) {
					if fired {
						return
					}
					for _, op := range ops {
						if op.Type == store.OpPut && op.Key == keyspace.NodeHealthPrefix+"n1" {
							fired = true
							if err := deleteNodeAtomically(ctx, root, "n1"); err != nil {
								t.Errorf("interleaved deleteNodeAtomically: %v", err)
							}
							return
						}
					}
				},
			}
			_, _, err := nodehealth.NewRegistry(hooked).SetCordon(ctx, nodehealth.Record{Node: "n1"}, "maint", 1000)
			if !errors.Is(err, nodehealth.ErrNodeNotRegistered) {
				t.Fatalf("SetCordon after interleaved node delete = %v, want ErrNodeNotRegistered", err)
			}
			if !fired {
				t.Fatal("expected hook to fire")
			}
			if _, _, err := root.Get(ctx, keyspace.NodeHealthPrefix+"n1", 0); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("orphan health key remained: err=%v", err)
			}
		})
	})

	t.Run("ListAtSnapshotConsistencyAcrossPages", func(t *testing.T) {
		ctx := t.Context()
		root := memstore.New()
		reg := nodehealth.NewRegistry(root)
		const total = 70
		for i := range total {
			name := fmt.Sprintf("n-%03d", i)
			putNodeRecord(t, ctx, root, name)
			if _, out, err := reg.SetCordon(ctx, nodehealth.Record{Node: name}, "m", 1000); err != nil || out != nodehealth.Committed {
				t.Fatalf("SetCordon(%s) = (%v, %v)", name, out, err)
			}
		}
		snapRev, err := root.CurrentRev(ctx)
		if err != nil {
			t.Fatal(err)
		}

		var fired bool
		hooked := &hookRangeStore{
			Store: root,
			onRange: func(prefix string, atRev store.Rev, _ int, _ string, _ []store.KV, _ store.Rev, next string) {
				if atRev != snapRev {
					t.Errorf("Range atRev = %d, want %d", atRev, snapRev)
				}
				if fired || prefix != keyspace.NodeHealthPrefix || next == "" {
					return
				}
				fired = true
				if err := reg.Delete(ctx, "n-000"); err != nil {
					t.Errorf("concurrent Delete: %v", err)
				}
				putNodeRecord(t, ctx, root, "zz-new")
				if _, _, err := reg.SetCordon(ctx, nodehealth.Record{Node: "zz-new"}, "m", 2000); err != nil {
					t.Errorf("concurrent SetCordon: %v", err)
				}
			},
		}

		recs, err := nodehealth.NewRegistry(hooked).ListAt(ctx, snapRev)
		if err != nil {
			t.Fatalf("ListAt: %v", err)
		}
		if !fired || len(recs) != total || recs[0].Node != "n-000" || recs[len(recs)-1].Node != "n-069" {
			t.Fatalf("fired=%v len=%d first=%s last=%s", fired, len(recs), recs[0].Node, recs[len(recs)-1].Node)
		}
	})

	t.Run("CorruptValueAndForeignKeyFailClosed", func(t *testing.T) {
		ctx := t.Context()

		t.Run("CorruptValue", func(t *testing.T) {
			root := memstore.New()
			reg := nodehealth.NewRegistry(root)
			if ok, rev, err := root.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: keyspace.NodeHealthPrefix + "bad", Value: []byte("not-json")}}); err != nil || !ok {
				t.Fatal(ok, rev, err)
			}
			rev, err := root.CurrentRev(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := reg.Get(ctx, "bad"); !errors.Is(err, nodehealth.ErrCorruptRecord) {
				t.Fatalf("Get(corrupt) = %v, want ErrCorruptRecord", err)
			}
			if _, _, err := reg.List(ctx); !errors.Is(err, nodehealth.ErrCorruptRecord) {
				t.Fatalf("List(corrupt) = %v, want ErrCorruptRecord", err)
			}
			if _, err := reg.ListAt(ctx, rev); !errors.Is(err, nodehealth.ErrCorruptRecord) {
				t.Fatalf("ListAt(corrupt) = %v, want ErrCorruptRecord", err)
			}
			// Admin Delete can still clean up a corrupt/orphan record.
			if err := reg.Delete(ctx, "bad"); err != nil {
				t.Fatalf("Delete(corrupt orphan) = %v, want nil", err)
			}
		})

		t.Run("ForeignKeyUnderPrefix", func(t *testing.T) {
			for _, badKey := range []string{keyspace.NodeHealthPrefix + "BAD", keyspace.NodeHealthPrefix + "a/b"} {
				root := memstore.New()
				reg := nodehealth.NewRegistry(root)
				val := []byte(`{"$lkal":"0.1","cordon":{"reason":"m","since":0}}`)
				if ok, _, err := root.Txn(ctx, nil, []store.Op{{Type: store.OpPut, Key: badKey, Value: val}}); err != nil || !ok {
					t.Fatal(ok, err)
				}
				rev, err := root.CurrentRev(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if _, _, err := reg.List(ctx); !errors.Is(err, nodehealth.ErrCorruptRecord) {
					t.Fatalf("List(%q) = %v, want ErrCorruptRecord", badKey, err)
				}
				if _, err := reg.ListAt(ctx, rev); !errors.Is(err, nodehealth.ErrCorruptRecord) {
					t.Fatalf("ListAt(%q) = %v, want ErrCorruptRecord", badKey, err)
				}
			}
		})
	})

	t.Run("DeleteRetriesOnCASFailureAndAutoDeleteConflict", func(t *testing.T) {
		ctx := t.Context()
		root := memstore.New()
		reg := nodehealth.NewRegistry(root)
		putNodeRecord(t, ctx, root, "n1")
		rec, out, err := reg.SetCordon(ctx, nodehealth.Record{Node: "n1"}, "m1", 1000)
		if err != nil || out != nodehealth.Committed {
			t.Fatal(out, err)
		}

		// Auto-delete conflict when record changed since read.
		if _, out, err := reg.SetCordon(ctx, rec, "m2", 2000); err != nil || out != nodehealth.Committed {
			t.Fatal(out, err)
		}
		if _, out, err := reg.ClearCordon(ctx, rec); err != nil || out != nodehealth.Conflict {
			t.Fatalf("ClearCordon(stale) = (%v, %v), want (Conflict, nil)", out, err)
		}

		// Admin Delete retries CAS on concurrent modification.
		latest, _, err := reg.Get(ctx, "n1")
		if err != nil {
			t.Fatal(err)
		}
		var attempts atomic.Int32
		hooked := &hookTxnStore{
			Store: root,
			onTxn: func(_ []store.Cmp, ops []store.Op) {
				if len(ops) == 1 && ops[0].Type == store.OpDelete && attempts.Add(1) == 1 {
					if _, out, err := reg.SetCordon(ctx, latest, "m3", 3000); err != nil || out != nodehealth.Committed {
						t.Errorf("concurrent SetCordon = (%v, %v)", out, err)
					}
				}
			},
		}
		if err := nodehealth.NewRegistry(hooked).Delete(ctx, "n1"); err != nil {
			t.Fatalf("Delete with CAS retry: %v", err)
		}
		if attempts.Load() != 2 {
			t.Fatalf("Delete attempts = %d, want 2", attempts.Load())
		}
	})

	t.Run("TxnErrorPropagated", func(t *testing.T) {
		ctx := t.Context()
		root := memstore.New()
		putNodeRecord(t, ctx, root, "n1")
		wantErr := errors.New("injected store error")
		failing := nodehealth.NewRegistry(&failTxnStore{Store: root, err: wantErr})

		if _, _, err := failing.SetCordon(ctx, nodehealth.Record{Node: "n1"}, "m", 1000); !errors.Is(err, wantErr) {
			t.Fatalf("SetCordon err = %v, want %v", err, wantErr)
		}

		failingGet := nodehealth.NewRegistry(&failGetStore{Store: root, err: wantErr})
		if _, _, err := failingGet.ClearCordon(ctx, nodehealth.Record{Node: "n1"}); !errors.Is(err, wantErr) {
			t.Fatalf("ClearCordon(noop) Get err = %v, want %v", err, wantErr)
		}
	})

	t.Run("FilledDevicesAndLinksStillAllowMaximalCordon", func(t *testing.T) {
		ctx := t.Context()
		root := memstore.New()
		reg := nodehealth.NewRegistry(root)
		putNodeRecord(t, ctx, root, "n1")

		rec, _, err := reg.Get(ctx, "n1")
		if err != nil {
			t.Fatal(err)
		}
		reason200 := strings.Repeat("r", 200)
		devCommitted := 0
		for i := range nodehealth.MaxDevices {
			id := fmt.Sprintf("nvidia.com/gpu=%03d", i)
			next, out, werr := reg.SetDeviceHealth(ctx, rec, id, nodehealth.StateDegraded, reason200, int64(1000+i))
			if errors.Is(werr, nodehealth.ErrRecordTooLarge) {
				break
			}
			if werr != nil || out != nodehealth.Committed {
				t.Fatalf("SetDeviceHealth(%d) = (%v, %v)", i, out, werr)
			}
			rec = next
			devCommitted++
		}
		if devCommitted == 0 {
			t.Fatal("expected at least one device write to commit")
		}

		linkCommitted := 0
		for i := range nodehealth.MaxLinks {
			id := fmt.Sprintf("nvlink/link-%03d", i)
			next, out, werr := reg.SetLinkHealth(ctx, rec, id, nodehealth.StateDegraded, reason200, int64(2000+i))
			if errors.Is(werr, nodehealth.ErrRecordTooLarge) {
				break
			}
			if werr != nil || out != nodehealth.Committed {
				t.Fatalf("SetLinkHealth(%d) = (%v, %v)", i, out, werr)
			}
			rec = next
			linkCommitted++
		}
		if linkCommitted == 0 {
			t.Fatal("expected at least one link write to commit even when devices are full")
		}

		maxReason := strings.Repeat(`"`, nodehealth.MaxReasonBytes)
		next, out, err := reg.SetCordon(ctx, rec, maxReason, (int64(1)<<53)-1)
		if err != nil || out != nodehealth.Committed {
			t.Fatalf("SetCordon after filling devices (%d) and links (%d) = (%v, %v), want (Committed, nil)", devCommitted, linkCommitted, out, err)
		}
		if next.Cordon == nil || next.Cordon.Reason != maxReason {
			t.Fatalf("committed cordon mismatch: %+v", next.Cordon)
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
	bumpHealthModRev := func(t *testing.T, root store.Store, node string) {
		t.Helper()
		key, err := (keyspace.Key{Family: keyspace.FamilyNodeHealth, Node: node}).Encode()
		if err != nil {
			t.Fatalf("health key: %v", err)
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

	seedHealth := func(t *testing.T, root store.Store, node string) {
		t.Helper()
		ctx := context.Background()
		putNodeRecord(t, ctx, root, node)
		reg := nodehealth.NewRegistry(root)
		if _, out, err := reg.SetCordon(ctx, nodehealth.Record{Node: node}, "maint", 1000); err != nil || out != nodehealth.Committed {
			t.Fatalf("seed SetCordon = (%v, %v)", out, err)
		}
	}

	t.Run("ContentionCancelAndIncreasingWaits", func(t *testing.T) {
		root := memstore.New()
		seedHealth(t, root, "n1")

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
				if len(ops) == 1 && ops[0].Type == store.OpDelete {
					bumpHealthModRev(t, root, "n1")
					if attempts.Add(1) >= 5 {
						cancel()
					}
				}
			},
		}

		reg := nodehealth.NewRegistryWithClockAndRand(hooked, clk, sim.NewDetRand(1))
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
		seedHealth(t, root, "n1")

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
				if len(ops) == 1 && ops[0].Type == store.OpDelete {
					bumpHealthModRev(t, root, "n1")
					if attempts.Add(1) >= 5 {
						cancel()
					}
				}
			},
		}

		reg := nodehealth.NewRegistryWithClock(hooked, clk)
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

		reg := nodehealth.NewRegistryWithClock(&noStoreCall{t: t}, sim.NewFakeClock(time.Time{}))
		if err := reg.Delete(ctx, "n1"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Delete(cancelled) = %v, want context.Canceled", err)
		}
	})

	t.Run("ContentionClearsAfterNAttempts", func(t *testing.T) {
		root := memstore.New()
		seedHealth(t, root, "n1")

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
				if len(ops) == 1 && ops[0].Type == store.OpDelete {
					if attempts.Add(1) <= failCount {
						bumpHealthModRev(t, root, "n1")
					}
				}
			},
		}

		reg := nodehealth.NewRegistryWithClockAndRand(hooked, clk, sim.NewDetRand(2))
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
		if _, ok, err := nodehealth.NewRegistry(root).Get(context.Background(), "n1"); err != nil || ok {
			t.Fatalf("Get after Delete = (ok=%v, err=%v), want (false, nil)", ok, err)
		}
	})
}
