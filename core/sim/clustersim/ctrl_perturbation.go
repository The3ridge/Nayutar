package clustersim

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"maps"
	"slices"
	"strings"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/controller"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/store/watchcache"
	"github.com/Kaikei-e/Nayutar/core/work"
)

// MissingLeafSentinel represents an absent leaf path in flattened LKAL diffs.
const MissingLeafSentinel = "<absent>"

// DefaultReferenceSeeds are the distinct seeds used to run jitter-free reference traces
// and discover non-deterministic fields such as generated UUIDv4 meta/uid values.
var DefaultReferenceSeeds = []uint64{90001, 90002, 90003}

// PerturbationFamily identifies one Sieve-style perturbation plan family.
type PerturbationFamily uint8

const (
	PerturbationNone PerturbationFamily = iota
	PerturbationIntermediate
	PerturbationUnobserved
)

// String returns the canonical lowercase family name.
func (f PerturbationFamily) String() string {
	switch f {
	case PerturbationIntermediate:
		return "intermediate"
	case PerturbationUnobserved:
		return "unobserved"
	default:
		return "none"
	}
}

// FieldChange describes one masked leaf path transition before -> after.
type FieldChange struct {
	Path   string
	Before string
	After  string
}

// FieldRestore describes the target pre-N masked leaf value checked when unblocking an unobserved plan.
type FieldRestore struct {
	Path  string
	Value string
}

// ContentMatcher matches an object state transition strictly by masked content (no rev or seq).
type ContentMatcher struct {
	Object       keyspace.Object
	BeforeExists bool
	AfterExists  bool
	Changes      []FieldChange
}

// Matches reports whether the transition (beforeExists, beforeDoc) -> (afterExists, afterDoc) satisfies m.
func (m ContentMatcher) Matches(beforeExists bool, beforeDoc *lkal.Record, afterExists bool, afterDoc *lkal.Record) bool {
	if beforeExists != m.BeforeExists || afterExists != m.AfterExists {
		return false
	}
	var beforeLeaves, afterLeaves map[string]string
	if beforeExists && beforeDoc != nil {
		beforeLeaves = FlattenRecordLeaves(*beforeDoc)
	}
	if afterExists && afterDoc != nil {
		afterLeaves = FlattenRecordLeaves(*afterDoc)
	}
	for _, c := range m.Changes {
		if m.BeforeExists && leafOrAbsent(beforeLeaves, c.Path) != c.Before {
			return false
		}
		if m.AfterExists && leafOrAbsent(afterLeaves, c.Path) != c.After {
			return false
		}
	}
	return true
}

// CancelMatcher matches the cancelling notification N' for an unobserved-state perturbation plan.
type CancelMatcher struct {
	Object   keyspace.Object
	OnDelete bool
	Restored []FieldRestore
}

// Matches reports whether a notification on obj producing (afterExists, afterDoc) cancels N.
func (m CancelMatcher) Matches(obj keyspace.Object, afterExists bool, afterDoc *lkal.Record) bool {
	if obj != m.Object {
		return false
	}
	if !afterExists {
		return m.OnDelete
	}
	if len(m.Restored) == 0 {
		return false
	}
	var afterLeaves map[string]string
	if afterDoc != nil {
		afterLeaves = FlattenRecordLeaves(*afterDoc)
	}
	for _, r := range m.Restored {
		if leafOrAbsent(afterLeaves, r.Path) != r.Value {
			return false
		}
	}
	return true
}

// PerturbationPlan defines a single content-matched, content-named fault-phase perturbation.
type PerturbationPlan struct {
	Name       string
	Family     PerturbationFamily
	Controller string
	Kind       KindKey
	Op         string
	Object     keyspace.Object
	Trigger    ContentMatcher
	Cancel     CancelMatcher
}

// PerturbationOutcome records whether and how a run's PerturbationPlan fired.
type PerturbationOutcome struct {
	PlanName                string
	Family                  PerturbationFamily
	Triggered               bool
	TriggeredAtMs           int64
	UnblockedByCancel       bool
	UnblockedAtQuiescence   bool
	UnblockedAtMs           int64
	EventsDeferred          int
	CrashScheduledRestartMs int64
}

// RefWriteRecord records one committed backend write during a jitter-free reference run.
type RefWriteRecord struct {
	Controller   string
	ReconcileSeq uint64
	Op           string
	Object       keyspace.Object
	BeforeExists bool
	AfterExists  bool
	BeforeLeaves map[string]string
	AfterLeaves  map[string]string
}

// RefNotifyRecord records one delivered watch notification during a jitter-free reference run.
type RefNotifyRecord struct {
	Controller   string
	Kind         KindKey
	EventType    watchcache.EventType
	Object       keyspace.Object
	Writer       string
	BeforeExists bool
	AfterExists  bool
	BeforeLeaves map[string]string
	AfterLeaves  map[string]string
}

// ReferenceTrace holds the write and notification trace of one jitter-free reference run.
type ReferenceTrace struct {
	Seed     uint64
	Writes   []RefWriteRecord
	Notifies []RefNotifyRecord
}

// MaskingReport summarizes objects excluded and leaf paths masked during multi-seed trace analysis.
type MaskingReport struct {
	ExcludedObjects       []keyspace.Object
	DiscoveredMaskedPaths []string
	BuiltinMaskedPaths    []string
}

// FlattenRecordLeaves flattens rec into canonical slash-separated leaf path strings using lkal.FormatValue.
func FlattenRecordLeaves(rec lkal.Record) map[string]string {
	out := make(map[string]string)
	var walk func(prefix string, r lkal.Record)
	walk = func(prefix string, r lkal.Record) {
		for _, f := range r.Fields {
			p := f.Key
			if prefix != "" {
				p = prefix + "/" + f.Key
			}
			if sub, ok := f.Value.(lkal.Record); ok {
				if len(sub.Fields) == 0 {
					out[p] = "{}"
				} else {
					walk(p, sub)
				}
				continue
			}
			out[p] = string(lkal.FormatValue(f.Value))
		}
	}
	walk("", rec)
	return out
}

func leafOrAbsent(leaves map[string]string, path string) string {
	if leaves == nil {
		return MissingLeafSentinel
	}
	if v, ok := leaves[path]; ok {
		return v
	}
	return MissingLeafSentinel
}

func isBuiltinMaskedPath(path string) bool {
	if path == "meta/revision" || path == "meta/generation" {
		return true
	}
	return strings.HasPrefix(path, "status/condition/") && strings.HasSuffix(path, "/since")
}

func kindPathKey(obj keyspace.Object, path string) string {
	if obj.Group == "" {
		return obj.Kind + ":" + path
	}
	return obj.Group + "/" + obj.Kind + ":" + path
}

func isPathMasked(obj keyspace.Object, path string, discovered map[string]bool) bool {
	if isBuiltinMaskedPath(path) {
		return true
	}
	return discovered[kindPathKey(obj, path)]
}

func computeMaskedChanges(
	obj keyspace.Object,
	beforeExists bool,
	beforeLeaves map[string]string,
	afterExists bool,
	afterLeaves map[string]string,
	discovered map[string]bool,
) []FieldChange {
	pathSet := make(map[string]struct{}, len(beforeLeaves)+len(afterLeaves))
	if beforeExists {
		for p := range beforeLeaves {
			if !isPathMasked(obj, p, discovered) {
				pathSet[p] = struct{}{}
			}
		}
	}
	if afterExists {
		for p := range afterLeaves {
			if !isPathMasked(obj, p, discovered) {
				pathSet[p] = struct{}{}
			}
		}
	}
	paths := make([]string, 0, len(pathSet))
	for p := range pathSet {
		paths = append(paths, p)
	}
	slices.Sort(paths)

	var changes []FieldChange
	for _, p := range paths {
		bv := MissingLeafSentinel
		if beforeExists {
			bv = leafOrAbsent(beforeLeaves, p)
		}
		av := MissingLeafSentinel
		if afterExists {
			av = leafOrAbsent(afterLeaves, p)
		}
		if bv != av {
			changes = append(changes, FieldChange{
				Path:   p,
				Before: bv,
				After:  av,
			})
		}
	}
	return changes
}

// GeneratePerturbationPlans runs jitter-free fault-free reference simulations across refSeeds
// (defaulting to DefaultReferenceSeeds) and builds deterministic content-matched plans.
func GeneratePerturbationPlans(
	baseCfg ControllerSimConfig,
	refSeeds []uint64,
) ([]PerturbationPlan, MaskingReport, []*ControllerSimResult, error) {
	if len(refSeeds) == 0 {
		refSeeds = DefaultReferenceSeeds
	}
	traces := make([]*ReferenceTrace, 0, len(refSeeds))
	results := make([]*ControllerSimResult, 0, len(refSeeds))
	for _, seed := range refSeeds {
		cfg := baseCfg
		cfg.Seed = seed
		cfg.JitterFree = true
		cfg.RecordReferenceTrace = true
		cfg.Plan = nil
		cfg.Faults = FaultConfig{}
		res, err := RunControllerSim(cfg)
		if err != nil {
			return nil, MaskingReport{}, nil, fmt.Errorf("reference run seed %d: %w", seed, err)
		}
		results = append(results, res)
		traces = append(traces, res.ReferenceTrace)
	}
	plans, report := GeneratePerturbationPlansFromTraces(traces)
	return plans, report, results, nil
}

// GeneratePerturbationPlansFromTraces derives intermediate-state and unobserved-state plans
// from one or more jitter-free reference traces after excluding seed-varying object identities
// and masking seed-varying non-identity leaf paths.
func GeneratePerturbationPlansFromTraces(traces []*ReferenceTrace) ([]PerturbationPlan, MaskingReport) {
	report := MaskingReport{
		BuiltinMaskedPaths: []string{
			"meta/generation",
			"meta/revision",
			"status/condition/*/since",
		},
	}
	if len(traces) == 0 || traces[0] == nil {
		return nil, report
	}

	excluded := findVaryingObjectIdentities(traces)
	discovered := findVaryingLeafPaths(traces, excluded)

	for obj := range excluded {
		report.ExcludedObjects = append(report.ExcludedObjects, obj)
	}
	slices.SortFunc(report.ExcludedObjects, compareObjects)
	for kp := range discovered {
		report.DiscoveredMaskedPaths = append(report.DiscoveredMaskedPaths, kp)
	}
	slices.Sort(report.DiscoveredMaskedPaths)

	ref := traces[0]
	var plans []PerturbationPlan
	seenNames := make(map[string]struct{})
	addPlan := func(p PerturbationPlan) {
		if _, dup := seenNames[p.Name]; dup {
			return
		}
		seenNames[p.Name] = struct{}{}
		plans = append(plans, p)
	}

	// 1. Intermediate state family: each write Ui in a reconcile that issues >= 2 state updates.
	type recKey struct {
		controller string
		seq        uint64
	}
	var recOrder []recKey
	byRec := make(map[recKey][]RefWriteRecord)
	for _, w := range ref.Writes {
		rk := recKey{controller: w.Controller, seq: w.ReconcileSeq}
		if _, ok := byRec[rk]; !ok {
			recOrder = append(recOrder, rk)
		}
		byRec[rk] = append(byRec[rk], w)
	}
	for _, rk := range recOrder {
		writes := byRec[rk]
		if len(writes) < 2 {
			continue
		}
		for _, w := range writes {
			if excluded[w.Object] {
				continue
			}
			changes := computeMaskedChanges(w.Object, w.BeforeExists, w.BeforeLeaves, w.AfterExists, w.AfterLeaves, discovered)
			matcher := ContentMatcher{
				Object:       w.Object,
				BeforeExists: w.BeforeExists,
				AfterExists:  w.AfterExists,
				Changes:      changes,
			}
			name := intermediatePlanName(w.Controller, w.Op, matcher)
			addPlan(PerturbationPlan{
				Name:       name,
				Family:     PerturbationIntermediate,
				Controller: w.Controller,
				Op:         w.Op,
				Object:     w.Object,
				Trigger:    matcher,
			})
		}
	}

	// 2. Unobserved state family: closest cancelling notification pair (N, N') per (controller, kind),
	// excluding pairs where N' was written by the held controller itself.
	type ckKey struct {
		controller string
		kind       KindKey
	}
	var ckOrder []ckKey
	byCK := make(map[ckKey][]RefNotifyRecord)
	for _, n := range ref.Notifies {
		k := ckKey{controller: n.Controller, kind: n.Kind}
		if _, ok := byCK[k]; !ok {
			ckOrder = append(ckOrder, k)
		}
		byCK[k] = append(byCK[k], n)
	}
	for _, ck := range ckOrder {
		evs := byCK[ck]
		for i, n := range evs {
			if excluded[n.Object] {
				continue
			}
			switch {
			case !n.BeforeExists && n.AfterExists:
				j := findClosestDelete(evs, i, n.Object)
				if j < 0 || evs[j].Writer == n.Controller {
					continue
				}
				changes := computeMaskedChanges(n.Object, false, nil, true, n.AfterLeaves, discovered)
				trig := ContentMatcher{
					Object:       n.Object,
					BeforeExists: false,
					AfterExists:  true,
					Changes:      changes,
				}
				cancel := CancelMatcher{
					Object:   n.Object,
					OnDelete: true,
				}
				name := unobservedPlanName(n.Controller, n.Kind, "create-delete", trig, cancel)
				addPlan(PerturbationPlan{
					Name:       name,
					Family:     PerturbationUnobserved,
					Controller: n.Controller,
					Kind:       n.Kind,
					Object:     n.Object,
					Trigger:    trig,
					Cancel:     cancel,
				})

			case n.BeforeExists && n.AfterExists:
				changes := computeMaskedChanges(n.Object, true, n.BeforeLeaves, true, n.AfterLeaves, discovered)
				var cancelOrder []int
				byCancelIdx := make(map[int][]FieldChange)
				for _, fc := range changes {
					j := findClosestFieldCancel(evs, i, n.Object, fc.Path, fc.Before)
					if j < 0 {
						continue
					}
					if _, exists := byCancelIdx[j]; !exists {
						cancelOrder = append(cancelOrder, j)
					}
					byCancelIdx[j] = append(byCancelIdx[j], fc)
				}
				slices.Sort(cancelOrder)
				for _, j := range cancelOrder {
					if evs[j].Writer == n.Controller {
						continue
					}
					fcs := byCancelIdx[j]
					trig := ContentMatcher{
						Object:       n.Object,
						BeforeExists: true,
						AfterExists:  true,
						Changes:      fcs,
					}
					cancel := CancelMatcher{
						Object:   n.Object,
						OnDelete: true,
					}
					var summary string
					if evs[j].AfterExists {
						restored := make([]FieldRestore, len(fcs))
						for k, fc := range fcs {
							restored[k] = FieldRestore{Path: fc.Path, Value: fc.Before}
						}
						cancel.Restored = restored
						summary = summarizeFieldPaths(fcs)
					} else {
						summary = summarizeFieldPaths(fcs) + "-delete"
					}
					name := unobservedPlanName(n.Controller, n.Kind, summary, trig, cancel)
					addPlan(PerturbationPlan{
						Name:       name,
						Family:     PerturbationUnobserved,
						Controller: n.Controller,
						Kind:       n.Kind,
						Object:     n.Object,
						Trigger:    trig,
						Cancel:     cancel,
					})
				}

			case n.BeforeExists && !n.AfterExists:
				j := findClosestRecreate(evs, i, n.Object, n.BeforeLeaves, discovered)
				if j < 0 || evs[j].Writer == n.Controller {
					continue
				}
				changes := computeMaskedChanges(n.Object, true, n.BeforeLeaves, false, nil, discovered)
				restored := make([]FieldRestore, len(changes))
				for k, fc := range changes {
					restored[k] = FieldRestore{Path: fc.Path, Value: fc.Before}
				}
				trig := ContentMatcher{
					Object:       n.Object,
					BeforeExists: true,
					AfterExists:  false,
					Changes:      changes,
				}
				cancel := CancelMatcher{
					Object:   n.Object,
					OnDelete: false,
					Restored: restored,
				}
				name := unobservedPlanName(n.Controller, n.Kind, "delete-recreate", trig, cancel)
				addPlan(PerturbationPlan{
					Name:       name,
					Family:     PerturbationUnobserved,
					Controller: n.Controller,
					Kind:       n.Kind,
					Object:     n.Object,
					Trigger:    trig,
					Cancel:     cancel,
				})
			}
		}
	}

	return plans, report
}

func findVaryingObjectIdentities(traces []*ReferenceTrace) map[keyspace.Object]bool {
	excluded := make(map[keyspace.Object]bool)
	if len(traces) < 2 {
		return excluded
	}
	runSets := make([]map[keyspace.Object]bool, len(traces))
	allObjs := make(map[keyspace.Object]bool)
	for i, tr := range traces {
		s := make(map[keyspace.Object]bool)
		if tr != nil {
			for _, w := range tr.Writes {
				s[w.Object] = true
				allObjs[w.Object] = true
			}
			for _, n := range tr.Notifies {
				s[n.Object] = true
				allObjs[n.Object] = true
			}
		}
		runSets[i] = s
	}
	for obj := range allObjs {
		for _, s := range runSets {
			if !s[obj] {
				excluded[obj] = true
				break
			}
		}
	}
	ref := traces[0]
	for _, tr := range traces[1:] {
		if tr == nil {
			continue
		}
		if len(tr.Writes) == len(ref.Writes) {
			for i := range ref.Writes {
				if tr.Writes[i].Object != ref.Writes[i].Object {
					excluded[ref.Writes[i].Object] = true
					excluded[tr.Writes[i].Object] = true
				}
			}
		}
		if len(tr.Notifies) == len(ref.Notifies) {
			for i := range ref.Notifies {
				if tr.Notifies[i].Object != ref.Notifies[i].Object {
					excluded[ref.Notifies[i].Object] = true
					excluded[tr.Notifies[i].Object] = true
				}
			}
		}
	}
	return excluded
}

func findVaryingLeafPaths(traces []*ReferenceTrace, excluded map[keyspace.Object]bool) map[string]bool {
	discovered := make(map[string]bool)
	if len(traces) < 2 {
		return discovered
	}
	compareLeafMaps := func(obj keyspace.Object, a, b map[string]string) {
		for p, av := range a {
			if isBuiltinMaskedPath(p) {
				continue
			}
			if bv, ok := b[p]; !ok || bv != av {
				discovered[kindPathKey(obj, p)] = true
			}
		}
		for p := range b {
			if isBuiltinMaskedPath(p) {
				continue
			}
			if _, ok := a[p]; !ok {
				discovered[kindPathKey(obj, p)] = true
			}
		}
	}

	type wKey struct {
		controller string
		op         string
		obj        keyspace.Object
	}
	refWrites := make(map[wKey][]RefWriteRecord)
	for _, w := range traces[0].Writes {
		if excluded[w.Object] {
			continue
		}
		k := wKey{w.Controller, w.Op, w.Object}
		refWrites[k] = append(refWrites[k], w)
	}
	for _, tr := range traces[1:] {
		if tr == nil {
			continue
		}
		curWrites := make(map[wKey][]RefWriteRecord)
		for _, w := range tr.Writes {
			if excluded[w.Object] {
				continue
			}
			k := wKey{w.Controller, w.Op, w.Object}
			curWrites[k] = append(curWrites[k], w)
		}
		for k, rw := range refWrites {
			cw := curWrites[k]
			n := min(len(rw), len(cw))
			for i := range n {
				compareLeafMaps(k.obj, rw[i].BeforeLeaves, cw[i].BeforeLeaves)
				compareLeafMaps(k.obj, rw[i].AfterLeaves, cw[i].AfterLeaves)
			}
		}
	}

	type nKey struct {
		controller string
		kind       KindKey
		evType     watchcache.EventType
		obj        keyspace.Object
	}
	refNotifies := make(map[nKey][]RefNotifyRecord)
	for _, n := range traces[0].Notifies {
		if excluded[n.Object] {
			continue
		}
		k := nKey{n.Controller, n.Kind, n.EventType, n.Object}
		refNotifies[k] = append(refNotifies[k], n)
	}
	for _, tr := range traces[1:] {
		if tr == nil {
			continue
		}
		curNotifies := make(map[nKey][]RefNotifyRecord)
		for _, n := range tr.Notifies {
			if excluded[n.Object] {
				continue
			}
			k := nKey{n.Controller, n.Kind, n.EventType, n.Object}
			curNotifies[k] = append(curNotifies[k], n)
		}
		for k, rn := range refNotifies {
			cn := curNotifies[k]
			n := min(len(rn), len(cn))
			for i := range n {
				compareLeafMaps(k.obj, rn[i].BeforeLeaves, cn[i].BeforeLeaves)
				compareLeafMaps(k.obj, rn[i].AfterLeaves, cn[i].AfterLeaves)
			}
		}
	}

	return discovered
}

func findClosestDelete(evs []RefNotifyRecord, afterIdx int, obj keyspace.Object) int {
	for j := afterIdx + 1; j < len(evs); j++ {
		if evs[j].Object == obj && !evs[j].AfterExists {
			return j
		}
	}
	return -1
}

func findClosestFieldCancel(evs []RefNotifyRecord, afterIdx int, obj keyspace.Object, path, wantBefore string) int {
	for j := afterIdx + 1; j < len(evs); j++ {
		if evs[j].Object != obj {
			continue
		}
		if !evs[j].AfterExists {
			return j
		}
		if leafOrAbsent(evs[j].AfterLeaves, path) == wantBefore {
			return j
		}
	}
	return -1
}

func findClosestRecreate(evs []RefNotifyRecord, afterIdx int, obj keyspace.Object, preDeleteLeaves map[string]string, discovered map[string]bool) int {
	for j := afterIdx + 1; j < len(evs); j++ {
		if evs[j].Object != obj || !evs[j].AfterExists {
			continue
		}
		if len(computeMaskedChanges(obj, true, preDeleteLeaves, true, evs[j].AfterLeaves, discovered)) == 0 {
			return j
		}
	}
	return -1
}

func summarizeFieldPaths(changes []FieldChange) string {
	if len(changes) == 0 {
		return "none"
	}
	first := strings.ReplaceAll(changes[0].Path, "/", ".")
	if len(changes) == 1 {
		return first
	}
	return fmt.Sprintf("%s+%d", first, len(changes)-1)
}

func intermediatePlanName(ctrlName, op string, trig ContentMatcher) string {
	h := sha256.New()
	writeLenPrefixedString(h, "intermediate")
	writeLenPrefixedString(h, ctrlName)
	writeLenPrefixedString(h, op)
	writeMatcherHash(h, trig)
	short := hex.EncodeToString(h.Sum(nil))[:12]
	return fmt.Sprintf("intermediate/%s/%s/%s/%s", ctrlName, op, formatObject(trig.Object), short)
}

func unobservedPlanName(ctrlName string, kind KindKey, summary string, trig ContentMatcher, cancel CancelMatcher) string {
	h := sha256.New()
	writeLenPrefixedString(h, "unobserved")
	writeLenPrefixedString(h, ctrlName)
	writeLenPrefixedString(h, kind.String())
	writeMatcherHash(h, trig)
	if cancel.OnDelete {
		writeLenPrefixedString(h, "delete:1")
	} else {
		writeLenPrefixedString(h, "delete:0")
	}
	for _, r := range cancel.Restored {
		writeLenPrefixedString(h, r.Path)
		writeLenPrefixedString(h, r.Value)
	}
	short := hex.EncodeToString(h.Sum(nil))[:12]
	return fmt.Sprintf("unobserved/%s/%s/%s/%s", ctrlName, formatObject(trig.Object), summary, short)
}

func writeMatcherHash(h hash.Hash, m ContentMatcher) {
	writeLenPrefixedString(h, formatObject(m.Object))
	if m.BeforeExists {
		writeLenPrefixedString(h, "b:1")
	} else {
		writeLenPrefixedString(h, "b:0")
	}
	if m.AfterExists {
		writeLenPrefixedString(h, "a:1")
	} else {
		writeLenPrefixedString(h, "a:0")
	}
	for _, c := range m.Changes {
		writeLenPrefixedString(h, c.Path)
		writeLenPrefixedString(h, c.Before)
		writeLenPrefixedString(h, c.After)
	}
}

// ObjectOpBound holds the script-derived per-object upper bounds on controller creates and deletes.
type ObjectOpBound struct {
	MaxCreates int
	MaxDeletes int
}

// ObjectOpCount holds the observed per-object successful controller create-Apply and Delete counts.
type ObjectOpCount struct {
	Creates int
	Deletes int
}

// BoundViolation reports an object whose observed creates or deletes exceeded its script-derived bound.
type BoundViolation struct {
	Object     keyspace.Object
	Creates    int
	MaxCreates int
	Deletes    int
	MaxDeletes int
}

// Error formats v for test failure output.
func (v BoundViolation) Error() string {
	return fmt.Sprintf("object %s exceeded jitter-free bound: creates=%d (max %d), deletes=%d (max %d)",
		formatObject(v.Object), v.Creates, v.MaxCreates, v.Deletes, v.MaxDeletes)
}

// ComputeScriptBounds derives per-object MaxCreates and MaxDeletes from the ordered admin write script.
// All objects start undesired. After each admin write, desired child units (<wl>-0 .. <wl>-(replicas-1))
// are recomputed: false->true increments MaxCreates, true->false increments MaxDeletes, and an admin
// AdminApplyUnit targeting a currently undesired unit increments MaxDeletes by 1.
func ComputeScriptBounds(script []AdminWrite) map[keyspace.Object]ObjectOpBound {
	bounds, _ := computeScriptBoundsAndTransitions(script)
	return bounds
}

func computeScriptBoundsAndTransitions(script []AdminWrite) (map[keyspace.Object]ObjectOpBound, map[keyspace.Object]bool) {
	ordered := slices.Clone(script)
	slices.SortStableFunc(ordered, func(a, b AdminWrite) int {
		if a.AtMs < b.AtMs {
			return -1
		}
		if a.AtMs > b.AtMs {
			return 1
		}
		return 0
	})

	workloads := make(map[string]int64)
	desired := make(map[keyspace.Object]bool)
	bounds := make(map[keyspace.Object]ObjectOpBound)
	desiredToUndesired := make(map[keyspace.Object]bool)

	for _, w := range ordered {
		switch w.Kind {
		case AdminCreateWorkload, AdminUpdateWorkload:
			workloads[w.Name] = max(w.Workload.Replicas, 0)
		case AdminDeleteWorkload:
			delete(workloads, w.Name)
		}

		nextDesired := make(map[keyspace.Object]bool)
		for wlName, replicas := range workloads {
			for i := range int(replicas) {
				uObj := keyspace.Object{
					Group: work.GroupWork,
					Kind:  work.KindUnit,
					Name:  controller.UnitName(wlName, i),
				}
				nextDesired[uObj] = true
			}
		}

		for obj := range nextDesired {
			if !desired[obj] {
				b := bounds[obj]
				b.MaxCreates++
				bounds[obj] = b
			}
		}
		for obj := range desired {
			if !nextDesired[obj] {
				b := bounds[obj]
				b.MaxDeletes++
				bounds[obj] = b
				desiredToUndesired[obj] = true
			}
		}
		desired = nextDesired

		if w.Kind == AdminApplyUnit {
			uObj := keyspace.Object{
				Group: work.GroupWork,
				Kind:  work.KindUnit,
				Name:  w.Name,
			}
			if !desired[uObj] {
				b := bounds[uObj]
				b.MaxDeletes++
				bounds[uObj] = b
			}
		}
	}

	return bounds, desiredToUndesired
}

// EffectiveJitterFreeBounds returns a copy of base with the narrow ADR 0105 +1/+1 zombie
// create/delete allowance applied only when plan is a PerturbationUnobserved plan pausing
// a RoleWorkload controller's work.nayutar/unit watch in a tenant with at least two
// concurrent RoleWorkload controllers, and only for work.nayutar/unit objects that undergo
// at least one desired -> undesired transition in script (with MaxCreates >= 1 and MaxDeletes >= 1).
func EffectiveJitterFreeBounds(
	base map[keyspace.Object]ObjectOpBound,
	script []AdminWrite,
	controllers []ControllerSpec,
	defaultTenant string,
	plan *PerturbationPlan,
) map[keyspace.Object]ObjectOpBound {
	out := maps.Clone(base)
	if !leaderlessUnobservedUnitSlack(controllers, defaultTenant, plan) {
		return out
	}
	_, d2u := computeScriptBoundsAndTransitions(script)
	for obj, b := range out {
		if obj.Group == work.GroupWork && obj.Kind == work.KindUnit && b.MaxCreates >= 1 && b.MaxDeletes >= 1 && d2u[obj] {
			b.MaxCreates++
			b.MaxDeletes++
			out[obj] = b
		}
	}
	return out
}

func leaderlessUnobservedUnitSlack(controllers []ControllerSpec, defaultTenant string, plan *PerturbationPlan) bool {
	if plan == nil || plan.Family != PerturbationUnobserved {
		return false
	}
	if plan.Kind.Group != work.GroupWork || plan.Kind.Kind != work.KindUnit {
		return false
	}
	wlCounts := make(map[string]int)
	var targetTenant string
	foundTarget := false
	for _, sp := range controllers {
		if sp.Role != RoleWorkload {
			continue
		}
		ten := sp.Tenant
		if ten == "" {
			ten = defaultTenant
		}
		if ten == "" {
			continue
		}
		name := sp.Name
		if name == "" {
			name = ControllerWorkload
		}
		if name == plan.Controller {
			if plan.Kind.Tenant != "" && plan.Kind.Tenant != ten {
				return false
			}
			targetTenant = ten
			foundTarget = true
		}
		wlCounts[ten]++
	}
	return foundTarget && wlCounts[targetTenant] >= 2
}

// CheckJitterFreeBounds checks every observed object count against bounds in deterministic object order.
func CheckJitterFreeBounds(
	bounds map[keyspace.Object]ObjectOpBound,
	observed map[keyspace.Object]ObjectOpCount,
) []BoundViolation {
	objs := make([]keyspace.Object, 0, len(observed))
	for obj := range observed {
		objs = append(objs, obj)
	}
	slices.SortFunc(objs, compareObjects)

	var violations []BoundViolation
	for _, obj := range objs {
		obs := observed[obj]
		b := bounds[obj]
		if obs.Creates > b.MaxCreates || obs.Deletes > b.MaxDeletes {
			violations = append(violations, BoundViolation{
				Object:     obj,
				Creates:    obs.Creates,
				MaxCreates: b.MaxCreates,
				Deletes:    obs.Deletes,
				MaxDeletes: b.MaxDeletes,
			})
		}
	}
	return violations
}

func formatObject(obj keyspace.Object) string {
	if obj.Group == "" {
		return obj.Kind + "/" + obj.Name
	}
	return obj.Group + "/" + obj.Kind + "/" + obj.Name
}

func compareObjects(a, b keyspace.Object) int {
	if a.Group != b.Group {
		return strings.Compare(a.Group, b.Group)
	}
	if a.Kind != b.Kind {
		return strings.Compare(a.Kind, b.Kind)
	}
	return strings.Compare(a.Name, b.Name)
}
