// Package k8sdiff provides the canonical comparison oracle, quiescence barriers,
// and Kubernetes v1.37 differential test harness for Nayutar.
package k8sdiff

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// ScenarioClass classifies a differential test scenario as normalized equivalence
// or an intentional specification divergence verified independently on both systems.
type ScenarioClass string

const (
	// ClassEquiv requires Project(K8sResult) == Project(NayutarResult).
	ClassEquiv ScenarioClass = "EQUIV"
	// ClassDivergeSpec requires Project(K8sResult) == ExpectedK8s and Project(NayutarResult) == ExpectedNayutar.
	ClassDivergeSpec ScenarioClass = "DIVERGE-SPEC"

	// K8sRootCACertConfigMapName is the exact ConfigMap name automatically created
	// by Kubernetes in every Namespace. Excluded on the Kubernetes side only.
	K8sRootCACertConfigMapName = "kube-root-ca.crt"
)

// UIDNormalizer maps opaque, non-deterministic identifiers (such as UIDs or
// generated names) to deterministic appearance-order symbolic aliases.
type UIDNormalizer struct {
	prefix string
	seen   map[string]string
}

// NewUIDNormalizer returns a UIDNormalizer emitting aliases "uid-1", "uid-2", ...
func NewUIDNormalizer() *UIDNormalizer {
	return NewAliasNormalizer("uid")
}

// NewAliasNormalizer returns a UIDNormalizer with a custom alias prefix.
func NewAliasNormalizer(prefix string) *UIDNormalizer {
	if prefix == "" {
		prefix = "id"
	}
	return &UIDNormalizer{
		prefix: prefix,
		seen:   make(map[string]string),
	}
}

// Normalize returns the deterministic alias for raw, or "" when raw is empty.
func (n *UIDNormalizer) Normalize(raw string) string {
	if raw == "" {
		return ""
	}
	if alias, ok := n.seen[raw]; ok {
		return alias
	}
	alias := fmt.Sprintf("%s-%d", n.prefix, len(n.seen)+1)
	n.seen[raw] = alias
	return alias
}

// Count returns the number of distinct non-empty raw values observed so far.
func (n *UIDNormalizer) Count() int {
	return len(n.seen)
}

// Reset clears all recorded mappings.
func (n *UIDNormalizer) Reset() {
	clear(n.seen)
}

// TimeTransition captures whether an observed timestamp changed relative to a prior
// observation, abstracting away absolute wall-clock timestamps.
type TimeTransition string

const (
	TimeAbsent         TimeTransition = "absent"
	TimeInitialPresent TimeTransition = "initial"
	TimeUnchanged      TimeTransition = "unchanged"
	TimeChanged        TimeTransition = "changed"
)

// TimeChangePredicate evaluates whether condition/status timestamps changed between
// observations rather than comparing absolute RFC3339 wall-clock values.
type TimeChangePredicate struct{}

// Evaluate compares prev and cur timestamps and returns the canonical transition class.
func (TimeChangePredicate) Evaluate(prev, cur string) TimeTransition {
	if cur == "" {
		return TimeAbsent
	}
	if prev == "" {
		return TimeInitialPresent
	}
	if prev == cur {
		return TimeUnchanged
	}
	return TimeChanged
}

// RevOrderOracle verifies monotonic revision progression and per-key causal order
// without requiring identical raw resourceVersion/revision integers across systems.
type RevOrderOracle struct {
	hasGlobal bool
	lastRev   int64
	byKey     map[string]int64
}

// NewRevOrderOracle constructs an empty RevOrderOracle.
func NewRevOrderOracle() *RevOrderOracle {
	return &RevOrderOracle{
		byKey: make(map[string]int64),
	}
}

// ParseRev parses a positive integer revision or Kubernetes resourceVersion string.
func ParseRev(raw string) (int64, error) {
	if raw == "" {
		return 0, errors.New("k8sdiff: empty revision")
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("k8sdiff: invalid revision %q", raw)
	}
	return n, nil
}

// CheckStrictIncrease verifies that cur > prev.
func CheckStrictIncrease(prev, cur int64) error {
	if cur <= prev {
		return fmt.Errorf("k8sdiff: revision did not strictly increase: prev=%d cur=%d", prev, cur)
	}
	return nil
}

// CheckMonotone verifies that cur >= prev.
func CheckMonotone(prev, cur int64) error {
	if cur < prev {
		return fmt.Errorf("k8sdiff: revision regressed: prev=%d cur=%d", prev, cur)
	}
	return nil
}

// RecordEvent records an object event revision for key and verifies both global
// non-regression and strict per-key monotonicity.
func (o *RevOrderOracle) RecordEvent(key string, rev int64) error {
	if rev < 1 {
		return fmt.Errorf("k8sdiff: event revision for %q must be >= 1, got %d", key, rev)
	}
	if o.hasGlobal && rev < o.lastRev {
		return fmt.Errorf("k8sdiff: stream revision regressed on %q: prev=%d cur=%d", key, o.lastRev, rev)
	}
	if prev, ok := o.byKey[key]; ok && rev <= prev {
		return fmt.Errorf("k8sdiff: per-key revision for %q did not strictly increase: prev=%d cur=%d", key, prev, rev)
	}
	o.hasGlobal = true
	o.lastRev = rev
	o.byKey[key] = rev
	return nil
}

// RecordBookmark records a bookmark revision and verifies it never regresses below
// any previously observed revision.
func (o *RevOrderOracle) RecordBookmark(rev int64) error {
	if rev < 0 {
		return fmt.Errorf("k8sdiff: negative bookmark revision %d", rev)
	}
	if o.hasGlobal && rev < o.lastRev {
		return fmt.Errorf("k8sdiff: bookmark revision regressed: prev=%d cur=%d", o.lastRev, rev)
	}
	o.hasGlobal = true
	o.lastRev = rev
	return nil
}

// CanonicalCondition is the normalized status condition projection.
type CanonicalCondition struct {
	Type            string
	State           string // "true", "false", or "unknown"
	Reason          string
	SinceTransition TimeTransition
}

// CanonicalObject is the normalized projection of a Kubernetes or Nayutar resource.
type CanonicalObject struct {
	Tenant             string
	Group              string
	Kind               string
	Name               string
	UIDAlias           string
	Generation         int64
	ObservedGeneration int64
	Labels             map[string]string
	Data               map[string]string
	OrderedKeys        []string
	Conditions         map[string]CanonicalCondition
	Phase              string
	AssignedNode       string
	Replicas           int64
	CurrentReplicas    int64
	ReadyReplicas      int64
	ExitCode           *int64
}

// CanonicalError is the normalized error outcome of an API operation.
type CanonicalError struct {
	HTTPStatus int
	Category   string
	Code       string
}

// ConnectivityVerdict records one observed (source, target, protocol, port) verdict.
type ConnectivityVerdict struct {
	Source   string
	Target   string
	Protocol string
	Port     int
	Allowed  bool
}

// CanonicalResult is the shared normalized comparison domain across Kubernetes and Nayutar.
type CanonicalResult struct {
	Status     string
	HTTPStatus int
	Error      *CanonicalError
	Object     *CanonicalObject
	Objects    []CanonicalObject
	Matrix     []ConnectivityVerdict
	Flags      map[string]bool
	Counts     map[string]int64
	Notes      map[string]string
}

func cloneObject(o CanonicalObject) CanonicalObject {
	out := o
	if len(o.Labels) > 0 {
		out.Labels = maps.Clone(o.Labels)
	} else {
		out.Labels = nil
	}
	if len(o.Data) > 0 {
		out.Data = maps.Clone(o.Data)
	} else {
		out.Data = nil
	}
	if len(o.OrderedKeys) > 0 {
		out.OrderedKeys = slices.Clone(o.OrderedKeys)
	} else {
		out.OrderedKeys = nil
	}
	if len(o.Conditions) > 0 {
		out.Conditions = maps.Clone(o.Conditions)
	} else {
		out.Conditions = nil
	}
	if o.ExitCode != nil {
		v := *o.ExitCode
		out.ExitCode = &v
	}
	return out
}

// CanonicalizeResult returns a deep copy of r with slice fields sorted in canonical order.
func CanonicalizeResult(r CanonicalResult) CanonicalResult {
	out := CanonicalResult{
		Status:     r.Status,
		HTTPStatus: r.HTTPStatus,
	}
	if r.Error != nil {
		e := *r.Error
		out.Error = &e
	}
	if r.Object != nil {
		o := cloneObject(*r.Object)
		out.Object = &o
	}
	if len(r.Objects) > 0 {
		out.Objects = make([]CanonicalObject, len(r.Objects))
		for i, o := range r.Objects {
			out.Objects[i] = cloneObject(o)
		}
		slices.SortFunc(out.Objects, compareCanonicalObjects)
	}
	if len(r.Matrix) > 0 {
		out.Matrix = slices.Clone(r.Matrix)
		slices.SortFunc(out.Matrix, compareConnectivityVerdicts)
	}
	if len(r.Flags) > 0 {
		out.Flags = maps.Clone(r.Flags)
	}
	if len(r.Counts) > 0 {
		out.Counts = maps.Clone(r.Counts)
	}
	if len(r.Notes) > 0 {
		out.Notes = maps.Clone(r.Notes)
	}
	return out
}

func compareCanonicalObjects(a, b CanonicalObject) int {
	if c := strings.Compare(a.Tenant, b.Tenant); c != 0 {
		return c
	}
	if c := strings.Compare(a.Group, b.Group); c != 0 {
		return c
	}
	if c := strings.Compare(a.Kind, b.Kind); c != 0 {
		return c
	}
	return strings.Compare(a.Name, b.Name)
}

func compareConnectivityVerdicts(a, b ConnectivityVerdict) int {
	if c := strings.Compare(a.Source, b.Source); c != 0 {
		return c
	}
	if c := strings.Compare(a.Target, b.Target); c != 0 {
		return c
	}
	if c := strings.Compare(a.Protocol, b.Protocol); c != 0 {
		return c
	}
	return cmp.Compare(a.Port, b.Port)
}

func diffObject(prefix string, a, b CanonicalObject) []string {
	var diffs []string
	if a.Tenant != b.Tenant {
		diffs = append(diffs, fmt.Sprintf("%s.tenant: %q != %q", prefix, a.Tenant, b.Tenant))
	}
	if a.Group != b.Group {
		diffs = append(diffs, fmt.Sprintf("%s.group: %q != %q", prefix, a.Group, b.Group))
	}
	if a.Kind != b.Kind {
		diffs = append(diffs, fmt.Sprintf("%s.kind: %q != %q", prefix, a.Kind, b.Kind))
	}
	if a.Name != b.Name {
		diffs = append(diffs, fmt.Sprintf("%s.name: %q != %q", prefix, a.Name, b.Name))
	}
	if a.UIDAlias != b.UIDAlias {
		diffs = append(diffs, fmt.Sprintf("%s.uidAlias: %q != %q", prefix, a.UIDAlias, b.UIDAlias))
	}
	if a.Generation != b.Generation {
		diffs = append(diffs, fmt.Sprintf("%s.generation: %d != %d", prefix, a.Generation, b.Generation))
	}
	if a.ObservedGeneration != b.ObservedGeneration {
		diffs = append(diffs, fmt.Sprintf("%s.observedGeneration: %d != %d", prefix, a.ObservedGeneration, b.ObservedGeneration))
	}
	if !maps.Equal(a.Labels, b.Labels) {
		diffs = append(diffs, fmt.Sprintf("%s.labels: %v != %v", prefix, a.Labels, b.Labels))
	}
	if !maps.Equal(a.Data, b.Data) {
		diffs = append(diffs, fmt.Sprintf("%s.data: %v != %v", prefix, a.Data, b.Data))
	}
	if !slices.Equal(a.OrderedKeys, b.OrderedKeys) {
		diffs = append(diffs, fmt.Sprintf("%s.orderedKeys: %v != %v", prefix, a.OrderedKeys, b.OrderedKeys))
	}
	if !maps.Equal(a.Conditions, b.Conditions) {
		diffs = append(diffs, fmt.Sprintf("%s.conditions: %v != %v", prefix, a.Conditions, b.Conditions))
	}
	if a.Phase != b.Phase {
		diffs = append(diffs, fmt.Sprintf("%s.phase: %q != %q", prefix, a.Phase, b.Phase))
	}
	if a.AssignedNode != b.AssignedNode {
		diffs = append(diffs, fmt.Sprintf("%s.assignedNode: %q != %q", prefix, a.AssignedNode, b.AssignedNode))
	}
	if a.Replicas != b.Replicas {
		diffs = append(diffs, fmt.Sprintf("%s.replicas: %d != %d", prefix, a.Replicas, b.Replicas))
	}
	if a.CurrentReplicas != b.CurrentReplicas {
		diffs = append(diffs, fmt.Sprintf("%s.currentReplicas: %d != %d", prefix, a.CurrentReplicas, b.CurrentReplicas))
	}
	if a.ReadyReplicas != b.ReadyReplicas {
		diffs = append(diffs, fmt.Sprintf("%s.readyReplicas: %d != %d", prefix, a.ReadyReplicas, b.ReadyReplicas))
	}
	switch {
	case a.ExitCode == nil && b.ExitCode == nil:
	case a.ExitCode == nil || b.ExitCode == nil:
		diffs = append(diffs, fmt.Sprintf("%s.exitCode: %v != %v", prefix, a.ExitCode, b.ExitCode))
	case *a.ExitCode != *b.ExitCode:
		diffs = append(diffs, fmt.Sprintf("%s.exitCode: %d != %d", prefix, *a.ExitCode, *b.ExitCode))
	}
	return diffs
}

func diffResults(leftLabel, rightLabel string, a, b CanonicalResult) []string {
	ca := CanonicalizeResult(a)
	cb := CanonicalizeResult(b)
	var diffs []string
	if ca.Status != cb.Status {
		diffs = append(diffs, fmt.Sprintf("status: %s=%q vs %s=%q", leftLabel, ca.Status, rightLabel, cb.Status))
	}
	if ca.HTTPStatus != cb.HTTPStatus {
		diffs = append(diffs, fmt.Sprintf("httpStatus: %s=%d vs %s=%d", leftLabel, ca.HTTPStatus, rightLabel, cb.HTTPStatus))
	}
	switch {
	case ca.Error == nil && cb.Error == nil:
	case ca.Error == nil || cb.Error == nil:
		diffs = append(diffs, fmt.Sprintf("error: %s=%+v vs %s=%+v", leftLabel, ca.Error, rightLabel, cb.Error))
	case *ca.Error != *cb.Error:
		diffs = append(diffs, fmt.Sprintf("error: %s=%+v vs %s=%+v", leftLabel, *ca.Error, rightLabel, *cb.Error))
	}
	switch {
	case ca.Object == nil && cb.Object == nil:
	case ca.Object == nil || cb.Object == nil:
		diffs = append(diffs, fmt.Sprintf("object: %s=%+v vs %s=%+v", leftLabel, ca.Object, rightLabel, cb.Object))
	default:
		diffs = append(diffs, diffObject("object", *ca.Object, *cb.Object)...)
	}
	if len(ca.Objects) != len(cb.Objects) {
		diffs = append(diffs, fmt.Sprintf("objects.len: %s=%d vs %s=%d", leftLabel, len(ca.Objects), rightLabel, len(cb.Objects)))
	} else {
		for i := range ca.Objects {
			diffs = append(diffs, diffObject(fmt.Sprintf("objects[%d]", i), ca.Objects[i], cb.Objects[i])...)
		}
	}
	if !slices.Equal(ca.Matrix, cb.Matrix) {
		diffs = append(diffs, fmt.Sprintf("matrix: %s=%+v vs %s=%+v", leftLabel, ca.Matrix, rightLabel, cb.Matrix))
	}
	if !maps.Equal(ca.Flags, cb.Flags) {
		diffs = append(diffs, fmt.Sprintf("flags: %s=%v vs %s=%v", leftLabel, ca.Flags, rightLabel, cb.Flags))
	}
	if !maps.Equal(ca.Counts, cb.Counts) {
		diffs = append(diffs, fmt.Sprintf("counts: %s=%v vs %s=%v", leftLabel, ca.Counts, rightLabel, cb.Counts))
	}
	if !maps.Equal(ca.Notes, cb.Notes) {
		diffs = append(diffs, fmt.Sprintf("notes: %s=%v vs %s=%v", leftLabel, ca.Notes, rightLabel, cb.Notes))
	}
	return diffs
}

// CompareEquiv verifies that Kubernetes and Nayutar produced equivalent normalized results.
func CompareEquiv(scenarioID string, k8sRes, nayutarRes CanonicalResult) error {
	diffs := diffResults("k8s", "nayutar", k8sRes, nayutarRes)
	if len(diffs) == 0 {
		return nil
	}
	return fmt.Errorf("[%s %s] k8s != nayutar:\n  %s", scenarioID, ClassEquiv, strings.Join(diffs, "\n  "))
}

// CompareDivergeSpec verifies an intentional divergence scenario by checking both
// Kubernetes and Nayutar independently against their respective specification expectations.
func CompareDivergeSpec(scenarioID string, k8sRes, wantK8s, nayutarRes, wantNayutar CanonicalResult) error {
	var parts []string
	if d := diffResults("k8s.got", "k8s.want", k8sRes, wantK8s); len(d) > 0 {
		parts = append(parts, "kubernetes expectation mismatch:\n  "+strings.Join(d, "\n  "))
	}
	if d := diffResults("nayutar.got", "nayutar.want", nayutarRes, wantNayutar); len(d) > 0 {
		parts = append(parts, "nayutar expectation mismatch:\n  "+strings.Join(d, "\n  "))
	}
	if len(parts) == 0 {
		return nil
	}
	return fmt.Errorf("[%s %s] %s", scenarioID, ClassDivergeSpec, strings.Join(parts, "\n"))
}

// StreamEventType classifies a normalized event consumed from a raw watch stream.
type StreamEventType string

const (
	StreamAdded    StreamEventType = "ADDED"
	StreamModified StreamEventType = "MODIFIED"
	StreamDeleted  StreamEventType = "DELETED"
	StreamBookmark StreamEventType = "BOOKMARK"
)

// StreamEvent is one raw watch event normalized across Kubernetes and Nayutar streams.
type StreamEvent struct {
	Type             StreamEventType
	Key              string
	Rev              int64
	InitialEventsEnd bool
	Fingerprint      string
}

// WatchOracleExpectation specifies the invariant assertions for VerifyWatchStream.
type WatchOracleExpectation struct {
	ExpectWatchList  bool
	ExpectedInitial  map[string]string
	ExpectedAfter    map[string][]string // "" marks deletion
	ExpectedFinal    map[string]string
	RequireBookmarks bool
}

// VerifyWatchStream checks WatchList initial-set equality (unordered before the
// initial-events-end bookmark), no-loss, no-duplicates, per-key causal order,
// bookmark monotonicity, and final materialized state equality.
func VerifyWatchStream(events []StreamEvent, exp WatchOracleExpectation) error {
	return verifyWatchStream(events, exp, "")
}

// VerifyK8sWatchStream verifies a Kubernetes watch stream while excluding the
// exact kube-root-ca.crt ConfigMap from initial-set, post-initial sequence, and
// final materialized state comparisons. Duplicate, initial-duplicate, revision
// monotonicity, and bookmark checks still apply to every event including
// kube-root-ca.crt.
func VerifyK8sWatchStream(events []StreamEvent, exp WatchOracleExpectation) error {
	return verifyWatchStream(events, exp, K8sRootCACertConfigMapName)
}

// VerifyNayutarWatchStream verifies a Nayutar watch stream without excluding any
// key and fails if kube-root-ca.crt appears in the stream.
func VerifyNayutarWatchStream(events []StreamEvent, exp WatchOracleExpectation) error {
	for i, ev := range events {
		if ev.Type != StreamBookmark && ev.Key == K8sRootCACertConfigMapName {
			return fmt.Errorf("watch event[%d]: unexpected %q in Nayutar stream", i, K8sRootCACertConfigMapName)
		}
	}
	return verifyWatchStream(events, exp, "")
}

// SummarizeK8sWatchStream projects a Kubernetes watch stream to CanonicalResult,
// omitting the exact kube-root-ca.crt ConfigMap from set/sequence comparisons.
func SummarizeK8sWatchStream(events []StreamEvent, expectWatchList bool) CanonicalResult {
	return summarizeWatchStreamWithExclusion(events, expectWatchList, K8sRootCACertConfigMapName)
}

// SummarizeNayutarWatchStream projects a Nayutar watch stream to CanonicalResult
// and fails if kube-root-ca.crt appears in the stream.
func SummarizeNayutarWatchStream(events []StreamEvent, expectWatchList bool) (CanonicalResult, error) {
	for i, ev := range events {
		if ev.Type != StreamBookmark && ev.Key == K8sRootCACertConfigMapName {
			return CanonicalResult{}, fmt.Errorf("watch event[%d]: unexpected %q in Nayutar stream", i, K8sRootCACertConfigMapName)
		}
	}
	return summarizeWatchStreamWithExclusion(events, expectWatchList, ""), nil
}

func summarizeWatchStreamWithExclusion(events []StreamEvent, expectWatchList bool, excludeKey string) CanonicalResult {
	initial := make(map[string]string)
	materialized := make(map[string]string)
	postSeq := make(map[string][]string)
	initialEnded := !expectWatchList
	hasBookmarks := false

	for _, ev := range events {
		switch ev.Type {
		case StreamBookmark:
			hasBookmarks = true
			if ev.InitialEventsEnd {
				initialEnded = true
			}
		case StreamAdded, StreamModified:
			if excludeKey != "" && ev.Key == excludeKey {
				continue
			}
			if !initialEnded {
				initial[ev.Key] = ev.Fingerprint
			} else {
				postSeq[ev.Key] = append(postSeq[ev.Key], ev.Fingerprint)
			}
			materialized[ev.Key] = ev.Fingerprint
		case StreamDeleted:
			if excludeKey != "" && ev.Key == excludeKey {
				continue
			}
			delete(materialized, ev.Key)
			if initialEnded {
				postSeq[ev.Key] = append(postSeq[ev.Key], "<deleted>")
			}
		}
	}

	notes := make(map[string]string, len(postSeq))
	for k, seq := range postSeq {
		notes["seq:"+k] = strings.Join(seq, "->")
	}
	objs := make([]CanonicalObject, 0, len(initial)+len(materialized))
	for k, v := range initial {
		objs = append(objs, CanonicalObject{Name: "init:" + k, Data: map[string]string{"v": v}})
	}
	for k, v := range materialized {
		objs = append(objs, CanonicalObject{Name: "final:" + k, Data: map[string]string{"v": v}})
	}
	return CanonicalResult{
		Status:  "ok",
		Objects: objs,
		Flags:   map[string]bool{"initialEventsEnd": initialEnded, "hasBookmarks": hasBookmarks},
		Notes:   notes,
	}
}

// ProjectK8sListObjects returns a copy of items excluding the exact kube-root-ca.crt entry.
func ProjectK8sListObjects(items []CanonicalObject) []CanonicalObject {
	out := make([]CanonicalObject, 0, len(items))
	for _, item := range items {
		if item.Name == K8sRootCACertConfigMapName {
			continue
		}
		out = append(out, cloneObject(item))
	}
	return out
}

// ProjectNayutarListObjects returns a copy of items and fails if kube-root-ca.crt appears.
func ProjectNayutarListObjects(items []CanonicalObject) ([]CanonicalObject, error) {
	out := make([]CanonicalObject, 0, len(items))
	for _, item := range items {
		if item.Name == K8sRootCACertConfigMapName {
			return nil, fmt.Errorf("k8sdiff: unexpected %q in Nayutar list", K8sRootCACertConfigMapName)
		}
		out = append(out, cloneObject(item))
	}
	return out, nil
}

// NormalizeK8sExpiryError maps an observed Kubernetes watch termination status to
// the shared expiry comparison token.
func NormalizeK8sExpiryError(code int, reason string) CanonicalError {
	if code == 410 && (reason == "Expired" || reason == "Gone" || reason == "") {
		return CanonicalError{HTTPStatus: code, Category: "expired"}
	}
	return CanonicalError{
		HTTPStatus: code,
		Category:   fmt.Sprintf("unexpected:%d:%s", code, reason),
	}
}

// NormalizeNayutarExpiryError maps an observed Nayutar watch termination status
// to the shared expiry comparison token.
func NormalizeNayutarExpiryError(status int, kind string) CanonicalError {
	if status == 410 && kind == "gone" {
		return CanonicalError{HTTPStatus: status, Category: "expired"}
	}
	return CanonicalError{
		HTTPStatus: status,
		Category:   fmt.Sprintf("unexpected:%d:%s", status, kind),
	}
}

// NodeFailureOutcome holds the role-projected node failure quantities (ADR 0061)
// compared between Kubernetes and Nayutar in S31 and S32.
type NodeFailureOutcome struct {
	FailedNodeNoLive bool
	HealthyNodeLive  int64
	Replacements     int64
	EvictionObserved bool
}

// ProjectNodeFailureOutcome projects role-based node failure metrics into the
// shared CanonicalResult Flags and Counts without node-name comparison.
func ProjectNodeFailureOutcome(o NodeFailureOutcome) CanonicalResult {
	return CanonicalResult{
		Flags: map[string]bool{
			"failedNodeNoLive": o.FailedNodeNoLive,
			"evictionObserved": o.EvictionObserved,
		},
		Counts: map[string]int64{
			"healthyNodeLive": o.HealthyNodeLive,
			"replacements":    o.Replacements,
		},
	}
}

func verifyWatchStream(events []StreamEvent, exp WatchOracleExpectation, excludeKey string) error {
	type seenEventKey struct {
		typ StreamEventType
		key string
		rev int64
	}
	seenEvents := make(map[seenEventKey]struct{}, len(events))
	initialSeenKeys := make(map[string]struct{})
	oracle := NewRevOrderOracle()

	initialObserved := make(map[string]string)
	materialized := make(map[string]string)
	postInitial := make(map[string][]string)

	initialEnded := !exp.ExpectWatchList
	initialEndCount := 0
	bookmarkCount := 0
	hasPrevBookmark := false
	var prevBookmarkRev int64

	for i, ev := range events {
		switch ev.Type {
		case StreamBookmark:
			bookmarkCount++
			if ev.Rev < 0 {
				return fmt.Errorf("watch event[%d]: negative bookmark rev %d", i, ev.Rev)
			}
			if hasPrevBookmark && ev.Rev < prevBookmarkRev {
				return fmt.Errorf("watch event[%d]: bookmark revision regressed: prev=%d cur=%d", i, prevBookmarkRev, ev.Rev)
			}
			if err := oracle.RecordBookmark(ev.Rev); err != nil {
				return fmt.Errorf("watch event[%d]: %w", i, err)
			}
			hasPrevBookmark = true
			prevBookmarkRev = ev.Rev
			if ev.InitialEventsEnd {
				initialEndCount++
				if initialEndCount > 1 {
					return fmt.Errorf("watch event[%d]: duplicate initial-events-end bookmark", i)
				}
				initialEnded = true
			}

		case StreamAdded, StreamModified, StreamDeleted:
			if ev.Key == "" {
				return fmt.Errorf("watch event[%d]: empty key for %s", i, ev.Type)
			}
			ek := seenEventKey{typ: ev.Type, key: ev.Key, rev: ev.Rev}
			if _, dup := seenEvents[ek]; dup {
				return fmt.Errorf("watch event[%d]: duplicate event (%s, %s, rev=%d)", i, ev.Type, ev.Key, ev.Rev)
			}
			seenEvents[ek] = struct{}{}
			excluded := excludeKey != "" && ev.Key == excludeKey

			if !initialEnded {
				if ev.Type != StreamAdded {
					return fmt.Errorf("watch event[%d]: unexpected %s before initial-events-end bookmark for %q", i, ev.Type, ev.Key)
				}
				if _, dup := initialSeenKeys[ev.Key]; dup {
					return fmt.Errorf("watch event[%d]: duplicate initial key %q before initial-events-end bookmark", i, ev.Key)
				}
				if ev.Rev < 1 {
					return fmt.Errorf("watch event[%d]: initial event rev for %q must be >= 1, got %d", i, ev.Key, ev.Rev)
				}
				initialSeenKeys[ev.Key] = struct{}{}
				// Initial events in a WatchList snapshot may arrive in arbitrary order; track per-key rev without enforcing cross-key order yet.
				oracle.byKey[ev.Key] = ev.Rev
				if !excluded {
					initialObserved[ev.Key] = ev.Fingerprint
					materialized[ev.Key] = ev.Fingerprint
				}
				continue
			}

			if err := oracle.RecordEvent(ev.Key, ev.Rev); err != nil {
				return fmt.Errorf("watch event[%d]: %w", i, err)
			}
			if excluded {
				continue
			}
			if ev.Type == StreamDeleted {
				delete(materialized, ev.Key)
				postInitial[ev.Key] = append(postInitial[ev.Key], "")
			} else {
				materialized[ev.Key] = ev.Fingerprint
				postInitial[ev.Key] = append(postInitial[ev.Key], ev.Fingerprint)
			}

		default:
			return fmt.Errorf("watch event[%d]: unknown event type %q", i, ev.Type)
		}
	}

	if exp.ExpectWatchList {
		if !initialEnded {
			return errors.New("watch stream never delivered initial-events-end bookmark")
		}
		if !maps.Equal(initialObserved, exp.ExpectedInitial) {
			return fmt.Errorf("watch initial set mismatch: got=%v want=%v", initialObserved, exp.ExpectedInitial)
		}
	}
	if exp.RequireBookmarks && bookmarkCount == 0 {
		return errors.New("watch stream delivered zero bookmarks")
	}
	for key, wantSeq := range exp.ExpectedAfter {
		gotSeq := postInitial[key]
		if !slices.Equal(gotSeq, wantSeq) {
			return fmt.Errorf("watch causal sequence mismatch for %q: got=%v want=%v", key, gotSeq, wantSeq)
		}
	}
	for key, gotSeq := range postInitial {
		if exp.ExpectedAfter != nil {
			if _, expected := exp.ExpectedAfter[key]; !expected {
				return fmt.Errorf("watch delivered unexpected post-initial events for %q: %v", key, gotSeq)
			}
		}
	}
	if exp.ExpectedFinal != nil && !maps.Equal(materialized, exp.ExpectedFinal) {
		return fmt.Errorf("watch final materialized state mismatch: got=%v want=%v", materialized, exp.ExpectedFinal)
	}
	return nil
}
