package leader_test

import (
	"bytes"
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Kaikei-e/Nayutar/core/leader"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/memstore"
)

func TestGateReplicaKeysAndSchemaCodec(t *testing.T) {
	validInstances := []string{"gate-0", "a", strings.Repeat("g", 63)}
	for _, inst := range validInstances {
		k, err := leader.GateReplicaKey(inst)
		if err != nil {
			t.Fatalf("GateReplicaKey(%q) = %v", inst, err)
		}
		want := "/sys/gate-replicas/" + inst
		if k != want {
			t.Fatalf("GateReplicaKey(%q) = %q, want %q", inst, k, want)
		}
		gotInst, err := leader.ParseGateReplicaKey(k)
		if err != nil || gotInst != inst {
			t.Fatalf("ParseGateReplicaKey(%q) = (%q, %v), want (%q, nil)", k, gotInst, err, inst)
		}
	}

	invalidInstances := []string{"", "Gate-0", "-gate", "gate-", "gate/sub", "gate.1", strings.Repeat("g", 64)}
	for _, inst := range invalidInstances {
		if _, err := leader.GateReplicaKey(inst); !errors.Is(err, leader.ErrInvalidKey) {
			t.Errorf("GateReplicaKey(%q) = %v, want ErrInvalidKey", inst, err)
		}
	}

	invalidKeys := []string{
		"",
		"/sys/gate-replicas",
		"/sys/gate-replicas/",
		"/sys/gate-replicas/gate-0/",
		"/sys/gate-replicas/gate-0/extra",
		"/sys/gate-replicas/BAD",
		"/sys/leaders/compactor/term",
	}
	for _, k := range invalidKeys {
		if _, err := leader.ParseGateReplicaKey(k); !errors.Is(err, leader.ErrInvalidKey) {
			t.Errorf("ParseGateReplicaKey(%q) = %v, want ErrInvalidKey", k, err)
		}
	}

	roundTrips := []leader.GateReplicaRecord{
		{ClosedRev: 0, UpdatedAtMs: 0},
		{ClosedRev: 42, UpdatedAtMs: 1700000000000},
		{ClosedRev: maxSafeInt, UpdatedAtMs: maxSafeInt},
	}
	for _, rec := range roundTrips {
		raw, err := leader.EncodeGateReplica(rec)
		if err != nil {
			t.Fatalf("EncodeGateReplica(%+v) = %v", rec, err)
		}
		if bytes.ContainsAny(raw, " \t\r\n") {
			t.Fatalf("EncodeGateReplica produced whitespace: %s", raw)
		}
		got, err := leader.DecodeGateReplica(raw)
		if err != nil || got != rec {
			t.Fatalf("DecodeGateReplica = (%+v, %v), want (%+v, nil)", got, err, rec)
		}
	}

	badRecs := []leader.GateReplicaRecord{
		{ClosedRev: -1, UpdatedAtMs: 0},
		{ClosedRev: maxSafeInt + 1, UpdatedAtMs: 0},
		{ClosedRev: 0, UpdatedAtMs: -1},
		{ClosedRev: 0, UpdatedAtMs: maxSafeInt + 1},
	}
	for _, bad := range badRecs {
		if _, err := leader.EncodeGateReplica(bad); !errors.Is(err, leader.ErrInvalidInput) {
			t.Errorf("EncodeGateReplica(%+v) = %v, want ErrInvalidInput", bad, err)
		}
	}

	validRaw, err := leader.EncodeGateReplica(leader.GateReplicaRecord{ClosedRev: 10, UpdatedAtMs: 20})
	if err != nil {
		t.Fatal(err)
	}
	badRaw := [][]byte{
		nil,
		[]byte(""),
		[]byte("{}"),
		append(bytes.Clone(validRaw), '\n'),
		bytes.Replace(validRaw, []byte(","), []byte(", "), 1),
		[]byte(`{"$lkal":"0.1","updatedAtMs":20,"closedRev":10}`),
		[]byte(`{"$lkal":"0.1","closedRev":10,"extra":1,"updatedAtMs":20}`),
		[]byte(`{"$lkal":"0.1","closedRev":10}`),
		[]byte(`{"$lkal":"0.1","closedRev":"10","updatedAtMs":20}`),
		bytes.Repeat([]byte(" "), leader.MaxRecordBytes+1),
	}
	for i, raw := range badRaw {
		if _, err := leader.DecodeGateReplica(raw); !errors.Is(err, leader.ErrCorruptRecord) {
			t.Errorf("DecodeGateReplica case %d = %v, want ErrCorruptRecord", i, err)
		}
	}
}

func TestClassifyGateReplicaBoundaries(t *testing.T) {
	base := sim.DefaultEpoch
	cases := []struct {
		name           string
		elapsed        time.Duration
		staleTimeoutMs int64
		want           leader.GateReplicaState
	}{
		{"zero elapsed", 0, 15000, leader.GateReplicaLive},
		{"negative elapsed", -time.Second, 15000, leader.GateReplicaLive},
		{"exact stale boundary is live", 15000 * time.Millisecond, 15000, leader.GateReplicaLive},
		{"1ms past stale boundary is stale", 15001 * time.Millisecond, 15000, leader.GateReplicaStale},
		{"exact 3x gc boundary is stale", 45000 * time.Millisecond, 15000, leader.GateReplicaStale},
		{"1ms past 3x gc boundary is gc", 45001 * time.Millisecond, 15000, leader.GateReplicaGC},
		{"non-positive timeout fails safe live", time.Hour, 0, leader.GateReplicaLive},
		{"negative timeout fails safe live", time.Hour, -100, leader.GateReplicaLive},
		{"huge timeout does not overflow", time.Hour, math.MaxInt64, leader.GateReplicaLive},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := leader.ClassifyGateReplica(base, base.Add(tc.elapsed), tc.staleTimeoutMs)
			if got != tc.want {
				t.Fatalf("ClassifyGateReplica(elapsed=%v, timeout=%d) = %s, want %s", tc.elapsed, tc.staleTimeoutMs, got, tc.want)
			}
		})
	}
}

func TestGateReplicaObserverAndDecideGC(t *testing.T) {
	clock := sim.NewFakeClock(sim.DefaultEpoch)
	var obs leader.GateReplicaObserver

	const staleTimeoutMs int64 = 15000

	// Skewed UpdatedAtMs must not affect liveness or GC decisions.
	snaps0 := []leader.GateReplicaSnapshot{
		{Instance: "gate-b", ModRev: 10, Record: leader.GateReplicaRecord{ClosedRev: 100, UpdatedAtMs: 0}},
		{Instance: "gate-a", ModRev: 11, Record: leader.GateReplicaRecord{ClosedRev: 80, UpdatedAtMs: maxSafeInt}},
		{Instance: "gate-c", ModRev: 12, Record: leader.GateReplicaRecord{ClosedRev: 60, UpdatedAtMs: 1}},
	}
	dec0 := obs.Evaluate(snaps0, clock.Now(), staleTimeoutMs)
	if !dec0.HasLiveReplica || dec0.MinLiveClosedRev != 60 {
		t.Fatalf("t=0: MinLiveClosedRev=(%t,%d), want (true,60)", dec0.HasLiveReplica, dec0.MinLiveClosedRev)
	}
	if !slices.Equal(dec0.LiveInstances, []string{"gate-a", "gate-b", "gate-c"}) {
		t.Fatalf("t=0 LiveInstances = %v", dec0.LiveInstances)
	}
	if len(dec0.StaleInstances) != 0 || len(dec0.GCTargets) != 0 {
		t.Fatalf("t=0 unexpected stale/gc: %+v", dec0)
	}

	// Advance past staleTimeoutMs; only gate-a updates its ModRev.
	clock.Advance(15001 * time.Millisecond)
	snaps1 := []leader.GateReplicaSnapshot{
		{Instance: "gate-b", ModRev: 10, Record: leader.GateReplicaRecord{ClosedRev: 100, UpdatedAtMs: 0}},
		{Instance: "gate-a", ModRev: 15, Record: leader.GateReplicaRecord{ClosedRev: 120, UpdatedAtMs: 0}},
		{Instance: "gate-c", ModRev: 12, Record: leader.GateReplicaRecord{ClosedRev: 60, UpdatedAtMs: 1}},
	}
	dec1 := obs.Evaluate(snaps1, clock.Now(), staleTimeoutMs)
	if !dec1.HasLiveReplica || dec1.MinLiveClosedRev != 120 {
		t.Fatalf("t=15001ms: MinLiveClosedRev=(%t,%d), want (true,120)", dec1.HasLiveReplica, dec1.MinLiveClosedRev)
	}
	if !slices.Equal(dec1.LiveInstances, []string{"gate-a"}) {
		t.Fatalf("t=15001ms LiveInstances = %v", dec1.LiveInstances)
	}
	if !slices.Equal(dec1.StaleInstances, []string{"gate-b", "gate-c"}) || len(dec1.GCTargets) != 0 {
		t.Fatalf("t=15001ms stale=%v gc=%v, want stale=[gate-b gate-c] gc=[]", dec1.StaleInstances, dec1.GCTargets)
	}

	// At exact 3*staleTimeoutMs, gate-b and gate-c are still stale (not yet GC).
	clock.Advance(29999 * time.Millisecond)
	snaps2 := []leader.GateReplicaSnapshot{
		{Instance: "gate-b", ModRev: 10, Record: leader.GateReplicaRecord{ClosedRev: 100, UpdatedAtMs: 0}},
		{Instance: "gate-a", ModRev: 20, Record: leader.GateReplicaRecord{ClosedRev: 140, UpdatedAtMs: 0}},
		{Instance: "gate-c", ModRev: 12, Record: leader.GateReplicaRecord{ClosedRev: 60, UpdatedAtMs: 1}},
	}
	dec2 := obs.Evaluate(snaps2, clock.Now(), staleTimeoutMs)
	if len(dec2.GCTargets) != 0 {
		t.Fatalf("t=45000ms GCTargets = %+v, want empty", dec2.GCTargets)
	}

	// 1ms past 3*staleTimeoutMs: gate-b is removed cleanly, gate-c exceeds GC threshold.
	clock.Advance(1 * time.Millisecond)
	snaps3 := []leader.GateReplicaSnapshot{
		{Instance: "gate-a", ModRev: 20, Record: leader.GateReplicaRecord{ClosedRev: 140, UpdatedAtMs: 0}},
		{Instance: "gate-c", ModRev: 12, Record: leader.GateReplicaRecord{ClosedRev: 60, UpdatedAtMs: 1}},
	}
	dec3 := obs.Evaluate(snaps3, clock.Now(), staleTimeoutMs)
	wantGC := []leader.GateReplicaGCTarget{
		{Instance: "gate-c", Key: "/sys/gate-replicas/gate-c", ObservedModRev: 12},
	}
	if !slices.Equal(dec3.GCTargets, wantGC) {
		t.Fatalf("t=45001ms GCTargets = %+v, want %+v", dec3.GCTargets, wantGC)
	}
	if !slices.Equal(dec3.LiveInstances, []string{"gate-a"}) || dec3.MinLiveClosedRev != 140 {
		t.Fatalf("t=45001ms live=%v min=%d", dec3.LiveInstances, dec3.MinLiveClosedRev)
	}
}

func TestGateReplicaObserverMonotonicModRev(t *testing.T) {
	const staleTimeoutMs int64 = 15000

	type step struct {
		advance       time.Duration
		snaps         []leader.GateReplicaSnapshot
		wantHasLive   bool
		wantMinClosed int64
		wantLive      []string
		wantStale     []string
		wantGCTargets []leader.GateReplicaGCTarget
	}

	cases := []struct {
		name  string
		steps []step
	}{
		{
			name: "stale lower ModRev does not reset liveness or regress ObservedModRev",
			steps: []step{
				{
					advance: 0,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-dead", ModRev: 15, Record: leader.GateReplicaRecord{ClosedRev: 100}},
					},
					wantHasLive:   true,
					wantMinClosed: 100,
					wantLive:      []string{"gate-dead"},
				},
				{
					advance: 10000 * time.Millisecond,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-dead", ModRev: 12, Record: leader.GateReplicaRecord{ClosedRev: 80}},
					},
					wantHasLive:   true,
					wantMinClosed: 100,
					wantLive:      []string{"gate-dead"},
				},
				{
					advance: 5001 * time.Millisecond,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-dead", ModRev: 15, Record: leader.GateReplicaRecord{ClosedRev: 100}},
					},
					wantHasLive: false,
					wantStale:   []string{"gate-dead"},
				},
				{
					advance: 30000 * time.Millisecond,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-dead", ModRev: 12, Record: leader.GateReplicaRecord{ClosedRev: 80}},
					},
					wantHasLive: false,
					wantStale:   []string{"gate-dead"},
					wantGCTargets: []leader.GateReplicaGCTarget{
						{Instance: "gate-dead", Key: "/sys/gate-replicas/gate-dead", ObservedModRev: 15},
					},
				},
			},
		},
		{
			name: "oscillating 15 12 15 still expires to GC at ObservedModRev 15",
			steps: []step{
				{
					advance: 0,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-dead", ModRev: 15, Record: leader.GateReplicaRecord{ClosedRev: 50}},
					},
					wantHasLive:   true,
					wantMinClosed: 50,
					wantLive:      []string{"gate-dead"},
				},
				{
					advance: 10000 * time.Millisecond,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-dead", ModRev: 12, Record: leader.GateReplicaRecord{ClosedRev: 40}},
					},
					wantHasLive:   true,
					wantMinClosed: 50,
					wantLive:      []string{"gate-dead"},
				},
				{
					advance: 10000 * time.Millisecond,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-dead", ModRev: 15, Record: leader.GateReplicaRecord{ClosedRev: 50}},
					},
					wantHasLive: false,
					wantStale:   []string{"gate-dead"},
				},
				{
					advance: 26000 * time.Millisecond,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-dead", ModRev: 15, Record: leader.GateReplicaRecord{ClosedRev: 50}},
					},
					wantHasLive: false,
					wantStale:   []string{"gate-dead"},
					wantGCTargets: []leader.GateReplicaGCTarget{
						{Instance: "gate-dead", Key: "/sys/gate-replicas/gate-dead", ObservedModRev: 15},
					},
				},
			},
		},
		{
			name: "strictly greater ModRev refreshes liveness and ClosedRev",
			steps: []step{
				{
					advance: 0,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-a", ModRev: 15, Record: leader.GateReplicaRecord{ClosedRev: 100}},
					},
					wantHasLive:   true,
					wantMinClosed: 100,
					wantLive:      []string{"gate-a"},
				},
				{
					advance: 10000 * time.Millisecond,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-a", ModRev: 12, Record: leader.GateReplicaRecord{ClosedRev: 80}},
					},
					wantHasLive:   true,
					wantMinClosed: 100,
					wantLive:      []string{"gate-a"},
				},
				{
					advance: 6000 * time.Millisecond,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-a", ModRev: 16, Record: leader.GateReplicaRecord{ClosedRev: 120}},
					},
					wantHasLive:   true,
					wantMinClosed: 120,
					wantLive:      []string{"gate-a"},
				},
				{
					advance: 15000 * time.Millisecond,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-a", ModRev: 16, Record: leader.GateReplicaRecord{ClosedRev: 120}},
					},
					wantHasLive:   true,
					wantMinClosed: 120,
					wantLive:      []string{"gate-a"},
				},
			},
		},
		{
			name: "zero and negative ModRev snapshots are ignored",
			steps: []step{
				{
					advance: 0,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-zero", ModRev: 0, Record: leader.GateReplicaRecord{ClosedRev: 1}},
						{Instance: "gate-neg", ModRev: -5, Record: leader.GateReplicaRecord{ClosedRev: 2}},
					},
					wantHasLive: false,
				},
				{
					advance: 1000 * time.Millisecond,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-zero", ModRev: 0, Record: leader.GateReplicaRecord{ClosedRev: 1}},
						{Instance: "gate-neg", ModRev: -1, Record: leader.GateReplicaRecord{ClosedRev: 2}},
						{Instance: "gate-ok", ModRev: 10, Record: leader.GateReplicaRecord{ClosedRev: 100}},
					},
					wantHasLive:   true,
					wantMinClosed: 100,
					wantLive:      []string{"gate-ok"},
				},
			},
		},
		{
			name: "duplicate snapshots in one call retain highest ModRev",
			steps: []step{
				{
					advance: 0,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-a", ModRev: 15, Record: leader.GateReplicaRecord{ClosedRev: 100}},
						{Instance: "gate-a", ModRev: 12, Record: leader.GateReplicaRecord{ClosedRev: 50}},
					},
					wantHasLive:   true,
					wantMinClosed: 100,
					wantLive:      []string{"gate-a"},
				},
				{
					advance: 45001 * time.Millisecond,
					snaps: []leader.GateReplicaSnapshot{
						{Instance: "gate-a", ModRev: 15, Record: leader.GateReplicaRecord{ClosedRev: 100}},
					},
					wantHasLive: false,
					wantStale:   []string{"gate-a"},
					wantGCTargets: []leader.GateReplicaGCTarget{
						{Instance: "gate-a", Key: "/sys/gate-replicas/gate-a", ObservedModRev: 15},
					},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := sim.NewFakeClock(sim.DefaultEpoch)
			var obs leader.GateReplicaObserver
			for i, st := range tc.steps {
				if st.advance != 0 {
					clock.Advance(st.advance)
				}
				dec := obs.Evaluate(st.snaps, clock.Now(), staleTimeoutMs)
				if dec.HasLiveReplica != tc.steps[i].wantHasLive || dec.MinLiveClosedRev != st.wantMinClosed {
					t.Fatalf("step %d: HasLive/MinClosed = (%t, %d), want (%t, %d)",
						i, dec.HasLiveReplica, dec.MinLiveClosedRev, st.wantHasLive, st.wantMinClosed)
				}
				if !slices.Equal(dec.LiveInstances, st.wantLive) {
					t.Fatalf("step %d: LiveInstances = %v, want %v", i, dec.LiveInstances, st.wantLive)
				}
				if !slices.Equal(dec.StaleInstances, st.wantStale) {
					t.Fatalf("step %d: StaleInstances = %v, want %v", i, dec.StaleInstances, st.wantStale)
				}
				if !slices.Equal(dec.GCTargets, st.wantGCTargets) {
					t.Fatalf("step %d: GCTargets = %+v, want %+v", i, dec.GCTargets, st.wantGCTargets)
				}
			}
		})
	}
}

func TestGateReplicaObserverInvalidModRevPreservesTrackedReplica(t *testing.T) {
	const staleTimeoutMs int64 = 15000

	clock := sim.NewFakeClock(sim.DefaultEpoch)
	var obs leader.GateReplicaObserver

	// Initial observation: gate-slow pins MinLiveClosedRev at 60.
	dec0 := obs.Evaluate([]leader.GateReplicaSnapshot{
		{Instance: "gate-a", ModRev: 10, Record: leader.GateReplicaRecord{ClosedRev: 120}},
		{Instance: "gate-slow", ModRev: 15, Record: leader.GateReplicaRecord{ClosedRev: 60}},
	}, clock.Now(), staleTimeoutMs)
	if !dec0.HasLiveReplica || dec0.MinLiveClosedRev != 60 || !slices.Equal(dec0.LiveInstances, []string{"gate-a", "gate-slow"}) {
		t.Fatalf("t=0: got %+v, want live=[gate-a gate-slow] min=60", dec0)
	}

	// ModRev 0 for tracked gate-slow must neither delete nor refresh it; MinLiveClosedRev stays 60.
	clock.Advance(10000 * time.Millisecond)
	dec1 := obs.Evaluate([]leader.GateReplicaSnapshot{
		{Instance: "gate-a", ModRev: 11, Record: leader.GateReplicaRecord{ClosedRev: 120}},
		{Instance: "gate-slow", ModRev: 0, Record: leader.GateReplicaRecord{ClosedRev: 999}},
	}, clock.Now(), staleTimeoutMs)
	if !dec1.HasLiveReplica || dec1.MinLiveClosedRev != 60 || !slices.Equal(dec1.LiveInstances, []string{"gate-a", "gate-slow"}) {
		t.Fatalf("t=10000ms (ModRev 0): got %+v, want live=[gate-a gate-slow] min=60", dec1)
	}
	if len(dec1.StaleInstances) != 0 || len(dec1.GCTargets) != 0 {
		t.Fatalf("t=10000ms (ModRev 0): unexpected stale/gc: %+v", dec1)
	}

	// ModRev -1 past staleTimeoutMs must keep gate-slow tracked as stale (neither deleted nor refreshed).
	clock.Advance(5001 * time.Millisecond)
	dec2 := obs.Evaluate([]leader.GateReplicaSnapshot{
		{Instance: "gate-a", ModRev: 12, Record: leader.GateReplicaRecord{ClosedRev: 130}},
		{Instance: "gate-slow", ModRev: -1, Record: leader.GateReplicaRecord{ClosedRev: 999}},
	}, clock.Now(), staleTimeoutMs)
	if !dec2.HasLiveReplica || dec2.MinLiveClosedRev != 130 || !slices.Equal(dec2.LiveInstances, []string{"gate-a"}) {
		t.Fatalf("t=15001ms (ModRev -1): got %+v, want live=[gate-a] min=130", dec2)
	}
	if !slices.Equal(dec2.StaleInstances, []string{"gate-slow"}) || len(dec2.GCTargets) != 0 {
		t.Fatalf("t=15001ms (ModRev -1): stale=%v gc=%v, want stale=[gate-slow] gc=[]", dec2.StaleInstances, dec2.GCTargets)
	}

	// Re-observing the original ModRev 15 must not re-insert gate-slow as unseen or reset LastObservedAt.
	clock.Advance(4999 * time.Millisecond)
	dec3 := obs.Evaluate([]leader.GateReplicaSnapshot{
		{Instance: "gate-a", ModRev: 13, Record: leader.GateReplicaRecord{ClosedRev: 140}},
		{Instance: "gate-slow", ModRev: 15, Record: leader.GateReplicaRecord{ClosedRev: 60}},
	}, clock.Now(), staleTimeoutMs)
	if !dec3.HasLiveReplica || dec3.MinLiveClosedRev != 140 || !slices.Equal(dec3.LiveInstances, []string{"gate-a"}) {
		t.Fatalf("t=20000ms (ModRev 15): got %+v, want live=[gate-a] min=140", dec3)
	}
	if !slices.Equal(dec3.StaleInstances, []string{"gate-slow"}) || len(dec3.GCTargets) != 0 {
		t.Fatalf("t=20000ms (ModRev 15): stale=%v gc=%v, want stale=[gate-slow] gc=[]", dec3.StaleInstances, dec3.GCTargets)
	}

	// Past 3*staleTimeoutMs from t=0, gate-slow becomes a GC target at ObservedModRev 15 even if ModRev 0 arrives.
	clock.Advance(25001 * time.Millisecond)
	dec4 := obs.Evaluate([]leader.GateReplicaSnapshot{
		{Instance: "gate-a", ModRev: 14, Record: leader.GateReplicaRecord{ClosedRev: 150}},
		{Instance: "gate-slow", ModRev: 0, Record: leader.GateReplicaRecord{ClosedRev: 0}},
	}, clock.Now(), staleTimeoutMs)
	wantGC := []leader.GateReplicaGCTarget{
		{Instance: "gate-slow", Key: "/sys/gate-replicas/gate-slow", ObservedModRev: 15},
	}
	if !slices.Equal(dec4.GCTargets, wantGC) {
		t.Fatalf("t=45001ms (ModRev 0): GCTargets = %+v, want %+v", dec4.GCTargets, wantGC)
	}
}

func TestCoordinatorDeleteStaleGateReplica(t *testing.T) {
	ctx := context.Background()
	root := memstore.New()
	clock := sim.NewFakeClock(sim.DefaultEpoch)
	coord := leader.NewCoordinator(root, clock)

	lease1, err := coord.Acquire(ctx, leader.RoleCompactor, "gate-1", testPrincipalCompactor, 15000, 0, 0)
	if err != nil {
		t.Fatalf("Acquire compactor: %v", err)
	}

	key, err := leader.GateReplicaKey("gate-stale")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := leader.EncodeGateReplica(leader.GateReplicaRecord{ClosedRev: 5, UpdatedAtMs: 100})
	if err != nil {
		t.Fatal(err)
	}
	rev1 := putRaw(t, root, key, raw)

	// Wrong ObservedModRev fails CAS without deleting.
	ok, err := coord.DeleteStaleGateReplica(ctx, lease1.TermModRev, leader.GateReplicaGCTarget{
		Instance:       "gate-stale",
		Key:            key,
		ObservedModRev: int64(rev1) + 1,
	})
	if err != nil || ok {
		t.Fatalf("DeleteStaleGateReplica wrong modRev = (%t, %v), want (false, nil)", ok, err)
	}

	// Matching compactor term and ObservedModRev deletes the key.
	ok, err = coord.DeleteStaleGateReplica(ctx, lease1.TermModRev, leader.GateReplicaGCTarget{
		Instance:       "gate-stale",
		Key:            key,
		ObservedModRev: int64(rev1),
	})
	if err != nil || !ok {
		t.Fatalf("DeleteStaleGateReplica matching = (%t, %v), want (true, nil)", ok, err)
	}
	if _, _, err := root.Get(ctx, key, 0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Get after GC = %v, want store.ErrNotFound", err)
	}

	// Stale compactor term returns ErrStaleTerm and leaves a recreated key intact.
	rev2 := putRaw(t, root, key, raw)
	if _, err := coord.Acquire(ctx, leader.RoleCompactor, "gate-2", testPrincipalCompactor, 15000, lease1.HeartbeatModRev, lease1.TermModRev); err != nil {
		t.Fatalf("takeover compactor: %v", err)
	}
	ok, err = coord.DeleteStaleGateReplica(ctx, lease1.TermModRev, leader.GateReplicaGCTarget{
		Instance:       "gate-stale",
		Key:            key,
		ObservedModRev: int64(rev2),
	})
	if ok || !errors.Is(err, leader.ErrStaleTerm) {
		t.Fatalf("DeleteStaleGateReplica stale term = (%t, %v), want (false, ErrStaleTerm)", ok, err)
	}
	if _, _, err := root.Get(ctx, key, 0); err != nil {
		t.Fatalf("key should remain after stale term GC rejection: %v", err)
	}
}
