import Nayutar.K8sMap
import Nayutar.Proofs.K8sMap.ValidIR

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

/-! ### Part 8: `encodeKRM` produces strictly key-sorted KRM (`krmTreeSorted`) -/

theorem encodeKrmMetadata_sorted (tenant : String) (m : MetaIR) (hm : ValidMeta m) :
    krmTreeSorted (.obj (encodeKrmMetadata tenant m)) := by
  unfold encodeKrmMetadata
  have hlabS : krmTreeSorted (KrmValue.obj (kvToKrmFields (sortKV m.labels))) := by
    rw [sortKV_of_pairwise hm.labelsSorted]
    exact kvToKrmFields_sorted hm.labelsSorted
  have hUidT : krmFldsTreeSorted (optKrm "uid" (m.uid.map KrmValue.str) .nil) :=
    optKrm_map_treeSorted (fun _ => trivial) trivial
  have hRevT : krmFldsTreeSorted (optKrm "resourceVersion" (m.revision.map (fun r => .str (posIntToStr r)))
      (optKrm "uid" (m.uid.map KrmValue.str) .nil)) :=
    optKrm_map_treeSorted (fun _ => trivial) hUidT
  have hGenT : krmFldsTreeSorted (encodeKrmMetadata tenant m) :=
    optKrm_map_treeSorted (fun _ => trivial)
      (optKrm_ite_none_treeSorted hlabS ⟨trivial, ⟨trivial, hRevT⟩⟩)
  have hUidS : krmFieldsSorted (optKrm "uid" (m.uid.map KrmValue.str) .nil) :=
    optKrm_sorted trivial trivial
  have hRevS : krmFieldsSorted (optKrm "resourceVersion" (m.revision.map (fun r => .str (posIntToStr r)))
      (optKrm "uid" (m.uid.map KrmValue.str) .nil)) :=
    optKrm_sorted (optKrm_allGt (by decide) trivial) hUidS
  have hNsGt : krmAllGt "namespace" (optKrm "resourceVersion" (m.revision.map (fun r => .str (posIntToStr r)))
      (optKrm "uid" (m.uid.map KrmValue.str) .nil)) :=
    optKrm_allGt (by decide) (optKrm_allGt (by decide) trivial)
  have hNmGt : krmAllGt "name" (.cons "namespace" (.str tenant)
      (optKrm "resourceVersion" (m.revision.map (fun r => .str (posIntToStr r)))
        (optKrm "uid" (m.uid.map KrmValue.str) .nil))) :=
    ⟨by decide, optKrm_allGt (by decide) (optKrm_allGt (by decide) trivial)⟩
  have hLbGt : krmAllGt "labels" (.cons "name" (.str m.name) (.cons "namespace" (.str tenant)
      (optKrm "resourceVersion" (m.revision.map (fun r => .str (posIntToStr r)))
        (optKrm "uid" (m.uid.map KrmValue.str) .nil)))) :=
    ⟨by decide, ⟨by decide, optKrm_allGt (by decide) (optKrm_allGt (by decide) trivial)⟩⟩
  have hGnGt : krmAllGt "generation" (optKrm "labels"
      (if m.labels.isEmpty then none else some (KrmValue.obj (kvToKrmFields (sortKV m.labels))))
      (.cons "name" (.str m.name) (.cons "namespace" (.str tenant)
        (optKrm "resourceVersion" (m.revision.map (fun r => .str (posIntToStr r)))
          (optKrm "uid" (m.uid.map KrmValue.str) .nil))))) :=
    optKrm_allGt (by decide) ⟨by decide, ⟨by decide, optKrm_allGt (by decide) (optKrm_allGt (by decide) trivial)⟩⟩
  exact ⟨optKrm_sorted hGnGt (optKrm_sorted hLbGt ⟨hNmGt, ⟨hNsGt, hRevS⟩⟩), hGenT⟩

theorem mkImmEnvKrm_sorted (k v : String) : krmTreeSorted (mkImmEnvKrm k v) :=
  ⟨⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩, ⟨trivial, ⟨trivial, trivial⟩⟩⟩

theorem mkRefEnvKrm_sorted (r : RefIR) (dk : String) : krmTreeSorted (mkRefEnvKrm r dk) :=
  ⟨⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩,
    ⟨trivial, ⟨⟨⟨trivial, trivial⟩, ⟨⟨⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩, ⟨trivial, ⟨trivial, trivial⟩⟩⟩, trivial⟩⟩, trivial⟩⟩⟩

theorem mkEnvFromKrm_sorted (r : RefIR) : krmTreeSorted (mkEnvFromKrm r) := by
  unfold mkEnvFromKrm
  cases r.targetKind with
  | configmap =>
    exact ⟨⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩, ⟨⟨⟨trivial, trivial⟩, ⟨trivial, trivial⟩⟩, ⟨trivial, trivial⟩⟩⟩
  | secret =>
    exact ⟨⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩, ⟨trivial, ⟨⟨⟨trivial, trivial⟩, ⟨trivial, trivial⟩⟩, trivial⟩⟩⟩

theorem envEntriesForContainer_sorted (env : List (String × String)) (rs : List RefIR) :
    ∀ v ∈ envEntriesForContainer env rs, krmTreeSorted v := by
  intro v hv
  unfold envEntriesForContainer at hv
  rcases List.mem_map.mp hv with ⟨p, hp, rfl⟩
  have hmem := (mem_sortKeyedKrm _ p).mp hp
  rcases List.mem_append.mp hmem with himm | href
  · rcases List.mem_map.mp himm with ⟨kv, _, rfl⟩
    exact mkImmEnvKrm_sorted kv.1 kv.2
  · rcases List.mem_filterMap.mp href with ⟨r, _, hopt⟩
    unfold envRefEntry at hopt
    cases hdk : r.dataKey with
    | none => rw [hdk] at hopt; cases hopt
    | some dk => rw [hdk] at hopt; cases hopt; exact mkRefEnvKrm_sorted r dk

theorem envFromEntriesForContainer_sorted (rs : List RefIR) :
    ∀ v ∈ envFromEntriesForContainer rs, krmTreeSorted v := by
  intro v hv
  unfold envFromEntriesForContainer at hv
  rcases List.mem_map.mp hv with ⟨p, hp, rfl⟩
  have hmem := (mem_sortKeyedKrm _ p).mp hp
  rcases List.mem_filterMap.mp hmem with ⟨r, _, hopt⟩
  unfold envFromEntry at hopt
  cases hdk : r.dataKey with
  | some _ => rw [hdk] at hopt; cases hopt
  | none => rw [hdk] at hopt; cases hopt; exact mkEnvFromKrm_sorted r

theorem encodeKrmContainer_sorted (c : ContainerSpecIR) (rs : List RefIR) :
    krmTreeSorted (.obj (encodeKrmContainer c rs)) := by
  unfold encodeKrmContainer; dsimp only
  have h7t : krmFldsTreeSorted (optKrm "workingDir" (c.workingDir.map KrmValue.str) .nil) :=
    optKrm_map_treeSorted (fun _ => trivial) trivial
  have h3t : krmFldsTreeSorted (optKrm "envFrom" (if (envFromEntriesForContainer rs).isEmpty then none else some (.arr (listToKrmArray (envFromEntriesForContainer rs))))
      (.cons "image" (.str c.image) (.cons "name" (.str c.name)
        (optKrm "workingDir" (c.workingDir.map KrmValue.str) .nil)))) :=
    optKrm_ite_none_treeSorted (v := .arr _) (krmArrSorted_listToKrmArray (envFromEntriesForContainer_sorted rs))
      ⟨trivial, ⟨trivial, h7t⟩⟩
  have h2t : krmFldsTreeSorted (optKrm "env" (if (envEntriesForContainer c.env rs).isEmpty then none else some (.arr (listToKrmArray (envEntriesForContainer c.env rs)))) _) :=
    optKrm_ite_none_treeSorted (v := .arr _) (krmArrSorted_listToKrmArray (envEntriesForContainer_sorted c.env rs)) h3t
  have h1t : krmFldsTreeSorted (optKrm "command" (if c.command.isEmpty then none else some (.arr (stringsToKrmArray c.command))) _) :=
    optKrm_ite_none_treeSorted (v := .arr _) (stringsToKrmArray_sorted c.command) h2t
  have h0t : krmFldsTreeSorted (optKrm "args" (if c.args.isEmpty then none else some (.arr (stringsToKrmArray c.args))) _) :=
    optKrm_ite_none_treeSorted (v := .arr _) (stringsToKrmArray_sorted c.args) h1t
  refine ⟨?_, h0t⟩
  exact optKrm_sorted (optKrm_allGt (by decide) (optKrm_allGt (by decide) (optKrm_allGt (by decide) ⟨by decide, ⟨by decide, optKrm_allGt (by decide) trivial⟩⟩)))
    (optKrm_sorted (optKrm_allGt (by decide) (optKrm_allGt (by decide) ⟨by decide, ⟨by decide, optKrm_allGt (by decide) trivial⟩⟩))
      (optKrm_sorted (optKrm_allGt (by decide) ⟨by decide, ⟨by decide, optKrm_allGt (by decide) trivial⟩⟩)
        (optKrm_sorted ⟨by decide, ⟨by decide, optKrm_allGt (by decide) trivial⟩⟩
          ⟨⟨by decide, optKrm_allGt (by decide) trivial⟩,
            ⟨optKrm_allGt (by decide) trivial, optKrm_sorted trivial trivial⟩⟩)))

theorem encodeKrmPodSpec_sorted (t : UnitTemplateIR) (rs : List RefIR) (pl : Option PlacementIR) :
    krmTreeSorted (.obj (encodeKrmPodSpec t rs pl)) := by
  unfold encodeKrmPodSpec; dsimp only
  have hcs : ∀ v ∈ t.containers.map (fun c => KrmValue.obj (encodeKrmContainer c (if t.containers.length == 1 then rs else []))),
      krmTreeSorted v := by
    intro v hv; rcases List.mem_map.mp hv with ⟨c, _, rfl⟩; exact encodeKrmContainer_sorted c _
  have h3t : krmFldsTreeSorted (optKrm "runtimeClassName"
      (if t.runtimeClass != "" && t.runtimeClass != defaultRuntimeClass then some (.str t.runtimeClass) else none)
      (.cons "terminationGracePeriodSeconds" (.int (t.stopGraceMs / 1000)) .nil)) :=
    optKrm_ite_some_treeSorted (v := .str _) trivial ⟨trivial, trivial⟩
  have h1t : krmFldsTreeSorted (optKrm "nodeName" (pl.map (fun p => .str p.node))
      (.cons "restartPolicy" (.str (encodeRestartPolicy t.restart)) _)) :=
    optKrm_map_treeSorted (fun _ => trivial) ⟨trivial, h3t⟩
  refine ⟨?_, ⟨krmArrSorted_listToKrmArray hcs, h1t⟩⟩
  exact ⟨optKrm_allGt (by decide) ⟨by decide, optKrm_allGt (by decide) ⟨by decide, trivial⟩⟩,
    optKrm_sorted ⟨by decide, optKrm_allGt (by decide) ⟨by decide, trivial⟩⟩
      ⟨optKrm_allGt (by decide) ⟨by decide, trivial⟩,
        optKrm_sorted ⟨by decide, trivial⟩ ⟨trivial, trivial⟩⟩⟩

theorem encodeKrmReplicaSetSpec_sorted (name : String) (s : WorkloadSpecIR) :
    krmTreeSorted (.obj (encodeKrmReplicaSetSpec name s)) := by
  unfold encodeKrmReplicaSetSpec; dsimp only
  have hsel : krmTreeSorted (.obj (.cons workloadSelectorLabelKey (.str name) .nil)) :=
    ⟨⟨trivial, trivial⟩, ⟨trivial, trivial⟩⟩
  have htm : krmTreeSorted (.obj (.cons "metadata" (.obj (.cons "labels" (.obj (.cons workloadSelectorLabelKey (.str name) .nil)) .nil))
      (.cons "spec" (.obj (encodeKrmPodSpec s.template s.refs none)) .nil))) :=
    ⟨⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩,
      ⟨⟨⟨trivial, trivial⟩, ⟨hsel, trivial⟩⟩, ⟨encodeKrmPodSpec_sorted s.template s.refs none, trivial⟩⟩⟩
  exact ⟨⟨⟨by decide, ⟨by decide, trivial⟩⟩, ⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩⟩,
    ⟨trivial, ⟨⟨⟨trivial, trivial⟩, ⟨hsel, trivial⟩⟩, ⟨htm, trivial⟩⟩⟩⟩

theorem encodeKrmNetpolRule_sorted (r : NetpolRuleIR) :
    krmTreeSorted (encodeKrmNetpolRule r) := by
  have hpeer : krmTreeSorted (.obj (encodeKrmNetpolPeerFields r.peer)) := by
    cases r.peer with
    | cidr _ => exact ⟨⟨trivial, trivial⟩, ⟨⟨⟨trivial, trivial⟩, ⟨trivial, trivial⟩⟩, trivial⟩⟩
    | tenant _ =>
      exact ⟨⟨trivial, trivial⟩, ⟨⟨⟨trivial, trivial⟩, ⟨⟨⟨trivial, trivial⟩, ⟨trivial, trivial⟩⟩, trivial⟩⟩, trivial⟩⟩
  have hports : ∀ x, encodeKrmNetpolPorts r.protocol r.ports = some x → krmTreeSorted x := by
    intro x hx
    unfold encodeKrmNetpolPorts at hx
    generalize r.protocol = rp at hx
    cases rp with
    | any | icmp => cases hx
    | tcp | udp =>
      generalize r.ports = rpt at hx
      cases rpt with
      | none =>
        cases hx
        exact ⟨⟨⟨trivial, trivial⟩, ⟨trivial, trivial⟩⟩, trivial⟩
      | some pr =>
        cases hx
        refine ⟨⟨?_, ?_⟩, trivial⟩
        · exact optKrm_sorted ⟨by decide, ⟨by decide, trivial⟩⟩ ⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩
        · by_cases hgt : pr.max > pr.min <;> simp [hgt, optKrm, krmFldsTreeSorted, krmTreeSorted]
  unfold encodeKrmNetpolRule; dsimp only
  cases r.direction with
  | ingress =>
    exact ⟨⟨optKrm_allGt (by decide) trivial, optKrm_sorted trivial trivial⟩,
      ⟨⟨hpeer, trivial⟩, optKrm_treeSorted hports trivial⟩⟩
  | egress =>
    exact ⟨optKrm_sorted ⟨by decide, trivial⟩ ⟨trivial, trivial⟩,
      optKrm_treeSorted hports ⟨⟨hpeer, trivial⟩, trivial⟩⟩

theorem encodeKrmNetpolSpec_sorted (s : NetpolSpecIR) :
    krmTreeSorted (.obj (encodeKrmNetpolSpec s)) := by
  unfold encodeKrmNetpolSpec; dsimp only
  have hintraIng : ∀ v ∈ (if s.intraTenant == .allow then
      [KrmValue.obj (.cons "from" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []),
      krmTreeSorted v := by
    intro v hv
    cases hi : s.intraTenant <;> simp [hi] at hv
    subst hv
    exact ⟨⟨trivial, trivial⟩, ⟨⟨⟨⟨trivial, trivial⟩, ⟨⟨trivial, trivial⟩, trivial⟩⟩, trivial⟩, trivial⟩⟩
  have hintraEgr : ∀ v ∈ (if s.intraTenant == .allow then
      [KrmValue.obj (.cons "to" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []),
      krmTreeSorted v := by
    intro v hv
    cases hi : s.intraTenant <;> simp [hi] at hv
    subst hv
    exact ⟨⟨trivial, trivial⟩, ⟨⟨⟨⟨trivial, trivial⟩, ⟨⟨trivial, trivial⟩, trivial⟩⟩, trivial⟩, trivial⟩⟩
  have hingAll : ∀ v ∈ ((if s.intraTenant == .allow then
      [KrmValue.obj (.cons "from" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []) ++
      (s.rules.filter (fun r => r.direction == .ingress)).map encodeKrmNetpolRule), krmTreeSorted v := by
    intro v hv
    rcases List.mem_append.mp hv with h1 | h2
    · exact hintraIng v h1
    · rcases List.mem_map.mp h2 with ⟨r, _, rfl⟩; exact encodeKrmNetpolRule_sorted r
  have hegrAll : ∀ v ∈ ((if s.intraTenant == .allow then
      [KrmValue.obj (.cons "to" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)] else []) ++
      (s.rules.filter (fun r => r.direction == .egress)).map encodeKrmNetpolRule), krmTreeSorted v := by
    intro v hv
    rcases List.mem_append.mp hv with h1 | h2
    · exact hintraEgr v h1
    · rcases List.mem_map.mp h2 with ⟨r, _, rfl⟩; exact encodeKrmNetpolRule_sorted r
  have htailS : krmFieldsSorted (.cons "podSelector" (.obj .nil)
      (.cons "policyTypes" (.arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) .nil)) :=
    ⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩
  have htailT : krmFldsTreeSorted (.cons "podSelector" (.obj .nil)
      (.cons "policyTypes" (.arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) .nil)) :=
    ⟨⟨trivial, trivial⟩, ⟨⟨trivial, ⟨trivial, trivial⟩⟩, trivial⟩⟩
  refine ⟨optKrm_sorted (optKrm_allGt (by decide) ⟨by decide, ⟨by decide, trivial⟩⟩)
      (optKrm_sorted ⟨by decide, ⟨by decide, trivial⟩⟩ htailS), ?_⟩
  exact optKrm_ite_none_treeSorted (krmArrSorted_listToKrmArray hegrAll)
    (optKrm_ite_none_treeSorted (krmArrSorted_listToKrmArray hingAll) htailT)

theorem encodeKrmCond_sorted (c : CondIR) : krmTreeSorted (encodeKrmCond c) := by
  unfold encodeKrmCond
  refine ⟨optKrm_sorted ⟨by decide, ⟨by decide, ⟨by decide, trivial⟩⟩⟩
      ⟨⟨by decide, ⟨by decide, trivial⟩⟩, ⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩⟩,
    optKrm_map_treeSorted (fun _ => trivial)
      ⟨trivial, ⟨trivial, ⟨trivial, trivial⟩⟩⟩⟩

theorem encodeKrmConds_sorted (cs : List CondIR) : krmArrSorted (encodeKrmConds cs) := by
  unfold encodeKrmConds
  exact krmArrSorted_listToKrmArray (fun v hv => by
    rcases List.mem_map.mp hv with ⟨c, _, rfl⟩; exact encodeKrmCond_sorted c)

theorem encodeKrmReplicaSetStatus_sorted (s : WorkloadStatusIR) :
    krmTreeSorted (.obj (encodeKrmReplicaSetStatus s)) := by
  unfold encodeKrmReplicaSetStatus
  have h3t := optKrm_map_treeSorted (k := "replicas") (o := s.currentUnits) (f := KrmValue.int)
    (rest := .nil) (fun _ => trivial) trivial
  have h2t := optKrm_map_treeSorted (k := "readyReplicas") (o := s.readyUnits) (f := KrmValue.int)
    (fun _ => trivial) h3t
  have h1t := optKrm_map_treeSorted (k := "observedGeneration") (o := s.observedGeneration) (f := KrmValue.int)
    (fun _ => trivial) h2t
  have h0t := optKrm_ite_none_treeSorted (k := "conditions") (c := s.conditions.isEmpty)
    (v := .arr (encodeKrmConds s.conditions)) (encodeKrmConds_sorted s.conditions) h1t
  refine ⟨?_, h0t⟩
  exact optKrm_sorted (optKrm_allGt (by decide) (optKrm_allGt (by decide) (optKrm_allGt (by decide) trivial)))
    (optKrm_sorted (optKrm_allGt (by decide) (optKrm_allGt (by decide) trivial))
      (optKrm_sorted (optKrm_allGt (by decide) trivial) (optKrm_sorted trivial trivial)))

theorem encodeKrmContainerStatus_sorted (rc : Option Int) (cs : ContainerStatusIR) :
    krmTreeSorted (encodeKrmContainerStatus rc cs) := by
  unfold encodeKrmContainerStatus; dsimp only
  have hstSorted : krmTreeSorted (if cs.state == "running" then .obj (.cons "running" (.obj .nil) .nil)
      else if cs.state == "exited" then .obj (.cons "terminated" (.obj (.cons "exitCode" (.int (cs.lastExitCode.getD 0)) .nil)) .nil)
      else .obj (.cons "waiting" (.obj .nil) .nil)) := by
    split
    · exact ⟨⟨trivial, trivial⟩, ⟨⟨trivial, trivial⟩, trivial⟩⟩
    · split
      · exact ⟨⟨trivial, trivial⟩, ⟨⟨⟨trivial, trivial⟩, ⟨trivial, trivial⟩⟩, trivial⟩⟩
      · exact ⟨⟨trivial, trivial⟩, ⟨⟨trivial, trivial⟩, trivial⟩⟩
  have hlsSorted : ∀ y, (if cs.state != "exited" then
      cs.lastExitCode.map (fun ec => KrmValue.obj (.cons "terminated" (.obj (.cons "exitCode" (.int ec) .nil)) .nil))
      else none) = some y → krmTreeSorted y := by
    intro y hy
    split at hy
    · cases hle : cs.lastExitCode with
      | none => rw [hle] at hy; cases hy
      | some _ => rw [hle] at hy; cases hy; exact ⟨⟨trivial, trivial⟩, ⟨⟨⟨trivial, trivial⟩, ⟨trivial, trivial⟩⟩, trivial⟩⟩
    · cases hy
  refine ⟨?_, ?_⟩
  · exact optKrm_sorted ⟨by decide, optKrm_allGt (by decide) ⟨by decide, trivial⟩⟩
      ⟨optKrm_allGt (by decide) ⟨by decide, trivial⟩,
        optKrm_sorted ⟨by decide, trivial⟩ ⟨trivial, trivial⟩⟩
  · exact optKrm_treeSorted hlsSorted ⟨trivial,
      optKrm_map_treeSorted (fun _ => trivial) ⟨hstSorted, trivial⟩⟩

theorem encodeKrmPodStatus_sorted (s : UnitStatusIR) :
    krmTreeSorted (.obj (encodeKrmPodStatus s)) := by
  unfold encodeKrmPodStatus; dsimp only
  have hcsSorted : ∀ x,
      (if s.containers.isEmpty then none
       else some (KrmValue.arr (listToKrmArray ((sortContainerStatuses s.containers).map (encodeKrmContainerStatus s.restartCount))))) = some x →
      krmTreeSorted x := by
    intro x hx
    split at hx
    · cases hx
    · cases hx
      exact krmArrSorted_listToKrmArray (fun v hv => by
        rcases List.mem_map.mp hv with ⟨c, _, rfl⟩
        exact encodeKrmContainerStatus_sorted s.restartCount c)
  have h3t := optKrm_map_treeSorted (k := "phase") (o := s.phase) (f := fun p => .str (encodePodPhase p))
    (rest := .nil) (fun _ => trivial) trivial
  have h2t := optKrm_map_treeSorted (k := "observedGeneration") (o := s.observedGeneration) (f := KrmValue.int)
    (fun _ => trivial) h3t
  have h1t := optKrm_treeSorted (k := "containerStatuses") (v := _) hcsSorted h2t
  have h0t := optKrm_ite_none_treeSorted (k := "conditions") (c := s.conditions.isEmpty)
    (v := .arr (encodeKrmConds s.conditions)) (encodeKrmConds_sorted s.conditions) h1t
  refine ⟨?_, h0t⟩
  exact optKrm_sorted (optKrm_allGt (by decide) (optKrm_allGt (by decide) (optKrm_allGt (by decide) trivial)))
    (optKrm_sorted (optKrm_allGt (by decide) (optKrm_allGt (by decide) trivial))
      (optKrm_sorted (optKrm_allGt (by decide) trivial) (optKrm_sorted trivial trivial)))

theorem encodeKRM_sorted (tenant : String) (ir : EnvelopeIR) (hval : ValidIR ir) :
    krmTreeSorted (encodeKRM tenant ir).primary := by
  obtain ⟨hm, hbody⟩ := hval
  have hmS := encodeKrmMetadata_sorted tenant ir.envMeta hm
  unfold encodeKRM
  cases hb : ir.body with
  | workload ws st =>
    rw [hb] at hbody
    dsimp only
    have hstT : ∀ x, st.bind (fun y => if hasWorkloadStatusData y then some (KrmValue.obj (encodeKrmReplicaSetStatus y)) else none) = some x →
        krmTreeSorted x := by
      intro x hx; cases st with
      | none => cases hx
      | some s =>
        simp only [Option.bind_some] at hx
        split at hx
        · cases hx; exact encodeKrmReplicaSetStatus_sorted s
        · cases hx
    exact ⟨⟨⟨by decide, ⟨by decide, ⟨by decide, optKrm_allGt (by decide) trivial⟩⟩⟩,
        ⟨⟨by decide, ⟨by decide, optKrm_allGt (by decide) trivial⟩⟩,
          ⟨⟨by decide, optKrm_allGt (by decide) trivial⟩,
            ⟨optKrm_allGt (by decide) trivial, optKrm_sorted trivial trivial⟩⟩⟩⟩,
      ⟨trivial, ⟨trivial, ⟨hmS, ⟨encodeKrmReplicaSetSpec_sorted ir.envMeta.name ws, optKrm_treeSorted hstT trivial⟩⟩⟩⟩⟩
  | unit us st =>
    rw [hb] at hbody
    dsimp only
    have hstT : ∀ x, st.bind (fun y => if hasUnitStatusData y then some (KrmValue.obj (encodeKrmPodStatus y)) else none) = some x →
        krmTreeSorted x := by
      intro x hx; cases st with
      | none => cases hx
      | some s =>
        simp only [Option.bind_some] at hx
        split at hx
        · cases hx; exact encodeKrmPodStatus_sorted s
        · cases hx
    exact ⟨⟨⟨by decide, ⟨by decide, ⟨by decide, optKrm_allGt (by decide) trivial⟩⟩⟩,
        ⟨⟨by decide, ⟨by decide, optKrm_allGt (by decide) trivial⟩⟩,
          ⟨⟨by decide, optKrm_allGt (by decide) trivial⟩,
            ⟨optKrm_allGt (by decide) trivial, optKrm_sorted trivial trivial⟩⟩⟩⟩,
      ⟨trivial, ⟨trivial, ⟨hmS, ⟨encodeKrmPodSpec_sorted us.template us.refs us.placement, optKrm_treeSorted hstT trivial⟩⟩⟩⟩⟩
  | secret dm =>
    rw [hb] at hbody
    obtain ⟨_, hpw, _⟩ := hbody
    dsimp only
    have hdS : krmTreeSorted (KrmValue.obj (kvToKrmSecretFields (sortKV dm))) := by
      rw [sortKV_of_pairwise hpw]; exact kvToKrmSecretFields_sorted hpw
    exact ⟨⟨optKrm_allGt (by decide) ⟨by decide, ⟨by decide, trivial⟩⟩,
        optKrm_sorted ⟨by decide, ⟨by decide, trivial⟩⟩ ⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩⟩,
      ⟨trivial, optKrm_ite_none_treeSorted hdS ⟨trivial, ⟨hmS, trivial⟩⟩⟩⟩
  | configmap dm =>
    rw [hb] at hbody
    obtain ⟨_, hpw, _⟩ := hbody
    dsimp only
    have hdS : krmTreeSorted (KrmValue.obj (kvToKrmFields (sortKV dm))) := by
      rw [sortKV_of_pairwise hpw]; exact kvToKrmFields_sorted hpw
    exact ⟨⟨optKrm_allGt (by decide) ⟨by decide, ⟨by decide, trivial⟩⟩,
        optKrm_sorted ⟨by decide, ⟨by decide, trivial⟩⟩ ⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩⟩,
      ⟨trivial, optKrm_ite_none_treeSorted hdS ⟨trivial, ⟨hmS, trivial⟩⟩⟩⟩
  | networkpolicy ns =>
    rw [hb] at hbody
    dsimp only
    exact ⟨⟨⟨by decide, ⟨by decide, ⟨by decide, trivial⟩⟩⟩,
        ⟨⟨by decide, ⟨by decide, trivial⟩⟩, ⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩⟩⟩,
      ⟨trivial, ⟨trivial, ⟨hmS, ⟨encodeKrmNetpolSpec_sorted ns, trivial⟩⟩⟩⟩⟩



end Nayutar.K8sMap.Proof
