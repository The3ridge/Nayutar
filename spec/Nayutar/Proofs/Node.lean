import Nayutar.Node

set_option autoImplicit false

namespace Nayutar.Node

private theorem graceElapsed_iff (nowMs sentAtMs graceMs : Nat) :
    graceElapsed nowMs sentAtMs graceMs = true ↔ sentAtMs + graceMs ≤ nowMs := by
  simp only [graceElapsed, decide_eq_true_eq]
  omega

private theorem findFirstIdxAux_some (p : ContainerSlot → Bool) :
    ∀ (base : Nat) (cs : List ContainerSlot) (idx : Nat),
      findFirstIdxAux p base cs = some idx →
      base ≤ idx ∧
      (∃ c, cs[idx - base]? = some c ∧ p c = true) ∧
      (∀ j c, j < idx - base → cs[j]? = some c → p c = false)
  | _, [], _, h => by simp [findFirstIdxAux] at h
  | base, c :: rest, idx, h => by
    simp only [findFirstIdxAux] at h
    split at h
    · rename_i hpc
      cases h
      refine ⟨Nat.le_refl _, ⟨c, by simp, hpc⟩, ?_⟩
      intro j _ hj; omega
    · rename_i hnpc
      have hpc : p c = false := by
        cases h' : p c
        · rfl
        · exact absurd h' hnpc
      obtain ⟨hle, ⟨c', hget, hpc'⟩, hprev⟩ := findFirstIdxAux_some p (base + 1) rest idx h
      refine ⟨by omega, ?_, ?_⟩
      · refine ⟨c', ?_, hpc'⟩
        have hsub : idx - base = (idx - (base + 1)) + 1 := by omega
        rw [hsub]
        exact hget
      · intro j cj hj hgetj
        cases j with
        | zero =>
          simp only [List.getElem?_cons_zero, Option.some.injEq] at hgetj
          subst hgetj
          exact hpc
        | succ j' =>
          simp only [List.getElem?_cons_succ] at hgetj
          exact hprev j' cj (by omega) hgetj

private theorem findFirstIdx_some {cs : List ContainerSlot} {p : ContainerSlot → Bool} {idx : Nat}
    (h : findFirstIdx cs p = some idx) :
    (∃ c, cs[idx]? = some c ∧ p c = true) ∧
    (∀ j c, j < idx → cs[j]? = some c → p c = false) := by
  obtain ⟨_, h1, h2⟩ := findFirstIdxAux_some p 0 cs idx h
  simpa using ⟨h1, h2⟩

private theorem findFirstIdxAux_none (p : ContainerSlot → Bool) :
    ∀ (base : Nat) (cs : List ContainerSlot),
      findFirstIdxAux p base cs = none →
      ∀ c ∈ cs, p c = false
  | _, [], _, _, hc => by cases hc
  | base, c :: rest, h, x, hx => by
    simp only [findFirstIdxAux] at h
    split at h
    · cases h
    · rename_i hnpc
      have hpc : p c = false := by
        cases h' : p c
        · rfl
        · exact absurd h' hnpc
      rcases List.mem_cons.mp hx with rfl | hmem
      · exact hpc
      · exact findFirstIdxAux_none p (base + 1) rest h x hmem

private theorem findFirstIdx_none {cs : List ContainerSlot} {p : ContainerSlot → Bool}
    (h : findFirstIdx cs p = none) :
    ∀ c ∈ cs, p c = false :=
  findFirstIdxAux_none p 0 cs h

private theorem findLastIdxAux_none (p : ContainerSlot → Bool) :
    ∀ (base : Nat) (cs : List ContainerSlot) (best : Option Nat),
      findLastIdxAux p base cs best = none →
      best = none ∧ ∀ c ∈ cs, p c = false
  | _, [], best, h => ⟨h, fun _ hc => by cases hc⟩
  | base, c :: rest, best, h => by
    simp only [findLastIdxAux] at h
    obtain ⟨hbest', hrest⟩ := findLastIdxAux_none p (base + 1) rest _ h
    split at hbest'
    · cases hbest'
    · rename_i hnpc
      have hpc : p c = false := by
        cases h' : p c
        · rfl
        · exact absurd h' hnpc
      refine ⟨hbest', ?_⟩
      intro x hx
      rcases List.mem_cons.mp hx with rfl | hmem
      · exact hpc
      · exact hrest x hmem

private theorem findLastIdx_none {cs : List ContainerSlot} {p : ContainerSlot → Bool}
    (h : findLastIdx cs p = none) :
    ∀ c ∈ cs, p c = false :=
  (findLastIdxAux_none p 0 cs none h).2

private theorem findLastIdxAux_some (p : ContainerSlot → Bool) :
    ∀ (base : Nat) (cs : List ContainerSlot) (best : Option Nat) (idx : Nat),
      findLastIdxAux p base cs best = some idx →
      ((best = some idx ∧ ∀ c ∈ cs, p c = false) ∨
       (base ≤ idx ∧ (∃ c, cs[idx - base]? = some c ∧ p c = true) ∧
        (∀ j c, j > idx - base → cs[j]? = some c → p c = false)))
  | _, [], best, idx, h => Or.inl ⟨h, fun _ hc => by cases hc⟩
  | base, c :: rest, best, idx, h => by
    simp only [findLastIdxAux] at h
    rcases findLastIdxAux_some p (base + 1) rest (if p c then some base else best) idx h with
      ⟨hbest', hrest⟩ | ⟨hle, ⟨c', hget, hpc'⟩, hafter⟩
    · split at hbest'
      · rename_i hpc
        cases hbest'
        refine Or.inr ⟨Nat.le_refl _, ⟨c, by simp, hpc⟩, ?_⟩
        intro j cj hj hgetj
        cases j with
        | zero => omega
        | succ j' =>
          simp only [List.getElem?_cons_succ] at hgetj
          exact hrest cj (List.mem_of_getElem? hgetj)
      · rename_i hnpc
        have hpc : p c = false := by
          cases h' : p c
          · rfl
          · exact absurd h' hnpc
        refine Or.inl ⟨hbest', ?_⟩
        intro x hx
        rcases List.mem_cons.mp hx with rfl | hmem
        · exact hpc
        · exact hrest x hmem
    · refine Or.inr ⟨by omega, ?_, ?_⟩
      · refine ⟨c', ?_, hpc'⟩
        have hsub : idx - base = (idx - (base + 1)) + 1 := by omega
        rw [hsub]
        exact hget
      · intro j cj hj hgetj
        cases j with
        | zero => omega
        | succ j' =>
          simp only [List.getElem?_cons_succ] at hgetj
          exact hafter j' cj (by omega) hgetj

private theorem findLastIdx_some {cs : List ContainerSlot} {p : ContainerSlot → Bool} {idx : Nat}
    (h : findLastIdx cs p = some idx) :
    (∃ c, cs[idx]? = some c ∧ p c = true) ∧
    (∀ j c, j > idx → cs[j]? = some c → p c = false) := by
  rcases findLastIdxAux_some p 0 cs none idx h with ⟨hnone, _⟩ | ⟨_, h1, h2⟩
  · cases hnone
  · simpa using ⟨h1, h2⟩

private theorem findLastIdx_none_of_forall {cs : List ContainerSlot} {p : ContainerSlot → Bool}
    (h : ∀ x ∈ cs, p x = false) :
    findLastIdx cs p = none := by
  cases hf : findLastIdx cs p with
  | none => rfl
  | some idx =>
    obtain ⟨⟨x, hget, hpx⟩, _⟩ := findLastIdx_some hf
    have hfx := h x (List.mem_of_getElem? hget)
    rw [hfx] at hpx
    cases hpx

private theorem findLastIdxAux_updateSlot_eq (p : ContainerSlot → Bool)
    (f : ContainerSlot → ContainerSlot) (hp : ∀ c, p (f c) = p c) :
    ∀ (base : Nat) (cs : List ContainerSlot) (idx : Nat) (best : Option Nat),
      findLastIdxAux p base (updateSlot cs idx f) best = findLastIdxAux p base cs best
  | _, [], _, _ => rfl
  | base, c :: rest, 0, best => by
    simp only [updateSlot, findLastIdxAux, hp c]
  | base, c :: rest, idx + 1, best => by
    simp only [updateSlot, findLastIdxAux]
    exact findLastIdxAux_updateSlot_eq p f hp (base + 1) rest idx _

private theorem findLastIdx_updateSlot_eq (p : ContainerSlot → Bool)
    (f : ContainerSlot → ContainerSlot) (hp : ∀ c, p (f c) = p c)
    (cs : List ContainerSlot) (idx : Nat) :
    findLastIdx (updateSlot cs idx f) p = findLastIdx cs p :=
  findLastIdxAux_updateSlot_eq p f hp 0 cs idx none

private theorem updateSlot_getElem?_eq (f : ContainerSlot → ContainerSlot) :
    ∀ (cs : List ContainerSlot) (idx : Nat),
      (updateSlot cs idx f)[idx]? = cs[idx]?.map f
  | [], _ => rfl
  | _ :: _, 0 => rfl
  | _ :: rest, idx + 1 => updateSlot_getElem?_eq f rest idx

private theorem updateSlot_getElem?_ne (f : ContainerSlot → ContainerSlot) :
    ∀ (cs : List ContainerSlot) (idx j : Nat),
      j ≠ idx → (updateSlot cs idx f)[j]? = cs[j]?
  | [], _, _, _ => rfl
  | _ :: _, 0, 0, hne => absurd rfl hne
  | _ :: _, 0, _ + 1, _ => rfl
  | _ :: _, _ + 1, 0, _ => rfl
  | _ :: rest, idx + 1, j + 1, hne =>
    updateSlot_getElem?_ne f rest idx j (by omega)

private theorem stopTaskAction_ne_deleteTask (spec : Spec) (c : ContainerSlot) (i j nowMs : Nat) :
    stopTaskAction spec c i nowMs ≠ .deleteTask j := by
  simp only [stopTaskAction]
  split
  · intro h; cases h
  · split
    · split <;> (intro h; cases h)
    · intro h; cases h

private theorem stopTaskAction_ne_deleteContainer (spec : Spec) (c : ContainerSlot) (i j nowMs : Nat) :
    stopTaskAction spec c i nowMs ≠ .deleteContainer j := by
  simp only [stopTaskAction]
  split
  · intro h; cases h
  · split
    · split <;> (intro h; cases h)
    · intro h; cases h

private theorem stopTaskAction_ne_delCNI (spec : Spec) (c : ContainerSlot) (i j nowMs : Nat) :
    stopTaskAction spec c i nowMs ≠ .delCNI j := by
  simp only [stopTaskAction]
  split
  · intro h; cases h
  · split
    · split <;> (intro h; cases h)
    · intro h; cases h

private theorem stopTaskAction_ne_removeNetns (spec : Spec) (c : ContainerSlot) (i nowMs : Nat) :
    stopTaskAction spec c i nowMs ≠ .removeNetns := by
  simp only [stopTaskAction]
  split
  · intro h; cases h
  · split
    · split <;> (intro h; cases h)
    · intro h; cases h

private theorem stopTaskAction_ne_ensureImage (spec : Spec) (c : ContainerSlot) (i j nowMs : Nat) :
    stopTaskAction spec c i nowMs ≠ .ensureImage j := by
  simp only [stopTaskAction]
  split
  · intro h; cases h
  · split
    · split <;> (intro h; cases h)
    · intro h; cases h

private theorem stopTaskAction_ne_createContainer (spec : Spec) (c : ContainerSlot) (i j nowMs : Nat) :
    stopTaskAction spec c i nowMs ≠ .createContainer j := by
  simp only [stopTaskAction]
  split
  · intro h; cases h
  · split
    · split <;> (intro h; cases h)
    · intro h; cases h

private theorem stopTaskAction_ne_startTask (spec : Spec) (c : ContainerSlot) (i j nowMs : Nat) :
    stopTaskAction spec c i nowMs ≠ .startTask j := by
  simp only [stopTaskAction]
  split
  · intro h; cases h
  · split
    · split <;> (intro h; cases h)
    · intro h; cases h

private theorem stopTaskAction_term_or_kill {spec : Spec} {c : ContainerSlot} {i idx nowMs : Nat}
    (h : stopTaskAction spec c i nowMs = .termTask idx ∨
         stopTaskAction spec c i nowMs = .killTask idx) :
    i = idx := by
  simp only [stopTaskAction] at h
  split at h
  · rcases h with h | h <;> cases h; rfl
  · split at h
    · split at h
      · rcases h with h | h <;> cases h; rfl
      · rcases h with h | h <;> cases h
    · rcases h with h | h <;> cases h

private theorem stopTaskAction_killTask {spec : Spec} {c : ContainerSlot} {i idx nowMs : Nat}
    (h : stopTaskAction spec c i nowMs = .killTask idx) :
    i = idx ∧ c.stopSent = true ∧ c.killSent = false ∧
    c.stopSentAtMs + spec.stopGraceMs ≤ nowMs := by
  simp only [stopTaskAction] at h
  split at h
  · cases h
  · rename_i hstop
    simp at hstop
    split at h
    · rename_i hnk
      simp at hnk
      split at h
      · rename_i hgr
        cases h
        exact ⟨rfl, hstop, hnk, (graceElapsed_iff nowMs c.stopSentAtMs spec.stopGraceMs).mp hgr⟩
      · cases h
    · cases h

private theorem deleteTaskAction_eq_deleteTask {c : ContainerSlot} {i idx nowMs : Nat}
    (h : deleteTaskAction c i nowMs = .deleteTask idx) :
    i = idx ∧ (c.taskDeleteAttempts > 0 → c.taskDeleteRetryAtMs ≤ nowMs) := by
  simp only [deleteTaskAction] at h
  split at h
  · split at h
    · cases h
    · rename_i hge
      cases h
      exact ⟨rfl, fun _ => by omega⟩
  · rename_i hnpos
    cases h
    exact ⟨rfl, fun hpos => absurd hpos hnpos⟩

private theorem deleteTaskAction_ne_deleteContainer (c : ContainerSlot) (i j nowMs : Nat) :
    deleteTaskAction c i nowMs ≠ .deleteContainer j := by
  simp only [deleteTaskAction]
  split
  · split <;> (intro h; cases h)
  · intro h; cases h

private theorem deleteTaskAction_ne_delCNI (c : ContainerSlot) (i j nowMs : Nat) :
    deleteTaskAction c i nowMs ≠ .delCNI j := by
  simp only [deleteTaskAction]
  split
  · split <;> (intro h; cases h)
  · intro h; cases h

private theorem deleteTaskAction_ne_removeNetns (c : ContainerSlot) (i nowMs : Nat) :
    deleteTaskAction c i nowMs ≠ .removeNetns := by
  simp only [deleteTaskAction]
  split
  · split <;> (intro h; cases h)
  · intro h; cases h

private theorem deleteTaskAction_ne_ensureImage (c : ContainerSlot) (i j nowMs : Nat) :
    deleteTaskAction c i nowMs ≠ .ensureImage j := by
  simp only [deleteTaskAction]
  split
  · split <;> (intro h; cases h)
  · intro h; cases h

private theorem deleteTaskAction_ne_createContainer (c : ContainerSlot) (i j nowMs : Nat) :
    deleteTaskAction c i nowMs ≠ .createContainer j := by
  simp only [deleteTaskAction]
  split
  · split <;> (intro h; cases h)
  · intro h; cases h

private theorem deleteTaskAction_ne_startTask (c : ContainerSlot) (i j nowMs : Nat) :
    deleteTaskAction c i nowMs ≠ .startTask j := by
  simp only [deleteTaskAction]
  split
  · split <;> (intro h; cases h)
  · intro h; cases h

private theorem deleteTaskAction_ne_termTask (c : ContainerSlot) (i j nowMs : Nat) :
    deleteTaskAction c i nowMs ≠ .termTask j := by
  simp only [deleteTaskAction]
  split
  · split <;> (intro h; cases h)
  · intro h; cases h

private theorem deleteTaskAction_ne_killTask (c : ContainerSlot) (i j nowMs : Nat) :
    deleteTaskAction c i nowMs ≠ .killTask j := by
  simp only [deleteTaskAction]
  split
  · split <;> (intro h; cases h)
  · intro h; cases h

private theorem updateSlot_length (f : ContainerSlot → ContainerSlot) :
    ∀ (cs : List ContainerSlot) (idx : Nat),
      (updateSlot cs idx f).length = cs.length
  | [], _ => rfl
  | _ :: _, 0 => rfl
  | _ :: rest, idx + 1 => by
    simp only [updateSlot, List.length_cons, updateSlot_length f rest idx]

private theorem mem_updateSlot {f : ContainerSlot → ContainerSlot} :
    ∀ {cs : List ContainerSlot} {idx : Nat} {x : ContainerSlot},
      x ∈ updateSlot cs idx f →
      x ∈ cs ∨ ∃ c, cs[idx]? = some c ∧ x = f c
  | [], _, _, hx => by cases hx
  | c :: rest, 0, x, hx => by
    rcases List.mem_cons.mp hx with rfl | hmem
    · exact Or.inr ⟨c, rfl, rfl⟩
    · exact Or.inl (List.mem_cons_of_mem c hmem)
  | c :: rest, idx + 1, x, hx => by
    rcases List.mem_cons.mp hx with rfl | hmem
    · exact Or.inl (List.Mem.head _)
    · rcases mem_updateSlot hmem with h1 | ⟨c', hget, rfl⟩
      · exact Or.inl (List.mem_cons_of_mem c h1)
      · exact Or.inr ⟨c', hget, rfl⟩

private theorem mem_of_updateSlot_at {cs : List ContainerSlot} {idx : Nat}
    {f : ContainerSlot → ContainerSlot} {c : ContainerSlot}
    (h : cs[idx]? = some c) :
    f c ∈ updateSlot cs idx f :=
  List.mem_of_getElem? (by rw [updateSlot_getElem?_eq, h]; rfl)

private theorem exists_mem_of_length_pos {α : Type} {l : List α} (h : l.length ≥ 1) :
    ∃ x, x ∈ l := by
  cases l with
  | nil => simp at h
  | cons a _ => exact ⟨a, List.Mem.head _⟩

private theorem resourcesEmpty_slot_fields {c : ContainerSlot} (he : c.resourcesEmpty = true) :
    c.imageReady = false ∧ c.containerCreated = false ∧ c.taskCreated = false ∧
    c.taskRunning = false ∧ c.stopSent = false ∧ c.killSent = false := by
  simp only [ContainerSlot.resourcesEmpty, Bool.and_eq_true, Bool.not_eq_true'] at he
  exact ⟨he.1.1.1.1.1, he.1.1.1.1.2, he.1.1.1.2, he.1.1.2, he.1.2, he.2⟩

private theorem slotHierarchy_of_resourcesEmpty {spec : Spec} {s : State} {c : ContainerSlot}
    (he : c.resourcesEmpty = true) :
    SlotHierarchy spec s c := by
  obtain ⟨hi, hc, ht, hr, hs, hk⟩ := resourcesEmpty_slot_fields he
  refine ⟨?_, ?_, ?_, ?_, ?_, ?_⟩ <;>
    (intro h; first | (rw [hk] at h; cases h) | (rw [hs] at h; cases h) |
      (rw [hr] at h; cases h) | (rw [ht] at h; cases h) |
      (rw [hc] at h; cases h) | (rw [hi] at h; cases h))

private theorem hierarchy_congr {spec : Spec} {s s' : State}
    (hh : Hierarchy spec s)
    (hc : s'.containers = s.containers)
    (hn : s'.netnsCreated = s.netnsCreated)
    (ha : s'.cniAdded = s.cniAdded) :
    Hierarchy spec s' := by
  obtain ⟨hcnt, hlen, hslots, hle, hpos⟩ := hh
  refine ⟨hcnt, hc ▸ hlen, ?_, ha ▸ hle, ?_⟩
  · intro c hmem
    rw [hc] at hmem
    have hs := hslots c hmem
    simp only [SlotHierarchy, hn, ha]
    exact hs
  · intro hp
    rw [ha] at hp
    rw [hn]
    exact hpos hp

private theorem netnsCreated_of_not_resourcesEmpty {spec : Spec} {s : State}
    (hh : Hierarchy spec s) (hne : resourcesEmpty s = false) :
    s.netnsCreated = true := by
  cases hnet : s.netnsCreated
  · exfalso
    obtain ⟨_, _, hslots, _, hpos⟩ := hh
    have hcni0 : s.cniAdded = 0 := by
      cases hc : s.cniAdded with
      | zero => rfl
      | succ n =>
        have ht := hpos (by omega)
        rw [hnet] at ht; cases ht
    have hall : s.containers.all ContainerSlot.resourcesEmpty = true := by
      apply List.all_eq_true.mpr
      intro c hc
      obtain ⟨hk, hs, hr, ht, hcon, hi⟩ := hslots c hc
      have hif : c.imageReady = false := by
        cases h' : c.imageReady with
        | false => rfl
        | true => have := (hi h').1; rw [hnet] at this; cases this
      have hconf : c.containerCreated = false := by
        cases h' : c.containerCreated with
        | false => rfl
        | true => have := hcon h'; rw [hif] at this; cases this
      have htf : c.taskCreated = false := by
        cases h' : c.taskCreated with
        | false => rfl
        | true => have := ht h'; rw [hconf] at this; cases this
      have hrf : c.taskRunning = false := by
        cases h' : c.taskRunning with
        | false => rfl
        | true => have := hr h'; rw [htf] at this; cases this
      have hsf : c.stopSent = false := by
        cases h' : c.stopSent with
        | false => rfl
        | true => have := hs h'; rw [htf] at this; cases this
      have hkf : c.killSent = false := by
        cases h' : c.killSent with
        | false => rfl
        | true => have := hk h'; rw [hsf] at this; cases this
      simp [ContainerSlot.resourcesEmpty, hif, hconf, htf, hrf, hsf, hkf]
    have hemp : resourcesEmpty s = true := by
      simp [resourcesEmpty, hnet, hcni0, hall]
    rw [hemp] at hne; cases hne
  · rfl

private theorem clearUncreatedImages_hierarchy {spec : Spec} {s : State}
    (hh : Hierarchy spec s) :
    Hierarchy spec { s with containers := clearUncreatedImages s.containers } := by
  obtain ⟨hcnt, hlen, hslots, hle, hpos⟩ := hh
  refine ⟨hcnt, by simp [clearUncreatedImages, hlen], ?_, hle, hpos⟩
  intro c' hc'
  simp only [clearUncreatedImages, List.mem_map] at hc'
  obtain ⟨c, hc, rfl⟩ := hc'
  obtain ⟨hk, hs, hr, ht, hcon, hi⟩ := hslots c hc
  cases hcc : c.containerCreated
  · simp only [Bool.not_false, ↓reduceIte, SlotHierarchy]
    refine ⟨?_, ?_, ?_, ?_, ?_, ?_⟩
    · intro h1; exact hk h1
    · intro h1; exact hs h1
    · intro h1; exact hr h1
    · intro h1; rw [← hcc]; exact ht h1
    · intro h1; cases h1
    · intro h1; cases h1
  · simp only [Bool.not_true, Bool.false_eq_true, ↓reduceIte]
    exact ⟨hk, hs, hr, ht, hcon, hi⟩

private theorem canCreateContainer_true {spec : Spec} {s : State} {idx nowMs : Nat}
    (h : canCreateContainer spec s idx nowMs = true) :
    s.netnsCreated = true ∧
    s.cniAdded = spec.cniCount ∧
    (∀ c ∈ s.containers, c.imageReady = true ∧ c.taskCreated = false ∧ c.taskRunning = false) ∧
    (s.phase = .starting ∨ s.phase = .backoff) := by
  simp only [canCreateContainer] at h
  split at h
  · cases h
  · rename_i h1
    simp only [Bool.not_eq_true, Bool.or_eq_false_iff, Bool.not_eq_false', bne_eq_false_iff_eq,
      List.all_eq_true, Bool.and_eq_true] at h1
    obtain ⟨⟨hnet, hcni⟩, hall⟩ := h1
    have hall' : ∀ c ∈ s.containers,
        c.imageReady = true ∧ c.taskCreated = false ∧ c.taskRunning = false := by
      intro c hc
      obtain ⟨⟨hi, ht⟩, hr⟩ := hall c hc
      simp only [Bool.not_eq_true'] at ht hr
      exact ⟨hi, ht, hr⟩
    split at h
    · cases h
    · split at h
      · rename_i hst
        simp only [beq_iff_eq] at hst
        exact ⟨hnet, hcni, hall', Or.inl hst⟩
      · simp only [Bool.and_eq_true, beq_iff_eq] at h
        exact ⟨hnet, hcni, hall', Or.inr h.1.1.1⟩

private theorem step_preserves_startRequested (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .startRequested) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i hcond
    simp only [Bool.not_eq_true, Bool.or_eq_false_iff, bne_eq_false_iff_eq,
      beq_eq_false_iff_ne] at hcond
    obtain ⟨⟨hph, _⟩, _⟩ := hcond
    have hwfInit := h.2
    simp only [hph] at hwfInit
    obtain ⟨hemp, _, hnoEx⟩ := hwfInit
    have hallEmp : ∀ c ∈ s.containers, c.resourcesEmpty = true := by
      simp only [resourcesEmpty, Bool.and_eq_true, List.all_eq_true] at hemp
      exact hemp.2
    refine ⟨hierarchy_congr h.1 rfl rfl rfl, rfl, ?_, ?_⟩
    · intro c hc
      have htf := (resourcesEmpty_slot_fields (hallEmp c hc)).2.2.1
      exact ⟨fun ht => (by rw [htf] at ht; cases ht), hnoEx c hc⟩
    · have h1 := h.1.1
      have h2 := h.1.2.1
      obtain ⟨c, hc⟩ := exists_mem_of_length_pos (l := s.containers) (by omega)
      exact ⟨c, hc, (resourcesEmpty_slot_fields (hallEmp c hc)).2.2.1⟩

private theorem step_preserves_stopRequested (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .stopRequested) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  cases hph : s.phase <;> simp only
  · have hwfInit := h.2
    simp only [hph] at hwfInit
    exact ⟨hierarchy_congr h.1 rfl rfl rfl, hwfInit.1, rfl⟩
  · split
    · rename_i hemp
      exact ⟨hierarchy_congr h.1 rfl rfl rfl, hemp, rfl⟩
    · rename_i hne
      simp only [Bool.not_eq_true] at hne
      have hnet := netnsCreated_of_not_resourcesEmpty h.1 hne
      exact ⟨hierarchy_congr (clearUncreatedImages_hierarchy h.1) rfl rfl rfl, rfl, hnet⟩
  · have hwfRun := h.2
    simp only [hph] at hwfRun
    obtain ⟨⟨c, hc, hrun⟩, _⟩ := hwfRun
    have hs := h.1.2.2.1 c hc
    have hnet : s.netnsCreated = true :=
      (hs.2.2.2.2.2 (hs.2.2.2.2.1 (hs.2.2.2.1 (hs.2.2.1 hrun)))).1
    exact ⟨hierarchy_congr h.1 rfl rfl rfl, rfl, hnet⟩
  · have hwfBo := h.2
    simp only [hph] at hwfBo
    have h1 := h.1.1
    have h2 := h.1.2.1
    obtain ⟨c, hc⟩ := exists_mem_of_length_pos (l := s.containers) (by omega)
    have hnet : s.netnsCreated = true := ((h.1.2.2.1 c hc).2.2.2.2.2 (hwfBo.2 c hc)).1
    exact ⟨hierarchy_congr (clearUncreatedImages_hierarchy h.1) rfl rfl rfl, rfl, hnet⟩
  · exact h
  · exact h
  · simp only [hph, isTerminalPhase] at hnt; cases hnt
  · simp only [hph, isTerminalPhase] at hnt; cases hnt

private theorem step_preserves_netnsCreated (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .netnsCreated) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i hcond
    simp only [Bool.not_eq_true, Bool.or_eq_false_iff, bne_eq_false_iff_eq,
      Bool.not_eq_false'] at hcond
    obtain ⟨hph, _⟩ := hcond
    obtain ⟨hcnt, hlen, hslots, hle, _⟩ := h.1
    have hHier : Hierarchy spec { s with netnsCreated := true } := by
      refine ⟨hcnt, hlen, ?_, hle, fun _ => rfl⟩
      intro c hc
      obtain ⟨hk, hs, hr, ht, hcon, hi⟩ := hslots c hc
      exact ⟨hk, hs, hr, ht, hcon, fun himg => ⟨rfl, (hi himg).2⟩⟩
    have hwfSt := h.2
    simp only [hph] at hwfSt
    refine ⟨hHier, ?_⟩
    simp only [hph]
    exact hwfSt

private theorem step_preserves_netnsCreateFailed (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .netnsCreateFailed) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i hcond
    simp only [Bool.not_eq_true, Bool.or_eq_false_iff, bne_eq_false_iff_eq,
      Bool.not_eq_false'] at hcond
    exact ⟨hierarchy_congr h.1 rfl rfl rfl, hcond.2, rfl⟩

private theorem step_preserves_cniAdded (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .cniAdded) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i h1
    split
    · exact h
    · rename_i h2
      simp only [Bool.not_eq_true, Bool.or_eq_false_iff, bne_eq_false_iff_eq,
        Bool.not_eq_false', List.all_eq_true] at h1
      simp only [Bool.not_eq_true, Bool.or_eq_false_iff, decide_eq_false_iff_not,
        bne_eq_false_iff_eq] at h2
      obtain ⟨⟨hph, hnet⟩, hallEmp⟩ := h1
      obtain ⟨hge, _⟩ := h2
      obtain ⟨hcnt, hlen, _, _, _⟩ := h.1
      have hHier : Hierarchy spec { s with cniAdded := s.cniAdded + 1 } :=
        ⟨hcnt, hlen, fun c hc => slotHierarchy_of_resourcesEmpty (hallEmp c hc),
         show s.cniAdded + 1 ≤ spec.cniCount by omega, fun _ => hnet⟩
      have hwfSt := h.2
      simp only [hph] at hwfSt
      refine ⟨hHier, ?_⟩
      simp only [hph]
      exact hwfSt

private theorem step_preserves_cniAddFailed (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .cniAddFailed) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i h1
    split
    · exact h
    · rename_i h2
      simp only [Bool.not_eq_true, Bool.or_eq_false_iff, bne_eq_false_iff_eq,
        Bool.not_eq_false', List.all_eq_true] at h1
      simp only [Bool.not_eq_true, Bool.or_eq_false_iff, decide_eq_false_iff_not,
        bne_eq_false_iff_eq] at h2
      obtain ⟨⟨_, hnet⟩, hallEmp⟩ := h1
      obtain ⟨hge, _⟩ := h2
      obtain ⟨hcnt, hlen, _, _, _⟩ := h.1
      have hHier : Hierarchy spec
          { s with cniAdded := s.cniAdded + 1, failed := true, desiredRunning := false,
                   phase := .rollingBack } :=
        ⟨hcnt, hlen, fun c hc => slotHierarchy_of_resourcesEmpty (hallEmp c hc),
         show s.cniAdded + 1 ≤ spec.cniCount by omega, fun _ => hnet⟩
      exact ⟨hHier, rfl, hnet⟩

private theorem step_preserves_imageReady (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .imageReady) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i h1
    split
    · exact h
    · simp only [Bool.not_eq_true, Bool.or_eq_false_iff, bne_eq_false_iff_eq,
        Bool.not_eq_false', List.all_eq_true, Bool.and_eq_true] at h1
      obtain ⟨⟨⟨hph, hnet⟩, hcni⟩, hall⟩ := h1
      obtain ⟨hcnt, hlen, hslots, hle, hpos⟩ := h.1
      have hwfSt := h.2
      simp only [hph] at hwfSt
      obtain ⟨hdes, hstSlots, _⟩ := hwfSt
      let f : ContainerSlot → ContainerSlot := fun c => { c with imageReady := true }
      have hHier : Hierarchy spec { s with containers := updateSlot s.containers ev.containerIndex f } := by
        refine ⟨hcnt, by rw [updateSlot_length, hlen], ?_, hle, hpos⟩
        intro c' hc'
        rcases mem_updateSlot hc' with hmem | ⟨c, hget, rfl⟩
        · exact hslots c' hmem
        · obtain ⟨hk, hs, hr, ht, _, _⟩ := hslots c (List.mem_of_getElem? hget)
          exact ⟨hk, hs, hr, ht, fun _ => rfl, fun _ => ⟨hnet, hcni⟩⟩
      refine ⟨hHier, ?_⟩
      simp only [hph]
      refine ⟨hdes, ?_, ?_⟩
      · intro c' hc'
        rcases mem_updateSlot hc' with hmem | ⟨c, hget, rfl⟩
        · exact hstSlots c' hmem
        · exact hstSlots c (List.mem_of_getElem? hget)
      · obtain ⟨c', hc'⟩ := exists_mem_of_length_pos
          (l := updateSlot s.containers ev.containerIndex f)
          (by rw [updateSlot_length, hlen]; omega)
        refine ⟨c', hc', ?_⟩
        rcases mem_updateSlot hc' with hmem | ⟨c, hget, rfl⟩
        · have ht := (hall c' hmem).1.2; simp at ht; exact ht
        · have ht := (hall c (List.mem_of_getElem? hget)).1.2; simp at ht; exact ht

private theorem step_preserves_imageFailed (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .imageFailed) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i h1
    split
    · exact h
    · simp only [Bool.not_eq_true, Bool.or_eq_false_iff, bne_eq_false_iff_eq,
        Bool.not_eq_false'] at h1
      exact ⟨hierarchy_congr (clearUncreatedImages_hierarchy h.1) rfl rfl rfl, rfl, h1.1.1.2⟩

private theorem step_preserves_containerCreated (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .containerCreated) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i hcan
    simp only [Bool.not_eq_true, Bool.not_eq_false'] at hcan
    obtain ⟨hnet, hcni, hall, hphOr⟩ := canCreateContainer_true hcan
    obtain ⟨hcnt, hlen, hslots, hle, hpos⟩ := h.1
    let g : ContainerSlot → ContainerSlot := fun c => { c with containerCreated := true }
    rcases hphOr with hph | hph
    · have hnb : (s.phase == .backoff) = false := by simp [hph]
      simp only [hnb, Bool.false_eq_true, ↓reduceIte]
      have hwfSt := h.2
      simp only [hph] at hwfSt
      obtain ⟨hdes, hstSlots, _⟩ := hwfSt
      have hHier : Hierarchy spec
          { s with containers := updateSlot s.containers ev.containerIndex g, phase := .starting } := by
        refine ⟨hcnt, by rw [updateSlot_length, hlen], ?_, hle, hpos⟩
        intro c' hc'
        rcases mem_updateSlot hc' with hmem | ⟨c, hget, rfl⟩
        · exact hslots c' hmem
        · have hc := List.mem_of_getElem? hget
          obtain ⟨hk, hs, hr, _, _, hi⟩ := hslots c hc
          exact ⟨hk, hs, hr, fun _ => rfl, fun _ => (hall c hc).1, hi⟩
      refine ⟨hHier, hdes, ?_, ?_⟩
      · intro c' hc'
        rcases mem_updateSlot hc' with hmem | ⟨c, hget, rfl⟩
        · exact hstSlots c' hmem
        · exact hstSlots c (List.mem_of_getElem? hget)
      · obtain ⟨c', hc'⟩ := exists_mem_of_length_pos
          (l := updateSlot s.containers ev.containerIndex g)
          (by rw [updateSlot_length, hlen]; omega)
        refine ⟨c', hc', ?_⟩
        rcases mem_updateSlot hc' with hmem | ⟨c, hget, rfl⟩
        · exact (hall c' hmem).2.1
        · exact (hall c (List.mem_of_getElem? hget)).2.1
    · have hbo : (s.phase == .backoff) = true := by simp [hph]
      simp only [hbo, ↓reduceIte]
      have hwfBo := h.2
      simp only [hph] at hwfBo
      obtain ⟨hdes, _⟩ := hwfBo
      let reset : ContainerSlot → ContainerSlot := fun c =>
        { c with hasExited := false, lastExitCode := 0 }
      have hHier : Hierarchy spec
          { s with containers := updateSlot (s.containers.map reset) ev.containerIndex g,
                   phase := .starting } := by
        refine ⟨hcnt, by rw [updateSlot_length, List.length_map, hlen], ?_, hle, hpos⟩
        intro c' hc'
        rcases mem_updateSlot hc' with hmem | ⟨c, hget, rfl⟩
        · simp only [List.mem_map] at hmem
          obtain ⟨c0, hc0, rfl⟩ := hmem
          exact hslots c0 hc0
        · have hmem := List.mem_of_getElem? hget
          simp only [List.mem_map] at hmem
          obtain ⟨c0, hc0, rfl⟩ := hmem
          obtain ⟨hk, hs, hr, _, _, hi⟩ := hslots c0 hc0
          exact ⟨hk, hs, hr, fun _ => rfl, fun _ => (hall c0 hc0).1, hi⟩
      refine ⟨hHier, hdes, ?_, ?_⟩
      · intro c' hc'
        rcases mem_updateSlot hc' with hmem | ⟨c, hget, rfl⟩
        · simp only [List.mem_map] at hmem
          obtain ⟨c0, hc0, rfl⟩ := hmem
          have htf := (hall c0 hc0).2.1
          exact ⟨fun ht => (by rw [htf] at ht; cases ht), rfl⟩
        · have hmem := List.mem_of_getElem? hget
          simp only [List.mem_map] at hmem
          obtain ⟨c0, hc0, rfl⟩ := hmem
          have htf := (hall c0 hc0).2.1
          exact ⟨fun ht => (by rw [htf] at ht; cases ht), rfl⟩
      · obtain ⟨c', hc'⟩ := exists_mem_of_length_pos
          (l := updateSlot (s.containers.map reset) ev.containerIndex g)
          (by rw [updateSlot_length, List.length_map, hlen]; omega)
        refine ⟨c', hc', ?_⟩
        rcases mem_updateSlot hc' with hmem | ⟨c, hget, rfl⟩
        · simp only [List.mem_map] at hmem
          obtain ⟨c0, hc0, rfl⟩ := hmem
          exact (hall c0 hc0).2.1
        · have hmem := List.mem_of_getElem? hget
          simp only [List.mem_map] at hmem
          obtain ⟨c0, hc0, rfl⟩ := hmem
          exact (hall c0 hc0).2.1

private theorem step_preserves_containerCreateFailed (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .containerCreateFailed) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i hcan
    simp only [Bool.not_eq_true, Bool.not_eq_false'] at hcan
    obtain ⟨hnet, _, _, _⟩ := canCreateContainer_true hcan
    exact ⟨hierarchy_congr (clearUncreatedImages_hierarchy h.1) rfl rfl rfl, rfl, hnet⟩

private theorem exists_false_of_all_false {α : Type} {p : α → Bool} :
    ∀ {l : List α}, l.all p = false → ∃ x ∈ l, p x = false
  | [], h => by simp at h
  | a :: rest, h => by
    simp only [List.all_cons, Bool.and_eq_false_iff] at h
    rcases h with ha | hrest
    · exact ⟨a, List.Mem.head _, ha⟩
    · obtain ⟨x, hx, hpx⟩ := exists_false_of_all_false hrest
      exact ⟨x, List.mem_cons_of_mem a hx, hpx⟩

private theorem step_preserves_termSent (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .termSent) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i htb
    split
    · exact h
    · split
      · exact h
      · rename_i c hget
        split
        · exact h
        · rename_i hcond
          simp only [Bool.not_eq_true, Bool.or_eq_false_iff, Bool.not_eq_false'] at hcond
          obtain ⟨hrun, _⟩ := hcond
          obtain ⟨hcnt, hlen, hslots, hle, hpos⟩ := h.1
          let f : ContainerSlot → ContainerSlot := fun slot =>
            { slot with stopSent := true, stopSentAtMs := ev.nowMs }
          have hHier : Hierarchy spec
              { s with containers := updateSlot s.containers ev.containerIndex f } := by
            refine ⟨hcnt, by rw [updateSlot_length, hlen], ?_, hle, hpos⟩
            intro c' hc'
            rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
            · exact hslots c' hmem
            · rw [hget] at hget0; cases hget0
              obtain ⟨_, _, hr, ht, hcon, hi⟩ := hslots c (List.mem_of_getElem? hget)
              exact ⟨fun _ => rfl, fun _ => hr hrun, hr, ht, hcon, hi⟩
          refine ⟨hHier, ?_⟩
          have hwfPh := h.2
          cases hph : s.phase <;> simp only [hph, isTeardownOrBackoff] at htb hwfPh ⊢
          · exact absurd rfl htb
          · exact absurd rfl htb
          · exact absurd rfl htb
          · refine ⟨hwfPh.1, ?_⟩
            intro c' hc'
            rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
            · exact hwfPh.2 c' hmem
            · exact hwfPh.2 c0 (List.mem_of_getElem? hget0)
          · exact hwfPh
          · exact hwfPh
          · exact absurd rfl htb
          · exact absurd rfl htb

private theorem step_preserves_killSent (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .killSent) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i htb
    split
    · exact h
    · split
      · exact h
      · rename_i c hget
        split
        · exact h
        · rename_i hcond
          split
          · exact h
          · simp only [Bool.not_eq_true, Bool.or_eq_false_iff, Bool.not_eq_false'] at hcond
            obtain ⟨⟨_, hstopSent⟩, _⟩ := hcond
            obtain ⟨hcnt, hlen, hslots, hle, hpos⟩ := h.1
            let f : ContainerSlot → ContainerSlot := fun slot => { slot with killSent := true }
            have hHier : Hierarchy spec
                { s with containers := updateSlot s.containers ev.containerIndex f } := by
              refine ⟨hcnt, by rw [updateSlot_length, hlen], ?_, hle, hpos⟩
              intro c' hc'
              rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
              · exact hslots c' hmem
              · rw [hget] at hget0; cases hget0
                obtain ⟨_, hs, hr, ht, hcon, hi⟩ := hslots c (List.mem_of_getElem? hget)
                exact ⟨fun _ => hstopSent, hs, hr, ht, hcon, hi⟩
            refine ⟨hHier, ?_⟩
            have hwfPh := h.2
            cases hph : s.phase <;> simp only [hph, isTeardownOrBackoff] at htb hwfPh ⊢
            · exact absurd rfl htb
            · exact absurd rfl htb
            · exact absurd rfl htb
            · refine ⟨hwfPh.1, ?_⟩
              intro c' hc'
              rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
              · exact hwfPh.2 c' hmem
              · exact hwfPh.2 c0 (List.mem_of_getElem? hget0)
            · exact hwfPh
            · exact hwfPh
            · exact absurd rfl htb
            · exact absurd rfl htb

private theorem step_preserves_cniDeleted (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .cniDeleted) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i htd
    split
    · exact h
    · rename_i hemp
      split
      · exact h
      · simp only [Bool.not_eq_true, Bool.not_eq_false', List.all_eq_true] at hemp
        obtain ⟨hcnt, hlen, _, hle, hpos⟩ := h.1
        have hHier : Hierarchy spec
            { s with
              cniAdded := s.cniAdded - 1
              cleanupErrors := if ev.ok then s.cleanupErrors else s.cleanupErrors + 1 } :=
          ⟨hcnt, hlen, fun c hc => slotHierarchy_of_resourcesEmpty (hemp c hc),
           show s.cniAdded - 1 ≤ spec.cniCount by omega,
           fun hp => hpos (by dsimp only at hp; omega)⟩
        refine ⟨hHier, ?_⟩
        have hwfPh := h.2
        cases hph : s.phase <;> simp only [hph, isTeardownPhase] at htd hwfPh ⊢
        · exact absurd rfl htd
        · exact absurd rfl htd
        · exact absurd rfl htd
        · exact absurd rfl htd
        · exact hwfPh
        · exact hwfPh
        · exact absurd rfl htd
        · exact absurd rfl htd

private theorem step_preserves_netnsRemoved (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .netnsRemoved) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i htd
    split
    · exact h
    · rename_i hemp
      split
      · exact h
      · rename_i hcni
        simp only [Bool.not_eq_true, Bool.not_eq_false'] at hemp
        have hallEmp : ∀ c ∈ s.containers, c.resourcesEmpty = true := List.all_eq_true.mp hemp
        simp only [Bool.not_eq_true, Bool.or_eq_false_iff, bne_eq_false_iff_eq,
          Bool.not_eq_false'] at hcni
        obtain ⟨hcni0, _⟩ := hcni
        obtain ⟨hcnt, hlen, _, hle, _⟩ := h.1
        have hHier : Hierarchy spec
            { s with
              netnsCreated := false
              cleanupErrors := if ev.ok then s.cleanupErrors else s.cleanupErrors + 1
              phase := .stopped } :=
          ⟨hcnt, hlen, fun c hc => slotHierarchy_of_resourcesEmpty (hallEmp c hc),
           hle, fun hp => by dsimp only at hp; omega⟩
        have hdes : s.desiredRunning = false := by
          have hwfPh := h.2
          cases hph : s.phase <;> simp only [hph, isTeardownPhase] at htd hwfPh
          · exact absurd rfl htd
          · exact absurd rfl htd
          · exact absurd rfl htd
          · exact absurd rfl htd
          · exact hwfPh.1
          · exact hwfPh.1
          · exact absurd rfl htd
          · exact absurd rfl htd
        refine ⟨hHier, ?_, hdes⟩
        simp [resourcesEmpty, hcni0, hemp]

private theorem step_preserves_taskStarted (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .taskStarted) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i h1
    split
    · exact h
    · split
      · exact h
      · rename_i c hget
        split
        · exact h
        · simp only [Bool.not_eq_true, Bool.or_eq_false_iff, bne_eq_false_iff_eq,
            Bool.not_eq_false', List.all_eq_true] at h1
          obtain ⟨hph, hallCC⟩ := h1
          obtain ⟨hcnt, hlen, hslots, hle, hpos⟩ := h.1
          have hwfSt := h.2
          simp only [hph] at hwfSt
          obtain ⟨hdes, hstSlots, _⟩ := hwfSt
          let f : ContainerSlot → ContainerSlot := fun slot =>
            { slot with taskCreated := true, taskRunning := true }
          let cs' := updateSlot s.containers ev.containerIndex f
          have hHierCs' : Hierarchy spec { s with containers := cs' } := by
            refine ⟨hcnt, by rw [updateSlot_length, hlen], ?_, hle, hpos⟩
            intro c' hc'
            rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
            · exact hslots c' hmem
            · have hc0 := List.mem_of_getElem? hget0
              obtain ⟨hk, _, _, _, hcon, hi⟩ := hslots c0 hc0
              exact ⟨hk, fun _ => rfl, fun _ => rfl, fun _ => hallCC c0 hc0, hcon, hi⟩
          split
          · rename_i hallTC
            have hallTC' : ∀ x ∈ cs', x.taskCreated = true := List.all_eq_true.mp hallTC
            refine ⟨hierarchy_congr hHierCs' rfl rfl rfl, ?_, ?_⟩
            · exact ⟨f c, mem_of_updateSlot_at hget, rfl⟩
            · intro x hx
              have htc := hallTC' x hx
              refine ⟨htc, ?_⟩
              intro hnr
              rcases mem_updateSlot hx with hmem | ⟨c0, _, rfl⟩
              · have hrun := (hstSlots x hmem).1 htc
                rw [hrun] at hnr; cases hnr
              · cases hnr
          · rename_i hnotAll
            simp only [Bool.not_eq_true] at hnotAll
            refine ⟨hHierCs', ?_⟩
            simp only [hph]
            refine ⟨hdes, ?_, ?_⟩
            · intro x hx
              rcases mem_updateSlot hx with hmem | ⟨c0, hget0, rfl⟩
              · exact hstSlots x hmem
              · exact ⟨fun _ => rfl, (hstSlots c0 (List.mem_of_getElem? hget0)).2⟩
            · exact exists_false_of_all_false hnotAll

private theorem step_preserves_taskStartFailed (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .taskStartFailed) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i h1
    split
    · exact h
    · split
      · exact h
      · rename_i c hget
        split
        · exact h
        · simp only [Bool.not_eq_true, Bool.or_eq_false_iff, bne_eq_false_iff_eq,
            Bool.not_eq_false', List.all_eq_true] at h1
          obtain ⟨_, hallCC⟩ := h1
          have hc := List.mem_of_getElem? hget
          have hs := h.1.2.2.1 c hc
          have hnet : s.netnsCreated = true := (hs.2.2.2.2.2 (hs.2.2.2.2.1 (hallCC c hc))).1
          split
          · obtain ⟨hcnt, hlen, hslots, hle, hpos⟩ := h.1
            let f : ContainerSlot → ContainerSlot := fun slot => { slot with taskCreated := true }
            have hHier : Hierarchy spec
                { s with
                  containers := updateSlot s.containers ev.containerIndex f
                  failed := true
                  desiredRunning := false
                  phase := .rollingBack } := by
              refine ⟨hcnt, by rw [updateSlot_length, hlen], ?_, hle, hpos⟩
              intro c' hc'
              rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
              · exact hslots c' hmem
              · have hc0 := List.mem_of_getElem? hget0
                obtain ⟨hk, _, _, _, hcon, hi⟩ := hslots c0 hc0
                exact ⟨hk, fun _ => rfl, fun _ => rfl, fun _ => hallCC c0 hc0, hcon, hi⟩
            exact ⟨hHier, rfl, hnet⟩
          · exact ⟨hierarchy_congr h.1 rfl rfl rfl, rfl, hnet⟩

private theorem step_preserves_taskDeleted (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .taskDeleted) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i htb
    split
    · exact h
    · rename_i hnoRun
      split
      · exact h
      · rename_i hlast
        have hallNR : ∀ c ∈ s.containers, c.taskRunning = false := by
          intro c hc
          cases hr : c.taskRunning
          · rfl
          · exfalso
            exact hnoRun (List.any_eq_true.mpr ⟨c, hc, hr⟩)
        obtain ⟨hcnt, hlen, hslots, hle, hpos⟩ := h.1
        split
        · let f : ContainerSlot → ContainerSlot := fun slot =>
            { slot with
              taskCreated := false
              stopSent := false
              killSent := false
              taskDeleteAttempts := 0
              taskDeleteRetryAtMs := 0 }
          have hHier : Hierarchy spec
              { s with containers := updateSlot s.containers ev.containerIndex f } := by
            refine ⟨hcnt, by rw [updateSlot_length, hlen], ?_, hle, hpos⟩
            intro c' hc'
            rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
            · exact hslots c' hmem
            · have hc0 := List.mem_of_getElem? hget0
              obtain ⟨_, _, _, _, hcon, hi⟩ := hslots c0 hc0
              have hnr := hallNR c0 hc0
              refine ⟨?_, ?_, ?_, ?_, hcon, hi⟩
              · intro h1; cases h1
              · intro h1; cases h1
              · intro h1; rw [hnr] at h1; cases h1
              · intro h1; cases h1
          refine ⟨hHier, ?_⟩
          have hwfPh := h.2
          cases hph : s.phase <;> simp only [hph, isTeardownOrBackoff] at htb hwfPh ⊢
          · exact absurd rfl htb
          · exact absurd rfl htb
          · exact absurd rfl htb
          · refine ⟨hwfPh.1, ?_⟩
            intro c' hc'
            rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
            · exact hwfPh.2 c' hmem
            · exact hwfPh.2 c0 (List.mem_of_getElem? hget0)
          · exact hwfPh
          · exact hwfPh
          · exact absurd rfl htb
          · exact absurd rfl htb
        · split
          · exact h
          · rename_i c hget
            split
            · let f : ContainerSlot → ContainerSlot := fun slot =>
                { slot with
                  taskDeleteAttempts := c.taskDeleteAttempts + 1
                  taskDeleteRetryAtMs := ev.nowMs +
                    backoffMs spec.effectiveDeleteTaskBackoffBaseMs
                      spec.effectiveDeleteTaskBackoffMaxMs c.taskDeleteAttempts }
              have hHier : Hierarchy spec
                  { s with
                    containers := updateSlot s.containers ev.containerIndex f
                    cleanupErrors := s.cleanupErrors + 1 } := by
                refine ⟨hcnt, by rw [updateSlot_length, hlen], ?_, hle, hpos⟩
                intro c' hc'
                rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
                · exact hslots c' hmem
                · exact hslots c0 (List.mem_of_getElem? hget0)
              refine ⟨hHier, ?_⟩
              have hwfPh := h.2
              cases hph : s.phase <;> simp only [hph, isTeardownOrBackoff] at htb hwfPh ⊢
              · exact absurd rfl htb
              · exact absurd rfl htb
              · exact absurd rfl htb
              · refine ⟨hwfPh.1, ?_⟩
                intro c' hc'
                rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
                · exact hwfPh.2 c' hmem
                · exact hwfPh.2 c0 (List.mem_of_getElem? hget0)
              · exact hwfPh
              · exact hwfPh
              · exact absurd rfl htb
              · exact absurd rfl htb
            · simp only [Bool.not_eq_true, bne_eq_false_iff_eq] at hlast
              obtain ⟨⟨cLast, hgetLast, htcLast⟩, _⟩ := findLastIdx_some hlast
              rw [hget] at hgetLast
              cases hgetLast
              have hcMem := List.mem_of_getElem? hget
              have hs := hslots c hcMem
              have hnet : s.netnsCreated = true :=
                (hs.2.2.2.2.2 (hs.2.2.2.2.1 (hs.2.2.2.1 htcLast))).1
              let f : ContainerSlot → ContainerSlot := fun slot =>
                { slot with
                  taskDeleteAttempts := c.taskDeleteAttempts + 1
                  taskDeleteRetryAtMs := 0 }
              have hHier : Hierarchy spec
                  { s with
                    containers := updateSlot s.containers ev.containerIndex f
                    cleanupErrors := s.cleanupErrors + 1
                    failed := true
                    desiredRunning := false
                    phase := .teardownFailed } := by
                refine ⟨hcnt, by rw [updateSlot_length, hlen], ?_, hle, hpos⟩
                intro c' hc'
                rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
                · exact hslots c' hmem
                · exact hslots c0 (List.mem_of_getElem? hget0)
              refine ⟨hHier, rfl, rfl, hnet, ?_, ?_⟩
              · intro c' hc'
                rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
                · exact hallNR c' hmem
                · exact hallNR c0 (List.mem_of_getElem? hget0)
              · exact ⟨f c, mem_of_updateSlot_at hget, htcLast⟩

private theorem step_preserves_containerDeleted (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .containerDeleted) :
    WellFormed spec (applyEvent spec s ev) := by
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind]
  split
  · exact h
  · rename_i htb
    split
    · exact h
    · rename_i hnoTask
      split
      · exact h
      · have hallNT : ∀ c ∈ s.containers, c.taskRunning = false ∧ c.taskCreated = false := by
          intro c hc
          constructor
          · cases hr : c.taskRunning
            · rfl
            · exfalso
              exact hnoTask (List.any_eq_true.mpr ⟨c, hc, by simp [hr]⟩)
          · cases ht : c.taskCreated
            · rfl
            · exfalso
              exact hnoTask (List.any_eq_true.mpr ⟨c, hc, by simp [ht]⟩)
        obtain ⟨hcnt, hlen, hslots, hle, hpos⟩ := h.1
        let f : ContainerSlot → ContainerSlot := fun slot =>
          { slot with
            containerCreated := false
            imageReady := if isTeardownPhase s.phase then false else slot.imageReady }
        have hHier : Hierarchy spec
            { s with
              containers := updateSlot s.containers ev.containerIndex f
              cleanupErrors := if ev.ok then s.cleanupErrors else s.cleanupErrors + 1 } := by
          refine ⟨hcnt, by rw [updateSlot_length, hlen], ?_, hle, hpos⟩
          intro c' hc'
          rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
          · exact hslots c' hmem
          · have hc0 := List.mem_of_getElem? hget0
            obtain ⟨hk, hs, _, _, _, hi⟩ := hslots c0 hc0
            obtain ⟨hnr, hnt⟩ := hallNT c0 hc0
            have hnsent : c0.stopSent = false := by
              cases h' : c0.stopSent
              · rfl
              · have := hs h'; rw [hnt] at this; cases this
            have hnk : c0.killSent = false := by
              cases h' : c0.killSent
              · rfl
              · have := hk h'; rw [hnsent] at this; cases this
            refine ⟨?_, ?_, ?_, ?_, ?_, ?_⟩
            · intro h1; rw [hnk] at h1; cases h1
            · intro h1; rw [hnsent] at h1; cases h1
            · intro h1; rw [hnr] at h1; cases h1
            · intro h1; rw [hnt] at h1; cases h1
            · intro h1; cases h1
            · intro himg
              simp only [f] at himg
              cases htd : isTeardownPhase s.phase
              · simp only [htd, Bool.false_eq_true, ↓reduceIte] at himg
                exact hi himg
              · simp only [htd, ↓reduceIte] at himg
                cases himg
        refine ⟨hHier, ?_⟩
        have hwfPh := h.2
        cases hph : s.phase <;> simp only [hph, isTeardownOrBackoff] at htb hwfPh ⊢
        · exact absurd rfl htb
        · exact absurd rfl htb
        · exact absurd rfl htb
        · refine ⟨hwfPh.1, ?_⟩
          intro c' hc'
          rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
          · exact hwfPh.2 c' hmem
          · simp only [isTeardownPhase, Bool.false_eq_true, ↓reduceIte]
            exact hwfPh.2 c0 (List.mem_of_getElem? hget0)
        · exact hwfPh
        · exact hwfPh
        · exact absurd rfl htb
        · exact absurd rfl htb

private theorem taskExited_hierarchy (spec : Spec) (s : State) (idx exitCode : Nat)
    (hh : Hierarchy spec s) :
    let f : ContainerSlot → ContainerSlot := fun slot =>
      { slot with taskRunning := false, hasExited := true, lastExitCode := exitCode }
    Hierarchy spec { s with containers := updateSlot s.containers idx f } := by
  intro f
  obtain ⟨hcnt, hlen, hslots, hle, hpos⟩ := hh
  refine ⟨hcnt, by rw [updateSlot_length, hlen], ?_, hle, hpos⟩
  intro c' hc'
  rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
  · exact hslots c' hmem
  · obtain ⟨hk, hs, _, ht, hcon, hi⟩ := hslots c0 (List.mem_of_getElem? hget0)
    refine ⟨hk, hs, ?_, ht, hcon, hi⟩
    intro h1
    cases h1

private theorem taskExited_netnsCreated {spec : Spec} {s : State} {idx : Nat} {c : ContainerSlot}
    (hh : Hierarchy spec s)
    (hget : s.containers[idx]? = some c)
    (hrun : c.taskRunning = true) :
    s.netnsCreated = true := by
  have hs := hh.2.2.1 c (List.mem_of_getElem? hget)
  exact (hs.2.2.2.2.2 (hs.2.2.2.2.1 (hs.2.2.2.1 (hs.2.2.1 hrun)))).1

private theorem step_preserves_taskExited_starting (spec : Spec) (s : State) (ev : Event)
    (c : ContainerSlot)
    (h : WellFormed spec s) (hph : s.phase = .starting)
    (hget : s.containers[ev.containerIndex]? = some c)
    (hrun : c.taskRunning = true)
    (hkind : ev.kind = .taskExited) :
    WellFormed spec (applyEvent spec s ev) := by
  have hnt : isTerminalPhase s.phase = false := by simp [hph, isTerminalPhase]
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind, hget, hrun, Bool.not_true]
  simp only [hph]
  have hHier := taskExited_hierarchy spec s ev.containerIndex ev.exitCode h.1
  have hnet := taskExited_netnsCreated h.1 hget hrun
  exact ⟨hierarchy_congr (clearUncreatedImages_hierarchy hHier) rfl rfl rfl, rfl, hnet⟩

private theorem step_preserves_taskExited_running (spec : Spec) (s : State) (ev : Event)
    (c : ContainerSlot)
    (h : WellFormed spec s) (hph : s.phase = .running)
    (hget : s.containers[ev.containerIndex]? = some c)
    (hrun : c.taskRunning = true)
    (hkind : ev.kind = .taskExited) :
    WellFormed spec (applyEvent spec s ev) := by
  have hnt : isTerminalPhase s.phase = false := by simp [hph, isTerminalPhase]
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind, hget, hrun, Bool.not_true]
  simp only [hph]
  have hHier := taskExited_hierarchy spec s ev.containerIndex ev.exitCode h.1
  have hnet := taskExited_netnsCreated h.1 hget hrun
  have hwfRun := h.2
  simp only [hph] at hwfRun
  obtain ⟨_, hrunSlots⟩ := hwfRun
  split
  · rename_i hre
    simp only [Bool.and_eq_true] at hre
    refine ⟨hierarchy_congr hHier rfl rfl rfl, hre.1, ?_⟩
    intro c' hc'
    rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
    · have hs := h.1.2.2.1 c' hmem
      exact hs.2.2.2.2.1 (hs.2.2.2.1 (hrunSlots c' hmem).1)
    · have hc0 := List.mem_of_getElem? hget0
      have hs := h.1.2.2.1 c0 hc0
      exact hs.2.2.2.2.1 (hs.2.2.2.1 (hrunSlots c0 hc0).1)
  · split
    · exact ⟨hierarchy_congr hHier rfl rfl rfl, rfl, hnet⟩
    · rename_i hne0
      simp only [Bool.not_eq_true, bne_eq_false_iff_eq] at hne0
      split
      · rename_i hany
        refine ⟨hHier, List.any_eq_true.mp hany, ?_⟩
        intro c' hc'
        rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
        · exact hrunSlots c' hmem
        · refine ⟨(hrunSlots c0 (List.mem_of_getElem? hget0)).1, ?_⟩
          intro _
          exact ⟨rfl, hne0⟩
      · exact ⟨hierarchy_congr hHier rfl rfl rfl, rfl, hnet⟩

private theorem step_preserves_taskExited_backoff (spec : Spec) (s : State) (ev : Event)
    (c : ContainerSlot)
    (h : WellFormed spec s) (hph : s.phase = .backoff)
    (hget : s.containers[ev.containerIndex]? = some c)
    (hrun : c.taskRunning = true)
    (hkind : ev.kind = .taskExited) :
    WellFormed spec (applyEvent spec s ev) := by
  have hnt : isTerminalPhase s.phase = false := by simp [hph, isTerminalPhase]
  simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind, hget, hrun, Bool.not_true]
  simp only [hph]
  have hHier := taskExited_hierarchy spec s ev.containerIndex ev.exitCode h.1
  have hwfBo := h.2
  simp only [hph] at hwfBo
  obtain ⟨hdes, hallImg⟩ := hwfBo
  have hallImg' : ∀ c' ∈ updateSlot s.containers ev.containerIndex (fun slot =>
      { slot with taskRunning := false, hasExited := true, lastExitCode := ev.exitCode }),
      c'.imageReady = true := by
    intro c' hc'
    rcases mem_updateSlot hc' with hmem | ⟨c0, hget0, rfl⟩
    · exact hallImg c' hmem
    · exact hallImg c0 (List.mem_of_getElem? hget0)
  split
  · exact ⟨hHier, hdes, hallImg'⟩
  · split
    · exact ⟨hierarchy_congr hHier rfl rfl rfl, hdes, hallImg'⟩
    · exact ⟨hierarchy_congr hHier rfl rfl rfl, hdes, hallImg'⟩

private theorem step_preserves_taskExited_teardown (spec : Spec) (s : State) (ev : Event)
    (c : ContainerSlot)
    (h : WellFormed spec s) (hph : s.phase = .stopping ∨ s.phase = .rollingBack)
    (hget : s.containers[ev.containerIndex]? = some c)
    (hrun : c.taskRunning = true)
    (hkind : ev.kind = .taskExited) :
    WellFormed spec (applyEvent spec s ev) := by
  have hHier := taskExited_hierarchy spec s ev.containerIndex ev.exitCode h.1
  rcases hph with hph | hph
  · have hnt : isTerminalPhase s.phase = false := by simp [hph, isTerminalPhase]
    have hwfTd := h.2
    simp only [hph] at hwfTd
    simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind, hget, hrun, Bool.not_true]
    simp only [hph]
    split
    · exact ⟨hHier, hwfTd⟩
    · split
      · exact ⟨hierarchy_congr hHier rfl rfl rfl, hwfTd⟩
      · exact ⟨hierarchy_congr hHier rfl rfl rfl, hwfTd⟩
  · have hnt : isTerminalPhase s.phase = false := by simp [hph, isTerminalPhase]
    have hwfTd := h.2
    simp only [hph] at hwfTd
    simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind, hget, hrun, Bool.not_true]
    simp only [hph]
    split
    · exact ⟨hHier, hwfTd⟩
    · split
      · exact ⟨hierarchy_congr hHier rfl rfl rfl, hwfTd⟩
      · exact ⟨hierarchy_congr hHier rfl rfl rfl, hwfTd⟩

private theorem step_preserves_taskExited (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) (hnt : isTerminalPhase s.phase = false) (hkind : ev.kind = .taskExited) :
    WellFormed spec (applyEvent spec s ev) := by
  cases hget : s.containers[ev.containerIndex]? with
  | none =>
    simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind, hget]
    exact h
  | some c =>
    cases hrun : c.taskRunning with
    | false =>
      simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind, hget, hrun,
        Bool.not_false, ↓reduceIte]
      exact h
    | true =>
      cases hph : s.phase with
      | init =>
        simp only [applyEvent, hnt, Bool.false_eq_true, ↓reduceIte, hkind, hget, hrun,
          Bool.not_true]
        simp only [hph]
        exact h
      | starting =>
        exact step_preserves_taskExited_starting spec s ev c h hph hget hrun hkind
      | running =>
        exact step_preserves_taskExited_running spec s ev c h hph hget hrun hkind
      | backoff =>
        exact step_preserves_taskExited_backoff spec s ev c h hph hget hrun hkind
      | rollingBack =>
        exact step_preserves_taskExited_teardown spec s ev c h (Or.inr hph) hget hrun hkind
      | stopping =>
        exact step_preserves_taskExited_teardown spec s ev c h (Or.inl hph) hget hrun hkind
      | stopped =>
        simp only [hph, isTerminalPhase] at hnt; cases hnt
      | teardownFailed =>
        simp only [hph, isTerminalPhase] at hnt; cases hnt

theorem step_preserves_hierarchy (spec : Spec) (s : State) (ev : Event)
    (h : WellFormed spec s) :
    WellFormed spec (applyEvent spec s ev) := by
  cases hterm : isTerminalPhase s.phase with
  | true =>
    simp only [applyEvent, hterm, ↓reduceIte]
    exact h
  | false =>
    cases hk : ev.kind
    · exact step_preserves_startRequested spec s ev h hterm hk
    · exact step_preserves_stopRequested spec s ev h hterm hk
    · exact step_preserves_netnsCreated spec s ev h hterm hk
    · exact step_preserves_netnsCreateFailed spec s ev h hterm hk
    · exact step_preserves_cniAdded spec s ev h hterm hk
    · exact step_preserves_cniAddFailed spec s ev h hterm hk
    · exact step_preserves_imageReady spec s ev h hterm hk
    · exact step_preserves_imageFailed spec s ev h hterm hk
    · exact step_preserves_containerCreated spec s ev h hterm hk
    · exact step_preserves_containerCreateFailed spec s ev h hterm hk
    · exact step_preserves_taskStarted spec s ev h hterm hk
    · exact step_preserves_taskStartFailed spec s ev h hterm hk
    · exact step_preserves_termSent spec s ev h hterm hk
    · exact step_preserves_killSent spec s ev h hterm hk
    · exact step_preserves_taskExited spec s ev h hterm hk
    · exact step_preserves_taskDeleted spec s ev h hterm hk
    · exact step_preserves_containerDeleted spec s ev h hterm hk
    · exact step_preserves_cniDeleted spec s ev h hterm hk
    · exact step_preserves_netnsRemoved spec s ev h hterm hk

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
  refine ⟨?_, ?_, ?_, ?_⟩
  · intro h
    cases hph : s.phase <;> simp only [nextStep, hph] at h
    · cases h
    · repeat (split at h; try cases h)
      cases h
    · cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_deleteTask spec _ _ idx nowMs)
        · cases h
      · rename_i hnr
        split at h
        · rename_i i htc
          split at h
          · obtain ⟨rfl, _⟩ := deleteTaskAction_eq_deleteTask h
            obtain ⟨h1, h2⟩ := findLastIdx_some htc
            exact ⟨findLastIdx_none hnr, h1, h2⟩
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_deleteTask spec _ _ idx nowMs)
        · cases h
      · rename_i hnr
        split at h
        · rename_i i htc
          split at h
          · obtain ⟨rfl, _⟩ := deleteTaskAction_eq_deleteTask h
            obtain ⟨h1, h2⟩ := findLastIdx_some htc
            exact ⟨findLastIdx_none hnr, h1, h2⟩
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_deleteTask spec _ _ idx nowMs)
        · cases h
      · rename_i hnr
        split at h
        · rename_i i htc
          split at h
          · obtain ⟨rfl, _⟩ := deleteTaskAction_eq_deleteTask h
            obtain ⟨h1, h2⟩ := findLastIdx_some htc
            exact ⟨findLastIdx_none hnr, h1, h2⟩
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · cases h
    · cases h
  · intro h
    cases hph : s.phase <;> simp only [nextStep, hph] at h
    · cases h
    · repeat (split at h; try cases h)
      cases h
    · cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_deleteContainer spec _ _ idx nowMs)
        · cases h
      · rename_i hnr
        split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_deleteContainer _ _ idx nowMs)
          · cases h
        · rename_i hnt
          split at h
          · rename_i hcon
            cases h
            obtain ⟨h1, h2⟩ := findLastIdx_some hcon
            exact ⟨h1, fun c hc => ⟨findLastIdx_none hnr c hc, findLastIdx_none hnt c hc⟩, h2⟩
          · repeat (split at h; try cases h)
            cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_deleteContainer spec _ _ idx nowMs)
        · cases h
      · rename_i hnr
        split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_deleteContainer _ _ idx nowMs)
          · cases h
        · rename_i hnt
          split at h
          · rename_i hcon
            cases h
            obtain ⟨h1, h2⟩ := findLastIdx_some hcon
            exact ⟨h1, fun c hc => ⟨findLastIdx_none hnr c hc, findLastIdx_none hnt c hc⟩, h2⟩
          · repeat (split at h; try cases h)
            cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_deleteContainer spec _ _ idx nowMs)
        · cases h
      · rename_i hnr
        split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_deleteContainer _ _ idx nowMs)
          · cases h
        · rename_i hnt
          split at h
          · rename_i hcon
            cases h
            obtain ⟨h1, h2⟩ := findLastIdx_some hcon
            exact ⟨h1, fun c hc => ⟨findLastIdx_none hnr c hc, findLastIdx_none hnt c hc⟩, h2⟩
          · repeat (split at h; try cases h)
            cases h
    · cases h
    · cases h
  · intro hev hcond
    simp only [applyEvent, hev]
    split
    · rfl
    · split
      · rfl
      · split
        · rfl
        · split
          · rfl
          · rename_i _ _ hnoRun hlast
            simp only [Bool.not_eq_true, bne_eq_false_iff_eq] at hlast
            rcases hcond with ⟨c, hc, hrun⟩ | hfalse | ⟨j, cj, hgt, hget, htc⟩
            · have hany : s.containers.any (fun c => c.taskRunning) = true :=
                List.any_eq_true.mpr ⟨c, hc, hrun⟩
              exact absurd hany hnoRun
            · obtain ⟨⟨c, hget, htc⟩, _⟩ := findLastIdx_some hlast
              have hf := hfalse c hget
              rw [hf] at htc; cases htc
            · obtain ⟨_, hafter⟩ := findLastIdx_some hlast
              have hf := hafter j cj hgt hget
              rw [hf] at htc; cases htc
  · intro hev hcond
    simp only [applyEvent, hev]
    split
    · rfl
    · split
      · rfl
      · split
        · rfl
        · split
          · rfl
          · rename_i _ _ hnoRT hlast
            simp only [Bool.not_eq_true, bne_eq_false_iff_eq] at hlast
            rcases hcond with ⟨c, hc, hrt⟩ | hfalse | ⟨j, cj, hgt, hget, hcon⟩
            · have hany : s.containers.any (fun c => c.taskRunning || c.taskCreated) = true :=
                List.any_eq_true.mpr ⟨c, hc, by rcases hrt with h1 | h1 <;> simp [h1]⟩
              exact absurd hany hnoRT
            · obtain ⟨⟨c, hget, hcon⟩, _⟩ := findLastIdx_some hlast
              have hf := hfalse c hget
              rw [hf] at hcon; cases hcon
            · obtain ⟨_, hafter⟩ := findLastIdx_some hlast
              have hf := hafter j cj hgt hget
              rw [hf] at hcon; cases hcon

theorem del_cni_reverse_and_safe (spec : Spec) (s : State) (nowMs idx : Nat) (ev : Event) :
    (nextStep spec s nowMs = .delCNI idx →
      (∀ c ∈ s.containers, c.taskRunning = false ∧ c.taskCreated = false ∧
        c.containerCreated = false) ∧
      s.cniAdded > 0 ∧ idx = s.cniAdded - 1) ∧
    (ev.kind = .cniDeleted → applyEvent spec s ev ≠ s →
      (∀ c ∈ s.containers, c.resourcesEmpty = true) ∧
      s.cniAdded > 0 ∧ ev.cniIndex = s.cniAdded - 1 ∧
      (applyEvent spec s ev).cniAdded = s.cniAdded - 1) := by
  constructor
  · intro h
    cases hph : s.phase <;> simp only [nextStep, hph] at h
    · cases h
    · repeat (split at h; try cases h)
      cases h
    · cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_delCNI spec _ _ idx nowMs)
        · cases h
      · split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_delCNI _ _ idx nowMs)
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_delCNI spec _ _ idx nowMs)
        · cases h
      · rename_i hnr
        split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_delCNI _ _ idx nowMs)
          · cases h
        · rename_i hnt
          split at h
          · cases h
          · rename_i hnc
            split at h
            · rename_i hpos
              cases h
              exact ⟨fun c hc => ⟨findLastIdx_none hnr c hc, findLastIdx_none hnt c hc,
                findLastIdx_none hnc c hc⟩, hpos, rfl⟩
            · split at h <;> cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_delCNI spec _ _ idx nowMs)
        · cases h
      · rename_i hnr
        split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_delCNI _ _ idx nowMs)
          · cases h
        · rename_i hnt
          split at h
          · cases h
          · rename_i hnc
            split at h
            · rename_i hpos
              cases h
              exact ⟨fun c hc => ⟨findLastIdx_none hnr c hc, findLastIdx_none hnt c hc,
                findLastIdx_none hnc c hc⟩, hpos, rfl⟩
            · split at h <;> cases h
    · cases h
    · cases h
  · intro hev hne
    simp only [applyEvent, hev] at hne ⊢
    split at hne
    · exact absurd rfl hne
    · rename_i hns
      simp only [hns]
      split at hne
      · exact absurd rfl hne
      · rename_i htd
        simp only [htd]
        split at hne
        · exact absurd rfl hne
        · rename_i hemp
          simp only [hemp]
          split at hne
          · exact absurd rfl hne
          · rename_i hcni
            simp only [hcni]
            have hall : ∀ c ∈ s.containers, c.resourcesEmpty = true :=
              List.all_eq_true.mp (by cases hall' : s.containers.all ContainerSlot.resourcesEmpty <;> simp [hall'] at hemp ⊢)
            simp only [Bool.not_eq_true, Bool.or_eq_false_iff, beq_eq_false_iff_ne,
              bne_eq_false_iff_eq] at hcni
            exact ⟨hall, by omega, hcni.2, rfl⟩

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
  constructor
  · intro h
    cases hph : s.phase <;> simp only [nextStep, hph] at h
    · cases h
    · repeat (split at h; try cases h)
      cases h
    · cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_removeNetns spec _ _ nowMs)
        · cases h
      · split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_removeNetns _ _ nowMs)
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_removeNetns spec _ _ nowMs)
        · cases h
      · rename_i hnr
        split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_removeNetns _ _ nowMs)
          · cases h
        · rename_i hnt
          split at h
          · cases h
          · rename_i hnc
            split at h
            · cases h
            · rename_i hcni
              split at h
              · rename_i hnet
                exact ⟨fun c hc => ⟨findLastIdx_none hnr c hc, findLastIdx_none hnt c hc,
                  findLastIdx_none hnc c hc⟩, by omega, hnet⟩
              · cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_removeNetns spec _ _ nowMs)
        · cases h
      · rename_i hnr
        split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_removeNetns _ _ nowMs)
          · cases h
        · rename_i hnt
          split at h
          · cases h
          · rename_i hnc
            split at h
            · cases h
            · rename_i hcni
              split at h
              · rename_i hnet
                exact ⟨fun c hc => ⟨findLastIdx_none hnr c hc, findLastIdx_none hnt c hc,
                  findLastIdx_none hnc c hc⟩, by omega, hnet⟩
              · cases h
    · cases h
    · cases h
  · intro hev hne
    simp only [applyEvent, hev] at hne ⊢
    split at hne
    · exact absurd rfl hne
    · rename_i hns
      simp only [hns]
      split at hne
      · exact absurd rfl hne
      · rename_i htd
        simp only [htd]
        split at hne
        · exact absurd rfl hne
        · rename_i hemp
          simp only [hemp]
          split at hne
          · exact absurd rfl hne
          · rename_i hnet
            simp only [hnet]
            have hallBool : s.containers.all ContainerSlot.resourcesEmpty = true := by
              cases h' : s.containers.all ContainerSlot.resourcesEmpty <;> simp [h'] at hemp ⊢
            have hall : ∀ c ∈ s.containers, c.resourcesEmpty = true := List.all_eq_true.mp hallBool
            simp only [Bool.not_eq_true, Bool.or_eq_false_iff, bne_eq_false_iff_eq,
              Bool.not_eq_false'] at hnet
            obtain ⟨hcni0, hnetTrue⟩ := hnet
            refine ⟨hall, hcni0, hnetTrue, ?_, rfl⟩
            simp [resourcesEmpty, hcni0, hallBool]

private theorem initState_wellFormed (spec : Spec) (hcnt : spec.containerCount ≥ 1) :
    WellFormed spec (initState spec.containerCount) := by
  have hslotEmp : ∀ c ∈ List.replicate spec.containerCount ({} : ContainerSlot),
      c.resourcesEmpty = true := by
    intro c hc
    have heq := List.eq_of_mem_replicate hc
    subst heq
    rfl
  refine ⟨⟨hcnt, List.length_replicate, ?_, Nat.zero_le _, fun hp => by dsimp only [initState] at hp; omega⟩, ?_, rfl, ?_⟩
  · intro c hc
    exact slotHierarchy_of_resourcesEmpty (hslotEmp c hc)
  · simp only [resourcesEmpty, initState, Bool.not_false, beq_self_eq_true, Bool.and_self,
      Bool.true_and, List.all_eq_true]
    exact hslotEmp
  · intro c hc
    have heq := List.eq_of_mem_replicate hc
    subst heq
    rfl

private theorem foldl_preserves_wellFormed (spec : Spec) (evs : List Event) :
    ∀ s, WellFormed spec s → WellFormed spec (evs.foldl (applyEvent spec) s) := by
  induction evs with
  | nil => intro s hs; exact hs
  | cons ev rest ih =>
    intro s hs
    exact ih (applyEvent spec s ev) (step_preserves_hierarchy spec s ev hs)

private theorem step_preserves_zeroEmpty (spec : Spec) (s : State) (ev : Event)
    (h0 : spec.containerCount = 0)
    (hz : (s.phase = .init ∨ s.phase = .stopped) ∧
          s.netnsCreated = false ∧ s.cniAdded = 0 ∧ s.containers = []) :
    let s' := applyEvent spec s ev
    (s'.phase = .init ∨ s'.phase = .stopped) ∧
    s'.netnsCreated = false ∧ s'.cniAdded = 0 ∧ s'.containers = [] := by
  obtain ⟨hphOr, hnet, hcni, hcs⟩ := hz
  rcases hphOr with hph | hph
  · cases hk : ev.kind <;>
      simp only [applyEvent, hph, h0, hnet, hcni, hcs, hk, isTerminalPhase, canCreateContainer,
        isTeardownOrBackoff, isTeardownPhase, Bool.not_false, Bool.false_eq_true,
        Bool.true_or, Bool.or_true, beq_self_eq_true, bne_self_eq_false, ↓reduceIte,
        List.getElem?_nil]
    all_goals first
      | exact ⟨Or.inl hph, hnet, hcni, hcs⟩
      | exact ⟨Or.inr rfl, hnet, hcni, hcs⟩
      | (simp; exact ⟨Or.inl hph, hnet, hcni, hcs⟩)
      | simp
  · simp only [applyEvent, hph, isTerminalPhase, ↓reduceIte]
    exact ⟨Or.inr trivial, hnet, hcni, hcs⟩

private theorem foldl_preserves_zeroEmpty (spec : Spec) (h0 : spec.containerCount = 0)
    (evs : List Event) :
    ∀ s, ((s.phase = .init ∨ s.phase = .stopped) ∧
          s.netnsCreated = false ∧ s.cniAdded = 0 ∧ s.containers = []) →
         let s' := evs.foldl (applyEvent spec) s
         (s'.phase = .init ∨ s'.phase = .stopped) ∧
         s'.netnsCreated = false ∧ s'.cniAdded = 0 ∧ s'.containers = [] := by
  induction evs with
  | nil => intro s hs; exact hs
  | cons ev rest ih =>
    intro s hs
    exact ih (applyEvent spec s ev) (step_preserves_zeroEmpty spec s ev h0 hs)

theorem stopped_has_no_leaks (spec : Spec) (evs : List Event)
    (h : (run spec evs).phase = .stopped) :
    (run spec evs).netnsCreated = false ∧
    (run spec evs).cniAdded = 0 ∧
    (∀ c ∈ (run spec evs).containers, c.resourcesEmpty = true) := by
  by_cases h0 : spec.containerCount = 0
  · have hinit : ((initState spec.containerCount).phase = .init ∨
                  (initState spec.containerCount).phase = .stopped) ∧
                 (initState spec.containerCount).netnsCreated = false ∧
                 (initState spec.containerCount).cniAdded = 0 ∧
                 (initState spec.containerCount).containers = [] := by
      simp [initState, h0]
    obtain ⟨_, hnet, hcni, hcs⟩ := foldl_preserves_zeroEmpty spec h0 evs _ hinit
    refine ⟨hnet, hcni, ?_⟩
    intro c hc
    rw [run, hcs] at hc
    cases hc
  · have hwf : WellFormed spec (run spec evs) :=
      foldl_preserves_wellFormed spec evs (initState spec.containerCount)
        (initState_wellFormed spec (by omega))
    have hph := hwf.2
    simp only [h] at hph
    have hemp := hph.1
    simp only [resourcesEmpty, Bool.and_eq_true, Bool.not_eq_true', beq_iff_eq,
      List.all_eq_true] at hemp
    exact ⟨hemp.1.1, hemp.1.2, hemp.2⟩

theorem kill_requires_grace_elapsed (spec : Spec) (s : State) (nowMs idx : Nat) (ev : Event) :
    (nextStep spec s nowMs = .killTask idx →
      ∃ c, s.containers[idx]? = some c ∧
        c.taskRunning = true ∧ c.stopSent = true ∧ c.killSent = false ∧
        c.stopSentAtMs + spec.stopGraceMs ≤ nowMs) ∧
    (ev.kind = .killSent → applyEvent spec s ev ≠ s →
      ∃ c, s.containers[ev.containerIndex]? = some c ∧
        c.taskRunning = true ∧ c.stopSent = true ∧ c.killSent = false ∧
        c.stopSentAtMs + spec.stopGraceMs ≤ ev.nowMs) := by
  constructor
  · intro h
    cases hph : s.phase <;> simp only [nextStep, hph] at h
    · cases h
    · repeat (split at h; try cases h)
      cases h
    · cases h
    · split at h
      · rename_i i hlast
        split at h
        · rename_i c hget
          obtain ⟨rfl, hstop, hnk, hgr⟩ := stopTaskAction_killTask h
          obtain ⟨⟨c', hget', hrun⟩, _⟩ := findLastIdx_some hlast
          rw [hget] at hget'; cases hget'
          exact ⟨c, hget, hrun, hstop, hnk, hgr⟩
        · cases h
      · split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_killTask _ _ idx nowMs)
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · split at h
      · rename_i i hlast
        split at h
        · rename_i c hget
          obtain ⟨rfl, hstop, hnk, hgr⟩ := stopTaskAction_killTask h
          obtain ⟨⟨c', hget', hrun⟩, _⟩ := findLastIdx_some hlast
          rw [hget] at hget'; cases hget'
          exact ⟨c, hget, hrun, hstop, hnk, hgr⟩
        · cases h
      · split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_killTask _ _ idx nowMs)
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · split at h
      · rename_i i hlast
        split at h
        · rename_i c hget
          obtain ⟨rfl, hstop, hnk, hgr⟩ := stopTaskAction_killTask h
          obtain ⟨⟨c', hget', hrun⟩, _⟩ := findLastIdx_some hlast
          rw [hget] at hget'; cases hget'
          exact ⟨c, hget, hrun, hstop, hnk, hgr⟩
        · cases h
      · split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_killTask _ _ idx nowMs)
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · cases h
    · cases h
  · intro hev hne
    simp only [applyEvent, hev] at hne
    split at hne
    · exact absurd rfl hne
    · split at hne
      · exact absurd rfl hne
      · split at hne
        · exact absurd rfl hne
        · split at hne
          · exact absurd rfl hne
          · rename_i _ _ _ c hget
            split at hne
            · exact absurd rfl hne
            · split at hne
              · exact absurd rfl hne
              · rename_i hflags hgr
                simp only [Bool.or_eq_true, Bool.not_eq_true', not_or] at hflags
                have hrun : c.taskRunning = true := by
                  cases h' : c.taskRunning
                  · exact absurd h' hflags.1.1
                  · rfl
                have hstop : c.stopSent = true := by
                  cases h' : c.stopSent
                  · exact absurd h' hflags.1.2
                  · rfl
                have hnk : c.killSent = false := by
                  cases h' : c.killSent
                  · rfl
                  · exact absurd h' hflags.2
                have hgrT : graceElapsed ev.nowMs c.stopSentAtMs spec.stopGraceMs = true := by
                  cases h' : graceElapsed ev.nowMs c.stopSentAtMs spec.stopGraceMs
                  · simp [h'] at hgr
                  · rfl
                exact ⟨c, hget, hrun, hstop, hnk,
                  (graceElapsed_iff ev.nowMs c.stopSentAtMs spec.stopGraceMs).mp hgrT⟩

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
  let f : ContainerSlot → ContainerSlot := fun slot =>
    { slot with taskRunning := false, hasExited := true, lastExitCode := ev.exitCode }
  have hslot' : (updateSlot s.containers ev.containerIndex f)[ev.containerIndex]? = some (f c) := by
    rw [updateSlot_getElem?_eq, hslot]; rfl
  refine ⟨?_, ?_, ?_, ?_, ?_⟩
  · intro hp hdes
    have hs' : applyEvent spec s ev =
        let attempt' :=
          if graceElapsed ev.nowMs s.startedAtMs spec.backoffResetMs then 0
          else s.backoffAttempt
        let delay := backoffMs spec.backoffBaseMs spec.backoffMaxMs attempt'
        { s with
          containers := updateSlot s.containers ev.containerIndex f
          hasExited := true
          lastExitCode := ev.exitCode
          exitRecordedForCycle := true
          backoffAttempt := attempt'
          nextStartAtMs := ev.nowMs + delay
          restartCount := s.restartCount + 1
          phase := .backoff
        } := by
      simp [applyEvent, hph, isTerminalPhase, hev, hslot, hrun, hp, hdes, shouldRestart, f]
    simp only [hs']
    exact ⟨trivial, trivial, trivial, trivial, f c, hslot', rfl, rfl, rfl⟩
  · intro hp hne hdes
    have hbn : (ev.exitCode != 0) = true := bne_iff_ne.mpr hne
    have hs' : applyEvent spec s ev =
        let attempt' :=
          if graceElapsed ev.nowMs s.startedAtMs spec.backoffResetMs then 0
          else s.backoffAttempt
        let delay := backoffMs spec.backoffBaseMs spec.backoffMaxMs attempt'
        { s with
          containers := updateSlot s.containers ev.containerIndex f
          hasExited := true
          lastExitCode := ev.exitCode
          exitRecordedForCycle := true
          backoffAttempt := attempt'
          nextStartAtMs := ev.nowMs + delay
          restartCount := s.restartCount + 1
          phase := .backoff
        } := by
      simp [applyEvent, hph, isTerminalPhase, hev, hslot, hrun, hp, hdes, shouldRestart, hbn, f]
    simp only [hs']
    exact ⟨trivial, trivial, trivial, trivial, f c, hslot', rfl, rfl, rfl⟩
  · intro hp hne
    have hbn : (ev.exitCode != 0) = true := bne_iff_ne.mpr hne
    have hs' : applyEvent spec s ev =
        { s with
          containers := updateSlot s.containers ev.containerIndex f
          hasExited := true
          lastExitCode := ev.exitCode
          exitRecordedForCycle := true
          desiredRunning := false
          phase := .stopping
        } := by
      simp [applyEvent, hph, isTerminalPhase, hev, hslot, hrun, hp, shouldRestart, hbn, f]
    simp only [hs']
    exact ⟨trivial, trivial, trivial, trivial, trivial, f c, hslot', rfl, rfl, rfl⟩
  · intro hp h0 ⟨j, cj, hjne, hjget, hjrun⟩
    have hsr : shouldRestart spec.restartPolicy 0 = false := by
      rcases hp with hp | hp <;> simp [shouldRestart, hp]
    have hget' : (updateSlot s.containers ev.containerIndex f)[j]? = some cj := by
      rw [updateSlot_getElem?_ne f s.containers ev.containerIndex j hjne, hjget]
    have hany : (updateSlot s.containers ev.containerIndex f).any (fun slot => slot.taskRunning) = true :=
      List.any_eq_true.mpr ⟨cj, List.mem_of_getElem? hget', hjrun⟩
    have hs' : applyEvent spec s ev =
        { s with containers := updateSlot s.containers ev.containerIndex f } := by
      have h0' : (ev.exitCode != 0) = false := by simp [h0]
      have hsr' : shouldRestart spec.restartPolicy ev.exitCode = false := by rw [h0]; exact hsr
      simp [applyEvent, hph, isTerminalPhase, hev, hslot, hrun, hsr', h0', f, hany]
    simp only [hs']
    refine ⟨hph, trivial, trivial, trivial, trivial, trivial, ?_, f c, hslot', rfl, rfl, h0⟩
    intro j' hj'ne
    exact updateSlot_getElem?_ne f s.containers ev.containerIndex j' hj'ne
  · intro hp h0 hallOff
    have hsr : shouldRestart spec.restartPolicy 0 = false := by
      rcases hp with hp | hp <;> simp [shouldRestart, hp]
    have hallRunFalse : ∀ c' ∈ updateSlot s.containers ev.containerIndex f, c'.taskRunning = false := by
      intro c' hc'
      obtain ⟨j, hjlt, rfl⟩ := List.getElem_of_mem hc'
      have hget' : (updateSlot s.containers ev.containerIndex f)[j]? =
          some ((updateSlot s.containers ev.containerIndex f)[j]) := List.getElem?_eq_getElem hjlt
      by_cases hjeq : j = ev.containerIndex
      · subst hjeq
        rw [hslot'] at hget'
        have heq := (Option.some.inj hget').symm
        rw [heq]
      · rw [updateSlot_getElem?_ne f s.containers ev.containerIndex j hjeq] at hget'
        exact hallOff j _ hjeq hget'
    have hnoAny : (updateSlot s.containers ev.containerIndex f).any (fun slot => slot.taskRunning) = false := by
      cases h' : (updateSlot s.containers ev.containerIndex f).any (fun slot => slot.taskRunning)
      · rfl
      · obtain ⟨x, hx, hxr⟩ := List.any_eq_true.mp h'
        have hf := hallRunFalse x hx
        rw [hf] at hxr; cases hxr
    have hwfRun := hwf.2
    simp only [hph] at hwfRun
    obtain ⟨_, hwfSlots⟩ := hwfRun
    have hs' : applyEvent spec s ev =
        { s with
          containers := updateSlot s.containers ev.containerIndex f
          hasExited := true
          lastExitCode := 0
          exitRecordedForCycle := true
          desiredRunning := false
          phase := .stopping
        } := by
      have h0' : (ev.exitCode != 0) = false := by simp [h0]
      have hsr' : shouldRestart spec.restartPolicy ev.exitCode = false := by rw [h0]; exact hsr
      simp [applyEvent, hph, isTerminalPhase, hev, hslot, hrun, hsr', h0', f, hnoAny]
    simp only [hs']
    refine ⟨trivial, trivial, trivial, trivial, trivial, ?_⟩
    intro c' hc'
    obtain ⟨j, hjlt, rfl⟩ := List.getElem_of_mem hc'
    have hget' : (updateSlot s.containers ev.containerIndex f)[j]? =
        some ((updateSlot s.containers ev.containerIndex f)[j]) := List.getElem?_eq_getElem hjlt
    by_cases hjeq : j = ev.containerIndex
    · subst hjeq
      rw [hslot'] at hget'
      have heq := (Option.some.inj hget').symm
      rw [heq]
      exact ⟨rfl, rfl, h0⟩
    · rw [updateSlot_getElem?_ne f s.containers ev.containerIndex j hjeq] at hget'
      have hnr : (updateSlot s.containers ev.containerIndex f)[j].taskRunning = false :=
        hallOff j _ hjeq hget'
      have hmem : (updateSlot s.containers ev.containerIndex f)[j] ∈ s.containers :=
        List.mem_of_getElem? hget'
      have hdone := (hwfSlots _ hmem).2 hnr
      exact ⟨hnr, hdone.1, hdone.2⟩

private theorem one_le_two_pow : ∀ n : Nat, 1 ≤ 2 ^ n
  | 0 => by decide
  | n + 1 => by
    have ih := one_le_two_pow n
    simp only [Nat.pow_succ]
    omega

private theorem two_pow_mono : ∀ {a b : Nat}, a ≤ b → 2 ^ a ≤ 2 ^ b
  | a, 0, h => by
    have ha : a = 0 := by omega
    subst ha
    exact Nat.le_refl 1
  | a, b + 1, h => by
    by_cases hle : a ≤ b
    · have ih := two_pow_mono hle
      simp only [Nat.pow_succ]
      omega
    · have ha : a = b + 1 := by omega
      subst ha
      exact Nat.le_refl _

private theorem backoffLoop_eq (maxMs : Nat) : ∀ (k d : Nat), d ≤ maxMs →
    backoffLoop maxMs k d = natMin maxMs (d * 2 ^ k)
  | 0, d, hle => by
    simp only [backoffLoop, natMin, Nat.pow_zero, Nat.mul_one]
    split <;> omega
  | k + 1, d, hle => by
    simp only [backoffLoop]
    split
    · rename_i hge
      have hdeq : d = maxMs := by omega
      subst hdeq
      have hpow : 1 ≤ 2 ^ (k + 1) := one_le_two_pow (k + 1)
      have hmul : d * 1 ≤ d * 2 ^ (k + 1) := Nat.mul_le_mul_left d hpow
      simp only [Nat.mul_one] at hmul
      simp only [natMin]
      split <;> omega
    · have hle' : natMin maxMs (d * 2) ≤ maxMs := by
        simp only [natMin]
        split <;> omega
      rw [backoffLoop_eq maxMs k (natMin maxMs (d * 2)) hle']
      have hmul : d * 2 ^ (k + 1) = (d * 2) * 2 ^ k := by
        rw [Nat.pow_succ, Nat.mul_comm (2 ^ k) 2, ← Nat.mul_assoc]
      rw [hmul]
      have hpow : 1 ≤ 2 ^ k := one_le_two_pow k
      simp only [natMin]
      split
      · rename_i hcap
        have hm1 : maxMs * 1 ≤ maxMs * 2 ^ k := Nat.mul_le_mul_left maxMs hpow
        have hm2 : maxMs * 2 ^ k ≤ (d * 2) * 2 ^ k := Nat.mul_le_mul_right (2 ^ k) hcap
        simp only [Nat.mul_one] at hm1
        split <;> split <;> omega
      · rfl

private theorem backoffMs_eq (baseMs maxMs attempt : Nat) :
    backoffMs baseMs maxMs attempt = natMin maxMs (baseMs * 2 ^ attempt) := by
  by_cases hb : baseMs = 0
  · subst hb
    simp [backoffMs, natMin]
    omega
  · by_cases hm : maxMs = 0
    · subst hm
      simp [backoffMs, natMin]
    · have hcond : (baseMs == 0 || maxMs == 0) = false := by
        simp [hb, hm]
      simp only [backoffMs, hcond, Bool.false_eq_true, ite_false]
      have hle : natMin baseMs maxMs ≤ maxMs := by
        simp only [natMin]
        split <;> omega
      rw [backoffLoop_eq maxMs attempt (natMin baseMs maxMs) hle]
      have hpow : 1 ≤ 2 ^ attempt := one_le_two_pow attempt
      simp only [natMin]
      split
      · rfl
      · rename_i hgt
        have hm1 : maxMs * 1 ≤ maxMs * 2 ^ attempt := Nat.mul_le_mul_left maxMs hpow
        have hm2 : maxMs * 2 ^ attempt ≤ baseMs * 2 ^ attempt :=
          Nat.mul_le_mul_right (2 ^ attempt) (by omega)
        simp only [Nat.mul_one] at hm1
        split <;> split <;> omega

/-- Backoff is bounded within `[baseMs, maxMs]` whenever `baseMs ≤ maxMs`, and is monotone in the
consecutive restart attempt counter. -/
theorem backoff_bounded_and_monotone (baseMs maxMs a b : Nat) :
    (baseMs ≤ maxMs →
      baseMs ≤ backoffMs baseMs maxMs a ∧ backoffMs baseMs maxMs a ≤ maxMs) ∧
    (a ≤ b → backoffMs baseMs maxMs a ≤ backoffMs baseMs maxMs b) := by
  rw [backoffMs_eq baseMs maxMs a, backoffMs_eq baseMs maxMs b]
  constructor
  · intro hle
    have hmul : baseMs * 1 ≤ baseMs * 2 ^ a := Nat.mul_le_mul_left baseMs (one_le_two_pow a)
    simp only [Nat.mul_one] at hmul
    simp only [natMin]
    split <;> omega
  · intro hab
    have hmul : baseMs * 2 ^ a ≤ baseMs * 2 ^ b := Nat.mul_le_mul_left baseMs (two_pow_mono hab)
    simp only [natMin]
    split <;> split <;> omega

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
  constructor
  · intro hph hdes hsr hhealthy
    have hgr : graceElapsed ev.nowMs s.startedAtMs spec.backoffResetMs = true :=
      (graceElapsed_iff ev.nowMs s.startedAtMs spec.backoffResetMs).mpr hhealthy
    simp [applyEvent, hph, isTerminalPhase, hslot, hrun, hev, hdes, hsr, hgr]
  · intro hph
    rcases hph with hph | hph | hph <;>
      (simp only [applyEvent, hph, isTerminalPhase, hslot, hrun, hev, Bool.not_true,
        Bool.false_eq_true, ↓reduceIte];
       split <;> (try rfl); split <;> rfl)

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
  refine ⟨?_, ?_, ?_⟩
  · intro h
    cases hph : s.phase <;> simp only [nextStep, hph] at h
    · cases h
    · split at h
      · cases h
      · split at h
        · cases h
        · split at h
          · rename_i i himg
            cases h
            intro j c hj hget
            have hf := (findFirstIdx_some himg).2 j c hj hget
            simp at hf
            exact hf
          · repeat (split at h; try cases h)
            cases h
    · cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_ensureImage spec _ _ idx nowMs)
        · cases h
      · split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_ensureImage _ _ idx nowMs)
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_ensureImage spec _ _ idx nowMs)
        · cases h
      · split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_ensureImage _ _ idx nowMs)
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_ensureImage spec _ _ idx nowMs)
        · cases h
      · split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_ensureImage _ _ idx nowMs)
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · cases h
    · cases h
  · intro h
    cases hph : s.phase <;> simp only [nextStep, hph] at h
    · cases h
    · split at h
      · cases h
      · split at h
        · cases h
        · split at h
          · cases h
          · rename_i hallImg
            split at h
            · rename_i i hcon
              cases h
              refine ⟨?_, ?_⟩
              · intro c hc
                have hf := findFirstIdx_none hallImg c hc
                simp at hf
                exact hf
              · intro j c hj hget
                have hf := (findFirstIdx_some hcon).2 j c hj hget
                simp at hf
                exact hf
            · split at h <;> cases h
    · cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_createContainer spec _ _ idx nowMs)
        · cases h
      · split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_createContainer _ _ idx nowMs)
          · cases h
        · split at h
          · cases h
          · split at h
            · cases h
            · split at h
              · cases h
              · cases h
                have hbo := hwf.2
                simp only [hph] at hbo
                exact ⟨hbo.2, fun j _ hj => by omega⟩
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_createContainer spec _ _ idx nowMs)
        · cases h
      · split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_createContainer _ _ idx nowMs)
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_createContainer spec _ _ idx nowMs)
        · cases h
      · split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_createContainer _ _ idx nowMs)
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · cases h
    · cases h
  · intro h
    cases hph : s.phase <;> simp only [nextStep, hph] at h
    · cases h
    · split at h
      · cases h
      · split at h
        · cases h
        · split at h
          · cases h
          · split at h
            · cases h
            · rename_i hallCon
              split at h
              · rename_i i htask
                cases h
                refine ⟨?_, ?_⟩
                · intro c hc
                  have hf := findFirstIdx_none hallCon c hc
                  simp at hf
                  exact hf
                · intro j c hj hget
                  have hf := (findFirstIdx_some htask).2 j c hj hget
                  simp at hf
                  exact hf
              · cases h
    · cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_startTask spec _ _ idx nowMs)
        · cases h
      · split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_startTask _ _ idx nowMs)
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_startTask spec _ _ idx nowMs)
        · cases h
      · split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_startTask _ _ idx nowMs)
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · split at h
      · split at h
        · exact absurd h (stopTaskAction_ne_startTask spec _ _ idx nowMs)
        · cases h
      · split at h
        · split at h
          · exact absurd h (deleteTaskAction_ne_startTask _ _ idx nowMs)
          · cases h
        · repeat (split at h; try cases h)
          cases h
    · cases h
    · cases h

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
  have _ := hwf
  have hd := delete_container_requires_task_stopped spec s nowMs idx { kind := .startRequested }
  refine ⟨?_, ?_, ?_⟩
  · intro h
    rcases hph with hph | hph | hph <;> simp only [nextStep, hph] at h
    · split at h
      · rename_i i hlast
        split at h
        · have heq := stopTaskAction_term_or_kill h
          subst heq
          exact (findLastIdx_some hlast).2
        · rcases h with h | h <;> cases h
      · split at h
        · split at h
          · rcases h with h | h
            · exact absurd h (deleteTaskAction_ne_termTask _ _ idx nowMs)
            · exact absurd h (deleteTaskAction_ne_killTask _ _ idx nowMs)
          · rcases h with h | h <;> cases h
        · repeat (split at h; try (rcases h with h | h <;> cases h))
          rcases h with h | h <;> cases h
    · split at h
      · rename_i i hlast
        split at h
        · have heq := stopTaskAction_term_or_kill h
          subst heq
          exact (findLastIdx_some hlast).2
        · rcases h with h | h <;> cases h
      · split at h
        · split at h
          · rcases h with h | h
            · exact absurd h (deleteTaskAction_ne_termTask _ _ idx nowMs)
            · exact absurd h (deleteTaskAction_ne_killTask _ _ idx nowMs)
          · rcases h with h | h <;> cases h
        · repeat (split at h; try (rcases h with h | h <;> cases h))
          rcases h with h | h <;> cases h
    · split at h
      · rename_i i hlast
        split at h
        · have heq := stopTaskAction_term_or_kill h
          subst heq
          exact (findLastIdx_some hlast).2
        · rcases h with h | h <;> cases h
      · split at h
        · split at h
          · rcases h with h | h
            · exact absurd h (deleteTaskAction_ne_termTask _ _ idx nowMs)
            · exact absurd h (deleteTaskAction_ne_killTask _ _ idx nowMs)
          · rcases h with h | h <;> cases h
        · repeat (split at h; try (rcases h with h | h <;> cases h))
          rcases h with h | h <;> cases h
  · intro h
    obtain ⟨h1, _, h3⟩ := hd.1 h
    exact ⟨h1, h3⟩
  · intro h
    obtain ⟨_, h2, h3⟩ := hd.2.1 h
    exact ⟨fun c hc => (h2 c hc).2, h3⟩

private def wSpec2 (policy : RestartPolicy) : Spec :=
  { restartPolicy := policy
    stopGraceMs := 100
    backoffBaseMs := 1000
    backoffMaxMs := 30000
    backoffResetMs := 5000
    cniCount := 2
    containerCount := 2 }

private def wSpec1 : Spec :=
  { restartPolicy := .never
    stopGraceMs := 100
    backoffBaseMs := 1000
    backoffMaxMs := 30000
    backoffResetMs := 5000
    cniCount := 1
    containerCount := 1 }

private def evStart2 : List Event :=
  [ { kind := .startRequested, nowMs := 10 }
  , { kind := .netnsCreated, nowMs := 20 }
  , { kind := .cniAdded, nowMs := 30, cniIndex := 0 }
  , { kind := .cniAdded, nowMs := 40, cniIndex := 1 }
  , { kind := .imageReady, nowMs := 50, containerIndex := 0 }
  , { kind := .imageReady, nowMs := 60, containerIndex := 1 }
  , { kind := .containerCreated, nowMs := 70, containerIndex := 0 }
  , { kind := .containerCreated, nowMs := 80, containerIndex := 1 }
  , { kind := .taskStarted, nowMs := 90, containerIndex := 0 }
  , { kind := .taskStarted, nowMs := 100, containerIndex := 1 }
  ]

private def evTeardown2 : List Event :=
  [ { kind := .termSent, nowMs := 120, containerIndex := 1 }
  , { kind := .taskExited, nowMs := 130, containerIndex := 1, exitCode := 0 }
  , { kind := .termSent, nowMs := 140, containerIndex := 0 }
  , { kind := .taskExited, nowMs := 150, containerIndex := 0, exitCode := 0 }
  , { kind := .taskDeleted, nowMs := 160, containerIndex := 1, ok := true }
  , { kind := .taskDeleted, nowMs := 170, containerIndex := 0, ok := true }
  , { kind := .containerDeleted, nowMs := 180, containerIndex := 1, ok := true }
  , { kind := .containerDeleted, nowMs := 190, containerIndex := 0, ok := true }
  , { kind := .cniDeleted, nowMs := 200, cniIndex := 1, ok := true }
  , { kind := .cniDeleted, nowMs := 210, cniIndex := 0, ok := true }
  ]

private def evStart1 : List Event :=
  [ { kind := .startRequested, nowMs := 10 }
  , { kind := .netnsCreated, nowMs := 20 }
  , { kind := .cniAdded, nowMs := 30, cniIndex := 0 }
  , { kind := .imageReady, nowMs := 40, containerIndex := 0 }
  , { kind := .containerCreated, nowMs := 50, containerIndex := 0 }
  , { kind := .taskStarted, nowMs := 60, containerIndex := 0 }
  ]

private def evStop1 : List Event :=
  [ { kind := .stopRequested, nowMs := 70 }
  , { kind := .termSent, nowMs := 80, containerIndex := 0 }
  , { kind := .taskExited, nowMs := 90, containerIndex := 0, exitCode := 0 }
  , { kind := .taskDeleted, nowMs := 100, containerIndex := 0, ok := true }
  , { kind := .containerDeleted, nowMs := 110, containerIndex := 0, ok := true }
  , { kind := .cniDeleted, nowMs := 120, cniIndex := 0, ok := true }
  , { kind := .netnsRemoved, nowMs := 130, ok := true }
  ]

/-- Concrete witness traces (a)-(e) proving non-vacuity of multi-container startup, rollback,
single-container parity, fate-shared-only-on-failure normal completion, and full unit restart. -/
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
  refine ⟨?_, ?_, ?_, ?_, ?_⟩
  · -- (a) 2-container normal start -> stopRequested -> non-trivial removeNetns -> stopped
    refine ⟨wSpec2 .never, evStart2, evTeardown2,
      { kind := .stopRequested, nowMs := 110 },
      { kind := .netnsRemoved, nowMs := 220, ok := true },
      220, ?_⟩
    decide
  · -- (b) container 0 started, container 1 taskStartFailed -> strict reverse rollback -> stopped
    refine ⟨wSpec2 .never, evStart2.take 9,
      { kind := .taskStartFailed, nowMs := 100, containerIndex := 1 },
      [ { kind := .termSent, nowMs := 110, containerIndex := 0 }
      , { kind := .taskExited, nowMs := 120, containerIndex := 0, exitCode := 143 } ],
      [ { kind := .taskDeleted, nowMs := 130, containerIndex := 0, ok := true } ],
      [ { kind := .containerDeleted, nowMs := 140, containerIndex := 1, ok := true } ],
      [ { kind := .containerDeleted, nowMs := 150, containerIndex := 0, ok := true } ],
      [ { kind := .cniDeleted, nowMs := 160, cniIndex := 1, ok := true } ],
      [ { kind := .cniDeleted, nowMs := 170, cniIndex := 0, ok := true } ],
      [ { kind := .netnsRemoved, nowMs := 180, ok := true } ],
      180, ?_⟩
    decide
  · -- (c) single-container parity start and stop
    refine ⟨wSpec1, evStart1, evStop1, ?_⟩
    decide
  · -- (d) container 0 exits 0 (unit stays running with container 1 running), then container 1 exits 0
    refine ⟨wSpec2 .never, evStart2,
      { kind := .taskExited, nowMs := 200, containerIndex := 0, exitCode := 0 },
      { kind := .taskExited, nowMs := 210, containerIndex := 1, exitCode := 0 },
      [ { kind := .taskDeleted, nowMs := 220, containerIndex := 1, ok := true } ],
      [ { kind := .taskDeleted, nowMs := 230, containerIndex := 0, ok := true } ],
      [ { kind := .containerDeleted, nowMs := 240, containerIndex := 1, ok := true } ],
      [ { kind := .containerDeleted, nowMs := 250, containerIndex := 0, ok := true } ],
      [ { kind := .cniDeleted, nowMs := 260, cniIndex := 1, ok := true } ],
      [ { kind := .cniDeleted, nowMs := 270, cniIndex := 0, ok := true } ],
      [ { kind := .netnsRemoved, nowMs := 280, ok := true } ],
      280, ?_⟩
    refine ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, ?_, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
    refine ⟨_, _, rfl, rfl, rfl, rfl, rfl, rfl⟩
  · -- (e) onFailure: container 0 exits 0 (stays running), container 1 exits 1 -> backoff -> both restart
    refine ⟨wSpec2 .onFailure, evStart2,
      { kind := .taskExited, nowMs := 200, containerIndex := 0, exitCode := 0 },
      { kind := .taskExited, nowMs := 210, containerIndex := 1, exitCode := 1 },
      [ { kind := .taskDeleted, nowMs := 220, containerIndex := 1, ok := true }
      , { kind := .taskDeleted, nowMs := 230, containerIndex := 0, ok := true }
      , { kind := .containerDeleted, nowMs := 240, containerIndex := 1, ok := true }
      , { kind := .containerDeleted, nowMs := 250, containerIndex := 0, ok := true } ],
      [ { kind := .containerCreated, nowMs := 1210, containerIndex := 0 } ],
      [ { kind := .containerCreated, nowMs := 1220, containerIndex := 1 } ],
      [ { kind := .taskStarted, nowMs := 1230, containerIndex := 0 } ],
      [ { kind := .taskStarted, nowMs := 1240, containerIndex := 1 } ],
      1210, ?_⟩
    decide

private theorem wellFormed_sound (spec : Spec) (s : State) (h : wellFormed spec s = true) :
    WellFormed spec s := by
  simp only [wellFormed, Bool.and_eq_true, decide_eq_true_eq, beq_iff_eq, List.all_eq_true,
    Bool.or_eq_true] at h
  obtain ⟨⟨⟨⟨⟨hcnt, hlen⟩, hslots⟩, hcniLe⟩, hcniNet⟩, hph⟩ := h
  have hHier : Hierarchy spec s := by
    refine ⟨hcnt, hlen, ?_, hcniLe, ?_⟩
    · intro c hc
      have hs := hslots c hc
      simp only [slotHierarchyOk, Bool.and_eq_true, Bool.or_eq_true, Bool.not_eq_true',
        beq_iff_eq] at hs
      obtain ⟨⟨⟨⟨⟨h1, h2⟩, h3⟩, h4⟩, h5⟩, h6⟩ := hs
      refine ⟨?_, ?_, ?_, ?_, ?_, ?_⟩
      · intro hk; rcases h1 with h1 | h1; (rw [hk] at h1; cases h1); exact h1
      · intro hs'; rcases h2 with h2 | h2; (rw [hs'] at h2; cases h2); exact h2
      · intro hr; rcases h3 with h3 | h3; (rw [hr] at h3; cases h3); exact h3
      · intro ht; rcases h4 with h4 | h4; (rw [ht] at h4; cases h4); exact h4
      · intro hc'; rcases h5 with h5 | h5; (rw [hc'] at h5; cases h5); exact h5
      · intro hi; rcases h6 with h6 | h6; (rw [hi] at h6; cases h6); exact h6
    · intro hpos
      rcases hcniNet with hcni0 | hnet
      · omega
      · exact hnet
  refine ⟨hHier, ?_⟩
  cases hphase : s.phase <;> simp only [hphase] at hph ⊢
  · simp only [Bool.and_eq_true, Bool.not_eq_true', List.all_eq_true] at hph
    exact ⟨hph.1.1, hph.1.2, hph.2⟩
  · simp only [Bool.and_eq_true, Bool.not_eq_true', List.all_eq_true, List.any_eq_true,
      Bool.or_eq_true] at hph
    obtain ⟨⟨hdes, hall⟩, ⟨c, hc, hnt⟩⟩ := hph
    refine ⟨hdes, ?_, ⟨c, hc, hnt⟩⟩
    intro x hx
    obtain ⟨himp, hne⟩ := hall x hx
    refine ⟨?_, hne⟩
    intro htc
    rcases himp with himp | himp
    · rw [htc] at himp; cases himp
    · exact himp
  · simp only [Bool.and_eq_true, List.all_eq_true, List.any_eq_true, Bool.or_eq_true,
      beq_iff_eq] at hph
    obtain ⟨⟨c, hc, hrun⟩, hall⟩ := hph
    refine ⟨⟨c, hc, hrun⟩, ?_⟩
    intro x hx
    obtain ⟨htc, hrest⟩ := hall x hx
    refine ⟨htc, ?_⟩
    intro hnr
    rcases hrest with hrun' | hdone
    · rw [hnr] at hrun'; cases hrun'
    · exact hdone
  · simp only [Bool.and_eq_true, List.all_eq_true] at hph
    exact hph
  · simp only [Bool.and_eq_true, Bool.not_eq_true'] at hph
    exact hph
  · simp only [Bool.and_eq_true, Bool.not_eq_true'] at hph
    exact hph
  · simp only [Bool.and_eq_true, Bool.not_eq_true'] at hph
    exact hph
  · simp only [Bool.and_eq_true, Bool.not_eq_true', List.all_eq_true, List.any_eq_true] at hph
    obtain ⟨⟨⟨⟨hdes, hfail⟩, hnet⟩, hall⟩, hany⟩ := hph
    exact ⟨hdes, hfail, hnet, hall, hany⟩

theorem task_delete_failure_retains_task_created (spec : Spec) (s : State) (ev : Event) (c : ContainerSlot)
    (hph : isTeardownOrBackoff s.phase = true)
    (hnr : ∀ x ∈ s.containers, x.taskRunning = false)
    (hlast : findLastIdx s.containers (fun x => x.taskCreated) = some ev.containerIndex)
    (hslot : s.containers[ev.containerIndex]? = some c)
    (hev : ev.kind = .taskDeleted)
    (hfail : ev.ok = false) :
    let s' := applyEvent spec s ev
    let attempts := c.taskDeleteAttempts + 1
    s'.cleanupErrors = s.cleanupErrors + 1 ∧
    (∃ c', s'.containers[ev.containerIndex]? = some c' ∧
      c'.taskCreated = true ∧ c'.taskDeleteAttempts = attempts) ∧
    (attempts ≤ spec.effectiveDeleteTaskMaxRetries →
      let retryAt := ev.nowMs +
        backoffMs spec.effectiveDeleteTaskBackoffBaseMs
          spec.effectiveDeleteTaskBackoffMaxMs c.taskDeleteAttempts
      s'.phase = s.phase ∧
      (∃ c', s'.containers[ev.containerIndex]? = some c' ∧
        c'.taskCreated = true ∧ c'.taskDeleteRetryAtMs = retryAt) ∧
      (∀ t, t < retryAt → nextStep spec s' t = .wait retryAt) ∧
      (∀ t, retryAt ≤ t → nextStep spec s' t = .deleteTask ev.containerIndex)) ∧
    (spec.effectiveDeleteTaskMaxRetries < attempts →
      s'.phase = .teardownFailed ∧
      s'.failed = true ∧
      s'.desiredRunning = false ∧
      (∃ c', s'.containers[ev.containerIndex]? = some c' ∧
        c'.taskCreated = true ∧ c'.taskDeleteRetryAtMs = 0)) := by
  have htc : c.taskCreated = true := by
    obtain ⟨⟨c', hget', htc'⟩, _⟩ := findLastIdx_some hlast
    rw [hslot] at hget'
    cases hget'
    exact htc'
  have hphOr : s.phase = .stopping ∨ s.phase = .rollingBack ∨ s.phase = .backoff := by
    cases hp : s.phase <;> simp only [hp, isTeardownOrBackoff] at hph <;>
      first
        | exact Or.inl rfl
        | exact Or.inr (Or.inl rfl)
        | exact Or.inr (Or.inr rfl)
        | cases hph
  have hterm : isTerminalPhase s.phase = false := by
    rcases hphOr with hp | hp | hp <;> simp only [hp, isTerminalPhase]
  have hany : s.containers.any (fun x => x.taskRunning) = false := by
    cases h : s.containers.any (fun x => x.taskRunning)
    · rfl
    · obtain ⟨x, hx, hxr⟩ := List.any_eq_true.mp h
      have hxf := hnr x hx
      rw [hxf] at hxr
      cases hxr
  have hbne : (findLastIdx s.containers (fun x => x.taskCreated) != some ev.containerIndex) = false := by
    simp only [hlast, bne_self_eq_false]
  let retryAt := ev.nowMs +
    backoffMs spec.effectiveDeleteTaskBackoffBaseMs
      spec.effectiveDeleteTaskBackoffMaxMs c.taskDeleteAttempts
  let fRetry : ContainerSlot → ContainerSlot := fun slot =>
    { slot with
      taskDeleteAttempts := c.taskDeleteAttempts + 1
      taskDeleteRetryAtMs := retryAt }
  let fExhaust : ContainerSlot → ContainerSlot := fun slot =>
    { slot with
      taskDeleteAttempts := c.taskDeleteAttempts + 1
      taskDeleteRetryAtMs := 0 }
  have hbase : applyEvent spec s ev =
      if c.taskDeleteAttempts + 1 ≤ spec.effectiveDeleteTaskMaxRetries then
        { s with
          containers := updateSlot s.containers ev.containerIndex fRetry
          cleanupErrors := s.cleanupErrors + 1 }
      else
        { s with
          containers := updateSlot s.containers ev.containerIndex fExhaust
          cleanupErrors := s.cleanupErrors + 1
          failed := true
          desiredRunning := false
          phase := .teardownFailed } := by
    simp only [applyEvent, hterm, hev, hph, hany, hbne, hfail, hslot,
      Bool.not_true, Bool.false_eq_true, ↓reduceIte, retryAt, fRetry, fExhaust]
  have hslotRetry : (updateSlot s.containers ev.containerIndex fRetry)[ev.containerIndex]? =
      some (fRetry c) := by
    rw [updateSlot_getElem?_eq, hslot]; rfl
  have hslotExhaust : (updateSlot s.containers ev.containerIndex fExhaust)[ev.containerIndex]? =
      some (fExhaust c) := by
    rw [updateSlot_getElem?_eq, hslot]; rfl
  refine ⟨?_, ?_, ?_, ?_⟩
  · rw [hbase]
    split <;> rfl
  · rw [hbase]
    split
    · exact ⟨fRetry c, hslotRetry, htc, rfl⟩
    · exact ⟨fExhaust c, hslotExhaust, htc, rfl⟩
  · intro hle
    have hle' : c.taskDeleteAttempts + 1 ≤ spec.effectiveDeleteTaskMaxRetries := hle
    have hs' : applyEvent spec s ev =
        { s with
          containers := updateSlot s.containers ev.containerIndex fRetry
          cleanupErrors := s.cleanupErrors + 1 } := by
      rw [hbase]
      split
      · rfl
      · rename_i h; exact absurd hle' h
    have hnr' : findLastIdx (updateSlot s.containers ev.containerIndex fRetry)
        (fun x => x.taskRunning) = none := by
      rw [findLastIdx_updateSlot_eq (fun x => x.taskRunning) fRetry (fun _ => rfl)]
      exact findLastIdx_none_of_forall hnr
    have hlast' : findLastIdx (updateSlot s.containers ev.containerIndex fRetry)
        (fun x => x.taskCreated) = some ev.containerIndex := by
      rw [findLastIdx_updateSlot_eq (fun x => x.taskCreated) fRetry (fun _ => rfl)]
      exact hlast
    have hnext : ∀ t, nextStep spec (applyEvent spec s ev) t =
        deleteTaskAction (fRetry c) ev.containerIndex t := by
      intro t
      rw [hs']
      rcases hphOr with hp | hp | hp <;>
        simp only [nextStep, hp, hnr', hlast', hslotRetry]
    have hpos : c.taskDeleteAttempts + 1 > 0 := Nat.succ_pos c.taskDeleteAttempts
    have hphEq := congrArg State.phase hs'
    refine ⟨hphEq, ?_, ?_, ?_⟩
    · refine ⟨fRetry c, ?_, htc, rfl⟩
      rw [hs']
      exact hslotRetry
    · intro t hlt
      have hlt' : t < retryAt := hlt
      have hstep : deleteTaskAction (fRetry c) ev.containerIndex t = .wait retryAt := by
        have _ := hlt'
        simp only [deleteTaskAction, fRetry]
        split
        · rfl
        · rename_i h; exact absurd hpos h
      exact (hnext t).trans hstep
    · intro t hge
      have hnlt : ¬(t < retryAt) := Nat.not_lt.mpr hge
      have hstep : deleteTaskAction (fRetry c) ev.containerIndex t = .deleteTask ev.containerIndex := by
        have _ := hnlt
        simp only [deleteTaskAction, fRetry]
        split
        · rfl
        · rfl
      exact (hnext t).trans hstep
  · intro hgt
    have hnle : ¬(c.taskDeleteAttempts + 1 ≤ spec.effectiveDeleteTaskMaxRetries) :=
      Nat.not_le.mpr hgt
    have hs' : applyEvent spec s ev =
        { s with
          containers := updateSlot s.containers ev.containerIndex fExhaust
          cleanupErrors := s.cleanupErrors + 1
          failed := true
          desiredRunning := false
          phase := .teardownFailed } := by
      rw [hbase]
      split
      · rename_i h; exact absurd h hnle
      · rfl
    refine ⟨congrArg State.phase hs', congrArg State.failed hs',
      congrArg State.desiredRunning hs',
      fExhaust c, ?_, htc, rfl⟩
    rw [hs']
    exact hslotExhaust

theorem teardown_failed_preserves_lifo (spec : Spec) (s : State) (hph : s.phase = .teardownFailed) :
    (∀ nowMs, nextStep spec s nowMs = .none) ∧
    (∀ ev, applyEvent spec s ev = s) ∧
    (WellFormed spec s →
      s.failed = true ∧
      s.desiredRunning = false ∧
      s.netnsCreated = true ∧
      resourcesEmpty s = false ∧
      (∀ c ∈ s.containers, c.taskRunning = false) ∧
      (∃ c ∈ s.containers, c.taskCreated = true ∧ c.containerCreated = true ∧ c.imageReady = true)) := by
  refine ⟨?_, ?_, ?_⟩
  · intro nowMs
    simp only [nextStep, hph]
  · intro ev
    simp only [applyEvent, hph, isTerminalPhase, ↓reduceIte]
  · intro hwf
    obtain ⟨hHier, hPhase⟩ := hwf
    simp only [hph] at hPhase
    obtain ⟨hdes, hfail, hnet, hall, c, hc, htc⟩ := hPhase
    have hslot := hHier.2.2.1 c hc
    have hcon : c.containerCreated = true := hslot.2.2.2.1 htc
    have himg : c.imageReady = true := hslot.2.2.2.2.1 hcon
    have hne : resourcesEmpty s = false := by
      simp only [resourcesEmpty, hnet, Bool.not_true, Bool.false_and]
    exact ⟨hfail, hdes, hnet, hne, hall, c, hc, htc, hcon, himg⟩

private theorem foldl_step (s' : State) {f : State → Event → State} {s s'' : State} {ev : Event}
    {rest : List Event}
    (h1 : f s ev = s')
    (h2 : rest.foldl f s' = s'') :
    (ev :: rest).foldl f s = s'' := by
  cases h1
  exact h2

private theorem foldl_app (f : State → Event → State) : ∀ (xs ys : List Event) (s : State),
    (xs ++ ys).foldl f s = ys.foldl f (xs.foldl f s)
  | [], _, _ => rfl
  | x :: xs, ys, s => foldl_app f xs ys (f s x)

private def evStopPre1Tail : List Event :=
  [ { kind := .stopRequested, nowMs := 70 }
  , { kind := .termSent, nowMs := 80, containerIndex := 0 }
  , { kind := .taskExited, nowMs := 90, containerIndex := 0, exitCode := 0 }
  ]

private def evStopPre1 : List Event :=
  evStart1 ++ evStopPre1Tail

private def evFourDeleteFails1 : List Event :=
  [ { kind := .taskDeleted, nowMs := 100, containerIndex := 0, ok := false }
  , { kind := .taskDeleted, nowMs := 200, containerIndex := 0, ok := false }
  , { kind := .taskDeleted, nowMs := 400, containerIndex := 0, ok := false }
  , { kind := .taskDeleted, nowMs := 800, containerIndex := 0, ok := false }
  ]

private def evPost1 : List Event :=
  [ { kind := .containerDeleted, nowMs := 210, containerIndex := 0, ok := true }
  , { kind := .cniDeleted, nowMs := 220, cniIndex := 0, ok := true }
  , { kind := .netnsRemoved, nowMs := 230, ok := true }
  ]

private def evFail1 : Event :=
  { kind := .taskDeleted, nowMs := 100, containerIndex := 0, ok := false }

private def evPremCtr1 : Event :=
  { kind := .containerDeleted, nowMs := 150, containerIndex := 0, ok := true }

private def evOk1 : Event :=
  { kind := .taskDeleted, nowMs := 200, containerIndex := 0, ok := true }

private def evFifthFail1 : Event :=
  { kind := .taskDeleted, nowMs := 1600, containerIndex := 0, ok := false }

private def evPremCtr2 : Event :=
  { kind := .containerDeleted, nowMs := 2000, containerIndex := 0, ok := true }

private def wSpec1Bo : Spec :=
  { restartPolicy := .onFailure
    stopGraceMs := 100
    backoffBaseMs := 1000
    backoffMaxMs := 30000
    backoffResetMs := 5000
    cniCount := 1
    containerCount := 1
    deleteTaskMaxRetries := 1
    deleteTaskBackoffBaseMs := 50
    deleteTaskBackoffMaxMs := 200 }

private def evBoExit1 : List Event :=
  [ { kind := .taskExited, nowMs := 90, containerIndex := 0, exitCode := 1 } ]

private def evBoPre1 : List Event :=
  evStart1 ++ evBoExit1

private def evBoFail1 : Event :=
  { kind := .taskDeleted, nowMs := 100, containerIndex := 0, ok := false }

private def evBoFail2 : Event :=
  { kind := .taskDeleted, nowMs := 150, containerIndex := 0, ok := false }

private def evStart2Pre9 : List Event :=
  [ { kind := .startRequested, nowMs := 10 }
  , { kind := .netnsCreated, nowMs := 20 }
  , { kind := .cniAdded, nowMs := 30, cniIndex := 0 }
  , { kind := .cniAdded, nowMs := 40, cniIndex := 1 }
  , { kind := .imageReady, nowMs := 50, containerIndex := 0 }
  , { kind := .imageReady, nowMs := 60, containerIndex := 1 }
  , { kind := .containerCreated, nowMs := 70, containerIndex := 0 }
  , { kind := .containerCreated, nowMs := 80, containerIndex := 1 }
  , { kind := .taskStarted, nowMs := 90, containerIndex := 0 }
  ]

private def evLeak2 : Event :=
  { kind := .taskStartFailed, nowMs := 100, containerIndex := 1, taskCreated := true }

private def evRbTerm0 : List Event :=
  [ { kind := .termSent, nowMs := 105, containerIndex := 0 }
  , { kind := .taskExited, nowMs := 115, containerIndex := 0, exitCode := 143 }
  ]

private def evRbDel1 : List Event :=
  [ { kind := .taskDeleted, nowMs := 120, containerIndex := 1, ok := true } ]

private def evRbDel0 : List Event :=
  [ { kind := .taskDeleted, nowMs := 130, containerIndex := 0, ok := true } ]

private def evRbRest : List Event :=
  [ { kind := .containerDeleted, nowMs := 140, containerIndex := 1, ok := true }
  , { kind := .containerDeleted, nowMs := 150, containerIndex := 0, ok := true }
  , { kind := .cniDeleted, nowMs := 160, cniIndex := 1, ok := true }
  , { kind := .cniDeleted, nowMs := 170, cniIndex := 0, ok := true }
  , { kind := .netnsRemoved, nowMs := 180, ok := true }
  ]

private def stStart1 : State :=
  { phase := .running, desiredRunning := true, netnsCreated := true, cniAdded := 1,
    containers := [ { imageReady := true, containerCreated := true,
                      taskCreated := true, taskRunning := true } ],
    startedAtMs := 60 }

private def slotStopPre1 : ContainerSlot :=
  { imageReady := true, containerCreated := true, taskCreated := true,
    stopSent := true, hasExited := true, stopSentAtMs := 80 }

private def stStopPre1 : State :=
  { phase := .stopping, netnsCreated := true, cniAdded := 1,
    containers := [ slotStopPre1 ], hasExited := true, startedAtMs := 60 }

private def slotRetry1 : ContainerSlot :=
  { imageReady := true, containerCreated := true, taskCreated := true,
    stopSent := true, hasExited := true, stopSentAtMs := 80,
    taskDeleteAttempts := 1, taskDeleteRetryAtMs := 200 }

private def stRetry1 : State :=
  { phase := .stopping, netnsCreated := true, cniAdded := 1,
    containers := [ slotRetry1 ], cleanupErrors := 1, hasExited := true, startedAtMs := 60 }

private def slotOk1 : ContainerSlot :=
  { imageReady := true, containerCreated := true, hasExited := true, stopSentAtMs := 80 }

private def stOk1 : State :=
  { phase := .stopping, netnsCreated := true, cniAdded := 1,
    containers := [ slotOk1 ], cleanupErrors := 1, hasExited := true, startedAtMs := 60 }

private def stEnd1 : State :=
  { phase := .stopped, containers := [ { hasExited := true, stopSentAtMs := 80 } ],
    cleanupErrors := 1, hasExited := true, startedAtMs := 60 }

private def stFourFails1 : State :=
  { phase := .stopping, netnsCreated := true, cniAdded := 1,
    containers := [ { imageReady := true, containerCreated := true, taskCreated := true,
                      stopSent := true, hasExited := true, stopSentAtMs := 80,
                      taskDeleteAttempts := 4, taskDeleteRetryAtMs := 1600 } ],
    cleanupErrors := 4, hasExited := true, startedAtMs := 60 }

private def slotFifthFail1 : ContainerSlot :=
  { imageReady := true, containerCreated := true, taskCreated := true,
    stopSent := true, hasExited := true, stopSentAtMs := 80, taskDeleteAttempts := 5 }

private def stFifthFail1 : State :=
  { phase := .teardownFailed, netnsCreated := true, cniAdded := 1,
    containers := [ slotFifthFail1 ], failed := true, cleanupErrors := 5,
    hasExited := true, startedAtMs := 60 }

private def stBoPre1 : State :=
  { phase := .backoff, desiredRunning := true, netnsCreated := true, cniAdded := 1,
    containers := [ { imageReady := true, containerCreated := true, taskCreated := true,
                      hasExited := true, lastExitCode := 1 } ],
    restartCount := 1, hasExited := true, lastExitCode := 1, exitRecordedForCycle := true,
    startedAtMs := 60, nextStartAtMs := 1090 }

private def stBoFail1 : State :=
  { phase := .backoff, desiredRunning := true, netnsCreated := true, cniAdded := 1,
    containers := [ { imageReady := true, containerCreated := true, taskCreated := true,
                      hasExited := true, lastExitCode := 1,
                      taskDeleteAttempts := 1, taskDeleteRetryAtMs := 150 } ],
    cleanupErrors := 1, restartCount := 1, hasExited := true, lastExitCode := 1,
    exitRecordedForCycle := true, startedAtMs := 60, nextStartAtMs := 1090 }

private def stBoFail2 : State :=
  { phase := .teardownFailed, netnsCreated := true, cniAdded := 1,
    containers := [ { imageReady := true, containerCreated := true, taskCreated := true,
                      hasExited := true, lastExitCode := 1, taskDeleteAttempts := 2 } ],
    failed := true, cleanupErrors := 2, restartCount := 1, hasExited := true,
    lastExitCode := 1, exitRecordedForCycle := true, startedAtMs := 60, nextStartAtMs := 1090 }

private def stStart2Pre9 : State :=
  { phase := .starting, desiredRunning := true, netnsCreated := true, cniAdded := 2,
    containers :=
      [ { imageReady := true, containerCreated := true, taskCreated := true, taskRunning := true }
      , { imageReady := true, containerCreated := true } ] }

private def stRbLeak : State :=
  { phase := .rollingBack, netnsCreated := true, cniAdded := 2,
    containers :=
      [ { imageReady := true, containerCreated := true, taskCreated := true, taskRunning := true }
      , { imageReady := true, containerCreated := true, taskCreated := true } ],
    failed := true }

private def stRb1 : State :=
  { phase := .rollingBack, netnsCreated := true, cniAdded := 2,
    containers :=
      [ { imageReady := true, containerCreated := true, taskCreated := true,
          stopSent := true, hasExited := true, lastExitCode := 143, stopSentAtMs := 105 }
      , { imageReady := true, containerCreated := true, taskCreated := true } ],
    failed := true, hasExited := true, lastExitCode := 143, exitRecordedForCycle := true }

private def stRb2 : State :=
  { phase := .rollingBack, netnsCreated := true, cniAdded := 2,
    containers :=
      [ { imageReady := true, containerCreated := true, taskCreated := true,
          stopSent := true, hasExited := true, lastExitCode := 143, stopSentAtMs := 105 }
      , { imageReady := true, containerCreated := true } ],
    failed := true, hasExited := true, lastExitCode := 143, exitRecordedForCycle := true }

private def stRb3 : State :=
  { phase := .rollingBack, netnsCreated := true, cniAdded := 2,
    containers :=
      [ { imageReady := true, containerCreated := true,
          hasExited := true, lastExitCode := 143, stopSentAtMs := 105 }
      , { imageReady := true, containerCreated := true } ],
    failed := true, hasExited := true, lastExitCode := 143, exitRecordedForCycle := true }

private def stRbEnd : State :=
  { phase := .stopped,
    containers := [ { hasExited := true, lastExitCode := 143, stopSentAtMs := 105 }, {} ],
    failed := true, hasExited := true, lastExitCode := 143, exitRecordedForCycle := true }

private theorem foldl_evStart1_wSpec1 :
    evStart1.foldl (applyEvent wSpec1) (initState wSpec1.containerCount) = stStart1 := by
  have hinit : initState wSpec1.containerCount = { containers := [ {} ] } := rfl
  rw [hinit]
  unfold evStart1
  refine foldl_step
    { phase := .starting, desiredRunning := true, containers := [ {} ] }
    (by rfl) ?_
  refine foldl_step
    { phase := .starting, desiredRunning := true, netnsCreated := true,
      containers := [ {} ] }
    (by rfl) ?_
  refine foldl_step
    { phase := .starting, desiredRunning := true, netnsCreated := true,
      cniAdded := 1, containers := [ {} ] }
    (by rfl) ?_
  refine foldl_step
    { phase := .starting, desiredRunning := true, netnsCreated := true,
      cniAdded := 1, containers := [ { imageReady := true } ] }
    (by rfl) ?_
  refine foldl_step
    { phase := .starting, desiredRunning := true, netnsCreated := true,
      cniAdded := 1, containers := [ { imageReady := true, containerCreated := true } ] }
    (by rfl) ?_
  exact foldl_step stStart1 (by rfl) (by rfl)

private theorem run_evStopPre1 : run wSpec1 evStopPre1 = stStopPre1 := by
  rw [run]
  unfold evStopPre1
  rw [foldl_app (applyEvent wSpec1) evStart1 evStopPre1Tail (initState wSpec1.containerCount),
    foldl_evStart1_wSpec1]
  unfold evStopPre1Tail
  refine foldl_step
    { phase := .stopping, netnsCreated := true, cniAdded := 1,
      containers :=
        [ { imageReady := true, containerCreated := true,
            taskCreated := true, taskRunning := true } ],
      startedAtMs := 60 }
    (by rfl) ?_
  refine foldl_step
    { phase := .stopping, netnsCreated := true, cniAdded := 1,
      containers :=
        [ { imageReady := true, containerCreated := true,
            taskCreated := true, taskRunning := true,
            stopSent := true, stopSentAtMs := 80 } ],
      startedAtMs := 60 }
    (by rfl) ?_
  exact foldl_step stStopPre1 (by rfl) (by rfl)

private theorem step_retry1 : applyEvent wSpec1 stStopPre1 evFail1 = stRetry1 := rfl

private theorem step_ok1 : applyEvent wSpec1 stRetry1 evOk1 = stOk1 := rfl

private theorem step_end1 : evPost1.foldl (applyEvent wSpec1) stOk1 = stEnd1 := by
  unfold evPost1
  refine foldl_step
    { phase := .stopping, netnsCreated := true, cniAdded := 1,
      containers := [ { hasExited := true, stopSentAtMs := 80 } ],
      cleanupErrors := 1, hasExited := true, startedAtMs := 60 }
    (by rfl) ?_
  refine foldl_step
    { phase := .stopping, netnsCreated := true,
      containers := [ { hasExited := true, stopSentAtMs := 80 } ],
      cleanupErrors := 1, hasExited := true, startedAtMs := 60 }
    (by rfl) ?_
  exact foldl_step stEnd1 (by rfl) (by rfl)

private theorem step_fourFails1 :
    evFourDeleteFails1.foldl (applyEvent wSpec1) stStopPre1 = stFourFails1 := by
  unfold evFourDeleteFails1
  refine foldl_step stRetry1 (by exact step_retry1) ?_
  refine foldl_step
    { phase := .stopping, netnsCreated := true, cniAdded := 1,
      containers :=
        [ { imageReady := true, containerCreated := true, taskCreated := true,
            stopSent := true, hasExited := true, stopSentAtMs := 80,
            taskDeleteAttempts := 2, taskDeleteRetryAtMs := 400 } ],
      cleanupErrors := 2, hasExited := true, startedAtMs := 60 }
    (by rfl) ?_
  refine foldl_step
    { phase := .stopping, netnsCreated := true, cniAdded := 1,
      containers :=
        [ { imageReady := true, containerCreated := true, taskCreated := true,
            stopSent := true, hasExited := true, stopSentAtMs := 80,
            taskDeleteAttempts := 3, taskDeleteRetryAtMs := 800 } ],
      cleanupErrors := 3, hasExited := true, startedAtMs := 60 }
    (by rfl) ?_
  exact foldl_step stFourFails1 (by rfl) (by rfl)

private theorem step_fifthFail1 :
    applyEvent wSpec1 stFourFails1 evFifthFail1 = stFifthFail1 := rfl

private theorem foldl_evStart1_wSpec1Bo :
    evStart1.foldl (applyEvent wSpec1Bo) (initState wSpec1Bo.containerCount) = stStart1 := by
  have hinit : initState wSpec1Bo.containerCount = { containers := [ {} ] } := rfl
  rw [hinit]
  unfold evStart1
  refine foldl_step
    { phase := .starting, desiredRunning := true, containers := [ {} ] }
    (by rfl) ?_
  refine foldl_step
    { phase := .starting, desiredRunning := true, netnsCreated := true,
      containers := [ {} ] }
    (by rfl) ?_
  refine foldl_step
    { phase := .starting, desiredRunning := true, netnsCreated := true,
      cniAdded := 1, containers := [ {} ] }
    (by rfl) ?_
  refine foldl_step
    { phase := .starting, desiredRunning := true, netnsCreated := true,
      cniAdded := 1, containers := [ { imageReady := true } ] }
    (by rfl) ?_
  refine foldl_step
    { phase := .starting, desiredRunning := true, netnsCreated := true,
      cniAdded := 1, containers := [ { imageReady := true, containerCreated := true } ] }
    (by rfl) ?_
  exact foldl_step stStart1 (by rfl) (by rfl)

private theorem run_evBoPre1 : run wSpec1Bo evBoPre1 = stBoPre1 := by
  rw [run]
  unfold evBoPre1
  rw [foldl_app (applyEvent wSpec1Bo) evStart1 evBoExit1 (initState wSpec1Bo.containerCount),
    foldl_evStart1_wSpec1Bo]
  rfl

private theorem step_boFail1 : applyEvent wSpec1Bo stBoPre1 evBoFail1 = stBoFail1 := rfl

private theorem step_boFail2 : applyEvent wSpec1Bo stBoFail1 evBoFail2 = stBoFail2 := rfl

private theorem run_evStart2Pre9 : run (wSpec2 .never) evStart2Pre9 = stStart2Pre9 := by
  have hinit : initState (wSpec2 .never).containerCount = { containers := [ {}, {} ] } := rfl
  rw [run, hinit]
  unfold evStart2Pre9
  refine foldl_step
    { phase := .starting, desiredRunning := true,
      containers := [ {}, {} ] }
    (by rfl) ?_
  refine foldl_step
    { phase := .starting, desiredRunning := true, netnsCreated := true,
      containers := [ {}, {} ] }
    (by rfl) ?_
  refine foldl_step
    { phase := .starting, desiredRunning := true, netnsCreated := true,
      cniAdded := 1, containers := [ {}, {} ] }
    (by rfl) ?_
  refine foldl_step
    { phase := .starting, desiredRunning := true, netnsCreated := true,
      cniAdded := 2, containers := [ {}, {} ] }
    (by rfl) ?_
  refine foldl_step
    { phase := .starting, desiredRunning := true, netnsCreated := true,
      cniAdded := 2, containers := [ { imageReady := true }, {} ] }
    (by rfl) ?_
  refine foldl_step
    { phase := .starting, desiredRunning := true, netnsCreated := true,
      cniAdded := 2, containers := [ { imageReady := true }, { imageReady := true } ] }
    (by rfl) ?_
  refine foldl_step
    { phase := .starting, desiredRunning := true, netnsCreated := true,
      cniAdded := 2,
      containers :=
        [ { imageReady := true, containerCreated := true }
        , { imageReady := true } ] }
    (by rfl) ?_
  refine foldl_step
    { phase := .starting, desiredRunning := true, netnsCreated := true,
      cniAdded := 2,
      containers :=
        [ { imageReady := true, containerCreated := true }
        , { imageReady := true, containerCreated := true } ] }
    (by rfl) ?_
  exact foldl_step stStart2Pre9 (by rfl) (by rfl)

private theorem step_rbLeak : applyEvent (wSpec2 .never) stStart2Pre9 evLeak2 = stRbLeak := rfl

private theorem step_rbTerm0 : evRbTerm0.foldl (applyEvent (wSpec2 .never)) stRbLeak = stRb1 := by
  unfold evRbTerm0
  refine foldl_step
    { phase := .rollingBack, netnsCreated := true, cniAdded := 2,
      containers :=
        [ { imageReady := true, containerCreated := true, taskCreated := true, taskRunning := true,
            stopSent := true, stopSentAtMs := 105 }
        , { imageReady := true, containerCreated := true, taskCreated := true } ],
      failed := true }
    (by rfl) ?_
  exact foldl_step stRb1 (by rfl) (by rfl)

private theorem step_rbDel1 : evRbDel1.foldl (applyEvent (wSpec2 .never)) stRb1 = stRb2 := rfl

private theorem step_rbDel0 : evRbDel0.foldl (applyEvent (wSpec2 .never)) stRb2 = stRb3 := rfl

private theorem step_rbRest : evRbRest.foldl (applyEvent (wSpec2 .never)) stRb3 = stRbEnd := by
  unfold evRbRest
  refine foldl_step
    { phase := .rollingBack, netnsCreated := true, cniAdded := 2,
      containers :=
        [ { imageReady := true, containerCreated := true,
            hasExited := true, lastExitCode := 143, stopSentAtMs := 105 }
        , {} ],
      failed := true, hasExited := true, lastExitCode := 143, exitRecordedForCycle := true }
    (by rfl) ?_
  refine foldl_step
    { phase := .rollingBack, netnsCreated := true, cniAdded := 2,
      containers := [ { hasExited := true, lastExitCode := 143, stopSentAtMs := 105 }, {} ],
      failed := true, hasExited := true, lastExitCode := 143, exitRecordedForCycle := true }
    (by rfl) ?_
  refine foldl_step
    { phase := .rollingBack, netnsCreated := true, cniAdded := 1,
      containers := [ { hasExited := true, lastExitCode := 143, stopSentAtMs := 105 }, {} ],
      failed := true, hasExited := true, lastExitCode := 143, exitRecordedForCycle := true }
    (by rfl) ?_
  refine foldl_step
    { phase := .rollingBack, netnsCreated := true,
      containers := [ { hasExited := true, lastExitCode := 143, stopSentAtMs := 105 }, {} ],
      failed := true, hasExited := true, lastExitCode := 143, exitRecordedForCycle := true }
    (by rfl) ?_
  exact foldl_step stRbEnd (by rfl) (by rfl)

private theorem task_delete_retry_witness_1 :
    ∃ (spec : Spec) (evsPre evsPost : List Event) (evFail evPremCtr evOk : Event),
      spec.deleteTaskMaxRetries = 0 ∧
      spec.deleteTaskBackoffBaseMs = 0 ∧
      spec.deleteTaskBackoffMaxMs = 0 ∧
      evFail.kind = .taskDeleted ∧ evFail.ok = false ∧
      evPremCtr.kind = .containerDeleted ∧
      evOk.kind = .taskDeleted ∧ evOk.ok = true ∧
      let sPre := run spec evsPre
      let sRetry := applyEvent spec sPre evFail
      let sOk := applyEvent spec sRetry evOk
      let sEnd := evsPost.foldl (applyEvent spec) sOk
      sRetry.phase = .stopping ∧
      sRetry.failed = false ∧
      sRetry.cleanupErrors = 1 ∧
      (∃ c, sRetry.containers[0]? = some c ∧
        c.taskCreated = true ∧ c.taskDeleteAttempts = 1 ∧ c.taskDeleteRetryAtMs = 200) ∧
      nextStep spec sRetry 199 = .wait 200 ∧
      nextStep spec sRetry 200 = .deleteTask 0 ∧
      applyEvent spec sRetry evPremCtr = sRetry ∧
      (∃ c, sOk.containers[0]? = some c ∧
        c.taskCreated = false ∧ c.taskDeleteAttempts = 0 ∧ c.taskDeleteRetryAtMs = 0) ∧
      nextStep spec sOk 200 = .deleteContainer 0 ∧
      sEnd.phase = .stopped ∧
      resourcesEmpty sEnd = true ∧
      sEnd.cleanupErrors = 1 := by
  refine ⟨wSpec1, evStopPre1, evPost1, evFail1, evPremCtr1, evOk1,
    rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, ?_⟩
  simp only [run_evStopPre1, step_retry1, step_ok1, step_end1]
  refine ⟨rfl, rfl, rfl,
    ⟨slotRetry1, rfl, rfl, rfl, rfl⟩,
    rfl, rfl, rfl,
    ⟨slotOk1, rfl, rfl, rfl, rfl⟩,
    rfl, rfl, rfl, rfl⟩

private theorem task_delete_retry_witness_2 :
    ∃ (spec : Spec) (evsPre evsFourFails : List Event) (evFifthFail evPremCtr : Event),
      spec.deleteTaskMaxRetries = 0 ∧
      evFifthFail.kind = .taskDeleted ∧ evFifthFail.ok = false ∧
      evPremCtr.kind = .containerDeleted ∧
      let sPre := run spec evsPre
      let s4 := evsFourFails.foldl (applyEvent spec) sPre
      let sFail := applyEvent spec s4 evFifthFail
      s4.phase = .stopping ∧
      s4.cleanupErrors = 4 ∧
      nextStep spec s4 1599 = .wait 1600 ∧
      nextStep spec s4 1600 = .deleteTask 0 ∧
      sFail.phase = .teardownFailed ∧
      sFail.failed = true ∧
      sFail.desiredRunning = false ∧
      sFail.cleanupErrors = 5 ∧
      resourcesEmpty sFail = false ∧
      wellFormed spec sFail = true ∧
      nextStep spec sFail 2000 = .none ∧
      applyEvent spec sFail evPremCtr = sFail ∧
      (∃ c, sFail.containers[0]? = some c ∧
        c.taskCreated = true ∧ c.taskDeleteAttempts = 5 ∧ c.taskDeleteRetryAtMs = 0) := by
  refine ⟨wSpec1, evStopPre1, evFourDeleteFails1, evFifthFail1, evPremCtr2,
    rfl, rfl, rfl, rfl, ?_⟩
  simp only [run_evStopPre1, step_fourFails1, step_fifthFail1]
  refine ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
    by decide, rfl, rfl,
    ⟨slotFifthFail1, rfl, rfl, rfl, rfl⟩⟩

private theorem task_delete_retry_witness_3 :
    ∃ (spec : Spec) (evsPre : List Event) (evFail1 evFail2 : Event),
      spec.restartPolicy = .onFailure ∧
      spec.deleteTaskMaxRetries = 1 ∧
      evFail1.kind = .taskDeleted ∧ evFail1.ok = false ∧
      evFail2.kind = .taskDeleted ∧ evFail2.ok = false ∧
      let sBo := run spec evsPre
      let s1 := applyEvent spec sBo evFail1
      let sFail := applyEvent spec s1 evFail2
      sBo.phase = .backoff ∧
      s1.phase = .backoff ∧
      nextStep spec s1 149 = .wait 150 ∧
      nextStep spec s1 150 = .deleteTask 0 ∧
      sFail.phase = .teardownFailed ∧
      sFail.failed = true ∧
      sFail.desiredRunning = false ∧
      nextStep spec sFail 2000 = .none := by
  refine ⟨wSpec1Bo, evBoPre1, evBoFail1, evBoFail2,
    rfl, rfl, rfl, rfl, rfl, rfl, ?_⟩
  simp only [run_evBoPre1, step_boFail1, step_boFail2]
  exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

private theorem task_delete_retry_witness_4 :
    ∃ (spec : Spec) (evsPre : List Event) (evLeak : Event)
        (evsTerm0 evsDel1 evsDel0 evsRest : List Event),
      spec.containerCount = 2 ∧
      evLeak.kind = .taskStartFailed ∧ evLeak.containerIndex = 1 ∧ evLeak.taskCreated = true ∧
      let sRb := applyEvent spec (run spec evsPre) evLeak
      let s1 := evsTerm0.foldl (applyEvent spec) sRb
      let s2 := evsDel1.foldl (applyEvent spec) s1
      let s3 := evsDel0.foldl (applyEvent spec) s2
      let sEnd := evsRest.foldl (applyEvent spec) s3
      sRb.phase = .rollingBack ∧
      sRb.failed = true ∧
      nextStep spec sRb 100 = .termTask 0 ∧
      nextStep spec s1 120 = .deleteTask 1 ∧
      nextStep spec s2 130 = .deleteTask 0 ∧
      nextStep spec s3 140 = .deleteContainer 1 ∧
      sEnd.phase = .stopped ∧
      resourcesEmpty sEnd = true := by
  refine ⟨wSpec2 .never, evStart2Pre9, evLeak2, evRbTerm0, evRbDel1, evRbDel0, evRbRest,
    rfl, rfl, rfl, rfl, ?_⟩
  simp only [run_evStart2Pre9, step_rbLeak, step_rbTerm0, step_rbDel1, step_rbDel0, step_rbRest]
  exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

theorem task_delete_retry_witness :
    (∃ (spec : Spec) (evsPre evsPost : List Event) (evFail evPremCtr evOk : Event),
      spec.deleteTaskMaxRetries = 0 ∧
      spec.deleteTaskBackoffBaseMs = 0 ∧
      spec.deleteTaskBackoffMaxMs = 0 ∧
      evFail.kind = .taskDeleted ∧ evFail.ok = false ∧
      evPremCtr.kind = .containerDeleted ∧
      evOk.kind = .taskDeleted ∧ evOk.ok = true ∧
      let sPre := run spec evsPre
      let sRetry := applyEvent spec sPre evFail
      let sOk := applyEvent spec sRetry evOk
      let sEnd := evsPost.foldl (applyEvent spec) sOk
      sRetry.phase = .stopping ∧
      sRetry.failed = false ∧
      sRetry.cleanupErrors = 1 ∧
      (∃ c, sRetry.containers[0]? = some c ∧
        c.taskCreated = true ∧ c.taskDeleteAttempts = 1 ∧ c.taskDeleteRetryAtMs = 200) ∧
      nextStep spec sRetry 199 = .wait 200 ∧
      nextStep spec sRetry 200 = .deleteTask 0 ∧
      applyEvent spec sRetry evPremCtr = sRetry ∧
      (∃ c, sOk.containers[0]? = some c ∧
        c.taskCreated = false ∧ c.taskDeleteAttempts = 0 ∧ c.taskDeleteRetryAtMs = 0) ∧
      nextStep spec sOk 200 = .deleteContainer 0 ∧
      sEnd.phase = .stopped ∧
      resourcesEmpty sEnd = true ∧
      sEnd.cleanupErrors = 1) ∧
    (∃ (spec : Spec) (evsPre evsFourFails : List Event) (evFifthFail evPremCtr : Event),
      spec.deleteTaskMaxRetries = 0 ∧
      evFifthFail.kind = .taskDeleted ∧ evFifthFail.ok = false ∧
      evPremCtr.kind = .containerDeleted ∧
      let sPre := run spec evsPre
      let s4 := evsFourFails.foldl (applyEvent spec) sPre
      let sFail := applyEvent spec s4 evFifthFail
      s4.phase = .stopping ∧
      s4.cleanupErrors = 4 ∧
      nextStep spec s4 1599 = .wait 1600 ∧
      nextStep spec s4 1600 = .deleteTask 0 ∧
      sFail.phase = .teardownFailed ∧
      sFail.failed = true ∧
      sFail.desiredRunning = false ∧
      sFail.cleanupErrors = 5 ∧
      resourcesEmpty sFail = false ∧
      wellFormed spec sFail = true ∧
      nextStep spec sFail 2000 = .none ∧
      applyEvent spec sFail evPremCtr = sFail ∧
      (∃ c, sFail.containers[0]? = some c ∧
        c.taskCreated = true ∧ c.taskDeleteAttempts = 5 ∧ c.taskDeleteRetryAtMs = 0)) ∧
    (∃ (spec : Spec) (evsPre : List Event) (evFail1 evFail2 : Event),
      spec.restartPolicy = .onFailure ∧
      spec.deleteTaskMaxRetries = 1 ∧
      evFail1.kind = .taskDeleted ∧ evFail1.ok = false ∧
      evFail2.kind = .taskDeleted ∧ evFail2.ok = false ∧
      let sBo := run spec evsPre
      let s1 := applyEvent spec sBo evFail1
      let sFail := applyEvent spec s1 evFail2
      sBo.phase = .backoff ∧
      s1.phase = .backoff ∧
      nextStep spec s1 149 = .wait 150 ∧
      nextStep spec s1 150 = .deleteTask 0 ∧
      sFail.phase = .teardownFailed ∧
      sFail.failed = true ∧
      sFail.desiredRunning = false ∧
      nextStep spec sFail 2000 = .none) ∧
    (∃ (spec : Spec) (evsPre : List Event) (evLeak : Event)
        (evsTerm0 evsDel1 evsDel0 evsRest : List Event),
      spec.containerCount = 2 ∧
      evLeak.kind = .taskStartFailed ∧ evLeak.containerIndex = 1 ∧ evLeak.taskCreated = true ∧
      let sRb := applyEvent spec (run spec evsPre) evLeak
      let s1 := evsTerm0.foldl (applyEvent spec) sRb
      let s2 := evsDel1.foldl (applyEvent spec) s1
      let s3 := evsDel0.foldl (applyEvent spec) s2
      let sEnd := evsRest.foldl (applyEvent spec) s3
      sRb.phase = .rollingBack ∧
      sRb.failed = true ∧
      nextStep spec sRb 100 = .termTask 0 ∧
      nextStep spec s1 120 = .deleteTask 1 ∧
      nextStep spec s2 130 = .deleteTask 0 ∧
      nextStep spec s3 140 = .deleteContainer 1 ∧
      sEnd.phase = .stopped ∧
      resourcesEmpty sEnd = true) :=
  ⟨task_delete_retry_witness_1, task_delete_retry_witness_2,
    task_delete_retry_witness_3, task_delete_retry_witness_4⟩

-- Reachable 2-container non-vacuity examples for every theorem with hypotheses.

/-- Reachable 2-container `.running` state satisfies `WellFormed` (for `step_preserves_hierarchy`,
`restart_policy_sound`, `backoff_resets_after_healthy_run`). -/
example :
    let spec := wSpec2 .onFailure
    let s := run spec evStart2
    WellFormed spec s ∧ s.phase = .running ∧
      ∃ c, s.containers[1]? = some c ∧ c.taskRunning = true ∧
        s.startedAtMs + spec.backoffResetMs ≤ 5100 := by
  refine ⟨wellFormed_sound _ _ (by decide), rfl, _, rfl, rfl, by decide⟩

/-- Reachable 2-container states satisfy `multi_container_forward_order` with non-vacuous `j = 0 < 1`. -/
example :
    let spec := wSpec2 .never
    let sImg := run spec (evStart2.take 5)
    let sCon := run spec (evStart2.take 7)
    let sTask := run spec (evStart2.take 9)
    WellFormed spec sImg ∧ nextStep spec sImg 60 = .ensureImage 1 ∧
    WellFormed spec sCon ∧ nextStep spec sCon 80 = .createContainer 1 ∧
    WellFormed spec sTask ∧ nextStep spec sTask 100 = .startTask 1 := by
  exact ⟨wellFormed_sound _ _ (by decide), rfl,
    wellFormed_sound _ _ (by decide), rfl,
    wellFormed_sound _ _ (by decide), rfl⟩

/-- Reachable 2-container states satisfy `multi_container_reverse_teardown_order`,
`delete_container_requires_task_stopped`, `del_cni_reverse_and_safe`, `remove_netns_requires_clean_stack`,
`kill_requires_grace_elapsed`, and `stopped_has_no_leaks` with non-vacuous `j = 1 > 0`. -/
example :
    let spec := wSpec2 .never
    let sStop := applyEvent spec (run spec evStart2) { kind := .stopRequested, nowMs := 110 }
    let sTerm0 := (evTeardown2.take 2).foldl (applyEvent spec) sStop
    let sKill0 := applyEvent spec sTerm0 { kind := .termSent, nowMs := 140, containerIndex := 0 }
    let sDelT0 := (evTeardown2.take 5).foldl (applyEvent spec) sStop
    let sDelC0 := (evTeardown2.take 7).foldl (applyEvent spec) sStop
    let sDelCni1 := (evTeardown2.take 8).foldl (applyEvent spec) sStop
    let sRem := evTeardown2.foldl (applyEvent spec) sStop
    let sEnd := applyEvent spec sRem { kind := .netnsRemoved, nowMs := 220, ok := true }
    WellFormed spec sTerm0 ∧ sTerm0.phase = .stopping ∧ nextStep spec sTerm0 140 = .termTask 0 ∧
    WellFormed spec sKill0 ∧ nextStep spec sKill0 240 = .killTask 0 ∧
    WellFormed spec sDelT0 ∧ sDelT0.phase = .stopping ∧ nextStep spec sDelT0 170 = .deleteTask 0 ∧
    WellFormed spec sDelC0 ∧ sDelC0.phase = .stopping ∧ nextStep spec sDelC0 190 = .deleteContainer 0 ∧
    nextStep spec sDelCni1 200 = .delCNI 1 ∧
    nextStep spec sRem 220 = .removeNetns ∧
    sEnd.phase = .stopped := by
  exact ⟨wellFormed_sound _ _ (by decide), rfl, rfl,
    wellFormed_sound _ _ (by decide), rfl,
    wellFormed_sound _ _ (by decide), rfl, rfl,
    wellFormed_sound _ _ (by decide), rfl, rfl,
    rfl, rfl, rfl⟩

/-- Reachable states satisfy the hypotheses of `task_delete_failure_retains_task_created`
and `teardown_failed_preserves_lifo`. -/
example :
    let spec := wSpec1
    let sPre := run spec evStopPre1
    let sFail := (evFourDeleteFails1 ++
      [ ({ kind := .taskDeleted, nowMs := 1600, containerIndex := 0, ok := false } : Event) ]).foldl
      (applyEvent spec) sPre
    isTeardownOrBackoff sPre.phase = true ∧
    (∀ x ∈ sPre.containers, x.taskRunning = false) ∧
    findLastIdx sPre.containers (fun x => x.taskCreated) = some 0 ∧
    (∃ c, sPre.containers[0]? = some c) ∧
    sFail.phase = .teardownFailed ∧
    WellFormed spec sFail := by
  have hFail :
      (evFourDeleteFails1 ++
        [ ({ kind := .taskDeleted, nowMs := 1600, containerIndex := 0, ok := false } : Event) ]).foldl
        (applyEvent wSpec1) stStopPre1 = stFifthFail1 := by
    rw [foldl_app (applyEvent wSpec1) evFourDeleteFails1
      [ ({ kind := .taskDeleted, nowMs := 1600, containerIndex := 0, ok := false } : Event) ]
      stStopPre1, step_fourFails1]
    exact step_fifthFail1
  simp only [run_evStopPre1, hFail]
  refine ⟨rfl, by decide, rfl, ⟨slotStopPre1, rfl⟩, rfl, wellFormed_sound _ _ (by decide)⟩

end Nayutar.Node
