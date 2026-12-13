import Nayutar.K8sMap
import Nayutar.Proofs.K8sMap.Base

set_option autoImplicit false

open Nayutar.Envelope (Value Values Fields)

namespace Nayutar.K8sMap.Proof

/-! ### Part 7: `ValidIR` invariant, `decodeEnvelope`, `complete`, and `encodeEnvelope` -/

theorem natToDecStr_inj {a b : Nat} (ha : a < 10 ^ 19) (hb : b < 10 ^ 19)
    (h : natToDecStr a = natToDecStr b) : a = b := by
  have hmax : Nayutar.OrderedSet.maxInt64 = 9223372036854775807 := rfl
  have hpow19 : (10 : Nat) ^ 19 = 10000000000000000000 := by decide
  cases a with
  | zero =>
    cases b with
    | zero => rfl
    | succ b' =>
      have h0 : natToDecStr 0 = "0" := rfl
      rw [h0] at h
      have hparse : parsePosIntStr "0" = none := rfl
      by_cases hlt : Int.ofNat (b' + 1) ≤ Nayutar.OrderedSet.maxInt64
      · have hp := parsePosIntStr_posIntToStr (Int.ofNat (b' + 1))
          (by simp only [Int.ofNat_eq_natCast]; omega) hlt
        unfold posIntToStr at hp
        have htn : (Int.ofNat (b' + 1)).toNat = b' + 1 := rfl
        rw [htn, ← h, hparse] at hp
        cases hp
      · have h20 : (b' + 1) < 10 ^ 20 := by
          have hpow20 : (10 : Nat) ^ 20 = 100000000000000000000 := by decide
          omega
        obtain ⟨c, cs, hch, d, hcd, hdne, _⟩ := natToDecCharsAux_parse 20 (b' + 1) [] (by omega) h20
        rw [List.append_nil] at hch
        have htl := congrArg String.toList h
        unfold natToDecStr at htl
        rw [toList_charsToStr, hch] at htl
        have h0l : ("0" : String).toList = ['0'] := rfl
        rw [h0l] at htl
        cases htl
        simp [charToDigit] at hcd
        exact absurd hcd.symm hdne
  | succ a' =>
    cases b with
    | zero =>
      have h0 : natToDecStr 0 = "0" := rfl
      rw [h0] at h
      have h20 : (a' + 1) < 10 ^ 20 := by
        have hpow20 : (10 : Nat) ^ 20 = 100000000000000000000 := by decide
        omega
      obtain ⟨c, cs, hch, d, hcd, hdne, _⟩ := natToDecCharsAux_parse 20 (a' + 1) [] (by omega) h20
      rw [List.append_nil] at hch
      have htl := congrArg String.toList h
      unfold natToDecStr at htl
      rw [toList_charsToStr, hch] at htl
      have h0l : ("0" : String).toList = ['0'] := rfl
      rw [h0l] at htl
      cases htl
      simp [charToDigit] at hcd
      exact absurd hcd.symm hdne
    | succ b' =>
      have h20a : (a' + 1) < 10 ^ 20 := by
        have hpow20 : (10 : Nat) ^ 20 = 100000000000000000000 := by decide
        omega
      have h20b : (b' + 1) < 10 ^ 20 := by
        have hpow20 : (10 : Nat) ^ 20 = 100000000000000000000 := by decide
        omega
      obtain ⟨ca, csa, hcha, da, hcda, _, hpa⟩ := natToDecCharsAux_parse 20 (a' + 1) [] (by omega) h20a
      obtain ⟨cb, csb, hchb, db, hcdb, _, hpb⟩ := natToDecCharsAux_parse 20 (b' + 1) [] (by omega) h20b
      rw [List.append_nil] at hcha hchb
      have htl := congrArg String.toList h
      unfold natToDecStr at htl
      rw [toList_charsToStr, toList_charsToStr, hcha, hchb] at htl
      cases htl
      rw [hcda] at hcdb
      cases hcdb
      rw [hpa] at hpb
      cases hpb
      rfl

theorem isDataKeyChar_ne_dollar_slash (c : Char) (h : isDataKeyChar c = true) :
    c ≠ '$' ∧ c ≠ '/' := by
  unfold isDataKeyChar isAlphaNumASCII isAlphaASCII isUpperASCII isLowerASCII isDigitASCII at h
  simp only [Bool.or_eq_true, decide_eq_true_eq, beq_iff_eq] at h
  constructor <;> (intro heq; subst heq; revert h; decide)

theorem isDataKey_validKey {s : String} (h : isDataKey s = true) :
    s ≠ "" ∧ s.toList.contains '/' = false ∧ Nayutar.OrderedSet.validKey s = true := by
  unfold isDataKey at h
  simp only [Bool.and_eq_true, decide_eq_true_eq, List.all_eq_true] at h
  cases hsl : s.toList with
  | nil => rw [hsl] at h; simp at h
  | cons c cs =>
    rw [hsl] at h
    have hc := isDataKeyChar_ne_dollar_slash c (h.2 c List.mem_cons_self)
    have hcs : ∀ x ∈ cs, x ≠ '/' := fun x hx =>
      (isDataKeyChar_ne_dollar_slash x (h.2 x (List.mem_cons_of_mem c hx))).2
    refine ⟨?_, ?_, ?_⟩
    · intro heq; subst heq; simp at hsl
    · simp only [list_contains_eq_false_iff]
      intro hmem
      rcases List.mem_cons.mp hmem with rfl | hxm
      · exact hc.2 rfl
      · exact hcs '/' hxm rfl
    · unfold Nayutar.OrderedSet.validKey
      rw [hsl]
      simp only [Bool.and_eq_true, bne_iff_ne, ne_eq, List.all_eq_true]
      exact ⟨⟨hc.1, hc.2⟩, fun x hx => hcs x hx⟩

theorem isMountKey_validKey {s : String} (h : isMountKey s = true) :
    s ≠ "" ∧ s.toList.contains '/' = false ∧ Nayutar.OrderedSet.validKey s = true := by
  have hdk : isDataKey s = true := by
    unfold isMountKey at h
    unfold isDataKey
    simp only [Bool.and_eq_true, decide_eq_true_eq] at h ⊢
    exact ⟨⟨h.1.1, by omega⟩, h.2⟩
  exact isDataKey_validKey hdk

theorem isValidTenantName_validKey {s : String} (h : Nayutar.Netpol.isValidTenantName s = true) :
    s ≠ "" ∧ s.toList.contains '/' = false ∧ Nayutar.OrderedSet.validKey s = true := by
  have hlower : ∀ c, Nayutar.Netpol.isLowerAlnum c = true → isDataKeyChar c = true := by
    intro c hc
    unfold Nayutar.Netpol.isLowerAlnum at hc
    unfold isDataKeyChar isAlphaNumASCII isAlphaASCII isUpperASCII isLowerASCII isDigitASCII
    simp only [Bool.or_eq_true, decide_eq_true_eq, beq_iff_eq] at hc ⊢
    rcases hc with ⟨h1, h2⟩ | ⟨h1, h2⟩
    · left; left; left; right; exact ⟨h1, h2⟩
    · left; left; left; left; right; exact ⟨h1, h2⟩
  have hlab : ∀ c, Nayutar.Netpol.isLabelChar c = true → isDataKeyChar c = true := by
    intro c hc
    unfold Nayutar.Netpol.isLabelChar at hc
    simp only [Bool.or_eq_true, beq_iff_eq] at hc
    rcases hc with h1 | rfl
    · exact hlower c h1
    · decide
  have htail : ∀ cs, Nayutar.Netpol.allLabelTail cs = true → ∀ c ∈ cs, isDataKeyChar c = true := by
    intro cs
    induction cs with
    | nil => intro h; cases h
    | cons a as ih =>
      cases as with
      | nil =>
        intro h c hc
        rcases List.mem_cons.mp hc with rfl | hm
        · exact hlower c h
        · nomatch hm
      | cons b bs =>
        intro h c hc
        simp only [Nayutar.Netpol.allLabelTail, Bool.and_eq_true] at h
        rcases List.mem_cons.mp hc with rfl | hm
        · exact hlab c h.1
        · exact ih h.2 c hm
  have hdk : isDataKey s = true := by
    unfold Nayutar.Netpol.isValidTenantName at h
    simp only [Bool.and_eq_true, decide_eq_true_eq] at h
    unfold isDataKey
    simp only [Bool.and_eq_true, decide_eq_true_eq, List.all_eq_true]
    refine ⟨⟨h.1.1, by omega⟩, ?_⟩
    cases hsl : s.toList with
    | nil => rw [hsl] at h; cases h.2
    | cons a as =>
      rw [hsl] at h
      cases as with
      | nil =>
        intro c hc
        rcases List.mem_cons.mp hc with rfl | hm
        · exact hlower c h.2
        · nomatch hm
      | cons b bs =>
        simp only [Nayutar.Netpol.isLabelChars, Bool.and_eq_true] at h
        intro c hc
        rcases List.mem_cons.mp hc with rfl | hm
        · exact hlower c h.2.1
        · exact htail (b :: bs) h.2.2 c hm
  exact isDataKey_validKey hdk

structure ValidMeta (m : MetaIR) : Prop where
  keyOk : Nayutar.Envelope.keyOk (kindGroup m.kind) (kindName m.kind) m.name = true
  notDefaultDeny : (m.kind == .networkpolicy && m.name == defaultDenyPolicyName) = false
  labelsSorted : m.labels.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true)
  labelsLenOk : ∀ p ∈ m.labels, utf8ByteLen p.2 ≤ krmLabelValueMaxLength
  uidOk : ∀ u, m.uid = some u → Nayutar.Envelope.isUID u = true
  genOk : ∀ g, m.generation = some g → 1 ≤ g ∧ g ≤ Nayutar.OrderedSet.maxInt64
  revOk : ∀ r, m.revision = some r → 1 ≤ r ∧ r ≤ Nayutar.OrderedSet.maxInt64

structure ValidCond (c : CondIR) : Prop where
  typeOk : Nayutar.Envelope.isConditionType c.condType = true
  stateOk : c.state = "true" ∨ c.state = "false" ∨ c.state = "unknown"
  reasonOk : Nayutar.Envelope.isReason c.reason = true
  sinceOk : ∀ sn, c.since = some sn → Nayutar.Envelope.isTimestamp sn = true

def ValidConds (cs : List CondIR) : Prop :=
  cs.Pairwise (fun a b => Nayutar.Netpol.strLt a.condType b.condType = true) ∧
  ∀ c ∈ cs, ValidCond c

def ValidRef (envKeys : List String) (r : RefIR) : Prop :=
  isDataKey r.key = true ∧
  r.targetName ≠ "" ∧
  r.targetName.toList.contains '/' = false ∧
  match r.dataKey with
  | none =>
    ∃ p, Nayutar.Refs.parse [r.targetKind.qkind, r.targetName] = some p ∧
      p.obj = { group := "core", kind := r.targetKind.qkind, name := r.targetName } ∧
      p.leaf = []
  | some dk =>
    isDataKey dk = true ∧
    (∃ p, Nayutar.Refs.parse [r.targetKind.qkind, r.targetName, "spec", "data", dk] = some p ∧
      p.obj = { group := "core", kind := r.targetKind.qkind, name := r.targetName } ∧
      p.leaf = ["spec", "data", dk]) ∧
    r.key ∉ envKeys

structure ValidContainerSpec (c : ContainerSpecIR) : Prop where
  nameOk : Nayutar.Netpol.isValidTenantName c.name = true
  imageNe : c.image ≠ ""
  envSorted : c.env.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true)
  envKeysOk : ∀ p ∈ c.env, isEnvKey p.1 = true
  envNoDollar : ∀ p ∈ c.env, containsDollarParen p.2 = false
  wdOk : ∀ w, c.workingDir = some w → w ≠ ""

structure ValidUnitTemplate (t : UnitTemplateIR) : Prop where
  containersLen : 1 ≤ t.containers.length ∧ t.containers.length ≤ maxContainers
  containersNamesNodup : (t.containers.map ContainerSpecIR.name).Nodup
  containersOk : ∀ c ∈ t.containers, ValidContainerSpec c
  runtimeClassOk : Nayutar.Netpol.isValidTenantName t.runtimeClass = true
  restartOk : t.restart = "never" ∨ t.restart = "onFailure" ∨ t.restart = "always"
  graceOk : 0 ≤ t.stopGraceMs ∧ t.stopGraceMs ≤ maxStopGraceMs ∧ t.stopGraceMs % 1000 = 0

def templateEnvKeys (cs : List ContainerSpecIR) : List String :=
  match cs with
  | [c] => c.env.map Prod.fst
  | _ => []

def ValidRefs (envKeys : List String) (rs : List RefIR) : Prop :=
  rs.Pairwise (fun a b => Nayutar.Netpol.strLt a.key b.key = true) ∧
  ∀ r ∈ rs, ValidRef envKeys r

structure ValidWorkloadSpec (ws : WorkloadSpecIR) : Prop where
  replicasOk : 0 ≤ ws.replicas ∧ ws.replicas ≤ maxReplicas
  tmplOk : ValidUnitTemplate ws.template
  restartAlways : ws.template.restart = "always"
  refsOk : ValidRefs (templateEnvKeys ws.template.containers) ws.refs
  refsEmptyIfMulti : ws.template.containers.length > 1 → ws.refs = []
  maxTargetsOk : countDistinctTargets none ws.refs ≤ Nayutar.Refs.maxTargets

structure ValidUnitSpec (us : UnitSpecIR) : Prop where
  ownerNone : us.owner = none
  tmplOk : ValidUnitTemplate us.template
  refsOk : ValidRefs (templateEnvKeys us.template.containers) us.refs
  refsEmptyIfMulti : us.template.containers.length > 1 → us.refs = []
  maxTargetsOk : countDistinctTargets none us.refs ≤ Nayutar.Refs.maxTargets
  placementOk : ∀ p, us.placement = some p →
    Nayutar.Netpol.isValidTenantName p.node = true ∧ p.epoch = 1

structure ValidWorkloadStatus (st : WorkloadStatusIR) : Prop where
  hasData : hasWorkloadStatusData st = true
  obsOk : ∀ n, st.observedGeneration = some n → 1 ≤ n ∧ n ≤ Nayutar.OrderedSet.maxInt64
  condsOk : ValidConds st.conditions
  currentOk : ∀ n, st.currentUnits = some n → 0 ≤ n ∧ n ≤ Nayutar.OrderedSet.maxInt64
  readyOk : ∀ n, st.readyUnits = some n → 0 ≤ n ∧ n ≤ Nayutar.OrderedSet.maxInt64

structure ValidContainerStatus (c : ContainerStatusIR) : Prop where
  nameOk : Nayutar.Netpol.isValidTenantName c.name = true
  stateOk : c.state = "pending" ∨ c.state = "running" ∨ c.state = "exited"
  lastExitOk : ∀ n, c.lastExitCode = some n → Nayutar.OrderedSet.inInt64 n = true
  exitedHasCode : c.state = "exited" → c.lastExitCode.isSome = true

def ValidContainerStatuses (cs : List ContainerStatusIR) : Prop :=
  cs.Pairwise (fun a b => Nayutar.Netpol.strLt a.name b.name = true) ∧
  cs.length ≤ maxContainers ∧
  ∀ c ∈ cs, ValidContainerStatus c

structure ValidUnitStatus (st : UnitStatusIR) : Prop where
  hasData : hasUnitStatusData st = true
  obsOk : ∀ n, st.observedGeneration = some n → 1 ≤ n ∧ n ≤ Nayutar.OrderedSet.maxInt64
  condsOk : ValidConds st.conditions
  phaseOk : ∀ p, st.phase = some p →
    p = "pending" ∨ p = "running" ∨ p = "succeeded" ∨ p = "failed"
  restartOk : ∀ n, st.restartCount = some n → 0 ≤ n ∧ n ≤ Nayutar.OrderedSet.maxInt64
  lastExitOk : ∀ n, st.lastExitCode = some n → Nayutar.OrderedSet.inInt64 n = true
  containersOk : ValidContainerStatuses st.containers
  crossOk :
    match st.containers with
    | [] => st.restartCount = none ∧ st.lastExitCode = none
    | [c] => st.lastExitCode = c.lastExitCode
    | _ =>
      if st.phase = some "succeeded" ∧ allContainersZeroExited st.containers = true then
        st.lastExitCode = some 0
      else st.lastExitCode = none

def ValidPeer : PeerIR → Prop
  | .tenant pt => Nayutar.Netpol.isValidTenantName pt = true
  | .cidr pc => (parseCIDR pc).isSome = true

def ValidPorts (proto : Nayutar.Netpol.RuleProto) : Option PortRangeIR → Prop
  | none => True
  | some pr =>
    minPort ≤ pr.min ∧ pr.min ≤ pr.max ∧ pr.max ≤ maxPort ∧
    (proto = .tcp ∨ proto = .udp)

structure ValidNetpolRule (r : NetpolRuleIR) : Prop where
  keyOk : isRuleKey r.key = true
  peerOk : ValidPeer r.peer
  notIcmp : r.protocol ≠ .icmp
  portsOk : ValidPorts r.protocol r.ports

def ValidIR (ir : EnvelopeIR) : Prop :=
  ValidMeta ir.envMeta ∧
  match ir.body with
  | .workload ws st =>
    ir.envMeta.kind = .workload ∧
    utf8ByteLen ir.envMeta.name ≤ krmLabelValueMaxLength ∧
    ValidWorkloadSpec ws ∧
    (∀ s, st = some s → ValidWorkloadStatus s)
  | .unit us st =>
    ir.envMeta.kind = .unit ∧ ValidUnitSpec us ∧
    (∀ s, st = some s → ValidUnitStatus s)
  | .secret dm =>
    ir.envMeta.kind = .secret ∧
    dm.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
    (∀ p ∈ dm, isDataKey p.1 = true)
  | .configmap dm =>
    ir.envMeta.kind = .configmap ∧
    dm.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
    (∀ p ∈ dm, isDataKey p.1 = true)
  | .networkpolicy ns =>
    ir.envMeta.kind = .networkpolicy ∧
    canonicalNetpolRulesAux false 0 0 ns.rules = true ∧
    Nayutar.OrderedSet.step * Int.ofNat ns.rules.length ≤ Nayutar.OrderedSet.maxInt64 ∧
    (∀ r ∈ ns.rules, ValidNetpolRule r)

theorem fieldsKeysAllowed_get_none (allowed : List String) (q : String)
    (hnot : allowed.contains q = false) :
    ∀ (fs : Fields), fieldsKeysAllowed allowed fs = true → fs.get q = none
  | .nil, _ => rfl
  | .cons k _ rest, h => by
    simp only [fieldsKeysAllowed, Bool.and_eq_true] at h
    have hne : k ≠ q := by
      intro heq; subst heq; rw [h.1] at hnot; cases hnot
    simp only [Fields.get, hne, ite_false]
    exact fieldsKeysAllowed_get_none allowed q hnot rest h.2

theorem extractKVFields_allStrings : ∀ {fs : Fields},
    fieldsSorted fs → Nayutar.Envelope.allStrings fs = true →
    (extractKVFields fs).Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
    kvToFields (extractKVFields fs) = fs ∧
    ∀ p ∈ extractKVFields fs, fs.get p.1 = some (.str p.2)
  | .nil, _, _ => ⟨List.Pairwise.nil, rfl, fun _ hm => nomatch hm⟩
  | .cons k v rest, hs, hall => by
    cases v with
    | str s =>
      simp only [Nayutar.Envelope.allStrings] at hall
      obtain ⟨ihpw, ihkv, ihget⟩ := extractKVFields_allStrings hs.2 hall
      refine ⟨List.pairwise_cons.mpr ⟨?_, ihpw⟩, ?_, ?_⟩
      · intro q hq
        exact fieldsAllGt_mem_key_lt hs.1 (ihget q hq)
      · simp [extractKVFields, kvToFields, ihkv]
      · intro q hq
        rcases List.mem_cons.mp hq with rfl | hqm
        · simp [Fields.get]
        · have hg := ihget q hqm
          have hne : k ≠ q.1 := strLt_ne (fieldsAllGt_mem_key_lt hs.1 hg)
          simp [Fields.get, hne, hg]
    | int _ => simp [Nayutar.Envelope.allStrings] at hall
    | dec _ => simp [Nayutar.Envelope.allStrings] at hall
    | bool _ => simp [Nayutar.Envelope.allStrings] at hall
    | enum _ => simp [Nayutar.Envelope.allStrings] at hall
    | qty _ _ => simp [Nayutar.Envelope.allStrings] at hall
    | ref _ => simp [Nayutar.Envelope.allStrings] at hall
    | list _ => simp [Nayutar.Envelope.allStrings] at hall
    | record _ => simp [Nayutar.Envelope.allStrings] at hall

theorem extractKVFields_kvMapOk {ck : String → Bool} : ∀ {fs : Fields},
    fieldsSorted fs → kvMapOk ck fs = true →
    (extractKVFields fs).Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) ∧
    (∀ p ∈ extractKVFields fs, ck p.1 = true ∧ fs.get p.1 = some (.str p.2)) ∧
    kvToFields (extractKVFields fs) = fs
  | .nil, _, _ => ⟨List.Pairwise.nil, fun _ hm => (nomatch hm), rfl⟩
  | .cons k v rest, hs, hok => by
    cases v with
    | str s =>
      simp only [kvMapOk, Bool.and_eq_true] at hok
      obtain ⟨ihpw, ihmem, ihkv⟩ := extractKVFields_kvMapOk hs.2 hok.2
      refine ⟨List.pairwise_cons.mpr ⟨?_, ihpw⟩, ?_, ?_⟩
      · intro q hq
        exact fieldsAllGt_mem_key_lt hs.1 (ihmem q hq).2
      · intro q hq
        rcases List.mem_cons.mp hq with rfl | hqm
        · exact ⟨hok.1, by simp [Fields.get]⟩
        · obtain ⟨hck, hg⟩ := ihmem q hqm
          have hne : k ≠ q.1 := strLt_ne (fieldsAllGt_mem_key_lt hs.1 hg)
          exact ⟨hck, by simp [Fields.get, hne, hg]⟩
      · simp [extractKVFields, kvToFields, ihkv]
    | int _ => simp [kvMapOk] at hok
    | dec _ => simp [kvMapOk] at hok
    | bool _ => simp [kvMapOk] at hok
    | enum _ => simp [kvMapOk] at hok
    | qty _ _ => simp [kvMapOk] at hok
    | ref _ => simp [kvMapOk] at hok
    | list _ => simp [kvMapOk] at hok
    | record _ => simp [kvMapOk] at hok

theorem stringsToValues_extractStringList {ne : Bool} : ∀ {vs : Values},
    valuesAllStrings ne vs = true →
    stringsToValues (extractStringList vs) = vs
  | .nil, _ => rfl
  | .cons v rest, hok => by
    cases v with
    | str s =>
      simp only [valuesAllStrings, Bool.and_eq_true] at hok
      have ih := stringsToValues_extractStringList hok.2
      simp only [extractStringList, stringsToValues, List.map_cons, listToValues]
      exact congrArg (Values.cons (Value.str s)) ih
    | int _ => simp [valuesAllStrings] at hok
    | dec _ => simp [valuesAllStrings] at hok
    | bool _ => simp [valuesAllStrings] at hok
    | enum _ => simp [valuesAllStrings] at hok
    | qty _ _ => simp [valuesAllStrings] at hok
    | ref _ => simp [valuesAllStrings] at hok
    | list _ => simp [valuesAllStrings] at hok
    | record _ => simp [valuesAllStrings] at hok

theorem extractStringList_isEmpty_iff {ne : Bool} : ∀ {vs : Values},
    valuesAllStrings ne vs = true → ((extractStringList vs).isEmpty = true ↔ vs = .nil)
  | .nil, _ => by simp [extractStringList]
  | .cons v rest, hok => by
    cases v <;> simp [valuesAllStrings, extractStringList] at hok ⊢

theorem extractKVFields_isEmpty_iff_allStrings : ∀ {fs : Fields},
    Nayutar.Envelope.allStrings fs = true → ((extractKVFields fs).isEmpty = true ↔ fs = .nil)
  | .nil, _ => by simp [extractKVFields]
  | .cons _ v _, h => by cases v <;> simp [Nayutar.Envelope.allStrings, extractKVFields] at h ⊢

theorem extractKVFields_isEmpty_iff_kvMapOk {ck : String → Bool} : ∀ {fs : Fields},
    kvMapOk ck fs = true → ((extractKVFields fs).isEmpty = true ↔ fs = .nil)
  | .nil, _ => by simp [extractKVFields]
  | .cons _ v _, h => by cases v <;> simp [kvMapOk, extractKVFields] at h ⊢

theorem completeMountsFields_allGt {a : String} : ∀ {gs : Fields},
    fieldsAllGt a gs → fieldsAllGt a (completeMountsFields gs)
  | .nil, _ => trivial
  | .cons _ v rest, h => by
    cases v <;> exact ⟨h.1, completeMountsFields_allGt h.2⟩

theorem completeMountsFields_preserves_sorted : ∀ {fs : Fields},
    fieldsSorted fs → fieldsSorted (completeMountsFields fs) ∧
    (∀ k, (completeMountsFields fs).get k = (fs.get k).map (fun v =>
      match v with | .record mfs => .record (completeMountFields mfs) | x => x))
  | .nil, _ => ⟨trivial, fun _ => rfl⟩
  | .cons k v rest, hs => by
    obtain ⟨ihs, ihg⟩ := completeMountsFields_preserves_sorted hs.2
    cases v with
    | record mfs =>
      refine ⟨⟨completeMountsFields_allGt hs.1, ihs⟩, fun q => ?_⟩
      simp only [completeMountsFields, Fields.get]
      split
      · rfl
      · exact ihg q
    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
      refine ⟨⟨completeMountsFields_allGt hs.1, ihs⟩, fun q => ?_⟩
      simp only [completeMountsFields, Fields.get]
      split
      · rfl
      · exact ihg q

theorem condKeysOk_fieldsKeysAllowed : ∀ (rec : Fields),
    Nayutar.Envelope.condKeysOk rec = true →
    fieldsKeysAllowed ["state", "reason", "since"] rec = true
  | .nil, _ => rfl
  | .cons k' _ r', hckeys => by
    simp only [Nayutar.Envelope.condKeysOk, Bool.and_eq_true, Bool.or_eq_true, beq_iff_eq] at hckeys
    simp only [fieldsKeysAllowed, Bool.and_eq_true, list_contains_eq_true_iff, List.mem_cons, List.not_mem_nil, or_false]
    exact ⟨by rcases hckeys.1 with (rfl | rfl) | rfl <;> simp, condKeysOk_fieldsKeysAllowed r' hckeys.2⟩

theorem extractEnvelopeConds_valid : ∀ {fs : Fields},
    fieldsSorted fs → fldsTreeSorted fs → Nayutar.Envelope.condsOk fs = true →
    ValidConds (extractEnvelopeConds fs) ∧
    condsToFields (extractEnvelopeConds fs) = fs ∧
    (∀ c ∈ extractEnvelopeConds fs, ∃ rec, fs.get c.condType = some (.record rec))
  | .nil, _, _, _ => ⟨⟨List.Pairwise.nil, fun _ hm => nomatch hm⟩, rfl, fun _ hm => nomatch hm⟩
  | .cons t v rest, hs, ht, hok => by
    cases v with
    | record rec =>
      simp only [Nayutar.Envelope.condsOk, Bool.and_eq_true] at hok
      obtain ⟨⟨htok, hcok⟩, hrestOk⟩ := hok
      unfold Nayutar.Envelope.condOk at hcok
      simp only [Bool.and_eq_true] at hcok
      obtain ⟨⟨⟨hckeys, hst⟩, hreas⟩, hsn⟩ := hcok
      cases hstg : rec.get "state" with
      | none => rw [hstg] at hst; simp [Nayutar.Envelope.stateOk] at hst
      | some stv =>
        cases stv with
        | enum stStr =>
          rw [hstg] at hst
          simp only [Nayutar.Envelope.stateOk, Bool.or_eq_true, beq_iff_eq] at hst
          cases hrg : rec.get "reason" with
          | none => rw [hrg] at hreas; simp [Nayutar.Envelope.reasonOk] at hreas
          | some rv =>
            cases rv with
            | str rStr =>
              rw [hrg] at hreas
              simp only [Nayutar.Envelope.reasonOk] at hreas
              have hsinceEq : (match rec.get "since" with | some (.str s) => some s | _ => none) =
                  (match rec.get "since" with | some (.str s) => some s | _ => none) := rfl
              have hsinceValid : ∀ sn, (match rec.get "since" with | some (.str s) => some s | _ => none) = some sn →
                  Nayutar.Envelope.isTimestamp sn = true := by
                intro sn hsnEq
                cases hsng : rec.get "since" with
                | none => rw [hsng] at hsnEq; cases hsnEq
                | some snv =>
                  rw [hsng] at hsn hsnEq
                  cases snv with
                  | str s => cases hsnEq; exact hsn
                  | _ => cases hsnEq
              have hcondRecEq : condToFields
                  { condType := t, state := stStr, reason := rStr,
                    since := match rec.get "since" with | some (.str s) => some s | _ => none } = rec := by
                have hcs : fieldsSorted (condToFields
                    { condType := t, state := stStr, reason := rStr,
                      since := match rec.get "since" with | some (.str s) => some s | _ => none }) := by
                  unfold condToFields
                  cases (match rec.get "since" with | some (.str s) => some s | _ => none)
                  · exact ⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩
                  · exact ⟨⟨by decide, ⟨by decide, trivial⟩⟩, ⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩⟩
                apply fieldsSorted_ext _ _ hcs ht.1.1
                intro q
                by_cases hq1 : q = "reason"
                · subst hq1; simp [condToFields, Fields.get, hrg]
                · by_cases hq2 : q = "state"
                  · subst hq2
                    cases (match rec.get "since" with | some (.str s) => some s | _ => none) <;>
                      simp [condToFields, Nayutar.Envelope.optField, Fields.get, hstg]
                  · by_cases hq3 : q = "since"
                    · subst hq3
                      cases hsng : rec.get "since" with
                      | none => simp [condToFields, Nayutar.Envelope.optField, Fields.get]
                      | some snv =>
                        rw [hsng] at hsn
                        cases snv with
                        | str s => simp [condToFields, Nayutar.Envelope.optField, Fields.get]
                        | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ | record _ =>
                          simp [Nayutar.Envelope.optString] at hsn
                    · have hnone : rec.get q = none := by
                        have hck : fieldsKeysAllowed ["state", "reason", "since"] rec = true :=
                          condKeysOk_fieldsKeysAllowed rec hckeys
                        exact fieldsKeysAllowed_get_none ["state", "reason", "since"] q
                          (by simp [hq1, hq2, hq3]) rec hck
                      rw [hnone]
                      cases (match rec.get "since" with | some (.str s) => some s | _ => none) <;>
                        simp [condToFields, Nayutar.Envelope.optField, Fields.get, Ne.symm hq1, Ne.symm hq2, Ne.symm hq3]
              obtain ⟨⟨ihpw, ihv⟩, ihf, ihget⟩ := extractEnvelopeConds_valid hs.2 ht.2 hrestOk
              refine ⟨⟨List.pairwise_cons.mpr ⟨?_, ihpw⟩, ?_⟩, ?_, ?_⟩
              · intro q hq
                obtain ⟨_, hqg⟩ := ihget q hq
                exact fieldsAllGt_mem_key_lt hs.1 hqg
              · intro c hc
                simp only [extractEnvelopeConds, hstg, hrg, List.mem_cons] at hc
                rcases hc with rfl | hct
                · exact ⟨htok, by rcases hst with (rfl | rfl) | rfl <;> simp, hreas, hsinceValid⟩
                · exact ihv c hct
              · simp only [extractEnvelopeConds, condsToFields, hstg, hrg]
                rw [ihf]
                congr 2
              · intro c hc
                rcases List.mem_cons.mp hc with rfl | hct
                · exact ⟨rec, by simp [Fields.get]⟩
                · obtain ⟨r', hrg'⟩ := ihget c hct
                  have hne : t ≠ c.condType := strLt_ne (fieldsAllGt_mem_key_lt hs.1 hrg')
                  exact ⟨r', by simp [Fields.get, hne, hrg']⟩
            | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ | record _ =>
              rw [hrg] at hreas; simp [Nayutar.Envelope.reasonOk] at hreas
        | str _ | int _ | dec _ | bool _ | qty _ _ | ref _ | list _ | record _ =>
          rw [hstg] at hst; simp [Nayutar.Envelope.stateOk] at hst
    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
      simp [Nayutar.Envelope.condsOk, Nayutar.Envelope.condOk] at hok

theorem extractEnvelopeConds_isEmpty_iff : ∀ {fs : Fields},
    Nayutar.Envelope.condsOk fs = true → ((extractEnvelopeConds fs).isEmpty = true ↔ fs = .nil)
  | .nil, _ => by simp [extractEnvelopeConds]
  | .cons _ v _, h => by
    cases v <;> simp [Nayutar.Envelope.condsOk, Nayutar.Envelope.condOk, extractEnvelopeConds] at h ⊢

theorem completeContainerFields_sorted {fs : Fields} (hs : fieldsSorted fs) :
    fieldsSorted (completeContainerFields fs) :=
  updateFieldValue_sorted hs

theorem completeContainersFields_allGt {a : String} : ∀ {fs : Fields},
    fieldsAllGt a fs → fieldsAllGt a (completeContainersFields fs)
  | .nil, _ => trivial
  | .cons _ v _, h => by cases v <;> exact ⟨h.1, completeContainersFields_allGt h.2⟩

theorem completeContainersFields_preserves_sorted : ∀ {fs : Fields},
    fieldsSorted fs →
    fieldsSorted (completeContainersFields fs) ∧
    ∀ k, (completeContainersFields fs).get k = (fs.get k).map (fun v =>
      match v with | .record cfs => .record (completeContainerFields cfs) | x => x)
  | .nil, _ => ⟨trivial, fun _ => rfl⟩
  | .cons k v rest, hs => by
    obtain ⟨ihs, ihg⟩ := completeContainersFields_preserves_sorted hs.2
    cases v <;>
      exact ⟨⟨completeContainersFields_allGt hs.1, ihs⟩, fun q => by
        simp only [completeContainersFields, Fields.get]; split <;> first | rfl | exact ihg q⟩

theorem completeUnitTemplateFields_sorted {fs : Fields} (hs : fieldsSorted fs) :
    fieldsSorted (completeUnitTemplateFields fs) := by
  unfold completeUnitTemplateFields
  exact insertFieldIfAbsent_sorted (insertFieldIfAbsent_sorted (insertFieldIfAbsent_sorted
    (insertFieldIfAbsent_sorted (insertFieldIfAbsent_sorted (insertFieldIfAbsent_sorted
      (updateFieldValue_sorted hs))))))

theorem stripContainerEmpty_sorted {fs : Fields} (hs : fieldsSorted fs) :
    fieldsSorted (stripContainerEmpty fs) := by
  unfold stripContainerEmpty
  exact stripFieldWhen_sorted (stripFieldWhen_sorted (stripFieldWhen_sorted
    (stripFieldWhen_sorted (updateFieldValue_sorted hs))))

theorem stripContainersEmpty_allGt {a : String} : ∀ {fs : Fields},
    fieldsAllGt a fs → fieldsAllGt a (stripContainersEmpty fs)
  | .nil, _ => trivial
  | .cons _ v _, h => by cases v <;> exact ⟨h.1, stripContainersEmpty_allGt h.2⟩

theorem stripContainersEmpty_preserves_sorted : ∀ {fs : Fields},
    fieldsSorted fs →
    fieldsSorted (stripContainersEmpty fs) ∧
    ∀ k, (stripContainersEmpty fs).get k = (fs.get k).map (fun v =>
      match v with | .record cfs => .record (stripContainerEmpty cfs) | x => x)
  | .nil, _ => ⟨trivial, fun _ => rfl⟩
  | .cons k v rest, hs => by
    obtain ⟨ihs, ihg⟩ := stripContainersEmpty_preserves_sorted hs.2
    cases v <;>
      exact ⟨⟨stripContainersEmpty_allGt hs.1, ihs⟩, fun q => by
        simp only [stripContainersEmpty, Fields.get]; split <;> first | rfl | exact ihg q⟩

theorem stripUnitTemplateEmpty_sorted {fs : Fields} (hs : fieldsSorted fs) :
    fieldsSorted (stripUnitTemplateEmpty fs) := by
  unfold stripUnitTemplateEmpty
  exact stripFieldWhen_sorted (stripFieldWhen_sorted (stripFieldWhen_sorted (updateFieldValue_sorted hs)))

theorem encodeEnvelopeUnitTemplate_sorted (t : UnitTemplateIR) :
    fieldsSorted (encodeEnvelopeUnitTemplate t) := by
  unfold encodeEnvelopeUnitTemplate
  exact ⟨⟨by decide, ⟨by decide, ⟨by decide, trivial⟩⟩⟩,
    ⟨⟨by decide, ⟨by decide, trivial⟩⟩, ⟨⟨by decide, trivial⟩, ⟨trivial, trivial⟩⟩⟩⟩


theorem canonicalNetpolRulesAux_key_props :
    ∀ {sawEgr : Bool} {ingIdx egrIdx : Nat} {rs : List NetpolRuleIR},
    canonicalNetpolRulesAux sawEgr ingIdx egrIdx rs = true →
    ∀ r ∈ rs,
      (r.direction = .ingress ∧ sawEgr = false ∧ ∃ i, ingIdx ≤ i ∧ i < ingIdx + rs.length ∧ r.key = "ingress-" ++ natToDecStr i) ∨
      (r.direction = .egress ∧ ∃ j, egrIdx ≤ j ∧ j < egrIdx + rs.length ∧ r.key = "egress-" ++ natToDecStr j)
  | _, _, _, [], _, _, hm => nomatch hm
  | sawEgr, ingIdx, egrIdx, r0 :: rs, hc, r, hm => by
    simp only [canonicalNetpolRulesAux] at hc
    cases hd : r0.direction with
    | ingress =>
      rw [hd] at hc
      simp only [Bool.and_eq_true, Bool.not_eq_true', beq_iff_eq] at hc
      obtain ⟨⟨hse, hkey⟩, hrest⟩ := hc
      rcases List.mem_cons.mp hm with rfl | hrt
      · left
        exact ⟨hd, hse, ingIdx, Nat.le_refl _, by simp, hkey⟩
      · rcases canonicalNetpolRulesAux_key_props hrest r hrt with
            ⟨hdir, _, i, hi1, hi2, hik⟩ | ⟨hdir, j, hj1, hj2, hjk⟩
        · left
          exact ⟨hdir, hse, i, by omega, by simp only [List.length_cons]; omega, hik⟩
        · right
          exact ⟨hdir, j, hj1, by simp only [List.length_cons]; omega, hjk⟩
    | egress =>
      rw [hd] at hc
      simp only [Bool.and_eq_true, beq_iff_eq] at hc
      obtain ⟨hkey, hrest⟩ := hc
      rcases List.mem_cons.mp hm with rfl | hrt
      · right
        exact ⟨hd, egrIdx, Nat.le_refl _, by simp, hkey⟩
      · rcases canonicalNetpolRulesAux_key_props hrest r hrt with
            ⟨_, hse, _⟩ | ⟨hdir, j, hj1, hj2, hjk⟩
        · cases hse
        · right
          exact ⟨hdir, j, by omega, by simp only [List.length_cons]; omega, hjk⟩

theorem str_append_left_inj {p a b : String} (h : p ++ a = p ++ b) : a = b := by
  have hl := congrArg String.toList h
  simp only [String.toList_append] at hl
  exact String.ext (List.append_cancel_left hl)

theorem ingress_ne_egress_prefix (a b : String) :
    "ingress-" ++ a ≠ "egress-" ++ b := by
  intro h
  have hl := congrArg String.toList h
  simp [String.toList_append] at hl

theorem canonicalNetpolRulesAux_nodup :
    ∀ {sawEgr : Bool} {ingIdx egrIdx : Nat} {rs : List NetpolRuleIR},
    ingIdx + rs.length < 10 ^ 19 → egrIdx + rs.length < 10 ^ 19 →
    canonicalNetpolRulesAux sawEgr ingIdx egrIdx rs = true →
    (rs.map NetpolRuleIR.key).Nodup
  | _, _, _, [], _, _, _ => List.Pairwise.nil
  | sawEgr, ingIdx, egrIdx, r0 :: rs, hi, he, hc => by
    simp only [List.map_cons, List.nodup_cons]
    simp only [canonicalNetpolRulesAux] at hc
    cases hd : r0.direction with
    | ingress =>
      rw [hd] at hc
      simp only [Bool.and_eq_true, Bool.not_eq_true', beq_iff_eq] at hc
      obtain ⟨⟨_, hkey⟩, hrest⟩ := hc
      refine ⟨?_, canonicalNetpolRulesAux_nodup (by simp at hi; omega) (by simp at he; omega) hrest⟩
      intro hmem
      rcases List.mem_map.mp hmem with ⟨r, hr, hrk⟩
      rcases canonicalNetpolRulesAux_key_props hrest r hr with
          ⟨_, _, i, hi1, hi2, hik⟩ | ⟨_, j, _, _, hjk⟩
      · rw [hik, hkey] at hrk
        have hdec := str_append_left_inj hrk
        have heq := natToDecStr_inj (by simp at hi; omega) (by simp at hi; omega) hdec
        omega
      · rw [hjk, hkey] at hrk
        exact ingress_ne_egress_prefix (natToDecStr ingIdx) (natToDecStr j) hrk.symm
    | egress =>
      rw [hd] at hc
      simp only [Bool.and_eq_true, beq_iff_eq] at hc
      obtain ⟨hkey, hrest⟩ := hc
      refine ⟨?_, canonicalNetpolRulesAux_nodup (by simp at hi; omega) (by simp at he; omega) hrest⟩
      intro hmem
      rcases List.mem_map.mp hmem with ⟨r, hr, hrk⟩
      rcases canonicalNetpolRulesAux_key_props hrest r hr with
          ⟨_, hse, _⟩ | ⟨_, j, hj1, hj2, hjk⟩
      · cases hse
      · rw [hjk, hkey] at hrk
        have hdec := str_append_left_inj hrk
        have heq := natToDecStr_inj (by simp at he; omega) (by simp at he; omega) hdec
        omega

theorem hasDup_eq_false_of_nodup {α : Type} [DecidableEq α] :
    ∀ {xs : List α}, xs.Nodup → Nayutar.OrderedSet.hasDup xs = false
  | [], _ => rfl
  | x :: xs, hnd => by
    simp only [List.nodup_cons] at hnd
    simp only [Nayutar.OrderedSet.hasDup, Bool.or_eq_false_iff,
      list_contains_eq_false_iff]
    exact ⟨hnd.1, hasDup_eq_false_of_nodup hnd.2⟩

theorem netpolRuleToKeyedFields_props (r : NetpolRuleIR) :
    (Value.record (netpolRuleToKeyedFields r)).unique = true ∧
    (netpolRuleToKeyedFields r).get "name" = some (.str r.key) ∧
    (Nayutar.OrderedSet.stripField (netpolRuleToKeyedFields r) "name").get Nayutar.OrderedSet.orderField = none ∧
    (Value.record (Nayutar.OrderedSet.stripField (netpolRuleToKeyedFields r) "name")).unique = true := by
  unfold netpolRuleToKeyedFields
  cases hp : r.peer <;> cases hpt : r.ports <;>
    simp [Nayutar.Envelope.optField, Value.unique, Fields.unique, Fields.keysDistinct, Fields.get,
      Nayutar.OrderedSet.stripField, Nayutar.OrderedSet.orderField]

def netpolRuleToItem (r : NetpolRuleIR) : Nayutar.OrderedSet.Item :=
  { key := r.key, value := Nayutar.OrderedSet.stripField (netpolRuleToKeyedFields r) "name" }

theorem extractKeyedItems_netpolRules :
    ∀ {rs : List NetpolRuleIR}, (∀ r ∈ rs, isRuleKey r.key = true) →
    Nayutar.OrderedSet.extractKeyedItems "name" (rs.map netpolRuleToKeyedFields) =
      some (rs.map netpolRuleToItem)
  | [], _ => rfl
  | r :: rs, hok => by
    have hvk := (isMountKey_validKey (hok r List.mem_cons_self)).2.2
    obtain ⟨hu, hname, _, _⟩ := netpolRuleToKeyedFields_props r
    have ih := extractKeyedItems_netpolRules (fun x hx => hok x (List.mem_cons_of_mem r hx))
    simp [List.map_cons, Nayutar.OrderedSet.extractKeyedItems, hu, hname, hvk, ih, netpolRuleToItem]

theorem fromKeyedSlice_netpolRules_ok {rs : List NetpolRuleIR}
    (hcanon : canonicalNetpolRulesAux false 0 0 rs = true)
    (hbound : Nayutar.OrderedSet.step * Int.ofNat rs.length ≤ Nayutar.OrderedSet.maxInt64)
    (hok : ∀ r ∈ rs, isRuleKey r.key = true) :
    Nayutar.OrderedSet.fromKeyedSlice (rs.map netpolRuleToKeyedFields) "name" =
      .ok (Nayutar.OrderedSet.buildFromItems 0 (rs.map netpolRuleToItem)) := by
  have hmax : Nayutar.OrderedSet.maxInt64 = 9223372036854775807 := rfl
  have hstep : Nayutar.OrderedSet.step = 10 := rfl
  have hpow19 : (10 : Nat) ^ 19 = 10000000000000000000 := by decide
  have hlen19 : 0 + rs.length < 10 ^ 19 := by
    have hb := hbound
    simp only [Int.ofNat_eq_natCast, hstep, hmax] at hb
    omega
  have hnd := canonicalNetpolRulesAux_nodup hlen19 hlen19 hcanon
  unfold Nayutar.OrderedSet.fromKeyedSlice
  have hvkf : Nayutar.OrderedSet.validKeyField "name" = true := by decide
  rw [hvkf]
  simp only [Bool.not_true, Bool.false_eq_true, ite_false]
  rw [extractKeyedItems_netpolRules hok]
  dsimp only
  unfold Nayutar.OrderedSet.fromItems
  have hall1 : (rs.map netpolRuleToItem).all (fun it =>
      Nayutar.OrderedSet.validKey it.key && (Value.record it.value).unique) = true := by
    rw [List.all_eq_true]
    intro it hit
    rcases List.mem_map.mp hit with ⟨r, hr, rfl⟩
    simp only [Bool.and_eq_true, netpolRuleToItem]
    exact ⟨(isMountKey_validKey (hok r hr)).2.2, (netpolRuleToKeyedFields_props r).2.2.2⟩
  have hall2 : (rs.map netpolRuleToItem).all (fun it =>
      (it.value.get Nayutar.OrderedSet.orderField).isNone) = true := by
    rw [List.all_eq_true]
    intro it hit
    rcases List.mem_map.mp hit with ⟨r, _, rfl⟩
    simp [netpolRuleToItem, (netpolRuleToKeyedFields_props r).2.2.1]
  have hkeysEq : (rs.map netpolRuleToItem).map Nayutar.OrderedSet.Item.key = rs.map NetpolRuleIR.key := by
    simp [List.map_map, Function.comp, netpolRuleToItem]
  have hdup : Nayutar.OrderedSet.hasDup ((rs.map netpolRuleToItem).map Nayutar.OrderedSet.Item.key) = false := by
    rw [hkeysEq]
    exact hasDup_eq_false_of_nodup hnd
  have hbnd : decide (Nayutar.OrderedSet.step * Int.ofNat (rs.map netpolRuleToItem).length ≤
      Nayutar.OrderedSet.maxInt64) = true := by
    rw [List.length_map]
    exact decide_eq_true_eq.mpr hbound
  simp only [hall1, hall2, hdup, hbnd, Bool.not_true, Bool.false_eq_true, ite_false]

theorem canonicalNetpolOrdersAux_getElem :
    ∀ {idx : Nat} {es : List Nayutar.OrderedSet.Entry},
    canonicalNetpolOrdersAux idx es = true →
    ∀ (i : Nat) (hi : i < es.length),
      (es[i]'hi).order = Nayutar.OrderedSet.step * (Int.ofNat (idx + i) + 1)
  | _, [], _, i, hi => by simp at hi
  | idx, e :: es, hc, 0, _ => by
    simp only [canonicalNetpolOrdersAux, Bool.and_eq_true, beq_iff_eq] at hc
    simpa using hc.1
  | idx, e :: es, hc, i + 1, hi => by
    simp only [canonicalNetpolOrdersAux, Bool.and_eq_true] at hc
    have ih := canonicalNetpolOrdersAux_getElem hc.2 i (by simp at hi; omega)
    have hadd : idx + 1 + i = idx + (i + 1) := by omega
    rw [hadd] at ih
    exact ih

theorem completeNetpolRulesFields_allGt {a : String} : ∀ {gs : Fields},
    fieldsAllGt a gs → fieldsAllGt a (completeNetpolRulesFields gs)
  | .nil, _ => trivial
  | .cons _ v _, h => by
    cases v <;> exact ⟨h.1, completeNetpolRulesFields_allGt h.2⟩

theorem completeNetpolRulesFields_props : ∀ {fs : Fields},
    fieldsSorted fs → fldsTreeSorted fs →
    fieldsSorted (completeNetpolRulesFields fs) ∧
    fldsTreeSorted (completeNetpolRulesFields fs) ∧
    ∀ k, (completeNetpolRulesFields fs).get k = (fs.get k).map (fun v =>
      match v with | .record rfs => .record (completeNetpolRuleFields rfs) | x => x)
  | .nil, _, _ => ⟨trivial, trivial, fun _ => rfl⟩
  | .cons k v rest, hs, ht => by
    obtain ⟨ihs, iht, ihg⟩ := completeNetpolRulesFields_props hs.2 ht.2
    cases v with
    | record rfs =>
      have hcrSorted : valTreeSorted (.record (completeNetpolRuleFields rfs)) := by
        unfold completeNetpolRuleFields insertFieldIfAbsent
        split
        · exact ht.1
        · rename_i hnone
          have hnone' : rfs.get "protocol" = none := by
            cases hg : rfs.get "protocol" with
            | none => rfl
            | some _ => rw [hg] at hnone; simp at hnone
          exact ⟨insertFieldSorted_sorted ht.1.1 hnone',
            insertFieldSorted_treeSorted (show valTreeSorted (.enum "any") from trivial) ht.1.2⟩
      refine ⟨⟨completeNetpolRulesFields_allGt hs.1, ihs⟩, ⟨hcrSorted, iht⟩, fun q => ?_⟩
      simp only [completeNetpolRulesFields, Fields.get]
      split
      · rfl
      · exact ihg q
    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
      refine ⟨⟨completeNetpolRulesFields_allGt hs.1, ihs⟩, ⟨ht.1, iht⟩, fun q => ?_⟩
      simp only [completeNetpolRulesFields, Fields.get]
      split
      · rfl
      · exact ihg q

theorem netpolRulesSchemaOkAux_get {seen : List Int} : ∀ {fs : Fields} {k : String} {v : Value},
    netpolRulesSchemaOkAux seen fs = true → fs.get k = some v →
    isRuleKey k = true ∧ ∃ rec, v = .record rec ∧ netpolRuleSchemaOk rec = true
  | .nil, _, _, _, hg => by simp [Fields.get] at hg
  | .cons k' v' rest, k, v, hok, hg => by
    cases v' with
    | record rec =>
      simp only [netpolRulesSchemaOkAux] at hok
      split at hok
      · cases hok
      · rename_i hkr
        simp only [Bool.or_eq_true, Bool.not_eq_true', not_or, Bool.not_eq_false] at hkr
        cases hord : rec.get "order" with
        | none => rw [hord] at hok; cases hok
        | some ov =>
          cases ov with
          | int ord =>
            rw [hord] at hok
            simp only [Bool.and_eq_true] at hok
            simp only [Fields.get] at hg
            split at hg
            · rename_i heq; subst heq; cases hg
              exact ⟨hkr.1, rec, rfl, hkr.2⟩
            · exact netpolRulesSchemaOkAux_get hok.2 hg
          | _ => rw [hord] at hok; cases hok
    | str _ | int _ | dec _ | bool _ | enum _ | qty _ _ | ref _ | list _ =>
      simp [netpolRulesSchemaOkAux] at hok

theorem stripField_get_ne {t q : String} (hq : q ≠ t) : ∀ (fs : Fields),
    (Nayutar.OrderedSet.stripField fs t).get q = fs.get q
  | .nil => rfl
  | .cons k v rest => by
    simp only [Nayutar.OrderedSet.stripField]
    by_cases hkt : k = t
    · subst hkt; simp [Fields.get, Ne.symm hq, stripField_get_ne hq rest]
    · simp only [hkt, ite_false, Fields.get]
      split
      · rfl
      · exact stripField_get_ne hq rest

theorem stripField_get_self (t : String) : ∀ (fs : Fields),
    (Nayutar.OrderedSet.stripField fs t).get t = none
  | .nil => rfl
  | .cons k v rest => by
    simp only [Nayutar.OrderedSet.stripField]
    split
    · exact stripField_get_self t rest
    · rename_i hne; simp [Fields.get, hne, stripField_get_self t rest]

theorem buildFromItems_get_of_getElem {items : List Nayutar.OrderedSet.Item}
    (hnd : (items.map Nayutar.OrderedSet.Item.key).Nodup) :
    ∀ {idx : Nat} (i : Nat) (hi : i < items.length),
    (Nayutar.OrderedSet.buildFromItems idx items).get (items[i]'hi).key =
      some (Value.record (.cons Nayutar.OrderedSet.orderField
        (.int (Nayutar.OrderedSet.step * (Int.ofNat (idx + i) + 1))) (items[i]'hi).value))
  | _, 0, hi => by
    cases items with
    | nil => simp at hi
    | cons it rest =>
      simp [Nayutar.OrderedSet.buildFromItems, Fields.get]
  | idx, i + 1, hi => by
    cases items with
    | nil => simp at hi
    | cons it rest =>
      simp only [List.map_cons, List.nodup_cons] at hnd
      have hne : it.key ≠ (rest[i]'(by simp at hi; omega)).key := by
        intro heq
        exact hnd.1 (List.mem_map.mpr ⟨rest[i]'(by simp at hi; omega), List.getElem_mem _, heq.symm⟩)
      simp only [Nayutar.OrderedSet.buildFromItems, Fields.get, List.getElem_cons_succ, hne, ite_false]
      have ih := buildFromItems_get_of_getElem hnd.2 (idx := idx + 1) i (by simp at hi; omega)
      have hadd : idx + 1 + i = idx + (i + 1) := by omega
      rw [hadd] at ih
      exact ih

theorem buildFromItems_get_none_of_not_mem :
    ∀ {idx : Nat} {items : List Nayutar.OrderedSet.Item} {q : String},
    q ∉ items.map Nayutar.OrderedSet.Item.key →
    (Nayutar.OrderedSet.buildFromItems idx items).get q = none
  | _, [], _, _ => rfl
  | idx, it :: rest, q, hnot => by
    simp only [List.map_cons, List.mem_cons, not_or] at hnot
    simp only [Nayutar.OrderedSet.buildFromItems, Fields.get, Ne.symm hnot.1, ite_false]
    exact buildFromItems_get_none_of_not_mem hnot.2

def containerToItem (c : ContainerSpecIR) : Nayutar.OrderedSet.Item :=
  { key := c.name, value := Nayutar.OrderedSet.stripField (containerToKeyedFields c) "name" }

theorem stringsToValues_unique_local : ∀ (xs : List String),
    (stringsToValues xs).unique = true ∧ valsTreeSorted (stringsToValues xs)
  | [] => ⟨rfl, trivial⟩
  | _ :: xs => by
    obtain ⟨hu, ht⟩ := stringsToValues_unique_local xs
    exact ⟨by simpa [stringsToValues, listToValues, Values.unique, Value.unique] using hu, ⟨trivial, ht⟩⟩

theorem kvToFields_sorted_unique_local : ∀ {xs : List (String × String)},
    xs.Pairwise (fun a b => Nayutar.Netpol.strLt a.1 b.1 = true) →
    fieldsSorted (kvToFields xs) ∧ fldsTreeSorted (kvToFields xs) ∧
    (Value.record (kvToFields xs)).unique = true
  | [], _ => ⟨trivial, trivial, rfl⟩
  | (k, v) :: rest, hp => by
    simp only [List.pairwise_cons] at hp
    obtain ⟨ihs, iht, ihu⟩ := kvToFields_sorted_unique_local hp.2
    have hgtAux : ∀ (rs : List (String × String)),
        (∀ p ∈ rs, Nayutar.Netpol.strLt k p.1 = true) → fieldsAllGt k (kvToFields rs) := by
      intro rs
      induction rs with
      | nil => intro _; trivial
      | cons p ps ihp =>
        intro hall
        exact ⟨hall p List.mem_cons_self, ihp (fun x hx => hall x (List.mem_cons_of_mem p hx))⟩
    have hgt : fieldsAllGt k (kvToFields rest) := hgtAux rest hp.1
    have hfs : fieldsSorted (kvToFields ((k, v) :: rest)) := ⟨hgt, ihs⟩
    have hfu : Fields.unique (kvToFields ((k, v) :: rest)) = true := by
      simp only [Value.unique, Bool.and_eq_true] at ihu
      simp [kvToFields, Fields.unique, Value.unique, ihu.2]
    exact ⟨hfs, ⟨trivial, iht⟩, by simp [Value.unique, fieldsSorted_keysDistinct hfs, hfu]⟩

theorem stripField_allGt_local {a t : String} : ∀ {gs : Fields},
    fieldsAllGt a gs → fieldsAllGt a (Nayutar.OrderedSet.stripField gs t)
  | .nil, _ => trivial
  | .cons _ _ _, hg => by
    simp only [Nayutar.OrderedSet.stripField]
    split
    · exact stripField_allGt_local hg.2
    · exact ⟨hg.1, stripField_allGt_local hg.2⟩

theorem stripField_sorted_local {t : String} : ∀ {fs : Fields},
    fieldsSorted fs → fieldsSorted (Nayutar.OrderedSet.stripField fs t)
  | .nil, _ => trivial
  | .cons _ _ _, hfs => by
    simp only [Nayutar.OrderedSet.stripField]
    split
    · exact stripField_sorted_local hfs.2
    · exact ⟨stripField_allGt_local hfs.1, stripField_sorted_local hfs.2⟩

theorem stripField_unique_local {t : String} : ∀ {fs : Fields},
    Fields.unique fs = true → Fields.unique (Nayutar.OrderedSet.stripField fs t) = true
  | .nil, _ => rfl
  | .cons _ _ _, hu => by
    simp only [Fields.unique, Bool.and_eq_true] at hu
    simp only [Nayutar.OrderedSet.stripField]
    split
    · exact stripField_unique_local hu.2
    · simp [Fields.unique, hu.1, stripField_unique_local hu.2]

theorem containerToKeyedFields_props {c : ContainerSpecIR} (hc : ValidContainerSpec c) :
    (Value.record (containerToKeyedFields c)).unique = true ∧
    (containerToKeyedFields c).get "name" = some (.str c.name) ∧
    (Nayutar.OrderedSet.stripField (containerToKeyedFields c) "name").get Nayutar.OrderedSet.orderField = none ∧
    (Value.record (Nayutar.OrderedSet.stripField (containerToKeyedFields c) "name")).unique = true := by
  have hoptAllGt : ∀ {a k : String} {o : Option Value} {rest : Fields},
      Nayutar.Netpol.strLt a k = true → fieldsAllGt a rest → fieldsAllGt a (Nayutar.Envelope.optField k o rest) := by
    intro a k o rest hlt hr; cases o <;> simp [Nayutar.Envelope.optField, fieldsAllGt, hlt, hr]
  have hoptSorted : ∀ {k : String} {o : Option Value} {rest : Fields},
      fieldsAllGt k rest → fieldsSorted rest → fieldsSorted (Nayutar.Envelope.optField k o rest) := by
    intro k o rest hgt hs; cases o <;> simp [Nayutar.Envelope.optField, fieldsSorted, hgt, hs]
  have hoptU : ∀ {k : String} {o : Option Value} {rest : Fields},
      (∀ v, o = some v → v.unique = true) → Fields.unique rest = true →
      Fields.unique (Nayutar.Envelope.optField k o rest) = true := by
    intro k o rest ho hr
    cases o with
    | none => exact hr
    | some v => simp [Nayutar.Envelope.optField, Fields.unique, ho v rfl, hr]
  have hsorted : fieldsSorted (containerToKeyedFields c) := by
    unfold containerToKeyedFields
    refine hoptSorted (hoptAllGt (by decide) (hoptAllGt (by decide) ⟨by decide,
      ⟨by decide, hoptAllGt (by decide) trivial⟩⟩)) ?_
    refine hoptSorted (hoptAllGt (by decide) ⟨by decide,
      ⟨by decide, hoptAllGt (by decide) trivial⟩⟩) ?_
    refine hoptSorted ⟨by decide,
      ⟨by decide, hoptAllGt (by decide) trivial⟩⟩ ?_
    refine ⟨⟨by decide, hoptAllGt (by decide) trivial⟩, ?_⟩
    exact ⟨hoptAllGt (by decide) trivial, hoptSorted trivial trivial⟩
  have hfu : Fields.unique (containerToKeyedFields c) = true := by
    unfold containerToKeyedFields
    refine hoptU (fun v hv => ?_) (hoptU (fun v hv => ?_) (hoptU (fun v hv => ?_) ?_))
    · split at hv
      · cases hv
      · cases hv; exact (stringsToValues_unique_local c.args).1
    · split at hv
      · cases hv
      · cases hv; exact (stringsToValues_unique_local c.command).1
    · split at hv
      · cases hv
      · cases hv
        rw [sortKV_of_pairwise hc.envSorted]
        exact (kvToFields_sorted_unique_local hc.envSorted).2.2
    · simp only [Fields.unique, Value.unique, Bool.true_and]
      exact hoptU (fun v hv => by cases hwd : c.workingDir <;> rw [hwd] at hv <;> cases hv; rfl) rfl
  have hkd : (containerToKeyedFields c).keysDistinct = true := fieldsSorted_keysDistinct hsorted
  have hstripSorted : ∀ {fs : Fields} (t : String), fieldsSorted fs → fieldsSorted (Nayutar.OrderedSet.stripField fs t) :=
    fun _ hfs => stripField_sorted_local hfs
  have hstripU : ∀ {fs : Fields} (t : String), Fields.unique fs = true → Fields.unique (Nayutar.OrderedSet.stripField fs t) = true :=
    fun _ hu => stripField_unique_local hu
  have hgetName : (containerToKeyedFields c).get "name" = some (.str c.name) := by
    unfold containerToKeyedFields
    cases c.args.isEmpty <;> cases c.command.isEmpty <;> cases c.env.isEmpty <;>
      simp [Nayutar.Envelope.optField, Fields.get]
  have hgetOrd : (Nayutar.OrderedSet.stripField (containerToKeyedFields c) "name").get Nayutar.OrderedSet.orderField = none := by
    rw [stripField_get_ne (by decide : Nayutar.OrderedSet.orderField ≠ "name")]
    unfold containerToKeyedFields
    cases c.args.isEmpty <;> cases c.command.isEmpty <;> cases c.env.isEmpty <;>
      cases c.workingDir <;>
      simp [Nayutar.Envelope.optField, Fields.get, Nayutar.OrderedSet.orderField]
  refine ⟨by simp [Value.unique, hkd, hfu], hgetName, hgetOrd, ?_⟩
  simp [Value.unique, fieldsSorted_keysDistinct (hstripSorted "name" hsorted), hstripU "name" hfu]

theorem extractKeyedItems_containers :
    ∀ {cs : List ContainerSpecIR}, (∀ c ∈ cs, ValidContainerSpec c) →
    Nayutar.OrderedSet.extractKeyedItems "name" (cs.map containerToKeyedFields) =
      some (cs.map containerToItem)
  | [], _ => rfl
  | c :: cs, hok => by
    have hc := hok c List.mem_cons_self
    have hvk := (isValidTenantName_validKey hc.nameOk).2.2
    obtain ⟨hu, hname, _, _⟩ := containerToKeyedFields_props hc
    have ih := extractKeyedItems_containers (fun x hx => hok x (List.mem_cons_of_mem c hx))
    simp [List.map_cons, Nayutar.OrderedSet.extractKeyedItems, hu, hname, hvk, ih, containerToItem]

theorem fromKeyedSlice_containers_ok {cs : List ContainerSpecIR}
    (hlen : cs.length ≤ maxContainers)
    (hnd : (cs.map ContainerSpecIR.name).Nodup)
    (hok : ∀ c ∈ cs, ValidContainerSpec c) :
    Nayutar.OrderedSet.fromKeyedSlice (cs.map containerToKeyedFields) "name" =
      .ok (Nayutar.OrderedSet.buildFromItems 0 (cs.map containerToItem)) := by
  unfold Nayutar.OrderedSet.fromKeyedSlice
  have hvkf : Nayutar.OrderedSet.validKeyField "name" = true := by decide
  rw [hvkf]
  simp only [Bool.not_true, Bool.false_eq_true, ite_false]
  rw [extractKeyedItems_containers hok]
  dsimp only
  unfold Nayutar.OrderedSet.fromItems
  have hall1 : (cs.map containerToItem).all (fun it =>
      Nayutar.OrderedSet.validKey it.key && (Value.record it.value).unique) = true := by
    rw [List.all_eq_true]
    intro it hit
    rcases List.mem_map.mp hit with ⟨c, hc, rfl⟩
    simp only [Bool.and_eq_true, containerToItem]
    exact ⟨(isValidTenantName_validKey (hok c hc).nameOk).2.2, (containerToKeyedFields_props (hok c hc)).2.2.2⟩
  have hall2 : (cs.map containerToItem).all (fun it =>
      (it.value.get Nayutar.OrderedSet.orderField).isNone) = true := by
    rw [List.all_eq_true]
    intro it hit
    rcases List.mem_map.mp hit with ⟨c, hc, rfl⟩
    simp [containerToItem, (containerToKeyedFields_props (hok c hc)).2.2.1]
  have hkeysEq : (cs.map containerToItem).map Nayutar.OrderedSet.Item.key = cs.map ContainerSpecIR.name := by
    simp [List.map_map, Function.comp, containerToItem]
  have hdup : Nayutar.OrderedSet.hasDup ((cs.map containerToItem).map Nayutar.OrderedSet.Item.key) = false := by
    rw [hkeysEq]
    exact hasDup_eq_false_of_nodup hnd
  have hbound : Nayutar.OrderedSet.step * Int.ofNat cs.length ≤ Nayutar.OrderedSet.maxInt64 := by
    have hmax : Nayutar.OrderedSet.maxInt64 = 9223372036854775807 := rfl
    have hstep : Nayutar.OrderedSet.step = 10 := rfl
    have hmc : maxContainers = 32 := rfl
    rw [hstep, hmax]; rw [hmc] at hlen
    simp only [Int.ofNat_eq_natCast]; omega
  have hbnd : decide (Nayutar.OrderedSet.step * Int.ofNat (cs.map containerToItem).length ≤
      Nayutar.OrderedSet.maxInt64) = true := by
    rw [List.length_map]
    exact decide_eq_true_eq.mpr hbound
  simp only [hall1, hall2, hdup, hbnd, Bool.not_true, Bool.false_eq_true, ite_false]

theorem completeContainersFields_length : ∀ (cfs : Fields),
    (completeContainersFields cfs).length = cfs.length
  | .nil => rfl
  | .cons _ v r => by cases v <;> simp [completeContainersFields, Fields.length, completeContainersFields_length r]

mutual
  theorem valUnique_of_sorted : ∀ (v : Value), valTreeSorted v → v.unique = true
    | .str _, _ => rfl
    | .int _, _ => rfl
    | .dec _, _ => rfl
    | .bool _, _ => rfl
    | .enum _, _ => rfl
    | .qty _ _, _ => rfl
    | .ref _, _ => rfl
    | .list vs, h => valsUnique_of_sorted vs h
    | .record fs, h => by
      simp only [Value.unique, Bool.and_eq_true]
      exact ⟨fieldsSorted_keysDistinct h.1, fldsUnique_of_sorted fs h.2⟩

  theorem valsUnique_of_sorted : ∀ (vs : Values), valsTreeSorted vs → vs.unique = true
    | .nil, _ => rfl
    | .cons v vs, h => by
      simp only [Values.unique, Bool.and_eq_true]
      exact ⟨valUnique_of_sorted v h.1, valsUnique_of_sorted vs h.2⟩

  theorem fldsUnique_of_sorted : ∀ (fs : Fields), fldsTreeSorted fs → Fields.unique fs = true
    | .nil, _ => rfl
    | .cons _ v rest, h => by
      simp only [Fields.unique, Bool.and_eq_true]
      exact ⟨valUnique_of_sorted v h.1, fldsUnique_of_sorted rest h.2⟩
end

theorem insertFieldIfAbsent_treeSorted {k : String} {v : Value} (hv : valTreeSorted v) :
    ∀ {fs : Fields}, fldsTreeSorted fs → fldsTreeSorted (insertFieldIfAbsent k v fs) := by
  intro fs ht; unfold insertFieldIfAbsent; split
  · exact ht
  · exact insertFieldSorted_treeSorted hv ht

theorem updateFieldValue_treeSorted {target : String} {f : Value → Value}
    (hf : ∀ v, valTreeSorted v → valTreeSorted (f v)) :
    ∀ {fs : Fields}, fldsTreeSorted fs → fldsTreeSorted (updateFieldValue target f fs)
  | .nil, _ => trivial
  | .cons _ v rest, ht => by
    simp only [updateFieldValue]; split
    · exact ⟨hf v ht.1, ht.2⟩
    · exact ⟨ht.1, updateFieldValue_treeSorted hf ht.2⟩

theorem stripFieldWhen_treeSorted {target : String} {p : Value → Bool} :
    ∀ {fs : Fields}, fldsTreeSorted fs → fldsTreeSorted (stripFieldWhen target p fs)
  | .nil, _ => trivial
  | .cons _ _ rest, ht => by
    simp only [stripFieldWhen]; split
    · exact ht.2
    · exact ⟨ht.1, stripFieldWhen_treeSorted ht.2⟩

theorem completeMountsFields_treeSorted :
    ∀ {fs : Fields}, fldsTreeSorted fs → fldsTreeSorted (completeMountsFields fs)
  | .nil, _ => trivial
  | .cons _ (.record _) _, ht =>
    ⟨⟨insertFieldIfAbsent_sorted ht.1.1,
      insertFieldIfAbsent_treeSorted (show valTreeSorted (.str defaultMountType) from trivial) ht.1.2⟩,
     completeMountsFields_treeSorted ht.2⟩
  | .cons _ (.str _) _, ht | .cons _ (.int _) _, ht | .cons _ (.dec _) _, ht
  | .cons _ (.bool _) _, ht | .cons _ (.enum _) _, ht | .cons _ (.qty _ _) _, ht
  | .cons _ (.ref _) _, ht | .cons _ (.list _) _, ht =>
    ⟨ht.1, completeMountsFields_treeSorted ht.2⟩

theorem stripMountsEmpty_allGt {a : String} : ∀ {fs : Fields},
    fieldsAllGt a fs → fieldsAllGt a (stripMountsEmpty fs)
  | .nil, _ => trivial
  | .cons _ v _, h => by cases v <;> exact ⟨h.1, stripMountsEmpty_allGt h.2⟩

theorem stripMountsEmpty_sorted : ∀ {fs : Fields},
    fieldsSorted fs → fieldsSorted (stripMountsEmpty fs)
  | .nil, _ => trivial
  | .cons _ v _, hs => by cases v <;> exact ⟨stripMountsEmpty_allGt hs.1, stripMountsEmpty_sorted hs.2⟩

theorem stripMountsEmpty_treeSorted :
    ∀ {fs : Fields}, fldsTreeSorted fs → fldsTreeSorted (stripMountsEmpty fs)
  | .nil, _ => trivial
  | .cons _ (.record _) _, ht =>
    ⟨⟨stripFieldWhen_sorted (stripFieldWhen_sorted ht.1.1),
      stripFieldWhen_treeSorted (stripFieldWhen_treeSorted ht.1.2)⟩,
     stripMountsEmpty_treeSorted ht.2⟩
  | .cons _ (.str _) _, ht | .cons _ (.int _) _, ht | .cons _ (.dec _) _, ht
  | .cons _ (.bool _) _, ht | .cons _ (.enum _) _, ht | .cons _ (.qty _ _) _, ht
  | .cons _ (.ref _) _, ht | .cons _ (.list _) _, ht =>
    ⟨ht.1, stripMountsEmpty_treeSorted ht.2⟩

theorem completeContainerFields_treeSorted {fs : Fields} (hs : fieldsSorted fs) (ht : fldsTreeSorted fs) :
    valTreeSorted (.record (completeContainerFields fs)) := by
  unfold completeContainerFields
  exact ⟨updateFieldValue_sorted hs,
    updateFieldValue_treeSorted (fun v hv => by
      cases v with
      | record mfs => exact ⟨(completeMountsFields_preserves_sorted hv.1).1, completeMountsFields_treeSorted hv.2⟩
      | _ => exact hv) ht⟩

theorem completeContainersFields_treeSorted :
    ∀ {fs : Fields}, fldsTreeSorted fs → fldsTreeSorted (completeContainersFields fs)
  | .nil, _ => trivial
  | .cons _ (.record _) _, ht =>
    ⟨completeContainerFields_treeSorted ht.1.1 ht.1.2, completeContainersFields_treeSorted ht.2⟩
  | .cons _ (.str _) _, ht | .cons _ (.int _) _, ht | .cons _ (.dec _) _, ht
  | .cons _ (.bool _) _, ht | .cons _ (.enum _) _, ht | .cons _ (.qty _ _) _, ht
  | .cons _ (.ref _) _, ht | .cons _ (.list _) _, ht =>
    ⟨ht.1, completeContainersFields_treeSorted ht.2⟩

theorem completeUnitTemplateFields_treeSorted {fs : Fields} (hs : fieldsSorted fs) (ht : fldsTreeSorted fs) :
    valTreeSorted (.record (completeUnitTemplateFields fs)) := by
  unfold completeUnitTemplateFields
  have h1s : fieldsSorted (updateFieldValue "containers" (fun v => match v with | .record cfs => .record (completeContainersFields cfs) | x => x) fs) :=
    updateFieldValue_sorted hs
  have h1t : fldsTreeSorted (updateFieldValue "containers" (fun v => match v with | .record cfs => .record (completeContainersFields cfs) | x => x) fs) :=
    updateFieldValue_treeSorted (fun v hv => by
      cases v with
      | record cfs => exact ⟨(completeContainersFields_preserves_sorted hv.1).1, completeContainersFields_treeSorted hv.2⟩
      | _ => exact hv) ht
  refine ⟨insertFieldIfAbsent_sorted (insertFieldIfAbsent_sorted (insertFieldIfAbsent_sorted (insertFieldIfAbsent_sorted (insertFieldIfAbsent_sorted (insertFieldIfAbsent_sorted h1s))))),
    insertFieldIfAbsent_treeSorted (v := .int defaultStopGraceMs) trivial
      (insertFieldIfAbsent_treeSorted (v := .str defaultRuntimeClass) trivial
        (insertFieldIfAbsent_treeSorted (v := .enum defaultRestartEnum) trivial
          (insertFieldIfAbsent_treeSorted (v := .int defaultBackoffResetMs) trivial
            (insertFieldIfAbsent_treeSorted (v := .int defaultBackoffMaxMs) trivial
              (insertFieldIfAbsent_treeSorted (v := .int defaultBackoffBaseMs) trivial h1t)))))⟩

theorem stripContainerEmpty_treeSorted {fs : Fields} (hs : fieldsSorted fs) (ht : fldsTreeSorted fs) :
    valTreeSorted (.record (stripContainerEmpty fs)) := by
  unfold stripContainerEmpty
  have h1s : fieldsSorted (updateFieldValue "mounts" (fun v => match v with | .record mfs => .record (stripMountsEmpty mfs) | x => x) fs) :=
    updateFieldValue_sorted hs
  have h1t : fldsTreeSorted (updateFieldValue "mounts" (fun v => match v with | .record mfs => .record (stripMountsEmpty mfs) | x => x) fs) :=
    updateFieldValue_treeSorted (fun v hv => by
      cases v with
      | record mfs => exact ⟨stripMountsEmpty_sorted hv.1, stripMountsEmpty_treeSorted hv.2⟩
      | _ => exact hv) ht
  exact ⟨stripFieldWhen_sorted (stripFieldWhen_sorted (stripFieldWhen_sorted (stripFieldWhen_sorted h1s))),
    stripFieldWhen_treeSorted (stripFieldWhen_treeSorted (stripFieldWhen_treeSorted (stripFieldWhen_treeSorted h1t)))⟩

theorem stripContainersEmpty_treeSorted :
    ∀ {fs : Fields}, fldsTreeSorted fs → fldsTreeSorted (stripContainersEmpty fs)
  | .nil, _ => trivial
  | .cons _ (.record _) _, ht =>
    ⟨stripContainerEmpty_treeSorted ht.1.1 ht.1.2, stripContainersEmpty_treeSorted ht.2⟩
  | .cons _ (.str _) _, ht | .cons _ (.int _) _, ht | .cons _ (.dec _) _, ht
  | .cons _ (.bool _) _, ht | .cons _ (.enum _) _, ht | .cons _ (.qty _ _) _, ht
  | .cons _ (.ref _) _, ht | .cons _ (.list _) _, ht =>
    ⟨ht.1, stripContainersEmpty_treeSorted ht.2⟩

theorem stripUnitTemplateEmpty_treeSorted {fs : Fields} (hs : fieldsSorted fs) (ht : fldsTreeSorted fs) :
    valTreeSorted (.record (stripUnitTemplateEmpty fs)) := by
  unfold stripUnitTemplateEmpty
  have h1s : fieldsSorted (updateFieldValue "containers" (fun v => match v with | .record cfs => .record (stripContainersEmpty cfs) | x => x) fs) :=
    updateFieldValue_sorted hs
  have h1t : fldsTreeSorted (updateFieldValue "containers" (fun v => match v with | .record cfs => .record (stripContainersEmpty cfs) | x => x) fs) :=
    updateFieldValue_treeSorted (fun v hv => by
      cases v with
      | record cfs => exact ⟨(stripContainersEmpty_preserves_sorted hv.1).1, stripContainersEmpty_treeSorted hv.2⟩
      | _ => exact hv) ht
  exact ⟨stripFieldWhen_sorted (stripFieldWhen_sorted (stripFieldWhen_sorted h1s)),
    stripFieldWhen_treeSorted (stripFieldWhen_treeSorted (stripFieldWhen_treeSorted h1t))⟩

theorem completeNetpolSpecFields_treeSorted {fs : Fields} (hs : fieldsSorted fs) (ht : fldsTreeSorted fs) :
    valTreeSorted (.record (completeNetpolSpecFields fs)) := by
  unfold completeNetpolSpecFields
  have h1s : fieldsSorted (updateFieldValue "rules" (fun v => match v with | .record rfs => .record (completeNetpolRulesFields rfs) | x => x) fs) :=
    updateFieldValue_sorted hs
  have h1t : fldsTreeSorted (updateFieldValue "rules" (fun v => match v with | .record rfs => .record (completeNetpolRulesFields rfs) | x => x) fs) :=
    updateFieldValue_treeSorted (fun v hv => by
      cases v with
      | record rfs =>
        have hp := completeNetpolRulesFields_props hv.1 hv.2
        exact ⟨hp.1, hp.2.1⟩
      | _ => exact hv) ht
  exact ⟨insertFieldIfAbsent_sorted h1s, insertFieldIfAbsent_treeSorted (v := .enum "allow") trivial h1t⟩

theorem stripEmptyContainers_completeKindSchema_treeSorted (rKind : ResourceKind) {top : Fields}
    (hs : valTreeSorted (.record top)) :
    valTreeSorted (stripEmptyContainers rKind (completeKindSchema rKind (.record top))) := by
  have hcomp : valTreeSorted (completeKindSchema rKind (.record top)) := by
    cases rKind <;> unfold completeKindSchema
    · exact ⟨updateFieldValue_sorted hs.1, updateFieldValue_treeSorted (fun sv hsv => by
        cases sv with
        | record sf => exact ⟨updateFieldValue_sorted hsv.1, updateFieldValue_treeSorted (fun tv htv => by
            cases tv with | record tf => exact completeUnitTemplateFields_treeSorted htv.1 htv.2 | _ => exact htv) hsv.2⟩
        | _ => exact hsv) hs.2⟩
    · exact ⟨updateFieldValue_sorted hs.1, updateFieldValue_treeSorted (fun sv hsv => by
        cases sv with
        | record sf => exact completeUnitTemplateFields_treeSorted hsv.1 hsv.2
        | _ => exact hsv) hs.2⟩
    · exact hs
    · exact hs
    · exact ⟨updateFieldValue_sorted hs.1, updateFieldValue_treeSorted (fun sv hsv => by
        cases sv with | record sf => exact completeNetpolSpecFields_treeSorted hsv.1 hsv.2 | _ => exact hsv) hs.2⟩
  have hstrip : ∀ {v : Value}, valTreeSorted v → valTreeSorted (stripEmptyContainers rKind v) := by
    intro v hv
    cases v with
    | record fs =>
      unfold stripEmptyContainers stripStatusEmpty
      have h0s : fieldsSorted (updateFieldValue "meta" (fun mv => match mv with | .record mf => .record (stripFieldWhen "labels" isEmptyValue mf) | x => x) fs) :=
        updateFieldValue_sorted hv.1
      have h0t : fldsTreeSorted (updateFieldValue "meta" (fun mv => match mv with | .record mf => .record (stripFieldWhen "labels" isEmptyValue mf) | x => x) fs) :=
        updateFieldValue_treeSorted (fun mv hmv => by
          cases mv with | record mf => exact ⟨stripFieldWhen_sorted hmv.1, stripFieldWhen_treeSorted hmv.2⟩ | _ => exact hmv) hv.2
      have hfin : ∀ {fs1 : Fields}, fieldsSorted fs1 → fldsTreeSorted fs1 →
          valTreeSorted (.record (stripFieldWhen "status" isEmptyValue (updateFieldValue "status" (fun stv => match stv with
            | .record stf => .record (stripFieldWhen "containers" isEmptyValue (stripFieldWhen "condition" isEmptyValue stf))
            | x => x) fs1))) := by
        intro fs1 hs1 ht1
        exact ⟨stripFieldWhen_sorted (updateFieldValue_sorted hs1),
          stripFieldWhen_treeSorted (updateFieldValue_treeSorted (fun stv hstv => by
            cases stv with
            | record stf => exact ⟨stripFieldWhen_sorted (stripFieldWhen_sorted hstv.1),
                stripFieldWhen_treeSorted (stripFieldWhen_treeSorted hstv.2)⟩
            | _ => exact hstv) ht1)⟩
      cases rKind
      · exact hfin (updateFieldValue_sorted h0s) (updateFieldValue_treeSorted (fun sv hsv => by
          cases sv with
          | record sf => exact ⟨stripFieldWhen_sorted (updateFieldValue_sorted hsv.1), stripFieldWhen_treeSorted (updateFieldValue_treeSorted (fun tv htv => by
              cases tv with | record tf => exact stripUnitTemplateEmpty_treeSorted htv.1 htv.2 | _ => exact htv) hsv.2)⟩
          | _ => exact hsv) h0t)
      · exact hfin (updateFieldValue_sorted h0s) (updateFieldValue_treeSorted (fun sv hsv => by
          cases sv with
          | record sf =>
            have hu := stripUnitTemplateEmpty_treeSorted hsv.1 hsv.2
            exact ⟨stripFieldWhen_sorted hu.1, stripFieldWhen_treeSorted hu.2⟩
          | _ => exact hsv) h0t)
      · exact hfin (stripFieldWhen_sorted (updateFieldValue_sorted h0s)) (stripFieldWhen_treeSorted (updateFieldValue_treeSorted (fun sv hsv => by
          cases sv with | record sf => exact ⟨stripFieldWhen_sorted hsv.1, stripFieldWhen_treeSorted hsv.2⟩ | _ => exact hsv) h0t))
      · exact hfin (stripFieldWhen_sorted (updateFieldValue_sorted h0s)) (stripFieldWhen_treeSorted (updateFieldValue_treeSorted (fun sv hsv => by
          cases sv with | record sf => exact ⟨stripFieldWhen_sorted hsv.1, stripFieldWhen_treeSorted hsv.2⟩ | _ => exact hsv) h0t))
      · exact hfin (updateFieldValue_sorted h0s) (updateFieldValue_treeSorted (fun sv hsv => by
          cases sv with | record sf => exact ⟨stripFieldWhen_sorted hsv.1, stripFieldWhen_treeSorted hsv.2⟩ | _ => exact hsv) h0t)
    | _ => exact hv
  exact hstrip hcomp

theorem stripFieldWhen_of_get_none {t : String} {p : Value → Bool} :
    ∀ {fs : Fields}, fs.get t = none → stripFieldWhen t p fs = fs
  | .nil, _ => rfl
  | .cons k v rest, h => by
    simp only [Fields.get] at h
    split at h
    · cases h
    · rename_i hne
      simp only [stripFieldWhen, hne, decide_false, Bool.false_and]
      exact congrArg (Fields.cons k v) (stripFieldWhen_of_get_none h)


end Nayutar.K8sMap.Proof
