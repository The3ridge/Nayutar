import Nayutar.Proofs.Esr.Base

set_option autoImplicit false

open Nayutar.Temporal

namespace Nayutar.Esr.ProofGuar

open Nayutar.Esr.ProofBase

/-! ### Section 1: Action Frame Lemmas, List Helpers, and Placement Helpers -/

theorem plFindActionOfKind_mem {kind : ActionKind} {acts : List Action} {act : Action}
    (h : plFindActionOfKind kind acts = some act) :
    act ∈ acts ∧ act.kind = kind := by
  induction acts with
  | nil => simp only [plFindActionOfKind] at h; cases h
  | cons a rest ih =>
    simp only [plFindActionOfKind] at h
    cases hk : (a.kind == kind)
    · simp only [hk, Bool.false_eq_true, ite_false] at h
      obtain ⟨hm, heq⟩ := ih h
      exact ⟨List.mem_cons_of_mem a hm, heq⟩
    · simp only [hk, ite_true] at h
      cases h
      exact ⟨List.mem_cons_self, beq_iff_eq.mp hk⟩

theorem filter_length_append_false {α : Type} (l : List α) (x : α) (p : α → Bool)
    (hpF : p x = false) :
    ((l ++ [x]).filter p).length = (l.filter p).length := by
  induction l with
  | nil => simp only [List.nil_append, List.filter, hpF]
  | cons y ys ih =>
    cases hpy : p y
    · simp only [List.cons_append, List.filter, hpy, ih]
    · simp only [List.cons_append, List.filter, hpy, List.length_cons, ih]

theorem updateUnitByName_filter_le (target : String) (f : UnitItem → UnitItem)
    (p : UnitItem → Bool) (us : List UnitItem)
    (hImp : ∀ u, u ∈ us → u.name = target → p (f u) = true → p u = true) :
    ((updateUnitByName target f us).filter p).length ≤ (us.filter p).length := by
  induction us with
  | nil => exact Nat.le_refl 0
  | cons x xs ih =>
    simp only [updateUnitByName]
    cases hxt : (x.name == target)
    · simp only [Bool.false_eq_true, ite_false]
      have hRest := ih (fun u hu => hImp u (List.mem_cons_of_mem x hu))
      cases hpx : p x <;> simp only [List.filter, hpx, List.length_cons] <;> omega
    · simp only [ite_true]
      have hxEq := beq_iff_eq.mp hxt
      cases hpf : p (f x)
      · cases hpx : p x <;> simp only [List.filter, hpf, hpx, List.length_cons] <;> omega
      · have hpx : p x = true := hImp x List.mem_cons_self hxEq hpf
        simp only [List.filter, hpf, hpx, List.length_cons]
        omega

theorem updateUnitByName_filter_eq (target : String) (f : UnitItem → UnitItem)
    (p : UnitItem → Bool) (us : List UnitItem)
    (hEq : ∀ u, u ∈ us → u.name = target → p (f u) = p u) :
    ((updateUnitByName target f us).filter p).length = (us.filter p).length := by
  induction us with
  | nil => rfl
  | cons x xs ih =>
    simp only [updateUnitByName]
    cases hxt : (x.name == target)
    · simp only [Bool.false_eq_true, ite_false]
      have hRest := ih (fun u hu => hEq u (List.mem_cons_of_mem x hu))
      cases hpx : p x <;> simp only [List.filter, hpx, List.length_cons, hRest]
    · simp only [ite_true]
      have hxEq := beq_iff_eq.mp hxt
      have hpf : p (f x) = p x := hEq x List.mem_cons_self hxEq
      cases hpx : p x <;> simp only [List.filter, hpf, hpx, List.length_cons]

theorem updateUnitByName_filter_lt (target : String) (f : UnitItem → UnitItem)
    (p : UnitItem → Bool) {us : List UnitItem} {u0 : UnitItem}
    (hnd : unitsNoDup us) (hMem : u0 ∈ us) (hName : u0.name = target)
    (hp0 : p u0 = true) (hpf0 : p (f u0) = false) :
    ((updateUnitByName target f us).filter p).length < (us.filter p).length := by
  induction us with
  | nil => cases hMem
  | cons x xs ih =>
    obtain ⟨hxNone, hndXs⟩ := hnd
    simp only [updateUnitByName]
    rcases List.mem_cons.mp hMem with rfl | hMem'
    · simp only [hName, beq_self_eq_true, ite_true, List.filter, hp0, hpf0, List.length_cons]
      omega
    · have hne : x.name ≠ target := by
        rw [← hName]
        exact fun heq => not_mem_of_findUnit_none hxNone u0 hMem' heq.symm
      have hbeq : (x.name == target) = false := by
        cases h : (x.name == target)
        · rfl
        · exact False.elim (hne (beq_iff_eq.mp h))
      simp only [hbeq, Bool.false_eq_true, ite_false]
      have hlt := ih hndXs hMem'
      cases hpx : p x <;> simp only [List.filter, hpx, List.length_cons] <;> omega

theorem removeUnitByName_filter_le (target : String) (p : UnitItem → Bool) (us : List UnitItem) :
    ((removeUnitByName target us).filter p).length ≤ (us.filter p).length := by
  induction us with
  | nil => exact Nat.le_refl 0
  | cons x xs ih =>
    simp only [removeUnitByName]
    cases (x.name == target)
    · simp only [Bool.false_eq_true, ite_false]
      cases hpx : p x <;> simp only [List.filter, hpx, List.length_cons] <;> omega
    · simp only [ite_true]
      cases hpx : p x <;> simp only [List.filter, hpx, List.length_cons] <;> omega

theorem removeUnitByName_filter_lt (target : String) (p : UnitItem → Bool)
    {us : List UnitItem} {u0 : UnitItem}
    (hMem : u0 ∈ us) (hName : u0.name = target) (hp0 : p u0 = true) :
    ((removeUnitByName target us).filter p).length < (us.filter p).length := by
  induction us with
  | nil => cases hMem
  | cons x xs ih =>
    simp only [removeUnitByName]
    rcases List.mem_cons.mp hMem with rfl | hMem'
    · simp only [hName, beq_self_eq_true, ite_true, List.filter, hp0, List.length_cons]
      have hle := removeUnitByName_filter_le target p xs
      omega
    · have hlt := ih hMem'
      cases (x.name == target)
      · simp only [Bool.false_eq_true, ite_false]
        cases hpx : p x <;> simp only [List.filter, hpx, List.length_cons] <;> omega
      · simp only [ite_true]
        cases hpx : p x <;> simp only [List.filter, hpx, List.length_cons] <;> omega

theorem applyWorkloadAction_props {s s' : ClusterState} {act : Action}
    (hApp : applyWorkloadAction s act = some s') :
    s'.rev = s.rev + 1 ∧
    s'.history = s.history ++ [(s.rev + 1, currentStoreSnap s')] ∧
    s'.tenant = s.tenant ∧
    s'.nodes = s.nodes ∧
    s'.faultsStopped = s.faultsStopped ∧
    s'.wlCrashed = s.wlCrashed ∧
    s'.plCrashed = s.plCrashed ∧
    s'.wlCacheWlRev = s.wlCacheWlRev ∧
    s'.wlCacheUnitsRev = s.wlCacheUnitsRev ∧
    s'.plCacheUnitsRev = s.plCacheUnitsRev ∧
    s'.plCacheNodesRev = s.plCacheNodesRev ∧
    s'.wlPc = s.wlPc ∧
    s'.plPc = s.plPc ∧
    s'.envBudget = s.envBudget ∧
    s'.lastActor = some .workload ∧
    s'.lastRequest = some act.toRequest := by
  have hCommit : ∀ wl' units',
      let st := commitStore s wl' units' s.nodes (some .workload) (some act.toRequest)
      st.rev = s.rev + 1 ∧
      st.history = s.history ++ [(s.rev + 1, currentStoreSnap st)] ∧
      st.tenant = s.tenant ∧
      st.nodes = s.nodes ∧
      st.faultsStopped = s.faultsStopped ∧
      st.wlCrashed = s.wlCrashed ∧
      st.plCrashed = s.plCrashed ∧
      st.wlCacheWlRev = s.wlCacheWlRev ∧
      st.wlCacheUnitsRev = s.wlCacheUnitsRev ∧
      st.plCacheUnitsRev = s.plCacheUnitsRev ∧
      st.plCacheNodesRev = s.plCacheNodesRev ∧
      st.wlPc = s.wlPc ∧
      st.plPc = s.plPc ∧
      st.envBudget = s.envBudget ∧
      st.lastActor = some .workload ∧
      st.lastRequest = some act.toRequest :=
    fun _ _ => ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
  unfold applyWorkloadAction at hApp
  cases hk : act.kind <;> simp only [hk] at hApp
  · cases hds : act.unitSpec with
    | none => simp only [hds] at hApp; cases hApp
    | some ds =>
      simp only [hds] at hApp
      split at hApp
      · cases hf : findUnit s.units act.object.name with
        | some _ => simp only [hf] at hApp; cases hApp
        | none => simp only [hf] at hApp; cases hApp; exact hCommit _ _
      · cases hf : findUnit s.units act.object.name with
        | none => simp only [hf] at hApp; cases hApp
        | some cur =>
          simp only [hf] at hApp
          split at hApp
          · cases hApp
          · cases hApp; exact hCommit _ _
  · cases hds : act.unitSpec with
    | none => simp only [hds] at hApp; cases hApp
    | some ds =>
      simp only [hds] at hApp
      split at hApp
      · cases hApp
      · cases hf : findUnit s.units act.object.name with
        | none => simp only [hf] at hApp; cases hApp
        | some cur =>
          simp only [hf] at hApp
          split at hApp
          · cases hApp
          · cases hApp; exact hCommit _ _
  · cases hf : findUnit s.units act.object.name with
    | none => simp only [hf] at hApp; cases hApp
    | some cur =>
      simp only [hf] at hApp
      split at hApp
      · cases hApp
      · cases hApp; exact hCommit _ _
  · cases hst : act.workloadStatus with
    | none => simp only [hst] at hApp; cases hApp
    | some st =>
      simp only [hst] at hApp
      split at hApp
      · cases hApp
      · cases hApp; exact hCommit _ _
  · cases hApp

theorem applyPlacementAction_props {s s' : ClusterState} {act : Action}
    (hApp : applyPlacementAction s act = some s') :
    s'.rev = s.rev + 1 ∧
    s'.history = s.history ++ [(s.rev + 1, currentStoreSnap s')] ∧
    s'.tenant = s.tenant ∧
    s'.workload = s.workload ∧
    s'.nodes = s.nodes ∧
    s'.faultsStopped = s.faultsStopped ∧
    s'.wlCrashed = s.wlCrashed ∧
    s'.plCrashed = s.plCrashed ∧
    s'.wlCacheWlRev = s.wlCacheWlRev ∧
    s'.wlCacheUnitsRev = s.wlCacheUnitsRev ∧
    s'.plCacheUnitsRev = s.plCacheUnitsRev ∧
    s'.plCacheNodesRev = s.plCacheNodesRev ∧
    s'.wlPc = s.wlPc ∧
    s'.plPc = s.plPc ∧
    s'.envBudget = s.envBudget ∧
    s'.lastActor = some .placement ∧
    s'.lastRequest = some act.toRequest := by
  have hCommit : ∀ units',
      let st := commitStore s s.workload units' s.nodes (some .placement) (some act.toRequest)
      st.rev = s.rev + 1 ∧
      st.history = s.history ++ [(s.rev + 1, currentStoreSnap st)] ∧
      st.tenant = s.tenant ∧
      st.workload = s.workload ∧
      st.nodes = s.nodes ∧
      st.faultsStopped = s.faultsStopped ∧
      st.wlCrashed = s.wlCrashed ∧
      st.plCrashed = s.plCrashed ∧
      st.wlCacheWlRev = s.wlCacheWlRev ∧
      st.wlCacheUnitsRev = s.wlCacheUnitsRev ∧
      st.plCacheUnitsRev = s.plCacheUnitsRev ∧
      st.plCacheNodesRev = s.plCacheNodesRev ∧
      st.wlPc = s.wlPc ∧
      st.plPc = s.plPc ∧
      st.envBudget = s.envBudget ∧
      st.lastActor = some .placement ∧
      st.lastRequest = some act.toRequest :=
    fun _ => ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
  unfold applyPlacementAction at hApp
  cases hf : findUnit s.units act.object.name with
  | none => simp only [hf] at hApp; cases hApp
  | some cur =>
    simp only [hf] at hApp
    split at hApp
    · cases hApp
    · cases hk : act.kind <;> simp only [hk] at hApp
      · cases hpl : act.placement with
        | none => simp only [hpl] at hApp; cases hApp
        | some _ => simp only [hpl] at hApp; cases hApp; exact hCommit _
      · cases hApp; exact hCommit _
      · cases hApp
      · cases hApp
      · cases hApp; exact hCommit _

theorem applyWorkloadAction_units_eq_of_updateStatus {s s' : ClusterState} {act : Action}
    (hk : act.kind = .updateStatus) (hApp : applyWorkloadAction s act = some s') :
    s'.units = s.units := by
  unfold applyWorkloadAction at hApp
  simp only [hk] at hApp
  cases hst : act.workloadStatus with
  | none => simp only [hst] at hApp; cases hApp
  | some st =>
    simp only [hst] at hApp
    split at hApp
    · cases hApp
    · cases hApp; rfl

theorem applyWorkloadAction_workload_eq_of_ne_updateStatus {s s' : ClusterState} {act : Action}
    (hk : act.kind ≠ .updateStatus) (hApp : applyWorkloadAction s act = some s') :
    s'.workload = s.workload := by
  unfold applyWorkloadAction at hApp
  cases hkind : act.kind <;> simp only [hkind] at hApp
  · cases hds : act.unitSpec with
    | none => simp only [hds] at hApp; cases hApp
    | some _ =>
      simp only [hds] at hApp
      split at hApp
      · cases hf : findUnit s.units act.object.name <;> simp only [hf] at hApp <;> cases hApp; rfl
      · cases hf : findUnit s.units act.object.name with
        | none => simp only [hf] at hApp; cases hApp
        | some _ =>
          simp only [hf] at hApp
          split at hApp <;> cases hApp
          rfl
  · cases hds : act.unitSpec with
    | none => simp only [hds] at hApp; cases hApp
    | some _ =>
      simp only [hds] at hApp
      split at hApp
      · cases hApp
      · cases hf : findUnit s.units act.object.name with
        | none => simp only [hf] at hApp; cases hApp
        | some _ =>
          simp only [hf] at hApp
          split at hApp <;> cases hApp
          rfl
  · cases hf : findUnit s.units act.object.name with
    | none => simp only [hf] at hApp; cases hApp
    | some _ =>
      simp only [hf] at hApp
      split at hApp <;> cases hApp
      rfl
  · exact False.elim (hk hkind)
  · cases hApp

theorem updateUnitByName_preserves_unitsPlacementSame (us : List UnitItem) (name : String)
    (f : UnitItem → UnitItem) (hf : ∀ u, unitPlacementSame u (f u)) :
    UnitsPlacementSame us (updateUnitByName name f us) := by
  induction us with
  | nil => exact .nil
  | cons u rest ih =>
    simp only [updateUnitByName]
    cases (u.name == name)
    · simp only [Bool.false_eq_true, ite_false]
      exact .cons ⟨rfl, rfl, rfl, rfl⟩ ih
    · simp only [ite_true]
      exact .cons (hf u) (unitsPlacementSame_refl rest)

theorem selectPlacementNode_foldl_spec (nodes : List NodeCandidate) (init : Option String)
    (target : String)
    (h : nodes.foldl (fun best c =>
      if !isPlacementEligible c then best
      else match best with
        | none => some c.name
        | some b => if strLt c.name b then some c.name else some b) init = some target) :
    init = some target ∨ ∃ c, c ∈ nodes ∧ c.name = target ∧ isPlacementEligible c = true := by
  induction nodes generalizing init with
  | nil => exact Or.inl h
  | cons c rest ih =>
    simp only [List.foldl_cons] at h
    rcases ih _ h with hInit' | ⟨c', hc', hnm, helig⟩
    · cases hel : isPlacementEligible c
      · simp only [hel, Bool.not_false, ite_true] at hInit'
        exact Or.inl hInit'
      · simp only [hel, Bool.not_true, Bool.false_eq_true, ite_false] at hInit'
        cases init with
        | none =>
          cases hInit'
          exact Or.inr ⟨c, List.mem_cons_self, rfl, hel⟩
        | some b =>
          cases hlt : strLt c.name b
          · simp only [hlt, Bool.false_eq_true, ite_false] at hInit'
            exact Or.inl hInit'
          · simp only [hlt, ite_true] at hInit'
            cases hInit'
            exact Or.inr ⟨c, List.mem_cons_self, rfl, hel⟩
    · exact Or.inr ⟨c', List.mem_cons_of_mem c hc', hnm, helig⟩

theorem selectPlacementNode_not_evict {nodes : List NodeCandidate} {target : String}
    (hnd : nodesNoDup nodes) (hSel : selectPlacementNode nodes = some target) :
    shouldEvictPlacement target nodes = false := by
  rcases selectPlacementNode_foldl_spec nodes none target hSel with hNone | ⟨c, hcMem, hcName, hcElig⟩
  · cases hNone
  · simp only [isPlacementEligible, Bool.and_eq_true, Bool.not_eq_true'] at hcElig
    have hEvF : c.evictable = false := hcElig.1.1.2
    have hLab : isLabel target = true := by rw [← hcName]; exact hcElig.2
    have hNeEmpty : (target == "") = false := by
      cases h : (target == "")
      · rfl
      · have heq := beq_iff_eq.mp h
        rw [heq] at hLab; cases hLab
    unfold shouldEvictPlacement
    simp only [hNeEmpty, Bool.false_eq_true, ite_false]
    have hGo : ∀ (ns : List NodeCandidate),
        nodesNoDup ns → c ∈ ns → shouldEvictPlacementGo target ns = false := by
      intro ns
      induction ns with
      | nil => intro _ hm; cases hm
      | cons n rest ih =>
        intro hnd' hm
        obtain ⟨hNeRest, hndRest⟩ := hnd'
        unfold shouldEvictPlacementGo
        rcases List.mem_cons.mp hm with rfl | hm'
        · simp only [hcName, beq_self_eq_true, ite_true, hEvF]
        · have hne : n.name ≠ target := by
            rw [← hcName]
            exact fun heq => hNeRest c hm' heq.symm
          have hbeq : (n.name == target) = false := by
            cases h : (n.name == target)
            · rfl
            · exact False.elim (hne (beq_iff_eq.mp h))
          simp only [hbeq, Bool.false_eq_true, ite_false]
          exact ih hndRest hm'
    exact hGo nodes hnd hcMem

theorem plPlan_statusOps_independent_tenant (t1 t2 : String) (u : UnitItem)
    (nodes : List NodeCandidate) :
    (plPlan t1 u nodes).2 = (plPlan t2 u nodes).2 := by
  unfold plPlan
  dsimp only
  cases u.spec.placement with
  | none =>
    cases (!u.spec.devices.isEmpty)
    · cases selectPlacementNode nodes <;> rfl
    · rfl
  | some cur =>
    dsimp only
    cases shouldEvictPlacement cur.node nodes
    · cases (!u.spec.devices.isEmpty && !deviceAllocationCurrent u.spec cur)
      · cases (hasOrphanDeviceAlloc u.spec cur || hasStalePlacementTopology u.spec cur) <;> rfl
      · rfl
    · cases (!u.spec.devices.isEmpty)
      · cases (!cur.devices.isEmpty)
        · cases selectPlacementNode nodes <;> rfl
        · rfl
      · rfl

theorem plPlan_specActs_nonEmpty_iff (tenant : String) (u : UnitItem)
    (nodes : List NodeCandidate) :
    (plPlan tenant u nodes).1.isEmpty = !unitPlacementSpecBad nodes u := by
  unfold plPlan unitPlacementSpecBad
  dsimp only
  cases u.spec.placement with
  | none =>
    cases (!u.spec.devices.isEmpty)
    · cases selectPlacementNode nodes <;> rfl
    · rfl
  | some cur =>
    dsimp only
    cases shouldEvictPlacement cur.node nodes
    · cases (!u.spec.devices.isEmpty && !deviceAllocationCurrent u.spec cur)
      · cases (hasOrphanDeviceAlloc u.spec cur || hasStalePlacementTopology u.spec cur) <;> rfl
      · rfl
    · cases (!u.spec.devices.isEmpty)
      · cases (!cur.devices.isEmpty)
        · cases selectPlacementNode nodes <;> rfl
        · rfl
      · rfl

theorem plStatusOps_after_applyCondOps (conds : List (String × Condition))
    (ws : Condition) (we : Option Condition) :
    let conds' := applyCondOps conds (plStatusOps
      { name := "", generation := 0, revision := 0,
        spec := unitSpecFromTemplate [] defaultTemplate [] none,
        status := { phase := .pending, conditions := conds }, hasStatus := true } ws we)
    conditionMatches conds' "Scheduled" ws = true ∧
    (match we with
     | none => True
     | some w => conditionMatches conds' "Evicted" w = true) := by
  dsimp only
  have hneES : ("Evicted" ≠ "Scheduled") := by decide
  have hneSE : ("Scheduled" ≠ "Evicted") := by decide
  constructor
  · unfold plStatusOps
    dsimp only
    cases hcs : conditionMatches conds "Scheduled" ws
    · simp only [Bool.not_false, ite_true, List.cons_append, List.nil_append, applyCondOps, setCond]
      cases we with
      | none =>
        simp only [applyCondOps, conditionMatches, assocLast_append_same, beq_self_eq_true, Bool.and_self]
      | some w =>
        dsimp only
        cases conditionMatches conds "Evicted" w
        · simp only [Bool.not_false, ite_true, applyCondOps, setCond, conditionMatches,
            assocLast_append_ne _ "Scheduled" "Evicted" w hneES, assocLast_append_same,
            beq_self_eq_true, Bool.and_self]
        · simp only [Bool.not_true, Bool.false_eq_true, ite_false, applyCondOps, conditionMatches,
            assocLast_append_same, beq_self_eq_true, Bool.and_self]
    · simp only [Bool.not_true, Bool.false_eq_true, ite_false, List.nil_append]
      cases we with
      | none => simp only [applyCondOps, hcs]
      | some w =>
        dsimp only
        cases conditionMatches conds "Evicted" w
        · simp only [Bool.not_false, ite_true, applyCondOps, setCond, conditionMatches,
            assocLast_append_ne _ "Scheduled" "Evicted" w hneES]
          unfold conditionMatches at hcs
          exact hcs
        · simp only [Bool.not_true, Bool.false_eq_true, ite_false, applyCondOps, hcs]
  · cases we with
    | none => trivial
    | some w =>
      unfold plStatusOps
      dsimp only
      cases conditionMatches conds "Scheduled" ws <;>
      cases hce : conditionMatches conds "Evicted" w
      · simp only [Bool.not_false, ite_true, List.cons_append, List.nil_append,
          applyCondOps, setCond, conditionMatches, assocLast_append_same,
          beq_self_eq_true, Bool.and_self]
      · simp only [Bool.not_false, Bool.not_true, Bool.false_eq_true, ite_true, ite_false,
          List.append_nil, applyCondOps, setCond, conditionMatches,
          assocLast_append_ne _ "Evicted" "Scheduled" ws hneSE]
        unfold conditionMatches at hce
        exact hce
      · simp only [Bool.not_true, Bool.not_false, Bool.false_eq_true, ite_false, ite_true,
          List.nil_append, applyCondOps, setCond, conditionMatches, assocLast_append_same,
          beq_self_eq_true, Bool.and_self]
      · simp only [Bool.not_true, Bool.false_eq_true, ite_false, List.nil_append, applyCondOps, hce]

/-! ### Section 2: History Extension and `HistoryNodesNoDup` -/

def HistoryExtends (s s' : ClusterState) : Prop :=
  s.rev ≤ s'.rev ∧
  baseRev s' = baseRev s ∧
  ∀ r, baseRev s ≤ r → r ≤ s.rev → snapAt s' r = snapAt s r

def HistoryNodesNoDup (s : ClusterState) : Prop :=
  ∀ k snap, (k, snap) ∈ s.history → nodesNoDup snap.nodes

theorem historyExtends_refl (s : ClusterState) : HistoryExtends s s :=
  ⟨Nat.le_refl _, rfl, fun _ _ _ => rfl⟩

theorem historyExtends_of_eq {cfg : ClusterConfig} {s s' : ClusterState}
    (hHist : HistoryWellFormed cfg s)
    (hRev : s'.rev = s.rev) (hH : s'.history = s.history) :
    HistoryExtends s s' :=
  ⟨by omega, baseRev_of_history_eq hH hRev,
   fun r hLo _ => snapAt_of_history_eq hHist hH hLo⟩

theorem historyExtends_of_append {cfg : ClusterConfig} {s s' : ClusterState}
    {snap : StoreSnap}
    (hHist : HistoryWellFormed cfg s)
    (hRevLt : s.rev < s'.rev)
    (hApp : s'.history = s.history ++ [(s'.rev, snap)]) :
    HistoryExtends s s' :=
  ⟨by omega, baseRev_of_history_append hHist.1 hApp,
   fun r hLo hHi => snapAt_of_history_append_lt hHist hApp hLo (by omega)⟩

theorem historyExtends_commitStore {cfg : ClusterConfig} {s : ClusterState}
    {wl' : WorkloadItem} {units' : List UnitItem} {nodes' : List NodeCandidate}
    {actor : Option Actor} {req : Option Request}
    (hHist : HistoryWellFormed cfg s) :
    HistoryExtends s (commitStore s wl' units' nodes' actor req) :=
  historyExtends_of_append hHist (by dsimp only [commitStore]; omega) rfl

theorem historyExtends_of_peerFrame {cfg : ClusterConfig} {s s' : ClusterState}
    (hHist : HistoryWellFormed cfg s) (hFrame : peerStoreBudgetFrame cfg s s') :
    HistoryExtends s s' := by
  have hRevLe := hFrame.2.2.1
  have hHistStep := hFrame.2.2.2.2.2.2.1
  by_cases hEq : s'.rev = s.rev
  · simp only [hEq, ite_true] at hHistStep
    exact historyExtends_of_eq hHist hEq hHistStep
  · simp only [hEq, ite_false] at hHistStep
    exact historyExtends_of_append hHist (by omega) hHistStep

theorem historyNodesNoDup_current {cfg : ClusterConfig} {s : ClusterState}
    (hHist : HistoryWellFormed cfg s) (hHnd : HistoryNodesNoDup s) :
    nodesNoDup s.nodes := by
  obtain ⟨_, _, ⟨init, hEq⟩, _⟩ := hHist
  have hMem : (s.rev, currentStoreSnap s) ∈ s.history := by
    rw [hEq]
    exact List.mem_append.mpr (Or.inr List.mem_cons_self)
  exact hHnd s.rev (currentStoreSnap s) hMem

theorem historyNodesNoDup_snapAt {cfg : ClusterConfig} {s : ClusterState}
    (hHist : HistoryWellFormed cfg s) (hHnd : HistoryNodesNoDup s)
    {r : Nat} (hLo : baseRev s ≤ r) :
    nodesNoDup (snapAt s r).nodes := by
  obtain ⟨k, _, hMem⟩ := snapAt_mem_history hHist hLo
  exact hHnd k (snapAt s r) hMem

theorem historyNodesNoDup_append {s s' : ClusterState} {k : Nat} {snap : StoreSnap}
    (hHnd : HistoryNodesNoDup s)
    (hApp : s'.history = s.history ++ [(k, snap)])
    (hNd : nodesNoDup snap.nodes) :
    HistoryNodesNoDup s' := by
  intro k' sn hMem
  rw [hApp, List.mem_append, List.mem_singleton] at hMem
  rcases hMem with hOld | hNew
  · exact hHnd k' sn hOld
  · cases hNew; exact hNd

/-! ### Section 3: PC Well-Formedness (`WlPcWellFormed`, `PlPcWellFormed`) -/

def desiredUnitSpec (wl : WorkloadItem) : UnitSpec :=
  unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template wl.spec.refs none

def WlActionWellFormed (cfg : ClusterConfig) (s : ClusterState) (wl : WorkloadItem) (a : Action) : Prop :=
  a.tenant = cfg.tenant ∧
  match a.kind with
  | .apply =>
    a.object.group = groupWork ∧
    a.object.kind = kindUnit ∧
    (∃ i, i < wl.spec.replicas ∧ a.object.name = unitName wl.name i) ∧
    a.unitSpec = some (desiredUnitSpec wl) ∧
    a.specLeafPaths = desiredUnitLeafPaths (desiredUnitSpec wl) ∧
    (a.expectedRev = 0 ∨
      ∃ r uSnap, baseRev s ≤ r ∧ r ≤ s.rev ∧
        findUnit (snapAt s r).units a.object.name = some uSnap ∧
        uSnap.revision = a.expectedRev ∧
        unitOwnedSpecMatches (desiredUnitSpec wl) uSnap.spec = false ∧
        hasRetiredUnitOwnedFields (desiredUnitSpec wl) uSnap.spec = false)
  | .prune =>
    a.object.group = groupWork ∧
    a.object.kind = kindUnit ∧
    (∃ i, i < wl.spec.replicas ∧ a.object.name = unitName wl.name i) ∧
    a.unitSpec = some (desiredUnitSpec wl) ∧
    a.specLeafPaths = desiredUnitLeafPaths (desiredUnitSpec wl) ∧
    a.expectedRev ≠ 0 ∧
    (∃ r uSnap, baseRev s ≤ r ∧ r ≤ s.rev ∧
      findUnit (snapAt s r).units a.object.name = some uSnap ∧
      uSnap.revision = a.expectedRev ∧
      unitOwnedSpecMatches (desiredUnitSpec wl) uSnap.spec = false ∧
      hasRetiredUnitOwnedFields (desiredUnitSpec wl) uSnap.spec = true)
  | .delete =>
    a.object.group = groupWork ∧
    a.object.kind = kindUnit ∧
    isSubdomain a.object.name = true ∧
    ((List.range wl.spec.replicas).map (unitName wl.name)).any (fun n => n == a.object.name) = false
  | .updateStatus =>
    a.object = { group := groupWork, kind := kindWorkload, name := wl.name } ∧
    a.workloadStatus.isSome = true
  | .patchStatus => False

def WlPcWellFormed (cfg : ClusterConfig) (s : ClusterState) : Prop :=
  match s.wlPc with
  | .idle => True
  | .readingUnits wl =>
    ∃ r, baseRev s ≤ r ∧ r ≤ s.rev ∧ (snapAt s r).workload = wl
  | .exec wl act rest retries _ =>
    (∃ r, baseRev s ≤ r ∧ r ≤ s.rev ∧ (snapAt s r).workload = wl) ∧
    retries ≤ maxImmediateRetries ∧
    WlActionWellFormed cfg s wl act ∧
    (∀ a, a ∈ rest → WlActionWellFormed cfg s wl a)

def PlActionWellFormed (cfg : ClusterConfig) (s : ClusterState)
    (baseUnit : UnitItem) (nodes : List NodeCandidate) (a : Action) : Prop :=
  ∃ rU acts,
    baseRev s ≤ rU ∧ rU ≤ s.rev ∧
    findUnit (snapAt s rU).units baseUnit.name = some baseUnit ∧
    reconcilePlacement { tenant := cfg.tenant, unit := baseUnit, nodes := nodes } = .ok acts ∧
    a ∈ acts

def PlPcWellFormed (cfg : ClusterConfig) (s : ClusterState) : Prop :=
  match s.plPc with
  | .idle => True
  | .readingNodes u =>
    ∃ rU, baseRev s ≤ rU ∧ rU ≤ s.rev ∧
      findUnit (snapAt s rU).units u.name = some u
  | .exec baseUnit nodes act rest retries _ =>
    (∃ rN, baseRev s ≤ rN ∧ rN ≤ s.rev ∧ (snapAt s rN).nodes = nodes) ∧
    retries ≤ maxImmediateRetries ∧
    PlActionWellFormed cfg s baseUnit nodes act ∧
    (∀ b, b ∈ rest → inScope (unitPlacementControllerScope [cfg.tenant]) b.toRequest = true)

theorem wlSnap_props {cfg : ClusterConfig} {s : ClusterState} {wl : WorkloadItem} {r : Nat}
    (hHist : HistoryWellFormed cfg s)
    (hLo : baseRev s ≤ r) (hHi : r ≤ s.rev)
    (hEq : (snapAt s r).workload = wl) :
    wl.name = cfg.workloadName ∧
    1 ≤ wl.revision ∧ wl.revision ≤ s.rev ∧
    validWorkloadSpec wl.spec := by
  have hWf := snapAt_wellFormed hHist hLo
  unfold CoreStoreSnapWF at hWf
  rw [hEq] at hWf
  exact ⟨hWf.1, hWf.2.1, Nat.le_trans hWf.2.2.1 hHi, hWf.2.2.2.1⟩

theorem historyExtends_preserves_wlActionWellFormed {cfg : ClusterConfig} {s s' : ClusterState}
    {wl : WorkloadItem} {a : Action}
    (hExt : HistoryExtends s s') (hAct : WlActionWellFormed cfg s wl a) :
    WlActionWellFormed cfg s' wl a := by
  obtain ⟨hRevLe, hBaseEq, hSnapEq⟩ := hExt
  obtain ⟨hTen, hBody⟩ := hAct
  refine ⟨hTen, ?_⟩
  cases hk : a.kind <;> simp only [hk] at hBody ⊢
  · obtain ⟨hg, hkd, hi, hus, hlp, hRevOr⟩ := hBody
    refine ⟨hg, hkd, hi, hus, hlp, ?_⟩
    rcases hRevOr with h0 | ⟨r, uSnap, hLo, hHi, hFind, hRev, hMis, hRet⟩
    · exact Or.inl h0
    · refine Or.inr ⟨r, uSnap, by rw [hBaseEq]; exact hLo, Nat.le_trans hHi hRevLe, ?_, hRev, hMis, hRet⟩
      rw [hSnapEq r hLo hHi]
      exact hFind
  · obtain ⟨hg, hkd, hi, hus, hlp, hNe0, r, uSnap, hLo, hHi, hFind, hRev, hMis, hRet⟩ := hBody
    refine ⟨hg, hkd, hi, hus, hlp, hNe0, r, uSnap, by rw [hBaseEq]; exact hLo,
      Nat.le_trans hHi hRevLe, ?_, hRev, hMis, hRet⟩
    rw [hSnapEq r hLo hHi]
    exact hFind
  · exact hBody
  · exact hBody

theorem historyExtends_preserves_wlPcWellFormed {cfg : ClusterConfig} {s s' : ClusterState}
    (hExt : HistoryExtends s s') (hPcEq : s'.wlPc = s.wlPc) (hPc : WlPcWellFormed cfg s) :
    WlPcWellFormed cfg s' := by
  obtain ⟨hRevLe, hBaseEq, hSnapEq⟩ := hExt
  unfold WlPcWellFormed at hPc ⊢
  rw [hPcEq]
  cases hS : s.wlPc with
  | idle => trivial
  | readingUnits wl =>
    simp only [hS] at hPc
    obtain ⟨r, hLo, hHi, hEq⟩ := hPc
    refine ⟨r, by rw [hBaseEq]; exact hLo, Nat.le_trans hHi hRevLe, ?_⟩
    rw [hSnapEq r hLo hHi]
    exact hEq
  | exec wl act rest retries needReread =>
    simp only [hS] at hPc
    obtain ⟨⟨r, hLo, hHi, hEq⟩, hRet, hAct, hRest⟩ := hPc
    refine ⟨⟨r, by rw [hBaseEq]; exact hLo, Nat.le_trans hHi hRevLe, by rw [hSnapEq r hLo hHi]; exact hEq⟩,
      hRet, historyExtends_preserves_wlActionWellFormed ⟨hRevLe, hBaseEq, hSnapEq⟩ hAct,
      fun a ha => historyExtends_preserves_wlActionWellFormed ⟨hRevLe, hBaseEq, hSnapEq⟩ (hRest a ha)⟩

theorem historyExtends_preserves_plActionWellFormed {cfg : ClusterConfig} {s s' : ClusterState}
    {baseUnit : UnitItem} {nodes : List NodeCandidate} {a : Action}
    (hExt : HistoryExtends s s') (hAct : PlActionWellFormed cfg s baseUnit nodes a) :
    PlActionWellFormed cfg s' baseUnit nodes a := by
  obtain ⟨hRevLe, hBaseEq, hSnapEq⟩ := hExt
  obtain ⟨rU, acts, hLo, hHi, hFind, hRec, hMem⟩ := hAct
  refine ⟨rU, acts, by rw [hBaseEq]; exact hLo, Nat.le_trans hHi hRevLe, ?_, hRec, hMem⟩
  rw [hSnapEq rU hLo hHi]
  exact hFind

theorem historyExtends_preserves_plPcWellFormed {cfg : ClusterConfig} {s s' : ClusterState}
    (hExt : HistoryExtends s s') (hPcEq : s'.plPc = s.plPc) (hPc : PlPcWellFormed cfg s) :
    PlPcWellFormed cfg s' := by
  obtain ⟨hRevLe, hBaseEq, hSnapEq⟩ := hExt
  unfold PlPcWellFormed at hPc ⊢
  rw [hPcEq]
  cases hS : s.plPc with
  | idle => trivial
  | readingNodes u =>
    simp only [hS] at hPc
    obtain ⟨rU, hLo, hHi, hFind⟩ := hPc
    refine ⟨rU, by rw [hBaseEq]; exact hLo, Nat.le_trans hHi hRevLe, ?_⟩
    rw [hSnapEq rU hLo hHi]
    exact hFind
  | exec baseU nodes act rest retries needReread =>
    simp only [hS] at hPc
    obtain ⟨⟨rN, hLo, hHi, hNodes⟩, hRet, hAct, hRest⟩ := hPc
    refine ⟨⟨rN, by rw [hBaseEq]; exact hLo, Nat.le_trans hHi hRevLe, by rw [hSnapEq rN hLo hHi]; exact hNodes⟩,
      hRet, historyExtends_preserves_plActionWellFormed ⟨hRevLe, hBaseEq, hSnapEq⟩ hAct, hRest⟩

theorem wlActionWellFormed_inScope {cfg : ClusterConfig} {s : ClusterState}
    {wl : WorkloadItem} {a : Action}
    (hWlName : wl.name = cfg.workloadName)
    (hWlSpec : validWorkloadSpec wl.spec)
    (hAct : WlActionWellFormed cfg s wl a) :
    inScope (workloadControllerScope [cfg.tenant]) a.toRequest = true := by
  have hTenAny : ([cfg.tenant] : List String).any (fun t => t == cfg.tenant) = true := by
    simp only [List.any_cons, beq_self_eq_true, Bool.true_or]
  obtain ⟨hTen, hBody⟩ := hAct
  cases hk : a.kind <;> simp only [hk] at hBody
  · obtain ⟨hg, hkd, ⟨i, hiLt, hiNm⟩, _, hlp, _⟩ := hBody
    have hSub : isSubdomain a.object.name = true := by
      rw [hiNm, hWlName]
      exact unitName_isSubdomain cfg.validName cfg.validNameLen (by have := hWlSpec.1; omega)
    have hObjEq : a.object = { group := groupWork, kind := kindUnit, name := a.object.name } := by
      cases ho : a.object with
      | mk g k n =>
        simp only [ho] at hg hkd
        subst hg; subst hkd; rfl
    unfold Action.toRequest
    simp only [hk, hTen, hlp]
    rw [hObjEq]
    exact inScope_wl_unit_apply cfg.validTenant hTenAny hSub rfl hWlSpec.2.2
  · obtain ⟨hg, hkd, ⟨i, hiLt, hiNm⟩, _, hlp, _, _⟩ := hBody
    have hSub : isSubdomain a.object.name = true := by
      rw [hiNm, hWlName]
      exact unitName_isSubdomain cfg.validName cfg.validNameLen (by have := hWlSpec.1; omega)
    have hObjEq : a.object = { group := groupWork, kind := kindUnit, name := a.object.name } := by
      cases ho : a.object with
      | mk g k n =>
        simp only [ho] at hg hkd
        subst hg; subst hkd; rfl
    unfold Action.toRequest
    simp only [hk, hTen, hlp]
    rw [hObjEq]
    exact inScope_wl_unit_prune cfg.validTenant hTenAny hSub hWlSpec.2.2
  · obtain ⟨hg, hkd, hSub, _⟩ := hBody
    have hObjEq : a.object = { group := groupWork, kind := kindUnit, name := a.object.name } := by
      cases ho : a.object with
      | mk g k n =>
        simp only [ho] at hg hkd
        subst hg; subst hkd; rfl
    unfold Action.toRequest
    simp only [hk, hTen]
    rw [hObjEq]
    exact inScope_wl_unit_delete cfg.validTenant hTenAny hSub
  · obtain ⟨hObj, _⟩ := hBody
    unfold Action.toRequest
    simp only [hk, hTen, hObj, hWlName]
    exact inScope_wl_updateStatus cfg.validTenant hTenAny cfg.validName

theorem wlActionWellFormed_validWlAction {cfg : ClusterConfig} {s : ClusterState}
    {wl : WorkloadItem} {a : Action}
    (hWlName : wl.name = cfg.workloadName)
    (hWlSpec : validWorkloadSpec wl.spec)
    (hAct : WlActionWellFormed cfg s wl a) :
    ValidWlAction cfg a := by
  intro hKind
  obtain ⟨_, hBody⟩ := hAct
  rcases hKind with hk | hk <;> simp only [hk] at hBody
  · obtain ⟨_, _, ⟨i, hiLt, hiNm⟩, hus, _, _⟩ := hBody
    refine ⟨?_, fun ds hds => ?_⟩
    · rw [hiNm, hWlName]
      exact unitName_isSubdomain cfg.validName cfg.validNameLen (by have := hWlSpec.1; omega)
    · rw [hus] at hds; cases hds
      exact ⟨by simp only [desiredUnitSpec, unitSpecFromTemplate, hWlName], ⟨hWlSpec.2.1, hWlSpec.2.2⟩⟩
  · obtain ⟨_, _, ⟨i, hiLt, hiNm⟩, hus, _, _, _⟩ := hBody
    refine ⟨?_, fun ds hds => ?_⟩
    · rw [hiNm, hWlName]
      exact unitName_isSubdomain cfg.validName cfg.validNameLen (by have := hWlSpec.1; omega)
    · rw [hus] at hds; cases hds
      exact ⟨by simp only [desiredUnitSpec, unitSpecFromTemplate, hWlName], ⟨hWlSpec.2.1, hWlSpec.2.2⟩⟩

theorem plActionWellFormed_inScope {cfg : ClusterConfig} {s : ClusterState}
    {baseUnit : UnitItem} {nodes : List NodeCandidate} {a : Action}
    (hHist : HistoryWellFormed cfg s)
    (hAct : PlActionWellFormed cfg s baseUnit nodes a) :
    inScope (unitPlacementControllerScope [cfg.tenant]) a.toRequest = true := by
  obtain ⟨rU, acts, hLo, _, hFind, hRec, hMem⟩ := hAct
  have hWfU := snapAt_wellFormed hHist hLo
  have hPlValid := (hWfU.2.2.2.2.2 baseUnit (findUnit_mem hFind).1).2.2.2.1
  exact reconcilePlacement_inScope (tenants := [cfg.tenant]) List.mem_cons_self hPlValid hRec a hMem

theorem plActionWellFormed_validPlacementLeafPaths {cfg : ClusterConfig} {s : ClusterState}
    {baseUnit : UnitItem} {nodes : List NodeCandidate} {a : Action}
    (hHist : HistoryWellFormed cfg s)
    (hAct : PlActionWellFormed cfg s baseUnit nodes a) :
    validPlacementLeafPaths a.placement = true := by
  obtain ⟨rU, acts, hLo, _, hFind, hRec, hMem⟩ := hAct
  have hWfU := snapAt_wellFormed hHist hLo
  have hPlValid := (hWfU.2.2.2.2.2 baseUnit (findUnit_mem hFind).1).2.2.2.1
  exact reconcilePlacement_validPlacementLeafPaths hPlValid hRec a hMem

theorem reconcileWorkload_wlActionWellFormed {cfg : ClusterConfig} {s : ClusterState}
    {wl : WorkloadItem} {rU : Nat} {acts : List Action}
    (hHist : HistoryWellFormed cfg s)
    (hLoU : baseRev s ≤ rU) (hHiU : rU ≤ s.rev)
    (hWlName : wl.name = cfg.workloadName)
    (hRec : reconcileWorkload { tenant := cfg.tenant, workload := wl, units := (snapAt s rU).units } = .ok acts) :
    ∀ a, a ∈ acts → WlActionWellFormed cfg s wl a := by
  have hWfU := snapAt_wellFormed hHist hLoU
  have hndU : unitsNoDup (snapAt s rU).units := hWfU.2.2.2.2.1
  have hOwnU : ∀ u, u ∈ (snapAt s rU).units → u.spec.owner = [qualifiedWorkload, wl.name] := by
    intro u hu
    rw [hWlName]
    exact (hWfU.2.2.2.2.2 u hu).2.2.1
  have hpU := collectOwnedUnits_props wl.name (snapAt s rU).units hndU hOwnU
  unfold reconcileWorkload at hRec
  dsimp only at hRec
  cases hLab : isLabel cfg.tenant
  · simp only [hLab, Bool.not_false, ite_true] at hRec; cases hRec
  · simp only [hLab, Bool.not_true, Bool.false_eq_true, ite_false] at hRec
    cases hSub : isSubdomain wl.name
    · simp only [hSub, Bool.not_false, ite_true] at hRec; cases hRec
    · simp only [hSub, Bool.not_true, Bool.false_eq_true, ite_false] at hRec
      cases hVT : validUnitTemplate wl.spec.template
      · simp only [hVT, Bool.not_false, ite_true] at hRec; cases hRec
      · simp only [hVT, Bool.not_true, Bool.false_eq_true, ite_false] at hRec
        cases hRec
        intro a ha
        simp only [List.mem_append] at ha
        rcases ha with (hU | hD) | hS
        · obtain ⟨i, hiRange, hiAct⟩ := (mem_filterMap_iff _ _ _).mp hU
          have hiLt : i < wl.spec.replicas := List.mem_range.mp hiRange
          unfold wlUnitAction at hiAct
          dsimp only at hiAct
          rw [hpU.1] at hiAct
          cases hFind : findUnit (snapAt s rU).units (unitName wl.name i) with
          | none =>
            simp only [hFind] at hiAct; cases hiAct
            exact ⟨rfl, rfl, rfl, ⟨i, hiLt, rfl⟩, rfl, rfl, Or.inl rfl⟩
          | some existing =>
            simp only [hFind] at hiAct
            have hExMem := (findUnit_mem hFind).1
            have hExRevPos : 1 ≤ existing.revision := (hWfU.2.2.2.2.2 existing hExMem).1
            cases hMatch : unitOwnedSpecMatches (desiredUnitSpec wl) existing.spec with
            | true =>
              have hM : unitOwnedSpecMatches
                  (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
                    wl.spec.refs none) existing.spec = true := hMatch
              simp only [hM, Bool.not_true, Bool.false_eq_true, ite_false] at hiAct; cases hiAct
            | false =>
              have hM : unitOwnedSpecMatches
                  (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
                    wl.spec.refs none) existing.spec = false := hMatch
              simp only [hM, Bool.not_false, ite_true] at hiAct
              cases hRet : hasRetiredUnitOwnedFields (desiredUnitSpec wl) existing.spec
              · have hR : hasRetiredUnitOwnedFields
                    (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
                      wl.spec.refs none) existing.spec = false := hRet
                simp only [hR, Bool.false_eq_true, ite_false] at hiAct; cases hiAct
                exact ⟨rfl, rfl, rfl, ⟨i, hiLt, rfl⟩, rfl, rfl,
                  Or.inr ⟨rU, existing, hLoU, hHiU, hFind, rfl, hMatch, hRet⟩⟩
              · have hR : hasRetiredUnitOwnedFields
                    (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
                      wl.spec.refs none) existing.spec = true := hRet
                simp only [hR, ite_true] at hiAct; cases hiAct
                exact ⟨rfl, rfl, rfl, ⟨i, hiLt, rfl⟩, rfl, rfl, by dsimp only; omega,
                  ⟨rU, existing, hLoU, hHiU, hFind, rfl, hMatch, hRet⟩⟩
        · obtain ⟨u, huOwn, huAct⟩ := (mem_filterMap_iff _ _ _).mp hD
          have huMem : u ∈ (snapAt s rU).units := (hpU.2.1 u).mp huOwn
          have huSub : isSubdomain u.name = true := (hWfU.2.2.2.2.2 u huMem).2.2.2.2
          cases hIn : ((List.range wl.spec.replicas).map (unitName wl.name)).any (fun n => n == u.name)
          · simp only [hIn, Bool.false_eq_true, ite_false] at huAct; cases huAct
            exact ⟨rfl, rfl, rfl, huSub, hIn⟩
          · simp only [hIn, ite_true] at huAct; cases huAct
        · unfold wlStatusActs at hS
          dsimp only at hS
          split at hS
          · simp only [List.mem_singleton] at hS
            subst hS
            exact ⟨rfl, rfl, rfl⟩
          · cases hS

theorem wlRecomputeAction_wlActionWellFormed {cfg : ClusterConfig} {s : ClusterState}
    {wl : WorkloadItem} {act act' : Action}
    (hWf : CoreStoreWF cfg s)
    (hHist : HistoryWellFormed cfg s)
    (hAct : WlActionWellFormed cfg s wl act)
    (hRecomp : wlRecomputeAction cfg.tenant wl act s = some act') :
    WlActionWellFormed cfg s wl act' := by
  have hBaseLe : baseRev s ≤ s.rev := historyWellFormed_baseRev_le_rev hHist
  obtain ⟨hTen, hBody⟩ := hAct
  unfold wlRecomputeAction at hRecomp
  dsimp only at hRecomp
  cases hk : act.kind <;> simp only [hk] at hBody hRecomp
  · obtain ⟨hg, hkd, hi, _, _, _⟩ := hBody
    cases hFind : findUnit s.units act.object.name with
    | none =>
      simp only [hFind] at hRecomp; cases hRecomp
      exact ⟨rfl, hg, hkd, hi, rfl, rfl, Or.inl rfl⟩
    | some cur =>
      simp only [hFind] at hRecomp
      cases hM : unitOwnedSpecMatches (desiredUnitSpec wl) cur.spec with
      | true =>
        have hM' : unitOwnedSpecMatches
            (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
              wl.spec.refs none) cur.spec = true := hM
        simp only [hM', Bool.true_or, ite_true] at hRecomp; cases hRecomp
      | false =>
        have hM' : unitOwnedSpecMatches
            (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
              wl.spec.refs none) cur.spec = false := hM
        cases hRet : hasRetiredUnitOwnedFields (desiredUnitSpec wl) cur.spec with
        | true =>
          have hR' : hasRetiredUnitOwnedFields
              (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
                wl.spec.refs none) cur.spec = true := hRet
          simp only [hM', hR', Bool.false_or, ite_true] at hRecomp; cases hRecomp
        | false =>
          have hR' : hasRetiredUnitOwnedFields
              (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
                wl.spec.refs none) cur.spec = false := hRet
          simp only [hM', hR', Bool.false_or, Bool.false_eq_true, ite_false] at hRecomp; cases hRecomp
          refine ⟨rfl, hg, hkd, hi, rfl, rfl,
            Or.inr ⟨s.rev, cur, hBaseLe, Nat.le_refl _, ?_, rfl, hM, hRet⟩⟩
          rw [snapAt_rev hHist]; exact hFind
  · obtain ⟨hg, hkd, hi, _, _, _, _⟩ := hBody
    cases hFind : findUnit s.units act.object.name with
    | none => simp only [hFind] at hRecomp; cases hRecomp
    | some cur =>
      simp only [hFind] at hRecomp
      have hCurRevPos : 1 ≤ cur.revision := (hWf.2.2.2.2.2.2 cur (findUnit_mem hFind).1).1
      cases hM : unitOwnedSpecMatches (desiredUnitSpec wl) cur.spec with
      | true =>
        have hM' : unitOwnedSpecMatches
            (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
              wl.spec.refs none) cur.spec = true := hM
        simp only [hM', Bool.true_or, ite_true] at hRecomp; cases hRecomp
      | false =>
        have hM' : unitOwnedSpecMatches
            (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
              wl.spec.refs none) cur.spec = false := hM
        cases hRet : hasRetiredUnitOwnedFields (desiredUnitSpec wl) cur.spec with
        | false =>
          have hR' : hasRetiredUnitOwnedFields
              (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
                wl.spec.refs none) cur.spec = false := hRet
          simp only [hM', hR', Bool.not_false, Bool.false_or, ite_true] at hRecomp; cases hRecomp
        | true =>
          have hR' : hasRetiredUnitOwnedFields
              (unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template
                wl.spec.refs none) cur.spec = true := hRet
          simp only [hM', hR', Bool.not_true, Bool.false_or, Bool.false_eq_true, ite_false] at hRecomp; cases hRecomp
          refine ⟨rfl, hg, hkd, hi, rfl, rfl, by dsimp only; omega,
            ⟨s.rev, cur, hBaseLe, Nat.le_refl _, ?_, rfl, hM, hRet⟩⟩
          rw [snapAt_rev hHist]; exact hFind
  · cases hFind : findUnit s.units act.object.name with
    | none => simp only [hFind] at hRecomp; cases hRecomp
    | some cur =>
      simp only [hFind] at hRecomp
      split at hRecomp
      · cases hRecomp
        exact ⟨hTen, by dsimp only; exact hBody⟩
      · cases hRecomp
  · split at hRecomp
    · cases hRecomp
    · cases hSt : act.workloadStatus with
      | none => simp only [hSt] at hRecomp; cases hRecomp
      | some st =>
        simp only [hSt] at hRecomp
        split at hRecomp
        · cases hRecomp
        · cases hRecomp
          exact ⟨hTen, by dsimp only; exact ⟨hBody.1, rfl⟩⟩

theorem wlNextExec_wlPcWellFormed {cfg : ClusterConfig} {s : ClusterState}
    {wl : WorkloadItem} {acts : List Action}
    (hWlSnap : ∃ r, baseRev s ≤ r ∧ r ≤ s.rev ∧ (snapAt s r).workload = wl)
    (hActs : ∀ a, a ∈ acts → WlActionWellFormed cfg s wl a) :
    WlPcWellFormed cfg { s with wlPc := wlNextExec wl acts } := by
  cases acts with
  | nil => trivial
  | cons a rest =>
    refine ⟨hWlSnap, Nat.zero_le _, hActs a List.mem_cons_self,
      fun b hb => hActs b (List.mem_cons_of_mem a hb)⟩

theorem plRecomputeFrom_plPcWellFormed {cfg : ClusterConfig} {s : ClusterState}
    {tenant : String} {baseUnit : UnitItem} {nodes : List NodeCandidate} {l : List Action}
    (hTen : tenant = cfg.tenant)
    (hNodesSnap : ∃ rN, baseRev s ≤ rN ∧ rN ≤ s.rev ∧ (snapAt s rN).nodes = nodes)
    (hUnitSnap : ∃ rU, baseRev s ≤ rU ∧ rU ≤ s.rev ∧ findUnit (snapAt s rU).units baseUnit.name = some baseUnit)
    (hRestInScope : ∀ b, b ∈ l → inScope (unitPlacementControllerScope [cfg.tenant]) b.toRequest = true) :
    PlPcWellFormed cfg { s with plPc := plRecomputeFrom tenant baseUnit nodes l } := by
  subst hTen
  induction l with
  | nil => trivial
  | cons b rest ih =>
    unfold plRecomputeFrom
    cases hRec : reconcilePlacement { tenant := cfg.tenant, unit := baseUnit, nodes := nodes } with
    | error _ => dsimp only; trivial
    | ok acts =>
      dsimp only
      cases hFind : plFindActionOfKind b.kind acts with
      | none =>
        dsimp only
        exact ih (fun x hx => hRestInScope x (List.mem_cons_of_mem b hx))
      | some act' =>
        dsimp only
        obtain ⟨rU, hLoU, hHiU, hFindU⟩ := hUnitSnap
        have hMem' := (plFindActionOfKind_mem hFind).1
        refine ⟨hNodesSnap, Nat.zero_le _, ⟨rU, acts, hLoU, hHiU, hFindU, hRec, hMem'⟩,
          fun x hx => hRestInScope x (List.mem_cons_of_mem b hx)⟩

/-! ### Section 4: `ClusterInv`, `OpenWlInv`, `OpenPlInv` and Preservation -/

def ClusterInv (cfg : ClusterConfig) (s : ClusterState) : Prop :=
  CoreStoreWF cfg s ∧
  HistoryWellFormed cfg s ∧
  RevStableInterval s ∧
  CacheBoundsInv s ∧
  HistoryNodesNoDup s ∧
  WlPcWellFormed cfg s ∧
  PlPcWellFormed cfg s ∧
  ReqsInScopeInv cfg s

def OpenWlInv (cfg : ClusterConfig) (s : ClusterState) : Prop :=
  CoreStoreWF cfg s ∧
  HistoryWellFormed cfg s ∧
  RevStableInterval s ∧
  WlCacheBoundsInv s ∧
  WlPcWellFormed cfg s

def OpenPlInv (cfg : ClusterConfig) (s : ClusterState) : Prop :=
  CoreStoreWF cfg s ∧
  HistoryWellFormed cfg s ∧
  RevStableInterval s ∧
  PlCacheBoundsInv s ∧
  PlPcWellFormed cfg s

theorem init_historyNodesNoDup {cfg : ClusterConfig} {s : ClusterState}
    (hInit : Init cfg s) : HistoryNodesNoDup s := by
  obtain ⟨_, hNd, hHist, _⟩ := hInit
  intro k snap hMem
  rw [hHist, List.mem_singleton] at hMem
  cases hMem
  exact hNd

theorem init_reqsInScopeInv {cfg : ClusterConfig} {s : ClusterState}
    (hInit : Init cfg s) : ReqsInScopeInv cfg s := by
  have hLA := hInit.2.2.2.2.2.2.2.2.2.1
  exact ⟨(fun h => by rw [hLA] at h; cases h), (fun h => by rw [hLA] at h; cases h)⟩

theorem init_clusterInv {cfg : ClusterConfig} {s : ClusterState}
    (hInit : Init cfg s) : ClusterInv cfg s :=
  ⟨storeWellFormed_to_core hInit.1, init_historyWellFormed hInit, init_revStableInterval hInit,
   init_cacheBoundsInv hInit, init_historyNodesNoDup hInit,
   by unfold WlPcWellFormed; rw [hInit.2.2.2.2.2.2.2.1]; trivial,
   by unfold PlPcWellFormed; rw [hInit.2.2.2.2.2.2.2.2.1]; trivial,
   init_reqsInScopeInv hInit⟩

theorem init_openWlInv {cfg : ClusterConfig} {s : ClusterState}
    (hInit : Init cfg s) : OpenWlInv cfg s :=
  ⟨storeWellFormed_to_core hInit.1, init_historyWellFormed hInit, init_revStableInterval hInit,
   (init_cacheBoundsInv hInit).1,
   by unfold WlPcWellFormed; rw [hInit.2.2.2.2.2.2.2.1]; trivial⟩

theorem init_openPlInv {cfg : ClusterConfig} {s : ClusterState}
    (hInit : Init cfg s) : OpenPlInv cfg s :=
  ⟨storeWellFormed_to_core hInit.1, init_historyWellFormed hInit, init_revStableInterval hInit,
   (init_cacheBoundsInv hInit).2,
   by unfold PlPcWellFormed; rw [hInit.2.2.2.2.2.2.2.2.1]; trivial⟩

private theorem commonStep_preserves_invs {cfg : ClusterConfig} {s s' : ClusterState}
    (hWf : CoreStoreWF cfg s)
    (hHist : HistoryWellFormed cfg s)
    (hRSI : RevStableInterval s)
    (hStep : commonStep cfg s s') :
    CoreStoreWF cfg s' ∧
    HistoryWellFormed cfg s' ∧
    RevStableInterval s' ∧
    (WlCacheBoundsInv s → WlCacheBoundsInv s') ∧
    (PlCacheBoundsInv s → PlCacheBoundsInv s') ∧
    (CacheBoundsInv s → CacheBoundsInv s') ∧
    (HistoryNodesNoDup s → HistoryNodesNoDup s') ∧
    (WlPcWellFormed cfg s → WlPcWellFormed cfg s') ∧
    (PlPcWellFormed cfg s → PlPcWellFormed cfg s') ∧
    (ReqsInScopeInv cfg s → ReqsInScopeInv cfg s') := by
  rcases hStep with hStut | hFault
  · rw [hStut]
    exact ⟨hWf, hHist, hRSI, id, id, id, id, id, id, id⟩
  · have hBase := faultStep_preserves_invs hWf hHist hRSI hFault
    cases hFault with
    | crashWl _ =>
      have hExt := historyExtends_of_eq hHist rfl rfl
      refine ⟨hBase.1, hBase.2.1, hBase.2.2.1, hBase.2.2.2.1, hBase.2.2.2.2.1, hBase.2.2.2.2.2,
        id, fun _ => trivial, historyExtends_preserves_plPcWellFormed hExt rfl,
        fun _ => ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
    | crashPl _ =>
      have hExt := historyExtends_of_eq hHist rfl rfl
      refine ⟨hBase.1, hBase.2.1, hBase.2.2.1, hBase.2.2.2.1, hBase.2.2.2.2.1, hBase.2.2.2.2.2,
        id, historyExtends_preserves_wlPcWellFormed hExt rfl, fun _ => trivial,
        fun _ => ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
    | rewindCache slot r' _ _ _ =>
      cases slot <;>
        exact ⟨hBase.1, hBase.2.1, hBase.2.2.1, hBase.2.2.2.1, hBase.2.2.2.2.1, hBase.2.2.2.2.2,
          id,
          historyExtends_preserves_wlPcWellFormed (historyExtends_of_eq hHist rfl rfl) rfl,
          historyExtends_preserves_plPcWellFormed (historyExtends_of_eq hHist rfl rfl) rfl,
          fun _ => ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
    | mutateDesired spec' nodes' _ hnd _ =>
      have hExt := historyExtends_commitStore
        (wl' := { s.workload with generation := s.workload.generation + 1, revision := s.rev + 1, spec := spec' })
        (units' := s.units) (nodes' := nodes') (actor := some .external) (req := none) hHist
      refine ⟨hBase.1, hBase.2.1, hBase.2.2.1, hBase.2.2.2.1, hBase.2.2.2.2.1, hBase.2.2.2.2.2,
        fun hHnd => historyNodesNoDup_append hHnd rfl hnd,
        historyExtends_preserves_wlPcWellFormed hExt rfl,
        historyExtends_preserves_plPcWellFormed hExt rfl,
        fun _ => ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
    | stopFaults _ =>
      have hExt := historyExtends_of_eq hHist rfl rfl
      refine ⟨hBase.1, hBase.2.1, hBase.2.2.1, hBase.2.2.2.1, hBase.2.2.2.2.1, hBase.2.2.2.2.2,
        id, historyExtends_preserves_wlPcWellFormed hExt rfl,
        historyExtends_preserves_plPcWellFormed hExt rfl,
        fun _ => ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩

private theorem wlOwnStep_preserves_invs {cfg : ClusterConfig} {s s' : ClusterState}
    (hWf : CoreStoreWF cfg s)
    (hHist : HistoryWellFormed cfg s)
    (hRSI : RevStableInterval s)
    (hWlCB : WlCacheBoundsInv s)
    (hWlPc : WlPcWellFormed cfg s)
    (hStep : wlOwnStep cfg s s') :
    CoreStoreWF cfg s' ∧
    HistoryWellFormed cfg s' ∧
    RevStableInterval s' ∧
    WlCacheBoundsInv s' ∧
    WlPcWellFormed cfg s' ∧
    (PlCacheBoundsInv s → PlCacheBoundsInv s') ∧
    (HistoryNodesNoDup s → HistoryNodesNoDup s') ∧
    (PlPcWellFormed cfg s → PlPcWellFormed cfg s') ∧
    ReqsInScopeInv cfg s' := by
  rcases hStep with hRest | hSyncW | hSyncU | hStart | hRead | hWrite | hFail
  · obtain ⟨_, _, rfl⟩ := hRest
    have hExt := historyExtends_of_eq hHist rfl rfl
    exact ⟨hWf, hHist, hRSI, hWlCB, historyExtends_preserves_wlPcWellFormed hExt rfl hWlPc,
      id, id, historyExtends_preserves_plPcWellFormed hExt rfl,
      ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
  · obtain ⟨_, r', hLt, hLe, rfl⟩ := hSyncW
    have hExt := historyExtends_of_eq hHist rfl rfl
    have hWlCB' : WlCacheBoundsInv { s with wlCacheWlRev := r', lastActor := none, lastRequest := none } :=
      ⟨⟨Nat.le_trans hWlCB.1.1 (Nat.le_of_lt hLt), hLe⟩, hWlCB.2⟩
    exact ⟨hWf, hHist, hRSI, hWlCB', historyExtends_preserves_wlPcWellFormed hExt rfl hWlPc,
      id, id, historyExtends_preserves_plPcWellFormed hExt rfl,
      ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
  · obtain ⟨_, r', hLt, hLe, rfl⟩ := hSyncU
    have hExt := historyExtends_of_eq hHist rfl rfl
    have hWlCB' : WlCacheBoundsInv { s with wlCacheUnitsRev := r', lastActor := none, lastRequest := none } :=
      ⟨hWlCB.1, ⟨Nat.le_trans hWlCB.2.1 (Nat.le_of_lt hLt), hLe⟩⟩
    exact ⟨hWf, hHist, hRSI, hWlCB', historyExtends_preserves_wlPcWellFormed hExt rfl hWlPc,
      id, id, historyExtends_preserves_plPcWellFormed hExt rfl,
      ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
  · obtain ⟨_, _, _, rfl⟩ := hStart
    have hExt := historyExtends_of_eq hHist rfl rfl
    have hPc' : WlPcWellFormed cfg { s with wlPc := .readingUnits (wlCacheWl s), lastActor := none, lastRequest := none } :=
      ⟨s.wlCacheWlRev, hWlCB.1.1, hWlCB.1.2, rfl⟩
    exact ⟨hWf, hHist, hRSI, hWlCB, hPc', id, id,
      historyExtends_preserves_plPcWellFormed hExt rfl,
      ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
  · rcases hRead with hReadU | hReread
    · obtain ⟨_, wl, hPcEq, rfl⟩ := hReadU
      have hExt := historyExtends_of_eq hHist rfl rfl
      unfold WlPcWellFormed at hWlPc
      rw [hPcEq] at hWlPc
      obtain ⟨rW, hLoW, hHiW, hWlEq⟩ := hWlPc
      have hWlName : wl.name = cfg.workloadName := (wlSnap_props hHist hLoW hHiW hWlEq).1
      have hPc' : WlPcWellFormed cfg { s with
          wlPc := match reconcileWorkload { tenant := s.tenant, workload := wl, units := wlCacheUnits s } with
            | .ok acts => wlNextExec wl acts
            | .error _ => .idle,
          lastActor := none, lastRequest := none } := by
        cases hRec : reconcileWorkload { tenant := s.tenant, workload := wl, units := wlCacheUnits s } with
        | error _ => trivial
        | ok acts =>
          rw [hWf.1] at hRec
          have hActs := reconcileWorkload_wlActionWellFormed hHist hWlCB.2.1 hWlCB.2.2 hWlName hRec
          exact wlNextExec_wlPcWellFormed (s := { s with lastActor := none, lastRequest := none })
            ⟨rW, hLoW, hHiW, hWlEq⟩ hActs
      exact ⟨hWf, hHist, hRSI, hWlCB, hPc', id, id,
        historyExtends_preserves_plPcWellFormed hExt rfl,
        ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
    · obtain ⟨_, wl, act, rest, retries, hPcEq, rfl⟩ := hReread
      have hExt := historyExtends_of_eq hHist rfl rfl
      unfold WlPcWellFormed at hWlPc
      rw [hPcEq] at hWlPc
      obtain ⟨hWlSnap, hRetLe, hActWf, hRestWf⟩ := hWlPc
      have hPc' : WlPcWellFormed cfg { s with
          wlPc := match wlRecomputeAction s.tenant wl act s with
            | some act' => .exec wl act' rest retries false
            | none => wlNextExec wl rest,
          lastActor := none, lastRequest := none } := by
        cases hRec : wlRecomputeAction s.tenant wl act s with
        | none =>
          exact wlNextExec_wlPcWellFormed (s := { s with lastActor := none, lastRequest := none })
            hWlSnap hRestWf
        | some act' =>
          rw [hWf.1] at hRec
          exact ⟨hWlSnap, hRetLe, wlRecomputeAction_wlActionWellFormed hWf hHist hActWf hRec, hRestWf⟩
      exact ⟨hWf, hHist, hRSI, hWlCB, hPc', id, id,
        historyExtends_preserves_plPcWellFormed hExt rfl,
        ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
  · obtain ⟨_, wl, act, rest, retries, hPcEq, hBody⟩ := hWrite
    unfold WlPcWellFormed at hWlPc
    rw [hPcEq] at hWlPc
    obtain ⟨⟨rW, hLoW, hHiW, hWlEq⟩, hRetLe, hActWf, hRestWf⟩ := hWlPc
    have hWlProps := wlSnap_props hHist hLoW hHiW hWlEq
    have hInScope := wlActionWellFormed_inScope hWlProps.1 hWlProps.2.2.2 hActWf
    cases hApp : applyWorkloadAction s act with
    | some sApp =>
      simp only [hApp] at hBody
      subst hBody
      have hValid := wlActionWellFormed_validWlAction hWlProps.1 hWlProps.2.2.2 hActWf
      have hInvApp := applyWorkloadAction_preserves_invs hWf hHist hRSI hValid hApp
      obtain ⟨hRev', hHist', _, hNodes', _, _, _, _, _, _, _, _, hPlPc', _, hLA', hLR'⟩ :=
        applyWorkloadAction_props hApp
      have hExt : HistoryExtends s sApp :=
        historyExtends_of_append hHist (by omega) (by rw [hRev']; exact hHist')
      have hWlSnap' : ∃ r, baseRev sApp ≤ r ∧ r ≤ sApp.rev ∧ (snapAt sApp r).workload = wl :=
        ⟨rW, by rw [hExt.2.1]; exact hLoW, Nat.le_trans hHiW hExt.1, by rw [hExt.2.2 rW hLoW hHiW]; exact hWlEq⟩
      have hRestWf' : ∀ a, a ∈ rest → WlActionWellFormed cfg sApp wl a :=
        fun a ha => historyExtends_preserves_wlActionWellFormed hExt (hRestWf a ha)
      have hPc' : WlPcWellFormed cfg { sApp with wlPc := wlNextExec wl rest } :=
        wlNextExec_wlPcWellFormed (s := sApp) hWlSnap' hRestWf'
      refine ⟨hInvApp.1, hInvApp.2.1, hInvApp.2.2.1, hInvApp.2.2.2.1 hWlCB, hPc',
        hInvApp.2.2.2.2.1,
        fun hHnd => historyNodesNoDup_append hHnd hHist' (by show nodesNoDup sApp.nodes; rw [hNodes']; exact historyNodesNoDup_current hHist hHnd),
        historyExtends_preserves_plPcWellFormed hExt hPlPc',
        ⟨fun _ => ⟨act.toRequest, hLR', hInScope⟩,
         fun h => by change sApp.lastActor = some .placement at h; rw [hLA'] at h; cases h⟩⟩
    | none =>
      simp only [hApp] at hBody
      have hExt := historyExtends_of_eq hHist rfl rfl
      split at hBody
      · subst hBody
        have hPc' : WlPcWellFormed cfg { s with wlPc := wlNextExec wl rest, lastActor := some .workload, lastRequest := some act.toRequest } :=
          wlNextExec_wlPcWellFormed (s := { s with lastActor := some .workload, lastRequest := some act.toRequest })
            ⟨rW, hLoW, hHiW, hWlEq⟩ hRestWf
        exact ⟨hWf, hHist, hRSI, hWlCB, hPc', id, id,
          historyExtends_preserves_plPcWellFormed hExt rfl,
          ⟨fun _ => ⟨act.toRequest, rfl, hInScope⟩, fun h => by cases h⟩⟩
      · subst hBody
        have hPc' : WlPcWellFormed cfg { s with
            wlPc := if retries < maxImmediateRetries then .exec wl act rest (retries + 1) true else .idle,
            wlRocRetries := s.wlRocRetries + 1,
            lastActor := some .workload, lastRequest := some act.toRequest } := by
          by_cases hlt : retries < maxImmediateRetries
          · simp only [hlt, ite_true]
            exact ⟨⟨rW, hLoW, hHiW, hWlEq⟩, by omega, hActWf, hRestWf⟩
          · simp only [hlt, ite_false]; trivial
        exact ⟨hWf, hHist, hRSI, hWlCB, hPc', id, id,
          historyExtends_preserves_plPcWellFormed hExt rfl,
          ⟨fun _ => ⟨act.toRequest, rfl, hInScope⟩, fun h => by cases h⟩⟩
  · obtain ⟨_, _, hReadFail | hWriteFail⟩ := hFail
    · obtain ⟨_, rfl⟩ := hReadFail
      have hExt := historyExtends_of_eq hHist rfl rfl
      exact ⟨hWf, hHist, hRSI, hWlCB, trivial, id, id,
        historyExtends_preserves_plPcWellFormed hExt rfl,
        ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
    · obtain ⟨wl, act, rest, retries, errClass, hPcEq, _, hBranch⟩ := hWriteFail
      unfold WlPcWellFormed at hWlPc
      rw [hPcEq] at hWlPc
      obtain ⟨⟨rW, hLoW, hHiW, hWlEq⟩, hRetLe, hActWf, hRestWf⟩ := hWlPc
      have hWlProps := wlSnap_props hHist hLoW hHiW hWlEq
      have hInScope := wlActionWellFormed_inScope hWlProps.1 hWlProps.2.2.2 hActWf
      rcases hBranch with rfl | ⟨sApp, hApp, rfl⟩
      · have hExt := historyExtends_of_eq hHist rfl rfl
        have hPc' : WlPcWellFormed cfg { s with
            wlPc := if (decideRetry errClass == .reReadOnIndeterminate && decide (retries < maxImmediateRetries))
                    then .exec wl act rest (retries + 1) true else .idle,
            wlRocRetries := if (decideRetry errClass == .reReadOnIndeterminate && decide (retries < maxImmediateRetries))
                    then s.wlRocRetries + 1 else s.wlRocRetries,
            lastActor := none, lastRequest := none } := by
          cases hri : (decideRetry errClass == .reReadOnIndeterminate && decide (retries < maxImmediateRetries))
          · simp only [Bool.false_eq_true, ite_false]; trivial
          · simp only [ite_true]
            have hlt : retries < maxImmediateRetries := decide_eq_true_eq.mp ((Bool.and_eq_true _ _).mp hri).2
            exact ⟨⟨rW, hLoW, hHiW, hWlEq⟩, by omega, hActWf, hRestWf⟩
        exact ⟨hWf, hHist, hRSI, hWlCB, hPc', id, id,
          historyExtends_preserves_plPcWellFormed hExt rfl,
          ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
      · have hValid := wlActionWellFormed_validWlAction hWlProps.1 hWlProps.2.2.2 hActWf
        have hInvApp := applyWorkloadAction_preserves_invs hWf hHist hRSI hValid hApp
        obtain ⟨hRev', hHist', _, hNodes', _, _, _, _, _, _, _, _, hPlPc', _, hLA', hLR'⟩ :=
          applyWorkloadAction_props hApp
        have hExt : HistoryExtends s sApp :=
          historyExtends_of_append hHist (by omega) (by rw [hRev']; exact hHist')
        have hPc' : WlPcWellFormed cfg { sApp with
            wlPc := if (decideRetry errClass == .reReadOnIndeterminate && decide (retries < maxImmediateRetries))
                    then .exec wl act rest (retries + 1) true else .idle,
            wlRocRetries := if (decideRetry errClass == .reReadOnIndeterminate && decide (retries < maxImmediateRetries))
                    then s.wlRocRetries + 1 else s.wlRocRetries } := by
          cases hri : (decideRetry errClass == .reReadOnIndeterminate && decide (retries < maxImmediateRetries))
          · simp only [Bool.false_eq_true, ite_false]; trivial
          · simp only [ite_true]
            have hlt : retries < maxImmediateRetries := decide_eq_true_eq.mp ((Bool.and_eq_true _ _).mp hri).2
            exact ⟨⟨rW, by change baseRev sApp ≤ rW; rw [hExt.2.1]; exact hLoW, Nat.le_trans hHiW hExt.1, by change (snapAt sApp rW).workload = wl; rw [hExt.2.2 rW hLoW hHiW]; exact hWlEq⟩,
              by omega,
              historyExtends_preserves_wlActionWellFormed hExt hActWf,
              fun a ha => historyExtends_preserves_wlActionWellFormed hExt (hRestWf a ha)⟩
        refine ⟨hInvApp.1, hInvApp.2.1, hInvApp.2.2.1, hInvApp.2.2.2.1 hWlCB, hPc',
          hInvApp.2.2.2.2.1,
          fun hHnd => historyNodesNoDup_append hHnd hHist' (by show nodesNoDup sApp.nodes; rw [hNodes']; exact historyNodesNoDup_current hHist hHnd),
          historyExtends_preserves_plPcWellFormed hExt hPlPc',
          ⟨fun _ => ⟨act.toRequest, hLR', hInScope⟩,
           fun h => by change sApp.lastActor = some .placement at h; rw [hLA'] at h; cases h⟩⟩

private theorem plOwnStep_preserves_invs {cfg : ClusterConfig} {s s' : ClusterState}
    (hWf : CoreStoreWF cfg s)
    (hHist : HistoryWellFormed cfg s)
    (hRSI : RevStableInterval s)
    (hPlCB : PlCacheBoundsInv s)
    (hPlPc : PlPcWellFormed cfg s)
    (hStep : plOwnStep cfg s s') :
    CoreStoreWF cfg s' ∧
    HistoryWellFormed cfg s' ∧
    RevStableInterval s' ∧
    PlCacheBoundsInv s' ∧
    PlPcWellFormed cfg s' ∧
    (WlCacheBoundsInv s → WlCacheBoundsInv s') ∧
    (HistoryNodesNoDup s → HistoryNodesNoDup s') ∧
    (WlPcWellFormed cfg s → WlPcWellFormed cfg s') ∧
    ReqsInScopeInv cfg s' := by
  rcases hStep with hRest | hSyncU | hSyncN | hStart | hRead | hWrite | hFail
  · obtain ⟨_, _, rfl⟩ := hRest
    have hExt := historyExtends_of_eq hHist rfl rfl
    exact ⟨hWf, hHist, hRSI, hPlCB, historyExtends_preserves_plPcWellFormed hExt rfl hPlPc,
      id, id, historyExtends_preserves_wlPcWellFormed hExt rfl,
      ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
  · obtain ⟨_, r', hLt, hLe, rfl⟩ := hSyncU
    have hExt := historyExtends_of_eq hHist rfl rfl
    have hPlCB' : PlCacheBoundsInv { s with plCacheUnitsRev := r', lastActor := none, lastRequest := none } :=
      ⟨⟨Nat.le_trans hPlCB.1.1 (Nat.le_of_lt hLt), hLe⟩, hPlCB.2⟩
    exact ⟨hWf, hHist, hRSI, hPlCB', historyExtends_preserves_plPcWellFormed hExt rfl hPlPc,
      id, id, historyExtends_preserves_wlPcWellFormed hExt rfl,
      ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
  · obtain ⟨_, r', hLt, hLe, rfl⟩ := hSyncN
    have hExt := historyExtends_of_eq hHist rfl rfl
    have hPlCB' : PlCacheBoundsInv { s with plCacheNodesRev := r', lastActor := none, lastRequest := none } :=
      ⟨hPlCB.1, ⟨Nat.le_trans hPlCB.2.1 (Nat.le_of_lt hLt), hLe⟩⟩
    exact ⟨hWf, hHist, hRSI, hPlCB', historyExtends_preserves_plPcWellFormed hExt rfl hPlPc,
      id, id, historyExtends_preserves_wlPcWellFormed hExt rfl,
      ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
  · obtain ⟨_, _, u, _, _, huMem, _, rfl⟩ := hStart
    have hExt := historyExtends_of_eq hHist rfl rfl
    have hndU := (snapAt_wellFormed hHist hPlCB.1.1).2.2.2.2.1
    have hFindU := findUnit_of_mem_nodup hndU huMem
    have hPc' : PlPcWellFormed cfg { s with plPc := .readingNodes u, lastActor := none, lastRequest := none } :=
      ⟨s.plCacheUnitsRev, hPlCB.1.1, hPlCB.1.2, hFindU⟩
    exact ⟨hWf, hHist, hRSI, hPlCB, hPc', id, id,
      historyExtends_preserves_wlPcWellFormed hExt rfl,
      ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
  · rcases hRead with hReadN | hReread
    · obtain ⟨_, u, hPcEq, rfl⟩ := hReadN
      have hExt := historyExtends_of_eq hHist rfl rfl
      unfold PlPcWellFormed at hPlPc
      rw [hPcEq] at hPlPc
      obtain ⟨rU, hLoU, hHiU, hFindU⟩ := hPlPc
      have hPc' : PlPcWellFormed cfg { s with
          plPc := match reconcilePlacement { tenant := s.tenant, unit := u, nodes := plCacheNodes s } with
            | .ok (a :: rest) => .exec u (plCacheNodes s) a rest 0 false
            | _ => .idle,
          lastActor := none, lastRequest := none } := by
        cases hRec : reconcilePlacement { tenant := s.tenant, unit := u, nodes := plCacheNodes s } with
        | error _ => dsimp only; trivial
        | ok acts =>
          cases acts with
          | nil => dsimp only; trivial
          | cons a rest =>
            dsimp only
            rw [hWf.1] at hRec
            have hWfU := snapAt_wellFormed hHist hLoU
            have hPlValid := (hWfU.2.2.2.2.2 u (findUnit_mem hFindU).1).2.2.2.1
            have hInAll := reconcilePlacement_inScope (tenants := [cfg.tenant]) List.mem_cons_self hPlValid hRec
            refine ⟨⟨s.plCacheNodesRev, hPlCB.2.1, hPlCB.2.2, rfl⟩, Nat.zero_le _,
              ⟨rU, a :: rest, hLoU, hHiU, hFindU, hRec, List.mem_cons_self⟩,
              fun b hb => hInAll b (List.mem_cons_of_mem a hb)⟩
      exact ⟨hWf, hHist, hRSI, hPlCB, hPc', id, id,
        historyExtends_preserves_wlPcWellFormed hExt rfl,
        ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
    · obtain ⟨_, baseU, nodes, act, rest, retries, hPcEq, rfl⟩ := hReread
      have hExt := historyExtends_of_eq hHist rfl rfl
      unfold PlPcWellFormed at hPlPc
      rw [hPcEq] at hPlPc
      obtain ⟨hNodesSnap, hRetLe, _, hRestInScope⟩ := hPlPc
      have hBaseLe : baseRev s ≤ s.rev := historyWellFormed_baseRev_le_rev hHist
      have hPc' : PlPcWellFormed cfg { s with
          plPc := match findUnit s.units act.object.name with
            | none => .idle
            | some cur =>
              match reconcilePlacement { tenant := s.tenant, unit := cur, nodes := nodes } with
              | .error _ => .idle
              | .ok acts =>
                match plFindActionOfKind act.kind acts with
                | some act' => .exec cur nodes act' rest retries false
                | none => plRecomputeFrom s.tenant cur nodes rest,
          lastActor := none, lastRequest := none } := by
        cases hFind : findUnit s.units act.object.name with
        | none => dsimp only; trivial
        | some cur =>
          dsimp only
          have hCurNm : cur.name = act.object.name := (findUnit_mem hFind).2
          have hCurSnap : findUnit (snapAt s s.rev).units cur.name = some cur := by
            rw [snapAt_rev hHist, hCurNm]; exact hFind
          cases hRec : reconcilePlacement { tenant := s.tenant, unit := cur, nodes := nodes } with
          | error _ => dsimp only; trivial
          | ok acts =>
            dsimp only
            cases hKind : plFindActionOfKind act.kind acts with
            | some act' =>
              dsimp only
              rw [hWf.1] at hRec
              exact ⟨hNodesSnap, hRetLe,
                ⟨s.rev, acts, hBaseLe, Nat.le_refl _, hCurSnap, hRec, (plFindActionOfKind_mem hKind).1⟩,
                hRestInScope⟩
            | none =>
              dsimp only
              exact plRecomputeFrom_plPcWellFormed
                (s := { s with lastActor := none, lastRequest := none })
                hWf.1 hNodesSnap ⟨s.rev, hBaseLe, Nat.le_refl _, hCurSnap⟩ hRestInScope
      exact ⟨hWf, hHist, hRSI, hPlCB, hPc', id, id,
        historyExtends_preserves_wlPcWellFormed hExt rfl,
        ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
  · obtain ⟨_, baseU, nodes, act, rest, retries, hPcEq, hBody⟩ := hWrite
    unfold PlPcWellFormed at hPlPc
    rw [hPcEq] at hPlPc
    obtain ⟨⟨rN, hLoN, hHiN, hNodesEq⟩, hRetLe, hActWf, hRestInScope⟩ := hPlPc
    have hInScope := plActionWellFormed_inScope hHist hActWf
    have hActPl := plActionWellFormed_validPlacementLeafPaths hHist hActWf
    cases hApp : applyPlacementAction s act with
    | some sApp =>
      simp only [hApp] at hBody
      subst hBody
      have hInvApp := applyPlacementAction_preserves_invs hWf hHist hRSI hActPl hApp
      obtain ⟨hRev', hHist', _, _, hNodes', _, _, _, _, _, _, _, hWlPc', _, _, hLA', hLR'⟩ :=
        applyPlacementAction_props hApp
      have hExt : HistoryExtends s sApp :=
        historyExtends_of_append hHist (by omega) (by rw [hRev']; exact hHist')
      have hPc' : PlPcWellFormed cfg { sApp with
          plPc := match findUnit sApp.units act.object.name with
            | some u' => plRecomputeFrom s.tenant u' nodes rest
            | none => .idle } := by
        cases hFind' : findUnit sApp.units act.object.name with
        | none => dsimp only; trivial
        | some u' =>
          dsimp only
          have hu'Nm : u'.name = act.object.name := (findUnit_mem hFind').2
          have hu'Snap : findUnit (snapAt sApp sApp.rev).units u'.name = some u' := by
            rw [snapAt_rev hInvApp.2.1, hu'Nm]; exact hFind'
          have hBaseLe' : baseRev sApp ≤ sApp.rev := historyWellFormed_baseRev_le_rev hInvApp.2.1
          exact plRecomputeFrom_plPcWellFormed (s := sApp) hWf.1
            ⟨rN, by rw [hExt.2.1]; exact hLoN, Nat.le_trans hHiN hExt.1, by rw [hExt.2.2 rN hLoN hHiN]; exact hNodesEq⟩
            ⟨sApp.rev, hBaseLe', Nat.le_refl _, hu'Snap⟩
            hRestInScope
      refine ⟨hInvApp.1, hInvApp.2.1, hInvApp.2.2.1, hInvApp.2.2.2.2.1 hPlCB, hPc',
        hInvApp.2.2.2.1,
        fun hHnd => historyNodesNoDup_append hHnd hHist' (by show nodesNoDup sApp.nodes; rw [hNodes']; exact historyNodesNoDup_current hHist hHnd),
        historyExtends_preserves_wlPcWellFormed hExt hWlPc',
        ⟨(fun h => by change sApp.lastActor = some .workload at h; rw [hLA'] at h; cases h),
         fun _ => ⟨act.toRequest, hLR', hInScope⟩⟩⟩
    | none =>
      simp only [hApp] at hBody
      have hExt := historyExtends_of_eq hHist rfl rfl
      split at hBody
      · subst hBody
        exact ⟨hWf, hHist, hRSI, hPlCB, trivial, id, id,
          historyExtends_preserves_wlPcWellFormed hExt rfl,
          ⟨(fun h => by cases h), fun _ => ⟨act.toRequest, rfl, hInScope⟩⟩⟩
      · subst hBody
        have hPc' : PlPcWellFormed cfg { s with
            plPc := if retries < maxImmediateRetries then .exec baseU nodes act rest (retries + 1) true else .idle,
            plRocRetries := s.plRocRetries + 1,
            lastActor := some .placement, lastRequest := some act.toRequest } := by
          by_cases hlt : retries < maxImmediateRetries
          · simp only [hlt, ite_true]
            exact ⟨⟨rN, hLoN, hHiN, hNodesEq⟩, by omega, hActWf, hRestInScope⟩
          · simp only [hlt, ite_false]; trivial
        exact ⟨hWf, hHist, hRSI, hPlCB, hPc', id, id,
          historyExtends_preserves_wlPcWellFormed hExt rfl,
          ⟨(fun h => by cases h), fun _ => ⟨act.toRequest, rfl, hInScope⟩⟩⟩
  · obtain ⟨_, _, hReadFail | hWriteFail⟩ := hFail
    · obtain ⟨_, rfl⟩ := hReadFail
      have hExt := historyExtends_of_eq hHist rfl rfl
      exact ⟨hWf, hHist, hRSI, hPlCB, trivial, id, id,
        historyExtends_preserves_wlPcWellFormed hExt rfl,
        ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
    · obtain ⟨baseU, nodes, act, rest, retries, errClass, hPcEq, _, hBranch⟩ := hWriteFail
      unfold PlPcWellFormed at hPlPc
      rw [hPcEq] at hPlPc
      obtain ⟨⟨rN, hLoN, hHiN, hNodesEq⟩, hRetLe, hActWf, hRestInScope⟩ := hPlPc
      have hInScope := plActionWellFormed_inScope hHist hActWf
      have hActPl := plActionWellFormed_validPlacementLeafPaths hHist hActWf
      rcases hBranch with rfl | ⟨sApp, hApp, rfl⟩
      · have hExt := historyExtends_of_eq hHist rfl rfl
        have hPc' : PlPcWellFormed cfg { s with
            plPc := if (decideRetry errClass == .reReadOnIndeterminate && decide (retries < maxImmediateRetries))
                    then .exec baseU nodes act rest (retries + 1) true else .idle,
            plRocRetries := if (decideRetry errClass == .reReadOnIndeterminate && decide (retries < maxImmediateRetries))
                    then s.plRocRetries + 1 else s.plRocRetries,
            lastActor := none, lastRequest := none } := by
          cases hri : (decideRetry errClass == .reReadOnIndeterminate && decide (retries < maxImmediateRetries))
          · simp only [Bool.false_eq_true, ite_false]; trivial
          · simp only [ite_true]
            have hlt : retries < maxImmediateRetries := decide_eq_true_eq.mp ((Bool.and_eq_true _ _).mp hri).2
            exact ⟨⟨rN, hLoN, hHiN, hNodesEq⟩, by omega, hActWf, hRestInScope⟩
        exact ⟨hWf, hHist, hRSI, hPlCB, hPc', id, id,
          historyExtends_preserves_wlPcWellFormed hExt rfl,
          ⟨(fun h => by cases h), (fun h => by cases h)⟩⟩
      · have hInvApp := applyPlacementAction_preserves_invs hWf hHist hRSI hActPl hApp
        obtain ⟨hRev', hHist', _, _, hNodes', _, _, _, _, _, _, _, hWlPc', _, _, hLA', hLR'⟩ :=
          applyPlacementAction_props hApp
        have hExt : HistoryExtends s sApp :=
          historyExtends_of_append hHist (by omega) (by rw [hRev']; exact hHist')
        have hPc' : PlPcWellFormed cfg { sApp with
            plPc := if (decideRetry errClass == .reReadOnIndeterminate && decide (retries < maxImmediateRetries))
                    then .exec baseU nodes act rest (retries + 1) true else .idle,
            plRocRetries := if (decideRetry errClass == .reReadOnIndeterminate && decide (retries < maxImmediateRetries))
                    then s.plRocRetries + 1 else s.plRocRetries } := by
          cases hri : (decideRetry errClass == .reReadOnIndeterminate && decide (retries < maxImmediateRetries))
          · simp only [Bool.false_eq_true, ite_false]; trivial
          · simp only [ite_true]
            have hlt : retries < maxImmediateRetries := decide_eq_true_eq.mp ((Bool.and_eq_true _ _).mp hri).2
            exact ⟨⟨rN, by change baseRev sApp ≤ rN; rw [hExt.2.1]; exact hLoN, Nat.le_trans hHiN hExt.1, by change (snapAt sApp rN).nodes = nodes; rw [hExt.2.2 rN hLoN hHiN]; exact hNodesEq⟩,
              by omega,
              historyExtends_preserves_plActionWellFormed hExt hActWf,
              hRestInScope⟩
        refine ⟨hInvApp.1, hInvApp.2.1, hInvApp.2.2.1, hInvApp.2.2.2.2.1 hPlCB, hPc',
          hInvApp.2.2.2.1,
          fun hHnd => historyNodesNoDup_append hHnd hHist' (by show nodesNoDup sApp.nodes; rw [hNodes']; exact historyNodesNoDup_current hHist hHnd),
          historyExtends_preserves_wlPcWellFormed hExt hWlPc',
          ⟨(fun h => by change sApp.lastActor = some .workload at h; rw [hLA'] at h; cases h),
           fun _ => ⟨act.toRequest, hLR', hInScope⟩⟩⟩

theorem next_preserves_clusterInv {cfg : ClusterConfig} {s s' : ClusterState}
    (hInv : ClusterInv cfg s) (hNext : Next cfg s s') : ClusterInv cfg s' := by
  obtain ⟨hWf, hHist, hRSI, hCB, hHnd, hWlPc, hPlPc, hReqs⟩ := hInv
  rcases hNext with hCom | hWl | hPl
  · have h := commonStep_preserves_invs hWf hHist hRSI hCom
    exact ⟨h.1, h.2.1, h.2.2.1, h.2.2.2.2.2.1 hCB, h.2.2.2.2.2.2.1 hHnd,
      h.2.2.2.2.2.2.2.1 hWlPc, h.2.2.2.2.2.2.2.2.1 hPlPc, h.2.2.2.2.2.2.2.2.2 hReqs⟩
  · have h := wlOwnStep_preserves_invs hWf hHist hRSI hCB.1 hWlPc hWl
    exact ⟨h.1, h.2.1, h.2.2.1, ⟨h.2.2.2.1, h.2.2.2.2.2.1 hCB.2⟩,
      h.2.2.2.2.2.2.1 hHnd, h.2.2.2.2.1, h.2.2.2.2.2.2.2.1 hPlPc, h.2.2.2.2.2.2.2.2⟩
  · have h := plOwnStep_preserves_invs hWf hHist hRSI hCB.2 hPlPc hPl
    exact ⟨h.1, h.2.1, h.2.2.1, ⟨h.2.2.2.2.2.1 hCB.1, h.2.2.2.1⟩,
      h.2.2.2.2.2.2.1 hHnd, h.2.2.2.2.2.2.2.1 hWlPc, h.2.2.2.2.1, h.2.2.2.2.2.2.2.2⟩

theorem openWorkloadNext_preserves_openWlInv {cfg : ClusterConfig} {s s' : ClusterState}
    (hInv : OpenWlInv cfg s) (hNext : OpenWorkloadNext cfg s s') : OpenWlInv cfg s' := by
  obtain ⟨hWf, hHist, hRSI, hWlCB, hWlPc⟩ := hInv
  rcases hNext with hCom | hWl | hPeer
  · have h := commonStep_preserves_invs hWf hHist hRSI hCom
    exact ⟨h.1, h.2.1, h.2.2.1, h.2.2.2.1 hWlCB, h.2.2.2.2.2.2.2.1 hWlPc⟩
  · have h := wlOwnStep_preserves_invs hWf hHist hRSI hWlCB hWlPc hWl
    exact ⟨h.1, h.2.1, h.2.2.1, h.2.2.2.1, h.2.2.2.2.1⟩
  · have hFrame := peerStoreBudgetFrame_preserves_history_and_rsi hHist hRSI hPeer.1
    have hCB' := wlPeerEnvStep_preserves_wlCacheBounds hHist hRSI hWlCB hPeer
    have hExt := historyExtends_of_peerFrame hHist hPeer.1
    exact ⟨storeWellFormed_to_core hFrame.1, hFrame.2.1, hFrame.2.2.1, hCB',
      historyExtends_preserves_wlPcWellFormed hExt hPeer.2.2.2.1 hWlPc⟩

theorem openPlacementNext_preserves_openPlInv {cfg : ClusterConfig} {s s' : ClusterState}
    (hInv : OpenPlInv cfg s) (hNext : OpenPlacementNext cfg s s') : OpenPlInv cfg s' := by
  obtain ⟨hWf, hHist, hRSI, hPlCB, hPlPc⟩ := hInv
  rcases hNext with hCom | hPl | hPeer
  · have h := commonStep_preserves_invs hWf hHist hRSI hCom
    exact ⟨h.1, h.2.1, h.2.2.1, h.2.2.2.2.1 hPlCB, h.2.2.2.2.2.2.2.2.1 hPlPc⟩
  · have h := plOwnStep_preserves_invs hWf hHist hRSI hPlCB hPlPc hPl
    exact ⟨h.1, h.2.1, h.2.2.1, h.2.2.2.1, h.2.2.2.2.1⟩
  · have hFrame := peerStoreBudgetFrame_preserves_history_and_rsi hHist hRSI hPeer.1
    have hCB' := plPeerEnvStep_preserves_plCacheBounds hHist hRSI hPlCB hPeer
    have hExt := historyExtends_of_peerFrame hHist hPeer.1
    exact ⟨storeWellFormed_to_core hFrame.1, hFrame.2.1, hFrame.2.2.1, hCB',
      historyExtends_preserves_plPcWellFormed hExt hPeer.2.2.2.1 hPlPc⟩

theorem always_clusterInv {cfg : ClusterConfig} {tr : Trace ClusterState}
    (hInit : Init cfg (tr 0)) (hNext : always (liftAction (Next cfg)) tr) :
    always (liftState (ClusterInv cfg)) tr :=
  always_of_stable_state hNext (fun _ _ hN hI => next_preserves_clusterInv hI hN) (init_clusterInv hInit)

theorem always_openWlInv {cfg : ClusterConfig} {tr : Trace ClusterState}
    (hInit : Init cfg (tr 0)) (hNext : always (liftAction (OpenWorkloadNext cfg)) tr) :
    always (liftState (OpenWlInv cfg)) tr :=
  always_of_stable_state hNext (fun _ _ hN hI => openWorkloadNext_preserves_openWlInv hI hN) (init_openWlInv hInit)

theorem always_openPlInv {cfg : ClusterConfig} {tr : Trace ClusterState}
    (hInit : Init cfg (tr 0)) (hNext : always (liftAction (OpenPlacementNext cfg)) tr) :
    always (liftState (OpenPlInv cfg)) tr :=
  always_of_stable_state hNext (fun _ _ hN hI => openPlacementNext_preserves_openPlInv hI hN) (init_openPlInv hInit)

/-! ### Section 5: Protected Guarantee Theorems and Rely/Guarantee Discharges -/

theorem next_step_workload_guarantee {cfg : ClusterConfig} {s s' : ClusterState}
    (hInv : ClusterInv cfg s) (hNext : Next cfg s s') :
    workloadGuaranteeStep cfg s s' := by
  have hInv' := next_preserves_clusterInv hInv hNext
  refine ⟨hInv'.2.2.2.2.2.2.2.1, ?_⟩
  intro hFaults hCur hAct d hMatch
  obtain ⟨_, _, _, _, _, hWlPc, _, _⟩ := hInv
  rcases hNext with (hStut | hFault) | (hRest | hSyncW | hSyncU | hStart | hRead | hWrite | hFail) | (hPRest | hPSyncU | hPSyncN | hPStart | hPRead | hPWrite | hPFail)
  · rw [hStut]; exact placementPreserved_refl s
  · cases hFault <;> simp_all
  · obtain ⟨_, _, rfl⟩ := hRest; cases hAct
  · obtain ⟨_, _, _, _, rfl⟩ := hSyncW; cases hAct
  · obtain ⟨_, _, _, _, rfl⟩ := hSyncU; cases hAct
  · obtain ⟨_, _, _, rfl⟩ := hStart; cases hAct
  · rcases hRead with ⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩ <;> cases hAct
  · obtain ⟨_, wl, act, rest, retries, hPcEq, hBody⟩ := hWrite
    unfold WlPcWellFormed at hWlPc
    rw [hPcEq] at hWlPc
    unfold wlInputCurrent at hCur
    rw [hPcEq] at hCur
    obtain ⟨hWlNameS, _, hWlSpecS⟩ := hCur
    obtain ⟨hWfM, hNameD, _, hSpecD, hRank0⟩ := hMatch
    have hWlNameD : wl.name = d.name := hWlNameS.trans hNameD
    have hWlSpecD : wl.spec = d.spec := hWlSpecS.trans hSpecD
    have hBad0 : badDesiredCount d s.units = 0 := by
      unfold workloadRank workloadSpecRank at hRank0; omega
    have hSur0 : surplusCount d s.units = 0 := by
      unfold workloadRank workloadSpecRank at hRank0; omega
    have hActWf : WlActionWellFormed cfg s wl act := hWlPc.2.2.1
    cases hApp : applyWorkloadAction s act with
    | none =>
      simp only [hApp] at hBody
      split at hBody <;> (subst hBody; exact placementPreserved_refl s)
    | some sApp =>
      simp only [hApp] at hBody
      subst hBody
      obtain ⟨_, hActBody⟩ := hActWf
      unfold applyWorkloadAction at hApp
      cases hk : act.kind <;> simp only [hk] at hActBody hApp
      · obtain ⟨_, _, ⟨i, hiLt, hiNm⟩, _, _, _⟩ := hActBody
        cases hds : act.unitSpec with
        | none => simp only [hds] at hApp; cases hApp
        | some ds =>
          simp only [hds] at hApp
          split at hApp
          · cases hf : findUnit s.units act.object.name with
            | some _ => simp only [hf] at hApp; cases hApp
            | none =>
              exfalso
              have hiRange : i ∈ List.range d.spec.replicas :=
                List.mem_range.mpr (by rw [← hWlSpecD]; exact hiLt)
              have hBadI := (filter_length_zero_iff _ _).mp hBad0 i hiRange
              have hNmEq : act.object.name = unitName d.name i := by rw [hiNm, hWlNameD]
              rw [hNmEq] at hf
              simp only [unitMatchesDesired, hf, Bool.not_false] at hBadI
              cases hBadI
          · cases hf : findUnit s.units act.object.name with
            | none => simp only [hf] at hApp; cases hApp
            | some cur =>
              simp only [hf] at hApp
              split at hApp
              · cases hApp
              · cases hApp
                refine ⟨rfl, updateUnitByName_preserves_unitsPlacementSame s.units act.object.name _ ?_⟩
                intro u; exact ⟨rfl, rfl, rfl, rfl⟩
      · obtain ⟨_, _, _, _, _, hNe0, _⟩ := hActBody
        cases hds : act.unitSpec with
        | none => simp only [hds] at hApp; cases hApp
        | some ds =>
          simp only [hds] at hApp
          have hBeq0 : (act.expectedRev == 0) = false := by
            cases h : (act.expectedRev == 0)
            · rfl
            · exact False.elim (hNe0 (beq_iff_eq.mp h))
          simp only [hBeq0, Bool.false_eq_true, ite_false] at hApp
          cases hf : findUnit s.units act.object.name with
          | none => simp only [hf] at hApp; cases hApp
          | some cur =>
            simp only [hf] at hApp
            split at hApp
            · cases hApp
            · cases hApp
              refine ⟨rfl, updateUnitByName_preserves_unitsPlacementSame s.units act.object.name _ ?_⟩
              intro u; exact ⟨rfl, rfl, rfl, rfl⟩
      · obtain ⟨_, _, _, hNotInDes⟩ := hActBody
        cases hf : findUnit s.units act.object.name with
        | none => simp only [hf] at hApp; cases hApp
        | some cur =>
          exfalso
          obtain ⟨hCurMem, hCurNm⟩ := findUnit_mem hf
          have hCurOwn : cur.spec.owner = [qualifiedWorkload, d.name] := by
            rw [← hNameD, show s.workload.name = cfg.workloadName from hWfM.2.1]
            exact (hWfM.2.2.2.2.2.2 cur hCurMem).2.2.1
          have hSurCur := (filter_length_zero_iff _ _).mp hSur0 cur hCurMem
          unfold isSurplusUnit desiredUnitNames at hSurCur
          rw [hCurOwn, hCurNm, ← hWlNameD, ← hWlSpecD] at hSurCur
          simp only [beq_self_eq_true, hNotInDes, Bool.not_false, Bool.and_true] at hSurCur
          cases hSurCur
      · cases hst : act.workloadStatus with
        | none => simp only [hst] at hApp; cases hApp
        | some st =>
          simp only [hst] at hApp
          split at hApp
          · cases hApp
          · cases hApp
            exact placementPreserved_refl s
  · have h1 := hFail.1; rw [hFaults] at h1; cases h1
  · obtain ⟨_, _, rfl⟩ := hPRest; cases hAct
  · obtain ⟨_, _, _, _, rfl⟩ := hPSyncU; cases hAct
  · obtain ⟨_, _, _, _, rfl⟩ := hPSyncN; cases hAct
  · obtain ⟨_, _, _, _, _, _, _, rfl⟩ := hPStart; cases hAct
  · rcases hPRead with ⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩ <;> cases hAct
  · obtain ⟨_, _, _, act, _, _, _, hBody⟩ := hPWrite
    cases hApp : applyPlacementAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      obtain ⟨_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, hLA, _⟩ := applyPlacementAction_props hApp
      change sApp.lastActor = some .workload at hAct
      rw [hLA] at hAct; cases hAct
    | none =>
      simp only [hApp] at hBody
      split at hBody <;> (subst hBody; cases hAct)
  · have h1 := hPFail.1; rw [hFaults] at h1; cases h1

theorem next_step_placement_guarantee {cfg : ClusterConfig} {s s' : ClusterState}
    (hInv : ClusterInv cfg s) (hNext : Next cfg s s') :
    placementGuaranteeStep cfg s s' := by
  have hInv' := next_preserves_clusterInv hInv hNext
  refine ⟨hInv'.2.2.2.2.2.2.2.2, ?_⟩
  intro hAct
  rcases hNext with (hStut | hFault) | (hRest | hSyncW | hSyncU | hStart | hRead | hWrite | hFail) | (hPRest | hPSyncU | hPSyncN | hPStart | hPRead | hPWrite | hPFail)
  · rw [hStut]; exact workloadPreserved_refl s
  · cases hFault with
    | rewindCache slot _ _ _ _ => cases slot <;> cases hAct
    | _ => cases hAct
  · obtain ⟨_, _, rfl⟩ := hRest; cases hAct
  · obtain ⟨_, _, _, _, rfl⟩ := hSyncW; cases hAct
  · obtain ⟨_, _, _, _, rfl⟩ := hSyncU; cases hAct
  · obtain ⟨_, _, _, rfl⟩ := hStart; cases hAct
  · rcases hRead with ⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩ <;> cases hAct
  · obtain ⟨_, _, act, _, _, _, hBody⟩ := hWrite
    cases hApp : applyWorkloadAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      obtain ⟨_, _, _, _, _, _, _, _, _, _, _, _, _, _, hLA, _⟩ := applyWorkloadAction_props hApp
      change sApp.lastActor = some .placement at hAct
      rw [hLA] at hAct; cases hAct
    | none =>
      simp only [hApp] at hBody
      split at hBody <;> (subst hBody; cases hAct)
  · obtain ⟨_, _, ⟨_, rfl⟩ | ⟨_, act, _, _, _, _, _, rfl | ⟨sApp, hApp, rfl⟩⟩⟩ := hFail
    · cases hAct
    · cases hAct
    · obtain ⟨_, _, _, _, _, _, _, _, _, _, _, _, _, _, hLA, _⟩ := applyWorkloadAction_props hApp
      change sApp.lastActor = some .placement at hAct
      rw [hLA] at hAct; cases hAct
  · obtain ⟨_, _, rfl⟩ := hPRest; cases hAct
  · obtain ⟨_, _, _, _, rfl⟩ := hPSyncU; cases hAct
  · obtain ⟨_, _, _, _, rfl⟩ := hPSyncN; cases hAct
  · obtain ⟨_, _, _, _, _, _, _, rfl⟩ := hPStart; cases hAct
  · rcases hPRead with ⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩ <;> cases hAct
  · obtain ⟨_, _, _, act, _, _, _, hBody⟩ := hPWrite
    cases hApp : applyPlacementAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      have hP := applyPlacementAction_preserves_workload hApp
      exact ⟨hP.1, hP.2.1, hP.2.2⟩
    | none =>
      simp only [hApp] at hBody
      split at hBody <;> (subst hBody; exact workloadPreserved_refl s)
  · obtain ⟨_, _, ⟨_, rfl⟩ | ⟨_, _, act, _, _, _, _, _, rfl | ⟨sApp, hApp, rfl⟩⟩⟩ := hPFail
    · cases hAct
    · cases hAct
    · have hP := applyPlacementAction_preserves_workload hApp
      exact ⟨hP.1, hP.2.1, hP.2.2⟩

theorem workload_guarantee_proof (cfg : ClusterConfig) (tr : Trace ClusterState)
    (hInit : Init cfg (tr 0))
    (hNext : always (liftAction (Next cfg)) tr) :
    always (WorkloadGuarantee cfg) tr := by
  have hInv := always_clusterInv hInit hNext
  intro k
  exact next_step_workload_guarantee (hInv k) (hNext k)

theorem placement_guarantee_proof (cfg : ClusterConfig) (tr : Trace ClusterState)
    (hInit : Init cfg (tr 0))
    (hNext : always (liftAction (Next cfg)) tr) :
    always (PlacementGuarantee cfg) tr := by
  have hInv := always_clusterInv hInit hNext
  intro k
  exact next_step_placement_guarantee (hInv k) (hNext k)

theorem entails_wlGuarantee_plRely (cfg : ClusterConfig) :
    entails (WorkloadGuarantee cfg) (PlacementRely cfg) :=
  fun _ h => h.2

theorem entails_plGuarantee_wlRely (cfg : ClusterConfig) :
    entails (PlacementGuarantee cfg) (WorkloadRely cfg) :=
  fun _ h _ hAct => h.2 hAct

/-! ### Section 6: ADR 0054 `specRank` Monotonicity and ADR 0055 Lemma (iii) -/

private theorem unitOwnedSpecMatches_desired (d : DesiredWorkload) (pl : Option Placement) :
    unitOwnedSpecMatches (desiredUnitSpecOf d)
      (unitSpecFromTemplate [qualifiedWorkload, d.name] d.spec.template d.spec.refs pl) = true := by
  simp only [desiredUnitSpecOf, unitSpecFromTemplate, UnitSpec.unitTemplate, unitOwnedSpecMatches,
    beq_self_eq_true, refMapEqual_refl, templateEquivalent_refl, Bool.and_self]

theorem applyWorkloadAction_specRank_le {cfg : ClusterConfig} {d : DesiredWorkload}
    {s s' : ClusterState} {wl : WorkloadItem} {act : Action}
    (_hWf : CoreStoreWF cfg s)
    (hWlName : wl.name = d.name) (hWlSpec : wl.spec = d.spec)
    (hAct : WlActionWellFormed cfg s wl act)
    (hApp : applyWorkloadAction s act = some s') :
    workloadSpecRank d s'.units ≤ workloadSpecRank d s.units := by
  have hDesiredEq : desiredUnitSpec wl = desiredUnitSpecOf d := by
    unfold desiredUnitSpec desiredUnitSpecOf; rw [hWlName, hWlSpec]
  have hDsOwnNe : (desiredUnitSpecOf d).owner.isEmpty = false := rfl
  obtain ⟨_, hBody⟩ := hAct
  unfold applyWorkloadAction at hApp
  cases hk : act.kind <;> simp only [hk] at hBody hApp
  · obtain ⟨_, _, ⟨i, hiLt, hiNm⟩, hus, _, _⟩ := hBody
    rw [hus] at hApp
    have hiRange : i ∈ List.range d.spec.replicas := List.mem_range.mpr (by rw [← hWlSpec]; exact hiLt)
    have hNmEq : act.object.name = unitName d.name i := by rw [hiNm, hWlName]
    have huInDes : (desiredUnitNames d).any (fun n => n == act.object.name) = true :=
      List.any_eq_true.mpr ⟨unitName d.name i, List.mem_map.mpr ⟨i, hiRange, rfl⟩, by rw [hNmEq]; exact beq_self_eq_true _⟩
    dsimp only at hApp
    split at hApp
    · cases hf : findUnit s.units act.object.name with
      | some _ => simp only [hf] at hApp; cases hApp
      | none =>
        simp only [hf] at hApp; cases hApp
        let newU : UnitItem := {
          name := act.object.name, generation := 1, revision := s.rev + 1,
          spec := unitSpecFromTemplate [qualifiedWorkload, d.name] d.spec.template d.spec.refs none,
          status := { phase := .pending, conditions := [] }, hasStatus := false
        }
        have hUnitsEq : (commitStore s s.workload (s.units ++ [{
            name := act.object.name, generation := 1, revision := s.rev + 1,
            spec := { desiredUnitSpec wl with placement := none },
            status := { phase := .pending, conditions := [] }, hasStatus := false
          }]) s.nodes (some .workload) (some act.toRequest)).units = s.units ++ [newU] := by
          simp only [commitStore, newU, hDesiredEq, desiredUnitSpecOf, unitSpecFromTemplate]
        rw [hUnitsEq]
        have hBadLe : badDesiredCount d (s.units ++ [newU]) ≤ badDesiredCount d s.units := by
          unfold badDesiredCount
          refine filter_length_le_of_imp (List.range d.spec.replicas) _ _ (fun j hj => ?_)
          unfold unitMatchesDesired at hj ⊢
          rw [findUnit_append_none (uNew := newU) (unitName d.name j) hf] at hj
          cases hjn : (newU.name == unitName d.name j)
          · simp only [hjn, Bool.false_eq_true, ite_false] at hj; exact hj
          · simp only [hjn, ite_true, newU, unitOwnedSpecMatches_desired] at hj
            simp only [unitSpecFromTemplate, beq_self_eq_true, Bool.true_and, Bool.not_true] at hj
            cases hj
        have hRetLe : retiredDesiredCount d (s.units ++ [newU]) ≤ retiredDesiredCount d s.units := by
          unfold retiredDesiredCount
          refine filter_length_le_of_imp (List.range d.spec.replicas) _ _ (fun j hj => ?_)
          unfold unitHasRetiredDesired at hj ⊢
          rw [findUnit_append_none (uNew := newU) (unitName d.name j) hf] at hj
          cases hjn : (newU.name == unitName d.name j)
          · simp only [hjn, Bool.false_eq_true, ite_false] at hj; exact hj
          · simp only [hjn, ite_true, newU, unitOwnedSpecMatches_desired] at hj
            simp only [unitSpecFromTemplate, beq_self_eq_true, Bool.true_and, Bool.not_true, Bool.false_and] at hj
            cases hj
        have hSurEq : surplusCount d (s.units ++ [newU]) = surplusCount d s.units := by
          unfold surplusCount
          exact filter_length_append_false s.units newU (isSurplusUnit d)
            (by simp only [isSurplusUnit, newU, huInDes, Bool.not_true, Bool.and_false])
        unfold workloadSpecRank; omega
    · cases hf : findUnit s.units act.object.name with
      | none => simp only [hf] at hApp; cases hApp
      | some cur =>
        simp only [hf] at hApp
        split at hApp
        · cases hApp
        · cases hApp
          let fUpd : UnitItem → UnitItem := fun u => {
            u with
            generation := u.generation + 1
            revision := s.rev + 1
            spec := applyUnitOwnedSpec u.spec (desiredUnitSpecOf d)
          }
          have hUnitsEq : (commitStore s s.workload (updateUnitByName act.object.name (fun u => {
              u with
              generation := u.generation + 1
              revision := s.rev + 1
              spec := applyUnitOwnedSpec u.spec (desiredUnitSpec wl)
            }) s.units) s.nodes (some .workload) (some act.toRequest)).units =
              updateUnitByName act.object.name fUpd s.units := by
            simp only [commitStore, fUpd, hDesiredEq]
          rw [hUnitsEq]
          have hBadLe : badDesiredCount d (updateUnitByName act.object.name fUpd s.units) ≤
              badDesiredCount d s.units := by
            unfold badDesiredCount
            refine filter_length_le_of_imp (List.range d.spec.replicas) _ _ (fun j hj => ?_)
            unfold unitMatchesDesired at hj ⊢
            rw [findUnit_updateUnitByName act.object.name fUpd (fun _ => rfl) (unitName d.name j)] at hj
            cases hjn : (act.object.name == unitName d.name j)
            · simp only [hjn, Bool.false_eq_true, ite_false] at hj; exact hj
            · simp only [hjn, ite_true] at hj
              rw [← beq_iff_eq.mp hjn, hf] at hj ⊢
              simp only [Option.map, fUpd] at hj
              cases hOwn : (cur.spec.owner == [qualifiedWorkload, d.name])
              · simp [hOwn]
              · cases hMat : unitOwnedSpecMatches (desiredUnitSpecOf d) cur.spec
                · simp [hMat]
                · exfalso
                  have hMat' := applyUnitOwnedSpec_preserves_matches (desiredUnitSpecOf d) cur.spec hDsOwnNe hMat
                  have hOwn' : (applyUnitOwnedSpec cur.spec (desiredUnitSpecOf d)).owner = [qualifiedWorkload, d.name] := rfl
                  simp only [hOwn', beq_self_eq_true, hMat', Bool.and_self, Bool.not_true] at hj
                  cases hj
          have hRetLe : retiredDesiredCount d (updateUnitByName act.object.name fUpd s.units) ≤
              retiredDesiredCount d s.units := by
            unfold retiredDesiredCount
            refine filter_length_le_of_imp (List.range d.spec.replicas) _ _ (fun j hj => ?_)
            unfold unitHasRetiredDesired at hj ⊢
            rw [findUnit_updateUnitByName act.object.name fUpd (fun _ => rfl) (unitName d.name j)] at hj
            cases hjn : (act.object.name == unitName d.name j)
            · simp only [hjn, Bool.false_eq_true, ite_false] at hj; exact hj
            · simp only [hjn, ite_true] at hj
              rw [← beq_iff_eq.mp hjn, hf] at hj ⊢
              simp only [Option.map, fUpd, Bool.and_eq_true, hasRetiredUnitOwnedFields_applyUnitOwnedSpec] at hj
              have hRetCur : hasRetiredUnitOwnedFields (desiredUnitSpecOf d) cur.spec = true := hj.2
              have hMisCur : unitOwnedSpecMatches (desiredUnitSpecOf d) cur.spec = false := by
                cases hM : unitOwnedSpecMatches (desiredUnitSpecOf d) cur.spec
                · rfl
                · have hNo := unitOwnedSpecMatches_not_hasRetired (desiredUnitSpecOf d) cur.spec hM
                  rw [hNo] at hRetCur; cases hRetCur
              simp only [hMisCur, Bool.and_false, Bool.not_false, hRetCur, Bool.and_self]
          have hSurLe : surplusCount d (updateUnitByName act.object.name fUpd s.units) ≤
              surplusCount d s.units := by
            unfold surplusCount
            refine updateUnitByName_filter_le act.object.name fUpd (isSurplusUnit d) s.units ?_
            intro u _ huNm hSurF
            exfalso
            simp only [isSurplusUnit, fUpd, huNm, huInDes, Bool.not_true, Bool.and_false] at hSurF
            cases hSurF
          unfold workloadSpecRank; omega
  · obtain ⟨_, _, ⟨i, hiLt, hiNm⟩, hus, _, _, _⟩ := hBody
    rw [hus] at hApp
    have hiRange : i ∈ List.range d.spec.replicas := List.mem_range.mpr (by rw [← hWlSpec]; exact hiLt)
    have hNmEq : act.object.name = unitName d.name i := by rw [hiNm, hWlName]
    have huInDes : (desiredUnitNames d).any (fun n => n == act.object.name) = true :=
      List.any_eq_true.mpr ⟨unitName d.name i, List.mem_map.mpr ⟨i, hiRange, rfl⟩, by rw [hNmEq]; exact beq_self_eq_true _⟩
    dsimp only at hApp
    split at hApp
    · cases hApp
    · cases hf : findUnit s.units act.object.name with
      | none => simp only [hf] at hApp; cases hApp
      | some cur =>
        simp only [hf] at hApp
        split at hApp
        · cases hApp
        · cases hApp
          let fUpd : UnitItem → UnitItem := fun u => {
            u with
            generation := u.generation + 1
            revision := s.rev + 1
            spec := pruneUnitOwnedSpec u.spec (desiredUnitSpecOf d)
          }
          have hUnitsEq : (commitStore s s.workload (updateUnitByName act.object.name (fun u => {
              u with
              generation := u.generation + 1
              revision := s.rev + 1
              spec := pruneUnitOwnedSpec u.spec (desiredUnitSpec wl)
            }) s.units) s.nodes (some .workload) (some act.toRequest)).units =
              updateUnitByName act.object.name fUpd s.units := by
            simp only [commitStore, fUpd, hDesiredEq]
          rw [hUnitsEq]
          have hBadLe : badDesiredCount d (updateUnitByName act.object.name fUpd s.units) ≤
              badDesiredCount d s.units := by
            unfold badDesiredCount
            refine filter_length_le_of_imp (List.range d.spec.replicas) _ _ (fun j hj => ?_)
            unfold unitMatchesDesired at hj ⊢
            rw [findUnit_updateUnitByName act.object.name fUpd (fun _ => rfl) (unitName d.name j)] at hj
            cases hjn : (act.object.name == unitName d.name j)
            · simp only [hjn, Bool.false_eq_true, ite_false] at hj; exact hj
            · simp only [hjn, ite_true] at hj
              rw [← beq_iff_eq.mp hjn, hf] at hj ⊢
              simp only [Option.map, fUpd] at hj
              cases hOwn : (cur.spec.owner == [qualifiedWorkload, d.name])
              · simp [hOwn]
              · cases hMat : unitOwnedSpecMatches (desiredUnitSpecOf d) cur.spec
                · simp [hMat]
                · exfalso
                  have hMat' := pruneUnitOwnedSpec_preserves_matches (desiredUnitSpecOf d) cur.spec hMat
                  have hOwn' : (pruneUnitOwnedSpec cur.spec (desiredUnitSpecOf d)).owner = cur.spec.owner := rfl
                  simp only [hOwn', hOwn, hMat', Bool.and_self, Bool.not_true] at hj
                  cases hj
          have hRetLe : retiredDesiredCount d (updateUnitByName act.object.name fUpd s.units) ≤
              retiredDesiredCount d s.units := by
            unfold retiredDesiredCount
            refine filter_length_le_of_imp (List.range d.spec.replicas) _ _ (fun j hj => ?_)
            unfold unitHasRetiredDesired at hj ⊢
            rw [findUnit_updateUnitByName act.object.name fUpd (fun _ => rfl) (unitName d.name j)] at hj
            cases hjn : (act.object.name == unitName d.name j)
            · simp only [hjn, Bool.false_eq_true, ite_false] at hj; exact hj
            · simp only [hjn, ite_true] at hj
              rw [← beq_iff_eq.mp hjn, hf] at hj
              simp only [Option.map, fUpd, hasRetiredUnitOwnedFields_pruneUnitOwnedSpec, Bool.and_false] at hj
              cases hj
          have hSurLe : surplusCount d (updateUnitByName act.object.name fUpd s.units) ≤
              surplusCount d s.units := by
            unfold surplusCount
            refine updateUnitByName_filter_le act.object.name fUpd (isSurplusUnit d) s.units ?_
            intro u _ huNm hSurF
            exfalso
            simp only [isSurplusUnit, fUpd, huNm, huInDes, Bool.not_true, Bool.and_false] at hSurF
            cases hSurF
          unfold workloadSpecRank; omega
  · obtain ⟨_, _, _, hNotInDes⟩ := hBody
    cases hf : findUnit s.units act.object.name with
    | none => simp only [hf] at hApp; cases hApp
    | some cur =>
      simp only [hf] at hApp
      split at hApp
      · cases hApp
      · cases hApp
        have hNeDesired : ∀ j, j ∈ List.range d.spec.replicas → (act.object.name == unitName d.name j) = false := by
          intro j hj
          cases heq : (act.object.name == unitName d.name j)
          · rfl
          · have h1 : unitName d.name j = act.object.name := (beq_iff_eq.mp heq).symm
            have h2 : act.object.name ∈ (List.range wl.spec.replicas).map (unitName wl.name) := by
              rw [hWlName, hWlSpec, ← h1]
              exact List.mem_map.mpr ⟨j, hj, rfl⟩
            have h3 : ((List.range wl.spec.replicas).map (unitName wl.name)).any (fun n => n == act.object.name) = true :=
              List.any_eq_true.mpr ⟨act.object.name, h2, beq_self_eq_true _⟩
            rw [h3] at hNotInDes; cases hNotInDes
        have hBadEq : badDesiredCount d (removeUnitByName act.object.name s.units) =
            badDesiredCount d s.units := by
          unfold badDesiredCount
          apply filter_length_eq_of_eq
          intro j hj
          simp only [unitMatchesDesired, findUnit_removeUnitByName act.object.name (unitName d.name j),
            hNeDesired j hj, Bool.false_eq_true, ite_false]
        have hRetEq : retiredDesiredCount d (removeUnitByName act.object.name s.units) =
            retiredDesiredCount d s.units := by
          unfold retiredDesiredCount
          apply filter_length_eq_of_eq
          intro j hj
          simp only [unitHasRetiredDesired, findUnit_removeUnitByName act.object.name (unitName d.name j),
            hNeDesired j hj, Bool.false_eq_true, ite_false]
        have hSurLe : surplusCount d (removeUnitByName act.object.name s.units) ≤
            surplusCount d s.units :=
          removeUnitByName_filter_le act.object.name (isSurplusUnit d) s.units
        unfold workloadSpecRank
        dsimp only [commitStore]
        rw [hBadEq, hRetEq]
        omega
  · cases hst : act.workloadStatus with
    | none => simp only [hst] at hApp; cases hApp
    | some st =>
      simp only [hst] at hApp
      split at hApp
      · cases hApp
      · cases hApp
        exact Nat.le_refl _

theorem applyWorkloadAction_specRank_lt {cfg : ClusterConfig} {d : DesiredWorkload}
    {s s' : ClusterState} {wl : WorkloadItem} {act : Action}
    (hWf : CoreStoreWF cfg s)
    (hHist : HistoryWellFormed cfg s)
    (hRSI : RevStableInterval s)
    (hDName : d.name = cfg.workloadName)
    (hWlName : wl.name = d.name) (hWlSpec : wl.spec = d.spec)
    (hAct : WlActionWellFormed cfg s wl act)
    (hSpecOp : act.kind ≠ .updateStatus)
    (hApp : applyWorkloadAction s act = some s') :
    workloadSpecRank d s'.units < workloadSpecRank d s.units := by
  have hDesiredEq : desiredUnitSpec wl = desiredUnitSpecOf d := by
    unfold desiredUnitSpec desiredUnitSpecOf; rw [hWlName, hWlSpec]
  have hDsOwnNe : (desiredUnitSpecOf d).owner.isEmpty = false := rfl
  obtain ⟨_, hBody⟩ := hAct
  unfold applyWorkloadAction at hApp
  cases hk : act.kind <;> simp only [hk] at hBody hApp
  · obtain ⟨_, _, ⟨i, hiLt, hiNm⟩, hus, _, hRevOr⟩ := hBody
    rw [hus] at hApp
    have hiRange : i ∈ List.range d.spec.replicas := List.mem_range.mpr (by rw [← hWlSpec]; exact hiLt)
    have hNmEq : act.object.name = unitName d.name i := by rw [hiNm, hWlName]
    have huInDes : (desiredUnitNames d).any (fun n => n == act.object.name) = true :=
      List.any_eq_true.mpr ⟨unitName d.name i, List.mem_map.mpr ⟨i, hiRange, rfl⟩, by rw [hNmEq]; exact beq_self_eq_true _⟩
    dsimp only at hApp
    split at hApp
    · cases hf : findUnit s.units act.object.name with
      | some _ => simp only [hf] at hApp; cases hApp
      | none =>
        simp only [hf] at hApp; cases hApp
        let newU : UnitItem := {
          name := act.object.name, generation := 1, revision := s.rev + 1,
          spec := unitSpecFromTemplate [qualifiedWorkload, d.name] d.spec.template d.spec.refs none,
          status := { phase := .pending, conditions := [] }, hasStatus := false
        }
        have hUnitsEq : (commitStore s s.workload (s.units ++ [{
            name := act.object.name, generation := 1, revision := s.rev + 1,
            spec := { desiredUnitSpec wl with placement := none },
            status := { phase := .pending, conditions := [] }, hasStatus := false
          }]) s.nodes (some .workload) (some act.toRequest)).units = s.units ++ [newU] := by
          simp only [commitStore, newU, hDesiredEq, desiredUnitSpecOf, unitSpecFromTemplate]
        rw [hUnitsEq]
        have hBadLt : badDesiredCount d (s.units ++ [newU]) < badDesiredCount d s.units := by
          unfold badDesiredCount
          refine filter_length_lt_of_imp (List.range d.spec.replicas) _ _ ?_ i hiRange ?_ ?_
          · intro j hj
            unfold unitMatchesDesired at hj ⊢
            rw [findUnit_append_none (uNew := newU) (unitName d.name j) hf] at hj
            cases hjn : (newU.name == unitName d.name j)
            · simp only [hjn, Bool.false_eq_true, ite_false] at hj; exact hj
            · simp only [hjn, ite_true, newU, unitOwnedSpecMatches_desired] at hj
              simp only [unitSpecFromTemplate, beq_self_eq_true, Bool.true_and, Bool.not_true] at hj
              cases hj
          · simp only [unitMatchesDesired, ← hNmEq, hf, Bool.not_false]
          · unfold unitMatchesDesired
            rw [← hNmEq, findUnit_append_none (uNew := newU) act.object.name hf]
            simp only [newU, beq_self_eq_true, ite_true, unitOwnedSpecMatches_desired]
            simp only [unitSpecFromTemplate, beq_self_eq_true, Bool.true_and, Bool.not_true]
        have hRetLe : retiredDesiredCount d (s.units ++ [newU]) ≤ retiredDesiredCount d s.units := by
          unfold retiredDesiredCount
          refine filter_length_le_of_imp (List.range d.spec.replicas) _ _ (fun j hj => ?_)
          unfold unitHasRetiredDesired at hj ⊢
          rw [findUnit_append_none (uNew := newU) (unitName d.name j) hf] at hj
          cases hjn : (newU.name == unitName d.name j)
          · simp only [hjn, Bool.false_eq_true, ite_false] at hj; exact hj
          · simp only [hjn, ite_true, newU, unitOwnedSpecMatches_desired] at hj
            simp only [unitSpecFromTemplate, beq_self_eq_true, Bool.true_and, Bool.not_true, Bool.false_and] at hj
            cases hj
        have hSurEq : surplusCount d (s.units ++ [newU]) = surplusCount d s.units := by
          unfold surplusCount
          exact filter_length_append_false s.units newU (isSurplusUnit d)
            (by simp only [isSurplusUnit, newU, huInDes, Bool.not_true, Bool.and_false])
        unfold workloadSpecRank; omega
    · rename_i hNe0B
      have hNe0 : act.expectedRev ≠ 0 := fun h0 => hNe0B (by simp [h0])
      rcases hRevOr with h0 | ⟨r, uSnap, hLo, hHi, hSnapFind, hSnapRev, hSnapMis, hSnapNotRet⟩
      · exact False.elim (hNe0 h0)
      · cases hf : findUnit s.units act.object.name with
        | none => simp only [hf] at hApp; cases hApp
        | some cur =>
          simp only [hf] at hApp
          cases hRevNe : (cur.revision != act.expectedRev)
          · simp only [hRevNe, Bool.false_eq_true, ite_false] at hApp; cases hApp
            have hRevEq : uSnap.revision = cur.revision := by
              have hCurEq : cur.revision = act.expectedRev := by
                unfold bne at hRevNe
                cases hb : (cur.revision == act.expectedRev)
                · simp only [hb, Bool.not_false] at hRevNe; cases hRevNe
                · exact beq_iff_eq.mp hb
              exact hSnapRev.trans hCurEq.symm
            have hEqLive : uSnap = cur :=
              revStableInterval_unit_eq_live hHist hRSI hLo hHi hSnapFind hf hRevEq
            have hCurMis : unitOwnedSpecMatches (desiredUnitSpecOf d) cur.spec = false := by
              rw [← hEqLive, ← hDesiredEq]; exact hSnapMis
            have hCurNotRet : hasRetiredUnitOwnedFields (desiredUnitSpecOf d) cur.spec = false := by
              rw [← hEqLive, ← hDesiredEq]; exact hSnapNotRet
            let fUpd : UnitItem → UnitItem := fun u => {
              u with
              generation := u.generation + 1
              revision := s.rev + 1
              spec := applyUnitOwnedSpec u.spec (desiredUnitSpecOf d)
            }
            have hUnitsEq : (commitStore s s.workload (updateUnitByName act.object.name (fun u => {
                u with
                generation := u.generation + 1
                revision := s.rev + 1
                spec := applyUnitOwnedSpec u.spec (desiredUnitSpec wl)
              }) s.units) s.nodes (some .workload) (some act.toRequest)).units =
                updateUnitByName act.object.name fUpd s.units := by
              simp only [commitStore, fUpd, hDesiredEq]
            rw [hUnitsEq]
            have hBadLt : badDesiredCount d (updateUnitByName act.object.name fUpd s.units) <
                badDesiredCount d s.units := by
              unfold badDesiredCount
              refine filter_length_lt_of_imp (List.range d.spec.replicas) _ _ ?_ i hiRange ?_ ?_
              · intro j hj
                unfold unitMatchesDesired at hj ⊢
                rw [findUnit_updateUnitByName act.object.name fUpd (fun _ => rfl) (unitName d.name j)] at hj
                cases hjn : (act.object.name == unitName d.name j)
                · simp only [hjn, Bool.false_eq_true, ite_false] at hj; exact hj
                · simp only [hjn, ite_true] at hj
                  rw [← beq_iff_eq.mp hjn, hf] at hj ⊢
                  simp only [Option.map, fUpd] at hj
                  cases hOwn : (cur.spec.owner == [qualifiedWorkload, d.name])
                  · simp [hOwn]
                  · cases hMat : unitOwnedSpecMatches (desiredUnitSpecOf d) cur.spec
                    · simp [hMat]
                    · exfalso
                      have hMat' := applyUnitOwnedSpec_preserves_matches (desiredUnitSpecOf d) cur.spec hDsOwnNe hMat
                      have hOwn' : (applyUnitOwnedSpec cur.spec (desiredUnitSpecOf d)).owner = [qualifiedWorkload, d.name] := rfl
                      simp only [hOwn', beq_self_eq_true, hMat', Bool.and_self, Bool.not_true] at hj
                      cases hj
              · simp only [unitMatchesDesired, ← hNmEq, hf, hCurMis, Bool.and_false, Bool.not_false]
              · unfold unitMatchesDesired
                rw [← hNmEq, findUnit_updateUnitByName act.object.name fUpd (fun _ => rfl) act.object.name]
                have hMat' := applyUnitOwnedSpec_matches_of_not_retired (desiredUnitSpecOf d) cur.spec hDsOwnNe hCurNotRet
                have hOwn' : (applyUnitOwnedSpec cur.spec (desiredUnitSpecOf d)).owner = [qualifiedWorkload, d.name] := rfl
                simp only [beq_self_eq_true, ite_true, hf, Option.map, fUpd, hOwn', hMat',
                  Bool.and_self, Bool.not_true]
            have hRetLe : retiredDesiredCount d (updateUnitByName act.object.name fUpd s.units) ≤
                retiredDesiredCount d s.units := by
              unfold retiredDesiredCount
              refine filter_length_le_of_imp (List.range d.spec.replicas) _ _ (fun j hj => ?_)
              unfold unitHasRetiredDesired at hj ⊢
              rw [findUnit_updateUnitByName act.object.name fUpd (fun _ => rfl) (unitName d.name j)] at hj
              cases hjn : (act.object.name == unitName d.name j)
              · simp only [hjn, Bool.false_eq_true, ite_false] at hj; exact hj
              · simp only [hjn, ite_true] at hj
                rw [← beq_iff_eq.mp hjn, hf] at hj ⊢
                simp only [Option.map, fUpd, Bool.and_eq_true, hasRetiredUnitOwnedFields_applyUnitOwnedSpec] at hj
                have hRetCur : hasRetiredUnitOwnedFields (desiredUnitSpecOf d) cur.spec = true := hj.2
                have hMisCur : unitOwnedSpecMatches (desiredUnitSpecOf d) cur.spec = false := by
                  cases hM : unitOwnedSpecMatches (desiredUnitSpecOf d) cur.spec
                  · rfl
                  · have hNo := unitOwnedSpecMatches_not_hasRetired (desiredUnitSpecOf d) cur.spec hM
                    rw [hNo] at hRetCur; cases hRetCur
                simp only [hMisCur, Bool.and_false, Bool.not_false, hRetCur, Bool.and_self]
            have hSurLe : surplusCount d (updateUnitByName act.object.name fUpd s.units) ≤
                surplusCount d s.units := by
              unfold surplusCount
              refine updateUnitByName_filter_le act.object.name fUpd (isSurplusUnit d) s.units ?_
              intro u _ huNm hSurF
              exfalso
              simp only [isSurplusUnit, fUpd, huNm, huInDes, Bool.not_true, Bool.and_false] at hSurF
              cases hSurF
            unfold workloadSpecRank; omega
          · simp only [hRevNe, ite_true] at hApp; cases hApp
  · obtain ⟨_, _, ⟨i, hiLt, hiNm⟩, hus, _, _, r, uSnap, hLo, hHi, hSnapFind, hSnapRev, hSnapMis, hSnapRet⟩ := hBody
    rw [hus] at hApp
    have hiRange : i ∈ List.range d.spec.replicas := List.mem_range.mpr (by rw [← hWlSpec]; exact hiLt)
    have hNmEq : act.object.name = unitName d.name i := by rw [hiNm, hWlName]
    have huInDes : (desiredUnitNames d).any (fun n => n == act.object.name) = true :=
      List.any_eq_true.mpr ⟨unitName d.name i, List.mem_map.mpr ⟨i, hiRange, rfl⟩, by rw [hNmEq]; exact beq_self_eq_true _⟩
    dsimp only at hApp
    split at hApp
    · cases hApp
    · cases hf : findUnit s.units act.object.name with
      | none => simp only [hf] at hApp; cases hApp
      | some cur =>
        simp only [hf] at hApp
        cases hRevNe : (cur.revision != act.expectedRev)
        · simp only [hRevNe, Bool.false_eq_true, ite_false] at hApp; cases hApp
          have hRevEq : uSnap.revision = cur.revision := by
            have hCurEq : cur.revision = act.expectedRev := by
              unfold bne at hRevNe
              cases hb : (cur.revision == act.expectedRev)
              · simp only [hb, Bool.not_false] at hRevNe; cases hRevNe
              · exact beq_iff_eq.mp hb
            exact hSnapRev.trans hCurEq.symm
          have hEqLive : uSnap = cur :=
            revStableInterval_unit_eq_live hHist hRSI hLo hHi hSnapFind hf hRevEq
          have hCurMis : unitOwnedSpecMatches (desiredUnitSpecOf d) cur.spec = false := by
            rw [← hEqLive, ← hDesiredEq]; exact hSnapMis
          have hCurRet : hasRetiredUnitOwnedFields (desiredUnitSpecOf d) cur.spec = true := by
            rw [← hEqLive, ← hDesiredEq]; exact hSnapRet
          let fUpd : UnitItem → UnitItem := fun u => {
            u with
            generation := u.generation + 1
            revision := s.rev + 1
            spec := pruneUnitOwnedSpec u.spec (desiredUnitSpecOf d)
          }
          have hUnitsEq : (commitStore s s.workload (updateUnitByName act.object.name (fun u => {
              u with
              generation := u.generation + 1
              revision := s.rev + 1
              spec := pruneUnitOwnedSpec u.spec (desiredUnitSpec wl)
            }) s.units) s.nodes (some .workload) (some act.toRequest)).units =
              updateUnitByName act.object.name fUpd s.units := by
            simp only [commitStore, fUpd, hDesiredEq]
          rw [hUnitsEq]
          have hBadLe : badDesiredCount d (updateUnitByName act.object.name fUpd s.units) ≤
              badDesiredCount d s.units := by
            unfold badDesiredCount
            refine filter_length_le_of_imp (List.range d.spec.replicas) _ _ (fun j hj => ?_)
            unfold unitMatchesDesired at hj ⊢
            rw [findUnit_updateUnitByName act.object.name fUpd (fun _ => rfl) (unitName d.name j)] at hj
            cases hjn : (act.object.name == unitName d.name j)
            · simp only [hjn, Bool.false_eq_true, ite_false] at hj; exact hj
            · simp only [hjn, ite_true] at hj
              rw [← beq_iff_eq.mp hjn, hf] at hj ⊢
              simp only [Option.map, fUpd] at hj
              cases hOwn : (cur.spec.owner == [qualifiedWorkload, d.name])
              · simp [hOwn]
              · cases hMat : unitOwnedSpecMatches (desiredUnitSpecOf d) cur.spec
                · simp [hMat]
                · exfalso
                  have hMat' := pruneUnitOwnedSpec_preserves_matches (desiredUnitSpecOf d) cur.spec hMat
                  have hOwn' : (pruneUnitOwnedSpec cur.spec (desiredUnitSpecOf d)).owner = cur.spec.owner := rfl
                  simp only [hOwn', hOwn, hMat', Bool.and_self, Bool.not_true] at hj
                  cases hj
          have hRetLt : retiredDesiredCount d (updateUnitByName act.object.name fUpd s.units) <
              retiredDesiredCount d s.units := by
            unfold retiredDesiredCount
            refine filter_length_lt_of_imp (List.range d.spec.replicas) _ _ ?_ i hiRange ?_ ?_
            · intro j hj
              unfold unitHasRetiredDesired at hj ⊢
              rw [findUnit_updateUnitByName act.object.name fUpd (fun _ => rfl) (unitName d.name j)] at hj
              cases hjn : (act.object.name == unitName d.name j)
              · simp only [hjn, Bool.false_eq_true, ite_false] at hj; exact hj
              · simp only [hjn, ite_true] at hj
                rw [← beq_iff_eq.mp hjn, hf] at hj
                simp only [Option.map, fUpd, hasRetiredUnitOwnedFields_pruneUnitOwnedSpec, Bool.and_false] at hj
                cases hj
            · simp only [unitHasRetiredDesired, ← hNmEq, hf, hCurMis, hCurRet,
                Bool.and_false, Bool.not_false, Bool.and_self]
            · unfold unitHasRetiredDesired
              rw [← hNmEq, findUnit_updateUnitByName act.object.name fUpd (fun _ => rfl) act.object.name]
              simp only [beq_self_eq_true, ite_true, hf, Option.map, fUpd,
                hasRetiredUnitOwnedFields_pruneUnitOwnedSpec, Bool.and_false]
          have hSurLe : surplusCount d (updateUnitByName act.object.name fUpd s.units) ≤
              surplusCount d s.units := by
            unfold surplusCount
            refine updateUnitByName_filter_le act.object.name fUpd (isSurplusUnit d) s.units ?_
            intro u _ huNm hSurF
            exfalso
            simp only [isSurplusUnit, fUpd, huNm, huInDes, Bool.not_true, Bool.and_false] at hSurF
            cases hSurF
          unfold workloadSpecRank; omega
        · simp only [hRevNe, ite_true] at hApp; cases hApp
  · obtain ⟨_, _, _, hNotInDes⟩ := hBody
    cases hf : findUnit s.units act.object.name with
    | none => simp only [hf] at hApp; cases hApp
    | some cur =>
      simp only [hf] at hApp
      split at hApp
      · cases hApp
      · cases hApp
        obtain ⟨hCurMem, hCurNm⟩ := findUnit_mem hf
        have hCurOwn : cur.spec.owner = [qualifiedWorkload, d.name] := by
          rw [hDName]
          exact (hWf.2.2.2.2.2.2 cur hCurMem).2.2.1
        have hNeDesired : ∀ j, j ∈ List.range d.spec.replicas → (act.object.name == unitName d.name j) = false := by
          intro j hj
          cases heq : (act.object.name == unitName d.name j)
          · rfl
          · have h1 : unitName d.name j = act.object.name := (beq_iff_eq.mp heq).symm
            have h2 : act.object.name ∈ (List.range wl.spec.replicas).map (unitName wl.name) := by
              rw [hWlName, hWlSpec, ← h1]
              exact List.mem_map.mpr ⟨j, hj, rfl⟩
            have h3 : ((List.range wl.spec.replicas).map (unitName wl.name)).any (fun n => n == act.object.name) = true :=
              List.any_eq_true.mpr ⟨act.object.name, h2, beq_self_eq_true _⟩
            rw [h3] at hNotInDes; cases hNotInDes
        have hBadEq : badDesiredCount d (removeUnitByName act.object.name s.units) =
            badDesiredCount d s.units := by
          unfold badDesiredCount
          apply filter_length_eq_of_eq
          intro j hj
          simp only [unitMatchesDesired, findUnit_removeUnitByName act.object.name (unitName d.name j),
            hNeDesired j hj, Bool.false_eq_true, ite_false]
        have hRetEq : retiredDesiredCount d (removeUnitByName act.object.name s.units) =
            retiredDesiredCount d s.units := by
          unfold retiredDesiredCount
          apply filter_length_eq_of_eq
          intro j hj
          simp only [unitHasRetiredDesired, findUnit_removeUnitByName act.object.name (unitName d.name j),
            hNeDesired j hj, Bool.false_eq_true, ite_false]
        have hCurSur : isSurplusUnit d cur = true := by
          unfold isSurplusUnit desiredUnitNames
          rw [hCurOwn, hCurNm, ← hWlName, ← hWlSpec]
          simp only [beq_self_eq_true, hNotInDes, Bool.not_false, Bool.and_true]
        have hSurLt : surplusCount d (removeUnitByName act.object.name s.units) <
            surplusCount d s.units :=
          removeUnitByName_filter_lt act.object.name (isSurplusUnit d) hCurMem hCurNm hCurSur
        unfold workloadSpecRank
        dsimp only [commitStore]
        rw [hBadEq, hRetEq]
        omega
  · exact False.elim (hSpecOp hk)

def unitPlacementEvictDevices (nodes : List NodeCandidate) (u : UnitItem) : Bool :=
  match u.spec.placement with
  | some p => shouldEvictPlacement p.node nodes && !p.devices.isEmpty
  | none => false

def placementSpecMeasure (nodes : List NodeCandidate) (units : List UnitItem) : Nat :=
  placementSpecRank nodes units + (units.filter (unitPlacementEvictDevices nodes)).length

theorem placementSpecMeasure_eq_zero_iff (nodes : List NodeCandidate) (units : List UnitItem) :
    placementSpecMeasure nodes units = 0 ↔ placementSpecRank nodes units = 0 := by
  unfold placementSpecMeasure placementSpecRank
  constructor
  · intro h; omega
  · intro h
    have hBad0 : (units.filter (unitPlacementSpecBad nodes)).length = 0 := by omega
    have hEv0 : (units.filter (unitPlacementEvictDevices nodes)).length = 0 := by
      rw [filter_length_zero_iff]
      intro u hu
      have hNotBad := (filter_length_zero_iff _ _).mp hBad0 u hu
      unfold unitPlacementEvictDevices
      cases hPl : u.spec.placement with
      | none => rfl
      | some p =>
        unfold unitPlacementSpecBad at hNotBad
        simp only [hPl] at hNotBad
        cases hEv : shouldEvictPlacement p.node nodes
        · simp only [hEv, Bool.false_and]
        · simp only [hEv, ite_true] at hNotBad; cases hNotBad
    omega

private theorem unitPlacementSpecBad_cleaned {ns : List NodeCandidate} {u : UnitItem}
    {cur : Placement} {newRev : Nat}
    (hEv : shouldEvictPlacement cur.node ns = false)
    (hNotD2 : (!u.spec.devices.isEmpty && !deviceAllocationCurrent u.spec cur) = false) :
    unitPlacementSpecBad ns
      { u with
        revision := newRev
        spec := { u.spec with placement := some {
          node := cur.node
          epoch := cur.epoch
          devices := keptDeviceAllocs u.spec cur
          forTopology := if u.spec.deviceTopology.isEmpty then [] else cur.forTopology
        } } } = false := by
  let cleaned : Placement := {
    node := cur.node
    epoch := cur.epoch
    devices := keptDeviceAllocs u.spec cur
    forTopology := if u.spec.deviceTopology.isEmpty then [] else cur.forTopology
  }
  have hOrphan : hasOrphanDeviceAlloc u.spec cleaned = false := by
    unfold hasOrphanDeviceAlloc
    cases hAny : (dedupLast cleaned.devices).any (fun (k, _) => !hasDeviceRequestKey k u.spec.devices)
    · rfl
    · obtain ⟨⟨k, v⟩, hMem, hNotKey⟩ := List.any_eq_true.mp hAny
      have hMemC : (k, v) ∈ cleaned.devices := mem_dedupLast_mem hMem
      have hKey : hasDeviceRequestKey k u.spec.devices = true :=
        (List.mem_filter.mp hMemC).2
      simp only [hKey, Bool.not_true] at hNotKey
      cases hNotKey
  have hStale : hasStalePlacementTopology u.spec cleaned = false := by
    unfold hasStalePlacementTopology
    cases hTopo : u.spec.deviceTopology.isEmpty
    · rfl
    · dsimp only [cleaned]
      rw [hTopo]
      rfl
  have hD2 : (!u.spec.devices.isEmpty && !deviceAllocationCurrent u.spec cleaned) = false := by
    cases hDev : (!u.spec.devices.isEmpty)
    · rfl
    · simp only [hDev, Bool.true_and, Bool.not_eq_false'] at hNotD2 ⊢
      unfold deviceAllocationCurrent at hNotD2 ⊢
      obtain ⟨hTopoEq, hAllCur⟩ := Bool.and_eq_true _ _ |>.mp hNotD2
      rw [Bool.and_eq_true]
      constructor
      · cases hTopo : u.spec.deviceTopology.isEmpty
        · simp only [cleaned, hTopo, Bool.false_eq_true, ite_false]
          exact hTopoEq
        · have hEmpty : u.spec.deviceTopology = [] := List.isEmpty_iff.mp hTopo
          dsimp only [cleaned]
          rw [hTopo, hEmpty]
          rfl
      · rw [List.all_eq_true] at hAllCur ⊢
        intro pv hMem
        have hCurPV := hAllCur pv hMem
        rcases pv with ⟨p, v⟩
        cases hP : p with
        | nil => rfl
        | cons k rest =>
          simp only [hP] at hCurPV ⊢
          have hHasKey : hasDeviceRequestKey k u.spec.devices = true := by
            unfold hasDeviceRequestKey
            exact List.any_eq_true.mpr ⟨(k :: rest, v), by rw [← hP]; exact hMem, beq_self_eq_true k⟩
          have hAssocEq : assocLast k cleaned.devices = assocLast k cur.devices := by
            dsimp only [cleaned, keptDeviceAllocs]
            rw [assocLast_filter_key k (fun x => hasDeviceRequestKey x.1 u.spec.devices)
              (fun k' => hasDeviceRequestKey k' u.spec.devices) (fun _ _ => rfl)]
            simp only [hHasKey, ite_true]
            exact assocLast_dedupLast k cur.devices
          unfold deviceAllocMatchesRequest at hCurPV ⊢
          simp only [hAssocEq, cleaned]
          exact hCurPV
  unfold unitPlacementSpecBad
  dsimp only
  change (if shouldEvictPlacement cleaned.node ns = true then true
    else if (!u.spec.devices.isEmpty && !deviceAllocationCurrent u.spec cleaned) = true then true
    else hasOrphanDeviceAlloc u.spec cleaned || hasStalePlacementTopology u.spec cleaned) = false
  have hEvC : shouldEvictPlacement cleaned.node ns = false := hEv
  simp only [hEvC, hD2, hOrphan, hStale, Bool.false_eq_true, ite_false, Bool.or_self]

theorem reconcilePlacement_action_cases {tenant : String} {u : UnitItem}
    {ns : List NodeCandidate} {acts : List Action} {act : Action}
    (hRec : reconcilePlacement { tenant := tenant, unit := u, nodes := ns } = .ok acts)
    (hMem : act ∈ acts) :
    act.tenant = tenant ∧
    act.object = { group := groupWork, kind := kindUnit, name := u.name } ∧
    act.expectedRev = u.revision ∧
    ((act.kind = .apply ∧ unitPlacementSpecBad ns u = true ∧
        ∃ target p, selectPlacementNode ns = some target ∧ act.placement = some p ∧
          p.node = target ∧ p.devices = [] ∧ p.forTopology = [] ∧
          (!u.spec.devices.isEmpty) = false) ∨
     (act.kind = .prune ∧ unitPlacementSpecBad ns u = true ∧
        ((act.placement = none ∧
            (selectPlacementNode ns = none ∨
             (!u.spec.devices.isEmpty) = true ∨
             unitPlacementEvictDevices ns u = true)) ∨
         (∃ cur, u.spec.placement = some cur ∧
            shouldEvictPlacement cur.node ns = false ∧
            (!u.spec.devices.isEmpty && !deviceAllocationCurrent u.spec cur) = false ∧
            act.placement = some {
              node := cur.node
              epoch := cur.epoch
              devices := keptDeviceAllocs u.spec cur
              forTopology := if u.spec.deviceTopology.isEmpty then [] else cur.forTopology
            }))) ∨
     (act.kind = .patchStatus ∧
        act.statusOps = plStatusOps u (plPlan tenant u ns).2.1 (plPlan tenant u ns).2.2 ∧
        act.statusOps.isEmpty = false)) := by
  unfold reconcilePlacement at hRec
  dsimp only at hRec
  cases hLab : isLabel tenant
  · simp only [hLab, Bool.not_false, ite_true] at hRec; cases hRec
  · simp only [hLab, Bool.not_true, Bool.false_eq_true, ite_false] at hRec
    cases hSub : isSubdomain u.name
    · simp only [hSub, Bool.not_false, ite_true] at hRec; cases hRec
    · simp only [hSub, Bool.not_true, Bool.false_eq_true, ite_false] at hRec
      cases hRec
      simp only [List.mem_append] at hMem
      rcases hMem with hSpec | hStat
      · unfold plPlan at hSpec
        cases hPl : u.spec.placement with
        | none =>
          simp only [hPl] at hSpec
          cases hDev : (!u.spec.devices.isEmpty) with
          | true => simp only [hDev, ite_true] at hSpec; cases hSpec
          | false =>
            simp only [hDev, Bool.false_eq_true, ite_false] at hSpec
            cases hSel : selectPlacementNode ns with
            | none => simp only [hSel] at hSpec; cases hSpec
            | some target =>
              simp only [hSel, List.mem_singleton] at hSpec
              subst hSpec
              refine ⟨rfl, rfl, rfl, Or.inl ⟨rfl, ?_, target, { node := target, epoch := 1 },
                rfl, rfl, rfl, rfl, rfl, rfl⟩⟩
              simp only [unitPlacementSpecBad, hPl, hDev, Bool.false_eq_true, ite_false, hSel, Option.isSome]
        | some cur =>
          simp only [hPl] at hSpec
          cases hEv : shouldEvictPlacement cur.node ns with
          | false =>
            simp only [hEv, Bool.false_eq_true, ite_false] at hSpec
            cases hD2 : (!u.spec.devices.isEmpty && !deviceAllocationCurrent u.spec cur) with
            | true =>
              simp only [hD2, ite_true, List.mem_singleton] at hSpec
              subst hSpec
              have hDev : (!u.spec.devices.isEmpty) = true := ((Bool.and_eq_true _ _).mp hD2).1
              refine ⟨rfl, rfl, rfl, Or.inr (Or.inl ⟨rfl, ?_, Or.inl ⟨rfl, Or.inr (Or.inl hDev)⟩⟩)⟩
              simp only [unitPlacementSpecBad, hPl, hEv, hD2, Bool.false_eq_true, ite_false, ite_true]
            | false =>
              simp only [hD2, Bool.false_eq_true, ite_false] at hSpec
              cases hD3 : (hasOrphanDeviceAlloc u.spec cur || hasStalePlacementTopology u.spec cur) with
              | true =>
                simp only [hD3, ite_true, List.mem_singleton] at hSpec
                subst hSpec
                refine ⟨rfl, rfl, rfl, Or.inr (Or.inl ⟨rfl, ?_, Or.inr ⟨cur, rfl, hEv, hD2, rfl⟩⟩)⟩
                simp only [unitPlacementSpecBad, hPl, hEv, hD2, hD3, Bool.false_eq_true, ite_false]
              | false =>
                simp only [hD3, Bool.false_eq_true, ite_false] at hSpec
                cases hSpec
          | true =>
            simp only [hEv, ite_true] at hSpec
            cases hDev : (!u.spec.devices.isEmpty) with
            | true =>
              simp only [hDev, ite_true, List.mem_singleton] at hSpec
              subst hSpec
              refine ⟨rfl, rfl, rfl, Or.inr (Or.inl ⟨rfl, ?_, Or.inl ⟨rfl, Or.inr (Or.inl rfl)⟩⟩)⟩
              simp only [unitPlacementSpecBad, hPl, hEv, ite_true]
            | false =>
              simp only [hDev, Bool.false_eq_true, ite_false] at hSpec
              cases hCurDev : (!cur.devices.isEmpty) with
              | true =>
                simp only [hCurDev, ite_true, List.mem_singleton] at hSpec
                subst hSpec
                have hEvDev : unitPlacementEvictDevices ns u = true := by
                  simp only [unitPlacementEvictDevices, hPl, hEv, hCurDev, Bool.and_self]
                refine ⟨rfl, rfl, rfl, Or.inr (Or.inl ⟨rfl, ?_, Or.inl ⟨rfl, Or.inr (Or.inr hEvDev)⟩⟩)⟩
                simp only [unitPlacementSpecBad, hPl, hEv, ite_true]
              | false =>
                simp only [hCurDev, Bool.false_eq_true, ite_false] at hSpec
                cases hSel : selectPlacementNode ns with
                | none =>
                  simp only [hSel, List.mem_singleton] at hSpec
                  subst hSpec
                  refine ⟨rfl, rfl, rfl, Or.inr (Or.inl ⟨rfl, ?_, Or.inl ⟨rfl, Or.inl rfl⟩⟩)⟩
                  simp only [unitPlacementSpecBad, hPl, hEv, ite_true]
                | some nextNode =>
                  simp only [hSel, List.mem_singleton] at hSpec
                  subst hSpec
                  refine ⟨rfl, rfl, rfl, Or.inl ⟨rfl, ?_, nextNode, { node := nextNode, epoch := cur.epoch + 1 },
                    rfl, rfl, rfl, rfl, rfl, rfl⟩⟩
                  simp only [unitPlacementSpecBad, hPl, hEv, ite_true]
      · cases hEmpty : (plStatusOps u (plPlan tenant u ns).2.1 (plPlan tenant u ns).2.2).isEmpty
        · simp only [hEmpty, Bool.false_eq_true, ite_false, List.mem_singleton] at hStat
          subst hStat
          exact ⟨rfl, rfl, rfl, Or.inr (Or.inr ⟨rfl, rfl, hEmpty⟩)⟩
        · simp only [hEmpty, ite_true] at hStat; cases hStat

theorem applyPlacementAction_specMeasure_lt {cfg : ClusterConfig} {ns : List NodeCandidate}
    {s s' : ClusterState} {baseUnit : UnitItem} {act : Action}
    (hWf : CoreStoreWF cfg s)
    (hHist : HistoryWellFormed cfg s)
    (hRSI : RevStableInterval s)
    (hNdNs : nodesNoDup ns)
    (hAct : PlActionWellFormed cfg s baseUnit ns act)
    (hSpecOp : act.kind ≠ .patchStatus)
    (hApp : applyPlacementAction s act = some s') :
    placementSpecMeasure ns s'.units < placementSpecMeasure ns s.units := by
  obtain ⟨rU, acts, hLo, hHi, hSnapFind, hRec, hMem⟩ := hAct
  obtain ⟨_, hObj, hExpRev, hCases⟩ := reconcilePlacement_action_cases hRec hMem
  have hNm : act.object.name = baseUnit.name := by rw [hObj]
  unfold applyPlacementAction at hApp
  cases hf : findUnit s.units act.object.name with
  | none => simp only [hf] at hApp; cases hApp
  | some cur =>
    simp only [hf] at hApp
    cases hRevNe : (cur.revision != act.expectedRev)
    · simp only [hRevNe, Bool.false_eq_true, ite_false] at hApp
      have hRevEq : baseUnit.revision = cur.revision := by
        have hCurEq : cur.revision = act.expectedRev := by
          unfold bne at hRevNe
          cases hb : (cur.revision == act.expectedRev)
          · simp only [hb, Bool.not_false] at hRevNe; cases hRevNe
          · exact beq_iff_eq.mp hb
        exact hExpRev.symm.trans hCurEq.symm
      have hfBase : findUnit s.units baseUnit.name = some cur := by rw [← hNm]; exact hf
      have hBaseEq : baseUnit = cur :=
        revStableInterval_unit_eq_live hHist hRSI hLo hHi hSnapFind hfBase hRevEq
      obtain ⟨hCurMem, hCurNm⟩ := findUnit_mem hf
      have hnd : unitsNoDup s.units := hWf.2.2.2.2.2.1
      rcases hCases with
          ⟨hk, hBadBase, target, p, hSel, hPl, hNode, hPDev, hPTopo, hUDev⟩ |
          ⟨hk, hBadBase, hPruneBody⟩ |
          ⟨hk, _, _⟩
      · simp only [hk, hPl] at hApp; cases hApp
        have hBadCur : unitPlacementSpecBad ns cur = true := by rw [← hBaseEq]; exact hBadBase
        have hUDevCur : (!cur.spec.devices.isEmpty) = false := by rw [← hBaseEq]; exact hUDev
        have hNotEv : shouldEvictPlacement p.node ns = false := by
          rw [hNode]; exact selectPlacementNode_not_evict hNdNs hSel
        let fUpd : UnitItem → UnitItem := fun u => {
          u with
          revision := s.rev + 1
          spec := { u.spec with placement := some p }
        }
        have hSpecGood : unitPlacementSpecBad ns (fUpd cur) = false := by
          unfold unitPlacementSpecBad
          dsimp only [fUpd]
          simp only [hNotEv, Bool.false_eq_true, ite_false, hUDevCur, Bool.false_and]
          unfold hasOrphanDeviceAlloc hasStalePlacementTopology
          simp only [hPDev, hPTopo, dedupLast, List.any_nil, List.isEmpty, Bool.not_true,
            Bool.and_false, Bool.or_self]
        have hLtSpec : ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementSpecBad ns)).length <
            (s.units.filter (unitPlacementSpecBad ns)).length :=
          updateUnitByName_filter_lt act.object.name fUpd (unitPlacementSpecBad ns) hnd hCurMem hCurNm hBadCur hSpecGood
        have hLeEv : ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementEvictDevices ns)).length ≤
            (s.units.filter (unitPlacementEvictDevices ns)).length :=
          updateUnitByName_filter_le act.object.name fUpd (unitPlacementEvictDevices ns) s.units (fun u _ _ h => by
            simp only [unitPlacementEvictDevices, fUpd, hNotEv, Bool.false_and] at h; cases h)
        unfold placementSpecMeasure placementSpecRank
        dsimp only [commitStore]
        change 2 * ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementSpecBad ns)).length +
            ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementEvictDevices ns)).length <
          2 * (s.units.filter (unitPlacementSpecBad ns)).length +
            (s.units.filter (unitPlacementEvictDevices ns)).length
        omega
      · simp only [hk] at hApp; cases hApp
        have hBadCur : unitPlacementSpecBad ns cur = true := by rw [← hBaseEq]; exact hBadBase
        let fUpd : UnitItem → UnitItem := fun u => {
          u with
          revision := s.rev + 1
          spec := { u.spec with placement := act.placement }
        }
        rcases hPruneBody with ⟨hActPlNone, hReason⟩ | ⟨cur0, hPlCur0, hEv0, hNotD2, hActPlClean⟩
        · have hLeEv : ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementEvictDevices ns)).length ≤
              (s.units.filter (unitPlacementEvictDevices ns)).length :=
            updateUnitByName_filter_le act.object.name fUpd (unitPlacementEvictDevices ns) s.units (fun u _ _ h => by
              simp only [unitPlacementEvictDevices, fUpd, hActPlNone] at h; cases h)
          rcases hReason with hSel | hDev | hEvDev
          · have hPrunedGood : unitPlacementSpecBad ns (fUpd cur) = false := by
              simp only [unitPlacementSpecBad, fUpd, hActPlNone, hSel, Option.isSome]
              cases (!cur.spec.devices.isEmpty) <;> rfl
            have hLtSpec := updateUnitByName_filter_lt act.object.name fUpd (unitPlacementSpecBad ns)
              hnd hCurMem hCurNm hBadCur hPrunedGood
            unfold placementSpecMeasure placementSpecRank
            dsimp only [commitStore]
            change 2 * ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementSpecBad ns)).length +
                ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementEvictDevices ns)).length <
              2 * (s.units.filter (unitPlacementSpecBad ns)).length +
                (s.units.filter (unitPlacementEvictDevices ns)).length
            omega
          · rw [hBaseEq] at hDev
            have hPrunedGood : unitPlacementSpecBad ns (fUpd cur) = false := by
              simp only [unitPlacementSpecBad, fUpd, hActPlNone, hDev, ite_true]
            have hLtSpec := updateUnitByName_filter_lt act.object.name fUpd (unitPlacementSpecBad ns)
              hnd hCurMem hCurNm hBadCur hPrunedGood
            unfold placementSpecMeasure placementSpecRank
            dsimp only [commitStore]
            change 2 * ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementSpecBad ns)).length +
                ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementEvictDevices ns)).length <
              2 * (s.units.filter (unitPlacementSpecBad ns)).length +
                (s.units.filter (unitPlacementEvictDevices ns)).length
            omega
          · rw [hBaseEq] at hEvDev
            have hLeSpec : ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementSpecBad ns)).length ≤
                (s.units.filter (unitPlacementSpecBad ns)).length :=
              updateUnitByName_filter_le act.object.name fUpd (unitPlacementSpecBad ns) s.units (fun u hu huNm _ => by
                have hFu : findUnit s.units act.object.name = some u := by
                  rw [← huNm]; exact findUnit_of_mem_nodup hnd hu
                rw [hf] at hFu; cases hFu
                exact hBadCur)
            have hLtEv : ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementEvictDevices ns)).length <
                (s.units.filter (unitPlacementEvictDevices ns)).length :=
              updateUnitByName_filter_lt act.object.name fUpd (unitPlacementEvictDevices ns)
                hnd hCurMem hCurNm hEvDev (by simp only [unitPlacementEvictDevices, fUpd, hActPlNone])
            unfold placementSpecMeasure placementSpecRank
            dsimp only [commitStore]
            change 2 * ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementSpecBad ns)).length +
                ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementEvictDevices ns)).length <
              2 * (s.units.filter (unitPlacementSpecBad ns)).length +
                (s.units.filter (unitPlacementEvictDevices ns)).length
            omega
        · rw [hBaseEq] at hPlCur0 hNotD2 hActPlClean
          have hPrunedGood : unitPlacementSpecBad ns (fUpd cur) = false := by
            dsimp only [fUpd]
            rw [hActPlClean]
            exact unitPlacementSpecBad_cleaned hEv0 hNotD2
          have hLtSpec := updateUnitByName_filter_lt act.object.name fUpd (unitPlacementSpecBad ns)
            hnd hCurMem hCurNm hBadCur hPrunedGood
          have hLeEv : ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementEvictDevices ns)).length ≤
              (s.units.filter (unitPlacementEvictDevices ns)).length :=
            updateUnitByName_filter_le act.object.name fUpd (unitPlacementEvictDevices ns) s.units (fun u _ _ h => by
              simp only [unitPlacementEvictDevices, fUpd, hActPlClean, hEv0, Bool.false_and] at h; cases h)
          unfold placementSpecMeasure placementSpecRank
          dsimp only [commitStore]
          change 2 * ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementSpecBad ns)).length +
              ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementEvictDevices ns)).length <
            2 * (s.units.filter (unitPlacementSpecBad ns)).length +
              (s.units.filter (unitPlacementEvictDevices ns)).length
          omega
      · exact False.elim (hSpecOp hk)
    · simp only [hRevNe, ite_true] at hApp; cases hApp

theorem applyPlacementAction_specMeasure_le {cfg : ClusterConfig} {ns : List NodeCandidate}
    {s s' : ClusterState} {baseUnit : UnitItem} {act : Action}
    (hWf : CoreStoreWF cfg s)
    (hHist : HistoryWellFormed cfg s)
    (hRSI : RevStableInterval s)
    (hNdNs : nodesNoDup ns)
    (hAct : PlActionWellFormed cfg s baseUnit ns act)
    (hApp : applyPlacementAction s act = some s') :
    placementSpecMeasure ns s'.units ≤ placementSpecMeasure ns s.units := by
  by_cases hKind : act.kind = .patchStatus
  · unfold applyPlacementAction at hApp
    cases hf : findUnit s.units act.object.name with
    | none => simp only [hf] at hApp; cases hApp
    | some cur =>
      simp only [hf] at hApp
      split at hApp
      · cases hApp
      · simp only [hKind] at hApp; cases hApp
        unfold placementSpecMeasure placementSpecRank
        dsimp only [commitStore]
        let fUpd : UnitItem → UnitItem := fun u => {
          u with
          revision := s.rev + 1
          status := { phase := u.status.phase, conditions := applyCondOps u.status.conditions act.statusOps }
          hasStatus := true
        }
        have hEq1 := updateUnitByName_filter_eq act.object.name fUpd (unitPlacementSpecBad ns) s.units (fun _ _ _ => rfl)
        have hEq2 := updateUnitByName_filter_eq act.object.name fUpd (unitPlacementEvictDevices ns) s.units (fun _ _ _ => rfl)
        change 2 * ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementSpecBad ns)).length +
            ((updateUnitByName act.object.name fUpd s.units).filter (unitPlacementEvictDevices ns)).length ≤
          2 * (s.units.filter (unitPlacementSpecBad ns)).length +
            (s.units.filter (unitPlacementEvictDevices ns)).length
        omega
  · exact Nat.le_of_lt (applyPlacementAction_specMeasure_lt hWf hHist hRSI hNdNs hAct hKind hApp)

theorem applyPlacementAction_statusRank_lt {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate}
    {s s' : ClusterState} {baseUnit : UnitItem} {act : Action}
    (hWf : CoreStoreWF cfg s)
    (hHist : HistoryWellFormed cfg s)
    (hRSI : RevStableInterval s)
    (hAct : PlActionWellFormed cfg s baseUnit ns act)
    (hKind : act.kind = .patchStatus)
    (hApp : applyPlacementAction s act = some s') :
    workloadSpecRank d s'.units = workloadSpecRank d s.units ∧
    placementSpecMeasure ns s'.units = placementSpecMeasure ns s.units ∧
    placementStatusRank ns s'.units < placementStatusRank ns s.units := by
  have hWlEq : workloadSpecRank d s'.units = workloadSpecRank d s.units :=
    unitsWorkloadSame_workloadSpecRank d (applyPlacementAction_preserves_workload hApp).2.2
  obtain ⟨rU, acts, hLo, hHi, hSnapFind, hRec, hMem⟩ := hAct
  obtain ⟨_, hObj, hExpRev, hCases⟩ := reconcilePlacement_action_cases hRec hMem
  have hNm : act.object.name = baseUnit.name := by rw [hObj]
  rcases hCases with ⟨hk, _, _⟩ | ⟨hk, _, _⟩ | ⟨_, hOpsEq, hOpsNonEmpty⟩
  · rw [hKind] at hk; cases hk
  · rw [hKind] at hk; cases hk
  · unfold applyPlacementAction at hApp
    cases hf : findUnit s.units act.object.name with
    | none => simp only [hf] at hApp; cases hApp
    | some cur =>
      simp only [hf] at hApp
      cases hRevNe : (cur.revision != act.expectedRev)
      · simp only [hRevNe, Bool.false_eq_true, ite_false, hKind] at hApp
        cases hApp
        have hRevEq : baseUnit.revision = cur.revision := by
          have hCurEq : cur.revision = act.expectedRev := by
            unfold bne at hRevNe
            cases hb : (cur.revision == act.expectedRev)
            · simp only [hb, Bool.not_false] at hRevNe; cases hRevNe
            · exact beq_iff_eq.mp hb
          exact hExpRev.symm.trans hCurEq.symm
        have hfBase : findUnit s.units baseUnit.name = some cur := by rw [← hNm]; exact hf
        have hBaseEq : baseUnit = cur :=
          revStableInterval_unit_eq_live hHist hRSI hLo hHi hSnapFind hfBase hRevEq
        obtain ⟨hCurMem, hCurNm⟩ := findUnit_mem hf
        have hnd : unitsNoDup s.units := hWf.2.2.2.2.2.1
        let fUpd : UnitItem → UnitItem := fun u => {
          u with
          revision := s.rev + 1
          status := { phase := u.status.phase, conditions := applyCondOps u.status.conditions act.statusOps }
          hasStatus := true
        }
        have hSpecEq : placementSpecMeasure ns (updateUnitByName act.object.name fUpd s.units) =
            placementSpecMeasure ns s.units := by
          unfold placementSpecMeasure placementSpecRank
          have hE1 := updateUnitByName_filter_eq act.object.name fUpd (unitPlacementSpecBad ns) s.units
            (fun _ _ _ => rfl)
          have hE2 := updateUnitByName_filter_eq act.object.name fUpd (unitPlacementEvictDevices ns) s.units
            (fun _ _ _ => rfl)
          rw [hE1, hE2]
        have hTenEq := plPlan_statusOps_independent_tenant cfg.tenant "" cur ns
        have hPlan1 : (plPlan "" cur ns).2.1 = (plPlan cfg.tenant cur ns).2.1 :=
          congrArg Prod.fst hTenEq.symm
        have hPlan2 : (plPlan "" cur ns).2.2 = (plPlan cfg.tenant cur ns).2.2 :=
          congrArg Prod.snd hTenEq.symm
        have hOpsCur : act.statusOps = plStatusOps cur (plPlan "" cur ns).2.1 (plPlan "" cur ns).2.2 := by
          rw [hOpsEq, hBaseEq, hPlan1, hPlan2]
        have hBadCur : unitPlacementStatusBad ns cur = true := by
          unfold unitPlacementStatusBad
          dsimp only
          rw [← hOpsCur, hOpsNonEmpty]
          rfl
        have hGoodAfter : unitPlacementStatusBad ns (fUpd cur) = false := by
          unfold unitPlacementStatusBad
          dsimp only
          have hPlanSame : (plPlan "" (fUpd cur) ns).2 = (plPlan "" cur ns).2 := by
            unfold plPlan
            dsimp only [fUpd]
            cases cur.spec.placement with
            | none =>
              cases (!cur.spec.devices.isEmpty)
              · cases selectPlacementNode ns <;> rfl
              · rfl
            | some c =>
              dsimp only
              cases shouldEvictPlacement c.node ns
              · cases (!cur.spec.devices.isEmpty && !deviceAllocationCurrent cur.spec c)
                · cases (hasOrphanDeviceAlloc cur.spec c || hasStalePlacementTopology cur.spec c) <;> rfl
                · rfl
              · cases (!cur.spec.devices.isEmpty)
                · cases (!c.devices.isEmpty)
                  · cases selectPlacementNode ns <;> rfl
                  · rfl
                · rfl
          rw [show (plPlan "" (fUpd cur) ns).2.1 = (plPlan "" cur ns).2.1 from congrArg Prod.fst hPlanSame,
              show (plPlan "" (fUpd cur) ns).2.2 = (plPlan "" cur ns).2.2 from congrArg Prod.snd hPlanSame]
          have hAfter := plStatusOps_after_applyCondOps cur.status.conditions
            (plPlan "" cur ns).2.1 (plPlan "" cur ns).2.2
          have hOpsEqAux : plStatusOps cur (plPlan "" cur ns).2.1 (plPlan "" cur ns).2.2 =
              plStatusOps
                { name := "", generation := 0, revision := 0,
                  spec := unitSpecFromTemplate [] defaultTemplate [] none,
                  status := { phase := .pending, conditions := cur.status.conditions }, hasStatus := true }
                (plPlan "" cur ns).2.1 (plPlan "" cur ns).2.2 := rfl
          have hCondsEq : (fUpd cur).status.conditions =
              applyCondOps cur.status.conditions (plStatusOps cur (plPlan "" cur ns).2.1 (plPlan "" cur ns).2.2) := by
            dsimp only [fUpd]; rw [hOpsCur]
          have hS : conditionMatches (fUpd cur).status.conditions "Scheduled" (plPlan "" cur ns).2.1 = true := by
            rw [hCondsEq, hOpsEqAux]; exact hAfter.1
          have hE : match (plPlan "" cur ns).2.2 with
              | none => True
              | some w => conditionMatches (fUpd cur).status.conditions "Evicted" w = true := by
            rw [hCondsEq, hOpsEqAux]; exact hAfter.2
          unfold plStatusOps
          simp only [hS, Bool.not_true, Bool.false_eq_true, ite_false, List.nil_append]
          cases hwe : (plPlan "" cur ns).2.2 with
          | none => rfl
          | some w =>
            dsimp only
            rw [hwe] at hE
            dsimp only at hE
            simp only [hE, Bool.not_true, Bool.false_eq_true, ite_false, List.isEmpty]
        have hStatLt : placementStatusRank ns (updateUnitByName act.object.name fUpd s.units) <
            placementStatusRank ns s.units :=
          updateUnitByName_filter_lt act.object.name fUpd (unitPlacementStatusBad ns) hnd
            hCurMem hCurNm hBadCur hGoodAfter
        exact ⟨hWlEq, hSpecEq, hStatLt⟩
      · simp only [hRevNe, ite_true] at hApp; cases hApp

theorem applyPlacementAction_lex3_lt {cfg : ClusterConfig} {d : DesiredWorkload}
    {ns : List NodeCandidate}
    {s s' : ClusterState} {baseUnit : UnitItem} {act : Action}
    (hWf : CoreStoreWF cfg s)
    (hHist : HistoryWellFormed cfg s)
    (hRSI : RevStableInterval s)
    (hNdNs : nodesNoDup ns)
    (hAct : PlActionWellFormed cfg s baseUnit ns act)
    (hApp : applyPlacementAction s act = some s') :
    lex3Lt
      (workloadSpecRank d s'.units) (placementSpecMeasure ns s'.units) (placementStatusRank ns s'.units)
      (workloadSpecRank d s.units) (placementSpecMeasure ns s.units) (placementStatusRank ns s.units) := by
  by_cases hPat : act.kind = .patchStatus
  · obtain ⟨hW, hPs, hPt⟩ := applyPlacementAction_statusRank_lt hWf hHist hRSI hAct hPat hApp
    exact Or.inr (Or.inr ⟨hW, hPs, hPt⟩)
  · have hW : workloadSpecRank d s'.units = workloadSpecRank d s.units :=
      unitsWorkloadSame_workloadSpecRank d (applyPlacementAction_preserves_workload hApp).2.2
    have hPs := applyPlacementAction_specMeasure_lt hWf hHist hRSI hNdNs hAct hPat hApp
    exact Or.inr (Or.inl ⟨hW, hPs⟩)

/-! ### Section 7: Step Monotonicity, Cache Catch-Up, Restart, and Tail-Drain Lemmas -/

/-! #### 7.1 Monotonicity and Frame Helpers for `Next`, `OpenWorkloadNext`, `OpenPlacementNext` -/

theorem commonStep_rev_le {cfg : ClusterConfig} {s s' : ClusterState}
    (h : commonStep cfg s s') : s.rev ≤ s'.rev := by
  rcases h with rfl | hFault
  · exact Nat.le_refl _
  · cases hFault <;> dsimp only [commitStore, setCacheRev] <;> try exact Nat.le_refl _
    · cases ‹CacheSlot› <;> exact Nat.le_refl _
    · omega

theorem wlOwnStep_rev_le {cfg : ClusterConfig} {s s' : ClusterState}
    (h : wlOwnStep cfg s s') : s.rev ≤ s'.rev := by
  rcases h with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, rfl⟩ |
      (⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩) | ⟨_, _, act, _, _, _, hBody⟩ |
      ⟨_, _, ⟨_, rfl⟩ | ⟨_, act, _, _, _, _, _, rfl | ⟨sApp, hApp, rfl⟩⟩⟩
  · exact Nat.le_refl _
  · exact Nat.le_refl _
  · exact Nat.le_refl _
  · exact Nat.le_refl _
  · exact Nat.le_refl _
  · exact Nat.le_refl _
  · cases hApp : applyWorkloadAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      have hr := (applyWorkloadAction_props hApp).1; show s.rev ≤ sApp.rev; omega
    | none =>
      simp only [hApp] at hBody
      split at hBody <;> (subst hBody; exact Nat.le_refl _)
  · exact Nat.le_refl _
  · exact Nat.le_refl _
  · have hr := (applyWorkloadAction_props hApp).1; show s.rev ≤ sApp.rev; omega

theorem plOwnStep_rev_le {cfg : ClusterConfig} {s s' : ClusterState}
    (h : plOwnStep cfg s s') : s.rev ≤ s'.rev := by
  rcases h with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩ |
      (⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩) | ⟨_, _, _, act, _, _, _, hBody⟩ |
      ⟨_, _, ⟨_, rfl⟩ | ⟨_, _, act, _, _, _, _, _, rfl | ⟨sApp, hApp, rfl⟩⟩⟩
  · exact Nat.le_refl _
  · exact Nat.le_refl _
  · exact Nat.le_refl _
  · exact Nat.le_refl _
  · exact Nat.le_refl _
  · exact Nat.le_refl _
  · cases hApp : applyPlacementAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      have hr := (applyPlacementAction_props hApp).1; show s.rev ≤ sApp.rev; omega
    | none =>
      simp only [hApp] at hBody
      split at hBody <;> (subst hBody; exact Nat.le_refl _)
  · exact Nat.le_refl _
  · exact Nat.le_refl _
  · have hr := (applyPlacementAction_props hApp).1; show s.rev ≤ sApp.rev; omega

theorem next_rev_le {cfg : ClusterConfig} {s s' : ClusterState}
    (h : Next cfg s s') : s.rev ≤ s'.rev := by
  rcases h with hC | hW | hP
  · exact commonStep_rev_le hC
  · exact wlOwnStep_rev_le hW
  · exact plOwnStep_rev_le hP

theorem openWorkloadNext_rev_le {cfg : ClusterConfig} {s s' : ClusterState}
    (h : OpenWorkloadNext cfg s s') : s.rev ≤ s'.rev := by
  rcases h with hC | hW | hPeer
  · exact commonStep_rev_le hC
  · exact wlOwnStep_rev_le hW
  · exact hPeer.1.2.2.1

theorem openPlacementNext_rev_le {cfg : ClusterConfig} {s s' : ClusterState}
    (h : OpenPlacementNext cfg s s') : s.rev ≤ s'.rev := by
  rcases h with hC | hP | hPeer
  · exact commonStep_rev_le hC
  · exact plOwnStep_rev_le hP
  · exact hPeer.1.2.2.1

theorem commonStep_post_quiescence_eq {cfg : ClusterConfig} {s s' : ClusterState}
    (hF : s.faultsStopped = true) (h : commonStep cfg s s') : s' = s := by
  rcases h with rfl | hFault
  · rfl
  · cases hFault <;> simp_all

theorem wlOwnStep_preserves_flags {cfg : ClusterConfig} {s s' : ClusterState}
    (h : wlOwnStep cfg s s') :
    s'.faultsStopped = s.faultsStopped ∧
    s'.plCrashed = s.plCrashed ∧
    s'.plPc = s.plPc ∧
    s'.plCacheUnitsRev = s.plCacheUnitsRev ∧
    s'.plCacheNodesRev = s.plCacheNodesRev ∧
    s'.envBudget = s.envBudget ∧
    (s.wlCrashed = false → s'.wlCrashed = false) ∧
    s.wlCacheWlRev ≤ s'.wlCacheWlRev ∧
    s.wlCacheUnitsRev ≤ s'.wlCacheUnitsRev := by
  rcases h with ⟨_, _, rfl⟩ | ⟨_, r', hLt, _, rfl⟩ | ⟨_, r', hLt, _, rfl⟩ | ⟨_, _, _, rfl⟩ |
      (⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩) | ⟨_, _, act, _, _, _, hBody⟩ |
      ⟨_, _, ⟨_, rfl⟩ | ⟨_, act, _, _, _, _, _, rfl | ⟨sApp, hApp, rfl⟩⟩⟩
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, fun _ => rfl, Nat.le_refl _, Nat.le_refl _⟩
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_of_lt hLt, Nat.le_refl _⟩
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_refl _, Nat.le_of_lt hLt⟩
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_refl _, Nat.le_refl _⟩
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_refl _, Nat.le_refl _⟩
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_refl _, Nat.le_refl _⟩
  · cases hApp : applyWorkloadAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      obtain ⟨_, _, _, _, hFS, hWlC, hPlC, hCW, hCU, hPU, hPN, _, hPlP, hBud, _, _⟩ :=
        applyWorkloadAction_props hApp
      exact ⟨hFS, hPlC, hPlP, hPU, hPN, hBud,
        fun hc => by show sApp.wlCrashed = false; rw [hWlC]; exact hc,
        by show s.wlCacheWlRev ≤ sApp.wlCacheWlRev; rw [hCW]; exact Nat.le_refl _,
        by show s.wlCacheUnitsRev ≤ sApp.wlCacheUnitsRev; rw [hCU]; exact Nat.le_refl _⟩
    | none =>
      simp only [hApp] at hBody
      split at hBody <;>
        (subst hBody; exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_refl _, Nat.le_refl _⟩)
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_refl _, Nat.le_refl _⟩
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_refl _, Nat.le_refl _⟩
  · obtain ⟨_, _, _, _, hFS, hWlC, hPlC, hCW, hCU, hPU, hPN, _, hPlP, hBud, _, _⟩ :=
      applyWorkloadAction_props hApp
    exact ⟨hFS, hPlC, hPlP, hPU, hPN, hBud,
      fun hc => by show sApp.wlCrashed = false; rw [hWlC]; exact hc,
      by show s.wlCacheWlRev ≤ sApp.wlCacheWlRev; rw [hCW]; exact Nat.le_refl _,
      by show s.wlCacheUnitsRev ≤ sApp.wlCacheUnitsRev; rw [hCU]; exact Nat.le_refl _⟩

theorem plOwnStep_preserves_flags {cfg : ClusterConfig} {s s' : ClusterState}
    (h : plOwnStep cfg s s') :
    s'.faultsStopped = s.faultsStopped ∧
    s'.wlCrashed = s.wlCrashed ∧
    s'.wlPc = s.wlPc ∧
    s'.wlCacheWlRev = s.wlCacheWlRev ∧
    s'.wlCacheUnitsRev = s.wlCacheUnitsRev ∧
    s'.envBudget = s.envBudget ∧
    (s.plCrashed = false → s'.plCrashed = false) ∧
    s.plCacheUnitsRev ≤ s'.plCacheUnitsRev ∧
    s.plCacheNodesRev ≤ s'.plCacheNodesRev := by
  rcases h with ⟨_, _, rfl⟩ | ⟨_, r', hLt, _, rfl⟩ | ⟨_, r', hLt, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩ |
      (⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩) | ⟨_, _, _, act, _, _, _, hBody⟩ |
      ⟨_, _, ⟨_, rfl⟩ | ⟨_, _, act, _, _, _, _, _, rfl | ⟨sApp, hApp, rfl⟩⟩⟩
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, fun _ => rfl, Nat.le_refl _, Nat.le_refl _⟩
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_of_lt hLt, Nat.le_refl _⟩
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_refl _, Nat.le_of_lt hLt⟩
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_refl _, Nat.le_refl _⟩
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_refl _, Nat.le_refl _⟩
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_refl _, Nat.le_refl _⟩
  · cases hApp : applyPlacementAction s act with
    | some sApp =>
      simp only [hApp] at hBody; subst hBody
      obtain ⟨_, _, _, _, _, hFS, hWlC, hPlC, hCW, hCU, hPU, hPN, hWlP, _, hBud, _, _⟩ :=
        applyPlacementAction_props hApp
      exact ⟨hFS, hWlC, hWlP, hCW, hCU, hBud,
        fun hc => by show sApp.plCrashed = false; rw [hPlC]; exact hc,
        by show s.plCacheUnitsRev ≤ sApp.plCacheUnitsRev; rw [hPU]; exact Nat.le_refl _,
        by show s.plCacheNodesRev ≤ sApp.plCacheNodesRev; rw [hPN]; exact Nat.le_refl _⟩
    | none =>
      simp only [hApp] at hBody
      split at hBody <;>
        (subst hBody; exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_refl _, Nat.le_refl _⟩)
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_refl _, Nat.le_refl _⟩
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, id, Nat.le_refl _, Nat.le_refl _⟩
  · obtain ⟨_, _, _, _, _, hFS, hWlC, hPlC, hCW, hCU, hPU, hPN, hWlP, _, hBud, _, _⟩ :=
      applyPlacementAction_props hApp
    exact ⟨hFS, hWlC, hWlP, hCW, hCU, hBud,
      fun hc => by show sApp.plCrashed = false; rw [hPlC]; exact hc,
      by show s.plCacheUnitsRev ≤ sApp.plCacheUnitsRev; rw [hPU]; exact Nat.le_refl _,
      by show s.plCacheNodesRev ≤ sApp.plCacheNodesRev; rw [hPN]; exact Nat.le_refl _⟩

theorem peerStoreBudgetFrame_envBudget_le {cfg : ClusterConfig} {s s' : ClusterState}
    (hFrame : peerStoreBudgetFrame cfg s s') : s'.envBudget ≤ s.envBudget := by
  have hBud := hFrame.2.2.2.2.2.2.2.1
  split at hBud <;> omega

theorem peerStoreBudgetFrame_same_budget_freezes_store {cfg : ClusterConfig} {s s' : ClusterState}
    (hFrame : peerStoreBudgetFrame cfg s s')
    (hF : s.faultsStopped = true) (hBudEq : s'.envBudget = s.envBudget) :
    s'.rev = s.rev ∧ s'.workload = s.workload ∧ s'.units = s.units ∧ s'.nodes = s.nodes := by
  have hRevLe := hFrame.2.2.1
  have hChg := hFrame.2.2.2.1
  have hBud := hFrame.2.2.2.2.2.2.2.1
  have hRevEq : s'.rev = s.rev := by
    split at hBud
    · omega
    · rename_i hNot
      by_cases hLt : s.rev < s'.rev
      · exact False.elim (hNot ⟨hF, hLt⟩)
      · omega
  have hWl : s'.workload = s.workload :=
    Classical.byContradiction fun hne => by have := hChg (Or.inl hne); omega
  have hUn : s'.units = s.units :=
    Classical.byContradiction fun hne => by have := hChg (Or.inr (Or.inl hne)); omega
  have hNd : s'.nodes = s.nodes :=
    Classical.byContradiction fun hne => by have := hChg (Or.inr (Or.inr hne)); omega
  exact ⟨hRevEq, hWl, hUn, hNd⟩

theorem openWorkloadNext_envBudget_le {cfg : ClusterConfig} {s s' : ClusterState}
    (h : OpenWorkloadNext cfg s s') : s'.envBudget ≤ s.envBudget := by
  rcases h with (rfl | hFault) | hWl | hPeer
  · exact Nat.le_refl _
  · cases hFault <;> try exact Nat.le_refl _
    · cases ‹CacheSlot› <;> exact Nat.le_refl _
  · rw [(wlOwnStep_preserves_flags hWl).2.2.2.2.2.1]; exact Nat.le_refl _
  · exact peerStoreBudgetFrame_envBudget_le hPeer.1

theorem openPlacementNext_envBudget_le {cfg : ClusterConfig} {s s' : ClusterState}
    (h : OpenPlacementNext cfg s s') : s'.envBudget ≤ s.envBudget := by
  rcases h with (rfl | hFault) | hPl | hPeer
  · exact Nat.le_refl _
  · cases hFault <;> try exact Nat.le_refl _
    · cases ‹CacheSlot› <;> exact Nat.le_refl _
  · rw [(plOwnStep_preserves_flags hPl).2.2.2.2.2.1]; exact Nat.le_refl _
  · exact peerStoreBudgetFrame_envBudget_le hPeer.1

theorem next_post_quiescence_flags {cfg : ClusterConfig} {s s' : ClusterState}
    (hF : s.faultsStopped = true) (h : Next cfg s s') :
    s'.faultsStopped = true ∧
    (s.wlCrashed = false → s'.wlCrashed = false) ∧
    (s.plCrashed = false → s'.plCrashed = false) ∧
    s.wlCacheWlRev ≤ s'.wlCacheWlRev ∧
    s.wlCacheUnitsRev ≤ s'.wlCacheUnitsRev ∧
    s.plCacheUnitsRev ≤ s'.plCacheUnitsRev ∧
    s.plCacheNodesRev ≤ s'.plCacheNodesRev := by
  rcases h with hCom | hWl | hPl
  · rw [commonStep_post_quiescence_eq hF hCom]
    exact ⟨hF, id, id, Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, Nat.le_refl _⟩
  · have hf := wlOwnStep_preserves_flags hWl
    exact ⟨by rw [hf.1]; exact hF, hf.2.2.2.2.2.2.1,
      fun hc => by rw [hf.2.1]; exact hc,
      hf.2.2.2.2.2.2.2.1, hf.2.2.2.2.2.2.2.2,
      by rw [hf.2.2.2.1]; exact Nat.le_refl _,
      by rw [hf.2.2.2.2.1]; exact Nat.le_refl _⟩
  · have hf := plOwnStep_preserves_flags hPl
    exact ⟨by rw [hf.1]; exact hF,
      fun hc => by rw [hf.2.1]; exact hc,
      hf.2.2.2.2.2.2.1,
      by rw [hf.2.2.2.1]; exact Nat.le_refl _,
      by rw [hf.2.2.2.2.1]; exact Nat.le_refl _,
      hf.2.2.2.2.2.2.2.1, hf.2.2.2.2.2.2.2.2⟩

theorem openWorkloadNext_post_quiescence_flags {cfg : ClusterConfig} {s s' : ClusterState}
    (hF : s.faultsStopped = true) (h : OpenWorkloadNext cfg s s') :
    s'.faultsStopped = true ∧
    (s.wlCrashed = false → s'.wlCrashed = false) ∧
    s.wlCacheWlRev ≤ s'.wlCacheWlRev ∧
    s.wlCacheUnitsRev ≤ s'.wlCacheUnitsRev := by
  rcases h with hCom | hWl | hPeer
  · rw [commonStep_post_quiescence_eq hF hCom]
    exact ⟨hF, id, Nat.le_refl _, Nat.le_refl _⟩
  · have hf := wlOwnStep_preserves_flags hWl
    exact ⟨by rw [hf.1]; exact hF, hf.2.2.2.2.2.2.1, hf.2.2.2.2.2.2.2.1, hf.2.2.2.2.2.2.2.2⟩
  · exact ⟨hPeer.1.2.2.2.2.2.2.2.2 hF,
      fun hc => by rw [hPeer.2.2.1]; exact hc,
      by rw [hPeer.2.2.2.2.1]; exact Nat.le_refl _,
      by rw [hPeer.2.2.2.2.2.1]; exact Nat.le_refl _⟩

theorem openPlacementNext_post_quiescence_flags {cfg : ClusterConfig} {s s' : ClusterState}
    (hF : s.faultsStopped = true) (h : OpenPlacementNext cfg s s') :
    s'.faultsStopped = true ∧
    (s.plCrashed = false → s'.plCrashed = false) ∧
    s.plCacheUnitsRev ≤ s'.plCacheUnitsRev ∧
    s.plCacheNodesRev ≤ s'.plCacheNodesRev := by
  rcases h with hCom | hPl | hPeer
  · rw [commonStep_post_quiescence_eq hF hCom]
    exact ⟨hF, id, Nat.le_refl _, Nat.le_refl _⟩
  · have hf := plOwnStep_preserves_flags hPl
    exact ⟨by rw [hf.1]; exact hF, hf.2.2.2.2.2.2.1, hf.2.2.2.2.2.2.2.1, hf.2.2.2.2.2.2.2.2⟩
  · exact ⟨hPeer.1.2.2.2.2.2.2.2.2 hF,
      fun hc => by rw [hPeer.2.2.1]; exact hc,
      by rw [hPeer.2.2.2.2.1]; exact Nat.le_refl _,
      by rw [hPeer.2.2.2.2.2.1]; exact Nat.le_refl _⟩

theorem next_post_quiescence_wlPc_cases {cfg : ClusterConfig} {s s' : ClusterState}
    (hF : s.faultsStopped = true) (h : Next cfg s s') :
    s'.wlPc = s.wlPc ∨ wlStartStep cfg s s' ∨ wlReadStep cfg s s' ∨ wlWriteStep cfg s s' := by
  rcases h with hCom | hWl | hPl
  · rw [commonStep_post_quiescence_eq hF hCom]; exact Or.inl rfl
  · rcases hWl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | hStart | hRead | hWrite | hFail
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inr (Or.inl hStart)
    · exact Or.inr (Or.inr (Or.inl hRead))
    · exact Or.inr (Or.inr (Or.inr hWrite))
    · have h1 := hFail.1; rw [hF] at h1; cases h1
  · exact Or.inl (plOwnStep_preserves_flags hPl).2.2.1

theorem openWorkloadNext_post_quiescence_wlPc_cases {cfg : ClusterConfig} {s s' : ClusterState}
    (hF : s.faultsStopped = true) (h : OpenWorkloadNext cfg s s') :
    s'.wlPc = s.wlPc ∨ wlStartStep cfg s s' ∨ wlReadStep cfg s s' ∨ wlWriteStep cfg s s' := by
  rcases h with hCom | hWl | hPeer
  · rw [commonStep_post_quiescence_eq hF hCom]; exact Or.inl rfl
  · rcases hWl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | hStart | hRead | hWrite | hFail
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inr (Or.inl hStart)
    · exact Or.inr (Or.inr (Or.inl hRead))
    · exact Or.inr (Or.inr (Or.inr hWrite))
    · have h1 := hFail.1; rw [hF] at h1; cases h1
  · exact Or.inl hPeer.2.2.2.1

theorem next_post_quiescence_plPc_cases {cfg : ClusterConfig} {s s' : ClusterState}
    (hF : s.faultsStopped = true) (h : Next cfg s s') :
    s'.plPc = s.plPc ∨ plStartStep cfg s s' ∨ plReadStep cfg s s' ∨ plWriteStep cfg s s' := by
  rcases h with hCom | hWl | hPl
  · rw [commonStep_post_quiescence_eq hF hCom]; exact Or.inl rfl
  · exact Or.inl (wlOwnStep_preserves_flags hWl).2.2.1
  · rcases hPl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | hStart | hRead | hWrite | hFail
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inr (Or.inl hStart)
    · exact Or.inr (Or.inr (Or.inl hRead))
    · exact Or.inr (Or.inr (Or.inr hWrite))
    · have h1 := hFail.1; rw [hF] at h1; cases h1

theorem openPlacementNext_post_quiescence_plPc_cases {cfg : ClusterConfig} {s s' : ClusterState}
    (hF : s.faultsStopped = true) (h : OpenPlacementNext cfg s s') :
    s'.plPc = s.plPc ∨ plStartStep cfg s s' ∨ plReadStep cfg s s' ∨ plWriteStep cfg s s' := by
  rcases h with hCom | hPl | hPeer
  · rw [commonStep_post_quiescence_eq hF hCom]; exact Or.inl rfl
  · rcases hPl with ⟨_, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | hStart | hRead | hWrite | hFail
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inl rfl
    · exact Or.inr (Or.inl hStart)
    · exact Or.inr (Or.inr (Or.inl hRead))
    · exact Or.inr (Or.inr (Or.inr hWrite))
    · have h1 := hFail.1; rw [hF] at h1; cases h1
  · exact Or.inl hPeer.2.2.2.1

/-! #### 7.2 Enabledness Lemmas for Restart, Sync, Read, and Write Steps -/

theorem wlRestartStep_enabled {cfg : ClusterConfig} {s : ClusterState}
    (hF : s.faultsStopped = true) (hC : s.wlCrashed = true) :
    enabled (wlRestartStep cfg) s :=
  ⟨{ s with wlCrashed := false, lastActor := none, lastRequest := none }, hF, hC, rfl⟩

theorem plRestartStep_enabled {cfg : ClusterConfig} {s : ClusterState}
    (hF : s.faultsStopped = true) (hC : s.plCrashed = true) :
    enabled (plRestartStep cfg) s :=
  ⟨{ s with plCrashed := false, lastActor := none, lastRequest := none }, hF, hC, rfl⟩

theorem wlSyncWlStep_enabled {cfg : ClusterConfig} {s : ClusterState}
    (hRun : s.wlCrashed = false) (hLt : s.wlCacheWlRev < s.rev) :
    enabled (wlSyncWlStep cfg) s :=
  ⟨{ s with wlCacheWlRev := s.rev, lastActor := none, lastRequest := none },
   hRun, s.rev, hLt, Nat.le_refl _, rfl⟩

theorem wlSyncUnitsStep_enabled {cfg : ClusterConfig} {s : ClusterState}
    (hRun : s.wlCrashed = false) (hLt : s.wlCacheUnitsRev < s.rev) :
    enabled (wlSyncUnitsStep cfg) s :=
  ⟨{ s with wlCacheUnitsRev := s.rev, lastActor := none, lastRequest := none },
   hRun, s.rev, hLt, Nat.le_refl _, rfl⟩

theorem plSyncUnitsStep_enabled {cfg : ClusterConfig} {s : ClusterState}
    (hRun : s.plCrashed = false) (hLt : s.plCacheUnitsRev < s.rev) :
    enabled (plSyncUnitsStep cfg) s :=
  ⟨{ s with plCacheUnitsRev := s.rev, lastActor := none, lastRequest := none },
   hRun, s.rev, hLt, Nat.le_refl _, rfl⟩

theorem plSyncNodesStep_enabled {cfg : ClusterConfig} {s : ClusterState}
    (hRun : s.plCrashed = false) (hLt : s.plCacheNodesRev < s.rev) :
    enabled (plSyncNodesStep cfg) s :=
  ⟨{ s with plCacheNodesRev := s.rev, lastActor := none, lastRequest := none },
   hRun, s.rev, hLt, Nat.le_refl _, rfl⟩

theorem wlReadStep_enabled_reading {cfg : ClusterConfig} {s : ClusterState} {wl : WorkloadItem}
    (hRun : s.wlCrashed = false) (hPc : s.wlPc = .readingUnits wl) :
    enabled (wlReadStep cfg) s :=
  ⟨_, Or.inl ⟨hRun, wl, hPc, rfl⟩⟩

theorem wlReadStep_enabled_reread {cfg : ClusterConfig} {s : ClusterState}
    {wl : WorkloadItem} {act : Action} {rest : List Action} {retries : Nat}
    (hRun : s.wlCrashed = false) (hPc : s.wlPc = .exec wl act rest retries true) :
    enabled (wlReadStep cfg) s :=
  ⟨_, Or.inr ⟨hRun, wl, act, rest, retries, hPc, rfl⟩⟩

theorem wlWriteStep_enabled {cfg : ClusterConfig} {s : ClusterState}
    {wl : WorkloadItem} {act : Action} {rest : List Action} {retries : Nat}
    (hRun : s.wlCrashed = false) (hPc : s.wlPc = .exec wl act rest retries false) :
    enabled (wlWriteStep cfg) s := by
  cases hApp : applyWorkloadAction s act with
  | some sApp =>
    exact ⟨{ sApp with wlPc := wlNextExec wl rest }, hRun, wl, act, rest, retries, hPc,
      by simp only [hApp]⟩
  | none =>
    cases hDel : (act.kind == .delete && (findUnit s.units act.object.name).isNone)
    · exact ⟨_, hRun, wl, act, rest, retries, hPc,
        by rw [hApp]; simp only [hDel, Bool.false_eq_true, ite_false]; rfl⟩
    · exact ⟨_, hRun, wl, act, rest, retries, hPc,
        by rw [hApp]; simp only [hDel, ite_true]; rfl⟩

theorem plReadStep_enabled_reading {cfg : ClusterConfig} {s : ClusterState} {u : UnitItem}
    (hRun : s.plCrashed = false) (hPc : s.plPc = .readingNodes u) :
    enabled (plReadStep cfg) s :=
  ⟨_, Or.inl ⟨hRun, u, hPc, rfl⟩⟩

theorem plReadStep_enabled_reread {cfg : ClusterConfig} {s : ClusterState}
    {baseU : UnitItem} {nodes : List NodeCandidate} {act : Action} {rest : List Action} {retries : Nat}
    (hRun : s.plCrashed = false) (hPc : s.plPc = .exec baseU nodes act rest retries true) :
    enabled (plReadStep cfg) s :=
  ⟨_, Or.inr ⟨hRun, baseU, nodes, act, rest, retries, hPc, rfl⟩⟩

theorem plWriteStep_enabled {cfg : ClusterConfig} {s : ClusterState}
    {baseU : UnitItem} {nodes : List NodeCandidate} {act : Action} {rest : List Action} {retries : Nat}
    (hRun : s.plCrashed = false) (hPc : s.plPc = .exec baseU nodes act rest retries false) :
    enabled (plWriteStep cfg) s := by
  cases hApp : applyPlacementAction s act with
  | some sApp =>
    exact ⟨_, hRun, baseU, nodes, act, rest, retries, hPc, by rw [hApp]⟩
  | none =>
    cases hPat : (act.kind == .patchStatus && (findUnit s.units act.object.name).isNone)
    · exact ⟨_, hRun, baseU, nodes, act, rest, retries, hPc,
        by rw [hApp]; simp only [hPat, Bool.false_eq_true, ite_false]; rfl⟩
    · exact ⟨_, hRun, baseU, nodes, act, rest, retries, hPc,
        by rw [hApp]; simp only [hPat, ite_true]; rfl⟩

/-! #### 7.3 S0 Restart and ADR 0053 Generic Cache Catch-Up (`◇□(p ≤ cacheRev)`) -/

theorem leadsTo_wl_restarted {cfg : ClusterConfig} {Step : ClusterState → ClusterState → Prop}
    {inv : ClusterState → Prop} {tr : Trace ClusterState}
    (hInvStable : ∀ s s', Step s s' → inv s → inv s')
    (hInvF : ∀ s, inv s → s.faultsStopped = true)
    (hRunMono : ∀ s s', Step s s' → inv s → s.wlCrashed = false → s'.wlCrashed = false)
    (hNext : always (liftAction Step) tr)
    (hWF : weakFairness (wlRestartStep cfg) tr) :
    leadsTo (liftState inv) (always (liftState (fun s => inv s ∧ s.wlCrashed = false))) tr := by
  have hReach : leadsTo (liftState inv) (liftState (fun s => inv s ∧ s.wlCrashed = false)) tr := by
    have hFromCrashed : leadsTo (liftState (fun s => inv s ∧ s.wlCrashed = true))
        (liftState (fun s => inv s ∧ s.wlCrashed = false)) tr := by
      refine wf1_rule (Next := Step) (a := wlRestartStep cfg) ?_ ?_ ?_ hNext hWF
      · intro s s' hSt ⟨hI, _⟩
        have hI' := hInvStable s s' hSt hI
        cases hc : s'.wlCrashed
        · exact Or.inr ⟨hI', rfl⟩
        · exact Or.inl ⟨hI', rfl⟩
      · intro s s' hSt hR ⟨hI, _⟩
        have hI' := hInvStable s s' hSt hI
        obtain ⟨_, _, rfl⟩ := hR
        exact ⟨hI', rfl⟩
      · intro s ⟨hI, hC⟩
        exact wlRestartStep_enabled (hInvF s hI) hC
    refine leadsTo_weaken (P := fun t => liftState (fun s => inv s ∧ s.wlCrashed = true) t ∨
        liftState (fun s => inv s ∧ s.wlCrashed = false) t) (Q := liftState (fun s => inv s ∧ s.wlCrashed = false))
      ?_ (fun _ h => h) (leadsTo_disj hFromCrashed (leadsTo_refl _ tr))
    intro t hI
    cases hc : (t 0).wlCrashed
    · exact Or.inr ⟨hI, hc⟩
    · exact Or.inl ⟨hI, hc⟩
  exact stable_leadsTo_always_state hNext
    (fun s s' hSt ⟨hI, hRun⟩ => ⟨hInvStable s s' hSt hI, hRunMono s s' hSt hI hRun⟩) hReach

theorem leadsTo_pl_restarted {cfg : ClusterConfig} {Step : ClusterState → ClusterState → Prop}
    {inv : ClusterState → Prop} {tr : Trace ClusterState}
    (hInvStable : ∀ s s', Step s s' → inv s → inv s')
    (hInvF : ∀ s, inv s → s.faultsStopped = true)
    (hRunMono : ∀ s s', Step s s' → inv s → s.plCrashed = false → s'.plCrashed = false)
    (hNext : always (liftAction Step) tr)
    (hWF : weakFairness (plRestartStep cfg) tr) :
    leadsTo (liftState inv) (always (liftState (fun s => inv s ∧ s.plCrashed = false))) tr := by
  have hReach : leadsTo (liftState inv) (liftState (fun s => inv s ∧ s.plCrashed = false)) tr := by
    have hFromCrashed : leadsTo (liftState (fun s => inv s ∧ s.plCrashed = true))
        (liftState (fun s => inv s ∧ s.plCrashed = false)) tr := by
      refine wf1_rule (Next := Step) (a := plRestartStep cfg) ?_ ?_ ?_ hNext hWF
      · intro s s' hSt ⟨hI, _⟩
        have hI' := hInvStable s s' hSt hI
        cases hc : s'.plCrashed
        · exact Or.inr ⟨hI', rfl⟩
        · exact Or.inl ⟨hI', rfl⟩
      · intro s s' hSt hR ⟨hI, _⟩
        have hI' := hInvStable s s' hSt hI
        obtain ⟨_, _, rfl⟩ := hR
        exact ⟨hI', rfl⟩
      · intro s ⟨hI, hC⟩
        exact plRestartStep_enabled (hInvF s hI) hC
    refine leadsTo_weaken (P := fun t => liftState (fun s => inv s ∧ s.plCrashed = true) t ∨
        liftState (fun s => inv s ∧ s.plCrashed = false) t) (Q := liftState (fun s => inv s ∧ s.plCrashed = false))
      ?_ (fun _ h => h) (leadsTo_disj hFromCrashed (leadsTo_refl _ tr))
    intro t hI
    cases hc : (t 0).plCrashed
    · exact Or.inr ⟨hI, hc⟩
    · exact Or.inl ⟨hI, hc⟩
  exact stable_leadsTo_always_state hNext
    (fun s s' hSt ⟨hI, hRun⟩ => ⟨hInvStable s s' hSt hI, hRunMono s s' hSt hI hRun⟩) hReach

theorem leadsTo_cache_catchup_or {S : Type} {Step syncStep : S → S → Prop}
    {inv esc : S → Prop} {getRev getCacheRev : S → Nat} {tr : Trace S} (p : Nat)
    (hInvSafe : ∀ s s', Step s s' → inv s → inv s' ∨ esc s')
    (hRevMono : ∀ s s', Step s s' → inv s → getRev s ≤ getRev s')
    (hCacheMono : ∀ s s', Step s s' → inv s → getCacheRev s ≤ getCacheRev s')
    (hSyncProg : ∀ s s', Step s s' → syncStep s s' → inv s → getCacheRev s < getCacheRev s')
    (hSyncEnab : ∀ s, inv s → getCacheRev s < getRev s → enabled syncStep s)
    (hNext : always (liftAction Step) tr)
    (hWF : weakFairness syncStep tr) :
    leadsTo
      (liftState (fun s => inv s ∧ p ≤ getRev s))
      (liftState (fun s => (inv s ∧ p ≤ getCacheRev s) ∨ esc s)) tr := by
  apply leadsTo_nat_rank (r := fun s => p - getCacheRev s)
  intro n
  cases n with
  | zero =>
    apply leadsTo_of_entails
    intro t ⟨⟨hI, _⟩, hSub0⟩
    exact Or.inl (Or.inl ⟨hI, by omega⟩)
  | succ m =>
    refine wf1_rule (Next := Step) (a := syncStep) ?_ ?_ ?_ hNext hWF
    · intro s s' hSt ⟨⟨hI, hpRev⟩, hDist⟩
      rcases hInvSafe s s' hSt hI with hI' | hEsc
      · have hRL := hRevMono s s' hSt hI
        have hCL := hCacheMono s s' hSt hI
        by_cases hEq : p - getCacheRev s' = m + 1
        · exact Or.inl ⟨⟨hI', Nat.le_trans hpRev hRL⟩, hEq⟩
        · exact Or.inr (Or.inr ⟨⟨hI', Nat.le_trans hpRev hRL⟩, by omega⟩)
      · exact Or.inr (Or.inl (Or.inr hEsc))
    · intro s s' hSt hSync ⟨⟨hI, hpRev⟩, hDist⟩
      rcases hInvSafe s s' hSt hI with hI' | hEsc
      · have hRL := hRevMono s s' hSt hI
        have hLt := hSyncProg s s' hSt hSync hI
        exact Or.inr ⟨⟨hI', Nat.le_trans hpRev hRL⟩, by omega⟩
      · exact Or.inl (Or.inr hEsc)
    · intro s ⟨⟨hI, hpRev⟩, hDist⟩
      exact hSyncEnab s hI (by omega)

theorem leadsTo_cache_catchup {S : Type} {Step syncStep : S → S → Prop}
    {inv : S → Prop} {getRev getCacheRev : S → Nat} {tr : Trace S} (p : Nat)
    (hInvStable : ∀ s s', Step s s' → inv s → inv s')
    (hRevMono : ∀ s s', Step s s' → inv s → getRev s ≤ getRev s')
    (hCacheMono : ∀ s s', Step s s' → inv s → getCacheRev s ≤ getCacheRev s')
    (hSyncProg : ∀ s s', Step s s' → syncStep s s' → inv s → getCacheRev s < getCacheRev s')
    (hSyncEnab : ∀ s, inv s → getCacheRev s < getRev s → enabled syncStep s)
    (hNext : always (liftAction Step) tr)
    (hWF : weakFairness syncStep tr) :
    leadsTo
      (liftState (fun s => inv s ∧ p ≤ getRev s))
      (always (liftState (fun s => inv s ∧ p ≤ getCacheRev s))) tr := by
  have hReach : leadsTo
      (liftState (fun s => inv s ∧ p ≤ getRev s))
      (liftState (fun s => inv s ∧ p ≤ getCacheRev s)) tr := by
    have hOr := leadsTo_cache_catchup_or (esc := fun _ => False) p
      (fun s s' hSt hI => Or.inl (hInvStable s s' hSt hI))
      hRevMono hCacheMono hSyncProg hSyncEnab hNext hWF
    exact leadsTo_weaken (fun _ h => h) (fun _ h => by rcases h with h1 | hF; exact h1; cases hF) hOr
  exact stable_leadsTo_always_state hNext
    (fun s s' hSt ⟨hI, hLe⟩ => ⟨hInvStable s s' hSt hI, Nat.le_trans hLe (hCacheMono s s' hSt hI)⟩)
    hReach

/-! #### 7.4 S1b / S2 / S3 Tail-Drain Ranks (`wlExecStepsLeft`, `plExecStepsLeft`) -/

def wlExecStepsLeft : WlPC → Nat
  | .idle => 0
  | .readingUnits _ => 0
  | .exec _ _ rest retries needReread =>
    rest.length * 12 + (maxImmediateRetries - retries) * 2 + (if needReread then 2 else 1)

def plExecStepsLeft : PlPC → Nat
  | .idle => 0
  | .readingNodes _ => 0
  | .exec _ _ _ rest retries needReread =>
    rest.length * 12 + (maxImmediateRetries - retries) * 2 + (if needReread then 2 else 1)

def isWlExec : WlPC → Prop
  | .exec _ _ _ _ _ => True
  | _ => False

def isPlExec : PlPC → Prop
  | .exec _ _ _ _ _ _ => True
  | _ => False

private theorem wlNextExec_steps_lt (wl : WorkloadItem) (rest : List Action)
    (retries : Nat) (needReread : Bool) :
    wlNextExec wl rest = .idle ∨
    (isWlExec (wlNextExec wl rest) ∧
      wlExecStepsLeft (wlNextExec wl rest) <
        rest.length * 12 + (maxImmediateRetries - retries) * 2 + (if needReread then 2 else 1)) := by
  cases rest with
  | nil => exact Or.inl rfl
  | cons a tl =>
    refine Or.inr ⟨trivial, ?_⟩
    unfold wlNextExec wlExecStepsLeft maxImmediateRetries
    simp only [List.length_cons]
    cases needReread <;> simp only [Bool.false_eq_true, ite_false, ite_true] <;> omega

private theorem plRecomputeFrom_steps_lt (tenant : String) (u : UnitItem)
    (nodes : List NodeCandidate) (l : List Action) :
    plRecomputeFrom tenant u nodes l = .idle ∨
    (isPlExec (plRecomputeFrom tenant u nodes l) ∧
      plExecStepsLeft (plRecomputeFrom tenant u nodes l) < l.length * 12 + 1) := by
  induction l with
  | nil => exact Or.inl rfl
  | cons a tl ih =>
    unfold plRecomputeFrom
    cases hRec : reconcilePlacement { tenant := tenant, unit := u, nodes := nodes } with
    | error _ => dsimp only; exact Or.inl rfl
    | ok acts =>
      dsimp only
      cases hFind : plFindActionOfKind a.kind acts with
      | some act' =>
        dsimp only
        refine Or.inr ⟨trivial, ?_⟩
        unfold plExecStepsLeft maxImmediateRetries
        simp only [List.length_cons, Bool.false_eq_true, ite_false]
        omega
      | none =>
        dsimp only
        rcases ih with hIdle | ⟨hEx, hLt⟩
        · exact Or.inl hIdle
        · refine Or.inr ⟨hEx, ?_⟩
          simp only [List.length_cons]
          omega

theorem leadsTo_wl_exec_drain_or {cfg : ClusterConfig} {Step : ClusterState → ClusterState → Prop}
    {inv esc : ClusterState → Prop} {tr : Trace ClusterState}
    (hInvSafe : ∀ s s', Step s s' → inv s → inv s' ∨ esc s')
    (hInvRun : ∀ s, inv s → s.wlCrashed = false)
    (hPcCases : ∀ s s', Step s s' → inv s →
      s'.wlPc = s.wlPc ∨ wlStartStep cfg s s' ∨ wlReadStep cfg s s' ∨ wlWriteStep cfg s s' ∨ esc s')
    (hNext : always (liftAction Step) tr)
    (hWFRead : weakFairness (wlReadStep cfg) tr)
    (hWFWrite : weakFairness (wlWriteStep cfg) tr) :
    leadsTo
      (liftState (fun s => inv s ∧ isWlExec s.wlPc))
      (liftState (fun s => (inv s ∧ s.wlPc = .idle) ∨ esc s)) tr := by
  apply leadsTo_nat_rank (r := fun s => wlExecStepsLeft s.wlPc)
  intro n
  have hFromReread : leadsTo
      (liftState (fun s => inv s ∧ ∃ wl act rest retries,
        s.wlPc = .exec wl act rest retries true ∧ wlExecStepsLeft s.wlPc = n))
      (liftState (fun s => ((inv s ∧ s.wlPc = .idle) ∨ esc s) ∨
        ((inv s ∧ isWlExec s.wlPc) ∧ wlExecStepsLeft s.wlPc < n))) tr := by
    refine wf1_rule (Next := Step) (a := wlReadStep cfg) ?_ ?_ ?_ hNext hWFRead
    · intro s s' hSt ⟨hI, wl, act, rest, retries, hPcEq, hRank⟩
      rcases hInvSafe s s' hSt hI with hI' | hEsc
      · rcases hPcCases s s' hSt hI with hEq | hStart | hRead | hWrite | hEsc
        · exact Or.inl ⟨hI', wl, act, rest, retries, by rw [hEq, hPcEq], by rw [hEq]; exact hRank⟩
        · have hId := hStart.2.1; rw [hPcEq] at hId; cases hId
        · rcases hRead with ⟨_, _, hR, _⟩ | ⟨_, wl1, act1, rest1, retries1, hR, rfl⟩
          · rw [hPcEq] at hR; cases hR
          · rw [hPcEq] at hR; cases hR
            cases hRec : wlRecomputeAction s.tenant wl act s with
            | some act' =>
              simp only [hRec] at hI'
              dsimp only
              refine Or.inr (Or.inr ⟨⟨hI', trivial⟩, ?_⟩)
              rw [← hRank, hPcEq]
              unfold wlExecStepsLeft
              simp only [Bool.false_eq_true, ite_false, ite_true]
              omega
            | none =>
              simp only [hRec] at hI'
              dsimp only
              rcases wlNextExec_steps_lt wl rest retries true with hId | ⟨hEx, hLt⟩
              · exact Or.inr (Or.inl (Or.inl ⟨hI', hId⟩))
              · exact Or.inr (Or.inr ⟨⟨hI', hEx⟩, by rw [← hRank, hPcEq]; exact hLt⟩)
        · obtain ⟨_, _, _, _, _, hW, _⟩ := hWrite
          rw [hPcEq] at hW; cases hW
        · exact Or.inr (Or.inl (Or.inr hEsc))
      · exact Or.inr (Or.inl (Or.inr hEsc))
    · intro s s' hSt hRead ⟨hI, wl, act, rest, retries, hPcEq, hRank⟩
      rcases hInvSafe s s' hSt hI with hI' | hEsc
      · rcases hRead with ⟨_, _, hR, _⟩ | ⟨_, wl1, act1, rest1, retries1, hR, rfl⟩
        · rw [hPcEq] at hR; cases hR
        · rw [hPcEq] at hR; cases hR
          cases hRec : wlRecomputeAction s.tenant wl act s with
          | some act' =>
            simp only [hRec] at hI'
            dsimp only
            refine Or.inr ⟨⟨hI', trivial⟩, ?_⟩
            rw [← hRank, hPcEq]
            unfold wlExecStepsLeft
            simp only [Bool.false_eq_true, ite_false, ite_true]
            omega
          | none =>
            simp only [hRec] at hI'
            dsimp only
            rcases wlNextExec_steps_lt wl rest retries true with hId | ⟨hEx, hLt⟩
            · exact Or.inl (Or.inl ⟨hI', hId⟩)
            · exact Or.inr ⟨⟨hI', hEx⟩, by rw [← hRank, hPcEq]; exact hLt⟩
      · exact Or.inl (Or.inr hEsc)
    · intro s ⟨hI, wl, act, rest, retries, hPcEq, _⟩
      exact wlReadStep_enabled_reread (hInvRun s hI) hPcEq
  have hFromWrite : leadsTo
      (liftState (fun s => inv s ∧ ∃ wl act rest retries,
        s.wlPc = .exec wl act rest retries false ∧ wlExecStepsLeft s.wlPc = n))
      (liftState (fun s => ((inv s ∧ s.wlPc = .idle) ∨ esc s) ∨
        ((inv s ∧ isWlExec s.wlPc) ∧ wlExecStepsLeft s.wlPc < n))) tr := by
    refine wf1_rule (Next := Step) (a := wlWriteStep cfg) ?_ ?_ ?_ hNext hWFWrite
    · intro s s' hSt ⟨hI, wl, act, rest, retries, hPcEq, hRank⟩
      rcases hInvSafe s s' hSt hI with hI' | hEsc
      · rcases hPcCases s s' hSt hI with hEq | hStart | hRead | hWrite | hEsc
        · exact Or.inl ⟨hI', wl, act, rest, retries, by rw [hEq, hPcEq], by rw [hEq]; exact hRank⟩
        · have hId := hStart.2.1; rw [hPcEq] at hId; cases hId
        · rcases hRead with ⟨_, _, hR, _⟩ | ⟨_, _, _, _, _, hR, _⟩ <;> (rw [hPcEq] at hR; cases hR)
        · obtain ⟨_, wl1, act1, rest1, retries1, hW, hBody⟩ := hWrite
          rw [hPcEq] at hW; cases hW
          cases hApp : applyWorkloadAction s act with
          | some sApp =>
            simp only [hApp] at hBody; subst hBody
            rcases wlNextExec_steps_lt wl rest retries false with hId | ⟨hEx, hLt⟩
            · exact Or.inr (Or.inl (Or.inl ⟨hI', hId⟩))
            · exact Or.inr (Or.inr ⟨⟨hI', hEx⟩, by rw [← hRank, hPcEq]; exact hLt⟩)
          | none =>
            simp only [hApp] at hBody
            split at hBody
            · subst hBody
              rcases wlNextExec_steps_lt wl rest retries false with hId | ⟨hEx, hLt⟩
              · exact Or.inr (Or.inl (Or.inl ⟨hI', hId⟩))
              · exact Or.inr (Or.inr ⟨⟨hI', hEx⟩, by rw [← hRank, hPcEq]; exact hLt⟩)
            · subst hBody
              by_cases hlt : retries < maxImmediateRetries
              · refine Or.inr (Or.inr ⟨⟨hI', ?_⟩, ?_⟩)
                · change isWlExec (if retries < maxImmediateRetries then .exec wl act rest (retries + 1) true else .idle)
                  simp only [hlt, ite_true]; trivial
                · change wlExecStepsLeft (if retries < maxImmediateRetries then .exec wl act rest (retries + 1) true else .idle) < n
                  rw [← hRank, hPcEq]
                  simp only [hlt, ite_true, wlExecStepsLeft, Bool.false_eq_true, ite_false]
                  unfold maxImmediateRetries at hlt ⊢
                  omega
              · refine Or.inr (Or.inl (Or.inl ⟨hI', ?_⟩))
                change (if retries < maxImmediateRetries then WlPC.exec wl act rest (retries + 1) true else WlPC.idle) = WlPC.idle
                simp only [hlt, ite_false]
        · exact Or.inr (Or.inl (Or.inr hEsc))
      · exact Or.inr (Or.inl (Or.inr hEsc))
    · intro s s' hSt hWrite ⟨hI, wl, act, rest, retries, hPcEq, hRank⟩
      rcases hInvSafe s s' hSt hI with hI' | hEsc
      · obtain ⟨_, wl1, act1, rest1, retries1, hW, hBody⟩ := hWrite
        rw [hPcEq] at hW; cases hW
        cases hApp : applyWorkloadAction s act with
        | some sApp =>
          simp only [hApp] at hBody; subst hBody
          rcases wlNextExec_steps_lt wl rest retries false with hId | ⟨hEx, hLt⟩
          · exact Or.inl (Or.inl ⟨hI', hId⟩)
          · exact Or.inr ⟨⟨hI', hEx⟩, by rw [← hRank, hPcEq]; exact hLt⟩
        | none =>
          simp only [hApp] at hBody
          split at hBody
          · subst hBody
            rcases wlNextExec_steps_lt wl rest retries false with hId | ⟨hEx, hLt⟩
            · exact Or.inl (Or.inl ⟨hI', hId⟩)
            · exact Or.inr ⟨⟨hI', hEx⟩, by rw [← hRank, hPcEq]; exact hLt⟩
          · subst hBody
            by_cases hlt : retries < maxImmediateRetries
            · refine Or.inr ⟨⟨hI', ?_⟩, ?_⟩
              · change isWlExec (if retries < maxImmediateRetries then .exec wl act rest (retries + 1) true else .idle)
                simp only [hlt, ite_true]; trivial
              · change wlExecStepsLeft (if retries < maxImmediateRetries then .exec wl act rest (retries + 1) true else .idle) < n
                rw [← hRank, hPcEq]
                simp only [hlt, ite_true, wlExecStepsLeft, Bool.false_eq_true, ite_false]
                unfold maxImmediateRetries at hlt ⊢
                omega
            · refine Or.inl (Or.inl ⟨hI', ?_⟩)
              change (if retries < maxImmediateRetries then WlPC.exec wl act rest (retries + 1) true else WlPC.idle) = WlPC.idle
              simp only [hlt, ite_false]
      · exact Or.inl (Or.inr hEsc)
    · intro s ⟨hI, wl, act, rest, retries, hPcEq, _⟩
      exact wlWriteStep_enabled (hInvRun s hI) hPcEq
  refine leadsTo_weaken ?_ (fun _ h => h) (leadsTo_disj hFromReread hFromWrite)
  intro t ⟨⟨hI, hEx⟩, hRank⟩
  cases hPc : (t 0).wlPc with
  | idle => rw [hPc] at hEx; exact False.elim hEx
  | readingUnits _ => rw [hPc] at hEx; exact False.elim hEx
  | exec wl act rest retries needReread =>
    cases needReread
    · exact Or.inr ⟨hI, wl, act, rest, retries, hPc, hRank⟩
    · exact Or.inl ⟨hI, wl, act, rest, retries, hPc, hRank⟩

theorem leadsTo_wl_drain_to_idle_or {cfg : ClusterConfig} {Step : ClusterState → ClusterState → Prop}
    {inv esc : ClusterState → Prop} {tr : Trace ClusterState}
    (hInvSafe : ∀ s s', Step s s' → inv s → inv s' ∨ esc s')
    (hInvRun : ∀ s, inv s → s.wlCrashed = false)
    (hPcCases : ∀ s s', Step s s' → inv s →
      s'.wlPc = s.wlPc ∨ wlStartStep cfg s s' ∨ wlReadStep cfg s s' ∨ wlWriteStep cfg s s' ∨ esc s')
    (hNext : always (liftAction Step) tr)
    (hWFRead : weakFairness (wlReadStep cfg) tr)
    (hWFWrite : weakFairness (wlWriteStep cfg) tr) :
    leadsTo
      (liftState inv)
      (liftState (fun s => (inv s ∧ s.wlPc = .idle) ∨ esc s)) tr := by
  have hExec := leadsTo_wl_exec_drain_or hInvSafe hInvRun hPcCases hNext hWFRead hWFWrite
  have hReadingStep : leadsTo
      (liftState (fun s => inv s ∧ ∃ wl, s.wlPc = .readingUnits wl))
      (liftState (fun s => ((inv s ∧ s.wlPc = .idle) ∨ esc s) ∨ (inv s ∧ isWlExec s.wlPc))) tr := by
    refine wf1_rule (Next := Step) (a := wlReadStep cfg) ?_ ?_ ?_ hNext hWFRead
    · intro s s' hSt ⟨hI, wl, hPcEq⟩
      rcases hInvSafe s s' hSt hI with hI' | hEsc
      · rcases hPcCases s s' hSt hI with hEq | hStart | hRead | hWrite | hEsc
        · exact Or.inl ⟨hI', wl, by rw [hEq, hPcEq]⟩
        · have hId := hStart.2.1; rw [hPcEq] at hId; cases hId
        · rcases hRead with ⟨_, wl1, hR, rfl⟩ | ⟨_, _, _, _, _, hR, _⟩
          · cases hRec : reconcileWorkload { tenant := s.tenant, workload := wl1, units := wlCacheUnits s } with
            | error _ => simp only [hRec] at hI'; dsimp only; exact Or.inr (Or.inl (Or.inl ⟨hI', rfl⟩))
            | ok acts =>
              simp only [hRec] at hI'
              dsimp only
              cases acts with
              | nil => exact Or.inr (Or.inl (Or.inl ⟨hI', rfl⟩))
              | cons a rest => exact Or.inr (Or.inr ⟨hI', trivial⟩)
          · rw [hPcEq] at hR; cases hR
        · obtain ⟨_, _, _, _, _, hW, _⟩ := hWrite; rw [hPcEq] at hW; cases hW
        · exact Or.inr (Or.inl (Or.inr hEsc))
      · exact Or.inr (Or.inl (Or.inr hEsc))
    · intro s s' hSt hRead ⟨hI, wl, hPcEq⟩
      rcases hInvSafe s s' hSt hI with hI' | hEsc
      · rcases hRead with ⟨_, wl1, hR, rfl⟩ | ⟨_, _, _, _, _, hR, _⟩
        · cases hRec : reconcileWorkload { tenant := s.tenant, workload := wl1, units := wlCacheUnits s } with
          | error _ => simp only [hRec] at hI'; dsimp only; exact Or.inl (Or.inl ⟨hI', rfl⟩)
          | ok acts =>
            simp only [hRec] at hI'
            dsimp only
            cases acts with
            | nil => exact Or.inl (Or.inl ⟨hI', rfl⟩)
            | cons a rest => exact Or.inr ⟨hI', trivial⟩
        · rw [hPcEq] at hR; cases hR
      · exact Or.inl (Or.inr hEsc)
    · intro s ⟨hI, wl, hPcEq⟩
      exact wlReadStep_enabled_reading (hInvRun s hI) hPcEq
  have hFromReading : leadsTo
      (liftState (fun s => inv s ∧ ∃ wl, s.wlPc = .readingUnits wl))
      (liftState (fun s => (inv s ∧ s.wlPc = .idle) ∨ esc s)) tr :=
    leadsTo_trans hReadingStep (leadsTo_disj (leadsTo_refl _ tr) hExec)
  have hFromIdle : leadsTo
      (liftState (fun s => inv s ∧ s.wlPc = .idle))
      (liftState (fun s => (inv s ∧ s.wlPc = .idle) ∨ esc s)) tr :=
    leadsTo_of_entails (fun _ h => Or.inl h)
  refine leadsTo_weaken ?_ (fun _ h => h) (leadsTo_disj hFromIdle (leadsTo_disj hFromReading hExec))
  intro t hI
  cases hPc : (t 0).wlPc with
  | idle => exact Or.inl ⟨hI, hPc⟩
  | readingUnits wl => exact Or.inr (Or.inl ⟨hI, wl, hPc⟩)
  | exec _ _ _ _ _ => exact Or.inr (Or.inr ⟨hI, by rw [hPc]; trivial⟩)

theorem leadsTo_wl_drain_to_idle {cfg : ClusterConfig} {Step : ClusterState → ClusterState → Prop}
    {inv : ClusterState → Prop} {tr : Trace ClusterState}
    (hInvStable : ∀ s s', Step s s' → inv s → inv s')
    (hInvRun : ∀ s, inv s → s.wlCrashed = false)
    (hPcCases : ∀ s s', Step s s' → inv s →
      s'.wlPc = s.wlPc ∨ wlStartStep cfg s s' ∨ wlReadStep cfg s s' ∨ wlWriteStep cfg s s')
    (hNext : always (liftAction Step) tr)
    (hWFRead : weakFairness (wlReadStep cfg) tr)
    (hWFWrite : weakFairness (wlWriteStep cfg) tr) :
    leadsTo (liftState inv) (liftState (fun s => inv s ∧ s.wlPc = .idle)) tr := by
  have hOr := leadsTo_wl_drain_to_idle_or (esc := fun _ => False)
    (fun s s' hSt hI => Or.inl (hInvStable s s' hSt hI))
    hInvRun
    (fun s s' hSt hI => by
      rcases hPcCases s s' hSt hI with h1 | h2 | h3 | h4
      · exact Or.inl h1
      · exact Or.inr (Or.inl h2)
      · exact Or.inr (Or.inr (Or.inl h3))
      · exact Or.inr (Or.inr (Or.inr (Or.inl h4))))
    hNext hWFRead hWFWrite
  exact leadsTo_weaken (fun _ h => h) (fun _ h => by rcases h with h1 | hF; exact h1; cases hF) hOr

theorem leadsTo_pl_exec_drain_or {cfg : ClusterConfig} {Step : ClusterState → ClusterState → Prop}
    {inv esc : ClusterState → Prop} {tr : Trace ClusterState}
    (hInvSafe : ∀ s s', Step s s' → inv s → inv s' ∨ esc s')
    (hInvRun : ∀ s, inv s → s.plCrashed = false)
    (hPcCases : ∀ s s', Step s s' → inv s →
      s'.plPc = s.plPc ∨ plStartStep cfg s s' ∨ plReadStep cfg s s' ∨ plWriteStep cfg s s' ∨ esc s')
    (hNext : always (liftAction Step) tr)
    (hWFRead : weakFairness (plReadStep cfg) tr)
    (hWFWrite : weakFairness (plWriteStep cfg) tr) :
    leadsTo
      (liftState (fun s => inv s ∧ isPlExec s.plPc))
      (liftState (fun s => (inv s ∧ s.plPc = .idle) ∨ esc s)) tr := by
  apply leadsTo_nat_rank (r := fun s => plExecStepsLeft s.plPc)
  intro n
  have hFromReread : leadsTo
      (liftState (fun s => inv s ∧ ∃ baseU nodes act rest retries,
        s.plPc = .exec baseU nodes act rest retries true ∧ plExecStepsLeft s.plPc = n))
      (liftState (fun s => ((inv s ∧ s.plPc = .idle) ∨ esc s) ∨
        ((inv s ∧ isPlExec s.plPc) ∧ plExecStepsLeft s.plPc < n))) tr := by
    refine wf1_rule (Next := Step) (a := plReadStep cfg) ?_ ?_ ?_ hNext hWFRead
    · intro s s' hSt ⟨hI, baseU, nodes, act, rest, retries, hPcEq, hRank⟩
      rcases hInvSafe s s' hSt hI with hI' | hEsc
      · rcases hPcCases s s' hSt hI with hEq | hStart | hRead | hWrite | hEsc
        · exact Or.inl ⟨hI', baseU, nodes, act, rest, retries, by rw [hEq, hPcEq], by rw [hEq]; exact hRank⟩
        · have hId := hStart.2.1; rw [hPcEq] at hId; cases hId
        · rcases hRead with ⟨_, _, hR, _⟩ | ⟨_, b1, n1, a1, r1, ret1, hR, rfl⟩
          · rw [hPcEq] at hR; cases hR
          · rw [hPcEq] at hR; cases hR
            cases hFind : findUnit s.units act.object.name with
            | none => simp only [hFind] at hI'; dsimp only; exact Or.inr (Or.inl (Or.inl ⟨hI', rfl⟩))
            | some cur =>
              simp only [hFind] at hI'
              dsimp only
              cases hRec : reconcilePlacement { tenant := s.tenant, unit := cur, nodes := nodes } with
              | error _ => simp only [hRec] at hI'; dsimp only; exact Or.inr (Or.inl (Or.inl ⟨hI', rfl⟩))
              | ok acts =>
                simp only [hRec] at hI'
                dsimp only
                cases hFK : plFindActionOfKind act.kind acts with
                | some act' =>
                  simp only [hFK] at hI'
                  dsimp only
                  refine Or.inr (Or.inr ⟨⟨hI', trivial⟩, ?_⟩)
                  rw [← hRank, hPcEq]
                  unfold plExecStepsLeft
                  simp only [Bool.false_eq_true, ite_false, ite_true]
                  omega
                | none =>
                  simp only [hFK] at hI'
                  dsimp only
                  rcases plRecomputeFrom_steps_lt s.tenant cur nodes rest with hId | ⟨hEx, hLt⟩
                  · exact Or.inr (Or.inl (Or.inl ⟨hI', hId⟩))
                  · refine Or.inr (Or.inr ⟨⟨hI', hEx⟩, ?_⟩)
                    have hN : n = rest.length * 12 + (maxImmediateRetries - retries) * 2 + 2 := by
                      rw [← hRank, hPcEq]; rfl
                    omega
        · obtain ⟨_, _, _, _, _, _, hW, _⟩ := hWrite
          rw [hPcEq] at hW; cases hW
        · exact Or.inr (Or.inl (Or.inr hEsc))
      · exact Or.inr (Or.inl (Or.inr hEsc))
    · intro s s' hSt hRead ⟨hI, baseU, nodes, act, rest, retries, hPcEq, hRank⟩
      rcases hInvSafe s s' hSt hI with hI' | hEsc
      · rcases hRead with ⟨_, _, hR, _⟩ | ⟨_, b1, n1, a1, r1, ret1, hR, rfl⟩
        · rw [hPcEq] at hR; cases hR
        · rw [hPcEq] at hR; cases hR
          cases hFind : findUnit s.units act.object.name with
          | none => simp only [hFind] at hI'; dsimp only; exact Or.inl (Or.inl ⟨hI', rfl⟩)
          | some cur =>
            simp only [hFind] at hI'
            dsimp only
            cases hRec : reconcilePlacement { tenant := s.tenant, unit := cur, nodes := nodes } with
            | error _ => simp only [hRec] at hI'; dsimp only; exact Or.inl (Or.inl ⟨hI', rfl⟩)
            | ok acts =>
              simp only [hRec] at hI'
              dsimp only
              cases hFK : plFindActionOfKind act.kind acts with
              | some act' =>
                simp only [hFK] at hI'
                dsimp only
                refine Or.inr ⟨⟨hI', trivial⟩, ?_⟩
                rw [← hRank, hPcEq]
                unfold plExecStepsLeft
                simp only [Bool.false_eq_true, ite_false, ite_true]
                omega
              | none =>
                simp only [hFK] at hI'
                dsimp only
                rcases plRecomputeFrom_steps_lt s.tenant cur nodes rest with hId | ⟨hEx, hLt⟩
                · exact Or.inl (Or.inl ⟨hI', hId⟩)
                · refine Or.inr ⟨⟨hI', hEx⟩, ?_⟩
                  have hN : n = rest.length * 12 + (maxImmediateRetries - retries) * 2 + 2 := by
                    rw [← hRank, hPcEq]; rfl
                  omega
      · exact Or.inl (Or.inr hEsc)
    · intro s ⟨hI, baseU, nodes, act, rest, retries, hPcEq, _⟩
      exact plReadStep_enabled_reread (hInvRun s hI) hPcEq
  have hFromWrite : leadsTo
      (liftState (fun s => inv s ∧ ∃ baseU nodes act rest retries,
        s.plPc = .exec baseU nodes act rest retries false ∧ plExecStepsLeft s.plPc = n))
      (liftState (fun s => ((inv s ∧ s.plPc = .idle) ∨ esc s) ∨
        ((inv s ∧ isPlExec s.plPc) ∧ plExecStepsLeft s.plPc < n))) tr := by
    refine wf1_rule (Next := Step) (a := plWriteStep cfg) ?_ ?_ ?_ hNext hWFWrite
    · intro s s' hSt ⟨hI, baseU, nodes, act, rest, retries, hPcEq, hRank⟩
      rcases hInvSafe s s' hSt hI with hI' | hEsc
      · rcases hPcCases s s' hSt hI with hEq | hStart | hRead | hWrite | hEsc
        · exact Or.inl ⟨hI', baseU, nodes, act, rest, retries, by rw [hEq, hPcEq], by rw [hEq]; exact hRank⟩
        · have hId := hStart.2.1; rw [hPcEq] at hId; cases hId
        · rcases hRead with ⟨_, _, hR, _⟩ | ⟨_, _, _, _, _, _, hR, _⟩ <;> (rw [hPcEq] at hR; cases hR)
        · obtain ⟨_, b1, n1, a1, r1, ret1, hW, hBody⟩ := hWrite
          rw [hPcEq] at hW; cases hW
          cases hApp : applyPlacementAction s act with
          | some sApp =>
            simp only [hApp] at hBody; subst hBody
            cases hFind' : findUnit sApp.units act.object.name with
            | none => simp only [hFind'] at hI'; dsimp only; exact Or.inr (Or.inl (Or.inl ⟨hI', rfl⟩))
            | some u' =>
              simp only [hFind'] at hI'
              dsimp only
              rcases plRecomputeFrom_steps_lt s.tenant u' nodes rest with hId | ⟨hEx, hLt⟩
              · exact Or.inr (Or.inl (Or.inl ⟨hI', hId⟩))
              · refine Or.inr (Or.inr ⟨⟨hI', hEx⟩, ?_⟩)
                have hN : n = rest.length * 12 + (maxImmediateRetries - retries) * 2 + 1 := by
                  rw [← hRank, hPcEq]; rfl
                omega
          | none =>
            simp only [hApp] at hBody
            split at hBody
            · subst hBody
              exact Or.inr (Or.inl (Or.inl ⟨hI', rfl⟩))
            · subst hBody
              by_cases hlt : retries < maxImmediateRetries
              · refine Or.inr (Or.inr ⟨⟨hI', ?_⟩, ?_⟩)
                · change isPlExec (if retries < maxImmediateRetries then .exec baseU nodes act rest (retries + 1) true else .idle)
                  simp only [hlt, ite_true]; trivial
                · change plExecStepsLeft (if retries < maxImmediateRetries then .exec baseU nodes act rest (retries + 1) true else .idle) < n
                  rw [← hRank, hPcEq]
                  simp only [hlt, ite_true, plExecStepsLeft, Bool.false_eq_true, ite_false]
                  unfold maxImmediateRetries at hlt ⊢
                  omega
              · refine Or.inr (Or.inl (Or.inl ⟨hI', ?_⟩))
                change (if retries < maxImmediateRetries then PlPC.exec baseU nodes act rest (retries + 1) true else PlPC.idle) = PlPC.idle
                simp only [hlt, ite_false]
        · exact Or.inr (Or.inl (Or.inr hEsc))
      · exact Or.inr (Or.inl (Or.inr hEsc))
    · intro s s' hSt hWrite ⟨hI, baseU, nodes, act, rest, retries, hPcEq, hRank⟩
      rcases hInvSafe s s' hSt hI with hI' | hEsc
      · obtain ⟨_, b1, n1, a1, r1, ret1, hW, hBody⟩ := hWrite
        rw [hPcEq] at hW; cases hW
        cases hApp : applyPlacementAction s act with
        | some sApp =>
          simp only [hApp] at hBody; subst hBody
          cases hFind' : findUnit sApp.units act.object.name with
          | none => simp only [hFind'] at hI'; dsimp only; exact Or.inl (Or.inl ⟨hI', rfl⟩)
          | some u' =>
            simp only [hFind'] at hI'
            dsimp only
            rcases plRecomputeFrom_steps_lt s.tenant u' nodes rest with hId | ⟨hEx, hLt⟩
            · exact Or.inl (Or.inl ⟨hI', hId⟩)
            · refine Or.inr ⟨⟨hI', hEx⟩, ?_⟩
              have hN : n = rest.length * 12 + (maxImmediateRetries - retries) * 2 + 1 := by
                rw [← hRank, hPcEq]; rfl
              omega
        | none =>
          simp only [hApp] at hBody
          split at hBody
          · subst hBody
            exact Or.inl (Or.inl ⟨hI', rfl⟩)
          · subst hBody
            by_cases hlt : retries < maxImmediateRetries
            · refine Or.inr ⟨⟨hI', ?_⟩, ?_⟩
              · change isPlExec (if retries < maxImmediateRetries then .exec baseU nodes act rest (retries + 1) true else .idle)
                simp only [hlt, ite_true]; trivial
              · change plExecStepsLeft (if retries < maxImmediateRetries then .exec baseU nodes act rest (retries + 1) true else .idle) < n
                rw [← hRank, hPcEq]
                simp only [hlt, ite_true, plExecStepsLeft, Bool.false_eq_true, ite_false]
                unfold maxImmediateRetries at hlt ⊢
                omega
            · refine Or.inl (Or.inl ⟨hI', ?_⟩)
              change (if retries < maxImmediateRetries then PlPC.exec baseU nodes act rest (retries + 1) true else PlPC.idle) = PlPC.idle
              simp only [hlt, ite_false]
      · exact Or.inl (Or.inr hEsc)
    · intro s ⟨hI, baseU, nodes, act, rest, retries, hPcEq, _⟩
      exact plWriteStep_enabled (hInvRun s hI) hPcEq
  refine leadsTo_weaken ?_ (fun _ h => h) (leadsTo_disj hFromReread hFromWrite)
  intro t ⟨⟨hI, hEx⟩, hRank⟩
  cases hPc : (t 0).plPc with
  | idle => rw [hPc] at hEx; exact False.elim hEx
  | readingNodes _ => rw [hPc] at hEx; exact False.elim hEx
  | exec baseU nodes act rest retries needReread =>
    cases needReread
    · exact Or.inr ⟨hI, baseU, nodes, act, rest, retries, hPc, hRank⟩
    · exact Or.inl ⟨hI, baseU, nodes, act, rest, retries, hPc, hRank⟩

theorem leadsTo_pl_drain_to_idle_or {cfg : ClusterConfig} {Step : ClusterState → ClusterState → Prop}
    {inv esc : ClusterState → Prop} {tr : Trace ClusterState}
    (hInvSafe : ∀ s s', Step s s' → inv s → inv s' ∨ esc s')
    (hInvRun : ∀ s, inv s → s.plCrashed = false)
    (hPcCases : ∀ s s', Step s s' → inv s →
      s'.plPc = s.plPc ∨ plStartStep cfg s s' ∨ plReadStep cfg s s' ∨ plWriteStep cfg s s' ∨ esc s')
    (hNext : always (liftAction Step) tr)
    (hWFRead : weakFairness (plReadStep cfg) tr)
    (hWFWrite : weakFairness (plWriteStep cfg) tr) :
    leadsTo
      (liftState inv)
      (liftState (fun s => (inv s ∧ s.plPc = .idle) ∨ esc s)) tr := by
  have hExec := leadsTo_pl_exec_drain_or hInvSafe hInvRun hPcCases hNext hWFRead hWFWrite
  have hReadingStep : leadsTo
      (liftState (fun s => inv s ∧ ∃ u, s.plPc = .readingNodes u))
      (liftState (fun s => ((inv s ∧ s.plPc = .idle) ∨ esc s) ∨ (inv s ∧ isPlExec s.plPc))) tr := by
    refine wf1_rule (Next := Step) (a := plReadStep cfg) ?_ ?_ ?_ hNext hWFRead
    · intro s s' hSt ⟨hI, u, hPcEq⟩
      rcases hInvSafe s s' hSt hI with hI' | hEsc
      · rcases hPcCases s s' hSt hI with hEq | hStart | hRead | hWrite | hEsc
        · exact Or.inl ⟨hI', u, by rw [hEq, hPcEq]⟩
        · have hId := hStart.2.1; rw [hPcEq] at hId; cases hId
        · rcases hRead with ⟨_, u1, hR, rfl⟩ | ⟨_, _, _, _, _, _, hR, _⟩
          · cases hRec : reconcilePlacement { tenant := s.tenant, unit := u1, nodes := plCacheNodes s } with
            | error _ => simp only [hRec] at hI'; dsimp only; exact Or.inr (Or.inl (Or.inl ⟨hI', rfl⟩))
            | ok acts =>
              simp only [hRec] at hI'
              cases acts with
              | nil => dsimp only at hI' ⊢; exact Or.inr (Or.inl (Or.inl ⟨hI', rfl⟩))
              | cons a rest => dsimp only at hI' ⊢; exact Or.inr (Or.inr ⟨hI', trivial⟩)
          · rw [hPcEq] at hR; cases hR
        · obtain ⟨_, _, _, _, _, _, hW, _⟩ := hWrite; rw [hPcEq] at hW; cases hW
        · exact Or.inr (Or.inl (Or.inr hEsc))
      · exact Or.inr (Or.inl (Or.inr hEsc))
    · intro s s' hSt hRead ⟨hI, u, hPcEq⟩
      rcases hInvSafe s s' hSt hI with hI' | hEsc
      · rcases hRead with ⟨_, u1, hR, rfl⟩ | ⟨_, _, _, _, _, _, hR, _⟩
        · cases hRec : reconcilePlacement { tenant := s.tenant, unit := u1, nodes := plCacheNodes s } with
          | error _ => simp only [hRec] at hI'; dsimp only; exact Or.inl (Or.inl ⟨hI', rfl⟩)
          | ok acts =>
            simp only [hRec] at hI'
            cases acts with
            | nil => dsimp only at hI' ⊢; exact Or.inl (Or.inl ⟨hI', rfl⟩)
            | cons a rest => dsimp only at hI' ⊢; exact Or.inr ⟨hI', trivial⟩
        · rw [hPcEq] at hR; cases hR
      · exact Or.inl (Or.inr hEsc)
    · intro s ⟨hI, u, hPcEq⟩
      exact plReadStep_enabled_reading (hInvRun s hI) hPcEq
  have hFromReading : leadsTo
      (liftState (fun s => inv s ∧ ∃ u, s.plPc = .readingNodes u))
      (liftState (fun s => (inv s ∧ s.plPc = .idle) ∨ esc s)) tr :=
    leadsTo_trans hReadingStep (leadsTo_disj (leadsTo_refl _ tr) hExec)
  have hFromIdle : leadsTo
      (liftState (fun s => inv s ∧ s.plPc = .idle))
      (liftState (fun s => (inv s ∧ s.plPc = .idle) ∨ esc s)) tr :=
    leadsTo_of_entails (fun _ h => Or.inl h)
  refine leadsTo_weaken ?_ (fun _ h => h) (leadsTo_disj hFromIdle (leadsTo_disj hFromReading hExec))
  intro t hI
  cases hPc : (t 0).plPc with
  | idle => exact Or.inl ⟨hI, hPc⟩
  | readingNodes u => exact Or.inr (Or.inl ⟨hI, u, hPc⟩)
  | exec _ _ _ _ _ _ => exact Or.inr (Or.inr ⟨hI, by rw [hPc]; trivial⟩)

theorem leadsTo_pl_drain_to_idle {cfg : ClusterConfig} {Step : ClusterState → ClusterState → Prop}
    {inv : ClusterState → Prop} {tr : Trace ClusterState}
    (hInvStable : ∀ s s', Step s s' → inv s → inv s')
    (hInvRun : ∀ s, inv s → s.plCrashed = false)
    (hPcCases : ∀ s s', Step s s' → inv s →
      s'.plPc = s.plPc ∨ plStartStep cfg s s' ∨ plReadStep cfg s s' ∨ plWriteStep cfg s s')
    (hNext : always (liftAction Step) tr)
    (hWFRead : weakFairness (plReadStep cfg) tr)
    (hWFWrite : weakFairness (plWriteStep cfg) tr) :
    leadsTo (liftState inv) (liftState (fun s => inv s ∧ s.plPc = .idle)) tr := by
  have hOr := leadsTo_pl_drain_to_idle_or (esc := fun _ => False)
    (fun s s' hSt hI => Or.inl (hInvStable s s' hSt hI))
    hInvRun
    (fun s s' hSt hI => by
      rcases hPcCases s s' hSt hI with h1 | h2 | h3 | h4
      · exact Or.inl h1
      · exact Or.inr (Or.inl h2)
      · exact Or.inr (Or.inr (Or.inl h3))
      · exact Or.inr (Or.inr (Or.inr (Or.inl h4))))
    hNext hWFRead hWFWrite
  exact leadsTo_weaken (fun _ h => h) (fun _ h => by rcases h with h1 | hF; exact h1; cases hF) hOr

end Nayutar.Esr.ProofGuar
