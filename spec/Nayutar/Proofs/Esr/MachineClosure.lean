import Nayutar.Esr
import Nayutar.Proofs.Esr.Base

set_option autoImplicit false

open Nayutar.Temporal

namespace Nayutar.Esr.ProofMC

/-! ### Round-Robin Machine Closure -/

private noncomputable def tryAct {S : Type} (a : S → S → Prop) (s : S) : S :=
  match Classical.propDecidable (enabled a s) with
  | isTrue h => Classical.choose h
  | isFalse _ => s

private theorem tryAct_eq_choose {S : Type} {a : S → S → Prop} {s : S}
    (h : enabled a s) : a s (tryAct a s) := by
  unfold tryAct
  cases Classical.propDecidable (enabled a s) with
  | isTrue hen => exact Classical.choose_spec hen
  | isFalse hdis => exact False.elim (hdis h)

private theorem tryAct_eq_self {S : Type} {a : S → S → Prop} {s : S}
    (h : ¬ enabled a s) : tryAct a s = s := by
  unfold tryAct
  cases Classical.propDecidable (enabled a s) with
  | isTrue hen => exact False.elim (h hen)
  | isFalse _ => rfl

private theorem tryAct_next {S : Type} {NextAct a : S → S → Prop}
    (hRefl : ∀ s, NextAct s s)
    (hSub : ∀ s s', a s s' → NextAct s s')
    (s : S) : NextAct s (tryAct a s) := by
  rcases Classical.em (enabled a s) with hen | hdis
  · exact hSub s _ (tryAct_eq_choose hen)
  · rw [tryAct_eq_self hdis]
    exact hRefl s

private noncomputable def rrTail {S : Type} (A : Nat → S → S → Prop) (k : Nat) (s0 : S) :
    Nat → S
  | 0 => s0
  | r + 1 => tryAct (A (r % k)) (rrTail A k s0 r)

private noncomputable def rrTrace {S : Type} (A : Nat → S → S → Prop) (k n : Nat)
    (p : Nat → S) : Trace S :=
  fun m => if m ≤ n then p m else rrTail A k (p n) (m - n)

private theorem rrTrace_prefix {S : Type} (A : Nat → S → S → Prop) (k n : Nat)
    (p : Nat → S) (j : Nat) (hj : j ≤ n) :
    rrTrace A k n p j = p j := by
  unfold rrTrace
  split
  · rfl
  · omega

private theorem rrTrace_add {S : Type} (A : Nat → S → S → Prop) (k n : Nat)
    (p : Nat → S) (r : Nat) :
    rrTrace A k n p (n + r) = rrTail A k (p n) r := by
  unfold rrTrace
  cases r with
  | zero =>
    rw [Nat.add_zero]
    split
    · rfl
    · omega
  | succ r =>
    split
    · omega
    · congr 1
      omega

private theorem mul_add_mod_eq {k i : Nat} (hi : i < k) (m : Nat) :
    (m * k + i) % k = i := by
  induction m with
  | zero =>
    rw [Nat.zero_mul, Nat.zero_add]
    exact Nat.mod_eq_of_lt hi
  | succ m ih =>
    have hEq : (m + 1) * k + i = (m * k + i) + k := by
      rw [Nat.succ_mul]
      omega
    rw [hEq, Nat.add_mod_right]
    exact ih

theorem temporal_machine_closure_proof {S : Type} {InitP : S → Prop} {NextAct : S → S → Prop}
    {k : Nat} {A : Nat → S → S → Prop}
    (hRefl : ∀ s, NextAct s s)
    (hSub : ∀ i, i < k → ∀ s s', A i s s' → NextAct s s')
    (n : Nat) (p : Nat → S)
    (hInit : InitP (p 0))
    (hPath : ∀ j, j < n → NextAct (p j) (p (j + 1))) :
    ∃ tr : Trace S,
      (∀ j, j ≤ n → tr j = p j) ∧
      InitP (tr 0) ∧
      always (liftAction NextAct) tr ∧
      (∀ i, i < k → weakFairness (A i) tr) := by
  cases k with
  | zero =>
    let tr : Trace S := fun m => if m ≤ n then p m else p n
    have hPref : ∀ j, j ≤ n → tr j = p j := by
      intro j hj
      dsimp only [tr]
      split
      · rfl
      · omega
    have hInitTr : InitP (tr 0) := by
      rw [hPref 0 (Nat.zero_le n)]
      exact hInit
    have hNextTr : always (liftAction NextAct) tr := by
      intro m
      rw [liftAction_suffix]
      by_cases hlt : m < n
      · rw [hPref m (by omega), hPref (m + 1) (by omega)]
        exact hPath m hlt
      · have hEqM : tr m = p n := by
          dsimp only [tr]
          split
          · exact congrArg p (by omega)
          · rfl
        have hEqM1 : tr (m + 1) = p n := by
          dsimp only [tr]
          split
          · omega
          · rfl
        rw [hEqM, hEqM1]
        exact hRefl (p n)
    exact ⟨tr, hPref, hInitTr, hNextTr, fun i hi => by omega⟩
  | succ k' =>
    let k := k' + 1
    let tr : Trace S := rrTrace A k n p
    have hPref : ∀ j, j ≤ n → tr j = p j := rrTrace_prefix A k n p
    have hInitTr : InitP (tr 0) := by
      rw [hPref 0 (Nat.zero_le n)]
      exact hInit
    have hNextTr : always (liftAction NextAct) tr := by
      intro m
      rw [liftAction_suffix]
      by_cases hlt : m < n
      · rw [hPref m (by omega), hPref (m + 1) (by omega)]
        exact hPath m hlt
      · let r := m - n
        have hm : m = n + r := by omega
        rw [hm, Nat.add_assoc]
        dsimp only [tr]
        rw [rrTrace_add, rrTrace_add]
        have hmod : r % k < k := Nat.mod_lt r (by omega)
        exact tryAct_next hRefl (hSub (r % k) hmod) (rrTail A k (p n) r)
    have hWF : ∀ i, i < k → weakFairness (A i) tr := by
      intro i hi
      rw [weakFairness_iff_always_enabled_leadsTo]
      intro m hEn
      have hmk : m ≤ m * k := by
        dsimp only [k]
        rw [Nat.mul_succ]
        omega
      let r := m * k + i
      let j := n + r - m
      have hIdx : m + j = n + r := by omega
      have hEnj := hEn j
      rw [suffix_suffix, liftState_suffix, hIdx] at hEnj
      dsimp only [tr] at hEnj
      rw [rrTrace_add] at hEnj
      refine ⟨j, ?_⟩
      rw [suffix_suffix, liftAction_suffix, hIdx, Nat.add_assoc]
      dsimp only [tr]
      rw [rrTrace_add, rrTrace_add]
      change A i (rrTail A k (p n) r) (tryAct (A (r % k)) (rrTail A k (p n) r))
      have hModEq : r % k = i := mul_add_mod_eq hi m
      rw [hModEq]
      exact tryAct_eq_choose hEnj
    exact ⟨tr, hPref, hInitTr, hNextTr, hWF⟩

/-! ### Fault-Stop Weak Fairness Equivalence -/

private theorem applyWorkloadAction_meta {s sApp : ClusterState} {act : Action}
    (h : applyWorkloadAction s act = some sApp) :
    sApp.faultsStopped = s.faultsStopped ∧ sApp.lastActor = some .workload := by
  unfold applyWorkloadAction at h
  cases hk : act.kind with
  | apply =>
    simp only [hk] at h
    cases hds : act.unitSpec with
    | none => rw [hds] at h; cases h
    | some _ =>
      rw [hds] at h
      cases hrev : (act.expectedRev == 0) <;>
        simp only [hrev, Bool.false_eq_true, ite_false, ite_true] at h
      · cases h
      · cases hf : findUnit s.units act.object.name with
        | none => rw [hf] at h; cases h; exact ⟨rfl, rfl⟩
        | some _ => rw [hf] at h; cases h
  | prune =>
    simp only [hk] at h; cases h
  | delete | deleteOrphan =>
    simp only [hk] at h
    cases hzero : (act.expectedRev == 0 || act.expectedUid == "") <;>
      simp only [hzero, Bool.false_eq_true, ite_false, ite_true] at h
    · cases hf : findUnit s.units act.object.name with
      | none => rw [hf] at h; cases h
      | some cur =>
        rw [hf] at h
        cases hne : (cur.revision != act.expectedRev || cur.uid != act.expectedUid) <;>
          simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
        · cases h; exact ⟨rfl, rfl⟩
        · cases h
    · cases h
  | updateStatus =>
    simp only [hk] at h
    cases hwl : s.workload with
    | none => simp only [hwl] at h; cases h
    | some wl =>
      cases hst : act.workloadStatus with
      | none => simp only [hwl, hst] at h; cases h
      | some _ =>
        simp only [hwl, hst] at h
        cases hne : (wl.revision != act.expectedRev) <;>
          simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
        · cases h; exact ⟨rfl, rfl⟩
        · cases h
  | patchStatus =>
    simp only [hk] at h; cases h
  | applyExact =>
    simp only [hk] at h
    cases hds : act.unitSpec with
    | none => rw [hds] at h; cases h
    | some _ =>
      rw [hds] at h
      cases hrev : (act.expectedRev == 0) <;>
        simp only [hrev, Bool.false_eq_true, ite_false, ite_true] at h
      · cases hf : findUnit s.units act.object.name with
        | none => rw [hf] at h; cases h
        | some cur =>
          rw [hf] at h
          cases hne : (cur.revision != act.expectedRev) <;>
            simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
          · cases h; exact ⟨rfl, rfl⟩
          · cases h
      · cases h

private theorem applyPlacementAction_meta {s sApp : ClusterState} {act : Action}
    (h : applyPlacementAction s act = some sApp) :
    sApp.faultsStopped = s.faultsStopped ∧ sApp.lastActor = some .placement := by
  unfold applyPlacementAction at h
  cases hf : findUnit s.units act.object.name with
  | none => rw [hf] at h; cases h
  | some cur =>
    rw [hf] at h
    cases hne : (cur.revision != act.expectedRev) <;>
      simp only [hne, Bool.false_eq_true, ite_false, ite_true] at h
    · cases hk : act.kind with
      | apply =>
        simp only [hk] at h
        cases hpl : act.placement with
        | none => rw [hpl] at h; cases h
        | some _ => rw [hpl] at h; cases h; exact ⟨rfl, rfl⟩
      | prune => simp only [hk] at h; cases h; exact ⟨rfl, rfl⟩
      | delete => simp only [hk] at h; cases h
      | deleteOrphan => simp only [hk] at h; cases h
      | updateStatus => simp only [hk] at h; cases h
      | patchStatus => simp only [hk] at h; cases h; exact ⟨rfl, rfl⟩
      | applyExact => simp only [hk] at h; cases h
    · cases h

private theorem wlWriteStep_meta {cfg : ClusterConfig} {s s' : ClusterState}
    (h : wlWriteStep cfg s s') :
    s'.faultsStopped = s.faultsStopped ∧ s'.lastActor = some .workload := by
  obtain ⟨_, wl, act, rest, retries, _, hBody⟩ := h
  cases happ : applyWorkloadAction s act with
  | some sApp =>
    rw [happ] at hBody
    dsimp only at hBody
    subst hBody
    dsimp only
    exact applyWorkloadAction_meta happ
  | none =>
    rw [happ] at hBody
    dsimp only at hBody
    cases hf : findUnit s.units act.object.name with
    | none =>
      rw [hf] at hBody; dsimp only at hBody
      split at hBody <;> (subst hBody; exact ⟨rfl, rfl⟩)
    | some cur =>
      rw [hf] at hBody; dsimp only at hBody
      split at hBody <;> (subst hBody; exact ⟨rfl, rfl⟩)

private theorem plWriteStep_meta {cfg : ClusterConfig} {s s' : ClusterState}
    (h : plWriteStep cfg s s') :
    s'.faultsStopped = s.faultsStopped ∧ s'.lastActor = some .placement := by
  obtain ⟨_, baseU, nodes, act, rest, retries, _, hBody⟩ := h
  cases happ : applyPlacementAction s act with
  | some sApp =>
    rw [happ] at hBody
    dsimp only at hBody
    subst hBody
    dsimp only
    exact applyPlacementAction_meta happ
  | none =>
    rw [happ] at hBody
    dsimp only at hBody
    cases hDel : (act.kind == .patchStatus && (findUnit s.units act.object.name).isNone) <;>
      simp only [hDel, Bool.false_eq_true, ite_false, ite_true] at hBody
    · subst hBody; exact ⟨rfl, rfl⟩
    · subst hBody; exact ⟨rfl, rfl⟩

private theorem commonStep_faultsStopped {cfg : ClusterConfig} {s s' : ClusterState}
    (h : commonStep cfg s s') (hFs : s.faultsStopped = true) :
    s'.faultsStopped = true := by
  rcases h with hStut | hFault
  · rw [hStut]; exact hFs
  · cases hFault with
    | crashWl hF => rw [hFs] at hF; cases hF
    | crashPl hF => rw [hFs] at hF; cases hF
    | rewindCache _ _ hF _ _ => rw [hFs] at hF; cases hF
    | mutateDesired _ _ _ hF _ _ _ => rw [hFs] at hF; cases hF
    | deleteWorkload _ hF _ => rw [hFs] at hF; cases hF
    | recreateWorkload _ _ hF _ _ _ => rw [hFs] at hF; cases hF
    | stopFaults _ => rfl

private theorem wlOwnStep_faultsStopped {cfg : ClusterConfig} {s s' : ClusterState}
    (h : wlOwnStep cfg s s') (hFs : s.faultsStopped = true) :
    s'.faultsStopped = true := by
  rcases h with hR | hSW | hSU | hSt | hRd | hWr | hFail
  · obtain ⟨_, _, hs'⟩ := hR; rw [hs']; exact hFs
  · obtain ⟨_, _, _, _, hs'⟩ := hSW; rw [hs']; exact hFs
  · obtain ⟨_, _, _, _, hs'⟩ := hSU; rw [hs']; exact hFs
  · obtain ⟨_, _, _, hs'⟩ := hSt; rw [hs']; exact hFs
  · rcases hRd with hRU | hVP | hRR
    · obtain ⟨_, _, _, hs'⟩ := hRU; rw [hs']; exact hFs
    · obtain ⟨_, _, _, hs'⟩ := hVP; rw [hs']; exact hFs
    · obtain ⟨_, _, _, _, _, _, hs'⟩ := hRR; rw [hs']; exact hFs
  · rw [(wlWriteStep_meta hWr).1]; exact hFs
  · obtain ⟨hF, _⟩ := hFail; rw [hFs] at hF; cases hF

private theorem plOwnStep_faultsStopped {cfg : ClusterConfig} {s s' : ClusterState}
    (h : plOwnStep cfg s s') (hFs : s.faultsStopped = true) :
    s'.faultsStopped = true := by
  rcases h with hR | hSU | hSN | hSt | hRd | hWr | hFail
  · obtain ⟨_, _, hs'⟩ := hR; rw [hs']; exact hFs
  · obtain ⟨_, _, _, _, hs'⟩ := hSU; rw [hs']; exact hFs
  · obtain ⟨_, _, _, _, hs'⟩ := hSN; rw [hs']; exact hFs
  · obtain ⟨_, _, _, _, _, _, _, hs'⟩ := hSt; rw [hs']; exact hFs
  · rcases hRd with hRN | hRR
    · obtain ⟨_, _, _, hs'⟩ := hRN; rw [hs']; exact hFs
    · obtain ⟨_, _, _, _, _, _, _, hs'⟩ := hRR; rw [hs']; exact hFs
  · rw [(plWriteStep_meta hWr).1]; exact hFs
  · obtain ⟨hF, _⟩ := hFail; rw [hFs] at hF; cases hF

private theorem next_faultsStopped {cfg : ClusterConfig} {s s' : ClusterState}
    (h : Next cfg s s') (hFs : s.faultsStopped = true) :
    s'.faultsStopped = true := by
  rcases h with hCom | hWl | hPl
  · exact commonStep_faultsStopped hCom hFs
  · exact wlOwnStep_faultsStopped hWl hFs
  · exact plOwnStep_faultsStopped hPl hFs

private theorem openWorkloadNext_faultsStopped {cfg : ClusterConfig} {s s' : ClusterState}
    (h : OpenWorkloadNext cfg s s') (hFs : s.faultsStopped = true) :
    s'.faultsStopped = true := by
  rcases h with hCom | hWl | hPeer
  · exact commonStep_faultsStopped hCom hFs
  · exact wlOwnStep_faultsStopped hWl hFs
  · exact hPeer.1.2.2.2.2.2.2.2.2.2 hFs

private theorem openPlacementNext_faultsStopped {cfg : ClusterConfig} {s s' : ClusterState}
    (h : OpenPlacementNext cfg s s') (hFs : s.faultsStopped = true) :
    s'.faultsStopped = true := by
  rcases h with hCom | hPl | hPeer
  · exact commonStep_faultsStopped hCom hFs
  · exact plOwnStep_faultsStopped hPl hFs
  · exact hPeer.1.2.2.2.2.2.2.2.2.2 hFs

private theorem faultsStopped_iff_wf_stopFaults {cfg : ClusterConfig}
    {NextRel : ClusterState → ClusterState → Prop} {tr : Trace ClusterState}
    (hNext : always (liftAction NextRel) tr)
    (hMono : ∀ s s', NextRel s s' → s.faultsStopped = true → s'.faultsStopped = true) :
    eventually (always (liftState (fun s => s.faultsStopped = true))) tr ↔
      weakFairness (stopFaultsStep cfg) tr := by
  constructor
  · intro ⟨k0, hk0⟩
    refine Or.inl fun k => ⟨k0, ?_⟩
    rw [suffix_suffix, liftState_suffix]
    have hFs : (tr (k0 + k)).faultsStopped = true := by
      have h := hk0 k
      rw [suffix_suffix, liftState_suffix] at h
      exact h
    rw [Nat.add_comm k k0]
    intro ⟨_, hF, _⟩
    rw [hFs] at hF
    cases hF
  · intro hWF
    have hLead :
        leadsTo (liftState (fun s => s.faultsStopped = false))
          (liftState (fun s => s.faultsStopped = true)) tr := by
      apply wf1_rule (Next := NextRel) (a := stopFaultsStep cfg) _ _ _ hNext hWF
      · intro s s' _ _
        cases hfs' : s'.faultsStopped
        · exact Or.inl rfl
        · exact Or.inr rfl
      · intro s s' _ hStop _
        rw [hStop.2]
      · intro s hFalse
        exact ⟨{ s with faultsStopped := true, lastActor := some .external, lastRequest := none },
          hFalse, rfl⟩
    cases h0 : (tr 0).faultsStopped with
    | true =>
      exact ⟨0, by
        rw [suffix_zero]
        exact always_of_stable_state hNext hMono h0⟩
    | false =>
      obtain ⟨k, hk⟩ := hLead 0 (by rw [suffix_zero]; exact h0)
      rw [suffix_zero] at hk
      exact ⟨k, always_of_stable_state (always_suffix hNext k) hMono hk⟩

theorem spec_iff_specWF_proof (cfg : ClusterConfig) (tr : Trace ClusterState) :
    Spec cfg tr ↔ SpecWF cfg tr := by
  constructor
  · intro ⟨hInit, hNext, hEv, h1, h2, h3, h4, h5, h6, h7, h8, h9, h10, h11, h12⟩
    exact ⟨hInit, hNext,
      (faultsStopped_iff_wf_stopFaults hNext (fun _ _ => next_faultsStopped)).mp hEv,
      h1, h2, h3, h4, h5, h6, h7, h8, h9, h10, h11, h12⟩
  · intro ⟨hInit, hNext, hWF, h1, h2, h3, h4, h5, h6, h7, h8, h9, h10, h11, h12⟩
    exact ⟨hInit, hNext,
      (faultsStopped_iff_wf_stopFaults hNext (fun _ _ => next_faultsStopped)).mpr hWF,
      h1, h2, h3, h4, h5, h6, h7, h8, h9, h10, h11, h12⟩

theorem open_workload_spec_iff_proof (cfg : ClusterConfig) (tr : Trace ClusterState) :
    OpenWorkloadSpec cfg tr ↔ OpenWorkloadSpecWF cfg tr := by
  constructor
  · intro ⟨hInit, hNext, hEv, h1, h2, h3, h4, h5, h6⟩
    exact ⟨hInit, hNext,
      (faultsStopped_iff_wf_stopFaults hNext (fun _ _ => openWorkloadNext_faultsStopped)).mp hEv,
      h1, h2, h3, h4, h5, h6⟩
  · intro ⟨hInit, hNext, hWF, h1, h2, h3, h4, h5, h6⟩
    exact ⟨hInit, hNext,
      (faultsStopped_iff_wf_stopFaults hNext (fun _ _ => openWorkloadNext_faultsStopped)).mpr hWF,
      h1, h2, h3, h4, h5, h6⟩

theorem open_placement_spec_iff_proof (cfg : ClusterConfig) (tr : Trace ClusterState) :
    OpenPlacementSpec cfg tr ↔ OpenPlacementSpecWF cfg tr := by
  constructor
  · intro ⟨hInit, hNext, hEv, h1, h2, h3, h4, h5, h6⟩
    exact ⟨hInit, hNext,
      (faultsStopped_iff_wf_stopFaults hNext (fun _ _ => openPlacementNext_faultsStopped)).mp hEv,
      h1, h2, h3, h4, h5, h6⟩
  · intro ⟨hInit, hNext, hWF, h1, h2, h3, h4, h5, h6⟩
    exact ⟨hInit, hNext,
      (faultsStopped_iff_wf_stopFaults hNext (fun _ _ => openPlacementNext_faultsStopped)).mpr hWF,
      h1, h2, h3, h4, h5, h6⟩

/-! ### Machine Closure for Closed and Open Cluster Specifications -/

private def specFairActions (cfg : ClusterConfig) : Nat → ClusterState → ClusterState → Prop
  | 0 => stopFaultsStep cfg
  | 1 => wlRestartStep cfg
  | 2 => plRestartStep cfg
  | 3 => wlSyncWlStep cfg
  | 4 => wlSyncUnitsStep cfg
  | 5 => plSyncUnitsStep cfg
  | 6 => plSyncNodesStep cfg
  | 7 => wlStartStep cfg
  | 8 => wlReadStep cfg
  | 9 => wlWriteStep cfg
  | 10 => plStartStep cfg
  | 11 => plReadStep cfg
  | 12 => plWriteStep cfg
  | _ => stutterStep

theorem spec_machine_closed_proof (cfg : ClusterConfig) (n : Nat) (p : Nat → ClusterState)
    (hInit : Init cfg (p 0))
    (hPath : ∀ j, j < n → Next cfg (p j) (p (j + 1))) :
    ∃ tr : Trace ClusterState,
      (∀ j, j ≤ n → tr j = p j) ∧ Spec cfg tr := by
  have hRefl : ∀ s, Next cfg s s := fun _ => Or.inl (Or.inl rfl)
  have hSub : ∀ i, i < 13 → ∀ s s', specFairActions cfg i s s' → Next cfg s s' := by
    intro i hi s s' hAct
    match i with
    | 0 =>
      obtain ⟨hF, hs'⟩ := hAct
      rw [hs']
      exact Or.inl (Or.inr (faultStep.stopFaults s hF))
    | 1 => exact Or.inr (Or.inl (Or.inl hAct))
    | 2 => exact Or.inr (Or.inr (Or.inl hAct))
    | 3 => exact Or.inr (Or.inl (Or.inr (Or.inl hAct)))
    | 4 => exact Or.inr (Or.inl (Or.inr (Or.inr (Or.inl hAct))))
    | 5 => exact Or.inr (Or.inr (Or.inr (Or.inl hAct)))
    | 6 => exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inl hAct))))
    | 7 => exact Or.inr (Or.inl (Or.inr (Or.inr (Or.inr (Or.inl hAct)))))
    | 8 => exact Or.inr (Or.inl (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl hAct))))))
    | 9 => exact Or.inr (Or.inl (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl hAct)))))))
    | 10 => exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl hAct)))))
    | 11 => exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl hAct))))))
    | 12 => exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl hAct)))))))
    | _ + 13 => omega
  obtain ⟨tr, hPref, hInitTr, hNextTr, hWF⟩ :=
    temporal_machine_closure_proof hRefl hSub n p hInit hPath
  have hSpecWF : SpecWF cfg tr :=
    ⟨hInitTr, hNextTr,
      hWF 0 (by omega), hWF 1 (by omega), hWF 2 (by omega),
      hWF 3 (by omega), hWF 4 (by omega), hWF 5 (by omega),
      hWF 6 (by omega), hWF 7 (by omega), hWF 8 (by omega),
      hWF 9 (by omega), hWF 10 (by omega), hWF 11 (by omega),
      hWF 12 (by omega)⟩
  exact ⟨tr, hPref, (spec_iff_specWF_proof cfg tr).mpr hSpecWF⟩

private theorem unitsWorkloadSame_refl : ∀ us : List UnitItem, UnitsWorkloadSame us us
  | [] => .nil
  | _ :: rest => .cons ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ (unitsWorkloadSame_refl rest)

private theorem unitsPlacementSame_refl : ∀ us : List UnitItem, UnitsPlacementSame us us
  | [] => .nil
  | _ :: rest => .cons ⟨rfl, rfl, rfl, rfl⟩ (unitsPlacementSame_refl rest)

private def openWlFairActions (cfg : ClusterConfig) : Nat → ClusterState → ClusterState → Prop
  | 0 => stopFaultsStep cfg
  | 1 => wlRestartStep cfg
  | 2 => wlSyncWlStep cfg
  | 3 => wlSyncUnitsStep cfg
  | 4 => wlStartStep cfg
  | 5 => wlReadStep cfg
  | 6 => wlWriteStep cfg
  | _ => stutterStep

theorem open_workload_spec_machine_closed_proof (cfg : ClusterConfig) (n : Nat)
    (p : Nat → ClusterState)
    (hInit : Init cfg (p 0))
    (hPath : ∀ j, j < n →
      OpenWorkloadNext cfg (p j) (p (j + 1)) ∧ workloadRelyStep cfg (p j) (p (j + 1))) :
    ∃ tr : Trace ClusterState,
      (∀ j, j ≤ n → tr j = p j) ∧
      OpenWorkloadSpec cfg tr ∧
      always (WorkloadRely cfg) tr := by
  let NextAct : ClusterState → ClusterState → Prop :=
    fun s s' => OpenWorkloadNext cfg s s' ∧ workloadRelyStep cfg s s'
  have hRefl : ∀ s, NextAct s s := fun s =>
    ⟨Or.inl (Or.inl rfl), fun _ _ => ⟨rfl, rfl, unitsWorkloadSame_refl s.units⟩⟩
  have hSub : ∀ i, i < 7 → ∀ s s', openWlFairActions cfg i s s' → NextAct s s' := by
    intro i hi s s' hAct
    match i with
    | 0 =>
      obtain ⟨hF, hs'⟩ := hAct
      refine ⟨?_, fun hFs _ => by rw [hFs] at hF; cases hF⟩
      rw [hs']
      exact Or.inl (Or.inr (faultStep.stopFaults s hF))
    | 1 =>
      refine ⟨Or.inr (Or.inl (Or.inl hAct)), fun _ hPl => ?_⟩
      obtain ⟨_, _, hs'⟩ := hAct
      rw [hs'] at hPl; cases hPl
    | 2 =>
      refine ⟨Or.inr (Or.inl (Or.inr (Or.inl hAct))), fun _ hPl => ?_⟩
      obtain ⟨_, _, _, _, hs'⟩ := hAct
      rw [hs'] at hPl; cases hPl
    | 3 =>
      refine ⟨Or.inr (Or.inl (Or.inr (Or.inr (Or.inl hAct)))), fun _ hPl => ?_⟩
      obtain ⟨_, _, _, _, hs'⟩ := hAct
      rw [hs'] at hPl; cases hPl
    | 4 =>
      refine ⟨Or.inr (Or.inl (Or.inr (Or.inr (Or.inr (Or.inl hAct))))), fun _ hPl => ?_⟩
      obtain ⟨_, _, _, hs'⟩ := hAct
      rw [hs'] at hPl; cases hPl
    | 5 =>
      refine ⟨Or.inr (Or.inl (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl hAct)))))), fun _ hPl => ?_⟩
      rcases hAct with hRU | hVP | hRR
      · obtain ⟨_, _, _, hs'⟩ := hRU; rw [hs'] at hPl; cases hPl
      · obtain ⟨_, _, _, hs'⟩ := hVP; rw [hs'] at hPl; cases hPl
      · obtain ⟨_, _, _, _, _, _, hs'⟩ := hRR; rw [hs'] at hPl; cases hPl
    | 6 =>
      refine ⟨Or.inr (Or.inl (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl hAct))))))), fun _ hPl => ?_⟩
      have hWl := (wlWriteStep_meta (cfg := cfg) hAct).2
      rw [hWl] at hPl; cases hPl
    | _ + 7 => omega
  obtain ⟨tr, hPref, hInitTr, hNextBoth, hWF⟩ :=
    temporal_machine_closure_proof hRefl hSub n p hInit hPath
  have hOpenNext : always (liftAction (OpenWorkloadNext cfg)) tr :=
    always_mono (fun _ h => h.1) hNextBoth
  have hRely : always (WorkloadRely cfg) tr :=
    always_mono (fun _ h => h.2) hNextBoth
  have hSpecWF : OpenWorkloadSpecWF cfg tr :=
    ⟨hInitTr, hOpenNext,
      hWF 0 (by omega), hWF 1 (by omega), hWF 2 (by omega),
      hWF 3 (by omega), hWF 4 (by omega), hWF 5 (by omega),
      hWF 6 (by omega)⟩
  exact ⟨tr, hPref, (open_workload_spec_iff_proof cfg tr).mpr hSpecWF, hRely⟩

private def openPlFairActions (cfg : ClusterConfig) : Nat → ClusterState → ClusterState → Prop
  | 0 => stopFaultsStep cfg
  | 1 => plRestartStep cfg
  | 2 => plSyncUnitsStep cfg
  | 3 => plSyncNodesStep cfg
  | 4 => plStartStep cfg
  | 5 => plReadStep cfg
  | 6 => plWriteStep cfg
  | _ => stutterStep

theorem open_placement_spec_machine_closed_proof (cfg : ClusterConfig) (n : Nat)
    (p : Nat → ClusterState)
    (hInit : Init cfg (p 0))
    (hPath : ∀ j, j < n →
      OpenPlacementNext cfg (p j) (p (j + 1)) ∧ placementRelyStep cfg (p j) (p (j + 1))) :
    ∃ tr : Trace ClusterState,
      (∀ j, j ≤ n → tr j = p j) ∧
      OpenPlacementSpec cfg tr ∧
      always (PlacementRely cfg) tr := by
  let NextAct : ClusterState → ClusterState → Prop :=
    fun s s' => OpenPlacementNext cfg s s' ∧ placementRelyStep cfg s s'
  have hRefl : ∀ s, NextAct s s := fun s =>
    ⟨Or.inl (Or.inl rfl), fun _ _ _ _ _ => ⟨rfl, unitsPlacementSame_refl s.units⟩⟩
  have hSub : ∀ i, i < 7 → ∀ s s', openPlFairActions cfg i s s' → NextAct s s' := by
    intro i hi s s' hAct
    match i with
    | 0 =>
      obtain ⟨hF, hs'⟩ := hAct
      refine ⟨?_, fun hFs _ _ _ _ => by rw [hFs] at hF; cases hF⟩
      rw [hs']
      exact Or.inl (Or.inr (faultStep.stopFaults s hF))
    | 1 =>
      refine ⟨Or.inr (Or.inl (Or.inl hAct)), fun _ _ hWl _ _ => ?_⟩
      obtain ⟨_, _, hs'⟩ := hAct
      rw [hs'] at hWl; cases hWl
    | 2 =>
      refine ⟨Or.inr (Or.inl (Or.inr (Or.inl hAct))), fun _ _ hWl _ _ => ?_⟩
      obtain ⟨_, _, _, _, hs'⟩ := hAct
      rw [hs'] at hWl; cases hWl
    | 3 =>
      refine ⟨Or.inr (Or.inl (Or.inr (Or.inr (Or.inl hAct)))), fun _ _ hWl _ _ => ?_⟩
      obtain ⟨_, _, _, _, hs'⟩ := hAct
      rw [hs'] at hWl; cases hWl
    | 4 =>
      refine ⟨Or.inr (Or.inl (Or.inr (Or.inr (Or.inr (Or.inl hAct))))), fun _ _ hWl _ _ => ?_⟩
      obtain ⟨_, _, _, _, _, _, _, hs'⟩ := hAct
      rw [hs'] at hWl; cases hWl
    | 5 =>
      refine ⟨Or.inr (Or.inl (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl hAct)))))), fun _ _ hWl _ _ => ?_⟩
      rcases hAct with hRN | hRR
      · obtain ⟨_, _, _, hs'⟩ := hRN; rw [hs'] at hWl; cases hWl
      · obtain ⟨_, _, _, _, _, _, _, hs'⟩ := hRR; rw [hs'] at hWl; cases hWl
    | 6 =>
      refine ⟨Or.inr (Or.inl (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl hAct))))))), fun _ _ hWl _ _ => ?_⟩
      have hPl := (plWriteStep_meta (cfg := cfg) hAct).2
      rw [hPl] at hWl; cases hWl
    | _ + 7 => omega
  obtain ⟨tr, hPref, hInitTr, hNextBoth, hWF⟩ :=
    temporal_machine_closure_proof hRefl hSub n p hInit hPath
  have hOpenNext : always (liftAction (OpenPlacementNext cfg)) tr :=
    always_mono (fun _ h => h.1) hNextBoth
  have hRely : always (PlacementRely cfg) tr :=
    always_mono (fun _ h => h.2) hNextBoth
  have hSpecWF : OpenPlacementSpecWF cfg tr :=
    ⟨hInitTr, hOpenNext,
      hWF 0 (by omega), hWF 1 (by omega), hWF 2 (by omega),
      hWF 3 (by omega), hWF 4 (by omega), hWF 5 (by omega),
      hWF 6 (by omega)⟩
  exact ⟨tr, hPref, (open_placement_spec_iff_proof cfg tr).mpr hSpecWF, hRely⟩

/-! ### Spec Realizability -/

private theorem digitChar_isDigit (n : Nat) (hn : n < 10) : (Nat.digitChar n).isDigit = true := by
  match n with
  | 0 | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 | 9 => rfl
  | _ + 10 => omega

private theorem toDigitsCore_all_isDigit (fuel n : Nat) (ds : List Char)
    (hds : ∀ c ∈ ds, c.isDigit = true) :
    ∀ c ∈ Nat.toDigitsCore 10 fuel n ds, c.isDigit = true := by
  induction fuel generalizing n ds with
  | zero => exact hds
  | succ f ih =>
    unfold Nat.toDigitsCore
    have hd : (Nat.digitChar (n % 10)).isDigit = true :=
      digitChar_isDigit (n % 10) (Nat.mod_lt n (by decide))
    dsimp only
    split
    · intro c hc
      rcases List.mem_cons.mp hc with rfl | hmem
      · exact hd
      · exact hds c hmem
    · apply ih
      intro c hc
      rcases List.mem_cons.mp hc with rfl | hmem
      · exact hd
      · exact hds c hmem

private theorem nat_toString_all_isDigit (k : Nat) :
    ∀ c ∈ (toString k).toList, c.isDigit = true := by
  have hEq : (toString k).toList = Nat.toDigits 10 k := by
    change (String.ofList (Nat.toDigits 10 k)).toList = Nat.toDigits 10 k
    exact String.toList_ofList
  rw [hEq]
  exact toDigitsCore_all_isDigit (k + 1) k [] (fun _ h => by cases h)

private theorem prefixed_nonDigit_ne_nat (pfx suf : String) (c : Char)
    (hcMem : c ∈ suf.toList) (hcNotDigit : c.isDigit = false) (k : Nat) :
    pfx ++ suf ≠ toString pfx ++ toString k := by
  intro h
  have hList := congrArg String.toList h
  have hPfx : toString pfx = pfx := rfl
  rw [hPfx, String.toList_append, String.toList_append] at hList
  have hSuf : suf.toList = (toString k).toList := List.append_cancel_left hList
  have hDig : c.isDigit = true := nat_toString_all_isDigit k c (hSuf ▸ hcMem)
  rw [hcNotDigit] at hDig
  cases hDig

private theorem defaultTemplate_valid : validUnitTemplate defaultTemplate = true := by decide
private theorem defaultTemplate_keys_valid : validSpecMapKeys defaultTemplate [] = true := by decide

theorem spec_is_realizable_proof (cfg : ClusterConfig) :
    ∃ tr : Trace ClusterState, Spec cfg tr := by
  let s0 := initState cfg
  let tr : Trace ClusterState := fun _ => s0
  have hInit : Init cfg s0 := by
    have hTpl : validUnitTemplate defaultTemplate = true := defaultTemplate_valid
    have hKeys : validSpecMapKeys defaultTemplate [] = true := defaultTemplate_keys_valid
    refine ⟨⟨rfl, rfl, (fun wl hwl => by
        cases hwl
        exact ⟨rfl, (by change "wl-init" ≠ ""; decide), Nat.le_succ 1, Nat.le_refl 2, ⟨Nat.zero_le _, hTpl, hKeys⟩⟩),
      trivial, fun _ hu => by cases hu⟩,
      ⟨(fun _ hm => by cases hm), trivial⟩,
      rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
      (fun wl hwl k _ => by
        cases hwl
        exact prefixed_nonDigit_ne_nat "wl-" "init" 'i' (by decide) rfl k),
      (fun _ hu => by cases hu)⟩
  have hNext : always (liftAction (Next cfg)) tr :=
    fun _ => Or.inl (Or.inl rfl)
  have hFaults : eventually (always (liftState (fun s => s.faultsStopped = true))) tr :=
    ⟨0, fun _ => rfl⟩
  have hDisWF : ∀ a : ClusterState → ClusterState → Prop,
      (¬ enabled a s0) → weakFairness a tr := fun a hDis =>
    Or.inl (fun _ => ⟨0, hDis⟩)
  have hWlRDis : ¬ enabled (wlRestartStep cfg) s0 := by
    intro ⟨_, _, hCr, _⟩; cases hCr
  have hPlRDis : ¬ enabled (plRestartStep cfg) s0 := by
    intro ⟨_, _, hCr, _⟩; cases hCr
  have hWlSWDis : ¬ enabled (wlSyncWlStep cfg) s0 := by
    intro ⟨_, _, _, hlt, hle, _⟩; dsimp only [s0, initState] at hlt hle; omega
  have hWlSUDis : ¬ enabled (wlSyncUnitsStep cfg) s0 := by
    intro ⟨_, _, _, hlt, hle, _⟩; dsimp only [s0, initState] at hlt hle; omega
  have hPlSUDis : ¬ enabled (plSyncUnitsStep cfg) s0 := by
    intro ⟨_, _, _, hlt, hle, _⟩; dsimp only [s0, initState] at hlt hle; omega
  have hPlSNDis : ¬ enabled (plSyncNodesStep cfg) s0 := by
    intro ⟨_, _, _, hlt, hle, _⟩; dsimp only [s0, initState] at hlt hle; omega
  have hWlStDis : ¬ enabled (wlStartStep cfg) s0 := by
    intro ⟨_, _, _, ⟨act, rest, hRec⟩, _⟩
    have hNil : reconcileWorkload (wlCacheSnap s0) = .ok [] := by
      unfold reconcileWorkload wlCacheSnap wlCacheWl wlCacheUnits snapAt
      have hSnap : lookupSnap (currentStoreSnap s0) s0.wlCacheWlRev s0.history = currentStoreSnap s0 := rfl
      have hSnapU : lookupSnap (currentStoreSnap s0) s0.wlCacheUnitsRev s0.history = currentStoreSnap s0 := rfl
      rw [hSnap, hSnapU]
      have hLab : isLabel cfg.tenant = true := cfg.validTenant
      have hSub : isSubdomain cfg.workloadName = true := cfg.validName
      have hTpl : validUnitTemplate defaultTemplate = true := defaultTemplate_valid
      have hNameNe : (cfg.workloadName != cfg.workloadName) = false := by
        simp [bne]
      have hUidNe : ("wl-init" == "") = false := rfl
      simp only [s0, initState, currentStoreSnap, hLab, hSub, hTpl, hNameNe, hUidNe,
        Bool.not_true, Bool.false_eq_true, ite_false]
      have hOwnNil : collectOwnedUnits cfg.workloadName [] = [] := rfl
      rw [hOwnNil]
      rfl
    rw [hNil] at hRec; cases hRec
  have hWlRdDis : ¬ enabled (wlReadStep cfg) s0 := by
    intro ⟨_, hRd⟩
    rcases hRd with ⟨_, _, hPc, _⟩ | ⟨_, _, hPc, _⟩ | ⟨_, _, _, _, _, hPc, _⟩ <;> cases hPc
  have hWlWrDis : ¬ enabled (wlWriteStep cfg) s0 := by
    intro ⟨_, _, _, _, _, _, hPc, _⟩; cases hPc
  have hPlStDis : ¬ enabled (plStartStep cfg) s0 := by
    intro ⟨_, _, _, u, _, _, hMem, _⟩
    have hEmpty : plCacheUnits s0 = [] := rfl
    rw [hEmpty] at hMem; cases hMem
  have hPlRdDis : ¬ enabled (plReadStep cfg) s0 := by
    intro ⟨_, hRd⟩
    rcases hRd with ⟨_, _, hPc, _⟩ | ⟨_, _, _, _, _, _, hPc, _⟩ <;> cases hPc
  have hPlWrDis : ¬ enabled (plWriteStep cfg) s0 := by
    intro ⟨_, _, _, _, _, _, _, hPc, _⟩; cases hPc
  exact ⟨tr, hInit, hNext, hFaults,
    hDisWF _ hWlRDis, hDisWF _ hPlRDis,
    hDisWF _ hWlSWDis, hDisWF _ hWlSUDis, hDisWF _ hPlSUDis, hDisWF _ hPlSNDis,
    hDisWF _ hWlStDis, hDisWF _ hWlRdDis, hDisWF _ hWlWrDis,
    hDisWF _ hPlStDis, hDisWF _ hPlRdDis, hDisWF _ hPlWrDis⟩

/-! ### Subdomain Preservation for `unitName name 0` -/

-- Kernel-defeq mirror of the private subdomain helpers in `Nayutar.Esr` so induction can unfold them.
private def mcIsAsciiPrintable (n : Nat) : Bool :=
  decide (32 ≤ n ∧ n < 128)

private def mcIsLowerAlnum (c : Char) : Bool :=
  let n := c.toNat
  mcIsAsciiPrintable n &&
    (decide (48 ≤ n ∧ n ≤ 57) || decide (97 ≤ n ∧ n ≤ 122))

private def mcIsLabelChar (c : Char) : Bool :=
  mcIsLowerAlnum c || c == '-'

private def mcAllLabelTail : List Char → Bool
  | [] => false
  | [c] => mcIsLowerAlnum c
  | c :: cs => mcIsLabelChar c && mcAllLabelTail cs

private def mcIsLabelChars : List Char → Bool
  | [] => false
  | [c] => mcIsLowerAlnum c
  | c :: cs => mcIsLowerAlnum c && mcAllLabelTail cs

private def mcSplitCharAux (sep : Char) (cur : String) (acc : List String) : List Char → List String
  | [] => (cur :: acc).reverse
  | c :: cs =>
    if c == sep then mcSplitCharAux sep "" (cur :: acc) cs
    else mcSplitCharAux sep (cur.push c) acc cs

private def mcSplitChar (sep : Char) (s : String) : List String :=
  mcSplitCharAux sep "" [] s.toList

private def mcIsSubdomain (s : String) : Bool :=
  let cs := s.toList
  decide (1 ≤ cs.length ∧ cs.length ≤ 253) &&
    (mcSplitChar '.' s).all (fun e => mcIsLabelChars e.toList)

set_option smartUnfolding false in
private theorem isSubdomain_eq_mc (s : String) : isSubdomain s = mcIsSubdomain s := rfl

private theorem mcAllLabelTail_append_dash_zero :
    ∀ (cs : List Char), mcAllLabelTail cs = true →
      mcAllLabelTail (cs ++ ['-', '0']) = true
  | [], h => by cases h
  | [c], h => by
    simp only [mcAllLabelTail] at h
    have hLc : mcIsLabelChar c = true := by simp only [mcIsLabelChar, h, Bool.true_or]
    have hDash : mcIsLabelChar '-' = true := rfl
    have hZero : mcIsLowerAlnum '0' = true := rfl
    simp only [List.cons_append, List.nil_append, mcAllLabelTail, hLc, hDash, hZero, Bool.and_self]
  | c :: d :: rest, h => by
    simp only [mcAllLabelTail, Bool.and_eq_true] at h
    have ih := mcAllLabelTail_append_dash_zero (d :: rest) h.2
    simp only [List.cons_append] at ih ⊢
    simp only [mcAllLabelTail, h.1, ih, Bool.and_self]

private theorem mcIsLabelChars_append_dash_zero :
    ∀ (cs : List Char), mcIsLabelChars cs = true →
      mcIsLabelChars (cs ++ ['-', '0']) = true
  | [], h => by cases h
  | [c], h => by
    simp only [mcIsLabelChars] at h
    have hDash : mcIsLabelChar '-' = true := rfl
    have hZero : mcIsLowerAlnum '0' = true := rfl
    simp only [List.cons_append, List.nil_append, mcIsLabelChars, mcAllLabelTail, h, hDash, hZero, Bool.and_self]
  | c :: d :: rest, h => by
    simp only [mcIsLabelChars, Bool.and_eq_true] at h
    have hTail := mcAllLabelTail_append_dash_zero (d :: rest) h.2
    simp only [List.cons_append] at hTail ⊢
    simp only [mcIsLabelChars, h.1, hTail, Bool.and_self]

private theorem mcSplitCharAux_append_dash_zero (cur : String) (acc : List String) (cs : List Char)
    (h : (mcSplitCharAux '.' cur acc cs).all (fun e => mcIsLabelChars e.toList) = true) :
    (mcSplitCharAux '.' cur acc (cs ++ ['-', '0'])).all (fun e => mcIsLabelChars e.toList) = true := by
  induction cs generalizing cur acc with
  | nil =>
    have h1 : ('-' == '.') = false := rfl
    have h2 : ('0' == '.') = false := rfl
    simp only [List.nil_append, mcSplitCharAux, h1, h2, Bool.false_eq_true, ite_false] at h ⊢
    simp only [List.all_eq_true] at h ⊢
    intro e he
    rw [List.mem_reverse] at he
    rcases List.mem_cons.mp he with rfl | hmem
    · have hCur : mcIsLabelChars cur.toList = true :=
        h cur (List.mem_reverse.mpr List.mem_cons_self)
      have hEq : ((cur.push '-').push '0').toList = cur.toList ++ ['-', '0'] := by
        simp only [String.toList_push, List.append_assoc, List.cons_append, List.nil_append]
      rw [hEq]
      exact mcIsLabelChars_append_dash_zero cur.toList hCur
    · exact h e (List.mem_reverse.mpr (List.mem_cons_of_mem cur hmem))
  | cons c rest ih =>
    simp only [List.cons_append, mcSplitCharAux] at h ⊢
    cases hc : (c == '.') <;> simp only [hc, Bool.false_eq_true, ite_false, ite_true] at h ⊢
    · exact ih (cur.push c) acc h
    · exact ih "" (cur :: acc) h

private theorem unitName_zero_toList (name : String) :
    (unitName name 0).toList = name.toList ++ ['-', '0'] := by
  unfold unitName
  have hstr : toString name = name := rfl
  have hdash : toString "-" = "-" := rfl
  have h0 : toString (0 : Nat) = "0" := rfl
  have h1 : ("-".toList : List Char) = ['-'] := rfl
  have h2 : ("0".toList : List Char) = ['0'] := rfl
  simp only [hstr, hdash, h0, String.toList_append, h1, h2,
    List.append_assoc, List.cons_append, List.nil_append]

private theorem unitName_zero_isSubdomain {name : String}
    (hSub : isSubdomain name = true)
    (hLen : name.toList.length ≤ maxWorkloadNameLen) :
    isSubdomain (unitName name 0) = true := by
  rw [isSubdomain_eq_mc] at hSub ⊢
  unfold mcIsSubdomain mcSplitChar at hSub ⊢
  rw [Bool.and_eq_true] at hSub ⊢
  have hToList : (unitName name 0).toList = name.toList ++ ['-', '0'] :=
    unitName_zero_toList name
  have hLen' : (unitName name 0).toList.length = name.toList.length + 2 := by
    rw [hToList, List.length_append]
    rfl
  constructor
  · have hBounds : 1 ≤ name.toList.length ∧ name.toList.length ≤ 253 :=
      of_decide_eq_true hSub.1
    exact decide_eq_true (by unfold maxWorkloadNameLen at hLen; omega)
  · rw [hToList]
    exact mcSplitCharAux_append_dash_zero "" [] name.toList hSub.2

/-! ### Explicit 16-Step Cross-Controller Stale-Cache CAS-Retry Witness -/

private def wNode : NodeCandidate :=
  { name := "node-a", state := .ready, evictable := false, cordoned := false }

private def wNodes : List NodeCandidate := [wNode]

private def wOldTemplate : UnitTemplate :=
  { defaultTemplate with
    containers := [("main", { defaultContainerSpec with image := "registry.local/app:v0" })] }

private theorem wOldTemplate_valid : validUnitTemplate wOldTemplate = true := by decide
private theorem wOldTemplate_keys_valid : validSpecMapKeys wOldTemplate [] = true := by decide

private def wDesiredSpec : WorkloadSpec :=
  { replicas := 1, template := defaultTemplate, refs := [] }

private def wDesired (cfg : ClusterConfig) : DesiredWorkload :=
  { name := cfg.workloadName, uid := "wl-w", generation := 1, spec := wDesiredSpec }

private def wUName (cfg : ClusterConfig) : String :=
  unitName cfg.workloadName 0

private def wOwner (cfg : ClusterConfig) : List String :=
  [qualifiedWorkload, cfg.workloadName]

private def wUObj (cfg : ClusterConfig) : ObjRef :=
  { group := groupWork, kind := kindUnit, name := wUName cfg }

private def wWlObj (cfg : ClusterConfig) : ObjRef :=
  { group := groupWork, kind := kindWorkload, name := cfg.workloadName }

private def wDesUnitSpec (cfg : ClusterConfig) : UnitSpec :=
  { unitSpecFromTemplate (wOwner cfg) defaultTemplate [] none with ownerUid := "wl-w" }

private def wLeafPaths (cfg : ClusterConfig) : List (List String) :=
  desiredUnitLeafPaths (wDesUnitSpec cfg)

private def wPlacement : Placement :=
  { node := "node-a", epoch := 1 }

private def wCondSched : Condition :=
  { state := "true", reason := "Placed" }

private def wCondEvict : Condition :=
  { state := "false", reason := "Healthy" }

private def wPlStatusOps : List (String × Condition) :=
  [("Scheduled", wCondSched), ("Evicted", wCondEvict)]

private def wStatusReconciling : WorkloadStatus := {
  observedGeneration := 1
  desiredUnits := 1
  currentUnits := 1
  readyUnits := 0
  conditions := [
    ("Ready", { state := "false", reason := "Reconciling" }),
    ("Progressing", { state := "true", reason := "Reconciling" })
  ]
}

private def wWl2 (cfg : ClusterConfig) : WorkloadItem := {
  name := cfg.workloadName
  uid := "wl-w"
  generation := 1
  revision := 2
  spec := wDesiredSpec
  status := settledEmptyWorkloadStatus 1
  hasStatus := false
}

private def wWl5 (cfg : ClusterConfig) : WorkloadItem :=
  { wWl2 cfg with revision := 5, status := wStatusReconciling, hasStatus := true }

private def wU2 (cfg : ClusterConfig) : UnitItem := {
  name := wUName cfg
  uid := "unit-w"
  generation := 1
  revision := 2
  spec := { unitSpecFromTemplate (wOwner cfg) wOldTemplate [] none with ownerUid := "wl-w" }
  status := { phase := .pending, conditions := [] }
  hasStatus := false
}

private def wU3 (cfg : ClusterConfig) : UnitItem :=
  { wU2 cfg with revision := 3, spec := { (wU2 cfg).spec with placement := some wPlacement } }

private def wU4 (cfg : ClusterConfig) : UnitItem :=
  { wU3 cfg with
    generation := 2
    revision := 4
    spec := { unitSpecFromTemplate (wOwner cfg) defaultTemplate [] (some wPlacement) with ownerUid := "wl-w" }
  }

private def wU6 (cfg : ClusterConfig) : UnitItem :=
  { wU4 cfg with
    revision := 6
    status := { phase := .pending, conditions := wPlStatusOps }
    hasStatus := true
  }

private def wSnap2 (cfg : ClusterConfig) : StoreSnap :=
  { workload := some (wWl2 cfg), units := [wU2 cfg], nodes := wNodes }

private def wSnap3 (cfg : ClusterConfig) : StoreSnap :=
  { workload := some (wWl2 cfg), units := [wU3 cfg], nodes := wNodes }

private def wSnap4 (cfg : ClusterConfig) : StoreSnap :=
  { workload := some (wWl2 cfg), units := [wU4 cfg], nodes := wNodes }

private def wSnap5 (cfg : ClusterConfig) : StoreSnap :=
  { workload := some (wWl5 cfg), units := [wU4 cfg], nodes := wNodes }

private def wSnap6 (cfg : ClusterConfig) : StoreSnap :=
  { workload := some (wWl5 cfg), units := [wU6 cfg], nodes := wNodes }

private def wHist2 (cfg : ClusterConfig) : List (Nat × StoreSnap) :=
  [(2, wSnap2 cfg)]

private def wHist3 (cfg : ClusterConfig) : List (Nat × StoreSnap) :=
  wHist2 cfg ++ [(3, wSnap3 cfg)]

private def wHist4 (cfg : ClusterConfig) : List (Nat × StoreSnap) :=
  wHist3 cfg ++ [(4, wSnap4 cfg)]

private def wHist5 (cfg : ClusterConfig) : List (Nat × StoreSnap) :=
  wHist4 cfg ++ [(5, wSnap5 cfg)]

private def wHist6 (cfg : ClusterConfig) : List (Nat × StoreSnap) :=
  wHist5 cfg ++ [(6, wSnap6 cfg)]

private def wActPlApplyAt2 (cfg : ClusterConfig) : Action := {
  kind := .apply
  tenant := cfg.tenant
  object := wUObj cfg
  expectedRev := 2
  specLeafPaths := [["spec", "placement", "node"], ["spec", "placement", "epoch"]]
  unitSpec := none
  placement := some wPlacement
  workloadStatus := none
  statusOps := []
}

private def wActPlPatch (cfg : ClusterConfig) (expRev : Nat) : Action := {
  kind := .patchStatus
  tenant := cfg.tenant
  object := wUObj cfg
  expectedRev := expRev
  specLeafPaths := []
  unitSpec := none
  placement := none
  workloadStatus := none
  statusOps := wPlStatusOps
}

private def wActWlApply (cfg : ClusterConfig) (expRev : Nat) : Action := {
  kind := .applyExact
  tenant := cfg.tenant
  object := wUObj cfg
  expectedRev := expRev
  specLeafPaths := wLeafPaths cfg
  unitSpec := some (wDesUnitSpec cfg)
  placement := none
  workloadStatus := none
  statusOps := []
}

private def wActWlStatusAt2 (cfg : ClusterConfig) : Action := {
  kind := .updateStatus
  tenant := cfg.tenant
  object := wWlObj cfg
  expectedRev := 2
  specLeafPaths := []
  unitSpec := none
  placement := none
  workloadStatus := some wStatusReconciling
  statusOps := []
}

private def wS0 (cfg : ClusterConfig) : ClusterState := {
  tenant := cfg.tenant
  workloadName := cfg.workloadName
  rev := 2
  workload := some (wWl2 cfg)
  units := [wU2 cfg]
  nodes := wNodes
  history := wHist2 cfg
  wlCacheWlRev := 2
  wlCacheUnitsRev := 2
  plCacheUnitsRev := 2
  plCacheNodesRev := 2
  wlPc := .idle
  plPc := .idle
  wlCrashed := false
  plCrashed := false
  wlRocRetries := 0
  plRocRetries := 0
  faultsStopped := true
  envBudget := 0
  lastActor := none
  lastRequest := none
}

private def wS1 (cfg : ClusterConfig) : ClusterState :=
  { wS0 cfg with plPc := .readingNodes (wU2 cfg), lastActor := none, lastRequest := none }

private def wS2 (cfg : ClusterConfig) : ClusterState :=
  { wS1 cfg with
    plPc := .exec (wU2 cfg) wNodes (wActPlApplyAt2 cfg) [wActPlPatch cfg 2] 0 false
    lastActor := none
    lastRequest := none
  }

private def wS3 (cfg : ClusterConfig) : ClusterState :=
  { wS2 cfg with
    rev := 3
    units := [wU3 cfg]
    history := wHist3 cfg
    plPc := .exec (wU3 cfg) wNodes (wActPlPatch cfg 3) [] 0 false
    lastActor := some .placement
    lastRequest := some (wActPlApplyAt2 cfg).toRequest
  }

private def wS4 (cfg : ClusterConfig) : ClusterState :=
  { wS3 cfg with wlPc := .readingUnits (some (wWl2 cfg)), lastActor := none, lastRequest := none }

private def wS5 (cfg : ClusterConfig) : ClusterState :=
  { wS4 cfg with
    wlPc := .exec (some (wWl2 cfg)) (wActWlApply cfg 2) [wActWlStatusAt2 cfg] 0 false
    lastActor := none
    lastRequest := none
  }

private def wS6 (cfg : ClusterConfig) : ClusterState :=
  { wS5 cfg with
    wlPc := .exec (some (wWl2 cfg)) (wActWlApply cfg 2) [wActWlStatusAt2 cfg] 1 true
    wlRocRetries := 1
    lastActor := some .workload
    lastRequest := some (wActWlApply cfg 2).toRequest
  }

private def wS7 (cfg : ClusterConfig) : ClusterState :=
  { wS6 cfg with
    wlPc := .exec (some (wWl2 cfg)) (wActWlApply cfg 3) [wActWlStatusAt2 cfg] 1 false
    lastActor := none
    lastRequest := none
  }

private def wS8 (cfg : ClusterConfig) : ClusterState :=
  { wS7 cfg with
    rev := 4
    units := [wU4 cfg]
    history := wHist4 cfg
    wlPc := .exec (some (wWl2 cfg)) (wActWlStatusAt2 cfg) [] 0 false
    lastActor := some .workload
    lastRequest := some (wActWlApply cfg 3).toRequest
  }

private def wS9 (cfg : ClusterConfig) : ClusterState :=
  { wS8 cfg with
    rev := 5
    workload := some (wWl5 cfg)
    history := wHist5 cfg
    wlPc := .idle
    lastActor := some .workload
    lastRequest := some (wActWlStatusAt2 cfg).toRequest
  }

private def wS10 (cfg : ClusterConfig) : ClusterState :=
  { wS9 cfg with
    plPc := .exec (wU3 cfg) wNodes (wActPlPatch cfg 3) [] 1 true
    plRocRetries := 1
    lastActor := some .placement
    lastRequest := some (wActPlPatch cfg 3).toRequest
  }

private def wS11 (cfg : ClusterConfig) : ClusterState :=
  { wS10 cfg with
    plPc := .exec (wU4 cfg) wNodes (wActPlPatch cfg 4) [] 1 false
    lastActor := none
    lastRequest := none
  }

private def wS12 (cfg : ClusterConfig) : ClusterState :=
  { wS11 cfg with
    rev := 6
    units := [wU6 cfg]
    history := wHist6 cfg
    plPc := .idle
    lastActor := some .placement
    lastRequest := some (wActPlPatch cfg 4).toRequest
  }

private def wS13 (cfg : ClusterConfig) : ClusterState :=
  { wS12 cfg with wlCacheWlRev := 6, lastActor := none, lastRequest := none }

private def wS14 (cfg : ClusterConfig) : ClusterState :=
  { wS13 cfg with wlCacheUnitsRev := 6, lastActor := none, lastRequest := none }

private def wS15 (cfg : ClusterConfig) : ClusterState :=
  { wS14 cfg with plCacheUnitsRev := 6, lastActor := none, lastRequest := none }

private def wS16 (cfg : ClusterConfig) : ClusterState :=
  { wS15 cfg with plCacheNodesRev := 6, lastActor := none, lastRequest := none }

private def wTrace (cfg : ClusterConfig) : Trace ClusterState
  | 0 => wS0 cfg
  | 1 => wS1 cfg
  | 2 => wS2 cfg
  | 3 => wS3 cfg
  | 4 => wS4 cfg
  | 5 => wS5 cfg
  | 6 => wS6 cfg
  | 7 => wS7 cfg
  | 8 => wS8 cfg
  | 9 => wS9 cfg
  | 10 => wS10 cfg
  | 11 => wS11 cfg
  | 12 => wS12 cfg
  | 13 => wS13 cfg
  | 14 => wS14 cfg
  | 15 => wS15 cfg
  | _ => wS16 cfg

private theorem wTrace_ge_16 (cfg : ClusterConfig) (m : Nat) (hm : 16 ≤ m) :
    wTrace cfg m = wS16 cfg := by
  match m with
  | 0 | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 | 9 | 10 | 11 | 12 | 13 | 14 | 15 => omega
  | _ + 16 => rfl

private theorem wFindUnit_singleton (u : UnitItem) : findUnit [u] u.name = some u := by
  unfold findUnit
  rw [beq_self_eq_true]
  rfl

private theorem wUpdateUnit_singleton (u : UnitItem) (f : UnitItem → UnitItem) :
    updateUnitByName u.name f [u] = [f u] := by
  unfold updateUnitByName
  rw [beq_self_eq_true]
  rfl

private theorem wCollectOwned_singleton (cfg : ClusterConfig) (u : UnitItem)
    (hOwn : u.spec.owner = wOwner cfg) :
    collectOwnedUnits cfg.workloadName [u] = [u] := by
  unfold collectOwnedUnits
  simp only [List.foldl, hOwn, wOwner, beq_self_eq_true, ite_true,
    putUnitByName, sortUnitsByName, insertUnitSorted]

private theorem wUName_isSubdomain (cfg : ClusterConfig) : isSubdomain (wUName cfg) = true :=
  unitName_zero_isSubdomain cfg.validName cfg.validNameLen

private theorem wUnitOwned_old_false (cfg : ClusterConfig) :
    unitOwnedSpecMatches (wDesUnitSpec cfg) (wU2 cfg).spec = false := by
  unfold unitOwnedSpecMatches
  have hTpl : templateEquivalent defaultTemplate wOldTemplate = false := by decide
  simp only [wDesUnitSpec, wU2, unitSpecFromTemplate, UnitSpec.unitTemplate, hTpl, Bool.and_false]

private theorem wUnitOwned_u3_false (cfg : ClusterConfig) :
    unitOwnedSpecMatches (wDesUnitSpec cfg) (wU3 cfg).spec = false := by
  unfold unitOwnedSpecMatches
  have hTpl : templateEquivalent defaultTemplate wOldTemplate = false := by decide
  simp only [wDesUnitSpec, wU3, wU2, unitSpecFromTemplate, UnitSpec.unitTemplate, hTpl, Bool.and_false]

private theorem wUnitOwned_u6_true (cfg : ClusterConfig) :
    unitOwnedSpecMatches (wDesUnitSpec cfg) (wU6 cfg).spec = true := by
  unfold unitOwnedSpecMatches
  have hOwn : (wOwner cfg == wOwner cfg) = true := beq_self_eq_true _
  have hUid : ("wl-w" == "wl-w") = true := rfl
  have hRef : refMapEqual [] [] = true := rfl
  have hTpl : templateEquivalent defaultTemplate defaultTemplate = true := by decide
  simp only [wDesUnitSpec, wU6, wU4, wU3, wU2, unitSpecFromTemplate, UnitSpec.unitTemplate,
    hOwn, hUid, hRef, hTpl, Bool.and_self]

private theorem wWlUnitAction_u6 (cfg : ClusterConfig) :
    wlUnitAction cfg.tenant (wWl5 cfg).name (wDesUnitSpec cfg) (wLeafPaths cfg) [wU6 cfg] [] 0 = none := by
  have hFind : findUnit [wU6 cfg] (unitName (wWl5 cfg).name 0) = some (wU6 cfg) :=
    wFindUnit_singleton (wU6 cfg)
  have hNil : findUnit [] (unitName (wWl5 cfg).name 0) = none := rfl
  have hMat := wUnitOwned_u6_true cfg
  simp only [wlUnitAction, hNil, Option.isSome, Bool.false_eq_true, ite_false, hFind, hMat, Bool.not_true]

private theorem wWlUnitAction_u2 (cfg : ClusterConfig) :
    wlUnitAction cfg.tenant (wWl2 cfg).name (wDesUnitSpec cfg) (wLeafPaths cfg) [wU2 cfg] [] 0 =
      some (wActWlApply cfg 2) := by
  have hFind : findUnit [wU2 cfg] (unitName (wWl2 cfg).name 0) = some (wU2 cfg) :=
    wFindUnit_singleton (wU2 cfg)
  have hNil : findUnit [] (unitName (wWl2 cfg).name 0) = none := rfl
  have hMat := wUnitOwned_old_false cfg
  simp only [wlUnitAction, hNil, Option.isSome, Bool.false_eq_true, ite_false, hFind, hMat, Bool.not_false, ite_true]
  rfl

private theorem wWl5_uActs_nil (cfg : ClusterConfig) :
    wlUnitActs cfg.tenant (wWl5 cfg) [wU6 cfg] [] = [] := by
  have hR1 : List.range (wWl5 cfg).spec.replicas = [0] := rfl
  have hAct : wlUnitAction cfg.tenant (wWl5 cfg).name (wlDesiredUnitSpec (wWl5 cfg))
      (desiredUnitLeafPaths (wlDesiredUnitSpec (wWl5 cfg)))
      [wU6 cfg] [] 0 = none := wWlUnitAction_u6 cfg
  simp only [wlUnitActs, hR1, List.filterMap, hAct]

private theorem wWl5_dActs_nil (cfg : ClusterConfig) :
    wlDeleteActs cfg.tenant (wWl5 cfg) [wU6 cfg] = [] := by
  unfold wlDeleteActs
  have hR1 : List.range (wWl5 cfg).spec.replicas = [0] := rfl
  rw [hR1]
  have hEq : (unitName (wWl5 cfg).name 0 == (wU6 cfg).name) = true := beq_self_eq_true _
  simp only [List.map, List.filterMap, List.any, hEq, Bool.or_false, ite_true]

private theorem wWl5_sActs_nil (cfg : ClusterConfig) :
    wlStatusActs cfg.tenant (wWl5 cfg) [wU6 cfg] false = [] := by
  unfold wlStatusActs
  have hHas : (wWl5 cfg).hasStatus = true := rfl
  have hReady : wlReadyCount (wWl5 cfg) [wU6 cfg] = 0 := by
    have hR1 : List.range (wWl5 cfg).spec.replicas = [0] := rfl
    have hFind : findUnit [wU6 cfg] (unitName (wWl5 cfg).name 0) = some (wU6 cfg) :=
      wFindUnit_singleton (wU6 cfg)
    have hMat : unitOwnedSpecMatches (wlDesiredUnitSpec (wWl5 cfg)) (wU6 cfg).spec = true :=
      wUnitOwned_u6_true cfg
    have hPh : ((wU6 cfg).status.phase == UnitPhase.running) = false := rfl
    simp only [wlReadyCount, hR1, List.filter, hFind, hMat, hPh, Bool.and_false, List.length_nil]
  have hDes : wlDesiredStatus (wWl5 cfg) [wU6 cfg] false = wStatusReconciling := by
    unfold wlDesiredStatus
    rw [hReady]
    rfl
  have hStMatch : workloadStatusMatches wStatusReconciling (wWl5 cfg).status = true := rfl
  simp only [hHas, hDes, hStMatch, Bool.not_true, Bool.or_self, Bool.false_eq_true, ite_false]

private theorem wReconcileWorkload_old (cfg : ClusterConfig) :
    reconcileWorkload { tenant := cfg.tenant, workloadName := cfg.workloadName, workload := some (wWl2 cfg), units := [wU2 cfg] } =
      .ok [wActWlApply cfg 2, wActWlStatusAt2 cfg] := by
  unfold reconcileWorkload
  have hLab : isLabel cfg.tenant = true := cfg.validTenant
  have hSub : isSubdomain cfg.workloadName = true := cfg.validName
  have hNameNe : ((wWl2 cfg).name != cfg.workloadName) = false := by
    simp [wWl2, bne]
  have hUidE : ((wWl2 cfg).uid == "") = false := rfl
  have hTpl : validUnitTemplate (wWl2 cfg).spec.template = true := defaultTemplate_valid
  simp only [hLab, hSub, hNameNe, hUidE, hTpl, Bool.not_true, Bool.false_eq_true, ite_false]
  have hOwn : collectOwnedUnits cfg.workloadName [wU2 cfg] = [wU2 cfg] :=
    wCollectOwned_singleton cfg (wU2 cfg) rfl
  rw [hOwn]
  have hFiltCur : [wU2 cfg].filter (fun u => u.spec.ownerUid == (wWl2 cfg).uid) = [wU2 cfg] := rfl
  have hFiltStale : [wU2 cfg].filter (fun u => u.spec.ownerUid != (wWl2 cfg).uid) = [] := rfl
  rw [hFiltCur, hFiltStale]
  have hUActs : wlUnitActs cfg.tenant (wWl2 cfg) [wU2 cfg] [] = [wActWlApply cfg 2] := by
    have hR1 : List.range (wWl2 cfg).spec.replicas = [0] := rfl
    have hAct : wlUnitAction cfg.tenant (wWl2 cfg).name (wlDesiredUnitSpec (wWl2 cfg))
        (desiredUnitLeafPaths (wlDesiredUnitSpec (wWl2 cfg)))
        [wU2 cfg] [] 0 = some (wActWlApply cfg 2) := wWlUnitAction_u2 cfg
    simp only [wlUnitActs, hR1, List.filterMap, hAct]
  have hDActs : wlDeleteActs cfg.tenant (wWl2 cfg) [wU2 cfg] = [] := by
    unfold wlDeleteActs
    have hR1 : List.range (wWl2 cfg).spec.replicas = [0] := rfl
    rw [hR1]
    have hEq : (unitName (wWl2 cfg).name 0 == (wU2 cfg).name) = true := beq_self_eq_true _
    simp only [List.map, List.filterMap, List.any, hEq, Bool.or_false, ite_true]
  have hOActs : wlOrphanDeleteActs cfg.tenant [] = [] := rfl
  have hSActs : wlStatusActs cfg.tenant (wWl2 cfg) [wU2 cfg] true = [wActWlStatusAt2 cfg] := by
    unfold wlStatusActs
    have hHas : (wWl2 cfg).hasStatus = false := rfl
    have hReady : wlReadyCount (wWl2 cfg) [wU2 cfg] = 0 := by
      have hR1 : List.range (wWl2 cfg).spec.replicas = [0] := rfl
      have hFind : findUnit [wU2 cfg] (unitName (wWl2 cfg).name 0) = some (wU2 cfg) :=
        wFindUnit_singleton (wU2 cfg)
      have hMat : unitOwnedSpecMatches (wlDesiredUnitSpec (wWl2 cfg)) (wU2 cfg).spec = false :=
        wUnitOwned_old_false cfg
      simp only [wlReadyCount, hR1, List.filter, hFind, hMat, Bool.false_and, List.length_nil]
    have hDes : wlDesiredStatus (wWl2 cfg) [wU2 cfg] true = wStatusReconciling := by
      unfold wlDesiredStatus
      rw [hReady]
      rfl
    simp only [hHas, hDes, Bool.not_false, Bool.true_or, ite_true]
    rfl
  rw [hUActs, hDActs, hOActs]
  simp only [List.isEmpty, Bool.not_false, Bool.not_true, Bool.true_or, hSActs, List.append_nil]
  rfl

private theorem wReconcileWorkload_done (cfg : ClusterConfig) :
    reconcileWorkload { tenant := cfg.tenant, workloadName := cfg.workloadName, workload := some (wWl5 cfg), units := [wU6 cfg] } =
      .ok [] := by
  unfold reconcileWorkload
  have hLab : isLabel cfg.tenant = true := cfg.validTenant
  have hSub : isSubdomain cfg.workloadName = true := cfg.validName
  have hNameNe : ((wWl5 cfg).name != cfg.workloadName) = false := by
    simp [wWl5, wWl2, bne]
  have hUidE : ((wWl5 cfg).uid == "") = false := rfl
  have hTpl : validUnitTemplate (wWl5 cfg).spec.template = true := defaultTemplate_valid
  simp only [hLab, hSub, hNameNe, hUidE, hTpl, Bool.not_true, Bool.false_eq_true, ite_false]
  have hOwn : collectOwnedUnits cfg.workloadName [wU6 cfg] = [wU6 cfg] :=
    wCollectOwned_singleton cfg (wU6 cfg) rfl
  rw [hOwn]
  have hFiltCur : [wU6 cfg].filter (fun u => u.spec.ownerUid == (wWl5 cfg).uid) = [wU6 cfg] := rfl
  have hFiltStale : [wU6 cfg].filter (fun u => u.spec.ownerUid != (wWl5 cfg).uid) = [] := rfl
  rw [hFiltCur, hFiltStale, wWl5_uActs_nil cfg, wWl5_dActs_nil cfg]
  simp only [wlOrphanDeleteActs, List.map, List.isEmpty, Bool.not_true, Bool.or_self, wWl5_sActs_nil cfg, List.nil_append]

private theorem wReconcilePlacement_u2 (cfg : ClusterConfig) :
    reconcilePlacement { tenant := cfg.tenant, unit := wU2 cfg, nodes := wNodes } =
      .ok [wActPlApplyAt2 cfg, wActPlPatch cfg 2] := by
  unfold reconcilePlacement
  have hLab : isLabel cfg.tenant = true := cfg.validTenant
  have hSub : isSubdomain (wU2 cfg).name = true := wUName_isSubdomain cfg
  simp only [hLab, hSub, Bool.not_true, Bool.false_eq_true, ite_false]
  rfl

private theorem wReconcilePlacement_u3 (cfg : ClusterConfig) :
    reconcilePlacement { tenant := cfg.tenant, unit := wU3 cfg, nodes := wNodes } =
      .ok [wActPlPatch cfg 3] := by
  unfold reconcilePlacement
  have hLab : isLabel cfg.tenant = true := cfg.validTenant
  have hSub : isSubdomain (wU3 cfg).name = true := wUName_isSubdomain cfg
  simp only [hLab, hSub, Bool.not_true, Bool.false_eq_true, ite_false]
  rfl

private theorem wReconcilePlacement_u4 (cfg : ClusterConfig) :
    reconcilePlacement { tenant := cfg.tenant, unit := wU4 cfg, nodes := wNodes } =
      .ok [wActPlPatch cfg 4] := by
  unfold reconcilePlacement
  have hLab : isLabel cfg.tenant = true := cfg.validTenant
  have hSub : isSubdomain (wU4 cfg).name = true := wUName_isSubdomain cfg
  simp only [hLab, hSub, Bool.not_true, Bool.false_eq_true, ite_false]
  rfl

private theorem wReconcilePlacement_u6 (cfg : ClusterConfig) :
    reconcilePlacement { tenant := cfg.tenant, unit := wU6 cfg, nodes := wNodes } =
      .ok [] := by
  unfold reconcilePlacement
  have hLab : isLabel cfg.tenant = true := cfg.validTenant
  have hSub : isSubdomain (wU6 cfg).name = true := wUName_isSubdomain cfg
  simp only [hLab, hSub, Bool.not_true, Bool.false_eq_true, ite_false]
  rfl

private theorem wStep_0_1 (cfg : ClusterConfig) : plStartStep cfg (wS0 cfg) (wS1 cfg) :=
  ⟨rfl, rfl, wU2 cfg, wActPlApplyAt2 cfg, [wActPlPatch cfg 2],
    List.mem_cons_self, wReconcilePlacement_u2 cfg, rfl⟩

private theorem wStep_1_2 (cfg : ClusterConfig) : plReadNodesStep cfg (wS1 cfg) (wS2 cfg) := by
  refine ⟨rfl, wU2 cfg, rfl, ?_⟩
  change wS2 cfg = { wS1 cfg with
    plPc := match reconcilePlacement { tenant := cfg.tenant, unit := wU2 cfg, nodes := wNodes } with
      | .ok (a :: rest) => .exec (wU2 cfg) wNodes a rest 0 false
      | _ => .idle
    lastActor := none
    lastRequest := none }
  rw [wReconcilePlacement_u2 cfg]
  rfl

private theorem wStep_2_3 (cfg : ClusterConfig) : plWriteStep cfg (wS2 cfg) (wS3 cfg) := by
  refine ⟨rfl, wU2 cfg, wNodes, wActPlApplyAt2 cfg, [wActPlPatch cfg 2], 0, rfl, ?_⟩
  have hApp : applyPlacementAction (wS2 cfg) (wActPlApplyAt2 cfg) =
      some (commitStore (wS2 cfg) (some (wWl2 cfg)) [wU3 cfg] wNodes
        (some .placement) (some (wActPlApplyAt2 cfg).toRequest)) := by
    unfold applyPlacementAction
    have hFind : findUnit [wU2 cfg] (wUName cfg) = some (wU2 cfg) := wFindUnit_singleton (wU2 cfg)
    have hUpd : updateUnitByName (wUName cfg) (fun u =>
        { u with revision := (wS2 cfg).rev + 1, spec := { u.spec with placement := some wPlacement } })
        [wU2 cfg] = [wU3 cfg] := wUpdateUnit_singleton (wU2 cfg) _
    change (match findUnit [wU2 cfg] (wUName cfg) with
      | none => none
      | some cur =>
        if cur.revision != 2 then none
        else some (commitStore (wS2 cfg) (some (wWl2 cfg))
          (updateUnitByName (wUName cfg) (fun u =>
            { u with revision := (wS2 cfg).rev + 1, spec := { u.spec with placement := some wPlacement } })
            [wU2 cfg]) wNodes (some .placement) (some (wActPlApplyAt2 cfg).toRequest))) = _
    rw [hFind, hUpd]
    rfl
  rw [hApp]
  dsimp only
  have hFind3 : findUnit [wU3 cfg] (wUName cfg) = some (wU3 cfg) := wFindUnit_singleton (wU3 cfg)
  have hRecomp : plRecomputeFrom cfg.tenant (wU3 cfg) wNodes [wActPlPatch cfg 2] =
      .exec (wU3 cfg) wNodes (wActPlPatch cfg 3) [] 0 false := by
    unfold plRecomputeFrom
    rw [wReconcilePlacement_u3 cfg]
    rfl
  change wS3 cfg = { commitStore (wS2 cfg) (some (wWl2 cfg)) [wU3 cfg] wNodes
      (some .placement) (some (wActPlApplyAt2 cfg).toRequest) with
    plPc := match findUnit [wU3 cfg] (wUName cfg) with
      | some u' => plRecomputeFrom cfg.tenant u' wNodes [wActPlPatch cfg 2]
      | none => .idle }
  rw [hFind3]
  dsimp only
  rw [hRecomp]
  rfl

private theorem wStep_3_4 (cfg : ClusterConfig) : wlStartStep cfg (wS3 cfg) (wS4 cfg) := by
  refine ⟨rfl, rfl, ?_, rfl⟩
  refine ⟨wActWlApply cfg 2, [wActWlStatusAt2 cfg], ?_⟩
  exact wReconcileWorkload_old cfg

private theorem wStep_4_5 (cfg : ClusterConfig) : wlReadUnitsStep cfg (wS4 cfg) (wS5 cfg) := by
  refine ⟨rfl, some (wWl2 cfg), rfl, ?_⟩
  have hRec := wReconcileWorkload_old cfg
  have hU : wlCacheUnits (wS4 cfg) = [wU2 cfg] := rfl
  change wS5 cfg = { wS4 cfg with
    wlPc := match reconcileWorkload { tenant := cfg.tenant, workloadName := cfg.workloadName, workload := some (wWl2 cfg), units := wlCacheUnits (wS4 cfg) } with
      | .ok acts =>
        if wlHasDeleteOrphan acts then .verifyingParent (wlCacheUnits (wS4 cfg))
        else wlNextExec (some (wWl2 cfg)) acts
      | .error _ => .idle
    lastActor := none
    lastRequest := none }
  rw [hU, hRec]
  rfl

private theorem wStep_5_6 (cfg : ClusterConfig) : wlWriteStep cfg (wS5 cfg) (wS6 cfg) := by
  refine ⟨rfl, some (wWl2 cfg), wActWlApply cfg 2, [wActWlStatusAt2 cfg], 0, rfl, ?_⟩
  have hApp : applyWorkloadAction (wS5 cfg) (wActWlApply cfg 2) = none := by
    unfold applyWorkloadAction
    have hFind : findUnit [wU3 cfg] (wUName cfg) = some (wU3 cfg) := wFindUnit_singleton (wU3 cfg)
    change (match findUnit [wU3 cfg] (wUName cfg) with
      | none => none
      | some cur => if cur.revision != 2 then none else _) = none
    rw [hFind]
    rfl
  rw [hApp]
  rfl

private theorem wStep_6_7 (cfg : ClusterConfig) : wlRereadStep cfg (wS6 cfg) (wS7 cfg) := by
  refine ⟨rfl, some (wWl2 cfg), wActWlApply cfg 2, [wActWlStatusAt2 cfg], 1, rfl, ?_⟩
  have hRecomp : wlRecomputeAction cfg.tenant cfg.workloadName (some (wWl2 cfg)) (wActWlApply cfg 2) (wS6 cfg) =
      some (wActWlApply cfg 3) := by
    unfold wlRecomputeAction
    have hFind : findUnit [wU3 cfg] (wUName cfg) = some (wU3 cfg) := wFindUnit_singleton (wU3 cfg)
    change (match findUnit [wU3 cfg] (wUName cfg) with
      | none => none
      | some cur => if cur.spec.ownerUid != "wl-w" then none else if unitOwnedSpecMatches (wDesUnitSpec cfg) cur.spec then none else _) = _
    rw [hFind]
    have hMat := wUnitOwned_u3_false cfg
    simp only [hMat, Bool.false_eq_true, ite_false]
    rfl
  change wS7 cfg = { wS6 cfg with
    wlPc := match wlRecomputeAction cfg.tenant cfg.workloadName (some (wWl2 cfg)) (wActWlApply cfg 2) (wS6 cfg) with
      | some act' => .exec (some (wWl2 cfg)) act' [wActWlStatusAt2 cfg] 1 false
      | none => wlNextExec (some (wWl2 cfg)) [wActWlStatusAt2 cfg]
    lastActor := none
    lastRequest := none }
  rw [hRecomp]
  rfl

private theorem wStep_7_8 (cfg : ClusterConfig) : wlWriteStep cfg (wS7 cfg) (wS8 cfg) := by
  refine ⟨rfl, some (wWl2 cfg), wActWlApply cfg 3, [wActWlStatusAt2 cfg], 1, rfl, ?_⟩
  have hApp : applyWorkloadAction (wS7 cfg) (wActWlApply cfg 3) =
      some (commitStore (wS7 cfg) (some (wWl2 cfg)) [wU4 cfg] wNodes
        (some .workload) (some (wActWlApply cfg 3).toRequest)) := by
    unfold applyWorkloadAction
    have hFind : findUnit [wU3 cfg] (wUName cfg) = some (wU3 cfg) := wFindUnit_singleton (wU3 cfg)
    have hUpd : updateUnitByName (wUName cfg) (fun u =>
        { u with
          generation := u.generation + 1
          revision := (wS7 cfg).rev + 1
          spec := applyExactUnitOwnedSpec u.spec (wDesUnitSpec cfg) })
        [wU3 cfg] = [wU4 cfg] := wUpdateUnit_singleton (wU3 cfg) _
    change (match findUnit [wU3 cfg] (wUName cfg) with
      | none => none
      | some cur =>
        if cur.revision != 3 then none
        else some (commitStore (wS7 cfg) (some (wWl2 cfg))
          (updateUnitByName (wUName cfg) (fun u =>
            { u with
              generation := u.generation + 1
              revision := (wS7 cfg).rev + 1
              spec := applyExactUnitOwnedSpec u.spec (wDesUnitSpec cfg) })
            [wU3 cfg]) wNodes (some .workload) (some (wActWlApply cfg 3).toRequest))) = _
    rw [hFind, hUpd]
    rfl
  rw [hApp]
  rfl

private theorem wStep_8_9 (cfg : ClusterConfig) : wlWriteStep cfg (wS8 cfg) (wS9 cfg) := by
  refine ⟨rfl, some (wWl2 cfg), wActWlStatusAt2 cfg, [], 0, rfl, ?_⟩
  have hApp : applyWorkloadAction (wS8 cfg) (wActWlStatusAt2 cfg) =
      some (commitStore (wS8 cfg) (some (wWl5 cfg)) [wU4 cfg] wNodes
        (some .workload) (some (wActWlStatusAt2 cfg).toRequest)) := rfl
  rw [hApp]
  rfl

private theorem wStep_9_10 (cfg : ClusterConfig) : plWriteStep cfg (wS9 cfg) (wS10 cfg) := by
  refine ⟨rfl, wU3 cfg, wNodes, wActPlPatch cfg 3, [], 0, rfl, ?_⟩
  have hFind : findUnit [wU4 cfg] (wUName cfg) = some (wU4 cfg) := wFindUnit_singleton (wU4 cfg)
  have hApp : applyPlacementAction (wS9 cfg) (wActPlPatch cfg 3) = none := by
    unfold applyPlacementAction
    change (match findUnit [wU4 cfg] (wUName cfg) with
      | none => none
      | some cur => if cur.revision != 3 then none else _) = none
    rw [hFind]
    rfl
  rw [hApp]
  change (if (ActionKind.patchStatus == ActionKind.patchStatus) && (findUnit [wU4 cfg] (wUName cfg)).isNone then _ else _)
  rw [hFind]
  rfl

private theorem wStep_10_11 (cfg : ClusterConfig) : plRereadStep cfg (wS10 cfg) (wS11 cfg) := by
  refine ⟨rfl, wU3 cfg, wNodes, wActPlPatch cfg 3, [], 1, rfl, ?_⟩
  have hFind : findUnit [wU4 cfg] (wUName cfg) = some (wU4 cfg) := wFindUnit_singleton (wU4 cfg)
  have hRec := wReconcilePlacement_u4 cfg
  change wS11 cfg = { wS10 cfg with
    plPc := match findUnit [wU4 cfg] (wUName cfg) with
      | none => .idle
      | some cur =>
        match reconcilePlacement { tenant := cfg.tenant, unit := cur, nodes := wNodes } with
        | .error _ => .idle
        | .ok acts =>
          match plFindActionOfKind .patchStatus acts with
          | some act' => .exec cur wNodes act' [] 1 false
          | none => plRecomputeFrom cfg.tenant cur wNodes []
    lastActor := none
    lastRequest := none }
  rw [hFind]
  dsimp only
  rw [hRec]
  rfl

private theorem wStep_11_12 (cfg : ClusterConfig) : plWriteStep cfg (wS11 cfg) (wS12 cfg) := by
  refine ⟨rfl, wU4 cfg, wNodes, wActPlPatch cfg 4, [], 1, rfl, ?_⟩
  have hFind4 : findUnit [wU4 cfg] (wUName cfg) = some (wU4 cfg) := wFindUnit_singleton (wU4 cfg)
  have hUpd : updateUnitByName (wUName cfg) (fun u =>
      { u with
        revision := (wS11 cfg).rev + 1
        status := { u.status with conditions := applyCondOps u.status.conditions wPlStatusOps }
        hasStatus := true }) [wU4 cfg] = [wU6 cfg] := wUpdateUnit_singleton (wU4 cfg) _
  have hApp : applyPlacementAction (wS11 cfg) (wActPlPatch cfg 4) =
      some (commitStore (wS11 cfg) (some (wWl5 cfg)) [wU6 cfg] wNodes
        (some .placement) (some (wActPlPatch cfg 4).toRequest)) := by
    unfold applyPlacementAction
    change (match findUnit [wU4 cfg] (wUName cfg) with
      | none => none
      | some cur =>
        if cur.revision != 4 then none
        else some (commitStore (wS11 cfg) (some (wWl5 cfg))
          (updateUnitByName (wUName cfg) (fun u =>
            { u with
              revision := (wS11 cfg).rev + 1
              status := { u.status with conditions := applyCondOps u.status.conditions wPlStatusOps }
              hasStatus := true }) [wU4 cfg]) wNodes
          (some .placement) (some (wActPlPatch cfg 4).toRequest))) = _
    rw [hFind4, hUpd]
    rfl
  rw [hApp]
  have hFind6 : findUnit [wU6 cfg] (wUName cfg) = some (wU6 cfg) := wFindUnit_singleton (wU6 cfg)
  change wS12 cfg = { commitStore (wS11 cfg) (some (wWl5 cfg)) [wU6 cfg] wNodes
      (some .placement) (some (wActPlPatch cfg 4).toRequest) with
    plPc := match findUnit [wU6 cfg] (wUName cfg) with
      | some u' => plRecomputeFrom cfg.tenant u' wNodes []
      | none => .idle }
  rw [hFind6]
  rfl

private theorem wTrace_next (cfg : ClusterConfig) (k : Nat) :
    Next cfg (wTrace cfg k) (wTrace cfg (k + 1)) := by
  match k with
  | 0 => exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl (wStep_0_1 cfg))))))
  | 1 => exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl (Or.inl (wStep_1_2 cfg))))))))
  | 2 => exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl (wStep_2_3 cfg))))))))
  | 3 => exact Or.inr (Or.inl (Or.inr (Or.inr (Or.inr (Or.inl (wStep_3_4 cfg))))))
  | 4 => exact Or.inr (Or.inl (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl (Or.inl (wStep_4_5 cfg))))))))
  | 5 => exact Or.inr (Or.inl (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl (wStep_5_6 cfg))))))))
  | 6 => exact Or.inr (Or.inl (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl (Or.inr (Or.inr (wStep_6_7 cfg)))))))))
  | 7 => exact Or.inr (Or.inl (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl (wStep_7_8 cfg))))))))
  | 8 => exact Or.inr (Or.inl (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl (wStep_8_9 cfg))))))))
  | 9 => exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl (wStep_9_10 cfg))))))))
  | 10 => exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl (Or.inr (wStep_10_11 cfg))))))))
  | 11 => exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl (wStep_11_12 cfg))))))))
  | 12 => exact Or.inr (Or.inl (Or.inr (Or.inl ⟨rfl, 6, show 2 < 6 by decide, Nat.le_refl 6, rfl⟩)))
  | 13 => exact Or.inr (Or.inl (Or.inr (Or.inr (Or.inl ⟨rfl, 6, show 2 < 6 by decide, Nat.le_refl 6, rfl⟩))))
  | 14 => exact Or.inr (Or.inr (Or.inr (Or.inl ⟨rfl, 6, show 2 < 6 by decide, Nat.le_refl 6, rfl⟩)))
  | 15 => exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inl ⟨rfl, 6, show 2 < 6 by decide, Nat.le_refl 6, rfl⟩))))
  | _ + 16 => exact Or.inl (Or.inl rfl)

private theorem wStoreWellFormed_mk (cfg : ClusterConfig) (s : ClusterState)
    (wl : WorkloadItem) (u : UnitItem)
    (hTen : s.tenant = cfg.tenant)
    (hWlNameS : s.workloadName = cfg.workloadName)
    (hWlEq : s.workload = some wl)
    (hWlName : wl.name = cfg.workloadName)
    (hWlUid : wl.uid ≠ "")
    (hWlRevLo : 1 ≤ wl.revision)
    (hWlRevHi : wl.revision ≤ s.rev)
    (hWlSpec : wl.spec = wDesiredSpec)
    (hUnits : s.units = [u])
    (hUUid : u.uid ≠ "")
    (hURevLo : 1 ≤ u.revision)
    (hURevHi : u.revision ≤ s.rev)
    (hUOwn : u.spec.owner = wOwner cfg)
    (hUTpl : validUnitOwnedSpec u.spec)
    (hUName : u.name = wUName cfg)
    (hUPl : validPlacementLeafPaths u.spec.placement = true := by rfl) :
    StoreWellFormed cfg s := by
  unfold StoreWellFormed StoreSnapWellFormed currentStoreSnap
  dsimp only
  refine ⟨hTen, hWlNameS, fun w hw => ?_, ?_, ?_⟩
  · rw [hWlEq] at hw; cases hw
    exact ⟨hWlName, hWlUid, hWlRevLo, hWlRevHi, by rw [hWlSpec]; exact ⟨by decide, by decide, by decide⟩⟩
  · rw [hUnits]
    exact ⟨rfl, trivial⟩
  · intro x hx
    rw [hUnits, List.mem_singleton] at hx
    subst hx
    exact ⟨hUUid, hURevLo, hURevHi, hUOwn, hUTpl, hUPl, by rw [hUName]; exact wUName_isSubdomain cfg⟩

private theorem wTrace_desiredStable (cfg : ClusterConfig) (k : Nat) :
    workloadDesiredStable cfg (wDesired cfg) (wTrace cfg k) := by
  have hOldOk : validUnitOwnedSpec (wU2 cfg).spec := ⟨wOldTemplate_valid, wOldTemplate_keys_valid⟩
  have hNewOk : validUnitOwnedSpec (wU4 cfg).spec := ⟨defaultTemplate_valid, defaultTemplate_keys_valid⟩
  have hWlUid : ("wl-w" : String) ≠ "" := by decide
  have hUUid : ("unit-w" : String) ≠ "" := by decide
  have h12 : 1 ≤ 2 := by decide
  have h22 : 2 ≤ 2 := by decide
  have h23 : 2 ≤ 3 := by decide
  have h13 : 1 ≤ 3 := by decide
  have h33 : 3 ≤ 3 := by decide
  have h24 : 2 ≤ 4 := by decide
  have h14 : 1 ≤ 4 := by decide
  have h44 : 4 ≤ 4 := by decide
  have h15 : 1 ≤ 5 := by decide
  have h55 : 5 ≤ 5 := by decide
  have h45 : 4 ≤ 5 := by decide
  have h56 : 5 ≤ 6 := by decide
  have h16 : 1 ≤ 6 := by decide
  have h66 : 6 ≤ 6 := by decide
  match k with
  | 0 => exact ⟨wStoreWellFormed_mk cfg (wS0 cfg) (wWl2 cfg) (wU2 cfg) rfl rfl rfl rfl hWlUid h12 h22 rfl rfl hUUid h12 h22 rfl hOldOk rfl, wWl2 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | 1 => exact ⟨wStoreWellFormed_mk cfg (wS1 cfg) (wWl2 cfg) (wU2 cfg) rfl rfl rfl rfl hWlUid h12 h22 rfl rfl hUUid h12 h22 rfl hOldOk rfl, wWl2 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | 2 => exact ⟨wStoreWellFormed_mk cfg (wS2 cfg) (wWl2 cfg) (wU2 cfg) rfl rfl rfl rfl hWlUid h12 h22 rfl rfl hUUid h12 h22 rfl hOldOk rfl, wWl2 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | 3 => exact ⟨wStoreWellFormed_mk cfg (wS3 cfg) (wWl2 cfg) (wU3 cfg) rfl rfl rfl rfl hWlUid h12 h23 rfl rfl hUUid h13 h33 rfl hOldOk rfl, wWl2 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | 4 => exact ⟨wStoreWellFormed_mk cfg (wS4 cfg) (wWl2 cfg) (wU3 cfg) rfl rfl rfl rfl hWlUid h12 h23 rfl rfl hUUid h13 h33 rfl hOldOk rfl, wWl2 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | 5 => exact ⟨wStoreWellFormed_mk cfg (wS5 cfg) (wWl2 cfg) (wU3 cfg) rfl rfl rfl rfl hWlUid h12 h23 rfl rfl hUUid h13 h33 rfl hOldOk rfl, wWl2 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | 6 => exact ⟨wStoreWellFormed_mk cfg (wS6 cfg) (wWl2 cfg) (wU3 cfg) rfl rfl rfl rfl hWlUid h12 h23 rfl rfl hUUid h13 h33 rfl hOldOk rfl, wWl2 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | 7 => exact ⟨wStoreWellFormed_mk cfg (wS7 cfg) (wWl2 cfg) (wU3 cfg) rfl rfl rfl rfl hWlUid h12 h23 rfl rfl hUUid h13 h33 rfl hOldOk rfl, wWl2 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | 8 => exact ⟨wStoreWellFormed_mk cfg (wS8 cfg) (wWl2 cfg) (wU4 cfg) rfl rfl rfl rfl hWlUid h12 h24 rfl rfl hUUid h14 h44 rfl hNewOk rfl, wWl2 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | 9 => exact ⟨wStoreWellFormed_mk cfg (wS9 cfg) (wWl5 cfg) (wU4 cfg) rfl rfl rfl rfl hWlUid h15 h55 rfl rfl hUUid h14 h45 rfl hNewOk rfl, wWl5 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | 10 => exact ⟨wStoreWellFormed_mk cfg (wS10 cfg) (wWl5 cfg) (wU4 cfg) rfl rfl rfl rfl hWlUid h15 h55 rfl rfl hUUid h14 h45 rfl hNewOk rfl, wWl5 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | 11 => exact ⟨wStoreWellFormed_mk cfg (wS11 cfg) (wWl5 cfg) (wU4 cfg) rfl rfl rfl rfl hWlUid h15 h55 rfl rfl hUUid h14 h45 rfl hNewOk rfl, wWl5 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | 12 => exact ⟨wStoreWellFormed_mk cfg (wS12 cfg) (wWl5 cfg) (wU6 cfg) rfl rfl rfl rfl hWlUid h15 h56 rfl rfl hUUid h16 h66 rfl hNewOk rfl, wWl5 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | 13 => exact ⟨wStoreWellFormed_mk cfg (wS13 cfg) (wWl5 cfg) (wU6 cfg) rfl rfl rfl rfl hWlUid h15 h56 rfl rfl hUUid h16 h66 rfl hNewOk rfl, wWl5 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | 14 => exact ⟨wStoreWellFormed_mk cfg (wS14 cfg) (wWl5 cfg) (wU6 cfg) rfl rfl rfl rfl hWlUid h15 h56 rfl rfl hUUid h16 h66 rfl hNewOk rfl, wWl5 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | 15 => exact ⟨wStoreWellFormed_mk cfg (wS15 cfg) (wWl5 cfg) (wU6 cfg) rfl rfl rfl rfl hWlUid h15 h56 rfl rfl hUUid h16 h66 rfl hNewOk rfl, wWl5 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | _ + 16 => exact ⟨wStoreWellFormed_mk cfg (wS16 cfg) (wWl5 cfg) (wU6 cfg) rfl rfl rfl rfl hWlUid h15 h56 rfl rfl hUUid h16 h66 rfl hNewOk rfl, wWl5 cfg, rfl, rfl, rfl, rfl, rfl, rfl⟩

private theorem wTrace_nodesStable (cfg : ClusterConfig) (k : Nat) :
    nodesStable wNodes (wTrace cfg k) := by
  have hnd : nodesNoDup wNodes := ⟨(fun _ hm => by cases hm), trivial⟩
  match k with
  | 0 | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 | 9 | 10 | 11 | 12 | 13 | 14 | 15 => exact ⟨rfl, hnd⟩
  | _ + 16 => exact ⟨rfl, hnd⟩

private theorem wTrace_faultsStopped (cfg : ClusterConfig) (k : Nat) :
    (wTrace cfg k).faultsStopped = true := by
  match k with
  | 0 | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 | 9 | 10 | 11 | 12 | 13 | 14 | 15 => rfl
  | _ + 16 => rfl

private theorem weakFairness_of_ge_16_disabled {cfg : ClusterConfig}
    {a : ClusterState → ClusterState → Prop}
    (hDis : ¬ enabled a (wS16 cfg)) :
    weakFairness a (wTrace cfg) := by
  refine Or.inl fun k => ⟨16, ?_⟩
  rw [suffix_suffix, liftState_suffix, wTrace_ge_16 cfg (k + 16) (by omega)]
  exact hDis

private theorem wS16_workloadMatched (cfg : ClusterConfig) :
    workloadMatched cfg (wDesired cfg) (wS16 cfg) := by
  have hStab := wTrace_desiredStable cfg 16
  refine ⟨hStab.1, wWl5 cfg, rfl, rfl, rfl, rfl, rfl, ?_⟩
  unfold workloadRank
  have hBad : badDesiredCount (wDesired cfg) [wU6 cfg] = 0 := by
    unfold badDesiredCount
    have hR1 : List.range (wDesired cfg).spec.replicas = [0] := rfl
    rw [hR1]
    have hMatch : unitMatchesDesired (wDesired cfg) [wU6 cfg] (unitName (wDesired cfg).name 0) = true := by
      unfold unitMatchesDesired currentIncarnationUnits
      have hOwn : ((wU6 cfg).spec.owner == [qualifiedWorkload, (wDesired cfg).name]) = true :=
        beq_self_eq_true _
      have hUid : ((wU6 cfg).spec.ownerUid == (wDesired cfg).uid) = true := rfl
      have hFilt : List.filter (fun u => u.spec.owner == [qualifiedWorkload, (wDesired cfg).name] && u.spec.ownerUid == (wDesired cfg).uid) [wU6 cfg] = [wU6 cfg] := by
        simp only [List.filter, hOwn, hUid, Bool.and_self]
      rw [hFilt]
      have hFind : findUnit [wU6 cfg] (unitName (wDesired cfg).name 0) = some (wU6 cfg) :=
        wFindUnit_singleton (wU6 cfg)
      rw [hFind]
      exact wUnitOwned_u6_true cfg
    simp only [List.filter, hMatch, Bool.not_true]
    rfl
  have hSurp : surplusCount (wDesired cfg) [wU6 cfg] = 0 := by
    unfold surplusCount isSurplusUnit desiredUnitNames
    have hR1 : List.range (wDesired cfg).spec.replicas = [0] := rfl
    rw [hR1]
    have hEq : (unitName (wDesired cfg).name 0 == (wU6 cfg).name) = true := beq_self_eq_true _
    simp only [List.filter, List.map, List.any, hEq, Bool.or_false, Bool.not_true, Bool.and_false]
    rfl
  have hStale : staleOwnerCount (wDesired cfg) [wU6 cfg] = 0 := by
    unfold staleOwnerCount isStaleOwnerUnit
    simp [wU6, wU4, wU3, wU2, wDesired, bne]
  have hStBad : wlStatusBad (wS16 cfg) = 0 := by
    unfold wlStatusBad workloadStatusSettled
    have hOwn : collectOwnedUnits (wWl5 cfg).name [wU6 cfg] = [wU6 cfg] :=
      wCollectOwned_singleton cfg (wU6 cfg) rfl
    have hFiltCur : [wU6 cfg].filter (fun u => u.spec.ownerUid == (wWl5 cfg).uid) = [wU6 cfg] := rfl
    have hFiltStale : [wU6 cfg].filter (fun u => u.spec.ownerUid != (wWl5 cfg).uid) = [] := rfl
    have hU : wlUnitActs cfg.tenant (wWl5 cfg) [wU6 cfg] [] = [] := wWl5_uActs_nil cfg
    have hD : wlDeleteActs cfg.tenant (wWl5 cfg) [wU6 cfg] = [] := wWl5_dActs_nil cfg
    have hS : wlStatusActs cfg.tenant (wWl5 cfg) [wU6 cfg] false = [] := wWl5_sActs_nil cfg
    change (if (wlStatusActs cfg.tenant (wWl5 cfg)
        ((collectOwnedUnits (wWl5 cfg).name [wU6 cfg]).filter (fun u => u.spec.ownerUid == (wWl5 cfg).uid))
        (!(wlUnitActs cfg.tenant (wWl5 cfg)
            ((collectOwnedUnits (wWl5 cfg).name [wU6 cfg]).filter (fun u => u.spec.ownerUid == (wWl5 cfg).uid))
            ((collectOwnedUnits (wWl5 cfg).name [wU6 cfg]).filter (fun u => u.spec.ownerUid != (wWl5 cfg).uid))).isEmpty ||
         !(wlDeleteActs cfg.tenant (wWl5 cfg)
            ((collectOwnedUnits (wWl5 cfg).name [wU6 cfg]).filter (fun u => u.spec.ownerUid == (wWl5 cfg).uid))).isEmpty ||
         !((collectOwnedUnits (wWl5 cfg).name [wU6 cfg]).filter (fun u => u.spec.ownerUid != (wWl5 cfg).uid)).isEmpty)).isEmpty
      then 0 else 1) = 0
    rw [hOwn, hFiltCur, hFiltStale, hU, hD]
    simp only [List.isEmpty, Bool.not_true, Bool.or_self, hS, ite_true]
  have hSpec0 : workloadSpecRank (wDesired cfg) [wU6 cfg] = 0 :=
    (Nayutar.Esr.ProofBase.workloadSpecRank_eq_zero_iff (wDesired cfg) [wU6 cfg]
      ⟨rfl, trivial⟩
      (fun u hu => by rw [List.mem_singleton] at hu; subst hu; rfl)).mpr ⟨hBad, hSurp, hStale⟩
  change workloadSpecRank (wDesired cfg) [wU6 cfg] + wlStatusBad (wS16 cfg) = 0
  rw [hSpec0, hStBad]

private theorem wS16_placementMatched (cfg : ClusterConfig) :
    placementMatched wNodes (wS16 cfg) :=
  ⟨rfl, rfl⟩

theorem esr_spec_witness_proof (cfg : ClusterConfig) :
    ∃ (d : DesiredWorkload) (ns : List NodeCandidate) (tr : Trace ClusterState),
      Spec cfg tr ∧
      1 ≤ d.spec.replicas ∧
      (∃ k, (tr k).rev < (tr (k + 1)).rev ∧
        ((tr (k + 1)).lastActor = some .workload ∨ (tr (k + 1)).lastActor = some .placement)) ∧
      always (liftState (workloadDesiredStable cfg d)) tr ∧
      always (liftState (nodesStable ns)) tr ∧
      hasCrossControllerStaleCacheCASRetry cfg tr ∧
      eventually (always (fun t =>
        liftState (workloadMatched cfg d) t ∧
        liftState (placementMatched ns) t)) tr := by
  refine ⟨wDesired cfg, wNodes, wTrace cfg, ?_, Nat.le_refl 1, ?_, ?_, ?_, ?_, ?_⟩
  · -- Spec cfg (wTrace cfg)
    have hInit : Init cfg (wS0 cfg) := by
      have hStab0 := wTrace_desiredStable cfg 0
      exact ⟨hStab0.1, ⟨(fun _ hm => by cases hm), trivial⟩,
        rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
        (fun wl hwl k _ => by
          cases hwl
          exact prefixed_nonDigit_ne_nat "wl-" "w" 'w' (by decide) rfl k),
        (fun u hu => by
          change u ∈ [wU2 cfg] at hu
          rw [List.mem_singleton] at hu
          subst hu
          exact ⟨fun k _ => prefixed_nonDigit_ne_nat "unit-" "w" 'w' (by decide) rfl k,
                 fun k _ => prefixed_nonDigit_ne_nat "wl-" "w" 'w' (by decide) rfl k⟩)⟩
    have hNext : always (liftAction (Next cfg)) (wTrace cfg) := fun k => by
      rw [liftAction_suffix]
      exact wTrace_next cfg k
    have hFaults : eventually (always (liftState (fun s => s.faultsStopped = true))) (wTrace cfg) :=
      ⟨0, fun k => by
        rw [suffix_zero, liftState_suffix]
        exact wTrace_faultsStopped cfg k⟩
    have hWlR : ¬ enabled (wlRestartStep cfg) (wS16 cfg) := fun ⟨_, _, hCr, _⟩ => by cases hCr
    have hPlR : ¬ enabled (plRestartStep cfg) (wS16 cfg) := fun ⟨_, _, hCr, _⟩ => by cases hCr
    have hWlSW : ¬ enabled (wlSyncWlStep cfg) (wS16 cfg) := fun ⟨_, _, _, hlt, hle, _⟩ => by
      change 6 < _ at hlt; change _ ≤ 6 at hle; omega
    have hWlSU : ¬ enabled (wlSyncUnitsStep cfg) (wS16 cfg) := fun ⟨_, _, _, hlt, hle, _⟩ => by
      change 6 < _ at hlt; change _ ≤ 6 at hle; omega
    have hPlSU : ¬ enabled (plSyncUnitsStep cfg) (wS16 cfg) := fun ⟨_, _, _, hlt, hle, _⟩ => by
      change 6 < _ at hlt; change _ ≤ 6 at hle; omega
    have hPlSN : ¬ enabled (plSyncNodesStep cfg) (wS16 cfg) := fun ⟨_, _, _, hlt, hle, _⟩ => by
      change 6 < _ at hlt; change _ ≤ 6 at hle; omega
    have hWlSt : ¬ enabled (wlStartStep cfg) (wS16 cfg) := by
      intro ⟨_, _, _, ⟨act, rest, hRec⟩, _⟩
      have hNil : reconcileWorkload (wlCacheSnap (wS16 cfg)) = .ok [] :=
        wReconcileWorkload_done cfg
      rw [hNil] at hRec; cases hRec
    have hWlRd : ¬ enabled (wlReadStep cfg) (wS16 cfg) := by
      intro ⟨_, hRd⟩
      rcases hRd with ⟨_, _, hPc, _⟩ | ⟨_, _, hPc, _⟩ | ⟨_, _, _, _, _, hPc, _⟩ <;> cases hPc
    have hWlWr : ¬ enabled (wlWriteStep cfg) (wS16 cfg) := fun ⟨_, _, _, _, _, _, hPc, _⟩ => by cases hPc
    have hPlSt : ¬ enabled (plStartStep cfg) (wS16 cfg) := by
      intro ⟨_, _, _, u, act, rest, hMem, hRec, _⟩
      have hList : plCacheUnits (wS16 cfg) = [wU6 cfg] := rfl
      rw [hList, List.mem_singleton] at hMem
      subst hMem
      have hNil : reconcilePlacement { tenant := (wS16 cfg).tenant, unit := wU6 cfg, nodes := plCacheNodes (wS16 cfg) } = .ok [] :=
        wReconcilePlacement_u6 cfg
      rw [hNil] at hRec; cases hRec
    have hPlRd : ¬ enabled (plReadStep cfg) (wS16 cfg) := by
      intro ⟨_, hRd⟩
      rcases hRd with ⟨_, _, hPc, _⟩ | ⟨_, _, _, _, _, _, hPc, _⟩ <;> cases hPc
    have hPlWr : ¬ enabled (plWriteStep cfg) (wS16 cfg) := fun ⟨_, _, _, _, _, _, _, hPc, _⟩ => by cases hPc
    exact ⟨hInit, hNext, hFaults,
      weakFairness_of_ge_16_disabled hWlR,
      weakFairness_of_ge_16_disabled hPlR,
      weakFairness_of_ge_16_disabled hWlSW,
      weakFairness_of_ge_16_disabled hWlSU,
      weakFairness_of_ge_16_disabled hPlSU,
      weakFairness_of_ge_16_disabled hPlSN,
      weakFairness_of_ge_16_disabled hWlSt,
      weakFairness_of_ge_16_disabled hWlRd,
      weakFairness_of_ge_16_disabled hWlWr,
      weakFairness_of_ge_16_disabled hPlSt,
      weakFairness_of_ge_16_disabled hPlRd,
      weakFairness_of_ge_16_disabled hPlWr⟩
  · -- Non-stuttering store revision advance by a controller
    exact ⟨2, show 2 < 3 by decide, Or.inr rfl⟩
  · -- always workloadDesiredStable
    intro k
    rw [liftState_suffix]
    exact wTrace_desiredStable cfg k
  · -- always nodesStable
    intro k
    rw [liftState_suffix]
    exact wTrace_nodesStable cfg k
  · -- hasCrossControllerStaleCacheCASRetry
    refine ⟨2, 4, 5, 6, 7, wUName cfg, 2, 3,
      by decide, by decide, by decide, by decide,
      rfl,
      wStep_2_3 cfg,
      rfl,
      show 2 < 3 by decide,
      ⟨wU2 cfg, wFindUnit_singleton (wU2 cfg), rfl⟩,
      ⟨wU3 cfg, wFindUnit_singleton (wU3 cfg), rfl, by decide⟩,
      show 2 < 3 by decide,
      wStep_4_5 cfg,
      ⟨wWl2 cfg, wActWlApply cfg 2, [wActWlStatusAt2 cfg], rfl, rfl, rfl⟩,
      wStep_5_6 cfg,
      rfl,
      ⟨wU3 cfg, wFindUnit_singleton (wU3 cfg), rfl⟩,
      rfl,
      ⟨wWl2 cfg, wActWlApply cfg 2, [wActWlStatusAt2 cfg], rfl, rfl⟩,
      wStep_6_7 cfg,
      ⟨wWl2 cfg, wActWlApply cfg 3, [wActWlStatusAt2 cfg], rfl, rfl, rfl⟩,
      ⟨wWl2 cfg, wActWlApply cfg 3, [wActWlStatusAt2 cfg], 1, Nat.le_refl 1, rfl, rfl⟩,
      wStep_7_8 cfg,
      rfl,
      show 3 < 4 by decide⟩
  · -- eventually always (workloadMatched ∧ placementMatched)
    refine ⟨16, fun k => ?_⟩
    rw [suffix_suffix]
    refine ⟨?_, ?_⟩
    · rw [liftState_suffix, wTrace_ge_16 cfg (16 + k) (by omega)]
      exact wS16_workloadMatched cfg
    · rw [liftState_suffix, wTrace_ge_16 cfg (16 + k) (by omega)]
      exact wS16_placementMatched cfg

end Nayutar.Esr.ProofMC
