//go:build drt

package drt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/Kaikei-e/Nayutar/core/node/lifecycle"
)

type nodeSpecWire struct {
	RestartPolicy           string `json:"restart_policy"`
	StopGraceMs             int64  `json:"stop_grace_ms"`
	BackoffBaseMs           int64  `json:"backoff_base_ms"`
	BackoffMaxMs            int64  `json:"backoff_max_ms"`
	BackoffResetMs          int64  `json:"backoff_reset_ms"`
	CNICount                int    `json:"cni_count"`
	ContainerCount          int    `json:"container_count"`
	DeleteTaskMaxRetries    int    `json:"delete_task_max_retries"`
	DeleteTaskBackoffBaseMs int64  `json:"delete_task_backoff_base_ms"`
	DeleteTaskBackoffMaxMs  int64  `json:"delete_task_backoff_max_ms"`
}

type nodeOp struct {
	Op             string
	Kind           string
	NowMs          int64
	CNIIndex       int
	ContainerIndex int
	ExitCode       uint32
	OK             bool
	TaskCreated    bool
	BaseMs         int64
	MaxMs          int64
	Attempt        int
}

func (o nodeOp) MarshalJSON() ([]byte, error) {
	switch o.Op {
	case "event":
		return json.Marshal(struct {
			Op             string `json:"op"`
			Kind           string `json:"kind"`
			NowMs          int64  `json:"now_ms"`
			CNIIndex       int    `json:"cni_index"`
			ContainerIndex int    `json:"container_index"`
			ExitCode       uint32 `json:"exit_code"`
			OK             bool   `json:"ok"`
			TaskCreated    bool   `json:"task_created"`
		}{o.Op, o.Kind, o.NowMs, o.CNIIndex, o.ContainerIndex, o.ExitCode, o.OK, o.TaskCreated})
	case "next_step":
		return json.Marshal(struct {
			Op    string `json:"op"`
			NowMs int64  `json:"now_ms"`
		}{o.Op, o.NowMs})
	case "backoff":
		return json.Marshal(struct {
			Op      string `json:"op"`
			BaseMs  int64  `json:"base_ms"`
			MaxMs   int64  `json:"max_ms"`
			Attempt int    `json:"attempt"`
		}{o.Op, o.BaseMs, o.MaxMs, o.Attempt})
	default:
		return nil, fmt.Errorf("unknown node op %q", o.Op)
	}
}

type nodeCase struct {
	ID   int          `json:"id"`
	Spec nodeSpecWire `json:"spec"`
	Ops  []nodeOp     `json:"ops"`
}

type nodeActionWire struct {
	Kind           string `json:"kind"`
	CNIIndex       int    `json:"cni_index"`
	ContainerIndex int    `json:"container_index"`
	WaitUntilMs    int64  `json:"wait_until_ms"`
}

type nodeContainerSlotWire struct {
	ImageReady          bool   `json:"image_ready"`
	ContainerCreated    bool   `json:"container_created"`
	TaskCreated         bool   `json:"task_created"`
	TaskRunning         bool   `json:"task_running"`
	StopSent            bool   `json:"stop_sent"`
	KillSent            bool   `json:"kill_sent"`
	HasExited           bool   `json:"has_exited"`
	LastExitCode        uint32 `json:"last_exit_code"`
	StopSentAtMs        int64  `json:"stop_sent_at_ms"`
	TaskDeleteAttempts  int    `json:"task_delete_attempts"`
	TaskDeleteRetryAtMs int64  `json:"task_delete_retry_at_ms"`
}

type nodeStateWire struct {
	Phase                string                  `json:"phase"`
	DesiredRunning       bool                    `json:"desired_running"`
	NetnsCreated         bool                    `json:"netns_created"`
	CNIAdded             int                     `json:"cni_added"`
	Containers           []nodeContainerSlotWire `json:"containers"`
	Failed               bool                    `json:"failed"`
	CleanupErrors        int                     `json:"cleanup_errors"`
	RestartCount         int                     `json:"restart_count"`
	BackoffAttempt       int                     `json:"backoff_attempt"`
	HasExited            bool                    `json:"has_exited"`
	LastExitCode         uint32                  `json:"last_exit_code"`
	ExitRecordedForCycle bool                    `json:"exit_recorded_for_cycle"`
	StartedAtMs          int64                   `json:"started_at_ms"`
	NextStartAtMs        int64                   `json:"next_start_at_ms"`
}

type nodeStep struct {
	Action     nodeActionWire `json:"action"`
	State      nodeStateWire  `json:"state"`
	WellFormed bool           `json:"well_formed"`
	BackoffMs  int64          `json:"backoff_ms"`
}

type nodeResult struct {
	ID    int        `json:"id"`
	Steps []nodeStep `json:"steps"`
}

var (
	nodeRestartPolicies = []string{"never", "onFailure", "always"}
	nodePhases          = []string{"init", "starting", "running", "backoff", "rolling_back", "stopping", "stopped", "teardown_failed"}
	nodeActionKinds     = []string{
		"none", "wait", "create_netns", "add_cni", "ensure_image", "create_container",
		"start_task", "term_task", "kill_task", "delete_task", "delete_container",
		"del_cni", "remove_netns",
	}
	nodeEventKinds = []lifecycle.EventKind{
		lifecycle.EvStartRequested,
		lifecycle.EvStopRequested,
		lifecycle.EvNetnsCreated,
		lifecycle.EvNetnsCreateFailed,
		lifecycle.EvCNIAdded,
		lifecycle.EvCNIAddFailed,
		lifecycle.EvImageReady,
		lifecycle.EvImageFailed,
		lifecycle.EvContainerCreated,
		lifecycle.EvContainerCreateFailed,
		lifecycle.EvTaskStarted,
		lifecycle.EvTaskStartFailed,
		lifecycle.EvTermSent,
		lifecycle.EvKillSent,
		lifecycle.EvTaskExited,
		lifecycle.EvTaskDeleted,
		lifecycle.EvContainerDeleted,
		lifecycle.EvCNIDeleted,
		lifecycle.EvNetnsRemoved,
	}
)

func parseNodeRestartPolicy(s string) (lifecycle.RestartPolicy, error) {
	switch s {
	case "never":
		return lifecycle.RestartNever, nil
	case "onFailure":
		return lifecycle.RestartOnFailure, nil
	case "always":
		return lifecycle.RestartAlways, nil
	default:
		return 0, fmt.Errorf("unknown restart policy %q", s)
	}
}

func toLifecycleSpec(w nodeSpecWire) (lifecycle.Spec, error) {
	rp, err := parseNodeRestartPolicy(w.RestartPolicy)
	if err != nil {
		return lifecycle.Spec{}, err
	}
	sp := lifecycle.Spec{
		RestartPolicy:           rp,
		StopGraceMs:             w.StopGraceMs,
		BackoffBaseMs:           w.BackoffBaseMs,
		BackoffMaxMs:            w.BackoffMaxMs,
		BackoffResetMs:          w.BackoffResetMs,
		CNICount:                w.CNICount,
		ContainerCount:          w.ContainerCount,
		DeleteTaskMaxRetries:    w.DeleteTaskMaxRetries,
		DeleteTaskBackoffBaseMs: w.DeleteTaskBackoffBaseMs,
		DeleteTaskBackoffMaxMs:  w.DeleteTaskBackoffMaxMs,
	}
	if err := sp.Validate(); err != nil {
		return lifecycle.Spec{}, err
	}
	return sp, nil
}

func parseNodeEventKind(s string) (lifecycle.EventKind, error) {
	for _, k := range nodeEventKinds {
		if k.String() == s {
			return k, nil
		}
	}
	return 0, fmt.Errorf("unknown event kind %q", s)
}

func toNodeActionWire(a lifecycle.Action) nodeActionWire {
	return nodeActionWire{
		Kind:           a.Kind.String(),
		CNIIndex:       a.CNIIndex,
		ContainerIndex: a.ContainerIndex,
		WaitUntilMs:    a.WaitUntilMs,
	}
}

func toNodeStateWire(st lifecycle.State) nodeStateWire {
	slots := make([]nodeContainerSlotWire, len(st.Containers))
	for i, c := range st.Containers {
		slots[i] = nodeContainerSlotWire{
			ImageReady:          c.ImageReady,
			ContainerCreated:    c.ContainerCreated,
			TaskCreated:         c.TaskCreated,
			TaskRunning:         c.TaskRunning,
			StopSent:            c.StopSent,
			KillSent:            c.KillSent,
			HasExited:           c.HasExited,
			LastExitCode:        c.LastExitCode,
			StopSentAtMs:        c.StopSentAtMs,
			TaskDeleteAttempts:  c.TaskDeleteAttempts,
			TaskDeleteRetryAtMs: c.TaskDeleteRetryAtMs,
		}
	}
	return nodeStateWire{
		Phase:                st.Phase.String(),
		DesiredRunning:       st.DesiredRunning,
		NetnsCreated:         st.NetnsCreated,
		CNIAdded:             st.CNIAdded,
		Containers:           slots,
		Failed:               st.Failed,
		CleanupErrors:        st.CleanupErrors,
		RestartCount:         st.RestartCount,
		BackoffAttempt:       st.BackoffAttempt,
		HasExited:            st.HasExited,
		LastExitCode:         st.LastExitCode,
		ExitRecordedForCycle: st.ExitRecordedForCycle,
		StartedAtMs:          st.StartedAtMs,
		NextStartAtMs:        st.NextStartAtMs,
	}
}

func nodeSlotResourcesEmpty(c nodeContainerSlotWire) bool {
	return !c.ImageReady &&
		!c.ContainerCreated &&
		!c.TaskCreated &&
		!c.TaskRunning &&
		!c.StopSent &&
		!c.KillSent
}

func nodeStateResourcesEmpty(s nodeStateWire) bool {
	if s.NetnsCreated || s.CNIAdded != 0 {
		return false
	}
	for _, c := range s.Containers {
		if !nodeSlotResourcesEmpty(c) {
			return false
		}
	}
	return true
}

func genNodeSpec(rng *rand.Rand, profile string) nodeSpecWire {
	policy := pick(rng, nodeRestartPolicies)
	stopGrace := int64(rng.IntN(4001))
	if chance(rng, 12) {
		stopGrace = 0
	}
	base := int64(1 + rng.IntN(1000))
	maxMs := base + int64(rng.IntN(12000))
	if chance(rng, 12) {
		maxMs = base
	}
	resetMs := int64(rng.IntN(20001))
	cniCount := rng.IntN(4) // 0..3
	containerCount := 1 + rng.IntN(4)
	var delMaxRetries int
	var delBaseMs, delMaxMs int64
	if chance(rng, 50) {
		delMaxRetries = 1 + rng.IntN(5)
		delBaseMs = 10 + int64(rng.IntN(200))
		delMaxMs = delBaseMs + int64(rng.IntN(800))
		if chance(rng, 20) {
			delMaxMs = delBaseMs
		}
	}

	switch profile {
	case "rollback_netns", "rollback_cni0", "rollback_cni1", "rollback_image", "rollback_container", "rollback_task":
		cniCount = 2 + rng.IntN(2) // 2..3
	case "rollback_image_partial", "rollback_container_partial", "rollback_task_partial", "rollback_starting_early_exit":
		cniCount = 2 + rng.IntN(2)
		containerCount = 2 + rng.IntN(3) // 2..4
	case "restart_backoff_reset":
		policy = "always"
		base = 100 + int64(rng.IntN(400))
		maxMs = base * 4
		resetMs = 5000 + int64(rng.IntN(5000))
		cniCount = 1 + rng.IntN(3)
		delMaxRetries, delBaseMs, delMaxMs = 0, 0, 0
	case "restart_on_failure":
		policy = "onFailure"
		base = 100 + int64(rng.IntN(300))
		maxMs = base * 8
		resetMs = 4000
		cniCount = 2
		delMaxRetries, delBaseMs, delMaxMs = 0, 0, 0
	case "restart_never":
		policy = "never"
		cniCount = 2
	case "sigkill_grace":
		stopGrace = 1000 + int64(rng.IntN(3000))
		cniCount = 2
	case "stop_in_backoff":
		policy = "always"
		base = 500
		maxMs = 4000
		cniCount = 2
		delMaxRetries, delBaseMs, delMaxMs = 0, 0, 0
	case "stop_in_init", "stop_in_starting_empty", "stop_in_starting_partial":
		cniCount = 2
	case "clean_exit_all_peers":
		if chance(rng, 50) {
			policy = "never"
		} else {
			policy = "onFailure"
		}
		cniCount = 2
		containerCount = 2 + rng.IntN(3) // 2..4
	case "clean_exit_then_fail_on_failure":
		policy = "onFailure"
		base = 100 + int64(rng.IntN(300))
		maxMs = base * 4
		resetMs = 4000
		cniCount = 2
		containerCount = 2 + rng.IntN(3) // 2..4
		delMaxRetries, delBaseMs, delMaxMs = 0, 0, 0
	case "clean_exit_then_fail_never":
		policy = "never"
		cniCount = 2
		containerCount = 2 + rng.IntN(3) // 2..4
	case "clean_exit_then_stop":
		if chance(rng, 50) {
			policy = "never"
		} else {
			policy = "onFailure"
		}
		cniCount = 2
		containerCount = 2 + rng.IntN(3) // 2..4
	case "late_exit_during_backoff":
		if chance(rng, 50) {
			policy = "always"
		} else {
			policy = "onFailure"
		}
		base = 200 + int64(rng.IntN(300))
		maxMs = base * 8
		resetMs = 500 + int64(rng.IntN(1000))
		cniCount = 2
		containerCount = 2 + rng.IntN(3) // 2..4
		delMaxRetries, delBaseMs, delMaxMs = 0, 0, 0
	case "out_of_order_wrong_index":
		policy = "never"
		cniCount = 2
		containerCount = 2 + rng.IntN(3) // 2..4
	case "delete_task_retry_recover":
		policy = "never"
		cniCount = 1 + rng.IntN(2)
		containerCount = 1 + rng.IntN(3)
		if chance(rng, 50) {
			delMaxRetries, delBaseMs, delMaxMs = 0, 0, 0
		} else {
			delMaxRetries = 2 + rng.IntN(3)
			delBaseMs = 25 + int64(rng.IntN(100))
			delMaxMs = delBaseMs * 4
		}
	case "delete_task_retry_exhaust_stopping":
		policy = "never"
		cniCount = 1 + rng.IntN(2)
		containerCount = 1 + rng.IntN(3)
		if chance(rng, 50) {
			delMaxRetries, delBaseMs, delMaxMs = 0, 0, 0
		} else {
			delMaxRetries = 1 + rng.IntN(3)
			delBaseMs = 20 + int64(rng.IntN(80))
			delMaxMs = delBaseMs * 4
		}
	case "delete_task_retry_exhaust_backoff":
		policy = "onFailure"
		base = 200 + int64(rng.IntN(300))
		maxMs = base * 4
		cniCount = 1 + rng.IntN(2)
		containerCount = 1 + rng.IntN(3)
		if chance(rng, 50) {
			delMaxRetries, delBaseMs, delMaxMs = 0, 0, 0
		} else {
			delMaxRetries = 1 + rng.IntN(2)
			delBaseMs = 20 + int64(rng.IntN(80))
			delMaxMs = delBaseMs * 4
		}
	case "rollback_task_start_failed_leak":
		policy = "never"
		cniCount = 2
		containerCount = 2 + rng.IntN(2)
	}

	return nodeSpecWire{
		RestartPolicy:           policy,
		StopGraceMs:             stopGrace,
		BackoffBaseMs:           base,
		BackoffMaxMs:            maxMs,
		BackoffResetMs:          resetMs,
		CNICount:                cniCount,
		ContainerCount:          containerCount,
		DeleteTaskMaxRetries:    delMaxRetries,
		DeleteTaskBackoffBaseMs: delBaseMs,
		DeleteTaskBackoffMaxMs:  delMaxMs,
	}
}

func genNodeBackoffOp(rng *rand.Rand) nodeOp {
	var base, maxMs int64
	var attempt int
	switch rng.IntN(6) {
	case 0:
		base = 0
		maxMs = int64(rng.IntN(1000))
		attempt = rng.IntN(10)
	case 1:
		base = 1 + int64(rng.IntN(1000))
		maxMs = 0
		attempt = rng.IntN(10)
	case 2:
		maxMs = 1 + int64(rng.IntN(500))
		base = maxMs + 1 + int64(rng.IntN(500))
		attempt = rng.IntN(10)
	case 3:
		base = 1 + int64(rng.IntN(500))
		maxMs = base * (1 << uint(rng.IntN(6)))
		attempt = rng.IntN(12)
	case 4:
		base = 1 + int64(rng.IntN(1000))
		maxMs = int64(1)<<50 + rng.Int64N(1<<40)
		attempt = 40 + rng.IntN(35)
	default:
		base = 1 + int64(rng.IntN(2000))
		maxMs = base + int64(rng.IntN(100000))
		attempt = rng.IntN(20)
	}
	return nodeOp{
		Op:      "backoff",
		BaseMs:  base,
		MaxMs:   maxMs,
		Attempt: attempt,
	}
}

func makeEventOp(kind lifecycle.EventKind, nowMs int64, cniIdx, containerIdx int, exitCode uint32, ok bool) nodeOp {
	return nodeOp{
		Op:             "event",
		Kind:           kind.String(),
		NowMs:          nowMs,
		CNIIndex:       cniIdx,
		ContainerIndex: containerIdx,
		ExitCode:       exitCode,
		OK:             ok,
	}
}

func makeEventOpWithTaskCreated(kind lifecycle.EventKind, nowMs int64, cniIdx, containerIdx int, exitCode uint32, ok, taskCreated bool) nodeOp {
	op := makeEventOp(kind, nowMs, cniIdx, containerIdx, exitCode, ok)
	op.TaskCreated = taskCreated
	return op
}

func highestTaskCreatedContainerIndex(st lifecycle.State) (int, bool) {
	for i := len(st.Containers) - 1; i >= 0; i-- {
		if st.Containers[i].TaskCreated {
			return i, true
		}
	}
	return 0, false
}

func runningContainerIndices(st lifecycle.State) []int {
	out := make([]int, 0, len(st.Containers))
	for i, c := range st.Containers {
		if c.TaskRunning {
			out = append(out, i)
		}
	}
	return out
}

func highestRunningContainerIndex(st lifecycle.State) (int, bool) {
	for i := len(st.Containers) - 1; i >= 0; i-- {
		if st.Containers[i].TaskRunning {
			return i, true
		}
	}
	return 0, false
}

func generateNodeCases(seed uint64, n int) []nodeCase {
	rng := rand.New(rand.NewPCG(seed, 0x6e6f64656c696665))
	profiles := []string{
		"rollback_netns",
		"rollback_cni0",
		"rollback_cni1",
		"rollback_image",
		"rollback_container",
		"rollback_task",
		"rollback_image_partial",
		"rollback_container_partial",
		"rollback_task_partial",
		"rollback_starting_early_exit",
		"restart_backoff_reset",
		"restart_on_failure",
		"restart_never",
		"sigkill_grace",
		"stop_in_backoff",
		"stop_in_init",
		"stop_in_starting_empty",
		"stop_in_starting_partial",
		"clean_exit_all_peers",
		"clean_exit_then_fail_on_failure",
		"clean_exit_then_fail_never",
		"clean_exit_then_stop",
		"late_exit_during_backoff",
		"out_of_order_wrong_index",
		"delete_task_retry_recover",
		"delete_task_retry_exhaust_stopping",
		"delete_task_retry_exhaust_backoff",
		"rollback_task_start_failed_leak",
		"random",
	}

	cases := make([]nodeCase, n)
	for i := range n {
		var profile string
		if i < len(profiles)*2 {
			profile = profiles[i%len(profiles)]
		} else if chance(rng, 55) {
			profile = pick(rng, profiles[:len(profiles)-1])
		} else {
			profile = "random"
		}

		specWire := genNodeSpec(rng, profile)
		sp, err := toLifecycleSpec(specWire)
		if err != nil {
			panic(fmt.Sprintf("generated invalid node spec: %v", err))
		}

		// Mirror state with lifecycle only to steer generated event sequences into deep states.
		st := lifecycle.InitState(sp.ContainerCount)
		now := int64(rng.IntN(100))
		ops := make([]nodeOp, 0, 120)

		emit := func(op nodeOp) {
			ops = append(ops, op)
			if op.Op == "event" {
				k, err := parseNodeEventKind(op.Kind)
				if err != nil {
					panic(err)
				}
				st = lifecycle.ApplyEvent(sp, st, lifecycle.Event{
					Kind:           k,
					NowMs:          op.NowMs,
					CNIIndex:       op.CNIIndex,
					ContainerIndex: op.ContainerIndex,
					ExitCode:       op.ExitCode,
					OK:             op.OK,
					TaskCreated:    op.TaskCreated,
				})
			}
		}

		emitNext := func(t int64) lifecycle.Action {
			emit(nodeOp{Op: "next_step", NowMs: t})
			return lifecycle.NextStep(sp, st, t)
		}

		drainTeardown := func() {
			for range 160 {
				act := emitNext(now)
				switch act.Kind {
				case lifecycle.ActionNone:
					return
				case lifecycle.ActionTermTask:
					emit(makeEventOp(lifecycle.EvTermSent, now, 0, act.ContainerIndex, 0, true))
					now += 10
				case lifecycle.ActionWait:
					idx, hasRunning := highestRunningContainerIndex(st)
					if act.WaitUntilMs > now {
						if hasRunning && st.Containers[idx].StopSent && !st.Containers[idx].KillSent && chance(rng, 60) {
							emit(makeEventOp(lifecycle.EvKillSent, act.WaitUntilMs-1, 0, idx, 0, true))
						}
						now = act.WaitUntilMs
					} else if hasRunning {
						now += 20
						code := uint32(137)
						if chance(rng, 30) {
							code = 143
						}
						emit(makeEventOp(lifecycle.EvTaskExited, now, 0, idx, code, true))
					} else {
						return
					}
				case lifecycle.ActionKillTask:
					emit(makeEventOp(lifecycle.EvKillSent, now, 0, act.ContainerIndex, 0, true))
					now += 15
					emit(makeEventOp(lifecycle.EvTaskExited, now, 0, act.ContainerIndex, 137, true))
				case lifecycle.ActionDeleteTask:
					emit(makeEventOp(lifecycle.EvTaskDeleted, now, 0, act.ContainerIndex, 0, chance(rng, 70)))
				case lifecycle.ActionDeleteContainer:
					emit(makeEventOp(lifecycle.EvContainerDeleted, now, 0, act.ContainerIndex, 0, chance(rng, 70)))
				case lifecycle.ActionDelCNI:
					emit(makeEventOp(lifecycle.EvCNIDeleted, now, act.CNIIndex, 0, 0, chance(rng, 70)))
				case lifecycle.ActionRemoveNetns:
					emit(makeEventOp(lifecycle.EvNetnsRemoved, now, 0, 0, 0, chance(rng, 70)))
				default:
					return
				}
				now += 10
			}
		}

		driveToRunning := func(failAt lifecycle.ActionKind, failCNI, failContainer int) bool {
			if st.Phase == lifecycle.PhaseInit {
				emitNext(now)
				emit(makeEventOp(lifecycle.EvStartRequested, now, 0, 0, 0, false))
				now += 10
			}
			for range 60 {
				act := emitNext(now)
				if st.Phase == lifecycle.PhaseRunning {
					return true
				}
				shouldFail := act.Kind == failAt &&
					(act.Kind != lifecycle.ActionAddCNI || failCNI < 0 || act.CNIIndex == failCNI) &&
					((act.Kind != lifecycle.ActionEnsureImage && act.Kind != lifecycle.ActionCreateContainer && act.Kind != lifecycle.ActionStartTask) ||
						failContainer < 0 || act.ContainerIndex == failContainer)
				switch act.Kind {
				case lifecycle.ActionCreateNetns:
					if shouldFail {
						emit(makeEventOp(lifecycle.EvNetnsCreateFailed, now, 0, 0, 0, false))
						return false
					}
					emit(makeEventOp(lifecycle.EvNetnsCreated, now, 0, 0, 0, true))
				case lifecycle.ActionAddCNI:
					if shouldFail {
						emit(makeEventOp(lifecycle.EvCNIAddFailed, now, act.CNIIndex, 0, 0, false))
						return false
					}
					emit(makeEventOp(lifecycle.EvCNIAdded, now, act.CNIIndex, 0, 0, true))
				case lifecycle.ActionEnsureImage:
					if shouldFail {
						emit(makeEventOp(lifecycle.EvImageFailed, now, 0, act.ContainerIndex, 0, false))
						return false
					}
					emit(makeEventOp(lifecycle.EvImageReady, now, 0, act.ContainerIndex, 0, true))
				case lifecycle.ActionCreateContainer:
					if shouldFail {
						emit(makeEventOp(lifecycle.EvContainerCreateFailed, now, 0, act.ContainerIndex, 0, false))
						return false
					}
					emit(makeEventOp(lifecycle.EvContainerCreated, now, 0, act.ContainerIndex, 0, true))
				case lifecycle.ActionStartTask:
					if shouldFail {
						emit(makeEventOp(lifecycle.EvTaskStartFailed, now, 0, act.ContainerIndex, 0, false))
						return false
					}
					emit(makeEventOp(lifecycle.EvTaskStarted, now, 0, act.ContainerIndex, 0, true))
					if st.Phase == lifecycle.PhaseRunning {
						return true
					}
				default:
					return st.Phase == lifecycle.PhaseRunning
				}
				now += 10
			}
			return st.Phase == lifecycle.PhaseRunning
		}

		restartThroughBackoff := func() {
			for range 160 {
				if st.Phase == lifecycle.PhaseRunning {
					return
				}
				act := emitNext(now)
				switch act.Kind {
				case lifecycle.ActionTermTask:
					emit(makeEventOp(lifecycle.EvTermSent, now, 0, act.ContainerIndex, 0, true))
				case lifecycle.ActionKillTask:
					emit(makeEventOp(lifecycle.EvKillSent, now, 0, act.ContainerIndex, 0, true))
					now += 10
					emit(makeEventOp(lifecycle.EvTaskExited, now, 0, act.ContainerIndex, 137, true))
				case lifecycle.ActionDeleteTask:
					emit(makeEventOp(lifecycle.EvTaskDeleted, now, 0, act.ContainerIndex, 0, chance(rng, 80)))
				case lifecycle.ActionDeleteContainer:
					emit(makeEventOp(lifecycle.EvContainerDeleted, now, 0, act.ContainerIndex, 0, chance(rng, 80)))
				case lifecycle.ActionWait:
					idx, hasRunning := highestRunningContainerIndex(st)
					if hasRunning {
						if act.WaitUntilMs > now {
							if chance(rng, 50) {
								now += 10
								emit(makeEventOp(lifecycle.EvTaskExited, now, 0, idx, 143, true))
							} else {
								now = act.WaitUntilMs
							}
						} else {
							now += 10
							emit(makeEventOp(lifecycle.EvTaskExited, now, 0, idx, 137, true))
						}
					} else if act.WaitUntilMs > now {
						// Probe premature container_created before backoff expires.
						emit(makeEventOp(lifecycle.EvContainerCreated, act.WaitUntilMs-1, 0, 0, 0, true))
						now = act.WaitUntilMs
					} else {
						now += 10
					}
				case lifecycle.ActionCreateContainer:
					emit(makeEventOp(lifecycle.EvContainerCreated, now, 0, act.ContainerIndex, 0, true))
				case lifecycle.ActionStartTask:
					emit(makeEventOp(lifecycle.EvTaskStarted, now, 0, act.ContainerIndex, 0, true))
					if st.Phase == lifecycle.PhaseRunning {
						return
					}
				default:
					return
				}
				now += 5
			}
		}

		exitAllRunningClean := func() {
			order := runningContainerIndices(st)
			rng.Shuffle(len(order), func(a, b int) { order[a], order[b] = order[b], order[a] })
			for _, idx := range order {
				if st.Phase != lifecycle.PhaseRunning {
					return
				}
				now += 25
				emit(makeEventOp(lifecycle.EvTaskExited, now, 0, idx, 0, true))
				emitNext(now)
			}
		}

		switch profile {
		case "rollback_netns":
			driveToRunning(lifecycle.ActionCreateNetns, -1, -1)
			drainTeardown()
		case "rollback_cni0":
			driveToRunning(lifecycle.ActionAddCNI, 0, -1)
			drainTeardown()
		case "rollback_cni1":
			driveToRunning(lifecycle.ActionAddCNI, 1, -1)
			drainTeardown()
		case "rollback_image":
			driveToRunning(lifecycle.ActionEnsureImage, -1, rng.IntN(sp.ContainerCount))
			drainTeardown()
		case "rollback_container":
			driveToRunning(lifecycle.ActionCreateContainer, -1, rng.IntN(sp.ContainerCount))
			drainTeardown()
		case "rollback_task":
			driveToRunning(lifecycle.ActionStartTask, -1, rng.IntN(sp.ContainerCount))
			drainTeardown()
		case "rollback_image_partial":
			failIdx := 1 + rng.IntN(sp.ContainerCount-1)
			driveToRunning(lifecycle.ActionEnsureImage, -1, failIdx)
			drainTeardown()
		case "rollback_container_partial":
			failIdx := 1 + rng.IntN(sp.ContainerCount-1)
			driveToRunning(lifecycle.ActionCreateContainer, -1, failIdx)
			drainTeardown()
		case "rollback_task_partial":
			failIdx := 1 + rng.IntN(sp.ContainerCount-1)
			driveToRunning(lifecycle.ActionStartTask, -1, failIdx)
			drainTeardown()
		case "rollback_starting_early_exit":
			// Start 1..(n-1) tasks, then exit one already-started task while still in PhaseStarting.
			stopBefore := 1 + rng.IntN(sp.ContainerCount-1)
			emitNext(now)
			emit(makeEventOp(lifecycle.EvStartRequested, now, 0, 0, 0, false))
			now += 10
			for range 60 {
				act := emitNext(now)
				if act.Kind == lifecycle.ActionStartTask && act.ContainerIndex == stopBefore {
					earlyIdx := rng.IntN(stopBefore)
					code := uint32(0)
					if chance(rng, 50) {
						code = 2
					}
					emit(makeEventOp(lifecycle.EvTaskExited, now, 0, earlyIdx, code, true))
					break
				}
				switch act.Kind {
				case lifecycle.ActionCreateNetns:
					emit(makeEventOp(lifecycle.EvNetnsCreated, now, 0, 0, 0, true))
				case lifecycle.ActionAddCNI:
					emit(makeEventOp(lifecycle.EvCNIAdded, now, act.CNIIndex, 0, 0, true))
				case lifecycle.ActionEnsureImage:
					emit(makeEventOp(lifecycle.EvImageReady, now, 0, act.ContainerIndex, 0, true))
				case lifecycle.ActionCreateContainer:
					emit(makeEventOp(lifecycle.EvContainerCreated, now, 0, act.ContainerIndex, 0, true))
				case lifecycle.ActionStartTask:
					emit(makeEventOp(lifecycle.EvTaskStarted, now, 0, act.ContainerIndex, 0, true))
				default:
					break
				}
				now += 10
			}
			drainTeardown()
		case "stop_in_init":
			emitNext(now)
			emit(makeEventOp(lifecycle.EvStopRequested, now, 0, 0, 0, false))
			emitNext(now)
		case "stop_in_starting_empty":
			emit(makeEventOp(lifecycle.EvStartRequested, now, 0, 0, 0, false))
			emitNext(now)
			emit(makeEventOp(lifecycle.EvStopRequested, now, 0, 0, 0, false))
			emitNext(now)
		case "stop_in_starting_partial":
			emit(makeEventOp(lifecycle.EvStartRequested, now, 0, 0, 0, false))
			emit(makeEventOp(lifecycle.EvNetnsCreated, now, 0, 0, 0, true))
			emit(makeEventOp(lifecycle.EvCNIAdded, now, 0, 0, 0, true))
			if chance(rng, 50) {
				emit(makeEventOp(lifecycle.EvCNIAdded, now, 1, 0, 0, true))
				emit(makeEventOp(lifecycle.EvImageReady, now, 0, 0, 0, true))
			}
			emit(makeEventOp(lifecycle.EvStopRequested, now, 0, 0, 0, false))
			drainTeardown()
		case "sigkill_grace":
			if driveToRunning(lifecycle.ActionNone, -1, -1) {
				emitNext(now)
				now += 100
				emit(makeEventOp(lifecycle.EvStopRequested, now, 0, 0, 0, false))
				act := emitNext(now)
				target := act.ContainerIndex
				if sp.ContainerCount > 1 && target > 0 {
					// Probe wrong-index term_sent on lower container while higher is running.
					emit(makeEventOp(lifecycle.EvTermSent, now, 0, 0, 0, true))
				}
				emit(makeEventOp(lifecycle.EvTermSent, now, 0, target, 0, true))
				if sp.StopGraceMs > 0 {
					if now > 0 {
						emitNext(now - 1)
						emit(makeEventOp(lifecycle.EvKillSent, now-1, 0, target, 0, true))
					}
					emitNext(now + sp.StopGraceMs - 1)
					emit(makeEventOp(lifecycle.EvKillSent, now+sp.StopGraceMs-1, 0, target, 0, true))
				}
				// Check illegal out-of-order deletes while task is still running.
				emit(makeEventOp(lifecycle.EvTaskDeleted, now, 0, target, 0, true))
				emit(makeEventOp(lifecycle.EvContainerDeleted, now, 0, target, 0, true))
				now += sp.StopGraceMs
				emitNext(now)
				emit(makeEventOp(lifecycle.EvKillSent, now, 0, target, 0, true))
				emitNext(now)
				now += 50
				emit(makeEventOp(lifecycle.EvTaskExited, now, 0, target, 137, true))
				drainTeardown()
			}
		case "restart_never":
			if driveToRunning(lifecycle.ActionNone, -1, -1) {
				now += 50
				emit(makeEventOp(lifecycle.EvTaskExited, now, 0, rng.IntN(sp.ContainerCount), 1, true))
				drainTeardown()
			}
		case "restart_on_failure":
			if driveToRunning(lifecycle.ActionNone, -1, -1) {
				if chance(rng, 50) {
					exitAllRunningClean()
					drainTeardown()
				} else {
					now += 50
					emit(makeEventOp(lifecycle.EvTaskExited, now, 0, rng.IntN(sp.ContainerCount), 2, true))
					restartThroughBackoff()
					exitAllRunningClean()
					drainTeardown()
				}
			}
		case "restart_backoff_reset":
			if driveToRunning(lifecycle.ActionNone, -1, -1) {
				for crash := range 4 {
					now += 50
					emit(makeEventOp(lifecycle.EvTaskExited, now, 0, rng.IntN(sp.ContainerCount), uint32(crash), true))
					restartThroughBackoff()
				}
				now += sp.BackoffResetMs + int64(rng.IntN(1000))
				emit(makeEventOp(lifecycle.EvTaskExited, now, 0, rng.IntN(sp.ContainerCount), 1, true))
				restartThroughBackoff()
				now += 20
				emit(makeEventOp(lifecycle.EvStopRequested, now, 0, 0, 0, false))
				drainTeardown()
			}
		case "stop_in_backoff":
			if driveToRunning(lifecycle.ActionNone, -1, -1) {
				now += 30
				emit(makeEventOp(lifecycle.EvTaskExited, now, 0, rng.IntN(sp.ContainerCount), 1, true))
				if chance(rng, 50) {
					for range 4 {
						act := emitNext(now)
						switch act.Kind {
						case lifecycle.ActionTermTask:
							emit(makeEventOp(lifecycle.EvTermSent, now, 0, act.ContainerIndex, 0, true))
							now += 10
							emit(makeEventOp(lifecycle.EvTaskExited, now, 0, act.ContainerIndex, 143, true))
						case lifecycle.ActionDeleteTask:
							emit(makeEventOp(lifecycle.EvTaskDeleted, now, 0, act.ContainerIndex, 0, true))
						case lifecycle.ActionDeleteContainer:
							emit(makeEventOp(lifecycle.EvContainerDeleted, now, 0, act.ContainerIndex, 0, true))
						}
					}
				}
				emit(makeEventOp(lifecycle.EvStopRequested, now, 0, 0, 0, false))
				drainTeardown()
			}
		case "clean_exit_all_peers":
			if driveToRunning(lifecycle.ActionNone, -1, -1) {
				exitAllRunningClean()
				drainTeardown()
			}
		case "clean_exit_then_fail_on_failure":
			if driveToRunning(lifecycle.ActionNone, -1, -1) {
				order := runningContainerIndices(st)
				rng.Shuffle(len(order), func(a, b int) { order[a], order[b] = order[b], order[a] })
				cleanCount := 1 + rng.IntN(len(order)-1)
				for _, idx := range order[:cleanCount] {
					now += 20
					emit(makeEventOp(lifecycle.EvTaskExited, now, 0, idx, 0, true))
					emitNext(now)
				}
				failIdx := order[cleanCount]
				now += 25
				emit(makeEventOp(lifecycle.EvTaskExited, now, 0, failIdx, 2, true))
				restartThroughBackoff()
				exitAllRunningClean()
				drainTeardown()
			}
		case "clean_exit_then_fail_never":
			if driveToRunning(lifecycle.ActionNone, -1, -1) {
				order := runningContainerIndices(st)
				rng.Shuffle(len(order), func(a, b int) { order[a], order[b] = order[b], order[a] })
				cleanCount := 1 + rng.IntN(len(order)-1)
				for _, idx := range order[:cleanCount] {
					now += 20
					emit(makeEventOp(lifecycle.EvTaskExited, now, 0, idx, 0, true))
					emitNext(now)
				}
				failIdx := order[cleanCount]
				now += 25
				emit(makeEventOp(lifecycle.EvTaskExited, now, 0, failIdx, 3, true))
				drainTeardown()
			}
		case "clean_exit_then_stop":
			if driveToRunning(lifecycle.ActionNone, -1, -1) {
				order := runningContainerIndices(st)
				rng.Shuffle(len(order), func(a, b int) { order[a], order[b] = order[b], order[a] })
				cleanCount := 1 + rng.IntN(len(order)-1)
				for _, idx := range order[:cleanCount] {
					now += 20
					emit(makeEventOp(lifecycle.EvTaskExited, now, 0, idx, 0, true))
					emitNext(now)
				}
				now += 20
				emit(makeEventOp(lifecycle.EvStopRequested, now, 0, 0, 0, false))
				if chance(rng, 50) {
					// Remaining peers exit cleanly on SIGTERM.
					for {
						act := emitNext(now)
						if act.Kind == lifecycle.ActionTermTask {
							emit(makeEventOp(lifecycle.EvTermSent, now, 0, act.ContainerIndex, 0, true))
							now += 15
							emit(makeEventOp(lifecycle.EvTaskExited, now, 0, act.ContainerIndex, 0, true))
						} else {
							break
						}
					}
				}
				drainTeardown()
			}
		case "late_exit_during_backoff":
			if driveToRunning(lifecycle.ActionNone, -1, -1) {
				// First quick crash + restart so BackoffAttempt >= 1.
				now += 20
				emit(makeEventOp(lifecycle.EvTaskExited, now, 0, 0, 1, true))
				restartThroughBackoff()
				// Quick crash of one peer so BackoffAttempt stays > 0, then advance past BackoffResetMs before other peers exit.
				now += 20
				emit(makeEventOp(lifecycle.EvTaskExited, now, 0, 0, 2, true))
				act := emitNext(now)
				if act.Kind == lifecycle.ActionTermTask {
					emit(makeEventOp(lifecycle.EvTermSent, now, 0, act.ContainerIndex, 0, true))
					now = st.StartedAtMs + sp.BackoffResetMs + 100
					emit(makeEventOp(lifecycle.EvTaskExited, now, 0, act.ContainerIndex, 143, true))
					emitNext(now)
				}
				restartThroughBackoff()
				now += 20
				emit(makeEventOp(lifecycle.EvStopRequested, now, 0, 0, 0, false))
				drainTeardown()
			}
		case "out_of_order_wrong_index":
			emit(makeEventOp(lifecycle.EvStartRequested, now, 0, 0, 0, false))
			emit(makeEventOp(lifecycle.EvNetnsCreated, now, 0, 0, 0, true))
			// Out-of-order CNI add.
			emit(makeEventOp(lifecycle.EvCNIAdded, now, 1, 0, 0, true))
			emit(makeEventOp(lifecycle.EvCNIAdded, now, 0, 0, 0, true))
			emit(makeEventOp(lifecycle.EvCNIAdded, now, 1, 0, 0, true))
			// Out-of-order image ready + out-of-bounds index.
			emit(makeEventOp(lifecycle.EvImageReady, now, 0, 1, 0, true))
			emit(makeEventOp(lifecycle.EvImageReady, now, 0, sp.ContainerCount, 0, true))
			for idx := range sp.ContainerCount {
				emitNext(now)
				emit(makeEventOp(lifecycle.EvImageReady, now, 0, idx, 0, true))
			}
			// Out-of-order container created + out-of-bounds index.
			emit(makeEventOp(lifecycle.EvContainerCreated, now, 0, 1, 0, true))
			emit(makeEventOp(lifecycle.EvContainerCreated, now, 0, sp.ContainerCount, 0, true))
			for idx := range sp.ContainerCount {
				emitNext(now)
				emit(makeEventOp(lifecycle.EvContainerCreated, now, 0, idx, 0, true))
			}
			// Out-of-order task started + out-of-bounds index.
			emit(makeEventOp(lifecycle.EvTaskStarted, now, 0, 1, 0, true))
			emit(makeEventOp(lifecycle.EvTaskStarted, now, 0, sp.ContainerCount, 0, true))
			for idx := range sp.ContainerCount {
				emitNext(now)
				emit(makeEventOp(lifecycle.EvTaskStarted, now, 0, idx, 0, true))
			}
			now += 30
			emit(makeEventOp(lifecycle.EvStopRequested, now, 0, 0, 0, false))
			// Illegal remove_netns and wrong-index term/delete while tasks exist.
			emit(makeEventOp(lifecycle.EvNetnsRemoved, now, 0, 0, 0, true))
			emit(makeEventOp(lifecycle.EvTermSent, now, 0, 0, 0, true))
			emit(makeEventOp(lifecycle.EvTaskDeleted, now, 0, 0, 0, true))
			emit(makeEventOp(lifecycle.EvContainerDeleted, now, 0, 0, 0, true))
			// Stop all running tasks in reverse order.
			for idx := sp.ContainerCount - 1; idx >= 0; idx-- {
				emitNext(now)
				emit(makeEventOp(lifecycle.EvTermSent, now, 0, idx, 0, true))
				now += 10
				emit(makeEventOp(lifecycle.EvTaskExited, now, 0, idx, 143, true))
			}
			// Illegal forward-order delete_task, premature delete_container, premature remove_netns.
			emit(makeEventOp(lifecycle.EvTaskDeleted, now, 0, 0, 0, true))
			emit(makeEventOp(lifecycle.EvTaskDeleted, now, 0, sp.ContainerCount, 0, true))
			emit(makeEventOp(lifecycle.EvContainerDeleted, now, 0, sp.ContainerCount-1, 0, true))
			emit(makeEventOp(lifecycle.EvNetnsRemoved, now, 0, 0, 0, true))
			for idx := sp.ContainerCount - 1; idx >= 0; idx-- {
				emitNext(now)
				emit(makeEventOp(lifecycle.EvTaskDeleted, now, 0, idx, 0, true))
			}
			// Illegal forward-order delete_container and premature del_cni / remove_netns.
			emit(makeEventOp(lifecycle.EvContainerDeleted, now, 0, 0, 0, true))
			emit(makeEventOp(lifecycle.EvContainerDeleted, now, 0, sp.ContainerCount, 0, true))
			emit(makeEventOp(lifecycle.EvCNIDeleted, now, 1, 0, 0, true))
			emit(makeEventOp(lifecycle.EvNetnsRemoved, now, 0, 0, 0, true))
			for idx := sp.ContainerCount - 1; idx >= 0; idx-- {
				emitNext(now)
				emit(makeEventOp(lifecycle.EvContainerDeleted, now, 0, idx, 0, true))
			}
			// Illegal forward-order del_cni and premature remove_netns before CNI clean.
			emit(makeEventOp(lifecycle.EvCNIDeleted, now, 0, 0, 0, true))
			emit(makeEventOp(lifecycle.EvNetnsRemoved, now, 0, 0, 0, true))
			drainTeardown()
		case "delete_task_retry_recover":
			effectiveMaxRetries := sp.DeleteTaskMaxRetries
			if effectiveMaxRetries == 0 {
				effectiveMaxRetries = lifecycle.DefaultDeleteTaskMaxRetries
			}
			driveToRunning(lifecycle.ActionNone, -1, -1)
			now += 50
			emit(makeEventOp(lifecycle.EvStopRequested, now, 0, 0, 0, false))
			for idx := sp.ContainerCount - 1; idx >= 0; idx-- {
				emitNext(now)
				emit(makeEventOp(lifecycle.EvTermSent, now, 0, idx, 0, true))
				now += 10
				emit(makeEventOp(lifecycle.EvTaskExited, now, 0, idx, 143, true))
			}
			target := sp.ContainerCount - 1
			fails := 1 + rng.IntN(effectiveMaxRetries)
			for range fails {
				emitNext(now)
				emit(makeEventOp(lifecycle.EvTaskDeleted, now, 0, target, 0, false))
				act := emitNext(now)
				emit(makeEventOp(lifecycle.EvContainerDeleted, now, 0, target, 0, true))
				if act.WaitUntilMs > now {
					emitNext(act.WaitUntilMs - 1)
					now = act.WaitUntilMs
				} else {
					now += 10
				}
			}
			emitNext(now)
			emit(makeEventOp(lifecycle.EvTaskDeleted, now, 0, target, 0, true))
			now += 10
			drainTeardown()
		case "delete_task_retry_exhaust_stopping":
			effectiveMaxRetries := sp.DeleteTaskMaxRetries
			if effectiveMaxRetries == 0 {
				effectiveMaxRetries = lifecycle.DefaultDeleteTaskMaxRetries
			}
			driveToRunning(lifecycle.ActionNone, -1, -1)
			now += 50
			emit(makeEventOp(lifecycle.EvStopRequested, now, 0, 0, 0, false))
			for idx := sp.ContainerCount - 1; idx >= 0; idx-- {
				emitNext(now)
				emit(makeEventOp(lifecycle.EvTermSent, now, 0, idx, 0, true))
				now += 10
				emit(makeEventOp(lifecycle.EvTaskExited, now, 0, idx, 143, true))
			}
			target := sp.ContainerCount - 1
			for range effectiveMaxRetries + 1 {
				act := emitNext(now)
				if act.Kind == lifecycle.ActionWait && act.WaitUntilMs > now {
					emitNext(act.WaitUntilMs - 1)
					now = act.WaitUntilMs
					emitNext(now)
				}
				emit(makeEventOp(lifecycle.EvTaskDeleted, now, 0, target, 0, false))
				now++
			}
			emitNext(now + 100)
			emit(makeEventOp(lifecycle.EvContainerDeleted, now+100, 0, target, 0, true))
			emit(makeEventOp(lifecycle.EvTaskDeleted, now+100, 0, target, 0, true))
			emit(makeEventOp(lifecycle.EvStartRequested, now+100, 0, 0, 0, false))
			emit(makeEventOp(lifecycle.EvStopRequested, now+100, 0, 0, 0, false))
			emitNext(now + 200)
		case "delete_task_retry_exhaust_backoff":
			effectiveMaxRetries := sp.DeleteTaskMaxRetries
			if effectiveMaxRetries == 0 {
				effectiveMaxRetries = lifecycle.DefaultDeleteTaskMaxRetries
			}
			driveToRunning(lifecycle.ActionNone, -1, -1)
			now += 50
			target := sp.ContainerCount - 1
			emit(makeEventOp(lifecycle.EvTaskExited, now, 0, target, 1, true))
			for idx := target - 1; idx >= 0; idx-- {
				emitNext(now)
				emit(makeEventOp(lifecycle.EvTermSent, now, 0, idx, 0, true))
				now += 10
				emit(makeEventOp(lifecycle.EvTaskExited, now, 0, idx, 143, true))
			}
			for range effectiveMaxRetries + 1 {
				act := emitNext(now)
				if act.Kind == lifecycle.ActionWait && act.WaitUntilMs > now {
					emitNext(act.WaitUntilMs - 1)
					now = act.WaitUntilMs
					emitNext(now)
				}
				emit(makeEventOp(lifecycle.EvTaskDeleted, now, 0, target, 0, false))
				now++
			}
			emit(makeEventOp(lifecycle.EvContainerCreated, now+10000, 0, 0, 0, true))
			emit(makeEventOp(lifecycle.EvContainerDeleted, now+10000, 0, target, 0, true))
			emitNext(now + 10000)
		case "rollback_task_start_failed_leak":
			failIdx := 1 + rng.IntN(sp.ContainerCount-1)
			emitNext(now)
			emit(makeEventOp(lifecycle.EvStartRequested, now, 0, 0, 0, false))
			now += 10
		leakLoop:
			for range 60 {
				act := emitNext(now)
				if act.Kind == lifecycle.ActionStartTask && act.ContainerIndex == failIdx {
					emit(makeEventOpWithTaskCreated(lifecycle.EvTaskStartFailed, now, 0, failIdx, 0, false, true))
					break leakLoop
				}
				switch act.Kind {
				case lifecycle.ActionCreateNetns:
					emit(makeEventOp(lifecycle.EvNetnsCreated, now, 0, 0, 0, true))
				case lifecycle.ActionAddCNI:
					emit(makeEventOp(lifecycle.EvCNIAdded, now, act.CNIIndex, 0, 0, true))
				case lifecycle.ActionEnsureImage:
					emit(makeEventOp(lifecycle.EvImageReady, now, 0, act.ContainerIndex, 0, true))
				case lifecycle.ActionCreateContainer:
					emit(makeEventOp(lifecycle.EvContainerCreated, now, 0, act.ContainerIndex, 0, true))
				case lifecycle.ActionStartTask:
					emit(makeEventOp(lifecycle.EvTaskStarted, now, 0, act.ContainerIndex, 0, true))
				default:
					break leakLoop
				}
				now += 10
			}
			drainTeardown()
		default:
			// Random mix of guided actions, noisy out-of-order events, next_step queries, and backoff ops.
			numOps := 30 + rng.IntN(60)
			for range numOps {
				roll := rng.IntN(100)
				switch {
				case roll < 10:
					emit(genNodeBackoffOp(rng))
				case roll < 28:
					queryNow := now
					if chance(rng, 25) && now > 0 {
						queryNow = rng.Int64N(now)
					} else if chance(rng, 40) {
						queryNow = now + int64(rng.IntN(6000))
					}
					emitNext(queryNow)
				case roll < 70:
					act := lifecycle.NextStep(sp, st, now)
					switch act.Kind {
					case lifecycle.ActionNone:
						if st.Phase == lifecycle.PhaseInit {
							if chance(rng, 85) {
								emit(makeEventOp(lifecycle.EvStartRequested, now, 0, 0, 0, false))
							} else {
								emit(makeEventOp(lifecycle.EvStopRequested, now, 0, 0, 0, false))
							}
						} else {
							emit(makeEventOp(
								pick(rng, nodeEventKinds),
								now,
								rng.IntN(max(1, sp.CNICount+1)),
								rng.IntN(sp.ContainerCount+2),
								uint32(rng.IntN(4)),
								chance(rng, 50),
							))
						}
					case lifecycle.ActionCreateNetns:
						if chance(rng, 85) {
							emit(makeEventOp(lifecycle.EvNetnsCreated, now, 0, 0, 0, true))
						} else {
							emit(makeEventOp(lifecycle.EvNetnsCreateFailed, now, 0, 0, 0, false))
						}
					case lifecycle.ActionAddCNI:
						if chance(rng, 85) {
							emit(makeEventOp(lifecycle.EvCNIAdded, now, act.CNIIndex, 0, 0, true))
						} else {
							emit(makeEventOp(lifecycle.EvCNIAddFailed, now, act.CNIIndex, 0, 0, false))
						}
					case lifecycle.ActionEnsureImage:
						if chance(rng, 85) {
							emit(makeEventOp(lifecycle.EvImageReady, now, 0, act.ContainerIndex, 0, true))
						} else {
							emit(makeEventOp(lifecycle.EvImageFailed, now, 0, act.ContainerIndex, 0, false))
						}
					case lifecycle.ActionCreateContainer:
						if chance(rng, 85) {
							emit(makeEventOp(lifecycle.EvContainerCreated, now, 0, act.ContainerIndex, 0, true))
						} else {
							emit(makeEventOp(lifecycle.EvContainerCreateFailed, now, 0, act.ContainerIndex, 0, false))
						}
					case lifecycle.ActionStartTask:
						if chance(rng, 85) {
							emit(makeEventOp(lifecycle.EvTaskStarted, now, 0, act.ContainerIndex, 0, true))
						} else {
							emit(makeEventOpWithTaskCreated(lifecycle.EvTaskStartFailed, now, 0, act.ContainerIndex, 0, false, chance(rng, 50)))
						}
					case lifecycle.ActionTermTask:
						emit(makeEventOp(lifecycle.EvTermSent, now, 0, act.ContainerIndex, 0, true))
					case lifecycle.ActionKillTask:
						emit(makeEventOp(lifecycle.EvKillSent, now, 0, act.ContainerIndex, 0, true))
					case lifecycle.ActionDeleteTask:
						emit(makeEventOp(lifecycle.EvTaskDeleted, now, 0, act.ContainerIndex, 0, chance(rng, 75)))
					case lifecycle.ActionDeleteContainer:
						emit(makeEventOp(lifecycle.EvContainerDeleted, now, 0, act.ContainerIndex, 0, chance(rng, 75)))
					case lifecycle.ActionDelCNI:
						emit(makeEventOp(lifecycle.EvCNIDeleted, now, act.CNIIndex, 0, 0, chance(rng, 75)))
					case lifecycle.ActionRemoveNetns:
						emit(makeEventOp(lifecycle.EvNetnsRemoved, now, 0, 0, 0, chance(rng, 75)))
					case lifecycle.ActionWait:
						running := runningContainerIndices(st)
						if st.Phase == lifecycle.PhaseRunning && len(running) > 0 {
							if chance(rng, 65) {
								if chance(rng, 35) {
									now += sp.BackoffResetMs + int64(rng.IntN(200))
								} else {
									now += int64(rng.IntN(500))
								}
								emit(makeEventOp(lifecycle.EvTaskExited, now, 0, pick(rng, running), uint32(rng.IntN(3)), true))
							} else {
								emit(makeEventOp(lifecycle.EvStopRequested, now, 0, 0, 0, false))
							}
						} else if act.WaitUntilMs > now {
							now = act.WaitUntilMs
							emitNext(now)
						} else if len(running) > 0 {
							now += 50
							emit(makeEventOp(lifecycle.EvTaskExited, now, 0, pick(rng, running), 137, true))
						}
					}
					now += int64(rng.IntN(200))
				default:
					// Arbitrary adversarial/stale/out-of-order event.
					var evNow int64
					if chance(rng, 25) && now > 0 {
						evNow = rng.Int64N(now)
					} else {
						evNow = now + int64(rng.IntN(500))
					}
					emit(makeEventOpWithTaskCreated(
						pick(rng, nodeEventKinds),
						evNow,
						rng.IntN(max(1, sp.CNICount+2)),
						rng.IntN(sp.ContainerCount+2),
						uint32(rng.IntN(4)),
						chance(rng, 50),
						chance(rng, 25),
					))
				}
			}
		}

		// Probe post-stopped absorption and standalone backoff ops.
		if st.Phase == lifecycle.PhaseStopped {
			emit(makeEventOp(lifecycle.EvStartRequested, now+10, 0, 0, 0, false))
			emitNext(now + 10)
		}
		if chance(rng, 30) {
			emit(genNodeBackoffOp(rng))
		}

		cases[i] = nodeCase{
			ID:   i,
			Spec: specWire,
			Ops:  ops,
		}
	}
	return cases
}

func encodeNodeCases(t *testing.T, cases []nodeCase) [][]byte {
	t.Helper()
	out := make([][]byte, len(cases))
	for i, c := range cases {
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatalf("marshal node case %d: %v", c.ID, err)
		}
		out[i] = b
	}
	return out
}

type nodeHooks struct {
	cniAddFailNoCountAttempt          bool
	delCNIForwardOrder                bool
	deleteContainerWhileTaskCreated   bool
	deleteTaskWhileRunning            bool
	removeNetnsBeforeCNIClean         bool
	removeNetnsBeforeContainerClean   bool
	deleteContainerForwardOrder       bool
	deleteTaskForwardOrder            bool
	startTaskOutOfOrder               bool
	killBeforeGraceElapsed            bool
	restartNeverRestarts              bool
	restartOnFailureRestartsOnZero    bool
	restartAlwaysStopsOnZero          bool
	backoffNoCap                      bool
	backoffNoResetAfterHealthy        bool
	backoffNoIncrementOnRestart       bool
	stopInBackoffJumpsToStopped       bool
	containerCreateBeforeBackoffWait  bool
	stoppedAcceptsStart               bool
	ignoreCleanupErrorCount           bool
	containerDeleteKeepsImageTeardown bool
	stopInStartingEmptyEntersStopping bool
	deleteTaskFailClearsCreated       bool
	deleteTaskRetryNoWait             bool
	deleteTaskExhaustGoesStopped      bool
	taskStartFailedIgnoresLeak        bool
}

func runNodeCase(tc nodeCase, hooks nodeHooks) (nodeResult, error) {
	sp, err := toLifecycleSpec(tc.Spec)
	if err != nil {
		return nodeResult{}, err
	}
	st := lifecycle.InitState(sp.ContainerCount)
	steps := make([]nodeStep, len(tc.Ops))

	for i, op := range tc.Ops {
		switch op.Op {
		case "event":
			kind, err := parseNodeEventKind(op.Kind)
			if err != nil {
				return nodeResult{}, err
			}
			ev := lifecycle.Event{
				Kind:           kind,
				NowMs:          op.NowMs,
				CNIIndex:       op.CNIIndex,
				ContainerIndex: op.ContainerIndex,
				ExitCode:       op.ExitCode,
				OK:             op.OK,
				TaskCreated:    op.TaskCreated,
			}
			st = applyNodeEventWithHooks(sp, st, ev, hooks)
			steps[i] = nodeStep{
				Action:     toNodeActionWire(lifecycle.Action{Kind: lifecycle.ActionNone}),
				State:      toNodeStateWire(st),
				WellFormed: lifecycle.WellFormed(sp, st),
			}
		case "next_step":
			act := nextNodeStepWithHooks(sp, st, op.NowMs, hooks)
			steps[i] = nodeStep{
				Action:     toNodeActionWire(act),
				State:      toNodeStateWire(st),
				WellFormed: lifecycle.WellFormed(sp, st),
			}
		case "backoff":
			d := backoffWithHooks(op.BaseMs, op.MaxMs, op.Attempt, hooks)
			steps[i] = nodeStep{
				Action:     toNodeActionWire(lifecycle.Action{Kind: lifecycle.ActionNone}),
				State:      toNodeStateWire(st),
				WellFormed: lifecycle.WellFormed(sp, st),
				BackoffMs:  d,
			}
		default:
			return nodeResult{}, fmt.Errorf("unknown op %q", op.Op)
		}
	}

	return nodeResult{ID: tc.ID, Steps: steps}, nil
}

func backoffWithHooks(baseMs, maxMs int64, attempt int, hooks nodeHooks) int64 {
	if hooks.backoffNoCap && baseMs > 0 && maxMs > 0 {
		d := baseMs
		for range min(max(0, attempt), 20) {
			if d > math.MaxInt64/2 {
				break
			}
			d *= 2
		}
		return d
	}
	return lifecycle.BackoffMs(baseMs, maxMs, attempt)
}

func anySlotRunning(st lifecycle.State) bool {
	for _, c := range st.Containers {
		if c.TaskRunning {
			return true
		}
	}
	return false
}

func anySlotTaskCreated(st lifecycle.State) bool {
	for _, c := range st.Containers {
		if c.TaskCreated {
			return true
		}
	}
	return false
}

func anySlotContainerCreated(st lifecycle.State) bool {
	for _, c := range st.Containers {
		if c.ContainerCreated {
			return true
		}
	}
	return false
}

func allSlotsContainerCreated(st lifecycle.State) bool {
	if len(st.Containers) == 0 {
		return false
	}
	for _, c := range st.Containers {
		if !c.ContainerCreated {
			return false
		}
	}
	return true
}

func allSlotsImageReady(st lifecycle.State) bool {
	if len(st.Containers) == 0 {
		return false
	}
	for _, c := range st.Containers {
		if !c.ImageReady {
			return false
		}
	}
	return true
}

func anySlotNonEmpty(st lifecycle.State) bool {
	for _, c := range st.Containers {
		if !c.ResourcesEmpty() {
			return true
		}
	}
	return false
}

func nextNodeStepWithHooks(sp lifecycle.Spec, st lifecycle.State, nowMs int64, hooks nodeHooks) lifecycle.Action {
	isTeardown := st.Phase == lifecycle.PhaseStopping || st.Phase == lifecycle.PhaseRollingBack
	isTeardownOrBackoff := isTeardown || st.Phase == lifecycle.PhaseBackoff

	if hooks.startTaskOutOfOrder && st.Phase == lifecycle.PhaseStarting && allSlotsContainerCreated(st) {
		for i := len(st.Containers) - 1; i >= 0; i-- {
			if !st.Containers[i].TaskCreated {
				return lifecycle.Action{Kind: lifecycle.ActionStartTask, ContainerIndex: i}
			}
		}
	}
	if hooks.deleteTaskForwardOrder && isTeardownOrBackoff && !anySlotRunning(st) {
		for i, c := range st.Containers {
			if c.TaskCreated {
				return lifecycle.Action{Kind: lifecycle.ActionDeleteTask, ContainerIndex: i}
			}
		}
	}
	if hooks.deleteContainerForwardOrder && isTeardownOrBackoff && !anySlotRunning(st) && !anySlotTaskCreated(st) {
		for i, c := range st.Containers {
			if c.ContainerCreated {
				return lifecycle.Action{Kind: lifecycle.ActionDeleteContainer, ContainerIndex: i}
			}
		}
	}
	if hooks.delCNIForwardOrder && isTeardown && !anySlotRunning(st) && !anySlotTaskCreated(st) && !anySlotContainerCreated(st) && st.CNIAdded > 0 {
		return lifecycle.Action{Kind: lifecycle.ActionDelCNI, CNIIndex: 0}
	}
	if hooks.killBeforeGraceElapsed && isTeardownOrBackoff {
		if idx, ok := highestRunningContainerIndex(st); ok && st.Containers[idx].StopSent && !st.Containers[idx].KillSent {
			return lifecycle.Action{Kind: lifecycle.ActionKillTask, ContainerIndex: idx}
		}
	}
	if hooks.deleteTaskRetryNoWait && isTeardownOrBackoff && !anySlotRunning(st) {
		if idx, ok := highestTaskCreatedContainerIndex(st); ok && st.Containers[idx].TaskDeleteAttempts > 0 {
			return lifecycle.Action{Kind: lifecycle.ActionDeleteTask, ContainerIndex: idx}
		}
	}
	return lifecycle.NextStep(sp, st, nowMs)
}

func applyNodeEventWithHooks(sp lifecycle.Spec, st lifecycle.State, ev lifecycle.Event, hooks nodeHooks) lifecycle.State {
	prev := st
	validIdx := ev.ContainerIndex >= 0 && ev.ContainerIndex < len(st.Containers)
	isTeardown := st.Phase == lifecycle.PhaseStopping || st.Phase == lifecycle.PhaseRollingBack
	isTeardownOrBackoff := isTeardown || st.Phase == lifecycle.PhaseBackoff

	if hooks.stoppedAcceptsStart && st.Phase == lifecycle.PhaseStopped && ev.Kind == lifecycle.EvStartRequested {
		st.DesiredRunning = true
		st.Phase = lifecycle.PhaseStarting
		return st
	}
	if hooks.stopInStartingEmptyEntersStopping && st.Phase == lifecycle.PhaseStarting && ev.Kind == lifecycle.EvStopRequested && st.ResourcesEmpty() {
		st.DesiredRunning = false
		st.Phase = lifecycle.PhaseStopping
		return st
	}
	if hooks.stopInBackoffJumpsToStopped && st.Phase == lifecycle.PhaseBackoff && ev.Kind == lifecycle.EvStopRequested {
		st.DesiredRunning = false
		st.Phase = lifecycle.PhaseStopped
		return st
	}
	if hooks.cniAddFailNoCountAttempt && ev.Kind == lifecycle.EvCNIAddFailed {
		next := lifecycle.ApplyEvent(sp, st, ev)
		if next.Phase == lifecycle.PhaseRollingBack && st.Phase == lifecycle.PhaseStarting {
			next.CNIAdded = st.CNIAdded
		}
		return next
	}
	if hooks.startTaskOutOfOrder && ev.Kind == lifecycle.EvTaskStarted &&
		st.Phase == lifecycle.PhaseStarting && allSlotsContainerCreated(st) && validIdx &&
		!st.Containers[ev.ContainerIndex].TaskCreated && !st.Containers[ev.ContainerIndex].TaskRunning {
		slots := slices.Clone(st.Containers)
		slots[ev.ContainerIndex].TaskCreated = true
		slots[ev.ContainerIndex].TaskRunning = true
		slots[ev.ContainerIndex].HasExited = false
		slots[ev.ContainerIndex].LastExitCode = 0
		st.Containers = slots
		allCreated := true
		for _, c := range slots {
			if !c.TaskCreated {
				allCreated = false
				break
			}
		}
		if allCreated {
			if st.RestartCount > 0 {
				st.BackoffAttempt++
			}
			st.StartedAtMs = ev.NowMs
			st.ExitRecordedForCycle = false
			st.Phase = lifecycle.PhaseRunning
		}
		return st
	}
	if hooks.deleteTaskWhileRunning && ev.Kind == lifecycle.EvTaskDeleted && validIdx &&
		st.Containers[ev.ContainerIndex].TaskRunning && st.Containers[ev.ContainerIndex].TaskCreated {
		slots := slices.Clone(st.Containers)
		slots[ev.ContainerIndex].TaskCreated = false
		slots[ev.ContainerIndex].StopSent = false
		slots[ev.ContainerIndex].KillSent = false
		st.Containers = slots
		return st
	}
	if hooks.deleteTaskForwardOrder && ev.Kind == lifecycle.EvTaskDeleted && isTeardownOrBackoff &&
		!anySlotRunning(st) && validIdx && st.Containers[ev.ContainerIndex].TaskCreated {
		slots := slices.Clone(st.Containers)
		slots[ev.ContainerIndex].TaskCreated = false
		slots[ev.ContainerIndex].StopSent = false
		slots[ev.ContainerIndex].KillSent = false
		st.Containers = slots
		if !ev.OK {
			st.CleanupErrors++
		}
		return st
	}
	if hooks.deleteContainerWhileTaskCreated && ev.Kind == lifecycle.EvContainerDeleted && validIdx &&
		anySlotTaskCreated(st) && st.Containers[ev.ContainerIndex].ContainerCreated {
		slots := slices.Clone(st.Containers)
		slots[ev.ContainerIndex].ContainerCreated = false
		st.Containers = slots
		return st
	}
	if hooks.deleteContainerForwardOrder && ev.Kind == lifecycle.EvContainerDeleted && isTeardownOrBackoff &&
		!anySlotRunning(st) && !anySlotTaskCreated(st) && validIdx && st.Containers[ev.ContainerIndex].ContainerCreated {
		slots := slices.Clone(st.Containers)
		slots[ev.ContainerIndex].ContainerCreated = false
		if isTeardown {
			slots[ev.ContainerIndex].ImageReady = false
		}
		st.Containers = slots
		if !ev.OK {
			st.CleanupErrors++
		}
		return st
	}
	if hooks.removeNetnsBeforeCNIClean && ev.Kind == lifecycle.EvNetnsRemoved &&
		st.NetnsCreated && st.CNIAdded > 0 && !anySlotNonEmpty(st) {
		st.NetnsCreated = false
		st.Phase = lifecycle.PhaseStopped
		return st
	}
	if hooks.removeNetnsBeforeContainerClean && ev.Kind == lifecycle.EvNetnsRemoved &&
		st.NetnsCreated && anySlotNonEmpty(st) {
		st.NetnsCreated = false
		st.Phase = lifecycle.PhaseStopped
		return st
	}
	if hooks.killBeforeGraceElapsed && ev.Kind == lifecycle.EvKillSent && isTeardownOrBackoff && validIdx {
		if idx, ok := highestRunningContainerIndex(st); ok && idx == ev.ContainerIndex &&
			st.Containers[idx].StopSent && !st.Containers[idx].KillSent {
			slots := slices.Clone(st.Containers)
			slots[idx].KillSent = true
			st.Containers = slots
			return st
		}
	}
	if hooks.containerCreateBeforeBackoffWait && ev.Kind == lifecycle.EvContainerCreated &&
		st.Phase == lifecycle.PhaseBackoff && ev.ContainerIndex == 0 && len(st.Containers) > 0 &&
		st.NetnsCreated && st.CNIAdded == sp.CNICount && allSlotsImageReady(st) &&
		!anySlotContainerCreated(st) && !anySlotTaskCreated(st) && !anySlotRunning(st) {
		slots := slices.Clone(st.Containers)
		for i := range slots {
			slots[i].HasExited = false
			slots[i].LastExitCode = 0
		}
		slots[0].ContainerCreated = true
		st.Containers = slots
		st.Phase = lifecycle.PhaseStarting
		return st
	}
	if ev.Kind == lifecycle.EvTaskExited && st.Phase == lifecycle.PhaseRunning && validIdx && st.Containers[ev.ContainerIndex].TaskRunning {
		if hooks.restartNeverRestarts && sp.RestartPolicy == lifecycle.RestartNever {
			alt := sp
			alt.RestartPolicy = lifecycle.RestartAlways
			return lifecycle.ApplyEvent(alt, st, ev)
		}
		if hooks.restartOnFailureRestartsOnZero && sp.RestartPolicy == lifecycle.RestartOnFailure && ev.ExitCode == 0 {
			alt := sp
			alt.RestartPolicy = lifecycle.RestartAlways
			return lifecycle.ApplyEvent(alt, st, ev)
		}
		if hooks.restartAlwaysStopsOnZero && sp.RestartPolicy == lifecycle.RestartAlways && ev.ExitCode == 0 {
			alt := sp
			alt.RestartPolicy = lifecycle.RestartOnFailure
			return lifecycle.ApplyEvent(alt, st, ev)
		}
		if hooks.backoffNoResetAfterHealthy {
			alt := sp
			alt.BackoffResetMs = math.MaxInt64
			return lifecycle.ApplyEvent(alt, st, ev)
		}
	}

	if hooks.taskStartFailedIgnoresLeak && ev.Kind == lifecycle.EvTaskStartFailed && ev.TaskCreated {
		ev.TaskCreated = false
	}

	next := lifecycle.ApplyEvent(sp, st, ev)
	if hooks.deleteTaskFailClearsCreated && ev.Kind == lifecycle.EvTaskDeleted && !ev.OK &&
		validIdx && prev.Containers[ev.ContainerIndex].TaskCreated && next.Containers[ev.ContainerIndex].TaskCreated &&
		next.CleanupErrors > prev.CleanupErrors {
		slots := slices.Clone(next.Containers)
		slots[ev.ContainerIndex].TaskCreated = false
		slots[ev.ContainerIndex].StopSent = false
		slots[ev.ContainerIndex].KillSent = false
		slots[ev.ContainerIndex].TaskDeleteAttempts = 0
		slots[ev.ContainerIndex].TaskDeleteRetryAtMs = 0
		next.Containers = slots
		next.Phase = prev.Phase
	}
	if hooks.deleteTaskExhaustGoesStopped && ev.Kind == lifecycle.EvTaskDeleted && !ev.OK &&
		prev.Phase != lifecycle.PhaseTeardownFailed && next.Phase == lifecycle.PhaseTeardownFailed {
		next.Phase = lifecycle.PhaseStopped
	}
	if hooks.backoffNoIncrementOnRestart && ev.Kind == lifecycle.EvTaskStarted && next.Phase == lifecycle.PhaseRunning && prev.Phase == lifecycle.PhaseStarting {
		next.BackoffAttempt = prev.BackoffAttempt
	}
	if hooks.ignoreCleanupErrorCount && next.CleanupErrors > prev.CleanupErrors {
		next.CleanupErrors = prev.CleanupErrors
	}
	if hooks.containerDeleteKeepsImageTeardown && ev.Kind == lifecycle.EvContainerDeleted &&
		isTeardown && validIdx && prev.Containers[ev.ContainerIndex].ContainerCreated &&
		!next.Containers[ev.ContainerIndex].ContainerCreated {
		slots := slices.Clone(next.Containers)
		slots[ev.ContainerIndex].ImageReady = true
		next.Containers = slots
	}
	return next
}

func decodeUint32(raw json.RawMessage) (uint32, error) {
	var n uint32
	if err := decodeStrictJSON(raw, &n); err != nil {
		return 0, err
	}
	return n, nil
}

func decodeNodeAction(raw json.RawMessage) (nodeActionWire, error) {
	obj, err := decodeObject(raw, "kind", "cni_index", "container_index", "wait_until_ms")
	if err != nil {
		return nodeActionWire{}, err
	}
	kind, err := decodeString(obj["kind"])
	if err != nil {
		return nodeActionWire{}, fmt.Errorf("kind: %w", err)
	}
	if !slices.Contains(nodeActionKinds, kind) {
		return nodeActionWire{}, fmt.Errorf("unknown action kind %q", kind)
	}
	cniIdx, err := decodeNonNegInt(obj["cni_index"])
	if err != nil {
		return nodeActionWire{}, fmt.Errorf("cni_index: %w", err)
	}
	containerIdx, err := decodeNonNegInt(obj["container_index"])
	if err != nil {
		return nodeActionWire{}, fmt.Errorf("container_index: %w", err)
	}
	waitUntil, err := decodeNonNegInt64(obj["wait_until_ms"])
	if err != nil {
		return nodeActionWire{}, fmt.Errorf("wait_until_ms: %w", err)
	}
	return nodeActionWire{
		Kind:           kind,
		CNIIndex:       cniIdx,
		ContainerIndex: containerIdx,
		WaitUntilMs:    waitUntil,
	}, nil
}

func decodeNodeContainerSlot(raw json.RawMessage) (nodeContainerSlotWire, error) {
	obj, err := decodeObject(raw,
		"image_ready", "container_created", "task_created", "task_running",
		"stop_sent", "kill_sent", "has_exited", "last_exit_code", "stop_sent_at_ms",
		"task_delete_attempts", "task_delete_retry_at_ms",
	)
	if err != nil {
		return nodeContainerSlotWire{}, err
	}
	imageReady, err := decodeBool(obj["image_ready"])
	if err != nil {
		return nodeContainerSlotWire{}, fmt.Errorf("image_ready: %w", err)
	}
	containerCreated, err := decodeBool(obj["container_created"])
	if err != nil {
		return nodeContainerSlotWire{}, fmt.Errorf("container_created: %w", err)
	}
	taskCreated, err := decodeBool(obj["task_created"])
	if err != nil {
		return nodeContainerSlotWire{}, fmt.Errorf("task_created: %w", err)
	}
	taskRunning, err := decodeBool(obj["task_running"])
	if err != nil {
		return nodeContainerSlotWire{}, fmt.Errorf("task_running: %w", err)
	}
	stopSent, err := decodeBool(obj["stop_sent"])
	if err != nil {
		return nodeContainerSlotWire{}, fmt.Errorf("stop_sent: %w", err)
	}
	killSent, err := decodeBool(obj["kill_sent"])
	if err != nil {
		return nodeContainerSlotWire{}, fmt.Errorf("kill_sent: %w", err)
	}
	hasExited, err := decodeBool(obj["has_exited"])
	if err != nil {
		return nodeContainerSlotWire{}, fmt.Errorf("has_exited: %w", err)
	}
	lastExitCode, err := decodeUint32(obj["last_exit_code"])
	if err != nil {
		return nodeContainerSlotWire{}, fmt.Errorf("last_exit_code: %w", err)
	}
	stopSentAt, err := decodeNonNegInt64(obj["stop_sent_at_ms"])
	if err != nil {
		return nodeContainerSlotWire{}, fmt.Errorf("stop_sent_at_ms: %w", err)
	}
	taskDeleteAttempts, err := decodeNonNegInt(obj["task_delete_attempts"])
	if err != nil {
		return nodeContainerSlotWire{}, fmt.Errorf("task_delete_attempts: %w", err)
	}
	taskDeleteRetryAt, err := decodeNonNegInt64(obj["task_delete_retry_at_ms"])
	if err != nil {
		return nodeContainerSlotWire{}, fmt.Errorf("task_delete_retry_at_ms: %w", err)
	}
	return nodeContainerSlotWire{
		ImageReady:          imageReady,
		ContainerCreated:    containerCreated,
		TaskCreated:         taskCreated,
		TaskRunning:         taskRunning,
		StopSent:            stopSent,
		KillSent:            killSent,
		HasExited:           hasExited,
		LastExitCode:        lastExitCode,
		StopSentAtMs:        stopSentAt,
		TaskDeleteAttempts:  taskDeleteAttempts,
		TaskDeleteRetryAtMs: taskDeleteRetryAt,
	}, nil
}

func decodeNodeState(raw json.RawMessage) (nodeStateWire, error) {
	obj, err := decodeObject(raw,
		"phase", "desired_running", "netns_created", "cni_added", "containers",
		"failed", "cleanup_errors", "restart_count", "backoff_attempt",
		"has_exited", "last_exit_code", "exit_recorded_for_cycle",
		"started_at_ms", "next_start_at_ms",
	)
	if err != nil {
		return nodeStateWire{}, err
	}
	phase, err := decodeString(obj["phase"])
	if err != nil {
		return nodeStateWire{}, fmt.Errorf("phase: %w", err)
	}
	if !slices.Contains(nodePhases, phase) {
		return nodeStateWire{}, fmt.Errorf("unknown phase %q", phase)
	}
	desired, err := decodeBool(obj["desired_running"])
	if err != nil {
		return nodeStateWire{}, fmt.Errorf("desired_running: %w", err)
	}
	netns, err := decodeBool(obj["netns_created"])
	if err != nil {
		return nodeStateWire{}, fmt.Errorf("netns_created: %w", err)
	}
	cniAdded, err := decodeNonNegInt(obj["cni_added"])
	if err != nil {
		return nodeStateWire{}, fmt.Errorf("cni_added: %w", err)
	}
	var rawSlots []json.RawMessage
	if err := decodeStrictJSON(obj["containers"], &rawSlots); err != nil {
		return nodeStateWire{}, fmt.Errorf("containers: %w", err)
	}
	slots := make([]nodeContainerSlotWire, len(rawSlots))
	for i, rs := range rawSlots {
		slot, err := decodeNodeContainerSlot(rs)
		if err != nil {
			return nodeStateWire{}, fmt.Errorf("containers[%d]: %w", i, err)
		}
		slots[i] = slot
	}
	failed, err := decodeBool(obj["failed"])
	if err != nil {
		return nodeStateWire{}, fmt.Errorf("failed: %w", err)
	}
	cleanupErrors, err := decodeNonNegInt(obj["cleanup_errors"])
	if err != nil {
		return nodeStateWire{}, fmt.Errorf("cleanup_errors: %w", err)
	}
	restartCount, err := decodeNonNegInt(obj["restart_count"])
	if err != nil {
		return nodeStateWire{}, fmt.Errorf("restart_count: %w", err)
	}
	backoffAttempt, err := decodeNonNegInt(obj["backoff_attempt"])
	if err != nil {
		return nodeStateWire{}, fmt.Errorf("backoff_attempt: %w", err)
	}
	hasExited, err := decodeBool(obj["has_exited"])
	if err != nil {
		return nodeStateWire{}, fmt.Errorf("has_exited: %w", err)
	}
	lastExitCode, err := decodeUint32(obj["last_exit_code"])
	if err != nil {
		return nodeStateWire{}, fmt.Errorf("last_exit_code: %w", err)
	}
	exitRecorded, err := decodeBool(obj["exit_recorded_for_cycle"])
	if err != nil {
		return nodeStateWire{}, fmt.Errorf("exit_recorded_for_cycle: %w", err)
	}
	startedAt, err := decodeNonNegInt64(obj["started_at_ms"])
	if err != nil {
		return nodeStateWire{}, fmt.Errorf("started_at_ms: %w", err)
	}
	nextStartAt, err := decodeNonNegInt64(obj["next_start_at_ms"])
	if err != nil {
		return nodeStateWire{}, fmt.Errorf("next_start_at_ms: %w", err)
	}
	return nodeStateWire{
		Phase:                phase,
		DesiredRunning:       desired,
		NetnsCreated:         netns,
		CNIAdded:             cniAdded,
		Containers:           slots,
		Failed:               failed,
		CleanupErrors:        cleanupErrors,
		RestartCount:         restartCount,
		BackoffAttempt:       backoffAttempt,
		HasExited:            hasExited,
		LastExitCode:         lastExitCode,
		ExitRecordedForCycle: exitRecorded,
		StartedAtMs:          startedAt,
		NextStartAtMs:        nextStartAt,
	}, nil
}

func decodeNodeStep(raw json.RawMessage) (nodeStep, error) {
	obj, err := decodeObject(raw, "action", "state", "well_formed", "backoff_ms")
	if err != nil {
		return nodeStep{}, err
	}
	act, err := decodeNodeAction(obj["action"])
	if err != nil {
		return nodeStep{}, fmt.Errorf("action: %w", err)
	}
	st, err := decodeNodeState(obj["state"])
	if err != nil {
		return nodeStep{}, fmt.Errorf("state: %w", err)
	}
	wf, err := decodeBool(obj["well_formed"])
	if err != nil {
		return nodeStep{}, fmt.Errorf("well_formed: %w", err)
	}
	backoff, err := decodeNonNegInt64(obj["backoff_ms"])
	if err != nil {
		return nodeStep{}, fmt.Errorf("backoff_ms: %w", err)
	}
	return nodeStep{
		Action:     act,
		State:      st,
		WellFormed: wf,
		BackoffMs:  backoff,
	}, nil
}

func decodeNodeResult(line []byte) (nodeResult, error) {
	trimmed := bytes.TrimSpace(line)
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var rawTop json.RawMessage
	if err := dec.Decode(&rawTop); err != nil {
		return nodeResult{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nodeResult{}, fmt.Errorf("unexpected trailing data in result line: %v", err)
	}
	top, err := decodeObject(rawTop, "id", "steps")
	if err != nil {
		return nodeResult{}, err
	}
	id, err := decodeNonNegInt(top["id"])
	if err != nil {
		return nodeResult{}, fmt.Errorf("id: %w", err)
	}
	var rawSteps []json.RawMessage
	if err := decodeStrictJSON(top["steps"], &rawSteps); err != nil {
		return nodeResult{}, fmt.Errorf("steps: %w", err)
	}
	steps := make([]nodeStep, len(rawSteps))
	for i, rs := range rawSteps {
		s, err := decodeNodeStep(rs)
		if err != nil {
			return nodeResult{}, fmt.Errorf("steps[%d]: %w", i, err)
		}
		steps[i] = s
	}
	return nodeResult{ID: id, Steps: steps}, nil
}

func compareNodeState(step int, w, g nodeStateWire) string {
	switch {
	case w.Phase != g.Phase:
		return fmt.Sprintf("step %d state.phase: lean=%q go=%q", step, w.Phase, g.Phase)
	case w.DesiredRunning != g.DesiredRunning:
		return fmt.Sprintf("step %d state.desired_running: lean=%v go=%v", step, w.DesiredRunning, g.DesiredRunning)
	case w.NetnsCreated != g.NetnsCreated:
		return fmt.Sprintf("step %d state.netns_created: lean=%v go=%v", step, w.NetnsCreated, g.NetnsCreated)
	case w.CNIAdded != g.CNIAdded:
		return fmt.Sprintf("step %d state.cni_added: lean=%d go=%d", step, w.CNIAdded, g.CNIAdded)
	case len(w.Containers) != len(g.Containers):
		return fmt.Sprintf("step %d state.containers len: lean=%d go=%d", step, len(w.Containers), len(g.Containers))
	}
	for k := range w.Containers {
		wc, gc := w.Containers[k], g.Containers[k]
		switch {
		case wc.ImageReady != gc.ImageReady:
			return fmt.Sprintf("step %d state.containers[%d].image_ready: lean=%v go=%v", step, k, wc.ImageReady, gc.ImageReady)
		case wc.ContainerCreated != gc.ContainerCreated:
			return fmt.Sprintf("step %d state.containers[%d].container_created: lean=%v go=%v", step, k, wc.ContainerCreated, gc.ContainerCreated)
		case wc.TaskCreated != gc.TaskCreated:
			return fmt.Sprintf("step %d state.containers[%d].task_created: lean=%v go=%v", step, k, wc.TaskCreated, gc.TaskCreated)
		case wc.TaskRunning != gc.TaskRunning:
			return fmt.Sprintf("step %d state.containers[%d].task_running: lean=%v go=%v", step, k, wc.TaskRunning, gc.TaskRunning)
		case wc.StopSent != gc.StopSent:
			return fmt.Sprintf("step %d state.containers[%d].stop_sent: lean=%v go=%v", step, k, wc.StopSent, gc.StopSent)
		case wc.KillSent != gc.KillSent:
			return fmt.Sprintf("step %d state.containers[%d].kill_sent: lean=%v go=%v", step, k, wc.KillSent, gc.KillSent)
		case wc.HasExited != gc.HasExited:
			return fmt.Sprintf("step %d state.containers[%d].has_exited: lean=%v go=%v", step, k, wc.HasExited, gc.HasExited)
		case wc.LastExitCode != gc.LastExitCode:
			return fmt.Sprintf("step %d state.containers[%d].last_exit_code: lean=%d go=%d", step, k, wc.LastExitCode, gc.LastExitCode)
		case wc.StopSentAtMs != gc.StopSentAtMs:
			return fmt.Sprintf("step %d state.containers[%d].stop_sent_at_ms: lean=%d go=%d", step, k, wc.StopSentAtMs, gc.StopSentAtMs)
		case wc.TaskDeleteAttempts != gc.TaskDeleteAttempts:
			return fmt.Sprintf("step %d state.containers[%d].task_delete_attempts: lean=%d go=%d", step, k, wc.TaskDeleteAttempts, gc.TaskDeleteAttempts)
		case wc.TaskDeleteRetryAtMs != gc.TaskDeleteRetryAtMs:
			return fmt.Sprintf("step %d state.containers[%d].task_delete_retry_at_ms: lean=%d go=%d", step, k, wc.TaskDeleteRetryAtMs, gc.TaskDeleteRetryAtMs)
		}
	}
	switch {
	case w.Failed != g.Failed:
		return fmt.Sprintf("step %d state.failed: lean=%v go=%v", step, w.Failed, g.Failed)
	case w.CleanupErrors != g.CleanupErrors:
		return fmt.Sprintf("step %d state.cleanup_errors: lean=%d go=%d", step, w.CleanupErrors, g.CleanupErrors)
	case w.RestartCount != g.RestartCount:
		return fmt.Sprintf("step %d state.restart_count: lean=%d go=%d", step, w.RestartCount, g.RestartCount)
	case w.BackoffAttempt != g.BackoffAttempt:
		return fmt.Sprintf("step %d state.backoff_attempt: lean=%d go=%d", step, w.BackoffAttempt, g.BackoffAttempt)
	case w.HasExited != g.HasExited:
		return fmt.Sprintf("step %d state.has_exited: lean=%v go=%v", step, w.HasExited, g.HasExited)
	case w.LastExitCode != g.LastExitCode:
		return fmt.Sprintf("step %d state.last_exit_code: lean=%d go=%d", step, w.LastExitCode, g.LastExitCode)
	case w.ExitRecordedForCycle != g.ExitRecordedForCycle:
		return fmt.Sprintf("step %d state.exit_recorded_for_cycle: lean=%v go=%v", step, w.ExitRecordedForCycle, g.ExitRecordedForCycle)
	case w.StartedAtMs != g.StartedAtMs:
		return fmt.Sprintf("step %d state.started_at_ms: lean=%d go=%d", step, w.StartedAtMs, g.StartedAtMs)
	case w.NextStartAtMs != g.NextStartAtMs:
		return fmt.Sprintf("step %d state.next_start_at_ms: lean=%d go=%d", step, w.NextStartAtMs, g.NextStartAtMs)
	}
	return ""
}

func compareNodeResult(want, got nodeResult) string {
	if want.ID != got.ID {
		return fmt.Sprintf("id mismatch: lean=%d go=%d", want.ID, got.ID)
	}
	if len(want.Steps) != len(got.Steps) {
		return fmt.Sprintf("steps len mismatch: lean=%d go=%d", len(want.Steps), len(got.Steps))
	}
	for i := range want.Steps {
		w, g := want.Steps[i], got.Steps[i]
		switch {
		case w.Action.Kind != g.Action.Kind:
			return fmt.Sprintf("step %d action.kind: lean=%q go=%q", i, w.Action.Kind, g.Action.Kind)
		case w.Action.CNIIndex != g.Action.CNIIndex:
			return fmt.Sprintf("step %d action.cni_index: lean=%d go=%d", i, w.Action.CNIIndex, g.Action.CNIIndex)
		case w.Action.ContainerIndex != g.Action.ContainerIndex:
			return fmt.Sprintf("step %d action.container_index: lean=%d go=%d", i, w.Action.ContainerIndex, g.Action.ContainerIndex)
		case w.Action.WaitUntilMs != g.Action.WaitUntilMs:
			return fmt.Sprintf("step %d action.wait_until_ms: lean=%d go=%d", i, w.Action.WaitUntilMs, g.Action.WaitUntilMs)
		case w.WellFormed != g.WellFormed:
			return fmt.Sprintf("step %d well_formed: lean=%v go=%v", i, w.WellFormed, g.WellFormed)
		case w.BackoffMs != g.BackoffMs:
			return fmt.Sprintf("step %d backoff_ms: lean=%d go=%d", i, w.BackoffMs, g.BackoffMs)
		}
		if diff := compareNodeState(i, w.State, g.State); diff != "" {
			return diff
		}
	}
	return ""
}

func cloneNodeResult(r nodeResult) nodeResult {
	steps := make([]nodeStep, len(r.Steps))
	for i, s := range r.Steps {
		s.State.Containers = slices.Clone(s.State.Containers)
		steps[i] = s
	}
	return nodeResult{
		ID:    r.ID,
		Steps: steps,
	}
}

func leanNodeResults(t *testing.T, cases []nodeCase) ([][]byte, [][]byte, []nodeResult) {
	t.Helper()
	encoded := encodeNodeCases(t, cases)
	lines, err := RunModel("node", encoded)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != len(cases) {
		t.Fatalf("RunModel returned %d lines, want %d", len(lines), len(cases))
	}
	results := make([]nodeResult, len(lines))
	for i, line := range lines {
		res, err := decodeNodeResult(line)
		if err != nil {
			t.Fatalf("id=%d decode error: %v\ncase: %s\nlean: %s", cases[i].ID, err, encoded[i], line)
		}
		results[i] = res
	}
	return encoded, lines, results
}

func TestNodeMatchesLeanModel(t *testing.T) {
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	cases := generateNodeCases(cfg.Seed, cfg.Cases)
	encoded, leanLines, leanResults := leanNodeResults(t, cases)

	repro := fmt.Sprintf("NAYUTAR_DRT_SEED=%d NAYUTAR_DRT_CASES=%d go test -tags drt -run '^TestNodeMatchesLeanModel$' ./core/drt/...", cfg.Seed, cfg.Cases)
	totalSteps := 0
	for i, tc := range cases {
		goRes, err := runNodeCase(tc, nodeHooks{})
		if err != nil {
			t.Fatalf("seed=%d id=%d go error: %v\ncase: %s\nlean: %s\nreproduce: %s",
				cfg.Seed, tc.ID, err, encoded[i], leanLines[i], repro)
		}
		if diff := compareNodeResult(leanResults[i], goRes); diff != "" {
			t.Fatalf("seed=%d id=%d mismatch (%s)\ncase: %s\nlean: %s\nreproduce: %s",
				cfg.Seed, tc.ID, diff, encoded[i], leanLines[i], repro)
		}
		for j, s := range goRes.Steps {
			if !s.WellFormed {
				t.Fatalf("seed=%d id=%d step=%d violated WellFormed\ncase: %s\nreproduce: %s",
					cfg.Seed, tc.ID, j, encoded[i], repro)
			}
		}
		totalSteps += len(goRes.Steps)
	}
	t.Logf("compared %d cases (%d steps, seed=%d)", len(cases), totalSteps, cfg.Seed)
}

func hasAnyCleanExitedSlot(s nodeStateWire) bool {
	for _, c := range s.Containers {
		if !c.TaskRunning && c.HasExited && c.LastExitCode == 0 {
			return true
		}
	}
	return false
}

func hasAnyRunningSlot(s nodeStateWire) bool {
	for _, c := range s.Containers {
		if c.TaskRunning {
			return true
		}
	}
	return false
}

func TestNodeCasesReachEveryOutcome(t *testing.T) {
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	cases := generateNodeCases(cfg.Seed, cfg.Cases)
	_, _, results := leanNodeResults(t, cases)
	assertNodeCasesReachEveryOutcome(t, cfg, cases, results)
}

func assertNodeCasesReachEveryOutcome(t *testing.T, cfg Config, cases []nodeCase, results []nodeResult) {
	t.Helper()

	seen := map[string]int{}
	for i, tc := range cases {
		res := results[i]
		seen["policy/"+tc.Spec.RestartPolicy]++
		seen[fmt.Sprintf("containers/%d", tc.Spec.ContainerCount)]++
		prev := toNodeStateWire(lifecycle.InitState(tc.Spec.ContainerCount))
		for j, op := range tc.Ops {
			s := res.Steps[j]
			seen["phase/"+s.State.Phase]++
			if s.State.Failed {
				seen["state/failed"]++
			}
			if s.State.CleanupErrors > 0 {
				seen["state/cleanup_errors>0"]++
			}
			if s.State.RestartCount > 1 {
				seen["state/restart_count>1"]++
			}
			if s.State.BackoffAttempt > 1 {
				seen["state/backoff_attempt>1"]++
			}
			if s.State.Phase == "stopped" && nodeStateResourcesEmpty(s.State) {
				seen["state/stopped_clean"]++
			}
			switch op.Op {
			case "next_step":
				seen["action/"+s.Action.Kind]++
				if s.Action.Kind == "wait" {
					if s.Action.WaitUntilMs == 0 {
						seen["action/wait_indefinite"]++
					} else {
						seen["action/wait_deadline"]++
						if (prev.Phase == "stopping" || prev.Phase == "rolling_back" || prev.Phase == "backoff") &&
							!hasAnyRunningSlot(prev) {
							for _, c := range prev.Containers {
								if c.TaskCreated && c.TaskDeleteAttempts > 0 && op.NowMs < c.TaskDeleteRetryAtMs {
									seen["delete_task/wait_before_retry"]++
									break
								}
							}
						}
					}
				}
				if s.Action.Kind == "del_cni" && s.Action.CNIIndex > 0 {
					seen["action/del_cni_nonzero"]++
				}
				if s.Action.ContainerIndex > 0 {
					seen["action/"+s.Action.Kind+"_nonzero"]++
				}
			case "event":
				seen["event/"+op.Kind]++
				inBounds := op.ContainerIndex >= 0 && op.ContainerIndex < len(prev.Containers)
				unchanged := compareNodeState(j, prev, s.State) == ""

				if !inBounds && unchanged {
					seen["reject/out_of_bounds_container_index"]++
				}
				if unchanged && prev.Phase == "starting" &&
					(op.Kind == "image_ready" || op.Kind == "container_created" || op.Kind == "task_started") &&
					inBounds && op.ContainerIndex > 0 {
					seen["reject/out_of_order_container_start"]++
				}
				if unchanged && (prev.Phase == "stopping" || prev.Phase == "rolling_back" || prev.Phase == "backoff") &&
					(op.Kind == "task_deleted" || op.Kind == "container_deleted") &&
					inBounds {
					seen["reject/out_of_order_teardown_index"]++
				}
				if op.Kind == "image_failed" && op.ContainerIndex > 0 && prev.Phase == "starting" && s.State.Phase == "rolling_back" {
					seen["rollback/image_nonzero_idx"]++
				}
				if op.Kind == "container_create_failed" && op.ContainerIndex > 0 && prev.Phase == "starting" && s.State.Phase == "rolling_back" {
					seen["rollback/container_nonzero_idx"]++
				}
				if op.Kind == "task_start_failed" && op.ContainerIndex > 0 && prev.Phase == "starting" && s.State.Phase == "rolling_back" {
					seen["rollback/task_nonzero_idx"]++
				}
				if op.Kind == "task_exited" && prev.Phase == "starting" && s.State.Phase == "rolling_back" {
					seen["rollback/starting_early_exit"]++
				}
				if op.Kind == "task_exited" && prev.BackoffAttempt > 0 && s.State.BackoffAttempt == 0 {
					seen["backoff/reset_after_healthy"]++
				}
				if op.Kind == "task_exited" && prev.Phase == "running" && op.ExitCode == 0 &&
					len(s.State.Containers) > 1 && s.State.Phase == "running" {
					seen["multi/clean_exit_stays_running"]++
				}
				if op.Kind == "task_exited" && prev.Phase == "running" && op.ExitCode == 0 &&
					len(prev.Containers) > 1 && hasAnyCleanExitedSlot(prev) &&
					s.State.Phase == "stopping" && s.State.HasExited && s.State.LastExitCode == 0 {
					seen["multi/all_clean_exit_completes"]++
				}
				if op.Kind == "task_exited" && prev.Phase == "running" && op.ExitCode != 0 &&
					tc.Spec.RestartPolicy == "onFailure" && hasAnyCleanExitedSlot(prev) &&
					s.State.Phase == "backoff" && s.State.RestartCount == prev.RestartCount+1 {
					seen["multi/clean_exit_then_fail_restart"]++
				}
				if op.Kind == "task_exited" && prev.Phase == "running" && op.ExitCode != 0 &&
					tc.Spec.RestartPolicy == "never" && hasAnyCleanExitedSlot(prev) &&
					s.State.Phase == "stopping" && s.State.LastExitCode == op.ExitCode {
					seen["multi/clean_exit_then_fail_stop"]++
				}
				if op.Kind == "stop_requested" && prev.Phase == "running" &&
					hasAnyCleanExitedSlot(prev) && hasAnyRunningSlot(prev) && s.State.Phase == "stopping" {
					seen["multi/stop_after_clean_exit"]++
				}
				if op.Kind == "task_exited" && prev.Phase == "backoff" && inBounds && prev.Containers[op.ContainerIndex].TaskRunning &&
					prev.BackoffAttempt > 0 && op.NowMs >= prev.StartedAtMs+tc.Spec.BackoffResetMs &&
					s.State.BackoffAttempt == prev.BackoffAttempt {
					seen["multi/late_exit_backoff_no_reset"]++
				}
				if op.Kind == "task_exited" && (prev.Phase == "stopping" || prev.Phase == "rolling_back" || prev.Phase == "backoff") &&
					inBounds && prev.Containers[op.ContainerIndex].TaskRunning &&
					prev.ExitRecordedForCycle && op.ExitCode != prev.LastExitCode &&
					s.State.LastExitCode == prev.LastExitCode &&
					s.State.Containers[op.ContainerIndex].LastExitCode == op.ExitCode {
					seen["multi/exit_code_preserved_after_recorded"]++
				}
				if op.Kind == "kill_sent" && inBounds &&
					prev.Containers[op.ContainerIndex].StopSent &&
					!prev.Containers[op.ContainerIndex].KillSent &&
					!s.State.Containers[op.ContainerIndex].KillSent {
					seen["kill/rejected_before_grace"]++
				}
				if op.Kind == "kill_sent" && inBounds &&
					!prev.Containers[op.ContainerIndex].KillSent &&
					s.State.Containers[op.ContainerIndex].KillSent {
					seen["kill/accepted_after_grace"]++
				}
				if op.Kind == "stop_requested" && prev.Phase == "backoff" && s.State.Phase == "stopping" {
					seen["stop/during_backoff"]++
				}
				if op.Kind == "stop_requested" && prev.Phase == "starting" && s.State.Phase == "stopped" {
					seen["stop/starting_empty"]++
				}
				if op.Kind == "start_requested" && prev.Phase == "stopped" && s.State.Phase == "stopped" {
					seen["stopped/ignored_start"]++
				}
				if op.Kind == "task_deleted" && !op.OK && inBounds &&
					s.State.CleanupErrors == prev.CleanupErrors+1 &&
					s.State.Containers[op.ContainerIndex].TaskCreated &&
					s.State.Containers[op.ContainerIndex].TaskDeleteAttempts == prev.Containers[op.ContainerIndex].TaskDeleteAttempts+1 &&
					s.State.Phase == prev.Phase {
					seen["delete_task/retry_retained"]++
				}
				if op.Kind == "task_deleted" && !op.OK && prev.Phase != "teardown_failed" && s.State.Phase == "teardown_failed" {
					seen["delete_task/exhausted_teardown_failed"]++
					if prev.Phase == "backoff" {
						seen["delete_task/exhausted_from_backoff"]++
					}
				}
				if op.Kind == "task_start_failed" && op.TaskCreated && inBounds &&
					prev.Phase == "starting" && s.State.Phase == "rolling_back" &&
					s.State.Containers[op.ContainerIndex].TaskCreated {
					seen["rollback/task_start_leak"]++
				}
				if op.Kind == "container_deleted" && prev.Phase == "teardown_failed" && unchanged {
					seen["teardown_failed/ignored_container_delete"]++
				}
			case "backoff":
				if op.BaseMs == 0 {
					seen["backoff/zero_base"]++
				}
				if op.MaxMs == 0 {
					seen["backoff/zero_max"]++
				}
				if op.BaseMs > op.MaxMs && op.MaxMs > 0 {
					seen["backoff/max_lt_base"]++
				}
				if op.BaseMs > 0 && op.MaxMs > 0 && s.BackoffMs == op.MaxMs {
					seen["backoff/saturated"]++
				}
			}
			prev = s.State
		}
	}

	required := []string{
		"policy/never",
		"policy/onFailure",
		"policy/always",
		"containers/1",
		"containers/2",
		"containers/3",
		"containers/4",
		"state/failed",
		"state/cleanup_errors>0",
		"state/restart_count>1",
		"state/backoff_attempt>1",
		"state/stopped_clean",
		"action/wait_indefinite",
		"action/wait_deadline",
		"action/del_cni_nonzero",
		"action/ensure_image_nonzero",
		"action/create_container_nonzero",
		"action/start_task_nonzero",
		"action/term_task_nonzero",
		"action/delete_task_nonzero",
		"action/delete_container_nonzero",
		"rollback/image_nonzero_idx",
		"rollback/container_nonzero_idx",
		"rollback/task_nonzero_idx",
		"rollback/starting_early_exit",
		"multi/clean_exit_stays_running",
		"multi/all_clean_exit_completes",
		"multi/clean_exit_then_fail_restart",
		"multi/clean_exit_then_fail_stop",
		"multi/stop_after_clean_exit",
		"multi/late_exit_backoff_no_reset",
		"multi/exit_code_preserved_after_recorded",
		"reject/out_of_order_container_start",
		"reject/out_of_order_teardown_index",
		"reject/out_of_bounds_container_index",
		"backoff/reset_after_healthy",
		"kill/rejected_before_grace",
		"kill/accepted_after_grace",
		"stop/during_backoff",
		"stop/starting_empty",
		"stopped/ignored_start",
		"delete_task/retry_retained",
		"delete_task/wait_before_retry",
		"delete_task/exhausted_teardown_failed",
		"delete_task/exhausted_from_backoff",
		"rollback/task_start_leak",
		"teardown_failed/ignored_container_delete",
		"backoff/zero_base",
		"backoff/zero_max",
		"backoff/max_lt_base",
		"backoff/saturated",
	}
	for _, p := range nodePhases {
		required = append(required, "phase/"+p)
	}
	for _, a := range nodeActionKinds {
		required = append(required, "action/"+a)
	}
	for _, k := range nodeEventKinds {
		required = append(required, "event/"+k.String())
	}

	for _, item := range required {
		if seen[item] == 0 {
			t.Errorf("no case reached coverage item %q (seed=%d, cases=%d)", item, cfg.Seed, cfg.Cases)
		}
	}
}

func TestNodeComparisonDetectsEveryFieldMutation(t *testing.T) {
	cases := generateNodeCases(1, 120)
	_, leanLines, results := leanNodeResults(t, cases)

	applied := map[string]int{}
	assertDetects := func(kind string, orig nodeResult, mutate func(r *nodeResult)) {
		t.Helper()
		mut := cloneNodeResult(orig)
		mutate(&mut)
		applied[kind]++
		if compareNodeResult(orig, mut) == "" {
			t.Fatalf("mutation %q on case %d was not detected", kind, orig.ID)
		}
	}

	for _, orig := range results {
		assertDetects("id+1", orig, func(r *nodeResult) { r.ID++ })
		if n := len(orig.Steps); n > 0 {
			assertDetects("drop-last-step", orig, func(r *nodeResult) { r.Steps = r.Steps[:n-1] })
			assertDetects("append-dup-step", orig, func(r *nodeResult) { r.Steps = append(r.Steps, r.Steps[n-1]) })
		}
		for j := range orig.Steps {
			assertDetects("action-kind", orig, func(r *nodeResult) {
				if r.Steps[j].Action.Kind == "none" {
					r.Steps[j].Action.Kind = "wait"
				} else {
					r.Steps[j].Action.Kind = "none"
				}
			})
			assertDetects("action-cni_index+1", orig, func(r *nodeResult) { r.Steps[j].Action.CNIIndex++ })
			assertDetects("action-container_index+1", orig, func(r *nodeResult) { r.Steps[j].Action.ContainerIndex++ })
			assertDetects("action-wait_until_ms+1", orig, func(r *nodeResult) { r.Steps[j].Action.WaitUntilMs++ })
			assertDetects("well_formed", orig, func(r *nodeResult) { r.Steps[j].WellFormed = !r.Steps[j].WellFormed })
			assertDetects("backoff_ms+1", orig, func(r *nodeResult) { r.Steps[j].BackoffMs++ })
			assertDetects("state-phase", orig, func(r *nodeResult) {
				if r.Steps[j].State.Phase == "stopped" {
					r.Steps[j].State.Phase = "init"
				} else {
					r.Steps[j].State.Phase = "stopped"
				}
			})
			assertDetects("state-desired_running", orig, func(r *nodeResult) { r.Steps[j].State.DesiredRunning = !r.Steps[j].State.DesiredRunning })
			assertDetects("state-netns_created", orig, func(r *nodeResult) { r.Steps[j].State.NetnsCreated = !r.Steps[j].State.NetnsCreated })
			assertDetects("state-cni_added+1", orig, func(r *nodeResult) { r.Steps[j].State.CNIAdded++ })
			if cn := len(orig.Steps[j].State.Containers); cn > 0 {
				assertDetects("state-containers-drop", orig, func(r *nodeResult) {
					r.Steps[j].State.Containers = r.Steps[j].State.Containers[:cn-1]
				})
				assertDetects("state-containers-append", orig, func(r *nodeResult) {
					r.Steps[j].State.Containers = append(r.Steps[j].State.Containers, r.Steps[j].State.Containers[cn-1])
				})
				k := cn - 1
				assertDetects("slot-image_ready", orig, func(r *nodeResult) {
					r.Steps[j].State.Containers[k].ImageReady = !r.Steps[j].State.Containers[k].ImageReady
				})
				assertDetects("slot-container_created", orig, func(r *nodeResult) {
					r.Steps[j].State.Containers[k].ContainerCreated = !r.Steps[j].State.Containers[k].ContainerCreated
				})
				assertDetects("slot-task_created", orig, func(r *nodeResult) {
					r.Steps[j].State.Containers[k].TaskCreated = !r.Steps[j].State.Containers[k].TaskCreated
				})
				assertDetects("slot-task_running", orig, func(r *nodeResult) {
					r.Steps[j].State.Containers[k].TaskRunning = !r.Steps[j].State.Containers[k].TaskRunning
				})
				assertDetects("slot-stop_sent", orig, func(r *nodeResult) {
					r.Steps[j].State.Containers[k].StopSent = !r.Steps[j].State.Containers[k].StopSent
				})
				assertDetects("slot-kill_sent", orig, func(r *nodeResult) {
					r.Steps[j].State.Containers[k].KillSent = !r.Steps[j].State.Containers[k].KillSent
				})
				assertDetects("slot-has_exited", orig, func(r *nodeResult) {
					r.Steps[j].State.Containers[k].HasExited = !r.Steps[j].State.Containers[k].HasExited
				})
				assertDetects("slot-last_exit_code+1", orig, func(r *nodeResult) {
					r.Steps[j].State.Containers[k].LastExitCode++
				})
				assertDetects("slot-stop_sent_at_ms+1", orig, func(r *nodeResult) {
					r.Steps[j].State.Containers[k].StopSentAtMs++
				})
				assertDetects("slot-task_delete_attempts+1", orig, func(r *nodeResult) {
					r.Steps[j].State.Containers[k].TaskDeleteAttempts++
				})
				assertDetects("slot-task_delete_retry_at_ms+1", orig, func(r *nodeResult) {
					r.Steps[j].State.Containers[k].TaskDeleteRetryAtMs++
				})
			}
			assertDetects("state-failed", orig, func(r *nodeResult) { r.Steps[j].State.Failed = !r.Steps[j].State.Failed })
			assertDetects("state-cleanup_errors+1", orig, func(r *nodeResult) { r.Steps[j].State.CleanupErrors++ })
			assertDetects("state-restart_count+1", orig, func(r *nodeResult) { r.Steps[j].State.RestartCount++ })
			assertDetects("state-backoff_attempt+1", orig, func(r *nodeResult) { r.Steps[j].State.BackoffAttempt++ })
			assertDetects("state-has_exited", orig, func(r *nodeResult) { r.Steps[j].State.HasExited = !r.Steps[j].State.HasExited })
			assertDetects("state-last_exit_code+1", orig, func(r *nodeResult) { r.Steps[j].State.LastExitCode++ })
			assertDetects("state-exit_recorded_for_cycle", orig, func(r *nodeResult) {
				r.Steps[j].State.ExitRecordedForCycle = !r.Steps[j].State.ExitRecordedForCycle
			})
			assertDetects("state-started_at_ms+1", orig, func(r *nodeResult) { r.Steps[j].State.StartedAtMs++ })
			assertDetects("state-next_start_at_ms+1", orig, func(r *nodeResult) { r.Steps[j].State.NextStartAtMs++ })
		}
	}

	for _, kind := range []string{
		"id+1", "drop-last-step", "append-dup-step",
		"action-kind", "action-cni_index+1", "action-container_index+1", "action-wait_until_ms+1",
		"well_formed", "backoff_ms+1",
		"state-phase", "state-desired_running", "state-netns_created", "state-cni_added+1",
		"state-containers-drop", "state-containers-append",
		"slot-image_ready", "slot-container_created", "slot-task_created", "slot-task_running",
		"slot-stop_sent", "slot-kill_sent", "slot-has_exited", "slot-last_exit_code+1", "slot-stop_sent_at_ms+1",
		"slot-task_delete_attempts+1", "slot-task_delete_retry_at_ms+1",
		"state-failed", "state-cleanup_errors+1", "state-restart_count+1", "state-backoff_attempt+1",
		"state-has_exited", "state-last_exit_code+1", "state-exit_recorded_for_cycle",
		"state-started_at_ms+1", "state-next_start_at_ms+1",
	} {
		if applied[kind] == 0 {
			t.Errorf("mutation %q was never applicable across %d cases", kind, len(cases))
		}
	}

	var raw map[string]any
	if err := json.Unmarshal(leanLines[0], &raw); err != nil {
		t.Fatal(err)
	}
	raw["extra"] = 1
	withTopExtra, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}

	const validSlot = `{"image_ready":false,"container_created":false,"task_created":false,"task_running":false,"stop_sent":false,"kill_sent":false,"has_exited":false,"last_exit_code":0,"stop_sent_at_ms":0,"task_delete_attempts":0,"task_delete_retry_at_ms":0}`
	const validState = `{"phase":"init","desired_running":false,"netns_created":false,"cni_added":0,"containers":[` + validSlot + `],"failed":false,"cleanup_errors":0,"restart_count":0,"backoff_attempt":0,"has_exited":false,"last_exit_code":0,"exit_recorded_for_cycle":false,"started_at_ms":0,"next_start_at_ms":0}`
	const validAct = `{"kind":"none","cni_index":0,"container_index":0,"wait_until_ms":0}`

	invalidLines := []struct {
		name string
		line string
	}{
		{"unknown top-level field", string(withTopExtra)},
		{"missing id", `{"steps":[]}`},
		{"missing steps", `{"id":0}`},
		{"null steps", `{"id":0,"steps":null}`},
		{"negative id", `{"id":-1,"steps":[]}`},
		{"trailing object", `{"id":0,"steps":[]}{"id":1,"steps":[]}`},
		{"unknown action kind", `{"id":0,"steps":[{"action":{"kind":"explode","cni_index":0,"container_index":0,"wait_until_ms":0},"state":` + validState + `,"well_formed":true,"backoff_ms":0}]}`},
		{"negative cni_index", `{"id":0,"steps":[{"action":{"kind":"add_cni","cni_index":-1,"container_index":0,"wait_until_ms":0},"state":` + validState + `,"well_formed":true,"backoff_ms":0}]}`},
		{"negative container_index", `{"id":0,"steps":[{"action":{"kind":"start_task","cni_index":0,"container_index":-1,"wait_until_ms":0},"state":` + validState + `,"well_formed":true,"backoff_ms":0}]}`},
		{"missing container_index", `{"id":0,"steps":[{"action":{"kind":"none","cni_index":0,"wait_until_ms":0},"state":` + validState + `,"well_formed":true,"backoff_ms":0}]}`},
		{"unknown phase", `{"id":0,"steps":[{"action":` + validAct + `,"state":{"phase":"bogus","desired_running":false,"netns_created":false,"cni_added":0,"containers":[` + validSlot + `],"failed":false,"cleanup_errors":0,"restart_count":0,"backoff_attempt":0,"has_exited":false,"last_exit_code":0,"exit_recorded_for_cycle":false,"started_at_ms":0,"next_start_at_ms":0},"well_formed":true,"backoff_ms":0}]}`},
		{"missing backoff_ms", `{"id":0,"steps":[{"action":` + validAct + `,"state":` + validState + `,"well_formed":true}]}`},
		{"negative backoff_ms", `{"id":0,"steps":[{"action":` + validAct + `,"state":` + validState + `,"well_formed":true,"backoff_ms":-1}]}`},
		{"null well_formed", `{"id":0,"steps":[{"action":` + validAct + `,"state":` + validState + `,"well_formed":null,"backoff_ms":0}]}`},
		{"negative cni_added", `{"id":0,"steps":[{"action":` + validAct + `,"state":{"phase":"init","desired_running":false,"netns_created":false,"cni_added":-1,"containers":[` + validSlot + `],"failed":false,"cleanup_errors":0,"restart_count":0,"backoff_attempt":0,"has_exited":false,"last_exit_code":0,"exit_recorded_for_cycle":false,"started_at_ms":0,"next_start_at_ms":0},"well_formed":true,"backoff_ms":0}]}`},
		{"null containers", `{"id":0,"steps":[{"action":` + validAct + `,"state":{"phase":"init","desired_running":false,"netns_created":false,"cni_added":0,"containers":null,"failed":false,"cleanup_errors":0,"restart_count":0,"backoff_attempt":0,"has_exited":false,"last_exit_code":0,"exit_recorded_for_cycle":false,"started_at_ms":0,"next_start_at_ms":0},"well_formed":true,"backoff_ms":0}]}`},
		{"negative slot stop_sent_at_ms", `{"id":0,"steps":[{"action":` + validAct + `,"state":{"phase":"init","desired_running":false,"netns_created":false,"cni_added":0,"containers":[{"image_ready":false,"container_created":false,"task_created":false,"task_running":false,"stop_sent":false,"kill_sent":false,"has_exited":false,"last_exit_code":0,"stop_sent_at_ms":-1,"task_delete_attempts":0,"task_delete_retry_at_ms":0}],"failed":false,"cleanup_errors":0,"restart_count":0,"backoff_attempt":0,"has_exited":false,"last_exit_code":0,"exit_recorded_for_cycle":false,"started_at_ms":0,"next_start_at_ms":0},"well_formed":true,"backoff_ms":0}]}`},
		{"negative slot task_delete_attempts", `{"id":0,"steps":[{"action":` + validAct + `,"state":{"phase":"init","desired_running":false,"netns_created":false,"cni_added":0,"containers":[{"image_ready":false,"container_created":false,"task_created":false,"task_running":false,"stop_sent":false,"kill_sent":false,"has_exited":false,"last_exit_code":0,"stop_sent_at_ms":0,"task_delete_attempts":-1,"task_delete_retry_at_ms":0}],"failed":false,"cleanup_errors":0,"restart_count":0,"backoff_attempt":0,"has_exited":false,"last_exit_code":0,"exit_recorded_for_cycle":false,"started_at_ms":0,"next_start_at_ms":0},"well_formed":true,"backoff_ms":0}]}`},
		{"negative slot task_delete_retry_at_ms", `{"id":0,"steps":[{"action":` + validAct + `,"state":{"phase":"init","desired_running":false,"netns_created":false,"cni_added":0,"containers":[{"image_ready":false,"container_created":false,"task_created":false,"task_running":false,"stop_sent":false,"kill_sent":false,"has_exited":false,"last_exit_code":0,"stop_sent_at_ms":0,"task_delete_attempts":0,"task_delete_retry_at_ms":-1}],"failed":false,"cleanup_errors":0,"restart_count":0,"backoff_attempt":0,"has_exited":false,"last_exit_code":0,"exit_recorded_for_cycle":false,"started_at_ms":0,"next_start_at_ms":0},"well_formed":true,"backoff_ms":0}]}`},
		{"missing slot task_delete_attempts", `{"id":0,"steps":[{"action":` + validAct + `,"state":{"phase":"init","desired_running":false,"netns_created":false,"cni_added":0,"containers":[{"image_ready":false,"container_created":false,"task_created":false,"task_running":false,"stop_sent":false,"kill_sent":false,"has_exited":false,"last_exit_code":0,"stop_sent_at_ms":0,"task_delete_retry_at_ms":0}],"failed":false,"cleanup_errors":0,"restart_count":0,"backoff_attempt":0,"has_exited":false,"last_exit_code":0,"exit_recorded_for_cycle":false,"started_at_ms":0,"next_start_at_ms":0},"well_formed":true,"backoff_ms":0}]}`},
		{"extra slot field", `{"id":0,"steps":[{"action":` + validAct + `,"state":{"phase":"init","desired_running":false,"netns_created":false,"cni_added":0,"containers":[{"image_ready":false,"container_created":false,"task_created":false,"task_running":false,"stop_sent":false,"kill_sent":false,"has_exited":false,"last_exit_code":0,"stop_sent_at_ms":0,"task_delete_attempts":0,"task_delete_retry_at_ms":0,"extra":1}],"failed":false,"cleanup_errors":0,"restart_count":0,"backoff_attempt":0,"has_exited":false,"last_exit_code":0,"exit_recorded_for_cycle":false,"started_at_ms":0,"next_start_at_ms":0},"well_formed":true,"backoff_ms":0}]}`},
		{"missing exit_recorded_for_cycle", `{"id":0,"steps":[{"action":` + validAct + `,"state":{"phase":"init","desired_running":false,"netns_created":false,"cni_added":0,"containers":[` + validSlot + `],"failed":false,"cleanup_errors":0,"restart_count":0,"backoff_attempt":0,"has_exited":false,"last_exit_code":0,"started_at_ms":0,"next_start_at_ms":0},"well_formed":true,"backoff_ms":0}]}`},
		{"extra state field", `{"id":0,"steps":[{"action":` + validAct + `,"state":{"phase":"init","desired_running":false,"netns_created":false,"cni_added":0,"containers":[` + validSlot + `],"failed":false,"cleanup_errors":0,"restart_count":0,"backoff_attempt":0,"has_exited":false,"last_exit_code":0,"exit_recorded_for_cycle":false,"started_at_ms":0,"next_start_at_ms":0,"extra":1},"well_formed":true,"backoff_ms":0}]}`},
	}
	for _, tc := range invalidLines {
		if _, err := decodeNodeResult([]byte(tc.line)); err == nil {
			t.Errorf("decodeNodeResult accepted %s: %s", tc.name, tc.line)
		}
	}

	validLine := `{"id":5,"steps":[{"action":{"kind":"delete_container","cni_index":0,"container_index":1,"wait_until_ms":0},"state":{"phase":"rolling_back","desired_running":false,"netns_created":true,"cni_added":2,"containers":[{"image_ready":true,"container_created":true,"task_created":false,"task_running":false,"stop_sent":false,"kill_sent":false,"has_exited":true,"last_exit_code":137,"stop_sent_at_ms":200,"task_delete_attempts":2,"task_delete_retry_at_ms":450},{"image_ready":true,"container_created":true,"task_created":false,"task_running":false,"stop_sent":false,"kill_sent":false,"has_exited":false,"last_exit_code":0,"stop_sent_at_ms":0,"task_delete_attempts":0,"task_delete_retry_at_ms":0}],"failed":true,"cleanup_errors":1,"restart_count":2,"backoff_attempt":1,"has_exited":true,"last_exit_code":137,"exit_recorded_for_cycle":true,"started_at_ms":100,"next_start_at_ms":300},"well_formed":true,"backoff_ms":2000}]}`
	got, err := decodeNodeResult([]byte(validLine))
	if err != nil {
		t.Fatalf("decodeNodeResult(valid): %v", err)
	}
	want := nodeResult{
		ID: 5,
		Steps: []nodeStep{{
			Action: nodeActionWire{Kind: "delete_container", CNIIndex: 0, ContainerIndex: 1, WaitUntilMs: 0},
			State: nodeStateWire{
				Phase:          "rolling_back",
				DesiredRunning: false,
				NetnsCreated:   true,
				CNIAdded:       2,
				Containers: []nodeContainerSlotWire{
					{ImageReady: true, ContainerCreated: true, HasExited: true, LastExitCode: 137, StopSentAtMs: 200, TaskDeleteAttempts: 2, TaskDeleteRetryAtMs: 450},
					{ImageReady: true, ContainerCreated: true},
				},
				Failed:               true,
				CleanupErrors:        1,
				RestartCount:         2,
				BackoffAttempt:       1,
				HasExited:            true,
				LastExitCode:         137,
				ExitRecordedForCycle: true,
				StartedAtMs:          100,
				NextStartAtMs:        300,
			},
			WellFormed: true,
			BackoffMs:  2000,
		}},
	}
	if diff := compareNodeResult(want, got); diff != "" {
		t.Fatalf("decodeNodeResult(valid) differs from expected: %s", diff)
	}
}

var nodeBrokenVariants = []struct {
	name  string
	hooks nodeHooks
}{
	{"CNI add failure does not count attempted plugin", nodeHooks{cniAddFailNoCountAttempt: true}},
	{"CNI DEL runs forward from index 0", nodeHooks{delCNIForwardOrder: true}},
	{"container deleted while task still created", nodeHooks{deleteContainerWhileTaskCreated: true}},
	{"task deleted while still running", nodeHooks{deleteTaskWhileRunning: true}},
	{"netns removed while CNI still added", nodeHooks{removeNetnsBeforeCNIClean: true}},
	{"netns removed while container resources still held", nodeHooks{removeNetnsBeforeContainerClean: true}},
	{"container deleted in forward order", nodeHooks{deleteContainerForwardOrder: true}},
	{"task deleted in forward order", nodeHooks{deleteTaskForwardOrder: true}},
	{"task started out of order", nodeHooks{startTaskOutOfOrder: true}},
	{"SIGKILL escalates before grace period", nodeHooks{killBeforeGraceElapsed: true}},
	{"RestartNever restarts on non-zero exit", nodeHooks{restartNeverRestarts: true}},
	{"RestartOnFailure restarts on exit 0", nodeHooks{restartOnFailureRestartsOnZero: true}},
	{"RestartAlways stops on exit 0", nodeHooks{restartAlwaysStopsOnZero: true}},
	{"backoff omits max cap", nodeHooks{backoffNoCap: true}},
	{"backoff does not reset after healthy run", nodeHooks{backoffNoResetAfterHealthy: true}},
	{"backoff attempt does not increment on restart", nodeHooks{backoffNoIncrementOnRestart: true}},
	{"stop during backoff jumps straight to stopped", nodeHooks{stopInBackoffJumpsToStopped: true}},
	{"container created before backoff deadline", nodeHooks{containerCreateBeforeBackoffWait: true}},
	{"stopped accepts start_requested", nodeHooks{stoppedAcceptsStart: true}},
	{"cleanup errors not counted", nodeHooks{ignoreCleanupErrorCount: true}},
	{"container delete keeps image_ready during teardown", nodeHooks{containerDeleteKeepsImageTeardown: true}},
	{"stop in empty starting enters stopping", nodeHooks{stopInStartingEmptyEntersStopping: true}},
	{"task delete failure clears task_created", nodeHooks{deleteTaskFailClearsCreated: true}},
	{"task delete retry skips backoff wait", nodeHooks{deleteTaskRetryNoWait: true}},
	{"task delete exhaustion transitions to stopped", nodeHooks{deleteTaskExhaustGoesStopped: true}},
	{"task start failure ignores leaked task_created", nodeHooks{taskStartFailedIgnoresLeak: true}},
}

func TestNodeDRTCatchesBrokenImplementations(t *testing.T) {
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	cases := generateNodeCases(cfg.Seed, cfg.Cases)
	_, _, leanResults := leanNodeResults(t, cases)

	for _, v := range nodeBrokenVariants {
		t.Run(v.name, func(t *testing.T) {
			mismatches := 0
			for i, tc := range cases {
				goRes, err := runNodeCase(tc, v.hooks)
				if err != nil {
					t.Fatalf("id=%d: broken implementation failed instead of answering wrongly: %v", tc.ID, err)
				}
				if compareNodeResult(leanResults[i], goRes) != "" {
					mismatches++
				}
			}
			if mismatches == 0 {
				t.Fatalf("broken implementation %q had 0 mismatches against the Lean model", v.name)
			}
			t.Logf("%d of %d cases differ", mismatches, len(cases))
		})
	}
}

func TestGenerateNodeCasesIsDeterministic(t *testing.T) {
	a := bytes.Join(encodeNodeCases(t, generateNodeCases(1, 100)), []byte("\n"))
	b := bytes.Join(encodeNodeCases(t, generateNodeCases(1, 100)), []byte("\n"))
	c := bytes.Join(encodeNodeCases(t, generateNodeCases(2, 100)), []byte("\n"))

	if !bytes.Equal(a, b) {
		t.Fatal("same seed produced different encoded cases")
	}
	if bytes.Equal(a, c) {
		t.Fatal("different seeds produced identical encoded cases")
	}
}

func TestNodeGeneratorCoverageAndHooksOffline(t *testing.T) {
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	cases := generateNodeCases(cfg.Seed, cfg.Cases)
	base := make([]nodeResult, len(cases))
	for i, tc := range cases {
		res, err := runNodeCase(tc, nodeHooks{})
		if err != nil {
			t.Fatalf("id=%d: %v", tc.ID, err)
		}
		for j, step := range res.Steps {
			if !step.WellFormed {
				t.Fatalf("id=%d step=%d: well_formed=false in phase %q", tc.ID, j, step.State.Phase)
			}
		}
		base[i] = res
	}
	assertNodeCasesReachEveryOutcome(t, cfg, cases, base)

	for _, v := range nodeBrokenVariants {
		mismatches := 0
		for i, tc := range cases {
			got, err := runNodeCase(tc, v.hooks)
			if err != nil {
				t.Fatalf("variant %q id=%d: %v", v.name, tc.ID, err)
			}
			if compareNodeResult(base[i], got) != "" {
				mismatches++
			}
		}
		if mismatches == 0 {
			t.Errorf("broken variant %q had 0 mismatches against Go reference", v.name)
		}
	}
}

func TestNodeModelRejectsMalformedCase(t *testing.T) {
	valid := `{"id":0,"spec":{"restart_policy":"never","stop_grace_ms":1000,"backoff_base_ms":100,"backoff_max_ms":1000,"backoff_reset_ms":5000,"cni_count":2,"container_count":1,"delete_task_max_retries":0,"delete_task_backoff_base_ms":0,"delete_task_backoff_max_ms":0},"ops":[{"op":"next_step","now_ms":0}]}`
	const prefix = `{"id":1,"spec":{"restart_policy":"never","stop_grace_ms":1000,"backoff_base_ms":100,"backoff_max_ms":1000,"backoff_reset_ms":5000,"cni_count":2,"container_count":1,"delete_task_max_retries":0,"delete_task_backoff_base_ms":0,"delete_task_backoff_max_ms":0},"ops":[`
	for _, badOp := range []string{
		`{"op":"explode"}`,
		`{"op":"event","kind":"bogus","now_ms":0,"cni_index":0,"container_index":0,"exit_code":0,"ok":false,"task_created":false}`,
		`{"op":"event","kind":"start_requested","now_ms":-1,"cni_index":0,"container_index":0,"exit_code":0,"ok":false,"task_created":false}`,
		`{"op":"event","kind":"start_requested","now_ms":0,"cni_index":0,"container_index":-1,"exit_code":0,"ok":false,"task_created":false}`,
		`{"op":"event","kind":"start_requested","now_ms":0,"cni_index":0,"exit_code":0,"ok":false,"task_created":false}`,
		`{"op":"event","kind":"start_requested","now_ms":0,"cni_index":0,"container_index":0,"exit_code":0,"ok":false}`,
		`{"op":"event","kind":"task_start_failed","now_ms":0,"cni_index":0,"container_index":0,"exit_code":0,"ok":false,"task_created":1}`,
		`{"op":"next_step","now_ms":-5}`,
		`{"op":"backoff","base_ms":100,"max_ms":1000,"attempt":"bad"}`,
	} {
		bad := prefix + badOp + `]}`
		cases := [][]byte{[]byte(valid), []byte(bad)}
		_, err := RunModel("node", cases)
		if err == nil {
			t.Errorf("RunModel accepted malformed case %s", bad)
			continue
		}
		if !bytes.Contains([]byte(err.Error()), []byte("line 2")) {
			t.Errorf("error %q does not name line 2 for %s", err.Error(), bad)
		}
	}

	for _, badSpec := range []struct {
		name string
		line string
	}{
		{"missing container_count", `{"id":1,"spec":{"restart_policy":"never","stop_grace_ms":1000,"backoff_base_ms":100,"backoff_max_ms":1000,"backoff_reset_ms":5000,"cni_count":2,"delete_task_max_retries":0,"delete_task_backoff_base_ms":0,"delete_task_backoff_max_ms":0},"ops":[]}`},
		{"missing delete_task_max_retries", `{"id":1,"spec":{"restart_policy":"never","stop_grace_ms":1000,"backoff_base_ms":100,"backoff_max_ms":1000,"backoff_reset_ms":5000,"cni_count":2,"container_count":1,"delete_task_backoff_base_ms":0,"delete_task_backoff_max_ms":0},"ops":[]}`},
		{"negative delete_task_max_retries", `{"id":1,"spec":{"restart_policy":"never","stop_grace_ms":1000,"backoff_base_ms":100,"backoff_max_ms":1000,"backoff_reset_ms":5000,"cni_count":2,"container_count":1,"delete_task_max_retries":-1,"delete_task_backoff_base_ms":0,"delete_task_backoff_max_ms":0},"ops":[]}`},
		{"negative delete_task_backoff_base_ms", `{"id":1,"spec":{"restart_policy":"never","stop_grace_ms":1000,"backoff_base_ms":100,"backoff_max_ms":1000,"backoff_reset_ms":5000,"cni_count":2,"container_count":1,"delete_task_max_retries":0,"delete_task_backoff_base_ms":-1,"delete_task_backoff_max_ms":0},"ops":[]}`},
		{"negative delete_task_backoff_max_ms", `{"id":1,"spec":{"restart_policy":"never","stop_grace_ms":1000,"backoff_base_ms":100,"backoff_max_ms":1000,"backoff_reset_ms":5000,"cni_count":2,"container_count":1,"delete_task_max_retries":0,"delete_task_backoff_base_ms":0,"delete_task_backoff_max_ms":-1},"ops":[]}`},
	} {
		if _, err := RunModel("node", [][]byte{[]byte(valid), []byte(badSpec.line)}); err == nil {
			t.Errorf("RunModel accepted spec %s", badSpec.name)
		}
	}
}
