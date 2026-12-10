package leader

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
)

type Lease struct {
	Role            Role
	Holder          string
	Principal       string
	TermSeq         int64
	HeartbeatModRev int64
	TermModRev      int64
	AcquireRev      int64
}

type activeTermMemo struct {
	modRev int64
	term   TermRecord
}

type Coordinator struct {
	store store.Store
	clock sim.Clock

	mu         sync.RWMutex
	activeTerm map[Role]activeTermMemo
}

func NewCoordinator(s store.Store, clock sim.Clock) *Coordinator {
	if clock == nil {
		clock = sim.RealClock()
	}
	return &Coordinator{
		store:      s,
		clock:      clock,
		activeTerm: make(map[Role]activeTermMemo),
	}
}

func (c *Coordinator) memoLookup(role Role, modRev int64) (TermRecord, bool) {
	c.mu.RLock()
	entry, ok := c.activeTerm[role]
	c.mu.RUnlock()
	if !ok || entry.modRev != modRev {
		return TermRecord{}, false
	}
	return entry.term, true
}

func (c *Coordinator) memoSet(role Role, modRev int64, term TermRecord) {
	c.mu.Lock()
	if c.activeTerm == nil {
		c.activeTerm = make(map[Role]activeTermMemo)
	}
	if cur, ok := c.activeTerm[role]; !ok || modRev >= cur.modRev {
		c.activeTerm[role] = activeTermMemo{modRev: modRev, term: term}
	}
	c.mu.Unlock()
}

func (c *Coordinator) memoClearUpTo(role Role, maxRev int64, exactRev int64) {
	c.mu.Lock()
	if cur, ok := c.activeTerm[role]; ok && (cur.modRev <= maxRev || (exactRev > 0 && cur.modRev == exactRev)) {
		delete(c.activeTerm, role)
	}
	c.mu.Unlock()
}

func (c *Coordinator) nowMillis() int64 {
	// UpdatedAtMs is diagnostic only; clamp extreme wall-clock skew to the schema range.
	ms := c.clock.Now().UnixMilli()
	if ms < 0 {
		return 0
	}
	if ms > maxSafeInt {
		return maxSafeInt
	}
	return ms
}

func validateLease(lease Lease, requireIncrementableSeq bool) error {
	if err := ValidateRole(lease.Role); err != nil {
		return err
	}
	if err := validateHolder(lease.Holder); err != nil {
		return err
	}
	if err := validatePrincipal(lease.Principal); err != nil {
		return err
	}
	if err := validateTermSeq(lease.TermSeq); err != nil {
		return err
	}
	if requireIncrementableSeq && lease.TermSeq >= maxSafeInt {
		return fmt.Errorf("%w: termSeq %d reached maximum %d", ErrInvalidInput, lease.TermSeq, maxSafeInt)
	}
	if lease.HeartbeatModRev < 1 || lease.TermModRev < 1 {
		return fmt.Errorf("%w: lease mod revisions must be >= 1", ErrInvalidInput)
	}
	if lease.AcquireRev != 0 && lease.AcquireRev != lease.TermModRev {
		return fmt.Errorf("%w: acquireRev %d must match termModRev %d", ErrInvalidInput, lease.AcquireRev, lease.TermModRev)
	}
	return nil
}

func (c *Coordinator) Get(ctx context.Context, role Role) (Snapshot, error) {
	if c == nil || c.store == nil {
		return Snapshot{}, fmt.Errorf("%w: nil store", ErrInvalidInput)
	}
	hbKey, err := HeartbeatKey(role)
	if err != nil {
		return Snapshot{}, err
	}
	termKey, err := TermKey(role)
	if err != nil {
		return Snapshot{}, err
	}
	prefix := LeadersPrefix + string(role) + "/"
	// Single prefix Range reads both keys at one linearizable snapshot revision.
	kvs, rev, cont, err := c.store.Range(ctx, prefix, 0, 3, "")
	if err != nil {
		return Snapshot{}, err
	}
	if cont != "" || len(kvs) > 2 {
		return Snapshot{}, fmt.Errorf("%w: unexpected keys under %s", ErrCorruptRecord, prefix)
	}
	if len(kvs) == 0 {
		return Snapshot{Exists: false, StoreRev: int64(rev)}, nil
	}
	var (
		hasHb, hasTerm bool
		snap           = Snapshot{Exists: true, StoreRev: int64(rev)}
	)
	for _, kv := range kvs {
		switch kv.Key {
		case hbKey:
			rec, err := DecodeHeartbeat(kv.Value)
			if err != nil {
				return Snapshot{}, fmt.Errorf("key %s: %w", kv.Key, err)
			}
			snap.Heartbeat = rec
			snap.HeartbeatModRev = int64(kv.ModRev)
			hasHb = true
		case termKey:
			rec, err := DecodeTerm(kv.Value)
			if err != nil {
				return Snapshot{}, fmt.Errorf("key %s: %w", kv.Key, err)
			}
			snap.Term = rec
			snap.TermModRev = int64(kv.ModRev)
			hasTerm = true
		default:
			return Snapshot{}, fmt.Errorf("%w: unexpected key %q", ErrCorruptRecord, kv.Key)
		}
	}
	if !hasHb || !hasTerm {
		return Snapshot{}, fmt.Errorf("%w: partial leader state under %s (heartbeat=%t, term=%t)", ErrCorruptRecord, prefix, hasHb, hasTerm)
	}
	if snap.Heartbeat.Holder != snap.Term.Holder ||
		snap.Heartbeat.Principal != snap.Term.Principal ||
		snap.Heartbeat.TermSeq != snap.Term.TermSeq ||
		snap.HeartbeatModRev < snap.TermModRev {
		return Snapshot{}, fmt.Errorf("%w: inconsistent heartbeat and term state under %s", ErrCorruptRecord, prefix)
	}
	return snap, nil
}

func (c *Coordinator) Acquire(ctx context.Context, role Role, holder, principal string, leaseDurationMs, expectedHbRev, expectedTermRev int64) (Lease, error) {
	if c == nil || c.store == nil {
		return Lease{}, fmt.Errorf("%w: nil store", ErrInvalidInput)
	}
	hbKey, err := HeartbeatKey(role)
	if err != nil {
		return Lease{}, err
	}
	termKey, err := TermKey(role)
	if err != nil {
		return Lease{}, err
	}
	if err := validateHolder(holder); err != nil {
		return Lease{}, err
	}
	if err := validatePrincipal(principal); err != nil {
		return Lease{}, err
	}
	if err := validateLeaseDurationMs(leaseDurationMs); err != nil {
		return Lease{}, err
	}
	if expectedHbRev < 0 || expectedTermRev < 0 {
		return Lease{}, fmt.Errorf("%w: expected mod revisions must be >= 0", ErrInvalidInput)
	}
	if (expectedHbRev == 0) != (expectedTermRev == 0) {
		return Lease{}, fmt.Errorf("%w: expected mod revisions must both be 0 or both > 0", ErrInvalidInput)
	}

	nextTermSeq := int64(1)
	if expectedTermRev > 0 {
		kv, _, err := c.store.Get(ctx, termKey, 0)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return Lease{}, fmt.Errorf("%w: %s absent", ErrConflict, termKey)
			}
			return Lease{}, err
		}
		if kv.ModRev != store.Rev(expectedTermRev) {
			return Lease{}, fmt.Errorf("%w: %s mod revision %d differs from %d", ErrConflict, termKey, kv.ModRev, expectedTermRev)
		}
		prevTerm, err := DecodeTerm(kv.Value)
		if err != nil {
			return Lease{}, fmt.Errorf("key %s: %w", termKey, err)
		}
		if prevTerm.TermSeq >= maxSafeInt {
			return Lease{}, fmt.Errorf("%w: termSeq %d reached maximum %d", ErrInvalidInput, prevTerm.TermSeq, maxSafeInt)
		}
		nextTermSeq = prevTerm.TermSeq + 1
	}

	hbBytes, err := EncodeHeartbeat(HeartbeatRecord{
		Holder:          holder,
		Principal:       principal,
		TermSeq:         nextTermSeq,
		LeaseDurationMs: leaseDurationMs,
		UpdatedAtMs:     c.nowMillis(),
	})
	if err != nil {
		return Lease{}, err
	}
	termRec := TermRecord{
		Holder:    holder,
		Principal: principal,
		TermSeq:   nextTermSeq,
		State:     StateActive,
	}
	termBytes, err := EncodeTerm(termRec)
	if err != nil {
		return Lease{}, err
	}

	ok, rev, err := c.store.Txn(ctx,
		[]store.Cmp{
			{Key: hbKey, Op: store.CmpEqual, ModRev: store.Rev(expectedHbRev)},
			{Key: termKey, Op: store.CmpEqual, ModRev: store.Rev(expectedTermRev)},
		},
		[]store.Op{
			{Type: store.OpPut, Key: hbKey, Value: hbBytes},
			{Type: store.OpPut, Key: termKey, Value: termBytes},
		},
	)
	if err != nil {
		return Lease{}, err
	}
	if !ok {
		return Lease{}, fmt.Errorf("%w: acquire failed for role %s", ErrConflict, role)
	}
	r := int64(rev)
	c.memoSet(role, r, termRec)
	return Lease{
		Role:            role,
		Holder:          holder,
		Principal:       principal,
		TermSeq:         nextTermSeq,
		HeartbeatModRev: r,
		TermModRev:      r,
		AcquireRev:      r,
	}, nil
}

func (c *Coordinator) Renew(ctx context.Context, lease Lease, leaseDurationMs int64) (Lease, error) {
	if c == nil || c.store == nil {
		return Lease{}, fmt.Errorf("%w: nil store", ErrInvalidInput)
	}
	if err := validateLease(lease, false); err != nil {
		return Lease{}, err
	}
	if err := validateLeaseDurationMs(leaseDurationMs); err != nil {
		return Lease{}, err
	}
	hbKey, err := HeartbeatKey(lease.Role)
	if err != nil {
		return Lease{}, err
	}
	termKey, err := TermKey(lease.Role)
	if err != nil {
		return Lease{}, err
	}
	if err := c.verifyLeaseTerm(ctx, lease, termKey); err != nil {
		return Lease{}, err
	}
	hbBytes, err := EncodeHeartbeat(HeartbeatRecord{
		Holder:          lease.Holder,
		Principal:       lease.Principal,
		TermSeq:         lease.TermSeq,
		LeaseDurationMs: leaseDurationMs,
		UpdatedAtMs:     c.nowMillis(),
	})
	if err != nil {
		return Lease{}, err
	}

	// Update only heartbeat so TermModRev stays constant throughout the term.
	ok, rev, err := c.store.Txn(ctx,
		[]store.Cmp{
			{Key: hbKey, Op: store.CmpEqual, ModRev: store.Rev(lease.HeartbeatModRev)},
			{Key: termKey, Op: store.CmpEqual, ModRev: store.Rev(lease.TermModRev)},
		},
		[]store.Op{
			{Type: store.OpPut, Key: hbKey, Value: hbBytes},
		},
	)
	if err != nil {
		return Lease{}, err
	}
	if !ok {
		if _, termErr := c.checkTermKey(ctx, lease.Role, termKey, lease.TermModRev); termErr != nil {
			return Lease{}, termErr
		}
		return Lease{}, fmt.Errorf("%w: %s mod revision changed", ErrConflict, hbKey)
	}
	return Lease{
		Role:            lease.Role,
		Holder:          lease.Holder,
		Principal:       lease.Principal,
		TermSeq:         lease.TermSeq,
		HeartbeatModRev: int64(rev),
		TermModRev:      lease.TermModRev,
		AcquireRev:      lease.TermModRev,
	}, nil
}

func (c *Coordinator) Resign(ctx context.Context, lease Lease) (int64, error) {
	if c == nil || c.store == nil {
		return 0, fmt.Errorf("%w: nil store", ErrInvalidInput)
	}
	if err := validateLease(lease, true); err != nil {
		return 0, err
	}
	hbKey, err := HeartbeatKey(lease.Role)
	if err != nil {
		return 0, err
	}
	termKey, err := TermKey(lease.Role)
	if err != nil {
		return 0, err
	}
	if err := c.verifyLeaseTerm(ctx, lease, termKey); err != nil {
		return 0, err
	}
	nextSeq := lease.TermSeq + 1
	hbBytes, err := EncodeHeartbeat(HeartbeatRecord{
		Holder:          lease.Holder,
		Principal:       lease.Principal,
		TermSeq:         nextSeq,
		LeaseDurationMs: DefaultLeaseDurationMs,
		UpdatedAtMs:     c.nowMillis(),
	})
	if err != nil {
		return 0, err
	}
	termBytes, err := EncodeTerm(TermRecord{
		Holder:    lease.Holder,
		Principal: lease.Principal,
		TermSeq:   nextSeq,
		State:     StateVacant,
	})
	if err != nil {
		return 0, err
	}

	ok, rev, err := c.store.Txn(ctx,
		[]store.Cmp{
			{Key: hbKey, Op: store.CmpEqual, ModRev: store.Rev(lease.HeartbeatModRev)},
			{Key: termKey, Op: store.CmpEqual, ModRev: store.Rev(lease.TermModRev)},
		},
		[]store.Op{
			{Type: store.OpPut, Key: hbKey, Value: hbBytes},
			{Type: store.OpPut, Key: termKey, Value: termBytes},
		},
	)
	if err != nil {
		return 0, err
	}
	if !ok {
		if _, termErr := c.checkTermKey(ctx, lease.Role, termKey, lease.TermModRev); termErr != nil {
			return 0, termErr
		}
		return 0, fmt.Errorf("%w: %s mod revision changed", ErrConflict, hbKey)
	}
	c.memoClearUpTo(lease.Role, int64(rev), lease.TermModRev)
	return int64(rev), nil
}

func (c *Coordinator) CheckTerm(ctx context.Context, role Role, termRev int64) error {
	if c == nil || c.store == nil {
		return fmt.Errorf("%w: nil store", ErrInvalidInput)
	}
	termKey, err := TermKey(role)
	if err != nil {
		return err
	}
	_, err = c.checkTermKey(ctx, role, termKey, termRev)
	return err
}

func (c *Coordinator) DeleteStaleGateReplica(ctx context.Context, termRev int64, target GateReplicaGCTarget) (bool, error) {
	if c == nil || c.store == nil {
		return false, fmt.Errorf("%w: nil store", ErrInvalidInput)
	}
	key, err := GateReplicaKey(target.Instance)
	if err != nil {
		return false, err
	}
	if target.Key != "" && target.Key != key {
		return false, fmt.Errorf("%w: target key %q does not match instance %q", ErrInvalidKey, target.Key, target.Instance)
	}
	if target.ObservedModRev < 1 {
		return false, fmt.Errorf("%w: observedModRev %d must be >= 1", ErrInvalidInput, target.ObservedModRev)
	}
	ok, _, err := c.FencedTxn(ctx, RoleCompactor, termRev,
		[]store.Cmp{{Key: key, Op: store.CmpEqual, ModRev: store.Rev(target.ObservedModRev)}},
		[]store.Op{{Type: store.OpDelete, Key: key}},
	)
	return ok, err
}

func (c *Coordinator) FencedTxn(ctx context.Context, role Role, termRev int64, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	if c == nil || c.store == nil {
		return false, 0, fmt.Errorf("%w: nil store", ErrInvalidInput)
	}
	termKey, err := TermKey(role)
	if err != nil {
		return false, 0, err
	}
	if termRev < 1 {
		return false, 0, fmt.Errorf("%w: %s invalid term revision %d", ErrStaleTerm, termKey, termRev)
	}
	for _, op := range ops {
		if strings.HasPrefix(op.Key, LeadersPrefix) {
			return false, 0, fmt.Errorf("%w: fenced txn cannot mutate leader key %q", ErrInvalidInput, op.Key)
		}
	}
	// store.Cmp checks ModRev only; confirm once per (role, termRev) that the immutable revision is active.
	if _, err := c.verifyActiveTerm(ctx, role, termKey, termRev); err != nil {
		return false, 0, err
	}
	allCmps := make([]store.Cmp, 0, len(cmps)+1)
	allCmps = append(allCmps, store.Cmp{Key: termKey, Op: store.CmpEqual, ModRev: store.Rev(termRev)})
	allCmps = append(allCmps, cmps...)

	ok, rev, err := c.store.Txn(ctx, allCmps, ops)
	if err != nil || ok {
		return ok, rev, err
	}
	if _, termErr := c.checkTermKey(ctx, role, termKey, termRev); termErr != nil {
		return false, 0, termErr
	}
	return false, rev, nil
}

func (c *Coordinator) verifyActiveTerm(ctx context.Context, role Role, termKey string, termRev int64) (TermRecord, error) {
	if rec, ok := c.memoLookup(role, termRev); ok {
		return rec, nil
	}
	return c.checkTermKey(ctx, role, termKey, termRev)
}

func (c *Coordinator) verifyLeaseTerm(ctx context.Context, lease Lease, termKey string) error {
	rec, err := c.verifyActiveTerm(ctx, lease.Role, termKey, lease.TermModRev)
	if err != nil {
		return err
	}
	if rec.Holder != lease.Holder || rec.Principal != lease.Principal || rec.TermSeq != lease.TermSeq {
		return fmt.Errorf("%w: %s lease identity mismatch", ErrStaleTerm, termKey)
	}
	return nil
}

func (c *Coordinator) checkTermKey(ctx context.Context, role Role, termKey string, termRev int64) (TermRecord, error) {
	if termRev < 1 {
		return TermRecord{}, fmt.Errorf("%w: %s invalid term revision %d", ErrStaleTerm, termKey, termRev)
	}
	kv, readRev, err := c.store.Get(ctx, termKey, 0)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			c.memoClearUpTo(role, int64(readRev), termRev)
			return TermRecord{}, fmt.Errorf("%w: %s absent", ErrStaleTerm, termKey)
		}
		return TermRecord{}, err
	}
	if kv.ModRev != store.Rev(termRev) {
		c.memoClearUpTo(role, int64(kv.ModRev)-1, termRev)
		return TermRecord{}, fmt.Errorf("%w: %s mod revision %d differs from %d", ErrStaleTerm, termKey, kv.ModRev, termRev)
	}
	rec, err := DecodeTerm(kv.Value)
	if err != nil {
		c.memoClearUpTo(role, int64(kv.ModRev), termRev)
		return TermRecord{}, fmt.Errorf("key %s: %w", termKey, err)
	}
	if rec.State != StateActive {
		c.memoClearUpTo(role, int64(kv.ModRev), termRev)
		return TermRecord{}, fmt.Errorf("%w: %s state is %s", ErrStaleTerm, termKey, rec.State)
	}
	c.memoSet(role, int64(kv.ModRev), rec)
	return rec, nil
}
