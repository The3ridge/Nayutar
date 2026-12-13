package controller

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/liveness"
	"github.com/Kaikei-e/Nayutar/core/nodehealth"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/tenant"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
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

// ErrUncompletedDocument is returned fail-closed when a decoded workload or parent-owned unit
// template omits a schema-defaulted field required to be materialized at write time.
var ErrUncompletedDocument = errors.New("controller: uncompleted document missing schema default")

// CheckUnitTemplateCompleted verifies that all schema-defaulted fields of def "unit-template"
// (runtimeClass, restart, stopGraceMs, backoffBaseMs, backoffMaxMs, backoffResetMs,
// containers/*/envRefs/*/optional, containers/*/mounts/*/type, containers/*/ports/*/protocol,
// containers/*/projectedMounts/*/defaultMode, devices/*/count) are materialized in t.
func CheckUnitTemplateCompleted(t work.UnitTemplate) error {
	if t.RuntimeClass == "" {
		return fmt.Errorf("%w: missing runtimeClass", ErrUncompletedDocument)
	}
	if t.Restart == "" {
		return fmt.Errorf("%w: missing restart", ErrUncompletedDocument)
	}
	if t.StopGraceMs == nil {
		return fmt.Errorf("%w: missing stopGraceMs", ErrUncompletedDocument)
	}
	if t.BackoffBaseMs == nil {
		return fmt.Errorf("%w: missing backoffBaseMs", ErrUncompletedDocument)
	}
	if t.BackoffMaxMs == nil {
		return fmt.Errorf("%w: missing backoffMaxMs", ErrUncompletedDocument)
	}
	if t.BackoffResetMs == nil {
		return fmt.Errorf("%w: missing backoffResetMs", ErrUncompletedDocument)
	}
	if hasMissingContainerDefault(t.Containers) {
		return firstMissingContainerDefault(t.Containers)
	}
	for _, df := range t.Devices.Fields {
		reqRec, ok := df.Value.(lkal.Record)
		if !ok {
			return fmt.Errorf("%w: devices/%s is not a record", ErrUncompletedDocument, df.Key)
		}
		hasCount := false
		for _, rf := range reqRec.Fields {
			if rf.Key == "count" {
				_, hasCount = rf.Value.(lkal.Int)
			}
		}
		if !hasCount {
			return fmt.Errorf("%w: missing devices/%s/count", ErrUncompletedDocument, df.Key)
		}
	}
	return nil
}

func hasMissingContainerDefault(containers map[string]work.ContainerSpec) bool {
	for _, c := range containers {
		for _, er := range c.EnvRefs {
			if er.Optional == nil {
				return true
			}
		}
		for _, m := range c.Mounts {
			if m.Type == "" {
				return true
			}
		}
		for _, p := range c.Ports {
			if p.Protocol == "" {
				return true
			}
		}
		for _, pm := range c.ProjectedMounts {
			if pm.DefaultMode == "" {
				return true
			}
		}
	}
	return false
}

func firstMissingContainerDefault(containers map[string]work.ContainerSpec) error {
	for _, cName := range slices.Sorted(maps.Keys(containers)) {
		c := containers[cName]
		for _, erName := range slices.Sorted(maps.Keys(c.EnvRefs)) {
			if c.EnvRefs[erName].Optional == nil {
				return fmt.Errorf("%w: missing containers/%s/envRefs/%s/optional", ErrUncompletedDocument, cName, erName)
			}
		}
		for _, mName := range slices.Sorted(maps.Keys(c.Mounts)) {
			if c.Mounts[mName].Type == "" {
				return fmt.Errorf("%w: missing containers/%s/mounts/%s/type", ErrUncompletedDocument, cName, mName)
			}
		}
		for _, pName := range slices.Sorted(maps.Keys(c.Ports)) {
			if c.Ports[pName].Protocol == "" {
				return fmt.Errorf("%w: missing containers/%s/ports/%s/protocol", ErrUncompletedDocument, cName, pName)
			}
		}
		for _, pmName := range slices.Sorted(maps.Keys(c.ProjectedMounts)) {
			if c.ProjectedMounts[pmName].DefaultMode == "" {
				return fmt.Errorf("%w: missing containers/%s/projectedMounts/%s/defaultMode", ErrUncompletedDocument, cName, pmName)
			}
		}
	}
	return nil
}

func checkWorkloadSnapshotCompleted(wl *WorkloadItem, units []UnitItem) error {
	if wl == nil {
		return nil
	}
	if err := CheckUnitTemplateCompleted(wl.Spec.Template); err != nil {
		return fmt.Errorf("workload %s: %w", wl.Name, err)
	}
	for _, u := range CollectOwnedUnits(wl.Name, units) {
		if u.Spec.OwnerUID != wl.UID {
			continue
		}
		if err := CheckUnitTemplateCompleted(u.Spec.UnitTemplate()); err != nil {
			return fmt.Errorf("unit %s: %w", u.Name, err)
		}
	}
	return nil
}

func ownershipCodeErrorClass(code ownership.Code) (ErrorClass, bool) {
	switch code {
	case ownership.CodeOwnershipConflict,
		ownership.CodeStructureConflict,
		ownership.CodeExternalDrift,
		ownership.CodeMigrationRequired,
		ownership.CodeUnownedValueConflict:
		return ErrorClassOwnershipConflict, true
	case ownership.CodePolicyDenied:
		return ErrorClassPolicyDenied, true
	case ownership.CodeInvalidInput, ownership.CodeEmptyRecordNotSupported:
		return ErrorClassInvalidInput, true
	default:
		return ErrorClassOtherFatal, false
	}
}

func classifyErrorClass(err error) ErrorClass {
	if err == nil || errors.Is(err, leader.ErrStaleTerm) {
		return ErrorClassOtherFatal
	}
	if isIndeterminateOutcome(err) {
		return ErrorClassIndeterminate
	}
	if resource.IsTransientCASConflict(err) || wire.IsCasConflict(err) {
		return ErrorClassCASConflict
	}
	if errors.Is(err, ErrOutOfScope) {
		return ErrorClassOutOfScope
	}
	var oe *ownership.Error
	if errors.As(err, &oe) && oe != nil {
		if c, ok := ownershipCodeErrorClass(oe.Code); ok {
			return c
		}
	}
	var we *wire.Error
	if errors.As(err, &we) && we != nil {
		if c, ok := ownershipCodeErrorClass(we.Code); ok {
			return c
		}
		switch we.Kind {
		case wire.KindForbidden, wire.KindUnauthorized:
			return ErrorClassPolicyDenied
		case wire.KindBadRequest, wire.KindUnprocessable, wire.KindObserved,
			wire.KindPathNotFound, wire.KindTooLarge, wire.KindRefKind, wire.KindRefNotFound:
			return ErrorClassInvalidInput
		}
	}
	var re *refs.Error
	if errors.As(err, &re) && re != nil {
		switch re.Kind {
		case refs.ErrDenied:
			return ErrorClassPolicyDenied
		case refs.ErrMalformed, refs.ErrKind, refs.ErrNotFound:
			return ErrorClassInvalidInput
		default:
			return ErrorClassOtherFatal
		}
	}
	var ee *envelope.Error
	if errors.As(err, &ee) && ee != nil {
		switch ee.Kind {
		case envelope.ErrForbidden:
			return ErrorClassPolicyDenied
		case envelope.ErrMalformed, envelope.ErrObserved:
			return ErrorClassInvalidInput
		default:
			return ErrorClassOtherFatal
		}
	}
	var pe *patch.Error
	if errors.As(err, &pe) && pe != nil {
		switch pe.Kind {
		case patch.Forbidden:
			return ErrorClassPolicyDenied
		case patch.Conflict:
			return ErrorClassNonRevisionPatchConflict
		case patch.Malformed, patch.Observed, patch.NotFound:
			return ErrorClassInvalidInput
		default:
			return ErrorClassOtherFatal
		}
	}
	switch {
	case errors.Is(err, ownership.ErrOwnershipConflict),
		errors.Is(err, ownership.ErrStructureConflict),
		errors.Is(err, ownership.ErrExternalDrift),
		errors.Is(err, ownership.ErrMigrationRequired),
		errors.Is(err, ownership.ErrUnownedValueConflict):
		return ErrorClassOwnershipConflict
	case errors.Is(err, ownership.ErrPolicyDenied):
		return ErrorClassPolicyDenied
	case errors.Is(err, ownership.ErrInvalidInput),
		errors.Is(err, ownership.ErrEmptyRecord):
		return ErrorClassInvalidInput
	case errors.Is(err, resource.ErrExists):
		return ErrorClassExists
	case errors.Is(err, tenant.ErrTerminating),
		errors.Is(err, tenant.ErrFenced),
		errors.Is(err, tenant.ErrNotRegistered):
		return ErrorClassTenantLifecycle
	case errors.Is(err, store.ErrTooLarge),
		errors.Is(err, store.ErrInvalidArgument),
		errors.Is(err, keyspace.ErrInvalid),
		errors.Is(err, tenant.ErrInvalidName):
		return ErrorClassInvalidInput
	default:
		return ErrorClassOtherFatal
	}
}

// ClassifyWriteError determines whether err is a transient CAS conflict, an indeterminate
// outcome requiring step-1 re-read and idempotency evaluation (K502), or a fail-closed error.
// Read failures (ErrReadFailed / wire 503 without code) are classified separately via IsReadFailure
// and return DispositionFailClosed here so RoC never retries them in place.
func ClassifyWriteError(err error) RetryDisposition {
	return DecideRetry(classifyErrorClass(err))
}

var joinErrType = reflect.TypeOf(errors.Join(errors.New("")))

// IsReadFailure reports whether err (or any joined branch inside errors.Join) represents a
// pre-transaction or shell-initiated transient read failure: resource.ErrReadFailed or a
// *wire.Error with HTTP 503 and an empty ownership code. A single error chain containing K502
// or any domain / fail-closed sentinel (such as tenant.ErrTerminating, tenant.ErrFenced,
// tenant.ErrNotRegistered, keyspace.ErrInvalid, watchcache.ErrTooOld, ErrNotFound, or 4xx wire
// errors) is excluded so in-process Objects errors match wire status precedence, while
// resource.ErrReadFailed wrapping internal-snapshot store.ErrCompacted or pre-Txn store.ErrTooLarge
// remains a requeueable read failure.
func IsReadFailure(err error) bool {
	if err == nil || errors.Is(err, leader.ErrStaleTerm) {
		return false
	}
	return isReadFailureNode(err)
}

func isReadFailureNode(err error) bool {
	if err == nil {
		return false
	}
	if reflect.TypeOf(err) == joinErrType {
		if uw, ok := err.(interface{ Unwrap() []error }); ok {
			for _, sub := range uw.Unwrap() {
				if isReadFailureNode(sub) {
					return true
				}
			}
			return false
		}
	}
	if uw, ok := err.(interface{ Unwrap() error }); ok {
		if isDirectNonReadFailure(err) {
			return false
		}
		if sub := uw.Unwrap(); sub != nil && containsJoinError(sub) {
			return isReadFailureNode(sub)
		}
	}
	return isSingleChainReadFailure(err)
}

func containsJoinError(err error) bool {
	if err == nil {
		return false
	}
	if reflect.TypeOf(err) == joinErrType {
		return true
	}
	if uw, ok := err.(interface{ Unwrap() error }); ok {
		return containsJoinError(uw.Unwrap())
	}
	return false
}

func isDirectNonReadFailure(err error) bool {
	switch e := err.(type) {
	case *ownership.Error, *envelope.Error, *patch.Error, *refs.Error:
		return true
	case *wire.Error:
		return e != nil && (e.Status != http.StatusServiceUnavailable || e.Code != "")
	}
	return false
}

func hasReadFailureExclusion(err error) bool {
	if isIndeterminateOutcome(err) ||
		errors.Is(err, leader.ErrStaleTerm) ||
		errors.Is(err, ErrConflictBudgetExhausted) ||
		errors.Is(err, ErrUncompletedDocument) ||
		errors.Is(err, ErrOutOfScope) ||
		errors.Is(err, resource.ErrNotFound) ||
		errors.Is(err, store.ErrNotFound) ||
		errors.Is(err, wire.ErrNotFound) ||
		errors.Is(err, resource.ErrExists) ||
		errors.Is(err, resource.ErrCorrupt) ||
		errors.Is(err, liveness.ErrCorruptRecord) ||
		errors.Is(err, nodehealth.ErrCorruptRecord) ||
		errors.Is(err, tenant.ErrCorruptRecord) ||
		errors.Is(err, tenant.ErrNotRegistered) ||
		errors.Is(err, tenant.ErrInvalidName) ||
		errors.Is(err, tenant.ErrTerminating) ||
		errors.Is(err, tenant.ErrFenced) ||
		errors.Is(err, keyspace.ErrInvalid) ||
		errors.Is(err, watchcache.ErrTooOld) ||
		errors.Is(err, wire.ErrGone) {
		return true
	}
	return anyError(err, func(e error) bool {
		switch x := e.(type) {
		case *wire.Error:
			return x != nil && (x.Status != http.StatusServiceUnavailable || x.Code != "")
		case *envelope.Error, *ownership.Error, *patch.Error, *refs.Error:
			return true
		default:
			return false
		}
	})
}

func isSingleChainReadFailure(err error) bool {
	if hasReadFailureExclusion(err) {
		return false
	}
	if errors.Is(err, resource.ErrReadFailed) {
		return true
	}
	return anyError(err, func(e error) bool {
		we, ok := e.(*wire.Error) //nolint:errorlint // tree-walk inspects every wrapped *wire.Error
		return ok && we != nil && we.Status == http.StatusServiceUnavailable && we.Code == ""
	})
}

// ShouldRequeueError reports whether err (or any element inside an errors.Join error)
// requires Runner requeue with backoff: CAS conflict budget exhaustion, indeterminate
// write outcome (K502), or a read failure. Fail-closed errors return false.
func ShouldRequeueError(err error) bool {
	if err == nil || errors.Is(err, leader.ErrStaleTerm) {
		return false
	}
	return errors.Is(err, ErrConflictBudgetExhausted) ||
		isIndeterminateOutcome(err) ||
		IsReadFailure(err)
}

func isIndeterminateOutcome(err error) bool {
	if errors.Is(err, ownership.ErrIndeterminateOutcome) {
		return true
	}
	return anyError(err, func(e error) bool {
		if oe, ok := e.(*ownership.Error); ok && oe != nil && oe.Code == ownership.CodeIndeterminateOutcome { //nolint:errorlint // tree-walk inspects every joined *ownership.Error
			return true
		}
		if we, ok := e.(*wire.Error); ok && we != nil && we.Code == ownership.CodeIndeterminateOutcome { //nolint:errorlint // tree-walk inspects every joined *wire.Error
			return true
		}
		return false
	})
}

func anyError(err error, pred func(error) bool) bool {
	if err == nil {
		return false
	}
	if pred(err) {
		return true
	}
	switch x := err.(type) {
	case interface{ Unwrap() error }:
		return anyError(x.Unwrap(), pred)
	case interface{ Unwrap() []error }:
		for _, sub := range x.Unwrap() {
			if anyError(sub, pred) {
				return true
			}
		}
	}
	return false
}

func wrapReadFailure(callerPinned bool, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, resource.ErrReadFailed) {
		return err
	}
	if hasReadFailureExclusion(err) ||
		errors.Is(err, store.ErrInvalidArgument) ||
		(callerPinned && (errors.Is(err, store.ErrCompacted) || errors.Is(err, store.ErrFutureRev))) {
		return err
	}
	return fmt.Errorf("%w: %w", resource.ErrReadFailed, err)
}

func ownershipCodeReasonToken(code ownership.Code) string {
	switch code {
	case ownership.CodeOwnershipConflict:
		return "OwnershipConflict"
	case ownership.CodeStructureConflict:
		return "StructureConflict"
	case ownership.CodeExternalDrift:
		return "ExternalDrift"
	case ownership.CodeMigrationRequired:
		return "MigrationRequired"
	case ownership.CodeUnownedValueConflict:
		return "UnownedValueConflict"
	case ownership.CodePolicyDenied:
		return "PolicyDenied"
	case ownership.CodeInvalidInput, ownership.CodeEmptyRecordNotSupported:
		return "InvalidInput"
	default:
		return ""
	}
}

func failureReasonToken(err error) string {
	if err == nil || ShouldRequeueError(err) || errors.Is(err, leader.ErrStaleTerm) {
		return ""
	}
	if errors.Is(err, ErrOutOfScope) {
		return "OutOfScope"
	}
	var oe *ownership.Error
	if errors.As(err, &oe) {
		if tok := ownershipCodeReasonToken(oe.Code); tok != "" {
			return tok
		}
	}
	var we *wire.Error
	if errors.As(err, &we) {
		if tok := ownershipCodeReasonToken(we.Code); tok != "" {
			return tok
		}
		switch we.Kind {
		case wire.KindForbidden, wire.KindUnauthorized:
			return "PolicyDenied"
		case wire.KindRefKind:
			return "RefKindDenied"
		case wire.KindRefNotFound:
			return "RefNotFound"
		case wire.KindBadRequest, wire.KindUnprocessable, wire.KindObserved, wire.KindPathNotFound, wire.KindTooLarge:
			return "InvalidInput"
		case wire.KindConflict:
			return "Conflict"
		case wire.KindNotFound:
			return "NotFound"
		default:
			return "ReconcileFailed"
		}
	}
	var re *refs.Error
	if errors.As(err, &re) {
		switch re.Kind {
		case refs.ErrDenied:
			return "PolicyDenied"
		case refs.ErrKind:
			return "RefKindDenied"
		case refs.ErrNotFound:
			return "RefNotFound"
		default:
			return "InvalidInput"
		}
	}
	var ee *envelope.Error
	if errors.As(err, &ee) {
		switch ee.Kind {
		case envelope.ErrForbidden:
			return "PolicyDenied"
		case envelope.ErrConflict:
			return "Conflict"
		default:
			return "InvalidInput"
		}
	}
	var pe *patch.Error
	if errors.As(err, &pe) {
		switch pe.Kind {
		case patch.Forbidden:
			return "PolicyDenied"
		case patch.Conflict:
			return "PatchConflict"
		default:
			return "InvalidInput"
		}
	}
	switch {
	case errors.Is(err, resource.ErrExists):
		return "AlreadyExists"
	case errors.Is(err, resource.ErrNotFound), errors.Is(err, store.ErrNotFound):
		return "NotFound"
	case errors.Is(err, tenant.ErrTerminating):
		return "TenantTerminating"
	case errors.Is(err, tenant.ErrFenced):
		return "TenantFenced"
	case errors.Is(err, store.ErrTooLarge), errors.Is(err, store.ErrInvalidArgument):
		return "InvalidInput"
	default:
		return "ReconcileFailed"
	}
}

// Backend abstracts the underlying store/API operations executed after InScope passes.
type Backend interface {
	Get(ctx context.Context, tenantName string, obj keyspace.Object) (lkal.Record, bool, error)
	GetLinearizable(ctx context.Context, tenantName string, obj keyspace.Object, minRev store.Rev) (lkal.Record, bool, store.Rev, error)
	List(ctx context.Context, tenantName, group, kind string, opts resource.ListOptions) (resource.ListResult, error)
	HasBackRef(ctx context.Context, tenantName string, target, source keyspace.Object) (bool, error)
	ListNodes(ctx context.Context) ([]liveness.Record, store.Rev, error)
	ListNodeHealth(ctx context.Context, atRev store.Rev) ([]nodehealth.Record, error)
	Apply(ctx context.Context, tenantName string, principal identity.Principal, declaration lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error)
	Prune(ctx context.Context, tenantName string, principal identity.Principal, declaration lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error)
	ApplyExact(ctx context.Context, tenantName string, principal identity.Principal, declaration lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error)
	Delete(ctx context.Context, tenantName string, obj keyspace.Object, rev int64) error
	UpdateStatus(ctx context.Context, tenantName string, candidate lkal.Record) (lkal.Record, error)
	PatchStatus(ctx context.Context, tenantName string, obj keyspace.Object, ops []patch.Op) (lkal.Record, error)
}

// TenantObjects binds one tenant's *resource.Objects handle and its tenant.Store for back-ref lookup.
type TenantObjects struct {
	Objects *resource.Objects
	Store   tenant.Store
}

// ObjectsBackend adapts in-process *resource.Objects handles and optional node/health registries to Backend.
type ObjectsBackend struct {
	tenants map[string]TenantObjects
	nodes   *liveness.Registry
	health  *nodehealth.Registry
}

// NewObjectsBackend builds an ObjectsBackend serving the given per-tenant handles and optional node/health registries.
func NewObjectsBackend(tenants map[string]TenantObjects, nodes *liveness.Registry, health *nodehealth.Registry) *ObjectsBackend {
	cp := make(map[string]TenantObjects, len(tenants))
	for k, v := range tenants {
		cp[k] = v
	}
	return &ObjectsBackend{tenants: cp, nodes: nodes, health: health}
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

func (b *ObjectsBackend) GetLinearizable(ctx context.Context, tenantName string, obj keyspace.Object, minRev store.Rev) (lkal.Record, bool, store.Rev, error) {
	h, err := b.tenantHandle(tenantName)
	if err != nil {
		return lkal.Record{}, false, 0, err
	}
	doc, rev, err := h.Objects.GetWithRev(ctx, obj)
	if err != nil {
		if errors.Is(err, resource.ErrNotFound) {
			if minRev > 0 && rev < minRev {
				return lkal.Record{}, false, 0, fmt.Errorf("%w: linearizable get %s/%s/%s returned rev %d < minRev %d", resource.ErrReadFailed, obj.Group, obj.Kind, obj.Name, rev, minRev)
			}
			return lkal.Record{}, false, rev, nil
		}
		return lkal.Record{}, false, 0, err
	}
	if minRev > 0 && rev < minRev {
		return lkal.Record{}, false, 0, fmt.Errorf("%w: linearizable get %s/%s/%s returned rev %d < minRev %d", resource.ErrReadFailed, obj.Group, obj.Kind, obj.Name, rev, minRev)
	}
	return doc, true, rev, nil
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

func (b *ObjectsBackend) ListNodeHealth(ctx context.Context, atRev store.Rev) ([]nodehealth.Record, error) {
	if b.health == nil {
		return nil, errors.New("controller: node health registry unavailable")
	}
	return b.health.ListAt(ctx, atRev)
}

func (b *ObjectsBackend) Apply(ctx context.Context, tenantName string, principal identity.Principal, declaration lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	h, err := b.tenantHandle(tenantName)
	if err != nil {
		return resource.ApplyResult{}, err
	}
	return h.Objects.Apply(ctx, principal, declaration, opts)
}

func (b *ObjectsBackend) Prune(ctx context.Context, tenantName string, principal identity.Principal, declaration lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	h, err := b.tenantHandle(tenantName)
	if err != nil {
		return resource.ApplyResult{}, err
	}
	return h.Objects.Prune(ctx, principal, declaration, opts)
}

func (b *ObjectsBackend) ApplyExact(ctx context.Context, tenantName string, principal identity.Principal, declaration lkal.Record, opts resource.ApplyOptions) (resource.ApplyResult, error) {
	h, err := b.tenantHandle(tenantName)
	if err != nil {
		return resource.ApplyResult{}, err
	}
	return h.Objects.ApplyExact(ctx, principal, declaration, opts)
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
	Principal           identity.Principal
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
	principal        identity.Principal
	backend          Backend
	clock            sim.Clock
	randMu           sync.Mutex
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
		scope:            cfg.Scope.Clone(),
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

// Scope returns a deep copy of the controller's immutable scope descriptor.
func (c *ScopedClient) Scope() ControllerScope { return c.scope.Clone() }

func (c *ScopedClient) randInt64N(n int64) int64 {
	c.randMu.Lock()
	defer c.randMu.Unlock()
	return c.rand.Int64N(n)
}

func (c *ScopedClient) randUint64() uint64 {
	c.randMu.Lock()
	defer c.randMu.Unlock()
	return c.rand.Uint64()
}

// ScopeViolations returns the total number of requests rejected by InScope.
func (c *ScopedClient) ScopeViolations() int64 { return c.scopeViolations.Load() }

func (c *ScopedClient) recordScopeViolation(req Request, err error) error {
	c.scopeViolations.Add(1)
	if c.onScopeViolation != nil {
		c.onScopeViolation(req, err)
	}
	return err
}

func (c *ScopedClient) checkScope(req Request) error {
	if err := InScope(c.scope, req); err != nil {
		return c.recordScopeViolation(req, err)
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
	doc, exists, err := c.backend.Get(ctx, tenantName, obj)
	if err != nil {
		return lkal.Record{}, false, wrapReadFailure(false, err)
	}
	return doc, exists, nil
}

// GetLinearizable reads a primary object linearizably at a store revision >= minRev after checking InScope.
func (c *ScopedClient) GetLinearizable(ctx context.Context, tenantName string, obj keyspace.Object, minRev store.Rev) (lkal.Record, bool, store.Rev, error) {
	if err := c.checkScope(Request{
		Tenant:   tenantName,
		Object:   obj,
		Entrance: EntranceNone,
		Verb:     VerbGet,
	}); err != nil {
		return lkal.Record{}, false, 0, err
	}
	doc, exists, rev, err := c.backend.GetLinearizable(ctx, tenantName, obj, minRev)
	if err != nil {
		return lkal.Record{}, false, 0, wrapReadFailure(false, err)
	}
	if minRev > 0 && rev < minRev {
		return lkal.Record{}, false, 0, fmt.Errorf("%w: linearizable get %s/%s/%s returned rev %d < minRev %d", resource.ErrReadFailed, obj.Group, obj.Kind, obj.Name, rev, minRev)
	}
	return doc, exists, rev, nil
}

// GetReferenced reads a non-primary intra-tenant object only after verifying BOTH the
// /t/<tenant>/ref/... back-reference index AND the primary source object's spec Ref fields.
func (c *ScopedClient) GetReferenced(ctx context.Context, tenantName string, target, source keyspace.Object) (lkal.Record, bool, error) {
	targetReq := Request{
		Tenant:   tenantName,
		Object:   target,
		Entrance: EntranceNone,
		Verb:     VerbGet,
	}
	if err := checkRefReadPreflight(c.scope, targetReq, source); err != nil {
		return lkal.Record{}, false, c.recordScopeViolation(targetReq, err)
	}
	srcDoc, exists, err := c.Get(ctx, tenantName, source)
	if err != nil {
		return lkal.Record{}, false, err
	}
	if !exists {
		return lkal.Record{}, false, c.recordScopeViolation(targetReq, fmt.Errorf("%w: reference source %v does not exist", ErrOutOfScope, source))
	}
	// Verify source envelope identity and spec Ref before querying the back-reference index.
	if err := c.checkScope(Request{
		Tenant:   tenantName,
		Object:   target,
		Entrance: EntranceNone,
		Verb:     VerbGet,
		RefProof: &RefProof{
			Source:         source,
			BackRefPresent: true,
			SourceDoc:      srcDoc,
		},
	}); err != nil {
		return lkal.Record{}, false, err
	}
	hasBR, err := c.backend.HasBackRef(ctx, tenantName, target, source)
	if err != nil {
		return lkal.Record{}, false, wrapReadFailure(false, err)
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
	doc, found, err := c.backend.Get(ctx, tenantName, target)
	if err != nil {
		return lkal.Record{}, false, wrapReadFailure(false, err)
	}
	return doc, found, nil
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
	res, err := c.backend.List(ctx, tenantName, group, kind, opts)
	if err != nil {
		return resource.ListResult{}, wrapReadFailure(opts.AtRev > 0, err)
	}
	return res, nil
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
	recs, rev, err := c.backend.ListNodes(ctx)
	if err != nil {
		return nil, 0, wrapReadFailure(false, err)
	}
	return recs, rev, nil
}

// ListNodeHealth reads /sys/node-health/* records at atRev after checking read-only SysNodeHealth scope.
func (c *ScopedClient) ListNodeHealth(ctx context.Context, atRev store.Rev) ([]nodehealth.Record, error) {
	if err := c.checkScope(Request{
		SysResource: SysNodeHealth,
		Entrance:    EntranceNone,
		Verb:        VerbList,
	}); err != nil {
		return nil, err
	}
	recs, err := c.backend.ListNodeHealth(ctx, atRev)
	if err != nil {
		return nil, wrapReadFailure(false, err)
	}
	return recs, nil
}

// ApplyOutcome reports the result of a CheckThenApply, CheckThenPrune, or CheckThenApplyExact transaction.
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

// CheckThenApply executes the RoC transaction for EntranceSpec Apply:
//   - Absent object: omits meta/revision and sets ApplyOptions{CreateOnly: true}.
//   - Existing object: attaches meta/revision = latest.ModRev with ApplyOptions{ExpectedOwnerRev: 0, Expect: ""}.
//   - Retries ONLY on transient CAS conflict (with jittered backoff) or K502 re-read idempotency.
func (c *ScopedClient) CheckThenApply(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	compute func(latest *lkal.Record) (spec lkal.Record, apply bool, err error),
) (ApplyOutcome, error) {
	return c.checkThenApply(ctx, tenantName, obj, initial, func(_ int, latest *lkal.Record) (lkal.Record, bool, error) {
		return compute(latest)
	})
}

func existingEnvelopeRevision(obj keyspace.Object, doc lkal.Record) (int64, error) {
	rev := EnvelopeRevision(doc)
	if rev <= 0 {
		return 0, fmt.Errorf("%w: existing object %s/%s/%s missing positive meta/revision (got %d)", resource.ErrCorrupt, obj.Group, obj.Kind, obj.Name, rev)
	}
	return rev, nil
}

func existingEnvelopeUID(obj keyspace.Object, doc lkal.Record) (string, error) {
	uid := EnvelopeUID(doc)
	if uid == "" {
		return "", fmt.Errorf("%w: existing object %s/%s/%s missing meta/uid", resource.ErrCorrupt, obj.Group, obj.Kind, obj.Name)
	}
	return uid, nil
}

// wrapPostIndeterminateError preserves an unresolved K502 only when the subsequent re-read fails
// transiently or the caller's context ends before re-evaluation completes (ADR 0051 D3/D4).
func wrapPostIndeterminateError(pending, err error) error {
	if pending != nil && (IsReadFailure(err) || (!hasReadFailureExclusion(err) && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)))) {
		return fmt.Errorf("%w: %w", pending, err)
	}
	return err
}

func (c *ScopedClient) checkThenApply(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	compute func(attempt int, latest *lkal.Record) (spec lkal.Record, apply bool, err error),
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
				return ApplyOutcome{Attempts: attempt}, wrapPostIndeterminateError(pendingIndeterminate, err)
			}
			if exists {
				latest = &doc
			}
		}

		spec, ok, err := compute(attempt, latest)
		if err != nil {
			return ApplyOutcome{Attempts: attempt}, wrapPostIndeterminateError(pendingIndeterminate, err)
		}
		pendingIndeterminate = nil
		if !ok {
			var objRec lkal.Record
			if latest != nil {
				objRec = *latest
			}
			return ApplyOutcome{Object: objRec, Applied: false, Attempts: attempt}, nil
		}

		var (
			rev  int64
			opts resource.ApplyOptions
		)
		if latest != nil {
			var revErr error
			rev, revErr = existingEnvelopeRevision(obj, *latest)
			if revErr != nil {
				return ApplyOutcome{Attempts: attempt}, revErr
			}
		} else {
			opts.CreateOnly = true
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

		res, err := c.backend.Apply(ctx, tenantName, c.principal, decl, opts)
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

// CheckThenPrune executes the RoC transaction for EntranceSpec Prune.
func (c *ScopedClient) CheckThenPrune(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	compute func(latest lkal.Record) (spec lkal.Record, prune bool, err error),
) (ApplyOutcome, error) {
	return c.checkThenPrune(ctx, tenantName, obj, initial, func(_ int, latest lkal.Record) (lkal.Record, bool, error) {
		return compute(latest)
	})
}

func (c *ScopedClient) checkThenPrune(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	compute func(attempt int, latest lkal.Record) (spec lkal.Record, prune bool, err error),
) (ApplyOutcome, error) {
	var pendingIndeterminate error
	for attempt := 0; ; attempt++ {
		var latest lkal.Record
		if attempt == 0 && initial != nil {
			latest = *initial
		} else {
			doc, exists, err := c.Get(ctx, tenantName, obj)
			if err != nil {
				return ApplyOutcome{Attempts: attempt}, wrapPostIndeterminateError(pendingIndeterminate, err)
			}
			if !exists {
				return ApplyOutcome{Applied: false, Attempts: attempt}, nil
			}
			latest = doc
		}

		spec, ok, err := compute(attempt, latest)
		if err != nil {
			return ApplyOutcome{Attempts: attempt}, wrapPostIndeterminateError(pendingIndeterminate, err)
		}
		pendingIndeterminate = nil
		if !ok {
			return ApplyOutcome{Object: latest, Applied: false, Attempts: attempt}, nil
		}

		rev, revErr := existingEnvelopeRevision(obj, latest)
		if revErr != nil {
			return ApplyOutcome{Attempts: attempt}, revErr
		}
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

// CheckThenApplyExact executes the RoC transaction for EntranceSpec ApplyExact on an existing object,
// attaching meta/revision = latest.ModRev with ApplyOptions{ExpectedOwnerRev: 0, Expect: ""}.
func (c *ScopedClient) CheckThenApplyExact(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	compute func(latest lkal.Record) (spec lkal.Record, apply bool, err error),
) (ApplyOutcome, error) {
	return c.checkThenApplyExact(ctx, tenantName, obj, initial, func(_ int, latest lkal.Record) (lkal.Record, bool, error) {
		return compute(latest)
	})
}

func (c *ScopedClient) checkThenApplyExact(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	compute func(attempt int, latest lkal.Record) (spec lkal.Record, apply bool, err error),
) (ApplyOutcome, error) {
	var pendingIndeterminate error
	for attempt := 0; ; attempt++ {
		var latest lkal.Record
		if attempt == 0 && initial != nil {
			latest = *initial
		} else {
			doc, exists, err := c.Get(ctx, tenantName, obj)
			if err != nil {
				return ApplyOutcome{Attempts: attempt}, wrapPostIndeterminateError(pendingIndeterminate, err)
			}
			if !exists {
				return ApplyOutcome{Applied: false, Attempts: attempt}, nil
			}
			latest = doc
		}

		spec, ok, err := compute(attempt, latest)
		if err != nil {
			return ApplyOutcome{Attempts: attempt}, wrapPostIndeterminateError(pendingIndeterminate, err)
		}
		pendingIndeterminate = nil
		if !ok {
			return ApplyOutcome{Object: latest, Applied: false, Attempts: attempt}, nil
		}

		rev, revErr := existingEnvelopeRevision(obj, latest)
		if revErr != nil {
			return ApplyOutcome{Attempts: attempt}, revErr
		}
		decl := BuildSpecEnvelope(obj, rev, spec)
		if err := c.checkScope(Request{
			Tenant:      tenantName,
			Object:      obj,
			Entrance:    EntranceSpec,
			Verb:        VerbApplyExact,
			Declaration: &decl,
		}); err != nil {
			return ApplyOutcome{Attempts: attempt}, err
		}

		res, err := c.backend.ApplyExact(ctx, tenantName, c.principal, decl, resource.ApplyOptions{})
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

// CheckThenUpdateStatus executes the RoC transaction for EntranceStatus UpdateStatus.
func (c *ScopedClient) CheckThenUpdateStatus(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	compute func(latest lkal.Record) (status lkal.Record, update bool, err error),
) (StatusOutcome, error) {
	return c.checkThenUpdateStatus(ctx, tenantName, obj, initial, func(_ int, latest lkal.Record) (lkal.Record, bool, error) {
		return compute(latest)
	})
}

func (c *ScopedClient) checkThenUpdateStatus(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	compute func(attempt int, latest lkal.Record) (status lkal.Record, update bool, err error),
) (StatusOutcome, error) {
	var pendingIndeterminate error
	for attempt := 0; ; attempt++ {
		var latest lkal.Record
		if attempt == 0 && initial != nil {
			latest = *initial
		} else {
			doc, exists, err := c.Get(ctx, tenantName, obj)
			if err != nil {
				return StatusOutcome{Attempts: attempt}, wrapPostIndeterminateError(pendingIndeterminate, err)
			}
			if !exists {
				return StatusOutcome{Updated: false, Attempts: attempt}, nil
			}
			latest = doc
		}

		statusRec, ok, err := compute(attempt, latest)
		if err != nil {
			return StatusOutcome{Attempts: attempt}, wrapPostIndeterminateError(pendingIndeterminate, err)
		}
		pendingIndeterminate = nil
		if !ok {
			return StatusOutcome{Object: latest, Updated: false, Attempts: attempt}, nil
		}

		rev, revErr := existingEnvelopeRevision(obj, latest)
		if revErr != nil {
			return StatusOutcome{Attempts: attempt}, revErr
		}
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

// CheckThenPatchStatus executes the RoC transaction for EntranceStatus PatchStatus,
// prepending patch.Op{Kind: patch.OpTest, Path: "meta/revision", Value: lkal.Int(latestRev)}.
func (c *ScopedClient) CheckThenPatchStatus(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	compute func(latest lkal.Record) (ops []patch.Op, update bool, err error),
) (StatusOutcome, error) {
	return c.checkThenPatchStatus(ctx, tenantName, obj, initial, func(_ int, latest lkal.Record) ([]patch.Op, bool, error) {
		return compute(latest)
	})
}

func (c *ScopedClient) checkThenPatchStatus(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	compute func(attempt int, latest lkal.Record) (ops []patch.Op, update bool, err error),
) (StatusOutcome, error) {
	var pendingIndeterminate error
	for attempt := 0; ; attempt++ {
		var latest lkal.Record
		if attempt == 0 && initial != nil {
			latest = *initial
		} else {
			doc, exists, err := c.Get(ctx, tenantName, obj)
			if err != nil {
				return StatusOutcome{Attempts: attempt}, wrapPostIndeterminateError(pendingIndeterminate, err)
			}
			if !exists {
				return StatusOutcome{Updated: false, Attempts: attempt}, nil
			}
			latest = doc
		}

		ops, ok, err := compute(attempt, latest)
		if err != nil {
			return StatusOutcome{Attempts: attempt}, wrapPostIndeterminateError(pendingIndeterminate, err)
		}
		pendingIndeterminate = nil
		if !ok || len(ops) == 0 {
			return StatusOutcome{Object: latest, Updated: false, Attempts: attempt}, nil
		}

		statusPaths, testPaths := extractPatchOpPaths(ops)
		if err := c.checkScope(Request{
			Tenant:      tenantName,
			Object:      obj,
			Entrance:    EntranceStatus,
			Verb:        VerbPatchStatus,
			StatusPaths: statusPaths,
			TestPaths:   testPaths,
		}); err != nil {
			return StatusOutcome{Attempts: attempt}, err
		}

		rev, revErr := existingEnvelopeRevision(obj, latest)
		if revErr != nil {
			return StatusOutcome{Attempts: attempt}, revErr
		}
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

type deleteOutcome struct {
	deleted bool
	absent  bool
	object  lkal.Record
}

// CheckThenDelete conditionally deletes obj with CAS revision guard and meta/uid pinning,
// retrying only on transient CAS conflicts or K502 indeterminate outcomes.
func (c *ScopedClient) CheckThenDelete(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	shouldDelete func(latest lkal.Record) (bool, error),
) (bool, error) {
	out, err := c.checkThenDelete(ctx, tenantName, obj, initial, "", false, func(_ int, latest lkal.Record) (bool, error) {
		return shouldDelete(latest)
	})
	return out.deleted, err
}

func (c *ScopedClient) checkThenDelete(
	ctx context.Context,
	tenantName string,
	obj keyspace.Object,
	initial *lkal.Record,
	expectedUID string,
	requireExpectedUID bool,
	shouldDelete func(attempt int, latest lkal.Record) (bool, error),
) (deleteOutcome, error) {
	if requireExpectedUID && expectedUID == "" {
		return deleteOutcome{}, fmt.Errorf("%w: delete target %s/%s/%s missing expected meta/uid", resource.ErrCorrupt, obj.Group, obj.Kind, obj.Name)
	}
	var pendingIndeterminate error
	pinnedUID := expectedUID
	for attempt := 0; ; attempt++ {
		var latest lkal.Record
		if attempt == 0 && initial != nil {
			latest = *initial
		} else {
			doc, exists, err := c.Get(ctx, tenantName, obj)
			if err != nil {
				return deleteOutcome{}, wrapPostIndeterminateError(pendingIndeterminate, err)
			}
			if !exists {
				return deleteOutcome{absent: true}, nil
			}
			latest = doc
		}

		latestUID, uidErr := existingEnvelopeUID(obj, latest)
		if uidErr != nil {
			return deleteOutcome{}, wrapPostIndeterminateError(pendingIndeterminate, uidErr)
		}
		if attempt == 0 {
			if pinnedUID == "" {
				pinnedUID = latestUID
			} else if latestUID != pinnedUID {
				return deleteOutcome{object: latest}, nil
			}
		} else if latestUID != pinnedUID {
			return deleteOutcome{object: latest}, nil
		}

		ok, err := shouldDelete(attempt, latest)
		if err != nil {
			return deleteOutcome{}, wrapPostIndeterminateError(pendingIndeterminate, err)
		}
		pendingIndeterminate = nil
		if !ok {
			return deleteOutcome{object: latest}, nil
		}

		if err := c.checkScope(Request{
			Tenant:   tenantName,
			Object:   obj,
			Entrance: EntranceSpec,
			Verb:     VerbDelete,
		}); err != nil {
			return deleteOutcome{}, err
		}

		rev, revErr := existingEnvelopeRevision(obj, latest)
		if revErr != nil {
			return deleteOutcome{}, revErr
		}
		err = c.backend.Delete(ctx, tenantName, obj, rev)
		if err == nil {
			return deleteOutcome{deleted: true, absent: true}, nil
		}
		if errors.Is(err, resource.ErrNotFound) || errors.Is(err, wire.ErrNotFound) {
			return deleteOutcome{absent: true}, nil
		}
		if ClassifyWriteError(err) == DispositionReReadOnIndeterminate {
			pendingIndeterminate = err
		}
		if err := c.handleWriteError(ctx, attempt, err); err != nil {
			return deleteOutcome{}, err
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
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("%w: %w: %w", ErrConflictBudgetExhausted, err, ctxErr)
		}
		delay := c.jitteredBackoff(attempt)
		if delay > 0 {
			select {
			case <-c.clock.After(delay):
			case <-ctx.Done():
				return fmt.Errorf("%w: %w: %w", ErrConflictBudgetExhausted, err, ctx.Err())
			}
		}
	}
	// DispositionReReadOnIndeterminate returns immediately to step 1 without blind resend.
	if ctxErr := ctx.Err(); ctxErr != nil {
		if disp == DispositionReReadOnIndeterminate {
			return fmt.Errorf("%w: %w", err, ctxErr)
		}
		return fmt.Errorf("%w: %w: %w", ErrConflictBudgetExhausted, err, ctxErr)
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
	jitter := c.randInt64N(n - half + 1)
	return time.Duration(half + jitter)
}

func joinErrors(errs []error) error {
	switch len(errs) {
	case 0:
		return nil
	case 1:
		return errs[0]
	default:
		return errors.Join(errs...)
	}
}

func findMatchingAction(actions []Action, target keyspace.Object, kind ActionKind) (Action, bool) {
	for _, a := range actions {
		if a.Object == target && a.Kind == kind {
			return a, true
		}
	}
	return Action{}, false
}

func findMatchingDeleteAction(actions []Action, target keyspace.Object, expectedUID string) (Action, bool) {
	for _, a := range actions {
		if a.Object == target && (a.Kind == ActionDelete || a.Kind == ActionDeleteOrphan) && a.ExpectedUID == expectedUID {
			return a, true
		}
	}
	return Action{}, false
}

func hasActionKind(actions []Action, kind ActionKind) bool {
	for i := range actions {
		if actions[i].Kind == kind {
			return true
		}
	}
	return false
}

func maxUnitObservationRev(listRev store.Rev, units []UnitItem) store.Rev {
	maxRev := listRev
	for i := range units {
		if store.Rev(units[i].Revision) > maxRev {
			maxRev = store.Rev(units[i].Revision)
		}
	}
	return maxRev
}

func upsertUnitItem(units []UnitItem, item UnitItem) []UnitItem {
	for i := range units {
		if units[i].Name == item.Name {
			units[i] = item
			return units
		}
	}
	return append(units, item)
}

func removeUnitItem(units []UnitItem, name string) []UnitItem {
	for i := range units {
		if units[i].Name == name {
			return append(units[:i], units[i+1:]...)
		}
	}
	return units
}

func decodeUnitList(items []lkal.Record) ([]UnitItem, map[string]lkal.Record, error) {
	units := make([]UnitItem, 0, len(items))
	docs := make(map[string]lkal.Record, len(items))
	for _, doc := range items {
		u, err := DecodeUnitItem(doc)
		if err != nil {
			return nil, nil, err
		}
		units = append(units, u)
		docs[u.Name] = doc
	}
	return units, docs, nil
}

func listNodeCandidates(ctx context.Context, client *ScopedClient) ([]work.NodeCandidate, error) {
	nodeRecs, snapRev, err := client.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	healthRecs, err := client.ListNodeHealth(ctx, snapRev)
	if err != nil {
		return nil, err
	}
	var healthByNode map[string]*nodehealth.Record
	if len(healthRecs) > 0 {
		healthByNode = make(map[string]*nodehealth.Record, len(healthRecs))
		for i := range healthRecs {
			healthByNode[healthRecs[i].Node] = &healthRecs[i]
		}
	}
	candidates := make([]work.NodeCandidate, len(nodeRecs))
	for i, r := range nodeRecs {
		candidates[i] = work.NodeCandidateFromRecords(r, healthByNode[r.Node])
	}
	return candidates, nil
}

// ExecuteWorkloadReconcile runs one full scoped reconcile pass for a work.nayutar/workload object,
// writing pure-core action bodies directly, re-reading workload and child units on CAS/K502 retry,
// continuing independent targets on fail-closed errors, and recording fail-closed reasons via status.
func ExecuteWorkloadReconcile(ctx context.Context, client *ScopedClient, tenantName, workloadName string) error {
	wlObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindWorkload, Name: workloadName}
	// Read units before the parent workload so a linearizable parent observation is never older than the unit list.
	unitList, err := client.List(ctx, tenantName, work.GroupWork, work.KindUnit, resource.ListOptions{})
	if err != nil {
		return err
	}
	units, unitDocs, err := decodeUnitList(unitList.Items)
	if err != nil {
		return err
	}

	wlDoc, exists, err := client.Get(ctx, tenantName, wlObj)
	if err != nil {
		return err
	}
	var wlItemPtr *WorkloadItem
	if exists {
		wlItem, derr := DecodeWorkloadItem(wlDoc)
		if derr != nil {
			return derr
		}
		wlItemPtr = &wlItem
	}

	if err := checkWorkloadSnapshotCompleted(wlItemPtr, units); err != nil {
		return err
	}

	actions, err := ReconcileWorkload(WorkloadSnapshot{
		Tenant:       tenantName,
		WorkloadName: workloadName,
		Workload:     wlItemPtr,
		Units:        units,
	})
	if err != nil {
		return err
	}

	if hasActionKind(actions, ActionDeleteOrphan) {
		minRev := maxUnitObservationRev(unitList.Revision, units)
		freshWlDoc, freshExists, _, lerr := client.GetLinearizable(ctx, tenantName, wlObj, minRev)
		if lerr != nil {
			return lerr
		}
		wlDoc = freshWlDoc
		exists = freshExists
		wlItemPtr = nil
		if exists {
			wlItem, derr := DecodeWorkloadItem(wlDoc)
			if derr != nil {
				return derr
			}
			wlItemPtr = &wlItem
		}
		if err := checkWorkloadSnapshotCompleted(wlItemPtr, units); err != nil {
			return err
		}
		actions, err = ReconcileWorkload(WorkloadSnapshot{
			Tenant:       tenantName,
			WorkloadName: workloadName,
			Workload:     wlItemPtr,
			Units:        units,
		})
		if err != nil {
			return err
		}
	}

	var (
		specActions      []Action
		initialStatusAct *Action
	)
	for i := range actions {
		if actions[i].Kind == ActionUpdateStatus {
			cp := actions[i]
			initialStatusAct = &cp
			continue
		}
		specActions = append(specActions, actions[i])
	}

	recomputeForUnit := func(target keyspace.Object, latest *lkal.Record, wantKind ActionKind, wantUID string) (Action, bool, error) {
		freshList, lerr := client.List(ctx, tenantName, work.GroupWork, work.KindUnit, resource.ListOptions{})
		if lerr != nil {
			return Action{}, false, lerr
		}
		freshUnits, _, uerr := decodeUnitList(freshList.Items)
		if uerr != nil {
			return Action{}, false, uerr
		}
		if latest == nil {
			freshUnits = removeUnitItem(freshUnits, target.Name)
		} else {
			curUnit, decErr := DecodeUnitItem(*latest)
			if decErr != nil {
				return Action{}, false, decErr
			}
			freshUnits = upsertUnitItem(freshUnits, curUnit)
		}
		var (
			freshWlDoc lkal.Record
			wlExists   bool
			gerr       error
		)
		if wantKind == ActionDelete || wantKind == ActionDeleteOrphan {
			minRev := maxUnitObservationRev(freshList.Revision, freshUnits)
			freshWlDoc, wlExists, _, gerr = client.GetLinearizable(ctx, tenantName, wlObj, minRev)
		} else {
			freshWlDoc, wlExists, gerr = client.Get(ctx, tenantName, wlObj)
		}
		if gerr != nil {
			return Action{}, false, gerr
		}
		var freshWlPtr *WorkloadItem
		if wlExists {
			freshWl, derr := DecodeWorkloadItem(freshWlDoc)
			if derr != nil {
				return Action{}, false, derr
			}
			freshWlPtr = &freshWl
		}
		if cerr := checkWorkloadSnapshotCompleted(freshWlPtr, freshUnits); cerr != nil {
			return Action{}, false, cerr
		}
		recomputed, rerr := ReconcileWorkload(WorkloadSnapshot{
			Tenant:       tenantName,
			WorkloadName: workloadName,
			Workload:     freshWlPtr,
			Units:        freshUnits,
		})
		if rerr != nil {
			return Action{}, false, rerr
		}
		if wantKind == ActionDelete || wantKind == ActionDeleteOrphan {
			match, ok := findMatchingDeleteAction(recomputed, target, wantUID)
			return match, ok, nil
		}
		match, ok := findMatchingAction(recomputed, target, wantKind)
		return match, ok, nil
	}

	failedTargets := make(map[keyspace.Object]bool)
	failedTargetReasons := make(map[keyspace.Object][]string)
	liveUnits := slices.Clone(units)
	var (
		failClosedErrs    []error
		failClosedReasons []string
	)

	for _, act := range specActions {
		if failedTargets[act.Object] {
			continue
		}
		var opErr error
		switch act.Kind {
		case ActionApply:
			if act.Spec == nil {
				continue
			}
			initialSpec := *act.Spec
			var initial *lkal.Record
			if doc, ok := unitDocs[act.Object.Name]; ok {
				initial = &doc
			}
			out, err := client.checkThenApply(ctx, tenantName, act.Object, initial, func(attempt int, latest *lkal.Record) (lkal.Record, bool, error) {
				if attempt == 0 && (initial != nil || latest == nil) {
					return initialSpec, true, nil
				}
				match, ok, rerr := recomputeForUnit(act.Object, latest, ActionApply, "")
				if rerr != nil || !ok || match.Spec == nil {
					return lkal.Record{}, false, rerr
				}
				return *match.Spec, true, nil
			})
			opErr = err
			if err == nil {
				if out.Applied {
					if u, derr := DecodeUnitItem(out.Result.Object); derr == nil {
						liveUnits = upsertUnitItem(liveUnits, u)
					}
				} else if len(out.Object.Fields) > 0 {
					if u, derr := DecodeUnitItem(out.Object); derr == nil {
						liveUnits = upsertUnitItem(liveUnits, u)
					}
				} else {
					liveUnits = removeUnitItem(liveUnits, act.Object.Name)
				}
			}
		case ActionApplyExact:
			if act.Spec == nil {
				continue
			}
			initialSpec := *act.Spec
			var initial *lkal.Record
			if doc, ok := unitDocs[act.Object.Name]; ok {
				initial = &doc
			}
			out, err := client.checkThenApplyExact(ctx, tenantName, act.Object, initial, func(attempt int, latest lkal.Record) (lkal.Record, bool, error) {
				if attempt == 0 {
					return initialSpec, true, nil
				}
				l := latest
				match, ok, rerr := recomputeForUnit(act.Object, &l, ActionApplyExact, "")
				if rerr != nil || !ok || match.Spec == nil {
					return lkal.Record{}, false, rerr
				}
				return *match.Spec, true, nil
			})
			opErr = err
			if err == nil {
				if out.Applied {
					if u, derr := DecodeUnitItem(out.Result.Object); derr == nil {
						liveUnits = upsertUnitItem(liveUnits, u)
					}
				} else if len(out.Object.Fields) > 0 {
					if u, derr := DecodeUnitItem(out.Object); derr == nil {
						liveUnits = upsertUnitItem(liveUnits, u)
					}
				} else {
					liveUnits = removeUnitItem(liveUnits, act.Object.Name)
				}
			}
		case ActionDelete, ActionDeleteOrphan:
			var initial *lkal.Record
			if doc, ok := unitDocs[act.Object.Name]; ok {
				initial = &doc
			}
			expectedUID := act.ExpectedUID
			delOut, err := client.checkThenDelete(ctx, tenantName, act.Object, initial, expectedUID, true, func(attempt int, latest lkal.Record) (bool, error) {
				if attempt == 0 {
					return true, nil
				}
				l := latest
				_, ok, rerr := recomputeForUnit(act.Object, &l, act.Kind, expectedUID)
				return ok, rerr
			})
			opErr = err
			if err == nil {
				if delOut.absent {
					liveUnits = removeUnitItem(liveUnits, act.Object.Name)
				} else if len(delOut.object.Fields) > 0 {
					if u, derr := DecodeUnitItem(delOut.object); derr == nil {
						liveUnits = upsertUnitItem(liveUnits, u)
					}
				}
			}
		}

		if opErr != nil {
			if ShouldRequeueError(opErr) || errors.Is(opErr, ErrUncompletedDocument) || errors.Is(opErr, leader.ErrStaleTerm) {
				return joinErrors(append(failClosedErrs, opErr))
			}
			failedTargets[act.Object] = true
			failClosedErrs = append(failClosedErrs, opErr)
			if tok := failureReasonToken(opErr); tok != "" {
				failClosedReasons = append(failClosedReasons, tok)
				failedTargetReasons[act.Object] = append(failedTargetReasons[act.Object], tok)
			}
		}
	}

	statusAct := initialStatusAct
	if wlItemPtr != nil && len(failClosedReasons) > 0 {
		statusActions, serr := ReconcileWorkload(WorkloadSnapshot{
			Tenant:             tenantName,
			WorkloadName:       workloadName,
			Workload:           wlItemPtr,
			Units:              liveUnits,
			SpecFailureReasons: failClosedReasons,
		})
		if serr != nil {
			return joinErrors(append(failClosedErrs, serr))
		}
		if match, ok := findMatchingAction(statusActions, wlObj, ActionUpdateStatus); ok {
			statusAct = &match
		} else {
			statusAct = nil
		}
	}

	if wlItemPtr != nil && statusAct != nil && statusAct.Status != nil {
		initialStatus := *statusAct.Status
		_, serr := client.checkThenUpdateStatus(ctx, tenantName, statusAct.Object, &wlDoc, func(attempt int, latest lkal.Record) (lkal.Record, bool, error) {
			if attempt == 0 {
				return initialStatus, true, nil
			}
			curWl, derr := DecodeWorkloadItem(latest)
			if derr != nil {
				return lkal.Record{}, false, derr
			}
			freshList, lerr := client.List(ctx, tenantName, work.GroupWork, work.KindUnit, resource.ListOptions{})
			if lerr != nil {
				return lkal.Record{}, false, lerr
			}
			freshUnits, _, uerr := decodeUnitList(freshList.Items)
			if uerr != nil {
				return lkal.Record{}, false, uerr
			}
			if cerr := checkWorkloadSnapshotCompleted(&curWl, freshUnits); cerr != nil {
				return lkal.Record{}, false, cerr
			}
			baseActs, rerr := ReconcileWorkload(WorkloadSnapshot{
				Tenant:       tenantName,
				WorkloadName: workloadName,
				Workload:     &curWl,
				Units:        freshUnits,
			})
			if rerr != nil {
				return lkal.Record{}, false, rerr
			}
			recomputed := baseActs
			if len(failClosedReasons) > 0 && curWl.UID == wlItemPtr.UID && curWl.Generation == wlItemPtr.Generation {
				var pendingReasons []string
				for _, a := range baseActs {
					switch a.Kind {
					case ActionApply, ActionApplyExact, ActionDelete, ActionDeleteOrphan:
						if rs := failedTargetReasons[a.Object]; len(rs) > 0 {
							pendingReasons = append(pendingReasons, rs...)
						}
					}
				}
				if len(pendingReasons) > 0 {
					recomputed, rerr = ReconcileWorkload(WorkloadSnapshot{
						Tenant:             tenantName,
						WorkloadName:       workloadName,
						Workload:           &curWl,
						Units:              freshUnits,
						SpecFailureReasons: pendingReasons,
					})
					if rerr != nil {
						return lkal.Record{}, false, rerr
					}
				}
			}
			match, ok := findMatchingAction(recomputed, statusAct.Object, ActionUpdateStatus)
			if !ok || match.Status == nil {
				return lkal.Record{}, false, nil
			}
			return *match.Status, true, nil
		})
		if serr != nil {
			failClosedErrs = append(failClosedErrs, serr)
		}
	}

	return joinErrors(failClosedErrs)
}

func placementStillValidForNodes(unitName string, p *work.Placement, nodes []work.NodeCandidate) bool {
	if p == nil {
		_, ok := work.SelectPlacementNode(unitName, nodes)
		return !ok
	}
	return !work.ShouldEvictPlacement(p.Node, nodes)
}

// ExecutePlacementReconcile runs one full scoped reconcile pass for a work.nayutar/unit object,
// executing spec/placement Apply/Prune and status PatchStatus through RoC with full node-list
// re-evaluation on CAS/K502 retry and pure-core fail-closed reason reporting in Scheduled.
func ExecutePlacementReconcile(ctx context.Context, client *ScopedClient, tenantName, unitName string) error {
	uObj := keyspace.Object{Group: work.GroupWork, Kind: work.KindUnit, Name: unitName}
	uDoc, exists, err := client.Get(ctx, tenantName, uObj)
	if err != nil || !exists {
		return err
	}
	candidates, err := listNodeCandidates(ctx, client)
	if err != nil {
		return err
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

	var (
		specActions      []Action
		initialStatusAct *Action
	)
	for i := range actions {
		if actions[i].Kind == ActionPatchStatus {
			cp := actions[i]
			initialStatusAct = &cp
			continue
		}
		specActions = append(specActions, actions[i])
	}

	currentDoc := uDoc
	var (
		specMutated       bool
		specReEvaluated   bool
		targetDeleted     bool
		mutatedPlacement  *work.Placement
		mutatedStatusOps  []patch.Op
		failedTargets     = make(map[keyspace.Object]bool)
		failClosedErrs    []error
		failClosedReasons []string
	)
	var initialStatusOps []patch.Op
	if initialStatusAct != nil {
		initialStatusOps = initialStatusAct.StatusOps
	}

	for _, act := range specActions {
		if failedTargets[act.Object] {
			continue
		}
		var opErr error
		switch act.Kind {
		case ActionApply:
			if act.Spec == nil {
				continue
			}
			initialSpec := *act.Spec
			var (
				lastAttemptedPlacement *work.Placement
				lastAttemptedStatusOps []patch.Op
				writeAttempted         bool
			)
			out, err := client.checkThenApply(ctx, tenantName, uObj, &currentDoc, func(attempt int, latest *lkal.Record) (lkal.Record, bool, error) {
				if latest == nil {
					return lkal.Record{}, false, nil
				}
				var (
					applySpec *lkal.Record
					statusOps []patch.Op
				)
				if attempt == 0 {
					specCopy := initialSpec
					applySpec = &specCopy
					statusOps = initialStatusOps
				} else {
					specReEvaluated = true
					cur, derr := DecodeUnitItem(*latest)
					if derr != nil {
						return lkal.Record{}, false, derr
					}
					freshNodes, nerr := listNodeCandidates(ctx, client)
					if nerr != nil {
						return lkal.Record{}, false, nerr
					}
					candidates = freshNodes
					recomputed, rerr := ReconcilePlacement(PlacementSnapshot{Tenant: tenantName, Unit: cur, Nodes: freshNodes})
					if rerr != nil {
						return lkal.Record{}, false, rerr
					}
					if match, ok := findMatchingAction(recomputed, uObj, ActionApply); ok && match.Spec != nil {
						applySpec = match.Spec
					}
					if stMatch, ok := findMatchingAction(recomputed, uObj, ActionPatchStatus); ok {
						statusOps = stMatch.StatusOps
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
			opErr = err
			if err == nil {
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
				} else {
					targetDeleted = true
				}
			}
		case ActionPrune:
			initialSpec := lkal.Record{}
			if act.Spec != nil {
				initialSpec = *act.Spec
			}
			var (
				lastAttemptedStatusOps []patch.Op
				writeAttempted         bool
			)
			out, err := client.checkThenPrune(ctx, tenantName, uObj, &currentDoc, func(attempt int, latest lkal.Record) (lkal.Record, bool, error) {
				var (
					pruneSpec *lkal.Record
					statusOps []patch.Op
				)
				if attempt == 0 {
					specCopy := initialSpec
					pruneSpec = &specCopy
					statusOps = initialStatusOps
				} else {
					specReEvaluated = true
					cur, derr := DecodeUnitItem(latest)
					if derr != nil {
						return lkal.Record{}, false, derr
					}
					freshNodes, nerr := listNodeCandidates(ctx, client)
					if nerr != nil {
						return lkal.Record{}, false, nerr
					}
					candidates = freshNodes
					recomputed, rerr := ReconcilePlacement(PlacementSnapshot{Tenant: tenantName, Unit: cur, Nodes: freshNodes})
					if rerr != nil {
						return lkal.Record{}, false, rerr
					}
					if match, ok := findMatchingAction(recomputed, uObj, ActionPrune); ok {
						if match.Spec != nil {
							pruneSpec = match.Spec
						} else {
							empty := lkal.Record{}
							pruneSpec = &empty
						}
					}
					if stMatch, ok := findMatchingAction(recomputed, uObj, ActionPatchStatus); ok {
						statusOps = stMatch.StatusOps
					}
				}
				if pruneSpec != nil {
					lastAttemptedStatusOps = statusOps
					writeAttempted = true
					return *pruneSpec, true, nil
				}
				return lkal.Record{}, false, nil
			})
			opErr = err
			if err == nil {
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
				} else {
					targetDeleted = true
				}
			}
		}

		if opErr != nil {
			if ShouldRequeueError(opErr) || errors.Is(opErr, ErrUncompletedDocument) || errors.Is(opErr, leader.ErrStaleTerm) {
				return joinErrors(append(failClosedErrs, opErr))
			}
			failedTargets[act.Object] = true
			failClosedErrs = append(failClosedErrs, opErr)
			if tok := failureReasonToken(opErr); tok != "" {
				failClosedReasons = append(failClosedReasons, tok)
			}
		}
		if targetDeleted {
			return joinErrors(failClosedErrs)
		}
	}

	if len(failClosedReasons) > 0 {
		curUnit, derr := DecodeUnitItem(currentDoc)
		if derr != nil {
			return joinErrors(append(failClosedErrs, derr))
		}
		failActions, rerr := ReconcilePlacement(PlacementSnapshot{
			Tenant:             tenantName,
			Unit:               curUnit,
			Nodes:              candidates,
			SpecFailureReasons: failClosedReasons,
		})
		if rerr != nil {
			return joinErrors(append(failClosedErrs, rerr))
		}
		if stMatch, ok := findMatchingAction(failActions, uObj, ActionPatchStatus); ok && len(stMatch.StatusOps) > 0 {
			initialFailOps := stMatch.StatusOps
			_, serr := client.checkThenPatchStatus(ctx, tenantName, uObj, &currentDoc, func(attempt int, latest lkal.Record) ([]patch.Op, bool, error) {
				if attempt == 0 {
					return initialFailOps, true, nil
				}
				cur, decErr := DecodeUnitItem(latest)
				if decErr != nil {
					return nil, false, decErr
				}
				freshNodes, nerr := listNodeCandidates(ctx, client)
				if nerr != nil {
					return nil, false, nerr
				}
				baseActs, recErr := ReconcilePlacement(PlacementSnapshot{
					Tenant: tenantName,
					Unit:   cur,
					Nodes:  freshNodes,
				})
				if recErr != nil {
					return nil, false, recErr
				}
				recomputed := baseActs
				if hasSpecActionFor(baseActs, uObj) {
					recomputed, recErr = ReconcilePlacement(PlacementSnapshot{
						Tenant:             tenantName,
						Unit:               cur,
						Nodes:              freshNodes,
						SpecFailureReasons: failClosedReasons,
					})
					if recErr != nil {
						return nil, false, recErr
					}
				}
				if match, ok := findMatchingAction(recomputed, uObj, ActionPatchStatus); ok && len(match.StatusOps) > 0 {
					return match.StatusOps, true, nil
				}
				return nil, false, nil
			})
			if serr != nil {
				failClosedErrs = append(failClosedErrs, serr)
			}
		}
		return joinErrors(failClosedErrs)
	}

	if initialStatusAct != nil || specMutated || specReEvaluated {
		_, serr := client.checkThenPatchStatus(ctx, tenantName, uObj, &currentDoc, func(attempt int, latest lkal.Record) ([]patch.Op, bool, error) {
			cur, derr := DecodeUnitItem(latest)
			if derr != nil {
				return nil, false, derr
			}
			if attempt == 0 {
				if specMutated && placementsEqual(cur.Spec.Placement, mutatedPlacement) && placementStillValidForNodes(cur.Name, cur.Spec.Placement, candidates) {
					ops := filterPendingStatusOps(cur.Status.Conditions, mutatedStatusOps)
					return ops, len(ops) > 0, nil
				}
				if specReEvaluated {
					recomputed, rerr := ReconcilePlacement(PlacementSnapshot{Tenant: tenantName, Unit: cur, Nodes: candidates})
					if rerr != nil {
						return nil, false, rerr
					}
					if hasSpecAction(recomputed) {
						return nil, false, nil
					}
					if match, ok := findMatchingAction(recomputed, uObj, ActionPatchStatus); ok && len(match.StatusOps) > 0 {
						ops := filterPendingStatusOps(cur.Status.Conditions, match.StatusOps)
						return ops, len(ops) > 0, nil
					}
					return nil, false, nil
				}
				if initialStatusAct != nil && len(initialStatusAct.StatusOps) > 0 {
					ops := filterPendingStatusOps(cur.Status.Conditions, initialStatusAct.StatusOps)
					return ops, len(ops) > 0, nil
				}
				return nil, false, nil
			}
			freshNodes, nerr := listNodeCandidates(ctx, client)
			if nerr != nil {
				return nil, false, nerr
			}
			if specMutated && placementsEqual(cur.Spec.Placement, mutatedPlacement) && placementStillValidForNodes(cur.Name, cur.Spec.Placement, freshNodes) {
				ops := filterPendingStatusOps(cur.Status.Conditions, mutatedStatusOps)
				return ops, len(ops) > 0, nil
			}
			recomputed, rerr := ReconcilePlacement(PlacementSnapshot{Tenant: tenantName, Unit: cur, Nodes: freshNodes})
			if rerr != nil {
				return nil, false, rerr
			}
			if hasSpecAction(recomputed) {
				return nil, false, nil
			}
			if match, ok := findMatchingAction(recomputed, uObj, ActionPatchStatus); ok && len(match.StatusOps) > 0 {
				return match.StatusOps, true, nil
			}
			return nil, false, nil
		})
		if serr != nil {
			failClosedErrs = append(failClosedErrs, serr)
		}
	}

	return joinErrors(failClosedErrs)
}

func hasSpecAction(actions []Action) bool {
	for _, a := range actions {
		switch a.Kind {
		case ActionApply, ActionPrune, ActionApplyExact, ActionDelete:
			return true
		}
	}
	return false
}

func hasSpecActionFor(actions []Action, target keyspace.Object) bool {
	for _, a := range actions {
		if a.Object != target {
			continue
		}
		switch a.Kind {
		case ActionApply, ActionPrune, ActionApplyExact, ActionDelete:
			return true
		}
	}
	return false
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
