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
    | mutateDesired _ _ _ _ _ =>
      exact ⟨historyExtends_commitStore hHist, Or.inr rfl⟩
    | stopFaults _ => exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩
  · rcases hWl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, rfl⟩ |
        (⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩) | ⟨_, _, act, _, _, _, hBody⟩ |
        ⟨_, _, ⟨_, rfl⟩ | ⟨_, act, _, _, _, _, _, rfl | ⟨sApp, hApp, rfl⟩⟩⟩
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
        split at hBody <;> (subst hBody; exact ⟨historyExtends_of_eq hHist rfl rfl, Or.inl rfl⟩)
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
    sApp.workload.name = s.workload.name ∧
    sApp.workload.generation = s.workload.generation ∧
    sApp.workload.spec = s.workload.spec ∧
    sApp.nodes = s.nodes := by
  have hNodes := (applyWorkloadAction_props hApp).2.2.2.1
  by_cases hk : act.kind = .updateStatus
  · unfold applyWorkloadAction at hApp
    simp only [hk] at hApp
    cases hst : act.workloadStatus with
    | none => simp only [hst] at hApp; cases hApp
    | some st =>
      simp only [hst] at hApp
      split at hApp
      · cases hApp
      · cases hApp; exact ⟨rfl, rfl, rfl, rfl⟩
  · have hWl := applyWorkloadAction_workload_eq_of_ne_updateStatus hk hApp
    exact ⟨congrArg WorkloadItem.name hWl, congrArg WorkloadItem.generation hWl,
           congrArg WorkloadItem.spec hWl, hNodes⟩

private theorem applyWorkloadAction_updateStatus_props {s sApp : ClusterState} {act : Action}
    {st : WorkloadStatus}
    (hk : act.kind = .updateStatus)
    (hst : act.workloadStatus = some st)
    (hApp : applyWorkloadAction s act = some sApp) :
    sApp.workload = { s.workload with revision := s.rev + 1, status := st, hasStatus := true } ∧
    sApp.units = s.units ∧
    sApp.nodes = s.nodes := by
  unfold applyWorkloadAction at hApp
  simp only [hk, hst] at hApp
  split at hApp
  · cases hApp
  · cases hApp
    exact ⟨rfl, rfl, rfl⟩

private theorem next_post_quiescence_inputs_frame {cfg : ClusterConfig} {s s' : ClusterState}
    (hF : s.faultsStopped = true) (hNext : Next cfg s s') :
    s'.workload.name = s.workload.name ∧
    s'.workload.generation = s.workload.generation ∧
    s'.workload.spec = s.workload.spec ∧
    s'.nodes = s.nodes := by
  rcases hNext with hCom | hWl | hPl
  · rw [commonStep_post_quiescence_eq hF hCom]
    exact ⟨rfl, rfl, rfl, rfl⟩
  · rcases hWl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, rfl⟩ |
        (⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩) | ⟨_, _, act, _, _, _, hBody⟩ | hFail
    · exact ⟨rfl, rfl, rfl, rfl⟩
    · exact ⟨rfl, rfl, rfl, rfl⟩
    · exact ⟨rfl, rfl, rfl, rfl⟩
    · exact ⟨rfl, rfl, rfl, rfl⟩
    · exact ⟨rfl, rfl, rfl, rfl⟩
    · exact ⟨rfl, rfl, rfl, rfl⟩
    · cases hApp : applyWorkloadAction s act with
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        have hP := applyWorkloadAction_preserves_wl_inputs hApp
        exact hP
      | none =>
        simp only [hApp] at hBody
        split at hBody <;> (subst hBody; exact ⟨rfl, rfl, rfl, rfl⟩)
    · have h1 := hFail.1; rw [hF] at h1; cases h1
  · rcases hPl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩ |
        (⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩) | ⟨_, _, _, act, _, _, _, hBody⟩ | hFail
    · exact ⟨rfl, rfl, rfl, rfl⟩
    · exact ⟨rfl, rfl, rfl, rfl⟩
    · exact ⟨rfl, rfl, rfl, rfl⟩
    · exact ⟨rfl, rfl, rfl, rfl⟩
    · exact ⟨rfl, rfl, rfl, rfl⟩
    · exact ⟨rfl, rfl, rfl, rfl⟩
    · cases hApp : applyPlacementAction s act with
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        obtain ⟨_, _, _, hWl, hNodes, _⟩ := applyPlacementAction_props hApp
        exact ⟨congrArg WorkloadItem.name hWl, congrArg WorkloadItem.generation hWl,
               congrArg WorkloadItem.spec hWl, hNodes⟩
      | none =>
        simp only [hApp] at hBody
        split at hBody <;> (subst hBody; exact ⟨rfl, rfl, rfl, rfl⟩)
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
  s.workload.name = d.name ∧
  s.workload.generation = d.generation ∧
  s.workload.spec = d.spec ∧
  d.name = cfg.workloadName

def BaseQ (cfg : ClusterConfig) (d : DesiredWorkload) (ns : List NodeCandidate) (s : ClusterState) : Prop :=
  ClusterInv cfg s ∧
  workloadDesiredStableCore cfg d s ∧
  nodesStable ns s ∧
  s.faultsStopped = true

def S0Inv (cfg : ClusterConfig) (d : DesiredWorkload) (ns : List NodeCandidate) (s : ClusterState) : Prop :=
  BaseQ cfg d ns s ∧ s.wlCrashed = false ∧ s.plCrashed = false

def PInputs (d : DesiredWorkload) (ns : List NodeCandidate) (snap : StoreSnap) : Prop :=
  snap.workload.name = d.name ∧
  snap.workload.generation = d.generation ∧
  snap.workload.spec = d.spec ∧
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
  | .readingUnits wl =>
    wl.name = d.name ∧ wl.generation = d.generation ∧ wl.spec = d.spec
  | .exec wl _ _ _ _ =>
    wl.name = d.name ∧ wl.generation = d.generation ∧ wl.spec = d.spec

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
    name := d.name, generation := d.generation, revision := 0,
    spec := d.spec, status := settledEmptyWorkloadStatus 0, hasStatus := false
  }
  wlDesiredStatus wlStub (collectOwnedUnits d.name uStar) false

def wlUnitsInputCurrent (d : DesiredWorkload) (uStar : List UnitItem) (s : ClusterState) : Prop :=
  match s.wlPc with
  | .idle => True
  | .readingUnits _ => True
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
  obtain ⟨hInv, hDes, hNd, hF⟩ := hQ
  have hInv' := next_preserves_clusterInv hInv hNext
  have hFlags := next_post_quiescence_flags hF hNext
  obtain ⟨hNm, hGen, hSp, hNodes⟩ := next_post_quiescence_inputs_frame hF hNext
  refine ⟨hInv', ⟨hInv'.1, ?_, ?_, ?_, hDes.2.2.2.2⟩, ⟨?_, hNd.2⟩, hFlags.1⟩
  · rw [hNm]; exact hDes.2.1
  · rw [hGen]; exact hDes.2.2.1
  · rw [hSp]; exact hDes.2.2.2.1
  · rw [hNodes]; exact hNd.1

private theorem s0Inv_step {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {s s' : ClusterState} (hNext : Next cfg s s') (h0 : S0Inv cfg d ns s) :
    S0Inv cfg d ns s' := by
  have hFlags := next_post_quiescence_flags h0.1.2.2.2 hNext
  exact ⟨baseQ_step hNext h0.1, hFlags.2.1 h0.2.1, hFlags.2.2.1 h0.2.2⟩

private theorem s0WithP0_step {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {p0 : Nat} {s s' : ClusterState} (hNext : Next cfg s s') (h0 : S0WithP0 cfg d ns p0 s) :
    S0WithP0 cfg d ns p0 s' := by
  have hS0' := s0Inv_step hNext h0.1
  have hP' : PInputs d ns (currentStoreSnap s') :=
    ⟨hS0'.1.2.1.2.1, hS0'.1.2.1.2.2.1, hS0'.1.2.1.2.2.2.1, hS0'.1.2.2.1.1⟩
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
    (wlCacheWl s).name = d.name ∧
    (wlCacheWl s).generation = d.generation ∧
    (wlCacheWl s).spec = d.spec := by
  have hCB := h1a.1.1.1.1.2.2.2.1
  have hP := h1a.1.2.2.2 s.wlCacheWlRev h1a.2.1 hCB.1.1.2
  exact ⟨hP.1, hP.2.1, hP.2.2.1⟩

private theorem s1aInv_plCacheNodes {cfg : ClusterConfig} {d : DesiredWorkload} {ns : List NodeCandidate}
    {p0 : Nat} {s : ClusterState} (h1a : S1aInv cfg d ns p0 s) :
    plCacheNodes s = ns := by
  have hCB := h1a.1.1.1.1.2.2.2.1
  exact (h1a.1.2.2.2 s.plCacheNodesRev h1a.2.2 hCB.2.2.2).2.2.2

private theorem s1a_preserves_wlPcInputCurrent {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate} {p0 : Nat} {s s' : ClusterState}
    (hNext : Next cfg s s') (h1a : S1aInv cfg d ns p0 s) (hCur : wlPcInputCurrent d s) :
    wlPcInputCurrent d s' := by
  rcases next_post_quiescence_wlPc_cases h1a.1.1.1.2.2.2 hNext with hEq | hStart | hRead | hWrite
  · unfold wlPcInputCurrent at hCur ⊢; rw [hEq]; exact hCur
  · obtain ⟨_, _, _, rfl⟩ := hStart
    exact s1aInv_wlCacheWl h1a
  · rcases hRead with ⟨_, wl, hPc, rfl⟩ | ⟨_, wl, act, rest, retries, hPc, rfl⟩
    · unfold wlPcInputCurrent at hCur; rw [hPc] at hCur
      unfold wlPcInputCurrent
      cases reconcileWorkload { tenant := s.tenant, workload := wl, units := wlCacheUnits s } with
      | error _ => trivial
      | ok acts =>
        cases acts with
        | nil => trivial
        | cons _ _ => exact hCur
    · unfold wlPcInputCurrent at hCur; rw [hPc] at hCur
      unfold wlPcInputCurrent
      cases wlRecomputeAction s.tenant wl act s with
      | some _ => exact hCur
      | none =>
        cases rest with
        | nil => trivial
        | cons _ _ => exact hCur
  · obtain ⟨_, wl, act, rest, retries, hPc, hBody⟩ := hWrite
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
      split at hBody
      · subst hBody
        unfold wlPcInputCurrent
        cases rest with
        | nil => trivial
        | cons _ _ => exact hCur
      · subst hBody
        change wlPcInputCurrent d { s with
          wlPc := if retries < maxImmediateRetries then .exec wl act rest (retries + 1) true else .idle,
          wlRocRetries := s.wlRocRetries + 1, lastActor := some .workload, lastRequest := some act.toRequest }
        by_cases hlt : retries < maxImmediateRetries
        · simp only [hlt, ite_true]; exact hCur
        · simp only [hlt, ite_false]; trivial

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
        (⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩) | ⟨_, wl, act, rest, retries, hPc, hBody⟩ | hFail
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · cases hApp : applyWorkloadAction s act with
      | none =>
        simp only [hApp] at hBody
        split at hBody <;> (subst hBody; exact Or.inl rfl)
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        by_cases hk : act.kind = .updateStatus
        · have hU := applyWorkloadAction_units_eq_of_updateStatus hk hApp
          exact Or.inl hU
        · unfold wlPcInputCurrent at hWlCur; rw [hPc] at hWlCur
          have hWlPc := hInv.2.2.2.2.2.1
          unfold WlPcWellFormed at hWlPc; rw [hPc] at hWlPc
          have hLt := applyWorkloadAction_specRank_lt hInv.1 hInv.2.1 hInv.2.2.1
            hDes.2.2.2.2 hWlCur.1 hWlCur.2.2 hWlPc.2.2.1 hk hApp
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
  cases hk : act.kind <;> simp only [hk] at hApp ⊢
  · cases hds : act.unitSpec with
    | none => simp only [hds] at hApp; cases hApp
    | some ds =>
      simp only [hds] at hApp ⊢
      split at hApp
      · rename_i h0
        simp only [h0, ite_true]
        cases hf : findUnit s.units act.object.name with
        | some _ => simp only [hf] at hApp; cases hApp
        | none => exact ⟨_, rfl⟩
      · rename_i h0
        simp only [h0]
        cases hf : findUnit s.units act.object.name with
        | none => simp only [hf] at hApp; cases hApp
        | some cur =>
          simp only [hf] at hApp ⊢
          split at hApp
          · cases hApp
          · rename_i hRev; simp only [hRev]; exact ⟨_, rfl⟩
  · cases hds : act.unitSpec with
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
  · cases hf : findUnit s.units act.object.name with
    | none => simp only [hf] at hApp; cases hApp
    | some cur =>
      simp only [hf] at hApp ⊢
      split at hApp
      · cases hApp
      · rename_i hRev; simp only [hRev]; exact ⟨_, rfl⟩
  · exact False.elim (hNe hk)
  · cases hApp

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
      cases hk : act.kind <;> simp only [hk] at hApp ⊢
      · cases hpl : act.placement with
        | none => simp only [hpl] at hApp; cases hApp
        | some _ => exact ⟨_, rfl⟩
      · exact ⟨_, rfl⟩
      · cases hApp
      · cases hApp
      · exact ⟨_, rfl⟩

private theorem reconcileWorkload_head_spec_succeeds {cfg : ClusterConfig} {d : DesiredWorkload}
    {s : ClusterState} {wl : WorkloadItem}
    (hWf : CoreStoreWF cfg s)
    (hDName : d.name = cfg.workloadName)
    (hWlName : wl.name = d.name)
    (hWlSpec : wl.spec = d.spec)
    (hValidTpl : validUnitTemplate wl.spec.template = true)
    (hRankPos : 0 < workloadSpecRank d s.units) :
    ∃ act rest,
      reconcileWorkload { tenant := s.tenant, workload := wl, units := s.units } = .ok (act :: rest) ∧
      act.kind ≠ .updateStatus ∧
      ∃ sApp, applyWorkloadAction s act = some sApp := by
  have hLab : isLabel s.tenant = true := by rw [hWf.1]; exact cfg.validTenant
  have hSub : isSubdomain wl.name = true := by rw [hWlName, hDName]; exact cfg.validName
  have hnd : unitsNoDup s.units := hWf.2.2.2.2.2.1
  have hOwn : ∀ u, u ∈ s.units → u.spec.owner = [qualifiedWorkload, wl.name] := by
    intro u hu
    rw [hWlName, hDName]
    exact (hWf.2.2.2.2.2.2 u hu).2.2.1
  have hp := collectOwnedUnits_props wl.name s.units hnd hOwn
  have hRecEq : reconcileWorkload { tenant := s.tenant, workload := wl, units := s.units } =
      .ok (wlUnitActs s.tenant wl (collectOwnedUnits wl.name s.units) ++
           wlDeleteActs s.tenant wl (collectOwnedUnits wl.name s.units) ++
           wlStatusActs s.tenant wl (collectOwnedUnits wl.name s.units)
             (!(wlUnitActs s.tenant wl (collectOwnedUnits wl.name s.units)).isEmpty ||
              !(wlDeleteActs s.tenant wl (collectOwnedUnits wl.name s.units)).isEmpty)) := by
    unfold reconcileWorkload
    simp only [hLab, hSub, hValidTpl, Bool.not_true, Bool.false_eq_true, ite_false]
  rw [hRecEq]
  cases hU : wlUnitActs s.tenant wl (collectOwnedUnits wl.name s.units) with
  | cons act rest1 =>
    refine ⟨act, _, by rw [List.cons_append, List.cons_append], ?_, ?_⟩
    · obtain ⟨i, _, hiAct⟩ := filterMap_cons_head _ _ act rest1 hU
      unfold wlUnitAction at hiAct
      dsimp only at hiAct
      cases hFind : findUnit (collectOwnedUnits wl.name s.units) (unitName wl.name i) with
      | none => simp only [hFind] at hiAct; cases hiAct; intro h; cases h
      | some existing =>
        simp only [hFind] at hiAct
        split at hiAct
        · cases hiAct
          cases hasRetiredUnitOwnedFields
              (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
                wl.spec.refs none) existing.spec <;>
            (intro h; cases h)
        · cases hiAct
    · obtain ⟨i, _, hiAct⟩ := filterMap_cons_head _ _ act rest1 hU
      unfold wlUnitAction at hiAct
      dsimp only at hiAct
      rw [hp.1] at hiAct
      cases hFind : findUnit s.units (unitName wl.name i) with
      | none =>
        simp only [hFind] at hiAct; cases hiAct
        unfold applyWorkloadAction
        simp only [beq_self_eq_true, ite_true, hFind]
        exact ⟨_, rfl⟩
      | some existing =>
        simp only [hFind] at hiAct
        have hRevPos : 1 ≤ existing.revision := (hWf.2.2.2.2.2.2 existing (findUnit_mem hFind).1).1
        have hBeq0 : (existing.revision == 0) = false := nat_beq_zero_of_pos hRevPos
        have hBneSelf : (existing.revision != existing.revision) = false := nat_bne_self existing.revision
        split at hiAct
        · cases hiAct
          cases hasRetiredUnitOwnedFields
              (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
                wl.spec.refs none) existing.spec
          · unfold applyWorkloadAction
            simp only [hBeq0, Bool.false_eq_true, ite_false, hFind, hBneSelf]
            exact ⟨_, rfl⟩
          · unfold applyWorkloadAction
            simp only [hBeq0, Bool.false_eq_true, ite_false, hFind, hBneSelf]
            exact ⟨_, rfl⟩
        · cases hiAct
  | nil =>
    have hBad0 : badDesiredCount d s.units = 0 := by
      unfold badDesiredCount
      rw [filter_length_zero_iff]
      intro i hiRange
      have hiWl : i ∈ List.range wl.spec.replicas := by rw [hWlSpec]; exact hiRange
      have hNone := (filterMap_nil_iff _ _).mp hU i hiWl
      unfold wlUnitAction at hNone
      dsimp only at hNone
      rw [hp.1, hWlName] at hNone
      cases hFind : findUnit s.units (unitName d.name i) with
      | none => simp only [hFind] at hNone; cases hNone
      | some existing =>
        simp only [hFind] at hNone
        have hExOwn : existing.spec.owner = [qualifiedWorkload, d.name] := by
          rw [hDName]
          exact (hWf.2.2.2.2.2.2 existing (findUnit_mem hFind).1).2.2.1
        have hMatch : unitOwnedSpecMatches (desiredUnitSpecOf d) existing.spec = true := by
          cases hM : unitOwnedSpecMatches
              (unitSpecFromTemplate [qualifiedWorkload, d.name] wl.spec.template
                wl.spec.refs none) existing.spec
          · simp only [hM, Bool.not_false, ite_true] at hNone; cases hNone
          · rw [hWlSpec] at hM; exact hM
        simp only [unitMatchesDesired, hFind, hExOwn, beq_self_eq_true, hMatch, Bool.and_true, Bool.not_true]
    have hSurPos : 0 < surplusCount d s.units := by
      have hRetLe := retiredDesiredCount_le_badDesiredCount d s.units
      unfold workloadSpecRank at hRankPos; omega
    obtain ⟨u0, hu0Mem, hu0Sur⟩ := exists_of_filter_length_pos s.units (isSurplusUnit d) hSurPos
    cases hD : wlDeleteActs s.tenant wl (collectOwnedUnits wl.name s.units) with
    | nil =>
      exfalso
      have hu0Own : u0 ∈ collectOwnedUnits wl.name s.units := (hp.2.1 u0).mpr hu0Mem
      have hNone := (filterMap_nil_iff _ _).mp hD u0 hu0Own
      unfold isSurplusUnit desiredUnitNames at hu0Sur
      simp only [Bool.and_eq_true, Bool.not_eq_true'] at hu0Sur
      rw [hWlName, hWlSpec] at hNone
      simp only [hu0Sur.2, Bool.false_eq_true, ite_false] at hNone
      cases hNone
    | cons act rest2 =>
      refine ⟨act, _, by rw [List.nil_append, List.cons_append], ?_, ?_⟩
      · obtain ⟨u, _, huAct⟩ := filterMap_cons_head _ _ act rest2 hD
        split at huAct
        · cases huAct
        · cases huAct; intro h; cases h
      · obtain ⟨u, huOwn, huAct⟩ := filterMap_cons_head _ _ act rest2 hD
        split at huAct
        · cases huAct
        · cases huAct
          have huMem : u ∈ s.units := (hp.2.1 u).mp huOwn
          have hFind : findUnit s.units u.name = some u := findUnit_of_mem_nodup hnd huMem
          have hBneSelf : (u.revision != u.revision) = false := nat_bne_self u.revision
          unfold applyWorkloadAction
          simp only [hFind, hBneSelf, Bool.false_eq_true, ite_false]
          exact ⟨_, rfl⟩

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
  have hSub : isSubdomain u.name = true := (hWf.2.2.2.2.2.2 u huMem).2.2.2.2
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

private theorem wlUnitActs_nil_of_badDesiredCount_zero {cfg : ClusterConfig} {d : DesiredWorkload}
    {s : ClusterState} {tenant : String} {wl : WorkloadItem}
    (hWf : CoreStoreWF cfg s)
    (hDName : d.name = cfg.workloadName)
    (hWlName : wl.name = d.name)
    (hWlSpec : wl.spec = d.spec)
    (hBad0 : badDesiredCount d s.units = 0) :
    wlUnitActs tenant wl (collectOwnedUnits wl.name s.units) = [] := by
  have hnd : unitsNoDup s.units := hWf.2.2.2.2.2.1
  have hOwn : ∀ u, u ∈ s.units → u.spec.owner = [qualifiedWorkload, wl.name] := by
    intro u hu; rw [hWlName, hDName]; exact (hWf.2.2.2.2.2.2 u hu).2.2.1
  have hp := collectOwnedUnits_props wl.name s.units hnd hOwn
  unfold wlUnitActs
  rw [filterMap_nil_iff]
  intro i hiRange
  have hiD : i ∈ List.range d.spec.replicas := by rw [← hWlSpec]; exact hiRange
  have hNotBad := (filter_length_zero_iff _ _).mp hBad0 i hiD
  unfold wlUnitAction
  dsimp only
  rw [hp.1, hWlName]
  cases hFind : findUnit s.units (unitName d.name i) with
  | none =>
    simp only [unitMatchesDesired, hFind, Bool.not_false] at hNotBad
    cases hNotBad
  | some existing =>
    simp only [unitMatchesDesired, hFind, Bool.not_eq_false', Bool.and_eq_true] at hNotBad
    have hM : unitOwnedSpecMatches
        (unitSpecFromTemplate [qualifiedWorkload, d.name] wl.spec.template
          wl.spec.refs none) existing.spec = true := by
      rw [hWlSpec]; exact hNotBad.2
    simp only [hM, Bool.not_true, Bool.false_eq_true, ite_false]

private theorem wlDeleteActs_nil_of_surplusCount_zero {cfg : ClusterConfig} {d : DesiredWorkload}
    {s : ClusterState} {tenant : String} {wl : WorkloadItem}
    (hWf : CoreStoreWF cfg s)
    (hDName : d.name = cfg.workloadName)
    (hWlName : wl.name = d.name)
    (hWlSpec : wl.spec = d.spec)
    (hSur0 : surplusCount d s.units = 0) :
    wlDeleteActs tenant wl (collectOwnedUnits wl.name s.units) = [] := by
  have hnd : unitsNoDup s.units := hWf.2.2.2.2.2.1
  have hOwn : ∀ u, u ∈ s.units → u.spec.owner = [qualifiedWorkload, wl.name] := by
    intro u hu; rw [hWlName, hDName]; exact (hWf.2.2.2.2.2.2 u hu).2.2.1
  have hp := collectOwnedUnits_props wl.name s.units hnd hOwn
  unfold wlDeleteActs
  rw [filterMap_nil_iff]
  intro u huOwn
  have huMem : u ∈ s.units := (hp.2.1 u).mp huOwn
  have hSurF := (filter_length_zero_iff _ _).mp hSur0 u huMem
  have huOwner : u.spec.owner = [qualifiedWorkload, d.name] := by
    rw [hDName]; exact (hWf.2.2.2.2.2.2 u huMem).2.2.1
  unfold isSurplusUnit desiredUnitNames at hSurF
  rw [huOwner] at hSurF
  simp only [beq_self_eq_true, Bool.true_and, Bool.not_eq_false'] at hSurF
  rw [hWlName, hWlSpec]
  simp only [hSurF, ite_true]

private theorem wlDesiredStatus_eq_targetWlStatus (d : DesiredWorkload) (uStar : List UnitItem)
    (wl : WorkloadItem)
    (hName : wl.name = d.name) (hGen : wl.generation = d.generation) (hSpec : wl.spec = d.spec) :
    wlDesiredStatus wl (collectOwnedUnits wl.name uStar) false = targetWlStatus d uStar := by
  unfold targetWlStatus wlDesiredStatus wlReadyCount
  dsimp only
  rw [hName, hGen, hSpec]

private theorem workloadStatusMatches_target (d : DesiredWorkload) (uStar : List UnitItem) :
    workloadStatusMatches (targetWlStatus d uStar) (targetWlStatus d uStar) = true :=
  workloadStatusMatches_desired _ _ _

private theorem reconcileWorkload_of_specRank_zero {cfg : ClusterConfig} {d : DesiredWorkload}
    {s : ClusterState} {wl : WorkloadItem}
    (hWf : CoreStoreWF cfg s)
    (hDName : d.name = cfg.workloadName)
    (hWlName : wl.name = d.name)
    (hWlGen : wl.generation = d.generation)
    (hWlSpec : wl.spec = d.spec)
    (hValidTpl : validUnitTemplate wl.spec.template = true)
    (hRank0 : workloadSpecRank d s.units = 0) :
    reconcileWorkload { tenant := s.tenant, workload := wl, units := s.units } =
      .ok (if !wl.hasStatus || !workloadStatusMatches (targetWlStatus d s.units) wl.status then
            [{
              kind := .updateStatus, tenant := s.tenant,
              object := { group := groupWork, kind := kindWorkload, name := wl.name },
              expectedRev := wl.revision, specLeafPaths := [], unitSpec := none,
              placement := none, workloadStatus := some (targetWlStatus d s.units), statusOps := []
            }]
          else []) := by
  have hLab : isLabel s.tenant = true := by rw [hWf.1]; exact cfg.validTenant
  have hSub : isSubdomain wl.name = true := by rw [hWlName, hDName]; exact cfg.validName
  have hBad0 : badDesiredCount d s.units = 0 := by unfold workloadSpecRank at hRank0; omega
  have hSur0 : surplusCount d s.units = 0 := by unfold workloadSpecRank at hRank0; omega
  have hU := wlUnitActs_nil_of_badDesiredCount_zero (tenant := s.tenant) hWf hDName hWlName hWlSpec hBad0
  have hD := wlDeleteActs_nil_of_surplusCount_zero (tenant := s.tenant) hWf hDName hWlName hWlSpec hSur0
  have hDes := wlDesiredStatus_eq_targetWlStatus d s.units wl hWlName hWlGen hWlSpec
  unfold reconcileWorkload
  simp only [hLab, hSub, hValidTpl, Bool.not_true, Bool.false_eq_true, ite_false, hU, hD,
    List.isEmpty_nil, Bool.or_self, List.nil_append, wlStatusActs, hDes]

private theorem workloadStatusSettled_of_specRank_zero {cfg : ClusterConfig} {d : DesiredWorkload}
    {s : ClusterState}
    (hDes : workloadDesiredStableCore cfg d s)
    (hRank0 : workloadSpecRank d s.units = 0) :
    workloadStatusSettled s =
      (s.workload.hasStatus && workloadStatusMatches (targetWlStatus d s.units) s.workload.status) := by
  have hWf := hDes.1
  have hBad0 : badDesiredCount d s.units = 0 := by unfold workloadSpecRank at hRank0; omega
  have hSur0 : surplusCount d s.units = 0 := by unfold workloadSpecRank at hRank0; omega
  have hU := wlUnitActs_nil_of_badDesiredCount_zero (tenant := s.tenant) hWf hDes.2.2.2.2 hDes.2.1 hDes.2.2.2.1 hBad0
  have hD := wlDeleteActs_nil_of_surplusCount_zero (tenant := s.tenant) hWf hDes.2.2.2.2 hDes.2.1 hDes.2.2.2.1 hSur0
  have hSt := wlDesiredStatus_eq_targetWlStatus d s.units s.workload hDes.2.1 hDes.2.2.1 hDes.2.2.2.1
  unfold workloadStatusSettled
  simp only [hU, hD, List.isEmpty_nil, Bool.not_true, Bool.or_self, wlStatusActs, hSt]
  cases s.workload.hasStatus <;> cases workloadStatusMatches (targetWlStatus d s.units) s.workload.status <;> rfl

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
  · rcases hRead with ⟨_, wl, hPc, rfl⟩ | ⟨_, wl, act, rest, retries, hPc, rfl⟩
    · have hWlCur := h2f.1.1.2.1
      unfold wlPcInputCurrent at hWlCur; rw [hPc] at hWlCur
      have hCB := h2f.1.1.1.1.1.1.1.2.2.2.1
      have hCacheU : wlCacheUnits s = uStar := h2f.2.2.2.2 s.wlCacheUnitsRev hp2Cache hCB.1.2.2
      have hValidTpl : validUnitTemplate wl.spec.template = true := by
        rw [hWlCur.2.2, ← h2f.1.1.1.1.1.1.2.1.2.2.2.1]
        exact h2f.1.1.1.1.1.1.1.1.2.2.2.2.1.2.1
      have hRec := reconcileWorkload_of_specRank_zero h2f.1.1.1.1.1.1.1.1
        h2f.1.1.1.1.1.1.2.1.2.2.2.2 hWlCur.1 hWlCur.2.1 hWlCur.2.2 hValidTpl h2f.1.2.1
      rw [h2f.2.1] at hRec
      unfold wlUnitsInputCurrent
      dsimp only
      rw [hCacheU, hRec]
      dsimp only
      by_cases hNeed : (!wl.hasStatus || !workloadStatusMatches (targetWlStatus d uStar) wl.status) = true
      · simp [hNeed, wlNextExec]
      · simp [hNeed, wlNextExec]
    · unfold wlUnitsInputCurrent at hUIC; rw [hPc] at hUIC
      obtain ⟨⟨hk, hst⟩, hRestNil⟩ := hUIC
      subst hRestNil
      unfold wlUnitsInputCurrent
      dsimp only
      cases hRe : wlRecomputeAction s.tenant wl act s with
      | none => trivial
      | some act' =>
        unfold wlRecomputeAction at hRe
        simp only [hk] at hRe
        split at hRe
        · cases hRe
        · simp only [hst] at hRe
          split at hRe
          · cases hRe
          · cases hRe; exact ⟨⟨rfl, rfl⟩, rfl⟩
  · obtain ⟨_, wl, act, rest, retries, hPc, hBody⟩ := hWrite
    unfold wlUnitsInputCurrent at hUIC; rw [hPc] at hUIC
    obtain ⟨⟨hk, hst⟩, hRestNil⟩ := hUIC
    subst hRestNil
    cases hApp : applyWorkloadAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      trivial
    | none =>
      simp only [hApp] at hBody
      split at hBody
      · subst hBody; trivial
      · subst hBody
        change wlUnitsInputCurrent d uStar { s with
          wlPc := if retries < maxImmediateRetries then .exec wl act [] (retries + 1) true else .idle,
          wlRocRetries := s.wlRocRetries + 1, lastActor := some .workload, lastRequest := some act.toRequest }
        by_cases hlt : retries < maxImmediateRetries
        · simp only [hlt, ite_true]; exact ⟨⟨hk, hst⟩, rfl⟩
        · simp only [hlt, ite_false]; trivial

private theorem s3_step_workload_eq_or_status_settled {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate} {p0 p2 : Nat} {uStar : List UnitItem} {s s' : ClusterState}
    (hNext : Next cfg s s') (h3 : S3Inv cfg d ns p0 p2 uStar s) :
    s'.workload = s.workload ∨ wlStatusBad s' = 0 := by
  have hF := h3.1.1.1.1.1.1.1.2.2.2
  have h3' := s3Inv_step hNext h3
  rcases hNext with hCom | hWl | hPl
  · rw [commonStep_post_quiescence_eq hF hCom]; exact Or.inl rfl
  · rcases hWl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, rfl⟩ |
        (⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩) | ⟨_, wl, act, rest, retries, hPc, hBody⟩ | hFail
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · cases hApp : applyWorkloadAction s act with
      | none =>
        simp only [hApp] at hBody
        split at hBody <;> (subst hBody; exact Or.inl rfl)
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        have hUIC := h3.2.2
        unfold wlUnitsInputCurrent at hUIC; rw [hPc] at hUIC
        obtain ⟨⟨hk, hst⟩, _⟩ := hUIC
        obtain ⟨hWlEq, hUEq, _⟩ := applyWorkloadAction_updateStatus_props hk hst hApp
        have hSet := workloadStatusSettled_of_specRank_zero h3'.1.1.1.1.1.1.1.2.1 h3'.1.1.2.1
        have hMat : workloadStatusMatches (targetWlStatus d uStar) (targetWlStatus d uStar) = true :=
          workloadStatusMatches_target d uStar
        have hSetT : workloadStatusSettled { sApp with wlPc := wlNextExec wl rest } = true := by
          rw [hSet]
          change sApp.workload.hasStatus && workloadStatusMatches (targetWlStatus d sApp.units) sApp.workload.status = true
          rw [hWlEq, hUEq, h3.1.2.1]
          simp only [Bool.true_and]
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
  · have hSet1 := workloadStatusSettled_of_specRank_zero h.1.1.1.1.1.1.1.1.2.1 h.1.1.1.2.1
    have hSet2 := workloadStatusSettled_of_specRank_zero h3'.1.1.1.1.1.1.1.2.1 h3'.1.1.2.1
    have hEq : workloadStatusSettled s' = workloadStatusSettled s := by
      rw [hSet1, hSet2, hWlEq, h3'.1.2.1, h.1.1.2.1]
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
  have hP0 : S0WithP0 cfg d ns p0 (tr 0) :=
    ⟨hS0, snapPropSince_init hS0.1.1.2.1
      ⟨hS0.1.2.1.2.1, hS0.1.2.1.2.2.1, hS0.1.2.1.2.2.2.1, hS0.1.2.2.1.1⟩⟩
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
    SameU s ∧ p' ≤ s.wlCacheUnitsRev ∧ ∃ wl, s.wlPc = .readingUnits wl
  have hA3 : leadsTo (liftState (fun s => (SameU s ∧ p' ≤ s.wlCacheUnitsRev) ∧ s.wlPc = .idle))
      (liftState (fun s => P3 s ∨ Esc s)) tr := by
    refine wf1_rule (Next := Next cfg) (a := wlStartStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlSt
    · intro s s' hN ⟨hSC, hIdle⟩
      rcases hSameCacheSafe s s' hN hSC with hSC' | hE
      · rcases next_post_quiescence_wlPc_cases hSC.1.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨hSC', hEq.trans hIdle⟩
        · obtain ⟨_, _, _, rfl⟩ := hStart
          exact Or.inr (Or.inl ⟨hSC'.1, hSC'.2, wlCacheWl s, rfl⟩)
        · rcases hRead with ⟨_, _, hPc, _⟩ | ⟨_, _, _, _, _, hPc, _⟩ <;> (rw [hIdle] at hPc; cases hPc)
        · obtain ⟨_, _, _, _, _, hPc, _⟩ := hWrite; rw [hIdle] at hPc; cases hPc
      · exact Or.inr (Or.inr hE)
    · intro s s' hN hStart ⟨hSC, _⟩
      rcases hSameCacheSafe s s' hN hSC with hSC' | hE
      · obtain ⟨_, _, _, rfl⟩ := hStart
        exact Or.inl ⟨hSC'.1, hSC'.2, wlCacheWl s, rfl⟩
      · exact Or.inr hE
    · intro s ⟨⟨hS, hC⟩, hIdle⟩
      have hWlIn := s1aInv_wlCacheWl hS.1.1
      have hCB := hS.1.1.1.1.1.1.2.2.2.1
      have hCacheU : wlCacheUnits s = s.units := by
        rw [hS.2.1]; exact hS.2.2.2.2 s.wlCacheUnitsRev hC hCB.1.2.2
      have hValidTpl : validUnitTemplate (wlCacheWl s).spec.template = true := by
        rw [hWlIn.2.2, ← hS.1.1.1.1.1.2.1.2.2.2.1]
        exact hS.1.1.1.1.1.1.1.2.2.2.2.1.2.1
      have hRPos : 0 < workloadSpecRank d s.units := by rw [hS.2.1, hW0]; exact hPos
      obtain ⟨act, rest, hRec, _, _⟩ := reconcileWorkload_head_spec_succeeds
        hS.1.1.1.1.1.1.1 hS.1.1.1.1.1.2.1.2.2.2.2 hWlIn.1 hWlIn.2.2 hValidTpl hRPos
      refine ⟨_, hS.1.1.1.1.2.1, hIdle, ⟨act, rest, ?_⟩, rfl⟩
      unfold wlCacheSnap
      rw [hCacheU]
      exact hRec
  -- Step A4: wlReadStep computes an immediately-succeeding spec action
  let P4 : ClusterState → Prop := fun s =>
    SameU s ∧ ∃ wl act rest retries,
      s.wlPc = .exec wl act rest retries false ∧
      act.kind ≠ .updateStatus ∧
      ∃ sApp, applyWorkloadAction s act = some sApp
  have hA4 : leadsTo (liftState P3) (liftState (fun s => P4 s ∨ Esc s)) tr := by
    refine wf1_rule (Next := Next cfg) (a := wlReadStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlRd
    · intro s s' hN ⟨hS, hC, wl, hPc⟩
      rcases hSameCacheSafe s s' hN ⟨hS, hC⟩ with ⟨hS', hC'⟩ | hE
      · rcases next_post_quiescence_wlPc_cases hS.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨hS', hC', wl, hEq.trans hPc⟩
        · have hId := hStart.2.1; rw [hPc] at hId; cases hId
        · rcases hRead with ⟨_, wl1, hPc1, rfl⟩ | ⟨_, _, _, _, _, hPc1, _⟩
          · rw [hPc] at hPc1; cases hPc1
            have hWlCur := hS.1.2.1
            unfold wlPcInputCurrent at hWlCur; rw [hPc] at hWlCur
            have hCB := hS.1.1.1.1.1.1.2.2.2.1
            have hCacheU : wlCacheUnits s = s.units := by
              rw [hS.2.1]; exact hS.2.2.2.2 s.wlCacheUnitsRev hC hCB.1.2.2
            have hValidTpl : validUnitTemplate wl.spec.template = true := by
              rw [hWlCur.2.2, ← hS.1.1.1.1.1.2.1.2.2.2.1]
              exact hS.1.1.1.1.1.1.1.2.2.2.2.1.2.1
            have hRPos : 0 < workloadSpecRank d s.units := by rw [hS.2.1, hW0]; exact hPos
            obtain ⟨act, rest, hRec, hNe, hSome⟩ := reconcileWorkload_head_spec_succeeds
              hS.1.1.1.1.1.1.1 hS.1.1.1.1.1.2.1.2.2.2.2 hWlCur.1 hWlCur.2.2 hValidTpl hRPos
            refine Or.inr (Or.inl ⟨hS', wl, act, rest, 0, ?_, hNe,
              applyWorkloadAction_some_of_units_eq (s := s) hNe rfl hSome⟩)
            dsimp only
            rw [hCacheU, hRec]
            rfl
          · rw [hPc] at hPc1; cases hPc1
        · obtain ⟨_, _, _, _, _, hPc1, _⟩ := hWrite; rw [hPc] at hPc1; cases hPc1
      · exact Or.inr (Or.inr hE)
    · intro s s' hN hRead ⟨hS, hC, wl, hPc⟩
      rcases hSameCacheSafe s s' hN ⟨hS, hC⟩ with ⟨hS', _⟩ | hE
      · rcases hRead with ⟨_, wl1, hPc1, rfl⟩ | ⟨_, _, _, _, _, hPc1, _⟩
        · rw [hPc] at hPc1; cases hPc1
          have hWlCur := hS.1.2.1
          unfold wlPcInputCurrent at hWlCur; rw [hPc] at hWlCur
          have hCB := hS.1.1.1.1.1.1.2.2.2.1
          have hCacheU : wlCacheUnits s = s.units := by
            rw [hS.2.1]; exact hS.2.2.2.2 s.wlCacheUnitsRev hC hCB.1.2.2
          have hValidTpl : validUnitTemplate wl.spec.template = true := by
            rw [hWlCur.2.2, ← hS.1.1.1.1.1.2.1.2.2.2.1]
            exact hS.1.1.1.1.1.1.1.2.2.2.2.1.2.1
          have hRPos : 0 < workloadSpecRank d s.units := by rw [hS.2.1, hW0]; exact hPos
          obtain ⟨act, rest, hRec, hNe, hSome⟩ := reconcileWorkload_head_spec_succeeds
            hS.1.1.1.1.1.1.1 hS.1.1.1.1.1.2.1.2.2.2.2 hWlCur.1 hWlCur.2.2 hValidTpl hRPos
          refine Or.inl ⟨hS', wl, act, rest, 0, ?_, hNe,
            applyWorkloadAction_some_of_units_eq (s := s) hNe rfl hSome⟩
          dsimp only
          rw [hCacheU, hRec]
          rfl
        · rw [hPc] at hPc1; cases hPc1
      · exact Or.inr hE
    · intro s ⟨hS, _, _, hPc⟩
      exact wlReadStep_enabled_reading hS.1.1.1.1.2.1 hPc
  -- Step A5: wlWriteStep commits the spec action and drops W
  have hA5 : leadsTo (liftState P4) (liftState Esc) tr := by
    refine wf1_rule (Next := Next cfg) (a := wlWriteStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlWr
    · intro s s' hN ⟨hS, wl, act, rest, retries, hPc, hNe, hSome⟩
      rcases hSameSafe s s' hN hS with hS' | hE
      · rcases next_post_quiescence_wlPc_cases hS.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨hS', wl, act, rest, retries, hEq.trans hPc, hNe,
            applyWorkloadAction_some_of_units_eq hNe (hS'.2.1.trans hS.2.1.symm) hSome⟩
        · have hId := hStart.2.1; rw [hPc] at hId; cases hId
        · rcases hRead with ⟨_, _, hPc1, _⟩ | ⟨_, _, _, _, _, hPc1, _⟩ <;> (rw [hPc] at hPc1; cases hPc1)
        · obtain ⟨_, wl1, act1, rest1, retries1, hPc1, hBody⟩ := hWrite
          rw [hPc] at hPc1; cases hPc1
          obtain ⟨sApp, hApp⟩ := hSome
          simp only [hApp] at hBody; subst hBody
          have hWlCur := hS.1.2.1
          unfold wlPcInputCurrent at hWlCur; rw [hPc] at hWlCur
          have hWlPc := hS.1.1.1.1.1.1.2.2.2.2.2.1
          unfold WlPcWellFormed at hWlPc; rw [hPc] at hWlPc
          have hLt := applyWorkloadAction_specRank_lt hS.1.1.1.1.1.1.1 hS.1.1.1.1.1.1.2.1
            hS.1.1.1.1.1.1.2.2.1 hS.1.1.1.1.1.2.1.2.2.2.2 hWlCur.1 hWlCur.2.2 hWlPc.2.2.1 hNe hApp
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
      have hWlPc := hS.1.1.1.1.1.1.2.2.2.2.2.1
      unfold WlPcWellFormed at hWlPc; rw [hPc] at hWlPc
      have hLt := applyWorkloadAction_specRank_lt hS.1.1.1.1.1.1.1 hS.1.1.1.1.1.1.2.1
        hS.1.1.1.1.1.1.2.2.1 hS.1.1.1.1.1.2.1.2.2.2.2 hWlCur.1 hWlCur.2.2 hWlPc.2.2.1 hNe hApp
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
            have hSome := applyPlacementAction_some_of_reconcile hS.1.1.1.1.1.1.1.2.2.2.2.2.1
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
          have hSome := applyPlacementAction_some_of_reconcile hS.1.1.1.1.1.1.1.2.2.2.2.2.1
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
    let wl0 := (tr 0).workload
    let p3 := (tr 0).rev
    let FrozenWl : ClusterState → Prop := fun s =>
      S3Inv cfg d ns p0 p2 uStar s ∧
      wlStatusBad s = 1 ∧
      s.workload = wl0 ∧
      SnapPropSince (fun snap => snap.workload = wl0) p3 s
    have hFrozenSafe : ∀ s s', Next cfg s s' → FrozenWl s → FrozenWl s' ∨ Esc4 s' := by
      intro s s' hN ⟨h3, hB1, hWlEq, hSP⟩
      have h3' := s3Inv_step hN h3
      rcases s3_step_workload_eq_or_status_settled hN h3 with hWEq | hZero
      · have hWl' : s'.workload = wl0 := hWEq.trans hWlEq
        have hSet1 := workloadStatusSettled_of_specRank_zero h3.1.1.1.1.1.1.1.2.1 h3.1.1.2.1
        have hSet2 := workloadStatusSettled_of_specRank_zero h3'.1.1.1.1.1.1.1.2.1 h3'.1.1.2.1
        have hSetEq : workloadStatusSettled s' = workloadStatusSettled s := by
          rw [hSet1, hSet2, hWEq, h3'.1.2.1, h3.1.2.1]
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
    -- Helper: when FrozenWl s holds, reconcileWorkload on (wl0, uStar) emits [stAct]
    have hRecFrozen : ∀ s, FrozenWl s →
        reconcileWorkload { tenant := s.tenant, workload := wl0, units := uStar } =
          .ok [{
            kind := .updateStatus, tenant := s.tenant,
            object := { group := groupWork, kind := kindWorkload, name := wl0.name },
            expectedRev := wl0.revision, specLeafPaths := [], unitSpec := none,
            placement := none, workloadStatus := some (targetWlStatus d uStar), statusOps := []
          }] := by
      intro s ⟨h3, hB1, hWlEq, _⟩
      have hDes := h3.1.1.1.1.1.1.1.2.1
      have hValidTpl : validUnitTemplate wl0.spec.template = true := by
        rw [← hWlEq]; exact hDes.1.2.2.2.2.1.2.1
      have hRec := reconcileWorkload_of_specRank_zero hDes.1 hDes.2.2.2.2
        (by rw [← hWlEq]; exact hDes.2.1)
        (by rw [← hWlEq]; exact hDes.2.2.1)
        (by rw [← hWlEq]; exact hDes.2.2.2.1)
        hValidTpl h3.1.1.2.1
      rw [h3.1.2.1] at hRec
      have hSet := workloadStatusSettled_of_specRank_zero hDes h3.1.1.2.1
      have hSetF : workloadStatusSettled s = false := by
        unfold wlStatusBad at hB1
        cases hs : workloadStatusSettled s
        · rfl
        · simp only [hs, ite_true] at hB1; omega
      rw [hSetF, hWlEq, h3.1.2.1] at hSet
      have hNeed : (!wl0.hasStatus || !workloadStatusMatches (targetWlStatus d uStar) wl0.status) = true := by
        cases hhs : wl0.hasStatus <;> cases hms : workloadStatusMatches (targetWlStatus d uStar) wl0.status
        · rfl
        · rfl
        · rfl
        · simp only [hhs, hms, Bool.and_self] at hSet; cases hSet
      rw [hNeed] at hRec
      simpa only [ite_true] using hRec
    -- Step 4.3: wlStartStep moves .idle -> .readingUnits wl0
    have h43 : leadsTo (liftState (fun s => (FrozenWl s ∧ p3 ≤ s.wlCacheWlRev) ∧ s.wlPc = .idle))
        (liftState (fun s => (FrozenWl s ∧ s.wlPc = .readingUnits wl0) ∨ Esc4 s)) tr := by
      refine wf1_rule (Next := Next cfg) (a := wlStartStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlSt
      · intro s s' hN ⟨hFC, hIdle⟩
        rcases hFrozenCacheSafe s s' hN hFC with hFC' | hE
        · rcases next_post_quiescence_wlPc_cases hFC.1.1.1.1.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
          · exact Or.inl ⟨hFC', hEq.trans hIdle⟩
          · obtain ⟨_, _, _, rfl⟩ := hStart
            have hCB := hFC.1.1.1.1.1.1.1.1.1.1.2.2.2.1
            have hCW : wlCacheWl s = wl0 := hFC.1.2.2.2.2.2 s.wlCacheWlRev hFC.2 hCB.1.1.2
            exact Or.inr (Or.inl ⟨hFC'.1, by dsimp only; rw [hCW]⟩)
          · rcases hRead with ⟨_, _, hPc, _⟩ | ⟨_, _, _, _, _, hPc, _⟩ <;> (rw [hIdle] at hPc; cases hPc)
          · obtain ⟨_, _, _, _, _, hPc, _⟩ := hWrite; rw [hIdle] at hPc; cases hPc
        · exact Or.inr (Or.inr hE)
      · intro s s' hN hStart ⟨hFC, _⟩
        rcases hFrozenCacheSafe s s' hN hFC with hFC' | hE
        · obtain ⟨_, _, _, rfl⟩ := hStart
          have hCB := hFC.1.1.1.1.1.1.1.1.1.1.2.2.2.1
          have hCW : wlCacheWl s = wl0 := hFC.1.2.2.2.2.2 s.wlCacheWlRev hFC.2 hCB.1.1.2
          exact Or.inl ⟨hFC'.1, by dsimp only; rw [hCW]⟩
        · exact Or.inr hE
      · intro s ⟨⟨hFr, hC⟩, hIdle⟩
        have hCB := hFr.1.1.1.1.1.1.1.1.1.2.2.2.1
        have hCW : wlCacheWl s = wl0 := hFr.2.2.2.2.2 s.wlCacheWlRev hC hCB.1.1.2
        have hCU : wlCacheUnits s = uStar := hFr.1.1.2.2.2.2 s.wlCacheUnitsRev hFr.1.2.1 hCB.1.2.2
        have hRec := hRecFrozen s hFr
        rw [← hCW, ← hCU] at hRec
        exact ⟨_, hFr.1.1.1.1.1.1.1.2.1, hIdle, ⟨_, [], hRec⟩, rfl⟩
    -- Step 4.4: wlReadStep computes the exact status-update action at wl0.revision
    let P44 : ClusterState → Prop := fun s =>
      FrozenWl s ∧ ∃ act,
        s.wlPc = .exec wl0 act [] 0 false ∧
        act.kind = .updateStatus ∧
        act.expectedRev = wl0.revision ∧
        act.workloadStatus = some (targetWlStatus d uStar)
    have h44 : leadsTo (liftState (fun s => FrozenWl s ∧ s.wlPc = .readingUnits wl0))
        (liftState (fun s => P44 s ∨ Esc4 s)) tr := by
      refine wf1_rule (Next := Next cfg) (a := wlReadStep cfg) ?_ ?_ ?_ hf.hNext hf.hWlRd
      · intro s s' hN ⟨hFr, hPc⟩
        rcases hFrozenSafe s s' hN hFr with hFr' | hE
        · rcases next_post_quiescence_wlPc_cases hFr.1.1.1.1.1.1.1.1.2.2.2 hN with hEq | hStart | hRead | hWrite
          · exact Or.inl ⟨hFr', hEq.trans hPc⟩
          · have hId := hStart.2.1; rw [hPc] at hId; cases hId
          · rcases hRead with ⟨_, wl1, hPc1, rfl⟩ | ⟨_, _, _, _, _, hPc1, _⟩
            · rw [hPc] at hPc1; cases hPc1
              have hCB := hFr.1.1.1.1.1.1.1.1.1.2.2.2.1
              have hCU : wlCacheUnits s = uStar := hFr.1.1.2.2.2.2 s.wlCacheUnitsRev hFr.1.2.1 hCB.1.2.2
              have hRec := hRecFrozen s hFr
              let stAct : Action := {
                kind := .updateStatus, tenant := s.tenant,
                object := { group := groupWork, kind := kindWorkload, name := wl0.name },
                expectedRev := wl0.revision, specLeafPaths := [], unitSpec := none,
                placement := none, workloadStatus := some (targetWlStatus d uStar), statusOps := []
              }
              refine Or.inr (Or.inl ⟨hFr', stAct, ?_, rfl, rfl, rfl⟩)
              dsimp only
              rw [hCU, hRec]
              rfl
            · rw [hPc] at hPc1; cases hPc1
          · obtain ⟨_, _, _, _, _, hPc1, _⟩ := hWrite; rw [hPc] at hPc1; cases hPc1
        · exact Or.inr (Or.inr hE)
      · intro s s' hN hRead ⟨hFr, hPc⟩
        rcases hFrozenSafe s s' hN hFr with hFr' | hE
        · rcases hRead with ⟨_, wl1, hPc1, rfl⟩ | ⟨_, _, _, _, _, hPc1, _⟩
          · rw [hPc] at hPc1; cases hPc1
            have hCB := hFr.1.1.1.1.1.1.1.1.1.2.2.2.1
            have hCU : wlCacheUnits s = uStar := hFr.1.1.2.2.2.2 s.wlCacheUnitsRev hFr.1.2.1 hCB.1.2.2
            have hRec := hRecFrozen s hFr
            let stAct : Action := {
              kind := .updateStatus, tenant := s.tenant,
              object := { group := groupWork, kind := kindWorkload, name := wl0.name },
              expectedRev := wl0.revision, specLeafPaths := [], unitSpec := none,
              placement := none, workloadStatus := some (targetWlStatus d uStar), statusOps := []
            }
            refine Or.inl ⟨hFr', stAct, ?_, rfl, rfl, rfl⟩
            dsimp only
            rw [hCU, hRec]
            rfl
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
          · rcases hRead with ⟨_, _, hPc1, _⟩ | ⟨_, _, _, _, _, hPc1, _⟩ <;> (rw [hPc] at hPc1; cases hPc1)
          · obtain ⟨_, wl1, act1, rest1, retries1, hPc1, hBody⟩ := hWrite
            rw [hPc] at hPc1; cases hPc1
            have hApp : applyWorkloadAction s act = some (commitStore s
                { s.workload with revision := s.rev + 1, status := targetWlStatus d uStar, hasStatus := true }
                s.units s.nodes (some .workload) (some act.toRequest)) := by
              unfold applyWorkloadAction
              have hRevEq : s.workload.revision = act.expectedRev := by rw [hFr.2.2.1, hExp]
              have hBne : (s.workload.revision != act.expectedRev) = false := by
                rw [hRevEq]; exact nat_bne_self _
              simp only [hk, hSt, hBne, Bool.false_eq_true, ite_false]
            simp only [hApp] at hBody; subst hBody
            have h3' := s3Inv_step hN hFr.1
            have hSet := workloadStatusSettled_of_specRank_zero h3'.1.1.1.1.1.1.1.2.1 h3'.1.1.2.1
            have hMat := workloadStatusMatches_target d uStar
            have hSetT : workloadStatusSettled { commitStore s
                { s.workload with revision := s.rev + 1, status := targetWlStatus d uStar, hasStatus := true }
                s.units s.nodes (some .workload) (some act.toRequest) with wlPc := wlNextExec wl0 [] } = true := by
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
            { s.workload with revision := s.rev + 1, status := targetWlStatus d uStar, hasStatus := true }
            s.units s.nodes (some .workload) (some act.toRequest)) := by
          unfold applyWorkloadAction
          have hRevEq : s.workload.revision = act.expectedRev := by rw [hFr.2.2.1, hExp]
          have hBne : (s.workload.revision != act.expectedRev) = false := by
            rw [hRevEq]; exact nat_bne_self _
          simp only [hk, hSt, hBne, Bool.false_eq_true, ite_false]
        simp only [hApp] at hBody; subst hBody
        have h3' := s3Inv_step hN hFr.1
        have hSet := workloadStatusSettled_of_specRank_zero h3'.1.1.1.1.1.1.1.2.1 h3'.1.1.2.1
        have hMat := workloadStatusMatches_target d uStar
        have hSetT : workloadStatusSettled { commitStore s
            { s.workload with revision := s.rev + 1, status := targetWlStatus d uStar, hasStatus := true }
            s.units s.nodes (some .workload) (some act.toRequest) with wlPc := wlNextExec wl0 [] } = true := by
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
      ⟨⟨h30, hBad1, rfl, snapPropSince_init h30.1.1.1.1.1.1.1.1.2.1 rfl⟩, Nat.le_refl _⟩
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
  have hWlMatch : workloadMatched cfg d _ :=
    ⟨hStabJ.1.1, hDes.2.1, hDes.2.2.1, hDes.2.2.2.1,
     by unfold workloadRank; rw [hW0, hBad0]⟩
  have hPlMatch : placementMatched ns _ :=
    ⟨hNd.1, by unfold placementRank; rw [hPs0, hPt0]⟩
  exact ⟨hWlMatch, hPlMatch⟩

end Nayutar.Esr.ProofClosed
