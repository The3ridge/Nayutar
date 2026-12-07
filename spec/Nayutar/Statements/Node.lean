import Nayutar.Node

set_option autoImplicit false

namespace Nayutar.Node

theorem step_preserves_hierarchy (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) :
    WellFormed spec (applyEvent spec s ev) := by
  sorry

theorem delete_container_requires_task_stopped (spec : Spec) (s : State) (nowMs idx : Nat) (ev : Event) :
    (nextStep spec s nowMs = .deleteTask idx →
      (∀ c ∈ s.containers, c.taskRunning = false) ∧
      (∃ c, s.containers[idx]? = some c ∧ c.taskCreated = true) ∧
      (∀ j c, j > idx → s.containers[j]? = some c → c.taskCreated = false)) ∧
    (nextStep spec s nowMs = .deleteContainer idx →
      (∃ c, s.containers[idx]? = some c ∧ c.containerCreated = true) ∧
      (∀ c ∈ s.containers, c.taskRunning = false ∧ c.taskCreated = false) ∧
      (∀ j c, j > idx → s.containers[j]? = some c → c.containerCreated = false)) ∧
    (ev.kind = .taskDeleted →
      ((∃ c ∈ s.containers, c.taskRunning = true) ∨
       (∀ c, s.containers[ev.containerIndex]? = some c → c.taskCreated = false) ∨
       (∃ j c, j > ev.containerIndex ∧ s.containers[j]? = some c ∧ c.taskCreated = true)) →
      applyEvent spec s ev = s) ∧
    (ev.kind = .containerDeleted →
      ((∃ c ∈ s.containers, c.taskRunning = true ∨ c.taskCreated = true) ∨
       (∀ c, s.containers[ev.containerIndex]? = some c → c.containerCreated = false) ∨
       (∃ j c, j > ev.containerIndex ∧ s.containers[j]? = some c ∧ c.containerCreated = true)) →
      applyEvent spec s ev = s) := by
  sorry

theorem del_cni_reverse_and_safe (spec : Spec) (s : State) (nowMs idx : Nat) (ev : Event) :
    (nextStep spec s nowMs = .delCNI idx →
      (∀ c ∈ s.containers, c.taskRunning = false ∧ c.taskCreated = false ∧
        c.containerCreated = false) ∧
      s.cniAdded > 0 ∧ idx = s.cniAdded - 1) ∧
    (ev.kind = .cniDeleted → applyEvent spec s ev ≠ s →
      (∀ c ∈ s.containers, c.resourcesEmpty = true) ∧
      s.cniAdded > 0 ∧ ev.cniIndex = s.cniAdded - 1 ∧
      (applyEvent spec s ev).cniAdded = s.cniAdded - 1) := by
  sorry

theorem remove_netns_requires_clean_stack (spec : Spec) (s : State) (nowMs : Nat) (ev : Event) :
    (nextStep spec s nowMs = .removeNetns →
      (∀ c ∈ s.containers, c.taskRunning = false ∧ c.taskCreated = false ∧
        c.containerCreated = false) ∧
      s.cniAdded = 0 ∧ s.netnsCreated = true) ∧
    (ev.kind = .netnsRemoved → applyEvent spec s ev ≠ s →
      (∀ c ∈ s.containers, c.resourcesEmpty = true) ∧
      s.cniAdded = 0 ∧ s.netnsCreated = true ∧
      resourcesEmpty (applyEvent spec s ev) = true ∧
      (applyEvent spec s ev).phase = .stopped) := by
  sorry

theorem stopped_has_no_leaks (spec : Spec) (evs : List Event)
    (h : (run spec evs).phase = .stopped) :
    (run spec evs).netnsCreated = false ∧
    (run spec evs).cniAdded = 0 ∧
    (∀ c ∈ (run spec evs).containers, c.resourcesEmpty = true) := by
  sorry

theorem kill_requires_grace_elapsed (spec : Spec) (s : State) (nowMs idx : Nat) (ev : Event) :
    (nextStep spec s nowMs = .killTask idx →
      ∃ c, s.containers[idx]? = some c ∧
        c.taskRunning = true ∧ c.stopSent = true ∧ c.killSent = false ∧
        c.stopSentAtMs + spec.stopGraceMs ≤ nowMs) ∧
    (ev.kind = .killSent → applyEvent spec s ev ≠ s →
      ∃ c, s.containers[ev.containerIndex]? = some c ∧
        c.taskRunning = true ∧ c.stopSent = true ∧ c.killSent = false ∧
        c.stopSentAtMs + spec.stopGraceMs ≤ ev.nowMs) := by
  sorry

theorem restart_policy_sound (spec : Spec) (s : State) (ev : Event) (c : ContainerSlot)
    (hwf : WellFormed spec s)
    (hph : s.phase = .running)
    (hslot : s.containers[ev.containerIndex]? = some c)
    (hrun : c.taskRunning = true)
    (hev : ev.kind = .taskExited) :
    let s' := applyEvent spec s ev
    (spec.restartPolicy = .always → s.desiredRunning = true →
      s'.phase = .backoff ∧
      s'.restartCount = s.restartCount + 1 ∧
      s'.hasExited = true ∧
      s'.lastExitCode = ev.exitCode ∧
      ∃ c', s'.containers[ev.containerIndex]? = some c' ∧
        c'.taskRunning = false ∧ c'.hasExited = true ∧ c'.lastExitCode = ev.exitCode) ∧
    (spec.restartPolicy = .onFailure → ev.exitCode ≠ 0 → s.desiredRunning = true →
      s'.phase = .backoff ∧
      s'.restartCount = s.restartCount + 1 ∧
      s'.hasExited = true ∧
      s'.lastExitCode = ev.exitCode ∧
      ∃ c', s'.containers[ev.containerIndex]? = some c' ∧
        c'.taskRunning = false ∧ c'.hasExited = true ∧ c'.lastExitCode = ev.exitCode) ∧
    (spec.restartPolicy = .never → ev.exitCode ≠ 0 →
      s'.phase = .stopping ∧
      s'.desiredRunning = false ∧
      s'.restartCount = s.restartCount ∧
      s'.hasExited = true ∧
      s'.lastExitCode = ev.exitCode ∧
      ∃ c', s'.containers[ev.containerIndex]? = some c' ∧
        c'.taskRunning = false ∧ c'.hasExited = true ∧ c'.lastExitCode = ev.exitCode) ∧
    ((spec.restartPolicy = .never ∨ spec.restartPolicy = .onFailure) → ev.exitCode = 0 →
      (∃ j cj, j ≠ ev.containerIndex ∧ s.containers[j]? = some cj ∧ cj.taskRunning = true) →
      s'.phase = .running ∧
      s'.restartCount = s.restartCount ∧
      s'.hasExited = s.hasExited ∧
      s'.lastExitCode = s.lastExitCode ∧
      s'.exitRecordedForCycle = s.exitRecordedForCycle ∧
      s'.backoffAttempt = s.backoffAttempt ∧
      (∀ j, j ≠ ev.containerIndex → s'.containers[j]? = s.containers[j]?) ∧
      ∃ c', s'.containers[ev.containerIndex]? = some c' ∧
        c'.taskRunning = false ∧ c'.hasExited = true ∧ c'.lastExitCode = 0) ∧
    ((spec.restartPolicy = .never ∨ spec.restartPolicy = .onFailure) → ev.exitCode = 0 →
      (∀ j cj, j ≠ ev.containerIndex → s.containers[j]? = some cj → cj.taskRunning = false) →
      s'.phase = .stopping ∧
      s'.desiredRunning = false ∧
      s'.restartCount = s.restartCount ∧
      s'.hasExited = true ∧
      s'.lastExitCode = 0 ∧
      (∀ c' ∈ s'.containers, c'.taskRunning = false ∧ c'.hasExited = true ∧ c'.lastExitCode = 0)) := by
  sorry

theorem backoff_bounded_and_monotone (baseMs maxMs a b : Nat) :
    (baseMs ≤ maxMs →
      baseMs ≤ backoffMs baseMs maxMs a ∧ backoffMs baseMs maxMs a ≤ maxMs) ∧
    (a ≤ b → backoffMs baseMs maxMs a ≤ backoffMs baseMs maxMs b) := by
  sorry

theorem backoff_resets_after_healthy_run (spec : Spec) (s : State) (ev : Event) (c : ContainerSlot)
    (hslot : s.containers[ev.containerIndex]? = some c)
    (hrun : c.taskRunning = true)
    (hev : ev.kind = .taskExited) :
    (s.phase = .running → s.desiredRunning = true →
      shouldRestart spec.restartPolicy ev.exitCode = true →
      s.startedAtMs + spec.backoffResetMs ≤ ev.nowMs →
      (applyEvent spec s ev).backoffAttempt = 0 ∧
      (applyEvent spec s ev).nextStartAtMs =
        ev.nowMs + backoffMs spec.backoffBaseMs spec.backoffMaxMs 0) ∧
    ((s.phase = .backoff ∨ s.phase = .stopping ∨ s.phase = .rollingBack) →
      (applyEvent spec s ev).backoffAttempt = s.backoffAttempt) := by
  sorry

theorem multi_container_forward_order (spec : Spec) (s : State) (nowMs idx : Nat)
    (hwf : WellFormed spec s) :
    (nextStep spec s nowMs = .ensureImage idx →
      ∀ j c, j < idx → s.containers[j]? = some c → c.imageReady = true) ∧
    (nextStep spec s nowMs = .createContainer idx →
      (∀ c ∈ s.containers, c.imageReady = true) ∧
      (∀ j c, j < idx → s.containers[j]? = some c → c.containerCreated = true)) ∧
    (nextStep spec s nowMs = .startTask idx →
      (∀ c ∈ s.containers, c.containerCreated = true) ∧
      (∀ j c, j < idx → s.containers[j]? = some c → c.taskCreated = true)) := by
  sorry

theorem multi_container_reverse_teardown_order (spec : Spec) (s : State) (nowMs idx : Nat)
    (hwf : WellFormed spec s)
    (hph : s.phase = .stopping ∨ s.phase = .rollingBack ∨ s.phase = .backoff) :
    ((nextStep spec s nowMs = .termTask idx ∨ nextStep spec s nowMs = .killTask idx) →
      ∀ j c, j > idx → s.containers[j]? = some c → c.taskRunning = false) ∧
    (nextStep spec s nowMs = .deleteTask idx →
      (∀ c ∈ s.containers, c.taskRunning = false) ∧
      (∀ j c, j > idx → s.containers[j]? = some c → c.taskCreated = false)) ∧
    (nextStep spec s nowMs = .deleteContainer idx →
      (∀ c ∈ s.containers, c.taskCreated = false) ∧
      (∀ j c, j > idx → s.containers[j]? = some c → c.containerCreated = false)) := by
  sorry

theorem multi_container_lifecycle_witness :
    (∃ (spec : Spec) (evsStart evsTeardown : List Event) (evStop evRem : Event) (t : Nat),
      spec.containerCount = 2 ∧ spec.cniCount = 2 ∧
      evStop.kind = .stopRequested ∧ evRem.kind = .netnsRemoved ∧
      let sRun := run spec evsStart
      let sStop := applyEvent spec sRun evStop
      let sPre := evsTeardown.foldl (applyEvent spec) sStop
      let sEnd := applyEvent spec sPre evRem
      sRun.phase = .running ∧
      (run spec evsStart).containers.length = 2 ∧
      sStop.phase = .stopping ∧
      nextStep spec sPre t = .removeNetns ∧
      sEnd ≠ sPre ∧
      sEnd.phase = .stopped ∧
      resourcesEmpty sEnd = true) ∧
    (∃ (spec : Spec) (evsPreFail : List Event) (evFail : Event)
        (evsTerm evsDelTask evsDelC1 evsDelC0 evsDelCni1 evsDelCni0 evsRem : List Event) (t : Nat),
      spec.containerCount = 2 ∧ spec.cniCount = 2 ∧
      evFail.kind = .taskStartFailed ∧ evFail.containerIndex = 1 ∧
      let sRb := applyEvent spec (run spec evsPreFail) evFail
      let s1 := evsTerm.foldl (applyEvent spec) sRb
      let s2 := evsDelTask.foldl (applyEvent spec) s1
      let s3 := evsDelC1.foldl (applyEvent spec) s2
      let s4 := evsDelC0.foldl (applyEvent spec) s3
      let s5 := evsDelCni1.foldl (applyEvent spec) s4
      let s6 := evsDelCni0.foldl (applyEvent spec) s5
      let sEnd := evsRem.foldl (applyEvent spec) s6
      sRb.phase = .rollingBack ∧ sRb.failed = true ∧
      (run spec evsPreFail).containers.length = 2 ∧
      nextStep spec sRb t = .termTask 0 ∧
      nextStep spec s1 t = .deleteTask 0 ∧
      nextStep spec s2 t = .deleteContainer 1 ∧
      nextStep spec s3 t = .deleteContainer 0 ∧
      nextStep spec s4 t = .delCNI 1 ∧
      nextStep spec s5 t = .delCNI 0 ∧
      nextStep spec s6 t = .removeNetns ∧
      sEnd.phase = .stopped ∧ resourcesEmpty sEnd = true) ∧
    (∃ (spec : Spec) (evsStart evsStop : List Event),
      spec.containerCount = 1 ∧
      (run spec evsStart).phase = .running ∧
      (run spec evsStart).containers.length = 1 ∧
      (run spec (evsStart ++ evsStop)).phase = .stopped ∧
      resourcesEmpty (run spec (evsStart ++ evsStop)) = true) ∧
    (∃ (spec : Spec) (evsStart : List Event) (evExit0 evExit1 : Event)
        (evsDelT1 evsDelT0 evsDelC1 evsDelC0 evsDelCni1 evsDelCni0 evsRem : List Event) (t : Nat),
      spec.containerCount = 2 ∧ spec.cniCount = 2 ∧
      spec.restartPolicy = .never ∧
      evExit0.kind = .taskExited ∧ evExit0.containerIndex = 0 ∧ evExit0.exitCode = 0 ∧
      evExit1.kind = .taskExited ∧ evExit1.containerIndex = 1 ∧ evExit1.exitCode = 0 ∧
      let sRun := run spec evsStart
      let sMid := applyEvent spec sRun evExit0
      let sStop := applyEvent spec sMid evExit1
      let s1 := evsDelT1.foldl (applyEvent spec) sStop
      let s2 := evsDelT0.foldl (applyEvent spec) s1
      let s3 := evsDelC1.foldl (applyEvent spec) s2
      let s4 := evsDelC0.foldl (applyEvent spec) s3
      let s5 := evsDelCni1.foldl (applyEvent spec) s4
      let s6 := evsDelCni0.foldl (applyEvent spec) s5
      let sEnd := evsRem.foldl (applyEvent spec) s6
      sMid.phase = .running ∧
      (∃ c0 c1, sMid.containers[0]? = some c0 ∧ sMid.containers[1]? = some c1 ∧
        c0.taskRunning = false ∧ c0.hasExited = true ∧ c0.lastExitCode = 0 ∧
        c1.taskRunning = true) ∧
      sStop.phase = .stopping ∧
      nextStep spec sStop t = .deleteTask 1 ∧
      nextStep spec s1 t = .deleteTask 0 ∧
      nextStep spec s2 t = .deleteContainer 1 ∧
      nextStep spec s3 t = .deleteContainer 0 ∧
      nextStep spec s4 t = .delCNI 1 ∧
      nextStep spec s5 t = .delCNI 0 ∧
      nextStep spec s6 t = .removeNetns ∧
      sEnd.phase = .stopped ∧
      resourcesEmpty sEnd = true ∧
      sEnd.hasExited = true ∧
      sEnd.lastExitCode = 0) ∧
    (∃ (spec : Spec) (evsStart : List Event) (evExit0 evExit1 : Event)
        (evsClean evsC0 evsC1 evsT0 evsT1 : List Event) (tReady : Nat),
      spec.containerCount = 2 ∧ spec.cniCount = 2 ∧
      spec.restartPolicy = .onFailure ∧
      evExit0.kind = .taskExited ∧ evExit0.containerIndex = 0 ∧ evExit0.exitCode = 0 ∧
      evExit1.kind = .taskExited ∧ evExit1.containerIndex = 1 ∧ evExit1.exitCode = 1 ∧
      let sRun := run spec evsStart
      let sMid := applyEvent spec sRun evExit0
      let sBo := applyEvent spec sMid evExit1
      let sReady := evsClean.foldl (applyEvent spec) sBo
      let sC0 := evsC0.foldl (applyEvent spec) sReady
      let sC1 := evsC1.foldl (applyEvent spec) sC0
      let sT0 := evsT0.foldl (applyEvent spec) sC1
      let sEnd := evsT1.foldl (applyEvent spec) sT0
      sMid.phase = .running ∧
      sBo.phase = .backoff ∧ sBo.restartCount = 1 ∧
      nextStep spec sReady tReady = .createContainer 0 ∧
      nextStep spec sC0 tReady = .createContainer 1 ∧
      nextStep spec sC1 tReady = .startTask 0 ∧
      nextStep spec sT0 tReady = .startTask 1 ∧
      sEnd.phase = .running ∧
      sEnd.restartCount = 1 ∧
      sEnd.containers.length = 2 ∧
      (∀ c ∈ sEnd.containers, c.taskRunning = true)) := by
  sorry

end Nayutar.Node
