package clustersim_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/liveness/detector"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/work"
)

var contentionRegressionSeeds = []uint64{1, 2, 9, 42, 421, 38001}

type contentionStats struct {
	staleCacheReads           int
	staleObjectReads          int
	liveRoCReReads            int
	casConflicts              int
	rocReReads                int
	rocRetryWrites            int
	rocRetrySuccesses         int
	rocIdempotentAborts       int
	budgetExhausted           int
	applyAfterDeleteForbidden int
	racingPruneNotFound       int
	racingDeleteNotFound      int
	racingStatusNotFound      int
	notFoundReconcileErrs     int
	notFoundRequeued          int
	otherNonCASWriteErrors    int
	nonCASRetries             int
	unexpectedScopeViolations int64
	backendOutOfScopeAttempts int
	reconciles                int
	queueSteps                int
}

func (s *contentionStats) add(o contentionStats) {
	s.staleCacheReads += o.staleCacheReads
	s.staleObjectReads += o.staleObjectReads
	s.liveRoCReReads += o.liveRoCReReads
	s.casConflicts += o.casConflicts
	s.rocReReads += o.rocReReads
	s.rocRetryWrites += o.rocRetryWrites
	s.rocRetrySuccesses += o.rocRetrySuccesses
	s.rocIdempotentAborts += o.rocIdempotentAborts
	s.budgetExhausted += o.budgetExhausted
	s.applyAfterDeleteForbidden += o.applyAfterDeleteForbidden
	s.racingPruneNotFound += o.racingPruneNotFound
	s.racingDeleteNotFound += o.racingDeleteNotFound
	s.racingStatusNotFound += o.racingStatusNotFound
	s.notFoundReconcileErrs += o.notFoundReconcileErrs
	s.notFoundRequeued += o.notFoundRequeued
	s.otherNonCASWriteErrors += o.otherNonCASWriteErrors
	s.nonCASRetries += o.nonCASRetries
	s.unexpectedScopeViolations += o.unexpectedScopeViolations
	s.backendOutOfScopeAttempts += o.backendOutOfScopeAttempts
	s.reconciles += o.reconciles
	s.queueSteps += o.queueSteps
}

type contentionResult struct {
	traceHash string
	stats     contentionStats
	trace     []string
}

type deleteRecord struct {
	obj    keyspace.Object
	delRev store.Rev
}

// commitTraceStore records committed object deletes so Apply-after-delete races
// are recognized only when the store history proves a delete occurred after readRev.
type commitTraceStore struct {
	tenant.Store
	tenantName       string
	unitPrefix       string
	onStoreUnitEvent func()

	mu      sync.Mutex
	deletes []deleteRecord
}

func (s *commitTraceStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	prevRev, _ := s.Store.CurrentRev(ctx)
	ok, newRev, err := s.Store.Txn(ctx, cmps, ops)
	if err != nil || !ok || newRev <= prevRev {
		return ok, newRev, err
	}
	unitChanged := false
	for _, op := range ops {
		if strings.HasPrefix(op.Key, s.unitPrefix) {
			unitChanged = true
		}
		if op.Type == store.OpDelete {
			if _, _, gerr := s.Store.Get(ctx, op.Key, prevRev); gerr == nil {
				if parsed, perr := keyspace.ParseRel(s.tenantName, op.Key); perr == nil && parsed.Family == keyspace.FamilyObject {
					s.mu.Lock()
					s.deletes = append(s.deletes, deleteRecord{obj: parsed.Object, delRev: newRev})
					s.mu.Unlock()
				}
			}
		}
	}
	if unitChanged && s.onStoreUnitEvent != nil {
		s.onStoreUnitEvent()
	}
	return true, newRev, nil
}

func (s *commitTraceStore) wasDeletedAfter(obj keyspace.Object, readRev int64) (store.Rev, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.deletes) - 1; i >= 0; i-- {
		d := s.deletes[i]
		if d.obj == obj && int64(d.delRev) > readRev {
			return d.delRev, true
		}
	}
	return 0, false
}

func scheduleMonotonicLag(q *sim.Queue, rng sim.Rand, minLag, maxLag int64, lastMs *int64, fn func()) {
	if maxLag <= 0 {
		fn()
		return
	}
	lag := minLag
	if span := maxLag - minLag + 1; span > 1 {
		lag += rng.Int64N(span)
	}
	deliverAt := max(q.NowMs()+lag, *lastMs)
	*lastMs = deliverAt
	q.ScheduleAt(deliverAt, fn)
}

// delayedWatchStream buffers upstream memstore watch events so sim.Queue delivers
// each revision monotonically into a production watchcache.Cache.
type delayedWatchStream struct {
	store.WatchStream
	ctx           context.Context
	out           chan store.Event
	rng           sim.Rand
	minLagMs      int64
	maxLagMs      int64
	lastDeliverMs int64

	mu      sync.Mutex
	pending []store.Event
}

func (s *delayedWatchStream) Events() <-chan store.Event { return s.out }

func (s *delayedWatchStream) Err() error {
	if err := s.WatchStream.Err(); err != nil {
		return err
	}
	return s.ctx.Err()
}

func (s *delayedWatchStream) popPending() []store.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pending) == 0 {
		return nil
	}
	evs := s.pending
	s.pending = nil
	return evs
}

type delayedWatchHub struct {
	mu      sync.Mutex
	streams []*delayedWatchStream
}

func (h *delayedWatchHub) register(st *delayedWatchStream) {
	h.mu.Lock()
	h.streams = append(h.streams, st)
	h.mu.Unlock()
}

func (h *delayedWatchHub) drain(q *sim.Queue, onDeliver func()) {
	h.mu.Lock()
	streams := slices.Clone(h.streams)
	h.mu.Unlock()
	for _, st := range streams {
		evs := st.popPending()
		for i := 0; i < len(evs); {
			rev := evs[i].Rev
			j := i + 1
			for j < len(evs) && evs[j].Rev == rev {
				j++
			}
			batch := slices.Clone(evs[i:j])
			i = j
			scheduleMonotonicLag(q, st.rng, st.minLagMs, st.maxLagMs, &st.lastDeliverMs, func() {
				hasData := false
				for _, evCopy := range batch {
					if evCopy.Type != store.EventProgress {
						hasData = true
					}
					select {
					case st.out <- evCopy:
					case <-st.ctx.Done():
						return
					}
				}
				// memstore does not emit unsolicited EventProgress; close the delivered
				// revision so watchcache.Cache.ClosedRev reflects the event that woke watches.
				if hasData {
					select {
					case st.out <- store.Event{Type: store.EventProgress, Rev: rev}:
					case <-st.ctx.Done():
						return
					}
				}
				synctest.Wait()
				onDeliver()
			})
		}
	}
}

type delayedWatchSource struct {
	watchcache.Source
	hub      *delayedWatchHub
	rng      sim.Rand
	minLagMs int64
	maxLagMs int64
}

func (s *delayedWatchSource) Watch(ctx context.Context, prefix string, fromRev store.Rev) (store.WatchStream, error) {
	inner, err := s.Source.Watch(ctx, prefix, fromRev)
	if err != nil {
		return nil, err
	}
	st := &delayedWatchStream{
		WatchStream: inner,
		ctx:         ctx,
		out:         make(chan store.Event),
		rng:         s.rng,
		minLagMs:    s.minLagMs,
		maxLagMs:    s.maxLagMs,
	}
	s.hub.register(st)
	go func() {
		defer close(st.out)
		for {
			select {
			case ev, ok := <-inner.Events():
				if !ok {
					return
				}
				st.mu.Lock()
				st.pending = append(st.pending, ev)
				st.mu.Unlock()
			case <-ctx.Done():
				return
			}
		}
	}()
	return st, nil
}

type laggingNodeCache struct {
	records       []liveness.Record
	rev           store.Rev
	q             *sim.Queue
	rng           sim.Rand
	minLagMs      int64
	maxLagMs      int64
	lastDeliverMs int64
	onUpdate      func()
}

func (c *laggingNodeCache) deliver(recs []liveness.Record, rev store.Rev) {
	cp := slices.Clone(recs)
	scheduleMonotonicLag(c.q, c.rng, c.minLagMs, c.maxLagMs, &c.lastDeliverMs, func() {
		c.records, c.rev = cp, rev
		if c.onUpdate != nil {
			c.onUpdate()
		}
	})
}

type pendingTimer struct {
	delayMs int64
	ch      chan time.Time
}

// runnerClock queues Controller.Run timers so the single sim.Queue loop schedules them
// deterministically after synctest.Wait without concurrent access to sim.Queue.
type runnerClock struct {
	q *sim.Queue

	mu      sync.Mutex
	pending []pendingTimer
}

func (c *runnerClock) Now() time.Time { return c.q.Clock().Now() }

func (c *runnerClock) After(d time.Duration) <-chan time.Time {
	ms := d.Milliseconds()
	if d > 0 && ms == 0 {
		ms = 1
	}
	ch := make(chan time.Time, 1)
	c.mu.Lock()
	c.pending = append(c.pending, pendingTimer{delayMs: ms, ch: ch})
	c.mu.Unlock()
	return ch
}

func (c *runnerClock) NewTimer(d time.Duration) sim.Timer {
	return ctrlInstantTimer{ch: c.After(d)}
}

func (c *runnerClock) drain(onFire func()) {
	c.mu.Lock()
	timers := c.pending
	c.pending = nil
	c.mu.Unlock()
	for _, pt := range timers {
		ch := pt.ch
		c.q.ScheduleAfter(pt.delayMs, func() {
			ch <- c.q.Clock().Now()
			synctest.Wait()
			onFire()
		})
	}
}

type recordedCtrlError struct {
	key string
	err error
}

// actorDriver cooperatively paces a production controller.Controller on sim.Queue
// so only one reconcile turn advances at a time while preserving WorkQueue, runWatch,
// and runWorker error handling.
type actorDriver struct {
	name           string
	q              *sim.Queue
	rng            sim.Rand
	maxKickDelayMs int64
	obs            *contentionStats
	logEvent       func(tag string, fields ...string)
	onFatalErr     func(error)
	rClock         *runnerClock
	cb             *contentionBackend

	resumeCh chan struct{}
	yieldCh  chan struct{}

	mu              sync.Mutex
	stopped         bool
	waitingTurn     bool
	kickScheduled   bool
	justFinished    bool
	nextYieldMs     int64
	recordedErrs    []recordedCtrlError
	awaitingRequeue map[string]bool
}

func newActorDriver(name string, q *sim.Queue, rng sim.Rand, maxKick int64, obs *contentionStats, logEvent func(string, ...string), onFatalErr func(error)) *actorDriver {
	return &actorDriver{
		name:            name,
		q:               q,
		rng:             rng,
		maxKickDelayMs:  maxKick,
		obs:             obs,
		logEvent:        logEvent,
		onFatalErr:      onFatalErr,
		rClock:          &runnerClock{q: q},
		resumeCh:        make(chan struct{}),
		yieldCh:         make(chan struct{}),
		awaitingRequeue: make(map[string]bool),
	}
}

func (d *actorDriver) wrapReconcile(fn func(ctx context.Context, key string) error) func(ctx context.Context, key string) error {
	return func(ctx context.Context, key string) error {
		d.mu.Lock()
		d.waitingTurn = true
		d.mu.Unlock()

		select {
		case <-d.resumeCh:
		case <-ctx.Done():
			return ctx.Err()
		}

		d.mu.Lock()
		if d.awaitingRequeue[key] {
			delete(d.awaitingRequeue, key)
			d.obs.notFoundRequeued++
			d.logEvent("notfound-requeued", d.name, key)
		}
		d.mu.Unlock()

		d.obs.reconciles++
		d.logEvent("reconcile-start", d.name, key)
		if d.cb != nil {
			d.cb.beginReconcile()
		}
		err := fn(ctx, key)
		if d.cb != nil {
			d.cb.endReconcile(err)
		}

		d.mu.Lock()
		stopped := d.stopped
		d.nextYieldMs = -1
		d.justFinished = true
		d.mu.Unlock()
		if stopped || ctx.Err() != nil {
			return err
		}
		d.yieldCh <- struct{}{}
		return err
	}
}

func (d *actorDriver) onControllerError(key string, err error) {
	d.mu.Lock()
	d.recordedErrs = append(d.recordedErrs, recordedCtrlError{key: key, err: err})
	d.mu.Unlock()
}

func (d *actorDriver) yieldAfter(delayMs int64) {
	if delayMs <= 0 {
		return
	}
	d.mu.Lock()
	if d.stopped {
		d.mu.Unlock()
		return
	}
	d.nextYieldMs = delayMs
	d.mu.Unlock()
	d.yieldCh <- struct{}{}
	<-d.resumeCh
}

func (d *actorDriver) schedulePendingKick(drainAll func()) {
	d.mu.Lock()
	if d.stopped || !d.waitingTurn || d.kickScheduled {
		d.mu.Unlock()
		return
	}
	d.kickScheduled = true
	minOne := d.justFinished
	d.justFinished = false
	d.mu.Unlock()

	var delay int64
	if d.maxKickDelayMs > 0 {
		if minOne {
			delay = 1 + d.rng.Int64N(d.maxKickDelayMs)
		} else {
			delay = d.rng.Int64N(d.maxKickDelayMs + 1)
		}
	}
	d.q.ScheduleAfter(delay, func() {
		d.runTurnStep(drainAll)
	})
}

func (d *actorDriver) runTurnStep(drainAll func()) {
	d.mu.Lock()
	if d.stopped {
		d.mu.Unlock()
		return
	}
	d.waitingTurn = false
	d.kickScheduled = false
	d.mu.Unlock()

	d.resumeCh <- struct{}{}
	<-d.yieldCh

	d.mu.Lock()
	nextYield := d.nextYieldMs
	d.mu.Unlock()

	synctest.Wait()
	drainAll()

	if nextYield > 0 {
		d.q.ScheduleAfter(nextYield, func() {
			d.runTurnStep(drainAll)
		})
	}
}

func (d *actorDriver) drainRecordedErrors() {
	d.mu.Lock()
	errs := d.recordedErrs
	d.recordedErrs = nil
	d.mu.Unlock()
	for _, rec := range errs {
		err := rec.err
		switch {
		case errors.Is(err, controller.ErrConflictBudgetExhausted) ||
			controller.ClassifyWriteError(err) == controller.DispositionReReadOnIndeterminate:
			d.obs.budgetExhausted++
			d.logEvent("budget-exhausted", d.name, rec.key)
		case errors.Is(err, resource.ErrNotFound):
			d.obs.notFoundReconcileErrs++
			d.mu.Lock()
			d.awaitingRequeue[rec.key] = true
			d.mu.Unlock()
			d.logEvent("reconcile-notfound", d.name, rec.key, err.Error())
		case d.cb != nil && d.cb.consumeProvenApplyAfterDelete(err):
			d.logEvent("reconcile-apply-after-delete-forbidden", d.name, rec.key)
		case !errors.Is(err, context.Canceled):
			d.logEvent("reconcile-err", d.name, rec.key, err.Error())
			d.onFatalErr(fmt.Errorf("actor %s key %s: %w", d.name, rec.key, err))
		}
	}
}

type actorClock struct{ driver *actorDriver }

func (c actorClock) Now() time.Time { return c.driver.q.Clock().Now() }

func (c actorClock) After(d time.Duration) <-chan time.Time {
	ms := d.Milliseconds()
	if d > 0 && ms == 0 {
		ms = 1
	}
	c.driver.yieldAfter(ms)
	ch := make(chan time.Time, 1)
	ch <- c.Now()
	return ch
}

func (c actorClock) NewTimer(d time.Duration) sim.Timer { return ctrlInstantTimer{ch: c.After(d)} }

// contentionBackend serves only the initial reconcile input from lagging production
// watchcache.Cache snapshots while routing RoC re-reads and all writes directly to
// the live production ObjectsBackend.
type contentionBackend struct {
	driver        *actorDriver
	base          controller.Backend
	liveStore     tenant.Store
	traceStore    *commitTraceStore
	wlCache       *watchcache.Cache
	unitCache     *watchcache.Cache
	nodeCache     *laggingNodeCache
	liveNodes     *liveness.Registry
	obs           *contentionStats
	maxRPCDelayMs int64
	allowedScope  controller.ControllerScope

	reconcileInputReadDone bool
	inConflict             bool
	reReadDone             bool
	lastNonCAS             bool
	conflictObj            keyspace.Object
	lastNonCASObj          keyspace.Object
	provenApplyAfterDelete error
}

func (b *contentionBackend) beginReconcile() {
	b.reconcileInputReadDone = false
	b.inConflict, b.reReadDone, b.lastNonCAS = false, false, false
	b.conflictObj, b.lastNonCASObj = keyspace.Object{}, keyspace.Object{}
	b.provenApplyAfterDelete = nil
}

func (b *contentionBackend) endReconcile(err error) {
	if b.inConflict && b.reReadDone && err == nil {
		b.obs.rocIdempotentAborts++
		b.driver.logEvent("roc-idempotent-abort", b.driver.name, b.conflictObj.Name)
	}
	b.inConflict, b.reReadDone, b.lastNonCAS = false, false, false
	b.conflictObj, b.lastNonCASObj = keyspace.Object{}, keyspace.Object{}
}

func (b *contentionBackend) consumeProvenApplyAfterDelete(err error) bool {
	if b.provenApplyAfterDelete != nil && errors.Is(err, b.provenApplyAfterDelete) {
		b.provenApplyAfterDelete = nil
		return true
	}
	return false
}

func (b *contentionBackend) yieldRPC(ctx context.Context) error {
	if b.maxRPCDelayMs > 0 {
		b.driver.yieldAfter(1 + b.driver.rng.Int64N(b.maxRPCDelayMs))
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}

func (b *contentionBackend) cacheFor(group, kind string) *watchcache.Cache {
	if group == work.GroupWork && kind == work.KindWorkload {
		return b.wlCache
	}
	if group == work.GroupWork && kind == work.KindUnit {
		return b.unitCache
	}
	return nil
}

func (b *contentionBackend) checkBackendBoundary(req controller.Request) {
	if b.allowedScope.Name == "" {
		return
	}
	if err := controller.InScope(b.allowedScope, req); err != nil {
		b.obs.backendOutOfScopeAttempts++
		b.driver.logEvent("backend-out-of-scope", b.driver.name, req.Verb.String(), req.Object.Name)
	}
}

func (b *contentionBackend) Get(ctx context.Context, tenantName string, obj keyspace.Object) (lkal.Record, bool, error) {
	b.checkBackendBoundary(controller.Request{
		Tenant: tenantName, Object: obj, Entrance: controller.EntranceNone, Verb: controller.VerbGet,
	})
	if err := b.yieldRPC(ctx); err != nil {
		return lkal.Record{}, false, err
	}
	if b.lastNonCAS && obj == b.lastNonCASObj {
		b.obs.nonCASRetries++
	}
	useCache := !b.reconcileInputReadDone
	b.reconcileInputReadDone = true
	if !useCache {
		if b.inConflict && obj == b.conflictObj {
			b.obs.rocReReads++
			b.reReadDone = true
			b.driver.logEvent("roc-reread", b.driver.name, obj.Kind, obj.Name)
		}
		b.obs.liveRoCReReads++
		return b.base.Get(ctx, tenantName, obj)
	}
	c := b.cacheFor(obj.Group, obj.Kind)
	if c == nil {
		return b.base.Get(ctx, tenantName, obj)
	}
	relKey, err := (keyspace.Key{Family: keyspace.FamilyObject, Tenant: tenantName, Object: obj}).Rel()
	if err != nil {
		return lkal.Record{}, false, err
	}
	closedRev, ready := c.ClosedRev()
	if !ready {
		return b.base.Get(ctx, tenantName, obj)
	}
	if storeRev, _ := b.liveStore.CurrentRev(ctx); closedRev < storeRev {
		b.obs.staleCacheReads++
	}
	kv, _, gerr := c.Get(ctx, relKey, closedRev)
	liveKV, _, liveErr := b.liveStore.Get(ctx, relKey, 0)
	if errors.Is(gerr, store.ErrNotFound) {
		if liveErr == nil {
			b.obs.staleObjectReads++
			b.driver.logEvent("stale-get-missing", b.driver.name, obj.Kind, obj.Name)
		}
		return lkal.Record{}, false, nil
	}
	if gerr != nil {
		return lkal.Record{}, false, gerr
	}
	if errors.Is(liveErr, store.ErrNotFound) || (liveErr == nil && kv.ModRev < liveKV.ModRev) {
		b.obs.staleObjectReads++
		b.driver.logEvent("stale-get", b.driver.name, obj.Kind, obj.Name,
			strconv.FormatInt(int64(kv.ModRev), 10), strconv.FormatInt(int64(liveKV.ModRev), 10))
	}
	doc, derr := resource.DecodeObject(obj, kv.Value, kv.ModRev)
	return doc, derr == nil, derr
}

func (b *contentionBackend) List(ctx context.Context, tenantName, group, kind string, opts resource.ListOptions) (resource.ListResult, error) {
	if err := b.yieldRPC(ctx); err != nil {
		return resource.ListResult{}, err
	}
	c := b.cacheFor(group, kind)
	if c == nil {
		return b.base.List(ctx, tenantName, group, kind, opts)
	}
	prefix, err := keyspace.ObjectPrefix(group, kind)
	if err != nil {
		return resource.ListResult{}, err
	}
	closedRev, ready := c.ClosedRev()
	if !ready {
		return b.base.List(ctx, tenantName, group, kind, opts)
	}
	storeRev, _ := b.liveStore.CurrentRev(ctx)
	if closedRev < storeRev {
		b.obs.staleCacheReads++
	}
	atRev := opts.AtRev
	if atRev == 0 {
		atRev = closedRev
	}
	kvs, rev, cont, err := c.Range(ctx, prefix, atRev, opts.Limit, opts.Continue)
	if err != nil {
		return resource.ListResult{}, err
	}
	if liveKVs, _, _, liveErr := b.liveStore.Range(ctx, prefix, 0, 0, ""); liveErr == nil && kvsStale(kvs, liveKVs) {
		b.obs.staleObjectReads++
		b.driver.logEvent("stale-list", b.driver.name, kind, strconv.FormatInt(int64(rev), 10), strconv.FormatInt(int64(storeRev), 10))
	}
	items := make([]lkal.Record, 0, len(kvs))
	for _, kv := range kvs {
		parsed, perr := keyspace.ParseRel(tenantName, kv.Key)
		if perr != nil {
			return resource.ListResult{}, perr
		}
		doc, derr := resource.DecodeObject(parsed.Object, kv.Value, kv.ModRev)
		if derr != nil {
			return resource.ListResult{}, derr
		}
		items = append(items, doc)
	}
	return resource.ListResult{Items: items, Revision: rev, Continue: cont}, nil
}

func kvsStale(cached, live []store.KV) bool {
	if len(cached) != len(live) {
		return true
	}
	for i := range cached {
		if cached[i].Key != live[i].Key || cached[i].ModRev < live[i].ModRev {
			return true
		}
	}
	return false
}

func (b *contentionBackend) HasBackRef(ctx context.Context, tenantName string, target, source keyspace.Object) (bool, error) {
	if err := b.yieldRPC(ctx); err != nil {
		return false, err
	}
	return b.base.HasBackRef(ctx, tenantName, target, source)
}

func (b *contentionBackend) ListNodes(ctx context.Context) ([]liveness.Record, store.Rev, error) {
	if err := b.yieldRPC(ctx); err != nil {
		return nil, 0, err
	}
	if b.nodeCache == nil {
		return b.base.ListNodes(ctx)
	}
	if _, liveRev, err := b.liveNodes.List(ctx); err == nil && b.nodeCache.rev < liveRev {
		b.obs.staleCacheReads++
	}
	return slices.Clone(b.nodeCache.records), b.nodeCache.rev, nil
}

func (b *contentionBackend) wrapWrite(ctx context.Context, obj keyspace.Object, op string, declRev int64, fn func() error) error {
	if b.lastNonCAS && obj == b.lastNonCASObj {
		b.obs.nonCASRetries++
	}
	isRetry := b.inConflict && b.reReadDone && obj == b.conflictObj
	if isRetry {
		b.obs.rocRetryWrites++
		b.driver.logEvent("roc-retry-write", b.driver.name, op, obj.Name)
	}
	if err := b.yieldRPC(ctx); err != nil {
		return err
	}
	err := fn()
	if err == nil {
		if isRetry {
			b.obs.rocRetrySuccesses++
			b.driver.logEvent("roc-retry-ok", b.driver.name, op, obj.Name)
		}
		b.inConflict, b.reReadDone, b.conflictObj = false, false, keyspace.Object{}
		return nil
	}
	if resource.IsTransientCASConflict(err) {
		b.obs.casConflicts++
		b.inConflict, b.reReadDone, b.conflictObj = true, false, obj
		b.driver.logEvent("cas-conflict", b.driver.name, op, obj.Name, err.Error())
		return err
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	b.lastNonCAS, b.lastNonCASObj = true, obj
	if errors.Is(err, resource.ErrNotFound) {
		switch op {
		case "prune":
			b.obs.racingPruneNotFound++
		case "delete":
			b.obs.racingDeleteNotFound++
		default:
			b.obs.racingStatusNotFound++
		}
		b.driver.logEvent("racing-notfound", b.driver.name, op, obj.Name, err.Error())
		return err
	}
	if op == "apply" && declRev > 0 && b.traceStore != nil {
		var envErr *envelope.Error
		if errors.As(err, &envErr) && envErr.Kind == envelope.ErrForbidden && envErr.Path == resource.RevisionPath {
			if delRev, ok := b.traceStore.wasDeletedAfter(obj, declRev); ok {
				b.obs.applyAfterDeleteForbidden++
				b.provenApplyAfterDelete = err
				b.driver.logEvent("apply-after-delete-forbidden", b.driver.name, obj.Name,
					strconv.FormatInt(declRev, 10), strconv.FormatInt(int64(delRev), 10))
				return err
			}
		}
	}
	b.obs.otherNonCASWriteErrors++
	b.driver.logEvent("non-cas-write-err", b.driver.name, op, obj.Name, err.Error())
	return err
}

func (b *contentionBackend) Apply(ctx context.Context, t string, p refs.Principal, decl lkal.Record, opts resource.ApplyOptions) (res resource.ApplyResult, err error) {
	obj, _ := envelope.Object(decl)
	declCopy := decl
	b.checkBackendBoundary(controller.Request{
		Tenant: t, Object: obj, Entrance: controller.EntranceSpec, Verb: controller.VerbApply, Declaration: &declCopy,
	})
	err = b.wrapWrite(ctx, obj, "apply", controller.EnvelopeRevision(decl), func() error {
		var werr error
		res, werr = b.base.Apply(ctx, t, p, decl, opts)
		return werr
	})
	return res, err
}

func (b *contentionBackend) Prune(ctx context.Context, t string, p refs.Principal, decl lkal.Record, opts resource.ApplyOptions) (res resource.ApplyResult, err error) {
	obj, _ := envelope.Object(decl)
	declCopy := decl
	b.checkBackendBoundary(controller.Request{
		Tenant: t, Object: obj, Entrance: controller.EntranceSpec, Verb: controller.VerbPrune, Declaration: &declCopy,
	})
	err = b.wrapWrite(ctx, obj, "prune", controller.EnvelopeRevision(decl), func() error {
		var werr error
		res, werr = b.base.Prune(ctx, t, p, decl, opts)
		return werr
	})
	return res, err
}

func (b *contentionBackend) Delete(ctx context.Context, t string, obj keyspace.Object, rev int64) error {
	b.checkBackendBoundary(controller.Request{
		Tenant: t, Object: obj, Entrance: controller.EntranceSpec, Verb: controller.VerbDelete,
	})
	return b.wrapWrite(ctx, obj, "delete", rev, func() error { return b.base.Delete(ctx, t, obj, rev) })
}

func (b *contentionBackend) UpdateStatus(ctx context.Context, t string, cand lkal.Record) (res lkal.Record, err error) {
	obj, _ := envelope.Object(cand)
	b.checkBackendBoundary(controller.Request{
		Tenant: t, Object: obj, Entrance: controller.EntranceStatus, Verb: controller.VerbUpdateStatus,
	})
	err = b.wrapWrite(ctx, obj, "updateStatus", controller.EnvelopeRevision(cand), func() error {
		var werr error
		res, werr = b.base.UpdateStatus(ctx, t, cand)
		return werr
	})
	return res, err
}

func (b *contentionBackend) PatchStatus(ctx context.Context, t string, obj keyspace.Object, ops []patch.Op) (res lkal.Record, err error) {
	var statusPaths []ownership.Path
	for _, op := range ops {
		if op.Path == resource.RevisionPath {
			continue
		}
		if p, perr := ownership.ParsePath(op.Path); perr == nil {
			statusPaths = append(statusPaths, p)
		}
	}
	b.checkBackendBoundary(controller.Request{
		Tenant: t, Object: obj, Entrance: controller.EntranceStatus, Verb: controller.VerbPatchStatus, StatusPaths: statusPaths,
	})
	err = b.wrapWrite(ctx, obj, "patchStatus", 0, func() error {
		var werr error
		res, werr = b.base.PatchStatus(ctx, t, obj, ops)
		return werr
	})
	return res, err
}

func runUnitToRunningPhase(tenantName, unitName string, spec work.UnitSpec, nowMs int64) (work.Phase, error) {
	specRec, _ := work.EncodeUnitSpec(spec)
	nu, err := work.ToNodeUnit(tenantName, unitName, specRec)
	if err != nil {
		return "", err
	}
	st := lifecycle.InitState()
	st = lifecycle.ApplyEvent(nu.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvStartRequested, NowMs: nowMs})
	st = lifecycle.ApplyEvent(nu.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvNetnsCreated, NowMs: nowMs})
	for idx := range nu.Lifecycle.CNICount {
		st = lifecycle.ApplyEvent(nu.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvCNIAdded, CNIIndex: idx, NowMs: nowMs})
	}
	st = lifecycle.ApplyEvent(nu.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvImageReady, NowMs: nowMs})
	st = lifecycle.ApplyEvent(nu.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvContainerCreated, NowMs: nowMs})
	st = lifecycle.ApplyEvent(nu.Lifecycle, st, lifecycle.Event{Kind: lifecycle.EvTaskStarted, NowMs: nowMs})
	return work.ProjectLifecyclePhase(st), nil
}

func unitOwnerKeyFunc(tenantName string) func(ev watchcache.Event) (string, bool) {
	return func(ev watchcache.Event) (string, bool) {
		parsed, err := keyspace.ParseRel(tenantName, ev.Key)
		if err != nil {
			return "", false
		}
		if ev.Type == watchcache.EventPut && len(ev.Value) > 0 {
			if doc, derr := resource.DecodeObject(parsed.Object, ev.Value, ev.Rev); derr == nil {
				if u, uerr := controller.DecodeUnitItem(doc); uerr == nil {
					if owner, ok := controller.ParseWorkloadFromUnitName(u); ok {
						return owner, true
					}
				}
			}
		}
		if idx := strings.LastIndex(parsed.Object.Name, "-"); idx > 0 {
			return parsed.Object.Name[:idx], true
		}
		return "", false
	}
}

func runContentionSim(seed uint64, enableInterference bool) (contentionResult, error) {
	ctx, cancelAll := context.WithCancel(context.Background())
	defer cancelAll()

	const (
		tenantName   = "alpha"
		workloadName = "web"
		maxSteps     = 30_000
	)
	q := sim.NewQueue(seed)
	qClk := q.Clock()
	cacheClk := sim.NewFakeClock(sim.DefaultEpoch)
	var (
		obs    contentionStats
		trace  []string
		simErr error
	)
	recordErr := func(err error) {
		if err != nil && simErr == nil {
			simErr = err
		}
	}
	logEvent := func(tag string, fields ...string) {
		q.Record(tag, fields...)
		if len(trace) < 400 {
			trace = append(trace, fmt.Sprintf("t=%dms %s %s", q.NowMs(), tag, strings.Join(fields, " ")))
		}
	}

	root := memstore.New()
	tReg := tenant.NewRegistry(root)
	if err := tReg.Register(ctx, tenantName); err != nil {
		return contentionResult{}, err
	}
	rawView, err := tReg.View(ctx, tenantName)
	if err != nil {
		return contentionResult{}, err
	}
	wlPrefix, _ := keyspace.ObjectPrefix(work.GroupWork, work.KindWorkload)
	unitPrefix, _ := keyspace.ObjectPrefix(work.GroupWork, work.KindUnit)

	var onStoreUnitEvent func()
	traceStore := &commitTraceStore{
		Store:      rawView,
		tenantName: tenantName,
		unitPrefix: unitPrefix,
		onStoreUnitEvent: func() {
			if onStoreUnitEvent != nil {
				onStoreUnitEvent()
			}
		},
	}

	objs := resource.NewObjects(traceStore, resource.Config{
		Now:           qClk.Now,
		Rand:          sim.RandReader(q.SubRand(10)),
		Tenant:        tenantName,
		Schemas:       work.Schemas(),
		Authorizer:    ctrlAllowAllRefs{},
		ScopeResolver: ctrlScopeResolver,
	})
	nReg := liveness.NewRegistryWithClock(root, qClk)
	baseBackend := controller.NewObjectsBackend(map[string]controller.TenantObjects{
		tenantName: {Objects: objs, Store: rawView},
	}, nReg)

	nodeNames := []string{"node-0", "node-1"}
	for i, n := range nodeNames {
		rec, err := nReg.Register(ctx, n, "rack-0", int64(100+i))
		if err != nil {
			return contentionResult{}, err
		}
		if out, err := nReg.SetReady(ctx, rec, int64(200+i)); err != nil || out != liveness.Committed {
			return contentionResult{}, fmt.Errorf("SetReady(%s): (%v, %v)", n, out, err)
		}
	}
	evictNode0 := func() error {
		rec, err := nReg.Get(ctx, "node-0")
		if err != nil {
			return err
		}
		if out, err := nReg.SetNotReady(ctx, rec, 300); err != nil || out != liveness.Committed {
			return fmt.Errorf("SetNotReady(node-0): (%v, %v)", out, err)
		}
		rec, err = nReg.Get(ctx, "node-0")
		if err != nil {
			return err
		}
		if out, err := nReg.GrantEviction(ctx, rec, 400, len(nodeNames)); err != nil || out != liveness.Committed {
			return fmt.Errorf("GrantEviction(node-0): (%v, %v)", out, err)
		}
		logEvent("node-evicted", "node-0")
		return nil
	}
	if !enableInterference {
		if err := evictNode0(); err != nil {
			return contentionResult{}, err
		}
	}

	initNodes, initNodeRev, err := nReg.List(ctx)
	if err != nil {
		return contentionResult{}, err
	}

	wlScope := controller.WorkloadControllerScope(tenantName)
	plScope := controller.UnitPlacementControllerScope(tenantName)
	if !controller.ScopesDisjoint(wlScope, plScope) {
		return contentionResult{}, errors.New("workload and placement scopes are not disjoint")
	}
	onViolation := func(req controller.Request, verr error) {
		obs.unexpectedScopeViolations++
		logEvent("scope-violation", req.Verb.String(), verr.Error())
	}

	hub := &delayedWatchHub{}
	var (
		caches   []*watchcache.Cache
		drivers  []*actorDriver
		clients  []*controller.ScopedClient
		ctrlDone []chan struct{}
	)
	defer func() {
		for _, d := range drivers {
			d.mu.Lock()
			d.stopped = true
			d.mu.Unlock()
		}
		cancelAll()
		synctest.Wait()
		for _, ch := range ctrlDone {
			<-ch
		}
		for _, c := range caches {
			c.Close()
		}
	}()

	var drainAll func()
	drainAll = func() {
		hub.drain(q, drainAll)
		for _, d := range drivers {
			d.drainRecordedErrors()
			d.rClock.drain(drainAll)
			d.schedulePendingKick(drainAll)
		}
	}

	newCache := func(prefix string, rng sim.Rand, minLag, maxLag int64) (*watchcache.Cache, error) {
		src := &delayedWatchSource{
			Source:   rawView,
			hub:      hub,
			rng:      rng,
			minLagMs: minLag,
			maxLagMs: maxLag,
		}
		c, cerr := watchcache.New(src, prefix, watchcache.Config{
			Clock:            cacheClk,
			ProgressInterval: time.Hour,
			BookmarkInterval: time.Hour,
		})
		if cerr != nil {
			return nil, cerr
		}
		caches = append(caches, c)
		return c, nil
	}

	addWorkloadController := func(name string, stream uint64, minLag, maxLag, maxRPC, maxKick int64) error {
		d := newActorDriver(name, q, q.SubRand(stream), maxKick, &obs, logEvent, recordErr)
		wlCache, err := newCache(wlPrefix, q.SubRand(stream+1), minLag, maxLag)
		if err != nil {
			return err
		}
		unitCache, err := newCache(unitPrefix, q.SubRand(stream+2), minLag, maxLag)
		if err != nil {
			return err
		}
		cb := &contentionBackend{
			driver: d, base: baseBackend, liveStore: rawView, traceStore: traceStore,
			wlCache: wlCache, unitCache: unitCache, obs: &obs, maxRPCDelayMs: maxRPC,
			allowedScope: wlScope,
		}
		d.cb = cb
		client, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: wlScope, Principal: ctrlWorkload, Backend: cb,
			Clock: actorClock{driver: d}, Rand: q.SubRand(stream + 3), OnScopeViolation: onViolation,
		})
		if err != nil {
			return err
		}
		ctrl, err := controller.NewController(controller.RunnerConfig{
			Client:       client,
			Clock:        d.rClock,
			RequeueDelay: 15 * time.Millisecond,
			Watches: []controller.WatchSource{
				{Tenant: tenantName, Group: work.GroupWork, Kind: work.KindWorkload, Cache: wlCache},
				{Tenant: tenantName, Group: work.GroupWork, Kind: work.KindUnit, Cache: unitCache, KeyFunc: unitOwnerKeyFunc(tenantName)},
			},
			Reconcile: d.wrapReconcile(func(rctx context.Context, key string) error {
				return controller.ExecuteWorkloadReconcile(rctx, client, tenantName, key)
			}),
			OnError: d.onControllerError,
		})
		if err != nil {
			return err
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = ctrl.Run(ctx)
		}()
		drivers = append(drivers, d)
		clients = append(clients, client)
		ctrlDone = append(ctrlDone, done)
		return nil
	}

	addPlacementController := func(name string, stream uint64, minLag, maxLag, maxRPC, maxKick int64) (*laggingNodeCache, error) {
		d := newActorDriver(name, q, q.SubRand(stream), maxKick, &obs, logEvent, recordErr)
		unitCache, err := newCache(unitPrefix, q.SubRand(stream+1), minLag, maxLag)
		if err != nil {
			return nil, err
		}
		cb := &contentionBackend{
			driver: d, base: baseBackend, liveStore: rawView, traceStore: traceStore,
			unitCache: unitCache, liveNodes: nReg, obs: &obs, maxRPCDelayMs: maxRPC,
			allowedScope: plScope,
		}
		d.cb = cb
		client, err := controller.NewScopedClient(controller.ClientConfig{
			Scope: plScope, Principal: ctrlPlacement, Backend: cb,
			Clock: actorClock{driver: d}, Rand: q.SubRand(stream + 3), OnScopeViolation: onViolation,
		})
		if err != nil {
			return nil, err
		}
		ctrl, err := controller.NewController(controller.RunnerConfig{
			Client:       client,
			Clock:        d.rClock,
			RequeueDelay: 15 * time.Millisecond,
			Watches: []controller.WatchSource{
				{Tenant: tenantName, Group: work.GroupWork, Kind: work.KindUnit, Cache: unitCache},
			},
			Reconcile: d.wrapReconcile(func(rctx context.Context, key string) error {
				return controller.ExecutePlacementReconcile(rctx, client, tenantName, key)
			}),
			OnError: d.onControllerError,
		})
		if err != nil {
			return nil, err
		}
		nodeCache := &laggingNodeCache{
			records: slices.Clone(initNodes), rev: initNodeRev,
			q: q, rng: q.SubRand(stream + 2), minLagMs: minLag, maxLagMs: maxLag,
			onUpdate: func() {
				if closedRev, ready := unitCache.ClosedRev(); ready {
					if kvs, _, _, rerr := unitCache.Range(ctx, unitPrefix, closedRev, 0, ""); rerr == nil {
						for _, kv := range kvs {
							if parsed, perr := keyspace.ParseRel(tenantName, kv.Key); perr == nil {
								ctrl.Enqueue(parsed.Object.Name)
							}
						}
					}
				}
				synctest.Wait()
				drainAll()
			},
		}
		cb.nodeCache = nodeCache
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = ctrl.Run(ctx)
		}()
		drivers = append(drivers, d)
		clients = append(clients, client)
		ctrlDone = append(ctrlDone, done)
		return nodeCache, nil
	}

	var plNodeC *laggingNodeCache
	if enableInterference {
		if err = addWorkloadController("wl-a", 100, 5, 16, 4, 3); err != nil {
			return contentionResult{}, err
		}
		if err = addWorkloadController("wl-b", 200, 8, 22, 5, 3); err != nil {
			return contentionResult{}, err
		}
		if plNodeC, err = addPlacementController("pl", 300, 4, 14, 4, 3); err != nil {
			return contentionResult{}, err
		}
	} else {
		if err = addWorkloadController("wl-a", 100, 0, 0, 0, 0); err != nil {
			return contentionResult{}, err
		}
		if plNodeC, err = addPlacementController("pl", 300, 0, 0, 0, 0); err != nil {
			return contentionResult{}, err
		}
	}

	synctest.Wait()
	drainAll()

	nodeRng := q.SubRand(400)
	nodeScheduled := false
	var scheduleNodePass func(delayMs int64)
	runNodePass := func() {
		nodeScheduled = false
		if simErr != nil {
			return
		}
		recs, _, err := nReg.List(ctx)
		if err != nil {
			recordErr(err)
			return
		}
		healthy := make(map[string]bool, len(recs))
		for _, r := range recs {
			if r.State == detector.StateReady && !r.Evictable {
				healthy[r.Node] = true
			}
		}
		list, err := objs.List(ctx, work.GroupWork, work.KindUnit, resource.ListOptions{})
		if err != nil {
			recordErr(err)
			return
		}
		needRetry := false
		for _, doc := range list.Items {
			u, derr := controller.DecodeUnitItem(doc)
			if derr != nil {
				recordErr(derr)
				return
			}
			uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: u.Name}
			var ops []patch.Op
			if u.Spec.Placement == nil || !healthy[u.Spec.Placement.Node] {
				if u.Status.Phase != work.PhaseRunning {
					continue
				}
				stopped := work.ProjectLifecyclePhase(lifecycle.State{Phase: lifecycle.PhaseStopped})
				ops = []patch.Op{
					{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(u.Revision)},
					{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum(stopped)},
					{Kind: patch.OpSet, Path: "status/condition/" + work.ConditionReady, Value: lkal.Record{Fields: []lkal.Field{
						{Key: "state", Value: lkal.Enum("false")},
						{Key: "reason", Value: lkal.String("NodeEvicted")},
					}}},
				}
			} else {
				if u.Status.Phase == work.PhaseRunning && u.Status.AssignedNode == u.Spec.Placement.Node &&
					u.Status.Conditions[work.ConditionReady].State == "true" {
					continue
				}
				phase, perr := runUnitToRunningPhase(tenantName, u.Name, u.Spec, q.NowMs())
				if perr != nil {
					recordErr(perr)
					return
				}
				ops = []patch.Op{
					{Kind: patch.OpTest, Path: resource.RevisionPath, Value: lkal.Int(u.Revision)},
					{Kind: patch.OpSet, Path: "status/phase", Value: lkal.Enum(phase)},
					{Kind: patch.OpSet, Path: "status/assignedNode", Value: lkal.String(u.Spec.Placement.Node)},
					{Kind: patch.OpSet, Path: "status/condition/" + work.ConditionReady, Value: lkal.Record{Fields: []lkal.Field{
						{Key: "state", Value: lkal.Enum("true")},
						{Key: "reason", Value: lkal.String("Running")},
					}}},
				}
			}
			if _, perr := objs.PatchStatus(ctx, uObj, ops); perr != nil {
				if resource.IsTransientCASConflict(perr) || errors.Is(perr, resource.ErrNotFound) {
					needRetry = true
					continue
				}
				recordErr(perr)
				return
			}
			logEvent("node-status-update", u.Name)
		}
		synctest.Wait()
		drainAll()
		if needRetry {
			scheduleNodePass(6)
		}
	}
	scheduleNodePass = func(delayMs int64) {
		if nodeScheduled {
			return
		}
		nodeScheduled = true
		q.ScheduleAfter(delayMs, runNodePass)
	}
	onStoreUnitEvent = func() {
		delay := int64(3)
		if enableInterference {
			delay = 3 + nodeRng.Int64N(10)
		}
		scheduleNodePass(delay)
	}

	adminRng := q.SubRand(500)
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: workloadName}
	finalSpec := work.WorkloadSpec{
		Replicas: 1,
		Template: work.ContainerTemplate{
			Image: "ghcr.io/example/web:v3",
			Env:   map[string]string{"MODE": "final"},
		},
	}
	writeWorkload := func(spec work.WorkloadSpec, create bool, tag string) {
		if simErr != nil {
			return
		}
		specRec, err := work.EncodeWorkloadSpec(spec)
		if err != nil {
			recordErr(err)
			return
		}
		if create {
			_, err = objs.Create(ctx, ctrlAdmin, controller.BuildSpecEnvelope(wlObj, 0, specRec))
		} else {
			var cur lkal.Record
			if cur, err = objs.Get(ctx, wlObj); err == nil {
				_, err = objs.Update(ctx, ctrlAdmin, controller.BuildSpecEnvelope(wlObj, controller.EnvelopeRevision(cur), specRec))
			}
		}
		if err != nil {
			recordErr(err)
			return
		}
		logEvent("admin-write", tag)
		synctest.Wait()
		drainAll()
	}

	if enableInterference {
		q.ScheduleAt(5, func() {
			writeWorkload(work.WorkloadSpec{
				Replicas: 2,
				Template: work.ContainerTemplate{
					Image: "ghcr.io/example/web:v1",
					Env:   map[string]string{"MODE": "init", "TMP": "1"},
				},
			}, true, "v1")
		})
		q.ScheduleAt(28+adminRng.Int64N(18), func() {
			if err := evictNode0(); err != nil {
				recordErr(err)
				return
			}
			if recs, rev, err := nReg.List(ctx); err != nil {
				recordErr(err)
				return
			} else {
				plNodeC.deliver(recs, rev)
			}
			scheduleNodePass(2)
			writeWorkload(work.WorkloadSpec{
				Replicas: 2,
				Template: work.ContainerTemplate{
					Image: "ghcr.io/example/web:v2",
					Env:   map[string]string{"MODE": "wave1"},
				},
			}, false, "v2-prune")
		})
		q.ScheduleAt(62+adminRng.Int64N(22), func() {
			writeWorkload(finalSpec, false, "v3-final")
		})
	} else {
		q.ScheduleAt(5, func() { writeWorkload(finalSpec, true, "v3-final") })
	}

	for obs.queueSteps < maxSteps {
		if !q.Step() {
			break
		}
		obs.queueSteps++
		drainAll()
		if simErr != nil {
			break
		}
	}
	res := contentionResult{traceHash: q.TraceHash(), stats: obs, trace: trace}
	if simErr != nil {
		return res, simErr
	}
	if q.Pending() > 0 {
		return res, fmt.Errorf("did not reach quiescence within %d steps (pending=%d, stats=%+v)", maxSteps, q.Pending(), obs)
	}
	var totalClientViolations int64
	for _, c := range clients {
		totalClientViolations += c.ScopeViolations()
	}
	if totalClientViolations != obs.unexpectedScopeViolations {
		return res, fmt.Errorf("client ScopeViolations=%d != unexpected(%d)", totalClientViolations, obs.unexpectedScopeViolations)
	}
	res.stats = obs

	if err := checkContentionInvariants(ctx, objs, nReg, tenantName, workloadName, finalSpec, drivers, obs); err != nil {
		return res, err
	}
	return res, nil
}

func checkContentionInvariants(
	ctx context.Context,
	objs *resource.Objects,
	nReg *liveness.Registry,
	tenantName, workloadName string,
	finalSpec work.WorkloadSpec,
	drivers []*actorDriver,
	obs contentionStats,
) error {
	if obs.unexpectedScopeViolations != 0 {
		return fmt.Errorf("unexpectedScopeViolations = %d, want 0", obs.unexpectedScopeViolations)
	}
	if obs.backendOutOfScopeAttempts != 0 {
		return fmt.Errorf("out-of-scope request reached backend: backendOutOfScopeAttempts = %d", obs.backendOutOfScopeAttempts)
	}
	if obs.otherNonCASWriteErrors != 0 {
		return fmt.Errorf("unexpected non-CAS write errors = %d (stats=%+v)", obs.otherNonCASWriteErrors, obs)
	}
	if obs.nonCASRetries != 0 {
		return fmt.Errorf("retried after non-CAS error inside RoC: nonCASRetries = %d", obs.nonCASRetries)
	}
	for _, d := range drivers {
		d.mu.Lock()
		awaiting := len(d.awaitingRequeue)
		waiting := d.waitingTurn
		d.mu.Unlock()
		if awaiting > 0 {
			return fmt.Errorf("actor %s had NotFound reconcile errors without requeue: %d", d.name, awaiting)
		}
		if waiting {
			return fmt.Errorf("actor %s not quiescent: still waiting for turn", d.name)
		}
	}
	if obs.notFoundRequeued != obs.notFoundReconcileErrs {
		return fmt.Errorf("notFoundRequeued=%d != notFoundReconcileErrs=%d", obs.notFoundRequeued, obs.notFoundReconcileErrs)
	}

	wlDoc, err := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: workloadName})
	if err != nil {
		return fmt.Errorf("get workload %s: %w", workloadName, err)
	}
	wlItem, err := controller.DecodeWorkloadItem(wlDoc)
	if err != nil {
		return err
	}
	if wlItem.Status.DesiredUnits != finalSpec.Replicas ||
		wlItem.Status.CurrentUnits != finalSpec.Replicas ||
		wlItem.Status.ReadyUnits != finalSpec.Replicas ||
		wlItem.Status.ObservedGeneration != wlItem.Generation ||
		wlItem.Status.Conditions[work.ConditionReady].State != "true" ||
		wlItem.Status.Conditions[work.ConditionProgressing].State != "false" {
		return fmt.Errorf("workload status not converged: status=%+v gen=%d", wlItem.Status, wlItem.Generation)
	}
	uDoc, err := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-0"})
	if err != nil {
		return fmt.Errorf("missing desired unit web-0: %w", err)
	}
	u0, err := controller.DecodeUnitItem(uDoc)
	if err != nil {
		return err
	}
	if !controller.TemplateEquivalent(finalSpec.Template, u0.Spec.Template) {
		return fmt.Errorf("unit web-0 template mismatch: got %+v, want %+v", u0.Spec.Template, finalSpec.Template)
	}
	if _, hasTmp := u0.Spec.Template.Env["TMP"]; hasTmp {
		return fmt.Errorf("unit web-0 retained retired env key TMP: %+v", u0.Spec.Template.Env)
	}
	if u0.Spec.Placement == nil || u0.Spec.Placement.Node != "node-1" || u0.Spec.Placement.Epoch < 1 {
		return fmt.Errorf("unit web-0 placement not converged: %+v", u0.Spec.Placement)
	}
	if u0.Status.Phase != work.PhaseRunning || u0.Status.AssignedNode != "node-1" ||
		u0.Status.Conditions[work.ConditionScheduled].State != "true" ||
		u0.Status.Conditions[work.ConditionReady].State != "true" {
		return fmt.Errorf("unit web-0 status not converged: %+v", u0.Status)
	}
	if _, err := objs.Get(ctx, keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: "web-1"}); !errors.Is(err, resource.ErrNotFound) {
		return fmt.Errorf("surplus unit web-1 still present after scale-down (err=%v)", err)
	}
	if wlActs, err := controller.ReconcileWorkload(controller.WorkloadSnapshot{
		Tenant: tenantName, Workload: wlItem, Units: []controller.UnitItem{u0},
	}); err != nil || len(wlActs) != 0 {
		return fmt.Errorf("workload not at fixed point: acts=%d err=%v", len(wlActs), err)
	}
	nodeRecs, _, err := nReg.List(ctx)
	if err != nil {
		return err
	}
	candidates := make([]work.NodeCandidate, len(nodeRecs))
	for i, r := range nodeRecs {
		candidates[i] = work.NodeCandidateFromRecord(r)
	}
	if plActs, err := controller.ReconcilePlacement(controller.PlacementSnapshot{
		Tenant: tenantName, Unit: u0, Nodes: candidates,
	}); err != nil || len(plActs) != 0 {
		return fmt.Errorf("placement not at fixed point: acts=%d err=%v", len(plActs), err)
	}

	if obs.staleCacheReads == 0 || obs.staleObjectReads == 0 {
		return fmt.Errorf("non-vacuity violation: no stale watch-cache read (staleCacheReads=%d, staleObjectReads=%d)", obs.staleCacheReads, obs.staleObjectReads)
	}
	if obs.casConflicts == 0 {
		return fmt.Errorf("non-vacuity violation: no real store CAS conflict (casConflicts=0)")
	}
	if obs.rocReReads == 0 || obs.liveRoCReReads == 0 || obs.rocRetryWrites == 0 || obs.rocRetrySuccesses == 0 {
		return fmt.Errorf("non-vacuity violation: production RoC retry did not execute (rocReReads=%d, liveRoCReReads=%d, rocRetryWrites=%d, rocRetrySuccesses=%d)",
			obs.rocReReads, obs.liveRoCReReads, obs.rocRetryWrites, obs.rocRetrySuccesses)
	}
	return nil
}

func TestControllerContentionAcrossSeeds(t *testing.T) {
	cfg := sim.SeedConfig{
		DefaultCount:    200,
		RegressionSeeds: contentionRegressionSeeds,
		PackagePath:     "./core/sim/clustersim",
	}
	var (
		total           contentionStats
		seedCount       int
		minStaleCache   = -1
		minStaleObject  = -1
		minCASConflicts = -1
		minRoCReReads   = -1
		minRoCRetries   = -1
	)
	sim.RunSeeds(t, cfg, "TestControllerContentionAcrossSeeds", func(seed uint64) error {
		var (
			res contentionResult
			err error
		)
		synctest.Test(t, func(t *testing.T) {
			res, err = runContentionSim(seed, true)
		})
		if err != nil {
			return fmt.Errorf("%w\nlast trace:\n%s", err, strings.Join(res.trace[max(0, len(res.trace)-30):], "\n"))
		}
		seedCount++
		total.add(res.stats)
		if minStaleCache < 0 || res.stats.staleCacheReads < minStaleCache {
			minStaleCache = res.stats.staleCacheReads
		}
		if minStaleObject < 0 || res.stats.staleObjectReads < minStaleObject {
			minStaleObject = res.stats.staleObjectReads
		}
		if minCASConflicts < 0 || res.stats.casConflicts < minCASConflicts {
			minCASConflicts = res.stats.casConflicts
		}
		if minRoCReReads < 0 || res.stats.rocReReads < minRoCReReads {
			minRoCReReads = res.stats.rocReReads
		}
		if minRoCRetries < 0 || res.stats.rocRetryWrites < minRoCRetries {
			minRoCRetries = res.stats.rocRetryWrites
		}
		return nil
	})
	t.Logf("seeds=%d staleCacheReads=%d (min=%d) staleObjectReads=%d (min=%d) liveRoCReReads=%d casConflicts=%d (min=%d) rocReReads=%d (min=%d) rocRetryWrites=%d (min=%d) rocRetrySuccesses=%d rocIdempotentAborts=%d budgetExhausted=%d applyAfterDeleteForbidden=%d racingPruneNotFound=%d racingDeleteNotFound=%d racingStatusNotFound=%d notFoundReconcileErrs=%d notFoundRequeued=%d",
		seedCount,
		total.staleCacheReads, minStaleCache,
		total.staleObjectReads, minStaleObject,
		total.liveRoCReReads,
		total.casConflicts, minCASConflicts,
		total.rocReReads, minRoCReReads,
		total.rocRetryWrites, minRoCRetries,
		total.rocRetrySuccesses, total.rocIdempotentAborts, total.budgetExhausted,
		total.applyAfterDeleteForbidden,
		total.racingPruneNotFound, total.racingDeleteNotFound, total.racingStatusNotFound,
		total.notFoundReconcileErrs, total.notFoundRequeued,
	)
}

func TestControllerContentionWithoutInterferenceFailsNonVacuity(t *testing.T) {
	var (
		res contentionResult
		err error
	)
	synctest.Test(t, func(t *testing.T) {
		res, err = runContentionSim(42, false)
	})
	if err == nil || !strings.Contains(err.Error(), "non-vacuity violation") {
		t.Fatalf("expected non-vacuity violation without interference, got err=%v stats=%+v", err, res.stats)
	}
}

func TestControllerContentionDeterministicTraceHash(t *testing.T) {
	const seed = uint64(38001)
	var (
		base contentionResult
		err  error
	)
	synctest.Test(t, func(t *testing.T) {
		base, err = runContentionSim(seed, true)
	})
	if err != nil {
		t.Fatalf("seed %d baseline failed: %v", seed, err)
	}
	for run := 1; run < 100; run++ {
		var got contentionResult
		synctest.Test(t, func(t *testing.T) {
			got, err = runContentionSim(seed, true)
		})
		if err != nil {
			t.Fatalf("run %d failed: %v", run, err)
		}
		if got.traceHash != base.traceHash {
			t.Fatalf("run %d TraceHash = %s, want %s", run, got.traceHash, base.traceHash)
		}
		if got.stats != base.stats {
			t.Fatalf("run %d stats = %+v, want %+v", run, got.stats, base.stats)
		}
	}
	var other contentionResult
	synctest.Test(t, func(t *testing.T) {
		other, err = runContentionSim(seed^0x9e3779b97f4a7c15, true)
	})
	if err != nil {
		t.Fatalf("distinct seed failed: %v", err)
	}
	if other.traceHash == base.traceHash {
		t.Fatalf("distinct seeds produced identical TraceHash %s", base.traceHash)
	}
	t.Logf("seed=%d runs=100 hash=%s stats=%+v", seed, base.traceHash[:16], base.stats)
}
