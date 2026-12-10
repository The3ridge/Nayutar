package node_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/node/nodesim"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func testUnit(policy lifecycle.RestartPolicy) node.UnitSpec {
	return node.UnitSpec{
		ID:           "test-unit",
		RuntimeClass: node.DefaultRuntimeClass,
		Containers: []node.UnitContainerSpec{
			{
				Name:  "app",
				Order: 10,
				Image: "oci.local/app:v1",
			},
		},
		Lifecycle: lifecycle.Spec{
			RestartPolicy:  policy,
			StopGraceMs:    2000,
			BackoffBaseMs:  1000,
			BackoffMaxMs:   8000,
			BackoffResetMs: 10000,
			CNICount:       2,
			ContainerCount: 1,
		},
	}
}

func multiContainerUnit(unitID string, policy lifecycle.RestartPolicy, names ...string) node.UnitSpec {
	containers := make([]node.UnitContainerSpec, len(names))
	for i, name := range names {
		containers[i] = node.UnitContainerSpec{
			Name:  name,
			Order: int64(10 * (i + 1)),
			Image: "oci.local/" + name + ":v1",
		}
	}
	return node.UnitSpec{
		ID:           unitID,
		RuntimeClass: node.DefaultRuntimeClass,
		Containers:   containers,
		Lifecycle: lifecycle.Spec{
			RestartPolicy:  policy,
			StopGraceMs:    2000,
			BackoffBaseMs:  1000,
			BackoffMaxMs:   8000,
			BackoffResetMs: 10000,
			CNICount:       2,
			ContainerCount: len(names),
		},
	}
}

func opSequence(ops []nodesim.OpRecord) []string {
	out := make([]string, len(ops))
	for i, op := range ops {
		out[i] = op.Op + ":" + op.Detail
	}
	return out
}

type waitErrRuntime struct {
	node.Runtime
	waitErr error
}

func (r *waitErrRuntime) StartTask(_ context.Context, _ string) (<-chan node.ExitResult, error) {
	ch := make(chan node.ExitResult, 1)
	ch <- node.ExitResult{ExitCode: 255, Err: r.waitErr}
	close(ch)
	return ch, nil
}

type abortableDeleteRuntime struct {
	node.Runtime
	abort atomic.Bool
}

func (r *abortableDeleteRuntime) DeleteTask(ctx context.Context, containerID string) error {
	if r.abort.Load() {
		return nil
	}
	return r.Runtime.DeleteTask(ctx, containerID)
}

func deleteTaskTimes(world *nodesim.World) []int64 {
	var times []int64
	for _, op := range world.Ops() {
		if op.Op == "delete_task" {
			times = append(times, op.TimeMs)
		}
	}
	return times
}

func TestNewRunnerValidation(t *testing.T) {
	world := nodesim.NewWorld(node.RealClock(), 2, nodesim.DefaultFaults())

	cases := []struct {
		name    string
		unit    node.UnitSpec
		wantErr string
	}{
		{
			name:    "empty_unit_id",
			unit:    node.UnitSpec{},
			wantErr: "unit id",
		},
		{
			name: "zero_containers",
			unit: node.UnitSpec{
				ID: "u1",
			},
			wantErr: "container count",
		},
		{
			name: "duplicate_container_names",
			unit: node.UnitSpec{
				ID: "u1",
				Containers: []node.UnitContainerSpec{
					{Name: "app", Order: 10, Image: "img:1"},
					{Name: "app", Order: 20, Image: "img:2"},
				},
				Lifecycle: lifecycle.Spec{
					RestartPolicy:  lifecycle.RestartNever,
					BackoffBaseMs:  1000,
					BackoffMaxMs:   2000,
					CNICount:       2,
					ContainerCount: 2,
				},
			},
			wantErr: "duplicate",
		},
		{
			name: "mismatched_lifecycle_container_count",
			unit: node.UnitSpec{
				ID: "u1",
				Containers: []node.UnitContainerSpec{
					{Name: "app", Order: 10, Image: "img:1"},
				},
				Lifecycle: lifecycle.Spec{
					RestartPolicy:  lifecycle.RestartNever,
					BackoffBaseMs:  1000,
					BackoffMaxMs:   2000,
					CNICount:       2,
					ContainerCount: 2,
				},
			},
			wantErr: "lifecycle container count",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := node.NewRunner(node.RunnerConfig{
				Unit:    tc.unit,
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("NewRunner err = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestRunnerPartialFailureRollbacks(t *testing.T) {
	appID := node.ContainerID("test-unit", "app")

	cases := []struct {
		name     string
		faults   func() nodesim.Faults
		wantTail []string
	}{
		{
			name: "cni_step0_failure",
			faults: func() nodesim.Faults {
				f := nodesim.DefaultFaults()
				f.FailAddCNIStep = 0
				return f
			},
			wantTail: []string{
				"create_netns:/sim/netns/test-unit",
				"add_cni:test-unit:0",
				"del_cni:test-unit:0",
				"remove_netns:test-unit",
			},
		},
		{
			name: "cni_step1_failure_frees_ipam",
			faults: func() nodesim.Faults {
				f := nodesim.DefaultFaults()
				f.FailAddCNIStep = 1
				f.LeakIPBeforeStep1Fail = true
				return f
			},
			wantTail: []string{
				"create_netns:/sim/netns/test-unit",
				"add_cni:test-unit:0",
				"add_cni:test-unit:1",
				"del_cni:test-unit:1",
				"del_cni:test-unit:0",
				"remove_netns:test-unit",
			},
		},
		{
			name: "create_container_failure",
			faults: func() nodesim.Faults {
				f := nodesim.DefaultFaults()
				f.FailCreateContainer = true
				return f
			},
			wantTail: []string{
				"create_netns:/sim/netns/test-unit",
				"add_cni:test-unit:0",
				"add_cni:test-unit:1",
				"ensure_image:oci.local/app:v1",
				"create_container:" + appID,
				"del_cni:test-unit:1",
				"del_cni:test-unit:0",
				"remove_netns:test-unit",
			},
		},
		{
			name: "start_task_failure",
			faults: func() nodesim.Faults {
				f := nodesim.DefaultFaults()
				f.FailStartTask = true
				return f
			},
			wantTail: []string{
				"create_netns:/sim/netns/test-unit",
				"add_cni:test-unit:0",
				"add_cni:test-unit:1",
				"ensure_image:oci.local/app:v1",
				"create_container:" + appID,
				"start_task:" + appID,
				"delete_container:" + appID,
				"del_cni:test-unit:1",
				"del_cni:test-unit:0",
				"remove_netns:test-unit",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				world := nodesim.NewWorld(node.RealClock(), 2, tc.faults())
				r, err := node.NewRunner(node.RunnerConfig{
					Unit:    testUnit(lifecycle.RestartAlways),
					Runtime: world,
					Netns:   world,
					CNI:     world,
				})
				if err != nil {
					t.Fatalf("NewRunner: %v", err)
				}
				st, runErr := r.Run(context.Background())
				if runErr == nil || !st.Failed || st.Phase != lifecycle.PhaseStopped || !st.ResourcesEmpty() {
					t.Fatalf("unexpected result: st=%+v err=%v", st, runErr)
				}
				if err := world.AssertClean(); err != nil {
					t.Fatal(err)
				}
				got := opSequence(world.Ops())
				if !reflect.DeepEqual(got, tc.wantTail) {
					t.Fatalf("ops = %v, want %v", got, tc.wantTail)
				}
			})
		})
	}
}

func TestRunnerRestartPoliciesExitZeroAndNonZero(t *testing.T) {
	cases := []struct {
		name         string
		policy       lifecycle.RestartPolicy
		exitCodes    []uint32
		wantRestarts int
		wantLastCode uint32
	}{
		{
			name:         "never_nonzero",
			policy:       lifecycle.RestartNever,
			exitCodes:    []uint32{7},
			wantRestarts: 0,
			wantLastCode: 7,
		},
		{
			name:         "onFailure_zero_stops",
			policy:       lifecycle.RestartOnFailure,
			exitCodes:    []uint32{0},
			wantRestarts: 0,
			wantLastCode: 0,
		},
		{
			name:         "onFailure_nonzero_then_zero",
			policy:       lifecycle.RestartOnFailure,
			exitCodes:    []uint32{2, 3, 0},
			wantRestarts: 2,
			wantLastCode: 0,
		},
		{
			name:         "always_restarts_on_zero",
			policy:       lifecycle.RestartAlways,
			exitCodes:    []uint32{0, 0},
			wantRestarts: 2,
			wantLastCode: 143,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := nodesim.DefaultFaults()
				f.TaskBehavior = func(attempt int, _ node.ContainerSpec) nodesim.TaskScript {
					if attempt < len(tc.exitCodes) {
						return nodesim.TaskScript{RunDuration: 100 * time.Millisecond, ExitCode: tc.exitCodes[attempt]}
					}
					return nodesim.TaskScript{RunDuration: 0}
				}
				world := nodesim.NewWorld(node.RealClock(), 2, f)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()

				r, err := node.NewRunner(node.RunnerConfig{
					Unit:    testUnit(tc.policy),
					Runtime: world,
					Netns:   world,
					CNI:     world,
					OnTransition: func(st lifecycle.State) {
						if tc.policy == lifecycle.RestartAlways && st.Phase == lifecycle.PhaseRunning && st.RestartCount == tc.wantRestarts {
							cancel()
						}
					},
				})
				if err != nil {
					t.Fatalf("NewRunner: %v", err)
				}
				st, runErr := r.Run(ctx)
				if runErr != nil {
					t.Fatalf("Run failed: %v", runErr)
				}
				if err := world.AssertClean(); err != nil {
					t.Fatal(err)
				}
				if st.RestartCount != tc.wantRestarts || !st.HasExited || st.LastExitCode != tc.wantLastCode {
					t.Fatalf("got restarts=%d hasExited=%v code=%d, want restarts=%d code=%d",
						st.RestartCount, st.HasExited, st.LastExitCode, tc.wantRestarts, tc.wantLastCode)
				}
			})
		})
	}
}

func TestRunnerSIGTERMTimeoutEscalatesToSIGKILL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := nodesim.DefaultFaults()
		f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
			return nodesim.TaskScript{RunDuration: 0, IgnoreSIGTERM: true}
		}
		world := nodesim.NewWorld(node.RealClock(), 2, f)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		r, err := node.NewRunner(node.RunnerConfig{
			Unit:    testUnit(lifecycle.RestartAlways),
			Runtime: world,
			Netns:   world,
			CNI:     world,
			OnTransition: func(st lifecycle.State) {
				if st.Phase == lifecycle.PhaseRunning {
					cancel()
				}
			},
		})
		if err != nil {
			t.Fatalf("NewRunner: %v", err)
		}
		st, runErr := r.Run(ctx)
		if runErr != nil {
			t.Fatalf("Run failed: %v", runErr)
		}
		if err := world.AssertClean(); err != nil {
			t.Fatal(err)
		}
		if st.LastExitCode != 137 {
			t.Fatalf("got exit code %d, want 137 after SIGKILL escalation", st.LastExitCode)
		}

		appID := node.ContainerID("test-unit", "app")
		var termMs, killMs int64 = -1, -1
		for _, op := range world.Ops() {
			if op.Op == "signal_task" && op.Detail == appID+":15" {
				termMs = op.TimeMs
			}
			if op.Op == "signal_task" && op.Detail == appID+":9" {
				killMs = op.TimeMs
			}
		}
		if termMs < 0 || killMs < 0 {
			t.Fatalf("expected both SIGTERM and SIGKILL, ops=%+v", world.Ops())
		}
		if killMs-termMs < 2000 {
			t.Fatalf("SIGKILL sent too early: term=%d kill=%d grace=2000", termMs, killMs)
		}
	})
}

func TestRunnerBackoffResetAfterHealthyRunAndVanishedNetnsCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := nodesim.DefaultFaults()
		f.TaskBehavior = func(attempt int, _ node.ContainerSpec) nodesim.TaskScript {
			switch attempt {
			case 0:
				return nodesim.TaskScript{RunDuration: 500 * time.Millisecond, ExitCode: 1}
			case 1:
				return nodesim.TaskScript{RunDuration: 500 * time.Millisecond, ExitCode: 1}
			case 2:
				// Run longer than BackoffResetMs (10s) to trigger backoff reset.
				return nodesim.TaskScript{RunDuration: 12 * time.Second, ExitCode: 1}
			case 3:
				return nodesim.TaskScript{RunDuration: 500 * time.Millisecond, ExitCode: 0}
			default:
				return nodesim.TaskScript{RunDuration: 0}
			}
		}
		world := nodesim.NewWorld(node.RealClock(), 2, f)
		r, err := node.NewRunner(node.RunnerConfig{
			Unit:    testUnit(lifecycle.RestartOnFailure),
			Runtime: world,
			Netns:   world,
			CNI:     world,
		})
		if err != nil {
			t.Fatalf("NewRunner: %v", err)
		}
		st, runErr := r.Run(context.Background())
		if runErr != nil {
			t.Fatalf("Run failed: %v", runErr)
		}
		if err := world.AssertClean(); err != nil {
			t.Fatal(err)
		}
		if st.RestartCount != 3 || st.LastExitCode != 0 {
			t.Fatalf("unexpected state: %+v", st)
		}

		var starts []int64
		for _, op := range world.Ops() {
			if op.Op == "start_task" {
				starts = append(starts, op.TimeMs)
			}
		}
		if len(starts) != 4 {
			t.Fatalf("got %d starts (%v), want 4", len(starts), starts)
		}
		// start0=0, exit0=500, start1=1500; exit1=2000, start2=4000; exit2=16000, start3=17000.
		if starts[1]-starts[0] != 1500 || starts[2]-starts[1] != 2500 || starts[3]-starts[2] != 13000 {
			t.Fatalf("unexpected start intervals: starts=%v", starts)
		}
	})

	t.Run("vanished_netns_still_runs_cni_del", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.VanishNetnsAfterStart = true
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 100 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    testUnit(lifecycle.RestartOnFailure),
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			if _, err := r.Run(context.Background()); err != nil {
				t.Fatalf("Run failed: %v", err)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("wait_transport_error_fails_closed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			world := nodesim.NewWorld(node.RealClock(), 2, nodesim.DefaultFaults())
			waitErr := errors.New("wait rpc stream lost")
			rt := &waitErrRuntime{Runtime: world, waitErr: waitErr}
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    testUnit(lifecycle.RestartNever),
				Runtime: rt,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(context.Background())
			if !errors.Is(runErr, waitErr) {
				t.Fatalf("Run err = %v, want wrapped %v", runErr, waitErr)
			}
			if st.Phase != lifecycle.PhaseStopped || !st.ResourcesEmpty() || st.LastExitCode != 255 {
				t.Fatalf("unexpected state after wait error: %+v", st)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("single_use_runner", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 10 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    testUnit(lifecycle.RestartNever),
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			if _, err := r.Run(context.Background()); err != nil {
				t.Fatalf("first Run failed: %v", err)
			}
			if _, err := r.Run(context.Background()); !errors.Is(err, node.ErrAlreadyRun) {
				t.Fatalf("second Run err = %v, want ErrAlreadyRun", err)
			}
		})
	})
}

func TestRunnerMultiContainerCoordination(t *testing.T) {
	t.Run("peer_clean_exit_keeps_running_then_all_clean_completes_in_reverse_order", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, spec node.ContainerSpec) nodesim.TaskScript {
				if spec.Name == "first" {
					return nodesim.TaskScript{RunDuration: 50 * time.Millisecond, ExitCode: 0}
				}
				return nodesim.TaskScript{RunDuration: 150 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			unit := multiContainerUnit("peer-ok", lifecycle.RestartNever, "first", "second")

			sawRunningWithFirstExited := false
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    unit,
				Runtime: world,
				Netns:   world,
				CNI:     world,
				OnTransition: func(st lifecycle.State) {
					if st.Phase == lifecycle.PhaseRunning &&
						st.Containers[0].HasExited && !st.Containers[0].TaskRunning &&
						st.Containers[1].TaskRunning && !st.HasExited {
						sawRunningWithFirstExited = true
					}
				},
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(context.Background())
			if runErr != nil {
				t.Fatalf("Run failed: %v", runErr)
			}
			if !sawRunningWithFirstExited {
				t.Fatal("expected unit to remain PhaseRunning with HasExited=false after first peer exited 0")
			}
			if !st.HasExited || st.LastExitCode != 0 || st.Failed || !st.AllCleanExited() {
				t.Fatalf("unexpected final state: %+v", st)
			}
			if !st.Containers[0].HasExited || st.Containers[0].LastExitCode != 0 ||
				!st.Containers[1].HasExited || st.Containers[1].LastExitCode != 0 {
				t.Fatalf("unexpected per-container exit states: %+v", st.Containers)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}

			c0 := node.ContainerID("peer-ok", "first")
			c1 := node.ContainerID("peer-ok", "second")
			var firstExitMs, secondExitMs int64 = -1, -1
			for _, op := range world.Ops() {
				if op.Op == "task_exited" && op.Detail == c0+":0" {
					firstExitMs = op.TimeMs
				}
				if op.Op == "task_exited" && op.Detail == c1+":0" {
					secondExitMs = op.TimeMs
				}
			}
			if firstExitMs != 50 || secondExitMs != 150 {
				t.Fatalf("unexpected exit times: first=%dms second=%dms, want 50ms and 150ms", firstExitMs, secondExitMs)
			}
			wantOps := []string{
				"create_netns:/sim/netns/peer-ok",
				"add_cni:peer-ok:0",
				"add_cni:peer-ok:1",
				"ensure_image:oci.local/first:v1",
				"ensure_image:oci.local/second:v1",
				"create_container:" + c0,
				"create_container:" + c1,
				"start_task:" + c0 + "#0",
				"start_task:" + c1 + "#0",
				"task_exited:" + c0 + ":0",
				"task_exited:" + c1 + ":0",
				"delete_task:" + c1,
				"delete_task:" + c0,
				"delete_container:" + c1,
				"delete_container:" + c0,
				"del_cni:peer-ok:1",
				"del_cni:peer-ok:0",
				"remove_netns:peer-ok",
			}
			if got := opSequence(world.Ops()); !reflect.DeepEqual(got, wantOps) {
				t.Fatalf("ops =\n%v\nwant\n%v", got, wantOps)
			}
		})
	})

	t.Run("peer_failure_after_clean_exit_under_onFailure_restarts_all_peers", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(attempt int, spec node.ContainerSpec) nodesim.TaskScript {
				if attempt == 0 {
					if spec.Name == "first" {
						return nodesim.TaskScript{RunDuration: 40 * time.Millisecond, ExitCode: 0}
					}
					return nodesim.TaskScript{RunDuration: 90 * time.Millisecond, ExitCode: 2}
				}
				if spec.Name == "first" {
					return nodesim.TaskScript{RunDuration: 40 * time.Millisecond, ExitCode: 0}
				}
				return nodesim.TaskScript{RunDuration: 80 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			unit := multiContainerUnit("peer-restart", lifecycle.RestartOnFailure, "first", "second")
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    unit,
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(context.Background())
			if runErr != nil {
				t.Fatalf("Run failed: %v", runErr)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
			if st.RestartCount != 1 || !st.HasExited || st.LastExitCode != 0 || !st.AllCleanExited() {
				t.Fatalf("unexpected final state: %+v", st)
			}
			c0 := node.ContainerID("peer-restart", "first")
			c1 := node.ContainerID("peer-restart", "second")
			wantRestartSubseq := []string{
				"delete_task:" + c1,
				"delete_task:" + c0,
				"delete_container:" + c1,
				"delete_container:" + c0,
				"create_container:" + c0,
				"create_container:" + c1,
				"start_task:" + c0 + "#1",
				"start_task:" + c1 + "#1",
			}
			got := opSequence(world.Ops())
			idx := 0
			for _, op := range got {
				if idx < len(wantRestartSubseq) && op == wantRestartSubseq[idx] {
					idx++
				}
			}
			if idx != len(wantRestartSubseq) {
				t.Fatalf("ops did not contain reverse teardown and forward restart of both peers:\ngot=%v\nwant subseq=%v", got, wantRestartSubseq)
			}
		})
	})

	t.Run("peer_failure_while_other_running_under_onFailure_restarts_both", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(attempt int, spec node.ContainerSpec) nodesim.TaskScript {
				if attempt == 0 {
					if spec.Name == "first" {
						return nodesim.TaskScript{RunDuration: 0}
					}
					return nodesim.TaskScript{RunDuration: 50 * time.Millisecond, ExitCode: 3}
				}
				if spec.Name == "first" {
					return nodesim.TaskScript{RunDuration: 30 * time.Millisecond, ExitCode: 0}
				}
				return nodesim.TaskScript{RunDuration: 60 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			unit := multiContainerUnit("peer-live-fail", lifecycle.RestartOnFailure, "first", "second")
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    unit,
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(context.Background())
			if runErr != nil {
				t.Fatalf("Run failed: %v", runErr)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
			if st.RestartCount != 1 || !st.HasExited || st.LastExitCode != 0 || !st.AllCleanExited() {
				t.Fatalf("unexpected final state: %+v", st)
			}
			c0 := node.ContainerID("peer-live-fail", "first")
			c1 := node.ContainerID("peer-live-fail", "second")
			wantSubseq := []string{
				"task_exited:" + c1 + ":3",
				"signal_task:" + c0 + ":15",
				"task_exited:" + c0 + ":143",
				"delete_task:" + c1,
				"delete_task:" + c0,
				"delete_container:" + c1,
				"delete_container:" + c0,
				"create_container:" + c0,
				"create_container:" + c1,
				"start_task:" + c0 + "#1",
				"start_task:" + c1 + "#1",
			}
			got := opSequence(world.Ops())
			idx := 0
			for _, op := range got {
				if idx < len(wantSubseq) && op == wantSubseq[idx] {
					idx++
				}
			}
			if idx != len(wantSubseq) {
				t.Fatalf("ops missing expected live-peer stop and restart sequence:\ngot=%v\nwant subseq=%v", got, wantSubseq)
			}
		})
	})

	t.Run("per_container_exit_codes_and_unit_summary_observable", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, spec node.ContainerSpec) nodesim.TaskScript {
				switch spec.Name {
				case "first":
					return nodesim.TaskScript{RunDuration: 20 * time.Millisecond, ExitCode: 0}
				case "second":
					return nodesim.TaskScript{RunDuration: 60 * time.Millisecond, ExitCode: 7}
				default:
					return nodesim.TaskScript{RunDuration: 0}
				}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			unit := multiContainerUnit("obs-codes", lifecycle.RestartNever, "first", "second", "third")
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    unit,
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(context.Background())
			if runErr != nil {
				t.Fatalf("Run failed: %v", runErr)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
			if st.Phase != lifecycle.PhaseStopped || !st.HasExited || st.LastExitCode != 7 || st.RestartCount != 0 {
				t.Fatalf("unexpected unit summary: %+v", st)
			}
			wantCodes := []uint32{0, 7, 143}
			if len(st.Containers) != len(wantCodes) {
				t.Fatalf("containers len = %d, want %d", len(st.Containers), len(wantCodes))
			}
			for i, wantCode := range wantCodes {
				if !st.Containers[i].HasExited || st.Containers[i].LastExitCode != wantCode {
					t.Fatalf("container[%d] = {HasExited:%v LastExitCode:%d}, want {true %d}",
						i, st.Containers[i].HasExited, st.Containers[i].LastExitCode, wantCode)
				}
			}
		})
	})

	t.Run("simultaneous_exits_at_same_instant_both_consumed", func(t *testing.T) {
		t.Run("both_clean_zero", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := nodesim.DefaultFaults()
				f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
					return nodesim.TaskScript{RunDuration: 50 * time.Millisecond, ExitCode: 0}
				}
				world := nodesim.NewWorld(node.RealClock(), 2, f)
				unit := multiContainerUnit("sim-ok", lifecycle.RestartNever, "first", "second")
				r, err := node.NewRunner(node.RunnerConfig{
					Unit:    unit,
					Runtime: world,
					Netns:   world,
					CNI:     world,
				})
				if err != nil {
					t.Fatalf("NewRunner: %v", err)
				}
				st, runErr := r.Run(context.Background())
				if runErr != nil {
					t.Fatalf("Run failed: %v", runErr)
				}
				if err := world.AssertClean(); err != nil {
					t.Fatal(err)
				}
				if st.Phase != lifecycle.PhaseStopped || !st.AllCleanExited() || !st.HasExited || st.LastExitCode != 0 {
					t.Fatalf("unexpected final state: %+v", st)
				}
			})
		})

		t.Run("clean_and_nonzero_same_instant", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := nodesim.DefaultFaults()
				f.TaskBehavior = func(_ int, spec node.ContainerSpec) nodesim.TaskScript {
					if spec.Name == "first" {
						return nodesim.TaskScript{RunDuration: 50 * time.Millisecond, ExitCode: 0}
					}
					return nodesim.TaskScript{RunDuration: 50 * time.Millisecond, ExitCode: 5}
				}
				world := nodesim.NewWorld(node.RealClock(), 2, f)
				unit := multiContainerUnit("sim-fail", lifecycle.RestartNever, "first", "second")
				r, err := node.NewRunner(node.RunnerConfig{
					Unit:    unit,
					Runtime: world,
					Netns:   world,
					CNI:     world,
				})
				if err != nil {
					t.Fatalf("NewRunner: %v", err)
				}
				st, runErr := r.Run(context.Background())
				if runErr != nil {
					t.Fatalf("Run failed: %v", runErr)
				}
				if err := world.AssertClean(); err != nil {
					t.Fatal(err)
				}
				if st.Phase != lifecycle.PhaseStopped || !st.HasExited || st.LastExitCode != 5 {
					t.Fatalf("unexpected final state: %+v", st)
				}
				if !st.Containers[0].HasExited || st.Containers[0].LastExitCode != 0 ||
					!st.Containers[1].HasExited || st.Containers[1].LastExitCode != 5 {
					t.Fatalf("unexpected per-container exits: %+v", st.Containers)
				}
			})
		})
	})

	t.Run("start_task_failure_at_second_peer_rolls_back_first_peer_in_reverse", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.FailStartTaskIndex = 1
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			unit := multiContainerUnit("rb-start", lifecycle.RestartAlways, "first", "second")
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    unit,
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(context.Background())
			if runErr == nil || !st.Failed || st.Phase != lifecycle.PhaseStopped || !st.ResourcesEmpty() {
				t.Fatalf("unexpected result: st=%+v err=%v", st, runErr)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
			c0 := node.ContainerID("rb-start", "first")
			c1 := node.ContainerID("rb-start", "second")
			wantOps := []string{
				"create_netns:/sim/netns/rb-start",
				"add_cni:rb-start:0",
				"add_cni:rb-start:1",
				"ensure_image:oci.local/first:v1",
				"ensure_image:oci.local/second:v1",
				"create_container:" + c0,
				"create_container:" + c1,
				"start_task:" + c0 + "#0",
				"start_task:" + c1,
				"signal_task:" + c0 + ":15",
				"task_exited:" + c0 + ":143",
				"delete_task:" + c0,
				"delete_container:" + c1,
				"delete_container:" + c0,
				"del_cni:rb-start:1",
				"del_cni:rb-start:0",
				"remove_netns:rb-start",
			}
			if got := opSequence(world.Ops()); !reflect.DeepEqual(got, wantOps) {
				t.Fatalf("ops =\n%v\nwant\n%v", got, wantOps)
			}
		})
	})

	t.Run("stop_during_restart_starting_projects_stopped_not_previous_cycle_exit_code", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(attempt int, spec node.ContainerSpec) nodesim.TaskScript {
				if attempt == 0 && spec.Name == "b" {
					return nodesim.TaskScript{RunDuration: 50 * time.Millisecond, ExitCode: 7}
				}
				return nodesim.TaskScript{RunDuration: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			unit := multiContainerUnit("restart-stop", lifecycle.RestartOnFailure, "a", "b")

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			canceledInRestartStarting := false

			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    unit,
				Runtime: world,
				Netns:   world,
				CNI:     world,
				OnTransition: func(st lifecycle.State) {
					if !canceledInRestartStarting &&
						st.RestartCount == 1 &&
						st.Phase == lifecycle.PhaseStarting &&
						st.Containers[0].ContainerCreated &&
						!st.Containers[0].TaskCreated {
						canceledInRestartStarting = true
						cancel()
					}
				},
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(ctx)
			if runErr != nil {
				t.Fatalf("Run failed: %v", runErr)
			}
			if !canceledInRestartStarting {
				t.Fatal("test did not trigger cancel during restart starting phase")
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
			if st.Phase != lifecycle.PhaseStopped || st.Failed || st.HasExited || st.LastExitCode != 0 || st.RestartCount != 1 {
				t.Fatalf("unexpected final state: %+v", st)
			}
			if got := work.ProjectLifecyclePhase(st); got != work.PhaseStopped {
				t.Fatalf("ProjectLifecyclePhase = %q, want %q", got, work.PhaseStopped)
			}
			statuses := work.ProjectContainerStatuses(st, []string{"a", "b"})
			for _, name := range []string{"a", "b"} {
				cs, ok := statuses[name]
				if !ok || cs.State != work.ContainerStatePending || cs.LastExitCode != nil {
					t.Fatalf("container %s status = %+v, want pending with nil LastExitCode", name, cs)
				}
			}
		})
	})
}

func TestRunnerDeleteTaskRetryExhaustionAndStartLeak(t *testing.T) {
	t.Run("transient_delete_task_retries_with_default_backoff_then_cleans_up", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.FailDeleteTask = true
			f.FailDeleteTaskTransientCount = lifecycle.DefaultDeleteTaskMaxRetries
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 50 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    testUnit(lifecycle.RestartNever),
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(context.Background())
			if runErr == nil {
				t.Fatal("expected non-nil aggregated cleanup error after transient DeleteTask failures")
			}
			if st.Phase != lifecycle.PhaseStopped || st.Failed || !st.ResourcesEmpty() || st.CleanupErrors != 4 {
				t.Fatalf("unexpected final state: %+v", st)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
			var deleteTimes []int64
			for _, op := range world.Ops() {
				if op.Op == "delete_task" {
					deleteTimes = append(deleteTimes, op.TimeMs)
				}
			}
			wantTimes := []int64{50, 150, 350, 750, 1550}
			if !reflect.DeepEqual(deleteTimes, wantTimes) {
				t.Fatalf("delete_task times = %v, want %v", deleteTimes, wantTimes)
			}
		})
	})

	t.Run("permanent_delete_task_failure_terminates_in_teardown_failed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.FailDeleteTask = true
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 50 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    testUnit(lifecycle.RestartNever),
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(context.Background())
			if runErr == nil {
				t.Fatal("expected non-nil error on permanent DeleteTask failure")
			}
			if st.Phase != lifecycle.PhaseTeardownFailed || !st.Failed || st.DesiredRunning || st.CleanupErrors != 5 {
				t.Fatalf("unexpected state: %+v", st)
			}
			if !st.Containers[0].TaskCreated || st.Containers[0].TaskDeleteAttempts != 5 {
				t.Fatalf("expected residual TaskCreated=true with 5 attempts, got %+v", st.Containers[0])
			}
			if got := work.ProjectLifecyclePhase(st); got != work.PhaseFailed {
				t.Fatalf("ProjectLifecyclePhase = %q, want %q", got, work.PhaseFailed)
			}
			if err := world.AssertNoViolations(); err != nil {
				t.Fatal(err)
			}
			if err := world.AssertClean(); err == nil || !strings.Contains(err.Error(), "leaked tasks: 1") {
				t.Fatalf("expected retained task leak in world, got err=%v", err)
			}
		})
	})

	t.Run("start_task_err_task_not_deleted_rolls_back_via_delete_task", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.FailStartTaskIndex = 1
			f.LeakTaskOnStartFail = true
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			unit := multiContainerUnit("rb-leak", lifecycle.RestartAlways, "first", "second")
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    unit,
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(context.Background())
			if !errors.Is(runErr, node.ErrTaskNotDeleted) {
				t.Fatalf("Run err = %v, want errors.Is(ErrTaskNotDeleted)", runErr)
			}
			if st.Phase != lifecycle.PhaseStopped || !st.Failed || !st.ResourcesEmpty() {
				t.Fatalf("unexpected state: %+v", st)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
			c0 := node.ContainerID("rb-leak", "first")
			c1 := node.ContainerID("rb-leak", "second")
			wantOps := []string{
				"create_netns:/sim/netns/rb-leak",
				"add_cni:rb-leak:0",
				"add_cni:rb-leak:1",
				"ensure_image:oci.local/first:v1",
				"ensure_image:oci.local/second:v1",
				"create_container:" + c0,
				"create_container:" + c1,
				"start_task:" + c0 + "#0",
				"start_task:" + c1,
				"signal_task:" + c0 + ":15",
				"task_exited:" + c0 + ":143",
				"delete_task:" + c1,
				"delete_task:" + c0,
				"delete_container:" + c1,
				"delete_container:" + c0,
				"del_cni:rb-leak:1",
				"del_cni:rb-leak:0",
				"remove_netns:rb-leak",
			}
			if got := opSequence(world.Ops()); !reflect.DeepEqual(got, wantOps) {
				t.Fatalf("ops =\n%v\nwant\n%v", got, wantOps)
			}
		})
	})
}

func TestRunnerDeleteTaskRetriesUseInjectedClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := sim.NewFakeClock(sim.DefaultEpoch)
		f := nodesim.DefaultFaults()
		f.FailDeleteTask = true
		f.FailDeleteTaskTransientCount = lifecycle.DefaultDeleteTaskMaxRetries
		f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
			return nodesim.TaskScript{RunDuration: 50 * time.Millisecond, ExitCode: 0}
		}
		world := nodesim.NewWorld(clk, 2, f)
		rt := &abortableDeleteRuntime{Runtime: world}
		r, err := node.NewRunner(node.RunnerConfig{
			Unit:    testUnit(lifecycle.RestartNever),
			Runtime: rt,
			Netns:   world,
			CNI:     world,
			Clock:   clk,
		})
		if err != nil {
			t.Fatalf("NewRunner: %v", err)
		}

		type runResult struct {
			st  lifecycle.State
			err error
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan runResult, 1)
		finished := false
		defer func() {
			if !finished {
				rt.abort.Store(true)
				clk.Advance(time.Hour)
				cancel()
				<-done
			}
			cancel()
		}()

		go func() {
			st, runErr := r.Run(ctx)
			done <- runResult{st: st, err: runErr}
		}()

		synctest.Wait()
		if got := len(deleteTaskTimes(world)); got != 0 {
			t.Fatalf("delete_task attempts before task exit = %d, want 0", got)
		}
		if got := clk.PendingTimers(); got != 1 {
			t.Fatalf("FakeClock pending timers while task running = %d, want 1", got)
		}

		clk.Advance(50 * time.Millisecond)
		synctest.Wait()

		wantBackoffs := []time.Duration{
			100 * time.Millisecond,
			200 * time.Millisecond,
			400 * time.Millisecond,
			800 * time.Millisecond,
		}
		for i, delay := range wantBackoffs {
			wantAttempts := i + 1
			if got := len(deleteTaskTimes(world)); got != wantAttempts {
				t.Fatalf("before backoff %d (%v): delete_task attempts = %d, want %d", i, delay, got, wantAttempts)
			}
			if got := clk.PendingTimers(); got != 1 {
				t.Fatalf("before backoff %d (%v): FakeClock pending timers = %d, want 1", i, delay, got)
			}
			select {
			case res := <-done:
				t.Fatalf("Runner exited early before backoff %d: st=%+v err=%v", i, res.st, res.err)
			default:
			}

			clk.Advance(delay - time.Millisecond)
			synctest.Wait()
			if got := len(deleteTaskTimes(world)); got != wantAttempts {
				t.Fatalf("after %v (< %v): delete_task attempts = %d, want %d", delay-time.Millisecond, delay, got, wantAttempts)
			}
			if got := clk.PendingTimers(); got != 1 {
				t.Fatalf("after %v (< %v): FakeClock pending timers = %d, want 1", delay-time.Millisecond, delay, got)
			}

			clk.Advance(time.Millisecond)
			synctest.Wait()
			if got := len(deleteTaskTimes(world)); got != wantAttempts+1 {
				t.Fatalf("after %v: delete_task attempts = %d, want %d", delay, got, wantAttempts+1)
			}
		}

		res := <-done
		finished = true
		if res.err == nil {
			t.Fatal("expected non-nil aggregated cleanup error after transient DeleteTask failures")
		}
		if res.st.Phase != lifecycle.PhaseStopped || res.st.Failed || !res.st.ResourcesEmpty() || res.st.CleanupErrors != lifecycle.DefaultDeleteTaskMaxRetries {
			t.Fatalf("unexpected final state: %+v", res.st)
		}
		if got := clk.PendingTimers(); got != 0 {
			t.Fatalf("FakeClock pending timers after Run = %d, want 0", got)
		}
		if err := world.AssertClean(); err != nil {
			t.Fatal(err)
		}
		wantTimes := []int64{50, 150, 350, 750, 1550}
		if got := deleteTaskTimes(world); !reflect.DeepEqual(got, wantTimes) {
			t.Fatalf("delete_task times = %v, want %v", got, wantTimes)
		}
	})
}
