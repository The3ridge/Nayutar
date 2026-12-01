import Lean.Data.Json
import Nayutar.K8sMap

set_option autoImplicit false

open Lean
open Nayutar.Envelope (Value Values Fields)
open Nayutar.K8sMap

namespace Nayutar.Drt.K8sMap

inductive Op where
  | toKRM (tenant : String) (doc : Value)
  | fromKRM (mode : Nayutar.K8sMap.Mode) (krm : KrmValue)

structure Case where
  id : Nat
  op : Op

private def str (j : Json) (field : String) : Except String String := do
  (← j.getObjVal? field).getStr?

private def nat (j : Json) (field : String) : Except String Nat := do
  (← j.getObjVal? field).getNat?

private def parseDigits (cs : List Char) (acc : Nat) : Except String Nat :=
  match cs with
  | [] => pure acc
  | c :: rest =>
    if '0' <= c && c <= '9' then
      parseDigits rest (acc * 10 + (c.toNat - '0'.toNat))
    else
      throw s!"invalid integer digit: {c}"

private def parseIntStr (s : String) : Except String Int :=
  match s.toList with
  | [] => throw "empty integer"
  | ['-'] => throw "empty integer"
  | '-' :: rest => do
    let n ← parseDigits rest 0
    return -(Int.ofNat n)
  | cs => do
    let n ← parseDigits cs 0
    return Int.ofNat n

private def listToFields : List (String × Value) → Fields
  | [] => .nil
  | (k, v) :: rest => .cons k v (listToFields rest)

private def listToKrmFields : List (String × KrmValue) → KrmFields
  | [] => .nil
  | (k, v) :: rest => .cons k v (listToKrmFields rest)

private partial def parseValue (j : Json) : Except String Value :=
  match j.getObjVal? "s" with
  | .ok v => do
    let s ← v.getStr?
    return .str s
  | .error _ =>
  match j.getObjVal? "i" with
  | .ok v => do
    let s ← v.getStr?
    let n ← parseIntStr s
    return .int n
  | .error _ =>
  match j.getObjVal? "d" with
  | .ok v => do
    let s ← v.getStr?
    return .dec s
  | .error _ =>
  match j.getObjVal? "b" with
  | .ok v => do
    let b ← v.getBool?
    return .bool b
  | .error _ =>
  match j.getObjVal? "e" with
  | .ok v => do
    let name ← v.getStr?
    return .enum name
  | .error _ =>
  match j.getObjVal? "q" with
  | .ok v => do
    let arr ← v.getArr?
    match arr.toList with
    | [nJson, uJson] =>
      let n ← nJson.getStr?
      let u ← uJson.getStr?
      return .qty n u
    | _ => throw "qty must be a 2-element array"
  | .error _ =>
  match j.getObjVal? "r" with
  | .ok v => do
    let arr ← v.getArr?
    let segs ← arr.toList.mapM (fun elem => elem.getStr?)
    return .ref segs
  | .error _ =>
  match j.getObjVal? "l" with
  | .ok v => do
    let arr ← v.getArr?
    let items ← arr.toList.mapM parseValue
    return .list (listToValues items)
  | .error _ =>
  match j.getObjVal? "o" with
  | .ok v => do
    let arr ← v.getArr?
    let fields ← arr.toList.mapM fun elem => do
      let pair ← elem.getArr?
      match pair.toList with
      | [kJson, vJson] =>
        let k ← kJson.getStr?
        let val ← parseValue vJson
        return (k, val)
      | _ => throw "record field must be a 2-element array"
    return .record (listToFields fields)
  | .error _ =>
    throw "invalid value: expected object with one of s, i, d, b, e, q, r, l, o"

private partial def parseKrmValue (j : Json) : Except String KrmValue :=
  match j.getObjVal? "null" with
  | .ok v => do
    let b ← v.getBool?
    if b then return .null else throw "null tag must be true"
  | .error _ =>
  match j.getObjVal? "b" with
  | .ok v => do
    let b ← v.getBool?
    return .bool b
  | .error _ =>
  match j.getObjVal? "i" with
  | .ok v => do
    let s ← v.getStr?
    let n ← parseIntStr s
    return .int n
  | .error _ =>
  match j.getObjVal? "s" with
  | .ok v => do
    let s ← v.getStr?
    return .str s
  | .error _ =>
  match j.getObjVal? "a" with
  | .ok v => do
    let arr ← v.getArr?
    let items ← arr.toList.mapM parseKrmValue
    return .arr (listToKrmArray items)
  | .error _ =>
  match j.getObjVal? "o" with
  | .ok v => do
    let arr ← v.getArr?
    let fields ← arr.toList.mapM fun elem => do
      let pair ← elem.getArr?
      match pair.toList with
      | [kJson, vJson] =>
        let k ← kJson.getStr?
        let val ← parseKrmValue vJson
        return (k, val)
      | _ => throw "krm object field must be a 2-element array"
    return .obj (listToKrmFields fields)
  | .error _ =>
    throw "invalid krm value: expected object with one of null, b, i, s, a, o"

private def parseMode : String → Except String Nayutar.K8sMap.Mode
  | "strict" => pure .strict
  | "oracleProject" => pure .oracleProject
  | other => throw s!"unknown mode: {other}"

def parseCase (line : String) : Except String Case := do
  let j ← Json.parse line
  let id ← nat j "id"
  let op ← match ← str j "op" with
    | "toKRM" => do
      let tenant ← str j "tenant"
      let doc ← parseValue (← j.getObjVal? "doc")
      pure (.toKRM tenant doc)
    | "fromKRM" => do
      let mode ← parseMode (← str j "mode")
      let krm ← parseKrmValue (← j.getObjVal? "krm")
      pure (.fromKRM mode krm)
    | other => throw s!"unknown op: {other}"
  return { id := id, op := op }

private def errName : Nayutar.K8sMap.Error → String
  | .malformed => "malformed"
  | .unsupportedKind => "unsupportedKind"
  | .unsupportedFeature => "unsupportedFeature"
  | .tenantBoundary => "tenantBoundary"
  | .refTarget => "refTarget"

mutual
  private def valueToJson : Value → Json
    | .str s => Json.mkObj [("s", toJson s)]
    | .int i => Json.mkObj [("i", toJson (toString i))]
    | .dec s => Json.mkObj [("d", toJson s)]
    | .bool b => Json.mkObj [("b", toJson b)]
    | .enum name => Json.mkObj [("e", toJson name)]
    | .qty number unit => Json.mkObj [("q", Json.arr #[toJson number, toJson unit])]
    | .ref segs => Json.mkObj [("r", Json.arr (segs.map toJson).toArray)]
    | .list items => Json.mkObj [("l", Json.arr (valuesToJsonList items).toArray)]
    | .record fields => Json.mkObj [("o", Json.arr (fieldsToJsonList fields).toArray)]

  private def valuesToJsonList : Values → List Json
    | .nil => []
    | .cons head tail => valueToJson head :: valuesToJsonList tail

  private def fieldsToJsonList : Fields → List Json
    | .nil => []
    | .cons k v tail => Json.arr #[toJson k, valueToJson v] :: fieldsToJsonList tail
end

mutual
  private def krmValueToJson : KrmValue → Json
    | .null => Json.mkObj [("null", toJson true)]
    | .bool b => Json.mkObj [("b", toJson b)]
    | .int i => Json.mkObj [("i", toJson (toString i))]
    | .str s => Json.mkObj [("s", toJson s)]
    | .arr items => Json.mkObj [("a", Json.arr (krmArrayToJsonList items).toArray)]
    | .obj fields => Json.mkObj [("o", Json.arr (krmFieldsToJsonList fields).toArray)]

  private def krmArrayToJsonList : KrmArray → List Json
    | .nil => []
    | .cons head tail => krmValueToJson head :: krmArrayToJsonList tail

  private def krmFieldsToJsonList : KrmFields → List Json
    | .nil => []
    | .cons k v tail => Json.arr #[toJson k, krmValueToJson v] :: krmFieldsToJsonList tail
end

private def errToJson (id : Nat) (err : Nayutar.K8sMap.Error) : Json :=
  Json.mkObj [
    ("id", toJson id),
    ("ok", toJson false),
    ("err", toJson (errName err))
  ]

def caseToJson (c : Case) : Json :=
  match c.op with
  | .toKRM tenant doc =>
    match Nayutar.K8sMap.toKRM tenant doc with
    | .error err => errToJson c.id err
    | .ok res =>
      let baseJson : Json := match res.baseline with
        | none => Json.null
        | some b => krmValueToJson b
      Json.mkObj [
        ("id", toJson c.id),
        ("ok", toJson true),
        ("primary", krmValueToJson res.primary),
        ("baseline", baseJson)
      ]
  | .fromKRM mode krm =>
    match Nayutar.K8sMap.fromKRM mode krm with
    | .error err => errToJson c.id err
    | .ok res =>
      Json.mkObj [
        ("id", toJson c.id),
        ("ok", toJson true),
        ("tenant", toJson res.tenant),
        ("doc", valueToJson res.doc),
        ("droppedFields", Json.arr (res.droppedFields.map toJson).toArray)
      ]

end Nayutar.Drt.K8sMap
