import Nayutar.K8sMap
import Nayutar.Proofs.OrderedSet
import Nayutar.Proofs.K8sMap.ValidIR

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

theorem kvToFields_unique_and_sorted : ∀ {xs : List (String × String)},
    xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) →
    fieldsSorted (kvToFields xs) ∧ Fields.unique (kvToFields xs) = true ∧
    Nayutar.Envelope.allStrings (kvToFields xs) = true
  | [], _ => ⟨trivial, rfl, rfl⟩
  | p :: ps, hp => by
    simp only [List.pairwise_cons] at hp
    obtain ⟨ihs, ihu, iha⟩ := kvToFields_unique_and_sorted hp.2
    have hgt : fieldsAllGt p.1 (kvToFields ps) := by
      have hp1 := hp.1; clear hp ihs ihu iha
      induction ps with
      | nil => trivial
      | cons q qs ihq =>
        exact ⟨hp1 q List.mem_cons_self, ihq (fun z hz => hp1 z (List.mem_cons_of_mem q hz))⟩
    exact ⟨⟨hgt, ihs⟩, by simp [kvToFields, Fields.unique, Value.unique, ihu], by simp [kvToFields, Nayutar.Envelope.allStrings, iha]⟩

theorem kvToFields_kvMapOk {ck : String → Bool} : ∀ {xs : List (String × String)},
    (∀ p ∈ xs, ck p.1 = true) → kvMapOk ck (kvToFields xs) = true
  | [], _ => rfl
  | p :: ps, h => by
    simp [kvToFields, kvMapOk, h p List.mem_cons_self,
      kvToFields_kvMapOk (fun q hq => h q (List.mem_cons_of_mem p hq))]

theorem stringsToValues_unique_and_allStrings : ∀ (xs : List String),
    (stringsToValues xs).unique = true ∧ valuesAllStrings false (stringsToValues xs) = true
  | [] => ⟨rfl, rfl⟩
  | s :: ss => by
    obtain ⟨ihu, iha⟩ := stringsToValues_unique_and_allStrings ss
    exact ⟨by simp only [stringsToValues, List.map_cons, listToValues, Values.unique, Value.unique, Bool.true_and]; exact ihu,
      by simp only [stringsToValues, List.map_cons, listToValues, valuesAllStrings]; exact iha⟩

theorem refsToFields_unique_and_schema {envKeys : List String} : ∀ {rs : List RefIR},
    ValidRefs envKeys rs →
    fieldsSorted (refsToFields rs) ∧ Fields.unique (refsToFields rs) = true ∧
    refsMapStructOk (refsToFields rs) = true ∧ refsMapTargetsOk (refsToFields rs) = true
  | [], _ => ⟨trivial, rfl, rfl, rfl⟩
  | r :: rs, ⟨hp, hok⟩ => by
    simp only [List.pairwise_cons] at hp
    have hvr := hok r List.mem_cons_self
    obtain ⟨ihs, ihu, ihst, ihtg⟩ :=
      refsToFields_unique_and_schema ⟨hp.2, fun q hq => hok q (List.mem_cons_of_mem r hq)⟩
    have hgt : fieldsAllGt r.key (refsToFields rs) := by
      have hp1 := hp.1; clear hp ihs ihu ihst ihtg hok
      induction rs with
      | nil => trivial
      | cons q qs ihq =>
        exact ⟨hp1 q List.mem_cons_self, ihq (fun z hz => hp1 z (List.mem_cons_of_mem q hz))⟩
    have htg : refTargetHeadMatches ["secret", "configmap"] r.toSegs = true := by
      unfold RefIR.toSegs
      cases r.dataKey <;> cases r.targetKind <;> rfl
    refine ⟨⟨hgt, ihs⟩, by simp [refsToFields, Fields.unique, Value.unique, ihu],
      by simp [refsToFields, refsMapStructOk, hvr.1, ihst],
      by simp [refsToFields, refsMapTargetsOk, htg, ihtg]⟩

theorem condsToFields_unique_and_ok : ∀ {cs : List CondIR},
    ValidConds cs →
    fieldsSorted (condsToFields cs) ∧ Fields.unique (condsToFields cs) = true ∧
    Nayutar.Envelope.condsOk (condsToFields cs) = true
  | [], _ => ⟨trivial, rfl, rfl⟩
  | c :: cs, ⟨hp, hok⟩ => by
    simp only [List.pairwise_cons] at hp
    have hvc := hok c List.mem_cons_self
    obtain ⟨ihs, ihu, ihok⟩ :=
      condsToFields_unique_and_ok ⟨hp.2, fun q hq => hok q (List.mem_cons_of_mem c hq)⟩
    have hgt : fieldsAllGt c.condType (condsToFields cs) := by
      have hp1 := hp.1; clear hp ihs ihu ihok hok
      induction cs with
      | nil => trivial
      | cons q qs ihq =>
        exact ⟨hp1 q List.mem_cons_self, ihq (fun z hz => hp1 z (List.mem_cons_of_mem q hz))⟩
    have hcu : (Value.record (condToFields c)).unique = true := by
      unfold condToFields
      cases c.since <;> simp [Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get]
    have hcok : Nayutar.Envelope.condOk (.record (condToFields c)) = true := by
      unfold Nayutar.Envelope.condOk condToFields
      have hst : (c.state == "true" || c.state == "false" || c.state == "unknown") = true := by
        rcases hvc.stateOk with h | h | h <;> simp [h]
      cases hsn : c.since with
      | none =>
        simp [Nayutar.Envelope.optField, Nayutar.Envelope.condKeysOk, Nayutar.Envelope.stateOk,
          Nayutar.Envelope.reasonOk, Nayutar.Envelope.optString, Fields.get, hst, hvc.reasonOk]
      | some sn =>
        simp [Nayutar.Envelope.optField, Nayutar.Envelope.condKeysOk, Nayutar.Envelope.stateOk,
          Nayutar.Envelope.reasonOk, Nayutar.Envelope.optString, Fields.get, hst, hvc.reasonOk,
          hvc.sinceOk sn hsn]
    refine ⟨⟨hgt, ihs⟩, by simp [condsToFields, Fields.unique, hcu, ihu],
      by simp [condsToFields, Nayutar.Envelope.condsOk, hvc.typeOk, hcok, ihok]⟩

theorem encodeEnvelopeMeta_unique_and_ok {m : MetaIR} (hm : ValidMeta m) :
    (Value.record (encodeEnvelopeMeta m)).unique = true ∧
    Nayutar.Envelope.metaOk (encodeEnvelopeMeta m) = true := by
  have hoptAllGt : ∀ {a k : String} {o : Option Value} {rest : Fields},
      Nayutar.Netpol.strLt a k = true → fieldsAllGt a rest → fieldsAllGt a (Nayutar.Envelope.optField k o rest) := by
    intro a k o rest hlt hr; cases o <;> simp [Nayutar.Envelope.optField, fieldsAllGt, hlt, hr]
  have hoptSorted : ∀ {k : String} {o : Option Value} {rest : Fields},
      fieldsAllGt k rest → fieldsSorted rest → fieldsSorted (Nayutar.Envelope.optField k o rest) := by
    intro k o rest hgt hs; cases o <;> simp [Nayutar.Envelope.optField, fieldsSorted, hgt, hs]
  have hsorted : fieldsSorted (encodeEnvelopeMeta m) := by
    unfold encodeEnvelopeMeta
    refine hoptSorted (hoptAllGt (by decide) ⟨by decide, hoptAllGt (by decide) ⟨by decide,
      hoptAllGt (by decide) (hoptAllGt (by decide) trivial)⟩⟩) ?_
    refine hoptSorted ⟨by decide, hoptAllGt (by decide) ⟨by decide,
      hoptAllGt (by decide) (hoptAllGt (by decide) trivial)⟩⟩ ?_
    refine ⟨hoptAllGt (by decide) ⟨by decide, hoptAllGt (by decide) (hoptAllGt (by decide) trivial)⟩, ?_⟩
    refine hoptSorted ⟨by decide, hoptAllGt (by decide) (hoptAllGt (by decide) trivial)⟩ ?_
    refine ⟨hoptAllGt (by decide) (hoptAllGt (by decide) trivial), ?_⟩
    refine hoptSorted (hoptAllGt (by decide) trivial) ?_
    exact hoptSorted trivial trivial
  obtain ⟨hlS, hlU, hlAll⟩ := kvToFields_unique_and_sorted hm.labelsSorted
  have hlabValU : (Value.record (kvToFields (sortKV m.labels))).unique = true := by
    rw [sortKV_of_pairwise hm.labelsSorted]
    simp [Value.unique, fieldsSorted_keysDistinct hlS, hlU]
  have hfu : Fields.unique (encodeEnvelopeMeta m) = true := by
    simp only [Value.unique, Bool.and_eq_true] at hlabValU
    unfold encodeEnvelopeMeta
    cases m.generation <;> cases kindGroup m.kind <;> cases m.labels.isEmpty <;> cases m.revision <;> cases m.uid <;>
      simp [Nayutar.Envelope.optField, Fields.unique, Value.unique, hlabValU.1, hlabValU.2]
  have hkeysOk : Nayutar.Envelope.metaKeysOk (encodeEnvelopeMeta m) = true := by
    unfold encodeEnvelopeMeta
    cases m.generation <;> cases kindGroup m.kind <;> cases m.labels.isEmpty <;> cases m.revision <;> cases m.uid <;>
      simp [Nayutar.Envelope.optField, Nayutar.Envelope.metaKeysOk]
  have hoptGet : ∀ (q k : String) (o : Option Value) (rest : Fields),
      (Nayutar.Envelope.optField k o rest).get q =
        if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
    intro q k o rest
    cases o <;> by_cases hkq : k = q <;> simp [Nayutar.Envelope.optField, Fields.get, hkq]
  have hidOk : Nayutar.Envelope.identityOk (encodeEnvelopeMeta m) = true := by
    unfold Nayutar.Envelope.identityOk encodeEnvelopeMeta
    have hgKind : (encodeEnvelopeMeta m).get "kind" = some (.str (kindName m.kind)) := by
      unfold encodeEnvelopeMeta
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; simp [Fields.get]
    have hgName : (encodeEnvelopeMeta m).get "name" = some (.str m.name) := by
      unfold encodeEnvelopeMeta
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "kind" ≠ "name"), ite_false]
      rw [hoptGet, ite_neg' (by decide)]; simp [Fields.get]
    have hgGrp : (encodeEnvelopeMeta m).get "group" = (kindGroup m.kind).map Value.str := by
      unfold encodeEnvelopeMeta
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
      cases kindGroup m.kind with
      | none =>
        simp only [Option.map_none, Fields.get, (by decide : "kind" ≠ "group"), ite_false]
        rw [hoptGet, ite_neg' (by decide)]
        simp only [Fields.get, (by decide : "name" ≠ "group"), ite_false]
        rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
      | some _ => rfl
    change (match (encodeEnvelopeMeta m).get "kind", (encodeEnvelopeMeta m).get "name" with
      | some (.str kind), some (.str name) =>
        match (encodeEnvelopeMeta m).get "group" with
        | none => Nayutar.Envelope.keyOk none kind name
        | some (.str g) => g != "core" && Nayutar.Envelope.keyOk (some g) kind name
        | some _ => false
      | _, _ => false) = true
    rw [hgKind, hgName, hgGrp]
    have hkok := hm.keyOk
    cases hk : m.kind <;> rw [hk] at hkok <;> simpa [kindGroup, kindName] using hkok
  have hlabOk : Nayutar.Envelope.labelsOk ((encodeEnvelopeMeta m).get "labels") = true := by
    unfold encodeEnvelopeMeta
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
    simp only [Fields.get, (by decide : "kind" ≠ "labels"), ite_false]
    rw [hoptGet, ite_pos' rfl]
    cases m.labels.isEmpty with
    | true =>
      simp only [ite_true, Fields.get, (by decide : "name" ≠ "labels"), ite_false]
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
    | false =>
      simp only [Bool.false_eq_true, ite_false, Nayutar.Envelope.labelsOk, sortKV_of_pairwise hm.labelsSorted, hlAll]
  have huidOk : Nayutar.Envelope.optString ((encodeEnvelopeMeta m).get "uid") Nayutar.Envelope.isUID = true := by
    unfold encodeEnvelopeMeta
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
    simp only [Fields.get, (by decide : "kind" ≠ "uid"), ite_false]
    rw [hoptGet, ite_neg' (by decide)]
    simp only [Fields.get, (by decide : "name" ≠ "uid"), ite_false]
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases hu : m.uid with
    | none => rfl
    | some u => simp [Nayutar.Envelope.optString, hm.uidOk u hu]
  have hrevOk : Nayutar.Envelope.optPositive ((encodeEnvelopeMeta m).get "revision") = true := by
    unfold encodeEnvelopeMeta
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
    simp only [Fields.get, (by decide : "kind" ≠ "revision"), ite_false]
    rw [hoptGet, ite_neg' (by decide)]
    simp only [Fields.get, (by decide : "name" ≠ "revision"), ite_false]
    rw [hoptGet, ite_pos' rfl]
    cases hr : m.revision with
    | none => rw [hoptGet, ite_neg' (by decide)]; rfl
    | some r =>
      have hlo := (hm.revOk r hr).1
      simp [Nayutar.Envelope.optPositive, hlo]
  have hgenOk : Nayutar.Envelope.optPositive ((encodeEnvelopeMeta m).get "generation") = true := by
    unfold encodeEnvelopeMeta
    rw [hoptGet, ite_pos' rfl]
    cases hg : m.generation with
    | none =>
      rw [hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "kind" ≠ "generation"), ite_false]
      rw [hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "name" ≠ "generation"), ite_false]
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
    | some g =>
      have hlo := (hm.genOk g hg).1
      simp [Nayutar.Envelope.optPositive, hlo]
  exact ⟨by simp [Value.unique, fieldsSorted_keysDistinct hsorted, hfu],
    by simp [Nayutar.Envelope.metaOk, hkeysOk, hidOk, hlabOk, huidOk, hrevOk, hgenOk]⟩

theorem buildFromItems_length : ∀ (idx : Nat) (items : List Nayutar.OrderedSet.Item),
    (Nayutar.OrderedSet.buildFromItems idx items).length = items.length
  | _, [] => rfl
  | idx, _ :: rest => by
    simp [Nayutar.OrderedSet.buildFromItems, Fields.length, buildFromItems_length (idx + 1) rest]

theorem containerSpecSchemaOk_strip {c : ContainerSpecIR} {ord : Int}
    (hc : ValidContainerSpec c) (hin64 : Nayutar.OrderedSet.inInt64 ord = true) :
    containerSpecSchemaOk (.cons Nayutar.OrderedSet.orderField (.int ord)
      (Nayutar.OrderedSet.stripField (containerToKeyedFields c) "name")) = true := by
  obtain ⟨_, _, _, _⟩ := containerToKeyedFields_props hc
  have hstripOpt : ∀ (k : String) (o : Option Value) (rest : Fields), k ≠ "name" →
      Nayutar.OrderedSet.stripField (Nayutar.Envelope.optField k o rest) "name" =
      Nayutar.Envelope.optField k o (Nayutar.OrderedSet.stripField rest "name") := by
    intro k o rest hne
    cases o with
    | none => rfl
    | some v => simp [Nayutar.Envelope.optField, Nayutar.OrderedSet.stripField, hne]
  have hstripEq : Nayutar.OrderedSet.stripField (containerToKeyedFields c) "name" =
      Nayutar.Envelope.optField "args" (if c.args.isEmpty then none else some (.list (stringsToValues c.args)))
        (Nayutar.Envelope.optField "command" (if c.command.isEmpty then none else some (.list (stringsToValues c.command)))
          (Nayutar.Envelope.optField "env" (if c.env.isEmpty then none else some (.record (kvToFields (sortKV c.env))))
            (.cons "image" (.str c.image)
              (Nayutar.Envelope.optField "workingDir" (c.workingDir.map Value.str) .nil)))) := by
    unfold containerToKeyedFields
    rw [hstripOpt _ _ _ (by decide), hstripOpt _ _ _ (by decide), hstripOpt _ _ _ (by decide)]
    simp only [Nayutar.OrderedSet.stripField]
    simp only [ite_true]
    rw [hstripOpt _ _ _ (by decide)]
    rfl
  rw [hstripEq]
  let cf : Fields := .cons Nayutar.OrderedSet.orderField (.int ord)
    (Nayutar.Envelope.optField "args" (if c.args.isEmpty then none else some (.list (stringsToValues c.args)))
      (Nayutar.Envelope.optField "command" (if c.command.isEmpty then none else some (.list (stringsToValues c.command)))
        (Nayutar.Envelope.optField "env" (if c.env.isEmpty then none else some (.record (kvToFields (sortKV c.env))))
          (.cons "image" (.str c.image)
            (Nayutar.Envelope.optField "workingDir" (c.workingDir.map Value.str) .nil)))))
  change containerSpecSchemaOk cf = true
  have hoptGet : ∀ (q k : String) (o : Option Value) (rest : Fields),
      (Nayutar.Envelope.optField k o rest).get q =
        if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
    intro q k o rest
    cases o <;> by_cases hkq : k = q <;> simp [Nayutar.Envelope.optField, Fields.get, hkq]
  unfold containerSpecSchemaOk
  have hallow : fieldsKeysAllowed ["order", "image", "command", "args", "env", "mounts", "workingDir"] cf = true := by
    dsimp only [cf]
    cases c.args.isEmpty <;> cases c.command.isEmpty <;> cases c.env.isEmpty <;>
      cases c.workingDir <;>
      simp [Nayutar.Envelope.optField, Nayutar.OrderedSet.orderField, fieldsKeysAllowed]
  have hcmdB : optStringListOk false (if c.command.isEmpty then none else some (.list (stringsToValues c.command))) = true := by
    cases c.command.isEmpty <;> simp [optStringListOk, (stringsToValues_unique_and_allStrings c.command).2]
  have hargsB : optStringListOk false (if c.args.isEmpty then none else some (.list (stringsToValues c.args))) = true := by
    cases c.args.isEmpty <;> simp [optStringListOk, (stringsToValues_unique_and_allStrings c.args).2]
  have henvB : (match (if c.env.isEmpty then none else some (Value.record (kvToFields (sortKV c.env)))) with
      | none => true | some (.record efs) => kvMapOk isEnvKey efs | some _ => false) = true := by
    cases c.env.isEmpty <;> simp [sortKV_of_pairwise hc.envSorted, kvToFields_kvMapOk hc.envKeysOk]
  have hwdB : optNonEmptyStrOk (c.workingDir.map Value.str) = true := by
    cases hw : c.workingDir with
    | none => rfl
    | some w => simp [optNonEmptyStrOk, hc.wdOk w hw]
  have hgImg : cf.get "image" = some (.str c.image) := by
    dsimp only [cf]
    simp only [Fields.get, Nayutar.OrderedSet.orderField, (by decide : "order" ≠ "image"), ite_false]
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
    simp [Fields.get]
  have hgCmd : cf.get "command" =
      if c.command.isEmpty then none else some (.list (stringsToValues c.command)) := by
    dsimp only [cf]
    simp only [Fields.get, Nayutar.OrderedSet.orderField, (by decide : "order" ≠ "command"), ite_false]
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases c.command.isEmpty with
    | false => rfl
    | true =>
      simp only [ite_true]
      rw [hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "image" ≠ "command"), ite_false]
      rw [hoptGet, ite_neg' (by decide)]; rfl
  have hgArgs : cf.get "args" =
      if c.args.isEmpty then none else some (.list (stringsToValues c.args)) := by
    dsimp only [cf]
    simp only [Fields.get, Nayutar.OrderedSet.orderField, (by decide : "order" ≠ "args"), ite_false]
    rw [hoptGet, ite_pos' rfl]
    cases c.args.isEmpty with
    | false => rfl
    | true =>
      simp only [ite_true]
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
      simp only [Fields.get, (by decide : "image" ≠ "args"), ite_false]
      rw [hoptGet, ite_neg' (by decide)]; rfl
  have hgEnv : cf.get "env" =
      if c.env.isEmpty then none else some (.record (kvToFields (sortKV c.env))) := by
    dsimp only [cf]
    simp only [Fields.get, Nayutar.OrderedSet.orderField, (by decide : "order" ≠ "env"), ite_false]
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases c.env.isEmpty with
    | false => rfl
    | true =>
      simp only [ite_true, Fields.get, (by decide : "image" ≠ "env"), ite_false]
      rw [hoptGet, ite_neg' (by decide)]; rfl
  have hgMnt : cf.get "mounts" = none := by
    dsimp only [cf]
    simp only [Fields.get, Nayutar.OrderedSet.orderField, (by decide : "order" ≠ "mounts"), ite_false]
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
    simp only [Fields.get, (by decide : "image" ≠ "mounts"), ite_false]
    rw [hoptGet, ite_neg' (by decide)]; rfl
  have hgWd : cf.get "workingDir" =
      c.workingDir.map Value.str := by
    dsimp only [cf]
    simp only [Fields.get, Nayutar.OrderedSet.orderField, (by decide : "order" ≠ "workingDir"), ite_false]
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]
    simp only [Fields.get, (by decide : "image" ≠ "workingDir"), ite_false]
    rw [hoptGet, ite_pos' rfl]
    cases c.workingDir <;> rfl
  have hgOrd : cf.get "order" = some (.int ord) := rfl
  rw [hallow, hgOrd, hgImg, hgCmd, hgArgs, hgEnv, hgMnt, hgWd, hcmdB, hargsB, hwdB,
    sortKV_of_pairwise hc.envSorted]
  cases c.env.isEmpty <;>
    simp [hin64, reqNonEmptyStrOk, hc.imageNe, kvToFields_kvMapOk hc.envKeysOk, mountsMapSchemaOk]

theorem containersSchemaOkAux_buildFromItems :
    ∀ {idx : Nat} {seen : List Int} {cs : List ContainerSpecIR},
    (∀ o ∈ seen, o < Nayutar.OrderedSet.step * (Int.ofNat idx + 1)) →
    Nayutar.OrderedSet.step * Int.ofNat (idx + cs.length) ≤ Nayutar.OrderedSet.maxInt64 →
    (∀ c ∈ cs, ValidContainerSpec c) →
    containersSchemaOkAux seen (Nayutar.OrderedSet.buildFromItems idx (cs.map containerToItem)) = true
  | _, _, [], _, _, _ => rfl
  | idx, seen, c :: cs, hseen, hbound, hok => by
    have hvc := hok c List.mem_cons_self
    have hstep : Nayutar.OrderedSet.step = 10 := rfl
    have hmin : Nayutar.OrderedSet.minInt64 = -9223372036854775808 := rfl
    have hin64 : Nayutar.OrderedSet.inInt64 (Nayutar.OrderedSet.step * (Int.ofNat idx + 1)) = true := by
      unfold Nayutar.OrderedSet.inInt64
      exact decide_eq_true_eq.mpr ⟨by simp only [Int.ofNat_eq_natCast, hstep, hmin]; omega, by
        have hb := hbound
        simp only [Int.ofNat_eq_natCast, List.length_cons, hstep] at hb ⊢
        omega⟩
    have hcSc := containerSpecSchemaOk_strip hvc hin64
    have hnotMem : Nayutar.OrderedSet.step * (Int.ofNat idx + 1) ∉ seen := by
      intro hmem; have := hseen _ hmem; omega
    have hseen' : ∀ o ∈ (Nayutar.OrderedSet.step * (Int.ofNat idx + 1)) :: seen,
        o < Nayutar.OrderedSet.step * (Int.ofNat (idx + 1) + 1) := by
      intro o ho
      rcases List.mem_cons.mp ho with rfl | hms
      · simp only [Int.ofNat_eq_natCast, hstep]; omega
      · have := hseen o hms; simp only [Int.ofNat_eq_natCast, hstep] at this ⊢; omega
    have hbound' : Nayutar.OrderedSet.step * Int.ofNat (idx + 1 + cs.length) ≤ Nayutar.OrderedSet.maxInt64 := by
      have : idx + 1 + cs.length = idx + (c :: cs).length := by simp; omega
      rw [this]; exact hbound
    have ih := containersSchemaOkAux_buildFromItems hseen' hbound' (fun q hq => hok q (List.mem_cons_of_mem c hq))
    simp only [Int.ofNat_eq_natCast, Nayutar.OrderedSet.orderField] at hcSc hnotMem ih
    simp [List.map_cons, Nayutar.OrderedSet.buildFromItems, containerToItem, containersSchemaOkAux,
      hvc.nameOk, hcSc, Fields.get, Nayutar.OrderedSet.orderField, hnotMem, ih]

theorem encodeEnvelopeContainers_unique_and_schema {cs : List ContainerSpecIR}
    (hlen : 1 ≤ cs.length ∧ cs.length ≤ maxContainers)
    (hnd : (cs.map ContainerSpecIR.name).Nodup)
    (hok : ∀ c ∈ cs, ValidContainerSpec c) :
    (Value.record (encodeEnvelopeContainers cs)).unique = true ∧
    containersMapSchemaOk (some (Value.record (encodeEnvelopeContainers cs))) = true := by
  have hfk := fromKeyedSlice_containers_ok hlen.2 hnd hok
  have henc : encodeEnvelopeContainers cs = Nayutar.OrderedSet.buildFromItems 0 (cs.map containerToItem) := by
    unfold encodeEnvelopeContainers; rw [hfk]
  have hbuiltU : (Value.record (Nayutar.OrderedSet.buildFromItems 0 (cs.map containerToItem))).unique = true := by
    have hfk' : Nayutar.OrderedSet.fromItems (cs.map containerToItem) =
        .ok (Nayutar.OrderedSet.buildFromItems 0 (cs.map containerToItem)) := by
      unfold Nayutar.OrderedSet.fromKeyedSlice at hfk
      have hvkf : Nayutar.OrderedSet.validKeyField "name" = true := by decide
      rw [hvkf] at hfk
      simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hfk
      rw [extractKeyedItems_containers hok] at hfk
      exact hfk
    exact (Nayutar.OrderedSet.fromItems_entries_roundtrip _ _ hfk').1
  have hbound : Nayutar.OrderedSet.step * Int.ofNat (0 + cs.length) ≤ Nayutar.OrderedSet.maxInt64 := by
    have hmax : Nayutar.OrderedSet.maxInt64 = 9223372036854775807 := rfl
    have hstep : Nayutar.OrderedSet.step = 10 := rfl
    have hmc : maxContainers = 32 := rfl
    have hle := hlen.2
    rw [hstep, hmax]; rw [hmc] at hle
    simp only [Nat.zero_add, Int.ofNat_eq_natCast]; omega
  have haux := containersSchemaOkAux_buildFromItems (idx := 0) (seen := []) (fun _ h => nomatch h) hbound hok
  rw [henc]
  refine ⟨hbuiltU, ?_⟩
  unfold containersMapSchemaOk; dsimp only
  rw [buildFromItems_length, List.length_map]
  simp [hlen.1, hlen.2, haux]

theorem encodeEnvelopeUnitTemplate_unique_and_schema {t : UnitTemplateIR} (ht : ValidUnitTemplate t) :
    (Value.record (encodeEnvelopeUnitTemplate t)).unique = true ∧
    unitTemplateSchemaOk (encodeEnvelopeUnitTemplate t) = true := by
  obtain ⟨hcU, hcSc⟩ := encodeEnvelopeContainers_unique_and_schema ht.containersLen ht.containersNamesNodup ht.containersOk
  have hfu : (Value.record (encodeEnvelopeUnitTemplate t)).unique = true := by
    simp only [Value.unique, Bool.and_eq_true] at hcU ⊢
    unfold encodeEnvelopeUnitTemplate
    simp [Fields.keysDistinct, Fields.unique, Value.unique, Fields.get, hcU.1, hcU.2]
  refine ⟨hfu, ?_⟩
  have hrstB : (t.restart == "never" || t.restart == "onFailure" || t.restart == "always") = true := by
    rcases ht.restartOk with h | h | h <;> simp [h]
  unfold unitTemplateSchemaOk unitTemplateFieldsOk encodeEnvelopeUnitTemplate
  simp [fieldsKeysAllowed, Fields.get, hcSc, ht.runtimeClassOk, hrstB,
    optIntRangeOk, backoffNonDecreasingOk, ht.graceOk.1, ht.graceOk.2.1]

theorem netpolRulesSchemaOkAux_buildFromItems :
    ∀ {idx : Nat} {seen : List Int} {rs : List NetpolRuleIR},
    (∀ o ∈ seen, o < Nayutar.OrderedSet.step * (Int.ofNat idx + 1)) →
    Nayutar.OrderedSet.step * Int.ofNat (idx + rs.length) ≤ Nayutar.OrderedSet.maxInt64 →
    (∀ r ∈ rs, ValidNetpolRule r) →
    netpolRulesSchemaOkAux seen (Nayutar.OrderedSet.buildFromItems idx (rs.map netpolRuleToItem)) = true
  | _, _, [], _, _, _ => rfl
  | idx, seen, r :: rs, hseen, hbound, hok => by
    have hvr := hok r List.mem_cons_self
    have hord : Int.ofNat idx + 1 ≤ Int.ofNat (idx + (r :: rs).length) := by
      simp only [Int.ofNat_eq_natCast, List.length_cons]; omega
    have hstep : Nayutar.OrderedSet.step = 10 := rfl
    have hmin : Nayutar.OrderedSet.minInt64 = -9223372036854775808 := rfl
    have hin64 : Nayutar.OrderedSet.inInt64 (Nayutar.OrderedSet.step * (Int.ofNat idx + 1)) = true := by
      unfold Nayutar.OrderedSet.inInt64
      exact decide_eq_true_eq.mpr ⟨by simp only [Int.ofNat_eq_natCast, hstep, hmin]; omega, by
        have hb := hbound
        simp only [Int.ofNat_eq_natCast, List.length_cons, hstep] at hb ⊢
        omega⟩
    simp only [Int.ofNat_eq_natCast] at hin64
    have hruleSc : netpolRuleSchemaOk (.cons Nayutar.OrderedSet.orderField
        (.int (Nayutar.OrderedSet.step * (Int.ofNat idx + 1)))
        (Nayutar.OrderedSet.stripField (netpolRuleToKeyedFields r) "name")) = true := by
      unfold netpolRuleSchemaOk netpolRuleToKeyedFields
      have hdir : (dirToEnum r.direction == "ingress" || dirToEnum r.direction == "egress") = true := by
        cases r.direction <;> rfl
      have hproto : (protoToEnum r.protocol == "any" || protoToEnum r.protocol == "tcp" ||
          protoToEnum r.protocol == "udp" || protoToEnum r.protocol == "icmp") = true := by
        cases r.protocol <;> rfl
      cases hp : r.peer with
      | tenant pt =>
        have hptOk : Nayutar.Netpol.isValidTenantName pt = true := by have := hvr.peerOk; rw [hp] at this; exact this
        cases hpt : r.ports with
        | none =>
          simp [Nayutar.Envelope.optField, Nayutar.OrderedSet.stripField, Nayutar.OrderedSet.orderField,
            fieldsKeysAllowed, Fields.get, optNonEmptyStrOk, hin64, hdir, hptOk, hproto]
        | some pr =>
          have hprOk := hvr.portsOk; rw [hpt] at hprOk
          simp [Nayutar.Envelope.optField, Nayutar.OrderedSet.stripField, Nayutar.OrderedSet.orderField,
            fieldsKeysAllowed, Fields.get, optNonEmptyStrOk, reqIntRangeOk,
            hin64, hdir, hptOk, hproto, hprOk.1, hprOk.2.2.1,
            Int.le_trans hprOk.1 hprOk.2.1, Int.le_trans hprOk.2.1 hprOk.2.2.1]
      | cidr pc =>
        have hpcOk : (parseCIDR pc).isSome = true := by have := hvr.peerOk; rw [hp] at this; exact this
        have hpcNe : pc ≠ "" := by intro h; subst h; simp [parseCIDR, splitChar, splitCharAux] at hpcOk
        cases hpt : r.ports with
        | none =>
          simp [Nayutar.Envelope.optField, Nayutar.OrderedSet.stripField, Nayutar.OrderedSet.orderField,
            fieldsKeysAllowed, Fields.get, optNonEmptyStrOk, hin64, hdir, hpcNe, hproto]
        | some pr =>
          have hprOk := hvr.portsOk; rw [hpt] at hprOk
          simp [Nayutar.Envelope.optField, Nayutar.OrderedSet.stripField, Nayutar.OrderedSet.orderField,
            fieldsKeysAllowed, Fields.get, optNonEmptyStrOk, reqIntRangeOk,
            hin64, hdir, hpcNe, hproto, hprOk.1, hprOk.2.2.1,
            Int.le_trans hprOk.1 hprOk.2.1, Int.le_trans hprOk.2.1 hprOk.2.2.1]
    have hnotMem : Nayutar.OrderedSet.step * (Int.ofNat idx + 1) ∉ seen := by
      intro hmem; have := hseen _ hmem; omega
    have hseen' : ∀ o ∈ (Nayutar.OrderedSet.step * (Int.ofNat idx + 1)) :: seen,
        o < Nayutar.OrderedSet.step * (Int.ofNat (idx + 1) + 1) := by
      intro o ho
      rcases List.mem_cons.mp ho with rfl | hms
      · simp only [Int.ofNat_eq_natCast, hstep]; omega
      · have := hseen o hms; simp only [Int.ofNat_eq_natCast, hstep] at this ⊢; omega
    have hbound' : Nayutar.OrderedSet.step * Int.ofNat (idx + 1 + rs.length) ≤ Nayutar.OrderedSet.maxInt64 := by
      have : idx + 1 + rs.length = idx + (r :: rs).length := by simp; omega
      rw [this]; exact hbound
    have ih := netpolRulesSchemaOkAux_buildFromItems hseen' hbound' (fun q hq => hok q (List.mem_cons_of_mem r hq))
    simp only [Int.ofNat_eq_natCast, Nayutar.OrderedSet.orderField] at hruleSc hnotMem ih
    simp [List.map_cons, Nayutar.OrderedSet.buildFromItems, netpolRuleToItem, netpolRulesSchemaOkAux,
      hvr.keyOk, hruleSc, Fields.get, Nayutar.OrderedSet.orderField, hnotMem, ih]

theorem encodeWorkloadStatus_unique_and_ok {s : WorkloadStatusIR} (hs : ValidWorkloadStatus s) :
    (Value.record (encodeWorkloadStatus s)).unique = true ∧
    Nayutar.Envelope.statusOk (encodeWorkloadStatus s) = true ∧
    statusSchemaStructOk .workload (some (Value.record (encodeWorkloadStatus s))) = true := by
  have hoptAllGt : ∀ {a k : String} {o : Option Value} {rest : Fields},
      Nayutar.Netpol.strLt a k = true → fieldsAllGt a rest → fieldsAllGt a (Nayutar.Envelope.optField k o rest) := by
    intro a k o rest hlt hr; cases o <;> simp [Nayutar.Envelope.optField, fieldsAllGt, hlt, hr]
  have hoptSorted : ∀ {k : String} {o : Option Value} {rest : Fields},
      fieldsAllGt k rest → fieldsSorted rest → fieldsSorted (Nayutar.Envelope.optField k o rest) := by
    intro k o rest hgt hs'; cases o <;> simp [Nayutar.Envelope.optField, fieldsSorted, hgt, hs']
  have hsorted : fieldsSorted (encodeWorkloadStatus s) := by
    unfold encodeWorkloadStatus
    exact hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) trivial)))
      (hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) trivial))
        (hoptSorted (hoptAllGt (by decide) trivial) (hoptSorted trivial trivial)))
  obtain ⟨hcS, hcU, hcOk⟩ := condsToFields_unique_and_ok hs.condsOk
  have hcondValU : (Value.record (condsToFields (sortConds s.conditions))).unique = true := by
    rw [sortConds_of_pairwise hs.condsOk.1]
    simp [Value.unique, fieldsSorted_keysDistinct hcS, hcU]
  have hfu : Fields.unique (encodeWorkloadStatus s) = true := by
    simp only [Value.unique, Bool.and_eq_true] at hcondValU
    unfold encodeWorkloadStatus
    cases s.conditions.isEmpty <;> cases s.currentUnits <;> cases s.observedGeneration <;> cases s.readyUnits <;>
      simp [Nayutar.Envelope.optField, Fields.unique, Value.unique, hcondValU.1, hcondValU.2]
  have hoptGet : ∀ (q k : String) (o : Option Value) (rest : Fields),
      (Nayutar.Envelope.optField k o rest).get q =
        if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
    intro q k o rest
    cases o <;> by_cases hkq : k = q <;> simp [Nayutar.Envelope.optField, Fields.get, hkq]
  have hgCond : (encodeWorkloadStatus s).get "condition" =
      if s.conditions.isEmpty then none else some (Value.record (condsToFields (sortConds s.conditions))) := by
    unfold encodeWorkloadStatus
    rw [hoptGet, ite_pos' rfl]
    cases s.conditions.isEmpty with
    | false => rfl
    | true =>
      simp only [ite_true]
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
  have hgCur : (encodeWorkloadStatus s).get "currentUnits" = s.currentUnits.map Value.int := by
    unfold encodeWorkloadStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases s.currentUnits with
    | some _ => rfl
    | none => rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
  have hgObs : (encodeWorkloadStatus s).get "observedGeneration" = s.observedGeneration.map Value.int := by
    unfold encodeWorkloadStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases s.observedGeneration with
    | some _ => rfl
    | none => rw [hoptGet, ite_neg' (by decide)]; rfl
  have hgRdy : (encodeWorkloadStatus s).get "readyUnits" = s.readyUnits.map Value.int := by
    unfold encodeWorkloadStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases s.readyUnits <;> rfl
  have hgDes : (encodeWorkloadStatus s).get "desiredUnits" = none := by
    unfold encodeWorkloadStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
  have hallow : fieldsKeysAllowed ["observedGeneration", "condition", "desiredUnits", "currentUnits", "readyUnits"]
      (encodeWorkloadStatus s) = true := by
    unfold encodeWorkloadStatus
    cases s.conditions.isEmpty <;> cases s.currentUnits <;> cases s.observedGeneration <;> cases s.readyUnits <;>
      simp [Nayutar.Envelope.optField, fieldsKeysAllowed]
  have hobsPos : Nayutar.Envelope.optPositive (s.observedGeneration.map Value.int) = true := by
    cases ho : s.observedGeneration with
    | none => rfl
    | some n => simp [Nayutar.Envelope.optPositive, (hs.obsOk n ho).1]
  have hobsRng : optIntRangeOk 1 Nayutar.OrderedSet.maxInt64 (s.observedGeneration.map Value.int) = true := by
    cases ho : s.observedGeneration with
    | none => rfl
    | some n => simp [optIntRangeOk, hs.obsOk n ho]
  have hcurRng : optIntRangeOk 0 Nayutar.OrderedSet.maxInt64 (s.currentUnits.map Value.int) = true := by
    cases hc : s.currentUnits with
    | none => rfl
    | some n => simp [optIntRangeOk, hs.currentOk n hc]
  have hrdyRng : optIntRangeOk 0 Nayutar.OrderedSet.maxInt64 (s.readyUnits.map Value.int) = true := by
    cases hr : s.readyUnits with
    | none => rfl
    | some n => simp [optIntRangeOk, hs.readyOk n hr]
  have hcondB : (match (if s.conditions.isEmpty then none else some (Value.record (condsToFields (sortConds s.conditions)))) with
      | none => true | some (.record cs) => Nayutar.Envelope.condsOk cs | some _ => false) = true := by
    cases s.conditions.isEmpty <;> simp [sortConds_of_pairwise hs.condsOk.1, hcOk]
  exact ⟨by simp [Value.unique, fieldsSorted_keysDistinct hsorted, hfu],
    by unfold Nayutar.Envelope.statusOk; rw [hgObs, hgCond, hobsPos]; cases s.conditions.isEmpty <;> simp [sortConds_of_pairwise hs.condsOk.1, hcOk],
    by unfold statusSchemaStructOk; dsimp only; rw [hgObs, hallow, hgDes, hgCur, hgRdy, hobsRng, hcurRng, hrdyRng]; rfl⟩

theorem containerStatusesToFields_unique_and_ok : ∀ {cs : List ContainerStatusIR},
    cs.Pairwise (fun a b => Nayutar.Netpol.strLt a.name b.name = true) →
    (∀ c ∈ cs, ValidContainerStatus c) →
    fieldsSorted (containerStatusesToFields cs) ∧
    Fields.unique (containerStatusesToFields cs) = true ∧
    containerStatusesSchemaOk (containerStatusesToFields cs) = true
  | [], _, _ => ⟨trivial, rfl, rfl⟩
  | c :: cs, hp, hok => by
    simp only [List.pairwise_cons] at hp
    have hvc := hok c List.mem_cons_self
    obtain ⟨ihs, ihu, ihsc⟩ := containerStatusesToFields_unique_and_ok hp.2 (fun q hq => hok q (List.mem_cons_of_mem c hq))
    have hgt : fieldsAllGt c.name (containerStatusesToFields cs) := by
      have hp1 := hp.1; clear hp ihs ihu ihsc hvc hok
      induction cs with
      | nil => trivial
      | cons q qs ihq =>
        exact ⟨hp1 q List.mem_cons_self, ihq (fun z hz => hp1 z (List.mem_cons_of_mem q hz))⟩
    have hcU : (Value.record (containerStatusToFields c)).unique = true := by
      unfold containerStatusToFields
      cases c.lastExitCode <;> simp [Nayutar.Envelope.optField, Value.unique, Fields.keysDistinct, Fields.unique, Fields.get]
    have hstB : (c.state == "pending" || c.state == "running" || c.state == "exited") = true := by
      rcases hvc.stateOk with h | h | h <;> simp [h]
    have hleB : optInt64Ok (c.lastExitCode.map Value.int) = true := by
      cases hl : c.lastExitCode with
      | none => rfl
      | some n => simp [optInt64Ok, hvc.lastExitOk n hl]
    have hcSc : containerStatusSchemaOk (containerStatusToFields c) = true := by
      unfold containerStatusSchemaOk containerStatusToFields
      cases hl : c.lastExitCode with
      | none => simp [Nayutar.Envelope.optField, fieldsKeysAllowed, Fields.get, hstB, optInt64Ok]
      | some n => simp [Nayutar.Envelope.optField, fieldsKeysAllowed, Fields.get, hstB, optInt64Ok, hvc.lastExitOk n hl]
    exact ⟨⟨hgt, ihs⟩, by simp [containerStatusesToFields, Fields.unique, hcU, ihu],
      by simp [containerStatusesToFields, containerStatusesSchemaOk, hvc.nameOk, hcSc, ihsc]⟩

theorem encodeUnitStatus_unique_and_ok {s : UnitStatusIR} (hs : ValidUnitStatus s) :
    (Value.record (encodeUnitStatus s)).unique = true ∧
    Nayutar.Envelope.statusOk (encodeUnitStatus s) = true ∧
    statusSchemaStructOk .unit (some (Value.record (encodeUnitStatus s))) = true := by
  have hoptAllGt : ∀ {a k : String} {o : Option Value} {rest : Fields},
      Nayutar.Netpol.strLt a k = true → fieldsAllGt a rest → fieldsAllGt a (Nayutar.Envelope.optField k o rest) := by
    intro a k o rest hlt hr; cases o <;> simp [Nayutar.Envelope.optField, fieldsAllGt, hlt, hr]
  have hoptSorted : ∀ {k : String} {o : Option Value} {rest : Fields},
      fieldsAllGt k rest → fieldsSorted rest → fieldsSorted (Nayutar.Envelope.optField k o rest) := by
    intro k o rest hgt hs'; cases o <;> simp [Nayutar.Envelope.optField, fieldsSorted, hgt, hs']
  have hsorted : fieldsSorted (encodeUnitStatus s) := by
    unfold encodeUnitStatus
    exact hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) trivial)))))
      (hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) trivial))))
        (hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) (hoptAllGt (by decide) trivial)))
          (hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) trivial))
            (hoptSorted (hoptAllGt (by decide) trivial) (hoptSorted trivial trivial)))))
  obtain ⟨hcS, hcU, hcOk⟩ := condsToFields_unique_and_ok hs.condsOk
  have hcondValU : (Value.record (condsToFields (sortConds s.conditions))).unique = true := by
    rw [sortConds_of_pairwise hs.condsOk.1]
    simp [Value.unique, fieldsSorted_keysDistinct hcS, hcU]
  obtain ⟨hcsS, hcsU, hcsSc⟩ := containerStatusesToFields_unique_and_ok hs.containersOk.1 hs.containersOk.2.2
  have hcsValU : (Value.record (containerStatusesToFields (sortContainerStatuses s.containers))).unique = true := by
    rw [sortContainerStatuses_of_pairwise hs.containersOk.1]
    simp [Value.unique, fieldsSorted_keysDistinct hcsS, hcsU]
  have hfu : Fields.unique (encodeUnitStatus s) = true := by
    simp only [Value.unique, Bool.and_eq_true] at hcondValU hcsValU
    unfold encodeUnitStatus
    cases s.conditions.isEmpty <;> cases s.containers.isEmpty <;> cases s.lastExitCode <;>
      cases s.observedGeneration <;> cases s.phase <;> cases s.restartCount <;>
      simp [Nayutar.Envelope.optField, Fields.unique, Value.unique, hcondValU.1, hcondValU.2, hcsValU.1, hcsValU.2]
  have hoptGet : ∀ (q k : String) (o : Option Value) (rest : Fields),
      (Nayutar.Envelope.optField k o rest).get q =
        if k = q then match o with | some v => some v | none => rest.get q else rest.get q := by
    intro q k o rest
    cases o <;> by_cases hkq : k = q <;> simp [Nayutar.Envelope.optField, Fields.get, hkq]
  have hgCond : (encodeUnitStatus s).get "condition" =
      if s.conditions.isEmpty then none else some (Value.record (condsToFields (sortConds s.conditions))) := by
    unfold encodeUnitStatus
    rw [hoptGet, ite_pos' rfl]
    cases s.conditions.isEmpty with
    | false => rfl
    | true =>
      simp only [ite_true]
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
        hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
  have hgCs : (encodeUnitStatus s).get "containers" =
      if s.containers.isEmpty then none else some (Value.record (containerStatusesToFields (sortContainerStatuses s.containers))) := by
    unfold encodeUnitStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases s.containers.isEmpty with
    | false => rfl
    | true =>
      simp only [ite_true]
      rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
        hoptGet, ite_neg' (by decide)]; rfl
  have hgLE : (encodeUnitStatus s).get "lastExitCode" = s.lastExitCode.map Value.int := by
    unfold encodeUnitStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases s.lastExitCode with
    | some _ => rfl
    | none => rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
  have hgObs : (encodeUnitStatus s).get "observedGeneration" = s.observedGeneration.map Value.int := by
    unfold encodeUnitStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases s.observedGeneration with
    | some _ => rfl
    | none => rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
  have hgPh : (encodeUnitStatus s).get "phase" = s.phase.map Value.enum := by
    unfold encodeUnitStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
      hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases s.phase with
    | some _ => rfl
    | none => rw [hoptGet, ite_neg' (by decide)]; rfl
  have hgRC : (encodeUnitStatus s).get "restartCount" = s.restartCount.map Value.int := by
    unfold encodeUnitStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
      hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_pos' rfl]
    cases s.restartCount <;> rfl
  have hgAss : (encodeUnitStatus s).get "assignedNode" = none := by
    unfold encodeUnitStatus
    rw [hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide),
      hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide), hoptGet, ite_neg' (by decide)]; rfl
  have hallow : fieldsKeysAllowed ["observedGeneration", "condition", "phase", "assignedNode", "restartCount", "lastExitCode", "containers"]
      (encodeUnitStatus s) = true := by
    unfold encodeUnitStatus
    cases s.conditions.isEmpty <;> cases s.containers.isEmpty <;> cases s.lastExitCode <;>
      cases s.observedGeneration <;> cases s.phase <;> cases s.restartCount <;>
      simp [Nayutar.Envelope.optField, fieldsKeysAllowed]
  have hobsPos : Nayutar.Envelope.optPositive (s.observedGeneration.map Value.int) = true := by
    cases ho : s.observedGeneration with
    | none => rfl
    | some n => simp [Nayutar.Envelope.optPositive, (hs.obsOk n ho).1]
  have hobsRng : optIntRangeOk 1 Nayutar.OrderedSet.maxInt64 (s.observedGeneration.map Value.int) = true := by
    cases ho : s.observedGeneration with
    | none => rfl
    | some n => simp [optIntRangeOk, hs.obsOk n ho]
  have hrcRng : optIntRangeOk 0 Nayutar.OrderedSet.maxInt64 (s.restartCount.map Value.int) = true := by
    cases hr : s.restartCount with
    | none => rfl
    | some n => simp [optIntRangeOk, hs.restartOk n hr]
  have hleOk : optInt64Ok (s.lastExitCode.map Value.int) = true := by
    cases hl : s.lastExitCode with
    | none => rfl
    | some n => simp [optInt64Ok, hs.lastExitOk n hl]
  have hcsB : (match (if s.containers.isEmpty then none else some (Value.record (containerStatusesToFields (sortContainerStatuses s.containers)))) with
      | none => true | some (.record cfs) => containerStatusesSchemaOk cfs | some _ => false) = true := by
    cases s.containers.isEmpty <;> simp [sortContainerStatuses_of_pairwise hs.containersOk.1, hcsSc]
  exact ⟨by simp [Value.unique, fieldsSorted_keysDistinct hsorted, hfu],
    by unfold Nayutar.Envelope.statusOk; rw [hgObs, hgCond, hobsPos]; cases s.conditions.isEmpty <;> simp [sortConds_of_pairwise hs.condsOk.1, hcOk],
    by
      unfold statusSchemaStructOk; dsimp only
      rw [hgObs, hallow, hgPh, hgAss, hgRC, hgLE, hgCs, hobsRng, hrcRng, hleOk]
      cases s.containers.isEmpty <;>
        (simp only [ite_true, ite_false, Bool.false_eq_true, Bool.true_and, Bool.and_true,
          sortContainerStatuses_of_pairwise hs.containersOk.1, hcsSc];
         cases hp : s.phase with
         | none => rfl
         | some p => rcases hs.phaseOk p hp with rfl | rfl | rfl | rfl <;> rfl)⟩

theorem collectFields_kvToFields (pfx : List String) : ∀ (xs : List (String × String)),
    Nayutar.Refs.collectFields pfx (kvToFields xs) = []
  | [] => rfl
  | _ :: xs => by simp [kvToFields, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue, collectFields_kvToFields pfx xs]

theorem collectValues_stringsToValues (pfx : List String) : ∀ (xs : List String),
    Nayutar.Refs.collectValues pfx (stringsToValues xs) = []
  | [] => rfl
  | _ :: xs => by
    have ih := collectValues_stringsToValues pfx xs
    simp only [stringsToValues, List.map_cons, listToValues, Nayutar.Refs.collectValues,
      Nayutar.Refs.collectValue, List.nil_append]
    exact ih

theorem collectFields_condsToFields (pfx : List String) : ∀ (cs : List CondIR),
    Nayutar.Refs.collectFields pfx (condsToFields cs) = []
  | [] => rfl
  | c :: cs => by
    have hc : Nayutar.Refs.collectFields (pfx ++ [c.condType]) (condToFields c) = [] := by
      unfold condToFields
      cases c.since <;> simp [Nayutar.Envelope.optField, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue]
    simp [condsToFields, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue, hc, collectFields_condsToFields pfx cs]

theorem collectFields_encodeEnvelopeMeta (pfx : List String) (m : MetaIR) :
    Nayutar.Refs.collectFields pfx (encodeEnvelopeMeta m) = [] := by
  unfold encodeEnvelopeMeta
  cases m.generation <;> cases kindGroup m.kind <;> cases m.labels.isEmpty <;> cases m.revision <;> cases m.uid <;>
    simp [Nayutar.Envelope.optField, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue, collectFields_kvToFields]

theorem collectFields_buildFromItems_containers (pfx : List String) :
    ∀ (idx : Nat) (cs : List ContainerSpecIR),
    Nayutar.Refs.collectFields pfx (Nayutar.OrderedSet.buildFromItems idx (cs.map containerToItem)) = []
  | _, [] => rfl
  | idx, c :: cs => by
    have hc : Nayutar.Refs.collectFields (pfx ++ [c.name])
        (Nayutar.OrderedSet.stripField (containerToKeyedFields c) "name") = [] := by
      unfold containerToKeyedFields
      cases c.args.isEmpty <;> cases c.command.isEmpty <;> cases c.env.isEmpty <;>
        cases c.workingDir <;>
        simp [Nayutar.Envelope.optField, Nayutar.OrderedSet.stripField, Nayutar.Refs.collectFields,
          Nayutar.Refs.collectValue, collectValues_stringsToValues, collectFields_kvToFields]
    simp [List.map_cons, Nayutar.OrderedSet.buildFromItems, containerToItem,
      Nayutar.Refs.collectFields, Nayutar.Refs.collectValue, hc,
      collectFields_buildFromItems_containers pfx (idx + 1) cs]

theorem collectFields_encodeEnvelopeContainers (pfx : List String) (cs : List ContainerSpecIR) :
    Nayutar.Refs.collectFields pfx (encodeEnvelopeContainers cs) = [] := by
  unfold encodeEnvelopeContainers
  cases h : Nayutar.OrderedSet.fromKeyedSlice (cs.map containerToKeyedFields) "name" with
  | error _ => rfl
  | ok cfs =>
    unfold Nayutar.OrderedSet.fromKeyedSlice at h
    split at h
    · cases h
    · cases hex : Nayutar.OrderedSet.extractKeyedItems "name" (cs.map containerToKeyedFields) with
      | none => rw [hex] at h; cases h
      | some items =>
        rw [hex] at h; dsimp only at h
        have hitems : ∀ it ∈ items, Nayutar.Refs.collectFields (pfx ++ [it.key]) it.value = [] := by
          have hgen : ∀ (xs : List ContainerSpecIR) (its : List Nayutar.OrderedSet.Item),
              Nayutar.OrderedSet.extractKeyedItems "name" (xs.map containerToKeyedFields) = some its →
              ∀ it ∈ its, Nayutar.Refs.collectFields (pfx ++ [it.key]) it.value = [] := by
            intro xs
            induction xs with
            | nil => intro its h' it hit; simp [Nayutar.OrderedSet.extractKeyedItems] at h'; subst h'; cases hit
            | cons c cs ih =>
              intro its h' it hit
              simp only [List.map_cons, Nayutar.OrderedSet.extractKeyedItems] at h'
              split at h'
              · cases h'
              · split at h'
                · split at h'
                  · cases h'
                  · cases htl : Nayutar.OrderedSet.extractKeyedItems "name" (cs.map containerToKeyedFields) with
                    | none => rw [htl] at h'; cases h'
                    | some tl =>
                      rw [htl] at h'; simp only [Option.some.injEq] at h'; subst h'
                      rcases List.mem_cons.mp hit with rfl | hmem
                      · dsimp only
                        unfold containerToKeyedFields
                        cases c.args.isEmpty <;> cases c.command.isEmpty <;> cases c.env.isEmpty <;>
                          cases c.workingDir <;>
                          simp [Nayutar.Envelope.optField, Nayutar.OrderedSet.stripField, Nayutar.Refs.collectFields,
                            Nayutar.Refs.collectValue, collectValues_stringsToValues, collectFields_kvToFields]
                      · exact ih tl htl it hmem
                · cases h'
          exact hgen cs items hex
        unfold Nayutar.OrderedSet.fromItems at h
        split at h
        · cases h
        · split at h
          · cases h
          · split at h
            · cases h
            · split at h
              · cases h
              · simp only [Except.ok.injEq] at h; subst h
                have hbuild : ∀ (idx : Nat) (its : List Nayutar.OrderedSet.Item),
                    (∀ it ∈ its, Nayutar.Refs.collectFields (pfx ++ [it.key]) it.value = []) →
                    Nayutar.Refs.collectFields pfx (Nayutar.OrderedSet.buildFromItems idx its) = [] := by
                  intro idx its; induction its generalizing idx with
                  | nil => intro _; rfl
                  | cons it rest ih =>
                    intro hall
                    simp [Nayutar.OrderedSet.buildFromItems, Nayutar.Refs.collectFields,
                      Nayutar.Refs.collectValue, hall it List.mem_cons_self,
                      ih (idx + 1) (fun x hx => hall x (List.mem_cons_of_mem it hx))]
                exact hbuild 0 items hitems

theorem collectFields_encodeEnvelopeUnitTemplate (pfx : List String) (t : UnitTemplateIR) :
    Nayutar.Refs.collectFields pfx (encodeEnvelopeUnitTemplate t) = [] := by
  unfold encodeEnvelopeUnitTemplate
  simp [Nayutar.Refs.collectFields, Nayutar.Refs.collectValue, collectFields_encodeEnvelopeContainers]

theorem collectFields_containerStatusesToFields (pfx : List String) : ∀ (cs : List ContainerStatusIR),
    Nayutar.Refs.collectFields pfx (containerStatusesToFields cs) = []
  | [] => rfl
  | c :: cs => by
    have hc : Nayutar.Refs.collectFields (pfx ++ [c.name]) (containerStatusToFields c) = [] := by
      unfold containerStatusToFields
      cases c.lastExitCode <;> simp [Nayutar.Envelope.optField, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue]
    simp [containerStatusesToFields, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue, hc,
      collectFields_containerStatusesToFields pfx cs]

theorem collectFields_encodeWorkloadStatus (pfx : List String) (s : WorkloadStatusIR) :
    Nayutar.Refs.collectFields pfx (encodeWorkloadStatus s) = [] := by
  unfold encodeWorkloadStatus
  cases s.conditions.isEmpty <;> cases s.currentUnits <;> cases s.observedGeneration <;> cases s.readyUnits <;>
    simp [Nayutar.Envelope.optField, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue, collectFields_condsToFields]

theorem collectFields_encodeUnitStatus (pfx : List String) (s : UnitStatusIR) :
    Nayutar.Refs.collectFields pfx (encodeUnitStatus s) = [] := by
  unfold encodeUnitStatus
  cases s.conditions.isEmpty <;> cases s.containers.isEmpty <;> cases s.lastExitCode <;>
    cases s.observedGeneration <;> cases s.phase <;> cases s.restartCount <;>
    simp [Nayutar.Envelope.optField, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue,
      collectFields_condsToFields, collectFields_containerStatusesToFields]

theorem collectFields_buildFromItems_netpol (pfx : List String) :
    ∀ (idx : Nat) (rs : List NetpolRuleIR),
    Nayutar.Refs.collectFields pfx (Nayutar.OrderedSet.buildFromItems idx (rs.map netpolRuleToItem)) = []
  | _, [] => rfl
  | idx, r :: rs => by
    have hr : Nayutar.Refs.collectFields (pfx ++ [r.key])
        (Nayutar.OrderedSet.stripField (netpolRuleToKeyedFields r) "name") = [] := by
      unfold netpolRuleToKeyedFields
      cases r.peer <;> cases r.ports <;>
        simp [Nayutar.Envelope.optField, Nayutar.OrderedSet.stripField, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue]
    simp [List.map_cons, Nayutar.OrderedSet.buildFromItems, netpolRuleToItem,
      Nayutar.Refs.collectFields, Nayutar.Refs.collectValue, hr, collectFields_buildFromItems_netpol pfx (idx + 1) rs]

theorem collectFields_refsToFields (pfx : List String) : ∀ (rs : List RefIR),
    Nayutar.Refs.collectFields pfx (refsToFields rs) =
      rs.map (fun r => { keys := pfx ++ [r.key], ref := r.toSegs })
  | [] => rfl
  | r :: rs => by
    simp [refsToFields, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue,
      collectFields_refsToFields pfx rs]

theorem mem_dedup_iff {α : Type} [DecidableEq α] : ∀ (xs : List α) (x : α),
    x ∈ Nayutar.Refs.dedup xs ↔ x ∈ xs
  | [], _ => by simp [Nayutar.Refs.dedup]
  | a :: xs, x => by
    simp only [Nayutar.Refs.dedup]
    split
    · rename_i hmem
      have ha : a ∈ xs := (mem_dedup_iff xs a).mp (List.contains_iff_mem.mp hmem)
      rw [mem_dedup_iff xs x, List.mem_cons]
      exact ⟨Or.inr, fun h => h.elim (fun heq => heq ▸ ha) id⟩
    · simp only [List.mem_cons, mem_dedup_iff xs x]

theorem dedup_map_inj {α β : Type} [DecidableEq α] [DecidableEq β] (f : α → β)
    (hf : ∀ a b, f a = f b → a = b) : ∀ (xs : List α),
    Nayutar.Refs.dedup (xs.map f) = (Nayutar.Refs.dedup xs).map f
  | [] => rfl
  | a :: xs => by
    simp only [List.map_cons, Nayutar.Refs.dedup, dedup_map_inj f hf xs]
    have hiff : ((Nayutar.Refs.dedup xs).map f).contains (f a) = (Nayutar.Refs.dedup xs).contains a := by
      cases hc : (Nayutar.Refs.dedup xs).contains a with
      | true =>
        exact List.contains_iff_mem.mpr (List.mem_map.mpr ⟨a, List.contains_iff_mem.mp hc, rfl⟩)
      | false =>
        rw [list_contains_eq_false_iff]
        intro hm
        rcases List.mem_map.mp hm with ⟨b, hb, hfab⟩
        have hba := hf b a hfab
        subst hba
        exact (list_contains_eq_false_iff.mp hc) hb
    rw [hiff]
    split <;> simp

theorem encodeEnvelope_refs_ok_of_validRefs {envKeys : List String} {rs : List RefIR} {doc : Value}
    (hvr : ValidRefs envKeys rs) (hmax : countDistinctTargets none rs ≤ Nayutar.Refs.maxTargets)
    (hocc : Nayutar.Refs.occurrences doc = rs.map (fun r => ({ keys := ["spec", "refs", r.key], ref := r.toSegs } : Nayutar.Refs.Occ))) :
    refsValidInTenant doc = true := by
  unfold refsValidInTenant Nayutar.Refs.targets
  rw [hocc]
  simp only [Bool.and_eq_true, decide_eq_true_eq]
  refine ⟨?_, ?_⟩
  · rw [List.all_eq_true]
    intro o ho
    rcases List.mem_map.mp ho with ⟨r, hr, rfl⟩
    have hv := hvr.2 r hr
    obtain ⟨hne, hnoSl, _⟩ := isDataKey_validKey hv.1
    have hnoSl' : '/' ∉ r.key.toList := list_contains_eq_false_iff.mp hnoSl
    have hvk : Nayutar.Refs.validKeys ["spec", "refs", r.key] = true := by
      simp [Nayutar.Refs.validKeys, hne, hnoSl']
    cases hdk : r.dataKey with
    | none =>
      have hv' := hv.2.2.2; rw [hdk] at hv'
      obtain ⟨p, hp, hobj, hleaf⟩ := hv'
      have hqk : p.qkind = r.targetKind.qkind := by
        unfold Nayutar.Refs.Parsed.qkind Nayutar.Refs.Obj.qkind; rw [hobj]; rfl
      have hqkOk : (p.qkind == "secret" || p.qkind == "configmap") = true := by
        rw [hqk]; cases r.targetKind <;> rfl
      simp [Nayutar.Refs.inSpec, hvk, RefIR.toSegs, hdk, hp, hqkOk, hleaf]
    | some dk =>
      have hv' := hv.2.2.2; rw [hdk] at hv'
      obtain ⟨_, ⟨p, hp, hobj, hleaf⟩, _⟩ := hv'
      have hqk : p.qkind = r.targetKind.qkind := by
        unfold Nayutar.Refs.Parsed.qkind Nayutar.Refs.Obj.qkind; rw [hobj]; rfl
      have hqkOk : (p.qkind == "secret" || p.qkind == "configmap") = true := by
        rw [hqk]; cases r.targetKind <;> rfl
      simp [Nayutar.Refs.inSpec, hvk, RefIR.toSegs, hdk, hp, hqkOk, hleaf]
  · have hfilt : (rs.map (fun r => ({ keys := ["spec", "refs", r.key], ref := r.toSegs } : Nayutar.Refs.Occ))).filter Nayutar.Refs.inSpec =
        rs.map (fun r => ({ keys := ["spec", "refs", r.key], ref := r.toSegs } : Nayutar.Refs.Occ)) := by
      induction rs with
      | nil => rfl
      | cons _ _ _ => simp [Nayutar.Refs.inSpec]
    rw [hfilt]
    have hfm : ∀ {xs : List RefIR}, (∀ r ∈ xs, ValidRef envKeys r) →
        (xs.map (fun r => ({ keys := ["spec", "refs", r.key], ref := r.toSegs } : Nayutar.Refs.Occ))).filterMap
          (fun o => (Nayutar.Refs.parse o.ref).map Nayutar.Refs.Parsed.obj) =
        (xs.map (fun r => (r.targetKind.qkind, r.targetName))).map
          (fun p => ({ group := "core", kind := p.1, name := p.2 } : Nayutar.Refs.Obj)) := by
      intro xs hxs
      induction xs with
      | nil => rfl
      | cons r rt ih =>
        have hv := hxs r List.mem_cons_self
        have ih' := ih (fun q hq => hxs q (List.mem_cons_of_mem r hq))
        cases hdk : r.dataKey with
        | none =>
          have hv' := hv.2.2.2; rw [hdk] at hv'
          obtain ⟨p, hp, hobj, _⟩ := hv'
          have hr_eq : (Nayutar.Refs.parse r.toSegs).map Nayutar.Refs.Parsed.obj =
              some { group := "core", kind := r.targetKind.qkind, name := r.targetName } := by
            unfold RefIR.toSegs; rw [hdk]; simp [hp, hobj]
          simp only [List.map_cons, List.filterMap_cons, hr_eq, ih']
        | some dk =>
          have hv' := hv.2.2.2; rw [hdk] at hv'
          obtain ⟨_, ⟨p, hp, hobj, _⟩, _⟩ := hv'
          have hr_eq : (Nayutar.Refs.parse r.toSegs).map Nayutar.Refs.Parsed.obj =
              some { group := "core", kind := r.targetKind.qkind, name := r.targetName } := by
            unfold RefIR.toSegs; rw [hdk]; simp [hp, hobj]
          simp only [List.map_cons, List.filterMap_cons, hr_eq, ih']
    rw [hfm hvr.2]
    have hinj : ∀ (a b : String × String),
        ({ group := "core", kind := a.1, name := a.2 } : Nayutar.Refs.Obj) =
        { group := "core", kind := b.1, name := b.2 } → a = b := by
      intro a b h
      cases a; cases b; cases h; rfl
    rw [dedup_map_inj _ hinj, List.length_map]
    simpa [countDistinctTargets] using hmax

theorem encodeEnvelope_valid {ir : EnvelopeIR} (hval : ValidIR ir) :
    Nayutar.Envelope.shape (encodeEnvelope ir) = true ∧
    validateKindSchema ir.envMeta.kind (encodeEnvelope ir) = .ok () ∧
    refsValidInTenant (encodeEnvelope ir) = true := by
  obtain ⟨hmVal, hbody⟩ := hval
  obtain ⟨hmU, hmOk⟩ := encodeEnvelopeMeta_unique_and_ok hmVal
  cases hb : ir.body with
  | workload ws st =>
    rw [hb] at hbody
    obtain ⟨hkind, _, hws, hst⟩ := hbody
    obtain ⟨htU, htSc⟩ := encodeEnvelopeUnitTemplate_unique_and_schema hws.tmplOk
    obtain ⟨hrS, hrU, hrSc, hrTg⟩ := refsToFields_unique_and_schema hws.refsOk
    have hrefsValU : (Value.record (refsToFields (sortRefs ws.refs))).unique = true := by
      rw [sortRefs_of_pairwise hws.refsOk.1]
      simp [Value.unique, fieldsSorted_keysDistinct hrS, hrU]
    have hspU : (Value.record (encodeWorkloadSpec ws)).unique = true := by
      simp only [Value.unique, Bool.and_eq_true] at htU hrefsValU
      unfold encodeWorkloadSpec
      cases ws.refs.isEmpty <;>
        simp [Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
          htU.1, htU.2, hrefsValU.1, hrefsValU.2]
    have hspSc : specSchemaStructOk .workload (some (Value.record (encodeWorkloadSpec ws))) = true := by
      unfold specSchemaStructOk encodeWorkloadSpec
      cases hre : ws.refs.isEmpty <;>
        simp [Nayutar.Envelope.optField, fieldsKeysAllowed, Fields.get, reqIntRangeOk,
          hws.replicasOk.1, hws.replicasOk.2, htSc, sortRefs_of_pairwise hws.refsOk.1, hrSc]
    have hspTg : specSchemaRefTargetsOk .workload (some (Value.record (encodeWorkloadSpec ws))) = true := by
      unfold specSchemaRefTargetsOk encodeWorkloadSpec
      cases ws.refs.isEmpty <;>
        simp [Nayutar.Envelope.optField, Fields.get, sortRefs_of_pairwise hws.refsOk.1, hrTg]
    have hstAll :
        let stOpt := st.bind (fun x => if hasWorkloadStatusData x then some (Value.record (encodeWorkloadStatus x)) else none)
        (match stOpt with | none => true | some v => v.unique && v.isRecord) = true ∧
        (match stOpt with | some (.record stf) => Nayutar.Envelope.statusOk stf | _ => true) = true ∧
        statusSchemaStructOk .workload stOpt = true ∧
        (match stOpt with | some (.record stf) => Nayutar.Refs.collectFields ["status"] stf = [] | _ => True) := by
      cases hstE : st with
      | none => exact ⟨rfl, rfl, rfl, trivial⟩
      | some s =>
        have hvs := hst s hstE
        obtain ⟨hsu, hsok, hssc⟩ := encodeWorkloadStatus_unique_and_ok hvs
        simp [hvs.hasData, hsu, hsok, hssc, Value.isRecord, collectFields_encodeWorkloadStatus]
    have hocc : Nayutar.Refs.occurrences (encodeEnvelope ir) =
        ws.refs.map (fun r => { keys := ["spec", "refs", r.key], ref := r.toSegs }) := by
      unfold Nayutar.Refs.occurrences encodeEnvelope
      rw [hb]; dsimp only
      have hstOcc : Nayutar.Refs.collectFields [] (Nayutar.Envelope.optField "status"
          (st.bind (fun x => if hasWorkloadStatusData x then some (Value.record (encodeWorkloadStatus x)) else none)) .nil) = [] := by
        cases hstE : st with
        | none => rfl
        | some s =>
          have hvs := hst s hstE
          simp [hvs.hasData, Nayutar.Envelope.optField, Nayutar.Refs.collectFields,
            Nayutar.Refs.collectValue, collectFields_encodeWorkloadStatus]
      have hspOcc : Nayutar.Refs.collectFields ["spec"] (encodeWorkloadSpec ws) =
          ws.refs.map (fun r => { keys := ["spec", "refs", r.key], ref := r.toSegs }) := by
        unfold encodeWorkloadSpec
        cases hre : ws.refs.isEmpty with
        | true =>
          have hnil : ws.refs = [] := by cases h : ws.refs <;> simp [h] at hre ⊢
          rw [hnil]
          simp [Nayutar.Envelope.optField, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue,
            collectFields_encodeEnvelopeUnitTemplate]
        | false =>
          simp [Nayutar.Envelope.optField, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue,
            sortRefs_of_pairwise hws.refsOk.1, collectFields_refsToFields, collectFields_encodeEnvelopeUnitTemplate]
      simp [Nayutar.Refs.collectValue, Nayutar.Refs.collectFields, collectFields_encodeEnvelopeMeta, hspOcc, hstOcc]
    refine ⟨?_, ?_, encodeEnvelope_refs_ok_of_validRefs hws.refsOk hws.maxTargetsOk hocc⟩
    · unfold Nayutar.Envelope.shape encodeEnvelope
      rw [hb]; dsimp only
      simp only [Value.unique, Bool.and_eq_true] at hmU hspU
      cases hstE : st with
      | none =>
        simp [Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
          Nayutar.Envelope.topOk, Value.isRecord, hmU.1, hmU.2, hspU.1, hspU.2, hmOk]
      | some s =>
        have hvs := hst s hstE
        obtain ⟨hsu, hsok, _⟩ := encodeWorkloadStatus_unique_and_ok hvs
        simp only [Value.unique, Bool.and_eq_true] at hsu
        simp [hvs.hasData, Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
          Nayutar.Envelope.topOk, Value.isRecord, hmU.1, hmU.2, hspU.1, hspU.2, hmOk, hsu.1, hsu.2, hsok]
    · unfold validateKindSchema encodeEnvelope
      rw [hb, hkind]; dsimp only
      have hstSc := hstAll.2.2.1
      cases hstE : st with
      | none => simp [Nayutar.Envelope.optField, Fields.get, hspSc, hspTg, statusSchemaStructOk]
      | some s =>
        have hvs := hst s hstE
        obtain ⟨_, _, hssc⟩ := encodeWorkloadStatus_unique_and_ok hvs
        simp [hvs.hasData, Nayutar.Envelope.optField, Fields.get, hspSc, hspTg, hssc]
  | unit us st =>
    rw [hb] at hbody
    obtain ⟨hkind, hus, hst⟩ := hbody
    obtain ⟨hcU, hcSc⟩ := encodeEnvelopeContainers_unique_and_schema hus.tmplOk.containersLen hus.tmplOk.containersNamesNodup hus.tmplOk.containersOk
    obtain ⟨hrS, hrU, hrSc, hrTg⟩ := refsToFields_unique_and_schema hus.refsOk
    have hrefsValU : (Value.record (refsToFields (sortRefs us.refs))).unique = true := by
      rw [sortRefs_of_pairwise hus.refsOk.1]
      simp [Value.unique, fieldsSorted_keysDistinct hrS, hrU]
    have hspU : (Value.record (encodeUnitSpec us)).unique = true := by
      simp only [Value.unique, Bool.and_eq_true] at hcU hrefsValU
      unfold encodeUnitSpec
      rw [hus.ownerNone]
      cases us.placement <;> cases us.refs.isEmpty <;>
        simp [Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
          hcU.1, hcU.2, hrefsValU.1, hrefsValU.2]
    have hplSc : placementSchemaOk (us.placement.map (fun p => Value.record (.cons "epoch" (.int p.epoch) (.cons "node" (.str p.node) .nil)))) = true := by
      cases hp : us.placement with
      | none => rfl
      | some p =>
        obtain ⟨hn, he⟩ := hus.placementOk p hp
        simp [placementSchemaOk, fieldsKeysAllowed, Fields.get, reqIntRangeOk, decide_eq_true_eq, hn, he]
        decide
    have hrstB : (us.template.restart == "never" || us.template.restart == "onFailure" || us.template.restart == "always") = true := by
      rcases hus.tmplOk.restartOk with h | h | h <;> simp [h]
    have hspSc : specSchemaStructOk .unit (some (Value.record (encodeUnitSpec us))) = true := by
      unfold specSchemaStructOk unitTemplateFieldsOk encodeUnitSpec
      rw [hus.ownerNone]
      cases hp : us.placement <;> cases hre : us.refs.isEmpty
      all_goals
        rw [hp] at hplSc
        simp only [Option.map_some, Option.map_none] at hplSc
        simp [Nayutar.Envelope.optField, fieldsKeysAllowed, Fields.get, hcSc,
          hus.tmplOk.runtimeClassOk, hrstB, optIntRangeOk, backoffNonDecreasingOk,
          hus.tmplOk.graceOk.1, hus.tmplOk.graceOk.2.1,
          sortRefs_of_pairwise hus.refsOk.1, hrSc, hplSc]
    have hspTg : specSchemaRefTargetsOk .unit (some (Value.record (encodeUnitSpec us))) = true := by
      unfold specSchemaRefTargetsOk encodeUnitSpec
      rw [hus.ownerNone]
      cases us.placement <;> cases us.refs.isEmpty <;>
        simp [Nayutar.Envelope.optField, Fields.get, sortRefs_of_pairwise hus.refsOk.1, hrTg]
    have hocc : Nayutar.Refs.occurrences (encodeEnvelope ir) =
        us.refs.map (fun r => { keys := ["spec", "refs", r.key], ref := r.toSegs }) := by
      unfold Nayutar.Refs.occurrences encodeEnvelope
      rw [hb]; dsimp only
      have hstOcc : Nayutar.Refs.collectFields [] (Nayutar.Envelope.optField "status"
          (st.bind (fun x => if hasUnitStatusData x then some (Value.record (encodeUnitStatus x)) else none)) .nil) = [] := by
        cases hstE : st with
        | none => rfl
        | some s =>
          have hvs := hst s hstE
          simp [hvs.hasData, Nayutar.Envelope.optField, Nayutar.Refs.collectFields,
            Nayutar.Refs.collectValue, collectFields_encodeUnitStatus]
      have hspOcc : Nayutar.Refs.collectFields ["spec"] (encodeUnitSpec us) =
          us.refs.map (fun r => { keys := ["spec", "refs", r.key], ref := r.toSegs }) := by
        unfold encodeUnitSpec
        rw [hus.ownerNone]
        cases us.placement <;> cases hre : us.refs.isEmpty
        · simp [Nayutar.Envelope.optField, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue,
            sortRefs_of_pairwise hus.refsOk.1, collectFields_refsToFields, collectFields_encodeEnvelopeContainers]
        · have hnil : us.refs = [] := by cases h : us.refs <;> simp [h] at hre ⊢
          rw [hnil]
          simp [Nayutar.Envelope.optField, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue,
            collectFields_encodeEnvelopeContainers]
        · simp [Nayutar.Envelope.optField, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue,
            sortRefs_of_pairwise hus.refsOk.1, collectFields_refsToFields, collectFields_encodeEnvelopeContainers]
        · have hnil : us.refs = [] := by cases h : us.refs <;> simp [h] at hre ⊢
          rw [hnil]
          simp [Nayutar.Envelope.optField, Nayutar.Refs.collectFields, Nayutar.Refs.collectValue,
            collectFields_encodeEnvelopeContainers]
      simp [Nayutar.Refs.collectValue, Nayutar.Refs.collectFields, collectFields_encodeEnvelopeMeta, hspOcc, hstOcc]
    refine ⟨?_, ?_, encodeEnvelope_refs_ok_of_validRefs hus.refsOk hus.maxTargetsOk hocc⟩
    · unfold Nayutar.Envelope.shape encodeEnvelope
      rw [hb]; dsimp only
      simp only [Value.unique, Bool.and_eq_true] at hmU hspU
      cases hstE : st with
      | none =>
        simp [Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
          Nayutar.Envelope.topOk, Value.isRecord, hmU.1, hmU.2, hspU.1, hspU.2, hmOk]
      | some s =>
        have hvs := hst s hstE
        obtain ⟨hsu, hsok, _⟩ := encodeUnitStatus_unique_and_ok hvs
        simp only [Value.unique, Bool.and_eq_true] at hsu
        simp [hvs.hasData, Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
          Nayutar.Envelope.topOk, Value.isRecord, hmU.1, hmU.2, hspU.1, hspU.2, hmOk, hsu.1, hsu.2, hsok]
    · unfold validateKindSchema encodeEnvelope
      rw [hb, hkind]; dsimp only
      cases hstE : st with
      | none => simp [Nayutar.Envelope.optField, Fields.get, hspSc, hspTg, statusSchemaStructOk]
      | some s =>
        have hvs := hst s hstE
        obtain ⟨_, _, hssc⟩ := encodeUnitStatus_unique_and_ok hvs
        simp [hvs.hasData, Nayutar.Envelope.optField, Fields.get, hspSc, hspTg, hssc]
  | secret dm =>
    rw [hb] at hbody
    obtain ⟨hkind, hpw, hdk⟩ := hbody
    obtain ⟨hdS, hdU, _⟩ := kvToFields_unique_and_sorted hpw
    have hdValU : (Value.record (kvToFields (sortKV dm))).unique = true := by
      rw [sortKV_of_pairwise hpw]; simp [Value.unique, fieldsSorted_keysDistinct hdS, hdU]
    have hocc : Nayutar.Refs.occurrences (encodeEnvelope ir) = [] := by
      unfold Nayutar.Refs.occurrences encodeEnvelope
      rw [hb]; dsimp only; cases dm.isEmpty <;>
        simp [Nayutar.Envelope.optField, Nayutar.Refs.collectValue, Nayutar.Refs.collectFields,
          collectFields_encodeEnvelopeMeta, collectFields_kvToFields]
    refine ⟨?_, ?_, ?_⟩
    · unfold Nayutar.Envelope.shape encodeEnvelope
      rw [hb]; dsimp only
      simp only [Value.unique, Bool.and_eq_true] at hmU hdValU
      cases dm.isEmpty <;>
        simp [Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
          Nayutar.Envelope.topOk, Value.isRecord, hmU.1, hmU.2, hdValU.1, hdValU.2, hmOk]
    · unfold validateKindSchema encodeEnvelope
      rw [hb, hkind]; dsimp only
      by_cases hdm : dm.isEmpty = true <;>
        simp [hdm, Nayutar.Envelope.optField, Fields.get, specSchemaStructOk, statusSchemaStructOk,
          specSchemaRefTargetsOk, fieldsKeysAllowed, sortKV_of_pairwise hpw, kvToFields_kvMapOk hdk]
    · unfold refsValidInTenant Nayutar.Refs.targets
      rw [hocc]; decide
  | configmap dm =>
    rw [hb] at hbody
    obtain ⟨hkind, hpw, hdk⟩ := hbody
    obtain ⟨hdS, hdU, _⟩ := kvToFields_unique_and_sorted hpw
    have hdValU : (Value.record (kvToFields (sortKV dm))).unique = true := by
      rw [sortKV_of_pairwise hpw]; simp [Value.unique, fieldsSorted_keysDistinct hdS, hdU]
    have hocc : Nayutar.Refs.occurrences (encodeEnvelope ir) = [] := by
      unfold Nayutar.Refs.occurrences encodeEnvelope
      rw [hb]; dsimp only; cases dm.isEmpty <;>
        simp [Nayutar.Envelope.optField, Nayutar.Refs.collectValue, Nayutar.Refs.collectFields,
          collectFields_encodeEnvelopeMeta, collectFields_kvToFields]
    refine ⟨?_, ?_, ?_⟩
    · unfold Nayutar.Envelope.shape encodeEnvelope
      rw [hb]; dsimp only
      simp only [Value.unique, Bool.and_eq_true] at hmU hdValU
      cases dm.isEmpty <;>
        simp [Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
          Nayutar.Envelope.topOk, Value.isRecord, hmU.1, hmU.2, hdValU.1, hdValU.2, hmOk]
    · unfold validateKindSchema encodeEnvelope
      rw [hb, hkind]; dsimp only
      by_cases hdm : dm.isEmpty = true <;>
        simp [hdm, Nayutar.Envelope.optField, Fields.get, specSchemaStructOk, statusSchemaStructOk,
          specSchemaRefTargetsOk, fieldsKeysAllowed, sortKV_of_pairwise hpw, kvToFields_kvMapOk hdk]
    · unfold refsValidInTenant Nayutar.Refs.targets
      rw [hocc]; decide
  | networkpolicy ns =>
    rw [hb] at hbody
    obtain ⟨hkind, hcan, hbound, hallV⟩ := hbody
    have hfk := fromKeyedSlice_netpolRules_ok hcan hbound (fun r hr => (hallV r hr).keyOk)
    let built := Nayutar.OrderedSet.buildFromItems 0 (ns.rules.map netpolRuleToItem)
    have hbuiltU : (Value.record built).unique = true := by
      have hfk' : Nayutar.OrderedSet.fromItems (ns.rules.map netpolRuleToItem) = .ok built := by
        unfold Nayutar.OrderedSet.fromKeyedSlice at hfk
        have hvkf : Nayutar.OrderedSet.validKeyField "name" = true := by decide
        rw [hvkf] at hfk
        simp only [Bool.not_true, Bool.false_eq_true, ite_false] at hfk
        rw [extractKeyedItems_netpolRules (fun r hr => (hallV r hr).keyOk)] at hfk
        exact hfk
      exact (Nayutar.OrderedSet.fromItems_entries_roundtrip _ built hfk').1
    have hbuiltSc : netpolRulesSchemaOkAux [] built = true :=
      netpolRulesSchemaOkAux_buildFromItems (idx := 0) (fun _ hm => nomatch hm) (by simpa using hbound) hallV
    dsimp only [built] at hbuiltU hbuiltSc
    have hspU : (Value.record (encodeNetpolSpec ns)).unique = true := by
      simp only [Value.unique, Bool.and_eq_true] at hbuiltU
      unfold encodeNetpolSpec
      cases ns.rules.isEmpty <;>
        simp [hfk, Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
          hbuiltU.1, hbuiltU.2]
    have hintraB : (intraToEnum ns.intraTenant == "allow" || intraToEnum ns.intraTenant == "deny") = true := by
      cases ns.intraTenant <;> rfl
    have hspSc : specSchemaStructOk .networkpolicy (some (Value.record (encodeNetpolSpec ns))) = true := by
      unfold specSchemaStructOk encodeNetpolSpec
      cases ns.rules.isEmpty <;>
        simp [hfk, Nayutar.Envelope.optField, fieldsKeysAllowed, Fields.get, hintraB, hbuiltSc]
    have hocc : Nayutar.Refs.occurrences (encodeEnvelope ir) = [] := by
      unfold Nayutar.Refs.occurrences encodeEnvelope encodeNetpolSpec
      rw [hb]; dsimp only; cases ns.rules.isEmpty <;>
        simp [hfk, Nayutar.Envelope.optField, Nayutar.Refs.collectValue, Nayutar.Refs.collectFields,
          collectFields_encodeEnvelopeMeta, collectFields_buildFromItems_netpol]
    refine ⟨?_, ?_, ?_⟩
    · unfold Nayutar.Envelope.shape encodeEnvelope
      rw [hb]; dsimp only
      simp only [Value.unique, Bool.and_eq_true] at hmU hspU
      simp [Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
        Nayutar.Envelope.topOk, Value.isRecord, hmU.1, hmU.2, hspU.1, hspU.2, hmOk]
    · unfold validateKindSchema encodeEnvelope
      rw [hb, hkind]; dsimp only
      simp [Fields.get, hspSc, statusSchemaStructOk, specSchemaRefTargetsOk]
    · unfold refsValidInTenant Nayutar.Refs.targets
      rw [hocc]; decide



end Nayutar.K8sMap.Proof
