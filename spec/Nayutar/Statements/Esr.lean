import Nayutar.Esr

set_option autoImplicit false

open Nayutar.Temporal

namespace Nayutar.Esr

theorem temporal_wf1 {S : Type} {NextAct act : S → S → Prop} {p q : S → Prop} {tr : Trace S}
    (hSafe : ∀ s s', NextAct s s' → p s → p s' ∨ q s')
    (hProg : ∀ s s', NextAct s s' → act s s' → p s → q s')
    (hEnab : ∀ s, p s → enabled act s)
    (hNext : always (liftAction NextAct) tr)
    (hWF : weakFairness act tr) :
    leadsTo (liftState p) (liftState q) tr := by
  sorry

theorem temporal_leadsTo_nat_rank {S : Type} {p q : S → Prop} {r : S → Nat} {tr : Trace S}
    (hStep : ∀ n, leadsTo (liftState (fun s => p s ∧ r s = n))
      (liftState (fun s => q s ∨ (p s ∧ r s < n))) tr) :
    leadsTo (liftState p) (liftState q) tr := by
  sorry

theorem temporal_core_composition {S : Type} {c1 c2 : CoreSpec S} {tr : Trace S}
    (hSpec1 : always c1.spec tr)
    (hSpec2 : always c2.spec tr)
    (hStepG1 : ∀ k, (∀ j, j < k → c1.rely (suffix tr j)) → c1.guarantee (suffix tr k))
    (hStepG2 : ∀ k, (∀ j, j < k → c2.rely (suffix tr j)) → c2.guarantee (suffix tr k))
    (hDis12 : entails c1.guarantee c2.rely)
    (hDis21 : entails c2.guarantee c1.rely)
    (hCore1 : always (fun t => c1.spec t ∧ c1.rely t) tr → c1.guarantee tr ∧ c1.goal tr)
    (hCore2 : always (fun t => c2.spec t ∧ c2.rely t) tr → c2.guarantee tr ∧ c2.goal tr) :
    always c1.guarantee tr ∧ always c2.guarantee tr ∧ c1.goal tr ∧ c2.goal tr := by
  sorry

theorem workload_guarantee (cfg : ClusterConfig) (tr : Trace ClusterState)
    (hInit : Init cfg (tr 0))
    (hNext : always (liftAction (Next cfg)) tr) :
    always (WorkloadGuarantee cfg) tr := by
  sorry

theorem workload_core_esr (cfg : ClusterConfig) (d : DesiredWorkload) (tr : Trace ClusterState)
    (hSpec : OpenWorkloadSpec cfg tr)
    (hRely : always (WorkloadRely cfg) tr) :
    leadsTo (always (liftState (workloadDesiredStable cfg d)))
      (always (liftState (workloadMatched cfg d))) tr := by
  sorry

theorem placement_guarantee (cfg : ClusterConfig) (tr : Trace ClusterState)
    (hInit : Init cfg (tr 0))
    (hNext : always (liftAction (Next cfg)) tr) :
    always (PlacementGuarantee cfg) tr := by
  sorry

theorem placement_core_esr (cfg : ClusterConfig) (d : DesiredWorkload) (ns : List NodeCandidate)
    (tr : Trace ClusterState)
    (hSpec : OpenPlacementSpec cfg tr)
    (hRely : always (PlacementRely cfg) tr) :
    leadsTo (always (fun t =>
        liftState (workloadMatched cfg d) t ∧
        liftState (nodesStable ns) t))
      (always (liftState (placementMatched ns))) tr := by
  sorry

theorem two_layer_composed_core_esr (cfg : ClusterConfig) (d : DesiredWorkload)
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
  sorry

theorem spec_is_realizable (cfg : ClusterConfig) :
    ∃ tr : Trace ClusterState, Spec cfg tr := by
  sorry

theorem temporal_machine_closure {S : Type} {InitP : S → Prop} {NextAct : S → S → Prop}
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
  sorry

theorem spec_iff_specWF (cfg : ClusterConfig) (tr : Trace ClusterState) :
    Spec cfg tr ↔ SpecWF cfg tr := by
  sorry

theorem open_workload_spec_iff (cfg : ClusterConfig) (tr : Trace ClusterState) :
    OpenWorkloadSpec cfg tr ↔ OpenWorkloadSpecWF cfg tr := by
  sorry

theorem open_placement_spec_iff (cfg : ClusterConfig) (tr : Trace ClusterState) :
    OpenPlacementSpec cfg tr ↔ OpenPlacementSpecWF cfg tr := by
  sorry

theorem spec_machine_closed (cfg : ClusterConfig) (n : Nat) (p : Nat → ClusterState)
    (hInit : Init cfg (p 0))
    (hPath : ∀ j, j < n → Next cfg (p j) (p (j + 1))) :
    ∃ tr : Trace ClusterState,
      (∀ j, j ≤ n → tr j = p j) ∧ Spec cfg tr := by
  sorry

theorem open_workload_spec_machine_closed (cfg : ClusterConfig) (n : Nat)
    (p : Nat → ClusterState)
    (hInit : Init cfg (p 0))
    (hPath : ∀ j, j < n →
      OpenWorkloadNext cfg (p j) (p (j + 1)) ∧ workloadRelyStep cfg (p j) (p (j + 1))) :
    ∃ tr : Trace ClusterState,
      (∀ j, j ≤ n → tr j = p j) ∧
      OpenWorkloadSpec cfg tr ∧
      always (WorkloadRely cfg) tr := by
  sorry

theorem open_placement_spec_machine_closed (cfg : ClusterConfig) (n : Nat)
    (p : Nat → ClusterState)
    (hInit : Init cfg (p 0))
    (hPath : ∀ j, j < n →
      OpenPlacementNext cfg (p j) (p (j + 1)) ∧ placementRelyStep cfg (p j) (p (j + 1))) :
    ∃ tr : Trace ClusterState,
      (∀ j, j ≤ n → tr j = p j) ∧
      OpenPlacementSpec cfg tr ∧
      always (PlacementRely cfg) tr := by
  sorry

theorem esr_spec_witness (cfg : ClusterConfig) :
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
  sorry

theorem reconcile_workload_in_scope (cfg : ClusterConfig) (s : ClusterState)
    (acts : List Action)
    (hWf : StoreWellFormed cfg s)
    (hRec : reconcileWorkload (storeWlSnap s) = .ok acts) :
    ∀ act, act ∈ acts →
      inScope (workloadControllerScope [cfg.tenant]) act.toRequest = true := by
  sorry

theorem reconcile_placement_in_scope (cfg : ClusterConfig) (s : ClusterState)
    (u : UnitItem) (acts : List Action)
    (hWf : StoreWellFormed cfg s)
    (hMem : u ∈ s.units)
    (hRec : reconcilePlacement { tenant := s.tenant, unit := u, nodes := s.nodes } = .ok acts) :
    ∀ act, act ∈ acts →
      inScope (unitPlacementControllerScope [cfg.tenant]) act.toRequest = true := by
  sorry

theorem workload_absent_gc_esr (cfg : ClusterConfig) (tr : Trace ClusterState)
    (hSpec : Spec cfg tr) :
    leadsTo (always (liftState (workloadAbsentStable cfg)))
      (always (liftState (workloadAbsentMatched cfg))) tr := by
  sorry

theorem reconcile_workload_orphan_gc_safe (snap : WorkloadSnapshot)
    (acts : List Action)
    (hNoDup : unitsNoDup snap.units)
    (hRec : reconcileWorkload snap = .ok acts) :
    ∀ act, act ∈ acts → act.kind = .deleteOrphan →
      ∃ u, u ∈ snap.units ∧
        act.object = { group := groupWork, kind := kindUnit, name := u.name } ∧
        act.expectedRev = u.revision ∧
        act.expectedUid = u.uid ∧
        u.spec.owner = [qualifiedWorkload, snap.workloadName] ∧
        (∀ wl, snap.workload = some wl → u.spec.ownerUid ≠ wl.uid) := by
  sorry

theorem workload_orphan_gc_safe (cfg : ClusterConfig) (tr : Trace ClusterState)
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
  sorry

end Nayutar.Esr
