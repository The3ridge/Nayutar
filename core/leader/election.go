package leader

import (
	"fmt"
	"math"
	"strconv"
	"time"
)

const (
	HeaderLeaderTerm = "Nayutar-Leader-Term"

	DefaultLeaseDurationMs          int64 = 15000
	DefaultRenewDeadlineMs          int64 = 10000
	DefaultRetryPeriodMs            int64 = 2000
	DefaultReplicaPublishIntervalMs int64 = 2000
	DefaultReplicaStaleTimeoutMs    int64 = 15000

	MinLeaseDurationMs int64 = 1000
	MaxLeaseDurationMs int64 = 600000
	MinRetryPeriodMs   int64 = 200

	maxDurationMs = math.MaxInt64 / int64(time.Millisecond)
)

func ParseLeaderTermHeader(values []string) (int64, error) {
	if len(values) != 1 {
		return 0, fmt.Errorf("%w: expected 1 value, got %d", ErrInvalidHeader, len(values))
	}
	raw := values[0]
	if len(raw) == 0 || raw[0] < '1' || raw[0] > '9' {
		return 0, fmt.Errorf("%w: %q must be a positive base-10 integer without leading zeros", ErrInvalidHeader, raw)
	}
	for i := 1; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, fmt.Errorf("%w: %q contains non-digit byte", ErrInvalidHeader, raw)
		}
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < 1 {
		return 0, fmt.Errorf("%w: %q out of range", ErrInvalidHeader, raw)
	}
	return v, nil
}

type TimingConfig struct {
	LeaseDurationMs          int64
	RenewDeadlineMs          int64
	RetryPeriodMs            int64
	ReplicaPublishIntervalMs int64
	ReplicaStaleTimeoutMs    int64
}

func DefaultTimingConfig() TimingConfig {
	return TimingConfig{
		LeaseDurationMs:          DefaultLeaseDurationMs,
		RenewDeadlineMs:          DefaultRenewDeadlineMs,
		RetryPeriodMs:            DefaultRetryPeriodMs,
		ReplicaPublishIntervalMs: DefaultReplicaPublishIntervalMs,
		ReplicaStaleTimeoutMs:    DefaultReplicaStaleTimeoutMs,
	}
}

func (c TimingConfig) Validate() error {
	if c.RetryPeriodMs < MinRetryPeriodMs {
		return fmt.Errorf("%w: retryPeriodMs %d must be >= %d", ErrInvalidConfig, c.RetryPeriodMs, MinRetryPeriodMs)
	}
	if c.LeaseDurationMs < MinLeaseDurationMs || c.LeaseDurationMs > MaxLeaseDurationMs {
		return fmt.Errorf("%w: leaseDurationMs %d must be in [%d, %d]", ErrInvalidConfig, c.LeaseDurationMs, MinLeaseDurationMs, MaxLeaseDurationMs)
	}
	if c.RenewDeadlineMs <= 0 || c.LeaseDurationMs <= c.RenewDeadlineMs {
		return fmt.Errorf("%w: leaseDurationMs %d must be > renewDeadlineMs %d > 0", ErrInvalidConfig, c.LeaseDurationMs, c.RenewDeadlineMs)
	}
	// Bound RetryPeriodMs below RenewDeadlineMs before multiplying to prevent int64 overflow.
	if c.RetryPeriodMs >= c.RenewDeadlineMs || c.RenewDeadlineMs*5 <= c.RetryPeriodMs*6 {
		return fmt.Errorf("%w: renewDeadlineMs %d must be > 1.2 * retryPeriodMs %d", ErrInvalidConfig, c.RenewDeadlineMs, c.RetryPeriodMs)
	}
	if c.ReplicaPublishIntervalMs <= 0 {
		return fmt.Errorf("%w: replicaPublishIntervalMs %d must be > 0", ErrInvalidConfig, c.ReplicaPublishIntervalMs)
	}
	if c.ReplicaStaleTimeoutMs <= 0 {
		return fmt.Errorf("%w: replicaStaleTimeoutMs %d must be > 0", ErrInvalidConfig, c.ReplicaStaleTimeoutMs)
	}
	if c.ReplicaPublishIntervalMs > math.MaxInt64/3 || c.ReplicaStaleTimeoutMs <= c.ReplicaPublishIntervalMs*3 {
		return fmt.Errorf("%w: replicaStaleTimeoutMs %d must be > 3 * replicaPublishIntervalMs %d", ErrInvalidConfig, c.ReplicaStaleTimeoutMs, c.ReplicaPublishIntervalMs)
	}
	return nil
}

func CatchUpSatisfied(observedMinRev, acquireRev int64) bool {
	return acquireRev >= 1 && observedMinRev >= acquireRev
}

func CompactionTarget(minClosedRev, minRetainedRevisions int64) int64 {
	if minRetainedRevisions < 0 {
		minRetainedRevisions = 0
	}
	if minClosedRev <= minRetainedRevisions {
		return 0
	}
	return minClosedRev - minRetainedRevisions
}

type TakeoverReason uint8

const (
	TakeoverNone TakeoverReason = iota
	TakeoverInitial
	TakeoverVacant
	TakeoverExpired
)

func (r TakeoverReason) String() string {
	switch r {
	case TakeoverNone:
		return "none"
	case TakeoverInitial:
		return "initial"
	case TakeoverVacant:
		return "vacant"
	case TakeoverExpired:
		return "expired"
	default:
		return fmt.Sprintf("TakeoverReason(%d)", r)
	}
}

type StandbyObserver struct {
	observedHbRev   int64
	observedTermRev int64
	lastObservedAt  time.Time
	initialized     bool
	observedExists  bool
}

func (o *StandbyObserver) Observe(snap Snapshot, now time.Time) {
	hbRev := snap.HeartbeatModRev
	termRev := snap.TermModRev
	if !snap.Exists {
		hbRev = 0
		termRev = 0
	}
	if !o.initialized || snap.Exists != o.observedExists || hbRev != o.observedHbRev || termRev != o.observedTermRev {
		o.observedHbRev = hbRev
		o.observedTermRev = termRev
		o.observedExists = snap.Exists
		o.lastObservedAt = now
		o.initialized = true
	}
}

func (o *StandbyObserver) EvaluateTakeover(snap Snapshot, now time.Time, cfg TimingConfig, vacantJitter time.Duration) TakeoverReason {
	o.Observe(snap, now)
	if !snap.Exists {
		return TakeoverInitial
	}
	if vacantJitter < 0 {
		vacantJitter = 0
	}
	elapsed := now.Sub(o.lastObservedAt)
	if snap.Term.State == StateVacant && elapsed >= vacantJitter {
		return TakeoverVacant
	}
	if cfg.LeaseDurationMs > 0 && elapsed >= msToDuration(cfg.LeaseDurationMs) {
		return TakeoverExpired
	}
	return TakeoverNone
}

func ShouldStepDown(lastRenewedAt, now time.Time, cfg TimingConfig) bool {
	if cfg.RenewDeadlineMs <= 0 {
		return true
	}
	return now.Sub(lastRenewedAt) >= msToDuration(cfg.RenewDeadlineMs)
}

func msToDuration(ms int64) time.Duration {
	if ms >= maxDurationMs {
		return math.MaxInt64
	}
	return time.Duration(ms) * time.Millisecond
}
