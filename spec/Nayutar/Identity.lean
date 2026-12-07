set_option autoImplicit false

namespace Nayutar.Identity

def scheme : String := "spiffe"
def maxIDLen : Nat := 2048
def maxTrustDomainLen : Nat := 255
def minUnitIDLen : Nat := 26
def maxUnitIDLen : Nat := 594
def principalTypeUnit : String := "Nayutar::Unit"
def entityTypeTenant : String := "Nayutar::Tenant"

inductive Error where
  | invalidTrustDomain
  | invalidSyntax
  | foreignTrustDomain
  | unknownKind
  | invalidTenant
  | invalidUnit
  | invalidPrincipal
  | tenantMismatch
  deriving Repr, DecidableEq

def Error.code : Error → String
  | .invalidTrustDomain => "invalid_trust_domain"
  | .invalidSyntax => "invalid_syntax"
  | .foreignTrustDomain => "foreign_trust_domain"
  | .unknownKind => "unknown_kind"
  | .invalidTenant => "invalid_tenant"
  | .invalidUnit => "invalid_unit"
  | .invalidPrincipal => "invalid_principal"
  | .tenantMismatch => "tenant_mismatch"

inductive Kind where
  | unknown
  | unit
  deriving Repr, DecidableEq

def Kind.toString : Kind → String
  | .unit => "unit"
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
  deriving Repr, DecidableEq

def zeroID : ID :=
  { trustDomain := "", kind := .unknown, tenant := "", unit := "" }

def ID.isZero (id : ID) : Bool :=
  id.kind == .unknown || id.trustDomain.isEmpty

def ID.path (id : ID) : String :=
  if !id.isZero && id.kind == .unit then
    s!"/tenant/{id.tenant}/unit/{id.unit}"
  else
    ""

def ID.toString (id : ID) : String :=
  if !id.isZero && id.kind == .unit then
    s!"{scheme}://{id.trustDomain}{id.path}"
  else
    ""

def ID.actorID (id : ID) : String :=
  id.toString

def ID.toPrincipal (id : ID) : Principal :=
  if !id.isZero && id.kind == .unit then
    { type := principalTypeUnit, id := id.toString }
  else
    { type := "", id := "" }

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

private def isUnitBytes (bs : List UInt8) : Bool :=
  decide (1 ≤ bs.length ∧ bs.length ≤ 253) && (splitByte 46 bs).all isElementBytes

private def schemePrefixBytes : List UInt8 :=
  (scheme ++ "://").toUTF8.toList

private def tenantLiteralBytes : List UInt8 :=
  "tenant".toUTF8.toList

private def unitLiteralBytes : List UInt8 :=
  "unit".toUTF8.toList

private def isValidPathSegment (seg : List UInt8) : Bool :=
  !seg.isEmpty && seg != [46] && seg != [46, 46] && seg.all isPathSegmentByte

def parseTrustDomain (raw : String) : Except Error String :=
  if isTrustDomainBytes raw.toUTF8.toList then
    .ok raw
  else
    .error .invalidTrustDomain

def newUnit (td tenant unit : String) : Except Error ID :=
  if !isTrustDomainBytes td.toUTF8.toList then
    .error .invalidTrustDomain
  else if !isTenantBytes tenant.toUTF8.toList then
    .error .invalidTenant
  else if !isUnitBytes unit.toUTF8.toList then
    .error .invalidUnit
  else
    let id : ID := { trustDomain := td, kind := .unit, tenant := tenant, unit := unit }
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
                  }
              | _ => .error .unknownKind

def fromPrincipal (p : Principal) (expectedTD : String) : Except Error ID :=
  if !isTrustDomainBytes expectedTD.toUTF8.toList then
    .error .invalidTrustDomain
  else if p.type.isEmpty || p.id.isEmpty then
    .error .invalidPrincipal
  else if p.type != principalTypeUnit then
    .error .unknownKind
  else
    parse p.id expectedTD

def checkTenant (id : ID) (targetTenant : String) : Except Error Unit :=
  if id.isZero then
    .error .invalidPrincipal
  else if !isTenantBytes targetTenant.toUTF8.toList then
    .error .invalidTenant
  else if id.isTenantScoped && id.tenant != targetTenant then
    .error .tenantMismatch
  else
    .ok ()

end Nayutar.Identity
