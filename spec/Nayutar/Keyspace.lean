namespace Nayutar.Keyspace

inductive Family where
  | object
  | ownership
  | backref
  | binding
  | schema
  | tenant
  | node
  | evictionBudget
  | nodeHealth
  | leader
  | gateReplica
  | caBundle
  | caSigner
  | csr
  | joinToken
  | nodeIdentity
  | policy
  | policyEntity
  | nodeInventory
  | hostPort
  | tenantNetwork
  | subnetLease
  | cidrQuarantine
  deriving Repr, DecidableEq

structure Object where
  group : String
  kind : String
  name : String
  deriving Repr, DecidableEq

private def emptyObject : Object :=
  { group := "", kind := "", name := "" }

structure Key where
  family : Family
  tenant : String := ""
  object : Object := emptyObject
  source : Object := emptyObject
  identityHash : String := ""
  version : String := ""
  node : String := ""
  role : String := ""
  leaderSlot : String := ""
  instanceId : String := ""
  id : String := ""
  tokenId : String := ""
  name : String := ""
  proto : String := ""
  port : Nat := 0
  ipFamily : String := ""
  prefixKey : String := ""
  deriving Repr, DecidableEq

private def isAsciiPrintable (n : Nat) : Bool :=
  decide (32 ≤ n ∧ n < 128)

private def isDigit (c : Char) : Bool :=
  let n := c.toNat
  decide (48 ≤ n ∧ n ≤ 57)

private def isNonZeroDigit (c : Char) : Bool :=
  let n := c.toNat
  decide (49 ≤ n ∧ n ≤ 57)

private def isLowerAlnum (c : Char) : Bool :=
  let n := c.toNat
  isAsciiPrintable n &&
    (decide (48 ≤ n ∧ n ≤ 57) || decide (97 ≤ n ∧ n ≤ 122))

private def isLabelChar (c : Char) : Bool :=
  isLowerAlnum c || c == '-'

private def isHexLower (c : Char) : Bool :=
  let n := c.toNat
  isAsciiPrintable n &&
    (decide (48 ≤ n ∧ n ≤ 57) || decide (97 ≤ n ∧ n ≤ 102))

private def hexVal (c : Char) : Option Nat :=
  let n := c.toNat
  if decide (48 ≤ n ∧ n ≤ 57) then some (n - 48)
  else if decide (97 ≤ n ∧ n ≤ 102) then some (n - 97 + 10)
  else none

private def allLabelTail : List Char → Bool
  | [] => false
  | [c] => isLowerAlnum c
  | c :: cs => isLabelChar c && allLabelTail cs

private def isLabelChars : List Char → Bool
  | [] => false
  | [c] => isLowerAlnum c
  | c :: cs => isLowerAlnum c && allLabelTail cs

private def isLabel (s : String) : Bool :=
  let cs := s.toList
  decide (1 ≤ cs.length ∧ cs.length ≤ 63) && isLabelChars cs

private def isTokenId (s : String) : Bool :=
  let cs := s.toList
  cs.length == 6 && cs.all isLowerAlnum

private def isLeaderSlot (s : String) : Bool :=
  s == "heartbeat" || s == "term"

private def isProto (s : String) : Bool :=
  s == "tcp" || s == "udp"

private def isPort (p : Nat) : Bool :=
  decide (1 ≤ p ∧ p ≤ 65535)

private def isIPFamily (s : String) : Bool :=
  s == "v4" || s == "v6"

private def charsToString (cs : List Char) : String :=
  cs.foldl String.push ""

private def splitCharAux (sep : Char) (cur : String) (acc : List String) : List Char → List String
  | [] => (cur :: acc).reverse
  | c :: cs =>
    if c == sep then splitCharAux sep "" (cur :: acc) cs
    else splitCharAux sep (cur.push c) acc cs

private def splitChar (sep : Char) (s : String) : List String :=
  splitCharAux sep "" [] s.toList

private def splitFirstAux (sep : Char) (left : String) : List Char → Option (String × String)
  | [] => none
  | c :: cs =>
    if c == sep then some (left, charsToString cs)
    else splitFirstAux sep (left.push c) cs

private def splitFirstDot (s : String) : Option (String × String) :=
  splitFirstAux '.' "" s.toList

private def parseDigitsAux (acc : Nat) : List Char → Option Nat
  | [] => some acc
  | c :: cs =>
    if isDigit c then parseDigitsAux (acc * 10 + (c.toNat - 48)) cs
    else none

private def parsePosDecimal (s : String) (lo hi : Nat) : Option Nat :=
  match s.toList with
  | c :: cs =>
    if isNonZeroDigit c && decide (cs.length ≤ 4) then
      match parseDigitsAux (c.toNat - 48) cs with
      | some n => if decide (lo ≤ n ∧ n ≤ hi) then some n else none
      | none => none
    else none
  | [] => none

private def parsePort (s : String) : Option Nat :=
  parsePosDecimal s 1 65535

private def parseOctet (s : String) : Option Nat :=
  match s.toList with
  | ['0'] => some 0
  | c :: cs =>
    if isNonZeroDigit c && decide (cs.length ≤ 2) then
      match parseDigitsAux (c.toNat - 48) cs with
      | some n => if decide (n ≤ 255) then some n else none
      | none => none
    else none
  | [] => none

private def parseHexAux (acc : Nat) : List Char → Option Nat
  | [] => some acc
  | c :: cs =>
    match hexVal c with
    | some v => parseHexAux (acc * 16 + v) cs
    | none => none

private def parseHex32 (s : String) : Option Nat :=
  let cs := s.toList
  if cs.length == 32 then parseHexAux 0 cs else none

private def ipv4MappedStart : Nat := 0xffff00000000
private def ipv4MappedEnd : Nat := 0xffffffffffff

private def overlapsIPv4Mapped (addr bits : Nat) : Bool :=
  let endAddr := addr + 2 ^ (128 - bits) - 1
  decide (addr ≤ ipv4MappedEnd ∧ ipv4MappedStart ≤ endAddr)

private def isValidV4PrefixKey (s : String) : Bool :=
  match splitChar '_' s with
  | [addrStr, bitsStr] =>
    match parsePosDecimal bitsStr 1 32, splitChar '.' addrStr with
    | some bits, [o0s, o1s, o2s, o3s] =>
      match parseOctet o0s, parseOctet o1s, parseOctet o2s, parseOctet o3s with
      | some o0, some o1, some o2, some o3 =>
        let addr := ((o0 * 256 + o1) * 256 + o2) * 256 + o3
        addr % (2 ^ (32 - bits)) == 0
      | _, _, _, _ => false
    | _, _ => false
  | _ => false

private def isValidV6PrefixKey (s : String) : Bool :=
  match splitChar '_' s with
  | [addrStr, bitsStr] =>
    match parsePosDecimal bitsStr 1 128, parseHex32 addrStr with
    | some bits, some addr =>
      addr % (2 ^ (128 - bits)) == 0 && !overlapsIPv4Mapped addr bits
    | _, _ => false
  | _ => false

private def isValidPrefixKey (ipFamily prefixKey : String) : Bool :=
  if ipFamily == "v4" then isValidV4PrefixKey prefixKey
  else if ipFamily == "v6" then isValidV6PrefixKey prefixKey
  else false

/-- The elements of a subdomain follow the label character rule but have no length bound of their own. -/
private def isSubdomain (s : String) : Bool :=
  let cs := s.toList
  decide (1 ≤ cs.length ∧ cs.length ≤ 253) && (splitChar '.' s).all (fun e => isLabelChars e.toList)

private def isMultiLabelSubdomain (s : String) : Bool :=
  isSubdomain s && decide ((splitChar '.' s).length ≥ 2)

private def isGroup (s : String) : Bool :=
  s == "core" || isMultiLabelSubdomain s

private def isIdentityHash (s : String) : Bool :=
  let cs := s.toList
  cs.length == 64 && cs.all isHexLower

private def isValidObject (o : Object) : Bool :=
  isGroup o.group && isLabel o.kind && isSubdomain o.name

private def encodeQualifiedKind (group kind : String) : String :=
  if group == "core" then kind else s!"{kind}.{group}"

private def parseQualifiedKind (s : String) : Option (String × String) :=
  match splitFirstDot s with
  | none =>
    if isLabel s then some ("core", s) else none
  | some (kind, group) =>
    if isLabel kind && isMultiLabelSubdomain group then some (group, kind) else none

private def relBody (k : Key) : Option String :=
  match k.family with
  | .object =>
    if k == { family := .object, tenant := k.tenant, object := k.object }
        && isLabel k.tenant && isValidObject k.object then
      some s!"o/{k.object.group}/{k.object.kind}/{k.object.name}"
    else none
  | .ownership =>
    if k == { family := .ownership, tenant := k.tenant, object := k.object }
        && isLabel k.tenant && isValidObject k.object then
      some s!"own/{k.object.group}/{k.object.kind}/{k.object.name}"
    else none
  | .backref =>
    if k == { family := .backref, tenant := k.tenant, object := k.object, source := k.source }
        && isLabel k.tenant && isValidObject k.object && isValidObject k.source then
      let tQKind := encodeQualifiedKind k.object.group k.object.kind
      let sQKind := encodeQualifiedKind k.source.group k.source.kind
      some s!"ref/{tQKind}/{k.object.name}/{sQKind}/{k.source.name}"
    else none
  | .binding =>
    if k == { family := .binding, tenant := k.tenant, identityHash := k.identityHash }
        && isLabel k.tenant && isIdentityHash k.identityHash then
      some s!"bind/{k.identityHash}"
    else none
  | .schema | .tenant | .node | .evictionBudget | .nodeHealth
  | .leader | .gateReplica | .caBundle | .caSigner | .csr | .joinToken
  | .nodeIdentity | .policy | .policyEntity | .nodeInventory | .hostPort
  | .tenantNetwork | .subnetLease | .cidrQuarantine => none

/-- Encode `k` as a canonical tenant-relative key, or `none` if invalid or cluster-scoped. -/
def rel (k : Key) : Option String :=
  relBody k

/-- Encode `k` as a canonical absolute key, or `none` if any field is invalid or an unused field is non-empty. -/
def encode (k : Key) : Option String :=
  match k.family with
  | .object | .ownership | .backref | .binding =>
    match relBody k with
    | some body => some s!"/t/{k.tenant}/{body}"
    | none => none
  | .schema =>
    if k == { family := .schema, identityHash := k.identityHash, version := k.version }
        && isIdentityHash k.identityHash && isLabel k.version then
      some s!"/x/{k.identityHash}/schema/{k.version}"
    else none
  | .tenant =>
    if k == { family := .tenant, tenant := k.tenant } && isLabel k.tenant then
      some s!"/sys/tenants/{k.tenant}"
    else none
  | .node =>
    if k == { family := .node, node := k.node } && isSubdomain k.node then
      some s!"/sys/nodes/{k.node}"
    else none
  | .evictionBudget =>
    if k == { family := .evictionBudget } then
      some "/sys/liveness/evictions"
    else none
  | .nodeHealth =>
    if k == { family := .nodeHealth, node := k.node } && isSubdomain k.node then
      some s!"/sys/node-health/{k.node}"
    else none
  | .leader =>
    if k == { family := .leader, role := k.role, leaderSlot := k.leaderSlot }
        && isLabel k.role && isLeaderSlot k.leaderSlot then
      some s!"/sys/leaders/{k.role}/{k.leaderSlot}"
    else none
  | .gateReplica =>
    if k == { family := .gateReplica, instanceId := k.instanceId } && isLabel k.instanceId then
      some s!"/sys/gate-replicas/{k.instanceId}"
    else none
  | .caBundle =>
    if k == { family := .caBundle } then
      some "/sys/ca/bundle"
    else none
  | .caSigner =>
    if k == { family := .caSigner, id := k.id } && isLabel k.id then
      some s!"/sys/ca/signers/{k.id}"
    else none
  | .csr =>
    if k == { family := .csr, id := k.id } && isLabel k.id then
      some s!"/sys/csr/{k.id}"
    else none
  | .joinToken =>
    if k == { family := .joinToken, tokenId := k.tokenId } && isTokenId k.tokenId then
      some s!"/sys/join-tokens/{k.tokenId}"
    else none
  | .nodeIdentity =>
    if k == { family := .nodeIdentity, node := k.node } && isSubdomain k.node then
      some s!"/sys/node-identities/{k.node}"
    else none
  | .policy =>
    if k == { family := .policy, name := k.name } && isLabel k.name then
      some s!"/sys/policies/{k.name}"
    else none
  | .policyEntity =>
    if k == { family := .policyEntity, name := k.name } && isLabel k.name then
      some s!"/sys/policy-entities/{k.name}"
    else none
  | .nodeInventory =>
    if k == { family := .nodeInventory, node := k.node } && isSubdomain k.node then
      some s!"/sys/node-inventory/{k.node}"
    else none
  | .hostPort =>
    if k == { family := .hostPort, node := k.node, proto := k.proto, port := k.port }
        && isSubdomain k.node && isProto k.proto && isPort k.port then
      some s!"/sys/host-ports/{k.node}/{k.proto}/{k.port}"
    else none
  | .tenantNetwork =>
    if k == { family := .tenantNetwork, tenant := k.tenant } && isLabel k.tenant then
      some s!"/sys/tenant-networks/{k.tenant}"
    else none
  | .subnetLease =>
    if k == { family := .subnetLease, node := k.node, tenant := k.tenant }
        && isSubdomain k.node && isLabel k.tenant then
      some s!"/sys/subnet-leases/{k.node}/{k.tenant}"
    else none
  | .cidrQuarantine =>
    if k == { family := .cidrQuarantine, ipFamily := k.ipFamily, prefixKey := k.prefixKey }
        && isIPFamily k.ipFamily && isValidPrefixKey k.ipFamily k.prefixKey then
      some s!"/sys/cidr-quarantine/{k.ipFamily}/{k.prefixKey}"
    else none

private def parseRelSegments (tenant : String) : List String → Option Key
  | ["o", group, kind, name] =>
    if isGroup group && isLabel kind && isSubdomain name then
      some {
        family := .object
        tenant := tenant
        object := { group := group, kind := kind, name := name }
      }
    else none
  | ["own", group, kind, name] =>
    if isGroup group && isLabel kind && isSubdomain name then
      some {
        family := .ownership
        tenant := tenant
        object := { group := group, kind := kind, name := name }
      }
    else none
  | ["ref", tQKind, tName, sQKind, sName] =>
    match parseQualifiedKind tQKind, parseQualifiedKind sQKind with
    | some (tGroup, tKind), some (sGroup, sKind) =>
      if isSubdomain tName && isSubdomain sName then
        some {
          family := .backref
          tenant := tenant
          object := { group := tGroup, kind := tKind, name := tName }
          source := { group := sGroup, kind := sKind, name := sName }
        }
      else none
    | _, _ => none
  | ["bind", hash] =>
    if isIdentityHash hash then
      some {
        family := .binding
        tenant := tenant
        identityHash := hash
      }
    else none
  | _ => none

/-- Parse a canonical tenant-relative key under `tenant`. -/
def parseRel (tenant relStr : String) : Option Key :=
  if isLabel tenant then
    match relStr.toList with
    | '/' :: _ => none
    | _ => parseRelSegments tenant (splitChar '/' relStr)
  else none

/-- Parse a canonical absolute key. -/
def parse (s : String) : Option Key :=
  match splitChar '/' s with
  | "" :: "t" :: tenant :: rest =>
    if isLabel tenant then parseRelSegments tenant rest else none
  | ["", "x", hash, "schema", version] =>
    if isIdentityHash hash && isLabel version then
      some { family := .schema, identityHash := hash, version := version }
    else none
  | ["", "sys", "tenants", tenant] =>
    if isLabel tenant then
      some { family := .tenant, tenant := tenant }
    else none
  | ["", "sys", "nodes", node] =>
    if isSubdomain node then
      some { family := .node, node := node }
    else none
  | ["", "sys", "node-health", node] =>
    if isSubdomain node then
      some { family := .nodeHealth, node := node }
    else none
  | ["", "sys", "liveness", "evictions"] =>
    some { family := .evictionBudget }
  | ["", "sys", "leaders", role, slot] =>
    if isLabel role && isLeaderSlot slot then
      some { family := .leader, role := role, leaderSlot := slot }
    else none
  | ["", "sys", "gate-replicas", inst] =>
    if isLabel inst then
      some { family := .gateReplica, instanceId := inst }
    else none
  | ["", "sys", "ca", "bundle"] =>
    some { family := .caBundle }
  | ["", "sys", "ca", "signers", id] =>
    if isLabel id then
      some { family := .caSigner, id := id }
    else none
  | ["", "sys", "csr", id] =>
    if isLabel id then
      some { family := .csr, id := id }
    else none
  | ["", "sys", "join-tokens", tokenId] =>
    if isTokenId tokenId then
      some { family := .joinToken, tokenId := tokenId }
    else none
  | ["", "sys", "node-identities", node] =>
    if isSubdomain node then
      some { family := .nodeIdentity, node := node }
    else none
  | ["", "sys", "policies", name] =>
    if isLabel name then
      some { family := .policy, name := name }
    else none
  | ["", "sys", "policy-entities", name] =>
    if isLabel name then
      some { family := .policyEntity, name := name }
    else none
  | ["", "sys", "node-inventory", node] =>
    if isSubdomain node then
      some { family := .nodeInventory, node := node }
    else none
  | ["", "sys", "host-ports", node, proto, portStr] =>
    if isSubdomain node && isProto proto then
      match parsePort portStr with
      | some port => some { family := .hostPort, node := node, proto := proto, port := port }
      | none => none
    else none
  | ["", "sys", "tenant-networks", tenant] =>
    if isLabel tenant then
      some { family := .tenantNetwork, tenant := tenant }
    else none
  | ["", "sys", "subnet-leases", node, tenant] =>
    if isSubdomain node && isLabel tenant then
      some { family := .subnetLease, node := node, tenant := tenant }
    else none
  | ["", "sys", "cidr-quarantine", ipFam, pkey] =>
    if isIPFamily ipFam && isValidPrefixKey ipFam pkey then
      some { family := .cidrQuarantine, ipFamily := ipFam, prefixKey := pkey }
    else none
  | _ => none

end Nayutar.Keyspace
