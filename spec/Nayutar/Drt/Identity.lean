import Lean.Data.Json
import Nayutar.Identity

set_option autoImplicit false

open Lean
open Nayutar.Identity

namespace Nayutar.Drt.Identity

inductive Op where
  | parseTrustDomain (raw : String)
  | newUnit (td tenant unit : String)
  | parse (raw expectedTD : String)
  | fromPrincipal (pType pID expectedTD : String)
  | checkTenant (zero : Bool) (td tenant unit targetTenant : String)

structure Case where
  id : Nat
  op : Op

private def str (j : Json) (field : String) : Except String String := do
  (← j.getObjVal? field).getStr?

private def nat (j : Json) (field : String) : Except String Nat := do
  (← j.getObjVal? field).getNat?

private def bool (j : Json) (field : String) : Except String Bool := do
  (← j.getObjVal? field).getBool?

def parseCase (line : String) : Except String Case := do
  let j ← Json.parse line
  let id ← nat j "id"
  let op ← match ← str j "op" with
    | "parse_trust_domain" =>
      pure (.parseTrustDomain (← str j "raw"))
    | "new_unit" =>
      pure (.newUnit (← str j "td") (← str j "tenant") (← str j "unit"))
    | "parse" =>
      pure (.parse (← str j "raw") (← str j "expected_td"))
    | "from_principal" =>
      pure (.fromPrincipal (← str j "principal_type") (← str j "principal_id") (← str j "expected_td"))
    | "check_tenant" =>
      pure (.checkTenant (← bool j "zero") (← str j "td") (← str j "tenant") (← str j "unit") (← str j "target_tenant"))
    | other =>
      throw s!"unknown op: {other}"
  return { id := id, op := op }

private def resultJson
    (id : Nat)
    (ok : Bool)
    (errCode : String)
    (td kind tenant unit path canonical actorID pType pID : String)
    (tenantScoped : Bool) : Json :=
  Json.mkObj [
    ("id", toJson id),
    ("ok", toJson ok),
    ("error", toJson errCode),
    ("trust_domain", toJson td),
    ("kind", toJson kind),
    ("tenant", toJson tenant),
    ("unit", toJson unit),
    ("path", toJson path),
    ("canonical", toJson canonical),
    ("actor_id", toJson actorID),
    ("principal_type", toJson pType),
    ("principal_id", toJson pID),
    ("tenant_scoped", toJson tenantScoped)
  ]

private def okIDJson (caseID : Nat) (id : ID) : Json :=
  let p := id.toPrincipal
  resultJson caseID true ""
    id.trustDomain
    id.kind.toString
    id.tenant
    id.unit
    id.path
    id.toString
    id.actorID
    p.type
    p.id
    id.isTenantScoped

private def errJson (caseID : Nat) (e : Error) : Json :=
  resultJson caseID false e.code "" "" "" "" "" "" "" "" "" false

def caseToJson (c : Case) : Json :=
  match c.op with
  | .parseTrustDomain raw =>
    match parseTrustDomain raw with
    | .ok td => resultJson c.id true "" td "" "" "" "" "" "" "" "" false
    | .error e => errJson c.id e
  | .newUnit td tenant unit =>
    match newUnit td tenant unit with
    | .ok id => okIDJson c.id id
    | .error e => errJson c.id e
  | .parse raw expectedTD =>
    match parse raw expectedTD with
    | .ok id => okIDJson c.id id
    | .error e => errJson c.id e
  | .fromPrincipal pType pID expectedTD =>
    match fromPrincipal { type := pType, id := pID } expectedTD with
    | .ok id => okIDJson c.id id
    | .error e => errJson c.id e
  | .checkTenant zero td tenant unit targetTenant =>
    if zero then
      match checkTenant zeroID targetTenant with
      | .ok () => resultJson c.id true "" "" "" "" "" "" "" "" "" "" false
      | .error e => errJson c.id e
    else
      match newUnit td tenant unit with
      | .error e => errJson c.id e
      | .ok id =>
        match checkTenant id targetTenant with
        | .ok () => resultJson c.id true "" "" "" "" "" "" "" "" "" "" false
        | .error e => errJson c.id e

end Nayutar.Drt.Identity
