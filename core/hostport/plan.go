package hostport

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"

	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

const (
	defaultScrubMaxOps = 64
	maxScrubPageSize   = 256
)

type DeltaPlan struct {
	Cmps    []store.Cmp
	Ops     []store.Op
	Changed bool
}

type normalizedKeySet struct {
	bindings map[string]Binding
	addrs    map[string]netip.Addr
}

func normalizeRequests(tenant, unit string, reqs []BindingRequest, checkNewRules bool) (map[string]*normalizedKeySet, error) {
	if checkNewRules && len(reqs) > MaxHostPortsPerUnit {
		return nil, fmt.Errorf("%w: request declares %d host ports, max %d", ErrTooManyBindings, len(reqs), MaxHostPortsPerUnit)
	}
	out := make(map[string]*normalizedKeySet)
	for _, req := range reqs {
		encodedKey, err := (Key{Node: req.Node, Proto: req.Proto, Port: req.HostPort}).Encode()
		if err != nil {
			return nil, err
		}
		hostIP, addr, err := normalizeHostIP(req.HostIP)
		if err != nil {
			return nil, err
		}
		b := Binding{
			Tenant:         tenant,
			Unit:           unit,
			UnitUID:        req.UnitUID,
			PlacementEpoch: req.PlacementEpoch,
			ContainerPort:  req.ContainerPort,
		}
		if err := validateBinding(b); err != nil {
			return nil, err
		}
		ks := out[encodedKey]
		if ks == nil {
			ks = &normalizedKeySet{
				bindings: make(map[string]Binding),
				addrs:    make(map[string]netip.Addr),
			}
			out[encodedKey] = ks
		}
		if checkNewRules {
			for _, prev := range ks.addrs {
				if Conflicts(prev, addr) {
					return nil, fmt.Errorf("%w: key %s hostIP %s conflicts with %s", ErrHostPortConflict, encodedKey, addr, prev)
				}
			}
		} else if _, dup := ks.bindings[hostIP]; dup {
			return nil, fmt.Errorf("%w: duplicate hostIP %s for key %s in old requests", ErrInvalidInput, hostIP, encodedKey)
		}
		ks.bindings[hostIP] = b
		ks.addrs[hostIP] = addr
	}
	return out, nil
}

func normalizedSetsEqual(a, b map[string]*normalizedKeySet) bool {
	if len(a) != len(b) {
		return false
	}
	for k, ka := range a {
		kb, ok := b[k]
		if !ok || !maps.Equal(ka.bindings, kb.bindings) {
			return false
		}
	}
	return true
}

func PlanIndexDelta(
	tenant, unit string,
	oldReqs, newReqs []BindingRequest,
	current map[string]RecordEntry,
) (DeltaPlan, error) {
	if err := keyspace.ValidateTenant(tenant); err != nil {
		return DeltaPlan{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if err := keyspace.ValidateName(unit); err != nil {
		return DeltaPlan{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	oldByKey, err := normalizeRequests(tenant, unit, oldReqs, false)
	if err != nil {
		return DeltaPlan{}, err
	}
	newByKey, err := normalizeRequests(tenant, unit, newReqs, true)
	if err != nil {
		return DeltaPlan{}, err
	}
	if normalizedSetsEqual(oldByKey, newByKey) {
		return DeltaPlan{}, nil
	}

	keySet := make(map[string]struct{}, len(oldByKey)+len(newByKey))
	for k := range oldByKey {
		keySet[k] = struct{}{}
	}
	for k := range newByKey {
		keySet[k] = struct{}{}
	}
	allKeys := make([]string, 0, len(keySet))
	for k := range keySet {
		allKeys = append(allKeys, k)
	}
	slices.Sort(allKeys)

	for _, k := range allKeys {
		entry, ok := current[k]
		if !ok {
			return DeltaPlan{}, fmt.Errorf("%w: %s", ErrMissingRecord, k)
		}
		if !entry.Exists {
			if entry.ModRev != 0 || len(entry.Record.Bindings) > 0 {
				return DeltaPlan{}, fmt.Errorf("%w: absent record %s must have zero ModRev and empty bindings", ErrInvalidInput, k)
			}
			continue
		}
		if entry.ModRev <= 0 {
			return DeltaPlan{}, fmt.Errorf("%w: existing record %s must have positive ModRev", ErrInvalidInput, k)
		}
		if _, err := validateRecordBindings(entry.Record.Bindings); err != nil {
			return DeltaPlan{}, fmt.Errorf("%w: key %s: %v", ErrCorruptRecord, k, err)
		}
	}

	var plan DeltaPlan
	for _, k := range allKeys {
		entry := current[k]
		updated := make(map[string]Binding, len(entry.Record.Bindings))
		var updatedAddrs []netip.Addr
		if entry.Exists {
			existingKeys := make([]string, 0, len(entry.Record.Bindings))
			for ip := range entry.Record.Bindings {
				existingKeys = append(existingKeys, ip)
			}
			slices.Sort(existingKeys)
			for _, ip := range existingKeys {
				b := entry.Record.Bindings[ip]
				if b.Tenant == tenant && b.Unit == unit {
					continue
				}
				updated[ip] = b
				updatedAddrs = append(updatedAddrs, netip.MustParseAddr(ip))
			}
		}

		if nks := newByKey[k]; nks != nil && len(nks.bindings) > 0 {
			newIPs := make([]string, 0, len(nks.bindings))
			for ip := range nks.bindings {
				newIPs = append(newIPs, ip)
			}
			slices.Sort(newIPs)
			for _, ip := range newIPs {
				addr := nks.addrs[ip]
				for _, prev := range updatedAddrs {
					if Conflicts(prev, addr) {
						return DeltaPlan{}, fmt.Errorf("%w: key %s hostIP %s conflicts with %s", ErrHostPortConflict, k, addr, prev)
					}
				}
				updated[ip] = nks.bindings[ip]
				updatedAddrs = append(updatedAddrs, addr)
			}
		}

		if len(updated) > MaxHostPortsPerUnit {
			return DeltaPlan{}, fmt.Errorf("%w: key %s would have %d bindings, max %d", ErrTooManyBindings, k, len(updated), MaxHostPortsPerUnit)
		}
		if !entry.Exists && len(updated) == 0 {
			continue
		}
		if entry.Exists && maps.Equal(entry.Record.Bindings, updated) {
			continue
		}

		var cmpRev store.Rev
		if entry.Exists {
			cmpRev = entry.ModRev
		}
		plan.Cmps = append(plan.Cmps, store.Cmp{Key: k, Op: store.CmpEqual, ModRev: cmpRev})
		if len(updated) == 0 {
			plan.Ops = append(plan.Ops, store.Op{Type: store.OpDelete, Key: k})
			continue
		}
		raw, err := EncodeRecord(Record{Bindings: updated})
		if err != nil {
			return DeltaPlan{}, err
		}
		plan.Ops = append(plan.Ops, store.Op{Type: store.OpPut, Key: k, Value: raw})
	}
	plan.Changed = len(plan.Ops) > 0
	return plan, nil
}

type ScrubStats struct {
	Scanned int
	Updated int
	Deleted int
	Removed int
	Txns    int
}

type scrubItem struct {
	key     string
	modRev  store.Rev
	op      store.Op
	removed int
	deleted bool
}

func flushScrubItems(
	ctx context.Context,
	root store.Store,
	tenantKey string,
	tenantModRev store.Rev,
	pending []scrubItem,
	batchSize *int,
	stats *ScrubStats,
	drainAll bool,
) ([]scrubItem, error) {
	for len(pending) > 0 && (drainAll || len(pending) >= *batchSize) {
		n := min(len(pending), *batchSize)
		batch := pending[:n]
		extraCmp := 0
		if tenantKey != "" {
			extraCmp = 1
		}
		cmps := make([]store.Cmp, 0, n+extraCmp)
		if tenantKey != "" {
			cmps = append(cmps, store.Cmp{Key: tenantKey, Op: store.CmpEqual, ModRev: tenantModRev})
		}
		ops := make([]store.Op, n)
		batchRemoved := 0
		batchDeleted := 0
		batchUpdated := 0
		for i, item := range batch {
			cmps = append(cmps, store.Cmp{Key: item.key, Op: store.CmpEqual, ModRev: item.modRev})
			ops[i] = item.op
			batchRemoved += item.removed
			if item.deleted {
				batchDeleted++
			} else {
				batchUpdated++
			}
		}
		ok, _, err := root.Txn(ctx, cmps, ops)
		if err != nil {
			if errors.Is(err, store.ErrTooLarge) && n > 1 {
				*batchSize = n / 2
				continue
			}
			return pending, err
		}
		if !ok {
			return pending, ErrConflict
		}
		stats.Txns++
		stats.Removed += batchRemoved
		stats.Deleted += batchDeleted
		stats.Updated += batchUpdated
		pending = pending[n:]
	}
	return pending, nil
}

func ScrubTenant(
	ctx context.Context,
	root store.Store,
	tenant, tenantKey string,
	tenantModRev store.Rev,
	maxOpsPerTxn int,
) (ScrubStats, error) {
	var stats ScrubStats
	if root == nil {
		return stats, fmt.Errorf("%w: store must not be nil", ErrInvalidInput)
	}
	if err := keyspace.ValidateTenant(tenant); err != nil {
		return stats, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if tenantKey == "" && tenantModRev != 0 {
		return stats, fmt.Errorf("%w: tenantModRev requires non-empty tenantKey", ErrInvalidInput)
	}
	if tenantKey != "" && tenantModRev <= 0 {
		return stats, fmt.Errorf("%w: tenantModRev must be positive when tenantKey is set", ErrInvalidInput)
	}

	batchSize := maxOpsPerTxn
	if batchSize <= 0 {
		batchSize = defaultScrubMaxOps
	}
	pageSize := min(max(batchSize, defaultScrubMaxOps), maxScrubPageSize)

	var cont string
	var pending []scrubItem

	for {
		var (
			kvs      []store.KV
			nextCont string
			err      error
		)
		// Linearizable page reads avoid ErrCompacted and stale Page-2 ModRevs across mutating Txns.
		for {
			kvs, _, nextCont, err = root.Range(ctx, HostPortsPrefix, 0, pageSize, cont)
			if errors.Is(err, store.ErrTooLarge) && pageSize > 1 {
				pageSize /= 2
				continue
			}
			break
		}
		if err != nil {
			return stats, err
		}
		for _, kv := range kvs {
			stats.Scanned++
			if _, err := ParseKey(kv.Key); err != nil {
				return stats, fmt.Errorf("%w: unexpected key %s: %v", ErrCorruptRecord, kv.Key, err)
			}
			rec, err := DecodeRecord(kv.Value)
			if err != nil {
				return stats, fmt.Errorf("%w: key %s: %v", ErrCorruptRecord, kv.Key, err)
			}
			removed := 0
			remaining := make(map[string]Binding, len(rec.Bindings))
			for ip, b := range rec.Bindings {
				if b.Tenant == tenant {
					removed++
					continue
				}
				remaining[ip] = b
			}
			if removed == 0 {
				continue
			}
			item := scrubItem{
				key:     kv.Key,
				modRev:  kv.ModRev,
				removed: removed,
				deleted: len(remaining) == 0,
			}
			if len(remaining) == 0 {
				item.op = store.Op{Type: store.OpDelete, Key: kv.Key}
			} else {
				raw, err := EncodeRecord(Record{Bindings: remaining})
				if err != nil {
					return stats, err
				}
				item.op = store.Op{Type: store.OpPut, Key: kv.Key, Value: raw}
			}
			pending = append(pending, item)
			pending, err = flushScrubItems(ctx, root, tenantKey, tenantModRev, pending, &batchSize, &stats, false)
			if err != nil {
				return stats, err
			}
		}
		if nextCont == "" {
			break
		}
		cont = nextCont
	}

	if _, err := flushScrubItems(ctx, root, tenantKey, tenantModRev, pending, &batchSize, &stats, true); err != nil {
		return stats, err
	}
	if stats.Txns == 0 && tenantKey != "" {
		kv, _, err := root.Get(ctx, tenantKey, 0)
		if errors.Is(err, store.ErrNotFound) {
			return stats, ErrConflict
		}
		if err != nil {
			return stats, err
		}
		if kv.ModRev != tenantModRev {
			return stats, ErrConflict
		}
	}
	return stats, nil
}
