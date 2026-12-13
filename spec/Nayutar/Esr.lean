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
def sysNodeHealth : String := "/sys/node-health/"

def defaultRuntimeClass : String := "runc"
def defaultRestart : String := "onFailure"
def defaultStopGraceMs : Nat := 10000
def defaultBackoffBaseMs : Nat := 1000
def defaultBackoffMaxMs : Nat := 300000
def defaultBackoffResetMs : Nat := 60000
def defaultMountType : String := "bind"

def maxContainers : Nat := 32
def maxWorkloadNameLen : Nat := 59
def maxWorkloadReplicas : Nat := 1000
def maxPathDepth : Nat := 1000
def maxImmediateRetries : Nat := 5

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

def isControlChar (c : Char) : Bool :=
  decide (c.toNat < 32) || c.toNat == 127

/-- Matches `Nayutar.Ownership.validSeg` and Go `ownership.ValidSeg`. -/
def validSeg (s : String) : Bool :=
  match s.toList with
  | [] => false
  | c :: cs => c != '$' && !(c :: cs).any isControlChar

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
  | applyExact
  deriving Repr, DecidableEq

def Verb.isRead : Verb → Bool
  | .get | .list | .watch => true
  | _ => false

def Verb.isWrite : Verb → Bool
  | .apply | .prune | .applyExact | .delete | .updateStatus | .patchStatus => true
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
  | applyExact
  | deleteOrphan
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
  testPaths    : List (List String) := []
  refProof     : Option RefProof
  identityHash : String
  deriving Repr, DecidableEq

structure ControllerScope where
  name            : String
  tenants         : List String
  readOnlySys     : List String
  primaryKinds    : List GroupKind
  refSourceKinds  : List GroupKind
  writes          : List WritePerm
  ownershipScopes : List (GroupKind × List ScopeRule)
  statusPrefixes  : List (GroupKind × List (List String))
  deriving Repr, DecidableEq

private def pathIsStrictSuffix : List String → List String → Bool
  | [], _ :: _ => true
  | [], [] => false
  | _ :: _, [] => false
  | x :: xs, y :: ys => x == y && pathIsStrictSuffix xs ys

/-- Returns `true` iff `a` is a non-empty proper prefix of `b`,
    matching `ownership.Path.IsProperAncestorOf`. -/
def pathIsProperPrefix : List String → List String → Bool
  | [], _ => false
  | _ :: _, [] => false
  | x :: xs, y :: ys => x == y && pathIsStrictSuffix xs ys

/-- Returns `true` iff `p` equals `pfx` or lies strictly beneath `pfx`. -/
def pathMatchesPrefix (pfx p : List String) : Bool :=
  pfx == p || pathIsProperPrefix pfx p

/-- Returns `true` iff `p` is a non-empty valid path within `maxPathDepth`,
    matching `ownership.ValidatePath`. -/
def validPath (p : List String) : Bool :=
  !p.isEmpty && decide (p.length ≤ maxPathDepth + 1) && p.all validSeg

/-- Returns `true` iff `r` satisfies `ownership.Rule.Validate`. -/
def validScopeRule (r : ScopeRule) : Bool :=
  match r.matchKind with
  | .root => r.prefixPath.isEmpty
  | .exact | .subtree => validPath r.prefixPath

/-- Returns `true` iff `p` is a valid EntranceSpec path (`spec/*` or `meta/labels/<k>`)
    with valid path segments and nesting depth at most `maxPathDepth`. -/
def isEntranceSpecPath : List String → Bool
  | "spec" :: seg :: rest =>
    decide (rest.length + 2 ≤ maxPathDepth + 1) && (seg :: rest).all validSeg
  | ["meta", "labels", k] => validSeg k
  | _ => false

/-- Returns `true` iff `seg` is a valid segment for `patchStatus` paths. -/
def validTestSeg (seg : String) : Bool :=
  validSeg seg && seg != "." && seg != ".." && !seg.toList.any (fun c => c == '/')

/-- Returns `true` iff `p` is a valid read-only `OpTest` path under `meta`, `spec`, or `status`,
    matching `controller.isValidTestPath`. -/
def isValidTestPath : List String → Bool
  | root :: seg :: rest =>
    (root == "meta" || root == "spec" || root == "status") &&
    decide (rest.length + 2 ≤ maxPathDepth + 1) &&
    (seg :: rest).all validTestSeg
  | _ => false

/-- Returns `true` iff `p` is a valid `patchStatus` mutation path (`status/*`),
    matching `controller.isValidStatusMutationPath`. -/
def isValidStatusMutationPath : List String → Bool
  | "status" :: seg :: rest => isValidTestPath ("status" :: seg :: rest)
  | _ => false

def ruleAllowsPath (r : ScopeRule) (p : List String) (needDelete : Bool) : Bool :=
  if !validScopeRule r || !isEntranceSpecPath p then false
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
  if !req.testPaths.isEmpty && req.verb != .patchStatus then
    false
  else if req.sysResource != "" then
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
            isGroup pf.source.group &&
            isLabel pf.source.kind &&
            isSubdomain pf.source.name &&
            scope.refSourceKinds.any (fun k => k == srcGK) &&
            scope.primaryKinds.any (fun k => k == srcGK) &&
            pf.sourceRefsTarget
    else
      if !isSubdomain req.object.name then false
      else
        let entranceOK := match req.verb with
          | .apply | .prune | .applyExact | .delete => req.entrance == .spec
          | .updateStatus | .patchStatus => req.entrance == .status
          | _ => false
        let perm : WritePerm := {
          group := gk.group
          kind := gk.kind
          entrance := req.entrance
          verb := req.verb
        }
        if !entranceOK || !scope.writes.any (fun w => w == perm) then false
        else if req.entrance == .spec &&
            (req.verb == .apply || req.verb == .prune || req.verb == .applyExact) then
          match lookupOwnershipRules scope.ownershipScopes gk with
          | none => false
          | some rules =>
            let rulesValid := rules.all validScopeRule
            let needDeleteRule := req.verb == .prune || req.verb == .applyExact
            let needDeletePerPath := req.verb == .prune
            let deleteOK := !needDeleteRule || rules.any (fun r => r.allowDelete)
            let nonEmptyOK := (req.verb != .apply && req.verb != .applyExact) || !req.leafPaths.isEmpty
            rulesValid && deleteOK && nonEmptyOK &&
              req.leafPaths.all (fun p => scopeAllowsPath rules p needDeletePerPath)
        else if req.entrance == .status then
          let patchOK :=
            if req.verb == .patchStatus then
              !req.statusPaths.isEmpty &&
              req.statusPaths.all isValidStatusMutationPath &&
              (req.testPaths.isEmpty || scope.primaryKinds.any (fun k => k == gk)) &&
              req.testPaths.all isValidTestPath
            else true
          let pfxs := lookupStatusPrefixes scope.statusPrefixes gk
          let pfxOK :=
            if pfxs.isEmpty then true
            else !req.statusPaths.isEmpty && req.statusPaths.all (fun sp => matchesAnyPrefix sp pfxs)
          patchOK && pfxOK
        else
          true

def rulesOverlap (a b : ScopeRule) : Bool :=
  if !validScopeRule a || !validScopeRule b then false
  else if a.matchKind == .root || b.matchKind == .root then true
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
    refSourceKinds := [wlGK]
    writes := [
      { group := groupWork, kind := kindWorkload, entrance := .status, verb := .updateStatus },
      { group := groupWork, kind := kindWorkload, entrance := .status, verb := .patchStatus },
      { group := groupWork, kind := kindUnit, entrance := .spec, verb := .apply },
      { group := groupWork, kind := kindUnit, entrance := .spec, verb := .applyExact },
      { group := groupWork, kind := kindUnit, entrance := .spec, verb := .delete }
    ]
    ownershipScopes := [
      (uGK, [
        { matchKind := .exact, prefixPath := ["spec", "owner"], allowDelete := true },
        { matchKind := .subtree, prefixPath := ["spec", "containers"], allowDelete := true },
        { matchKind := .exact, prefixPath := ["spec", "runtimeClass"], allowDelete := true },
        { matchKind := .exact, prefixPath := ["spec", "restart"], allowDelete := true },
        { matchKind := .exact, prefixPath := ["spec", "stopGraceMs"], allowDelete := true },
        { matchKind := .exact, prefixPath := ["spec", "backoffBaseMs"], allowDelete := true },
        { matchKind := .exact, prefixPath := ["spec", "backoffMaxMs"], allowDelete := true },
        { matchKind := .exact, prefixPath := ["spec", "backoffResetMs"], allowDelete := true },
        { matchKind := .subtree, prefixPath := ["spec", "devices"], allowDelete := true },
        { matchKind := .subtree, prefixPath := ["spec", "deviceTopology"], allowDelete := true },
        { matchKind := .subtree, prefixPath := ["spec", "refs"], allowDelete := true },
        { matchKind := .exact, prefixPath := ["spec", "ownerUid"], allowDelete := true }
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
    readOnlySys := [sysNodes, sysNodeHealth]
    primaryKinds := [uGK]
    refSourceKinds := []
    writes := [
      { group := groupWork, kind := kindUnit, entrance := .spec, verb := .apply },
      { group := groupWork, kind := kindUnit, entrance := .spec, verb := .prune },
      { group := groupWork, kind := kindUnit, entrance := .spec, verb := .applyExact },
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

/-- Canonical scope of the node-agent status writer on `nodeName`,
    matching `controller.NodeUnitStatusScope`. -/
def nodeUnitStatusScope (nodeName : String) (tenants : List String) : ControllerScope :=
  let uGK : GroupKind := { group := groupWork, kind := kindUnit }
  {
    name := "node:" ++ nodeName
    tenants := tenants
    readOnlySys := []
    primaryKinds := [uGK]
    refSourceKinds := []
    writes := [
      { group := groupWork, kind := kindUnit, entrance := .status, verb := .patchStatus }
    ]
    ownershipScopes := []
    statusPrefixes := [
      (uGK, [
        ["status", "observedGeneration"],
        ["status", "phase"],
        ["status", "assignedNode"],
        ["status", "restartCount"],
        ["status", "lastExitCode"],
        ["status", "containers"],
        ["status", "condition", "Ready"]
      ])
    ]
  }

/-! ### Workload and Placement Reconciler Data Types -/

structure Condition where
  state  : String
  reason : String
  deriving Repr, DecidableEq

structure DeviceAllocation where
  forNode    : String
  forRequest : List (List String × String) := []
  ids        : List String := []
  deriving Repr, DecidableEq

structure Placement where
  node        : String
  epoch       : Nat
  devices     : List (String × DeviceAllocation) := []
  forTopology : List (List String × String) := []
  deriving Repr, DecidableEq

structure Mount where
  source      : String
  destination : String
  mountType   : String
  options     : List String
  deriving Repr, DecidableEq

structure ContainerSpec where
  order      : Int
  image      : String
  command    : List String
  args       : List String
  env        : List (String × String)
  mounts     : List (String × Mount)
  workingDir : String
  deriving Repr, DecidableEq

structure UnitTemplate where
  containers     : List (String × ContainerSpec)
  runtimeClass   : String
  restart        : String
  stopGraceMs    : Option Nat
  backoffBaseMs  : Option Nat
  backoffMaxMs   : Option Nat
  backoffResetMs : Option Nat
  devices        : List (List String × String) := []
  deviceTopology : List (List String × String) := []
  deriving Repr, DecidableEq

structure WorkloadSpec where
  replicas : Nat
  template : UnitTemplate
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
  owner          : List String
  ownerUid       : String := ""
  containers     : List (String × ContainerSpec)
  runtimeClass   : String
  restart        : String
  stopGraceMs    : Option Nat
  backoffBaseMs  : Option Nat
  backoffMaxMs   : Option Nat
  backoffResetMs : Option Nat
  devices        : List (List String × String) := []
  deviceTopology : List (List String × String) := []
  refs           : List (String × (String × String))
  placement      : Option Placement
  deriving Repr, DecidableEq

def UnitSpec.unitTemplate (us : UnitSpec) : UnitTemplate := {
  containers := us.containers
  runtimeClass := us.runtimeClass
  restart := us.restart
  stopGraceMs := us.stopGraceMs
  backoffBaseMs := us.backoffBaseMs
  backoffMaxMs := us.backoffMaxMs
  backoffResetMs := us.backoffResetMs
  devices := us.devices
  deviceTopology := us.deviceTopology
}

def unitSpecFromTemplate (owner : List String) (t : UnitTemplate)
    (refs : List (String × (String × String))) (placement : Option Placement) : UnitSpec := {
  owner := owner
  containers := t.containers
  runtimeClass := t.runtimeClass
  restart := t.restart
  stopGraceMs := t.stopGraceMs
  backoffBaseMs := t.backoffBaseMs
  backoffMaxMs := t.backoffMaxMs
  backoffResetMs := t.backoffResetMs
  devices := t.devices
  deviceTopology := t.deviceTopology
  refs := refs
  placement := placement
}

structure UnitStatus where
  phase      : UnitPhase
  conditions : List (String × Condition)
  deriving Repr, DecidableEq

structure WorkloadItem where
  name       : String
  uid        : String := ""
  generation : Nat
  revision   : Nat
  spec       : WorkloadSpec
  status     : WorkloadStatus
  hasStatus  : Bool
  deriving Repr, DecidableEq

structure UnitItem where
  name       : String
  uid        : String := ""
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
  cordoned  : Bool
  deriving Repr, DecidableEq

structure WorkloadSnapshot where
  tenant       : String
  workloadName : String
  workload     : Option WorkloadItem
  units        : List UnitItem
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
  expectedUid    : String := ""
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
      statusPaths := [], testPaths := [], refProof := none, identityHash := ""
    }
  | .prune => {
      tenant := a.tenant, sysResource := "", object := a.object,
      entrance := .spec, verb := .prune, leafPaths := a.specLeafPaths,
      statusPaths := [], testPaths := [], refProof := none, identityHash := ""
    }
  | .applyExact => {
      tenant := a.tenant, sysResource := "", object := a.object,
      entrance := .spec, verb := .applyExact, leafPaths := a.specLeafPaths,
      statusPaths := [], testPaths := [], refProof := none, identityHash := ""
    }
  | .delete | .deleteOrphan => {
      tenant := a.tenant, sysResource := "", object := a.object,
      entrance := .spec, verb := .delete, leafPaths := [],
      statusPaths := [], testPaths := [], refProof := none, identityHash := ""
    }
  | .updateStatus =>
    let statusPaths : List (List String) :=
      match a.workloadStatus with
      | none => []
      | some st =>
        let obsGenPath : List (List String) :=
          if st.observedGeneration > 0 then [["status", "observedGeneration"]] else []
        obsGenPath ++ [
          ["status", "desiredUnits"],
          ["status", "currentUnits"],
          ["status", "readyUnits"],
          ["status", "condition", "Ready", "state"],
          ["status", "condition", "Ready", "reason"],
          ["status", "condition", "Progressing", "state"],
          ["status", "condition", "Progressing", "reason"]
        ]
    {
      tenant := a.tenant, sysResource := "", object := a.object,
      entrance := .status, verb := .updateStatus, leafPaths := [],
      statusPaths := statusPaths, testPaths := [],
      refProof := none, identityHash := ""
    }
  | .patchStatus => {
      tenant := a.tenant, sysResource := "", object := a.object,
      entrance := .status, verb := .patchStatus, leafPaths := [],
      statusPaths := a.statusOps.map (fun (c, _) => ["status", "condition", c]),
      testPaths := [], refProof := none, identityHash := ""
    }

/-! ### Map, Template, and Node Helpers -/

def assocLast {α : Type} (key : String) : List (String × α) → Option α
  | [] => none
  | (k, v) :: rest =>
    match assocLast key rest with
    | some v' => some v'
    | none => if k == key then some v else none

def hasAssocKey {α : Type} (k : String) : List (String × α) → Bool
  | [] => false
  | (k', _) :: rest => k' == k || hasAssocKey k rest

/-- Last-wins deduplication matching Go map conversion in `toWorkTemplate`/`toWorkRefs`
    and `assocLast`. -/
def dedupLast {α : Type} : List (String × α) → List (String × α)
  | [] => []
  | (k, v) :: rest =>
    let tail := dedupLast rest
    if hasAssocKey k tail then tail else (k, v) :: tail

def assocLastPath (path : List String) : List (List String × String) → Option String
  | [] => none
  | (p, v) :: rest =>
    match assocLastPath path rest with
    | some v' => some v'
    | none => if p == path then some v else none

def hasAssocPath (path : List String) : List (List String × String) → Bool
  | [] => false
  | (p, _) :: rest => p == path || hasAssocPath path rest

def dedupLastPath : List (List String × String) → List (List String × String)
  | [] => []
  | (p, v) :: rest =>
    let tail := dedupLastPath rest
    if hasAssocPath p tail then tail else (p, v) :: tail

def validOpaqueLeafPaths (leaves : List (List String × String)) : Bool :=
  (dedupLastPath leaves).all fun (p, _) =>
    !p.isEmpty && decide (p.length + 2 ≤ maxPathDepth + 1) && p.all validSeg

def validPlacementLeafPaths : Option Placement → Bool
  | none => true
  | some p =>
    (dedupLast p.devices).all (fun (k, alloc) =>
      validSeg k &&
      (dedupLastPath alloc.forRequest).all (fun (path, _) =>
        !path.isEmpty && decide (path.length + 5 ≤ maxPathDepth + 1) && path.all validSeg)) &&
    (dedupLastPath p.forTopology).all (fun (path, _) =>
      !path.isEmpty && decide (path.length + 3 ≤ maxPathDepth + 1) && path.all validSeg)

def validRuntimeClass (r : String) : Bool :=
  r == "" || isLabel r

def validRestart (r : String) : Bool :=
  r == "" || r == "never" || r == "onFailure" || r == "always"

def hasDupInt : List Int → Bool
  | [] => false
  | x :: xs => xs.any (fun y => y == x) || hasDupInt xs

def validContainerSpec (c : ContainerSpec) : Bool :=
  c.image != "" &&
  (dedupLast c.mounts).all (fun (_, m) => m.source != "" && m.destination != "")

/-- Matches `work.EncodeUnitTemplate` and `controller.validUnitTemplate` after last-wins
    map deduplication of `containers` and `mounts`. -/
def validUnitTemplate (t : UnitTemplate) : Bool :=
  let cs := dedupLast t.containers
  validRuntimeClass t.runtimeClass &&
  validRestart t.restart &&
  decide (1 ≤ cs.length ∧ cs.length ≤ maxContainers) &&
  cs.all (fun (name, c) => isLabel name && validContainerSpec c) &&
  !hasDupInt (cs.map (fun (_, c) => c.order))

def validContainerMapKeys (c : ContainerSpec) : Bool :=
  (dedupLast c.env).all (fun (k, _) => validSeg k) &&
  (dedupLast c.mounts).all (fun (k, _) => validSeg k)

def validSpecMapKeys (t : UnitTemplate) (refs : List (String × (String × String))) : Bool :=
  (dedupLast t.containers).all (fun (name, c) => validSeg name && validContainerMapKeys c) &&
  (dedupLast refs).all (fun (k, _) => validSeg k) &&
  validOpaqueLeafPaths t.devices &&
  validOpaqueLeafPaths t.deviceTopology

def effRuntimeClass (s : String) : String :=
  if s == "" then defaultRuntimeClass else s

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

def containerSpecEquivalent (a b : ContainerSpec) : Bool :=
  a.order == b.order &&
  a.image == b.image &&
  a.workingDir == b.workingDir &&
  a.command == b.command &&
  a.args == b.args &&
  stringMapEqual a.env b.env &&
  mountMapEqual a.mounts b.mounts

def containerMapEquivalent (a b : List (String × ContainerSpec)) : Bool :=
  let eqAt (k : String) : Bool :=
    match assocLast k a, assocLast k b with
    | some ac, some bc => containerSpecEquivalent ac bc
    | none, none => true
    | _, _ => false
  a.all (fun (k, _) => eqAt k) && b.all (fun (k, _) => eqAt k)

def opaqueLeafMapEqual (a b : List (List String × String)) : Bool :=
  a.all (fun (p, _) => assocLastPath p a == assocLastPath p b) &&
  b.all (fun (p, _) => assocLastPath p a == assocLastPath p b)

def hasDeviceRequestKey (k : String) (devices : List (List String × String)) : Bool :=
  (dedupLastPath devices).any fun (p, _) =>
    match p with
    | k' :: _ => k' == k
    | [] => false

def deviceRequestLeaves (k : String) (devices : List (List String × String)) :
    List (List String × String) :=
  (dedupLastPath devices).filterMap fun (p, v) =>
    match p with
    | k' :: seg :: rest => if k' == k then some (seg :: rest, v) else none
    | _ => none

def deviceRequestIsRecord (k : String) (devices : List (List String × String)) : Bool :=
  let dedup := dedupLastPath devices
  !(dedup.any fun (p, _) => p == [k]) && !(deviceRequestLeaves k devices).isEmpty

def deviceAllocMatchesRequest (cur : Placement) (devices : List (List String × String))
    (k : String) : Bool :=
  if !deviceRequestIsRecord k devices then false
  else match assocLast k cur.devices with
    | none => false
    | some alloc =>
      alloc.forNode == cur.node &&
      !(dedupLastPath alloc.forRequest).isEmpty &&
      opaqueLeafMapEqual alloc.forRequest (deviceRequestLeaves k devices)

def deviceAllocationCurrent (us : UnitSpec) (cur : Placement) : Bool :=
  opaqueLeafMapEqual cur.forTopology us.deviceTopology &&
  (dedupLastPath us.devices).all fun (p, _) =>
    match p with
    | k :: _ => deviceAllocMatchesRequest cur us.devices k
    | [] => true

def hasOrphanDeviceAlloc (us : UnitSpec) (cur : Placement) : Bool :=
  (dedupLast cur.devices).any fun (k, _) => !hasDeviceRequestKey k us.devices

def keptDeviceAllocs (us : UnitSpec) (cur : Placement) : List (String × DeviceAllocation) :=
  (dedupLast cur.devices).filter fun (k, _) => hasDeviceRequestKey k us.devices

def hasStalePlacementTopology (us : UnitSpec) (cur : Placement) : Bool :=
  us.deviceTopology.isEmpty && !cur.forTopology.isEmpty

def placementDeviceLeafPaths (k : String) (alloc : DeviceAllocation) : List (List String) :=
  [["spec", "placement", "devices", k, "forNode"]] ++
  (dedupLastPath alloc.forRequest).map (fun (p, _) => "spec" :: "placement" :: "devices" :: k :: "forRequest" :: p) ++
  [["spec", "placement", "devices", k, "ids"]]

def placementLeafPaths (p : Placement) : List (List String) :=
  [["spec", "placement", "node"], ["spec", "placement", "epoch"]] ++
  (dedupLast p.devices).flatMap (fun (k, alloc) => placementDeviceLeafPaths k alloc) ++
  (dedupLastPath p.forTopology).map (fun (path, _) => "spec" :: "placement" :: "forTopology" :: path)

def templateEquivalent (a b : UnitTemplate) : Bool :=
  containerMapEquivalent a.containers b.containers &&
  effRuntimeClass a.runtimeClass == effRuntimeClass b.runtimeClass &&
  effRestart a.restart == effRestart b.restart &&
  effNat a.stopGraceMs defaultStopGraceMs == effNat b.stopGraceMs defaultStopGraceMs &&
  effNat a.backoffBaseMs defaultBackoffBaseMs == effNat b.backoffBaseMs defaultBackoffBaseMs &&
  effNat a.backoffMaxMs defaultBackoffMaxMs == effNat b.backoffMaxMs defaultBackoffMaxMs &&
  effNat a.backoffResetMs defaultBackoffResetMs == effNat b.backoffResetMs defaultBackoffResetMs &&
  opaqueLeafMapEqual a.devices b.devices &&
  opaqueLeafMapEqual a.deviceTopology b.deviceTopology

def unitOwnedSpecMatches (desired current : UnitSpec) : Bool :=
  desired.owner == current.owner &&
  desired.ownerUid == current.ownerUid &&
  refMapEqual desired.refs current.refs &&
  templateEquivalent desired.unitTemplate current.unitTemplate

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
  c.state == .ready && !c.evictable && !c.cordoned && isLabel c.name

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

def desiredMountLeafPaths (cName k : String) (m : Mount) : List (List String) :=
  let base : List (List String) := [
    ["spec", "containers", cName, "mounts", k, "source"],
    ["spec", "containers", cName, "mounts", k, "destination"]
  ]
  let typePath : List (List String) :=
    if m.mountType != "" then [["spec", "containers", cName, "mounts", k, "type"]] else []
  let optPath : List (List String) :=
    if !m.options.isEmpty then [["spec", "containers", cName, "mounts", k, "options"]] else []
  base ++ typePath ++ optPath

def desiredContainerLeafPaths (cName : String) (c : ContainerSpec) : List (List String) :=
  let orderPaths : List (List String) := [["spec", "containers", cName, "order"]]
  let imagePaths : List (List String) := [["spec", "containers", cName, "image"]]
  let cmdPaths : List (List String) :=
    if c.command.isEmpty then [] else [["spec", "containers", cName, "command"]]
  let argsPaths : List (List String) :=
    if c.args.isEmpty then [] else [["spec", "containers", cName, "args"]]
  let envPaths : List (List String) :=
    (dedupLast c.env).map (fun (k, _) => ["spec", "containers", cName, "env", k])
  let mountPaths : List (List String) :=
    (dedupLast c.mounts).flatMap (fun (k, m) => desiredMountLeafPaths cName k m)
  let wdPaths : List (List String) :=
    if c.workingDir == "" then [] else [["spec", "containers", cName, "workingDir"]]
  orderPaths ++ imagePaths ++ cmdPaths ++ argsPaths ++ envPaths ++ mountPaths ++ wdPaths

/-- Leaf paths projected from `work.EncodeUnitSpec(us)` for workload-owned fields. -/
def desiredUnitLeafPaths (us : UnitSpec) : List (List String) :=
  let ownerPaths : List (List String) :=
    if us.owner.isEmpty then [] else [["spec", "owner"]]
  let ownerUidPaths : List (List String) :=
    if us.ownerUid == "" then [] else [["spec", "ownerUid"]]
  let containerPaths : List (List String) :=
    (dedupLast us.containers).flatMap (fun (name, c) => desiredContainerLeafPaths name c)
  let runtimeClassPaths : List (List String) :=
    if us.runtimeClass == "" then [] else [["spec", "runtimeClass"]]
  let restartPaths : List (List String) :=
    if us.restart == "" then [] else [["spec", "restart"]]
  let stopGracePaths : List (List String) :=
    if us.stopGraceMs.isSome then [["spec", "stopGraceMs"]] else []
  let backoffBasePaths : List (List String) :=
    if us.backoffBaseMs.isSome then [["spec", "backoffBaseMs"]] else []
  let backoffMaxPaths : List (List String) :=
    if us.backoffMaxMs.isSome then [["spec", "backoffMaxMs"]] else []
  let backoffResetPaths : List (List String) :=
    if us.backoffResetMs.isSome then [["spec", "backoffResetMs"]] else []
  let devicePaths : List (List String) :=
    (dedupLastPath us.devices).map (fun (p, _) => "spec" :: "devices" :: p)
  let deviceTopologyPaths : List (List String) :=
    (dedupLastPath us.deviceTopology).map (fun (p, _) => "spec" :: "deviceTopology" :: p)
  let refPaths : List (List String) :=
    (dedupLast us.refs).map (fun (k, _) => ["spec", "refs", k])
  ownerPaths ++ ownerUidPaths ++ containerPaths ++ runtimeClassPaths ++ restartPaths ++ stopGracePaths ++
    backoffBasePaths ++ backoffMaxPaths ++ backoffResetPaths ++
    devicePaths ++ deviceTopologyPaths ++ refPaths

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

def wlDesiredUnitSpec (wl : WorkloadItem) : UnitSpec :=
  { unitSpecFromTemplate [qualifiedWorkload, wl.name] wl.spec.template wl.spec.refs none with
    ownerUid := wl.uid }

def wlUnitAction (tenant : String) (wlName : String) (desiredSpec : UnitSpec)
    (leafPaths : List (List String)) (owned staleOwned : List UnitItem) (i : Nat) : Option Action :=
  let uName := unitName wlName i
  let uObj : ObjRef := { group := groupWork, kind := kindUnit, name := uName }
  if (findUnit staleOwned uName).isSome then
    none
  else match findUnit owned uName with
    | none =>
      some {
        kind := .apply, tenant := tenant, object := uObj, expectedRev := 0, expectedUid := "",
        specLeafPaths := leafPaths, unitSpec := some desiredSpec, placement := none,
        workloadStatus := none, statusOps := []
      }
    | some existing =>
      if !unitOwnedSpecMatches desiredSpec existing.spec then
        some {
          kind := .applyExact, tenant := tenant, object := uObj, expectedRev := existing.revision,
          expectedUid := "", specLeafPaths := leafPaths, unitSpec := some desiredSpec, placement := none,
          workloadStatus := none, statusOps := []
        }
      else none

def wlUnitActs (tenant : String) (wl : WorkloadItem) (owned staleOwned : List UnitItem) : List Action :=
  let desiredSpec : UnitSpec := wlDesiredUnitSpec wl
  let leafPaths := desiredUnitLeafPaths desiredSpec
  (List.range wl.spec.replicas).filterMap (wlUnitAction tenant wl.name desiredSpec leafPaths owned staleOwned)

def wlDeleteActs (tenant : String) (wl : WorkloadItem) (owned : List UnitItem) : List Action :=
  let desiredNames := (List.range wl.spec.replicas).map (unitName wl.name)
  owned.filterMap fun u =>
    if desiredNames.any (fun n => n == u.name) then none
    else some {
      kind := .delete, tenant := tenant,
      object := { group := groupWork, kind := kindUnit, name := u.name },
      expectedRev := u.revision, expectedUid := u.uid, specLeafPaths := [], unitSpec := none,
      placement := none, workloadStatus := none, statusOps := []
    }

def wlOrphanDeleteActs (tenant : String) (orphans : List UnitItem) : List Action :=
  orphans.map fun u => {
    kind := .deleteOrphan, tenant := tenant,
    object := { group := groupWork, kind := kindUnit, name := u.name },
    expectedRev := u.revision, expectedUid := u.uid, specLeafPaths := [], unitSpec := none,
    placement := none, workloadStatus := none, statusOps := []
  }

def wlReadyCount (wl : WorkloadItem) (owned : List UnitItem) : Nat :=
  let desiredSpec : UnitSpec := wlDesiredUnitSpec wl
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
      expectedRev := wl.revision, expectedUid := "", specLeafPaths := [], unitSpec := none,
      placement := none, workloadStatus := some desiredStatus, statusOps := []
    }]
  else []

/-- Pure workload reconciler, matching `controller.ReconcileWorkload` 1-to-1. -/
def reconcileWorkload (snap : WorkloadSnapshot) : Except String (List Action) :=
  if !isLabel snap.tenant then
    .error s!"invalid tenant {snap.tenant}"
  else if !isSubdomain snap.workloadName then
    .error s!"invalid workload name {snap.workloadName}"
  else
    let allOwned := collectOwnedUnits snap.workloadName snap.units
    match snap.workload with
    | none =>
      .ok (wlOrphanDeleteActs snap.tenant allOwned)
    | some wl =>
      if wl.name != snap.workloadName then
        .error s!"workload name mismatch: {wl.name} != {snap.workloadName}"
      else if wl.uid == "" then
        .error s!"workload missing uid: {wl.name}"
      else if !validUnitTemplate wl.spec.template then
        .error "encode desired unit spec: invalid template"
      else
        let owned := allOwned.filter (fun u => u.spec.ownerUid == wl.uid)
        let staleOwned := allOwned.filter (fun u => u.spec.ownerUid != wl.uid)
        let uActs := wlUnitActs snap.tenant wl owned staleOwned
        let dActs := wlDeleteActs snap.tenant wl owned
        let oActs := wlOrphanDeleteActs snap.tenant staleOwned
        let sActs := wlStatusActs snap.tenant wl owned (!uActs.isEmpty || !dActs.isEmpty || !oActs.isEmpty)
        .ok (uActs ++ dActs ++ oActs ++ sActs)

def plPlan (tenant : String) (u : UnitItem) (nodes : List NodeCandidate) :
    List Action × Condition × Option Condition :=
  let uObj : ObjRef := { group := groupWork, kind := kindUnit, name := u.name }
  let hasDevices := !u.spec.devices.isEmpty
  match u.spec.placement with
  | none =>
    if hasDevices then
      ([], { state := "false", reason := "DeviceSchedulingUnsupported" }, none)
    else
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
      if hasDevices then
        let act : Action := {
          kind := .prune, tenant := tenant, object := uObj, expectedRev := u.revision,
          specLeafPaths := [], unitSpec := none, placement := none,
          workloadStatus := none, statusOps := []
        }
        ([act], { state := "false", reason := "DeviceSchedulingUnsupported" }, some { state := "true", reason := "NodeEvicted" })
      else if !cur.devices.isEmpty then
        let act : Action := {
          kind := .prune, tenant := tenant, object := uObj, expectedRev := u.revision,
          specLeafPaths := [], unitSpec := none, placement := none,
          workloadStatus := none, statusOps := []
        }
        ([act], { state := "false", reason := "Unschedulable" }, some { state := "true", reason := "NodeEvicted" })
      else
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
      let current := deviceAllocationCurrent u.spec cur
      let hasOrphans := hasOrphanDeviceAlloc u.spec cur
      let hasStaleTopo := hasStalePlacementTopology u.spec cur
      if hasDevices && !current then
        let act : Action := {
          kind := .prune, tenant := tenant, object := uObj, expectedRev := u.revision,
          specLeafPaths := [], unitSpec := none, placement := none,
          workloadStatus := none, statusOps := []
        }
        ([act], { state := "false", reason := "DeviceSchedulingUnsupported" }, none)
      else if hasOrphans || hasStaleTopo then
        let cleaned : Placement := {
          node := cur.node
          epoch := cur.epoch
          devices := keptDeviceAllocs u.spec cur
          forTopology := if u.spec.deviceTopology.isEmpty then [] else cur.forTopology
        }
        let act : Action := {
          kind := .prune, tenant := tenant, object := uObj, expectedRev := u.revision,
          specLeafPaths := placementLeafPaths cleaned, unitSpec := none, placement := some cleaned,
          workloadStatus := none, statusOps := []
        }
        ([act], { state := "true", reason := "Placed" }, some { state := "false", reason := "Healthy" })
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
`scopesDisjoint`, and `decideRetry` inside a multi-step asynchronous transition
relation with store-wide monotonic revisions, per-kind snapshot watch caches,
non-atomic read/write/re-read execution, real cross-controller CAS contention,
crash/restart, bounded immediate retries, open-environment budget, and weak
fairness only.
-/

inductive Actor where
  | workload
  | placement
  | external
  deriving Repr, DecidableEq

structure DesiredWorkload where
  name       : String
  uid        : String := ""
  generation : Nat
  spec       : WorkloadSpec
  deriving Repr, DecidableEq

structure ClusterConfig where
  tenant       : String
  workloadName : String
  validTenant  : isLabel tenant = true
  validName    : isSubdomain workloadName = true
  validNameLen : workloadName.toList.length ≤ maxWorkloadNameLen

structure StoreSnap where
  workload : Option WorkloadItem
  units    : List UnitItem
  nodes    : List NodeCandidate
  deriving Repr, DecidableEq

inductive CacheSlot where
  | wlWl
  | wlUnits
  | plUnits
  | plNodes
  deriving Repr, DecidableEq

/-- Local execution state of the workload controller (mirrors `ExecuteWorkloadReconcile`). -/
inductive WlPC where
  | idle
  | readingUnits (wl : Option WorkloadItem)
  | verifyingParent (units : List UnitItem)
  | exec (wl : Option WorkloadItem) (act : Action) (rest : List Action)
         (retries : Nat) (needReread : Bool)
  deriving Repr, DecidableEq

/-- Local execution state of the unit-placement controller (mirrors `ExecutePlacementReconcile`). -/
inductive PlPC where
  | idle
  | readingNodes (unit : UnitItem)
  | exec (baseUnit : UnitItem) (nodes : List NodeCandidate)
         (act : Action) (rest : List Action)
         (retries : Nat) (needReread : Bool)
  deriving Repr, DecidableEq

structure ClusterState where
  tenant          : String
  workloadName    : String
  rev             : Nat
  workload        : Option WorkloadItem
  units           : List UnitItem
  nodes           : List NodeCandidate
  history         : List (Nat × StoreSnap)
  wlCacheWlRev    : Nat
  wlCacheUnitsRev : Nat
  plCacheUnitsRev : Nat
  plCacheNodesRev : Nat
  wlPc            : WlPC
  plPc            : PlPC
  wlCrashed       : Bool
  plCrashed       : Bool
  wlRocRetries    : Nat
  plRocRetries    : Nat
  faultsStopped   : Bool
  envBudget       : Nat
  lastActor       : Option Actor
  lastRequest     : Option Request
  deriving Repr, DecidableEq

def storeWlSnap (s : ClusterState) : WorkloadSnapshot :=
  { tenant := s.tenant, workloadName := s.workloadName, workload := s.workload, units := s.units }

def currentStoreSnap (s : ClusterState) : StoreSnap :=
  { workload := s.workload, units := s.units, nodes := s.nodes }

/-- Step-function snapshot lookup matching `Store.find?`: returns the latest recorded
    `StoreSnap` with revision `k ≤ r`, falling back to `fallback`. -/
def lookupSnap (fallback : StoreSnap) (r : Nat) : List (Nat × StoreSnap) → StoreSnap
  | [] => fallback
  | (k, snap) :: rest =>
    if k ≤ r then lookupSnap snap r rest
    else fallback

def baseRev (s : ClusterState) : Nat :=
  match s.history with
  | (r0, _) :: _ => r0
  | [] => s.rev

def snapAt (s : ClusterState) (r : Nat) : StoreSnap :=
  lookupSnap (currentStoreSnap s) r s.history

def wlCacheWl (s : ClusterState) : Option WorkloadItem :=
  (snapAt s s.wlCacheWlRev).workload

def wlCacheUnits (s : ClusterState) : List UnitItem :=
  (snapAt s s.wlCacheUnitsRev).units

def plCacheUnits (s : ClusterState) : List UnitItem :=
  (snapAt s s.plCacheUnitsRev).units

def plCacheNodes (s : ClusterState) : List NodeCandidate :=
  (snapAt s s.plCacheNodesRev).nodes

def wlCacheSnap (s : ClusterState) : WorkloadSnapshot :=
  { tenant := s.tenant, workloadName := s.workloadName, workload := wlCacheWl s, units := wlCacheUnits s }

def cacheRevOf (s : ClusterState) : CacheSlot → Nat
  | .wlWl => s.wlCacheWlRev
  | .wlUnits => s.wlCacheUnitsRev
  | .plUnits => s.plCacheUnitsRev
  | .plNodes => s.plCacheNodesRev

def setCacheRev (s : ClusterState) (slot : CacheSlot) (r' : Nat)
    (actor : Option Actor) (req : Option Request) : ClusterState :=
  match slot with
  | .wlWl => { s with wlCacheWlRev := r', lastActor := actor, lastRequest := req }
  | .wlUnits => { s with wlCacheUnitsRev := r', lastActor := actor, lastRequest := req }
  | .plUnits => { s with plCacheUnitsRev := r', lastActor := actor, lastRequest := req }
  | .plNodes => { s with plCacheNodesRev := r', lastActor := actor, lastRequest := req }

/-- Commits one store-mutating transition: advances `rev` by 1 and appends `(rev + 1, snap')`
    to `history`, preserving all non-store fields (`envBudget`, caches, PCs, flags). -/
def commitStore (s : ClusterState) (wl' : Option WorkloadItem) (units' : List UnitItem)
    (nodes' : List NodeCandidate) (actor : Option Actor) (req : Option Request) : ClusterState :=
  let newRev := s.rev + 1
  let snap' : StoreSnap := { workload := wl', units := units', nodes := nodes' }
  { s with
    rev := newRev
    workload := wl'
    units := units'
    nodes := nodes'
    history := s.history ++ [(newRev, snap')]
    lastActor := actor
    lastRequest := req
  }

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

/-- `Objects.ApplyExact` (`ownership.ModeApplyExact`) semantics on workload-owned fields
    in the closed two-layer model: replaces all parent-owned fields with the desired spec
    in a single step while preserving sibling-owned `placement`. -/
def applyExactUnitOwnedSpec (cur ds : UnitSpec) : UnitSpec :=
  { ds with placement := cur.placement }

/-- Applies one workload controller action to the linearizable store with strict store-wide
    monotonic `rev` CAS (`apply` create-only for absent units, `applyExact` for existing units,
    `delete`/`deleteOrphan` with strict `expectedRev >= 1` and `expectedUid` pinning).
    Returns `none` on CAS revision conflict, UID mismatch, missing target, or unsupported action kind. -/
def applyWorkloadAction (s : ClusterState) (act : Action) : Option ClusterState :=
  match act.kind with
  | .apply =>
    match act.unitSpec with
    | none => none
    | some ds =>
      if act.expectedRev == 0 then
        match findUnit s.units act.object.name with
        | some _ => none
        | none =>
          let newRev := s.rev + 1
          let newUnit : UnitItem := {
            name := act.object.name
            uid := s!"unit-{newRev}"
            generation := 1
            revision := newRev
            spec := { ds with placement := none }
            status := { phase := .pending, conditions := [] }
            hasStatus := false
          }
          some (commitStore s s.workload (s.units ++ [newUnit]) s.nodes
            (some .workload) (some act.toRequest))
      else none
  | .applyExact =>
    match act.unitSpec with
    | none => none
    | some ds =>
      if act.expectedRev == 0 then none
      else
        match findUnit s.units act.object.name with
        | none => none
        | some cur =>
          if cur.revision != act.expectedRev then none
          else
            let newRev := s.rev + 1
            let units' := updateUnitByName act.object.name (fun u => {
              u with
              generation := u.generation + 1
              revision := newRev
              spec := applyExactUnitOwnedSpec u.spec ds
            }) s.units
            some (commitStore s s.workload units' s.nodes
              (some .workload) (some act.toRequest))
  | .prune => none
  | .delete | .deleteOrphan =>
    if act.expectedRev == 0 || act.expectedUid == "" then none
    else
      match findUnit s.units act.object.name with
      | none => none
      | some cur =>
        if cur.revision != act.expectedRev || cur.uid != act.expectedUid then none
        else
          some (commitStore s s.workload (removeUnitByName act.object.name s.units) s.nodes
            (some .workload) (some act.toRequest))
  | .updateStatus =>
    match s.workload, act.workloadStatus with
    | some wl, some st =>
      if wl.revision != act.expectedRev then none
      else
        let wl' : WorkloadItem := {
          wl with
          revision := s.rev + 1
          status := st
          hasStatus := true
        }
        some (commitStore s (some wl') s.units s.nodes
          (some .workload) (some act.toRequest))
    | _, _ => none
  | .patchStatus => none

/-- Applies one unit-placement controller action to the linearizable store with strict
    store-wide monotonic `rev` CAS. Touches only `spec.placement` and `Scheduled`/`Evicted`
    conditions while advancing shared `rev`. -/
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
          let newRev := s.rev + 1
          let units' := updateUnitByName act.object.name (fun u => {
            u with
            revision := newRev
            spec := { u.spec with placement := some p }
          }) s.units
          some (commitStore s s.workload units' s.nodes
            (some .placement) (some act.toRequest))
      | .prune =>
        let newRev := s.rev + 1
        let units' := updateUnitByName act.object.name (fun u => {
          u with
          revision := newRev
          spec := { u.spec with placement := act.placement }
        }) s.units
        some (commitStore s s.workload units' s.nodes
          (some .placement) (some act.toRequest))
      | .patchStatus =>
        let newRev := s.rev + 1
        let units' := updateUnitByName act.object.name (fun u => {
          u with
          revision := newRev
          status := { u.status with conditions := applyCondOps u.status.conditions act.statusOps }
          hasStatus := true
        }) s.units
        some (commitStore s s.workload units' s.nodes
          (some .placement) (some act.toRequest))
      | _ => none

/-! ### Store Well-Formedness, Frame Relations, and Convergence Ranks -/

def unitsNoDup : List UnitItem → Prop
  | [] => True
  | u :: rest => (findUnit rest u.name = none) ∧ unitsNoDup rest

def nodesNoDup : List NodeCandidate → Prop
  | [] => True
  | n :: rest => (∀ m, m ∈ rest → m.name ≠ n.name) ∧ nodesNoDup rest

/-- Single workload-spec well-formedness predicate enforced uniformly in both
    `StoreSnapWellFormed` and `faultStep.mutateDesired`. -/
def validWorkloadSpec (sp : WorkloadSpec) : Prop :=
  sp.replicas ≤ maxWorkloadReplicas ∧
  validUnitTemplate sp.template = true ∧
  validSpecMapKeys sp.template sp.refs = true

def validUnitOwnedSpec (us : UnitSpec) : Prop :=
  validUnitTemplate us.unitTemplate = true ∧
  validSpecMapKeys us.unitTemplate us.refs = true

def StoreSnapWellFormed (cfg : ClusterConfig) (atRev : Nat) (snap : StoreSnap) : Prop :=
  (∀ wl, snap.workload = some wl →
    wl.name = cfg.workloadName ∧
    wl.uid ≠ "" ∧
    1 ≤ wl.revision ∧ wl.revision ≤ atRev ∧
    validWorkloadSpec wl.spec) ∧
  unitsNoDup snap.units ∧
  (∀ u, u ∈ snap.units →
    u.uid ≠ "" ∧
    1 ≤ u.revision ∧ u.revision ≤ atRev ∧
    u.spec.owner = [qualifiedWorkload, cfg.workloadName] ∧
    validUnitOwnedSpec u.spec ∧
    validPlacementLeafPaths u.spec.placement = true ∧
    isSubdomain u.name = true)

def StoreWellFormed (cfg : ClusterConfig) (s : ClusterState) : Prop :=
  s.tenant = cfg.tenant ∧
  s.workloadName = cfg.workloadName ∧
  StoreSnapWellFormed cfg s.rev (currentStoreSnap s)

/-- State-level invariant ensuring audited requests are always within their controller's scope. -/
def ReqsInScopeInv (cfg : ClusterConfig) (s : ClusterState) : Prop :=
  (s.lastActor = some .workload →
    ∃ req, s.lastRequest = some req ∧
      inScope (workloadControllerScope [cfg.tenant]) req = true) ∧
  (s.lastActor = some .placement →
    ∃ req, s.lastRequest = some req ∧
      inScope (unitPlacementControllerScope [cfg.tenant]) req = true)

def desiredUnitSpecOf (d : DesiredWorkload) : UnitSpec :=
  { unitSpecFromTemplate [qualifiedWorkload, d.name] d.spec.template d.spec.refs none with
    ownerUid := d.uid }

def desiredUnitNames (d : DesiredWorkload) : List String :=
  (List.range d.spec.replicas).map (unitName d.name)

def currentIncarnationUnits (d : DesiredWorkload) (units : List UnitItem) : List UnitItem :=
  units.filter (fun u => u.spec.owner == [qualifiedWorkload, d.name] && u.spec.ownerUid == d.uid)

def unitMatchesDesired (d : DesiredWorkload) (units : List UnitItem) (uName : String) : Bool :=
  match findUnit (currentIncarnationUnits d units) uName with
  | none => false
  | some u =>
    unitOwnedSpecMatches (desiredUnitSpecOf d) u.spec

def badDesiredCount (d : DesiredWorkload) (units : List UnitItem) : Nat :=
  ((List.range d.spec.replicas).filter (fun i => !unitMatchesDesired d units (unitName d.name i))).length

def natSum : List Nat → Nat
  | [] => 0
  | x :: xs => x + natSum xs

def desiredMountLeafCount (m : Mount) : Nat :=
  3 + (if m.options.isEmpty then 0 else 1)

def extraMountLeafCount (m : Mount) : Nat :=
  2 +
  (if effMountType m.mountType != defaultMountType then 1 else 0) +
  (if m.options.isEmpty then 0 else 1)

def mountLeafDiff (dm cm : Mount) : Nat :=
  (if dm.source != cm.source then 1 else 0) +
  (if dm.destination != cm.destination then 1 else 0) +
  (if effMountType dm.mountType != effMountType cm.mountType then 1 else 0) +
  (if dm.options != cm.options then 1 else 0)

def mountMapLeafDiff (desired current : List (String × Mount)) : Nat :=
  let desDiff := natSum ((dedupLast desired).map fun (k, dm) =>
    match assocLast k current with
    | none => desiredMountLeafCount dm
    | some cm => mountLeafDiff dm cm)
  let extraDiff := natSum ((dedupLast current).map fun (k, cm) =>
    match assocLast k desired with
    | none => extraMountLeafCount cm
    | some _ => 0)
  desDiff + extraDiff

def stringMapLeafDiff (desired current : List (String × String)) : Nat :=
  let desDiff := ((dedupLast desired).filter fun (k, dv) =>
    match assocLast k current with
    | none => true
    | some cv => cv != dv).length
  let extraDiff := ((dedupLast current).filter fun (k, _) =>
    (assocLast k desired).isNone).length
  desDiff + extraDiff

def refMapLeafDiff (desired current : List (String × (String × String))) : Nat :=
  let desDiff := ((dedupLast desired).filter fun (k, dv) =>
    match assocLast k current with
    | none => true
    | some cv => cv != dv).length
  let extraDiff := ((dedupLast current).filter fun (k, _) =>
    (assocLast k desired).isNone).length
  desDiff + extraDiff

def opaqueRecordLeafDiff (desired current : List (List String × String)) : Nat :=
  let desDiff := ((dedupLastPath desired).filter fun (p, dv) =>
    match assocLastPath p current with
    | none => true
    | some cv => cv != dv).length
  let extraDiff := ((dedupLastPath current).filter fun (p, _) =>
    (assocLastPath p desired).isNone).length
  desDiff + extraDiff

def desiredContainerLeafCount (c : ContainerSpec) : Nat :=
  2 +
  (if c.command.isEmpty then 0 else 1) +
  (if c.args.isEmpty then 0 else 1) +
  (dedupLast c.env).length +
  natSum ((dedupLast c.mounts).map fun (_, m) => desiredMountLeafCount m) +
  (if c.workingDir != "" then 1 else 0)

def extraContainerLeafCount (c : ContainerSpec) : Nat :=
  2 +
  (if c.command.isEmpty then 0 else 1) +
  (if c.args.isEmpty then 0 else 1) +
  (dedupLast c.env).length +
  natSum ((dedupLast c.mounts).map fun (_, m) => extraMountLeafCount m) +
  (if c.workingDir != "" then 1 else 0)

def containerLeafDiff (desired current : ContainerSpec) : Nat :=
  (if desired.order != current.order then 1 else 0) +
  (if desired.image != current.image then 1 else 0) +
  (if desired.command != current.command then 1 else 0) +
  (if desired.args != current.args then 1 else 0) +
  stringMapLeafDiff desired.env current.env +
  mountMapLeafDiff desired.mounts current.mounts +
  (if desired.workingDir != current.workingDir then 1 else 0)

def containerMapLeafDiff (desired current : List (String × ContainerSpec)) : Nat :=
  let desDiff := natSum ((dedupLast desired).map fun (name, dc) =>
    match assocLast name current with
    | none => desiredContainerLeafCount dc
    | some cc => containerLeafDiff dc cc)
  let extraDiff := natSum ((dedupLast current).map fun (name, cc) =>
    match assocLast name desired with
    | none => extraContainerLeafCount cc
    | some _ => 0)
  desDiff + extraDiff

/-- Leaf-granularity diff count over the 12 parent-owned unit spec subtrees,
    matching `controller.leafDiffCount`. -/
def leafDiffCount (desired current : UnitSpec) : Nat :=
  (if desired.owner != current.owner then 1 else 0) +
  (if desired.ownerUid != current.ownerUid then 1 else 0) +
  (if effRuntimeClass desired.runtimeClass != effRuntimeClass current.runtimeClass then 1 else 0) +
  (if effRestart desired.restart != effRestart current.restart then 1 else 0) +
  (if effNat desired.stopGraceMs defaultStopGraceMs != effNat current.stopGraceMs defaultStopGraceMs then 1 else 0) +
  (if effNat desired.backoffBaseMs defaultBackoffBaseMs != effNat current.backoffBaseMs defaultBackoffBaseMs then 1 else 0) +
  (if effNat desired.backoffMaxMs defaultBackoffMaxMs != effNat current.backoffMaxMs defaultBackoffMaxMs then 1 else 0) +
  (if effNat desired.backoffResetMs defaultBackoffResetMs != effNat current.backoffResetMs defaultBackoffResetMs then 1 else 0) +
  containerMapLeafDiff desired.containers current.containers +
  opaqueRecordLeafDiff desired.devices current.devices +
  opaqueRecordLeafDiff desired.deviceTopology current.deviceTopology +
  refMapLeafDiff desired.refs current.refs

def unitAbsentDesired (d : DesiredWorkload) (units : List UnitItem) (uName : String) : Bool :=
  (findUnit (currentIncarnationUnits d units) uName).isNone

def absentDesiredCount (d : DesiredWorkload) (units : List UnitItem) : Nat :=
  ((List.range d.spec.replicas).filter (fun i => unitAbsentDesired d units (unitName d.name i))).length

def desiredUnitLeafDiff (d : DesiredWorkload) (units : List UnitItem) (uName : String) : Nat :=
  match findUnit (currentIncarnationUnits d units) uName with
  | none => 0
  | some u => leafDiffCount (desiredUnitSpecOf d) u.spec

def desiredUnitsLeafDiffSum (d : DesiredWorkload) (units : List UnitItem) : Nat :=
  natSum ((List.range d.spec.replicas).map (fun i => desiredUnitLeafDiff d units (unitName d.name i)))

def isSurplusUnit (d : DesiredWorkload) (u : UnitItem) : Bool :=
  u.spec.owner == [qualifiedWorkload, d.name] &&
  u.spec.ownerUid == d.uid &&
  !(desiredUnitNames d).any (fun n => n == u.name)

def surplusCount (d : DesiredWorkload) (units : List UnitItem) : Nat :=
  (units.filter (isSurplusUnit d)).length

def isStaleOwnerUnit (d : DesiredWorkload) (u : UnitItem) : Bool :=
  u.spec.owner == [qualifiedWorkload, d.name] &&
  u.spec.ownerUid != d.uid

def staleOwnerCount (d : DesiredWorkload) (units : List UnitItem) : Nat :=
  (units.filter (isStaleOwnerUnit d)).length

def workloadStatusSettled (s : ClusterState) : Bool :=
  match s.workload with
  | none => true
  | some wl =>
    let allOwned := collectOwnedUnits wl.name s.units
    let owned := allOwned.filter (fun u => u.spec.ownerUid == wl.uid)
    let stale := allOwned.filter (fun u => u.spec.ownerUid != wl.uid)
    let uActs := wlUnitActs s.tenant wl owned stale
    let dActs := wlDeleteActs s.tenant wl owned
    (wlStatusActs s.tenant wl owned (!uActs.isEmpty || !dActs.isEmpty || !stale.isEmpty)).isEmpty

def wlStatusBad (s : ClusterState) : Nat :=
  if workloadStatusSettled s then 0 else 1

/-- Single canonical workload spec-only rank excluding `wlStatusBad`, matching
    `controller.WorkloadSpecRank`. Every state-changing `Apply` (create), `ApplyExact`
    (update/retire), `Delete`, or `DeleteOrphan` drops this rank by at least 2. -/
def workloadSpecRank (d : DesiredWorkload) (units : List UnitItem) : Nat :=
  let owned := collectOwnedUnits d.name units
  2 * (absentDesiredCount d owned + desiredUnitsLeafDiffSum d owned + surplusCount d owned + staleOwnerCount d owned)

/-- Spec-only rank for an absent (deleted) workload, matching `controller.AbsentWorkloadSpecRank`. -/
def absentWorkloadSpecRank (wlName : String) (units : List UnitItem) : Nat :=
  2 * (collectOwnedUnits wlName units).length

/-- Computable predicate reporting whether no orphan units referencing `wlName` remain,
    matching `controller.ProjectedAbsentWorkloadMatched`. -/
def projectedAbsentWorkloadMatched (wlName : String) (units : List UnitItem) : Bool :=
  absentWorkloadSpecRank wlName units == 0

/-- Weighted convergence rank for the workload controller (`0 ↔ workloadMatched`). -/
def workloadRank (d : DesiredWorkload) (s : ClusterState) : Nat :=
  workloadSpecRank d s.units + wlStatusBad s

/-- State predicate: workload child units and status match desired workload `d`. -/
def workloadMatched (cfg : ClusterConfig) (d : DesiredWorkload) (s : ClusterState) : Prop :=
  StoreWellFormed cfg s ∧
  ∃ wl, s.workload = some wl ∧
    wl.name = d.name ∧
    wl.uid = d.uid ∧
    wl.generation = d.generation ∧
    wl.spec = d.spec ∧
    workloadRank d s = 0

def unitPlacementSpecBad (nodes : List NodeCandidate) (u : UnitItem) : Bool :=
  match u.spec.placement with
  | none => if !u.spec.devices.isEmpty then false else (selectPlacementNode nodes).isSome
  | some p =>
    if shouldEvictPlacement p.node nodes then true
    else
      let hasDevices := !u.spec.devices.isEmpty
      let current := deviceAllocationCurrent u.spec p
      if hasDevices && !current then true
      else hasOrphanDeviceAlloc u.spec p || hasStalePlacementTopology u.spec p

def unitPlacementStatusBad (nodes : List NodeCandidate) (u : UnitItem) : Bool :=
  let plan := plPlan "" u nodes
  !(plStatusOps u plan.2.1 plan.2.2).isEmpty

/-- Placement spec-only rank excluding `unitPlacementStatusBad`. -/
def placementSpecRank (nodes : List NodeCandidate) (units : List UnitItem) : Nat :=
  2 * (units.filter (unitPlacementSpecBad nodes)).length

/-- Returns `true` iff `u` is placed on an evictable node with non-empty placement
    device allocations, matching `controller.unitPlacementEvictDevices`. -/
def unitPlacementEvictDevices (nodes : List NodeCandidate) (u : UnitItem) : Bool :=
  match u.spec.placement with
  | some p => shouldEvictPlacement p.node nodes && !p.devices.isEmpty
  | none => false

/-- Canonical placement spec convergence measure refined for two-step eviction of
    non-device units carrying stale `placement.devices`, matching
    `controller.PlacementSpecMeasure`. -/
def placementSpecMeasure (nodes : List NodeCandidate) (units : List UnitItem) : Nat :=
  placementSpecRank nodes units + (units.filter (unitPlacementEvictDevices nodes)).length

/-- Placement status-only rank. -/
def placementStatusRank (nodes : List NodeCandidate) (units : List UnitItem) : Nat :=
  (units.filter (unitPlacementStatusBad nodes)).length

/-- Weighted convergence rank for the unit-placement controller (`0 ↔ placementMatched`). -/
def placementRank (nodes : List NodeCandidate) (units : List UnitItem) : Nat :=
  placementSpecRank nodes units + placementStatusRank nodes units

/-- State predicate: every unit is properly placed/evicted and its Scheduled/Evicted status settled. -/
def placementMatched (nodes : List NodeCandidate) (s : ClusterState) : Prop :=
  s.nodes = nodes ∧ placementRank nodes s.units = 0

/-- Workload desired-state stability assumption. -/
def workloadDesiredStable (cfg : ClusterConfig) (d : DesiredWorkload) (s : ClusterState) : Prop :=
  StoreWellFormed cfg s ∧
  ∃ wl, s.workload = some wl ∧
    wl.name = d.name ∧
    wl.uid = d.uid ∧
    wl.generation = d.generation ∧
    wl.spec = d.spec ∧
    d.name = cfg.workloadName

/-- Workload absent-parent stability assumption: parent workload is deleted (`none`). -/
def workloadAbsentStable (cfg : ClusterConfig) (s : ClusterState) : Prop :=
  StoreWellFormed cfg s ∧
  s.workload = none

/-- State predicate: parent workload is absent and no orphan child units remain. -/
def workloadAbsentMatched (cfg : ClusterConfig) (s : ClusterState) : Prop :=
  StoreWellFormed cfg s ∧
  s.workload = none ∧
  absentWorkloadSpecRank cfg.workloadName s.units = 0

/-- Node liveness stability assumption (`/sys/nodes/*` stable with unique node names). -/
def nodesStable (ns : List NodeCandidate) (s : ClusterState) : Prop :=
  s.nodes = ns ∧ nodesNoDup ns

/-! ### Disjoint-Subtree Frame Relations (Rely-Guarantee Bridge) -/

/-- Two unit snapshots agree on all workload-owned fields (allowing placement, status conditions,
    and shared `rev` to change). -/
def unitWorkloadSame (u1 u2 : UnitItem) : Prop :=
  u1.name = u2.name ∧
  u1.uid = u2.uid ∧
  u1.spec.owner = u2.spec.owner ∧
  u1.spec.ownerUid = u2.spec.ownerUid ∧
  u1.spec.unitTemplate = u2.spec.unitTemplate ∧
  u1.spec.refs = u2.spec.refs ∧
  u1.status.phase = u2.status.phase

inductive UnitsWorkloadSame : List UnitItem → List UnitItem → Prop where
  | nil : UnitsWorkloadSame [] []
  | cons {u1 u2 : UnitItem} {us1 us2 : List UnitItem} :
      unitWorkloadSame u1 u2 → UnitsWorkloadSame us1 us2 →
      UnitsWorkloadSame (u1 :: us1) (u2 :: us2)

/-- Two unit snapshots agree on all placement-owned fields (allowing template, owner, refs,
    phase, and shared `rev` to change). -/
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

/-! ### Controller Re-Read and Action-Chaining Helpers -/

def wlNextExec (wl : Option WorkloadItem) : List Action → WlPC
  | [] => .idle
  | a :: rest => .exec wl a rest 0 false

/-- Recomputes the same-kind workload action against the live store target, keeping
    `wlOpt` from the pass's initial read for non-orphan ops while re-evaluating
    `reconcileWorkload` against live `s.workload` and `s.units` for `.deleteOrphan`
    (matching Go's `GetLinearizable` parent fence in `recomputeForUnit`). -/
def wlRecomputeAction (tenant wlName : String) (wlOpt : Option WorkloadItem) (act : Action) (s : ClusterState) :
    Option Action :=
  match act.kind with
  | .apply =>
    match wlOpt with
    | none => none
    | some wl =>
      let desiredSpec : UnitSpec := wlDesiredUnitSpec wl
      let leafPaths := desiredUnitLeafPaths desiredSpec
      match findUnit s.units act.object.name with
      | none =>
        some {
          kind := .apply, tenant := tenant, object := act.object, expectedRev := 0, expectedUid := "",
          specLeafPaths := leafPaths, unitSpec := some desiredSpec, placement := none,
          workloadStatus := none, statusOps := []
        }
      | some _ => none
  | .applyExact =>
    match wlOpt with
    | none => none
    | some wl =>
      let desiredSpec : UnitSpec := wlDesiredUnitSpec wl
      let leafPaths := desiredUnitLeafPaths desiredSpec
      match findUnit s.units act.object.name with
      | none => none
      | some cur =>
        if cur.spec.ownerUid != wl.uid then none
        else if unitOwnedSpecMatches desiredSpec cur.spec then none
        else some {
          kind := .applyExact, tenant := tenant, object := act.object, expectedRev := cur.revision,
          expectedUid := "", specLeafPaths := leafPaths, unitSpec := some desiredSpec, placement := none,
          workloadStatus := none, statusOps := []
        }
  | .prune => none
  | .delete =>
    match findUnit s.units act.object.name with
    | none => none
    | some cur =>
      if cur.uid != act.expectedUid then none
      else if cur.spec.owner == [qualifiedWorkload, wlName] then
        some { act with expectedRev := cur.revision }
      else none
  | .deleteOrphan =>
    match reconcileWorkload { tenant := tenant, workloadName := wlName, workload := s.workload, units := s.units } with
    | .error _ => none
    | .ok acts =>
      acts.find? (fun a => a.kind == .deleteOrphan && a.object == act.object && a.expectedUid == act.expectedUid)
  | .updateStatus =>
    match wlOpt, s.workload with
    | some wl, some liveWl =>
      if liveWl.uid != wl.uid || liveWl.generation != wl.generation then none
      else match act.workloadStatus with
        | none => none
        | some st =>
          if liveWl.hasStatus && workloadStatusMatches st liveWl.status then none
          else some { act with expectedRev := liveWl.revision }
    | _, _ => none
  | .patchStatus => none

def plFindActionOfKind (kind : ActionKind) : List Action → Option Action
  | [] => none
  | a :: rest => if a.kind == kind then some a else plFindActionOfKind kind rest

/-- Chains placement's remaining actions onto `baseUnit` (returned by prior write or freshly
    re-read from live store) by recomputing via `reconcilePlacement`. -/
def plRecomputeFrom (tenant : String) (baseUnit : UnitItem) (nodes : List NodeCandidate) :
    List Action → PlPC
  | [] => .idle
  | act :: rest =>
    match reconcilePlacement { tenant := tenant, unit := baseUnit, nodes := nodes } with
    | .error _ => .idle
    | .ok acts =>
      match plFindActionOfKind act.kind acts with
      | some act' => .exec baseUnit nodes act' rest 0 false
      | none => plRecomputeFrom tenant baseUnit nodes rest

/-! ### Layer 2 Step Relations -/

def stutterStep (s s' : ClusterState) : Prop :=
  s' = s

/-- Standalone subaction matching `faultStep.stopFaults` identically. -/
def stopFaultsStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.faultsStopped = false ∧
  s' = { s with faultsStopped := true, lastActor := some .external, lastRequest := none }

/-- Fault injection and pre-quiescence external changes (disabled once `faultsStopped = true`). -/
inductive faultStep (cfg : ClusterConfig) : ClusterState → ClusterState → Prop where
  | crashWl (s : ClusterState) (h : s.faultsStopped = false) :
      faultStep cfg s { s with wlCrashed := true, wlPc := .idle, lastActor := some .external, lastRequest := none }
  | crashPl (s : ClusterState) (h : s.faultsStopped = false) :
      faultStep cfg s { s with plCrashed := true, plPc := .idle, lastActor := some .external, lastRequest := none }
  | rewindCache (s : ClusterState) (slot : CacheSlot) (r' : Nat)
      (h : s.faultsStopped = false)
      (hLo : baseRev s ≤ r')
      (hHi : r' < cacheRevOf s slot) :
      faultStep cfg s (setCacheRev s slot r' (some .external) none)
  | mutateDesired (s : ClusterState) (wl : WorkloadItem) (spec' : WorkloadSpec) (nodes' : List NodeCandidate)
      (h : s.faultsStopped = false)
      (hWl : s.workload = some wl)
      (hnd : nodesNoDup nodes')
      (hSpec : validWorkloadSpec spec') :
      faultStep cfg s (commitStore s
        (some { wl with
          generation := wl.generation + 1
          revision := s.rev + 1
          spec := spec'
        })
        s.units nodes' (some .external) none)
  | deleteWorkload (s : ClusterState) (nodes' : List NodeCandidate)
      (h : s.faultsStopped = false)
      (hnd : nodesNoDup nodes') :
      faultStep cfg s (commitStore s none s.units nodes' (some .external) none)
  | recreateWorkload (s : ClusterState) (spec' : WorkloadSpec) (nodes' : List NodeCandidate)
      (h : s.faultsStopped = false)
      (hAbsent : s.workload = none)
      (hnd : nodesNoDup nodes')
      (hSpec : validWorkloadSpec spec')
      (hFreshUid : ∀ u, u ∈ s.units → u.spec.ownerUid ≠ s!"wl-{s.rev + 1}") :
      faultStep cfg s (commitStore s
        (some {
          name := cfg.workloadName
          uid := s!"wl-{s.rev + 1}"
          generation := 1
          revision := s.rev + 1
          spec := spec'
          status := {
            observedGeneration := 1
            desiredUnits := 0
            currentUnits := 0
            readyUnits := 0
            conditions := [
              ("Ready", { state := "true", reason := "Available" }),
              ("Progressing", { state := "false", reason := "Settled" })
            ]
          }
          hasStatus := false
        })
        s.units nodes' (some .external) none)
  | stopFaults (s : ClusterState) (h : s.faultsStopped = false) :
      faultStep cfg s { s with faultsStopped := true, lastActor := some .external, lastRequest := none }

def wlRestartStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.faultsStopped = true ∧ s.wlCrashed = true ∧
  s' = { s with wlCrashed := false, lastActor := none, lastRequest := none }

def plRestartStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.faultsStopped = true ∧ s.plCrashed = true ∧
  s' = { s with plCrashed := false, lastActor := none, lastRequest := none }

def wlSyncWlStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.wlCrashed = false ∧
  ∃ r', s.wlCacheWlRev < r' ∧ r' ≤ s.rev ∧
    s' = { s with wlCacheWlRev := r', lastActor := none, lastRequest := none }

def wlSyncUnitsStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.wlCrashed = false ∧
  ∃ r', s.wlCacheUnitsRev < r' ∧ r' ≤ s.rev ∧
    s' = { s with wlCacheUnitsRev := r', lastActor := none, lastRequest := none }

def plSyncUnitsStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.plCrashed = false ∧
  ∃ r', s.plCacheUnitsRev < r' ∧ r' ≤ s.rev ∧
    s' = { s with plCacheUnitsRev := r', lastActor := none, lastRequest := none }

def plSyncNodesStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.plCrashed = false ∧
  ∃ r', s.plCacheNodesRev < r' ∧ r' ≤ s.rev ∧
    s' = { s with plCacheNodesRev := r', lastActor := none, lastRequest := none }

def wlStartStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.wlCrashed = false ∧
  s.wlPc = .idle ∧
  (∃ act rest, reconcileWorkload (wlCacheSnap s) = .ok (act :: rest)) ∧
  s' = { s with wlPc := .readingUnits (wlCacheWl s), lastActor := none, lastRequest := none }

def wlHasDeleteOrphan (acts : List Action) : Bool :=
  acts.any (fun a => a.kind == .deleteOrphan)

def wlReadUnitsStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.wlCrashed = false ∧
  ∃ wl, s.wlPc = .readingUnits wl ∧
    let units := wlCacheUnits s
    s' = { s with
      wlPc := match reconcileWorkload { tenant := s.tenant, workloadName := s.workloadName, workload := wl, units := units } with
        | .ok acts =>
          if wlHasDeleteOrphan acts then .verifyingParent units
          else wlNextExec wl acts
        | .error _ => .idle
      lastActor := none
      lastRequest := none
    }

/-- Linearizable parent-side fence (mirrors `GetLinearizable(wl, minRev)` in
    `ExecuteWorkloadReconcile`): reads live `s.workload` and re-evaluates
    `reconcileWorkload` before committing any `.deleteOrphan` action to `.exec`. -/
def wlVerifyParentStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.wlCrashed = false ∧
  ∃ units, s.wlPc = .verifyingParent units ∧
    s' = { s with
      wlPc := match reconcileWorkload { tenant := s.tenant, workloadName := s.workloadName, workload := s.workload, units := units } with
        | .ok acts => wlNextExec s.workload acts
        | .error _ => .idle
      lastActor := none
      lastRequest := none
    }

def wlRereadStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.wlCrashed = false ∧
  ∃ wl act rest retries, s.wlPc = .exec wl act rest retries true ∧
    s' = { s with
      wlPc := match wlRecomputeAction s.tenant s.workloadName wl act s with
        | some act' => .exec wl act' rest retries false
        | none => wlNextExec wl rest
      lastActor := none
      lastRequest := none
    }

def wlReadStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  wlReadUnitsStep cfg s s' ∨ wlVerifyParentStep cfg s s' ∨ wlRereadStep cfg s s'

/-- Workload write execution step. Missing-target or UID-mismatched Delete/DeleteOrphan
    is treated as already satisfied; missing-target versioned ApplyExact joins `.casConflict`
    per ADR 0052 D2. -/
def wlWriteStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.wlCrashed = false ∧
  ∃ wl act rest retries, s.wlPc = .exec wl act rest retries false ∧
    match applyWorkloadAction s act with
    | some sApp =>
      s' = { sApp with wlPc := wlNextExec wl rest }
    | none =>
      if (act.kind == .delete || act.kind == .deleteOrphan) &&
          (match findUnit s.units act.object.name with
           | none => true
           | some cur => cur.uid != act.expectedUid) then
        s' = { s with
          wlPc := wlNextExec wl rest
          lastActor := some .workload
          lastRequest := some act.toRequest
        }
      else
        let pc' : WlPC :=
          match decideRetry .casConflict with
          | .retryCAS =>
            if retries < maxImmediateRetries then
              .exec wl act rest (retries + 1) true
            else
              .idle
          | _ => .idle
        s' = { s with
          wlPc := pc'
          wlRocRetries := s.wlRocRetries + 1
          lastActor := some .workload
          lastRequest := some act.toRequest
        }

/-- Pre-quiescence RPC/transport failures for workload reads and writes (including
    executed-but-indeterminate outcomes routed through `decideRetry`). -/
def wlCallFailStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.faultsStopped = false ∧
  s.wlCrashed = false ∧
  (
    (((∃ wl, s.wlPc = .readingUnits wl) ∨
      (∃ units, s.wlPc = .verifyingParent units) ∨
      (∃ wl act rest retries, s.wlPc = .exec wl act rest retries true)) ∧
     s' = { s with wlPc := .idle, lastActor := none, lastRequest := none })
    ∨
    (∃ (wl : Option WorkloadItem) (act : Action) (rest : List Action) (retries : Nat) (errClass : ErrorClass),
      s.wlPc = .exec wl act rest retries false ∧
      errClass ≠ .casConflict ∧
      let retryIndet : Bool :=
        decideRetry errClass == .reReadOnIndeterminate && decide (retries < maxImmediateRetries)
      let pc' : WlPC :=
        if retryIndet then .exec wl act rest (retries + 1) true else .idle
      let retries' : Nat :=
        if retryIndet then s.wlRocRetries + 1 else s.wlRocRetries
      (s' = { s with
          wlPc := pc'
          wlRocRetries := retries'
          lastActor := none
          lastRequest := none
        } ∨
       ∃ sApp, applyWorkloadAction s act = some sApp ∧
        s' = { sApp with
          wlPc := pc'
          wlRocRetries := retries'
        }))
  )

def plStartStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.plCrashed = false ∧
  s.plPc = .idle ∧
  ∃ u act rest,
    u ∈ plCacheUnits s ∧
    reconcilePlacement { tenant := s.tenant, unit := u, nodes := plCacheNodes s } = .ok (act :: rest) ∧
    s' = { s with plPc := .readingNodes u, lastActor := none, lastRequest := none }

def plReadNodesStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.plCrashed = false ∧
  ∃ u, s.plPc = .readingNodes u ∧
    let nodes := plCacheNodes s
    s' = { s with
      plPc := match reconcilePlacement { tenant := s.tenant, unit := u, nodes := nodes } with
        | .ok (a :: rest) => .exec u nodes a rest 0 false
        | _ => .idle
      lastActor := none
      lastRequest := none
    }

def plRereadStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.plCrashed = false ∧
  ∃ baseU nodes act rest retries, s.plPc = .exec baseU nodes act rest retries true ∧
    let pc' : PlPC :=
      match findUnit s.units act.object.name with
      | none => .idle
      | some cur =>
        match reconcilePlacement { tenant := s.tenant, unit := cur, nodes := nodes } with
        | .error _ => .idle
        | .ok acts =>
          match plFindActionOfKind act.kind acts with
          | some act' => .exec cur nodes act' rest retries false
          | none => plRecomputeFrom s.tenant cur nodes rest
    s' = { s with plPc := pc', lastActor := none, lastRequest := none }

def plReadStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  plReadNodesStep cfg s s' ∨ plRereadStep cfg s s'

/-- Placement write execution step. Missing-target `PatchStatus` fails closed to `.idle`;
    missing-target versioned `Apply`/`Prune` joins `.casConflict` per ADR 0052 D2. -/
def plWriteStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.plCrashed = false ∧
  ∃ baseU nodes act rest retries, s.plPc = .exec baseU nodes act rest retries false ∧
    match applyPlacementAction s act with
    | some sApp =>
      let pc' : PlPC :=
        match findUnit sApp.units act.object.name with
        | some u' => plRecomputeFrom s.tenant u' nodes rest
        | none => .idle
      s' = { sApp with plPc := pc' }
    | none =>
      if act.kind == .patchStatus && (findUnit s.units act.object.name).isNone then
        let pc' : PlPC :=
          match decideRetry .otherFatal with
          | .retryCAS =>
            if retries < maxImmediateRetries then
              .exec baseU nodes act rest (retries + 1) true
            else
              .idle
          | _ => .idle
        s' = { s with
          plPc := pc'
          lastActor := some .placement
          lastRequest := some act.toRequest
        }
      else
        let pc' : PlPC :=
          match decideRetry .casConflict with
          | .retryCAS =>
            if retries < maxImmediateRetries then
              .exec baseU nodes act rest (retries + 1) true
            else
              .idle
          | _ => .idle
        s' = { s with
          plPc := pc'
          plRocRetries := s.plRocRetries + 1
          lastActor := some .placement
          lastRequest := some act.toRequest
        }

/-- Pre-quiescence RPC/transport failures for placement reads and writes (including
    executed-but-indeterminate outcomes routed through `decideRetry`). -/
def plCallFailStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.faultsStopped = false ∧
  s.plCrashed = false ∧
  (
    (((∃ u, s.plPc = .readingNodes u) ∨
      (∃ baseU nodes act rest retries, s.plPc = .exec baseU nodes act rest retries true)) ∧
     s' = { s with plPc := .idle, lastActor := none, lastRequest := none })
    ∨
    (∃ (baseU : UnitItem) (nodes : List NodeCandidate) (act : Action) (rest : List Action)
        (retries : Nat) (errClass : ErrorClass),
      s.plPc = .exec baseU nodes act rest retries false ∧
      errClass ≠ .casConflict ∧
      let retryIndet : Bool :=
        decideRetry errClass == .reReadOnIndeterminate && decide (retries < maxImmediateRetries)
      let pc' : PlPC :=
        if retryIndet then .exec baseU nodes act rest (retries + 1) true else .idle
      let retries' : Nat :=
        if retryIndet then s.plRocRetries + 1 else s.plRocRetries
      (s' = { s with
          plPc := pc'
          plRocRetries := retries'
          lastActor := none
          lastRequest := none
        } ∨
       ∃ sApp, applyPlacementAction s act = some sApp ∧
        s' = { sApp with
          plPc := pc'
          plRocRetries := retries'
        }))
  )

def commonStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  stutterStep s s' ∨ faultStep cfg s s'

def wlOwnStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  wlRestartStep cfg s s' ∨ wlSyncWlStep cfg s s' ∨ wlSyncUnitsStep cfg s s' ∨
  wlStartStep cfg s s' ∨ wlReadStep cfg s s' ∨ wlWriteStep cfg s s' ∨
  wlCallFailStep cfg s s'

def plOwnStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  plRestartStep cfg s s' ∨ plSyncUnitsStep cfg s s' ∨ plSyncNodesStep cfg s s' ∨
  plStartStep cfg s s' ∨ plReadStep cfg s s' ∨ plWriteStep cfg s s' ∨
  plCallFailStep cfg s s'

/-- Composed two-layer asynchronous transition relation. -/
def Next (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  commonStep cfg s s' ∨ wlOwnStep cfg s s' ∨ plOwnStep cfg s s'

/-- Shared store-revision, history, and budget discipline for open-spec peer steps. -/
def peerStoreBudgetFrame (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s'.tenant = s.tenant ∧
  s'.workloadName = s.workloadName ∧
  StoreWellFormed cfg s' ∧
  s.rev ≤ s'.rev ∧
  ((s'.workload ≠ s.workload ∨ s'.units ≠ s.units ∨ s'.nodes ≠ s.nodes) → s.rev < s'.rev) ∧
  (s'.workload ≠ s.workload →
    match s'.workload with
    | none => True
    | some wl' => s.rev < wl'.revision ∧ wl'.revision ≤ s'.rev) ∧
  (∀ u', u' ∈ s'.units →
    findUnit s.units u'.name = some u' ∨ (s.rev < u'.revision ∧ u'.revision ≤ s'.rev)) ∧
  (if s'.rev = s.rev then s'.history = s.history
   else s'.history = s.history ++ [(s'.rev, currentStoreSnap s')]) ∧
  (if s.faultsStopped = true ∧ s.rev < s'.rev then
     s.envBudget > 0 ∧ s'.envBudget = s.envBudget - 1
   else s'.envBudget = s.envBudget) ∧
  (s.faultsStopped = true → s'.faultsStopped = true)

/-- Open-environment peer step for standalone workload controller verification. -/
def wlPeerEnvStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  peerStoreBudgetFrame cfg s s' ∧
  (s'.lastActor = some .placement ∨
    (s'.workload = s.workload ∧ s'.units = s.units ∧ s'.nodes = s.nodes)) ∧
  s'.wlCrashed = s.wlCrashed ∧
  s'.wlPc = s.wlPc ∧
  s'.wlCacheWlRev = s.wlCacheWlRev ∧
  s'.wlCacheUnitsRev = s.wlCacheUnitsRev ∧
  s'.wlRocRetries = s.wlRocRetries

/-- Open-environment peer step for standalone unit-placement controller verification. -/
def plPeerEnvStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  peerStoreBudgetFrame cfg s s' ∧
  (s'.lastActor = some .workload ∨
    (s'.workload = s.workload ∧ s'.units = s.units ∧ s'.nodes = s.nodes)) ∧
  s'.plCrashed = s.plCrashed ∧
  s'.plPc = s.plPc ∧
  s'.plCacheUnitsRev = s.plCacheUnitsRev ∧
  s'.plCacheNodesRev = s.plCacheNodesRev ∧
  s'.plRocRetries = s.plRocRetries

def OpenWorkloadNext (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  commonStep cfg s s' ∨ wlOwnStep cfg s s' ∨ wlPeerEnvStep cfg s s'

def OpenPlacementNext (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  commonStep cfg s s' ∨ plOwnStep cfg s s' ∨ plPeerEnvStep cfg s s'

/-! ### Request-Centric Guarantees, Relies, and Temporal Specifications -/

/-- Holds when the workload controller, if executing a write pass, holds a workload snapshot
    whose externally-written inputs (`name`, `uid`, `generation`, `spec`, or absence) match the live store. -/
def wlInputCurrent (s : ClusterState) : Prop :=
  match s.wlPc with
  | .exec wlOpt _ _ _ _ =>
    match wlOpt, s.workload with
    | none, none => True
    | some wl, some liveWl =>
      wl.name = liveWl.name ∧
      wl.uid = liveWl.uid ∧
      wl.generation = liveWl.generation ∧
      wl.spec = liveWl.spec
    | _, _ => False
  | _ => True

/-- Step-level workload guarantee: every workload request is `inScope` and when faults have
    stopped and the workload controller holds current externally-written inputs, workload
    steps from a `workloadMatched` state preserve every unit's placement-owned fields. -/
def workloadGuaranteeStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  (s'.lastActor = some .workload →
    ∃ req, s'.lastRequest = some req ∧
      inScope (workloadControllerScope [cfg.tenant]) req = true) ∧
  (s.faultsStopped = true → wlInputCurrent s → s'.lastActor = some .workload →
    (∀ d, workloadMatched cfg d s → placementPreserved s s'))

/-- Step-level placement guarantee: every placement request is `inScope` and every placement
    step preserves all workload-owned fields (even while advancing shared `rev`). -/
def placementGuaranteeStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  (s'.lastActor = some .placement →
    ∃ req, s'.lastRequest = some req ∧
      inScope (unitPlacementControllerScope [cfg.tenant]) req = true) ∧
  (s'.lastActor = some .placement → workloadPreserved s s')

/-- Workload rely: placement peer steps after fault quiescence preserve all workload-owned
    fields (discharged by `placementGuaranteeStep`). -/
def workloadRelyStep (_cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.faultsStopped = true → s'.lastActor = some .placement →
    workloadPreserved s s'

/-- Placement rely: workload peer steps after fault quiescence with current workload inputs
    from a `workloadMatched` state preserve all placement-owned fields
    (discharged by `workloadGuaranteeStep`). -/
def placementRelyStep (cfg : ClusterConfig) (s s' : ClusterState) : Prop :=
  s.faultsStopped = true → wlInputCurrent s → s'.lastActor = some .workload →
    (∀ d, workloadMatched cfg d s → placementPreserved s s')

def WorkloadGuarantee (cfg : ClusterConfig) : TempPred ClusterState :=
  liftAction (workloadGuaranteeStep cfg)

def PlacementGuarantee (cfg : ClusterConfig) : TempPred ClusterState :=
  liftAction (placementGuaranteeStep cfg)

def WorkloadRely (cfg : ClusterConfig) : TempPred ClusterState :=
  liftAction (workloadRelyStep cfg)

def PlacementRely (cfg : ClusterConfig) : TempPred ClusterState :=
  liftAction (placementRelyStep cfg)

def defaultContainerSpec : ContainerSpec := {
  order := 10
  image := "registry.local/app:v1"
  command := []
  args := []
  env := []
  mounts := []
  workingDir := ""
}

def defaultTemplate : UnitTemplate := {
  containers := [("main", defaultContainerSpec)]
  runtimeClass := defaultRuntimeClass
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
    uid := "wl-init"
    generation := 1
    revision := 2
    spec := { replicas := 0, template := defaultTemplate, refs := [] }
    status := settledEmptyWorkloadStatus 1
    hasStatus := true
  }
  let initNodes : List NodeCandidate := [
    { name := "node-a", state := .ready, evictable := false, cordoned := false }
  ]
  let snap0 : StoreSnap := { workload := some wl, units := [], nodes := initNodes }
  {
    tenant := cfg.tenant
    workloadName := cfg.workloadName
    rev := 2
    workload := some wl
    units := []
    nodes := initNodes
    history := [(2, snap0)]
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

def Init (cfg : ClusterConfig) (s : ClusterState) : Prop :=
  StoreWellFormed cfg s ∧
  nodesNoDup s.nodes ∧
  s.history = [(s.rev, currentStoreSnap s)] ∧
  s.wlCacheWlRev = s.rev ∧
  s.wlCacheUnitsRev = s.rev ∧
  s.plCacheUnitsRev = s.rev ∧
  s.plCacheNodesRev = s.rev ∧
  s.wlPc = .idle ∧
  s.plPc = .idle ∧
  s.lastActor = none ∧
  s.lastRequest = none ∧
  (∀ wl, s.workload = some wl → ∀ k, s.rev < k → wl.uid ≠ s!"wl-{k}") ∧
  (∀ u, u ∈ s.units →
    (∀ k, s.rev < k → u.uid ≠ s!"unit-{k}") ∧
    (∀ k, s.rev < k → u.spec.ownerUid ≠ s!"wl-{k}"))

/-- Standalone open temporal specification for the workload controller. -/
def OpenWorkloadSpec (cfg : ClusterConfig) (tr : Trace ClusterState) : Prop :=
  Init cfg (tr 0) ∧
  always (liftAction (OpenWorkloadNext cfg)) tr ∧
  eventually (always (liftState (fun s => s.faultsStopped = true))) tr ∧
  weakFairness (wlRestartStep cfg) tr ∧
  weakFairness (wlSyncWlStep cfg) tr ∧
  weakFairness (wlSyncUnitsStep cfg) tr ∧
  weakFairness (wlStartStep cfg) tr ∧
  weakFairness (wlReadStep cfg) tr ∧
  weakFairness (wlWriteStep cfg) tr

/-- Standalone open temporal specification for the unit-placement controller. -/
def OpenPlacementSpec (cfg : ClusterConfig) (tr : Trace ClusterState) : Prop :=
  Init cfg (tr 0) ∧
  always (liftAction (OpenPlacementNext cfg)) tr ∧
  eventually (always (liftState (fun s => s.faultsStopped = true))) tr ∧
  weakFairness (plRestartStep cfg) tr ∧
  weakFairness (plSyncUnitsStep cfg) tr ∧
  weakFairness (plSyncNodesStep cfg) tr ∧
  weakFairness (plStartStep cfg) tr ∧
  weakFairness (plReadStep cfg) tr ∧
  weakFairness (plWriteStep cfg) tr

/-- Full composed temporal specification for the two-layer controller cluster. -/
def Spec (cfg : ClusterConfig) (tr : Trace ClusterState) : Prop :=
  Init cfg (tr 0) ∧
  always (liftAction (Next cfg)) tr ∧
  eventually (always (liftState (fun s => s.faultsStopped = true))) tr ∧
  weakFairness (wlRestartStep cfg) tr ∧
  weakFairness (plRestartStep cfg) tr ∧
  weakFairness (wlSyncWlStep cfg) tr ∧
  weakFairness (wlSyncUnitsStep cfg) tr ∧
  weakFairness (plSyncUnitsStep cfg) tr ∧
  weakFairness (plSyncNodesStep cfg) tr ∧
  weakFairness (wlStartStep cfg) tr ∧
  weakFairness (wlReadStep cfg) tr ∧
  weakFairness (wlWriteStep cfg) tr ∧
  weakFairness (plStartStep cfg) tr ∧
  weakFairness (plReadStep cfg) tr ∧
  weakFairness (plWriteStep cfg) tr

/-- Equivalent weak-fairness-only formulation of `Spec`. -/
def SpecWF (cfg : ClusterConfig) (tr : Trace ClusterState) : Prop :=
  Init cfg (tr 0) ∧
  always (liftAction (Next cfg)) tr ∧
  weakFairness (stopFaultsStep cfg) tr ∧
  weakFairness (wlRestartStep cfg) tr ∧
  weakFairness (plRestartStep cfg) tr ∧
  weakFairness (wlSyncWlStep cfg) tr ∧
  weakFairness (wlSyncUnitsStep cfg) tr ∧
  weakFairness (plSyncUnitsStep cfg) tr ∧
  weakFairness (plSyncNodesStep cfg) tr ∧
  weakFairness (wlStartStep cfg) tr ∧
  weakFairness (wlReadStep cfg) tr ∧
  weakFairness (wlWriteStep cfg) tr ∧
  weakFairness (plStartStep cfg) tr ∧
  weakFairness (plReadStep cfg) tr ∧
  weakFairness (plWriteStep cfg) tr

/-- Equivalent weak-fairness-only formulation of `OpenWorkloadSpec`. -/
def OpenWorkloadSpecWF (cfg : ClusterConfig) (tr : Trace ClusterState) : Prop :=
  Init cfg (tr 0) ∧
  always (liftAction (OpenWorkloadNext cfg)) tr ∧
  weakFairness (stopFaultsStep cfg) tr ∧
  weakFairness (wlRestartStep cfg) tr ∧
  weakFairness (wlSyncWlStep cfg) tr ∧
  weakFairness (wlSyncUnitsStep cfg) tr ∧
  weakFairness (wlStartStep cfg) tr ∧
  weakFairness (wlReadStep cfg) tr ∧
  weakFairness (wlWriteStep cfg) tr

/-- Equivalent weak-fairness-only formulation of `OpenPlacementSpec`. -/
def OpenPlacementSpecWF (cfg : ClusterConfig) (tr : Trace ClusterState) : Prop :=
  Init cfg (tr 0) ∧
  always (liftAction (OpenPlacementNext cfg)) tr ∧
  weakFairness (stopFaultsStep cfg) tr ∧
  weakFairness (plRestartStep cfg) tr ∧
  weakFairness (plSyncUnitsStep cfg) tr ∧
  weakFairness (plSyncNodesStep cfg) tr ∧
  weakFairness (plStartStep cfg) tr ∧
  weakFairness (plReadStep cfg) tr ∧
  weakFairness (plWriteStep cfg) tr

/-- Witness predicate: after `faultsStopped = true`, the workload controller reads a strictly
    stale unit cache (`wlCacheUnitsRev < rev`), suffers a real CAS conflict caused by the
    other controller (`placement`) advancing the target unit's revision, re-reads the target
    from the live store in a separate step, and succeeds in a subsequent step. -/
def hasCrossControllerStaleCacheCASRetry (cfg : ClusterConfig) (tr : Trace ClusterState) : Prop :=
  ∃ (kPeer kRead kFail kReread kRetryOk : Nat) (uName : String) (staleRev newRev : Nat),
    kPeer < kRead ∧ kRead < kFail ∧ kFail < kReread ∧ kReread < kRetryOk ∧
    (tr kPeer).faultsStopped = true ∧
    plWriteStep cfg (tr kPeer) (tr (kPeer + 1)) ∧
    (tr (kPeer + 1)).lastActor = some .placement ∧
    (tr kPeer).rev < (tr (kPeer + 1)).rev ∧
    (∃ uOld : UnitItem, findUnit (tr kPeer).units uName = some uOld ∧ uOld.revision = staleRev) ∧
    (∃ uNew : UnitItem, findUnit (tr (kPeer + 1)).units uName = some uNew ∧ uNew.revision = newRev ∧ staleRev < newRev) ∧
    (tr kRead).wlCacheUnitsRev < (tr kRead).rev ∧
    wlReadUnitsStep cfg (tr kRead) (tr (kRead + 1)) ∧
    (∃ (wl : Option WorkloadItem) (act : Action) (rest : List Action),
      (tr (kRead + 1)).wlPc = .exec wl act rest 0 false ∧
      act.object.name = uName ∧ act.expectedRev = staleRev) ∧
    wlWriteStep cfg (tr kFail) (tr (kFail + 1)) ∧
    (tr kFail).rev = (tr (kFail + 1)).rev ∧
    (∃ uCur : UnitItem, findUnit (tr kFail).units uName = some uCur ∧ uCur.revision = newRev) ∧
    (tr (kFail + 1)).wlRocRetries = (tr kFail).wlRocRetries + 1 ∧
    (∃ (wl : Option WorkloadItem) (act : Action) (rest : List Action),
      (tr (kFail + 1)).wlPc = .exec wl act rest 1 true ∧ act.object.name = uName) ∧
    wlRereadStep cfg (tr kReread) (tr (kReread + 1)) ∧
    (∃ (wl : Option WorkloadItem) (act' : Action) (rest : List Action),
      (tr (kReread + 1)).wlPc = .exec wl act' rest 1 false ∧
      act'.object.name = uName ∧ act'.expectedRev = newRev) ∧
    (∃ (wl : Option WorkloadItem) (act' : Action) (rest : List Action) (retries : Nat),
      1 ≤ retries ∧
      (tr kRetryOk).wlPc = .exec wl act' rest retries false ∧
      act'.object.name = uName) ∧
    wlWriteStep cfg (tr kRetryOk) (tr (kRetryOk + 1)) ∧
    (tr (kRetryOk + 1)).lastActor = some .workload ∧
    (tr kRetryOk).rev < (tr (kRetryOk + 1)).rev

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
