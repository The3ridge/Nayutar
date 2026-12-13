package nodehealth

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"
	"time"

	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

const (
	listPage            = 64
	deleteBaseBackoff   = 5 * time.Millisecond
	deleteMaxBackoff    = 500 * time.Millisecond
	deleteMaxBackoffExp = 10
)

type Outcome uint8

const (
	Committed Outcome = iota + 1
	Conflict
	Unchanged
)

type Registry struct {
	root   store.Store
	clock  sim.Clock
	randMu sync.Mutex
	rand   sim.Rand
}

func NewRegistry(root store.Store) *Registry {
	return NewRegistryWithClockAndRand(root, nil, nil)
}

func NewRegistryWithClock(root store.Store, clock sim.Clock) *Registry {
	return NewRegistryWithClockAndRand(root, clock, nil)
}

func NewRegistryWithClockAndRand(root store.Store, clock sim.Clock, rnd sim.Rand) *Registry {
	if clock == nil {
		clock = sim.RealClock()
	}
	if rnd == nil {
		rnd = sim.CryptoRand()
	}
	return &Registry{root: root, clock: clock, rand: rnd}
}

func (r *Registry) deleteBackoff(attempt int) time.Duration {
	shift := min(max(attempt, 0), deleteMaxBackoffExp)
	upper := deleteBaseBackoff << shift
	if upper <= 0 || upper > deleteMaxBackoff {
		upper = deleteMaxBackoff
	}
	n := int64(upper)
	if n <= 1 {
		return upper
	}
	half := n / 2
	r.randMu.Lock()
	jitter := r.rand.Int64N(n - half)
	r.randMu.Unlock()
	return time.Duration(half + jitter)
}

func (r *Registry) waitBackoff(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.clock.After(d):
		return nil
	}
}

func cloneRecord(r Record) Record {
	out := Record{Node: r.Node, ModRev: r.ModRev}
	if r.Cordon != nil {
		c := *r.Cordon
		out.Cordon = &c
	}
	if len(r.Devices) > 0 {
		out.Devices = maps.Clone(r.Devices)
	}
	if len(r.Links) > 0 {
		out.Links = maps.Clone(r.Links)
	}
	return out
}

func (r *Registry) Get(ctx context.Context, node string) (Record, bool, error) {
	key, err := healthKey(node)
	if err != nil {
		return Record{}, false, err
	}
	kv, _, err := r.root.Get(ctx, key, 0)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Record{Node: node}, false, nil
		}
		return Record{}, false, err
	}
	rec, err := DecodeRecord(node, kv.Value, kv.ModRev)
	if err != nil {
		return Record{}, false, err
	}
	return rec, true, nil
}

func (r *Registry) List(ctx context.Context) ([]Record, store.Rev, error) {
	return r.listAt(ctx, 0)
}

func (r *Registry) ListAt(ctx context.Context, atRev store.Rev) ([]Record, error) {
	recs, _, err := r.listAt(ctx, atRev)
	return recs, err
}

func (r *Registry) listAt(ctx context.Context, atRev store.Rev) ([]Record, store.Rev, error) {
	var records []Record
	snapRev := atRev
	cont := ""
	for {
		kvs, rev, next, err := r.root.Range(ctx, keyspace.NodeHealthPrefix, snapRev, listPage, cont)
		if err != nil {
			return nil, 0, err
		}
		if snapRev == 0 {
			snapRev = rev
		}
		for _, kv := range kvs {
			parsed, err := keyspace.Parse(kv.Key)
			if err != nil || parsed.Family != keyspace.FamilyNodeHealth {
				return nil, 0, fmt.Errorf("%w: invalid registry key %q", ErrCorruptRecord, kv.Key)
			}
			rec, err := DecodeRecord(parsed.Node, kv.Value, kv.ModRev)
			if err != nil {
				return nil, 0, err
			}
			records = append(records, rec)
		}
		if next == "" {
			return records, snapRev, nil
		}
		cont = next
	}
}

func validatePatch(p Patch) error {
	if p.SetCordon != nil && p.ClearCordon {
		return fmt.Errorf("%w: patch cannot both set and clear cordon", ErrInvalidInput)
	}
	if p.SetCordon != nil {
		if err := ValidateReason(*p.SetCordon); err != nil {
			return err
		}
	}
	for id, in := range p.SetDevices {
		if err := ValidateDeviceID(id); err != nil {
			return err
		}
		if err := validateState(in.State); err != nil {
			return err
		}
		if in.Reason != "" {
			if err := ValidateReason(in.Reason); err != nil {
				return err
			}
		}
	}
	for _, id := range p.DeleteDevices {
		if err := ValidateDeviceID(id); err != nil {
			return err
		}
		if _, both := p.SetDevices[id]; both {
			return fmt.Errorf("%w: patch both sets and deletes device %q", ErrInvalidInput, id)
		}
	}
	for id, in := range p.SetLinks {
		if err := ValidateLinkID(id); err != nil {
			return err
		}
		if err := validateState(in.State); err != nil {
			return err
		}
		if in.Reason != "" {
			if err := ValidateReason(in.Reason); err != nil {
				return err
			}
		}
	}
	for _, id := range p.DeleteLinks {
		if err := ValidateLinkID(id); err != nil {
			return err
		}
		if _, both := p.SetLinks[id]; both {
			return fmt.Errorf("%w: patch both sets and deletes link %q", ErrInvalidInput, id)
		}
	}
	return nil
}

func (r *Registry) ApplyPatch(ctx context.Context, cur Record, p Patch, wall int64) (Record, Outcome, error) {
	if err := validateWall(wall); err != nil {
		return Record{}, 0, err
	}
	hKey, err := healthKey(cur.Node)
	if err != nil {
		return Record{}, 0, err
	}
	nKey, err := nodeKey(cur.Node)
	if err != nil {
		return Record{}, 0, err
	}
	if err := validatePatch(p); err != nil {
		return Record{}, 0, err
	}

	next := cloneRecord(cur)
	changed := false

	if p.ClearCordon {
		if next.Cordon != nil {
			next.Cordon = nil
			changed = true
		}
	} else if p.SetCordon != nil {
		if next.Cordon == nil || next.Cordon.Reason != *p.SetCordon {
			next.Cordon = &Cordon{Reason: *p.SetCordon, Since: wall}
			changed = true
		}
	}

	for _, id := range p.DeleteDevices {
		if _, exists := next.Devices[id]; exists {
			delete(next.Devices, id)
			changed = true
		}
	}
	for id, in := range p.SetDevices {
		prev, exists := next.Devices[id]
		if !exists || prev.State != in.State || prev.Reason != in.Reason {
			if next.Devices == nil {
				next.Devices = make(map[string]Entry, len(p.SetDevices))
			}
			next.Devices[id] = Entry{State: in.State, Reason: in.Reason, Since: wall}
			changed = true
		}
	}
	if len(next.Devices) == 0 {
		next.Devices = nil
	} else if len(next.Devices) > MaxDevices {
		return Record{}, 0, fmt.Errorf("%w: devices count %d exceeds %d", ErrInvalidInput, len(next.Devices), MaxDevices)
	}

	for _, id := range p.DeleteLinks {
		if _, exists := next.Links[id]; exists {
			delete(next.Links, id)
			changed = true
		}
	}
	for id, in := range p.SetLinks {
		prev, exists := next.Links[id]
		if !exists || prev.State != in.State || prev.Reason != in.Reason {
			if next.Links == nil {
				next.Links = make(map[string]Entry, len(p.SetLinks))
			}
			next.Links[id] = Entry{State: in.State, Reason: in.Reason, Since: wall}
			changed = true
		}
	}
	if len(next.Links) == 0 {
		next.Links = nil
	} else if len(next.Links) > MaxLinks {
		return Record{}, 0, fmt.Errorf("%w: links count %d exceeds %d", ErrInvalidInput, len(next.Links), MaxLinks)
	}

	if !changed {
		kv, _, err := r.root.Get(ctx, hKey, 0)
		var storeModRev store.Rev
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				return Record{}, 0, err
			}
		} else {
			storeModRev = kv.ModRev
		}
		if storeModRev != cur.ModRev || (storeModRev == 0 && !cur.IsEmpty()) {
			return Record{}, Conflict, nil
		}
		return cloneRecord(cur), Unchanged, nil
	}

	if next.IsEmpty() {
		ok, _, err := r.root.Txn(ctx,
			[]store.Cmp{{Key: hKey, Op: store.CmpEqual, ModRev: cur.ModRev}},
			[]store.Op{{Type: store.OpDelete, Key: hKey}},
		)
		if err != nil {
			return Record{}, 0, err
		}
		if !ok {
			return Record{}, Conflict, nil
		}
		return Record{Node: cur.Node}, Committed, nil
	}

	val, err := encodeRecord(next)
	if err != nil {
		return Record{}, 0, err
	}

	ok, rev, err := r.root.Txn(ctx,
		[]store.Cmp{
			// Read-only existence check keeps /sys/nodes/<node> ModRev unchanged.
			{Key: nKey, Op: store.CmpNotEqual, ModRev: 0},
			{Key: hKey, Op: store.CmpEqual, ModRev: cur.ModRev},
		},
		[]store.Op{{Type: store.OpPut, Key: hKey, Value: val}},
	)
	if err != nil {
		return Record{}, 0, err
	}
	if !ok {
		if _, _, getErr := r.root.Get(ctx, nKey, 0); getErr != nil {
			if errors.Is(getErr, store.ErrNotFound) {
				return Record{}, 0, fmt.Errorf("%w: %s", ErrNodeNotRegistered, cur.Node)
			}
			return Record{}, 0, getErr
		}
		return Record{}, Conflict, nil
	}
	next.ModRev = rev
	return next, Committed, nil
}

func (r *Registry) SetCordon(ctx context.Context, cur Record, reason string, wall int64) (Record, Outcome, error) {
	return r.ApplyPatch(ctx, cur, Patch{SetCordon: &reason}, wall)
}

func (r *Registry) ClearCordon(ctx context.Context, cur Record) (Record, Outcome, error) {
	return r.ApplyPatch(ctx, cur, Patch{ClearCordon: true}, 0)
}

func (r *Registry) SetDeviceHealth(ctx context.Context, cur Record, deviceID string, state State, reason string, wall int64) (Record, Outcome, error) {
	return r.ApplyPatch(ctx, cur, Patch{
		SetDevices: map[string]EntryInput{deviceID: {State: state, Reason: reason}},
	}, wall)
}

func (r *Registry) DeleteDeviceHealth(ctx context.Context, cur Record, deviceID string) (Record, Outcome, error) {
	return r.ApplyPatch(ctx, cur, Patch{DeleteDevices: []string{deviceID}}, 0)
}

func (r *Registry) SetLinkHealth(ctx context.Context, cur Record, linkID string, state State, reason string, wall int64) (Record, Outcome, error) {
	return r.ApplyPatch(ctx, cur, Patch{
		SetLinks: map[string]EntryInput{linkID: {State: state, Reason: reason}},
	}, wall)
}

func (r *Registry) DeleteLinkHealth(ctx context.Context, cur Record, linkID string) (Record, Outcome, error) {
	return r.ApplyPatch(ctx, cur, Patch{DeleteLinks: []string{linkID}}, 0)
}

func (r *Registry) Delete(ctx context.Context, node string) error {
	key, err := healthKey(node)
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		kv, _, err := r.root.Get(ctx, key, 0)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil
			}
			return err
		}
		ok, _, err := r.root.Txn(ctx,
			[]store.Cmp{{Key: key, Op: store.CmpEqual, ModRev: kv.ModRev}},
			[]store.Op{{Type: store.OpDelete, Key: key}},
		)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		if err := r.waitBackoff(ctx, r.deleteBackoff(attempt)); err != nil {
			return err
		}
	}
}
