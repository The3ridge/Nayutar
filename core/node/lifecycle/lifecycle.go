// Package lifecycle implements the pure deterministic container unit lifecycle,
// strict LIFO setup/rollback/teardown state machine, and saturating integer backoff.
package lifecycle

import (
	"errors"
	"fmt"
	"slices"
)

// MaxContainers is the maximum number of peer containers in one unit.
const MaxContainers = 32

const (
	// DefaultDeleteTaskMaxRetries is the default retry cap after an initial DeleteTask failure (5 total attempts).
	DefaultDeleteTaskMaxRetries = 4
	// DefaultDeleteTaskBackoffBaseMs is the default initial backoff delay in milliseconds before retrying DeleteTask.
	DefaultDeleteTaskBackoffBaseMs = 100
	// DefaultDeleteTaskBackoffMaxMs is the default maximum backoff delay in milliseconds between DeleteTask retries.
	DefaultDeleteTaskBackoffMaxMs = 1600
)

// RestartPolicy controls whether a unit restarts after a task exits.
type RestartPolicy uint8

const (
	RestartNever RestartPolicy = iota
	RestartOnFailure
	RestartAlways
)

func (p RestartPolicy) String() string {
	switch p {
	case RestartNever:
		return "never"
	case RestartOnFailure:
		return "onFailure"
	case RestartAlways:
		return "always"
	default:
		return fmt.Sprintf("RestartPolicy(%d)", p)
	}
}

// ShouldRestart reports whether a task exiting with exitCode should restart under policy.
func ShouldRestart(policy RestartPolicy, exitCode uint32) bool {
	switch policy {
	case RestartAlways:
		return true
	case RestartOnFailure:
		return exitCode != 0
	default:
		return false
	}
}

// Spec holds immutable lifecycle parameters for one container unit in integer milliseconds.
// Zero values for DeleteTaskMaxRetries, DeleteTaskBackoffBaseMs, and DeleteTaskBackoffMaxMs
// use DefaultDeleteTaskMaxRetries, DefaultDeleteTaskBackoffBaseMs, and DefaultDeleteTaskBackoffMaxMs.
type Spec struct {
	RestartPolicy           RestartPolicy
	StopGraceMs             int64
	BackoffBaseMs           int64
	BackoffMaxMs            int64
	BackoffResetMs          int64
	CNICount                int
	ContainerCount          int
	DeleteTaskMaxRetries    int
	DeleteTaskBackoffBaseMs int64
	DeleteTaskBackoffMaxMs  int64
}

func (s Spec) effectiveDeleteTaskMaxRetries() int {
	if s.DeleteTaskMaxRetries == 0 {
		return DefaultDeleteTaskMaxRetries
	}
	return s.DeleteTaskMaxRetries
}

func (s Spec) effectiveDeleteTaskBackoffBaseMs() int64 {
	if s.DeleteTaskBackoffBaseMs == 0 {
		return DefaultDeleteTaskBackoffBaseMs
	}
	return s.DeleteTaskBackoffBaseMs
}

func (s Spec) effectiveDeleteTaskBackoffMaxMs() int64 {
	if s.DeleteTaskBackoffMaxMs == 0 {
		return DefaultDeleteTaskBackoffMaxMs
	}
	return s.DeleteTaskBackoffMaxMs
}

// Validate checks that s has valid non-negative integer millisecond bounds, container count, and restart policy.
func (s Spec) Validate() error {
	switch s.RestartPolicy {
	case RestartNever, RestartOnFailure, RestartAlways:
	default:
		return fmt.Errorf("lifecycle: unknown restart policy %d", s.RestartPolicy)
	}
	if s.StopGraceMs < 0 {
		return errors.New("lifecycle: stop grace ms must be >= 0")
	}
	if s.BackoffBaseMs < 1 {
		return errors.New("lifecycle: backoff base ms must be >= 1")
	}
	if s.BackoffMaxMs < s.BackoffBaseMs {
		return errors.New("lifecycle: backoff max ms must be >= backoff base ms")
	}
	if s.BackoffResetMs < 0 {
		return errors.New("lifecycle: backoff reset ms must be >= 0")
	}
	if s.CNICount < 0 {
		return errors.New("lifecycle: cni count must be >= 0")
	}
	if s.ContainerCount < 1 || s.ContainerCount > MaxContainers {
		return fmt.Errorf("lifecycle: container count must be in 1..%d", MaxContainers)
	}
	if s.DeleteTaskMaxRetries < 0 {
		return errors.New("lifecycle: delete task max retries must be >= 0")
	}
	if s.DeleteTaskBackoffBaseMs < 0 {
		return errors.New("lifecycle: delete task backoff base ms must be >= 0")
	}
	if s.DeleteTaskBackoffMaxMs < 0 {
		return errors.New("lifecycle: delete task backoff max ms must be >= 0")
	}
	if s.effectiveDeleteTaskBackoffMaxMs() < s.effectiveDeleteTaskBackoffBaseMs() {
		return errors.New("lifecycle: delete task backoff max ms must be >= delete task backoff base ms")
	}
	return nil
}

// BackoffMs computes min(maxMs, baseMs * 2^attempt) using overflow-safe integer arithmetic.
func BackoffMs(baseMs, maxMs int64, attempt int) int64 {
	if baseMs <= 0 || maxMs <= 0 {
		return 0
	}
	d := min(baseMs, maxMs)
	for range max(0, attempt) {
		if d >= maxMs {
			return maxMs
		}
		if d > maxMs/2 {
			return maxMs
		}
		d *= 2
	}
	return d
}

// Phase is the lifecycle phase of a unit.
type Phase uint8

const (
	PhaseInit Phase = iota
	PhaseStarting
	PhaseRunning
	PhaseBackoff
	PhaseRollingBack
	PhaseStopping
	PhaseStopped
	PhaseTeardownFailed
)

func (p Phase) String() string {
	switch p {
	case PhaseInit:
		return "init"
	case PhaseStarting:
		return "starting"
	case PhaseRunning:
		return "running"
	case PhaseBackoff:
		return "backoff"
	case PhaseRollingBack:
		return "rolling_back"
	case PhaseStopping:
		return "stopping"
	case PhaseStopped:
		return "stopped"
	case PhaseTeardownFailed:
		return "teardown_failed"
	default:
		return fmt.Sprintf("Phase(%d)", p)
	}
}

// ContainerSlot tracks the per-container resources and exit status for one peer container.
type ContainerSlot struct {
	ImageReady          bool
	ContainerCreated    bool
	TaskCreated         bool
	TaskRunning         bool
	StopSent            bool
	KillSent            bool
	HasExited           bool
	LastExitCode        uint32
	StopSentAtMs        int64
	TaskDeleteAttempts  int
	TaskDeleteRetryAtMs int64
}

// ResourcesEmpty reports whether no external resources are currently held by this slot.
func (c ContainerSlot) ResourcesEmpty() bool {
	return !c.ImageReady &&
		!c.ContainerCreated &&
		!c.TaskCreated &&
		!c.TaskRunning &&
		!c.StopSent &&
		!c.KillSent
}

// State is the complete pure state of one unit's lifecycle.
type State struct {
	Phase                Phase
	DesiredRunning       bool
	NetnsCreated         bool
	CNIAdded             int
	Containers           []ContainerSlot
	Failed               bool
	CleanupErrors        int
	RestartCount         int
	BackoffAttempt       int
	HasExited            bool
	LastExitCode         uint32
	ExitRecordedForCycle bool
	StartedAtMs          int64
	NextStartAtMs        int64
}

// InitState returns the initial idle state with containerCount empty container slots.
func InitState(containerCount int) State {
	if containerCount < 0 {
		containerCount = 0
	}
	return State{
		Phase:      PhaseInit,
		Containers: make([]ContainerSlot, containerCount),
	}
}

// ResourcesEmpty reports whether zero external resources are held by the unit or any slot.
func (s State) ResourcesEmpty() bool {
	if s.NetnsCreated || s.CNIAdded != 0 {
		return false
	}
	return allSlotsResourcesEmpty(s)
}

// AllCleanExited reports whether every container slot has stopped with exit code 0.
func (s State) AllCleanExited() bool {
	if len(s.Containers) == 0 {
		return false
	}
	for _, c := range s.Containers {
		if c.TaskRunning || !c.HasExited || c.LastExitCode != 0 {
			return false
		}
	}
	return true
}

// WellFormed checks the per-slot resource dependency hierarchy and phase invariants for st.
func WellFormed(spec Spec, st State) bool {
	if spec.ContainerCount < 1 || len(st.Containers) != spec.ContainerCount {
		return false
	}
	if st.CNIAdded < 0 || st.CNIAdded > spec.CNICount {
		return false
	}
	if st.CNIAdded > 0 && !st.NetnsCreated {
		return false
	}
	for _, c := range st.Containers {
		if c.KillSent && !c.StopSent {
			return false
		}
		if c.StopSent && !c.TaskCreated {
			return false
		}
		if c.TaskRunning && !c.TaskCreated {
			return false
		}
		if c.TaskCreated && !c.ContainerCreated {
			return false
		}
		if c.ContainerCreated && !c.ImageReady {
			return false
		}
		if c.ImageReady && (!st.NetnsCreated || st.CNIAdded != spec.CNICount) {
			return false
		}
	}
	switch st.Phase {
	case PhaseInit, PhaseStopped:
		return st.ResourcesEmpty() && !st.DesiredRunning
	case PhaseStarting:
		if !st.DesiredRunning || allTasksCreated(st) {
			return false
		}
		for _, c := range st.Containers {
			if c.StopSent || c.KillSent {
				return false
			}
			if c.TaskCreated && (!c.TaskRunning || c.HasExited) {
				return false
			}
		}
		return true
	case PhaseRunning:
		if !anyTaskRunning(st) {
			return false
		}
		for _, c := range st.Containers {
			if !c.TaskCreated {
				return false
			}
			if !c.TaskRunning && (!c.HasExited || c.LastExitCode != 0) {
				return false
			}
		}
		return true
	case PhaseBackoff:
		return st.DesiredRunning && allImagesReady(st)
	case PhaseStopping, PhaseRollingBack:
		return !st.DesiredRunning && st.NetnsCreated
	case PhaseTeardownFailed:
		return !st.DesiredRunning && st.Failed && st.NetnsCreated &&
			!anyTaskRunning(st) && anyTaskCreated(st)
	default:
		return false
	}
}

// ActionKind identifies the next external step the runner must perform.
type ActionKind uint8

const (
	ActionNone ActionKind = iota
	ActionWait
	ActionCreateNetns
	ActionAddCNI
	ActionEnsureImage
	ActionCreateContainer
	ActionStartTask
	ActionTermTask
	ActionKillTask
	ActionDeleteTask
	ActionDeleteContainer
	ActionDelCNI
	ActionRemoveNetns
)

func (k ActionKind) String() string {
	switch k {
	case ActionNone:
		return "none"
	case ActionWait:
		return "wait"
	case ActionCreateNetns:
		return "create_netns"
	case ActionAddCNI:
		return "add_cni"
	case ActionEnsureImage:
		return "ensure_image"
	case ActionCreateContainer:
		return "create_container"
	case ActionStartTask:
		return "start_task"
	case ActionTermTask:
		return "term_task"
	case ActionKillTask:
		return "kill_task"
	case ActionDeleteTask:
		return "delete_task"
	case ActionDeleteContainer:
		return "delete_container"
	case ActionDelCNI:
		return "del_cni"
	case ActionRemoveNetns:
		return "remove_netns"
	default:
		return fmt.Sprintf("ActionKind(%d)", k)
	}
}

// Action is the next step selected by NextStep.
type Action struct {
	Kind           ActionKind
	CNIIndex       int
	ContainerIndex int
	WaitUntilMs    int64
}

// NextStep returns the next external action required for st at monotonic timestamp nowMs.
func NextStep(spec Spec, st State, nowMs int64) Action {
	switch st.Phase {
	case PhaseInit, PhaseStopped, PhaseTeardownFailed:
		return Action{Kind: ActionNone}
	case PhaseRunning:
		return Action{Kind: ActionWait}
	case PhaseStarting:
		if !st.NetnsCreated {
			return Action{Kind: ActionCreateNetns}
		}
		if st.CNIAdded < spec.CNICount {
			return Action{Kind: ActionAddCNI, CNIIndex: st.CNIAdded}
		}
		for i, c := range st.Containers {
			if !c.ImageReady {
				return Action{Kind: ActionEnsureImage, ContainerIndex: i}
			}
		}
		for i, c := range st.Containers {
			if !c.ContainerCreated {
				return Action{Kind: ActionCreateContainer, ContainerIndex: i}
			}
		}
		for i, c := range st.Containers {
			if !c.TaskCreated {
				return Action{Kind: ActionStartTask, ContainerIndex: i}
			}
		}
		return Action{Kind: ActionWait}
	case PhaseBackoff:
		if idx, ok := highestRunningTask(st); ok {
			return stopTaskAction(spec, st.Containers[idx], idx, nowMs)
		}
		if idx, ok := highestCreatedTask(st); ok {
			return deleteTaskAction(st.Containers[idx], idx, nowMs)
		}
		if idx, ok := highestCreatedContainer(st); ok {
			return Action{Kind: ActionDeleteContainer, ContainerIndex: idx}
		}
		if len(st.Containers) == 0 {
			return Action{Kind: ActionNone}
		}
		if nowMs < st.NextStartAtMs {
			return Action{Kind: ActionWait, WaitUntilMs: st.NextStartAtMs}
		}
		return Action{Kind: ActionCreateContainer, ContainerIndex: 0}
	case PhaseStopping, PhaseRollingBack:
		if idx, ok := highestRunningTask(st); ok {
			return stopTaskAction(spec, st.Containers[idx], idx, nowMs)
		}
		if idx, ok := highestCreatedTask(st); ok {
			return deleteTaskAction(st.Containers[idx], idx, nowMs)
		}
		if idx, ok := highestCreatedContainer(st); ok {
			return Action{Kind: ActionDeleteContainer, ContainerIndex: idx}
		}
		if st.CNIAdded > 0 {
			return Action{Kind: ActionDelCNI, CNIIndex: st.CNIAdded - 1}
		}
		if st.NetnsCreated {
			return Action{Kind: ActionRemoveNetns}
		}
		return Action{Kind: ActionNone}
	default:
		return Action{Kind: ActionNone}
	}
}

func stopTaskAction(spec Spec, slot ContainerSlot, idx int, nowMs int64) Action {
	if !slot.StopSent {
		return Action{Kind: ActionTermTask, ContainerIndex: idx}
	}
	if !slot.KillSent {
		if graceElapsed(nowMs, slot.StopSentAtMs, spec.StopGraceMs) {
			return Action{Kind: ActionKillTask, ContainerIndex: idx}
		}
		return Action{Kind: ActionWait, WaitUntilMs: slot.StopSentAtMs + spec.StopGraceMs}
	}
	return Action{Kind: ActionWait}
}

func deleteTaskAction(slot ContainerSlot, idx int, nowMs int64) Action {
	if slot.TaskDeleteAttempts > 0 && nowMs < slot.TaskDeleteRetryAtMs {
		return Action{Kind: ActionWait, WaitUntilMs: slot.TaskDeleteRetryAtMs}
	}
	return Action{Kind: ActionDeleteTask, ContainerIndex: idx}
}

func graceElapsed(nowMs, sentAtMs, graceMs int64) bool {
	return nowMs >= sentAtMs && nowMs-sentAtMs >= graceMs
}

// EventKind identifies a discrete transition input to ApplyEvent.
type EventKind uint8

const (
	EvStartRequested EventKind = iota
	EvStopRequested
	EvNetnsCreated
	EvNetnsCreateFailed
	EvCNIAdded
	EvCNIAddFailed
	EvImageReady
	EvImageFailed
	EvContainerCreated
	EvContainerCreateFailed
	EvTaskStarted
	EvTaskStartFailed
	EvTermSent
	EvKillSent
	EvTaskExited
	EvTaskDeleted
	EvContainerDeleted
	EvCNIDeleted
	EvNetnsRemoved
)

func (k EventKind) String() string {
	switch k {
	case EvStartRequested:
		return "start_requested"
	case EvStopRequested:
		return "stop_requested"
	case EvNetnsCreated:
		return "netns_created"
	case EvNetnsCreateFailed:
		return "netns_create_failed"
	case EvCNIAdded:
		return "cni_added"
	case EvCNIAddFailed:
		return "cni_add_failed"
	case EvImageReady:
		return "image_ready"
	case EvImageFailed:
		return "image_failed"
	case EvContainerCreated:
		return "container_created"
	case EvContainerCreateFailed:
		return "container_create_failed"
	case EvTaskStarted:
		return "task_started"
	case EvTaskStartFailed:
		return "task_start_failed"
	case EvTermSent:
		return "term_sent"
	case EvKillSent:
		return "kill_sent"
	case EvTaskExited:
		return "task_exited"
	case EvTaskDeleted:
		return "task_deleted"
	case EvContainerDeleted:
		return "container_deleted"
	case EvCNIDeleted:
		return "cni_deleted"
	case EvNetnsRemoved:
		return "netns_removed"
	default:
		return fmt.Sprintf("EventKind(%d)", k)
	}
}

// Event is one discrete observation fed into ApplyEvent.
type Event struct {
	Kind           EventKind
	NowMs          int64
	CNIIndex       int
	ContainerIndex int
	ExitCode       uint32
	OK             bool
	TaskCreated    bool
}

// ApplyEvent advances st deterministically for ev under spec. Invalid or stale events are no-ops.
func ApplyEvent(spec Spec, st State, ev Event) State {
	if isTerminalPhase(st.Phase) {
		return st
	}
	switch ev.Kind {
	case EvStartRequested:
		if st.Phase != PhaseInit || spec.ContainerCount < 1 || len(st.Containers) != spec.ContainerCount {
			return st
		}
		st.DesiredRunning = true
		st.Phase = PhaseStarting
		return st

	case EvStopRequested:
		switch st.Phase {
		case PhaseInit:
			st.DesiredRunning = false
			st.Phase = PhaseStopped
			return st
		case PhaseStarting:
			st.DesiredRunning = false
			if st.ResourcesEmpty() {
				st.Phase = PhaseStopped
				return st
			}
			st.Containers = clearUncreatedImages(st.Containers)
			st.Phase = PhaseStopping
			return st
		case PhaseRunning:
			st.DesiredRunning = false
			st.Phase = PhaseStopping
			return st
		case PhaseBackoff:
			st.DesiredRunning = false
			st.Containers = clearUncreatedImages(st.Containers)
			st.Phase = PhaseStopping
			return st
		default:
			return st
		}

	case EvNetnsCreated:
		if st.Phase != PhaseStarting || !st.ResourcesEmpty() {
			return st
		}
		st.NetnsCreated = true
		return st

	case EvNetnsCreateFailed:
		if st.Phase != PhaseStarting || !st.ResourcesEmpty() {
			return st
		}
		st.Failed = true
		st.DesiredRunning = false
		st.Phase = PhaseStopped
		return st

	case EvCNIAdded:
		if st.Phase != PhaseStarting || !st.NetnsCreated || !allSlotsResourcesEmpty(st) {
			return st
		}
		if st.CNIAdded >= spec.CNICount || ev.CNIIndex != st.CNIAdded {
			return st
		}
		st.CNIAdded++
		return st

	case EvCNIAddFailed:
		if st.Phase != PhaseStarting || !st.NetnsCreated || !allSlotsResourcesEmpty(st) {
			return st
		}
		if st.CNIAdded >= spec.CNICount || ev.CNIIndex != st.CNIAdded {
			return st
		}
		// Count the attempted step so rollback issues idempotent DEL for it too.
		st.CNIAdded++
		st.Failed = true
		st.DesiredRunning = false
		st.Phase = PhaseRollingBack
		return st

	case EvImageReady:
		if !canEnsureImage(spec, st, ev.ContainerIndex) {
			return st
		}
		slots := slices.Clone(st.Containers)
		slots[ev.ContainerIndex].ImageReady = true
		st.Containers = slots
		return st

	case EvImageFailed:
		if !canEnsureImage(spec, st, ev.ContainerIndex) {
			return st
		}
		slots := slices.Clone(st.Containers)
		for i := range slots {
			slots[i].ImageReady = false
		}
		st.Containers = slots
		st.Failed = true
		st.DesiredRunning = false
		st.Phase = PhaseRollingBack
		return st

	case EvContainerCreated:
		if !canCreateContainer(spec, st, ev.ContainerIndex, ev.NowMs) {
			return st
		}
		slots := slices.Clone(st.Containers)
		if st.Phase == PhaseBackoff {
			for i := range slots {
				slots[i].HasExited = false
				slots[i].LastExitCode = 0
				slots[i].StopSent = false
				slots[i].KillSent = false
			}
			st.HasExited = false
			st.LastExitCode = 0
			st.ExitRecordedForCycle = false
		}
		slots[ev.ContainerIndex].ContainerCreated = true
		st.Containers = slots
		st.Phase = PhaseStarting
		return st

	case EvContainerCreateFailed:
		if !canCreateContainer(spec, st, ev.ContainerIndex, ev.NowMs) {
			return st
		}
		st.Containers = clearUncreatedImages(st.Containers)
		st.Failed = true
		st.DesiredRunning = false
		st.Phase = PhaseRollingBack
		return st

	case EvTaskStarted:
		if !canStartTask(st, ev.ContainerIndex) {
			return st
		}
		slots := slices.Clone(st.Containers)
		slots[ev.ContainerIndex].TaskCreated = true
		slots[ev.ContainerIndex].TaskRunning = true
		slots[ev.ContainerIndex].HasExited = false
		slots[ev.ContainerIndex].LastExitCode = 0
		st.Containers = slots
		if ev.ContainerIndex == len(slots)-1 {
			if st.RestartCount > 0 {
				st.BackoffAttempt++
			}
			st.StartedAtMs = ev.NowMs
			st.ExitRecordedForCycle = false
			st.Phase = PhaseRunning
		}
		return st

	case EvTaskStartFailed:
		if !canStartTask(st, ev.ContainerIndex) {
			return st
		}
		if ev.TaskCreated {
			slots := slices.Clone(st.Containers)
			slots[ev.ContainerIndex].TaskCreated = true
			st.Containers = slots
		}
		st.Failed = true
		st.DesiredRunning = false
		st.Phase = PhaseRollingBack
		return st

	case EvTermSent:
		idx := ev.ContainerIndex
		if !isStoppingOrBackoff(st.Phase) || !validIndex(st, idx) {
			return st
		}
		if !st.Containers[idx].TaskRunning || st.Containers[idx].StopSent || anyTaskRunningAbove(st, idx) {
			return st
		}
		slots := slices.Clone(st.Containers)
		slots[idx].StopSent = true
		slots[idx].StopSentAtMs = ev.NowMs
		st.Containers = slots
		return st

	case EvKillSent:
		idx := ev.ContainerIndex
		if !isStoppingOrBackoff(st.Phase) || !validIndex(st, idx) {
			return st
		}
		c := st.Containers[idx]
		if !c.TaskRunning || !c.StopSent || c.KillSent || anyTaskRunningAbove(st, idx) {
			return st
		}
		if !graceElapsed(ev.NowMs, c.StopSentAtMs, spec.StopGraceMs) {
			return st
		}
		slots := slices.Clone(st.Containers)
		slots[idx].KillSent = true
		st.Containers = slots
		return st

	case EvTaskExited:
		idx := ev.ContainerIndex
		if !validIndex(st, idx) || !st.Containers[idx].TaskRunning {
			return st
		}
		if st.Phase != PhaseStarting && st.Phase != PhaseRunning && !isStoppingOrBackoff(st.Phase) {
			return st
		}
		slots := slices.Clone(st.Containers)
		slots[idx].TaskRunning = false
		slots[idx].HasExited = true
		slots[idx].LastExitCode = ev.ExitCode
		st.Containers = slots

		switch st.Phase {
		case PhaseStarting:
			st.HasExited = true
			st.LastExitCode = ev.ExitCode
			st.ExitRecordedForCycle = true
			st.Failed = true
			st.DesiredRunning = false
			st.Phase = PhaseRollingBack
			return st

		case PhaseRunning:
			if st.DesiredRunning && ShouldRestart(spec.RestartPolicy, ev.ExitCode) {
				st.HasExited = true
				st.LastExitCode = ev.ExitCode
				st.ExitRecordedForCycle = true
				if graceElapsed(ev.NowMs, st.StartedAtMs, spec.BackoffResetMs) {
					st.BackoffAttempt = 0
				}
				delay := BackoffMs(spec.BackoffBaseMs, spec.BackoffMaxMs, st.BackoffAttempt)
				st.NextStartAtMs = ev.NowMs + delay
				st.RestartCount++
				st.Phase = PhaseBackoff
				return st
			}
			if ev.ExitCode != 0 {
				st.HasExited = true
				st.LastExitCode = ev.ExitCode
				st.ExitRecordedForCycle = true
				st.DesiredRunning = false
				st.Phase = PhaseStopping
				return st
			}
			if anyTaskRunning(st) {
				return st
			}
			st.DesiredRunning = false
			st.Phase = PhaseStopping
			if st.AllCleanExited() {
				st.HasExited = true
				st.LastExitCode = 0
				st.ExitRecordedForCycle = true
			} else if code, ok := firstNonZeroSlotExit(st); ok {
				st.HasExited = true
				st.LastExitCode = code
				st.ExitRecordedForCycle = true
			} else {
				st.Failed = true
			}
			return st

		default:
			if !st.ExitRecordedForCycle {
				st.HasExited = true
				st.LastExitCode = ev.ExitCode
				if ev.ExitCode != 0 {
					st.ExitRecordedForCycle = true
				}
			}
			return st
		}

	case EvTaskDeleted:
		idx := ev.ContainerIndex
		if !isStoppingOrBackoff(st.Phase) || !validIndex(st, idx) {
			return st
		}
		if anyTaskRunning(st) || !st.Containers[idx].TaskCreated || anyTaskCreatedAbove(st, idx) {
			return st
		}
		slots := slices.Clone(st.Containers)
		if ev.OK {
			slots[idx].TaskCreated = false
			slots[idx].StopSent = false
			slots[idx].KillSent = false
			slots[idx].TaskDeleteAttempts = 0
			slots[idx].TaskDeleteRetryAtMs = 0
			st.Containers = slots
			return st
		}
		attempts := slots[idx].TaskDeleteAttempts + 1
		slots[idx].TaskDeleteAttempts = attempts
		st.CleanupErrors++
		if attempts <= spec.effectiveDeleteTaskMaxRetries() {
			delay := BackoffMs(spec.effectiveDeleteTaskBackoffBaseMs(), spec.effectiveDeleteTaskBackoffMaxMs(), attempts-1)
			slots[idx].TaskDeleteRetryAtMs = ev.NowMs + delay
			st.Containers = slots
			return st
		}
		slots[idx].TaskDeleteRetryAtMs = 0
		st.Containers = slots
		st.Failed = true
		st.DesiredRunning = false
		st.Phase = PhaseTeardownFailed
		return st

	case EvContainerDeleted:
		idx := ev.ContainerIndex
		if !isStoppingOrBackoff(st.Phase) || !validIndex(st, idx) {
			return st
		}
		if anyTaskRunning(st) || anyTaskCreated(st) || !st.Containers[idx].ContainerCreated || anyContainerCreatedAbove(st, idx) {
			return st
		}
		slots := slices.Clone(st.Containers)
		slots[idx].ContainerCreated = false
		if isTeardownPhase(st.Phase) {
			slots[idx].ImageReady = false
		}
		st.Containers = slots
		if !ev.OK {
			st.CleanupErrors++
		}
		return st

	case EvCNIDeleted:
		if !isTeardownPhase(st.Phase) {
			return st
		}
		if !allSlotsResourcesEmpty(st) || st.CNIAdded <= 0 || ev.CNIIndex != st.CNIAdded-1 {
			return st
		}
		st.CNIAdded--
		if !ev.OK {
			st.CleanupErrors++
		}
		return st

	case EvNetnsRemoved:
		if !isTeardownPhase(st.Phase) {
			return st
		}
		if !allSlotsResourcesEmpty(st) || st.CNIAdded != 0 || !st.NetnsCreated {
			return st
		}
		st.NetnsCreated = false
		if !ev.OK {
			st.CleanupErrors++
		}
		st.Phase = PhaseStopped
		return st

	default:
		return st
	}
}

func isTerminalPhase(p Phase) bool {
	return p == PhaseStopped || p == PhaseTeardownFailed
}

func isTeardownPhase(p Phase) bool {
	return p == PhaseStopping || p == PhaseRollingBack
}

func isStoppingOrBackoff(p Phase) bool {
	return p == PhaseStopping || p == PhaseRollingBack || p == PhaseBackoff
}

func validIndex(st State, idx int) bool {
	return idx >= 0 && idx < len(st.Containers)
}

func allSlotsResourcesEmpty(st State) bool {
	for _, c := range st.Containers {
		if !c.ResourcesEmpty() {
			return false
		}
	}
	return true
}

func allImagesReady(st State) bool {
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

func allContainersCreated(st State) bool {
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

func allTasksCreated(st State) bool {
	if len(st.Containers) == 0 {
		return false
	}
	for _, c := range st.Containers {
		if !c.TaskCreated {
			return false
		}
	}
	return true
}

func anyTaskRunning(st State) bool {
	for _, c := range st.Containers {
		if c.TaskRunning {
			return true
		}
	}
	return false
}

func anyTaskCreated(st State) bool {
	for _, c := range st.Containers {
		if c.TaskCreated {
			return true
		}
	}
	return false
}

func anyTaskRunningAbove(st State, idx int) bool {
	for j := idx + 1; j < len(st.Containers); j++ {
		if st.Containers[j].TaskRunning {
			return true
		}
	}
	return false
}

func anyTaskCreatedAbove(st State, idx int) bool {
	for j := idx + 1; j < len(st.Containers); j++ {
		if st.Containers[j].TaskCreated {
			return true
		}
	}
	return false
}

func anyContainerCreatedAbove(st State, idx int) bool {
	for j := idx + 1; j < len(st.Containers); j++ {
		if st.Containers[j].ContainerCreated {
			return true
		}
	}
	return false
}

func highestRunningTask(st State) (int, bool) {
	for i := len(st.Containers) - 1; i >= 0; i-- {
		if st.Containers[i].TaskRunning {
			return i, true
		}
	}
	return 0, false
}

func highestCreatedTask(st State) (int, bool) {
	for i := len(st.Containers) - 1; i >= 0; i-- {
		if st.Containers[i].TaskCreated {
			return i, true
		}
	}
	return 0, false
}

func highestCreatedContainer(st State) (int, bool) {
	for i := len(st.Containers) - 1; i >= 0; i-- {
		if st.Containers[i].ContainerCreated {
			return i, true
		}
	}
	return 0, false
}

func clearUncreatedImages(slots []ContainerSlot) []ContainerSlot {
	out := slices.Clone(slots)
	for i := range out {
		if !out[i].ContainerCreated {
			out[i].ImageReady = false
		}
	}
	return out
}

func firstNonZeroSlotExit(st State) (uint32, bool) {
	for _, c := range st.Containers {
		if c.HasExited && c.LastExitCode != 0 {
			return c.LastExitCode, true
		}
	}
	return 0, false
}

func canEnsureImage(spec Spec, st State, idx int) bool {
	if st.Phase != PhaseStarting || !st.NetnsCreated || st.CNIAdded != spec.CNICount || !validIndex(st, idx) {
		return false
	}
	for i, c := range st.Containers {
		if c.ContainerCreated || c.TaskCreated || c.TaskRunning {
			return false
		}
		if i < idx && !c.ImageReady {
			return false
		}
		if i >= idx && c.ImageReady {
			return false
		}
	}
	return true
}

func canCreateContainer(spec Spec, st State, idx int, nowMs int64) bool {
	if !st.NetnsCreated || st.CNIAdded != spec.CNICount || !validIndex(st, idx) {
		return false
	}
	for i, c := range st.Containers {
		if !c.ImageReady || c.TaskCreated || c.TaskRunning {
			return false
		}
		if i < idx && !c.ContainerCreated {
			return false
		}
		if i >= idx && c.ContainerCreated {
			return false
		}
	}
	if st.Phase == PhaseStarting {
		return true
	}
	return st.Phase == PhaseBackoff && idx == 0 && nowMs >= st.NextStartAtMs
}

func canStartTask(st State, idx int) bool {
	if st.Phase != PhaseStarting || !validIndex(st, idx) || !allContainersCreated(st) {
		return false
	}
	for i, c := range st.Containers {
		if i < idx && (!c.TaskCreated || !c.TaskRunning || c.HasExited) {
			return false
		}
		if i >= idx && (c.TaskCreated || c.TaskRunning) {
			return false
		}
	}
	return true
}
