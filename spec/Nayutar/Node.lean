set_option autoImplicit false

namespace Nayutar.Node

/-- Restart policy controlling whether a unit restarts after a container task exits. -/
inductive RestartPolicy where
  | never
  | onFailure
  | always
  deriving Repr, DecidableEq

/-- Whether a task exiting with `exitCode` triggers a unit restart under `policy`. -/
def shouldRestart (policy : RestartPolicy) (exitCode : Nat) : Bool :=
  match policy with
  | .always => true
  | .onFailure => exitCode != 0
  | .never => false

/-- Default retry cap after an initial `deleteTask` failure (5 total attempts). -/
def defaultDeleteTaskMaxRetries : Nat := 4

/-- Default initial backoff delay in milliseconds before retrying `deleteTask`. -/
def defaultDeleteTaskBackoffBaseMs : Nat := 100

/-- Default maximum backoff delay in milliseconds between `deleteTask` retries. -/
def defaultDeleteTaskBackoffMaxMs : Nat := 1600

/-- Immutable lifecycle parameters for one multi-container unit in integer milliseconds.
Zero values for `deleteTaskMaxRetries`, `deleteTaskBackoffBaseMs`, and `deleteTaskBackoffMaxMs`
resolve to `defaultDeleteTaskMaxRetries`, `defaultDeleteTaskBackoffBaseMs`, and
`defaultDeleteTaskBackoffMaxMs`. -/
structure Spec where
  restartPolicy : RestartPolicy
  stopGraceMs : Nat
  backoffBaseMs : Nat
  backoffMaxMs : Nat
  backoffResetMs : Nat
  cniCount : Nat
  containerCount : Nat
  deleteTaskMaxRetries : Nat := 0
  deleteTaskBackoffBaseMs : Nat := 0
  deleteTaskBackoffMaxMs : Nat := 0
  deriving Repr, DecidableEq

/-- Effective retry cap for `deleteTask`, mapping `0` to `defaultDeleteTaskMaxRetries`. -/
def Spec.effectiveDeleteTaskMaxRetries (spec : Spec) : Nat :=
  if spec.deleteTaskMaxRetries == 0 then defaultDeleteTaskMaxRetries
  else spec.deleteTaskMaxRetries

/-- Effective initial backoff (ms) for `deleteTask`, mapping `0` to `defaultDeleteTaskBackoffBaseMs`. -/
def Spec.effectiveDeleteTaskBackoffBaseMs (spec : Spec) : Nat :=
  if spec.deleteTaskBackoffBaseMs == 0 then defaultDeleteTaskBackoffBaseMs
  else spec.deleteTaskBackoffBaseMs

/-- Effective maximum backoff (ms) for `deleteTask`, mapping `0` to `defaultDeleteTaskBackoffMaxMs`. -/
def Spec.effectiveDeleteTaskBackoffMaxMs (spec : Spec) : Nat :=
  if spec.deleteTaskBackoffMaxMs == 0 then defaultDeleteTaskBackoffMaxMs
  else spec.deleteTaskBackoffMaxMs

/-- Minimum of two natural numbers. -/
def natMin (a b : Nat) : Nat :=
  if a ≤ b then a else b

/-- Saturating exponential doubling loop bounded by `maxMs`. -/
def backoffLoop (maxMs : Nat) : Nat → Nat → Nat
  | 0, d => d
  | k + 1, d =>
    if d ≥ maxMs then maxMs
    else backoffLoop maxMs k (natMin maxMs (d * 2))

/-- Saturating integer exponential backoff `min(maxMs, baseMs * 2^attempt)`. -/
def backoffMs (baseMs maxMs attempt : Nat) : Nat :=
  if baseMs == 0 || maxMs == 0 then 0
  else backoffLoop maxMs attempt (natMin baseMs maxMs)

/-- Lifecycle phase of one unit. -/
inductive Phase where
  | init
  | starting
  | running
  | backoff
  | rollingBack
  | stopping
  | stopped
  | teardownFailed
  deriving Repr, DecidableEq

/-- Whether `p` is a terminal absorbing phase (`stopped` or `teardownFailed`). -/
def isTerminalPhase : Phase → Bool
  | .stopped | .teardownFailed => true
  | _ => false

/-- Whether `p` is a teardown phase (`stopping` or `rollingBack`). -/
def isTeardownPhase : Phase → Bool
  | .stopping | .rollingBack => true
  | _ => false

/-- Whether `p` is a teardown or backoff phase (`stopping`, `rollingBack`, or `backoff`). -/
def isTeardownOrBackoff : Phase → Bool
  | .stopping | .rollingBack | .backoff => true
  | _ => false

/-- Per-container lifecycle resources and exit observation for one peer slot. -/
structure ContainerSlot where
  imageReady : Bool := false
  containerCreated : Bool := false
  taskCreated : Bool := false
  taskRunning : Bool := false
  stopSent : Bool := false
  killSent : Bool := false
  hasExited : Bool := false
  lastExitCode : Nat := 0
  stopSentAtMs : Nat := 0
  taskDeleteAttempts : Nat := 0
  taskDeleteRetryAtMs : Nat := 0
  deriving Repr, DecidableEq

/-- Whether zero external resources are held by one container slot. -/
def ContainerSlot.resourcesEmpty (c : ContainerSlot) : Bool :=
  !c.imageReady &&
  !c.containerCreated &&
  !c.taskCreated &&
  !c.taskRunning &&
  !c.stopSent &&
  !c.killSent

/-- Complete pure lifecycle state of one multi-container unit. -/
structure State where
  phase : Phase := .init
  desiredRunning : Bool := false
  netnsCreated : Bool := false
  cniAdded : Nat := 0
  containers : List ContainerSlot := []
  failed : Bool := false
  cleanupErrors : Nat := 0
  restartCount : Nat := 0
  backoffAttempt : Nat := 0
  hasExited : Bool := false
  lastExitCode : Nat := 0
  exitRecordedForCycle : Bool := false
  startedAtMs : Nat := 0
  nextStartAtMs : Nat := 0
  deriving Repr, DecidableEq

/-- Initial idle unit state with `containerCount` empty peer container slots. -/
def initState (containerCount : Nat) : State :=
  { containers := List.replicate containerCount {} }

/-- Whether zero external resources are held by the unit and all of its container slots. -/
def resourcesEmpty (s : State) : Bool :=
  !s.netnsCreated &&
  s.cniAdded == 0 &&
  s.containers.all ContainerSlot.resourcesEmpty

/-- Helper for `findFirstIdx`. -/
def findFirstIdxAux (p : ContainerSlot → Bool) : Nat → List ContainerSlot → Option Nat
  | _, [] => none
  | i, c :: rest => if p c then some i else findFirstIdxAux p (i + 1) rest

/-- Smallest index `i` in `cs` whose slot satisfies `p`, if any. -/
def findFirstIdx (cs : List ContainerSlot) (p : ContainerSlot → Bool) : Option Nat :=
  findFirstIdxAux p 0 cs

/-- Helper for `findLastIdx`. -/
def findLastIdxAux (p : ContainerSlot → Bool) : Nat → List ContainerSlot → Option Nat → Option Nat
  | _, [], best => best
  | i, c :: rest, best => findLastIdxAux p (i + 1) rest (if p c then some i else best)

/-- Largest index `i` in `cs` whose slot satisfies `p`, if any. -/
def findLastIdx (cs : List ContainerSlot) (p : ContainerSlot → Bool) : Option Nat :=
  findLastIdxAux p 0 cs none

/-- Update slot `idx` in `cs` with `f`; out-of-range indices leave `cs` unchanged. -/
def updateSlot : List ContainerSlot → Nat → (ContainerSlot → ContainerSlot) → List ContainerSlot
  | [], _, _ => []
  | c :: rest, 0, f => f c :: rest
  | c :: rest, idx + 1, f => c :: updateSlot rest idx f

/-- Clear `imageReady` on every slot that does not hold a created container. -/
def clearUncreatedImages (cs : List ContainerSlot) : List ContainerSlot :=
  cs.map fun c => if !c.containerCreated then { c with imageReady := false } else c

/-- Decidable resource dependency hierarchy check for one container slot. -/
def slotHierarchyOk (spec : Spec) (s : State) (c : ContainerSlot) : Bool :=
  (!c.killSent || c.stopSent) &&
  (!c.stopSent || c.taskCreated) &&
  (!c.taskRunning || c.taskCreated) &&
  (!c.taskCreated || c.containerCreated) &&
  (!c.containerCreated || c.imageReady) &&
  (!c.imageReady || (s.netnsCreated && s.cniAdded == spec.cniCount))

/-- Decidable check of the resource dependency hierarchy and phase invariant. -/
def wellFormed (spec : Spec) (s : State) : Bool :=
  let hier :=
    decide (spec.containerCount ≥ 1) &&
    (s.containers.length == spec.containerCount) &&
    s.containers.all (slotHierarchyOk spec s) &&
    decide (s.cniAdded ≤ spec.cniCount) &&
    (s.cniAdded == 0 || s.netnsCreated)
  let phaseOk :=
    match s.phase with
    | .init =>
      resourcesEmpty s && !s.desiredRunning &&
      s.containers.all (fun c => !c.hasExited)
    | .stopped =>
      resourcesEmpty s && !s.desiredRunning
    | .starting =>
      s.desiredRunning &&
      s.containers.all (fun c => (!c.taskCreated || c.taskRunning) && !c.hasExited) &&
      s.containers.any (fun c => !c.taskCreated)
    | .running =>
      s.containers.any (fun c => c.taskRunning) &&
      s.containers.all (fun c =>
        c.taskCreated && (c.taskRunning || (c.hasExited && c.lastExitCode == 0)))
    | .backoff =>
      s.desiredRunning &&
      s.containers.all (fun c => c.imageReady)
    | .stopping | .rollingBack =>
      !s.desiredRunning && s.netnsCreated
    | .teardownFailed =>
      !s.desiredRunning && s.failed && s.netnsCreated &&
      s.containers.all (fun c => !c.taskRunning) &&
      s.containers.any (fun c => c.taskCreated)
  hier && phaseOk

/-- Resource dependency hierarchy invariant for one container slot. -/
def SlotHierarchy (spec : Spec) (s : State) (c : ContainerSlot) : Prop :=
  (c.killSent = true → c.stopSent = true) ∧
  (c.stopSent = true → c.taskCreated = true) ∧
  (c.taskRunning = true → c.taskCreated = true) ∧
  (c.taskCreated = true → c.containerCreated = true) ∧
  (c.containerCreated = true → c.imageReady = true) ∧
  (c.imageReady = true → s.netnsCreated = true ∧ s.cniAdded = spec.cniCount)

/-- Resource dependency hierarchy invariant for the unit and all of its container slots. -/
def Hierarchy (spec : Spec) (s : State) : Prop :=
  spec.containerCount ≥ 1 ∧
  s.containers.length = spec.containerCount ∧
  (∀ c ∈ s.containers, SlotHierarchy spec s c) ∧
  s.cniAdded ≤ spec.cniCount ∧
  (s.cniAdded > 0 → s.netnsCreated = true)

/-- Full well-formedness invariant combining the resource hierarchy and phase constraints. -/
def WellFormed (spec : Spec) (s : State) : Prop :=
  Hierarchy spec s ∧
  match s.phase with
  | .init =>
      resourcesEmpty s = true ∧ s.desiredRunning = false ∧
      (∀ c ∈ s.containers, c.hasExited = false)
  | .stopped =>
      resourcesEmpty s = true ∧ s.desiredRunning = false
  | .starting =>
      s.desiredRunning = true ∧
      (∀ c ∈ s.containers, (c.taskCreated = true → c.taskRunning = true) ∧ c.hasExited = false) ∧
      (∃ c ∈ s.containers, c.taskCreated = false)
  | .running =>
      (∃ c ∈ s.containers, c.taskRunning = true) ∧
      (∀ c ∈ s.containers, c.taskCreated = true ∧
        (c.taskRunning = false → c.hasExited = true ∧ c.lastExitCode = 0))
  | .backoff =>
      s.desiredRunning = true ∧
      (∀ c ∈ s.containers, c.imageReady = true)
  | .stopping | .rollingBack =>
      s.desiredRunning = false ∧ s.netnsCreated = true
  | .teardownFailed =>
      s.desiredRunning = false ∧ s.failed = true ∧ s.netnsCreated = true ∧
      (∀ c ∈ s.containers, c.taskRunning = false) ∧
      (∃ c ∈ s.containers, c.taskCreated = true)

/-- Next external action selected by `nextStep`. -/
inductive Action where
  | none
  | wait (waitUntilMs : Nat)
  | createNetns
  | addCNI (cniIndex : Nat)
  | ensureImage (containerIndex : Nat)
  | createContainer (containerIndex : Nat)
  | startTask (containerIndex : Nat)
  | termTask (containerIndex : Nat)
  | killTask (containerIndex : Nat)
  | deleteTask (containerIndex : Nat)
  | deleteContainer (containerIndex : Nat)
  | delCNI (cniIndex : Nat)
  | removeNetns
  deriving Repr, DecidableEq

/-- Whether `nowMs` has reached or passed `sentAtMs + graceMs` without underflow. -/
def graceElapsed (nowMs sentAtMs graceMs : Nat) : Bool :=
  decide (nowMs ≥ sentAtMs ∧ nowMs - sentAtMs ≥ graceMs)

/-- Stop-task escalation sub-step (`SIGTERM` -> grace wait -> `SIGKILL`) for container `idx`. -/
def stopTaskAction (spec : Spec) (c : ContainerSlot) (idx nowMs : Nat) : Action :=
  if !c.stopSent then
    .termTask idx
  else if !c.killSent then
    if graceElapsed nowMs c.stopSentAtMs spec.stopGraceMs then
      .killTask idx
    else
      .wait (c.stopSentAtMs + spec.stopGraceMs)
  else
    .wait 0

/-- Delete-task retry sub-step (backoff wait or `deleteTask`) for container `idx`. -/
def deleteTaskAction (c : ContainerSlot) (idx nowMs : Nat) : Action :=
  if c.taskDeleteAttempts > 0 then
    if nowMs < c.taskDeleteRetryAtMs then
      .wait c.taskDeleteRetryAtMs
    else
      .deleteTask idx
  else
    .deleteTask idx

/-- Next external action required for `s` at monotonic timestamp `nowMs`. -/
def nextStep (spec : Spec) (s : State) (nowMs : Nat) : Action :=
  match s.phase with
  | .init | .stopped | .teardownFailed => .none
  | .running => .wait 0
  | .starting =>
    if !s.netnsCreated then .createNetns
    else if s.cniAdded < spec.cniCount then .addCNI s.cniAdded
    else
      match findFirstIdx s.containers (fun c => !c.imageReady) with
      | some idx => .ensureImage idx
      | none =>
        match findFirstIdx s.containers (fun c => !c.containerCreated) with
        | some idx => .createContainer idx
        | none =>
          match findFirstIdx s.containers (fun c => !c.taskCreated) with
          | some idx => .startTask idx
          | none => .wait 0
  | .backoff =>
    match findLastIdx s.containers (fun c => c.taskRunning) with
    | some idx =>
      match s.containers[idx]? with
      | some c => stopTaskAction spec c idx nowMs
      | none => .none
    | none =>
      match findLastIdx s.containers (fun c => c.taskCreated) with
      | some idx =>
        match s.containers[idx]? with
        | some c => deleteTaskAction c idx nowMs
        | none => .none
      | none =>
        match findLastIdx s.containers (fun c => c.containerCreated) with
        | some idx => .deleteContainer idx
        | none =>
          if nowMs < s.nextStartAtMs then .wait s.nextStartAtMs
          else if s.containers.isEmpty then .none
          else .createContainer 0
  | .stopping | .rollingBack =>
    match findLastIdx s.containers (fun c => c.taskRunning) with
    | some idx =>
      match s.containers[idx]? with
      | some c => stopTaskAction spec c idx nowMs
      | none => .none
    | none =>
      match findLastIdx s.containers (fun c => c.taskCreated) with
      | some idx =>
        match s.containers[idx]? with
        | some c => deleteTaskAction c idx nowMs
        | none => .none
      | none =>
        match findLastIdx s.containers (fun c => c.containerCreated) with
        | some idx => .deleteContainer idx
        | none =>
          if s.cniAdded > 0 then .delCNI (s.cniAdded - 1)
          else if s.netnsCreated then .removeNetns
          else .none

/-- Kind of discrete observation fed into `applyEvent`. -/
inductive EventKind where
  | startRequested
  | stopRequested
  | netnsCreated
  | netnsCreateFailed
  | cniAdded
  | cniAddFailed
  | imageReady
  | imageFailed
  | containerCreated
  | containerCreateFailed
  | taskStarted
  | taskStartFailed
  | termSent
  | killSent
  | taskExited
  | taskDeleted
  | containerDeleted
  | cniDeleted
  | netnsRemoved
  deriving Repr, DecidableEq

/-- One discrete observation fed into `applyEvent`. -/
structure Event where
  kind : EventKind
  nowMs : Nat := 0
  cniIndex : Nat := 0
  containerIndex : Nat := 0
  exitCode : Nat := 0
  ok : Bool := false
  taskCreated : Bool := false
  deriving Repr, DecidableEq

/-- Guard for creating container `idx` in initial startup or after backoff expires. -/
def canCreateContainer (spec : Spec) (s : State) (idx nowMs : Nat) : Bool :=
  if !s.netnsCreated || s.cniAdded != spec.cniCount ||
    !s.containers.all (fun c => c.imageReady && !c.taskCreated && !c.taskRunning) then
    false
  else if findFirstIdx s.containers (fun c => !c.containerCreated) != some idx then
    false
  else if s.phase == .starting then
    true
  else
    s.phase == .backoff && idx == 0 && s.containers.all (fun c => !c.containerCreated) &&
      decide (nowMs ≥ s.nextStartAtMs)

/-- Deterministic single-event transition; invalid or stale events are no-ops. -/
def applyEvent (spec : Spec) (s : State) (ev : Event) : State :=
  if isTerminalPhase s.phase then
    s
  else
    match ev.kind with
    | .startRequested =>
      if s.phase != .init || spec.containerCount == 0 ||
        s.containers.length != spec.containerCount then s
      else { s with desiredRunning := true, phase := .starting }
    | .stopRequested =>
      match s.phase with
      | .init =>
        { s with desiredRunning := false, phase := .stopped }
      | .starting =>
        if resourcesEmpty s then
          { s with desiredRunning := false, phase := .stopped }
        else
          { s with
            desiredRunning := false
            containers := clearUncreatedImages s.containers
            phase := .stopping
          }
      | .running =>
        { s with desiredRunning := false, phase := .stopping }
      | .backoff =>
        { s with
          desiredRunning := false
          containers := clearUncreatedImages s.containers
          phase := .stopping
        }
      | _ => s
    | .netnsCreated =>
      if s.phase != .starting || !resourcesEmpty s then s
      else { s with netnsCreated := true }
    | .netnsCreateFailed =>
      if s.phase != .starting || !resourcesEmpty s then s
      else { s with failed := true, desiredRunning := false, phase := .stopped }
    | .cniAdded =>
      if s.phase != .starting || !s.netnsCreated ||
        !s.containers.all ContainerSlot.resourcesEmpty then s
      else if decide (s.cniAdded ≥ spec.cniCount) || ev.cniIndex != s.cniAdded then s
      else { s with cniAdded := s.cniAdded + 1 }
    | .cniAddFailed =>
      if s.phase != .starting || !s.netnsCreated ||
        !s.containers.all ContainerSlot.resourcesEmpty then s
      else if decide (s.cniAdded ≥ spec.cniCount) || ev.cniIndex != s.cniAdded then s
      else
        { s with
          cniAdded := s.cniAdded + 1
          failed := true
          desiredRunning := false
          phase := .rollingBack
        }
    | .imageReady =>
      if s.phase != .starting || !s.netnsCreated || s.cniAdded != spec.cniCount ||
        !s.containers.all (fun c => !c.containerCreated && !c.taskCreated && !c.taskRunning) then s
      else if findFirstIdx s.containers (fun c => !c.imageReady) != some ev.containerIndex then s
      else
        { s with
          containers := updateSlot s.containers ev.containerIndex (fun c =>
            { c with imageReady := true })
        }
    | .imageFailed =>
      if s.phase != .starting || !s.netnsCreated || s.cniAdded != spec.cniCount ||
        !s.containers.all (fun c => !c.containerCreated && !c.taskCreated && !c.taskRunning) then s
      else if findFirstIdx s.containers (fun c => !c.imageReady) != some ev.containerIndex then s
      else
        { s with
          containers := clearUncreatedImages s.containers
          failed := true
          desiredRunning := false
          phase := .rollingBack
        }
    | .containerCreated =>
      if !canCreateContainer spec s ev.containerIndex ev.nowMs then s
      else
        let baseCs :=
          if s.phase == .backoff then
            s.containers.map (fun c => { c with hasExited := false, lastExitCode := 0 })
          else
            s.containers
        let cs' := updateSlot baseCs ev.containerIndex (fun c => { c with containerCreated := true })
        { s with
          containers := cs'
          hasExited := if s.phase == .backoff then false else s.hasExited
          lastExitCode := if s.phase == .backoff then 0 else s.lastExitCode
          exitRecordedForCycle := if s.phase == .backoff then false else s.exitRecordedForCycle
          phase := .starting
        }
    | .containerCreateFailed =>
      if !canCreateContainer spec s ev.containerIndex ev.nowMs then s
      else
        { s with
          containers := clearUncreatedImages s.containers
          failed := true
          desiredRunning := false
          phase := .rollingBack
        }
    | .taskStarted =>
      if s.phase != .starting || !s.containers.all (fun c => c.containerCreated) then s
      else if findFirstIdx s.containers (fun c => !c.taskCreated) != some ev.containerIndex then s
      else
        match s.containers[ev.containerIndex]? with
        | none => s
        | some c =>
          if c.taskRunning then s
          else
            let cs' := updateSlot s.containers ev.containerIndex (fun slot =>
              { slot with taskCreated := true, taskRunning := true })
            if cs'.all (fun slot => slot.taskCreated) then
              let attempt' := if s.restartCount > 0 then s.backoffAttempt + 1 else s.backoffAttempt
              { s with
                containers := cs'
                backoffAttempt := attempt'
                startedAtMs := ev.nowMs
                exitRecordedForCycle := false
                phase := .running
              }
            else
              { s with containers := cs' }
    | .taskStartFailed =>
      if s.phase != .starting || !s.containers.all (fun c => c.containerCreated) then s
      else if findFirstIdx s.containers (fun c => !c.taskCreated) != some ev.containerIndex then s
      else
        match s.containers[ev.containerIndex]? with
        | none => s
        | some c =>
          if c.taskRunning then s
          else if ev.taskCreated then
            { s with
              containers := updateSlot s.containers ev.containerIndex (fun slot =>
                { slot with taskCreated := true })
              failed := true
              desiredRunning := false
              phase := .rollingBack
            }
          else
            { s with failed := true, desiredRunning := false, phase := .rollingBack }
    | .termSent =>
      if !isTeardownOrBackoff s.phase then s
      else if findLastIdx s.containers (fun c => c.taskRunning) != some ev.containerIndex then s
      else
        match s.containers[ev.containerIndex]? with
        | none => s
        | some c =>
          if !c.taskRunning || c.stopSent then s
          else
            { s with
              containers := updateSlot s.containers ev.containerIndex (fun slot =>
                { slot with stopSent := true, stopSentAtMs := ev.nowMs })
            }
    | .killSent =>
      if !isTeardownOrBackoff s.phase then s
      else if findLastIdx s.containers (fun c => c.taskRunning) != some ev.containerIndex then s
      else
        match s.containers[ev.containerIndex]? with
        | none => s
        | some c =>
          if !c.taskRunning || !c.stopSent || c.killSent then s
          else if !graceElapsed ev.nowMs c.stopSentAtMs spec.stopGraceMs then s
          else
            { s with
              containers := updateSlot s.containers ev.containerIndex (fun slot =>
                { slot with killSent := true })
            }
    | .taskExited =>
      match s.containers[ev.containerIndex]? with
      | none => s
      | some c =>
        if !c.taskRunning then s
        else
          let cs' := updateSlot s.containers ev.containerIndex (fun slot =>
            { slot with taskRunning := false, hasExited := true, lastExitCode := ev.exitCode })
          match s.phase with
          | .starting =>
            { s with
              containers := clearUncreatedImages cs'
              hasExited := true
              lastExitCode := ev.exitCode
              exitRecordedForCycle := true
              failed := true
              desiredRunning := false
              phase := .rollingBack
            }
          | .running =>
            if s.desiredRunning && shouldRestart spec.restartPolicy ev.exitCode then
              let attempt' :=
                if graceElapsed ev.nowMs s.startedAtMs spec.backoffResetMs then 0
                else s.backoffAttempt
              let delay := backoffMs spec.backoffBaseMs spec.backoffMaxMs attempt'
              { s with
                containers := cs'
                hasExited := true
                lastExitCode := ev.exitCode
                exitRecordedForCycle := true
                backoffAttempt := attempt'
                nextStartAtMs := ev.nowMs + delay
                restartCount := s.restartCount + 1
                phase := .backoff
              }
            else if ev.exitCode != 0 then
              { s with
                containers := cs'
                hasExited := true
                lastExitCode := ev.exitCode
                exitRecordedForCycle := true
                desiredRunning := false
                phase := .stopping
              }
            else if cs'.any (fun slot => slot.taskRunning) then
              { s with containers := cs' }
            else
              { s with
                containers := cs'
                hasExited := true
                lastExitCode := 0
                exitRecordedForCycle := true
                desiredRunning := false
                phase := .stopping
              }
          | .stopping | .rollingBack | .backoff =>
            if s.exitRecordedForCycle then
              { s with containers := cs' }
            else if ev.exitCode != 0 then
              { s with
                containers := cs'
                hasExited := true
                lastExitCode := ev.exitCode
                exitRecordedForCycle := true
              }
            else
              { s with
                containers := cs'
                hasExited := true
                lastExitCode := 0
              }
          | .init | .stopped | .teardownFailed => s
    | .taskDeleted =>
      if !isTeardownOrBackoff s.phase then s
      else if s.containers.any (fun c => c.taskRunning) then s
      else if findLastIdx s.containers (fun c => c.taskCreated) != some ev.containerIndex then s
      else if ev.ok then
        { s with
          containers := updateSlot s.containers ev.containerIndex (fun slot =>
            { slot with
              taskCreated := false
              stopSent := false
              killSent := false
              taskDeleteAttempts := 0
              taskDeleteRetryAtMs := 0
            })
        }
      else
        match s.containers[ev.containerIndex]? with
        | none => s
        | some c =>
          if c.taskDeleteAttempts + 1 ≤ spec.effectiveDeleteTaskMaxRetries then
            { s with
              containers := updateSlot s.containers ev.containerIndex (fun slot =>
                { slot with
                  taskDeleteAttempts := c.taskDeleteAttempts + 1
                  taskDeleteRetryAtMs := ev.nowMs +
                    backoffMs spec.effectiveDeleteTaskBackoffBaseMs
                      spec.effectiveDeleteTaskBackoffMaxMs c.taskDeleteAttempts
                })
              cleanupErrors := s.cleanupErrors + 1
            }
          else
            { s with
              containers := updateSlot s.containers ev.containerIndex (fun slot =>
                { slot with
                  taskDeleteAttempts := c.taskDeleteAttempts + 1
                  taskDeleteRetryAtMs := 0
                })
              cleanupErrors := s.cleanupErrors + 1
              failed := true
              desiredRunning := false
              phase := .teardownFailed
            }
    | .containerDeleted =>
      if !isTeardownOrBackoff s.phase then s
      else if s.containers.any (fun c => c.taskRunning || c.taskCreated) then s
      else if findLastIdx s.containers (fun c => c.containerCreated) != some ev.containerIndex then s
      else
        { s with
          containers := updateSlot s.containers ev.containerIndex (fun slot =>
            { slot with
              containerCreated := false
              imageReady := if isTeardownPhase s.phase then false else slot.imageReady
            })
          cleanupErrors := if ev.ok then s.cleanupErrors else s.cleanupErrors + 1
        }
    | .cniDeleted =>
      if !isTeardownPhase s.phase then s
      else if !s.containers.all ContainerSlot.resourcesEmpty then s
      else if s.cniAdded == 0 || ev.cniIndex != s.cniAdded - 1 then s
      else
        { s with
          cniAdded := s.cniAdded - 1
          cleanupErrors := if ev.ok then s.cleanupErrors else s.cleanupErrors + 1
        }
    | .netnsRemoved =>
      if !isTeardownPhase s.phase then s
      else if !s.containers.all ContainerSlot.resourcesEmpty then s
      else if s.cniAdded != 0 || !s.netnsCreated then s
      else
        { s with
          netnsCreated := false
          cleanupErrors := if ev.ok then s.cleanupErrors else s.cleanupErrors + 1
          phase := .stopped
        }

/-- Fold a list of events starting from `initState spec.containerCount`. -/
def run (spec : Spec) (evs : List Event) : State :=
  evs.foldl (applyEvent spec) (initState spec.containerCount)

end Nayutar.Node
