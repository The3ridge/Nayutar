package leader_test

import (
	"bytes"
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
)

const (
	testPrincipalReconciler = "spiffe://nayutar.local/controller/workload"
	testPrincipalScheduler  = "spiffe://nayutar.local/scheduler/default"
	testPrincipalCompactor  = "spiffe://nayutar.local/gate/gate-1"
	maxSafeInt              = (int64(1) << 53) - 1
)

type faultStore struct {
	store.Store
	getErr   error
	rangeErr error
	txnErr   error
	getCalls int
	txnCalls int
}

func (f *faultStore) Get(ctx context.Context, key string, atRev store.Rev) (store.KV, store.Rev, error) {
	f.getCalls++
	if f.getErr != nil {
		return store.KV{}, 0, f.getErr
	}
	return f.Store.Get(ctx, key, atRev)
}

func (f *faultStore) Range(ctx context.Context, prefix string, atRev store.Rev, limit int, cont string) ([]store.KV, store.Rev, string, error) {
	if f.rangeErr != nil {
		return nil, 0, "", f.rangeErr
	}
	return f.Store.Range(ctx, prefix, atRev, limit, cont)
}

func (f *faultStore) Txn(ctx context.Context, cmps []store.Cmp, ops []store.Op) (bool, store.Rev, error) {
	f.txnCalls++
	if f.txnErr != nil {
		return false, 0, f.txnErr
	}
	return f.Store.Txn(ctx, cmps, ops)
}

func putRaw(t *testing.T, s store.Store, key string, value []byte) store.Rev {
	t.Helper()
	ok, rev, err := s.Txn(context.Background(), nil, []store.Op{
		{Type: store.OpPut, Key: key, Value: value},
	})
	if err != nil || !ok {
		t.Fatalf("putRaw(%s): ok=%t err=%v", key, ok, err)
	}
	return rev
}

func TestRolesAndKeys(t *testing.T) {
	for _, role := range []leader.Role{leader.RoleReconciler, leader.RoleScheduler, leader.RoleCompactor} {
		if err := leader.ValidateRole(role); err != nil {
			t.Fatalf("ValidateRole(%q) = %v, want nil", role, err)
		}
		hb, err := leader.HeartbeatKey(role)
		if err != nil {
			t.Fatalf("HeartbeatKey(%q) = %v", role, err)
		}
		wantHb := "/sys/leaders/" + string(role) + "/heartbeat"
		if hb != wantHb {
			t.Fatalf("HeartbeatKey(%q) = %q, want %q", role, hb, wantHb)
		}
		gotRole, gotSlot, err := leader.ParseKey(hb)
		if err != nil || gotRole != role || gotSlot != leader.SlotHeartbeat {
			t.Fatalf("ParseKey(%q) = (%q, %q, %v)", hb, gotRole, gotSlot, err)
		}

		tm, err := leader.TermKey(role)
		if err != nil {
			t.Fatalf("TermKey(%q) = %v", role, err)
		}
		wantTm := "/sys/leaders/" + string(role) + "/term"
		if tm != wantTm {
			t.Fatalf("TermKey(%q) = %q, want %q", role, tm, wantTm)
		}
		gotRole, gotSlot, err = leader.ParseKey(tm)
		if err != nil || gotRole != role || gotSlot != leader.SlotTerm {
			t.Fatalf("ParseKey(%q) = (%q, %q, %v)", tm, gotRole, gotSlot, err)
		}
	}

	for _, bad := range []leader.Role{"", "live", "node", "RECONCILER", "reconciler-1", "reconciler/term"} {
		if err := leader.ValidateRole(bad); !errors.Is(err, leader.ErrInvalidRole) {
			t.Errorf("ValidateRole(%q) = %v, want ErrInvalidRole", bad, err)
		}
		if _, err := leader.HeartbeatKey(bad); !errors.Is(err, leader.ErrInvalidRole) {
			t.Errorf("HeartbeatKey(%q) = %v, want ErrInvalidRole", bad, err)
		}
		if _, err := leader.TermKey(bad); !errors.Is(err, leader.ErrInvalidRole) {
			t.Errorf("TermKey(%q) = %v, want ErrInvalidRole", bad, err)
		}
	}

	invalidKeys := []string{
		"",
		"/sys/leaders",
		"/sys/leaders/",
		"/sys/leaders/reconciler",
		"/sys/leaders/reconciler/",
		"/sys/leaders/reconciler/heartbeat/",
		"/sys/leaders/reconciler/term/",
		"/sys/leaders/reconciler/heartbeat/extra",
		"/sys/leaders/reconciler/other",
		"/sys/leaders/unknown/term",
		"/sys/leader/reconciler/term",
		"/t/alpha/o/core/configmap/cm",
		"sys/leaders/reconciler/term",
	}
	for _, k := range invalidKeys {
		if _, _, err := leader.ParseKey(k); !errors.Is(err, leader.ErrInvalidKey) {
			t.Errorf("ParseKey(%q) = %v, want ErrInvalidKey", k, err)
		}
	}
	if _, _, err := leader.ParseKey("/sys/leaders/unknown/term"); !errors.Is(err, leader.ErrInvalidRole) {
		t.Errorf("ParseKey unknown role err = %v, want wrapping ErrInvalidRole", err)
	}
}

func TestParseLeaderTermHeader(t *testing.T) {
	if leader.HeaderLeaderTerm != "Nayutar-Leader-Term" {
		t.Fatalf("HeaderLeaderTerm = %q", leader.HeaderLeaderTerm)
	}
	valid := []struct {
		in   []string
		want int64
	}{
		{[]string{"1"}, 1},
		{[]string{"9"}, 9},
		{[]string{"42"}, 42},
		{[]string{"1000000000000"}, 1000000000000},
		{[]string{"9223372036854775807"}, math.MaxInt64},
	}
	for _, tc := range valid {
		got, err := leader.ParseLeaderTermHeader(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseLeaderTermHeader(%v) = (%d, %v), want (%d, nil)", tc.in, got, err, tc.want)
		}
	}

	invalid := [][]string{
		nil,
		{},
		{"1", "2"},
		{"1", "1"},
		{""},
		{"0"},
		{"00"},
		{"01"},
		{"007"},
		{"+1"},
		{"-1"},
		{"-0"},
		{" 1"},
		{"1 "},
		{"\t1"},
		{"1\n"},
		{"1 2"},
		{"1_000"},
		{"1.0"},
		{"1e2"},
		{"0x1"},
		{"abc"},
		{"１"},
		{"9223372036854775808"},
		{"99999999999999999999999999"},
	}
	for _, in := range invalid {
		if got, err := leader.ParseLeaderTermHeader(in); !errors.Is(err, leader.ErrInvalidHeader) {
			t.Errorf("ParseLeaderTermHeader(%q) = (%d, %v), want ErrInvalidHeader", in, got, err)
		}
	}
}

func TestTimingConfigValidate(t *testing.T) {
	def := leader.DefaultTimingConfig()
	wantDef := leader.TimingConfig{
		LeaseDurationMs:          15000,
		RenewDeadlineMs:          10000,
		RetryPeriodMs:            2000,
		ReplicaPublishIntervalMs: 2000,
		ReplicaStaleTimeoutMs:    15000,
	}
	if def != wantDef {
		t.Fatalf("unexpected default timing config: %+v", def)
	}
	if err := def.Validate(); err != nil {
		t.Fatalf("DefaultTimingConfig().Validate() = %v", err)
	}

	valid := []leader.TimingConfig{
		{LeaseDurationMs: 1000, RenewDeadlineMs: 241, RetryPeriodMs: 200, ReplicaPublishIntervalMs: 1, ReplicaStaleTimeoutMs: 4},
		{LeaseDurationMs: 2000, RenewDeadlineMs: 1201, RetryPeriodMs: 1000, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 6001},
		{LeaseDurationMs: 10001, RenewDeadlineMs: 10000, RetryPeriodMs: 2000, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: 600000, RenewDeadlineMs: 599999, RetryPeriodMs: 499999, ReplicaPublishIntervalMs: math.MaxInt64/3 - 1, ReplicaStaleTimeoutMs: (math.MaxInt64/3-1)*3 + 1},
	}
	for _, cfg := range valid {
		if err := cfg.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v, want nil", cfg, err)
		}
	}

	invalid := []leader.TimingConfig{
		{},
		{LeaseDurationMs: 1000, RenewDeadlineMs: 500, RetryPeriodMs: 199, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: 1000, RenewDeadlineMs: 240, RetryPeriodMs: 200, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: 2000, RenewDeadlineMs: 1200, RetryPeriodMs: 1000, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: 2000, RenewDeadlineMs: 1000, RetryPeriodMs: 1000, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: 10000, RenewDeadlineMs: 10000, RetryPeriodMs: 2000, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: 9999, RenewDeadlineMs: 10000, RetryPeriodMs: 2000, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: 999, RenewDeadlineMs: 500, RetryPeriodMs: 200, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: 600001, RenewDeadlineMs: 10000, RetryPeriodMs: 2000, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: 600000, RenewDeadlineMs: 599999, RetryPeriodMs: 500000, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: 600000, RenewDeadlineMs: 599999, RetryPeriodMs: math.MaxInt64, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: math.MaxInt64, RenewDeadlineMs: math.MaxInt64 - 1, RetryPeriodMs: math.MaxInt64 / 2, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: 15000, RenewDeadlineMs: math.MinInt64, RetryPeriodMs: 2000, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: 15000, RenewDeadlineMs: 10000, RetryPeriodMs: math.MinInt64, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: math.MinInt64, RenewDeadlineMs: 10000, RetryPeriodMs: 2000, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: 15000, RenewDeadlineMs: 10000, RetryPeriodMs: 2000, ReplicaPublishIntervalMs: 0, ReplicaStaleTimeoutMs: 0},
		{LeaseDurationMs: 15000, RenewDeadlineMs: 10000, RetryPeriodMs: 2000, ReplicaPublishIntervalMs: 0, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: 15000, RenewDeadlineMs: 10000, RetryPeriodMs: 2000, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 0},
		{LeaseDurationMs: 15000, RenewDeadlineMs: 10000, RetryPeriodMs: 2000, ReplicaPublishIntervalMs: -1, ReplicaStaleTimeoutMs: 15000},
		{LeaseDurationMs: 15000, RenewDeadlineMs: 10000, RetryPeriodMs: 2000, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: -1},
		{LeaseDurationMs: 15000, RenewDeadlineMs: 10000, RetryPeriodMs: 2000, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 6000},
		{LeaseDurationMs: 15000, RenewDeadlineMs: 10000, RetryPeriodMs: 2000, ReplicaPublishIntervalMs: 2000, ReplicaStaleTimeoutMs: 5999},
		{LeaseDurationMs: 15000, RenewDeadlineMs: 10000, RetryPeriodMs: 2000, ReplicaPublishIntervalMs: math.MaxInt64/3 + 1, ReplicaStaleTimeoutMs: math.MaxInt64},
	}
	for _, cfg := range invalid {
		if err := cfg.Validate(); !errors.Is(err, leader.ErrInvalidConfig) {
			t.Errorf("Validate(%+v) = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestCatchUpSatisfiedAndCompactionTarget(t *testing.T) {
	catchUpCases := []struct {
		observed int64
		acquire  int64
		want     bool
	}{
		{0, 0, false},
		{10, 0, false},
		{10, -1, false},
		{0, 1, false},
		{4, 5, false},
		{5, 5, true},
		{6, 5, true},
		{math.MaxInt64, math.MaxInt64, true},
	}
	for _, tc := range catchUpCases {
		if got := leader.CatchUpSatisfied(tc.observed, tc.acquire); got != tc.want {
			t.Errorf("CatchUpSatisfied(%d, %d) = %t, want %t", tc.observed, tc.acquire, got, tc.want)
		}
	}

	compactCases := []struct {
		closed   int64
		retained int64
		want     int64
	}{
		{0, 0, 0},
		{10, 10, 0},
		{10, 20, 0},
		{100, 25, 75},
		{100, 0, 100},
		{100, -5, 100},
		{100, math.MinInt64, 100},
		{-10, -5, 0},
		{math.MinInt64, 0, 0},
		{math.MinInt64, math.MinInt64, 0},
		{math.MaxInt64, 1, math.MaxInt64 - 1},
		{math.MaxInt64, math.MaxInt64, 0},
	}
	for _, tc := range compactCases {
		if got := leader.CompactionTarget(tc.closed, tc.retained); got != tc.want {
			t.Errorf("CompactionTarget(%d, %d) = %d, want %d", tc.closed, tc.retained, got, tc.want)
		}
	}
}

func TestSchemaCodecRoundTripAndRejections(t *testing.T) {
	hb := leader.HeartbeatRecord{
		Holder:          strings.Repeat("h", 128),
		Principal:       strings.Repeat("p", 594),
		TermSeq:         maxSafeInt,
		LeaseDurationMs: 600000,
		UpdatedAtMs:     maxSafeInt,
	}
	rawHb, err := leader.EncodeHeartbeat(hb)
	if err != nil {
		t.Fatalf("EncodeHeartbeat valid max bounds: %v", err)
	}
	if bytes.ContainsAny(rawHb, " \t\r\n") {
		t.Fatalf("EncodeHeartbeat produced whitespace: %s", rawHb)
	}
	gotHb, err := leader.DecodeHeartbeat(rawHb)
	if err != nil || gotHb != hb {
		t.Fatalf("DecodeHeartbeat = (%+v, %v), want (%+v, nil)", gotHb, err, hb)
	}

	minHb := leader.HeartbeatRecord{
		Holder:          "a",
		Principal:       "b",
		TermSeq:         1,
		LeaseDurationMs: 1000,
		UpdatedAtMs:     0,
	}
	rawMinHb, err := leader.EncodeHeartbeat(minHb)
	if err != nil {
		t.Fatalf("EncodeHeartbeat valid min bounds: %v", err)
	}
	if got, err := leader.DecodeHeartbeat(rawMinHb); err != nil || got != minHb {
		t.Fatalf("DecodeHeartbeat(min) = (%+v, %v)", got, err)
	}

	for _, bad := range []leader.HeartbeatRecord{
		{Holder: "", Principal: "p", TermSeq: 1, LeaseDurationMs: 1000, UpdatedAtMs: 0},
		{Holder: strings.Repeat("h", 129), Principal: "p", TermSeq: 1, LeaseDurationMs: 1000, UpdatedAtMs: 0},
		{Holder: "\xff", Principal: "p", TermSeq: 1, LeaseDurationMs: 1000, UpdatedAtMs: 0},
		{Holder: "h", Principal: "", TermSeq: 1, LeaseDurationMs: 1000, UpdatedAtMs: 0},
		{Holder: "h", Principal: strings.Repeat("p", 595), TermSeq: 1, LeaseDurationMs: 1000, UpdatedAtMs: 0},
		{Holder: "h", Principal: "\xfe", TermSeq: 1, LeaseDurationMs: 1000, UpdatedAtMs: 0},
		{Holder: "h", Principal: "p", TermSeq: 0, LeaseDurationMs: 1000, UpdatedAtMs: 0},
		{Holder: "h", Principal: "p", TermSeq: maxSafeInt + 1, LeaseDurationMs: 1000, UpdatedAtMs: 0},
		{Holder: "h", Principal: "p", TermSeq: 1, LeaseDurationMs: 999, UpdatedAtMs: 0},
		{Holder: "h", Principal: "p", TermSeq: 1, LeaseDurationMs: 600001, UpdatedAtMs: 0},
		{Holder: "h", Principal: "p", TermSeq: 1, LeaseDurationMs: 1000, UpdatedAtMs: -1},
		{Holder: "h", Principal: "p", TermSeq: 1, LeaseDurationMs: 1000, UpdatedAtMs: maxSafeInt + 1},
	} {
		if _, err := leader.EncodeHeartbeat(bad); !errors.Is(err, leader.ErrInvalidInput) {
			t.Errorf("EncodeHeartbeat(%+v) = %v, want ErrInvalidInput", bad, err)
		}
	}

	badHbBytes := [][]byte{
		nil,
		[]byte(""),
		[]byte("{not json"),
		append(bytes.Clone(rawMinHb), '\n'),
		bytes.Replace(rawMinHb, []byte(","), []byte(", "), 1),
		bytes.Replace(rawMinHb, []byte(`"a"`), []byte(`"\u0061"`), 1),
		[]byte(`{"$lkal":"0.1","updatedAtMs":0,"holder":"a","leaseDurationMs":1000,"principal":"b","termSeq":1}`),
		[]byte(`{"$lkal":"0.1","extra":1,"holder":"a","leaseDurationMs":1000,"principal":"b","termSeq":1,"updatedAtMs":0}`),
		[]byte(`{"$lkal":"0.1","holder":"a","leaseDurationMs":1000,"principal":"b","termSeq":1}`),
		[]byte(`{"$lkal":"0.1","holder":"a","holder":"a","leaseDurationMs":1000,"principal":"b","termSeq":1,"updatedAtMs":0}`),
		[]byte(`{"$lkal":"0.1","holder":123,"leaseDurationMs":1000,"principal":"b","termSeq":1,"updatedAtMs":0}`),
		bytes.Repeat([]byte(" "), leader.MaxRecordBytes+1),
	}
	for i, raw := range badHbBytes {
		if _, err := leader.DecodeHeartbeat(raw); !errors.Is(err, leader.ErrCorruptRecord) {
			t.Errorf("DecodeHeartbeat case %d: err = %v, want ErrCorruptRecord", i, err)
		}
	}

	for _, st := range []leader.State{leader.StateActive, leader.StateVacant} {
		tr := leader.TermRecord{
			Holder:    "h1",
			Principal: testPrincipalReconciler,
			TermSeq:   7,
			State:     st,
		}
		rawTerm, err := leader.EncodeTerm(tr)
		if err != nil {
			t.Fatalf("EncodeTerm(%s): %v", st, err)
		}
		if bytes.ContainsAny(rawTerm, " \t\r\n") {
			t.Fatalf("EncodeTerm produced whitespace: %s", rawTerm)
		}
		gotTerm, err := leader.DecodeTerm(rawTerm)
		if err != nil || gotTerm != tr {
			t.Fatalf("DecodeTerm(%s) = (%+v, %v), want (%+v, nil)", st, gotTerm, err, tr)
		}
	}

	for _, bad := range []leader.TermRecord{
		{Holder: "", Principal: "p", TermSeq: 1, State: leader.StateActive},
		{Holder: "h", Principal: "", TermSeq: 1, State: leader.StateActive},
		{Holder: "h", Principal: "p", TermSeq: 0, State: leader.StateActive},
		{Holder: "h", Principal: "p", TermSeq: maxSafeInt + 1, State: leader.StateActive},
		{Holder: "h", Principal: "p", TermSeq: 1, State: "other"},
		{Holder: "h", Principal: "p", TermSeq: 1, State: ""},
	} {
		if _, err := leader.EncodeTerm(bad); !errors.Is(err, leader.ErrInvalidInput) {
			t.Errorf("EncodeTerm(%+v) = %v, want ErrInvalidInput", bad, err)
		}
	}

	rawActive, err := leader.EncodeTerm(leader.TermRecord{
		Holder: "a", Principal: "b", TermSeq: 1, State: leader.StateActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	badTermBytes := [][]byte{
		nil,
		[]byte("{}"),
		append(bytes.Clone(rawActive), ' '),
		bytes.Replace(rawActive, []byte(":"), []byte(": "), 1),
		bytes.Replace(rawActive, []byte(`"a"`), []byte(`"\u0061"`), 1),
		[]byte(`{"$lkal":"0.1","termSeq":1,"holder":"a","principal":"b","state":{"$enum":"active"}}`),
		[]byte(`{"$lkal":"0.1","extra":"x","holder":"a","principal":"b","state":{"$enum":"active"},"termSeq":1}`),
		[]byte(`{"$lkal":"0.1","holder":"a","principal":"b","state":{"$enum":"retired"},"termSeq":1}`),
		[]byte(`{"$lkal":"0.1","holder":"a","principal":"b","state":"active","termSeq":1}`),
		bytes.Repeat([]byte("x"), leader.MaxRecordBytes+1),
	}
	for i, raw := range badTermBytes {
		if _, err := leader.DecodeTerm(raw); !errors.Is(err, leader.ErrCorruptRecord) {
			t.Errorf("DecodeTerm case %d: err = %v, want ErrCorruptRecord", i, err)
		}
	}
}

func TestStandbyObserverMonotonicAndIgnoresUpdatedAt(t *testing.T) {
	cfg := leader.DefaultTimingConfig()
	clock := sim.NewFakeClock(sim.DefaultEpoch)
	rng := sim.NewDetRand(42)
	jitter := time.Duration(rng.Int64N(cfg.RetryPeriodMs/4+1)) * time.Millisecond
	if jitter == 0 {
		jitter = 250 * time.Millisecond
	}

	var obs leader.StandbyObserver
	absent := leader.Snapshot{Exists: false, StoreRev: 1}
	if got := obs.EvaluateTakeover(absent, clock.Now(), cfg, jitter); got != leader.TakeoverInitial {
		t.Fatalf("absent takeover = %s, want initial", got)
	}

	// Wildly stale UpdatedAtMs (epoch 0) must never trigger immediate expiry.
	snap1 := leader.Snapshot{
		Exists:          true,
		Heartbeat:       leader.HeartbeatRecord{Holder: "r1", Principal: testPrincipalReconciler, TermSeq: 1, LeaseDurationMs: 15000, UpdatedAtMs: 0},
		HeartbeatModRev: 5,
		Term:            leader.TermRecord{Holder: "r1", Principal: testPrincipalReconciler, TermSeq: 1, State: leader.StateActive},
		TermModRev:      5,
		StoreRev:        5,
	}
	obs.Observe(snap1, clock.Now())
	if got := obs.EvaluateTakeover(snap1, clock.Now(), cfg, jitter); got != leader.TakeoverNone {
		t.Fatalf("fresh active takeover = %s, want none", got)
	}

	clock.Advance(14999 * time.Millisecond)
	if got := obs.EvaluateTakeover(snap1, clock.Now(), cfg, jitter); got != leader.TakeoverNone {
		t.Fatalf("14999ms takeover = %s, want none", got)
	}

	// Heartbeat renewal with UpdatedAtMs far in the future resets timer purely via HeartbeatModRev.
	snap2 := snap1
	snap2.Heartbeat.UpdatedAtMs = maxSafeInt
	snap2.HeartbeatModRev = 6
	snap2.StoreRev = 6
	obs.Observe(snap2, clock.Now())

	clock.Advance(14999 * time.Millisecond)
	// Same HeartbeatModRev with changing StoreRev must not reset lastObservedAt.
	snap2Later := snap2
	snap2Later.StoreRev = 99
	if got := obs.EvaluateTakeover(snap2Later, clock.Now(), cfg, jitter); got != leader.TakeoverNone {
		t.Fatalf("14999ms after renew = %s, want none", got)
	}
	clock.Advance(1 * time.Millisecond)
	if got := obs.EvaluateTakeover(snap2Later, clock.Now(), cfg, jitter); got != leader.TakeoverExpired {
		t.Fatalf("15000ms after renew = %s, want expired", got)
	}

	// Backward synthetic timestamp never triggers takeover.
	if got := obs.EvaluateTakeover(snap2Later, sim.DefaultEpoch, cfg, jitter); got != leader.TakeoverNone {
		t.Fatalf("backward clock = %s, want none", got)
	}

	// Resignation transitions to vacant and obeys vacantJitter.
	vacant := leader.Snapshot{
		Exists:          true,
		Heartbeat:       leader.HeartbeatRecord{Holder: "r1", Principal: testPrincipalReconciler, TermSeq: 2, LeaseDurationMs: 15000, UpdatedAtMs: maxSafeInt},
		HeartbeatModRev: 10,
		Term:            leader.TermRecord{Holder: "r1", Principal: testPrincipalReconciler, TermSeq: 2, State: leader.StateVacant},
		TermModRev:      10,
		StoreRev:        10,
	}
	if got := obs.EvaluateTakeover(vacant, clock.Now(), cfg, jitter); got != leader.TakeoverNone {
		t.Fatalf("vacant before jitter = %s, want none", got)
	}
	clock.Advance(jitter - time.Nanosecond)
	if got := obs.EvaluateTakeover(vacant, clock.Now(), cfg, jitter); got != leader.TakeoverNone {
		t.Fatalf("vacant 1ns before jitter = %s, want none", got)
	}
	clock.Advance(time.Nanosecond)
	if got := obs.EvaluateTakeover(vacant, clock.Now(), cfg, jitter); got != leader.TakeoverVacant {
		t.Fatalf("vacant at jitter = %s, want vacant", got)
	}
	// Negative jitter clamps to zero.
	var obsNeg leader.StandbyObserver
	if got := obsNeg.EvaluateTakeover(vacant, clock.Now(), cfg, -time.Second); got != leader.TakeoverVacant {
		t.Fatalf("vacant with negative jitter = %s, want vacant", got)
	}
	// Direct EvaluateTakeover on uninitialized observer does not expire at elapsed == 0.
	var fresh leader.StandbyObserver
	if got := fresh.EvaluateTakeover(snap1, clock.Now(), cfg, 0); got != leader.TakeoverNone {
		t.Fatalf("uninitialized active observer = %s, want none", got)
	}
	// Zero LeaseDurationMs does not falsely expire active lease.
	clock.Advance(time.Hour)
	if got := fresh.EvaluateTakeover(snap1, clock.Now(), leader.TimingConfig{}, 0); got != leader.TakeoverNone {
		t.Fatalf("zero leaseDurationMs = %s, want none", got)
	}

	// Synthetic TermModRev change without HeartbeatModRev change also resets lastObservedAt.
	var termObs leader.StandbyObserver
	termObs.Observe(snap1, clock.Now())
	clock.Advance(14 * time.Second)
	snapTermOnly := snap1
	snapTermOnly.TermModRev = snap1.TermModRev + 1
	termObs.Observe(snapTermOnly, clock.Now())
	clock.Advance(14 * time.Second)
	if got := termObs.EvaluateTakeover(snapTermOnly, clock.Now(), cfg, jitter); got != leader.TakeoverNone {
		t.Fatalf("term-only rev change should reset timer, got %s", got)
	}
	clock.Advance(1 * time.Second)
	if got := termObs.EvaluateTakeover(snapTermOnly, clock.Now(), cfg, jitter); got != leader.TakeoverExpired {
		t.Fatalf("expected expiry 15s after term-only rev change, got %s", got)
	}

	if leader.TakeoverNone.String() != "none" ||
		leader.TakeoverInitial.String() != "initial" ||
		leader.TakeoverVacant.String() != "vacant" ||
		leader.TakeoverExpired.String() != "expired" {
		t.Fatalf("unexpected TakeoverReason String values")
	}
}

func TestShouldStepDown(t *testing.T) {
	cfg := leader.DefaultTimingConfig()
	base := sim.DefaultEpoch
	if leader.ShouldStepDown(base, base.Add(9999*time.Millisecond+999999*time.Nanosecond), cfg) {
		t.Fatal("stepped down before renewDeadlineMs")
	}
	if !leader.ShouldStepDown(base, base.Add(10000*time.Millisecond), cfg) {
		t.Fatal("did not step down at renewDeadlineMs")
	}
	if !leader.ShouldStepDown(base, base.Add(11000*time.Millisecond), cfg) {
		t.Fatal("did not step down after renewDeadlineMs")
	}
	if leader.ShouldStepDown(base, base.Add(-time.Second), cfg) {
		t.Fatal("stepped down on negative elapsed")
	}
	if !leader.ShouldStepDown(base, base, leader.TimingConfig{RenewDeadlineMs: 0}) {
		t.Fatal("expected fail-closed step-down when RenewDeadlineMs <= 0")
	}
	if leader.ShouldStepDown(base, base.Add(time.Hour), leader.TimingConfig{RenewDeadlineMs: math.MaxInt64}) {
		t.Fatal("overflowed huge RenewDeadlineMs")
	}
}

func TestLifecycleAndSevenInvariants(t *testing.T) {
	ctx := context.Background()
	s := memstore.New()
	// Give two coordinators +/-6h wall-clock offset to verify wall-clock skew is irrelevant.
	clockA := sim.NewFakeClock(sim.DefaultEpoch.Add(-6 * time.Hour))
	clockB := sim.NewFakeClock(sim.DefaultEpoch.Add(6 * time.Hour))
	coordA := leader.NewCoordinator(s, clockA)
	coordB := leader.NewCoordinator(s, clockB)

	// Initial empty snapshot.
	snap, err := coordA.Get(ctx, leader.RoleReconciler)
	if err != nil {
		t.Fatalf("Get empty: %v", err)
	}
	if snap.Exists || snap.StoreRev < 1 {
		t.Fatalf("unexpected empty snapshot: %+v", snap)
	}

	// Theorem 3: absent term rejects writes and CheckTerm without mutating store.
	revBefore, _ := s.CurrentRev(ctx)
	if err := coordA.CheckTerm(ctx, leader.RoleReconciler, 1); !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("CheckTerm on absent = %v, want ErrStaleTerm", err)
	}
	if ok, _, err := coordA.FencedTxn(ctx, leader.RoleReconciler, 1, nil, []store.Op{
		{Type: store.OpPut, Key: "/t/alpha/o/core/configmap/cm1", Value: []byte("v")},
	}); ok || !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("FencedTxn on absent = (%t, %v), want (false, ErrStaleTerm)", ok, err)
	}
	// termRev <= 0 must never match absent key's ModRev 0.
	for _, badRev := range []int64{0, -1, math.MinInt64} {
		if ok, _, err := coordA.FencedTxn(ctx, leader.RoleReconciler, badRev, nil, []store.Op{
			{Type: store.OpPut, Key: "/t/alpha/o/core/configmap/cm0", Value: []byte("v")},
		}); ok || !errors.Is(err, leader.ErrStaleTerm) {
			t.Fatalf("FencedTxn(%d) = (%t, %v), want (false, ErrStaleTerm)", badRev, ok, err)
		}
		if err := coordA.CheckTerm(ctx, leader.RoleReconciler, badRev); !errors.Is(err, leader.ErrStaleTerm) {
			t.Fatalf("CheckTerm(%d) = %v, want ErrStaleTerm", badRev, err)
		}
	}
	if revAfter, _ := s.CurrentRev(ctx); revAfter != revBefore {
		t.Fatalf("store rev changed on rejected writes: %d -> %d", revBefore, revAfter)
	}

	// Theorem 1: initial acquire sets TermSeq=1 and AcquireRev == TermModRev == HeartbeatModRev.
	leaseA, err := coordA.Acquire(ctx, leader.RoleReconciler, "rec-a", testPrincipalReconciler, 15000, 0, 0)
	if err != nil {
		t.Fatalf("Acquire A: %v", err)
	}
	if leaseA.TermSeq != 1 || leaseA.AcquireRev != leaseA.TermModRev || leaseA.HeartbeatModRev != leaseA.TermModRev {
		t.Fatalf("unexpected leaseA: %+v", leaseA)
	}
	if err := coordA.CheckTerm(ctx, leader.RoleReconciler, leaseA.TermModRev); err != nil {
		t.Fatalf("CheckTerm active A: %v", err)
	}

	// Theorem 7: catch-up barrier blocks write until local cache reaches AcquireRev.
	if leader.CatchUpSatisfied(leaseA.AcquireRev-1, leaseA.AcquireRev) {
		t.Fatal("catch-up must not pass below AcquireRev")
	}
	if !leader.CatchUpSatisfied(leaseA.AcquireRev, leaseA.AcquireRev) {
		t.Fatal("catch-up must pass at AcquireRev")
	}

	// Theorem 4: renew advances HeartbeatModRev only; TermModRev and term holder are unchanged (no self-fencing).
	clockA.Advance(2 * time.Second)
	leaseA2, err := coordA.Renew(ctx, leaseA, 15000)
	if err != nil {
		t.Fatalf("Renew A: %v", err)
	}
	if leaseA2.TermModRev != leaseA.TermModRev || leaseA2.AcquireRev != leaseA.TermModRev {
		t.Fatalf("Renew changed TermModRev: %d -> %d", leaseA.TermModRev, leaseA2.TermModRev)
	}
	if leaseA2.HeartbeatModRev <= leaseA.HeartbeatModRev {
		t.Fatalf("Renew did not advance HeartbeatModRev: %d -> %d", leaseA.HeartbeatModRev, leaseA2.HeartbeatModRev)
	}
	if leaseA2.TermSeq != leaseA.TermSeq {
		t.Fatalf("Renew changed TermSeq: %d -> %d", leaseA.TermSeq, leaseA2.TermSeq)
	}

	// In-flight write carrying initial TermModRev still succeeds after Renew (tenant + /sys).
	for _, k := range []string{"/t/alpha/o/core/configmap/cm1", "/sys/subnet-leases/node-1/alpha"} {
		ok, _, err := coordA.FencedTxn(ctx, leader.RoleReconciler, leaseA.TermModRev, nil, []store.Op{
			{Type: store.OpPut, Key: k, Value: []byte("from-a")},
		})
		if err != nil || !ok {
			t.Fatalf("FencedTxn(%s) after renew = (%t, %v), want (true, nil)", k, ok, err)
		}
	}

	// Renew with stale HeartbeatModRev but current TermModRev returns ErrConflict (not ErrStaleTerm).
	if _, err := coordA.Renew(ctx, leaseA, 15000); !errors.Is(err, leader.ErrConflict) || errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("Renew with stale hbRev = %v, want ErrConflict only", err)
	}

	// Resign with stale HeartbeatModRev but current TermModRev returns ErrConflict (not ErrStaleTerm).
	if _, err := coordA.Resign(ctx, leaseA); !errors.Is(err, leader.ErrConflict) || errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("Resign with stale hbRev = %v, want ErrConflict only", err)
	}

	// Theorem 6: takeover requires BOTH matching hbRev and termRev.
	if _, err := coordB.Acquire(ctx, leader.RoleReconciler, "rec-b", testPrincipalReconciler, 15000, leaseA.HeartbeatModRev, leaseA2.TermModRev); !errors.Is(err, leader.ErrConflict) {
		t.Fatalf("takeover with stale hbRev = %v, want ErrConflict", err)
	}
	if _, err := coordB.Acquire(ctx, leader.RoleReconciler, "rec-b", testPrincipalReconciler, 15000, leaseA2.HeartbeatModRev, leaseA2.TermModRev-1); !errors.Is(err, leader.ErrConflict) {
		t.Fatalf("takeover with stale termRev = %v, want ErrConflict", err)
	}

	// Takeover succeeds with exact (hbRev, termRev); TermModRev strictly increases.
	leaseB, err := coordB.Acquire(ctx, leader.RoleReconciler, "rec-b", testPrincipalReconciler, 15000, leaseA2.HeartbeatModRev, leaseA2.TermModRev)
	if err != nil {
		t.Fatalf("takeover B: %v", err)
	}
	if leaseB.TermModRev <= leaseA2.TermModRev || leaseB.TermSeq != 2 || leaseB.AcquireRev != leaseB.TermModRev {
		t.Fatalf("unexpected leaseB: %+v (prev termModRev=%d)", leaseB, leaseA2.TermModRev)
	}

	// Theorem 2 & 3: old leader A is completely fenced on tenant writes, /sys writes, CheckTerm, Renew, and Resign.
	revBefore, _ = s.CurrentRev(ctx)
	for _, k := range []string{"/t/alpha/o/core/configmap/cm1", "/sys/subnet-leases/node-1/alpha"} {
		ok, _, err := coordA.FencedTxn(ctx, leader.RoleReconciler, leaseA2.TermModRev, nil, []store.Op{
			{Type: store.OpPut, Key: k, Value: []byte("zombie-a")},
		})
		if ok || !errors.Is(err, leader.ErrStaleTerm) {
			t.Fatalf("stale A FencedTxn(%s) = (%t, %v), want (false, ErrStaleTerm)", k, ok, err)
		}
	}
	if err := coordA.CheckTerm(ctx, leader.RoleReconciler, leaseA2.TermModRev); !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("stale A CheckTerm = %v, want ErrStaleTerm", err)
	}
	if _, err := coordA.Renew(ctx, leaseA2, 15000); !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("stale A Renew = %v, want ErrStaleTerm", err)
	}
	if _, err := coordA.Resign(ctx, leaseA2); !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("stale A Resign = %v, want ErrStaleTerm", err)
	}
	if revAfter, _ := s.CurrentRev(ctx); revAfter != revBefore {
		t.Fatalf("stale A mutated store rev: %d -> %d", revBefore, revAfter)
	}

	// Only leaseB is active for RoleReconciler.
	activeCount := 0
	for r := int64(1); r <= leaseB.TermModRev+2; r++ {
		if coordB.CheckTerm(ctx, leader.RoleReconciler, r) == nil {
			activeCount++
			if r != leaseB.TermModRev {
				t.Fatalf("unexpected active termRev %d, want %d", r, leaseB.TermModRev)
			}
		}
	}
	if activeCount != 1 {
		t.Fatalf("activeCount = %d, want 1", activeCount)
	}

	// Roles are independent: scheduler and compactor can be acquired alongside reconciler.
	leaseSched, err := coordA.Acquire(ctx, leader.RoleScheduler, "sched-a", testPrincipalScheduler, 15000, 0, 0)
	if err != nil {
		t.Fatalf("Acquire scheduler: %v", err)
	}
	leaseComp, err := coordB.Acquire(ctx, leader.RoleCompactor, "gate-1", testPrincipalCompactor, 15000, 0, 0)
	if err != nil {
		t.Fatalf("Acquire compactor: %v", err)
	}
	if err := coordB.CheckTerm(ctx, leader.RoleReconciler, leaseB.TermModRev); err != nil {
		t.Fatalf("reconciler term disturbed by other roles: %v", err)
	}
	if err := coordA.CheckTerm(ctx, leader.RoleScheduler, leaseSched.TermModRev); err != nil {
		t.Fatalf("scheduler CheckTerm: %v", err)
	}
	if err := coordB.CheckTerm(ctx, leader.RoleCompactor, leaseComp.TermModRev); err != nil {
		t.Fatalf("compactor CheckTerm: %v", err)
	}

	// Theorem 5: Resign advances both heartbeat and term to TermSeq+1 with state=vacant and invalidates prior term.
	resignRev, err := coordB.Resign(ctx, leaseB)
	if err != nil {
		t.Fatalf("Resign B: %v", err)
	}
	if resignRev <= leaseB.TermModRev {
		t.Fatalf("resignRev %d not strictly greater than %d", resignRev, leaseB.TermModRev)
	}
	snapVac, err := coordA.Get(ctx, leader.RoleReconciler)
	if err != nil {
		t.Fatalf("Get after resign: %v", err)
	}
	if !snapVac.Exists || snapVac.Term.State != leader.StateVacant || snapVac.Term.TermSeq != 3 || snapVac.Heartbeat.TermSeq != 3 {
		t.Fatalf("unexpected vacant snapshot: %+v", snapVac)
	}
	if snapVac.TermModRev != resignRev || snapVac.HeartbeatModRev != resignRev {
		t.Fatalf("resign mod revs mismatch: hb=%d term=%d want=%d", snapVac.HeartbeatModRev, snapVac.TermModRev, resignRev)
	}
	// Prior term and vacant resignRev are both rejected by CheckTerm.
	if err := coordB.CheckTerm(ctx, leader.RoleReconciler, leaseB.TermModRev); !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("CheckTerm old after resign = %v, want ErrStaleTerm", err)
	}
	if err := coordB.CheckTerm(ctx, leader.RoleReconciler, resignRev); !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("CheckTerm resignRev(vacant) = %v, want ErrStaleTerm", err)
	}
	revBefore, _ = s.CurrentRev(ctx)
	if ok, _, err := coordB.FencedTxn(ctx, leader.RoleReconciler, leaseB.TermModRev, nil, []store.Op{
		{Type: store.OpPut, Key: "/t/alpha/o/core/configmap/cm2", Value: []byte("after-resign")},
	}); ok || !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("FencedTxn after resign = (%t, %v), want (false, ErrStaleTerm)", ok, err)
	}
	// FencedTxn with cmps == nil targeting the vacant resignRev must reject with ErrStaleTerm without mutating store.
	for name, c := range map[string]*leader.Coordinator{"resigner": coordB, "fresh": leader.NewCoordinator(s, clockA)} {
		ok, _, err := c.FencedTxn(ctx, leader.RoleReconciler, resignRev, nil, []store.Op{
			{Type: store.OpPut, Key: "/t/alpha/o/core/configmap/vacant-write", Value: []byte("bad")},
		})
		if ok || !errors.Is(err, leader.ErrStaleTerm) {
			t.Fatalf("%s FencedTxn(resignRev, nil) = (%t, %v), want (false, ErrStaleTerm)", name, ok, err)
		}
	}
	// A failing FencedTxn targeting the vacant resignRev itself reports ErrStaleTerm (not plain conflict).
	if ok, _, err := coordB.FencedTxn(ctx, leader.RoleReconciler, resignRev,
		[]store.Cmp{{Key: "/t/alpha/o/core/configmap/missing", Op: store.CmpEqual, ModRev: 999}},
		[]store.Op{{Type: store.OpPut, Key: "/t/alpha/o/core/configmap/cm2", Value: []byte("x")}},
	); ok || !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("FencedTxn on vacant resignRev with conflict = (%t, %v), want (false, ErrStaleTerm)", ok, err)
	}
	// Vacant-term Renew and Resign (using resignRev) must fail closed with ErrStaleTerm.
	vacantLease := leader.Lease{
		Role:            leader.RoleReconciler,
		Holder:          leaseB.Holder,
		Principal:       leaseB.Principal,
		TermSeq:         3,
		HeartbeatModRev: resignRev,
		TermModRev:      resignRev,
		AcquireRev:      resignRev,
	}
	for name, c := range map[string]*leader.Coordinator{"resigner": coordB, "fresh": leader.NewCoordinator(s, clockA)} {
		if _, err := c.Renew(ctx, vacantLease, 15000); !errors.Is(err, leader.ErrStaleTerm) {
			t.Fatalf("%s Renew on vacant resignRev = %v, want ErrStaleTerm", name, err)
		}
		if _, err := c.Resign(ctx, vacantLease); !errors.Is(err, leader.ErrStaleTerm) {
			t.Fatalf("%s Resign on vacant resignRev = %v, want ErrStaleTerm", name, err)
		}
	}
	if _, err := coordB.Renew(ctx, leaseB, 15000); !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("Renew after resign = %v, want ErrStaleTerm", err)
	}
	if _, err := coordB.Resign(ctx, leaseB); !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("second Resign = %v, want ErrStaleTerm", err)
	}
	if revAfter, _ := s.CurrentRev(ctx); revAfter != revBefore {
		t.Fatalf("post-resign calls mutated store rev: %d -> %d", revBefore, revAfter)
	}

	// Zero active term revs while vacant.
	for r := int64(1); r <= resignRev+2; r++ {
		if coordA.CheckTerm(ctx, leader.RoleReconciler, r) == nil {
			t.Fatalf("termRev %d reported active while vacant", r)
		}
	}

	// Immediate takeover from vacant snapshot advances TermModRev and TermSeq=4.
	leaseA3, err := coordA.Acquire(ctx, leader.RoleReconciler, "rec-a", testPrincipalReconciler, 15000, snapVac.HeartbeatModRev, snapVac.TermModRev)
	if err != nil {
		t.Fatalf("Acquire from vacant: %v", err)
	}
	if leaseA3.TermModRev <= resignRev || leaseA3.TermSeq != 4 {
		t.Fatalf("unexpected leaseA3: %+v", leaseA3)
	}
}

func TestConcurrentAcquireAndTakeoverRace(t *testing.T) {
	ctx := context.Background()
	const workers = 8
	for round := range 20 {
		s := memstore.New()
		clock := sim.NewFakeClock(sim.DefaultEpoch)
		coord := leader.NewCoordinator(s, clock)

		start := make(chan struct{})
		results := make(chan leader.Lease, workers)
		errs := make(chan error, workers)
		var wg sync.WaitGroup
		for i := range workers {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				<-start
				l, err := coord.Acquire(ctx, leader.RoleScheduler, "sched-"+string(rune('a'+id)), testPrincipalScheduler, 15000, 0, 0)
				if err != nil {
					errs <- err
					return
				}
				results <- l
			}(i)
		}
		close(start)
		wg.Wait()
		close(results)
		close(errs)

		var wins []leader.Lease
		for l := range results {
			wins = append(wins, l)
		}
		if len(wins) != 1 {
			t.Fatalf("round %d initial acquire winners = %d, want 1", round, len(wins))
		}
		for err := range errs {
			if !errors.Is(err, leader.ErrConflict) {
				t.Fatalf("round %d loser err = %v, want ErrConflict", round, err)
			}
		}

		// Now race takeover against the sole winner.
		winner := wins[0]
		if round%2 == 1 {
			if _, err := coord.Resign(ctx, winner); err != nil {
				t.Fatalf("round %d resign: %v", round, err)
			}
		} else {
			if _, err := coord.Renew(ctx, winner, 15000); err != nil {
				t.Fatalf("round %d renew: %v", round, err)
			}
		}
		snap, err := coord.Get(ctx, leader.RoleScheduler)
		if err != nil {
			t.Fatalf("round %d get: %v", round, err)
		}

		start2 := make(chan struct{})
		results2 := make(chan leader.Lease, workers)
		errs2 := make(chan error, workers)
		for i := range workers {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				<-start2
				l, err := coord.Acquire(ctx, leader.RoleScheduler, "take-"+string(rune('a'+id)), testPrincipalScheduler, 15000, snap.HeartbeatModRev, snap.TermModRev)
				if err != nil {
					errs2 <- err
					return
				}
				results2 <- l
			}(i)
		}
		close(start2)
		wg.Wait()
		close(results2)
		close(errs2)

		var wins2 []leader.Lease
		for l := range results2 {
			wins2 = append(wins2, l)
		}
		if len(wins2) != 1 {
			t.Fatalf("round %d takeover winners = %d, want 1", round, len(wins2))
		}
		for err := range errs2 {
			if !errors.Is(err, leader.ErrConflict) {
				t.Fatalf("round %d takeover loser err = %v, want ErrConflict", round, err)
			}
		}
		after, err := coord.Get(ctx, leader.RoleScheduler)
		if err != nil {
			t.Fatalf("round %d get after takeover: %v", round, err)
		}
		if after.Term.Holder != wins2[0].Holder || after.TermModRev != wins2[0].TermModRev || after.Term.TermSeq != snap.Term.TermSeq+1 {
			t.Fatalf("round %d mismatch after takeover: snap=%+v win=%+v", round, after, wins2[0])
		}
	}
}

func TestFencedTxnAndErrorSeparation(t *testing.T) {
	ctx := context.Background()
	base := memstore.New()
	fs := &faultStore{Store: base}
	clock := sim.NewFakeClock(sim.DefaultEpoch)
	coord := leader.NewCoordinator(fs, clock)

	lease, err := coord.Acquire(ctx, leader.RoleReconciler, "rec-1", testPrincipalReconciler, 15000, 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Reject any FencedTxn op touching /sys/leaders/*.
	revBefore, _ := base.CurrentRev(ctx)
	for _, op := range []store.Op{
		{Type: store.OpPut, Key: "/sys/leaders/reconciler/term", Value: []byte("x")},
		{Type: store.OpDelete, Key: "/sys/leaders/reconciler/term"},
		{Type: store.OpPut, Key: "/sys/leaders/reconciler/heartbeat", Value: []byte("x")},
		{Type: store.OpPut, Key: "/sys/leaders/scheduler/term", Value: []byte("x")},
		{Type: store.OpDelete, Key: "/sys/leaders/"},
	} {
		ok, _, err := coord.FencedTxn(ctx, leader.RoleReconciler, lease.TermModRev, nil, []store.Op{op})
		if ok || !errors.Is(err, leader.ErrInvalidInput) {
			t.Fatalf("FencedTxn(%+v) = (%t, %v), want (false, ErrInvalidInput)", op, ok, err)
		}
	}
	if revAfter, _ := base.CurrentRev(ctx); revAfter != revBefore {
		t.Fatalf("rejected leader-prefix FencedTxn mutated store rev: %d -> %d", revBefore, revAfter)
	}

	// Steady-state memo hit incurs zero extra Get RPCs; peer coordinator incurs one Get then zero.
	fs.getCalls = 0
	if ok, _, err := coord.FencedTxn(ctx, leader.RoleReconciler, lease.TermModRev, nil, []store.Op{
		{Type: store.OpPut, Key: "/t/alpha/o/core/configmap/memo1", Value: []byte("v")},
	}); err != nil || !ok {
		t.Fatalf("memoized FencedTxn = (%t, %v)", ok, err)
	}
	if fs.getCalls != 0 {
		t.Fatalf("memoized FencedTxn issued %d Get calls, want 0", fs.getCalls)
	}
	peerCoord := leader.NewCoordinator(fs, clock)
	for i := range 2 {
		if ok, _, err := peerCoord.FencedTxn(ctx, leader.RoleReconciler, lease.TermModRev, nil, []store.Op{
			{Type: store.OpPut, Key: "/t/alpha/o/core/configmap/memo2", Value: []byte("v")},
		}); err != nil || !ok {
			t.Fatalf("peer FencedTxn[%d] = (%t, %v)", i, ok, err)
		}
	}
	if fs.getCalls != 1 {
		t.Fatalf("peer FencedTxn issued %d Get calls across 2 writes, want 1", fs.getCalls)
	}

	// Non-holder Renew/Resign hijack attempts fail closed with ErrStaleTerm on both memo-hit and memo-miss coordinators.
	badIdentityLeases := []struct {
		name  string
		lease leader.Lease
	}{
		{"wrong-holder", leader.Lease{Role: lease.Role, Holder: "rec-2", Principal: lease.Principal, TermSeq: lease.TermSeq, HeartbeatModRev: lease.HeartbeatModRev, TermModRev: lease.TermModRev, AcquireRev: lease.AcquireRev}},
		{"wrong-principal", leader.Lease{Role: lease.Role, Holder: lease.Holder, Principal: "spiffe://nayutar.local/controller/other", TermSeq: lease.TermSeq, HeartbeatModRev: lease.HeartbeatModRev, TermModRev: lease.TermModRev, AcquireRev: lease.AcquireRev}},
		{"wrong-termSeq", leader.Lease{Role: lease.Role, Holder: lease.Holder, Principal: lease.Principal, TermSeq: lease.TermSeq + 1, HeartbeatModRev: lease.HeartbeatModRev, TermModRev: lease.TermModRev, AcquireRev: lease.AcquireRev}},
	}
	revBefore, _ = base.CurrentRev(ctx)
	for _, tc := range badIdentityLeases {
		for _, c := range []*leader.Coordinator{coord, leader.NewCoordinator(fs, clock)} {
			if _, err := c.Renew(ctx, tc.lease, 15000); !errors.Is(err, leader.ErrStaleTerm) {
				t.Fatalf("Renew(%s) = %v, want ErrStaleTerm", tc.name, err)
			}
			if _, err := c.Resign(ctx, tc.lease); !errors.Is(err, leader.ErrStaleTerm) {
				t.Fatalf("Resign(%s) = %v, want ErrStaleTerm", tc.name, err)
			}
		}
	}
	if revAfter, _ := base.CurrentRev(ctx); revAfter != revBefore {
		t.Fatalf("hijack Renew/Resign mutated store rev: %d -> %d", revBefore, revAfter)
	}

	// Bogus future termRev check does not evict the valid memoized active term.
	if ok, _, err := coord.FencedTxn(ctx, leader.RoleReconciler, lease.TermModRev+100, nil, []store.Op{
		{Type: store.OpPut, Key: "/t/alpha/o/core/configmap/future", Value: []byte("v")},
	}); ok || !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("future termRev FencedTxn = (%t, %v), want (false, ErrStaleTerm)", ok, err)
	}
	fs.getCalls = 0
	if ok, _, err := coord.FencedTxn(ctx, leader.RoleReconciler, lease.TermModRev, nil, []store.Op{
		{Type: store.OpPut, Key: "/t/alpha/o/core/configmap/after-future", Value: []byte("v")},
	}); err != nil || !ok || fs.getCalls != 0 {
		t.Fatalf("memo evicted by future termRev: ok=%t err=%v getCalls=%d", ok, err, fs.getCalls)
	}

	// Ordinary CAS conflict when term is still active: returns (false, rev, nil), without mutating caller slice.
	callerCmps := make([]store.Cmp, 1, 4)
	callerCmps[0] = store.Cmp{Key: "/t/alpha/o/core/configmap/cm1", Op: store.CmpEqual, ModRev: 999}
	ok, rev, err := coord.FencedTxn(ctx, leader.RoleReconciler, lease.TermModRev, callerCmps, []store.Op{
		{Type: store.OpPut, Key: "/t/alpha/o/core/configmap/cm1", Value: []byte("v")},
	})
	if err != nil || ok || rev < 1 {
		t.Fatalf("ordinary CAS conflict = (%t, %d, %v), want (false, >0, nil)", ok, rev, err)
	}
	if len(callerCmps) != 1 || callerCmps[0].Key != "/t/alpha/o/core/configmap/cm1" {
		t.Fatalf("caller cmps slice mutated: %+v", callerCmps)
	}

	// Read failure during post-conflict quorum Get must NOT be masked as ErrStaleTerm or nil conflict.
	errReadBoom := errors.New("injected quorum read failure")
	fs.getErr = errReadBoom
	ok, _, err = coord.FencedTxn(ctx, leader.RoleReconciler, lease.TermModRev, callerCmps, []store.Op{
		{Type: store.OpPut, Key: "/t/alpha/o/core/configmap/cm1", Value: []byte("v")},
	})
	if ok || !errors.Is(err, errReadBoom) || errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("FencedTxn read failure = (%t, %v), want errReadBoom (not ErrStaleTerm)", ok, err)
	}
	// CheckTerm, Renew, and Resign also surface quorum read failures without falsely returning ErrStaleTerm.
	if err := coord.CheckTerm(ctx, leader.RoleReconciler, lease.TermModRev); !errors.Is(err, errReadBoom) || errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("CheckTerm read failure = %v, want errReadBoom", err)
	}
	staleHbLease := lease
	staleHbLease.HeartbeatModRev++
	if _, err := coord.Renew(ctx, staleHbLease, 15000); !errors.Is(err, errReadBoom) || errors.Is(err, leader.ErrStaleTerm) || errors.Is(err, leader.ErrConflict) {
		t.Fatalf("Renew read failure = %v, want errReadBoom", err)
	}
	if _, err := coord.Resign(ctx, staleHbLease); !errors.Is(err, errReadBoom) || errors.Is(err, leader.ErrStaleTerm) || errors.Is(err, leader.ErrConflict) {
		t.Fatalf("Resign read failure = %v, want errReadBoom", err)
	}
	// Pre-Txn quorum read failure on an unmemoized coordinator surfaces raw read error without calling Txn.
	coldCoord := leader.NewCoordinator(fs, clock)
	txnsBefore := fs.txnCalls
	if ok, _, err := coldCoord.FencedTxn(ctx, leader.RoleReconciler, lease.TermModRev, nil, []store.Op{
		{Type: store.OpPut, Key: "/t/alpha/o/core/configmap/cold", Value: []byte("v")},
	}); ok || !errors.Is(err, errReadBoom) || errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("cold FencedTxn read failure = (%t, %v), want errReadBoom", ok, err)
	}
	if _, err := coldCoord.Renew(ctx, lease, 15000); !errors.Is(err, errReadBoom) || errors.Is(err, leader.ErrStaleTerm) || errors.Is(err, leader.ErrConflict) {
		t.Fatalf("cold Renew read failure = %v, want errReadBoom", err)
	}
	if _, err := coldCoord.Resign(ctx, lease); !errors.Is(err, errReadBoom) || errors.Is(err, leader.ErrStaleTerm) || errors.Is(err, leader.ErrConflict) {
		t.Fatalf("cold Resign read failure = %v, want errReadBoom", err)
	}
	if fs.txnCalls != txnsBefore {
		t.Fatalf("cold coordinator called Txn %d times despite pre-Txn Get failure", fs.txnCalls-txnsBefore)
	}
	fs.getErr = nil

	// Indeterminate Txn error surfaces directly.
	errTxnBoom := errors.New("injected txn timeout")
	fs.txnErr = errTxnBoom
	if ok, _, err := coord.FencedTxn(ctx, leader.RoleReconciler, lease.TermModRev, nil, []store.Op{
		{Type: store.OpPut, Key: "/t/alpha/o/core/configmap/cm1", Value: []byte("v")},
	}); ok || !errors.Is(err, errTxnBoom) || errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("FencedTxn txn error = (%t, %v), want errTxnBoom", ok, err)
	}
	fs.txnErr = nil

	// Corrupt term bytes at matching ModRev fail closed with ErrCorruptRecord.
	termKey, _ := leader.TermKey(leader.RoleReconciler)
	corruptRev := int64(putRaw(t, base, termKey, []byte("{corrupt")))
	if err := coord.CheckTerm(ctx, leader.RoleReconciler, corruptRev); !errors.Is(err, leader.ErrCorruptRecord) {
		t.Fatalf("CheckTerm corrupt = %v, want ErrCorruptRecord", err)
	}
	if ok, _, err := coord.FencedTxn(ctx, leader.RoleReconciler, corruptRev, callerCmps, []store.Op{
		{Type: store.OpPut, Key: "/t/alpha/o/core/configmap/cm1", Value: []byte("v")},
	}); ok || !errors.Is(err, leader.ErrCorruptRecord) {
		t.Fatalf("FencedTxn corrupt term = (%t, %v), want ErrCorruptRecord", ok, err)
	}
	// Old lease sees ModRev mismatch first and reports ErrStaleTerm even if newer term bytes are corrupt.
	if err := coord.CheckTerm(ctx, leader.RoleReconciler, lease.TermModRev); !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("CheckTerm superseded by corrupt rev = %v, want ErrStaleTerm", err)
	}
}

func TestPartialAndCorruptStoreStateAndBounds(t *testing.T) {
	ctx := context.Background()
	hbKey, _ := leader.HeartbeatKey(leader.RoleCompactor)
	termKey, _ := leader.TermKey(leader.RoleCompactor)
	validHb, err := leader.EncodeHeartbeat(leader.HeartbeatRecord{
		Holder: "g1", Principal: testPrincipalCompactor, TermSeq: 1, LeaseDurationMs: 15000, UpdatedAtMs: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	validTerm, err := leader.EncodeTerm(leader.TermRecord{
		Holder: "g1", Principal: testPrincipalCompactor, TermSeq: 1, State: leader.StateActive,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Only heartbeat present -> ErrCorruptRecord.
	s1 := memstore.New()
	putRaw(t, s1, hbKey, validHb)
	c1 := leader.NewCoordinator(s1, sim.NewFakeClock(sim.DefaultEpoch))
	if _, err := c1.Get(ctx, leader.RoleCompactor); !errors.Is(err, leader.ErrCorruptRecord) {
		t.Fatalf("only heartbeat Get = %v, want ErrCorruptRecord", err)
	}

	// Only term present -> ErrCorruptRecord.
	s2 := memstore.New()
	putRaw(t, s2, termKey, validTerm)
	c2 := leader.NewCoordinator(s2, sim.NewFakeClock(sim.DefaultEpoch))
	if _, err := c2.Get(ctx, leader.RoleCompactor); !errors.Is(err, leader.ErrCorruptRecord) {
		t.Fatalf("only term Get = %v, want ErrCorruptRecord", err)
	}

	// Stray extra key under role prefix -> ErrCorruptRecord.
	s3 := memstore.New()
	putRaw(t, s3, hbKey, validHb)
	putRaw(t, s3, termKey, validTerm)
	putRaw(t, s3, "/sys/leaders/compactor/stray", []byte("x"))
	c3 := leader.NewCoordinator(s3, sim.NewFakeClock(sim.DefaultEpoch))
	if _, err := c3.Get(ctx, leader.RoleCompactor); !errors.Is(err, leader.ErrCorruptRecord) {
		t.Fatalf("stray key Get = %v, want ErrCorruptRecord", err)
	}

	// Corrupt heartbeat payload -> ErrCorruptRecord.
	s4 := memstore.New()
	putRaw(t, s4, hbKey, append(bytes.Clone(validHb), ' '))
	putRaw(t, s4, termKey, validTerm)
	c4 := leader.NewCoordinator(s4, sim.NewFakeClock(sim.DefaultEpoch))
	if _, err := c4.Get(ctx, leader.RoleCompactor); !errors.Is(err, leader.ErrCorruptRecord) {
		t.Fatalf("corrupt heartbeat Get = %v, want ErrCorruptRecord", err)
	}

	// Cross-slot inconsistencies in Get -> ErrCorruptRecord.
	mismatchCases := []struct {
		name string
		hb   leader.HeartbeatRecord
		tm   leader.TermRecord
	}{
		{
			name: "holder",
			hb:   leader.HeartbeatRecord{Holder: "g1", Principal: testPrincipalCompactor, TermSeq: 1, LeaseDurationMs: 15000, UpdatedAtMs: 0},
			tm:   leader.TermRecord{Holder: "g2", Principal: testPrincipalCompactor, TermSeq: 1, State: leader.StateActive},
		},
		{
			name: "principal",
			hb:   leader.HeartbeatRecord{Holder: "g1", Principal: testPrincipalCompactor, TermSeq: 1, LeaseDurationMs: 15000, UpdatedAtMs: 0},
			tm:   leader.TermRecord{Holder: "g1", Principal: "spiffe://nayutar.local/gate/gate-2", TermSeq: 1, State: leader.StateActive},
		},
		{
			name: "termSeq",
			hb:   leader.HeartbeatRecord{Holder: "g1", Principal: testPrincipalCompactor, TermSeq: 2, LeaseDurationMs: 15000, UpdatedAtMs: 0},
			tm:   leader.TermRecord{Holder: "g1", Principal: testPrincipalCompactor, TermSeq: 1, State: leader.StateActive},
		},
	}
	for _, tc := range mismatchCases {
		sm := memstore.New()
		hbRaw, err := leader.EncodeHeartbeat(tc.hb)
		if err != nil {
			t.Fatal(err)
		}
		tmRaw, err := leader.EncodeTerm(tc.tm)
		if err != nil {
			t.Fatal(err)
		}
		ok, _, err := sm.Txn(ctx, nil, []store.Op{
			{Type: store.OpPut, Key: hbKey, Value: hbRaw},
			{Type: store.OpPut, Key: termKey, Value: tmRaw},
		})
		if err != nil || !ok {
			t.Fatalf("seed mismatch %s: ok=%t err=%v", tc.name, ok, err)
		}
		cm := leader.NewCoordinator(sm, sim.NewFakeClock(sim.DefaultEpoch))
		if _, err := cm.Get(ctx, leader.RoleCompactor); !errors.Is(err, leader.ErrCorruptRecord) {
			t.Fatalf("Get with %s mismatch = %v, want ErrCorruptRecord", tc.name, err)
		}
	}
	// HeartbeatModRev < TermModRev -> ErrCorruptRecord.
	sRevOrder := memstore.New()
	putRaw(t, sRevOrder, hbKey, validHb)
	putRaw(t, sRevOrder, termKey, validTerm)
	cRevOrder := leader.NewCoordinator(sRevOrder, sim.NewFakeClock(sim.DefaultEpoch))
	if _, err := cRevOrder.Get(ctx, leader.RoleCompactor); !errors.Is(err, leader.ErrCorruptRecord) {
		t.Fatalf("Get with hbModRev < termModRev = %v, want ErrCorruptRecord", err)
	}

	// Extreme wall-clock skew clamps UpdatedAtMs cleanly into [0, 2^53-1].
	sSkew := memstore.New()
	cNeg := leader.NewCoordinator(sSkew, sim.NewFakeClock(time.Unix(-3600, 0).UTC()))
	lNeg, err := cNeg.Acquire(ctx, leader.RoleCompactor, "g1", testPrincipalCompactor, 15000, 0, 0)
	if err != nil {
		t.Fatalf("Acquire with negative unix clock: %v", err)
	}
	snapNeg, err := cNeg.Get(ctx, leader.RoleCompactor)
	if err != nil || snapNeg.Heartbeat.UpdatedAtMs != 0 {
		t.Fatalf("expected clamped UpdatedAtMs=0, got (%+v, %v)", snapNeg, err)
	}
	_ = lNeg

	// TermSeq at maxSafeInt rejects increment on takeover and resign.
	sMax := memstore.New()
	maxHb, err := leader.EncodeHeartbeat(leader.HeartbeatRecord{
		Holder: "g1", Principal: testPrincipalCompactor, TermSeq: maxSafeInt, LeaseDurationMs: 15000, UpdatedAtMs: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	maxTerm, err := leader.EncodeTerm(leader.TermRecord{
		Holder: "g1", Principal: testPrincipalCompactor, TermSeq: maxSafeInt, State: leader.StateActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	hbRev := int64(putRaw(t, sMax, hbKey, maxHb))
	tmRev := int64(putRaw(t, sMax, termKey, maxTerm))
	cMax := leader.NewCoordinator(sMax, sim.NewFakeClock(sim.DefaultEpoch))
	if _, err := cMax.Acquire(ctx, leader.RoleCompactor, "g2", testPrincipalCompactor, 15000, hbRev, tmRev); !errors.Is(err, leader.ErrInvalidInput) {
		t.Fatalf("Acquire overflow termSeq = %v, want ErrInvalidInput", err)
	}
	if _, err := cMax.Resign(ctx, leader.Lease{
		Role: leader.RoleCompactor, Holder: "g1", Principal: testPrincipalCompactor,
		TermSeq: maxSafeInt, HeartbeatModRev: hbRev, TermModRev: tmRev, AcquireRev: tmRev,
	}); !errors.Is(err, leader.ErrInvalidInput) {
		t.Fatalf("Resign overflow termSeq = %v, want ErrInvalidInput", err)
	}

	// Input validation & nil store fail closed.
	if _, err := cMax.Acquire(ctx, leader.RoleCompactor, "g1", testPrincipalCompactor, 15000, 0, 1); !errors.Is(err, leader.ErrInvalidInput) {
		t.Fatalf("half-zero expected rev = %v, want ErrInvalidInput", err)
	}
	if _, err := cMax.Acquire(ctx, leader.RoleCompactor, "g1", testPrincipalCompactor, 15000, -1, -1); !errors.Is(err, leader.ErrInvalidInput) {
		t.Fatalf("negative expected rev = %v, want ErrInvalidInput", err)
	}
	emptyCoord := leader.NewCoordinator(memstore.New(), sim.NewFakeClock(sim.DefaultEpoch))
	if _, err := emptyCoord.Acquire(ctx, leader.RoleCompactor, "g1", testPrincipalCompactor, 15000, 5, 5); !errors.Is(err, leader.ErrConflict) {
		t.Fatalf("takeover on absent store = %v, want ErrConflict", err)
	}

	nilCoord := leader.NewCoordinator(nil, sim.NewFakeClock(sim.DefaultEpoch))
	if _, err := nilCoord.Get(ctx, leader.RoleReconciler); !errors.Is(err, leader.ErrInvalidInput) {
		t.Fatalf("nil store Get = %v, want ErrInvalidInput", err)
	}
	if _, err := nilCoord.Acquire(ctx, leader.RoleReconciler, "h", "p", 15000, 0, 0); !errors.Is(err, leader.ErrInvalidInput) {
		t.Fatalf("nil store Acquire = %v, want ErrInvalidInput", err)
	}
	if _, err := nilCoord.Renew(ctx, leader.Lease{}, 15000); !errors.Is(err, leader.ErrInvalidInput) {
		t.Fatalf("nil store Renew = %v, want ErrInvalidInput", err)
	}
	if _, err := nilCoord.Resign(ctx, leader.Lease{}); !errors.Is(err, leader.ErrInvalidInput) {
		t.Fatalf("nil store Resign = %v, want ErrInvalidInput", err)
	}
	if err := nilCoord.CheckTerm(ctx, leader.RoleReconciler, 1); !errors.Is(err, leader.ErrInvalidInput) {
		t.Fatalf("nil store CheckTerm = %v, want ErrInvalidInput", err)
	}
	if _, _, err := nilCoord.FencedTxn(ctx, leader.RoleReconciler, 1, nil, nil); !errors.Is(err, leader.ErrInvalidInput) {
		t.Fatalf("nil store FencedTxn = %v, want ErrInvalidInput", err)
	}
	// Passing nil clock constructs a valid coordinator defaulting to the real clock.
	if leader.NewCoordinator(memstore.New(), nil) == nil {
		t.Fatal("NewCoordinator with nil clock returned nil")
	}
}
