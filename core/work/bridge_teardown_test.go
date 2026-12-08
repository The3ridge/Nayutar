package work_test

import (
	"testing"

	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func TestProjectLifecyclePhaseTeardownFailed(t *testing.T) {
	cases := []struct {
		name  string
		state lifecycle.State
	}{
		{
			name: "teardown_failed_with_residual_task",
			state: lifecycle.State{
				Phase:        lifecycle.PhaseTeardownFailed,
				Failed:       true,
				NetnsCreated: true,
				CNIAdded:     2,
				Containers: []lifecycle.ContainerSlot{
					{
						ImageReady:         true,
						ContainerCreated:   true,
						TaskCreated:        true,
						HasExited:          true,
						LastExitCode:       0,
						TaskDeleteAttempts: lifecycle.DefaultDeleteTaskMaxRetries + 1,
					},
				},
			},
		},
		{
			name: "teardown_failed_minimal_state",
			state: lifecycle.State{
				Phase: lifecycle.PhaseTeardownFailed,
			},
		},
		{
			name: "teardown_failed_overrides_all_clean_exited",
			state: lifecycle.State{
				Phase:        lifecycle.PhaseTeardownFailed,
				HasExited:    true,
				LastExitCode: 0,
				Containers: []lifecycle.ContainerSlot{
					{HasExited: true, LastExitCode: 0},
					{HasExited: true, LastExitCode: 0},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := work.ProjectLifecyclePhase(tc.state); got != work.PhaseFailed {
				t.Fatalf("ProjectLifecyclePhase(%+v) = %q, want %q", tc.state, got, work.PhaseFailed)
			}
		})
	}
}
