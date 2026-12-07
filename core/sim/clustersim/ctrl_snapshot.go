package clustersim

import (
	"bytes"
	"context"
	"errors"
	"slices"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
)

// KindKey identifies one tenant-scoped (group, kind) watch and snapshot partition.
type KindKey struct {
	Tenant string
	Group  string
	Kind   string
}

// String formats kk as "group/kind" when tenant is omitted or "tenant/group/kind".
func (kk KindKey) String() string {
	gk := kk.Kind
	if kk.Group != "" {
		gk = kk.Group + "/" + kk.Kind
	}
	if kk.Tenant == "" {
		return gk
	}
	return kk.Tenant + "/" + gk
}

// RecordedWatchEvent captures one committed object-family store change with before/after envelopes
// and the logical actor that produced it.
type RecordedWatchEvent struct {
	Event        watchcache.Event
	Object       keyspace.Object
	ModRev       store.Rev
	Writer       string
	IsController bool
	Op           string
	BeforeDoc    *lkal.Record
	AfterDoc     *lkal.Record
}

type snapshotEntry struct {
	kv  store.KV
	doc lkal.Record
}

// KindSnapshot is a strictly monotonic per-controller, per-kind copy of stored objects at rev.
type KindSnapshot struct {
	kind       KindKey
	rev        store.Rev
	eventIdx   int
	entries    map[string]snapshotEntry
	tombstones map[string]store.Rev
}

// NewKindSnapshot constructs an empty KindSnapshot initialized at rev and eventIdx.
func NewKindSnapshot(kind KindKey, rev store.Rev, eventIdx int) *KindSnapshot {
	return &KindSnapshot{
		kind:       kind,
		rev:        rev,
		eventIdx:   eventIdx,
		entries:    make(map[string]snapshotEntry),
		tombstones: make(map[string]store.Rev),
	}
}

// Rev returns the snapshot's monotonic revision position.
func (s *KindSnapshot) Rev() store.Rev { return s.rev }

// EventIndex returns the index of the next unseen RecordedWatchEvent in StoreHistory.
func (s *KindSnapshot) EventIndex() int { return s.eventIdx }

// Kind returns the snapshot's (tenant, group, kind) partition key.
func (s *KindSnapshot) Kind() KindKey { return s.kind }

// Clone returns a deep copy of s.
func (s *KindSnapshot) Clone() *KindSnapshot {
	cp := &KindSnapshot{
		kind:       s.kind,
		rev:        s.rev,
		eventIdx:   s.eventIdx,
		entries:    make(map[string]snapshotEntry, len(s.entries)),
		tombstones: make(map[string]store.Rev, len(s.tombstones)),
	}
	for k, e := range s.entries {
		cp.entries[k] = snapshotEntry{
			kv:  cloneKV(e.kv),
			doc: cloneLKALRecord(e.doc),
		}
	}
	for k, r := range s.tombstones {
		cp.tombstones[k] = r
	}
	return cp
}

func (s *KindSnapshot) applyEvent(ev RecordedWatchEvent) {
	if ev.Event.Rev > s.rev {
		s.rev = ev.Event.Rev
	}
	key := ev.Event.Key
	if cur, ok := s.entries[key]; ok && ev.ModRev <= cur.kv.ModRev {
		return
	}
	if tomb, ok := s.tombstones[key]; ok && ev.ModRev <= tomb {
		return
	}
	switch ev.Event.Type {
	case watchcache.EventPut:
		delete(s.tombstones, key)
		var doc lkal.Record
		if ev.AfterDoc != nil {
			doc = cloneLKALRecord(*ev.AfterDoc)
		} else if decoded, err := resource.DecodeObject(ev.Object, ev.Event.Value, ev.ModRev); err == nil {
			doc = decoded
		}
		s.entries[key] = snapshotEntry{
			kv: store.KV{
				Key:    key,
				Value:  bytes.Clone(ev.Event.Value),
				ModRev: ev.ModRev,
			},
			doc: doc,
		}
	case watchcache.EventDelete:
		delete(s.entries, key)
		s.tombstones[key] = ev.ModRev
	}
}

// applySelfWrite patches only the writer's own committed object without advancing eventIdx,
// preventing rewind when the delayed sync+notify event later fires (AdvanceSelfSnapshotOnWrite mutation).
func (s *KindSnapshot) applySelfWrite(ev RecordedWatchEvent) {
	key := ev.Event.Key
	if cur, ok := s.entries[key]; ok && ev.ModRev <= cur.kv.ModRev {
		return
	}
	if tomb, ok := s.tombstones[key]; ok && ev.ModRev <= tomb {
		return
	}
	switch ev.Event.Type {
	case watchcache.EventPut:
		delete(s.tombstones, key)
		var doc lkal.Record
		if ev.AfterDoc != nil {
			doc = cloneLKALRecord(*ev.AfterDoc)
		}
		s.entries[key] = snapshotEntry{
			kv: store.KV{
				Key:    key,
				Value:  bytes.Clone(ev.Event.Value),
				ModRev: ev.ModRev,
			},
			doc: doc,
		}
	case watchcache.EventDelete:
		delete(s.entries, key)
		s.tombstones[key] = ev.ModRev
	}
}

// AdvanceToRev advances s monotonically to targetRev by applying every recorded event up to targetRev.
// It returns the intervening events applied in store order. Rewinding is never performed.
func (s *KindSnapshot) AdvanceToRev(hist *StoreHistory, targetRev store.Rev) []RecordedWatchEvent {
	if targetRev < s.rev {
		return nil
	}
	all := hist.Events(s.kind)
	if s.eventIdx >= len(all) {
		s.rev = targetRev
		return nil
	}
	var delivered []RecordedWatchEvent
	for s.eventIdx < len(all) && all[s.eventIdx].Event.Rev <= targetRev {
		ev := all[s.eventIdx]
		s.applyEvent(ev)
		delivered = append(delivered, ev)
		s.eventIdx++
	}
	if targetRev > s.rev {
		s.rev = targetRev
	}
	return delivered
}

// AdvanceOne applies all[s.eventIdx] and advances s.eventIdx by 1.
func (s *KindSnapshot) AdvanceOne(ev RecordedWatchEvent) {
	s.applyEvent(ev)
	s.eventIdx++
}

// Get returns a deep copy of obj from s if present.
func (s *KindSnapshot) Get(obj keyspace.Object) (lkal.Record, bool, error) {
	rel, err := (keyspace.Key{
		Family: keyspace.FamilyObject,
		Tenant: s.kind.Tenant,
		Object: obj,
	}).Rel()
	if err != nil {
		return lkal.Record{}, false, err
	}
	entry, ok := s.entries[rel]
	if !ok {
		return lkal.Record{}, false, nil
	}
	return cloneLKALRecord(entry.doc), true, nil
}

// List returns sorted deep copies matching resource.Objects.List semantics over s.
// If opts.AtRev is set and <= s.rev, hist is used to materialize that historical revision.
func (s *KindSnapshot) List(hist *StoreHistory, opts resource.ListOptions) (resource.ListResult, error) {
	prefix, err := keyspace.ObjectPrefix(s.kind.Group, s.kind.Kind)
	if err != nil {
		return resource.ListResult{}, err
	}
	if err := store.ValidateRange(prefix, opts.AtRev, opts.Limit, opts.Continue); err != nil {
		return resource.ListResult{}, err
	}
	src := s
	if opts.AtRev > 0 {
		if opts.AtRev > s.rev {
			return resource.ListResult{}, store.ErrFutureRev
		}
		if opts.AtRev < s.rev && hist != nil {
			src = hist.SnapshotAt(s.kind, opts.AtRev)
		}
	}
	keys := make([]string, 0, len(src.entries))
	for k := range src.entries {
		if opts.Continue != "" && k <= opts.Continue {
			continue
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var nextCont string
	if opts.Limit > 0 && len(keys) > opts.Limit {
		keys = keys[:opts.Limit]
		nextCont = keys[len(keys)-1]
	}
	items := make([]lkal.Record, 0, len(keys))
	for _, k := range keys {
		items = append(items, cloneLKALRecord(src.entries[k].doc))
	}
	return resource.ListResult{
		Items:    items,
		Revision: src.rev,
		Continue: nextCont,
	}, nil
}

// KVs returns all live snapshot entries sorted ascending by tenant-relative key.
func (s *KindSnapshot) KVs() []store.KV {
	keys := make([]string, 0, len(s.entries))
	for k := range s.entries {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]store.KV, 0, len(keys))
	for _, k := range keys {
		out = append(out, cloneKV(s.entries[k].kv))
	}
	return out
}

// StoreHistory records every committed object-family store mutation per KindKey in revision order.
type StoreHistory struct {
	events map[KindKey][]RecordedWatchEvent
}

// NewStoreHistory creates an empty StoreHistory.
func NewStoreHistory() *StoreHistory {
	return &StoreHistory{
		events: make(map[KindKey][]RecordedWatchEvent),
	}
}

// Record appends one committed RecordedWatchEvent to kk's history.
func (h *StoreHistory) Record(kk KindKey, ev RecordedWatchEvent) {
	ev.Event.Value = bytes.Clone(ev.Event.Value)
	if ev.BeforeDoc != nil {
		cp := cloneLKALRecord(*ev.BeforeDoc)
		ev.BeforeDoc = &cp
	}
	if ev.AfterDoc != nil {
		cp := cloneLKALRecord(*ev.AfterDoc)
		ev.AfterDoc = &cp
	}
	h.events[kk] = append(h.events[kk], ev)
}

// Events returns the read-only append-only event slice for kk.
func (h *StoreHistory) Events(kk KindKey) []RecordedWatchEvent {
	return h.events[kk]
}

// SnapshotAt reconstructs kk's KindSnapshot as of targetRev strictly from recorded events.
func (h *StoreHistory) SnapshotAt(kk KindKey, targetRev store.Rev) *KindSnapshot {
	snap := NewKindSnapshot(kk, 0, 0)
	snap.AdvanceToRev(h, targetRev)
	return snap
}

// CurrentSnapshot constructs kk's snapshot as of currentRev from the live tenant.Store when available,
// setting eventIdx to the current end of recorded history so restarted instances begin at restartRev.
func (h *StoreHistory) CurrentSnapshot(ctx context.Context, st tenant.Store, kk KindKey) (*KindSnapshot, error) {
	prefix, err := keyspace.ObjectPrefix(kk.Group, kk.Kind)
	if err != nil {
		return nil, err
	}
	var (
		kvs  []store.KV
		rev  store.Rev
		cont string
	)
	for {
		page, r, next, rerr := st.Range(ctx, prefix, rev, 512, cont)
		if rerr != nil {
			return nil, rerr
		}
		if rev == 0 {
			rev = r
		}
		kvs = append(kvs, page...)
		if next == "" {
			break
		}
		cont = next
	}
	all := h.events[kk]
	idx := len(all)
	for idx > 0 && all[idx-1].Event.Rev > rev {
		idx--
	}
	snap := NewKindSnapshot(kk, rev, idx)
	for _, kv := range kvs {
		parsed, perr := keyspace.ParseRel(kk.Tenant, kv.Key)
		if perr != nil {
			return nil, perr
		}
		doc, derr := resource.DecodeObject(parsed.Object, kv.Value, kv.ModRev)
		if derr != nil {
			return nil, derr
		}
		snap.entries[kv.Key] = snapshotEntry{
			kv:  cloneKV(kv),
			doc: doc,
		}
	}
	return snap, nil
}

type writerContext struct {
	name         string
	isController bool
	op           string
	hasTarget    bool
	target       keyspace.Object
}

// historyTenantStore wraps tenant.Store below fault injection so every committed Txn advancing
// store revision records object watch events and triggers sync+notify even when the caller gets K502.
type historyTenantStore struct {
	tenant.Store
	tenantName    string
	history       *StoreHistory
	ledger        *WriteLedger
	getWriter     func() writerContext
	onKindChanged func(kk KindKey, newRev store.Rev, evs []RecordedWatchEvent)

	lastTxnNonBodyFail bool
	lastCommittedEvs   []RecordedWatchEvent
}

func (s *historyTenantStore) resetLastTxn() {
	s.lastTxnNonBodyFail = false
	s.lastCommittedEvs = nil
}

func (s *historyTenantStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	s.lastTxnNonBodyFail = false
	s.lastCommittedEvs = nil

	revBefore, revErr := s.CurrentRev(ctx)
	if revErr != nil {
		return false, 0, revErr
	}

	type pendingObjOp struct {
		op      store.Op
		parsed  keyspace.Key
		existed bool
		before  *lkal.Record
	}
	var objOps []pendingObjOp
	for _, op := range ops {
		parsed, err := keyspace.ParseRel(s.tenantName, op.Key)
		if err != nil || parsed.Family != keyspace.FamilyObject {
			continue
		}
		po := pendingObjOp{op: op, parsed: parsed}
		if prevKV, _, gerr := s.Get(ctx, op.Key, revBefore); gerr == nil {
			po.existed = true
			if doc, derr := resource.DecodeObject(parsed.Object, prevKV.Value, prevKV.ModRev); derr == nil {
				po.before = &doc
			}
		} else if !errors.Is(gerr, store.ErrNotFound) {
			return false, 0, gerr
		}
		objOps = append(objOps, po)
	}

	ok, revAfter, err := s.Store.Txn(ctx, cmps, ops)
	if err != nil {
		return false, revAfter, err
	}
	if !ok {
		s.lastTxnNonBodyFail = s.detectNonBodyCmpFailure(ctx, cmps, ops, revAfter)
		return false, revAfter, nil
	}
	if revAfter <= revBefore || len(objOps) == 0 {
		return true, revAfter, nil
	}

	wc := writerContext{name: ActorAdmin}
	if s.getWriter != nil {
		wc = s.getWriter()
	}

	var touchedOrder []KindKey
	touchedByKind := make(map[KindKey][]RecordedWatchEvent)
	for _, po := range objOps {
		kk := KindKey{
			Tenant: s.tenantName,
			Group:  po.parsed.Object.Group,
			Kind:   po.parsed.Object.Kind,
		}
		var recEv RecordedWatchEvent
		switch po.op.Type {
		case store.OpPut:
			var afterDoc *lkal.Record
			if doc, derr := resource.DecodeObject(po.parsed.Object, po.op.Value, revAfter); derr == nil {
				afterDoc = &doc
			}
			recEv = RecordedWatchEvent{
				Event: watchcache.Event{
					Type:  watchcache.EventPut,
					Rev:   revAfter,
					Key:   po.op.Key,
					Value: bytes.Clone(po.op.Value),
				},
				Object:       po.parsed.Object,
				ModRev:       revAfter,
				Writer:       wc.name,
				IsController: wc.isController,
				Op:           wc.op,
				BeforeDoc:    po.before,
				AfterDoc:     afterDoc,
			}
		case store.OpDelete:
			if !po.existed {
				continue
			}
			recEv = RecordedWatchEvent{
				Event: watchcache.Event{
					Type: watchcache.EventDelete,
					Rev:  revAfter,
					Key:  po.op.Key,
				},
				Object:       po.parsed.Object,
				ModRev:       revAfter,
				Writer:       wc.name,
				IsController: wc.isController,
				Op:           wc.op,
				BeforeDoc:    po.before,
			}
		default:
			continue
		}
		s.history.Record(kk, recEv)
		if s.ledger != nil {
			s.ledger.Record(WriteLedgerEntry{
				Object:       recEv.Object,
				ModRev:       revAfter,
				Writer:       wc.name,
				IsController: wc.isController,
				Op:           wc.op,
			})
		}
		if _, exists := touchedByKind[kk]; !exists {
			touchedOrder = append(touchedOrder, kk)
		}
		touchedByKind[kk] = append(touchedByKind[kk], recEv)
		s.lastCommittedEvs = append(s.lastCommittedEvs, recEv)
	}

	if s.onKindChanged != nil {
		for _, kk := range touchedOrder {
			s.onKindChanged(kk, revAfter, touchedByKind[kk])
		}
	}
	return true, revAfter, nil
}

func (s *historyTenantStore) detectNonBodyCmpFailure(ctx context.Context, cmps []store.Cmp, ops []store.Op, atRev store.Rev) bool {
	if len(cmps) == 0 {
		return false
	}
	var wc writerContext
	if s.getWriter != nil {
		wc = s.getWriter()
	}
	writtenBodyKeys := make(map[string]bool)
	for _, op := range ops {
		if parsed, err := keyspace.ParseRel(s.tenantName, op.Key); err == nil && parsed.Family == keyspace.FamilyObject {
			writtenBodyKeys[op.Key] = true
		}
	}
	bodyFailed := false
	nonBodyFailed := false
	for _, c := range cmps {
		var modRev store.Rev
		if kv, _, err := s.Get(ctx, c.Key, atRev); err == nil {
			modRev = kv.ModRev
		}
		if c.Holds(modRev) {
			continue
		}
		isBody := writtenBodyKeys[c.Key]
		if !isBody && wc.hasTarget {
			if parsed, err := keyspace.ParseRel(s.tenantName, c.Key); err == nil &&
				parsed.Family == keyspace.FamilyObject && parsed.Object == wc.target {
				isBody = true
			}
		}
		if isBody {
			bodyFailed = true
		} else {
			nonBodyFailed = true
		}
	}
	return nonBodyFailed && !bodyFailed
}

func cloneKV(kv store.KV) store.KV {
	return store.KV{
		Key:    kv.Key,
		Value:  bytes.Clone(kv.Value),
		ModRev: kv.ModRev,
	}
}

func cloneLKALRecord(rec lkal.Record) lkal.Record {
	if len(rec.Fields) == 0 {
		return lkal.Record{}
	}
	fields := make([]lkal.Field, len(rec.Fields))
	for i, f := range rec.Fields {
		fields[i] = lkal.Field{
			Key:   f.Key,
			Value: cloneLKALValue(f.Value),
		}
	}
	return lkal.Record{Fields: fields}
}

func cloneLKALValue(v lkal.Value) lkal.Value {
	switch x := v.(type) {
	case lkal.Record:
		return cloneLKALRecord(x)
	case lkal.List:
		if len(x) == 0 {
			return lkal.List(nil)
		}
		out := make(lkal.List, len(x))
		for i, item := range x {
			out[i] = cloneLKALValue(item)
		}
		return out
	case lkal.Ref:
		return slices.Clone(x)
	default:
		return v
	}
}
