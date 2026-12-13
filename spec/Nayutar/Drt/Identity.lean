import Lean.Data.Json
import Nayutar.Identity

set_option autoImplicit false

open Lean
open Nayutar.Identity

namespace Nayutar.Drt.Identity

inductive Op where
  | parseTrustDomain (raw : String)
  | newGate (td name : String)
  | newController (td name : String)
  | newScheduler (td name : String)
  | newLive (td name : String)
  | newNode (td name : String)
  | newUser (td name : String)
  | newUnit (td tenant unit : String)
  | parse (raw expectedTD : String)
  | fromPrincipal (pType pID expectedTD : String)
  | checkTenant (zero : Bool) (kind td tenant unit name targetTenant : String)
  | defaultActorID (pType pID expectedTD : String)
  | userActorID (zero : Bool) (kind td tenant unit name fieldManager : String)
  | validateActorBinding (pType pID expectedTD actor : String)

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
    | "new_gate" =>
      pure (.newGate (← str j "td") (← str j "name"))
    | "new_controller" =>
      pure (.newController (← str j "td") (← str j "name"))
    | "new_scheduler" =>
      pure (.newScheduler (← str j "td") (← str j "name"))
    | "new_live" =>
      pure (.newLive (← str j "td") (← str j "name"))
    | "new_node" =>
      pure (.newNode (← str j "td") (← str j "name"))
    | "new_user" =>
      pure (.newUser (← str j "td") (← str j "name"))
    | "new_unit" =>
      pure (.newUnit (← str j "td") (← str j "tenant") (← str j "unit"))
    | "parse" =>
      pure (.parse (← str j "raw") (← str j "expected_td"))
    | "from_principal" =>
      pure (.fromPrincipal (← str j "principal_type") (← str j "principal_id") (← str j "expected_td"))
    | "check_tenant" =>
      pure (.checkTenant (← bool j "zero") (← str j "kind") (← str j "td") (← str j "tenant") (← str j "unit") (← str j "name") (← str j "target_tenant"))
    | "default_actor_id" =>
      pure (.defaultActorID (← str j "principal_type") (← str j "principal_id") (← str j "expected_td"))
    | "user_actor_id" =>
      pure (.userActorID (← bool j "zero") (← str j "kind") (← str j "td") (← str j "tenant") (← str j "unit") (← str j "name") (← str j "field_manager"))
    | "validate_actor_binding" =>
      pure (.validateActorBinding (← str j "principal_type") (← str j "principal_id") (← str j "expected_td") (← str j "actor"))
    | other =>
      throw s!"unknown op: {other}"
  return { id := id, op := op }

private def resultJson
    (id : Nat)
    (ok : Bool)
    (errCode : String)
    (td kind tenant unit inst ctrl sched node user path canonical actorID pType pID : String)
    (tenantScoped : Bool) : Json :=
  Json.mkObj [
    ("id", toJson id),
    ("ok", toJson ok),
    ("error", toJson errCode),
    ("trust_domain", toJson td),
    ("kind", toJson kind),
    ("tenant", toJson tenant),
    ("unit", toJson unit),
    ("instance", toJson inst),
    ("controller", toJson ctrl),
    ("scheduler", toJson sched),
    ("node", toJson node),
    ("user", toJson user),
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
    id.instanceName
    id.controllerName
    id.schedulerName
    id.nodeName
    id.userName
    id.path
    id.toString
    id.actorID
    p.type
    p.id
    id.isTenantScoped

private def errJson (caseID : Nat) (e : Error) : Json :=
  resultJson caseID false e.code "" "" "" "" "" "" "" "" "" "" "" "" "" "" false

private def buildIDForCheck (kind td tenant unit name : String) : Except Error ID :=
  match kind with
  | "gate" => newGate td name
  | "controller" => newController td name
  | "scheduler" => newScheduler td name
  | "live" => newLive td name
  | "node" => newNode td name
  | "user" => newUser td name
  | "unit" => newUnit td tenant unit
  | _ => .error .unknownKind

def caseToJson (c : Case) : Json :=
  match c.op with
  | .parseTrustDomain raw =>
    match parseTrustDomain raw with
    | .ok td => resultJson c.id true "" td "" "" "" "" "" "" "" "" "" "" "" "" "" false
    | .error e => errJson c.id e
  | .newGate td name =>
    match newGate td name with
    | .ok id => okIDJson c.id id
    | .error e => errJson c.id e
  | .newController td name =>
    match newController td name with
    | .ok id => okIDJson c.id id
    | .error e => errJson c.id e
  | .newScheduler td name =>
    match newScheduler td name with
    | .ok id => okIDJson c.id id
    | .error e => errJson c.id e
  | .newLive td name =>
    match newLive td name with
    | .ok id => okIDJson c.id id
    | .error e => errJson c.id e
  | .newNode td name =>
    match newNode td name with
    | .ok id => okIDJson c.id id
    | .error e => errJson c.id e
  | .newUser td name =>
    match newUser td name with
    | .ok id => okIDJson c.id id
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
  | .checkTenant zero kind td tenant unit name targetTenant =>
    if zero then
      match checkTenant zeroID targetTenant with
      | .ok () => resultJson c.id true "" "" "" "" "" "" "" "" "" "" "" "" "" "" "" false
      | .error e => errJson c.id e
    else
      match buildIDForCheck kind td tenant unit name with
      | .error e => errJson c.id e
      | .ok id =>
        match checkTenant id targetTenant with
        | .ok () => resultJson c.id true "" "" "" "" "" "" "" "" "" "" "" "" "" "" "" false
        | .error e => errJson c.id e
  | .defaultActorID pType pID expectedTD =>
    match defaultActorID { type := pType, id := pID } expectedTD with
    | .ok actor => resultJson c.id true "" "" "" "" "" "" "" "" "" "" "" "" actor "" "" false
    | .error e => errJson c.id e
  | .userActorID zero kind td tenant unit name fieldManager =>
    if zero then
      match zeroID.userActorID fieldManager with
      | .ok actor => resultJson c.id true "" "" "" "" "" "" "" "" "" "" "" "" actor "" "" false
      | .error e => errJson c.id e
    else
      match buildIDForCheck kind td tenant unit name with
      | .error e => errJson c.id e
      | .ok id =>
        match id.userActorID fieldManager with
        | .ok actor => resultJson c.id true "" "" "" "" "" "" "" "" "" "" "" "" actor "" "" false
        | .error e => errJson c.id e
  | .validateActorBinding pType pID expectedTD actor =>
    match validateActorBinding { type := pType, id := pID } expectedTD actor with
    | .ok () => resultJson c.id true "" "" "" "" "" "" "" "" "" "" "" "" "" "" "" false
    | .error e => errJson c.id e

end Nayutar.Drt.Identity
