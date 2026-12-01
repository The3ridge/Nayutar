package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/wire"
	"github.com/Kaikei-e/Nayutar/core/work"
)

const (
	// DefaultMaxImmediateRetries bounds immediate RoC retries per reconcile call (ADR 0038 D3).
	DefaultMaxImmediateRetries = 5
	// DefaultBaseBackoff is the initial jittered backoff unit on transient CAS conflict.
	DefaultBaseBackoff = 5 * time.Millisecond
	// DefaultMaxBackoff caps the jittered backoff delay on transient CAS conflict.
	DefaultMaxBackoff = 100 * time.Millisecond
)

// ErrConflictBudgetExhausted is returned when immediate RoC retries exceed MaxImmediateRetries,
// signaling the controller runner to requeue the key rather than starving peer controllers.
var ErrConflictBudgetExhausted = errors.New("controller: CAS conflict retry budget exhausted")

// ClassifyWriteError determines whether err is a transient CAS conflict, an indeterminate
// outcome requiring step-1 re-read and idempotency evaluation (K502), or a fail-closed error.
func ClassifyWriteError(err error) RetryDisposition {
	if err == nil {
		return DispositionFailClosed
	}
	if isIndeterminateOutcome(err) {
		return DispositionReReadOnIndeterminate
	}
	if resource.IsTransientCASConflict(err) || wire.IsCasConflict(err) {
		return DispositionRetryCAS
	}
	return DispositionFailClosed
}

func isIndeterminateOutcome(err error) bool {
	if errors.Is(err, ownership.ErrIndeterminateOutcome) {
		return true
	}
	var oe *ownership.Error
	if errors.As(err, &oe) && oe.Code == ownership.CodeIndeterminateOutcome {
		return true
	}
	var we *wire.Error
	if errors.As(err, &we) && we.Code == ownership.CodeIndeterminateOutcome {
		return true
	}
	return false
}

// Backend abstracts the underlying store/API operations executed after InScope passes.
type Backend interface {
	Get(ctx context.Context, tenantName string, obj keyspace.Object) (lkal.Record, bool, error)
	List(ctx context.Context, tenantName, group, kind string, opts resource.ListOptions) (resource.ListResult, error)
	HasBackRef(ctx context.Context, tenantName string, target, source keyspace.Object) (bool, error)
	ListNodes(ctx context.Context) ([]liveness.Record, store.Rev, error)
	Apply(ctx context.Context, tenantName string, principal refs.Principal, declaration lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error)
	Prune(ctx context.Context, tenantName string, principal refs.Principal, declaration lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error)
	Delete(ctx context.Context, tenantName string, obj keyspace.Object, rev int64) error
	UpdateStatus(ctx context.Context, tenantName string, candidate lkal.Record) (lkal.Record, error)
	PatchStatus(ctx context.Context, tenantName string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error)
}

// TenantObjects binds one tenant's *resource.Objects handle and its tenant.Store for back-ref lookup.
type TenantObjects struct {
	Objects *resource.Objects
	Store   tenant.Store
}

// ObjectsBackend adapts in-process *resource.Objects handles and an optional *liveness.Registry to Backend.
type ObjectsBackend struct {
	tenants map[string]TenantObjects
	nodes   *liveness.Registry
}

// NewObjectsBackend builds an ObjectsBackend serving the given per-tenant handles and optional node registry.
func NewObjectsBackend(tenants map[string]TenantObjects, nodes *liveness.Registry) *ObjectsBackend {
	cp := make(map[string]TenantObjects, len(tenants))
	for k, v := range tenants {
		cp[k] = v
	}
	return &ObjectsBackend{tenants: cp, nodes: nodes}
}

func (b *ObjectsBackend) tenantHandle(name string) (TenantObjects, error) {
	h, ok := b.tenants[name]
	if !ok || h.Objects == nil {
		return TenantObjects{}, fmt.Errorf("%w: %s", tenant.ErrNotRegistered, name)
	}
	return h, nil
}

func (b *ObjectsBackend) Get(ctx context.Context, tenantName string, obj keyspace.Object) (lkal.Record, bool, error) {
	h, err := b.tenantHandle(tenantName)
	if err != nil {
		return lkal.Record{}, false, err
	}
	doc, err := h.Objects.Get(ctx, obj)
	if err != nil {
		if errors.Is(err, resource.ErrNotFound) {
			return lkal.Record{}, false, nil
		}
		return lkal.Record{}, false, err
	}
	return doc, true, nil
}

func (b *ObjectsBackend) List(ctx context.Context, tenantName, group, kind string, opts resource.ListOptions) (resource.ListResult, error) {
	h, err := b.tenantHandle(tenantName)
	if err != nil {
		return resource.ListResult{}, err
	}
	return h.Objects.List(ctx, group, kind, opts)
}

func (b *ObjectsBackend) HasBackRef(ctx context.Context, tenantName string, target, source keyspace.Object) (bool, error) {
	h, err := b.tenantHandle(tenantName)
	if err != nil {
		return false, err
	}
	if h.Store == nil {
		return false, nil
	}
	rel, err := (keyspace.Key{
		Family: keyspace.FamilyBackRef,
		Tenant: tenantName,
		Object: target,
		Source: source,
	}).Rel()
	if err != nil {
		return false, err
	}
	_, _, err = h.Store.Get(ctx, rel, 0)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (b *ObjectsBackend) ListNodes(ctx context.Context) ([]liveness.Record, store.Rev, error) {
	if b.nodes == nil {
		return nil, 0, errors.New("controller: node registry unavailable")
	}
	return b.nodes.List(ctx)
}

func (b *ObjectsBackend) Apply(ctx context.Context, tenantName string, principal refs.Principal, declaration lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	h, err := b.tenantHandle(tenantName)
	if err != nil {
		return resource.ApplyResult{}, err
	}
	return h.Objects.Apply(ctx, principal, declaration, opts)
}

func (b *ObjectsBackend) Prune(ctx context.Context, tenantName string, principal refs.Principal, declaration lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	h, err := b.tenantHandle(tenantName)
	if err != nil {
		return resource.ApplyResult{}, err
	}
	return h.Objects.Prune(ctx, principal, declaration, opts)
}

func (b *ObjectsBackend) Delete(ctx context.Context, tenantName string, obj keyspace.Object, rev int64) error {
	h, err := b.tenantHandle(tenantName)
	if err != nil {
		return err
	}
	return h.Objects.Delete(ctx, obj, rev)
}

func (b *ObjectsBackend) UpdateStatus(ctx context.Context, tenantName string, candidate lkal.Record) (lkal.Record, error) {
	h, err := b.tenantHandle(tenantName)
	if err != nil {
		return lkal.Record{}, err
	}
	return h.Objects.UpdateStatus(ctx, candidate)
}

func (b *ObjectsBackend) PatchStatus(ctx context.Context, tenantName string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error) {
	h, err := b.tenantHandle(tenantName)
	if err != nil {
		return lkal.Record{}, err
	}
	return h.Objects.PatchStatus(ctx, obj, ops)
}

// ClientConfig configures a ScopedClient with InScope enforcement and CAS-only RoC.
type ClientConfig struct {
	Scope               ControllerScope
	Principal           refs.Principal
	Backend             Backend
	Clock               sim.Clock
	Rand                sim.Rand
	MaxImmediateRetries int
	BaseBackoff         time.Duration
	MaxBackoff          time.Duration
	OnScopeViolation    func(req Request, err error)
}

// ScopedClient dispatches every controller read and write through InScope and executes
// check-then-update Retry-on-Conflict (RoC) strictly on transient CAS conflicts.
type ScopedClient struct {
	scope            ControllerScope
	principal        refs.Principal
	backend          Backend
	clock            sim.Clock
	rand             sim.Rand
	maxRetries       int
	baseBackoff      time.Duration
	maxBackoff       time.Duration
	onScopeViolation func(req Request, err error)
	scopeViolations  atomic.Int64
}

// NewScopedClient constructs a ScopedClient enforcing cfg.Scope on every request.
func NewScopedClient(cfg ClientConfig) (*ScopedClient, error) {
	if cfg.Backend == nil {
		return nil, errors.New("controller: nil backend")
	}
	clk := cfg.Clock
	if clk == nil {
		clk = sim.RealClock()
	}
	rnd := cfg.Rand
	if rnd == nil {
		rnd = sim.CryptoRand()
	}
	maxRetries := cfg.MaxImmediateRetries
	if maxRetries <= 0 {
		maxRetries = DefaultMaxImmediateRetries
	}
	baseBackoff := cfg.BaseBackoff
	if baseBackoff <= 0 {
		baseBackoff = DefaultBaseBackoff
	}
	maxBackoff := cfg.MaxBackoff
	if maxBackoff <= 0 {
		maxBackoff = DefaultMaxBackoff
	}
	if maxBackoff < baseBackoff {
		maxBackoff = baseBackoff
	}
	return &ScopedClient{
		scope:            cfg.Scope,
		principal:        cfg.Principal,
		backend:          cfg.Backend,
		clock:            clk,
		rand:             rnd,
		maxRetries:       maxRetries,
		baseBackoff:      baseBackoff,
		maxBackoff:       maxBackoff,
		onScopeViolation: cfg.OnScopeViolation,
	}, nil
}

// Scope returns the controller's immutable scope descriptor.
func (c *ScopedClient) Scope() ControllerScope { return c.scope }

// ScopeViolations returns the total number of requests rejected by InScope.
func (c *ScopedClient) ScopeViolations() int64 { return c.scopeViolations.Load() }

func (c *ScopedClient) checkScope(req Request) error {
	if err := InScope(c.scope, req); err != nil {
		c.scopeViolations.Add(1)
		if c.onScopeViolation != nil {
			c.onScopeViolation(req, err)
		}
		return err
	}
	return nil
}

// CheckWatch verifies that watching (group, kind) in tenantName is within the controller's scope.
func (c *ScopedClient) CheckWatch(tenantName, group, kind string) error {
	return c.checkScope(Request{
		Tenant:   tenantName,
		Object:   keyspace.Object{Group: group, Kind: kind},
		Entrance: EntranceNone,
		Verb:     VerbWatch,
	})
}

// Get reads a primary object after checking InScope.
func (c *ScopedClient) Get(ctx context.Context, tenantName string, obj keyspace.Object) (lkal.Record, bool, error) {
	if err := c.checkScope(Request{
		Tenant:   tenantName,
		Object:   obj,
		Entrance: EntranceNone,
		Verb:     VerbGet,
	}); err != nil {
		return lkal.Record{}, false, err
	}
	return c.backend.Get(ctx, tenantName, obj)
}

// GetReferenced reads a non-primary intra-tenant object only after verifying BOTH the
// /t/<tenant>/ref/... back-reference index AND the primary source object's spec Ref fields.
func (c *ScopedClient) GetReferenced(ctx context.Context, tenantName string, target, source keyspace.Object) (lkal.Record, bool, error) {
	srcDoc, exists, err := c.Get(ctx, tenantName, source)
	if err != nil {
		return lkal.Record{}, false, err
	}
	if !exists {
		return lkal.Record{}, false, fmt.Errorf("%w: reference source %v does not exist", ErrOutOfScope, source)
	}
	hasBR, err := c.backend.HasBackRef(ctx, tenantName, target, source)
	if err != nil {
		return lkal.Record{}, false, err
	}
	proof := &RefProof{
		Source:         source,
		BackRefPresent: hasBR,
		SourceDoc:      srcDoc,
	}
	if err := c.checkScope(Request{
		Tenant:   tenantName,
		Object:   target,
		Entrance: EntranceNone,
		Verb:     VerbGet,
		RefProof: proof,
	}); err != nil {
		return lkal.Record{}, false, err
	}
	return c.backend.Get(ctx, tenantName, target)
}

// List reads all objects of a primary (group, kind) in tenantName after checking InScope.
func (c *ScopedClient) List(ctx context.Context, tenantName, group, kind string, opts resource.ListOptions) (resource.ListResult, error) {
	if err := c.checkScope(Request{
		Tenant:   tenantName,
		Object:   keyspace.Object{Group: group, Kind: kind},
		Entrance: EntranceNone,
		Verb:     VerbList,
	}); err != nil {
		return resource.ListResult{}, err
	}
	return c.backend.List(ctx, tenantName, group, kind, opts)
}

// ListNodes reads /sys/nodes/* liveness records after checking read-only SysNodes scope.
func (c *ScopedClient) ListNodes(ctx context.Context) ([]liveness.Record, store.Rev, error) {
	if err := c.checkScope(Request{
		SysResource: SysNodes,
		Entrance:    EntranceNone,
		Verb:        VerbList,
	}); err != nil {
		return nil, 0, err
	}
	return c.backend.ListNodes(ctx)
}

// ApplyOutcome reports the result of a CheckThenApply or CheckThenPrune transaction.
type ApplyOutcome struct {
	Object   lkal.Record
	Result   resource.ApplyResult
	Applied  bool
	Attempts int
}

// StatusOutcome reports the result of a CheckThenUpdateStatus or CheckThenPatchStatus transaction.
type StatusOutcome struct {
	Object   lkal.Record
	Updated  bool
	Attempts int
}

// CheckThenApply executes the ADR 0038 RoC transaction for EntranceSpec Apply:
//   - Absent object: omits meta/revision and relies on Objects.Apply's internal ModRev==0 CAS Txn.
//   - Existing object: attaches meta/revision = latest.ModRev with ApplyOptions{ExpectedOwnerRev: 0, Expect: ""}.
//   - Retries ONLY on transient CAS conflict (with jittered backoff) or K502 re-read idempotency.
func (c *ScopedClient) CheckThenApply(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	compute func(latest *lkal.Record) (spec lkal.Record, apply bool, err error),
) (ApplyOutcome, error) {
	var pendingIndeterminate error
	for attempt := 0; ; attempt++ {
		var latest *lkal.Record
		if attempt == 0 && initial != nil {
			cp := *initial
			latest = &cp
		} else {
			doc, exists, err := c.Get(ctx, tenantName, obj)
			if err != nil {
				if pendingIndeterminate != nil && !errors.Is(err, ErrOutOfScope) {
					return ApplyOutcome{Attempts: attempt}, fmt.Errorf("%w: %w", pendingIndeterminate, err)
				}
				return ApplyOutcome{Attempts: attempt}, err
			}
			pendingIndeterminate = nil
			if exists {
				latest = &doc
			}
		}

		spec, ok, err := compute(latest)
		if err != nil {
			return ApplyOutcome{Attempts: attempt}, err
		}
		if !ok {
			var objRec lkal.Record
			if latest != nil {
				objRec = *latest
			}
			return ApplyOutcome{Object: objRec, Applied: false, Attempts: attempt}, nil
		}

		var rev int64
		if latest != nil {
			rev = EnvelopeRevision(*latest)
		}
		decl := BuildSpecEnvelope(obj, rev, spec)
		if err := c.checkScope(Request{
			Tenant:      tenantName,
			Object:      obj,
			Entrance:    EntranceSpec,
			Verb:        VerbApply,
			Declaration: &decl,
		}); err != nil {
			return ApplyOutcome{Attempts: attempt}, err
		}

		res, err := c.backend.Apply(ctx, tenantName, c.principal, decl, resource.ApplyOptions{})
		if err == nil {
			return ApplyOutcome{Object: res.Object, Result: res, Applied: true, Attempts: attempt + 1}, nil
		}
		if ClassifyWriteError(err) == DispositionReReadOnIndeterminate {
			pendingIndeterminate = err
		}
		if err := c.handleWriteError(ctx, attempt, err); err != nil {
			return ApplyOutcome{Attempts: attempt + 1}, err
		}
	}
}

// CheckThenPrune executes the ADR 0038 RoC transaction for EntranceSpec Prune.
func (c *ScopedClient) CheckThenPrune(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	compute func(latest lkal.Record) (spec lkal.Record, prune bool, err error),
) (ApplyOutcome, error) {
	var pendingIndeterminate error
	for attempt := 0; ; attempt++ {
		var latest lkal.Record
		if attempt == 0 && initial != nil {
			latest = *initial
		} else {
			doc, exists, err := c.Get(ctx, tenantName, obj)
			if err != nil {
				if pendingIndeterminate != nil && !errors.Is(err, ErrOutOfScope) {
					return ApplyOutcome{Attempts: attempt}, fmt.Errorf("%w: %w", pendingIndeterminate, err)
				}
				return ApplyOutcome{Attempts: attempt}, err
			}
			pendingIndeterminate = nil
			if !exists {
				return ApplyOutcome{Applied: false, Attempts: attempt}, nil
			}
			latest = doc
		}

		spec, ok, err := compute(latest)
		if err != nil {
			return ApplyOutcome{Attempts: attempt}, err
		}
		if !ok {
			return ApplyOutcome{Object: latest, Applied: false, Attempts: attempt}, nil
		}

		rev := EnvelopeRevision(latest)
		decl := BuildSpecEnvelope(obj, rev, spec)
		if err := c.checkScope(Request{
			Tenant:      tenantName,
			Object:      obj,
			Entrance:    EntranceSpec,
			Verb:        VerbPrune,
			Declaration: &decl,
		}); err != nil {
			return ApplyOutcome{Attempts: attempt}, err
		}

		res, err := c.backend.Prune(ctx, tenantName, c.principal, decl, resource.ApplyOptions{})
		if err == nil {
			return ApplyOutcome{Object: res.Object, Result: res, Applied: true, Attempts: attempt + 1}, nil
		}
		if ClassifyWriteError(err) == DispositionReReadOnIndeterminate {
			pendingIndeterminate = err
		}
		if err := c.handleWriteError(ctx, attempt, err); err != nil {
			return ApplyOutcome{Attempts: attempt + 1}, err
		}
	}
}

// CheckThenUpdateStatus executes the ADR 0038 RoC transaction for EntranceStatus UpdateStatus.
func (c *ScopedClient) CheckThenUpdateStatus(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	compute func(latest lkal.Record) (status lkal.Record, update bool, err error),
) (StatusOutcome, error) {
	var pendingIndeterminate error
	for attempt := 0; ; attempt++ {
		var latest lkal.Record
		if attempt == 0 && initial != nil {
			latest = *initial
		} else {
			doc, exists, err := c.Get(ctx, tenantName, obj)
			if err != nil {
				if pendingIndeterminate != nil && !errors.Is(err, ErrOutOfScope) {
					return StatusOutcome{Attempts: attempt}, fmt.Errorf("%w: %w", pendingIndeterminate, err)
				}
				return StatusOutcome{Attempts: attempt}, err
			}
			pendingIndeterminate = nil
			if !exists {
				return StatusOutcome{Updated: false, Attempts: attempt}, nil
			}
			latest = doc
		}

		statusRec, ok, err := compute(latest)
		if err != nil {
			return StatusOutcome{Attempts: attempt}, err
		}
		if !ok {
			return StatusOutcome{Object: latest, Updated: false, Attempts: attempt}, nil
		}

		rev := EnvelopeRevision(latest)
		cand := BuildStatusEnvelope(obj, rev, statusRec)
		if err := c.checkScope(Request{
			Tenant:      tenantName,
			Object:      obj,
			Entrance:    EntranceStatus,
			Verb:        VerbUpdateStatus,
			StatusPaths: extractStatusRecordPaths(statusRec),
		}); err != nil {
			return StatusOutcome{Attempts: attempt}, err
		}

		updated, err := c.backend.UpdateStatus(ctx, tenantName, cand)
		if err == nil {
			return StatusOutcome{Object: updated, Updated: true, Attempts: attempt + 1}, nil
		}
		if ClassifyWriteError(err) == DispositionReReadOnIndeterminate {
			pendingIndeterminate = err
		}
		if err := c.handleWriteError(ctx, attempt, err); err != nil {
			return StatusOutcome{Attempts: attempt + 1}, err
		}
	}
}

// CheckThenPatchStatus executes the ADR 0038 RoC transaction for EntranceStatus PatchStatus,
// prepending patch.Op{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(latestRev)}.
func (c *ScopedClient) CheckThenPatchStatus(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	compute func(latest lkal.Record) (ops []patch.Op, update bool, err error),
) (StatusOutcome, error) {
	var pendingIndeterminate error
	for attempt := 0; ; attempt++ {
		var latest lkal.Record
		if attempt == 0 && initial != nil {
			latest = *initial
		} else {
			doc, exists, err := c.Get(ctx, tenantName, obj)
			if err != nil {
				if pendingIndeterminate != nil && !errors.Is(err, ErrOutOfScope) {
					return StatusOutcome{Attempts: attempt}, fmt.Errorf("%w: %w", pendingIndeterminate, err)
				}
				return StatusOutcome{Attempts: attempt}, err
			}
			pendingIndeterminate = nil
			if !exists {
				return StatusOutcome{Updated: false, Attempts: attempt}, nil
			}
			latest = doc
		}

		ops, ok, err := compute(latest)
		if err != nil {
			return StatusOutcome{Attempts: attempt}, err
		}
		if !ok || len(ops) == 0 {
			return StatusOutcome{Object: latest, Updated: false, Attempts: attempt}, nil
		}

		if err := c.checkScope(Request{
			Tenant:      tenantName,
			Object:      obj,
			Entrance:    EntranceStatus,
			Verb:        VerbPatchStatus,
			StatusPaths: extractPatchOpPaths(ops),
		}); err != nil {
			return StatusOutcome{Attempts: attempt}, err
		}

		rev := EnvelopeRevision(latest)
		guarded := make([]patch.Op, 0, len(ops)+1)
		guarded = append(guarded, patch.Op{
			Kind:  patch.OpTest,
			Path:  resource.RevisionPath,
			Value: lkal.Int(rev),
		})
		for _, op := range ops {
			if op.Kind == patch.OpTest && op.Path == resource.RevisionPath {
				continue
			}
			guarded = append(guarded, op)
		}

		updated, err := c.backend.PatchStatus(ctx, tenantName, obj, guarded)
		if err == nil {
			return StatusOutcome{Object: updated, Updated: true, Attempts: attempt + 1}, nil
		}
		if ClassifyWriteError(err) == DispositionReReadOnIndeterminate {
			pendingIndeterminate = err
		}
		if err := c.handleWriteError(ctx, attempt, err); err != nil {
			return StatusOutcome{Attempts: attempt + 1}, err
		}
	}
}

// CheckThenDelete conditionally deletes obj with CAS revision guard, retrying only on transient CAS conflicts.
func (c *ScopedClient) CheckThenDelete(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	shouldDelete func(latest lkal.Record) (bool, error),
) (bool, error) {
	var pendingIndeterminate error
	for attempt := 0; ; attempt++ {
		var latest lkal.Record
		if attempt == 0 && initial != nil {
			latest = *initial
		} else {
			doc, exists, err := c.Get(ctx, tenantName, obj)
			if err != nil {
				if pendingIndeterminate != nil && !errors.Is(err, ErrOutOfScope) {
					return false, fmt.Errorf("%w: %w", pendingIndeterminate, err)
				}
				return false, err
			}
			pendingIndeterminate = nil
			if !exists {
				return false, nil
			}
			latest = doc
		}

		ok, err := shouldDelete(latest)
		if err != nil || !ok {
			return false, err
		}

		if err := c.checkScope(Request{
			Tenant:   tenantName,
			Object:   obj,
			Entrance: EntranceSpec,
			Verb:     VerbDelete,
		}); err != nil {
			return false, err
		}

		rev := EnvelopeRevision(latest)
		err = c.backend.Delete(ctx, tenantName, obj, rev)
		if err == nil {
			return true, nil
		}
		if errors.Is(err, resource.ErrNotFound) || errors.Is(err, wire.ErrNotFound) {
			return false, nil
		}
		if ClassifyWriteError(err) == DispositionReReadOnIndeterminate {
			pendingIndeterminate = err
		}
		if err := c.handleWriteError(ctx, attempt, err); err != nil {
			return false, err
		}
	}
}

func (c *ScopedClient) handleWriteError(ctx context.Context, attempt int, err error) error {
	disp := ClassifyWriteError(err)
	if disp == DispositionFailClosed {
		return err
	}
	if attempt >= c.maxRetries {
		return fmt.Errorf("%w: %w", ErrConflictBudgetExhausted, err)
	}
	if disp == DispositionRetryCAS {
		delay := c.jitteredBackoff(attempt)
		if delay > 0 {
			select {
			case <-c.clock.After(delay):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	// DispositionReReadOnIndeterminate returns immediately to step 1 without blind resend.
	if ctxErr := ctx.Err(); ctxErr != nil {
		if disp == DispositionReReadOnIndeterminate {
			return fmt.Errorf("%w: %w", err, ctxErr)
		}
		return ctxErr
	}
	return nil
}

func (c *ScopedClient) jitteredBackoff(attempt int) time.Duration {
	shift := min(max(attempt, 0), 10)
	upper := c.baseBackoff << shift
	if upper <= 0 || upper > c.maxBackoff {
		upper = c.maxBackoff
	}
	n := int64(upper)
	if n <= 1 {
		return upper
	}
	half := n / 2
	jitter := c.rand.Int64N(n - half + 1)
	return time.Duration(half + jitter)
}

// ExecuteWorkloadReconcile runs one full scoped reconcile pass for a work.nayutar/workload object,
// executing each emitted Action through RoC.
func ExecuteWorkloadReconcile(ctx context.Context, client *ScopedClient, tenantName, workloadName string) error {
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: workloadName}
	wlDoc, exists, err := client.Get(ctx, tenantName, wlObj)
	if err != nil || !exists {
		return err
	}
	wlItem, err := DecodeWorkloadItem(wlDoc)
	if err != nil {
		return err
	}

	unitList, err := client.List(ctx, tenantName, work.GroupWork, work.KindUnit, resource.ListOptions{})
	if err != nil {
		return err
	}
	units := make([]UnitItem, 0, len(unitList.Items))
	unitDocs := make(map[string]lkal.Record, len(unitList.Items))
	for _, doc := range unitList.Items {
		u, err := DecodeUnitItem(doc)
		if err != nil {
			return err
		}
		units = append(units, u)
		unitDocs[u.Name] = doc
	}

	actions, err := ReconcileWorkload(WorkloadSnapshot{
		Tenant:   tenantName,
		Workload: wlItem,
		Units:    units,
	})
	if err != nil {
		return err
	}

	ownerRef := lkal.Ref{work.QualifiedWorkload, wlItem.Name}
	desiredUnitSpec := work.UnitSpec{
		Owner:    ownerRef,
		Template: wlItem.Spec.Template,
		Refs:     wlItem.Spec.Refs,
	}
	desiredUnitSpecRec, err := work.EncodeUnitSpec(desiredUnitSpec)
	if err != nil {
		return err
	}

	for _, act := range actions {
		switch act.Kind {
		case ActionApply:
			var initial *lkal.Record
			if doc, ok := unitDocs[act.Object.Name]; ok {
				initial = &doc
			}
			_, err := client.CheckThenApply(ctx, tenantName, act.Object, initial, func(latest *lkal.Record) (lkal.Record, bool, error) {
				if latest == nil {
					return desiredUnitSpecRec, true, nil
				}
				cur, err := DecodeUnitItem(*latest)
				if err != nil {
					return lkal.Record{}, false, err
				}
				if unitOwnedSpecMatches(desiredUnitSpec, cur.Spec) {
					return lkal.Record{}, false, nil
				}
				return desiredUnitSpecRec, true, nil
			})
			if err != nil {
				return err
			}
		case ActionPrune:
			var initial *lkal.Record
			if doc, ok := unitDocs[act.Object.Name]; ok {
				initial = &doc
			}
			_, err := client.CheckThenPrune(ctx, tenantName, act.Object, initial, func(latest lkal.Record) (lkal.Record, bool, error) {
				cur, err := DecodeUnitItem(latest)
				if err != nil {
					return lkal.Record{}, false, err
				}
				if unitOwnedSpecMatches(desiredUnitSpec, cur.Spec) {
					return lkal.Record{}, false, nil
				}
				return desiredUnitSpecRec, true, nil
			})
			if err != nil {
				return err
			}
		case ActionDelete:
			var initial *lkal.Record
			if doc, ok := unitDocs[act.Object.Name]; ok {
				initial = &doc
			}
			_, err := client.CheckThenDelete(ctx, tenantName, act.Object, initial, func(latest lkal.Record) (bool, error) {
				cur, err := DecodeUnitItem(latest)
				if err != nil {
					return false, err
				}
				return slices.Equal(cur.Spec.Owner, ownerRef), nil
			})
			if err != nil {
				return err
			}
		case ActionUpdateStatus:
			targetStatus := *act.Status
			targetDecoded, err := work.DecodeWorkloadStatus(targetStatus)
			if err != nil {
				return err
			}
			_, err = client.CheckThenUpdateStatus(ctx, tenantName, act.Object, &wlDoc, func(latest lkal.Record) (lkal.Record, bool, error) {
				cur, err := DecodeWorkloadItem(latest)
				if err != nil {
					return lkal.Record{}, false, err
				}
				if cur.Generation != wlItem.Generation {
					// Spec changed underneath us; let the next reconcile recompute status.
					return lkal.Record{}, false, nil
				}
				if cur.HasStatus && workloadStatusMatches(targetDecoded, cur.Status) {
					return lkal.Record{}, false, nil
				}
				return targetStatus, true, nil
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// ExecutePlacementReconcile runs one full scoped reconcile pass for a work.nayutar/unit object,
// executing spec/placement Apply/Prune and status PatchStatus through RoC.
func ExecutePlacementReconcile(ctx context.Context, client *ScopedClient, tenantName, unitName string) error {
	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: unitName}
	uDoc, exists, err := client.Get(ctx, tenantName, uObj)
	if err != nil || !exists {
		return err
	}
	nodeRecs, _, err := client.ListNodes(ctx)
	if err != nil {
		return err
	}
	candidates := make([]work.NodeCandidate, len(nodeRecs))
	for i, r := range nodeRecs {
		candidates[i] = work.NodeCandidateFromRecord(r)
	}

	uItem, err := DecodeUnitItem(uDoc)
	if err != nil {
		return err
	}
	actions, err := ReconcilePlacement(PlacementSnapshot{
		Tenant: tenantName,
		Unit:   uItem,
		Nodes:  candidates,
	})
	if err != nil {
		return err
	}

	currentDoc := uDoc
	var (
		specMutated      bool
		mutatedPlacement *work.Placement
		mutatedStatusOps []patch.Op
	)
	for _, act := range actions {
		switch act.Kind {
		case ActionApply:
			var (
				lastAttemptedPlacement *work.Placement
				lastAttemptedStatusOps []patch.Op
				writeAttempted         bool
			)
			out, err := client.CheckThenApply(ctx, tenantName, uObj, &currentDoc, func(latest *lkal.Record) (lkal.Record, bool, error) {
				if latest == nil {
					return lkal.Record{}, false, nil
				}
				cur, err := DecodeUnitItem(*latest)
				if err != nil {
					return lkal.Record{}, false, err
				}
				recomputed, err := ReconcilePlacement(PlacementSnapshot{Tenant: tenantName, Unit: cur, Nodes: candidates})
				if err != nil {
					return lkal.Record{}, false, err
				}
				var (
					applySpec *lkal.Record
					statusOps []patch.Op
				)
				for _, ra := range recomputed {
					if ra.Kind == ActionApply && ra.Spec != nil && applySpec == nil {
						applySpec = ra.Spec
					}
					if ra.Kind == ActionPatchStatus && len(ra.StatusOps) > 0 {
						statusOps = ra.StatusOps
					}
				}
				if applySpec != nil {
					var targetPlacement *work.Placement
					if pRec, ok := getRecordField(*applySpec, "placement"); ok {
						if p, perr := work.DecodePlacement(pRec); perr == nil {
							targetPlacement = &p
						}
					}
					lastAttemptedPlacement = targetPlacement
					lastAttemptedStatusOps = statusOps
					writeAttempted = true
					return *applySpec, true, nil
				}
				return lkal.Record{}, false, nil
			})
			if err != nil {
				return err
			}
			if out.Applied {
				currentDoc = out.Result.Object
				if decoded, derr := DecodeUnitItem(currentDoc); derr == nil {
					specMutated = true
					mutatedPlacement = decoded.Spec.Placement
					mutatedStatusOps = lastAttemptedStatusOps
				}
			} else if len(out.Object.Fields) > 0 {
				currentDoc = out.Object
				if writeAttempted && out.Attempts > 0 {
					if decoded, derr := DecodeUnitItem(out.Object); derr == nil && placementsEqual(decoded.Spec.Placement, lastAttemptedPlacement) {
						specMutated = true
						mutatedPlacement = decoded.Spec.Placement
						mutatedStatusOps = lastAttemptedStatusOps
					}
				}
			}
		case ActionPrune:
			var (
				lastAttemptedStatusOps []patch.Op
				writeAttempted         bool
			)
			out, err := client.CheckThenPrune(ctx, tenantName, uObj, &currentDoc, func(latest lkal.Record) (lkal.Record, bool, error) {
				cur, err := DecodeUnitItem(latest)
				if err != nil {
					return lkal.Record{}, false, err
				}
				recomputed, err := ReconcilePlacement(PlacementSnapshot{Tenant: tenantName, Unit: cur, Nodes: candidates})
				if err != nil {
					return lkal.Record{}, false, err
				}
				var (
					hasPrune  bool
					statusOps []patch.Op
				)
				for _, ra := range recomputed {
					if ra.Kind == ActionPrune {
						hasPrune = true
					}
					if ra.Kind == ActionPatchStatus && len(ra.StatusOps) > 0 {
						statusOps = ra.StatusOps
					}
				}
				if hasPrune {
					lastAttemptedStatusOps = statusOps
					writeAttempted = true
					return lkal.Record{}, true, nil
				}
				return lkal.Record{}, false, nil
			})
			if err != nil {
				return err
			}
			if out.Applied {
				currentDoc = out.Result.Object
				specMutated = true
				mutatedPlacement = nil
				mutatedStatusOps = lastAttemptedStatusOps
			} else if len(out.Object.Fields) > 0 {
				currentDoc = out.Object
				if writeAttempted && out.Attempts > 0 {
					if decoded, derr := DecodeUnitItem(out.Object); derr == nil && decoded.Spec.Placement == nil {
						specMutated = true
						mutatedPlacement = nil
						mutatedStatusOps = lastAttemptedStatusOps
					}
				}
			}
		case ActionPatchStatus:
			out, err := client.CheckThenPatchStatus(ctx, tenantName, uObj, &currentDoc, func(latest lkal.Record) ([]patch.Op, bool, error) {
				cur, err := DecodeUnitItem(latest)
				if err != nil {
					return nil, false, err
				}
				if specMutated && placementsEqual(cur.Spec.Placement, mutatedPlacement) {
					ops := filterPendingStatusOps(cur.Status.Conditions, mutatedStatusOps)
					return ops, len(ops) > 0, nil
				}
				recomputed, err := ReconcilePlacement(PlacementSnapshot{Tenant: tenantName, Unit: cur, Nodes: candidates})
				if err != nil {
					return nil, false, err
				}
				for _, ra := range recomputed {
					if ra.Kind == ActionPatchStatus && len(ra.StatusOps) > 0 {
						return ra.StatusOps, true, nil
					}
				}
				return nil, false, nil
			})
			if err != nil {
				return err
			}
			if out.Updated {
				currentDoc = out.Object
			}
		}
	}
	return nil
}

func placementsEqual(a, b *work.Placement) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Node == b.Node && a.Epoch == b.Epoch
}

func filterPendingStatusOps(conds map[string]work.Condition, ops []patch.Op) []patch.Op {
	if len(ops) == 0 {
		return nil
	}
	var out []patch.Op
	for _, op := range ops {
		if condName, ok := strings.CutPrefix(op.Path, "status/condition/"); ok && op.Kind == patch.OpSet {
			if want, ok := decodeConditionRecord(op.Value); ok && conditionMatches(conds, condName, want) {
				continue
			}
		}
		out = append(out, op)
	}
	return out
}

func decodeConditionRecord(v lkal.Value) (work.Condition, bool) {
	rec, ok := v.(lkal.Record)
	if !ok {
		return work.Condition{}, false
	}
	var (
		cond      work.Condition
		hasState  bool
		hasReason bool
	)
	for _, f := range rec.Fields {
		switch f.Key {
		case "state":
			if e, ok := f.Value.(lkal.Enum); ok {
				cond.State = string(e)
				hasState = true
			}
		case "reason":
			if s, ok := f.Value.(lkal.String); ok {
				cond.Reason = string(s)
				hasReason = true
			}
		}
	}
	return cond, hasState && hasReason
}
