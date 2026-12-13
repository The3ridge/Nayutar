package controller

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/resource/envelope"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

// ActionKind identifies an abstract declarative request emitted by a pure reconciler.
type ActionKind uint8

const (
	ActionApply ActionKind = iota + 1
	ActionPrune
	ActionDelete
	ActionUpdateStatus
	ActionPatchStatus
	ActionApplyExact
	ActionDeleteOrphan
)

// String returns the canonical name of k.
func (k ActionKind) String() string {
	switch k {
	case ActionApply:
		return "apply"
	case ActionPrune:
		return "prune"
	case ActionDelete:
		return "delete"
	case ActionUpdateStatus:
		return "updateStatus"
	case ActionPatchStatus:
		return "patchStatus"
	case ActionApplyExact:
		return "applyExact"
	case ActionDeleteOrphan:
		return "deleteOrphan"
	default:
		return fmt.Sprintf("ActionKind(%d)", k)
	}
}

// Action is one pure, deterministic reconciliation request emitted from an observed snapshot.
type Action struct {
	Kind        ActionKind
	Tenant      string
	Object      keyspace.Object
	ExpectedRev int64
	ExpectedUID string
	Spec        *lkal.Record
	Status      *lkal.Record
	StatusOps   []patch.Op
}

// ToRequest projects a into a scope-checkable Request.
func (a Action) ToRequest() Request {
	req := Request{
		Tenant: a.Tenant,
		Object: a.Object,
	}
	switch a.Kind {
	case ActionApply:
		req.Entrance = EntranceSpec
		req.Verb = VerbApply
		if a.Spec != nil {
			decl := BuildSpecEnvelope(a.Object, a.ExpectedRev, *a.Spec)
			req.Declaration = &decl
		}
	case ActionPrune:
		req.Entrance = EntranceSpec
		req.Verb = VerbPrune
		spec := lkal.Record{}
		if a.Spec != nil {
			spec = *a.Spec
		}
		decl := BuildSpecEnvelope(a.Object, a.ExpectedRev, spec)
		req.Declaration = &decl
	case ActionApplyExact:
		req.Entrance = EntranceSpec
		req.Verb = VerbApplyExact
		if a.Spec != nil {
			decl := BuildSpecEnvelope(a.Object, a.ExpectedRev, *a.Spec)
			req.Declaration = &decl
		}
	case ActionDelete, ActionDeleteOrphan:
		req.Entrance = EntranceSpec
		req.Verb = VerbDelete
	case ActionUpdateStatus:
		req.Entrance = EntranceStatus
		req.Verb = VerbUpdateStatus
		if a.Status != nil {
			req.StatusPaths = extractStatusRecordPaths(*a.Status)
		}
	case ActionPatchStatus:
		req.Entrance = EntranceStatus
		req.Verb = VerbPatchStatus
		req.StatusPaths, req.TestPaths = extractPatchOpPaths(a.StatusOps)
	}
	return req
}

// RetryDisposition classifies how the RoC executor reacts to a write failure.
type RetryDisposition uint8

const (
	// DispositionFailClosed stops immediately with zero retries.
	DispositionFailClosed RetryDisposition = iota
	// DispositionRetryCAS re-reads, re-evaluates, and retries after bounded jittered backoff.
	DispositionRetryCAS
	// DispositionReReadOnIndeterminate returns to step 1 re-read + idempotency check (K502).
	DispositionReReadOnIndeterminate
)

// ErrorClass is the pure, transport-independent classification of a write error
// suitable for 1-to-1 matching with the Lean 4 ESR model.
type ErrorClass uint8

const (
	ErrorClassCASConflict ErrorClass = iota + 1
	ErrorClassIndeterminate
	ErrorClassOwnershipConflict
	ErrorClassPolicyDenied
	ErrorClassInvalidInput
	ErrorClassNonRevisionPatchConflict
	ErrorClassExists
	ErrorClassTenantLifecycle
	ErrorClassOutOfScope
	ErrorClassOtherFatal
)

// DecideRetry maps an abstract ErrorClass to its RetryDisposition.
func DecideRetry(c ErrorClass) RetryDisposition {
	switch c {
	case ErrorClassCASConflict:
		return DispositionRetryCAS
	case ErrorClassIndeterminate:
		return DispositionReReadOnIndeterminate
	default:
		return DispositionFailClosed
	}
}

// WorkloadItem is the pure decoded snapshot of one work.nayutar/workload object.
type WorkloadItem struct {
	Name       string
	UID        string
	Generation int64
	Revision   int64
	Spec       work.WorkloadSpec
	Status     work.WorkloadStatus
	HasStatus  bool
}

// UnitItem is the pure decoded snapshot of one work.nayutar/unit object.
type UnitItem struct {
	Name       string
	UID        string
	Generation int64
	Revision   int64
	Spec       work.UnitSpec
	Status     work.UnitStatus
	HasStatus  bool
}

// ConditionUnitsReconciled records fail-closed spec reconciliation errors on a workload's status.
const ConditionUnitsReconciled = "UnitsReconciled"

// WorkloadSnapshot is the pure observation passed to ReconcileWorkload.
// Workload == nil represents an absent parent workload whose orphan units must be collected.
// When SpecFailureReasons is empty, output matches the baseline reconciler with no extra conditions.
type WorkloadSnapshot struct {
	Tenant             string
	WorkloadName       string
	Workload           *WorkloadItem
	Units              []UnitItem
	SpecFailureReasons []string
}

// PlacementSnapshot is the pure observation passed to ReconcilePlacement.
// When SpecFailureReasons is empty, output matches the baseline reconciler.
type PlacementSnapshot struct {
	Tenant             string
	Unit               UnitItem
	Nodes              []work.NodeCandidate
	SpecFailureReasons []string
}

func normalizeFailureReasons(reasons []string) []string {
	if len(reasons) == 0 {
		return nil
	}
	out := make([]string, 0, len(reasons))
	for _, r := range reasons {
		if r == "" {
			continue
		}
		out = append(out, r)
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// DecodeWorkloadItem decodes a stored work.nayutar/workload envelope into a WorkloadItem.
func DecodeWorkloadItem(doc lkal.Record) (WorkloadItem, error) {
	obj, err := envelope.Object(doc)
	if err != nil {
		return WorkloadItem{}, err
	}
	if obj.Group != work.GroupWork || obj.Kind != work.KindWorkload {
		return WorkloadItem{}, fmt.Errorf("controller: expected %s/%s, got %s/%s", work.GroupWork, work.KindWorkload, obj.Group, obj.Kind)
	}
	specRec, ok := getRecordField(doc, "spec")
	if !ok {
		return WorkloadItem{}, errors.New("controller: workload missing spec")
	}
	spec, err := work.DecodeWorkloadSpec(specRec)
	if err != nil {
		return WorkloadItem{}, err
	}
	item := WorkloadItem{
		Name:       obj.Name,
		UID:        EnvelopeUID(doc),
		Generation: EnvelopeGeneration(doc),
		Revision:   EnvelopeRevision(doc),
		Spec:       spec,
	}
	if statusRec, ok := getRecordField(doc, "status"); ok {
		st, err := work.DecodeWorkloadStatus(statusRec)
		if err != nil {
			return WorkloadItem{}, err
		}
		item.Status = st
		item.HasStatus = true
	}
	return item, nil
}

// DecodeUnitItem decodes a stored work.nayutar/unit envelope into a UnitItem.
func DecodeUnitItem(doc lkal.Record) (UnitItem, error) {
	obj, err := envelope.Object(doc)
	if err != nil {
		return UnitItem{}, err
	}
	if obj.Group != work.GroupWork || obj.Kind != work.KindUnit {
		return UnitItem{}, fmt.Errorf("controller: expected %s/%s, got %s/%s", work.GroupWork, work.KindUnit, obj.Group, obj.Kind)
	}
	specRec, ok := getRecordField(doc, "spec")
	if !ok {
		return UnitItem{}, errors.New("controller: unit missing spec")
	}
	spec, err := work.DecodeUnitSpec(specRec)
	if err != nil {
		return UnitItem{}, err
	}
	item := UnitItem{
		Name:       obj.Name,
		UID:        EnvelopeUID(doc),
		Generation: EnvelopeGeneration(doc),
		Revision:   EnvelopeRevision(doc),
		Spec:       spec,
	}
	if statusRec, ok := getRecordField(doc, "status"); ok {
		st, err := work.DecodeUnitStatus(statusRec)
		if err != nil {
			return UnitItem{}, err
		}
		item.Status = st
		item.HasStatus = true
	}
	return item, nil
}

// EnvelopeUID returns meta/uid from doc, or "" if absent.
func EnvelopeUID(doc lkal.Record) string {
	meta, ok := getRecordField(doc, "meta")
	if !ok {
		return ""
	}
	for _, f := range meta.Fields {
		if f.Key == "uid" {
			if s, ok := f.Value.(lkal.String); ok {
				return string(s)
			}
		}
	}
	return ""
}

// EnvelopeRevision returns meta/revision from doc, or 0 if absent.
func EnvelopeRevision(doc lkal.Record) int64 {
	meta, ok := getRecordField(doc, "meta")
	if !ok {
		return 0
	}
	return getIntField(meta, "revision")
}

// EnvelopeGeneration returns meta/generation from doc, or 0 if absent.
func EnvelopeGeneration(doc lkal.Record) int64 {
	meta, ok := getRecordField(doc, "meta")
	if !ok {
		return 0
	}
	return getIntField(meta, "generation")
}

// BuildSpecEnvelope constructs a candidate EntranceSpec envelope for obj with optional meta/revision.
// When rev == 0, meta/revision is omitted (required for initial creation Apply).
func BuildSpecEnvelope(obj keyspace.Object, rev int64, spec lkal.Record) lkal.Record {
	metaFields := buildMetaFields(obj, rev)
	return lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: lkal.Record{Fields: metaFields}},
		{Key: "spec", Value: spec},
	}}
}

// BuildStatusEnvelope constructs a candidate EntranceStatus envelope for obj with meta/revision = rev.
func BuildStatusEnvelope(obj keyspace.Object, rev int64, status lkal.Record) lkal.Record {
	metaFields := buildMetaFields(obj, rev)
	return lkal.Record{Fields: []lkal.Field{
		{Key: "meta", Value: lkal.Record{Fields: metaFields}},
		{Key: "status", Value: status},
	}}
}

func buildMetaFields(obj keyspace.Object, rev int64) []lkal.Field {
	fields := make([]lkal.Field, 0, 4)
	if obj.Group != "" && obj.Group != keyspace.CoreGroup {
		fields = append(fields, lkal.Field{Key: "group", Value: lkal.String(obj.Group)})
	}
	fields = append(fields,
		lkal.Field{Key: "kind", Value: lkal.String(obj.Kind)},
		lkal.Field{Key: "name", Value: lkal.String(obj.Name)},
	)
	if rev > 0 {
		fields = append(fields, lkal.Field{Key: "revision", Value: lkal.Int(rev)})
	}
	return fields
}

func extractStatusRecordPaths(status lkal.Record) []ownership.Path {
	var out []ownership.Path
	var walk func(prefix ownership.Path, rec lkal.Record)
	walk = func(prefix ownership.Path, rec lkal.Record) {
		for _, fld := range rec.Fields {
			next := append(slices.Clone(prefix), fld.Key)
			if sub, ok := fld.Value.(lkal.Record); ok && len(sub.Fields) > 0 {
				walk(next, sub)
			} else {
				out = append(out, next)
			}
		}
	}
	walk(ownership.Path{"status"}, status)
	return out
}

func extractPatchOpPaths(ops []patch.Op) (statusPaths, testPaths []ownership.Path) {
	for _, op := range ops {
		segs, ok := patch.ParsePath(op.Path)
		var p ownership.Path
		if ok {
			p = ownership.Path(segs)
		} else {
			// Preserve an invalid path as a single-segment slice so InScope fails closed.
			p = ownership.Path{op.Path}
		}
		switch op.Kind {
		case patch.OpTest:
			testPaths = append(testPaths, p)
		case patch.OpSet, patch.OpDel:
			statusPaths = append(statusPaths, p)
		default:
			statusPaths = append(statusPaths, ownership.Path{""})
		}
	}
	return statusPaths, testPaths
}

func getRecordField(rec lkal.Record, key string) (lkal.Record, bool) {
	for _, f := range rec.Fields {
		if f.Key == key {
			r, ok := f.Value.(lkal.Record)
			return r, ok
		}
	}
	return lkal.Record{}, false
}

func getIntField(rec lkal.Record, key string) int64 {
	for _, f := range rec.Fields {
		if f.Key == key {
			if n, ok := f.Value.(lkal.Int); ok {
				return int64(n)
			}
		}
	}
	return 0
}
