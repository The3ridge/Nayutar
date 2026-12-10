package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

const (
	defaultStatusCoalesceWindow      = 250 * time.Millisecond
	defaultStatusMaxImmediateRetries = 5
	defaultStatusCASBaseBackoff      = 5 * time.Millisecond
	defaultStatusCASMaxBackoff       = 100 * time.Millisecond
	defaultStatusRequeueBaseBackoff  = 20 * time.Millisecond
	defaultStatusRequeueMaxBackoff   = 5 * time.Second
	defaultStatusRateInterval        = 100 * time.Millisecond
	defaultStatusRateBurst           = 5
	defaultStatusFlushTimeout        = 5 * time.Second
)

type unitStatusAPI interface {
	Get(ctx context.Context, tenantName string, obj keyspace.Object, atRev store.Rev) (lkal.Record, error)
	PatchStatus(ctx context.Context, tenantName string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error)
}

var _ unitStatusAPI = (*wire.Client)(nil)

type statusWriterCLI struct {
	Endpoint string
	Fence    work.NodePlacementFence
}

var statusWriterFlagNames = []string{
	"control-plane",
	"node-name",
	"unit-uid",
	"placement-epoch",
	"unit-generation",
}

func registerStatusWriterFlags(fs *flag.FlagSet) *statusWriterCLI {
	var cfg statusWriterCLI
	fs.StringVar(&cfg.Endpoint, "control-plane", "", "control-plane HTTP/2 wire base URL (enables status writer)")
	fs.StringVar(&cfg.Fence.Node, "node-name", "", "RFC 1123 node label for placement fence and status/assignedNode")
	fs.StringVar(&cfg.Fence.UnitUID, "unit-uid", "", "expected unit meta/uid UUID for placement fence")
	fs.Int64Var(&cfg.Fence.PlacementEpoch, "placement-epoch", 0, "expected unit spec/placement/epoch (>= 1) for placement fence")
	fs.Int64Var(&cfg.Fence.RunSpecGeneration, "unit-generation", 0, "unit meta/generation (>= 1) recorded as status/observedGeneration")
	return &cfg
}

func resolveStatusWriterFlags(fs *flag.FlagSet, raw *statusWriterCLI) (*statusWriterCLI, error) {
	seen := make(map[string]bool, len(statusWriterFlagNames))
	fs.Visit(func(f *flag.Flag) {
		if slices.Contains(statusWriterFlagNames, f.Name) {
			seen[f.Name] = true
		}
	})
	if len(seen) == 0 {
		return nil, nil
	}
	var missing []string
	for _, name := range statusWriterFlagNames {
		if !seen[name] {
			missing = append(missing, "-"+name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("incomplete status writer flags; missing %s (set all five or omit all for standalone mode)", strings.Join(missing, ", "))
	}
	endpoint, err := validateControlPlaneURL(raw.Endpoint)
	if err != nil {
		return nil, err
	}
	if err := raw.Fence.Validate(); err != nil {
		return nil, err
	}
	return &statusWriterCLI{
		Endpoint: endpoint,
		Fence:    raw.Fence,
	}, nil
}

func validateControlPlaneURL(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("-control-plane must be non-empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid -control-plane URL %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("invalid -control-plane URL scheme %q: must be http or https", u.Scheme)
	}
	if u.Host == "" {
		return "", fmt.Errorf("invalid -control-plane URL %q: host is required", raw)
	}
	if u.User != nil {
		return "", errors.New("invalid -control-plane URL: embedded userinfo is not allowed")
	}
	if u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, "?#") {
		return "", errors.New("invalid -control-plane URL: query and fragment are not allowed")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func buildDefaultStatusClient(endpoint string, netImpl sim.Net) (unitStatusAPI, func(), error) {
	cleaned, err := validateControlPlaneURL(endpoint)
	if err != nil {
		return nil, nil, err
	}
	u, _ := url.Parse(cleaned)
	var client *wire.Client
	if u.Scheme == "https" {
		client = wire.NewTLSClientWithNet(cleaned, nil, netImpl)
	} else {
		client = wire.NewH2CClientWithNet(cleaned, netImpl)
	}
	return client, client.CloseIdleConnections, nil
}

// statusTokenBucket is a sim.Clock-driven integer-duration token bucket shared at node scope.
type statusTokenBucket struct {
	mu        sync.Mutex
	interval  time.Duration
	capacity  time.Duration
	allowance time.Duration
	last      time.Time
}

func newStatusTokenBucket(interval time.Duration, burst int, start time.Time) (*statusTokenBucket, error) {
	if interval <= 0 {
		return nil, fmt.Errorf("status rate interval %v must be > 0", interval)
	}
	if burst < 1 {
		return nil, fmt.Errorf("status rate burst %d must be >= 1", burst)
	}
	maxDur := time.Duration(1<<63 - 1)
	var capacity time.Duration
	if time.Duration(burst) > maxDur/interval {
		capacity = maxDur
	} else {
		capacity = time.Duration(burst) * interval
	}
	return &statusTokenBucket{
		interval:  interval,
		capacity:  capacity,
		allowance: capacity,
		last:      start,
	}, nil
}

// reserve consumes one token and returns 0 when available, or returns the positive wait duration
// without consuming a token so canceled/fenced callers never waste tokens.
func (b *statusTokenBucket) reserve(now time.Time) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	if now.After(b.last) {
		elapsed := now.Sub(b.last)
		if elapsed >= b.capacity-b.allowance {
			b.allowance = b.capacity
		} else {
			b.allowance += elapsed
		}
		b.last = now
	}
	if b.allowance >= b.interval {
		b.allowance -= b.interval
		return 0
	}
	return b.interval - b.allowance
}

type statusWriterConfig struct {
	Client              unitStatusAPI
	Tenant              string
	UnitName            string
	Fence               work.NodePlacementFence
	OrderedNames        []string
	RunnerSeq           uint64
	Clock               sim.Clock
	Rand                sim.Rand
	CoalesceWindow      time.Duration
	DisableCoalesce     bool
	RateLimiter         *statusTokenBucket
	MaxImmediateRetries int
	CASBaseBackoff      time.Duration
	CASMaxBackoff       time.Duration
	RequeueBaseBackoff  time.Duration
	RequeueMaxBackoff   time.Duration
	OnTeardown          func(error)
	OnError             func(error)
}

type nodeStatusWriter struct {
	client              unitStatusAPI
	scope               controller.ControllerScope
	planPatch           func(work.NodePlacementFence, work.NodeStatusProjection, lkal.Record) (work.NodeStatusPlan, error)
	tenant              string
	obj                 keyspace.Object
	fence               work.NodePlacementFence
	orderedNames        []string
	runnerSeq           uint64
	clock               sim.Clock
	rand                sim.Rand
	coalesceWindow      time.Duration
	limiter             *statusTokenBucket
	maxImmediateRetries int
	casBaseBackoff      time.Duration
	casMaxBackoff       time.Duration
	requeueBaseBackoff  time.Duration
	requeueMaxBackoff   time.Duration
	onTeardown          func(error)
	onError             func(error)

	wakeCh       chan struct{}
	abortCh      chan struct{}
	abortOnce    sync.Once
	teardownOnce sync.Once

	mu                     sync.Mutex
	started                bool
	done                   chan struct{}
	rpcCtx                 context.Context
	rpcCancel              context.CancelFunc
	aborted                bool
	closing                bool
	halted                 bool
	teardownTriggered      bool
	haltErr                error
	transitionSeq          uint64
	mailbox                work.NodeStatusMailbox
	hasLatest              bool
	latest                 lkal.Record
	needReload             bool
	hasCoalesceDeadline    bool
	coalesceDeadline       time.Time
	hasRetryAt             bool
	retryAt                time.Time
	hasRateLimitAt         bool
	rateLimitAt            time.Time
	immediateCASRetries    int
	indeterminateImmediate int
	requeueAttempt         int
	patchCalls             int
	getCalls               int
	staleGenDrops          int
}

func newNodeStatusWriter(cfg statusWriterConfig) (*nodeStatusWriter, error) {
	if cfg.Client == nil {
		return nil, errors.New("status writer: nil client")
	}
	if err := keyspace.ValidateTenant(cfg.Tenant); err != nil {
		return nil, fmt.Errorf("status writer: invalid tenant %q: %w", cfg.Tenant, err)
	}
	if err := keyspace.ValidateName(cfg.UnitName); err != nil {
		return nil, fmt.Errorf("status writer: invalid unit name %q: %w", cfg.UnitName, err)
	}
	if err := cfg.Fence.Validate(); err != nil {
		return nil, err
	}
	if len(cfg.OrderedNames) < 1 || len(cfg.OrderedNames) > work.MaxContainers {
		return nil, fmt.Errorf("status writer: container count %d must be in 1..%d", len(cfg.OrderedNames), work.MaxContainers)
	}
	clk := cfg.Clock
	if clk == nil {
		clk = sim.RealClock()
	}
	rnd := cfg.Rand
	if rnd == nil {
		rnd = sim.CryptoRand()
	}
	runnerSeq := cfg.RunnerSeq
	if runnerSeq == 0 {
		runnerSeq = 1
	}
	coalesce := cfg.CoalesceWindow
	if cfg.DisableCoalesce {
		coalesce = 0
	} else if coalesce == 0 {
		coalesce = defaultStatusCoalesceWindow
	}
	if coalesce < 0 {
		return nil, fmt.Errorf("status writer: negative coalesce window %v", coalesce)
	}
	limiter := cfg.RateLimiter
	if limiter == nil {
		var err error
		limiter, err = newStatusTokenBucket(defaultStatusRateInterval, defaultStatusRateBurst, clk.Now())
		if err != nil {
			return nil, err
		}
	}
	maxRetries := cfg.MaxImmediateRetries
	if maxRetries <= 0 {
		maxRetries = defaultStatusMaxImmediateRetries
	}
	casBase := cfg.CASBaseBackoff
	if casBase <= 0 {
		casBase = defaultStatusCASBaseBackoff
	}
	casMax := cfg.CASMaxBackoff
	if casMax <= 0 {
		casMax = max(defaultStatusCASMaxBackoff, casBase)
	}
	if casMax < casBase {
		casMax = casBase
	}
	reqBase := cfg.RequeueBaseBackoff
	if reqBase <= 0 {
		reqBase = defaultStatusRequeueBaseBackoff
	}
	reqMax := cfg.RequeueMaxBackoff
	if reqMax <= 0 {
		reqMax = max(defaultStatusRequeueMaxBackoff, reqBase)
	}
	if reqMax < reqBase {
		reqMax = reqBase
	}
	return &nodeStatusWriter{
		client:              cfg.Client,
		scope:               controller.NodeUnitStatusScope(cfg.Fence.Node, cfg.Tenant),
		planPatch:           work.PlanNodeStatusPatchFromProjection,
		tenant:              cfg.Tenant,
		obj:                 keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: cfg.UnitName},
		fence:               cfg.Fence,
		orderedNames:        slices.Clone(cfg.OrderedNames),
		runnerSeq:           runnerSeq,
		clock:               clk,
		rand:                rnd,
		coalesceWindow:      coalesce,
		limiter:             limiter,
		maxImmediateRetries: maxRetries,
		casBaseBackoff:      casBase,
		casMaxBackoff:       casMax,
		requeueBaseBackoff:  reqBase,
		requeueMaxBackoff:   reqMax,
		onTeardown:          cfg.OnTeardown,
		onError:             cfg.OnError,
		wakeCh:              make(chan struct{}, 1),
		abortCh:             make(chan struct{}),
		needReload:          true,
	}, nil
}

func (w *nodeStatusWriter) checkGetScope() error {
	return controller.InScope(w.scope, controller.Request{
		Tenant:   w.tenant,
		Object:   w.obj,
		Entrance: controller.EntranceNone,
		Verb:     controller.VerbGet,
	})
}

func (w *nodeStatusWriter) checkPatchStatusScope(ops []patch.Op) error {
	req := controller.Action{
		Kind:      controller.ActionPatchStatus,
		Tenant:    w.tenant,
		Object:    w.obj,
		StatusOps: ops,
	}.ToRequest()
	return controller.InScope(w.scope, req)
}

// VerifyInitialFence reads the unit from the control plane and validates its placement fence
// before local container startup begins, seeding the cached latest envelope on success.
func (w *nodeStatusWriter) VerifyInitialFence(ctx context.Context) error {
	if err := w.checkGetScope(); err != nil {
		return err
	}
	doc, err := w.client.Get(ctx, w.tenant, w.obj, 0)
	w.mu.Lock()
	w.getCalls++
	w.mu.Unlock()
	if err != nil {
		return err
	}
	_, gen, err := work.CheckNodePlacementFence(w.fence, doc)
	if err != nil {
		return err
	}
	if gen < w.fence.RunSpecGeneration {
		return fmt.Errorf("%w: meta/generation %d < runSpecGeneration %d", work.ErrInvalidUnitDocument, gen, w.fence.RunSpecGeneration)
	}
	w.mu.Lock()
	w.latest = doc
	w.hasLatest = true
	w.needReload = false
	w.mu.Unlock()
	return nil
}

// SeedLatest caches a pre-fetched unit envelope without performing a GET RPC.
func (w *nodeStatusWriter) SeedLatest(doc lkal.Record) error {
	_, gen, err := work.CheckNodePlacementFence(w.fence, doc)
	if err != nil {
		return err
	}
	if gen < w.fence.RunSpecGeneration {
		return fmt.Errorf("%w: meta/generation %d < runSpecGeneration %d", work.ErrInvalidUnitDocument, gen, w.fence.RunSpecGeneration)
	}
	w.mu.Lock()
	w.latest = doc
	w.hasLatest = true
	w.needReload = false
	w.mu.Unlock()
	return nil
}

// Latest returns the most recently fetched unit envelope and whether one is cached.
func (w *nodeStatusWriter) Latest() (lkal.Record, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.latest, w.hasLatest
}

// Start launches the single background flush worker goroutine.
func (w *nodeStatusWriter) Start() {
	w.mu.Lock()
	if w.started {
		w.mu.Unlock()
		return
	}
	w.rpcCtx, w.rpcCancel = context.WithCancel(context.Background())
	w.done = make(chan struct{})
	w.started = true
	w.mu.Unlock()

	go w.run()
}

// OnTransition records a lifecycle state transition without blocking on network I/O.
func (w *nodeStatusWriter) OnTransition(st lifecycle.State) {
	proj, err := work.ProjectNodeStatus(w.fence, st, w.orderedNames)
	if err != nil {
		w.reportErr(err)
		return
	}

	w.mu.Lock()
	if w.halted || w.aborted {
		w.mu.Unlock()
		return
	}
	w.transitionSeq++
	seq := work.NodeStatusSeq{
		UnitUID:           w.fence.UnitUID,
		PlacementEpoch:    w.fence.PlacementEpoch,
		RunSpecGeneration: w.fence.RunSpecGeneration,
		RunnerSeq:         w.runnerSeq,
		TransitionSeq:     w.transitionSeq,
	}
	_ = w.enqueueProjectionLocked(seq, proj, st)
	w.mu.Unlock()
}

func (w *nodeStatusWriter) enqueueWithSeq(seq work.NodeStatusSeq, st lifecycle.State) work.NodeStatusEnqueueResult {
	proj, err := work.ProjectNodeStatus(w.fence, st, w.orderedNames)
	if err != nil {
		w.reportErr(err)
		return work.NodeStatusEnqueueStale
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.halted || w.aborted {
		return work.NodeStatusEnqueueStale
	}
	return w.enqueueProjectionLocked(seq, proj, st)
}

func (w *nodeStatusWriter) enqueueProjectionLocked(seq work.NodeStatusSeq, proj work.NodeStatusProjection, st lifecycle.State) work.NodeStatusEnqueueResult {
	var prevPtr *work.NodeStatusProjection
	if prev, ok := w.mailbox.BaselineProjection(); ok {
		prevPtr = &prev
	}
	urgent := work.IsUrgentNodeStatusTransition(prevPtr, proj, st)
	res := w.mailbox.Enqueue(seq, proj, urgent)
	switch res {
	case work.NodeStatusEnqueueQueued:
		if w.coalesceWindow > 0 {
			if !w.hasCoalesceDeadline {
				w.coalesceDeadline = w.clock.Now().Add(w.coalesceWindow)
				w.hasCoalesceDeadline = true
			}
		} else {
			w.hasCoalesceDeadline = false
		}
		w.signalWake()
	case work.NodeStatusEnqueueUrgent:
		w.hasCoalesceDeadline = false
		w.signalWake()
	case work.NodeStatusEnqueueUnchanged:
		if !w.mailbox.HasPending() {
			w.hasCoalesceDeadline = false
		}
	}
	return res
}

// Close flushes any pending status transition until drained, halted, or flushCtx expires.
func (w *nodeStatusWriter) Close(flushCtx context.Context) error {
	if flushCtx == nil {
		flushCtx = context.Background()
	}
	w.mu.Lock()
	w.closing = true
	w.hasCoalesceDeadline = false
	started := w.started
	done := w.done
	w.signalWake()
	w.mu.Unlock()

	if !started {
		return nil
	}

	stopAfter := context.AfterFunc(flushCtx, w.abort)
	defer stopAfter()

	<-done

	w.mu.Lock()
	haltErr := w.haltErr
	aborted := w.aborted
	rpcCancel := w.rpcCancel
	w.mu.Unlock()
	if rpcCancel != nil {
		rpcCancel()
	}
	if haltErr != nil {
		return haltErr
	}
	if aborted {
		return flushCtx.Err()
	}
	return nil
}

// TeardownTriggered reports whether the writer triggered fail-closed Runner teardown.
func (w *nodeStatusWriter) TeardownTriggered() (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.teardownTriggered, w.haltErr
}

// Halted reports whether the writer stopped on a fail-closed or teardown error.
func (w *nodeStatusWriter) Halted() (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.halted, w.haltErr
}

type statusWriterStats struct {
	PatchCalls    int
	GetCalls      int
	StaleGenDrops int
}

func (w *nodeStatusWriter) stats() statusWriterStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return statusWriterStats{
		PatchCalls:    w.patchCalls,
		GetCalls:      w.getCalls,
		StaleGenDrops: w.staleGenDrops,
	}
}

func (w *nodeStatusWriter) signalWake() {
	select {
	case w.wakeCh <- struct{}{}:
	default:
	}
}

func (w *nodeStatusWriter) abort() {
	w.abortOnce.Do(func() {
		w.mu.Lock()
		w.aborted = true
		cancel := w.rpcCancel
		w.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		close(w.abortCh)
	})
}

func (w *nodeStatusWriter) isAborted() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.aborted
}

func (w *nodeStatusWriter) reportErr(err error) {
	if w.onError != nil && err != nil {
		w.onError(err)
	}
}

func (w *nodeStatusWriter) halt(teardown bool, err error) {
	w.mu.Lock()
	w.mailbox.CompleteInFlight(false)
	w.mailbox.ClearPending()
	w.hasCoalesceDeadline = false
	w.hasRetryAt = false
	w.hasRateLimitAt = false
	w.halted = true
	if w.haltErr == nil {
		w.haltErr = err
	}
	if teardown {
		w.teardownTriggered = true
	}
	cb := w.onTeardown
	w.mu.Unlock()

	if teardown && cb != nil {
		w.teardownOnce.Do(func() {
			cb(err)
		})
	}
}

func (w *nodeStatusWriter) run() {
	defer close(w.done)

	for {
		w.mu.Lock()
		if w.halted || w.aborted {
			w.mu.Unlock()
			return
		}
		if !w.mailbox.HasPending() {
			if w.closing {
				w.mu.Unlock()
				return
			}
			w.mu.Unlock()
			select {
			case <-w.wakeCh:
			case <-w.abortCh:
				return
			}
			continue
		}

		now := w.clock.Now()
		waitUntil := now
		if w.hasRetryAt && w.retryAt.After(waitUntil) {
			waitUntil = w.retryAt
		}
		if w.hasRateLimitAt && w.rateLimitAt.After(waitUntil) {
			waitUntil = w.rateLimitAt
		}
		if !w.mailbox.PendingUrgent() && !w.closing && w.hasCoalesceDeadline && w.coalesceDeadline.After(waitUntil) {
			waitUntil = w.coalesceDeadline
		}
		if waitUntil.After(now) {
			delay := waitUntil.Sub(now)
			w.mu.Unlock()
			timerCh, stopTimer := newClockTimer(w.clock, delay)
			select {
			case <-timerCh:
				stopTimer()
			case <-w.wakeCh:
				stopTimer()
			case <-w.abortCh:
				stopTimer()
				return
			}
			continue
		}

		w.hasRetryAt = false
		w.hasRateLimitAt = false
		w.hasCoalesceDeadline = false
		entry, ok := w.mailbox.TakePending()
		if !ok {
			w.mu.Unlock()
			continue
		}
		needReload := w.needReload || !w.hasLatest
		latest := w.latest
		rpcCtx := w.rpcCtx
		w.mu.Unlock()

		w.flushOne(rpcCtx, entry, needReload, latest)
	}
}

func (w *nodeStatusWriter) flushOne(rpcCtx context.Context, entry work.NodeStatusEntry, needReload bool, latest lkal.Record) {
	if needReload {
		if err := w.checkGetScope(); err != nil {
			w.reportErr(err)
			w.halt(false, err)
			return
		}
		doc, err := w.client.Get(rpcCtx, w.tenant, w.obj, 0)
		w.mu.Lock()
		w.getCalls++
		w.mu.Unlock()
		if err != nil {
			if w.isAborted() && isContextErr(err) {
				w.mu.Lock()
				w.mailbox.RequeueInFlight()
				w.mu.Unlock()
				return
			}
			w.reportErr(err)
			switch classifyGetError(err) {
			case work.NodeStatusActionTeardown:
				w.halt(true, err)
			case work.NodeStatusActionRequeueBackoff:
				w.scheduleRequeueBackoff(true)
			default:
				w.halt(false, err)
			}
			return
		}
		if _, gen, err := work.CheckNodePlacementFence(w.fence, doc); err != nil {
			w.reportErr(err)
			w.halt(errors.Is(err, work.ErrNodePlacementLost), err)
			return
		} else if gen < w.fence.RunSpecGeneration {
			gerr := fmt.Errorf("%w: meta/generation %d < runSpecGeneration %d", work.ErrInvalidUnitDocument, gen, w.fence.RunSpecGeneration)
			w.reportErr(gerr)
			w.halt(false, gerr)
			return
		}

		latest = doc
		w.mu.Lock()
		w.latest = doc
		w.hasLatest = true
		w.needReload = false
		// Pick up any fresher transition that arrived while GET was in flight.
		if w.mailbox.HasPending() {
			w.mailbox.RequeueInFlight()
			if newer, ok := w.mailbox.TakePending(); ok {
				entry = newer
			}
		}
		w.mu.Unlock()
	}

	plan, err := w.planPatch(w.fence, entry.Projection, latest)
	if err != nil {
		w.reportErr(err)
		w.halt(errors.Is(err, work.ErrNodePlacementLost), err)
		return
	}
	if plan.Outcome == work.NodeStatusPlanNoOp || plan.Outcome == work.NodeStatusPlanStaleGeneration {
		w.mu.Lock()
		if plan.Outcome == work.NodeStatusPlanStaleGeneration {
			w.staleGenDrops++
		}
		w.mailbox.CompleteInFlight(true)
		w.immediateCASRetries = 0
		w.indeterminateImmediate = 0
		w.requeueAttempt = 0
		w.hasRetryAt = false
		w.mu.Unlock()
		return
	}

	if err := w.checkPatchStatusScope(plan.Ops); err != nil {
		w.reportErr(err)
		w.halt(false, err)
		return
	}

	if w.limiter != nil {
		now := w.clock.Now()
		if wait := w.limiter.reserve(now); wait > 0 {
			w.mu.Lock()
			w.mailbox.RequeueInFlight()
			w.rateLimitAt = now.Add(wait)
			w.hasRateLimitAt = true
			w.mu.Unlock()
			return
		}
	}

	updated, err := w.client.PatchStatus(rpcCtx, w.tenant, w.obj, plan.Ops)
	w.mu.Lock()
	w.patchCalls++
	w.mu.Unlock()
	if err == nil {
		w.mu.Lock()
		w.latest = updated
		w.hasLatest = true
		w.needReload = false
		w.mailbox.CompleteInFlight(true)
		w.immediateCASRetries = 0
		w.indeterminateImmediate = 0
		w.requeueAttempt = 0
		w.hasRetryAt = false
		w.mu.Unlock()
		return
	}

	if w.isAborted() && isContextErr(err) {
		w.mu.Lock()
		w.mailbox.RequeueInFlight()
		w.needReload = true
		w.mu.Unlock()
		return
	}

	action := classifyPatchStatusError(err)
	switch action {
	case work.NodeStatusActionRetryCAS:
		w.mu.Lock()
		w.needReload = true
		w.mailbox.RequeueInFlight()
		var delay time.Duration
		if w.immediateCASRetries < w.maxImmediateRetries {
			delay = jitteredExpBackoff(w.rand, w.casBaseBackoff, w.casMaxBackoff, w.immediateCASRetries)
			w.immediateCASRetries++
		} else {
			delay = jitteredExpBackoff(w.rand, w.requeueBaseBackoff, w.requeueMaxBackoff, w.requeueAttempt)
			w.requeueAttempt++
		}
		w.retryAt = w.clock.Now().Add(delay)
		w.hasRetryAt = true
		w.mu.Unlock()

	case work.NodeStatusActionReReadIndeterminate:
		w.reportErr(err)
		w.mu.Lock()
		w.needReload = true
		w.mailbox.RequeueInFlight()
		// Re-read once immediately to resolve transient K502/disconnects; back off on repeats.
		if w.indeterminateImmediate == 0 {
			w.indeterminateImmediate++
			w.hasRetryAt = false
		} else {
			delay := jitteredExpBackoff(w.rand, w.requeueBaseBackoff, w.requeueMaxBackoff, w.requeueAttempt)
			w.requeueAttempt++
			w.retryAt = w.clock.Now().Add(delay)
			w.hasRetryAt = true
		}
		w.mu.Unlock()

	case work.NodeStatusActionRequeueBackoff:
		w.reportErr(err)
		w.scheduleRequeueBackoff(false)

	case work.NodeStatusActionTeardown:
		w.reportErr(err)
		w.halt(true, err)

	default:
		w.reportErr(err)
		w.halt(false, err)
	}
}

func (w *nodeStatusWriter) scheduleRequeueBackoff(needReload bool) {
	w.mu.Lock()
	if needReload {
		w.needReload = true
	}
	w.mailbox.RequeueInFlight()
	delay := jitteredExpBackoff(w.rand, w.requeueBaseBackoff, w.requeueMaxBackoff, w.requeueAttempt)
	w.requeueAttempt++
	w.retryAt = w.clock.Now().Add(delay)
	w.hasRetryAt = true
	w.mu.Unlock()
}

func classifyPatchStatusError(err error) work.NodeStatusErrorAction {
	if err == nil {
		return work.NodeStatusActionFailClosed
	}
	if errors.Is(err, controller.ErrOutOfScope) {
		return work.NodeStatusActionFailClosed
	}
	var we *wire.Error
	if errors.As(err, &we) && we != nil {
		return work.ClassifyNodeStatusFailure(work.NodeStatusFailure{
			HasResponse: true,
			Status:      we.Status,
			Kind:        string(we.Kind),
			Code:        we.Code,
		})
	}
	if errors.Is(err, ownership.ErrIndeterminateOutcome) {
		return work.NodeStatusActionReReadIndeterminate
	}
	if wire.IsCasConflict(err) || resource.IsTransientCASConflict(err) {
		return work.NodeStatusActionRetryCAS
	}
	if errors.Is(err, wire.ErrNotFound) || errors.Is(err, resource.ErrNotFound) || errors.Is(err, wire.ErrConflict) {
		return work.NodeStatusActionTeardown
	}
	if errors.Is(err, resource.ErrReadFailed) {
		return work.NodeStatusActionRequeueBackoff
	}
	var pe *patch.Error
	if errors.As(err, &pe) {
		return work.NodeStatusActionFailClosed
	}
	var ee *envelope.Error
	if errors.As(err, &ee) {
		return work.NodeStatusActionFailClosed
	}
	return work.ClassifyNodeStatusFailure(work.NodeStatusFailure{
		HasResponse: false,
		Transport:   true,
	})
}

func classifyGetError(err error) work.NodeStatusErrorAction {
	if err == nil {
		return work.NodeStatusActionFailClosed
	}
	if errors.Is(err, controller.ErrOutOfScope) {
		return work.NodeStatusActionFailClosed
	}
	var we *wire.Error
	if errors.As(err, &we) && we != nil {
		return work.ClassifyNodeStatusReadFailure(work.NodeStatusFailure{
			HasResponse: true,
			Status:      we.Status,
			Kind:        string(we.Kind),
			Code:        we.Code,
		})
	}
	if errors.Is(err, wire.ErrNotFound) || errors.Is(err, resource.ErrNotFound) {
		return work.NodeStatusActionTeardown
	}
	if errors.Is(err, resource.ErrReadFailed) {
		return work.NodeStatusActionRequeueBackoff
	}
	var ee *envelope.Error
	if errors.As(err, &ee) {
		return work.NodeStatusActionFailClosed
	}
	return work.ClassifyNodeStatusReadFailure(work.NodeStatusFailure{
		HasResponse: false,
		Transport:   true,
	})
}

func isContextErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func jitteredExpBackoff(rnd sim.Rand, base, maxDelay time.Duration, attempt int) time.Duration {
	if base <= 0 || maxDelay <= 0 {
		return 0
	}
	upper := min(base, maxDelay)
	shift := min(max(attempt, 0), 20)
	for range shift {
		if upper >= maxDelay/2 {
			upper = maxDelay
			break
		}
		upper *= 2
	}
	half := upper / 2
	span := upper - half
	if span <= 0 || rnd == nil {
		return upper
	}
	return half + time.Duration(rnd.Int64N(int64(span)+1))
}

func newClockTimer(clk sim.Clock, d time.Duration) (<-chan time.Time, func()) {
	if tc, ok := clk.(sim.TimerClock); ok {
		tm := tc.NewTimer(d)
		return tm.C(), func() { tm.Stop() }
	}
	return clk.After(d), func() {}
}

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}
