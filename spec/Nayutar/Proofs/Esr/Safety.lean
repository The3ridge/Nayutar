import Nayutar.Esr
import Nayutar.Proofs.Esr.Base
import Nayutar.Proofs.Esr.Guarantee

set_option autoImplicit false

open Nayutar.Temporal

namespace Nayutar.Esr.ProofSafety

private theorem mem_putUnitByName_inv {P : UnitItem → Prop} {y : UnitItem} {a : List UnitItem}
    (hA : ∀ w, w ∈ a → P w) (hY : P y) :
    ∀ w, w ∈ putUnitByName y a → P w := by
  induction a with
  | nil =>
    intro w hw
    simp only [putUnitByName, List.mem_singleton] at hw
    subst hw
    exact hY
  | cons b bs ih =>
    intro w hw
    simp only [putUnitByName] at hw
    cases hby : (b.name == y.name)
    · simp only [hby, Bool.false_eq_true, ite_false] at hw
      rcases List.mem_cons.mp hw with rfl | hw'
      · exact hA w List.mem_cons_self
      · exact ih (fun v hv => hA v (List.mem_cons_of_mem b hv)) w hw'
    · simp only [hby, ite_true] at hw
      rcases List.mem_cons.mp hw with rfl | hw'
      · exact hY
      · exact hA w (List.mem_cons_of_mem b hw')

private theorem collectOwnedUnits_mem_owner (wlName : String) (units : List UnitItem) :
    ∀ u, u ∈ collectOwnedUnits wlName units →
      u ∈ units ∧ u.spec.owner = [qualifiedWorkload, wlName] := by
  intro u huOwn
  have huInDedup : u ∈ units.foldl (fun acc x =>
      if x.spec.owner == [qualifiedWorkload, wlName] then putUnitByName x acc else acc) [] :=
    ProofBase.mem_sortUnitsByName.mp huOwn
  have hAux : ∀ (l acc : List UnitItem),
      (∀ x, x ∈ acc → x ∈ units ∧ x.spec.owner = [qualifiedWorkload, wlName]) →
      (∀ x, x ∈ l → x ∈ units) →
      ∀ x, x ∈ l.foldl (fun a y =>
        if y.spec.owner == [qualifiedWorkload, wlName] then putUnitByName y a else a) acc →
        x ∈ units ∧ x.spec.owner = [qualifiedWorkload, wlName] := by
    intro l
    induction l with
    | nil => intro acc hAcc _ x hx; exact hAcc x hx
    | cons y ys ih =>
      intro acc hAcc hL x hx
      simp only [List.foldl_cons] at hx
      cases hO : (y.spec.owner == [qualifiedWorkload, wlName])
      · simp only [hO, Bool.false_eq_true, ite_false] at hx
        exact ih acc hAcc (fun z hz => hL z (List.mem_cons_of_mem y hz)) x hx
      · simp only [hO, ite_true] at hx
        have hY : y ∈ units ∧ y.spec.owner = [qualifiedWorkload, wlName] :=
          ⟨hL y List.mem_cons_self, beq_iff_eq.mp hO⟩
        exact ih (putUnitByName y acc) (mem_putUnitByName_inv hAcc hY)
          (fun z hz => hL z (List.mem_cons_of_mem y hz)) x hx
  exact hAux units [] (fun _ h => by cases h) (fun _ hx => hx) u huInDedup

private theorem wlUnitActs_kind_ne_deleteOrphan (tenant : String) (wl : WorkloadItem)
    (owned staleOwned : List UnitItem) {act : Action}
    (hMem : act ∈ wlUnitActs tenant wl owned staleOwned) :
    act.kind ≠ .deleteOrphan := by
  unfold wlUnitActs at hMem
  rcases List.mem_filterMap.mp hMem with ⟨i, _, hi⟩
  unfold wlUnitAction at hi
  dsimp only at hi
  split at hi
  · cases hi
  · split at hi
    · cases hi; intro h; cases h
    · split at hi
      · cases hi; intro h; cases h
      · cases hi

private theorem wlDeleteActs_kind_ne_deleteOrphan (tenant : String) (wl : WorkloadItem)
    (owned : List UnitItem) {act : Action}
    (hMem : act ∈ wlDeleteActs tenant wl owned) :
    act.kind ≠ .deleteOrphan := by
  unfold wlDeleteActs at hMem
  rcases List.mem_filterMap.mp hMem with ⟨u, _, hu⟩
  split at hu
  · cases hu
  · cases hu; intro h; cases h

private theorem wlStatusActs_kind_ne_deleteOrphan (tenant : String) (wl : WorkloadItem)
    (owned : List UnitItem) (specChanged : Bool) {act : Action}
    (hMem : act ∈ wlStatusActs tenant wl owned specChanged) :
    act.kind ≠ .deleteOrphan := by
  simp only [wlStatusActs] at hMem
  split at hMem
  · simp only [List.mem_singleton] at hMem
    subst hMem
    intro h; cases h
  · cases hMem

theorem reconcile_workload_orphan_gc_safe_proof (snap : WorkloadSnapshot)
    (acts : List Action)
    (_hNoDup : unitsNoDup snap.units)
    (hRec : reconcileWorkload snap = .ok acts) :
    ∀ act, act ∈ acts → act.kind = .deleteOrphan →
      ∃ u, u ∈ snap.units ∧
        act.object = { group := groupWork, kind := kindUnit, name := u.name } ∧
        act.expectedRev = u.revision ∧
        act.expectedUid = u.uid ∧
        u.spec.owner = [qualifiedWorkload, snap.workloadName] ∧
        (∀ wl, snap.workload = some wl → u.spec.ownerUid ≠ wl.uid) := by
  intro act hMem hKind
  unfold reconcileWorkload at hRec
  dsimp only at hRec
  split at hRec
  · cases hRec
  · split at hRec
    · cases hRec
    · cases hWl : snap.workload with
      | none =>
        simp only [hWl] at hRec
        cases hRec
        unfold wlOrphanDeleteActs at hMem
        rcases List.mem_map.mp hMem with ⟨u, huOwn, rfl⟩
        obtain ⟨huMem, huOwner⟩ := collectOwnedUnits_mem_owner snap.workloadName snap.units u huOwn
        refine ⟨u, huMem, rfl, rfl, rfl, huOwner, ?_⟩
        intro wl hSome
        cases hSome
      | some wl =>
        simp only [hWl] at hRec
        split at hRec
        · cases hRec
        · split at hRec
          · cases hRec
          · split at hRec
            · cases hRec
            · cases hRec
              rcases List.mem_append.mp hMem with hLeft | hStatus
              · rcases List.mem_append.mp hLeft with hLeft2 | hOrph
                · rcases List.mem_append.mp hLeft2 with hUnit | hDel
                  · exact False.elim (wlUnitActs_kind_ne_deleteOrphan _ _ _ _ hUnit hKind)
                  · exact False.elim (wlDeleteActs_kind_ne_deleteOrphan _ _ _ hDel hKind)
                · unfold wlOrphanDeleteActs at hOrph
                  rcases List.mem_map.mp hOrph with ⟨u, huStale, rfl⟩
                  obtain ⟨huOwn, huNeBool⟩ := List.mem_filter.mp huStale
                  obtain ⟨huMem, huOwner⟩ := collectOwnedUnits_mem_owner snap.workloadName snap.units u huOwn
                  have huNe : u.spec.ownerUid ≠ wl.uid := by
                    intro hEq
                    unfold bne at huNeBool
                    rw [hEq, beq_self_eq_true] at huNeBool
                    cases huNeBool
                  refine ⟨u, huMem, rfl, rfl, rfl, huOwner, ?_⟩
                  intro wl' hSome
                  cases hSome
                  exact huNe
              · exact False.elim (wlStatusActs_kind_ne_deleteOrphan _ _ _ _ hStatus hKind)

private theorem applyPlacementAction_lastActor {s sApp : ClusterState} {act : Action}
    (hApp : applyPlacementAction s act = some sApp) :
    sApp.lastActor = some .placement := by
  unfold applyPlacementAction at hApp
  cases hf : findUnit s.units act.object.name with
  | none => simp only [hf] at hApp; cases hApp
  | some cur =>
    simp only [hf] at hApp
    cases hr : (cur.revision != act.expectedRev)
    · simp only [hr, Bool.false_eq_true, ite_false] at hApp
      cases hk : act.kind with
      | apply =>
        simp only [hk] at hApp
        cases hp : act.placement with
        | none => simp only [hp] at hApp; cases hApp
        | some p => simp only [hp] at hApp; cases hApp; rfl
      | prune => simp only [hk] at hApp; cases hApp; rfl
      | patchStatus => simp only [hk] at hApp; cases hApp; rfl
      | delete | deleteOrphan | updateStatus | applyExact => simp only [hk] at hApp; cases hApp
    · simp only [hr, ite_true] at hApp; cases hApp

private theorem apply_deleteOrphan_preserves_protected {cfg : ClusterConfig}
    {s sApp s' : ClusterState} {wl : Option WorkloadItem} {act : Action} {u : UnitItem}
    (hInv : ProofGuar.ClusterInv cfg s)
    (hActWf : ProofGuar.WlActionWellFormed cfg s wl act)
    (hKind : act.kind = .deleteOrphan)
    (hApp : applyWorkloadAction s act = some sApp)
    (hUnitsEq : s'.units = sApp.units)
    (hu : u ∈ s.units)
    (hProt : u.spec.owner ≠ [qualifiedWorkload, cfg.workloadName] ∨
      ∃ liveWl, s.workload = some liveWl ∧
        u.spec.owner = [qualifiedWorkload, liveWl.name] ∧
        u.spec.ownerUid = liveWl.uid) :
    findUnit s'.units u.name = some u := by
  obtain ⟨hCore, hHist, hRSI, _, _, _, _, _, hUidInv⟩ := hInv
  have hnd : unitsNoDup s.units := hCore.2.2.2.1
  have hOwnS : u.spec.owner = [qualifiedWorkload, cfg.workloadName] :=
    (hCore.2.2.2.2 u hu).2.2.2.1
  rcases hProt with hForeign | ⟨liveWl, hLive, _, hUOwUid⟩
  · exact False.elim (hForeign hOwnS)
  · obtain ⟨_, hActBody⟩ := hActWf
    simp only [hKind] at hActBody
    obtain ⟨_, _, _, _, _, rW, rU, uSnap, hLoU, hUleW, hHiW, hSnapFind, hSnapRev, _, hOwNe⟩ := hActBody
    unfold applyWorkloadAction at hApp
    simp only [hKind] at hApp
    cases hzero : (act.expectedRev == 0 || act.expectedUid == "")
    · simp only [hzero, Bool.false_eq_true, ite_false] at hApp
      cases hf : findUnit s.units act.object.name with
      | none => simp only [hf] at hApp; cases hApp
      | some cur =>
        simp only [hf] at hApp
        cases hne : (cur.revision != act.expectedRev || cur.uid != act.expectedUid)
        · simp only [hne, Bool.false_eq_true, ite_false] at hApp
          cases hApp
          have hRevNe : (cur.revision != act.expectedRev) = false :=
            (Bool.or_eq_false_iff.mp hne).1
          have hCurRev : cur.revision = act.expectedRev := by
            unfold bne at hRevNe
            cases hb : (cur.revision == act.expectedRev)
            · simp only [hb, Bool.not_false] at hRevNe; cases hRevNe
            · exact beq_iff_eq.mp hb
          have hRevEq : uSnap.revision = cur.revision := hSnapRev.trans hCurRev.symm
          have hHiU : rU ≤ s.rev := Nat.le_trans hUleW hHiW
          have hLoW : baseRev s ≤ rW := Nat.le_trans hLoU hUleW
          have hEqLive : uSnap = cur :=
            ProofBase.revStableInterval_unit_eq_live hHist hRSI hLoU hHiU hSnapFind hf hRevEq
          have hSnapNeLive : uSnap.spec.ownerUid ≠ liveWl.uid := by
            rcases hUidInv.2 liveWl hLive rW hLoW hHiW with ⟨wl0, hS0, hU0⟩ | ⟨k, hLt, _, hEqK⟩
            · rw [← hU0]; exact hOwNe wl0 hS0
            · rw [hEqK]
              exact ((hUidInv.1 rU hLoU hHiU).2 uSnap (ProofBase.findUnit_mem hSnapFind).1).2 k (by omega)
          have hCurNeLive : cur.spec.ownerUid ≠ liveWl.uid := by
            rw [← hEqLive]; exact hSnapNeLive
          have hNmNe : act.object.name ≠ u.name := by
            intro hNmEq
            have hFindU : findUnit s.units u.name = some u := ProofBase.findUnit_of_mem_nodup hnd hu
            rw [hNmEq] at hf
            rw [hf] at hFindU
            cases hFindU
            exact hCurNeLive hUOwUid
          have hBeqFalse : (act.object.name == u.name) = false := by
            cases hb : (act.object.name == u.name)
            · rfl
            · exact False.elim (hNmNe (beq_iff_eq.mp hb))
          rw [hUnitsEq]
          dsimp only [commitStore]
          rw [ProofBase.findUnit_removeUnitByName act.object.name u.name, hBeqFalse]
          simp only [Bool.false_eq_true, ite_false]
          exact ProofBase.findUnit_of_mem_nodup hnd hu
        · simp only [hne, ite_true] at hApp; cases hApp
    · simp only [hzero, ite_true] at hApp; cases hApp

theorem next_step_workload_orphan_gc_safe {cfg : ClusterConfig} {s s' : ClusterState}
    (hInv : ProofGuar.ClusterInv cfg s) (hNext : Next cfg s s') :
    ∀ wl act rest retries,
      s.wlPc = .exec wl act rest retries false →
      act.kind = .deleteOrphan →
      s'.lastActor = some .workload →
      ∀ u, u ∈ s.units →
        (u.spec.owner ≠ [qualifiedWorkload, cfg.workloadName] ∨
         ∃ liveWl, s.workload = some liveWl ∧
           u.spec.owner = [qualifiedWorkload, liveWl.name] ∧
           u.spec.ownerUid = liveWl.uid) →
        findUnit s'.units u.name = some u := by
  intro wl act rest retries hPc hKind hActor u hu hProt
  have hnd : unitsNoDup s.units := hInv.1.2.2.2.1
  have hWlPc : ProofGuar.WlPcWellFormed cfg s := hInv.2.2.2.2.2.1
  unfold ProofGuar.WlPcWellFormed at hWlPc
  rw [hPc] at hWlPc
  have hActWf : ProofGuar.WlActionWellFormed cfg s wl act := hWlPc.2.2.1
  rcases hNext with (hStut | hFault) |
    (hRest | hSyncW | hSyncU | hStart | hRead | hWrite | hFail) |
    (hPRest | hPSyncU | hPSyncN | hPStart | hPRead | hPWrite | hPFail)
  · rw [hStut]
    exact ProofBase.findUnit_of_mem_nodup hnd hu
  · cases hFault with
    | crashWl _ => cases hActor
    | crashPl _ => cases hActor
    | rewindCache slot _ _ _ _ => cases slot <;> cases hActor
    | mutateDesired _ _ _ _ _ _ _ => cases hActor
    | deleteWorkload _ _ _ => cases hActor
    | recreateWorkload _ _ _ _ _ _ _ => cases hActor
    | stopFaults _ => cases hActor
  · obtain ⟨_, _, rfl⟩ := hRest; cases hActor
  · obtain ⟨_, _, _, _, rfl⟩ := hSyncW; cases hActor
  · obtain ⟨_, _, _, _, rfl⟩ := hSyncU; cases hActor
  · obtain ⟨_, _, _, rfl⟩ := hStart; cases hActor
  · rcases hRead with ⟨_, _, _, rfl⟩ | ⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩ <;> cases hActor
  · obtain ⟨_, wl', act', rest', retries', hPc', hBody⟩ := hWrite
    rw [hPc] at hPc'
    cases hPc'
    cases hApp : applyWorkloadAction s act with
    | some sApp =>
      simp only [hApp] at hBody
      exact apply_deleteOrphan_preserves_protected hInv hActWf hKind hApp (by rw [hBody]) hu hProt
    | none =>
      simp only [hApp] at hBody
      split at hBody <;> split at hBody <;> (rw [hBody]; exact ProofBase.findUnit_of_mem_nodup hnd hu)
  · obtain ⟨_, _, hFailBody⟩ := hFail
    rcases hFailBody with ⟨_, rfl⟩ | ⟨wl', act', rest', retries', _, hPc', _, hOr⟩
    · cases hActor
    · rw [hPc] at hPc'
      cases hPc'
      rcases hOr with rfl | ⟨sApp, hApp, rfl⟩
      · cases hActor
      · exact apply_deleteOrphan_preserves_protected hInv hActWf hKind hApp rfl hu hProt
  · obtain ⟨_, _, rfl⟩ := hPRest; cases hActor
  · obtain ⟨_, _, _, _, rfl⟩ := hPSyncU; cases hActor
  · obtain ⟨_, _, _, _, rfl⟩ := hPSyncN; cases hActor
  · obtain ⟨_, _, _, _, _, _, _, rfl⟩ := hPStart; cases hActor
  · rcases hPRead with ⟨_, _, _, rfl⟩ | ⟨_, _, _, _, _, _, _, rfl⟩ <;> cases hActor
  · obtain ⟨_, _, _, actP, _, _, _, hBody⟩ := hPWrite
    cases hApp : applyPlacementAction s actP with
    | some sApp =>
      simp only [hApp] at hBody
      have hPlAct : s'.lastActor = some .placement := by
        rw [hBody]
        dsimp only
        exact applyPlacementAction_lastActor hApp
      rw [hPlAct] at hActor
      cases hActor
    | none =>
      simp only [hApp] at hBody
      split at hBody <;> (rw [hBody] at hActor; cases hActor)
  · obtain ⟨_, _, hPFailBody⟩ := hPFail
    rcases hPFailBody with ⟨_, rfl⟩ | ⟨_, _, actP, _, _, _, _, _, hOr⟩
    · cases hActor
    · rcases hOr with rfl | ⟨sApp, hApp, rfl⟩
      · cases hActor
      · have hPlAct : sApp.lastActor = some .placement := applyPlacementAction_lastActor hApp
        change sApp.lastActor = some .workload at hActor
        rw [hPlAct] at hActor
        cases hActor

theorem workload_orphan_gc_safe_proof (cfg : ClusterConfig) (tr : Trace ClusterState)
    (hInit : Init cfg (tr 0))
    (hNext : always (liftAction (Next cfg)) tr) :
    always (liftAction (fun s s' =>
      ∀ wl act rest retries,
        s.wlPc = .exec wl act rest retries false →
        act.kind = .deleteOrphan →
        s'.lastActor = some .workload →
        ∀ u, u ∈ s.units →
          (u.spec.owner ≠ [qualifiedWorkload, cfg.workloadName] ∨
           ∃ liveWl, s.workload = some liveWl ∧
             u.spec.owner = [qualifiedWorkload, liveWl.name] ∧
             u.spec.ownerUid = liveWl.uid) →
          findUnit s'.units u.name = some u)) tr := by
  have hInvAll := ProofGuar.always_clusterInv hInit hNext
  intro k
  have hInvK : ProofGuar.ClusterInv cfg (tr k) := by
    simpa [liftState, suffix] using hInvAll k
  have hNextK : Next cfg (tr k) (tr (k + 1)) := by
    simpa [liftAction, suffix, Nat.add_comm] using hNext k
  simpa [liftAction, suffix, Nat.add_comm] using next_step_workload_orphan_gc_safe hInvK hNextK

end Nayutar.Esr.ProofSafety
