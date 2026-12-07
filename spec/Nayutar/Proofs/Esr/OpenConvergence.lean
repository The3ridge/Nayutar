import Nayutar.Proofs.Esr.Base
import Nayutar.Proofs.Esr.Guarantee

set_option autoImplicit false

open Nayutar.Temporal

namespace Nayutar.Esr.ProofOpen

open Nayutar.Esr.ProofBase Nayutar.Esr.ProofGuar

/-! ### Section 1: General Temporal, Arithmetic, and Snapshot-History Helpers -/

private theorem nat_bne_self_false (n : Nat) : (n != n) = false := by
  simp only [bne, beq_self_eq_true, Bool.not_true]

private theorem nat_beq_zero_false {n : Nat} (h : 1 ≤ n) : (n == 0) = false := by
  cases h0 : (n == 0)
  · rfl
  · have heq := beq_iff_eq.mp h0
    omega

private theorem leadsTo_or_trans {S : Type} {p q r e : S → Prop} {tr : Trace S}
    (h1 : leadsTo (liftState p) (liftState (fun s => q s ∨ e s)) tr)
    (h2 : leadsTo (liftState q) (liftState (fun s => r s ∨ e s)) tr) :
    leadsTo (liftState p) (liftState (fun s => r s ∨ e s)) tr :=
  leadsTo_trans h1
    (leadsTo_weaken (P := fun t => liftState q t ∨ liftState e t)
      (fun _ h => h) (fun _ h => h)
      (leadsTo_disj h2 (leadsTo_of_entails (fun _ h => Or.inr h))))

private theorem leadsTo_or_elim {S : Type} {p q e : S → Prop} {tr : Trace S}
    (h1 : leadsTo (liftState p) (liftState (fun s => q s ∨ e s)) tr)
    (h2 : leadsTo (liftState q) (liftState e) tr) :
    leadsTo (liftState p) (liftState e) tr :=
  leadsTo_trans h1
    (leadsTo_weaken (P := fun t => liftState q t ∨ liftState e t)
      (fun _ h => h) (fun _ h => h)
      (leadsTo_disj h2 (leadsTo_refl (liftState e) tr)))

private theorem eventually_always_shift {S : Type} {P : TempPred S} {tr : Trace S} {k : Nat}
    (h : eventually (always P) tr) :
    eventually (always P) (suffix tr k) := by
  obtain ⟨m, hm⟩ := h
  refine ⟨m, ?_⟩
  rw [suffix_suffix]
  have h1 := always_suffix hm k
  rw [suffix_suffix, Nat.add_comm m k] at h1
  exact h1

private theorem snapHistory_init {cfg : ClusterConfig} {s : ClusterState} {P : StoreSnap → Prop}
    (hHist : HistoryWellFormed cfg s) (hP : P (currentStoreSnap s)) :
    baseRev s ≤ s.rev ∧ s.rev ≤ s.rev ∧ ∀ r, s.rev ≤ r → r ≤ s.rev → P (snapAt s r) := by
  refine ⟨historyWellFormed_baseRev_le_rev hHist, Nat.le_refl _, fun r hLo hHi => ?_⟩
  have hrEq : r = s.rev := by omega
  rw [hrEq, snapAt_rev hHist]
  exact hP

private theorem snapHistory_preserved {cfg : ClusterConfig} {s s' : ClusterState}
    {P : StoreSnap → Prop} {p : Nat}
    (hHist : HistoryWellFormed cfg s)
    (hHist' : HistoryWellFormed cfg s')
    (hBaseP : baseRev s ≤ p) (hPRev : p ≤ s.rev)
    (hAll : ∀ r, p ≤ r → r ≤ s.rev → P (snapAt s r))
    (hStep : (s'.rev = s.rev ∧ s'.history = s.history) ∨
      (s'.rev = s.rev + 1 ∧ s'.history = s.history ++ [(s'.rev, currentStoreSnap s')] ∧
        P (currentStoreSnap s'))) :
    baseRev s' ≤ p ∧ p ≤ s'.rev ∧ ∀ r, p ≤ r → r ≤ s'.rev → P (snapAt s' r) := by
  rcases hStep with ⟨hRev, hH⟩ | ⟨hRev, hH, hPNew⟩
  · refine ⟨by rw [baseRev_of_history_eq hH hRev]; exact hBaseP, by omega, fun r hLo hHi => ?_⟩
    rw [snapAt_of_history_eq hHist hH (Nat.le_trans hBaseP hLo)]
    exact hAll r hLo (by omega)
  · refine ⟨by rw [baseRev_of_history_append hHist.1 hH]; exact hBaseP, by omega, fun r hLo hHi => ?_⟩
    by_cases hLe : r ≤ s.rev
    · rw [snapAt_of_history_append_lt hHist hH (Nat.le_trans hBaseP hLo) (by omega)]
      exact hAll r hLo hLe
    · have hrEq : r = s'.rev := by omega
      rw [hrEq, snapAt_rev hHist']
      exact hPNew

private def UnitsHistoryFrozenFrom (u0 : List UnitItem) (p : Nat) (s : ClusterState) : Prop :=
  baseRev s ≤ p ∧ p ≤ s.rev ∧ ∀ r, p ≤ r → r ≤ s.rev → (snapAt s r).units = u0

/-! ### Section 2: Pure Workload Reconciler and Action Helpers -/

private def desiredWlItem (d : DesiredWorkload) : WorkloadItem :=
  { name := d.name
    generation := d.generation
    revision := 0
    spec := d.spec
    status := settledEmptyWorkloadStatus d.generation
    hasStatus := false }

private def targetWlStatus (d : DesiredWorkload) (units : List UnitItem) : WorkloadStatus :=
  wlDesiredStatus (desiredWlItem d) (collectOwnedUnits d.name units) false

private theorem wlDesiredStatus_eq_target {d : DesiredWorkload} {wl : WorkloadItem}
    {units : List UnitItem}
    (hName : wl.name = d.name) (hGen : wl.generation = d.generation) (hSpec : wl.spec = d.spec) :
    wlDesiredStatus wl (collectOwnedUnits wl.name units) false = targetWlStatus d units := by
  unfold targetWlStatus wlDesiredStatus wlReadyCount desiredWlItem
  simp only [hName, hGen, hSpec]

private theorem workloadStatusMatches_target (d : DesiredWorkload) (units : List UnitItem) :
    workloadStatusMatches (targetWlStatus d units) (targetWlStatus d units) = true :=
  workloadStatusMatches_desired (desiredWlItem d) (collectOwnedUnits d.name units) false

private theorem applyWorkloadAction_isSome_of_units_eq {s1 s2 : ClusterState} {act : Action}
    (hKind : act.kind ≠ .updateStatus) (hUnits : s2.units = s1.units)
    (hSome : (applyWorkloadAction s1 act).isSome = true) :
    (applyWorkloadAction s2 act).isSome = true := by
  unfold applyWorkloadAction at hSome ⊢
  cases hk : act.kind <;> simp only [hk] at hSome ⊢
  · cases hds : act.unitSpec with
    | none => simp only [hds] at hSome; cases hSome
    | some ds =>
      simp only [hds] at hSome ⊢
      cases h0 : (act.expectedRev == 0)
      · simp only [h0, Bool.false_eq_true, ite_false] at hSome ⊢
        rw [hUnits]
        cases hf : findUnit s1.units act.object.name with
        | none => simp only [hf] at hSome; cases hSome
        | some cur =>
          simp only [hf] at hSome ⊢
          cases hRev : (cur.revision != act.expectedRev)
          · simp only [Bool.false_eq_true, ite_false, Option.isSome]
          · simp only [hRev, ite_true] at hSome; cases hSome
      · simp only [h0, ite_true] at hSome ⊢
        rw [hUnits]
        cases hf : findUnit s1.units act.object.name with
        | some _ => simp only [hf] at hSome; cases hSome
        | none => simp only [Option.isSome]
  · cases hds : act.unitSpec with
    | none => simp only [hds] at hSome; cases hSome
    | some ds =>
      simp only [hds] at hSome ⊢
      cases h0 : (act.expectedRev == 0)
      · simp only [h0, Bool.false_eq_true, ite_false] at hSome ⊢
        rw [hUnits]
        cases hf : findUnit s1.units act.object.name with
        | none => simp only [hf] at hSome; cases hSome
        | some cur =>
          simp only [hf] at hSome ⊢
          cases hRev : (cur.revision != act.expectedRev)
          · simp only [Bool.false_eq_true, ite_false, Option.isSome]
          · simp only [hRev, ite_true] at hSome; cases hSome
      · simp only [h0, ite_true] at hSome ⊢
        exact hSome
  · rw [hUnits]
    cases hf : findUnit s1.units act.object.name with
    | none => simp only [hf] at hSome; cases hSome
    | some cur =>
      simp only [hf] at hSome ⊢
      cases hRev : (cur.revision != act.expectedRev)
      · simp only [Bool.false_eq_true, ite_false, Option.isSome]
      · simp only [hRev, ite_true] at hSome; cases hSome
  · exact False.elim (hKind hk)
  · cases hSome

private theorem reconcileWorkload_specRank_pos {cfg : ClusterConfig} {d : DesiredWorkload}
    {s : ClusterState} {wl : WorkloadItem}
    (hWf : CoreStoreWF cfg s)
    (hDName : d.name = cfg.workloadName)
    (hSWlSpec : s.workload.spec = d.spec)
    (hWlName : wl.name = d.name)
    (hWlSpec : wl.spec = d.spec)
    (hRank : 0 < workloadSpecRank d s.units) :
    ∃ act rest,
      reconcileWorkload { tenant := s.tenant, workload := wl, units := s.units } = .ok (act :: rest) ∧
      act.kind ≠ .updateStatus ∧
      (applyWorkloadAction s act).isSome = true := by
  obtain ⟨hTen, _, _, _, hStoreWlSpec, hnd, hUnitsWf⟩ := hWf
  have hLab : isLabel s.tenant = true := by rw [hTen]; exact cfg.validTenant
  have hSub : isSubdomain wl.name = true := by rw [hWlName, hDName]; exact cfg.validName
  have hVT : validUnitTemplate wl.spec.template = true := by
    rw [hWlSpec, ← hSWlSpec]
    exact hStoreWlSpec.2.1
  have hOwn : ∀ u, u ∈ s.units → u.spec.owner = [qualifiedWorkload, wl.name] := by
    intro u hu
    rw [hWlName, hDName]
    exact (hUnitsWf u hu).2.2.1
  have hp := collectOwnedUnits_props wl.name s.units hnd hOwn
  have hRecEq :
      reconcileWorkload { tenant := s.tenant, workload := wl, units := s.units } =
      .ok (wlUnitActs s.tenant wl (collectOwnedUnits wl.name s.units) ++
           wlDeleteActs s.tenant wl (collectOwnedUnits wl.name s.units) ++
           wlStatusActs s.tenant wl (collectOwnedUnits wl.name s.units)
             (!(wlUnitActs s.tenant wl (collectOwnedUnits wl.name s.units)).isEmpty ||
              !(wlDeleteActs s.tenant wl (collectOwnedUnits wl.name s.units)).isEmpty)) := by
    unfold reconcileWorkload
    simp only [hLab, hSub, hVT, Bool.not_true, Bool.false_eq_true, ite_false]
  cases huActs : wlUnitActs s.tenant wl (collectOwnedUnits wl.name s.units) with
  | cons act tl =>
    have huActs' := huActs
    unfold wlUnitActs at huActs'
    dsimp only at huActs'
    obtain ⟨i, _, hiAct⟩ := filterMap_cons_head _ _ act tl huActs'
    have hRecCons : reconcileWorkload { tenant := s.tenant, workload := wl, units := s.units } =
        .ok (act :: (tl ++ wlDeleteActs s.tenant wl (collectOwnedUnits wl.name s.units) ++
          wlStatusActs s.tenant wl (collectOwnedUnits wl.name s.units)
            (!(act :: tl).isEmpty || !(wlDeleteActs s.tenant wl (collectOwnedUnits wl.name s.units)).isEmpty))) := by
      rw [hRecEq, huActs]
      simp only [List.cons_append]
    refine ⟨act, _, hRecCons, ?_, ?_⟩
    · unfold wlUnitAction at hiAct
      dsimp only at hiAct
      cases hF : findUnit (collectOwnedUnits wl.name s.units) (unitName wl.name i) with
      | none =>
        simp only [hF] at hiAct; cases hiAct
        intro h; cases h
      | some existing =>
        simp only [hF] at hiAct
        split at hiAct
        · cases hiAct
          split <;> (intro h; cases h)
        · cases hiAct
    · unfold wlUnitAction at hiAct
      dsimp only at hiAct
      rw [hp.1] at hiAct
      cases hF : findUnit s.units (unitName wl.name i) with
      | none =>
        simp only [hF] at hiAct; cases hiAct
        unfold applyWorkloadAction
        simp only [beq_self_eq_true, ite_true, hF, Option.isSome]
      | some existing =>
        simp only [hF] at hiAct
        have hExRevPos : 1 ≤ existing.revision := (hUnitsWf existing (findUnit_mem hF).1).1
        have hExNe0 : (existing.revision == 0) = false := nat_beq_zero_false hExRevPos
        have hExEq : (existing.revision != existing.revision) = false := nat_bne_self_false existing.revision
        cases hM : unitOwnedSpecMatches
            (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
              wl.spec.refs none) existing.spec
        · simp only [hM, Bool.not_false, ite_true] at hiAct
          cases hRet : hasRetiredUnitOwnedFields
              (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
                wl.spec.refs none) existing.spec
          · simp only [hRet, Bool.false_eq_true, ite_false] at hiAct
            cases hiAct
            unfold applyWorkloadAction
            simp only [hExNe0, Bool.false_eq_true, ite_false, hF, hExEq, Option.isSome]
          · simp only [hRet, ite_true] at hiAct
            cases hiAct
            unfold applyWorkloadAction
            simp only [hExNe0, Bool.false_eq_true, ite_false, hF, hExEq, Option.isSome]
        · simp only [hM, Bool.not_true, Bool.false_eq_true, ite_false] at hiAct
          cases hiAct
  | nil =>
    cases hdActs : wlDeleteActs s.tenant wl (collectOwnedUnits wl.name s.units) with
    | cons act tl =>
      have hdActs' := hdActs
      unfold wlDeleteActs at hdActs'
      dsimp only at hdActs'
      obtain ⟨u, huOwn, huAct⟩ := filterMap_cons_head _ _ act tl hdActs'
      have huMem : u ∈ s.units := (hp.2.1 u).mp huOwn
      have hFind : findUnit s.units u.name = some u := findUnit_of_mem_nodup hnd huMem
      cases hIn : ((List.range wl.spec.replicas).map (unitName wl.name)).any (fun n => n == u.name)
      · simp only [hIn, Bool.false_eq_true, ite_false] at huAct
        cases huAct
        let delAct : Action := {
          kind := .delete, tenant := s.tenant,
          object := { group := groupWork, kind := kindUnit, name := u.name },
          expectedRev := u.revision, specLeafPaths := [], unitSpec := none,
          placement := none, workloadStatus := none, statusOps := []
        }
        have hRecCons : reconcileWorkload { tenant := s.tenant, workload := wl, units := s.units } =
            .ok (delAct :: (tl ++ wlStatusActs s.tenant wl (collectOwnedUnits wl.name s.units)
              (!([] : List Action).isEmpty || !(delAct :: tl).isEmpty))) := by
          rw [hRecEq, huActs, hdActs]
          simp only [List.nil_append, List.cons_append, delAct]
        refine ⟨delAct, _, hRecCons, (fun h => by cases h), ?_⟩
        unfold applyWorkloadAction
        simp only [delAct, hFind, nat_bne_self_false u.revision, Bool.false_eq_true, ite_false, Option.isSome]
      · simp only [hIn, ite_true] at huAct
        cases huAct
    | nil =>
      exfalso
      have hPos : 0 < badDesiredCount d s.units ∨ 0 < surplusCount d s.units := by
        have hRetLe := retiredDesiredCount_le_badDesiredCount d s.units
        unfold workloadSpecRank at hRank
        omega
      rcases hPos with hBadPos | hSurPos
      · obtain ⟨i, hiRange, hiBad⟩ := exists_of_filter_length_pos (List.range d.spec.replicas) _ hBadPos
        have hiRangeWl : i ∈ List.range wl.spec.replicas := by rw [hWlSpec]; exact hiRange
        unfold wlUnitActs at huActs
        dsimp only at huActs
        have hNone := (filterMap_nil_iff _ _).mp huActs i hiRangeWl
        unfold wlUnitAction at hNone
        dsimp only at hNone
        rw [hp.1, hWlName] at hNone
        cases hF : findUnit s.units (unitName d.name i) with
        | none =>
          simp only [hF] at hNone; cases hNone
        | some existing =>
          simp only [hF] at hNone
          have hExOwn : existing.spec.owner = [qualifiedWorkload, d.name] := by
            rw [hDName]
            exact (hUnitsWf existing (findUnit_mem hF).1).2.2.1
          unfold unitMatchesDesired at hiBad
          simp only [hF, hExOwn, beq_self_eq_true, Bool.true_and] at hiBad
          have hMis : unitOwnedSpecMatches (desiredUnitSpecOf d) existing.spec = false := by
            cases hM : unitOwnedSpecMatches (desiredUnitSpecOf d) existing.spec
            · rfl
            · rw [hM] at hiBad; cases hiBad
          have hMisWl : unitOwnedSpecMatches
              (unitSpecFromTemplate [qualifiedWorkload, d.name] wl.spec.template
                wl.spec.refs none) existing.spec = false := by
            rw [hWlSpec]
            exact hMis
          simp only [hMisWl, Bool.not_false, ite_true] at hNone
          cases hNone
      · obtain ⟨u, huMem, huSur⟩ := exists_of_filter_length_pos s.units (isSurplusUnit d) hSurPos
        have huOwn : u ∈ collectOwnedUnits wl.name s.units := (hp.2.1 u).mpr huMem
        unfold wlDeleteActs at hdActs
        dsimp only at hdActs
        have hNone := (filterMap_nil_iff _ _).mp hdActs u huOwn
        unfold isSurplusUnit desiredUnitNames at huSur
        simp only [Bool.and_eq_true, Bool.not_eq_true'] at huSur
        have hNotIn : ((List.range wl.spec.replicas).map (unitName wl.name)).any (fun n => n == u.name) = false := by
          rw [hWlSpec, hWlName]
          exact huSur.2
        simp only [hNotIn, Bool.false_eq_true, ite_false] at hNone
        cases hNone

private theorem reconcileWorkload_specRank_zero {cfg : ClusterConfig} {d : DesiredWorkload}
    {s : ClusterState} {wl : WorkloadItem}
    (hWf : CoreStoreWF cfg s)
    (hDName : d.name = cfg.workloadName)
    (hSWlSpec : s.workload.spec = d.spec)
    (hWlName : wl.name = d.name)
    (hWlGen : wl.generation = d.generation)
    (hWlSpec : wl.spec = d.spec)
    (hRank0 : workloadSpecRank d s.units = 0) :
    wlUnitActs s.tenant wl (collectOwnedUnits wl.name s.units) = [] ∧
    wlDeleteActs s.tenant wl (collectOwnedUnits wl.name s.units) = [] ∧
    reconcileWorkload { tenant := s.tenant, workload := wl, units := s.units } =
      .ok (wlStatusActs s.tenant wl (collectOwnedUnits wl.name s.units) false) ∧
    (wlStatusActs s.tenant wl (collectOwnedUnits wl.name s.units) false =
      if !wl.hasStatus || !workloadStatusMatches (targetWlStatus d s.units) wl.status then
        [{ kind := .updateStatus, tenant := s.tenant,
           object := { group := groupWork, kind := kindWorkload, name := wl.name },
           expectedRev := wl.revision, specLeafPaths := [], unitSpec := none,
           placement := none, workloadStatus := some (targetWlStatus d s.units), statusOps := [] }]
      else []) := by
  obtain ⟨hTen, _, _, _, hStoreWlSpec, hnd, hUnitsWf⟩ := hWf
  have hLab : isLabel s.tenant = true := by rw [hTen]; exact cfg.validTenant
  have hSub : isSubdomain wl.name = true := by rw [hWlName, hDName]; exact cfg.validName
  have hVT : validUnitTemplate wl.spec.template = true := by
    rw [hWlSpec, ← hSWlSpec]
    exact hStoreWlSpec.2.1
  have hOwn : ∀ u, u ∈ s.units → u.spec.owner = [qualifiedWorkload, wl.name] := by
    intro u hu
    rw [hWlName, hDName]
    exact (hUnitsWf u hu).2.2.1
  have hp := collectOwnedUnits_props wl.name s.units hnd hOwn
  have hBad0 : badDesiredCount d s.units = 0 := by unfold workloadSpecRank at hRank0; omega
  have hSur0 : surplusCount d s.units = 0 := by unfold workloadSpecRank at hRank0; omega
  have hUActs : wlUnitActs s.tenant wl (collectOwnedUnits wl.name s.units) = [] := by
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
    unfold unitMatchesDesired at hMatch
    cases hF : findUnit s.units (unitName d.name i) with
    | none => simp only [hF] at hMatch; cases hMatch
    | some existing =>
      simp only [hF, Bool.and_eq_true] at hMatch
      have hSpecM : unitOwnedSpecMatches
          (unitSpecFromTemplate [qualifiedWorkload, d.name] wl.spec.template
            wl.spec.refs none) existing.spec = true := by
        rw [hWlSpec]
        exact hMatch.2
      unfold wlUnitAction
      dsimp only
      rw [hp.1, hWlName, hF]
      simp only [hSpecM, Bool.not_true, Bool.false_eq_true, ite_false]
  have hDActs : wlDeleteActs s.tenant wl (collectOwnedUnits wl.name s.units) = [] := by
    unfold wlDeleteActs
    dsimp only
    apply (filterMap_nil_iff _ _).mpr
    intro u huOwn
    have huMem : u ∈ s.units := (hp.2.1 u).mp huOwn
    have huNotSur := (filter_length_zero_iff _ _).mp hSur0 u huMem
    have huOwner : u.spec.owner = [qualifiedWorkload, d.name] := by
      rw [hDName]
      exact (hUnitsWf u huMem).2.2.1
    unfold isSurplusUnit desiredUnitNames at huNotSur
    simp only [huOwner, beq_self_eq_true, Bool.true_and] at huNotSur
    have hIn : ((List.range wl.spec.replicas).map (unitName wl.name)).any (fun n => n == u.name) = true := by
      rw [hWlSpec, hWlName]
      cases ha : ((List.range d.spec.replicas).map (unitName d.name)).any (fun n => n == u.name)
      · rw [ha] at huNotSur; cases huNotSur
      · rfl
    simp only [hIn, ite_true]
  have hRec : reconcileWorkload { tenant := s.tenant, workload := wl, units := s.units } =
      .ok (wlStatusActs s.tenant wl (collectOwnedUnits wl.name s.units) false) := by
    unfold reconcileWorkload
    simp only [hLab, hSub, hVT, Bool.not_true, Bool.false_eq_true, ite_false,
      hUActs, hDActs, List.isEmpty_nil, Bool.or_self, List.nil_append]
  have hSt : wlStatusActs s.tenant wl (collectOwnedUnits wl.name s.units) false =
      if !wl.hasStatus || !workloadStatusMatches (targetWlStatus d s.units) wl.status then
        [{ kind := .updateStatus, tenant := s.tenant,
           object := { group := groupWork, kind := kindWorkload, name := wl.name },
           expectedRev := wl.revision, specLeafPaths := [], unitSpec := none,
           placement := none, workloadStatus := some (targetWlStatus d s.units), statusOps := [] }]
      else [] := by
    unfold wlStatusActs
    dsimp only
    rw [wlDesiredStatus_eq_target hWlName hWlGen hWlSpec]
  exact ⟨hUActs, hDActs, hRec, hSt⟩

private def workloadDesiredStableCore (cfg : ClusterConfig) (d : DesiredWorkload) (s : ClusterState) : Prop :=
  CoreStoreWF cfg s ∧
  s.workload.name = d.name ∧
  s.workload.generation = d.generation ∧
  s.workload.spec = d.spec ∧
  d.name = cfg.workloadName

private theorem wlStatusBad_eq_zero_of_target {cfg : ClusterConfig} {d : DesiredWorkload}
    {s : ClusterState}
    (hDes : workloadDesiredStableCore cfg d s)
    (hRank0 : workloadSpecRank d s.units = 0)
    (hHas : s.workload.hasStatus = true)
    (hStat : s.workload.status = targetWlStatus d s.units) :
    wlStatusBad s = 0 := by
  obtain ⟨hWf, hName, hGen, hSpec, hDName⟩ := hDes
  have hZ := reconcileWorkload_specRank_zero hWf hDName hSpec hName hGen hSpec hRank0
  have hSettled : workloadStatusSettled s = true := by
    unfold workloadStatusSettled
    dsimp only
    rw [hZ.1, hZ.2.1]
    simp only [List.isEmpty_nil, Bool.not_true, Bool.or_self, hZ.2.2.2,
      hHas, hStat, workloadStatusMatches_target, Bool.false_eq_true, ite_false]
  unfold wlStatusBad
  simp only [hSettled, ite_true]

private theorem wlRecomputeAction_preserves_statusTarget {tenant : String} {wl : WorkloadItem}
    {act act' : Action} {s : ClusterState} {st0 : WorkloadStatus}
    (hAct : act.kind = .updateStatus → act.workloadStatus = some st0)
    (hRec : wlRecomputeAction tenant wl act s = some act') :
    act'.kind = .updateStatus → act'.workloadStatus = some st0 := by
  unfold wlRecomputeAction at hRec
  dsimp only at hRec
  cases hk : act.kind <;> simp only [hk] at hRec
  · cases hF : findUnit s.units act.object.name with
    | none => simp only [hF] at hRec; cases hRec; intro h; cases h
    | some cur =>
      simp only [hF] at hRec
      split at hRec
      · cases hRec
      · cases hRec; intro h; cases h
  · cases hF : findUnit s.units act.object.name with
    | none => simp only [hF] at hRec; cases hRec
    | some cur =>
      simp only [hF] at hRec
      split at hRec
      · cases hRec
      · cases hRec; intro h; cases h
  · cases hF : findUnit s.units act.object.name with
    | none => simp only [hF] at hRec; cases hRec
    | some cur =>
      simp only [hF] at hRec
      split at hRec
      · cases hRec; intro h; cases h
      · cases hRec
  · split at hRec
    · cases hRec
    · cases hSt : act.workloadStatus with
      | none => simp only [hSt] at hRec; cases hRec
      | some st =>
        simp only [hSt] at hRec
        split at hRec
        · cases hRec
        · cases hRec
          intro _
          change some st = some st0
          rw [← hSt]
          exact hAct hk
  · cases hRec

/-! ### Section 3: Open Workload Convergence (`workload_core_esr_proof`) -/

private def WlEffStep (cfg : ClusterConfig) (b : Nat) (s s' : ClusterState) : Prop :=
  OpenWorkloadNext cfg s s' ∧
  s.faultsStopped = true ∧
  s.envBudget = b ∧
  s'.envBudget = b

private structure WlSilent (s s' : ClusterState) : Prop where
  tenant : s'.tenant = s.tenant
  rev : s'.rev = s.rev
  workload : s'.workload = s.workload
  units : s'.units = s.units
  nodes : s'.nodes = s.nodes
  history : s'.history = s.history
  wlCacheWlRev : s'.wlCacheWlRev = s.wlCacheWlRev
  wlCacheUnitsRev : s'.wlCacheUnitsRev = s.wlCacheUnitsRev
  wlPc : s'.wlPc = s.wlPc
  wlCrashed : s'.wlCrashed = s.wlCrashed
  faultsStopped : s'.faultsStopped = s.faultsStopped
  envBudget : s'.envBudget = s.envBudget

private theorem wlEffStep_cases {cfg : ClusterConfig} {b : Nat} {s s' : ClusterState}
    (h : WlEffStep cfg b s s') :
    WlSilent s s' ∨
    wlRestartStep cfg s s' ∨
    wlSyncWlStep cfg s s' ∨
    wlSyncUnitsStep cfg s s' ∨
    wlStartStep cfg s s' ∨
    wlReadStep cfg s s' ∨
    wlWriteStep cfg s s' := by
  obtain ⟨hNext, hF, hB, hB'⟩ := h
  rcases hNext with hCom | hWl | hPeer
  · rw [commonStep_post_quiescence_eq hF hCom]
    exact Or.inl ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
  · rcases hWl with h1 | h2 | h3 | h4 | h5 | h6 | hFail
    · exact Or.inr (Or.inl h1)
    · exact Or.inr (Or.inr (Or.inl h2))
    · exact Or.inr (Or.inr (Or.inr (Or.inl h3)))
    · exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inl h4))))
    · exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl h5)))))
    · exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr h6)))))
    · have h0 := hFail.1; rw [hF] at h0; cases h0
  · obtain ⟨hFrame, _, hCrashed, hPc, hCW, hCU, _⟩ := hPeer
    have hBudEq : s'.envBudget = s.envBudget := by omega
    obtain ⟨hRev, hWl, hUn, hNd⟩ := peerStoreBudgetFrame_same_budget_freezes_store hFrame hF hBudEq
    obtain ⟨hTen, _, _, _, _, _, hHistStep, _, hFSImp⟩ := hFrame
    have hHist : s'.history = s.history := by
      simp only [hRev, ite_true] at hHistStep
      exact hHistStep
    have hFS' : s'.faultsStopped = s.faultsStopped := by
      rw [hF]
      exact hFSImp hF
    exact Or.inl ⟨hTen, hRev, hWl, hUn, hNd, hHist, hCW, hCU, hPc, hCrashed, hFS', hBudEq⟩

private theorem wlEffStep_store_or_write {cfg : ClusterConfig} {b : Nat} {s s' : ClusterState}
    (h : WlEffStep cfg b s s') :
    (s'.tenant = s.tenant ∧ s'.rev = s.rev ∧ s'.workload = s.workload ∧
     s'.units = s.units ∧ s'.nodes = s.nodes ∧ s'.history = s.history) ∨
    (∃ wl act rest retries sApp,
      s.wlPc = .exec wl act rest retries false ∧
      applyWorkloadAction s act = some sApp ∧
      s' = { sApp with wlPc := wlNextExec wl rest }) := by
  rcases wlEffStep_cases h with hSil | h1 | h2 | h3 | h4 | h5 | h6
  · exact Or.inl ⟨hSil.tenant, hSil.rev, hSil.workload, hSil.units, hSil.nodes, hSil.history⟩
  · obtain ⟨_, _, rfl⟩ := h1
    exact Or.inl ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩
  · obtain ⟨_, _, _, _, rfl⟩ := h2
    exact Or.inl ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩
  · obtain ⟨_, _, _, _, rfl⟩ := h3
    exact Or.inl ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩
  · obtain ⟨_, _, _, rfl⟩ := h4
    exact Or.inl ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩
  · rcases h5 with ⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩ <;>
      exact Or.inl ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩
  · obtain ⟨_, wl, act, rest, retries, hPcEq, hBody⟩ := h6
    cases hApp : applyWorkloadAction s act with
    | some sApp =>
      simp only [hApp] at hBody
      exact Or.inr ⟨wl, act, rest, retries, sApp, hPcEq, hApp, hBody⟩
    | none =>
      simp only [hApp] at hBody
      split at hBody <;> (subst hBody; exact Or.inl ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩)

private structure WlBaseInv (cfg : ClusterConfig) (d : DesiredWorkload) (b : Nat)
    (s : ClusterState) : Prop where
  openInv : OpenWlInv cfg s
  des : workloadDesiredStableCore cfg d s
  faults : s.faultsStopped = true
  bud : s.envBudget = b

private theorem wlEffStep_preserves_baseInv {cfg : ClusterConfig} {d : DesiredWorkload} {b : Nat}
    {s s' : ClusterState} (hSt : WlEffStep cfg b s s') (hI : WlBaseInv cfg d b s) :
    WlBaseInv cfg d b s' := by
  have hOpen' := openWorkloadNext_preserves_openWlInv hI.openInv hSt.1
  have hF' := (openWorkloadNext_post_quiescence_flags hI.faults hSt.1).1
  have hDes' : workloadDesiredStableCore cfg d s' := by
    obtain ⟨_, hName, hGen, hSpec, hDName⟩ := hI.des
    rcases wlEffStep_store_or_write hSt with ⟨_, _, hWlEq, _, _, _⟩ | ⟨_, act, _, _, sApp, _, hApp, rfl⟩
    · exact ⟨hOpen'.1, by rw [hWlEq]; exact hName, by rw [hWlEq]; exact hGen, by rw [hWlEq]; exact hSpec, hDName⟩
    · by_cases hUpd : act.kind = .updateStatus
      · unfold applyWorkloadAction at hApp
        simp only [hUpd] at hApp
        cases hStOpt : act.workloadStatus with
        | none => simp only [hStOpt] at hApp; cases hApp
        | some st =>
          simp only [hStOpt] at hApp
          split at hApp
          · cases hApp
          · cases hApp
            exact ⟨hOpen'.1, hName, hGen, hSpec, hDName⟩
      · have hWlEq := applyWorkloadAction_workload_eq_of_ne_updateStatus hUpd hApp
        exact ⟨hOpen'.1, by change sApp.workload.name = d.name; rw [hWlEq]; exact hName,
          by change sApp.workload.generation = d.generation; rw [hWlEq]; exact hGen,
          by change sApp.workload.spec = d.spec; rw [hWlEq]; exact hSpec, hDName⟩
  exact ⟨hOpen', hDes', hF', hSt.2.2.2⟩

private structure WlRunInv (cfg : ClusterConfig) (d : DesiredWorkload) (b : Nat)
    (s : ClusterState) : Prop where
  base : WlBaseInv cfg d b s
  run : s.wlCrashed = false

private theorem wlEffStep_preserves_runInv {cfg : ClusterConfig} {d : DesiredWorkload} {b : Nat}
    {s s' : ClusterState} (hSt : WlEffStep cfg b s s') (hI : WlRunInv cfg d b s) :
    WlRunInv cfg d b s' :=
  ⟨wlEffStep_preserves_baseInv hSt hI.base,
   (openWorkloadNext_post_quiescence_flags hI.base.faults hSt.1).2.1 hI.run⟩

private def WlHistoryDesiredFrom (d : DesiredWorkload) (p0 : Nat) (s : ClusterState) : Prop :=
  baseRev s ≤ p0 ∧ p0 ≤ s.rev ∧
  ∀ r, p0 ≤ r → r ≤ s.rev →
    (snapAt s r).workload.name = d.name ∧
    (snapAt s r).workload.generation = d.generation ∧
    (snapAt s r).workload.spec = d.spec

private theorem wlEffStep_preserves_historyDesired {cfg : ClusterConfig} {d : DesiredWorkload}
    {b p0 : Nat} {s s' : ClusterState}
    (hSt : WlEffStep cfg b s s') (hI : WlRunInv cfg d b s)
    (hHD : WlHistoryDesiredFrom d p0 s) :
    WlHistoryDesiredFrom d p0 s' := by
  have hI' := wlEffStep_preserves_runInv hSt hI
  refine snapHistory_preserved (P := fun sn =>
      sn.workload.name = d.name ∧ sn.workload.generation = d.generation ∧ sn.workload.spec = d.spec)
    hI.base.openInv.2.1 hI'.base.openInv.2.1 hHD.1 hHD.2.1 hHD.2.2 ?_
  rcases wlEffStep_store_or_write hSt with ⟨_, hRev, _, _, _, hH⟩ | ⟨_, _, _, _, sApp, _, hApp, rfl⟩
  · exact Or.inl ⟨hRev, hH⟩
  · obtain ⟨hRev', hHist', _⟩ := applyWorkloadAction_props hApp
    have hDes' := hI'.base.des
    refine Or.inr ⟨hRev', ?_, ⟨hDes'.2.1, hDes'.2.2.1, hDes'.2.2.2.1⟩⟩
    change sApp.history = s.history ++ [(sApp.rev, currentStoreSnap sApp)]
    rw [hRev']
    exact hHist'

private structure WlS1aInv (cfg : ClusterConfig) (d : DesiredWorkload) (b p0 : Nat)
    (s : ClusterState) : Prop where
  runInv : WlRunInv cfg d b s
  histDes : WlHistoryDesiredFrom d p0 s
  cacheWl : p0 ≤ s.wlCacheWlRev

private theorem wlEffStep_preserves_s1aInv {cfg : ClusterConfig} {d : DesiredWorkload}
    {b p0 : Nat} {s s' : ClusterState}
    (hSt : WlEffStep cfg b s s') (hI : WlS1aInv cfg d b p0 s) :
    WlS1aInv cfg d b p0 s' :=
  ⟨wlEffStep_preserves_runInv hSt hI.runInv,
   wlEffStep_preserves_historyDesired hSt hI.runInv hI.histDes,
   Nat.le_trans hI.cacheWl (openWorkloadNext_post_quiescence_flags hI.runInv.base.faults hSt.1).2.2.1⟩

private def wlPcDesiredCurrent (d : DesiredWorkload) (s : ClusterState) : Prop :=
  match s.wlPc with
  | .idle => True
  | .readingUnits wl => wl.name = d.name ∧ wl.generation = d.generation ∧ wl.spec = d.spec
  | .exec wl _ _ _ _ => wl.name = d.name ∧ wl.generation = d.generation ∧ wl.spec = d.spec

private structure WlS1bInv (cfg : ClusterConfig) (d : DesiredWorkload) (b p0 : Nat)
    (s : ClusterState) : Prop where
  s1a : WlS1aInv cfg d b p0 s
  pcCur : wlPcDesiredCurrent d s

private theorem wlEffStep_preserves_s1bInv {cfg : ClusterConfig} {d : DesiredWorkload}
    {b p0 : Nat} {s s' : ClusterState}
    (hSt : WlEffStep cfg b s s') (hI : WlS1bInv cfg d b p0 s) :
    WlS1bInv cfg d b p0 s' := by
  refine ⟨wlEffStep_preserves_s1aInv hSt hI.s1a, ?_⟩
  have hCur := hI.pcCur
  rcases openWorkloadNext_post_quiescence_wlPc_cases hI.s1a.runInv.base.faults hSt.1 with
      hEq | hStart | hRead | hWrite
  · unfold wlPcDesiredCurrent at hCur ⊢
    rw [hEq]
    exact hCur
  · obtain ⟨_, _, _, rfl⟩ := hStart
    exact hI.s1a.histDes.2.2 s.wlCacheWlRev hI.s1a.cacheWl hI.s1a.runInv.base.openInv.2.2.2.1.1.2
  · rcases hRead with ⟨_, wl, hPcEq, rfl⟩ | ⟨_, wl, act, rest, retries, hPcEq, rfl⟩
    · unfold wlPcDesiredCurrent at hCur
      rw [hPcEq] at hCur
      unfold wlPcDesiredCurrent
      dsimp only
      cases reconcileWorkload { tenant := s.tenant, workload := wl, units := wlCacheUnits s } with
      | error _ => trivial
      | ok acts =>
        cases acts with
        | nil => trivial
        | cons _ _ => exact hCur
    · unfold wlPcDesiredCurrent at hCur
      rw [hPcEq] at hCur
      unfold wlPcDesiredCurrent
      dsimp only
      cases wlRecomputeAction s.tenant wl act s with
      | some _ => exact hCur
      | none =>
        cases rest with
        | nil => trivial
        | cons _ _ => exact hCur
  · obtain ⟨_, wl, act, rest, retries, hPcEq, hBody⟩ := hWrite
    unfold wlPcDesiredCurrent at hCur
    rw [hPcEq] at hCur
    cases hApp : applyWorkloadAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      unfold wlPcDesiredCurrent
      dsimp only
      cases rest with
      | nil => trivial
      | cons _ _ => exact hCur
    | none =>
      simp only [hApp] at hBody
      split at hBody
      · subst hBody
        unfold wlPcDesiredCurrent
        dsimp only
        cases rest with
        | nil => trivial
        | cons _ _ => exact hCur
      · subst hBody
        unfold wlPcDesiredCurrent
        dsimp only [decideRetry]
        by_cases hlt : retries < maxImmediateRetries
        · simp only [hlt, ite_true]
          exact hCur
        · simp only [hlt, ite_false]

private theorem wlEffStep_s1b_specRank_dichotomy {cfg : ClusterConfig} {d : DesiredWorkload}
    {b p0 : Nat} {s s' : ClusterState}
    (hSt : WlEffStep cfg b s s') (hI : WlS1bInv cfg d b p0 s) :
    (s'.units = s.units ∧
      ((s'.rev = s.rev ∧ s'.history = s.history) ∨
       (s'.rev = s.rev + 1 ∧ s'.history = s.history ++ [(s'.rev, currentStoreSnap s')]))) ∨
    workloadSpecRank d s'.units < workloadSpecRank d s.units := by
  rcases wlEffStep_store_or_write hSt with ⟨_, hRev, _, hUn, _, hH⟩ | ⟨wl, act, rest, retries, sApp, hPcEq, hApp, rfl⟩
  · exact Or.inl ⟨hUn, Or.inl ⟨hRev, hH⟩⟩
  · by_cases hUpd : act.kind = .updateStatus
    · have hUn := applyWorkloadAction_units_eq_of_updateStatus hUpd hApp
      obtain ⟨hRev', hHist', _⟩ := applyWorkloadAction_props hApp
      refine Or.inl ⟨hUn, Or.inr ⟨hRev', ?_⟩⟩
      change sApp.history = s.history ++ [(sApp.rev, currentStoreSnap sApp)]
      rw [hRev']
      exact hHist'
    · have hCur := hI.pcCur
      unfold wlPcDesiredCurrent at hCur
      rw [hPcEq] at hCur
      have hOpen := hI.s1a.runInv.base.openInv
      have hWlPc := hOpen.2.2.2.2
      unfold WlPcWellFormed at hWlPc
      rw [hPcEq] at hWlPc
      have hLt := applyWorkloadAction_specRank_lt
        hOpen.1 hOpen.2.1 hOpen.2.2.1
        hI.s1a.runInv.base.des.2.2.2.2 hCur.1 hCur.2.2 hWlPc.2.2.1 hUpd hApp
      exact Or.inr hLt

private structure WlS2StepInv0 (cfg : ClusterConfig) (d : DesiredWorkload) (b p0 m : Nat)
    (u0 : List UnitItem) (p' : Nat) (s : ClusterState) : Prop where
  s1b : WlS1bInv cfg d b p0 s
  rankEq : workloadSpecRank d s.units = m + 1
  unitsEq : s.units = u0
  unitsFrz : UnitsHistoryFrozenFrom u0 p' s

private structure WlS2StepInv1 (cfg : ClusterConfig) (d : DesiredWorkload) (b p0 m : Nat)
    (u0 : List UnitItem) (p' : Nat) (s : ClusterState) : Prop where
  i0 : WlS2StepInv0 cfg d b p0 m u0 p' s
  cacheU : p' ≤ s.wlCacheUnitsRev

private theorem wl_s2_step_rank_lt {cfg : ClusterConfig} {d : DesiredWorkload}
    {b p0 : Nat} {tr : Trace ClusterState}
    (hEff : always (liftAction (WlEffStep cfg b)) tr)
    (hWFSyncU : weakFairness (wlSyncUnitsStep cfg) tr)
    (hWFStart : weakFairness (wlStartStep cfg) tr)
    (hWFRead : weakFairness (wlReadStep cfg) tr)
    (hWFWrite : weakFairness (wlWriteStep cfg) tr)
    (m : Nat) :
    leadsTo
      (liftState (fun s => WlS1bInv cfg d b p0 s ∧ workloadSpecRank d s.units = m + 1))
      (liftState (fun s =>
        (WlS1bInv cfg d b p0 s ∧ workloadSpecRank d s.units = 0) ∨
        (WlS1bInv cfg d b p0 s ∧ workloadSpecRank d s.units < m + 1))) tr := by
  intro k hAtK
  let t := suffix tr k
  let s0 := t 0
  let u0 := s0.units
  let p' := s0.rev
  let esc : ClusterState → Prop := fun s => WlS1bInv cfg d b p0 s ∧ workloadSpecRank d s.units < m + 1
  let inv0 := WlS2StepInv0 cfg d b p0 m u0 p'
  let inv1 := WlS2StepInv1 cfg d b p0 m u0 p'
  let inv2 : ClusterState → Prop := fun s => inv1 s ∧ s.wlPc = .idle
  let inv3 : ClusterState → Prop := fun s => inv1 s ∧ ∃ wl, s.wlPc = .readingUnits wl
  let inv4 : ClusterState → Prop := fun s =>
    inv1 s ∧ ∃ wl act rest retries,
      s.wlPc = .exec wl act rest retries false ∧
      act.kind ≠ .updateStatus ∧
      (applyWorkloadAction s act).isSome = true
  have hEffT : always (liftAction (WlEffStep cfg b)) t := always_suffix hEff k
  have hInv0Safe : ∀ s s', WlEffStep cfg b s s' → inv0 s → inv0 s' ∨ esc s' := by
    intro s s' hSt h0
    have hI' := wlEffStep_preserves_s1bInv hSt h0.s1b
    rcases wlEffStep_s1b_specRank_dichotomy hSt h0.s1b with ⟨hUnEq, hStepH⟩ | hLt
    · have hFrz' : UnitsHistoryFrozenFrom u0 p' s' := by
        refine snapHistory_preserved (P := fun sn => sn.units = u0)
          h0.s1b.s1a.runInv.base.openInv.2.1 hI'.s1a.runInv.base.openInv.2.1
          h0.unitsFrz.1 h0.unitsFrz.2.1 h0.unitsFrz.2.2 ?_
        rcases hStepH with hSame | ⟨hRev', hH'⟩
        · exact Or.inl hSame
        · exact Or.inr ⟨hRev', hH', by change s'.units = u0; rw [hUnEq]; exact h0.unitsEq⟩
      exact Or.inl ⟨hI', by rw [hUnEq]; exact h0.rankEq, by rw [hUnEq]; exact h0.unitsEq, hFrz'⟩
    · exact Or.inr ⟨hI', by rw [← h0.rankEq]; exact hLt⟩
  have hInv1Safe : ∀ s s', WlEffStep cfg b s s' → inv1 s → inv1 s' ∨ esc s' := by
    intro s s' hSt h1
    rcases hInv0Safe s s' hSt h1.i0 with h0' | hEsc
    · exact Or.inl ⟨h0', Nat.le_trans h1.cacheU
        (openWorkloadNext_post_quiescence_flags h1.i0.s1b.s1a.runInv.base.faults hSt.1).2.2.2⟩
    · exact Or.inr hEsc
  have hInv1CacheUnits : ∀ s, inv1 s → wlCacheUnits s = s.units := by
    intro s h1
    have hLeRev := h1.i0.s1b.s1a.runInv.base.openInv.2.2.2.1.2.2
    have hEq := h1.i0.unitsFrz.2.2 s.wlCacheUnitsRev h1.cacheU hLeRev
    unfold wlCacheUnits
    rw [hEq, h1.i0.unitsEq]
  have hS21 : leadsTo (liftState (fun s => inv0 s ∧ p' ≤ s.rev))
      (liftState (fun s => inv1 s ∨ esc s)) t :=
    leadsTo_weaken (fun _ h => h)
      (fun _ h => by rcases h with ⟨h0, hCU⟩ | hEsc; exact Or.inl ⟨h0, hCU⟩; exact Or.inr hEsc)
      (leadsTo_cache_catchup_or (Step := WlEffStep cfg b) (syncStep := wlSyncUnitsStep cfg)
        (inv := inv0) (esc := esc) (getRev := fun s => s.rev) (getCacheRev := fun s => s.wlCacheUnitsRev) p'
        hInv0Safe
        (fun _ _ hSt _ => openWorkloadNext_rev_le hSt.1)
        (fun _ _ hSt h0 => (openWorkloadNext_post_quiescence_flags h0.s1b.s1a.runInv.base.faults hSt.1).2.2.2)
        (fun _ _ _ hSync _ => by obtain ⟨_, _, hLt, _, rfl⟩ := hSync; exact hLt)
        (fun _ h0 hLt => wlSyncUnitsStep_enabled h0.s1b.s1a.runInv.run hLt)
        hEffT (weakFairness_suffix hWFSyncU k))
  have hS22 : leadsTo (liftState inv1) (liftState (fun s => inv2 s ∨ esc s)) t :=
    leadsTo_wl_drain_to_idle_or (Step := WlEffStep cfg b) (inv := inv1) (esc := esc)
      hInv1Safe
      (fun _ h1 => h1.i0.s1b.s1a.runInv.run)
      (fun _ _ hSt h1 => by
        rcases openWorkloadNext_post_quiescence_wlPc_cases h1.i0.s1b.s1a.runInv.base.faults hSt.1 with
            hc1 | hc2 | hc3 | hc4
        · exact Or.inl hc1
        · exact Or.inr (Or.inl hc2)
        · exact Or.inr (Or.inr (Or.inl hc3))
        · exact Or.inr (Or.inr (Or.inr (Or.inl hc4))))
      hEffT (weakFairness_suffix hWFRead k) (weakFairness_suffix hWFWrite k)
  have hS23 : leadsTo (liftState inv2) (liftState (fun s => inv3 s ∨ esc s)) t := by
    refine wf1_rule (Next := WlEffStep cfg b) (a := wlStartStep cfg) ?_ ?_ ?_ hEffT
      (weakFairness_suffix hWFStart k)
    · intro s s' hSt ⟨h1, hIdle⟩
      rcases hInv1Safe s s' hSt h1 with h1' | hEsc
      · rcases openWorkloadNext_post_quiescence_wlPc_cases h1.i0.s1b.s1a.runInv.base.faults hSt.1 with
            hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨h1', by rw [hEq, hIdle]⟩
        · obtain ⟨_, _, _, rfl⟩ := hStart
          exact Or.inr (Or.inl ⟨h1', wlCacheWl s, rfl⟩)
        · rcases hRead with ⟨_, _, hR, _⟩ | ⟨_, _, _, _, _, hR, _⟩ <;> (rw [hIdle] at hR; cases hR)
        · obtain ⟨_, _, _, _, _, hW, _⟩ := hWrite; rw [hIdle] at hW; cases hW
      · exact Or.inr (Or.inr hEsc)
    · intro s s' hSt hStart ⟨h1, _⟩
      rcases hInv1Safe s s' hSt h1 with h1' | hEsc
      · obtain ⟨_, _, _, rfl⟩ := hStart
        exact Or.inl ⟨h1', wlCacheWl s, rfl⟩
      · exact Or.inr hEsc
    · intro s ⟨h1, hIdle⟩
      have hCU := hInv1CacheUnits s h1
      have hS1a := h1.i0.s1b.s1a
      have hCW := hS1a.histDes.2.2 s.wlCacheWlRev hS1a.cacheWl hS1a.runInv.base.openInv.2.2.2.1.1.2
      have hDes := hS1a.runInv.base.des
      obtain ⟨act, rest, hRec, _, _⟩ := reconcileWorkload_specRank_pos
        hS1a.runInv.base.openInv.1 hDes.2.2.2.2 hDes.2.2.2.1 hCW.1 hCW.2.2 (by rw [h1.i0.rankEq]; omega)
      refine ⟨{ s with wlPc := .readingUnits (wlCacheWl s), lastActor := none, lastRequest := none },
        hS1a.runInv.run, hIdle, ⟨act, rest, ?_⟩, rfl⟩
      unfold wlCacheSnap
      rw [hCU]
      exact hRec
  have hS24 : leadsTo (liftState inv3) (liftState (fun s => inv4 s ∨ esc s)) t := by
    refine wf1_rule (Next := WlEffStep cfg b) (a := wlReadStep cfg) ?_ ?_ ?_ hEffT
      (weakFairness_suffix hWFRead k)
    · intro s s' hSt ⟨h1, wl, hPcEq⟩
      rcases hInv1Safe s s' hSt h1 with h1' | hEsc
      · rcases openWorkloadNext_post_quiescence_wlPc_cases h1.i0.s1b.s1a.runInv.base.faults hSt.1 with
            hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨h1', wl, by rw [hEq, hPcEq]⟩
        · have hId := hStart.2.1; rw [hPcEq] at hId; cases hId
        · rcases hRead with ⟨_, wl1, hR, rfl⟩ | ⟨_, _, _, _, _, hR, _⟩
          · rw [hPcEq] at hR; cases hR
            have hCU := hInv1CacheUnits s h1
            have hCur := h1.i0.s1b.pcCur
            unfold wlPcDesiredCurrent at hCur
            rw [hPcEq] at hCur
            have hBase := h1.i0.s1b.s1a.runInv.base
            obtain ⟨act, rest, hRec, hNeUpd, hSome⟩ := reconcileWorkload_specRank_pos
              hBase.openInv.1 hBase.des.2.2.2.2 hBase.des.2.2.2.1 hCur.1 hCur.2.2 (by rw [h1.i0.rankEq]; omega)
            rw [← hCU] at hRec
            refine Or.inr (Or.inl ⟨h1', wl, act, rest, 0, ?_, hNeUpd, ?_⟩)
            · simp only [hRec, wlNextExec]
            · exact applyWorkloadAction_isSome_of_units_eq (s1 := s) hNeUpd rfl hSome
          · rw [hPcEq] at hR; cases hR
        · obtain ⟨_, _, _, _, _, hW, _⟩ := hWrite; rw [hPcEq] at hW; cases hW
      · exact Or.inr (Or.inr hEsc)
    · intro s s' hSt hRead ⟨h1, wl, hPcEq⟩
      rcases hInv1Safe s s' hSt h1 with h1' | hEsc
      · rcases hRead with ⟨_, wl1, hR, rfl⟩ | ⟨_, _, _, _, _, hR, _⟩
        · rw [hPcEq] at hR; cases hR
          have hCU := hInv1CacheUnits s h1
          have hCur := h1.i0.s1b.pcCur
          unfold wlPcDesiredCurrent at hCur
          rw [hPcEq] at hCur
          have hBase := h1.i0.s1b.s1a.runInv.base
          obtain ⟨act, rest, hRec, hNeUpd, hSome⟩ := reconcileWorkload_specRank_pos
            hBase.openInv.1 hBase.des.2.2.2.2 hBase.des.2.2.2.1 hCur.1 hCur.2.2 (by rw [h1.i0.rankEq]; omega)
          rw [← hCU] at hRec
          refine Or.inl ⟨h1', wl, act, rest, 0, ?_, hNeUpd, ?_⟩
          · simp only [hRec, wlNextExec]
          · exact applyWorkloadAction_isSome_of_units_eq (s1 := s) hNeUpd rfl hSome
        · rw [hPcEq] at hR; cases hR
      · exact Or.inr hEsc
    · intro s ⟨h1, wl, hPcEq⟩
      exact wlReadStep_enabled_reading h1.i0.s1b.s1a.runInv.run hPcEq
  have hS25 : leadsTo (liftState inv4) (liftState esc) t := by
    refine wf1_rule (Next := WlEffStep cfg b) (a := wlWriteStep cfg) ?_ ?_ ?_ hEffT
      (weakFairness_suffix hWFWrite k)
    · intro s s' hSt ⟨h1, wl, act, rest, retries, hPcEq, hNeUpd, hSome⟩
      rcases hInv1Safe s s' hSt h1 with h1' | hEsc
      · rcases openWorkloadNext_post_quiescence_wlPc_cases h1.i0.s1b.s1a.runInv.base.faults hSt.1 with
            hEq | hStart | hRead | hWrite
        · have hUnEq : s'.units = s.units := by rw [h1'.i0.unitsEq, h1.i0.unitsEq]
          exact Or.inl ⟨h1', wl, act, rest, retries, by rw [hEq, hPcEq], hNeUpd,
            applyWorkloadAction_isSome_of_units_eq hNeUpd hUnEq hSome⟩
        · have hId := hStart.2.1; rw [hPcEq] at hId; cases hId
        · rcases hRead with ⟨_, _, hR, _⟩ | ⟨_, _, _, _, _, hR, _⟩ <;> (rw [hPcEq] at hR; cases hR)
        · obtain ⟨_, wl1, act1, rest1, retries1, hW, hBody⟩ := hWrite
          rw [hPcEq] at hW; cases hW
          cases hApp : applyWorkloadAction s act with
          | none => rw [hApp] at hSome; cases hSome
          | some sApp =>
            simp only [hApp] at hBody; subst hBody
            have hCur := h1.i0.s1b.pcCur
            unfold wlPcDesiredCurrent at hCur
            rw [hPcEq] at hCur
            have hOpen := h1.i0.s1b.s1a.runInv.base.openInv
            have hWlPc := hOpen.2.2.2.2
            unfold WlPcWellFormed at hWlPc
            rw [hPcEq] at hWlPc
            have hLt := applyWorkloadAction_specRank_lt
              hOpen.1 hOpen.2.1 hOpen.2.2.1
              h1.i0.s1b.s1a.runInv.base.des.2.2.2.2 hCur.1 hCur.2.2 hWlPc.2.2.1 hNeUpd hApp
            exact Or.inr ⟨h1'.i0.s1b, by rw [← h1.i0.rankEq]; exact hLt⟩
      · exact Or.inr hEsc
    · intro s s' hSt hWrite ⟨h1, wl, act, rest, retries, hPcEq, hNeUpd, hSome⟩
      have hI' := wlEffStep_preserves_s1bInv hSt h1.i0.s1b
      obtain ⟨_, wl1, act1, rest1, retries1, hW, hBody⟩ := hWrite
      rw [hPcEq] at hW; cases hW
      cases hApp : applyWorkloadAction s act with
      | none => rw [hApp] at hSome; cases hSome
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        have hCur := h1.i0.s1b.pcCur
        unfold wlPcDesiredCurrent at hCur
        rw [hPcEq] at hCur
        have hOpen := h1.i0.s1b.s1a.runInv.base.openInv
        have hWlPc := hOpen.2.2.2.2
        unfold WlPcWellFormed at hWlPc
        rw [hPcEq] at hWlPc
        have hLt := applyWorkloadAction_specRank_lt
          hOpen.1 hOpen.2.1 hOpen.2.2.1
          h1.i0.s1b.s1a.runInv.base.des.2.2.2.2 hCur.1 hCur.2.2 hWlPc.2.2.1 hNeUpd hApp
        exact ⟨hI', by rw [← h1.i0.rankEq]; exact hLt⟩
    · intro s ⟨h1, wl, act, rest, retries, hPcEq, _, _⟩
      exact wlWriteStep_enabled h1.i0.s1b.s1a.runInv.run hPcEq
  have hChain : leadsTo (liftState (fun s => inv0 s ∧ p' ≤ s.rev)) (liftState esc) t :=
    leadsTo_or_elim
      (leadsTo_or_trans
        (leadsTo_or_trans
          (leadsTo_or_trans hS21 hS22)
          hS23)
        hS24)
      hS25
  have hInit0 : liftState (fun s => inv0 s ∧ p' ≤ s.rev) t :=
    ⟨⟨hAtK.1, hAtK.2, rfl,
      snapHistory_init (P := fun sn => sn.units = u0) hAtK.1.s1a.runInv.base.openInv.2.1 rfl⟩,
     Nat.le_refl _⟩
  have hEv := hChain 0 (by rw [suffix_zero]; exact hInit0)
  rw [suffix_zero] at hEv
  exact eventually_mono (fun _ h => Or.inr h) hEv

private structure WlS2Inv (cfg : ClusterConfig) (d : DesiredWorkload) (b p0 : Nat)
    (s : ClusterState) : Prop where
  s1b : WlS1bInv cfg d b p0 s
  rank0 : workloadSpecRank d s.units = 0

private theorem wlEffStep_s2_units_eq {cfg : ClusterConfig} {d : DesiredWorkload}
    {b p0 : Nat} {s s' : ClusterState}
    (hSt : WlEffStep cfg b s s') (hI : WlS2Inv cfg d b p0 s) :
    s'.units = s.units ∧
    ((s'.rev = s.rev ∧ s'.history = s.history) ∨
     (s'.rev = s.rev + 1 ∧ s'.history = s.history ++ [(s'.rev, currentStoreSnap s')])) := by
  rcases wlEffStep_s1b_specRank_dichotomy hSt hI.s1b with hEq | hLt
  · exact hEq
  · have h0 := hI.rank0; omega

private theorem wlEffStep_preserves_s2Inv {cfg : ClusterConfig} {d : DesiredWorkload}
    {b p0 : Nat} {s s' : ClusterState}
    (hSt : WlEffStep cfg b s s') (hI : WlS2Inv cfg d b p0 s) :
    WlS2Inv cfg d b p0 s' := by
  have hUn := (wlEffStep_s2_units_eq hSt hI).1
  exact ⟨wlEffStep_preserves_s1bInv hSt hI.s1b, by rw [hUn]; exact hI.rank0⟩

private structure WlS2FrozenInv (cfg : ClusterConfig) (d : DesiredWorkload) (b p0 : Nat)
    (u2 : List UnitItem) (p2 : Nat) (s : ClusterState) : Prop where
  s2 : WlS2Inv cfg d b p0 s
  unitsEq : s.units = u2
  unitsFrz : UnitsHistoryFrozenFrom u2 p2 s

private theorem wlEffStep_preserves_s2FrozenInv {cfg : ClusterConfig} {d : DesiredWorkload}
    {b p0 : Nat} {u2 : List UnitItem} {p2 : Nat} {s s' : ClusterState}
    (hSt : WlEffStep cfg b s s') (hI : WlS2FrozenInv cfg d b p0 u2 p2 s) :
    WlS2FrozenInv cfg d b p0 u2 p2 s' := by
  have hS2' := wlEffStep_preserves_s2Inv hSt hI.s2
  obtain ⟨hUnEq, hStepH⟩ := wlEffStep_s2_units_eq hSt hI.s2
  have hFrz' : UnitsHistoryFrozenFrom u2 p2 s' := by
    refine snapHistory_preserved (P := fun sn => sn.units = u2)
      hI.s2.s1b.s1a.runInv.base.openInv.2.1 hS2'.s1b.s1a.runInv.base.openInv.2.1
      hI.unitsFrz.1 hI.unitsFrz.2.1 hI.unitsFrz.2.2 ?_
    rcases hStepH with hSame | ⟨hRev', hH'⟩
    · exact Or.inl hSame
    · exact Or.inr ⟨hRev', hH', by change s'.units = u2; rw [hUnEq]; exact hI.unitsEq⟩
  exact ⟨hS2', by rw [hUnEq]; exact hI.unitsEq, hFrz'⟩

private structure WlS3aInv (cfg : ClusterConfig) (d : DesiredWorkload) (b p0 : Nat)
    (u2 : List UnitItem) (p2 : Nat) (s : ClusterState) : Prop where
  frz : WlS2FrozenInv cfg d b p0 u2 p2 s
  cacheU : p2 ≤ s.wlCacheUnitsRev

private theorem wlEffStep_preserves_s3aInv {cfg : ClusterConfig} {d : DesiredWorkload}
    {b p0 : Nat} {u2 : List UnitItem} {p2 : Nat} {s s' : ClusterState}
    (hSt : WlEffStep cfg b s s') (hI : WlS3aInv cfg d b p0 u2 p2 s) :
    WlS3aInv cfg d b p0 u2 p2 s' :=
  ⟨wlEffStep_preserves_s2FrozenInv hSt hI.frz,
   Nat.le_trans hI.cacheU (openWorkloadNext_post_quiescence_flags hI.frz.s2.s1b.s1a.runInv.base.faults hSt.1).2.2.2⟩

private def wlExecStatusIsTarget (d : DesiredWorkload) (u2 : List UnitItem)
    (s : ClusterState) : Prop :=
  match s.wlPc with
  | .idle => True
  | .readingUnits _ => True
  | .exec _ act rest _ _ =>
    (act.kind = .updateStatus → act.workloadStatus = some (targetWlStatus d u2)) ∧
    (∀ a, a ∈ rest → a.kind = .updateStatus → a.workloadStatus = some (targetWlStatus d u2))

private structure WlS3bInv (cfg : ClusterConfig) (d : DesiredWorkload) (b p0 : Nat)
    (u2 : List UnitItem) (p2 : Nat) (s : ClusterState) : Prop where
  s3a : WlS3aInv cfg d b p0 u2 p2 s
  statusTgt : wlExecStatusIsTarget d u2 s

private theorem wlEffStep_preserves_s3bInv {cfg : ClusterConfig} {d : DesiredWorkload}
    {b p0 : Nat} {u2 : List UnitItem} {p2 : Nat} {s s' : ClusterState}
    (hSt : WlEffStep cfg b s s') (hI : WlS3bInv cfg d b p0 u2 p2 s) :
    WlS3bInv cfg d b p0 u2 p2 s' := by
  refine ⟨wlEffStep_preserves_s3aInv hSt hI.s3a, ?_⟩
  have hTgt := hI.statusTgt
  have hBase := hI.s3a.frz.s2.s1b.s1a.runInv.base
  rcases openWorkloadNext_post_quiescence_wlPc_cases hBase.faults hSt.1 with
      hEq | hStart | hRead | hWrite
  · unfold wlExecStatusIsTarget at hTgt ⊢
    rw [hEq]
    exact hTgt
  · obtain ⟨_, _, _, rfl⟩ := hStart
    trivial
  · rcases hRead with ⟨_, wl, hPcEq, rfl⟩ | ⟨_, wl, act, rest, retries, hPcEq, rfl⟩
    · have hCU : wlCacheUnits s = s.units := by
        have hLe := hBase.openInv.2.2.2.1.2.2
        have hEq := hI.s3a.frz.unitsFrz.2.2 s.wlCacheUnitsRev hI.s3a.cacheU hLe
        unfold wlCacheUnits
        rw [hEq, hI.s3a.frz.unitsEq]
      have hCur := hI.s3a.frz.s2.s1b.pcCur
      unfold wlPcDesiredCurrent at hCur
      rw [hPcEq] at hCur
      have hZ := reconcileWorkload_specRank_zero hBase.openInv.1 hBase.des.2.2.2.2
        hBase.des.2.2.2.1 hCur.1 hCur.2.1 hCur.2.2 hI.s3a.frz.s2.rank0
      have hRec : reconcileWorkload { tenant := s.tenant, workload := wl, units := wlCacheUnits s } =
          .ok (wlStatusActs s.tenant wl (collectOwnedUnits wl.name s.units) false) := by
        rw [hCU]; exact hZ.2.2.1
      unfold wlExecStatusIsTarget
      dsimp only
      rw [hRec, hZ.2.2.2]
      cases hCond : (!wl.hasStatus || !workloadStatusMatches (targetWlStatus d s.units) wl.status)
      · simp only [Bool.false_eq_true, ite_false, wlNextExec]
      · simp only [ite_true, wlNextExec]
        refine ⟨(fun _ => by rw [hI.s3a.frz.unitsEq]), (fun _ ha => by cases ha)⟩
    · unfold wlExecStatusIsTarget at hTgt
      rw [hPcEq] at hTgt
      unfold wlExecStatusIsTarget
      dsimp only
      cases hRec : wlRecomputeAction s.tenant wl act s with
      | some act' =>
        exact ⟨wlRecomputeAction_preserves_statusTarget hTgt.1 hRec, hTgt.2⟩
      | none =>
        cases rest with
        | nil => trivial
        | cons a tl =>
          exact ⟨hTgt.2 a List.mem_cons_self, fun b hb => hTgt.2 b (List.mem_cons_of_mem a hb)⟩
  · obtain ⟨_, wl, act, rest, retries, hPcEq, hBody⟩ := hWrite
    unfold wlExecStatusIsTarget at hTgt
    rw [hPcEq] at hTgt
    cases hApp : applyWorkloadAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      unfold wlExecStatusIsTarget
      dsimp only
      cases rest with
      | nil => trivial
      | cons a tl =>
        exact ⟨hTgt.2 a List.mem_cons_self, fun b hb => hTgt.2 b (List.mem_cons_of_mem a hb)⟩
    | none =>
      simp only [hApp] at hBody
      split at hBody
      · subst hBody
        unfold wlExecStatusIsTarget
        dsimp only
        cases rest with
        | nil => trivial
        | cons a tl =>
          exact ⟨hTgt.2 a List.mem_cons_self, fun b hb => hTgt.2 b (List.mem_cons_of_mem a hb)⟩
      · subst hBody
        unfold wlExecStatusIsTarget
        dsimp only [decideRetry]
        by_cases hlt : retries < maxImmediateRetries
        · simp only [hlt, ite_true]
          exact hTgt
        · simp only [hlt, ite_false]

private theorem wlEffStep_s3b_status_dichotomy {cfg : ClusterConfig} {d : DesiredWorkload}
    {b p0 : Nat} {u2 : List UnitItem} {p2 : Nat} {s s' : ClusterState}
    (hSt : WlEffStep cfg b s s') (hI : WlS3bInv cfg d b p0 u2 p2 s) :
    (s'.tenant = s.tenant ∧ s'.rev = s.rev ∧ s'.workload = s.workload ∧
     s'.units = s.units ∧ s'.nodes = s.nodes ∧ s'.history = s.history) ∨
    wlStatusBad s' = 0 := by
  have hI' := wlEffStep_preserves_s3bInv hSt hI
  rcases wlEffStep_store_or_write hSt with hSame | ⟨wl, act, rest, retries, sApp, hPcEq, hApp, rfl⟩
  · exact Or.inl hSame
  · by_cases hUpd : act.kind = .updateStatus
    · have hTgt := hI.statusTgt
      unfold wlExecStatusIsTarget at hTgt
      rw [hPcEq] at hTgt
      have hStEq : act.workloadStatus = some (targetWlStatus d u2) := hTgt.1 hUpd
      unfold applyWorkloadAction at hApp
      simp only [hUpd, hStEq] at hApp
      split at hApp
      · cases hApp
      · cases hApp
        have hBad0 := wlStatusBad_eq_zero_of_target
          hI'.s3a.frz.s2.s1b.s1a.runInv.base.des hI'.s3a.frz.s2.rank0
          rfl (by change targetWlStatus d u2 = targetWlStatus d s.units; rw [hI.s3a.frz.unitsEq])
        exact Or.inr hBad0
    · exfalso
      have hCur := hI.s3a.frz.s2.s1b.pcCur
      unfold wlPcDesiredCurrent at hCur
      rw [hPcEq] at hCur
      have hBase := hI.s3a.frz.s2.s1b.s1a.runInv.base
      have hOpen := hBase.openInv
      have hWlPc := hOpen.2.2.2.2
      unfold WlPcWellFormed at hWlPc
      rw [hPcEq] at hWlPc
      have hLt := applyWorkloadAction_specRank_lt
        hOpen.1 hOpen.2.1 hOpen.2.2.1
        hBase.des.2.2.2.2 hCur.1 hCur.2.2 hWlPc.2.2.1 hUpd hApp
      have h0 := hI.s3a.frz.s2.rank0
      omega

private theorem wlEffStep_preserves_s4Done {cfg : ClusterConfig} {d : DesiredWorkload}
    {b p0 : Nat} {u2 : List UnitItem} {p2 : Nat} {s s' : ClusterState}
    (hSt : WlEffStep cfg b s s') (hI : WlS3bInv cfg d b p0 u2 p2 s ∧ wlStatusBad s = 0) :
    WlS3bInv cfg d b p0 u2 p2 s' ∧ wlStatusBad s' = 0 := by
  refine ⟨wlEffStep_preserves_s3bInv hSt hI.1, ?_⟩
  rcases wlEffStep_s3b_status_dichotomy hSt hI.1 with ⟨hTen, _, hWl, hUn, _, _⟩ | h0
  · have hEq : wlStatusBad s' = wlStatusBad s := by
      unfold wlStatusBad workloadStatusSettled
      rw [hTen, hWl, hUn]
    rw [hEq]
    exact hI.2
  · exact h0

private structure WlS4Inv0 (cfg : ClusterConfig) (d : DesiredWorkload) (b p0 : Nat)
    (u2 : List UnitItem) (p2 : Nat) (w0 : WorkloadItem) (p3 : Nat) (h0 : List (Nat × StoreSnap))
    (s : ClusterState) : Prop where
  s3b : WlS3bInv cfg d b p0 u2 p2 s
  bad1 : wlStatusBad s = 1
  revEq : s.rev = p3
  wlEq : s.workload = w0
  histEq : s.history = h0

private structure WlS4Inv1 (cfg : ClusterConfig) (d : DesiredWorkload) (b p0 : Nat)
    (u2 : List UnitItem) (p2 : Nat) (w0 : WorkloadItem) (p3 : Nat) (h0 : List (Nat × StoreSnap))
    (s : ClusterState) : Prop where
  i0 : WlS4Inv0 cfg d b p0 u2 p2 w0 p3 h0 s
  cacheWl : p3 ≤ s.wlCacheWlRev

private theorem wl_s4_converges {cfg : ClusterConfig} {d : DesiredWorkload}
    {b p0 : Nat} {u2 : List UnitItem} {p2 : Nat} {tr : Trace ClusterState}
    (hEff : always (liftAction (WlEffStep cfg b)) tr)
    (hS3b : liftState (WlS3bInv cfg d b p0 u2 p2) tr)
    (hWFSyncW : weakFairness (wlSyncWlStep cfg) tr)
    (hWFStart : weakFairness (wlStartStep cfg) tr)
    (hWFRead : weakFairness (wlReadStep cfg) tr)
    (hWFWrite : weakFairness (wlWriteStep cfg) tr) :
    eventually (always (liftState (fun s => WlS3bInv cfg d b p0 u2 p2 s ∧ wlStatusBad s = 0))) tr := by
  let done : ClusterState → Prop := fun s => WlS3bInv cfg d b p0 u2 p2 s ∧ wlStatusBad s = 0
  by_cases hBad0 : wlStatusBad (tr 0) = 0
  · exact eventually_now (always_of_stable_state hEff
      (fun _ _ hSt h => wlEffStep_preserves_s4Done hSt h) ⟨hS3b, hBad0⟩)
  · have hBad1 : wlStatusBad (tr 0) = 1 := by
      unfold wlStatusBad at hBad0 ⊢
      cases hs : workloadStatusSettled (tr 0)
      · rfl
      · rw [hs] at hBad0
        exact False.elim (hBad0 rfl)
    let w0 := (tr 0).workload
    let p3 := (tr 0).rev
    let h0 := (tr 0).history
    let inv0 := WlS4Inv0 cfg d b p0 u2 p2 w0 p3 h0
    let inv1 := WlS4Inv1 cfg d b p0 u2 p2 w0 p3 h0
    let inv2 : ClusterState → Prop := fun s => inv1 s ∧ s.wlPc = .idle
    let inv3 : ClusterState → Prop := fun s => inv1 s ∧ s.wlPc = .readingUnits s.workload
    let inv4 : ClusterState → Prop := fun s =>
      inv1 s ∧ ∃ wl act rest retries,
        s.wlPc = .exec wl act rest retries false ∧
        act.kind = .updateStatus ∧
        act.expectedRev = s.workload.revision ∧
        act.workloadStatus = some (targetWlStatus d u2)
    have hInv0Safe : ∀ s s', WlEffStep cfg b s s' → inv0 s → inv0 s' ∨ done s' := by
      intro s s' hSt h0I
      have hI' := wlEffStep_preserves_s3bInv hSt h0I.s3b
      rcases wlEffStep_s3b_status_dichotomy hSt h0I.s3b with ⟨hTen, hR, hW, hU, _, hHist⟩ | hB0
      · have hEq : wlStatusBad s' = wlStatusBad s := by
          unfold wlStatusBad workloadStatusSettled
          rw [hTen, hW, hU]
        exact Or.inl ⟨hI', by rw [hEq]; exact h0I.bad1, by rw [hR]; exact h0I.revEq,
          by rw [hW]; exact h0I.wlEq, by rw [hHist]; exact h0I.histEq⟩
      · exact Or.inr ⟨hI', hB0⟩
    have hInv1Safe : ∀ s s', WlEffStep cfg b s s' → inv1 s → inv1 s' ∨ done s' := by
      intro s s' hSt h1
      rcases hInv0Safe s s' hSt h1.i0 with h0I' | hDone
      · exact Or.inl ⟨h0I', Nat.le_trans h1.cacheWl
          (openWorkloadNext_post_quiescence_flags h1.i0.s3b.s3a.frz.s2.s1b.s1a.runInv.base.faults hSt.1).2.2.1⟩
      · exact Or.inr hDone
    have hInv1Caches : ∀ s, inv1 s → wlCacheWl s = s.workload ∧ wlCacheUnits s = s.units := by
      intro s h1
      have hOpen := h1.i0.s3b.s3a.frz.s2.s1b.s1a.runInv.base.openInv
      have hLeWl := hOpen.2.2.2.1.1.2
      have hRevEq := h1.i0.revEq
      have hCwEq : s.wlCacheWlRev = s.rev := by
        have := h1.cacheWl
        omega
      have hWlEq : wlCacheWl s = s.workload := by
        unfold wlCacheWl
        rw [hCwEq, snapAt_rev hOpen.2.1]
        rfl
      have hLeUn := hOpen.2.2.2.1.2.2
      have hUnEq : wlCacheUnits s = s.units := by
        unfold wlCacheUnits
        rw [h1.i0.s3b.s3a.frz.unitsFrz.2.2 s.wlCacheUnitsRev h1.i0.s3b.s3a.cacheU hLeUn,
            h1.i0.s3b.s3a.frz.unitsEq]
      exact ⟨hWlEq, hUnEq⟩
    have hInv0RecStore : ∀ s, inv0 s →
        ∃ act0,
          reconcileWorkload (storeWlSnap s) = .ok [act0] ∧
          act0.kind = .updateStatus ∧
          act0.expectedRev = s.workload.revision ∧
          act0.workloadStatus = some (targetWlStatus d u2) := by
      intro s h0I
      have hBase := h0I.s3b.s3a.frz.s2.s1b.s1a.runInv.base
      have hDes := hBase.des
      have hZ := reconcileWorkload_specRank_zero hBase.openInv.1 hDes.2.2.2.2
        hDes.2.2.2.1 hDes.2.1 hDes.2.2.1 hDes.2.2.2.1 h0I.s3b.s3a.frz.s2.rank0
      have hNotSettled : workloadStatusSettled s = false := by
        have hB1 := h0I.bad1
        unfold wlStatusBad at hB1
        cases hs : workloadStatusSettled s
        · rfl
        · simp only [hs, ite_true] at hB1; omega
      have hCondTrue : (!s.workload.hasStatus ||
          !workloadStatusMatches (targetWlStatus d s.units) s.workload.status) = true := by
        unfold workloadStatusSettled at hNotSettled
        dsimp only at hNotSettled
        rw [hZ.1, hZ.2.1] at hNotSettled
        simp only [List.isEmpty_nil, Bool.not_true, Bool.or_self, hZ.2.2.2] at hNotSettled
        cases hc : (!s.workload.hasStatus ||
            !workloadStatusMatches (targetWlStatus d s.units) s.workload.status)
        · simp only [hc, Bool.false_eq_true, ite_false, List.isEmpty_nil] at hNotSettled
          cases hNotSettled
        · rfl
      let act0 : Action := {
        kind := .updateStatus
        tenant := s.tenant
        object := { group := groupWork, kind := kindWorkload, name := s.workload.name }
        expectedRev := s.workload.revision
        specLeafPaths := []
        unitSpec := none
        placement := none
        workloadStatus := some (targetWlStatus d s.units)
        statusOps := []
      }
      refine ⟨act0, ?_, rfl, rfl, by dsimp only [act0]; rw [h0I.s3b.s3a.frz.unitsEq]⟩
      unfold storeWlSnap
      rw [hZ.2.2.1, hZ.2.2.2]
      simp only [hCondTrue, ite_true, act0]
    have hS41 : leadsTo (liftState (fun s => inv0 s ∧ p3 ≤ s.rev))
        (liftState (fun s => inv1 s ∨ done s)) tr :=
      leadsTo_weaken (fun _ h => h)
        (fun _ h => by rcases h with ⟨h0I, hCW⟩ | hDone; exact Or.inl ⟨h0I, hCW⟩; exact Or.inr hDone)
        (leadsTo_cache_catchup_or (Step := WlEffStep cfg b) (syncStep := wlSyncWlStep cfg)
          (inv := inv0) (esc := done) (getRev := fun s => s.rev) (getCacheRev := fun s => s.wlCacheWlRev) p3
          hInv0Safe
          (fun _ _ hSt _ => openWorkloadNext_rev_le hSt.1)
          (fun _ _ hSt h0I => (openWorkloadNext_post_quiescence_flags h0I.s3b.s3a.frz.s2.s1b.s1a.runInv.base.faults hSt.1).2.2.1)
          (fun _ _ _ hSync _ => by obtain ⟨_, _, hLt, _, rfl⟩ := hSync; exact hLt)
          (fun _ h0I hLt => wlSyncWlStep_enabled h0I.s3b.s3a.frz.s2.s1b.s1a.runInv.run hLt)
          hEff hWFSyncW)
    have hS42 : leadsTo (liftState inv1) (liftState (fun s => inv2 s ∨ done s)) tr :=
      leadsTo_wl_drain_to_idle_or (Step := WlEffStep cfg b) (inv := inv1) (esc := done)
        hInv1Safe
        (fun _ h1 => h1.i0.s3b.s3a.frz.s2.s1b.s1a.runInv.run)
        (fun _ _ hSt h1 => by
          rcases openWorkloadNext_post_quiescence_wlPc_cases h1.i0.s3b.s3a.frz.s2.s1b.s1a.runInv.base.faults hSt.1 with
              hc1 | hc2 | hc3 | hc4
          · exact Or.inl hc1
          · exact Or.inr (Or.inl hc2)
          · exact Or.inr (Or.inr (Or.inl hc3))
          · exact Or.inr (Or.inr (Or.inr (Or.inl hc4))))
        hEff hWFRead hWFWrite
    have hS43 : leadsTo (liftState inv2) (liftState (fun s => inv3 s ∨ done s)) tr := by
      refine wf1_rule (Next := WlEffStep cfg b) (a := wlStartStep cfg) ?_ ?_ ?_ hEff hWFStart
      · intro s s' hSt ⟨h1, hIdle⟩
        rcases hInv1Safe s s' hSt h1 with h1' | hDone
        · rcases openWorkloadNext_post_quiescence_wlPc_cases h1.i0.s3b.s3a.frz.s2.s1b.s1a.runInv.base.faults hSt.1 with
              hEq | hStart | hRead | hWrite
          · exact Or.inl ⟨h1', by rw [hEq, hIdle]⟩
          · obtain ⟨_, _, _, rfl⟩ := hStart
            have hCW := (hInv1Caches s h1).1
            exact Or.inr (Or.inl ⟨h1', by dsimp only; rw [hCW]⟩)
          · rcases hRead with ⟨_, _, hR, _⟩ | ⟨_, _, _, _, _, hR, _⟩ <;> (rw [hIdle] at hR; cases hR)
          · obtain ⟨_, _, _, _, _, hW, _⟩ := hWrite; rw [hIdle] at hW; cases hW
        · exact Or.inr (Or.inr hDone)
      · intro s s' hSt hStart ⟨h1, _⟩
        rcases hInv1Safe s s' hSt h1 with h1' | hDone
        · obtain ⟨_, _, _, rfl⟩ := hStart
          have hCW := (hInv1Caches s h1).1
          exact Or.inl ⟨h1', by dsimp only; rw [hCW]⟩
        · exact Or.inr hDone
      · intro s ⟨h1, hIdle⟩
        obtain ⟨hCW, hCU⟩ := hInv1Caches s h1
        obtain ⟨act0, hRec, _, _, _⟩ := hInv0RecStore s h1.i0
        refine ⟨{ s with wlPc := .readingUnits (wlCacheWl s), lastActor := none, lastRequest := none },
          h1.i0.s3b.s3a.frz.s2.s1b.s1a.runInv.run, hIdle, ⟨act0, [], ?_⟩, rfl⟩
        unfold wlCacheSnap
        rw [hCW, hCU]
        exact hRec
    have hS44 : leadsTo (liftState inv3) (liftState (fun s => inv4 s ∨ done s)) tr := by
      refine wf1_rule (Next := WlEffStep cfg b) (a := wlReadStep cfg) ?_ ?_ ?_ hEff hWFRead
      · intro s s' hSt ⟨h1, hPcEq⟩
        rcases hInv1Safe s s' hSt h1 with h1' | hDone
        · rcases openWorkloadNext_post_quiescence_wlPc_cases h1.i0.s3b.s3a.frz.s2.s1b.s1a.runInv.base.faults hSt.1 with
              hEq | hStart | hRead | hWrite
          · have hWlEq : s'.workload = s.workload := by rw [h1'.i0.wlEq, h1.i0.wlEq]
            exact Or.inl ⟨h1', by rw [hEq, hPcEq, hWlEq]⟩
          · have hId := hStart.2.1; rw [hPcEq] at hId; cases hId
          · rcases hRead with ⟨_, wl1, hR, rfl⟩ | ⟨_, _, _, _, _, hR, _⟩
            · rw [hPcEq] at hR; cases hR
              have hCU := (hInv1Caches s h1).2
              obtain ⟨act0, hRec, hKind, hExp, hStEq⟩ := hInv0RecStore s h1.i0
              unfold storeWlSnap at hRec
              rw [← hCU] at hRec
              refine Or.inr (Or.inl ⟨h1', s.workload, act0, [], 0, ?_, hKind, hExp, hStEq⟩)
              simp only [hRec, wlNextExec]
            · rw [hPcEq] at hR; cases hR
          · obtain ⟨_, _, _, _, _, hW, _⟩ := hWrite; rw [hPcEq] at hW; cases hW
        · exact Or.inr (Or.inr hDone)
      · intro s s' hSt hRead ⟨h1, hPcEq⟩
        rcases hInv1Safe s s' hSt h1 with h1' | hDone
        · rcases hRead with ⟨_, wl1, hR, rfl⟩ | ⟨_, _, _, _, _, hR, _⟩
          · rw [hPcEq] at hR; cases hR
            have hCU := (hInv1Caches s h1).2
            obtain ⟨act0, hRec, hKind, hExp, hStEq⟩ := hInv0RecStore s h1.i0
            unfold storeWlSnap at hRec
            rw [← hCU] at hRec
            refine Or.inl ⟨h1', s.workload, act0, [], 0, ?_, hKind, hExp, hStEq⟩
            simp only [hRec, wlNextExec]
          · rw [hPcEq] at hR; cases hR
        · exact Or.inr hDone
      · intro s ⟨h1, hPcEq⟩
        exact wlReadStep_enabled_reading h1.i0.s3b.s3a.frz.s2.s1b.s1a.runInv.run hPcEq
    have hS45 : leadsTo (liftState inv4) (liftState done) tr := by
      refine wf1_rule (Next := WlEffStep cfg b) (a := wlWriteStep cfg) ?_ ?_ ?_ hEff hWFWrite
      · intro s s' hSt ⟨h1, wl, act, rest, retries, hPcEq, hKind, hExp, hStEq⟩
        rcases hInv1Safe s s' hSt h1 with h1' | hDone
        · rcases openWorkloadNext_post_quiescence_wlPc_cases h1.i0.s3b.s3a.frz.s2.s1b.s1a.runInv.base.faults hSt.1 with
              hEq | hStart | hRead | hWrite
          · have hWlEq : s'.workload = s.workload := by rw [h1'.i0.wlEq, h1.i0.wlEq]
            exact Or.inl ⟨h1', wl, act, rest, retries, by rw [hEq, hPcEq], hKind,
              by rw [hWlEq]; exact hExp, hStEq⟩
          · have hId := hStart.2.1; rw [hPcEq] at hId; cases hId
          · rcases hRead with ⟨_, _, hR, _⟩ | ⟨_, _, _, _, _, hR, _⟩ <;> (rw [hPcEq] at hR; cases hR)
          · obtain ⟨_, wl1, act1, rest1, retries1, hW, hBody⟩ := hWrite
            rw [hPcEq] at hW; cases hW
            have hApp : applyWorkloadAction s act =
                some (commitStore s
                  { s.workload with revision := s.rev + 1, status := targetWlStatus d u2, hasStatus := true }
                  s.units s.nodes (some .workload) (some act.toRequest)) := by
              unfold applyWorkloadAction
              simp only [hKind, hStEq, hExp, nat_bne_self_false s.workload.revision,
                Bool.false_eq_true, ite_false]
            rw [hApp] at hBody
            subst hBody
            have hBad0' := wlStatusBad_eq_zero_of_target
              h1'.i0.s3b.s3a.frz.s2.s1b.s1a.runInv.base.des h1'.i0.s3b.s3a.frz.s2.rank0
              rfl (by change targetWlStatus d u2 = targetWlStatus d s.units; rw [h1.i0.s3b.s3a.frz.unitsEq])
            exact Or.inr ⟨h1'.i0.s3b, hBad0'⟩
        · exact Or.inr hDone
      · intro s s' hSt hWrite ⟨h1, wl, act, rest, retries, hPcEq, hKind, hExp, hStEq⟩
        have hI' := wlEffStep_preserves_s3bInv hSt h1.i0.s3b
        obtain ⟨_, wl1, act1, rest1, retries1, hW, hBody⟩ := hWrite
        rw [hPcEq] at hW; cases hW
        have hApp : applyWorkloadAction s act =
            some (commitStore s
              { s.workload with revision := s.rev + 1, status := targetWlStatus d u2, hasStatus := true }
              s.units s.nodes (some .workload) (some act.toRequest)) := by
          unfold applyWorkloadAction
          simp only [hKind, hStEq, hExp, nat_bne_self_false s.workload.revision,
            Bool.false_eq_true, ite_false]
        rw [hApp] at hBody
        subst hBody
        have hBad0' := wlStatusBad_eq_zero_of_target
          hI'.s3a.frz.s2.s1b.s1a.runInv.base.des hI'.s3a.frz.s2.rank0
          rfl (by change targetWlStatus d u2 = targetWlStatus d s.units; rw [h1.i0.s3b.s3a.frz.unitsEq])
        exact ⟨hI', hBad0'⟩
      · intro s ⟨h1, wl, act, rest, retries, hPcEq, _, _, _⟩
        exact wlWriteStep_enabled h1.i0.s3b.s3a.frz.s2.s1b.s1a.runInv.run hPcEq
    have hReach : leadsTo (liftState (fun s => inv0 s ∧ p3 ≤ s.rev)) (liftState done) tr :=
      leadsTo_or_elim
        (leadsTo_or_trans
          (leadsTo_or_trans
            (leadsTo_or_trans hS41 hS42)
            hS43)
          hS44)
        hS45
    have hAlways : leadsTo (liftState (fun s => inv0 s ∧ p3 ≤ s.rev)) (always (liftState done)) tr :=
      stable_leadsTo_always_state hEff (fun _ _ hSt h => wlEffStep_preserves_s4Done hSt h) hReach
    have hEv := hAlways 0 (by rw [suffix_zero]; exact ⟨⟨hS3b, hBad1, rfl, rfl, rfl⟩, Nat.le_refl _⟩)
    rw [suffix_zero] at hEv
    exact hEv

theorem workload_core_esr_proof (cfg : ClusterConfig) (d : DesiredWorkload) (tr : Trace ClusterState)
    (hSpec : OpenWorkloadSpec cfg tr)
    (_hRely : always (WorkloadRely cfg) tr) :
    leadsTo (always (liftState (workloadDesiredStable cfg d)))
      (always (liftState (workloadMatched cfg d))) tr := by
  obtain ⟨hInit, hNext, hFaults, hWFRestart, hWFSyncW, hWFSyncU, hWFStart, hWFRead, hWFWrite⟩ := hSpec
  have hInvAll : always (liftState (OpenWlInv cfg)) tr := always_openWlInv hInit hNext
  have hBudNonInc : ∀ k, (tr (k + 1)).envBudget ≤ (tr k).envBudget := fun k =>
    openWorkloadNext_envBudget_le ((liftAction_suffix _ tr k).mp (hNext k))
  obtain ⟨kBud, hkBud⟩ := eventually_const_of_noninc (f := fun s : ClusterState => s.envBudget) hBudNonInc
  let b := (tr kBud).envBudget
  have hEvBud : eventually (always (liftState (fun s => s.envBudget = b))) tr := by
    refine ⟨kBud, fun j => ?_⟩
    change (tr (0 + j + kBud)).envBudget = b
    have hIdx : 0 + j + kBud = kBud + j := by omega
    rw [hIdx]
    exact hkBud j
  have hEvFB : eventually (always (fun t =>
      liftState (fun s => s.faultsStopped = true) t ∧
      liftState (fun s => s.envBudget = b) t)) tr :=
    eventually_always_and hFaults hEvBud
  intro k0 hDes0
  obtain ⟨m, hm⟩ := eventually_always_shift (k := k0) hEvFB
  let t := suffix (suffix tr k0) m
  have hEqT : t = suffix tr (k0 + m) := suffix_suffix tr k0 m
  have hNextT : always (liftAction (OpenWorkloadNext cfg)) t := by
    rw [hEqT]; exact always_suffix hNext (k0 + m)
  have hInvT : always (liftState (OpenWlInv cfg)) t := by
    rw [hEqT]; exact always_suffix hInvAll (k0 + m)
  have hDesT : always (liftState (workloadDesiredStable cfg d)) t := always_suffix hDes0 m
  have hEffT : always (liftAction (WlEffStep cfg b)) t := by
    intro j
    rw [liftAction_suffix]
    exact ⟨(liftAction_suffix _ t j).mp (hNextT j),
      (liftState_suffix _ t j).mp (hm j).1,
      (liftState_suffix _ t j).mp (hm j).2,
      (liftState_suffix _ t (j + 1)).mp (hm (j + 1)).2⟩
  have hBase0 : liftState (WlBaseInv cfg d b) t :=
    let hD0 := always_now hDesT
    ⟨always_now hInvT, ⟨storeWellFormed_to_core hD0.1, hD0.2⟩, (always_now hm).1, (always_now hm).2⟩
  -- S0: restart workload controller
  have hS0Lead := leadsTo_wl_restarted (cfg := cfg) (Step := WlEffStep cfg b) (inv := WlBaseInv cfg d b)
    (fun _ _ hSt hI => wlEffStep_preserves_baseInv hSt hI)
    (fun _ hI => hI.faults)
    (fun _ _ hSt hI hRun => (openWorkloadNext_post_quiescence_flags hI.faults hSt.1).2.1 hRun)
    hEffT (by rw [hEqT]; exact weakFairness_suffix hWFRestart (k0 + m))
  have hEvS0 := hS0Lead 0 (by rw [suffix_zero]; exact hBase0)
  rw [suffix_zero] at hEvS0
  obtain ⟨kS0, hkS0⟩ := hEvS0
  let t0 := suffix t kS0
  have hEqT0 : t0 = suffix tr (k0 + m + kS0) := by
    dsimp only [t0]; rw [hEqT, suffix_suffix]
  have hEffT0 : always (liftAction (WlEffStep cfg b)) t0 := always_suffix hEffT kS0
  have hRun0 : WlRunInv cfg d b (t0 0) :=
    let h := always_now hkS0
    ⟨h.1, h.2⟩
  -- S1a: catch up wlCacheWlRev to p0 := (t0 0).rev
  let p0 := (t0 0).rev
  have hHD0 : WlHistoryDesiredFrom d p0 (t0 0) :=
    snapHistory_init (P := fun sn =>
        sn.workload.name = d.name ∧ sn.workload.generation = d.generation ∧ sn.workload.spec = d.spec)
      hRun0.base.openInv.2.1 ⟨hRun0.base.des.2.1, hRun0.base.des.2.2.1, hRun0.base.des.2.2.2.1⟩
  have hS1aLead := leadsTo_cache_catchup (Step := WlEffStep cfg b) (syncStep := wlSyncWlStep cfg)
    (inv := fun s => WlRunInv cfg d b s ∧ WlHistoryDesiredFrom d p0 s)
    (getRev := fun s => s.rev) (getCacheRev := fun s => s.wlCacheWlRev) p0
    (fun _ _ hSt h => ⟨wlEffStep_preserves_runInv hSt h.1, wlEffStep_preserves_historyDesired hSt h.1 h.2⟩)
    (fun _ _ hSt _ => openWorkloadNext_rev_le hSt.1)
    (fun _ _ hSt h => (openWorkloadNext_post_quiescence_flags h.1.base.faults hSt.1).2.2.1)
    (fun _ _ _ hSync _ => by obtain ⟨_, _, hLt, _, rfl⟩ := hSync; exact hLt)
    (fun _ h hLt => wlSyncWlStep_enabled h.1.run hLt)
    hEffT0 (by rw [hEqT0]; exact weakFairness_suffix hWFSyncW (k0 + m + kS0))
  have hEvS1a := hS1aLead 0 (by rw [suffix_zero]; exact ⟨⟨hRun0, hHD0⟩, Nat.le_refl _⟩)
  rw [suffix_zero] at hEvS1a
  obtain ⟨k1a, hk1a⟩ := hEvS1a
  let t1a := suffix t0 k1a
  have hEqT1a : t1a = suffix tr (k0 + m + kS0 + k1a) := by
    dsimp only [t1a]; rw [hEqT0, suffix_suffix]
  have hEffT1a : always (liftAction (WlEffStep cfg b)) t1a := always_suffix hEffT0 k1a
  have hS1a0 : WlS1aInv cfg d b p0 (t1a 0) :=
    let h := always_now hk1a
    ⟨h.1.1, h.1.2, h.2⟩
  -- S1b: drain stale-input wlPc to .idle → permanent wlPcDesiredCurrent
  have hDrain1b := leadsTo_wl_drain_to_idle (Step := WlEffStep cfg b) (inv := WlS1aInv cfg d b p0)
    (fun _ _ hSt hI => wlEffStep_preserves_s1aInv hSt hI)
    (fun _ hI => hI.runInv.run)
    (fun _ _ hSt hI => openWorkloadNext_post_quiescence_wlPc_cases hI.runInv.base.faults hSt.1)
    hEffT1a
    (by rw [hEqT1a]; exact weakFairness_suffix hWFRead (k0 + m + kS0 + k1a))
    (by rw [hEqT1a]; exact weakFairness_suffix hWFWrite (k0 + m + kS0 + k1a))
  have hS1bLead : leadsTo (liftState (WlS1aInv cfg d b p0)) (always (liftState (WlS1bInv cfg d b p0))) t1a :=
    stable_leadsTo_always_state hEffT1a (fun _ _ hSt hI => wlEffStep_preserves_s1bInv hSt hI)
      (leadsTo_weaken (fun _ h => h)
        (fun _ h => ⟨h.1, by unfold wlPcDesiredCurrent; rw [h.2]; trivial⟩) hDrain1b)
  have hEvS1b := hS1bLead 0 (by rw [suffix_zero]; exact hS1a0)
  rw [suffix_zero] at hEvS1b
  obtain ⟨k1b, hk1b⟩ := hEvS1b
  let t1b := suffix t1a k1b
  have hEqT1b : t1b = suffix tr (k0 + m + kS0 + k1a + k1b) := by
    dsimp only [t1b]; rw [hEqT1a, suffix_suffix]
  have hEffT1b : always (liftAction (WlEffStep cfg b)) t1b := always_suffix hEffT1a k1b
  have hS1b0 : WlS1bInv cfg d b p0 (t1b 0) := always_now hk1b
  -- S2: workloadSpecRank d s.units reaches 0 and stays 0
  have hS2ReachAux : leadsTo (liftState (WlS1bInv cfg d b p0))
      (liftState (fun s => WlS1bInv cfg d b p0 s ∧ workloadSpecRank d s.units = 0)) t1b := by
    apply leadsTo_nat_rank (r := fun s => workloadSpecRank d s.units)
    intro n
    cases n with
    | zero =>
      exact leadsTo_of_entails (fun _ h => Or.inl h)
    | succ mRank =>
      exact wl_s2_step_rank_lt hEffT1b
        (by rw [hEqT1b]; exact weakFairness_suffix hWFSyncU (k0 + m + kS0 + k1a + k1b))
        (by rw [hEqT1b]; exact weakFairness_suffix hWFStart (k0 + m + kS0 + k1a + k1b))
        (by rw [hEqT1b]; exact weakFairness_suffix hWFRead (k0 + m + kS0 + k1a + k1b))
        (by rw [hEqT1b]; exact weakFairness_suffix hWFWrite (k0 + m + kS0 + k1a + k1b))
        mRank
  have hS2Reach : leadsTo (liftState (WlS1bInv cfg d b p0)) (liftState (WlS2Inv cfg d b p0)) t1b :=
    leadsTo_weaken (fun _ h => h) (fun _ h => ⟨h.1, h.2⟩) hS2ReachAux
  have hS2Lead := stable_leadsTo_always_state hEffT1b
    (fun _ _ hSt hI => wlEffStep_preserves_s2Inv hSt hI) hS2Reach
  have hEvS2 := hS2Lead 0 (by rw [suffix_zero]; exact hS1b0)
  rw [suffix_zero] at hEvS2
  obtain ⟨k2, hk2⟩ := hEvS2
  let t2 := suffix t1b k2
  have hEqT2 : t2 = suffix tr (k0 + m + kS0 + k1a + k1b + k2) := by
    dsimp only [t2]; rw [hEqT1b, suffix_suffix]
  have hEffT2 : always (liftAction (WlEffStep cfg b)) t2 := always_suffix hEffT1b k2
  have hS20 : WlS2Inv cfg d b p0 (t2 0) := always_now hk2
  -- S3a: s.units is frozen at u2; catch up wlCacheUnitsRev to p2
  let u2 := (t2 0).units
  let p2 := (t2 0).rev
  have hFrz2 : WlS2FrozenInv cfg d b p0 u2 p2 (t2 0) :=
    ⟨hS20, rfl, snapHistory_init (P := fun sn => sn.units = u2) hS20.s1b.s1a.runInv.base.openInv.2.1 rfl⟩
  have hS3aLead := leadsTo_cache_catchup (Step := WlEffStep cfg b) (syncStep := wlSyncUnitsStep cfg)
    (inv := WlS2FrozenInv cfg d b p0 u2 p2)
    (getRev := fun s => s.rev) (getCacheRev := fun s => s.wlCacheUnitsRev) p2
    (fun _ _ hSt hI => wlEffStep_preserves_s2FrozenInv hSt hI)
    (fun _ _ hSt _ => openWorkloadNext_rev_le hSt.1)
    (fun _ _ hSt hI => (openWorkloadNext_post_quiescence_flags hI.s2.s1b.s1a.runInv.base.faults hSt.1).2.2.2)
    (fun _ _ _ hSync _ => by obtain ⟨_, _, hLt, _, rfl⟩ := hSync; exact hLt)
    (fun _ hI hLt => wlSyncUnitsStep_enabled hI.s2.s1b.s1a.runInv.run hLt)
    hEffT2 (by rw [hEqT2]; exact weakFairness_suffix hWFSyncU (k0 + m + kS0 + k1a + k1b + k2))
  have hEvS3a := hS3aLead 0 (by rw [suffix_zero]; exact ⟨hFrz2, Nat.le_refl _⟩)
  rw [suffix_zero] at hEvS3a
  obtain ⟨k3a, hk3a⟩ := hEvS3a
  let t3a := suffix t2 k3a
  have hEqT3a : t3a = suffix tr (k0 + m + kS0 + k1a + k1b + k2 + k3a) := by
    dsimp only [t3a]; rw [hEqT2, suffix_suffix]
  have hEffT3a : always (liftAction (WlEffStep cfg b)) t3a := always_suffix hEffT2 k3a
  have hS3a0 : WlS3aInv cfg d b p0 u2 p2 (t3a 0) :=
    let h := always_now hk3a
    ⟨h.1, h.2⟩
  -- S3b: drain stale-units wlPc to .idle → permanent wlExecStatusIsTarget
  have hDrain3b := leadsTo_wl_drain_to_idle (Step := WlEffStep cfg b) (inv := WlS3aInv cfg d b p0 u2 p2)
    (fun _ _ hSt hI => wlEffStep_preserves_s3aInv hSt hI)
    (fun _ hI => hI.frz.s2.s1b.s1a.runInv.run)
    (fun _ _ hSt hI => openWorkloadNext_post_quiescence_wlPc_cases hI.frz.s2.s1b.s1a.runInv.base.faults hSt.1)
    hEffT3a
    (by rw [hEqT3a]; exact weakFairness_suffix hWFRead (k0 + m + kS0 + k1a + k1b + k2 + k3a))
    (by rw [hEqT3a]; exact weakFairness_suffix hWFWrite (k0 + m + kS0 + k1a + k1b + k2 + k3a))
  have hS3bLead : leadsTo (liftState (WlS3aInv cfg d b p0 u2 p2))
      (always (liftState (WlS3bInv cfg d b p0 u2 p2))) t3a :=
    stable_leadsTo_always_state hEffT3a (fun _ _ hSt hI => wlEffStep_preserves_s3bInv hSt hI)
      (leadsTo_weaken (fun _ h => h)
        (fun _ h => ⟨h.1, by unfold wlExecStatusIsTarget; rw [h.2]; trivial⟩) hDrain3b)
  have hEvS3b := hS3bLead 0 (by rw [suffix_zero]; exact hS3a0)
  rw [suffix_zero] at hEvS3b
  obtain ⟨k3b, hk3b⟩ := hEvS3b
  let t3b := suffix t3a k3b
  have hEqT3b : t3b = suffix tr (k0 + m + kS0 + k1a + k1b + k2 + k3a + k3b) := by
    dsimp only [t3b]; rw [hEqT3a, suffix_suffix]
  have hEffT3b : always (liftAction (WlEffStep cfg b)) t3b := always_suffix hEffT3a k3b
  have hS3b0 : liftState (WlS3bInv cfg d b p0 u2 p2) t3b := always_now hk3b
  -- S4: wlStatusBad reaches 0 and stays 0 → workloadMatched cfg d forever
  have hEvS4 := wl_s4_converges hEffT3b hS3b0
    (by rw [hEqT3b]; exact weakFairness_suffix hWFSyncW (k0 + m + kS0 + k1a + k1b + k2 + k3a + k3b))
    (by rw [hEqT3b]; exact weakFairness_suffix hWFStart (k0 + m + kS0 + k1a + k1b + k2 + k3a + k3b))
    (by rw [hEqT3b]; exact weakFairness_suffix hWFRead (k0 + m + kS0 + k1a + k1b + k2 + k3a + k3b))
    (by rw [hEqT3b]; exact weakFairness_suffix hWFWrite (k0 + m + kS0 + k1a + k1b + k2 + k3a + k3b))
  obtain ⟨k4, hk4⟩ := hEvS4
  refine ⟨m + kS0 + k1a + k1b + k2 + k3a + k3b + k4, ?_⟩
  have hEqFin : suffix (suffix tr k0) (m + kS0 + k1a + k1b + k2 + k3a + k3b + k4) = suffix t3b k4 := by
    rw [suffix_suffix, hEqT3b, suffix_suffix]
    exact congrArg (suffix tr) (by omega)
  rw [hEqFin]
  have hDesFin : always (liftState (workloadDesiredStable cfg d)) (suffix t3b k4) := by
    rw [← hEqFin]; exact always_suffix hDes0 _
  intro j
  obtain ⟨hS3bU, hBad0⟩ := hk4 j
  have hDesJ := hDesFin j
  have hDesU := hS3bU.s3a.frz.s2.s1b.s1a.runInv.base.des
  exact ⟨hDesJ.1, hDesU.2.1, hDesU.2.2.1, hDesU.2.2.2.1,
    by unfold workloadRank; rw [hS3bU.s3a.frz.s2.rank0, hBad0]⟩

/-! ### Section 4: Pure Placement Reconciler and Action Helpers -/

private theorem plRecomputeFrom_nodes (tenant : String) (u : UnitItem)
    (nodes : List NodeCandidate) (l : List Action) :
    match plRecomputeFrom tenant u nodes l with
    | .exec _ ns' _ _ _ _ => ns' = nodes
    | _ => True := by
  induction l with
  | nil => trivial
  | cons a rest ih =>
    unfold plRecomputeFrom
    cases reconcilePlacement { tenant := tenant, unit := u, nodes := nodes } with
    | error _ => trivial
    | ok acts =>
      dsimp only
      cases plFindActionOfKind a.kind acts with
      | some _ => rfl
      | none => exact ih

private theorem applyPlacementAction_isSome_of_units_eq {s1 s2 : ClusterState} {act : Action}
    (hUnits : s2.units = s1.units)
    (hSome : (applyPlacementAction s1 act).isSome = true) :
    (applyPlacementAction s2 act).isSome = true := by
  unfold applyPlacementAction at hSome ⊢
  rw [hUnits]
  cases hf : findUnit s1.units act.object.name with
  | none => simp only [hf] at hSome; cases hSome
  | some cur =>
    simp only [hf] at hSome ⊢
    cases hRev : (cur.revision != act.expectedRev)
    · simp only [hRev, Bool.false_eq_true, ite_false] at hSome ⊢
      cases hk : act.kind <;> simp only [hk] at hSome ⊢
      · cases hpl : act.placement with
        | none => simp only [hpl] at hSome; cases hSome
        | some _ => rfl
      · rfl
      · cases hSome
      · cases hSome
      · rfl
    · simp only [hRev, ite_true] at hSome; cases hSome

private theorem applyPlacementAction_isSome_of_reconcile {cfg : ClusterConfig}
    {s : ClusterState} {u : UnitItem} {ns : List NodeCandidate} {act : Action} {rest : List Action}
    (hWf : CoreStoreWF cfg s)
    (hMem : u ∈ s.units)
    (hRec : reconcilePlacement { tenant := s.tenant, unit := u, nodes := ns } = .ok (act :: rest)) :
    (applyPlacementAction s act).isSome = true := by
  obtain ⟨_, hObj, hExp, hCases⟩ := reconcilePlacement_action_cases hRec List.mem_cons_self
  have hFind : findUnit s.units act.object.name = some u := by
    rw [hObj]
    exact findUnit_of_mem_nodup hWf.2.2.2.2.2.1 hMem
  unfold applyPlacementAction
  simp only [hFind, hExp, nat_bne_self_false u.revision, Bool.false_eq_true, ite_false]
  rcases hCases with ⟨hk, _, _, p, _, hPl, _⟩ | ⟨hk, _, _⟩ | ⟨hk, _, _⟩
  · simp only [hk, hPl, Option.isSome]
  · simp only [hk, Option.isSome]
  · simp only [hk, Option.isSome]

private theorem exists_reconcilePlacement_nonempty_of_rank_pos {cfg : ClusterConfig}
    {ns : List NodeCandidate} {s : ClusterState}
    (hWf : CoreStoreWF cfg s)
    (hPos : 0 < placementSpecRank ns s.units ∨ 0 < placementStatusRank ns s.units) :
    ∃ u act rest,
      u ∈ s.units ∧
      reconcilePlacement { tenant := s.tenant, unit := u, nodes := ns } = .ok (act :: rest) := by
  obtain ⟨hTen, _, _, _, _, _, hUnitsWf⟩ := hWf
  have hLab : isLabel s.tenant = true := by rw [hTen]; exact cfg.validTenant
  rcases hPos with hSpecPos | hStatPos
  · have hFiltPos : 0 < (s.units.filter (unitPlacementSpecBad ns)).length := by
      unfold placementSpecRank at hSpecPos; omega
    obtain ⟨u, huMem, huBad⟩ := exists_of_filter_length_pos s.units (unitPlacementSpecBad ns) hFiltPos
    have hSub : isSubdomain u.name = true := (hUnitsWf u huMem).2.2.2.2
    have hNE : (plPlan s.tenant u ns).1.isEmpty = false := by
      rw [plPlan_specActs_nonEmpty_iff, huBad]; rfl
    cases hP1 : (plPlan s.tenant u ns).1 with
    | nil => rw [hP1] at hNE; cases hNE
    | cons act tl =>
      let statusOps := plStatusOps u (plPlan s.tenant u ns).2.1 (plPlan s.tenant u ns).2.2
      let statusActs : List Action :=
        if statusOps.isEmpty then []
        else [{
          kind := .patchStatus, tenant := s.tenant,
          object := { group := groupWork, kind := kindUnit, name := u.name },
          expectedRev := u.revision, specLeafPaths := [], unitSpec := none,
          placement := none, workloadStatus := none, statusOps := statusOps
        }]
      refine ⟨u, act, tl ++ statusActs, huMem, ?_⟩
      unfold reconcilePlacement
      simp only [hLab, hSub, Bool.not_true, Bool.false_eq_true, ite_false, hP1,
        List.cons_append, statusActs, statusOps]
  · obtain ⟨u, huMem, huBad⟩ := exists_of_filter_length_pos s.units (unitPlacementStatusBad ns) hStatPos
    have hSub : isSubdomain u.name = true := (hUnitsWf u huMem).2.2.2.2
    have hOpsEmptyFalse0 : (plStatusOps u (plPlan "" u ns).2.1 (plPlan "" u ns).2.2).isEmpty = false := by
      unfold unitPlacementStatusBad at huBad
      cases he : (plStatusOps u (plPlan "" u ns).2.1 (plPlan "" u ns).2.2).isEmpty
      · rfl
      · simp only [he, Bool.not_true] at huBad; cases huBad
    have hTenEq := plPlan_statusOps_independent_tenant s.tenant "" u ns
    have hOpsEmptyFalse : (plStatusOps u (plPlan s.tenant u ns).2.1 (plPlan s.tenant u ns).2.2).isEmpty = false := by
      rw [show (plPlan s.tenant u ns).2.1 = (plPlan "" u ns).2.1 from congrArg Prod.fst hTenEq,
          show (plPlan s.tenant u ns).2.2 = (plPlan "" u ns).2.2 from congrArg Prod.snd hTenEq]
      exact hOpsEmptyFalse0
    let statAct : Action := {
      kind := .patchStatus, tenant := s.tenant,
      object := { group := groupWork, kind := kindUnit, name := u.name },
      expectedRev := u.revision, specLeafPaths := [], unitSpec := none,
      placement := none, workloadStatus := none,
      statusOps := plStatusOps u (plPlan s.tenant u ns).2.1 (plPlan s.tenant u ns).2.2
    }
    cases hP1 : (plPlan s.tenant u ns).1 with
    | nil =>
      refine ⟨u, statAct, [], huMem, ?_⟩
      unfold reconcilePlacement
      simp only [hLab, hSub, Bool.not_true, Bool.false_eq_true, ite_false, hP1,
        hOpsEmptyFalse, List.nil_append, statAct]
    | cons act tl =>
      refine ⟨u, act, tl ++ [statAct], huMem, ?_⟩
      unfold reconcilePlacement
      simp only [hLab, hSub, Bool.not_true, Bool.false_eq_true, ite_false, hP1,
        hOpsEmptyFalse, List.cons_append, statAct]

/-! ### Section 5: Open Placement Convergence (`placement_core_esr_proof`) -/

private def PlEffStep (cfg : ClusterConfig) (b : Nat) (s s' : ClusterState) : Prop :=
  OpenPlacementNext cfg s s' ∧
  s.faultsStopped = true ∧
  s.envBudget = b ∧
  s'.envBudget = b

private structure PlSilent (s s' : ClusterState) : Prop where
  tenant : s'.tenant = s.tenant
  rev : s'.rev = s.rev
  workload : s'.workload = s.workload
  units : s'.units = s.units
  nodes : s'.nodes = s.nodes
  history : s'.history = s.history
  plCacheUnitsRev : s'.plCacheUnitsRev = s.plCacheUnitsRev
  plCacheNodesRev : s'.plCacheNodesRev = s.plCacheNodesRev
  plPc : s'.plPc = s.plPc
  plCrashed : s'.plCrashed = s.plCrashed
  faultsStopped : s'.faultsStopped = s.faultsStopped
  envBudget : s'.envBudget = s.envBudget

private theorem plEffStep_cases {cfg : ClusterConfig} {b : Nat} {s s' : ClusterState}
    (h : PlEffStep cfg b s s') :
    PlSilent s s' ∨
    plRestartStep cfg s s' ∨
    plSyncUnitsStep cfg s s' ∨
    plSyncNodesStep cfg s s' ∨
    plStartStep cfg s s' ∨
    plReadStep cfg s s' ∨
    plWriteStep cfg s s' := by
  obtain ⟨hNext, hF, hB, hB'⟩ := h
  rcases hNext with hCom | hPl | hPeer
  · rw [commonStep_post_quiescence_eq hF hCom]
    exact Or.inl ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
  · rcases hPl with h1 | h2 | h3 | h4 | h5 | h6 | hFail
    · exact Or.inr (Or.inl h1)
    · exact Or.inr (Or.inr (Or.inl h2))
    · exact Or.inr (Or.inr (Or.inr (Or.inl h3)))
    · exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inl h4))))
    · exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl h5)))))
    · exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr h6)))))
    · have h0 := hFail.1; rw [hF] at h0; cases h0
  · obtain ⟨hFrame, _, hCrashed, hPc, hCU, hCN, _⟩ := hPeer
    have hBudEq : s'.envBudget = s.envBudget := by omega
    obtain ⟨hRev, hWl, hUn, hNd⟩ := peerStoreBudgetFrame_same_budget_freezes_store hFrame hF hBudEq
    obtain ⟨hTen, _, _, _, _, _, hHistStep, _, hFSImp⟩ := hFrame
    have hHist : s'.history = s.history := by
      simp only [hRev, ite_true] at hHistStep
      exact hHistStep
    have hFS' : s'.faultsStopped = s.faultsStopped := by
      rw [hF]
      exact hFSImp hF
    exact Or.inl ⟨hTen, hRev, hWl, hUn, hNd, hHist, hCU, hCN, hPc, hCrashed, hFS', hBudEq⟩

private theorem plEffStep_store_or_write {cfg : ClusterConfig} {b : Nat} {s s' : ClusterState}
    (h : PlEffStep cfg b s s') :
    (s'.tenant = s.tenant ∧ s'.rev = s.rev ∧ s'.workload = s.workload ∧
     s'.units = s.units ∧ s'.nodes = s.nodes ∧ s'.history = s.history) ∨
    (∃ baseU nodes act rest retries sApp,
      s.plPc = .exec baseU nodes act rest retries false ∧
      applyPlacementAction s act = some sApp ∧
      s' = { sApp with plPc := match findUnit sApp.units act.object.name with
        | some u' => plRecomputeFrom s.tenant u' nodes rest
        | none => .idle }) := by
  rcases plEffStep_cases h with hSil | h1 | h2 | h3 | h4 | h5 | h6
  · exact Or.inl ⟨hSil.tenant, hSil.rev, hSil.workload, hSil.units, hSil.nodes, hSil.history⟩
  · obtain ⟨_, _, rfl⟩ := h1
    exact Or.inl ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩
  · obtain ⟨_, _, _, _, rfl⟩ := h2
    exact Or.inl ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩
  · obtain ⟨_, _, _, _, rfl⟩ := h3
    exact Or.inl ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩
  · obtain ⟨_, _, _, _, _, _, _, rfl⟩ := h4
    exact Or.inl ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩
  · rcases h5 with ⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩ <;>
      exact Or.inl ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩
  · obtain ⟨_, baseU, nodes, act, rest, retries, hPcEq, hBody⟩ := h6
    cases hApp : applyPlacementAction s act with
    | some sApp =>
      simp only [hApp] at hBody
      exact Or.inr ⟨baseU, nodes, act, rest, retries, sApp, hPcEq, hApp, hBody⟩
    | none =>
      simp only [hApp] at hBody
      split at hBody <;> (subst hBody; exact Or.inl ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩)

private structure PlBaseInv (cfg : ClusterConfig) (ns : List NodeCandidate) (b : Nat)
    (s : ClusterState) : Prop where
  openInv : OpenPlInv cfg s
  nodesSt : nodesStable ns s
  faults : s.faultsStopped = true
  bud : s.envBudget = b

private theorem plEffStep_preserves_baseInv {cfg : ClusterConfig} {ns : List NodeCandidate} {b : Nat}
    {s s' : ClusterState} (hSt : PlEffStep cfg b s s') (hI : PlBaseInv cfg ns b s) :
    PlBaseInv cfg ns b s' := by
  have hOpen' := openPlacementNext_preserves_openPlInv hI.openInv hSt.1
  have hF' := (openPlacementNext_post_quiescence_flags hI.faults hSt.1).1
  have hNodesEq : s'.nodes = s.nodes := by
    rcases plEffStep_store_or_write hSt with ⟨_, _, _, _, hNd, _⟩ | ⟨_, _, _, _, _, sApp, _, hApp, rfl⟩
    · exact hNd
    · exact (applyPlacementAction_props hApp).2.2.2.2.1
  exact ⟨hOpen', ⟨by rw [hNodesEq]; exact hI.nodesSt.1, hI.nodesSt.2⟩, hF', hSt.2.2.2⟩

private structure PlRunInv (cfg : ClusterConfig) (ns : List NodeCandidate) (b : Nat)
    (s : ClusterState) : Prop where
  base : PlBaseInv cfg ns b s
  run : s.plCrashed = false

private theorem plEffStep_preserves_runInv {cfg : ClusterConfig} {ns : List NodeCandidate} {b : Nat}
    {s s' : ClusterState} (hSt : PlEffStep cfg b s s') (hI : PlRunInv cfg ns b s) :
    PlRunInv cfg ns b s' :=
  ⟨plEffStep_preserves_baseInv hSt hI.base,
   (openPlacementNext_post_quiescence_flags hI.base.faults hSt.1).2.1 hI.run⟩

private def NodesHistoryFrozenFrom (ns : List NodeCandidate) (p0 : Nat) (s : ClusterState) : Prop :=
  baseRev s ≤ p0 ∧ p0 ≤ s.rev ∧ ∀ r, p0 ≤ r → r ≤ s.rev → (snapAt s r).nodes = ns

private theorem plEffStep_preserves_nodesHistory {cfg : ClusterConfig} {ns : List NodeCandidate}
    {b p0 : Nat} {s s' : ClusterState}
    (hSt : PlEffStep cfg b s s') (hI : PlRunInv cfg ns b s)
    (hNH : NodesHistoryFrozenFrom ns p0 s) :
    NodesHistoryFrozenFrom ns p0 s' := by
  have hI' := plEffStep_preserves_runInv hSt hI
  refine snapHistory_preserved (P := fun sn => sn.nodes = ns)
    hI.base.openInv.2.1 hI'.base.openInv.2.1 hNH.1 hNH.2.1 hNH.2.2 ?_
  rcases plEffStep_store_or_write hSt with ⟨_, hRev, _, _, _, hH⟩ | ⟨_, _, _, _, _, sApp, _, hApp, rfl⟩
  · exact Or.inl ⟨hRev, hH⟩
  · obtain ⟨hRev', hHist', _⟩ := applyPlacementAction_props hApp
    refine Or.inr ⟨hRev', ?_, hI'.base.nodesSt.1⟩
    change sApp.history = s.history ++ [(sApp.rev, currentStoreSnap sApp)]
    rw [hRev']
    exact hHist'

private structure PlS1aInv (cfg : ClusterConfig) (ns : List NodeCandidate) (b p0 : Nat)
    (s : ClusterState) : Prop where
  runInv : PlRunInv cfg ns b s
  nodesFrz : NodesHistoryFrozenFrom ns p0 s
  cacheN : p0 ≤ s.plCacheNodesRev

private theorem plEffStep_preserves_s1aInv {cfg : ClusterConfig} {ns : List NodeCandidate}
    {b p0 : Nat} {s s' : ClusterState}
    (hSt : PlEffStep cfg b s s') (hI : PlS1aInv cfg ns b p0 s) :
    PlS1aInv cfg ns b p0 s' :=
  ⟨plEffStep_preserves_runInv hSt hI.runInv,
   plEffStep_preserves_nodesHistory hSt hI.runInv hI.nodesFrz,
   Nat.le_trans hI.cacheN (openPlacementNext_post_quiescence_flags hI.runInv.base.faults hSt.1).2.2.2⟩

private def plNodesCurrent (ns : List NodeCandidate) (s : ClusterState) : Prop :=
  match s.plPc with
  | .idle => True
  | .readingNodes _ => True
  | .exec _ nodes _ _ _ _ => nodes = ns

private structure PlS1bInv (cfg : ClusterConfig) (ns : List NodeCandidate) (b p0 : Nat)
    (s : ClusterState) : Prop where
  s1a : PlS1aInv cfg ns b p0 s
  pcCur : plNodesCurrent ns s

private theorem plEffStep_preserves_s1bInv {cfg : ClusterConfig} {ns : List NodeCandidate}
    {b p0 : Nat} {s s' : ClusterState}
    (hSt : PlEffStep cfg b s s') (hI : PlS1bInv cfg ns b p0 s) :
    PlS1bInv cfg ns b p0 s' := by
  refine ⟨plEffStep_preserves_s1aInv hSt hI.s1a, ?_⟩
  have hCur := hI.pcCur
  rcases openPlacementNext_post_quiescence_plPc_cases hI.s1a.runInv.base.faults hSt.1 with
      hEq | hStart | hRead | hWrite
  · unfold plNodesCurrent at hCur ⊢
    rw [hEq]
    exact hCur
  · obtain ⟨_, _, _, _, _, _, _, rfl⟩ := hStart
    trivial
  · rcases hRead with ⟨_, u, hPcEq, rfl⟩ | ⟨_, baseU, nodes, act, rest, retries, hPcEq, rfl⟩
    · have hCN : plCacheNodes s = ns :=
        hI.s1a.nodesFrz.2.2 s.plCacheNodesRev hI.s1a.cacheN hI.s1a.runInv.base.openInv.2.2.2.1.2.2
      unfold plNodesCurrent
      dsimp only
      cases reconcilePlacement { tenant := s.tenant, unit := u, nodes := plCacheNodes s } with
      | error _ => trivial
      | ok acts =>
        cases acts with
        | nil => trivial
        | cons _ _ => exact hCN
    · unfold plNodesCurrent at hCur
      rw [hPcEq] at hCur
      unfold plNodesCurrent
      dsimp only
      cases findUnit s.units act.object.name with
      | none => trivial
      | some cur =>
        dsimp only
        cases reconcilePlacement { tenant := s.tenant, unit := cur, nodes := nodes } with
        | error _ => trivial
        | ok acts =>
          dsimp only
          cases plFindActionOfKind act.kind acts with
          | some _ => exact hCur
          | none =>
            dsimp only
            have hN := plRecomputeFrom_nodes s.tenant cur nodes rest
            cases hR : plRecomputeFrom s.tenant cur nodes rest with
            | idle => trivial
            | readingNodes _ => trivial
            | exec _ ns' _ _ _ _ =>
              rw [hR] at hN
              exact hN.trans hCur
  · obtain ⟨_, baseU, nodes, act, rest, retries, hPcEq, hBody⟩ := hWrite
    unfold plNodesCurrent at hCur
    rw [hPcEq] at hCur
    cases hApp : applyPlacementAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      unfold plNodesCurrent
      dsimp only
      cases findUnit sApp.units act.object.name with
      | none => trivial
      | some u' =>
        dsimp only
        have hN := plRecomputeFrom_nodes s.tenant u' nodes rest
        cases hR : plRecomputeFrom s.tenant u' nodes rest with
        | idle => trivial
        | readingNodes _ => trivial
        | exec _ ns' _ _ _ _ =>
          rw [hR] at hN
          exact hN.trans hCur
    | none =>
      simp only [hApp] at hBody
      split at hBody
      · subst hBody; trivial
      · subst hBody
        unfold plNodesCurrent
        dsimp only [decideRetry]
        by_cases hlt : retries < maxImmediateRetries
        · simp only [hlt, ite_true]
          exact hCur
        · simp only [hlt, ite_false]

private theorem plEffStep_s1b_rank_dichotomy {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate} {b p0 : Nat} {s s' : ClusterState}
    (hSt : PlEffStep cfg b s s') (hI : PlS1bInv cfg ns b p0 s) :
    (s'.tenant = s.tenant ∧ s'.rev = s.rev ∧ s'.workload = s.workload ∧
     s'.units = s.units ∧ s'.nodes = s.nodes ∧ s'.history = s.history) ∨
    lex3Lt
      0 (placementSpecMeasure ns s'.units) (placementStatusRank ns s'.units)
      0 (placementSpecMeasure ns s.units) (placementStatusRank ns s.units) := by
  rcases plEffStep_store_or_write hSt with hSame | ⟨baseU, nodes, act, rest, retries, sApp, hPcEq, hApp, rfl⟩
  · exact Or.inl hSame
  · have hCur := hI.pcCur
    unfold plNodesCurrent at hCur
    rw [hPcEq] at hCur
    have hBase := hI.s1a.runInv.base
    have hOpen := hBase.openInv
    have hPlPc := hOpen.2.2.2.2
    unfold PlPcWellFormed at hPlPc
    rw [hPcEq] at hPlPc
    have hActWf : PlActionWellFormed cfg s baseU ns act := by
      rw [← hCur]
      exact hPlPc.2.2.1
    by_cases hPat : act.kind = .patchStatus
    · obtain ⟨_, hSpecEq, hStatLt⟩ := applyPlacementAction_statusRank_lt (d := d)
        hOpen.1 hOpen.2.1 hOpen.2.2.1 hActWf hPat hApp
      exact Or.inr (Or.inr (Or.inr ⟨rfl, hSpecEq, hStatLt⟩))
    · have hSpecLt := applyPlacementAction_specMeasure_lt
        hOpen.1 hOpen.2.1 hOpen.2.2.1 hBase.nodesSt.2 hActWf hPat hApp
      exact Or.inr (Or.inr (Or.inl ⟨rfl, hSpecLt⟩))

private structure PlS2StepInv0 (cfg : ClusterConfig) (ns : List NodeCandidate) (b p0 n2 n3 : Nat)
    (u0 : List UnitItem) (p' : Nat) (s : ClusterState) : Prop where
  s1b : PlS1bInv cfg ns b p0 s
  specEq : placementSpecMeasure ns s.units = n2
  statEq : placementStatusRank ns s.units = n3
  unitsEq : s.units = u0
  unitsFrz : UnitsHistoryFrozenFrom u0 p' s

private structure PlS2StepInv1 (cfg : ClusterConfig) (ns : List NodeCandidate) (b p0 n2 n3 : Nat)
    (u0 : List UnitItem) (p' : Nat) (s : ClusterState) : Prop where
  i0 : PlS2StepInv0 cfg ns b p0 n2 n3 u0 p' s
  cacheU : p' ≤ s.plCacheUnitsRev

private theorem pl_s2_step_rank_lt {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate} {b p0 : Nat} {tr : Trace ClusterState}
    (hEff : always (liftAction (PlEffStep cfg b)) tr)
    (hWFSyncU : weakFairness (plSyncUnitsStep cfg) tr)
    (hWFStart : weakFairness (plStartStep cfg) tr)
    (hWFRead : weakFairness (plReadStep cfg) tr)
    (hWFWrite : weakFairness (plWriteStep cfg) tr)
    (n1 n2 n3 : Nat) (hPos : 0 < n2 ∨ 0 < n3) :
    leadsTo
      (liftState (fun s => PlS1bInv cfg ns b p0 s ∧
        0 = n1 ∧ placementSpecMeasure ns s.units = n2 ∧ placementStatusRank ns s.units = n3))
      (liftState (fun s =>
        (PlS1bInv cfg ns b p0 s ∧ placementSpecMeasure ns s.units = 0 ∧ placementStatusRank ns s.units = 0) ∨
        (PlS1bInv cfg ns b p0 s ∧
          lex3Lt 0 (placementSpecMeasure ns s.units) (placementStatusRank ns s.units) n1 n2 n3))) tr := by
  intro k hAtK
  have hn1 : n1 = 0 := hAtK.2.1.symm
  subst hn1
  let t := suffix tr k
  let s0 := t 0
  let u0 := s0.units
  let p' := s0.rev
  let esc : ClusterState → Prop := fun s =>
    PlS1bInv cfg ns b p0 s ∧
    lex3Lt 0 (placementSpecMeasure ns s.units) (placementStatusRank ns s.units) 0 n2 n3
  let inv0 := PlS2StepInv0 cfg ns b p0 n2 n3 u0 p'
  let inv1 := PlS2StepInv1 cfg ns b p0 n2 n3 u0 p'
  let inv2 : ClusterState → Prop := fun s => inv1 s ∧ s.plPc = .idle
  let inv3 : ClusterState → Prop := fun s =>
    inv1 s ∧ ∃ u act rest,
      s.plPc = .readingNodes u ∧
      u ∈ s.units ∧
      reconcilePlacement { tenant := s.tenant, unit := u, nodes := ns } = .ok (act :: rest)
  let inv4 : ClusterState → Prop := fun s =>
    inv1 s ∧ ∃ baseU nodes act rest retries,
      s.plPc = .exec baseU nodes act rest retries false ∧
      (applyPlacementAction s act).isSome = true
  have hEffT : always (liftAction (PlEffStep cfg b)) t := always_suffix hEff k
  have hInv0Safe : ∀ s s', PlEffStep cfg b s s' → inv0 s → inv0 s' ∨ esc s' := by
    intro s s' hSt h0
    have hI' := plEffStep_preserves_s1bInv hSt h0.s1b
    rcases plEffStep_s1b_rank_dichotomy (d := d) hSt h0.s1b with ⟨_, hRev, _, hUnEq, _, hH⟩ | hLt
    · have hFrz' : UnitsHistoryFrozenFrom u0 p' s' :=
        snapHistory_preserved (P := fun sn => sn.units = u0)
          h0.s1b.s1a.runInv.base.openInv.2.1 hI'.s1a.runInv.base.openInv.2.1
          h0.unitsFrz.1 h0.unitsFrz.2.1 h0.unitsFrz.2.2 (Or.inl ⟨hRev, hH⟩)
      exact Or.inl ⟨hI', by rw [hUnEq]; exact h0.specEq, by rw [hUnEq]; exact h0.statEq,
        by rw [hUnEq]; exact h0.unitsEq, hFrz'⟩
    · rw [h0.specEq, h0.statEq] at hLt
      exact Or.inr ⟨hI', hLt⟩
  have hInv1Safe : ∀ s s', PlEffStep cfg b s s' → inv1 s → inv1 s' ∨ esc s' := by
    intro s s' hSt h1
    rcases hInv0Safe s s' hSt h1.i0 with h0' | hEsc
    · exact Or.inl ⟨h0', Nat.le_trans h1.cacheU
        (openPlacementNext_post_quiescence_flags h1.i0.s1b.s1a.runInv.base.faults hSt.1).2.2.1⟩
    · exact Or.inr hEsc
  have hInv1Caches : ∀ s, inv1 s → plCacheUnits s = s.units ∧ plCacheNodes s = ns := by
    intro s h1
    have hOpen := h1.i0.s1b.s1a.runInv.base.openInv
    have hUEq : plCacheUnits s = s.units := by
      unfold plCacheUnits
      rw [h1.i0.unitsFrz.2.2 s.plCacheUnitsRev h1.cacheU hOpen.2.2.2.1.1.2, h1.i0.unitsEq]
    have hNEq : plCacheNodes s = ns :=
      h1.i0.s1b.s1a.nodesFrz.2.2 s.plCacheNodesRev h1.i0.s1b.s1a.cacheN hOpen.2.2.2.1.2.2
    exact ⟨hUEq, hNEq⟩
  have hP21 : leadsTo (liftState (fun s => inv0 s ∧ p' ≤ s.rev))
      (liftState (fun s => inv1 s ∨ esc s)) t :=
    leadsTo_weaken (fun _ h => h)
      (fun _ h => by rcases h with ⟨h0, hCU⟩ | hEsc; exact Or.inl ⟨h0, hCU⟩; exact Or.inr hEsc)
      (leadsTo_cache_catchup_or (Step := PlEffStep cfg b) (syncStep := plSyncUnitsStep cfg)
        (inv := inv0) (esc := esc) (getRev := fun s => s.rev) (getCacheRev := fun s => s.plCacheUnitsRev) p'
        hInv0Safe
        (fun _ _ hSt _ => openPlacementNext_rev_le hSt.1)
        (fun _ _ hSt h0 => (openPlacementNext_post_quiescence_flags h0.s1b.s1a.runInv.base.faults hSt.1).2.2.1)
        (fun _ _ _ hSync _ => by obtain ⟨_, _, hLt, _, rfl⟩ := hSync; exact hLt)
        (fun _ h0 hLt => plSyncUnitsStep_enabled h0.s1b.s1a.runInv.run hLt)
        hEffT (weakFairness_suffix hWFSyncU k))
  have hP22 : leadsTo (liftState inv1) (liftState (fun s => inv2 s ∨ esc s)) t :=
    leadsTo_pl_drain_to_idle_or (Step := PlEffStep cfg b) (inv := inv1) (esc := esc)
      hInv1Safe
      (fun _ h1 => h1.i0.s1b.s1a.runInv.run)
      (fun _ _ hSt h1 => by
        rcases openPlacementNext_post_quiescence_plPc_cases h1.i0.s1b.s1a.runInv.base.faults hSt.1 with
            hc1 | hc2 | hc3 | hc4
        · exact Or.inl hc1
        · exact Or.inr (Or.inl hc2)
        · exact Or.inr (Or.inr (Or.inl hc3))
        · exact Or.inr (Or.inr (Or.inr (Or.inl hc4))))
      hEffT (weakFairness_suffix hWFRead k) (weakFairness_suffix hWFWrite k)
  have hP23 : leadsTo (liftState inv2) (liftState (fun s => inv3 s ∨ esc s)) t := by
    refine wf1_rule (Next := PlEffStep cfg b) (a := plStartStep cfg) ?_ ?_ ?_ hEffT
      (weakFairness_suffix hWFStart k)
    · intro s s' hSt ⟨h1, hIdle⟩
      rcases hInv1Safe s s' hSt h1 with h1' | hEsc
      · rcases openPlacementNext_post_quiescence_plPc_cases h1.i0.s1b.s1a.runInv.base.faults hSt.1 with
            hEq | hStart | hRead | hWrite
        · exact Or.inl ⟨h1', by rw [hEq, hIdle]⟩
        · obtain ⟨_, _, u, act, rest, huCache, hRec, rfl⟩ := hStart
          obtain ⟨hCU, hCN⟩ := hInv1Caches s h1
          rw [hCU] at huCache
          rw [hCN] at hRec
          exact Or.inr (Or.inl ⟨h1', u, act, rest, rfl, huCache, hRec⟩)
        · rcases hRead with ⟨_, _, hR, _⟩ | ⟨_, _, _, _, _, _, hR, _⟩ <;> (rw [hIdle] at hR; cases hR)
        · obtain ⟨_, _, _, _, _, _, hW, _⟩ := hWrite; rw [hIdle] at hW; cases hW
      · exact Or.inr (Or.inr hEsc)
    · intro s s' hSt hStart ⟨h1, _⟩
      rcases hInv1Safe s s' hSt h1 with h1' | hEsc
      · obtain ⟨_, _, u, act, rest, huCache, hRec, rfl⟩ := hStart
        obtain ⟨hCU, hCN⟩ := hInv1Caches s h1
        rw [hCU] at huCache
        rw [hCN] at hRec
        exact Or.inl ⟨h1', u, act, rest, rfl, huCache, hRec⟩
      · exact Or.inr hEsc
    · intro s ⟨h1, hIdle⟩
      obtain ⟨hCU, hCN⟩ := hInv1Caches s h1
      have hRankPos : 0 < placementSpecRank ns s.units ∨ 0 < placementStatusRank ns s.units := by
        rcases hPos with h2 | h3
        · left
          by_cases h0 : placementSpecRank ns s.units = 0
          · have hM0 : placementSpecMeasure ns s.units = 0 := (placementSpecMeasure_eq_zero_iff ns s.units).mpr h0
            rw [h1.i0.specEq] at hM0
            omega
          · omega
        · right; rw [h1.i0.statEq]; exact h3
      obtain ⟨u, act, rest, huMem, hRec⟩ := exists_reconcilePlacement_nonempty_of_rank_pos
        h1.i0.s1b.s1a.runInv.base.openInv.1 hRankPos
      refine ⟨{ s with plPc := .readingNodes u, lastActor := none, lastRequest := none },
        h1.i0.s1b.s1a.runInv.run, hIdle, u, act, rest,
        by rw [hCU]; exact huMem, by rw [hCN]; exact hRec, rfl⟩
  have hP24 : leadsTo (liftState inv3) (liftState (fun s => inv4 s ∨ esc s)) t := by
    refine wf1_rule (Next := PlEffStep cfg b) (a := plReadStep cfg) ?_ ?_ ?_ hEffT
      (weakFairness_suffix hWFRead k)
    · intro s s' hSt ⟨h1, u, act, rest, hPcEq, huMem, hRec⟩
      rcases hInv1Safe s s' hSt h1 with h1' | hEsc
      · rcases openPlacementNext_post_quiescence_plPc_cases h1.i0.s1b.s1a.runInv.base.faults hSt.1 with
            hEq | hStart | hRead | hWrite
        · have hUnEq : s'.units = s.units := by rw [h1'.i0.unitsEq, h1.i0.unitsEq]
          have hTenEq : s'.tenant = s.tenant := by
            rw [h1'.i0.s1b.s1a.runInv.base.openInv.1.1, h1.i0.s1b.s1a.runInv.base.openInv.1.1]
          exact Or.inl ⟨h1', u, act, rest, by rw [hEq, hPcEq], by rw [hUnEq]; exact huMem,
            by rw [hTenEq]; exact hRec⟩
        · have hId := hStart.2.1; rw [hPcEq] at hId; cases hId
        · rcases hRead with ⟨_, u1, hR, rfl⟩ | ⟨_, _, _, _, _, _, hR, _⟩
          · rw [hPcEq] at hR; cases hR
            have hCN := (hInv1Caches s h1).2
            have hSome := applyPlacementAction_isSome_of_reconcile
              h1.i0.s1b.s1a.runInv.base.openInv.1 huMem hRec
            have hRec' : reconcilePlacement { tenant := s.tenant, unit := u, nodes := plCacheNodes s } =
                .ok (act :: rest) := by rw [hCN]; exact hRec
            refine Or.inr (Or.inl ⟨h1', u, plCacheNodes s, act, rest, 0, ?_, ?_⟩)
            · simp only [hRec']
            · exact applyPlacementAction_isSome_of_units_eq (s1 := s) rfl hSome
          · rw [hPcEq] at hR; cases hR
        · obtain ⟨_, _, _, _, _, _, hW, _⟩ := hWrite; rw [hPcEq] at hW; cases hW
      · exact Or.inr (Or.inr hEsc)
    · intro s s' hSt hRead ⟨h1, u, act, rest, hPcEq, huMem, hRec⟩
      rcases hInv1Safe s s' hSt h1 with h1' | hEsc
      · rcases hRead with ⟨_, u1, hR, rfl⟩ | ⟨_, _, _, _, _, _, hR, _⟩
        · rw [hPcEq] at hR; cases hR
          have hCN := (hInv1Caches s h1).2
          have hSome := applyPlacementAction_isSome_of_reconcile
            h1.i0.s1b.s1a.runInv.base.openInv.1 huMem hRec
          have hRec' : reconcilePlacement { tenant := s.tenant, unit := u, nodes := plCacheNodes s } =
              .ok (act :: rest) := by rw [hCN]; exact hRec
          refine Or.inl ⟨h1', u, plCacheNodes s, act, rest, 0, ?_, ?_⟩
          · simp only [hRec']
          · exact applyPlacementAction_isSome_of_units_eq (s1 := s) rfl hSome
        · rw [hPcEq] at hR; cases hR
      · exact Or.inr hEsc
    · intro s ⟨h1, u, _, _, hPcEq, _, _⟩
      exact plReadStep_enabled_reading h1.i0.s1b.s1a.runInv.run hPcEq
  have hP25 : leadsTo (liftState inv4) (liftState esc) t := by
    refine wf1_rule (Next := PlEffStep cfg b) (a := plWriteStep cfg) ?_ ?_ ?_ hEffT
      (weakFairness_suffix hWFWrite k)
    · intro s s' hSt ⟨h1, baseU, nodes, act, rest, retries, hPcEq, hSome⟩
      rcases hInv1Safe s s' hSt h1 with h1' | hEsc
      · rcases openPlacementNext_post_quiescence_plPc_cases h1.i0.s1b.s1a.runInv.base.faults hSt.1 with
            hEq | hStart | hRead | hWrite
        · have hUnEq : s'.units = s.units := by rw [h1'.i0.unitsEq, h1.i0.unitsEq]
          exact Or.inl ⟨h1', baseU, nodes, act, rest, retries, by rw [hEq, hPcEq],
            applyPlacementAction_isSome_of_units_eq hUnEq hSome⟩
        · have hId := hStart.2.1; rw [hPcEq] at hId; cases hId
        · rcases hRead with ⟨_, _, hR, _⟩ | ⟨_, _, _, _, _, _, hR, _⟩ <;> (rw [hPcEq] at hR; cases hR)
        · obtain ⟨_, b1, n1, a1, r1, ret1, hW, hBody⟩ := hWrite
          rw [hPcEq] at hW; cases hW
          cases hApp : applyPlacementAction s act with
          | none => rw [hApp] at hSome; cases hSome
          | some sApp =>
            simp only [hApp] at hBody; subst hBody
            have hCur := h1.i0.s1b.pcCur
            unfold plNodesCurrent at hCur
            rw [hPcEq] at hCur
            have hBase := h1.i0.s1b.s1a.runInv.base
            have hOpen := hBase.openInv
            have hPlPc := hOpen.2.2.2.2
            unfold PlPcWellFormed at hPlPc
            rw [hPcEq] at hPlPc
            have hActWf : PlActionWellFormed cfg s baseU ns act := by
              rw [← hCur]; exact hPlPc.2.2.1
            have hLt : lex3Lt
                0 (placementSpecMeasure ns sApp.units) (placementStatusRank ns sApp.units)
                0 (placementSpecMeasure ns s.units) (placementStatusRank ns s.units) := by
              by_cases hPat : act.kind = .patchStatus
              · obtain ⟨_, hSpecEq, hStatLt⟩ := applyPlacementAction_statusRank_lt (d := d)
                  hOpen.1 hOpen.2.1 hOpen.2.2.1 hActWf hPat hApp
                exact Or.inr (Or.inr ⟨rfl, hSpecEq, hStatLt⟩)
              · have hSpecLt := applyPlacementAction_specMeasure_lt
                  hOpen.1 hOpen.2.1 hOpen.2.2.1 hBase.nodesSt.2 hActWf hPat hApp
                exact Or.inr (Or.inl ⟨rfl, hSpecLt⟩)
            rw [h1.i0.specEq, h1.i0.statEq] at hLt
            exact Or.inr ⟨h1'.i0.s1b, hLt⟩
      · exact Or.inr hEsc
    · intro s s' hSt hWrite ⟨h1, baseU, nodes, act, rest, retries, hPcEq, hSome⟩
      have hI' := plEffStep_preserves_s1bInv hSt h1.i0.s1b
      obtain ⟨_, b1, n1, a1, r1, ret1, hW, hBody⟩ := hWrite
      rw [hPcEq] at hW; cases hW
      cases hApp : applyPlacementAction s act with
      | none => rw [hApp] at hSome; cases hSome
      | some sApp =>
        simp only [hApp] at hBody; subst hBody
        have hCur := h1.i0.s1b.pcCur
        unfold plNodesCurrent at hCur
        rw [hPcEq] at hCur
        have hBase := h1.i0.s1b.s1a.runInv.base
        have hOpen := hBase.openInv
        have hPlPc := hOpen.2.2.2.2
        unfold PlPcWellFormed at hPlPc
        rw [hPcEq] at hPlPc
        have hActWf : PlActionWellFormed cfg s baseU ns act := by
          rw [← hCur]; exact hPlPc.2.2.1
        have hLt : lex3Lt
            0 (placementSpecMeasure ns sApp.units) (placementStatusRank ns sApp.units)
            0 (placementSpecMeasure ns s.units) (placementStatusRank ns s.units) := by
          by_cases hPat : act.kind = .patchStatus
          · obtain ⟨_, hSpecEq, hStatLt⟩ := applyPlacementAction_statusRank_lt (d := d)
              hOpen.1 hOpen.2.1 hOpen.2.2.1 hActWf hPat hApp
            exact Or.inr (Or.inr ⟨rfl, hSpecEq, hStatLt⟩)
          · have hSpecLt := applyPlacementAction_specMeasure_lt
              hOpen.1 hOpen.2.1 hOpen.2.2.1 hBase.nodesSt.2 hActWf hPat hApp
            exact Or.inr (Or.inl ⟨rfl, hSpecLt⟩)
        rw [h1.i0.specEq, h1.i0.statEq] at hLt
        exact ⟨hI', hLt⟩
    · intro s ⟨h1, baseU, nodes, act, rest, retries, hPcEq, _⟩
      exact plWriteStep_enabled h1.i0.s1b.s1a.runInv.run hPcEq
  have hChain : leadsTo (liftState (fun s => inv0 s ∧ p' ≤ s.rev)) (liftState esc) t :=
    leadsTo_or_elim
      (leadsTo_or_trans
        (leadsTo_or_trans
          (leadsTo_or_trans hP21 hP22)
          hP23)
        hP24)
      hP25
  have hInit0 : liftState (fun s => inv0 s ∧ p' ≤ s.rev) t :=
    ⟨⟨hAtK.1, hAtK.2.2.1, hAtK.2.2.2, rfl,
      snapHistory_init (P := fun sn => sn.units = u0) hAtK.1.s1a.runInv.base.openInv.2.1 rfl⟩,
     Nat.le_refl _⟩
  have hEv := hChain 0 (by rw [suffix_zero]; exact hInit0)
  rw [suffix_zero] at hEv
  exact eventually_mono (fun _ h => Or.inr h) hEv

theorem placement_core_esr_proof (cfg : ClusterConfig) (d : DesiredWorkload) (ns : List NodeCandidate)
    (tr : Trace ClusterState)
    (hSpec : OpenPlacementSpec cfg tr)
    (_hRely : always (PlacementRely cfg) tr) :
    leadsTo (always (fun t =>
        liftState (workloadMatched cfg d) t ∧
        liftState (nodesStable ns) t))
      (always (liftState (placementMatched ns))) tr := by
  obtain ⟨hInit, hNext, hFaults, hWFRestart, hWFSyncU, hWFSyncN, hWFStart, hWFRead, hWFWrite⟩ := hSpec
  have hInvAll : always (liftState (OpenPlInv cfg)) tr := always_openPlInv hInit hNext
  have hBudNonInc : ∀ k, (tr (k + 1)).envBudget ≤ (tr k).envBudget := fun k =>
    openPlacementNext_envBudget_le ((liftAction_suffix _ tr k).mp (hNext k))
  obtain ⟨kBud, hkBud⟩ := eventually_const_of_noninc (f := fun s : ClusterState => s.envBudget) hBudNonInc
  let b := (tr kBud).envBudget
  have hEvBud : eventually (always (liftState (fun s => s.envBudget = b))) tr := by
    refine ⟨kBud, fun j => ?_⟩
    change (tr (0 + j + kBud)).envBudget = b
    have hIdx : 0 + j + kBud = kBud + j := by omega
    rw [hIdx]
    exact hkBud j
  have hEvFB : eventually (always (fun t =>
      liftState (fun s => s.faultsStopped = true) t ∧
      liftState (fun s => s.envBudget = b) t)) tr :=
    eventually_always_and hFaults hEvBud
  intro k0 hPrem0
  obtain ⟨m, hm⟩ := eventually_always_shift (k := k0) hEvFB
  let t := suffix (suffix tr k0) m
  have hEqT : t = suffix tr (k0 + m) := suffix_suffix tr k0 m
  have hNextT : always (liftAction (OpenPlacementNext cfg)) t := by
    rw [hEqT]; exact always_suffix hNext (k0 + m)
  have hInvT : always (liftState (OpenPlInv cfg)) t := by
    rw [hEqT]; exact always_suffix hInvAll (k0 + m)
  have hPremT := always_suffix hPrem0 m
  have hEffT : always (liftAction (PlEffStep cfg b)) t := by
    intro j
    rw [liftAction_suffix]
    exact ⟨(liftAction_suffix _ t j).mp (hNextT j),
      (liftState_suffix _ t j).mp (hm j).1,
      (liftState_suffix _ t j).mp (hm j).2,
      (liftState_suffix _ t (j + 1)).mp (hm (j + 1)).2⟩
  have hBase0 : liftState (PlBaseInv cfg ns b) t :=
    ⟨always_now hInvT, (always_now hPremT).2, (always_now hm).1, (always_now hm).2⟩
  -- S0: restart placement controller
  have hS0Lead := leadsTo_pl_restarted (cfg := cfg) (Step := PlEffStep cfg b) (inv := PlBaseInv cfg ns b)
    (fun _ _ hSt hI => plEffStep_preserves_baseInv hSt hI)
    (fun _ hI => hI.faults)
    (fun _ _ hSt hI hRun => (openPlacementNext_post_quiescence_flags hI.faults hSt.1).2.1 hRun)
    hEffT (by rw [hEqT]; exact weakFairness_suffix hWFRestart (k0 + m))
  have hEvS0 := hS0Lead 0 (by rw [suffix_zero]; exact hBase0)
  rw [suffix_zero] at hEvS0
  obtain ⟨kS0, hkS0⟩ := hEvS0
  let t0 := suffix t kS0
  have hEqT0 : t0 = suffix tr (k0 + m + kS0) := by
    dsimp only [t0]; rw [hEqT, suffix_suffix]
  have hEffT0 : always (liftAction (PlEffStep cfg b)) t0 := always_suffix hEffT kS0
  have hRun0 : PlRunInv cfg ns b (t0 0) :=
    let h := always_now hkS0
    ⟨h.1, h.2⟩
  -- S1a: catch up plCacheNodesRev to p0 := (t0 0).rev
  let p0 := (t0 0).rev
  have hNH0 : NodesHistoryFrozenFrom ns p0 (t0 0) :=
    snapHistory_init (P := fun sn => sn.nodes = ns) hRun0.base.openInv.2.1 hRun0.base.nodesSt.1
  have hS1aLead := leadsTo_cache_catchup (Step := PlEffStep cfg b) (syncStep := plSyncNodesStep cfg)
    (inv := fun s => PlRunInv cfg ns b s ∧ NodesHistoryFrozenFrom ns p0 s)
    (getRev := fun s => s.rev) (getCacheRev := fun s => s.plCacheNodesRev) p0
    (fun _ _ hSt h => ⟨plEffStep_preserves_runInv hSt h.1, plEffStep_preserves_nodesHistory hSt h.1 h.2⟩)
    (fun _ _ hSt _ => openPlacementNext_rev_le hSt.1)
    (fun _ _ hSt h => (openPlacementNext_post_quiescence_flags h.1.base.faults hSt.1).2.2.2)
    (fun _ _ _ hSync _ => by obtain ⟨_, _, hLt, _, rfl⟩ := hSync; exact hLt)
    (fun _ h hLt => plSyncNodesStep_enabled h.1.run hLt)
    hEffT0 (by rw [hEqT0]; exact weakFairness_suffix hWFSyncN (k0 + m + kS0))
  have hEvS1a := hS1aLead 0 (by rw [suffix_zero]; exact ⟨⟨hRun0, hNH0⟩, Nat.le_refl _⟩)
  rw [suffix_zero] at hEvS1a
  obtain ⟨k1a, hk1a⟩ := hEvS1a
  let t1a := suffix t0 k1a
  have hEqT1a : t1a = suffix tr (k0 + m + kS0 + k1a) := by
    dsimp only [t1a]; rw [hEqT0, suffix_suffix]
  have hEffT1a : always (liftAction (PlEffStep cfg b)) t1a := always_suffix hEffT0 k1a
  have hS1a0 : PlS1aInv cfg ns b p0 (t1a 0) :=
    let h := always_now hk1a
    ⟨h.1.1, h.1.2, h.2⟩
  -- S1b: drain stale-nodes plPc to .idle → permanent plNodesCurrent ns
  have hDrain1b := leadsTo_pl_drain_to_idle (Step := PlEffStep cfg b) (inv := PlS1aInv cfg ns b p0)
    (fun _ _ hSt hI => plEffStep_preserves_s1aInv hSt hI)
    (fun _ hI => hI.runInv.run)
    (fun _ _ hSt hI => openPlacementNext_post_quiescence_plPc_cases hI.runInv.base.faults hSt.1)
    hEffT1a
    (by rw [hEqT1a]; exact weakFairness_suffix hWFRead (k0 + m + kS0 + k1a))
    (by rw [hEqT1a]; exact weakFairness_suffix hWFWrite (k0 + m + kS0 + k1a))
  have hS1bLead : leadsTo (liftState (PlS1aInv cfg ns b p0)) (always (liftState (PlS1bInv cfg ns b p0))) t1a :=
    stable_leadsTo_always_state hEffT1a (fun _ _ hSt hI => plEffStep_preserves_s1bInv hSt hI)
      (leadsTo_weaken (fun _ h => h)
        (fun _ h => ⟨h.1, by unfold plNodesCurrent; rw [h.2]; trivial⟩) hDrain1b)
  have hEvS1b := hS1bLead 0 (by rw [suffix_zero]; exact hS1a0)
  rw [suffix_zero] at hEvS1b
  obtain ⟨k1b, hk1b⟩ := hEvS1b
  let t1b := suffix t1a k1b
  have hEqT1b : t1b = suffix tr (k0 + m + kS0 + k1a + k1b) := by
    dsimp only [t1b]; rw [hEqT1a, suffix_suffix]
  have hEffT1b : always (liftAction (PlEffStep cfg b)) t1b := always_suffix hEffT1a k1b
  have hS1b0 : PlS1bInv cfg ns b p0 (t1b 0) := always_now hk1b
  -- S2: (placementSpecMeasure, placementStatusRank) reaches (0, 0) and stays (0, 0)
  let done : ClusterState → Prop := fun s =>
    PlS1bInv cfg ns b p0 s ∧ placementSpecMeasure ns s.units = 0 ∧ placementStatusRank ns s.units = 0
  have hDoneStable : ∀ s s', PlEffStep cfg b s s' → done s → done s' := by
    intro s s' hSt ⟨hI, hPs0, hPt0⟩
    have hI' := plEffStep_preserves_s1bInv hSt hI
    rcases plEffStep_s1b_rank_dichotomy (d := d) hSt hI with ⟨_, _, _, hUnEq, _, _⟩ | hLt
    · exact ⟨hI', by rw [hUnEq]; exact hPs0, by rw [hUnEq]; exact hPt0⟩
    · rw [hPs0, hPt0] at hLt
      rcases hLt with h1 | ⟨_, h2⟩ | ⟨_, _, h3⟩ <;> omega
  have hS2Reach : leadsTo (liftState (PlS1bInv cfg ns b p0)) (liftState done) t1b := by
    apply leadsTo_lex3_rank
      (r1 := fun _ => 0)
      (r2 := fun s => placementSpecMeasure ns s.units)
      (r3 := fun s => placementStatusRank ns s.units)
    intro n1 n2 n3
    by_cases hZero : n2 = 0 ∧ n3 = 0
    · refine leadsTo_of_entails (fun _ h => Or.inl ⟨h.1, ?_, ?_⟩)
      · rw [h.2.2.1, hZero.1]
      · rw [h.2.2.2, hZero.2]
    · have hPos : 0 < n2 ∨ 0 < n3 := by omega
      exact pl_s2_step_rank_lt (d := d) hEffT1b
        (by rw [hEqT1b]; exact weakFairness_suffix hWFSyncU (k0 + m + kS0 + k1a + k1b))
        (by rw [hEqT1b]; exact weakFairness_suffix hWFStart (k0 + m + kS0 + k1a + k1b))
        (by rw [hEqT1b]; exact weakFairness_suffix hWFRead (k0 + m + kS0 + k1a + k1b))
        (by rw [hEqT1b]; exact weakFairness_suffix hWFWrite (k0 + m + kS0 + k1a + k1b))
        n1 n2 n3 hPos
  have hS2Lead := stable_leadsTo_always_state hEffT1b hDoneStable hS2Reach
  have hEvS2 := hS2Lead 0 (by rw [suffix_zero]; exact hS1b0)
  rw [suffix_zero] at hEvS2
  obtain ⟨k2, hk2⟩ := hEvS2
  refine ⟨m + kS0 + k1a + k1b + k2, ?_⟩
  have hEqFin : suffix (suffix tr k0) (m + kS0 + k1a + k1b + k2) = suffix t1b k2 := by
    rw [suffix_suffix, hEqT1b, suffix_suffix]
    exact congrArg (suffix tr) (by omega)
  rw [hEqFin]
  refine always_mono (fun u h => ?_) hk2
  obtain ⟨hI, hPs0, hPt0⟩ := h
  exact ⟨hI.s1a.runInv.base.nodesSt.1, by
    unfold placementRank
    rw [(placementSpecMeasure_eq_zero_iff ns (u 0).units).mp hPs0, hPt0]⟩

end Nayutar.Esr.ProofOpen
