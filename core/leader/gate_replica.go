package leader

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

const gateReplicaGCMultiplier int64 = 3

type GateReplicaState uint8

const (
	GateReplicaLive GateReplicaState = iota
	GateReplicaStale
	GateReplicaGC
)

func (s GateReplicaState) String() string {
	switch s {
	case GateReplicaLive:
		return "live"
	case GateReplicaStale:
		return "stale"
	case GateReplicaGC:
		return "gc"
	default:
		return fmt.Sprintf("GateReplicaState(%d)", s)
	}
}

type GateReplicaSnapshot struct {
	Instance string
	ModRev   int64
	Record   GateReplicaRecord
}

type GateReplicaObservation struct {
	Instance       string
	ObservedModRev int64
	LastObservedAt time.Time
	ClosedRev      int64
}

type GateReplicaGCTarget struct {
	Instance       string
	Key            string
	ObservedModRev int64
}

type GateReplicaGCDecision struct {
	MinLiveClosedRev int64
	HasLiveReplica   bool
	LiveInstances    []string
	StaleInstances   []string
	GCTargets        []GateReplicaGCTarget
}

func ClassifyGateReplica(lastObservedAt, now time.Time, staleTimeoutMs int64) GateReplicaState {
	if staleTimeoutMs <= 0 {
		return GateReplicaLive
	}
	elapsed := now.Sub(lastObservedAt)
	if elapsed <= 0 {
		return GateReplicaLive
	}
	gcTimeout := msToDurationMul(staleTimeoutMs, gateReplicaGCMultiplier)
	if elapsed > gcTimeout {
		return GateReplicaGC
	}
	if elapsed > msToDuration(staleTimeoutMs) {
		return GateReplicaStale
	}
	return GateReplicaLive
}

func DecideGateReplicaGC(observations []GateReplicaObservation, now time.Time, staleTimeoutMs int64) GateReplicaGCDecision {
	if len(observations) == 0 {
		return GateReplicaGCDecision{}
	}
	sorted := slices.Clone(observations)
	slices.SortFunc(sorted, func(a, b GateReplicaObservation) int {
		return strings.Compare(a.Instance, b.Instance)
	})

	var dec GateReplicaGCDecision
	for _, obs := range sorted {
		switch ClassifyGateReplica(obs.LastObservedAt, now, staleTimeoutMs) {
		case GateReplicaLive:
			dec.LiveInstances = append(dec.LiveInstances, obs.Instance)
			if !dec.HasLiveReplica || obs.ClosedRev < dec.MinLiveClosedRev {
				dec.MinLiveClosedRev = obs.ClosedRev
				dec.HasLiveReplica = true
			}
		case GateReplicaStale:
			dec.StaleInstances = append(dec.StaleInstances, obs.Instance)
		case GateReplicaGC:
			dec.StaleInstances = append(dec.StaleInstances, obs.Instance)
			if obs.ObservedModRev < 1 {
				continue
			}
			key, err := GateReplicaKey(obs.Instance)
			if err != nil {
				continue
			}
			dec.GCTargets = append(dec.GCTargets, GateReplicaGCTarget{
				Instance:       obs.Instance,
				Key:            key,
				ObservedModRev: obs.ObservedModRev,
			})
		}
	}
	return dec
}

type GateReplicaObserver struct {
	tracked map[string]GateReplicaObservation
}

func (o *GateReplicaObserver) Observe(snaps []GateReplicaSnapshot, now time.Time) {
	if o.tracked == nil {
		o.tracked = make(map[string]GateReplicaObservation, len(snaps))
	}
	present := make(map[string]struct{}, len(snaps))
	for _, snap := range snaps {
		present[snap.Instance] = struct{}{}
		if snap.ModRev < 1 {
			continue
		}
		cur, ok := o.tracked[snap.Instance]
		if !ok || snap.ModRev > cur.ObservedModRev {
			o.tracked[snap.Instance] = GateReplicaObservation{
				Instance:       snap.Instance,
				ObservedModRev: snap.ModRev,
				LastObservedAt: now,
				ClosedRev:      snap.Record.ClosedRev,
			}
		}
	}
	for inst := range o.tracked {
		if _, ok := present[inst]; !ok {
			delete(o.tracked, inst)
		}
	}
}

func (o *GateReplicaObserver) Evaluate(snaps []GateReplicaSnapshot, now time.Time, staleTimeoutMs int64) GateReplicaGCDecision {
	o.Observe(snaps, now)
	obs := make([]GateReplicaObservation, 0, len(o.tracked))
	for _, entry := range o.tracked {
		obs = append(obs, entry)
	}
	return DecideGateReplicaGC(obs, now, staleTimeoutMs)
}

func msToDurationMul(ms, factor int64) time.Duration {
	if ms <= 0 || factor <= 0 {
		return 0
	}
	if ms >= maxDurationMs/factor {
		return math.MaxInt64
	}
	return time.Duration(ms*factor) * time.Millisecond
}
