package clustersim

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"slices"
	"time"

	"github.com/Kaikei-e/Nayutar/core/sim"
)

const (
	// ControllerDelayRandStream is the dedicated Queue.SubRand stream for controller event delays.
	ControllerDelayRandStream uint64 = 1 << 20
	// ControllerFaultRandStream is kept separate from ControllerDelayRandStream so fault draws never shift delays.
	ControllerFaultRandStream uint64 = (1 << 20) + 1
	// JitterFreeDelayMs is the fixed delay used by reference runs and jitter-free perturbation runs.
	JitterFreeDelayMs int64 = 1
)

// ControllerDelayCandidatesMs is the fixed candidate set for selecting per-scenario delay bound D.
var ControllerDelayCandidatesMs = []int64{2, 5, 10, 20, 50, 100, 200, 400}

// DelayScheduler retains a single deterministic stream per run and draws uniform integer delays in [1, D] ms.
type DelayScheduler struct {
	rng        sim.Rand
	maxDelayMs int64
	jitterFree bool
	drawCount  uint64
}

// NewDelayScheduler creates the per-run DelayScheduler bound to q's ControllerDelayRandStream.
func NewDelayScheduler(q *sim.Queue, maxDelayMs int64, jitterFree bool) *DelayScheduler {
	if maxDelayMs < 1 {
		maxDelayMs = 1
	}
	var rng sim.Rand
	if q != nil {
		rng = q.SubRand(ControllerDelayRandStream)
	}
	return &DelayScheduler{
		rng:        rng,
		maxDelayMs: maxDelayMs,
		jitterFree: jitterFree,
	}
}

// DrawDelayMs returns JitterFreeDelayMs without consuming randomness when jitter-free,
// otherwise a uniform integer in [1, D] inclusive using rejection sampling via sim.Rand.Int64N.
func (s *DelayScheduler) DrawDelayMs() int64 {
	if s.jitterFree {
		return JitterFreeDelayMs
	}
	s.drawCount++
	if s.rng == nil || s.maxDelayMs <= 1 {
		return 1
	}
	return 1 + s.rng.Int64N(s.maxDelayMs)
}

// DrawCount returns how many seeded delay draws were consumed in this run.
func (s *DelayScheduler) DrawCount() uint64 { return s.drawCount }

// MaxDelayMs returns the configured upper bound D in milliseconds.
func (s *DelayScheduler) MaxDelayMs() int64 { return s.maxDelayMs }

// JitterFree reports whether fixed 1 ms delays are active.
func (s *DelayScheduler) JitterFree() bool { return s.jitterFree }

// DurationToMsCeil converts d to integer milliseconds rounding any positive sub-millisecond remainder up.
func DurationToMsCeil(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	ms := int64(d / time.Millisecond)
	if d%time.Millisecond != 0 {
		ms++
	}
	return ms
}

// UntimedEvent is the canonical 5-tuple used for untimed run identity (no timestamp, no store revision).
type UntimedEvent struct {
	Controller string
	EventKind  string
	Target     string
	ReadClass  string
	Outcome    string
}

// UntimedSignatureBuilder incrementally hashes length-prefixed UntimedEvent 5-tuples using SHA-256.
type UntimedSignatureBuilder struct {
	h      hash.Hash
	count  uint64
	keep   bool
	events []UntimedEvent
}

// NewUntimedSignatureBuilder creates an incremental SHA-256 signature builder.
// When retainEvents is true, recorded tuples are retained for inspection via Events.
func NewUntimedSignatureBuilder(retainEvents bool) *UntimedSignatureBuilder {
	return &UntimedSignatureBuilder{
		h:    sha256.New(),
		keep: retainEvents,
	}
}

// Record appends one UntimedEvent 5-tuple to the digest.
func (b *UntimedSignatureBuilder) Record(ev UntimedEvent) {
	writeLenPrefixedString(b.h, ev.Controller)
	writeLenPrefixedString(b.h, ev.EventKind)
	writeLenPrefixedString(b.h, ev.Target)
	writeLenPrefixedString(b.h, ev.ReadClass)
	writeLenPrefixedString(b.h, ev.Outcome)
	b.count++
	if b.keep {
		b.events = append(b.events, ev)
	}
}

// Count returns the number of recorded 5-tuples.
func (b *UntimedSignatureBuilder) Count() uint64 { return b.count }

// Events returns a copy of retained tuples (nil unless retainEvents was true).
func (b *UntimedSignatureBuilder) Events() []UntimedEvent {
	if !b.keep {
		return nil
	}
	return slices.Clone(b.events)
}

// Digest returns the hex-encoded SHA-256 digest of all recorded 5-tuples.
func (b *UntimedSignatureBuilder) Digest() string {
	return hex.EncodeToString(b.h.Sum(nil))
}

// HashUntimedEvents computes the canonical SHA-256 hex digest of events.
func HashUntimedEvents(events []UntimedEvent) string {
	b := NewUntimedSignatureBuilder(false)
	for _, ev := range events {
		b.Record(ev)
	}
	return b.Digest()
}

func writeLenPrefixedString(h hash.Hash, s string) {
	var lenBuf [8]byte
	binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(s)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write([]byte(s))
}

// DelaySweepSample is the outcome of one (delayMs, seed) run in SweepDelayD.
type DelaySweepSample struct {
	Signature          string
	HasRealCASConflict bool
}

// DelaySweepEntry summarizes distinct untimed signatures and informational CAS conflict count for one D.
type DelaySweepEntry struct {
	DelayMs             int64
	Runs                int
	DistinctSignatures  int
	RealCASConflictRuns int
}

// RealCASFraction returns the informational fraction of runs with at least one real CAS conflict.
func (e DelaySweepEntry) RealCASFraction() float64 {
	if e.Runs == 0 {
		return 0
	}
	return float64(e.RealCASConflictRuns) / float64(e.Runs)
}

// DelaySweepResult holds all candidate measurements and the smallest D maximizing DistinctSignatures.
type DelaySweepResult struct {
	ChosenDelayMs int64
	MaxDistinct   int
	Entries       []DelaySweepEntry
}

// SweepDelayD evaluates each candidate D over selectionSeeds, counts distinct untimed 5-tuple
// signatures, picks the smallest D achieving the maximum distinct count, and reports real CAS
// conflict run counts without optimizing for them.
func SweepDelayD(
	candidates []int64,
	selectionSeeds []uint64,
	run func(delayMs int64, seed uint64) DelaySweepSample,
) DelaySweepResult {
	if len(candidates) == 0 {
		candidates = ControllerDelayCandidatesMs
	}
	res := DelaySweepResult{
		Entries: make([]DelaySweepEntry, 0, len(candidates)),
	}
	bestIdx := -1
	for _, d := range candidates {
		seen := make(map[string]struct{}, len(selectionSeeds))
		entry := DelaySweepEntry{
			DelayMs: d,
			Runs:    len(selectionSeeds),
		}
		for _, seed := range selectionSeeds {
			sample := run(d, seed)
			seen[sample.Signature] = struct{}{}
			if sample.HasRealCASConflict {
				entry.RealCASConflictRuns++
			}
		}
		entry.DistinctSignatures = len(seen)
		res.Entries = append(res.Entries, entry)
		idx := len(res.Entries) - 1
		if bestIdx < 0 ||
			entry.DistinctSignatures > res.Entries[bestIdx].DistinctSignatures ||
			(entry.DistinctSignatures == res.Entries[bestIdx].DistinctSignatures && entry.DelayMs < res.Entries[bestIdx].DelayMs) {
			bestIdx = idx
		}
	}
	if bestIdx >= 0 {
		res.ChosenDelayMs = res.Entries[bestIdx].DelayMs
		res.MaxDistinct = res.Entries[bestIdx].DistinctSignatures
	}
	return res
}
