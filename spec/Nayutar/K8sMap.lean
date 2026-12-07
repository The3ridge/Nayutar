import Nayutar.Keyspace
import Nayutar.Envelope
import Nayutar.Refs
import Nayutar.OrderedSet
import Nayutar.Netpol

set_option autoImplicit false

namespace Nayutar.K8sMap

open Nayutar.Envelope (Value Values Fields)

/-! ### KRM plain-JSON tree -/

mutual
/-- Plain Kubernetes JSON tree mirroring `Envelope.Value` for structural recursion and proofs. -/
inductive KrmValue where
  | null
  | bool (b : Bool)
  | int (i : Int)
  | str (s : String)
  | arr (items : KrmArray)
  | obj (fields : KrmFields)
inductive KrmArray where
  | nil
  | cons (head : KrmValue) (tail : KrmArray)
inductive KrmFields where
  | nil
  | cons (key : String) (value : KrmValue) (tail : KrmFields)
end

/-- Value of the first field named `key` in `KrmFields`. -/
def KrmFields.get : KrmFields → String → Option KrmValue
  | .nil, _ => none
  | .cons k v rest, key => if k = key then some v else rest.get key

def KrmFields.length : KrmFields → Nat
  | .nil => 0
  | .cons _ _ rest => rest.length + 1

def KrmFields.keysDistinct : KrmFields → Bool
  | .nil => true
  | .cons k _ rest => (rest.get k).isNone && rest.keysDistinct

mutual
/-- Field-order-insensitive KRM structural equality (arrays preserve order). -/
def KrmValue.eqv : KrmValue → KrmValue → Bool
  | .null, .null => true
  | .bool a, .bool b => a == b
  | .int a, .int b => a == b
  | .str a, .str b => a == b
  | .arr as, .arr bs => KrmArray.eqv as bs
  | .obj as, .obj bs => as.length == bs.length && KrmFields.within as bs
  | _, _ => false

def KrmArray.eqv : KrmArray → KrmArray → Bool
  | .nil, .nil => true
  | .cons a as, .cons b bs => KrmValue.eqv a b && KrmArray.eqv as bs
  | _, _ => false

def KrmFields.within : KrmFields → KrmFields → Bool
  | .nil, _ => true
  | .cons k v rest, bs =>
    (match bs.get k with
      | some w => KrmValue.eqv v w
      | none => false) && KrmFields.within rest bs
end

mutual
/-- No object at any depth names a key twice. -/
def KrmValue.unique : KrmValue → Bool
  | .arr items => KrmArray.unique items
  | .obj fs => fs.keysDistinct && KrmFields.unique fs
  | _ => true

def KrmArray.unique : KrmArray → Bool
  | .nil => true
  | .cons v vs => KrmValue.unique v && KrmArray.unique vs

def KrmFields.unique : KrmFields → Bool
  | .nil => true
  | .cons _ v rest => KrmValue.unique v && KrmFields.unique rest
end

def KrmFields.strip : KrmFields → String → KrmFields
  | .nil, _ => .nil
  | .cons k v rest, target =>
    if k = target then rest.strip target
    else .cons k v (rest.strip target)

def optKrm (k : String) (v : Option KrmValue) (rest : KrmFields) : KrmFields :=
  match v with
  | some x => .cons k x rest
  | none => rest

def listToKrmArray : List KrmValue → KrmArray
  | [] => .nil
  | v :: vs => .cons v (listToKrmArray vs)

def krmArrayToList : KrmArray → List KrmValue
  | .nil => []
  | .cons v vs => v :: krmArrayToList vs

def listToValues : List Value → Values
  | [] => .nil
  | v :: vs => .cons v (listToValues vs)

def valuesToList : Values → List Value
  | .nil => []
  | .cons v vs => v :: valuesToList vs

/-! ### Canonical key-sorting for field-order invariance -/

def insertFieldSorted (k : String) (v : Value) : Fields → Fields
  | .nil => .cons k v .nil
  | .cons k' v' rest =>
    if Nayutar.Netpol.strLt k k' then .cons k v (.cons k' v' rest)
    else .cons k' v' (insertFieldSorted k v rest)

mutual
def canonValue : Value → Value
  | .list vs => .list (canonValues vs)
  | .record fs => .record (canonFields fs)
  | v => v

def canonValues : Values → Values
  | .nil => .nil
  | .cons v vs => .cons (canonValue v) (canonValues vs)

def canonFields : Fields → Fields
  | .nil => .nil
  | .cons k v rest => insertFieldSorted k (canonValue v) (canonFields rest)
end

def insertKrmSorted (k : String) (v : KrmValue) : KrmFields → KrmFields
  | .nil => .cons k v .nil
  | .cons k' v' rest =>
    if Nayutar.Netpol.strLt k k' then .cons k v (.cons k' v' rest)
    else .cons k' v' (insertKrmSorted k v rest)

mutual
def canonKrm : KrmValue → KrmValue
  | .arr items => .arr (canonKrmArray items)
  | .obj fs => .obj (canonKrmFields fs)
  | v => v

def canonKrmArray : KrmArray → KrmArray
  | .nil => .nil
  | .cons v vs => .cons (canonKrm v) (canonKrmArray vs)

def canonKrmFields : KrmFields → KrmFields
  | .nil => .nil
  | .cons k v rest => insertKrmSorted k (canonKrm v) (canonKrmFields rest)
end

/-! ### Modes, error classes, constants, and `krmDefaults` -/

inductive Mode where
  | strict
  | oracleProject
  deriving DecidableEq, Repr

inductive Error where
  | malformed
  | unsupportedKind
  | unsupportedFeature
  | tenantBoundary
  | refTarget
  deriving DecidableEq, Repr

inductive ResourceKind where
  | workload
  | unit
  | secret
  | configmap
  | networkpolicy
  deriving DecidableEq, Repr

structure ToKRMResult where
  primary : KrmValue
  baseline : Option KrmValue

structure FromKRMResult where
  tenant : String
  doc : Value
  droppedFields : List String

def defaultDenyPolicyName : String := "default-deny-all"
def workloadSelectorLabelKey : String := "nayutar.io/workload"
def namespaceMetadataLabel : String := "kubernetes.io/metadata.name"

/-- Kubernetes v1.37 `LabelValueMaxLength = 63` (UTF-8 bytes). -/
def krmLabelValueMaxLength : Nat := 63

/-- Kubernetes v1.37 `krmDefaults` constants. -/
def krmDefaultRestartPolicy : String := "Always"
def krmDefaultRestartEnum : String := "always"
def krmDefaultTerminationGracePeriodSeconds : Int := 30
def krmDefaultStopGraceMs : Int := 30000
def krmDefaultEnvVarValue : String := ""
def krmDefaultRuntimeClass : String := "runc"

/-- Nayutar LKAL kind schema bounds and defaults (`core/work/*.schema.lkal`, `core/netpol/kind.schema.lkal`). -/
def maxContainers : Nat := 32
def defaultRuntimeClass : String := "runc"
def maxReplicas : Int := 1000
def maxStopGraceS : Int := 3600
def maxStopGraceMs : Int := 3600000
def minStopGraceOverflowS : Int := -9223372036854775
def maxStopGraceOverflowS : Int := 9223372036854775
def defaultRestartEnum : String := "onFailure"
def defaultStopGraceMs : Int := 10000
def defaultBackoffBaseMs : Int := 1000
def defaultBackoffMaxMs : Int := 300000
def defaultBackoffResetMs : Int := 60000
def maxBackoffBaseMs : Int := 3600000
def maxBackoffMaxMs : Int := 86400000
def maxBackoffResetMs : Int := 86400000
def defaultMountType : String := "bind"
def minPort : Int := 1
def maxPort : Int := 65535

def kindGroup : ResourceKind → Option String
  | .workload => some "work.nayutar"
  | .unit => some "work.nayutar"
  | .secret => none
  | .configmap => none
  | .networkpolicy => some "net.nayutar"

def kindName : ResourceKind → String
  | .workload => "workload"
  | .unit => "unit"
  | .secret => "secret"
  | .configmap => "configmap"
  | .networkpolicy => "networkpolicy"

def kindKrmIdentity : ResourceKind → String × String
  | .workload => ("apps/v1", "ReplicaSet")
  | .unit => ("v1", "Pod")
  | .secret => ("v1", "Secret")
  | .configmap => ("v1", "ConfigMap")
  | .networkpolicy => ("networking.k8s.io/v1", "NetworkPolicy")

def lookupKrmKind (apiVersion kind : String) : Option ResourceKind :=
  if apiVersion == "apps/v1" && kind == "ReplicaSet" then some .workload
  else if apiVersion == "v1" && kind == "Pod" then some .unit
  else if apiVersion == "v1" && kind == "Secret" then some .secret
  else if apiVersion == "v1" && kind == "ConfigMap" then some .configmap
  else if apiVersion == "networking.k8s.io/v1" && kind == "NetworkPolicy" then some .networkpolicy
  else none

def lookupEnvelopeKind (group : Option String) (kind : String) : Option ResourceKind :=
  match group with
  | none =>
    if kind == "secret" then some .secret
    else if kind == "configmap" then some .configmap
    else none
  | some g =>
    if g == "work.nayutar" && kind == "workload" then some .workload
    else if g == "work.nayutar" && kind == "unit" then some .unit
    else if g == "net.nayutar" && kind == "networkpolicy" then some .networkpolicy
    else none

/-- Explicit baseline `default-deny-all` NetworkPolicy for `tenant`. -/
def defaultDenyAll (tenant : String) : KrmValue :=
  .obj (.cons "apiVersion" (.str "networking.k8s.io/v1")
    (.cons "kind" (.str "NetworkPolicy")
      (.cons "metadata" (.obj (.cons "name" (.str defaultDenyPolicyName)
        (.cons "namespace" (.str tenant) .nil)))
        (.cons "spec" (.obj (.cons "podSelector" (.obj .nil)
          (.cons "policyTypes" (.arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) .nil)))
          .nil))))

/-! ### Elementary string, integer, UTF-8, Base64, key, and CIDR helpers -/

def pushChars (cur : String) : List Char → String
  | [] => cur
  | c :: cs => pushChars (cur.push c) cs

def charsToStr (cs : List Char) : String :=
  pushChars "" cs

def digitChar : Nat → Char
  | 0 => '0' | 1 => '1' | 2 => '2' | 3 => '3' | 4 => '4'
  | 5 => '5' | 6 => '6' | 7 => '7' | 8 => '8' | _ => '9'

def charToDigit (c : Char) : Option Nat :=
  let n := c.toNat
  if decide (48 ≤ n ∧ n ≤ 57) then some (n - 48) else none

def natToDecCharsAux : Nat → Nat → List Char → List Char
  | 0, _, acc => acc
  | fuel + 1, n, acc =>
    let c := digitChar (n % 10)
    if n < 10 then c :: acc
    else natToDecCharsAux fuel (n / 10) (c :: acc)

/-- Canonical decimal string for `n < 10^20` (covers all non-negative 64-bit integers). -/
def natToDecStr (n : Nat) : String :=
  charsToStr (natToDecCharsAux 20 n [])

def posIntToStr (i : Int) : String :=
  natToDecStr i.toNat

def parseDigitsAux : List Char → Nat → Option Nat
  | [], acc => some acc
  | c :: cs, acc =>
    match charToDigit c with
    | some d => parseDigitsAux cs (acc * 10 + d)
    | none => none

/-- Parse a canonical positive int64 decimal string (`"1"`..`"9223372036854775807"`, no leading zeros). -/
def parsePosIntStr (s : String) : Option Int :=
  match s.toList with
  | [] => none
  | c :: cs =>
    match charToDigit c with
    | some d =>
      if d == 0 then none
      else
        match parseDigitsAux cs d with
        | some n =>
          let i := Int.ofNat n
          if decide (1 ≤ i ∧ i ≤ Nayutar.OrderedSet.maxInt64) then some i else none
        | none => none
    | none => none

def parseCanonNat (s : String) (maxVal : Nat) : Option Nat :=
  match s.toList with
  | [] => none
  | [c] =>
    match charToDigit c with
    | some d => if d ≤ maxVal then some d else none
    | none => none
  | c :: cs =>
    match charToDigit c with
    | some d =>
      if d == 0 then none
      else
        match parseDigitsAux cs d with
        | some n => if n ≤ maxVal then some n else none
        | none => none
    | none => none

/-- RFC 3629 UTF-8 encoding of a single Unicode scalar value into bytes (`0..255`). -/
def utf8EncodeChar (c : Char) : List Nat :=
  let n := c.toNat
  if n ≤ 0x7F then
    [n]
  else if n ≤ 0x7FF then
    [0xC0 + n / 64, 0x80 + n % 64]
  else if n ≤ 0xFFFF then
    [0xE0 + n / 4096, 0x80 + (n / 64) % 64, 0x80 + n % 64]
  else
    [0xF0 + n / 262144, 0x80 + (n / 4096) % 64, 0x80 + (n / 64) % 64, 0x80 + n % 64]

def utf8EncodeChars : List Char → List Nat
  | [] => []
  | c :: cs => utf8EncodeChar c ++ utf8EncodeChars cs

/-- UTF-8 byte length of `s`, matching Go `len(s)`. -/
def utf8ByteLen (s : String) : Nat :=
  (utf8EncodeChars s.toList).length

def isUtf8Cont (b : Nat) : Bool :=
  decide (0x80 ≤ b ∧ b ≤ 0xBF)

/-- Strict RFC 3629 UTF-8 decoder rejecting overlong sequences, surrogates, and out-of-range code points. -/
def utf8DecodeChars : List Nat → Option (List Char)
  | [] => some []
  | b0 :: rest =>
    if b0 ≤ 0x7F then
      match utf8DecodeChars rest with
      | some tl => some (Char.ofNat b0 :: tl)
      | none => none
    else if decide (0xC2 ≤ b0 ∧ b0 ≤ 0xDF) then
      match rest with
      | b1 :: tl =>
        if isUtf8Cont b1 then
          let cp := (b0 - 0xC0) * 64 + (b1 - 0x80)
          match utf8DecodeChars tl with
          | some cs => some (Char.ofNat cp :: cs)
          | none => none
        else none
      | _ => none
    else if decide (0xE0 ≤ b0 ∧ b0 ≤ 0xEF) then
      match rest with
      | b1 :: b2 :: tl =>
        if isUtf8Cont b1 && isUtf8Cont b2 then
          let cp := (b0 - 0xE0) * 4096 + (b1 - 0x80) * 64 + (b2 - 0x80)
          if decide (0x800 ≤ cp ∧ (cp < 0xD800 ∨ 0xE000 ≤ cp)) then
            match utf8DecodeChars tl with
            | some cs => some (Char.ofNat cp :: cs)
            | none => none
          else none
        else none
      | _ => none
    else if decide (0xF0 ≤ b0 ∧ b0 ≤ 0xF4) then
      match rest with
      | b1 :: b2 :: b3 :: tl =>
        if isUtf8Cont b1 && isUtf8Cont b2 && isUtf8Cont b3 then
          let cp := (b0 - 0xF0) * 262144 + (b1 - 0x80) * 4096 + (b2 - 0x80) * 64 + (b3 - 0x80)
          if decide (0x10000 ≤ cp ∧ cp ≤ 0x10FFFF) then
            match utf8DecodeChars tl with
            | some cs => some (Char.ofNat cp :: cs)
            | none => none
          else none
        else none
      | _ => none
    else none

/-- Standard RFC 4648 Base64 alphabet character for `0 ≤ n < 64`. -/
def b64Char (n : Nat) : Char :=
  if n < 26 then Char.ofNat (65 + n)
  else if n < 52 then Char.ofNat (97 + (n - 26))
  else if n < 62 then Char.ofNat (48 + (n - 52))
  else if n == 62 then '+'
  else '/'

def b64Val (c : Char) : Option Nat :=
  let n := c.toNat
  if decide (65 ≤ n ∧ n ≤ 90) then some (n - 65)
  else if decide (97 ≤ n ∧ n ≤ 122) then some (n - 97 + 26)
  else if decide (48 ≤ n ∧ n ≤ 57) then some (n - 48 + 52)
  else if c == '+' then some 62
  else if c == '/' then some 63
  else none

def b64EncodeBytes : List Nat → List Char
  | [] => []
  | [b0] => [b64Char (b0 / 4), b64Char ((b0 % 4) * 16), '=', '=']
  | [b0, b1] =>
    [b64Char (b0 / 4), b64Char ((b0 % 4) * 16 + b1 / 16), b64Char ((b1 % 16) * 4), '=']
  | b0 :: b1 :: b2 :: rest =>
    b64Char (b0 / 4) ::
    b64Char ((b0 % 4) * 16 + b1 / 16) ::
    b64Char ((b1 % 16) * 4 + b2 / 64) ::
    b64Char (b2 % 64) ::
    b64EncodeBytes rest

/-- Strict canonical RFC 4648 standard Base64 decoder (rejects whitespace, bad padding, and non-zero unused bits). -/
def b64DecodeChars : List Char → Option (List Nat)
  | [] => some []
  | [c0, c1, '=', '='] =>
    match b64Val c0, b64Val c1 with
    | some v0, some v1 =>
      if v1 % 16 == 0 then some [v0 * 4 + v1 / 16] else none
    | _, _ => none
  | [c0, c1, c2, '='] =>
    match b64Val c0, b64Val c1, b64Val c2 with
    | some v0, some v1, some v2 =>
      if v2 % 4 == 0 then some [v0 * 4 + v1 / 16, (v1 % 16) * 16 + v2 / 4] else none
    | _, _, _ => none
  | c0 :: c1 :: c2 :: c3 :: rest =>
    match b64Val c0, b64Val c1, b64Val c2, b64Val c3 with
    | some v0, some v1, some v2, some v3 =>
      match b64DecodeChars rest with
      | some tl =>
        some ((v0 * 4 + v1 / 16) :: ((v1 % 16) * 16 + v2 / 4) :: ((v2 % 4) * 64 + v3) :: tl)
      | none => none
    | _, _, _, _ => none
  | _ => none

def encodeCanonicalBase64 (s : String) : String :=
  charsToStr (b64EncodeBytes (utf8EncodeChars s.toList))

def decodeStrictCanonicalBase64 (s : String) : Option (List Nat) :=
  b64DecodeChars s.toList

def hasDollarParenChars : List Char → Bool
  | [] => false
  | '$' :: '(' :: _ => true
  | _ :: rest => hasDollarParenChars rest

def containsDollarParen (s : String) : Bool :=
  hasDollarParenChars s.toList

def isValidNodeSubdomain (s : String) : Bool :=
  (Nayutar.Keyspace.encode
    { family := .node
      tenant := ""
      object := { group := "", kind := "", name := "" }
      source := { group := "", kind := "", name := "" }
      identityHash := ""
      version := ""
      node := s }).isSome

def isUpperASCII (c : Char) : Bool :=
  decide (65 ≤ c.toNat ∧ c.toNat ≤ 90)

def isLowerASCII (c : Char) : Bool :=
  decide (97 ≤ c.toNat ∧ c.toNat ≤ 122)

def isDigitASCII (c : Char) : Bool :=
  decide (48 ≤ c.toNat ∧ c.toNat ≤ 57)

def isAlphaASCII (c : Char) : Bool :=
  isUpperASCII c || isLowerASCII c

def isAlphaNumASCII (c : Char) : Bool :=
  isAlphaASCII c || isDigitASCII c

def isEnvKey (s : String) : Bool :=
  match s.toList with
  | [] => false
  | c :: cs => (isAlphaASCII c || c == '_') && cs.all (fun x => isAlphaNumASCII x || x == '_')

def isDataKeyChar (c : Char) : Bool :=
  isAlphaNumASCII c || c == '.' || c == '_' || c == '-'

def isDataKey (s : String) : Bool :=
  let cs := s.toList
  decide (1 ≤ cs.length ∧ cs.length ≤ 253) && cs.all isDataKeyChar

def isMountKey (s : String) : Bool :=
  let cs := s.toList
  decide (1 ≤ cs.length ∧ cs.length ≤ 63) && cs.all isDataKeyChar

def isRuleKey (s : String) : Bool :=
  isMountKey s

def twoDigits (a b : Char) : Option Nat :=
  if isDigitASCII a && isDigitASCII b then
    some ((a.toNat - 48) * 10 + (b.toNat - 48))
  else none

def dropDigits : List Char → List Char
  | c :: rest => if isDigitASCII c then dropDigits rest else c :: rest
  | [] => []

/-- Pure-ASCII RFC 3339 timestamp grammar (`YYYY-MM-DDTHH:MM:SS` + optional `.digits` + `Z` or `±HH:MM`). -/
def isRFC3339Timestamp (s : String) : Bool :=
  match s.toList with
  | y0 :: y1 :: y2 :: y3 :: '-' :: m0 :: m1 :: '-' :: d0 :: d1 :: 'T' ::
      h0 :: h1 :: ':' :: mn0 :: mn1 :: ':' :: s0 :: s1 :: rest =>
    if !(isDigitASCII y0 && isDigitASCII y1 && isDigitASCII y2 && isDigitASCII y3) then false
    else
      match twoDigits m0 m1, twoDigits d0 d1, twoDigits h0 h1, twoDigits mn0 mn1, twoDigits s0 s1 with
      | some mo, some da, some hr, some mn, some sc =>
        if !(decide (1 ≤ mo ∧ mo ≤ 12 ∧ 1 ≤ da ∧ da ≤ 31 ∧ hr ≤ 23 ∧ mn ≤ 59 ∧ sc ≤ 59)) then false
        else
          let tzOpt : Option (List Char) :=
            match rest with
            | '.' :: f0 :: frest =>
              if isDigitASCII f0 then some (dropDigits frest) else none
            | '.' :: [] => none
            | other => some other
          match tzOpt with
          | some ['Z'] => true
          | some (sign :: th0 :: th1 :: ':' :: tm0 :: tm1 :: []) =>
            if sign != '+' && sign != '-' then false
            else
              match twoDigits th0 th1, twoDigits tm0 tm1 with
              | some tzh, some tzm => decide (tzh ≤ 23 ∧ tzm ≤ 59)
              | _, _ => false
          | _ => false
      | _, _, _, _, _ => false
  | _ => false

def hexDigitVal (c : Char) : Option Nat :=
  let n := c.toNat
  if decide (48 ≤ n ∧ n ≤ 57) then some (n - 48)
  else if decide (97 ≤ n ∧ n ≤ 102) then some (n - 97 + 10)
  else none

def parseHexAux : List Char → Nat → Option Nat
  | [], acc => some acc
  | c :: cs, acc =>
    match hexDigitVal c with
    | some d => parseHexAux cs (acc * 16 + d)
    | none => none

def parseHex16 (s : String) : Option Nat :=
  let cs := s.toList
  if decide (1 ≤ cs.length ∧ cs.length ≤ 4) then parseHexAux cs 0 else none

def splitCharAux (sep : Char) (cur : String) (acc : List String) : List Char → List String
  | [] => (cur :: acc).reverse
  | c :: cs =>
    if c == sep then splitCharAux sep "" (cur :: acc) cs
    else splitCharAux sep (cur.push c) acc cs

def splitChar (sep : Char) (s : String) : List String :=
  splitCharAux sep "" [] s.toList

def splitDoubleColonAux (cur : List Char) : List Char → Option (String × String)
  | [] => none
  | ':' :: ':' :: rest => some (charsToStr cur.reverse, charsToStr rest)
  | c :: cs => splitDoubleColonAux (c :: cur) cs

def splitDoubleColon (s : String) : Option (String × String) :=
  splitDoubleColonAux [] s.toList

def parseHexGroups : List String → Option (List Nat)
  | [] => some []
  | g :: gs =>
    match parseHex16 g, parseHexGroups gs with
    | some v, some vs => some (v :: vs)
    | _, _ => none

def foldHextets (acc : Nat) : List Nat → Nat
  | [] => acc
  | g :: gs => foldHextets (acc * (2 ^ 16) + g) gs

def replicateZeros : Nat → List Nat
  | 0 => []
  | n + 1 => 0 :: replicateZeros n

def parseIPv4CIDR (addrStr bitsStr : String) : Option Nayutar.Netpol.Prefix :=
  match splitChar '.' addrStr with
  | [a, b, c, d] =>
    match parseCanonNat a 255, parseCanonNat b 255, parseCanonNat c 255, parseCanonNat d 255,
          parseCanonNat bitsStr 32 with
    | some o1, some o2, some o3, some o4, some bits =>
      let addr := (((o1 * 256 + o2) * 256 + o3) * 256 + o4)
      let p : Nayutar.Netpol.Prefix := { family := .ipv4, addr := addr, bits := bits }
      if p.valid then some p else none
    | _, _, _, _, _ => none
  | _ => none

def parseIPv6CIDR (addrStr bitsStr : String) : Option Nayutar.Netpol.Prefix :=
  if addrStr == "" then none
  else
    match parseCanonNat bitsStr 128 with
    | none => none
    | some bits =>
      let groupsOpt : Option (List Nat) :=
        match splitDoubleColon addrStr with
        | some (left, right) =>
          if (splitDoubleColon right).isSome then none
          else
            let leftParts := if left == "" then [] else splitChar ':' left
            let rightParts := if right == "" then [] else splitChar ':' right
            if leftParts.length + rightParts.length ≥ 8 then none
            else
              match parseHexGroups leftParts, parseHexGroups rightParts with
              | some lg, some rg =>
                some (lg ++ replicateZeros (8 - (lg.length + rg.length)) ++ rg)
              | _, _ => none
        | none =>
          let parts := splitChar ':' addrStr
          if parts.length != 8 then none
          else parseHexGroups parts
      match groupsOpt with
      | none => none
      | some gs =>
        let p : Nayutar.Netpol.Prefix := { family := .ipv6, addr := foldHextets 0 gs, bits := bits }
        if p.valid then some p else none

/-- Parse a canonical IPv4 or IPv6 CIDR string into a valid `Netpol.Prefix`. -/
def parseCIDR (s : String) : Option Nayutar.Netpol.Prefix :=
  match splitChar '/' s with
  | [addrStr, bitsStr] =>
    if addrStr.toList.contains ':' then parseIPv6CIDR addrStr bitsStr
    else parseIPv4CIDR addrStr bitsStr
  | _ => none

def insertStrSorted (s : String) : List String → List String
  | [] => [s]
  | x :: xs =>
    if s == x then x :: xs
    else if Nayutar.Netpol.strLt s x then s :: x :: xs
    else x :: insertStrSorted s xs

def sortStringsUnique : List String → List String
  | [] => []
  | s :: ss => insertStrSorted s (sortStringsUnique ss)

/-! ### Typed Intermediate Representation (IR) -/

structure CondIR where
  condType : String
  state : String
  reason : String
  since : Option String
  deriving DecidableEq, Repr

structure MetaIR where
  kind : ResourceKind
  name : String
  labels : List (String × String)
  uid : Option String
  generation : Option Int
  revision : Option Int
  deriving DecidableEq, Repr

structure MountIR where
  key : String
  source : String
  destination : String
  readOnly : Bool
  deriving DecidableEq, Repr

inductive RefTargetKind where
  | secret
  | configmap
  deriving DecidableEq, Repr

def RefTargetKind.qkind : RefTargetKind → String
  | .secret => "secret"
  | .configmap => "configmap"

structure RefIR where
  key : String
  targetKind : RefTargetKind
  targetName : String
  dataKey : Option String
  deriving DecidableEq, Repr

def RefIR.toSegs (r : RefIR) : List String :=
  match r.dataKey with
  | some dk => [r.targetKind.qkind, r.targetName, "spec", "data", dk]
  | none => [r.targetKind.qkind, r.targetName]

structure ContainerSpecIR where
  name : String
  image : String
  command : List String
  args : List String
  env : List (String × String)
  mounts : List MountIR
  workingDir : Option String
  deriving DecidableEq, Repr

structure UnitTemplateIR where
  containers : List ContainerSpecIR
  runtimeClass : String
  restart : String
  stopGraceMs : Int
  deriving DecidableEq, Repr

structure PlacementIR where
  node : String
  epoch : Int
  deriving DecidableEq, Repr

structure WorkloadSpecIR where
  replicas : Int
  template : UnitTemplateIR
  refs : List RefIR
  deriving DecidableEq, Repr

structure WorkloadStatusIR where
  observedGeneration : Option Int
  conditions : List CondIR
  currentUnits : Option Int
  readyUnits : Option Int
  deriving DecidableEq, Repr

structure UnitSpecIR where
  owner : Option String
  template : UnitTemplateIR
  refs : List RefIR
  placement : Option PlacementIR
  deriving DecidableEq, Repr

structure ContainerStatusIR where
  name : String
  state : String
  lastExitCode : Option Int
  deriving DecidableEq, Repr

structure UnitStatusIR where
  observedGeneration : Option Int
  conditions : List CondIR
  phase : Option String
  restartCount : Option Int
  lastExitCode : Option Int
  containers : List ContainerStatusIR
  deriving DecidableEq, Repr

inductive PeerIR where
  | tenant (name : String)
  | cidr (cidr : String)
  deriving DecidableEq, Repr

structure PortRangeIR where
  min : Int
  max : Int
  deriving DecidableEq, Repr

structure NetpolRuleIR where
  key : String
  direction : Nayutar.Netpol.Direction
  peer : PeerIR
  protocol : Nayutar.Netpol.RuleProto
  ports : Option PortRangeIR
  deriving DecidableEq, Repr

structure NetpolSpecIR where
  intraTenant : Nayutar.Netpol.IntraTenantMode
  rules : List NetpolRuleIR
  deriving DecidableEq, Repr

inductive BodyIR where
  | workload (spec : WorkloadSpecIR) (status : Option WorkloadStatusIR)
  | unit (spec : UnitSpecIR) (status : Option UnitStatusIR)
  | secret (data : List (String × String))
  | configmap (data : List (String × String))
  | networkpolicy (spec : NetpolSpecIR)
  deriving DecidableEq, Repr

structure EnvelopeIR where
  envMeta : MetaIR
  body : BodyIR
  deriving DecidableEq, Repr

def hasWorkloadStatusData (st : WorkloadStatusIR) : Bool :=
  st.observedGeneration.isSome || !st.conditions.isEmpty ||
    st.currentUnits.isSome || st.readyUnits.isSome

def hasUnitStatusData (st : UnitStatusIR) : Bool :=
  st.observedGeneration.isSome || !st.conditions.isEmpty ||
    st.phase.isSome || st.restartCount.isSome || st.lastExitCode.isSome ||
    !st.containers.isEmpty

/-! ### Sorting helpers for IR collections -/

def insertKV (p : String × String) : List (String × String) → List (String × String)
  | [] => [p]
  | x :: xs =>
    if Nayutar.Netpol.strLt p.1 x.1 then p :: x :: xs
    else x :: insertKV p xs

def sortKV : List (String × String) → List (String × String)
  | [] => []
  | p :: ps => insertKV p (sortKV ps)

def insertMount (m : MountIR) : List MountIR → List MountIR
  | [] => [m]
  | x :: xs =>
    if Nayutar.Netpol.strLt m.key x.key then m :: x :: xs
    else x :: insertMount m xs

def sortMounts : List MountIR → List MountIR
  | [] => []
  | m :: ms => insertMount m (sortMounts ms)

def insertRef (r : RefIR) : List RefIR → List RefIR
  | [] => [r]
  | x :: xs =>
    if Nayutar.Netpol.strLt r.key x.key then r :: x :: xs
    else x :: insertRef r xs

def sortRefs : List RefIR → List RefIR
  | [] => []
  | r :: rs => insertRef r (sortRefs rs)

def insertCond (c : CondIR) : List CondIR → List CondIR
  | [] => [c]
  | x :: xs =>
    if Nayutar.Netpol.strLt c.condType x.condType then c :: x :: xs
    else x :: insertCond c xs

def sortConds : List CondIR → List CondIR
  | [] => []
  | c :: cs => insertCond c (sortConds cs)

def insertContainerStatus (c : ContainerStatusIR) : List ContainerStatusIR → List ContainerStatusIR
  | [] => [c]
  | x :: xs =>
    if Nayutar.Netpol.strLt c.name x.name then c :: x :: xs
    else x :: insertContainerStatus c xs

def sortContainerStatuses : List ContainerStatusIR → List ContainerStatusIR
  | [] => []
  | c :: cs => insertContainerStatus c (sortContainerStatuses cs)

def lookupKV (key : String) : List (String × String) → Option String
  | [] => none
  | (k, v) :: rest => if k == key then some v else lookupKV key rest

def countDistinctTargets (owner : Option String) (rs : List RefIR) : Nat :=
  let base : List (String × String) :=
    match owner with
    | some o => [("workload.work.nayutar", o)]
    | none => []
  let all := base ++ rs.map (fun r => (r.targetKind.qkind, r.targetName))
  (Nayutar.Refs.dedup all).length

/-- Tenant-local reference closure predicate matching ADR 0026 and ADR 0040. -/
def refsValidInTenant (doc : Value) : Bool :=
  (Nayutar.Refs.occurrences doc).all (fun o =>
    Nayutar.Refs.inSpec o && Nayutar.Refs.validKeys o.keys &&
    match Nayutar.Refs.parse o.ref with
    | some t =>
      (o.keys == ["spec", "owner"] && t.qkind == "workload.work.nayutar" && t.leaf.isEmpty) ||
      (match o.keys with
       | ["spec", "refs", _] =>
         (t.qkind == "secret" || t.qkind == "configmap") &&
         (t.leaf.isEmpty || (match t.leaf with | ["spec", "data", _] => true | _ => false))
       | _ => false)
    | none => false) &&
  decide ((Nayutar.Refs.targets doc).length ≤ Nayutar.Refs.maxTargets)

/-! ### LKAL Kind Schema Validation and Default Completion -/

def fieldsKeysAllowed (allowed : List String) : Fields → Bool
  | .nil => true
  | .cons k _ rest => allowed.contains k && fieldsKeysAllowed allowed rest

def valuesAllStrings (nonEmpty : Bool) : Values → Bool
  | .nil => true
  | .cons (.str s) rest => (!nonEmpty || s != "") && valuesAllStrings nonEmpty rest
  | .cons _ _ => false

def optIntRangeOk (lo hi : Int) : Option Value → Bool
  | none => true
  | some (.int n) => decide (lo ≤ n ∧ n ≤ hi)
  | some _ => false

def reqIntRangeOk (lo hi : Int) : Option Value → Bool
  | some (.int n) => decide (lo ≤ n ∧ n ≤ hi)
  | _ => false

def optInt64Ok : Option Value → Bool
  | none => true
  | some (.int n) => Nayutar.OrderedSet.inInt64 n
  | some _ => false

def reqNonEmptyStrOk : Option Value → Bool
  | some (.str s) => s != ""
  | _ => false

def optNonEmptyStrOk : Option Value → Bool
  | none => true
  | some (.str s) => s != ""
  | some _ => false

def optStringListOk (nonEmpty : Bool) : Option Value → Bool
  | none => true
  | some (.list vs) => valuesAllStrings nonEmpty vs
  | some _ => false

def kvMapOk (checkKey : String → Bool) : Fields → Bool
  | .nil => true
  | .cons k (.str _) rest => checkKey k && kvMapOk checkKey rest
  | .cons _ _ _ => false

def mountSchemaOk (rec : Fields) : Bool :=
  fieldsKeysAllowed ["source", "destination", "type", "options"] rec &&
  reqNonEmptyStrOk (rec.get "source") &&
  reqNonEmptyStrOk (rec.get "destination") &&
  optNonEmptyStrOk (rec.get "type") &&
  optStringListOk true (rec.get "options")

def mountsSchemaOkAux (seenDest : List String) : Fields → Bool
  | .nil => true
  | .cons k (.record rec) rest =>
    if !isMountKey k || !mountSchemaOk rec then false
    else
      match rec.get "destination" with
      | some (.str dst) =>
        !seenDest.contains dst && mountsSchemaOkAux (dst :: seenDest) rest
      | _ => false
  | .cons _ _ _ => false

def containerSpecSchemaOk (c : Fields) : Bool :=
  fieldsKeysAllowed ["order", "image", "command", "args", "env", "mounts", "workingDir"] c &&
  (match c.get "order" with | some (.int n) => Nayutar.OrderedSet.inInt64 n | _ => false) &&
  reqNonEmptyStrOk (c.get "image") &&
  optStringListOk false (c.get "command") &&
  optStringListOk false (c.get "args") &&
  (match c.get "env" with | none => true | some (.record efs) => kvMapOk isEnvKey efs | some _ => false) &&
  (match c.get "mounts" with | none => true | some (.record mfs) => mountsSchemaOkAux [] mfs | some _ => false) &&
  optNonEmptyStrOk (c.get "workingDir")

def containersSchemaOkAux (seenOrders : List Int) : Fields → Bool
  | .nil => true
  | .cons k (.record rec) rest =>
    if !Nayutar.Netpol.isValidTenantName k || !containerSpecSchemaOk rec then false
    else
      match rec.get "order" with
      | some (.int ord) =>
        !seenOrders.contains ord && containersSchemaOkAux (ord :: seenOrders) rest
      | _ => false
  | .cons _ _ _ => false

def containersMapSchemaOk : Option Value → Bool
  | some (.record cfs) =>
    let n := cfs.length
    decide (1 ≤ n ∧ n ≤ maxContainers) && containersSchemaOkAux [] cfs
  | _ => false

def backoffNonDecreasingOk (t : Fields) : Bool :=
  match t.get "backoffBaseMs", t.get "backoffMaxMs" with
  | some (.int base), some (.int max) => decide (base ≤ max)
  | _, _ => true

def unitTemplateFieldsOk (t : Fields) : Bool :=
  containersMapSchemaOk (t.get "containers") &&
  (match t.get "runtimeClass" with
    | none => true
    | some (.str rc) => Nayutar.Netpol.isValidTenantName rc
    | some _ => false) &&
  (match t.get "restart" with
    | none => true
    | some (.enum r) => r == "never" || r == "onFailure" || r == "always"
    | some _ => false) &&
  optIntRangeOk 0 maxStopGraceMs (t.get "stopGraceMs") &&
  optIntRangeOk 1 maxBackoffBaseMs (t.get "backoffBaseMs") &&
  optIntRangeOk 1 maxBackoffMaxMs (t.get "backoffMaxMs") &&
  optIntRangeOk 0 maxBackoffResetMs (t.get "backoffResetMs") &&
  backoffNonDecreasingOk t

def unitTemplateSchemaOk (t : Fields) : Bool :=
  fieldsKeysAllowed ["containers", "runtimeClass", "restart", "stopGraceMs",
      "backoffBaseMs", "backoffMaxMs", "backoffResetMs", "devices", "deviceTopology"] t &&
  unitTemplateFieldsOk t

def containerStatusSchemaOk (rec : Fields) : Bool :=
  fieldsKeysAllowed ["state", "lastExitCode"] rec &&
  (match rec.get "state" with
    | some (.enum s) => s == "pending" || s == "running" || s == "exited"
    | _ => false) &&
  optInt64Ok (rec.get "lastExitCode")

def containerStatusesSchemaOk : Fields → Bool
  | .nil => true
  | .cons k (.record rec) rest =>
    Nayutar.Netpol.isValidTenantName k && containerStatusSchemaOk rec &&
      containerStatusesSchemaOk rest
  | .cons _ _ _ => false

def refsMapStructOk : Fields → Bool
  | .nil => true
  | .cons k (.ref _) rest => isDataKey k && refsMapStructOk rest
  | .cons _ _ _ => false

def refTargetHeadMatches (allowed : List String) : List String → Bool
  | head :: _ => allowed.contains head
  | [] => false

def refsMapTargetsOk : Fields → Bool
  | .nil => true
  | .cons _ (.ref segs) rest => refTargetHeadMatches ["secret", "configmap"] segs && refsMapTargetsOk rest
  | .cons _ _ _ => false

def placementSchemaOk : Option Value → Bool
  | none => true
  | some (.record pfs) =>
    fieldsKeysAllowed ["node", "epoch", "devices", "forTopology"] pfs &&
    (match pfs.get "node" with | some (.str n) => Nayutar.Netpol.isValidTenantName n | _ => false) &&
    reqIntRangeOk 1 Nayutar.OrderedSet.maxInt64 (pfs.get "epoch")
  | some _ => false

def netpolRuleSchemaOk (rec : Fields) : Bool :=
  fieldsKeysAllowed ["order", "direction", "peerTenant", "peerCIDR", "protocol", "ports"] rec &&
  (match rec.get "order" with | some (.int n) => Nayutar.OrderedSet.inInt64 n | _ => false) &&
  (match rec.get "direction" with | some (.enum d) => d == "ingress" || d == "egress" | _ => false) &&
  (match rec.get "peerTenant" with | none => true | some (.str pt) => Nayutar.Netpol.isValidTenantName pt | some _ => false) &&
  optNonEmptyStrOk (rec.get "peerCIDR") &&
  (match rec.get "protocol" with
    | none => true
    | some (.enum p) => p == "any" || p == "tcp" || p == "udp" || p == "icmp"
    | some _ => false) &&
  (match rec.get "ports" with
    | none => true
    | some (.record pfs) =>
      fieldsKeysAllowed ["min", "max"] pfs &&
      reqIntRangeOk minPort maxPort (pfs.get "min") &&
      reqIntRangeOk minPort maxPort (pfs.get "max")
    | some _ => false)

def netpolRulesSchemaOkAux (seenOrders : List Int) : Fields → Bool
  | .nil => true
  | .cons k (.record rec) rest =>
    if !isRuleKey k || !netpolRuleSchemaOk rec then false
    else
      match rec.get "order" with
      | some (.int ord) =>
        !seenOrders.contains ord && netpolRulesSchemaOkAux (ord :: seenOrders) rest
      | _ => false
  | .cons _ _ _ => false

def specSchemaStructOk (rKind : ResourceKind) (specOpt : Option Value) : Bool :=
  match rKind, specOpt with
  | .workload, some (.record sf) =>
    fieldsKeysAllowed ["replicas", "template", "refs"] sf &&
    reqIntRangeOk 0 maxReplicas (sf.get "replicas") &&
    (match sf.get "template" with | some (.record tf) => unitTemplateSchemaOk tf | _ => false) &&
    (match sf.get "refs" with | none => true | some (.record rfs) => refsMapStructOk rfs | some _ => false)
  | .unit, some (.record sf) =>
    fieldsKeysAllowed ["owner", "containers", "runtimeClass", "restart", "stopGraceMs",
        "backoffBaseMs", "backoffMaxMs", "backoffResetMs", "refs", "placement",
        "devices", "deviceTopology"] sf &&
    (match sf.get "owner" with | none => true | some (.ref _) => true | some _ => false) &&
    unitTemplateFieldsOk sf &&
    (match sf.get "refs" with | none => true | some (.record rfs) => refsMapStructOk rfs | some _ => false) &&
    placementSchemaOk (sf.get "placement")
  | .secret, none => true
  | .secret, some (.record sf) =>
    fieldsKeysAllowed ["data"] sf &&
    (match sf.get "data" with | none => true | some (.record df) => kvMapOk isDataKey df | some _ => false)
  | .configmap, none => true
  | .configmap, some (.record sf) =>
    fieldsKeysAllowed ["data"] sf &&
    (match sf.get "data" with | none => true | some (.record df) => kvMapOk isDataKey df | some _ => false)
  | .networkpolicy, some (.record sf) =>
    fieldsKeysAllowed ["intraTenant", "rules"] sf &&
    (match sf.get "intraTenant" with
      | none => true
      | some (.enum s) => s == "allow" || s == "deny"
      | some _ => false) &&
    (match sf.get "rules" with | none => true | some (.record rfs) => netpolRulesSchemaOkAux [] rfs | some _ => false)
  | _, _ => false

def statusSchemaStructOk (rKind : ResourceKind) (statusOpt : Option Value) : Bool :=
  match statusOpt with
  | none => true
  | some (.record st) =>
    optIntRangeOk 1 Nayutar.OrderedSet.maxInt64 (st.get "observedGeneration") &&
    match rKind with
    | .workload =>
      fieldsKeysAllowed ["observedGeneration", "condition", "desiredUnits", "currentUnits", "readyUnits"] st &&
      optIntRangeOk 0 Nayutar.OrderedSet.maxInt64 (st.get "desiredUnits") &&
      optIntRangeOk 0 Nayutar.OrderedSet.maxInt64 (st.get "currentUnits") &&
      optIntRangeOk 0 Nayutar.OrderedSet.maxInt64 (st.get "readyUnits")
    | .unit =>
      fieldsKeysAllowed ["observedGeneration", "condition", "phase", "assignedNode",
          "restartCount", "lastExitCode", "containers"] st &&
      (match st.get "phase" with
        | none => true
        | some (.enum p) => p == "pending" || p == "running" || p == "succeeded" || p == "failed" || p == "stopped"
        | some _ => false) &&
      (match st.get "assignedNode" with
        | none => true
        | some (.str n) => Nayutar.Netpol.isValidTenantName n
        | some _ => false) &&
      optIntRangeOk 0 Nayutar.OrderedSet.maxInt64 (st.get "restartCount") &&
      optInt64Ok (st.get "lastExitCode") &&
      (match st.get "containers" with
        | none => true
        | some (.record cfs) => containerStatusesSchemaOk cfs
        | some _ => false)
    | .secret | .configmap =>
      fieldsKeysAllowed ["observedGeneration", "condition"] st
    | .networkpolicy =>
      fieldsKeysAllowed ["observedGeneration", "condition", "appliedGeneration", "ruleCount"] st &&
      optIntRangeOk 0 Nayutar.OrderedSet.maxInt64 (st.get "appliedGeneration") &&
      optIntRangeOk 0 Nayutar.OrderedSet.maxInt64 (st.get "ruleCount")
  | some _ => false

def specSchemaRefTargetsOk (rKind : ResourceKind) (specOpt : Option Value) : Bool :=
  match rKind, specOpt with
  | .workload, some (.record sf) =>
    match sf.get "refs" with | some (.record rfs) => refsMapTargetsOk rfs | _ => true
  | .unit, some (.record sf) =>
    (match sf.get "owner" with
      | some (.ref segs) => refTargetHeadMatches ["workload.work.nayutar"] segs
      | _ => true) &&
    (match sf.get "refs" with | some (.record rfs) => refsMapTargetsOk rfs | _ => true)
  | _, _ => true

/-- Validate `spec` and kind-specific `status` fields against the LKAL kind schema of `rKind`.
Non-`L508` structural/range errors take precedence over `L508` reference target kind mismatches. -/
def validateKindSchema (rKind : ResourceKind) (doc : Value) : Except Error Unit :=
  match doc with
  | .record top =>
    if !specSchemaStructOk rKind (top.get "spec") || !statusSchemaStructOk rKind (top.get "status") then
      .error .malformed
    else if !specSchemaRefTargetsOk rKind (top.get "spec") then
      if (Nayutar.Refs.occurrences doc).all (fun o => (Nayutar.Refs.parse o.ref).isSome) then
        .error .refTarget
      else
        .error .malformed
    else
      .ok ()
  | _ => .error .malformed

/-- Insert `(k, v)` in sorted position only when `k` is absent from `fs`. -/
def insertFieldIfAbsent (k : String) (v : Value) (fs : Fields) : Fields :=
  if (fs.get k).isSome then fs else insertFieldSorted k v fs

def updateFieldValue (target : String) (f : Value → Value) : Fields → Fields
  | .nil => .nil
  | .cons k v rest =>
    if k = target then .cons k (f v) rest
    else .cons k v (updateFieldValue target f rest)

def stripFieldWhen (target : String) (p : Value → Bool) : Fields → Fields
  | .nil => .nil
  | .cons k v rest =>
    if k = target && p v then rest
    else .cons k v (stripFieldWhen target p rest)

def isEmptyValue : Value → Bool
  | .list .nil => true
  | .record .nil => true
  | _ => false

def completeMountFields (m : Fields) : Fields :=
  insertFieldIfAbsent "type" (.str defaultMountType) m

def completeMountsFields : Fields → Fields
  | .nil => .nil
  | .cons k (.record mfs) rest => .cons k (.record (completeMountFields mfs)) (completeMountsFields rest)
  | .cons k v rest => .cons k v (completeMountsFields rest)

def completeContainerFields (c : Fields) : Fields :=
  updateFieldValue "mounts" (fun v => match v with | .record mfs => .record (completeMountsFields mfs) | x => x) c

def completeContainersFields : Fields → Fields
  | .nil => .nil
  | .cons k (.record cfs) rest => .cons k (.record (completeContainerFields cfs)) (completeContainersFields rest)
  | .cons k v rest => .cons k v (completeContainersFields rest)

def completeUnitTemplateFields (t : Fields) : Fields :=
  let t1 := updateFieldValue "containers" (fun v => match v with | .record cfs => .record (completeContainersFields cfs) | x => x) t
  let t2 := insertFieldIfAbsent "backoffBaseMs" (.int defaultBackoffBaseMs) t1
  let t3 := insertFieldIfAbsent "backoffMaxMs" (.int defaultBackoffMaxMs) t2
  let t4 := insertFieldIfAbsent "backoffResetMs" (.int defaultBackoffResetMs) t3
  let t5 := insertFieldIfAbsent "restart" (.enum defaultRestartEnum) t4
  let t6 := insertFieldIfAbsent "runtimeClass" (.str defaultRuntimeClass) t5
  insertFieldIfAbsent "stopGraceMs" (.int defaultStopGraceMs) t6

def completeNetpolRuleFields (r : Fields) : Fields :=
  insertFieldIfAbsent "protocol" (.enum "any") r

def completeNetpolRulesFields : Fields → Fields
  | .nil => .nil
  | .cons k (.record rfs) rest => .cons k (.record (completeNetpolRuleFields rfs)) (completeNetpolRulesFields rest)
  | .cons k v rest => .cons k v (completeNetpolRulesFields rest)

def completeNetpolSpecFields (s : Fields) : Fields :=
  let s1 := updateFieldValue "rules" (fun v => match v with | .record rfs => .record (completeNetpolRulesFields rfs) | x => x) s
  insertFieldIfAbsent "intraTenant" (.enum "allow") s1

/-- Fill LKAL kind schema defaults into `spec` of a canonical envelope `doc`. -/
def completeKindSchema (rKind : ResourceKind) (doc : Value) : Value :=
  match doc with
  | .record top =>
    match rKind with
    | .workload =>
      .record (updateFieldValue "spec" (fun sv =>
        match sv with
        | .record sf =>
          .record (updateFieldValue "template" (fun tv =>
            match tv with
            | .record tf => .record (completeUnitTemplateFields tf)
            | x => x) sf)
        | x => x) top)
    | .unit =>
      .record (updateFieldValue "spec" (fun sv =>
        match sv with
        | .record sf => .record (completeUnitTemplateFields sf)
        | x => x) top)
    | .networkpolicy =>
      .record (updateFieldValue "spec" (fun sv =>
        match sv with
        | .record sf => .record (completeNetpolSpecFields sf)
        | x => x) top)
    | .secret | .configmap => doc
  | _ => doc

def isDefaultMountType : Value → Bool
  | .str s => s == defaultMountType
  | _ => false

def isDefaultInt (n : Int) : Value → Bool
  | .int i => i == n
  | _ => false

def stripMountDefaults (m : Fields) : Fields :=
  let m1 := stripFieldWhen "type" isDefaultMountType m
  stripFieldWhen "options" isEmptyValue m1

def stripMountsEmpty : Fields → Fields
  | .nil => .nil
  | .cons k (.record mfs) rest => .cons k (.record (stripMountDefaults mfs)) (stripMountsEmpty rest)
  | .cons k v rest => .cons k v (stripMountsEmpty rest)

def stripContainerEmpty (c : Fields) : Fields :=
  let c1 := updateFieldValue "mounts" (fun v => match v with | .record mfs => .record (stripMountsEmpty mfs) | x => x) c
  let c2 := stripFieldWhen "args" isEmptyValue c1
  let c3 := stripFieldWhen "command" isEmptyValue c2
  let c4 := stripFieldWhen "env" isEmptyValue c3
  stripFieldWhen "mounts" isEmptyValue c4

def stripContainersEmpty : Fields → Fields
  | .nil => .nil
  | .cons k (.record cfs) rest => .cons k (.record (stripContainerEmpty cfs)) (stripContainersEmpty rest)
  | .cons k v rest => .cons k v (stripContainersEmpty rest)

def stripUnitTemplateEmpty (t : Fields) : Fields :=
  let t1 := updateFieldValue "containers" (fun v => match v with | .record cfs => .record (stripContainersEmpty cfs) | x => x) t
  let t2 := stripFieldWhen "backoffBaseMs" (isDefaultInt defaultBackoffBaseMs) t1
  let t3 := stripFieldWhen "backoffMaxMs" (isDefaultInt defaultBackoffMaxMs) t2
  stripFieldWhen "backoffResetMs" (isDefaultInt defaultBackoffResetMs) t3

def stripStatusEmpty (top : Fields) : Fields :=
  let top1 := updateFieldValue "status" (fun stv =>
    match stv with
    | .record stf =>
      let stf1 := stripFieldWhen "condition" isEmptyValue stf
      .record (stripFieldWhen "containers" isEmptyValue stf1)
    | x => x) top
  stripFieldWhen "status" isEmptyValue top1

def stripEmptyContainers (rKind : ResourceKind) (doc : Value) : Value :=
  match doc with
  | .record top =>
    let top0 := updateFieldValue "meta" (fun mv =>
      match mv with
      | .record mf => .record (stripFieldWhen "labels" isEmptyValue mf)
      | x => x) top
    let top1 :=
      match rKind with
      | .workload =>
        updateFieldValue "spec" (fun sv =>
          match sv with
          | .record sf =>
            let sf1 := updateFieldValue "template" (fun tv =>
              match tv with
              | .record tf => .record (stripUnitTemplateEmpty tf)
              | x => x) sf
            .record (stripFieldWhen "refs" isEmptyValue sf1)
          | x => x) top0
      | .unit =>
        updateFieldValue "spec" (fun sv =>
          match sv with
          | .record sf =>
            let sf1 := stripUnitTemplateEmpty sf
            .record (stripFieldWhen "refs" isEmptyValue sf1)
          | x => x) top0
      | .secret | .configmap =>
        let topS := updateFieldValue "spec" (fun sv =>
          match sv with
          | .record sf => .record (stripFieldWhen "data" isEmptyValue sf)
          | x => x) top0
        stripFieldWhen "spec" isEmptyValue topS
      | .networkpolicy =>
        updateFieldValue "spec" (fun sv =>
          match sv with
          | .record sf => .record (stripFieldWhen "rules" isEmptyValue sf)
          | x => x) top0
    .record (stripStatusEmpty top1)
  | _ => doc

/-- Pure LKAL schema completion and empty-optional-container normalization for `doc`.
Does not invoke `toKRM` or `fromKRM`. -/
def complete (doc : Value) : Value :=
  let canon := canonValue doc
  match canon with
  | .record top =>
    match top.get "meta" with
    | some (.record m) =>
      let groupOpt : Option (Option String) :=
        match m.get "group" with
        | none => some none
        | some (.str g) => some (some g)
        | some _ => none
      match groupOpt, m.get "kind" with
      | some g, some (.str k) =>
        match lookupEnvelopeKind g k with
        | some rKind => stripEmptyContainers rKind (completeKindSchema rKind canon)
        | none => canon
      | _, _ => canon
    | _ => canon
  | _ => canon

/-! ### Envelope Codec (`Value` ↔ `EnvelopeIR`) -/

def decEnvGroup : Option Value → Except Error (Option String)
  | none => .ok none
  | some (.str g) => if g == "core" then .error .malformed else .ok (some g)
  | some _ => .error .malformed

def decEnvKindStr : Option Value → Except Error String
  | some (.str ks) => .ok ks
  | _ => .error .malformed

def decEnvName (rKind : ResourceKind) : Option Value → Except Error String
  | some (.str n) =>
    if Nayutar.Envelope.keyOk (kindGroup rKind) (kindName rKind) n then
      if rKind == .networkpolicy && n == defaultDenyPolicyName then .error .malformed
      else .ok n
    else .error .malformed
  | _ => .error .malformed

def extractKVFields : Fields → List (String × String)
  | .nil => []
  | .cons k (.str v) rest => (k, v) :: extractKVFields rest
  | .cons _ _ rest => extractKVFields rest

def extractStringList : Values → List String
  | .nil => []
  | .cons (.str s) rest => s :: extractStringList rest
  | .cons _ rest => extractStringList rest

def extractEnvelopeMeta (rKind : ResourceKind) (m : Fields) : MetaIR :=
  let name := match m.get "name" with | some (.str n) => n | _ => ""
  let labels := match m.get "labels" with | some (.record lfs) => extractKVFields lfs | _ => []
  let uid := match m.get "uid" with | some (.str u) => some u | _ => none
  let gen := match m.get "generation" with | some (.int g) => some g | _ => none
  let rev := match m.get "revision" with | some (.int r) => some r | _ => none
  { kind := rKind, name := name, labels := labels, uid := uid, generation := gen, revision := rev }

def extractCompletedMount (key : String) (rec : Fields) : MountIR × Bool :=
  let src := match rec.get "source" with | some (.str s) => s | _ => ""
  let dst := match rec.get "destination" with | some (.str s) => s | _ => ""
  let uType := match rec.get "type" with | some (.str t) => t != defaultMountType | _ => false
  let (ro, uOpts) :=
    match rec.get "options" with
    | none => (false, false)
    | some (.list vs) =>
      match extractStringList vs with
      | [] => (false, false)
      | ["ro"] => (true, false)
      | _ => (false, true)
    | some _ => (false, false)
  ({ key := key, source := src, destination := dst, readOnly := ro }, uType || uOpts)

def extractCompletedMountsWithVols (volSources : List (String × String)) :
    Fields → List MountIR × List (String × String) × Bool
  | .nil => ([], volSources, false)
  | .cons k (.record rec) rest =>
    let (m, um) := extractCompletedMount k rec
    let (volSources', uConflict) :=
      match lookupKV k volSources with
      | some prevSrc => (volSources, prevSrc != m.source)
      | none => ((k, m.source) :: volSources, false)
    let (tl, volSources'', utl) := extractCompletedMountsWithVols volSources' rest
    (m :: tl, volSources'', um || uConflict || utl)
  | .cons _ _ rest => extractCompletedMountsWithVols volSources rest

def extractCompletedContainer (name : String) (rec : Fields)
    (volSources : List (String × String)) :
    ContainerSpecIR × List (String × String) × Bool :=
  let image := match rec.get "image" with | some (.str s) => s | _ => ""
  let command := match rec.get "command" with | some (.list vs) => extractStringList vs | _ => []
  let args := match rec.get "args" with | some (.list vs) => extractStringList vs | _ => []
  let env := match rec.get "env" with | some (.record efs) => extractKVFields efs | _ => []
  let uEnv := env.any (fun p => containsDollarParen p.2)
  let (mounts, volSources', uMounts) :=
    match rec.get "mounts" with
    | some (.record mfs) => extractCompletedMountsWithVols volSources mfs
    | _ => ([], volSources, false)
  let workingDir := match rec.get "workingDir" with | some (.str w) => some w | _ => none
  let c : ContainerSpecIR := {
    name := name
    image := image
    command := command
    args := args
    env := env
    mounts := mounts
    workingDir := workingDir
  }
  (c, volSources', uEnv || uMounts)

def extractCompletedContainers (idx : Nat) (volSources : List (String × String)) :
    List Nayutar.OrderedSet.Entry → List ContainerSpecIR × Bool
  | [] => ([], false)
  | e :: es =>
    let uOrder := e.order != Nayutar.OrderedSet.step * (Int.ofNat idx + 1)
    let (c, volSources', uC) := extractCompletedContainer e.key e.value volSources
    let (tl, uTl) := extractCompletedContainers (idx + 1) volSources' es
    (c :: tl, uOrder || uC || uTl)

def extractCompletedUnitTemplate (rec : Fields) (requireAlwaysRestart : Bool) :
    Except Error (UnitTemplateIR × Bool) := do
  let uBase := match rec.get "backoffBaseMs" with | some (.int n) => n != defaultBackoffBaseMs | _ => false
  let uMax := match rec.get "backoffMaxMs" with | some (.int n) => n != defaultBackoffMaxMs | _ => false
  let uReset := match rec.get "backoffResetMs" with | some (.int n) => n != defaultBackoffResetMs | _ => false
  let runtimeClass := match rec.get "runtimeClass" with | some (.str rc) => rc | _ => defaultRuntimeClass
  let restart := match rec.get "restart" with | some (.enum r) => r | _ => defaultRestartEnum
  let stopGraceMs := match rec.get "stopGraceMs" with | some (.int ms) => ms | _ => defaultStopGraceMs
  let uRestart := requireAlwaysRestart && restart != "always"
  let uGrace := stopGraceMs % 1000 != 0
  let uDeviceTopology := (rec.get "deviceTopology").isSome
  let uDevices := (rec.get "devices").isSome
  let cRec := match rec.get "containers" with | some (.record cfs) => cfs | _ => .nil
  let es ←
    match Nayutar.OrderedSet.entries cRec with
    | .ok es => .ok es
    | .error _ => .error .malformed
  let (containers, uContainers) := extractCompletedContainers 0 [] es
  let tmpl : UnitTemplateIR := {
    containers := containers
    runtimeClass := runtimeClass
    restart := restart
    stopGraceMs := stopGraceMs
  }
  .ok (tmpl, uBase || uMax || uReset || uRestart || uGrace || uDeviceTopology || uDevices || uContainers)

def decodeCompletedRefsAux (envKeys : List String) : Fields → Except Error (List RefIR × Bool)
  | .nil => .ok ([], false)
  | .cons k (.ref segs) rest =>
    match Nayutar.Refs.parse segs with
    | none => .error .malformed
    | some p =>
      if segs != p.qkind :: p.obj.name :: p.leaf then .error .malformed
      else
        let tkOpt : Option RefTargetKind :=
          if p.qkind == "secret" then some .secret
          else if p.qkind == "configmap" then some .configmap
          else none
        match tkOpt with
        | none => .error .refTarget
        | some tk =>
          if p.obj.group != "core" || p.obj.kind != tk.qkind || p.obj.name == "" || p.obj.name.toList.contains '/' then
            .error .malformed
          else
            match p.leaf with
            | [] => do
              let (tl, utl) ← decodeCompletedRefsAux envKeys rest
              .ok ({ key := k, targetKind := tk, targetName := p.obj.name, dataKey := none } :: tl, utl)
            | [a, b, dk] =>
              if a == "spec" && b == "data" then
                if !isDataKey dk then .error .malformed
                else if envKeys.contains k then .error .malformed
                else do
                  let (tl, utl) ← decodeCompletedRefsAux envKeys rest
                  .ok ({ key := k, targetKind := tk, targetName := p.obj.name, dataKey := some dk } :: tl, utl)
              else do
                let (tl, _) ← decodeCompletedRefsAux envKeys rest
                .ok ({ key := k, targetKind := tk, targetName := p.obj.name, dataKey := none } :: tl, true)
            | _ => do
              let (tl, _) ← decodeCompletedRefsAux envKeys rest
              .ok ({ key := k, targetKind := tk, targetName := p.obj.name, dataKey := none } :: tl, true)
  | .cons _ _ _ => .error .malformed

def decodeCompletedRefsForContainers (containers : List ContainerSpecIR) :
    Option Value → Except Error (List RefIR × Bool)
  | none => .ok ([], false)
  | some (.record .nil) => .ok ([], false)
  | some (.record rfs) => do
    let (envKeys, uMulti) :=
      if containers.length > 1 then ([], true)
      else
        match containers with
        | c :: _ => (c.env.map Prod.fst, false)
        | [] => ([], false)
    let (refList, uRefs) ← decodeCompletedRefsAux envKeys rfs
    .ok (refList, uMulti || uRefs)
  | some _ => .error .malformed

def extractEnvelopeConds : Fields → List CondIR
  | .nil => []
  | .cons t (.record rec) rest =>
    let state := match rec.get "state" with | some (.enum st) => st | _ => "unknown"
    let reason := match rec.get "reason" with | some (.str r) => r | _ => ""
    let since := match rec.get "since" with | some (.str s) => some s | _ => none
    { condType := t, state := state, reason := reason, since := since } :: extractEnvelopeConds rest
  | .cons _ _ rest => extractEnvelopeConds rest

def decodeCompletedWorkloadSpec (sf : Fields) : Except Error (WorkloadSpecIR × Bool) := do
  let replicas := match sf.get "replicas" with | some (.int n) => n | _ => 0
  let tfs := match sf.get "template" with | some (.record tf) => tf | _ => .nil
  let (tmpl, uTmpl) ← extractCompletedUnitTemplate tfs true
  let (refList, uRefs) ← decodeCompletedRefsForContainers tmpl.containers (sf.get "refs")
  if countDistinctTargets none refList > Nayutar.Refs.maxTargets then
    .error .refTarget
  else
    .ok ({ replicas := replicas, template := tmpl, refs := refList }, uTmpl || uRefs)

def decodeCompletedUnitSpec (sf : Fields) : Except Error (UnitSpecIR × Bool) := do
  let (owner, uOwner) : Option String × Bool ←
    match sf.get "owner" with
    | none => .ok (none, false)
    | some (.ref segs) =>
      match Nayutar.Refs.parse segs with
      | none => .error .malformed
      | some p =>
        if !p.leaf.isEmpty then .error .refTarget
        else .ok (some p.obj.name, true)
    | some _ => .error .malformed
  let (tmpl, uTmpl) ← extractCompletedUnitTemplate sf false
  let (refList, uRefs) ← decodeCompletedRefsForContainers tmpl.containers (sf.get "refs")
  if countDistinctTargets owner refList > Nayutar.Refs.maxTargets then
    .error .refTarget
  else
    let (placement, uPlacement) : Option PlacementIR × Bool :=
      match sf.get "placement" with
      | none => (none, false)
      | some (.record pfs) =>
        let node := match pfs.get "node" with | some (.str n) => n | _ => ""
        let epoch := match pfs.get "epoch" with | some (.int e) => e | _ => 1
        let uPDevices := (pfs.get "devices").isSome
        let uPForTopology := (pfs.get "forTopology").isSome
        (some { node := node, epoch := epoch }, epoch != 1 || uPDevices || uPForTopology)
      | some _ => (none, false)
    .ok ({ owner := owner, template := tmpl, refs := refList, placement := placement },
         uOwner || uTmpl || uRefs || uPlacement)

def canonicalNetpolRulesAux (sawEgress : Bool) (ingIdx egrIdx : Nat) : List NetpolRuleIR → Bool
  | [] => true
  | r :: rs =>
    match r.direction with
    | .ingress =>
      !sawEgress && r.key == ("ingress-" ++ natToDecStr ingIdx) &&
        canonicalNetpolRulesAux false (ingIdx + 1) egrIdx rs
    | .egress =>
      r.key == ("egress-" ++ natToDecStr egrIdx) &&
        canonicalNetpolRulesAux true ingIdx (egrIdx + 1) rs

def canonicalNetpolOrdersAux (idx : Nat) : List Nayutar.OrderedSet.Entry → Bool
  | [] => true
  | e :: es =>
    e.order == Nayutar.OrderedSet.step * (Int.ofNat idx + 1) &&
      canonicalNetpolOrdersAux (idx + 1) es

def decodeCompletedNetpolRule (key : String) (rec : Fields) : Except Error (NetpolRuleIR × Bool) := do
  let dir : Nayutar.Netpol.Direction :=
    match rec.get "direction" with | some (.enum "egress") => .egress | _ => .ingress
  let peer : PeerIR ←
    match rec.get "peerTenant", rec.get "peerCIDR" with
    | some (.str pt), none => .ok (.tenant pt)
    | none, some (.str pc) =>
      if (parseCIDR pc).isSome then .ok (.cidr pc) else .error .malformed
    | _, _ => .error .malformed
  let proto : Nayutar.Netpol.RuleProto :=
    match rec.get "protocol" with
    | some (.enum "tcp") => .tcp
    | some (.enum "udp") => .udp
    | some (.enum "icmp") => .icmp
    | _ => .any
  let ports : Option PortRangeIR ←
    match rec.get "ports" with
    | none => .ok none
    | some (.record pfs) =>
      match pfs.get "min", pfs.get "max" with
      | some (.int lo), some (.int hi) =>
        if lo > hi then .error .malformed
        else if proto != .tcp && proto != .udp then .error .malformed
        else .ok (some { min := lo, max := hi })
      | _, _ => .error .malformed
    | some _ => .error .malformed
  .ok ({ key := key, direction := dir, peer := peer, protocol := proto, ports := ports }, proto == .icmp)

def decodeCompletedNetpolRules : List Nayutar.OrderedSet.Entry → Except Error (List NetpolRuleIR × Bool)
  | [] => .ok ([], false)
  | e :: es => do
    let (r, ur) ← decodeCompletedNetpolRule e.key e.value
    let (tl, utl) ← decodeCompletedNetpolRules es
    .ok (r :: tl, ur || utl)

def decodeCompletedNetpolSpec (sf : Fields) : Except Error (NetpolSpecIR × Bool) := do
  let intra : Nayutar.Netpol.IntraTenantMode :=
    match sf.get "intraTenant" with | some (.enum "deny") => .deny | _ => .allow
  match sf.get "rules" with
  | none => .ok ({ intraTenant := intra, rules := [] }, false)
  | some (.record .nil) => .ok ({ intraTenant := intra, rules := [] }, false)
  | some (.record rfs) =>
    match Nayutar.OrderedSet.entries rfs with
    | .error _ => .error .malformed
    | .ok es => do
      let (rules, uRules) ← decodeCompletedNetpolRules es
      let uCanon := !(canonicalNetpolOrdersAux 0 es && canonicalNetpolRulesAux false 0 0 rules)
      .ok ({ intraTenant := intra, rules := rules }, uRules || uCanon)
  | some _ => .error .malformed

def decodeCompletedWorkloadStatus (stf : Fields) : Option WorkloadStatusIR × Bool :=
  let obs := match stf.get "observedGeneration" with | some (.int n) => some n | _ => none
  let conds := match stf.get "condition" with | some (.record cfs) => extractEnvelopeConds cfs | _ => []
  let uDesired := (stf.get "desiredUnits").isSome
  let current := match stf.get "currentUnits" with | some (.int n) => some n | _ => none
  let ready := match stf.get "readyUnits" with | some (.int n) => some n | _ => none
  let res : WorkloadStatusIR := {
    observedGeneration := obs, conditions := conds, currentUnits := current, readyUnits := ready
  }
  (if hasWorkloadStatusData res then some res else none, uDesired)

def allContainersZeroExited (cs : List ContainerStatusIR) : Bool :=
  !cs.isEmpty && cs.all (fun c => c.state == "exited" && c.lastExitCode == some 0)

def extractCompletedContainerStatuses : Fields → List ContainerStatusIR × Bool
  | .nil => ([], false)
  | .cons k (.record rec) rest =>
    let st := match rec.get "state" with | some (.enum s) => s | _ => "pending"
    let le := match rec.get "lastExitCode" with | some (.int n) => some n | _ => none
    let uEntry := st == "exited" && le.isNone
    let (tl, uTl) := extractCompletedContainerStatuses rest
    ({ name := k, state := st, lastExitCode := le } :: tl, uEntry || uTl)
  | .cons _ _ rest => extractCompletedContainerStatuses rest

def decodeCompletedUnitStatus (stf : Fields) : Option UnitStatusIR × Bool :=
  let obs := match stf.get "observedGeneration" with | some (.int n) => some n | _ => none
  let conds := match stf.get "condition" with | some (.record cfs) => extractEnvelopeConds cfs | _ => []
  let (phase, uPhase) :=
    match stf.get "phase" with
    | none => (none, false)
    | some (.enum "stopped") => (none, true)
    | some (.enum p) => (some p, false)
    | some _ => (none, false)
  let uAssigned := (stf.get "assignedNode").isSome
  let restart := match stf.get "restartCount" with | some (.int n) => some n | _ => none
  let lastExit := match stf.get "lastExitCode" with | some (.int n) => some n | _ => none
  let (containers, uCS) :=
    match stf.get "containers" with
    | some (.record cfs) =>
      if cfs.length == 0 then ([], false)
      else
        let uTooMany := cfs.length > maxContainers
        let (csList, uEntries) := extractCompletedContainerStatuses cfs
        (csList, uTooMany || uEntries)
    | _ => ([], false)
  let uCross :=
    match containers with
    | [] => restart.isSome || lastExit.isSome
    | [c] => lastExit != c.lastExitCode
    | _ =>
      let allZeroExited := phase == some "succeeded" && allContainersZeroExited containers
      if allZeroExited then lastExit != some 0 else lastExit.isSome
  let res : UnitStatusIR := {
    observedGeneration := obs, conditions := conds, phase := phase,
    restartCount := restart, lastExitCode := lastExit, containers := containers
  }
  (if hasUnitStatusData res then some res else none, uPhase || uAssigned || uCS || uCross)

def extractDataSpec (specOpt : Option Fields) : List (String × String) :=
  match specOpt with
  | none => []
  | some sf =>
    match sf.get "data" with
    | some (.record df) => extractKVFields df
    | _ => []

def decodeEnvelope (doc : Value) : Except Error EnvelopeIR := do
  match doc with
  | .record top =>
    if !fieldsKeysAllowed ["meta", "spec", "status"] top then .error .malformed
    else
      let metaFs : Fields ←
        match top.get "meta" with
        | some (.record m) => .ok m
        | _ => .error .malformed
      if (metaFs.get "namespace").isSome then .error .tenantBoundary
      else do
        let group ← decEnvGroup (metaFs.get "group")
        let kindStr ← decEnvKindStr (metaFs.get "kind")
        let rKind : ResourceKind ←
          match lookupEnvelopeKind group kindStr with
          | some rk => .ok rk
          | none => .error .unsupportedKind
        let _ ← decEnvName rKind (metaFs.get "name")
        if !Nayutar.Envelope.shape doc then .error .malformed
        else if !optIntRangeOk 1 Nayutar.OrderedSet.maxInt64 (metaFs.get "generation") then .error .malformed
        else if !optIntRangeOk 1 Nayutar.OrderedSet.maxInt64 (metaFs.get "revision") then .error .malformed
        else do
          let _ ← validateKindSchema rKind doc
          let completed := completeKindSchema rKind doc
          let _ ← validateKindSchema rKind completed
          match completed with
          | .record cTop =>
            let cMeta := match cTop.get "meta" with | some (.record m) => m | _ => .nil
            let envMeta := extractEnvelopeMeta rKind cMeta
            let specOpt : Option Fields := match cTop.get "spec" with | some (.record sf) => some sf | _ => none
            let statusOpt : Option Fields := match cTop.get "status" with | some (.record stf) => some stf | _ => none
            let uMeta :=
              (rKind == .workload && utf8ByteLen envMeta.name > krmLabelValueMaxLength) ||
              envMeta.labels.any (fun p => utf8ByteLen p.2 > krmLabelValueMaxLength)
            let (body, uBody) : BodyIR × Bool ←
              match rKind with
              | .workload =>
                match specOpt with
                | none => .error .malformed
                | some sf => do
                  let (ws, uSpec) ← decodeCompletedWorkloadSpec sf
                  let (st, uSt) := match statusOpt with | none => (none, false) | some stf => decodeCompletedWorkloadStatus stf
                  .ok (.workload ws st, uSpec || uSt)
              | .unit =>
                match specOpt with
                | none => .error .malformed
                | some sf => do
                  let (us, uSpec) ← decodeCompletedUnitSpec sf
                  let (st, uSt) := match statusOpt with | none => (none, false) | some stf => decodeCompletedUnitStatus stf
                  .ok (.unit us st, uSpec || uSt)
              | .secret =>
                .ok (.secret (extractDataSpec specOpt), statusOpt.isSome)
              | .configmap =>
                .ok (.configmap (extractDataSpec specOpt), statusOpt.isSome)
              | .networkpolicy =>
                match specOpt with
                | none => .error .malformed
                | some sf => do
                  let (ns, uSpec) ← decodeCompletedNetpolSpec sf
                  .ok (.networkpolicy ns, uSpec || statusOpt.isSome)
            if uMeta || uBody then .error .unsupportedFeature
            else if !refsValidInTenant completed then .error .refTarget
            else .ok { envMeta := envMeta, body := body }
          | _ => .error .malformed
  | _ => .error .malformed

/-! ### Encode `EnvelopeIR` → `Value` -/

def kvToFields : List (String × String) → Fields
  | [] => .nil
  | (k, v) :: rest => .cons k (.str v) (kvToFields rest)

def stringsToValues (xs : List String) : Values :=
  listToValues (xs.map Value.str)

def encodeEnvelopeMeta (m : MetaIR) : Fields :=
  Nayutar.Envelope.optField "generation" (m.generation.map Value.int)
    (Nayutar.Envelope.optField "group" ((kindGroup m.kind).map Value.str)
      (.cons "kind" (.str (kindName m.kind))
        (Nayutar.Envelope.optField "labels" (if m.labels.isEmpty then none else some (.record (kvToFields (sortKV m.labels))))
          (.cons "name" (.str m.name)
            (Nayutar.Envelope.optField "revision" (m.revision.map Value.int)
              (Nayutar.Envelope.optField "uid" (m.uid.map Value.str) .nil))))))

def mountToFields (m : MountIR) : Fields :=
  .cons "destination" (.str m.destination)
    (Nayutar.Envelope.optField "options" (if m.readOnly then some (.list (.cons (.str "ro") .nil)) else none)
      (.cons "source" (.str m.source) .nil))

def mountsToFields : List MountIR → Fields
  | [] => .nil
  | m :: ms => .cons m.key (.record (mountToFields m)) (mountsToFields ms)

def refsToFields : List RefIR → Fields
  | [] => .nil
  | r :: rs => .cons r.key (.ref r.toSegs) (refsToFields rs)

def containerToKeyedFields (c : ContainerSpecIR) : Fields :=
  Nayutar.Envelope.optField "args" (if c.args.isEmpty then none else some (.list (stringsToValues c.args)))
    (Nayutar.Envelope.optField "command" (if c.command.isEmpty then none else some (.list (stringsToValues c.command)))
      (Nayutar.Envelope.optField "env" (if c.env.isEmpty then none else some (.record (kvToFields (sortKV c.env))))
        (.cons "image" (.str c.image)
          (Nayutar.Envelope.optField "mounts" (if c.mounts.isEmpty then none else some (.record (mountsToFields (sortMounts c.mounts))))
            (.cons "name" (.str c.name)
              (Nayutar.Envelope.optField "workingDir" (c.workingDir.map Value.str) .nil))))))

def encodeEnvelopeContainers (cs : List ContainerSpecIR) : Fields :=
  match Nayutar.OrderedSet.fromKeyedSlice (cs.map containerToKeyedFields) "name" with
  | .ok cfs => cfs
  | .error _ => .nil

def encodeEnvelopeUnitTemplate (t : UnitTemplateIR) : Fields :=
  .cons "containers" (.record (encodeEnvelopeContainers t.containers))
    (.cons "restart" (.enum t.restart)
      (.cons "runtimeClass" (.str t.runtimeClass)
        (.cons "stopGraceMs" (.int t.stopGraceMs) .nil)))

def encodeWorkloadSpec (s : WorkloadSpecIR) : Fields :=
  Nayutar.Envelope.optField "refs" (if s.refs.isEmpty then none else some (.record (refsToFields (sortRefs s.refs))))
    (.cons "replicas" (.int s.replicas)
      (.cons "template" (.record (encodeEnvelopeUnitTemplate s.template)) .nil))

def encodeUnitSpec (s : UnitSpecIR) : Fields :=
  .cons "containers" (.record (encodeEnvelopeContainers s.template.containers))
    (Nayutar.Envelope.optField "owner" (s.owner.map (fun o => .ref ["workload.work.nayutar", o]))
      (Nayutar.Envelope.optField "placement"
        (s.placement.map (fun p => .record (.cons "epoch" (.int p.epoch) (.cons "node" (.str p.node) .nil))))
        (Nayutar.Envelope.optField "refs" (if s.refs.isEmpty then none else some (.record (refsToFields (sortRefs s.refs))))
          (.cons "restart" (.enum s.template.restart)
            (.cons "runtimeClass" (.str s.template.runtimeClass)
              (.cons "stopGraceMs" (.int s.template.stopGraceMs) .nil))))))

def dirToEnum : Nayutar.Netpol.Direction → String
  | .ingress => "ingress"
  | .egress => "egress"

def protoToEnum : Nayutar.Netpol.RuleProto → String
  | .any => "any"
  | .tcp => "tcp"
  | .udp => "udp"
  | .icmp => "icmp"

def intraToEnum : Nayutar.Netpol.IntraTenantMode → String
  | .allow => "allow"
  | .deny => "deny"

def netpolRuleToKeyedFields (r : NetpolRuleIR) : Fields :=
  let peerFields : Fields :=
    match r.peer with
    | .tenant pt => .cons "peerTenant" (.str pt) .nil
    | .cidr pc => .cons "peerCIDR" (.str pc) .nil
  let portsOpt : Option Value :=
    r.ports.map (fun pr => .record (.cons "max" (.int pr.max) (.cons "min" (.int pr.min) .nil)))
  .cons "name" (.str r.key)
    (.cons "direction" (.enum (dirToEnum r.direction))
      (match peerFields with
        | .cons pk pv _ =>
          .cons pk pv
            (Nayutar.Envelope.optField "ports" portsOpt
              (.cons "protocol" (.enum (protoToEnum r.protocol)) .nil))
        | .nil => .nil))

def encodeNetpolSpec (s : NetpolSpecIR) : Fields :=
  let rulesOpt : Option Value :=
    if s.rules.isEmpty then none
    else
      match Nayutar.OrderedSet.fromKeyedSlice (s.rules.map netpolRuleToKeyedFields) "name" with
      | .ok rfs => some (.record rfs)
      | .error _ => none
  .cons "intraTenant" (.enum (intraToEnum s.intraTenant))
    (Nayutar.Envelope.optField "rules" rulesOpt .nil)

def condToFields (c : CondIR) : Fields :=
  .cons "reason" (.str c.reason)
    (Nayutar.Envelope.optField "since" (c.since.map Value.str)
      (.cons "state" (.enum c.state) .nil))

def condsToFields : List CondIR → Fields
  | [] => .nil
  | c :: cs => .cons c.condType (.record (condToFields c)) (condsToFields cs)

def encodeWorkloadStatus (s : WorkloadStatusIR) : Fields :=
  Nayutar.Envelope.optField "condition" (if s.conditions.isEmpty then none else some (.record (condsToFields (sortConds s.conditions))))
    (Nayutar.Envelope.optField "currentUnits" (s.currentUnits.map Value.int)
      (Nayutar.Envelope.optField "observedGeneration" (s.observedGeneration.map Value.int)
        (Nayutar.Envelope.optField "readyUnits" (s.readyUnits.map Value.int) .nil)))

def containerStatusToFields (c : ContainerStatusIR) : Fields :=
  Nayutar.Envelope.optField "lastExitCode" (c.lastExitCode.map Value.int)
    (.cons "state" (.enum c.state) .nil)

def containerStatusesToFields : List ContainerStatusIR → Fields
  | [] => .nil
  | c :: cs => .cons c.name (.record (containerStatusToFields c)) (containerStatusesToFields cs)

def encodeUnitStatus (s : UnitStatusIR) : Fields :=
  Nayutar.Envelope.optField "condition" (if s.conditions.isEmpty then none else some (.record (condsToFields (sortConds s.conditions))))
    (Nayutar.Envelope.optField "containers"
      (if s.containers.isEmpty then none else some (.record (containerStatusesToFields (sortContainerStatuses s.containers))))
      (Nayutar.Envelope.optField "lastExitCode" (s.lastExitCode.map Value.int)
        (Nayutar.Envelope.optField "observedGeneration" (s.observedGeneration.map Value.int)
          (Nayutar.Envelope.optField "phase" (s.phase.map Value.enum)
            (Nayutar.Envelope.optField "restartCount" (s.restartCount.map Value.int) .nil)))))

def encodeEnvelope (ir : EnvelopeIR) : Value :=
  let metaVal := Value.record (encodeEnvelopeMeta ir.envMeta)
  match ir.body with
  | .workload ws st =>
    let stOpt := st.bind (fun x => if hasWorkloadStatusData x then some (.record (encodeWorkloadStatus x)) else none)
    .record (.cons "meta" metaVal (.cons "spec" (.record (encodeWorkloadSpec ws))
      (Nayutar.Envelope.optField "status" stOpt .nil)))
  | .unit us st =>
    let stOpt := st.bind (fun x => if hasUnitStatusData x then some (.record (encodeUnitStatus x)) else none)
    .record (.cons "meta" metaVal (.cons "spec" (.record (encodeUnitSpec us))
      (Nayutar.Envelope.optField "status" stOpt .nil)))
  | .secret dm =>
    let spOpt := if dm.isEmpty then none else some (.record (.cons "data" (.record (kvToFields (sortKV dm))) .nil))
    .record (.cons "meta" metaVal (Nayutar.Envelope.optField "spec" spOpt .nil))
  | .configmap dm =>
    let spOpt := if dm.isEmpty then none else some (.record (.cons "data" (.record (kvToFields (sortKV dm))) .nil))
    .record (.cons "meta" metaVal (Nayutar.Envelope.optField "spec" spOpt .nil))
  | .networkpolicy ns =>
    .record (.cons "meta" metaVal (.cons "spec" (.record (encodeNetpolSpec ns)) .nil))

/-! ### KRM Codec (`KrmValue` ↔ `EnvelopeIR`) -/

def joinDot (prefixStr key : String) : String :=
  if prefixStr == "" then key else prefixStr ++ "." ++ key

def checkExtraKrmFields (mode : Mode) (prefixStr : String) (allowed : List String) :
    KrmFields → Except Error (List String)
  | .nil => .ok []
  | .cons k _ rest => do
    let tl ← checkExtraKrmFields mode prefixStr allowed rest
    if allowed.contains k then .ok tl
    else
      match mode with
      | .strict => .error .unsupportedFeature
      | .oracleProject => .ok (joinDot prefixStr k :: tl)

def decodeKrmKV (checkKey : String → Bool) : KrmFields → Except Error (List (String × String))
  | .nil => .ok []
  | .cons k v rest =>
    if !checkKey k then .error .malformed
    else
      match v with
      | .str s => do
        let tl ← decodeKrmKV checkKey rest
        .ok ((k, s) :: tl)
      | _ => .error .malformed

def decodeKrmLabels : KrmFields → Except Error (List (String × String))
  | .nil => .ok []
  | .cons k (.str s) rest =>
    if utf8ByteLen s > krmLabelValueMaxLength then .error .malformed
    else do
      let tl ← decodeKrmLabels rest
      .ok ((k, s) :: tl)
  | .cons _ _ _ => .error .malformed

def isCanonicalWorkloadLabels (fs : KrmFields) (name : String) : Bool :=
  match fs with
  | .cons k (.str v) .nil => k == workloadSelectorLabelKey && v == name
  | _ => false

def decodeKrmStringList : List KrmValue → Except Error (List String)
  | [] => .ok []
  | .str s :: rest => do
    let tl ← decodeKrmStringList rest
    .ok (s :: tl)
  | _ :: _ => .error .malformed

def decKrmOptLabels : Option KrmValue → Except Error (List (String × String))
  | none => .ok []
  | some (.obj lfs) => decodeKrmLabels lfs
  | some _ => .error .malformed

def decKrmOptUID : Option KrmValue → Except Error (Option String)
  | none => .ok none
  | some (.str u) => if Nayutar.Envelope.isUID u then .ok (some u) else .error .malformed
  | some _ => .error .malformed

def decKrmOptIntRange (lo hi : Int) : Option KrmValue → Except Error (Option Int)
  | none => .ok none
  | some (.int n) => if decide (lo ≤ n ∧ n ≤ hi) then .ok (some n) else .error .malformed
  | some _ => .error .malformed

def decKrmOptInt64 : Option KrmValue → Except Error (Option Int)
  | none => .ok none
  | some (.int n) => if Nayutar.OrderedSet.inInt64 n then .ok (some n) else .error .malformed
  | some _ => .error .malformed

def decKrmOptRev : Option KrmValue → Except Error (Option Int)
  | none => .ok none
  | some (.str rv) =>
    match parsePosIntStr rv with
    | some r => .ok (some r)
    | none => .error .malformed
  | some _ => .error .malformed

def decKrmOptOwnerRef (mode : Mode) (rKind : ResourceKind) (v : Option KrmValue) :
    Except Error (Option String × List String) :=
  if rKind != .unit || mode != .oracleProject then .ok (none, [])
  else
    match v with
    | none => .ok (none, [])
    | some (.arr orArr) =>
      match krmArrayToList orArr with
      | [.obj refObj] =>
        if (refObj.get "namespace").isSome then .error .tenantBoundary
        else
          match refObj.get "apiVersion", refObj.get "kind", refObj.get "name" with
          | some (.str oApi), some (.str oKind), some (.str oName) =>
            if oApi != "apps/v1" || oKind != "ReplicaSet" then
              .ok (none, ["metadata.ownerReferences"])
            else if oName.toList.contains '/' then .error .tenantBoundary
            else if (Nayutar.Refs.parse ["workload.work.nayutar", oName]).isNone then .error .malformed
            else do
              let dr ← checkExtraKrmFields mode "metadata.ownerReferences[0]" ["apiVersion", "kind", "name"] refObj
              .ok (some oName, dr)
          | _, _, _ => .error .malformed
      | [_] => .error .malformed
      | _ => .ok (none, ["metadata.ownerReferences"])
    | some _ => .error .malformed

def decodeKrmMetadata (mode : Mode) (rKind : ResourceKind) (m : KrmFields) :
    Except Error (String × MetaIR × Option String × List String) := do
  let tenant : String ←
    match m.get "namespace" with
    | some (.str ns) =>
      if Nayutar.Netpol.isValidTenantName ns then .ok ns else .error .tenantBoundary
    | _ => .error .tenantBoundary
  let name : String ←
    match m.get "name" with
    | some (.str n) =>
      if Nayutar.Envelope.keyOk (kindGroup rKind) (kindName rKind) n then
        if rKind == .networkpolicy && n == defaultDenyPolicyName then .error .malformed
        else .ok n
      else .error .malformed
    | _ => .error .malformed
  let allowedMeta :=
    if rKind == .unit && mode == .oracleProject then
      ["generation", "labels", "name", "namespace", "ownerReferences", "resourceVersion", "uid"]
    else
      ["generation", "labels", "name", "namespace", "resourceVersion", "uid"]
  let d0 ← checkExtraKrmFields mode "metadata" allowedMeta m
  let labels ← decKrmOptLabels (m.get "labels")
  let uid ← decKrmOptUID (m.get "uid")
  let gen ← decKrmOptIntRange 1 Nayutar.OrderedSet.maxInt64 (m.get "generation")
  let rev ← decKrmOptRev (m.get "resourceVersion")
  let (owner, d1) ← decKrmOptOwnerRef mode rKind (m.get "ownerReferences")
  let envMeta : MetaIR := {
    kind := rKind, name := name, labels := labels,
    uid := uid, generation := gen, revision := rev
  }
  .ok (tenant, envMeta, owner, d0 ++ d1)

def krmFieldsKeysOnly (allowed : List String) : KrmFields → Bool
  | .nil => true
  | .cons k _ rest => allowed.contains k && krmFieldsKeysOnly allowed rest

def decodeKrmKeyRefObj (mode : Mode) (path envName : String) (tk : RefTargetKind) (refObj : KrmFields) :
    Except Error (RefIR × List String) := do
  if (refObj.get "namespace").isSome then .error .tenantBoundary
  else do
    let d ← checkExtraKrmFields mode path ["key", "name"] refObj
    match refObj.get "name", refObj.get "key" with
    | some (.str n), some (.str k) =>
      if n.toList.contains '/' then .error .tenantBoundary
      else if !isDataKey k then .error .malformed
      else
        match Nayutar.Refs.parse [tk.qkind, n, "spec", "data", k] with
        | some p =>
          if p.obj.group == "core" && p.obj.kind == tk.qkind && p.obj.name == n && p.leaf == ["spec", "data", k] then
            .ok ({ key := envName, targetKind := tk, targetName := n, dataKey := some k }, d)
          else .error .malformed
        | none => .error .malformed
    | _, _ => .error .malformed

def decodeKrmValueFrom (mode : Mode) (prefixStr envName : String) (vf : KrmFields) :
    Except Error (RefIR × List String) :=
  if !krmFieldsKeysOnly ["secretKeyRef", "configMapKeyRef"] vf then .error .unsupportedFeature
  else
    match vf.get "secretKeyRef", vf.get "configMapKeyRef" with
    | some (.obj refObj), none =>
      decodeKrmKeyRefObj mode (prefixStr ++ ".secretKeyRef") envName .secret refObj
    | none, some (.obj refObj) =>
      decodeKrmKeyRefObj mode (prefixStr ++ ".configMapKeyRef") envName .configmap refObj
    | _, _ => .error .malformed

def validateKrmMultiValueFrom (mode : Mode) (prefixStr : String) (vf : KrmFields) :
    Except Error Unit :=
  if !krmFieldsKeysOnly ["secretKeyRef", "configMapKeyRef", "fieldRef", "resourceFieldRef"] vf then
    .error .unsupportedFeature
  else
    match vf.get "secretKeyRef", vf.get "configMapKeyRef", vf.get "fieldRef", vf.get "resourceFieldRef" with
    | some (.obj refObj), none, none, none => do
      if (refObj.get "namespace").isSome then .error .tenantBoundary
      else do
        match refObj.get "optional" with
        | none => pure ()
        | some (.bool _) => pure ()
        | some _ => .error .malformed
        match refObj.get "name", refObj.get "key" with
        | some (.str n), some (.str k) =>
          if n.toList.contains '/' then .error .tenantBoundary
          else if !isDataKey k then .error .malformed
          else
            match Nayutar.Refs.parse ["secret", n, "spec", "data", k] with
            | some p =>
              if p.obj.group == "core" && p.obj.kind == "secret" && p.obj.name == n && p.leaf == ["spec", "data", k] then do
                let _ ← checkExtraKrmFields mode (prefixStr ++ ".secretKeyRef") ["key", "name", "optional"] refObj
                .ok ()
              else .error .malformed
            | none => .error .malformed
        | _, _ => .error .malformed
    | none, some (.obj refObj), none, none => do
      if (refObj.get "namespace").isSome then .error .tenantBoundary
      else do
        match refObj.get "optional" with
        | none => pure ()
        | some (.bool _) => pure ()
        | some _ => .error .malformed
        match refObj.get "name", refObj.get "key" with
        | some (.str n), some (.str k) =>
          if n.toList.contains '/' then .error .tenantBoundary
          else if !isDataKey k then .error .malformed
          else
            match Nayutar.Refs.parse ["configmap", n, "spec", "data", k] with
            | some p =>
              if p.obj.group == "core" && p.obj.kind == "configmap" && p.obj.name == n && p.leaf == ["spec", "data", k] then do
                let _ ← checkExtraKrmFields mode (prefixStr ++ ".configMapKeyRef") ["key", "name", "optional"] refObj
                .ok ()
              else .error .malformed
            | none => .error .malformed
        | _, _ => .error .malformed
    | none, none, some (.obj refObj), none => do
      match refObj.get "fieldPath" with
      | some (.str fp) =>
        if fp == "" then .error .malformed
        else do
          match refObj.get "apiVersion" with
          | none => pure ()
          | some (.str _) => pure ()
          | some _ => .error .malformed
          let _ ← checkExtraKrmFields mode (prefixStr ++ ".fieldRef") ["apiVersion", "fieldPath"] refObj
          .ok ()
      | _ => .error .malformed
    | none, none, none, some (.obj refObj) => do
      match refObj.get "resource" with
      | some (.str r) =>
        if r == "" then .error .malformed
        else do
          match refObj.get "containerName" with
          | none => pure ()
          | some (.str _) => pure ()
          | some _ => .error .malformed
          match refObj.get "divisor" with
          | none => pure ()
          | some (.str d) => if d == "" then .error .malformed else pure ()
          | some (.int n) => if decide (0 ≤ n) then pure () else .error .malformed
          | some _ => .error .malformed
          let _ ← checkExtraKrmFields mode (prefixStr ++ ".resourceFieldRef") ["containerName", "divisor", "resource"] refObj
          .ok ()
      | _ => .error .malformed
    | _, _, _, _ => .error .malformed

def decodeKrmEnvAux (mode : Mode) (prefixStr : String) (allowRefs : Bool) (seen : List String) :
    List KrmValue → Except Error (List (String × String) × List RefIR × List String)
  | [] => .ok ([], [], [])
  | .obj eObj :: rest => do
    let name : String ←
      match eObj.get "name" with
      | some (.str n) => .ok n
      | _ => .error .malformed
    if seen.contains name then .error .malformed
    else
      match eObj.get "value", eObj.get "valueFrom" with
      | some _, some _ => .error .malformed
      | valOpt, none =>
        if !isEnvKey name then .error .malformed
        else do
          let valStr : String ←
            match valOpt with
            | none => .ok krmDefaultEnvVarValue
            | some (.str s) => .ok s
            | some _ => .error .malformed
          if containsDollarParen valStr then
            match mode with
            | .strict => .error .unsupportedFeature
            | .oracleProject => do
              let (ep, er, dr) ← decodeKrmEnvAux mode prefixStr allowRefs (name :: seen) rest
              .ok (ep, er, (prefixStr ++ "." ++ name) :: dr)
          else do
            let d0 ← checkExtraKrmFields mode (prefixStr ++ "." ++ name) ["name", "value", "valueFrom"] eObj
            let (ep, er, dr) ← decodeKrmEnvAux mode prefixStr allowRefs (name :: seen) rest
            .ok ((name, valStr) :: ep, er, d0 ++ dr)
      | none, some (.obj vfObj) =>
        if !isDataKey name then .error .malformed
        else do
          let d0 ← checkExtraKrmFields mode (prefixStr ++ "." ++ name) ["name", "value", "valueFrom"] eObj
          if !allowRefs then do
            validateKrmMultiValueFrom mode (prefixStr ++ "." ++ name ++ ".valueFrom") vfObj
            match mode with
            | .strict => .error .unsupportedFeature
            | .oracleProject => do
              let (ep, er, dr) ← decodeKrmEnvAux mode prefixStr allowRefs (name :: seen) rest
              .ok (ep, er, (prefixStr ++ "." ++ name) :: dr)
          else do
            let (r, d1) ← decodeKrmValueFrom mode (prefixStr ++ "." ++ name ++ ".valueFrom") name vfObj
            let (ep, er, dr) ← decodeKrmEnvAux mode prefixStr allowRefs (name :: seen) rest
            .ok (ep, r :: er, d0 ++ d1 ++ dr)
      | none, some _ => .error .malformed
  | _ :: _ => .error .malformed

def decodeKrmObjRef (mode : Mode) (path key : String) (tk : RefTargetKind) (refObj : KrmFields) :
    Except Error (RefIR × List String) := do
  if (refObj.get "namespace").isSome then .error .tenantBoundary
  else do
    let d ← checkExtraKrmFields mode path ["name"] refObj
    match refObj.get "name" with
    | some (.str n) =>
      if n.toList.contains '/' then .error .tenantBoundary
      else
        match Nayutar.Refs.parse [tk.qkind, n] with
        | some p =>
          if p.obj.group == "core" && p.obj.kind == tk.qkind && p.obj.name == n && p.leaf.isEmpty then
            .ok ({ key := key, targetKind := tk, targetName := n, dataKey := none }, d)
          else .error .malformed
        | none => .error .malformed
    | _ => .error .malformed

def decodeKrmEnvFromAux (mode : Mode) (prefixStr : String) (seenRefKeys : List String) :
    List KrmValue → Except Error (List RefIR × List String)
  | [] => .ok ([], [])
  | .obj eObj :: rest => do
    if !krmFieldsKeysOnly ["prefix", "secretRef", "configMapRef"] eObj then
      .error .unsupportedFeature
    else
      let key : String ←
        match eObj.get "prefix" with
        | some (.str p) => if isDataKey p then .ok p else .error .malformed
        | _ => .error .malformed
      if seenRefKeys.contains key then .error .malformed
      else
        match eObj.get "secretRef", eObj.get "configMapRef" with
        | some (.obj refObj), none => do
          let (r, d0) ← decodeKrmObjRef mode (prefixStr ++ "." ++ key ++ ".secretRef") key .secret refObj
          let (tl, dr) ← decodeKrmEnvFromAux mode prefixStr (key :: seenRefKeys) rest
          .ok (r :: tl, d0 ++ dr)
        | none, some (.obj refObj) => do
          let (r, d0) ← decodeKrmObjRef mode (prefixStr ++ "." ++ key ++ ".configMapRef") key .configmap refObj
          let (tl, dr) ← decodeKrmEnvFromAux mode prefixStr (key :: seenRefKeys) rest
          .ok (r :: tl, d0 ++ dr)
        | _, _ => .error .malformed
  | _ :: _ => .error .malformed

def decodeKrmVolumesAux (mode : Mode) (prefixStr : String) (seen : List String) :
    List KrmValue → Except Error (List (String × String) × List String × List String)
  | [] => .ok ([], [], [])
  | .obj vObj :: rest => do
    let vName : String ←
      match vObj.get "name" with
      | some (.str n) => if isMountKey n then .ok n else .error .malformed
      | _ => .error .malformed
    if seen.contains vName then .error .malformed
    else
      match vObj.get "hostPath" with
      | none =>
        match mode with
        | .strict => .error .unsupportedFeature
        | .oracleProject => do
          let (hps, dvs, dr) ← decodeKrmVolumesAux mode prefixStr (vName :: seen) rest
          .ok (hps, vName :: dvs, (prefixStr ++ ".volumes." ++ vName) :: dr)
      | some (.obj hpObj) => do
        let d0 ← checkExtraKrmFields mode (prefixStr ++ ".volumes." ++ vName) ["hostPath", "name"] vObj
        let d1 ← checkExtraKrmFields mode (prefixStr ++ ".volumes." ++ vName ++ ".hostPath") ["path"] hpObj
        let pathStr : String ←
          match hpObj.get "path" with
          | some (.str p) => if p == "" then .error .malformed else .ok p
          | _ => .error .malformed
        let (hps, dvs, dr) ← decodeKrmVolumesAux mode prefixStr (vName :: seen) rest
        .ok ((vName, pathStr) :: hps, dvs, d0 ++ d1 ++ dr)
      | some _ => .error .malformed
  | _ :: _ => .error .malformed

def decodeKrmVolumeMountsAux (mode : Mode) (prefixStr : String)
    (volumes : List (String × String)) (droppedVols : List String)
    (seenKey seenDest : List String) :
    List KrmValue → Except Error (List MountIR × List String × List String)
  | [] => .ok ([], [], [])
  | .obj mObj :: rest => do
    let mName : String ←
      match mObj.get "name" with
      | some (.str n) => if isMountKey n then .ok n else .error .malformed
      | _ => .error .malformed
    if mode == .oracleProject && droppedVols.contains mName then do
      let (ms, uv, dr) ← decodeKrmVolumeMountsAux mode prefixStr volumes droppedVols seenKey seenDest rest
      .ok (ms, uv, (prefixStr ++ "." ++ mName) :: dr)
    else if seenKey.contains mName then .error .malformed
    else do
      let d0 ← checkExtraKrmFields mode (prefixStr ++ "." ++ mName) ["mountPath", "name", "readOnly"] mObj
      let dest : String ←
        match mObj.get "mountPath" with
        | some (.str mp) => if mp == "" then .error .malformed else .ok mp
        | _ => .error .malformed
      if seenDest.contains dest then .error .malformed
      else
        match lookupKV mName volumes with
        | none => .error .malformed
        | some src => do
          let ro : Bool ←
            match mObj.get "readOnly" with
            | none => .ok false
            | some (.bool b) => .ok b
            | some _ => .error .malformed
          let (ms, uv, dr) ←
            decodeKrmVolumeMountsAux mode prefixStr volumes droppedVols
              (mName :: seenKey) (dest :: seenDest) rest
          .ok ({ key := mName, source := src, destination := dest, readOnly := ro } :: ms,
               mName :: uv, d0 ++ dr)
  | _ :: _ => .error .malformed

def checkUnmountedVolumes (mode : Mode) (prefixStr : String) (usedVols : List String) :
    List (String × String) → Except Error (List String)
  | [] => .ok []
  | (vName, _) :: rest => do
    if usedVols.contains vName then
      checkUnmountedVolumes mode prefixStr usedVols rest
    else
      match mode with
      | .strict => .error .unsupportedFeature
      | .oracleProject => do
        let tl ← checkUnmountedVolumes mode prefixStr usedVols rest
        .ok ((prefixStr ++ ".volumes." ++ vName) :: tl)

def decKrmOptStrList : Option KrmValue → Except Error (List String)
  | none => .ok []
  | some (.arr items) => decodeKrmStringList (krmArrayToList items)
  | some _ => .error .malformed

def decKrmOptNonEmptyStr : Option KrmValue → Except Error (Option String)
  | none => .ok none
  | some (.str w) => if w == "" then .error .malformed else .ok (some w)
  | some _ => .error .malformed

def decKrmOptEnv (mode : Mode) (prefixStr : String) (allowRefs : Bool) :
    Option KrmValue → Except Error (List (String × String) × List RefIR × List String)
  | none => .ok ([], [], [])
  | some (.arr items) => decodeKrmEnvAux mode prefixStr allowRefs [] (krmArrayToList items)
  | some _ => .error .malformed

def validateKrmMultiEnvFromAux (mode : Mode) (prefixStr : String) :
    List KrmValue → Except Error Unit
  | [] => .ok ()
  | .obj eObj :: rest => do
    if !krmFieldsKeysOnly ["prefix", "secretRef", "configMapRef"] eObj then
      .error .unsupportedFeature
    else do
      match eObj.get "prefix" with
      | none => pure ()
      | some (.str p) => if p == "" || isDataKey p then pure () else .error .malformed
      | some _ => .error .malformed
      match eObj.get "secretRef", eObj.get "configMapRef" with
      | some (.obj refObj), none => do
        if (refObj.get "namespace").isSome then .error .tenantBoundary
        else do
          match refObj.get "optional" with
          | none => pure ()
          | some (.bool _) => pure ()
          | some _ => .error .malformed
          match refObj.get "name" with
          | some (.str n) =>
            if n.toList.contains '/' then .error .tenantBoundary
            else
              match Nayutar.Refs.parse ["secret", n] with
              | some p =>
                if p.obj.group == "core" && p.obj.kind == "secret" && p.obj.name == n && p.leaf.isEmpty then do
                  let _ ← checkExtraKrmFields mode (prefixStr ++ ".secretRef") ["name", "optional"] refObj
                  validateKrmMultiEnvFromAux mode prefixStr rest
                else .error .malformed
              | none => .error .malformed
          | _ => .error .malformed
      | none, some (.obj refObj) => do
        if (refObj.get "namespace").isSome then .error .tenantBoundary
        else do
          match refObj.get "optional" with
          | none => pure ()
          | some (.bool _) => pure ()
          | some _ => .error .malformed
          match refObj.get "name" with
          | some (.str n) =>
            if n.toList.contains '/' then .error .tenantBoundary
            else
              match Nayutar.Refs.parse ["configmap", n] with
              | some p =>
                if p.obj.group == "core" && p.obj.kind == "configmap" && p.obj.name == n && p.leaf.isEmpty then do
                  let _ ← checkExtraKrmFields mode (prefixStr ++ ".configMapRef") ["name", "optional"] refObj
                  validateKrmMultiEnvFromAux mode prefixStr rest
                else .error .malformed
              | none => .error .malformed
          | _ => .error .malformed
      | _, _ => .error .malformed
  | _ :: _ => .error .malformed

def decKrmOptEnvFrom (mode : Mode) (prefixStr : String) (allowRefs : Bool) (seenKeys : List String) :
    Option KrmValue → Except Error (List RefIR × List String)
  | none => .ok ([], [])
  | some (.arr items) =>
    if allowRefs then
      decodeKrmEnvFromAux mode prefixStr seenKeys (krmArrayToList items)
    else do
      let xs := krmArrayToList items
      validateKrmMultiEnvFromAux mode prefixStr xs
      if xs.isEmpty then .ok ([], [])
      else
        match mode with
        | .strict => .error .unsupportedFeature
        | .oracleProject => .ok ([], [prefixStr])
  | some _ => .error .malformed

def decKrmOptVolMounts (mode : Mode) (prefixStr : String)
    (volumes : List (String × String)) (droppedVols : List String) :
    Option KrmValue → Except Error (List MountIR × List String × List String)
  | none => .ok ([], [], [])
  | some (.arr items) =>
    decodeKrmVolumeMountsAux mode prefixStr volumes droppedVols [] [] (krmArrayToList items)
  | some _ => .error .malformed

def decodeKrmContainer (mode : Mode) (prefixStr name : String) (cObj : KrmFields)
    (allowRefs : Bool) (volumes : List (String × String)) (droppedVols : List String) :
    Except Error (ContainerSpecIR × List RefIR × List String × List String) := do
  let d0 ← checkExtraKrmFields mode prefixStr
    ["args", "command", "env", "envFrom", "image", "name", "volumeMounts", "workingDir"] cObj
  let image : String ←
    match cObj.get "image" with
    | some (.str s) => if s == "" then .error .malformed else .ok s
    | _ => .error .malformed
  let command ← decKrmOptStrList (cObj.get "command")
  let args ← decKrmOptStrList (cObj.get "args")
  let workingDir ← decKrmOptNonEmptyStr (cObj.get "workingDir")
  let (envPairs, envRefs, d1) ← decKrmOptEnv mode (prefixStr ++ ".env") allowRefs (cObj.get "env")
  let (fromRefs, d2) ← decKrmOptEnvFrom mode (prefixStr ++ ".envFrom") allowRefs (envRefs.map RefIR.key) (cObj.get "envFrom")
  let (mounts, usedVols, d3) ← decKrmOptVolMounts mode (prefixStr ++ ".volumeMounts") volumes droppedVols (cObj.get "volumeMounts")
  let c : ContainerSpecIR := {
    name := name
    image := image
    command := command
    args := args
    env := sortKV envPairs
    mounts := sortMounts mounts
    workingDir := workingDir
  }
  .ok (c, sortRefs (envRefs ++ fromRefs), usedVols, d0 ++ d1 ++ d2 ++ d3)

def decKrmOptEmptyArr (mode : Mode) (path : String) : Option KrmValue → Except Error (List String)
  | none => .ok []
  | some (.arr .nil) =>
    match mode with
    | .strict => .error .unsupportedFeature
    | .oracleProject => .ok [path]
  | some (.arr (.cons _ _)) => .error .unsupportedFeature
  | some _ => .error .malformed

def decKrmOptVolumes (mode : Mode) (prefixStr : String) :
    Option KrmValue → Except Error (List (String × String) × List String × List String)
  | none => .ok ([], [], [])
  | some (.arr items) => decodeKrmVolumesAux mode prefixStr [] (krmArrayToList items)
  | some _ => .error .malformed

def decKrmRestart (requireAlwaysRestart : Bool) : Option KrmValue → Except Error String
  | none => .ok krmDefaultRestartEnum
  | some (.str "Always") => .ok "always"
  | some (.str "Never") => if requireAlwaysRestart then .error .malformed else .ok "never"
  | some (.str "OnFailure") => if requireAlwaysRestart then .error .malformed else .ok "onFailure"
  | some _ => .error .malformed

def decKrmStopGrace : Option KrmValue → Except Error Int
  | none => .ok krmDefaultStopGraceMs
  | some (.int s) =>
    if decide (0 ≤ s ∧ s ≤ maxStopGraceS) then .ok (s * 1000)
    else .error .malformed
  | some _ => .error .malformed

def decKrmOptPlacement (mode : Mode) (prefixStr : String) (allowNodeName : Bool)
    (v : Option KrmValue) : Except Error (Option PlacementIR × List String) :=
  if !allowNodeName then .ok (none, [])
  else
    match v with
    | none => .ok (none, [])
    | some (.str nn) =>
      if nn == "" then
        match mode with
        | .strict => .error .unsupportedFeature
        | .oracleProject => .ok (none, [prefixStr ++ ".nodeName"])
      else if Nayutar.Netpol.isValidTenantName nn then
        .ok (some { node := nn, epoch := 1 }, [])
      else if isValidNodeSubdomain nn then
        match mode with
        | .strict => .error .unsupportedFeature
        | .oracleProject => .ok (none, [prefixStr ++ ".nodeName"])
      else .error .malformed
    | some _ => .error .malformed

def decKrmRuntimeClassRaw : Option KrmValue → Except Error (Option String)
  | none => .ok none
  | some (.str s) =>
    if Nayutar.Netpol.isValidTenantName s || isValidNodeSubdomain s then .ok (some s)
    else .error .malformed
  | some _ => .error .malformed

def parseKrmContainersPass1 (seen : List String) :
    List KrmValue → Except Error (List (String × KrmFields))
  | [] => .ok []
  | .obj cObj :: rest => do
    let cName : String ←
      match cObj.get "name" with
      | some (.str n) =>
        if !Nayutar.Netpol.isValidTenantName n then .error .malformed else .ok n
      | _ => .error .malformed
    if seen.contains cName then .error .malformed
    else do
      let tl ← parseKrmContainersPass1 (cName :: seen) rest
      .ok ((cName, cObj) :: tl)
  | _ :: _ => .error .malformed

def decodeKrmContainersLoop (mode : Mode) (prefixStr : String) (allowRefs : Bool)
    (volumes : List (String × String)) (droppedVols : List String) (idx : Nat) :
    List (String × KrmFields) →
    Except Error (List ContainerSpecIR × List RefIR × List String × List String)
  | [] => .ok ([], [], [], [])
  | (cName, cObj) :: rest => do
    let cPath := prefixStr ++ ".containers[" ++ natToDecStr idx ++ "]"
    let (cs, cRefs, uv, dr) ← decodeKrmContainer mode cPath cName cObj allowRefs volumes droppedVols
    let (csTl, refsTl, uvTl, drTl) ← decodeKrmContainersLoop mode prefixStr allowRefs volumes droppedVols (idx + 1) rest
    .ok (cs :: csTl, if allowRefs then cRefs else refsTl, uv ++ uvTl, dr ++ drTl)

def decKrmRuntimeClassDefault (mode : Mode) (prefixStr : String) :
    Option String → Except Error (String × List String)
  | none => .ok (krmDefaultRuntimeClass, [])
  | some rc =>
    if rc == defaultRuntimeClass || !Nayutar.Netpol.isValidTenantName rc then
      match mode with
      | .strict => .error .unsupportedFeature
      | .oracleProject => .ok (krmDefaultRuntimeClass, [prefixStr ++ ".runtimeClassName"])
    else .ok (rc, [])

def decodeKrmPodSpec (mode : Mode) (prefixStr : String) (allowNodeName requireAlwaysRestart : Bool)
    (specObj : KrmFields) :
    Except Error (UnitTemplateIR × List RefIR × Option PlacementIR × List String) := do
  let stopGraceMs ← decKrmStopGrace (specObj.get "terminationGracePeriodSeconds")
  let rcRaw ← decKrmRuntimeClassRaw (specObj.get "runtimeClassName")
  let restart ← decKrmRestart requireAlwaysRestart (specObj.get "restartPolicy")
  let dInit ← decKrmOptEmptyArr mode (prefixStr ++ ".initContainers") (specObj.get "initContainers")
  let dEph ← decKrmOptEmptyArr mode (prefixStr ++ ".ephemeralContainers") (specObj.get "ephemeralContainers")
  let allowed :=
    if allowNodeName then
      ["containers", "ephemeralContainers", "initContainers", "nodeName",
       "restartPolicy", "runtimeClassName", "terminationGracePeriodSeconds", "volumes"]
    else
      ["containers", "ephemeralContainers", "initContainers",
       "restartPolicy", "runtimeClassName", "terminationGracePeriodSeconds", "volumes"]
  let d0 ← checkExtraKrmFields mode prefixStr allowed specObj
  let rawContainers : List KrmValue ←
    match specObj.get "containers" with
    | some (.arr .nil) => .error .malformed
    | some (.arr items) => .ok (krmArrayToList items)
    | _ => .error .malformed
  let parsedContainers ← parseKrmContainersPass1 [] rawContainers
  if parsedContainers.length > maxContainers then
    .error .unsupportedFeature
  else do
    let (volumes, droppedVols, d1) ← decKrmOptVolumes mode prefixStr (specObj.get "volumes")
    let allowRefs := parsedContainers.length == 1
    let (containers, refList, usedVols, d2) ←
      decodeKrmContainersLoop mode prefixStr allowRefs volumes droppedVols 0 parsedContainers
    let d3 ← checkUnmountedVolumes mode prefixStr usedVols (sortKV volumes)
    let (runtimeClass, dRc) ← decKrmRuntimeClassDefault mode prefixStr rcRaw
    let (placement, d4) ← decKrmOptPlacement mode prefixStr allowNodeName (specObj.get "nodeName")
    let tmpl : UnitTemplateIR := {
      containers := containers
      runtimeClass := runtimeClass
      restart := restart
      stopGraceMs := stopGraceMs
    }
    .ok (tmpl, refList, placement, dInit ++ dEph ++ d0 ++ d1 ++ d2 ++ d3 ++ dRc ++ d4)

def decodeKrmReplicaSetSpec (mode : Mode) (tenant metaName : String) (specObj : KrmFields) :
    Except Error (WorkloadSpecIR × List String) := do
  let replicas : Int ←
    match specObj.get "replicas" with
    | some (.int n) =>
      if decide (0 ≤ n ∧ n ≤ Nayutar.OrderedSet.maxInt64) then .ok n else .error .malformed
    | _ => .error .malformed
  let d0 ← checkExtraKrmFields mode "spec" ["replicas", "selector", "template"] specObj
  let selObj : KrmFields ←
    match specObj.get "selector" with
    | some (.obj so) => .ok so
    | _ => .error .malformed
  let meLen : Nat ←
    match selObj.get "matchExpressions" with
    | none => .ok 0
    | some (.arr arr) => .ok (krmArrayToList arr).length
    | some _ => .error .malformed
  let (mlOpt, mlLen) : Option KrmFields × Nat ←
    match selObj.get "matchLabels" with
    | none => .ok (none, 0)
    | some (.obj mlObj) => do
      let _ ← decodeKrmLabels mlObj
      .ok (some mlObj, mlObj.length)
    | some _ => .error .malformed
  if mlLen == 0 && meLen == 0 then .error .malformed
  else do
    let d1 ← checkExtraKrmFields mode "spec.selector" ["matchLabels"] selObj
    let dSel : List String ←
      match mlOpt with
      | some mlObj =>
        if isCanonicalWorkloadLabels mlObj metaName then .ok []
        else
          match mode with
          | .strict => .error .unsupportedFeature
          | .oracleProject => .ok ["spec.selector.matchLabels"]
      | none =>
        match mode with
        | .strict => .error .unsupportedFeature
        | .oracleProject => .ok ["spec.selector.matchLabels"]
    let tmplObj : KrmFields ←
      match specObj.get "template" with
      | some (.obj tObj) => .ok tObj
      | _ => .error .malformed
    let d2 ← checkExtraKrmFields mode "spec.template" ["metadata", "spec"] tmplObj
    let d3 : List String ←
      match tmplObj.get "metadata" with
      | none =>
        match mode with
        | .strict => .error .unsupportedFeature
        | .oracleProject => .ok ["spec.template.metadata.labels"]
      | some (.obj tmObj) => do
        let dtns : List String ←
          match tmObj.get "namespace" with
          | none => .ok []
          | some (.str tns) =>
            if tns != tenant then .error .tenantBoundary
            else
              match mode with
              | .strict => .error .unsupportedFeature
              | .oracleProject => .ok ["spec.template.metadata.namespace"]
          | some _ => .error .tenantBoundary
        let dtm ← checkExtraKrmFields mode "spec.template.metadata" ["labels", "namespace"] tmObj
        let dtl : List String ←
          match tmObj.get "labels" with
          | none =>
            match mode with
            | .strict => .error .unsupportedFeature
            | .oracleProject => .ok ["spec.template.metadata.labels"]
          | some (.obj tlObj) => do
            let _ ← decodeKrmLabels tlObj
            if !isCanonicalWorkloadLabels tlObj metaName then
              match mode with
              | .strict => .error .unsupportedFeature
              | .oracleProject => .ok ["spec.template.metadata.labels"]
            else .ok []
          | some _ => .error .malformed
        .ok (dtns ++ dtm ++ dtl)
      | some _ => .error .malformed
    let podSpecObj : KrmFields ←
      match tmplObj.get "spec" with
      | some (.obj ps) => .ok ps
      | _ => .error .malformed
    let (tmpl, refList, _, d4) ← decodeKrmPodSpec mode "spec.template.spec" false true podSpecObj
    if countDistinctTargets none refList > Nayutar.Refs.maxTargets then
      .error .refTarget
    else
      .ok ({ replicas := replicas, template := tmpl, refs := refList }, d0 ++ d1 ++ dSel ++ d2 ++ d3 ++ d4)

def decodeKrmSecretDataMap (mode : Mode) : KrmFields → Except Error (List (String × String) × List String)
  | .nil => .ok ([], [])
  | .cons k v rest =>
    if !isDataKey k then .error .malformed
    else
      match v with
      | .str sv =>
        match decodeStrictCanonicalBase64 sv with
        | none => .error .malformed
        | some bs =>
          match utf8DecodeChars bs with
          | none =>
            match mode with
            | .strict => .error .unsupportedFeature
            | .oracleProject => do
              let (tl, dr) ← decodeKrmSecretDataMap mode rest
              .ok (tl, ("data." ++ k) :: dr)
          | some cs => do
            let (tl, dr) ← decodeKrmSecretDataMap mode rest
            .ok ((k, charsToStr cs) :: tl, dr)
      | _ => .error .malformed

def decKrmOptSecretData (mode : Mode) : Option KrmValue → Except Error (List (String × String) × List String)
  | none => .ok ([], [])
  | some (.obj dObj) => decodeKrmSecretDataMap mode dObj
  | some _ => .error .malformed

def decKrmOptConfigMapData : Option KrmValue → Except Error (List (String × String))
  | none => .ok []
  | some (.obj dObj) => decodeKrmKV isDataKey dObj
  | some _ => .error .malformed

def decodeKrmPolicyTypes (hasIng hasEgr : Bool) : List KrmValue → Except Error (Bool × Bool)
  | [] => .ok (hasIng, hasEgr)
  | .str "Ingress" :: rest =>
    if hasIng then .error .malformed else decodeKrmPolicyTypes true hasEgr rest
  | .str "Egress" :: rest =>
    if hasEgr then .error .malformed else decodeKrmPolicyTypes hasIng true rest
  | _ :: _ => .error .malformed

def decodeKrmNetpolPeer (peerObj : KrmFields) : Except Error PeerIR :=
  if !krmFieldsKeysOnly ["namespaceSelector", "ipBlock"] peerObj then
    .error .unsupportedFeature
  else
    match peerObj.get "namespaceSelector", peerObj.get "ipBlock" with
    | some (.obj nsObj), none =>
      match nsObj with
      | .cons "matchLabels" (.obj (.cons lblKey (.str pt) .nil)) .nil =>
        if lblKey != namespaceMetadataLabel then .error .unsupportedFeature
        else if !Nayutar.Netpol.isValidTenantName pt then .error .malformed
        else .ok (.tenant pt)
      | .cons "matchLabels" (.obj (.cons lblKey _ .nil)) .nil =>
        if lblKey != namespaceMetadataLabel then .error .unsupportedFeature
        else .error .malformed
      | .cons "matchLabels" (.obj _) .nil => .error .unsupportedFeature
      | .cons "matchLabels" _ .nil => .error .malformed
      | _ => .error .unsupportedFeature
    | some _, none => .error .malformed
    | none, some (.obj ipObj) =>
      if (ipObj.get "except").isSome then .error .unsupportedFeature
      else if !krmFieldsKeysOnly ["cidr"] ipObj then .error .unsupportedFeature
      else
        match ipObj.get "cidr" with
        | some (.str c) =>
          if (parseCIDR c).isSome then .ok (.cidr c) else .error .malformed
        | _ => .error .malformed
    | none, some _ => .error .malformed
    | _, _ => .error .unsupportedFeature

def decodeKrmNetpolPorts (portsVal : KrmValue) :
    Except Error (Nayutar.Netpol.RuleProto × Option PortRangeIR) := do
  match portsVal with
  | .arr .nil => .ok (.any, none)
  | .arr (.cons (.obj pObj) .nil) =>
    let (proto, isSCTP) : Nayutar.Netpol.RuleProto × Bool ←
      match pObj.get "protocol" with
      | none => .ok (.tcp, false)
      | some (.str "TCP") => .ok (.tcp, false)
      | some (.str "UDP") => .ok (.udp, false)
      | some (.str "SCTP") => .ok (.tcp, true)
      | some _ => .error .malformed
    let (isNamedPort, portsRange) : Bool × Option PortRangeIR ←
      match pObj.get "port", pObj.get "endPort" with
      | none, none => .ok (false, none)
      | none, some _ => .error .malformed
      | some (.str _), none => .ok (true, none)
      | some (.str _), some (.int hi) =>
        if decide (minPort ≤ hi ∧ hi ≤ maxPort) then .ok (true, none)
        else .error .malformed
      | some (.str _), some _ => .error .malformed
      | some (.int lo), none =>
        if decide (minPort ≤ lo ∧ lo ≤ maxPort) then .ok (false, some { min := lo, max := lo })
        else .error .malformed
      | some (.int lo), some (.int hi) =>
        if decide (minPort ≤ lo ∧ lo ≤ hi ∧ hi ≤ maxPort) then .ok (false, some { min := lo, max := hi })
        else .error .malformed
      | _, _ => .error .malformed
    if !krmFieldsKeysOnly ["protocol", "port", "endPort"] pObj then .error .unsupportedFeature
    else if isSCTP then .error .unsupportedFeature
    else if isNamedPort then .error .unsupportedFeature
    else .ok (proto, portsRange)
  | .arr (.cons _ .nil) => .error .malformed
  | .arr _ => .error .unsupportedFeature
  | _ => .error .malformed

def decKrmOptNetpolPorts : Option KrmValue → Except Error (Nayutar.Netpol.RuleProto × Option PortRangeIR)
  | none => .ok (.any, none)
  | some pv => decodeKrmNetpolPorts pv

def decodeKrmNetpolDirRulesAux (mode : Mode) (dir : Nayutar.Netpol.Direction)
    (idx : Nat) (sawIntra : Bool) :
    List KrmValue → Except Error (List NetpolRuleIR × Bool × List String)
  | [] => .ok ([], sawIntra, [])
  | .obj rObj :: rest => do
    let dirKey := match dir with | .ingress => "ingress" | .egress => "egress"
    let peerField := match dir with | .ingress => "from" | .egress => "to"
    let d0 ← checkExtraKrmFields mode ("spec." ++ dirKey) [peerField, "ports"] rObj
    let peerObj : KrmFields ←
      match rObj.get peerField with
      | none => .error .unsupportedFeature
      | some (.arr (.cons (.obj po) .nil)) => .ok po
      | some (.arr (.cons _ .nil)) => .error .malformed
      | some (.arr _) => .error .unsupportedFeature
      | some _ => .error .malformed
    match peerObj.get "podSelector" with
    | some (.obj psObj) =>
      let hasPorts := (rObj.get "ports").isSome
      match psObj, peerObj with
      | .nil, .cons _ _ .nil =>
        if hasPorts then .error .unsupportedFeature
        else if sawIntra then .error .malformed
        else do
          let (rs, intra', dr) ← decodeKrmNetpolDirRulesAux mode dir idx true rest
          .ok (rs, intra', d0 ++ dr)
      | _, _ => .error .unsupportedFeature
    | some _ => .error .malformed
    | none => do
      let peer ← decodeKrmNetpolPeer peerObj
      let (proto, ports) ← decKrmOptNetpolPorts (rObj.get "ports")
      let rule : NetpolRuleIR := {
        key := dirKey ++ "-" ++ natToDecStr idx
        direction := dir
        peer := peer
        protocol := proto
        ports := ports
      }
      let (rs, intra', dr) ← decodeKrmNetpolDirRulesAux mode dir (idx + 1) sawIntra rest
      .ok (rule :: rs, intra', d0 ++ dr)
  | _ :: _ => .error .malformed

def decKrmOptNetpolDir (mode : Mode) (dir : Nayutar.Netpol.Direction) :
    Option KrmValue → Except Error (List NetpolRuleIR × Bool × List String)
  | none => .ok ([], false, [])
  | some (.arr items) => decodeKrmNetpolDirRulesAux mode dir 0 false (krmArrayToList items)
  | some _ => .error .malformed

def decodeKrmNetpolSpec (mode : Mode) (specObj : KrmFields) :
    Except Error (NetpolSpecIR × List String) := do
  let d0 ← checkExtraKrmFields mode "spec" ["egress", "ingress", "podSelector", "policyTypes"] specObj
  let _ ←
    match specObj.get "podSelector" with
    | some (.obj .nil) => .ok ()
    | some (.obj _) => .error .unsupportedFeature
    | _ => .error .malformed
  let (hasIng, hasEgr) : Bool × Bool ←
    match specObj.get "policyTypes" with
    | none => .ok (true, (specObj.get "egress").isSome)
    | some (.arr ptArr) => decodeKrmPolicyTypes false false (krmArrayToList ptArr)
    | some _ => .error .malformed
  let ingArrOpt : Option KrmArray ←
    match specObj.get "ingress" with
    | none => .ok none
    | some (.arr arr) => .ok (some arr)
    | some _ => .error .malformed
  let egrArrOpt : Option KrmArray ←
    match specObj.get "egress" with
    | none => .ok none
    | some (.arr arr) => .ok (some arr)
    | some _ => .error .malformed
  let dPt : List String ←
    if !hasIng || !hasEgr then
      match mode with
      | .strict => .error .unsupportedFeature
      | .oracleProject => .ok ["spec.policyTypes"]
    else .ok []
  let (ingRules, ingIntra, d1) ←
    match ingArrOpt with
    | none => .ok ([], false, [])
    | some arr =>
      if !hasIng then .ok ([], false, ["spec.ingress"])
      else decodeKrmNetpolDirRulesAux mode .ingress 0 false (krmArrayToList arr)
  let (egrRules, egrIntra, d2) ←
    match egrArrOpt with
    | none => .ok ([], false, [])
    | some arr =>
      if !hasEgr then .ok ([], false, ["spec.egress"])
      else decodeKrmNetpolDirRulesAux mode .egress 0 false (krmArrayToList arr)
  if ingIntra != egrIntra then .error .unsupportedFeature
  else
    let allRules := ingRules ++ egrRules
    if !decide (Nayutar.OrderedSet.step * Int.ofNat allRules.length ≤ Nayutar.OrderedSet.maxInt64) then
      .error .malformed
    else
      let intra : Nayutar.Netpol.IntraTenantMode := if ingIntra then .allow else .deny
      .ok ({ intraTenant := intra, rules := allRules }, d0 ++ dPt ++ d1 ++ d2)

def decKrmCondState : Option KrmValue → Except Error String
  | some (.str "True") => .ok "true"
  | some (.str "False") => .ok "false"
  | some (.str "Unknown") => .ok "unknown"
  | _ => .error .malformed

structure ParsedKrmCond where
  obj : KrmFields
  condType : String
  state : String
  reasonStr : String
  ltt : Option String

def decKrmCondLTT : Option KrmValue → Except Error (Option String)
  | none => .ok none
  | some .null => .ok none
  | some (.str ts) =>
    if Nayutar.Envelope.isTimestamp ts || isRFC3339Timestamp ts then .ok (some ts)
    else .error .malformed
  | some _ => .error .malformed

def parseKrmCondsPass1 (seen : List String) : List KrmValue → Except Error (List ParsedKrmCond)
  | [] => .ok []
  | .obj cObj :: rest => do
    let cType : String ←
      match cObj.get "type" with
      | some (.str t) => if t == "" then .error .malformed else .ok t
      | _ => .error .malformed
    if seen.contains cType then .error .malformed
    else do
      let state ← decKrmCondState (cObj.get "status")
      let reasonStr : String ←
        match cObj.get "reason" with
        | none => .ok ""
        | some (.str r) => .ok r
        | some _ => .error .malformed
      let ltt ← decKrmCondLTT (cObj.get "lastTransitionTime")
      let tl ← parseKrmCondsPass1 (cType :: seen) rest
      .ok ({ obj := cObj, condType := cType, state := state, reasonStr := reasonStr, ltt := ltt } :: tl)
  | _ :: _ => .error .malformed

def projectKrmCondsPass2 (mode : Mode) : List ParsedKrmCond → Except Error (List CondIR × List String)
  | [] => .ok ([], [])
  | pc :: rest => do
    if !Nayutar.Envelope.isConditionType pc.condType then
      match mode with
      | .strict => .error .unsupportedFeature
      | .oracleProject => do
        let (tl, dr) ← projectKrmCondsPass2 mode rest
        .ok (tl, ("status.conditions." ++ pc.condType) :: dr)
    else if pc.reasonStr == "" || !Nayutar.Envelope.isReason pc.reasonStr then
      match mode with
      | .strict => .error .unsupportedFeature
      | .oracleProject => do
        let (tl, dr) ← projectKrmCondsPass2 mode rest
        .ok (tl, ("status.conditions." ++ pc.condType) :: dr)
    else do
      let d0 ← checkExtraKrmFields mode ("status.conditions." ++ pc.condType)
        ["lastTransitionTime", "reason", "status", "type"] pc.obj
      let (since, dLtt) : Option String × List String ←
        match pc.ltt with
        | none => .ok (none, [])
        | some ts =>
          if Nayutar.Envelope.isTimestamp ts then .ok (some ts, [])
          else
            match mode with
            | .strict => .error .unsupportedFeature
            | .oracleProject => .ok (none, ["status.conditions." ++ pc.condType ++ ".lastTransitionTime"])
      let (tl, dr) ← projectKrmCondsPass2 mode rest
      .ok ({ condType := pc.condType, state := pc.state, reason := pc.reasonStr, since := since } :: tl,
           d0 ++ dLtt ++ dr)

def decKrmOptConds (mode : Mode) : Option KrmValue → Except Error (List CondIR × List String)
  | none => .ok ([], [])
  | some (.arr .nil) => .ok ([], [])
  | some (.arr items) => do
    let parsed ← parseKrmCondsPass1 [] (krmArrayToList items)
    let (cs, dc) ← projectKrmCondsPass2 mode parsed
    .ok (sortConds cs, dc)
  | some _ => .error .malformed

def decodeKrmReplicaSetStatus (mode : Mode) (stObj : KrmFields) :
    Except Error (Option WorkloadStatusIR × List String) := do
  let obs ← decKrmOptIntRange 1 Nayutar.OrderedSet.maxInt64 (stObj.get "observedGeneration")
  let current ← decKrmOptIntRange 0 Nayutar.OrderedSet.maxInt64 (stObj.get "replicas")
  let ready ← decKrmOptIntRange 0 Nayutar.OrderedSet.maxInt64 (stObj.get "readyReplicas")
  let d0 ← checkExtraKrmFields mode "status"
    ["conditions", "observedGeneration", "readyReplicas", "replicas"] stObj
  let (conds, d1) ← decKrmOptConds mode (stObj.get "conditions")
  let res : WorkloadStatusIR := {
    observedGeneration := obs, conditions := conds,
    currentUnits := current, readyUnits := ready
  }
  .ok (if hasWorkloadStatusData res then some res else none, d0 ++ d1)

def decKrmOptPhase (mode : Mode) : Option KrmValue → Except Error (Option String × List String)
  | none => .ok (none, [])
  | some (.str "Pending") => .ok (some "pending", [])
  | some (.str "Running") => .ok (some "running", [])
  | some (.str "Succeeded") => .ok (some "succeeded", [])
  | some (.str "Failed") => .ok (some "failed", [])
  | some (.str "Unknown") =>
    match mode with
    | .strict => .error .unsupportedFeature
    | .oracleProject => .ok (none, ["status.phase"])
  | some _ => .error .malformed

inductive KrmCSStateKind where
  | none
  | running (subObj : KrmFields)
  | terminated (subObj : KrmFields) (exitCode : Int)
  | waiting (subObj : KrmFields)

structure ParsedKrmCS where
  obj : KrmFields
  name : String
  restartCount : Option Int
  stateObj : Option KrmFields
  stateKind : KrmCSStateKind
  lastStateObj : Option KrmFields
  lastTerm : Option (KrmFields × Int)

def parseKrmCSState (sObj : KrmFields) : Except Error KrmCSStateKind :=
  let runOpt := sObj.get "running"
  let termOpt := sObj.get "terminated"
  let waitOpt := sObj.get "waiting"
  let cnt := (if runOpt.isSome then 1 else 0) + (if termOpt.isSome then 1 else 0) + (if waitOpt.isSome then 1 else 0)
  if cnt > 1 then .error .malformed
  else
    match runOpt, termOpt, waitOpt with
    | some (.obj rObj), _, _ => .ok (.running rObj)
    | some _, _, _ => .error .malformed
    | _, some (.obj tObj), _ =>
      match tObj.get "exitCode" with
      | some (.int ec) =>
        if Nayutar.OrderedSet.inInt64 ec then .ok (.terminated tObj ec) else .error .malformed
      | _ => .error .malformed
    | _, some _, _ => .error .malformed
    | _, _, some (.obj wObj) => .ok (.waiting wObj)
    | _, _, some _ => .error .malformed
    | none, none, none => .ok .none

def parseKrmCSPass1 (seen : List String) : List KrmValue → Except Error (List ParsedKrmCS)
  | [] => .ok []
  | .obj csObj :: rest => do
    let cName : String ←
      match csObj.get "name" with
      | some (.str n) =>
        if !Nayutar.Netpol.isValidTenantName n then .error .malformed else .ok n
      | _ => .error .malformed
    if seen.contains cName then .error .malformed
    else do
      let rc ← decKrmOptIntRange 0 Nayutar.OrderedSet.maxInt64 (csObj.get "restartCount")
      let (stateObj, stateKind) : Option KrmFields × KrmCSStateKind ←
        match csObj.get "state" with
        | none => .ok (none, .none)
        | some (.obj sObj) => do
          let sk ← parseKrmCSState sObj
          .ok (some sObj, sk)
        | some _ => .error .malformed
      let isTerm := match stateKind with | .terminated _ _ => true | _ => false
      let (lastStateObj, lastTerm) : Option KrmFields × Option (KrmFields × Int) ←
        if isTerm then .ok (none, none)
        else
          match csObj.get "lastState" with
          | none => .ok (none, none)
          | some (.obj lsObj) =>
            match lsObj.get "terminated" with
            | none => .ok (some lsObj, none)
            | some (.obj tObj) =>
              match tObj.get "exitCode" with
              | some (.int ec) =>
                if Nayutar.OrderedSet.inInt64 ec then .ok (some lsObj, some (tObj, ec))
                else .error .malformed
              | _ => .error .malformed
            | some _ => .error .malformed
          | some _ => .error .malformed
      let tl ← parseKrmCSPass1 (cName :: seen) rest
      .ok ({ obj := csObj, name := cName, restartCount := rc,
             stateObj := stateObj, stateKind := stateKind,
             lastStateObj := lastStateObj, lastTerm := lastTerm } :: tl)
  | _ :: _ => .error .malformed

def projectKrmCSPass2 (mode : Mode) :
    List ParsedKrmCS → Except Error (List ContainerStatusIR × List String)
  | [] => .ok ([], [])
  | p :: rest => do
    let csPath := "status.containerStatuses." ++ p.name
    let isTerm := match p.stateKind with | .terminated _ _ => true | _ => false
    let allowedCS :=
      if isTerm then ["name", "restartCount", "state"]
      else ["lastState", "name", "restartCount", "state"]
    let d0 ← checkExtraKrmFields mode csPath allowedCS p.obj
    let (stStr, stExit, d1) : String × Option Int × List String ←
      match p.stateObj with
      | none => .ok ("pending", none, [])
      | some sObj => do
        let ds0 ← checkExtraKrmFields mode (csPath ++ ".state") ["running", "terminated", "waiting"] sObj
        match p.stateKind with
        | .none => .ok ("pending", none, ds0)
        | .running rObj => do
          let ds1 ← checkExtraKrmFields mode (csPath ++ ".state.running") [] rObj
          .ok ("running", none, ds0 ++ ds1)
        | .terminated tObj ec => do
          let ds1 ← checkExtraKrmFields mode (csPath ++ ".state.terminated") ["exitCode"] tObj
          .ok ("exited", some ec, ds0 ++ ds1)
        | .waiting wObj => do
          let ds1 ← checkExtraKrmFields mode (csPath ++ ".state.waiting") [] wObj
          .ok ("pending", none, ds0 ++ ds1)
    let (le, d2) : Option Int × List String ←
      if isTerm then .ok (stExit, [])
      else
        match p.lastStateObj with
        | none => .ok (stExit, [])
        | some lsObj => do
          let dl0 ← checkExtraKrmFields mode (csPath ++ ".lastState") ["terminated"] lsObj
          match p.lastTerm with
          | some (tObj, ec) => do
            let dl1 ← checkExtraKrmFields mode (csPath ++ ".lastState.terminated") ["exitCode"] tObj
            .ok (some ec, dl0 ++ dl1)
          | none =>
            match lsObj with
            | .nil =>
              match mode with
              | .strict => .error .unsupportedFeature
              | .oracleProject => .ok (stExit, dl0 ++ [csPath ++ ".lastState"])
            | _ => .ok (stExit, dl0)
    let cs : ContainerStatusIR := { name := p.name, state := stStr, lastExitCode := le }
    let (tl, dTl) ← projectKrmCSPass2 mode rest
    .ok (cs :: tl, d0 ++ d1 ++ d2 ++ dTl)

def resolveRestartCount (mode : Mode) (parsed : List ParsedKrmCS) :
    Except Error (Option Int × List String) :=
  let anyRestart := parsed.any (fun p => p.restartCount.isSome)
  if !anyRestart then .ok (none, [])
  else
    match parsed with
    | [] => .ok (none, [])
    | p0 :: rest =>
      match p0.restartCount with
      | some firstRC =>
        if rest.all (fun p => p.restartCount == some firstRC) then
          .ok (some firstRC, [])
        else
          match mode with
          | .strict => .error .unsupportedFeature
          | .oracleProject =>
            let dr := parsed.filterMap (fun p =>
              if p.restartCount.isSome then some ("status.containerStatuses." ++ p.name ++ ".restartCount")
              else none)
            .ok (none, dr)
      | none =>
        match mode with
        | .strict => .error .unsupportedFeature
        | .oracleProject =>
          let dr := parsed.filterMap (fun p =>
            if p.restartCount.isSome then some ("status.containerStatuses." ++ p.name ++ ".restartCount")
            else none)
          .ok (none, dr)

def decKrmOptContainerStatuses (mode : Mode) (phase : Option String) :
    Option KrmValue → Except Error (List ContainerStatusIR × Option Int × Option Int × List String)
  | none => .ok ([], none, none, [])
  | some (.arr .nil) =>
    match mode with
    | .strict => .error .unsupportedFeature
    | .oracleProject => .ok ([], none, none, ["status.containerStatuses"])
  | some (.arr items) => do
    let parsed ← parseKrmCSPass1 [] (krmArrayToList items)
    if parsed.length > maxContainers then
      .error .unsupportedFeature
    else do
      let (csRaw, dCS) ← projectKrmCSPass2 mode parsed
      let containers := sortContainerStatuses csRaw
      let (rc, dRC) ← resolveRestartCount mode parsed
      let lastExit : Option Int :=
        match containers with
        | [c] => c.lastExitCode
        | _ =>
          if phase == some "succeeded" && allContainersZeroExited containers then some 0
          else none
      .ok (containers, rc, lastExit, dCS ++ dRC)
  | some _ => .error .malformed

def decodeKrmPodStatus (mode : Mode) (stObj : KrmFields) :
    Except Error (Option UnitStatusIR × List String) := do
  let obs ← decKrmOptIntRange 1 Nayutar.OrderedSet.maxInt64 (stObj.get "observedGeneration")
  let d0 ← checkExtraKrmFields mode "status"
    ["conditions", "containerStatuses", "observedGeneration", "phase"] stObj
  let (conds, d1) ← decKrmOptConds mode (stObj.get "conditions")
  let (phase, dPh) ← decKrmOptPhase mode (stObj.get "phase")
  let (containers, restart, lastExit, d2) ← decKrmOptContainerStatuses mode phase (stObj.get "containerStatuses")
  let res : UnitStatusIR := {
    observedGeneration := obs, conditions := conds, phase := phase,
    restartCount := restart, lastExitCode := lastExit, containers := containers
  }
  .ok (if hasUnitStatusData res then some res else none, d0 ++ d1 ++ dPh ++ d2)

def decKrmOptWlStatus (mode : Mode) : Option KrmValue → Except Error (Option WorkloadStatusIR × List String)
  | none => .ok (none, [])
  | some (.obj sto) => decodeKrmReplicaSetStatus mode sto
  | some _ => .error .malformed

def decKrmOptUnitStatus (mode : Mode) : Option KrmValue → Except Error (Option UnitStatusIR × List String)
  | none => .ok (none, [])
  | some (.obj sto) => decodeKrmPodStatus mode sto
  | some _ => .error .malformed

def decodeKRM (mode : Mode) (krm : KrmValue) :
    Except Error (String × EnvelopeIR × List String) := do
  match krm with
  | .obj top =>
    let apiVer : String ←
      match top.get "apiVersion" with
      | some (.str s) => .ok s
      | _ => .error .malformed
    let kindStr : String ←
      match top.get "kind" with
      | some (.str s) => .ok s
      | _ => .error .malformed
    let rKind : ResourceKind ←
      match lookupKrmKind apiVer kindStr with
      | some rk => .ok rk
      | none => .error .unsupportedKind
    let metaObj : KrmFields ←
      match top.get "metadata" with
      | some (.obj mo) => .ok mo
      | _ => .error .malformed
    let (tenant, envMeta, owner, dMeta) ← decodeKrmMetadata mode rKind metaObj
    let allowedTop :=
      match rKind with
      | .secret | .configmap => ["apiVersion", "data", "kind", "metadata"]
      | .networkpolicy => ["apiVersion", "kind", "metadata", "spec"]
      | _ => ["apiVersion", "kind", "metadata", "spec", "status"]
    let dTop ← checkExtraKrmFields mode "" allowedTop top
    match rKind with
    | .workload =>
      let specObj : KrmFields ←
        match top.get "spec" with
        | some (.obj so) => .ok so
        | _ => .error .malformed
      let (ws, dSpec) ← decodeKrmReplicaSetSpec mode tenant envMeta.name specObj
      let (st, dSt) ← decKrmOptWlStatus mode (top.get "status")
      .ok (tenant, { envMeta := envMeta, body := .workload ws st }, dMeta ++ dTop ++ dSpec ++ dSt)
    | .unit =>
      let specObj : KrmFields ←
        match top.get "spec" with
        | some (.obj so) => .ok so
        | _ => .error .malformed
      let (tmpl, refList, placement, dSpec) ← decodeKrmPodSpec mode "spec" true false specObj
      if countDistinctTargets owner refList > Nayutar.Refs.maxTargets then
        .error .refTarget
      else do
        let (st, dSt) ← decKrmOptUnitStatus mode (top.get "status")
        let us : UnitSpecIR := { owner := owner, template := tmpl, refs := refList, placement := placement }
        .ok (tenant, { envMeta := envMeta, body := .unit us st }, dMeta ++ dTop ++ dSpec ++ dSt)
    | .secret => do
      let (dm, dData) ← decKrmOptSecretData mode (top.get "data")
      .ok (tenant, { envMeta := envMeta, body := .secret dm }, dMeta ++ dTop ++ dData)
    | .configmap => do
      let dm ← decKrmOptConfigMapData (top.get "data")
      .ok (tenant, { envMeta := envMeta, body := .configmap dm }, dMeta ++ dTop)
    | .networkpolicy =>
      let specObj : KrmFields ←
        match top.get "spec" with
        | some (.obj so) => .ok so
        | _ => .error .malformed
      let (ns, dSpec) ← decodeKrmNetpolSpec mode specObj
      .ok (tenant, { envMeta := envMeta, body := .networkpolicy ns }, dMeta ++ dTop ++ dSpec)
  | _ => .error .malformed

/-! ### Encode `EnvelopeIR` → `ToKRMResult` (strictly key-sorted KRM) -/

def kvToKrmFields : List (String × String) → KrmFields
  | [] => .nil
  | (k, v) :: rest => .cons k (.str v) (kvToKrmFields rest)

def kvToKrmSecretFields : List (String × String) → KrmFields
  | [] => .nil
  | (k, v) :: rest => .cons k (.str (encodeCanonicalBase64 v)) (kvToKrmSecretFields rest)

def stringsToKrmArray (xs : List String) : KrmArray :=
  listToKrmArray (xs.map KrmValue.str)

def encodeKrmMetadata (tenant : String) (m : MetaIR) : KrmFields :=
  optKrm "generation" (m.generation.map KrmValue.int)
    (optKrm "labels" (if m.labels.isEmpty then none else some (.obj (kvToKrmFields (sortKV m.labels))))
      (.cons "name" (.str m.name)
        (.cons "namespace" (.str tenant)
          (optKrm "resourceVersion" (m.revision.map (fun r => .str (posIntToStr r)))
            (optKrm "uid" (m.uid.map KrmValue.str) .nil)))))

def insertKeyedKrm (p : String × KrmValue) : List (String × KrmValue) → List (String × KrmValue)
  | [] => [p]
  | x :: xs =>
    if Nayutar.Netpol.strLt p.1 x.1 then p :: x :: xs
    else x :: insertKeyedKrm p xs

def sortKeyedKrm : List (String × KrmValue) → List (String × KrmValue)
  | [] => []
  | p :: ps => insertKeyedKrm p (sortKeyedKrm ps)

def refKeySubKey : RefTargetKind → String
  | .secret => "secretKeyRef"
  | .configmap => "configMapKeyRef"

def mkImmEnvKrm (k v : String) : KrmValue :=
  .obj (.cons "name" (.str k) (.cons "value" (.str v) .nil))

def mkRefEnvKrm (r : RefIR) (dk : String) : KrmValue :=
  .obj (.cons "name" (.str r.key)
    (.cons "valueFrom" (.obj (.cons (refKeySubKey r.targetKind) (.obj
      (.cons "key" (.str dk) (.cons "name" (.str r.targetName) .nil))) .nil)) .nil))

def envRefEntry (r : RefIR) : Option (String × KrmValue) :=
  match r.dataKey with
  | none => none
  | some dk => some (r.key, mkRefEnvKrm r dk)

def envEntriesForContainer (env : List (String × String)) (rs : List RefIR) : List KrmValue :=
  let immEntries : List (String × KrmValue) :=
    env.map (fun (k, v) => (k, mkImmEnvKrm k v))
  let refEntries : List (String × KrmValue) :=
    rs.filterMap envRefEntry
  (sortKeyedKrm (immEntries ++ refEntries)).map Prod.snd

def mkEnvFromKrm (r : RefIR) : KrmValue :=
  match r.targetKind with
  | .configmap =>
    .obj (.cons "configMapRef" (.obj (.cons "name" (.str r.targetName) .nil))
      (.cons "prefix" (.str r.key) .nil))
  | .secret =>
    .obj (.cons "prefix" (.str r.key)
      (.cons "secretRef" (.obj (.cons "name" (.str r.targetName) .nil)) .nil))

def envFromEntry (r : RefIR) : Option (String × KrmValue) :=
  match r.dataKey with
  | some _ => none
  | none => some (r.key, mkEnvFromKrm r)

def envFromEntriesForContainer (rs : List RefIR) : List KrmValue :=
  (sortKeyedKrm (rs.filterMap envFromEntry)).map Prod.snd

def mountToKrmVolumeMount (m : MountIR) : KrmValue :=
  .obj (.cons "mountPath" (.str m.destination)
    (.cons "name" (.str m.key)
      (optKrm "readOnly" (if m.readOnly then some (.bool true) else none) .nil)))

def volKVToKrmVolume (kv : String × String) : KrmValue :=
  .obj (.cons "hostPath" (.obj (.cons "path" (.str kv.2) .nil))
    (.cons "name" (.str kv.1) .nil))

def collectMountsVolumes (acc : List (String × String)) : List MountIR → List (String × String)
  | [] => acc
  | m :: ms =>
    let acc' := if (lookupKV m.key acc).isSome then acc else (m.key, m.source) :: acc
    collectMountsVolumes acc' ms

def collectContainersVolumes (acc : List (String × String)) : List ContainerSpecIR → List (String × String)
  | [] => acc
  | c :: cs => collectContainersVolumes (collectMountsVolumes acc c.mounts) cs

def encodeKrmContainer (c : ContainerSpecIR) (rs : List RefIR) : KrmFields :=
  let envVals := envEntriesForContainer c.env rs
  let envFromVals := envFromEntriesForContainer rs
  let vms := (sortMounts c.mounts).map mountToKrmVolumeMount
  optKrm "args" (if c.args.isEmpty then none else some (.arr (stringsToKrmArray c.args)))
    (optKrm "command" (if c.command.isEmpty then none else some (.arr (stringsToKrmArray c.command)))
      (optKrm "env" (if envVals.isEmpty then none else some (.arr (listToKrmArray envVals)))
        (optKrm "envFrom" (if envFromVals.isEmpty then none else some (.arr (listToKrmArray envFromVals)))
          (.cons "image" (.str c.image)
            (.cons "name" (.str c.name)
              (optKrm "volumeMounts" (if vms.isEmpty then none else some (.arr (listToKrmArray vms)))
                (optKrm "workingDir" (c.workingDir.map KrmValue.str) .nil)))))))

def encodeRestartPolicy : String → String
  | "never" => "Never"
  | "onFailure" => "OnFailure"
  | _ => "Always"

def encodeKrmPodSpec (t : UnitTemplateIR) (rs : List RefIR) (placement : Option PlacementIR) : KrmFields :=
  let cRefs := if t.containers.length == 1 then rs else []
  let cVals := t.containers.map (fun c => KrmValue.obj (encodeKrmContainer c cRefs))
  let vols := (sortKV (collectContainersVolumes [] t.containers)).map volKVToKrmVolume
  let rcOpt : Option KrmValue :=
    if t.runtimeClass != "" && t.runtimeClass != defaultRuntimeClass then
      some (.str t.runtimeClass)
    else none
  .cons "containers" (.arr (listToKrmArray cVals))
    (optKrm "nodeName" (placement.map (fun p => .str p.node))
      (.cons "restartPolicy" (.str (encodeRestartPolicy t.restart))
        (optKrm "runtimeClassName" rcOpt
          (.cons "terminationGracePeriodSeconds" (.int (t.stopGraceMs / 1000))
            (optKrm "volumes" (if vols.isEmpty then none else some (.arr (listToKrmArray vols))) .nil)))))

def encodeKrmReplicaSetSpec (name : String) (s : WorkloadSpecIR) : KrmFields :=
  let selLabels : KrmValue := .obj (.cons workloadSelectorLabelKey (.str name) .nil)
  .cons "replicas" (.int s.replicas)
    (.cons "selector" (.obj (.cons "matchLabels" selLabels .nil))
      (.cons "template" (.obj
        (.cons "metadata" (.obj (.cons "labels" selLabels .nil))
          (.cons "spec" (.obj (encodeKrmPodSpec s.template s.refs none)) .nil))) .nil))

def encodeKrmNetpolPeerFields : PeerIR → KrmFields
  | .cidr pc => .cons "ipBlock" (.obj (.cons "cidr" (.str pc) .nil)) .nil
  | .tenant pt =>
    .cons "namespaceSelector" (.obj
      (.cons "matchLabels" (.obj (.cons namespaceMetadataLabel (.str pt) .nil)) .nil)) .nil

def encodeKrmNetpolPorts (proto : Nayutar.Netpol.RuleProto) (ports : Option PortRangeIR) : Option KrmValue :=
  match proto with
  | .tcp | .udp =>
    let protoStr := if proto == .tcp then "TCP" else "UDP"
    let pf : KrmFields :=
      match ports with
      | none => .cons "protocol" (.str protoStr) .nil
      | some pr =>
        optKrm "endPort" (if pr.max > pr.min then some (.int pr.max) else none)
          (.cons "port" (.int pr.min) (.cons "protocol" (.str protoStr) .nil))
    some (.arr (.cons (.obj pf) .nil))
  | _ => none

def encodeKrmNetpolRule (r : NetpolRuleIR) : KrmValue :=
  let peer : KrmValue := .obj (encodeKrmNetpolPeerFields r.peer)
  let portsOpt : Option KrmValue := encodeKrmNetpolPorts r.protocol r.ports
  match r.direction with
  | .ingress =>
    .obj (.cons "from" (.arr (.cons peer .nil)) (optKrm "ports" portsOpt .nil))
  | .egress =>
    .obj (optKrm "ports" portsOpt (.cons "to" (.arr (.cons peer .nil)) .nil))

def encodeKrmNetpolSpec (s : NetpolSpecIR) : KrmFields :=
  let intraIng : List KrmValue :=
    if s.intraTenant == .allow then
      [.obj (.cons "from" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)]
    else []
  let intraEgr : List KrmValue :=
    if s.intraTenant == .allow then
      [.obj (.cons "to" (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) .nil)]
    else []
  let ingRules := intraIng ++ (s.rules.filter (fun r => r.direction == .ingress)).map encodeKrmNetpolRule
  let egrRules := intraEgr ++ (s.rules.filter (fun r => r.direction == .egress)).map encodeKrmNetpolRule
  optKrm "egress" (if egrRules.isEmpty then none else some (.arr (listToKrmArray egrRules)))
    (optKrm "ingress" (if ingRules.isEmpty then none else some (.arr (listToKrmArray ingRules)))
      (.cons "podSelector" (.obj .nil)
        (.cons "policyTypes" (.arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) .nil)))

def encodeCondState : String → String
  | "true" => "True"
  | "false" => "False"
  | _ => "Unknown"

def encodeKrmCond (c : CondIR) : KrmValue :=
  .obj (optKrm "lastTransitionTime" (c.since.map KrmValue.str)
    (.cons "reason" (.str c.reason)
      (.cons "status" (.str (encodeCondState c.state))
        (.cons "type" (.str c.condType) .nil))))

def encodeKrmConds (cs : List CondIR) : KrmArray :=
  listToKrmArray ((sortConds cs).map encodeKrmCond)

def encodeKrmReplicaSetStatus (s : WorkloadStatusIR) : KrmFields :=
  optKrm "conditions" (if s.conditions.isEmpty then none else some (.arr (encodeKrmConds s.conditions)))
    (optKrm "observedGeneration" (s.observedGeneration.map KrmValue.int)
      (optKrm "readyReplicas" (s.readyUnits.map KrmValue.int)
        (optKrm "replicas" (s.currentUnits.map KrmValue.int) .nil)))

def encodePodPhase : String → String
  | "pending" => "Pending"
  | "running" => "Running"
  | "succeeded" => "Succeeded"
  | _ => "Failed"

def encodeKrmContainerStatus (restartCount : Option Int) (cs : ContainerStatusIR) : KrmValue :=
  let stateObj : KrmValue :=
    if cs.state == "running" then
      .obj (.cons "running" (.obj .nil) .nil)
    else if cs.state == "exited" then
      let ec := cs.lastExitCode.getD 0
      .obj (.cons "terminated" (.obj (.cons "exitCode" (.int ec) .nil)) .nil)
    else
      .obj (.cons "waiting" (.obj .nil) .nil)
  let lsOpt : Option KrmValue :=
    if cs.state != "exited" then
      cs.lastExitCode.map (fun ec =>
        .obj (.cons "terminated" (.obj (.cons "exitCode" (.int ec) .nil)) .nil))
    else none
  .obj
    (optKrm "lastState" lsOpt
      (.cons "name" (.str cs.name)
        (optKrm "restartCount" (restartCount.map KrmValue.int)
          (.cons "state" stateObj .nil))))

def encodeKrmPodStatus (s : UnitStatusIR) : KrmFields :=
  let csOpt : Option KrmValue :=
    if s.containers.isEmpty then none
    else
      let csVals := (sortContainerStatuses s.containers).map (encodeKrmContainerStatus s.restartCount)
      some (.arr (listToKrmArray csVals))
  optKrm "conditions" (if s.conditions.isEmpty then none else some (.arr (encodeKrmConds s.conditions)))
    (optKrm "containerStatuses" csOpt
      (optKrm "observedGeneration" (s.observedGeneration.map KrmValue.int)
        (optKrm "phase" (s.phase.map (fun p => .str (encodePodPhase p))) .nil)))

def encodeKRM (tenant : String) (ir : EnvelopeIR) : ToKRMResult :=
  let (apiVer, krmKind) := kindKrmIdentity ir.envMeta.kind
  let metaVal := KrmValue.obj (encodeKrmMetadata tenant ir.envMeta)
  match ir.body with
  | .workload ws st =>
    let stOpt := st.bind (fun x => if hasWorkloadStatusData x then some (.obj (encodeKrmReplicaSetStatus x)) else none)
    { primary := .obj (.cons "apiVersion" (.str apiVer)
        (.cons "kind" (.str krmKind)
          (.cons "metadata" metaVal
            (.cons "spec" (.obj (encodeKrmReplicaSetSpec ir.envMeta.name ws))
              (optKrm "status" stOpt .nil)))))
      baseline := none }
  | .unit us st =>
    let stOpt := st.bind (fun x => if hasUnitStatusData x then some (.obj (encodeKrmPodStatus x)) else none)
    { primary := .obj (.cons "apiVersion" (.str apiVer)
        (.cons "kind" (.str krmKind)
          (.cons "metadata" metaVal
            (.cons "spec" (.obj (encodeKrmPodSpec us.template us.refs us.placement))
              (optKrm "status" stOpt .nil)))))
      baseline := none }
  | .secret dm =>
    let dataOpt := if dm.isEmpty then none else some (.obj (kvToKrmSecretFields (sortKV dm)))
    { primary := .obj (.cons "apiVersion" (.str apiVer)
        (optKrm "data" dataOpt
          (.cons "kind" (.str krmKind)
            (.cons "metadata" metaVal .nil))))
      baseline := none }
  | .configmap dm =>
    let dataOpt := if dm.isEmpty then none else some (.obj (kvToKrmFields (sortKV dm)))
    { primary := .obj (.cons "apiVersion" (.str apiVer)
        (optKrm "data" dataOpt
          (.cons "kind" (.str krmKind)
            (.cons "metadata" metaVal .nil))))
      baseline := none }
  | .networkpolicy ns =>
    { primary := .obj (.cons "apiVersion" (.str apiVer)
        (.cons "kind" (.str krmKind)
          (.cons "metadata" metaVal
            (.cons "spec" (.obj (encodeKrmNetpolSpec ns)) .nil))))
      baseline := some (defaultDenyAll tenant) }

/-! ### Top-level conversion entry points -/

/-- Convert a Nayutar LKAL envelope under `tenant` into its Kubernetes v1.37 KRM representation. -/
def toKRM (tenant : String) (doc : Value) : Except Error ToKRMResult :=
  if !doc.unique then .error .malformed
  else if !Nayutar.Netpol.isValidTenantName tenant then .error .tenantBoundary
  else
    match decodeEnvelope (canonValue doc) with
    | .error e => .error e
    | .ok ir => .ok (encodeKRM tenant ir)

/-- Convert a Kubernetes v1.37 KRM plain-JSON object into `(tenant, doc, droppedFields)`. -/
def fromKRM (mode : Mode) (krm : KrmValue) : Except Error FromKRMResult :=
  if !krm.unique then .error .malformed
  else
    match decodeKRM mode (canonKrm krm) with
    | .error e => .error e
    | .ok (tenant, ir, dropped) =>
      let doc := encodeEnvelope ir
      if !Nayutar.Netpol.isValidTenantName tenant then .error .tenantBoundary
      else if !Nayutar.Envelope.shape doc then .error .malformed
      else
        match validateKindSchema ir.envMeta.kind doc with
        | .error e => .error e
        | .ok () =>
          if !refsValidInTenant doc then .error .refTarget
          else .ok { tenant := tenant, doc := doc, droppedFields := sortStringsUnique dropped }

/-! ### Transparent KRM normalization, leaf paths, and `DroppedFields` coverage -/

/-- Path segment addressing a scalar leaf in a KRM plain-JSON tree.
Object fields use `.field`, positional arrays use `.idx`, and KRM keyed arrays
(`volumes`, `env`, `envFrom`, `volumeMounts`, `conditions`) use `.keyed`. -/
inductive KrmPathSeg where
  | field (key : String)
  | idx (index : Nat)
  | keyed (name : String)
  deriving DecidableEq, Repr

def formatLeafPathAux (acc : String) : List KrmPathSeg → String
  | [] => acc
  | .field k :: rest => formatLeafPathAux (acc ++ "." ++ k) rest
  | .idx i :: rest => formatLeafPathAux (acc ++ "[" ++ natToDecStr i ++ "]") rest
  | .keyed name :: rest => formatLeafPathAux (acc ++ "." ++ name) rest

def formatLeafPath : List KrmPathSeg → String
  | [] => ""
  | .field k :: rest => formatLeafPathAux k rest
  | .idx i :: rest => formatLeafPathAux ("[" ++ natToDecStr i ++ "]") rest
  | .keyed name :: rest => formatLeafPathAux name rest

def listCharPrefix : List Char → List Char → Bool
  | [], _ => true
  | a :: as, b :: bs => a == b && listCharPrefix as bs
  | _ :: _, [] => false

def strHasPrefix (pfx s : String) : Bool :=
  listCharPrefix pfx.toList s.toList

def coversPathStr (d s : String) : Bool :=
  s == d || strHasPrefix (d ++ ".") s || strHasPrefix (d ++ "[") s

/-- Whether `p` is accounted for by at least one path recorded in `dropped`. -/
def coveredBy (dropped : List String) (p : List KrmPathSeg) : Bool :=
  let s := formatLeafPath p
  if dropped.any (fun d => coversPathStr d s) then true
  else
    match p with
    | .field "spec" :: .field dir :: .idx _ :: .field k :: rest =>
      if (dir == "ingress" && k != "from" && k != "ports") ||
         (dir == "egress" && k != "to" && k != "ports") then
        let sRule := formatLeafPath (.field "spec" :: .field dir :: .field k :: rest)
        dropped.any (fun d => coversPathStr d sRule)
      else false
    | _ => false

def keyedArrayFieldFor : List String → Option String
  | ["volumes", "spec"] => some "name"
  | ["volumes", "spec", "template", "spec"] => some "name"
  | ["env", "containers", "spec"] => some "name"
  | ["env", "containers", "spec", "template", "spec"] => some "name"
  | ["envFrom", "containers", "spec"] => some "prefix"
  | ["envFrom", "containers", "spec", "template", "spec"] => some "prefix"
  | ["volumeMounts", "containers", "spec"] => some "name"
  | ["volumeMounts", "containers", "spec", "template", "spec"] => some "name"
  | ["conditions", "status"] => some "type"
  | ["containerStatuses", "status"] => some "name"
  | _ => none

def krmArrayGetIdx : KrmArray → Nat → Option KrmValue
  | .nil, _ => none
  | .cons v _, 0 => some v
  | .cons _ vs, i + 1 => krmArrayGetIdx vs i

def krmArrayFindByKey (keyField keyVal : String) : KrmArray → Option KrmValue
  | .nil => none
  | .cons (.obj fs) rest =>
    match fs.get keyField with
    | some (.str s) => if s == keyVal then some (.obj fs) else krmArrayFindByKey keyField keyVal rest
    | _ => krmArrayFindByKey keyField keyVal rest
  | .cons _ rest => krmArrayFindByKey keyField keyVal rest

def leafAtAux (revFields : List String) : KrmValue → List KrmPathSeg → Option KrmValue
  | .null, [] => some .null
  | .bool b, [] => some (.bool b)
  | .int i, [] => some (.int i)
  | .str s, [] => some (.str s)
  | .obj fs, .field k :: rest =>
    match fs.get k with
    | some w => leafAtAux (k :: revFields) w rest
    | none => none
  | .arr items, .idx i :: rest =>
    match keyedArrayFieldFor revFields with
    | some _ => none
    | none =>
      match krmArrayGetIdx items i with
      | some w => leafAtAux revFields w rest
      | none => none
  | .arr items, .keyed name :: rest =>
    match keyedArrayFieldFor revFields with
    | some kf =>
      match krmArrayFindByKey kf name items with
      | some w => leafAtAux revFields w rest
      | none => none
    | none => none
  | _, _ => none

/-- Look up the scalar leaf at `p` in `v`, or `none` if absent or non-scalar. -/
def KrmValue.leafAt (v : KrmValue) (p : List KrmPathSeg) : Option KrmValue :=
  leafAtAux [] v p

def insertKrmIfAbsent (k : String) (v : KrmValue) (fs : KrmFields) : KrmFields :=
  if (fs.get k).isSome then fs else insertKrmSorted k v fs

def updateKrmField (target : String) (f : KrmValue → KrmValue) : KrmFields → KrmFields
  | .nil => .nil
  | .cons k v rest =>
    if k = target then .cons k (f v) rest
    else .cons k v (updateKrmField target f rest)

def stripKrmFieldWhen (target : String) (p : KrmValue → Bool) : KrmFields → KrmFields
  | .nil => .nil
  | .cons k v rest =>
    if k = target && p v then rest
    else .cons k v (stripKrmFieldWhen target p rest)

def isEmptyKrm : KrmValue → Bool
  | .arr .nil => true
  | .obj .nil => true
  | _ => false

def isFalseKrm : KrmValue → Bool
  | .bool false => true
  | _ => false

def normKrmEnvElem : KrmValue → KrmValue
  | .obj eObj =>
    if (eObj.get "value").isNone && (eObj.get "valueFrom").isNone then
      .obj (insertKrmSorted "value" (.str krmDefaultEnvVarValue) eObj)
    else .obj eObj
  | v => v

def normKrmEnvArray : KrmArray → KrmArray
  | .nil => .nil
  | .cons v rest => .cons (normKrmEnvElem v) (normKrmEnvArray rest)

def normKrmVolMountElem : KrmValue → KrmValue
  | .obj mObj => .obj (stripKrmFieldWhen "readOnly" isFalseKrm mObj)
  | v => v

def normKrmVolMountsArray : KrmArray → KrmArray
  | .nil => .nil
  | .cons v rest => .cons (normKrmVolMountElem v) (normKrmVolMountsArray rest)

def normKrmContainer (cObj : KrmFields) : KrmFields :=
  let c1 := updateKrmField "env" (fun v => match v with | .arr xs => .arr (normKrmEnvArray xs) | x => x) cObj
  let c2 := updateKrmField "volumeMounts" (fun v => match v with | .arr xs => .arr (normKrmVolMountsArray xs) | x => x) c1
  let c3 := stripKrmFieldWhen "args" isEmptyKrm c2
  let c4 := stripKrmFieldWhen "command" isEmptyKrm c3
  let c5 := stripKrmFieldWhen "env" isEmptyKrm c4
  let c6 := stripKrmFieldWhen "envFrom" isEmptyKrm c5
  stripKrmFieldWhen "volumeMounts" isEmptyKrm c6

def normKrmContainersArray : KrmArray → KrmArray
  | .nil => .nil
  | .cons (.obj cObj) rest => .cons (.obj (normKrmContainer cObj)) (normKrmContainersArray rest)
  | .cons v rest => .cons v (normKrmContainersArray rest)

def normKrmPodSpec (specObj : KrmFields) : KrmFields :=
  let s1 := updateKrmField "containers" (fun v =>
    match v with
    | .arr xs => .arr (normKrmContainersArray xs)
    | x => x) specObj
  let s2 := insertKrmIfAbsent "restartPolicy" (.str krmDefaultRestartPolicy) s1
  let s3 := insertKrmIfAbsent "terminationGracePeriodSeconds" (.int krmDefaultTerminationGracePeriodSeconds) s2
  stripKrmFieldWhen "volumes" isEmptyKrm s3

def isIntraNetpolKrmRule (peerField : String) : KrmValue → Bool
  | .obj rObj =>
    (rObj.get "ports").isNone &&
    match rObj.get peerField with
    | some (.arr (.cons (.obj (.cons "podSelector" (.obj .nil) .nil)) .nil)) => true
    | _ => false
  | _ => false

def normKrmNetpolPortObj (pObj : KrmFields) : KrmFields :=
  let p1 := insertKrmIfAbsent "protocol" (.str "TCP") pObj
  match p1.get "port", p1.get "endPort" with
  | some (.int lo), some (.int hi) =>
    if lo == hi then p1.strip "endPort" else p1
  | _, _ => p1

def normKrmNetpolRule : KrmValue → KrmValue
  | .obj rObj =>
    let r1 := stripKrmFieldWhen "ports" isEmptyKrm rObj
    let r2 := updateKrmField "ports" (fun pv =>
      match pv with
      | .arr (.cons (.obj pObj) .nil) => .arr (.cons (.obj (normKrmNetpolPortObj pObj)) .nil)
      | x => x) r1
    .obj r2
  | v => v

def normKrmNetpolDirRules (peerField : String) (items : KrmArray) : KrmArray :=
  let xs := krmArrayToList items
  let intras := xs.filter (isIntraNetpolKrmRule peerField)
  let others := (xs.filter (fun v => !(isIntraNetpolKrmRule peerField v))).map normKrmNetpolRule
  listToKrmArray (intras ++ others)

def normKrmNetpolSpec (specObj : KrmFields) : KrmFields :=
  let s1 :=
    match specObj.get "policyTypes" with
    | none =>
      let defaultPT : KrmValue :=
        if (specObj.get "egress").isSome then
          .arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))
        else
          .arr (.cons (.str "Ingress") .nil)
      insertKrmSorted "policyTypes" defaultPT specObj
    | some (.arr (.cons (.str "Egress") (.cons (.str "Ingress") .nil))) =>
      updateKrmField "policyTypes" (fun _ => .arr (.cons (.str "Ingress") (.cons (.str "Egress") .nil))) specObj
    | some _ => specObj
  let s2 := updateKrmField "ingress" (fun v => match v with | .arr xs => .arr (normKrmNetpolDirRules "from" xs) | x => x) s1
  let s3 := updateKrmField "egress" (fun v => match v with | .arr xs => .arr (normKrmNetpolDirRules "to" xs) | x => x) s2
  let s4 := stripKrmFieldWhen "ingress" isEmptyKrm s3
  stripKrmFieldWhen "egress" isEmptyKrm s4

def isNullKrm : KrmValue → Bool
  | .null => true
  | _ => false

def normKrmCondElem : KrmValue → KrmValue
  | .obj cObj => .obj (stripKrmFieldWhen "lastTransitionTime" isNullKrm cObj)
  | v => v

def normKrmCondsArray : KrmArray → KrmArray
  | .nil => .nil
  | .cons v rest => .cons (normKrmCondElem v) (normKrmCondsArray rest)

def normKrmStatus (top : KrmFields) : KrmFields :=
  let t1 := updateKrmField "status" (fun stv =>
    match stv with
    | .obj stObj =>
      let st1 := updateKrmField "conditions" (fun cv =>
        match cv with | .arr xs => .arr (normKrmCondsArray xs) | x => x) stObj
      .obj (stripKrmFieldWhen "conditions" isEmptyKrm st1)
    | x => x) top
  stripKrmFieldWhen "status" isEmptyKrm t1

/-- Pure structural normalization of a KRM tree by Kubernetes v1.37 `krmDefaults` and `omitempty`
equivalences. Does not invoke `fromKRM`, `toKRM`, `decodeKRM`, or `encodeKRM`. -/
def krmNormalize (krm : KrmValue) : KrmValue :=
  let canon := canonKrm krm
  match canon with
  | .obj top =>
    let top0 := updateKrmField "metadata" (fun mv =>
      match mv with
      | .obj mObj => .obj (stripKrmFieldWhen "labels" isEmptyKrm mObj)
      | x => x) top
    match top0.get "apiVersion", top0.get "kind" with
    | some (.str "apps/v1"), some (.str "ReplicaSet") =>
      let top1 := updateKrmField "spec" (fun sv =>
        match sv with
        | .obj sObj =>
          .obj (updateKrmField "template" (fun tv =>
            match tv with
            | .obj tObj =>
              .obj (updateKrmField "spec" (fun psv =>
                match psv with
                | .obj psObj => .obj (normKrmPodSpec psObj)
                | x => x) tObj)
            | x => x) sObj)
        | x => x) top0
      .obj (normKrmStatus top1)
    | some (.str "v1"), some (.str "Pod") =>
      let top1 := updateKrmField "spec" (fun sv =>
        match sv with
        | .obj psObj => .obj (normKrmPodSpec psObj)
        | x => x) top0
      .obj (normKrmStatus top1)
    | some (.str "v1"), some (.str "Secret") =>
      .obj (stripKrmFieldWhen "data" isEmptyKrm top0)
    | some (.str "v1"), some (.str "ConfigMap") =>
      .obj (stripKrmFieldWhen "data" isEmptyKrm top0)
    | some (.str "networking.k8s.io/v1"), some (.str "NetworkPolicy") =>
      let top1 := updateKrmField "spec" (fun sv =>
        match sv with
        | .obj sObj => .obj (normKrmNetpolSpec sObj)
        | x => x) top0
      .obj top1
    | _, _ => .obj top0
  | _ => canon

/-- Whether `doc` is a `unit` envelope carrying `spec/owner` (projected from Pod `ownerReferences`
in `.oracleProject` mode and rejected by `toKRM` because Kubernetes `ownerReferences[].uid` cannot
be synthesized). -/
def hasUnitOwner (doc : Value) : Bool :=
  match doc.at ["meta", "kind"] with
  | some (.str "unit") => (doc.at ["spec", "owner"]).isSome
  | _ => false

/-- Whether `doc` is a `workload` envelope whose `meta/name` exceeds Kubernetes v1.37
`LabelValueMaxLength = 63` UTF-8 bytes (accepted in `.oracleProject` mode when custom ReplicaSet
labels are dropped, and rejected by `toKRM`). -/
def hasLongWorkloadName (doc : Value) : Bool :=
  match doc.at ["meta", "kind"], doc.at ["meta", "name"] with
  | some (.str "workload"), some (.str n) => decide (utf8ByteLen n > krmLabelValueMaxLength)
  | _, _ => false

end Nayutar.K8sMap
