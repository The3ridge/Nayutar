import Nayutar.Proofs.Esr.Guarantee

set_option autoImplicit false

open Nayutar.Temporal

namespace Nayutar.Esr.ProofClosed

open Nayutar.Esr.ProofBase ProofGuar

/-! ### Section 1: Trace, Fairness, and Snapshot-Interval Utilities -/

private structure ClosedFair (cfg : ClusterConfig) (tr : Trace ClusterState) : Prop where
  hNext : always (liftAction (Next cfg)) tr
  hWlR  : weakFairness (wlRestartStep cfg) tr
  hPlR  : weakFairness (plRestartStep cfg) tr
  hWlSW : weakFairness (wlSyncWlStep cfg) tr
  hWlSU : weakFairness (wlSyncUnitsStep cfg) tr
  hPlSU : weakFairness (plSyncUnitsStep cfg) tr
  hPlSN : weakFairness (plSyncNodesStep cfg) tr
  hWlSt : weakFairness (wlStartStep cfg) tr
  hWlRd : weakFairness (wlReadStep cfg) tr
  hWlWr : weakFairness (wlWriteStep cfg) tr
  hPlSt : weakFairness (plStartStep cfg) tr
  hPlRd : weakFairness (plReadStep cfg) tr
  hPlWr : weakFairness (plWriteStep cfg) tr

private theorem closedFair_suffix {cfg : ClusterConfig} {tr : Trace ClusterState}
    (hf : ClosedFair cfg tr) (k : Nat) : ClosedFair cfg (suffix tr k) :=
  ⟨always_suffix hf.hNext k,
   weakFairness_suffix hf.hWlR k,
   weakFairness_suffix hf.hPlR k,
   weakFairness_suffix hf.hWlSW k,
   weakFairness_suffix hf.hWlSU k,
   weakFairness_suffix hf.hPlSU k,
   weakFairness_suffix hf.hPlSN k,
   weakFairness_suffix hf.hWlSt k,
   weakFairness_suffix hf.hWlRd k,
   weakFairness_suffix hf.hWlWr k,
   weakFairness_suffix hf.hPlSt k,
   weakFairness_suffix hf.hPlRd k,
   weakFairness_suffix hf.hPlWr k⟩

private theorem eventually_always_shift {S : Type} {Q : TempPred S} {tr : Trace S} {k : Nat}
    (h : eventually (always Q) (suffix tr k)) :
    eventually (always Q) tr := by
  obtain ⟨j, hj⟩ := h
  rw [suffix_suffix] at hj
  exact ⟨k + j, hj⟩

private theorem leadsTo_or_trans {S : Type} {P Q R E : S → Prop} {tr : Trace S}
    (h1 : leadsTo (liftState P) (liftState (fun s => Q s ∨ E s)) tr)
    (h2 : leadsTo (liftState Q) (liftState (fun s => R s ∨ E s)) tr) :
    leadsTo (liftState P) (liftState (fun s => R s ∨ E s)) tr :=
  leadsTo_trans h1 (leadsTo_disj h2 (leadsTo_of_entails (fun _ hE => Or.inr hE)))

private theorem leadsTo_or_finish {S : Type} {P Q E : S → Prop} {tr : Trace S}
    (h1 : leadsTo (liftState P) (liftState (fun s => Q s ∨ E s)) tr)
    (h2 : leadsTo (liftState Q) (liftState E) tr) :
    leadsTo (liftState P) (liftState E) tr :=
  leadsTo_trans h1 (leadsTo_disj h2 (leadsTo_refl (liftState E) tr))

private theorem leadsTo_apply_zero {S : Type} {P : S → Prop} {Q : TempPred S} {tr : Trace S}
    (hLead : leadsTo (liftState P) Q tr) (h0 : P (tr 0)) :
    eventually Q tr := by
  have h := hLead 0 (by rw [suffix_zero]; exact h0)
  rw [suffix_zero] at h
  exact h

private theorem nat_bne_self (n : Nat) : (n != n) = false := by
  simp [bne]

private theorem str_bne_self (x : String) : (x != x) = false := by
  simp [bne]

private theorem str_beq_empty_of_ne {x : String} (h : x ≠ "") : (x == "") = false := by
  cases h0 : (x == "")
  · rfl
  · exact False.elim (h (beq_iff_eq.mp h0))

private theorem nat_beq_zero_of_pos {n : Nat} (h : 1 ≤ n) : (n == 0) = false := by
  cases n with
  | zero => omega
  | succ _ => rfl

/-- Holds when every recorded store snapshot at revision `r` with `p ≤ r ≤ s.rev` satisfies `P`. -/
def SnapPropSince (P : StoreSnap → Prop) (p : Nat) (s : ClusterState) : Prop :=
  baseRev s ≤ p ∧ p ≤ s.rev ∧
  ∀ r, p ≤ r → r ≤ s.rev → P (snapAt s r)

theorem snapPropSince_init {cfg : ClusterConfig} {P : StoreSnap → Prop} {s : ClusterState}
    (hHist : HistoryWellFormed cfg s) (hP : P (currentStoreSnap s)) :
    SnapPropSince P s.rev s := by
  refine ⟨historyWellFormed_baseRev_le_rev hHist, Nat.le_refl _, fun r hLo hHi => ?_⟩
  have hEq : r = s.rev := by omega
  rw [hEq, snapAt_rev hHist]
  exact hP

theorem next_history_step {cfg : ClusterConfig} {s s' : ClusterState}
    (hHist : HistoryWellFormed cfg s) (hNext : Next cfg s s') :
    HistoryExtends s s' ∧ (s'.rev = s.rev ∨ s'.rev = s.rev + 1) := by
  rcases hNext with (hStut | hFault) | hWl | hPl
  · rw [hStut]
    exact ⟨historyExtends_refl s, Or.inl rfl⟩
  · cases hFault with
    | crashWl _ => exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    | crashPl _ => exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    | rewindCache slot _ _ _ _ =>
      cases slot <;> exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    | mutateDesired _ _ _ _ _ _ _ =>
      exact ⟨historyExtends_commitStore hHist, Or.inr rfl⟩
    | deleteWorkload _ _ _ =>
      exact ⟨historyExtends_commitStore hHist, Or.inr rfl⟩
    | recreateWorkload _ _ _ _ _ _ _ =>
      exact ⟨historyExtends_commitStore hHist, Or.inr rfl⟩
    | stopFaults _ => exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
  · rcases hWl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, rfl⟩ |
        (⟨_, _, _, rfl⟩ | ⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩) | ⟨_, _, act, _, _, _, hBody⟩ |
        ⟨_, _, ⟨_, rfl⟩ | ⟨_, act, _, _, _, _, _, rfl | ⟨sApp, hApp, rfl⟩⟩⟩
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · cases hApp : applyWorkloadAction s act with
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        obtain ⟨hRev', hHist', _⟩ := applyWorkloadAction_props hApp
        exact ⟨historyExtends_of_append hHist (by show s.rev < sApp.rev; omega)
                 (by show sApp.history = s.history ++ [(sApp.rev, currentStoreSnap sApp)]; rw [hRev']; exact hHist'),
               Or.inr hRev'⟩
      | none =>
        simp only [hApp] at hBody
        split at hBody <;> split at hBody <;> (subst hBody; exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩)
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · obtain ⟨hRev', hHist', _⟩ := applyWorkloadAction_props hApp
      exact ⟨historyExtends_of_append hHist (by show s.rev < sApp.rev; omega)
               (by show sApp.history = s.history ++ [(sApp.rev, currentStoreSnap sApp)]; rw [hRev']; exact hHist'),
             Or.inr hRev'⟩
  · rcases hPl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩ |
        (⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩) | ⟨_, _, _, act, _, _, _, hBody⟩ |
        ⟨_, _, ⟨_, rfl⟩ | ⟨_, _, act, _, _, _, _, _, rfl | ⟨sApp, hApp, rfl⟩⟩⟩
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · cases hApp : applyPlacementAction s act with
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        obtain ⟨hRev', hHist', _⟩ := applyPlacementAction_props hApp
        exact ⟨historyExtends_of_append hHist (by show s.rev < sApp.rev; omega)
                 (by show sApp.history = s.history ++ [(sApp.rev, currentStoreSnap sApp)]; rw [hRev']; exact hHist'),
               Or.inr hRev'⟩
      | none =>
        simp only [hApp] at hBody
        split at hBody <;> (subst hBody; exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩)
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
    · obtain ⟨hRev', hHist', _⟩ := applyPlacementAction_props hApp
      exact ⟨historyExtends_of_append hHist (by show s.rev < sApp.rev; omega)
               (by show sApp.history = s.history ++ [(sApp.rev, currentStoreSnap sApp)]; rw [hRev']; exact hHist'),
             Or.inr hRev'⟩

theorem snapPropSince_step {cfg : ClusterConfig} {P : StoreSnap → Prop} {p : Nat}
    {s s' : ClusterState}
    (hHist : HistoryWellFormed cfg s)
    (hHist' : HistoryWellFormed cfg s')
    (hNext : Next cfg s s')
    (hSP : SnapPropSince P p s)
    (hP' : P (currentStoreSnap s')) :
    SnapPropSince P p s' := by
  obtain ⟨hExt, hRevStep⟩ := next_history_step hHist hNext
  obtain ⟨hBase, hpRev, hAll⟩ := hSP
  refine ⟨by rw [hExt.2.1]; exact hBase, Nat.le_trans hpRev hExt.1, fun r hLo hHi => ?_⟩
  by_cases hLe : r ≤ s.rev
  · rw [hExt.2.2 r (Nat.le_trans hBase hLo) hLe]
    exact hAll r hLo hLe
  · have hrEq : r = s'.rev := by
      rcases hRevStep with hEq | hSucc <;> omega
    rw [hrEq, snapAt_rev hHist']
    exact hP'

/-! ### Section 2: Post-Quiescence Frame Lemmas and Stage Invariants -/

private theorem applyWorkloadAction_preserves_wl_inputs {s sApp : ClusterState} {act : Action}
    (hApp : applyWorkloadAction s act = some sApp) :
    (∀ wl, s.workload = some wl → ∃ wl', sApp.workload = some wl' ∧
      wl'.name = wl.name ∧ wl'.uid = wl.uid ∧ wl'.generation = wl.generation ∧ wl'.spec = wl.spec) ∧
    (s.workload = none → sApp.workload = none) ∧
    sApp.nodes = s.nodes := by
  have hNodes := (applyWorkloadAction_props hApp).2.2.2.1
  by_cases hk : act.kind = .updateStatus
  · unfold applyWorkloadAction at hApp
    simp only [hk] at hApp
    cases hSWl : s.workload with
    | none => simp only [hSWl] at hApp; cases hApp
    | some wl =>
      cases hst : act.workloadStatus with
      | none => simp only [hSWl, hst] at hApp; cases hApp
      | some st =>
        simp only [hSWl, hst] at hApp
        split at hApp
        · cases hApp
        · cases hApp
          refine ⟨fun wl1 h1 => ?_, (fun h => by cases h), rfl⟩
          cases h1
          exact ⟨_, rfl, rfl, rfl, rfl, rfl⟩
  · have hWl := applyWorkloadAction_workload_eq_of_ne_updateStatus hk hApp
    exact ⟨fun wl h => ⟨wl, hWl.trans h, rfl, rfl, rfl, rfl⟩,
           fun h => hWl.trans h, hNodes⟩

private theorem applyWorkloadAction_updateStatus_props {s sApp : ClusterState} {act : Action}
    {wl : WorkloadItem} {st : WorkloadStatus}
    (hSWl : s.workload = some wl)
    (hk : act.kind = .updateStatus)
    (hst : act.workloadStatus = some st)
    (hApp : applyWorkloadAction s act = some sApp) :
    sApp.workload = some { wl with revision := s.rev + 1, status := st, hasStatus := true } ∧
    sApp.units = s.units ∧
    sApp.nodes = s.nodes := by
  unfold applyWorkloadAction at hApp
  simp only [hk, hSWl, hst] at hApp
  split at hApp
  · cases hApp
  · cases hApp
    exact ⟨rfl, rfl, rfl⟩

private theorem next_post_quiescence_inputs_frame {cfg : ClusterConfig} {s s' : ClusterState}
    (hF : s.faultsStopped = true) (hNext : Next cfg s s') :
    (∀ wl, s.workload = some wl → ∃ wl', s'.workload = some wl' ∧
      wl'.name = wl.name ∧ wl'.uid = wl.uid ∧ wl'.generation = wl.generation ∧ wl'.spec = wl.spec) ∧
    (s.workload = none → s'.workload = none) ∧
    s'.nodes = s.nodes := by
  have hRefl : (∀ wl, s.workload = some wl → ∃ wl', s.workload = some wl' ∧
      wl'.name = wl.name ∧ wl'.uid = wl.uid ∧ wl'.generation = wl.generation ∧ wl'.spec = wl.spec) ∧
      (s.workload = none → s.workload = none) ∧ s.nodes = s.nodes :=
    ⟨fun wl h => ⟨wl, h, rfl, rfl, rfl, rfl⟩, id, rfl⟩
  rcases hNext with hCom | hWl | hPl
  · rw [commonStep_post_quiescence_eq hF hCom]; exact hRefl
  · rcases hWl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, rfl⟩ |
        (⟨_, _, _, rfl⟩ | ⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩) | ⟨_, _, act, _, _, _, hBody⟩ | hFail
    · exact hRefl
    · exact hRefl
    · exact hRefl
    · exact hRefl
    · exact hRefl
    · exact hRefl
    · exact hRefl
    · cases hApp : applyWorkloadAction s act with
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        obtain ⟨a, b, c⟩ := applyWorkloadAction_preserves_wl_inputs hApp
        exact ⟨a, b, c⟩
      | none =>
        simp only [hApp] at hBody
        split at hBody <;> split at hBody <;> (subst hBody; exact hRefl)
    · have h1 := hFail.1; rw [hF] at h1; cases h1
  · rcases hPl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩ |
        (⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩) | ⟨_, _, _, act, _, _, _, hBody⟩ | hFail
    · exact hRefl
    · exact hRefl
    · exact hRefl
    · exact hRefl
    · exact hRefl
    · exact hRefl
    · cases hApp : applyPlacementAction s act with
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        obtain ⟨_, _, _, hWl, hNodes, _⟩ := applyPlacementAction_props hApp
        exact ⟨fun wl h => ⟨wl, (show sApp.workload = s.workload from hWl).trans h, rfl, rfl, rfl, rfl⟩,
               fun h => (show sApp.workload = s.workload from hWl).trans h, hNodes⟩
      | none =>
        simp only [hApp] at hBody
        split at hBody <;> (subst hBody; exact hRefl)
    · have h1 := hFail.1; rw [hF] at h1; cases h1

private theorem plRecomputeFrom_nodes {tenant : String} {baseU : UnitItem} {nodes : List NodeCandidate}
    {l : List Action} {b' : UnitItem} {n' : List NodeCandidate} {a' : Action} {r' : List Action}
    {ret' : Nat} {nr' : Bool}
    (h : plRecomputeFrom tenant baseU nodes l = .exec b' n' a' r' ret' nr') :
    n' = nodes := by
  induction l with
  | nil => simp only [plRecomputeFrom] at h; cases h
  | cons b rest ih =>
    unfold plRecomputeFrom at h
    cases hRec : reconcilePlacement { tenant := tenant, unit := baseU, nodes := nodes } with
    | error _ => simp only [hRec] at h; cases h
    | ok acts =>
      simp only [hRec] at h
      cases hFind : plFindActionOfKind b.kind acts with
      | some act' => simp only [hFind] at h; cases h; rfl
      | none => simp only [hFind] at h; exact ih h

def workloadDesiredStableCore (cfg : ClusterConfig) (d : DesiredWorkload) (s : ClusterState) : Prop :=
  CoreStoreWF cfg s ∧
  ∃ wl, s.workload = some wl ∧
    wl.name = d.name ∧
    wl.uid = d.uid ∧
    wl.generation = d.generation ∧
    wl.spec = d.spec ∧
    d.name = cfg.workloadName

def BaseQ (cfg : ClusterConfig) (d : DesiredWorkload) (ns : List NodeCandidate) (s : ClusterState) : Prop :=
  ClusterInv cfg s ∧
  workloadDesiredStableCore cfg d s ∧
  nodesStable ns s ∧
  s.faultsStopped = true

def S0Inv (cfg : ClusterConfig) (d : DesiredWorkload) (ns : List NodeCandidate) (s : ClusterState) : Prop :=
  BaseQ cfg d ns s ∧ s.wlCrashed = false ∧ s.plCrashed = false

def PInputs (d : DesiredWorkload) (ns : List NodeCandidate) (snap : StoreSnap) : Prop :=
  (∃ wl, snap.workload = some wl ∧
    wl.name = d.name ∧ wl.uid = d.uid ∧ wl.generation = d.generation ∧ wl.spec = d.spec) ∧
  snap.nodes = ns

def S0WithP0 (cfg : ClusterConfig) (d : DesiredWorkload) (ns : List NodeCandidate) (p0 : Nat)
    (s : ClusterState) : Prop :=
  S0Inv cfg d ns s ∧ SnapPropSince (PInputs d ns) p0 s

def S1aInv (cfg : ClusterConfig) (d : DesiredWorkload) (ns : List NodeCandidate) (p0 : Nat)
    (s : ClusterState) : Prop :=
  S0WithP0 cfg d ns p0 s ∧ p0 ≤ s.wlCacheWlRev ∧ p0 ≤ s.plCacheNodesRev

def wlPcInputCurrent (d : DesiredWorkload) (s : ClusterState) : Prop :=
  match s.wlPc with
  | .idle => True
  | .readingUnits wlOpt =>
    ∃ wl, wlOpt = some wl ∧ wl.name = d.name ∧ wl.uid = d.uid ∧ wl.generation = d.generation ∧ wl.spec = d.spec
  | .verifyingParent _ => True
  | .exec wlOpt _ _ _ _ =>
    ∃ wl, wlOpt = some wl ∧ wl.name = d.name ∧ wl.uid = d.uid ∧ wl.generation = d.generation ∧ wl.spec = d.spec

def plPcInputCurrent (ns : List NodeCandidate) (s : ClusterState) : Prop :=
  match s.plPc with
  | .idle => True
  | .readingNodes _ => True
  | .exec _ nodes _ _ _ _ => nodes = ns

def S1bInv (cfg : ClusterConfig) (d : DesiredWorkload) (ns : List NodeCandidate) (p0 : Nat)
    (s : ClusterState) : Prop :=
  S1aInv cfg d ns p0 s ∧ wlPcInputCurrent d s ∧ plPcInputCurrent ns s

def S2Inv (cfg : ClusterConfig) (d : DesiredWorkload) (ns : List NodeCandidate) (p0 : Nat)
    (s : ClusterState) : Prop :=
  S1bInv cfg d ns p0 s ∧
  workloadSpecRank d s.units = 0 ∧
  placementSpecRank ns s.units = 0 ∧
  placementStatusRank ns s.units = 0

def S2Frozen (cfg : ClusterConfig) (d : DesiredWorkload) (ns : List NodeCandidate)
    (p0 p2 : Nat) (uStar : List UnitItem) (s : ClusterState) : Prop :=
  S2Inv cfg d ns p0 s ∧
  s.units = uStar ∧
  SnapPropSince (fun snap => snap.units = uStar) p2 s

def targetWlStatus (d : DesiredWorkload) (uStar : List UnitItem) : WorkloadStatus :=
  let wlStub : WorkloadItem := {
    name := d.name, uid := d.uid, generation := d.generation, revision := 0,
    spec := d.spec, status := settledEmptyWorkloadStatus 0, hasStatus := false
  }
  wlDesiredStatus wlStub ((collectOwnedUnits d.name uStar).filter (fun u => u.spec.ownerUid == d.uid)) false

def wlUnitsInputCurrent (d : DesiredWorkload) (uStar : List UnitItem) (s : ClusterState) : Prop :=
  match s.wlPc with
  | .idle => True
  | .readingUnits _ => True
  | .verifyingParent _ => False
  | .exec _ act rest _ _ =>
    (act.kind = .updateStatus ∧ act.workloadStatus = some (targetWlStatus d uStar)) ∧
    rest = []

def S3Inv (cfg : ClusterConfig) (d : DesiredWorkload) (ns : List NodeCandidate)
    (p0 p2 : Nat) (uStar : List UnitItem) (s : ClusterState) : Prop :=
  S2Frozen cfg d ns p0 p2 uStar s ∧
  p2 ≤ s.wlCacheUnitsRev ∧
  wlUnitsInputCurrent d uStar s

private theorem baseQ_step {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {s s' : ClusterState} (hNext : Next cfg s s') (hQ : BaseQ cfg d ns s) :
    BaseQ cfg d ns s' := by
  obtain ⟨hInv, ⟨_, wl, hSWl, hNm, hUid, hGen, hSp, hDName⟩, hNd, hF⟩ := hQ
  have hInv' := next_preserves_clusterInv hInv hNext
  have hFlags := next_post_quiescence_flags hF hNext
  obtain ⟨hWlFrame, _, hNodes⟩ := next_post_quiescence_inputs_frame hF hNext
  obtain ⟨wl', hSWl', hNm', hUid', hGen', hSp'⟩ := hWlFrame wl hSWl
  exact ⟨hInv', ⟨hInv'.1, wl', hSWl', hNm'.trans hNm, hUid'.trans hUid, hGen'.trans hGen, hSp'.trans hSp, hDName⟩,
    ⟨hNodes.trans hNd.1, hNd.2⟩, hFlags.1⟩

private theorem s0Inv_step {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {s s' : ClusterState} (hNext : Next cfg s s') (h0 : S0Inv cfg d ns s) :
    S0Inv cfg d ns s' := by
  have hFlags := next_post_quiescence_flags h0.1.2.2.2 hNext
  exact ⟨baseQ_step hNext h0.1, hFlags.2.1 h0.2.1, hFlags.2.2.1 h0.2.2⟩

private theorem s0WithP0_step {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {p0 : Nat} {s s' : ClusterState} (hNext : Next cfg s s') (h0 : S0WithP0 cfg d ns p0 s) :
    S0WithP0 cfg d ns p0 s' := by
  have hS0' := s0Inv_step hNext h0.1
  obtain ⟨_, wl', hSWl', hNm', hUid', hGen', hSp', _⟩ := hS0'.1.2.1
  have hP' : PInputs d ns (currentStoreSnap s') :=
    ⟨⟨wl', hSWl', hNm', hUid', hGen', hSp'⟩, hS0'.1.2.2.1.1⟩
  exact ⟨hS0', snapPropSince_step h0.1.1.1.2.1 hS0'.1.1.2.1 hNext h0.2 hP'⟩

private theorem s1aInv_step {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {p0 : Nat} {s s' : ClusterState} (hNext : Next cfg s s') (h1a : S1aInv cfg d ns p0 s) :
    S1aInv cfg d ns p0 s' := by
  have hFlags := next_post_quiescence_flags h1a.1.1.1.2.2.2 hNext
  exact ⟨s0WithP0_step hNext h1a.1,
    Nat.le_trans h1a.2.1 hFlags.2.2.2.1,
    Nat.le_trans h1a.2.2 hFlags.2.2.2.2.2.2⟩

private theorem s1aInv_wlCacheWl {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {p0 : Nat} {s : ClusterState} (h1a : S1aInv cfg d ns p0 s) :
    ∃ wl, wlCacheWl s = some wl ∧
      wl.name = d.name ∧ wl.uid = d.uid ∧ wl.generation = d.generation ∧ wl.spec = d.spec := by
  have hCB := h1a.1.1.1.1.2.2.2.1
  exact (h1a.1.2.2.2 s.wlCacheWlRev h1a.2.1 hCB.1.1.2).1

private theorem s1aInv_plCacheNodes {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {p0 : Nat} {s : ClusterState} (h1a : S1aInv cfg d ns p0 s) :
    plCacheNodes s = ns := by
  have hCB := h1a.1.1.1.1.2.2.2.1
  exact (h1a.1.2.2.2 s.plCacheNodesRev h1a.2.2 hCB.2.2.2).2

private theorem s1a_preserves_wlPcInputCurrent {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate} {p0 : Nat} {s s' : ClusterState}
    (hNext : Next cfg s s') (h1a : S1aInv cfg d ns p0 s) (hCur : wlPcInputCurrent d s) :
    wlPcInputCurrent d s' := by
  rcases next_post_quiescence_wlPc_cases h1a.1.1.1.2.2.2 hNext with hEq | hStart | hRead | hWrite
  · unfold wlPcInputCurrent at hCur ⊢; rw [hEq]; exact hCur
  · obtain ⟨_, _, _, rfl⟩ := hStart
    exact s1aInv_wlCacheWl h1a
  · rcases hRead with ⟨_, wlOpt, hPc, rfl⟩ | ⟨_, units, _, rfl⟩ | ⟨_, wlOpt, act, rest, retries, hPc, rfl⟩
    · unfold wlPcInputCurrent at hCur; rw [hPc] at hCur
      unfold wlPcInputCurrent
      cases reconcileWorkload { tenant := s.tenant, workloadName := s.workloadName, workload := wlOpt, units := wlCacheUnits s } with
      | error _ => trivial
      | ok acts =>
        cases hHas : wlHasDeleteOrphan acts
        · simp only [hHas, Bool.false_eq_true, ite_false]
          cases acts with
          | nil => trivial
          | cons _ _ => exact hCur
        · simp only [hHas, ite_true]
    · obtain ⟨_, liveWl, hSWl, hNm, hUid, hGen, hSp, _⟩ := h1a.1.1.1.2.1
      unfold wlPcInputCurrent
      cases reconcileWorkload { tenant := s.tenant, workloadName := s.workloadName, workload := s.workload, units := units } with
      | error _ => trivial
      | ok acts =>
        cases acts with
        | nil => trivial
        | cons _ _ => exact ⟨liveWl, hSWl, hNm, hUid, hGen, hSp⟩
    · unfold wlPcInputCurrent at hCur; rw [hPc] at hCur
      unfold wlPcInputCurrent
      cases wlRecomputeAction s.tenant s.workloadName wlOpt act s with
      | some _ => exact hCur
      | none =>
        cases rest with
        | nil => trivial
        | cons _ _ => exact hCur
  · obtain ⟨_, wlOpt, act, rest, retries, hPc, hBody⟩ := hWrite
    unfold wlPcInputCurrent at hCur; rw [hPc] at hCur
    cases hApp : applyWorkloadAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      unfold wlPcInputCurrent
      cases rest with
      | nil => trivial
      | cons _ _ => exact hCur
    | none =>
      simp only [hApp] at hBody
      split at hBody <;> split at hBody
      · subst hBody; unfold wlPcInputCurrent; cases rest with | nil => trivial | cons _ _ => exact hCur
      · subst hBody; unfold wlPcInputCurrent; dsimp only [decideRetry]
        by_cases hlt : retries < maxImmediateRetries
        · simp only [hlt, ite_true]; exact hCur
        · simp only [hlt, ite_false]
      · subst hBody; unfold wlPcInputCurrent; cases rest with | nil => trivial | cons _ _ => exact hCur
      · subst hBody; unfold wlPcInputCurrent; dsimp only [decideRetry]
        by_cases hlt : retries < maxImmediateRetries
        · simp only [hlt, ite_true]; exact hCur
        · simp only [hlt, ite_false]

private theorem s1a_preserves_plPcInputCurrent {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate} {p0 : Nat} {s s' : ClusterState}
    (hNext : Next cfg s s') (h1a : S1aInv cfg d ns p0 s) (hCur : plPcInputCurrent ns s) :
    plPcInputCurrent ns s' := by
  rcases next_post_quiescence_plPc_cases h1a.1.1.1.2.2.2 hNext with hEq | hStart | hRead | hWrite
  · unfold plPcInputCurrent at hCur ⊢; rw [hEq]; exact hCur
  · obtain ⟨_, _, _, _, _, _, _, rfl⟩ := hStart
    trivial
  · rcases hRead with ⟨_, u, _, rfl⟩ | ⟨_, baseU, nodes, act, rest, retries, hPc, rfl⟩
    · unfold plPcInputCurrent
      dsimp only
      cases reconcilePlacement { tenant := s.tenant, unit := u, nodes := plCacheNodes s } with
      | error _ => trivial
      | ok acts =>
        cases acts with
        | nil => trivial
        | cons _ _ => exact s1aInv_plCacheNodes h1a
    · unfold plPcInputCurrent at hCur; rw [hPc] at hCur
      unfold plPcInputCurrent
      dsimp only
      cases hFind : findUnit s.units act.object.name with
      | none => dsimp only
      | some cur =>
        dsimp only
        cases hRec : reconcilePlacement { tenant := s.tenant, unit := cur, nodes := nodes } with
        | error _ => dsimp only
        | ok acts =>
          dsimp only
          cases hFK : plFindActionOfKind act.kind acts with
          | some _ => dsimp only; exact hCur
          | none =>
            dsimp only
            cases hRe : plRecomputeFrom s.tenant cur nodes rest with
            | idle => dsimp only
            | readingNodes _ => dsimp only
            | exec b' n' a' r' ret' nr' =>
              dsimp only
              exact (plRecomputeFrom_nodes hRe).trans hCur
  · obtain ⟨_, baseU, nodes, act, rest, retries, hPc, hBody⟩ := hWrite
    unfold plPcInputCurrent at hCur; rw [hPc] at hCur
    cases hApp : applyPlacementAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      unfold plPcInputCurrent
      dsimp only
      cases hFind : findUnit sApp.units act.object.name with
      | none => dsimp only
      | some u' =>
        dsimp only
        cases hRe : plRecomputeFrom s.tenant u' nodes rest with
        | idle => dsimp only
        | readingNodes _ => dsimp only
        | exec b' n' a' r' ret' nr' =>
          dsimp only
          exact (plRecomputeFrom_nodes hRe).trans hCur
    | none =>
      simp only [hApp] at hBody
      split at hBody
      · subst hBody; trivial
      · subst hBody
        change plPcInputCurrent ns { s with
          plPc := if retries < maxImmediateRetries then .exec baseU nodes act rest (retries + 1) true else .idle,
          plRocRetries := s.plRocRetries + 1, lastActor := some .placement, lastRequest := some act.toRequest }
        by_cases hlt : retries < maxImmediateRetries
        · simp only [hlt, ite_true]; exact hCur
        · simp only [hlt, ite_false]; trivial

private theorem s1bInv_step {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {p0 : Nat} {s s' : ClusterState} (hNext : Next cfg s s') (h1b : S1bInv cfg d ns p0 s) :
    S1bInv cfg d ns p0 s' :=
  ⟨s1aInv_step hNext h1b.1,
   s1a_preserves_wlPcInputCurrent hNext h1b.1 h1b.2.1,
   s1a_preserves_plPcInputCurrent hNext h1b.1 h1b.2.2⟩

/-- Master S2 dichotomy: under `S1bInv`, every closed step either leaves `s.units` unchanged
    or strictly decreases the 3-tuple `(W, Ps, Pt)` in lexicographic order. -/
private theorem s1b_step_units_or_lex3_lt {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate} {p0 : Nat} {s s' : ClusterState}
    (hNext : Next cfg s s') (h1b : S1bInv cfg d ns p0 s) :
    s'.units = s.units ∨
    lex3Lt
      (workloadSpecRank d s'.units) (placementSpecMeasure ns s'.units) (placementStatusRank ns s'.units)
      (workloadSpecRank d s.units) (placementSpecMeasure ns s.units) (placementStatusRank ns s.units) := by
  obtain ⟨h1a, hWlCur, hPlCur⟩ := h1b
  obtain ⟨⟨⟨hInv, hDes, hNd, hF⟩, _, _⟩, _⟩ := h1a.1
  rcases hNext with hCom | hWl | hPl
  · rw [commonStep_post_quiescence_eq hF hCom]; exact Or.inl rfl
  · rcases hWl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, rfl⟩ |
        (⟨_, _, _, rfl⟩ | ⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩) | ⟨_, wl, act, rest, retries, hPc, hBody⟩ | hFail
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · cases hApp : applyWorkloadAction s act with
      | none =>
        simp only [hApp] at hBody
        split at hBody <;> split at hBody <;> (subst hBody; exact Or.inl rfl)
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        by_cases hk : act.kind = .updateStatus
        · have hU := applyWorkloadAction_units_eq_of_updateStatus hk hApp
          exact Or.inl hU
        · unfold wlPcInputCurrent at hWlCur; rw [hPc] at hWlCur
          obtain ⟨wl, rfl, hWlNm, hWlUid, _, hWlSp⟩ := hWlCur
          obtain ⟨_, liveWl, hSWl, _, hLiveUid, _, _, hDName⟩ := hDes
          have hWlPc := hInv.2.2.2.2.2.1
          unfold WlPcWellFormed at hWlPc; rw [hPc] at hWlPc
          have hOrph := wlActionWellFormed_deleteOrphanFresh_of_uidInv
            hWlPc.2.2.1 hInv.2.2.2.2.2.2.2.2 hSWl hLiveUid
          have hLt := applyWorkloadAction_specRank_lt hInv.1 hInv.2.1 hInv.2.2.1
            hDName hWlNm hWlUid hWlSp hWlPc.2.2.1 hOrph hk hApp
          exact Or.inr (Or.inl hLt)
    · have h1 := hFail.1; rw [hF] at h1; cases h1
  · rcases hPl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩ |
        (⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩) | ⟨_, baseU, nodes, act, rest, retries, hPc, hBody⟩ | hFail
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · cases hApp : applyPlacementAction s act with
      | none =>
        simp only [hApp] at hBody
        split at hBody <;> (subst hBody; exact Or.inl rfl)
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        unfold plPcInputCurrent at hPlCur; rw [hPc] at hPlCur
        subst hPlCur
        have hPlPc := hInv.2.2.2.2.2.2.1
        unfold PlPcWellFormed at hPlPc; rw [hPc] at hPlPc
        have hLt := applyPlacementAction_lex3_lt (d := d) hInv.1 hInv.2.1 hInv.2.2.1 hNd.2 hPlPc.2.2.1 hApp
        exact Or.inr hLt
    · have h1 := hFail.1; rw [hF] at h1; cases h1

private theorem lex3Lt_zero_false {a b c : Nat} (h : lex3Lt a b c 0 0 0) : False := by
  rcases h with h1 | ⟨_, h2⟩ | ⟨_, _, h3⟩ <;> omega

private theorem s2Inv_step_units_eq {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate} {p0 : Nat} {s s' : ClusterState}
    (hNext : Next cfg s s') (h2 : S2Inv cfg d ns p0 s) :
    s'.units = s.units := by
  rcases s1b_step_units_or_lex3_lt hNext h2.1 with hEq | hLt
  · exact hEq
  · have hPm0 : placementSpecMeasure ns s.units = 0 := (placementSpecMeasure_eq_zero_iff ns s.units).mpr h2.2.2.1
    rw [h2.2.1, hPm0, h2.2.2.2] at hLt
    exact False.elim (lex3Lt_zero_false hLt)

private theorem s2Inv_step {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate} {p0 : Nat} {s s' : ClusterState}
    (hNext : Next cfg s s') (h2 : S2Inv cfg d ns p0 s) :
    S2Inv cfg d ns p0 s' := by
  have hU := s2Inv_step_units_eq hNext h2
  exact ⟨s1bInv_step hNext h2.1, by rw [hU]; exact h2.2.1,
         by rw [hU]; exact h2.2.2.1, by rw [hU]; exact h2.2.2.2⟩

private theorem s2Frozen_step {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate} {p0 p2 : Nat} {uStar : List UnitItem} {s s' : ClusterState}
    (hNext : Next cfg s s') (h2f : S2Frozen cfg d ns p0 p2 uStar s) :
    S2Frozen cfg d ns p0 p2 uStar s' := by
  have hS2' := s2Inv_step hNext h2f.1
  have hUEq : s'.units = uStar := (s2Inv_step_units_eq hNext h2f.1).trans h2f.2.1
  exact ⟨hS2', hUEq, snapPropSince_step h2f.1.1.1.1.1.1.1.2.1 hS2'.1.1.1.1.1.1.2.1 hNext h2f.2.2 hUEq⟩

/-! ### Section 3: Pure Reconciler Enabledness and Action Success Lemmas -/

private theorem applyWorkloadAction_some_of_units_eq {s s' : ClusterState} {act : Action}
    (hNe : act.kind ≠ .updateStatus) (hU : s'.units = s.units)
    (hSome : ∃ sApp, applyWorkloadAction s act = some sApp) :
    ∃ sApp', applyWorkloadAction s' act = some sApp' := by
  obtain ⟨sApp, hApp⟩ := hSome
  unfold applyWorkloadAction at hApp ⊢
  rw [hU]
  cases hk : act.kind with
  | apply =>
    simp only [hk] at hApp ⊢
    cases hds : act.unitSpec with
    | none => simp only [hds] at hApp; cases hApp
    | some ds =>
      simp only [hds] at hApp ⊢
      split at hApp
      · rename_i h0
        simp only [h0, ite_true]
        cases hf : findUnit s.units act.object.name with
        | some _ => simp only [hf] at hApp; cases hApp
        | none => exact ⟨_, rfl⟩
      · cases hApp
  | prune =>
    simp only [hk] at hApp ⊢; cases hApp
  | delete | deleteOrphan =>
    simp only [hk] at hApp ⊢
    cases hzero : (act.expectedRev == 0 || act.expectedUid == "")
    · simp only [hzero, Bool.false_eq_true, ite_false] at hApp ⊢
      cases hf : findUnit s.units act.object.name with
      | none => simp only [hf] at hApp; cases hApp
      | some cur =>
        simp only [hf] at hApp ⊢
        cases hne : (cur.revision != act.expectedRev || cur.uid != act.expectedUid)
        · simp only [Bool.false_eq_true, ite_false]; exact ⟨_, rfl⟩
        · simp only [hne, ite_true] at hApp; cases hApp
    · simp only [hzero, ite_true] at hApp; cases hApp
  | updateStatus => exact False.elim (hNe hk)
  | patchStatus => simp only [hk] at hApp ⊢; cases hApp
  | applyExact =>
    simp only [hk] at hApp ⊢
    cases hds : act.unitSpec with
    | none => simp only [hds] at hApp; cases hApp
    | some ds =>
      simp only [hds] at hApp ⊢
      split at hApp
      · cases hApp
      · rename_i h0
        simp only [h0]
        cases hf : findUnit s.units act.object.name with
        | none => simp only [hf] at hApp; cases hApp
        | some cur =>
          simp only [hf] at hApp ⊢
          split at hApp
          · cases hApp
          · rename_i hRev; simp only [hRev]; exact ⟨_, rfl⟩

private theorem applyPlacementAction_some_of_units_eq {s s' : ClusterState} {act : Action}
    (hU : s'.units = s.units)
    (hSome : ∃ sApp, applyPlacementAction s act = some sApp) :
    ∃ sApp', applyPlacementAction s' act = some sApp' := by
  obtain ⟨sApp, hApp⟩ := hSome
  unfold applyPlacementAction at hApp ⊢
  rw [hU]
  cases hf : findUnit s.units act.object.name with
  | none => simp only [hf] at hApp; cases hApp
  | some cur =>
    simp only [hf] at hApp ⊢
    split at hApp
    · cases hApp
    · rename_i hRev
      simp only [hRev]
      cases hk : act.kind with
      | apply =>
        simp only [hk] at hApp ⊢
        cases hpl : act.placement with
        | none => simp only [hpl] at hApp; cases hApp
        | some _ => exact ⟨_, rfl⟩
      | prune => simp only [hk] at hApp ⊢; exact ⟨_, rfl⟩
      | delete => simp only [hk] at hApp ⊢; cases hApp
      | deleteOrphan => simp only [hk] at hApp ⊢; cases hApp
      | updateStatus => simp only [hk] at hApp ⊢; cases hApp
      | patchStatus => simp only [hk] at hApp ⊢; exact ⟨_, rfl⟩
      | applyExact => simp only [hk] at hApp ⊢; cases hApp

private theorem reconcileWorkload_head_spec_succeeds {cfg : ClusterConfig} {d : DesiredWorkload}
    {s : ClusterState} {wl : WorkloadItem}
    (hWf : CoreStoreWF cfg s)
    (hDName : d.name = cfg.workloadName)
    (hWlName : wl.name = d.name)
    (hWlUid : wl.uid = d.uid)
    (hWlUidNe : wl.uid ≠ "")
    (hWlSpec : wl.spec = d.spec)
    (hValidTpl : validUnitTemplate wl.spec.template = true)
    (hRankPos : 0 < workloadSpecRank d s.units) :
    ∃ act rest,
      reconcileWorkload { tenant := s.tenant, workloadName := s.workloadName, workload := some wl, units := s.units } = .ok (act :: rest) ∧
      act.kind ≠ .updateStatus ∧
      ∃ sApp, applyWorkloadAction s act = some sApp := by
  have hLab : isLabel s.tenant = true := by rw [hWf.1]; exact cfg.validTenant
  have hSub : isSubdomain s.workloadName = true := by rw [hWf.2.1]; exact cfg.validName
  have hNmEq : wl.name = s.workloadName := by rw [hWlName, hDName, hWf.2.1]
  have hNmBne : (wl.name != s.workloadName) = false := by rw [hNmEq]; exact str_bne_self _
  have hUidBeq : (wl.uid == "") = false := str_beq_empty_of_ne hWlUidNe
  have hnd : unitsNoDup s.units := hWf.2.2.2.1
  have hOwn : ∀ u, u ∈ s.units → u.spec.owner = [qualifiedWorkload, s.workloadName] := by
    intro u hu; rw [hWf.2.1]; exact (hWf.2.2.2.2 u hu).2.2.2.1
  have hp := collectOwnedUnits_props s.workloadName s.units hnd hOwn
  have hndC := collectOwnedUnits_nodup s.workloadName s.units hnd hOwn
  let allOwned := collectOwnedUnits s.workloadName s.units
  let owned := allOwned.filter (fun u => u.spec.ownerUid == wl.uid)
  let staleOwned := allOwned.filter (fun u => u.spec.ownerUid != wl.uid)
  have hRecEq : reconcileWorkload { tenant := s.tenant, workloadName := s.workloadName, workload := some wl, units := s.units } =
      .ok (wlUnitActs s.tenant wl owned staleOwned ++
           wlDeleteActs s.tenant wl owned ++
           wlOrphanDeleteActs s.tenant staleOwned ++
           wlStatusActs s.tenant wl owned
             (!(wlUnitActs s.tenant wl owned staleOwned).isEmpty ||
              !(wlDeleteActs s.tenant wl owned).isEmpty ||
              !(wlOrphanDeleteActs s.tenant staleOwned).isEmpty)) := by
    unfold reconcileWorkload
    simp only [hLab, hSub, hNmBne, hUidBeq, hValidTpl, Bool.not_true, Bool.false_eq_true, ite_false,
      allOwned, owned, staleOwned]
  rw [hRecEq]
  cases hU : wlUnitActs s.tenant wl owned staleOwned with
  | cons act rest1 =>
    refine ⟨act, _, by rw [List.cons_append, List.cons_append, List.cons_append], ?_, ?_⟩
    · obtain ⟨i, _, hiAct⟩ := filterMap_cons_head _ _ act rest1 hU
      unfold wlUnitAction at hiAct; dsimp only at hiAct
      cases hSt : (findUnit staleOwned (unitName wl.name i)).isSome
      · simp only [hSt, Bool.false_eq_true, ite_false] at hiAct
        cases hFind : findUnit owned (unitName wl.name i) with
        | none => simp only [hFind] at hiAct; cases hiAct; intro h; cases h
        | some existing =>
          simp only [hFind] at hiAct
          split at hiAct
          · cases hiAct; intro h; cases h
          · cases hiAct
      · simp only [hSt, ite_true] at hiAct; cases hiAct
    · obtain ⟨i, _, hiAct⟩ := filterMap_cons_head _ _ act rest1 hU
      unfold wlUnitAction at hiAct; dsimp only at hiAct
      dsimp only [owned, staleOwned, allOwned] at hiAct
      rw [findUnit_filter_eq_of_nodup hndC, findUnit_filter_eq_of_nodup hndC, hp.1] at hiAct
      cases hFind : findUnit s.units (unitName wl.name i) with
      | none =>
        simp only [hFind, Option.isSome, Bool.false_eq_true, ite_false] at hiAct; cases hiAct
        unfold applyWorkloadAction
        simp only [beq_self_eq_true, ite_true, hFind]
        exact ⟨_, rfl⟩
      | some existing =>
        simp only [hFind] at hiAct
        have hRevPos : 1 ≤ existing.revision := (hWf.2.2.2.2 existing (findUnit_mem hFind).1).2.1
        have hBeq0 : (existing.revision == 0) = false := nat_beq_zero_of_pos hRevPos
        have hBneSelf : (existing.revision != existing.revision) = false := nat_bne_self existing.revision
        cases hStB : (existing.spec.ownerUid != wl.uid)
        · simp only [hStB, Bool.false_eq_true, ite_false, Option.isSome] at hiAct
          have hOwEq : (existing.spec.ownerUid == wl.uid) = true := by
            unfold bne at hStB
            cases hb : (existing.spec.ownerUid == wl.uid)
            · simp only [hb, Bool.not_false] at hStB; cases hStB
            · rfl
          simp only [hOwEq, ite_true] at hiAct
          split at hiAct
          · cases hiAct
            unfold applyWorkloadAction
            simp only [hBeq0, Bool.false_eq_true, ite_false, hFind, hBneSelf]
            exact ⟨_, rfl⟩
          · cases hiAct
        · simp only [hStB, ite_true, Option.isSome] at hiAct; cases hiAct
  | nil =>
    cases hD : wlDeleteActs s.tenant wl owned with
    | cons act rest2 =>
      refine ⟨act, _, by rw [List.nil_append, List.cons_append, List.cons_append], ?_, ?_⟩
      · obtain ⟨u, _, huAct⟩ := filterMap_cons_head _ _ act rest2 hD
        split at huAct
        · cases huAct
        · cases huAct; intro h; cases h
      · obtain ⟨u, huFilt, huAct⟩ := filterMap_cons_head _ _ act rest2 hD
        split at huAct
        · cases huAct
        · cases huAct
          have huMem : u ∈ s.units := (hp.2.1 u).mp (List.mem_filter.mp huFilt).1
          have hFind : findUnit s.units u.name = some u := findUnit_of_mem_nodup hnd huMem
          obtain ⟨huUidNe, huRevPos, _⟩ := hWf.2.2.2.2 u huMem
          have huRevNe0 : (u.revision == 0) = false := nat_beq_zero_of_pos huRevPos
          have huUidBeq : (u.uid == "") = false := str_beq_empty_of_ne huUidNe
          unfold applyWorkloadAction
          simp only [huRevNe0, huUidBeq, Bool.or_self, Bool.false_eq_true, ite_false,
            hFind, nat_bne_self u.revision, str_bne_self u.uid]
          exact ⟨_, rfl⟩
    | nil =>
      cases hO : wlOrphanDeleteActs s.tenant staleOwned with
      | cons act rest3 =>
        refine ⟨act, _, by rw [List.nil_append, List.nil_append, List.cons_append], ?_, ?_⟩
        · unfold wlOrphanDeleteActs at hO
          cases hSt : staleOwned with
          | nil => rw [hSt] at hO; cases hO
          | cons u _ => rw [hSt, List.map_cons] at hO; cases hO; intro h; cases h
        · unfold wlOrphanDeleteActs at hO
          cases hSt : staleOwned with
          | nil => rw [hSt] at hO; cases hO
          | cons u _ =>
            rw [hSt, List.map_cons] at hO; cases hO
            have huFilt : u ∈ staleOwned := by rw [hSt]; exact List.mem_cons_self
            have huMem : u ∈ s.units := (hp.2.1 u).mp (List.mem_filter.mp huFilt).1
            have hFind : findUnit s.units u.name = some u := findUnit_of_mem_nodup hnd huMem
            obtain ⟨huUidNe, huRevPos, _⟩ := hWf.2.2.2.2 u huMem
            have huRevNe0 : (u.revision == 0) = false := nat_beq_zero_of_pos huRevPos
            have huUidBeq : (u.uid == "") = false := str_beq_empty_of_ne huUidNe
            unfold applyWorkloadAction
            simp only [huRevNe0, huUidBeq, Bool.or_self, Bool.false_eq_true, ite_false,
              hFind, nat_bne_self u.revision, str_bne_self u.uid]
            exact ⟨_, rfl⟩
      | nil =>
        exfalso
        have hStaleNil : staleOwned = [] := by
          unfold wlOrphanDeleteActs at hO
          cases hSt : staleOwned with
          | nil => rfl
          | cons _ _ => rw [hSt] at hO; cases hO
        have hOwnD : ∀ u, u ∈ s.units → u.spec.owner = [qualifiedWorkload, d.name] :=
          fun u hu => by rw [hDName]; exact (hWf.2.2.2.2 u hu).2.2.2.1
        rcases (workloadSpecRank_pos_iff d s.units hnd hOwnD).mp hRankPos with hBadPos | hSurPos | hStalePos
        · obtain ⟨i, hiRange, hiBad⟩ := exists_of_filter_length_pos (List.range d.spec.replicas) _ hBadPos
          have hiWl : i ∈ List.range wl.spec.replicas := by rw [hWlSpec]; exact hiRange
          have hNone := (filterMap_nil_iff _ _).mp hU i hiWl
          unfold wlUnitAction at hNone; dsimp only at hNone
          rw [hStaleNil] at hNone
          simp only [findUnit, Option.isSome, Bool.false_eq_true, ite_false] at hNone
          dsimp only [owned, allOwned] at hNone
          rw [findUnit_filter_eq_of_nodup hndC, hp.1, hWlName] at hNone
          unfold unitMatchesDesired currentIncarnationUnits at hiBad
          rw [findUnit_filter_eq_of_nodup hnd] at hiBad
          cases hFind : findUnit s.units (unitName d.name i) with
          | none => simp only [hFind] at hNone; cases hNone
          | some existing =>
            simp only [hFind] at hNone hiBad
            have hExOwn : existing.spec.owner = [qualifiedWorkload, d.name] := by
              rw [hDName]; exact (hWf.2.2.2.2 existing (findUnit_mem hFind).1).2.2.2.1
            have hExNotStale : (existing.spec.ownerUid != wl.uid) = false := by
              have hExAll : existing ∈ allOwned := (hp.2.1 existing).mpr (findUnit_mem hFind).1
              cases hne : (existing.spec.ownerUid != wl.uid)
              · rfl
              · have hMemSt : existing ∈ staleOwned := List.mem_filter.mpr ⟨hExAll, hne⟩
                rw [hStaleNil] at hMemSt; cases hMemSt
            have hExOwEq : (existing.spec.ownerUid == wl.uid) = true := by
              unfold bne at hExNotStale
              cases hb : (existing.spec.ownerUid == wl.uid)
              · simp only [hb, Bool.not_false] at hExNotStale; cases hExNotStale
              · rfl
            have hExOwEqD : (existing.spec.ownerUid == d.uid) = true := by rw [← hWlUid]; exact hExOwEq
            simp only [hExOwEq, ite_true] at hNone
            simp only [hExOwn, beq_self_eq_true, hExOwEqD, Bool.and_self, ite_true] at hiBad
            have hMis : unitOwnedSpecMatches (desiredUnitSpecOf d) existing.spec = false := by
              cases hM : unitOwnedSpecMatches (desiredUnitSpecOf d) existing.spec
              · rfl
              · rw [hM] at hiBad; cases hiBad
            have hMisWl : unitOwnedSpecMatches (wlDesiredUnitSpec wl) existing.spec = false := by
              unfold wlDesiredUnitSpec; unfold desiredUnitSpecOf at hMis
              rw [hWlName, hWlUid, hWlSpec]; exact hMis
            simp only [hMisWl, Bool.not_false, ite_true] at hNone; cases hNone
        · obtain ⟨u, huMem, huSur⟩ := exists_of_filter_length_pos s.units (isSurplusUnit d) hSurPos
          unfold isSurplusUnit desiredUnitNames at huSur
          simp only [Bool.and_eq_true, Bool.not_eq_true'] at huSur
          have huAll : u ∈ allOwned := (hp.2.1 u).mpr huMem
          have huOwned : u ∈ owned := List.mem_filter.mpr ⟨huAll, by rw [hWlUid]; exact huSur.1.2⟩
          have hNone := (filterMap_nil_iff _ _).mp hD u huOwned
          rw [hWlName, hWlSpec] at hNone
          simp only [huSur.2, Bool.false_eq_true, ite_false] at hNone; cases hNone
        · obtain ⟨u, huMem, huSt⟩ := exists_of_filter_length_pos s.units (isStaleOwnerUnit d) hStalePos
          unfold isStaleOwnerUnit at huSt; simp only [Bool.and_eq_true] at huSt
          have huAll : u ∈ allOwned := (hp.2.1 u).mpr huMem
          have huStale : u ∈ staleOwned := List.mem_filter.mpr ⟨huAll, by rw [hWlUid]; exact huSt.2⟩
          rw [hStaleNil] at huStale; cases huStale

private theorem reconcilePlacement_nonEmpty_of_rank_pos {cfg : ClusterConfig}
    {ns : List NodeCandidate} {s : ClusterState}
    (hWf : CoreStoreWF cfg s)
    (hRankPos : 0 < placementSpecRank ns s.units + placementStatusRank ns s.units) :
    ∃ u act rest,
      u ∈ s.units ∧
      reconcilePlacement { tenant := cfg.tenant, unit := u, nodes := ns } = .ok (act :: rest) := by
  have hEx : ∃ u, u ∈ s.units ∧
      (unitPlacementSpecBad ns u = true ∨ unitPlacementStatusBad ns u = true) := by
    by_cases h1 : 0 < (s.units.filter (unitPlacementSpecBad ns)).length
    · obtain ⟨u, hm, hb⟩ := exists_of_filter_length_pos s.units (unitPlacementSpecBad ns) h1
      exact ⟨u, hm, Or.inl hb⟩
    · have h2 : 0 < (s.units.filter (unitPlacementStatusBad ns)).length := by
        unfold placementSpecRank placementStatusRank at hRankPos; omega
      obtain ⟨u, hm, hb⟩ := exists_of_filter_length_pos s.units (unitPlacementStatusBad ns) h2
      exact ⟨u, hm, Or.inr hb⟩
  obtain ⟨u, huMem, hBad⟩ := hEx
  have hSub : isSubdomain u.name = true := (hWf.2.2.2.2 u huMem).2.2.2.2.2
  have hRecEq : reconcilePlacement { tenant := cfg.tenant, unit := u, nodes := ns } =
      .ok ((plPlan cfg.tenant u ns).1 ++
        if (plStatusOps u (plPlan cfg.tenant u ns).2.1 (plPlan cfg.tenant u ns).2.2).isEmpty then []
        else [{
          kind := .patchStatus, tenant := cfg.tenant,
          object := { group := groupWork, kind := kindUnit, name := u.name },
          expectedRev := u.revision, specLeafPaths := [], unitSpec := none,
          placement := none, workloadStatus := none,
          statusOps := plStatusOps u (plPlan cfg.tenant u ns).2.1 (plPlan cfg.tenant u ns).2.2
        }]) := by
    unfold reconcilePlacement
    simp only [cfg.validTenant, hSub, Bool.not_true, Bool.false_eq_true, ite_false]
  rcases hBad with hSpecBad | hStatBad
  · have hNe := plPlan_specActs_nonEmpty_iff cfg.tenant u ns
    rw [hSpecBad] at hNe
    cases hP1 : (plPlan cfg.tenant u ns).1 with
    | nil => rw [hP1] at hNe; cases hNe
    | cons act rest1 =>
      rw [hP1, List.cons_append] at hRecEq
      exact ⟨u, act, _, huMem, hRecEq⟩
  · have hTenEq := plPlan_statusOps_independent_tenant cfg.tenant "" u ns
    have hOpsNe : (plStatusOps u (plPlan cfg.tenant u ns).2.1 (plPlan cfg.tenant u ns).2.2).isEmpty = false := by
      unfold unitPlacementStatusBad at hStatBad
      rw [show (plPlan cfg.tenant u ns).2.1 = (plPlan "" u ns).2.1 from congrArg Prod.fst hTenEq,
          show (plPlan cfg.tenant u ns).2.2 = (plPlan "" u ns).2.2 from congrArg Prod.snd hTenEq]
      cases hE : (plStatusOps u (plPlan "" u ns).2.1 (plPlan "" u ns).2.2).isEmpty
      · rfl
      · simp only [hE, Bool.not_true] at hStatBad; cases hStatBad
    simp only [hOpsNe, Bool.false_eq_true, ite_false] at hRecEq
    cases hP1 : (plPlan cfg.tenant u ns).1 with
    | nil =>
      rw [hP1, List.nil_append] at hRecEq
      exact ⟨u, _, [], huMem, hRecEq⟩
    | cons act rest1 =>
      rw [hP1, List.cons_append] at hRecEq
      exact ⟨u, act, _, huMem, hRecEq⟩

private theorem applyPlacementAction_some_of_reconcile {s : ClusterState} {tenant : String}
    {u : UnitItem} {ns : List NodeCandidate} {act : Action} {rest : List Action}
    (hnd : unitsNoDup s.units)
    (huMem : u ∈ s.units)
    (hRec : reconcilePlacement { tenant := tenant, unit := u, nodes := ns } = .ok (act :: rest)) :
    ∃ sApp, applyPlacementAction s act = some sApp := by
  obtain ⟨_, hObj, hExpRev, hCases⟩ := reconcilePlacement_action_cases hRec List.mem_cons_self
  have hNm : act.object.name = u.name := by rw [hObj]
  have hFind : findUnit s.units act.object.name = some u := by
    rw [hNm]; exact findUnit_of_mem_nodup hnd huMem
  have hBneSelf : (u.revision != act.expectedRev) = false := by
    rw [hExpRev]; exact nat_bne_self u.revision
  unfold applyPlacementAction
  simp only [hFind, hBneSelf, Bool.false_eq_true, ite_false]
  rcases hCases with ⟨hk, _, _, p, _, hPl, _⟩ | ⟨hk, _, _⟩ | ⟨hk, _, _⟩
  · simp only [hk, hPl]; exact ⟨_, rfl⟩
  · simp only [hk]; exact ⟨_, rfl⟩
  · simp only [hk]; exact ⟨_, rfl⟩

private theorem wlDesiredStatus_eq_targetWlStatus (d : DesiredWorkload) (uStar : List UnitItem)
    (wl : WorkloadItem)
    (hName : wl.name = d.name) (hUid : wl.uid = d.uid)
    (hGen : wl.generation = d.generation) (hSpec : wl.spec = d.spec) :
    wlDesiredStatus wl ((collectOwnedUnits wl.name uStar).filter (fun u => u.spec.ownerUid == wl.uid)) false =
      targetWlStatus d uStar := by
  unfold targetWlStatus wlDesiredStatus wlReadyCount wlDesiredUnitSpec
  dsimp only
  rw [hName, hUid, hGen, hSpec]

private theorem workloadStatusMatches_target (d : DesiredWorkload) (uStar : List UnitItem) :
    workloadStatusMatches (targetWlStatus d uStar) (targetWlStatus d uStar) = true :=
  workloadStatusMatches_desired _ _ _

private theorem reconcileWorkload_specRank_zero {cfg : ClusterConfig} {d : DesiredWorkload}
    {s : ClusterState} {wl : WorkloadItem}
    (hWf : CoreStoreWF cfg s)
    (hDName : d.name = cfg.workloadName)
    (hWlName : wl.name = d.name)
    (hWlUid : wl.uid = d.uid)
    (hWlUidNe : wl.uid ≠ "")
    (hWlGen : wl.generation = d.generation)
    (hWlSpec : wl.spec = d.spec)
    (hValidTpl : validUnitTemplate wl.spec.template = true)
    (hRank0 : workloadSpecRank d s.units = 0) :
    let allOwned := collectOwnedUnits s.workloadName s.units
    let owned := allOwned.filter (fun u => u.spec.ownerUid == wl.uid)
    let staleOwned := allOwned.filter (fun u => u.spec.ownerUid != wl.uid)
    wlUnitActs s.tenant wl owned staleOwned = [] ∧
    wlDeleteActs s.tenant wl owned = [] ∧
    staleOwned = [] ∧
    reconcileWorkload { tenant := s.tenant, workloadName := s.workloadName, workload := some wl, units := s.units } =
      .ok (if !wl.hasStatus || !workloadStatusMatches (targetWlStatus d s.units) wl.status then
            [{
              kind := .updateStatus, tenant := s.tenant,
              object := { group := groupWork, kind := kindWorkload, name := wl.name },
              expectedRev := wl.revision, expectedUid := "", specLeafPaths := [], unitSpec := none,
              placement := none, workloadStatus := some (targetWlStatus d s.units), statusOps := []
            }]
          else []) := by
  obtain ⟨hTen, hWlNmS, _, hnd0, hUnitsWf⟩ := hWf
  have hnd : unitsNoDup s.units := hnd0
  have hLab : isLabel s.tenant = true := by rw [hTen]; exact cfg.validTenant
  have hSub : isSubdomain s.workloadName = true := by rw [hWlNmS]; exact cfg.validName
  have hNmEq : wl.name = s.workloadName := by rw [hWlName, hDName, hWlNmS]
  have hNmBne : (wl.name != s.workloadName) = false := by rw [hNmEq]; exact str_bne_self _
  have hUidBeq : (wl.uid == "") = false := str_beq_empty_of_ne hWlUidNe
  have hOwn : ∀ u, u ∈ s.units → u.spec.owner = [qualifiedWorkload, s.workloadName] := by
    intro u hu; rw [hWlNmS]; exact (hUnitsWf u hu).2.2.2.1
  have hp := collectOwnedUnits_props s.workloadName s.units hnd hOwn
  have hndC := collectOwnedUnits_nodup s.workloadName s.units hnd hOwn
  have hOwnD : ∀ u, u ∈ s.units → u.spec.owner = [qualifiedWorkload, d.name] :=
    fun u hu => by rw [hDName]; exact (hUnitsWf u hu).2.2.2.1
  obtain ⟨hBad0, hSur0, hStale0⟩ := (workloadSpecRank_eq_zero_iff d s.units hnd hOwnD).mp hRank0
  dsimp only
  have hStaleNil : (collectOwnedUnits s.workloadName s.units).filter (fun u => u.spec.ownerUid != wl.uid) = [] := by
    apply List.eq_nil_of_length_eq_zero
    rw [filter_length_zero_iff]
    intro u huAll
    have huMem : u ∈ s.units := (hp.2.1 u).mp huAll
    have huOwner : u.spec.owner = [qualifiedWorkload, d.name] := by
      rw [hDName]; exact (hUnitsWf u huMem).2.2.2.1
    have huNotSt := (filter_length_zero_iff _ _).mp hStale0 u huMem
    unfold isStaleOwnerUnit at huNotSt
    rw [huOwner] at huNotSt
    simp only [beq_self_eq_true, Bool.true_and] at huNotSt
    rw [hWlUid]; exact huNotSt
  have hUActs : wlUnitActs s.tenant wl
      ((collectOwnedUnits s.workloadName s.units).filter (fun u => u.spec.ownerUid == wl.uid))
      ((collectOwnedUnits s.workloadName s.units).filter (fun u => u.spec.ownerUid != wl.uid)) = [] := by
    rw [hStaleNil]
    unfold wlUnitActs
    dsimp only
    apply (filterMap_nil_iff _ _).mpr
    intro i hiRange
    have hiRangeD : i ∈ List.range d.spec.replicas := by rw [← hWlSpec]; exact hiRange
    have hiGood := (filter_length_zero_iff _ _).mp hBad0 i hiRangeD
    have hMatch : unitMatchesDesired d s.units (unitName d.name i) = true := by
      cases hm : unitMatchesDesired d s.units (unitName d.name i)
      · rw [hm] at hiGood; cases hiGood
      · rfl
    unfold unitMatchesDesired currentIncarnationUnits at hMatch
    rw [findUnit_filter_eq_of_nodup hnd] at hMatch
    unfold wlUnitAction
    dsimp only
    rw [findUnit_filter_eq_of_nodup hndC, hp.1, hWlName]
    cases hF : findUnit s.units (unitName d.name i) with
    | none => simp only [hF] at hMatch; cases hMatch
    | some existing =>
      simp only [hF] at hMatch ⊢
      cases hPred : (existing.spec.owner == [qualifiedWorkload, d.name] && existing.spec.ownerUid == d.uid)
      · simp only [hPred, Bool.false_eq_true, ite_false] at hMatch
      · simp only [hPred, ite_true] at hMatch
        have hOwEq : (existing.spec.ownerUid == wl.uid) = true := by
          rw [hWlUid]; exact ((Bool.and_eq_true _ _).mp hPred).2
        have hSpecM : unitOwnedSpecMatches (wlDesiredUnitSpec wl) existing.spec = true := by
          unfold wlDesiredUnitSpec; rw [hWlName, hWlUid, hWlSpec]; exact hMatch
        simp only [findUnit, Option.isSome, Bool.false_eq_true, ite_false, hOwEq, ite_true, hSpecM, Bool.not_true]
  have hDActs : wlDeleteActs s.tenant wl
      ((collectOwnedUnits s.workloadName s.units).filter (fun u => u.spec.ownerUid == wl.uid)) = [] := by
    unfold wlDeleteActs
    dsimp only
    apply (filterMap_nil_iff _ _).mpr
    intro u huFilt
    obtain ⟨huAll, huUid⟩ := List.mem_filter.mp huFilt
    have huMem : u ∈ s.units := (hp.2.1 u).mp huAll
    have huNotSur := (filter_length_zero_iff _ _).mp hSur0 u huMem
    have huOwner : u.spec.owner = [qualifiedWorkload, d.name] := by
      rw [hDName]; exact (hUnitsWf u huMem).2.2.2.1
    have huUidD : (u.spec.ownerUid == d.uid) = true := by rw [← hWlUid]; exact huUid
    unfold isSurplusUnit desiredUnitNames at huNotSur
    simp only [huOwner, beq_self_eq_true, huUidD, Bool.true_and] at huNotSur
    have hIn : ((List.range wl.spec.replicas).map (unitName wl.name)).any (fun n => n == u.name) = true := by
      rw [hWlSpec, hWlName]
      cases ha : ((List.range d.spec.replicas).map (unitName d.name)).any (fun n => n == u.name)
      · rw [ha] at huNotSur; cases huNotSur
      · rfl
    simp only [hIn, ite_true]
  have hDes := wlDesiredStatus_eq_targetWlStatus d s.units wl hWlName hWlUid hWlGen hWlSpec
  have hRec : reconcileWorkload { tenant := s.tenant, workloadName := s.workloadName, workload := some wl, units := s.units } =
      .ok (if !wl.hasStatus || !workloadStatusMatches (targetWlStatus d s.units) wl.status then
            [{
              kind := .updateStatus, tenant := s.tenant,
              object := { group := groupWork, kind := kindWorkload, name := wl.name },
              expectedRev := wl.revision, expectedUid := "", specLeafPaths := [], unitSpec := none,
              placement := none, workloadStatus := some (targetWlStatus d s.units), statusOps := []
            }]
          else []) := by
    unfold reconcileWorkload
    simp only [hLab, hSub, hNmBne, hUidBeq, hValidTpl, Bool.not_true, Bool.false_eq_true, ite_false]
    rw [hUActs, hDActs, hStaleNil]
    simp only [wlOrphanDeleteActs, List.map_nil, List.isEmpty_nil, Bool.not_true, Bool.or_self,
      List.nil_append, wlStatusActs, ← hNmEq, hDes]
  exact ⟨hUActs, hDActs, hStaleNil, hRec⟩

private theorem workloadStatusSettled_of_specRank_zero {cfg : ClusterConfig} {d : DesiredWorkload}
    {s : ClusterState} {wl : WorkloadItem}
    (hDes : workloadDesiredStableCore cfg d s)
    (hSWl : s.workload = some wl)
    (hRank0 : workloadSpecRank d s.units = 0) :
    workloadStatusSettled s =
      (wl.hasStatus && workloadStatusMatches (targetWlStatus d s.units) wl.status) := by
  obtain ⟨hWf, wl0, hSWl0, hNm, hUid, hGen, hSp, hDName⟩ := hDes
  rw [hSWl] at hSWl0; cases hSWl0
  obtain ⟨_, hWlUidNe, _, _, _, hValidTpl, _⟩ := hWf.2.2.1 wl hSWl
  have hNmEq : wl.name = s.workloadName := by rw [hNm, hDName, hWf.2.1]
  obtain ⟨hU, hD, hStaleNil, _⟩ := reconcileWorkload_specRank_zero hWf hDName hNm hUid hWlUidNe hGen hSp hValidTpl hRank0
  have hSt := wlDesiredStatus_eq_targetWlStatus d s.units wl hNm hUid hGen hSp
  unfold workloadStatusSettled
  simp only [hSWl, hNmEq]
  rw [hU, hD, hStaleNil]
  simp only [List.isEmpty_nil, Bool.not_true, Bool.or_self, wlStatusActs, ← hNmEq, hSt]
  cases wl.hasStatus <;> cases workloadStatusMatches (targetWlStatus d s.units) wl.status <;> rfl

private theorem s3Inv_step {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {p0 p2 : Nat} {uStar : List UnitItem} {s s' : ClusterState}
    (hNext : Next cfg s s') (h3 : S3Inv cfg d ns p0 p2 uStar s) :
    S3Inv cfg d ns p0 p2 uStar s' := by
  obtain ⟨h2f, hp2Cache, hUIC⟩ := h3
  have h2f' := s2Frozen_step hNext h2f
  have hF := h2f.1.1.1.1.1.1.2.2.2
  have hFlags := next_post_quiescence_flags hF hNext
  refine ⟨h2f', Nat.le_trans hp2Cache hFlags.2.2.2.2.1, ?_⟩
  rcases next_post_quiescence_wlPc_cases hF hNext with hEq | hStart | hRead | hWrite
  · unfold wlUnitsInputCurrent at hUIC ⊢; rw [hEq]; exact hUIC
  · obtain ⟨_, _, _, rfl⟩ := hStart; trivial
  · rcases hRead with ⟨_, wlOpt, hPc, rfl⟩ | ⟨_, _, hPc, rfl⟩ | ⟨_, wlOpt, act, rest, retries, hPc, rfl⟩
    · have hWlCur := h2f.1.1.2.1
      unfold wlPcInputCurrent at hWlCur; rw [hPc] at hWlCur
      obtain ⟨wl, rfl, hWlNm, hWlUid, hWlGen, hWlSp⟩ := hWlCur
      obtain ⟨hCore, liveWl, hSWl, _, hLiveUid, _, hLiveSp, hDName⟩ := h2f.1.1.1.1.1.1.2.1
      have hCB := h2f.1.1.1.1.1.1.1.2.2.2.1
      have hCacheU : wlCacheUnits s = uStar := h2f.2.2.2.2 s.wlCacheUnitsRev hp2Cache hCB.1.2.2
      have hLiveWf := hCore.2.2.1 liveWl hSWl
      have hWlUidNe : wl.uid ≠ "" := by rw [hWlUid, ← hLiveUid]; exact hLiveWf.2.1
      have hValidTpl : validUnitTemplate wl.spec.template = true := by
        rw [hWlSp, ← hLiveSp]; exact hLiveWf.2.2.2.2.2.1
      have hRec := (reconcileWorkload_specRank_zero hCore hDName hWlNm hWlUid hWlUidNe
        hWlGen hWlSp hValidTpl h2f.1.2.1).2.2.2
      rw [h2f.2.1] at hRec
      unfold wlUnitsInputCurrent
      dsimp only
      rw [hCacheU, hRec]
      dsimp only
      by_cases hNeed : (!wl.hasStatus || !workloadStatusMatches (targetWlStatus d uStar) wl.status) = true
      · simp [hNeed, wlHasDeleteOrphan, wlNextExec]
      · simp [hNeed, wlHasDeleteOrphan, wlNextExec]
    · unfold wlUnitsInputCurrent at hUIC; rw [hPc] at hUIC
      exact False.elim hUIC
    · unfold wlUnitsInputCurrent at hUIC; rw [hPc] at hUIC
      obtain ⟨⟨hk, hst⟩, hRestNil⟩ := hUIC
      subst hRestNil
      unfold wlUnitsInputCurrent
      dsimp only
      cases hRe : wlRecomputeAction s.tenant s.workloadName wlOpt act s with
      | none => trivial
      | some act' =>
        unfold wlRecomputeAction at hRe
        simp only [hk] at hRe
        cases wlOpt with
        | none => simp only at hRe; cases hRe
        | some wl =>
          cases hSWl : s.workload with
          | none => simp only [hSWl] at hRe; cases hRe
          | some liveWl =>
            simp only [hSWl] at hRe
            split at hRe
            · cases hRe
            · simp only [hst] at hRe
              split at hRe
              · cases hRe
              · cases hRe; exact ⟨⟨rfl, rfl⟩, rfl⟩
  · obtain ⟨_, wlOpt, act, rest, retries, hPc, hBody⟩ := hWrite
    unfold wlUnitsInputCurrent at hUIC; rw [hPc] at hUIC
    obtain ⟨⟨hk, hst⟩, hRestNil⟩ := hUIC
    subst hRestNil
    cases hApp : applyWorkloadAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      trivial
    | none =>
      simp only [hApp] at hBody
      split at hBody <;> split at hBody
      · subst hBody; trivial
      · subst hBody; unfold wlUnitsInputCurrent; dsimp only [decideRetry]
        by_cases hlt : retries < maxImmediateRetries
        · simp only [hlt, ite_true]; exact ⟨⟨hk, hst⟩, trivial⟩
        · simp only [hlt, ite_false]
      · subst hBody; trivial
      · subst hBody; unfold wlUnitsInputCurrent; dsimp only [decideRetry]
        by_cases hlt : retries < maxImmediateRetries
        · simp only [hlt, ite_true]; exact ⟨⟨hk, hst⟩, trivial⟩
        · simp only [hlt, ite_false]

private theorem s3_step_workload_eq_or_status_settled {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate} {p0 p2 : Nat} {uStar : List UnitItem} {s s' : ClusterState}
    (hNext : Next cfg s s') (h3 : S3Inv cfg d ns p0 p2 uStar s) :
    s'.workload = s.workload ∨ wlStatusBad s' = 0 := by
  have hF := h3.1.1.1.1.1.1.1.2.2.2
  have h3' := s3Inv_step hNext h3
  rcases hNext with hCom | hWl | hPl
  · rw [commonStep_post_quiescence_eq hF hCom]; exact Or.inl rfl
  · rcases hWl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, rfl⟩ |
        (⟨_, _, _, rfl⟩ | ⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩) | ⟨_, wlOpt, act, rest, retries, hPc, hBody⟩ | hFail
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · cases hApp : applyWorkloadAction s act with
      | none =>
        simp only [hApp] at hBody
        split at hBody <;> split at hBody <;> (subst hBody; exact Or.inl rfl)
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        have hUIC := h3.2.2
        unfold wlUnitsInputCurrent at hUIC; rw [hPc] at hUIC
        obtain ⟨⟨hk, hst⟩, _⟩ := hUIC
        obtain ⟨_, liveWl, hSWl, _⟩ := h3.1.1.1.1.1.1.1.2.1
        obtain ⟨hWlEq, hUEq, _⟩ := applyWorkloadAction_updateStatus_props hSWl hk hst hApp
        have hSWl' : ({ sApp with wlPc := wlNextExec wlOpt rest } : ClusterState).workload =
            some { liveWl with revision := s.rev + 1, status := targetWlStatus d uStar, hasStatus := true } := hWlEq
        have hSet := workloadStatusSettled_of_specRank_zero h3'.1.1.1.1.1.1.1.2.1 hSWl' h3'.1.1.2.1
        have hMat : workloadStatusMatches (targetWlStatus d uStar) (targetWlStatus d uStar) = true :=
          workloadStatusMatches_target d uStar
        have hSetT : workloadStatusSettled { sApp with wlPc := wlNextExec wlOpt rest } = true := by
          rw [hSet]
          change true && workloadStatusMatches (targetWlStatus d sApp.units) (targetWlStatus d uStar) = true
          rw [hUEq, h3.1.2.1, Bool.true_and]
          exact hMat
        exact Or.inr (by unfold wlStatusBad; simp only [hSetT, ite_true])
    · have h1 := hFail.1; rw [hF] at h1; cases h1
  · rcases hPl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩ |
        (⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩) | ⟨_, _, _, act, _, _, _, hBody⟩ | hFail
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · cases hApp : applyPlacementAction s act with
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        exact Or.inl (applyPlacementAction_props hApp).2.2.2.1
      | none =>
        simp only [hApp] at hBody
        split at hBody <;> (subst hBody; exact Or.inl rfl)
    · have h1 := hFail.1; rw [hF] at h1; cases h1

private theorem s3_status_zero_stable {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate} {p0 p2 : Nat} {uStar : List UnitItem} {s s' : ClusterState}
    (hNext : Next cfg s s') (h : S3Inv cfg d ns p0 p2 uStar s ∧ wlStatusBad s = 0) :
    S3Inv cfg d ns p0 p2 uStar s' ∧ wlStatusBad s' = 0 := by
  have h3' := s3Inv_step hNext h.1
  refine ⟨h3', ?_⟩
  rcases s3_step_workload_eq_or_status_settled hNext h.1 with hWlEq | hZero
  · obtain ⟨_, wl, hSWl, _⟩ := h.1.1.1.1.1.1.1.1.2.1
    have hSWl' : s'.workload = some wl := hWlEq.trans hSWl
    have hSet1 := workloadStatusSettled_of_specRank_zero h.1.1.1.1.1.1.1.1.2.1 hSWl h.1.1.1.2.1
    have hSet2 := workloadStatusSettled_of_specRank_zero h3'.1.1.1.1.1.1.1.2.1 hSWl' h3'.1.1.2.1
    have hEq : workloadStatusSettled s' = workloadStatusSettled s := by
      rw [hSet1, hSet2, h3'.1.2.1, h.1.1.2.1]
    unfold wlStatusBad at h ⊢
    rw [hEq]
    exact h.2
  · exact hZero

/-! ### Section 4: Six-Stage Closed Convergence Chain (S0 → S1a → S1b → S2 → S3 → S4) -/

private theorem stage_s0 {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {tr : Trace ClusterState}
    (hf : ClosedFair cfg tr)
    (hQ0 : BaseQ cfg d ns (tr 0)) :
    eventually (always (liftState (S0Inv cfg d ns))) tr := by
  have hWlLead := leadsTo_wl_restarted (cfg := cfg) (Step := Next cfg) (inv := BaseQ cfg d ns)
    (fun _ _ hN hQ => baseQ_step hN hQ)
    (fun _ hQ => hQ.2.2.2)
    (fun _ _ hN hQ hRun => (next_post_quiescence_flags hQ.2.2.2 hN).2.1 hRun)
    hf.hNext hf.hWlR
  obtain ⟨k1, hk1⟩ := leadsTo_apply_zero hWlLead hQ0
  apply eventually_always_shift (k := k1)
  have hf1 := closedFair_suffix hf k1
  have hInv1Step : ∀ s s', Next cfg s s' →
      (BaseQ cfg d ns s ∧ s.wlCrashed = false) → (BaseQ cfg d ns s' ∧ s'.wlCrashed = false) :=
    fun _ _ hN ⟨hQ, hR⟩ => ⟨baseQ_step hN hQ, (next_post_quiescence_flags hQ.2.2.2 hN).2.1 hR⟩
  have hPlLead := leadsTo_pl_restarted (cfg := cfg) (Step := Next cfg)
    (inv := fun s => BaseQ cfg d ns s ∧ s.wlCrashed = false)
    hInv1Step
    (fun _ h => h.1.2.2.2)
    (fun _ _ hN h hRun => (next_post_quiescence_flags h.1.2.2.2 hN).2.2.1 hRun)
    hf1.hNext hf1.hPlR
  have h01 : BaseQ cfg d ns (suffix tr k1 0) ∧ (suffix tr k1 0).wlCrashed = false := always_now hk1
  have hEv := leadsTo_apply_zero hPlLead h01
  exact eventually_mono (fun _ hAlw => always_mono (fun _ ⟨⟨hQ, hW⟩, hP⟩ => ⟨hQ, hW, hP⟩) hAlw) hEv

private theorem stage_s1a {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {tr : Trace ClusterState}
    (hf : ClosedFair cfg tr)
    (hS0 : S0Inv cfg d ns (tr 0)) :
    let p0 := (tr 0).rev
    eventually (always (liftState (S1aInv cfg d ns p0))) tr := by
  intro p0
  have hP0 : S0WithP0 cfg d ns p0 (tr 0) := by
    obtain ⟨_, wl0, hSWl0, hNm0, hUid0, hGen0, hSp0, _⟩ := hS0.1.2.1
    exact ⟨hS0, snapPropSince_init hS0.1.1.2.1
      ⟨⟨wl0, hSWl0, hNm0, hUid0, hGen0, hSp0⟩, hS0.1.2.2.1.1⟩⟩
  have hWlCatch := leadsTo_cache_catchup (Step := Next cfg) (syncStep := wlSyncWlStep cfg)
    (inv := S0WithP0 cfg d ns p0) (getRev := ClusterState.rev) (getCacheRev := ClusterState.wlCacheWlRev) p0
    (fun _ _ hN hI => s0WithP0_step hN hI)
    (fun _ _ hN _ => next_rev_le hN)
    (fun _ _ hN hI => (next_post_quiescence_flags hI.1.1.2.2.2 hN).2.2.2.1)
    (fun _ _ _ hS _ => by obtain ⟨_, _, hLt, _, rfl⟩ := hS; exact hLt)
    (fun _ hI hLt => wlSyncWlStep_enabled hI.1.2.1 hLt)
    hf.hNext hf.hWlSW
  have hPlCatch := leadsTo_cache_catchup (Step := Next cfg) (syncStep := plSyncNodesStep cfg)
    (inv := S0WithP0 cfg d ns p0) (getRev := ClusterState.rev) (getCacheRev := ClusterState.plCacheNodesRev) p0
    (fun _ _ hN hI => s0WithP0_step hN hI)
    (fun _ _ hN _ => next_rev_le hN)
    (fun _ _ hN hI => (next_post_quiescence_flags hI.1.1.2.2.2 hN).2.2.2.2.2.2)
    (fun _ _ _ hS _ => by obtain ⟨_, _, hLt, _, rfl⟩ := hS; exact hLt)
    (fun _ hI hLt => plSyncNodesStep_enabled hI.1.2.2 hLt)
    hf.hNext hf.hPlSN
  have hEv1 := leadsTo_apply_zero hWlCatch ⟨hP0, Nat.le_refl _⟩
  have hEv2 := leadsTo_apply_zero hPlCatch ⟨hP0, Nat.le_refl _⟩
  exact eventually_mono
    (fun _ hAlw => always_mono (fun _ ⟨⟨hI, hW⟩, ⟨_, hP⟩⟩ => ⟨hI, hW, hP⟩) hAlw)
    (eventually_always_and hEv1 hEv2)

private theorem stage_s1b {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {p0 : Nat} {tr : Trace ClusterState}
    (hf : ClosedFair cfg tr)
    (h1a : S1aInv cfg d ns p0 (tr 0)) :
    eventually (always (liftState (S1bInv cfg d ns p0))) tr := by
  have hWlDrain := leadsTo_wl_drain_to_idle (cfg := cfg) (Step := Next cfg)
    (inv := S1aInv cfg d ns p0)
    (fun _ _ hN hI => s1aInv_step hN hI)
    (fun _ hI => hI.1.1.2.1)
    (fun _ _ hN hI => next_post_quiescence_wlPc_cases hI.1.1.1.2.2.2 hN)
    hf.hNext hf.hWlRd hf.hWlWr
  have hWlCur : leadsTo (liftState (S1aInv cfg d ns p0))
      (always (liftState (fun s => S1aInv cfg d ns p0 s ∧ wlPcInputCurrent d s))) tr :=
    stable_leadsTo_always_state hf.hNext
      (fun _ _ hN ⟨hI, hC⟩ => ⟨s1aInv_step hN hI, s1a_preserves_wlPcInputCurrent hN hI hC⟩)
      (leadsTo_weaken (fun _ h => h)
        (fun _ ⟨hI, hId⟩ => ⟨hI, by unfold wlPcInputCurrent; rw [hId]; trivial⟩)
        hWlDrain)
  have hPlDrain := leadsTo_pl_drain_to_idle (cfg := cfg) (Step := Next cfg)
    (inv := S1aInv cfg d ns p0)
    (fun _ _ hN hI => s1aInv_step hN hI)
    (fun _ hI => hI.1.1.2.2)
    (fun _ _ hN hI => next_post_quiescence_plPc_cases hI.1.1.1.2.2.2 hN)
    hf.hNext hf.hPlRd hf.hPlWr
  have hPlCur : leadsTo (liftState (S1aInv cfg d ns p0))
      (always (liftState (fun s => S1aInv cfg d ns p0 s ∧ plPcInputCurrent ns s))) tr :=
    stable_leadsTo_always_state hf.hNext
      (fun _ _ hN ⟨hI, hC⟩ => ⟨s1aInv_step hN hI, s1a_preserves_plPcInputCurrent hN hI hC⟩)
      (leadsTo_weaken (fun _ h => h)
        (fun _ ⟨hI, hId⟩ => ⟨hI, by unfold plPcInputCurrent; rw [hId]; trivial⟩)
        hPlDrain)
  have hEv1 := leadsTo_apply_zero hWlCur h1a
  have hEv2 := leadsTo_apply_zero hPlCur h1a
  exact eventually_mono
    (fun _ hAlw => always_mono (fun _ ⟨⟨hI, hW⟩, ⟨_, hP⟩⟩ => ⟨hI, hW, hP⟩) hAlw)
    (eventually_always_and hEv1 hEv2)

private theorem stage_s2_step_wl {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate} {p0 n1 n2 n3 : Nat} {tr : Trace ClusterState}
    (hf : ClosedFair cfg tr)
    (h1b0 : S1bInv cfg d ns p0 (tr 0))
    (hW0 : workloadSpecRank d (tr 0).units = n1)
    (hPs0 : placementSpecMeasure ns (tr 0).units = n2)
    (hPt0 : placementStatusRank ns (tr 0).units = n3)
    (hPos : 0 < n1) :
    eventually (liftState (fun s => S1bInv cfg d ns p0 s ∧
      lex3Lt (workloadSpecRank d s.units) (placementSpecMeasure ns s.units) (placementStatusRank ns s.units)
        n1 n2 n3)) tr := by
  let u0 := (tr 0).units
  let p' := (tr 0).rev
  let SameU : ClusterState → Prop := fun s =>
    S1bInv cfg d ns p0 s ∧ s.units = u0 ∧ SnapPropSince (fun snap => snap.units = u0) p' s
  let Esc : ClusterState → Prop := fun s =>
    S1bInv cfg d ns p0 s ∧
    lex3Lt (workloadSpecRank d s.units) (placementSpecMeasure ns s.units) (placementStatusRank ns s.units)
      n1 n2 n3
  have hSameSafe : ∀ s s', Next cfg s s' → SameU s → SameU s' ∨ Esc s' := by
    intro s s' hN ⟨h1b, hU, hSP⟩
    have h1b' := s1bInv_step hN h1b
    rcases s1b_step_units_or_lex3_lt hN h1b with hUEq | hLt
    · have hU' : s'.units = u0 := hUEq.trans hU
      exact Or.inl ⟨h1b', hU', snapPropSince_step h1b.1.1.1.1.1.2.1 h1b'.1.1.1.1.1.2.1 hN hSP hU'⟩
    · rw [hU, hW0, hPs0, hPt0] at hLt
      exact Or.inr ⟨h1b', hLt⟩
  have hSameCacheSafe : ∀ s s', Next cfg s s' →
      (SameU s ∧ p' ≤ s.wlCacheUnitsRev) → (SameU s' ∧ p' ≤ s'.wlCacheUnitsRev) ∨ Esc s' := by
    intro s s' hN ⟨hS, hC⟩
    rcases hSameSafe s s' hN hS with hS' | hE
    · exact Or.inl ⟨hS', Nat.le_trans hC (next_post_quiescence_flags hS.1.1.1.1.1.2.2.2 hN).2.2.2.2.1⟩
    · exact Or.inr hE
  -- Step A1: wlCacheUnitsRev catches up to p'
  have hA1 : leadsTo (liftState (fun s => SameU s ∧ p' ≤ s.rev))
      (liftState (fun s => (SameU s ∧ p' ≤ s.wlCacheUnitsRev) ∨ Esc s)) tr :=
    leadsTo_cache_catchup_or (Step := Next cfg) (syncStep := wlSyncUnitsStep cfg)
      (inv := SameU) (esc := Esc) (getRev := ClusterState.rev) (getCacheRev := ClusterState.wlCacheUnitsRev) p'
      hSameSafe
      (fun _ _ hN _ => next_rev_le hN)
      (fun _ _ hN hS => (next_post_quiescence_flags hS.1.1.1.1.1.2.2.2 hN).2.2.2.2.1)
      (fun _ _ _ hSync _ => by obtain ⟨_, _, hLt, _, rfl⟩ := hSync; exact hLt)
      (fun _ hS hLt => wlSyncUnitsStep_enabled hS.1.1.1.1.2.1 hLt)
      hf.hNext hf.hWlSU
  -- Step A2: wlPc drains to .idle
  have hA2 : leadsTo (liftState (fun s => SameU s ∧ p' ≤ s.wlCacheUnitsRev))
      (liftState (fun s => ((SameU s ∧ p' ≤ s.wlCacheUnitsRev) ∧ s.wlPc = .idle) ∨ Esc s)) tr :=
    leadsTo_wl_drain_to_idle_or (cfg := cfg) (Step := Next cfg)
      (inv := fun s => SameU s ∧ p' ≤ s.wlCacheUnitsRev) (esc := Esc)
      hSameCacheSafe
      (fun _ h => h.1.1.1.1.1.2.1)
      (fun _ _ hN h => by
        rcases next_post_quiescence_wlPc_cases h.1.1.1.1.1.1.2.2.2 hN with h1 | h2 | h3 | h4
        · exact Or.inl h1
        · exact Or.inr (Or.inl h2)
        · exact Or.inr (Or.inr (Or.inl h3))
        · exact Or.inr (Or.inr (Or.inr (Or.inl h4))))
      hf.hNext hf.hWlRd hf.hWlWr
  -- Step A3: wlStartStep moves .idle -> .readingUnits
  let P3 : ClusterState → Prop := fun s =>
    SameU s ∧ p' ≤ s.wlCacheUnitsRev ∧ ∃ wl, s.wlPc = .readingUnits (some wl)
  have hA3 : leadsTo (liftState (fun s => (SameU s ∧ p' ≤ s.wlCacheUnitsRev) ∧ s.wlPc = .idle))
      (liftState (fun s => P3 s ∨ Esc s)) tr := by
    refine wf1_rule (Next := Next cfg) (a := wlStartStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlSt
    · intro s s' hN ⟨hSC, hIdle⟩
      rcases hSameCacheSafe s s' hN hSC with hSC' | hE
      · rcases next_post_quiescence_wlPc_cases hSC.1.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨hSC', hEq.trans hIdle⟩
        · obtain ⟨_, _, _, rfl⟩ := hStart
          obtain ⟨wl, hCWl, _⟩ := s1aInv_wlCacheWl hSC.1.1.1
          exact Or.inr (Or.inl ⟨hSC'.1, hSC'.2, wl, by dsimp only; rw [hCWl]⟩)
        · rcases hRead with ⟨_, _, hPc, _⟩ | ⟨_, _, hPc, _⟩ | ⟨_, _, _, _, _, hPc, _⟩ <;> (rw [hIdle] at hPc; cases hPc)
        · obtain ⟨_, _, _, _, _, hPc, _⟩ := hWrite; rw [hIdle] at hPc; cases hPc
      · exact Or.inr (Or.inr hE)
    · intro s s' hN hStart ⟨hSC, _⟩
      rcases hSameCacheSafe s s' hN hSC with hSC' | hE
      · obtain ⟨_, _, _, rfl⟩ := hStart
        obtain ⟨wl, hCWl, _⟩ := s1aInv_wlCacheWl hSC.1.1.1
        exact Or.inl ⟨hSC'.1, hSC'.2, wl, by dsimp only; rw [hCWl]⟩
      · exact Or.inr hE
    · intro s ⟨⟨hS, hC⟩, hIdle⟩
      obtain ⟨wl, hCWl, hWlNm, hWlUid, _, hWlSp⟩ := s1aInv_wlCacheWl hS.1.1
      obtain ⟨hCore, liveWl, hSWl, _, hLiveUid, _, hLiveSp, hDName⟩ := hS.1.1.1.1.1.2.1
      have hCB := hS.1.1.1.1.1.1.2.2.2.1
      have hCacheU : wlCacheUnits s = s.units := by
        rw [hS.2.1]; exact hS.2.2.2.2 s.wlCacheUnitsRev hC hCB.1.2.2
      have hLiveWf := hCore.2.2.1 liveWl hSWl
      have hWlUidNe : wl.uid ≠ "" := by rw [hWlUid, ← hLiveUid]; exact hLiveWf.2.1
      have hValidTpl : validUnitTemplate wl.spec.template = true := by
        rw [hWlSp, ← hLiveSp]; exact hLiveWf.2.2.2.2.2.1
      have hRPos : 0 < workloadSpecRank d s.units := by rw [hS.2.1, hW0]; exact hPos
      obtain ⟨act, rest, hRec, _, _⟩ := reconcileWorkload_head_spec_succeeds
        hCore hDName hWlNm hWlUid hWlUidNe hWlSp hValidTpl hRPos
      refine ⟨_, hS.1.1.1.1.2.1, hIdle, ⟨act, rest, ?_⟩, rfl⟩
      unfold wlCacheSnap
      rw [hCWl, hCacheU]
      exact hRec
  -- Step A4: wlReadStep computes an immediately-succeeding spec action (via optional verifyingParent fence)
  let P3b : ClusterState → Prop := fun s =>
    SameU s ∧ s.wlPc = .verifyingParent u0
  let P4 : ClusterState → Prop := fun s =>
    SameU s ∧ ∃ wl act rest retries,
      s.wlPc = .exec (some wl) act rest retries false ∧
      act.kind ≠ .updateStatus ∧
      ∃ sApp, applyWorkloadAction s act = some sApp
  have hA4a : leadsTo (liftState P3) (liftState (fun s => (P3b s ∨ P4 s) ∨ Esc s)) tr := by
    refine wf1_rule (Next := Next cfg) (a := wlReadStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlRd
    · intro s s' hN ⟨hS, hC, wl, hPc⟩
      rcases hSameCacheSafe s s' hN ⟨hS, hC⟩ with ⟨hS', hC'⟩ | hE
      · rcases next_post_quiescence_wlPc_cases hS.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨hS', hC', wl, hEq.trans hPc⟩
        · have hId := hStart.2.1; rw [hPc] at hId; cases hId
        · rcases hRead with ⟨_, wl1, hPc1, rfl⟩ | ⟨_, _, hPc1, _⟩ | ⟨_, _, _, _, _, hPc1, _⟩
          · rw [hPc] at hPc1; cases hPc1
            have hWlCur := hS.1.2.1
            unfold wlPcInputCurrent at hWlCur; rw [hPc] at hWlCur
            obtain ⟨wl', hEqOpt, hWlNm, hWlUid, _, hWlSp⟩ := hWlCur
            cases hEqOpt
            obtain ⟨hCore, liveWl, hSWl, _, hLiveUid, _, hLiveSp, hDName⟩ := hS.1.1.1.1.1.2.1
            have hCB := hS.1.1.1.1.1.1.2.2.2.1
            have hCacheU : wlCacheUnits s = s.units := by
              rw [hS.2.1]; exact hS.2.2.2.2 s.wlCacheUnitsRev hC hCB.1.2.2
            have hLiveWf := hCore.2.2.1 liveWl hSWl
            have hWlUidNe : wl.uid ≠ "" := by rw [hWlUid, ← hLiveUid]; exact hLiveWf.2.1
            have hValidTpl : validUnitTemplate wl.spec.template = true := by
              rw [hWlSp, ← hLiveSp]; exact hLiveWf.2.2.2.2.2.1
            have hRPos : 0 < workloadSpecRank d s.units := by rw [hS.2.1, hW0]; exact hPos
            obtain ⟨act, rest, hRec, hNe, hSome⟩ := reconcileWorkload_head_spec_succeeds
              hCore hDName hWlNm hWlUid hWlUidNe hWlSp hValidTpl hRPos
            cases hHas : wlHasDeleteOrphan (act :: rest)
            · refine Or.inr (Or.inl (Or.inr ⟨hS', wl, act, rest, 0, ?_, hNe,
                applyWorkloadAction_some_of_units_eq (s := s) hNe rfl hSome⟩))
              dsimp only
              rw [hCacheU, hRec]
              simp only [hHas, Bool.false_eq_true, ite_false, wlNextExec]
            · refine Or.inr (Or.inl (Or.inl ⟨hS', ?_⟩))
              dsimp only
              rw [hCacheU, hRec]
              simp only [hHas, ite_true, hS.2.1]
          · rw [hPc] at hPc1; cases hPc1
          · rw [hPc] at hPc1; cases hPc1
        · obtain ⟨_, _, _, _, _, hPc1, _⟩ := hWrite; rw [hPc] at hPc1; cases hPc1
      · exact Or.inr (Or.inr hE)
    · intro s s' hN hRead ⟨hS, hC, wl, hPc⟩
      rcases hSameCacheSafe s s' hN ⟨hS, hC⟩ with ⟨hS', _⟩ | hE
      · rcases hRead with ⟨_, wl1, hPc1, rfl⟩ | ⟨_, _, hPc1, _⟩ | ⟨_, _, _, _, _, hPc1, _⟩
        · rw [hPc] at hPc1; cases hPc1
          have hWlCur := hS.1.2.1
          unfold wlPcInputCurrent at hWlCur; rw [hPc] at hWlCur
          obtain ⟨wl', hEqOpt, hWlNm, hWlUid, _, hWlSp⟩ := hWlCur
          cases hEqOpt
          obtain ⟨hCore, liveWl, hSWl, _, hLiveUid, _, hLiveSp, hDName⟩ := hS.1.1.1.1.1.2.1
          have hCB := hS.1.1.1.1.1.1.2.2.2.1
          have hCacheU : wlCacheUnits s = s.units := by
            rw [hS.2.1]; exact hS.2.2.2.2 s.wlCacheUnitsRev hC hCB.1.2.2
          have hLiveWf := hCore.2.2.1 liveWl hSWl
          have hWlUidNe : wl.uid ≠ "" := by rw [hWlUid, ← hLiveUid]; exact hLiveWf.2.1
          have hValidTpl : validUnitTemplate wl.spec.template = true := by
            rw [hWlSp, ← hLiveSp]; exact hLiveWf.2.2.2.2.2.1
          have hRPos : 0 < workloadSpecRank d s.units := by rw [hS.2.1, hW0]; exact hPos
          obtain ⟨act, rest, hRec, hNe, hSome⟩ := reconcileWorkload_head_spec_succeeds
            hCore hDName hWlNm hWlUid hWlUidNe hWlSp hValidTpl hRPos
          cases hHas : wlHasDeleteOrphan (act :: rest)
          · refine Or.inl (Or.inr ⟨hS', wl, act, rest, 0, ?_, hNe,
              applyWorkloadAction_some_of_units_eq (s := s) hNe rfl hSome⟩)
            dsimp only
            rw [hCacheU, hRec]
            simp only [hHas, Bool.false_eq_true, ite_false, wlNextExec]
          · refine Or.inl (Or.inl ⟨hS', ?_⟩)
            dsimp only
            rw [hCacheU, hRec]
            simp only [hHas, ite_true, hS.2.1]
        · rw [hPc] at hPc1; cases hPc1
        · rw [hPc] at hPc1; cases hPc1
      · exact Or.inr hE
    · intro s ⟨hS, _, _, hPc⟩
      exact wlReadStep_enabled_reading hS.1.1.1.1.2.1 hPc
  have hA4b : leadsTo (liftState P3b) (liftState (fun s => P4 s ∨ Esc s)) tr := by
    refine wf1_rule (Next := Next cfg) (a := wlReadStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlRd
    · intro s s' hN ⟨hS, hPc⟩
      rcases hSameSafe s s' hN hS with hS' | hE
      · rcases next_post_quiescence_wlPc_cases hS.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨hS', hEq.trans hPc⟩
        · have hId := hStart.2.1; rw [hPc] at hId; cases hId
        · rcases hRead with ⟨_, _, hPc1, _⟩ | ⟨_, units1, hPc1, rfl⟩ | ⟨_, _, _, _, _, hPc1, _⟩
          · rw [hPc] at hPc1; cases hPc1
          · rw [hPc] at hPc1; cases hPc1
            obtain ⟨hCore, liveWl, hSWl, hLiveNm, hLiveUid, _, hLiveSp, hDName⟩ := hS.1.1.1.1.1.2.1
            have hLiveWf := hCore.2.2.1 liveWl hSWl
            have hRPos : 0 < workloadSpecRank d s.units := by rw [hS.2.1, hW0]; exact hPos
            obtain ⟨act, rest, hRec, hNe, hSome⟩ := reconcileWorkload_head_spec_succeeds
              hCore hDName hLiveNm hLiveUid hLiveWf.2.1 hLiveSp hLiveWf.2.2.2.2.2.1 hRPos
            refine Or.inr (Or.inl ⟨hS', liveWl, act, rest, 0, ?_, hNe,
              applyWorkloadAction_some_of_units_eq (s := s) hNe rfl hSome⟩)
            dsimp only
            rw [hSWl, ← hS.2.1, hRec]
            rfl
          · rw [hPc] at hPc1; cases hPc1
        · obtain ⟨_, _, _, _, _, hPc1, _⟩ := hWrite; rw [hPc] at hPc1; cases hPc1
      · exact Or.inr (Or.inr hE)
    · intro s s' hN hRead ⟨hS, hPc⟩
      rcases hSameSafe s s' hN hS with hS' | hE
      · rcases hRead with ⟨_, _, hPc1, _⟩ | ⟨_, units1, hPc1, rfl⟩ | ⟨_, _, _, _, _, hPc1, _⟩
        · rw [hPc] at hPc1; cases hPc1
        · rw [hPc] at hPc1; cases hPc1
          obtain ⟨hCore, liveWl, hSWl, hLiveNm, hLiveUid, _, hLiveSp, hDName⟩ := hS.1.1.1.1.1.2.1
          have hLiveWf := hCore.2.2.1 liveWl hSWl
          have hRPos : 0 < workloadSpecRank d s.units := by rw [hS.2.1, hW0]; exact hPos
          obtain ⟨act, rest, hRec, hNe, hSome⟩ := reconcileWorkload_head_spec_succeeds
            hCore hDName hLiveNm hLiveUid hLiveWf.2.1 hLiveSp hLiveWf.2.2.2.2.2.1 hRPos
          refine Or.inl ⟨hS', liveWl, act, rest, 0, ?_, hNe,
            applyWorkloadAction_some_of_units_eq (s := s) hNe rfl hSome⟩
          dsimp only
          rw [hSWl, ← hS.2.1, hRec]
          rfl
        · rw [hPc] at hPc1; cases hPc1
      · exact Or.inr hE
    · intro s ⟨hS, hPc⟩
      exact wlReadStep_enabled_verifying hS.1.1.1.1.2.1 hPc
  have hA4 : leadsTo (liftState P3) (liftState (fun s => P4 s ∨ Esc s)) tr :=
    leadsTo_or_finish
      (leadsTo_weaken (fun _ h => h)
        (fun _ h => by rcases h with (h3b | h4) | hE; exact Or.inl h3b; exact Or.inr (Or.inl h4); exact Or.inr (Or.inr hE))
        hA4a)
      hA4b
  -- Step A5: wlWriteStep commits the spec action and drops W
  have hA5 : leadsTo (liftState P4) (liftState Esc) tr := by
    refine wf1_rule (Next := Next cfg) (a := wlWriteStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlWr
    · intro s s' hN ⟨hS, wl, act, rest, retries, hPc, hNe, hSome⟩
      rcases hSameSafe s s' hN hS with hS' | hE
      · rcases next_post_quiescence_wlPc_cases hS.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨hS', wl, act, rest, retries, hEq.trans hPc, hNe,
            applyWorkloadAction_some_of_units_eq hNe (hS'.2.1.trans hS.2.1.symm) hSome⟩
        · have hId := hStart.2.1; rw [hPc] at hId; cases hId
        · rcases hRead with ⟨_, _, hPc1, _⟩ | ⟨_, _, hPc1, _⟩ | ⟨_, _, _, _, _, hPc1, _⟩ <;> (rw [hPc] at hPc1; cases hPc1)
        · obtain ⟨_, wl1, act1, rest1, retries1, hPc1, hBody⟩ := hWrite
          rw [hPc] at hPc1; cases hPc1
          obtain ⟨sApp, hApp⟩ := hSome
          simp only [hApp] at hBody; subst hBody
          have hWlCur := hS.1.2.1
          unfold wlPcInputCurrent at hWlCur; rw [hPc] at hWlCur
          obtain ⟨wl', hEqOpt, hWlNm, hWlUid, _, hWlSp⟩ := hWlCur
          cases hEqOpt
          obtain ⟨_, liveWl, hSWl, _, hLiveUid, _, _, hDName⟩ := hS.1.1.1.1.1.2.1
          have hWlPc := hS.1.1.1.1.1.1.2.2.2.2.2.1
          unfold WlPcWellFormed at hWlPc; rw [hPc] at hWlPc
          have hOrph := wlActionWellFormed_deleteOrphanFresh_of_uidInv
            hWlPc.2.2.1 hS.1.1.1.1.1.1.2.2.2.2.2.2.2.2 hSWl hLiveUid
          have hLt := applyWorkloadAction_specRank_lt hS.1.1.1.1.1.1.1 hS.1.1.1.1.1.1.2.1
            hS.1.1.1.1.1.1.2.2.1 hDName hWlNm hWlUid hWlSp hWlPc.2.2.1 hOrph hNe hApp
          rw [hS.2.1, hW0] at hLt
          exact Or.inr ⟨hS'.1, Or.inl hLt⟩
      · exact Or.inr hE
    · intro s s' hN hWrite ⟨hS, wl, act, rest, retries, hPc, hNe, hSome⟩
      have h1b' := s1bInv_step hN hS.1
      obtain ⟨_, wl1, act1, rest1, retries1, hPc1, hBody⟩ := hWrite
      rw [hPc] at hPc1; cases hPc1
      obtain ⟨sApp, hApp⟩ := hSome
      simp only [hApp] at hBody; subst hBody
      have hWlCur := hS.1.2.1
      unfold wlPcInputCurrent at hWlCur; rw [hPc] at hWlCur
      obtain ⟨wl', hEqOpt, hWlNm, hWlUid, _, hWlSp⟩ := hWlCur
      cases hEqOpt
      obtain ⟨_, liveWl, hSWl, _, hLiveUid, _, _, hDName⟩ := hS.1.1.1.1.1.2.1
      have hWlPc := hS.1.1.1.1.1.1.2.2.2.2.2.1
      unfold WlPcWellFormed at hWlPc; rw [hPc] at hWlPc
      have hOrph := wlActionWellFormed_deleteOrphanFresh_of_uidInv
        hWlPc.2.2.1 hS.1.1.1.1.1.1.2.2.2.2.2.2.2.2 hSWl hLiveUid
      have hLt := applyWorkloadAction_specRank_lt hS.1.1.1.1.1.1.1 hS.1.1.1.1.1.1.2.1
        hS.1.1.1.1.1.1.2.2.1 hDName hWlNm hWlUid hWlSp hWlPc.2.2.1 hOrph hNe hApp
      rw [hS.2.1, hW0] at hLt
      exact ⟨h1b', Or.inl hLt⟩
    · intro s ⟨hS, _, _, _, _, hPc, _, _⟩
      exact wlWriteStep_enabled hS.1.1.1.1.2.1 hPc
  have hChain : leadsTo (liftState (fun s => SameU s ∧ p' ≤ s.rev)) (liftState Esc) tr :=
    leadsTo_or_finish (leadsTo_or_trans (leadsTo_or_trans (leadsTo_or_trans hA1 hA2) hA3) hA4) hA5
  have hInit : SameU (tr 0) ∧ p' ≤ (tr 0).rev :=
    ⟨⟨h1b0, rfl, snapPropSince_init h1b0.1.1.1.1.1.2.1 rfl⟩, Nat.le_refl _⟩
  exact leadsTo_apply_zero hChain hInit

private theorem stage_s2_step_pl {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate} {p0 n1 n2 n3 : Nat} {tr : Trace ClusterState}
    (hf : ClosedFair cfg tr)
    (h1b0 : S1bInv cfg d ns p0 (tr 0))
    (hW0 : workloadSpecRank d (tr 0).units = n1)
    (hPs0 : placementSpecMeasure ns (tr 0).units = n2)
    (hPt0 : placementStatusRank ns (tr 0).units = n3)
    (hPos : 0 < n2 + n3) :
    eventually (liftState (fun s => S1bInv cfg d ns p0 s ∧
      lex3Lt (workloadSpecRank d s.units) (placementSpecMeasure ns s.units) (placementStatusRank ns s.units)
        n1 n2 n3)) tr := by
  let u0 := (tr 0).units
  let p' := (tr 0).rev
  let SameU : ClusterState → Prop := fun s =>
    S1bInv cfg d ns p0 s ∧ s.units = u0 ∧ SnapPropSince (fun snap => snap.units = u0) p' s
  let Esc : ClusterState → Prop := fun s =>
    S1bInv cfg d ns p0 s ∧
    lex3Lt (workloadSpecRank d s.units) (placementSpecMeasure ns s.units) (placementStatusRank ns s.units)
      n1 n2 n3
  have hSameSafe : ∀ s s', Next cfg s s' → SameU s → SameU s' ∨ Esc s' := by
    intro s s' hN ⟨h1b, hU, hSP⟩
    have h1b' := s1bInv_step hN h1b
    rcases s1b_step_units_or_lex3_lt hN h1b with hUEq | hLt
    · have hU' : s'.units = u0 := hUEq.trans hU
      exact Or.inl ⟨h1b', hU', snapPropSince_step h1b.1.1.1.1.1.2.1 h1b'.1.1.1.1.1.2.1 hN hSP hU'⟩
    · rw [hU, hW0, hPs0, hPt0] at hLt
      exact Or.inr ⟨h1b', hLt⟩
  have hSameCacheSafe : ∀ s s', Next cfg s s' →
      (SameU s ∧ p' ≤ s.plCacheUnitsRev) → (SameU s' ∧ p' ≤ s'.plCacheUnitsRev) ∨ Esc s' := by
    intro s s' hN ⟨hS, hC⟩
    rcases hSameSafe s s' hN hS with hS' | hE
    · exact Or.inl ⟨hS', Nat.le_trans hC (next_post_quiescence_flags hS.1.1.1.1.1.2.2.2 hN).2.2.2.2.2.1⟩
    · exact Or.inr hE
  -- Step B1: plCacheUnitsRev catches up to p'
  have hB1 : leadsTo (liftState (fun s => SameU s ∧ p' ≤ s.rev))
      (liftState (fun s => (SameU s ∧ p' ≤ s.plCacheUnitsRev) ∨ Esc s)) tr :=
    leadsTo_cache_catchup_or (Step := Next cfg) (syncStep := plSyncUnitsStep cfg)
      (inv := SameU) (esc := Esc) (getRev := ClusterState.rev) (getCacheRev := ClusterState.plCacheUnitsRev) p'
      hSameSafe
      (fun _ _ hN _ => next_rev_le hN)
      (fun _ _ hN hS => (next_post_quiescence_flags hS.1.1.1.1.1.2.2.2 hN).2.2.2.2.2.1)
      (fun _ _ _ hSync _ => by obtain ⟨_, _, hLt, _, rfl⟩ := hSync; exact hLt)
      (fun _ hS hLt => plSyncUnitsStep_enabled hS.1.1.1.1.2.2 hLt)
      hf.hNext hf.hPlSU
  -- Step B2: plPc drains to .idle
  have hB2 : leadsTo (liftState (fun s => SameU s ∧ p' ≤ s.plCacheUnitsRev))
      (liftState (fun s => ((SameU s ∧ p' ≤ s.plCacheUnitsRev) ∧ s.plPc = .idle) ∨ Esc s)) tr :=
    leadsTo_pl_drain_to_idle_or (cfg := cfg) (Step := Next cfg)
      (inv := fun s => SameU s ∧ p' ≤ s.plCacheUnitsRev) (esc := Esc)
      hSameCacheSafe
      (fun _ h => h.1.1.1.1.1.2.2)
      (fun _ _ hN h => by
        rcases next_post_quiescence_plPc_cases h.1.1.1.1.1.1.2.2.2 hN with h1 | h2 | h3 | h4
        · exact Or.inl h1
        · exact Or.inr (Or.inl h2)
        · exact Or.inr (Or.inr (Or.inl h3))
        · exact Or.inr (Or.inr (Or.inr (Or.inl h4))))
      hf.hNext hf.hPlRd hf.hPlWr
  -- Step B3: plStartStep moves .idle -> .readingNodes u for some pending u ∈ u0
  let P3 : ClusterState → Prop := fun s =>
    SameU s ∧ ∃ u act rest,
      s.plPc = .readingNodes u ∧ u ∈ u0 ∧
      reconcilePlacement { tenant := cfg.tenant, unit := u, nodes := ns } = .ok (act :: rest)
  have hB3 : leadsTo (liftState (fun s => (SameU s ∧ p' ≤ s.plCacheUnitsRev) ∧ s.plPc = .idle))
      (liftState (fun s => P3 s ∨ Esc s)) tr := by
    refine wf1_rule (Next := Next cfg) (a := plStartStep cfg) ?_ ?_ ?_ hf.hNext hf.hPlSt
    · intro s s' hN ⟨hSC, hIdle⟩
      rcases hSameCacheSafe s s' hN hSC with hSC' | hE
      · rcases next_post_quiescence_plPc_cases hSC.1.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨hSC', hEq.trans hIdle⟩
        · obtain ⟨_, _, u, act, rest, huMem, hRec, rfl⟩ := hStart
          have hCB := hSC.1.1.1.1.1.1.1.2.2.2.1
          have hCacheU : plCacheUnits s = u0 := hSC.1.2.2.2.2 s.plCacheUnitsRev hSC.2 hCB.2.1.2
          have hCacheN : plCacheNodes s = ns := s1aInv_plCacheNodes hSC.1.1.1
          rw [hCacheU] at huMem
          rw [hSC.1.1.1.1.1.1.1.1.1, hCacheN] at hRec
          exact Or.inr (Or.inl ⟨hSC'.1, u, act, rest, rfl, huMem, hRec⟩)
        · rcases hRead with ⟨_, _, hPc, _⟩ | ⟨_, _, _, _, _, _, hPc, _⟩ <;> (rw [hIdle] at hPc; cases hPc)
        · obtain ⟨_, _, _, _, _, _, hPc, _⟩ := hWrite; rw [hIdle] at hPc; cases hPc
      · exact Or.inr (Or.inr hE)
    · intro s s' hN hStart ⟨hSC, _⟩
      rcases hSameCacheSafe s s' hN hSC with hSC' | hE
      · obtain ⟨_, _, u, act, rest, huMem, hRec, rfl⟩ := hStart
        have hCB := hSC.1.1.1.1.1.1.1.2.2.2.1
        have hCacheU : plCacheUnits s = u0 := hSC.1.2.2.2.2 s.plCacheUnitsRev hSC.2 hCB.2.1.2
        have hCacheN : plCacheNodes s = ns := s1aInv_plCacheNodes hSC.1.1.1
        rw [hCacheU] at huMem
        rw [hSC.1.1.1.1.1.1.1.1.1, hCacheN] at hRec
        exact Or.inl ⟨hSC'.1, u, act, rest, rfl, huMem, hRec⟩
      · exact Or.inr hE
    · intro s ⟨⟨hS, hC⟩, hIdle⟩
      have hRPos : 0 < placementSpecRank ns s.units + placementStatusRank ns s.units := by
        by_cases h0 : placementSpecRank ns s.units = 0
        · have hM0 : placementSpecMeasure ns s.units = 0 := (placementSpecMeasure_eq_zero_iff ns s.units).mpr h0
          rw [hS.2.1, hPs0] at hM0
          have hPt : placementStatusRank ns s.units = n3 := by rw [hS.2.1, hPt0]
          omega
        · omega
      obtain ⟨u, act, rest, huMem, hRec⟩ := reconcilePlacement_nonEmpty_of_rank_pos hS.1.1.1.1.1.1.1 hRPos
      have hCB := hS.1.1.1.1.1.1.2.2.2.1
      have hCacheU : plCacheUnits s = s.units := by
        rw [hS.2.1]; exact hS.2.2.2.2 s.plCacheUnitsRev hC hCB.2.1.2
      have hCacheN : plCacheNodes s = ns := s1aInv_plCacheNodes hS.1.1
      refine ⟨_, hS.1.1.1.1.2.2, hIdle, u, act, rest, by rw [hCacheU]; exact huMem, ?_, rfl⟩
      rw [hS.1.1.1.1.1.1.1.1, hCacheN]
      exact hRec
  -- Step B4: plReadStep computes an immediately-succeeding placement action
  let P4 : ClusterState → Prop := fun s =>
    SameU s ∧ ∃ baseU nodes act rest retries,
      s.plPc = .exec baseU nodes act rest retries false ∧
      ∃ sApp, applyPlacementAction s act = some sApp
  have hB4 : leadsTo (liftState P3) (liftState (fun s => P4 s ∨ Esc s)) tr := by
    refine wf1_rule (Next := Next cfg) (a := plReadStep cfg) ?_ ?_ ?_ hf.hNext hf.hPlRd
    · intro s s' hN ⟨hS, u, act, rest, hPc, huMem, hRec⟩
      rcases hSameSafe s s' hN hS with hS' | hE
      · rcases next_post_quiescence_plPc_cases hS.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨hS', u, act, rest, hEq.trans hPc, huMem, hRec⟩
        · have hId := hStart.2.1; rw [hPc] at hId; cases hId
        · rcases hRead with ⟨_, u1, hPc1, rfl⟩ | ⟨_, _, _, _, _, _, hPc1, _⟩
          · rw [hPc] at hPc1; cases hPc1
            have hCacheN : plCacheNodes s = ns := s1aInv_plCacheNodes hS.1.1
            have hSome := applyPlacementAction_some_of_reconcile hS.1.1.1.1.1.1.1.2.2.2.1
              (by rw [hS.2.1]; exact huMem) hRec
            refine Or.inr (Or.inl ⟨hS', u, ns, act, rest, 0, ?_,
              applyPlacementAction_some_of_units_eq (s := s) rfl hSome⟩)
            dsimp only
            rw [hS.1.1.1.1.1.1.1.1, hCacheN, hRec]
          · rw [hPc] at hPc1; cases hPc1
        · obtain ⟨_, _, _, _, _, _, hPc1, _⟩ := hWrite; rw [hPc] at hPc1; cases hPc1
      · exact Or.inr (Or.inr hE)
    · intro s s' hN hRead ⟨hS, u, act, rest, hPc, huMem, hRec⟩
      rcases hSameSafe s s' hN hS with hS' | hE
      · rcases hRead with ⟨_, u1, hPc1, rfl⟩ | ⟨_, _, _, _, _, _, hPc1, _⟩
        · rw [hPc] at hPc1; cases hPc1
          have hCacheN : plCacheNodes s = ns := s1aInv_plCacheNodes hS.1.1
          have hSome := applyPlacementAction_some_of_reconcile hS.1.1.1.1.1.1.1.2.2.2.1
            (by rw [hS.2.1]; exact huMem) hRec
          refine Or.inl ⟨hS', u, ns, act, rest, 0, ?_,
            applyPlacementAction_some_of_units_eq (s := s) rfl hSome⟩
          dsimp only
          rw [hS.1.1.1.1.1.1.1.1, hCacheN, hRec]
        · rw [hPc] at hPc1; cases hPc1
      · exact Or.inr hE
    · intro s ⟨hS, _, _, _, hPc, _, _⟩
      exact plReadStep_enabled_reading hS.1.1.1.1.2.2 hPc
  -- Step B5: plWriteStep commits the placement action and drops (W, Ps, Pt)
  have hB5 : leadsTo (liftState P4) (liftState Esc) tr := by
    refine wf1_rule (Next := Next cfg) (a := plWriteStep cfg) ?_ ?_ ?_ hf.hNext hf.hPlWr
    · intro s s' hN ⟨hS, baseU, nodes, act, rest, retries, hPc, hSome⟩
      rcases hSameSafe s s' hN hS with hS' | hE
      · rcases next_post_quiescence_plPc_cases hS.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨hS', baseU, nodes, act, rest, retries, hEq.trans hPc,
            applyPlacementAction_some_of_units_eq (hS'.2.1.trans hS.2.1.symm) hSome⟩
        · have hId := hStart.2.1; rw [hPc] at hId; cases hId
        · rcases hRead with ⟨_, _, hPc1, _⟩ | ⟨_, _, _, _, _, _, hPc1, _⟩ <;> (rw [hPc] at hPc1; cases hPc1)
        · obtain ⟨_, b1, n1', a1, r1, ret1, hPc1, hBody⟩ := hWrite
          rw [hPc] at hPc1; cases hPc1
          obtain ⟨sApp, hApp⟩ := hSome
          simp only [hApp] at hBody; subst hBody
          have hPlCur := hS.1.2.2
          unfold plPcInputCurrent at hPlCur; rw [hPc] at hPlCur
          subst hPlCur
          have hPlPc := hS.1.1.1.1.1.1.2.2.2.2.2.2.1
          unfold PlPcWellFormed at hPlPc; rw [hPc] at hPlPc
          have hLt := applyPlacementAction_lex3_lt (d := d) hS.1.1.1.1.1.1.1 hS.1.1.1.1.1.1.2.1
            hS.1.1.1.1.1.1.2.2.1 hS.1.1.1.1.1.2.2.1.2 hPlPc.2.2.1 hApp
          rw [hS.2.1, hW0, hPs0, hPt0] at hLt
          exact Or.inr ⟨hS'.1, hLt⟩
      · exact Or.inr hE
    · intro s s' hN hWrite ⟨hS, baseU, nodes, act, rest, retries, hPc, hSome⟩
      have h1b' := s1bInv_step hN hS.1
      obtain ⟨_, b1, n1', a1, r1, ret1, hPc1, hBody⟩ := hWrite
      rw [hPc] at hPc1; cases hPc1
      obtain ⟨sApp, hApp⟩ := hSome
      simp only [hApp] at hBody; subst hBody
      have hPlCur := hS.1.2.2
      unfold plPcInputCurrent at hPlCur; rw [hPc] at hPlCur
      subst hPlCur
      have hPlPc := hS.1.1.1.1.1.1.2.2.2.2.2.2.1
      unfold PlPcWellFormed at hPlPc; rw [hPc] at hPlPc
      have hLt := applyPlacementAction_lex3_lt (d := d) hS.1.1.1.1.1.1.1 hS.1.1.1.1.1.1.2.1
        hS.1.1.1.1.1.1.2.2.1 hS.1.1.1.1.1.2.2.1.2 hPlPc.2.2.1 hApp
      rw [hS.2.1, hW0, hPs0, hPt0] at hLt
      exact ⟨h1b', hLt⟩
    · intro s ⟨hS, _, _, _, _, _, hPc, _⟩
      exact plWriteStep_enabled hS.1.1.1.1.2.2 hPc
  have hChain : leadsTo (liftState (fun s => SameU s ∧ p' ≤ s.rev)) (liftState Esc) tr :=
    leadsTo_or_finish (leadsTo_or_trans (leadsTo_or_trans (leadsTo_or_trans hB1 hB2) hB3) hB4) hB5
  have hInit : SameU (tr 0) ∧ p' ≤ (tr 0).rev :=
    ⟨⟨h1b0, rfl, snapPropSince_init h1b0.1.1.1.1.1.2.1 rfl⟩, Nat.le_refl _⟩
  exact leadsTo_apply_zero hChain hInit

private theorem stage_s2 {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {p0 : Nat} {tr : Trace ClusterState}
    (hf : ClosedFair cfg tr)
    (h1b0 : S1bInv cfg d ns p0 (tr 0)) :
    eventually (always (liftState (S2Inv cfg d ns p0))) tr := by
  have hReach : leadsTo (liftState (S1bInv cfg d ns p0)) (liftState (S2Inv cfg d ns p0)) tr := by
    apply leadsTo_lex3_rank
      (r1 := fun s => workloadSpecRank d s.units)
      (r2 := fun s => placementSpecMeasure ns s.units)
      (r3 := fun s => placementStatusRank ns s.units)
    intro n1 n2 n3 m ⟨h1bM, hW, hPs, hPt⟩
    by_cases hAll0 : n1 = 0 ∧ n2 = 0 ∧ n3 = 0
    · obtain ⟨rfl, rfl, rfl⟩ := hAll0
      exact eventually_now (Or.inl ⟨h1bM, hW, (placementSpecMeasure_eq_zero_iff ns _).mp hPs, hPt⟩)
    · have hfm := closedFair_suffix hf m
      by_cases hPos1 : 0 < n1
      · exact eventually_mono (fun _ h => Or.inr h)
          (stage_s2_step_wl hfm h1bM hW hPs hPt hPos1)
      · have hPos23 : 0 < n2 + n3 := by omega
        exact eventually_mono (fun _ h => Or.inr h)
          (stage_s2_step_pl hfm h1bM hW hPs hPt hPos23)
  have hAlways := stable_leadsTo_always_state hf.hNext
    (fun _ _ hN h2 => s2Inv_step hN h2) hReach
  exact leadsTo_apply_zero hAlways h1b0

private theorem stage_s3 {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {p0 : Nat} {tr : Trace ClusterState}
    (hf : ClosedFair cfg tr)
    (h2 : S2Inv cfg d ns p0 (tr 0)) :
    let p2 := (tr 0).rev
    let uStar := (tr 0).units
    eventually (always (liftState (S3Inv cfg d ns p0 p2 uStar))) tr := by
  intro p2 uStar
  have h2f0 : S2Frozen cfg d ns p0 p2 uStar (tr 0) :=
    ⟨h2, rfl, snapPropSince_init h2.1.1.1.1.1.1.2.1 rfl⟩
  have hCatch := leadsTo_cache_catchup (Step := Next cfg) (syncStep := wlSyncUnitsStep cfg)
    (inv := S2Frozen cfg d ns p0 p2 uStar)
    (getRev := ClusterState.rev) (getCacheRev := ClusterState.wlCacheUnitsRev) p2
    (fun _ _ hN hI => s2Frozen_step hN hI)
    (fun _ _ hN _ => next_rev_le hN)
    (fun _ _ hN hI => (next_post_quiescence_flags hI.1.1.1.1.1.1.2.2.2 hN).2.2.2.2.1)
    (fun _ _ _ hS _ => by obtain ⟨_, _, hLt, _, rfl⟩ := hS; exact hLt)
    (fun _ hI hLt => wlSyncUnitsStep_enabled hI.1.1.1.1.1.2.1 hLt)
    hf.hNext hf.hWlSU
  obtain ⟨k1, hk1⟩ := leadsTo_apply_zero hCatch ⟨h2f0, Nat.le_refl _⟩
  apply eventually_always_shift (k := k1)
  have hf1 := closedFair_suffix hf k1
  let InvC : ClusterState → Prop := fun s => S2Frozen cfg d ns p0 p2 uStar s ∧ p2 ≤ s.wlCacheUnitsRev
  have hInvCStep : ∀ s s', Next cfg s s' → InvC s → InvC s' :=
    fun _ _ hN ⟨hF2, hC⟩ =>
      ⟨s2Frozen_step hN hF2, Nat.le_trans hC (next_post_quiescence_flags hF2.1.1.1.1.1.1.2.2.2 hN).2.2.2.2.1⟩
  have hDrain := leadsTo_wl_drain_to_idle (cfg := cfg) (Step := Next cfg) (inv := InvC)
    hInvCStep
    (fun _ h => h.1.1.1.1.1.1.2.1)
    (fun _ _ hN h => next_post_quiescence_wlPc_cases h.1.1.1.1.1.1.1.2.2.2 hN)
    hf1.hNext hf1.hWlRd hf1.hWlWr
  have hToS3 : leadsTo (liftState InvC) (always (liftState (S3Inv cfg d ns p0 p2 uStar))) (suffix tr k1) :=
    stable_leadsTo_always_state hf1.hNext
      (fun _ _ hN h3 => s3Inv_step hN h3)
      (leadsTo_weaken (fun _ h => h)
        (fun _ ⟨⟨hF2, hC⟩, hIdle⟩ => ⟨hF2, hC, by unfold wlUnitsInputCurrent; rw [hIdle]; trivial⟩)
        hDrain)
  exact leadsTo_apply_zero hToS3 (always_now hk1)

private theorem stage_s4 {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {p0 p2 : Nat} {uStar : List UnitItem} {tr : Trace ClusterState}
    (hf : ClosedFair cfg tr)
    (h30 : S3Inv cfg d ns p0 p2 uStar (tr 0)) :
    eventually (always (liftState (fun s => S3Inv cfg d ns p0 p2 uStar s ∧ wlStatusBad s = 0))) tr := by
  let Esc4 : ClusterState → Prop := fun s => S3Inv cfg d ns p0 p2 uStar s ∧ wlStatusBad s = 0
  by_cases hBad0 : wlStatusBad (tr 0) = 0
  · exact eventually_now (always_of_stable_state hf.hNext
      (fun _ _ hN h => s3_status_zero_stable hN h) ⟨h30, hBad0⟩)
  · have hBad1 : wlStatusBad (tr 0) = 1 := by
      unfold wlStatusBad at hBad0 ⊢
      cases hs : workloadStatusSettled (tr 0)
      · rfl
      · simp only [hs, ite_true] at hBad0; exact False.elim (hBad0 trivial)
    obtain ⟨_, wl0, hSWl0, _⟩ := h30.1.1.1.1.1.1.1.2.1
    let p3 := (tr 0).rev
    let FrozenWl : ClusterState → Prop := fun s =>
      S3Inv cfg d ns p0 p2 uStar s ∧
      wlStatusBad s = 1 ∧
      s.workload = some wl0 ∧
      SnapPropSince (fun snap => snap.workload = some wl0) p3 s
    have hFrozenSafe : ∀ s s', Next cfg s s' → FrozenWl s → FrozenWl s' ∨ Esc4 s' := by
      intro s s' hN ⟨h3, hB1, hWlEq, hSP⟩
      have h3' := s3Inv_step hN h3
      rcases s3_step_workload_eq_or_status_settled hN h3 with hWEq | hZero
      · have hWl' : s'.workload = some wl0 := hWEq.trans hWlEq
        have hSet1 := workloadStatusSettled_of_specRank_zero h3.1.1.1.1.1.1.1.2.1 hWlEq h3.1.1.2.1
        have hSet2 := workloadStatusSettled_of_specRank_zero h3'.1.1.1.1.1.1.1.2.1 hWl' h3'.1.1.2.1
        have hSetEq : workloadStatusSettled s' = workloadStatusSettled s := by
          rw [hSet1, hSet2, h3'.1.2.1, h3.1.2.1]
        have hB1' : wlStatusBad s' = 1 := by unfold wlStatusBad at hB1 ⊢; rw [hSetEq]; exact hB1
        exact Or.inl ⟨h3', hB1', hWl',
          snapPropSince_step h3.1.1.1.1.1.1.1.1.2.1 h3'.1.1.1.1.1.1.1.1.2.1 hN hSP hWl'⟩
      · exact Or.inr ⟨h3', hZero⟩
    have hFrozenCacheSafe : ∀ s s', Next cfg s s' →
        (FrozenWl s ∧ p3 ≤ s.wlCacheWlRev) → (FrozenWl s' ∧ p3 ≤ s'.wlCacheWlRev) ∨ Esc4 s' := by
      intro s s' hN ⟨hFr, hC⟩
      rcases hFrozenSafe s s' hN hFr with hFr' | hE
      · exact Or.inl ⟨hFr', Nat.le_trans hC (next_post_quiescence_flags hFr.1.1.1.1.1.1.1.1.2.2.2 hN).2.2.2.1⟩
      · exact Or.inr hE
    -- Step 4.1: wlCacheWlRev catches up to p3
    have h41 : leadsTo (liftState (fun s => FrozenWl s ∧ p3 ≤ s.rev))
        (liftState (fun s => (FrozenWl s ∧ p3 ≤ s.wlCacheWlRev) ∨ Esc4 s)) tr :=
      leadsTo_cache_catchup_or (Step := Next cfg) (syncStep := wlSyncWlStep cfg)
        (inv := FrozenWl) (esc := Esc4) (getRev := ClusterState.rev) (getCacheRev := ClusterState.wlCacheWlRev) p3
        hFrozenSafe
        (fun _ _ hN _ => next_rev_le hN)
        (fun _ _ hN hFr => (next_post_quiescence_flags hFr.1.1.1.1.1.1.1.1.2.2.2 hN).2.2.2.1)
        (fun _ _ _ hSync _ => by obtain ⟨_, _, hLt, _, rfl⟩ := hSync; exact hLt)
        (fun _ hFr hLt => wlSyncWlStep_enabled hFr.1.1.1.1.1.1.1.2.1 hLt)
        hf.hNext hf.hWlSW
    -- Step 4.2: wlPc drains to .idle
    have h42 : leadsTo (liftState (fun s => FrozenWl s ∧ p3 ≤ s.wlCacheWlRev))
        (liftState (fun s => ((FrozenWl s ∧ p3 ≤ s.wlCacheWlRev) ∧ s.wlPc = .idle) ∨ Esc4 s)) tr :=
      leadsTo_wl_drain_to_idle_or (cfg := cfg) (Step := Next cfg)
        (inv := fun s => FrozenWl s ∧ p3 ≤ s.wlCacheWlRev) (esc := Esc4)
        hFrozenCacheSafe
        (fun _ h => h.1.1.1.1.1.1.1.1.2.1)
        (fun _ _ hN h => by
          rcases next_post_quiescence_wlPc_cases h.1.1.1.1.1.1.1.1.1.2.2.2 hN with h1 | h2 | h3 | h4
          · exact Or.inl h1
          · exact Or.inr (Or.inl h2)
          · exact Or.inr (Or.inr (Or.inl h3))
          · exact Or.inr (Or.inr (Or.inr (Or.inl h4))))
        hf.hNext hf.hWlRd hf.hWlWr
    -- Helper: when FrozenWl s holds, reconcileWorkload on (some wl0, uStar) emits [stAct]
    have hRecFrozen : ∀ s, FrozenWl s →
        reconcileWorkload { tenant := s.tenant, workloadName := s.workloadName, workload := some wl0, units := uStar } =
          .ok [{
            kind := .updateStatus, tenant := s.tenant,
            object := { group := groupWork, kind := kindWorkload, name := wl0.name },
            expectedRev := wl0.revision, expectedUid := "", specLeafPaths := [], unitSpec := none,
            placement := none, workloadStatus := some (targetWlStatus d uStar), statusOps := []
          }] := by
      intro s ⟨h3, hB1, hWlEq, _⟩
      have hDes := h3.1.1.1.1.1.1.1.2.1
      obtain ⟨hCore, wl1, hSWl1, hNm1, hUid1, hGen1, hSp1, hDName⟩ := hDes
      rw [hWlEq] at hSWl1; cases hSWl1
      obtain ⟨_, hWl0UidNe, _, _, _, hValidTpl, _⟩ := hCore.2.2.1 wl0 hWlEq
      have hRec := (reconcileWorkload_specRank_zero hCore hDName hNm1 hUid1 hWl0UidNe
        hGen1 hSp1 hValidTpl h3.1.1.2.1).2.2.2
      rw [h3.1.2.1] at hRec
      have hSet := workloadStatusSettled_of_specRank_zero h3.1.1.1.1.1.1.1.2.1 hWlEq h3.1.1.2.1
      have hSetF : workloadStatusSettled s = false := by
        unfold wlStatusBad at hB1
        cases hs : workloadStatusSettled s
        · rfl
        · simp only [hs, ite_true] at hB1; omega
      rw [hSetF, h3.1.2.1] at hSet
      have hNeed : (!wl0.hasStatus || !workloadStatusMatches (targetWlStatus d uStar) wl0.status) = true := by
        cases hhs : wl0.hasStatus <;> cases hms : workloadStatusMatches (targetWlStatus d uStar) wl0.status
        · rfl
        · rfl
        · rfl
        · simp only [hhs, hms, Bool.and_self] at hSet; cases hSet
      rw [hNeed] at hRec
      simpa only [ite_true] using hRec
    -- Step 4.3: wlStartStep moves .idle -> .readingUnits (some wl0)
    have h43 : leadsTo (liftState (fun s => (FrozenWl s ∧ p3 ≤ s.wlCacheWlRev) ∧ s.wlPc = .idle))
        (liftState (fun s => (FrozenWl s ∧ s.wlPc = .readingUnits (some wl0)) ∨ Esc4 s)) tr := by
      refine wf1_rule (Next := Next cfg) (a := wlStartStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlSt
      · intro s s' hN ⟨hFC, hIdle⟩
        rcases hFrozenCacheSafe s s' hN hFC with hFC' | hE
        · rcases next_post_quiescence_wlPc_cases hFC.1.1.1.1.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
          · exact Or.inl ⟨hFC', hEq.trans hIdle⟩
          · obtain ⟨_, _, _, rfl⟩ := hStart
            have hCB := hFC.1.1.1.1.1.1.1.1.1.1.2.2.2.1
            have hCW : wlCacheWl s = some wl0 := hFC.1.2.2.2.2.2 s.wlCacheWlRev hFC.2 hCB.1.1.2
            exact Or.inr (Or.inl ⟨hFC'.1, by dsimp only; rw [hCW]⟩)
          · rcases hRead with ⟨_, _, hPc, _⟩ | ⟨_, _, hPc, _⟩ | ⟨_, _, _, _, _, hPc, _⟩ <;> (rw [hIdle] at hPc; cases hPc)
          · obtain ⟨_, _, _, _, _, hPc, _⟩ := hWrite; rw [hIdle] at hPc; cases hPc
        · exact Or.inr (Or.inr hE)
      · intro s s' hN hStart ⟨hFC, _⟩
        rcases hFrozenCacheSafe s s' hN hFC with hFC' | hE
        · obtain ⟨_, _, _, rfl⟩ := hStart
          have hCB := hFC.1.1.1.1.1.1.1.1.1.1.2.2.2.1
          have hCW : wlCacheWl s = some wl0 := hFC.1.2.2.2.2.2 s.wlCacheWlRev hFC.2 hCB.1.1.2
          exact Or.inl ⟨hFC'.1, by dsimp only; rw [hCW]⟩
        · exact Or.inr hE
      · intro s ⟨⟨hFr, hC⟩, hIdle⟩
        have hCB := hFr.1.1.1.1.1.1.1.1.1.2.2.2.1
        have hCW : wlCacheWl s = some wl0 := hFr.2.2.2.2.2 s.wlCacheWlRev hC hCB.1.1.2
        have hCU : wlCacheUnits s = uStar := hFr.1.1.2.2.2.2 s.wlCacheUnitsRev hFr.1.2.1 hCB.1.2.2
        have hRec := hRecFrozen s hFr
        rw [← hCW, ← hCU] at hRec
        exact ⟨_, hFr.1.1.1.1.1.1.1.2.1, hIdle, ⟨_, [], hRec⟩, rfl⟩
    -- Step 4.4: wlReadStep computes the exact status-update action at wl0.revision
    let P44 : ClusterState → Prop := fun s =>
      FrozenWl s ∧ ∃ act,
        s.wlPc = .exec (some wl0) act [] 0 false ∧
        act.kind = .updateStatus ∧
        act.expectedRev = wl0.revision ∧
        act.workloadStatus = some (targetWlStatus d uStar)
    have h44 : leadsTo (liftState (fun s => FrozenWl s ∧ s.wlPc = .readingUnits (some wl0)))
        (liftState (fun s => P44 s ∨ Esc4 s)) tr := by
      refine wf1_rule (Next := Next cfg) (a := wlReadStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlRd
      · intro s s' hN ⟨hFr, hPc⟩
        rcases hFrozenSafe s s' hN hFr with hFr' | hE
        · rcases next_post_quiescence_wlPc_cases hFr.1.1.1.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
          · exact Or.inl ⟨hFr', hEq.trans hPc⟩
          · have hId := hStart.2.1; rw [hPc] at hId; cases hId
          · rcases hRead with ⟨_, wl1, hPc1, rfl⟩ | ⟨_, _, hPc1, _⟩ | ⟨_, _, _, _, _, hPc1, _⟩
            · rw [hPc] at hPc1; cases hPc1
              have hCB := hFr.1.1.1.1.1.1.1.1.1.2.2.2.1
              have hCU : wlCacheUnits s = uStar := hFr.1.1.2.2.2.2 s.wlCacheUnitsRev hFr.1.2.1 hCB.1.2.2
              have hRec := hRecFrozen s hFr
              let stAct : Action := {
                kind := .updateStatus, tenant := s.tenant,
                object := { group := groupWork, kind := kindWorkload, name := wl0.name },
                expectedRev := wl0.revision, expectedUid := "", specLeafPaths := [], unitSpec := none,
                placement := none, workloadStatus := some (targetWlStatus d uStar), statusOps := []
              }
              refine Or.inr (Or.inl ⟨hFr', stAct, ?_, rfl, rfl, rfl⟩)
              dsimp only
              rw [hCU, hRec]
              simp only [wlHasDeleteOrphan, List.any_cons, List.any_nil, Bool.or_false, wlNextExec]
              rfl
            · rw [hPc] at hPc1; cases hPc1
            · rw [hPc] at hPc1; cases hPc1
          · obtain ⟨_, _, _, _, _, hPc1, _⟩ := hWrite; rw [hPc] at hPc1; cases hPc1
        · exact Or.inr (Or.inr hE)
      · intro s s' hN hRead ⟨hFr, hPc⟩
        rcases hFrozenSafe s s' hN hFr with hFr' | hE
        · rcases hRead with ⟨_, wl1, hPc1, rfl⟩ | ⟨_, _, hPc1, _⟩ | ⟨_, _, _, _, _, hPc1, _⟩
          · rw [hPc] at hPc1; cases hPc1
            have hCB := hFr.1.1.1.1.1.1.1.1.1.2.2.2.1
            have hCU : wlCacheUnits s = uStar := hFr.1.1.2.2.2.2 s.wlCacheUnitsRev hFr.1.2.1 hCB.1.2.2
            have hRec := hRecFrozen s hFr
            let stAct : Action := {
              kind := .updateStatus, tenant := s.tenant,
              object := { group := groupWork, kind := kindWorkload, name := wl0.name },
              expectedRev := wl0.revision, expectedUid := "", specLeafPaths := [], unitSpec := none,
              placement := none, workloadStatus := some (targetWlStatus d uStar), statusOps := []
            }
            refine Or.inl ⟨hFr', stAct, ?_, rfl, rfl, rfl⟩
            dsimp only
            rw [hCU, hRec]
            simp only [wlHasDeleteOrphan, List.any_cons, List.any_nil, Bool.or_false, wlNextExec]
            rfl
          · rw [hPc] at hPc1; cases hPc1
          · rw [hPc] at hPc1; cases hPc1
        · exact Or.inr hE
      · intro s ⟨hFr, hPc⟩
        exact wlReadStep_enabled_reading hFr.1.1.1.1.1.1.1.2.1 hPc
    -- Step 4.5: wlWriteStep commits the status update with no CAS conflict and reaches Esc4
    have h45 : leadsTo (liftState P44) (liftState Esc4) tr := by
      refine wf1_rule (Next := Next cfg) (a := wlWriteStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlWr
      · intro s s' hN ⟨hFr, act, hPc, hk, hExp, hSt⟩
        rcases hFrozenSafe s s' hN hFr with hFr' | hE
        · rcases next_post_quiescence_wlPc_cases hFr.1.1.1.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
          · exact Or.inl ⟨hFr', act, hEq.trans hPc, hk, hExp, hSt⟩
          · have hId := hStart.2.1; rw [hPc] at hId; cases hId
          · rcases hRead with ⟨_, _, hPc1, _⟩ | ⟨_, _, hPc1, _⟩ | ⟨_, _, _, _, _, hPc1, _⟩ <;> (rw [hPc] at hPc1; cases hPc1)
          · obtain ⟨_, wl1, act1, rest1, retries1, hPc1, hBody⟩ := hWrite
            rw [hPc] at hPc1; cases hPc1
            have hApp : applyWorkloadAction s act = some (commitStore s
                (some { wl0 with revision := s.rev + 1, status := targetWlStatus d uStar, hasStatus := true })
                s.units s.nodes (some .workload) (some act.toRequest)) := by
              unfold applyWorkloadAction
              have hRevEq : wl0.revision = act.expectedRev := hExp.symm
              have hBne : (wl0.revision != act.expectedRev) = false := by
                rw [hRevEq]; exact nat_bne_self _
              simp only [hk, hFr.2.2.1, hSt, hBne, Bool.false_eq_true, ite_false]
            simp only [hApp] at hBody; subst hBody
            have h3' := s3Inv_step hN hFr.1
            have hSWl' : ({ commitStore s
                (some { wl0 with revision := s.rev + 1, status := targetWlStatus d uStar, hasStatus := true })
                s.units s.nodes (some .workload) (some act.toRequest) with wlPc := wlNextExec (some wl0) [] } : ClusterState).workload =
                some { wl0 with revision := s.rev + 1, status := targetWlStatus d uStar, hasStatus := true } := rfl
            have hSet := workloadStatusSettled_of_specRank_zero h3'.1.1.1.1.1.1.1.2.1 hSWl' h3'.1.1.2.1
            have hMat := workloadStatusMatches_target d uStar
            have hSetT : workloadStatusSettled { commitStore s
                (some { wl0 with revision := s.rev + 1, status := targetWlStatus d uStar, hasStatus := true })
                s.units s.nodes (some .workload) (some act.toRequest) with wlPc := wlNextExec (some wl0) [] } = true := by
              rw [hSet]
              change true && workloadStatusMatches (targetWlStatus d s.units) (targetWlStatus d uStar) = true
              rw [hFr.1.1.2.1, Bool.true_and]
              exact hMat
            exact Or.inr ⟨h3', by unfold wlStatusBad; simp only [hSetT, ite_true]⟩
        · exact Or.inr hE
      · intro s s' hN hWrite ⟨hFr, act, hPc, hk, hExp, hSt⟩
        obtain ⟨_, wl1, act1, rest1, retries1, hPc1, hBody⟩ := hWrite
        rw [hPc] at hPc1; cases hPc1
        have hApp : applyWorkloadAction s act = some (commitStore s
            (some { wl0 with revision := s.rev + 1, status := targetWlStatus d uStar, hasStatus := true })
            s.units s.nodes (some .workload) (some act.toRequest)) := by
          unfold applyWorkloadAction
          have hRevEq : wl0.revision = act.expectedRev := hExp.symm
          have hBne : (wl0.revision != act.expectedRev) = false := by
            rw [hRevEq]; exact nat_bne_self _
          simp only [hk, hFr.2.2.1, hSt, hBne, Bool.false_eq_true, ite_false]
        simp only [hApp] at hBody; subst hBody
        have h3' := s3Inv_step hN hFr.1
        have hSWl' : ({ commitStore s
            (some { wl0 with revision := s.rev + 1, status := targetWlStatus d uStar, hasStatus := true })
            s.units s.nodes (some .workload) (some act.toRequest) with wlPc := wlNextExec (some wl0) [] } : ClusterState).workload =
            some { wl0 with revision := s.rev + 1, status := targetWlStatus d uStar, hasStatus := true } := rfl
        have hSet := workloadStatusSettled_of_specRank_zero h3'.1.1.1.1.1.1.1.2.1 hSWl' h3'.1.1.2.1
        have hMat := workloadStatusMatches_target d uStar
        have hSetT : workloadStatusSettled { commitStore s
            (some { wl0 with revision := s.rev + 1, status := targetWlStatus d uStar, hasStatus := true })
            s.units s.nodes (some .workload) (some act.toRequest) with wlPc := wlNextExec (some wl0) [] } = true := by
          rw [hSet]
          change true && workloadStatusMatches (targetWlStatus d s.units) (targetWlStatus d uStar) = true
          rw [hFr.1.1.2.1, Bool.true_and]
          exact hMat
        exact ⟨h3', by unfold wlStatusBad; simp only [hSetT, ite_true]⟩
      · intro s ⟨hFr, _, hPc, _, _, _⟩
        exact wlWriteStep_enabled hFr.1.1.1.1.1.1.1.2.1 hPc
    have hChain : leadsTo (liftState (fun s => FrozenWl s ∧ p3 ≤ s.rev)) (liftState Esc4) tr :=
      leadsTo_or_finish (leadsTo_or_trans (leadsTo_or_trans (leadsTo_or_trans h41 h42) h43) h44) h45
    have hAlways := stable_leadsTo_always_state hf.hNext
      (fun _ _ hN h => s3_status_zero_stable hN h) hChain
    have hInit : FrozenWl (tr 0) ∧ p3 ≤ (tr 0).rev :=
      ⟨⟨h30, hBad1, hSWl0, snapPropSince_init h30.1.1.1.1.1.1.1.1.2.1 hSWl0⟩, Nat.le_refl _⟩
    exact leadsTo_apply_zero hAlways hInit

/-! ### Section 5: Main Closed Two-Layer CORE/ESR Theorem -/

theorem two_layer_composed_core_esr_proof (cfg : ClusterConfig) (d : DesiredWorkload)
    (ns : List NodeCandidate) (tr : Trace ClusterState)
    (hSpec : Spec cfg tr) :
    scopesDisjoint (workloadControllerScope [cfg.tenant]) (unitPlacementControllerScope [cfg.tenant]) = true ∧
    always (WorkloadGuarantee cfg) tr ∧
    always (PlacementGuarantee cfg) tr ∧
    leadsTo
      (always (fun t =>
        liftState (workloadDesiredStable cfg d) t ∧
        liftState (nodesStable ns) t))
      (always (fun t =>
        liftState (workloadMatched cfg d) t ∧
        liftState (placementMatched ns) t)) tr := by
  obtain ⟨hInit, hNext, hFaults, hWlR, hPlR, hWlSW, hWlSU, hPlSU, hPlSN,
          hWlSt, hWlRd, hWlWr, hPlSt, hPlRd, hPlWr⟩ := hSpec
  have hFair : ClosedFair cfg tr :=
    ⟨hNext, hWlR, hPlR, hWlSW, hWlSU, hPlSU, hPlSN, hWlSt, hWlRd, hWlWr, hPlSt, hPlRd, hPlWr⟩
  have hInvAll : always (liftState (ClusterInv cfg)) tr := always_clusterInv hInit hNext
  refine ⟨two_layer_scopes_disjoint [cfg.tenant] [cfg.tenant],
          workload_guarantee_proof cfg tr hInit hNext,
          placement_guarantee_proof cfg tr hInit hNext, ?_⟩
  intro k hStab
  have hFaultsK : eventually (always (liftState (fun s => s.faultsStopped = true))) (suffix tr k) :=
    leadsTo_of_eventually_always (P := fun _ => True) hFaults k trivial
  obtain ⟨kF, hkF⟩ := hFaultsK
  apply eventually_always_shift (k := kF)
  have hQ0 : BaseQ cfg d ns (suffix (suffix tr k) kF 0) := by
    have hInvKF : ClusterInv cfg (suffix (suffix tr k) kF 0) := by
      have h1 := always_suffix (always_suffix hInvAll k) kF 0
      rw [suffix_zero] at h1
      exact h1
    have hStabKF := hStab kF
    have hF0 : (suffix (suffix tr k) kF 0).faultsStopped = true := always_now hkF
    exact ⟨hInvKF, ⟨storeWellFormed_to_core hStabKF.1.1, hStabKF.1.2⟩, hStabKF.2, hF0⟩
  have hf0 := closedFair_suffix (closedFair_suffix hFair k) kF
  have hStab0 := always_suffix hStab kF
  -- S0: faults stopped & both controllers running
  obtain ⟨k0, hk0⟩ := stage_s0 hf0 hQ0
  apply eventually_always_shift (k := k0)
  have hf1 := closedFair_suffix hf0 k0
  have hStab1 := always_suffix hStab0 k0
  -- S1a: workload & node caches caught up to p0
  obtain ⟨k1, hk1⟩ := stage_s1a hf1 (always_now hk0)
  apply eventually_always_shift (k := k1)
  have hf2 := closedFair_suffix hf1 k1
  have hStab2 := always_suffix hStab1 k1
  -- S1b: stale in-progress passes drained; inputs current permanently
  obtain ⟨k2, hk2⟩ := stage_s1b hf2 (always_now hk1)
  apply eventually_always_shift (k := k2)
  have hf3 := closedFair_suffix hf2 k2
  have hStab3 := always_suffix hStab2 k2
  -- S2: lexicographic (W, Ps, Pt) -> (0, 0, 0)
  obtain ⟨k3, hk3⟩ := stage_s2 hf3 (always_now hk2)
  apply eventually_always_shift (k := k3)
  have hf4 := closedFair_suffix hf3 k3
  have hStab4 := always_suffix hStab3 k3
  -- S3: units permanently frozen; wlCacheUnits caught up & wlUnitsInputCurrent
  obtain ⟨k4, hk4⟩ := stage_s3 hf4 (always_now hk3)
  apply eventually_always_shift (k := k4)
  have hf5 := closedFair_suffix hf4 k4
  have hStab5 := always_suffix hStab4 k4
  -- S4: wlStatusBad -> 0 permanently
  obtain ⟨k5, hk5⟩ := stage_s4 hf5 (always_now hk4)
  refine ⟨k5, fun j => ?_⟩
  obtain ⟨h3, hBad0⟩ := hk5 j
  have hStabJ := always_suffix hStab5 k5 j
  have hDes := h3.1.1.1.1.1.1.1.2.1
  have hNd := h3.1.1.1.1.1.1.1.2.2.1
  have hW0 := h3.1.1.2.1
  have hPs0 := h3.1.1.2.2.1
  have hPt0 := h3.1.1.2.2.2
  obtain ⟨_, wlJ, hSWlJ, hNmJ, hUidJ, hGenJ, hSpJ, _⟩ := hDes
  have hWlMatch : workloadMatched cfg d _ :=
    ⟨hStabJ.1.1, wlJ, hSWlJ, hNmJ, hUidJ, hGenJ, hSpJ,
     by unfold workloadRank; rw [hW0, hBad0]⟩
  have hPlMatch : placementMatched ns _ :=
    ⟨hNd.1, by unfold placementRank; rw [hPs0, hPt0]⟩
  exact ⟨hWlMatch, hPlMatch⟩

/-! ### Section 6: Closed Absent-Parent Orphan-GC ESR Theorem (`workload_absent_gc_esr`) -/

private def BaseAbsQ (cfg : ClusterConfig) (ns : List NodeCandidate) (s : ClusterState) : Prop :=
  ClusterInv cfg s ∧
  s.workload = none ∧
  nodesStable ns s ∧
  s.faultsStopped = true

private def AbsS0Inv (cfg : ClusterConfig) (ns : List NodeCandidate) (s : ClusterState) : Prop :=
  BaseAbsQ cfg ns s ∧ s.wlCrashed = false ∧ s.plCrashed = false

private def PAbsInputs (ns : List NodeCandidate) (snap : StoreSnap) : Prop :=
  snap.workload = none ∧ snap.nodes = ns

private def AbsS0WithP0 (cfg : ClusterConfig) (ns : List NodeCandidate) (p0 : Nat)
    (s : ClusterState) : Prop :=
  AbsS0Inv cfg ns s ∧ SnapPropSince (PAbsInputs ns) p0 s

private def AbsS1aInv (cfg : ClusterConfig) (ns : List NodeCandidate) (p0 : Nat)
    (s : ClusterState) : Prop :=
  AbsS0WithP0 cfg ns p0 s ∧ p0 ≤ s.wlCacheWlRev ∧ p0 ≤ s.plCacheNodesRev

private def wlPcInputAbsent (s : ClusterState) : Prop :=
  match s.wlPc with
  | .idle => True
  | .readingUnits wlOpt => wlOpt = none
  | .verifyingParent _ => True
  | .exec wlOpt _ _ _ _ => wlOpt = none

private def AbsS1bInv (cfg : ClusterConfig) (ns : List NodeCandidate) (p0 : Nat)
    (s : ClusterState) : Prop :=
  AbsS1aInv cfg ns p0 s ∧ wlPcInputAbsent s ∧ plPcInputCurrent ns s

private theorem baseAbsQ_step {cfg : ClusterConfig} {ns : List NodeCandidate}
    {s s' : ClusterState} (hNext : Next cfg s s') (hQ : BaseAbsQ cfg ns s) :
    BaseAbsQ cfg ns s' := by
  obtain ⟨hInv, hNone, hNd, hF⟩ := hQ
  have hInv' := next_preserves_clusterInv hInv hNext
  have hFlags := next_post_quiescence_flags hF hNext
  obtain ⟨_, hNoneFrame, hNodes⟩ := next_post_quiescence_inputs_frame hF hNext
  exact ⟨hInv', hNoneFrame hNone, ⟨hNodes.trans hNd.1, hNd.2⟩, hFlags.1⟩

private theorem absS0Inv_step {cfg : ClusterConfig} {ns : List NodeCandidate}
    {s s' : ClusterState} (hNext : Next cfg s s') (h0 : AbsS0Inv cfg ns s) :
    AbsS0Inv cfg ns s' := by
  have hFlags := next_post_quiescence_flags h0.1.2.2.2 hNext
  exact ⟨baseAbsQ_step hNext h0.1, hFlags.2.1 h0.2.1, hFlags.2.2.1 h0.2.2⟩

private theorem absS0WithP0_step {cfg : ClusterConfig} {ns : List NodeCandidate}
    {p0 : Nat} {s s' : ClusterState} (hNext : Next cfg s s') (h0 : AbsS0WithP0 cfg ns p0 s) :
    AbsS0WithP0 cfg ns p0 s' := by
  have hS0' := absS0Inv_step hNext h0.1
  have hP' : PAbsInputs ns (currentStoreSnap s') := ⟨hS0'.1.2.1, hS0'.1.2.2.1.1⟩
  exact ⟨hS0', snapPropSince_step h0.1.1.1.2.1 hS0'.1.1.2.1 hNext h0.2 hP'⟩

private theorem absS1aInv_step {cfg : ClusterConfig} {ns : List NodeCandidate}
    {p0 : Nat} {s s' : ClusterState} (hNext : Next cfg s s') (h1a : AbsS1aInv cfg ns p0 s) :
    AbsS1aInv cfg ns p0 s' := by
  have hFlags := next_post_quiescence_flags h1a.1.1.1.2.2.2 hNext
  exact ⟨absS0WithP0_step hNext h1a.1,
    Nat.le_trans h1a.2.1 hFlags.2.2.2.1,
    Nat.le_trans h1a.2.2 hFlags.2.2.2.2.2.2⟩

private theorem absS1aInv_wlCacheWl {cfg : ClusterConfig} {ns : List NodeCandidate}
    {p0 : Nat} {s : ClusterState} (h1a : AbsS1aInv cfg ns p0 s) :
    wlCacheWl s = none := by
  have hCB := h1a.1.1.1.1.2.2.2.1
  exact (h1a.1.2.2.2 s.wlCacheWlRev h1a.2.1 hCB.1.1.2).1

private theorem absS1aInv_plCacheNodes {cfg : ClusterConfig} {ns : List NodeCandidate}
    {p0 : Nat} {s : ClusterState} (h1a : AbsS1aInv cfg ns p0 s) :
    plCacheNodes s = ns := by
  have hCB := h1a.1.1.1.1.2.2.2.1
  exact (h1a.1.2.2.2 s.plCacheNodesRev h1a.2.2 hCB.2.2.2).2

private theorem absS1a_preserves_wlPcInputAbsent {cfg : ClusterConfig} {ns : List NodeCandidate}
    {p0 : Nat} {s s' : ClusterState}
    (hNext : Next cfg s s') (h1a : AbsS1aInv cfg ns p0 s) (hCur : wlPcInputAbsent s) :
    wlPcInputAbsent s' := by
  rcases next_post_quiescence_wlPc_cases h1a.1.1.1.2.2.2 hNext with hEq | hStart | hRead | hWrite
  · unfold wlPcInputAbsent at hCur ⊢; rw [hEq]; exact hCur
  · obtain ⟨_, _, _, rfl⟩ := hStart
    exact absS1aInv_wlCacheWl h1a
  · rcases hRead with ⟨_, wlOpt, hPc, rfl⟩ | ⟨_, units, _, rfl⟩ | ⟨_, wlOpt, act, rest, retries, hPc, rfl⟩
    · unfold wlPcInputAbsent at hCur; rw [hPc] at hCur
      unfold wlPcInputAbsent
      cases reconcileWorkload { tenant := s.tenant, workloadName := s.workloadName, workload := wlOpt, units := wlCacheUnits s } with
      | error _ => trivial
      | ok acts =>
        cases hHas : wlHasDeleteOrphan acts
        · simp only [hHas, Bool.false_eq_true, ite_false]
          cases acts with
          | nil => trivial
          | cons _ _ => exact hCur
        · simp only [hHas, ite_true]
    · unfold wlPcInputAbsent
      cases reconcileWorkload { tenant := s.tenant, workloadName := s.workloadName, workload := s.workload, units := units } with
      | error _ => trivial
      | ok acts =>
        cases acts with
        | nil => trivial
        | cons _ _ => exact h1a.1.1.1.2.1
    · unfold wlPcInputAbsent at hCur; rw [hPc] at hCur
      unfold wlPcInputAbsent
      cases wlRecomputeAction s.tenant s.workloadName wlOpt act s with
      | some _ => exact hCur
      | none =>
        cases rest with
        | nil => trivial
        | cons _ _ => exact hCur
  · obtain ⟨_, wlOpt, act, rest, retries, hPc, hBody⟩ := hWrite
    unfold wlPcInputAbsent at hCur; rw [hPc] at hCur
    cases hApp : applyWorkloadAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      unfold wlPcInputAbsent
      cases rest with
      | nil => trivial
      | cons _ _ => exact hCur
    | none =>
      simp only [hApp] at hBody
      split at hBody <;> split at hBody
      · subst hBody; unfold wlPcInputAbsent; cases rest with | nil => trivial | cons _ _ => exact hCur
      · subst hBody; unfold wlPcInputAbsent; dsimp only [decideRetry]
        by_cases hlt : retries < maxImmediateRetries
        · simp only [hlt, ite_true]; exact hCur
        · simp only [hlt, ite_false]
      · subst hBody; unfold wlPcInputAbsent; cases rest with | nil => trivial | cons _ _ => exact hCur
      · subst hBody; unfold wlPcInputAbsent; dsimp only [decideRetry]
        by_cases hlt : retries < maxImmediateRetries
        · simp only [hlt, ite_true]; exact hCur
        · simp only [hlt, ite_false]

private theorem absS1a_preserves_plPcInputCurrent {cfg : ClusterConfig} {ns : List NodeCandidate}
    {p0 : Nat} {s s' : ClusterState}
    (hNext : Next cfg s s') (h1a : AbsS1aInv cfg ns p0 s) (hCur : plPcInputCurrent ns s) :
    plPcInputCurrent ns s' := by
  rcases next_post_quiescence_plPc_cases h1a.1.1.1.2.2.2 hNext with hEq | hStart | hRead | hWrite
  · unfold plPcInputCurrent at hCur ⊢; rw [hEq]; exact hCur
  · obtain ⟨_, _, _, _, _, _, _, rfl⟩ := hStart
    trivial
  · rcases hRead with ⟨_, u, _, rfl⟩ | ⟨_, baseU, nodes, act, rest, retries, hPc, rfl⟩
    · unfold plPcInputCurrent
      dsimp only
      cases reconcilePlacement { tenant := s.tenant, unit := u, nodes := plCacheNodes s } with
      | error _ => trivial
      | ok acts =>
        cases acts with
        | nil => trivial
        | cons _ _ => exact absS1aInv_plCacheNodes h1a
    · unfold plPcInputCurrent at hCur; rw [hPc] at hCur
      unfold plPcInputCurrent
      dsimp only
      cases hFind : findUnit s.units act.object.name with
      | none => dsimp only
      | some cur =>
        dsimp only
        cases hRec : reconcilePlacement { tenant := s.tenant, unit := cur, nodes := nodes } with
        | error _ => dsimp only
        | ok acts =>
          dsimp only
          cases hFK : plFindActionOfKind act.kind acts with
          | some _ => dsimp only; exact hCur
          | none =>
            dsimp only
            cases hRe : plRecomputeFrom s.tenant cur nodes rest with
            | idle => dsimp only
            | readingNodes _ => dsimp only
            | exec b' n' a' r' ret' nr' =>
              dsimp only
              exact (plRecomputeFrom_nodes hRe).trans hCur
  · obtain ⟨_, baseU, nodes, act, rest, retries, hPc, hBody⟩ := hWrite
    unfold plPcInputCurrent at hCur; rw [hPc] at hCur
    cases hApp : applyPlacementAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      unfold plPcInputCurrent
      dsimp only
      cases hFind : findUnit sApp.units act.object.name with
      | none => dsimp only
      | some u' =>
        dsimp only
        cases hRe : plRecomputeFrom s.tenant u' nodes rest with
        | idle => dsimp only
        | readingNodes _ => dsimp only
        | exec b' n' a' r' ret' nr' =>
          dsimp only
          exact (plRecomputeFrom_nodes hRe).trans hCur
    | none =>
      simp only [hApp] at hBody
      split at hBody
      · subst hBody; trivial
      · subst hBody
        change plPcInputCurrent ns { s with
          plPc := if retries < maxImmediateRetries then .exec baseU nodes act rest (retries + 1) true else .idle,
          plRocRetries := s.plRocRetries + 1, lastActor := some .placement, lastRequest := some act.toRequest }
        by_cases hlt : retries < maxImmediateRetries
        · simp only [hlt, ite_true]; exact hCur
        · simp only [hlt, ite_false]; trivial

private theorem absS1bInv_step {cfg : ClusterConfig} {ns : List NodeCandidate}
    {p0 : Nat} {s s' : ClusterState} (hNext : Next cfg s s') (h1b : AbsS1bInv cfg ns p0 s) :
    AbsS1bInv cfg ns p0 s' :=
  ⟨absS1aInv_step hNext h1b.1,
   absS1a_preserves_wlPcInputAbsent hNext h1b.1 h1b.2.1,
   absS1a_preserves_plPcInputCurrent hNext h1b.1 h1b.2.2⟩

private theorem unitsWorkloadSame_length {us1 us2 : List UnitItem}
    (h : UnitsWorkloadSame us1 us2) : us1.length = us2.length := by
  induction h with
  | nil => rfl
  | cons _ _ ih => simp only [List.length_cons, ih]

private theorem applyPlacementAction_absent_lex3_lt {cfg : ClusterConfig}
    {ns : List NodeCandidate}
    {s s' : ClusterState} {baseUnit : UnitItem} {act : Action}
    (hWf : CoreStoreWF cfg s)
    (hWf' : CoreStoreWF cfg s')
    (hHist : HistoryWellFormed cfg s)
    (hRSI : RevStableInterval s)
    (hNdNs : nodesNoDup ns)
    (hAct : PlActionWellFormed cfg s baseUnit ns act)
    (hApp : applyPlacementAction s act = some s') :
    lex3Lt
      (absentWorkloadSpecRank cfg.workloadName s'.units) (placementSpecMeasure ns s'.units) (placementStatusRank ns s'.units)
      (absentWorkloadSpecRank cfg.workloadName s.units) (placementSpecMeasure ns s.units) (placementStatusRank ns s.units) := by
  have hSame := (applyPlacementAction_preserves_workload hApp).2.2
  have hLenS : (collectOwnedUnits cfg.workloadName s.units).length = s.units.length :=
    (collectOwnedUnits_perm cfg.workloadName s.units hWf.2.2.2.1
      (fun u hu => (hWf.2.2.2.2 u hu).2.2.2.1)).length_eq
  have hLenS' : (collectOwnedUnits cfg.workloadName s'.units).length = s'.units.length :=
    (collectOwnedUnits_perm cfg.workloadName s'.units hWf'.2.2.2.1
      (fun u hu => (hWf'.2.2.2.2 u hu).2.2.2.1)).length_eq
  have hAbsEq : absentWorkloadSpecRank cfg.workloadName s'.units =
      absentWorkloadSpecRank cfg.workloadName s.units := by
    unfold absentWorkloadSpecRank
    rw [hLenS, hLenS', unitsWorkloadSame_length hSame]
  let dummyD : DesiredWorkload := {
    name := cfg.workloadName, uid := "dummy", generation := 0,
    spec := { replicas := 0, template := defaultTemplate, refs := [] }
  }
  by_cases hPat : act.kind = .patchStatus
  · obtain ⟨_, hPs, hPt⟩ := applyPlacementAction_statusRank_lt (d := dummyD) hWf hHist hRSI hAct hPat hApp
    exact Or.inr (Or.inr ⟨hAbsEq, hPs, hPt⟩)
  · have hPs := applyPlacementAction_specMeasure_lt hWf hHist hRSI hNdNs hAct hPat hApp
    exact Or.inr (Or.inl ⟨hAbsEq, hPs⟩)

private theorem absS1b_step_units_or_lex3_lt {cfg : ClusterConfig}
    {ns : List NodeCandidate} {p0 : Nat} {s s' : ClusterState}
    (hNext : Next cfg s s') (h1b : AbsS1bInv cfg ns p0 s) :
    s'.units = s.units ∨
    lex3Lt
      (absentWorkloadSpecRank cfg.workloadName s'.units) (placementSpecMeasure ns s'.units) (placementStatusRank ns s'.units)
      (absentWorkloadSpecRank cfg.workloadName s.units) (placementSpecMeasure ns s.units) (placementStatusRank ns s.units) := by
  have h1b' := absS1bInv_step hNext h1b
  obtain ⟨h1a, hWlCur, hPlCur⟩ := h1b
  obtain ⟨⟨⟨hInv, _, hNd, hF⟩, _, _⟩, _⟩ := h1a.1
  rcases hNext with hCom | hWl | hPl
  · rw [commonStep_post_quiescence_eq hF hCom]; exact Or.inl rfl
  · rcases hWl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, rfl⟩ |
        (⟨_, _, _, rfl⟩ | ⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩) | ⟨_, wlOpt, act, rest, retries, hPc, hBody⟩ | hFail
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · cases hApp : applyWorkloadAction s act with
      | none =>
        simp only [hApp] at hBody
        split at hBody <;> split at hBody <;> (subst hBody; exact Or.inl rfl)
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        unfold wlPcInputAbsent at hWlCur; rw [hPc] at hWlCur
        subst hWlCur
        have hWlPc := hInv.2.2.2.2.2.1
        unfold WlPcWellFormed at hWlPc; rw [hPc] at hWlPc
        have hLt := applyWorkloadAction_absentSpecRank_lt hInv.1 hWlPc.2.2.1 hApp
        exact Or.inr (Or.inl hLt)
    · have h1 := hFail.1; rw [hF] at h1; cases h1
  · rcases hPl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩ |
        (⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩) | ⟨_, baseU, nodes, act, rest, retries, hPc, hBody⟩ | hFail
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · cases hApp : applyPlacementAction s act with
      | none =>
        simp only [hApp] at hBody
        split at hBody <;> (subst hBody; exact Or.inl rfl)
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        unfold plPcInputCurrent at hPlCur; rw [hPc] at hPlCur
        subst hPlCur
        have hPlPc := hInv.2.2.2.2.2.2.1
        unfold PlPcWellFormed at hPlPc; rw [hPc] at hPlPc
        have hCoreSApp : CoreStoreWF cfg sApp := h1b'.1.1.1.1.1.1
        have hLt := applyPlacementAction_absent_lex3_lt hInv.1 hCoreSApp hInv.2.1 hInv.2.2.1
          hNd.2 hPlPc.2.2.1 hApp
        exact Or.inr hLt
    · have h1 := hFail.1; rw [hF] at h1; cases h1

private theorem reconcileWorkload_absent_head_succeeds {cfg : ClusterConfig} {s : ClusterState}
    (hWf : CoreStoreWF cfg s)
    (hRankPos : 0 < absentWorkloadSpecRank cfg.workloadName s.units) :
    ∃ act rest,
      reconcileWorkload { tenant := s.tenant, workloadName := s.workloadName, workload := none, units := s.units } =
        .ok (act :: rest) ∧
      act.kind ≠ .updateStatus ∧
      ∃ sApp, applyWorkloadAction s act = some sApp := by
  have hLab : isLabel s.tenant = true := by rw [hWf.1]; exact cfg.validTenant
  have hSub : isSubdomain s.workloadName = true := by rw [hWf.2.1]; exact cfg.validName
  have hnd : unitsNoDup s.units := hWf.2.2.2.1
  have hOwn : ∀ u, u ∈ s.units → u.spec.owner = [qualifiedWorkload, s.workloadName] := by
    intro u hu; rw [hWf.2.1]; exact (hWf.2.2.2.2 u hu).2.2.2.1
  have hp := collectOwnedUnits_props s.workloadName s.units hnd hOwn
  have hRecEq : reconcileWorkload { tenant := s.tenant, workloadName := s.workloadName, workload := none, units := s.units } =
      .ok (wlOrphanDeleteActs s.tenant (collectOwnedUnits s.workloadName s.units)) := by
    unfold reconcileWorkload
    simp only [hLab, hSub, Bool.not_true, Bool.false_eq_true, ite_false]
  rw [hRecEq]
  cases hC : collectOwnedUnits s.workloadName s.units with
  | nil =>
    exfalso
    unfold absentWorkloadSpecRank at hRankPos
    rw [← hWf.2.1, hC] at hRankPos
    simp only [List.length_nil] at hRankPos
    omega
  | cons u us =>
    unfold wlOrphanDeleteActs
    rw [List.map_cons]
    refine ⟨_, _, rfl, (fun h => by cases h), ?_⟩
    have huMem : u ∈ s.units := (hp.2.1 u).mp (by rw [hC]; exact List.mem_cons_self)
    have hFind : findUnit s.units u.name = some u := findUnit_of_mem_nodup hnd huMem
    obtain ⟨huUidNe, huRevPos, _⟩ := hWf.2.2.2.2 u huMem
    have huRevNe0 : (u.revision == 0) = false := nat_beq_zero_of_pos huRevPos
    have huUidBeq : (u.uid == "") = false := str_beq_empty_of_ne huUidNe
    unfold applyWorkloadAction
    simp only [huRevNe0, huUidBeq, Bool.or_self, Bool.false_eq_true, ite_false,
      hFind, nat_bne_self u.revision, str_bne_self u.uid]
    exact ⟨_, rfl⟩

private theorem stage_abs_s0 {cfg : ClusterConfig} {ns : List NodeCandidate}
    {tr : Trace ClusterState}
    (hf : ClosedFair cfg tr)
    (hQ0 : BaseAbsQ cfg ns (tr 0)) :
    eventually (always (liftState (AbsS0Inv cfg ns))) tr := by
  have hWlLead := leadsTo_wl_restarted (cfg := cfg) (Step := Next cfg) (inv := BaseAbsQ cfg ns)
    (fun _ _ hN hQ => baseAbsQ_step hN hQ)
    (fun _ hQ => hQ.2.2.2)
    (fun _ _ hN hQ hRun => (next_post_quiescence_flags hQ.2.2.2 hN).2.1 hRun)
    hf.hNext hf.hWlR
  obtain ⟨k1, hk1⟩ := leadsTo_apply_zero hWlLead hQ0
  apply eventually_always_shift (k := k1)
  have hf1 := closedFair_suffix hf k1
  have hInv1Step : ∀ s s', Next cfg s s' →
      (BaseAbsQ cfg ns s ∧ s.wlCrashed = false) → (BaseAbsQ cfg ns s' ∧ s'.wlCrashed = false) :=
    fun _ _ hN ⟨hQ, hR⟩ => ⟨baseAbsQ_step hN hQ, (next_post_quiescence_flags hQ.2.2.2 hN).2.1 hR⟩
  have hPlLead := leadsTo_pl_restarted (cfg := cfg) (Step := Next cfg)
    (inv := fun s => BaseAbsQ cfg ns s ∧ s.wlCrashed = false)
    hInv1Step
    (fun _ h => h.1.2.2.2)
    (fun _ _ hN h hRun => (next_post_quiescence_flags h.1.2.2.2 hN).2.2.1 hRun)
    hf1.hNext hf1.hPlR
  have h01 : BaseAbsQ cfg ns (suffix tr k1 0) ∧ (suffix tr k1 0).wlCrashed = false := always_now hk1
  have hEv := leadsTo_apply_zero hPlLead h01
  exact eventually_mono (fun _ hAlw => always_mono (fun _ ⟨⟨hQ, hW⟩, hP⟩ => ⟨hQ, hW, hP⟩) hAlw) hEv

private theorem stage_abs_s1a {cfg : ClusterConfig} {ns : List NodeCandidate}
    {tr : Trace ClusterState}
    (hf : ClosedFair cfg tr)
    (hS0 : AbsS0Inv cfg ns (tr 0)) :
    let p0 := (tr 0).rev
    eventually (always (liftState (AbsS1aInv cfg ns p0))) tr := by
  intro p0
  have hP0 : AbsS0WithP0 cfg ns p0 (tr 0) :=
    ⟨hS0, snapPropSince_init hS0.1.1.2.1 ⟨hS0.1.2.1, hS0.1.2.2.1.1⟩⟩
  have hWlCatch := leadsTo_cache_catchup (Step := Next cfg) (syncStep := wlSyncWlStep cfg)
    (inv := AbsS0WithP0 cfg ns p0) (getRev := ClusterState.rev) (getCacheRev := ClusterState.wlCacheWlRev) p0
    (fun _ _ hN hI => absS0WithP0_step hN hI)
    (fun _ _ hN _ => next_rev_le hN)
    (fun _ _ hN hI => (next_post_quiescence_flags hI.1.1.2.2.2 hN).2.2.2.1)
    (fun _ _ _ hS _ => by obtain ⟨_, _, hLt, _, rfl⟩ := hS; exact hLt)
    (fun _ hI hLt => wlSyncWlStep_enabled hI.1.2.1 hLt)
    hf.hNext hf.hWlSW
  have hPlCatch := leadsTo_cache_catchup (Step := Next cfg) (syncStep := plSyncNodesStep cfg)
    (inv := AbsS0WithP0 cfg ns p0) (getRev := ClusterState.rev) (getCacheRev := ClusterState.plCacheNodesRev) p0
    (fun _ _ hN hI => absS0WithP0_step hN hI)
    (fun _ _ hN _ => next_rev_le hN)
    (fun _ _ hN hI => (next_post_quiescence_flags hI.1.1.2.2.2 hN).2.2.2.2.2.2)
    (fun _ _ _ hS _ => by obtain ⟨_, _, hLt, _, rfl⟩ := hS; exact hLt)
    (fun _ hI hLt => plSyncNodesStep_enabled hI.1.2.2 hLt)
    hf.hNext hf.hPlSN
  have hEv1 := leadsTo_apply_zero hWlCatch ⟨hP0, Nat.le_refl _⟩
  have hEv2 := leadsTo_apply_zero hPlCatch ⟨hP0, Nat.le_refl _⟩
  exact eventually_mono
    (fun _ hAlw => always_mono (fun _ ⟨⟨hI, hW⟩, ⟨_, hP⟩⟩ => ⟨hI, hW, hP⟩) hAlw)
    (eventually_always_and hEv1 hEv2)

private theorem stage_abs_s1b {cfg : ClusterConfig} {ns : List NodeCandidate}
    {p0 : Nat} {tr : Trace ClusterState}
    (hf : ClosedFair cfg tr)
    (h1a : AbsS1aInv cfg ns p0 (tr 0)) :
    eventually (always (liftState (AbsS1bInv cfg ns p0))) tr := by
  have hWlDrain := leadsTo_wl_drain_to_idle (cfg := cfg) (Step := Next cfg)
    (inv := AbsS1aInv cfg ns p0)
    (fun _ _ hN hI => absS1aInv_step hN hI)
    (fun _ hI => hI.1.1.2.1)
    (fun _ _ hN hI => next_post_quiescence_wlPc_cases hI.1.1.1.2.2.2 hN)
    hf.hNext hf.hWlRd hf.hWlWr
  have hWlCur : leadsTo (liftState (AbsS1aInv cfg ns p0))
      (always (liftState (fun s => AbsS1aInv cfg ns p0 s ∧ wlPcInputAbsent s))) tr :=
    stable_leadsTo_always_state hf.hNext
      (fun _ _ hN ⟨hI, hC⟩ => ⟨absS1aInv_step hN hI, absS1a_preserves_wlPcInputAbsent hN hI hC⟩)
      (leadsTo_weaken (fun _ h => h)
        (fun _ ⟨hI, hId⟩ => ⟨hI, by unfold wlPcInputAbsent; rw [hId]; trivial⟩)
        hWlDrain)
  have hPlDrain := leadsTo_pl_drain_to_idle (cfg := cfg) (Step := Next cfg)
    (inv := AbsS1aInv cfg ns p0)
    (fun _ _ hN hI => absS1aInv_step hN hI)
    (fun _ hI => hI.1.1.2.2)
    (fun _ _ hN hI => next_post_quiescence_plPc_cases hI.1.1.1.2.2.2 hN)
    hf.hNext hf.hPlRd hf.hPlWr
  have hPlCur : leadsTo (liftState (AbsS1aInv cfg ns p0))
      (always (liftState (fun s => AbsS1aInv cfg ns p0 s ∧ plPcInputCurrent ns s))) tr :=
    stable_leadsTo_always_state hf.hNext
      (fun _ _ hN ⟨hI, hC⟩ => ⟨absS1aInv_step hN hI, absS1a_preserves_plPcInputCurrent hN hI hC⟩)
      (leadsTo_weaken (fun _ h => h)
        (fun _ ⟨hI, hId⟩ => ⟨hI, by unfold plPcInputCurrent; rw [hId]; trivial⟩)
        hPlDrain)
  have hEv1 := leadsTo_apply_zero hWlCur h1a
  have hEv2 := leadsTo_apply_zero hPlCur h1a
  exact eventually_mono
    (fun _ hAlw => always_mono (fun _ ⟨⟨hI, hW⟩, ⟨_, hP⟩⟩ => ⟨hI, hW, hP⟩) hAlw)
    (eventually_always_and hEv1 hEv2)

private theorem stage_abs_step_wl {cfg : ClusterConfig}
    {ns : List NodeCandidate} {p0 n1 n2 n3 : Nat} {tr : Trace ClusterState}
    (hf : ClosedFair cfg tr)
    (h1b0 : AbsS1bInv cfg ns p0 (tr 0))
    (hW0 : absentWorkloadSpecRank cfg.workloadName (tr 0).units = n1)
    (hPs0 : placementSpecMeasure ns (tr 0).units = n2)
    (hPt0 : placementStatusRank ns (tr 0).units = n3)
    (hPos : 0 < n1) :
    eventually (liftState (fun s => AbsS1bInv cfg ns p0 s ∧
      lex3Lt (absentWorkloadSpecRank cfg.workloadName s.units) (placementSpecMeasure ns s.units) (placementStatusRank ns s.units)
        n1 n2 n3)) tr := by
  let u0 := (tr 0).units
  let p' := (tr 0).rev
  let SameU : ClusterState → Prop := fun s =>
    AbsS1bInv cfg ns p0 s ∧ s.units = u0 ∧ SnapPropSince (fun snap => snap.units = u0) p' s
  let Esc : ClusterState → Prop := fun s =>
    AbsS1bInv cfg ns p0 s ∧
    lex3Lt (absentWorkloadSpecRank cfg.workloadName s.units) (placementSpecMeasure ns s.units) (placementStatusRank ns s.units)
      n1 n2 n3
  have hSameSafe : ∀ s s', Next cfg s s' → SameU s → SameU s' ∨ Esc s' := by
    intro s s' hN ⟨h1b, hU, hSP⟩
    have h1b' := absS1bInv_step hN h1b
    rcases absS1b_step_units_or_lex3_lt hN h1b with hUEq | hLt
    · have hU' : s'.units = u0 := hUEq.trans hU
      exact Or.inl ⟨h1b', hU', snapPropSince_step h1b.1.1.1.1.1.2.1 h1b'.1.1.1.1.1.2.1 hN hSP hU'⟩
    · rw [hU, hW0, hPs0, hPt0] at hLt
      exact Or.inr ⟨h1b', hLt⟩
  have hSameCacheSafe : ∀ s s', Next cfg s s' →
      (SameU s ∧ p' ≤ s.wlCacheUnitsRev) → (SameU s' ∧ p' ≤ s'.wlCacheUnitsRev) ∨ Esc s' := by
    intro s s' hN ⟨hS, hC⟩
    rcases hSameSafe s s' hN hS with hS' | hE
    · exact Or.inl ⟨hS', Nat.le_trans hC (next_post_quiescence_flags hS.1.1.1.1.1.2.2.2 hN).2.2.2.2.1⟩
    · exact Or.inr hE
  -- Step A1: wlCacheUnitsRev catches up to p'
  have hA1 : leadsTo (liftState (fun s => SameU s ∧ p' ≤ s.rev))
      (liftState (fun s => (SameU s ∧ p' ≤ s.wlCacheUnitsRev) ∨ Esc s)) tr :=
    leadsTo_cache_catchup_or (Step := Next cfg) (syncStep := wlSyncUnitsStep cfg)
      (inv := SameU) (esc := Esc) (getRev := ClusterState.rev) (getCacheRev := ClusterState.wlCacheUnitsRev) p'
      hSameSafe
      (fun _ _ hN _ => next_rev_le hN)
      (fun _ _ hN hS => (next_post_quiescence_flags hS.1.1.1.1.1.2.2.2 hN).2.2.2.2.1)
      (fun _ _ _ hSync _ => by obtain ⟨_, _, hLt, _, rfl⟩ := hSync; exact hLt)
      (fun _ hS hLt => wlSyncUnitsStep_enabled hS.1.1.1.1.2.1 hLt)
      hf.hNext hf.hWlSU
  -- Step A2: wlPc drains to .idle
  have hA2 : leadsTo (liftState (fun s => SameU s ∧ p' ≤ s.wlCacheUnitsRev))
      (liftState (fun s => ((SameU s ∧ p' ≤ s.wlCacheUnitsRev) ∧ s.wlPc = .idle) ∨ Esc s)) tr :=
    leadsTo_wl_drain_to_idle_or (cfg := cfg) (Step := Next cfg)
      (inv := fun s => SameU s ∧ p' ≤ s.wlCacheUnitsRev) (esc := Esc)
      hSameCacheSafe
      (fun _ h => h.1.1.1.1.1.2.1)
      (fun _ _ hN h => by
        rcases next_post_quiescence_wlPc_cases h.1.1.1.1.1.1.2.2.2 hN with h1 | h2 | h3 | h4
        · exact Or.inl h1
        · exact Or.inr (Or.inl h2)
        · exact Or.inr (Or.inr (Or.inl h3))
        · exact Or.inr (Or.inr (Or.inr (Or.inl h4))))
      hf.hNext hf.hWlRd hf.hWlWr
  -- Step A3: wlStartStep moves .idle -> .readingUnits none
  let P3 : ClusterState → Prop := fun s =>
    SameU s ∧ p' ≤ s.wlCacheUnitsRev ∧ s.wlPc = .readingUnits none
  have hA3 : leadsTo (liftState (fun s => (SameU s ∧ p' ≤ s.wlCacheUnitsRev) ∧ s.wlPc = .idle))
      (liftState (fun s => P3 s ∨ Esc s)) tr := by
    refine wf1_rule (Next := Next cfg) (a := wlStartStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlSt
    · intro s s' hN ⟨hSC, hIdle⟩
      rcases hSameCacheSafe s s' hN hSC with hSC' | hE
      · rcases next_post_quiescence_wlPc_cases hSC.1.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨hSC', hEq.trans hIdle⟩
        · obtain ⟨_, _, _, rfl⟩ := hStart
          have hCWl := absS1aInv_wlCacheWl hSC.1.1.1
          exact Or.inr (Or.inl ⟨hSC'.1, hSC'.2, by dsimp only; rw [hCWl]⟩)
        · rcases hRead with ⟨_, _, hPc, _⟩ | ⟨_, _, hPc, _⟩ | ⟨_, _, _, _, _, hPc, _⟩ <;> (rw [hIdle] at hPc; cases hPc)
        · obtain ⟨_, _, _, _, _, hPc, _⟩ := hWrite; rw [hIdle] at hPc; cases hPc
      · exact Or.inr (Or.inr hE)
    · intro s s' hN hStart ⟨hSC, _⟩
      rcases hSameCacheSafe s s' hN hSC with hSC' | hE
      · obtain ⟨_, _, _, rfl⟩ := hStart
        have hCWl := absS1aInv_wlCacheWl hSC.1.1.1
        exact Or.inl ⟨hSC'.1, hSC'.2, by dsimp only; rw [hCWl]⟩
      · exact Or.inr hE
    · intro s ⟨⟨hS, hC⟩, hIdle⟩
      have hCWl := absS1aInv_wlCacheWl hS.1.1
      have hCB := hS.1.1.1.1.1.1.2.2.2.1
      have hCacheU : wlCacheUnits s = s.units := by
        rw [hS.2.1]; exact hS.2.2.2.2 s.wlCacheUnitsRev hC hCB.1.2.2
      have hRPos : 0 < absentWorkloadSpecRank cfg.workloadName s.units := by rw [hS.2.1, hW0]; exact hPos
      obtain ⟨act, rest, hRec, _, _⟩ := reconcileWorkload_absent_head_succeeds hS.1.1.1.1.1.1.1 hRPos
      refine ⟨_, hS.1.1.1.1.2.1, hIdle, ⟨act, rest, ?_⟩, rfl⟩
      unfold wlCacheSnap
      rw [hCWl, hCacheU]
      exact hRec
  -- Step A4: wlReadStep computes an immediately-succeeding orphan-delete action (via verifyingParent fence)
  let P3b : ClusterState → Prop := fun s =>
    SameU s ∧ s.wlPc = .verifyingParent u0
  let P4 : ClusterState → Prop := fun s =>
    SameU s ∧ ∃ act rest retries,
      s.wlPc = .exec none act rest retries false ∧
      act.kind ≠ .updateStatus ∧
      ∃ sApp, applyWorkloadAction s act = some sApp
  have hA4a : leadsTo (liftState P3) (liftState (fun s => (P3b s ∨ P4 s) ∨ Esc s)) tr := by
    refine wf1_rule (Next := Next cfg) (a := wlReadStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlRd
    · intro s s' hN ⟨hS, hC, hPc⟩
      rcases hSameCacheSafe s s' hN ⟨hS, hC⟩ with ⟨hS', hC'⟩ | hE
      · rcases next_post_quiescence_wlPc_cases hS.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨hS', hC', hEq.trans hPc⟩
        · have hId := hStart.2.1; rw [hPc] at hId; cases hId
        · rcases hRead with ⟨_, wl1, hPc1, rfl⟩ | ⟨_, _, hPc1, _⟩ | ⟨_, _, _, _, _, hPc1, _⟩
          · rw [hPc] at hPc1; cases hPc1
            have hCB := hS.1.1.1.1.1.1.2.2.2.1
            have hCacheU : wlCacheUnits s = s.units := by
              rw [hS.2.1]; exact hS.2.2.2.2 s.wlCacheUnitsRev hC hCB.1.2.2
            have hRPos : 0 < absentWorkloadSpecRank cfg.workloadName s.units := by rw [hS.2.1, hW0]; exact hPos
            obtain ⟨act, rest, hRec, hNe, hSome⟩ := reconcileWorkload_absent_head_succeeds hS.1.1.1.1.1.1.1 hRPos
            cases hHas : wlHasDeleteOrphan (act :: rest)
            · refine Or.inr (Or.inl (Or.inr ⟨hS', act, rest, 0, ?_, hNe,
                applyWorkloadAction_some_of_units_eq (s := s) hNe rfl hSome⟩))
              dsimp only
              rw [hCacheU, hRec]
              simp only [hHas, Bool.false_eq_true, ite_false, wlNextExec]
            · refine Or.inr (Or.inl (Or.inl ⟨hS', ?_⟩))
              dsimp only
              rw [hCacheU, hRec]
              simp only [hHas, ite_true, hS.2.1]
          · rw [hPc] at hPc1; cases hPc1
          · rw [hPc] at hPc1; cases hPc1
        · obtain ⟨_, _, _, _, _, hPc1, _⟩ := hWrite; rw [hPc] at hPc1; cases hPc1
      · exact Or.inr (Or.inr hE)
    · intro s s' hN hRead ⟨hS, hC, hPc⟩
      rcases hSameCacheSafe s s' hN ⟨hS, hC⟩ with ⟨hS', _⟩ | hE
      · rcases hRead with ⟨_, wl1, hPc1, rfl⟩ | ⟨_, _, hPc1, _⟩ | ⟨_, _, _, _, _, hPc1, _⟩
        · rw [hPc] at hPc1; cases hPc1
          have hCB := hS.1.1.1.1.1.1.2.2.2.1
          have hCacheU : wlCacheUnits s = s.units := by
            rw [hS.2.1]; exact hS.2.2.2.2 s.wlCacheUnitsRev hC hCB.1.2.2
          have hRPos : 0 < absentWorkloadSpecRank cfg.workloadName s.units := by rw [hS.2.1, hW0]; exact hPos
          obtain ⟨act, rest, hRec, hNe, hSome⟩ := reconcileWorkload_absent_head_succeeds hS.1.1.1.1.1.1.1 hRPos
          cases hHas : wlHasDeleteOrphan (act :: rest)
          · refine Or.inl (Or.inr ⟨hS', act, rest, 0, ?_, hNe,
              applyWorkloadAction_some_of_units_eq (s := s) hNe rfl hSome⟩)
            dsimp only
            rw [hCacheU, hRec]
            simp only [hHas, Bool.false_eq_true, ite_false, wlNextExec]
          · refine Or.inl (Or.inl ⟨hS', ?_⟩)
            dsimp only
            rw [hCacheU, hRec]
            simp only [hHas, ite_true, hS.2.1]
        · rw [hPc] at hPc1; cases hPc1
        · rw [hPc] at hPc1; cases hPc1
      · exact Or.inr hE
    · intro s ⟨hS, _, hPc⟩
      exact wlReadStep_enabled_reading hS.1.1.1.1.2.1 hPc
  have hA4b : leadsTo (liftState P3b) (liftState (fun s => P4 s ∨ Esc s)) tr := by
    refine wf1_rule (Next := Next cfg) (a := wlReadStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlRd
    · intro s s' hN ⟨hS, hPc⟩
      rcases hSameSafe s s' hN hS with hS' | hE
      · rcases next_post_quiescence_wlPc_cases hS.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨hS', hEq.trans hPc⟩
        · have hId := hStart.2.1; rw [hPc] at hId; cases hId
        · rcases hRead with ⟨_, _, hPc1, _⟩ | ⟨_, units1, hPc1, rfl⟩ | ⟨_, _, _, _, _, hPc1, _⟩
          · rw [hPc] at hPc1; cases hPc1
          · rw [hPc] at hPc1; cases hPc1
            have hNone : s.workload = none := hS.1.1.1.1.1.2.1
            have hRPos : 0 < absentWorkloadSpecRank cfg.workloadName s.units := by rw [hS.2.1, hW0]; exact hPos
            obtain ⟨act, rest, hRec, hNe, hSome⟩ := reconcileWorkload_absent_head_succeeds hS.1.1.1.1.1.1.1 hRPos
            refine Or.inr (Or.inl ⟨hS', act, rest, 0, ?_, hNe,
              applyWorkloadAction_some_of_units_eq (s := s) hNe rfl hSome⟩)
            dsimp only
            rw [hNone, ← hS.2.1, hRec]
            rfl
          · rw [hPc] at hPc1; cases hPc1
        · obtain ⟨_, _, _, _, _, hPc1, _⟩ := hWrite; rw [hPc] at hPc1; cases hPc1
      · exact Or.inr (Or.inr hE)
    · intro s s' hN hRead ⟨hS, hPc⟩
      rcases hSameSafe s s' hN hS with hS' | hE
      · rcases hRead with ⟨_, _, hPc1, _⟩ | ⟨_, units1, hPc1, rfl⟩ | ⟨_, _, _, _, _, hPc1, _⟩
        · rw [hPc] at hPc1; cases hPc1
        · rw [hPc] at hPc1; cases hPc1
          have hNone : s.workload = none := hS.1.1.1.1.1.2.1
          have hRPos : 0 < absentWorkloadSpecRank cfg.workloadName s.units := by rw [hS.2.1, hW0]; exact hPos
          obtain ⟨act, rest, hRec, hNe, hSome⟩ := reconcileWorkload_absent_head_succeeds hS.1.1.1.1.1.1.1 hRPos
          refine Or.inl ⟨hS', act, rest, 0, ?_, hNe,
            applyWorkloadAction_some_of_units_eq (s := s) hNe rfl hSome⟩
          dsimp only
          rw [hNone, ← hS.2.1, hRec]
          rfl
        · rw [hPc] at hPc1; cases hPc1
      · exact Or.inr hE
    · intro s ⟨hS, hPc⟩
      exact wlReadStep_enabled_verifying hS.1.1.1.1.2.1 hPc
  have hA4 : leadsTo (liftState P3) (liftState (fun s => P4 s ∨ Esc s)) tr :=
    leadsTo_or_finish
      (leadsTo_weaken (fun _ h => h)
        (fun _ h => by rcases h with (h3b | h4) | hE; exact Or.inl h3b; exact Or.inr (Or.inl h4); exact Or.inr (Or.inr hE))
        hA4a)
      hA4b
  -- Step A5: wlWriteStep commits the orphan delete and drops absentWorkloadSpecRank
  have hA5 : leadsTo (liftState P4) (liftState Esc) tr := by
    refine wf1_rule (Next := Next cfg) (a := wlWriteStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlWr
    · intro s s' hN ⟨hS, act, rest, retries, hPc, hNe, hSome⟩
      rcases hSameSafe s s' hN hS with hS' | hE
      · rcases next_post_quiescence_wlPc_cases hS.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨hS', act, rest, retries, hEq.trans hPc, hNe,
            applyWorkloadAction_some_of_units_eq hNe (hS'.2.1.trans hS.2.1.symm) hSome⟩
        · have hId := hStart.2.1; rw [hPc] at hId; cases hId
        · rcases hRead with ⟨_, _, hPc1, _⟩ | ⟨_, _, hPc1, _⟩ | ⟨_, _, _, _, _, hPc1, _⟩ <;> (rw [hPc] at hPc1; cases hPc1)
        · obtain ⟨_, wl1, act1, rest1, retries1, hPc1, hBody⟩ := hWrite
          rw [hPc] at hPc1; cases hPc1
          obtain ⟨sApp, hApp⟩ := hSome
          simp only [hApp] at hBody; subst hBody
          have hWlPc := hS.1.1.1.1.1.1.2.2.2.2.2.1
          unfold WlPcWellFormed at hWlPc; rw [hPc] at hWlPc
          have hLt := applyWorkloadAction_absentSpecRank_lt hS.1.1.1.1.1.1.1 hWlPc.2.2.1 hApp
          rw [hS.2.1, hW0] at hLt
          exact Or.inr ⟨hS'.1, Or.inl hLt⟩
      · exact Or.inr hE
    · intro s s' hN hWrite ⟨hS, act, rest, retries, hPc, hNe, hSome⟩
      have h1b' := absS1bInv_step hN hS.1
      obtain ⟨_, wl1, act1, rest1, retries1, hPc1, hBody⟩ := hWrite
      rw [hPc] at hPc1; cases hPc1
      obtain ⟨sApp, hApp⟩ := hSome
      simp only [hApp] at hBody; subst hBody
      have hWlPc := hS.1.1.1.1.1.1.2.2.2.2.2.1
      unfold WlPcWellFormed at hWlPc; rw [hPc] at hWlPc
      have hLt := applyWorkloadAction_absentSpecRank_lt hS.1.1.1.1.1.1.1 hWlPc.2.2.1 hApp
      rw [hS.2.1, hW0] at hLt
      exact ⟨h1b', Or.inl hLt⟩
    · intro s ⟨hS, _, _, _, hPc, _, _⟩
      exact wlWriteStep_enabled hS.1.1.1.1.2.1 hPc
  have hChain : leadsTo (liftState (fun s => SameU s ∧ p' ≤ s.rev)) (liftState Esc) tr :=
    leadsTo_or_finish (leadsTo_or_trans (leadsTo_or_trans (leadsTo_or_trans hA1 hA2) hA3) hA4) hA5
  have hInit : SameU (tr 0) ∧ p' ≤ (tr 0).rev :=
    ⟨⟨h1b0, rfl, snapPropSince_init h1b0.1.1.1.1.1.2.1 rfl⟩, Nat.le_refl _⟩
  exact leadsTo_apply_zero hChain hInit

private theorem absS2_zero_step {cfg : ClusterConfig} {ns : List NodeCandidate}
    {p0 : Nat} {s s' : ClusterState}
    (hNext : Next cfg s s')
    (h : AbsS1bInv cfg ns p0 s ∧ absentWorkloadSpecRank cfg.workloadName s.units = 0) :
    AbsS1bInv cfg ns p0 s' ∧ absentWorkloadSpecRank cfg.workloadName s'.units = 0 := by
  have h1b' := absS1bInv_step hNext h.1
  have hWf := h.1.1.1.1.1.1.1
  have hLenS : (collectOwnedUnits cfg.workloadName s.units).length = s.units.length :=
    (collectOwnedUnits_perm cfg.workloadName s.units hWf.2.2.2.1
      (fun u hu => (hWf.2.2.2.2 u hu).2.2.2.1)).length_eq
  have hUnitsNil : s.units = [] := by
    apply List.eq_nil_of_length_eq_zero
    have h0 := h.2
    unfold absentWorkloadSpecRank at h0
    rw [hLenS] at h0
    omega
  rcases absS1b_step_units_or_lex3_lt hNext h.1 with hEq | hLt
  · exact ⟨h1b', by rw [hEq]; exact h.2⟩
  · exfalso
    rw [hUnitsNil] at hLt
    have hPm0 : placementSpecMeasure ns [] = 0 := rfl
    have hPt0 : placementStatusRank ns [] = 0 := rfl
    have hA0 : absentWorkloadSpecRank cfg.workloadName [] = 0 := rfl
    rw [hA0, hPm0, hPt0] at hLt
    exact lex3Lt_zero_false hLt

private theorem stage_abs_s2 {cfg : ClusterConfig} {ns : List NodeCandidate}
    {p0 : Nat} {tr : Trace ClusterState}
    (hf : ClosedFair cfg tr)
    (h1b0 : AbsS1bInv cfg ns p0 (tr 0)) :
    eventually (always (liftState (fun s =>
      AbsS1bInv cfg ns p0 s ∧ absentWorkloadSpecRank cfg.workloadName s.units = 0))) tr := by
  have hReach : leadsTo (liftState (AbsS1bInv cfg ns p0))
      (liftState (fun s => AbsS1bInv cfg ns p0 s ∧ absentWorkloadSpecRank cfg.workloadName s.units = 0)) tr := by
    apply leadsTo_lex3_rank
      (r1 := fun s => absentWorkloadSpecRank cfg.workloadName s.units)
      (r2 := fun s => placementSpecMeasure ns s.units)
      (r3 := fun s => placementStatusRank ns s.units)
    intro n1 n2 n3 m ⟨h1bM, hW, hPs, hPt⟩
    by_cases hPos1 : 0 < n1
    · have hfm := closedFair_suffix hf m
      exact eventually_mono (fun _ h => Or.inr h)
        (stage_abs_step_wl hfm h1bM hW hPs hPt hPos1)
    · have hZero : n1 = 0 := by omega
      subst hZero
      exact eventually_now (Or.inl ⟨h1bM, hW⟩)
  have hAlways := stable_leadsTo_always_state hf.hNext
    (fun _ _ hN h => absS2_zero_step hN h) hReach
  exact leadsTo_apply_zero hAlways h1b0

theorem workload_absent_gc_esr_proof (cfg : ClusterConfig) (tr : Trace ClusterState)
    (hSpec : Spec cfg tr) :
    leadsTo (always (liftState (workloadAbsentStable cfg)))
      (always (liftState (workloadAbsentMatched cfg))) tr := by
  obtain ⟨hInit, hNext, hFaults, hWlR, hPlR, hWlSW, hWlSU, hPlSU, hPlSN,
          hWlSt, hWlRd, hWlWr, hPlSt, hPlRd, hPlWr⟩ := hSpec
  have hFair : ClosedFair cfg tr :=
    ⟨hNext, hWlR, hPlR, hWlSW, hWlSU, hPlSU, hPlSN, hWlSt, hWlRd, hWlWr, hPlSt, hPlRd, hPlWr⟩
  have hInvAll : always (liftState (ClusterInv cfg)) tr := always_clusterInv hInit hNext
  intro k hStab
  have hFaultsK : eventually (always (liftState (fun s => s.faultsStopped = true))) (suffix tr k) :=
    leadsTo_of_eventually_always (P := fun _ => True) hFaults k trivial
  obtain ⟨kF, hkF⟩ := hFaultsK
  apply eventually_always_shift (k := kF)
  let sKF := suffix (suffix tr k) kF 0
  let ns := sKF.nodes
  have hQ0 : BaseAbsQ cfg ns sKF := by
    have hInvKF : ClusterInv cfg sKF := by
      have h1 := always_suffix (always_suffix hInvAll k) kF 0
      rw [suffix_zero] at h1
      exact h1
    have hStabKF := hStab kF
    have hF0 : sKF.faultsStopped = true := always_now hkF
    have hNdKF : nodesNoDup ns := historyNodesNoDup_current hInvKF.2.1 hInvKF.2.2.2.2.1
    exact ⟨hInvKF, hStabKF.2, ⟨rfl, hNdKF⟩, hF0⟩
  have hf0 := closedFair_suffix (closedFair_suffix hFair k) kF
  have hStab0 := always_suffix hStab kF
  -- S0: faults stopped & both controllers running
  obtain ⟨k0, hk0⟩ := stage_abs_s0 hf0 hQ0
  apply eventually_always_shift (k := k0)
  have hf1 := closedFair_suffix hf0 k0
  have hStab1 := always_suffix hStab0 k0
  -- S1a: workload & node caches caught up to p0
  obtain ⟨k1, hk1⟩ := stage_abs_s1a hf1 (always_now hk0)
  apply eventually_always_shift (k := k1)
  have hf2 := closedFair_suffix hf1 k1
  have hStab2 := always_suffix hStab1 k1
  -- S1b: stale in-progress passes drained; inputs current permanently
  obtain ⟨k2, hk2⟩ := stage_abs_s1b hf2 (always_now hk1)
  apply eventually_always_shift (k := k2)
  have hf3 := closedFair_suffix hf2 k2
  have hStab3 := always_suffix hStab2 k2
  -- S2: absentWorkloadSpecRank -> 0 permanently
  obtain ⟨k3, hk3⟩ := stage_abs_s2 hf3 (always_now hk2)
  refine ⟨k3, fun j => ?_⟩
  obtain ⟨_, hAbs0⟩ := hk3 j
  have hStabJ := always_suffix hStab3 k3 j
  exact ⟨hStabJ.1, hStabJ.2, hAbs0⟩

end Nayutar.Esr.ProofClosed
