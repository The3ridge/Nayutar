package k8sdiff

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Kaikei-e/Nayutar/core/sim"
)

const (
	// ProbeSentinelOK is printed when the in-container TCP probe succeeds.
	ProbeSentinelOK = "NAYUTAR_PROBE_OK"
	// ProbeSentinelDenied is printed when the in-container TCP probe runs cleanly
	// and observes a connection refusal or timeout.
	ProbeSentinelDenied = "NAYUTAR_PROBE_DENIED"
)

// TCPProbeShellScript returns a POSIX shell snippet that verifies nc is available
// and prints a distinct sentinel for connection success vs. connection failure.
func TCPProbeShellScript(targetIP string, port int) string {
	return fmt.Sprintf(
		"command -v nc >/dev/null 2>&1 || exit 127; "+
			"if nc -z -w 1 %s %d; then printf '%%s\\n' %s; "+
			"else rc=$?; if [ \"$rc\" -ge 126 ]; then exit \"$rc\"; fi; "+
			"printf '%%s\\n' %s; fi",
		targetIP, port, ProbeSentinelOK, ProbeSentinelDenied,
	)
}

// ClassifyTCPProbeOutput separates probe execution/infrastructure failures from
// verified TCP allow/deny outcomes. Any execErr or missing sentinel fails loudly.
func ClassifyTCPProbeOutput(stdout string, execErr error) (bool, error) {
	if execErr != nil {
		return false, fmt.Errorf("k8sdiff: probe execution failed: %w", execErr)
	}
	for _, line := range strings.Split(stdout, "\n") {
		switch strings.TrimSpace(line) {
		case ProbeSentinelOK:
			return true, nil
		case ProbeSentinelDenied:
			return false, nil
		}
	}
	return false, fmt.Errorf("k8sdiff: probe produced no recognized sentinel (output=%q)", strings.TrimSpace(stdout))
}

// Eventually polls cond on clock every interval until cond returns (true, nil) or
// timeout elapses. It never calls time.Sleep and cancels cleanly when ctx ends.
func Eventually(
	ctx context.Context,
	clock sim.Clock,
	timeout time.Duration,
	interval time.Duration,
	cond func(context.Context) (bool, error),
) error {
	if clock == nil {
		return errors.New("k8sdiff: Eventually requires a non-nil sim.Clock")
	}
	if timeout <= 0 {
		return fmt.Errorf("k8sdiff: Eventually timeout must be > 0, got %s", timeout)
	}
	if interval <= 0 {
		return fmt.Errorf("k8sdiff: Eventually interval must be > 0, got %s", interval)
	}
	if cond == nil {
		return errors.New("k8sdiff: Eventually requires a non-nil condition")
	}

	tctx, cancel := sim.WithTimeout(ctx, clock, timeout)
	defer cancel()

	var lastErr error
	for {
		ok, err := cond(tctx)
		if err == nil && ok {
			return nil
		}
		if err != nil {
			lastErr = err
		}
		if err := waitTick(tctx, clock, interval); err != nil {
			if lastErr != nil {
				return fmt.Errorf("k8sdiff: Eventually timed out after %s (%w); last error: %w", timeout, err, lastErr)
			}
			return fmt.Errorf("k8sdiff: Eventually condition not satisfied after %s (%w)", timeout, err)
		}
	}
}

// Consistently verifies that cond holds continuously across window when polled on
// clock every interval. Any false result or non-nil error fails immediately.
func Consistently(
	ctx context.Context,
	clock sim.Clock,
	window time.Duration,
	interval time.Duration,
	cond func(context.Context) (bool, error),
) error {
	return ConsistentlyAtLeast(ctx, clock, window, interval, 1, cond)
}

// ConsistentlyAtLeast verifies that cond holds across at least window AND at least
// minSamples sequential evaluations, preventing slow probes from collapsing to a
// single-sample check. Any false result or non-nil error fails immediately.
func ConsistentlyAtLeast(
	ctx context.Context,
	clock sim.Clock,
	window time.Duration,
	interval time.Duration,
	minSamples int,
	cond func(context.Context) (bool, error),
) error {
	if clock == nil {
		return errors.New("k8sdiff: Consistently requires a non-nil sim.Clock")
	}
	if window <= 0 {
		return fmt.Errorf("k8sdiff: Consistently window must be > 0, got %s", window)
	}
	if interval <= 0 {
		return fmt.Errorf("k8sdiff: Consistently interval must be > 0, got %s", interval)
	}
	if minSamples < 1 {
		return fmt.Errorf("k8sdiff: Consistently minSamples must be >= 1, got %d", minSamples)
	}
	if cond == nil {
		return errors.New("k8sdiff: Consistently requires a non-nil condition")
	}

	deadline := clock.Now().Add(window)
	samples := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		ok, err := cond(ctx)
		if err != nil {
			return fmt.Errorf("k8sdiff: Consistently failed on sample %d: %w", samples+1, err)
		}
		if !ok {
			return fmt.Errorf("k8sdiff: Consistently condition became false on sample %d", samples+1)
		}
		samples++
		now := clock.Now()
		if !now.Before(deadline) && samples >= minSamples {
			return nil
		}
		wait := interval
		if samples >= minSamples {
			if rem := deadline.Sub(now); rem < wait {
				wait = rem
			}
		}
		if err := waitTick(ctx, clock, wait); err != nil {
			return err
		}
	}
}

func waitTick(ctx context.Context, clock sim.Clock, d time.Duration) error {
	if tc, ok := clock.(sim.TimerClock); ok {
		tm := tc.NewTimer(d)
		defer tm.Stop()
		select {
		case <-tm.C():
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	select {
	case <-clock.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
