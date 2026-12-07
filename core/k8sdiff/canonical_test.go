package k8sdiff

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kaikei-e/Nayutar/core/sim"
)

func TestUIDNormalizerAppearanceOrder(t *testing.T) {
	n := NewUIDNormalizer()
	if got := n.Normalize(""); got != "" {
		t.Fatalf("Normalize(\"\") = %q, want empty", got)
	}
	if got := n.Normalize("a-raw-uuid"); got != "uid-1" {
		t.Fatalf("first uid = %q, want uid-1", got)
	}
	if got := n.Normalize("b-raw-uuid"); got != "uid-2" {
		t.Fatalf("second uid = %q, want uid-2", got)
	}
	if got := n.Normalize("a-raw-uuid"); got != "uid-1" {
		t.Fatalf("repeat first uid = %q, want uid-1", got)
	}
	if n.Count() != 2 {
		t.Fatalf("Count() = %d, want 2", n.Count())
	}
	n.Reset()
	if got := n.Normalize("b-raw-uuid"); got != "uid-1" {
		t.Fatalf("after Reset first uid = %q, want uid-1", got)
	}
}

func TestTimeChangePredicate(t *testing.T) {
	var pred TimeChangePredicate
	cases := []struct {
		prev, cur string
		want      TimeTransition
	}{
		{"", "", TimeAbsent},
		{"2026-11-28T00:00:00Z", "", TimeAbsent},
		{"", "2026-11-28T00:00:00Z", TimeInitialPresent},
		{"2026-11-28T00:00:00Z", "2026-11-28T00:00:00Z", TimeUnchanged},
		{"2026-11-28T00:00:00Z", "2026-11-28T00:00:05Z", TimeChanged},
	}
	for _, tc := range cases {
		if got := pred.Evaluate(tc.prev, tc.cur); got != tc.want {
			t.Errorf("Evaluate(%q, %q) = %q, want %q", tc.prev, tc.cur, got, tc.want)
		}
	}
}

func TestRevOrderOracle(t *testing.T) {
	if rev, err := ParseRev("42"); err != nil || rev != 42 {
		t.Fatalf("ParseRev(42) = %d, %v", rev, err)
	}
	if _, err := ParseRev("-1"); err == nil {
		t.Fatal("ParseRev(-1) succeeded")
	}
	if _, err := ParseRev(""); err == nil {
		t.Fatal("ParseRev(\"\") succeeded")
	}
	if err := CheckStrictIncrease(10, 11); err != nil {
		t.Fatalf("CheckStrictIncrease(10, 11): %v", err)
	}
	if err := CheckStrictIncrease(10, 10); err == nil {
		t.Fatal("CheckStrictIncrease(10, 10) succeeded")
	}
	if err := CheckMonotone(10, 10); err != nil {
		t.Fatalf("CheckMonotone(10, 10): %v", err)
	}
	if err := CheckMonotone(10, 9); err == nil {
		t.Fatal("CheckMonotone(10, 9) succeeded")
	}

	o := NewRevOrderOracle()
	if err := o.RecordEvent("ns/a", 10); err != nil {
		t.Fatal(err)
	}
	if err := o.RecordEvent("ns/b", 12); err != nil {
		t.Fatal(err)
	}
	if err := o.RecordBookmark(12); err != nil {
		t.Fatal(err)
	}
	if err := o.RecordEvent("ns/a", 15); err != nil {
		t.Fatal(err)
	}
	if err := o.RecordEvent("ns/a", 15); err == nil {
		t.Fatal("duplicate per-key rev was accepted")
	}
	if err := o.RecordEvent("ns/b", 14); err == nil {
		t.Fatal("regressing global rev was accepted")
	}
	if err := o.RecordBookmark(14); err == nil {
		t.Fatal("regressing bookmark rev was accepted")
	}
}

func TestCompareEquivAndDivergeSpec(t *testing.T) {
	code0 := int64(0)
	k8s := CanonicalResult{
		Status:     "ok",
		HTTPStatus: 200,
		Object: &CanonicalObject{
			Tenant:     "t1",
			Group:      "work.nayutar",
			Kind:       "unit",
			Name:       "u1",
			UIDAlias:   "uid-1",
			Generation: 2,
			Phase:      "succeeded",
			ExitCode:   &code0,
			Conditions: map[string]CanonicalCondition{
				"Ready": {Type: "Ready", State: "true", SinceTransition: TimeChanged},
			},
		},
		Objects: []CanonicalObject{
			{Tenant: "t1", Group: "core", Kind: "configmap", Name: "b"},
			{Tenant: "t1", Group: "core", Kind: "configmap", Name: "a"},
		},
		Matrix: []ConnectivityVerdict{
			{Source: "b", Target: "a", Protocol: "tcp", Port: 8080, Allowed: false},
			{Source: "a", Target: "b", Protocol: "tcp", Port: 8080, Allowed: true},
		},
	}
	nay := CanonicalResult{
		Status:     "ok",
		HTTPStatus: 200,
		Object: &CanonicalObject{
			Tenant:     "t1",
			Group:      "work.nayutar",
			Kind:       "unit",
			Name:       "u1",
			UIDAlias:   "uid-1",
			Generation: 2,
			Phase:      "succeeded",
			ExitCode:   &code0,
			Conditions: map[string]CanonicalCondition{
				"Ready": {Type: "Ready", State: "true", SinceTransition: TimeChanged},
			},
		},
		Objects: []CanonicalObject{
			{Tenant: "t1", Group: "core", Kind: "configmap", Name: "a"},
			{Tenant: "t1", Group: "core", Kind: "configmap", Name: "b"},
		},
		Matrix: []ConnectivityVerdict{
			{Source: "a", Target: "b", Protocol: "tcp", Port: 8080, Allowed: true},
			{Source: "b", Target: "a", Protocol: "tcp", Port: 8080, Allowed: false},
		},
	}
	if err := CompareEquiv("S_TEST", k8s, nay); err != nil {
		t.Fatalf("CompareEquiv failed on equivalent results: %v", err)
	}

	mutated := CanonicalizeResult(nay)
	mutated.Object.Generation = 3
	if err := CompareEquiv("S_TEST", k8s, mutated); err == nil || !strings.Contains(err.Error(), "generation") {
		t.Fatalf("CompareEquiv did not detect generation mismatch: %v", err)
	}

	k8sDiv := CanonicalResult{Status: "ok", HTTPStatus: 200, Flags: map[string]bool{"sharedOwnership": true}}
	nayDiv := CanonicalResult{
		Status:     "conflict",
		HTTPStatus: 409,
		Error:      &CanonicalError{HTTPStatus: 409, Category: "conflict", Code: "K201"},
		Flags:      map[string]bool{"sharedOwnership": false},
	}
	if err := CompareDivergeSpec("S_DIV", k8sDiv, k8sDiv, nayDiv, nayDiv); err != nil {
		t.Fatalf("CompareDivergeSpec failed on matching expectations: %v", err)
	}
	badNay := CanonicalResult{Status: "ok", HTTPStatus: 200, Flags: map[string]bool{"sharedOwnership": true}}
	if err := CompareDivergeSpec("S_DIV", k8sDiv, k8sDiv, badNay, nayDiv); err == nil || !strings.Contains(err.Error(), "nayutar expectation mismatch") {
		t.Fatalf("CompareDivergeSpec did not catch nayutar regression: %v", err)
	}
	badK8s := CanonicalResult{Status: "conflict", HTTPStatus: 409}
	if err := CompareDivergeSpec("S_DIV", badK8s, k8sDiv, nayDiv, nayDiv); err == nil || !strings.Contains(err.Error(), "kubernetes expectation mismatch") {
		t.Fatalf("CompareDivergeSpec did not catch k8s regression: %v", err)
	}
}

func TestWatchStreamOracleValidAndMutations(t *testing.T) {
	// Initial events deliberately arrive out of key order (b before a) before the initial-events-end bookmark.
	valid := []StreamEvent{
		{Type: StreamAdded, Key: "t/b", Rev: 5, Fingerprint: "b1"},
		{Type: StreamAdded, Key: "t/a", Rev: 3, Fingerprint: "a1"},
		{Type: StreamBookmark, Rev: 10, InitialEventsEnd: true},
		{Type: StreamModified, Key: "t/a", Rev: 11, Fingerprint: "a2"},
		{Type: StreamBookmark, Rev: 11},
		{Type: StreamDeleted, Key: "t/b", Rev: 12},
		{Type: StreamAdded, Key: "t/c", Rev: 13, Fingerprint: "c1"},
		{Type: StreamBookmark, Rev: 13},
	}
	exp := WatchOracleExpectation{
		ExpectWatchList: true,
		ExpectedInitial: map[string]string{"t/a": "a1", "t/b": "b1"},
		ExpectedAfter: map[string][]string{
			"t/a": {"a2"},
			"t/b": {""},
			"t/c": {"c1"},
		},
		ExpectedFinal:    map[string]string{"t/a": "a2", "t/c": "c1"},
		RequireBookmarks: true,
	}
	if err := VerifyWatchStream(valid, exp); err != nil {
		t.Fatalf("VerifyWatchStream(valid): %v", err)
	}

	mutations := []struct {
		name   string
		events []StreamEvent
		needle string
	}{
		{
			name:   "missing initial item (loss)",
			events: append([]StreamEvent{valid[0]}, valid[2:]...),
			needle: "initial set mismatch",
		},
		{
			name:   "duplicate initial key",
			events: append([]StreamEvent{valid[0], {Type: StreamAdded, Key: "t/b", Rev: 6, Fingerprint: "b1"}}, valid[1:]...),
			needle: "duplicate initial key",
		},
		{
			name: "duplicate post-initial event",
			events: []StreamEvent{
				valid[0], valid[1], valid[2], valid[3], valid[3], valid[4], valid[5], valid[6], valid[7],
			},
			needle: "duplicate event",
		},
		{
			name: "per-key causal reorder",
			events: []StreamEvent{
				valid[0], valid[1], valid[2],
				{Type: StreamModified, Key: "t/a", Rev: 11, Fingerprint: "a3"},
				{Type: StreamModified, Key: "t/a", Rev: 12, Fingerprint: "a2"},
				{Type: StreamDeleted, Key: "t/b", Rev: 13},
				{Type: StreamAdded, Key: "t/c", Rev: 14, Fingerprint: "c1"},
			},
			needle: "causal sequence mismatch",
		},
		{
			name: "non-monotone bookmark",
			events: []StreamEvent{
				valid[0], valid[1], valid[2], valid[3],
				{Type: StreamBookmark, Rev: 9},
				valid[5], valid[6],
			},
			needle: "bookmark revision regressed",
		},
		{
			name: "missing initial-events-end bookmark",
			events: []StreamEvent{
				valid[0], valid[1],
				{Type: StreamBookmark, Rev: 10, InitialEventsEnd: false},
			},
			needle: "initial-events-end",
		},
		{
			name: "final state diverges from List",
			events: []StreamEvent{
				valid[0], valid[1], valid[2], valid[3], valid[4], valid[5], valid[6],
				{Type: StreamModified, Key: "t/c", Rev: 14, Fingerprint: "c2"},
			},
			needle: "causal sequence mismatch",
		},
	}

	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			err := VerifyWatchStream(tc.events, exp)
			if err == nil {
				t.Fatalf("expected failure containing %q, got nil", tc.needle)
			}
			if !strings.Contains(err.Error(), tc.needle) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.needle)
			}
		})
	}

	// Verify final-state check fires independently when ExpectedAfter is nil.
	expFinalOnly := WatchOracleExpectation{
		ExpectWatchList: true,
		ExpectedInitial: map[string]string{"t/a": "a1", "t/b": "b1"},
		ExpectedFinal:   map[string]string{"t/a": "a2", "t/c": "WRONG"},
	}
	if err := VerifyWatchStream(valid, expFinalOnly); err == nil || !strings.Contains(err.Error(), "final materialized state mismatch") {
		t.Fatalf("final state mismatch not caught: %v", err)
	}
}

func TestK8sRootCACertExclusionADR0059(t *testing.T) {
	expS02 := WatchOracleExpectation{
		ExpectWatchList: true,
		ExpectedInitial: map[string]string{"a": "1", "b": "1"},
		ExpectedAfter: map[string][]string{
			"c": {"1"},
			"a": {"2"},
			"b": {""},
		},
		ExpectedFinal:    map[string]string{"a": "2", "c": "1"},
		RequireBookmarks: true,
	}

	// Case 1: kube-root-ca.crt present in initial set (before initial-events-end).
	withInitialCA := []StreamEvent{
		{Type: StreamAdded, Key: K8sRootCACertConfigMapName, Rev: 2, Fingerprint: ""},
		{Type: StreamAdded, Key: "a", Rev: 3, Fingerprint: "1"},
		{Type: StreamAdded, Key: "b", Rev: 4, Fingerprint: "1"},
		{Type: StreamBookmark, Rev: 5, InitialEventsEnd: true},
		{Type: StreamAdded, Key: "c", Rev: 6, Fingerprint: "1"},
		{Type: StreamModified, Key: "a", Rev: 7, Fingerprint: "2"},
		{Type: StreamDeleted, Key: "b", Rev: 8},
	}
	// Case 2: kube-root-ca.crt arrives after initial-events-end (ADDED and MODIFIED).
	withPostInitialCA := []StreamEvent{
		{Type: StreamAdded, Key: "a", Rev: 3, Fingerprint: "1"},
		{Type: StreamAdded, Key: "b", Rev: 4, Fingerprint: "1"},
		{Type: StreamBookmark, Rev: 5, InitialEventsEnd: true},
		{Type: StreamAdded, Key: K8sRootCACertConfigMapName, Rev: 6, Fingerprint: ""},
		{Type: StreamAdded, Key: "c", Rev: 7, Fingerprint: "1"},
		{Type: StreamModified, Key: K8sRootCACertConfigMapName, Rev: 8, Fingerprint: ""},
		{Type: StreamModified, Key: "a", Rev: 9, Fingerprint: "2"},
		{Type: StreamDeleted, Key: "b", Rev: 10},
	}

	if err := VerifyK8sWatchStream(withInitialCA, expS02); err != nil {
		t.Fatalf("VerifyK8sWatchStream(initial CA): %v", err)
	}
	if err := VerifyK8sWatchStream(withPostInitialCA, expS02); err != nil {
		t.Fatalf("VerifyK8sWatchStream(post-initial CA): %v", err)
	}
	sumInit := SummarizeK8sWatchStream(withInitialCA, true)
	sumPost := SummarizeK8sWatchStream(withPostInitialCA, true)
	if err := CompareEquiv("ADR0059-race", sumInit, sumPost); err != nil {
		t.Fatalf("initial vs post-initial kube-root-ca.crt summaries differ: %v", err)
	}

	// Without exclusion (or via Nayutar entry point), both streams MUST fail.
	if err := VerifyWatchStream(withInitialCA, expS02); err == nil || !strings.Contains(err.Error(), "watch initial set mismatch") {
		t.Fatalf("VerifyWatchStream(initial CA) = %v, want initial set mismatch", err)
	}
	if err := VerifyWatchStream(withPostInitialCA, expS02); err == nil || !strings.Contains(err.Error(), "unexpected post-initial events") {
		t.Fatalf("VerifyWatchStream(post-initial CA) = %v, want unexpected post-initial events", err)
	}
	if err := VerifyNayutarWatchStream(withInitialCA, expS02); err == nil || !strings.Contains(err.Error(), K8sRootCACertConfigMapName) {
		t.Fatalf("VerifyNayutarWatchStream(initial CA) = %v, want rejection", err)
	}
	if err := VerifyNayutarWatchStream(withPostInitialCA, expS02); err == nil || !strings.Contains(err.Error(), K8sRootCACertConfigMapName) {
		t.Fatalf("VerifyNayutarWatchStream(post-initial CA) = %v, want rejection", err)
	}
	if _, err := SummarizeNayutarWatchStream(withInitialCA, true); err == nil || !strings.Contains(err.Error(), K8sRootCACertConfigMapName) {
		t.Fatalf("SummarizeNayutarWatchStream(initial CA) = %v, want rejection", err)
	}

	// S03 empty initial set and S04 post-list watch with kube-root-ca.crt.
	expS03 := WatchOracleExpectation{
		ExpectWatchList:  true,
		ExpectedInitial:  map[string]string{},
		ExpectedAfter:    map[string][]string{"bm-1": {"1"}},
		ExpectedFinal:    map[string]string{"bm-1": "1"},
		RequireBookmarks: true,
	}
	s03Events := []StreamEvent{
		{Type: StreamAdded, Key: K8sRootCACertConfigMapName, Rev: 2, Fingerprint: ""},
		{Type: StreamBookmark, Rev: 3, InitialEventsEnd: true},
		{Type: StreamAdded, Key: "bm-1", Rev: 4, Fingerprint: "1"},
		{Type: StreamBookmark, Rev: 5},
	}
	if err := VerifyK8sWatchStream(s03Events, expS03); err != nil {
		t.Fatalf("VerifyK8sWatchStream(S03): %v", err)
	}
	expS04 := WatchOracleExpectation{
		ExpectWatchList: false,
		ExpectedAfter:   map[string][]string{"seq": {"1", ""}},
		ExpectedFinal:   map[string]string{},
	}
	s04Events := []StreamEvent{
		{Type: StreamAdded, Key: K8sRootCACertConfigMapName, Rev: 2, Fingerprint: ""},
		{Type: StreamAdded, Key: "seq", Rev: 3, Fingerprint: "1"},
		{Type: StreamDeleted, Key: "seq", Rev: 4},
	}
	if err := VerifyK8sWatchStream(s04Events, expS04); err != nil {
		t.Fatalf("VerifyK8sWatchStream(S04): %v", err)
	}

	// Decision 4: revision, bookmark, duplicate, and initial-duplicate checks MUST still fire on kube-root-ca.crt.
	d4Mutations := []struct {
		name   string
		events []StreamEvent
		exp    WatchOracleExpectation
		needle string
	}{
		{
			name: "bookmark regresses below excluded event rev",
			events: []StreamEvent{
				{Type: StreamBookmark, Rev: 5, InitialEventsEnd: true},
				{Type: StreamAdded, Key: K8sRootCACertConfigMapName, Rev: 20, Fingerprint: ""},
				{Type: StreamBookmark, Rev: 10},
				{Type: StreamAdded, Key: "bm-1", Rev: 21, Fingerprint: "1"},
			},
			exp:    expS03,
			needle: "bookmark revision regressed",
		},
		{
			name: "excluded event revision regresses",
			events: []StreamEvent{
				{Type: StreamBookmark, Rev: 5, InitialEventsEnd: true},
				{Type: StreamAdded, Key: "bm-1", Rev: 8, Fingerprint: "1"},
				{Type: StreamAdded, Key: K8sRootCACertConfigMapName, Rev: 3, Fingerprint: ""},
			},
			exp:    expS03,
			needle: "stream revision regressed",
		},
		{
			name: "duplicate excluded post-initial event",
			events: []StreamEvent{
				{Type: StreamBookmark, Rev: 5, InitialEventsEnd: true},
				{Type: StreamAdded, Key: K8sRootCACertConfigMapName, Rev: 7, Fingerprint: ""},
				{Type: StreamAdded, Key: K8sRootCACertConfigMapName, Rev: 7, Fingerprint: ""},
				{Type: StreamAdded, Key: "bm-1", Rev: 8, Fingerprint: "1"},
			},
			exp:    expS03,
			needle: "duplicate event",
		},
		{
			name: "duplicate excluded key in initial set",
			events: []StreamEvent{
				{Type: StreamAdded, Key: K8sRootCACertConfigMapName, Rev: 2, Fingerprint: ""},
				{Type: StreamAdded, Key: K8sRootCACertConfigMapName, Rev: 3, Fingerprint: ""},
				{Type: StreamBookmark, Rev: 5, InitialEventsEnd: true},
				{Type: StreamAdded, Key: "bm-1", Rev: 6, Fingerprint: "1"},
			},
			exp:    expS03,
			needle: "duplicate initial key",
		},
	}
	for _, tc := range d4Mutations {
		t.Run(tc.name, func(t *testing.T) {
			err := VerifyK8sWatchStream(tc.events, tc.exp)
			if err == nil || !strings.Contains(err.Error(), tc.needle) {
				t.Fatalf("VerifyK8sWatchStream(%s) = %v, want substring %q", tc.name, err, tc.needle)
			}
		})
	}

	// S06 list projection entry points.
	kItems := ProjectK8sListObjects([]CanonicalObject{
		{Name: K8sRootCACertConfigMapName},
		{Name: "shared", Data: map[string]string{"owner": "A"}},
	})
	if len(kItems) != 1 || kItems[0].Name != "shared" {
		t.Fatalf("ProjectK8sListObjects = %+v, want only shared", kItems)
	}
	if _, err := ProjectNayutarListObjects([]CanonicalObject{
		{Name: K8sRootCACertConfigMapName},
		{Name: "shared"},
	}); err == nil || !strings.Contains(err.Error(), K8sRootCACertConfigMapName) {
		t.Fatalf("ProjectNayutarListObjects accepted %q: %v", K8sRootCACertConfigMapName, err)
	}
	nItems, err := ProjectNayutarListObjects([]CanonicalObject{{Name: "shared"}})
	if err != nil || len(nItems) != 1 || nItems[0].Name != "shared" {
		t.Fatalf("ProjectNayutarListObjects(valid) = %+v, %v", nItems, err)
	}
}

func TestNormalizeExpiryErrorADR0068(t *testing.T) {
	if got := NormalizeK8sExpiryError(410, "Expired"); got != (CanonicalError{HTTPStatus: 410, Category: "expired"}) {
		t.Fatalf("NormalizeK8sExpiryError(410, Expired) = %+v", got)
	}
	for _, tc := range []struct {
		code   int
		reason string
		want   string
	}{
		{410, "Gone", "unexpected:410:Gone"},
		{410, "", "unexpected:410:"},
		{409, "Conflict", "unexpected:409:Conflict"},
		{400, "Expired", "unexpected:400:Expired"},
	} {
		want := CanonicalError{HTTPStatus: tc.code, Category: tc.want}
		if got := NormalizeK8sExpiryError(tc.code, tc.reason); got != want {
			t.Fatalf("NormalizeK8sExpiryError(%d, %q) = %+v, want %+v", tc.code, tc.reason, got, want)
		}
	}
	if got := NormalizeNayutarExpiryError(410, "gone"); got != (CanonicalError{HTTPStatus: 410, Category: "expired"}) {
		t.Fatalf("NormalizeNayutarExpiryError(410, gone) = %+v", got)
	}
	if got := NormalizeNayutarExpiryError(409, "conflict"); got != (CanonicalError{HTTPStatus: 409, Category: "unexpected:409:conflict"}) {
		t.Fatalf("NormalizeNayutarExpiryError(409, conflict) = %+v", got)
	}
	if got := NormalizeNayutarExpiryError(400, "gone"); got != (CanonicalError{HTTPStatus: 400, Category: "unexpected:400:gone"}) {
		t.Fatalf("NormalizeNayutarExpiryError(400, gone) = %+v", got)
	}
}

func TestTCPProbeClassifierADR0075(t *testing.T) {
	if script := TCPProbeShellScript("10.244.0.9", 8080); !strings.Contains(script, ProbeSentinelOK) || !strings.Contains(script, ProbeSentinelDenied) {
		t.Fatalf("TCPProbeShellScript missing sentinels: %q", script)
	}
	if ok, err := ClassifyTCPProbeOutput(ProbeSentinelOK+"\n", nil); err != nil || !ok {
		t.Fatalf("ClassifyTCPProbeOutput(OK) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := ClassifyTCPProbeOutput(ProbeSentinelDenied+"\n", nil); err != nil || ok {
		t.Fatalf("ClassifyTCPProbeOutput(DENIED) = (%v, %v), want (false, nil)", ok, err)
	}
	if ok, err := ClassifyTCPProbeOutput("", errors.New("spdy dial error")); err == nil || ok {
		t.Fatalf("ClassifyTCPProbeOutput(execErr) = (%v, %v), want (false, err)", ok, err)
	}
	if ok, err := ClassifyTCPProbeOutput(ProbeSentinelDenied+"\n", errors.New("exit status 127")); err == nil || ok {
		t.Fatalf("ClassifyTCPProbeOutput(execErr+denied) = (%v, %v), want (false, err)", ok, err)
	}
	if ok, err := ClassifyTCPProbeOutput("unexpected noise\n", nil); err == nil || ok {
		t.Fatalf("ClassifyTCPProbeOutput(no sentinel) = (%v, %v), want (false, err)", ok, err)
	}
}

func TestProjectNodeFailureOutcomeADR0061(t *testing.T) {
	s31 := ProjectNodeFailureOutcome(NodeFailureOutcome{
		FailedNodeNoLive: true,
		HealthyNodeLive:  1,
		Replacements:     0,
		EvictionObserved: false,
	})
	s32 := ProjectNodeFailureOutcome(NodeFailureOutcome{
		FailedNodeNoLive: true,
		HealthyNodeLive:  1,
		Replacements:     1,
		EvictionObserved: true,
	})
	if err := CompareEquiv("S31-proj", s31, s31); err != nil {
		t.Fatalf("CompareEquiv(S31 identical): %v", err)
	}
	if err := CompareEquiv("S32-proj", s32, s32); err != nil {
		t.Fatalf("CompareEquiv(S32 identical): %v", err)
	}
	if err := CompareEquiv("S31-vs-S32", s31, s32); err == nil || !strings.Contains(err.Error(), "replacements") || !strings.Contains(err.Error(), "evictionObserved") {
		t.Fatalf("CompareEquiv(S31 vs S32) = %v, want replacements and evictionObserved mismatch", err)
	}
	churn := ProjectNodeFailureOutcome(NodeFailureOutcome{
		FailedNodeNoLive: true,
		HealthyNodeLive:  1,
		Replacements:     4,
		EvictionObserved: true,
	})
	if err := CompareEquiv("S32-churn", s32, churn); err == nil || !strings.Contains(err.Error(), "replacements") {
		t.Fatalf("CompareEquiv(S32 vs churn) = %v, want replacements mismatch", err)
	}
}

func TestEventuallyAndConsistentlyWithFakeClock(t *testing.T) {
	t.Run("Eventually converges on FakeClock", func(t *testing.T) {
		clk := sim.NewFakeClock(time.Time{})
		var attempts atomic.Int32
		done := make(chan error, 1)
		go func() {
			done <- Eventually(context.Background(), clk, 5*time.Second, 100*time.Millisecond, func(context.Context) (bool, error) {
				if attempts.Add(1) >= 4 {
					return true, nil
				}
				return false, errors.New("not ready yet")
			})
		}()

		for {
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("Eventually() = %v, want nil", err)
				}
				if attempts.Load() != 4 {
					t.Fatalf("attempts = %d, want 4", attempts.Load())
				}
				return
			default:
				if clk.PendingTimers() >= 2 {
					clk.Advance(100 * time.Millisecond)
				} else {
					runtime.Gosched()
				}
			}
		}
	})

	t.Run("Eventually reports timeout and last error", func(t *testing.T) {
		clk := sim.NewFakeClock(time.Time{})
		done := make(chan error, 1)
		go func() {
			done <- Eventually(context.Background(), clk, 250*time.Millisecond, 100*time.Millisecond, func(context.Context) (bool, error) {
				return false, errors.New("still pending")
			})
		}()

		for {
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), "still pending") {
					t.Fatalf("Eventually() = %v, want timeout with last error", err)
				}
				return
			default:
				if clk.PendingTimers() >= 2 {
					clk.Advance(100 * time.Millisecond)
				} else {
					runtime.Gosched()
				}
			}
		}
	})

	t.Run("Consistently holds across full stability window", func(t *testing.T) {
		clk := sim.NewFakeClock(time.Time{})
		var checks atomic.Int32
		done := make(chan error, 1)
		go func() {
			done <- Consistently(context.Background(), clk, 300*time.Millisecond, 100*time.Millisecond, func(context.Context) (bool, error) {
				checks.Add(1)
				return true, nil
			})
		}()

		for {
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("Consistently() = %v, want nil", err)
				}
				if checks.Load() < 4 {
					t.Fatalf("checks = %d, want >= 4", checks.Load())
				}
				return
			default:
				if clk.PendingTimers() >= 1 {
					clk.Advance(100 * time.Millisecond)
				} else {
					runtime.Gosched()
				}
			}
		}
	})

	t.Run("Consistently fails immediately on mid-window violation", func(t *testing.T) {
		clk := sim.NewFakeClock(time.Time{})
		var checks atomic.Int32
		done := make(chan error, 1)
		go func() {
			done <- Consistently(context.Background(), clk, 500*time.Millisecond, 100*time.Millisecond, func(context.Context) (bool, error) {
				return checks.Add(1) < 3, nil
			})
		}()

		for {
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), "became false") {
					t.Fatalf("Consistently() = %v, want condition became false", err)
				}
				if checks.Load() != 3 {
					t.Fatalf("checks = %d, want 3", checks.Load())
				}
				return
			default:
				if clk.PendingTimers() >= 1 {
					clk.Advance(100 * time.Millisecond)
				} else {
					runtime.Gosched()
				}
			}
		}
	})

	t.Run("ConsistentlyAtLeast enforces minSamples even when each probe exceeds window", func(t *testing.T) {
		clk := sim.NewFakeClock(time.Time{})
		var checks atomic.Int32
		done := make(chan error, 1)
		go func() {
			done <- ConsistentlyAtLeast(context.Background(), clk, 2*time.Second, 200*time.Millisecond, 3, func(context.Context) (bool, error) {
				checks.Add(1)
				// Simulate a slow nc -z -w 1 + kubectl exec probe taking 2.5s (> window).
				clk.Advance(2500 * time.Millisecond)
				return true, nil
			})
		}()

		for {
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("ConsistentlyAtLeast() = %v, want nil", err)
				}
				if checks.Load() != 3 {
					t.Fatalf("checks = %d, want 3", checks.Load())
				}
				return
			default:
				if clk.PendingTimers() >= 1 {
					clk.Advance(200 * time.Millisecond)
				} else {
					runtime.Gosched()
				}
			}
		}
	})

	t.Run("ConsistentlyAtLeast fails immediately on infra error", func(t *testing.T) {
		clk := sim.NewFakeClock(time.Time{})
		var checks atomic.Int32
		done := make(chan error, 1)
		go func() {
			done <- ConsistentlyAtLeast(context.Background(), clk, 2*time.Second, 100*time.Millisecond, 3, func(context.Context) (bool, error) {
				if checks.Add(1) == 2 {
					return false, errors.New("kubectl exec broken")
				}
				return true, nil
			})
		}()

		for {
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), "kubectl exec broken") {
					t.Fatalf("ConsistentlyAtLeast() = %v, want infra error", err)
				}
				if checks.Load() != 2 {
					t.Fatalf("checks = %d, want 2", checks.Load())
				}
				return
			default:
				if clk.PendingTimers() >= 1 {
					clk.Advance(100 * time.Millisecond)
				} else {
					runtime.Gosched()
				}
			}
		}
	})

	t.Run("Consistently enforces minimum probe count when each probe exceeds window", func(t *testing.T) {
		clk := sim.NewFakeClock(time.Time{})
		var checks atomic.Int32
		var starts []time.Time
		done := make(chan error, 1)
		go func() {
			done <- Consistently(context.Background(), clk, 2*time.Second, 200*time.Millisecond, func(context.Context) (bool, error) {
				starts = append(starts, clk.Now())
				checks.Add(1)
				clk.Advance(2500 * time.Millisecond)
				return true, nil
			})
		}()

		for {
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("Consistently() = %v, want nil", err)
				}
				if checks.Load() < 3 {
					t.Fatalf("checks = %d, want >= 3 sequential probes even when each probe exceeds window", checks.Load())
				}
				if span := starts[len(starts)-1].Sub(starts[0]); span < time.Second {
					t.Fatalf("probe start span = %s, want >= 1s", span)
				}
				return
			default:
				if clk.PendingTimers() >= 1 {
					clk.Advance(200 * time.Millisecond)
				} else {
					runtime.Gosched()
				}
			}
		}
	})

	t.Run("Consistently fails immediately when slow second probe becomes false", func(t *testing.T) {
		clk := sim.NewFakeClock(time.Time{})
		var checks atomic.Int32
		done := make(chan error, 1)
		go func() {
			done <- Consistently(context.Background(), clk, 2*time.Second, 200*time.Millisecond, func(context.Context) (bool, error) {
				n := checks.Add(1)
				clk.Advance(2500 * time.Millisecond)
				return n < 2, nil
			})
		}()

		for {
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), "became false") {
					t.Fatalf("Consistently() = %v, want condition became false on second slow probe", err)
				}
				if checks.Load() != 2 {
					t.Fatalf("checks = %d, want 2", checks.Load())
				}
				return
			default:
				if clk.PendingTimers() >= 1 {
					clk.Advance(200 * time.Millisecond)
				} else {
					runtime.Gosched()
				}
			}
		}
	})

	t.Run("Consistently fails immediately when slow second probe errors", func(t *testing.T) {
		clk := sim.NewFakeClock(time.Time{})
		var checks atomic.Int32
		infraErr := errors.New("spdy exec failed")
		done := make(chan error, 1)
		go func() {
			done <- Consistently(context.Background(), clk, 2*time.Second, 200*time.Millisecond, func(context.Context) (bool, error) {
				n := checks.Add(1)
				clk.Advance(2500 * time.Millisecond)
				if n == 2 {
					return false, infraErr
				}
				return true, nil
			})
		}()

		for {
			select {
			case err := <-done:
				if !errors.Is(err, infraErr) {
					t.Fatalf("Consistently() = %v, want %v", err, infraErr)
				}
				if checks.Load() != 2 {
					t.Fatalf("checks = %d, want 2", checks.Load())
				}
				return
			default:
				if clk.PendingTimers() >= 1 {
					clk.Advance(200 * time.Millisecond)
				} else {
					runtime.Gosched()
				}
			}
		}
	})

	t.Run("Consistently honors full window and minimum count on fast probes", func(t *testing.T) {
		clk := sim.NewFakeClock(time.Time{})
		var checks atomic.Int32
		done := make(chan error, 1)
		go func() {
			done <- Consistently(context.Background(), clk, 2*time.Second, 200*time.Millisecond, func(context.Context) (bool, error) {
				checks.Add(1)
				return true, nil
			})
		}()

		for {
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("Consistently() = %v, want nil", err)
				}
				if checks.Load() < 11 {
					t.Fatalf("checks = %d, want >= 11 across 2s/200ms window", checks.Load())
				}
				if elapsed := clk.Now().Sub(time.Time{}); elapsed < 2*time.Second {
					t.Fatalf("elapsed = %s, want >= 2s", elapsed)
				}
				return
			default:
				if clk.PendingTimers() >= 1 {
					clk.Advance(200 * time.Millisecond)
				} else {
					runtime.Gosched()
				}
			}
		}
	})

	t.Run("Consistently returns context error when canceled", func(t *testing.T) {
		clk := sim.NewFakeClock(time.Time{})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var checks atomic.Int32
		err := Consistently(ctx, clk, 2*time.Second, 200*time.Millisecond, func(context.Context) (bool, error) {
			checks.Add(1)
			return true, nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Consistently(canceled) = %v, want context.Canceled", err)
		}
		if checks.Load() != 0 {
			t.Fatalf("checks = %d, want 0", checks.Load())
		}
	})
}
