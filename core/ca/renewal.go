package ca

import (
	"time"

	"github.com/Kaikei-e/Nayutar/core/sim"
)

const (
	RenewalBackoffBase = 5 * time.Second
	RenewalBackoffMax  = 5 * time.Minute
	DefaultDrainMargin = 5 * time.Minute
)

func defaultRand(rng sim.Rand) sim.Rand {
	if rng == nil {
		return sim.CryptoRand()
	}
	return rng
}

// NextRenewalDelay returns 50% of (notAfter - notBefore) plus uniform jitter
// within +/-5% using rng, clamped to >= 0.
func NextRenewalDelay(notBefore, notAfter time.Time, rng sim.Rand) time.Duration {
	lifetime := notAfter.Sub(notBefore)
	if lifetime <= 0 {
		return 0
	}
	rng = defaultRand(rng)
	half := lifetime / 2
	jitterMax := lifetime / 20
	if jitterMax == 0 {
		return half
	}
	span := 2*jitterMax + 1
	offset := time.Duration(rng.Int64N(int64(span))) - jitterMax
	delay := half + offset
	if delay < 0 {
		return 0
	}
	return delay
}

// RenewalBackoff returns 5s * 2^attempt capped at 5m plus uniform deterministic
// jitter in [0, base/10].
func RenewalBackoff(attempt int, rng sim.Rand) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	rng = defaultRand(rng)
	base := RenewalBackoffBase
	for range attempt {
		if base >= RenewalBackoffMax/2 {
			base = RenewalBackoffMax
			break
		}
		base *= 2
	}
	jitterMax := base / 10
	if jitterMax <= 0 {
		return base
	}
	return base + time.Duration(rng.Int64N(int64(jitterMax)+1))
}

// IsDrained reports whether now has reached maxIssuedNotAfter + clockMargin.
func IsDrained(maxIssuedNotAfter, now time.Time, clockMargin time.Duration) bool {
	if clockMargin < 0 {
		clockMargin = 0
	}
	return !now.Before(maxIssuedNotAfter.Add(clockMargin))
}
