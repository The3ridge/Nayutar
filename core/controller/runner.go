package controller

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/wire"
)

const (
	// DefaultRequeueBaseDelay is the initial base delay for per-key exponential requeue backoff.
	DefaultRequeueBaseDelay = 20 * time.Millisecond
	// DefaultRequeueMaxDelay caps per-key exponential requeue backoff.
	DefaultRequeueMaxDelay = 5 * time.Second
	// DefaultResyncInterval is the default periodic full-key resync interval.
	DefaultResyncInterval = 30 * time.Second

	defaultWatchBackoff = 10 * time.Millisecond
	relistPageSize      = 512
	maxRelistRangeRetry = 3
)

// ErrAlreadyRun is returned when Controller.Run is invoked more than once.
var ErrAlreadyRun = errors.New("controller: runner already started")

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

func (q *WorkQueue) tryGetLocked() (string, bool) {
	if len(q.queue) == 0 {
		return "", false
	}
	key := q.queue[0]
	q.queue = q.queue[1:]
	delete(q.dirty, key)
	q.processing[key] = struct{}{}
	if len(q.queue) > 0 {
		q.signalLocked()
	}
	return key, true
}

// TryGet pops the next queued key without blocking, returning ("", false) when empty.
func (q *WorkQueue) TryGet() (string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.tryGetLocked()
}

// Get blocks until a key is available, ctx is canceled, or ShutDown is called.
func (q *WorkQueue) Get(ctx context.Context) (string, bool) {
	for {
		q.mu.Lock()
		if key, ok := q.tryGetLocked(); ok {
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

// RunnerCoreConfig configures the goroutine-free, channel-free RunnerCore.
type RunnerCoreConfig struct {
	Queue           *WorkQueue
	Reconcile       func(ctx context.Context, key string) error
	Rand            sim.Rand
	RequeueDelay    time.Duration
	RequeueMaxDelay time.Duration
	OnError         func(key string, err error)
	OnStaleTerm     func()
}

// StepResult captures the outcome of one synchronous reconcile step.
type StepResult struct {
	Key     string
	Handled bool
	Err     error
	Requeue bool
	Delay   time.Duration
}

// RunnerCore owns the synchronous, goroutine-free, channel-free runner decisions shared
// by Controller.Run and deterministic simulation harnesses: watch-event to key mapping,
// list/resync enqueue-all-keys, single-key reconcile step with WorkQueue Done ordering,
// and per-instance per-key requeue backoff decisions.
type RunnerCore struct {
	queue       *WorkQueue
	reconcile   func(ctx context.Context, key string) error
	onError     func(key string, err error)
	onStaleTerm func()
	requeueBase time.Duration
	requeueMax  time.Duration

	mu       sync.Mutex
	rand     sim.Rand
	attempts map[string]int
}

// NewRunnerCore constructs a RunnerCore after validating cfg.
func NewRunnerCore(cfg RunnerCoreConfig) (*RunnerCore, error) {
	if cfg.Reconcile == nil {
		return nil, errors.New("controller: nil Reconcile func")
	}
	q := cfg.Queue
	if q == nil {
		q = NewWorkQueue()
	}
	rnd := cfg.Rand
	if rnd == nil {
		rnd = sim.CryptoRand()
	}
	base := cfg.RequeueDelay
	if base <= 0 {
		base = DefaultRequeueBaseDelay
	}
	maxDelay := cfg.RequeueMaxDelay
	if maxDelay <= 0 {
		maxDelay = max(DefaultRequeueMaxDelay, base)
	}
	if maxDelay < base {
		maxDelay = base
	}
	return &RunnerCore{
		queue:       q,
		reconcile:   cfg.Reconcile,
		onError:     cfg.OnError,
		onStaleTerm: cfg.OnStaleTerm,
		requeueBase: base,
		requeueMax:  maxDelay,
		rand:        rnd,
		attempts:    make(map[string]int),
	}, nil
}

// Queue returns the underlying WorkQueue.
func (rc *RunnerCore) Queue() *WorkQueue { return rc.queue }

// Enqueue adds key to the work queue without altering per-key backoff history.
func (rc *RunnerCore) Enqueue(key string) {
	rc.queue.Add(key)
}

// EnqueueKeys adds every key in keys without altering per-key backoff history.
func (rc *RunnerCore) EnqueueKeys(keys []string) {
	for _, k := range keys {
		rc.queue.Add(k)
	}
}

// MapWatchEvent maps one non-bookmark watch event to its reconcile key.
func (rc *RunnerCore) MapWatchEvent(src WatchSource, ev watchcache.Event) (string, bool) {
	if ev.Type == watchcache.EventBookmark {
		return "", false
	}
	if src.KeyFunc != nil {
		return src.KeyFunc(ev)
	}
	parsed, err := keyspace.ParseRel(src.Tenant, ev.Key)
	if err != nil {
		return "", false
	}
	return parsed.Object.Name, true
}

// EnqueueWatchEvent maps ev through src and enqueues the resulting key, if any.
func (rc *RunnerCore) EnqueueWatchEvent(src WatchSource, ev watchcache.Event) (string, bool) {
	key, ok := rc.MapWatchEvent(src, ev)
	if !ok {
		return "", false
	}
	rc.queue.Add(key)
	return key, true
}

// EnqueueListItems maps every KV from an initial list or resync snapshot through src
// and enqueues the resulting keys without modifying per-key backoff counts.
func (rc *RunnerCore) EnqueueListItems(src WatchSource, kvs []store.KV, rev store.Rev) int {
	added := 0
	for _, kv := range kvs {
		if _, ok := rc.EnqueueWatchEvent(src, watchcache.Event{
			Type:  watchcache.EventPut,
			Rev:   rev,
			Key:   kv.Key,
			Value: kv.Value,
		}); ok {
			added++
		}
	}
	return added
}

// Step performs a single non-blocking dequeue from the WorkQueue and processes that key.
// If the queue is empty, Handled is false.
func (rc *RunnerCore) Step(ctx context.Context) StepResult {
	key, ok := rc.queue.TryGet()
	if !ok {
		return StepResult{}
	}
	return rc.ProcessKey(ctx, key)
}

func (rc *RunnerCore) handleStaleTerm(err error) {
	if err == nil || !errors.Is(err, leader.ErrStaleTerm) {
		return
	}
	if rc.onStaleTerm != nil {
		rc.onStaleTerm()
	}
}

func (rc *RunnerCore) resetAttempts(key string) {
	rc.mu.Lock()
	delete(rc.attempts, key)
	rc.mu.Unlock()
}

// ProcessKey runs Reconcile for a dequeued key, calls WorkQueue.Done strictly after
// Reconcile and before the requeue decision, notifies OnError, and returns the requeue decision.
func (rc *RunnerCore) ProcessKey(ctx context.Context, key string) StepResult {
	err := rc.reconcile(ctx, key)
	rc.queue.Done(key)
	if err != nil && errors.Is(err, leader.ErrStaleTerm) {
		rc.resetAttempts(key)
		rc.handleStaleTerm(err)
		if rc.onError != nil {
			rc.onError(key, err)
		}
		return StepResult{
			Key:     key,
			Handled: true,
			Err:     err,
			Requeue: false,
			Delay:   0,
		}
	}
	if err != nil && rc.onError != nil {
		rc.onError(key, err)
	}
	requeue, delay := rc.DecideRequeue(key, err)
	return StepResult{
		Key:     key,
		Handled: true,
		Err:     err,
		Requeue: requeue,
		Delay:   delay,
	}
}

// DecideRequeue updates per-key attempt history and computes whether key should be
// requeued and after what jittered exponential backoff duration.
func (rc *RunnerCore) DecideRequeue(key string, err error) (bool, time.Duration) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if err == nil || !ShouldRequeueError(err) {
		delete(rc.attempts, key)
		return false, 0
	}
	attempt := rc.attempts[key]
	rc.attempts[key] = attempt + 1

	upper := rc.requeueBase
	shift := min(max(attempt, 0), 20)
	for range shift {
		if upper >= rc.requeueMax/2 {
			upper = rc.requeueMax
			break
		}
		upper *= 2
	}
	if upper > rc.requeueMax {
		upper = rc.requeueMax
	}
	return true, jitterDuration(rc.rand, upper)
}

// Attempts returns the current consecutive requeueable failure count recorded for key.
func (rc *RunnerCore) Attempts(key string) int {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return rc.attempts[key]
}

// NextResyncDelay returns a jittered resync interval in [interval/2, interval].
func (rc *RunnerCore) NextResyncDelay(interval time.Duration) time.Duration {
	if interval <= 0 {
		return 0
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return jitterDuration(rc.rand, interval)
}

// ReportError invokes the configured OnError callback, if any.
func (rc *RunnerCore) ReportError(key string, err error) {
	if rc.onError != nil && err != nil {
		rc.onError(key, err)
	}
}

func jitterDuration(rnd sim.Rand, upper time.Duration) time.Duration {
	n := int64(upper)
	if n <= 1 {
		return upper
	}
	half := n / 2
	return time.Duration(half + rnd.Int64N(n-half+1))
}

// RunnerConfig configures the SDK execution shell (Controller).
type RunnerConfig struct {
	Client          *ScopedClient
	Watches         []WatchSource
	Reconcile       func(ctx context.Context, key string) error
	Clock           sim.Clock
	Rand            sim.Rand
	RequeueDelay    time.Duration
	RequeueMaxDelay time.Duration
	WatchBackoff    time.Duration
	// ResyncInterval controls periodic full-key resync; 0 uses DefaultResyncInterval, < 0 disables.
	ResyncInterval time.Duration
	// ResyncKeys optionally lists keys to enqueue on periodic resync in addition to watch caches.
	ResyncKeys  func(ctx context.Context) ([]string, error)
	OnError     func(key string, err error)
	OnStaleTerm func()
}

// Controller is the SDK execution shell coupling watchcache watches (with automatic
// 410 Gone / ErrTooOld re-list), a deduplicating WorkQueue, InScope validation,
// bounded-retry RoC reconciliation, per-key backoff requeue, and periodic resync.
type Controller struct {
	client         *ScopedClient
	watches        []WatchSource
	clock          sim.Clock
	watchBackoff   time.Duration
	resyncInterval time.Duration
	resyncKeys     func(ctx context.Context) ([]string, error)
	onStaleTerm    func()

	staleMu     sync.Mutex
	beforeStale func()

	core        *RunnerCore
	started     atomic.Bool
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
	rnd := cfg.Rand
	if rnd == nil {
		rnd = sim.NewDetRand(cfg.Client.randUint64())
	}
	watchBackoff := cfg.WatchBackoff
	if watchBackoff <= 0 {
		watchBackoff = defaultWatchBackoff
	}
	resyncInterval := cfg.ResyncInterval
	if resyncInterval == 0 {
		resyncInterval = DefaultResyncInterval
	} else if resyncInterval < 0 {
		resyncInterval = 0
	}
	c := &Controller{
		client:         cfg.Client,
		watches:        slices.Clone(cfg.Watches),
		clock:          clk,
		watchBackoff:   watchBackoff,
		resyncInterval: resyncInterval,
		resyncKeys:     cfg.ResyncKeys,
		onStaleTerm:    cfg.OnStaleTerm,
	}
	core, err := NewRunnerCore(RunnerCoreConfig{
		Reconcile:       cfg.Reconcile,
		Rand:            rnd,
		RequeueDelay:    cfg.RequeueDelay,
		RequeueMaxDelay: cfg.RequeueMaxDelay,
		OnError:         cfg.OnError,
		OnStaleTerm:     c.handleStaleTermHook,
	})
	if err != nil {
		return nil, err
	}
	c.core = core
	return c, nil
}

func (c *Controller) setBeforeStale(fn func()) {
	c.staleMu.Lock()
	c.beforeStale = fn
	c.staleMu.Unlock()
}

func (c *Controller) handleStaleTermHook() {
	c.staleMu.Lock()
	before := c.beforeStale
	c.staleMu.Unlock()
	if before != nil {
		before()
	}
	if c.onStaleTerm != nil {
		c.onStaleTerm()
	}
}

// Core returns the synchronous RunnerCore underlying this Controller.
func (c *Controller) Core() *RunnerCore { return c.core }

// Enqueue manually schedules key for reconciliation.
func (c *Controller) Enqueue(key string) {
	c.core.Enqueue(key)
}

// RelistCount reports how many times watch streams recovered from 410 Gone / ErrTooOld via re-list.
func (c *Controller) RelistCount() int64 {
	return c.relistCount.Load()
}

// ReconcileOnce executes a single synchronous reconcile invocation for key.
func (c *Controller) ReconcileOnce(ctx context.Context, key string) error {
	err := c.core.reconcile(ctx, key)
	c.core.handleStaleTerm(err)
	return err
}

// Run verifies all watch sources through InScope, starts watch, resync, requeue, and worker loops,
// and blocks until ctx ends or reconciliation observes leader.ErrStaleTerm and all goroutines exit cleanly.
// Run is single-use and returns ErrAlreadyRun on any subsequent invocation.
func (c *Controller) Run(ctx context.Context) error {
	if !c.started.CompareAndSwap(false, true) {
		return fmt.Errorf("controller: Run cannot be called more than once: %w", ErrAlreadyRun)
	}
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

	var (
		callerEndedBeforeStale atomic.Bool
		staleErr               error
	)
	// Sample caller ctx before OnStaleTerm runs so a hook that cancels ctx does not mask ErrStaleTerm.
	c.setBeforeStale(func() {
		if ctx.Err() != nil {
			callerEndedBeforeStale.Store(true)
		}
	})
	defer c.setBeforeStale(nil)

	delay := newRequeueScheduler(c.clock, c.core.Enqueue)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		delay.run(runCtx)
	}()

	for i, ws := range c.watches {
		wg.Add(1)
		go func(idx int, src WatchSource) {
			defer wg.Done()
			c.runWatch(runCtx, idx, src)
		}(i, ws)
	}

	if c.resyncInterval > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.runResync(runCtx)
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		c.runWorker(runCtx, delay, func(err error) {
			staleErr = err
			cancel()
		})
	}()

	<-runCtx.Done()
	cancel()
	c.core.Queue().ShutDown()
	wg.Wait()
	if staleErr != nil && !callerEndedBeforeStale.Load() {
		return staleErr
	}
	return ctx.Err()
}

func (c *Controller) runWorker(ctx context.Context, delay *requeueScheduler, onStale func(error)) {
	for {
		if ctx.Err() != nil {
			return
		}
		key, ok := c.core.Queue().Get(ctx)
		if !ok {
			return
		}
		res := c.core.ProcessKey(ctx, key)
		if errors.Is(res.Err, leader.ErrStaleTerm) {
			onStale(res.Err)
			return
		}
		if res.Requeue && ctx.Err() == nil {
			delay.Schedule(res.Key, res.Delay)
		} else {
			delay.Cancel(res.Key)
		}
	}
}

func (c *Controller) runResync(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		delay := c.core.NextResyncDelay(c.resyncInterval)
		if !waitClock(ctx, c.clock, delay) {
			return
		}
		c.resyncAll(ctx)
	}
}

type afterTimer struct {
	ch <-chan time.Time
}

func (t afterTimer) C() <-chan time.Time { return t.ch }
func (t afterTimer) Stop() bool          { return false }

func newClockTimer(clk sim.Clock, d time.Duration) sim.Timer {
	if tc, ok := clk.(sim.TimerClock); ok {
		return tc.NewTimer(d)
	}
	return afterTimer{ch: clk.After(d)}
}

func waitClock(ctx context.Context, clk sim.Clock, d time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	tm := newClockTimer(clk, d)
	defer tm.Stop()
	select {
	case <-tm.C():
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

type delayedKey struct {
	key      string
	deadline time.Time
	seq      uint64
	index    int
}

type delayedKeyHeap []*delayedKey

func (h delayedKeyHeap) Len() int { return len(h) }

func (h delayedKeyHeap) Less(i, j int) bool {
	if !h[i].deadline.Equal(h[j].deadline) {
		return h[i].deadline.Before(h[j].deadline)
	}
	return h[i].seq < h[j].seq
}

func (h delayedKeyHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index = i
	h[j].index = j
}

func (h *delayedKeyHeap) Push(x any) {
	item := x.(*delayedKey)
	item.index = len(*h)
	*h = append(*h, item)
}

func (h *delayedKeyHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	old[n-1] = nil
	item.index = -1
	*h = old[:n-1]
	return item
}

type requeueScheduler struct {
	clock   sim.Clock
	enqueue func(string)

	mu      sync.Mutex
	closed  bool
	nextSeq uint64
	byKey   map[string]*delayedKey
	heap    delayedKeyHeap
	wake    chan struct{}
}

func newRequeueScheduler(clock sim.Clock, enqueue func(string)) *requeueScheduler {
	return &requeueScheduler{
		clock:   clock,
		enqueue: enqueue,
		byKey:   make(map[string]*delayedKey),
		wake:    make(chan struct{}, 1),
	}
}

func (s *requeueScheduler) signalWakeLocked() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *requeueScheduler) Schedule(key string, d time.Duration) {
	if d <= 0 {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		if item, ok := s.byKey[key]; ok {
			wasHead := item.index == 0
			heap.Remove(&s.heap, item.index)
			delete(s.byKey, key)
			if wasHead {
				s.signalWakeLocked()
			}
		}
		s.mu.Unlock()
		s.enqueue(key)
		return
	}
	deadline := s.clock.Now().Add(d)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if item, exists := s.byKey[key]; exists {
		if !deadline.Before(item.deadline) {
			s.mu.Unlock()
			return
		}
		item.deadline = deadline
		heap.Fix(&s.heap, item.index)
		if item.index == 0 {
			s.signalWakeLocked()
		}
		s.mu.Unlock()
		return
	}
	s.nextSeq++
	item := &delayedKey{
		key:      key,
		deadline: deadline,
		seq:      s.nextSeq,
	}
	s.byKey[key] = item
	heap.Push(&s.heap, item)
	if item.index == 0 {
		s.signalWakeLocked()
	}
	s.mu.Unlock()
}

func (s *requeueScheduler) Cancel(key string) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	item, ok := s.byKey[key]
	if !ok {
		s.mu.Unlock()
		return
	}
	wasHead := item.index == 0
	heap.Remove(&s.heap, item.index)
	delete(s.byKey, key)
	if wasHead {
		s.signalWakeLocked()
	}
	s.mu.Unlock()
}

func (s *requeueScheduler) popDue(now time.Time) ([]string, time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var due []string
	for len(s.heap) > 0 && !s.heap[0].deadline.After(now) {
		item := heap.Pop(&s.heap).(*delayedKey)
		delete(s.byKey, item.key)
		due = append(due, item.key)
	}
	if len(s.heap) > 0 {
		return due, s.heap[0].deadline, true
	}
	return due, time.Time{}, false
}

func (s *requeueScheduler) close() {
	s.mu.Lock()
	s.closed = true
	clear(s.byKey)
	clear(s.heap)
	s.heap = nil
	s.mu.Unlock()
}

func (s *requeueScheduler) run(ctx context.Context) {
	var (
		activeTimer    sim.Timer
		activeDeadline time.Time
		firedDeadline  time.Time
	)
	stopTimer := func() {
		if activeTimer != nil {
			activeTimer.Stop()
			activeTimer = nil
			activeDeadline = time.Time{}
		}
	}
	defer func() {
		stopTimer()
		s.close()
	}()

	for {
		if ctx.Err() != nil {
			return
		}

		now := s.clock.Now()
		if firedDeadline.After(now) {
			now = firedDeadline
		}
		firedDeadline = time.Time{}

		due, nextDeadline, hasNext := s.popDue(now)
		for _, k := range due {
			if ctx.Err() != nil {
				return
			}
			s.enqueue(k)
		}

		if !hasNext {
			stopTimer()
			select {
			case <-s.wake:
			case <-ctx.Done():
				return
			}
			continue
		}

		waitDur := nextDeadline.Sub(s.clock.Now())
		if waitDur <= 0 {
			continue
		}

		if activeTimer == nil || !activeDeadline.Equal(nextDeadline) {
			stopTimer()
			activeTimer = newClockTimer(s.clock, waitDur)
			activeDeadline = nextDeadline
		}

		select {
		case firedAt := <-activeTimer.C():
			firedDeadline = activeDeadline
			if firedAt.After(firedDeadline) {
				firedDeadline = firedAt
			}
			activeTimer = nil
			activeDeadline = time.Time{}
		case <-s.wake:
		case <-ctx.Done():
			return
		}
	}
}

func (c *Controller) resyncAll(ctx context.Context) {
	if c.resyncKeys != nil {
		keys, err := c.resyncKeys(ctx)
		if err != nil {
			if ctx.Err() == nil {
				c.core.ReportError("resync", err)
			}
		} else {
			c.core.EnqueueKeys(keys)
		}
	}
	for _, ws := range c.watches {
		if ws.Cache == nil {
			continue
		}
		if err := c.enqueueAllFromCache(ctx, ws); err != nil && ctx.Err() == nil {
			c.core.ReportError(ws.Group+"/"+ws.Kind, err)
		}
	}
}

func (c *Controller) runWatch(ctx context.Context, srcIdx int, src WatchSource) {
	prefix, err := keyspace.ObjectPrefix(src.Group, src.Kind)
	if err != nil {
		c.core.ReportError(src.Group+"/"+src.Kind, err)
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
			c.core.ReportError(prefix, err)
			if !waitClock(ctx, c.clock, c.watchBackoff) {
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
			c.core.EnqueueWatchEvent(src, ev)
		}
		watchCancel()
		for range w.Events() {
		}

		if recoveryErr != nil {
			if ctx.Err() != nil {
				return
			}
			c.core.ReportError(prefix, recoveryErr)
			lastRev = 0
			needRelist = true
			relistRecovery = true
			if !waitClock(ctx, c.clock, c.watchBackoff) {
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
		c.core.ReportError(prefix, wErr)
		if !waitClock(ctx, c.clock, c.watchBackoff) {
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
		c.core.EnqueueKeys(keys)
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
			c.core.EnqueueListItems(ws, kvs, snapRev)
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
