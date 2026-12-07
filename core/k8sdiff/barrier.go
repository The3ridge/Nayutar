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
	// ProbeSentinelEnd delimits the end of captured payload in an echo TCP probe.
	ProbeSentinelEnd = "NAYUTAR_PROBE_END"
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

// TCPEchoProbeShellScript returns a POSIX shell snippet that verifies nc is available,
// reads return payload over an established TCP connection, and wraps the output in
// sentinels so probe infrastructure failures are separated from denied/empty responses.
func TCPEchoProbeShellScript(targetIP string, port int) string {
	return fmt.Sprintf(
		"command -v nc >/dev/null 2>&1 || exit 127; "+
			"if out=$(nc -w 2 %s %d); then printf '%%s\\n%%s\\n%%s\\n' %s \"$out\" %s; "+
			"else rc=$?; if [ \"$rc\" -ge 126 ]; then exit \"$rc\"; fi; "+
			"printf '%%s\\n' %s; fi",
		targetIP, port, ProbeSentinelOK, ProbeSentinelEnd, ProbeSentinelDenied,
	)
}

// ClassifyTCPProbeOutput separates probe execution/infrastructure failures from
// verified TCP allow/deny outcomes. Any execErr, missing sentinel, or ambiguous
// sentinel output fails loudly.
func ClassifyTCPProbeOutput(stdout string, execErr error) (bool, error) {
	if execErr != nil {
		return false, fmt.Errorf("k8sdiff: probe execution failed: %w", execErr)
	}
	okCount, deniedCount := 0, 0
	for _, line := range strings.Split(stdout, "\n") {
		switch strings.TrimSpace(line) {
		case ProbeSentinelOK:
			okCount++
		case ProbeSentinelDenied:
			deniedCount++
		}
	}
	if okCount > 0 && deniedCount > 0 {
		return false, fmt.Errorf("k8sdiff: probe produced conflicting sentinels (output=%q)", strings.TrimSpace(stdout))
	}
	if okCount > 1 || deniedCount > 1 {
		return false, fmt.Errorf("k8sdiff: probe produced repeated sentinels (output=%q)", strings.TrimSpace(stdout))
	}
	if okCount == 1 {
		return true, nil
	}
	if deniedCount == 1 {
		return false, nil
	}
	return false, fmt.Errorf("k8sdiff: probe produced no recognized sentinel (output=%q)", strings.TrimSpace(stdout))
}

// ClassifyTCPEchoProbeOutput separates probe execution/infrastructure failures from
// verified established-return payload reception. Any execErr, missing sentinel, or ambiguous output fails loudly.
func ClassifyTCPEchoProbeOutput(stdout, wantSubstr string, execErr error) (bool, error) {
	if wantSubstr == "" {
		return false, errors.New("k8sdiff: echo probe requires a non-empty expected payload")
	}
	if execErr != nil {
		return false, fmt.Errorf("k8sdiff: echo probe execution failed: %w", execErr)
	}
	lines := strings.Split(stdout, "\n")
	okIdx, endIdx := -1, -1
	okCount, endCount, deniedCount := 0, 0, 0
	for i, line := range lines {
		switch strings.TrimSpace(line) {
		case ProbeSentinelOK:
			okCount++
			if okIdx == -1 {
				okIdx = i
			}
		case ProbeSentinelEnd:
			endCount++
			if endIdx == -1 {
				endIdx = i
			}
		case ProbeSentinelDenied:
			deniedCount++
		}
	}
	if deniedCount > 0 && (okCount > 0 || endCount > 0) {
		return false, fmt.Errorf("k8sdiff: echo probe produced conflicting sentinels (output=%q)", strings.TrimSpace(stdout))
	}
	if deniedCount > 1 || okCount > 1 || endCount > 1 {
		return false, fmt.Errorf("k8sdiff: echo probe produced repeated sentinels (output=%q)", strings.TrimSpace(stdout))
	}
	if deniedCount == 1 {
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" && trimmed != ProbeSentinelDenied {
				return false, fmt.Errorf("k8sdiff: echo probe denied output contains unexpected text (output=%q)", strings.TrimSpace(stdout))
			}
		}
		return false, nil
	}
	if okCount == 1 {
		if endCount == 0 || endIdx <= okIdx {
			return false, fmt.Errorf("k8sdiff: echo probe missing end sentinel (output=%q)", strings.TrimSpace(stdout))
		}
		for i, line := range lines {
			if i >= okIdx && i <= endIdx {
				continue
			}
			if strings.TrimSpace(line) != "" {
				return false, fmt.Errorf("k8sdiff: echo probe output contains unexpected text outside sentinels (output=%q)", strings.TrimSpace(stdout))
			}
		}
		return strings.Contains(strings.Join(lines[okIdx+1:endIdx], "\n"), wantSubstr), nil
	}
	return false, fmt.Errorf("k8sdiff: echo probe produced no recognized sentinel (output=%q)", strings.TrimSpace(stdout))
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

const defaultMinConsistentlySamples = 3

// Consistently verifies that cond holds continuously across window and at least
// defaultMinConsistentlySamples sequential evaluations when polled on clock every
// interval. Any false result or non-nil error fails immediately.
func Consistently(
	ctx context.Context,
	clock sim.Clock,
	window time.Duration,
	interval time.Duration,
	cond func(context.Context) (bool, error),
) error {
	return ConsistentlyAtLeast(ctx, clock, window, interval, defaultMinConsistentlySamples, cond)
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
