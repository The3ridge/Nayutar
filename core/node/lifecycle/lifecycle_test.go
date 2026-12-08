package lifecycle

import (
	"math"
	"math/rand/v2"
	"reflect"
	"testing"
)

func defaultSpec(containerCount int) Spec {
	return Spec{
		RestartPolicy:  RestartOnFailure,
		StopGraceMs:    5000,
		BackoffBaseMs:  1000,
		BackoffMaxMs:   16000,
		BackoffResetMs: 60000,
		CNICount:       2,
		ContainerCount: containerCount,
	}
}

func TestSpecValidate(t *testing.T) {
	for _, n := range []int{1, 2, MaxContainers} {
		if err := defaultSpec(n).Validate(); err != nil {
			t.Fatalf("spec with containerCount=%d failed validation: %v", n, err)
		}
	}
	goodOverrides := []Spec{
		{RestartPolicy: RestartNever, BackoffBaseMs: 1, BackoffMaxMs: 1, ContainerCount: 1, DeleteTaskMaxRetries: 1, DeleteTaskBackoffBaseMs: 10, DeleteTaskBackoffMaxMs: 10},
		{RestartPolicy: RestartNever, BackoffBaseMs: 1, BackoffMaxMs: 1, ContainerCount: 1, DeleteTaskBackoffBaseMs: 50},
		{RestartPolicy: RestartNever, BackoffBaseMs: 1, BackoffMaxMs: 1, ContainerCount: 1, DeleteTaskBackoffMaxMs: 3200},
	}
	for i, sp := range goodOverrides {
		if err := sp.Validate(); err != nil {
			t.Fatalf("good override %d failed validation: %v", i, err)
		}
	}
	bad := []Spec{
		{RestartPolicy: RestartPolicy(99), BackoffBaseMs: 1, BackoffMaxMs: 1, ContainerCount: 1},
		{RestartPolicy: RestartNever, StopGraceMs: -1, BackoffBaseMs: 1, BackoffMaxMs: 1, ContainerCount: 1},
		{RestartPolicy: RestartNever, BackoffBaseMs: 0, BackoffMaxMs: 1, ContainerCount: 1},
		{RestartPolicy: RestartNever, BackoffBaseMs: 10, BackoffMaxMs: 5, ContainerCount: 1},
		{RestartPolicy: RestartNever, BackoffBaseMs: 1, BackoffMaxMs: 1, BackoffResetMs: -1, ContainerCount: 1},
		{RestartPolicy: RestartNever, BackoffBaseMs: 1, BackoffMaxMs: 1, CNICount: -1, ContainerCount: 1},
		{RestartPolicy: RestartNever, BackoffBaseMs: 1, BackoffMaxMs: 1, ContainerCount: 0},
		{RestartPolicy: RestartNever, BackoffBaseMs: 1, BackoffMaxMs: 1, ContainerCount: -1},
		{RestartPolicy: RestartNever, BackoffBaseMs: 1, BackoffMaxMs: 1, ContainerCount: MaxContainers + 1},
		{RestartPolicy: RestartNever, BackoffBaseMs: 1, BackoffMaxMs: 1, ContainerCount: 1, DeleteTaskMaxRetries: -1},
		{RestartPolicy: RestartNever, BackoffBaseMs: 1, BackoffMaxMs: 1, ContainerCount: 1, DeleteTaskBackoffBaseMs: -1},
		{RestartPolicy: RestartNever, BackoffBaseMs: 1, BackoffMaxMs: 1, ContainerCount: 1, DeleteTaskBackoffMaxMs: -1},
		{RestartPolicy: RestartNever, BackoffBaseMs: 1, BackoffMaxMs: 1, ContainerCount: 1, DeleteTaskBackoffBaseMs: 500, DeleteTaskBackoffMaxMs: 200},
		{RestartPolicy: RestartNever, BackoffBaseMs: 1, BackoffMaxMs: 1, ContainerCount: 1, DeleteTaskBackoffBaseMs: 2000},
		{RestartPolicy: RestartNever, BackoffBaseMs: 1, BackoffMaxMs: 1, ContainerCount: 1, DeleteTaskBackoffMaxMs: 50},
	}
	for i, sp := range bad {
		if err := sp.Validate(); err == nil {
			t.Fatalf("case %d: expected validation error for %+v", i, sp)
		}
	}
}

func TestBackoffMsBoundedMonotoneAndOverflowSafe(t *testing.T) {
	base, maxMs := int64(1000), int64(10000)
	want := []int64{1000, 2000, 4000, 8000, 10000, 10000}
	for attempt, w := range want {
		got := BackoffMs(base, maxMs, attempt)
		if got != w {
			t.Fatalf("attempt %d: got %d, want %d", attempt, got, w)
		}
	}
	bigMax := int64(math.MaxInt64 - 1)
	prev := int64(0)
	for attempt := range 80 {
		got := BackoffMs(1000, bigMax, attempt)
		if got < 1000 || got > bigMax {
			t.Fatalf("attempt %d: out of range %d", attempt, got)
		}
		if got < prev {
			t.Fatalf("attempt %d: non-monotone %d < %d", attempt, got, prev)
		}
		prev = got
	}
	if got := BackoffMs(0, 1000, 3); got != 0 {
		t.Fatalf("zero base: got %d, want 0", got)
	}
	if got := BackoffMs(1000, 500, 0); got != 500 {
		t.Fatalf("max < base: got %d, want 500", got)
	}
}

func TestSingleContainerGoldenStartAndStopWithSIGKILLEscalation(t *testing.T) {
	sp := defaultSpec(1)
	st := InitState(1)
	assertWellFormed(t, sp, st)

	st = ApplyEvent(sp, st, Event{Kind: EvStartRequested, NowMs: 100})
	expectAction(t, sp, st, 100, Action{Kind: ActionCreateNetns})
	st = ApplyEvent(sp, st, Event{Kind: EvNetnsCreated, NowMs: 110})
	expectAction(t, sp, st, 110, Action{Kind: ActionAddCNI, CNIIndex: 0})
	st = ApplyEvent(sp, st, Event{Kind: EvCNIAdded, NowMs: 120, CNIIndex: 0})
	expectAction(t, sp, st, 120, Action{Kind: ActionAddCNI, CNIIndex: 1})
	st = ApplyEvent(sp, st, Event{Kind: EvCNIAdded, NowMs: 130, CNIIndex: 1})
	expectAction(t, sp, st, 130, Action{Kind: ActionEnsureImage, ContainerIndex: 0})
	st = ApplyEvent(sp, st, Event{Kind: EvImageReady, NowMs: 140, ContainerIndex: 0})
	expectAction(t, sp, st, 140, Action{Kind: ActionCreateContainer, ContainerIndex: 0})
	st = ApplyEvent(sp, st, Event{Kind: EvContainerCreated, NowMs: 150, ContainerIndex: 0})
	expectAction(t, sp, st, 150, Action{Kind: ActionStartTask, ContainerIndex: 0})
	st = ApplyEvent(sp, st, Event{Kind: EvTaskStarted, NowMs: 160, ContainerIndex: 0})
	if st.Phase != PhaseRunning {
		t.Fatalf("got phase %s, want running", st.Phase)
	}
	expectAction(t, sp, st, 160, Action{Kind: ActionWait})

	st = ApplyEvent(sp, st, Event{Kind: EvStopRequested, NowMs: 1000})
	expectAction(t, sp, st, 1000, Action{Kind: ActionTermTask, ContainerIndex: 0})
	st = ApplyEvent(sp, st, Event{Kind: EvTermSent, NowMs: 1000, ContainerIndex: 0})

	// Before grace expires, SIGKILL must not be issued or accepted.
	expectAction(t, sp, st, 5999, Action{Kind: ActionWait, WaitUntilMs: 6000})
	stPremature := ApplyEvent(sp, st, Event{Kind: EvKillSent, NowMs: 5999, ContainerIndex: 0})
	if stPremature.Containers[0].KillSent {
		t.Fatal("premature SIGKILL was accepted before StopGraceMs elapsed")
	}

	// At exact grace boundary, SIGKILL is issued.
	expectAction(t, sp, st, 6000, Action{Kind: ActionKillTask, ContainerIndex: 0})
	st = ApplyEvent(sp, st, Event{Kind: EvKillSent, NowMs: 6000, ContainerIndex: 0})
	expectAction(t, sp, st, 6000, Action{Kind: ActionWait})

	st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 6050, ContainerIndex: 0, ExitCode: 137})
	expectAction(t, sp, st, 6050, Action{Kind: ActionDeleteTask, ContainerIndex: 0})
	st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: 6060, ContainerIndex: 0, OK: true})
	expectAction(t, sp, st, 6060, Action{Kind: ActionDeleteContainer, ContainerIndex: 0})
	st = ApplyEvent(sp, st, Event{Kind: EvContainerDeleted, NowMs: 6070, ContainerIndex: 0, OK: true})
	expectAction(t, sp, st, 6070, Action{Kind: ActionDelCNI, CNIIndex: 1})
	st = ApplyEvent(sp, st, Event{Kind: EvCNIDeleted, NowMs: 6080, CNIIndex: 1, OK: true})
	expectAction(t, sp, st, 6080, Action{Kind: ActionDelCNI, CNIIndex: 0})
	st = ApplyEvent(sp, st, Event{Kind: EvCNIDeleted, NowMs: 6090, CNIIndex: 0, OK: true})
	expectAction(t, sp, st, 6090, Action{Kind: ActionRemoveNetns})
	st = ApplyEvent(sp, st, Event{Kind: EvNetnsRemoved, NowMs: 6100, OK: true})

	if st.Phase != PhaseStopped || !st.ResourcesEmpty() {
		t.Fatalf("terminal state leaked resources: %+v", st)
	}
	if !st.HasExited || st.LastExitCode != 137 {
		t.Fatalf("exit status not preserved: %+v", st)
	}
	if !st.Containers[0].HasExited || st.Containers[0].LastExitCode != 137 {
		t.Fatalf("slot exit status not preserved: %+v", st.Containers[0])
	}
	assertWellFormed(t, sp, st)
}

func TestSingleContainerGoldenPartialFailureRollback(t *testing.T) {
	sp := defaultSpec(1)
	cases := []struct {
		name         string
		failAt       ActionKind
		failCNIIndex int
		wantTeardown []Action
	}{
		{
			name:         "netns_fail",
			failAt:       ActionCreateNetns,
			wantTeardown: nil,
		},
		{
			name:         "cni_step0_fail",
			failAt:       ActionAddCNI,
			failCNIIndex: 0,
			wantTeardown: []Action{
				{Kind: ActionDelCNI, CNIIndex: 0},
				{Kind: ActionRemoveNetns},
			},
		},
		{
			name:         "cni_step1_fail",
			failAt:       ActionAddCNI,
			failCNIIndex: 1,
			wantTeardown: []Action{
				{Kind: ActionDelCNI, CNIIndex: 1},
				{Kind: ActionDelCNI, CNIIndex: 0},
				{Kind: ActionRemoveNetns},
			},
		},
		{
			name:   "image_fail",
			failAt: ActionEnsureImage,
			wantTeardown: []Action{
				{Kind: ActionDelCNI, CNIIndex: 1},
				{Kind: ActionDelCNI, CNIIndex: 0},
				{Kind: ActionRemoveNetns},
			},
		},
		{
			name:   "container_fail",
			failAt: ActionCreateContainer,
			wantTeardown: []Action{
				{Kind: ActionDelCNI, CNIIndex: 1},
				{Kind: ActionDelCNI, CNIIndex: 0},
				{Kind: ActionRemoveNetns},
			},
		},
		{
			name:   "start_task_fail",
			failAt: ActionStartTask,
			wantTeardown: []Action{
				{Kind: ActionDeleteContainer, ContainerIndex: 0},
				{Kind: ActionDelCNI, CNIIndex: 1},
				{Kind: ActionDelCNI, CNIIndex: 0},
				{Kind: ActionRemoveNetns},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, teardown := driveFailAt(t, sp, tc.failAt, tc.failCNIIndex, 0)
			if st.Phase != PhaseStopped || !st.ResourcesEmpty() || !st.Failed {
				t.Fatalf("unexpected final state: %+v", st)
			}
			if !reflect.DeepEqual(teardown, tc.wantTeardown) {
				t.Fatalf("teardown order = %+v, want %+v", teardown, tc.wantTeardown)
			}
		})
	}
}

func TestSingleContainerGoldenRestartAndBackoffReset(t *testing.T) {
	spNever := defaultSpec(1)
	spNever.RestartPolicy = RestartNever
	st := runToRunning(t, spNever, 0)
	st = ApplyEvent(spNever, st, Event{Kind: EvTaskExited, NowMs: 500, ContainerIndex: 0, ExitCode: 1})
	if st.Phase != PhaseStopping || st.RestartCount != 0 {
		t.Fatalf("RestartNever exited: %+v", st)
	}

	spFail := defaultSpec(1)
	spFail.RestartPolicy = RestartOnFailure
	st = runToRunning(t, spFail, 0)
	st = ApplyEvent(spFail, st, Event{Kind: EvTaskExited, NowMs: 500, ContainerIndex: 0, ExitCode: 0})
	if st.Phase != PhaseStopping || st.RestartCount != 0 {
		t.Fatalf("RestartOnFailure exit 0: %+v", st)
	}

	spAlways := defaultSpec(1)
	spAlways.RestartPolicy = RestartAlways
	st = runToRunning(t, spAlways, 1000)

	// Crash 1 (quick): attempt 0 -> delay 1000ms.
	st = ApplyEvent(spAlways, st, Event{Kind: EvTaskExited, NowMs: 1500, ContainerIndex: 0, ExitCode: 0})
	if st.Phase != PhaseBackoff || st.RestartCount != 1 || st.BackoffAttempt != 0 || st.NextStartAtMs != 2500 {
		t.Fatalf("after exit 1: %+v", st)
	}
	st = restartFromBackoff(t, spAlways, st, 2500)

	// Crash 2 (quick): attempt 1 -> delay 2000ms.
	st = ApplyEvent(spAlways, st, Event{Kind: EvTaskExited, NowMs: 3000, ContainerIndex: 0, ExitCode: 2})
	if st.Phase != PhaseBackoff || st.RestartCount != 2 || st.BackoffAttempt != 1 || st.NextStartAtMs != 5000 {
		t.Fatalf("after exit 2: %+v", st)
	}
	st = restartFromBackoff(t, spAlways, st, 5000)

	// Crash 3 (quick): attempt 2 -> delay 4000ms.
	st = ApplyEvent(spAlways, st, Event{Kind: EvTaskExited, NowMs: 5500, ContainerIndex: 0, ExitCode: 3})
	if st.Phase != PhaseBackoff || st.RestartCount != 3 || st.BackoffAttempt != 2 || st.NextStartAtMs != 9500 {
		t.Fatalf("after exit 3: %+v", st)
	}
	st = restartFromBackoff(t, spAlways, st, 9500)

	// Healthy run (>= 60000ms) then exit -> backoff resets to 0 and delay returns to base (1000ms).
	st = ApplyEvent(spAlways, st, Event{Kind: EvTaskExited, NowMs: 69500, ContainerIndex: 0, ExitCode: 1})
	if st.Phase != PhaseBackoff || st.RestartCount != 4 || st.BackoffAttempt != 0 || st.NextStartAtMs != 70500 {
		t.Fatalf("after healthy exit: %+v", st)
	}
	st = restartFromBackoff(t, spAlways, st, 70500)

	// Next quick crash uses attempt 1 -> delay 2000ms.
	st = ApplyEvent(spAlways, st, Event{Kind: EvTaskExited, NowMs: 71000, ContainerIndex: 0, ExitCode: 1})
	if st.BackoffAttempt != 1 || st.NextStartAtMs != 73000 {
		t.Fatalf("after post-reset crash: %+v", st)
	}
}

func TestMultiContainerForwardStartAndStrictReverseStop(t *testing.T) {
	for _, n := range []int{2, 3, 4} {
		t.Run("n="+string(rune('0'+n)), func(t *testing.T) {
			sp := defaultSpec(n)
			st := ApplyEvent(sp, InitState(n), Event{Kind: EvStartRequested, NowMs: 100})
			var startActions []Action
			now := int64(100)
			for range 100 {
				if st.Phase == PhaseRunning {
					break
				}
				assertWellFormed(t, sp, st)
				act := NextStep(sp, st, now)
				startActions = append(startActions, act)
				st = applyHappyForwardAction(t, sp, st, act, now)
				now += 10
			}
			if st.Phase != PhaseRunning {
				t.Fatalf("did not reach PhaseRunning, stuck in %s", st.Phase)
			}
			assertWellFormed(t, sp, st)
			if st.StartedAtMs != now-10 {
				t.Fatalf("StartedAtMs = %d, want %d", st.StartedAtMs, now-10)
			}

			wantStart := []Action{
				{Kind: ActionCreateNetns},
				{Kind: ActionAddCNI, CNIIndex: 0},
				{Kind: ActionAddCNI, CNIIndex: 1},
			}
			for i := range n {
				wantStart = append(wantStart, Action{Kind: ActionEnsureImage, ContainerIndex: i})
			}
			for i := range n {
				wantStart = append(wantStart, Action{Kind: ActionCreateContainer, ContainerIndex: i})
			}
			for i := range n {
				wantStart = append(wantStart, Action{Kind: ActionStartTask, ContainerIndex: i})
			}
			if !reflect.DeepEqual(startActions, wantStart) {
				t.Fatalf("forward actions:\ngot  %+v\nwant %+v", startActions, wantStart)
			}

			// External stop must run in strict reverse order n-1..0.
			st = ApplyEvent(sp, st, Event{Kind: EvStopRequested, NowMs: 2000})
			var stopActions []Action
			now = 2000
			for range 100 {
				if st.Phase == PhaseStopped {
					break
				}
				assertWellFormed(t, sp, st)
				act := NextStep(sp, st, now)
				stopActions = append(stopActions, act)
				switch act.Kind {
				case ActionTermTask:
					st = ApplyEvent(sp, st, Event{Kind: EvTermSent, NowMs: now, ContainerIndex: act.ContainerIndex})
					if act.ContainerIndex == n-1 {
						// Verify grace wait and KillTask on the top container.
						expectAction(t, sp, st, now+sp.StopGraceMs-1, Action{Kind: ActionWait, WaitUntilMs: now + sp.StopGraceMs})
						now += sp.StopGraceMs
						killAct := NextStep(sp, st, now)
						if killAct != (Action{Kind: ActionKillTask, ContainerIndex: act.ContainerIndex}) {
							t.Fatalf("expected kill task for %d, got %+v", act.ContainerIndex, killAct)
						}
						stopActions = append(stopActions, killAct)
						st = ApplyEvent(sp, st, Event{Kind: EvKillSent, NowMs: now, ContainerIndex: act.ContainerIndex})
						st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: now + 5, ContainerIndex: act.ContainerIndex, ExitCode: 137})
					} else {
						st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: now + 5, ContainerIndex: act.ContainerIndex, ExitCode: 0})
					}
				case ActionDeleteTask:
					st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: now, ContainerIndex: act.ContainerIndex, OK: true})
				case ActionDeleteContainer:
					st = ApplyEvent(sp, st, Event{Kind: EvContainerDeleted, NowMs: now, ContainerIndex: act.ContainerIndex, OK: true})
				case ActionDelCNI:
					st = ApplyEvent(sp, st, Event{Kind: EvCNIDeleted, NowMs: now, CNIIndex: act.CNIIndex, OK: true})
				case ActionRemoveNetns:
					st = ApplyEvent(sp, st, Event{Kind: EvNetnsRemoved, NowMs: now, OK: true})
				default:
					t.Fatalf("unexpected stop action %+v", act)
				}
				now += 10
			}
			if st.Phase != PhaseStopped {
				t.Fatalf("did not reach PhaseStopped, stuck in %s (actions=%+v)", st.Phase, stopActions)
			}

			var wantStop []Action
			for i := n - 1; i >= 0; i-- {
				wantStop = append(wantStop, Action{Kind: ActionTermTask, ContainerIndex: i})
				if i == n-1 {
					wantStop = append(wantStop, Action{Kind: ActionKillTask, ContainerIndex: i})
				}
			}
			for i := n - 1; i >= 0; i-- {
				wantStop = append(wantStop, Action{Kind: ActionDeleteTask, ContainerIndex: i})
			}
			for i := n - 1; i >= 0; i-- {
				wantStop = append(wantStop, Action{Kind: ActionDeleteContainer, ContainerIndex: i})
			}
			wantStop = append(wantStop,
				Action{Kind: ActionDelCNI, CNIIndex: 1},
				Action{Kind: ActionDelCNI, CNIIndex: 0},
				Action{Kind: ActionRemoveNetns},
			)
			if !reflect.DeepEqual(stopActions, wantStop) {
				t.Fatalf("reverse stop actions:\ngot  %+v\nwant %+v", stopActions, wantStop)
			}
			if !st.ResourcesEmpty() {
				t.Fatalf("leaked resources after stop: %+v", st)
			}
			assertWellFormed(t, sp, st)
		})
	}
}

func TestMultiContainerPartialStartFailuresAndEarlyPeerExit(t *testing.T) {
	sp := defaultSpec(3)

	t.Run("ensure_image_fail_each_index", func(t *testing.T) {
		want := []Action{
			{Kind: ActionDelCNI, CNIIndex: 1},
			{Kind: ActionDelCNI, CNIIndex: 0},
			{Kind: ActionRemoveNetns},
		}
		for idx := range 3 {
			st, teardown := driveFailAt(t, sp, ActionEnsureImage, 0, idx)
			if st.Phase != PhaseStopped || !st.ResourcesEmpty() || !st.Failed {
				t.Fatalf("idx=%d final state: %+v", idx, st)
			}
			if !reflect.DeepEqual(teardown, want) {
				t.Fatalf("idx=%d teardown = %+v, want %+v", idx, teardown, want)
			}
		}
	})

	t.Run("create_container_fail_each_index", func(t *testing.T) {
		for idx := range 3 {
			st, teardown := driveFailAt(t, sp, ActionCreateContainer, 0, idx)
			var want []Action
			for k := idx - 1; k >= 0; k-- {
				want = append(want, Action{Kind: ActionDeleteContainer, ContainerIndex: k})
			}
			want = append(want,
				Action{Kind: ActionDelCNI, CNIIndex: 1},
				Action{Kind: ActionDelCNI, CNIIndex: 0},
				Action{Kind: ActionRemoveNetns},
			)
			if st.Phase != PhaseStopped || !st.ResourcesEmpty() || !st.Failed {
				t.Fatalf("idx=%d final state: %+v", idx, st)
			}
			if !reflect.DeepEqual(teardown, want) {
				t.Fatalf("idx=%d teardown = %+v, want %+v", idx, teardown, want)
			}
		}
	})

	t.Run("start_task_fail_each_index", func(t *testing.T) {
		for idx := range 3 {
			st, teardown := driveFailAt(t, sp, ActionStartTask, 0, idx)
			var want []Action
			for k := idx - 1; k >= 0; k-- {
				want = append(want, Action{Kind: ActionTermTask, ContainerIndex: k})
			}
			for k := idx - 1; k >= 0; k-- {
				want = append(want, Action{Kind: ActionDeleteTask, ContainerIndex: k})
			}
			for k := 2; k >= 0; k-- {
				want = append(want, Action{Kind: ActionDeleteContainer, ContainerIndex: k})
			}
			want = append(want,
				Action{Kind: ActionDelCNI, CNIIndex: 1},
				Action{Kind: ActionDelCNI, CNIIndex: 0},
				Action{Kind: ActionRemoveNetns},
			)
			if st.Phase != PhaseStopped || !st.ResourcesEmpty() || !st.Failed {
				t.Fatalf("idx=%d final state: %+v", idx, st)
			}
			if !reflect.DeepEqual(teardown, want) {
				t.Fatalf("idx=%d teardown = %+v, want %+v", idx, teardown, want)
			}
		}
	})

	for _, earlyCode := range []uint32{0, 7} {
		name := "early_peer_exit_clean"
		if earlyCode != 0 {
			name = "early_peer_exit_nonzero"
		}
		t.Run(name, func(t *testing.T) {
			st := ApplyEvent(sp, InitState(3), Event{Kind: EvStartRequested, NowMs: 0})
			now := int64(10)
			// Start up to task 0 and task 1 running, before task 2 starts.
			for {
				act := NextStep(sp, st, now)
				if act == (Action{Kind: ActionStartTask, ContainerIndex: 2}) {
					break
				}
				st = applyHappyForwardAction(t, sp, st, act, now)
				now += 10
			}

			// Slot 0 exits early during Starting (clean or non-zero).
			st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: now, ContainerIndex: 0, ExitCode: earlyCode})
			assertWellFormed(t, sp, st)
			if st.Phase != PhaseRollingBack || !st.Failed || st.DesiredRunning {
				t.Fatalf("expected rolling back after early exit, got %+v", st)
			}
			if !st.HasExited || st.LastExitCode != earlyCode || !st.ExitRecordedForCycle {
				t.Fatalf("representative exit code not recorded: %+v", st)
			}
			if st.Containers[0].TaskRunning || !st.Containers[0].HasExited || st.Containers[0].LastExitCode != earlyCode {
				t.Fatalf("slot 0 state wrong: %+v", st.Containers[0])
			}

			// Teardown must stop slot 1 (skipping slot 0), delete tasks 1, 0, containers 2, 1, 0, CNI, netns.
			st, teardown := driveTeardown(t, sp, st, now+10, 143)
			want := []Action{
				{Kind: ActionTermTask, ContainerIndex: 1},
				{Kind: ActionDeleteTask, ContainerIndex: 1},
				{Kind: ActionDeleteTask, ContainerIndex: 0},
				{Kind: ActionDeleteContainer, ContainerIndex: 2},
				{Kind: ActionDeleteContainer, ContainerIndex: 1},
				{Kind: ActionDeleteContainer, ContainerIndex: 0},
				{Kind: ActionDelCNI, CNIIndex: 1},
				{Kind: ActionDelCNI, CNIIndex: 0},
				{Kind: ActionRemoveNetns},
			}
			if !reflect.DeepEqual(teardown, want) {
				t.Fatalf("teardown = %+v, want %+v", teardown, want)
			}
			if st.Phase != PhaseStopped || !st.ResourcesEmpty() || !st.Failed {
				t.Fatalf("unexpected final state: %+v", st)
			}
			// Slot 1 recorded 143, unit representative preserved earlyCode.
			if st.Containers[1].LastExitCode != 143 || st.LastExitCode != earlyCode {
				t.Fatalf("slot1=%d unit=%d want 143/%d", st.Containers[1].LastExitCode, st.LastExitCode, earlyCode)
			}
		})
	}
}

func TestRestartPolicySoundAllFiveBranches(t *testing.T) {
	t.Run("branch1_always_restarts_any_exit", func(t *testing.T) {
		for _, code := range []uint32{0, 2} {
			sp := defaultSpec(2)
			sp.RestartPolicy = RestartAlways
			st := runToRunning(t, sp, 1000)
			st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1500, ContainerIndex: 0, ExitCode: code})
			assertWellFormed(t, sp, st)
			if st.Phase != PhaseBackoff || st.RestartCount != 1 || !st.HasExited || st.LastExitCode != code || !st.ExitRecordedForCycle {
				t.Fatalf("code=%d unexpected state: %+v", code, st)
			}
			if st.Containers[0].TaskRunning || !st.Containers[0].HasExited || st.Containers[0].LastExitCode != code {
				t.Fatalf("code=%d slot 0 wrong: %+v", code, st.Containers[0])
			}
			if !st.Containers[1].TaskRunning {
				t.Fatalf("code=%d peer slot 1 should still be running until stopped in backoff", code)
			}
		}
	})

	t.Run("branch2_onFailure_nonzero_restarts", func(t *testing.T) {
		sp := defaultSpec(2)
		sp.RestartPolicy = RestartOnFailure
		st := runToRunning(t, sp, 1000)
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1500, ContainerIndex: 1, ExitCode: 9})
		assertWellFormed(t, sp, st)
		if st.Phase != PhaseBackoff || st.RestartCount != 1 || !st.HasExited || st.LastExitCode != 9 || !st.ExitRecordedForCycle {
			t.Fatalf("unexpected state: %+v", st)
		}
		if st.Containers[1].TaskRunning || !st.Containers[1].HasExited || st.Containers[1].LastExitCode != 9 {
			t.Fatalf("slot 1 wrong: %+v", st.Containers[1])
		}
	})

	t.Run("branch3_never_nonzero_stops_failed", func(t *testing.T) {
		sp := defaultSpec(2)
		sp.RestartPolicy = RestartNever
		st := runToRunning(t, sp, 1000)
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1500, ContainerIndex: 0, ExitCode: 4})
		assertWellFormed(t, sp, st)
		if st.Phase != PhaseStopping || st.DesiredRunning || st.RestartCount != 0 || !st.HasExited || st.LastExitCode != 4 || !st.ExitRecordedForCycle {
			t.Fatalf("unexpected state: %+v", st)
		}
		if st.Containers[0].TaskRunning || !st.Containers[0].HasExited || st.Containers[0].LastExitCode != 4 {
			t.Fatalf("slot 0 wrong: %+v", st.Containers[0])
		}
	})

	t.Run("branch4_clean_exit_non_last_peer_stays_running", func(t *testing.T) {
		for _, pol := range []RestartPolicy{RestartNever, RestartOnFailure} {
			sp := defaultSpec(3)
			sp.RestartPolicy = pol
			before := runToRunning(t, sp, 1000)
			beforeSlot1 := before.Containers[1]
			beforeSlot2 := before.Containers[2]

			after := ApplyEvent(sp, before, Event{Kind: EvTaskExited, NowMs: 2000, ContainerIndex: 0, ExitCode: 0})
			assertWellFormed(t, sp, after)
			if after.Phase != PhaseRunning {
				t.Fatalf("policy=%s: got phase %s, want running", pol, after.Phase)
			}
			if after.RestartCount != before.RestartCount ||
				after.HasExited != before.HasExited ||
				after.LastExitCode != before.LastExitCode ||
				after.ExitRecordedForCycle != before.ExitRecordedForCycle ||
				after.StartedAtMs != before.StartedAtMs ||
				after.BackoffAttempt != before.BackoffAttempt {
				t.Fatalf("policy=%s: unit fields changed on non-last clean exit: before=%+v after=%+v", pol, before, after)
			}
			if after.Containers[0].TaskRunning || !after.Containers[0].HasExited || after.Containers[0].LastExitCode != 0 || !after.Containers[0].TaskCreated {
				t.Fatalf("policy=%s: slot 0 wrong: %+v", pol, after.Containers[0])
			}
			if after.Containers[1] != beforeSlot1 || after.Containers[2] != beforeSlot2 {
				t.Fatalf("policy=%s: peer slots modified", pol)
			}
			expectAction(t, sp, after, 2000, Action{Kind: ActionWait})
			// Ensure input state was not mutated by ApplyEvent.
			if !before.Containers[0].TaskRunning {
				t.Fatalf("policy=%s: ApplyEvent mutated caller's State.Containers slice", pol)
			}
		}
	})

	t.Run("branch5_last_peer_clean_exit_completes_with_full_reverse_teardown", func(t *testing.T) {
		for _, pol := range []RestartPolicy{RestartNever, RestartOnFailure} {
			sp := defaultSpec(2)
			sp.RestartPolicy = pol
			st := runToRunning(t, sp, 1000)

			st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 2000, ContainerIndex: 0, ExitCode: 0})
			if st.Phase != PhaseRunning {
				t.Fatalf("policy=%s: expected running after first clean exit, got %s", pol, st.Phase)
			}

			st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 3000, ContainerIndex: 1, ExitCode: 0})
			assertWellFormed(t, sp, st)
			if st.Phase != PhaseStopping || st.DesiredRunning || st.RestartCount != 0 || !st.HasExited || st.LastExitCode != 0 || !st.ExitRecordedForCycle {
				t.Fatalf("policy=%s: unexpected state after all-clean exit: %+v", pol, st)
			}
			if !st.AllCleanExited() {
				t.Fatalf("policy=%s: expected AllCleanExited=true", pol)
			}

			st, teardown := driveTeardown(t, sp, st, 3010, 0)
			want := []Action{
				{Kind: ActionDeleteTask, ContainerIndex: 1},
				{Kind: ActionDeleteTask, ContainerIndex: 0},
				{Kind: ActionDeleteContainer, ContainerIndex: 1},
				{Kind: ActionDeleteContainer, ContainerIndex: 0},
				{Kind: ActionDelCNI, CNIIndex: 1},
				{Kind: ActionDelCNI, CNIIndex: 0},
				{Kind: ActionRemoveNetns},
			}
			if !reflect.DeepEqual(teardown, want) {
				t.Fatalf("policy=%s: teardown = %+v, want %+v", pol, teardown, want)
			}
			if st.Phase != PhaseStopped || !st.ResourcesEmpty() || !st.AllCleanExited() || st.LastExitCode != 0 {
				t.Fatalf("policy=%s: unexpected final state: %+v", pol, st)
			}
		}
	})
}

func TestCleanExitThenPeerFailure(t *testing.T) {
	t.Run("onFailure_restarts_both_containers_once", func(t *testing.T) {
		sp := defaultSpec(2)
		sp.RestartPolicy = RestartOnFailure
		st := runToRunning(t, sp, 1000)

		// Container 0 exits cleanly -> stays Running.
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1200, ContainerIndex: 0, ExitCode: 0})
		if st.Phase != PhaseRunning {
			t.Fatalf("expected running, got %s", st.Phase)
		}

		// Container 1 fails -> whole unit enters Backoff, RestartCount=1.
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1500, ContainerIndex: 1, ExitCode: 1})
		assertWellFormed(t, sp, st)
		if st.Phase != PhaseBackoff || st.RestartCount != 1 || st.BackoffAttempt != 0 || st.NextStartAtMs != 2500 {
			t.Fatalf("unexpected backoff state: %+v", st)
		}

		// Backoff teardown deletes both tasks and containers in reverse, keeps netns/CNI/images, then restarts both.
		var actions []Action
		now := int64(1510)
		for range 100 {
			if st.Phase == PhaseRunning {
				break
			}
			assertWellFormed(t, sp, st)
			act := NextStep(sp, st, now)
			if act.Kind == ActionWait && act.WaitUntilMs > now {
				actions = append(actions, act)
				now = act.WaitUntilMs
				continue
			}
			actions = append(actions, act)
			switch act.Kind {
			case ActionDeleteTask:
				st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: now, ContainerIndex: act.ContainerIndex, OK: true})
			case ActionDeleteContainer:
				st = ApplyEvent(sp, st, Event{Kind: EvContainerDeleted, NowMs: now, ContainerIndex: act.ContainerIndex, OK: true})
			case ActionCreateContainer:
				st = ApplyEvent(sp, st, Event{Kind: EvContainerCreated, NowMs: now, ContainerIndex: act.ContainerIndex})
			case ActionStartTask:
				st = ApplyEvent(sp, st, Event{Kind: EvTaskStarted, NowMs: now, ContainerIndex: act.ContainerIndex})
			default:
				t.Fatalf("unexpected restart action %+v in phase %s", act, st.Phase)
			}
			now += 10
		}
		if st.Phase != PhaseRunning {
			t.Fatalf("did not reach PhaseRunning after restart, stuck in %s", st.Phase)
		}
		want := []Action{
			{Kind: ActionDeleteTask, ContainerIndex: 1},
			{Kind: ActionDeleteTask, ContainerIndex: 0},
			{Kind: ActionDeleteContainer, ContainerIndex: 1},
			{Kind: ActionDeleteContainer, ContainerIndex: 0},
			{Kind: ActionWait, WaitUntilMs: 2500},
			{Kind: ActionCreateContainer, ContainerIndex: 0},
			{Kind: ActionCreateContainer, ContainerIndex: 1},
			{Kind: ActionStartTask, ContainerIndex: 0},
			{Kind: ActionStartTask, ContainerIndex: 1},
		}
		if !reflect.DeepEqual(actions, want) {
			t.Fatalf("restart actions:\ngot  %+v\nwant %+v", actions, want)
		}
		if st.RestartCount != 1 || st.BackoffAttempt != 1 || st.ExitRecordedForCycle {
			t.Fatalf("post-restart counters wrong: %+v", st)
		}
		for i, c := range st.Containers {
			if !c.TaskRunning || c.HasExited || c.LastExitCode != 0 {
				t.Fatalf("slot %d not freshly running after restart: %+v", i, c)
			}
		}
		if !st.NetnsCreated || st.CNIAdded != sp.CNICount {
			t.Fatalf("netns/CNI not preserved across restart: %+v", st)
		}
	})

	t.Run("never_fails_unit_and_preserves_triggering_exit_code", func(t *testing.T) {
		sp := defaultSpec(3)
		sp.RestartPolicy = RestartNever
		st := runToRunning(t, sp, 1000)

		// A exits 0 -> stays Running.
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1200, ContainerIndex: 0, ExitCode: 0})
		if st.Phase != PhaseRunning {
			t.Fatalf("expected running, got %s", st.Phase)
		}
		// B fails with 2 -> Stopping, representative exit code finalized to 2.
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1500, ContainerIndex: 1, ExitCode: 2})
		if st.Phase != PhaseStopping || st.LastExitCode != 2 || !st.ExitRecordedForCycle {
			t.Fatalf("unexpected stopping state: %+v", st)
		}
		// C gets SIGTERM and exits 143 -> slot 2 records 143, unit representative stays 2.
		st, teardown := driveTeardown(t, sp, st, 1510, 143)
		want := []Action{
			{Kind: ActionTermTask, ContainerIndex: 2},
			{Kind: ActionDeleteTask, ContainerIndex: 2},
			{Kind: ActionDeleteTask, ContainerIndex: 1},
			{Kind: ActionDeleteTask, ContainerIndex: 0},
			{Kind: ActionDeleteContainer, ContainerIndex: 2},
			{Kind: ActionDeleteContainer, ContainerIndex: 1},
			{Kind: ActionDeleteContainer, ContainerIndex: 0},
			{Kind: ActionDelCNI, CNIIndex: 1},
			{Kind: ActionDelCNI, CNIIndex: 0},
			{Kind: ActionRemoveNetns},
		}
		if !reflect.DeepEqual(teardown, want) {
			t.Fatalf("teardown = %+v, want %+v", teardown, want)
		}
		if st.Phase != PhaseStopped || !st.ResourcesEmpty() || st.LastExitCode != 2 || st.AllCleanExited() {
			t.Fatalf("unexpected final state: %+v", st)
		}
		if st.Containers[0].LastExitCode != 0 || st.Containers[1].LastExitCode != 2 || st.Containers[2].LastExitCode != 143 {
			t.Fatalf("per-slot exit codes wrong: %+v", st.Containers)
		}
	})
}

func TestStopRequestedWithAlreadyExitedSlotAndRepresentativeExitCodes(t *testing.T) {
	t.Run("stop_after_clean_exit_peer_exits_143", func(t *testing.T) {
		sp := defaultSpec(2)
		sp.RestartPolicy = RestartNever
		st := runToRunning(t, sp, 1000)

		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1200, ContainerIndex: 0, ExitCode: 0})
		st = ApplyEvent(sp, st, Event{Kind: EvStopRequested, NowMs: 1300})
		assertWellFormed(t, sp, st)
		if st.Phase != PhaseStopping || st.ExitRecordedForCycle {
			t.Fatalf("unexpected state after stop requested: %+v", st)
		}

		// Slot 0 already exited so TermTask is only sent to slot 1.
		st, teardown := driveTeardown(t, sp, st, 1310, 143)
		want := []Action{
			{Kind: ActionTermTask, ContainerIndex: 1},
			{Kind: ActionDeleteTask, ContainerIndex: 1},
			{Kind: ActionDeleteTask, ContainerIndex: 0},
			{Kind: ActionDeleteContainer, ContainerIndex: 1},
			{Kind: ActionDeleteContainer, ContainerIndex: 0},
			{Kind: ActionDelCNI, CNIIndex: 1},
			{Kind: ActionDelCNI, CNIIndex: 0},
			{Kind: ActionRemoveNetns},
		}
		if !reflect.DeepEqual(teardown, want) {
			t.Fatalf("teardown = %+v, want %+v", teardown, want)
		}
		if !st.HasExited || st.LastExitCode != 143 || !st.ExitRecordedForCycle || st.AllCleanExited() {
			t.Fatalf("expected representative exit 143, got %+v", st)
		}
	})

	t.Run("stop_after_clean_exit_peer_exits_0", func(t *testing.T) {
		sp := defaultSpec(2)
		sp.RestartPolicy = RestartNever
		st := runToRunning(t, sp, 1000)

		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1200, ContainerIndex: 0, ExitCode: 0})
		st = ApplyEvent(sp, st, Event{Kind: EvStopRequested, NowMs: 1300})
		st, _ = driveTeardown(t, sp, st, 1310, 0)
		if !st.HasExited || st.LastExitCode != 0 || !st.AllCleanExited() {
			t.Fatalf("expected all-clean representative exit 0, got %+v", st)
		}
	})

	t.Run("external_stop_records_first_nonzero_even_after_clean_teardown_exit", func(t *testing.T) {
		sp := defaultSpec(3)
		sp.RestartPolicy = RestartNever
		st := runToRunning(t, sp, 1000)
		st = ApplyEvent(sp, st, Event{Kind: EvStopRequested, NowMs: 1100})

		// Slot 2 exits 0 -> provisional 0, ExitRecordedForCycle remains false.
		st = ApplyEvent(sp, st, Event{Kind: EvTermSent, NowMs: 1110, ContainerIndex: 2})
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1120, ContainerIndex: 2, ExitCode: 0})
		if !st.HasExited || st.LastExitCode != 0 || st.ExitRecordedForCycle {
			t.Fatalf("after clean teardown exit: %+v", st)
		}

		// Slot 1 exits 143 -> overwrites provisional 0 and locks ExitRecordedForCycle=true.
		st = ApplyEvent(sp, st, Event{Kind: EvTermSent, NowMs: 1130, ContainerIndex: 1})
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1140, ContainerIndex: 1, ExitCode: 143})
		if !st.HasExited || st.LastExitCode != 143 || !st.ExitRecordedForCycle {
			t.Fatalf("after first nonzero teardown exit: %+v", st)
		}

		// Slot 0 exits 2 -> slot 0 records 2, representative stays 143.
		st = ApplyEvent(sp, st, Event{Kind: EvTermSent, NowMs: 1150, ContainerIndex: 0})
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1160, ContainerIndex: 0, ExitCode: 2})
		if st.LastExitCode != 143 || st.Containers[0].LastExitCode != 2 {
			t.Fatalf("after second nonzero teardown exit: unit=%d slot0=%d", st.LastExitCode, st.Containers[0].LastExitCode)
		}
	})

	t.Run("backoff_peer_exits_preserve_triggering_exit_code", func(t *testing.T) {
		sp := defaultSpec(2)
		sp.RestartPolicy = RestartAlways
		st := runToRunning(t, sp, 1000)

		// Slot 0 exits 0 under RestartAlways -> triggers backoff with representative 0.
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1100, ContainerIndex: 0, ExitCode: 0})
		if st.Phase != PhaseBackoff || !st.ExitRecordedForCycle || st.LastExitCode != 0 {
			t.Fatalf("unexpected backoff state: %+v", st)
		}
		// Peer slot 1 stopped and exits 143 -> representative stays 0.
		st = ApplyEvent(sp, st, Event{Kind: EvTermSent, NowMs: 1110, ContainerIndex: 1})
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1120, ContainerIndex: 1, ExitCode: 143})
		if st.LastExitCode != 0 || st.Containers[1].LastExitCode != 143 {
			t.Fatalf("peer backoff exit overwrote unit rep: unit=%d slot1=%d", st.LastExitCode, st.Containers[1].LastExitCode)
		}
	})
}

func TestStopDuringRestartStartingClearsPreviousCycleExitCode(t *testing.T) {
	cases := []struct {
		name      string
		n         int
		failIndex int
	}{
		{name: "single_container", n: 1, failIndex: 0},
		{name: "two_containers", n: 2, failIndex: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sp := defaultSpec(tc.n)
			sp.RestartPolicy = RestartOnFailure
			st := runToRunning(t, sp, 1000)

			st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1500, ContainerIndex: tc.failIndex, ExitCode: 7})
			assertWellFormed(t, sp, st)
			if st.Phase != PhaseBackoff || st.RestartCount != 1 || !st.HasExited || st.LastExitCode != 7 {
				t.Fatalf("after crash: %+v", st)
			}

			for i := tc.n - 1; i >= 0; i-- {
				if st.Containers[i].TaskRunning {
					expectAction(t, sp, st, 1510, Action{Kind: ActionTermTask, ContainerIndex: i})
					st = ApplyEvent(sp, st, Event{Kind: EvTermSent, NowMs: 1510, ContainerIndex: i})
					st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1520, ContainerIndex: i, ExitCode: 143})
				}
			}
			for i := tc.n - 1; i >= 0; i-- {
				expectAction(t, sp, st, 1530, Action{Kind: ActionDeleteTask, ContainerIndex: i})
				st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: 1530, ContainerIndex: i, OK: true})
			}
			for i := tc.n - 1; i >= 0; i-- {
				expectAction(t, sp, st, 1540, Action{Kind: ActionDeleteContainer, ContainerIndex: i})
				st = ApplyEvent(sp, st, Event{Kind: EvContainerDeleted, NowMs: 1540, ContainerIndex: i, OK: true})
			}

			restartAt := st.NextStartAtMs
			expectAction(t, sp, st, restartAt-1, Action{Kind: ActionWait, WaitUntilMs: restartAt})
			expectAction(t, sp, st, restartAt, Action{Kind: ActionCreateContainer, ContainerIndex: 0})
			st = ApplyEvent(sp, st, Event{Kind: EvContainerCreated, NowMs: restartAt, ContainerIndex: 0})
			assertWellFormed(t, sp, st)
			if st.Phase != PhaseStarting || st.HasExited || st.LastExitCode != 0 || st.ExitRecordedForCycle {
				t.Fatalf("after restart container 0 create: %+v", st)
			}
			if st.RestartCount != 1 || st.BackoffAttempt != 0 || st.Failed {
				t.Fatalf("restart counters altered unexpectedly: %+v", st)
			}
			for i, slot := range st.Containers {
				if slot.HasExited || slot.LastExitCode != 0 {
					t.Fatalf("slot %d not reset on restart: %+v", i, slot)
				}
			}

			st = ApplyEvent(sp, st, Event{Kind: EvStopRequested, NowMs: restartAt + 1})
			assertWellFormed(t, sp, st)
			st, teardown := driveTeardown(t, sp, st, restartAt+10, 143)
			wantTeardown := []Action{
				{Kind: ActionDeleteContainer, ContainerIndex: 0},
				{Kind: ActionDelCNI, CNIIndex: 1},
				{Kind: ActionDelCNI, CNIIndex: 0},
				{Kind: ActionRemoveNetns},
			}
			if !reflect.DeepEqual(teardown, wantTeardown) {
				t.Fatalf("teardown = %+v, want %+v", teardown, wantTeardown)
			}
			if st.Phase != PhaseStopped || !st.ResourcesEmpty() || st.Failed || st.HasExited || st.LastExitCode != 0 {
				t.Fatalf("unexpected final state: %+v", st)
			}
			if st.RestartCount != 1 || st.BackoffAttempt != 0 {
				t.Fatalf("unexpected final restart counters: %+v", st)
			}
			for i, slot := range st.Containers {
				if slot.HasExited || slot.LastExitCode != 0 {
					t.Fatalf("slot %d final exit state wrong: %+v", i, slot)
				}
			}
		})
	}
}

func TestBackoffResetEvaluatedOnlyAtRestartTriggeringExit(t *testing.T) {
	sp := defaultSpec(2)
	sp.RestartPolicy = RestartOnFailure
	sp.BackoffResetMs = 60000

	// First run, crash quickly so after restart BackoffAttempt == 1.
	st := runToRunning(t, sp, 1000)
	st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1500, ContainerIndex: 0, ExitCode: 1})
	if st.Phase != PhaseBackoff || st.BackoffAttempt != 0 || st.RestartCount != 1 {
		t.Fatalf("first crash: %+v", st)
	}

	// Surviving peer takes longer than BackoffResetMs to exit during PhaseBackoff:
	// must NOT reset BackoffAttempt or change RestartCount.
	st = ApplyEvent(sp, st, Event{Kind: EvTermSent, NowMs: 1600, ContainerIndex: 1})
	st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 90000, ContainerIndex: 1, ExitCode: 143})
	if st.BackoffAttempt != 0 || st.RestartCount != 1 {
		t.Fatalf("backoff teardown exit altered counters: %+v", st)
	}

	// Complete restart -> BackoffAttempt increments once to 1 when both tasks have started.
	st = restartFromBackoff(t, sp, st, 90010)
	if st.BackoffAttempt != 1 || st.RestartCount != 1 || st.StartedAtMs != 90010 {
		t.Fatalf("after restart 1: %+v", st)
	}

	// Crash 2 (quick) -> BackoffAttempt stays 1, delay = 2000ms.
	st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 90510, ContainerIndex: 0, ExitCode: 1})
	if st.BackoffAttempt != 1 || st.NextStartAtMs != 92510 || st.RestartCount != 2 {
		t.Fatalf("crash 2: %+v", st)
	}
	// Peer takes > BackoffResetMs to exit in PhaseBackoff -> BackoffAttempt must stay 1 (NOT reset to 0).
	st = ApplyEvent(sp, st, Event{Kind: EvTermSent, NowMs: 90600, ContainerIndex: 1})
	st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 200000, ContainerIndex: 1, ExitCode: 143})
	if st.BackoffAttempt != 1 {
		t.Fatalf("late peer exit in PhaseBackoff reset BackoffAttempt to %d, want 1", st.BackoffAttempt)
	}

	// Complete restart 2 -> BackoffAttempt increments once to 2.
	st = restartFromBackoff(t, sp, st, 200010)
	if st.BackoffAttempt != 2 || st.RestartCount != 2 {
		t.Fatalf("after restart 2: %+v", st)
	}

	// Non-final clean exit AFTER BackoffResetMs must NOT reset BackoffAttempt.
	st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 270000, ContainerIndex: 0, ExitCode: 0})
	if st.Phase != PhaseRunning || st.BackoffAttempt != 2 {
		t.Fatalf("non-final clean exit changed phase=%s or BackoffAttempt=%d, want running/2", st.Phase, st.BackoffAttempt)
	}

	// Subsequent failure after BackoffResetMs DOES reset BackoffAttempt to 0 and uses base delay.
	st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 270500, ContainerIndex: 1, ExitCode: 1})
	if st.Phase != PhaseBackoff || st.BackoffAttempt != 0 || st.NextStartAtMs != 271500 || st.RestartCount != 3 {
		t.Fatalf("healthy-window failure did not reset backoff: %+v", st)
	}
}

func TestAllCleanCompletionRequiresEverySlotExitedZero(t *testing.T) {
	sp := defaultSpec(2)
	sp.RestartPolicy = RestartNever

	// Construct a state where slot 0 did not exit cleanly (exitCode 2) and slot 1 is the last running slot.
	// When slot 1 exits with 0, the state machine must NOT report all-clean completion (exitCode 0).
	st := InitState(2)
	st.Phase = PhaseRunning
	st.DesiredRunning = true
	st.NetnsCreated = true
	st.CNIAdded = sp.CNICount
	st.Containers[0] = ContainerSlot{
		ImageReady:       true,
		ContainerCreated: true,
		TaskCreated:      true,
		TaskRunning:      false,
		HasExited:        true,
		LastExitCode:     2,
	}
	st.Containers[1] = ContainerSlot{
		ImageReady:       true,
		ContainerCreated: true,
		TaskCreated:      true,
		TaskRunning:      true,
	}

	got := ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 500, ContainerIndex: 1, ExitCode: 0})
	if got.AllCleanExited() {
		t.Fatalf("AllCleanExited() = true when slot 0 exited with 2: %+v", got)
	}
	if got.HasExited && got.LastExitCode == 0 {
		t.Fatalf("reported all-clean completion (exit 0) despite slot 0 exiting 2: %+v", got)
	}

	// Also when slot 0 never exited (HasExited=false).
	st.Containers[0].HasExited = false
	st.Containers[0].LastExitCode = 0
	got2 := ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 500, ContainerIndex: 1, ExitCode: 0})
	if got2.AllCleanExited() {
		t.Fatalf("AllCleanExited() = true when slot 0 never exited: %+v", got2)
	}
	if got2.HasExited && got2.LastExitCode == 0 {
		t.Fatalf("reported all-clean completion (exit 0) despite slot 0 never exiting: %+v", got2)
	}
}

func TestOutOfOrderTeardownEventsAreNoOps(t *testing.T) {
	sp := defaultSpec(2)
	sp.RestartPolicy = RestartNever
	st := runToRunning(t, sp, 1000)

	// Both exit cleanly -> PhaseStopping, both tasks stopped, both created.
	st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1100, ContainerIndex: 0, ExitCode: 0})
	st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1200, ContainerIndex: 1, ExitCode: 0})

	// Deleting task 0 while task 1 is still created must be a no-op.
	if got := ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: 1210, ContainerIndex: 0, OK: true}); !reflect.DeepEqual(got, st) {
		t.Fatalf("forward DeleteTask(0) was accepted before DeleteTask(1)")
	}
	// Deleting container 1 while tasks exist must be a no-op.
	if got := ApplyEvent(sp, st, Event{Kind: EvContainerDeleted, NowMs: 1210, ContainerIndex: 1, OK: true}); !reflect.DeepEqual(got, st) {
		t.Fatalf("DeleteContainer accepted while tasks exist")
	}

	st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: 1220, ContainerIndex: 1, OK: true})
	st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: 1230, ContainerIndex: 0, OK: true})

	// Deleting container 0 while container 1 still exists must be a no-op.
	if got := ApplyEvent(sp, st, Event{Kind: EvContainerDeleted, NowMs: 1240, ContainerIndex: 0, OK: true}); !reflect.DeepEqual(got, st) {
		t.Fatalf("forward DeleteContainer(0) was accepted before DeleteContainer(1)")
	}
	// Deleting CNI or netns while containers exist must be a no-op.
	if got := ApplyEvent(sp, st, Event{Kind: EvCNIDeleted, NowMs: 1240, CNIIndex: 1, OK: true}); !reflect.DeepEqual(got, st) {
		t.Fatalf("DelCNI accepted while containers exist")
	}
	if got := ApplyEvent(sp, st, Event{Kind: EvNetnsRemoved, NowMs: 1240, OK: true}); !reflect.DeepEqual(got, st) {
		t.Fatalf("RemoveNetns accepted while containers exist")
	}
}

func TestStopSentAtMsPreservedAfterTaskDeleted(t *testing.T) {
	cases := []struct {
		name           string
		spec           Spec
		events         []Event
		wantStopSentAt int64
	}{
		{
			name: "minimal_stop_and_delete_preserves_stop_sent_at_ms",
			spec: Spec{
				RestartPolicy:  RestartNever,
				StopGraceMs:    1000,
				BackoffBaseMs:  1,
				BackoffMaxMs:   1,
				BackoffResetMs: 0,
				CNICount:       0,
				ContainerCount: 1,
			},
			events: []Event{
				{Kind: EvStartRequested, NowMs: 1},
				{Kind: EvNetnsCreated, NowMs: 1},
				{Kind: EvImageReady, NowMs: 1, ContainerIndex: 0},
				{Kind: EvContainerCreated, NowMs: 1, ContainerIndex: 0},
				{Kind: EvTaskStarted, NowMs: 1, ContainerIndex: 0},
				{Kind: EvStopRequested, NowMs: 1},
				{Kind: EvTermSent, NowMs: 1, ContainerIndex: 0},
				{Kind: EvTaskExited, NowMs: 1, ContainerIndex: 0, ExitCode: 143},
				{Kind: EvTaskDeleted, NowMs: 1, ContainerIndex: 0, OK: true},
			},
			wantStopSentAt: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := InitState(tc.spec.ContainerCount)
			for _, ev := range tc.events {
				st = ApplyEvent(tc.spec, st, ev)
				assertWellFormed(t, tc.spec, st)
			}
			slot := st.Containers[0]
			if slot.TaskCreated || slot.StopSent || slot.KillSent || slot.StopSentAtMs != tc.wantStopSentAt {
				t.Fatalf("slot 0 = %+v, want TaskCreated=false StopSent=false KillSent=false StopSentAtMs=%d", slot, tc.wantStopSentAt)
			}
		})
	}
}

func TestRandomEventSequencesPreserveInvariants(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 99))
	policies := []RestartPolicy{RestartNever, RestartOnFailure, RestartAlways}

	for trial := range 400 {
		n := 1 + rng.IntN(4)
		base := int64(1 + rng.IntN(500))
		var delMaxRetries int
		var delBase, delMax int64
		if rng.IntN(2) == 0 {
			delMaxRetries = 1 + rng.IntN(4)
			delBase = int64(10 + rng.IntN(100))
			delMax = delBase + int64(rng.IntN(800))
		}
		sp := Spec{
			RestartPolicy:           policies[rng.IntN(len(policies))],
			StopGraceMs:             int64(rng.IntN(1000)),
			BackoffBaseMs:           base,
			BackoffMaxMs:            base + int64(rng.IntN(5000)),
			BackoffResetMs:          int64(rng.IntN(5000)),
			CNICount:                rng.IntN(4),
			ContainerCount:          n,
			DeleteTaskMaxRetries:    delMaxRetries,
			DeleteTaskBackoffBaseMs: delBase,
			DeleteTaskBackoffMaxMs:  delMax,
		}
		st := InitState(n)
		now := int64(0)
		// Half of trials bias toward valid next-step events to reach deep states; half are pure chaos.
		guided := trial%2 == 0

		for step := range 120 {
			assertStepInvariants(t, sp, st, now)

			now += int64(rng.IntN(600))
			var ev Event
			if guided && rng.IntN(10) < 7 {
				ev = pickGuidedEvent(rng, sp, st, now)
			} else {
				ev = Event{
					Kind:           EventKind(rng.IntN(int(EvNetnsRemoved) + 1)),
					NowMs:          now,
					CNIIndex:       rng.IntN(max(1, sp.CNICount+1)),
					ContainerIndex: rng.IntN(n + 1),
					ExitCode:       uint32(rng.IntN(3)),
					OK:             rng.IntN(2) == 0,
					TaskCreated:    rng.IntN(2) == 0,
				}
			}

			prev := cloneState(st)
			next := ApplyEvent(sp, st, ev)
			changed := !reflect.DeepEqual(prev, next)

			if next.RestartCount < prev.RestartCount {
				t.Fatalf("trial %d step %d: restart count decreased: %d -> %d", trial, step, prev.RestartCount, next.RestartCount)
			}
			if next.Phase == PhaseStopped && !next.ResourcesEmpty() {
				t.Fatalf("trial %d step %d: PhaseStopped leaked resources: %+v", trial, step, next)
			}
			if prev.Phase == PhaseTeardownFailed && changed {
				t.Fatalf("trial %d step %d: PhaseTeardownFailed was not absorbing on ev=%+v", trial, step, ev)
			}
			if next.Phase == PhaseTeardownFailed {
				if !next.Failed || next.DesiredRunning || next.ResourcesEmpty() {
					t.Fatalf("trial %d step %d: invalid PhaseTeardownFailed state: %+v", trial, step, next)
				}
				if act := NextStep(sp, next, now); act.Kind != ActionNone {
					t.Fatalf("trial %d step %d: PhaseTeardownFailed emitted %+v, want ActionNone", trial, step, act)
				}
			}

			if changed {
				checkTransitionInvariants(t, sp, prev, ev, next)
			}

			st = next
		}
		assertStepInvariants(t, sp, st, now)
	}
}

func assertStepInvariants(t *testing.T, sp Spec, st State, nowMs int64) {
	t.Helper()
	assertWellFormed(t, sp, st)

	// Per-slot resource hierarchy check independent of WellFormed.
	if len(st.Containers) != sp.ContainerCount {
		t.Fatalf("slot count = %d, want %d", len(st.Containers), sp.ContainerCount)
	}
	for i, c := range st.Containers {
		if c.KillSent && !c.StopSent {
			t.Fatalf("slot %d: KillSent without StopSent", i)
		}
		if c.StopSent && !c.TaskCreated {
			t.Fatalf("slot %d: StopSent without TaskCreated", i)
		}
		if c.TaskRunning && !c.TaskCreated {
			t.Fatalf("slot %d: TaskRunning without TaskCreated", i)
		}
		if c.TaskCreated && !c.ContainerCreated {
			t.Fatalf("slot %d: TaskCreated without ContainerCreated", i)
		}
		if c.ContainerCreated && !c.ImageReady {
			t.Fatalf("slot %d: ContainerCreated without ImageReady", i)
		}
		if c.ImageReady && (!st.NetnsCreated || st.CNIAdded != sp.CNICount) {
			t.Fatalf("slot %d: ImageReady without NetnsCreated and all CNIAdded", i)
		}
	}

	act := NextStep(sp, st, nowMs)
	switch act.Kind {
	case ActionEnsureImage:
		for j := range act.ContainerIndex {
			if !st.Containers[j].ImageReady {
				t.Fatalf("EnsureImage(%d) with slot %d not ImageReady", act.ContainerIndex, j)
			}
		}
	case ActionCreateContainer:
		for j, c := range st.Containers {
			if !c.ImageReady {
				t.Fatalf("CreateContainer(%d) with slot %d not ImageReady", act.ContainerIndex, j)
			}
		}
		for j := range act.ContainerIndex {
			if !st.Containers[j].ContainerCreated {
				t.Fatalf("CreateContainer(%d) with slot %d not ContainerCreated", act.ContainerIndex, j)
			}
		}
	case ActionStartTask:
		for j, c := range st.Containers {
			if !c.ContainerCreated {
				t.Fatalf("StartTask(%d) with slot %d not ContainerCreated", act.ContainerIndex, j)
			}
		}
		for j := range act.ContainerIndex {
			if !st.Containers[j].TaskCreated {
				t.Fatalf("StartTask(%d) with slot %d not TaskCreated", act.ContainerIndex, j)
			}
		}
	case ActionTermTask:
		for j := act.ContainerIndex + 1; j < len(st.Containers); j++ {
			if st.Containers[j].TaskRunning {
				t.Fatalf("TermTask(%d) with higher slot %d still TaskRunning", act.ContainerIndex, j)
			}
		}
	case ActionKillTask:
		c := st.Containers[act.ContainerIndex]
		if !c.TaskRunning || !c.StopSent || c.KillSent || nowMs < c.StopSentAtMs || nowMs-c.StopSentAtMs < sp.StopGraceMs {
			t.Fatalf("KillTask(%d) violated grace/state precondition: slot=%+v now=%d grace=%d", act.ContainerIndex, c, nowMs, sp.StopGraceMs)
		}
		for j := act.ContainerIndex + 1; j < len(st.Containers); j++ {
			if st.Containers[j].TaskRunning {
				t.Fatalf("KillTask(%d) with higher slot %d still TaskRunning", act.ContainerIndex, j)
			}
		}
	case ActionDeleteTask:
		for j, c := range st.Containers {
			if c.TaskRunning {
				t.Fatalf("DeleteTask(%d) while slot %d still TaskRunning", act.ContainerIndex, j)
			}
		}
		if !st.Containers[act.ContainerIndex].TaskCreated {
			t.Fatalf("DeleteTask(%d) when slot is not TaskCreated", act.ContainerIndex)
		}
		for j := act.ContainerIndex + 1; j < len(st.Containers); j++ {
			if st.Containers[j].TaskCreated {
				t.Fatalf("DeleteTask(%d) with higher slot %d still TaskCreated", act.ContainerIndex, j)
			}
		}
	case ActionDeleteContainer:
		for j, c := range st.Containers {
			if c.TaskRunning || c.TaskCreated {
				t.Fatalf("DeleteContainer(%d) while slot %d still has task", act.ContainerIndex, j)
			}
		}
		if !st.Containers[act.ContainerIndex].ContainerCreated {
			t.Fatalf("DeleteContainer(%d) when slot is not ContainerCreated", act.ContainerIndex)
		}
		for j := act.ContainerIndex + 1; j < len(st.Containers); j++ {
			if st.Containers[j].ContainerCreated {
				t.Fatalf("DeleteContainer(%d) with higher slot %d still ContainerCreated", act.ContainerIndex, j)
			}
		}
	case ActionDelCNI:
		for j, c := range st.Containers {
			if c.TaskRunning || c.TaskCreated || c.ContainerCreated {
				t.Fatalf("DelCNI(%d) while slot %d not clean: %+v", act.CNIIndex, j, c)
			}
		}
		if act.CNIIndex != st.CNIAdded-1 {
			t.Fatalf("DelCNI(%d) != CNIAdded-1 (%d)", act.CNIIndex, st.CNIAdded-1)
		}
	case ActionRemoveNetns:
		for j, c := range st.Containers {
			if c.TaskRunning || c.TaskCreated || c.ContainerCreated {
				t.Fatalf("RemoveNetns while slot %d not clean: %+v", j, c)
			}
		}
		if st.CNIAdded != 0 || !st.NetnsCreated {
			t.Fatalf("RemoveNetns with CNIAdded=%d NetnsCreated=%v", st.CNIAdded, st.NetnsCreated)
		}
	}
}

func checkTransitionInvariants(t *testing.T, sp Spec, prev State, ev Event, next State) {
	t.Helper()
	switch ev.Kind {
	case EvKillSent:
		c := prev.Containers[ev.ContainerIndex]
		if !c.TaskRunning || !c.StopSent || c.KillSent || ev.NowMs < c.StopSentAtMs || ev.NowMs-c.StopSentAtMs < sp.StopGraceMs {
			t.Fatalf("EvKillSent changed state without grace elapsed: prev=%+v ev=%+v", prev, ev)
		}
	case EvTaskDeleted:
		for j, c := range prev.Containers {
			if c.TaskRunning {
				t.Fatalf("EvTaskDeleted changed state while slot %d running", j)
			}
		}
		if !prev.Containers[ev.ContainerIndex].TaskCreated {
			t.Fatalf("EvTaskDeleted changed state for uncreated task %d", ev.ContainerIndex)
		}
		for j := ev.ContainerIndex + 1; j < len(prev.Containers); j++ {
			if prev.Containers[j].TaskCreated {
				t.Fatalf("EvTaskDeleted(%d) changed state while higher slot %d still TaskCreated", ev.ContainerIndex, j)
			}
		}
	case EvContainerDeleted:
		for j, c := range prev.Containers {
			if c.TaskRunning || c.TaskCreated {
				t.Fatalf("EvContainerDeleted changed state while slot %d has task", j)
			}
		}
		if !prev.Containers[ev.ContainerIndex].ContainerCreated {
			t.Fatalf("EvContainerDeleted changed state for uncreated container %d", ev.ContainerIndex)
		}
		for j := ev.ContainerIndex + 1; j < len(prev.Containers); j++ {
			if prev.Containers[j].ContainerCreated {
				t.Fatalf("EvContainerDeleted(%d) changed state while higher slot %d still ContainerCreated", ev.ContainerIndex, j)
			}
		}
	case EvCNIDeleted:
		for j, c := range prev.Containers {
			if !c.ResourcesEmpty() {
				t.Fatalf("EvCNIDeleted changed state while slot %d not ResourcesEmpty: %+v", j, c)
			}
		}
		if next.CNIAdded != prev.CNIAdded-1 {
			t.Fatalf("EvCNIDeleted did not decrement CNIAdded by 1: %d -> %d", prev.CNIAdded, next.CNIAdded)
		}
	case EvNetnsRemoved:
		for j, c := range prev.Containers {
			if !c.ResourcesEmpty() {
				t.Fatalf("EvNetnsRemoved changed state while slot %d not ResourcesEmpty: %+v", j, c)
			}
		}
		if prev.CNIAdded != 0 || !prev.NetnsCreated || !next.ResourcesEmpty() || next.Phase != PhaseStopped {
			t.Fatalf("EvNetnsRemoved violated clean-stack transition: prev=%+v next=%+v", prev, next)
		}
	}
}

func pickGuidedEvent(rng *rand.Rand, sp Spec, st State, nowMs int64) Event {
	if st.Phase == PhaseInit {
		return Event{Kind: EvStartRequested, NowMs: nowMs}
	}
	if rng.IntN(12) == 0 {
		return Event{Kind: EvStopRequested, NowMs: nowMs}
	}
	act := NextStep(sp, st, nowMs)
	fail := rng.IntN(8) == 0
	switch act.Kind {
	case ActionCreateNetns:
		if fail {
			return Event{Kind: EvNetnsCreateFailed, NowMs: nowMs}
		}
		return Event{Kind: EvNetnsCreated, NowMs: nowMs}
	case ActionAddCNI:
		if fail {
			return Event{Kind: EvCNIAddFailed, NowMs: nowMs, CNIIndex: act.CNIIndex}
		}
		return Event{Kind: EvCNIAdded, NowMs: nowMs, CNIIndex: act.CNIIndex}
	case ActionEnsureImage:
		if fail {
			return Event{Kind: EvImageFailed, NowMs: nowMs, ContainerIndex: act.ContainerIndex}
		}
		return Event{Kind: EvImageReady, NowMs: nowMs, ContainerIndex: act.ContainerIndex}
	case ActionCreateContainer:
		if fail {
			return Event{Kind: EvContainerCreateFailed, NowMs: nowMs, ContainerIndex: act.ContainerIndex}
		}
		return Event{Kind: EvContainerCreated, NowMs: nowMs, ContainerIndex: act.ContainerIndex}
	case ActionStartTask:
		if fail {
			// Either fail starting this task or early-exit an already-running peer.
			if act.ContainerIndex > 0 && rng.IntN(2) == 0 {
				return Event{Kind: EvTaskExited, NowMs: nowMs, ContainerIndex: rng.IntN(act.ContainerIndex), ExitCode: uint32(rng.IntN(2))}
			}
			return Event{Kind: EvTaskStartFailed, NowMs: nowMs, ContainerIndex: act.ContainerIndex, TaskCreated: rng.IntN(2) == 0}
		}
		return Event{Kind: EvTaskStarted, NowMs: nowMs, ContainerIndex: act.ContainerIndex}
	case ActionTermTask:
		return Event{Kind: EvTermSent, NowMs: nowMs, ContainerIndex: act.ContainerIndex}
	case ActionKillTask:
		return Event{Kind: EvKillSent, NowMs: nowMs, ContainerIndex: act.ContainerIndex}
	case ActionDeleteTask:
		return Event{Kind: EvTaskDeleted, NowMs: nowMs, ContainerIndex: act.ContainerIndex, OK: rng.IntN(4) != 0}
	case ActionDeleteContainer:
		return Event{Kind: EvContainerDeleted, NowMs: nowMs, ContainerIndex: act.ContainerIndex, OK: rng.IntN(4) != 0}
	case ActionDelCNI:
		return Event{Kind: EvCNIDeleted, NowMs: nowMs, CNIIndex: act.CNIIndex, OK: rng.IntN(4) != 0}
	case ActionRemoveNetns:
		return Event{Kind: EvNetnsRemoved, NowMs: nowMs, OK: rng.IntN(4) != 0}
	case ActionWait:
		var running []int
		for i, c := range st.Containers {
			if c.TaskRunning {
				running = append(running, i)
			}
		}
		if len(running) > 0 {
			return Event{
				Kind:           EvTaskExited,
				NowMs:          nowMs,
				ContainerIndex: running[rng.IntN(len(running))],
				ExitCode:       uint32(rng.IntN(3)),
			}
		}
		return Event{Kind: EvStopRequested, NowMs: nowMs}
	default:
		return Event{Kind: EvStopRequested, NowMs: nowMs}
	}
}

func cloneState(st State) State {
	out := st
	out.Containers = append([]ContainerSlot(nil), st.Containers...)
	return out
}

func applyHappyForwardAction(t *testing.T, sp Spec, st State, act Action, nowMs int64) State {
	t.Helper()
	switch act.Kind {
	case ActionCreateNetns:
		return ApplyEvent(sp, st, Event{Kind: EvNetnsCreated, NowMs: nowMs})
	case ActionAddCNI:
		return ApplyEvent(sp, st, Event{Kind: EvCNIAdded, NowMs: nowMs, CNIIndex: act.CNIIndex})
	case ActionEnsureImage:
		return ApplyEvent(sp, st, Event{Kind: EvImageReady, NowMs: nowMs, ContainerIndex: act.ContainerIndex})
	case ActionCreateContainer:
		return ApplyEvent(sp, st, Event{Kind: EvContainerCreated, NowMs: nowMs, ContainerIndex: act.ContainerIndex})
	case ActionStartTask:
		return ApplyEvent(sp, st, Event{Kind: EvTaskStarted, NowMs: nowMs, ContainerIndex: act.ContainerIndex})
	default:
		t.Fatalf("unexpected forward action %+v", act)
		return st
	}
}

func driveFailAt(t *testing.T, sp Spec, failAt ActionKind, failCNIIndex, failContainerIndex int) (State, []Action) {
	t.Helper()
	st := ApplyEvent(sp, InitState(sp.ContainerCount), Event{Kind: EvStartRequested, NowMs: 0})
	now := int64(10)
	failed := false
	var teardown []Action

	for range 100 {
		assertWellFormed(t, sp, st)
		act := NextStep(sp, st, now)
		if act.Kind == ActionNone {
			break
		}
		if failed {
			teardown = append(teardown, act)
		}
		shouldFail := !failed && act.Kind == failAt &&
			(act.Kind != ActionAddCNI || act.CNIIndex == failCNIIndex) &&
			(act.Kind != ActionEnsureImage && act.Kind != ActionCreateContainer && act.Kind != ActionStartTask || act.ContainerIndex == failContainerIndex)

		switch act.Kind {
		case ActionCreateNetns:
			if shouldFail {
				failed = true
				st = ApplyEvent(sp, st, Event{Kind: EvNetnsCreateFailed, NowMs: now})
			} else {
				st = ApplyEvent(sp, st, Event{Kind: EvNetnsCreated, NowMs: now})
			}
		case ActionAddCNI:
			if shouldFail {
				failed = true
				st = ApplyEvent(sp, st, Event{Kind: EvCNIAddFailed, NowMs: now, CNIIndex: act.CNIIndex})
			} else {
				st = ApplyEvent(sp, st, Event{Kind: EvCNIAdded, NowMs: now, CNIIndex: act.CNIIndex})
			}
		case ActionEnsureImage:
			if shouldFail {
				failed = true
				st = ApplyEvent(sp, st, Event{Kind: EvImageFailed, NowMs: now, ContainerIndex: act.ContainerIndex})
			} else {
				st = ApplyEvent(sp, st, Event{Kind: EvImageReady, NowMs: now, ContainerIndex: act.ContainerIndex})
			}
		case ActionCreateContainer:
			if shouldFail {
				failed = true
				st = ApplyEvent(sp, st, Event{Kind: EvContainerCreateFailed, NowMs: now, ContainerIndex: act.ContainerIndex})
			} else {
				st = ApplyEvent(sp, st, Event{Kind: EvContainerCreated, NowMs: now, ContainerIndex: act.ContainerIndex})
			}
		case ActionStartTask:
			if shouldFail {
				failed = true
				st = ApplyEvent(sp, st, Event{Kind: EvTaskStartFailed, NowMs: now, ContainerIndex: act.ContainerIndex})
			} else {
				st = ApplyEvent(sp, st, Event{Kind: EvTaskStarted, NowMs: now, ContainerIndex: act.ContainerIndex})
			}
		case ActionTermTask:
			st = ApplyEvent(sp, st, Event{Kind: EvTermSent, NowMs: now, ContainerIndex: act.ContainerIndex})
			st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: now + 5, ContainerIndex: act.ContainerIndex, ExitCode: 143})
		case ActionDeleteTask:
			st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: now, ContainerIndex: act.ContainerIndex, OK: true})
		case ActionDeleteContainer:
			st = ApplyEvent(sp, st, Event{Kind: EvContainerDeleted, NowMs: now, ContainerIndex: act.ContainerIndex, OK: true})
		case ActionDelCNI:
			// Even when CNI DEL reports an error, rollback must continue through all steps.
			st = ApplyEvent(sp, st, Event{Kind: EvCNIDeleted, NowMs: now, CNIIndex: act.CNIIndex, OK: false})
		case ActionRemoveNetns:
			st = ApplyEvent(sp, st, Event{Kind: EvNetnsRemoved, NowMs: now, OK: true})
		default:
			t.Fatalf("unexpected action %+v", act)
		}
		now += 10
	}
	return st, teardown
}

func driveTeardown(t *testing.T, sp Spec, st State, startMs int64, termExitCode uint32) (State, []Action) {
	t.Helper()
	now := startMs
	var actions []Action
	for range 100 {
		assertWellFormed(t, sp, st)
		act := NextStep(sp, st, now)
		if act.Kind == ActionNone {
			break
		}
		actions = append(actions, act)
		switch act.Kind {
		case ActionTermTask:
			st = ApplyEvent(sp, st, Event{Kind: EvTermSent, NowMs: now, ContainerIndex: act.ContainerIndex})
			st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: now + 5, ContainerIndex: act.ContainerIndex, ExitCode: termExitCode})
		case ActionDeleteTask:
			st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: now, ContainerIndex: act.ContainerIndex, OK: true})
		case ActionDeleteContainer:
			st = ApplyEvent(sp, st, Event{Kind: EvContainerDeleted, NowMs: now, ContainerIndex: act.ContainerIndex, OK: true})
		case ActionDelCNI:
			st = ApplyEvent(sp, st, Event{Kind: EvCNIDeleted, NowMs: now, CNIIndex: act.CNIIndex, OK: true})
		case ActionRemoveNetns:
			st = ApplyEvent(sp, st, Event{Kind: EvNetnsRemoved, NowMs: now, OK: true})
		default:
			t.Fatalf("unexpected teardown action %+v", act)
		}
		now += 10
	}
	return st, actions
}

func runToRunning(t *testing.T, sp Spec, startMs int64) State {
	t.Helper()
	st := ApplyEvent(sp, InitState(sp.ContainerCount), Event{Kind: EvStartRequested, NowMs: startMs})
	st = ApplyEvent(sp, st, Event{Kind: EvNetnsCreated, NowMs: startMs})
	for i := range sp.CNICount {
		st = ApplyEvent(sp, st, Event{Kind: EvCNIAdded, NowMs: startMs, CNIIndex: i})
	}
	for i := range sp.ContainerCount {
		st = ApplyEvent(sp, st, Event{Kind: EvImageReady, NowMs: startMs, ContainerIndex: i})
	}
	for i := range sp.ContainerCount {
		st = ApplyEvent(sp, st, Event{Kind: EvContainerCreated, NowMs: startMs, ContainerIndex: i})
	}
	for i := range sp.ContainerCount {
		st = ApplyEvent(sp, st, Event{Kind: EvTaskStarted, NowMs: startMs, ContainerIndex: i})
	}
	if st.Phase != PhaseRunning {
		t.Fatalf("expected running, got %s", st.Phase)
	}
	return st
}

func restartFromBackoff(t *testing.T, sp Spec, st State, startAtMs int64) State {
	t.Helper()
	// Stop any surviving running peers in reverse, then delete tasks and containers in reverse.
	for i := sp.ContainerCount - 1; i >= 0; i-- {
		if st.Containers[i].TaskRunning {
			expectAction(t, sp, st, startAtMs-1, Action{Kind: ActionTermTask, ContainerIndex: i})
			st = ApplyEvent(sp, st, Event{Kind: EvTermSent, NowMs: startAtMs - 1, ContainerIndex: i})
			st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: startAtMs - 1, ContainerIndex: i, ExitCode: 143})
		}
	}
	for i := sp.ContainerCount - 1; i >= 0; i-- {
		expectAction(t, sp, st, startAtMs-1, Action{Kind: ActionDeleteTask, ContainerIndex: i})
		st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: startAtMs - 1, ContainerIndex: i, OK: true})
	}
	for i := sp.ContainerCount - 1; i >= 0; i-- {
		expectAction(t, sp, st, startAtMs-1, Action{Kind: ActionDeleteContainer, ContainerIndex: i})
		st = ApplyEvent(sp, st, Event{Kind: EvContainerDeleted, NowMs: startAtMs - 1, ContainerIndex: i, OK: true})
	}
	if startAtMs-1 < st.NextStartAtMs {
		expectAction(t, sp, st, startAtMs-1, Action{Kind: ActionWait, WaitUntilMs: st.NextStartAtMs})
	}
	for i := range sp.ContainerCount {
		expectAction(t, sp, st, startAtMs, Action{Kind: ActionCreateContainer, ContainerIndex: i})
		st = ApplyEvent(sp, st, Event{Kind: EvContainerCreated, NowMs: startAtMs, ContainerIndex: i})
	}
	for i := range sp.ContainerCount {
		expectAction(t, sp, st, startAtMs, Action{Kind: ActionStartTask, ContainerIndex: i})
		st = ApplyEvent(sp, st, Event{Kind: EvTaskStarted, NowMs: startAtMs, ContainerIndex: i})
	}
	if st.Phase != PhaseRunning || !st.NetnsCreated || st.CNIAdded != sp.CNICount {
		t.Fatalf("restart did not preserve netns/CNI: %+v", st)
	}
	return st
}

func expectAction(t *testing.T, sp Spec, st State, nowMs int64, want Action) {
	t.Helper()
	got := NextStep(sp, st, nowMs)
	if got != want {
		t.Fatalf("NextStep(phase=%s, now=%d) = %+v, want %+v", st.Phase, nowMs, got, want)
	}
}

func assertWellFormed(t *testing.T, sp Spec, st State) {
	t.Helper()
	if !WellFormed(sp, st) {
		t.Fatalf("state violated WellFormed invariant: %+v", st)
	}
}

func TestDeleteTaskRetryAndTeardownFailed(t *testing.T) {
	t.Run("zero_spec_uses_defaults_and_recovers_on_final_retry", func(t *testing.T) {
		sp := defaultSpec(1)
		sp.RestartPolicy = RestartNever
		st := runToRunning(t, sp, 0)
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 100, ContainerIndex: 0, ExitCode: 0})

		wantRetryAt := []int64{200, 400, 800, 1600}
		now := int64(100)
		for i, retryAt := range wantRetryAt {
			expectAction(t, sp, st, now, Action{Kind: ActionDeleteTask, ContainerIndex: 0})
			st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: now, ContainerIndex: 0, OK: false})
			assertWellFormed(t, sp, st)
			if st.Phase != PhaseStopping || st.Failed {
				t.Fatalf("attempt %d: unexpected phase=%s failed=%v", i+1, st.Phase, st.Failed)
			}
			slot := st.Containers[0]
			if !slot.TaskCreated || slot.TaskDeleteAttempts != i+1 || slot.TaskDeleteRetryAtMs != retryAt || st.CleanupErrors != i+1 {
				t.Fatalf("attempt %d: slot=%+v cleanupErrors=%d want retryAt=%d", i+1, slot, st.CleanupErrors, retryAt)
			}
			expectAction(t, sp, st, retryAt-1, Action{Kind: ActionWait, WaitUntilMs: retryAt})
			if got := ApplyEvent(sp, st, Event{Kind: EvContainerDeleted, NowMs: retryAt - 1, ContainerIndex: 0, OK: true}); !reflect.DeepEqual(got, st) {
				t.Fatalf("attempt %d: premature EvContainerDeleted modified state while TaskCreated=true", i+1)
			}
			now = retryAt
		}

		// 5th attempt (4th retry) succeeds and clears retry tracking.
		expectAction(t, sp, st, 1600, Action{Kind: ActionDeleteTask, ContainerIndex: 0})
		st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: 1600, ContainerIndex: 0, OK: true})
		assertWellFormed(t, sp, st)
		slot := st.Containers[0]
		if slot.TaskCreated || slot.TaskDeleteAttempts != 0 || slot.TaskDeleteRetryAtMs != 0 {
			t.Fatalf("after recovery: slot=%+v want cleared retry fields", slot)
		}
		expectAction(t, sp, st, 1600, Action{Kind: ActionDeleteContainer, ContainerIndex: 0})
		st, _ = driveTeardown(t, sp, st, 1600, 0)
		if st.Phase != PhaseStopped || !st.ResourcesEmpty() || st.Failed || st.CleanupErrors != 4 {
			t.Fatalf("unexpected final state after recovery: %+v", st)
		}
	})

	t.Run("zero_spec_exhaustion_enters_terminal_teardown_failed", func(t *testing.T) {
		sp := defaultSpec(1)
		sp.RestartPolicy = RestartNever
		st := runToRunning(t, sp, 0)
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 100, ContainerIndex: 0, ExitCode: 0})

		times := []int64{100, 200, 400, 800, 1600}
		for _, now := range times {
			expectAction(t, sp, st, now, Action{Kind: ActionDeleteTask, ContainerIndex: 0})
			st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: now, ContainerIndex: 0, OK: false})
			assertWellFormed(t, sp, st)
		}
		if st.Phase != PhaseTeardownFailed || !st.Failed || st.DesiredRunning || st.CleanupErrors != 5 {
			t.Fatalf("unexpected teardown_failed state: %+v", st)
		}
		if st.Phase.String() != "teardown_failed" {
			t.Fatalf("PhaseTeardownFailed.String() = %q, want teardown_failed", st.Phase.String())
		}
		slot := st.Containers[0]
		if !slot.TaskCreated || slot.TaskDeleteAttempts != 5 || slot.TaskDeleteRetryAtMs != 0 {
			t.Fatalf("unexpected slot after exhaustion: %+v", slot)
		}
		expectAction(t, sp, st, 99999, Action{Kind: ActionNone})
		for _, ev := range []Event{
			{Kind: EvContainerDeleted, NowMs: 1700, ContainerIndex: 0, OK: true},
			{Kind: EvCNIDeleted, NowMs: 1700, CNIIndex: 1, OK: true},
			{Kind: EvNetnsRemoved, NowMs: 1700, OK: true},
			{Kind: EvTaskDeleted, NowMs: 1700, ContainerIndex: 0, OK: true},
			{Kind: EvStopRequested, NowMs: 1700},
			{Kind: EvStartRequested, NowMs: 1700},
		} {
			if got := ApplyEvent(sp, st, ev); !reflect.DeepEqual(got, st) {
				t.Fatalf("PhaseTeardownFailed accepted event %+v", ev)
			}
		}
	})

	t.Run("backoff_exhaustion_aborts_restart_and_recovery_resets_budget", func(t *testing.T) {
		sp := defaultSpec(1)
		sp.RestartPolicy = RestartOnFailure
		sp.DeleteTaskMaxRetries = 1
		sp.DeleteTaskBackoffBaseMs = 50
		sp.DeleteTaskBackoffMaxMs = 200

		// Recovery on cycle 1 resets retry budget for cycle 2.
		st := runToRunning(t, sp, 0)
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 100, ContainerIndex: 0, ExitCode: 1})
		st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: 100, ContainerIndex: 0, OK: false})
		if st.Phase != PhaseBackoff || st.Containers[0].TaskDeleteAttempts != 1 || st.Containers[0].TaskDeleteRetryAtMs != 150 {
			t.Fatalf("cycle 1 retry state: %+v", st)
		}
		expectAction(t, sp, st, 149, Action{Kind: ActionWait, WaitUntilMs: 150})
		expectAction(t, sp, st, 150, Action{Kind: ActionDeleteTask, ContainerIndex: 0})
		st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: 150, ContainerIndex: 0, OK: true})
		if st.Containers[0].TaskDeleteAttempts != 0 || st.Containers[0].TaskDeleteRetryAtMs != 0 {
			t.Fatalf("cycle 1 retry budget not reset: %+v", st.Containers[0])
		}
		st = ApplyEvent(sp, st, Event{Kind: EvContainerDeleted, NowMs: 150, ContainerIndex: 0, OK: true})
		st = ApplyEvent(sp, st, Event{Kind: EvContainerCreated, NowMs: 1100, ContainerIndex: 0})
		st = ApplyEvent(sp, st, Event{Kind: EvTaskStarted, NowMs: 1100, ContainerIndex: 0})

		// Cycle 2 gets a fresh budget of 1 retry (2 failures -> PhaseTeardownFailed, aborting restart).
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 1200, ContainerIndex: 0, ExitCode: 1})
		st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: 1200, ContainerIndex: 0, OK: false})
		if st.Phase != PhaseBackoff || st.Containers[0].TaskDeleteAttempts != 1 {
			t.Fatalf("cycle 2 first failure should retry, got %+v", st)
		}
		st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: 1250, ContainerIndex: 0, OK: false})
		assertWellFormed(t, sp, st)
		if st.Phase != PhaseTeardownFailed || !st.Failed || st.DesiredRunning || !st.Containers[0].TaskCreated {
			t.Fatalf("cycle 2 exhaustion should enter PhaseTeardownFailed: %+v", st)
		}
		expectAction(t, sp, st, 99999, Action{Kind: ActionNone})
	})

	t.Run("stop_during_backoff_delete_retry_preserves_retry_deadline", func(t *testing.T) {
		sp := defaultSpec(1)
		sp.RestartPolicy = RestartAlways
		st := runToRunning(t, sp, 0)
		st = ApplyEvent(sp, st, Event{Kind: EvTaskExited, NowMs: 100, ContainerIndex: 0, ExitCode: 1})
		st = ApplyEvent(sp, st, Event{Kind: EvTaskDeleted, NowMs: 100, ContainerIndex: 0, OK: false})
		st = ApplyEvent(sp, st, Event{Kind: EvStopRequested, NowMs: 150})
		assertWellFormed(t, sp, st)
		if st.Phase != PhaseStopping || st.Containers[0].TaskDeleteAttempts != 1 || st.Containers[0].TaskDeleteRetryAtMs != 200 {
			t.Fatalf("unexpected state after stop during backoff retry: %+v", st)
		}
		expectAction(t, sp, st, 199, Action{Kind: ActionWait, WaitUntilMs: 200})
		expectAction(t, sp, st, 200, Action{Kind: ActionDeleteTask, ContainerIndex: 0})
	})

	t.Run("task_start_failed_with_leaked_task_runs_delete_task_before_delete_container", func(t *testing.T) {
		sp := defaultSpec(2)
		st := ApplyEvent(sp, InitState(2), Event{Kind: EvStartRequested, NowMs: 0})
		st = ApplyEvent(sp, st, Event{Kind: EvNetnsCreated, NowMs: 10})
		st = ApplyEvent(sp, st, Event{Kind: EvCNIAdded, NowMs: 20, CNIIndex: 0})
		st = ApplyEvent(sp, st, Event{Kind: EvCNIAdded, NowMs: 30, CNIIndex: 1})
		st = ApplyEvent(sp, st, Event{Kind: EvImageReady, NowMs: 40, ContainerIndex: 0})
		st = ApplyEvent(sp, st, Event{Kind: EvImageReady, NowMs: 50, ContainerIndex: 1})
		st = ApplyEvent(sp, st, Event{Kind: EvContainerCreated, NowMs: 60, ContainerIndex: 0})
		st = ApplyEvent(sp, st, Event{Kind: EvContainerCreated, NowMs: 70, ContainerIndex: 1})
		st = ApplyEvent(sp, st, Event{Kind: EvTaskStarted, NowMs: 80, ContainerIndex: 0})
		st = ApplyEvent(sp, st, Event{Kind: EvTaskStartFailed, NowMs: 90, ContainerIndex: 1, TaskCreated: true})
		assertWellFormed(t, sp, st)
		if st.Phase != PhaseRollingBack || !st.Failed || !st.Containers[1].TaskCreated || st.Containers[1].TaskRunning {
			t.Fatalf("unexpected rollback state after task start leak: %+v", st)
		}

		st, teardown := driveTeardown(t, sp, st, 100, 143)
		want := []Action{
			{Kind: ActionTermTask, ContainerIndex: 0},
			{Kind: ActionDeleteTask, ContainerIndex: 1},
			{Kind: ActionDeleteTask, ContainerIndex: 0},
			{Kind: ActionDeleteContainer, ContainerIndex: 1},
			{Kind: ActionDeleteContainer, ContainerIndex: 0},
			{Kind: ActionDelCNI, CNIIndex: 1},
			{Kind: ActionDelCNI, CNIIndex: 0},
			{Kind: ActionRemoveNetns},
		}
		if !reflect.DeepEqual(teardown, want) {
			t.Fatalf("teardown = %+v, want %+v", teardown, want)
		}
		if st.Phase != PhaseStopped || !st.ResourcesEmpty() {
			t.Fatalf("unexpected final state: %+v", st)
		}
	})
}
