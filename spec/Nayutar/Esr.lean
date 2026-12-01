import Nayutar.Temporal

set_option autoImplicit false

open Nayutar.Temporal

namespace Nayutar.Esr

/-!
## Layer 1: Computable Deterministic Step Core

Mirrors `core/controller` (`ReconcileWorkload`, `ReconcilePlacement`, `InScope`,
`ScopesDisjoint`, `DecideRetry`) 1-to-1 so `nayutar-drt esr` checks the exact
definitions embedded inside the Layer 2 asynchronous ESR state machine.
-/

def groupWork : String := "work.nayutar"
def kindWorkload : String := "workload"
def kindUnit : String := "unit"
def qualifiedWorkload : String := "workload.work.nayutar"
def sysNodes : String := "/sys/nodes/"

def defaultRestart : String := "onFailure"
def defaultStopGraceMs : Nat := 10000
def defaultBackoffBaseMs : Nat := 1000
def defaultBackoffMaxMs : Nat := 300000
def defaultBackoffResetMs : Nat := 60000
def defaultMountType : String := "bind"

private def isAsciiPrintable (n : Nat) : Bool :=
  decide (32 ≤ n ∧ n < 128)

private def isLowerAlnum (c : Char) : Bool :=
  let n := c.toNat
  isAsciiPrintable n &&
    (decide (48 ≤ n ∧ n ≤ 57) || decide (97 ≤ n ∧ n ≤ 122))

private def isLabelChar (c : Char) : Bool :=
  isLowerAlnum c || c == '-'

private def allLabelTail : List Char → Bool
  | [] => false
  | [c] => isLowerAlnum c
  | c :: cs => isLabelChar c && allLabelTail cs

private def isLabelChars : List Char → Bool
  | [] => false
  | [c] => isLowerAlnum c
  | c :: cs => isLowerAlnum c && allLabelTail cs

/-- RFC 1123 lowercase label (`[a-z0-9]([a-z0-9-]*[a-z0-9])?`, 1..63 chars). -/
def isLabel (s : String) : Bool :=
  let cs := s.toList
  decide (1 ≤ cs.length ∧ cs.length ≤ 63) && isLabelChars cs

private def splitCharAux (sep : Char) (cur : String) (acc : List String) : List Char → List String
  | [] => (cur :: acc).reverse
  | c :: cs =>
    if c == sep then splitCharAux sep "" (cur :: acc) cs
    else splitCharAux sep (cur.push c) acc cs

private def splitChar (sep : Char) (s : String) : List String :=
  splitCharAux sep "" [] s.toList

/-- Dot-separated subdomain of RFC 1123 labels (1..253 chars), matching `keyspace.ValidateName`. -/
def isSubdomain (s : String) : Bool :=
  let cs := s.toList
  decide (1 ≤ cs.length ∧ cs.length ≤ 253) &&
    (splitChar '.' s).all (fun e => isLabelChars e.toList)

/-- API group grammar (`"core"` or multi-label subdomain), matching `keyspace.ValidateGroup`. -/
def isGroup (s : String) : Bool :=
  s == "core" || (isSubdomain s && decide ((splitChar '.' s).length ≥ 2))

/-- Strict lexicographical comparison on character lists (ASCII byte order on RFC 1123 names). -/
def listCharLt : List Char → List Char → Bool
  | [], [] => false
  | [], _ :: _ => true
  | _ :: _, [] => false
  | a :: as, b :: bs =>
    if a.toNat < b.toNat then true
    else if b.toNat < a.toNat then false
    else listCharLt as bs

/-- Strict lexicographical comparison on strings. -/
def strLt (a b : String) : Bool :=
  listCharLt a.toList b.toList

/-- Deterministic child unit name `<workload>-<index>`, matching `controller.UnitName`. -/
def unitName (workloadName : String) (index : Nat) : String :=
  s!"{workloadName}-{index}"

inductive Verb where
  | get
  | list
  | watch
  | apply
  | prune
  | delete
  | updateStatus
  | patchStatus
  deriving Repr, DecidableEq

def Verb.isRead : Verb → Bool
  | .get | .list | .watch => true
  | _ => false

def Verb.isWrite : Verb → Bool
  | .apply | .prune | .delete | .updateStatus | .patchStatus => true
  | _ => false

inductive Entrance where
  | none
  | spec
  | status
  deriving Repr, DecidableEq

inductive ActionKind where
  | apply
  | prune
  | delete
  | updateStatus
  | patchStatus
  deriving Repr, DecidableEq

inductive RetryDisposition where
  | failClosed
  | retryCAS
  | reReadOnIndeterminate
  deriving Repr, DecidableEq

inductive ErrorClass where
  | casConflict
  | indeterminate
  | ownershipConflict
  | policyDenied
  | invalidInput
  | nonRevisionPatchConflict
  | existsErr
  | tenantLifecycle
  | outOfScope
  | otherFatal
  deriving Repr, DecidableEq

/-- Maps an abstract write error class to its RoC retry disposition, matching `controller.DecideRetry`. -/
def decideRetry : ErrorClass → RetryDisposition
  | .casConflict => .retryCAS
  | .indeterminate => .reReadOnIndeterminate
  | _ => .failClosed

inductive NodeState where
  | pending
  | ready
  | notReady
  deriving Repr, DecidableEq

inductive UnitPhase where
  | pending
  | running
  | succeeded
  | failed
  | stopped
  deriving Repr, DecidableEq

structure GroupKind where
  group : String
  kind  : String
  deriving Repr, DecidableEq

structure ObjRef where
  group : String
  kind  : String
  name  : String
  deriving Repr, DecidableEq

def emptyObjRef : ObjRef :=
  { group := "", kind := "", name := "" }

structure WritePerm where
  group    : String
  kind     : String
  entrance : Entrance
  verb     : Verb
  deriving Repr, DecidableEq

inductive MatchKind where
  | exact
  | subtree
  | root
  deriving Repr, DecidableEq

structure ScopeRule where
  matchKind   : MatchKind
  prefixPath  : List String
  allowDelete : Bool
  deriving Repr, DecidableEq

structure RefProof where
  source           : ObjRef
  backRefPresent   : Bool
  sourceRefsTarget : Bool
  deriving Repr, DecidableEq

structure Request where
  tenant       : String
  sysResource  : String
  object       : ObjRef
  entrance     : Entrance
  verb         : Verb
  leafPaths    : List (List String)
  statusPaths  : List (List String)
  refProof     : Option RefProof
  identityHash : String
  deriving Repr, DecidableEq

structure ControllerScope where
  name            : String
  tenants         : List String
  readOnlySys     : List String
  primaryKinds    : List GroupKind
  writes          : List WritePerm
  ownershipScopes : List (GroupKind × List ScopeRule)
  statusPrefixes  : List (GroupKind × List (List String))
  deriving Repr, DecidableEq

/-- Returns `true` iff `a` is a proper prefix of `b`. -/
def pathIsProperPrefix : List String → List String → Bool
  | [], _ :: _ => true
  | [], [] => false
  | _ :: _, [] => false
  | x :: xs, y :: ys => x == y && pathIsProperPrefix xs ys

/-- Returns `true` iff `p` equals `pfx` or lies strictly beneath `pfx`. -/
def pathMatchesPrefix (pfx p : List String) : Bool :=
  pfx == p || pathIsProperPrefix pfx p

/-- Returns `true` iff `p` is a valid EntranceSpec path (`spec/*` or `meta/labels/<k>`). -/
def isEntranceSpecPath : List String → Bool
  | "spec" :: _ :: _ => true
  | ["meta", "labels", _] => true
  | _ => false

def ruleAllowsPath (r : ScopeRule) (p : List String) (needDelete : Bool) : Bool :=
  if !isEntranceSpecPath p then false
  else if needDelete && !r.allowDelete then false
  else match r.matchKind with
    | .root => true
    | .exact => p == r.prefixPath
    | .subtree => pathMatchesPrefix r.prefixPath p

def scopeAllowsPath (rules : List ScopeRule) (p : List String) (needDelete : Bool) : Bool :=
  rules.any (fun r => ruleAllowsPath r p needDelete)

def lookupOwnershipRules (scopes : List (GroupKind × List ScopeRule)) (gk : GroupKind) :
    Option (List ScopeRule) :=
  match scopes with
  | [] => none
  | (k, v) :: rest => if k == gk then some v else lookupOwnershipRules rest gk

def lookupStatusPrefixes (prefixes : List (GroupKind × List (List String))) (gk : GroupKind) :
    List (List String) :=
  match prefixes with
  | [] => []
  | (k, v) :: rest => if k == gk then v else lookupStatusPrefixes rest gk

def matchesAnyPrefix (p : List String) (prefixes : List (List String)) : Bool :=
  if p.isEmpty then false
  else prefixes.any (fun pfx => pathMatchesPrefix pfx p)

/-- Request-centric rely-guarantee scope predicate, matching `controller.InScope(scope, req) == nil`. -/
def inScope (scope : ControllerScope) (req : Request) : Bool :=
  if req.sysResource != "" then
    req.tenant == "" &&
    req.object == emptyObjRef &&
    req.entrance == .none &&
    req.verb.isRead &&
    scope.readOnlySys.any (fun s => s == req.sysResource)
  else if !isLabel req.tenant || !scope.tenants.any (fun t => t == req.tenant) then
    false
  else if !isGroup req.object.group || !isLabel req.object.kind then
    false
  else
    let gk : GroupKind := { group := req.object.group, kind := req.object.kind }
    if req.verb.isRead then
      if req.entrance != .none then false
      else
        let nameOK :=
          if req.verb == .get then isSubdomain req.object.name
          else req.object.name == ""
        if !nameOK then false
        else if scope.primaryKinds.any (fun k => k == gk) then true
        else if req.verb != .get then false
        else match req.refProof with
          | none => false
          | some pf =>
            let srcGK : GroupKind := { group := pf.source.group, kind := pf.source.kind }
            pf.backRefPresent &&
            scope.primaryKinds.any (fun k => k == srcGK) &&
            pf.sourceRefsTarget
    else
      if !isSubdomain req.object.name then false
      else
        let entranceOK := match req.verb with
          | .apply | .prune | .delete => req.entrance == .spec
          | .updateStatus | .patchStatus => req.entrance == .status
          | _ => false
        let perm : WritePerm := {
          group := gk.group
          kind := gk.kind
          entrance := req.entrance
          verb := req.verb
        }
        if !entranceOK || !scope.writes.any (fun w => w == perm) then false
        else if req.entrance == .spec && (req.verb == .apply || req.verb == .prune) then
          match lookupOwnershipRules scope.ownershipScopes gk with
          | none => false
          | some rules =>
            let isPrune := req.verb == .prune
            let deleteOK := !isPrune || rules.any (fun r => r.allowDelete)
            let nonEmptyOK := req.verb != .apply || !req.leafPaths.isEmpty
            deleteOK && nonEmptyOK &&
              req.leafPaths.all (fun p => scopeAllowsPath rules p isPrune)
        else if req.entrance == .status then
          let pfxs := lookupStatusPrefixes scope.statusPrefixes gk
          if pfxs.isEmpty then true
          else !req.statusPaths.isEmpty && req.statusPaths.all (fun sp => matchesAnyPrefix sp pfxs)
        else
          true

def rulesOverlap (a b : ScopeRule) : Bool :=
  if a.matchKind == .root || b.matchKind == .root then true
  else if a.prefixPath == b.prefixPath then true
  else if a.matchKind == .subtree && pathIsProperPrefix a.prefixPath b.prefixPath then true
  else if b.matchKind == .subtree && pathIsProperPrefix b.prefixPath a.prefixPath then true
  else false

def ownershipRulesOverlap (a b : List ScopeRule) : Bool :=
  a.any (fun ra => b.any (fun rb => rulesOverlap ra rb))

def statusPrefixesOverlap (a b : List (List String)) : Bool :=
  a.any (fun pa => b.any (fun pb => pathMatchesPrefix pa pb || pathMatchesPrefix pb pa))

/-- Disjointness check between two controller write footprints, matching `controller.ScopesDisjoint`. -/
def scopesDisjoint (a b : ControllerScope) : Bool :=
  a.writes.all fun wa =>
    b.writes.all fun wb =>
      if wa.group != wb.group || wa.kind != wb.kind || wa.entrance != wb.entrance then
        true
      else
        let gk : GroupKind := { group := wa.group, kind := wa.kind }
        match wa.entrance with
        | .spec =>
          if wa.verb == .delete && wb.verb == .delete then false
          else if wa.verb == .delete || wb.verb == .delete then true
          else match lookupOwnershipRules a.ownershipScopes gk, lookupOwnershipRules b.ownershipScopes gk with
            | some sa, some sb => !ownershipRulesOverlap sa sb
            | _, _ => false
        | .status =>
          let pa := lookupStatusPrefixes a.statusPrefixes gk
          let pb := lookupStatusPrefixes b.statusPrefixes gk
          !pa.isEmpty && !pb.isEmpty && !statusPrefixesOverlap pa pb
        | .none => false

/-- Canonical scope of the `workload` controller, matching `controller.WorkloadControllerScope`. -/
def workloadControllerScope (tenants : List String) : ControllerScope :=
  let wlGK : GroupKind := { group := groupWork, kind := kindWorkload }
  let uGK : GroupKind := { group := groupWork, kind := kindUnit }
  {
    name := "workload"
    tenants := tenants
    readOnlySys := []
    primaryKinds := [wlGK, uGK]
    writes := [
      { group := groupWork, kind := kindWorkload, entrance := .status, verb := .updateStatus },
      { group := groupWork, kind := kindWorkload, entrance := .status, verb := .patchStatus },
      { group := groupWork, kind := kindUnit, entrance := .spec, verb := .apply },
      { group := groupWork, kind := kindUnit, entrance := .spec, verb := .prune },
      { group := groupWork, kind := kindUnit, entrance := .spec, verb := .delete }
    ]
    ownershipScopes := [
      (uGK, [
        { matchKind := .exact, prefixPath := ["spec", "owner"], allowDelete := true },
        { matchKind := .subtree, prefixPath := ["spec", "template"], allowDelete := true },
        { matchKind := .subtree, prefixPath := ["spec", "refs"], allowDelete := true }
      ])
    ]
    statusPrefixes := []
  }

/-- Canonical scope of the `unit-placement` controller, matching `controller.UnitPlacementControllerScope`. -/
def unitPlacementControllerScope (tenants : List String) : ControllerScope :=
  let uGK : GroupKind := { group := groupWork, kind := kindUnit }
  {
    name := "unit-placement"
    tenants := tenants
    readOnlySys := [sysNodes]
    primaryKinds := [uGK]
    writes := [
      { group := groupWork, kind := kindUnit, entrance := .spec, verb := .apply },
      { group := groupWork, kind := kindUnit, entrance := .spec, verb := .prune },
      { group := groupWork, kind := kindUnit, entrance := .status, verb := .patchStatus }
    ]
    ownershipScopes := [
      (uGK, [
        { matchKind := .subtree, prefixPath := ["spec", "placement"], allowDelete := true }
      ])
    ]
    statusPrefixes := [
      (uGK, [
        ["status", "condition", "Scheduled"],
        ["status", "condition", "Evicted"]
      ])
    ]
  }

/-! ### Workload and Placement Reconciler Data Types -/

structure Condition where
  state  : String
  reason : String
  deriving Repr, DecidableEq

structure Placement where
  node  : String
  epoch : Nat
  deriving Repr, DecidableEq

structure Mount where
  source      : String
  destination : String
  mountType   : String
  options     : List String
  deriving Repr, DecidableEq

structure ContainerTemplate where
  image          : String
  command        : List String
  args           : List String
  env            : List (String × String)
  mounts         : List (String × Mount)
  workingDir     : String
  restart        : String
  stopGraceMs    : Option Nat
  backoffBaseMs  : Option Nat
  backoffMaxMs   : Option Nat
  backoffResetMs : Option Nat
  deriving Repr, DecidableEq

structure WorkloadSpec where
  replicas : Nat
  template : ContainerTemplate
  refs     : List (String × (String × String))
  deriving Repr, DecidableEq

structure WorkloadStatus where
  observedGeneration : Nat
  desiredUnits       : Nat
  currentUnits       : Nat
  readyUnits         : Nat
  conditions         : List (String × Condition)
  deriving Repr, DecidableEq

structure UnitSpec where
  owner     : List String
  template  : ContainerTemplate
  refs      : List (String × (String × String))
  placement : Option Placement
  deriving Repr, DecidableEq

structure UnitStatus where
  phase      : UnitPhase
  conditions : List (String × Condition)
  deriving Repr, DecidableEq

structure WorkloadItem where
  name       : String
  generation : Nat
  revision   : Nat
  spec       : WorkloadSpec
  status     : WorkloadStatus
  hasStatus  : Bool
  deriving Repr, DecidableEq

structure UnitItem where
  name       : String
  generation : Nat
  revision   : Nat
  spec       : UnitSpec
  status     : UnitStatus
  hasStatus  : Bool
  deriving Repr, DecidableEq

structure NodeCandidate where
  name      : String
  state     : NodeState
  evictable : Bool
  deriving Repr, DecidableEq

structure WorkloadSnapshot where
  tenant   : String
  workload : WorkloadItem
  units    : List UnitItem
  deriving Repr, DecidableEq

structure PlacementSnapshot where
  tenant : String
  unit   : UnitItem
  nodes  : List NodeCandidate
  deriving Repr, DecidableEq

structure Action where
  kind           : ActionKind
  tenant         : String
  object         : ObjRef
  expectedRev    : Nat
  specLeafPaths  : List (List String)
  unitSpec       : Option UnitSpec
  placement      : Option Placement
  workloadStatus : Option WorkloadStatus
  statusOps      : List (String × Condition)
  deriving Repr, DecidableEq

def Action.toRequest (a : Action) : Request :=
  match a.kind with
  | .apply => {
      tenant := a.tenant, sysResource := "", object := a.object,
      entrance := .spec, verb := .apply, leafPaths := a.specLeafPaths,
      statusPaths := [], refProof := none, identityHash := ""
    }
  | .prune => {
      tenant := a.tenant, sysResource := "", object := a.object,
      entrance := .spec, verb := .prune, leafPaths := a.specLeafPaths,
      statusPaths := [], refProof := none, identityHash := ""
    }
  | .delete => {
      tenant := a.tenant, sysResource := "", object := a.object,
      entrance := .spec, verb := .delete, leafPaths := [],
      statusPaths := [], refProof := none, identityHash := ""
    }
  | .updateStatus => {
      tenant := a.tenant, sysResource := "", object := a.object,
      entrance := .status, verb := .updateStatus, leafPaths := [],
      statusPaths := [
        ["status", "observedGeneration"],
        ["status", "desiredUnits"],
        ["status", "currentUnits"],
        ["status", "readyUnits"],
        ["status", "condition", "Ready", "state"],
        ["status", "condition", "Ready", "reason"],
        ["status", "condition", "Progressing", "state"],
        ["status", "condition", "Progressing", "reason"]
      ],
      refProof := none, identityHash := ""
    }
  | .patchStatus => {
      tenant := a.tenant, sysResource := "", object := a.object,
      entrance := .status, verb := .patchStatus, leafPaths := [],
      statusPaths := a.statusOps.map (fun (c, _) => ["status", "condition", c]),
      refProof := none, identityHash := ""
    }

/-! ### Map, Template, and Node Helpers -/

def assocLast {α : Type} (key : String) : List (String × α) → Option α
  | [] => none
  | (k, v) :: rest =>
    match assocLast key rest with
    | some v' => some v'
    | none => if k == key then some v else none

def effRestart (s : String) : String :=
  if s == "" then defaultRestart else s

def effNat (o : Option Nat) (d : Nat) : Nat :=
  match o with
  | none => d
  | some v => v

def effMountType (s : String) : String :=
  if s == "" then defaultMountType else s

def mountEquiv (a b : Mount) : Bool :=
  a.source == b.source &&
  a.destination == b.destination &&
  effMountType a.mountType == effMountType b.mountType &&
  a.options == b.options

def stringMapEqual (a b : List (String × String)) : Bool :=
  a.all (fun (k, _) => assocLast k a == assocLast k b) &&
  b.all (fun (k, _) => assocLast k a == assocLast k b)

def refMapEqual (a b : List (String × (String × String))) : Bool :=
  a.all (fun (k, _) => assocLast k a == assocLast k b) &&
  b.all (fun (k, _) => assocLast k a == assocLast k b)

def mountMapEqual (a b : List (String × Mount)) : Bool :=
  let eqAt (k : String) : Bool :=
    match assocLast k a, assocLast k b with
    | some am, some bm => mountEquiv am bm
    | none, none => true
    | _, _ => false
  a.all (fun (k, _) => eqAt k) && b.all (fun (k, _) => eqAt k)

def templateEquivalent (a b : ContainerTemplate) : Bool :=
  a.image == b.image &&
  a.workingDir == b.workingDir &&
  a.command == b.command &&
  a.args == b.args &&
  stringMapEqual a.env b.env &&
  mountMapEqual a.mounts b.mounts &&
  effRestart a.restart == effRestart b.restart &&
  effNat a.stopGraceMs defaultStopGraceMs == effNat b.stopGraceMs defaultStopGraceMs &&
  effNat a.backoffBaseMs defaultBackoffBaseMs == effNat b.backoffBaseMs defaultBackoffBaseMs &&
  effNat a.backoffMaxMs defaultBackoffMaxMs == effNat b.backoffMaxMs defaultBackoffMaxMs &&
  effNat a.backoffResetMs defaultBackoffResetMs == effNat b.backoffResetMs defaultBackoffResetMs

def unitOwnedSpecMatches (desired current : UnitSpec) : Bool :=
  desired.owner == current.owner &&
  refMapEqual desired.refs current.refs &&
  templateEquivalent desired.template current.template

def hasRetiredUnitOwnedFields (desired current : UnitSpec) : Bool :=
  let retiredRef := current.refs.any (fun (k, _) => (assocLast k desired.refs).isNone)
  let retiredEnv := current.template.env.any (fun (k, _) => (assocLast k desired.template.env).isNone)
  let retiredMount := current.template.mounts.any fun (k, cm) =>
    match assocLast k desired.template.mounts with
    | none => true
    | some dm => !cm.options.isEmpty && dm.options.isEmpty
  let retiredCmd := !current.template.command.isEmpty && desired.template.command.isEmpty
  let retiredArgs := !current.template.args.isEmpty && desired.template.args.isEmpty
  let retiredWd := current.template.workingDir != "" && desired.template.workingDir == ""
  retiredRef || retiredEnv || retiredMount || retiredCmd || retiredArgs || retiredWd

def conditionMatches (conds : List (String × Condition)) (name : String) (want : Condition) : Bool :=
  match assocLast name conds with
  | none => false
  | some got => got.state == want.state && got.reason == want.reason

def workloadStatusMatches (desired current : WorkloadStatus) : Bool :=
  desired.observedGeneration == current.observedGeneration &&
  desired.desiredUnits == current.desiredUnits &&
  desired.currentUnits == current.currentUnits &&
  desired.readyUnits == current.readyUnits &&
  desired.conditions.all (fun (k, dc) =>
    match assocLast k current.conditions with
    | some cc => dc.state == cc.state && dc.reason == cc.reason
    | none => false) &&
  current.conditions.all (fun (k, _) => (assocLast k desired.conditions).isSome)

def isPlacementEligible (c : NodeCandidate) : Bool :=
  c.state == .ready && !c.evictable && isLabel c.name

def shouldEvictPlacementGo (nodeName : String) : List NodeCandidate → Bool
  | [] => true
  | n :: rest => if n.name == nodeName then n.evictable else shouldEvictPlacementGo nodeName rest

def shouldEvictPlacement (nodeName : String) (nodes : List NodeCandidate) : Bool :=
  if nodeName == "" then false
  else shouldEvictPlacementGo nodeName nodes

def selectPlacementNode (nodes : List NodeCandidate) : Option String :=
  nodes.foldl (fun best c =>
    if !isPlacementEligible c then best
    else match best with
      | none => some c.name
      | some b => if strLt c.name b then some c.name else some b) none

def desiredUnitLeafPaths (us : UnitSpec) : List (List String) :=
  let base : List (List String) := [
    ["spec", "owner"],
    ["spec", "template", "image"]
  ]
  let envPaths := us.template.env.map (fun (k, _) => ["spec", "template", "env", k])
  let refPaths := us.refs.map (fun (k, _) => ["spec", "refs", k])
  base ++ envPaths ++ refPaths

def insertUnitSorted (u : UnitItem) : List UnitItem → List UnitItem
  | [] => [u]
  | x :: xs =>
    if strLt u.name x.name then u :: x :: xs
    else x :: insertUnitSorted u xs

def sortUnitsByName : List UnitItem → List UnitItem
  | [] => []
  | u :: us => insertUnitSorted u (sortUnitsByName us)

def putUnitByName (u : UnitItem) : List UnitItem → List UnitItem
  | [] => [u]
  | x :: xs =>
    if x.name == u.name then u :: xs
    else x :: putUnitByName u xs

def findUnit (units : List UnitItem) (name : String) : Option UnitItem :=
  match units with
  | [] => none
  | u :: rest => if u.name == name then some u else findUnit rest name

def collectOwnedUnits (wlName : String) (units : List UnitItem) : List UnitItem :=
  let ownerRef : List String := [qualifiedWorkload, wlName]
  let dedup := units.foldl (fun acc u =>
    if u.spec.owner == ownerRef then putUnitByName u acc else acc) []
  sortUnitsByName dedup

def wlUnitAction (tenant : String) (wlName : String) (desiredSpec : UnitSpec)
    (leafPaths : List (List String)) (owned : List UnitItem) (i : Nat) : Option Action :=
  let uName := unitName wlName i
  let uObj : ObjRef := { group := groupWork, kind := kindUnit, name := uName }
  match findUnit owned uName with
  | none =>
    some {
      kind := .apply, tenant := tenant, object := uObj, expectedRev := 0,
      specLeafPaths := leafPaths, unitSpec := some desiredSpec, placement := none,
      workloadStatus := none, statusOps := []
    }
  | some existing =>
    if !unitOwnedSpecMatches desiredSpec existing.spec then
      let kind := if hasRetiredUnitOwnedFields desiredSpec existing.spec then ActionKind.prune else ActionKind.apply
      some {
        kind := kind, tenant := tenant, object := uObj, expectedRev := existing.revision,
        specLeafPaths := leafPaths, unitSpec := some desiredSpec, placement := none,
        workloadStatus := none, statusOps := []
      }
    else none

def wlUnitActs (tenant : String) (wl : WorkloadItem) (owned : List UnitItem) : List Action :=
  let desiredSpec : UnitSpec := {
    owner := [qualifiedWorkload, wl.name]
    template := wl.spec.template
    refs := wl.spec.refs
    placement := none
  }
  let leafPaths := desiredUnitLeafPaths desiredSpec
  (List.range wl.spec.replicas).filterMap (wlUnitAction tenant wl.name desiredSpec leafPaths owned)

def wlDeleteActs (tenant : String) (wl : WorkloadItem) (owned : List UnitItem) : List Action :=
  let desiredNames := (List.range wl.spec.replicas).map (unitName wl.name)
  owned.filterMap fun u =>
    if desiredNames.any (fun n => n == u.name) then none
    else some {
      kind := .delete, tenant := tenant,
      object := { group := groupWork, kind := kindUnit, name := u.name },
      expectedRev := u.revision, specLeafPaths := [], unitSpec := none,
      placement := none, workloadStatus := none, statusOps := []
    }

def wlReadyCount (wl : WorkloadItem) (owned : List UnitItem) : Nat :=
  let desiredSpec : UnitSpec := {
    owner := [qualifiedWorkload, wl.name]
    template := wl.spec.template
    refs := wl.spec.refs
    placement := none
  }
  ((List.range wl.spec.replicas).filter fun i =>
    match findUnit owned (unitName wl.name i) with
    | some existing => unitOwnedSpecMatches desiredSpec existing.spec && existing.status.phase == .running
    | none => false).length

def wlDesiredStatus (wl : WorkloadItem) (owned : List UnitItem) (specChanged : Bool) : WorkloadStatus :=
  let desiredUnits := wl.spec.replicas
  let currentUnits := owned.length
  let readyCount := wlReadyCount wl owned
  let settled := !specChanged && currentUnits == desiredUnits && readyCount == desiredUnits
  let readyCond : Condition :=
    if settled then { state := "true", reason := "Available" }
    else { state := "false", reason := "Reconciling" }
  let progCond : Condition :=
    if settled then { state := "false", reason := "Settled" }
    else { state := "true", reason := "Reconciling" }
  {
    observedGeneration := wl.generation
    desiredUnits := desiredUnits
    currentUnits := currentUnits
    readyUnits := readyCount
    conditions := [("Ready", readyCond), ("Progressing", progCond)]
  }

def wlStatusActs (tenant : String) (wl : WorkloadItem) (owned : List UnitItem)
    (specChanged : Bool) : List Action :=
  let desiredStatus := wlDesiredStatus wl owned specChanged
  if !wl.hasStatus || !workloadStatusMatches desiredStatus wl.status then
    [{
      kind := .updateStatus, tenant := tenant,
      object := { group := groupWork, kind := kindWorkload, name := wl.name },
      expectedRev := wl.revision, specLeafPaths := [], unitSpec := none,
      placement := none, workloadStatus := some desiredStatus, statusOps := []
    }]
  else []

/-- Pure workload reconciler, matching `controller.ReconcileWorkload` 1-to-1. -/
def reconcileWorkload (snap : WorkloadSnapshot) : Except String (List Action) :=
  let wl := snap.workload
  if !isLabel snap.tenant then
    .error s!"invalid tenant {snap.tenant}"
  else if !isSubdomain wl.name then
    .error s!"invalid workload name {wl.name}"
  else
    let owned := collectOwnedUnits wl.name snap.units
    let uActs := wlUnitActs snap.tenant wl owned
    let dActs := wlDeleteActs snap.tenant wl owned
    let sActs := wlStatusActs snap.tenant wl owned (!uActs.isEmpty || !dActs.isEmpty)
    .ok (uActs ++ dActs ++ sActs)

def plPlan (tenant : String) (u : UnitItem) (nodes : List NodeCandidate) :
    List Action × Condition × Option Condition :=
  let uObj : ObjRef := { group := groupWork, kind := kindUnit, name := u.name }
  match u.spec.placement with
  | none =>
    match selectPlacementNode nodes with
    | some target =>
      let p : Placement := { node := target, epoch := 1 }
      let act : Action := {
        kind := .apply, tenant := tenant, object := uObj, expectedRev := u.revision,
        specLeafPaths := [["spec", "placement", "node"], ["spec", "placement", "epoch"]],
        unitSpec := none, placement := some p, workloadStatus := none, statusOps := []
      }
      ([act], { state := "true", reason := "Placed" }, some { state := "false", reason := "Healthy" })
    | none =>
      ([], { state := "false", reason := "Unschedulable" }, none)
  | some cur =>
    if shouldEvictPlacement cur.node nodes then
      match selectPlacementNode nodes with
      | some nextNode =>
        let p : Placement := { node := nextNode, epoch := cur.epoch + 1 }
        let act : Action := {
          kind := .apply, tenant := tenant, object := uObj, expectedRev := u.revision,
          specLeafPaths := [["spec", "placement", "node"], ["spec", "placement", "epoch"]],
          unitSpec := none, placement := some p, workloadStatus := none, statusOps := []
        }
        ([act], { state := "true", reason := "Placed" }, some { state := "true", reason := "ReassignedAfterEviction" })
      | none =>
        let act : Action := {
          kind := .prune, tenant := tenant, object := uObj, expectedRev := u.revision,
          specLeafPaths := [], unitSpec := none, placement := none,
          workloadStatus := none, statusOps := []
        }
        ([act], { state := "false", reason := "Unschedulable" }, some { state := "true", reason := "NodeEvicted" })
    else
      ([], { state := "true", reason := "Placed" }, some { state := "false", reason := "Healthy" })

def plStatusOps (u : UnitItem) (wantScheduled : Condition) (wantEvicted : Option Condition) :
    List (String × Condition) :=
  let schedOps : List (String × Condition) :=
    if !conditionMatches u.status.conditions "Scheduled" wantScheduled then
      [("Scheduled", wantScheduled)]
    else []
  let evictOps : List (String × Condition) :=
    match wantEvicted with
    | none => []
    | some we =>
      if !conditionMatches u.status.conditions "Evicted" we then
        [("Evicted", we)]
      else []
  schedOps ++ evictOps

/-- Pure unit-placement reconciler, matching `controller.ReconcilePlacement` 1-to-1. -/
def reconcilePlacement (snap : PlacementSnapshot) : Except String (List Action) :=
  let u := snap.unit
  if !isLabel snap.tenant then
    .error s!"invalid tenant {snap.tenant}"
  else if !isSubdomain u.name then
    .error s!"invalid unit name {u.name}"
  else
    let uObj : ObjRef := { group := groupWork, kind := kindUnit, name := u.name }
    let plan := plPlan snap.tenant u snap.nodes
    let statusOps := plStatusOps u plan.2.1 plan.2.2
    let statusActs : List Action :=
      if statusOps.isEmpty then []
      else [{
        kind := .patchStatus, tenant := snap.tenant, object := uObj, expectedRev := u.revision,
        specLeafPaths := [], unitSpec := none, placement := none,
        workloadStatus := none, statusOps := statusOps
      }]
    .ok (plan.1 ++ statusActs)

/-!
## Layer 2: Asynchronous Cluster State Machine, Rely-Guarantee, and ESR Spec

Embeds the exact Layer 1 `reconcileWorkload`, `reconcilePlacement`, `inScope`,
`scopesDisjoint`, and `decideRetry` inside an asynchronous transition relation
with shared `o/` `ModRev` CAS contention, stale watch caches, in-flight request
bag (drop/delay/duplicate/reorder), crash/restart, RoC retries, and weak fairness.
-/

inductive Actor where
  | workload
  | placement
  | external
  deriving Repr, DecidableEq

structure InFlightReq where
  actor  : Actor
  action : Action
  deriving Repr, DecidableEq

structure DesiredWorkload where
  name       : String
  generation : Nat
  spec       : WorkloadSpec
  deriving Repr, DecidableEq

structure ClusterConfig where
  tenant       : String
  workloadName : String
  validTenant  : isLabel tenant = true
  validName    : isSubdomain workloadName = true

structure ClusterState where
  tenant        : String
  workload      : WorkloadItem
  units         : List UnitItem
  nodes         : List NodeCandidate
  wlCache       : WorkloadSnapshot
  plCacheUnits  : List UnitItem
  plCacheNodes  : List NodeCandidate
  inFlight      : List InFlightReq
  wlCrashed     : Bool
  plCrashed     : Bool
  wlRocRetries  : Nat
  plRocRetries  : Nat
  faultsStopped : Bool
  lastActor     : Option Actor
  lastRequest   : Option Request
  deriving Repr, DecidableEq

def storeWlSnap (s : ClusterState) : WorkloadSnapshot :=
  { tenant := s.tenant, workload := s.workload, units := s.units }

def removeUnitByName (name : String) : List UnitItem → List UnitItem
  | [] => []
  | u :: rest => if u.name == name then removeUnitByName name rest else u :: removeUnitByName name rest

def updateUnitByName (name : String) (f : UnitItem → UnitItem) : List UnitItem → List UnitItem
  | [] => []
  | u :: rest =>
    if u.name == name then f u :: rest
    else u :: updateUnitByName name f rest

def setCond (conds : List (String × Condition)) (name : String) (c : Condition) :
    List (String × Condition) :=
  conds ++ [(name, c)]

def applyCondOps (conds : List (String × Condition)) :
    List (String × Condition) → List (String × Condition)
  | [] => conds
  | (k, c) :: rest => applyCondOps (setCond conds k c) rest

/-- Applies one workload controller action to the linearizable store with strict `ModRev` CAS.
Returns `none` on CAS revision conflict, triggering `decideRetry .casConflict`. -/
def applyWorkloadAction (s : ClusterState) (act : Action) : Option ClusterState :=
  match act.kind with
  | .apply | .prune =>
    match act.unitSpec with
    | none => none
    | some ds =>
      if act.expectedRev == 0 then
        match findUnit s.units act.object.name with
        | some _ => none
        | none =>
          let newUnit : UnitItem := {
            name := act.object.name
            generation := 1
            revision := 1
            spec := { owner := ds.owner, template := ds.template, refs := ds.refs, placement := none }
            status := { phase := .pending, conditions := [] }
            hasStatus := false
          }
          some { s with
            units := s.units ++ [newUnit]
            lastActor := some .workload
            lastRequest := some act.toRequest
          }
      else
        match findUnit s.units act.object.name with
        | none => none
        | some cur =>
          if cur.revision != act.expectedRev then none
          else
            let units' := updateUnitByName act.object.name (fun u => {
              u with
              generation := u.generation + 1
              revision := u.revision + 1
              spec := { u.spec with owner := ds.owner, template := ds.template, refs := ds.refs }
            }) s.units
            some { s with
              units := units'
              lastActor := some .workload
              lastRequest := some act.toRequest
            }
  | .delete =>
    match findUnit s.units act.object.name with
    | none => none
    | some cur =>
      if cur.revision != act.expectedRev then none
      else
        some { s with
          units := removeUnitByName act.object.name s.units
          lastActor := some .workload
          lastRequest := some act.toRequest
        }
  | .updateStatus =>
    match act.workloadStatus with
    | none => none
    | some st =>
      if s.workload.revision != act.expectedRev then none
      else
        some { s with
          workload := { s.workload with revision := s.workload.revision + 1, status := st, hasStatus := true }
          lastActor := some .workload
          lastRequest := some act.toRequest
        }
  | .patchStatus => none

/-- Applies one unit-placement controller action to the linearizable store with strict `ModRev` CAS.
Touches only `spec.placement` and `Scheduled`/`Evicted` conditions while bumping shared `ModRev`. -/
def applyPlacementAction (s : ClusterState) (act : Action) : Option ClusterState :=
  match findUnit s.units act.object.name with
  | none => none
  | some cur =>
    if cur.revision != act.expectedRev then none
    else match act.kind with
      | .apply =>
        match act.placement with
        | none => none
        | some p =>
          let units' := updateUnitByName act.object.name (fun u => {
            u with
            revision := u.revision + 1
            spec := { u.spec with placement := some p }
          }) s.units
          some { s with
            units := units'
            lastActor := some .placement
            lastRequest := some act.toRequest
          }
      | .prune =>
        let units' := updateUnitByName act.object.name (fun u => {
          u with
          revision := u.revision + 1
          spec := { u.spec with placement := none }
        }) s.units
        some { s with
          units := units'
          lastActor := some .placement
          lastRequest := some act.toRequest
        }
      | .patchStatus =>
        let units' := updateUnitByName act.object.name (fun u => {
          u with
          revision := u.revision + 1
          status := { u.status with conditions := applyCondOps u.status.conditions act.statusOps }
          hasStatus := true
        }) s.units
        some { s with
          units := units'
          lastActor := some .placement
          lastRequest := some act.toRequest
        }
      | _ => none

/-! ### Store Well-Formedness, Frame Relations, and Convergence Ranks -/

def unitsNoDup : List UnitItem → Prop
  | [] => True
  | u :: rest => (findUnit rest u.name = none) ∧ unitsNoDup rest

def nodesNoDup : List NodeCandidate → Prop
  | [] => True
  | n :: rest => (∀ m, m ∈ rest → m.name ≠ n.name) ∧ nodesNoDup rest

def StoreWellFormed (cfg : ClusterConfig) (s : ClusterState) : Prop :=
  s.tenant = cfg.tenant ∧
  s.workload.name = cfg.workloadName ∧
  s.workload.revision ≥ 1 ∧
  unitsNoDup s.units ∧
  (∀ u, u ∈ s.units →
    u.revision ≥ 1 ∧
    u.spec.owner = [qualifiedWorkload, cfg.workloadName] ∧
    isSubdomain u.name = true)

/-- State-level invariant ensuring audited requests are always within their controller's scope. -/
def ReqsInScopeInv (cfg : ClusterConfig) (s : ClusterState) : Prop :=
  (s.lastActor = some .workload →
    ∃ req, s.lastRequest = some req ∧
      inScope (workloadControllerScope [cfg.tenant]) req = true) ∧
  (s.lastActor = some .placement →
    ∃ req, s.lastRequest = some req ∧
      inScope (unitPlacementControllerScope [cfg.tenant]) req = true)

def desiredUnitSpecOf (d : DesiredWorkload) : UnitSpec :=
  { owner := [qualifiedWorkload, d.name], template := d.spec.template, refs := d.spec.refs, placement := none }

def desiredUnitNames (d : DesiredWorkload) : List String :=
  (List.range d.spec.replicas).map (unitName d.name)

def unitMatchesDesired (d : DesiredWorkload) (units : List UnitItem) (uName : String) : Bool :=
  match findUnit units uName with
  | none => false
  | some u =>
    u.spec.owner == [qualifiedWorkload, d.name] &&
    unitOwnedSpecMatches (desiredUnitSpecOf d) u.spec

def badDesiredCount (d : DesiredWorkload) (units : List UnitItem) : Nat :=
  ((List.range d.spec.replicas).filter (fun i => !unitMatchesDesired d units (unitName d.name i))).length

def isSurplusUnit (d : DesiredWorkload) (u : UnitItem) : Bool :=
  u.spec.owner == [qualifiedWorkload, d.name] &&
  !(desiredUnitNames d).any (fun n => n == u.name)

def surplusCount (d : DesiredWorkload) (units : List UnitItem) : Nat :=
  (units.filter (isSurplusUnit d)).length

def workloadStatusSettled (s : ClusterState) : Bool :=
  let owned := collectOwnedUnits s.workload.name s.units
  let uActs := wlUnitActs s.tenant s.workload owned
  let dActs := wlDeleteActs s.tenant s.workload owned
  (wlStatusActs s.tenant s.workload owned (!uActs.isEmpty || !dActs.isEmpty)).isEmpty

def wlStatusBad (s : ClusterState) : Nat :=
  if workloadStatusSettled s then 0 else 1

/-- Weighted convergence rank for the workload controller (`0 ↔ workloadMatched`). -/
def workloadRank (d : DesiredWorkload) (s : ClusterState) : Nat :=
  2 * (badDesiredCount d s.units + surplusCount d s.units) + wlStatusBad s

/-- State predicate: workload child units and status match desired workload `d`. -/
def workloadMatched (cfg : ClusterConfig) (d : DesiredWorkload) (s : ClusterState) : Prop :=
  StoreWellFormed cfg s ∧
  s.workload.name = d.name ∧
  s.workload.generation = d.generation ∧
  s.workload.spec = d.spec ∧
  workloadRank d s = 0

def unitPlacementSpecBad (nodes : List NodeCandidate) (u : UnitItem) : Bool :=
  match u.spec.placement with
  | none => (selectPlacementNode nodes).isSome
  | some p => shouldEvictPlacement p.node nodes

def unitPlacementStatusBad (nodes : List NodeCandidate) (u : UnitItem) : Bool :=
  let plan := plPlan "" u nodes
  !(plStatusOps u plan.2.1 plan.2.2).isEmpty

/-- Weighted convergence rank for the unit-placement controller (`0 ↔ placementMatched`). -/
def placementRank (nodes : List NodeCandidate) (units : List UnitItem) : Nat :=
  2 * (units.filter (unitPlacementSpecBad nodes)).length +
  (units.filter (unitPlacementStatusBad nodes)).length

/-- State predicate: every unit is properly placed/evicted and its Scheduled/Evicted status settled. -/
def placementMatched (nodes : List NodeCandidate) (s : ClusterState) : Prop :=
  s.nodes = nodes ∧ placementRank nodes s.units = 0

/-- Workload desired-state stability assumption. -/
def workloadDesiredStable (cfg : ClusterConfig) (d : DesiredWorkload) (s : ClusterState) : Prop :=
  StoreWellFormed cfg s ∧
  s.workload.name = d.name ∧
  s.workload.generation = d.generation ∧
  s.workload.spec = d.spec ∧
  d.name = cfg.workloadName ∧
  (∀ i, i ∈ List.range d.spec.replicas → isSubdomain (unitName d.name i) = true)

/-- Node liveness stability assumption (`/sys/nodes/*` stable with unique node names). -/
def nodesStable (ns : List NodeCandidate) (s : ClusterState) : Prop :=
  s.nodes = ns ∧ nodesNoDup ns

/-! ### Disjoint-Subtree Frame Relations (Rely-Guarantee Bridge) -/

/-- Two unit snapshots agree on all workload-owned fields (allowing placement, status conditions,
and shared `ModRev` to change). -/
def unitWorkloadSame (u1 u2 : UnitItem) : Prop :=
  u1.name = u2.name ∧
  u1.spec.owner = u2.spec.owner ∧
  u1.spec.template = u2.spec.template ∧
  u1.spec.refs = u2.spec.refs ∧
  u1.status.phase = u2.status.phase

inductive UnitsWorkloadSame : List UnitItem → List UnitItem → Prop where
  | nil : UnitsWorkloadSame [] []
  | cons {u1 u2 : UnitItem} {us1 us2 : List UnitItem} :
      unitWorkloadSame u1 u2 → UnitsWorkloadSame us1 us2 →
      UnitsWorkloadSame (u1 :: us1) (u2 :: us2)

/-- Two unit snapshots agree on all placement-owned fields (allowing template, owner, refs,
phase, and shared `ModRev` to change). -/
def unitPlacementSame (u1 u2 : UnitItem) : Prop :=
  u1.name = u2.name ∧
  u1.spec.placement = u2.spec.placement ∧
  assocLast "Scheduled" u1.status.conditions = assocLast "Scheduled" u2.status.conditions ∧
  assocLast "Evicted" u1.status.conditions = assocLast "Evicted" u2.status.conditions

inductive UnitsPlacementSame : List UnitItem → List UnitItem → Prop where
  | nil : UnitsPlacementSame [] []
  | cons {u1 u2 : UnitItem} {us1 us2 : List UnitItem} :
      unitPlacementSame u1 u2 → UnitsPlacementSame us1 us2 →
      UnitsPlacementSame (u1 :: us1) (u2 :: us2)

def workloadPreserved (s s' : ClusterState) : Prop :=
  s'.workload = s.workload ∧
  s'.nodes = s.nodes ∧
  UnitsWorkloadSame s.units s'.units

def placementPreserved (s s' : ClusterState) : Prop :=
  s'.nodes = s.nodes ∧
  UnitsPlacementSame s.units s'.units

/-! ### Layer 2 Step Relations -/

def stutterStep (s s' : ClusterState) : Prop :=
  s' = s

/-- Fault injection and pre-quiescence external changes (disabled once `faultsStopped = true`). -/
inductive faultStep (cfg : ClusterConfig) : ClusterState → ClusterState → Prop where
  | crashWl (s : ClusterState) (h : s.faultsStopped = false) :
      faultStep cfg s { s with wlCrashed := true, lastActor := some .external, lastRequest := none }
  | crashPl (s : ClusterState) (h : s.faultsStopped = false) :
      faultStep cfg s { s with plCrashed := true, lastActor := some .external, lastRequest := none }
  | dropReq (s : ClusterState) (r : InFlightReq) (pre suf : List InFlightReq)
      (h : s.faultsStopped = false) (hEq : s.inFlight = pre ++ r :: suf) :
      faultStep cfg s { s with inFlight := pre ++ suf, lastActor := some .external, lastRequest := none }
  | dupReq (s : ClusterState) (r : InFlightReq) (h : s.faultsStopped = false) (hMem : r ∈ s.inFlight) :
      faultStep cfg s { s with inFlight := r :: s.inFlight, lastActor := some .external, lastRequest := none }
  | reorderReq (s : ClusterState) (a b : InFlightReq) (pre suf : List InFlightReq)
      (h : s.faultsStopped = false) (hEq : s.inFlight = pre ++ a :: b :: suf) :
      faultStep cfg s { s with inFlight := pre ++ b :: a :: suf, lastActor := some .external, lastRequest := none }
  | mutateDesired (s : ClusterState) (spec' : WorkloadSpec) (nodes' : List NodeCandidate)
      (h : s.faultsStopped = false) (hnd : nodesNoDup nodes') :
      faultStep cfg s { s with
        workload := { s.workload with
          generation := s.workload.generation + 1
          revision := s.workload.revision + 1
          spec := spec'
        }
        nodes := nodes'
        lastActor := some .external
        lastRequest := none
      }
  | stopFaults (s : ClusterState) (h : s.faultsStopped = false) :
      faultStep cfg s { s with faultsStopped := true, lastActor := some .external, lastRequest := none }

/-- Delivers one queued in-flight request with strict CAS check; on CAS mismatch invokes
`decideRetry .casConflict` (`= .retryCAS`) and increments the controller's RoC counter. -/
def deliverReqStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  ∃ r rest, s.inFlight = r :: rest ∧
    let sPop := { s with inFlight := rest }
    match r.actor with
    | .workload =>
      if inScope (workloadControllerScope [cfg.tenant]) r.action.toRequest then
        match applyWorkloadAction sPop r.action with
        | some sApp => s' = sApp
        | none =>
          decideRetry .casConflict = .retryCAS ∧
          s' = { sPop with wlRocRetries := s.wlRocRetries + 1, lastActor := none, lastRequest := none }
      else
        decideRetry .outOfScope = .failClosed ∧
        s' = { sPop with lastActor := none, lastRequest := none }
    | .placement =>
      if inScope (unitPlacementControllerScope [cfg.tenant]) r.action.toRequest then
        match applyPlacementAction sPop r.action with
        | some sApp => s' = sApp
        | none =>
          decideRetry .casConflict = .retryCAS ∧
          s' = { sPop with plRocRetries := s.plRocRetries + 1, lastActor := none, lastRequest := none }
      else
        decideRetry .outOfScope = .failClosed ∧
        s' = { sPop with lastActor := none, lastRequest := none }
    | .external =>
      s' = { sPop with lastActor := none, lastRequest := none }

def wlWatchSyncStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.wlCrashed = false ∧ s.wlCache ≠ storeWlSnap s ∧
  s' = { s with wlCache := storeWlSnap s, lastActor := none, lastRequest := none }

def plWatchSyncStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.plCrashed = false ∧ (s.plCacheUnits ≠ s.units ∨ s.plCacheNodes ≠ s.nodes) ∧
  s' = { s with plCacheUnits := s.units, plCacheNodes := s.nodes, lastActor := none, lastRequest := none }

def wlRestartStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.faultsStopped = true ∧ s.wlCrashed = true ∧
  s' = { s with wlCrashed := false, lastActor := none, lastRequest := none }

def plRestartStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.faultsStopped = true ∧ s.plCrashed = true ∧
  s' = { s with plCrashed := false, lastActor := none, lastRequest := none }

/-- Pre-quiescence asynchronous enqueue from the potentially stale workload watch cache. -/
def wlEnqueueStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.faultsStopped = false ∧ s.wlCrashed = false ∧
  ∃ act rest,
    reconcileWorkload s.wlCache = .ok (act :: rest) ∧
    inScope (workloadControllerScope [cfg.tenant]) act.toRequest = true ∧
    s' = { s with
      inFlight := s.inFlight ++ [{ actor := .workload, action := act }]
      lastActor := some .workload
      lastRequest := some act.toRequest
    }

/-- Pre-quiescence asynchronous enqueue from the potentially stale placement watch cache. -/
def plEnqueueStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.faultsStopped = false ∧ s.plCrashed = false ∧
  ∃ u act rest,
    u ∈ s.plCacheUnits ∧
    reconcilePlacement { tenant := s.tenant, unit := u, nodes := s.plCacheNodes } = .ok (act :: rest) ∧
    inScope (unitPlacementControllerScope [cfg.tenant]) act.toRequest = true ∧
    s' = { s with
      inFlight := s.inFlight ++ [{ actor := .placement, action := act }]
      lastActor := some .placement
      lastRequest := some act.toRequest
    }

/-- Models an observable transient CAS conflict retry (calling Layer 1 `decideRetry .casConflict`). -/
def wlCASConflictStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.wlCrashed = false ∧
  decideRetry .casConflict = .retryCAS ∧
  s' = { s with wlRocRetries := s.wlRocRetries + 1, lastActor := none, lastRequest := none }

def plCASConflictStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.plCrashed = false ∧
  decideRetry .casConflict = .retryCAS ∧
  s' = { s with plRocRetries := s.plRocRetries + 1, lastActor := none, lastRequest := none }

/-- Picks the first unit in `units` for which Layer 1 `reconcilePlacement` emits a non-empty action list. -/
def firstPlacementAction (tenant : String) (nodes : List NodeCandidate) : List UnitItem → Option Action
  | [] => none
  | u :: rest =>
    match reconcilePlacement { tenant := tenant, unit := u, nodes := nodes } with
    | .ok (act :: _) => some act
    | _ => firstPlacementAction tenant nodes rest

/-- Atomic check-then-update RoC commit step for the workload controller: re-reads the current
store snapshot, runs Layer 1 `reconcileWorkload`, verifies `inScope`, and commits the first action. -/
def wlRoCStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.faultsStopped = true ∧
  s.inFlight = [] ∧
  s.wlCrashed = false ∧
  ∃ act rest,
    reconcileWorkload (storeWlSnap s) = .ok (act :: rest) ∧
    inScope (workloadControllerScope [cfg.tenant]) act.toRequest = true ∧
    applyWorkloadAction s act = some s'

/-- Atomic check-then-update RoC commit step for the unit-placement controller: re-reads the current
store snapshot, runs Layer 1 `reconcilePlacement`, verifies `inScope`, and commits the first action. -/
def plRoCStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.faultsStopped = true ∧
  s.inFlight = [] ∧
  s.plCrashed = false ∧
  ∃ act,
    firstPlacementAction s.tenant s.nodes s.units = some act ∧
    inScope (unitPlacementControllerScope [cfg.tenant]) act.toRequest = true ∧
    applyPlacementAction s act = some s'

def commonStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  stutterStep s s' ∨ faultStep cfg s s' ∨ deliverReqStep cfg s s'

def wlOwnStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  wlWatchSyncStep cfg s s' ∨ wlRestartStep cfg s s' ∨
  wlEnqueueStep cfg s s' ∨ wlCASConflictStep cfg s s' ∨ wlRoCStep cfg s s'

def plOwnStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  plWatchSyncStep cfg s s' ∨ plRestartStep cfg s s' ∨
  plEnqueueStep cfg s s' ∨ plCASConflictStep cfg s s' ∨ plRoCStep cfg s s'

/-- Composed two-layer asynchronous transition relation. -/
def Next (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  commonStep cfg s s' ∨ wlOwnStep cfg s s' ∨ plOwnStep cfg s s'

/-- Open-environment peer step for standalone workload controller verification. -/
def wlPeerEnvStep (s s' : ClusterState) : Prop :=
  (s'.lastActor = some .placement ∨
    (s'.workload = s.workload ∧ s'.units = s.units ∧ s'.nodes = s.nodes)) ∧
  s'.tenant = s.tenant ∧
  (s.faultsStopped = true →
    s'.faultsStopped = true ∧
    s'.inFlight = s.inFlight ∧
    s'.wlCrashed = s.wlCrashed)

/-- Open-environment peer step for standalone unit-placement controller verification. -/
def plPeerEnvStep (s s' : ClusterState) : Prop :=
  (s'.lastActor = some .workload ∨
    (s'.workload = s.workload ∧ s'.units = s.units ∧ s'.nodes = s.nodes)) ∧
  s'.tenant = s.tenant ∧
  (s.faultsStopped = true →
    s'.faultsStopped = true ∧
    s'.inFlight = s.inFlight ∧
    s'.plCrashed = s.plCrashed)

def OpenWorkloadNext (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  commonStep cfg s s' ∨ wlOwnStep cfg s s' ∨ wlPeerEnvStep s s'

def OpenPlacementNext (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  commonStep cfg s s' ∨ plOwnStep cfg s s' ∨ plPeerEnvStep s s'

/-! ### Request-Centric Guarantees, Relies, and Temporal Specifications -/

/-- Step-level workload guarantee: every workload request is `inScope` and when workload is
settled (at fixed point with `inFlight = []` and `faultsStopped = true`), workload steps
preserve every unit's placement-owned fields. -/
def workloadGuaranteeStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  (s'.lastActor = some .workload →
    ∃ req, s'.lastRequest = some req ∧
      inScope (workloadControllerScope [cfg.tenant]) req = true) ∧
  (s.faultsStopped = true → s.inFlight = [] → s'.lastActor = some .workload →
    (∀ d, workloadMatched cfg d s → placementPreserved s s'))

/-- Step-level placement guarantee: every placement request is `inScope` and every placement
step preserves all workload-owned fields (even while bumping shared `ModRev`). -/
def placementGuaranteeStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  (s'.lastActor = some .placement →
    ∃ req, s'.lastRequest = some req ∧
      inScope (unitPlacementControllerScope [cfg.tenant]) req = true) ∧
  (s'.lastActor = some .placement → workloadPreserved s s')

/-- Workload rely: placement peer steps after fault quiescence and in-flight drain preserve
all workload-owned fields (discharged by `placementGuaranteeStep`). -/
def workloadRelyStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.faultsStopped = true → s.inFlight = [] → s'.lastActor = some .placement →
    workloadPreserved s s'

/-- Placement rely: workload peer steps after fault quiescence, in-flight drain, and workload
settlement preserve all placement-owned fields (discharged by `workloadGuaranteeStep`). -/
def placementRelyStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.faultsStopped = true → s.inFlight = [] → s'.lastActor = some .workload →
    (∀ d, workloadMatched cfg d s → placementPreserved s s')

def WorkloadGuarantee (cfg : ClusterConfig) : TempPred ClusterState :=
  liftAction (workloadGuaranteeStep cfg)

def PlacementGuarantee (cfg : ClusterConfig) : TempPred ClusterState :=
  liftAction (placementGuaranteeStep cfg)

def WorkloadRely (cfg : ClusterConfig) : TempPred ClusterState :=
  liftAction (workloadRelyStep cfg)

def PlacementRely (cfg : ClusterConfig) : TempPred ClusterState :=
  liftAction (placementRelyStep cfg)

def defaultTemplate : ContainerTemplate := {
  image := "registry.local/app:v1"
  command := []
  args := []
  env := []
  mounts := []
  workingDir := ""
  restart := defaultRestart
  stopGraceMs := some defaultStopGraceMs
  backoffBaseMs := some defaultBackoffBaseMs
  backoffMaxMs := some defaultBackoffMaxMs
  backoffResetMs := some defaultBackoffResetMs
}

def settledEmptyWorkloadStatus (gen : Nat) : WorkloadStatus := {
  observedGeneration := gen
  desiredUnits := 0
  currentUnits := 0
  readyUnits := 0
  conditions := [
    ("Ready", { state := "true", reason := "Available" }),
    ("Progressing", { state := "false", reason := "Settled" })
  ]
}

/-- Concrete realizable initial state at a settled zero-replica fixed point. -/
def initState (cfg : ClusterConfig) : ClusterState :=
  let wl : WorkloadItem := {
    name := cfg.workloadName
    generation := 1
    revision := 1
    spec := { replicas := 0, template := defaultTemplate, refs := [] }
    status := settledEmptyWorkloadStatus 1
    hasStatus := true
  }
  let initNodes : List NodeCandidate := [
    { name := "node-a", state := .ready, evictable := false }
  ]
  {
    tenant := cfg.tenant
    workload := wl
    units := []
    nodes := initNodes
    wlCache := { tenant := cfg.tenant, workload := wl, units := [] }
    plCacheUnits := []
    plCacheNodes := initNodes
    inFlight := []
    wlCrashed := false
    plCrashed := false
    wlRocRetries := 0
    plRocRetries := 0
    faultsStopped := true
    lastActor := none
    lastRequest := none
  }

def Init (cfg : ClusterConfig) (s : ClusterState) : Prop :=
  StoreWellFormed cfg s ∧
  nodesNoDup s.nodes ∧
  s.lastActor = none ∧
  s.lastRequest = none

/-- Standalone open temporal specification for the workload controller. -/
def OpenWorkloadSpec (cfg : ClusterConfig) (tr : Trace ClusterState) : Prop :=
  Init cfg (tr 0) ∧
  always (liftAction (OpenWorkloadNext cfg)) tr ∧
  eventually (always (liftState (fun s => s.faultsStopped = true))) tr ∧
  weakFairness (deliverReqStep cfg) tr ∧
  weakFairness (wlRestartStep cfg) tr ∧
  weakFairness (wlWatchSyncStep cfg) tr ∧
  weakFairness (wlRoCStep cfg) tr

/-- Standalone open temporal specification for the unit-placement controller. -/
def OpenPlacementSpec (cfg : ClusterConfig) (tr : Trace ClusterState) : Prop :=
  Init cfg (tr 0) ∧
  always (liftAction (OpenPlacementNext cfg)) tr ∧
  eventually (always (liftState (fun s => s.faultsStopped = true))) tr ∧
  weakFairness (deliverReqStep cfg) tr ∧
  weakFairness (plRestartStep cfg) tr ∧
  weakFairness (plWatchSyncStep cfg) tr ∧
  weakFairness (plRoCStep cfg) tr

/-- Full composed temporal specification for the two-layer controller cluster. -/
def Spec (cfg : ClusterConfig) (tr : Trace ClusterState) : Prop :=
  Init cfg (tr 0) ∧
  always (liftAction (Next cfg)) tr ∧
  eventually (always (liftState (fun s => s.faultsStopped = true))) tr ∧
  weakFairness (deliverReqStep cfg) tr ∧
  weakFairness (wlRestartStep cfg) tr ∧
  weakFairness (plRestartStep cfg) tr ∧
  weakFairness (wlWatchSyncStep cfg) tr ∧
  weakFairness (plWatchSyncStep cfg) tr ∧
  weakFairness (wlRoCStep cfg) tr ∧
  weakFairness (plRoCStep cfg) tr

/-- Open CORE contract for the workload controller over `Temporal.CoreSpec`. -/
def workloadCoreSpec (cfg : ClusterConfig) (d : DesiredWorkload) : CoreSpec ClusterState := {
  spec := liftAction (OpenWorkloadNext cfg)
  rely := WorkloadRely cfg
  guarantee := WorkloadGuarantee cfg
  goal := leadsTo (always (liftState (workloadDesiredStable cfg d)))
            (always (liftState (workloadMatched cfg d)))
}

/-- Open CORE contract for the unit-placement controller over `Temporal.CoreSpec`. -/
def placementCoreSpec (cfg : ClusterConfig) (d : DesiredWorkload) (ns : List NodeCandidate) :
    CoreSpec ClusterState := {
  spec := liftAction (OpenPlacementNext cfg)
  rely := PlacementRely cfg
  guarantee := PlacementGuarantee cfg
  goal := leadsTo (always (fun t =>
              liftState (workloadMatched cfg d) t ∧
              liftState (nodesStable ns) t))
            (always (liftState (placementMatched ns)))
}

end Nayutar.Esr
