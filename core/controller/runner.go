package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/wire"
)

const (
	defaultRequeueDelay = 20 * time.Millisecond
	defaultWatchBackoff = 10 * time.Millisecond
	relistPageSize      = 512
	maxRelistRangeRetry = 3
)

// WorkQueue is a deduplicating FIFO work queue with dirty-while-processing tracking
// and context-aware blocking Get (no wall-clock timers or sleeps).
type WorkQueue struct {
	mu         sync.Mutex
	queue      []string
	dirty      map[string]struct{}
	processing map[string]struct{}
	shutDown   bool
	notify     chan struct{}
}

// NewWorkQueue constructs an empty WorkQueue.
func NewWorkQueue() *WorkQueue {
	return &WorkQueue{
		dirty:      make(map[string]struct{}),
		processing: make(map[string]struct{}),
		notify:     make(chan struct{}, 1),
	}
}

func (q *WorkQueue) signalLocked() {
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

// Add enqueues key if not already dirty; if key is currently being processed, it is
// re-enqueued automatically when Done(key) is called.
func (q *WorkQueue) Add(key string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.shutDown {
		return
	}
	if _, exists := q.dirty[key]; exists {
		return
	}
	q.dirty[key] = struct{}{}
	if _, busy := q.processing[key]; busy {
		return
	}
	q.queue = append(q.queue, key)
	q.signalLocked()
}

// Get blocks until a key is available, ctx is canceled, or ShutDown is called.
func (q *WorkQueue) Get(ctx context.Context) (string, bool) {
	for {
		q.mu.Lock()
		if len(q.queue) > 0 {
			key := q.queue[0]
			q.queue = q.queue[1:]
			delete(q.dirty, key)
			q.processing[key] = struct{}{}
			if len(q.queue) > 0 {
				q.signalLocked()
			}
			q.mu.Unlock()
			return key, true
		}
		if q.shutDown {
			q.mu.Unlock()
			return "", false
		}
		q.mu.Unlock()

		select {
		case <-q.notify:
		case <-ctx.Done():
			return "", false
		}
	}
}

// Done finishes processing key, re-enqueuing it if it became dirty while in progress.
func (q *WorkQueue) Done(key string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.processing, key)
	if q.shutDown {
		return
	}
	if _, stillDirty := q.dirty[key]; stillDirty {
		q.queue = append(q.queue, key)
		q.signalLocked()
	}
}

// Len returns the number of queued keys waiting to be dequeued.
func (q *WorkQueue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.queue)
}

// ShutDown stops the queue and unblocks waiting Get calls.
func (q *WorkQueue) ShutDown() {
	q.mu.Lock()
	if !q.shutDown {
		q.shutDown = true
		q.signalLocked()
	}
	q.mu.Unlock()
}

// WatchSource binds one watchcache.Cache to a controller's work queue.
type WatchSource struct {
	Tenant   string
	Group    string
	Kind     string
	Cache    *watchcache.Cache
	KeyFunc  func(ev watchcache.Event) (string, bool)
	OnRelist func(ctx context.Context) ([]string, error)
}

// RunnerConfig configures the SDK execution shell (Controller).
type RunnerConfig struct {
	Client       *ScopedClient
	Watches      []WatchSource
	Reconcile    func(ctx context.Context, key string) error
	Clock        sim.Clock
	RequeueDelay time.Duration
	WatchBackoff time.Duration
	OnError      func(key string, err error)
}

// Controller is the ADR 0038 SDK execution shell coupling watchcache watches
// (with automatic 410 Gone / ErrTooOld re-list), a deduplicating WorkQueue, InScope
// validation, and bounded-retry RoC reconciliation.
type Controller struct {
	client       *ScopedClient
	watches      []WatchSource
	reconcile    func(ctx context.Context, key string) error
	clock        sim.Clock
	requeueDelay time.Duration
	watchBackoff time.Duration
	onError      func(key string, err error)

	queue       *WorkQueue
	relistCount atomic.Int64
}

// NewController constructs a Controller after validating cfg.
func NewController(cfg RunnerConfig) (*Controller, error) {
	if cfg.Client == nil {
		return nil, errors.New("controller: nil ScopedClient")
	}
	if cfg.Reconcile == nil {
		return nil, errors.New("controller: nil Reconcile func")
	}
	clk := cfg.Clock
	if clk == nil {
		clk = cfg.Client.clock
	}
	requeueDelay := cfg.RequeueDelay
	if requeueDelay <= 0 {
		requeueDelay = defaultRequeueDelay
	}
	watchBackoff := cfg.WatchBackoff
	if watchBackoff <= 0 {
		watchBackoff = defaultWatchBackoff
	}
	return &Controller{
		client:       cfg.Client,
		watches:      slices.Clone(cfg.Watches),
		reconcile:    cfg.Reconcile,
		clock:        clk,
		requeueDelay: requeueDelay,
		watchBackoff: watchBackoff,
		onError:      cfg.OnError,
		queue:        NewWorkQueue(),
	}, nil
}

// Enqueue manually schedules key for reconciliation.
func (c *Controller) Enqueue(key string) {
	c.queue.Add(key)
}

// RelistCount reports how many times watch streams recovered from 410 Gone / ErrTooOld via re-list.
func (c *Controller) RelistCount() int64 {
	return c.relistCount.Load()
}

// ReconcileOnce executes a single synchronous reconcile invocation for key.
func (c *Controller) ReconcileOnce(ctx context.Context, key string) error {
	return c.reconcile(ctx, key)
}

// Run verifies all watch sources through InScope, starts watch loops and the worker loop,
// and blocks until ctx is canceled and all goroutines exit cleanly.
func (c *Controller) Run(ctx context.Context) error {
	for _, ws := range c.watches {
		if ws.Cache == nil {
			return fmt.Errorf("controller: watch source %s/%s has nil cache", ws.Group, ws.Kind)
		}
		if err := c.client.CheckWatch(ws.Tenant, ws.Group, ws.Kind); err != nil {
			return err
		}
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	var requeueWG sync.WaitGroup
	for i, ws := range c.watches {
		wg.Add(1)
		go func(idx int, src WatchSource) {
			defer wg.Done()
			c.runWatch(runCtx, idx, src)
		}(i, ws)
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		c.runWorker(runCtx, &requeueWG)
	}()

	<-ctx.Done()
	c.queue.ShutDown()
	wg.Wait()
	requeueWG.Wait()
	return ctx.Err()
}

func (c *Controller) runWorker(ctx context.Context, requeueWG *sync.WaitGroup) {
	for {
		key, ok := c.queue.Get(ctx)
		if !ok {
			return
		}
		err := c.reconcile(ctx, key)
		c.queue.Done(key)
		if err != nil {
			if c.onError != nil {
				c.onError(key, err)
			}
			// Requeue on CAS budget exhaustion or indeterminate write outcomes (K502);
			// fail-closed semantic errors do not spin.
			if ctx.Err() == nil && shouldRequeueError(err) {
				requeueWG.Add(1)
				go func(k string) {
					defer requeueWG.Done()
					select {
					case <-c.clock.After(c.requeueDelay):
						c.queue.Add(k)
					case <-ctx.Done():
					}
				}(key)
			}
		}
	}
}

func shouldRequeueError(err error) bool {
	return errors.Is(err, ErrConflictBudgetExhausted) ||
		ClassifyWriteError(err) == DispositionReReadOnIndeterminate
}

func (c *Controller) runWatch(ctx context.Context, srcIdx int, src WatchSource) {
	prefix, err := keyspace.ObjectPrefix(src.Group, src.Kind)
	if err != nil {
		if c.onError != nil {
			c.onError(src.Group+"/"+src.Kind, err)
		}
		return
	}

	var lastRev store.Rev
	needRelist := true
	relistRecovery := false

	for ctx.Err() == nil {
		if needRelist {
			lastRev = 0
		}
		opts := watchcache.WatchOptions{
			FromRev:           lastRev,
			SendInitialEvents: needRelist,
		}
		watchCtx, watchCancel := context.WithCancel(ctx)
		w, err := src.Cache.Watch(watchCtx, prefix, opts)
		if err != nil {
			watchCancel()
			if errors.Is(err, watchcache.ErrClosed) || ctx.Err() != nil {
				return
			}
			if isGoneWatchError(err) {
				c.relistCount.Add(1)
				lastRev = 0
				needRelist = true
				relistRecovery = true
				continue
			}
			if c.onError != nil {
				c.onError(prefix, err)
			}
			select {
			case <-c.clock.After(c.watchBackoff):
			case <-ctx.Done():
				return
			}
			continue
		}

		var recoveryErr error
		for ev := range w.Events() {
			if ev.Type == watchcache.EventBookmark {
				if ev.InitialEventsEnd {
					if relistRecovery {
						if rerr := c.handleRelistRecovery(ctx, srcIdx, src); rerr != nil {
							recoveryErr = rerr
							watchCancel()
							break
						}
						relistRecovery = false
					}
					needRelist = false
				}
				if !needRelist && ev.Rev > lastRev {
					lastRev = ev.Rev
				}
				continue
			}
			if !needRelist && ev.Rev > lastRev {
				lastRev = ev.Rev
			}
			if src.KeyFunc != nil {
				if key, ok := src.KeyFunc(ev); ok {
					c.queue.Add(key)
				}
			} else if parsed, parseErr := keyspace.ParseRel(src.Tenant, ev.Key); parseErr == nil {
				c.queue.Add(parsed.Object.Name)
			}
		}
		watchCancel()
		for range w.Events() {
		}

		if recoveryErr != nil {
			if ctx.Err() != nil {
				return
			}
			if c.onError != nil {
				c.onError(prefix, recoveryErr)
			}
			lastRev = 0
			needRelist = true
			relistRecovery = true
			select {
			case <-c.clock.After(c.watchBackoff):
			case <-ctx.Done():
				return
			}
			continue
		}

		wErr := w.Err()
		if wErr == nil || errors.Is(wErr, watchcache.ErrClosed) || ctx.Err() != nil {
			return
		}
		if isGoneWatchError(wErr) {
			c.relistCount.Add(1)
			lastRev = 0
			needRelist = true
			relistRecovery = true
			continue
		}
		if needRelist {
			lastRev = 0
		}
		if c.onError != nil {
			c.onError(prefix, wErr)
		}
		select {
		case <-c.clock.After(c.watchBackoff):
		case <-ctx.Done():
			return
		}
	}
}

func (c *Controller) handleRelistRecovery(ctx context.Context, srcIdx int, src WatchSource) error {
	if src.OnRelist != nil {
		keys, err := src.OnRelist(ctx)
		if err != nil {
			return err
		}
		for _, k := range keys {
			c.queue.Add(k)
		}
		return nil
	}
	scope := c.client.Scope()
	for i, other := range c.watches {
		if i == srcIdx || other.Cache == nil {
			continue
		}
		if src.Tenant != "" && other.Tenant != src.Tenant {
			continue
		}
		if other.Group == src.Group && other.Kind == src.Kind {
			continue
		}
		if !isPrimaryKind(scope, other.Group, other.Kind) {
			continue
		}
		if err := c.enqueueAllFromCache(ctx, other); err != nil {
			return err
		}
	}
	return nil
}

func isPrimaryKind(scope ControllerScope, group, kind string) bool {
	for _, gk := range scope.PrimaryKinds {
		if gk.Group == group && gk.Kind == kind {
			return true
		}
	}
	return false
}

func (c *Controller) enqueueAllFromCache(ctx context.Context, ws WatchSource) error {
	prefix, err := keyspace.ObjectPrefix(ws.Group, ws.Kind)
	if err != nil {
		return err
	}
	for attempt := range maxRelistRangeRetry {
		var (
			snapRev store.Rev
			cont    string
		)
		retry := false
		for {
			kvs, rev, nextCont, err := ws.Cache.Range(ctx, prefix, snapRev, relistPageSize, cont)
			if err != nil {
				if snapRev != 0 && isGoneWatchError(err) && attempt+1 < maxRelistRangeRetry {
					retry = true
					break
				}
				return err
			}
			if snapRev == 0 {
				snapRev = rev
			}
			for _, kv := range kvs {
				if ws.KeyFunc != nil {
					if key, ok := ws.KeyFunc(watchcache.Event{
						Type:  watchcache.EventPut,
						Rev:   snapRev,
						Key:   kv.Key,
						Value: kv.Value,
					}); ok {
						c.queue.Add(key)
					}
				} else if parsed, parseErr := keyspace.ParseRel(ws.Tenant, kv.Key); parseErr == nil {
					c.queue.Add(parsed.Object.Name)
				}
			}
			if nextCont == "" {
				return nil
			}
			cont = nextCont
		}
		if !retry {
			return nil
		}
	}
	return nil
}

func isGoneWatchError(err error) bool {
	return errors.Is(err, watchcache.ErrTooOld) ||
		errors.Is(err, store.ErrCompacted) ||
		errors.Is(err, wire.ErrGone)
}
