package nodesim_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/node"
	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
	"github.com/Kaikei-e/Nayutar/core/node/nodesim"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/work"
)

// Seeds that fail get appended here and always run whatever the default range is; none have failed yet.
var regressionSeeds []uint64

func makeUnit(unitID string, policy lifecycle.RestartPolicy, runtimeClass string, n int) node.UnitSpec {
	containers := make([]node.UnitContainerSpec, n)
	for i := range n {
		name := fmt.Sprintf("c%d", i)
		containers[i] = node.UnitContainerSpec{
			Name:  name,
			Order: int64(10 * (i + 1)),
			Image: fmt.Sprintf("oci.local/%s:v1", name),
		}
	}
	return node.UnitSpec{
		ID:           unitID,
		RuntimeClass: runtimeClass,
		Containers:   containers,
		Lifecycle: lifecycle.Spec{
			RestartPolicy:  policy,
			StopGraceMs:    1000,
			BackoffBaseMs:  200,
			BackoffMaxMs:   1600,
			BackoffResetMs: 5000,
			CNICount:       2,
			ContainerCount: n,
		},
	}
}

func opSeq(ops []nodesim.OpRecord) []string {
	out := make([]string, len(ops))
	for i, op := range ops {
		out[i] = op.Op + ":" + op.Detail
	}
	return out
}

func TestMultiContainerPartialFailureRollbacks(t *testing.T) {
	for n := 2; n <= 4; n++ {
		for failIdx := range n {
			unitID := fmt.Sprintf("u%d-f%d", n, failIdx)
			cids := make([]string, n)
			for i := range n {
				cids[i] = node.ContainerID(unitID, fmt.Sprintf("c%d", i))
			}

			t.Run(fmt.Sprintf("n%d_ensure_image_fail_%d", n, failIdx), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := nodesim.DefaultFaults()
					f.FailEnsureImageIndex = failIdx
					world := nodesim.NewWorld(node.RealClock(), 2, f)
					r, err := node.NewRunner(node.RunnerConfig{
						Unit:    makeUnit(unitID, lifecycle.RestartOnFailure, node.DefaultRuntimeClass, n),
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

					var want []string
					want = append(want, "create_netns:/sim/netns/"+unitID, "add_cni:"+unitID+":0", "add_cni:"+unitID+":1")
					for i := 0; i <= failIdx; i++ {
						want = append(want, fmt.Sprintf("ensure_image:oci.local/c%d:v1", i))
					}
					want = append(want, "del_cni:"+unitID+":1", "del_cni:"+unitID+":0", "remove_netns:"+unitID)
					if got := opSeq(world.Ops()); !reflect.DeepEqual(got, want) {
						t.Fatalf("ops =\n%v\nwant\n%v", got, want)
					}
				})
			})

			t.Run(fmt.Sprintf("n%d_create_container_fail_%d", n, failIdx), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := nodesim.DefaultFaults()
					f.FailCreateContainerIndex = failIdx
					world := nodesim.NewWorld(node.RealClock(), 2, f)
					r, err := node.NewRunner(node.RunnerConfig{
						Unit:    makeUnit(unitID, lifecycle.RestartOnFailure, node.DefaultRuntimeClass, n),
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

					var want []string
					want = append(want, "create_netns:/sim/netns/"+unitID, "add_cni:"+unitID+":0", "add_cni:"+unitID+":1")
					for i := range n {
						want = append(want, fmt.Sprintf("ensure_image:oci.local/c%d:v1", i))
					}
					for i := 0; i <= failIdx; i++ {
						want = append(want, "create_container:"+cids[i])
					}
					for i := failIdx - 1; i >= 0; i-- {
						want = append(want, "delete_container:"+cids[i])
					}
					want = append(want, "del_cni:"+unitID+":1", "del_cni:"+unitID+":0", "remove_netns:"+unitID)
					if got := opSeq(world.Ops()); !reflect.DeepEqual(got, want) {
						t.Fatalf("ops =\n%v\nwant\n%v", got, want)
					}
				})
			})

			t.Run(fmt.Sprintf("n%d_start_task_fail_%d", n, failIdx), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := nodesim.DefaultFaults()
					f.FailStartTaskIndex = failIdx
					f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
						return nodesim.TaskScript{RunDuration: 0}
					}
					world := nodesim.NewWorld(node.RealClock(), 2, f)
					r, err := node.NewRunner(node.RunnerConfig{
						Unit:    makeUnit(unitID, lifecycle.RestartOnFailure, node.DefaultRuntimeClass, n),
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

					var want []string
					want = append(want, "create_netns:/sim/netns/"+unitID, "add_cni:"+unitID+":0", "add_cni:"+unitID+":1")
					for i := range n {
						want = append(want, fmt.Sprintf("ensure_image:oci.local/c%d:v1", i))
					}
					for i := range n {
						want = append(want, "create_container:"+cids[i])
					}
					for i := 0; i < failIdx; i++ {
						want = append(want, "start_task:"+cids[i]+"#0")
					}
					want = append(want, "start_task:"+cids[failIdx])
					for i := failIdx - 1; i >= 0; i-- {
						want = append(want, "signal_task:"+cids[i]+":15", "task_exited:"+cids[i]+":143")
					}
					for i := failIdx - 1; i >= 0; i-- {
						want = append(want, "delete_task:"+cids[i])
					}
					for i := n - 1; i >= 0; i-- {
						want = append(want, "delete_container:"+cids[i])
					}
					want = append(want, "del_cni:"+unitID+":1", "del_cni:"+unitID+":0", "remove_netns:"+unitID)
					if got := opSeq(world.Ops()); !reflect.DeepEqual(got, want) {
						t.Fatalf("ops =\n%v\nwant\n%v", got, want)
					}
				})
			})
		}
	}
}

func TestMultiContainerDeleteFaultInjectionByIndex(t *testing.T) {
	for n := 2; n <= 4; n++ {
		for failIdx := range n {
			unitID := fmt.Sprintf("del-n%d-f%d", n, failIdx)
			cids := make([]string, n)
			for i := range n {
				cids[i] = node.ContainerID(unitID, fmt.Sprintf("c%d", i))
			}

			makeCleanTaskBehavior := func(_ int, spec node.ContainerSpec) nodesim.TaskScript {
				for i := range n {
					if spec.Name == fmt.Sprintf("c%d", i) {
						return nodesim.TaskScript{RunDuration: time.Duration((i+1)*20) * time.Millisecond, ExitCode: 0}
					}
				}
				return nodesim.TaskScript{RunDuration: 20 * time.Millisecond, ExitCode: 0}
			}

			expectedFullOps := func() []string {
				var want []string
				want = append(want, "create_netns:/sim/netns/"+unitID, "add_cni:"+unitID+":0", "add_cni:"+unitID+":1")
				for i := range n {
					want = append(want, fmt.Sprintf("ensure_image:oci.local/c%d:v1", i))
				}
				for i := range n {
					want = append(want, "create_container:"+cids[i])
				}
				for i := range n {
					want = append(want, "start_task:"+cids[i]+"#0")
				}
				for i := range n {
					want = append(want, "task_exited:"+cids[i]+":0")
				}
				for i := n - 1; i >= 0; i-- {
					want = append(want, "delete_task:"+cids[i])
				}
				for i := n - 1; i >= 0; i-- {
					want = append(want, "delete_container:"+cids[i])
				}
				want = append(want, "del_cni:"+unitID+":1", "del_cni:"+unitID+":0", "remove_netns:"+unitID)
				return want
			}

			t.Run(fmt.Sprintf("n%d_delete_task_fail_%d", n, failIdx), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := nodesim.DefaultFaults()
					f.FailDeleteTaskIndex = failIdx
					f.TaskBehavior = makeCleanTaskBehavior
					world := nodesim.NewWorld(node.RealClock(), 2, f)
					r, err := node.NewRunner(node.RunnerConfig{
						Unit:    makeUnit(unitID, lifecycle.RestartNever, node.DefaultRuntimeClass, n),
						Runtime: world,
						Netns:   world,
						CNI:     world,
					})
					if err != nil {
						t.Fatalf("NewRunner: %v", err)
					}
					st, runErr := r.Run(context.Background())
					wantAttempts := lifecycle.DefaultDeleteTaskMaxRetries + 1
					if runErr == nil || !st.Failed || st.DesiredRunning || st.CleanupErrors != wantAttempts || st.Phase != lifecycle.PhaseTeardownFailed {
						t.Fatalf("expected %d cleanup errors and PhaseTeardownFailed, got st=%+v err=%v", wantAttempts, st, runErr)
					}
					if !st.Containers[failIdx].TaskCreated || st.Containers[failIdx].TaskDeleteAttempts != wantAttempts {
						t.Fatalf("slot %d = %+v, want TaskCreated=true TaskDeleteAttempts=%d", failIdx, st.Containers[failIdx], wantAttempts)
					}
					if err := world.AssertNoViolations(); err != nil {
						t.Fatal(err)
					}
					if cleanErr := world.AssertClean(); cleanErr == nil || !strings.Contains(cleanErr.Error(), "leaked tasks:") {
						t.Fatalf("expected retained task in world after permanent DeleteTask failure, got %v", cleanErr)
					}
					var want []string
					want = append(want, "create_netns:/sim/netns/"+unitID, "add_cni:"+unitID+":0", "add_cni:"+unitID+":1")
					for i := range n {
						want = append(want, fmt.Sprintf("ensure_image:oci.local/c%d:v1", i))
					}
					for i := range n {
						want = append(want, "create_container:"+cids[i])
					}
					for i := range n {
						want = append(want, "start_task:"+cids[i]+"#0")
					}
					for i := range n {
						want = append(want, "task_exited:"+cids[i]+":0")
					}
					for i := n - 1; i > failIdx; i-- {
						want = append(want, "delete_task:"+cids[i])
					}
					for range wantAttempts {
						want = append(want, "delete_task:"+cids[failIdx])
					}
					ops := world.Ops()
					if got := opSeq(ops); !reflect.DeepEqual(got, want) {
						t.Fatalf("ops =\n%v\nwant\n%v", got, want)
					}
					for _, op := range ops {
						if op.Op == "delete_task" {
							wantOK := op.Detail != cids[failIdx]
							if op.OK != wantOK {
								t.Fatalf("delete_task %s OK=%v, want %v", op.Detail, op.OK, wantOK)
							}
						}
					}
				})
			})

			t.Run(fmt.Sprintf("n%d_delete_container_fail_%d", n, failIdx), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := nodesim.DefaultFaults()
					f.FailDeleteContainerIndex = failIdx
					f.TaskBehavior = makeCleanTaskBehavior
					world := nodesim.NewWorld(node.RealClock(), 2, f)
					r, err := node.NewRunner(node.RunnerConfig{
						Unit:    makeUnit(unitID, lifecycle.RestartNever, node.DefaultRuntimeClass, n),
						Runtime: world,
						Netns:   world,
						CNI:     world,
					})
					if err != nil {
						t.Fatalf("NewRunner: %v", err)
					}
					st, runErr := r.Run(context.Background())
					if runErr == nil || st.CleanupErrors != 1 || st.Phase != lifecycle.PhaseStopped || !st.ResourcesEmpty() {
						t.Fatalf("expected 1 cleanup error and clean PhaseStopped, got st=%+v err=%v", st, runErr)
					}
					if err := world.AssertClean(); err != nil {
						t.Fatal(err)
					}
					ops := world.Ops()
					if got, want := opSeq(ops), expectedFullOps(); !reflect.DeepEqual(got, want) {
						t.Fatalf("ops =\n%v\nwant\n%v", got, want)
					}
					for _, op := range ops {
						if op.Op == "delete_container" {
							wantOK := op.Detail != cids[failIdx]
							if op.OK != wantOK {
								t.Fatalf("delete_container %s OK=%v, want %v", op.Detail, op.OK, wantOK)
							}
						}
					}
				})
			})
		}
	}
}

func TestMultiContainerPeerExitSemantics(t *testing.T) {
	t.Run("clean_peer_exit_leaves_unit_running_then_all_clean_completes", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, spec node.ContainerSpec) nodesim.TaskScript {
				switch spec.Name {
				case "c0":
					return nodesim.TaskScript{RunDuration: 30 * time.Millisecond, ExitCode: 0}
				case "c1":
					return nodesim.TaskScript{RunDuration: 90 * time.Millisecond, ExitCode: 0}
				default:
					return nodesim.TaskScript{RunDuration: 150 * time.Millisecond, ExitCode: 0}
				}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			unit := makeUnit("all-clean", lifecycle.RestartNever, node.DefaultRuntimeClass, 3)

			sawPartialCleanRunning := false
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    unit,
				Runtime: world,
				Netns:   world,
				CNI:     world,
				OnTransition: func(st lifecycle.State) {
					if st.Phase == lifecycle.PhaseRunning &&
						st.Containers[0].HasExited && !st.Containers[0].TaskRunning &&
						st.Containers[1].HasExited && !st.Containers[1].TaskRunning &&
						st.Containers[2].TaskRunning {
						sawPartialCleanRunning = true
					}
				},
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(context.Background())
			if runErr != nil {
				t.Fatalf("Run: %v", runErr)
			}
			if !sawPartialCleanRunning {
				t.Fatal("unit did not stay PhaseRunning while peers exited cleanly")
			}
			if !st.HasExited || st.LastExitCode != 0 || st.Failed || !st.AllCleanExited() {
				t.Fatalf("unexpected final state: %+v", st)
			}
			for _, op := range world.Ops() {
				if op.Op == "signal_task" {
					t.Fatalf("unexpected signal_task during all-clean completion: %+v", op)
				}
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("peer_failure_under_onFailure_restarts_all_containers", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(attempt int, spec node.ContainerSpec) nodesim.TaskScript {
				if attempt == 0 {
					switch spec.Name {
					case "c0":
						return nodesim.TaskScript{RunDuration: 20 * time.Millisecond, ExitCode: 0}
					case "c1":
						return nodesim.TaskScript{RunDuration: 60 * time.Millisecond, ExitCode: 3}
					default:
						return nodesim.TaskScript{RunDuration: 0}
					}
				}
				switch spec.Name {
				case "c0":
					return nodesim.TaskScript{RunDuration: 20 * time.Millisecond, ExitCode: 0}
				case "c1":
					return nodesim.TaskScript{RunDuration: 40 * time.Millisecond, ExitCode: 0}
				default:
					return nodesim.TaskScript{RunDuration: 60 * time.Millisecond, ExitCode: 0}
				}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    makeUnit("fail-restart", lifecycle.RestartOnFailure, node.DefaultRuntimeClass, 3),
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(context.Background())
			if runErr != nil {
				t.Fatalf("Run: %v", runErr)
			}
			if st.RestartCount != 1 || !st.HasExited || st.LastExitCode != 0 || !st.AllCleanExited() {
				t.Fatalf("unexpected state: %+v", st)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
			// Verify all 3 containers started twice (attempt 0 and attempt 1).
			for i := range 3 {
				cid := node.ContainerID("fail-restart", fmt.Sprintf("c%d", i))
				foundSecond := false
				for _, op := range world.Ops() {
					if op.Op == "start_task" && op.Detail == cid+"#1" {
						foundSecond = true
					}
				}
				if !foundSecond {
					t.Fatalf("expected container c%d (%s) to restart", i, cid)
				}
			}
		})
	})

	t.Run("peer_failure_under_never_stops_remaining_peers_and_preserves_exit_code", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, spec node.ContainerSpec) nodesim.TaskScript {
				switch spec.Name {
				case "c0":
					return nodesim.TaskScript{RunDuration: 20 * time.Millisecond, ExitCode: 0}
				case "c1":
					return nodesim.TaskScript{RunDuration: 50 * time.Millisecond, ExitCode: 9}
				default:
					return nodesim.TaskScript{RunDuration: 0}
				}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    makeUnit("fail-never", lifecycle.RestartNever, node.DefaultRuntimeClass, 3),
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(context.Background())
			if runErr != nil {
				t.Fatalf("Run: %v", runErr)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
			if st.RestartCount != 0 || !st.HasExited || st.LastExitCode != 9 {
				t.Fatalf("unexpected unit state: %+v", st)
			}
			if st.Containers[0].LastExitCode != 0 || st.Containers[1].LastExitCode != 9 || st.Containers[2].LastExitCode != 143 {
				t.Fatalf("unexpected container exit codes: %+v", st.Containers)
			}
		})
	})

	t.Run("partial_clean_exit_then_external_stop_cleans_up_in_reverse", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, spec node.ContainerSpec) nodesim.TaskScript {
				if spec.Name == "c0" {
					return nodesim.TaskScript{RunDuration: 20 * time.Millisecond, ExitCode: 0}
				}
				return nodesim.TaskScript{RunDuration: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    makeUnit("ext-stop", lifecycle.RestartNever, node.DefaultRuntimeClass, 2),
				Runtime: world,
				Netns:   world,
				CNI:     world,
				OnTransition: func(st lifecycle.State) {
					if st.Phase == lifecycle.PhaseRunning && st.Containers[0].HasExited && st.Containers[1].TaskRunning {
						cancel()
					}
				},
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(ctx)
			if runErr != nil {
				t.Fatalf("Run: %v", runErr)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
			if st.LastExitCode != 143 || st.Containers[0].LastExitCode != 0 || st.Containers[1].LastExitCode != 143 {
				t.Fatalf("unexpected state: %+v", st)
			}
		})
	})
}

func TestMultiContainerVanishNetnsAfterStart(t *testing.T) {
	t.Run("restart_fails_and_frees_ipam_when_netns_vanished", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.VanishNetnsAfterStart = true
			f.TaskBehavior = func(_ int, spec node.ContainerSpec) nodesim.TaskScript {
				if spec.Name == "c0" {
					return nodesim.TaskScript{RunDuration: 30 * time.Millisecond, ExitCode: 0}
				}
				return nodesim.TaskScript{RunDuration: 60 * time.Millisecond, ExitCode: 1}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    makeUnit("vanish-mc", lifecycle.RestartOnFailure, node.DefaultRuntimeClass, 2),
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(context.Background())
			if runErr == nil || !st.Failed || st.Phase != lifecycle.PhaseStopped || !st.ResourcesEmpty() {
				t.Fatalf("expected rollback failure after vanished netns restart, got st=%+v err=%v", st, runErr)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("clean_completion_still_runs_cni_del_when_netns_vanished", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := nodesim.DefaultFaults()
			f.VanishNetnsAfterStart = true
			f.TaskBehavior = func(_ int, spec node.ContainerSpec) nodesim.TaskScript {
				if spec.Name == "c0" {
					return nodesim.TaskScript{RunDuration: 30 * time.Millisecond, ExitCode: 0}
				}
				return nodesim.TaskScript{RunDuration: 60 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    makeUnit("vanish-ok", lifecycle.RestartNever, node.DefaultRuntimeClass, 2),
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(context.Background())
			if runErr != nil || st.Failed || st.Phase != lifecycle.PhaseStopped || !st.AllCleanExited() {
				t.Fatalf("unexpected result after clean exit with vanished netns: st=%+v err=%v", st, runErr)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})
}

func TestWorldRuntimeAllowlistRejectionAndInvariants(t *testing.T) {
	t.Run("unknown_runtime_class_rejected_before_any_container_created", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			world := nodesim.NewWorld(node.RealClock(), 2, nodesim.DefaultFaults())
			r, err := node.NewRunner(node.RunnerConfig{
				Unit:    makeUnit("bad-rt", lifecycle.RestartNever, "kata", 2),
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := r.Run(context.Background())
			if !errors.Is(runErr, node.ErrUnknownRuntimeClass) {
				t.Fatalf("Run err = %v, want ErrUnknownRuntimeClass", runErr)
			}
			if !st.Failed || st.Phase != lifecycle.PhaseStopped || !st.ResourcesEmpty() {
				t.Fatalf("unexpected state: %+v", st)
			}
			for _, op := range world.Ops() {
				if op.Op == "create_container" && op.OK {
					t.Fatalf("container was created despite unknown runtimeClass: %+v", op)
				}
				if op.Op == "start_task" {
					t.Fatalf("task was started despite unknown runtimeClass: %+v", op)
				}
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("custom_allowlist_without_runc_rejects_runc", func(t *testing.T) {
		world := nodesim.NewWorld(node.RealClock(), 2, nodesim.DefaultFaults())
		world.Runtimes = map[string]string{"kata": "io.containerd.kata.v2"}
		err := world.CreateContainer(context.Background(), node.ContainerSpec{
			ID:           node.ContainerID("u1", "c0"),
			UnitID:       "u1",
			Name:         "c0",
			RuntimeClass: node.DefaultRuntimeClass,
			Image:        "img:1",
		})
		if !errors.Is(err, node.ErrUnknownRuntimeClass) {
			t.Fatalf("CreateContainer err = %v, want ErrUnknownRuntimeClass", err)
		}
		if err := world.AssertClean(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("cni_del_and_remove_netns_detect_remaining_unit_containers_and_tasks", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			f := nodesim.DefaultFaults()
			f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
				return nodesim.TaskScript{RunDuration: 10 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, f)
			nsPath, err := world.Create(ctx, "u-inv")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := world.Add(ctx, 0, "u-inv", nsPath, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := world.Add(ctx, 1, "u-inv", nsPath, nil); err != nil {
				t.Fatal(err)
			}
			if err := world.EnsureImage(ctx, "img:1"); err != nil {
				t.Fatal(err)
			}
			cid := node.ContainerID("u-inv", "c0")
			if err := world.CreateContainer(ctx, node.ContainerSpec{
				ID:           cid,
				UnitID:       "u-inv",
				Name:         "c0",
				RuntimeClass: node.DefaultRuntimeClass,
				Image:        "img:1",
				NetnsPath:    nsPath,
			}); err != nil {
				t.Fatal(err)
			}
			exitCh, err := world.StartTask(ctx, cid)
			if err != nil {
				t.Fatal(err)
			}

			// Violate ordering: call Del and Remove while container and task still exist.
			_ = world.Del(ctx, 1, "u-inv", nsPath, nil)
			_ = world.Remove(ctx, "u-inv")

			<-exitCh
			violations := strings.Join(world.Violations(), "; ")
			for _, want := range []string{
				"cni_del(1) while 1 containers still exist",
				"cni_del(1) while 1 tasks still exist",
				"remove_netns while 1 containers still exist",
				"remove_netns while 1 tasks still exist",
			} {
				if !strings.Contains(violations, want) {
					t.Fatalf("expected violation %q, got: %s", want, violations)
				}
			}
			cleanErr := world.AssertClean()
			if cleanErr == nil || !strings.Contains(cleanErr.Error(), "remove_netns while 1 tasks still exist") {
				t.Fatalf("AssertClean err = %v, want invariant violation", cleanErr)
			}
		})
	})
}

func TestSimDeterminismAcrossRuns(t *testing.T) {
	seedList, err := sim.ConfigFromEnv(sim.SeedConfig{DefaultCount: 1})
	if err != nil {
		t.Fatal(err)
	}
	seed := seedList[0]
	var firstHash string
	for i := range 100 {
		synctest.Test(t, func(t *testing.T) {
			rep, err := nodesim.RunSeed(seed)
			if err != nil {
				t.Fatalf("seed %d run %d failed: %v", seed, i, err)
			}
			if i == 0 {
				firstHash = rep.TraceHash
				return
			}
			if rep.TraceHash != firstHash {
				t.Fatalf("seed %d run %d trace hash %s != first %s", seed, i, rep.TraceHash, firstHash)
			}
		})
	}

	// Ensure TraceHash actually varies across distinct seeds rather than being constant.
	seenHashes := map[string]struct{}{firstHash: {}}
	for s := seed + 1; s <= seed+10; s++ {
		synctest.Test(t, func(t *testing.T) {
			rep, err := nodesim.RunSeed(s)
			if err != nil {
				t.Fatalf("seed %d failed: %v", s, err)
			}
			seenHashes[rep.TraceHash] = struct{}{}
		})
	}
	if len(seenHashes) < 2 {
		t.Fatalf("expected distinct trace hashes across seeds, got %d unique hash(es)", len(seenHashes))
	}
}

func TestRunSeedCovers1To4Containers(t *testing.T) {
	seen := make(map[int]bool, 4)
	for seed := uint64(0); seed < 40; seed++ {
		synctest.Test(t, func(t *testing.T) {
			rep, err := nodesim.RunSeed(seed)
			if err != nil {
				t.Fatalf("seed %d failed: %v", seed, err)
			}
			n := len(rep.FinalState.Containers)
			if n < 1 || n > 4 {
				t.Fatalf("seed %d container count %d outside 1..4", seed, n)
			}
			seen[n] = true
		})
	}
	for want := 1; want <= 4; want++ {
		if !seen[want] {
			t.Fatalf("RunSeed never produced %d-container unit across 40 seeds (seen=%v)", want, seen)
		}
	}
}

func TestSimCampaignZeroLeaks(t *testing.T) {
	cfg := sim.SeedConfig{DefaultCount: 120, RegressionSeeds: regressionSeeds, PackagePath: "./core/node/nodesim/"}
	sim.RunSeeds(t, cfg, "TestSimCampaignZeroLeaks", func(seed uint64) error {
		var err error
		synctest.Test(t, func(t *testing.T) {
			_, err = nodesim.RunSeed(seed)
		})
		return err
	})
}

type cdiCaptureRuntime struct {
	*nodesim.World
	mu      sync.Mutex
	created map[string][]string
}

func (c *cdiCaptureRuntime) CreateContainer(ctx context.Context, spec node.ContainerSpec) error {
	c.mu.Lock()
	if c.created == nil {
		c.created = make(map[string][]string)
	}
	c.created[spec.Name] = slices.Clone(spec.CDIDevices)
	c.mu.Unlock()
	return c.World.CreateContainer(ctx, spec)
}

func bridgeUnitWithDevices(t *testing.T) node.UnitSpec {
	t.Helper()
	const nodeCfg = `@lkal "0.1"
containerd {}
cni { ranges "r0" { subnet = "10.88.0.0/24" } }
unit { id = "u0", containers "app" { order = 10, image = "oci.local/app:v1" } }
deviceCatalog {
  gpu-0 { class = "gpu-h100", cdiName = "nvidia.com/gpu=0" }
  nic-0 { class = "rdma-nic", cdiName = "vendor.io/pci=0000:01:00.0" }
  nic-1 { class = "rdma-nic", cdiName = "vendor.io/pci=0000:02:00.0" }
}
`
	cfg, err := node.DecodeConfig("sim-catalog.lkal", []byte(nodeCfg))
	if err != nil {
		t.Fatalf("node.DecodeConfig: %v", err)
	}

	const unitDoc = `@lkal "0.1"
spec {
  restart = .never
  containers {
    sidecar { order = 30, image = "oci.local/sidecar:v1" }
    trainer { order = 10, image = "oci.local/trainer:v1" }
    monitor { order = 20, image = "oci.local/monitor:v1" }
  }
  devices {
    shared-gpu {
      class = "gpu-h100"
      timeSliced { maxClients = 2, containers = ["trainer", "monitor"] }
    }
    excl-nic {
      class = "rdma-nic"
      count = 2
      container = "trainer"
    }
  }
  placement {
    node = "node-01"
    epoch = 1
    devices {
      shared-gpu {
        forNode = "node-01"
        forRequest {
          class = "gpu-h100"
          timeSliced { maxClients = 2, containers = ["trainer", "monitor"] }
        }
        ids = ["gpu-0"]
      }
      excl-nic {
        forNode = "node-01"
        forRequest {
          class = "rdma-nic"
          count = 2
          container = "trainer"
        }
        ids = ["nic-1", "nic-0"]
      }
    }
  }
}
`
	f, err := lkal.Parse("sim-unit.lkal", []byte(unitDoc))
	if err != nil {
		t.Fatalf("lkal.Parse: %v", err)
	}
	v, err := f.Get("spec")
	if err != nil {
		t.Fatalf("get spec: %v", err)
	}
	unit, err := work.ToNodeUnitWithDevices("tenant-a", "gpu-unit-0", "node-01", v.(lkal.Record), cfg.DeviceCatalog)
	if err != nil {
		t.Fatalf("ToNodeUnitWithDevices: %v", err)
	}
	return unit
}

func TestBridgeProducedUnitWithCDIDevicesInWorld(t *testing.T) {
	unit := bridgeUnitWithDevices(t)
	wantCDI := map[string][]string{
		"trainer": {"vendor.io/pci=0000:02:00.0", "vendor.io/pci=0000:01:00.0", "nvidia.com/gpu=0"},
		"monitor": {"nvidia.com/gpu=0"},
		"sidecar": nil,
	}

	t.Run("expected_cdi_devices_reach_containers", func(t *testing.T) {
		var hashes [2]string
		for run := range 2 {
			synctest.Test(t, func(t *testing.T) {
				var taskMu sync.Mutex
				taskSeen := make(map[string][]string)
				f := nodesim.DefaultFaults()
				f.TaskBehavior = func(_ int, spec node.ContainerSpec) nodesim.TaskScript {
					taskMu.Lock()
					taskSeen[spec.Name] = slices.Clone(spec.CDIDevices)
					taskMu.Unlock()
					switch spec.Name {
					case "trainer":
						return nodesim.TaskScript{RunDuration: 20 * time.Millisecond, ExitCode: 0}
					case "monitor":
						return nodesim.TaskScript{RunDuration: 40 * time.Millisecond, ExitCode: 0}
					default:
						return nodesim.TaskScript{RunDuration: 60 * time.Millisecond, ExitCode: 0}
					}
				}
				world := nodesim.NewWorld(node.RealClock(), 2, f)
				capRT := &cdiCaptureRuntime{World: world}
				r, err := node.NewRunner(node.RunnerConfig{
					Unit:    unit,
					Runtime: capRT,
					Netns:   world,
					CNI:     world,
				})
				if err != nil {
					t.Fatalf("NewRunner: %v", err)
				}
				st, runErr := r.Run(context.Background())
				if runErr != nil || st.Failed || !st.AllCleanExited() || !st.ResourcesEmpty() {
					t.Fatalf("unexpected result: st=%+v err=%v", st, runErr)
				}
				if err := world.AssertClean(); err != nil {
					t.Fatal(err)
				}
				for cname, want := range wantCDI {
					if !reflect.DeepEqual(capRT.created[cname], want) {
						t.Fatalf("CreateContainer(%s) CDIDevices = %v, want %v", cname, capRT.created[cname], want)
					}
					if !reflect.DeepEqual(taskSeen[cname], want) {
						t.Fatalf("StartTask(%s) CDIDevices = %v, want %v", cname, taskSeen[cname], want)
					}
				}
				hashes[run] = world.TraceHash()
			})
		}
		if hashes[0] == "" || hashes[0] != hashes[1] {
			t.Fatalf("unstable TraceHash across identical runs: %q vs %q", hashes[0], hashes[1])
		}
	})

	for _, failIdx := range []int{1, 2} {
		t.Run(fmt.Sprintf("fail_create_container_index_%d_reverse_rollback", failIdx), func(t *testing.T) {
			var hashes [2]string
			cids := []string{
				node.ContainerID(unit.ID, "trainer"),
				node.ContainerID(unit.ID, "monitor"),
				node.ContainerID(unit.ID, "sidecar"),
			}
			for run := range 2 {
				synctest.Test(t, func(t *testing.T) {
					f := nodesim.DefaultFaults()
					f.FailCreateContainerIndex = failIdx
					world := nodesim.NewWorld(node.RealClock(), 2, f)
					capRT := &cdiCaptureRuntime{World: world}
					r, err := node.NewRunner(node.RunnerConfig{
						Unit:    unit,
						Runtime: capRT,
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
					for i := 0; i <= failIdx; i++ {
						cname := unit.Containers[i].Name
						if !reflect.DeepEqual(capRT.created[cname], wantCDI[cname]) {
							t.Fatalf("CreateContainer(%s) CDIDevices = %v, want %v", cname, capRT.created[cname], wantCDI[cname])
						}
					}
					wantOps := []string{
						"create_netns:/sim/netns/" + unit.ID,
						"add_cni:" + unit.ID + ":0",
						"add_cni:" + unit.ID + ":1",
						"ensure_image:oci.local/trainer:v1",
						"ensure_image:oci.local/monitor:v1",
						"ensure_image:oci.local/sidecar:v1",
					}
					for i := 0; i <= failIdx; i++ {
						wantOps = append(wantOps, "create_container:"+cids[i])
					}
					for i := failIdx - 1; i >= 0; i-- {
						wantOps = append(wantOps, "delete_container:"+cids[i])
					}
					wantOps = append(wantOps, "del_cni:"+unit.ID+":1", "del_cni:"+unit.ID+":0", "remove_netns:"+unit.ID)
					if got := opSeq(world.Ops()); !reflect.DeepEqual(got, wantOps) {
						t.Fatalf("ops =\n%v\nwant\n%v", got, wantOps)
					}
					hashes[run] = world.TraceHash()
				})
			}
			if hashes[0] == "" || hashes[0] != hashes[1] {
				t.Fatalf("unstable TraceHash across identical runs: %q vs %q", hashes[0], hashes[1])
			}
		})
	}
}

func TestDeleteTaskReliabilityScenarios(t *testing.T) {
	t.Run("transient_delete_task_retry_recovers_before_delete_container_and_is_deterministic", func(t *testing.T) {
		var hashes [2]string
		for run := range 2 {
			synctest.Test(t, func(t *testing.T) {
				f := nodesim.DefaultFaults()
				f.FailDeleteTaskIndex = 1
				f.FailDeleteTaskTransientCount = 3
				f.TaskBehavior = func(_ int, spec node.ContainerSpec) nodesim.TaskScript {
					if spec.Name == "c0" {
						return nodesim.TaskScript{RunDuration: 20 * time.Millisecond, ExitCode: 0}
					}
					return nodesim.TaskScript{RunDuration: 40 * time.Millisecond, ExitCode: 0}
				}
				world := nodesim.NewWorld(node.RealClock(), 2, f)
				r, err := node.NewRunner(node.RunnerConfig{
					Unit:    makeUnit("retry-ok", lifecycle.RestartNever, node.DefaultRuntimeClass, 2),
					Runtime: world,
					Netns:   world,
					CNI:     world,
				})
				if err != nil {
					t.Fatalf("NewRunner: %v", err)
				}
				st, runErr := r.Run(context.Background())
				if runErr == nil || st.Failed || st.Phase != lifecycle.PhaseStopped || !st.ResourcesEmpty() || st.CleanupErrors != 3 {
					t.Fatalf("unexpected state: st=%+v err=%v", st, runErr)
				}
				if err := world.AssertClean(); err != nil {
					t.Fatal(err)
				}
				c1 := node.ContainerID("retry-ok", "c1")
				var delC1Times []int64
				firstDelCtrIdx, lastDelTaskIdx := -1, -1
				for i, op := range world.Ops() {
					if op.Op == "delete_task" {
						lastDelTaskIdx = i
						if op.Detail == c1 {
							delC1Times = append(delC1Times, op.TimeMs)
						}
					}
					if op.Op == "delete_container" && firstDelCtrIdx == -1 {
						firstDelCtrIdx = i
					}
				}
				if firstDelCtrIdx < 0 || lastDelTaskIdx >= firstDelCtrIdx {
					t.Fatalf("delete_container (%d) preceded final delete_task (%d)", firstDelCtrIdx, lastDelTaskIdx)
				}
				wantTimes := []int64{40, 140, 340, 740}
				if !reflect.DeepEqual(delC1Times, wantTimes) {
					t.Fatalf("delete_task times for c1 = %v, want %v", delC1Times, wantTimes)
				}
				hashes[run] = world.TraceHash()
			})
		}
		if hashes[0] == "" || hashes[0] != hashes[1] {
			t.Fatalf("unstable TraceHash: %q vs %q", hashes[0], hashes[1])
		}
	})

	t.Run("backoff_transient_delete_task_recovers_and_restarts", func(t *testing.T) {
		var hashes [2]string
		for run := range 2 {
			synctest.Test(t, func(t *testing.T) {
				f := nodesim.DefaultFaults()
				f.FailDeleteTaskIndex = 0
				f.FailDeleteTaskTransientCount = 2
				f.TaskBehavior = func(attempt int, spec node.ContainerSpec) nodesim.TaskScript {
					if attempt == 0 && spec.Name == "c1" {
						return nodesim.TaskScript{RunDuration: 30 * time.Millisecond, ExitCode: 2}
					}
					if attempt == 0 {
						return nodesim.TaskScript{RunDuration: 0}
					}
					if spec.Name == "c0" {
						return nodesim.TaskScript{RunDuration: 20 * time.Millisecond, ExitCode: 0}
					}
					return nodesim.TaskScript{RunDuration: 40 * time.Millisecond, ExitCode: 0}
				}
				world := nodesim.NewWorld(node.RealClock(), 2, f)
				r, err := node.NewRunner(node.RunnerConfig{
					Unit:    makeUnit("bo-retry", lifecycle.RestartOnFailure, node.DefaultRuntimeClass, 2),
					Runtime: world,
					Netns:   world,
					CNI:     world,
				})
				if err != nil {
					t.Fatalf("NewRunner: %v", err)
				}
				st, runErr := r.Run(context.Background())
				if runErr == nil || st.Failed || st.Phase != lifecycle.PhaseStopped || st.RestartCount != 1 || !st.AllCleanExited() || st.CleanupErrors != 2 {
					t.Fatalf("unexpected state: st=%+v err=%v", st, runErr)
				}
				if err := world.AssertClean(); err != nil {
					t.Fatal(err)
				}
				hashes[run] = world.TraceHash()
			})
		}
		if hashes[0] == "" || hashes[0] != hashes[1] {
			t.Fatalf("unstable TraceHash: %q vs %q", hashes[0], hashes[1])
		}
	})

	t.Run("backoff_retry_exhaustion_enters_teardown_failed_without_restart_or_violations", func(t *testing.T) {
		var hashes [2]string
		for run := range 2 {
			synctest.Test(t, func(t *testing.T) {
				f := nodesim.DefaultFaults()
				f.FailDeleteTaskIndex = 0
				f.TaskBehavior = func(_ int, spec node.ContainerSpec) nodesim.TaskScript {
					if spec.Name == "c1" {
						return nodesim.TaskScript{RunDuration: 30 * time.Millisecond, ExitCode: 1}
					}
					return nodesim.TaskScript{RunDuration: 0}
				}
				world := nodesim.NewWorld(node.RealClock(), 2, f)
				unit := makeUnit("bo-exhaust", lifecycle.RestartAlways, node.DefaultRuntimeClass, 2)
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
				if runErr == nil || !st.Failed || st.DesiredRunning || st.Phase != lifecycle.PhaseTeardownFailed {
					t.Fatalf("expected PhaseTeardownFailed, got st=%+v err=%v", st, runErr)
				}
				if !st.Containers[0].TaskCreated || st.Containers[0].TaskDeleteAttempts != lifecycle.DefaultDeleteTaskMaxRetries+1 {
					t.Fatalf("unexpected slot 0: %+v", st.Containers[0])
				}
				if err := world.AssertNoViolations(); err != nil {
					t.Fatal(err)
				}
				createCount := 0
				for _, op := range world.Ops() {
					switch op.Op {
					case "delete_container", "del_cni", "remove_netns":
						t.Fatalf("forbidden lower-layer op %+v after stuck DeleteTask", op)
					case "create_container":
						createCount++
					}
				}
				if createCount != 2 {
					t.Fatalf("create_container count = %d, want 2 (no restart attempted)", createCount)
				}
				hashes[run] = world.TraceHash()
			})
		}
		if hashes[0] == "" || hashes[0] != hashes[1] {
			t.Fatalf("unstable TraceHash: %q vs %q", hashes[0], hashes[1])
		}
	})

	t.Run("start_task_leak_with_transient_delete_failure_recovers_in_lifo_order", func(t *testing.T) {
		var hashes [2]string
		for run := range 2 {
			synctest.Test(t, func(t *testing.T) {
				f := nodesim.DefaultFaults()
				f.FailStartTaskIndex = 1
				f.LeakTaskOnStartFail = true
				f.FailDeleteTaskIndex = 1
				f.FailDeleteTaskTransientCount = 2
				f.TaskBehavior = func(_ int, _ node.ContainerSpec) nodesim.TaskScript {
					return nodesim.TaskScript{RunDuration: 0}
				}
				world := nodesim.NewWorld(node.RealClock(), 2, f)
				r, err := node.NewRunner(node.RunnerConfig{
					Unit:    makeUnit("leak-retry", lifecycle.RestartOnFailure, node.DefaultRuntimeClass, 2),
					Runtime: world,
					Netns:   world,
					CNI:     world,
				})
				if err != nil {
					t.Fatalf("NewRunner: %v", err)
				}
				st, runErr := r.Run(context.Background())
				if !errors.Is(runErr, node.ErrTaskNotDeleted) {
					t.Fatalf("runErr = %v, want ErrTaskNotDeleted", runErr)
				}
				if !st.Failed || st.Phase != lifecycle.PhaseStopped || !st.ResourcesEmpty() || st.CleanupErrors != 2 {
					t.Fatalf("unexpected state: %+v", st)
				}
				if err := world.AssertClean(); err != nil {
					t.Fatal(err)
				}
				c0 := node.ContainerID("leak-retry", "c0")
				c1 := node.ContainerID("leak-retry", "c1")
				wantOps := []string{
					"create_netns:/sim/netns/leak-retry",
					"add_cni:leak-retry:0",
					"add_cni:leak-retry:1",
					"ensure_image:oci.local/c0:v1",
					"ensure_image:oci.local/c1:v1",
					"create_container:" + c0,
					"create_container:" + c1,
					"start_task:" + c0 + "#0",
					"start_task:" + c1,
					"signal_task:" + c0 + ":15",
					"task_exited:" + c0 + ":143",
					"delete_task:" + c1,
					"delete_task:" + c1,
					"delete_task:" + c1,
					"delete_task:" + c0,
					"delete_container:" + c1,
					"delete_container:" + c0,
					"del_cni:leak-retry:1",
					"del_cni:leak-retry:0",
					"remove_netns:leak-retry",
				}
				if got := opSeq(world.Ops()); !reflect.DeepEqual(got, wantOps) {
					t.Fatalf("ops =\n%v\nwant\n%v", got, wantOps)
				}
				hashes[run] = world.TraceHash()
			})
		}
		if hashes[0] == "" || hashes[0] != hashes[1] {
			t.Fatalf("unstable TraceHash: %q vs %q", hashes[0], hashes[1])
		}
	})
}

func TestRunSeedCoversDeleteTaskFaultsDeterministically(t *testing.T) {
	var sawTransientRecovery, sawStartLeak, sawTeardownFailed bool
	for seed := uint64(0); seed < 120; seed++ {
		var rep1, rep2 nodesim.SimReport
		synctest.Test(t, func(t *testing.T) {
			var err error
			rep1, err = nodesim.RunSeed(seed)
			if err != nil {
				t.Fatalf("seed %d failed: %v", seed, err)
			}
		})
		if rep1.FinalState.Phase == lifecycle.PhaseStopped && rep1.FinalState.CleanupErrors > 0 {
			sawTransientRecovery = true
		}
		if errors.Is(rep1.RunErr, node.ErrTaskNotDeleted) {
			sawStartLeak = true
		}
		if rep1.FinalState.Phase == lifecycle.PhaseTeardownFailed {
			sawTeardownFailed = true
			synctest.Test(t, func(t *testing.T) {
				var err error
				rep2, err = nodesim.RunSeed(seed)
				if err != nil {
					t.Fatalf("seed %d rerun failed: %v", seed, err)
				}
			})
			if rep1.TraceHash != rep2.TraceHash {
				t.Fatalf("seed %d non-deterministic TraceHash: %s vs %s", seed, rep1.TraceHash, rep2.TraceHash)
			}
		}
	}
	if !sawTransientRecovery || !sawStartLeak || !sawTeardownFailed {
		t.Fatalf("missing fault coverage across 120 seeds: transientRecovery=%v startLeak=%v teardownFailed=%v",
			sawTransientRecovery, sawStartLeak, sawTeardownFailed)
	}
}

type fakeHostPathVerifier struct {
	fn func(allowedRoot, sourcePath string) (string, error)
}

func (f fakeHostPathVerifier) VerifyHostPath(allowedRoot, sourcePath string) (string, error) {
	return f.fn(allowedRoot, sourcePath)
}

func TestWorldMountPolicyParityAndTenantForwarding(t *testing.T) {
	baseLifecycle := lifecycle.Spec{
		RestartPolicy:  lifecycle.RestartNever,
		StopGraceMs:    100,
		BackoffBaseMs:  50,
		BackoffMaxMs:   200,
		BackoffResetMs: 500,
		CNICount:       2,
		ContainerCount: 1,
	}

	t.Run("runner_forwards_tenant_and_normalizes_allowlisted_bind", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var observedSpec node.ContainerSpec
			faults := nodesim.DefaultFaults()
			faults.TaskBehavior = func(_ int, spec node.ContainerSpec) nodesim.TaskScript {
				observedSpec = spec
				return nodesim.TaskScript{RunDuration: 10 * time.Millisecond, ExitCode: 0}
			}
			world := nodesim.NewWorld(node.RealClock(), 2, faults)
			world.MountPolicy = &node.MountPolicy{
				AllowedHostPaths: map[string]node.AllowedHostPath{
					"alpha-data": {PathPrefix: "/srv/alpha", Tenant: "alpha", ReadOnly: true},
				},
				AllowTmpfs: true,
			}

			runner, err := node.NewRunner(node.RunnerConfig{
				Unit: node.UnitSpec{
					ID:           "u-mount-ok",
					Tenant:       "alpha",
					RuntimeClass: node.DefaultRuntimeClass,
					Containers: []node.UnitContainerSpec{
						{
							Name:  "app",
							Order: 10,
							Image: "oci.local/app:v1",
							Mounts: []node.Mount{
								{Source: "/srv/alpha/sub", Destination: "/data", Type: "bind"},
							},
						},
					},
					Lifecycle: baseLifecycle,
				},
				Runtime: world,
				Netns:   world,
				CNI:     world,
			})
			if err != nil {
				t.Fatalf("NewRunner: %v", err)
			}
			st, runErr := runner.Run(context.Background())
			if runErr != nil || st.Failed || !st.AllCleanExited() {
				t.Fatalf("Run failed: st=%+v err=%v", st, runErr)
			}
			if err := world.AssertClean(); err != nil {
				t.Fatal(err)
			}
			if observedSpec.Tenant != "alpha" {
				t.Fatalf("observedSpec.Tenant = %q, want alpha", observedSpec.Tenant)
			}
			wantOpts := []string{"bind", "rprivate", "nosuid", "nodev", "noexec", "ro"}
			if len(observedSpec.Mounts) != 1 || !reflect.DeepEqual(observedSpec.Mounts[0].Options, wantOpts) {
				t.Fatalf("observedSpec.Mounts = %+v, want options %v", observedSpec.Mounts, wantOpts)
			}
		})
	})

	t.Run("default_policy_wrong_tenant_and_verifier_escape_fail_closed_with_clean_rollback", func(t *testing.T) {
		cases := []struct {
			name     string
			tenant   string
			policy   *node.MountPolicy
			verifier node.HostPathVerifier
			mounts   []node.Mount
			wantErr  error
		}{
			{
				name:    "default_nil_policy_denies_bind",
				tenant:  "alpha",
				mounts:  []node.Mount{{Source: "/srv/alpha/sub", Destination: "/data", Type: "bind"}},
				wantErr: node.ErrMountPolicyDenied,
			},
			{
				name:   "wrong_tenant_denies_bind",
				tenant: "beta",
				policy: &node.MountPolicy{
					AllowedHostPaths: map[string]node.AllowedHostPath{
						"a": {PathPrefix: "/srv/alpha", Tenant: "alpha", ReadOnly: true},
					},
				},
				mounts:  []node.Mount{{Source: "/srv/alpha/sub", Destination: "/data", Type: "bind"}},
				wantErr: node.ErrMountPolicyDenied,
			},
			{
				name:   "empty_tenant_denies_bind",
				tenant: "",
				policy: &node.MountPolicy{
					AllowedHostPaths: map[string]node.AllowedHostPath{
						"a": {PathPrefix: "/srv/alpha", Tenant: "alpha", ReadOnly: true},
					},
				},
				mounts:  []node.Mount{{Source: "/srv/alpha/sub", Destination: "/data", Type: "bind"}},
				wantErr: node.ErrMountPolicyDenied,
			},
			{
				name:   "rshared_option_denied",
				tenant: "alpha",
				policy: &node.MountPolicy{
					AllowedHostPaths: map[string]node.AllowedHostPath{
						"a": {PathPrefix: "/srv/alpha", Tenant: "alpha", ReadOnly: true},
					},
				},
				mounts:  []node.Mount{{Source: "/srv/alpha/sub", Destination: "/data", Type: "bind", Options: []string{"rshared"}}},
				wantErr: node.ErrMountPolicyDenied,
			},
			{
				name:    "allow_tmpfs_false_denied",
				tenant:  "alpha",
				policy:  &node.MountPolicy{AllowTmpfs: false},
				mounts:  []node.Mount{{Source: "tmpfs", Destination: "/scratch", Type: "tmpfs"}},
				wantErr: node.ErrMountPolicyDenied,
			},
			{
				name:   "verifier_escape_denied",
				tenant: "alpha",
				policy: &node.MountPolicy{
					AllowedHostPaths: map[string]node.AllowedHostPath{
						"a": {PathPrefix: "/srv/alpha", Tenant: "alpha", ReadOnly: true},
					},
				},
				verifier: fakeHostPathVerifier{
					fn: func(_, _ string) (string, error) {
						return "", node.ErrMountSourceEscape
					},
				},
				mounts:  []node.Mount{{Source: "/srv/alpha/link", Destination: "/data", Type: "bind"}},
				wantErr: node.ErrMountSourceEscape,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					world := nodesim.NewWorld(node.RealClock(), 2, nodesim.DefaultFaults())
					world.MountPolicy = tc.policy
					world.HostPathVerifier = tc.verifier

					runner, err := node.NewRunner(node.RunnerConfig{
						Unit: node.UnitSpec{
							ID:           "u-" + tc.name,
							Tenant:       tc.tenant,
							RuntimeClass: node.DefaultRuntimeClass,
							Containers: []node.UnitContainerSpec{
								{
									Name:   "app",
									Order:  10,
									Image:  "oci.local/app:v1",
									Mounts: tc.mounts,
								},
							},
							Lifecycle: baseLifecycle,
						},
						Runtime: world,
						Netns:   world,
						CNI:     world,
					})
					if err != nil {
						t.Fatalf("NewRunner: %v", err)
					}
					st, runErr := runner.Run(context.Background())
					if !errors.Is(runErr, tc.wantErr) {
						t.Fatalf("runErr = %v, want %v", runErr, tc.wantErr)
					}
					if !st.Failed || st.Phase != lifecycle.PhaseStopped {
						t.Fatalf("unexpected final state: %+v", st)
					}
					if err := world.AssertClean(); err != nil {
						t.Fatal(err)
					}
				})
			})
		}
	})
}
