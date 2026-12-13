set_option autoImplicit false

namespace Nayutar.Identity

def scheme : String := "spiffe"
def maxIDLen : Nat := 2048
def maxActorIDLen : Nat := maxIDLen
def maxTrustDomainLen : Nat := 255
def minUnitIDLen : Nat := 26
def maxGateIDLen : Nat := 333
def maxControllerIDLen : Nat := 339
def maxSchedulerIDLen : Nat := 338
def maxLiveIDLen : Nat := 333
def maxNodeIDLen : Nat := 333
def maxUserIDLen : Nat := 523
def maxUnitIDLen : Nat := 594
def principalTypeGate : String := "Nayutar::Gate"
def principalTypeController : String := "Nayutar::Controller"
def principalTypeScheduler : String := "Nayutar::Scheduler"
def principalTypeLive : String := "Nayutar::Live"
def principalTypeNode : String := "Nayutar::Node"
def principalTypeUser : String := "Nayutar::User"
def principalTypeUnit : String := "Nayutar::Unit"
def entityTypeTenant : String := "Nayutar::Tenant"
def actorPrefixSPIFFE : String := "spiffe://"
def actorPrefixController : String := "controller:"
def actorPrefixNode : String := "node:"
def actorPrefixUser : String := "user:"
def actorPrefixSystem : String := "system:"
def actorPrefixExternal : String := "ext:"
def schedulerActorID : String := "controller:unit-placement"
def anonymousActorID : String := "system:anonymous"
private def nayutarNamespacePrefix : String := "Nayutar::"

inductive Error where
  | invalidTrustDomain
  | invalidSyntax
  | foreignTrustDomain
  | unknownKind
  | invalidGate
  | invalidController
  | invalidScheduler
  | invalidLive
  | invalidNode
  | invalidUser
  | invalidTenant
  | invalidUnit
  | invalidPrincipal
  | tenantMismatch
  | noActorID
  | actorMismatch
  deriving Repr, DecidableEq

def Error.code : Error → String
  | .invalidTrustDomain => "invalid_trust_domain"
  | .invalidSyntax => "invalid_syntax"
  | .foreignTrustDomain => "foreign_trust_domain"
  | .unknownKind => "unknown_kind"
  | .invalidGate => "invalid_gate"
  | .invalidController => "invalid_controller"
  | .invalidScheduler => "invalid_scheduler"
  | .invalidLive => "invalid_live"
  | .invalidNode => "invalid_node"
  | .invalidUser => "invalid_user"
  | .invalidTenant => "invalid_tenant"
  | .invalidUnit => "invalid_unit"
  | .invalidPrincipal => "invalid_principal"
  | .tenantMismatch => "tenant_mismatch"
  | .noActorID => "no_actor_id"
  | .actorMismatch => "actor_mismatch"

inductive Kind where
  | unknown
  | unit
  | gate
  | controller
  | scheduler
  | live
  | node
  | user
  deriving Repr, DecidableEq

def Kind.toString : Kind → String
  | .unit => "unit"
  | .gate => "gate"
  | .controller => "controller"
  | .scheduler => "scheduler"
  | .live => "live"
  | .node => "node"
  | .user => "user"
  | .unknown => "unknown"

structure Principal where
  type : String
  id : String
  deriving Repr, DecidableEq

structure ID where
  trustDomain : String
  kind : Kind
  tenant : String
  unit : String
  name : String
  deriving Repr, DecidableEq

def zeroID : ID :=
  { trustDomain := "", kind := .unknown, tenant := "", unit := "", name := "" }

def ID.isZero (id : ID) : Bool :=
  id.kind == .unknown || id.trustDomain.isEmpty

def ID.instanceName (id : ID) : String :=
  if id.kind == .gate || id.kind == .live then id.name else ""

def ID.controllerName (id : ID) : String :=
  if id.kind == .controller then id.name else ""

def ID.schedulerName (id : ID) : String :=
  if id.kind == .scheduler then id.name else ""

def ID.nodeName (id : ID) : String :=
  if id.kind == .node then id.name else ""

def ID.userName (id : ID) : String :=
  if id.kind == .user then id.name else ""

def ID.path (id : ID) : String :=
  if id.isZero then
    ""
  else
    match id.kind with
    | .unit => s!"/tenant/{id.tenant}/unit/{id.unit}"
    | .gate => s!"/gate/{id.name}"
    | .controller => s!"/controller/{id.name}"
    | .scheduler => s!"/scheduler/{id.name}"
    | .live => s!"/live/{id.name}"
    | .node => s!"/node/{id.name}"
    | .user => s!"/user/{id.name}"
    | .unknown => ""

def ID.toString (id : ID) : String :=
  let p := id.path
  if p.isEmpty then
    ""
  else
    s!"{scheme}://{id.trustDomain}{p}"

def ID.actorID (id : ID) : String :=
  if id.isZero then
    ""
  else
    match id.kind with
    | .unit => id.toString
    | .gate => ""
    | .controller => s!"controller:{id.name}"
    | .scheduler => schedulerActorID
    | .live => ""
    | .node => s!"node:{id.name}"
    | .user => s!"user:{id.name}"
    | .unknown => ""

def ID.toPrincipal (id : ID) : Principal :=
  if id.isZero then
    { type := "", id := "" }
  else
    match id.kind with
    | .unit => { type := principalTypeUnit, id := id.toString }
    | .gate => { type := principalTypeGate, id := id.toString }
    | .controller => { type := principalTypeController, id := id.toString }
    | .scheduler => { type := principalTypeScheduler, id := id.toString }
    | .live => { type := principalTypeLive, id := id.toString }
    | .node => { type := principalTypeNode, id := id.toString }
    | .user => { type := principalTypeUser, id := id.toString }
    | .unknown => { type := "", id := "" }

def ID.isTenantScoped (id : ID) : Bool :=
  !id.isZero && id.kind == .unit

private def isLower (b : UInt8) : Bool :=
  decide (97 ≤ b.toNat ∧ b.toNat ≤ 122)

private def isUpper (b : UInt8) : Bool :=
  decide (65 ≤ b.toNat ∧ b.toNat ≤ 90)

private def isDigit (b : UInt8) : Bool :=
  decide (48 ≤ b.toNat ∧ b.toNat ≤ 57)

private def isLowerAlnum (b : UInt8) : Bool :=
  isLower b || isDigit b

private def isTrustDomainByte (b : UInt8) : Bool :=
  isLowerAlnum b || b == 46 || b == 95 || b == 45

private def isPathSegmentByte (b : UInt8) : Bool :=
  isLowerAlnum b || isUpper b || b == 46 || b == 95 || b == 45

private def isElementTail : List UInt8 → Bool
  | [] => false
  | [b] => isLowerAlnum b
  | b :: bs => (isLowerAlnum b || b == 45) && isElementTail bs

private def isElementBytes : List UInt8 → Bool
  | [] => false
  | [b] => isLowerAlnum b
  | b :: bs => isLowerAlnum b && isElementTail bs

private def splitByteAux (sep : UInt8) (cur : List UInt8) (acc : List (List UInt8)) :
    List UInt8 → List (List UInt8)
  | [] => (cur.reverse :: acc).reverse
  | b :: bs =>
    if b == sep then splitByteAux sep [] (cur.reverse :: acc) bs
    else splitByteAux sep (b :: cur) acc bs

private def splitByte (sep : UInt8) (bs : List UInt8) : List (List UInt8) :=
  splitByteAux sep [] [] bs

private def splitFirstByteAux (sep : UInt8) (left : List UInt8) :
    List UInt8 → List UInt8 × Option (List UInt8)
  | [] => (left.reverse, none)
  | b :: bs =>
    if b == sep then (left.reverse, some bs)
    else splitFirstByteAux sep (b :: left) bs

private def stripPrefixBytes : List UInt8 → List UInt8 → Option (List UInt8)
  | [], bs => some bs
  | p :: ps, b :: bs => if p == b then stripPrefixBytes ps bs else none
  | _ :: _, [] => none

private def asciiBytesToString (bs : List UInt8) : String :=
  bs.foldl (fun s b => s.push (Char.ofNat b.toNat)) ""

private def isTrustDomainBytes (bs : List UInt8) : Bool :=
  decide (1 ≤ bs.length ∧ bs.length ≤ maxTrustDomainLen) && bs.all isTrustDomainByte

private def isTenantBytes (bs : List UInt8) : Bool :=
  decide (1 ≤ bs.length ∧ bs.length ≤ 63) && isElementBytes bs

private def isLabelBytes (bs : List UInt8) : Bool :=
  isTenantBytes bs

private def isUnitBytes (bs : List UInt8) : Bool :=
  decide (1 ≤ bs.length ∧ bs.length ≤ 253) && (splitByte 46 bs).all isElementBytes

private def isSubdomainBytes (bs : List UInt8) : Bool :=
  isUnitBytes bs

private def schemePrefixBytes : List UInt8 :=
  (scheme ++ "://").toUTF8.toList

private def gateLiteralBytes : List UInt8 :=
  "gate".toUTF8.toList

private def controllerLiteralBytes : List UInt8 :=
  "controller".toUTF8.toList

private def schedulerLiteralBytes : List UInt8 :=
  "scheduler".toUTF8.toList

private def liveLiteralBytes : List UInt8 :=
  "live".toUTF8.toList

private def nodeLiteralBytes : List UInt8 :=
  "node".toUTF8.toList

private def userLiteralBytes : List UInt8 :=
  "user".toUTF8.toList

private def tenantLiteralBytes : List UInt8 :=
  "tenant".toUTF8.toList

private def unitLiteralBytes : List UInt8 :=
  "unit".toUTF8.toList

private def reservedControllerUnitPlacementBytes : List UInt8 :=
  "unit-placement".toUTF8.toList

private def reservedControllerLiveBytes : List UInt8 :=
  "live".toUTF8.toList

private def isReservedControllerBytes (bs : List UInt8) : Bool :=
  bs == reservedControllerUnitPlacementBytes || bs == reservedControllerLiveBytes

private def isKnownPrincipalType (typ : String) : Bool :=
  typ == principalTypeGate ||
  typ == principalTypeController ||
  typ == principalTypeScheduler ||
  typ == principalTypeLive ||
  typ == principalTypeNode ||
  typ == principalTypeUser ||
  typ == principalTypeUnit

private def isValidPathSegment (seg : List UInt8) : Bool :=
  !seg.isEmpty && seg != [46] && seg != [46, 46] && seg.all isPathSegmentByte

def parseTrustDomain (raw : String) : Except Error String :=
  if isTrustDomainBytes raw.toUTF8.toList then
    .ok raw
  else
    .error .invalidTrustDomain

private def newLabelID (td : String) (kind : Kind) (name : String) (invalidErr : Error) : Except Error ID :=
  if !isTrustDomainBytes td.toUTF8.toList then
    .error .invalidTrustDomain
  else if !isLabelBytes name.toUTF8.toList then
    .error invalidErr
  else
    let id : ID := { trustDomain := td, kind := kind, tenant := "", unit := "", name := name }
    if id.toString.toUTF8.size > maxIDLen then
      .error .invalidSyntax
    else
      .ok id

def newGate (td instanceName : String) : Except Error ID :=
  newLabelID td .gate instanceName .invalidGate

def newController (td name : String) : Except Error ID :=
  let nameBytes := name.toUTF8.toList
  if !isTrustDomainBytes td.toUTF8.toList then
    .error .invalidTrustDomain
  else if !isLabelBytes nameBytes || isReservedControllerBytes nameBytes then
    .error .invalidController
  else
    let id : ID := { trustDomain := td, kind := .controller, tenant := "", unit := "", name := name }
    if id.toString.toUTF8.size > maxIDLen then
      .error .invalidSyntax
    else
      .ok id

def newScheduler (td name : String) : Except Error ID :=
  newLabelID td .scheduler name .invalidScheduler

def newLive (td instanceName : String) : Except Error ID :=
  newLabelID td .live instanceName .invalidLive

def newNode (td node : String) : Except Error ID :=
  newLabelID td .node node .invalidNode

def newUser (td user : String) : Except Error ID :=
  if !isTrustDomainBytes td.toUTF8.toList then
    .error .invalidTrustDomain
  else if !isSubdomainBytes user.toUTF8.toList then
    .error .invalidUser
  else
    let id : ID := { trustDomain := td, kind := .user, tenant := "", unit := "", name := user }
    if id.toString.toUTF8.size > maxIDLen then
      .error .invalidSyntax
    else
      .ok id

def newUnit (td tenant unit : String) : Except Error ID :=
  if !isTrustDomainBytes td.toUTF8.toList then
    .error .invalidTrustDomain
  else if !isTenantBytes tenant.toUTF8.toList then
    .error .invalidTenant
  else if !isUnitBytes unit.toUTF8.toList then
    .error .invalidUnit
  else
    let id : ID := { trustDomain := td, kind := .unit, tenant := tenant, unit := unit, name := "" }
    if id.toString.toUTF8.size > maxIDLen then
      .error .invalidSyntax
    else
      .ok id

def parse (raw expectedTD : String) : Except Error ID :=
  let expectedBytes := expectedTD.toUTF8.toList
  if !isTrustDomainBytes expectedBytes then
    .error .invalidTrustDomain
  else
    let rawBytes := raw.toUTF8.toList
    if rawBytes.length > maxIDLen then
      .error .invalidSyntax
    else
      match stripPrefixBytes schemePrefixBytes rawBytes with
      | none => .error .invalidSyntax
      | some rest =>
        let (tdBytes, optAfterSlash) := splitFirstByteAux 47 [] rest
        if !isTrustDomainBytes tdBytes then
          .error .invalidSyntax
        else
          let segsOpt : Option (List (List UInt8)) :=
            match optAfterSlash with
            | none => some []
            | some afterSlash =>
              let segs := splitByte 47 afterSlash
              if segs.all isValidPathSegment then some segs else none
          match segsOpt with
          | none => .error .invalidSyntax
          | some segs =>
            if tdBytes != expectedBytes then
              .error .foreignTrustDomain
            else
              match segs with
              | [s0, s1] =>
                if s0 == gateLiteralBytes then
                  if !isLabelBytes s1 then
                    .error .invalidGate
                  else
                    .ok { trustDomain := expectedTD, kind := .gate, tenant := "", unit := "", name := asciiBytesToString s1 }
                else if s0 == controllerLiteralBytes then
                  if !isLabelBytes s1 || isReservedControllerBytes s1 then
                    .error .invalidController
                  else
                    .ok { trustDomain := expectedTD, kind := .controller, tenant := "", unit := "", name := asciiBytesToString s1 }
                else if s0 == schedulerLiteralBytes then
                  if !isLabelBytes s1 then
                    .error .invalidScheduler
                  else
                    .ok { trustDomain := expectedTD, kind := .scheduler, tenant := "", unit := "", name := asciiBytesToString s1 }
                else if s0 == liveLiteralBytes then
                  if !isLabelBytes s1 then
                    .error .invalidLive
                  else
                    .ok { trustDomain := expectedTD, kind := .live, tenant := "", unit := "", name := asciiBytesToString s1 }
                else if s0 == nodeLiteralBytes then
                  if !isLabelBytes s1 then
                    .error .invalidNode
                  else
                    .ok { trustDomain := expectedTD, kind := .node, tenant := "", unit := "", name := asciiBytesToString s1 }
                else if s0 == userLiteralBytes then
                  if !isSubdomainBytes s1 then
                    .error .invalidUser
                  else
                    .ok { trustDomain := expectedTD, kind := .user, tenant := "", unit := "", name := asciiBytesToString s1 }
                else
                  .error .unknownKind
              | [s0, s1, s2, s3] =>
                if s0 != tenantLiteralBytes || s2 != unitLiteralBytes then
                  .error .unknownKind
                else if !isTenantBytes s1 then
                  .error .invalidTenant
                else if !isUnitBytes s3 then
                  .error .invalidUnit
                else
                  .ok {
                    trustDomain := expectedTD
                    kind := .unit
                    tenant := asciiBytesToString s1
                    unit := asciiBytesToString s3
                    name := ""
                  }
              | _ => .error .unknownKind

def fromPrincipal (p : Principal) (expectedTD : String) : Except Error ID :=
  if !isTrustDomainBytes expectedTD.toUTF8.toList then
    .error .invalidTrustDomain
  else if p.type.isEmpty || p.id.isEmpty then
    .error .invalidPrincipal
  else if !isKnownPrincipalType p.type then
    .error .unknownKind
  else
    match parse p.id expectedTD with
    | .error e => .error e
    | .ok id =>
      if id.toPrincipal == p then
        .ok id
      else
        .error .invalidPrincipal

def checkTenant (id : ID) (targetTenant : String) : Except Error Unit :=
  if id.isZero then
    .error .invalidPrincipal
  else if !isTenantBytes targetTenant.toUTF8.toList then
    .error .invalidTenant
  else if id.isTenantScoped && id.tenant != targetTenant then
    .error .tenantMismatch
  else
    .ok ()

private def hasPrefix (s p : String) : Bool :=
  (stripPrefixBytes p.toUTF8.toList s.toUTF8.toList).isSome

def isReservedPrincipalType (typ : String) : Bool :=
  hasPrefix typ nayutarNamespacePrefix && typ != principalTypeUnit && typ != principalTypeUser

def isReservedActorPrefix (actor : String) : Bool :=
  hasPrefix actor actorPrefixSPIFFE ||
  hasPrefix actor actorPrefixController ||
  hasPrefix actor actorPrefixNode ||
  hasPrefix actor actorPrefixUser ||
  hasPrefix actor actorPrefixSystem ||
  hasPrefix actor actorPrefixExternal

def validateUserFieldManager (fm : String) : Except Error Unit :=
  if isLabelBytes fm.toUTF8.toList then
    .ok ()
  else
    .error .invalidUser

def ID.userActorID (id : ID) (fieldManager : String) : Except Error String :=
  if id.isZero || id.kind != .user then
    .error .invalidPrincipal
  else if fieldManager.isEmpty then
    .ok s!"{actorPrefixUser}{id.name}"
  else
    match validateUserFieldManager fieldManager with
    | .error e => .error e
    | .ok () => .ok s!"{actorPrefixUser}{id.name}/{fieldManager}"

private def validatePrincipalPartBytes (bs : List UInt8) : Bool :=
  !bs.isEmpty &&
  bs.all (fun b => decide (b.toNat > 0x1F) && b != 0x7F && b != 0x23) &&
  bs.any (fun b => b != 0x20)

private def isSPIFFEPrincipalPath (p : Principal) : Bool :=
  isKnownPrincipalType p.type && (p.type != principalTypeUser || hasPrefix p.id actorPrefixSPIFFE)

private def externalActorID (p : Principal) : Except Error String :=
  let actor := s!"{actorPrefixExternal}{p.type.toUTF8.size}:{p.type}:{p.id}"
  if actor.toUTF8.size > maxActorIDLen then
    .error .invalidPrincipal
  else
    .ok actor

private def containsHash (s : String) : Bool :=
  s.toUTF8.toList.any (fun b => b == 0x23)

def defaultActorID (p : Principal) (expectedTD : String) : Except Error String :=
  if hasPrefix p.type nayutarNamespacePrefix && !isKnownPrincipalType p.type then
    .error .unknownKind
  else if p.type.isEmpty && p.id.isEmpty then
    .ok anonymousActorID
  else if p.type.isEmpty || p.id.isEmpty then
    .error .invalidPrincipal
  else if !validatePrincipalPartBytes p.type.toUTF8.toList || !validatePrincipalPartBytes p.id.toUTF8.toList then
    .error .invalidPrincipal
  else if p.type != principalTypeUnit && hasPrefix (p.type ++ ":" ++ p.id) actorPrefixSPIFFE then
    .error .invalidPrincipal
  else if isSPIFFEPrincipalPath p then
    match fromPrincipal p expectedTD with
    | .error e => .error e
    | .ok id =>
      let actor := id.actorID
      if actor.isEmpty then
        .error .noActorID
      else
        .ok actor
  else
    externalActorID p

def validateActorBinding (p : Principal) (expectedTD actor : String) : Except Error Unit :=
  if hasPrefix p.type nayutarNamespacePrefix && !isKnownPrincipalType p.type then
    .error .unknownKind
  else if p.type.isEmpty && p.id.isEmpty then
    if actor == anonymousActorID then
      .ok ()
    else
      .error .actorMismatch
  else if p.type.isEmpty || p.id.isEmpty then
    .error .invalidPrincipal
  else if !validatePrincipalPartBytes p.type.toUTF8.toList || !validatePrincipalPartBytes p.id.toUTF8.toList then
    .error .invalidPrincipal
  else if p.type != principalTypeUnit && hasPrefix (p.type ++ ":" ++ p.id) actorPrefixSPIFFE then
    .error .invalidPrincipal
  else if isSPIFFEPrincipalPath p then
    match fromPrincipal p expectedTD with
    | .error e => .error e
    | .ok id =>
      let base := id.actorID
      if base.isEmpty then
        .error .noActorID
      else if actor.toUTF8.size > maxActorIDLen || containsHash actor then
        .error .actorMismatch
      else if id.kind == .user then
        if actor == base then
          .ok ()
        else
          match stripPrefixBytes (base ++ "/").toUTF8.toList actor.toUTF8.toList with
          | some fmBytes =>
            if isLabelBytes fmBytes then .ok () else .error .actorMismatch
          | none => .error .actorMismatch
      else if actor == base then
        .ok ()
      else
        .error .actorMismatch
  else
    match externalActorID p with
    | .error e => .error e
    | .ok want =>
      if actor.toUTF8.size > maxActorIDLen || containsHash actor || actor != want then
        .error .actorMismatch
      else
        .ok ()

end Nayutar.Identity
